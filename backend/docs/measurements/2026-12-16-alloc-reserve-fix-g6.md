# G6 allocation-reservation reconciliation re-reading (2026-12-16)

**Status: RESULTS - PASS for the required 100-player G6 re-reading.** This record re-runs the unchanged issue #612
method after the allocation-reservation reconciliation fix at candidate `0669eedd`
(code candidate `406b0250`), against the PR #606 same-cell baseline. The plan section was committed before timing as
`ca28942a0741997340ee38d25c32c587e01071f6`; its hash/mtime are in evidence `preflight/plan.json`.

## 1. Claim under test

At map capacity 100, the fixed gateway and C# game server admit every user through the
gateway up to capacity exactly once while preserving the G6 gateway-auth latency gate.
The game server's committed `player_count` and the gateway's live reservations overlap
during the ramp; this is the regression condition from issue #612. Cross-gateway
reservation remains atomic and must not admit user 101.

## 2. Object and method

The object is the manual AWS test stack's TLS/sealed `rpg-mmo-meta` gateway plus both
`gameserver-dotnet` map containers, with Redis allocation enabled by the unchanged
compose configuration and `map_01` capacity 100. Gateway and game-server images are
built on the VM from candidate `0669eedd`; the develop CD image digests are retained
as the restore target. The four compose files, generator host, pre-signed JWTs, public
TLS certificate, protobuf encoding, sealed transport, `cluster` movement, 300 baseline
entities, 10/s ramp, 15 Hz tick, 30 s warmup, and result instruments are unchanged from
`backend/docs/measurements/2026-12-16-alloc-g6.md` sections 2–3.

Required cells are a 100-player ramp, a 100-player graceful churn at 750 ms, and a
two-gateway 100-player ramp with distinct users split 50/50. Run at least repeat 1 for
each and repeat 2 when time allows. Include the 5-player control bracket. If time
allows, run the 25- and 50-player ramp/churn cells. Run ids are
`ag6f-<cell>-p<N>-r<n>-<UTC YYYYMMDDTHHMMSSZ>` and evidence is retained under
`backend/loadtest/results/2026-12-16-alloc-reserve-fix-g6-<shortsha>/`.

## 3. Expected values and decision rules

| Quantity | Expected value | Decision rule |
|---|---|---|
| Initial admission | 100/100 users joined at capacity 100 | Required ramp and two-gateway cells fail if any user is not admitted; user 101 must be refused. |
| Initial enter-world failures | 0 | A `no_assignment` or slot-full refusal below capacity is a FAIL of the fix, not an invalid cell, and is never rerun away. Another initial enter-world failure with a cause outside the allocation path (network, generator) invalidates the cell under the validity rules below. |
| Slot reservation failures | Delta 0 through the 100-user ramp | A nonzero reservation-fail delta at 100 users is a reconciliation failure; report the exact counter delta. |
| Registry count | `player_count` reaches 100 and never exceeds capacity | Any count above 100 fails the safety rule; the per-cell status and allocation sampler are evidence. |
| Auth latency | p99 <100 ms and <=2x the PR #606 same-cell baseline | Baselines are ramp-100 4.56 ms (bound 9.12 ms), churn-100 4.91 ms (bound 9.82 ms), and two-gateway comparison bound 9.12 ms. Equality at 100 ms fails. |
| Auth outcomes | 0 non-`ok`; report exact counts at <=5, <=10, and <=100 ms | Any auth failure fails the G6 gate for that cell (G6 requires no auth failure). |
| Client lifecycle | All initial users and churn rejoins succeed; report p50/p95/p99 and failures | Lifecycle values are reported for attribution; initial admission and failure counts are the acceptance gate. |

Each cell is valid only when containers and images remain unchanged, the stack starts at
zero players/connections/sockets, the deploy hold remains ours and unexpired, the
generator has no network or apt interruption and median CPU <70%, no container restarts
or OOMs occur, the limiter is disabled exactly as in the baseline, and all primary
histogram/counter series are present. CI parked work is recorded; sustained real runner
work invalidates latency comparison. Invalid cells retain evidence and are rerun once.

