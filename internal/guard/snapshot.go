package guard

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/parser"
)

type snapshot struct {
	path, source string
	content      []byte
	deleted      bool
}

func readChanges(root string, opts Options) ([]snapshot, error) {
	var out []snapshot
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}
		return data, nil
	}
	add := func(name, source string, deleted bool) error {
		if !filepath.IsLocal(name) {
			return fmt.Errorf("expected project-relative path: %q", name)
		}
		if parser.LanguageFromExtension(filepath.Ext(name)) == "" {
			return nil
		}
		item := snapshot{path: filepath.ToSlash(filepath.Clean(name)), source: source, deleted: deleted}
		if !deleted {
			var err error
			if source == "index" {
				item.content, err = git("show", ":./"+item.path)
			} else {
				item.content, err = dir.ReadFile(item.path)
			}
			if err != nil {
				return fmt.Errorf("read %s from %s: %w", name, source, err)
			}
		}
		out = append(out, item)
		return nil
	}
	if len(opts.Files) > 0 {
		for _, name := range opts.Files {
			if err := add(name, "worktree", false); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	// Inspect both snapshots for --all. A working copy can undo a staged edit.
	for _, source := range []string{"index", "worktree"} {
		if !opts.All && (source == "index") != opts.Staged {
			continue
		}
		args := []string{"diff", "--name-status", "--no-renames", "-z", "--relative"}
		if source == "index" {
			args = append(args, "--cached")
		}
		data, err := git(append(args, "--", ".")...)
		if err != nil {
			return nil, err
		}
		parts := bytes.Split(data, []byte{0})
		for i := 0; i+1 < len(parts); i += 2 {
			status, name := string(parts[i]), string(parts[i+1])
			if status == "U" {
				return nil, fmt.Errorf("unmerged file: %s", name)
			}
			if err := add(name, source, status == "D"); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func parseSnapshot(root string, f snapshot) ([]*extract.Entity, error) {
	if f.deleted {
		return nil, nil
	}
	p, err := parser.NewParser(parser.LanguageFromExtension(filepath.Ext(f.path)))
	if err != nil {
		return nil, err
	}
	defer p.Close()
	result, err := p.Parse(f.content)
	if err != nil {
		return nil, err
	}
	defer result.Close()
	if result.HasErrors() {
		return nil, fmt.Errorf("parser found syntax errors")
	}
	result.FilePath = f.path
	nodes, err := extract.WithNodes(result, root)
	if err != nil {
		return nil, err
	}
	out := make([]*extract.Entity, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.Entity)
	}
	return out, nil
}
