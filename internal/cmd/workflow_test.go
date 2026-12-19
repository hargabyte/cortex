package cmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/cx/internal/store"
)

// Invoke the real command in a fresh process, including its flags, output and
// exit code.
func TestCXProcess(t *testing.T) {
	if os.Getenv("CX_TEST_PROCESS") != "1" {
		return
	}
	rootCmd.SetArgs(os.Args[3:])
	Execute()
	os.Exit(0)
}

func TestScanEmbeddingHistory(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	p.cx("scan", "--embed", "--tag", "with-vectors")
	id := p.call("show", `{"name":"Login"}`)["id"].(string)
	p.write("auth.go", strings.Replace(login, "Login()", "Login(name string)", 1))
	p.cx("scan", "--incremental")
	db, err := store.Open(filepath.Join(p.dir, ".cx"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, err := db.EmbeddingCount(); err != nil || n != 0 {
		t.Fatalf("stale embeddings: %d, %v", n, err)
	}
	old, err := db.GetEmbeddingAt(id, "with-vectors")
	if err != nil || len(old.Embedding) != 384 {
		t.Fatalf("missing tagged vector: %v", err)
	}
}

func TestEmbeddingFailureReportsPartialSuccess(t *testing.T) {
	p := newProject(t)
	p.write("auth.go", login)
	t.Setenv("CX_MODEL_DIR", filepath.Join(p.dir, "auth.go"))
	if out := p.run(1, "", "scan", "--quiet", "--embed"); !strings.Contains(out, "embeddings incomplete") {
		t.Fatal(out)
	}
	if got := p.call("show", `{"name":"Login"}`); got["name"] != "Login" {
		t.Fatal(got)
	}
}

func TestMultiwordSymbolRanking(t *testing.T) {
	p := newProject(t)
	p.write("session.go", "package sample\ntype session struct{}\nfunc runSessionRecovery() {}\n")
	p.cx("scan")
	out := p.call("context", `{"smart":"fix session recovery"}`)
	if points, ok := out["entry_points"].([]any); !ok || len(points) == 0 || points[0].(map[string]any)["name"] != "runSessionRecovery" {
		t.Fatal(out)
	}
}

type project struct {
	t   *testing.T
	dir string
}

func newProject(t *testing.T) project {
	p := project{t, t.TempDir()}
	p.git("init", "-q")
	p.git("config", "core.autocrlf", "false")
	return p
}
func (p project) write(name, content string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(content), 0644); err != nil {
		p.t.Fatal(err)
	}
}
func (p project) git(args ...string) {
	p.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = p.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		p.t.Fatalf("git %v: %v %s", args, err, out)
	}
}
func (p project) run(code int, input string, args ...string) string {
	p.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		p.t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{"-test.run=^TestCXProcess$", "--"}, args...)...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "CX_TEST_PROCESS=1", "CX_DAEMON_CHILD=1")
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
		p.t.Fatalf("cx %v: expected exit %d, got %v: %s", args, code, err, out)
	}
	return string(out)
}
func (p project) cx(args ...string) string { p.t.Helper(); return p.run(0, "", args...) }
func (p project) call(tool, args string) map[string]any {
	p.t.Helper()
	out := p.cx("call", tool, args)
	var result map[string]any
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		p.t.Fatalf("invalid JSON: %s", out)
	}
	return result
}

const login = "package sample\nfunc Login() bool { return true }\n"
const caller = "package sample\nfunc BeforeLogin() bool { return Login() }\n"

