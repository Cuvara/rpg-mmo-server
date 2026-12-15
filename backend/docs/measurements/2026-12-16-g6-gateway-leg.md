# G6 session lifecycle latency through the gateway — login ramp and login churn on the AWS test stack, separate-host generator, with `docker stats` on every container (2026-12-16)

**Status: PLAN (sections 1-3), written and committed before any cell ran.** Sections 4-10 are
added after the runs. The commit order is the proof that the expected values were written first.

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
| Secrets | `JWT_SECRET` and `TRANSPORT_KEY` reach the generator only through a mode-0600 environment file piped from the stack's `.env` over SSH, never printed, logged or written into a result, and shredded after the last cell. `JOIN_TOKEN_SECRET` is not sent: in gateway mode the gateway mints the join token. No IP address, key path, secret or price is written into this record or the results. |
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
| Server-side auth latency | `gateway_auth_duration_seconds{result="ok"}` (`MsgAuth` received to `MsgAuthResp` enqueued; buckets 1, 5, 10, 25, 50, 100, 250 ms, ...). (a) **Primary:** `/metrics` bucket deltas, before the ramp to after the teardown, computed by the loadtest (`server.gateway_lifecycle.auth`, `histogram_quantile` semantics) and repeated from the raw `gateway-metrics-{before,after}.txt` that the server arm stores. (b) **Cross-check:** Prometheus on `rpg-lgtm`, `histogram_quantile(q, sum by (le) (increase(gateway_auth_duration_seconds_bucket{result="ok"}[<cell window>])))` evaluated at the cell end, q = 0.5, 0.95, 0.99, with the 15 s scrape interval (an estimate with extrapolation; the delta is the reading of record). |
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
| Client in-world p50 / p99 (ms) | 40-120 / <= 200 | 40-120 / <= 200 | 40-120 / <= 200 | 40-130 / <= 250 | sealed handshake (1-2 round trips) plus the wait for the next snapshot holding the own entity (15 Hz, 66.7 ms period); no target |
| Client login total p50 / p99 (ms) | 60-150 / <= 300 | 60-150 / <= 300 | 60-150 / <= 300 | 60-160 / <= 350 | sum of the above; no target |
| Login failures (`failures_by_phase`, sum) | 0 | 0 | 0 | 0 | limiter off, capacity 100 not exceeded |
| Non-`ok` auth and session-setup observations | 0 | 0 | 0 | 0 | valid pre-signed tokens, one game |
| `gateway_rate_limited_total` delta | 0 | 0 | 0 | 0 | limiter off; `reason="message"` stays 0 (2 messages per login) |

Churn cells: the same rows apply to the rejoin arm (`client.session_lifecycle.rejoin`) at the
same N. The churn adds 0.33 / 0.67 / 1.33 logins per second; I expect **no difference above
the bucket resolution** between a ramp cell and the churn cell of the same N for the server
auth quantiles, and the rejoin arm's client figures within 2 ms (p50) of the initial arm. Churn
rejoins: every drop rejoined (`churn.rejoins_succeeded` = drops, 0 aborted, 0
`rejoin_gateway` failures).

Limiter control (`g6-lim-p25`): **10 bots admitted, 15 refused** (burst 10, then 1 token per
6 s; the 25 connections arrive within 2.5 s), `gateway_rate_limited_total{reason="connection"}`
+15 (+/- 1 for a token refilled during the ramp), the 15 refusals counted by the loadtest at
the gateway phase, and auth observations only for the admitted 10.

### 3.3 Expected footprint (`docker stats`, CPU % of one core, memory MiB)

| Container | Limit | Idle (CPU median / memory) | Loaded, any cell (CPU median / max; memory max) | Why |
|---|---|---|---|---|
| `rpg-gateway` | 0.5 CPU, 128 MiB | <= 0.5 % / 10-15 MiB | median <= 3 %, max <= 50 % (the quota) in a ramp; memory <= 30 MiB at 100 | I1 and A7 idle 11-13 MiB; 100 held TLS connections add some tens of KiB each plus goroutines; work only at login |
| `rpg-redis` | 0.5 CPU, 256 MiB | <= 1 % / 5-10 MiB | median <= 2 %, max <= 10 %; memory <= 15 MiB | a few commands per login plus the registry heartbeat |
| `rpg-postgres-game` | 1.0 CPU, 512 MiB | <= 1 % / 40-60 MiB | median <= 5 %, max <= 30 %; memory <= 80 MiB | a state load per join and a save per graceful leave and teardown |
| `rpg-postgres` (meta) | 1.0 CPU, 512 MiB | <= 1 % / 40-50 MiB | unchanged from idle (+/- 2 % CPU, +/- 5 MiB) | not on the path (pre-signed JWT) |
| `rpg-nakama` | 1.0 CPU, 1 GiB | <= 2 % / 25-60 MiB | unchanged from idle (+/- 2 % CPU, +/- 10 MiB) | not on the path |
| `rpg-gameserver` (`map_01`) | 1.0 CPU, 256 MiB | about 1 % / 20-120 MiB | CPU median about 8 / 15 / 34 % at 25 / 50 / 100, max <= 75 %; memory max <= 160 MiB | I1 section 5.2 on the same container shape and enemy mix; the container is 10 min old at plan time, so its idle memory starts low and grows |
| `rpg-gameserver-map02` | 1.0 CPU, 256 MiB | about 1 % / 20-120 MiB | unchanged from idle | no player is sent to `map_02` |
| Monitoring (8 containers) | 2.8 CPU, 2752 MiB summed | lgtm 340-500 MiB, alloy 75-95 MiB, the rest <= 25 MiB each; CPU summed median <= 5 % | unchanged from idle (+/- 5 % CPU, +/- 10 % memory), lgtm CPU may rise by a few % from the extra series | A7 baseline, I1 section 5.3 |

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
