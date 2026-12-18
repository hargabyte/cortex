# Embedded Dolt in Cortex

Cortex opens the local database under `.cx/cortex/`. You do not need a Dolt installation, account or server. An installed `dolt` executable and the database engine inside `cx` can have different versions.

## December 2026 upgrade

This checkout uses [the Go driver v2.4.1](https://github.com/dolthub/driver/tree/v2.4.1). Its [module file](https://github.com/dolthub/driver/blob/v2.4.1/go.mod) pins an October engine revision and requires Go 1.26.5. The December database releases below postdate that revision.

| Release | What matters for Cortex | Recommendation |
|---|---|---|
| [Dolt 2.8.5, December 18](https://github.com/dolthub/dolt/releases/tag/v2.8.5) | Fixes large-row size accounting, storage cleanup races and error handling during initialization. Adds stored functions and more SQL window functions. | Retest large source bodies, JSON vectors and concurrent reads when the next driver picks up those fixes. Keep the default row size. No stored functions are needed for graph queries. |
| [Dolt 2.8.4](https://github.com/dolthub/dolt/releases/tag/v2.8.4) | Changes how commits handle writes to multiple branches in one transaction. Also fixes a Windows SQL server startup delay with an offline mapped drive. | Keep scans on a single branch. Cortex runs embedded and does not start the SQL server. |

Build with CGO enabled and a C compiler. The release build uses the Go regex implementation to avoid requiring native ICU libraries.

```sh
go build -tags=gms_pure_go -o cx ./cmd/cx
go test -tags=gms_pure_go ./...
go vet -tags=gms_pure_go ./...
```

## Using an existing index

Close other writers and make a copy of `.cx/` first if you need to preserve history, links, tags or the ability to revert to an older binary. Verify counts with `cx --full`, inspect `cx branch` and run `cx call diff '{}'` before refreshing the index. A scan establishes a new comparison baseline.

- Normal startup and tool discovery avoid opening the database. `cx --for-agents` only reports index presence. Use `--full` to verify that the graph can be loaded.
- The [connector](https://github.com/dolthub/driver/blob/v2.4.1/connector.go) owns the shared engine. Cortex retries transient open failures up to 15 times at 100 ms intervals with a five-second connection context. SQL writes are never automatically replayed.
- An MCP stdio request opens the current graph and releases the lock before the next request. A `cx call --pipe` batch holds a single snapshot until EOF. Finish the batch before rescanning.
- A [pooled SQL session](https://github.com/dolthub/driver/blob/v2.4.1/conn.go) can end after a single statement. `cx branch -c feature/login` records the selection in `.cx/cortex/.cx-branch`. Future queries open the revision-qualified database. Use `cx branch -c main` to switch back. Cortex branches are independent of Git branches.

## Next database experiment

[Dolt 2.0 introduced adaptive storage and beta vector indexing](https://www.dolthub.com/blog/2026-05-11-dolt-2-dot-0/). The current schema uses long source text and JSON embeddings. Cortex streams active vectors and retains the best matches for a bounded search. Exact cosine search still reads every active vector.

Before changing existing indexes, benchmark a versioned vector index against that exact search. Compare top-ten recall, query latency, scan time and disk usage. Check the query plan, updates, archived symbols and historical reads. Keep the exact search as a fallback until the supported driver and existing indexes pass those checks.
