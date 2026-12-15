# G6 session lifecycle latency through the gateway — login ramp and login churn on the AWS test stack, separate-host generator, with `docker stats` on every container (2026-12-16)

**Status: RESULTS ARE ADDED BELOW (sections 4-10, written after the runs).** Sections 1-3 were
committed (`4b90335a`, 2026-12-15T21:24:58Z) before any cell ran; the commit order is the proof that the
expected values were written first. Sections 1-3 are unchanged except that expectations that turned out
wrong carry a bracketed **[WRONG: ...]** mark pointing at section 8.
**Verdict (section 7): the G6 auth gate PASSES on this stack in all twelve valid matrix cells** (login ramp
and login churn at 25, 50 and 100 players, two repeats): 1 539 of 1 539 `result="ok"` auth observations at
or under 10 ms (1 538 at or under 5 ms), 0 non-`ok`, server auth p99 3.67-4.91 ms against the 100 ms gate.
Go bots with pre-signed tokens, one source address, gateway connection limiter disabled for the cells.

## 1. Claim under test

Gate G6 (`READINESS-GATES.md` G6, from the ADR-7 acceptance table in
`ARCHITECTURE-DECISIONS.md`): **gateway auth p99 `< 100 ms`**. Enter-world and
join-token-to-in-world latency have **no target** and are reported, not judged. Until now no
G6 value was measured: D1, I1 and I3 used `-join direct`, so the gateway and its TLS hop were
never in the path (`READINESS-REVIEW.md` G6 row and section 6.1 item 12; ADR-7 benchmark plan
item 5).

The second question is the shared-service footprint (`TIER-SIZING.md` section 1.4, "UNKNOWN"):
CPU and memory of the gateway, Redis, both Postgres, Nakama, both map servers and the
monitoring stack while players log in and stay in the world. Only their idle memory is
recorded so far.

**Claim:** on the deployed develop build with TLS on the gateway hop, gateway auth p99 for
`result="ok"` stays under 100 ms while 25, 50 and 100 Go bots log in through the gateway
(login ramp) and while they log out and in again through the gateway at a steady rate (login
churn).

Questions:

1. Server-side auth p50 / p95 / p99 (`gateway_auth_duration_seconds{result="ok"}`) per cell, and
   is p99 under 100 ms in every valid cell?
2. Client-side gateway dial, auth, enter-world, join, in-world and login total per cell
   (`result.json` `client.session_lifecycle`), for initial joins and churn rejoins apart.
3. Server-side session setup (`gateway_session_setup_duration_seconds{result="ok"}`) per cell.
4. `docker stats` CPU and memory, median and maximum, of every container of the stack at idle
   and in every cell.

This is **not** a capacity run and quotes no player-count ceiling (ADR-7). The bots are Go
bots with pre-signed JWTs (`-auth presigned`): Nakama login is not on the path (section 3.9).

## 2. Object measured

### 2.1 Target

