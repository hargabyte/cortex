// Package cmd contains all CLI commands for cx.
package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/anthropics/cx/internal/daemon"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// daemonControlCmd represents the daemon command group
var daemonControlCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Control the CX daemon and MCP server",
	Long: `Control the CX background daemon for live code graph updates and MCP server.

The daemon runs in the background and keeps the code graph up-to-date.
Start it explicitly when needed. MCP runs in the foreground and is independent.

Subcommands:
  status   Show daemon status
  start    Start the daemon
  stop     Stop the running daemon
  mcp      Start MCP server for AI agent integration

Examples:
  cx daemon status              # Show daemon status
  cx daemon stop                # Stop the running daemon
  cx daemon start --background  # Start daemon in background
  cx daemon mcp                 # Start MCP server`,
}

// daemonControlStatusCmd shows daemon status (subcommand of daemon)
var daemonControlStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show daemon status",
	Long: `Show the current status of the CX daemon.

Displays:
  - Whether the daemon is running
  - Process ID (PID)
  - Uptime and idle time
  - Time until auto-shutdown
  - Entity count and graph freshness

Examples:
  cx daemon status              # Show status (default YAML format)
  cx daemon status --format json # Show status as JSON`,
	RunE: runDaemonControlStatus,
}

// daemonControlStopCmd stops the daemon
var daemonControlStopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop the running daemon",
	Long: `Stop the running CX daemon gracefully.

If no daemon is running, this command does nothing.

Examples:
  cx daemon stop`,
	RunE: runDaemonControlStop,
}

// daemonControlStartCmd starts the daemon
var daemonControlStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the daemon",
	Long: `Start the CX daemon.

By default, the daemon runs in the foreground. Use --background to
detach and run as a background process.

The daemon automatically shuts down after the idle timeout if no
queries are received.

Examples:
  cx daemon start                        # Start in foreground
  cx daemon start --background           # Start in background
  cx daemon start --idle-timeout 1h      # Custom idle timeout`,
	RunE: runDaemonControlStart,
}

// Retain the old spelling with the foreground-only lifecycle of cx serve.
var daemonMCPCmd = &cobra.Command{Use: "mcp", Short: "Alias of cx serve", Args: cobra.NoArgs, RunE: runServe}

// Flags for daemon start
var (
	daemonStartBackground      bool
	daemonStartForegroundChild bool // Internal flag for spawned child process
	daemonStartIdleTimeout     string
	daemonStartProject         string
	daemonStartCXDir           string
)

func init() {
	rootCmd.AddCommand(daemonControlCmd)
	// Daemon is safe to use — spawn storm guard (CX_DAEMON_CHILD) prevents recursive spawning
	daemonControlCmd.AddCommand(daemonControlStatusCmd)
	daemonControlCmd.AddCommand(daemonControlStopCmd)
	daemonControlCmd.AddCommand(daemonControlStartCmd)
	daemonControlCmd.AddCommand(daemonMCPCmd)

	// Start command flags
	daemonControlStartCmd.Flags().BoolVar(&daemonStartBackground, "background", false, "Run daemon in background")
	daemonControlStartCmd.Flags().BoolVar(&daemonStartForegroundChild, "foreground-child", false, "Internal: run as foreground child of background spawn")
	daemonControlStartCmd.Flags().MarkHidden("foreground-child") // Hide from help - internal use only
	daemonControlStartCmd.Flags().StringVar(&daemonStartIdleTimeout, "idle-timeout", "30m", "Idle timeout before auto-shutdown")
	daemonControlStartCmd.Flags().StringVar(&daemonStartProject, "project", "", "Project root path")
	daemonControlStartCmd.Flags().StringVar(&daemonStartCXDir, "cx-dir", "", "CX directory path (.cx)")

}

// runDaemonControlStatus shows the daemon status
func runDaemonControlStatus(cmd *cobra.Command, args []string) error {
	socketPath := daemon.DefaultSocketPath()

	status, err := daemon.GetDaemonStatus(socketPath)
	if err != nil {
		return fmt.Errorf("get daemon status: %w", err)
	}

	// Build output structure
	output := buildStatusOutput(status)

	// Format output based on global format flag
	switch outputFormat {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(output)
	case "jsonl":
		enc := json.NewEncoder(os.Stdout)
		return enc.Encode(output)
	default: // yaml
		enc := yaml.NewEncoder(os.Stdout)
		enc.SetIndent(2)
		defer enc.Close()
		return enc.Encode(output)
	}
}

