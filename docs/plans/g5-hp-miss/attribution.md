# G5 DC1 hp miss: task-lead attribution notes (2026-12-21)

Evidence: `backend/loadtest/results/2026-12-14-docs-measure-downlink-g5-downlink-e6fbcc8-downlink-g5/`,
cell `downlink-g5-dc1-20261214T133806Z` (DC1, churn + 5 % downlink loss) and its control
`downlink-g5-dc0-20261214T132358Z` (DC0). Script: `reattach_window.py` in this directory
(run from the results directory: `python <path>/reattach_window.py downlink-g5-dc0-20261214T132358Z downlink-g5-dc1-20261214T133806Z`).

## The sample

`lt-downlink-g5-dc1-20261214T133806Z-00020`, record hp 23, hold-start reference hp 17 (tick 17421),
first rejoin observation hp 16 (tick 17541), position identical.

Server log (`server/downlink-g5-dc1-20261214T133806Z/gameserver.log`):

| line | ts (UTC) | event |
|---|---|---|
| 529 | 13:43:04.034 | `hold_state kind=hold tick=17421 x=500 y=1.8465755 hp=17` |
| 531 | 13:43:05.827 | `reconnected, hold cancelled` |
| 532 | 13:43:05.827 | `joined (total: 25)` |
| 533 | 13:43:06.030 | `Sealed session established` (203 ms after the join) |

Base rate 60 Hz (hold ticks 8422 to 12921 over 74.988 s = 59.997 Hz). Estimated reattach tick
17421 + 1.793 s x 60 = about 17529; sealed session about tick 17541 = the first observed keyframe.

## Code path (develop at 385edcf5)

- Hold start (`GameServer/Server/GameServer.cs` around 2950-2970): sets `PlayerTag.Linkdead = true` and logs
  the hold_state line from the same world update. Linkdead players are excluded from enemy
  targeting (`Scaffolding/PlayerTargetBuffer.cs:96`), from ability and projectile targets
  (`Input/InputHandler.cs:958`, `:1107`, `Gameplay/GameplaySystems.cs:208`, `:278`).
- Reattach (`GameServer.cs` around 1858-2024): an existing held entity is reused (no store load), the input cursor
  is reset and `Linkdead = false` is cleared BEFORE the "joined" line and before the join reply and the
  sealed handshake. No hp is written on this path.
- Enemy damage is floored at `GameConstants.MinDamage = 1` (`Shared.GameLogic/Components/GameConstants.cs:127`).

## Window comparison

Reattach-to-first-observation window, in base ticks:

| cell | samples | window min / median / max | reattach-to-sealed median / max | samples with sealed >= 100 ms after join |
|---|---|---|---|---|
| DC0 | 200 | 0.9 / 4.2 / 4.9 | 1 / 4 ms | 0 |
| DC1 | 199 | 1.4 / 4.3 / 28.3 | 1 / 506 ms | 12 |

The sample `00020` is one of the 12 DC1 samples whose sealed handshake was delayed (203 ms; consistent
with a lost handshake reply and one KCP retransmission). Its window was about 12.4 ticks with the entity
back in reach, while the client could not yet see it. The other 11 delayed samples kept hp: 7 at hp 100 (not in
combat), 4 below 100.

The player was in active combat: hp 54 at the previous hold (13:41:49Z), 23 at the record,
17 at hold start.

## Conclusion (hypothesis remains after the not-reproduced re-run)

The timing and the code favour (a): one enemy hit of `MinDamage` landed during the in-reach window
between reattach and the first keyframe. A restore defect is not supported: the reattach path writes no hp, the hold excludes
the entity from all damage sources, and 30/30 other damaged samples plus 168/168 clean samples restored exactly.
However, no per-entity damage event was recorded (no server damage log line, no damage metric, bots did
not record `GameEvent`s). The record must not call it proven. So the task does (2). The harness records the server's
DAMAGE events (from the snapshots of every bot that can see the victim). churnjudge then compares against the
server-side hp at resume (hold-start hp minus observed damage plus observed heals between reattach and the first observation).
DC1 is then re-run once, with DC0 as the same-session control.

