# G6 Nakama login under load, round 2: `-auth nakama` against a pre-signed control on a throwaway tenant stack, separate-host generator (record 2026-12-25)

**Status: RECORD WRITTEN BEFORE ANY RUN.** Sections 1-3 and the helper scripts
([`2026-12-25-g6-nakama-login-r2/`](2026-12-25-g6-nakama-login-r2/)) are committed before any VM or AWS
action of this session (no hold, no generator start, no tenant provisioned at commit time); the commit
that adds them is the proof of order. Sections 4 and later are added after the runs and must not change
sections 1-3 except to mark wrong expectations with **[WRONG: ...]** pointing at the results. A change
to the helpers after data is listed as a deviation with its reason.

This record repeats [`2026-12-23-g6-nakama-login.md`](2026-12-23-g6-nakama-login.md) (the "first record";
never edited here) with the object unchanged and the gaps closed. It is not a replacement: the first
record's cells stay evidence, and no figure of this record is pooled with them (3.2).

## 1. Claim under test

`READINESS-GATES.md` G6 lists "Nakama login under load". The first record gave a result at 25 and 50
players and **INCONCLUSIVE at 100**: its only `nak-ramp` cell at 100 was INVALID (host us+sy median 90.0,
rule 3.6 item 6, `g6n-nak-ramp-p100-r1-20261223T103809Z`), so no valid pair exists at 100; only one round
ran, so there is no run-to-run spread for any Nakama cell; and its gateway auth tail showed one
observation above its pre-registered bound (`g6n-nak-churn-p25-r1-20261223T102203Z`, 15.25 ms, ratio 3.13)
that one cell could not attribute.

