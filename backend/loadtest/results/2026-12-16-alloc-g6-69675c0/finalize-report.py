"""Prepare the task-lead handoff and refresh the already-filed issue evidence."""
import json
from pathlib import Path
import subprocess
import sys

OUT=Path(__file__).resolve().parent
rows=json.loads((OUT/"summary.json").read_text())
primary=[r for r in rows if r["shape"] in ["ramp","churn"] and r["repeat"]<=2]
valid=[r for r in primary if r["valid"]]
b=chr(96)
code=lambda value:b+str(value)+b
f=lambda value:"-" if value is None else f"{value:.2f}"
diagnostic=[]
for path in sorted(OUT.glob("ag6-*-p100-r*/allocation-state-1hz.ndjson")):
    for line in path.read_text().splitlines():
        try:
            stamp,raw=line.split(" ",1)
            value=json.loads(raw)
        except (ValueError,json.JSONDecodeError):
            continue
        if value.get("registry_players")==50 and value.get("active_reservations")==50 and value.get("capacity")==100:
            diagnostic.append({"run_id":path.parent.name,"timestamp":stamp,**value})
            break
(OUT/"allocation-diagnostic.json").write_text(json.dumps(diagnostic,indent=2)+"\n")
issue=[
"# Observed allocation/admission regression", "",
"Develop 69675c0059f1311ae04e50f285fca6ae68be643a (PRs #608, #609, #611) admits only 50 of 100 initial gateway players, despite clean zero-player starting state and map capacity 100. The other 50 authenticate successfully but receive no_assignment / no server available for map.",
"PR #606's same-method baseline admitted 100/100. The loadtest source is unchanged between its generator commit 4b90335a and 69675c00.",
"This is an allocation admission defect. The affected 100-player levels are INVALID; their low auth p99 is not a 100-player G6 pass.", "",
"## Object and method", "",
"Manual rpg-mmo-meta stack; TLS, sealed protobuf, Redis backend, ALLOCATOR=none, registered map_01, default game cuvara, tenant scope unset. Gateway limiter disabled by process-environment override; capacity/TTLs/code unchanged.",
"Gateway image sha256:d0e704f43086c2b2175641cf75213ee53a05a223b8155166edf1e6318389c15f; both maps sha256:5b6c594e6f1c51de6603a56c3d3aa70bd7c012c12bc8ee73481454e33cd22b1b, revision 69675c00.",
"Separate generator; pre-signed JWT; ramp 10/s, warmup 30s, tick 15, movement cluster, 300 baseline entities. Ramp 120s; churn 180s, graceful interval 750ms, offline 5s, hold 30s. Plan committed before timing as 2d03b9f2a333d7966ce000c9d0ddaa5f8a199737.", "",
"## Raw evidence", "",
"| Run | Joined | Auth n/non-ok | Auth p50/p95/p99 ms | Setup ok/no_assignment | Slot ok/full | Auth <=5/<=10/<=100 ms | Validity |",
"|---|---|---|---|---|---|---|---|"]
for r in rows:
    if r["players"]!=100:
        continue
    a,s,c=r["auth"],r["session_setup"],r["counters"]
    slot=lambda label:sum(v for k,v in c.items() if k.startswith("gateway_slot_reservations_total{") and f'result="{label}"' in k)
    noassignment=sum(v for k,v in s["non_ok"].items() if 'result="no_assignment"' in k)
    reason="50/100 admission"
    if any("CI runner" in reason for reason in r["invalid_reasons"]):
        reason+="; also real CI work, exclude latency"
    issue.append(f"| {r['run_id']} | {r['client']['players_joined']}/100 | {a['count']:g}/{sum(a['non_ok'].values()):g} | "+
                 "/".join(f(a[k]) for k in ["p50_ms","p95_ms","p99_ms"])+
                 f" | {s['count']:g}/{noassignment:g} | {slot('ok'):g}/{slot('full'):g} | {a['buckets']['0.005']:g}/{a['buckets']['0.01']:g}/{a['buckets']['0.1']:g} | {reason} |")
