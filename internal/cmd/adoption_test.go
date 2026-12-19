package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobalSetupRoundtrip(t *testing.T) {
	p := newProject(t)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := filepath.Join(home, "config.toml")
	original := "# preserve formatting\r\n[mcp_servers.other]\r\ncommand = 'elsewhere'\r\n"
	if err := os.WriteFile(config, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	args := []string{"setup", "--global", "--agent", "codex"}
	if out := p.cx(args...); !strings.Contains(out, "--read-only") || read(config) != original {
		t.Fatal(out)
	}
	args = append(args, "--write")
	p.cx(args...)
	installed := read(config)
	if !strings.HasPrefix(installed, original) || !strings.Contains(installed, restrictedTools) || strings.Contains(installed, "SessionStart") {
		t.Fatal(installed)
	}
	guide := filepath.Join(home, "AGENTS.md")
	if !strings.Contains(read(guide), "cx --for-agents") {
		t.Fatal(read(guide))
	}
	p.cx(args...)
	if read(config) != installed {
		t.Fatal("non-idempotent setup")
	}
	var doctor map[string]any
	if err := json.Unmarshal([]byte(p.cx("doctor", "--format=json")), &doctor); err != nil || doctor["instructions"] != "current" || doctor["mcp"] != "configured (restricted stdio)" {
		t.Fatal(doctor, err)
	}
	p.cx(append(args, "--remove")...)
	if read(config) != original || read(guide) != "" {
		t.Fatal("failed rollback")
	}
}

func TestHookConfigRoundtrip(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "cx")
	block, err := codexBlock(exe, true)
	if err != nil {
		t.Fatal(err)
	}
	settings := []byte("# another integration\n[[hooks.SessionStart]]\nmatcher='startup'\n[[hooks.SessionStart.hooks]]\ntype='command'\ncommand='echo hello'\n")
	data, err := updateCodex(settings, block, false)
	if err != nil {
		t.Fatal(err)
	}
	next, err := updateCodex(data, block, false)
	if err != nil || string(data) != string(next) {
		t.Fatal(err)
	}
	clean, err := updateCodex(data, "", true)
	if err != nil || string(clean) != string(settings) {
		t.Fatal(err)
	}
}

func TestProtectUnmanagedSettings(t *testing.T) {
	block, err := codexBlock(filepath.Join(t.TempDir(), "cx"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"[mcp_servers.cortex]\ncommand='other'\n", "bad=[", mcpBegin, strings.Replace(block, "--read-only", "--other", 1)} {
		if _, err := updateCodex([]byte(text), block, false); err == nil {
			t.Fatal(text)
		}
	}
}
func TestSessionHintAndHook(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	p.cx("scan")
	check := func(want string) {
		var s session
		if err := json.Unmarshal([]byte(p.cx("--for-agents")), &s); err != nil || s.Freshness != want {
			t.Fatal(s, err)
		}
	}
	check("likely_current")
	p.write("new.go", "package sample\nfunc NewThing(){}")
	check("stale")
	p.write(".cx/PRIME.md", "Do not insert this")
	hook := p.cx("--session-hook")
	if strings.Contains(hook, "insert") || !strings.Contains(hook, "SessionStart") || !json.Valid([]byte(hook)) {
		t.Fatal(hook)
	}
	p.cx("refresh")
	check("likely_current")
	if err := os.Remove(filepath.Join(p.dir, "auth.go")); err != nil {
		t.Fatal(err)
	}
	check("stale")
}
