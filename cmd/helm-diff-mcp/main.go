package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/soulbah/helm-diff-mcp/internal/adapter"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--internal-read" || os.Args[1] == "--internal-diff") {
		if err := adapter.RunSDKWorker(os.Args[1][11:]); err != nil {
			fmt.Fprintln(os.Stderr, "internal worker failed")
			os.Exit(1)
		}
		return
	}
	configPath := flag.String("config", "", "host configuration file")
	flag.Parse()
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "configuration file is required")
		os.Exit(1)
	}
	config, err := adapter.LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := adapter.Server(adapter.New(config)).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "MCP server stopped")
		os.Exit(1)
	}
}
