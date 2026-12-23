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
| Nakama mean share (3.2 b), ms **[WRONG: the method does not decompose; section 7 row 1]** | 8-40 | 8-40 | 10-60 | TLS handshake (~2 RTT + RSA-2048 sign on 1 CPU) + insert + RPC |
| `login_total` p50 difference nak - pre, ms **[WRONG at 25 and 50: +4.65 and -3.86 ms; section 7 row 2]** | 8-40 | 8-40 | 10-60 | same |
| `login_total` p99 difference nak - pre, ms **[WRONG at 50: +274.8 ms; section 7 row 3]** | <= 120 | <= 120 | <= 200 | host tail plus Postgres commit tail |
| `login_total` p50 `pre-ramp`, ms | 30-80 | 30-80 | 30-90 | 2026-12-16 initial p50 27.1-52.2 ms on the shared stack |
| Gateway auth `ok` p99, server, both arms, ms **[WRONG at 25: 15.25 ms, `g6n-nak-churn-p25-r1-20261223T102203Z`; section 7 row 4]** | <= 10 | <= 10 | <= 25 | 2026-12-16: 3.67-4.91 ms; a token from Nakama is verified the same way |
| Share of `ok` auth in `le="0.1"`, both arms | 100 % | 100 % | >= 99 % | the gate |
| `nak-*` / `pre-*` gateway auth p99 ratio **[WRONG at 25 churn: 3.13; section 7 row 5]** | <= 2 | <= 2 | <= 2 | same verify path; the busy host adds noise |
| Login failures (`failures_by_phase` sum) | 0 | 0 | 0 | limiter off, capacity 100 not exceeded, each bot its own Nakama user (rate limit per user) |
| Churn rejoins OK / drops | all | all | all | JWT reused, as 2026-12-16 |
| Rejoin `login_total` p50, `nak-churn`, ms | 55-75 | 55-75 | 55-80 | 2026-12-16 rejoin 62.7-64.0 ms; Nakama is not on the rejoin path |
| Non-`ok` gateway auth observations | 0 | 0 | 0 | valid Nakama tokens, one game |

The working hypothesis: **Nakama adds tens of milliseconds to a first login and moves nothing on
the gateway side.** **[WRONG for the first half: the median difference is under 5 ms at 25 and 50; section 7 row 2]** A Nakama mean share under 5 ms at every level would make the hypothesis wrong
(a TLS handshake alone exceeds that), as would gateway auth p99 in a `nak-*` cell above twice its
control. **[WRONG for the second half in one cell: `g6n-nak-churn-p25-r1-20261223T102203Z` reads 15.25 ms against its control `g6n-pre-ramp-p25-r1-20261223T101159Z` at 4.88 ms, ratio 3.13; the other four valid `nak-*` cells read 0.97 to 1.02; section 7 row 5]**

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

---

*Everything below was written after the runs. Every number is read from the raw files in
`backend/loadtest/results/2026-12-23-g6-nakama-login/26c4933/` (`python driver.py analyze` in the
helper directory recomputes them into `summary.json` there). Sections 1-3 are unchanged except for
the **[WRONG: ...]** marks.*

**Outcome: INCONCLUSIVE at 100 players, RESULT at 25 and 50.** By rule 3.5 the record as a whole is
INCONCLUSIVE: the only `nak-ramp` cell at 100 is INVALID (host saturation, rule 3.6 item 6), so there
is no valid pair at 100. Gateway auth with Nakama-minted tokens: **PASS** in all 5 valid `nak-*`
cells. Only round 1 ran; round 2 is NOT_RUN except its first control.

## 4. Session facts

### 4.1 Order of commits and VM actions (UTC)

