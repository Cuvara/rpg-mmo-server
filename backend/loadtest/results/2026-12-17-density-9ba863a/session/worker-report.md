# Density run worker report

Outcome: **BLOCKED before timed cells; cleanup complete.** Branch
`test/measure/tenant-density-density`; pre-registration and session HEAD
`9ba863a90909f0fe0b692f7b147db8de0c80d237`. No commit, staging, stash, branch switch, merge or push.

Changed paths:

- `backend/docs/measurements/2026-12-17-tenant-density.md`: appended sections 4-10 only.
- `backend/docs/measurements/2026-12-17-tenant-density/cleanup-recovery.py`: added cleanup-only helper,
  created 2026-12-16T20:32:20Z and amended 20:36:39Z; both recovery attempts disclosed in the record.
- `backend/loadtest/results/2026-12-17-density-9ba863a/`: masked raw session, failure, cleanup,
  recovery, empty analyzer output, interpretation and check evidence (49 files).

The registered `images-check` exited 4 because Postgres has no `Config.Labels`; it printed
`MISSING` despite the image being present. Cleanup inspection confirmed all 5 expected images
present and 2 without that metadata field (Postgres and Redis). The driver stopped as required
without changing or bypassing the gate. It executed **0 timed runs, 0 smoke runs, 0 measured cells
and 0 tenant provision steps**. Idle/loaded maxima, binding resource, footprint and latency are
NOT_MEASURED; the two-per-host assumption is UNTESTED and larger-host counts are NOT_ESTIMATED.
The unchanged analyzer's two zero maxima are explicitly identified as empty-data defaults.

| Check / command | Result and exact counts | Evidence |
|---|---|---|
| `python control.py preflight` | Exit 0; both instances in expected states; 0 holds and 0 active CD runs | `preflight-*` |
| `python run-session.py` | Exit 1; setup aborted before every timed run | `abort-traceback.txt`, `timed-driver-state.json`, `driver-stdout.txt` |
| `python -m py_compile backend/docs/measurements/2026-12-17-tenant-density/cleanup-recovery.py` (explicit Windows Python 3.14 interpreter) | 1 edited Python file, 0 syntax errors; run before each of the 2 helper versions executed | Successful compilation gated helper execution; recovery reports retain outcomes |
| JSON parse | 14 JSON files parsed, 0 parse errors, including `worker-checks.json` | `worker-checks.json` |
| NDJSON parse | 7 phase-log rows parsed, 0 parse errors; 0 run/tenant-up steps | `worker-checks.json`, `run-log.ndjson` |
| Pre-registration preservation | 1 entire original record prefix identical after newline normalization; all 9 pre-existing files in the driver directory unchanged | `worker-checks.json`; prefix SHA-256 `756194141b571b72114adb101ab61068b65b669f8c5473ee9700bed5c6d41c86` |
| Image inventory recovery | 11 tag/ID rows match baseline exactly; 2 original tags restored; 2 imported image IDs removed | `../cleanup/recovery-r2/` |
| Final read-only cleanup verification | 10 asserted cleanup/state conditions satisfied; 0 session SG rules, 0 holds, 0 session-paused runner units | `../cleanup/final-verify.json`, `../cleanup/final-shared-vm.txt` |
| `python control.py audit` | 0 findings across all 49 evidence files | `audit.txt` |
| `git diff --check` | Exit 0; 0 whitespace errors | Worker command output |
| `python analyze.py --self-test` | NOT_RUN: implementation spec forbids test suites; separate verify session owns tests | Dispatch specification |
| `go test ./...` (cwd `backend/loadtest`) / Factory `run-checks.py` | NOT_RUN: same dispatch restriction; no game-server, gateway or generator source changed | Dispatch specification |
| `bash -n` | NOT_RUN: no Bash file edited | Registered scripts unchanged |

Cleanup evidence: zero tenant containers/volumes/networks/registry rows in `../teardown/verify.txt`;
no tenant existed to purge. The automatic host cleanup returned 1 on its empty added-tag pipeline,
so both cleanup attempts and that failure are retained. Recovery r1 preserved the changed-tag
inventory and stopped; r2 restored the two baseline `:dev` tags, removed only the imported IDs,
verified the complete inventory, resumed all 3 apt services and removed the dedicated session
directory at 20:38:57Z. The dedicated instance was verified **stopped at 20:39:34Z**, with a fresh
`describe-instances` check at 20:40:45Z. The shared VM remains running, its session directory and
both holds are absent, saved workstation artifacts are absent, no SG rule was added or needed
revocation, and 0 matching session rules remain. **No runner was paused or required restart**;
`cuvara-vm-2` was offline before the session and remains so.

Limitations / out-of-scope follow-ups for the task lead:

1. Fix the image metadata template, verify it and authorize a fresh density session. The requested
   N=1.. sweep and 3-repeat idle/loaded cells are still missing, with no density or sizing claim.
2. Fix registered cleanup's empty-pipeline exit, tag restoration and image-removal scope.
3. Fix the analyzer's empty-data zero maxima; retained raw output has not been rewritten.
4. Integrate the blocked result into the task lead's sizing/readiness/changelog obligations.
5. Factory reported installed plugin 1.9.2 versus source 1.11.0 (STALE); this run used committed
   repository drivers. No plugin installation or restart was attempted by this worker.

All changed files are within the assigned subtask paths. No excluded `.env` file was read or edited,
no tenant secret was created, and no public address or price is intentionally included in evidence.
