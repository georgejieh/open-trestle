package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/georgejieh/da-yu/client"
	"github.com/georgejieh/da-yu/mcpserver"
	"io"
	"os"
)

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdin == nil || stdout == nil || stderr == nil {
		return 2
	}
	flags := flag.NewFlagSet("yu mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	serverURL := flags.String("server", apiURLFromEnvironment(), "Da Yu API URL")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		writeMCPUsage(stderr)
		return 2
	}
	credential := os.Getenv("DA_YU_API_TOKEN")
	if credential == "" {
		fmt.Fprintln(stderr, "mcp: DA_YU_API_TOKEN is required")
		return 2
	}
	apiClient, err := client.New(*serverURL, credential, nil)
	if err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 2
	}
	server, err := mcpserver.New(apiClient)
	if err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 1
	}
	if err := server.Serve(context.Background(), stdin, stdout); err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 1
	}
	return 0
}
func writeMCPUsage(stderr io.Writer) { fmt.Fprintln(stderr, "usage: yu mcp [--server URL]") }
