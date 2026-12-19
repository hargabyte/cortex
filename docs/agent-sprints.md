# Cortex agent workflow

Use `cx` at the start of a task or after losing context. In a terminal it opens a numbered menu. In a pipe it prints a short guide and exits. The guide reports the executable, project root and index status, and warns when another executable would win on PATH. The optional `scripts/cx-session-hook.sh` reads that guide. Point `CX_BIN` at the intended executable when multiple versions are installed.

## Scan and review

1. Choose 5 or run `cx scan`. The first scan builds an index. Later scans check content hashes, including files outside Git.
2. Ask a question or run `cx "fix session recovery"`. Follow `next` with `cx call --pipe`, or choose Inspect, Callers or Impact in the menu.
3. Before editing, run `cx check <path>`. Before updating the baseline, review pending edits with option 4. Use `cx refresh --dry-run` to preview the scan.
4. To save a reference point, run `cx scan --tag before-refactor`. After updating the index, run `cx --since before-refactor`. Add a quoted task to narrow the changes.

The revision is a Dolt commit. Git hashes are separate metadata. History compares active symbols by file, kind, receiver and name. It suppresses line-only moves for a unique match. An ambiguous match is labeled, and a file rename can appear as a removal and an addition. Direct callers and tests come from resolved dependencies. For removed symbols, they come from the previous scan. Symbol IDs remain specific to a scan. The raw scan counts reflect stored rows, so use the history view for logical changes.

## Local checks

Measurements used Windows, Go 1.26.5 and the embedded driver v2.4.1. The fixed project was a disposable copy of `cmd/`, `internal/` and `go.mod` at `82c21ef`. It contained 164 indexed files, 4,528 symbols and 11,664 dependencies with the original test exclusion. New default scans include Go tests and indexed 241 files and 5,970 symbols. Measurements are local development runs and sensitive to system load.

| Process wall time | Original | During implementation, fixed files | Including tests |
| --- | ---: | ---: | ---: |
| Initial scan, one run | 30.06 s | 7.28 s | 7.87 s |
| Unchanged scan, median of five | 302 ms | 110 ms | 114 ms |
| One body edit, median of five | 326 ms | 193 ms | 206 ms |

The scan timings precede the final optimization that skips unchanged Go callers when the changed names do not occur in their source. The scanner batches SQL writes and keeps dependency replacement in the same transaction as symbols and hashes.

For a reproducible ranking check, run `./scripts/evaluate-cortex.ps1 -Binary ./dist/cx.exe -Project <fixture>` on the fixed project with the original exclusion. The 20 prompts are development examples used to tune search. The score counts one query per task and checks whether the expected file appears among the first three locations. It does not measure whether an agent independently chooses Cortex.

The final build returned the expected file in the first three locations on 17 of 20 tasks. The median response was 2,423 bytes rounded to the nearest byte. The three misses concerned token budgeting, dependency storage and change detection. These labels describe this fixture only. Ten scripted fresh starts exercised subdirectory discovery, a conflicting executable on PATH, explicit indexing, task lookup, inspection and the in-app command line. All ten passed. Independent model adoption remains unmeasured.

The exact-name lookup used the name index with no call graph. After the test suite finished, 30 fresh processes per fixture reduced median lookup time from 185 to 146 ms on Cortex and from 161 to 128 ms on a generated project with 10,000 symbols. The respective p95 times fell from 213 to 159 ms and from 172 to 138 ms. The 30% reduction target is still open in `cortex-112`. Wall times vary substantially while the Go linker and tests compete for memory. A later run during parallel testing took several seconds for the first access to each fixture, so the scan medians above should not be treated as latency guarantees.

## Dolt decision

Keep exact cosine search. The opt-in test in `internal/store/vector_experiment_test.go` creates disposable databases with normalized 384-dimensional vectors. At 10,000 vectors the engine used the vector index for Euclidean distance. It returned only 31.3% of the exact top ten across 30 queries. The p95 was 1.07 ms versus 4.00 ms for in-memory exact cosine. Storage grew from 77.3 MB to 117.7 MB. Updates, deletion and historical reads worked at that size. Building the index at 100,000 vectors panicked in the embedded engine, so no retrieval result exists at that size. Run the larger experiment only in an isolated test process.

The published Go driver checked during this work still pinned an earlier engine. Installing the standalone Dolt CLI does not change the embedded engine. Track the eventual upgrade in `cortex-108`. Cortex rejects `ANALYZE TABLE` in the SQL command because it can panic in this build.
