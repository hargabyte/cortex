package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cxcontext "github.com/anthropics/cx/internal/context"
)

func TestTaskContinuity(t *testing.T) {
	cache := t.TempDir()
	for _, key := range []string{"XDG_CACHE_HOME", "LOCALAPPDATA", "HOME"} {
		t.Setenv(key, cache)
	}
	p := loginProject(t)
	p.write("security_test.go", "package sample\nfunc TestSession() {Login()}\n")
	p.cx("refresh")
	var b cxcontext.Brief
	out := p.cx("fix login", "--remember", "--format=json")
	if err := json.Unmarshal([]byte(out), &b); err != nil || len(b.Matches) == 0 || b.Matches[0].Confidence != "high" || len(b.Tests) != 1 || !strings.Contains(b.Tests[0], "security_test.go") {
		t.Fatal(out, err)
	}
	if info := p.cx("--for-agents"); !strings.Contains(info, "--resume") || strings.Contains(info, "fix login") {
		t.Fatal(info)
	}
	other := newProject(t)
	other.run(1, "", "--resume")
	p.write("auth.go", "package sample\n\nfunc Login() bool { return false }\n")
	out = p.cx("--resume", "--format=json")
	b = cxcontext.Brief{}
	if err := json.Unmarshal([]byte(out), &b); err != nil || b.Freshness != "stale" || len(b.Matches) == 0 || b.Matches[0].Pending != "modified" || len(b.Next) != 0 || len(b.Warnings) == 0 {
		t.Fatal(out, err)
	}
	p.cx("refresh")
	out = p.cx("--resume", "--format=json")
	b = cxcontext.Brief{}
	if err := json.Unmarshal([]byte(out), &b); err != nil || b.Freshness != "current" || len(b.Changes) == 0 || b.Since == "" {
		t.Fatal(out, err)
	}
	p.write("security_test.go", "package sample\nfunc TestDifferentName() {}\n")
	p.cx("refresh")
	b = brief(t, p, "--resume")
	var found bool
	for _, c := range b.Changes {
		if c.Name == "TestDifferentName" {
			found = true
		}
	}
	if !found {
		t.Fatalf("lost related test on resume: %+v", b)
	}
	p.cx("--forget")
	p.run(1, "", "--resume")
}

func TestLocalUsageOptIn(t *testing.T) {
	cache := t.TempDir()
	for _, key := range []string{"XDG_CACHE_HOME", "LOCALAPPDATA", "HOME"} {
		t.Setenv(key, cache)
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "cortex", "usage.bin")
	p := newProject(t)
	t.Setenv("CX_USAGE", "")
	p.cx("--for-agents")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	t.Setenv("CX_USAGE", "1")
	p.cx("--for-agents")
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "d" {
		t.Fatal(string(data), err)
	}
}
