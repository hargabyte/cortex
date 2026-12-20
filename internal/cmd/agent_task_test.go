package cmd

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentMissingIndex(t *testing.T) {
	p := newProject(t)
	var info session
	if err := json.Unmarshal([]byte(p.cx("--for-agents", "fix login?")), &info); err != nil || info.Index != "missing" || info.Start != "cx scan" {
		t.Fatal(info, err)
	}
}

func TestAgentQueries(t *testing.T) {
	p := loginProject(t)
	for _, q := range []string{"fix login?", "fix login", "fix login: failure?"} {
		var b struct {
			Root    string
			Matches []struct{ Name string }
		}
		out := p.cx("--for-agents", q)
		if err := json.Unmarshal([]byte(out), &b); err != nil || !strings.EqualFold(filepath.Clean(p.dir), b.Root) || len(b.Matches) == 0 || b.Matches[0].Name != "Login" {
			t.Fatal(q, out, err)
		}
	}
	if !strings.Contains(p.cx("Who calls Login?"), "BeforeLogin") {
		t.Fatal("missing caller")
	}
	if !strings.Contains(p.cx("what breaks if I change auth.go?"), "auth.go") {
		t.Fatal("missing impact")
	}
	if !strings.Contains(p.cx("what tests cover Login?"), "auth.go") {
		t.Fatal("missing target")
	}
	p.run(1, "", "what changed since yesterday?")
	for _, q := range []string{"fix redis connection pooling", "add stripe webhook retries"} {
		b := brief(t, p, q)
		if b.Status != "uncertain" || len(b.Missing) == 0 || len(b.Next) != 0 {
			t.Fatalf("%+v", b)
		}
	}
}

func TestStableMovedIdentity(t *testing.T) {
	p := loginProject(t)
	first := brief(t, p, "--for", "Login").Matches[0]
	p.write("auth.go", "\n\n"+login)
	update := scanReport(t, p, "refresh")
	moved := brief(t, p, "--for", "Login").Matches[0]
	if first.ID != moved.ID || moved.Callers != first.Callers || moved.Callers < 1 || !strings.Contains(moved.Location, ":4") || update.Archived != 0 || update.Added != 0 || update.Files != 1 {
		t.Fatal(first, moved, update)
	}
	p.write("auth.go", "package sample\nfunc Other(){}\nfunc Login() bool {return true}\n")
	p.cx("refresh")
	if p.call("show", `{"name":"Login"}`)["id"] != first.ID {
		t.Fatal("lost original handle")
	}
}
