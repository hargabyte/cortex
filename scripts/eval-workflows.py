"""Independent prompts plus controlled cross-language retrieval. No agent or server."""
import argparse
import json
from pathlib import Path
import re
import shutil
import statistics
import subprocess
import tempfile
import time

# Expected files fixed before the sprint. Keep this score separate from templates.
PROJECT = {
"where does Cortex decide which project a nested folder belongs to": ["config/config.go"],
"fix startup showing a current index after a source file was deleted": ["scan/hint.go","cmd/session.go"],
"change the menu shown when I type cx": ["cmd/ui.go"],
"stop the MCP server from allowing writes": ["cmd/serve.go","mcp/server.go"],
"where does the model get downloaded for semantic search": ["embeddings/model.go","embeddings/local.go"],
"make it easier to resume the last saved task": ["cmd/continuity.go","cmd/cx_cmd.go"],
"why is the code search ranking tests above production code": ["context/symbols.go","context/smart.go"],
"how does the agent decide which tests to suggest": ["context/target.go","context/brief.go"],
"skip vendor folders when scanning a project": ["exclude/autoexclude.go","exclude/paths.go","scan/scan.go","config/config.go"],
"fix paging when a response exceeds the byte limit": ["context/brief.go"],
"preserve existing Codex settings when installing globally": ["cmd/codex.go","cmd/setup.go"],
"trace how Python function calls are extracted": ["extract/callgraph_python.go","extract/callgraph.go"]}

# Additional regression set from the 0.10 review. Retain punctuation to
# exercise the Windows task dispatcher, including quoted questions.
REVIEW = {
    "Where is my saved query kept between coding sessions?": ["cmd/continuity.go"],
    "The editor is halfway through a change and the file won't parse, how do we fall back?": ["context/live.go","scan/scan.go"],
    "Why are large patches ignored when learning which files tend to change together?": ["scan/coedit.go"],
    "Where do we prevent a child process from launching another MCP instance?": ["cmd/serve.go"],
    "How are the hashes for untracked files compared with the previous scan?": ["diff/scan.go"],
    "Find the logic that keeps my own instructions intact when removing Cortex": ["cmd/setup.go","cmd/codex.go"],
    "How does the startup hook avoid injecting project text?": ["cmd/adoption.go"],
    "Where does a wildcard get expanded into matching source paths?": ["context/target.go"],
    "How can I read the embedding from an older revision?": ["store/embeddings.go"],
    "Where is the continuation offset computed for a page of file changes?": ["diff/page.go"],
}

# Same behavior across languages, with competing names and unrelated filenames.
# Each case is (symbol, body, two independently worded questions).
CASES = [
    ("InvoiceTotal", "price + tax", "fix the invoice total after tax", "where do we compute the total on an invoice"),
    ("InvoiceDiscount", "price - discount", "change the discount on invoices", "why is the invoice discount negative"),
    ("ShippingTotal", "weight * rate", "adjust shipping total", "where is total shipping cost calculated"),
    ("ReserveStock", "available - quantity", "fix stock reservation", "reserve stock when an order arrives"),
    ("ReleaseStock", "available + quantity", "release stock after cancellation", "where do we release reserved stock"),
    ("RetryDelay", "attempt * interval", "make retries wait longer between attempts", "fix retry delay"),
    ("RetryLimit", "attempt < maximum", "raise the retry limit", "limit the number of retries"),
    ("ResetPassword", "password != previous", "fix password reset", "where do users reset a password"),
    ("ValidatePassword", "length >= minimum", "change password validation", "validate password length on signup"),
    ("ValidateToken", "expires > now", "validate the token expiry", "why does token validation fail"),
    ("RefreshToken", "now + lifetime", "refresh a token before expiry", "change token refresh timing"),
    ("SessionTimeout", "now - started", "increase session timeout", "fix the timeout for an idle session"),
    ("SessionLimit", "active < maximum", "limit simultaneous sessions", "raise the active session limit"),
    ("PageOffset", "page * size", "correct the offset on page two", "fix paging offset"),
    ("PageCount", "total / size", "adjust the page count", "how do we count pages of results"),
    ("UploadLimit", "size <= maximum", "increase upload limit", "limit the size of an upload"),
    ("DownloadProgress", "received / size", "fix download progress", "where is progress for downloads calculated"),
    ("ParseHeader", "header != empty", "fix header parsing", "parse an empty request header"),
    ("ParseResponse", "status == success", "fix response parsing", "how do we parse a successful response"),
    ("CacheSize", "count * width", "adjust cache size", "compute the size of the cache"),
    ("CacheExpiry", "created + lifetime", "change cache expiry", "where is the expiry of cache entries set"),
    ("FileSize", "blocks * width", "calculate file size", "fix the size of an empty file"),
    ("FilePermission", "role == owner", "check file permissions", "who has permission to read the file"),
    ("UserPermission", "role == admin", "change user permissions", "fix permission checks for users"),
    ("UserQuota", "quota - used", "fix user quota", "where do we compute remaining quota for a user"),
]
LANGUAGES = {"go": 2, "py": 2, "js": 1, "ts": 1, "rs": 1, "cs": 1, "java": 1, "cpp": 1}


