// Package cmd implements the scan command for cx CLI.
package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/scan"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// scanCmd represents the scan command
var scanCmd = &cobra.Command{
	Use:   "scan [path]",
	Short: "Build the index or update changed files",
	Long: `Scan traverses the specified directory (or the project root if none given),
parses source files, and builds a context graph of all code entities.

Auto-initializes the .cx directory if it doesn't exist.

The scan process:
  1. Discovers all source files matching supported languages
  2. Parses each file using tree-sitter grammars
  3. Extracts symbols (functions, classes, types, variables)
  4. Compares with existing entities (create/update/archive)
  5. Updates the .cx/cortex/ file index

Supported languages: Go, TypeScript, JavaScript, Java, Rust, Python, C, C++, C#, PHP, Kotlin, Ruby

Auto-excludes dependency directories (disable with --no-auto-exclude):
  - Rust target/ (when Cargo.toml exists)
  - Go vendor/ (when vendor/modules.txt exists)
  - Node node_modules/ (when package.json exists)
  - PHP vendor/ (when vendor/autoload.php exists)
  - Python virtual environments (directories with pyvenv.cfg)

Examples:
  cx scan                    # Scan current directory (auto-init if needed)
  cx scan ./src              # Scan specific directory
  cx refresh                 # Update the full project from a subdirectory
  cx scan --force            # Force full rescan
  cx scan --overview         # Scan + show project overview
  cx scan --lang go          # Scan only Go files
  cx scan --dry-run          # Show what would be created
  cx scan --no-auto-exclude  # Don't auto-exclude dependency directories
  cx scan --tag v1.0         # Create tag usable as: cx show Entity --at v1.0
  cx scan --embed            # Generate embeddings for semantic search
  cx scan -v                 # Verbose: shows auto-excluded directories`,
	Args: cobra.MaximumNArgs(1),
	RunE: runScan,
}

var scanOptions scan.Options

func init() {
	rootCmd.AddCommand(scanCmd)

	// Scan-specific flags
	scanCmd.Flags().StringVar(&scanOptions.Lang, "lang", "", "Language (default: auto-detect from extensions)")
	scanCmd.Flags().StringSliceVar(&scanOptions.Exclude, "exclude", nil, "Exclude patterns (comma-separated globs)")
	scanCmd.Flags().BoolVar(&scanOptions.DryRun, "dry-run", false, "Show what would be created")
	scanCmd.Flags().BoolVar(&scanOptions.Force, "force", false, "Rescan all files, even when --incremental is enabled")
	scanCmd.Flags().BoolVar(&scanOptions.Incremental, "incremental", true, "Skip unchanged files using the file index")
	scanCmd.Flags().BoolVar(&scanOptions.Overview, "overview", false, "Show project overview after scan (replaces quickstart)")
	scanCmd.Flags().BoolVar(&scanOptions.NoAutoExclude, "no-auto-exclude", false, "Disable automatic exclusion of dependency directories")
	scanCmd.Flags().BoolVar(&scanOptions.Diff, "diff", false, "Show what changed since previous scan")
	scanCmd.Flags().StringVar(&scanOptions.Tag, "tag", "", "Create a Dolt tag after scan (usable as ref for --at, --since)")
	scanCmd.Flags().BoolVar(&scanOptions.Embed, "embed", false, "Generate embeddings for semantic search after scan")
}

func runScan(cmd *cobra.Command, args []string) error {
	opts := scanOptions
	opts.Verbose = verbose
	if !quiet {
		if outputFormat == "cgf" {
			opts.Legacy = cmd.OutOrStdout()
		}
		if verbose || opts.Overview || opts.Embed || opts.Diff {
			opts.Progress = cmd.ErrOrStderr()
		}
	}
	path, err := config.IndexRoot(".")
	if err != nil {
		return err
	}
	if len(args) > 0 {
		path = args[0]
	}
	if outputFormat != "yaml" && outputFormat != "json" && outputFormat != "jsonl" && outputFormat != "cgf" {
		return fmt.Errorf("invalid scan format %q", outputFormat)
	}
	report, err := scan.Run(path, opts)
	if err != nil || outputFormat == "cgf" || quiet {
		return err
	}
	return writeReport(cmd, report, outputFormat)
}

func writeReport(cmd *cobra.Command, v any, format string) error {
	if quiet {
		return nil
	}
	if format == "json" || format == "jsonl" {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
	enc := yaml.NewEncoder(cmd.OutOrStdout())
	defer enc.Close()
	enc.SetIndent(2)
	return enc.Encode(v)
}
