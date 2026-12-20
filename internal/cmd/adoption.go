package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/mcp"
	"github.com/anthropics/cx/internal/metrics"
	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
)

// The startup hook never sends repository-controlled text (including paths and PRIME.md) to a
// hook as developer instructions. This handler can't start a server or scan.
func sessionHook(cmd *cobra.Command) error {
	root, err := config.IndexRoot(".")
	if err != nil {
		return nil
	}
	ok, err := store.HasIndex(filepath.Join(root, config.ConfigDirName))
	if err != nil {
		return nil
	}
	hint := "Cortex is available. Run cx --for-agents once before exploring this project."
	if !ok {
		hint += " No local index detected."
	} else if state, _ := scan.FreshnessHint(root, 60*time.Millisecond); state == "stale" {
		hint += " Review edits with cx changes before refreshing."
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": hint}})
}

func cxPaths() []string {
	name := "cx"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var paths []string
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		key := path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		if i, err := os.Stat(path); err == nil && i.Mode().IsRegular() && (runtime.GOOS == "windows" || i.Mode()&0111 != 0) {
			paths = append(paths, path)
			seen[key] = true
		}
	}
	return paths
}

func runAgentDoctor(cmd *cobra.Command, args []string) error {
	if doctorFix || doctorDeep || doctorYes {
		return runDoctor(cmd, args)
	}
	home, err := codexHome()
	if err != nil {
		return err
	}
	root, err := config.IndexRoot(".")
	if err != nil {
		return err
	}
	has, err := store.HasIndex(filepath.Join(root, config.ConfigDirName))
	if err != nil {
		return err
	}
	guide := globalInstructions(home)
	paths := cxPaths()
	exe, _ := os.Executable()
	d := map[string]any{"version": Version, "executable": exe, "path_candidates": paths, "root": root, "index": "missing", "global_guide": guide, "instructions": "missing", "mcp": "missing", "session_hook": "optional"}
	if len(paths) > 1 {
		d["warning"] = "Multiple cx executables on PATH. Check the active version before upgrading."
	}
	if has {
		d["index"] = "present"
		d["freshness"], d["changed_files"] = scan.FreshnessHint(root, 70*time.Millisecond)
	}
	if data, e := os.ReadFile(guide); e == nil {
		if strings.Contains(strings.ReplaceAll(string(data), "\r\n", "\n"), globalGuide) {
			d["instructions"] = "current"
		} else if strings.Contains(string(data), startMarker) {
			d["instructions"] = "outdated"
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if data, e := os.ReadFile(filepath.Join(home, "config.toml")); e == nil {
		var settings struct {
			Servers map[string]struct {
				Command string
				Args    []string
				Enabled *bool
			} `toml:"mcp_servers"`
		}
		if err := toml.Unmarshal(data, &settings); err != nil {
			return fmt.Errorf("read Codex config: %w", err)
		}
		if cfg, ok := settings.Servers["cortex"]; ok {
			d["mcp_executable"] = cfg.Command
			d["mcp"] = "custom configuration"
			if cfg.Enabled != nil && !*cfg.Enabled {
				d["mcp"] = "disabled"
			} else if !filepath.IsAbs(cfg.Command) {
				d["mcp"] = "ambiguous executable"
			} else if info, err := os.Stat(cfg.Command); err != nil || !info.Mode().IsRegular() {
				d["mcp"] = "missing executable"
			} else if len(cfg.Args) == 3 && cfg.Args[0] == "serve" && cfg.Args[1] == "--read-only" && cfg.Args[2] == restrictedTools {
				d["mcp"] = "configured (restricted stdio)"
			}
		}
		if strings.Contains(string(data), "--session-hook") {
			d["session_hook"] = "configured, subject to Codex trust"
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	// Probe tool registration in-process. Diagnostics never execute a config command.
	srv, err := mcp.New(mcp.Config{ReadOnly: true, Tools: append(append([]string{}, mcp.DefaultTools...), "cx_diff")})
	if err != nil {
		return err
	}
	defer srv.Close()
	if err := srv.Probe(cmd.Context()); err != nil {
		return fmt.Errorf("local MCP protocol: %w", err)
	}
	d["local_probe"] = "tools/list passed"
	d["client_connection"] = "unknown (check the client tool list)"
	d["client_query"] = "unverified (call cx_context in the client and compare its root)"
	d["cli_ready"] = has
	d["local_tools"] = srv.ListTools()
	if usage := metrics.Usage(); usage != nil {
		d["local_usage"] = usage
	}
	if d["instructions"] != "current" || d["mcp"] == "missing" {
		d["next"] = "cx setup --global"
	} else if !has {
		d["next"] = "cx scan"
	} else {
		d["next"] = "cx --for-agents"
	}
	return writeReport(cmd, d, outputFormat)
}
