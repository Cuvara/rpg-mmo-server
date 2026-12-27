"""Audit only this leg: syntax, JSON, text privacy and exact evidence inventory."""
import ast
import json
import os
from pathlib import Path
import re
import subprocess

BASE = Path(__file__).resolve().parent
ROOT = BASE.parents[5]
PATTERNS = {
    "ipv4": r"\b(?:\d{1,3}\.){3}\d{1,3}\b",
    "deployment_host": r"\b[\w.-]+[.](?:sslip|nip)[.]io\b",
    "uuid_identity": r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
    "jwt": r"\beyJ[\w-]+\.[\w-]+\.[\w-]+\b",
    "pem": "-----BEGIN " + r"[A-Z ]+" + "-----",
    "local_user_path": r"[A-Z]:[/\\]Users[/\\](?!<)[^/\\\s]+",
    "absolute_local_path": r"\b[A-Z]:[/\\](?!<)[^\s\"'<>]+",
}
private = Path(os.environ["GATE_E_PRIVATE"])
targets = {"local_username": os.environ.get("USERNAME", "")}
if (private / "private.json").exists():
    targets.update(json.loads((private / "private.json").read_text()))
counts = dict.fromkeys([*PATTERNS, *targets], 0)
files = [p for p in sorted(BASE.rglob("*")) if p.is_file() and p.name not in ("privacy-scan.json", "evidence-files.txt")]
python_files = documents = streams = records = whitespace = 0
finding_files = {}
for path in files:
    if path.suffix not in (".py", ".json", ".jsonl", ".txt", ".md"):
        continue
    text = path.read_text(encoding="utf-8")
    if path.suffix == ".py":
        ast.parse(text, filename=path.name)
        python_files += 1
    if path.suffix == ".json":
        json.loads(text)
        documents += 1
    if path.suffix == ".jsonl":
        rows = [json.loads(x) for x in text.splitlines() if x.strip()]
        records += len(rows)
        streams += 1
    whitespace += sum(line.rstrip(" \t") != line for line in text.splitlines())
    hits = {key: len(re.findall(pattern, text, re.I)) for key, pattern in PATTERNS.items()}
    hits.update({key: text.count(value) if value else 0 for key, value in targets.items()})
    for key, count in hits.items():
        counts[key] += count
    if any(hits.values()):
        finding_files[path.name] = {k: v for k, v in hits.items() if v}
diff = subprocess.run(["git", "diff", "--check", "--", str(BASE)], cwd=ROOT, capture_output=True)
data = dict(text_files_scanned=sum(p.suffix in (".py", ".json", ".jsonl", ".txt", ".md") for p in files),
    matches=counts, finding_files=finding_files,
    syntax=dict(python_files=python_files, errors=0, method="ast.parse; isolated Python; no bytecode"),
    parse=dict(json_documents=documents, jsonl_streams=streams, jsonl_records=records, errors=0),
    whitespace=dict(trailing_lines=whitespace, git_diff_check_exit_code=diff.returncode),
    tests="NOT_RUN: task spec reserves test suites for the verify session",
    limitation="Patterns and known local identity literals only; final secret literal scan belongs to parent; exported image pixels require visual review")
(BASE / "privacy-scan.json").write_text(json.dumps(data, indent=2) + "\n")
inventory = sorted(p.relative_to(BASE).as_posix() for p in BASE.rglob("*") if p.is_file())
if "evidence-files.txt" not in inventory:
    inventory.append("evidence-files.txt")
(BASE / "evidence-files.txt").write_text("\n".join(sorted(inventory)) + "\n")
print(json.dumps(data, indent=2))
assert not any(counts.values()) and not whitespace and diff.returncode == 0