// DaemonStatusOutput represents the YAML/JSON output for daemon status
type DaemonStatusOutput struct {
	Running           bool   `yaml:"running" json:"running"`
	PID               int    `yaml:"pid,omitempty" json:"pid,omitempty"`
	SocketPath        string `yaml:"socket_path" json:"socket_path"`
	ProjectRoot       string `yaml:"project_root,omitempty" json:"project_root,omitempty"`
	Uptime            string `yaml:"uptime,omitempty" json:"uptime,omitempty"`
	IdleTime          string `yaml:"idle_time,omitempty" json:"idle_time,omitempty"`
	IdleTimeout       string `yaml:"idle_timeout,omitempty" json:"idle_timeout,omitempty"`
	TimeUntilShutdown string `yaml:"time_until_shutdown,omitempty" json:"time_until_shutdown,omitempty"`
	EntityCount       int    `yaml:"entity_count,omitempty" json:"entity_count,omitempty"`
	GraphFresh        bool   `yaml:"graph_fresh,omitempty" json:"graph_fresh,omitempty"`
	StaleFiles        int    `yaml:"stale_files,omitempty" json:"stale_files,omitempty"`
}

// buildStatusOutput builds the output structure from daemon status
func buildStatusOutput(status *daemon.Status) DaemonStatusOutput {
	if status == nil {
		return DaemonStatusOutput{
			Running:    false,
			SocketPath: daemon.DefaultSocketPath(),
		}
	}

	output := DaemonStatusOutput{
		Running:     status.Running,
		PID:         status.PID,
		SocketPath:  status.SocketPath,
		ProjectRoot: status.ProjectRoot,
		EntityCount: status.EntityCount,
		GraphFresh:  status.GraphFresh,
		StaleFiles:  status.StaleFiles,
	}

	if status.Running {
		output.Uptime = formatDuration(status.Uptime)
		output.IdleTime = formatDuration(status.IdleTime)
		if status.IdleTimeout > 0 {
			output.IdleTimeout = formatDuration(status.IdleTimeout)
		}
		if status.TimeUntilShutdown > 0 {
			output.TimeUntilShutdown = formatDuration(status.TimeUntilShutdown)
		}
	}

	return output
}

// formatDuration formats a duration in a human-readable way
func formatDuration(d time.Duration) string {
	if d < time.Second {
		return d.String()
	}

	// Round to seconds for cleaner output
	d = d.Round(time.Second)

	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}

	if d < time.Hour {
		mins := int(d.Minutes())
		secs := int(d.Seconds()) % 60
		if secs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm%ds", mins, secs)
	}

	hours := int(d.Hours())
	mins := int(d.Minutes()) % 60
	if mins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh%dm", hours, mins)
}

// runDaemonControlStop stops the running daemon
func runDaemonControlStop(cmd *cobra.Command, args []string) error {
	socketPath := daemon.DefaultSocketPath()

	// Check if daemon is running
	if !daemon.IsDaemonRunning(socketPath) {
		fmt.Println("Daemon is not running")
		return nil
	}

	// Stop the daemon
	if err := daemon.StopDaemon(socketPath); err != nil {
		return fmt.Errorf("stop daemon: %w", err)
	}

	fmt.Println("Daemon stopped")
	return nil
}

// runDaemonControlStart starts the daemon
func runDaemonControlStart(cmd *cobra.Command, args []string) error {
	// Parse idle timeout
	idleTimeout, err := time.ParseDuration(daemonStartIdleTimeout)
	if err != nil {
		return fmt.Errorf("invalid idle timeout: %w", err)
	}

	// Build config
	cfg := daemon.Config{
		IdleTimeout: idleTimeout,
		ProjectRoot: daemonStartProject,
		CXDir:       daemonStartCXDir,
		Verbose:     verbose,
	}

	// Case 1: --foreground-child - we're the spawned child process, run in foreground
	// This is used internally by EnsureDaemon to start the actual daemon process
	if daemonStartForegroundChild {
		d, err := daemon.New(cfg)
		if err != nil {
			return fmt.Errorf("create daemon: %w", err)
		}
		// Run blocks until shutdown (no message since we're a background child)
		return d.Run()
	}

	// Case 2: --background - spawn a detached child process and exit
	if daemonStartBackground {
		// Start daemon in background using EnsureDaemon
		opts := daemon.EnsureDaemonOptions{
			IdleTimeout:  idleTimeout,
			ProjectRoot:  daemonStartProject,
			CXDir:        daemonStartCXDir,
			WithFallback: false, // We want errors if it fails
		}

		result, err := daemon.EnsureDaemon(opts)
		if err != nil {
			return fmt.Errorf("start daemon: %w", err)
		}

		if result.WasStarted {
			fmt.Printf("Daemon started (PID %d)\n", result.PID)
		} else {
			fmt.Printf("Daemon already running (PID %d)\n", result.PID)
		}
		return nil
	}

	// Case 3: No flags - foreground mode for interactive use
	d, err := daemon.New(cfg)
	if err != nil {
		return fmt.Errorf("create daemon: %w", err)
	}

	// Run blocks until shutdown
	fmt.Fprintln(os.Stderr, "Starting daemon in foreground (Ctrl+C to stop)...")
	return d.Run()
}
