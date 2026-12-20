package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	cxcontext "github.com/anthropics/cx/internal/context"
	"github.com/anthropics/cx/internal/scan"
)

func scanReport(t *testing.T, p project, args ...string) scan.Summary {
	t.Helper()
	var v scan.Summary
	text := p.cx(append(args, "--format=json")...)
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return v
}

func brief(t *testing.T, p project, args ...string) cxcontext.Brief {
	t.Helper()
	var v cxcontext.Brief
	text := p.cx(append(args, "--format=json")...)
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return v
}

func TestRefreshLifecycle(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	if out := scanReport(t, p, "refresh", "--dry-run"); out.Status != "preview" || out.Added != 1 {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".cx")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote to project", err)
	}
	start := scanReport(t, p, "scan", "--tag", "initial")
	if start.Added != 1 || len(start.Revision) != 32 {
		t.Fatal(start)
	}
	if out := p.cx("scan", "-q"); out != "" {
		t.Fatalf("quiet scan: %q", out)
	}
	if out := p.cx("scan", "--format=cgf"); !strings.Contains(out, "No file changes") {
		t.Fatal(out)
	}
	p.write("auth.go", strings.Replace(login, "true", "false", 1))
	old := time.Unix(1500000000, 0)
	if err := os.Chtimes(filepath.Join(p.dir, "auth.go"), old, old); err != nil {
		t.Fatal(err)
	}
	p.write("new.go", caller)
	if out := scanReport(t, p, "catchup", "--dry-run"); out.Added != 1 || out.Updated != 1 {
		t.Fatal(out)
	}
	p.run(1, "", "refresh", "--since", "unknown-tag")
	drift := brief(t, p, "--since", "initial")
	if drift.Freshness != "stale" || drift.ChangedFiles != 2 || len(drift.Changes) != 0 || drift.Revision != start.Revision {
		t.Fatal(drift)
	}
	if out := p.cx("stale", "--format=json"); !strings.Contains(out, "auth.go") || !strings.Contains(out, "new.go") {
		t.Fatal(out)
	}
	sub := p
	sub.dir = filepath.Join(p.dir, "sub")
	if err := os.Mkdir(sub.dir, 0755); err != nil {
		t.Fatal(err)
	}
	updated := scanReport(t, sub, "refresh", "--since", "HEAD")
	if updated.Before != start.Revision || updated.Revision == start.Revision || updated.Added != 1 || updated.Updated != 1 || updated.History == nil || len(updated.History.Changes) != 2 {
		t.Fatal(updated)
	}
	current := scanReport(t, p, "refresh")
	if current.Status != "current" || current.Revision != updated.Revision || current.Files != 0 {
		t.Fatal(current)
	}
	if err := os.Remove(filepath.Join(p.dir, "auth.go")); err != nil {
		t.Fatal(err)
	}
	if v := brief(t, p, "--since", "initial"); v.ChangedFiles != 1 || v.Worktree[0].Status != "removed" {
		t.Fatal(v)
	}
	removed := scanReport(t, p, "refresh", "--since", updated.Revision)
	if removed.Archived != 1 || removed.Removed != 1 || len(removed.History.Changes) != 1 || len(removed.History.Changes[0].Callers) == 0 {
		t.Fatal(removed.History)
	}
	if v := brief(t, p, "--since", "initial", "--for", "auth.go"); len(v.Changes) != 1 || v.Changes[0].Kind != "removed" {
		t.Fatal(v)
	}
	p.run(1, "", "--since", "bad-ref")
}

func TestResumeWithTagsAndBranches(t *testing.T) {
	p := loginProject(t)
	p.write("auth_test.go", "package sample\nfunc TestLogin(){Login()}\n")
	scanReport(t, p, "scan", "--tag", "base")
	p.write("auth.go", "\n\n"+login)
	scanReport(t, p, "scan", "--tag", "moved")
	if v := brief(t, p, "--since", "base"); len(v.Changes) != 0 {
		t.Fatal(v)
	}
	p.cx("branch", "preview")
	p.cx("branch", "-c", "preview")
	p.write("auth.go", "\n\n"+strings.Replace(login, "Login()", "Login(id string)", 1))
	p.write("unrelated.go", "package sample\nfunc UpdateCart(){}\n")
	scanReport(t, p, "scan", "--tag", "changed")
	v := brief(t, p, "fix login", "--since", "moved")
	if len(v.Changes) != 1 || v.Changes[0].Kind != "signature" || v.Changes[0].Signature == v.Changes[0].Previous || len(v.Changes[0].Callers) == 0 || len(v.Changes[0].Tests) == 0 {
		t.Fatalf("%+v", v)
	}
	if b := brief(t, p, "--since", "changed"); len(b.Changes) != 0 || b.Freshness != "current" {
		t.Fatal(b)
	}
	p.cx("branch", "-c", "main")
	if b := brief(t, p, "--since", "base"); len(b.Changes) != 0 || b.ChangedFiles != 2 {
		t.Fatal(b)
	}
}

