# Task report: q2-cohost-load, writeback (2026-12-21)

## Result

The co-hosted Standard run is recorded in `backend/docs/measurements/2026-12-21-q2-cohost-load.md`
(sections 8-10). **Verdict: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading.** `map_01` counted 3 tick overruns in one 60 s window with
both containers loaded (`q2co-20261221-s4-B-r1`); P2 allows at most 2. The B rule
reads FAIL; because the control is formally invalid (10.4), the 3.9 control reading is INCONCLUSIVE.

Facts the writeback relies on, all from section 10 of the record:

- All ten timed runs were valid (`q2co-20261221-s4-c0-r1`, `s4-A-r1..r3`, `s4-B-r1..r3`,
  `s4-Ap-r1`, `s4-c0-r2`). Both five-player smokes passed F14, but 3.5 does not apply to them because
  their samples are short and their received ratio is 1.071. Session-3 run ids are void and are not cited
  as measurements.
- Every rule except P2 passed on both containers in all three valid B runs: base-tick p99 2.55-4.13 ms
  against 8.33 ms, downstream 29.22-31.22 KiB/s against 48.83, max snapshot gap 96.66-206.96 ms
  against 250, 8 of 20 `gamestate` connections, 0 failed players.
- Control rule: no co-hosting effect counted (B minus control median p99 +0.65 ms on both containers).
  The failure is therefore not attributed to co-hosting.
- Drift check failed by 0.5 points of host busy (+3.5 against 3, `s4-c0-r2` against `s4-c0-r1`), so the
  control is formally not valid.
- The host read 71.0% and 74.5% busy with no player, against 21% expected, mostly `dockerd` serving the
  samplers. The sampler share was not separated.
- Teardown: tenant purged (0 objects left), temporary rules revoked, deploy hold cleared, generator
  stopped, 17 of 17 `rpg-mmo-meta` containers unchanged.

## Changed paths