The historical PR #606 reading is the control arm: same host method and generator
shape, with the image revision as the single changed variable. The 5-player bracket is
the same-session drift control. Auth p99 is a latency gate, not a player-capacity claim.

## 4. Planned evidence and cleanup

Before timing, record the plan commit SHA, file mtime, and content hash. For every cell
retain run id, image ids and revision labels, joined counts, initial/rejoin lifecycle
histograms, auth bucket counts and quantiles, allocation/kick counter deltas, map status,
container footprint, runner/generator validity samples, and hold state. Restore the
develop image ids and default limiter 10, require the plan-time compose hash, stop the
load generator, clear both deploy-hold paths only when owned, and retain cleanup proof.


## 5. Measured object and deviations

The VM images were built from a local `git archive` of candidate `0669eedd`, using
the committed Dockerfiles and backend build context on the VM. Gateway image:
`sha256:124db373d7521b381c09f724fd94f68ac2c445eea7290fae6336042c36dc9a4e`;
both map images: `sha256:dfef5f144fed74750c96e55daa6732bfe130d88cc63f8fc7d2545a3d5c2be18f`.
Both revision labels are full `0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6`.
The live develop restore targets had advanced to `5d610e83`: gateway
`sha256:5483ce94dccb39bd3e7a86bb8ddbe5c54dcdb66369aafb761de5ce6d0ebb381c`,
maps `sha256:d03a836627eed056eb2db9e498874bed989d763dee6c73c77f160e5943fccea9`.
Full provenance, build logs, restore targets, and per-container facts are retained.

The runtime stays Redis-backed, `ALLOCATOR=none`, default game `cuvara`, legacy scope,
map capacity 100, sim 60/15/5 Hz, sealed protobuf and TLS. Only gateway/both maps were
swapped. No capacity, TTL, quota, data, or compose-file changes were made. The baseline
generator binary is reused exactly; source comparison is retained. This historical
comparison also includes unrelated changes between PR #606 and the candidate, so it
does not isolate the reconciliation's cost.

The first ramp is INVALID: the operator omitted the existing LOCAL_ADVERTISE_HOST
runtime override while swapping images, publishing a loopback gameplay address.
100 users authenticated and received assignments, 0 joined, and slot-full was 0.
The override was restored before the control and all subsequent cells. That ramp and
the first control also overlapped another lane's real vitest work. Neither contributes
to latency or admission acceptance. The run lead then approved pausing the runner
units after no Runner.Worker remained. Exact unit states/timestamps are retained in
`preflight/runner-pause.txt`. This replaced the 40-minute admission-only fallback.
The quiet-window control is r2 and the closing control r3; the valid ramp repeats are
r2/r3. This preserves the invalid r1 evidence instead of relabelling it.

## 6. Auth and admission results

| Run id | Joined | Auth n | Auth p50/p95/p99 ms | PR #606 p99 / 2x bound ms | <=5/<=10/<=100 ms | Non-ok | Validity |
|---|---|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 100/100 | 100 | 0.56/3.18/4.64 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 100/100 | 100 | 0.54/2.50/4.50 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-churn-p100-r1-20261216T113543Z | 100/100 | 339 | 0.71/4.36/4.90 | 4.91/9.82 | 338/338/339 | 0 | VALID |
| ag6f-churn-p100-r2-20261216T115405Z | 100/100 | 340 | 0.64/4.08/4.82 | 4.91/9.82 | 340/340/340 | 0 | VALID |
| ag6f-ctl-p5-r1-20261216T112305Z | 5/5 | 5 | 0.62/4.00/4.80 | -/- | 5/5/5 | 0 | INVALID: CI runner performed sustained real work on measured host |
| ag6f-ctl-p5-r2-20261216T112729Z | 5/5 | 5 | 0.62/4.00/4.80 | -/- | 5/5/5 | 0 | VALID |
| ag6f-ctl-p5-r3-20261216T115928Z | 5/5 | 5 | 0.50/0.95/0.99 | -/- | 5/5/5 | 0 | VALID |
| ag6f-ramp-p100-r1-20261216T111215Z | 0/100 | 100 | 0.72/4.71/10.00 | 4.56/9.12 | 97/99/100 | 0 | INVALID: CI runner performed sustained real work on measured host; INVALID: 100/100 players failed, so this level did not run at 100 players — rerun this level; operator omitted LOCAL_ADVERTISE_HOST while recreating maps; loopback gameplay address, corrected before later cells |
| ag6f-ramp-p100-r2-20261216T113128Z | 100/100 | 100 | 0.56/3.18/4.64 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-ramp-p100-r3-20261216T114954Z | 100/100 | 100 | 0.54/2.50/4.50 | 4.56/9.12 | 100/100/100 | 0 | VALID |

