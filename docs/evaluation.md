# Measuring Cortex

## Retrieval

Run these from the checkout with Python 3.10+ and a built binary. The scripts scan disposable projects and launch one CLI process per query. Timings include startup. Run on an idle machine and compare builds against the same source tree.

```sh
python scripts/eval-search.py ./cx --minimum 0.95
python scripts/eval-workflows.py ./cx --minimum 0.85
```

The first script checks the original 28 tasks. Add `--profile` to measure startup, 30 fresh-process queries, the same workload over a single CLI pipe and two groups of five refreshes. One group changes a trailing comment. The other inserts blank lines before declarations and checks that only one file is processed and no symbols are archived. The second script reports 12 conversational questions, 10 regression prompts from the 0.10 review (including question marks), 10 additional diagnostic probes without a pass threshold, and 250 controlled queries separately. The latter use 25 operations with competing names. Go and Python have two questions per operation. JavaScript, TypeScript, Java, C#, Rust and C++ have one each. These are repeated retrieval tests across parsers. They cannot establish coding productivity. The Cortex questions have been used during development, so keep new evaluation prompts separate before tuning further.

## Agent behavior

Use at least ten pairs of fresh sessions per agent version. Choose unseen tasks across repositories. Start each pair from identical snapshots with a warm index, identical model settings and identical prompts that do not mention Cortex. Alternate which arm runs first. Keep the CLI available in both. Use the normal opt-in Cortex reminder only in the Cortex arm. Keep MCP disabled in both arms to isolate the reminder. Apply identical acceptance tests and time limits and count failures.

Record one JSON object per session in a local file outside the repository. Use anonymous task IDs and the exact agent version. Set `cx_before_search` only when the agent chose Cortex before broad exploration. Exclude injected hook output. Record wall time in seconds, actual input plus output tokens, tool calls and distinct source files opened. Example schema with illustrative numbers only

```json
{"agent":"example-1","task":"A","arm":"baseline","passed":true,"cx_before_search":false,"seconds":85,"tokens":2100,"calls":6,"files_read":4}
{"agent":"example-1","task":"A","arm":"cortex","passed":true,"cx_before_search":true,"seconds":80,"tokens":2000,"calls":5,"files_read":3}
```

Run `python scripts/eval-sessions.py path/to/sessions.jsonl`. The report includes early use and pass counts across all pairs. Percentage savings use the median of paired percentage changes, excluding zero baselines. A target assessment requires ten successful pairs with positive baselines for every metric. The goals are 90% early use, at least 30% fewer calls, 25% fewer files, 20% fewer tokens, 15% less time and no drop in acceptance rate. Median differences use only tasks where both runs passed. Negative differences mean lower cost with the reminder. This script never starts agents, reads transcripts or contacts a service.
