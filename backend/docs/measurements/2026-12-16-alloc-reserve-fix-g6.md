# G6 allocation-reservation reconciliation re-reading (2026-12-16)

**Status: PLAN — no timed cell has run.** This record re-runs the unchanged issue #612
method after the allocation-reservation reconciliation fix at candidate `0669eedd`
(code candidate `406b0250`), against the PR #606 same-cell baseline. The run lead must
commit this plan section before any timed cell.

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

