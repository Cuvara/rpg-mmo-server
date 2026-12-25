# G5 reconnect within the hold, rendered Unity client: pre-registration (2026-12-21)

**Status: PRE-REGISTERED, not run.** Written before any data of this object exists. No cell has
run, no run id exists, and this record contains no measured value of its own. The run needs the
go conditions of section 11. Results are added in a later section, after the run, without editing
sections 1 to 12. An expectation that turns out wrong is marked in place with a bracketed
**[WRONG: ...]** pointer to the results, never rewritten.

The run uses the owner-workstation window of the next G3 rendered-client soak
([`2026-12-20-g3-owner-ws-soak.md`](2026-12-20-g3-owner-ws-soak.md), option C: harness and three
rendered players on the owner workstation, scratch stack on the shared cloud test VM). That record
and its base record ([`2026-12-20-g3-win-soak.md`](2026-12-20-g3-win-soak.md)) are called the "G3
records" below. Everything in them about the window, the preflight P1-P7, the VM deploy hold and the
scrub rules applies here unless this record says otherwise.

## 1. Claim under test

Readiness gate G5 (`backend/docs/READINESS-GATES.md`, "G5. Reconnect within the hold"): *a dropped
client that rejoins inside the hold window resumes the same entity, position and hp, 100 % of
attempts in the scenario matrix.*

Every G5 reading so far used Go bots. The G5 gap text lists the Unity client's reconnect policy as
uncovered, and the testlab coverage table says an in-process reconnect has no scenario
(rpg-factory `testlab/docs/COVERAGE.md:32`). Go bots reconnect with a fixed schedule on a VPC hop. The
Unity client decides by `ReconnectPolicy`, detects a dead link by its own timers, re-authenticates on
every round and, on the G3 path, crosses a public WAN of about 141 ms RTT.

**Claim:** three rendered Unity players on the owner workstation, sealed, KCP only, through the
real `NetworkClient` reconnect policy, against the cloud stack:

1. after an abrupt network cut of one player, that player rejoins inside the server's 30 s hold,
   takes the held entity (not a fresh one), and the first state it observes matches the server's
   own `hold_state` line (same entity, position within 0.01 units, hp equal), with any hp difference
   either absent or proven to be damage that landed after the resume;
2. after a graceful leave and a fresh login of the same user, the entity resumes from the release
   state with the same rule;
3. a cut of one player does not disturb the other two (no gap above 250 ms, no session close).

This is a result for these selected cells, not "100 % of attempts in the matrix" (section 8.4 gives
the bound a finite run can reach). It quotes no player-count ceiling (ADR-7).

## 2. Object measured

### 2.1 What is measured

