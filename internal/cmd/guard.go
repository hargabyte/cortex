package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/guard"
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

// guardCmd represents the guard command
var guardCmd = &cobra.Command{
	Use:   "guard",
	Short: "Pre-commit hook to catch problems before commit",
	Long: `Pre-commit guard that checks staged changes for quality issues.

This command is designed to run as a git pre-commit hook. It analyzes
staged files and warns about potential problems before they're committed.

Checks performed:
  1. Coverage regression - Did coverage decrease for modified keystones?
  2. New untested code - Are there new entities with 0% coverage?
  3. Breaking changes - Are there signature changes with unchecked callers?
  4. Dead on arrival - Are there new private entities with zero callers?
  5. Graph drift - Is the cx database out of sync with code?

Exit codes:
  0 = pass (no errors, warnings allowed if --fail-on-warnings is false)
  1 = warnings only (pass by default, fail if --fail-on-warnings is true)
  2 = errors (always fails)

Configuration (.cx/config.yaml):
  guard:
    fail_on_coverage_regression: true
    min_coverage_for_keystones: 50
    fail_on_warnings: false

Examples:
  cx guard                    # Check staged changes (default)
  cx guard --staged           # Explicit: check staged changes
  cx guard --all              # Check all modified files (staged + unstaged)
  cx guard --fail-on-warnings # Fail on warnings too

Hook installation:
  echo 'cx guard --staged' >> .git/hooks/pre-commit
  chmod +x .git/hooks/pre-commit`,
	RunE: runGuard,
}

var (
	guardStaged         bool
	guardAll            bool
	guardFailOnWarnings bool
	guardMinCoverage    float64
	guardNoDeadCheck    bool
)

func init() {
	rootCmd.AddCommand(guardCmd)

	guardCmd.Flags().BoolVar(&guardStaged, "staged", true, "Check only staged files (default)")
	guardCmd.Flags().BoolVar(&guardAll, "all", false, "Check all modified files (staged + unstaged)")
	guardCmd.Flags().BoolVar(&guardFailOnWarnings, "fail-on-warnings", false, "Exit with error code on warnings")
	guardCmd.Flags().Float64Var(&guardMinCoverage, "min-coverage", 50.0, "Minimum coverage threshold for keystones (%)")
	guardCmd.Flags().BoolVar(&guardNoDeadCheck, "no-dead-check", false, "Skip dead-on-arrival check for new entities")
}

func runGuard(cmd *cobra.Command, args []string) error {
	// Load config
	cfg, err := config.Load(".")
	if err != nil {
		return fmt.Errorf("load guard configuration: %w", err)
	}

	// Apply config defaults if flags weren't explicitly set
	if !cmd.Flags().Changed("min-coverage") {
		guardMinCoverage = cfg.Guard.MinCoverageForKeystones
	}
	if !cmd.Flags().Changed("fail-on-warnings") {
		guardFailOnWarnings = cfg.Guard.FailOnWarnings
	}

	// Open store
	cxDir, err := config.FindConfigDir(".")
	if err != nil {
		return fmt.Errorf("cx not initialized: run 'cx scan' first")
	}

	storeDB, err := store.Open(cxDir)
	if err != nil {
		return fmt.Errorf("failed to open store: %w", err)
	}
	defer storeDB.Close()

	// Build graph for analysis
	g, err := graph.BuildFromStore(storeDB)
	if err != nil {
		return fmt.Errorf("failed to build graph: %w", err)
	}

	guardOutput, err := guard.Check(filepath.Dir(cxDir), storeDB, g, guard.Options{
		Staged: guardStaged, All: guardAll, FailOnWarnings: guardFailOnWarnings, MinCoverage: guardMinCoverage, NoDeadCheck: guardNoDeadCheck,
	})
	if err != nil {
		return err
	}
	exitCode := 0
	if guardOutput.Summary.PassStatus == "fail" {
		exitCode = 1
		if guardOutput.Summary.ErrorCount > 0 {
			exitCode = 2
		}
	}
	// Output results
	if quiet && exitCode == 0 {
		return nil
	}

	// Parse format
	format, err := output.ParseFormat(outputFormat)
	if err != nil {
		return fmt.Errorf("invalid format: %w", err)
	}

	density, err := output.ParseDensity(outputDensity)
	if err != nil {
		return fmt.Errorf("invalid density: %w", err)
	}

	// Get formatter and output
	formatter, err := output.GetFormatter(format)
	if err != nil {
		return fmt.Errorf("failed to get formatter: %w", err)
	}

	// For non-YAML formats or when there are issues, output full structure
	if format != output.FormatYAML || guardOutput.Summary.ErrorCount > 0 || guardOutput.Summary.WarningCount > 0 {
		if err := formatter.FormatToWriter(cmd.OutOrStdout(), guardOutput, density); err != nil {
			return fmt.Errorf("failed to format output: %w", err)
		}
	} else if !quiet {
		// Simple success message for clean runs
		fmt.Printf("cx guard: %d files checked, no issues found\n", guardOutput.Summary.FilesChecked)
	}

	if exitCode != 0 {
		return commandExit(exitCode)
	}
	return nil
}