## 2026-12-22 update: four extra DC1 cells, combined count

Record: `backend/docs/measurements/2026-12-22-g5-dc1-cells.md` (sections 4-7). Results:
`backend/loadtest/results/2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells/`. The 2026-12-21 note above
("DC1 is then re-run once") was extended on the run lead's 2026-12-21 decision to take 3-5 extra DC1 cells; that was done
on 2026-12-22 (generator `ce7ea4e5`, server revision `358aad27`, run window 2026-12-22T18:09:47.809Z to 19:20:10Z).

Runs, all valid and included, 200 evaluated samples each, same instrument as 2026-12-21:

| Cell | Run id | HP differences | Distinct DAMAGE / HEAL | Delayed handshakes (>= 100 ms) | Damage during hold |
|---|---|---|---|---|---|
| DC0 control | `g5-dc1-cells-dc0-20261222T181023Z` | 0 | 11761 / 0 | 0 of 200 | 0 |
| DC1a | `g5-dc1-cells-dc1a-20261222T182408Z` | 0 | 12289 / 0 | 6 of 200 | 0 |
| DC1b | `g5-dc1-cells-dc1b-20261222T183754Z` | 0 | 11766 / 0 | 8 of 200 | 0 |
| DC1c | `g5-dc1-cells-dc1c-20261222T185146Z` | 0 | 11423 / 0 | 8 of 200 | 0 |
| DC1d | `g5-dc1-cells-dc1d-20261222T190548Z` | 0 | 11521 / 0 | 10 of 200 | 0 |

Combined count (record section 6, rule of section 3.5): DC1 runs after 2026-12-14 are the 2026-12-21 run
`g5-dc1-rerun-dc1-20261221T040552Z` plus DC1a-d. **Not reproduced in K = 5 of M = 5 DC1 runs after 2026-12-14,
N = 1000 evaluated samples, D = 0, E = 0, U = 0, C = 0.** Rule-of-three 95 % upper bound on the per-sample rate of
unexplained or coverage-unknown differences: 3/1000 = 0.30 %, next to the 2026-12-14 point rate 1/199 = 0.50 %. If
the true rate were 1/199, the chance of 0 differences in 1000 samples would be 0.65 %. The DC0 pool (three runs, 600
samples) also has 0 differences and is never pooled with DC1.

What this shows:

- Under this cell shape (25 sealed direct-join Go bots, abrupt churn, 5 % generator-ingress loss, one shared-host server
  container) the rate of an unexplained hp difference is bounded at 0.30 % (95 %, rule of three), and no hold defect
  (0 damage events during the hold in all five cells) and no restore defect appeared.
- The instrument was live: 11423 to 12289 distinct DAMAGE events per cell, observer coverage 196 to 200 of 200, and 6
  to 10 delayed-handshake samples per DC1 cell (the pre-registered 3-10 % band, 6 to 20 of 200, was met by DC1a-d at
  the 3 % to 5 % level), none of which changed hp.

What this does not show:

- It does not explain or refute the 2026-12-14 sample `00020` (hp 17 to 16, tick 17421 to 17541, handshake delayed 203
  ms). **`00020` stays unattributed**: it has no per-entity event trace and no new cell produced a difference.
- No hp difference occurred, so the event rule (outcome a or b) was not exercised on a real difference. Hypothesis (a),
  post-resume combat in the reattach-to-keyframe window, is neither confirmed nor ruled out; the hypothesis above is
  unchanged and is still a reading from timing and code. Pre-registered H-low (a true rate well below 1/199) is the
  reading these data fit; H-a (an explained difference in a new cell) did not occur.
- It does not cover the Unity rendered client, a WAN path, dungeon holds or map transfer. G5 stays open for the Unity
  rendered-client churn run. Tick and CPU values are lower bounds on a shared host; no capacity claim.
