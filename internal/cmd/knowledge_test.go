package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEvidenceAndFlow(t *testing.T) {
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, t.TempDir())
	}
	p := loginProject(t)
	p.write("api.go", "package sample\nfunc Checkout() bool{return BeforeLogin()}\n")
	p.cx("refresh")
	var n struct{ ID string }
	if err := json.Unmarshal([]byte(p.cx("remember", "Login uses a rotating session", "--for", "auth.go", "--format=json")), &n); err != nil || n.ID == "" {
		t.Fatal(err, n)
	}
	b := brief(t, p, "how does Checkout work?")
	if len(b.Path) != 3 || !strings.Contains(b.Path[2], "Login auth.go") {
		t.Fatalf("%+v", b)
	}
	if b := brief(t, p, "fix login"); len(b.Notes) != 1 || b.Notes[0].Status != "current" {
		t.Fatal(b)
	}
	other := loginProject(t)
	if b := brief(t, other, "fix login"); len(b.Notes) > 0 {
		t.Fatal("cross-project note")
	}
	p.write("auth.go", strings.Replace(login, "true", "false", 1))
	p.run(1, "", "remember", "edited", "--for", "auth.go")
	if b := brief(t, p, "how does Checkout work?"); len(b.Path) > 2 {
		t.Fatal("path includes stale step")
	}
	for i := 0; i < 2; i++ {
		if b := brief(t, p, "fix login"); len(b.Notes) != 1 || b.Notes[0].Status != "needs_review" {
			t.Fatalf("%+v", b)
		}
		if i == 0 {
			p.cx("refresh")
		}
	}
	if out := p.cx("remember", "checkout conventions", "--format=json"); !strings.Contains(out, "unverified") {
		t.Fatal(out)
	}
	if out := p.cx("remember", "BeforeLogin is a wrapper", "--format=json"); !strings.Contains(out, "a.go") {
		t.Fatal(out)
	}
	p.run(1, "", "remember", "--forget", "../file")
	p.cx("remember", "--forget", n.ID)
	if strings.Contains(p.cx("remember", "--list"), "rotating") {
		t.Fatal("forgotten note")
	}
}
