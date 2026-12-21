#!/usr/bin/env python3
"""Summarise a feasibility stop without turning missing runs into results.

Run only after session2.py has finished its finally cleanup. The record's
sections 1-5 and all session-1 evidence stay immutable.
"""
import json
import re
import subprocess as sp
import sys

import session2 as s


def read(rel):
    return json.loads((s.RESULTS / rel).read_text(encoding="utf-8"))


def audit():
    baseline = sp.run(["git", "show", "1de99ba5:" + s.p.RECORD], cwd=s.REPO,
        capture_output=True, check=True).stdout.replace(b"\r\n", b"\n")
    record = (s.REPO / s.p.RECORD).read_bytes().replace(b"\r\n", b"\n")
    if not record.startswith(baseline):
        raise RuntimeError("sections 1-5 changed")
    patterns = {
        "IPv4": r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])",
        "account_id": r"\b\d{12}\b",
        "cloud_resource_id": r"\b(?:i|eni|vpc|subnet|vol)-[0-9a-f]{8,}\b",
        "cloud_hostname": r"\bip-(?:\d+-){3}\d+(?:\.[\w.-]+)?\b",
        "cloud_DNS": r"\b[\w.-]+\.(?:compute\.internal|amazonaws\.com)\b",
        "private_key": r"-----BEGIN (?:RSA |OPENSSH |EC )?PRIVATE KEY-----|AGE[-]SECRET[-]KEY[-]",
        "secret_assignment": r"(?:JOIN_TOKEN_SECRET|TRANSPORT_KEY|JWT_SECRET|REDIS_PASSWORD|POSTGRES_PASSWORD)=[A-Za-z0-9+/=_-]{16,}",
    }
    files = sorted(path for path in s.RESULTS.rglob("*") if path.is_file())
    helpers = [s.HERE / name for name in ("session2.py", "remote.py", "resume2.py", "finalize2.py", "worker-report-session2.md")
               if (s.HERE / name).is_file()]
    json_files = [path for path in files if path.suffix == ".json"]
    for path in json_files:
        json.loads(path.read_text(encoding="utf-8"))
    scans = [(str(path.relative_to(s.REPO)), path.read_text(encoding="utf-8")) for path in files + helpers]
    scans.append((s.p.RECORD + " section 6+", record[len(baseline):].decode()))
    findings = [{"path": path, "pattern": kind} for path, text in scans
                for kind, pattern in patterns.items() if re.search(pattern, text)]
    if findings:
        raise RuntimeError(json.dumps(findings, indent=2))
    diff = sp.run(["git", "diff", "--check"], cwd=s.REPO, capture_output=True, text=True)
    if diff.returncode:
        raise RuntimeError(diff.stdout + diff.stderr)
    result = {"at": s.now(), "json_files_parsed": len(json_files), "json_errors": 0,
        "result_files_scanned": len(files), "new_helper_and_report_files_scanned": len(helpers),
        "appended_record_regions_scanned": 1, "patterns": list(patterns), "findings": [],
        "sections_1_through_5_preserved": True, "git_diff_check_exit": diff.returncode,
        "test_suites_run": 0}
    print(json.dumps(result, indent=2))
    return result


