package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

const startMarker = "<!-- cortex:start -->"
const endMarker = "<!-- cortex:end -->"
const agentGuide = startMarker + `
## Cortex

Start or resume with ` + "`cx`" + `. Follow its menu or ask ` + "`cx \"<task>\"`" + ` for locations and next actions.
Use ` + "`cx check <path>`" + ` before editing. Review unscanned edits before ` + "`cx refresh`" + ` updates the baseline.
If the index is missing, run ` + "`cx scan`" + `. Verify changes with tests.
` + endMarker

func init() {
	cmd := &cobra.Command{Use: "setup", Short: "Preview project reminders or global Codex and MCP setup", Args: cobra.NoArgs, RunE: runSetup,
		Example: "  cx setup\n  cx setup --write\n  cx setup --target both --write\n  cx setup --remove --write"}
	cmd.Flags().String("target", "agents", "Instruction files to manage (agents, claude, both)")
	cmd.Flags().Bool("write", false, "Apply the preview")
	cmd.Flags().Bool("global", false, "Configure Codex instructions and restricted stdio MCP across projects")
	cmd.Flags().String("agent", "codex", "Global integration (codex)")
	cmd.Flags().Bool("hook", false, "Also include an optional Codex SessionStart hint (requires --global)")
	cmd.Example += "\n  cx setup --global --agent codex\n  cx setup --global --write\n  cx setup --global --remove --write"
	cmd.Flags().Bool("remove", false, "Remove only the marked Cortex section")
	rootCmd.AddCommand(cmd)
}

func runSetup(cmd *cobra.Command, args []string) error {
	target, _ := cmd.Flags().GetString("target")
	write, _ := cmd.Flags().GetBool("write")
	remove, _ := cmd.Flags().GetBool("remove")
	names := map[string][]string{"agents": {"AGENTS.md"}, "claude": {"CLAUDE.md"}, "both": {"AGENTS.md", "CLAUDE.md"}}[target]
	if len(names) == 0 {
		return fmt.Errorf("target must be agents, claude or both")
	}
	global, _ := cmd.Flags().GetBool("global")
	hook, _ := cmd.Flags().GetBool("hook")
	agent, _ := cmd.Flags().GetString("agent")
	if agent != "codex" || (!global && (hook || cmd.Flags().Changed("agent"))) || (global && cmd.Flags().Changed("target")) {
		return errors.New("use --global --agent codex for Codex, or --target for project guides")
	}
	guide := agentGuide
	var configName, block string
	if global {
		home, err := codexHome()
		if err != nil {
			return err
		}
		configName = filepath.Join(home, "config.toml")
		names = []string{globalInstructions(home), configName}
		guide = globalGuide
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if !remove {
			block, err = codexBlock(exe, hook)
			if err != nil {
				return err
			}
		}
	}
	type plan struct {
		path     string
		data     []byte
		mode     os.FileMode
		original []byte
		existed  bool
	}
	var plans []plan
	for _, name := range names {
		info, err := os.Lstat(name)
		mode := os.FileMode(0644)
		if global {
			mode = 0600
		}
		var original []byte
		if err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing to modify non-regular file %s", name)
			}
			mode = info.Mode().Perm()
			original, err = os.ReadFile(name)
			if err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		var updated []byte
		if name == configName {
			updated, err = updateCodex(original, block, remove)
		} else {
			updated, err = updateBlock(original, remove, startMarker, endMarker, guide)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if bytes.Equal(original, updated) {
			fmt.Fprintln(cmd.OutOrStdout(), "Unchanged", name)
			continue
		}
		plans = append(plans, plan{name, updated, mode, original, info != nil})
	}
	if !write {
		for _, p := range plans {
			fmt.Fprintln(cmd.OutOrStdout(), "Would update", p.path)
		}
		if len(plans) > 0 {
			if !remove {
				fmt.Fprintln(cmd.OutOrStdout(), guide)
				if global {
					fmt.Fprintln(cmd.OutOrStdout(), block)
				}
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Preview only. Repeat with --write to apply.")
		}
		return nil
	}
	if global && len(plans) > 0 {
		if err := os.MkdirAll(filepath.Dir(configName), 0700); err != nil {
			return err
		}
	}
	apply := func(p plan) error {
		current, err := os.ReadFile(p.path)
		if (!p.existed && !os.IsNotExist(err)) || (p.existed && (err != nil || !bytes.Equal(current, p.original))) {
			return fmt.Errorf("file changed during setup: %s", p.path)
		}
		return writeGuide(p.path, p.data, p.mode)
	}
	for i, p := range plans {
		if err := apply(p); err != nil {
			for _, prev := range plans[:i] {
				if current, e := os.ReadFile(prev.path); e != nil || !bytes.Equal(current, prev.data) {
					err = errors.Join(err, fmt.Errorf("cannot roll back changed %s", prev.path))
					continue
				}
				if prev.existed {
					err = errors.Join(err, writeGuide(prev.path, prev.original, prev.mode))
				} else {
					err = errors.Join(err, os.Remove(prev.path))
				}
			}
			return err
		}
	}
	for _, p := range plans {
		fmt.Fprintln(cmd.OutOrStdout(), "Updated", p.path)
	}
	if global && len(plans) > 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "Start a new Codex session to load changes.")
		if hook && !remove {
			fmt.Fprintln(cmd.OutOrStdout(), "Review the SessionStart command in Codex if prompted.")
		}
	}
	return nil
}

// updateBlock preserves user instructions when installing or removing a managed block.
func updateBlock(data []byte, remove bool, startMarker, endMarker, guide string) ([]byte, error) {
	text := string(data)
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	block := strings.ReplaceAll(guide, "\n", nl)
	i, j := strings.Index(text, startMarker), strings.Index(text, endMarker)
	// Remember which separator belongs to us, including across repeated installs.
	separator := "<!-- cortex:joined -->"
	if startMarker == mcpBegin {
		separator = "# cortex:joined"
	}
	if i < 0 && j < 0 {
		if !remove && strings.HasSuffix(text, separator+nl) {
			return nil, fmt.Errorf("unmanaged Cortex separator, leaving file untouched")
		}
		if remove {
			return data, nil
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += nl + separator + nl
		}
		return []byte(text + block + nl), nil
	}
	if i < 0 || j < i || (i > 0 && text[i-1] != '\n') || strings.TrimSpace(strings.SplitN(text[j+len(endMarker):], "\n", 2)[0]) != "" || strings.Count(text, startMarker) != 1 || strings.Count(text, endMarker) != 1 {
		return nil, fmt.Errorf("ambiguous Cortex markers, leaving file untouched")
	}
	rest := text[j+len(endMarker):]
	if remove {
		block = ""
		rest = strings.TrimPrefix(rest, nl)
		if prefix := nl + separator + nl; strings.HasSuffix(text[:i], prefix) {
			i -= len(prefix)
			if rest != "" {
				i += len(nl)
			}
		}
	}
	return []byte(text[:i] + block + rest), nil
}

func writeGuide(name string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".cx-guide-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(mode); err == nil {
		_, err = tmp.Write(data)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), name)
}
