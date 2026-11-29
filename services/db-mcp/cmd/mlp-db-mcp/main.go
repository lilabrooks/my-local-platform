package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"syscall"
	"time"

	"github.com/lilabrooks/my-local-platform/db-mcp/internal/dbmcp"
	"github.com/lilabrooks/my-local-platform/db-mcp/internal/pilot"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func run(frameLimit int) error {
	catalogPath := flag.String("catalog", "", "operator-owned TOML catalog")
	awsURL := flag.String("aws-url", "", "IAM-authenticated Lambda function URL")
	flag.Parse()
	if (*catalogPath == "") == (*awsURL == "") || flag.NArg() != 0 {
		return fmt.Errorf("choose --catalog path/to/catalog.toml or --aws-url https://<id>.lambda-url.<region>.on.aws")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	transport := &mcp.StdioTransport{MaxLineLength: frameLimit}
	if *awsURL != "" {
		if os.Getenv("MLP_USE_REAL_AWS") != "1" {
			return fmt.Errorf("the signed pilot requires MLP_USE_REAL_AWS=1")
		}
		server, err := pilot.Bridge(ctx, *awsURL)
		if err != nil {
			return err
		}
		return server.Run(ctx, transport)
	}
	catalog, err := dbmcp.LoadCatalog(*catalogPath)
	if err != nil {
		return err
	}
	caller, err := user.Current()
	if err != nil {
		return fmt.Errorf("identify local process user: %w", err)
	}
	tools, err := dbmcp.LoadTools()
	if err != nil {
		return err
	}
	defer tools.Close()
	return tools.LocalServer(catalog, caller.Username, os.Stderr).Run(ctx, transport)
}

func main() {
	// Let the audit sink handle a disconnected stderr pipe as a write error.
	signal.Ignore(syscall.SIGPIPE)
	if err := run(mcp.DefaultMaxLineLength); err != nil {
		// A final diagnostic uses the same descriptor and may also block.
		time.AfterFunc(dbmcp.AuditWriteTimeout, func() { os.Exit(1) })
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
