# Internet smoke A5/A6: rendered clients against the AWS cloud stack (2026-12-10)

**Result, first runs (history): A5 PASS. A6 replication PASS. A6 player-cast combat FAIL on the shipped config** (rpg-mmo-server#550); it passed only with a labelled workaround.

**Result after the #550 fix (section 8): A5-tls PASS. A6R-tls PASS. A6C-tls PASS on the shipped config, with client content and status over HTTPS and no tunnel.** The fix is the TLS content site `https://content.16-178-84-194.sslip.io` ([RUNBOOK-CLOUD-VM.md](../../deploy/docs/RUNBOOK-CLOUD-VM.md) section 13). Sections 1-7 below are the original runs and stay as history.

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

## 8. Rerun on the shipped config after the #550 fix (2026-12-10)

What changed since sections 1-7:

- Client content and status now go over HTTPS: `https://content.16-178-84-194.sslip.io/content` and `/status` (Let's Encrypt certificate, valid; `curl` reports `ssl_verify_result` 0). `/metrics` on that name returns 404.
- The public `http://16.178.84.194:9101` port is closed: security group rule `sgr-0d08fa5fb2a5d0048` was revoked. The old client flag `-cuvara-status-url http://16.178.84.194:9101/status` no longer works (the connection does not open; `curl` returns code 000).
- Client flags for these runs: the section 1 set, with `-cuvara-status-url https://content.16-178-84-194.sslip.io/status -cuvara-content-url https://content.16-178-84-194.sslip.io/content`. The same player build was reused (no rebuild).
- Driver: `remote_driver_tls.py`, a copy of `remote_driver.py` with the status URL, the content URL flag and the metrics URL changed. The harness (not the player) scrapes `/metrics` through its own SSH tunnel `127.0.0.1:19101 -> VM 127.0.0.1:9101`. Each `run.json` records `client_content_status_transport` = https, no tunnel, and the two URLs. The tunnel was stopped after the runs.
- Expected values were written into `RECORD.md` before the runs. Same control as before: none on the same path; the absolute testlab bounds apply.

### 8.1 Cells

| Cell | Run id | Expected | Measured | Verdict |
|------|--------|----------|----------|---------|
| A6 combat, shipped config, content over HTTPS | 20261210T075412Z-A6C-tls | no `Insecure connection not allowed` and no `cast key ignored` in the client logs; at least 1 enemy killed by player casts (`entity_killed` delta minus `player_respawns` delta > 0); clients see `entity_removed` > 0 | Client logs: `Insecure connection not allowed` 0 and `cast key ignored` 0 in both clients; the log shows `projectile prediction on`. Both clients in_world (driver `join_s` 36.0 s). `casts_read` 55 on client 0. Server: `entity_killed` 136 -> 196 (+60); `player_respawns` 80 -> 84 (+4 players), so 56 enemies; `ability_on_cooldown` 53 -> 106 (+53, casts every 0.6 s are faster than the cooldown). Clients saw 57 and 57 `entity_removed` events. Server log: 2 joins, 2 sealed sessions, 2 graceful `left` | PASS (#550 fixed) |
| A5 login + TLS gateway + sealed join, content over HTTPS | 20261210T075635Z-A5-tls | in_world <= 120 s; sealed join; movement accepted; clean leave | in_world after 6.6 s. Client log: "sealed session established and the server's identity VERIFIED". Server log: `Player bed6534f-... joined` 07:57:00.784Z, `Sealed session established` 07:57:00.944Z. Received position per step: +x 18.92 u, -x 18.17 u, +y 18.92 u, -y 17.83 u (path 18.9-19.9 u per 4 s); circle path 71.75 u. `gameserver_tick_processed_inputs_total` 185292 -> 186057 (+765); `invalid_direction` and `stale_tick` +0. Server log `Player bed6534f-... left` 07:57:45.244Z; players_online 0 -> 1 -> 0; client exit code 0, outcome `completed` | PASS |
| A6 A sees B (replication), content over HTTPS | 20261210T075800Z-A6R-tls | both in_world; each client renders the other; p95 <= 0.35 u | Both in_world after 7.1 s; 2 sealed sessions, 2 graceful leaves, players_online max 2 then 0. Client 0 renders client 1 in 881 samples: best lag 40 ms, p50 0.060, p95 0.144, max 0.188 u. Client 1 renders client 0 in 879 samples: best lag 160 ms, p50 0.061, p95 0.147, max 1.372 u | PASS on p95. The c1->c0 max exceeds testlab's 1.0 u bound; the run had 3 player respawns (`player_respawns` 85 -> 88) and the script does not exclude teleports (same caveat as the first A6R run) |

### 8.2 Network and delivery

| Run | gateway :8000 min / p50 / max ms | Nakama :7350 min / p50 / max ms | KCP RTT ms (clients) | snapshots | max snapshot gap ms | prediction snaps | max correction u |
|-----|------|------|------|------|------|------|------|
| 20261210T075412Z-A6C-tls | 135.1 / 146.7 / 212.1 | 135.5 / 184.6 / 200.5 | 142 / 187 | 655 / 654 | 93.8 / 72.4 | 2 / 2 | 2.61 / 3.07 |
| 20261210T075635Z-A5-tls | 135.1 / 158.1 / 205.2 | 136.1 / 150.0 / 206.4 | 136 | 655 | 72.2 | 1 | 3.46 |
| 20261210T075800Z-A6R-tls | 135.3 / 143.0 / 191.3 | 134.6 / 139.9 / 200.7 | 137 / 188 | 753 / 728 | 81.8 / 80.4 | 2 / 1 | 4.65 / 5.99 |

Every max snapshot gap stayed under the 250 ms testlab bound (expected period 66.7 ms). `/status` polls over HTTPS: 0 errors in all three runs; `achieved_tick_hz` 59.97-60.03; `handshakes_rejected` unchanged at 6; `sealed_required` true. Client frame p99 2.8-4.2 ms.

### 8.3 Server health after the runs

`./stack.sh health` on the VM (read-only ssh): nakama OK (https), gateway OK, game server OK, redis OK, registry OK (gs-dotnet-map_01 serves map map_01). `players_online` 0. The server log (`server-session-log-tls.txt`) shows 5 joins, 5 sealed sessions and 5 graceful `left` for the five test user ids, and no `disconnected`.

### 8.4 Limits of the rerun

- The tunnel in this rerun serves only the harness metrics scrape. The player never used it: content and status came from the HTTPS site.
- Same limits as section 7: no same-path control arm, TCP-connect RTT, own divergence script that does not exclude respawn teleports.
- The 57 `entity_removed` events per client are what the client logged. The 56-enemy figure comes from the server counters. This run did not reconcile the one-event difference.
- Raw run directories live on the owner PC (`.testlab-runs/a5a6/runs/`), not in the repo.