| When | What |
|---|---|
| 09:17:53Z | Pre-registration `26c49338` (sections 1-3), before any VM action |
| 09:32-10:07Z | Helper commits `774440c9`, `f555ef72`, `cd171bbf`, `3495e14d`, `e2fdace6`, `18872373`; all before the first cell (10:10:03Z). The last four were made after the hold was taken, to fix setup failures that stopped before any tenant came up or any cell ran (4.3 D2-D4) |
| 09:48:06Z | Generator binary built at `f555ef72` (clean loadtest tree), sha256 `041433cf...1dc482` (`build-metadata.txt`); the same binary for every cell |
| 09:45-09:58Z | Slot opened; `prepare` refused while `cd.yml` run `51301132084` (PR #652 merge) was in progress; it completed 09:58:17Z (D1) |
| **09:59:41Z** | **Deploy hold set** (`task=g6-nakama-login`, expiry 11:15:00Z) |
| 10:08:26Z | Tenant `g6nl-01` up (slot 1, port block 20100-20117) |
| 10:08:38Z | Generator started from `stopped` |
| 10:10:03Z - 10:47:56Z | Cells (5.1) |
| 10:50Z | Cutoff: 8 round-2 cells NOT_RUN |
| **10:55:52Z** | **Deploy hold cleared** |
| 10:58:47Z | Tenant containers, networks and named volumes (bot accounts) gone (section 11) |
| 11:00:12Z | Generator verified `stopped` |
| 11:01:00Z | All five temporary security-group rules revoked, 0 remaining (`cleanup/rules.json`) |

### 4.2 Object as read at the session

- Tenant images (read on the VM, `server/session/images.txt`): game server `sha256:b8769114...ca92ab`
  and gateway `sha256:d6bef14e...e69d77c`, both revision `2a109c4ff3d0b49a24fb97da137511f661554f8f`
  (the manual stack's `:dev` tags after CD run `51301132084`); `heroiclabs/nakama:3.40.0`
  `sha256:92fb184e...c78cd`; `nakama.so` sha256 `a67abd7b...9c5ab` copied from the manual stack.
- Gateway limiter env in the tenant: `GATEWAY_CONN_RATE_PER_MIN=0`, `GATEWAY_CONN_BURST=10`
  (`server/session/gateway-limiter-env.txt`); `gateway_rate_limited_total{reason="connection"}` moved 0
  in every cell.
- Every tenant container kept its id and `StartedAt`, `restarts=0`, `oom=false`, before and after
  every cell (`containers-diff.txt` = `same` in all 12 runs).
- Nakama accounts in the tenant's meta database: 1 before the first cell (Nakama's system user), 376
  after the last: 375 bot accounts, all removed with the volume (section 11).
- CD: two `cd.yml` runs (`51307150683`, `51310260492`) were in progress during several cells; their
  "Deploy to ...", "Deploy manual rpg-mmo-meta" and "Chain test-cloud deploy" jobs were **skipped by
  the hold** and nothing was deployed to the VM, so rule 3.6 item 5 does not apply.

### 4.3 Departures from sections 2-3, and why

| # | Planned | Done | Why |
|---|---|---|---|
| D1 | Hold at 09:45Z | Hold at 09:59:41Z | `cd.yml` in progress; the driver refuses to take the hold during CD |
| D2 | `setup` in one pass | Three failed setup attempts before the tenant came up, each fixed by a helper commit before any cell: a `docker image inspect` template on label-less images (`cd171bbf`, `3495e14d`); a port collision with a live tenant registered in another state directory, which the tenant scripts' own isolation preflight refused ("nothing written or started"), fixed by placeholder reservations in the session registry (`e2fdace6`); a container template on containers without health checks (`18872373`) | first use of the tenant scripts with a session-local state directory on a host that already runs a tenant |
| D3 | Results in `2026-12-23-g6-nakama-login-<sha>/` | `2026-12-23-g6-nakama-login/26c4933/` | owned-path change from the run lead before data |
| D4 | One `cells` process | The background driver was killed by the workstation's memory-pressure reaper at 10:15Z during `nak-ramp-p25-r1-20261223T101419Z` (the load itself finished, exit 0). That cell is **INVALID** (its after-scrape was taken by hand 4 min late; `INVALID.txt`) and was re-run as `nak-ramp-p25-r1-20261223T101948Z`. The run lead approved resuming in the foreground; `driver.py` got a per-call cell budget (`G6NL_MAX_CELLS`) | workstation out of memory, not a VM or harness failure |
| D5 | -- | `analyze.py` changed after data (and `driver.py audit`: its key-material pattern no longer matches its own source): reads `.gz` evidence (the fetch compresses files over 500 kB; `result.json` of churn cells), honours `INVALID.txt`, and reads the Nakama summaries (5.3). No figure definition of 3.2 changed | the first churn cell read "no result.json" because of the compression |
| D6 | Tenant removal by `tenant.sh purge` | `stop` and `deprovision` succeeded; `purge --waiver` failed with `[Errno 13] Permission denied: '/var/backups/rpg-mmo-tenants/g6nl-01'` (the directory does not exist and its root-owned parent is unreadable to the operator user) and removed nothing. The three named volumes of project `rpg-t-g6nl-01` were then removed with `docker volume rm` after checking no container used them (`cleanup/manual-purge.txt`); no backup of this tenant exists under `/var/backups/rpg-mmo-tenants/` | follow-up for the tenant scripts, out of scope here (section 10) |

## 5. Results: validity before value

### 5.1 Every cell

Host us+sy is the VM's `vmstat` median over the cell (max in brackets); generator CPU median 5-28 %
in every cell (rule 3.6 item 4 not hit). Pre-run host check medians 34-78 %: no wait was triggered.

| Run id | Validity | Host us+sy |
|---|---|---|
| `g6n-idle-p0-r1-20261223T101003Z` | valid (footprint baseline) | 59.5 (88) |
| `g6n-pre-ramp-p25-r1-20261223T101159Z` | valid | 80.0 (98) |
| `g6n-nak-ramp-p25-r1-20261223T101419Z` | **INVALID** (D4) | 71 (98) |
| `g6n-nak-ramp-p25-r1-20261223T101948Z` | valid | 78.0 (97) |
| `g6n-nak-churn-p25-r1-20261223T102203Z` | valid | 78 (99) |
| `g6n-pre-ramp-p50-r1-20261223T102524Z` | valid | 86.0 (100) |
| `g6n-nak-ramp-p50-r1-20261223T102847Z` | valid | 84 (99) |
| `g6n-nak-churn-p50-r1-20261223T103111Z` | valid | 83.0 (100) |
| `g6n-pre-ramp-p100-r1-20261223T103433Z` | valid | 88.5 (101) |
| `g6n-nak-ramp-p100-r1-20261223T103809Z` | **INVALID** (host us+sy median 90.0 >= 90, rule 3.6 item 6) | 90.0 (100) |
| `g6n-nak-churn-p100-r1-20261223T104110Z` | valid | 88 (100) |
| `g6n-pre-ramp-p25-r2-20261223T104601Z` | valid (control, round 2) | 79 (94) |
| `nak-ramp-p25-r2`, `nak-churn-p25-r2`, `pre-ramp-p50-r2`, `nak-ramp-p50-r2`, `nak-churn-p50-r2`, `pre-ramp-p100-r2`, `nak-ramp-p100-r2`, `nak-churn-p100-r2` | **NOT_RUN** (10:50Z cutoff) | - |

Every load cell joined all its bots (25/25, 50/50, 100/100), `failures_by_phase` empty, 0 non-`ok`
gateway auth, 0 Nakama `gateway_token` RPC errors, 0 Nakama `rate limited` log lines (these two zeros are **not proven able to move in this session**: `nakama_Rpc_errors{rpc_id="gateway_token"}` exists in the scrape but was never seen non-zero, and no cell forced a refused call; the `rate limited` line is written by the auth module's `gateway_token` limiter (`backend/nakama/auth/token.go`, `logger.Warn("gateway_token rate limited: user %s", ...)`), by source only, not observed in a log here). Steal median 0.

### 5.2 Gateway auth (server, `result="ok"`, bucket deltas, ms)

| Run id | `ok` | in `le=0.005` | in `le=0.1` | p50 / p95 / p99 |
|---|---|---|---|---|
| `g6n-pre-ramp-p25-r1-20261223T101159Z` | 25 | 25 | 25 (100 %) | 0.74 / 4.38 / 4.88 |
| `g6n-nak-ramp-p25-r1-20261223T101948Z` | 25 | 25 | 25 (100 %) | 0.60 / 3.75 / 4.75 |
| `g6n-nak-churn-p25-r1-20261223T102203Z` | 65 | 64 | 65 (100 %) | 1.68 / 4.76 / 15.25 |
| `g6n-pre-ramp-p50-r1-20261223T102524Z` | 50 | 50 | 50 (100 %) | 0.64 / 4.09 / 4.82 |
| `g6n-nak-ramp-p50-r1-20261223T102847Z` | 50 | 50 | 50 (100 %) | 0.60 / 3.75 / 4.75 |
| `g6n-nak-churn-p50-r1-20261223T103111Z` | 129 | 129 | 129 (100 %) | 0.84 / 4.50 / 4.90 |
| `g6n-pre-ramp-p100-r1-20261223T103433Z` | 100 | 100 | 100 (100 %) | 0.69 / 4.29 / 4.86 |
| `g6n-nak-churn-p100-r1-20261223T104110Z` | 260 | 259 | 260 (100 %) | 0.87 / 4.56 / 4.94 |
| `g6n-pre-ramp-p25-r2-20261223T104601Z` | 25 | 25 | 25 (100 %) | 0.69 / 4.29 / 4.86 |

`nak-*` / `pre-*` p99 ratio, all five valid `nak-*` cells, each against the `pre-ramp` control of the same level in round 1 (`g6n-pre-ramp-p25-r1-20261223T101159Z`, `g6n-pre-ramp-p50-r1-20261223T102524Z`, `g6n-pre-ramp-p100-r1-20261223T103433Z`; p99 from the bucket deltas in the table above):

| `nak-*` cell | p99 ms | control p99 ms | ratio |
|---|---|---|---|
| `g6n-nak-ramp-p25-r1-20261223T101948Z` | 4.75 | 4.88 | 0.97 |
| `g6n-nak-churn-p25-r1-20261223T102203Z` | 15.25 | 4.88 | **3.13** |
| `g6n-nak-ramp-p50-r1-20261223T102847Z` | 4.75 | 4.82 | 0.99 |
| `g6n-nak-churn-p50-r1-20261223T103111Z` | 4.90 | 4.82 | 1.02 |
| `g6n-nak-churn-p100-r1-20261223T104110Z` | 4.94 | 4.86 | 1.02 |

The 3.13 is above the pre-registered bound of 2 (section 3.3). Its p99 rank falls on a single
observation in the 10-25 ms bucket out of 65, so the value is above 10 ms however the bucket is
interpolated; the other 64 observations are at or under 5 ms (64 in `le=0.005`). The gate (`< 100 ms`) is not affected. One cell, one round: this record does not
attribute the observation.

### 5.3 Nakama, server side (Nakama's Prometheus summaries)

Nakama 3.40 exports `nakama_AuthenticateDevice_latency_ms` and `nakama_Rpc_latency_ms{rpc_id="gateway_token"}`
as summaries. Their values are read as **seconds despite the `_ms` suffix**: read as milliseconds,
the device authenticate median would be 4 microseconds, below one Postgres round trip for the account
insert it performs. Counts and sums are cumulative, so the per-cell mean is a delta; the quantiles are
Nakama's own sliding window at the after-scrape, **not bounded to the cell**, and are reported as such.

| Run id | Device auth (create) count / mean ms | window p99 ms | `gateway_token` RPC count / mean ms | window p99 ms |
|---|---|---|---|---|
| `g6n-nak-ramp-p25-r1-20261223T101948Z` | 25 / 5.57 | 14.01 | 25 / 0.43 | 2.21 |
| `g6n-nak-churn-p25-r1-20261223T102203Z` | 25 / 4.71 | 11.77 | 25 / 0.46 | 1.48 |
| `g6n-nak-ramp-p50-r1-20261223T102847Z` | 50 / 5.18 | 10.56 | 50 / 0.51 | 2.74 |
| `g6n-nak-churn-p50-r1-20261223T103111Z` | 50 / 4.68 | 10.07 | 50 / 0.43 | 1.93 |
| `g6n-nak-churn-p100-r1-20261223T104110Z` | 100 / 6.06 | 12.96 | 100 / 0.65 | 2.97 |
| (INVALID `g6n-nak-ramp-p100-r1-20261223T103809Z`) | 100 / 6.42 | 11.42 | 100 / 0.70 | 2.75 |

`pre-*` cells: 0 device auths, 0 `gateway_token` calls (the zero can move: every `nak-*` cell moved it
by exactly its player count). Churn rejoins did not call Nakama (2.3): the counts equal the initial
logins.

### 5.4 Nakama share of `login_total` (client, initial logins, record 3.2)

`login_total` initial, ms, p50 / p95 / p99 (nearest rank; one sample per bot):

| Level | `pre-ramp` (control) | `nak-ramp` | difference nak - pre (p50 / p95 / p99) |
|---|---|---|---|
| 25 | 51.3 / 84.8 / 87.3 `g6n-pre-ramp-p25-r1-20261223T101159Z` | 56.0 / 71.2 / 73.4 `g6n-nak-ramp-p25-r1-20261223T101948Z` | **+4.65 / -13.61 / -13.87** |
| 50 | 49.1 / 81.2 / 83.0 `g6n-pre-ramp-p50-r1-20261223T102524Z` | 45.3 / 202.4 / 357.8 `g6n-nak-ramp-p50-r1-20261223T102847Z` | **-3.86 / +121.21 / +274.82** |
| 100 | 54.5 / 89.9 / 100.4 `g6n-pre-ramp-p100-r1-20261223T103433Z` | INVALID (61.6 / 173.4 / 556.5, not counted) | **no valid pair** |

Control drift: the two 25-player controls (`r1` 10:11Z, `r2` 10:46Z) read 51.3 / 84.8 / 87.3 and
53.1 / 87.9 / 91.9: 1.8 / 3.1 / 4.6 ms apart with no Nakama on either path. The 25- and 50-player p50
differences (+4.65, -3.86 ms) are of that size. Nakama churn cells (initial logins, not paired):
44.8 / 79.5 / 81.5 at 25, 50.6 / 80.4 / 86.7 at 50, 71.0 / 246.0 / 354.1 at 100.

Churn rejoins (no Nakama on the path): 40/40, 79/79 and 160/160 rejoined; rejoin `login_total` p50
63.2, 61.9 and 61.8 ms at 25, 50 and 100 (p99 71.1, 71.4, 203.5).

## 6. Attribution

- **Nakama's own work is about 5 ms per first login** (device authenticate with account creation,
  mean 4.68-6.06 ms server side, 5.3) **plus about 0.5 ms for `gateway_token`**. The client sees it
  as a median difference that cannot be told apart from session drift at 25 and 50 (5.4): the
  Nakama leg's median cost is below this setup's resolution, which is a few ms.
- **The tail is where Nakama shows.** At 50 the `nak-ramp` p95 / p99 sit 121 / 275 ms above the
  control while the gateway auth tail did not move (5.2, ratio 0.99) and Nakama's server-side window
  p99 stays 10-14 ms. The extra tail therefore lies outside both servers' handler time: in the
  client's new HTTPS connections to Nakama (TLS handshake and accept on a 1-vCPU Nakama container on
  a host at 84 % us+sy), or in host scheduling. This record cannot separate the two (no per-phase
  Nakama timing on the client, 2.3). One cell per level; the 25-player pair shows no such tail.
