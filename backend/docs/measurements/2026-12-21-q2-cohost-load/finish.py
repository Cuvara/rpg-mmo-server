#!/usr/bin/env python3
"""Write the blocked-session result from captured preflight/cleanup evidence."""
import json
import re
import subprocess as sp
import sys

import preflight as p


def read(rel):
    return json.loads((p.RESULTS / rel).read_text(encoding="utf-8"))


def main():
    before = read("session/attempt2/preflight-vm.json")
    final = read("session/final/preflight-vm.json")
    assessment = read("session/final/preflight-assessment.json")
    instances = read("session/final/preflight-instances.json")
    cleanups = [read("cleanup/ssh-access.json"), read("cleanup/ssh-access-final.json")]
    meta_before = {c["name"]: c for c in before["containers"] if c["project"] == "rpg-mmo-meta"}
    meta_final = {c["name"]: c for c in final["containers"] if c["project"] == "rpg-mmo-meta"}
    identity = ("id", "image_id", "status", "started_at", "restart_count", "oom_killed")
    changed = [name for name in sorted(meta_before.keys() | meta_final.keys())
               if name not in meta_before or name not in meta_final
               or any(meta_before[name][k] != meta_final[name][k] for k in identity)]
    initializer = next(c for c in meta_final.values() if c["service"] == "postgres-game-roles")
    rules_created = [rule for item in cleanups for rule in item["rules_created"]]
    rules_revoked = [rule for item in cleanups for rule in item["rules_revoked"]]
    rules_remaining = [rule for item in cleanups for rule in item["remaining"]]
    runs = [("c0", 1), ("A", 1), ("B", 1), ("A", 2), ("B", 2), ("A", 3),
            ("B", 3), ("Ap", 1), ("c0", 2)]
    rows = [{"run_id": f"q2co-20261221-{arm}-r{repeat}", "arm": arm, "status": "NOT_RUN",
             "reason": "F4 meta-unhealthy (registered all-containers-running condition)",
             "validity": "NOT_APPLICABLE", "per_container": None,
             "host_busy_pct": None, "minimum_mem_available_mib": None} for arm, repeat in runs]
    cd_rows = read("session/final/preflight-cd.json")["runs"]
    summary = {
        "schema_version": 1, "record": p.RECORD,
        "pre_registration_commit": read("session/preflight-git.json")["record_commit"],
        "session_status": "BLOCKED", "stop_reason": "meta-unhealthy", "stop_condition": "F4",
        "verdict": "INCONCLUSIVE", "verdict_rule": "3.9.2 (F-conditions not met)",
        "preflight_first_at": read("session/preflight-git.json")["at"],
        "preflight_last_at": final["at"], "cleanup_verified_at": cleanups[-1]["finished_at"],
        "environment": {"server": instances["server"], "generator": instances["generator"],
            "same_vpc": instances["same_vpc"], "same_az": instances["same_az"],
            "memory_kib": final["memory_kib"], "disk": final["disk"],
            "game_image": final["images"]["rpg-mmo/gameserver-dotnet:dev"],
            "gateway_image": final["images"]["rpg-mmo/gateway:dev"],
            "burn_in_timer": final["burn_in_timer"], "chrony": final["chrony"]},
        "blocker": {"registered_requirement": "every rpg-mmo-meta container running",
                    "container": initializer, "interpretation": "The one-shot initializer exited successfully; this is not evidence of a failed live service."},
        "cd_runs_checked": len(cd_rows), "cd_active": assessment["cd_active"],
        "runs": rows, "runs_executed": 0, "valid_A_runs": 0, "valid_B_runs": 0,
        "control_comparison": {"status": "NOT_RUN", "cohosting_effect": None},
        "absolute_rules_P1_P10": "NOT_EVALUATED", "stop_rules_S1_S4": "NOT_EVALUATED (no run)",
        "cleanup": {"tenant_provisioned": False, "tenant_started": False,
            "purge": "NOT_RUN (no tenant created)", "tenant_label_objects": final["tenant_objects"],
            "tenant_prefix_objects": final["tenant_prefix_objects"],
            "registry_and_retired_state": "NOT_CHECKED (tenant setup never reached)",
            "hold_taken": False, "holds": final["holds"], "generator_started": False,
            "generator_final_state": instances["generator"]["state"],
            "temporary_rules_created": rules_created, "temporary_rules_revoked": rules_revoked,
            "temporary_rules_remaining": rules_remaining, "server_files_created": 0,
            "secrets_read": 0, "burn_in_timer_changed": False, "meta_snapshot_changes": changed},
        "burn_in_addendum": {"first_provision_at": None, "first_tenant_start_at": None,
            "last_purge_at": None, "window": "NONE (no tenant created)",
            "meta_events_attributable_to_session": "none; no meta mutations issued",
            "observation_limit": "Two preflight snapshots, not a timed run or a complete hour of event history."},
        "limitations": ["No performance measurement or co-hosting attribution is available.",
            "F2 and later setup-dependent conditions were not exercised.",
            "The earlier attempt2 assessment checked images, memory and disk only; final assessment includes F4.",
            "Live services were healthy; the blocker is the literal pre-registered treatment of an exited one-shot initializer."],
    }
    if changed or rules_remaining or set(rules_created) != set(rules_revoked):
        raise RuntimeError("cleanup or meta snapshot discrepancy requires investigation")
    p.write("summary.json", summary)
    record = p.REPO / p.RECORD
    original = sp.run(["git", "show", summary["pre_registration_commit"] + ":" + p.RECORD],
                      cwd=p.REPO, capture_output=True, check=True).stdout
    current = record.read_bytes()
    if current.replace(b"\r\n", b"\n") != original.replace(b"\r\n", b"\n"):
        raise RuntimeError("record differs from committed pre-registration; refusing to rewrite it")
    total_mib = final["memory_kib"]["MemTotal"] / 1024
    mem_mib = final["memory_kib"]["MemAvailable"] / 1024
    disk_mib = final["disk"]["available_bytes"] / 1024**2
    run_table = "\n".join(f"| `{r['run_id']}` | {r['arm']} | NOT RUN | F4 `meta-unhealthy` |" for r in rows)
    result = f"""

## 4. Session result: BLOCKED at F4 (2026-12-21 UTC)

**Session status: BLOCKED (`meta-unhealthy`, F4). Co-hosted verdict: INCONCLUSIVE under
3.9 item 2. No tenant was provisioned and no load run occurred.** Sections 1-3, including the
historical status paragraph at the top, are preserved from pre-registration commit `8ead4b86`.
Evidence: `../../loadtest/results/2026-12-21-q2co-8ead4b8/summary.json` and that directory's
`session/`, `cleanup/` files. Helpers are in `2026-12-21-q2-cohost-load/`.

### 4.1 Why the session stopped

F4 says **"every container running"** for the `rpg-mmo-meta` project. Both read-only VM snapshots
contained 17 containers in that project: 16 running and the retained one-shot
`rpg-mmo-meta-postgres-game-roles-1` (`postgres-game-roles`) exited. The final snapshot confirms
exit code **0**, restart count **0**, OOMKilled **false**, with its last finish at
`{initializer['finished_at']}`. The running containers had restart count 0 and OOMKilled false;
all defined healthchecks were healthy. Their identities, images, StartedAt, restart counters
and states were unchanged between the two snapshots.

This is a successful one-shot initializer, **not evidence of an unhealthy running service**.
The pre-registration does not exempt it from F4. Section 2.6 requires a stop with the named
reason rather than a workaround, so this session did not reinterpret the rule, start/recreate
the initializer or touch any meta-stack container. The task lead must resolve the condition
in a new pre-registration before a later execution; this record supplies no passing cell.

### 4.2 Environment and preflight evidence

The first SSH attempt timed out. The optional workstation-only SSH rule authorised in 2.5
item 5 made read-only access possible. It was revoked and verified absent after that attempt;
a second such rule for final verification was also revoked and verified absent. Addresses and
cloud host identifiers were masked before writing evidence. No secret or tenant env was read.

| Observation | Result | Evidence |
|---|---|---|
| Pre-registration / source | `8ead4b86`; assigned branch unchanged | `session/preflight-git.json` |
| Server / generator | `m7i-flex.large` / `c7i-flex.large`, same VPC and AZ; generator stopped at both checks | `session/final/preflight-instances.json` |
| UTC observation | first preflight `{summary['preflight_first_at']}`; last VM facts `{final['at']}`; access cleanup `{summary['cleanup_verified_at']}` | session and cleanup timestamps |
| Nightly exclusion | checks around 03:12-03:15Z, outside 09:41-16:02Z; no tenant started | timestamps |
| F3 deploy holds | both current and legacy paths absent at both VM checks; no hold taken | `session/final/preflight-vm.json` |
| CD | {len(cd_rows)} latest `cd.yml` runs checked in final snapshot, {assessment['cd_active']} active | `session/final/preflight-cd.json` |
| F4 | **BLOCKED**, exited successful one-shot among 17 meta-project containers | `session/final/preflight-assessment.json` |
| F5 images | all five required tags present; game server and gateway `:dev` IDs match running dev containers; revision `{final['images']['rpg-mmo/gameserver-dotnet:dev']['revision']}` | final VM image/container facts |
| F7 memory | MemTotal {total_mib:.2f} MiB, MemAvailable **{mem_mib:.2f} MiB**, above 1,500 MiB | final VM memory facts |
| F8 root disk | available **{disk_mib:.2f} MiB**, above 1,536 MiB; no cleanup or resize performed | final VM disk facts |
| Server clock | chrony normal, offset below 0.2 s | final VM chrony facts |
| Burn-in collector | timer active/waiting at both checks, left running | final VM timer facts |
| Remaining setup | F2 provision plan/id, F6 plugin copy, F9 ports, complete F10 tooling, generator clock/build and start/stop permission checks, F13 purge plan and F14 smoke **NOT RUN** | stop before setup |

The `attempt2` assessment reports no blocker among its limited image/memory/disk checks. It was
an incomplete automated assessment, not a clearance to run: inspection found F4, and the final
assessment records that blocker. Docker's returned event buffer is supplementary evidence and
is not claimed to establish a full hour of event coverage.

### 4.3 Registered run table and analysis

| Registered run id | Arm | Execution | Reason |
|---|---|---|---|
{run_table}

`Ap-r1` is supplementary; it and all eight mandatory runs were not reached. Both five-player
smokes are also NOT RUN. Valid A runs: **0/3**. Valid B runs: **0/3**. Invalid runs: **0**.
There are no docker-stats samples, process windows or per-container performance results.

| Required measurement (both containers) | Result |
|---|---|
| Tick p99, overruns and histogram liveness | NOT MEASURED |
| CPU median/max, memory max and CFS throttling | NOT MEASURED |
| KiB/s per client, snapshot interval p99 and max gap, received ratio | NOT MEASURED |
| Players, sealed binding and database connection peak | NOT MEASURED |
| Run-window host busy and minimum MemAvailable | NOT MEASURED |

The control rule of 3.4 and absolute rules P1-P10 cannot be evaluated. S1-S4 did not have a run
in which to be evaluated. Expected values in 3.2 remain untested; the setup memory and disk
readings above are feasibility readings, not a tenant footprint. No co-hosting effect, capacity
claim, gate closure or change to the Standard offer follows from this session.

### 4.4 Teardown and burn-in addendum

| Item | Evidence / final state |
|---|---|
| Tenant | never provisioned or started; stop/deprovision/purge NOT RUN because no tenant was created |
| Containers, volumes, networks | final project-label checks and `rpgt-q2co` / `rpg-t-q2co` prefix checks each found **0**; command exits 0 |
| Registry / retired state | NOT CHECKED: no tenant setup/archive was created, no tenant command ran |
| VM files / backup root / env | **0** created; remote Python ran from stdin; no env read or copied |
| SSH rules | **2** temporary TCP/22 workstation `/32` rules added in separate attempts, **2** revoked by rule id, **0** remaining in their post-revoke describe results; see both `cleanup/ssh-access*.json` |
| Game UDP rules | **0** created |
| Generator | never started; final describe reads **stopped** |
| Hold | never taken; both files absent in final VM facts; nothing cleared or removed |
| Meta stack / burn-in | **0** mutations issued; 17 container snapshots unchanged; collector timer left active |

**Burn-in interference window: NONE.** First provision, first tenant start and last purge are
all not applicable: no tenant existed in this session. The exact read-only observation window
is in 4.2 and `summary.json`; it is not a tenant load window or a planned meta-stack event.
No meta-stack event is attributable to a session mutation. The short snapshots do not make a
claim about the remaining seven-day burn-in.

### 4.5 Checks and limitations

Only Python syntax compilation, JSON parsing, evidence identifier scans, pre-registration
preservation and diff checks are used for this subtask; no test suite runs. Exact check counts
and commands are in `2026-12-21-q2-cohost-load/worker-report.md` and the results audit file.
No generator binary, server-arm or gen-arm execution harness was needed after the feasibility
stop. Existing density helpers supplied the AWS/SSH approach; their host roles were reversed
as specified for this run. No changelog, readiness document, sizing document or issue was edited
by this worker, and nothing was staged or committed.
"""
    with record.open("ab") as target:
        target.write(result.encode("utf-8"))
    print(json.dumps({"status": "BLOCKED", "reason": "F4 meta-unhealthy", "verdict": "INCONCLUSIVE",
                      "runs": len(rows), "runs_executed": 0, "rules_revoked": len(rules_revoked)}))