issue += ["", "The first four primary cells have no runner/deploy/network/config confound. Both r3 reruns and the two-gateway cell overlap a real CI job started between holds and are excluded from latency comparisons.",
"Both one-time reruns reproduce 50/100 joins after a fresh gateway. The two-gateway cell has exactly 50 TLS connections per replica, 25 successful joins per replica, no relay errors, and the same admission failure.",
"Allocation requests, lock contention, retries, lease loss and all kick counters are delta 0. Slot-full is +50 in every affected cell. Every non-ok setup observation is no_assignment; all auth observations are ok.", "",
"## Direct read-only diagnostic", "",
"| Run | UTC | Registry players | Active reservations | Capacity | Reservation TTL ms |",
"|---|---|---:|---:|---:|---:|"]
for d in diagnostic:
    issue.append(f"| {d['run_id']} | {d['timestamp']} | {d['registry_players']} | {d['active_reservations']} | {d['capacity']} | {d['slots_ttl_ms']} |")
issue += ["", "The first r2 diagnostic starts from zero registry players and zero reservations. Later it observes 50 committed players and 50 unexpired reservations against capacity 100.",
"reserveAllocationSlotScript in backend/shared/storage/redisstore/allocation.go rejects when req.PlayerCount + ZCARD(active reservations) >= req.Capacity. The game server publishes player count after each join, while its successful gateway reservation remains live for the 30s join-token TTL. The same user is counted twice.",
"No reservation key was cleared, pruned or otherwise changed by the diagnostic; EVAL is read-only.", "",
"## Follow-up", "",
"Reconcile pending reservations with committed game-server admissions so each user consumes exactly one slot, preserving cross-gateway atomicity and near-full safety. Add an end-to-end test where the real game server updates player_count during the ramp.",
"Existing E4 integration CI run 49719594940 / job 153160875782 passed all 10 named tests with 0 skips; it did not expose the real player-count/reservation overlap.",
"Then rerun the unchanged 100-player ramp/churn and two-gateway measurement. Do not raise capacity to make this measurement green. No gateway code was changed by the measurement task.",
"Record: backend/docs/measurements/2026-12-16-alloc-g6.md. Evidence: backend/loadtest/results/2026-12-16-alloc-g6-69675c0/.",
"VM cleanup is complete: defaults/hash restored, stack healthy, extra gateway/temporary ingress removed, secrets shredded, holds cleared, tunnels closed and generator stopped.", ""]
(OUT/"admission-issue.md").write_text("\n".join(issue),encoding="utf-8",newline="\n")
if "--update-issue" in sys.argv:
    subprocess.run(["gh","issue","edit","612","--repo","Cuvara/rpg-mmo-server","--body-file",str(OUT/"admission-issue.md")],check=True)

report=[
"# alloc-g6-runs handoff", "",
"Completed the measurement and cleanup; the full G6 result is NOT DECIDED because allocation rejects 50/100 players.",
"Issue: https://github.com/Cuvara/rpg-mmo-server/issues/612.", "",
"## Changed paths", "",
"- backend/docs/measurements/2026-12-16-alloc-g6.md",
"- backend/loadtest/results/2026-12-16-alloc-g6-69675c0/ (new evidence only; PR #606 directory unchanged)", "",
"Only commit made by this worker: 2d03b9f2a333d7966ce000c9d0ddaa5f8a199737, pre-run plan record only. Results and final record body remain uncommitted; nothing staged, pushed, merged or stashed afterwards.",
"Deployed/source commit 69675c0059f1311ae04e50f285fca6ae68be643a. No deployment needed: live revision labels already matched.",
"Gateway image sha256:d0e704f43086c2b2175641cf75213ee53a05a223b8155166edf1e6318389c15f.",
"Both map images sha256:5b6c594e6f1c51de6603a56c3d3aa70bd7c012c12bc8ee73481454e33cd22b1b.",
"Generator sha256 b48abfeb2a89fecf6ade146e0370afcc799d19a2d0da6fc4661bc8067bb264b7; source unchanged from PR #606.", "",
"## Run readings", "",
"| Run id | Auth p50/p95/p99 ms | Setup p99 ms | PR606 auth p99 max ms | Result |",
"|---|---|---:|---:|---|"]
for r in rows:
    if r["shape"]=="idle":
        continue
    result="INVALID" if not r["valid"] else ("PASS" if r["baseline_p99_ms"] else "control")
    report.append(f"| {code(r['run_id'])} | "+"/".join(f(r["auth"][k]) for k in ["p50_ms","p95_ms","p99_ms"])+
                  f" | {f(r['session_setup']['p99_ms'])} | {f(r['baseline_p99_ms'])} | {result} |")
