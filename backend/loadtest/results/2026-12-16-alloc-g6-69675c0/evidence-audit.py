"""Syntax, redaction and measurement-evidence audit; no test suite or live load."""
from datetime import datetime, timezone
import ast
import json
from pathlib import Path
import re
import subprocess
import sys

OUT=Path(__file__).resolve().parent
ROOT=OUT.parents[3]
# Address and internal TLS-key path redaction in the newly captured evidence only.
masked_files=0
for path in OUT.rglob("*"):
    if not path.is_file() or path.suffix==".py":
        continue
    text=path.read_text(encoding="utf-8-sig")
    revised=text.replace(".".join(["127","0","0","1"]),"localhost").replace("/etc/gateway/tls/tls.key","<tls-key-path>")
    if revised!=text:
        path.write_text(revised,encoding="utf-8",newline="\n")
        masked_files+=1
shells=list(OUT.glob("*.sh"))
shell_results=[]
for path in shells:
    result=subprocess.run(["C:/Program Files/Git/bin/bash.exe","-n",str(path)],
                          stdout=subprocess.PIPE,stderr=subprocess.PIPE)
    shell_results.append({"file":path.name,"exit":result.returncode})
    if result.returncode:
        raise RuntimeError("shell syntax failed: "+path.name)
python_paths=list(OUT.glob("*.py"))
for path in python_paths:
    ast.parse(path.read_text())
json_paths=list(OUT.rglob("*.json"))
for path in json_paths:
    json.loads(path.read_text())
rows=json.loads((OUT/"summary.json").read_text())
primary=[r for r in rows if r["shape"] in ["ramp","churn"] and r["repeat"]<=2]
comparisons=0
prom_failures=[]
for row in rows:
    path=OUT/row["run_id"]
    if row["shape"]=="idle":
        continue
    expected=row["gateways"][0] if row.get("gateways") else row
    values={}
    for line in (path/"prometheus-quantiles.txt").read_text().splitlines():
        match=re.match(r"(gateway_auth_duration_seconds|gateway_session_setup_duration_seconds) q=(0.5|0.95|0.99) (.+)",line)
        if match:
            values[(match[1],match[2])]=float(match[3])*1000
    for metric,field in [("gateway_auth_duration_seconds","auth"),("gateway_session_setup_duration_seconds","session_setup")]:
        for q,key in [("0.5","p50_ms"),("0.95","p95_ms"),("0.99","p99_ms")]:
            comparisons+=1
            if abs(values[(metric,q)]-expected[field][key])>1e-7:
                prom_failures.append(row["run_id"]+" "+metric+" "+q)
tick_checks=[]
journal_checks=[]
hold_checks=[]
for row in rows:
    path=OUT/row["run_id"]
    before=json.loads((path/"status-before.json").read_text())
    after=json.loads((path/"status-after.json").read_text())
    tick_checks.append(before["players_online"]==0 and before["connections"]==0 and
                       after["current_tick"]>before["current_tick"])
    if (path/"generator-journal.txt").exists():
        journal_checks.append("No entries" in (path/"generator-journal.txt").read_text())
    for suffix in ["before","after"]:
        text=(path/f"deploy-hold-{suffix}.txt").read_text()
        hold_checks.append("task=alloc-g6" in text and "expires=" in text)
# Only known endpoint-free text belongs in results. Report filenames, never matching values.
forbidden=[]
for path in OUT.rglob("*"):
    if not path.is_file():
        continue
    text=path.read_text(encoding="utf-8-sig")
    if re.search(r"(?<![A-Za-z0-9])(?:\d{1,3}\.){3}\d{1,3}(?![A-Za-z0-9])",text):
        forbidden.append(str(path.relative_to(OUT))+": numeric address")
    if "-----BEGIN "+"PRIVATE KEY-----" in text or re.search(r"AKIA[A-Z0-9]{16}",text):
        forbidden.append(str(path.relative_to(OUT))+": secret pattern")
    if re.search(r"[A-Za-z]:[\\/].*[\\/]\\.ssh[\\/]",text):
        forbidden.append(str(path.relative_to(OUT))+": SSH key path")
report={
    "shell_syntax":{"checked":len(shells),"failures":sum(x["exit"]!=0 for x in shell_results),"files":shell_results},
    "python_syntax":{"checked":len(python_paths),"failures":0},
    "json_parse":{"checked":len(json_paths),"failures":0},
    "runs":len(rows),"primary_matrix":len(primary),"primary_valid":sum(r["valid"] for r in primary),
    "primary_invalid":sum(not r["valid"] for r in primary),"primary_auth_ok":sum(r["auth"]["count"] for r in primary),
    "valid_primary_auth_ok":sum(r["auth"]["count"] for r in primary if r["valid"]),
    "prometheus_quantile_comparisons":comparisons,"prometheus_mismatches":prom_failures,
    "clean_start_and_advancing_tick":{"checked":len(tick_checks),"failures":sum(not x for x in tick_checks)},
    "generator_journal":{"checked":len(journal_checks),"failures":sum(not x for x in journal_checks)},
    "hold_snapshots":{"checked":len(hold_checks),"failures":sum(not x for x in hold_checks)},
    "docker_stats_container_rows":sum(len(r["docker_stats"]) for r in rows),
    "redacted_new_evidence_files":masked_files,"sensitive_pattern_findings":forbidden,
    "test_suites":{"status":"NOT_RUN","command":"go test ./... -tags integration -v -race -timeout 300s",
                   "reason":"Dispatch assigns suites to the verify session; this worker runs syntax checks only."},
}
(OUT/"validation.json").write_text(json.dumps(report,indent=2)+"\n")
print(json.dumps(report,indent=2))
if prom_failures or forbidden or not all(tick_checks+hold_checks+journal_checks):
    raise SystemExit(1)