def main():
    result = read("resume/session/execution-result.json")
    if result["status"] != "BLOCKED":
        raise RuntimeError("only an actual feasibility stop may use this finalizer")
    if result["cleanup_errors"]:
        raise RuntimeError("cleanup errors require recovery before finalisation")
    before = read("session/vm-preflight-1.json")
    after = read("resume/session/vm-after-teardown.json")
    clean = read("resume/cleanup/result.json")
    verify = read("resume/server-setup/cleanup/verify.json")
    hold = read("resume/session/hold-cleared.json")
    handover = read("resume/cleanup/generator-handover.json")
    rules = [read("preflight-probe/cleanup/rules.json"), read("resume/cleanup/rules.json")]
    made = [rule for row in rules for rule in row["created"]]
    revoked = [rule for row in rules for rule in row["revoked"]]
    remaining = [rule for row in rules for rule in row["remaining"]]
    fields = ("id", "image_id", "started_at", "restart_count", "status", "exit_code", "oom_killed", "health")
    def meta(facts):
        return {c["name"]: {k: c.get(k) for k in fields} for c in facts["containers"] if c["project"] == "rpg-mmo-meta"}
    meta_before, meta_after = meta(before), meta(after)
    changed = [name for name in set(meta_before) | set(meta_after) if meta_before.get(name) != meta_after.get(name)]
    assert not clean["errors"] and not remaining and set(made) == set(revoked)
    assert hold["current_absent"] and hold["legacy_absent"]
    assert handover["state"] == "running" and handover["left_running_by_instruction"]
    assert all(not verify[k]["label_matches"] and not verify[k]["prefix_matches"] for k in ("containers", "volumes", "networks"))
    assert read("resume/cleanup/server-directory.json")["absent"]
    assert read("resume/cleanup/generator-directory.json")["absent"]
    order = [("c0", 1), ("A", 1), ("B", 1), ("A", 2), ("B", 2), ("A", 3), ("B", 3), ("Ap", 1), ("c0", 2)]
    runs = [{"run_id": f"q2co-20261221-{arm}-r{n}", "arm": arm, "execution": "NOT_RUN",
        "validity": "NOT_EVALUATED", "reason": "F2 provision-plan: live tenant state inspection unavailable"} for arm, n in order]
    # Selected read-only tooling evidence from the workstation command, without
    # persisting an address or any identity contents.
    s.write("session/tenant-secret-tooling-probe.json", {"observed_by_utc": "2026-12-21T03:32:02.5765685Z",
        "method": "read-only SSH: command -v age age-keygen; test -f default operator tenant-secrets identity",
        "age_present": True, "age_keygen_present": True, "default_tenant_identity_present": False,
        "identity_contents_read": False})
    baseline = read("session/source.json")
    source_trees = {}
    for path in ("backend/deploy", "backend/loadtest/load", "backend/loadtest/cmd", "backend/shared"):
        old = sp.run(["git", "rev-parse", "8ead4b86:" + path], cwd=s.REPO, capture_output=True, check=True).stdout.decode().strip()
        new = sp.run(["git", "rev-parse", "1de99ba5:" + path], cwd=s.REPO, capture_output=True, check=True).stdout.decode().strip()
        source_trees[path] = {"original_tree": old, "amendment_tree": new, "equal": old == new}
    assert all(row["equal"] for row in source_trees.values())
    s.write("session/source-tree-comparison.json", source_trees)
    summary = {"status": "BLOCKED", "condition": "F2 provision-plan (unverified)", "verdict": "INCONCLUSIVE",
        "reason": "Unprivileged setup helper could not inspect the protected live tenant registry; no assertion that q2co was in use.",
        "raw_failure_evidence": "resume/session/server-setup-output.json", "original_registration": baseline["original_registration"],
        "amendment_source": baseline["source_commit"], "runs": runs, "valid_A_runs": 0, "valid_B_runs": 0,
        "invalid_runs": 0, "mandatory_runs_executed": 0, "optional_runs_executed": 0, "smokes_executed": 0,
        "performance_measurements": None, "absolute_rules": "P1-P10 NOT_EVALUATED", "stop_rules": "S1-S4 NOT_EVALUATED (no run)",
        "control_comparison": "NOT_EVALUATED", "cohosting_attribution": "NOT_EVALUATED",
        "environment": {"server_type": read("session/instances.json")["server_type"],
            "generator_type": read("session/instances.json")["generator_type"],
            "memory_total_mib": before["memory_kib"]["MemTotal"] / 1024,
            "memory_available_mib": before["memory_kib"]["MemAvailable"] / 1024,
            "swap_used_mib": (before["memory_kib"]["SwapTotal"]-before["memory_kib"]["SwapFree"])/1024,
            "root_available_mib": before["disk"]["available_bytes"]/1024**2,
            "root_total_mib": before["disk"]["total_bytes"]/1024**2,
            "gameserver_image": before["images"]["rpg-mmo/gameserver-dotnet:dev"]},
        "cleanup": {"tenant_provisioned": False, "tenant_started": False, "tenant_purge": "NOT_RUN: no tenant created",
            "temporary_rules_created": len(made), "temporary_rules_revoked": len(revoked), "temporary_rules_remaining": len(remaining),
            "game_udp_rules_created": 0, "hold_cleared_at": hold["at"], "hold_paths_absent": 2,
            "server_directory_removed": True, "generator_directory_removed": True, "generator_handover": handover,
            "tenant_object_counts": {k: 0 for k in ("containers", "volumes", "networks")}, "errors": clean["errors"]},
        "burn_in": {"first_provision": None, "first_tenant_start": None, "last_purge": None, "tenant_window": "NONE",
            "meta_containers_compared": len(meta_before), "meta_containers_changed": changed,
            "last_vm_observation_at": after["at"], "timer_left_active": "ActiveState=active" in after["burn_in_timer"]["stdout"]},
        "limitations": ["No timed run, docker-stats sample, process result or performance verdict exists.",
            "Live registry/state checks were incomplete; no tenant lifecycle command ran.",
            "Initial setup helper used an unprivileged filesystem read; this is an instrumentation/access limitation, not a service failure.",
            "Default operator tenant-secrets identity was absent in a separate read-only probe; real provision was not reached.",
            "F13 purge after dry deprovision is also unresolved by source inspection, not an executed refusal.",
            "Generator was left running for lane E by coordinator instruction, overriding the original stop requirement."]}
    s.write("summary.json", summary)
    report = f"""
## 6. Session 2 result: BLOCKED during F2 state inspection (2026-12-21 UTC)

**Session status: BLOCKED (`provision-plan`, F2 not established). Co-hosted verdict:
INCONCLUSIVE under 3.9 item 2. No tenant was provisioned and no load run occurred.**
Sections 1-5 are preserved from amendment commit `1de99ba5`. Evidence is in
`../../loadtest/results/2026-12-21-q2co-1de99ba/`, including `summary.json`.

### 6.1 What stopped execution

Amendment A1 resolved session 1's F4 stop: all **17** meta-project containers satisfied
the amended check (16 running services and one successful retained initializer).
The next setup attempt stopped before F2 could establish that the tenant id and
allocated block were free. The new setup helper tried an **unprivileged filesystem
read** of the live tenant registry and received `PermissionError` on its protected
state directory. See `resume/session/server-setup-output.json` and the retained
traceback. This is a helper/access limitation, **not evidence that `q2co` exists or
that the shared stack is unhealthy**. The helper had not invoked `tenant.sh` yet.
The session stopped and cleaned up; it did not bypass the registry check or change
permissions on live state. A future setup needs an explicit read of the protected
registry and state through the available operator privilege before F2 can be decided.

A separate read-only tooling probe found `age` and `age-keygen` present but the
default operator tenant-secrets identity absent (`session/tenant-secret-tooling-probe.json`).
The archived provisioning scripts require that identity for `provision --apply`.
No identity was created, copied or read; provision was not reached, so this is a
second setup dependency, **not an observed provision refusal**. Source inspection
also found that F13's purge after a *dry* deprovision plan leaves a registered
tenant that `purge-tenant.sh` refuses; F13 was not executed. These dependencies
need resolution before another execution; sections 1-5 are not reinterpreted here.

### 6.2 Environment and setup observations

| Observation | Session 2 evidence / result |
|---|---|
| Source | amendment `1de99ba5`, original registration `8ead4b86`; deploy/loadtest/shared source trees equal between those commits (`session/source-tree-comparison.json`) |
| Hosts | shared `m7i-flex.large` server and separate `c7i-flex.large` generator, same VPC and AZ |
| CD and holds before setup | 100 latest CD rows in each of 2 snapshots, 0 active; both hold paths initially absent |
| F4 (A1) | 17/17 containers passed; identities/states/images/StartedAt/restart/OOM/health fields unchanged in the final comparison |
| F5 images | all five required local tags present; game-server/gateway dev tags match running dev containers; revision `385edcf5c5ab4bbf5d7a9ccb8edef620399acb6d` |
| F7 host memory | MemTotal **{summary['environment']['memory_total_mib']:.2f} MiB**, MemAvailable **{summary['environment']['memory_available_mib']:.2f} MiB**, above 1,500 MiB |
| F8 disk | available **{summary['environment']['root_available_mib']:.2f} MiB**, above 1,536 MiB; total **{summary['environment']['root_total_mib']:.2f} MiB** |
| Setup differences from 2.2 / 3.2 | root filesystem is about 47.4 GiB, rather than the registered approximate 29 GB; pre-existing swap used **{summary['environment']['swap_used_mib']:.2f} MiB**; no disk or swap configuration changed |
| Generator build | 2/2 cross-builds succeeded, identical SHA256 `961274fe1f1fd8fab7b78401fe9d912571431a18818943d4ef590c15da0d033c`; Linux amd64, CGO off, Go 1.27.0; second copy uploaded |
| Generator start / clock | start requested `2026-12-21T03:29:39.074318Z` from stopped; server and generator chrony normal, offsets below 0.2 s |
| Burn-in timer | active/waiting before and after setup, never stopped |
| Tenant readiness / smoke / timed phase | NOT RUN; no tenant command, process window or loadtest process started |

The first controller was stopped by its verified, session-owned PID while waiting
for generator SSH, before tenant setup, so the task lead's new cleanup instruction
could be applied. `resume2.py` reconstructed only this session's rule ids and hold,
renewed the hold, and continued setup. The interruption and resumption are retained
in `resume/session/events/001-controller-resumed.json`; no timed evidence was lost.

### 6.3 Registered runs, rules and expectations

| Registered run id | Arm | Execution / validity | Reason |
|---|---|---|---|
"""
    report += "".join(f"| `{row['run_id']}` | {row['arm']} | NOT RUN / not evaluated | F2 state inspection incomplete |\n" for row in runs)
    report += """
Valid A **0/3**, valid B **0/3**, invalid runs **0**, mandatory runs executed **0/8**,
supplementary Ap **0/1**, five-player smokes **0/2**. No run id was issued to a
generator process; these are the registered ids of the arms not reached.

| Required measurement, for both `map_01` and `map_02` | Result |
|---|---|
| Tick p99, 16.67 ms comparison, mean, overruns and 60 Hz liveness | NOT MEASURED |
| CPU median/max, memory max, CFS throttling; all seven tenant services | NOT MEASURED |
| KiB/s per client, snapshot interval p99, max gap and received ratio | NOT MEASURED |
| Joined/failed/sealed players, binding and right-container checks | NOT MEASURED |
| Run-window host busy/steal, minimum MemAvailable and database connection peak | NOT MEASURED |

P1-P10, S1-S4, the A/B control comparison, c0 drift and co-hosting attribution are
**NOT EVALUATED**. The loaded expectations in 3.2 remain untested: setup memory,
disk and clock readings are not tenant-footprint or performance results. The
pre-existing swap occupancy differs from the expected "none" baseline, but no
run or paging series exists to attribute activity to this session. No capacity,
gate closure, Standard offer change or #566 closure follows from this result.

### 6.4 Teardown, generator handover and burn-in window

| Item | Evidence / final state |
|---|---|
| Tenant lifecycle | provision/start/stop/deprovision/purge NOT RUN: no tenant created; no purge is claimed |
| Tenant Docker objects | 0 containers, 0 volumes, 0 networks by project label and name prefix; all 6 list commands succeeded |
| Session tenant state | no local registry row or retired state; global live state remains unverified because the setup read failed |
| Server and generator files | both exact session directories removed, verified; no tenant env/secret or backup created |
| Temporary network rules | 3 SSH workstation /32 rules created across the probe and execution, 3 revoked by rule id, 0 remaining; 0 game UDP rules |
| Deploy hold | taken as `owner=cohost-load`, `task=q2-cohost-load`, 20-minute expiry and renewed during setup/teardown; both paths absent at `2026-12-21T03:37:19.835208Z` |
| Generator | **left running for lane E by task lead instruction** `msg_387cf35255c6`; state running verified `2026-12-21T03:37:27.063241Z`; lane E owns stopping it |
| Handover notification | hold-cleared status sent before this record; direct reply receipt `msg_c4ff6f16ba6c` |
| Meta / burn-in | 0 mutations issued; 17/17 snapshots unchanged; collector timer left active |

The generator handover explicitly overrides the original generator-stop step for
this execution. It is reported as a handover, not as a stopped generator. Cleanup
reported **0 errors**. See `resume/cleanup/`, `resume/server-setup/cleanup/`, and
`resume/session/hold-cleared.json`, plus the separate probe's rule-revocation file.

**Burn-in tenant interference window: NONE.** First provision, first tenant start
and last purge are all null because no tenant existed. The generator's start on
the separate instance is recorded above; it sent no game load. No meta-stack
container changed during the observed snapshots. These observations do not
establish the remainder of the seven-day burn-in or a full hour of Docker history.

### 6.5 Validation and limits

Only Python syntax compilation, JSON parsing, identifier/secret scans,
sections-1-5 preservation and diff checks are used. Exact counts and NOT_RUN
commands are in `2026-12-21-q2-cohost-load/worker-report-session2.md` and
`session/audit.json`. No test suite ran. All session-1 helpers/evidence remain
unchanged. Readiness/sizing/changelog/issue changes belong to the task lead; no
such change, stage, commit, merge or push was made by this worker.
"""
    record = s.REPO / s.p.RECORD
    if "## 6. Session 2 result:" in record.read_text(encoding="utf-8"):
        raise RuntimeError("session 2 result already appended")
    with record.open("ab") as output:
        output.write(report.encode("utf-8"))
    print(json.dumps({"status": summary["status"], "verdict": summary["verdict"],
        "condition": summary["condition"], "meta_changed": changed, "rules_revoked": len(revoked)}))


if __name__ == "__main__":
    if sys.argv[1:] == ["audit"]:
        audit()
    elif sys.argv[1:] == ["audit-write"]:
        data = audit()
        data["json_files_parsed"] += 1
        data["result_files_scanned"] += 1
        s.write("session/audit.json", data)
        audit()
    else:
        main()
