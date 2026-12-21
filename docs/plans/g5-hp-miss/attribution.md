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
