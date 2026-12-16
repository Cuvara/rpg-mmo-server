# alloc-g6-runs handoff

Completed the measurement and cleanup; the full G6 result is NOT DECIDED because allocation rejects 50/100 players.
Issue: https://github.com/Cuvara/rpg-mmo-server/issues/612.

## Changed paths

- backend/docs/measurements/2026-12-16-alloc-g6.md
- backend/loadtest/results/2026-12-16-alloc-g6-69675c0/ (new evidence only; PR #606 directory unchanged)

Only commit made by this worker: 2d03b9f2a333d7966ce000c9d0ddaa5f8a199737, pre-run plan record only. Results and final record body remain uncommitted; nothing staged, pushed, merged or stashed afterwards.
Deployed/source commit 69675c0059f1311ae04e50f285fca6ae68be643a. No deployment needed: live revision labels already matched.
Gateway image sha256:d0e704f43086c2b2175641cf75213ee53a05a223b8155166edf1e6318389c15f.
Both map images sha256:5b6c594e6f1c51de6603a56c3d3aa70bd7c012c12bc8ee73481454e33cd22b1b.
Generator sha256 b48abfeb2a89fecf6ade146e0370afcc799d19a2d0da6fc4661bc8067bb264b7; source unchanged from PR #606.

## Run readings

| Run id | Auth p50/p95/p99 ms | Setup p99 ms | PR606 auth p99 max ms | Result |
|---|---|---:|---:|---|
| `ag6-2gw-ramp-p100-r1-20261216T083713Z` | 0.60/3.75/4.75 | 9.50 | 4.56 | INVALID |
| `ag6-churn-p100-r1-20261216T074712Z` | 0.67/4.26/4.89 | 8.64 | 4.91 | INVALID |
| `ag6-churn-p100-r2-20261216T081532Z` | 0.69/4.32/4.90 | 8.88 | 4.91 | INVALID |
| `ag6-churn-p100-r3-20261216T083135Z` | 0.89/4.57/4.94 | 10.50 | 4.91 | INVALID |
| `ag6-churn-p25-r1-20261216T072819Z` | 0.97/4.59/4.92 | 8.94 | 4.90 | PASS |
| `ag6-churn-p25-r2-20261216T075638Z` | 0.89/4.54/4.91 | 7.88 | 4.90 | PASS |
| `ag6-churn-p50-r1-20261216T073746Z` | 0.76/4.41/4.88 | 7.17 | 4.82 | PASS |
| `ag6-churn-p50-r2-20261216T080603Z` | 0.78/4.44/4.89 | 9.50 | 4.82 | PASS |
| `ag6-ctl-p5-r1-20261216T072007Z` | 0.62/4.00/4.80 | 9.75 | - | control |
| `ag6-ctl-p5-r2-20261216T082051Z` | 0.50/0.95/0.99 | 4.96 | - | control |
| `ag6-ramp-p100-r1-20261216T074300Z` | 0.56/3.40/5.00 | 7.50 | 4.56 | INVALID |
| `ag6-ramp-p100-r2-20261216T081119Z` | 0.60/3.75/4.75 | 9.17 | 4.56 | INVALID |
| `ag6-ramp-p100-r3-20261216T082719Z` | 0.91/4.56/4.91 | 21.25 | 4.56 | INVALID |
| `ag6-ramp-p25-r1-20261216T072411Z` | 0.50/0.95/0.99 | 4.96 | 4.50 | PASS |
| `ag6-ramp-p25-r2-20261216T075232Z` | 0.60/3.75/4.75 | 4.96 | 4.50 | PASS |
| `ag6-ramp-p50-r1-20261216T073337Z` | 0.51/0.97/3.00 | 7.50 | 4.50 | PASS |
| `ag6-ramp-p50-r2-20261216T080152Z` | 0.52/0.99/4.00 | 7.50 | 4.50 | PASS |

12 primary cells: 8 valid 25/50-player cells, 4 invalid 100-player cells. 660 auth samples in valid cells, all <=5ms, zero non-ok. All primary cells total 1540 auth ok, zero non-ok, with 3 samples >10ms in invalid levels only.
Every 100-player attempt: 50/100 initial joins, 50 setup no_assignment, slot-full +50. Original r2 trace directly shows 50 registered players + 50 unexpired reservations at capacity 100.
Allocation requests / lock contention / lease lost / retries / duplicate evictions / kick publishes: all delta 0 in every cell; every required series exists and CI recorder tests prove each can move.
Two replicas: exact 50/50 TLS sockets, each auth n=50 and p99=4.75ms, each setup ok n=25; aggregate setup p99=9.50ms. INVALID from 50/100 joins and real CI work. Gateway-2 Prometheus NOT_AVAILABLE; raw metrics retained. Replica and added ingress removed.

## Docker stats

Every container on the host is retained and tabulated, 451 per-run container rows. Co-tenants are listed, not judged.
Valid primary cells: gateway peak CPU 3.63% of one core, peak memory 16.8MiB; Redis peak CPU 5.77%, peak memory 13.7MiB.
Across the primary matrix including admission-invalid cells: gateway peak memory 18.4MiB; Redis peak CPU 9.17%, memory 14.0MiB. Later Redis CPU includes the 1Hz in-container diagnostic and is not attributed solely to E4.

## Validation and limitations

See validation.json for exact syntax/JSON/Prometheus/state counts. No unit/integration suites ran locally: NOT_RUN, command go test ./... -tags integration -v -race -timeout 300s, reason dispatch delegates suites to verify.
Existing CI verified: E4 10/10 PASS and 0 job skips, run 49719594940 / job 153160875782; metric recorder positive cases in gateway job 153160142603.
The sibling TestAllocScopeConcurrentCrossGateway is in 1737a780 but its PR CI run id is still the task lead's responsibility.
The first four cells sampled ghrunner only; later cells include gha-runner too. Early API/process/host evidence is retained; no full gha-runner trace is claimed.
R3 reruns and the supplementary cell overlap real runner work started in the gap between holds: exclude their latency figures. Original 100-player r1/r2 failures are already sufficient evidence of #612.
No cold allocation/Agones, tenant-scope-under-load, Unity, Nakama login or capacity claim. Manual stack uses legacy scope; E4 tenant-scope CI is separate.
Out-of-scope finding #612 requires server-services/shared-storage work; no gateway code changed. READINESS files are outside this worker's subtask_paths and must be updated by the task lead using the qualified measurements only.

## Cleanup

Final default limiter 10/min, burst 10, compose hash a857285d174748010d560e53a9f281a82b65a4c97df993932215422ed393b3f8 equals plan. Images unchanged, all stack health checks OK, final players/connections 0, no OOM/restarts.
Extra container absent; temporary TCP rule sgr-0e48cb880b772ddd1 revoked and read back absent; existing SSH rule unchanged.
Both hold files absent at 08:42:02Z. Secrets shredded; apt timers enabled/active; generator stopped, never terminated. Both task-started tunnels exited and all 3 local ports closed. Workstation scratch removed.
First-session cleanup retained separately under single-gateway-cleanup/. Unrelated CI job was left running.