func loginProject(t *testing.T) project {
	p := newProject(t)
	p.write("a.go", caller)
	p.write("auth.go", login)
	p.git("add", "a.go", "auth.go")
	p.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgSign=false", "commit", "-qm", "baseline")
	p.cx("scan")
	return p
}
func TestRescanEdgesAndRestore(t *testing.T) {
	p := loginProject(t)
	show := func(name string) map[string]any { return p.call("show", `{"name":"`+name+`"}`) }
	if got := show("Login"); got["name"] != "Login" || got["id"] == nil {
		t.Fatal(got)
	}
	if show("BeforeLogin")["calls"] == nil {
		t.Fatal("missing initial call")
	}
	p.write("a.go", strings.Replace(caller, "return Login()", "return false", 1))
	p.cx("scan")
	if got := show("BeforeLogin"); got["calls"] != nil {
		t.Fatalf("stale call: %v", got)
	}
	p.write("a.go", caller)
	p.cx("scan", "--incremental")
	if got := show("BeforeLogin"); got["calls"] == nil {
		t.Fatalf("missing call to skipped file: %v", got)
	}
	p.write("a.go", caller+"func NewCaller() bool { return Login() }\n")
	p.cx("scan", "--incremental")
	if show("NewCaller")["calls"] == nil {
		t.Fatal("new caller not linked")
	}
	if err := os.Remove(filepath.Join(p.dir, "auth.go")); err != nil {
		t.Fatal(err)
	}
	p.cx("scan", "--incremental")
	if show("NewCaller")["calls"] != nil {
		t.Fatal("dependency on deleted file")
	}
	p.write("auth.go", login)
	p.cx("scan", "--incremental")
	if show("Login")["name"] != "Login" || show("NewCaller")["calls"] == nil {
		t.Fatal("restored definition or callers missing")
	}
}
func TestStagedGuardAndDrift(t *testing.T) {
	p := loginProject(t)
	if c := p.call("diff", "{}")["changes"].([]any); len(c) != 0 {
		t.Fatal(c)
	}
	p.write("auth.go", strings.Replace(login, "Login()", "Login(name string)", 1))
	p.git("add", "auth.go")
	if got := p.call("guard", `{"all":true}`); got["status"] != "fail" {
		t.Fatal(got)
	}
	if got := p.call("safe", `{"target":"auth.go"}`)["safety_assessment"].(map[string]any); got["drift_detected"] != true {
		t.Fatal(got)
	}
	p.write("new file.go", "package sample\nfunc New() {}\n")
	if c := p.call("diff", `{"detailed":true}`)["changes"].([]any); len(c) != 2 || c[0].(map[string]any)["status"] != "modified" || c[1].(map[string]any)["status"] != "added" {
		t.Fatal(c)
	}
	p.write("auth.go", login)
	for _, args := range []string{"{}", `{"all":true}`} {
		if got := p.call("guard", args); got["status"] != "fail" {
			t.Fatalf("staged change hidden: %v", got)
		}
	}
	if out := p.run(2, "", "check", "--format=json"); !strings.Contains(out, "signature_change") {
		t.Fatal(out)
	}
	if got := p.call("guard", `{"staged":false}`); got["status"] != "pass" {
		t.Fatal(got)
	}
	p.git("rm", "--cached", "-f", "auth.go")
	if got := p.call("guard", "{}"); got["status"] != "fail" {
		t.Fatal(got)
	}
}
func TestTargetBudgetAndRepositoryBoundary(t *testing.T) {
	p := loginProject(t)
	full := p.call("context", `{"target":"auth.go"}`)
	if full["relevant"].(map[string]any)["BeforeLogin"] == nil {
		t.Fatal(full)
	}
	tiny := p.call("context", `{"target":"auth.go","budget":10}`)
	if tiny["context"].(map[string]any)["tokens_used"].(float64) > 10 || tiny["excluded"] == nil {
		t.Fatal(tiny)
	}
	if out := p.cx("--for", "auth.go", "--format=json"); !strings.Contains(out, "BeforeLogin") {
		t.Fatal(out)
	}
	p.git("init", "-q", "nested")
	p.dir = filepath.Join(p.dir, "nested")
	if out := p.run(1, "", "call", "find", `{"pattern":"Login"}`); !strings.Contains(out, "cx scan") {
		t.Fatal(out)
	}
}

func TestAgentDiscoveryWithoutIndex(t *testing.T) {
	p := newProject(t)
	var info session
	start := p.cx("--for-agents")
	if err := json.Unmarshal([]byte(start), &info); err != nil || info.Index != "missing" || info.Start != "cx scan" || len(start) > 1024 {
		t.Fatal(start)
	}
	if out := p.cx("call", "--list", "safe", "--format=json"); !json.Valid([]byte(out)) || !strings.Contains(out, "cx_safe") || strings.Contains(out, "cx_map") {
		t.Fatal(out)
	}
	if out := p.cx("admin", "serve", "--list-tools"); !strings.Contains(out, "cx_guard") || out != p.cx("serve", "--list-tools") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".cx")); !os.IsNotExist(err) {
		t.Fatalf("discovery modified the repository: %v", err)
	}
}

func TestTaskAndNextActions(t *testing.T) {
	p := loginProject(t)
	found := p.call("find", `{"pattern":"login","limit":1}`)
	if results, ok := found["results"].([]any); !ok || len(results) != 1 || results[0].(map[string]any)["name"] != "Login" {
		t.Fatal(found)
	}
	out := p.cx("fix login", "--budget", "1200", "--format=json")
	var task struct {
		Next    []json.RawMessage       `json:"next"`
		Matches []struct{ Name string } `json:"matches"`
	}
	if err := json.Unmarshal([]byte(out), &task); err != nil || len(task.Matches) == 0 || task.Matches[0].Name != "Login" || len(task.Next) != 3 {
		t.Fatal(out)
	}
	var input strings.Builder
	for _, action := range task.Next {
		// Pipe mode expects exactly one complete JSON request per line.
		line, err := json.Marshal(action)
		if err != nil {
			t.Fatal(err)
		}
		input.Write(line)
		input.WriteByte('\n')
	}
	responses := strings.Split(strings.TrimSpace(p.run(0, input.String(), "call", "--pipe")), "\n")
	if len(responses) != len(task.Next) {
		t.Fatal(responses)
	}
	for _, line := range responses {
		var response pipeResponse
		if err := json.Unmarshal([]byte(line), &response); err != nil || response.Error != "" || len(response.Result) == 0 {
			t.Fatal(line)
		}
	}
	root := p.dir
	p.dir = filepath.Join(root, "sub")
	if err := os.Mkdir(p.dir, 0755); err != nil {
		t.Fatal(err)
	}
	var info session
	start := p.cx("--for-agents", "--full")
	if err := json.Unmarshal([]byte(start), &info); err != nil || info.Index != "present" || info.Graph["files"] != 2 || !strings.EqualFold(info.Root, root) {
		t.Fatal(start)
	}
}