| | |
|---|---|
| Stack | The AWS test stack VM (2 vCPU, 7776 MiB RAM), manual stack of `backend/deploy/docs/RUNBOOK-CLOUD-VM.md` section 13. Compose project `rpg-mmo-meta`, files `docker-compose.yml`, `docker-compose.override.yml`, `docker-compose.tls.yml`, `docker-compose.override.tls.yml` (read from the gateway's compose labels). The co-tenant stacks `rpg-tc-*` (the CD stack) and `studio-hub-*` share the host; they are listed and sampled, not judged and not touched. The VM's two GitHub runners `cuvara-vm-1` and `cuvara-vm-2` also run on the host. |
| Server build (read on the VM at 21:19-21:23Z on 2026-12-15, not assumed) | VM checkout `882c8a5123e3d315595567bc42e96f98b6f475b3` (merge of PR #604 into develop), clean (`git status --short --untracked-files=no` empty). Deployed by CD run `49645758226` (completed 2026-12-15T21:09Z). Gateway `rpg-mmo/gateway:dev`, image id `sha256:0946174ea9ed5fee4f9275969fbc59f7953bf6e5f3c94d3cd9ce90391f5b6c63`, revision label `882c8a51`. Both map servers `rpg-mmo/gameserver-dotnet:dev`, image id `sha256:c0b10503ee0ae3e4bd3b968b1a13082211c752e52b0ca341d5a7db016ad871dd`, revision label `882c8a51`. The images are built on the VM and have no registry digest; the image id is the digest of record. Other images: Redis `redis:7.4-alpine` (7.4.12, `sha256:7f7d30b7fdd0...`), Postgres meta and game `postgres:16.4-alpine` (`sha256:5660c2cbfea5...`), Nakama `heroiclabs/nakama:3.40.0` (`sha256:92fb184e3271...`), LGTM `grafana/otel-lgtm:0.11.15`, Alloy `grafana/alloy:v1.11.3`. Full ids are stored per run (`containers-*.txt`). |
| Develop at plan time | This branch is `origin/develop` `882c8a51` plus the harness commit `59f5b419` (loadtest only: the `session_lifecycle` histograms and the gateway histogram deltas). No gateway or game-server file differs from the deployed checkout. No server code or image is changed by this task. |
| Gateway settings (read from `docker inspect` and the startup log, 21:19Z) | TLS on: `GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY` set, log `"gateway listening" ... "tls":true,"encrypted":true,"authenticated":true`. Self-signed RSA-2048 certificate (`deploy/tls/make-self-signed.sh`), SANs include the VM's public address. `--backend=redis`, `ALLOCATOR=none`, `GAMES` empty (default game only). `GATEWAY_CONN_RATE_PER_MIN=10`, `GATEWAY_CONN_BURST=10` (compose defaults), message limit 60/s per connection, `wire_protocol_version` 3, `min_protocol_version` 0. Container limits 0.5 CPU, 128 MiB. Compose config hash `a857285d174748010d560e53a9f281a82b65a4c97df993932215422ed393b3f8`. |
| Game servers (read from `docker inspect` and `/status`) | `GAMESERVER_SEALED=require` on both, `GAMESERVER_ENEMIES=true` with every `GAMESERVER_ENEMY_*` empty (defaults; `/status` `enemy_ai` `chase=on ... budget=300`), `GAMESERVER_CAPACITY` empty (`/status` `capacity` 100), `sim_world_hz` 15, `sim_critical_hz` 60, `GAMESERVER_DB_MAX_POOL_SIZE=8`, `GAMESERVER_SAVE_CONCURRENCY=4`. `GAMESERVER_PUBLIC_ADDR` is the VM's public address (port 9000 for `map_01`, 9002 for `map_02`): this is the `ServerAddr` the gateway hands out. Container limits 1.0 CPU, 256 MiB each. |
| Prometheus | The `monitoring` profile's LGTM container (`rpg-lgtm`), Prometheus API on the VM loopback port 9090. Job `gateway-container` scrapes `gateway:9102` every 15 s (`up` = 1 at plan time). |
| Generator | The separate EC2 VM `rpg-mmo-loadgen-i1` (c7i-flex.large, same VPC and AZ as the server), started for this run and **stopped, not terminated**, afterwards. Its apt timers are stopped before the first cell and re-enabled before the VM is stopped. |
| Generator binary | `backend/loadtest` built from this worktree at the plan commit (the loadtest code is `59f5b419`'s), `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath ./cmd/loadtest`, `vcs.modified=false`. Commit and sha256 are recorded in section 4 and in every run directory. |
| Network path | **Gateway hop:** TCP + TLS from the generator to the server's public address on port 8000, certificate verified against the stack's own `tls.crt` (`-gateway-tls -gateway-ca tls.crt`; the certificate is public, the key never leaves the VM). The public address is used because the certificate's SANs carry it and not the private one. **Gameplay hop:** KCP/UDP to the `ServerAddr` the gateway returns, which is the public address too. Both stay inside the AWS region (the generator's public address reaches the server's public address through the VPC's internet gateway); this path differs from I1 and churn-546, which dialled the private address directly. The server's security group already admits TCP 8000 and UDP 9000 from anywhere; no rule is added. `/metrics` of the gateway (VM loopback 9102) and the map server (loopback 9101) reach the generator through SSH forwards relayed by the operator workstation, as churn-546 section 4. |
| Secrets | `JWT_SECRET` and `TRANSPORT_KEY` reach the generator only through a mode-0600 environment file piped from the stack's `.env` over SSH, never printed, logged or written into a result, and shredded after the last cell. `JOIN_TOKEN_SECRET` is not sent: in gateway mode the gateway mints the join token. **[WRONG: the bot verifies the join token with that secret for the sealed handshake even in gateway mode; it was added to the same 0600 file after the limiter control, section 4.1 D2 and section 8 row 1.]** No IP address, key path, secret or price is written into this record or the results. |
| VM access | The deploy hold `/var/lib/rpg-deploy-control/deploy-hold` (the repository variable `DEPLOY_HOLD_FILE`; the legacy `/home/gha-runner/deploy-hold` is absent) was taken at 21:21:08Z under task `g6-gateway-leg` with a 75 min expiry and is renewed as needed (both files were absent before). No CD run was in progress (`cd.yml` develop: last run completed 21:09Z). The runners park new jobs while the hold exists, so the cells do not wait for `busy=false`; runner state, host load and CI-user CPU are recorded per cell (churn545 section 4.1 D1-D3). SSH reuses the existing `/32` rule `temp-run-lead-2026-12-15`, not revoked by this task; no rule is added. |
| Results | `backend/loadtest/results/2026-12-16-g6-gateway-leg-<generator shortsha>/`, one subdirectory per run id, append-only, with a `README.md` holding the `docker stats` summary table and the driver scripts. |

### 2.2 The gateway connection limiter (declared deviation, decided before the run)

The gateway admits `GATEWAY_CONN_RATE_PER_MIN=10` new connections per minute per source
address, with a burst of `GATEWAY_CONN_BURST=10`, checked right after `Accept` and before any
TLS or auth work (`gateway/server/server.go` `WithConnRateLimit`). Every bot comes from the one
generator address, so a 25-100 player ramp or a churn of one login every 0.75-3 s would read
the limiter, not auth: the 11th connection in a minute is closed before `MsgAuth`.

Handling:

1. **Limiter control cell `g6-lim-p25`** first, at the deployed default: 25 bots, ramp 10/s. It
   shows the limiter refusing and is the "before" state of the gateway configuration. It is not
   part of the G6 verdict.
2. Then the gateway alone is recreated with **`GATEWAY_CONN_RATE_PER_MIN=0`** (0 disables the
   limiter, `gateway/cmd/gateway/main.go`), from the same image and the same compose files, by
   a process-environment override with no file change:
   `GATEWAY_CONN_RATE_PER_MIN=0 docker compose -p rpg-mmo-meta <the four files> --env-file .env --profile realtime up -d --no-deps --no-build gateway`.
   Nothing else is recreated (`--no-deps`; every other container's id and `StartedAt` are
   recorded before and after). Evidence of the change: the container env, the startup log line
   `"conn_rate_per_min":0` and `"conn_limit":false`, and a new compose config hash.
3. Every G6 cell runs on that gateway. The message limit (60/s per connection) is unchanged:
   a bot sends two gateway messages per login.
4. After the last cell the same command without the override restores the default. Evidence of
   the restore: env `GATEWAY_CONN_RATE_PER_MIN=10`, the startup log `"conn_rate_per_min":10`,
   `"conn_limit":true`, the compose config hash equal to `a857285d...` above, the same image id,
   and `./stack.sh health` OK.

The disabled limiter takes one check out of the accept path (one map lookup per accepted
connection), so the cells can only read auth lower than a gateway with the limiter on would,
by that lookup. The limiter runs before `MsgAuth` is received, so it is outside the
`gateway_auth_duration_seconds` interval in both configurations.

Recreating the gateway restarts it: the cells measure a gateway process a few minutes old, with
its Redis connection pool warm after the control cells.

### 2.3 Generator invocation (common part)

```
loadtest -join gateway -gateway-addr <server public address>:8000 -gateway-tls -gateway-ca tls.crt \
  -sealed -encoding proto -movement cluster -players <N> -ramp 10 -tick-rate 15 \
  -warmup 30s -duration <D> -baseline-entities 300 -map-id map_01 \
  -gateway-metrics http://127.0.0.1:9102/metrics -gameserver-metrics http://127.0.0.1:9101/metrics \
  -run-id <run id> -label <label> -json <run dir>/result.json [churn flags]
```

`-auth presigned` (default) and `-hold-gateway` (default true: every bot keeps its gateway
socket open, as a real client does). Churn cells add
`-churn-mode graceful -churn-interval <I> -churn-offline 5s -churn-hold 30s`. The graceful
mode is chosen because a rejoin then always needs a new login (the old entity is released at
once), and because an abrupt hold would keep the left entity counted against the registry's
`capacity` 100 at 100 players, which would read capacity refusals, not auth. The exact command
is stored next to each run with the address masked.

### 2.4 How each quantity is read

| Quantity | Instrument |
|---|---|
| Server-side auth latency | `gateway_auth_duration_seconds{result="ok"}` (`MsgAuth` received to `MsgAuthResp` enqueued; buckets 1, 5, 10, 25, 50, 100, 250 ms, ...). (a) **Primary:** `/metrics` bucket deltas, before the ramp to after the teardown, computed by the loadtest (`server.gateway_lifecycle.auth`, `histogram_quantile` semantics) and repeated from the raw `gateway-metrics-{before,after}.txt` that the server arm stores. (b) **Cross-check:** Prometheus on `rpg-lgtm`, `histogram_quantile(q, sum by (le) (increase(gateway_auth_duration_seconds_bucket{result="ok"}[<cell window>])))` evaluated at the cell end, q = 0.5, 0.95, 0.99, with the 15 s scrape interval **[WRONG: a window opened at the generator start misses the ramp in most ramp cells; re-evaluated after the session over [start - 30 s, end + 30 s], section 4.1 D4 and section 8 row 2]** (an estimate with extrapolation; the delta is the reading of record). |
| Gate decision | 100 ms is a bucket edge (`le="0.1"`), so the gate is decided exactly from counts, without interpolation: **p99 < 100 ms if and only if at least 99 % of the cell's `result="ok"` observations fall in `le="0.1"`** (bucket delta). The interpolated p99 is reported beside it. |
| Server-side session setup | `gateway_session_setup_duration_seconds{result="ok"}` (`MsgAuth` received to the first `MsgEnterWorldResp`, including client think time and the registry wait), same two readings. No target. |
| Other auth results | The deltas of every non-`ok` label of both histograms, `gateway_auth_total`, `gateway_enter_world_total`, `gateway_rate_limited_total{reason}` and `gateway_connections_active`, before and after. |
| Client-side lifecycle | `result.json` `client.session_lifecycle.initial` and `.rejoin`: `gateway_dial` (TCP + TLS handshake), `auth`, `enter_world`, `join` (KCP dial to `MsgJoinTokenResp` OK), `in_world` (join token sent to the first snapshot holding the own entity, including the sealed handshake), `login_total`; count, p50, p95, p99, max, `failures_by_phase` (`backend/loadtest/README.md`, "What it measures"). Client quantiles are nearest-rank over exact samples and need not equal the server's bucket estimates. |
| Footprint | `docker stats --no-stream` of **every running container on the host** (name, CPU %, memory usage / limit) in a loop with a 3 s pause, from 20 s before the generator starts to the end of the cell; summarised per container as CPU % median and max (100 % = one core, the `docker stats` convention) and memory MiB median and max, with the configured CPU and memory limit (`docker inspect`). Judged: `rpg-gateway`, `rpg-redis`, `rpg-postgres`, `rpg-postgres-game`, `rpg-nakama`, `rpg-gameserver`, `rpg-gameserver-map02` and the monitoring containers (`rpg-lgtm`, `rpg-alloy`, `rpg-alertmanager`, `rpg-node-exporter`, `rpg-redis-exporter`, `rpg-postgres-exporter-meta`, `rpg-postgres-exporter-game`, `rpg-docker-proxy`). Listed but not judged: `rpg-tc-*`, `studio-hub-*`. The CI runners' jobs run under a rootless dockerd that `docker stats` does not see; host `vmstat 1` and a 5 s CPU sum of the runner user's processes cover them. |
| Game-server state | `/status` 1 Hz (`players_online`, `connections`, `entities`, `enemies_alive`, `current_tick`), `/metrics` before and after (base-tick histogram for a host reading, not a capacity). |
| Validity | Container id, image id, `StartedAt` and `RestartCount` of every `rpg-*` container before and after each cell; gateway env and config hash before and after; deploy hold content and runner `busy` before and after; `rpg-mmo-server` CD runs in the window (`gh run list`); generator `journalctl` for `systemd-networkd` and the apt units in the window; generator `vmstat 1`; server `vmstat 1`; co-tenant container list before and after. |

## 3. Expected values (written before the run)

Sources: the gateway code (`gateway/metrics/metrics.go`, `gateway/server`), the loadtest README,
I1 (`2026-12-10-load-i1.md`, idle and loaded footprint), churn-546 and graceful-544 (VPC join
and rejoin latency, direct mode: rejoin attempt to join OK p99 3.9-5.7 ms), the RUNBOOK
monitoring baseline (A7) and `TIER-SIZING.md` section 1.4, and the facts read on the VM (2.1).

### 3.1 Cells and run ids

Run id `g6-<cell>-p<N>-r<n>-<UTC stamp>`, the stamp being the driver start in UTC
(`YYYYMMDDTHHMMSSZ`); the real generator start and end are stored per run.

| Cell | Run ids | Players | Load shape | Duration | Auth samples per run |
|---|---|---|---|---|---|
| Idle | `g6-idle-p0-r1-*` | 0 | no generator; `docker stats` only, before the first cell | 120 s | 0 |
| Limiter control | `g6-lim-p25-r1-*` | 25 | ramp 10/s at the **default** limiter; not part of the verdict | warmup 5 s, 30 s | about 10 |
| Small-N control | `g6-ctl-p5-r1-*`, `g6-ctl-p5-r2-*` | 5 | ramp 10/s, steady | warmup 30 s, 120 s | 5 |
| Login ramp | `g6-ramp-p{25,50,100}-r{1,2}-*` | 25, 50, 100 | all bots log in through the gateway at 10/s (100 bots in 10 s), then stay for the steady window | warmup 30 s, 120 s | N |
| Login churn | `g6-churn-p{25,50,100}-r{1,2}-*` | 25, 50, 100 | ramp 10/s, then graceful churn with a fleet-wide interval of 3 s, 1.5 s and 0.75 s (each bot about every 75 s, the same per-bot rate at every size), 5 s offline, every rejoin through the gateway | warmup 30 s, 180 s | N + about 60, 120, 240 |

Order: idle, limiter control, (gateway reconfigured, 2.2), control r1, then ramp 25, churn 25,
ramp 50, churn 50, ramp 100, churn 100 (r1), the same six again (r2), control r2, then the
gateway restored. The controls bracket the matrix in time. The game server is not restarted
between cells; a cell starts only when `/status` reads `players_online` 0 and `connections` 0
and the gateway `gateway_connections_active` reads 0.

Why these durations: the 16 cells (about 1 h 20 min with the per-cell checks) must finish in one
session under one renewed hold, and the hold parks the shared CI runners for its whole length
(churn545 follow-up 4: a parked job starts about every 35 min). The quantity under test is a
per-login latency, so the sample count comes from the logins, not from the length of the
steady window: 120 s steady is enough to read the held-connection footprint, and 180 s of churn
gives 60-240 rejoin logins per run. At 25 players a ramp run has only 25 auth samples, so its
p99 is close to its maximum; the churn runs and the two repeats carry the larger samples.

### 3.2 Expected latency per cell (both repeats)

Basis: server-side auth is a JWT HS256 check (tens of microseconds) plus the session
create in Redis on the same Docker network (sub-millisecond round trips), with no Nakama call.
The gateway runs under a 0.5 CPU quota on a 2-vCPU host shared with the CD stack, StudioHub and
parked CI jobs; CFS throttling can add tens of milliseconds to a tail when a ramp of TLS
handshakes (RSA-2048 signatures) lands in the same 100 ms period. The VPC round trip through the
public addresses is expected at 0.5-1.5 ms. Bucket edges are 1, 5, 10, 25, 50, 100 ms, so
server quantiles are interpolated inside those intervals.

| Quantity | 5 (control) | 25 | 50 | 100 | Why |
|---|---|---|---|---|---|
| Server auth p50 (ms) | <= 2 | <= 2 | <= 2 | <= 3 | JWT + one Redis session write |
| Server auth p95 (ms) | <= 5 | <= 5 | <= 5 | <= 10 | Redis and scheduler tail |
| **Server auth p99 (ms)** | **<= 10** | **<= 10** | **<= 10** | **<= 25** | at 100 the ramp puts about 10 handshakes per second on a 0.5-CPU quota |
| Share of `ok` auth in `le="0.1"` | 100 % | 100 % | 100 % | >= 99 % | the gate (2.4) |
| Client auth p50 / p99 (ms) | <= 3 / 15 | <= 3 / 15 | <= 3 / 15 | <= 4 / 30 | server time plus one VPC round trip |
| Client gateway dial p50 / p99 (ms) | <= 6 / 30 | <= 6 / 30 | <= 6 / 30 | <= 8 / 50 | TCP + TLS 1.3 full handshake, about 2 round trips plus one RSA-2048 signature on the quota |
| Client enter-world p50 / p99 (ms) | <= 3 / 15 | <= 3 / 15 | <= 3 / 15 | <= 4 / 30 | registry lookup in Redis and a join-token signature |
| Server session setup p50 / p99 (ms) | <= 5 / 25 | <= 5 / 25 | <= 5 / 25 | <= 8 / 50 | auth + one round trip + enter-world handling; no target |
| Client join p50 / p99 (ms) | <= 10 / 50 | <= 10 / 50 | <= 10 / 80 | <= 15 / 100 | KCP dial and the join-token check, which loads the player state from Postgres; VPC direct joins read 3.9-5.7 ms p99 (churn-546), the ramp adds concurrent joins on the tick thread; no target |
| Client in-world p50 / p99 (ms) **[WRONG for the p50 lower bound, section 8 row 3]** | 40-120 / <= 200 | 40-120 / <= 200 | 40-120 / <= 200 | 40-130 / <= 250 | sealed handshake (1-2 round trips) plus the wait for the next snapshot holding the own entity (15 Hz, 66.7 ms period); no target |
| Client login total p50 / p99 (ms) **[WRONG for the p50 range, section 8 row 3]** | 60-150 / <= 300 | 60-150 / <= 300 | 60-150 / <= 300 | 60-160 / <= 350 | sum of the above; no target |
| Login failures (`failures_by_phase`, sum) | 0 | 0 | 0 | 0 | limiter off, capacity 100 not exceeded |
| Non-`ok` auth and session-setup observations | 0 | 0 | 0 | 0 | valid pre-signed tokens, one game |
| `gateway_rate_limited_total` delta | 0 | 0 | 0 | 0 | limiter off; `reason="message"` stays 0 (2 messages per login) |

Churn cells: the same rows apply to the rejoin arm (`client.session_lifecycle.rejoin`) at the
same N. The churn adds 0.33 / 0.67 / 1.33 logins per second; I expect **no difference above
the bucket resolution** between a ramp cell and the churn cell of the same N for the server
auth quantiles, and the rejoin arm's client figures within 2 ms (p50) of the initial arm **[WRONG: rejoin in-world p50 is 57.6-58.5 ms against 20.3-47.2 ms initial, and rejoin join p50 is 1.7-1.8 ms against 5.3-5.8 ms; section 8 row 4]**. Churn
rejoins: every drop rejoined (`churn.rejoins_succeeded` = drops, 0 aborted, 0
`rejoin_gateway` failures).

Limiter control (`g6-lim-p25`): **10 bots admitted, 15 refused** (burst 10, then 1 token per
6 s; the 25 connections arrive within 2.5 s), `gateway_rate_limited_total{reason="connection"}`
+15 (+/- 1 for a token refilled during the ramp), the 15 refusals counted by the loadtest at
the gateway phase, and auth observations only for the admitted 10.

### 3.3 Expected footprint (`docker stats`, CPU % of one core, memory MiB)

| Container | Limit | Idle (CPU median / memory) | Loaded, any cell (CPU median / max; memory max) | Why |
|---|---|---|---|---|
| `rpg-gateway` | 0.5 CPU, 128 MiB | <= 0.5 % / 10-15 MiB **[WRONG: 9.6 MiB, section 8 row 5]** | median <= 3 %, max <= 50 % (the quota) in a ramp; memory <= 30 MiB at 100 | I1 and A7 idle 11-13 MiB; 100 held TLS connections add some tens of KiB each plus goroutines; work only at login |
| `rpg-redis` | 0.5 CPU, 256 MiB | <= 1 % / 5-10 MiB **[WRONG: 10.5 MiB, section 8 row 5]** | median <= 2 %, max <= 10 %; memory <= 15 MiB | a few commands per login plus the registry heartbeat |
| `rpg-postgres-game` | 1.0 CPU, 512 MiB | <= 1 % / 40-60 MiB **[WRONG: 21.2 MiB, section 8 row 5]** | median <= 5 %, max <= 30 %; memory <= 80 MiB | a state load per join and a save per graceful leave and teardown |
| `rpg-postgres` (meta) | 1.0 CPU, 512 MiB | <= 1 % / 40-50 MiB **[WRONG: 17.7 MiB, section 8 row 5]** | unchanged from idle (+/- 2 % CPU, +/- 5 MiB) | not on the path (pre-signed JWT) |
| `rpg-nakama` | 1.0 CPU, 1 GiB | <= 2 % / 25-60 MiB **[WRONG: 19.2 MiB, section 8 row 5]** | unchanged from idle (+/- 2 % CPU, +/- 10 MiB) | not on the path |
| `rpg-gameserver` (`map_01`) | 1.0 CPU, 256 MiB | about 1 % / 20-120 MiB | CPU median about 8 / 15 / 34 % at 25 / 50 / 100, max <= 75 %; memory max <= 160 MiB | I1 section 5.2 on the same container shape and enemy mix; the container is 10 min old at plan time, so its idle memory starts low and grows |
| `rpg-gameserver-map02` | 1.0 CPU, 256 MiB | about 1 % / 20-120 MiB | unchanged from idle **[WRONG for memory: 28.2 to 34.9 MiB over the session with no player, section 8 row 6]** | no player is sent to `map_02` |
| Monitoring (8 containers) | 2.8 CPU, 2752 MiB summed | lgtm 340-500 MiB, alloy 75-95 MiB **[WRONG for alloy: 71.1 MiB, section 8 row 5]**, the rest <= 25 MiB each; CPU summed median <= 5 % | unchanged from idle (+/- 5 % CPU, +/- 10 % memory), lgtm CPU may rise by a few % from the extra series | A7 baseline, I1 section 5.3 |

No container reaches its memory limit or is OOM-killed, and no container restarts.

### 3.4 Control arms

- **Idle** (`g6-idle-p0-r1`): the footprint baseline for every container, with no client of
  ours. Every loaded figure in 3.3 is read against it.
- **Small-N control** (`g6-ctl-p5-r1`, `-r2`): 5 bots through the same gateway path, before and
  after the matrix. Its auth figures are the floor of the path (no concurrency); a loaded cell
  whose p99 equals the control's says load does not move auth. Its two repeats bracket the
  matrix in time, so a drift of the host over the session shows as a control difference.
- **Limiter control** (`g6-lim-p25-r1`): shows the default limiter in force before the change
  (2.2) and that the change was needed.

### 3.5 Absolute bounds

- **Gateway auth p99 `< 100 ms`** for `result="ok"` (the G6 gate; decided as in 2.4).
- Container limits as in 3.3. A container at its memory limit, OOM-killed or restarted is
  reported as a footprint failure of that cell.
- Generator below **70 %** median CPU (`vmstat 1`), the I1 validity rule.
- Tick budget 16.67 ms and snapshot period 66.67 ms from `/status`; base-tick p99 is recorded
  per cell as a host reading, not a capacity (ADR-7).

### 3.6 INVALID rules (excluded, not failed, rerun once as `r3`)

A cell is INVALID when:

1. a map server or the gateway restarted inside the cell (`StartedAt` or `RestartCount` differ
   before and after; the gateway recreation of 2.2 happens between cells, never inside one);
2. a deploy touched the stack inside the cell: any image id change, a CD run in the window that
   was not skipped by the hold, or a `stack.sh up`;
3. the generator's network restarted inside the cell (`systemd-networkd` restart or an apt run
   in the window), or the generator or a metrics tunnel died;
4. a CI job did real work on the VM runners inside the cell (host `vmstat` and the runner-user
   CPU show sustained load beyond a job start; jobs parked by the hold do no work and do not
   invalidate, churn545 D2);
5. `players_online` or `connections` was not 0, or `gateway_connections_active` was not 0, at
   the start; or the loadtest's own validity check reads INVALID (a dirty server or a raw
   received ratio above 1.05);
