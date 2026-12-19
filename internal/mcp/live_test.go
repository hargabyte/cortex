package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/anthropics/cx/internal/scan"
)

// Exercise registration and request middleware entirely in memory. No
// transport, client process, daemon or background service is started.
func TestReadOnlyLiveRequests(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string) {
		if err := os.WriteFile("a.go", []byte("package p\nfunc "+name+"(){}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Before")
	base, err := scan.Run(".", scan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{ReadOnly: true, Tools: []string{"cx_context", "cx_diff"}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if err = srv.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	write("AfterEdit")
	call := func(tool, args, want string, fail bool) {
		t.Helper()
		raw := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)
		result := srv.mcpServer.HandleMessage(context.Background(), json.RawMessage(raw))
		data, err := json.Marshal(result)
		if err != nil || !strings.Contains(string(data), want) || strings.Contains(string(data), `"isError":true`) != fail {
			t.Fatalf("%s %v", data, err)
		}
		if srv.store != nil {
			t.Fatal("index held between requests")
		}
	}
	call("cx_context", `{"smart":"AfterEdit","max_bytes":65537}`, "65536", true)
	call("cx_context", `{"refresh":true}`, "read-only", true)
	call("cx_diff", `{"max_bytes":65537}`, "65536", true)
	call("cx_diff", `{"offset":0,"max_bytes":512}`, "modified", false)
	call("cx_context", `{"smart":"refactor AfterEdit"}`, "live source", false)
	call("cx_context", `{"target":"AfterEdit"}`, base.Revision, false)
}
