# G6 Nakama login under load: `-auth nakama` against a pre-signed control on a throwaway tenant stack, separate-host generator (2026-12-23)

**Status: RECORD WRITTEN BEFORE ANY RUN.** Sections 1-3 are committed before any VM action of this
session (no hold, no generator start, no tenant provisioned at commit time); the commit that adds
them is the proof of order. Sections 4 and later are added after the runs and must not change
sections 1-3 except to mark wrong expectations with **[WRONG: ...]** pointing at the results.
The helper scripts ([`2026-12-23-g6-nakama-login/`](2026-12-23-g6-nakama-login/)) are added in a
later commit that also precedes every result file; a change to them after data is listed as a
deviation with its reason.

## 1. Claim under test

`READINESS-GATES.md` G6 lists **"Nakama login under load"** under "Still needed". Every G6 reading
so far used pre-signed JWTs (`-auth presigned`): the token the bot sends in `MsgAuth` was minted by
the bot itself, so Nakama was never on the path (`2026-12-16-g6-gateway-leg.md` 3.9,
`2026-12-16-alloc-reserve-fix-g6.md`).

Questions:

1. **Nakama share of login latency.** With `-auth nakama` every bot first calls Nakama
   (`POST /v2/account/authenticate/device?create=true`, then `POST /v2/rpc/gateway_token`,
   `backend/loadtest/load/auth.go`) and then logs in through the gateway exactly as the pre-signed
   path does. How many milliseconds does the Nakama leg add to `login_total`, at 25, 50 and 100
   players, as a **difference against a pre-signed control cell of the same level on the same
   stack in the same session**?
2. **Gateway auth with Nakama-minted tokens.** Does `gateway_auth_duration_seconds{result="ok"}`
   p99 stay `< 100 ms` (the G6 gate, unchanged) when the tokens come from Nakama's `gateway_token`
   RPC instead of the bot?
3. **Login success.** Do all initial logins and all churn rejoins succeed with Nakama on the path?

No player-count ceiling and no Nakama capacity is claimed (ADR-7). Nakama login latency has **no
target** in `READINESS-GATES.md`; it is reported, not judged.

## 2. Object measured

### 2.1 Stack under test: one throwaway tenant, provisioned by the real scripts

Bot accounts must never land in a shared meta database. The measured stack is therefore **one
throwaway tenant** `g6nl-01`, provisioned by the real tenant scripts (`backend/deploy/tenant/tenant.sh`)
on the shared cloud test VM, with its own Nakama, meta Postgres, game Postgres, Redis, gateway and
one map server (the Starter shape, `2026-12-17-tenant-density.md` 2.1). The shared `rpg-mmo-meta`
stack, `rpg-tc-*`, `studio-hub-*` and the monitoring stack are not touched, restarted or deployed.

