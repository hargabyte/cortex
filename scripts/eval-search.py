"""Run from a Cortex checkout with Python 3.10+ and a built cx. No network."""
import argparse
import json
import shutil
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

# Original 20 prompts. The scan implementation moved from cmd to scan.
CORTEX = {
    "fix session recovery": "cmd/session.go",
    "fix scan metadata": "store/db.go",
    "improve full text search": "store/fts.go",
    "refactor ParseLanguageFlag": "scan/scan.go",
    "fix git branch detection": "scan/scan.go",
    "fix broken dependencies": "diff/inlinedrift.go",
    "update scan overview": "scan/scan.go",
    "improve call graph extraction": "extract/callgraph.go",
    "find related tests": "context/target.go",
    "fix token budget": "context/smart.go",
    "change automatic excludes": "exclude/autoexclude.go",
    "fix project root": "config/config.go",
    "change tool schema": "mcp/server.go",
    "improve hybrid scoring": "context/smart.go",
    "fix semantic search": "cmd/find.go",
    "update coverage import": "cmd/coverage.go",
    "refactor LoadConfig": "config/config.go",
    "fix dependency storage": "store/deps.go",
    "change GenerateEntityID": "extract/entity.go",
    "fix change detection": "diff/scan.go",
}

# Small fixtures exercise naming conventions, reordered terms and test distractors.
FIXTURES = {
    "python": ({
        "billing.py": "def calculate_invoice_total(rows):\n    return sum(rows)\n",
        "accounts.py": "def reset_password(user):\n    return user\n",
        "jobs.py": "def schedule_retry(job):\n    return job\n",
        "stock.py": "def reserve_stock(items):\n    return items\n",
        "test_accounts.py": "def test_reset_password():\n    pass\n",
    }, {
        "fix invoice total": "billing.py",
        "fix password reset": "accounts.py",
        "refactor schedule_retry": "jobs.py",
        "change stock reservation": "stock.py",
    }),
    "typescript": ({
        "network.ts": "export function parseHTTPResponse(input: string) { return input; }",
        "checkout.ts": "export function validatePaymentToken() { return true; }",
        "preferences.ts": "export function saveUserSettings() { return true; }",
        "session.ts": "export function revokeAccessToken() { return true; }",
        "checkout.test.ts": "function testValidatePaymentToken() { return false; }",
    }, {
        "fix HTTP response parsing": "network.ts",
        "fix payment token": "checkout.ts",
        "change user settings": "preferences.ts",
        "refactor revokeAccessToken": "session.ts",
    }),
}


def profile(binary, project, run, tasks):
    """Time a fixed workload on the disposable checkout only."""
    def timed(*args):
        start = time.perf_counter()
        result = run(*args)
        return result, (time.perf_counter() - start) * 1000

    def report(label, values):
        print(label, "runs", len(values), "median ms", round(statistics.median(values)),
              "max ms", round(max(values)))

    report("startup", [timed("--for-agents")[1] for _ in range(10)])
    prompts = (list(tasks) * 2)[:30]
    report("fresh process", [timed(q, "--budget", "1200")[1] for q in prompts])
    requests = [json.dumps({"tool": "cx_context", "args": {
        "smart": q, "compact": True, "budget": 1200}}) for q in prompts]
    start = time.perf_counter()
    raw = subprocess.check_output([binary, "call", "--pipe"], cwd=project,
                                  input=("\n".join(requests) + "\n").encode(), timeout=120)
    elapsed = time.perf_counter() - start
    replies = [json.loads(line)["result"] for line in raw.splitlines()]
    if len(replies) != len(prompts) or any(r["freshness"] != "current" for r in replies):
        raise RuntimeError("incomplete pipe batch")
    print("pipe mean ms per request", round(1000 * elapsed / len(prompts)))
    source = project / "internal/cmd/session.go"
    before = source.read_bytes()
    timings = []
    for i in range(5):
        source.write_bytes(before + f"\n// profile {i}\n".encode())
        refresh, ms = timed("refresh")
        if refresh["files"] != 1:
            raise RuntimeError(refresh)
        timings.append(ms)
    report("one file refresh", timings)
    timings = []
    for i in range(5):
        source.write_bytes(b"\n" * (i + 1) + before)
        refresh, ms = timed("refresh")
        if refresh["files"] != 1 or refresh.get("archived", 0):
            raise RuntimeError(f"line shift relinked unrelated declarations {refresh}")
        timings.append(ms)
    report("line shift refresh", timings)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--minimum", type=float, default=0.95)
    parser.add_argument("--profile", action="store_true")
    options = parser.parse_args()
    binary = options.binary.resolve(strict=True)
    src = Path(__file__).resolve().parents[1]
    total = first = hits = 0
    timings = []
    with tempfile.TemporaryDirectory() as temp:
        for name in ("cortex", *FIXTURES):
            project = Path(temp) / name
            project.mkdir()
            (project / ".git").mkdir()
            if name == "cortex":
                for folder in ("internal", "cmd"):
                    shutil.copytree(src / folder, project / folder)
                shutil.copyfile(src / "go.mod", project / "go.mod")
                tasks = {task: "internal/" + path for task, path in CORTEX.items()}
            else:
                files, tasks = FIXTURES[name]
                for path, content in files.items():
                    (project / path).write_text(content, encoding="utf8")

            def run(*args):
                result = subprocess.check_output(
                    [binary, *args, "--format=json"], cwd=project, timeout=120)
                return json.loads(result)

            scan = run("scan")
            refresh = run("refresh")
            print(name, scan["files"], "files, scan / refresh (ms)",
                  scan["duration_ms"], refresh["duration_ms"])
            for task, target in tasks.items():
                if not (project / target).is_file():
                    raise ValueError(f"Outdated expectation {target}")
                start = time.perf_counter()
                result = run(task, "--budget", "1200")
                timings.append((time.perf_counter() - start) * 1000)
                if result["freshness"] != "current":
                    raise ValueError("unexpected stale result")
                paths = [m["location"].split(":")[0] for m in result.get("matches", [])[:3]]
                total += 1
                first += int(paths[:1] == [target])
                hits += int(target in paths)
                if paths[:1] != [target]:
                    print("top3" if target in paths else "miss", task, target, paths)
            if name == "cortex" and options.profile:
                profile(binary, project, run, tasks)
            print(f"cumulative top1={first}/{total} top3={hits}/{total}")
    print(f"median={statistics.median(timings):.0f}ms max={max(timings):.0f}ms")
    return int(hits / total < options.minimum)


if __name__ == "__main__":
    raise SystemExit(main())