report += ["", "12 primary cells: 8 valid 25/50-player cells, 4 invalid 100-player cells. 660 auth samples in valid cells, all <=5ms, zero non-ok. All primary cells total 1540 auth ok, zero non-ok, with 3 samples >10ms in invalid levels only.",
"Every 100-player attempt: 50/100 initial joins, 50 setup no_assignment, slot-full +50. Original r2 trace directly shows 50 registered players + 50 unexpired reservations at capacity 100.",
"Allocation requests / lock contention / lease lost / retries / duplicate evictions / kick publishes: all delta 0 in every cell; every required series exists and CI recorder tests prove each can move.",
"Two replicas: exact 50/50 TLS sockets, each auth n=50 and p99=4.75ms, each setup ok n=25; aggregate setup p99=9.50ms. INVALID from 50/100 joins and real CI work. Gateway-2 Prometheus NOT_AVAILABLE; raw metrics retained. Replica and added ingress removed.", "",
"## Docker stats", "",
"Every container on the host is retained and tabulated, 451 per-run container rows. Co-tenants are listed, not judged.",
"Valid primary cells: gateway peak CPU 3.63% of one core, peak memory 16.8MiB; Redis peak CPU 5.77%, peak memory 13.7MiB.",
"Across the primary matrix including admission-invalid cells: gateway peak memory 18.4MiB; Redis peak CPU 9.17%, memory 14.0MiB. Later Redis CPU includes the 1Hz in-container diagnostic and is not attributed solely to E4.", "",
"## Validation and limitations", "",
"See validation.json for exact syntax/JSON/Prometheus/state counts. No unit/integration suites ran locally: NOT_RUN, command go test ./... -tags integration -v -race -timeout 300s, reason dispatch delegates suites to verify.",
"Existing CI verified: E4 10/10 PASS and 0 job skips, run 49719594940 / job 153160875782; metric recorder positive cases in gateway job 153160142603.",
"The sibling TestAllocScopeConcurrentCrossGateway is in 1737a780 but its PR CI run id is still the task lead's responsibility.",
"The first four cells sampled ghrunner only; later cells include gha-runner too. Early API/process/host evidence is retained; no full gha-runner trace is claimed.",
"R3 reruns and the supplementary cell overlap real runner work started in the gap between holds: exclude their latency figures. Original 100-player r1/r2 failures are already sufficient evidence of #612.",
"No cold allocation/Agones, tenant-scope-under-load, Unity, Nakama login or capacity claim. Manual stack uses legacy scope; E4 tenant-scope CI is separate.",
"Out-of-scope finding #612 requires server-services/shared-storage work; no gateway code changed. READINESS files are outside this worker's subtask_paths and must be updated by the task lead using the qualified measurements only.", "",
"## Cleanup", "",
"Final default limiter 10/min, burst 10, compose hash a857285d174748010d560e53a9f281a82b65a4c97df993932215422ed393b3f8 equals plan. Images unchanged, all stack health checks OK, final players/connections 0, no OOM/restarts.",
"Extra container absent; temporary TCP rule sgr-0e48cb880b772ddd1 revoked and read back absent; existing SSH rule unchanged.",
"Both hold files absent at 08:42:02Z. Secrets shredded; apt timers enabled/active; generator stopped, never terminated. Both task-started tunnels exited and all 3 local ports closed. Workstation scratch removed.",
"First-session cleanup retained separately under single-gateway-cleanup/. Unrelated CI job was left running.", ""]
(OUT/"report-to-lead.md").write_text("\n".join(report),encoding="utf-8",newline="\n")
print(f"report_runs={len(rows)} primary_valid={len(valid)} issue_diagnostic_runs={len(diagnostic)}")

