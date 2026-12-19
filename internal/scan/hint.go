package scan

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/exclude"
	"github.com/anthropics/cx/internal/parser"
)

// Hints are disposable. Only CompareScan's content hashes prove freshness.
// No Dolt locks, source reads or Git subprocesses on session startup.
type stamp struct{ Size, Modified int64 }

func fileStamp(info os.FileInfo) stamp { return stamp{info.Size(), info.ModTime().UnixNano()} }

const manifestName = "session-files.json"

func saveHint(dir string, files map[string]stamp) {
	tmp, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(files)
	if closeErr := tmp.Close(); err == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), filepath.Join(dir, manifestName))
	}
}

// FreshnessHint checks the index at startup for added, modified or deleted
// source files. A missing, truncated or over-budget walk never means current.
func FreshnessHint(root string, budget time.Duration) (string, int) {
	deadline := time.Now().Add(budget)
	path := filepath.Join(root, config.ConfigDirName, manifestName)
	info, err := os.Lstat(path)
	if branch, e := os.Stat(filepath.Join(root, config.ConfigDirName, "cortex", ".cx-branch")); e == nil && (err != nil || branch.ModTime().After(info.ModTime())) {
		return "unknown", 0
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return "unknown", 0
	}
	data, err := os.ReadFile(path)
	var files map[string]stamp
	if err != nil || json.Unmarshal(data, &files) != nil || files == nil {
		return "unknown", 0
	}
	cfg, err := config.Load(root)
	if err != nil {
		return "unknown", 0
	}
	patterns := append(cfg.Scan.Exclude, exclude.DetectAutoExcludes(root).Directories...)
	changed := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return os.ErrDeadlineExceeded
		}
		if d.IsDir() {
			if path != root && exclude.Dir(path, root, patterns) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || parser.LanguageFromExtension(filepath.Ext(path)) == "" || exclude.File(path, root, patterns) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		st, err := d.Info()
		if err != nil {
			return err
		}
		if prev, ok := files[rel]; !ok || prev != fileStamp(st) {
			changed++
		}
		delete(files, rel)
		return nil
	})
	if err != nil {
		return "unknown", 0
	}
	changed += len(files)
	if changed > 0 {
		return "stale", changed
	}
	return "likely_current", 0
}
