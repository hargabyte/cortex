package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthropics/cx/internal/store"
)

func TestCoEditsRequireConsecutiveScans(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".cx")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	files := func(hash string) []*store.FileIndex {
		return []*store.FileIndex{{FilePath: "a.go", ScanHash: hash}, {FilePath: "b.go", ScanHash: hash}}
	}
	change := func(before, after string) {
		recordEdits(dir, before, after, files(before), store.ScanUpdate{Files: files(after)})
	}
	change("a", "b")
	change("b", "c")
	if len(Companions(dir, "c", "a.go", nil)) != 1 || len(Companions(dir, "b", "a.go", nil)) != 0 || len(Companions(dir, "c", "a.go", map[string]string{"b.go": "removed"})) != 0 {
		t.Fatal("incorrect revision or pending filter")
	}
	change("other", "d")
	if len(Companions(dir, "d", "a.go", nil)) != 0 {
		t.Fatal("history crossed branches")
	}
}