| | |
|---|---|
| Scripts | A `git archive` of `backend/deploy` at the commit that adds the helpers, unpacked into a session directory on the VM. `TENANT_STATE_DIR` points into that session directory, so the tenant registry, env files and TLS pair never touch the VM's own tenant state. `modules/nakama.so` is copied (read only) from the manual stack's checkout; its sha256 is recorded, and the session refuses if the manual stack does not run `heroiclabs/nakama:3.40.0`. |
| Provision | `tenant.sh provision g6nl-01` (dry run, then `--apply`), TLS on (the pilot default: gateway and Nakama with a per-tenant self-signed pair) with `--tls-host <server private address>`, sealed on. Then `tenant.sh endpoint g6nl-01 --host <server private address> --apply` (no `--firewall`) so the gateway hands out a dialable `ServerAddr`. Then `tenant.sh start g6nl-01 --apply`. |
| Images | The compose default tags `rpg-mmo/gameserver-dotnet:dev` and `rpg-mmo/gateway:dev` already on the VM (what the manual stack runs), `heroiclabs/nakama:3.40.0`, `postgres:16.4-alpine`, `redis:7.4-alpine`. Nothing is built or pulled; image ids and revision labels are recorded. |
| Declared deviation: limiter | The gateway admits 10 new connections per minute per source address; every bot shares one source. As in the 2026-12-16 method (`2026-12-16-g6-gateway-leg.md` 2.2) the tenant gateway runs with `GATEWAY_CONN_RATE_PER_MIN=0`, written into the throwaway tenant's env file before `start`, verified by the container env and the startup log (`"conn_limit":false`). The limiter runs before `MsgAuth` and is outside the auth interval. |
| Other config | Compose defaults: `map_01`, capacity default (100), `SIM_CRITICAL_HZ` 60, `SIM_WORLD_HZ` 15, enemies on (budget 300), Postgres player store, Redis registry, `GAMES` empty (default game). Nakama: one instance, default `auth` module config (gateway_token rate limit 0.2/s per user with a burst, `backend/nakama/auth/ratelimit.go`; each bot is its own user). |
| Accounts removed afterwards | `tenant.sh stop g6nl-01 --apply`, `deprovision --apply`, `purge --waiver g6nl-20261223-test-tenant --apply` remove the containers, the named volumes (meta Postgres holds every bot account) and the retired state; the session directory is then removed. The verify step lists containers, volumes and networks matching `rpg-t-g6nl-*` and must print none. Bot accounts exist only in that meta volume. |
| Server host | The shared VM (`m7i-flex.large`, 2 vCPU). It is **busy**: g1-cpu-shapes (`2026-12-23-g1-cpu-shapes.md` 5.2) failed its pre-run host gate (us+sy <= 40 %) 20 of 20 times this morning. This record does not wait for a quiet host (3.6); it pairs every Nakama cell with a pre-signed control in the same round, so host load lands on both arms, and records host CPU per cell. |
| Generator | The separate-host generator instance (`c7i-flex.large`, same VPC and AZ), started from `stopped` only for the run window, stopped at cleanup and verified `stopped` with `describe-instances`. |
| Generator binary | `backend/loadtest` built on the workstation at the helpers commit, clean tree, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath ./cmd/loadtest`; sha256 and `go version -m` in `build-metadata.txt`. |
| Network | One temporary ingress rule on the server's security group: TCP and UDP on the tenant's port block from the generator's private `/32` only, description `temp g6-nakama-login 2026-12-23`, revoked at cleanup and the revocation verified. Gateway hop: TCP + TLS to `<private address>:<base+0>`, certificate verified against the tenant's own `tls.crt` (`-gateway-ca`). Nakama: HTTPS to `<private address>:<base+8>`, the same certificate trusted through `SSL_CERT_FILE` (Go's system-root override; the loadtest's Nakama client uses system roots). Gameplay: KCP/UDP to the gateway's `ServerAddr`. Metrics (gateway, game server, Nakama `--metrics.prometheus_port`) are on the tenant's loopback ports and are scraped **on the VM** before and after each cell; no metrics port is exposed. |
| Secrets | The throwaway tenant's `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `TRANSPORT_KEY` and `NAKAMA_SERVER_KEY` reach the generator in a mode-0600 env file over SSH, never in argv, never printed, shredded at cleanup. The shared stack's `.env` is never read. |
| Deploy hold | `backend/deploy/deploy-hold.sh` (RUNBOOK-CLOUD-VM "Measurement deploy hold"), taken as `task=g6-nakama-login` at the slot start and held for the whole slot (09:45Z-11:15Z), cleared before 11:15Z. Start and release times in UTC go to the run lead as each happens. |

### 2.2 Generator invocation

```
loadtest -join gateway -gateway-addr <private>:<base+0> -gateway-tls -gateway-ca tls.crt \
  -auth <nakama|presigned> -nakama-url https://<private>:<base+8> \
  -sealed -encoding proto -movement cluster -players <N> -ramp 10 -tick-rate 15 \
  -warmup 10s -duration <D> -baseline-entities 300 -map-id map_01 \
  -gateway-metrics '' -gameserver-metrics '' -run-id <run id> -json result.json [churn flags]
```

Ramp cells `-duration 60s`. Churn cells `-duration 120s -churn-mode graceful -churn-interval <I>
-churn-offline 5s -churn-hold 30s` with `I` = 3s / 1.5s / 0.75s at 25 / 50 / 100 (each bot about
every 75 s, the 2026-12-16 per-bot rate). Shorter than 2026-12-16 (120 s / 180 s) so the whole
matrix fits the 90-minute slot; the quantity is per login, so the sample count comes from logins.

### 2.3 What `-auth nakama` exercises (read from the code, not assumed)

- `beginLifecycle` runs **before** `acquireToken` (`load/player.go` `Run`), so an **initial**
  attempt's `login_total` spans Nakama device auth + `gateway_token` RPC + gateway dial ... in-world.
  With `-auth presigned` the same interval holds an HS256 sign (microseconds).
- Every initial login uses a **new random device id with `create=true`**: it is a first login
  (account creation), not a returning user's login.
- **Churn rejoins reuse the JWT** from the initial login (token TTL 1 h, `constants.SessionTTL`):
  `rejoin` attempts do not call Nakama. Churn cells therefore measure Nakama only on their initial
  logins and show whether gateway rejoins behave the same with Nakama-minted tokens.
- No phase field holds the Nakama time by itself. It is derived (3.2).

