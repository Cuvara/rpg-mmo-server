PASS: PR pending, CI pending

# Run report - s6-d-g1-ab / server (integration)

Candidate SHA: 57a912582bf02a99b4a59a3dd3c3b1e08ec504c5   (`git rev-parse HEAD` in the QA tree: 57a912582bf02a99b4a59a3dd3c3b1e08ec504c5 - equal)
QA agent: claude   Implementers: g1-ab: claude (Claude Opus 5.5 co-author trailer on 0bce2f32, 2a997a17, 5ddf626c, 2069b559, c4c645bd)
Tree: integration checkout (branch test/measure/g1-ab-dedicated, merge-base = origin/develop 7723aa3f)

Change scope (`git diff --stat origin/develop...HEAD`): 2194 files, +183564/-37. All but 15 files are raw
evidence under `backend/loadtest/results/2026-12-16-g1-ab-0bce2f3/`. The 15 others are docs
(`CHANGELOG.md`, `READINESS-GATES.md`, `READINESS-REVIEW.md`, `TIER-SIZING.md`, `2026-12-10-load-i1.md`,
`2026-12-16-g1-ab.md`) and the session driver scripts in `backend/docs/measurements/2026-12-16-g1-ab/`
(5 Python, 3 shell, 1 README). No Go, C# or proto file changed; no `backend/loadtest` code changed.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g1-ab | A/B of pre- and post-engine-hooks images at 25 and 50 players, 3 repeats each, interleaved, with run ids | PASS | `summary.json` holds 35 runs (33 timed + 2 idle controls), 33/33 timed `valid`. Per image A (`ffc164c8`), C (`eea53a7b`), B (`7723aa3f`): 3 runs at 25, 3 at 50, 3 at 100, plus `b-p100-r4..r6` and `b-nocap-p100-r1..r3`. Run order read from `started` follows a Latin square (e.g. `a-p025-r1, c-p025-r1, b-p025-r1, a-p050-r1, ... c-p050-r2, b-p050-r2, a-p050-r2, ...`). Run ids `g1ab-20261216-{a,c,b}-p{025,050,100}-r1..r3`. Medians recomputed independently from `summary.json` equal the record: A/C/B p99 0.93/0.95/0.93 ms (25), 2.22/2.24/2.22 (50), 4.95/4.75/4.59 (100); nocap 5.86 (5.13-6.33) |
| g1-ab | run on a dedicated host recorded with its instance id and start/stop times | PASS | Record §4.1 (`2026-12-16-g1-ab.md:525-533`): EC2 `i-06c39713c4bc8202d`, start 15:52:37Z, stopped 17:25:47Z; `cleanup/describe-instances-final.json` reads `"Name": "stopped"`, "User initiated (2026-12-16 17:25:31 GMT)". `co_containers` empty in 33/33 (record §4.3) |
| g1-ab | G1 row and K1 condition 13 updated with evidence | PASS | `READINESS-REVIEW.md` G1 row CONDITIONAL with run ids `g1ab-20261216-*`; condition 13 struck through and CLOSED citing record §3.9/§8; `READINESS-GATES.md` new "Dedicated-host A/B reading" row and §3 G1 row; `TIER-SIZING.md`, `CHANGELOG.md` and the I1 record cross-referenced |
| g1-ab | dedicated instance stopped and paused runners restarted afterwards | PASS | Instance stopped (above). The session paused no runner (no `runner-paused.json`; record §4.3, §9). `cuvara-vm-1` was stopped and restarted by an unidentified actor; `cleanup/runners-recheck.txt` (17:27:17Z) reads `cuvara-vm-1 status=online`, `oracle-a1-test-cloud status=online`; `cuvara-vm-2` offline before the session and after (`session/preflight-runners.txt`). Disclosed in the record, not hidden |

## Checks
`run-checks.py --repo server --repo-path integration checkout --tier fast --paths <plan task paths:
backend/docs/measurements/ backend/docs/READINESS-REVIEW.md backend/docs/READINESS-GATES.md backend/docs/TIER-SIZING.md
backend/loadtest/ backend/deploy/docs/ backend/CHANGELOG.md docs/plans/g1-ab/>` at 57a9125 (evidence
run `server-20261217T011026-33960-f33bf1a5`):

| Tier | Module | Check | State | Evidence / reason |
|---|---|---|---|---|
| fast | server.loadtest | go-vet | PASS | exit 0 |
| fast | server.loadtest | go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest | go-build | PASS | exit 0 |
| fast | server.loadtest | loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest | encoding-report-smoke | PASS | exit 0 |
| fast | runner | canonical-checkout-guard | PASS | canonical checkout unchanged |