Questions (the first record's three, plus what it left open):

1. **Nakama share of login latency.** With `-auth nakama` every bot first calls Nakama
   (`POST /v2/account/authenticate/device?create=true`, then `POST /v2/rpc/gateway_token`,
   `backend/loadtest/load/auth.go`) and then logs in through the gateway as the pre-signed path does.
   How many milliseconds does the Nakama leg add to `login_total` at 25, 50 and **100** players, as a
   **difference against a pre-signed control cell of the same level on the same stack in the same
   session**, with **a valid pair at 100** and **two rounds** so each level has a spread?
2. **Gateway auth with Nakama-minted tokens.** Does `gateway_auth_duration_seconds{result="ok"}` stay
   within the G6 gate (`< 100 ms`, decided by counts in `le="0.1"`) when the tokens come from Nakama,
   and does the tail seen once at 25 players (first record, 5.2) repeat?
3. **Login success.** Do all initial logins and churn rejoins succeed with Nakama on the path?

No player-count ceiling and no Nakama capacity is claimed (ADR-7). Nakama login latency has **no
target** in `READINESS-GATES.md`; it is reported, not judged.

## 2. Object measured

### 2.1 Stack under test: one throwaway tenant, provisioned by the real scripts

Unchanged from the first record (2.1) except where the table says so. Bot accounts never land in a
shared meta database: **one throwaway tenant `g6nl-02`**, provisioned by `backend/deploy/tenant/tenant.sh`
on the shared cloud test VM, with its own Nakama, meta Postgres, game Postgres, Redis, gateway and one
map server (the Starter shape, `2026-12-17-tenant-density.md` 2.1). The shared `rpg-mmo-meta` stack,
`rpg-tc-*`, `studio-hub-*` and the monitoring stack are not touched, restarted or deployed.

| | |
|---|---|
| Scripts | A `git archive` of `backend/deploy` at the commit that adds the helpers, unpacked into a session directory on the VM (`/home/ubuntu/g6-nakama-login-r2-20261225`). `TENANT_STATE_DIR` points into that session directory. The session registry is seeded from a read-only copy of the host's live tenant registry plus placeholder rows for every 100-port block that publishes a port (first record D2, kept). `modules/nakama.so` is copied (read only) from the manual stack's checkout; its sha256 is recorded, and the session refuses if the manual stack does not run `heroiclabs/nakama:3.40.0`. |
| Provision | `tenant.sh provision g6nl-02` (dry run, then `--apply`), TLS on with `--tls-host <server private address>`, sealed on; `tenant.sh endpoint g6nl-02 --host <server private address> --apply` (no `--firewall`); `tenant.sh start g6nl-02 --apply`. |
| Images | The compose default tags `rpg-mmo/gameserver-dotnet:dev` and `rpg-mmo/gateway:dev` already on the VM, `heroiclabs/nakama:3.40.0`, `postgres:16.4-alpine`, `redis:7.4-alpine`. Nothing is built or pulled; image ids and revision labels are recorded (`session/images.txt`) and compared with the first record's. |
| Declared deviation: limiter | `GATEWAY_CONN_RATE_PER_MIN=0` in the throwaway tenant's env file before `start`, verified by the container env and the startup log (`"conn_limit":false`); as the first record and `2026-12-16-g6-gateway-leg.md` 2.2. The limiter runs before `MsgAuth`, outside the auth interval. |
| Other config | Compose defaults: `map_01`, capacity 100, `SIM_CRITICAL_HZ` 60, `SIM_WORLD_HZ` 15, enemies on (budget 300), Postgres player store, Redis registry, `GAMES` empty. Nakama: one instance, default `auth` module config (`gateway_token` rate limit 0.2/s per user with a burst; each bot is its own user). |
| Accounts removed afterwards | `tenant.sh stop`, `deprovision` (both `--apply`), then `purge --waiver g6nl-r2-20261225-test-tenant --apply`. **First record D6 is handled in advance:** `purge` failed there with `[Errno 13] Permission denied: '/var/backups/rpg-mmo-tenants/g6nl-01'` and removed nothing. If `purge` fails again, `server-arm.sh manual_purge` runs the documented fallback: refuse unless the compose project `rpg-t-g6nl-02` has **0 containers in any state** and **no container mounts the volume** (the no-user check), then `docker volume rm` of only the volumes labelled `com.docker.compose.project=rpg-t-g6nl-02` whose name starts with `rpg-t-g6nl-02_` (the three named volumes; meta Postgres holds every bot account), and the project's networks. The commands and their output go to `session/manual-purge.txt`. The verify step lists containers, volumes and networks matching `rpg-t-g6nl-02*` and must print none. This is a planned path, not a deviation, when the log shows the same Errno 13. |
| Server host | The shared VM (`m7i-flex.large`, 2 vCPU), **busy**: the first record's load cells read 78-90 % us+sy (59.5 % idle). The record does not wait for a quiet host (3.6); every Nakama cell is paired with a pre-signed control in the same round, and host CPU is recorded per cell. |
| Generator | The separate-host generator instance (`c7i-flex.large`, same VPC and AZ), started from `stopped` only for the run window, stopped at cleanup and verified `stopped` with `describe-instances`; never terminated. |
| Generator binary | **Reused, not rebuilt** (parent instruction): the first record's binary, `$TEMP/g6nl-20261223-loadtest`, sha256 `041433cfce8d26bab367eb001ba537b4941cfe06914030a8e1872d711e1dc482`, built at `f555ef727ce82ce546c2d925f948fb662ace4bdd` from a clean loadtest tree with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath ./cmd/loadtest`. `driver.py build` compares the sha256 and requires `git diff --quiet f555ef72 HEAD -- backend/loadtest backend/shared ':(exclude)backend/loadtest/results'` to be empty (source identity, verified by the task lead before this record: empty), then writes `build-metadata.txt` with both results and `go version -m`. The same binary for every cell. |
| Network | One temporary ingress rule set on the server's security group: TCP and UDP on the tenant's port block from the generator's private `/32` only, description `temp g6-nakama-login-r2 2026-12-25`, revoked at cleanup and the revocation verified. Gateway hop TCP + TLS to `<private address>:<base+0>`, certificate verified against the tenant's own `tls.crt` (`-gateway-ca`); Nakama HTTPS to `<private address>:<base+8>` with the same certificate through `SSL_CERT_FILE`; gameplay KCP/UDP to the gateway's `ServerAddr`. Metrics are on the tenant's loopback ports and scraped **on the VM** before and after each cell. |
| Secrets | The throwaway tenant's `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `TRANSPORT_KEY` and `NAKAMA_SERVER_KEY` reach the generator in a mode-0600 env file over SSH, never in argv, never printed, shredded at cleanup. The shared stack's `.env` is never read. |
| Slot | **2026-12-24 18:50Z to 20:35Z (hard end), confirmed by the run lead**; last cell start 20:05Z; cleanup finished by 20:35Z. The times are **driver arguments** (`--slot-start`, `--slot-end`, `--last-cell`), stored in `session-state.json` at `prepare`, not constants. The record file carries the 2026-12-25 name given by the task; run ids carry the real UTC stamp of each cell (`20261224T...`). |
| Deploy hold and CI runners | **No window-long hold and no runner pause** (parent rule). The hold is **per cell**: `driver.py` sets `backend/deploy/deploy-hold.sh`-format hold `owner=g6-nakama-login-r2 task=g6-nakama-login-r2:<run id>` with `expires` now + 15 min **only when** no other hold exists and `pgrep -u ghrunner -x Runner.Worker` reads 0; the `ci-runner-gate` then pauses the idle runners (`.paused` marker) for the cell; the hold is cleared right after the cell and the runner units are checked active again (up to 45 s). If a Worker runs or another lane holds, the cell runs **without** our hold (`unheld`: reported, not invalid; host load lands on both arms and rule 3.6 item 6 applies). Run lead hold-start and hold-clear times are printed per cell. `cd.yml` runs are recorded before and after each cell; a cell waits up to 300 s for an in-progress `cd.yml` run to finish before it starts. |

### 2.2 Generator invocation

Unchanged from the first record (`gen-arm.sh`):

```
loadtest -join gateway -gateway-addr <private>:<base+0> -gateway-tls -gateway-ca tls.crt \
  -auth <nakama|presigned> -nakama-url https://<private>:<base+8> \
  -sealed -encoding proto -movement cluster -players <N> -ramp 10 -tick-rate 15 \
  -warmup 10s -duration <D> -baseline-entities 300 -map-id map_01 \
  -gateway-metrics '' -gameserver-metrics '' -run-id <run id> -json result.json [churn flags]
```

Ramp cells `-duration 60s`. Churn cells `-duration 120s -churn-mode graceful -churn-interval <I>
-churn-offline 5s -churn-hold 30s` with `I` = 3s / 1.5s / 0.75s at 25 / 50 / 100.

### 2.3 What `-auth nakama` exercises (read from the code, as in the first record)

- `beginLifecycle` runs **before** `acquireToken`, so an **initial** attempt's `login_total` spans
  Nakama device auth + `gateway_token` RPC + gateway dial ... in-world; with `-auth presigned` the same
  interval holds an HS256 sign (microseconds).
- Every initial login uses a **new random device id with `create=true`**: a first login (account
  creation), not a returning user's.
- **Churn rejoins reuse the JWT**: `rejoin` attempts do not call Nakama.
- `join` (KCP dial to `MsgJoinTokenResp`) and `in_world` (`MsgJoinToken` sent to first snapshot)
  **overlap** (first record, section 7 row 1), so the phase means do not sum to `login_total`.

### 2.4 Instruments

As the first record (2.4), with these additions:

| Quantity | Instrument |
|---|---|
| Nakama server side | `nakama_AuthenticateDevice_latency_ms` and `nakama_Rpc_latency_ms{rpc_id="gateway_token"}` summaries, count and sum deltas per cell; **values are seconds despite the `_ms` suffix** (first record 5.3). Quantiles are Nakama's sliding window at the after-scrape, not bounded to the cell, and are reported as such. `nakama_Rpc_errors{rpc_id="gateway_token"}` delta. |
| Runner state per cell | `runner/<run id>.json` (via `analyze.py` field `runner`): before the cell the per-unit `is-active`, the `ci-runner-gate` `.paused` marker and the `Runner.Worker` count; whether our hold (marker) was set and why not; the same after the hold was set and after it was cleared (`restored_ok`); `cd.yml` runs before and after. Plus the **driver process** state per cell (pid, free and total memory, memory load, `G6NL_MAX_CELLS`), because the first record's D4 was a workstation reaper killing the driver. |
| Validity | tenant container ids, `StartedAt`, `RestartCount` before and after; game server `/status` `players_online` and `connections` 0 at start; host `vmstat 1` on the VM (us+sy, steal) and on the generator; generator `journalctl` for networkd/apt. |

### 2.5 What changed from the first record (D1-D6)

| First record | Here |
|---|---|
| D1 hold taken late because `cd.yml` was running | no window hold; each cell waits up to 300 s for CD, then runs and records it |
| D2 three setup failures (image template on label-less images, port collision with a tenant of another state directory, container template on containers without health checks) | the final first-record fixes are in the copied `server-arm.sh` (`images.txt` template, placeholder port reservations in the session registry, container template without health); first use is the dry run of `setup`, no tenant is up before it passes |
| D3 results directory renamed | `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/<short sha of the pre-registration commit>/` (approved) |
| D4 driver killed by the workstation's memory reaper | `cells` runs in the foreground and is resumable from `session-state.json`; per-call budget `G6NL_MAX_CELLS` kept; driver process state is recorded per cell; a cell whose after-scrape was not taken in sequence is INVALID, not patched by hand |
| D5 `analyze.py` changed after data (`.gz` evidence, `INVALID.txt`, Nakama summaries) | all three are in `analyze.py` before the first cell; the self-test runs offline |
| D6 `purge` failed with Errno 13 | planned fallback with a no-user check (2.1) |

## 3. Expected values (written before the run)

### 3.1 Cells, order and run ids

Run id `g6n2-<arm>-p<N>-r<n>-<UTC YYYYMMDDTHHMMSSZ>`, arm one of `pre-ramp` (pre-signed control),
`nak-ramp`, `nak-churn`; plus `g6n2-idle-p0-r1-*` (60 s of samplers, no generator). A re-run keeps its
round number and gets a new stamp.

Order (priority order; a cell not started by the **`--last-cell` argument (20:05Z)** is NOT_RUN):

1. idle;
2. round 1: **100** (`pre-ramp`, `nak-ramp`, `nak-churn`), then 50, then 25;
3. round 2: the same nine cells in the same order.

18 load cells (12 Nakama, 6 pre-signed controls) are the full plan. The 100-player pair comes first in
each round so a valid pair at 100 is obtained before the slot runs short. **An INVALID `pre-ramp` or
`nak-ramp` at 100 is re-run at once (one extra attempt, same round, new run id)**; the invalid cell
stays listed. Other INVALID cells are re-run after the order only if time remains. A cell starts only
when the game server reads `players_online` 0 and `connections` 0. The tenant is not restarted between
cells; Nakama accounts accumulate (up to 350 per round) and the count before each cell is recorded.

**Expected coverage:** a cell takes about 3.5 min in the first record plus about 1.5 min for the
per-cell hold and runner check, so about 5 min; from a first cell at roughly 19:10Z the 20:05Z cutoff
leaves room for about 11 cells. Expected: round 1 complete (nine cells), the round 2 triple at 100,
and part of the round 2 triples at 50 and 25. The rest is NOT_RUN and listed. **Falsifier:** fewer than
nine cells started (round 1 incomplete) means the setup or the per-cell hold took far more time than planned.

### 3.2 How the Nakama share is computed (fixed now; (b) revised after the first record)

- **(a) Quantile difference, ms:** `login_total` initial p50 / p95 / p99 of `nak-ramp-pN-rK` minus the
  same quantile of `pre-ramp-pN-rK` (same N, same round). Reported per round; never pooled across
  rounds or with the first record.
- **(b) Mean split, ms** (replaces the first record's phase-sum residual, which **did not decompose**:
  `join` and `in_world` overlap, first record section 7 row 1): for each valid pair with no failed
  initial attempt in either cell,
  `mean_diff = mean(login_total, nak-ramp) - mean(login_total, pre-ramp)` (exact over the same
  attempts), `nakama_server = mean device-auth + mean gateway_token` from Nakama's own summaries
  (count/sum deltas, 2.4), `remainder = mean_diff - nakama_server` (client side TLS handshake, HTTP,
  queueing and scheduling outside Nakama's handler time). The phase-sum residual stays in the
  per-cell output as a diagnostic, never as a share.
- The gateway auth reading in a `nak-*` cell is compared with its own `pre-ramp` control; the
  comparison of p99 is made **between ramp cells** (equal sample counts). A churn cell holds about
  2.5 x as many `ok` observations as its control, so its p99 is compared with the absolute bound only.
- Spread: where both rounds have a valid pair at a level, the two differences are reported side by
  side; their gap is the run-to-run spread. No pooled figure.

### 3.3 Expected values

Basis: the **first record's measured results** (cells `g6n-*-r1-20261223T*`), now that they exist.
Where the first record's expectation was marked WRONG the revision is stated next to it.

| Quantity (initial logins) | 25 | 50 | 100 | Why |
|---|---|---|---|---|
| `login_total` p50 `pre-ramp`, ms | 40-65 | 40-65 | 40-70 | first record 51.3 / 49.1 / 54.5 (2026-12-16: 27-52) |
| `login_total` p95 / p99 `pre-ramp`, ms | 70-110 / 75-130 | 70-110 / 75-130 | 75-130 / 85-170 | first record 84.8 / 87.3, 81.2 / 83.0, 89.9 / 100.4 |
| `login_total` p50 difference nak - pre, ms | -8 to +15 (central +5) | -8 to +15 (central +5) | -8 to +20 (central +6) | first record **+4.65 and -3.86**; its first-round expectation of 8-40 was **WRONG** (the Nakama leg's median cost is about 5-6 ms server side, within the 1.8-4.6 ms control drift) |
| `login_total` p99 difference nak - pre, ms | -30 to +120 | -30 to +300 | 0 to +450 | first record -13.87 and **+274.82**; its first-round bound of <= 120 was **WRONG at 50**. The tail is host and TLS-handshake dependent; at 100 the invalid cell read +456 and the churn cell's initial p99 was 354 ms |
| Nakama server-side mean: device auth (create), ms | 4-8 | 4-8 | 5-10 | first record 4.68-6.42 (rises with level) |
| Nakama server-side mean: `gateway_token`, ms | 0.3-0.9 | 0.3-0.9 | 0.4-1.2 | first record 0.43-0.70 |
| Mean split (3.2 b): `mean_diff` / remainder | `mean_diff` 0-25; remainder 0-20 | 0-30; 0-25 | 0-50; 0-45 | the first-round residual method is dropped. The remainder is expected to be the larger part of `mean_diff` at 50 and 100, as the first record's tail attribution suggests |
| Gateway auth `ok` p99, server, ramp cells, both arms, ms | <= 10 | <= 10 | <= 10 | first record 4.75-4.94 in 8 of 9 cells (bucket-limited: the `le=0.005` bucket holds almost all); the one 15.25 ms cell was a churn cell |
| Gateway auth `ok` p99, churn cells, ms | <= 25 | <= 25 | <= 25 | first record: one observation of 65 reached the 10-25 ms bucket at 25; at most one such observation per cell is expected |
| Share of `ok` auth in `le="0.1"`, both arms | 100 % | 100 % | >= 99 % | the gate; first record 100 % in 529 of 529 |
| `nak-ramp` / `pre-ramp` gateway auth p99 ratio (ramp pairs only) | <= 2 | <= 2 | <= 2 | first record 0.97, 0.99; **[the first record's churn ratio of 3.13 is not carried: churn cells are judged by the absolute bound above]** |
| Login failures (`failures_by_phase` sum) | 0 | 0 | 0 | first record 0 in every cell |
| Churn rejoins OK / drops | all | all | all | first record 279/279 |
| Rejoin `login_total` p50, `nak-churn`, ms | 55-72 | 55-72 | 55-72 | first record 63.2 / 61.9 / 61.8; Nakama is not on the rejoin path |
| Non-`ok` gateway auth observations | 0 | 0 | 0 | valid Nakama tokens, one game |
| Host us+sy median in load cells, % (VM) | 65-90 | 65-90 | 75-95 | first record 78-90 (59.5 idle) with CI runners running; the per-cell hold pauses idle runners, so a few points lower are expected where it is set |
| Nakama `gateway_token` RPC errors / `rate limited` log lines | 0 / 0 | 0 / 0 | 0 / 0 | first record 0; the zeros are still **not proven able to move** (no cell forces a refused call) |

**Cells valid at 100.** Expected: at least one valid `pre-ramp` / `nak-ramp` pair at 100 in at least
one round (the first record's 100-player `nak-ramp` read exactly 90.0 % against the >= 90 bound, with
no runner pause). **Falsifier:** no valid pair at 100 in either round after the immediate re-runs;
the record is then INCONCLUSIVE at 100 again (3.5).

The working hypothesis, revised: **Nakama adds about 5-10 ms to a first login at the median (not tens
of ms) and a heavy, host-dependent tail that grows with the level, and moves nothing at the gateway
side in ramp cells.** It is falsified at the median by a p50 difference outside -8 to +20 ms in a valid
pair, in the tail by a p99 difference above the bands in the table, and for the gateway side by a
`nak-ramp` p99 above twice its `pre-ramp` control or a `nak-*` p99 above the absolute bounds.

### 3.4 Control arm and bounds

- **Control:** `pre-ramp` at the same N in the same round, same tenant, same generator binary,
  differing in one thing: where the token comes from. The idle cell is the footprint baseline.
- **Absolute bounds:** gateway auth p99 `< 100 ms` (G6 gate, unchanged, decided by counts in
  `le="0.1"`); generator median CPU < 70 %; tenant containers within their memory limits, none
  restarted or OOM-killed.

### 3.5 Verdict rules

- **Gateway auth with Nakama tokens:** PASS if every valid `nak-*` cell has >= 99 % of `ok` auth in
  `le="0.1"` and 0 auth failures; FAIL if a valid one does not (an issue is filed with run ids and
  bucket deltas; no code is changed here); NOT DECIDED if a level has no valid `nak-*` cell.
- **Nakama login latency:** no target; reported as (a) and (b) with run ids per level and round.
- **Outcome of the record:** RESULT if at least one valid `nak-ramp` / `pre-ramp` pair exists at every
  level (25, 50, 100); INCONCLUSIVE with reasons otherwise; INVALID cells excluded and listed. Two
  valid pairs at a level (one per round) are needed to state a spread; with one, the level has no spread.

### 3.6 Validity (read before any value)

A cell is INVALID (kept as evidence, excluded) when:

1. a tenant container restarted or changed (`StartedAt`, `RestartCount`, image id) inside it;
2. the game server did not read 0 players and 0 connections at the start, or the loadtest's own
   validity check reads INVALID;
3. `gateway_rate_limited_total{reason="connection"}` moved (the limiter override did not apply);
4. the generator's network restarted, an apt unit ran, or the generator ran at >= 70 % median CPU;
5. a `cd.yml` run did real work on the VM inside the cell (a deploy, not a skipped job), another
   lane's hold was set during it, or the per-cell hold of this task was not cleared right after the
   previous cell; a cell that ran `unheld` because a Worker was running is **valid** and flagged;
6. **host saturation:** VM `vmstat` us+sy median over the cell >= 90 %, or steal median >= 10 %
   (unchanged from the first record, so its INVALID cell and these cells are judged alike);
7. a cell whose after-scrape or evidence was not taken by the driver in sequence (the first record's
   D4), or whose driver process died inside it.

**Pre-run host check.** Before each cell the driver samples 15 s of VM `vmstat 1`. It does **not** wait
for a quiet host. It waits up to 60 s only when that median us+sy is >= 90 %, then runs anyway, and the
cell is judged by rule 6. Every cell reports its pre-run and in-cell host us+sy median and max beside
its figures; a pair whose two cells differ by more than 25 points of host us+sy median is flagged
`host-unpaired` and its difference is reported but marked.

### 3.7 What this record cannot conclude, decided in advance

- **WAN:** generator and server are in one VPC; every RTT is sub-millisecond to a few ms.
- **Many source addresses with the limiter on:** one source address, limiter off (2.1).
- **The Unity client's login path** (its Nakama SDK, session restore, its own TLS stack).
- **Returning-user login:** every initial login creates an account; device auth of an existing device
  and a refresh of the gateway token on reconnect are not exercised (2.3).
- **Nakama capacity or a login-rate ceiling:** one ramp rate (10/s), one Nakama instance on a busy
  shared host. Nothing here sizes Nakama.
- A production-sized meta database: the tenant starts empty.
- **Where the tail lives** (Nakama TLS accept, client, host scheduling): the loadtest has no client
  side Nakama phase timing (first record, section 10); the mean split (3.2 b) separates server handler
  time from the rest and nothing finer.
- A different host: the same shared VM, a different day and runner mix; round to round spread, not host
  to host.
- G4 and G5 are not touched by this record.

### 3.8 Confidentiality

Every fetched file passes a mask (dotted IPv4 to `<addr>`, every secret value to `<secret>`); the audit
step greps the results directory, the helpers and this record for IPv4 addresses, instance, security
group, subnet and VPC ids, internal host names and the key path, and must print zero hits before the
commit. No price is written.
