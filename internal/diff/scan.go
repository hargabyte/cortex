package diff

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/exclude"
	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
)

type ScanChange struct {
	Path   string `json:"path" yaml:"path"`
	Status string `json:"status" yaml:"status"`
	Before string `json:"before,omitempty" yaml:"before,omitempty"`
	After  string `json:"after,omitempty" yaml:"after,omitempty"`
}

// CompareScan compares the filesystem with the last scan, independently of Git.
// A non-nil selection checks only the files in an impact analysis.
func CompareScan(root string, db *store.Store, filter string, selection map[string]bool, detailed bool) ([]ScanChange, int, error) {
	return CompareSources(root, db, filter, selection, detailed, nil)
}

// CompareSources compares source hashes with the previous scan, including
// untracked files. It supplies the exact bytes that produced the diff. A reader
// can inspect a pending edit without another stat/read or a second snapshot.
func CompareSources(root string, db *store.Store, filter string, selection map[string]bool, detailed bool, changed func(string, []byte)) ([]ScanChange, int, error) {
	entries, err := db.GetAllFileEntries()
	if err != nil {
		return nil, 0, err
	}
	if len(entries) == 0 {
		meta, err := db.GetLatestScanMetadata()
		if err != nil {
			return nil, 0, err
		}
		if meta == nil {
			return nil, 0, fmt.Errorf("no scan data found: run 'cx scan' first")
		}
	}
	if filter != "" && !filepath.IsLocal(filter) {
		return nil, 0, fmt.Errorf("expected a project-relative filter")
	}
	filter = filepath.ToSlash(filepath.Clean(filter))
	match := func(path string) bool { return filter == "." || path == filter || strings.HasPrefix(path, filter+"/") }
	hashes := map[string]string{}
	paths := map[string]bool{}
	for _, f := range entries {
		hashes[f.FilePath] = f.ScanHash
		if selection == nil && match(f.FilePath) {
			paths[f.FilePath] = true
		}
	}
	if selection != nil {
		paths = selection
	} else {
		cfg, err := config.Load(root)
		if err != nil {
			return nil, 0, err
		}
		patterns := append(cfg.Scan.Exclude, exclude.DetectAutoExcludes(root).Directories...)
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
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
			if match(rel) {
				paths[rel] = true
			}
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	if len(paths) == 0 && filter != "." {
		return nil, 0, fmt.Errorf("no source files match %q", filter)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, 0, err
	}
	defer dir.Close()
	changes := []ScanChange{}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	// Hash at most four files concurrently. Keep callback order stable and
	// finish every worker before closing the root, including on read errors.
	type checked struct {
		change ScanChange
		body   []byte
		err    error
	}
	check := func(path string) checked {
		prev, known := hashes[path]
		c := ScanChange{Path: path, Before: prev}
		content, err := dir.ReadFile(path)
		switch {
		case os.IsNotExist(err):
			c.Status = "removed"
		case err != nil:
			return checked{err: fmt.Errorf("check %s: %w", path, err)}
		default:
			c.After = extract.ComputeFileHash(content)
			if known && prev == c.After {
				return checked{}
			}
			c.Status = "modified"
			if !known {
				c.Status = "added"
			}
		}
		if !detailed {
			c.Before, c.After = "", ""
		}
		return checked{change: c, body: content}
	}
	for len(ordered) > 0 {
		var batch [4]checked
		n := min(len(batch), len(ordered))
		var workers sync.WaitGroup
		for i := 1; i < n; i++ {
			workers.Go(func() { batch[i] = check(ordered[i]) })
		}
		batch[0] = check(ordered[0])
		workers.Wait()
		for _, c := range batch[:n] {
			if c.err != nil {
				return nil, 0, c.err
			}
			if c.change.Status == "" {
				continue
			}
			if changed != nil && c.change.Status != "removed" {
				changed(c.change.Path, c.body)
			}
			changes = append(changes, c.change)
		}
		ordered = ordered[n:]
	}
	return changes, len(paths), nil
}
