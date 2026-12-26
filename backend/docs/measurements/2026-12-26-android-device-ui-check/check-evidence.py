"""Compile edited Python and parse retained JSON; no test suites or device I/O."""
import json
from pathlib import Path
import py_compile

out = Path(__file__).parent
scripts = sorted(out.glob("*.py"))
for path in scripts:
    py_compile.compile(str(path), doraise=True)
documents = sorted(path for path in out.glob("*.json") if path.name != "checks.json")
for path in documents:
    json.loads(path.read_text(encoding="utf-8"))
streams = sorted(out.glob("*.jsonl"))
rows = [json.loads(line) for path in streams for line in path.read_text(encoding="utf-8").splitlines()]
result = dict(
    python_syntax=dict(passed=len(scripts), failed=0, command="python check-evidence.py (py_compile.compile, doraise=True)"),
    json_parse=dict(passed=len(documents) + 1, failed=0, includes_checks_json=True),
    jsonl_parse=dict(files=len(streams), rows=len(rows), failed=0),
    test_suites=dict(status="NOT_RUN", command="test suites", reason="Implementation spec permits syntax checks only; verify session owns tests"),
    tooling_note="An initial inline Python invocation failed before checks due to PowerShell native argument quoting; replaced by this file-based invocation.",
)
(out / "checks.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
json.loads((out / "checks.json").read_text(encoding="utf-8"))
names = sorted(set([p.name for p in out.iterdir() if p.is_file()] + ["evidence-files.txt"]))
(out / "evidence-files.txt").write_text("\n".join(names) + "\n", encoding="utf-8")
print(json.dumps(result, indent=2))
print("Evidence files:", len(names))