6. `gateway_rate_limited_total{reason="connection"}` moved in a cell after the limiter was
   disabled (the configuration did not apply);
7. the generator ran at or above 70 % median CPU.

The loadtest's DEGRADED verdict is a gameplay verdict (bandwidth and tick thresholds; I1 read
bandwidth above 50 KB/s at 100 players on this enemy mix) and does **not** make a G6 cell
invalid; it is recorded.

An INVALID cell is kept as raw evidence and excluded from the verdict.

### 3.7 Verdict rule

- **Cell PASS:** valid, at least 99 % of the cell's `result="ok"` auth observations in
  `le="0.1"`, and no login failure attributable to auth.
- **Cell FAIL:** valid and under 99 % in `le="0.1"`. That is a result: an issue is filed in
  `Cuvara/rpg-mmo-server` through `gh` with the run ids, the quantiles and the bucket deltas,
  and no gateway code is changed in this task.
- **G6 auth gate on this stack:** **PASS** if all twelve valid matrix cells (ramp and churn at
  25, 50, 100, two repeats) PASS; **FAIL** if any valid cell fails; **NOT DECIDED** if a cell
  stays INVALID after its rerun. The controls are not part of it.
- Session setup, join and in-world have no target: they are reported, never judged.
- The footprint is reported against the expectations of 3.3 and the limits; it has no gate.

