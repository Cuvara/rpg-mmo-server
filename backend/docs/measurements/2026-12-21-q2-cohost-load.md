# Co-hosted Standard tenant: two loaded map-server containers on one host (Q2, #566, 2026-12-21)

**Status: PRE-REGISTERED 2026-12-21. Sections 1-3 only; no run has happened.** Sections 1-3 are
written before the generator instance is started, before the throwaway tenant is provisioned and
before any load runs; the commit that adds them is the proof of order. The results directory is
named after the short sha of that commit: `backend/loadtest/results/2026-12-21-q2co-<shortsha>/`.
Results go into sections 4 and later and do not edit sections 1-3: a wrong expectation is marked in
the results, not corrected here. **Feasibility (2.6): FEASIBLE on paper, with fourteen conditions
checked at setup time; each one stops the session with a named reason instead of a workaround. The
root-disk condition is the likeliest to stop it.** No run id of this record exists yet. No result,
verdict or measured number is stated in this file.

## 1. Claim under test

`TIER-SIZING.md` 3.2 (closing run 2) and 4.3 item 1 say that two map-server containers loaded at
once on one host are **UNKNOWN**, and that this run must close before the first Standard customer
goes live. `READINESS-REVIEW.md` condition 11 repeats it ("close #557 and run the co-hosted load
before any second map-server container per tenant"). Issue #566 made the Standard shape
provisionable (`tenant.sh provision <id> --tier standard`, TENANTS.md "Standard tier: two map
servers"); #557 (idle `map_02` memory) is measured and fixed (`2026-12-15-map02-memory-557.md`).
What is still missing is one reading of **both containers carrying their 25 players at the same
time, in one real Standard tenant stack, with `docker stats` on both**.

Questions, in order, each with a rule in 3.3-3.6 that fixes in advance what counts as an answer:

1. **Absolute.** With `map_01` and `map_02` of one Standard tenant each carrying 25 sealed players
   at once, does each container meet the gate values (base-tick p99, overruns, downstream, memory,
   snapshot gap, no failed player, host memory headroom, database connection budget)? Rules P1-P10.
2. **Co-hosting effect.** Does loading the second container move the first one? The control arm
   (3.7) is the same tenant, same host, same binary with `map_01` loaded and `map_02` up and idle.
   Control rule 3.4.
3. **Per-container footprint.** CPU and memory of both map-server containers (and of the tenant's
   other six services) from `docker stats`, idle, with one container loaded and with both loaded.
4. **Shared resources of the stack.** Host MemAvailable and busy, and the `gamestate` database role's
   connection count against its limit of 20 (budget `2 x 8 + 4 = 20`, issue #565), which two
   container pools share.
5. **Clean teardown.** The throwaway tenant, its volumes, its temporary firewall rules and the
   deploy hold leave nothing behind.

**What this is not.** Not a capacity figure and not a players-per-server ceiling (ADR-7): the load is
one fixed cell, 25 + 25. Not a price, not a CCU claim and not a tier-density figure (the density
record `2026-12-17-tenant-density.md` measured N Starter stacks on a dedicated host; this is one
Standard stack on the shared test VM). Not an isolation result (J1) and not a result for the 2 x 50
or 50 + 25 mixes.

## 2. Object measured

### 2.1 Tenant stack shape: the Standard tier as provisioned

One throwaway tenant, id `q2co`, provisioned by the real scripts with the pilot defaults:
`tenant/tenant.sh provision q2co --tier standard --apply`, TLS on (per-tenant self-signed pair),
`GAMESERVER_SEALED=require`, random per-tenant secrets including `TRANSPORT_KEY` (the KCP datagram
PSK), limits from `.env.example`, port block `20000 + 100 x slot` of **20 ports** (the lowest free
slot, resolved at setup and recorded). `TENANTS.md` "Standard tier" and "Port block scheme" give
the layout: `base+2` game UDP and `base+3` metrics for `map_01`; `base+18` game UDP and `base+19`
metrics for `map_02`; metrics ports are published on `127.0.0.1` only.

| Service (container `rpgt-q2co-<service>`) | Image | CPU limit | Memory limit |
|---|---|---|---|
| `gameserver` (`gameserver-dotnet`, `map_01`, `GAMESERVER_ID gs-dotnet-map_01`) | `rpg-mmo/gameserver-dotnet:dev` | 1.0 | 256 MiB |
| `gameserver-map02` (`gameserver-dotnet-map02`, `map_02`, `GAMESERVER_ID gs-dotnet-map_02`) | same image | 1.0 | 256 MiB |
| `gateway` | `rpg-mmo/gateway:dev` | 0.5 | 128 MiB |
| `nakama` | `heroiclabs/nakama:3.40.0` + `modules/nakama.so` | 1.0 | 1 GiB |
| `postgres` (meta) | `postgres:16.4-alpine` | 1.0 | 512 MiB |
| `postgres-game` | `postgres:16.4-alpine` | 1.0 | 512 MiB |
| `redis` | `redis:7.4-alpine` | 0.5 | 256 MiB |
| `postgres-game-roles` (one-shot, exits 0) | `postgres:16.4-alpine` | 0.25 | 128 MiB |

Configured sum of the seven long-running services: 6.0 CPU, 2 944 MiB (`TIER-SIZING.md` 1.3: core
5.0 CPU / 2 688 MiB plus the second map server). Configured, not measured; limits are quotas, not
reservations. Game server configuration is the compose default for both containers: `SIM_CRITICAL_HZ`
60, `SIM_WORLD_HZ` 15, AOI 50, enemies on, bots off, Postgres player store (`GAME_DB_URL`, both
containers share the one `postgres-game` and the `gamestate` role, `CONNECTION LIMIT 20`, pool 8 per
server, save concurrency 4), Redis registry and events. The two maps are separate worlds: each has
its own enemy population, so 300 baseline entities exist **per container**.

**Differences from a pilot tenant, stated once (they apply to every run):**

| Pilot procedure | This record | Why |
|---|---|---|
| `tenant.sh endpoint <id> --host ... --apply --firewall aws-sg` publishes the host and opens public rules | not run; two temporary ingress rules open only the two game UDP ports, from the generator's private `/32` | no tenant is public; the rules are tracked by id and revoked at cleanup |
| `tenant.sh deploy <id> --image <release-image>` pins a release image | compose default tags `rpg-mmo/gameserver-dotnet:dev` and `rpg-mmo/gateway:dev`, which must resolve on the VM to the images the running dev stack uses (2.6 F5); revision labels recorded | the tested engine is "the default engine image the operator deploys", not a build of this commit; a build on this VM is not allowed |
| players log in through Nakama and the gateway | `-join direct`: the gateway and Nakama are up and idle | the gateway's per-source limit (10 per minute) cannot admit 25 players per map from one generator address; I1, G1 and the density run used the same path |
| platform `monitoring` and `tenant-watch` profiles | not run for this tenant | the tenant watch covers `map_01` only (TENANTS.md); the VM's own monitoring keeps running and is a co-tenant |

### 2.2 Hosts

| | |
|---|---|
| Server host | The shared AWS test VM, `m7i-flex.large`: 2 vCPU, about 7.6 GiB RAM, root volume about 29 GB, Docker. It is **shared**: the `rpg-mmo-meta` manual stack (under the seven-day burn-in, `2026-12-17-burn-in.md`, END `2026-12-24T02:02:40Z`), the `rpg-tc-*` test-cloud stack, `studio-hub`, the monitoring stack and the GitHub runners run on it. They are idle background, measured and not controlled (I1 5.3: about a tenth of one core at the median, with spikes). The tenant adds its own compose project `rpg-t-q2co`; nothing else on the VM is created, changed or removed |
| Load generator | The project's stopped load-generator instance, Name tag `rpg-mmo-loadgen-i1`, `c7i-flex.large`: 2 vCPU, same VPC and AZ as the server host (the generator of I1, `2026-12-10-load-i1.md` section 2). Started from `stopped` only (a host in any other state may be another task's), stopped at cleanup, start and stop times recorded. Nothing else runs on it |
| Generator binary | `backend/loadtest` at the pre-registration commit, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath` on the workstation; sha256 and `go version -m` recorded; one binary for every run |
| Tenant scripts | A `git archive` of `backend/deploy` at the pre-registration commit, extracted to a session directory on the server host, so the VM's develop checkout is not touched. The scripts drive the local Docker daemon and make no network call |
| Time | `chronyc tracking` read on both hosts at setup and at the end of every run |

The roles are the reverse of the density record (there the shared VM was the generator). This record
follows I1: the shared VM is the server host, a separate instance is the generator, so tick p99 is
not measured with the generator on the server's CPU.

### 2.3 Load shape

TIER-SIZING 4.2: Standard = 2 containers x 25 players. One `loadtest` process per map server, bots
never attack, the I1/density engaged mix, per process:

```text
-join direct -sealed -encoding proto -movement cluster -baseline-entities 300
-duration 60s -warmup 5s -ramp 20 -players 25
-gameserver-addr <server-private-addr>:<base+2 | base+18>
-server-id gs-dotnet-map_01 | gs-dotnet-map_02   -map-id map_01 | map_02
-run-id <run id>-m01 | <run id>-m02   -label <run id>   -json result.json
-gateway-metrics '' -gameserver-metrics ''
```

- `-run-id` differs per process so user ids (`lt-<run-id>-<idx>`) never collide in the tenant's
  shared `player_states` table. Fixed ramp 20 players/s, warmup 5 s, window 60 s: the window of each
  process is `started + ramp + warmup` to `+ 60 s`, as I1 and the density record.
- The tenant's `JOIN_TOKEN_SECRET` and `TRANSPORT_KEY` reach the generator through a mode-0600 env
  file created from the controller's memory; a random `JWT_SECRET` fills the flag loadtest insists on
  (nothing reads it with `-join direct`). No secret appears in argv, in the results directory or on
  the workstation disk.
- In arm B the two processes start from one shell command, less than 1 s apart.
- `-gameserver-metrics ''` is forced: the tenant's metrics ports listen on `127.0.0.1` of the server
  host, so the generator cannot scrape them. loadtest therefore reports **no received-snapshot
  ratio** (the density record 13 item 2 lost the `> 1.05` validity check this way). This record
  computes the ratio after the run instead (2.4, 3.5); a run whose ratio cannot be computed is
  INVALID, never "ratio not exceeded".

### 2.4 Instruments

| Quantity | Instrument |
|---|---|
| Per container CPU and memory (both map servers, all other tenant services) | `docker stats --no-stream --format ...` on the tenant's seven containers in a loop **with `sleep 2` between calls**, timestamped per sample, on the server host. Co-tenant context: one `docker stats --no-stream` of every container at the start and end of each run, not in the loop |
| CFS throttling per map-server container | `cpu.stat` (`nr_periods`, `nr_throttled`, `throttled_usec`) of each container's cgroup read before and after each run |
| Tick p50 / p99 / mean, overruns, achieved Hz | per map server, `gameserver_tick_duration_seconds` histogram and `gameserver_tick_overruns_total` from `127.0.0.1:<base+3>` and `127.0.0.1:<base+19>`, plus `/status` (`achieved_tick_hz`, `players_online`, `entities`, `sim_critical_hz`, `sim_world_hz`, `sealed_required`), scraped on the VM once per second over the whole run and once before and once after. p99 is bucket-differenced over each loadtest process's window from the scrapes nearest to its start and end (within 1 s) and interpolated inside a bucket (edges 0.5, 1, 2.5, 5, 10, 25 ms ...); the 8.33 ms limit sits inside the 5-10 ms bucket |
| Server snapshots sent | `gameserver_snapshots_sent_total` in the same scrapes; received ratio = snapshots loadtest received (per process, from `result.json`) divided by the increase of that counter over the process window |
| Join, seal, downstream, snapshot interval p99 and max gap, failed players, verdict | loadtest `result.json` per process (`client.*`, `players_failed`, `sealed_players`, `sealed_binding_verified`, `snapshot_interval`, `verdict`) |
| Host memory, headroom, OOM | `/proc/meminfo` (MemTotal, MemAvailable) and `/proc/vmstat` (`oom_kill`) at 1 Hz on the server host; `dmesg` OOM lines after every run |
| Host CPU, steal | `vmstat 1` on **both** hosts (`us+sy` busy and `st` steal as % of 2 vCPU) |
| Database connections | once per second `count(*)` of `pg_stat_activity` for role `gamestate` in the tenant's `postgres-game`, through `docker compose exec -T` (read only); map-server logs scanned for SQLSTATE `53300` after every run |
| Disk | `df -Pm /` before and after every run and after teardown |
| Container identity and restarts | `docker inspect` (`StartedAt`, `RestartCount`, `OOMKilled`) for every tenant container and every `rpg-mmo-meta` container before and after every run |
| Generator context | container list, runner state (`gh api`), `cd.yml` runs (`gh run list`) before every run |

Instrument cautions that are part of the design (MEASUREMENT.md 1 and 2b, density record 13):

- **A paced loop.** The density record's `docker stats` loop had no sleep; with zero containers it ran
  14 ms apart and made every N=0 control read 58% busy. Here every run, c0 included, must show a
  median spacing between `docker-stats.log` samples between 1.5 s and 8 s, else INVALID (3.5).
  The loop's own CPU (`ps` of the CLI loop and the scrapers) is recorded per run; it is common to
  every arm.
- **A flat zero needs a liveness signal.** Overruns 0, `oom_kill` 0 and `53300` 0 are read next to
  `gameserver_tick_duration_seconds_count` advancing at about 60 Hz in the same window. The overrun
  counter is proven live at 100+ players (I1 3.5), not at 25: a 0 here is "no overrun counted". There
  is no positive control for `oom_kill` (it would mean killing a container).
- **The right object.** Per run the controller checks that the intended containers carried the
  players: `players_online` peaks at 25 on each loaded map server and stays 0 on an idle one. A run
  where the 25 landed on the wrong container is INVALID.

### 2.5 Operating rules on the shared VM

Written into the record because the VM is shared, the burn-in is running, and the other lanes use it.

1. **Deploy hold.** Read both hold files (the current and the legacy path the earlier sessions read)
   first and **wait** (up to 30 min) while another task holds either; take the hold as
   `task=q2-cohost-load` with a **20-minute expiry**, renewed before every run (and before every
   setup or teardown step that changes something on the VM), only while this session changes or
   times something there. Clear it after (ours only; another task's is never touched). Check `cd.yml`
   before every run; a deploy changes `:dev` tags and container sets.
2. **Never touch `rpg-mmo-meta`** (burn-in rule R2). No `docker stop|restart|rm|exec` on any container
   outside project `rpg-t-q2co`, no compose command outside it, no change to its volumes, networks,
   env or images. Reads (`docker inspect`, `docker stats`, `docker ps`) change nothing. Never kill a
   process by image name or by a broad pattern; only the PIDs this session started.
3. **Stay out of the nightly smoke window.** The scheduled remote smoke is created about
   09:41Z-16:02Z (burn-in 5). No tenant container runs between 09:41Z and 16:02Z: the session starts
   after 16:15Z, or finishes teardown before 09:30Z, with the 3 h cap of 3.6 inside that.
4. **Record the exact UTC window** (first tenant start to last container removed) for the burn-in
   addendum. No planned-window row is requested: no `rpg-mmo-meta` container is touched, so any
   `rpg-mmo-meta` event inside the window is a finding, not a planned event.
5. **Network.** Only temporary rules, tracked by rule id: ingress UDP to the tenant's two game ports
   (`base+2`, `base+18`) from the generator's private `/32`; an SSH `/32` for the workstation only if
   the server host is not reachable another way. Description `temp q2co 2026-12-21`. Revoked at
   cleanup and verified absent. No other port is opened; metrics, database, Redis and Nakama ports
   stay on `127.0.0.1`.
6. **Writes on the VM** are limited to this session's directory (extracted scripts, tenant state, a
   session-owned `TENANT_BACKUP_ROOT`, samplers' output), the tenant's own compose project and the
   hold file; the directory is removed at cleanup. The Nakama plugin `nakama.so` is read from the dev
   stack and copied, not moved.
7. **Purge with a writable backup root.** The density purge failed because the login user could not
   create the default `/var/backups/rpg-mmo-tenants` for the backup lock. This session sets
   `TENANT_BACKUP_ROOT` to a session-owned writable directory before the first tenant command, runs
   `purge` as a dry run during setup to prove it, and uses the same value at teardown.
8. **No identifier leaks.** No public or private IP, host name, instance id beyond what committed
   records already cite, secret, key or token appears in any file of the results directory or in this
   record. Every evidence file passes through a mask (IPv4 to `<addr>`, every secret value the
   controller saw to `<secret>`) and an audit scan of the results directory runs before commit.

### 2.6 Feasibility (checked at setup, before any run)

Only F1 can be checked from the repository today; the rest need the VM and are checked in order
before the first timed run. A failed condition is a stop with its reason: the remaining arms are
NOT RUN and the record is marked BLOCKED with it. There is no workaround in this plan.

| # | Condition | Stop reason if false | State today |
|---|---|---|---|
| F1 | Standard provisioning is on `develop` and in the archive: `tenant/compose.map02.yml`, `tier-tenant.sh` and `provision ... --tier standard` (commit `c4033230`, ancestor of `origin/develop`; TENANTS.md "Standard tier") | `tier` | **Yes** (file present at the base of this branch) |
| F2 | `tenant.sh provision q2co --tier standard` (dry run) prints `Tier: standard`, 20 ports and the budget line `2 x 8 + 4 = 20 <= 20`, and writes nothing; id `q2co` has no registry row, env file, retired state or purge record | `provision-plan` / `id-in-use` | not checked |
| F3 | Deploy hold free (both files), `cd.yml` has no queued or in-progress run | `hold` / `cd` (after the 30 min wait) | not checked |
| F4 | `rpg-mmo-meta` is healthy before start: every container running, no `restart_count` change and no OOM flag over the last hour; its `StartedAt` values are recorded as the baseline for the restart stop rule | `meta-unhealthy` (a restart could not be attributed) | not checked |
| F5 | Images present, no pull of project images and no build: `rpg-mmo/gameserver-dotnet:dev` and `rpg-mmo/gateway:dev` resolve to the images the running dev stack uses (image ids and revision labels recorded); `heroiclabs/nakama:3.40.0`, `postgres:16.4-alpine`, `redis:7.4-alpine` present locally | `image` | not checked |
| F6 | `modules/nakama.so` can be copied from the dev stack into the archive tree, and the dev stack runs Nakama 3.40.0 (`start --apply` refuses without it, #562) | `plugin` | not checked |
| F7 | **Memory:** MemAvailable on the VM at setup is at least **1 500 MiB**. Arithmetic: the 10% stop line is 0.10 x MemTotal (about 780 MiB for 7.6 GiB; MemTotal is read at setup), the tenant is expected to take at most about 430 MiB (3.2), plus a margin of about 290 MiB | `memory` | not checked; no committed record gives this VM's MemAvailable |
| F8 | **Root disk:** free space on `/` is at least **1.5 GiB** before provisioning. Evidence of tightness: the root volume read 92-93% used with 2.34-2.41 GB available on 2026-12-17 (`RUNBOOK-CLOUD-VM.md` 11 "Disk hygiene"); the tenant is expected to add about 100-300 MiB; the stop line during the run is 512 MiB (3.6 S4). No cleanup, `docker prune` or volume resize is authorised by this plan | `disk` | not checked; likeliest stop |
| F9 | The tenant's whole block `base .. base+19` is free on the VM (`ss -lntu`), and the allocator picks a slot outside every `environments.tsv` and `tenants.tsv` row | `port` | not checked |
| F10 | On the VM: `docker compose` supports `config --environment` and `config --format json`; `sudo -n chown` works (TLS key ownership); `openssl`, `python3` and `flock` exist | `tooling` | not checked |
| F11 | Generator: state is `stopped` before start, same VPC and AZ, reaches the VM's private address on UDP after the temporary rule; the Go binary builds; `chronyc tracking` is synchronised on both hosts (offset under 0.2 s) | `generator` / `clock` | not checked |
| F12 | AWS CLI access works from the workstation for `describe-instances`, start and stop of the generator, and the security-group rule add, revoke and describe | `aws` | not checked |
| F13 | `TENANT_BACKUP_ROOT` is a writable session-owned directory and the purge dry run of `q2co` (after a dry deprovision plan) exits 0 | `purge` | not checked |
| F14 | Smoke after the tenant is up: 5 players for 15 s on `map_01`, then on `map_02`, each joins, seals and verifies 5/5; `/status` of both servers reads `sealed_required` true, `sim_critical_hz` 60, `sim_world_hz` 15 and the expected map id; the 5 players appear only on the targeted container | `smoke` / `shape` | not checked |

**Verdict: FEASIBLE on paper.** F7 and F8 are the conditions the shared VM is most likely to fail.

## 3. Expected values and rules (written before any run)

### 3.1 Reference values used

| Quantity | Value | Source |
|---|---|---|
| Map server, 25 players, I1 mix, 1 vCPU / 256 MiB, same VM | CPU median 7.6% (max 17.2%) of the quota; `docker stats` memory max 53 MiB (working set 76); no CFS throttling; tick p99 0.99 ms (0.99-1.48), mean 0.23 ms, highest non-empty bucket at most 5 ms (5-10); 0 overruns; 60.00 Hz; downstream 28.4 KiB/s (28.3-29.2) = 29.0 KB/s; snapshot interval p99 70.4 ms; shed 0.87%; received ratio 1.012 | `i1-20261210-p025-r1..r3` (I1 5.2, `TIER-SIZING.md` 1.4 and 2.1) |
| Same, dedicated host | tick p99 0.93 ms (0.92-0.94), mean 0.216 ms, 0 overruns; CPU median 7.7%; `docker stats` max 51-52 MiB; snapshot interval p99 69.2-71.8 ms; host busy 6.0% at 25 against 2.0% idle | `g1ab-20261216-b-p025-r1..r3` (G1 A/B 5) |
| Both containers loaded, 25 each, dev PC | `docker stats` max 45.8-48.2 MiB each, tick p99 0.50 ms each, 25 of 25 joined | `m557-20261215-loaded2-base`, `m557-20261215-loaded2-fix` (`2026-12-15-map02-memory-557.md` 4.4) |
| Map server idle | CPU median 0.90-0.95% of the quota, `docker stats` 17.2-27.8 MiB, every tick in the first (at most 0.5 ms) bucket; a fresh `map_02` idles within 0.2 MiB of `map_01` after the #557 fix | `i1-20261210-c0-idle-r1`, `-r2`; `m557-20261215-idle-after` |
| Host busy on the shared VM, I1 co-tenants, `docker stats` every 2 s | idle control 16.0-17.5% of 2 vCPU; +5 to +6.5 points with one container at 25 players; steal at most 1%; generator busy median 6% (max 26%) at 25 | I1 5.1, 5.2 |
| Starter tenant footprint on a 2-vCPU host | `docker stats` six-service sum 156.3 MiB idle, 162.9 loaded; MemAvailable drop per tenant 214.8 MiB idle, 221.4 loaded; root disk 94 MiB per tenant start; start to ready 14-15 s | `dens-20261217-*` (`2026-12-17-tenant-density.md` 14.2, 14.4) |
| Tenant services idle (`docker stats`, MiB) | gateway 12, Nakama 31-36, Postgres meta 42-45, Postgres game 42-47, Redis 5-6 | `i1-20261210-c0-idle-r1`, `-r2` (`TIER-SIZING.md` 1.4) |
| `gamestate` connections at simultaneous release of 25 players | peak 5 of the limit 20, 0 `53300`, 150 of 150 persisted (six cells) | `churn545-c0-r1-20261215T180049Z` .. `churn545-c2-r2-20261215T190944Z` (`2026-12-15-churn545-fix.md`) |
| Gate values | base-tick p99 `< 8.33 ms` (half of `1/SIM_CRITICAL_HZ`; ASSUMPTION), `16.67 ms` reported beside it; downstream `< 50 KB/s`; snapshot gap 250 ms (policy, unvalidated, G3 open); snapshot period `1/SIM_WORLD_HZ` = 66.67 ms | `READINESS-GATES.md` G1, G2, G3; loadtest README "Verdict" |

Unit rule (TIER-SIZING rule 4): loadtest prints KiB/s, the gate is KB/s; 1 KiB/s = 1.024 KB/s, so
50 KB/s = 48.83 KiB/s. Both are written wherever a figure sits near the gate.

### 3.2 Expected values

Point value with the range I would not be surprised by. "Per container" values are for **each**
loaded map server, in A (`map_01` only) and in B (both).

| Quantity | Expected | Reason |
|---|---|---|
| **Base-tick p99 per loaded container** | **1.0 ms** (0.9-1.5) in A and in B | I1 0.99 (0.99-1.48), G1 A/B 0.93; the buckets near 1 ms quantize it |
| Base-tick mean; highest non-empty bucket | 0.23 ms (0.2-0.3); at most 5 ms (2.5-10) | I1 5.2 |
| Overruns in the 60 s window, per container | **0** (0-1) | I1 and G1 A/B read 0 at 25 and 50; the counter is proven live only from 100 |
| Achieved tick, `/status` | 60.00 Hz (59.9-60.0) per container | I1 |
| **Container CPU per loaded container**, median / max, % of the 1-vCPU quota | **7.6 / 17** (6-10 / 12-30) | I1 7.6 / 17.2; G1 A/B 7.7. `docker stats` every 2-4 s sees a smaller max than the 1 s counters did |
| CFS throttled periods | 0 | I1: none up to 100 players |
| **`docker stats` memory max per loaded container** | **50 MiB** (45-60) | I1 53, G1 A/B 51-52, m557 45.8-48.2 |
| Idle `map_02` in A: CPU median / memory | 0.8% (0.5-1.5) / 22 MiB (17-30); every tick at most 0.5 ms | I1 idle, m557 idle after the fix |
| Downstream per client, per container | **28.4 KiB/s** (27-30) = **29.0 KB/s** (27.6-30.7), the same in A and B | I1; the maps are separate worlds with their own 300 enemies, so a second loaded map does not change a client's bytes |
| Snapshot interval p99, per process | 70 ms (68-75); bound 133.3 ms (2 x 66.67) | I1 70.4, G1 A/B 69.2-71.8 |
| Snapshot max gap, per process | **100 ms** (80-170); bound 250 ms | no committed 25-player reading of the max; I3 (10 bots, 3 600 s) max 85.4 ms, WAN soak 196.6 ms. This is the least anchored expectation here |
| Received ratio (computed, 2.4) | 1.01 (0.99-1.03) | I1 1.012; window-edge effect, validity bound 1.05 |
| Failed players, sealed binding verified | 0 failed; 25 of 25 sealed and verified, per process | I1, G1 A/B, m557 |
| **Co-hosting effect on a container's p99** (B minus A) | **none**: B median within the A range; difference at most 0.3 ms | the two loaded containers need about 2 x 8% of one vCPU, the whole demand about 35% of 2 vCPU (below), so the host is not CPU-contended |
| Host busy, median of the run window (% of 2 vCPU) | c0 **21** (14-32); A **26.5** (18-38); B **32** (22-46) | I1 control 16.0-17.5 plus about 4 points for an idle Standard tenant (density idle refit 4.01 per Starter tenant) plus the burn-in collector; A adds +5.5 (3.5-8) (I1 +5 to +6.5, G1 A/B +4); B adds about twice that over c0 (+11, 7-16), that is **B over A about the A increment over c0**. A reading far above 2 x the A increment is super-linear and is reported |
| Host steal, server / generator | at most 1% median, max at most 3% / at most 1% | I1 steal max 1% |
| Generator busy median (% of 2 vCPU) | A 7 (4-14), B 14 (8-26) | I1 6% at 25; B runs two processes |
| Host MemAvailable drop from the pre-tenant baseline | tenant idle (c0) **250 MiB** (190-340); A 280 (210-370); B **310** (230-430) | density slope 214.8 idle / 221.4 loaded for six services, plus a second map-server container (about 25 MiB idle, 50 loaded in `docker stats`, plus its `containerd-shim` and `docker-proxy`) |
| Minimum MemAvailable in B | at least baseline minus 430 MiB; the 10% line (about 780 MiB) is not reached if F7 held | F7 arithmetic |
| Tenant `docker stats` sum (7 services), MiB | c0 **181** (140-220); A 188 (150-230); B **213** (170-260) | density 156.3 / 162.9 for six services with one map server, plus 25 idle or 50 loaded |
| Shared services under this load | each of gateway, Nakama, Redis, Postgres meta, Postgres game median CPU at most 1% of one core (Postgres game up to 2%); memory within 5 MiB of idle except Postgres game (+10) | G6 5.4; `-join direct` keeps the gateway and Nakama idle |
| **`gamestate` connections, peak** | A **5** (3-8); B **10** (6-16); limit 20; no `53300` | churn545-fix peak 5 for 25 simultaneous releases; B releases 50 at once through two pools of 8 |
| Root disk used by the tenant | 100-300 MiB at the end of B | density 94 MiB per tenant start, plus WAL and logs |
| Tenant start to ready | 30 s (15-90) | density 14-15 s for Starter; a second server and a loaded VM add some |
| Kernel OOM kills, container restarts, swap use | 0, 0, none | I1 and the density run; swap state of this VM is read at setup and reported, no rule depends on it |

Total demand, as arithmetic: co-tenants about 16% (I1 control) + idle tenant 4 points + 2 loaded
containers x about 5.5 points (8% of one vCPU is 4 points of 2 vCPU, plus Docker and kernel
overhead) + generator-independent samplers 1 point = about 32%.

### 3.3 Absolute pass rules

Applied **per container, per valid run**, to both map servers in every valid B run (and, as a sanity
check on the control, to the loaded container of every valid A run). Gate values are the committed
ones; where a gate is an ASSUMPTION it is called that.

| # | Rule | Pass when |
|---|---|---|
| P1 | Base-tick p99 (G1 ASSUMPTION, `READINESS-GATES.md` G1) | `< 8.33 ms` over the process window; the `16.67 ms` reading is reported beside it |
| P2 | Overruns | no sustained overruns: at most 2 `gameserver_tick_overruns_total` increments in the 60 s window (I1: 0-2 is isolated), read with the 60 Hz liveness signal |
| P3 | Downstream (G2) | per client `< 50 KB/s`, that is `< 48.83 KiB/s` from loadtest |
| P4 | Memory and restarts (G7) | `docker stats` memory max `< 256 MiB` (the container limit), `OOMKilled` false, `RestartCount` and `StartedAt` unchanged |
| P5 | Snapshot gap (G3 policy value, G3 open) | max gap of a process `<= 250 ms` |
| P6 | Snapshot cadence | snapshot interval p99 `<= 2 x (1 / SIM_WORLD_HZ)`, `SIM_WORLD_HZ` read from `/status` (133.3 ms at 15 Hz) |
| P7 | Players | 0 failed players, 25 of 25 joined, 25 of 25 sealed with a verified binding, none dropped |
| P8 | Host memory headroom | MemAvailable / MemTotal `>= 10%` at every 1 Hz sample of the run |
| P9 | Database budget | peak `gamestate` connections `< 20` and no SQLSTATE `53300` in either map server's log |
| P10 | Frame loss | received ratio `>= 0.95` (and `<= 1.05` for validity, 3.5) |

A **failed player** is a result under P7, not an exclusion: losing players when two maps share a host
is a possible co-hosting effect. This overrides loadtest's own `INVALID` label for failed clients
(loadtest README "Verdict") for this record only; a failed player caused by a validity condition of
3.5 (for example the generator above 70% busy) makes the run INVALID instead. The verdict is a
function of these rules (3.9), never of one headline number.

### 3.4 Control rule

For each container, take the median over the valid runs of the per-run base-tick p99.

- **map_01:** B median p99 (both loaded) against A median p99 (`map_01` loaded, `map_02` idle). The
  same container, the same load of its own; the only difference is the second container's load.
- **map_02:** B median p99 against the supplementary A' arm (`map_02` alone loaded, 3.7) if it ran;
  otherwise against the A `map_01` median, **labelled a cross-container comparison** (same image and
  configuration, different container and port).

The difference B median minus A median is counted as a **co-hosting effect** only if it exceeds the
A range (A max minus A min over its valid runs) **plus** `max(0.5 ms, 50% of the A median)`. Below
that it is run-to-run noise on this host. The same side-by-side is reported for CPU median, memory
max, snapshot interval p99 and host busy, **with no rule attached**. A counted co-hosting effect is
**reported, not a fail by itself**: only P1-P10 decide the verdict. If a P rule fails in B and not
in A, the record says the failure is attributed to co-hosting only when the control rule counts an
effect on the same container.

The control is valid only if A passes P1-P10 for `map_01` in each valid A run, and the c0 runs pass
the drift check below. A control that fails the absolute rules makes the B comparison
**INCONCLUSIVE** (3.9): both arms degraded equally is invisible to a ratio (MEASUREMENT.md 4).

**Drift check.** `c0-r2` against `c0-r1`: MemAvailable within 150 MiB, host busy within 3 points,
steal within 1 point. A larger MemAvailable loss is reported as memory the loaded arms left on the
host before any arm is read.

### 3.5 Validity (read before any value)

A run is **INVALID**, excluded from every aggregate, listed with its reason and **repeated once**
(next free `r<n>`, run immediately), when:

- the generator exceeded **70% busy** (`us+sy` median of 2 vCPU) or **10% steal** median;
- the server host steal median exceeds **10%**;
- a server was **not empty at start**: `players_online` or connections above 0, or entities above the
  declared 300-entity baseline, on either map server;
- the **raw received ratio exceeds 1.05**, or cannot be computed (a missing `result.json`, a missing
  server counter, or fewer than two scrapes in the window);
- a **`cd.yml` deploy was active** at any time in the run, or the VM's container set outside
  `rpg-t-q2co` changed;
- the **sealed handshake was not verified** for every player (`sealed_binding_verified` below
  `sealed_players`, or `sealed_players` below the requested 25);
- fewer than **50 one-second samples** in the window for any tick histogram or for the host memory
  series, fewer than **12** `docker stats` samples per map-server container in the window, the median
  spacing of `docker-stats.log` samples outside **1.5-8 s**, vmstat missing on either host, or
  container facts missing;
- the players landed on the wrong container (2.4), or `chronyc tracking` is not synchronised or its
  offset exceeds 0.2 s on either host.

Stop-rule evidence (kernel OOM counter, container state, `df`) is read from an INVALID run too; P1 is
read from valid runs only. DEGRADED loadtest verdicts are results, not exclusions. A second INVALID
run of the same arm slot stops the session as an operational stop (3.6) and the record says which
arms are NOT RUN.

### 3.6 Stop rules

| # | Rule | Fires when, in any run, valid or not | Effect |
|---|---|---|---|
| S1 | OOM | `/proc/vmstat` `oom_kill` rises, or any tenant container reads `OOMKilled` | stop, tear down, record |
| S2 | Restart | any tenant container or any `rpg-mmo-meta` container restarts, exits, is recreated or changes `StartedAt`/`RestartCount` against the baseline of F4 | stop, tear down, record; a meta-stack event is also reported as unplanned for the burn-in |
| S3 | Host memory | MemAvailable / MemTotal `< 10%` at any 1 Hz sample | stop, tear down, record |
| S4 | Root disk | free space on `/` `< 512 MiB` after a run (`df`) | stop, tear down, record |

Operational stops (the remaining arms are NOT RUN, with the reason, never skipped silently): F-condition
failure (2.6); tenant not ready within **300 s** of `start` (all seven services running and healthy
where a healthcheck exists, `/status` players 0 and an advancing tick on both servers); a smoke that
does not join, seal and verify 5/5 on either map; the deploy hold lost, or held by another task for 30
min; a `cd.yml` run active for 30 min; the second INVALID run of one arm slot (3.5); the **timed phase
reaching 3 hours** (first c0 to last c0). A tick-gate failure (P1) is a **result**, not a stop: the
remaining runs continue so the verdict has its three repeats.

### 3.7 Design: arms, order, run ids, procedure, evidence

One session, one tenant, one host, one generator binary.

| Arm | State | Run ids (`q2co-20261221-<arm>-r<n>`) |
|---|---|---|
| `c0` | tenant up (both servers), **no players** (idle control, the footprint of the stack) | `c0-r1` before the first load, `c0-r2` after the last |
| `A` | **control:** `map_01` carries 25, `map_02` is up and idle | `A-r1`, `A-r2`, `A-r3` |
| `B` | **co-hosted:** `map_01` and `map_02` carry 25 each, started together | `B-r1`, `B-r2`, `B-r3` |
| `Ap` (A', **supplementary**, optional) | `map_02` alone carries 25, `map_01` idle; one run, placed after `B-r3`, only if the timed phase has used under 2 h | `Ap-r1` |

The run-id date prefix `20261221` is fixed here even if the session runs later; actual UTC times are
in the session facts. Order, interleaved so drift and VM state hit both arms alike:
`c0-r1`, `A-r1`, `B-r1`, `A-r2`, `B-r2`, `A-r3`, `B-r3`, [`Ap-r1`], `c0-r2`. A repeat of an INVALID run
takes the next free `r<n>` of its arm and runs at once. Three valid runs per arm; a single failing B
run fails its cell (conservative, as the density record). A pre-tenant fact snapshot (not a run, no
load): host MemAvailable, busy, disk and container list before `provision`, for the footprint of the
tenant.

Per run: take or renew the hold, check `cd.yml` and the baseline of F4, `run-start` (container set,
clean-start check on both `/status`, cgroup `cpu.stat`, `docker inspect`, `df`, samplers started),
10 s, the generator (idle: samplers only for 70 s, window = start + 5 s to + 65 s; loaded: the
loadtest processes of the arm, window per process as 2.3), `run-stop` (after-facts, `dmesg`, `df`,
`cpu.stat`), a **30 s gap** with both servers back at `players_online` 0 and the `gamestate` role
back to idle connections, then pull and mask the evidence. `analyze` decides INVALID and the stop
rules before the next run starts.

Tenant start (`provision q2co --tier standard`, dry run, then `--apply`; `start q2co`, dry run, then
`--apply`; wait for ready; record start-to-ready seconds, compose state, MemAvailable and `df`) runs
before `c0-r1`, with the smoke of F14, and is not itself a timed run.

Expected duration: setup and smoke about 30 min; timed phase about 9 runs x 3 min = 30 min (3-4 min
per run with holds and gaps); teardown about 15 min. The 3 h cap leaves room for one repeat per arm.

Evidence: `backend/loadtest/results/2026-12-21-q2co-<shortsha>/` with `server/<run>/`
(`docker-stats.log`, `/metrics` and `/status` scrapes, `vmstat`, `meminfo`/`vmstat` samples,
`cpu.stat` before/after, `gamestate` connection samples, `docker inspect` before/after, `dmesg`),
`generator/<run>/` (`result.json` per process, `vmstat`, runner state), `tenant/` (provision, start,
smoke, purge and verify output, start-to-ready), `session/` (instance times, setup facts, hold
files, SG rule ids, run log, audit) and `cleanup/`. Append-only: INVALID runs stay.

### 3.8 Cleanup (mandatory, in the controller's `finally`)

1. **The tenant is removed:** `stop q2co --apply`, `deprovision q2co --apply`, `purge q2co --waiver
   q2-cohost-load-test-tenant --apply` with the writable `TENANT_BACKUP_ROOT` of 2.5 item 7, then a
   verify listing containers, volumes (named and anonymous), networks, registry rows and retired
   state of `q2co` and of project `rpg-t-q2co`, which must be empty. A failed purge is retried
   after fixing its cause and recorded, never reported as a clean teardown.
2. Server host: the session directory, the copied `nakama.so`, tenant env files (shredded) and the
   session `TENANT_BACKUP_ROOT` removed. No image is removed that this session did not add (it adds
   none), and no `rpg-mmo-meta` object is touched.
3. Security-group rules of this session revoked **by rule id** and verified absent by `describe` (and
   the SSH rule if one was added).
4. Deploy hold: ours removed, another task's never touched.
5. The generator is **stopped** and `describe-instances` reads `stopped`.
6. Workstation: nothing sensitive was written; the audit scan of the results directory passes.
7. The exact UTC window of 2.5 item 4 is written down for the burn-in addendum, together with the
   statement whether any `rpg-mmo-meta` container changed (expected: none).

The results section states, with timestamps: tenant purged, rules revoked, hold cleared, generator
stopped.

### 3.9 Verdict and analysis rules (fixed now)

1. **Per run and container:** P1-P10 evaluated from the valid runs only; every figure carries its
   run id; medians and ranges over the three valid runs.
2. **Verdict**, one word for the co-hosted shape at 25 + 25 on this VM:
   - **PASS:** at least three valid B runs, every valid B run passes P1-P10 on **both** containers, the
     control is valid (three valid A runs passing P1-P10 for `map_01`, drift check ok) and no stop
     rule fired.
   - **FAIL:** any valid B run fails any of P1-P10 on either container, or S1-S4 fired during an A or B
     run. The record names the rule, the container and the run ids.
   - **INCONCLUSIVE:** fewer than three valid B runs, an operational stop before them, a failed or
     missing control, or the F-conditions not met. Never rounded to PASS or FAIL.
3. **Co-hosting effect** (3.4) is reported for each container whatever the verdict.
4. **Footprint:** per-container CPU and memory, tenant seven-service sum and MemAvailable drop per arm
   from `docker stats` and the host samples; the difference between the host drop and the
   `docker stats` sum is "memory outside `docker stats`" (arithmetic residual, not a decomposition).
5. **Expected vs measured:** a table of 3.2 against the results; a prediction that missed is marked
   in the results, not edited in 3.2.
6. **What a PASS licenses, and nothing more:** "one Standard tenant on the shared `m7i-flex.large`
   test VM carried 25 + 25 sealed bots that never attack, `-join direct`, 60 s windows, three valid
   runs, with every container inside the gate values of 3.3". Not a capacity, not a CCU, not a price,
   not a statement about other host shapes or mixes. Follow-up edits (TIER-SIZING 3.2 run 2 and 4.2,
   READINESS-GATES, READINESS-REVIEW condition 11, issue #566) depend on this verdict and are done by
   the task lead from the results section.

### 3.10 What this run cannot conclude, decided in advance

- **One host type and day.** One shared burstable `m7i-flex.large` with co-tenants measured, not
  controlled; the I1-to-D1 100-player drift (`TIER-SIZING.md` 5.1) shows host-and-day variation. The
  nightly smoke window is avoided on purpose, so its interference is not measured.
- **Synthetic bots, one cell.** 25 + 25 sealed bots that never attack, `-movement cluster`, 300
  enemies per map, `-join direct`: the gateway and Nakama are not on the path, no real combat, no
  player moves between `map_01` and `map_02`, no 50 + 25 or 2 x 50 mix, and no map transfer.
- **60 s steady windows, three per arm.** Nothing about hours, memory growth over uptime, database
  and log growth, or the 30 s save sweeps beyond what falls inside a window.
- **One container shape.** 1 vCPU / 256 MiB per map server, stock `GAMESERVER_*` knobs; other quotas
  are UNKNOWN.
- **Images of the shared dev stack,** not a pinned release image; the build is recorded, not chosen.
- **A counted co-hosting effect or its absence is for this tick histogram only.** The histogram is a
  bucket bound; max tick is not read; p99 below 1 ms is quantized by the bucket edges.
- **Zeros that cannot move.** `oom_kill` has no positive control; the overrun counter is proven live
  at 100+ players, not at 25; swap is not used by the rules.
- **Not an isolation verdict, not a burn-in input.** Whether load in one tenant moves another tenant
  (J1) and whether the `rpg-mmo-meta` stack stayed stable are other records; this one only records
  the window and any event it observed.
- **The 8.33 ms gate and the 250 ms gap are policy values** (G1 ASSUMPTION, G3 open); the pass rules
  use them because they are the committed ones, not because they are validated.


## 4. Session result: BLOCKED at F4 (2026-12-21 UTC)

**Session status: BLOCKED (`meta-unhealthy`, F4). Co-hosted verdict: INCONCLUSIVE under
3.9 item 2. No tenant was provisioned and no load run occurred.** Sections 1-3, including the
historical status paragraph at the top, are preserved from pre-registration commit `8ead4b86`.
Evidence: `../../loadtest/results/2026-12-21-q2co-8ead4b8/summary.json` and that directory's
`session/`, `cleanup/` files. Helpers are in `2026-12-21-q2-cohost-load/`.

### 4.1 Why the session stopped

F4 says **"every container running"** for the `rpg-mmo-meta` project. Both read-only VM snapshots
contained 17 containers in that project: 16 running and the retained one-shot
`rpg-mmo-meta-postgres-game-roles-1` (`postgres-game-roles`) exited. The final snapshot confirms
exit code **0**, restart count **0**, OOMKilled **false**, with its last finish at
`2026-12-20T19:47:28.598564647Z`. The running containers had restart count 0 and OOMKilled false;
all defined healthchecks were healthy. Their identities, images, StartedAt, restart counters
and states were unchanged between the two snapshots.

This is a successful one-shot initializer, **not evidence of an unhealthy running service**.
The pre-registration does not exempt it from F4. Section 2.6 requires a stop with the named
reason rather than a workaround, so this session did not reinterpret the rule, start/recreate
the initializer or touch any meta-stack container. The task lead must resolve the condition
in a new pre-registration before a later execution; this record supplies no passing cell.

### 4.2 Environment and preflight evidence

The first SSH attempt timed out. The optional workstation-only SSH rule authorised in 2.5
item 5 made read-only access possible. It was revoked and verified absent after that attempt;
a second such rule for final verification was also revoked and verified absent. Addresses and
cloud host identifiers were masked before writing evidence. No secret or tenant env was read.

| Observation | Result | Evidence |
|---|---|---|
| Pre-registration / source | `8ead4b86`; assigned branch unchanged | `session/preflight-git.json` |
| Server / generator | `m7i-flex.large` / `c7i-flex.large`, same VPC and AZ; generator stopped at both checks | `session/final/preflight-instances.json` |
| UTC observation | first preflight `2026-12-21T03:12:25.696645+00:00`; last VM facts `2026-12-21T03:15:17.036821+00:00`; access cleanup `2026-12-21T03:15:20.807695+00:00` | session and cleanup timestamps |
| Nightly exclusion | checks around 03:12-03:15Z, outside 09:41-16:02Z; no tenant started | timestamps |
| F3 deploy holds | both current and legacy paths absent at both VM checks; no hold taken | `session/final/preflight-vm.json` |
| CD | 100 latest `cd.yml` runs checked in final snapshot, 0 active | `session/final/preflight-cd.json` |
| F4 | **BLOCKED**, exited successful one-shot among 17 meta-project containers | `session/final/preflight-assessment.json` |
| F5 images | all five required tags present; game server and gateway `:dev` IDs match running dev containers; revision `385edcf5c5ab4bbf5d7a9ccb8edef620399acb6d` | final VM image/container facts |
| F7 memory | MemTotal 7776.17 MiB, MemAvailable **5430.93 MiB**, above 1,500 MiB | final VM memory facts |
| F8 root disk | available **13009.15 MiB**, above 1,536 MiB; no cleanup or resize performed | final VM disk facts |
| Server clock | chrony normal, offset below 0.2 s | final VM chrony facts |
| Burn-in collector | timer active/waiting at both checks, left running | final VM timer facts |
| Remaining setup | F2 provision plan/id, F6 plugin copy, F9 ports, complete F10 tooling, generator clock/build and start/stop permission checks, F13 purge plan and F14 smoke **NOT RUN** | stop before setup |

The `attempt2` assessment reports no blocker among its limited image/memory/disk checks. It was
an incomplete automated assessment, not a clearance to run: inspection found F4, and the final
assessment records that blocker. Docker's returned event buffer is supplementary evidence and
is not claimed to establish a full hour of event coverage.

### 4.3 Registered run table and analysis

| Registered run id | Arm | Execution | Reason |
|---|---|---|---|
| `q2co-20261221-c0-r1` | c0 | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-A-r1` | A | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-B-r1` | B | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-A-r2` | A | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-B-r2` | B | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-A-r3` | A | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-B-r3` | B | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-Ap-r1` | Ap | NOT RUN | F4 `meta-unhealthy` |
| `q2co-20261221-c0-r2` | c0 | NOT RUN | F4 `meta-unhealthy` |

`Ap-r1` is supplementary; it and all eight mandatory runs were not reached. Both five-player
smokes are also NOT RUN. Valid A runs: **0/3**. Valid B runs: **0/3**. Invalid runs: **0**.
There are no docker-stats samples, process windows or per-container performance results.

| Required measurement (both containers) | Result |
|---|---|
| Tick p99, overruns and histogram liveness | NOT MEASURED |
| CPU median/max, memory max and CFS throttling | NOT MEASURED |
| KiB/s per client, snapshot interval p99 and max gap, received ratio | NOT MEASURED |
| Players, sealed binding and database connection peak | NOT MEASURED |
| Run-window host busy and minimum MemAvailable | NOT MEASURED |

The control rule of 3.4 and absolute rules P1-P10 cannot be evaluated. S1-S4 did not have a run
in which to be evaluated. Expected values in 3.2 remain untested; the setup memory and disk
readings above are feasibility readings, not a tenant footprint. No co-hosting effect, capacity
claim, gate closure or change to the Standard offer follows from this session.

### 4.4 Teardown and burn-in addendum

| Item | Evidence / final state |
|---|---|
| Tenant | never provisioned or started; stop/deprovision/purge NOT RUN because no tenant was created |
| Containers, volumes, networks | final project-label checks and `rpgt-q2co` / `rpg-t-q2co` prefix checks each found **0**; command exits 0 |
| Registry / retired state | NOT CHECKED: no tenant setup/archive was created, no tenant command ran |
| VM files / backup root / env | **0** created; remote Python ran from stdin; no env read or copied |
| SSH rules | **2** temporary TCP/22 workstation `/32` rules added in separate attempts, **2** revoked by rule id, **0** remaining in their post-revoke describe results; see both `cleanup/ssh-access*.json` |
| Game UDP rules | **0** created |
| Generator | never started; final describe reads **stopped** |
| Hold | never taken; both files absent in final VM facts; nothing cleared or removed |
| Meta stack / burn-in | **0** mutations issued; 17 container snapshots unchanged; collector timer left active |

**Burn-in interference window: NONE.** First provision, first tenant start and last purge are
all not applicable: no tenant existed in this session. The exact read-only observation window
is in 4.2 and `summary.json`; it is not a tenant load window or a planned meta-stack event.
No meta-stack event is attributable to a session mutation. The short snapshots do not make a
claim about the remaining seven-day burn-in.

### 4.5 Checks and limitations

Only Python syntax compilation, JSON parsing, evidence identifier scans, pre-registration
preservation and diff checks are used for this subtask; no test suite runs. Exact check counts
and commands are in `2026-12-21-q2-cohost-load/worker-report.md` and the results audit file.
No generator binary, server-arm or gen-arm execution harness was needed after the feasibility
stop. Existing density helpers supplied the AWS/SSH approach; their host roles were reversed
as specified for this run. No changelog, readiness document, sizing document or issue was edited
by this worker, and nothing was staged or committed.

## 5. Amendment A1 to the pre-registration (2026-12-21, before session 2)

**Written after session 1 stopped at F4 (section 4) and before session 2 starts. No load run has
happened in this record; no number in this file was known when this amendment was written.** It
changes one feasibility condition and the results directory, and nothing else. Sections 1-3 stay as
committed in `8ead4b86`; where they conflict with this section, this section governs session 2.

**A1.1 F4 replaced.** F4 now reads: *`rpg-mmo-meta` is healthy before start.* Every **long-running**
service of the project is `running`, and healthy where it defines a healthcheck. A **one-shot**
service (a service whose compose definition has no restart policy and runs to completion: in this
project `postgres-game-roles`, and `minio-buckets` if present) may be `exited` with exit code **0**,
`RestartCount` 0 and `OOMKilled` false. A one-shot with a non-zero exit code, or any long-running
service not running, still stops the session with `meta-unhealthy`. `StartedAt`, `RestartCount`,
state and exit code of **every** container of the project, one-shots included, are recorded as the
baseline of S2. Reason: the literal "every container running" cannot hold for a healthy compose
project that retains a completed initializer (section 4.1); the condition exists to prove the
co-tenant stack is healthy and to give S2 a baseline, and the replacement keeps both.

**A1.2 S2 unchanged in intent.** A one-shot that starts again, changes exit code or `StartedAt`, or
disappears, counts as a change against the baseline under S2, as for any other container.

**A1.3 Results directory.** Session 2 writes to
`backend/loadtest/results/2026-12-21-q2co-<shortsha>/`, where `<shortsha>` is the short sha of the
commit that adds this amendment. Session 1's directory `2026-12-21-q2co-8ead4b8/` stays as committed.

**A1.4 Run ids unchanged.** Session 1 issued no run id (section 4.3), so the run ids of 3.7 are used
as registered. Session 2 results go into section 6 and later.

## 6. Session 2 result: BLOCKED during F2 state inspection (2026-12-21 UTC)

**Session status: BLOCKED (`provision-plan`, F2 not established). Co-hosted verdict:
INCONCLUSIVE under 3.9 item 2. No tenant was provisioned and no load run occurred.**
Sections 1-5 are preserved from amendment commit `1de99ba5`. Evidence is in
`../../loadtest/results/2026-12-21-q2co-1de99ba/`, including `summary.json`.

### 6.1 What stopped execution

Amendment A1 resolved session 1's F4 stop: all **17** meta-project containers satisfied
the amended check (16 running services and one successful retained initializer).
The next setup attempt stopped before F2 could establish that the tenant id and
allocated block were free. The new setup helper tried an **unprivileged filesystem
read** of the live tenant registry and received `PermissionError` on its protected
state directory. See `resume/session/server-setup-output.json` and the retained
traceback. This is a helper/access limitation, **not evidence that `q2co` exists or
that the shared stack is unhealthy**. The helper had not invoked `tenant.sh` yet.
The session stopped and cleaned up; it did not bypass the registry check or change
permissions on live state. A future setup needs an explicit read of the protected
registry and state through the available operator privilege before F2 can be decided.

A separate read-only tooling probe found `age` and `age-keygen` present but the
default operator tenant-secrets identity absent (`session/tenant-secret-tooling-probe.json`).
The archived provisioning scripts require that identity for `provision --apply`.
No identity was created, copied or read; provision was not reached, so this is a
second setup dependency, **not an observed provision refusal**. Source inspection
also found that F13's purge after a *dry* deprovision plan leaves a registered
tenant that `purge-tenant.sh` refuses; F13 was not executed. These dependencies
need resolution before another execution; sections 1-5 are not reinterpreted here.

### 6.2 Environment and setup observations

| Observation | Session 2 evidence / result |
|---|---|
| Source | amendment `1de99ba5`, original registration `8ead4b86`; deploy/loadtest/shared source trees equal between those commits (`session/source-tree-comparison.json`) |
| Hosts | shared `m7i-flex.large` server and separate `c7i-flex.large` generator, same VPC and AZ |
| CD and holds before setup | 100 latest CD rows in each of 2 snapshots, 0 active; both hold paths initially absent |
| F4 (A1) | 17/17 containers passed; identities/states/images/StartedAt/restart/OOM/health fields unchanged in the final comparison |
| F5 images | all five required local tags present; game-server/gateway dev tags match running dev containers; revision `385edcf5c5ab4bbf5d7a9ccb8edef620399acb6d` |
| F7 host memory | MemTotal **7776.17 MiB**, MemAvailable **5438.68 MiB**, above 1,500 MiB |
| F8 disk | available **13004.45 MiB**, above 1,536 MiB; total **48526.87 MiB** |
| Setup differences from 2.2 / 3.2 | root filesystem is about 47.4 GiB, rather than the registered approximate 29 GB; pre-existing swap used **770.60 MiB**; no disk or swap configuration changed |
| Generator build | 2/2 cross-builds succeeded, identical SHA256 `961274fe1f1fd8fab7b78401fe9d912571431a18818943d4ef590c15da0d033c`; Linux amd64, CGO off, Go 1.27.0; second copy uploaded |
| Generator start / clock | start requested `2026-12-21T03:29:39.074318Z` from stopped; server and generator chrony normal, offsets below 0.2 s |
| Burn-in timer | active/waiting before and after setup, never stopped |
| Tenant readiness / smoke / timed phase | NOT RUN; no tenant command, process window or loadtest process started |

The first controller was stopped by its verified, session-owned PID while waiting
for generator SSH, before tenant setup, so the task lead's new cleanup instruction
could be applied. `resume2.py` reconstructed only this session's rule ids and hold,
renewed the hold, and continued setup. The interruption and resumption are retained
in `resume/session/events/001-controller-resumed.json`; no timed evidence was lost.

### 6.3 Registered runs, rules and expectations

| Registered run id | Arm | Execution / validity | Reason |
|---|---|---|---|
| `q2co-20261221-c0-r1` | c0 | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-A-r1` | A | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-B-r1` | B | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-A-r2` | A | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-B-r2` | B | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-A-r3` | A | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-B-r3` | B | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-Ap-r1` | Ap | NOT RUN / not evaluated | F2 state inspection incomplete |
| `q2co-20261221-c0-r2` | c0 | NOT RUN / not evaluated | F2 state inspection incomplete |

Valid A **0/3**, valid B **0/3**, invalid runs **0**, mandatory runs executed **0/8**,
supplementary Ap **0/1**, five-player smokes **0/2**. No run id was issued to a
generator process; these are the registered ids of the arms not reached.

| Required measurement, for both `map_01` and `map_02` | Result |
|---|---|
| Tick p99, 16.67 ms comparison, mean, overruns and 60 Hz liveness | NOT MEASURED |
| CPU median/max, memory max, CFS throttling; all seven tenant services | NOT MEASURED |
| KiB/s per client, snapshot interval p99, max gap and received ratio | NOT MEASURED |
| Joined/failed/sealed players, binding and right-container checks | NOT MEASURED |
| Run-window host busy/steal, minimum MemAvailable and database connection peak | NOT MEASURED |

P1-P10, S1-S4, the A/B control comparison, c0 drift and co-hosting attribution are
**NOT EVALUATED**. The loaded expectations in 3.2 remain untested: setup memory,
disk and clock readings are not tenant-footprint or performance results. The
pre-existing swap occupancy differs from the expected "none" baseline, but no
run or paging series exists to attribute activity to this session. No capacity,
gate closure, Standard offer change or #566 closure follows from this result.

### 6.4 Teardown, generator handover and burn-in window

| Item | Evidence / final state |
|---|---|
| Tenant lifecycle | provision/start/stop/deprovision/purge NOT RUN: no tenant created; no purge is claimed |
| Tenant Docker objects | 0 containers, 0 volumes, 0 networks by project label and name prefix; all 6 list commands succeeded |
| Session tenant state | no local registry row or retired state; global live state remains unverified because the setup read failed |
| Server and generator files | both exact session directories removed, verified; no tenant env/secret or backup created |
| Temporary network rules | 3 SSH workstation /32 rules created across the probe and execution, 3 revoked by rule id, 0 remaining; 0 game UDP rules |
| Deploy hold | taken as `owner=cohost-load`, `task=q2-cohost-load`, 20-minute expiry and renewed during setup/teardown; both paths absent at `2026-12-21T03:37:19.835208Z` |
| Generator | **left running for lane E by task lead instruction** `msg_387cf35255c6`; state running verified `2026-12-21T03:37:27.063241Z`; lane E owns stopping it |
| Handover notification | hold-cleared status sent before this record; direct reply receipt `msg_c4ff6f16ba6c` |
| Meta / burn-in | 0 mutations issued; 17/17 snapshots unchanged; collector timer left active |

The generator handover explicitly overrides the original generator-stop step for
this execution. It is reported as a handover, not as a stopped generator. Cleanup
reported **0 errors**. See `resume/cleanup/`, `resume/server-setup/cleanup/`, and
`resume/session/hold-cleared.json`, plus the separate probe's rule-revocation file.

**Burn-in tenant interference window: NONE.** First provision, first tenant start
and last purge are all null because no tenant existed. The generator's start on
the separate instance is recorded above; it sent no game load. No meta-stack
container changed during the observed snapshots. These observations do not
establish the remainder of the seven-day burn-in or a full hour of Docker history.

### 6.5 Validation and limits

Only Python syntax compilation, JSON parsing, identifier/secret scans,
sections-1-5 preservation and diff checks are used. Exact counts and NOT_RUN
commands are in `2026-12-21-q2-cohost-load/worker-report-session2.md` and
`session/audit.json`. No test suite ran. All session-1 helpers/evidence remain
unchanged. Readiness/sizing/changelog/issue changes belong to the task lead; no
such change, stage, commit, merge or push was made by this worker.

## 7. Amendment A2 to the pre-registration (2026-12-21, before session 3)

**Written after session 2 stopped during F2 (section 6) and before session 3 starts. No load run
has happened in this record.** It fixes how the setup reads protected state and where the tenant's
throwaway secrets identity lives, and reorders one check. Load shape, arms, run ids, expected
values, pass, control, validity and stop rules of sections 2.3-3.9 are unchanged. Where sections
1-5 conflict with this section, this section governs session 3.

**A2.1 F2 and F9: protected registry read.** The live `tenant/state/` of the VM checkout is not
readable by the SSH user. Session 3 reads `environments.tsv` and the live `tenant/state/tenants.tsv`
**read-only through `sudo -n cat`** (and lists `tenant/state/` with `sudo -n ls`), copies the rows
into the session's own state as reserved rows exactly as the session-2 helper does, and never writes,
moves or changes permissions on the live state. F2 then holds when `q2co` has no row, env file,
retired state or purge record in the live state and the provision dry run in the session archive
prints `Tier: standard`, 20 ports and the budget line. F9 holds when the chosen block does not
overlap any live or reserved row and `ss -lntu` shows it free. A failed `sudo -n` read stops with
`provision-plan`.

**A2.2 Tenant secrets identity: session-owned and throwaway.** The tenant scripts need an age
identity (`TENANT_SECRETS_IDENTITY`, `tenant/secrets.sh`). The operator's identity is **not** used,
read or copied. Session 3 generates a new identity with `age-keygen` into a session-owned tmpfs path
under `/dev/shm` (mode 0600, owned by the user that runs `tenant.sh`, outside the archive and the
session state), points `TENANT_SECRETS_IDENTITY` at it for every tenant command, and shreds it after
the purge, as the 2026-12-20 tenant-secrets drill did (`deploy/docs/drills/2026-12-20-tenant-secrets-files.md`,
"Age identity" row). The identity, its public key and the ciphertext it opens are never written to
the workstation or the repository. Its absence after teardown is verified and recorded. The tenant
runs entirely from the session archive and the session's own `TENANT_STATE_DIR`; the live registry
never gets a `q2co` row.

**A2.3 F13 reordered.** At setup, F13 checks only that the session's `TENANT_BACKUP_ROOT` exists, is
session-owned and writable. The purge dry run runs during teardown, after `deprovision q2co --apply`
and before `purge ... --apply` (purge refuses a registered tenant, so a dry deprovision cannot
precede it). A failing purge dry run is fixed and retried under 3.8 item 1, never skipped.

**A2.4 Results directory.** Session 3 writes to `backend/loadtest/results/2026-12-21-q2co-<shortsha>/`,
where `<shortsha>` is the short sha of the commit that adds this amendment. Run ids stay as
registered (sessions 1 and 2 issued none). Session 3 results go into section 8 and later.

**A2.5 Hand-over.** The VM and the generator are serialised with lane E through the deploy hold. Session
3 starts only after the run lead reports the VM free, takes the hold as before (15 minute renewals),
and stops the generator at the end unless the run lead says another lane takes it over.
