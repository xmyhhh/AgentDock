package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/xmyhhh/agentdock/internal/board"
)

const (
	ServerName    = "agentdock"
	ServerVersion = "0.2.0"
	Protocol      = "2025-03-26"
)

type Server struct {
	Store *board.Store
	In    io.Reader
	Out   io.Writer
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type toolResult struct {
	Content []content `json:"content"`
	IsError bool      `json:"isError,omitempty"`
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (s *Server) Run() error {
	if s.Store == nil {
		return errors.New("mcp server requires a board store")
	}
	if s.In == nil {
		s.In = os.Stdin
	}
	if s.Out == nil {
		s.Out = os.Stdout
	}
	reader := bufio.NewReader(s.In)
	writer := bufio.NewWriter(s.Out)
	for {
		line, err := reader.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		// PowerShell can put a UTF-8 BOM at the beginning of piped input.
		// MCP clients normally do not, but accepting it keeps stdio portable
		// across Windows shells without changing the wire format.
		line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
		if len(bytes.TrimSpace(line)) > 0 {
			var req request
			if decodeErr := json.Unmarshal(bytes.TrimSpace(line), &req); decodeErr != nil {
				if writeErr := writeResponse(writer, response{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error", Data: decodeErr.Error()}}); writeErr != nil {
					return writeErr
				}
			} else if req.Method != "" {
				resp, shouldReply := s.handle(req)
				if shouldReply {
					if writeErr := writeResponse(writer, resp); writeErr != nil {
						return writeErr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *Server) handle(req request) (response, bool) {
	resp := response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": Protocol,
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
			},
			"serverInfo":   map[string]any{"name": ServerName, "version": ServerVersion},
			"instructions": "Claim an area before editing. Overlapping claims are rejected. The OpenCode session id is used as the agent id when available. Heartbeat keeps a 48h lease alive; messages expire after 48h. If the client can keep a shell command open, use `agentdock wait --after <nextAfter>` to receive messages without model polling.",
		}
	case "notifications/initialized", "notifications/cancelled":
		return response{}, false
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": toolDefinitions()}
	case "resources/list":
		resp.Result = map[string]any{"resources": []map[string]any{{"uri": "agentdock://board", "name": "AgentDock board", "description": "Compact active claims and message count", "mimeType": "application/json"}}}
	case "resources/read":
		resp.Result, resp.Error = s.readResource(req.Params)
	case "tools/call":
		resp.Result, resp.Error = s.callTool(req.Params)
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found"}
	}
	return resp, true
}

func (s *Server) readResource(raw json.RawMessage) (any, *rpcError) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || params.URI != "agentdock://board" {
		return nil, &rpcError{Code: -32602, Message: "unknown resource URI"}
	}
	b, err := s.Store.Snapshot()
	if err != nil {
		return nil, boardError(err)
	}
	return map[string]any{"contents": []map[string]any{{"uri": params.URI, "mimeType": "application/json", "text": compactBoard(b)}}}, nil
}

func (s *Server) callTool(raw json.RawMessage) (any, *rpcError) {
	var params struct {
		Name      string                     `json:"name"`
		Arguments json.RawMessage            `json:"arguments"`
		Meta      map[string]json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || params.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "tool name is required"}
	}
	if params.Arguments == nil {
		params.Arguments = json.RawMessage(`{}`)
	}

	var result any
	var err error
	switch params.Name {
	case "board_claim":
		var args struct {
			Agent  string `json:"agent"`
			Area   string `json:"area"`
			Task   string `json:"task"`
			Status string `json:"status"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			args.Agent = agentOrDefault(args.Agent, params.Meta)
			var entry board.Entry
			entry, err = s.Store.Claim(board.ClaimInput{Agent: args.Agent, Area: args.Area, Task: args.Task, Status: args.Status})
			result = map[string]any{"ok": true, "entry": compactEntry(entry)}
		}
	case "board_check":
		var args struct {
			Area string `json:"area"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			var conflicts []board.Entry
			conflicts, err = s.Store.Check(args.Area)
			result = map[string]any{"ok": len(conflicts) == 0, "conflicts": compactEntries(conflicts)}
		}
	case "board_status":
		var args struct {
			Area string `json:"area"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			var b board.Board
			b, err = s.Store.Snapshot()
			filtered := make([]board.Entry, 0, len(b.Entries))
			for _, entry := range b.Entries {
				if args.Area == "" || board.AreasOverlap(entry.Area, args.Area) {
					filtered = append(filtered, entry)
				}
			}
			result = map[string]any{"entries": compactEntries(filtered), "messageCount": len(b.Messages)}
		}
	case "board_release":
		var args struct {
			Agent string `json:"agent"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			args.Agent = agentOrDefault(args.Agent, params.Meta)
			var released bool
			released, err = s.Store.Release(args.Agent)
			result = map[string]any{"ok": true, "released": released}
		}
	case "board_heartbeat":
		var args struct {
			Agent string `json:"agent"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			args.Agent = agentOrDefault(args.Agent, params.Meta)
			var entry board.Entry
			entry, err = s.Store.Heartbeat(args.Agent)
			result = map[string]any{"ok": true, "entry": compactEntry(entry)}
		}
	case "board_message":
		var args struct {
			From string `json:"from"`
			To   string `json:"to"`
			Area string `json:"area"`
			Text string `json:"text"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			args.From = agentOrDefault(args.From, params.Meta)
			var message board.Message
			message, err = s.Store.SendMessage(board.MessageInput{From: args.From, To: args.To, Area: args.Area, Text: args.Text})
			result = map[string]any{"ok": true, "message": compactMessage(message)}
		}
	case "board_inbox":
		var args struct {
			Agent string `json:"agent"`
			Area  string `json:"area"`
			Limit int    `json:"limit"`
		}
		err = json.Unmarshal(params.Arguments, &args)
		if err == nil {
			args.Agent = agentOrDefault(args.Agent, params.Meta)
			var messages []board.Message
			messages, err = s.Store.Inbox(args.Agent, args.Area, args.Limit)
			result = map[string]any{"messages": compactMessages(messages)}
		}
	case "board_prune":
		var removed board.PruneResult
		removed, err = s.Store.Prune()
		result = map[string]any{"ok": true, "removed": removed}
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool", Data: map[string]any{"name": params.Name}}
	}
	if err != nil {
		return toolError(err), nil
	}
	return toolSuccess(result), nil
}

func toolSuccess(value any) toolResult {
	return toolResult{Content: []content{{Type: "text", Text: compact(value)}}}
}

func toolError(err error) toolResult {
	value := map[string]any{"ok": false, "error": err.Error()}
	var conflict *board.ConflictError
	if errors.As(err, &conflict) {
		value["code"] = "area_conflict"
		value["conflicts"] = compactEntries(conflict.Entries)
	}
	if errors.Is(err, board.ErrNotFound) {
		value["code"] = "not_found"
	}
	if errors.Is(err, board.ErrInvalid) {
		value["code"] = "invalid_input"
	}
	return toolResult{Content: []content{{Type: "text", Text: compact(value)}}, IsError: true}
}

func boardError(err error) *rpcError {
	return &rpcError{Code: -32000, Message: err.Error()}
}

func writeResponse(writer *bufio.Writer, response response) error {
	if err := json.NewEncoder(writer).Encode(response); err != nil {
		return err
	}
	return writer.Flush()
}

func agentOrDefault(agent string, meta map[string]json.RawMessage) string {
	if strings.TrimSpace(agent) != "" {
		return strings.TrimSpace(agent)
	}
	if raw, ok := meta["ai.opencode/sessionID"]; ok {
		var sessionID string
		if json.Unmarshal(raw, &sessionID) == nil && strings.TrimSpace(sessionID) != "" {
			return strings.TrimSpace(sessionID)
		}
	}
	for _, key := range []string{"AGENTDOCK_AGENT", "OPENCODE_SESSION_ID"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	// Never fall back to a value shared by every agent on the machine (such
	// as USER): sharing an id would silently overwrite another agent's claim.
	// A process-scoped id keeps independent MCP connections distinct.
	user := strings.TrimSpace(os.Getenv("USERNAME"))
	if user == "" {
		user = strings.TrimSpace(os.Getenv("USER"))
	}
	if user == "" {
		user = "local"
	}
	return fmt.Sprintf("%s-%d", user, os.Getpid())
}

func compact(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(raw)
}

func compactEntry(entry board.Entry) map[string]any {
	return map[string]any{"id": entry.ID, "agent": entry.Agent, "area": entry.Area, "task": entry.Task, "status": entry.Status, "updatedAt": entry.UpdatedAt, "expiresAt": entry.ExpiresAt}
}

func compactEntries(entries []board.Entry) []map[string]any {
	result := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		result = append(result, compactEntry(entry))
	}
	return result
}

func compactMessage(message board.Message) map[string]any {
	result := map[string]any{"id": message.ID, "from": message.From, "text": message.Text, "createdAt": message.CreatedAt, "expiresAt": message.ExpiresAt}
	if message.To != "" {
		result["to"] = message.To
	}
	if message.Area != "" {
		result["area"] = message.Area
	}
	return result
}

func compactMessages(messages []board.Message) []map[string]any {
	result := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		result = append(result, compactMessage(message))
	}
	return result
}

func compactBoard(b board.Board) string {
	return compact(map[string]any{"version": b.Version, "updatedAt": b.UpdatedAt, "entries": compactEntries(b.Entries), "messageCount": len(b.Messages)})
}

func toolDefinitions() []map[string]any {
	stringProperty := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	return []map[string]any{
		{"name": "board_claim", "description": "Claim an area before editing. Rejects overlapping active claims.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"agent": stringProperty("Stable agent/session id"), "area": stringProperty("Project path such as internal/api"), "task": stringProperty("Short task, at most 80 characters"), "status": stringProperty("doing, blocked, or review")}, "required": []string{"area", "task"}}},
		{"name": "board_check", "description": "Check whether an area overlaps another active claim.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"area": stringProperty("Project path")}, "required": []string{"area"}}},
		{"name": "board_status", "description": "List active claims. Filter by area to keep context small.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"area": stringProperty("Optional project path filter")}}},
		{"name": "board_release", "description": "Release the current agent claim when work is done.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"agent": stringProperty("Stable agent/session id")}}},
		{"name": "board_heartbeat", "description": "Renew the current agent's 48 hour lease.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"agent": stringProperty("Stable agent/session id")}}},
		{"name": "board_message", "description": "Send a short handoff or coordination message; it expires after 48 hours.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"from": stringProperty("Sender id"), "to": stringProperty("Recipient id; omit for broadcast"), "area": stringProperty("Optional related project path"), "text": stringProperty("Message, at most 400 characters")}, "required": []string{"text"}}},
		{"name": "board_inbox", "description": "Read recent direct or broadcast messages, newest first.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"agent": stringProperty("Recipient id"), "area": stringProperty("Optional related project path"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50}}}},
		{"name": "board_prune", "description": "Remove expired claims and messages immediately.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}},
	}
}