### 3.8 Wrong expectations

An expectation in 3.2-3.3 that the results contradict is marked **[WRONG: ...]** in place and
explained in section 8; nothing above is rewritten after the runs.

### 3.9 What this record does not cover (decided in advance)

- **Nakama login** (`-auth nakama`): the bots use pre-signed tokens, the same HS256 token
  Nakama's `gateway_token` RPC mints (`backend/loadtest/README.md`, "Why pre-signed JWTs are
  the default"). Nakama's own login latency and footprint under login load are not measured.
- A gateway with the connection limiter on at these sizes (it refuses, 2.2), many source
  addresses, or a WAN path. Every bot shares one source address and one in-region path.
- The Unity client's login path; the Agones allocator (`ALLOCATOR=none`); a second game
  (`gid`); dungeon maps; map transfer.
- More than 100 players: the registry advertises `capacity` 100 and refuses allocation past it.
- Capacity. No player-count ceiling is claimed; tick and footprint figures are readings on a
  shared host (ADR-7).

---

*Everything below was written after the runs. Every number is read from the raw files in
`backend/loadtest/results/2026-12-16-g6-gateway-leg-4b90335/` (`bash summarize.sh` there prints the
per-run figures; its output is stored as `summary.txt`). Where a statement comes from the operator's
notes and is not in those files, the text says so.*

## 4. How the cells ran (written after the runs)

