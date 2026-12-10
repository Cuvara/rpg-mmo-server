# Internet smoke A5/A6: rendered clients against the AWS cloud stack (2026-12-10)

**Result: A5 PASS. A6 replication PASS. A6 player-cast combat FAIL on the shipped config** (rpg-mmo-server#550); it passes only with a labelled workaround.

Source: the task lead's evidence bundle (`.testlab-runs/a5a6/EVIDENCE.md` on the owner PC). All numbers below come from files under `.testlab-runs/a5a6/`; run ids are directories under `runs/`. Expected values were written before the runs in `RECORD.md`.

## 1. Object measured

- Stack: AWS VM 16.178.84.194 (ap-southeast-2), `~/rpg-mmo-server` at develop `eea53a7`.
  - Gateway TLS on :8000; Nakama https on :7350; `GAMESERVER_SEALED=require`; no `TRANSPORT_KEY`.
  - SGL 0.10.0; map_01 game server at 60 Hz critical / 15 Hz world.
  - No configuration change and no restart was made for these runs.
- Client: rendered testlab Windows player, built from IndieRPGMMOAdventure `dd3fe64` (branch `feat/buildconfig/cloud-test-sgl-id`, develop plus the cloud-test SGL pin). Unity 6000.6.7f1, define `CUVARA_TESTLAB`, Netcode `v0.53.0`, Shared.GameLogic `sgl-v0.10.0`, boot scene `MultiplayerCombatTest`. Provenance: `builds/testlab/testlab-build.json`.
- Client flags: [RUNBOOK-CLOUD-VM.md](../../deploy/docs/RUNBOOK-CLOUD-VM.md) section 13 (`-cuvara-nakama-scheme https -cuvara-nakama-tls-cert <crt> -cuvara-gateway-tls 1 -cuvara-gateway-tls-cert <crt> -cuvara-sealed 1`), plus the section 7 host, port and map flags and `-cuvara-status-url http://16.178.84.194:9101/status`. The Nakama server key was passed through the environment only.
- Driver: `remote_driver.py`. Testlab has no remote-backend mode, so the driver reuses testlab's plan, launch and control pieces. Scenarios: A5 = 4 axis moves + circle; A6R = S06 schedules for 2 clients; A6C = S04 cast schedules for 2 clients.
- Host: owner PC in Vietnam (i5-14600KF), shared with other agents' processes. Client frame p99 was 2.2-3.7 ms in every run.

## 2. RTT from the PC

ICMP is blocked, so these are TCP connects: 20 per port per run, recorded in each `run.json`.

| Run | gateway :8000 min / p50 / max ms | Nakama :7350 min / p50 / max ms |
|-----|------|------|
| 20261210T072659Z-A5 | 136.5 / 156.6 / 217.3 | 135.6 / 157.2 / 205.5 |
| 20261210T072943Z-A6R | 136.1 / 156.8 / 165.3 | 136.2 / 157.4 / 164.7 |
| 20261210T073137Z-A6C | 135.4 / 140.0 / 160.9 | 135.2 / 148.9 / 204.1 |
| 20261210T073345Z-A6C-tunnel | 135.6 / 139.8 / 160.6 | 135.8 / 157.0 / 160.3 |

KCP RTT as the client reports it (`summary.json net.rtt_ms`): A5 185 ms; A6R 137/137; A6C 138/137; A6C-tunnel 138/140.

## 3. Cells

| Cell | Run id | Expected | Measured | Verdict |
|------|--------|----------|----------|---------|
| A5 login + TLS gateway + sealed join | 20261210T072659Z-A5 | in_world <= 120 s; server logs a sealed session and the join | in_world after 27.2 s. Client log: Nakama https pinned, gateway TLS pinned, "sealed session established and the server's identity VERIFIED", State InWorld. Server log: `Player f16db13c-... joined` 07:27:45.568Z, `Sealed session established` 07:27:45.771Z | PASS |
| A5 movement accepted | 20261210T072659Z-A5 | the client's own server-side (received) position follows each 4 s move step; processed inputs rise | Received position per step: +x 18.58 u, -x 17.50 u, +y 18.58 u, -y 17.50 u (path 18.6-19.6 u per 4 s); circle path 70.67 u. `gameserver_tick_processed_inputs_total` 177891 -> 178635 (+744) while in world; `invalid_direction` / `stale_tick` rejections +0 | PASS |
| A5 clean leave | 20261210T072659Z-A5 | graceful leave; players_online back to the pre-run value | Server log `Player f16db13c-... left; saving and releasing the entity` 07:28:29.645Z. players_online 0 -> 1 -> 0. Client exit code 0, outcome `completed` | PASS |
| A6 two clients join sealed | 20261210T072943Z-A6R | both in_world; 2 sealed sessions | Both in_world after 6.5 s. Server log: 2 joins, 2 sealed sessions, 2 graceful leaves; players_online max 2, back to 0 | PASS |
| A6 A sees B (replication) | 20261210T072943Z-A6R | each client renders the other; A's rendered B vs B's own server position, p95 <= 0.35 u (testlab remote bound) | Client 0 renders client 1 in 883/883 samples (rendered path 208.38 u); client 1 renders client 0 in 883/883 (207.72 u). Divergence at best lag: c0->c1 lag 100 ms p50 0.061 p95 0.142 max 2.583 u; c1->c0 lag 90 ms p50 0.063 p95 0.150 max 1.331 u | PASS on p95. The max exceeds testlab's 1.0 u bound; the run had 3 player respawns (`player_respawns` 69 -> 72), and the script does not exclude teleports |
| A6 combat hit registers (S04 path, content over the documented http status URL) | 20261210T073137Z-A6C | at least 1 enemy damaged or killed by player casts | 55 casts per client recorded, but the client log shows `[Content] Insecure connection not allowed` and `cast key ignored: the content has no projectile ability`. Server: every `ability_*` rejection reason +0; `entity_killed` +4, all players (`player_respawns` 72 -> 76); clients saw 0 enemy removals | **FAIL**: rpg-mmo-server#550 |
| A6 combat, content workaround (labelled, not the shipped config) | 20261210T073345Z-A6C-tunnel | same as above | Content fetched via an SSH tunnel to `http://127.0.0.1:19101` (Unity allows localhost HTTP); gameplay still over the internet. Server: `entity_killed` 76 -> 136 (+60, of which +4 are players per `player_respawns` 76 -> 80, so ~56 enemies); `ability_on_cooldown` +53 (casts every 0.6 s, faster than the cooldown, as expected). Each client saw 56 `entity_removed` | PASS (workaround only) |

Enemy-to-player hits registered in every run: `attack_kills` and `player_respawns` rose by 2-4 per run. That is server-side combat, but it is not the player-cast path A6 asks about.

## 4. Snapshot delivery (clients, `summary.json`)

| Run | client | snapshots | max snapshot gap ms | prediction snaps | max correction u |
|-----|--------|-----------|---------------------|------------------|------------------|
| A5 | 0 | 648 | 98.3 | 2 | 7.84 |
| A6R | 0 / 1 | 753 / 726 | 72.5 / 72.7 | 2 / 1 | 2.97 / 13.60 |
| A6C | 0 / 1 | 680 / 650 | 72.2 / 73.9 | 2 / 2 | 2.90 / 2.58 |
| A6C-tunnel | 0 / 1 | 679 / 651 | 72.5 / 75.4 | 2 / 2 | 3.44 / 3.58 |

Expected snapshot period 66.7 ms (15 Hz world). Every max gap stayed under the 250 ms testlab bound. Prediction snaps line up with server player respawns (enemies killed the test players); this was not checked per snap.

## 5. Server side (VM)

- `/status` polled at 1 Hz from the PC: 0 errors. `achieved_tick_hz` 59.97-60.03 in every run. `sealed_required` true; `handshakes_rejected` unchanged at 6.
- Server log (`server-session-log.txt`, filtered on the 7 test user ids): 7 joined, 7 sealed sessions, 7 graceful `left`, 0 `disconnected` (no ungraceful drops).
- After the runs: `players_online` 0. `./stack.sh health`: nakama OK (https), gateway OK, game server OK, redis OK, registry OK (gs-dotnet-map_01 serves map_01).

## 6. Screenshots

`runs/<run>/client-N/shots/` holds scheduled shots at the plan times plus anomaly shots. Example: `runs/20261210T072943Z-A6R/client-0/shots/c0-019961-t25.0.png`, whose overlay reads "TESTLAB A6R c0 phase running t 25.0/45s ... rtt 139ms ents 122". The HUD level and mana show "-" because content did not load (same root cause as the FAIL).

## 7. Limitations

- No same-path control arm: no LAN baseline was run against this stack. Verdicts use the absolute testlab bounds.
- The A6 divergence script is this task's own (`convergence.py`), not testlab's `cross_client_convergence`. It picks one lag per pair and does not exclude respawn teleports.
- RTT is TCP connect time (one SYN/ACK), not ICMP.
- Unity Library was reimported by 6000.6.9f1 and then 6000.6.7f1 during the build attempts (untracked).
- Build-host finding: on this hybrid CPU, Unity's BelowNormal-priority IL post-processor (ILPP runner) and compiler server starved while other agents loaded the host. Raising them to Normal made the build complete (7 min versus no progress).
- Raw run directories live on the owner PC, not in the repo.
