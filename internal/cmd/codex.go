package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const globalGuide = startMarker + `
## Cortex for coding tasks

At the start of coding work in each project, run ` + "`cx --for-agents`" + ` once from the workspace. Check the root.
Before broad search, use ` + "`cx \"<task>\"`" + ` or Cortex MCP cx_context with smart after confirming its root matches.
If missing, run ` + "`cx scan`" + ` in the project when local indexing is allowed. Check impact with ` + "`cx check <path>`" + ` before significant edits.
Verify stale locations in source and review edits before ` + "`cx refresh`" + `. Run relevant tests.
If unavailable, busy or mismatched, continue with local search. Never launch a server or retry in a loop.
` + endMarker

const restrictedTools = "--tools=context,find,show,trace,safe,diff"
const mcpBegin = "# cortex:begin"
const mcpEnd = "# cortex:end"

func codexHome() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("CODEX_HOME must be absolute")
		}
		return filepath.Clean(dir), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}

func globalInstructions(home string) string {
	override := filepath.Join(home, "AGENTS.override.md")
	if info, err := os.Lstat(override); err == nil && info.Size() > 0 {
		return override
	}
	return filepath.Join(home, "AGENTS.md")
}

func codexBlock(exe string, hook bool) (string, error) {
	if !filepath.IsAbs(exe) {
		return "", fmt.Errorf("expected an absolute cx path")
	}
	block := mcpBegin + `
[mcp_servers.cortex]
command = ` + strconv.Quote(exe) + `
args = ["serve", "--read-only", "` + restrictedTools + `"]
startup_timeout_sec = 8
tool_timeout_sec = 20
required = false
`
	if hook {
		// The optional handler is executed by a shell, unlike the stdio server.
		for _, r := range exe {
			if !strings.ContainsRune("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ /\\.:_-", r) {
				return "", fmt.Errorf("install cx in a shell-safe path for --hook")
			}
		}
		command := exe + " --session-hook"
		if strings.Contains(exe, " ") {
			command = "\"" + exe + "\" --session-hook"
		}
		block += `
[[hooks.SessionStart]]
matcher = "^(startup|resume|compact)$"
[[hooks.SessionStart.hooks]]
type = "command"
timeout = 2
command = ` + strconv.Quote(command) + "\n"
	}
	return block + mcpEnd, nil
}

// Parse before and after editing, but never serialize the user's other settings.
// Refuse to discard manual entries, nested tables or ambiguous managed blocks.
func updateCodex(original []byte, block string, remove bool) ([]byte, error) {
	var before, after map[string]any
	if err := toml.Unmarshal(original, &before); err != nil {
		return nil, fmt.Errorf("invalid Codex TOML: %w", err)
	}
	text := string(original)
	i, j := strings.Index(text, mcpBegin), strings.Index(text, mcpEnd)
	if i >= 0 && j > i {
		servers, _ := before["mcp_servers"].(map[string]any)
		if servers["cortex"] == nil {
			return nil, fmt.Errorf("ambiguous managed block in config.toml")
		}
		var own struct {
			Servers map[string]struct{ Command string } `toml:"mcp_servers"`
		}
		old := text[i : j+len(mcpEnd)]
		if err := toml.Unmarshal([]byte(old), &own); err != nil {
			return nil, fmt.Errorf("invalid managed block")
		}
		expected, err := codexBlock(own.Servers["cortex"].Command, strings.Contains(old, "[[hooks.SessionStart]]"))
		if err != nil || strings.ReplaceAll(old, "\r\n", "\n") != expected || (i > 0 && text[i-1] != '\n') || strings.TrimSpace(strings.SplitN(text[j+len(mcpEnd):], "\n", 2)[0]) != "" {
			return nil, fmt.Errorf("managed Cortex configuration was edited, review config.toml")
		}
	} else if servers, ok := before["mcp_servers"].(map[string]any); ok {
		if _, exists := servers["cortex"]; exists {
			return nil, fmt.Errorf("existing unmanaged cortex server, leaving config.toml untouched")
		}
	}
	result, err := updateBlock(original, remove, mcpBegin, mcpEnd, block)
	if err != nil {
		return nil, err
	}
	if err = toml.Unmarshal(result, &after); err != nil {
		return nil, fmt.Errorf("unsafe Codex config change: %w", err)
	}
	// A marker inside a TOML multiline string is not a managed section.
	servers, _ := after["mcp_servers"].(map[string]any)
	if remove {
		if servers["cortex"] != nil {
			return nil, fmt.Errorf("cannot remove managed server safely")
		}
	} else {
		var want map[string]any
		if err := toml.Unmarshal([]byte(block), &want); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(servers["cortex"], want["mcp_servers"].(map[string]any)["cortex"]) {
			return nil, fmt.Errorf("unexpected Cortex server settings")
		}
	}
	return result, nil
}
