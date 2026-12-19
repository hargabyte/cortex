package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHomeManifestDoesNotClaimNestedProjects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	for _, name := range []string{".cx", ".git", "work"} {
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "package.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "work")
	t.Chdir(work)
	for _, root := range []func(string) (string, error){ProjectRoot, IndexRoot} {
		if got, err := root("."); err != nil || got != work {
			t.Fatal(got, err)
		}
	}
}

func TestUnindexedModuleBoundary(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Dir(root))
	t.Setenv("USERPROFILE", filepath.Dir(root))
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