func TestCompactAndGuided(t *testing.T) {
	p := loginProject(t)
	p.write("a.go", caller+"func CheckLogin() bool {return Login()}\nfunc DoLogin(){Login()}\n")
	p.cx("scan")
	for _, f := range []string{"json", "yaml"} {
		out := p.cx("--for", "auth.go", "--max-bytes=440", "--format="+f)
		if len(out) > 440 || !strings.Contains(out, "next_offset") || !strings.Contains(out, "Login") {
			t.Fatal(len(out), out)
		}
	}
	first := brief(t, p, "--for", "auth.go", "--max-bytes=440")
	if first.NextOffset < 1 || first.Omitted == 0 {
		t.Fatal(first)
	}
	if second := brief(t, p, "--for", "auth.go", "--offset="+strconv.Itoa(first.NextOffset)); second.Matches[0].ID == first.Matches[0].ID {
		t.Fatal(second)
	}
	p.run(1, "", "fix login", "--max-bytes=20")
	p.run(1, "", "sql", "/* x */ AnaLYZe /* note */ TABLE entities")
	if out := p.cx(); !strings.Contains(out, "cx --ui") || strings.Contains(out, "cx >") {
		t.Fatal(out)
	}
	out := p.run(0, "1\nfix login\n1\n0\n2\nauth.go\n0\n4\n0\n5\nq\n", "--ui")
	for _, term := range []string{"Describe a task", "Inspect", "BeforeLogin", "Impact", "current in", "Menu"} {
		if !strings.Contains(out, term) {
			t.Fatal(term, out)
		}
	}
	if args, err := commandArgs(`--for "some folder\auth.go" 'hello world' ; no-shell`); err != nil || !reflect.DeepEqual(args, []string{"--for", `some folder\auth.go`, "hello world", ";", "no-shell"}) {
		t.Fatal(args, err)
	}
	if _, err := commandArgs(`"broken`); err == nil {
		t.Fatal("missing parse error")
	}
}

func TestMCPExplicitRefresh(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	got := p.call("context", `{"refresh":true,"smart":"fix Login","max_bytes":1200}`)
	if got["freshness"] != "current" || got["matches"] == nil {
		t.Fatal(got)
	}
	p.write("a.go", caller)
	data := p.run(0, `{"tool":"context","args":{"target":"auth.go","compact":true}}
{"tool":"context","args":{"target":"auth.go","compact":true,"refresh":true,"since":"HEAD"}}
`, "call", "--pipe")
	lines := strings.Split(strings.TrimSpace(data), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"freshness":"stale"`) || !strings.Contains(lines[1], "BeforeLogin") || !strings.Contains(lines[1], `"freshness":"current"`) {
		t.Fatal(data)
	}
}

func TestCaseAndDuplicateLookup(t *testing.T) {
	p := newProject(t)
	p.write("a.go", "package sample\nfunc login(){}\n")
	p.write("b.go", login)
	p.write("c.go", login)
	p.cx("scan")
	all := p.call("find", `{"pattern":"Login","limit":5}`)
	exact := p.call("find", `{"pattern":"Login","limit":1}`)
	if all["count"] != float64(3) || exact["results"].([]any)[0].(map[string]any)["name"] != "Login" {
		t.Fatal(all, exact)
	}
}

func TestIncrementalRelinksOnlyPotentialGoCallers(t *testing.T) {
	p := loginProject(t)
	p.write("unrelated.go", "package sample\nfunc Other(){}\n")
	v := scanReport(t, p, "refresh")
	if v.Files != 1 || v.Skipped != 2 || v.Added != 1 {
		t.Fatal(v)
	}
	p.write("auth.go", "\n"+login)
	v = scanReport(t, p, "refresh")
	// Moving the definition preserves the edge and no longer reparses its caller.
	if v.Files != 1 || v.Skipped != 2 || v.Archived != 0 || v.Added != 0 {
		t.Fatal(v)
	}
	got := p.call("show", `{"name":"BeforeLogin"}`)
	id := p.call("show", `{"name":"Login"}`)["id"]
	if got["calls"].([]any)[0] != id {
		t.Fatal(got, id)
	}
	p.write("auth.go", strings.Replace(login, "Login", "SignIn", 1))
	v = scanReport(t, p, "refresh")
	if v.Files != 2 || v.Skipped != 1 || v.Archived != 1 || p.call("show", `{"name":"BeforeLogin"}`)["calls"] != nil {
		t.Fatal(v)
	}
}

func TestAmbiguousMoveAndFailedRefresh(t *testing.T) {
	p := newProject(t)
	src := "package sample\nfunc init() {}\nfunc init() {}\n"
	p.write("a.go", src)
	p.cx("scan", "--tag", "first")
	p.write("a.go", "\n"+src)
	p.cx("refresh")
	b := brief(t, p, "--since", "first")
	if len(b.Changes) != 1 || b.Changes[0].Kind != "ambiguous" {
		t.Fatal(b)
	}
	p.write("a.go", "package sample\nfunc Broken( {\n")
	p.run(1, "", "refresh")
	if after := brief(t, p, "--since", "first"); after.Freshness != "stale" || after.Revision != b.Revision {
		t.Fatal(after)
	}
}

func TestEmptyScanAndInvalidConfig(t *testing.T) {
	p := newProject(t)
	start := scanReport(t, p, "scan")
	if next := scanReport(t, p, "refresh"); next.Revision != start.Revision || next.Status != "current" {
		t.Fatal(next)
	}
	if out := p.call("diff", "{}"); len(out["changes"].([]any)) != 0 {
		t.Fatal(out)
	}
	p.write(".cx/config.yaml", "scan: [")
	p.run(1, "", "refresh")
}
