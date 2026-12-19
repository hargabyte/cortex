package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnindexedModuleBoundary(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "service")
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectRoot(src); err != nil || got != dir {
		t.Fatal(got, err)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectRoot(src); err != nil || got != root {
		t.Fatal(got, err)
	}
}