| Path | Change |
|---|---|
| `backend/docs/TIER-SIZING.md` | Sources table (Q2 row); 3.2 `m7i-flex.large` row and closing run 2; 4.2 Standard row; 4.2.1 status; 4.3 item 1 status; run id index; header status line |
| `backend/docs/READINESS-GATES.md` | G1 "what would make it valid" row: dated status for the two-container run |
| `backend/docs/READINESS-REVIEW.md` | G1 row and G1 section bullet; P3 row; "Standard needs #566" row; "What is not sold"; condition 11 dated status line |
| `backend/CHANGELOG.md` | `[Unreleased]` Added entry (record and results) and Changed entry (the three docs) |
| `docs/plans/q2-cohost-load/report.md`, `issue-566-comment.md` | This report and the posted comment text ([#566 comment](https://github.com/Cuvara/rpg-mmo-server/issues/566#issuecomment-7904447797)); issue remains open |

`backend/docs/measurements/README.md` is not changed: it has no record index. `backend/loadtest/CHANGELOG.md`
is not changed: no loadtest code changed.

## Gate and condition state

- K1 condition 11 stays **OPEN**: dated status line names the result and the record. No gate is marked done.
- TIER-SIZING 3.2 closing run 2 stays open. The Standard row says "no passing cell".
- #557: noted as measured, fixed and closed (GitHub state CLOSED, closedAt 2026-12-15T13:59:48Z; TIER-SIZING 4.3).
- #566: stays OPEN (GitHub state OPEN at writeback time).
- ADR-7 wording kept: no ceiling, no CCU, no capacity, no price.

## Checks

| Check | Result |
|---|---|
| Markdown edits applied by exact-match replacement (each old string matched once) | 7 of 7 replacements in `READINESS-REVIEW.md` asserted count 1; 2 of 2 in `backend/CHANGELOG.md` asserted; 11 `Edit` calls on `TIER-SIZING.md` (10) and `READINESS-GATES.md` (1) succeeded |
| Regex scan of the added diff lines and of `docs/plans/q2-cohost-load/*.md` for IPv4 addresses, `ec2-` names, `.pem` paths | 0 hits in lines added by this subtask; 1 hit in the diff context is a pre-existing instance id in the G1 row of `READINESS-REVIEW.md`, text this subtask did not write |
| Test suites | NOT_RUN by instruction (the verify session runs them) |

## Limitations and out-of-scope findings

- READINESS-REVIEW G7 row (line 68) still says the second map server idles at 178-182 MiB "unexplained";
  TIER-SIZING 1.4 and 4.3 record the cause as fixed (#557). Not in this subtask's list; not changed.
- READINESS-REVIEW and TIER-SIZING quote "Standard is offered although two loaded containers are UNKNOWN"
  in the owner decision text (4.3 item 1 first sentence, decision wording of 2026-12-14). Left as the
  dated owner decision; the status lines below it carry the new fact.
- Record section 10.4 leaves the choice between "FAIL" and "INCONCLUSIVE" to the task lead. The
  follow-up documents quote the combined wording above, which names both readings.
- Record section 10.8: `attacks_received` rose during loaded runs although loadtest ran without
  `-attack`. The "bots never attack" description is used in the follow-up docs as the declared load, not as
  a verified server-side fact.

## Review hygiene checks

Against `git diff 385edcf5` after the remediation: IPv4 address matches **0**; SSH-key suffix matches **0**;
public DNS suffix matches **0**; internal compute suffix matches **0**; machine-path pattern matches **243**.
The machine-path matches are required remote VM paths in helper scripts and raw evidence; the two worker
reports and both plan files contain **0** machine paths.

Syntax checks on the helpers changed since `385edcf5`: `bash -n` passed on 4 of 4 `.sh` files;
`ast.parse` (Python 3.14) passed on 16 of 16 `.py` files. `git diff --check` reports 0 lines.
Remote VM paths in helpers and raw evidence stay by run-lead decision (not secrets); key paths,
secret file paths, IPv4 addresses and host names are removed.

## Session 5 writeback (2026-12-22)

Session 5 (the co-hosted repeat with cgroup-file samplers and a measured sampler-share arm, pre-registered in
sections 11-12 of the record) is written up as section 13 of `backend/docs/measurements/2026-12-21-q2-cohost-load.md`.
**Verdict: INCONCLUSIVE under 11.3.** #566 stays open; the comment text is drafted in
`docs/plans/q2-cohost-load/issue-566-comment-session5.md` and is not posted.

| Item | State |
|---|---|
| Attempts | four stopped before any timed run (anchors `43f9c8d8`, `ee7fbee4`, `994f2b4f`, `fcc25a68`); the attempt at anchor `d5c2300a` ran all arms. Each helper fix changed no rule; section 11 is byte-identical to its registration commit |
| Run ids | `q2co-20261222-s5-*`: 12 timed runs, 11 valid, `B-r1` INVALID (overrun increment straddles the window start), repeated as `B-r2` |
| Absolute rules | `B-r2..r4` pass P1-P10 on both containers (tick p99 2.30-4.13 ms, 0 overruns) |
| Drift check, sampler share | both failed (ns medians 63.0 / 72.0; shares +11.5 / -14.5 points); direct sampler CPU 0.26-0.31% of two vCPUs |
| Overruns | none in any valid window; six counter increments: three in the INVALID `B-r1` (host 90-93% busy) and three 2-3 s after a generator start, before the windows of `B-r4` (both maps) and `Ap-r1` (`map_02`), outside P2 (record 13.7, correction of 2026-12-23); no cause assigned; session 4's offline alignment also assigns none |
| Teardown | tenant window 2026-12-22T20:09:09Z-20:42:58Z; rules revoked (0 remaining), hold cleared, generator `stopped`, verified 20:44:18Z |
| Doc follow-ups | `backend/docs/TIER-SIZING.md` (sources, header, 3.2 row and run 2, 4.2 Standard row, 4.2.1, 4.3 item 1, run id index), `backend/docs/READINESS-GATES.md` (G1 row), `backend/docs/READINESS-REVIEW.md` (condition 11), `backend/CHANGELOG.md` |
| Gate state | K1 condition 11 stays **OPEN**; no passing co-hosted cell; no capacity, CCU or price (ADR-7) |
| #566 | stays **OPEN**: it may be closed only on a PASS |

Checks for this writeback: no test suites run (docs only; the verify session runs them); `git diff --check` and an
address and key-path scan of the added lines are listed in the task report, not here.
