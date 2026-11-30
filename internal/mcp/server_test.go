package mcp

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xmyhhh/agentdock/internal/board"
)

func TestRunHandlesBOMInitializeAndToolCall(t *testing.T) {
	input := strings.Join([]string{
		"\ufeff{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}",
		"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"board_claim\",\"arguments\":{\"agent\":\"a\",\"area\":\"internal/api\",\"task\":\"API\"}}}",
	}, "\n") + "\n"
	var output bytes.Buffer
	server := &Server{
		Store: board.NewStore(filepath.Join(t.TempDir(), ".agents", "board.json")),
		In:    strings.NewReader(input),
		Out:   &output,
	}
	if err := server.Run(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("response lines = %d, output = %s", len(lines), output.String())
	}
	var initResponse map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &initResponse); err != nil {
		t.Fatal(err)
	}
	if initResponse["error"] != nil {
		t.Fatalf("initialize returned error: %v", initResponse["error"])
	}
	var claimResponse map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &claimResponse); err != nil {
		t.Fatal(err)
	}
	result := claimResponse["result"].(map[string]any)
	if result["isError"] != nil {
		t.Fatalf("claim returned error: %v", result)
	}
}

func TestOpenCodeSessionIDBecomesAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "board.json")
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"board_claim","arguments":{"area":"internal/api","task":"API"},"_meta":{"ai.opencode/sessionID":"ses_test123"}}}` + "\n"
	var output bytes.Buffer
	server := &Server{Store: board.NewStore(path), In: strings.NewReader(input), Out: &output}
	if err := server.Run(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), `"isError":true`) {
		t.Fatalf("claim failed: %s", output.String())
	}
	b, err := board.NewStore(path).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Entries) != 1 || b.Entries[0].Agent != "ses_test123" {
		t.Fatalf("entries = %#v", b.Entries)
	}
}
