# Observed allocation/admission regression

Develop 69675c0059f1311ae04e50f285fca6ae68be643a (PRs #608, #609, #611) admits only 50 of 100 initial gateway players, despite clean zero-player starting state and map capacity 100. The other 50 authenticate successfully but receive no_assignment / no server available for map.
PR #606's same-method baseline admitted 100/100. The loadtest source is unchanged between its generator commit 4b90335a and 69675c00.
This is an allocation admission defect. The affected 100-player levels are INVALID; their low auth p99 is not a 100-player G6 pass.

## Object and method

Manual rpg-mmo-meta stack; TLS, sealed protobuf, Redis backend, ALLOCATOR=none, registered map_01, default game cuvara, tenant scope unset. Gateway limiter disabled by process-environment override; capacity/TTLs/code unchanged.
Gateway image sha256:d0e704f43086c2b2175641cf75213ee53a05a223b8155166edf1e6318389c15f; both maps sha256:5b6c594e6f1c51de6603a56c3d3aa70bd7c012c12bc8ee73481454e33cd22b1b, revision 69675c00.
Separate generator; pre-signed JWT; ramp 10/s, warmup 30s, tick 15, movement cluster, 300 baseline entities. Ramp 120s; churn 180s, graceful interval 750ms, offline 5s, hold 30s. Plan committed before timing as 2d03b9f2a333d7966ce000c9d0ddaa5f8a199737.

## Raw evidence

| Run | Joined | Auth n/non-ok | Auth p50/p95/p99 ms | Setup ok/no_assignment | Slot ok/full | Auth <=5/<=10/<=100 ms | Validity |
|---|---|---|---|---|---|---|---|
| ag6-2gw-ramp-p100-r1-20261216T083713Z | 50/100 | 100/0 | 0.60/3.75/4.75 | 50/50 | 50/50 | 100/100/100 | 50/100 admission; also real CI work, exclude latency |
| ag6-churn-p100-r1-20261216T074712Z | 50/100 | 340/0 | 0.67/4.26/4.89 | 290/50 | 290/50 | 339/339/340 | 50/100 admission |
| ag6-churn-p100-r2-20261216T081532Z | 50/100 | 340/0 | 0.69/4.32/4.90 | 290/50 | 290/50 | 339/339/340 | 50/100 admission |
| ag6-churn-p100-r3-20261216T083135Z | 50/100 | 340/0 | 0.89/4.57/4.94 | 290/50 | 290/50 | 339/340/340 | 50/100 admission; also real CI work, exclude latency |
| ag6-ramp-p100-r1-20261216T074300Z | 50/100 | 100/0 | 0.56/3.40/5.00 | 50/50 | 50/50 | 99/99/100 | 50/100 admission |
| ag6-ramp-p100-r2-20261216T081119Z | 50/100 | 100/0 | 0.60/3.75/4.75 | 50/50 | 50/50 | 100/100/100 | 50/100 admission |
| ag6-ramp-p100-r3-20261216T082719Z | 50/100 | 100/0 | 0.91/4.56/4.91 | 50/50 | 50/50 | 100/100/100 | 50/100 admission; also real CI work, exclude latency |

The first four primary cells have no runner/deploy/network/config confound. Both r3 reruns and the two-gateway cell overlap a real CI job started between holds and are excluded from latency comparisons.
Both one-time reruns reproduce 50/100 joins after a fresh gateway. The two-gateway cell has exactly 50 TLS connections per replica, 25 successful joins per replica, no relay errors, and the same admission failure.
Allocation requests, lock contention, retries, lease loss and all kick counters are delta 0. Slot-full is +50 in every affected cell. Every non-ok setup observation is no_assignment; all auth observations are ok.

## Direct read-only diagnostic

| Run | UTC | Registry players | Active reservations | Capacity | Reservation TTL ms |
|---|---|---:|---:|---:|---:|
| ag6-2gw-ramp-p100-r1-20261216T083713Z | 2026-12-16T08:37:53.594Z | 50 | 50 | 100 | 29128 |
| ag6-churn-p100-r2-20261216T081532Z | 2026-12-16T08:16:10.012Z | 50 | 50 | 100 | 29293 |
| ag6-churn-p100-r3-20261216T083135Z | 2026-12-16T08:32:15.260Z | 50 | 50 | 100 | 29588 |
| ag6-ramp-p100-r2-20261216T081119Z | 2026-12-16T08:11:56.713Z | 50 | 50 | 100 | 29068 |
| ag6-ramp-p100-r3-20261216T082719Z | 2026-12-16T08:27:56.630Z | 50 | 50 | 100 | 29517 |

The first r2 diagnostic starts from zero registry players and zero reservations. Later it observes 50 committed players and 50 unexpired reservations against capacity 100.
reserveAllocationSlotScript in backend/shared/storage/redisstore/allocation.go rejects when req.PlayerCount + ZCARD(active reservations) >= req.Capacity. The game server publishes player count after each join, while its successful gateway reservation remains live for the 30s join-token TTL. The same user is counted twice.
No reservation key was cleared, pruned or otherwise changed by the diagnostic; EVAL is read-only.

## Follow-up

Reconcile pending reservations with committed game-server admissions so each user consumes exactly one slot, preserving cross-gateway atomicity and near-full safety. Add an end-to-end test where the real game server updates player_count during the ramp.
Existing E4 integration CI run 49719594940 / job 153160875782 passed all 10 named tests with 0 skips; it did not expose the real player-count/reservation overlap.
Then rerun the unchanged 100-player ramp/churn and two-gateway measurement. Do not raise capacity to make this measurement green. No gateway code was changed by the measurement task.
Record: backend/docs/measurements/2026-12-16-alloc-g6.md. Evidence: backend/loadtest/results/2026-12-16-alloc-g6-69675c0/.
VM cleanup is complete: defaults/hash restored, stack healthy, extra gateway/temporary ingress removed, secrets shredded, holds cleared, tunnels closed and generator stopped.
