package cmd

import (
	"fmt"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/scan"
	"github.com/spf13/cobra"
)

var refreshCmd = &cobra.Command{
	Use: "refresh", Aliases: []string{"catchup"}, Short: "Update the project index and report what changed",
	Example: "  cx refresh --dry-run\n  cx refresh --since v1.0 --format json",
	Args:    cobra.NoArgs, RunE: runCatchup,
}

func init() {
	rootCmd.AddCommand(refreshCmd)
	for _, cmd := range []*cobra.Command{refreshCmd, adminCatchupCmd} {
		cmd.Flags().Bool("dry-run", false, "Preview the scan without writing")
		cmd.Flags().String("since", "", "Include changes from a Dolt revision or tag through the last committed scan")
		cmd.Flags().Bool("json", false, "Output JSON")
		_ = cmd.Flags().MarkHidden("json")
	}
}

func runCatchup(cmd *cobra.Command, args []string) error {
	root, err := config.IndexRoot(".")
	if err != nil {
		return err
	}
	dry, _ := cmd.Flags().GetBool("dry-run")
	since, _ := cmd.Flags().GetString("since")
	asJSON, _ := cmd.Flags().GetBool("json")
	format := outputFormat
	if asJSON {
		format = "json"
	}
	opts := scan.Options{DryRun: dry, Verbose: verbose}
	switch format {
	case "yaml", "json", "jsonl":
	case "cgf":
		if !quiet {
			opts.Legacy = cmd.OutOrStdout()
		}
	default:
		return fmt.Errorf("unknown format %q", format)
	}
	if verbose && !quiet {
		opts.Progress = cmd.ErrOrStderr()
	}
	report, err := scan.Refresh(nil, root, since, opts)
	if err != nil || format == "cgf" {
		return err
	}
	return writeReport(cmd, report, format)
}