The required valid cells contribute 1079 successful auth observations,
600/600 initial joins, and 479/479 churn rejoins. Histograms and every result
label are retained, including exact cumulative buckets. The 2x comparison bounds are
9.12 ms for ramp/two-gateway and 9.82 ms for churn. Both absolute and relative bounds
must pass; quantiles use interpolation and do not imply sub-bucket precision.

## 7. Setup, client lifecycle and allocation safety

| Run id | Setup p50/p95/p99 ms | Setup non-ok | Initial failures | Churn drop/rejoin-success/abort | Max registry/admitted | Count-set mismatch / above-capacity samples |
|---|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 3.17/7.14/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 3.17/7.50/17.50 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-churn-p100-r1-20261216T113543Z | 3.11/5.02/9.25 | 0 | {} | 239/239/0 | 100/100 | 0/0 |
| ag6f-churn-p100-r2-20261216T115405Z | 3.11/5.29/9.29 | 0 | {} | 240/240/0 | 100/100 | 0/0 |
| ag6f-ctl-p5-r1-20261216T112305Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ctl-p5-r2-20261216T112729Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ctl-p5-r3-20261216T115928Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ramp-p100-r1-20261216T111215Z | 3.44/9.33/20.00 | 0 | {'join': 100} | 0/0/0 | 0/0 | 0/0 |
| ag6f-ramp-p100-r2-20261216T113128Z | 3.13/6.00/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-ramp-p100-r3-20261216T114954Z | 3.11/5.00/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |

| Run id | Alloc/lock/retry/lease | Slot ok/existing/full/error | Kick/publish/duplicate | Limiter |
|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | 0/0/0/0 | 339/0/0/0 | 0/0/0 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | 0/0/0/0 | 340/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |

The 1 Hz atomic read-only Redis sampler records registry count, admitted-set size,
capacity and active reservations; it never prunes or deletes keys. Successful samples
reach 100 committed and 100 admitted users while live reservations still exist. Every
valid required cell has zero count/set mismatches and zero above-capacity samples.
This measurement stops at 100 users; the capacity+1 refusal is covered by the separate
real-C# integration test and is not claimed as a VM overflow probe.

All client phases (initial/rejoin dial, auth, enter-world, join, in-world and login total),
with counts and p50/p95/p99, are tabulated in the evidence README and retained in
`result.json` and `summary.json`. Enter-world and in-world have no product target.

## 8. Footprint, validity and attribution

| Run id | Host busy median/max % | Generator busy median/max % | Valid |
|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 28.00/59.00 | 17.00/38.00 | True |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 29.00/60.00 | 16.00/42.00 | True |
| ag6f-churn-p100-r1-20261216T113543Z | 29.00/66.00 | 13.50/31.00 | True |
| ag6f-churn-p100-r2-20261216T115405Z | 29.00/74.00 | 14.00/33.00 | True |
| ag6f-ctl-p5-r1-20261216T112305Z | 14.00/84.00 | 2.00/17.00 | False |
| ag6f-ctl-p5-r2-20261216T112729Z | 14.00/35.00 | 2.00/15.00 | True |
| ag6f-ctl-p5-r3-20261216T115928Z | 14.00/35.00 | 2.00/16.00 | True |
| ag6f-ramp-p100-r1-20261216T111215Z | 70.00/88.00 | 0.00/14.00 | False |
| ag6f-ramp-p100-r2-20261216T113128Z | 31.00/63.00 | 17.00/53.00 | True |
| ag6f-ramp-p100-r3-20261216T114954Z | 28.00/62.00 | 17.00/34.00 | True |

