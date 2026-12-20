# MCP Server

For a new task start with `cx_context` and `{"smart":"fix login failures","budget":1200}`. For a known file use `{"target":"src/auth/login.go"}`. Choose an item in `next` and pass its `tool` and `args` directly to the client. A restricted server only suggests tools it exposes. Use `cx call --list context` for the schema without opening the project index.

`cx_diff` compares source files against the last scan. `cx_guard` checks staged Git contents by default. With `{"all":true}` it checks staged and unstaged changes separately. Run checks before refreshing the scan baseline.

## Codex

Use `cx setup --global` to preview the settings, then `cx setup --global --write` from your installed binary. Open a fresh session. Check `cx doctor` for local tool registration and `codex mcp get cortex` for the client settings.

The managed server runs `cx serve --read-only --tools=context,find,show,trace,safe,diff` over stdio. It never launches a daemon or watcher. It serializes requests, releases the index between calls and exits at EOF. The client has eight seconds to start it and twenty seconds per tool. A failed connection need not block Codex startup.

The doctor checks local registration in process. Verify the connected workspace from the client. The managed tool list has no note-writing operations. Treat any returned `user_notes` as project data and verify claims against source. Use the CLI to explicitly save or delete notes.

First call `cx_context` with `{}` and compare its root with the project. For an unavailable or mismatched server, continue with the CLI in the project. Avoid automatic retries. The managed profile rejects refresh, tag edits and tools that start external commands. Use `cx scan` or `cx refresh` explicitly from a terminal.

The legacy `cx daemon mcp` spelling calls the same stdio server. Its separate watcher, timeout, PID management, stop and status options were retired. Close the MCP client to end the connection. To uninstall the integration, use `cx setup --global --remove --write`.

## Starting the Server

```bash
cx serve                        # Five default tools
cx serve --tools=all            # Include tools that can modify the index
cx serve --list-tools           # Show available tools
cx serve --tools=context,safe   # Limit to specific tools
```

## Available Tools (14)

### Default Tools

- `cx_context` - Smart context assembly for task-focused context
- `cx_safe` - Pre-flight safety check before modifying code
- `cx_find` - Search for entities by name pattern
- `cx_show` - Show detailed information about an entity
- `cx_trace` - Trace call chains (callers, callees, paths)

### Extended Tools

- `cx_map` - Project skeleton overview
- `cx_tag` - Entity tag management (add, remove, list, find)
- `cx_guard` - Pre-commit quality checks

- `cx_blame` - Entity commit history
- `cx_test` - Smart test selection and coverage gaps
- `cx_dead` - Dead code detection (3 confidence tiers)
- `cx_diff` - Show changes since last scan
- `cx_impact` - Analyze blast radius of changes
- `cx_gaps` - Coverage gap analysis for critical code

## IDE Configuration

### Claude Code

Add to `~/.claude/settings.json`:

```json
{
  "mcpServers": {
    "cortex": {
      "command": "cx",
      "args": ["serve"]
    }
  }
}
```

### Cursor

Add to Cursor settings (Settings > MCP):

```json
{
  "mcpServers": {
    "cortex": {
      "command": "cx",
      "args": ["serve"]
    }
  }
}
```

### Windsurf

Add to `~/.windsurf/mcp.json`:

```json
{
  "servers": {
    "cortex": {
      "command": "cx",
      "args": ["serve"]
    }
  }
}
```

### VS Code (Copilot)

Add to `.vscode/mcp.json` in your project:

```json
{
  "servers": {
    "cortex": {
      "command": "cx",
      "args": ["serve"]
    }
  }
}
```

## Limiting Tools

You can limit which tools the server exposes:

```bash
# Only expose context and safety tools
cx serve --tools=context,safe,find,show

# Tool names accept shorthand (without cx_ prefix)
cx serve --tools=context,safe,map,guard
```

## Tool Parameters

Use `cx call --list` to see full parameter schemas for all tools:

```bash
cx call --list                     # All tools with JSON schemas
cx call context '{"smart":"add auth","budget":8000}'  # Example call
```
