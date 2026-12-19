package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercise the wire protocol and process lifetime. An open server must neither
// retain the DB lock between requests nor try to restart after stdin closes.
func TestRestrictedStdio(t *testing.T) {
	p := newProject(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc := exec.CommandContext(ctx, exe, "-test.run=^TestCXProcess$", "--", "serve", "--read-only", restrictedTools)
	proc.Dir = p.dir
	proc.Env = append(os.Environ(), "CX_TEST_PROCESS=1")
	in, err := proc.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := proc.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	proc.Stderr = &stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if proc.ProcessState == nil {
			cancel()
			_ = proc.Wait()
		}
	}()
	reader := bufio.NewReader(out)
	id := 0
	send := func(method, params string) string {
		t.Helper()
		id++
		if _, err := fmt.Fprintf(in, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":%q,\"params\":%s}\n", id, method, params); err != nil {
			t.Fatal(err)
		}
		line, err := reader.ReadBytes('\n')
		var response struct {
			ID     int
			Result json.RawMessage
		}
		if err != nil || json.Unmarshal(line, &response) != nil || response.ID != id || response.Result == nil {
			t.Fatalf("bad response %q: %v", line, err)
		}
		return string(response.Result)
	}
	send("initialize", `{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`)
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	tools := send("tools/list", "{}")
	if strings.Contains(tools, `"refresh"`) || strings.Contains(tools, "cx_tag") || !strings.Contains(tools, "cx_context") {
		t.Fatal(tools)
	}
	call := func(args string) string { return send("tools/call", `{"name":"cx_context","arguments":`+args+"}") }
	if got := call("{}"); !strings.Contains(got, "missing") {
		t.Fatal(got)
	}
	if got := call(`{"refresh":true}`); !strings.Contains(got, "read-only") {
		t.Fatal(got)
	}
	if _, err := os.Stat(p.dir + "/.cx"); !os.IsNotExist(err) {
		t.Fatal("unexpected index")
	}
	p.write("auth.go", login)
	p.cx("scan")
	for i := 0; i < 3; i++ {
		if got := call(`{"smart":"fix Login"}`); !strings.Contains(got, "auth.go") {
			t.Fatal(got)
		}
		p.cx("refresh")
	}
	in.Close()
	if err := proc.Wait(); err != nil {
		t.Fatal(err, stderr.String())
	}
	t.Setenv("CX_MCP_CHILD", "1")
	if out := p.run(1, "", "serve", "--read-only"); !strings.Contains(out, "nested MCP") {
		t.Fatal(out)
	}
}