| | |
|---|---|
| When | 2026-12-15 (UTC). Deploy hold taken 21:21:08Z. Plan committed 21:24:58Z (`4b90335a`). Generator VM started 21:25Z. Idle cell 21:30:23-21:33:18Z. Limiter control 21:33:52-21:34:32Z (generator). Gateway recreated with the limiter off 21:36:21Z. Timed cells 21:36:57Z (control r1 generator start) to 22:42:38Z (control r2 generator end), back to back. Gateway restored 22:43:58Z. Hold cleared 22:45:41Z. Generator VM stopped 22:46Z. |
| Order | As planned (3.1): idle, limiter control, control r1, ramp 25, churn 25, ramp 50, churn 50, ramp 100, churn 100 (r1), the same six (r2), control r2. No cell was rerun. |
| Run id stamp | The driver start, 29-31 s before the generator start in every generator cell (readiness check, 20 s of samplers before the generator). The real generator start and end are in `generator-{start,end}-utc.txt` per run. |
| Server under test | Unchanged from 2.1 for the whole session apart from the two declared gateway recreations (2.2): VM checkout `882c8a51`, clean, in every `server-checkout.txt`; both map servers on image `sha256:c0b10503...`, `StartedAt` 21:09:29Z (before the session), `restarts=0`, in every `containers-{before,after}.txt`, and `rpg-gameserver` was **not** restarted between cells (3.1). Every `rpg-*` container is identical before and after each run (`containers-*.txt`, `diff` empty in all 16 runs), and no container was OOM-killed. The gateway image stayed `sha256:0946174e...`; only its limiter env and container changed at 21:36:21Z and 22:43:58Z (`gateway-limiter-change/`). |
| Gateway configuration per run | `gateway-conf-{before,after}.txt`: `GATEWAY_CONN_RATE_PER_MIN=10` in `g6-idle-*` and `g6-lim-*` (compose hash `a857285d...`); `GATEWAY_CONN_RATE_PER_MIN=0` with compose hash `02f42cb6...` and startup log `"conn_rate_per_min":0` / `"conn_limit":false` in every `g6-ctl-*`, `g6-ramp-*` and `g6-churn-*` run. `GATEWAY_CONN_BURST=10`, TLS on (`"tls":true`) throughout. `gateway_rate_limited_total` moved by 0 in every limiter-off run (`gateway-metrics-*.txt`). |
| Map server per run | `status-before.json`: `players_online` 0, `connections` 0, `capacity` 100, `sim_world_hz` 15, `sim_critical_hz` 60, `sealed_required` true, `enemy_ai` `chase=on ... budget=300`; `gateway_connections_active` 0 at every start (`ready.txt`). |
| Generator VM | `rpg-mmo-loadgen-i1` (c7i-flex.large, same VPC and AZ). Apt timers stopped before the idle cell and started again before the VM was stopped (section 10). `generator-journal.txt` (systemd-networkd and apt units over the generator window) holds no entry in any run. CPU busy median 2-19 % (`loadgen-vmstat.log`), far under the 70 % rule. |
| Generator binary | `loadtest` built at `4b90335ae0b86971cf7bc11491ba3a5ec2979756`, `vcs.modified=false`, sha256 `7c4903cc58588ca5f4566e1c05f5350715959ccccbbc559f4d5716528c4d0efe` (`generator-sha256.txt`, identical in every run). |
| Load generator flags | As 2.3, with `-ramp 10` and the per-cell flags of `matrix.sh` (exact commands in `command-loadtest.txt`). Every matrix run joined all its bots: 25/25, 50/50, 100/100 and 5/5, 0 failed, `failures_by_phase` empty, loadtest verdict valid and not DEGRADED in all 14 runs. |
| Metrics path | SSH forwards relayed by the operator workstation (generator `127.0.0.1:9101` and `:9102` to the VM loopback ports of the map server and the gateway), checked by the driver before every generator cell. |
| Secrets | `JWT_SECRET`, `TRANSPORT_KEY` and (from the control r1 on, D2) `JOIN_TOKEN_SECRET` reached the generator in a mode-0600 file piped from the stack's `.env` over SSH, never printed, and shredded after the last cell. `TRANSPORT_KEY` is empty on this stack (the KCP pre-shared key is off; gameplay is protected by the sealed session). |
| Host load | Server host 2 vCPU, shared with `rpg-tc-*`, `studio-hub-*`, the monitoring stack and the two runners. Host CPU busy median 12-28 % per run, max 26-67 % (`server-vmstat.log`). Co-tenant container list identical before and after every run (`cotenants-*.txt`). |
| Runners | `cuvara-vm-1` and `cuvara-vm-2` were `busy=true` before and after every run (`runners-*.txt`): a StudioHub job that started before the hold was running tests on `cuvara-vm-1` until 21:30:08Z (D1), and from then on both runners held jobs parked in the job-started hook (`Runner.Worker`, `bash` and `sleep` only, `ci-procs-*.txt`). |
| CD | No `rpg-mmo-server` workflow run was created or updated inside any run window (`rpg-mmo-server-runs-after.txt`). |
| Results | `backend/loadtest/results/2026-12-16-g6-gateway-leg-4b90335/`, one subdirectory per run id, a `README.md` with the `docker stats` summary table, the driver scripts and `summarize.sh`. |

### 4.1 Deviations from sections 2-3

| # | Planned | Done | Why |
|---|---|---|---|
| D1 | The idle cell right after the generator was ready | The idle cell started at 21:30:23Z, after the StudioHub job on `cuvara-vm-1` (started about 26 min before the hold, running `vitest` at 100-120 % of a core) ended at 21:30:08Z | rule 3.6 item 4: that job was doing real work on the measured host; jobs that started after the hold sat in the hook and did none |
| D2 | `JOIN_TOKEN_SECRET` not sent to the generator (2.1) | Added to the 0600 file after the limiter control, before control r1 | The limiter control's 10 admitted bots all failed after the gateway with `join: sealed handshake: read jti: invalid signature` (`result.json` `client.sample_errors`): the loadtest verifies the join token with its own `JoinTokenSecret` to run the sealed handshake (`backend/loadtest/load/player.go` `sealSession`), even when the gateway minted the token. The loadtest defaulted it to `JWT_SECRET`, which differs on this stack |
| D3 | Limiter control as a full cell | Kept as limiter evidence only, not rerun | It read exactly what it was for (3.2): `gateway_rate_limited_total{reason="connection"}` +15, `gateway_auth_total{result="ok"}` +10, 15 `connection rate limited` log lines, the loadtest counting 15 `gateway_dial` failures. The D2 failure comes after the gateway hop and does not touch that reading. Its 10 auth observations are reported but are not part of any verdict. A rerun would have needed a full minute of limiter refill and repeated the same counts |
| D4 | Prometheus cross-check over the generator window (2.4) | The in-cell query (`prometheus-quantiles.txt`) opened its window at the generator start. In the ramp cells the logins land in the first 3-10 s, often before the first in-window scrape, so `increase()` read 0 and the quantiles `NaN` (ramp 25 and 50, both controls). After the session the same queries were re-evaluated with the window [generator start - 30 s, end + 30 s] (`prom-requery.sh`, `prometheus-quantiles-requery.txt`); Prometheus still held the series | the window should open one scrape interval before the first login. The `/metrics` bucket deltas, the reading of record, are unaffected |
| D5 | -- | A parked-job start inside two runs: `g6-churn-p100-r1` at 22:04:54-22:05:09Z (it began 6 s before the generator start and overlaps the 100-player ramp; host busy 8-52 % over those seconds, `server-vmstat.log`) and `g6-churn-p25-r2` at 22:17:16Z (mid-churn; host busy 62 % for one second, then 14-46 %). `ci-runner-cpu.log` shows the start spike decaying (`ps pcpu` is a lifetime average); `ci-procs-after.txt` shows only `Runner.Worker`, the hook's `bash` and `sleep`. **Both runs are kept VALID** under rule 3.6 item 4 (as churn545 D2). Their auth figures match their repeats: p99 4.83 against 4.91 ms (churn 100), 4.90 against 4.90 ms (churn 25) | the hold parks jobs but their start still costs a few seconds of CPU |
| D6 | Addresses masked in result files | The masking regex also replaced the loopback address in stored commands and URLs with `<addr>` | it masks every dotted IPv4 address; nothing else in the raw files was changed |
| D7 | -- | The gateway process measured in the matrix was 0.5-66 min old (recreated 21:36:21Z) | consequence of 2.2; the control r1 ran first on the new process |

## 5. Results

### 5.1 Gateway auth and session setup, server side (`result="ok"`, `/metrics` bucket deltas)

Window: before the ramp to after the teardown (loadtest `server.gateway_lifecycle`; the gate counts are
recomputed from `gateway-metrics-{before,after}.txt` by `summarize.sh`). Quantiles in ms with Prometheus
`histogram_quantile` interpolation; the buckets are 1, 5, 10, 25, 50, 100 ms. Tick p99 is the map
server's base tick over the steady window, a host reading, not a capacity.

