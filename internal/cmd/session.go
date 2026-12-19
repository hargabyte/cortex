package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// Bootstrapping should work without an index, including while a server owns it.
// Report index presence separately from graph health. Only --full opens Dolt.
type session struct {
	Freshness    string         `json:"freshness,omitempty" yaml:"freshness,omitempty"`
	ChangedFiles int            `json:"changed_files,omitempty" yaml:"changed_files,omitempty"`
	Version      string         `json:"version" yaml:"version"`
	Executable   string         `json:"executable" yaml:"executable"`
	PathConflict string         `json:"path_conflict,omitempty" yaml:"path_conflict,omitempty"`
	UI           string         `json:"ui" yaml:"ui"`
	Root         string         `json:"root" yaml:"root"`
	Index        string         `json:"index" yaml:"index"`
	Start        string         `json:"start" yaml:"start"`
	Next         []string       `json:"next" yaml:"next"`
	Graph        map[string]int `json:"graph,omitempty" yaml:"graph,omitempty"`
	Keystones    []string       `json:"keystones,omitempty" yaml:"keystones,omitempty"`
}

func runSessionRecovery(cmd *cobra.Command) error {
	cxDir, err := config.FindConfigDir(".")
	if err != nil && !errors.Is(err, config.ErrConfigNotFound) {
		return err
	}
	root, err := config.ProjectRoot(".")
	if err != nil {
		return err
	}
	if cxDir != "" {
		root = filepath.Dir(cxDir)
		if !forAgents && !contextFull && outputFormat == "yaml" {
			content, err := os.ReadFile(filepath.Join(cxDir, "PRIME.md"))
			if err == nil {
				_, err = cmd.OutOrStdout().Write(content)
				return err
			}
			if !os.IsNotExist(err) {
				return err
			}
		}
	}
	info := session{Version: Version, Root: root, Index: "missing", Start: "cx scan", Next: []string{`cx "<task>"`, "cx setup"}}
	info.Executable, _ = os.Executable()
	info.UI = "cx --ui"
	if path, err := exec.LookPath("cx"); err == nil {
		a, ea := os.Stat(info.Executable)
		b, eb := os.Stat(path)
		if ea == nil && eb == nil && !os.SameFile(a, b) {
			info.PathConflict = path
		}
	}
	if cxDir != "" {
		exists, err := store.HasIndex(cxDir)
		if err != nil {
			return err
		}
		if exists {
			info.Index = "present"
			info.Start = `cx "<task>" --budget 1200`
			info.Next = []string{"cx --for <path>", "cx check <path>", "cx --since <tag>", "cx refresh", "cx call --list"}
			info.Freshness, info.ChangedFiles = scan.FreshnessHint(root, 70*time.Millisecond)
			if info.Freshness == "stale" {
				info.Start = "cx check --all"
				info.Next = []string{"cx refresh", `cx "<task>"`, "cx --for <path>"}
			}
			if name, err := bookmarkPath(root); err == nil {
				if st, e := os.Lstat(name); e == nil && st.Mode().IsRegular() {
					info.Next = append([]string{"cx --resume"}, info.Next...)
				}
			}
			if contextFull {
				if err := info.details(cxDir); err != nil {
					return err
				}
			}
		}
	}
	if forAgents || outputFormat == "json" || outputFormat == "jsonl" {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetEscapeHTML(false)
		return enc.Encode(info)
	}
	enc := yaml.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent(2)
	defer enc.Close()
	return enc.Encode(info)
}

func (info *session) details(cxDir string) error {
	db, err := store.Open(cxDir)
	if err != nil {
		return err
	}
	defer db.Close()
	files, err := db.CountFileIndex()
	if err != nil {
		return err
	}
	symbols, err := db.CountEntities(store.EntityFilter{Status: "active"})
	if err != nil {
		return err
	}
	edges, err := db.CountDependencies()
	if err != nil {
		return err
	}
	info.Graph = map[string]int{"files": files, "symbols": symbols, "dependencies": edges}
	if files == 0 {
		info.Index = "empty"
		info.Start = "cx scan"
		return nil
	}
	top, err := db.GetTopByPageRank(5)
	if err != nil {
		return err
	}
	for _, m := range top {
		if e, err := db.GetEntity(m.EntityID); err == nil && e.Status == "active" {
			info.Keystones = append(info.Keystones, fmt.Sprintf("%s @ %s", e.Name, formatStoreLocation(e)))
		}
	}
	return nil
}