Summary: PASS 6. (With only the changed non-results files as `--paths`, the registry resolves no check.)
Additional checks run by QA:

| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | Measurement plan committed before timed cells | PASS | `0bce2f32` committed 2026-12-16T15:29:21Z; first timed cell `a-p025-r1` started 16:03:25Z, first build 15:42:15Z (record §4.5). `git diff 0bce2f32 HEAD -- 2026-12-16-g1-ab.md`: only the status header (lines 1-10) and appended sections 4-9 changed; sections 1-3 untouched |
| fast | loadtest unit tests (code unchanged; run as regression) | PASS | `cd backend/loadtest && go test ./... -count=1`: 5 of 5 packages ok (churnjudge, faultprobe, loadtest, persistcheck, load) |
| fast | Reproduce analysis from raw evidence | PASS | `analyze.py <results> --json <tmp>`: exit 0; regenerated `summary.json` identical to the committed one (35 records); `analysis.md` lines 1-262 identical, the committed file differs only by the spread table appended by `report-session.py:38-47` |
| fast | Driver scripts parse | PASS | 5 of 5 `.py` compile, 3 of 3 `.sh` pass `bash -n` |
| fast | Record references resolve | PASS | 27 of 27 distinct evidence paths cited in the record (`session/`, `cleanup/`, `server/`, `generator/`, `build/`, `setup-attempt1/`) exist |
| fast | Evidence audit | PASS | no private key, AWS key, GitHub token or secret assignment in results; one hit in `control.py:514` is an f-string template, not a value; 0 public IPv4 in results (`session/audit.txt` agrees) |
| fast | Merge with base | PASS | `git merge-tree --write-tree origin/develop HEAD` clean; merge-base = origin/develop tip `7723aa3f` |
| external | CI green on the PR | NOT_RUN (QA phase) | PR not yet open; checked by the integrator in step 4 |

## Regressions
- Suites outside the owned paths that ran, with counts: `backend/loadtest` go test, 5 packages ok. No code
  outside docs and measurement scripts changed, so no other suite is affected.

Failing at base: none
Fixed: none

## Edge and failure cases
- Pre-registration integrity - diff of the record between `0bce2f32` and HEAD - sections 1-3 unchanged.
- Post-registration script edits - record §4.5 discloses +476/-45 in `2a997a17` and that the `analyze.py`
  version run in the session is not preserved - disclosed deviation, not a hidden one; the committed
  `analyze.py` reproduces the committed summary exactly.
- Overrun counter liveness - `overruns_since_restart` 1-2 in five runs (a-p100 x3, c-p050-r2, b-p100-r5),
  0 in the window per the record - consistent with record §4.3 "counter is live".
- Runner state confound - record §4.3 states all 100-player runs had `cuvara-vm-1` stopped; disclosed.
- Shared VM left at 95% disk (1.6 GiB free) and apt caches cleared (498 MiB) - disclosed in record §9;
  an operational note for the owner, not a defect of this change.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not open at QA time; run in integrator step 4.

## Findings
- none blocking. Note: the shared test VM root volume is at 95% used (record §9); the owner decides any prune.

## Gate
Command: `factory-pipeline.py gate s6-d-g1-ab.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (a first gate run reported the server fast checks STALE; `run-checks.py --tier fast` on the plan's task paths then recorded PASS 6, and the second gate run was READY)
- Notes: `g1-ab: subtask analyze SAME_MODEL (single verify)`, `g1-ab: subtask record SAME_MODEL (single verify)`
- Commands the gate printed: `git push -u origin test/measure/g1-ab-dedicated`; `gh pr create --base origin/develop --head test/measure/g1-ab-dedicated --title 'rpg-mmo-server: G1 tick A/B of pre- and post-engine-hooks images on a dedicated host (Sprint 6 R3, K1 condition 13)' --body-file <report.md>` (run with `--base develop`); `gh pr checks <pr> --watch`

## PR
- URL: pending at commit time; see the first line of the report sent to the run lead
- Title: rpg-mmo-server: G1 tick A/B of pre- and post-engine-hooks images on a dedicated host (Sprint 6 R3, K1 condition 13)
- Base: develop   Head: test/measure/g1-ab-dedicated

## CI
Command: `gh pr checks <pr> --watch`
Pending at commit time; results are in the report sent to the run lead.

## Cost
- Sessions: task lead and verify sessions for g1-ab (not counted here), 1 integrator session
- Models: integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
