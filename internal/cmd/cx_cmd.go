package cmd

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/store"

	"github.com/spf13/cobra"
)

// cx_cmd.go implements the bare "cx" auto-detect dispatcher.
// It routes to the appropriate existing command based on flags and argument type.

// cx (bare) flags — registered on rootCmd in registerCxFlags()
var (
	cxUI                 bool
	cxSince              string
	cxMaxBytes, cxOffset int
	cxMap                bool
	cxTrace              string // --trace <entity>
	cxBlame              string // --blame <entity>
)

// registerCxFlags adds the bare-cx dispatcher flags to rootCmd.
// Called from root.go init() — safe because it only touches rootCmd flags.
func registerCxFlags() {
	rootCmd.Flags().Bool("remember", false, "Save this task and scan revision locally for this project")
	rootCmd.Flags().Bool("resume", false, "Re-run the saved task and show changes since its scan")
	rootCmd.Flags().Bool("forget", false, "Forget the saved task in this project")
	rootCmd.Flags().Bool("session-hook", false, "Emit a bounded Codex SessionStart hint and exit")
	rootCmd.Flags().BoolVar(&cxUI, "ui", false, "Open the guided prompt (also accepts piped input)")
	rootCmd.Flags().StringVar(&cxSince, "since", "", "Compare with a scan revision or tag")
	rootCmd.Flags().IntVar(&cxMaxBytes, "max-bytes", 0, "Cap the complete task or file result in bytes")
	rootCmd.Flags().IntVar(&cxOffset, "offset", 0, "Continue from next_offset")
	rootCmd.Flags().BoolVar(&cxMap, "map", false, "Show project skeleton (same as: cx map)")
	rootCmd.Flags().StringVar(&cxTrace, "trace", "", "Trace call chains for entity (same as: cx trace)")
	rootCmd.Flags().StringVar(&cxBlame, "blame", "", "Show entity commit history (same as: cx blame)")

	// Context flags duplicated on rootCmd for "cx --smart", "cx --diff", etc.
	rootCmd.Flags().StringVar(&contextSmart, "smart", "", "Smart context assembly for a task description")
	rootCmd.Flags().BoolVar(&contextDiff, "diff", false, "Context for uncommitted changes")
	rootCmd.Flags().BoolVar(&contextStaged, "staged", false, "Context for staged changes only")
	rootCmd.Flags().StringVar(&contextFor, "for", "", "Context for specific file/entity/directory")
	rootCmd.Flags().BoolVar(&contextFull, "full", false, "Extended session recovery with graph counts and keystones")

	// Context pass-through flags (most commonly used with --smart and --diff)
	rootCmd.Flags().IntVar(&contextMaxTokens, "budget", 4000, "Token budget for context assembly")
	rootCmd.Flags().IntVar(&contextDepth, "depth", 2, "Max hops from entry points (for --smart)")
	rootCmd.Flags().IntVar(&contextHops, "hops", 1, "Graph expansion depth")
	rootCmd.Flags().BoolVar(&contextWithCoverage, "with-coverage", false, "Include test coverage data")
	rootCmd.Flags().StringVar(&contextCommitRange, "commit-range", "", "Context for commit range (e.g., HEAD~3)")
}

// hideOldCommands marks legacy commands as hidden from help output.
// Called via cobra.OnInitialize (runs after all init()s, before command execution).
func hideOldCommands() {
	for _, flag := range []string{"map", "trace", "blame", "smart", "staged", "hops", "with-coverage", "commit-range"} {
		_ = rootCmd.Flags().MarkHidden(flag)
	}
	hiddenCmds := []*cobra.Command{
		blameCmd, branchCmd, contextCmd, coverageCmd,
		daemonControlCmd, dbCmd, deadCmd, diffCmd,
		guardCmd, guideCmd, helpAgentsCmd, historyCmd, impactCmd,
		linkCmd, mapCmd, reportCmd, renderCmd, resetCmd, rollbackCmd,
		safeCmd, showCmd, sqlCmd, staleCmd, tagCmd,
		testCmd, traceCmd,
	}
	for _, cmd := range hiddenCmds {
		cmd.Hidden = true
	}
}

// runCx is the root command's RunE. It auto-detects what to do based on flags and args.
func runCx(cmd *cobra.Command, args []string) error {
	if hook, _ := cmd.Flags().GetBool("session-hook"); hook {
		return sessionHook(cmd)
	}
	if forAgents {
		outputFormat = "json"
	}
	if handled, err := handleContinuity(cmd, args); handled {
		return err
	}
	if cxUI || (len(args) == 0 && cmd.Flags().NFlag() == 0 && terminal(cmd)) {
		return runUI(cmd)
	}
	if forAgents {
		if len(args) == 0 && contextFor == "" && contextSmart == "" && cxSince == "" && cxTrace == "" && cxBlame == "" && !cxMap {
			return runSessionRecovery(cmd)
		}
		if len(args) > 0 && contextSmart == "" && contextFor == "" && cxSince == "" && !contextFull {
			root, err := config.IndexRoot(".")
			if err != nil {
				return err
			}
			exists, err := store.HasIndex(filepath.Join(root, config.ConfigDirName))
			if err != nil {
				return err
			}
			if !exists {
				return runSessionRecovery(cmd)
			}
			return routeTask(cmd, strings.Join(args, " "))
		}
	}
	// Flag-based dispatch (highest priority)
	if cxMap {
		return runMap(mapCmd, args)
	}
	if cxTrace != "" {
		// Default to callers mode for bare cx --trace (most common use)
		traceCallers = true
		return runTrace(traceCmd, []string{cxTrace})
	}
	if cxBlame != "" {
		return runBlame(blameCmd, []string{cxBlame})
	}

	if contextFull && len(args) > 0 && contextFor == "" && contextSmart == "" {
		return runSmartContext(cmd, strings.Join(args, " "))
	}
	if cxSince != "" || ((contextFor != "" || contextSmart != "") && !contextFull && !contextWithCoverage && outputFormat != "cgf") {
		task := contextSmart
		if len(args) > 0 {
			task = strings.Join(args, " ")
		}
		return runBrief(cmd, task, contextFor)
	}
	// Context-mode flags (--smart, --diff, --staged) — delegate to context
	if contextSmart != "" || contextDiff || contextStaged || contextCommitRange != "" || contextFor != "" || contextFull {
		return runContext(contextCmd, args)
	}

	// No args → session recovery
	if len(args) == 0 {
		return runContext(contextCmd, []string{})
	}

	// Arg-based auto-detect
	target := args[0]

	// A quoted task or multiple words open smart context. Preserve real
	// filenames containing spaces and the existing single-symbol shorthand.
	if len(args) > 1 || len(strings.Fields(target)) > 1 {
		if _, err := os.Stat(target); len(args) > 1 || err != nil {
			if outputFormat == "cgf" {
				return runSmartContext(cmd, strings.Join(args, " "))
			}
			return routeTask(cmd, strings.Join(args, " "))
		}
	}
	// File path → safety check
	if isFilePath(target) {
		return runSafe(safeCmd, args)
	}

	// Entity ID or name → show details
	return runShow(showCmd, args)
}
