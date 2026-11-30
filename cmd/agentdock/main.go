package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xmyhhh/agentdock/internal/board"
	"github.com/xmyhhh/agentdock/internal/mcp"
)

func main() {
	flag.CommandLine.SetOutput(os.Stderr)

	rootDefault := os.Getenv("AGENTDOCK_ROOT")
	if rootDefault == "" {
		if cwd, err := os.Getwd(); err == nil {
			rootDefault = cwd
		} else {
			rootDefault = "."
		}
	}
	root := flag.String("root", rootDefault, "project root containing .agents")
	file := flag.String("file", os.Getenv("AGENTDOCK_FILE"), "board JSON path; overrides -root")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintln(os.Stderr, mcp.ServerName+" "+mcp.ServerVersion)
		return
	}

	boardPath := *file
	if boardPath == "" {
		boardPath = filepath.Join(*root, ".agents", "board.json")
	}
	server := &mcp.Server{Store: board.NewStore(boardPath), In: os.Stdin, Out: os.Stdout}
	if err := server.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentdock:", err)
		os.Exit(1)
	}
}