def audit():
    results_files = sorted(path for path in p.RESULTS.rglob("*") if path.is_file())
    json_files = [path for path in results_files if path.suffix == ".json"]
    for path in json_files:
        json.loads(path.read_text(encoding="utf-8"))
    original = sp.run(["git", "show", "8ead4b86:" + p.RECORD], cwd=p.REPO,
                      capture_output=True, check=True).stdout.replace(b"\r\n", b"\n")
    record = (p.REPO / p.RECORD).read_bytes().replace(b"\r\n", b"\n")
    if not record.startswith(original):
        raise RuntimeError("pre-registration changed")
    diff = sp.run(["git", "diff", "--check"], cwd=p.REPO, capture_output=True, text=True)
    if diff.returncode:
        raise RuntimeError(diff.stdout + diff.stderr)
    patterns = {
        "IPv4": r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])",
        "account_id": r"\b\d{12}\b",
        "cloud_resource_id": r"\b(?:i|eni|vpc|subnet|vol)-[0-9a-f]{8,}\b",
        "cloud_hostname": r"\bip-(?:\d+-){3}\d+(?:\.[\w.-]+)?\b",
        "cloud_DNS": r"\b[\w.-]+\.(?:compute\.internal|amazonaws\.com)\b",
        "private_key": r"-----BEGIN (?:RSA |OPENSSH |EC )?PRIVATE KEY-----",
        "secret_assignment": r"(?:JOIN_TOKEN_SECRET|TRANSPORT_KEY|JWT_SECRET|REDIS_PASSWORD|POSTGRES_PASSWORD)=[A-Za-z0-9+/=_-]{16,}",
    }
    helper_files = sorted(p.HERE.glob("*.py"))
    scans = [(str(path.relative_to(p.REPO)), path.read_text(encoding="utf-8"))
             for path in results_files + helper_files]
    scans.append((p.RECORD + " (appended results only)", record[len(original):].decode("utf-8")))
    findings = [{"path": name, "kind": kind}
                for name, text in scans for kind, pattern in patterns.items() if re.search(pattern, text)]
    if findings:
        raise RuntimeError(json.dumps(findings))
    data = {"json_files_parsed_including_audit": len(json_files) + 1, "json_errors": 0,
            "result_files_scanned_before_audit": len(results_files), "helper_files_scanned": len(helper_files),
            "appended_record_sections_scanned": 1, "scan_patterns": list(patterns), "findings": findings,
            "pre_registration_prefix_preserved": True, "git_diff_check_exit": diff.returncode,
            "suites_run": 0, "note": "The immutable pre-registration contains published loopback examples; it is checked byte-for-byte after newline normalisation, not rewritten."}
    p.write("session/audit.json", data)
    audit_path = p.RESULTS / "session/audit.json"
    audit_text = audit_path.read_text(encoding="utf-8")
    json.loads(audit_text)
    if any(re.search(pattern, audit_text) for pattern in patterns.values()):
        raise RuntimeError("audit file failed identifier scan")
    report = f"""# cohost-load run worker report

Status **BLOCKED**, condition **F4 `meta-unhealthy`**; verdict **INCONCLUSIVE** (3.9.2).
The literal F4 requires every meta-project container running. There are 16 healthy running
containers and one retained `postgres-game-roles` one-shot exited **0**, restart count 0,
OOMKilled false. This is a pre-registration condition problem, not a live-service failure.
No tenant was created, no hold taken, no generator started, no load run executed.

Changed paths (all within this worker's subtask_paths):

- `backend/docs/measurements/2026-12-21-q2-cohost-load.md`: appended sections 4.1-4.5; sections 1-3 preserved.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/`: four Python helpers and this report.
- `backend/loadtest/results/2026-12-21-q2co-8ead4b8/`: {len(results_files) + 1} evidence files, including summary and audit.

Exact checks (RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie):

| Check / command | Result |
|---|---|
| `python -m py_compile` on `preflight.py`, `preflight-vm.py`, `access-preflight.py`, `finish.py` (local Python 3.14 interpreter) | **4/4** syntax compilations PASS in final invocation |
| JSON parse via `python finish.py audit` | **{len(json_files) + 1}/{len(json_files) + 1}** JSON files parsed, **0** errors (includes audit itself) |
| Identifier/secret scan via `python finish.py audit` | **{len(results_files) + 1}** results files, **4** Python sources and **1** appended record region; **7** patterns, **0** findings |
| `rg -n` scan of results for IPv4/account/resource/host/DNS/private-key patterns | exit **1**, **0** matches (expected no-match exit) |
| Committed pre-registration prefix comparison (`git show 8ead4b86:<record>`) | **1/1** preserved after CRLF/LF normalisation |
| `git diff --check` | exit **0**, **0** findings |
| Meta-container comparison across VM snapshots | **17/17** identities/states/images/StartedAt/restart/OOM fields unchanged |
| CD preflight | **{read('session/final/preflight-cd.json')['runs'].__len__()}** latest runs checked, **0** active |
| Temporary SG ingress cleanup | **2** SSH /32 rules added, **2** revoked by ID, **0** remaining in post-revoke describe; **0** UDP rules created |
| Final tenant Docker objects by project label | **0** containers, **0** volumes, **0** networks, **3/3** commands exit 0 |
| Final tenant Docker objects by name prefix | **0** containers, **0** volumes, **0** networks, **3/3** commands exit 0 |
| Generator describe / deploy holds | **1** generator stopped; **2/2** hold paths absent |
| Registered measurement arms | **0/8** mandatory runs executed; **0/1** optional run; **0/2** smokes; **0** valid A, **0** valid B |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath` in archived loadtest | **NOT_RUN**, F4 stop before generator setup |
| `tenant/tenant.sh provision q2co --tier standard` (dry/apply), `start q2co` (dry/apply) | **NOT_RUN**, F4 stop before tenant setup |
| `tenant/tenant.sh stop q2co --apply`, `deprovision q2co --apply`, `purge q2co --waiver q2-cohost-load-test-tenant --apply` | **NOT_RUN**, no tenant created; no claimed purge |
| `server-arm.sh` / `gen-arm.sh` and loadtest commands | **NOT_RUN**, F4 precondition failed; no performance numbers |
| `bash -n` | **NOT_RUN**, no shell file edited |
| `go test`, `dotnet test`, deployment test suites | **NOT_RUN**, task explicitly reserves suites for verify session |

Limitations: no control comparison, co-hosting attribution, per-container CPU/memory, tick,
snapshot or P1-P10 result exists. The two short VM snapshots are not a complete hour of
history. Registry/retired tenant state, provision plan, ports, plugin copy, full tooling,
generator binary/clock, purge plan and smoke were not reached. Initial SSH timeout and the
incomplete attempt2 assessment are retained; the final assessment captures F4 correctly.

Teardown: both optional SSH rules revoked and verified; generator stayed stopped; both hold
paths absent; no session files or tenant env created on the VM; burn-in timer active and
untouched. Burn-in tenant window **NONE** (provision/start/purge timestamps null).

Out-of-scope finding: F4 includes a successful one-shot initializer, so it cannot hold on
the observed otherwise healthy retained compose project. The task lead must resolve that
wording in a new pre-registration before a subsequent run. TIER-SIZING, READINESS documents,
changelogs and issue #566 updates remain the lead's responsibility; no gate may close from
this result. No staged files, commits, merges or pushes were made by this worker.
"""
    (p.HERE / "worker-report.md").write_text(report, encoding="utf-8", newline="\n")
    print(json.dumps(data, indent=2))


if __name__ == "__main__":
    if sys.argv[1:] == ["audit"]:
        audit()
    else:
        main()
