package scan

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/anthropics/cx/internal/store"
)

// This disposable cache follows only consecutive successful Dolt scan commits.
// A branch switch, restore, or missing cache discards unrelated observations.
type editWindow struct {
	Head   string
	Groups [][]string
}

// Companion is a frequent co-edit in the current scan history.
type Companion struct {
	File  string `json:"file" yaml:"file"`
	Scans int    `json:"scans" yaml:"scans"`
}

func edits(dir, rev string) editWindow {
	f, err := os.Open(filepath.Join(dir, "cochanges.json"))
	if err != nil {
		return editWindow{}
	}
	defer f.Close()
	var w editWindow
	if json.NewDecoder(io.LimitReader(f, 256<<10)).Decode(&w) != nil || rev == "" || w.Head != rev || len(w.Groups) > 12 {
		return editWindow{}
	}
	return w
}

// recordEdits learns which files change together. Ignore large patches to
// avoid counting mechanical edits as relationships.
func recordEdits(dir, before, after string, indexed []*store.FileIndex, u store.ScanUpdate) {
	old := make(map[string]string, len(indexed))
	for _, f := range indexed {
		old[f.FilePath] = f.ScanHash
	}
	var paths []string
	for _, f := range u.Files {
		if old[f.FilePath] != f.ScanHash {
			paths = append(paths, f.FilePath)
		}
	}
	w := edits(dir, before)
	w.Head = after
	if len(paths)+len(u.Removed) > 24 {
		paths = nil
	}
	sort.Strings(paths)
	w.Groups = append(w.Groups, paths)
	if len(w.Groups) > 12 {
		w.Groups = w.Groups[1:]
	}
	f, err := os.CreateTemp(dir, ".cochanges-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(w)
	if f.Close() == nil && err == nil {
		_ = os.Rename(f.Name(), filepath.Join(dir, "cochanges.json"))
	}
}

// Companions ranks repeated co-edits separately from static graph evidence.
func Companions(dir, rev, file string, pending map[string]string) []Companion {
	counts := map[string]int{}
	for _, group := range edits(dir, rev).Groups {
		if len(group) > 24 || !slices.Contains(group, file) {
			continue
		}
		for _, other := range group {
			if other != file && pending[other] == "" && filepath.IsLocal(other) {
				counts[other]++
			}
		}
	}
	var out []Companion
	for other, n := range counts {
		if n >= 2 {
			if fi, err := os.Stat(filepath.Join(filepath.Dir(dir), other)); err == nil && fi.Mode().IsRegular() {
				out = append(out, Companion{other, n})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scans != out[j].Scans {
			return out[i].Scans > out[j].Scans
		}
		return out[i].File < out[j].File
	})
	return out[:min(len(out), 3)]
}
