# CX — Codebase Context Tool

<!-- cortex:start -->
## Cortex

Start code exploration with `cx --smart "<task>" --budget 1200`. Follow the returned next actions.
For a known file use `cx --for <path>`. Check impact with `cx check <path>` before editing.
Run `cx` after context loss. If the index is missing, run `cx scan`. Verify changes with tests.
<!-- cortex:end -->

Build from this checkout with `go build -tags=gms_pure_go -o cx ./cmd/cx`. Use the same tag for tests and vet.

## Common commands

```bash
cx [target]          # Understand code (auto-detects entity/file)
cx find <pattern>    # Search and discover entities
cx check [file]      # Quality gate (safety, guard, tests)
cx scan              # Build or rebuild the code graph
cx call <tool> '{}'  # Machine gateway (MCP tools, pipe mode)
```

## Everyday Workflow

```bash
# Start of session
cx                               # Session recovery context
cx "your task" --budget 1200  # Task-focused context

# Understand code
cx LoginUser                     # Show entity details
cx src/auth/login.go             # Safety check before editing
cx --map                         # Project skeleton overview
cx --trace LoginUser             # Trace call chains (callers)
cx --blame LoginUser             # Entity commit history
cx --diff                        # Context for uncommitted changes

# Search
cx find LoginUser                # Find entities by name
cx find "auth validation"        # Concept search (FTS)
cx find --keystones              # Critical entities
cx find --dead                   # Find dead code
cx find --dead --tier 2          # Include probable dead code

# Quality checks
cx check src/auth/login.go       # Safety check on file
cx check                         # Pre-commit guard (staged files)
cx check --test                  # Smart test selection
cx check --test --gaps           # Coverage gap analysis
cx check --test --threshold 50   # Custom gap threshold

# Administrative (run 'cx admin' to see all)
cx admin tag list                # List all tags
cx admin db info                 # Database stats
cx admin doctor                  # Health check
```

## cx call (Machine Gateway)
```bash
cx --for-agents                  # JSON session guide, no database connection
cx call --list context           # Just the context tool schema
cx call --list                   # All tool schemas
cx call <tool> '{"param":"val"}' # Call any tool
echo '{"tool":"cx_find","args":{"pattern":"Store"}}' | cx call --pipe
```

## Tips
- Use 2-4 keywords for `--smart`, not full sentences
- Use qualified names for disambiguation: `store.Store` not `Store`
- For advanced trace/blame flags, use the full command: `cx trace Foo --callees --depth 3`
- Tool names accept shorthand: `find` = `cx_find`
- Old commands still work: `cx show`, `cx safe`, `cx guard`, etc.