### 2.4 Instruments

| Quantity | Instrument |
|---|---|
| Client lifecycle | `result.json` `client.session_lifecycle.initial` / `.rejoin`: count, mean, p50, p95, p99, max of `gateway_dial`, `auth`, `enter_world`, `join`, `in_world`, `login_total`; `failures_by_phase`; `churn.*` rejoin counts. |
| Server gateway auth | `gateway_auth_duration_seconds{result}` and `gateway_session_setup_duration_seconds{result}` bucket deltas from the tenant gateway's `/metrics`, scraped on the VM before the generator starts and after it ends; gate decided by counts in `le="0.1"` (as 2026-12-16 2.4). `gateway_rate_limited_total` delta. |
| Nakama server side | Nakama's Prometheus endpoint, scraped before and after each cell on the VM. Every request-latency and request-count series it exposes for `AuthenticateDevice` and the `gateway_token` RPC is differenced; the series names are recorded as found. If no such series exists the row is **NOT_AVAILABLE**, not estimated. Nakama container log lines with `rate limited` are counted. |
| Footprint (context only) | `docker stats --no-stream` of the tenant's six containers every 3 s during each cell; no gate. |
| Validity | tenant container ids, `StartedAt`, `RestartCount` before and after; game server `/status` `players_online` and `connections` 0 at start; host `vmstat 1` on the VM (us+sy, steal) and on the generator; deploy hold content; `cd.yml` runs in the window; generator `journalctl` for networkd/apt. |

## 3. Expected values (written before the run)

### 3.1 Cells, order and run ids

Run id `g6n-<arm>-p<N>-r<n>-<UTC YYYYMMDDTHHMMSSZ>`, arm one of `pre-ramp` (pre-signed control),
`nak-ramp`, `nak-churn`; plus `g6n-idle-p0-r1-*` (60 s of samplers, no generator).

Order (priority order; a cell not started by **10:50Z** is NOT_RUN, so cleanup finishes before
11:15Z):

1. idle;
2. round 1: for N = 25, 50, 100: `pre-ramp`, `nak-ramp`, `nak-churn`;
3. round 2: the same nine cells.

That is 18 load cells (12 Nakama, 6 pre-signed controls). A cell starts only when the game server
reads `players_online` 0 and `connections` 0. The tenant is not restarted between cells; Nakama
accounts accumulate in the meta database over the session (up to 350 new accounts per round),
which is part of the object measured and recorded as the account count before each cell.

### 3.2 How the Nakama share is computed (fixed now)

- **(a) Quantile difference, ms:** `login_total` initial p50 / p95 / p99 of `nak-ramp-pN-rK` minus
  the same quantile of `pre-ramp-pN-rK` (same N, same round). Reported per round; never pooled
  across rounds.
- **(b) Mean residual, ms:** per cell, `residual = mean(login_total) - [mean(gateway_dial) +
  mean(auth) + mean(enter_world) + mean(join) + mean(in_world)]` over initial attempts. In a
  `pre-*` cell it holds the token mint plus the gaps between phases; in a `nak-*` cell it adds the
  Nakama leg. **Nakama mean share = residual(nak) - residual(pre)**, same N and round. Means are
  exact sums over the same samples, so this is a decomposition, not an estimate across cells; it
  is valid only when every initial attempt completed (no failures), else the cell's (b) is not
  reported.
- The gateway auth reading in a `nak-*` cell is compared with its own `pre-ramp` control.

### 3.3 Expected values

Basis: device auth with `create=true` is an HTTPS request on a TLS connection that is new for each
bot at the ramp (the bots log in concurrently, so the idle pool rarely helps), one insert of a
user and a device row in the tenant's meta Postgres, and the auth module's after-hooks; the
`gateway_token` RPC is a session-token check and one HS256 sign on a reused connection. One
1-vCPU Nakama container on a busy 2-vCPU host. Ramp 10 logins/s.