| Run id | Auth `ok` | In `le=0.1` | In `le=0.005` | Auth p50 / p95 / p99 | Session setup p50 / p95 / p99 | Prometheus auth p50 / p99 (requery) | Tick p99 |
|---|---|---|---|---|---|---|---|
| `g6-ctl-p5-r1-20261215T213629Z` | 5 | 5 (100 %) | 5 | 0.63 / 4.00 / 4.80 | 3.00 / 4.80 / 4.96 | 0.63 / 4.80 | 0.50 |
| `g6-ramp-p25-r1-20261215T214045Z` | 25 | 25 (100 %) | 25 | 0.54 / 2.50 / 4.50 | 3.00 / 4.80 / 4.96 | 0.54 / 4.50 | 0.90 |
| `g6-churn-p25-r1-20261215T214456Z` | 85 | 85 (100 %) | 85 | 0.83 / 4.50 / 4.90 | 3.00 / 4.80 / 4.96 | 0.83 / 4.90 | 0.97 |
| `g6-ramp-p50-r1-20261215T215019Z` | 50 | 50 (100 %) | 50 | 0.54 / 2.50 / 4.50 | 3.04 / 4.88 / 7.50 | 0.54 / 4.50 | 1.41 |
| `g6-churn-p50-r1-20261215T215442Z` | 170 | 170 (100 %) | 170 | 0.59 / 3.74 / 4.75 | 3.00 / 4.82 / 4.98 | 0.59 / 4.75 | 2.27 |
| `g6-ramp-p100-r1-20261215T220005Z` | 100 | 100 (100 %) | 100 | 0.52 / 0.98 / 3.67 | 3.00 / 4.84 / 5.00 | 0.52 / 3.67 | 9.42 |
| `g6-churn-p100-r1-20261215T220431Z` | 340 | 340 (100 %) | 340 | 0.65 / 4.13 / 4.83 | 3.02 / 4.85 / 5.75 | 0.65 / 4.83 | 4.48 |
| `g6-ramp-p25-r2-20261215T221007Z` | 25 | 25 (100 %) | 25 | 0.54 / 2.50 / 4.50 | 3.00 / 4.80 / 4.96 | 0.54 / 4.50 | 0.94 |
| `g6-churn-p25-r2-20261215T221419Z` | 84 | 84 (100 %) | 84 | 0.82 / 4.49 / 4.90 | 3.02 / 4.85 / 5.80 | 0.82 / 4.90 | 0.97 |
| `g6-ramp-p50-r2-20261215T221943Z` | 50 | 50 (100 %) | 50 | 0.52 / 0.99 / 4.00 | 2.96 / 4.80 / 4.96 | 0.52 / 4.00 | 2.28 |
| `g6-churn-p50-r2-20261215T222417Z` | 170 | 170 (100 %) | 170 | 0.64 / 4.11 / 4.82 | 3.00 / 4.80 / 4.96 | 0.64 / 4.82 | 1.85 |
| `g6-ramp-p100-r2-20261215T222940Z` | 100 | 100 (100 %) | 100 | 0.55 / 2.78 / 4.56 | 3.00 / 4.88 / 7.50 | 0.55 / 4.56 | 4.28 |
| `g6-churn-p100-r2-20261215T223405Z` | 340 | 340 (100 %) | 339 | 0.73 / 4.40 / 4.91 | 3.03 / 4.87 / 7.17 | 0.73 / 4.91 | 4.86 |
| `g6-ctl-p5-r2-20261215T223935Z` | 5 | 5 (100 %) | 5 | 0.63 / 4.00 / 4.80 | 3.00 / 4.80 / 4.96 | 0.63 / 4.80 | 0.50 |

- **Matrix total:** 1 539 `result="ok"` auth observations in the twelve matrix runs, every one at or
  under 10 ms; 1 538 at or under 5 ms (the one in the 5-10 ms bucket is in `g6-churn-p100-r2`). 0
  observations under any other auth or session-setup label in any run. `gateway_auth_total{result="fail"}`
  +0 and `gateway_rate_limited_total` +0 in every limiter-off run.
- **Prometheus cross-check (D4 requery):** the auth p50 and p99 equal the bucket-delta figures to two
  decimals in every run (same buckets, same interpolation); its `increase()` counts read 3-11 % above the
  deltas (extrapolation at the window edges), for example 106.2 against 100 in the ramp 100 runs.
