# `events:analytics` memory against the Redis noeviction budget (S10 F2 measure, 2026-12-24)

**Status: RECORD WRITTEN, RUN NOT_RUN (2026-12-24, session m1-vm-run).** Sections 1-3 are the
measurement record, written before any run. Section 4 states why no leg was run. No number in this
file was measured. Nothing on the shared test VM was changed by this session: no hold was set,
no security group rule was added, no instance was started, no load was generated.

## 1. Claim under test

ADR 0004 open question 3 sets the default `MAXLEN ~ 20000` for `events:analytics` as "shared, to be
measured in F2 under the load harness", and ADR 0004 section 1 says `MAXLEN` must be measured
before it ships. The claim: **with `MAXLEN ~ 20000`, the stream stays inside the 128 MiB Redis
`noeviction` budget and its growth never makes a registry write (`servers:*` `HSET` / `EXPIRE`)
fail with OOM.**

Not a capacity figure, not a players-per-server ceiling (ADR-7) and not a price.

## 2. Object measured

| | |
|---|---|
| Object | Redis key `events:analytics` in the Redis of one tenant stack on the shared AWS test VM |
| Writers | the game server analytics emitter (`GameServer/Events/AnalyticsEmitter.cs`), `XADD ... MAXLEN ~ ANALYTICS_STREAM_MAXLEN` (default 20000) |
| Budget | 128 MiB Redis `maxmemory` with `maxmemory-policy noeviction` (ADR-4) |
| Metrics | Redis `INFO memory` `used_memory`; `MEMORY USAGE events:analytics`; `XLEN events:analytics`; Redis `INFO stats` `rejected_connections` and command errors with `OOM`; `/status` `analytics.published` and `analytics.dropped{reason}`; `gameserver_analytics_events_dropped_total{reason}` |
| Rates | typical (a rate the harness can hold, to be declared before the run) and the per-process limit of 100 events/s (`rate_process` bucket) |
| Arms | **control:** same tenant, same host, same session, same binary, `ANALYTICS_PLAYER_KEY` unset (emitter disabled; every event counts `no_sink`). **Treatment:** `ANALYTICS_PLAYER_KEY` set. Exactly one variable differs |

## 3. Expected values (from ADR 0004, set before any run)

| Quantity | Expected | Source |
|---|---|---|
| `events:analytics` memory, typical payloads, at `MAXLEN ~ 20000` | about 6 MiB | ADR 0004 |
| `events:analytics` memory, worst case, 1024-byte events, at `MAXLEN ~ 20000` | about 20 MiB | ADR 0004 (20000 x 1024 B is 20.48 MB) |
| Share of the 128 MiB budget at worst case | about 16% | arithmetic from the line above |
| Control arm `events:analytics` | absent key, `XLEN` 0, `analytics.published` 0 | emitter disabled |
| Registry writes failing with OOM | 0 in every arm | `noeviction` leaves 100+ MiB free at the expected worst case |
| `XLEN` at the limit rate | at or slightly above 20000 (approximate trimming `~` trims whole macro-nodes) | Redis `XADD MAXLEN ~` semantics |
| Drops at 100 events/s | `rate_process` 0 at or below the limit; above it, every drop counted under exactly one reason | `AnalyticsDropReason` |

Absolute bound: `used_memory` of the treatment arm minus the control arm must stay below 128 MiB
minus the control arm `used_memory`, and `events:analytics` `MEMORY USAGE` must stay below 25 MiB
(the 20 MiB worst case plus 25% margin). A reading above either bound is a FAIL of the claim.

Zero readings that must be shown able to move: OOM count (read the Redis error stat before and
after, and show the counter exists), `rate_process` drops (drive one run above 100 events/s so the
counter moves).

Rule from the measure skill: a control arm from another day, commit or host load is labelled as
such and is not a control.

Run id: **none.** No run id exists, because no run happened. Results path: none.

## 4. Result: NOT_RUN

Checked 2026-12-24 from 05:54Z to 05:57Z. The hard end of the measurement window is 06:30Z, and the
deploy hold may be set for 60 minutes at most. Each leg below is NOT_RUN, and no value is estimated.

| # | Leg | State | Reason |
|---|---|---|---|
| 1 | Hold set / cleared | NOT_RUN | No leg could start, so the hold would have blocked CD for nothing. Hold start: none. Hold cleared: not applicable, none was set |
| 2 | Control arm (emitter off) | NOT_RUN | Depends on the VM leg 5 |
| 3 | Treatment, typical rate | NOT_RUN | Depends on legs 4 and 5 |
| 4 | Treatment, 100 events/s | NOT_RUN | Depends on legs 4 and 5 |
| 5 | Game server image with the emitter on the VM | NOT_AVAILABLE | The emitter commits (`78bd8b0a`, `a2084d91`, `81d47974`) exist on feature branches only; `origin/develop` (`2a073cff`) does not contain them. The VM runs the `:dev` image of develop, and the VM operating rules (`2026-12-21-q2-cohost-load.md` 2.1, 2.5) do not allow a build on the VM. No image of this branch is published |
| 6 | Load harness that produces analytics events | NOT_AVAILABLE | `backend/loadtest` has no code path that triggers analytics events: it never sends a custom event, and the wire protocol has no custom-event message (custom events come from the engine sink inside the game server). A bot run produces `session_end` only when a player leaves, so it cannot hold a chosen rate such as 100 events/s. Driving a chosen rate needs a change in `backend/loadtest` or a test hook in the game server, and both are outside this subtask's owned path |
| 7 | Access to the server host | NOT_CHECKED | `RPG_VM_SSH_KEY` is not set in this session, and SSH to the shared VM needs a temporary security group rule (a shared-VM change). Not attempted, because legs 5 and 6 already block the run |
| 8 | Time | NOT_RUN | About 33 minutes remained before 06:30Z when the blockers were established. The reference run of the same shape (`2026-12-21-q2-cohost-load.md`) needed tenant provisioning, a generator instance start and a build, which is more than that window |

Release facts for the task lead: hold start none, hold end none, load generator start/end none,
security group rule add/remove none, tenant ids none, teardown none (nothing was created).

## 5. Recommendation on `MAXLEN`

**No measured recommendation.** Keep `ANALYTICS_STREAM_MAXLEN` at 20000 as the working default,
marked UNMEASURED: the ADR 0004 expectation of about 20 MiB worst case is arithmetic (20000 x 1024
B), and it leaves a large margin against 128 MiB. That margin is an argument, not a result. ADR 0004
open question 3 stays open until a run fills section 4 with a run id.

## 6. What a run needs (so the next session can start at once)

1. An image of the game server with the emitter, built off the VM and loaded on it by the operator
   (or the emitter merged to develop and the `:dev` image rebuilt by CD).
2. A rate driver: a loadtest flag that triggers custom events at a set rate per bot, or a test hook in
   the game server. Then the typical and the 100 events/s arms exist.
3. A window of at least 90 minutes before any nightly smoke time in `2026-12-21-q2-cohost-load.md`
   2.5 rule 3, with the VM disk check first (abort under 3 GiB free), the hold set with an expiry of
   at most 60 minutes, and the hold cleared when the run ends.
4. Then fill section 4 in a new results directory `backend/loadtest/results/<date>-<branch>-<shortsha>-analytics-stream/`
   and name the run id here.
