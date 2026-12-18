package cmd

import (
	"bytes"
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

Start code exploration with ` + "`cx --smart \"<task>\" --budget 1200`" + `. Follow the returned next actions.
For a known file use ` + "`cx --for <path>`" + `. Check impact with ` + "`cx check <path>`" + ` before editing.
Run ` + "`cx`" + ` after context loss. If the index is missing, run ` + "`cx scan`" + `. Verify changes with tests.
` + endMarker

func init() {
	cmd := &cobra.Command{Use: "setup", Short: "Preview or install a short Cortex reminder for coding agents", Args: cobra.NoArgs, RunE: runSetup,
		Example: "  cx setup\n  cx setup --write\n  cx setup --target both --write\n  cx setup --remove --write"}
	cmd.Flags().String("target", "agents", "Instruction files to manage (agents, claude, both)")
	cmd.Flags().Bool("write", false, "Apply the preview in the current directory")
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
	type plan struct {
		path string
		data []byte
		mode os.FileMode
	}
	var plans []plan
	for _, name := range names {
		info, err := os.Lstat(name)
		mode := os.FileMode(0644)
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
		updated, err := updateGuide(original, remove)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if bytes.Equal(original, updated) {
			fmt.Fprintln(cmd.OutOrStdout(), "Unchanged", name)
			continue
		}
		plans = append(plans, plan{name, updated, mode})
	}
	if !write {
		for _, p := range plans {
			fmt.Fprintln(cmd.OutOrStdout(), "Would update", p.path)
		}
		if len(plans) > 0 {
			if !remove {
				fmt.Fprintln(cmd.OutOrStdout(), agentGuide)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Preview only. Repeat with --write to apply.")
		}
		return nil
	}
	for _, p := range plans {
		if err := writeGuide(p.path, p.data, p.mode); err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Updated", p.path)
	}
	return nil
}

func updateGuide(data []byte, remove bool) ([]byte, error) {
	text := string(data)
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	block := strings.ReplaceAll(agentGuide, "\n", nl)
	i, j := strings.Index(text, startMarker), strings.Index(text, endMarker)
	if i < 0 && j < 0 {
		if remove {
			return data, nil
		}
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += nl
		}
		return []byte(text + block + nl), nil
	}
	if i < 0 || j < i || strings.Count(text, startMarker) != 1 || strings.Count(text, endMarker) != 1 {
		return nil, fmt.Errorf("ambiguous Cortex markers, leaving file untouched")
	}
	rest := text[j+len(endMarker):]
	if remove {
		block = ""
		rest = strings.TrimPrefix(rest, nl)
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