- The busy host (us+sy 78-90 % in load cells, 59.5 % idle) is a co-tenant load the generator and the
  tenant shared with other lanes; it binds the 100-player Nakama ramp (INVALID) and is a likely
  contributor to every tail here.

## 7. Expected versus measured

| # | Expectation (3.3) | Measured | |
|---|---|---|---|
| 1 | Nakama mean share (3.2 b) 8-60 ms | residuals -6.34 to -41.82 ms in every cell, Nakama and control alike | **WRONG (method)**: `join` (KCP dial to `MsgJoinTokenResp`) and `in_world` (`MsgJoinToken` sent to first snapshot) overlap, so the sum of phase means exceeds `login_total`, and the overlap varies with load (-7.7 to -12.0 ms in the three controls). The residual is not a gap, and its nak - pre difference (+3.79 ms at 25, -14.24 ms at 50) is not reported as a Nakama share |
| 2 | `login_total` p50 difference 8-40 ms | +4.65 (25), -3.86 (50) ms | **WRONG**: Nakama's server-side cost is about 5-6 ms (5.3) and within control drift |
| 3 | p99 difference <= 120 ms | -13.87 (25), +274.82 (50) | **WRONG at 50** |
| 4 | Gateway auth `ok` p99 <= 10 / 25 ms, 100 % in `le=0.1` | 4.75-15.25 ms, 100 % | **WRONG at 25**: `g6n-nak-churn-p25-r1-20261223T102203Z` reads 15.25 ms against <= 10 ms (one observation of 65 in the 10-25 ms bucket); the other four valid `nak-*` cells read 4.75-4.94 ms and meet the row; 100 % in `le=0.1` as expected; the gate is unaffected |
| 5 | nak/pre auth p99 ratio <= 2 | 0.97 (25 ramp), 3.13 (25 churn), 0.99 (50 ramp), 1.02 (50 churn), 1.02 (100 churn) | **WRONG at 25 churn**: 3.13 against `g6n-pre-ramp-p25-r1-20261223T101159Z` (one observation of 65, row 4); as expected in the other four valid cells. This also meets the falsifier of the second half of the hypothesis (3.3), so the hypothesis is marked WRONG for that half in one cell |
| 6 | Login failures 0; churn rejoins all | 0; 279/279 | as expected |
| 7 | Rejoin `login_total` p50 55-80 ms | 61.8-63.2 ms | as expected |
| 8 | `pre-ramp` `login_total` p50 30-90 ms | 49.1-54.5 ms | as expected |