| Object | Setup fixed across all cells |
|---|---|
| Players | **3 rendered Unity players** (CUVARA_TESTLAB Windows build of client `f3cf87fc`, which pins `com.cuvara.netcode` v0.53.0, `Packages/manifest.json:24`), on the owner workstation (Windows, hardware GPU), each in its own process and its own executable copy (section 5). Same build as the G3 soak. The report states "+ uncommitted changes" if `testlab-build.json` still says `client_dirty: true`, as the G3 record does |
| Policy under test | Netcode v0.53.0 defaults: heartbeat 10 s and `PongTimeout` 30 s (`NetworkSettings.cs:30`), `ConnectTimeout` 10 s (`:33`), `EnterWorldTimeout` 20 s (`:237`), jitter up to 500 ms (`:257`), `ReconnectOnConnectionLoss` true (`:286`), 12 rounds (`:293`), backoff 1 s doubling to 8 s (`:305`, `:308`), budget 60 s (`:335`). No setting is changed for this run |
| Transport | KCP/UDP only, sealed (`GAMESERVER_SEALED=require`), gateway hop TCP through the SSH local forward, Nakama through its forward (G3 record option C, change f) |
| Server | Scratch stack on the shared cloud test VM, fresh clone of develop (SHA recorded as `<server-sha>`), enemy AI on **with chase and attack on** (the S17 override that makes enemies harmless is not applied: the hp rule needs real damage), hold 30 s, the default (`ServerOptions.HoldTtl`, `GameServer.cs:366`), one map `map_01` |
| Path | Public internet, workstation to the VM, about 141 ms RTT (I3-WAN, `2026-12-14-soak-wan-i3.md`), UDP 9300 opened by a temporary /32 rule as in the G3 record step 0c |
| Judge | `loadtest/cmd/churnjudge` rules, fed by Unity player events (prerequisite R3, section 3). Reference state is the server's `hold_state kind={hold,release}` line (`GameServer.cs:2974-2981`), never the player's last observation (#546) |

### 2.2 How the Unity client detects a drop and comes back (read from the pinned sources)

All citations are Netcode tag v0.53.0 (`git show v0.53.0:<path>`), read only.

| Step | Behaviour | Source |
|---|---|---|
| Dead session | The KCP client session fails after 5 s without any datagram from the server while the client runs (`DefaultSilenceTimeoutMs = 5_000`), or on its own dead-link counter, whichever comes first. The 30 s heartbeat timeout is the slower backstop | `Runtime/Transport/KcpClientSession.cs:85`, `:344-346`, `:359-363`; `Runtime/Connection/WireConnection.cs:596-600` |
| Classification | A transport error, a peer close and a heartbeat timeout are all `LinkLost`, answered with `Reconnect` (first round immediate). A `server_shutdown` kick is the only case with a delayed first round. An eviction, a protocol fault and a local close stay down | `Runtime/Client/FailureClassifier.cs:125-146`, `:197-207`; `Runtime/Client/ReconnectPolicy.cs:58-65` |
| Loop | `OnSessionClosed` asks `DecideRecovery`, which returns `Never` for a user close, an eviction, no auth provider or no remembered map; otherwise `StartReconnect` runs `ReconnectLoopAsync`. Every round re-authenticates through `IAuthProvider` (the join token is single-use), rounds back off 1, 2, 4, 8, 8 s plus jitter, and the loop stops at 12 rounds or 60 s | `Runtime/Client/NetworkClient.cs:854-871`, `:873-911`, `:913-923`, `:925`; docs comment `NetworkClient.cs:45-52` |
| Graceful leave | `NetworkClient.Disconnect()` never reconnects; the testlab `quit` action calls it | `Runtime/Client/NetworkClient.cs:485-489`; client `Assets/TestLab/Runtime/TestLabRunner.cs:524-529` |
| Testlab hooks that exist | Plan action `reconnect` (`FrameReadTap.DropLink`, closes the KCP transport, so netcode runs its production recovery) and `quit`; events `reconnect_requested`, `reconnect_attempt`, `reconnected`, `reconnect_failed`, `session_closed` | client `Assets/TestLab/Runtime/TestLabPlan.cs:165-168`, `:193`; `FrameReadTap.cs:76-86`; `TestLabRunner.cs:512-521`, `:793-808` (files identical at `f3cf87fc` and at client HEAD `dd3fe64`) |

Server side, from earlier records and not re-derived: a silent peer is noticed by the KCP
retransmission limit in **about 4 s** (I4; `2026-12-14-churn-546.md` section 2.5), long before the 30 s
pong timeout; the entity is then held 30 s and marked `Linkdead` (out of reach of enemies, abilities
and projectiles). The sealed handshake after a reattach can trail the join by 0.2-0.5 s under loss
(`docs/plans/g5-hp-miss/attribution.md`). The testlab measured a dropped player gone 36.1-36.4 s
after its last drop, that is dead link plus the 30 s hold (`COVERAGE.md:43`).

**Timing consequence, written before the run.** With a cut of 12 s: the server holds at about 4 s
after the cut (deadline about 34 s), the client declares its session dead at about 5-6 s, its first
round fails inside the cut (dial blocked, up to the 10 s `ConnectTimeout`), and the first round that
finds the path open starts at about 12-17 s. Rejoin is expected at about 13-20 s after the cut start,
inside the hold with 14 s or more of margin. With a cut of 25 s the rounds that start before the cut
ends fail, the first round after it starts at about 26-31 s, and the margin to the deadline falls to
about 1-8 s. Cell U3 exists to measure that edge (section 4).

## 3. Prerequisites (the run does not start until each holds, with the SHA recorded)

None of these exists today. The record fixes what each must do, not how.

| # | Prerequisite | Where | Why |
|---|---|---|---|
| R1 | A churn scenario family with a per-client network cut (U1, U3), a graceful leave and relaunch (U2) and a no-drop control (U0), the parameters of section 4, per-client executable copies and the firewall guard of section 5, all with tests | rpg-factory `testlab/` | The testlab has one `player_exe` (`lab/config.py:66`, `lab/runner.py:125`) and the S08/S17 drops are a process kill or a raw client, not the Unity policy. S08 is a new process with a fresh login |
| R2 | Client hooks that write, at the first keyframe after every join or reconnect, a `rejoin_state` event (own entity id, x, y, hp, snapshot tick, keyframe flag), and before every injected drop a `pre_drop_state` event. Today the player records no hp (`TestLabRunner.cs` has no hp field) | client `IndieRPGMMOAdventure` `Assets/TestLab/` | Continuity needs the first observed state |
| R3 | A judge adapter: Unity events mapped onto the churn sample shape, judged by the same code as the Go bots (`hold_state` match, 0.01-unit position, exact hp) **and** by the post-resume damage rule of task `g5-hp-miss` (section 6.2, rule H). If the damage-event source of that rule cannot cover Unity players, the damaged class is `unevaluable`, and the record says so | `backend/loadtest/` (`cmd/churnjudge`, `load/churnjudge*.go`) | The rule exists for the Go harness only |
| R4 | P3 fix of the G3 option C record, section 9.4 items 1 and 5 (rpg-factory PR #175 merged, and a fix or purge for retained abandoned Orca dispatches) | rpg-factory | Without it P3 fails closed on this workstation (two attempts on 2026-12-20) |
| R5 | Server image with the `hold_state` line and the evidence added by task `g5-hp-miss`, SHA recorded, built from the clone on the VM | `backend/gameserver-dotnet/` | The reference line and the rule's event source |

If any of R1-R5 is not met, the run is **NOT READY**, not started, and this record stays
PRE-REGISTERED. A prerequisite is never replaced by a manual step during the window.

## 4. Cells

Three clients per cell, staggered so no two cuts overlap. A "drop" is one injected disconnect.
"Context" alternates by drop number: odd drops are **engaged** (the player stands and casts at the
nearest enemy for the 10 s before the cut: `cast_nearest_enemy`), even drops are **idle** (no cast,
no movement). The context is a plan input for variety; the judge classifies every sample by what the
server's `hold_state` line shows (clean or damaged), not by the plan.

| Cell | Purpose | Drop | Drops (3 clients) | Cycle per client | Cycle offsets | Duration | Priority |
|---|---|---|---|---|---|---|---|
| **U0** | Control: no drop. Same players, plan, stack, duration | none | 0 | 75 s | 0 / 25 / 50 s | 900 s | 1 |
| **U1** | Abrupt network cut, offline 12 s | per-client program-scoped firewall block, inbound and outbound (section 5) | 30 (10 per client) | 75 s: 15 s connected and settled, cut 12 s, remainder to wait out the rejoin and the hold | 0 / 25 / 50 s | 900 s | 1 |
| **U2** | Graceful leave and fresh login | `quit` action (`NetworkClient.Disconnect()`), the player process ends itself; the harness relaunches the same device id 6 s later (as S17 `leave_down_s` 6.0) | 30 (10 per client) | 90 s | 0 / 30 / 60 s | 1 000 s | 2 |
| **U3** | Long cut: policy against the hold edge | as U1, offline 25 s | 15 (5 per client) | 90 s | 0 / 30 / 60 s | 600 s | 3 (dropped first when time runs short) |
| **CAL** | Calibration, **not counted** | as U1, one client, 3 drops, offline 12 s | 3 | 75 s | 0 | 300 s | 0 |

**Control arm.** U0 differs from U1 in exactly one thing: no cut is injected. U2 and U3 are each
compared with the same session's U0 on the quantities of section 6.1; U3 differs from U1 in exactly
one thing, the offline time (12 s to 25 s). U2 differs from U0 in the drop only (the drop mechanism
is the one thing a graceful leave is). Earlier days' records are context, never controls.

**Calibration (CAL).** One client, three cuts of 12 s, before U0. It checks the premises of section
2.2 and of section 5 only: the cut stops both directions (the dropped player receives no snapshot
between 1 s after the cut start and the cut end), exactly one hold line appears per cut, the rejoin
lands before the hold deadline, and the firewall rules are gone afterwards. It judges nothing and
counts nothing. If a premise fails, the run stops, the cause is recorded in a dated amendment, and
the cell parameters are changed only by that amendment, committed before U0 starts.

**Not scheduled: U4, 5 % downlink loss.** The Go matrix shaped the generator VM's ingress with Linux
`tc` (`netem-ingress-guard.sh`). The workstation has no approved packet-loss injector, and shaping
the shared VM is not allowed. The real WAN path (I3-WAN: 0.087 % server segment retransmits) is the
only fault in these cells. A loss cell needs an approved tool and its own record.

## 5. How the drop is injected on Windows (no kill by image name)

The three players share one image name, and the owner workstation may run a Unity Editor and other
players with the same name. Therefore **no command in this run names a process by image**:
`taskkill /IM`, `Stop-Process -Name`, `Get-Process -Name ... | Stop-Process`, `pkill` and the like
are forbidden. The harness already tracks every player by PID from its own launch handle
(`lab/runner.py:343-347`) and ends one only with `taskkill /PID` (`lab/util.py:322`).

**U1 and U3, the cut.** A Windows Defender Firewall block rule scoped to one player's **program
path**, so only that process loses its network:

- Before the cell the harness copies the player directory three times (`players/p1`, `p2`, `p3`),
  verifies the three `.exe` and `NDC.TestLab.dll` hashes are equal to the build's, and launches client
  *i* from copy *i*. One program path then names exactly one player.
- At the cut, from an elevated PowerShell owned by the harness, it creates two rules per player,
  `g5unity-<cellid>-p<i>-out` and `g5unity-<cellid>-p<i>-in` (`New-NetFirewallRule -Program <copy
  path> -Direction Outbound|Inbound -Action Block -Profile Any`, all protocols and ports). Both
  directions are blocked on purpose: Windows tracks UDP flows, so an outbound block alone could leave
  server datagrams arriving. A rule pair that does not silence the player's receive side is detected
  by the per-drop check in section 9 and the drop is INVALID.
- It removes them by exact `-DisplayName` (`Remove-NetFirewallRule`), never by wildcard, after the
  offline time. A detached watchdog removes every rule whose name starts with `g5unity-<cellid>` at
  the cell's planned end plus 120 s, also after a harness crash. The preflight refuses to start if a
  rule with the prefix `g5unity-` already exists. After each cell and after the window the harness
  lists the remaining `g5unity-` rules (zero expected) and the elapsed time of every rule.
- Rules are stored with the program path scrubbed of the user name.
- A cut by local UDP port is **not** allowed as a substitute: it leaves the TCP gateway hop and any
  new UDP socket open, so the first reconnect round would succeed at once. That models a dead NAT
  mapping, not the loss of the network, and it would not be comparable with the cells here.
- Disabling the network adapter, `netsh interface` changes, route changes and suspending the process
  are forbidden: they hit all three players or the harness, or freeze the client instead of cutting
  its network.

**U2, the graceful leave.** The `quit` plan action ends the player through its own
`NetworkClient.Disconnect()` (`TestLabRunner.cs:524-529`), the player finishes with outcome `left`,
and the harness relaunches the same device id after 6 s (the mechanism S08 uses for `relaunch_after_s`).
Nothing is killed. This path does **not** involve `ReconnectPolicy` (it returns `Never` for a user
close): it measures the release-and-fresh-login path of the Unity client, and the record must not call
it a policy test.

Elevation is a human gate (section 11): the owner opens the elevated shell for the harness, and the
rules are a temporary change to the owner's workstation, listed and removed as above.

## 6. Expected values (written before the run)

Hypotheses are marked **H**, rules that decide a verdict are marked **R**. Units are stated.
Quantities with no prior Unity reading are hypotheses; they point attribution, they do not grade,
unless a bound in section 8 says so.

### 6.1 Per cell

| Quantity | U0 | U1 | U2 | U3 | Reason |
|---|---|---|---|---|---|
| Initial joins, players failed | 3/3, 0 | 3/3, 0 | 3/3, 0 | 3/3, 0 | **R.** Same as the G3 option C S01 gate |
| Unplanned `session_closed` or `reconnect_attempt` on a client with no injected drop | 0 | 0 | 0 | 0 | **R.** A control that reconnects on its own means the WAN path or host is not clean; the cell is INVALID for attribution (section 9) (amended 2026-12-25, section 15: an unplanned `session_closed` is FAIL unless the record shows a client-side cause) |
| Drops attempted | 0 | 30 | 30 | 15 | Schedule. Drops that did not complete are counted, never dropped from the denominator silently |
| Server `hold_state kind=hold` lines for the run's three users | 0 | **30** | 0 | **15** | **R.** One per abrupt drop. A missing line makes that drop `unevaluable` |
| Server `hold_state kind=release` lines (excluding the run-end leaves) | 0 | 0 | **30** | 0 | **R.** Every graceful leave reaches the server as a release (the #544 class of loss, here on the Unity transport, which has had the leave flush since Netcode 0.48.0) |
| `reconnected, hold cancelled` log lines | 0 | **30** | 0 | **15** | **R.** The held entity is reattached, not rebuilt |
| `kcp_sessions_closed_total{reason="dead_link"}` delta | 0 | **+30** | 0 | **+15** | **H** from I4 (about 4 s detection); a `reason="idle"` close (60 s) in these cells is a finding |
| Hold start after cut start | n/a | 3-10 s (**H**, I4 about 4 s) | n/a | 3-10 s | Upper limit 40 s (heartbeat 10 s plus pong timeout 30 s, the design maximum in S17) |
| First client reconnect attempt after cut start | n/a | 5-8 s (**H**, silence timeout 5 s, section 2.2) | n/a | 5-8 s | If it is later than 10 s, the dead-link detection is not the 5 s timer and that is read before any other conclusion |
| Client `reconnected` after cut start (in world) | n/a | 13-20 s (**H**) | n/a | 26-33 s (**H**) | Section 2.2 timing. For U3 the rounds before the path opens fail |
| Reconnect round to in-world, on the round that lands | n/a | p50 0.7-1.6 s, p99 at most 3 s (**H**) | n/a | same | About 6-9 RTT at 141 ms: gateway dial and TLS, token refresh through Nakama, enter-world, KCP join and sealed handshake. Go bots read 8 ms (DC0) and 504 ms (DC1) p99 on a VPC hop; those do not carry over |
| Relaunch to in-world | n/a | n/a | p50 15-35 s (**H**, includes process start and login) | n/a | Unmeasured; reported, not graded. No hold deadline applies: the entity was released and saved |
| Rejoins landing after the hold deadline | n/a | **0** | n/a | 0-5 of 15 (**H**: the cell is built to find the edge) | **R** for U1 (0 required). U3 is reported either way and is never averaged into U1 |
| `reconnect_failed` events | 0 | 0 | 0 | 0 expected, a nonzero count is a finding with its cause | **R** for U1 |
| Same entity (the client's own entity id before and after, and the server's reattach line) | n/a | 30/30 | 30/30 | as reached | **R** |
| Dropped player's snapshots between 1 s after cut start and cut end | n/a | 0 | n/a | 0 | **R** (cut effective in both directions). A snapshot inside that window makes the drop INVALID |
| First keyframe after `reconnected` | n/a | within 1.5 s (**H**) | within 1.5 s | within 1.5 s | The Go bots' reattach-to-first-observation window was 4.3 ticks median (72 ms) on a VPC hop; over the WAN about half an RTT more is expected |
| Snapshot gap max, **non-dropped** clients (whole cell) | at most about 200 ms (**H**, I3-WAN bot max 196.6 ms); above 250 ms fails | at most 250 ms (**R**) | at most 250 ms (**R**) | at most 250 ms (**R**) | The G3 gap value. A cut of one player must not disturb the others |
| Snapshot gap, dropped client | by schedule only | excluded from [cut start, first snapshot after rejoin]; outside it at most 250 ms (**R**) | same, excluded from [quit, first snapshot after relaunch] | same as U1 | The excluded interval is the offline time by construction |
| Server base-tick p99 | about 1 ms (**H**, Go cells read 0.95-0.98 ms) | at most U0 + max(20 %, 1 ms) | same | same | Host reading on a shared VM, never a capacity. Absolute: below 16.67 ms at 60 Hz, 0 overruns |
| Server entity residual after the cell (`entities - enemies_alive - players_online`) | 0 | 0 | 0 | 0 | **R.** No leaked entity; `players_online` back to 3 at the end of each drop cycle |
| Removal-save failures (server log) | 0 | 0 | 0 | 0 | **R** (the #545 fix is in the image). Reported with its phase |

### 6.2 Continuity (U1, U2, U3; the same judge as the Go cells)

Each evaluated drop becomes one sample. The judge matches it with the server's `hold_state` line for
that user (kind `hold` for U1 and U3, `release` for U2) and compares the first post-join observation
(`rejoin_state`, requirement R2) with it.

| Class | Definition | Expected |
|---|---|---|
| Clean | hp in the line equals the player's `pre_drop_state` hp and the position matches within the harness tolerance 3.0 units (the pre-drop tolerance of the Go cells; it does **not** relax the 0.01-unit restoration check) | Entity, position (0.01 units) and hp restored in **100 %**, with **at least 20 clean evaluated samples** in U1 (about 15 expected for U3, below the floor, so U3 is never a pass on clean samples alone) |
| Damaged before hold | hp in the line differs from the pre-drop record: damage landed between the last observation and the hold start | Restored to the hold-start state in **100 %**. Counted separately and never added to the clean figure. Expected share about 15-17 % overall (Go cells), higher in engaged drops |
| Explained post-resume damage | rule H: first observed hp differs from the hold-start hp **and** server DAMAGE and HEAL events at or after the reattach and before the first observation account for exactly the difference, with the entity and position correct and no event during the hold | Reported as a third class, neither pass nor failure, with the events and the estimated reattach tick. Expected a few percent in engaged drops: DC1 showed one in 199 on a VPC hop with 5 % loss, and the WAN adds a longer reattach-to-first-observation window |
| MISS | hp differs and rule H does not explain it, or the entity or position is wrong | **0.** Any MISS is FAIL for the cell |
| Unevaluable | no hold line, no `rejoin_state`, or a damaged sample with no event source (R3) | Each named with its reason; at most 10 % of attempted drops. Never counted as a pass |

Rule H is fixed here, before the run, from task `g5-hp-miss`: **an hp difference is excused only by
server events that prove damage after the resume; otherwise it is a MISS.** The Go-bot DC1 miss
(`lt-downlink-g5-dc1-20261214T133806Z-00020`, hp 17 to 16) is the case that rule exists for. The
SHA of the judge that runs is recorded in the results.

## 7. Judge, instruments and what each reads

| Instrument | Reads |
|---|---|
| Testlab harness (rpg-factory) | Per-client events (`reconnect_attempt`, `reconnected`, `reconnect_failed`, `session_closed`, `rejoin_state`, `pre_drop_state`), `frames`, `render` and delivery files, host samplers and guard (G3 record 2.2, 4.2, 4.5) |
| Server log (JSON lines, with `docker logs` timestamps) | `hold_state`, `reconnected, hold cancelled`, `joined`, removal saves |
| Server `/status` and `/metrics` | `players_online`, entities, enemies alive, `kcp_sessions_closed_total{reason}`, tick histogram, overruns. Proven live before use: a counter that never moved is shown with a populated sample, an absent metric is not zero |
| Judge adapter on `churnjudge` rules | Section 6.2 |
| Firewall guard log | Rule names, creation and removal times, remaining rules after each cell |
| LAN-gateway ping, 1 s | Attribution of path stalls, as G3 option C 2.2 |

## 8. Bounds, verdicts, validity

### 8.1 Absolute bounds

- **G5 gate:** 100 % of attempted rejoins resume the same entity, position and hp (`READINESS-GATES.md`).
- **Hold window 30 s** (`EntityHoldTTL`; `ServerOptions.HoldTtl`). A U1 rejoin completes (in world) before the hold deadline, 100 %.
- **Policy budget 60 s** (`ReconnectBudget`): no `reconnect_failed`, no exhausted loop, in U1.
- **Gap value 250 ms** for every client outside its own offline interval; the base-tick budget 16.67 ms at 60 Hz, read from `/status`.
- **Position 0.01 units, hp exact** against the hold-start line.
- **Host:** P1-P7 PASS before the cells, no host-guard event inside a cell, the client-host-bound rule of the G3 base record 5.4 as written.
- No server restart or recreate inside a cell (container id, `RestartCount` and `StartedAt` unchanged), no foreign deploy.

### 8.2 Verdicts

**Cell PASS** (U1, U2; U0 for its own checks) needs all of: every drop attempted reached the server
as the planned line (30 of 30 `hold`, or 30 of 30 `release`); all rejoins landed, none after the
hold, no `reconnect_failed`; same entity on every drop; clean continuity 100 % with at least 20 clean
evaluated samples; damaged-before-hold restored 100 %; MISS 0; unevaluable at most 10 % and named;
non-dropped clients within 250 ms; no leaked entity; the bounds of 8.1.

**Cell FAIL** is any of: a rejoin that fails, or lands after the hold; an entity mismatch; a clean
sample that misses on position or hp; a damaged sample not restored; a MISS; a leaked entity; a
non-dropped client disturbed (gap above 250 ms, or a session close) (amended 2026-12-25, section 15: a session close with a client-side cause is INVALID, not FAIL). A FAIL is a result, not a reason to rerun.

**Cell INCONCLUSIVE** (excluded, rerun if time allows, never reported as a pass): fewer than 20 clean
evaluated samples; unevaluable above 10 %; a harness divergence that changes what a row means.

**Cell INVALID** (excluded, not failed): preflight P1-P7 fails; a host-guard event inside the cell; a
server restart or a deploy inside the cell; `players_online` not 0 at the start; enemy AI off in
`/status`; the control reconnects on its own (amended 2026-12-25, section 15: this covers an unplanned `reconnect_attempt` that does not follow an unplanned `session_closed`, and a session close with a client-side cause); the cut is not both-directions silent (a snapshot reaches
the dropped player inside the cut); a firewall rule left after the cell or a rule that touched another
player; the three player copies do not have equal hashes; the client-host-bound rule triggers.

### 8.3 What this record decides for G5

- **PASS** only if U0, U1 and U2 are each PASS. The G5 row then reads "Unity client, three rendered
  players, selected cells: PASS, per cell run id", with the bound in 8.4. U3 is reported with its
  own numbers and does not change the row either way. A U3 rejoin after the hold is a finding on
  the policy against the hold, and goes to the run lead as a candidate issue with its evidence.
- **FAIL** if U1 or U2 is FAIL. The row names the cell and the reason; a MISS with a hold line and a
  server event source that cannot explain it is a candidate server restore defect and is filed with
  the evidence, not worked around.
- **NOT DECIDED** if any of U0, U1, U2 is INCONCLUSIVE or INVALID and not rerun to a verdict.

### 8.4 What a finite run can and cannot say

With *n* clean evaluated samples and no miss, the 95 % upper bound on the miss rate is
1 - 0.05^(1/n): 11.3 % at n = 25, 9.5 % at n = 30. Zero misses in about 25 samples does not show
"100 % of attempts". It removes a reading of 10 % or worse, on one build, one path, one session and
one day, with Go-bot results (200 of 200 clean) as the larger sample on a different client.
Closing G5 stays an owner decision.

## 9. Validity checks per drop (computed from the evidence, not from the exit code)

1. The cut or leave happened at the planned time (harness clock) within 1 s.
2. For a cut: zero snapshots reached the dropped player between cut start + 1 s and cut end.
3. Exactly one server hold or release line for that user between the drop and the rejoin; a second one is a finding.
4. The `reconnected` event exists for U1 and U3; for U2 the relaunched process reached `in_world`.
5. `rejoin_state` exists and carries entity id, x, y, hp and a tick at or after the reattach.
6. The two observers (non-dropped clients) report no `session_closed` and no gap above 250 ms in the window.

A drop that fails 1, 2 or 4 is INVALID and is counted in the cell's denominator of attempted drops,
not hidden. A cell with more than 3 invalid drops of 30 is INVALID.

## 10. Run id, results path, order and time

**Run id pattern.** Record cell id `g5u-<cell>-<UTC stamp>`, cell lower-case (`g5u-u1-20261222T143015Z`),
stamp at harness start. The testlab's own run id is recorded beside it. A cell is never relabelled;
an aborted or invalid attempt keeps its id and an `INVALID.txt` with the cause.

**Results path.** `backend/loadtest/results/<date>-g5-unity-<server-shortsha>/`, one subdirectory per
cell id, append-only: `preflight/`, `host/` (CPU 5 s, UDP and NIC 60 s, LAN-gateway ping 1 s, VM
foreign load 60 s), `hold/` (deploy hold read-back and clear), `firewall/` (rule log), `server/`
(log, `/status` and `/metrics` samples, `docker inspect` identity before and after), `judge/` (input,
output, judge SHA and arguments), `README.md` with the window table. Large files are gzip-compressed
after scrubbing. **Scrubbed before commit:** every non-loopback IPv4 address (VM, owner public address,
LAN gateway), hostnames, MAC addresses, key paths, user names, program paths with a user name. No
account id or secret. A post-scan for dotted-quad addresses is part of the evidence.

**Order inside the window** (after the G3 option C step 4, S09, has ended and its traces are copied,
step 5b; the stack stays up, `--keep-stack`):

| Step | Action | Time |
|---|---|---|
| 6a | Preflight P1-P7 again (P3 measured, one allowed worktree). A FAIL stops the churn cells and does not touch the S09 verdict | 3 min |
| 6b | Build the three player copies, verify hashes, start the firewall watchdog | 3 min |
| 6c | CAL (not counted), then amend the record only if a premise fails | 6 min |
| 6d | U0, then U1 immediately after it (same session, same players) | 15 + 15 min, 2 min between |
| 6e | U2 | 17 min |
| 6f | U3, only if the remaining time is at least 15 min before the hard stop | 10 min |
| 7 | Firewall rules listed and removed, `T stack down`, UDP rule revoked, samplers stopped, VM clone removed, deploy hold cleared (G3 option C step 6) | 5 min |

About 75 min on top of the G3 record's 150 min window. **The owner announces a window of at least
225 min** (`--window-announced "<HH:MMZ> 225min"`), and the churn steps do not start when less than 60 min
of that window remain after step 5b. If S09 is BLOCKED or not run, the churn cells may run alone in a
window of at least 100 min after the same steps 0a-1; the run lead decides, and the record states
which case occurred. Cells run in the priority order of section 4.

## 11. Human gates, VM rules, go conditions

**Human gates** (each needs a named go before the run; none is implied by this record):

1. **Multi-client run:** three rendered Unity players at once on the owner workstation.
2. **Load run:** churn against the shared cloud test VM stack, on the same basis as the G3 soak.
3. **Owner window:** the owner announces the start (UTC) and length, closes or idles other agent sessions (P3), keeps AnyDesk stopped, and keeps the do-not list of the G3 option C record section 5 (no builds, no video, no touching the player windows, no network change).
4. **Elevated shell and temporary firewall rules** on the owner workstation (section 5).
5. **Temporary UDP 9300 rule** for the owner /32 on the VM security group, revoked after the run (G3 option C step 0c and 6).
6. **Prerequisites R1-R5** reviewed and merged by their owners; nothing here edits rpg-factory, the client or the P3 guard.
7. Any defect found in the harness during the window is filed and **not worked around**, as in the G3 records.

**VM rules.**

- Read both deploy-hold paths first (`/home/gha-runner/deploy-hold` and `/var/lib/rpg-deploy-control/deploy-hold`), never overwrite another owner's hold, set `owner=`, `task=` and `expires=` (planned end plus 30 min, never open-ended), read it back, check for a running `cd.yml` run, and clear it at the end with both paths confirmed absent (`RUNBOOK-CLOUD-VM.md` section 12; G3 base record 4.1).
- **Record the run window:** hold set, hold cleared, each cell's start and end in UTC, the server container identity (id, `RestartCount`, `StartedAt`) before and after each cell, the deploy-hold read-back, and any CD run seen. A cell without its window is INVALID.
- Fresh clone of develop in its own directory on the VM; the SHA is `<server-sha>`. The shared VM's other containers are not touched, restarted or recreated.
- No IP address, hostname, key path or secret in any committed file or command echo; values go through environment variables and a mode-0600 file that is removed afterwards.

**Go conditions.** The run lead gives the go; R1-R5 hold with SHAs; the owner has announced the
window and confirmed the do-not list; the deploy hold can be taken; the UDP rule and the firewall
rules are authorised. If one is missing, nothing starts and this record stays PRE-REGISTERED.

## 12. What this record does not cover

- **Other paths and devices:** a path other than workstation to Sydney; Android, WebGL or any mobile network, NAT rebinding and Wi-Fi to cellular hand-offs (the policy runs the same code, the network behaves differently).
- **Downlink loss, delay and reorder** (section 4, U4), bidirectional impairment, bandwidth limits.
- **The supersede path** in the Unity client: an in-process drop with an immediate reconnect (the `reconnect` plan action) can reach the server before it has noticed the old connection. The server then logs "teardown skipped hold: superseded by a newer connection" (`GameServer.cs:2919`) and **no `hold_state` line**, so there is no reference to judge against. Covering it needs a server log line at the supersede, which is a server change and its own task.
- **Reconnect storms** and server-drain reconnects (`server_shutdown`, delayed first round, S11), simultaneous drops of many players, more than three players.
- **Dungeon holds (60 s)**, map-to-map transfer, party instances.
- **Policy tuning:** v0.53.0 defaults only; no setting is varied.
- **Save-burst remeasurement** (#545) beyond the zero-failure count read in each cell.
- **Capacity.** No player-count ceiling is claimed; tick figures are lower bounds on a shared host (ADR-7).
- **G3 and #473.** The soak's verdict is the G3 records' business; this record adds no row there.
- **Repeats.** One run per cell, one day, one build.

## 13. Expected edits after the run (not made now)

`READINESS-GATES.md` G5 row and gap (the Unity client moves from "uncovered" to a per-cell result with
its run ids, or stays open with the reason), `READINESS-REVIEW.md`, `CHANGELOG.md` of the touched
modules, and this record's results section. Sections 1 to 12 are not edited.

## 14. Readiness check, 2026-12-25: NOT READY, not run

Added after section 13 by task `g5-unity-churn` of plan `s15-mvp-gaps`. Sections 1 to 13 are not
edited. **No cell started, no run id exists, no VM, workstation or firewall change was made, and
this record contains no measured value.** The status line at the top stays true: the object is
pre-registered and not run.

The prerequisites of section 3 were read on 2026-12-25 from freshly fetched refs, before any window
was requested: rpg-factory `origin/main` at `c706d263`, client `origin/develop` at `ed51679`, server
branch `feat/mvp/s15-mvp-gaps-g5-unity-churn` at base `f0c18490` (develop).

| # | State | Evidence |
|---|---|---|
| R1 | **Not met** | `testlab/` on rpg-factory `c706d263` has no Unity churn family: no `New-NetFirewallRule` anywhere, one `player_exe` only (`testlab/lab/config.py:66`), no per-client executable copies, no U0-U3 or CAL scenario. The only churn scenario is S17, a raw-client drop, which section 3 already rules out |
| R2 | **Not met** | Client `ed51679`: no `rejoin_state` or `pre_drop_state` event under `Assets/`, and `Assets/TestLab/Runtime/TestLabRunner.cs` still records no hp |
| R3 | **Not met** | `backend/loadtest` at `f0c18490` has no Unity event adapter: no Go code reads `rejoin_state` or `pre_drop_state`. Rule H itself exists for the Go harness (`load/churnjudge_events.go:91`) |
| R4 | Partly met | rpg-factory PR #175 (P3 `worker-list --full`) merged 2026-12-20. Item 5 (purge of retained abandoned Orca dispatches) was not verified; P3 is read again in the preflight of any later window |
| R5 | Not verifiable before a window | The `hold_state` line is on develop (`GameServer/Server/GameServer.cs:3034`, test `GameServer.Tests/Server/HoldStateLogTests.cs`) and the rule-H event source is in the loadtest. The image SHA is recorded only when it is built from the clone on the VM |

**Verdict for this record: NOT READY** (section 3: "If any of R1-R5 is not met, the run is NOT
READY, not started, and this record stays PRE-REGISTERED"). G5 for the Unity client is **NOT
DECIDED**; nothing here is a PASS or a FAIL, and the Go-bot G5 results are unchanged.

R1 and R2 are changes in rpg-factory and in the client, and R3 is a change in `backend/loadtest`.
None is a docs change, and section 11 gate 6 requires each to be reviewed and merged by its owner
before a go. No prerequisite was replaced by a manual step. The run needs, in this order: R1, R2
and R3 merged with SHAs, then R4 item 5 and R5 read again, then the human gates 1 to 5 of section 11
and a window of section 10 (about 75 min after the G3 steps, or at least 100 min alone).

## 15. Amendment, 2026-12-25 (post hoc, before any G5 run): unplanned session close

**This amendment is post hoc.** It was written after the pre-registration (sections 1 to 13) and
after task `r3-churnjudge-unity` implemented the adapter, and it changes how one observation is
judged. It was written **before any G5 cell was run**: section 14 records the verdict NOT READY, no
cell started, no run id exists and this record contains no measured value. It is an owner decision.
Sections 1 to 14 are not rewritten; section 6.1 and section 8.2 only carry a pointer to this section.

### 15.1 The contradiction

Two texts of this record disagree about an unplanned session close of a client with no injected drop.

- Section 6.1, row "Unplanned `session_closed` or `reconnect_attempt` on a client with no injected
  drop": "A control that reconnects on its own means the WAN path or host is not clean; the cell is
  INVALID for attribution (section 9)".
- Section 8.2, **Cell FAIL**: "a non-dropped client disturbed (gap above 250 ms, or a session
  close)". Section 8.2, **Cell INVALID**: "the control reconnects on its own".

A session close of a non-dropped client is INVALID in 6.1 and FAIL in 8.2. The r3 adapter applied
INVALID always, which hides a real server-side disturbance of a non-dropped client behind an
exclusion.

### 15.2 The rule

An **unplanned `session_closed`** is a `session_closed` event outside every drop-to-rejoin interval
of the same client and before that client's teardown (its first `quit_requested` or `finish` event after its last drop interval). In every cell
(`u0`, `u1`, `u2`, `u3`, `cal`):

- An unplanned `session_closed` is **FAIL** (8.2: a non-dropped client disturbed).
- It is **INVALID** instead when the client's own TestLab events file shows a **client-side cause**.
  A client-side cause is both of these:
  - (a) **No server-initiated close reason.** The `cause` of the `session_closed` event (Netcode
    `DisconnectCause`) is not `Kicked`, `ServerDisconnect` or `PeerClosed`. An absent `cause`
    counts as none.
  - (b) **Process exit or crash.** In the same events file, after the close and with no
    `reconnected` or `in_world` event between, there is an `error` event, or a `finish` event whose
    outcome is not `completed` or `left` (`error`, `aborted`, `destroyed`, `quit`, or no outcome), or the file ends
    with no `finish` event (a crash).
- INVALID still outranks FAIL when both hold in one cell.

### 15.3 Unplanned `reconnect_attempt`

Netcode reconnects after every non-local close, so an unplanned `session_closed` is normally
followed by a `reconnect_attempt`. If that attempt were judged alone it would be INVALID ("the
control reconnects on its own") and INVALID would outrank every FAIL of this rule, which would make
the rule dead. Therefore an unplanned `reconnect_attempt` that follows an unplanned
`session_closed` of the same client, with no `reconnected` event (or `in_world` of a relaunched process) between, is **judged with that
close** (FAIL or INVALID by 15.2). Any other unplanned `reconnect_attempt` stays INVALID: it is the
case "the control reconnects on its own" of 6.1 and 8.2.

### 15.4 Implementation

The r3 churnjudge Unity adapter (`backend/loadtest/churnjudge`, command `churnjudge-unity`)
implements this rule. Its judgement JSON gains `observer_unplanned_session_closed_client_side`,
`observer_unplanned_session_closed_fail`, `observer_unplanned_reconnect_attempt_after_close` and
`unplanned_session_closes` (per close: user, events file, line, cause, reason, client_side, exit
evidence). Tests cover a close without a client-side cause (FAIL) and one with it (INVALID). This
amendment changes no bound, no expected value and no measured value.