Every container's CPU median/max and memory median/max/limit are tabulated in the
evidence README from the exact generator window. No container/image/restart/OOM,
limiter, hold, or generator-network change occurs in the valid cells. Clean starting
players/connections/sockets, advancing ticks, runner absence, generator journals,
all raw metric series, and positive auth/slot-ok counters are retained per cell.
The second gateway has no pre-existing Prometheus scrape target; its raw histograms
are primary and aggregated bucket-by-bucket. Prometheus cross-checks the original
gateway only, as in the #612 method. No scrape configuration was changed.
Prometheus matches 47/48 valid-cell quantiles exactly. The ramp-r3 setup p99 is
the one exception: raw p99 is 10 ms, Prometheus 25 ms. All 14 normalized bucket
proportions match within 1e-12. Both the 10 and 25 ms cumulative raw buckets are
99/100; after uniform scrape extrapolation, their counts are 105.6 against an
extrapolated total 106.66666666666667. Floating-point rounding puts the 99% target
just above the flat bucket boundary. The retained bucket re-query and audit prove
this boundary case; the raw-delta reading remains primary. Setup has no gate.

## 9. Decision and limitations

**PASS.** The six required 100-player cells are assessed before any gate update;
G6 requires all six valid, 100/100 initial joins, zero allocation/auth failures, and
both latency bounds. The controls bracket the same binary, host and session. This
supports #612 admission reconciliation and the gateway auth gate on this stack,
not a production capacity, Nakama-login, WAN, Unity-client, cold-allocation, or
many-source-address limiter claim. The optional 25/50-player repeats and idle-only
cell were not rerun; their previous valid readings remain historical evidence.

## 10. Cleanup evidence

Cleanup completed successfully before reporting:

| Check | Observed evidence |
|---|---|
| Images restored | Gateway `5483ce94...`, both maps `d03a8366...`; exact IDs asserted against `preflight/restore-targets.json` in `cleanup/restore.txt`. |
| Compose hashes restored | Gateway `a857285d...`, map01 `e8f8ffbd...`, map02 `3e23ee0b...`; all equal the plan-time values. |
| Limiter and health | Limiter 10 asserted on the restored gateway; Nakama, gateway, game server, Redis and registry all OK. |
| Runner services | Both `actions.runner.Cuvara.cuvara-vm-1.service` and `actions.runner.Cuvara.oracle-a1-test-cloud.service` restarted; both `is-active=active` at 12:06:39Z in `cleanup/runner-restarted.txt`, before hold clearance. |
| Holds | Both shared and legacy paths absent: `cleanup/holds-clear.txt`. |
| Temporary resources | Generator-only ingress revoked with zero matching rules, extra gateway removed, owned relay/tunnel PIDs stopped; `cleanup/security-rule.txt`, `cleanup/second-gateway.txt`, `cleanup/tunnels-matrix.txt`. Existing SSH rule unchanged. |
| Generator | Secret file shredded, both apt timers active again; EC2 instance `i-06c39713c4bc8202d` is **stopped**, confirmed 12:07:14Z in `cleanup/generator-final-state.json`, never terminated. |

No local Docker Desktop, branch switch, commit, stage, stash, merge or push was used.

## 11. Worker checks

`validation.json`: shell syntax 2 files / 0 failures; Python syntax 5 files / 0 failures;
JSON parse 60 files / 0 failures; retained-evidence audit 130 checks / 0 failures;
0 sensitive-pattern findings. Prometheus cross-check: 47 exact quantiles and one
independently proved floating-point boundary case (section 8). Test suites are
NOT_RUN by this worker because the dispatch assigns them to the verify session;
the live measurements above are not represented as unit or integration test passes.
