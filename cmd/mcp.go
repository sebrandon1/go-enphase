package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/sebrandon1/go-enphase/lib/mcp"
	"github.com/spf13/cobra"
)

const cmdMCP = "mcp"

var mcpExposeSerials bool

var mcpCmd = &cobra.Command{
	Use:   cmdMCP,
	Short: "Serve read-only tools to MCP clients (Claude Desktop, Claude Code) over stdio",
	Long: `Run a Model Context Protocol server on stdin/stdout. Every tool is read-only.

Cloud tools are served when cloud credentials are configured and envoy_* tools
when an Envoy IP is configured. Stdout carries only protocol frames; all logs go
to stderr. Tokens and keys are never returned, and serial numbers are masked to
their last four characters unless --expose-serials is set.

See docs/mcp.md for registering the server with Claude Desktop and Claude Code.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Anything that prints to stdout by mistake would corrupt the protocol
		// stream, so keep the real stdout for frames and point the global at stderr.
		frames := os.Stdout
		os.Stdout = os.Stderr
		defer func() { os.Stdout = frames }()

		opts, err := mcpOptions()
		if err != nil {
			return err
		}
		srv := mcp.NewServer("go-enphase", Version, mcp.NewRedactor(mcpExposeSerials, apiKey, accessToken, refreshToken, clientSecret, envoyToken))
		mcp.RegisterTools(srv, opts)

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		fmt.Fprintf(os.Stderr, "go-enphase MCP server ready (%d tools)\n", len(srv.ToolNames()))
		return srv.Serve(ctx, os.Stdin, frames)
	},
}

// mcpOptions builds the tool options from whatever credentials are configured.
func mcpOptions() (mcp.Options, error) {
	resolveRate()
	opts := mcp.Options{SystemID: systemID, Rate: ratePerKWh, Now: reportNow}
	if apiKey != "" || accessToken != "" || refreshToken != "" {
		c, err := getCloudClient()
		if err != nil {
			return opts, err
		}
		opts.Cloud = c
	}
	if envoyIP != "" {
		c, err := getEnvoyClient()
		if err != nil {
			return opts, err
		}
		opts.Envoy = c
	}
	if opts.Cloud == nil && opts.Envoy == nil {
		return opts, errors.New("no credentials configured: set cloud credentials (--api-key, --access-token) and/or --envoy-ip (see docs/configuration.md)")
	}
	return opts, nil
}

func init() {
	mcpCmd.Flags().BoolVar(&mcpExposeSerials, "expose-serials", false, "Return device serial numbers unmasked")
	rootCmd.AddCommand(mcpCmd)
}
