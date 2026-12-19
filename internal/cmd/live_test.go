package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/diff"
)

func TestManagedSeparator(t *testing.T) {
	for _, s := range []string{"user " + mcpBegin + "\n" + mcpEnd, "# cortex:joined\n", mcpBegin + "\n" + mcpEnd + " user"} {
		if _, err := updateBlock([]byte(s), false, mcpBegin, mcpEnd, "guide"); err == nil {
			t.Fatal(s)
		}
	}
	for _, pair := range [][2]string{{mcpBegin, mcpEnd}, {"<!-- cortex:start -->", "<!-- cortex:end -->"}} {
		for _, input := range []string{"", "original", "a\r\nb", "a\r\n", "a\n", "π"} {
			data := []byte(input)
			for _, remove := range []bool{false, false, true} {
				var err error
				data, err = updateBlock(data, remove, pair[0], pair[1], pair[0]+"\nbody\n"+pair[1])
				if err != nil {
					t.Fatal(err)
				}
			}
			if string(data) != input {
				t.Fatalf("%q -> %q", input, data)
			}
		}
	}
}
func TestRemoveGuideWithAppendedText(t *testing.T) {
	input := "user = 1"
	data, err := updateBlock([]byte(input), false, mcpBegin, mcpEnd, mcpBegin+"\n"+mcpEnd)
	if err != nil {
		t.Fatal(err)
	}
	data, err = updateBlock(append(data, []byte("later = 2")...), true, mcpBegin, mcpEnd, "")
	if err != nil || string(data) != "user = 1\nlater = 2" {
		t.Fatal(string(data), err)
	}
}

func TestPendingSourceWithoutGit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	p := project{t, filepath.Join(home, "project")}
	if err := os.Mkdir(p.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "package.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(p.dir)
	if got, err := config.IndexRoot(p.dir); err != nil || got != p.dir {
		t.Fatal(got, err)
	}
	p.write("auth.go", login)
	p.write("other.go", caller)
	base := scanReport(t, p, "scan")
	p.write("auth.go", "package sample\n\nfunc Login() bool{return false}\n")
	p.write("new.go", "package sample\nfunc IssueTicket() {}\n")
	if err := os.Remove(filepath.Join(p.dir, "other.go")); err != nil {
		t.Fatal(err)
	}
	var page diff.ChangePage
	if err := json.Unmarshal([]byte(p.cx("changes", "--format=json")), &page); err != nil {
		t.Fatal(err)
	}
	if page.Summary.Added != 1 || page.Summary.Modified != 1 || page.Summary.Removed != 1 {
		t.Fatal(page)
	}
	if p.call("diff", `{"max_bytes":1024}`)["summary"].(map[string]any)["files_changed"] != float64(3) {
		t.Fatal("diff differs")
	}
	for _, task := range []string{"Login", "IssueTicket"} {
		b := brief(t, p, "refactor "+task)
		if b.Revision != base.Revision || len(b.Matches) == 0 || b.Matches[0].Name != task || b.Matches[0].ID != "" || len(b.Next) > 0 || b.Matches[0].Pending == "" {
			t.Fatalf("%+v", b)
		}
		if task == "Login" && !strings.Contains(b.Matches[0].Location, ":3") {
			t.Fatal(b)
		}
		for _, m := range b.Matches {
			if m.Name == "BeforeLogin" {
				t.Fatal(m)
			}
		}
	}
}
func TestIncompleteLiveEdit(t *testing.T) {
	p := loginProject(t)
	p.write("auth.go", "package sample\nfunc Login( {")
	b := brief(t, p, "--for", "auth.go")
	if len(b.Matches) == 0 || b.Matches[0].Confidence != "low" || len(b.Next) > 0 || len(b.Warnings) == 0 {
		t.Fatal(b)
	}
}

func TestScanCompanions(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	p.write("caller.go", caller)
	p.cx("scan")
	for _, s := range []string{"// 1\n", "// 2\n"} {
		p.write("auth.go", login+s)
		p.write("caller.go", caller+s)
		p.cx("refresh")
	}
	b := brief(t, p, "--for", "Login")
	if len(b.Companions) != 1 || b.Companions[0].Scans != 2 || len(b.Dependents) != 1 {
		t.Fatalf("%+v", b)
	}
}
