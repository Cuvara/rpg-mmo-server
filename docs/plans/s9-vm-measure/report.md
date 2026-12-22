PASS: PR pending, CI pending

# Run report - s9-vm-measure / server (integration)

Candidate SHA: 7f438c1d978528f7b8488e481d053af581d5a782   (`git rev-parse HEAD` in the QA tree: 7f438c1d978528f7b8488e481d053af581d5a782 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: q2c-cohost-rerun: claude claude-opus-5-5; i4b-dc1-cells: claude claude-sonnet-5-5
Tree: C:/Workspaces/UnityIndie/test-measure-s9-vm-measure (branch test/measure/s9-vm-measure, base origin/develop, 23 commits, 1775 files)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| q2c-cohost-rerun | offline analysis of the 3 map_01 overruns in q2co-20261221-s4-B-r1 with what it decides and what it cannot | PASS | `backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-overruns/overruns4.md` sections "What the evidence decides" (line 47) and "What it cannot decide" (line 55, 4 items); `overruns4.json`; helper `overruns4.py`; added in 83582edc |
| q2c-cohost-rerun | session 5 pre-registered before data with a fixed drift check and a measured sampler share arm | PASS | record section 11 (43f9c8d8), 11.2 fixes `abs(n2-n1) <= 5.0`, `abs(s2-s1) <= 2.0`, steal and MemAvailable bounds, and the interleaved `ns`/`c0` sampler-share arm with bound 3.0 points and direct CPU <= 3.0 % of two vCPUs; section 11 at HEAD differs from 43f9c8d8 only by one blank line before the new section 12 heading (diff run); no line of the record removed since 43f9c8d8 |
| q2c-cohost-rerun | session 5 run with cgroup-file or external samplers, verdict under the pre-registered rules, P2 at most 2 overruns per 60 s | PASS | record 13 (cgroup v2 files every 2 s, procfs PG count; direct sampler cost 0.26-0.31 % of two vCPUs); verdict INCONCLUSIVE under 11.3; re-derived read-only: `summarize5.py backend/loadtest/results/2026-12-22-q2co-d5c2300/session5-1` printed `"valid_B_runs": 3`, `"B_rule_failures": []`, `"rule_outcome_mechanical_3_9": "INCONCLUSIVE"`, `INVALID q2co-20261222-s5-B-r1 ['3.5 map01: overrun increment straddles a window edge']`; P2 kept at 2 |
| q2c-cohost-rerun | tenant purged, generator stopped and verified, temporary rules revoked, deploy hold cleared, run window recorded | PASS | record 13.10; `cleanup/teardown-output.json`; `cleanup/rules.json` 4 created, 4 revoked, `"remaining": []`; `cleanup/generator-stopped.json` `"state": "stopped"` 20:43:50Z; `cleanup/result.json` `"errors": []`; window 2026-12-22T20:09:09Z-20:42:58Z plus 3 attempt windows |
| q2c-cohost-rerun | #566 comment drafted; #566 closed only on a passing run | PASS | `docs/plans/q2-cohost-load/issue-566-comment-session5.md` (draft, "do not close #566"); `gh issue view 566` state `OPEN` |
| i4b-dc1-cells | new record pre-registered before data with 3-5 DC1 cells, control, expected values and the combined count rule | PASS | `backend/docs/measurements/2026-12-22-g5-dc1-cells.md` sections 1-3 (8554a223, addenda 0e8c375b, ce7ea4e5): 4 DC1 cells dc1a-d, DC0 control, 3.2 expected values, 3.5 combined count rule; sections 1-3 at HEAD differ from ce7ea4e5 only in the status header lines |
| i4b-dc1-cells | cells run with the DAMAGE-event harness; every hp difference attributed with evidence, or the combined not-reproduced count recorded | PASS | `summary.json`: 5 runs, each `invalid: False`, 200 evaluated, 0 hp differences, 0 hold damage (read directly); DAMAGE events 11423-12289 per cell; record 6: K = 5 of M = 5, N = 1000, D = E = U = C = 0, bound 3/1000 = 0.30 %; 2026-12-14 miss stays unattributed per 3.5 item 6 |
| i4b-dc1-cells | rpg-mmo-loadgen-i1 stopped and verified stopped, temporary rules revoked, deploy hold cleared, run window recorded | PASS | `cleanup-state.json` `final_instances` generator `stopped`, `cleanup_verified: true`, both `ssh_rule_checks` `remaining: []`; `cleanup-hold.txt` `deploy-hold-absent` 19:19:05Z; record 7.2 window 2026-12-22T18:09:47.809Z-19:20:10Z |
| i4b-dc1-cells | G5 row and attribution.md updated with the named runs | PASS | `backend/docs/READINESS-GATES.md` G5 Status, Gap and section 3 row name all 5 run ids; `docs/plans/g5-hp-miss/attribution.md` "2026-12-22 update" table names all 5 run ids; `READINESS-REVIEW.md` and `backend/CHANGELOG.md` updated |

## Checks
`run-checks.py --repo server --tier fast --dry-run --paths <23 non-evidence changed files>`: "Checks: none registered for these paths - nothing to verify." (docs and measurement helpers only; no code module touched). Plan checks were run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | python compile on every new or changed helper (q2c 5, i4b 3) | PASS | 8 of 8 compiled (`compile(..., 'exec')`, no bytecode written), 0 failures |
| fast | `bash -n` on every new or changed shell helper (q2c 2, i4b 2) | PASS | 4 of 4, 0 failures |
| fast | q2c session 5 pre-registration precedes every session 5 results file | PASS | 43f9c8d8 and addendum e7dd621c are ancestors of the first results commit ee7fbee4 (first adds `2026-12-22-q2co-43f9c8d/`) and of f7021dea (valid session `2026-12-22-q2co-d5c2300/`); all 5 session 5 results dirs first added in ee7fbee4, 994f2b4f, fcc25a68, d5c2300a, f7021dea |
| fast | i4b pre-registration precedes every results file | PASS | 8554a223, 0e8c375b, ce7ea4e5 are ancestors of 15f90da3, the only commit adding `2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells/` |
| fast | grep of the diff: no IPv4, host name, key path or secret | PASS | 244871 added text lines: IPv4 only `127.0.0.1` (10) and `0.0.0.0` (3); 10 `.gz` files decompressed: 0 IPv4, 0 host-name/key matches; 0 matches for `ec2-N`, `ip-N-N-N-N`, `.pem`, `id_rsa`, `id_ed25519`, private-key headers, `AKIA...`, `.ssh/`, JWT-shaped tokens; one `https://checkip.amazonaws.com` (public service URL in a helper, not a host of this deployment); instance and security-group ids present are already in `origin/develop` (`backend/deploy/aws/INVENTORY.md`) |
| external | CI green on the PR | NOT_RUN | PR not yet opened; checked by the integrator in step 4 (`gh pr checks <pr> --watch`) |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the diff changes no Go, C# or proto source (only docs, measurement helpers beside records, and raw results); CI on the PR runs the backend suites.

Failing at base: none
Fixed: none

## Edge and failure cases
- Aborted session 5 attempts (4) - their results dirs and `attempt-notes.md` are kept; the fix commits ee7fbee4, fcc25a68, d5c2300a change only helpers, not the record (record diff since 43f9c8d8 removes 0 lines) - no rule amended after data.
- INVALID B run - `q2co-20261222-s5-B-r1` straddling increment is excluded and repeated once; re-derivation confirms the exclusion.
- Generator stop race - DC1 `generator-stop.json` reads `current: stopping`; the later `cleanup-state.json` `final_instances` reads `stopped` - verified.
- No-overlap of the two VM lanes - q2c attempts ended by 18:00:08Z, DC1 hold 18:07:56Z-19:19:05Z, q2c final hold 20:05:53Z-20:43:15Z: serialized, no overlap.

## NOT_RUN
- CI green on the PR - `gh pr checks <pr> --watch` - PR not opened yet (step 4 of the integrator spec).
- Live re-check of AWS instance and rule state - not run (read-only QA relies on the committed cleanup evidence).

## Findings
- docs: the DC1 cells ran on the VM (18:07Z-19:20Z) before the final q2c session 5 run (20:05Z-20:43Z), while the plan says task 2 depends on task 1. The windows do not overlap and each lane held the deploy hold, so the plan's "never in parallel" rule held. Severity: nit, no fix needed.
- none blocking.

QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha 7f438c1d97 --state PASS` (`integration_server__qa.json`).

## Gate
Command: `python3 -B 'C:\Workspaces\UnityIndie\rpg-factory\scripts\factory-pipeline.py' gate 'C:\Users\duycu\.claude\plans\s9-vm-measure.plan.json'`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none. Notes: SAME_MODEL single verify on subtasks s2-samplers-prereg5, s3-run5, s4-writeup (q2c-cohost-rerun) and prereg, cells-run (i4b-dc1-cells); codex unavailable, same-family review; i4b review nit on record line 4 build-commit wording (deviation already in 7.1).
- Commands the gate printed: `git push -u origin test/measure/s9-vm-measure`; `gh pr create --base origin/develop --head test/measure/s9-vm-measure --title 'rpg-mmo-server measure: Q2c co-hosted Standard re-run with separated sampler load, and I4b G5 DC1 extra cells' --body-file <report>` (run with `--base develop`, since `gh` takes the branch name); `gh pr checks <pr> --watch`.

## PR
- URL: see the first line of this report
- Title: rpg-mmo-server measure: Q2c co-hosted Standard re-run with separated sampler load, and I4b G5 DC1 extra cells
- Base: develop   Head: test/measure/s9-vm-measure

## CI
Command: `gh pr checks <pr> --watch`
See the first line of this report for the final state; the per-check table is in the integrator's final report.

## Cost
- Sessions: run lead (with one handoff), task leads for q2c-cohost-rerun and i4b-dc1-cells, step sessions (q2c: offline overruns, samplers and pre-registration, session 5 run, write-up; i4b: pre-registration, cells run, fix-counts), review and QA sessions per task, 1 integrator session
- Models: q2c-cohost-rerun implement claude-opus-5-5 high, lead claude-opus-5-5 medium, review and QA claude-opus-5-5 high; i4b-dc1-cells implement claude-sonnet-5-5 high, lead claude-opus-5-5 medium, review claude-opus-5-5 high, QA claude-sonnet-5-5 high; integrator claude-opus-5-5 medium (codex unavailable for every step)
- Tokens: not recorded

VERDICT: PASS