| Quantity (initial logins) | 25 | 50 | 100 | Why |
|---|---|---|---|---|
| Nakama mean share (3.2 b), ms | 8-40 | 8-40 | 10-60 | TLS handshake (~2 RTT + RSA-2048 sign on 1 CPU) + insert + RPC |
| `login_total` p50 difference nak - pre, ms | 8-40 | 8-40 | 10-60 | same |
| `login_total` p99 difference nak - pre, ms | <= 120 | <= 120 | <= 200 | host tail plus Postgres commit tail |
| `login_total` p50 `pre-ramp`, ms | 30-80 | 30-80 | 30-90 | 2026-12-16 initial p50 27.1-52.2 ms on the shared stack |
| Gateway auth `ok` p99, server, both arms, ms | <= 10 | <= 10 | <= 25 | 2026-12-16: 3.67-4.91 ms; a token from Nakama is verified the same way |
| Share of `ok` auth in `le="0.1"`, both arms | 100 % | 100 % | >= 99 % | the gate |
| `nak-*` / `pre-*` gateway auth p99 ratio | <= 2 | <= 2 | <= 2 | same verify path; the busy host adds noise |
| Login failures (`failures_by_phase` sum) | 0 | 0 | 0 | limiter off, capacity 100 not exceeded, each bot its own Nakama user (rate limit per user) |
| Churn rejoins OK / drops | all | all | all | JWT reused, as 2026-12-16 |
| Rejoin `login_total` p50, `nak-churn`, ms | 55-75 | 55-75 | 55-80 | 2026-12-16 rejoin 62.7-64.0 ms; Nakama is not on the rejoin path |
| Non-`ok` gateway auth observations | 0 | 0 | 0 | valid Nakama tokens, one game |

The working hypothesis: **Nakama adds tens of milliseconds to a first login and moves nothing on
the gateway side.** A Nakama mean share under 5 ms at every level would make the hypothesis wrong
(a TLS handshake alone exceeds that), as would gateway auth p99 in a `nak-*` cell above twice its
control.

### 3.4 Control arm and bounds

- **Control:** `pre-ramp` at the same N in the same round, same tenant, same generator binary,
  differing in one thing: where the token comes from. The idle cell is the footprint baseline.
- **Absolute bounds:** gateway auth p99 `< 100 ms` (G6 gate, unchanged, decided by counts in
  `le="0.1"`); generator median CPU < 70 %; tenant containers within their memory limits, none
  restarted or OOM-killed.

### 3.5 Verdict rules

- **Gateway auth with Nakama tokens:** PASS if every valid `nak-*` cell has >= 99 % of `ok` auth
  in `le="0.1"` and 0 auth failures; FAIL if a valid one does not (an issue is filed with run ids
  and bucket deltas; no code is changed here); NOT DECIDED if a level has no valid `nak-*` cell.
- **Nakama login latency:** no target; reported as (a) and (b) with run ids per level and round.
- **Outcome of the record:** RESULT if at least one valid `nak-ramp` / `pre-ramp` pair exists at
  every level; INCONCLUSIVE with reasons otherwise; INVALID cells excluded and listed.

### 3.6 Validity (read before any value)

A cell is INVALID (kept as evidence, excluded, not rerun unless time allows before 10:50Z) when:

1. a tenant container restarted or changed (`StartedAt`, `RestartCount`, image id) inside it;
2. the game server did not read 0 players and 0 connections at the start, or the loadtest's own
   validity check reads INVALID;
3. `gateway_rate_limited_total{reason="connection"}` moved (the limiter override did not apply);
4. the generator's network restarted, an apt unit ran, or the generator ran at >= 70 % median CPU;
5. the deploy hold was not this task's during the cell, or a `cd.yml` run did real work on the
   host inside it;
6. **host saturation:** VM `vmstat` us+sy median over the cell >= 90 %, or steal median >= 10 %.

**Pre-run host check (designed for a busy host).** Before each cell the driver samples 15 s of VM
`vmstat 1`. It does **not** wait for a quiet host (g1's 40 % gate never opened this morning). It
waits up to 60 s only when that median us+sy is >= 90 %, then runs anyway, and the cell is judged
by rule 6. Every cell reports its pre-run and in-cell host us+sy median and max beside its
figures; a pair whose two cells differ by more than 25 points of host us+sy median is flagged
`host-unpaired` and its difference is reported but marked.

### 3.7 What this record cannot conclude, decided in advance

- **WAN:** generator and server are in one VPC; every RTT is sub-millisecond to a few ms.
- **Many source addresses with the limiter on:** one source address, limiter off (2.1).
- **The Unity client's login path** (its Nakama SDK, session restore, its own TLS stack).
- **Returning-user login:** every initial login creates an account; device auth of an existing
  device, and a refresh of the gateway token on reconnect, are not exercised (2.3).
- **Nakama capacity or a login-rate ceiling**: one ramp rate (10/s), one Nakama instance on a busy
  shared host. Nothing here sizes Nakama.
- A production-sized meta database: the tenant starts empty.
- G4 and G5 are not touched by this record.

### 3.8 Confidentiality

Every fetched file passes a mask (dotted IPv4 to `<addr>`, every secret value to `<secret>`); the
audit step greps the results directory and this record for IPv4 addresses, instance, security
group, subnet and VPC ids, internal host names and the key path, and must print zero hits before
the commit. No price is written.
