package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// Compatibility entry point. Keep machine help in sync with Cobra flags.
var helpAgentsCmd = &cobra.Command{
	Use: "help-agents", Short: "Quick reference for coding agents", Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if outputFormat == "json" {
			outputAgentHelp(cmd)
			return nil
		}
		_, err := fmt.Fprintln(cmd.OutOrStdout(), `# Cortex for coding agents

Start with cx --for-agents and check the project root. Run cx scan if the project has no index.

  cx "fix login failures" --budget 1200   Find ranked locations and tests
  cx --for src/auth/login.go              Inspect a known file
  cx check src/auth/login.go              Check impact before editing
  cx check --all                          Review staged and unstaged edits
  cx check --test                         Suggest affected tests
  cx refresh                              Update the scan baseline after review

Verify stale locations in source. Run relevant tests.
Save a task with --remember, then use cx --resume or cx --forget.
Use cx doctor for setup diagnostics or cx call --list for tool schemas.
Use cx --ui for the interactive menu. An MCP client starts the server itself.`)
		return err
	},
}

func init() { rootCmd.AddCommand(helpAgentsCmd) }