func TestSetupPreservesInstructions(t *testing.T) {
	p := newProject(t)
	original := "# Instructions\r\nUse Go.\r\n"
	p.write("AGENTS.md", original)
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(p.dir, "AGENTS.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if out := p.cx("setup"); !strings.Contains(out, "--write") || read() != original {
		t.Fatal(out)
	}
	p.write("CLAUDE.md", startMarker)
	p.run(1, "", "setup", "--target", "both", "--write")
	if read() != original {
		t.Fatal("partial write despite malformed markers")
	}
	p.cx("setup", "--write")
	got := read()
	if got != original+strings.ReplaceAll(agentGuide, "\n", "\r\n")+"\r\n" {
		t.Fatal(got)
	}
	p.cx("setup", "--write")
	if read() != got {
		t.Fatal("duplicate guide")
	}
	p.cx("setup", "--remove", "--write")
	if read() != original {
		t.Fatal(read())
	}
}

func TestBranchSelectionAcrossProcesses(t *testing.T) {
	p := loginProject(t)
	p.cx("branch", "feature/login")
	p.cx("branch", "-c", "feature/login")
	if out := p.cx("branch"); !strings.Contains(out, "* feature/login ") {
		t.Fatal(out)
	}
	p.write("auth.go", login+"func Preview() {}\n")
	p.cx("scan")
	p.cx("branch", "-c", "main")
	if out := p.cx("branch"); !strings.Contains(out, "* main ") {
		t.Fatal(out)
	}
	if got := p.call("find", `{"pattern":"Preview"}`); got["count"] != float64(0) {
		t.Fatal(got)
	}
	p.cx("branch", "-c", "feature/login")
	if got := p.call("find", `{"pattern":"Preview"}`); got["count"] != float64(1) {
		t.Fatal(got)
	}
}

func TestFailedParseRetainsSnapshot(t *testing.T) {
	p := loginProject(t)
	p.write("a.go", "package sample\nfunc Broken( {\n")
	p.run(1, "", "scan", "--incremental")
	if got := p.call("show", `{"name":"BeforeLogin"}`); got["calls"] == nil {
		t.Fatal(got)
	}
	if got := p.call("diff", "{}"); len(got["changes"].([]any)) != 1 {
		t.Fatal(got)
	}
}
func TestScanFromSubdirectory(t *testing.T) {
	p := loginProject(t)
	root := p.dir
	p.dir = filepath.Join(root, "feature")
	if err := os.Mkdir(p.dir, 0755); err != nil {
		t.Fatal(err)
	}
	p.write("feature.go", "package sample\nfunc Feature() {}\n")
	p.cx("scan")
	if _, err := os.Stat(filepath.Join(p.dir, ".cx")); !os.IsNotExist(err) {
		t.Fatal("unexpected second index")
	}
	p.dir = root
	for _, name := range []string{"Feature", "Login"} {
		if got := p.call("show", `{"name":"`+name+`"}`); got["name"] != name {
			t.Fatal(got)
		}
	}
}

func TestLiveMCPRefresh(t *testing.T) {
	p := loginProject(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCXProcess$", "--", "serve", "--tools=find,context")
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), "CX_TEST_PROCESS=1", "CX_DAEMON_CHILD=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("server: %v", err)
		}
	}()
	dec := json.NewDecoder(out)
	send := func(line string) {
		t.Helper()
		if _, err := in.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() string {
		t.Helper()
		var response json.RawMessage
		if err := dec.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(response), `"error":`) {
			t.Fatal(string(response))
		}
		return string(response)
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	recv()
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"cx_find","arguments":{"pattern":"login"}}}`)
	if out := recv(); !strings.Contains(out, "BeforeLogin") || strings.Contains(out, "cx_show") {
		t.Fatal(out)
	}
	p.write("a.go", "package sample\nfunc AfterLogin() bool { return Login() }\n")
	send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cx_context","arguments":{"smart":"fix login","refresh":true}}}`)
	if out := recv(); !strings.Contains(out, "freshness") || strings.Contains(out, "cx_show") {
		t.Fatal(out)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cx_find","arguments":{"pattern":"login"}}}`)
	if out := recv(); !strings.Contains(out, "AfterLogin") || strings.Contains(out, "BeforeLogin") {
		t.Fatal(out)
	}
}
