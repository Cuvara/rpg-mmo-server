PENDING: PR https://github.com/Cuvara/rpg-mmo-server/pull/650, CI pending

# Run report - s9-vm-measure / server (integration)

Candidate SHA: 4e3c8a13fe1ad97e651dca650b75b8f2d6406618   (`git rev-parse HEAD` in the QA tree: 4e3c8a13fe1ad97e651dca650b75b8f2d6406618 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: q2c-cohost-rerun: claude claude-opus-5-5; i4b-dc1-cells: claude claude-sonnet-5-5
Tree: `${RPG_FACTORY_WORKSPACE}/test-measure-s9-vm-measure` (branch test/measure/s9-vm-measure, base origin/develop 84833c90, 23 non-merge commits, 1776 files)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| q2c-cohost-rerun | offline analysis of the 3 map_01 overruns in q2co-20261221-s4-B-r1 with what it decides and what it cannot | PASS | `backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-overruns/overruns4.md` (3 map01 steps at 06:19:30/32/34Z, host 92/95/90 % busy, steal 0 %, decided and undecided items), `overruns4.json`, helper `overruns4.py`; commit 83582edc |
| q2c-cohost-rerun | session 5 pre-registered before data with a fixed drift check and a measured sampler share arm | PASS | record sections 11.1-11.3 at 43f9c8d8; section 11 at HEAD equals 43f9c8d8 except one blank line before the section 12 heading (`diff` of the extracted sections) |
| q2c-cohost-rerun | session 5 run with cgroup-file or external samplers, verdict under the pre-registered rules, P2 at most 2 overruns per 60 s | PASS | record section 13 (cgroup v2 samplers, procfs PG count): verdict INCONCLUSIVE under 11.3; B-r2..r4 pass P1-P10, 0 overruns in all six cells; B-r1 INVALID; P2 bound of 2 unchanged (section 11 line 7); six-increment correction of 2026-12-23 (eeed772e, bac9526d) consistent in record 13.7, `TIER-SIZING.md:201`, `docs/plans/q2-cohost-load/report.md:95` |
| q2c-cohost-rerun | tenant purged, generator stopped and verified, temporary rules revoked, deploy hold cleared, run window recorded | PASS | record 13.10: purge verified 20:42:58Z, 4 rules created and revoked (0 remaining), hold cleared 20:43:15Z, generator `stopped` 20:43:50Z and 20:44:18Z, tenant window 2026-12-22T20:09:09Z-20:42:58Z plus three attempt windows |
| q2c-cohost-rerun | #566 comment drafted; #566 closed only on a passing run | PASS | `docs/plans/q2-cohost-load/issue-566-comment-session5.md` (draft, "do not close #566"); `gh issue view 566`: `{"closedAt":null,"state":"OPEN"}` |
| i4b-dc1-cells | new record pre-registered before data with 3-5 DC1 cells, control, expected values and the combined count rule | PASS | `backend/docs/measurements/2026-12-22-g5-dc1-cells.md` sections 1-3 at 8554a223: 4 cells dc1a-d (2.2), DC0 control, 3.2 expected values, 3.5 combined count rule; `git diff 8554a223 HEAD` changes in sections 1-3 are only the status header and the two dated pre-data addenda (0e8c375b, ce7ea4e5) |
| i4b-dc1-cells | cells run with the DAMAGE-event harness; every hp difference attributed with evidence, or the combined not-reproduced count recorded | PASS | `docs/plans/g5-hp-miss/attribution.md:75-79`: DC0 and DC1a-d, 0 hp differences each, DAMAGE events 11423-12289 per cell; record section 6: not reproduced in 5 of 5 DC1 runs, N = 1000 pooled |
| i4b-dc1-cells | rpg-mmo-loadgen-i1 stopped and verified stopped, temporary rules revoked, deploy hold cleared, run window recorded | PASS | record section 4 and 7.2: window 2026-12-22T18:09:47.809Z-19:20:10Z, hold cleared 19:19:05Z; cleanup evidence committed in 15f90da3 |
| i4b-dc1-cells | G5 row and attribution.md updated with the named runs | PASS | `backend/docs/READINESS-GATES.md:92`, `:137` name all 5 run ids; `docs/plans/g5-hp-miss/attribution.md:75-79` |

## Checks
`run-checks.py --repo server --tier fast --dry-run` at 4e3c8a1: "Checks: none registered for these paths - nothing to verify." Plan checks run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | Python syntax on every new or changed helper | PASS | 8 of 8 parsed (`ast.parse`, Python 3.14, no bytecode written): q2c analyze5, host-sampler5, overruns4, session5, summarize5; i4b analyze, driver, report |
| fast | `bash -n` on every new or changed shell helper | PASS | 4 of 4: standard-arm5.sh, standard-gen5.sh, gen-arm.sh, server-arm.sh |
| fast | q2c session 5 pre-registration precedes every session 5 results file | PASS | 43f9c8d8 is an ancestor of all 5 commits that add session 5 results (ee7fbee4, 994f2b4f, fcc25a68, d5c2300a, f7021dea) |
| fast | i4b pre-registration precedes every results file | PASS | 8554a223 is an ancestor of 15f90da3, the only commit adding `2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells/` |
| fast | grep of the diff: no IPv4, host name, key path or secret | PASS | 244922 added text lines: IPv4 only `127.0.0.1` (10) and `0.0.0.0` (3); 0 internal or compute host names; 0 `.pem`, `id_rsa`, `id_ed25519`, `.ssh/`, private-key headers, `AKIA` keys, JWT-shaped tokens; 0 drive-letter paths; 2 secret-pattern hits are log lines naming the env var `JOIN_TOKEN_SECRET` (no value); instance and security-group ids already appear in 48/39/23/15 files on origin/develop |
| fast | `git diff --check origin/develop...HEAD` | PASS | 0 lines |
| fast | mergeability with origin/develop | PASS | `git merge-tree --write-tree origin/develop HEAD` exit 0 (84833c90) |
| external | CI green on the PR | NOT_RUN | PR #650 head is still 85f55a9a; checked by the integrator in step 4 |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the diff changes no Go, C# or proto source (docs, measurement helpers and raw results only); CI on the PR runs the backend suites.

Failing at base: none
Fixed: none

## Edge and failure cases
- Four stopped session 5 attempts - result dirs and `attempt-notes.md` kept; fixes change helpers only; section 11 unchanged - no rule amended after data.
- INVALID `q2co-20261222-s5-B-r1` - excluded and repeated as B-r2 (record 13.1).
- Delta since d386d712 (eeed772e, bac9526d) - 5 files, 58+/17-, docs only; count wording consistent across record, TIER-SIZING, report and the #566 draft.

## NOT_RUN
- CI green on the PR - `gh pr checks 650 --watch` - PR head not yet updated (step 4).
- Live AWS state re-check - not run; read-only QA relies on committed cleanup evidence.

## Findings
- none

QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha 4e3c8a13fe --state PASS`. Earlier QA PASS at 7f438c1d and delta QA PASS at d386d712 (develop merge, `backend/CHANGELOG.md` only conflict, both sides kept) stay on record.

## Gate
Command: `python3 -B "${RPG_FACTORY_WORKSPACE}/rpg-factory/scripts/factory-pipeline.py" gate <plan s9-vm-measure>`
- At 4e3c8a13 before this report: NOT_READY, one blocker: the previous committed report had machine-specific drive-letter paths. This report replaces it with portable paths.
- After the report commit: GATE_PENDING
- Notes: SAME_MODEL single verify on subtasks s2-samplers-prereg5, s3-run5, s4-writeup (q2c-cohost-rerun) and prereg, cells-run (i4b-dc1-cells); codex unavailable, same-family review on the i4b delta after the q2c fix and the develop merge.
- Commands: `git push -u origin test/measure/s9-vm-measure`; PR #650 already exists, so no second PR is opened; `gh pr checks 650 --watch`.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/650
- Title: rpg-mmo-server measure: Q2c co-hosted Standard re-run with separated sampler load, and I4b G5 DC1 extra cells
- Base: develop   Head: test/measure/s9-vm-measure

## CI
Command: `gh pr checks 650 --watch`
CI_PENDING

## Cost
- Sessions: run lead (with handoffs), task leads for q2c-cohost-rerun and i4b-dc1-cells, step sessions (q2c: offline overruns, samplers and pre-registration, session 5 run, write-up, count fixes; i4b: pre-registration, cells run, gate docs, fix-counts), review and QA sessions per task, 3 integrator sessions (7f438c1d, d386d712, 4e3c8a13)
- Models: q2c-cohost-rerun implement claude-opus-5-5 high, lead claude-opus-5-5 medium, review and QA claude-opus-5-5 high; i4b-dc1-cells implement claude-sonnet-5-5 high, lead claude-opus-5-5 medium, review claude-opus-5-5 high, QA claude-sonnet-5-5 high; integrator claude-opus-5-5 medium (codex unavailable for every step)
- Tokens: not recorded

VERDICT: PENDING
