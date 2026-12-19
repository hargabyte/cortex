package daemon

import "testing"

func TestMCPBlocksDaemonSpawn(t *testing.T) {
	t.Setenv("CX_DAEMON_CHILD", "")
	t.Setenv("CX_MCP_CHILD", "1")
	if _, err := EnsureDaemon(EnsureDaemonOptions{}); err == nil {
		t.Fatal("MCP must never auto-start daemon")
	}
}