- **Resolution:** with 60-97 % of auth observations per run at or under 1 ms (1 199 of 1 539, 78 %, over the matrix) and the rest in (1, 5] ms bar one, every p95
  and p99 is an interpolation inside the 1-5 ms bucket, so "4.5-4.9 ms" means "the tail sits in that
  bucket", not a point reading. Session setup has 0 observations at or under 1 ms and all but a few in
  (1, 5] ms, so its p50 reads 3.0 ms (the bucket's middle) in every run by construction.
- Limiter control `g6-lim-p25-r1-20261215T213323Z` (default limiter): 10 admitted with auth p50 / p99
  0.71 / 4.87 ms, 15 refused before `MsgAuth` (D3).

### 5.2 Client side, initial logins (`client.session_lifecycle.initial`, ms, p50 / p99)

Nearest-rank over the exact samples; one sample per bot. `failures_by_phase` was empty in every run.

| Run | n | Gateway dial | Auth | Enter world | Join | In world | Login total |
|---|---|---|---|---|---|---|---|
| g6-ctl-p5-r1 | 5 | 2.8 / 5.0 | 0.7 / 2.5 | 1.1 / 1.4 | 8.0 / 10.8 | 23.0 / 57.9 | 29.6 / 62.3 |
| g6-ramp-p25-r1 | 25 | 2.6 / 6.7 | 0.7 / 3.7 | 0.9 / 1.5 | 5.6 / 13.5 | 30.9 / 63.5 | 36.7 / 69.8 |
| g6-churn-p25-r1 | 25 | 2.8 / 5.5 | 0.7 / 1.9 | 0.9 / 2.5 | 5.8 / 9.3 | 40.4 / 70.2 | 44.6 / 76.9 |
| g6-ramp-p50-r1 | 50 | 2.9 / 8.9 | 0.8 / 6.7 | 0.9 / 2.2 | 5.8 / 15.4 | 41.6 / 73.5 | 46.6 / 78.0 |
| g6-churn-p50-r1 | 50 | 2.6 / 6.1 | 0.7 / 3.2 | 0.9 / 2.9 | 5.3 / 9.0 | 30.8 / 64.2 | 36.8 / 69.1 |
| g6-ramp-p100-r1 | 100 | 2.7 / 7.2 | 0.7 / 2.7 | 0.9 / 4.3 | 5.5 / 14.5 | 42.7 / 74.4 | 46.6 / 78.4 |
| g6-churn-p100-r1 | 100 | 2.7 / 6.5 | 0.7 / 2.6 | 0.9 / 2.6 | 5.4 / 16.4 | 38.9 / 73.0 | 43.7 / 79.2 |
| g6-ramp-p25-r2 | 25 | 2.7 / 3.3 | 0.7 / 1.8 | 0.9 / 1.7 | 5.5 / 9.3 | 45.2 / 56.3 | 49.1 / 61.3 |
| g6-churn-p25-r2 | 25 | 2.8 / 5.2 | 0.7 / 3.6 | 0.9 / 3.6 | 5.7 / 13.2 | 20.3 / 54.9 | 27.1 / 59.5 |
| g6-ramp-p50-r2 | 50 | 2.7 / 7.0 | 0.7 / 3.1 | 0.9 / 2.2 | 5.5 / 11.7 | 37.7 / 73.5 | 44.4 / 79.5 |
| g6-churn-p50-r2 | 50 | 2.7 / 8.4 | 0.7 / 3.5 | 0.9 / 2.2 | 5.7 / 12.9 | 38.1 / 73.9 | 42.8 / 79.7 |
| g6-ramp-p100-r2 | 100 | 2.7 / 9.2 | 0.7 / 2.9 | 0.9 / 3.8 | 5.6 / 41.0 | 47.2 / 114.8 | 52.2 / 125.5 |
| g6-churn-p100-r2 | 100 | 2.7 / 8.2 | 0.8 / 4.4 | 0.9 / 2.5 | 5.8 / 35.2 | 40.7 / 83.3 | 45.8 / 90.4 |
| g6-ctl-p5-r2 | 5 | 2.8 / 2.8 | 0.6 / 1.5 | 0.9 / 1.0 | 5.8 / 7.0 | 43.3 / 45.2 | 47.6 / 49.9 |

### 5.3 Client side, churn rejoins (`client.session_lifecycle.rejoin`, ms, p50 / p99)

Every rejoin is a new TCP + TLS dial, `MsgAuth`, `MsgEnterWorld` and KCP join through the gateway.

| Run | Drops | Rejoins OK | Gateway dial | Auth | Enter world | Join | In world | Login total |
|---|---|---|---|---|---|---|---|---|
| g6-churn-p25-r1 | 60 | 60/60 | 2.6 / 5.0 | 1.3 / 1.8 | 0.9 / 2.9 | 1.7 / 7.3 | 57.6 / 60.3 | 62.7 / 65.2 |
| g6-churn-p50-r1 | 120 | 120/120 | 2.6 / 5.5 | 0.9 / 2.0 | 0.9 / 2.8 | 1.7 / 3.6 | 58.0 / 62.3 | 63.0 / 67.5 |
| g6-churn-p100-r1 | 240 | 240/240 | 2.7 / 12.6 | 0.9 / 3.6 | 1.0 / 4.1 | 1.8 / 17.8 | 58.2 / 69.7 | 63.9 / 76.5 |
| g6-churn-p25-r2 | 59 | 59/59 | 2.6 / 10.5 | 1.3 / 3.5 | 0.9 / 2.8 | 1.7 / 14.3 | 58.1 / 62.0 | 63.1 / 67.1 |
| g6-churn-p50-r2 | 120 | 120/120 | 2.6 / 6.6 | 1.0 / 2.5 | 0.9 / 2.7 | 1.7 / 5.6 | 58.5 / 62.8 | 63.2 / 67.5 |
| g6-churn-p100-r2 | 240 | 240/240 | 2.9 / 10.6 | 1.2 / 4.8 | 1.0 / 3.2 | 1.8 / 13.2 | 58.1 / 71.1 | 64.0 / 76.6 |

`churn.pass` true in all six, 0 rejoin failures by phase. 839 of 839 drops rejoined through the gateway.

### 5.4 Footprint (`docker stats`, generator window)

The full table, one row per run for the seven stack services and the monitoring sum, is in the results
`README.md`; per-container rows (including the co-tenants) are in each run's
`docker-stats-summary-window.tsv`. CPU % of one core, median / max; memory MiB median / max.

| Container (limit) | Idle `g6-idle-p0-r1` | Ramp 100 (r1 / r2) | Churn 100 (r1 / r2) | Highest memory of the session |
|---|---|---|---|---|
| `rpg-gateway` (0.5 CPU, 128 MiB) | 0.1/0.2 %, 9.6/10.1 | 0.4/3.1 %, 17.2/17.8 / 0.4/3.1 %, 15.4/16.1 | 0.6/3.5 %, 18.0/18.6 / 0.6/3.1 %, 17.7/19.2 | 19.2 (15 % of limit) |
| `rpg-redis` (0.5, 256) | 0.5/0.8 %, 10.5/10.7 | 0.6/4.6 %, 10.7/10.9 / 0.6/6.6 %, 10.7/14.3 | 0.7/4.5 %, 10.7/11.0 / 0.7/4.6 %, 10.7/11.0 | 14.6 |
| `rpg-postgres-game` (1.0, 512) | 0.0/2.8 %, 21.2/21.2 | 0.1/6.9 %, 24.5/30.6 / 0.0/7.9 %, 29.4/31.4 | 0.3/9.3 %, 27.0/31.2 / 0.3/7.6 %, 30.2/31.9 | 34.1 |
| `rpg-postgres` meta (1.0, 512) | 0.0/3.2 %, 17.7/17.8 | 0.0/4.4 %, 17.7/18.2 / 0.0/7.4 %, 17.7/17.9 | 0.0/4.7 %, 17.7/21.6 / 0.0/4.8 %, 17.7/18.0 | 22.1 |
| `rpg-nakama` (1.0, 1024) | 0.0/4.7 %, 19.2/19.2 | 0.0/5.1 %, 23.1/23.3 / 0.0/5.8 %, 22.9/24.4 | 0.1/5.4 %, 23.6/24.1 / 0.1/5.5 %, 23.9/24.6 | 25.9 |
| `rpg-gameserver` map_01 (1.0, 256) | 0.8/1.3 %, 30.9/36.0 | 40.9/69.1 %, 118.2/122.5 / 31.2/64.8 %, 95.3/95.7 | 27.3/64.1 %, 119.8/136.0 / 29.1/64.6 %, 124.2/129.1 | 136.0 (53 %) |
| `rpg-gameserver-map02` (1.0, 256) | 0.8/0.9 %, 28.2/28.7 | 0.7/0.9 %, 34.5/34.7 / 0.8/0.9 %, 34.9/35.2 | 0.7/0.9 %, 34.6/34.9 / 0.8/1.0 %, 34.9/35.2 | 35.2 |
| Monitoring, 8 containers summed (2.8, 2752) | 1.9/13.0 %, 491/498 | 1.9/17.4 %, 491/496 / 1.9/20.1 %, 517/520 | 2.3/19.3 %, 493/504 / 2.3/21.4 %, 498/524 | 524 (of which `rpg-lgtm` 379.5) |

At 25 and 50 players the shared services sit between idle and the 100-player rows (README table). No
container restarted, was OOM-killed or came near its memory limit. Map-server CPU median at 25 / 50 / 100
players: 7.0-7.8 / 12.1-14.5 / 27.3-40.9 % of one core.

### 5.5 Run quality and validity (3.5, 3.6)

| Rule | Reading |
|---|---|
| 1 restarts | none: every `rpg-*` container identical before and after every run; the gateway recreations were between runs |
| 2 deploy | none: images unchanged, no `rpg-mmo-server` run in any window, hold in force throughout (`deploy-hold-*.txt`) |
| 3 generator network | `generator-journal.txt` empty in every run; tunnels checked before each generator cell, every run scraped both `/metrics` endpoints |
| 4 CI work | none inside a run; two parked-job starts (D5), kept valid |
| 5 start state | `players_online` 0, `connections` 0, `gateway_connections_active` 0 at every start; loadtest verdict valid in all 14 matrix and control runs |
| 6 limiter | `gateway_rate_limited_total` +0 in every limiter-off run |
| 7 generator CPU | median 2-19 % |

**All twelve matrix runs and both controls are VALID.**

## 6. What the runs say beyond the gate

1. **Auth does not move with load on this path.** The 5-player control and the 100-player churn read the
   same p50 (0.6-0.7 ms) and the same tail bucket. Server auth p99 is 3.7-4.9 ms in every run, 20x under
   the gate. Client-side auth reads 0.6-0.8 ms p50 on initial logins, about 0.1 ms over the server figure.
2. **The TLS dial is the largest gateway-hop cost the client sees:** 2.6-2.9 ms p50, 5-13 ms p99, larger
   than auth plus enter-world together. It stays outside `gateway_auth_duration_seconds`, which starts
   when `MsgAuth` is received.
3. **Rejoin in-world is slower and steadier than the first join:** 57.6-58.5 ms p50 with p99 60-71 ms,
   against 20-47 ms p50 for initial joins, while the rejoin KCP join itself is faster (1.7-1.8 ms p50
   against 5.3-5.8 ms). The cause is not determined by these runs (section 9 item 3).
4. **The 100-player ramp r2 has the longest initial tails** (join p99 41.0 ms, in-world p99 114.8 ms,
   login total p99 125.5 ms); r1 at the same size read 14.5 / 74.4 / 78.4 ms. The gateway phases of the
   two repeats are the same, so the spread is after the gateway (KCP join and the first snapshot).
5. **Shared services under login load:** the gateway grows from 9.6 MiB idle to 15-19 MiB with 100
   held TLS connections and peaks at 3.5 % of one core; Redis stays at about 11 MiB and under 7 %;
   the game-state Postgres grows from 21 to about 30-34 MiB with a state load per join and a save per
   leave, under 10 % peak; Nakama and the meta Postgres are flat (not on the path); the monitoring stack
   is flat at about 0.5 GiB. The map server is the only container whose CPU follows the player count.

## 7. Verdict matrix

| Cell | r1 | r2 | Auth p99 (server, ms) r1 / r2 | In `le=0.1` | Verdict |
|---|---|---|---|---|---|
| Ramp 25 | `g6-ramp-p25-r1-20261215T214045Z` | `g6-ramp-p25-r2-20261215T221007Z` | 4.50 / 4.50 | 25/25, 25/25 | PASS |
| Churn 25 | `g6-churn-p25-r1-20261215T214456Z` | `g6-churn-p25-r2-20261215T221419Z` | 4.90 / 4.90 | 85/85, 84/84 | PASS |
| Ramp 50 | `g6-ramp-p50-r1-20261215T215019Z` | `g6-ramp-p50-r2-20261215T221943Z` | 4.50 / 4.00 | 50/50, 50/50 | PASS |
| Churn 50 | `g6-churn-p50-r1-20261215T215442Z` | `g6-churn-p50-r2-20261215T222417Z` | 4.75 / 4.82 | 170/170, 170/170 | PASS |
| Ramp 100 | `g6-ramp-p100-r1-20261215T220005Z` | `g6-ramp-p100-r2-20261215T222940Z` | 3.67 / 4.56 | 100/100, 100/100 | PASS |
| Churn 100 | `g6-churn-p100-r1-20261215T220431Z` | `g6-churn-p100-r2-20261215T223405Z` | 4.83 / 4.91 | 340/340, 340/340 | PASS |
| Control 5 (not in the verdict) | `g6-ctl-p5-r1-20261215T213629Z` | `g6-ctl-p5-r2-20261215T223935Z` | 4.80 / 4.80 | 5/5, 5/5 | as expected |
| Limiter control (not in the verdict) | `g6-lim-p25-r1-20261215T213323Z` | -- | 4.87 (10 admitted) | 10/10 | as expected: 10 admitted, 15 refused |

**G6 auth gate on this stack: PASS** (3.7): twelve of twelve valid matrix cells PASS. No issue is filed.
Session setup, join and in-world have no target and are reported in section 5. Footprint: every
container stayed inside its limit; the expectations of 3.3 that were wrong are listed in section 8.

What the PASS covers: gateway `MsgAuth` handling with TLS on, pre-signed tokens, one game, Redis sessions,
the connection limiter off, one source address, 5-100 bots, a 2-vCPU host shared with other stacks. It
does not cover Nakama login, many source addresses, a WAN path or the limiter-on path (3.9).

## 8. Expectations in sections 1-3 that were wrong

| # | Expectation | Reading | Why it was wrong |
|---|---|---|---|
| 1 | `JOIN_TOKEN_SECRET` is not needed in gateway mode (2.1) | the bot fails the sealed handshake without it (D2) | the loadtest verifies the join token itself to bind the sealed session, whoever minted it (`sealSession`) |
| 2 | Prometheus over the generator window cross-checks every cell (2.4) | `NaN` / 0 in the short ramp cells (D4) | logins land before the first in-window scrape; the window must open a scrape interval earlier |
| 3 | Client in-world p50 40-120 ms and login total p50 60-150 ms (3.2) | initial in-world p50 20.3-47.2 ms, login total p50 27.1-52.2 ms | the wait for the first snapshot holding the own entity averages about half a 66.7 ms snapshot period, not a full one, and the sealed handshake is about one in-region round trip |
| 4 | Rejoin arm within 2 ms (p50) of the initial arm (3.2) | rejoin in-world p50 57.6-58.5 ms against 20.3-47.2 ms; rejoin join p50 1.7-1.8 ms against 5.3-5.8 ms | not determined (section 6 item 3, section 9 item 3) |
| 5 | Idle memory: gateway 10-15 MiB, Redis 5-10, Postgres game 40-60, Postgres meta 40-50, Nakama 25-60, alloy 75-95 (3.3) | 9.6, 10.5, 21.2, 17.7, 19.2 and 71.1 MiB | the ranges came from the A7 and I1 readings on older containers and builds; these containers read lower (the two Postgres and Nakama about half) and Redis slightly higher. The gateway and alloy misses are under 1 and 4 MiB |
| 6 | `rpg-gameserver-map02` memory unchanged from idle (3.3) | 28.2 MiB at the idle cell to 34.9-35.2 MiB by the end, with no player on `map_02` | the container was started at 21:09Z, 21 min before the idle cell; its memory still rose over the session by itself. Not attributed (no player, no load); section 9 item 6 |

Every other expectation of 3.2-3.3 held: server auth p50 / p95 / p99 and the `le=0.1` share at every
size, client auth, dial, enter-world and join bounds, session setup, zero failures and zero non-`ok`
observations, the limiter control's 10 / 15, and the loaded footprint bounds of every container.

## 9. Follow-ups

1. **Loadtest documentation:** say in `backend/loadtest/README.md` that `-sealed` needs
   `JOIN_TOKEN_SECRET` in gateway mode too (D2); the `sealSession` comment still says the harness "mints its
   own tokens".
2. **Prometheus window:** a future G6 driver should open the cross-check window one scrape interval before
   the generator start (D4; `prom-requery.sh` does it).
3. **Rejoin in-world at about 58 ms:** find what fixes the rejoin's time from join token to the first
   snapshot holding the own entity (for example the graceful release and reload path, or a keyframe wait).
   No target exists, so this is a question, not a failure.
4. **Bucket resolution below 5 ms:** almost every auth and session-setup observation sits in the 1 ms and
   5 ms buckets, so p95 / p99 and the session-setup p50 are interpolations. Finer buckets (for example 2 and
   3 ms) would give a real reading if one is ever wanted; the 100 ms gate is decided exactly as it is.
5. **Not covered (3.9):** Nakama login under load (`-auth nakama`), the limiter-on path with many source
   addresses, a WAN path, the Unity client's login, and more than 100 players (registry `capacity` 100).
6. **`map_02` idle memory rise** of about 7 MiB in about 75 min on a fresh container with no player
   (section 8 row 6): read it over a longer idle window against the #557 result (flat retained memory)
   before quoting a per-container idle figure.
7. **Runner hook on the measured host:** as churn545 follow-up 4, parked jobs still start with a few
   seconds of CPU inside a measurement (D5), and a job that started before the hold runs to completion (D1).

## 10. Clean-up evidence

| Item | State |
|---|---|
| Deploy hold | `/var/lib/rpg-deploy-control/deploy-hold` removed at 22:45:41Z after checking it was this task's (`task=g6-gateway-leg`); absent afterwards; the legacy `/home/gha-runner/deploy-hold` absent throughout (`cleanup-server.txt`) |
| Gateway back on its default | Recreated at 22:43:58Z without the override: `GATEWAY_CONN_RATE_PER_MIN=10`, `GATEWAY_CONN_BURST=10`, startup log `"conn_rate_per_min":10` and `"conn_limit":true`, `"tls":true`, compose config hash `a857285d174748010d560e53a9f281a82b65a4c97df993932215422ed393b3f8` (equal to the hash read at plan time), image `sha256:0946174e...` unchanged; every other container unchanged by the recreation (`gateway-limiter-change/*-default.txt`) |
| Stack health | `./stack.sh health` after the restore and again after the hold was cleared: nakama OK (https), gateway OK, game server OK, redis OK, registry OK (`gs-dotnet-map_01` serves `map_01`). `/status` `players_online` 0, `connections` 0; `gateway_connections_active` 0. Both map servers on the same containers and image as before the session (`StartedAt` 21:09:29Z, `restarts=0`); VM checkout `882c8a51`, clean |
| Server code and images | Not changed |
| Samplers | Every per-run sampler stopped by `server-arm.sh stop`. The per-run work directories (no secret) are left under the operator's home on the VM and the generator, like earlier tasks' |
| Generator VM | Secrets file shredded (`shred -u`, absence checked); apt timers started again (`active`, `enabled`); VM **stopped** (state `stopped` verified at 22:46Z), not terminated |
| Metrics tunnels | Both workstation SSH forwards (the PIDs this task started) stopped; the local tunnel ports are free. The workstation scratch directory holding the host addresses and the generator binary was removed |
| Security groups | The SSH `/32` rule `temp-run-lead-2026-12-15` was reused and **not revoked** (it belongs to the run lead). No rule was added or removed by this task |
| Results | Raw run directories appended; addresses masked (D6); no IP address, key path, secret or price in this record or the results |
| Runners | After the hold was cleared both runners went on with their queued StudioHub jobs (`busy=true` at 22:46Z) |
