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

## 4. Session facts

**Status after the run: RESULT** (3.5): at least one valid `nak-ramp` / `pre-ramp` pair exists at each of 25, 50 and 100 players,
the first valid 100-player pair. Sections 1-3 above are unchanged; wrong expectations are marked in section 7. Results
directory: `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/` (the record's own pre-registration commit is `f37323c4`).
Times are UTC on **2026-12-24** (the slot date); the record file keeps the 2026-12-25 name given by the task.

### 4.1 Order of actions

| When | What |
|---|---|
| before 18:50Z | Pre-registration `f37323c4` (sections 1-3 and the helpers), before any VM or AWS action |
| 18:50Z | Slot opened (granted by the run lead: 18:50Z to 20:35Z, last cell 20:05Z) |
| 18:50-18:52Z | `authorize-ssh server`; `inspect`: instances `server` running and `generator` stopped, no CI job, no deploy hold, tools and images present, session directory absent |
| 18:52:43Z | `build`: binary reused (sha256 `041433cf...1dc482`, source `f555ef72`, `git diff` identical at HEAD) |
| 18:53:24Z | Tenant `g6nl-02` containers started (port block 20100-20117); limiter env `GATEWAY_CONN_RATE_PER_MIN=0`, `GATEWAY_CONN_BURST=10` |
| 18:53:32Z | Generator started from `stopped`; `prepare` then failed on SSH to it (D7) |
| 18:59Z - 19:03:09Z | `authorize-ssh generator`, `prepare-resume`; prepared at 19:03:09Z |
| 19:03:20Z - 20:05:41Z | 23 cells (5.1). One driver exit mid-cell at about 19:05:50Z (D8) |
| **19:18:06Z - 19:20:05Z** | **The only per-cell deploy hold** (`nak-ramp-p50-r1`, expiry 19:33:04Z), cleared 19:20:05Z |
| 20:05:41Z | Last cell ended; `cleanup` started at once |
| 20:06:18Z | Tenant containers, volumes and networks gone (11) |
| 20:06:39Z | No deploy hold of this task; `deploy-hold-absent` |
| 20:07:21Z | Generator verified `stopped` (running 18:53:32Z to 20:07:21Z, 73 min 49 s; never terminated) |
| 20:08:05Z - 20:08:10Z | All temporary security-group rules revoked by rule id, 0 remaining (`cleanup/rules.json`) |

### 4.2 Object as read at the session

- Tenant images (`server/session/images.txt`): game server `sha256:eb10a707f6bf75b1a34c63bcdc8f78dd0702927ef5b367d8c3539bf8249fc7b4` and gateway
  `sha256:b28ed57cd4c3dda247416b06a7915c121fcb34be90301f6d6a3980d6db28c6f3`, both revision `763e2c1570eaf72fa09b071926dd7a23c5882339`
  (the manual stack's `:dev` tags on the VM); the first record ran revision `2a109c4f`, so the server builds differ between the
  two records. `heroiclabs/nakama:3.40.0` is the same image id (`sha256:92fb184e...c78cd`), `postgres:16.4-alpine` and
  `redis:7.4-alpine` as listed in `images.txt`.
- Every tenant container kept its id and `StartedAt`, `restarts=0`, `oom=false` in every valid cell (`containers-diff.txt` = `same`).
- `gateway_rate_limited_total{reason="connection"}` moved 0 in every cell (limiter override applied).
- Nakama accounts in the tenant: 1 before the first cell (Nakama's system user), 751 after the last cell: 750 bot accounts,
  all removed with the volumes (11).
- CD: `ci_busy` was empty before and after **every** cell: no `cd.yml` run was in progress, nothing was deployed to the VM,
  and no other lane held the deploy lock. Rule 3.6 item 5 was never hit.
- Runner state: **one `Runner.Worker` process was running before every cell except `nak-ramp-p50-r1`** (count 1; count 0 only at
  19:18:02Z), so the per-cell hold was set once and 22 cells ran `unheld` (valid, flagged, 2.1). Runner unit `cuvara-vm-2` was
  `inactive` at the first read (19:03:26Z, before our first cell) and at every read after; it carries no `.paused` marker and is
  not ours. Unit `cuvara-vm-1` was `active` after every cell. `restored_ok=false` in `runner/g6n2-nak-ramp-p50-r1-*.json`
  is only that pre-existing `cuvara-vm-2` state.
- Workstation (driver process): free memory 5.4-14.5 GB and memory load 55-83 % at every cell; no reaper kill (D8 is a different exit).
- Generator CPU median 5-27.5 % in every valid cell (rule 3.6 item 4 not hit).

### 4.3 Departures from sections 2-3, and why

| # | Planned | Done | Why |
|---|---|---|---|
| D7 | `authorize-ssh server` and `authorize-ssh generator` both before `prepare` (the helper README lists both) | Only the server rule was created before `prepare` (operator omission). `prepare` failed at the first SSH call to the generator, shortly after 18:53:32Z, with "Connection timed out" (tenant up, generator running, tenant rule created, no cell run). After `authorize-ssh generator` (temporary `/32` rule with the record's description), `prepare-resume` finished the setup at 19:03:09Z. `driver.py` was changed before the first cell so that `prepare_rest` skips the generator start and the tenant rule when the saved state shows them done (a re-run of either would have failed with "generator is not stopped" or a duplicate rule). No figure definition changed | the generator's SSH rule is created by a separate command that I skipped; cost about 10 min of the slot |
| D8 | one driver process runs the cell to its after-scrape | The foreground-started background driver exited silently with exit code 0 at about 19:05:50Z inside `pre-ramp-p100-r1-20261224T190458Z`, after the load had finished (`DONE` on the generator) and **before** `server-arm.sh stop` took the after-scrape. That cell is **INVALID** (rule 3.6 item 7; analysis also reads `tenant container changed` and `loadtest verdict invalid` because no after-state exists). The evidence stays in the results directory, nothing was patched by hand. The sampler processes it left on the VM were stopped by the pids in its `samplers.pid`; the cell was re-run as `pre-ramp-p100-r1-20261224T190716Z`. Later `cells` calls ran in the foreground in batches of 1-4 cells (`G6NL_MAX_CELLS`); one 4-cell call exceeded the tool's 600 s limit, moved to the background and finished without loss | cause of the exit is unknown (no error text); the first record's D4 was a memory reaper, here workstation memory was normal |
| D9 | an INVALID 100-player cell is re-run at once | `pre-ramp-p100-r2-20261224T193247Z` was INVALID (host us+sy 90.0) and was **not** re-run at once: the `G6NL_MAX_CELLS` budget of that call ended right after it and the driver's immediate-redo check needs budget left. It was re-run in the final redo pass as `pre-ramp-p100-r2-20261224T195631Z`, 23 min later, and was INVALID again (92.5). The control of the round-2 100-player pair was therefore never valid | driver budget logic; a larger budget for that call would have re-run it at once |
| D10 | `verify-cleanup` after the rules are revoked | It needs SSH to the VM, which `cleanup` had just revoked (timeout). A second temporary SSH `/32` rule was created, `verify-cleanup` ran (server: 0 tenant containers, 0 volumes, session directory and identity absent; its only error was "ssh-server rule remains", as in the first record), then `revoke-rule` revoked it: 0 remaining. Rules created in total: 3 tenant ingress rules, 3 SSH rules (2 server, 1 generator) | same ordering gap as the first record |
| D11 | `purge` | `tenant.sh purge` failed again and the planned manual removal ran after the no-user check (2.1, `cleanup/hosts.txt`) | planned path, not a deviation |

`driver.py` differs from the pre-registration commit by the D7 guards only; the diff is uncommitted when this section is written.
`analyze.py` and the shell helpers are unchanged.

## 5. Results: validity before value

### 5.1 Every cell

Host us+sy is the VM's `vmstat` median over the cell (max in brackets). Plan: 19 cells; run: **23 starts** (19 planned, 3
re-runs, 1 INVALID start before a re-run of a planned cell). 7 cells INVALID.

| Run id (`g6n2-` prefix) | Validity | Host us+sy | Hold |
|---|---|---|---|
| `idle-p0-r1-20261224T190320Z` | valid (footprint baseline) | 80.0 (100) | unheld |
| `pre-ramp-p100-r1-20261224T190458Z` | **INVALID** (D8, item 7; host 91) | 91 (101) | unheld |
| `pre-ramp-p100-r1-20261224T190716Z` | valid | 69.5 (101) | unheld |
| `nak-ramp-p100-r1-20261224T190932Z` | valid | 86 (101) | unheld |
| `nak-churn-p100-r1-20261224T191237Z` | valid | 87 (101) | unheld |
| `pre-ramp-p50-r1-20261224T191544Z` | valid | 80 (100) | unheld |
| `nak-ramp-p50-r1-20261224T191756Z` | valid, **held** | 32 (70) | **19:18:06Z-19:20:05Z** |
| `nak-churn-p50-r1-20261224T192118Z` | **INVALID** (host 92 >= 90) | 92 (101) | unheld |
| `pre-ramp-p25-r1-20261224T192425Z` | **INVALID** (host 95.0) | 95.0 (100) | unheld |
| `nak-ramp-p25-r1-20261224T192642Z` | **INVALID** (host 94) | 94 (100) | unheld |
| `nak-churn-p25-r1-20261224T192939Z` | valid | 69 (98) | unheld |
| `pre-ramp-p100-r2-20261224T193247Z` | **INVALID** (host 90.0) | 90.0 (100) | unheld |
| `nak-ramp-p100-r2-20261224T193503Z` | valid | 77 (100) | unheld |
| `nak-churn-p100-r2-20261224T193712Z` | valid | 84 (100) | unheld |
| `pre-ramp-p50-r2-20261224T194022Z` | valid | 82.0 (100) | unheld |
| `nak-ramp-p50-r2-20261224T194241Z` | valid | 85 (99) | unheld |
| `nak-churn-p50-r2-20261224T194452Z` | valid | 85 (100) | unheld |
| `pre-ramp-p25-r2-20261224T194805Z` | valid | 83.0 (99) | unheld |
| `nak-ramp-p25-r2-20261224T195020Z` | valid | 62 (99) | unheld |
| `nak-churn-p25-r2-20261224T195307Z` | valid | 85.0 (100) | unheld |
| `pre-ramp-p100-r2-20261224T195631Z` | **INVALID** (re-run of the INVALID control, host 92.5; D9) | 92.5 (101) | unheld |
| `nak-churn-p50-r1-20261224T195847Z` | valid (re-run of the INVALID cell above) | 87.0 (101) | unheld |
| `pre-ramp-p25-r1-20261224T200253Z` | **INVALID** (re-run, host 96.0) | 96.0 (101) | unheld |

**NOT_RUN:** a second attempt of `nak-ramp-p25-r1` (the 20:05Z cutoff and the end of the session's cell budget); a third attempt
of `pre-ramp-p100-r2` and of `pre-ramp-p25-r1` (the rule allows one extra attempt). No planned cell is missing.

Every valid cell joined all its bots (25/25, 50/50, 100/100), `failures_by_phase` empty, 0 non-`ok` gateway auth,
0 Nakama `gateway_token` RPC errors, 0 `rate limited` lines (both zeros are still **not proven able to move**: no cell forced a
refused call). The INVALID cell of D8 shows 2 failed `join` attempts and no auth reading (no after-scrape).

**Pairs.** Valid pair: 25 round 2; 50 rounds 1 (flagged `host-unpaired`: host us+sy 80.0 vs 32) and 2; 100 round 1. No pair: 25
round 1 (both cells INVALID, twice for the control) and 100 round 2 (control INVALID twice).

### 5.2 Gateway auth (server, `result="ok"`, bucket deltas, valid `nak-*` cells)

| Run id (`g6n2-` prefix) | `ok` | in `le=0.1` | p50 / p95 / p99, ms |
|---|---|---|---|
| `nak-ramp-p100-r1-20261224T190932Z` | 100 | 100 | 0.63 / 4.20 / 5.00 |
| `nak-churn-p100-r1-20261224T191237Z` | 259 | 259 | 0.81 / 4.52 / 4.94 |
| `nak-ramp-p50-r1-20261224T191756Z` | 50 | 50 | 0.54 / 2.50 / 4.50 |
| `nak-churn-p50-r1-20261224T195847Z` | 130 | 130 | 0.87 / 4.73 / 7.83 |
| `nak-churn-p25-r1-20261224T192939Z` | 65 | 65 | 0.96 / 4.70 / 6.75 |
| `nak-ramp-p100-r2-20261224T193503Z` | 100 | 100 | 0.60 / 3.82 / 4.76 |
| `nak-churn-p100-r2-20261224T193712Z` | 260 | 260 | 0.87 / 4.73 / 8.40 |
| `nak-ramp-p50-r2-20261224T194241Z` | 50 | 50 | 0.74 / 4.38 / 4.88 |
| `nak-churn-p50-r2-20261224T194452Z` | 129 | 129 | 1.33 / 4.79 / 9.27 |
| `nak-ramp-p25-r2-20261224T195020Z` | 25 | 25 | 0.60 / 3.75 / 4.75 |
| `nak-churn-p25-r2-20261224T195307Z` | 65 | 65 | 1.68 / 4.76 / 6.75 |

Total in the 11 valid `nak-*` cells: **1233 of 1233 `ok` observations in `le=0.1`, 1217 at or under 5 ms, 0 non-`ok`.** Valid
`pre-ramp` controls (p99): 4.76 (`pre-ramp-p100-r1-20261224T190716Z`), 4.89 (`pre-ramp-p50-r1-20261224T191544Z`), 4.88
(`pre-ramp-p50-r2-20261224T194022Z`), 4.92 (`pre-ramp-p25-r2-20261224T194805Z`). The INVALID cells also read 100 % in `le=0.1`
(their p99 reaches 17.5 ms in `pre-ramp-p100-r2-20261224T195631Z` at host 92.5 %); they are excluded from the verdict.
Ramp-pair p99 ratios `nak-ramp` / `pre-ramp`: 0.97 (25 r2), 0.92 (50 r1), 1.00 (50 r2), 1.05 (100 r1). The first record's churn
ratio of 3.13 did not repeat: the highest valid churn p99 is 9.27 ms (`nak-churn-p50-r2-20261224T194452Z`), under the 25 ms bound.

### 5.3 Nakama, server side (Nakama's Prometheus summaries; values are seconds despite `_ms`)

Means per cell, valid `nak-*` cells: device authenticate with account creation **4.93-9.66 ms** (4.93 `nak-ramp-p50-r1`
held, 5.14 `nak-churn-p25-r1`, 5.84-7.12 at 100, 7.04-7.95 at 50, 5.95 `nak-ramp-p25-r2`, 9.66 `nak-churn-p25-r2`);
`gateway_token` RPC **0.44-0.92 ms**; `nakama_Rpc_errors{rpc_id="gateway_token"}` delta 0 in every cell; `rate limited` log
lines 0. Window quantiles are Nakama's sliding window at the after-scrape, not bounded to a cell, and are in `summary.json`.

### 5.4 Nakama share of `login_total` (client, initial logins, record 3.2)

`login_total` p50 / p95 / p99 in ms (initial attempts), valid pairs only:

| Level, round | `pre-ramp` | `nak-ramp` | (a) difference p50 / p95 / p99 | (b) `mean_diff` / `nakama_server` / `remainder` | Flag |
|---|---|---|---|---|---|
| 25, r2 | 55.81 / 89.42 / 90.03 | 55.27 / 72.59 / 73.15 | -0.54 / -16.83 / -16.88 | +0.66 / 6.44 / -5.78 | |
| 50, r1 | 60.23 / 91.26 / 104.86 | 47.07 / 79.23 / 85.04 | -13.16 / -12.03 / -19.82 | -8.55 / 5.37 / -13.92 | `host-unpaired` (host 80.0 vs **32**, the held cell) |
| 50, r2 | 61.52 / 97.11 / 101.34 | 58.62 / 110.27 / 118.26 | -2.90 / +13.16 / +16.92 | +6.05 / 7.78 / -1.73 | |
| 100, r1 | 66.12 / 192.78 / 394.27 | 64.19 / 229.27 / 395.40 | -1.93 / +36.49 / +1.13 | +7.44 / 6.76 / +0.68 | |

Diagnostic only, **excluded** (control INVALID): 100, r2: `nak-ramp-p100-r2-20261224T193503Z` 54.76 / 340.46 / 702.70 against
the two INVALID controls 48.22 / 91.53 / 105.61 (host 90.0) and 69.95 / 374.78 / 1159.55 (host 92.5). The two controls of one
level differ by 21.7 ms at p50 and by 1054 ms at p99, which is the size of the noise the host puts on a 100-player reading.

**Spread.** Only 50 players has two valid pairs: p50 difference -13.16 vs -2.90 (gap 10.3 ms; the first is host-unpaired),
`mean_diff` -8.55 vs +6.05 (gap 14.6 ms). That gap is larger than Nakama's own server time (5.4-7.8 ms). 25 and 100
have one valid pair each: **no spread stated there**.

## 6. Attribution

- **Nakama's own cost is small and stable.** Server-side handler time per first login (device auth plus `gateway_token`) is 5.4-7.8
  ms in the pairs; the client-side `mean_diff` in the three host-paired pairs (+0.66 at 25, +6.05 at 50 r2, +7.44 at 100) is at or
  below that server time, and the `remainder` is -5.8 to +0.7 ms. At the median the Nakama leg is not separable from the control
  drift (1.3 ms between the two `pre-ramp-p50` controls, 22 ms between the two INVALID `pre-ramp-p100-r2` controls).
- **The tail is the host, not Nakama.** Initial p99 at 100 players is 394 ms (control) and 395 ms (Nakama) in the valid round-1 pair:
  equal, so the tail is not attributable to the Nakama leg. In round 2 the tail is 703 ms (Nakama) against 105-1160 ms for
  two INVALID controls.
- **Host load comes from the CI runner, consistent with but not proven by:** the one held cell (runners paused, 0 workers) read
  host us+sy 32 (max 70) and a `login_total` p50 of 47 ms, against 62-96 % in the 21 unheld load cells where one `Runner.Worker` was
  running. Seven cells crossed the 90 % bound, three of them at the smallest level (25 players: 94, 95.0, 96.0), where the generator's
  own load is smallest; that pattern fits a co-tenant job, not the test. No cell can separate the two causes: there is no unheld
  cell with the worker absent and no held cell at another level.
- **Gateway side:** valid Nakama-token cells read the same auth p99 as their controls (ratios 0.92-1.05); Nakama tokens add nothing
  at the gateway.

## 7. Expected versus measured

Same table as 3.3, valid cells only. **[WRONG: ...]** marks an expectation the results contradict (cell ids in 5.1-5.4).

| Quantity | Expected (25 / 50 / 100) | Measured | Verdict |
|---|---|---|---|
| `pre-ramp` p50, ms | 40-65 / 40-65 / 40-70 | 55.81 (25 r2); 60.23, 61.52 (50); 66.12 (100 r1) | met |
| `pre-ramp` p95 / p99, ms | 70-110 / 75-130; same; 75-130 / 85-170 | 89.42 / 90.03; 91.26 / 104.86 and 97.11 / 101.34; **192.78 / 394.27** (100 r1) | met at 25 and 50; **[WRONG at 100: p95 192.78 and p99 394.27 are above 130 and 170; the control itself carries the tail, `pre-ramp-p100-r1-20261224T190716Z`]** |
| p50 difference nak - pre, ms | -8 to +15 / -8 to +15 / -8 to +20 | -0.54; -13.16 (host-unpaired) and -2.90; -1.93 | met except 50 r1: **[WRONG at 50 r1: -13.16 is below -8; that pair is host-unpaired (80.0 vs 32 %), so the cause is the host, not Nakama]** |
| p99 difference, ms | -30 to +120 / -30 to +300 / 0 to +450 | -16.88; -19.82 and +16.92; +1.13 | met |
| device auth mean, ms | 4-8 / 4-8 / 5-10 | 5.95 (r2), 5.14 (churn r1) and 9.66 (churn r2); 4.93, 7.04; 6.04, 5.84 | met in ramp cells; **[WRONG for `nak-churn-p25-r2-20261224T195307Z`: 9.66 above 8]** |
| `gateway_token` mean, ms | 0.3-0.9 / 0.3-0.9 / 0.4-1.2 | 0.44-0.92 | met except **[WRONG: 0.92 in `nak-churn-p25-r2-20261224T195307Z`, above 0.9]** |
| `mean_diff` / remainder, ms | 0-25 / 0-20; 0-30 / 0-25; 0-50 / 0-45 | `mean_diff` +0.66, -8.55 and +6.05, +7.44; remainder -5.78, -13.92 and -1.73, +0.68 | **[WRONG: `mean_diff` is negative in the host-unpaired pair (-8.55); the remainder is negative in three of four pairs; the expectation that the remainder is the larger part of `mean_diff` at 50 and 100 is not supported: at 100 the remainder is +0.68 of +7.44]** |
| gateway auth `ok` p99, ramp cells, ms | <= 10 | 4.50-5.00 | met |
| gateway auth `ok` p99, churn cells, ms | <= 25 | 4.94-9.27 | met |
| `ok` in `le=0.1` | 100 % / 100 % / >= 99 % | 1233 of 1233 (100 %) | met |
| `nak-ramp` / `pre-ramp` auth p99 ratio | <= 2 | 0.92-1.05 | met |
| login failures | 0 | 0 in every valid cell | met |
| churn rejoins OK | all | 558 of 558 in the 6 valid churn cells (79 of 79 more in the INVALID one) | met |
| rejoin `login_total` p50 | 55-72 | 58.81-62.52 | met |
| non-`ok` auth | 0 | 0 | met |
| host us+sy median, load cells, % | 65-90 / 65-90 / 75-95 | valid cells 62-87, held cell **32**; 7 cells 90-96 (INVALID) | **[WRONG: the range assumed a host that stays below 90; 7 of 22 load cells did not, three at 25 players, and the held cell read 32]**. Two valid cells are also below their band (`nak-ramp-p25-r2` 62 vs 65, `pre-ramp-p100-r1` 69.5 vs 75) |
| Nakama RPC errors / `rate limited` lines | 0 / 0 | 0 / 0 | met (zeros not proven able to move) |
| valid pair at 100 in at least one round | expected | one (round 1) | met; round 2 has none after two controls |
| coverage | about 11 cells; round 1 complete, rest partial; falsifier fewer than nine | **23 starts**, all 19 planned cells plus re-runs | **[WRONG: a cell took 2-3.5 min, not about 5, because the per-cell hold and its runner wait were skipped in 22 of 23 cells (a Worker was always running)]** |
| hypothesis: "Nakama adds about 5-10 ms at the median" | p50 difference within -8 to +20 in a valid pair | valid, host-paired pairs: -0.54, -2.90, -1.93 at p50 (means +0.66, +6.05, +7.44) | not falsified in host-paired pairs; the p50 difference is smaller than 5-10 ms because the control is not stable to that precision. "Grows with level" is not supported (p99 differences +1.13 at 100) |

## 8. Gate readings

- **G6 gateway auth `< 100 ms` with Nakama-minted tokens: PASS** in 11 of 11 valid `nak-*` cells (5.2): 1233 of 1233 `ok` observations in
  `le=0.1`, 1217 at or under 5 ms, 0 non-`ok`, 0 auth failures; p99 4.50-9.27 ms across 3 levels and 2 rounds.
- **Record outcome: RESULT** (3.5): a valid pair at 25 (r2), 50 (r1, r2) and 100 (r1). The first record's INCONCLUSIVE at 100
  is closed by `g6n2-pre-ramp-p100-r1-20261224T190716Z` / `g6n2-nak-ramp-p100-r1-20261224T190932Z`.
- **Nakama login latency (no target):** Nakama server time per first login 4.93-9.66 ms (device auth with create) plus 0.44-0.92 ms
  (`gateway_token`); client `login_total` p50 difference against the same-session control -0.54 (25), -2.90 (50 r2; -13.16 in
  the host-unpaired r1) and -1.93 ms (100); p99 difference -16.88, +16.92 and +1.13 ms. Spread only at 50 players (10.3 ms at
  p50). **100-player round 2 has no valid control** (two INVALID `pre-ramp-p100-r2`, host 90.0 and 92.5).

**Filled gate row (for `READINESS-GATES.md` G6, "Nakama login reading"; the run lead integrates it):** 2026-12-24 round 2 (record
`docs/measurements/2026-12-25-g6-nakama-login-r2.md`, pre-registered `f37323c4`, results
`backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/`): **RESULT**; gateway auth with Nakama-minted tokens **PASS** in 11 of 11 valid
Nakama cells (1233 of 1233 `ok` in `le=0.1`, 0 non-`ok`, p99 4.50-9.27 ms, ratio against control 0.92-1.05); first valid
100-player pair (`g6n2-pre-ramp-p100-r1-20261224T190716Z`, `g6n2-nak-ramp-p100-r1-20261224T190932Z`): p50 -1.93 ms, p99 +1.13 ms,
`mean_diff` +7.44 ms against 6.76 ms Nakama server time; churn rejoins 558 of 558. Host us+sy 62-87 % in valid cells, 7 cells INVALID at 90-96 %,
runners unpaused (one `Runner.Worker` ran in 22 of 23 cells), single held cell 32 %. **Not covered:** round-2 100-player control, run-to-run spread at 25 and 100,
returning-user login, WAN, many source addresses with the limiter on, the Unity client's login path.

## 9. What this record still cannot conclude

Everything in 3.7 stands. In addition: run-to-run spread exists only at 50 players, and its first pair is host-unpaired; the
100-player round-2 pair is missing; a quiet-host reading never happened (every unheld cell ran with a `Runner.Worker` process on
the VM, 22 of 23); the cause of the host saturation is inferred from one held cell, not isolated; the Nakama tail cannot be separated from the control tail
at 100 players because the control already carries it.

## 10. Follow-ups (not done here)

- The per-cell hold policy ("only when no Runner.Worker runs") never held in 22 of 23 cells. A reading on a quiet host needs a
  slot with the runners drained by the parent, or a dedicated host; ask whether the runner can be paused for the window.
- `driver.py`: create the generator SSH rule inside `prepare` before the generator is used (D7); run the final `verify-cleanup`
  before the SSH rule is revoked or have it create its own rule (D10); let the immediate-redo rule ignore the per-call cell budget (D9).
- The driver's silent exit in D8 has no cause; a log of the driver's own stderr per cell would make the next one attributable.
- `tenant.sh purge` still fails without read access to `/var/backups/rpg-mmo-tenants` (first record D6, owner server-ops).
- Loadtest client-side Nakama phase timing (first record, 10), and a returning-user login.

## 11. Clean-up evidence

`cleanup/hosts.txt`, `cleanup/hold.txt`, `cleanup/runners.txt`, `cleanup/rules.json`, `cleanup/generator-stop.json`,
`cleanup/verify.txt`. Tenant containers 0, volumes 0, networks 0 (20:06:18Z, via the documented manual purge after
`tenant.sh purge` failed); session directories on both hosts and the `/dev/shm` identity absent; no deploy hold of this task at
20:06:39Z (the only hold, 19:18:06Z-19:20:05Z, was cleared in its cell); generator verified `stopped` at 20:07:21Z (never
terminated); temporary rules: 3 tenant ingress rules and 3 operator SSH rules created, revoked by rule id, **0 remaining** at
20:08:10Z. `audit` over the results directory, the helpers and this record: 921 files, **0 hits** (run before this section; re-run
by the verify step after the final edit).
