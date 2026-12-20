package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/cx/internal/mcp"
	"github.com/spf13/cobra"
)

// serveCmd represents the serve command
var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start MCP server for AI IDE integration",
	Long: `Start an MCP server exposing Cortex tools to AI IDEs.

Supports: Cursor, Windsurf, Google Antigravity, and any MCP-compatible client.

This is the recommended way to integrate Cortex with AI IDEs. The server
exposes code graph tools through the Model Context Protocol (MCP), allowing
AI assistants to query your codebase structure, analyze impact, and get
smart context without spawning separate CLI processes.

Start with cx_context. The default tools also include cx_find, cx_show,
cx_safe and cx_trace. Use --tools=all for the full collection.

Examples:
  cx serve --read-only            # Query the existing index without refresh
  cx serve                        # Start MCP server with default tools
  cx serve --tools=context,safe   # Limit to specific tools
  cx serve --list-tools           # Show available tools and exit

IDE Setup:
  Cursor:     Settings > MCP > Add server: cx serve
  Windsurf:   ~/.windsurf/mcp.json: {"servers":{"cortex":{"command":"cx","args":["serve"]}}}
  Antigravity: MCP config: {"mcpServers":{"cortex":{"command":"cx","args":["serve"]}}}`,
	Args: cobra.NoArgs, RunE: runServe,
}

var (
	serveTools     string
	serveListTools bool
	serveReadOnly  bool
)

func init() {
	rootCmd.AddCommand(serveCmd)
	adminServe := &cobra.Command{Use: "serve", Short: serveCmd.Short, Long: serveCmd.Long, Args: cobra.NoArgs, RunE: runServe}
	adminCmd.AddCommand(adminServe)
	for _, serveCmd := range []*cobra.Command{serveCmd, adminServe, daemonMCPCmd} {

		serveCmd.Flags().BoolVar(&serveReadOnly, "read-only", false, "Restrict to project queries, without refresh or subprocess tools")
		serveCmd.Flags().StringVar(&serveTools, "tools", "", "Comma-separated list of tools to expose, or all for the complete set")
		serveCmd.Flags().BoolVar(&serveListTools, "list-tools", false, "Show available tools and exit")
	}
}

// runServe prevents a child process from launching a nested MCP server.
func runServe(cmd *cobra.Command, args []string) error {
	// Handle --list-tools
	if serveListTools {
		for _, schema := range mcp.Schemas(mcp.AllTools) {
			fmt.Printf("%-14s %s\n", schema.Name, schema.Description)
		}
		return nil
	}

	// Parse tools list
	var tools []string
	if serveTools == "all" {
		tools = mcp.AllTools
	} else if serveTools != "" {
		for _, t := range strings.Split(serveTools, ",") {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			// Normalize tool names (allow "context" or "cx_context")
			if !strings.HasPrefix(t, "cx_") {
				t = "cx_" + t
			}
			// Validate tool name
			valid := false
			for _, all := range mcp.AllTools {
				if all == t {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("unknown tool: %s (available: %s)", t, strings.Join(mcp.AllTools, ", "))
			}
			tools = append(tools, t)
		}
	}

	if len(tools) == 0 {
		tools = mcp.DefaultTools
	}

	// Never permit an MCP process to start another server or daemon.
	if os.Getenv("CX_MCP_CHILD") == "1" {
		return fmt.Errorf("nested MCP server refused")
	}
	if err := os.Setenv("CX_MCP_CHILD", "1"); err != nil {
		return err
	}
	// Create MCP server
	cfg := mcp.Config{
		Tools: tools, ReadOnly: serveReadOnly,
	}

	server, err := mcp.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create MCP server: %w", err)
	}
	defer server.Close()

	// The stdio transport owns SIGINT, SIGTERM and EOF. A second signal
	// handler could race Close or exit while a request is still unwinding.
	return server.ServeStdio()
}
