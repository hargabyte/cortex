# Cortex (cx)

**Give your AI coding agent a map of the codebase and a place to pick up where it left off.**

Ask an agent to fix a login failure. It needs to find the handler, see who calls it, and figure out which tests exercise it. Cortex builds a local, versioned graph of your code so the agent can answer those questions from one starting point.

```bash
cx
```

In a terminal, type a task or choose a number. In a script, the same command prints a short guide and exits. An agent can also use [MCP](#mcp-server) or ask a question directly.

```bash
cx "fix login failures"
```

[Download Cortex](https://github.com/hargabyte/cortex/releases/latest) · [Quick Start](#quick-start) · [Agent Setup](#agent-setup) · [Commands](#commands) · [What's New](CHANGELOG.md)

---

## Why Cortex?

| Question | Ask Cortex | What you get |
|---|---|---|
| Where should I start? | `cx "fix login failures"` | Ranked symbols, source locations and reasons |
| Who calls this function? | `cx --trace LoginUser` | A chain of callers |
| What else could this edit affect? | `cx check src/auth/login.go` | Dependencies and potential risks |
| Which tests should I run? | `cx check --test` | Test suggestions for the changes |
| Is my index out of date? | `cx changes` | Added, modified and removed source files, including untracked files |
| What changed while I was away? | `cx --since before-refactor` | Changes between scans and a separate list of pending edits |
| How do I get back on track? | `cx` | The guided menu or a short project guide |

Cortex keeps the graph in your project. Each new session can reuse the last scan, even when the agent has lost the conversation history.

---

## Quick Start

From a project directory, run `cx`. On the first visit, choose **5** to index the project. Then describe the task in your own words.

```text
  Describe a task, e.g. fix session recovery
  1  Task           2  File or symbol      3  Find a name
  4  Review edits   5  Scan / refresh      6  Resume from tag
  7  Check impact   8  Command line        q  Quit
```

Choose **Inspect**, **Callers** or **Impact** from the results. Type `/more` when another page is available, `0` for the menu or `q` to exit. You can enter a command such as `cx find Login` right at the prompt.

### Try it on Cortex itself

From a checkout of this repository, these commands take you to the code that builds the startup guide.

```bash
cx scan
cx "fix session recovery"
cx --for internal/cmd/session.go
cx check internal/cmd/session.go
```

Look for `runSessionRecovery` in [internal/cmd/session.go](internal/cmd/session.go). Open that location, inspect its callers, then use the check result to plan the edit.

---

## Installation

Download a binary from [GitHub Releases](https://github.com/hargabyte/cortex/releases/latest). Each release includes `checksums-sha256.txt`.

| Platform | Download |
|---|---|
| Windows x64 | [cx-windows-amd64.exe](https://github.com/hargabyte/cortex/releases/latest/download/cx-windows-amd64.exe) |
| macOS Apple Silicon | [cx-darwin-arm64](https://github.com/hargabyte/cortex/releases/latest/download/cx-darwin-arm64) |
| macOS Intel | [cx-darwin-amd64](https://github.com/hargabyte/cortex/releases/latest/download/cx-darwin-amd64) |
| Linux x64 | [cx-linux-amd64](https://github.com/hargabyte/cortex/releases/latest/download/cx-linux-amd64) |
| Linux ARM64 | [cx-linux-arm64](https://github.com/hargabyte/cortex/releases/latest/download/cx-linux-arm64) |

### Windows (PowerShell)

```powershell
$bin = Join-Path $HOME "bin"
New-Item -ItemType Directory -Force -Path $bin | Out-Null
Invoke-WebRequest "https://github.com/hargabyte/cortex/releases/latest/download/cx-windows-amd64.exe" -OutFile (Join-Path $bin "cx.exe")
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($bin -notin ($userPath -split ";")) {
    [Environment]::SetEnvironmentVariable("Path", "$bin;$userPath", "User")
}
$env:Path = "$bin;$env:Path"
cx --version
```

Restart an already-running editor to pick up a changed PATH. If the version differs across terminals, run `Get-Command cx -All` and check the executable reported by `cx --for-agents`.

### macOS and Linux

```bash
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64)  arch=amd64 ;;
  *) echo "See GitHub Releases for supported architectures" && exit 1 ;;
esac
curl -fL "https://github.com/hargabyte/cortex/releases/latest/download/cx-$os-$arch" -o cx &&
  sudo install -m 755 cx /usr/local/bin/cx
cx --version
```

### Build from Source

Use Go 1.26.5 or newer and a C compiler for tree-sitter. The release build uses `gms_pure_go` for Dolt's regular expressions. Dolt runs inside Cortex, so there's no database server to install.

```bash
git clone https://github.com/hargabyte/cortex.git
cd cortex
CGO_ENABLED=1 go build -tags=gms_pure_go -o cx ./cmd/cx
./cx --version
```

On Windows with MinGW GCC in PATH, set `$env:CGO_ENABLED = "1"` and run `go build -tags=gms_pure_go -o cx.exe ./cmd/cx`.

**Upgrading an existing project?** Back up `.cx/` first if you need to preserve its history, tags or links. See the [embedded Dolt upgrade notes](docs/dolt.md).

---

## Agent Setup

### Use Cortex across Codex projects

From a stable installation on your PATH, preview the integration and install it once.

```bash
cx setup --global                  # Preview both files
cx setup --global --write          # Install the instructions and restricted MCP server
cx doctor                          # Check the active binary, setup and local protocol
```

Open a new Codex session. The global guide asks the agent to check the current root with `cx --for-agents` at the start of coding work. Each project keeps its own index. Run `cx scan` once in a new project.

The integration uses `CODEX_HOME` or `~/.codex`. It updates a marked section of `AGENTS.md` (or a nonempty `AGENTS.override.md`) and a managed block in `config.toml`. The MCP entry pins the absolute executable and inherits the session working directory. Confirm the root with an empty `cx_context` call. If the root differs or a tool is unavailable, use the CLI from the correct project.

- To include a two-second, read-only session reminder, run `cx setup --global --hook --write`. Review the command in Codex when prompted. It sends a fixed hint without reading source text, starting a server or scanning.
- To remove the optional hook while keeping MCP, repeat `cx setup --global --write`.
- To remove both managed sections, use `cx setup --global --remove --write`. Start a new session after changing configuration.

### Leave a reminder in the project

Run setup from the repository root. Preview the instructions first, then choose the files your agents read.

```bash
cx setup                            # Preview the reminder
cx setup --write                    # Update AGENTS.md
cx setup --target both --write      # Update AGENTS.md and CLAUDE.md
cx setup --target both --remove     # Preview removal
```

Setup only updates its marked section. Repeat it after an upgrade to refresh the reminder. The optional [session hook](scripts/cx-session-hook.sh) prints the startup guide on POSIX shells. Set `CX_BIN` to select a specific executable for the hook.

### Start a session without a terminal

```bash
cx --for-agents                     # JSON with version, executable, root, index and next steps
cx --full                           # Open the graph and show counts and key symbols
cx "fix login failures" --format json --max-bytes 2400
```

Startup checks file metadata within a short time budget. A hint of `likely_current` is provisional. Older indexes and incomplete checks report `unknown`. A full scan or refresh creates the metadata for later sessions.

Task queries compare file contents. When `freshness` is `stale`, run `cx changes` even outside Git. Use `cx changes --offset N` with the returned `next_offset`, or `cx changes --full` for all files. Review edits before `cx refresh`.

Cortex previews changed symbols in memory and hides deleted locations. A `live source` result uses the current file on disk. The preview normally covers up to 32 files and 2 MiB, allowing an extra explicitly targeted file. Files over 1 MiB and incomplete parses can fall back to a labeled prior scan. Pending top results omit graph actions until refresh.

For indexed matches, look for `direct_dependents`, `suggested_tests` and `next`. Test suggestions favor graph evidence, then nearby test files. The graph reflects the last scan. `often_changed_with` ranks up to three files edited together in at least two of the last twelve local scan commits. Cortex skips bulk edits and ignores the disposable cache when the Dolt revision differs.

`--remember` saves your query, revision and a short list of matched files and tests in your user cache. `--resume` includes changes to those files even after symbols are renamed. Use `--forget` to remove the bookmark.

For example, with `jq` installed, send the first suggested action back to Cortex.

```bash
cx "fix login failures" --format json | jq -c '.next[0] // empty' | cx call --pipe
```

For an agent that can keep a process open, `cx --ui` also accepts one line at a time through standard input.

---

## Commands

### `cx` — Understand a task, file or symbol

```bash
cx "add rate limiting to the API"   # Start from a task
cx --smart login                    # Search from a single keyword
cx LoginUser                        # Inspect a symbol
cx --for src/auth/login.go          # Read file context and related symbols
cx --map                            # Explore the project structure
cx --diff                           # Review uncommitted Git changes
```

Task and file results default to YAML. Use `cx --for-agents "fix login failures"` for JSON. Compact briefs default to 2,100 bytes. When the result is `uncertain`, check the unmatched words and try a specific name or path.

```bash
cx "Who calls LoginUser?"
cx "What breaks if I change src/auth/login.go?"
cx "How does LoginUser work?"
cx "Which tests should I run?"
```

Caller, impact and changed-test questions use the corresponding command's output. Cortex never runs the suggested tests for you. A `static_call_path` shows one possible chain of indexed calls. Check the source for runtime conditions.

| Option | When to use it |
|---|---|
| `--budget 1200` | Limit the estimated tokens spent on entities. Increase it when `excluded_by_budget` is present. |
| `--max-bytes 2400` | Cap the entire compact response, including metadata and the newline. |
| `--offset N` | Continue with the returned `next_offset` using the same query and revision. |
| `--full` | Request the extended view for a task or file. |
| `--since TAG` | Include relevant changes since a saved scan. |

### Pick up a task in a new session

```bash
cx "fix login failures" --remember
cx --resume                         # Re-run the query and show changes since the saved revision
cx --forget                         # Delete the project bookmark
```

Only `--remember` saves a task. It stores one query and scan revision per project in the OS user cache under `cortex/tasks`. Keep sensitive text out of saved queries.

### Save project knowledge

```bash
cx remember "LoginUser rotates the session token" --for src/auth/login.go
cx remember --list
cx remember --forget <id>
```

Relevant notes can appear in `user_notes`. Cortex stores them locally under the OS user configuration directory in `cortex/knowledge`, keyed by project path. Keep secrets out of notes. A `current` note has unchanged source files. Verify the claim yourself. Changed evidence stays marked `needs_review` after refresh until you verify and save it again.

### `cx scan` and `cx refresh` — Keep the graph current

```bash
cx scan                             # Build the index or update changed files
cx scan --tag before-refactor       # Save a named starting point
cx refresh --dry-run                # Preview the update
cx refresh                          # Update the project index
cx --since before-refactor          # Compare the two scans
cx "fix login" --since before-refactor
```

**Review edits before refreshing.** An update moves the baseline used by later checks. Use `cx call diff '{}'` to compare the current files with the index, including additions and deletions. A failed parse leaves the previous graph available.

Moving a declaration down a file preserves its indexed ID when Cortex can match it to its previous declaration. Refresh can then retain caller links without reprocessing the callers.

A scan tag or revision belongs to the embedded Dolt database. Git commits are recorded separately. The `changes` list covers committed scan differences. The `worktree` list covers edits since the last scan.

Use `cx scan --force` for a full rebuild or `cx scan src/auth/` to limit the scan to a subtree. The previous `cx catchup` command remains an alias for `cx refresh`.

### `cx find` — Find code by name or concept

```bash
cx find Login                       # Find matching names
cx find "auth validation"           # Search indexed text
cx find --keystones                 # Find highly connected symbols
cx find --dead                      # Review potentially unused code
cx scan --embed                     # Optional local embeddings
cx find --semantic "validate credentials"
```

The first explicit `cx scan --embed` can download a model. Query-time embedding uses cached models only. See [semantic search](docs/semantic-search.md) for more details.

### `cx check` — Review an edit

```bash
cx check src/auth/login.go          # Assess impact before editing
cx check                            # Check staged changes
cx check --guard --all              # Include unstaged edits
cx check --test                     # Suggest affected tests
cx check --test --gaps              # Look for gaps in coverage
```

Cortex can miss dynamic calls and runtime dependencies. Review the source and run your project's tests before shipping.

### `cx call` — Use JSON from scripts

```bash
cx call --list context
cx call context '{"smart":"fix login","compact":true,"max_bytes":2400}'
cx call find '{"pattern":"LoginUser","limit":5}'
cx call safe '{"target":"src/auth/login.go"}'
```

Use `cx call --pipe` to send multiple requests through one process. Each input line contains a tool name and its arguments. Each output line contains a result or an error.

```bash
printf '%s\n' '{"tool":"cx_find","args":{"pattern":"Login"}}' \
              '{"tool":"cx_show","args":{"name":"LoginUser"}}' | cx call --pipe
```

### `cx admin` — Inspect the local database

```bash
cx admin db info                    # Inspect the index
cx admin history                    # Browse scan commits
cx admin branch                     # List database branches
cx admin doctor                     # Diagnose problems
```

---

## MCP Server

Start the server in your project directory. An MCP client can then call Cortex directly.

```bash
cx serve --read-only                # Query without refreshing or writing tags
cx serve                            # Five default tools
cx serve --tools=context,find       # Expose a smaller set
cx serve --tools=all                # All 14 tools
cx serve --list-tools               # List available tools
```

For clients that use an `mcpServers` configuration, add this entry.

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

| Default tool | Purpose |
|---|---|
| `cx_context` | Start with a task or file, check freshness and resume from a scan |
| `cx_find` | Find symbols and their locations |
| `cx_show` | Inspect a symbol and its signature |
| `cx_trace` | Follow callers, callees or paths between symbols |
| `cx_safe` | Check the likely impact of an edit |

Start with `cx_context` and pass `{"smart":"fix login failures","max_bytes":2400}`. For a known file, pass `{"target":"src/auth/login.go"}`. Use `since` for history and `offset` for the next page. The managed Codex server adds `cx_diff` and rejects `refresh`. Review edits, then use `cx refresh` in the CLI.

Read-only MCP requires compact context, with at most 65,536 result bytes, 32,000 estimated entity tokens and eight hops. `cx_diff` accepts `max_bytes` and `offset`, with a default limit of 4,096 bytes. MCP returns compact context by default. For compatibility, `cx call context` selects the same view with `"compact":true`. The byte limit covers the context result itself. The transport adds its own envelope.

---

## Evaluate Cortex

Run `python scripts/eval-search.py ./cx` with Python 3.10+ and a built binary. It checks 20 queries against a temporary copy of Cortex and eight more against small Python and TypeScript projects. The default target is 95% of expected files in the first three results.

Run `python scripts/eval-workflows.py ./cx` for longer questions and 250 controlled searches across eight languages. See [evaluation](docs/evaluation.md) for the methodology and paired agent session measurements.

Usage counts are off by default. Set `CX_USAGE=1` for the processes you want to measure and run `cx doctor` with the same setting. The local file `cortex/usage.bin` in the OS user cache contains one event byte per counted operation, up to 1 MiB. It has no queries, paths, timestamps or network reporting. Counts measure activity and cannot distinguish prompted from voluntary use.

## How It Works

```text
Source files  ──►  tree-sitter  ──►  Symbols and dependencies
                                              │
                                      .cx/cortex/
                                      Embedded Dolt
                                              │
                            ┌─────────────────┼────────────────┐
                         cx menu         CLI and JSON       MCP server
```

Cortex hashes source files to recognize unchanged content. It parses changed files, resolves dependencies and saves a versioned snapshot. A simple name lookup uses the name index and skips building the call graph. Add `.cx/` to your project's `.gitignore`.

### Supported Languages

Go, TypeScript, JavaScript, Python, Java, Rust, C, C++, C#, PHP, Kotlin and Ruby. Symbol and dependency coverage varies by language. Go test files are indexed by default. You can customize exclusions in `.cx/config.yaml`.

---

## Documentation

- [Command reference](docs/commands.md)
- [Configuration](docs/configuration.md)
- [MCP server setup](docs/mcp-server.md)
- [Semantic search](docs/semantic-search.md)
- [Reports](docs/reports.md)
- [Agent workflow and performance measurements](docs/agent-sprints.md)

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) and run the same Go checks used by the project.

```bash
go test -tags=gms_pure_go ./...
go vet -tags=gms_pure_go ./...
```

## License

[MIT](LICENSE)

## Acknowledgments

Built with [tree-sitter](https://tree-sitter.github.io/), [Dolt](https://github.com/dolthub/dolt) and the [Model Context Protocol](https://modelcontextprotocol.io/). Inspired by [Beads](https://github.com/steveyegge/beads) by Steve Yegge.
