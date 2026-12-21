# G5 DC1 HP-attribution rerun, 2026-12-21

**Original miss not reproduced in one run per cell; it remains unexplained.** Both new cells have
zero hold-start-to-first-observation HP differences, zero damage during hold and zero unevaluable
samples. This is neither proof of combat attribution nor proof that the historical restore finding
is absent. The original 2026-12-14 miss (1/199 in DC1) stays open; neither cell was repeated.

| Quantity | DC0 control | DC1, 5% generator ingress loss |
|---|---:|---:|
| Run | `g5-dc1-rerun-dc0-20261221T035158Z` | `g5-dc1-rerun-dc1-20261221T040552Z` |
| Joins / requested; clients failed | 25/25; 0 | 25/25; 0 |
| Judged / clean passed / damaged restored | 200 / 164/164 / 36/36 | 200 / 161/161 / 39/39 |
| HP differences / hold damage / unevaluable | 0 / 0 / 0 | 0 / 0 / 0 |
| Distinct DAMAGE / HEAL events | 11,543 / 0 | 11,845 / 0 |
| Observations before dedup | 93,501 | 102,568 |
| Delayed sealed handshakes >=100 ms | 0/200 | 9/200 (4.5%), 3 below full HP |
| Generator median busy, % of host | 4 | 5 |
| Snapshot gap p99 / max, ms | 70.65 / 96.00 | 104.44 / 232.49 |
| Harness / churnjudge exits | valid / 0 | valid / 0 |

Pre-registration and complete results: `backend/docs/measurements/2026-12-21-g5-dc1-rerun.md`.
Sections 1-3 were preserved; sections 4+ were rendered from these results by `report.py`.

Generator: clean HEAD `e3ce5aa9ad7e256b4620b7da52e0ed7d819ccfd5` (harness `68abba6e`), both
Linux binaries built before worker edits with `vcs.modified=false`; exact hashes and Go metadata
in `build-metadata.txt`. Server revision: `385edcf5c5ab4bbf5d7a9ccb8edef620399acb6d`, immutable image
and digest in `server/session-image.txt`. The same binaries, image, flags and procedure served both arms.

`driver.py`, `server-arm.sh`, `gen-arm.sh` and `analyze.py` adapt the preserved 2026-12-14 downlink
procedure. Run ids use generator-start UTC. Each run holds `result.json`, invocation, judge JSON/text,
exit codes, generator telemetry and netem lifecycle/counters; its `server/` holds the server log,
status/metrics/CPU samples, health, settle, container/cotenant and burn-in evidence. Large text files
are gzip-compressed after address redaction. `summary.json`, `tables.md` and per-run `hp-attribution.json`
are derived; raw results and judge verdicts are unchanged. Addresses are resolved only in memory;
secret values pass directly between SSH processes into a mode-0600 file that was shredded.

The blocked key attempt and its revoked rule remain under `attempt-1-preflight/`. The next attempt
waited for `q2-cohost-load` and CD `50722923218`; its backup and deployment jobs skipped under the hold.
The CD wait, refreshed runner/image/host checks, and cleanup-only veth verifier correction are recorded
as deviations. The shared server's median busy CPU was 73% in both cells, versus map_01 Docker medians
7.91% and 8.11% of one core; its unassigned background load was left alone. This establishes no capacity.

Cleanup: hold cleared **2026-12-21T04:20:44Z**; final AWS/rule checks at **04:21:38Z** confirmed the
server running, generator stopped, and both temporary SSH rules absent. Netem/ifb0 and the secret file
were absent; original image, cotenants, map02, burn-in timer and stack health were verified.
See `cleanup-state.json`, `cleanup-*.txt/json` and `server/session-*-after.txt`.

Limits: exact per-event observer multiplicity was not retained, so only aggregate duplicate observations
are available. DC1 teardown had 4 KCP ACK-wait timeouts, with no failed send, residual entity or failed
client. Monetary and assistant usage costs are NOT_AVAILABLE. Unity churn remains outside this run.

Only edited-file syntax and evidence JSON parsing were checked; no test suite ran in this worker.
Exact commands, counts and NOT_RUN reasons are in `verification.json`. No commit, stage, stash,
merge, push, image build, `.env` edit or Docker Desktop launch was performed by this worker.