def source(ext, name, body):
    words = re.findall("[A-Z][a-z]+", name)
    snake = "_".join(words).lower()
    lower = name[0].lower() + name[1:]
    a, op, b = body.split()
    boolean = op in {"!=", "==", "<", ">", "<=", ">="}
    ret = "bool" if boolean else "int"
    jret = "boolean" if boolean else "int"
    expr = f"return {body};"
    return {
        "py": f"def {snake}({a}, {b}):\n    return {body}",
        "go": f"package example\nfunc {name}({a}, {b} int) {ret} {{ {expr} }}",
        "js": f"export function {lower}({a}, {b}) {{ {expr} }}",
        "ts": f"export function {lower}({a}: number, {b}: number) {{ {expr} }}",
        "rs": f"pub fn {snake}({a}: i32, {b}: i32) -> {'bool' if boolean else 'i32'} {{ {body} }}",
        "cs": f"class {name}Service {{ public {ret} {name}(int {a}, int {b}) {{ {expr} }} }}",
        "java": f"class {name}Service {{ public {jret} {lower}(int {a}, int {b}) {{ {expr} }} }}",
        "cpp": f"{ret} {lower}(int {a}, int {b}) {{ {expr} }}",
    }[ext] + "\n"


# Recorded after development. Report independently of the release gates.
PROBES = {
    "where can we raise the maximum number of pending files that can be previewed": ["context/live.go"],
    "avoid keeping the database locked while waiting for the next tool request": ["mcp/server.go"],
    "explain how incomplete indexing is handled when loading a model fails": ["scan/scan.go"],
    "where are tag multipliers applied to search results": ["context/smart.go"],
    "how do we distinguish a test file from normal Python code": ["extract/testfuncs.go"],
    "where do we protect code from edits outside the repository": ["config/config.go", "context/target.go", "diff/scan.go"],
    "find the source of the menu item numbers in the terminal": ["cmd/ui.go"],
    "which code decides whether graph edges need to be reinserted": ["store/scan.go"],
    "where do we check that a downloaded file has the correct checksum": ["embeddings/model.go"],
    "why does a missing project tell an agent to scan first": ["cmd/session.go", "cmd/adoption.go", "mcp/server.go"],
}


def evaluate(binary, root, tasks):
    def run(*args):
        return subprocess.check_output([binary, *args, "--format=json"], cwd=root, timeout=120)
    if not (root / ".cx").exists():
        run("scan")
    rows = []
    for prompt, expected in tasks:
        start = time.perf_counter()
        raw = run(prompt, "--budget", "1200")
        elapsed = round(1000 * (time.perf_counter() - start))
        result = json.loads(raw)
        if result["freshness"] != "current":
            raise RuntimeError("unexpected drift")
        matches = result.get("matches", [])[:3]
        paths = [m["location"].split(":")[0] for m in matches]
        rank = next((i for i, p in enumerate(paths, 1) if p in expected), 0)
        if not rank:
            print("miss", root.name, prompt, paths)
        rows.append((rank, elapsed, len(raw)))
    return rows


def report(label, rows):
    ranks, times, sizes = zip(*rows)
    hits = sum(bool(rank) for rank in ranks)
    print(label, len(rows), "first", ranks.count(1), "top3", hits,
          "median ms", statistics.median(times), "median bytes", statistics.median(sizes))
    return hits / len(rows)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=lambda s: Path(s).resolve(strict=True))
    parser.add_argument("--minimum", type=float, default=0.85)
    parser.add_argument("--project-only", action="store_true")
    parser.add_argument("--review-minimum", type=float, default=0.70)
    args = parser.parse_args()
    src = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp) / "cortex"
        for folder in ("cmd", "internal"):
            shutil.copytree(src / folder, root / folder)
        shutil.copy(src / "go.mod", root)
        (root / ".git").mkdir()
        tasks = [(q, ["internal/" + p for p in paths]) for q, paths in PROJECT.items()]
        score = report("project", evaluate(args.binary, root, tasks))
        review = [(q, ["internal/" + p for p in paths]) for q, paths in REVIEW.items()]
        reviewed = report("review", evaluate(args.binary, root, review))
        probes = [(q, ["internal/" + p for p in paths]) for q, paths in PROBES.items()]
        report("probes", evaluate(args.binary, root, probes))
        failed = score < args.minimum or reviewed < args.review_minimum
        if args.project_only:
            return int(failed)
        all_rows = []
        for ext, variants in LANGUAGES.items():
            root = Path(temp) / ext
            root.mkdir()
            (root / ".git").mkdir()
            tasks = []
            for i, (name, body, *questions) in enumerate(CASES):
                path = root / f"operation{i:02}.{ext}"
                path.write_text(source(ext, name, body), encoding="utf8")
                tasks.extend((q, [path.name]) for q in questions[:variants])
            rows = evaluate(args.binary, root, tasks)
            report(ext, rows)
            all_rows.extend(rows)
        controlled = report("controlled", all_rows)
        return int(failed or controlled < args.minimum)


if __name__ == "__main__":
    raise SystemExit(main())
