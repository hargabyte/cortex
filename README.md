# Cortex (cx)

Cortex builds a versioned map of your code for AI coding agents. Ask a question in a terminal or use MCP to find symbols, inspect callers and check the likely impact of an edit.

Run one command in your project.

```sh
cx
```

In a terminal, type a task or pick a number. For a new project choose **5** to build the index. Try **fix login failures**. Inspect the first match, trace callers or check impact using the numbered actions. Type **0** to go back and **q** to exit. Choose **8** or enter a command such as `cx find Login` directly. The prompt launches only its own binary. Use single or double quotes to group arguments.

With redirected input or output, bare `cx` prints a short guide and exits. An agent can go straight to a task or drive the same menu with `--ui`.

```sh
cx "fix login failures" --format json --max-bytes 2400
printf 'fix login failures\n1\nq\n' | cx --ui
```

[Implementation notes and measurements](docs/agent-sprints.md)

## Installation

### Download Binary

Grab the binary for your platform from [GitHub Releases](https://github.com/hargabyte/cortex/releases):

**Linux (amd64):**
```bash
curl -L https://github.com/hargabyte/cortex/releases/latest/download/cx-linux-amd64 -o cx
chmod +x cx && sudo mv cx /usr/local/bin/
```

**Linux (arm64):**
```bash
curl -L https://github.com/hargabyte/cortex/releases/latest/download/cx-linux-arm64 -o cx
chmod +x cx && sudo mv cx /usr/local/bin/
```

**macOS (Apple Silicon):**
```bash
curl -L https://github.com/hargabyte/cortex/releases/latest/download/cx-darwin-arm64 -o cx
chmod +x cx && sudo mv cx /usr/local/bin/
```

**macOS (Intel):**
```bash
curl -L https://github.com/hargabyte/cortex/releases/latest/download/cx-darwin-amd64 -o cx
chmod +x cx && sudo mv cx /usr/local/bin/
```

**Windows (PowerShell):**
```powershell
Invoke-WebRequest -Uri "https://github.com/hargabyte/cortex/releases/latest/download/cx-windows-amd64.exe" -OutFile "cx.exe"
# Add the directory containing cx.exe to your PATH
```

### Build from Source

```bash
git clone https://github.com/hargabyte/cortex.git
cd cortex
CGO_ENABLED=1 go build -tags=gms_pure_go -o cx ./cmd/cx
sudo mv cx /usr/local/bin/
```

Build this checkout with Go 1.26.5 or newer and a C compiler for tree-sitter. The `gms_pure_go` tag uses Go regular expressions for Dolt and avoids an additional native ICU dependency. CI and release builds use this tag.

```powershell
# Windows with MinGW GCC on PATH
$env:CGO_ENABLED = "1"
go build -tags=gms_pure_go -o cx.exe ./cmd/cx
```

Run `cx --version` to check which binary your agent finds. If `cx --for-agents` does not return JSON, build this checkout and point the agent at the new executable.

---

## Quick Start

Run `cx` and choose **5**, or run `cx scan` once. Use `cx setup` to preview a short reminder for future sessions. It only edits instruction files with `--write`.

```bash
cx setup --write                  # AGENTS.md
cx setup --target both --write    # AGENTS.md and CLAUDE.md
cx setup --remove --target both   # Preview removal, add --write to apply
```

The managed section has start and end markers. Repeating setup updates only that section. Review the diff and commit the instructions if the whole team should use them.

| Agent goal | Command |
|---|---|
| Recover after context loss | `cx` or `cx --for-agents` for compact JSON |
| Start with a task | `cx "fix login failures" --budget 1200` |
| Search with a single keyword | `cx --smart login` |
| Inspect a symbol or its callers | `cx LoginUser` or `cx --trace LoginUser` |
| Get context for a path | `cx --for src/auth/login.go` |
| Assess impact before editing | `cx check src/auth/login.go` |
| Compare files with the last scan | `cx call diff '{}'` |
| Check staged code before rescanning | `cx check` or `cx check --all` for both Git snapshots |
| Review changes since a scan | `cx --since v1` or `cx "fix login failures" --since v1` |
| Preview or update the graph | `cx refresh --dry-run` or `cx refresh` |

Startup checks for an index without opening Dolt. Use `cx --full` for graph counts and keystones, or `cx --help --for-agents` for the complete CLI schema. A project can supply a custom noninteractive YAML greeting in `.cx/PRIME.md`.

## Commands

Start with the prompt. The following commands also work directly from scripts.

### `cx [target]` — Understand Code

The bare `cx` command auto-detects what you need based on the argument:

```bash
cx                                 # Guided menu or noninteractive guide
cx LoginUser                       # Show entity details
cx src/auth/login.go               # Safety check on a file
cx "add rate limiting"             # Task-focused context assembly
cx --map                           # Project skeleton overview
cx --diff                          # Context for uncommitted changes
cx --trace LoginUser               # Trace call chains
cx --blame LoginUser               # Entity commit history
```

**Context flags for `cx`:**
- `--smart "task"` — Hybrid search (semantic + keyword + importance) within a token budget
- `--diff` — Context for uncommitted git changes
- `--staged` — Context for staged changes only
- `--for <file>` — Ranked symbols and neighbors for a specific file
- `--map` — Project skeleton with function signatures
- `--budget N` estimates entity tokens. The default is 4000. Increase it when `excluded_by_budget` is present.
- `--max-bytes N` caps the entire serialized brief, including metadata and newline. The default is at most 4096 bytes. If a single result cannot fit, Cortex reports the minimum size.
- `--offset N` continues from `next_offset` with the same query and revision. Pages contain committed changes, ranked matches and pending files in that order.
- `--full` with a task or file selects the extended context view. Use `cx context` for older workflows.
- `--depth N` — Max graph hops for `--smart` (default: 2)

### `cx find <pattern>` — Search and Discover

```bash
cx find Login                      # Name search (prefix match)
cx find "auth validation"          # Full-text concept search
cx find --semantic "validate creds" # Semantic search
cx find --keystones                # Most important entities (by PageRank)
cx find --dead                     # Find dead code
cx find --dead --tier 2            # Include probable dead code
cx find --dead --tier 3 --chains   # Full analysis with chain grouping
```

### `cx check [file]` — Quality Gate

Unified quality gate combining safety checks, pre-commit guard, and test selection:

```bash
cx check src/auth/login.go         # Safety check on a file
cx check                           # Pre-commit guard (staged files)
cx check --guard --all             # Guard all modified files
cx check --test                    # Smart test selection for changes
cx check --test --gaps             # Coverage gap analysis
cx check --test --run              # Run the selected tests
cx check --coverage                # Coverage summary
```

### `cx scan` — Build the Code Graph

```bash
cx scan                            # Build once, reuse unchanged files thereafter
cx scan --force                    # Reparse all sources
cx scan --tag before-refactor      # Name a scan
cx refresh --since before-refactor # Update and compare committed scans
cx scan src/auth/                  # Scan specific directory
```

Scans use tree-sitter to extract symbols and dependencies, then commit to an embedded Dolt database. Go tests are indexed by default. Project exclusions in `.cx/config.yaml` still apply. A syntax error leaves the previous scan available. Use `--quiet` to suppress the summary and `--format json` for one JSON record. Diagnostics go to stderr.

A scan without a path targets the project root even from a subdirectory. `cx refresh` uses the same scanner and replaces the old `catchup` workflow. Run `cx check` before updating the baseline. A dry run previews scan counts. With `--since`, the history section only compares committed snapshots.

Use a Dolt revision or scan tag with `--since`. The `changes` list describes committed symbol changes, while `worktree` reports pending additions, edits and deletions from content hashes. `freshness` compares source files to the selected index. A match can still be useful when stale, but check the current source before editing. Read first and refresh explicitly.

### `cx call <tool>` — Machine Gateway

Direct access to all 14 Cortex tools via JSON, designed for programmatic use and MCP pipe mode:

```bash
cx call --list context                      # One schema, no index required
cx call --list                              # All tool schemas
cx call context '{"smart":"add auth","compact":true,"max_bytes":2400}'
cx call safe '{"target":"src/api/handler.go"}'
cx call find '{"pattern":"LoginUser"}'
cx call show '{"name":"Store","density":"dense"}'
cx call map '{}'

# Pipe mode (multiple calls, one process)
echo '{"tool":"cx_find","args":{"pattern":"Store"}}' | cx call --pipe
```

To follow a suggestion, pass its `tool` and `args` to MCP or send that single JSON object on one line to `cx call --pipe`. For example, with jq installed, this follows the first suggestion when one is available.

```bash
cx "fix login failures" --format json | jq -c '.next[0] // empty' | cx call --pipe
```

### `cx admin` — Administrative Commands

Less frequently used commands for database management, tagging, and analysis:

```bash
cx admin db info                   # Database statistics
cx admin db compact                # Compact the database
cx admin doctor                    # Health check
cx admin tag add Entity important  # Tag an entity
cx admin tag list                  # List all tags
cx admin sql "SELECT ..."          # Direct SQL query
cx admin blame LoginUser           # Entity commit history
cx admin history                   # Dolt commit log
cx admin branch                    # List branches
cx admin impact file.go            # Blast radius analysis
cx admin stale                     # Find unchanged entities
```

> Old commands (`cx show`, `cx safe`, `cx guard`, `cx trace`, etc.) still work for backwards compatibility.

---

## MCP Server — IDE Integration

Start with `cx_context` over the [Model Context Protocol](https://modelcontextprotocol.io/). The default set also includes `cx_show`, `cx_find`, `cx_trace` and `cx_safe`. Use `--tools=all` for the complete set. CLI `cx call` retains all tools. The separate daemon query interface is experimental.

Pass `smart` for a task, `target` for a file or symbol, and optionally `since`, `max_bytes` and `offset`. MCP returns compact results by default. For compatibility, `cx call context` needs `"compact":true` to select the same view. The byte bound applies to the result itself, excluding the JSON-RPC or pipe wrapper. Only pass `"refresh":true` when you intend to write the index. A server releases its database lock between MCP calls.

### Starting the Server

```bash
cx serve                           # Default five tools
cx serve --tools=all               # All 14 tools
cx serve --tools=context,safe,find # Limit to specific tools
cx serve --list-tools              # Show available tools
```

Or use the admin namespace:
```bash
cx admin serve                     # Same as cx serve
```

### Available MCP Tools

| Tool | Description |
|------|-------------|
| `cx_context` | Smart context assembly within a token budget |
| `cx_safe` | Pre-flight safety check before modifying code |
| `cx_find` | Search for entities by name pattern |
| `cx_show` | Show detailed entity information |
| `cx_map` | Project skeleton overview |
| `cx_trace` | Trace call chains (callers, callees, paths) |
| `cx_blame` | Entity commit history |
| `cx_tag` | Entity tag management |
| `cx_guard` | Pre-commit quality checks |
| `cx_test` | Smart test selection and coverage gaps |
| `cx_dead` | Dead code detection (3 confidence tiers) |
| `cx_diff` | Changes since last scan |
| `cx_impact` | Blast radius analysis |
| `cx_gaps` | Coverage gap analysis |

### IDE Configuration

**Claude Code:**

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

**Cursor:**

Settings > MCP > Add server:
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

**Windsurf:**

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

**VS Code (Copilot):**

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

### Claude Code Session Hook

The optional [session hook](scripts/cx-session-hook.sh) prints the compact JSON guide. It uses the first `cx` on the shell's PATH. Set `CX_BIN` to the absolute executable path if several versions are installed. Install the hook from this checkout on a POSIX shell.

```bash
mkdir -p ~/bin
cp scripts/cx-session-hook.sh ~/bin/
chmod +x ~/bin/cx-session-hook.sh
```

Add to `~/.claude/settings.json`:
```json
{
  "hooks": {
    "SessionStart": [{
      "matcher": "",
      "hooks": [{ "type": "command", "command": "~/bin/cx-session-hook.sh" }]
    }]
  }
}
```

---

## How It Works

```
Your Codebase             Cortex                    AI Agent
──────────────────────────────────────────────────────────────
  src/
  ├── auth/        ──►   cx scan   ──►   .cx/cortex/
  │   ├── login.go       (tree-sitter    Dolt database:
  │   └── token.go        parsing)       • entities + signatures
  ├── api/                    │          • dependency graph
  │   └── handler.go          │          • importance scores (PageRank)
  └── ...                     ▼          • version history (Dolt commits)
                         dolt commit
                         (auto-versioned)
```

1. **Scan** — Tree-sitter parses your code into ASTs across 12 languages
2. **Extract** — Every function, class, type, and interface with full signatures
3. **Graph** — Dependency edges: who calls whom, who implements what
4. **Rank** — PageRank identifies which entities are critical
5. **Version** — Every scan creates a Dolt commit, giving you full change history

Read the [embedded Dolt upgrade notes](docs/dolt.md) before sharing an index across versions. The database lives in `.cx/cortex/` inside your project. Add `.cx/` to your `.gitignore`.

---

## Supported Languages

| Language | Entity Types |
|----------|-------------|
| Go | functions, methods, structs, interfaces, constants |
| TypeScript | functions, classes, methods, interfaces, types, constants |
| JavaScript | functions, classes, methods, constants |
| Python | functions, classes, methods, decorators |
| Java | classes, methods, interfaces, enums, constants |
| Rust | functions, structs, traits, impl blocks, enums |
| C | functions, structs, unions, enums, macros |
| C++ | functions, classes, methods, structs, namespaces |
| C# | classes, methods, interfaces, structs, records |
| PHP | classes, methods, interfaces, traits |
| Kotlin | functions, classes, methods, objects, interfaces |
| Ruby | classes, modules, methods |

---

## Typical Agent Workflow

Here's how an AI agent uses Cortex during a typical coding task:

```bash
# 1. Start of session — get oriented
cx "add rate limiting to API" --budget 1200

# 2. Find relevant code
cx find "rate limit"
cx find --keystones --top 5

# 3. Safety check before editing
cx check src/api/middleware.go

# 4. After making changes — pre-commit guard
cx check                           # Guard staged files
cx check --test                    # Which tests to run?
cx check --test --run              # Run them

# 5. Rescan after significant changes
cx scan
```

---

## Documentation

- [Full Command Reference](docs/commands.md)
- [MCP Server Setup](docs/mcp-server.md)
- [Semantic Search](docs/semantic-search.md)
- [Report Generation](docs/reports.md)
- [Configuration](docs/configuration.md)

---

## Contributing

Issues and PRs welcome. This tool is actively developed.

---

## License

MIT

---

## Acknowledgments

Built with:
- [tree-sitter](https://tree-sitter.github.io/) — Multi-language parsing
- [Dolt](https://github.com/dolthub/dolt) — Git-like version control for SQL
- [MCP](https://modelcontextprotocol.io/) — Model Context Protocol for AI tool integration
- Inspired by [Beads](https://github.com/steveyegge/beads) by Steve Yegge