## 8. Gate readings

- **G6 gateway auth `< 100 ms` with Nakama-minted tokens: PASS** in 5 of 5 valid `nak-*` cells
  (`g6n-nak-ramp-p25-r1-20261223T101948Z`, `g6n-nak-churn-p25-r1-20261223T102203Z`,
  `g6n-nak-ramp-p50-r1-20261223T102847Z`, `g6n-nak-churn-p50-r1-20261223T103111Z`,
  `g6n-nak-churn-p100-r1-20261223T104110Z`): 529 of 529 `ok` observations in `le=0.1`, 527 at or under
  5 ms, 0 non-`ok`. One round only.
- **Nakama login latency (no target):** first-login Nakama server time 4.68-6.06 ms (device auth,
  mean) + 0.43-0.65 ms (`gateway_token`, mean); client `login_total` median difference against the
  same-session pre-signed control +4.65 ms (25) and -3.86 ms (50), inside the 1.8 ms / 4.6 ms control
  drift; p99 difference -13.87 ms (25) and +274.82 ms (50). **No valid reading at 100.**

## 9. What this record still cannot conclude

Everything in 3.7 stands: no WAN path, one source address with the limiter off, not the Unity
client's login, no returning-user login (every first login created an account; rejoins reused the
token), no Nakama capacity. In addition: one round, so no run-to-run spread for any Nakama cell; no
valid 100-player pair; the host was busy (78-90 % us+sy) in every load cell.

