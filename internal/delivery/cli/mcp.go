package cli

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/delivery/mcp"
)

// newMCPCmd is `tamk mcp`: the Model Context Protocol server AI
// clients launch as a subprocess. It speaks JSON-RPC on stdio and
// nothing else on stdout, so it is never run interactively and
// deliberately absent from the tamk shell, whose stdin is the
// user's keyboard.
func newMCPCmd(cfg *config.Config) *cobra.Command {
	var workspace string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve tamk to AI clients over MCP (stdio)",
		Long: `Run tamk as a Model Context Protocol (MCP) server on stdio, so an
AI client can create, build, analyze, install and diagnose apps
through typed tools: list_templates, list_apps, create_app,
build_app, analyze_app, lint_app, test_app, doctor, list_devices,
adb_connect, install_app, launch_app, get_logs, export_gradle,
import_gradle, lock_project, check_lock and list_libraries.

The server is confined to one workspace: --workspace, the
TAMK_MCP_WORKSPACE environment variable, or the current folder.
Every tool path must stay inside it. The keystore password is
never a tool argument; set TAMK_KEYSTORE_PASSWORD in the server
environment. Pairing a new device stays a human step
('tamk device pair'); adb_connect only reaches paired or known
devices. Stdout carries JSON-RPC only; logs go to stderr.

Configure an MCP host to launch:

  {
    "mcpServers": {
      "tamk": {
        "command": "tamk",
        "args": ["mcp", "--workspace", "/path/to/projects"],
        "env": { "TAMK_KEYSTORE_PASSWORD": "..." }
      }
    }
  }

See documentation/MCP.md for the full catalog and safety model.`,
		Args: noArgs("The MCP server takes no arguments; configure the workspace with --workspace."),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := workspace
			if root == "" {
				root = os.Getenv("TAMK_MCP_WORKSPACE")
			}
			server, err := mcp.New(mcp.NewDependencies(cfg), root)
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "tamk mcp: serving workspace %s on stdio (Ctrl+C to stop)\n", server.Workspace())
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			return server.Serve(ctx, os.Stdin, os.Stdout)
		},
	}
	cmd.Flags().StringVar(&workspace, "workspace", "", "Workspace root the tools are confined to (default: TAMK_MCP_WORKSPACE, else current folder)")
	return cmd
}
