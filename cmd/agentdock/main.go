package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/xmyhhh/agentdock/internal/board"
	"github.com/xmyhhh/agentdock/internal/mcp"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "wait" {
		if err := runWait(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "agentdock:", err)
			os.Exit(1)
		}
		return
	}

	flag.CommandLine.SetOutput(os.Stderr)

	root := flag.String("root", defaultRoot(), "project root containing .agents")
	file := flag.String("file", os.Getenv("AGENTDOCK_FILE"), "board JSON path; overrides -root")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintln(os.Stderr, mcp.ServerName+" "+mcp.ServerVersion)
		return
	}

	boardPath := boardPath(*root, *file)
	server := &mcp.Server{Store: board.NewStore(boardPath), In: os.Stdin, Out: os.Stdout}
	if err := server.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentdock:", err)
		os.Exit(1)
	}
}

// runWait implements the blocking wait used by harnesses. It is intentionally
// a plain CLI rather than an MCP tool: every harness can run a shell command
// and keep it open, but not every harness can turn a server notification into
// a new model turn.
func runWait(args []string) error {
	set := flag.NewFlagSet("wait", flag.ContinueOnError)
	set.SetOutput(os.Stderr)
	root := set.String("root", defaultRoot(), "project root containing .agents")
	file := set.String("file", os.Getenv("AGENTDOCK_FILE"), "board JSON path; overrides -root")
	agent := set.String("agent", "", "agent id; defaults to AGENTDOCK_AGENT, OPENCODE_SESSION_ID, or user-pid")
	area := set.String("area", "", "optional project path filter")
	after := set.String("after", "", "id of the last seen message; omit to read the retained backlog")
	timeout := set.Duration("timeout", 0, "maximum wait such as 10m; 0 waits until a message arrives")
	interval := set.Duration("interval", board.DefaultWaitInterval, "how often the board file is re-read")
	limit := set.Int("limit", 20, "maximum messages per batch (1-50)")
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if set.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", set.Arg(0))
	}

	agentID := strings.TrimSpace(*agent)
	if agentID == "" {
		agentID = defaultAgent()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	result, err := board.NewStore(boardPath(*root, *file)).Wait(ctx, board.WaitInput{
		Agent:    agentID,
		Area:     *area,
		After:    *after,
		Limit:    *limit,
		Timeout:  *timeout,
		Interval: *interval,
	})
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	fmt.Println(string(encoded))
	return nil
}

func defaultRoot() string {
	if root := strings.TrimSpace(os.Getenv("AGENTDOCK_ROOT")); root != "" {
		return root
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return "."
}

func boardPath(root, file string) string {
	if file != "" {
		return file
	}
	return filepath.Join(root, ".agents", "board.json")
}

func defaultAgent() string {
	for _, key := range []string{"AGENTDOCK_AGENT", "OPENCODE_SESSION_ID"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	user := strings.TrimSpace(os.Getenv("USERNAME"))
	if user == "" {
		user = strings.TrimSpace(os.Getenv("USER"))
	}
	if user == "" {
		user = "local"
	}
	return fmt.Sprintf("%s-%d", user, os.Getpid())
}
