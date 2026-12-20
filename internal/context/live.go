package context

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
)

// A short-lived view of only the files changed since the last scan.
// No live identifier gets advertised as an addressable database row.
type workingView struct {
	root, target                  string
	replacedFiles                 map[string]bool
	entities                      []*store.Entity
	count, bytes, failed, skipped int
}

func workingFiles(root, target string) *workingView {
	if filepath.IsAbs(target) {
		if rel, err := filepath.Rel(root, target); err == nil {
			target = rel
		}
	}
	return &workingView{root: root, target: strings.TrimPrefix(filepath.ToSlash(target), "./"), replacedFiles: map[string]bool{}}
}
func (v *workingView) replaced(file string) bool { return v != nil && v.replacedFiles[file] }
func (v *workingView) rows() []*store.Entity {
	if v == nil {
		return nil
	}
	return v.entities
}

// inspect parses incomplete working edits conservatively. On a parse error
// fall back to the previous scan and keep a warning for the caller.
func (v *workingView) inspect(file string, source []byte) {
	// Reserve space for a specific target even in a large refactor.
	if len(source) > 1<<20 || ((v.count >= 32 || v.bytes+len(source) > 2<<20) && file != v.target) {
		v.skipped++
		return
	}
	v.count++
	v.bytes += len(source)
	rows, err := scan.ReadSymbols(v.root, file, source)
	if err != nil {
		v.failed++
		return
	}
	v.replacedFiles[file] = true
	for _, row := range rows {
		if row.EntityType == "import" {
			continue
		}
		row.ID = "worktree:" + row.ID
		v.entities = append(v.entities, row)
	}
}
func (v *workingView) warnings() []string {
	var out []string
	if v.failed > 0 {
		out = append(out, fmt.Sprintf("%d pending files have parse errors. Check source before using indexed locations.", v.failed))
	}
	if v.skipped > 0 {
		out = append(out, fmt.Sprintf("%d pending files exceed live preview limits. Review cx changes before refreshing.", v.skipped))
	}
	return out
}

func (v *workingView) resolve(db *store.Store, target string) ([]*store.Entity, error) {
	base, err := ResolveForTarget(db, target)
	if len(v.replacedFiles) == 0 {
		return base, err
	}
	var result []*store.Entity
	for _, row := range v.entities {
		file := row.FilePath
		glob, _ := path.Match(v.target, file)
		if file == v.target || v.target == "." || glob || strings.HasPrefix(file, strings.TrimSuffix(v.target, "/")+"/") || strings.EqualFold(row.Name, v.target) {
			result = append(result, row)
		}
	}
	for _, e := range base {
		if !v.replaced(e.FilePath) {
			result = append(result, e)
		}
	}
	if len(result) > 0 {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %s", ErrNoTarget, target)
}