## 10. Follow-ups (not done here)

- `tenant.sh purge` fails for an operator without read access to `/var/backups/rpg-mmo-tenants`
  when the tenant never had a backup (D6). Owner: server-ops.
- The loadtest has no client-side Nakama phase timing (`token` acquisition is inside `login_total`
  only); a `nakama_device_auth` / `nakama_gateway_token` lifecycle phase would make 5.4 a direct
  reading instead of a difference. And `join` / `in_world` overlap by design, which the README
  could state.
- A second round, a 100-player pair on a quieter host, and a returning-user login (same device id,
  refreshed gateway token on rejoin).

## 11. Clean-up evidence

`cleanup/hosts.txt`, `cleanup/manual-purge.txt`, `cleanup/hold.txt`, `cleanup/rules.json`,
`cleanup/generator-stop.json`, `cleanup/verify.txt`. Tenant containers 0, volumes 0, networks 0
(10:58:47Z); session directories on both hosts and the `/dev/shm` identity removed; hold cleared
10:55:52Z; generator `stopped` 11:00:12Z; temporary rules: 3 tenant ingress rules and 2 operator SSH
rules created, 0 remaining at 11:01:00Z. `verify-cleanup` listed one error, "ssh-server rule remains",
because it needs SSH and ran before that rule was revoked; the revocation that followed reads 0
remaining.
