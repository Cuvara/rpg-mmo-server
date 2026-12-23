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
metrics for `map_02`; metrics ports are published on the loopback address only.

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
- `-gameserver-metrics ''` is forced: the tenant's metrics ports listen on the loopback address of the server
  host, so the generator cannot scrape them. loadtest therefore reports **no received-snapshot
  ratio** (the density record 13 item 2 lost the `> 1.05` validity check this way). This record
  computes the ratio after the run instead (2.4, 3.5); a run whose ratio cannot be computed is
  INVALID, never "ratio not exceeded".

### 2.4 Instruments

| Quantity | Instrument |
|---|---|
| Per container CPU and memory (both map servers, all other tenant services) | `docker stats --no-stream --format ...` on the tenant's seven containers in a loop **with `sleep 2` between calls**, timestamped per sample, on the server host. Co-tenant context: one `docker stats --no-stream` of every container at the start and end of each run, not in the loop |
| CFS throttling per map-server container | `cpu.stat` (`nr_periods`, `nr_throttled`, `throttled_usec`) of each container's cgroup read before and after each run |
| Tick p50 / p99 / mean, overruns, achieved Hz | per map server, `gameserver_tick_duration_seconds` histogram and `gameserver_tick_overruns_total` from the loopback address at `<base+3>` and `<base+19>`, plus `/status` (`achieved_tick_hz`, `players_online`, `entities`, `sim_critical_hz`, `sim_world_hz`, `sealed_required`), scraped on the VM once per second over the whole run and once before and once after. p99 is bucket-differenced over each loadtest process's window from the scrapes nearest to its start and end (within 1 s) and interpolated inside a bucket (edges 0.5, 1, 2.5, 5, 10, 25 ms ...); the 8.33 ms limit sits inside the 5-10 ms bucket |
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
   stay on the loopback address.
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

## 8. Session 3 result: INVALID, no load generated (2026-12-21 UTC)

**Session status: INVALID (instrument failure: the generator started no `loadtest` process). Co-hosted
verdict: INCONCLUSIVE under 3.9 item 2.** Sections 1-7 are unchanged. Evidence is in
`../../loadtest/results/2026-12-21-q2co-fb78ea4/session3-run2` .. `session3-run10`; helpers are
`2026-12-21-q2-cohost-load/{run_controller.py,session3.py,remote3.py,standard-arm.sh,standard-gen.sh,host-sampler.py}`
as committed in `d2ab7969`. The session-3 worker lost its credentials before it reported; its
background controller kept running and finished on its own. This section is written by the session-4
worker from the committed evidence, before session 4 put any load on the VM.

### 8.1 Attempts

| Attempt dir | Stopped at | Tenant provisioned and started | Teardown |
|---|---|---|---|
| `session3-run2` | server setup traceback in `remote3.py` | no | tenant step failed, session directory left on the VM (found by the next attempt) |
| `session3-run3` | `mkdir` of the session directory: already exists | no | no errors |
| `session3-run4` | F11 clock: generator offset not yet below 0.2 s after a fresh boot | no | no errors |
| `session3-run5` | controller bug (`SEEN_SECRETS` attribute) | yes, 05:09:10Z provision, 05:09:28Z start | purged 05:09:44Z, 0 objects left |
| `session3-run6` | controller bug (`JOIN_TOKEN_SECRET` key) | yes, 05:13:05Z / 05:13:25Z | purged 05:13:40Z, 0 objects left |
| `session3-run7` | generator env directory missing | yes, 05:17:23Z / 05:17:44Z | purged 05:18:01Z, 0 objects left |
| `session3-run8` | SSH to the VM timed out | no | final VM facts not read (SSH) |
| `session3-run9` | generator env directory missing | yes, 05:33:23Z / 05:33:42Z | purged 05:34:00Z, 0 objects left |
| `session3-run10` | ran all nine arms in the registered order | yes, 05:37:18Z / 05:37:38Z | purged 05:51:16Z, 0 objects left |

`session3-run10` printed `COMPLETE` and wrote `"verdict": "PASS_PENDING_ANALYSIS"` in
`section8-run-results.json`. **That status is false.** No load reached either map server.

### 8.2 Why session3-run10 is INVALID

- **Cause.** `standard-gen.sh` (on the generator) builds its loadtest processes from a loop
  `while read -r ID UDP; ... done < "$BASE/tenants.tsv"`. That file exists only on the **server**, under
  `runs/<run id>/tenants.tsv` (written by `standard-arm.sh run-start`). Nothing copied it to the
  generator. The redirect failed; the script runs with `set -uo pipefail` and without `-e`, so the loop
  body never ran and the script went on to `sleep 7` and exited 0. The second column of that file is
  the **metrics** port (`base+3`, `base+19`), not the game UDP port, so a copy would also have sent the
  players to the wrong port.
- **Evidence of no load.** 0 `result.json` files and 0 per-process directories under `generator/`;
  the `B-r1` generator window is 7 s (05:41:45.125Z to 05:41:52.129Z); `players_online` is 0 in every
  1 Hz `/status` sample of both map servers in every run; both map servers read about 1% CPU in
  `docker stats` (`rpgt-q2co-gameserver` 1.27%, `rpgt-q2co-gameserver-map02` 1.18%, 30.6 MiB, in `B-r1`).
- **Missed by the controller.** It checked only exit codes. Every helper exited 0, so the controller
  advanced through all arms and wrote a status that no evidence supports.
- **Second instrument defect.** The evidence mask replaced every 12-digit run of digits with
  `<account>`, which also hits float fractions: two `tenant-q2co-map02-1hz.ndjson` files
  (`B-r3`, `c0-r2`) contain `"hz": 60.<account>` and do not parse as JSON. No value of this session is
  used, so nothing is lost, but session 4 must not reuse that mask on numeric evidence.
- **Missing instruments, found while reading the helpers.** The session-3 helpers did not run the F14
  smoke, did not read `cpu.stat`, did not sample `gamestate` connections, and did not scrape
  `gameserver_snapshots_sent_total` (needed for the received ratio of 3.5 and P10). A run without those
  would have been INVALID under 3.5 even with load.

All session-3 run data is INVALID (instrument failure). It is excluded from every aggregate. No
per-container value, control comparison or verdict follows from it.

### 8.3 Teardown and burn-in window of session 3

Verified by the task lead after the session and by the committed evidence: the generator instance
reads `stopped` (`session3-run10/cleanup/generator-stopped.json`, 05:51:57Z); the four temporary
security-group rules of `session3-run10` were revoked by rule id and `describe` shows none
(`cleanup/rules.json`); both deploy-hold paths are absent (`session/hold-cleared.json`, 05:51:31Z);
no `rpgt-q2co*` container, `rpg-t-q2co` volume or network, registry row or retired state remains
(`server-setup/cleanup/verify.json`); the throwaway age identity is shredded and absent
(`server-setup/cleanup/identity.json`).

**Burn-in tenant window of session 3:** tenant containers existed in five short windows, first
provision 05:09:10Z, last purge 05:51:16Z (2026-12-21). No `rpg-mmo-meta` container was touched by any
command of the session.

## 9. Amendment A3 to the pre-registration (2026-12-21, order asserted)

**Written after session 3 (section 8), with the run procedure asserting that it was in force before
session 4 started the generator or provisioned a tenant. No valid load run had happened in this record
at the time.** It adds guards against the instrument failure of section 8 and sets new run ids.
Everything else in sections 1-7 (load shape, arms, order, instruments, expected values, pass, control,
validity, stop and cleanup rules, A1, A2) is unchanged. A3 changes no expected value or pass rule.

**Order note (2026-12-21):** A3 first appears in commit `01b2c37e`, after session 4's timed phase
(`06:14:01Z`-`06:35:19Z`). Its order before the run is therefore asserted from the run procedure and
evidence, not proven by commit history.

**A3.1 Process-count guard.** The generator helper refuses to run an arm unless it starts the expected
number of `loadtest` processes: **0** for `c0`, **1** for `A` and `A'` (`Ap`), **2** for `B`. The game
UDP port and server id of each process are passed to it explicitly by the controller, not read from a
file. A loaded arm is **INVALID** unless every expected `result.json` exists and reports
`client.players_joined` equal to the requested 25 (and `client.players_requested` 25). A generator
that started fewer processes than expected stops the arm with a non-zero exit, and the controller
records it as INVALID.

**A3.2 No verdict from the controller.** The controller does not print `COMPLETE`, `PASS` or any
verdict, and writes no verdict field. It records what ran (exit codes, process counts, result files
found). Validity, P1-P10, the control rule and the verdict come only from the analysis written into
this record.

**A3.3 Run ids and evidence directory.** Session-3 run ids are void. Session 4 issues run ids
`q2co-20261221-s4-<arm>-r<n>` (for example `q2co-20261221-s4-B-r1`) and writes to attempt directories
`session4-<n>` under the same results directory `backend/loadtest/results/2026-12-21-q2co-fb78ea4/`.
Repeat and order rules of 3.5 and 3.7 apply to these ids unchanged.

## 10. Session 4 result: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading — `map_01`, `q2co-20261221-s4-B-r1` (2026-12-21 UTC)

**Verdict:** FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading. Rule **P2** (overruns) failed on **`map_01`** (`rpgt-q2co-gameserver`) in
valid run **`q2co-20261221-s4-B-r1`**: **3** `gameserver_tick_overruns_total` increments in the 60 s
window, where P2 allows at most 2. Every other P rule passed on both containers in all three valid B
runs. The control rule (3.4) **counts no co-hosting effect** on either container. Under 3.4 this means
the P2 failure is **not** attributed to co-hosting. The drift check also **failed**, by 0.5 points of host
busy, so the control is formally not valid (10.4). No stop rule fired. All ten timed runs are **valid**
under 3.5 and A3; both five-player smokes passed F14, and 3.5 does not apply to them because their
samples are short and their received ratio is 1.071. None was repeated.

Evidence: `../../loadtest/results/2026-12-21-q2co-fb78ea4/session4-2/` (`summary.json`, per-run
`session/analysis-<run>.json`, `server/<run>/`, `generator/<run>/`, `tenant/`, `cleanup/`). Helpers:
`2026-12-21-q2-cohost-load/{session4.py,standard-arm4.sh,standard-gen4.sh,host-sampler4.py,analyze4.py,summarize4.py}`.
The session-2/3 plumbing (`session2.py`, `session3.py`, `remote.py`, `remote3.py`, `preflight-vm.py`) was
reused unchanged during the run. Some of these helpers were edited after the run for hygiene (list in 10.8);
the as-run copies are at commit `2e8192fd` (`git show 2e8192fd:<path>`). Analysis: `analyze4.py` validity and rules per run, and `summarize4.py` aggregates. The
verdict below is my own reading of the raw evidence, cross-checked in 10.3. `summary.json`'s
`rule_outcome_mechanical_3_9` field also reads FAIL (the mechanical B rule); the final wording is in 10.4.

### 10.1 Session 4 attempts and environment

| Attempt | What happened |
|---|---|
| `session4-1` | stopped at the generator build, 06:06:55Z. The controller ran from a subdirectory, so `git archive` did not find its root-relative paths (`F11 generator: source archive failed`). Preflight had passed and the hold was taken; the generator was not started, no tenant was created. Cleanup: 1 SSH rule revoked (0 remaining), hold cleared 06:07:01Z, 0 errors |
| `session4-2` | the controller ran from the repository root. Preflight, setup, smoke and all registered arms ran, and the teardown completed. This is the result below |

| Item | Value |
|---|---|
| Source | binary and tenant scripts from `fb78ea48`; `backend/deploy`, `backend/shared`, `backend/loadtest/{cmd,load,go.mod,go.sum}` trees identical to the pre-registration `8ead4b86` (`session/source-trees.json`); loadtest sha256 `961274fe1f1fd8fab7b78401fe9d912571431a18818943d4ef590c15da0d033c` (same as sessions 2 and 3) |
| Hosts | shared `m7i-flex.large` server (MemTotal 7776 MiB, root disk about 47 GiB, 12 869 MiB free before the tenant, pre-existing swap 683 MiB used); generator `rpg-mmo-loadgen-i1` `c7i-flex.large`, same VPC and AZ |
| Preflight (F3, F4 by A1, F5, F7, F8, F10, F11) | passed 06:08:11Z: no `cd.yml` run active, both hold paths absent, 17 `rpg-mmo-meta` containers healthy (16 running, 1 completed one-shot), images match the dev stack, burn-in timer active; MemAvailable 5 406 MiB read just before provisioning |
| Hold | taken 06:08:16Z (`owner=cohost-load`, `task=q2-cohost-load`, 20 min expiry), renewed before every run and every setup and teardown step, cleared 06:35:50Z; both paths absent after the clear |
| Generator | started from `stopped` at 06:08:48Z, ready 06:09:34Z (clock synchronised at the first check); stopped 06:36:16Z |
| Tenant | slot 0, ports 20000-20019: game UDP 20002 (`map_01`) and 20018 (`map_02`), two temporary UDP rules from the generator's private /32. Provision 06:10:11Z, start to ready **18.3 s**, all 7 services up, both `/status` ready |
| F14 smoke | 5 players for 15 s on `map_01`, then on `map_02`: 5/5 joined, sealed and verified each time. 5 players peaked only on the targeted container; the other read 0 throughout. `/status`: `sealed_required` true, `sim_critical_hz` 60, `sim_world_hz` 15, map ids `map_01` / `map_02` (`tenant/smoke-m01.json`, `smoke-m02.json`) |
| A3.1 dry check | `standard-gen4.sh --plan` on the generator printed 0 / 1 / 2 / 1 planned commands for c0 / A / B / Ap (`session/generator-plan.txt`); offline guard proof in `../../loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-check.txt` |
| Timed phase | 06:14:01Z to 06:35:19Z (21 min), registered order, Ap ran (under 2 h); all load ended before 09:30Z |
| Clocks | chrony synchronised on both hosts before and after every run; largest offset 1.7 µs |
| `cd.yml` | no run active before or after any run (24 checks) |

### 10.2 Run table

One line per container per run. CPU is % of one core (`docker stats`, every about 4.1 s: the 2 s sleep
plus about 2 s per `docker stats --no-stream` call). KiB/s is per client, downstream (50 KB/s = 48.83
KiB/s). "Gap" is loadtest's `snapshot_interval.max_ms`. Host busy is the server's `us+sy` median
over the window, as % of 2 vCPU. Run ids are `q2co-20261221-s4-<arm>-r<n>`.

| Run | Container | Load | Valid | Tick p99 ms | Mean ms | Highest bucket ms | Overruns | Hz | CPU med / max % | Mem max MiB | CFS throttled | KiB/s | Interval p99 ms | Max gap ms | Received ratio | Joined / sealed / verified | Host busy % | MemAvail min MiB | `gamestate` peak |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `c0-r1` | map_01 | idle | yes | 0.50 | 0.029 | 1.0 | 0 | 60.00 | 0.93 / 1.19 | 45.5 | 0 | - | - | - | - | - | 71.0 | 5146 | 8 |
| `c0-r1` | map_02 | idle | yes | 0.50 | 0.028 | 2.5 | 0 | 60.00 | 0.94 / 1.19 | 49.6 | 0 | - | - | - | - | - | 71.0 | 5146 | 8 |
| `A-r1` | map_01 | 25 | yes | 2.37 | 0.349 | 10 | 0 | 60.00 | 12.82 / 29.05 | 55.2 | 0 | 31.64 | 76.09 | 106.95 | 1.017 | 25/25/25 | 81.0 | 5137 | 7 |
| `A-r1` | map_02 | idle | yes | 0.49 | 0.029 | 0.5 | 0 | 60.00 | 0.92 / 1.19 | 49.6 | 0 | - | - | - | - | - | 81.0 | 5137 | 7 |
| `B-r1` | map_01 | 25 | yes | 3.79 | 0.446 | **75** | **3** | 60.00 | 13.52 / 28.08 | 63.8 | 0 | 29.24 | 82.26 | 188.70 | 1.017 | 25/25/25 | 86.0 | 5087 | 8 |
| `B-r1` | map_02 | 25 | yes | 3.82 | 0.414 | 25 | 1 | 60.00 | 11.38 / 29.31 | 53.0 | 0 | 31.22 | 82.27 | 206.96 | 1.015 | 25/25/25 | 86.0 | 5087 | 8 |
| `A-r2` | map_01 | 25 | yes | 2.39 | 0.367 | 25 | 0 | 60.00 | 13.82 / 29.75 | 70.8 | 0 | 31.31 | 76.62 | 106.67 | 1.017 | 25/25/25 | 81.5 | 5128 | 5 |
| `A-r2` | map_02 | idle | yes | 0.50 | 0.030 | 5.0 | 0 | 60.00 | 0.84 / 0.97 | 52.8 | 0 | - | - | - | - | - | 81.5 | 5128 | 5 |
| `B-r2` | map_01 | 25 | yes | 3.02 | 0.392 | 25 | 0 | 60.00 | 12.75 / 27.43 | 67.1 | 0 | 29.22 | 80.30 | 112.90 | 1.017 | 25/25/25 | 85.0 | 5084 | 8 |
| `B-r2` | map_02 | 25 | yes | 4.13 | 0.442 | 25 | 2 | 60.00 | 12.96 / 28.13 | 63.7 | 0 | 29.71 | 81.95 | 116.21 | 1.017 | 25/25/25 | 85.0 | 5084 | 8 |
| `A-r3` | map_01 | 25 | yes | 2.33 | 0.359 | 25 | 0 | 60.00 | 13.34 / 28.81 | 69.4 | 0 | 29.82 | 76.90 | 103.86 | 1.018 | 25/25/25 | 81.0 | 5107 | 7 |
| `A-r3` | map_02 | idle | yes | 0.49 | 0.030 | 0.5 | 0 | 60.00 | 0.92 / 1.15 | 62.2 | 0 | - | - | - | - | - | 81.0 | 5107 | 7 |
| `B-r3` | map_01 | 25 | yes | 2.55 | 0.376 | 25 | 0 | 59.99 | 11.66 / 28.68 | 74.6 | 0 | 30.65 | 78.82 | 96.66 | 1.017 | 25/25/25 | 84.5 | 5079 | 8 |
| `B-r3` | map_02 | 25 | yes | 2.87 | 0.395 | 10 | 0 | 59.99 | 11.01 / 27.89 | 70.6 | 0 | 30.95 | 79.50 | 103.68 | 1.017 | 25/25/25 | 84.5 | 5079 | 8 |
| `Ap-r1` | map_01 | idle | yes | 0.49 | 0.031 | 0.5 | 0 | 60.00 | 0.96 / 1.13 | 72.3 | 0 | - | - | - | - | - | 81.0 | 5089 | 5 |
| `Ap-r1` | map_02 | 25 | yes | 3.17 | 0.393 | 25 | 0 | 60.00 | 12.05 / 30.05 | 70.5 | 0 | 30.05 | 76.46 | 144.45 | 1.017 | 25/25/25 | 81.0 | 5089 | 5 |
| `c0-r2` | map_01 | idle | yes | 0.49 | 0.027 | 0.5 | 0 | 60.00 | 0.96 / 1.10 | 72.3 | 0 | - | - | - | - | - | 74.5 | 5084 | 5 |
| `c0-r2` | map_02 | idle | yes | 0.50 | 0.027 | 1.0 | 0 | 60.00 | 0.89 / 1.11 | 55.5 | 0 | - | - | - | - | - | 74.5 | 5084 | 5 |

Every loaded process had 0 failed players and 25 graceful leaves. Every window had 60 one-second
histogram and host samples, 14-15 `docker stats` samples per map server (median spacing 4.07-4.10 s),
and about 3 540 ticks (the 60 Hz liveness signal). Every run read: server steal median 0; generator
busy median 0-10% (A 5, B 8-10); SQLSTATE `53300` 0 lines on both servers; host MemAvailable at least
64.9% of MemTotal; root disk free 12 697 MiB or more after every run; `oom_kill` delta 0; no `OOMKilled`,
restart or `StartedAt` change in any tenant or `rpg-mmo-meta` container; the container set outside
`rpg-t-q2co` unchanged. `entities` read 6 per idle map and 325 during load (300 enemies plus 25 bots).

### 10.3 Absolute rules (3.3), per valid B run and container

| Rule | B-r1 map_01 | B-r1 map_02 | B-r2 map_01 | B-r2 map_02 | B-r3 map_01 | B-r3 map_02 | A runs, map_01 |
|---|---|---|---|---|---|---|---|
| P1 p99 `< 8.33 ms` (16.67 ms reading: also below) | 3.79 pass | 3.82 pass | 3.02 pass | 4.13 pass | 2.55 pass | 2.87 pass | 2.33-2.39 pass |
| P2 overruns `<= 2` in window | **3 FAIL** | 1 pass | 0 pass | 2 pass | 0 pass | 0 pass | 0 pass |
| P3 `< 48.83 KiB/s` | 29.24 pass | 31.22 pass | 29.22 pass | 29.71 pass | 30.65 pass | 30.95 pass | 29.82-31.64 pass |
| P4 memory `< 256 MiB`, no OOM, no restart | pass | pass | pass | pass | pass | pass | pass |
| P5 max gap `<= 250 ms` | 188.70 pass | 206.96 pass | 112.90 pass | 116.21 pass | 96.66 pass | 103.68 pass | 103.86-106.95 pass |
| P6 interval p99 `<= 133.3 ms` | pass | pass | pass | pass | pass | pass | pass |
| P7 0 failed, 25/25/25 | pass | pass | pass | pass | pass | pass | pass |
| P8 headroom `>= 10%` | pass | pass | pass | pass | pass | pass | pass |
| P9 `gamestate` `< 20`, no `53300` | 8 pass | 8 pass | 8 pass | 8 pass | 8 pass | 8 pass | 5-7 pass |
| P10 ratio `>= 0.95` | 1.017 pass | 1.015 pass | 1.017 pass | 1.017 pass | 1.017 pass | 1.017 pass | 1.017-1.018 pass |

**Cross-check of the failing cell, from the raw 1 Hz series** (`server/q2co-20261221-s4-B-r1/tenant-q2co-map01-1hz.ndjson`,
window 06:19:23.28Z to 06:20:23.28Z). The overrun counter of `map_01` stepped 0 to 1 at 06:19:30Z, to
2 at 06:19:32Z and to 3 at 06:19:34Z, all inside the window and with 25 players online. The `/metrics`
scrape after the run reads `gameserver_tick_overruns_total{map_id="map_01"} 3`. Its histogram has one
tick in the 50-75 ms bucket and one in the 25-50 ms bucket. `map_02` stepped once at 06:19:32Z in the same
seconds. In `B-r2` `map_02` stepped 3 times, but one step (06:23:55Z) fell before its window start
(06:24:00.41Z), so 2 count and P2 passes. The A arms and Ap read 0 overruns.

### 10.4 Control comparison (3.4) and drift check

| Container | Reference | Reference median p99 (range) | B median p99 (range) | B minus reference | Threshold (range + max(0.5, 50% median)) | Co-hosting effect counted |
|---|---|---|---|---|---|---|
| map_01 | A, same container | 2.37 ms (2.33-2.39) | 3.02 ms (2.55-3.79) | +0.65 ms | 1.25 ms | **no** |
| map_02 | A' (`Ap-r1`), same container, one run | 3.17 ms | 3.82 ms (2.87-4.13) | +0.65 ms | 1.59 ms | **no** |

Side by side, no rule attached (reference median, then B median): CPU median 13.34 / 12.75% (map_01),
12.05 / 11.38% (map_02); memory max 69.4 / 67.1 MiB and 70.5 / 63.7 MiB; interval p99 76.62 / 80.30 ms
and 76.46 / 81.95 ms; KiB/s 31.31 / 29.24 and 30.05 / 30.95; host busy 81.0 / 85.0%.

**Drift check** (`c0-r2` against `c0-r1`): MemAvailable median -72 MiB (within 150), steal +0 (within 1),
host busy **+3.5 points (limit 3): failed**. Under 3.4 the control is therefore formally **not valid**,
although A passes P1-P10 in 3 of 3 runs.

**How the verdict reads the two conditions.** 3.9 defines FAIL as "any valid B run fails any of
P1-P10 on either container", and that condition holds for `B-r1` `map_01`. INCONCLUSIVE lists "a failed
or missing control", which also holds. I read FAIL first: the absolute rules decide the verdict (3.3:
"only P1-P10 decide"), and the control decides only attribution and the comparison. On the other
reading, the verdict is INCONCLUSIVE. The final wording is: **FAIL on P2 under 3.9 (B rule),
INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading.**

### 10.5 Attribution

- **Not attributed to co-hosting by the registered rule.** The B-minus-A p99 difference (+0.65 ms) is
  below the threshold on both containers, and the control is formally not valid (drift). Note, without a
  rule attached: overruns occurred only in B runs (3 of 6 container windows had at least 1 inside the window), and never
  in the 3 A windows or the Ap window.
- **The host was CPU-saturated throughout, mostly before any player.** Host busy (`us+sy` of 2 vCPU)
  read **71.0% and 74.5% with no player** (c0), 81% in A and 84.5-86% in B. At the overrun seconds of
  `B-r1`, `vmstat` reads run queue 11-22 and idle 5-12% (06:19:26Z to 06:19:36Z). A `top` snapshot at
  06:19:06Z shows `dockerd` at **91% of one core** and every other process at 3% or less
  (`session/diag-top-during-runs.txt`; this read-only diagnostic was not registered). `dockerd` was
  serving the registered samplers, `docker stats --no-stream` every about 4 s and `docker exec psql`
  every second (2.4), and the co-tenants' collectors (Alloy, node exporter and others). The CPU of
  `postgres-game` (5.2% median in `B-r2`) is mostly the sampler's own `psql` sessions. No run without the
  samplers was made, so the sampler's share is **not separated**. It is common to every arm. The two map
  servers needed about 12-14% of one core each, as in 10.2, and were never CFS-throttled.
- **Reading.** The P2 failure is three late ticks of `map_01`, in one window, on a host whose idle
  baseline was already about 71% busy. This record cannot tell whether co-hosting, the instrument load
  or a co-tenant spike caused them.

### 10.6 Expected (3.2) against measured

| Quantity | Expected | Measured | Hit? |
|---|---|---|---|
| Tick p99 per loaded container | 1.0 (0.9-1.5) ms | A 2.33-2.39, B 2.55-4.13, Ap 3.17 | **missed** (higher) |
| Mean; highest bucket | 0.23 (0.2-0.3) ms; at most 5 (2.5-10) | 0.35-0.45 ms; 10-75 ms | **missed** |
| Overruns | 0 (0-1) | A 0, B 3 / 1 / 0 / 2 / 0 / 0, Ap 0 | **missed** in B-r1 map_01 and B-r2 map_02 |
| Achieved Hz | 60.00 (59.9-60.0) | 59.99-60.00 | hit |
| CPU median / max of a loaded container | 7.6 / 17 (6-10 / 12-30) | 11.0-13.8 / 27.4-30.1 | median **missed**; max hit except `Ap-r1` (30.05, at the edge) |
| CFS throttled periods | 0 | 0 | hit |
| Memory max of a loaded container | 50 (45-60) MiB | 53.0-74.6 | **missed** in 8 of 10 loaded cells (above 60) |
| Idle map_02 in A: CPU / memory / tick bucket | 0.8 (0.5-1.5)% / 22 (17-30) MiB; every tick at most 0.5 ms | 0.84-0.92% / 49.6-62.2 MiB; highest bucket 0.5-5.0 ms (`A-r2` map_02: 5.0 ms) | CPU hit; memory and tick bucket **missed** |
| Downstream per client | 28.4 (27-30) KiB/s | 29.22-31.64 | hit in 4 of 10 loaded cells; the other 6 above 30 |
| Snapshot interval p99 | 70 (68-75) ms | 76.09-82.27 | **missed** (higher) |
| Max gap | 100 (80-170) ms | 96.66-206.96 | **missed** in B-r1 (188.70, 206.96) |
| Received ratio | 1.01 (0.99-1.03) | 1.015-1.018 | hit |
| Failed / sealed / verified | 0; 25/25 | 0; 25/25/25 everywhere | hit |
| Co-hosting effect (B-A p99) | none, at most 0.3 ms | +0.65 ms both containers, not counted | difference **missed** the 0.3 ms expectation; no effect counted |
| Host busy median | c0 21 (14-32), A 26.5 (18-38), B 32 (22-46) | c0 71.0 / 74.5, A 81.0-81.5, B 84.5-86.0 | **missed** (10.5) |
| Steal, server / generator | at most 1% median | 0 / 0 | hit |
| Generator busy median | A 7 (4-14), B 14 (8-26) | A 5, B 8-10 | hit |
| MemAvailable drop from pre-tenant (5 406 MiB) | c0 250 (190-340), A 280 (210-370), B 310 (230-430) | c0 227 / 299, A 244-265, B 271-291 (window medians) | hit |
| Minimum MemAvailable in B | at least baseline - 430 | 5 079 MiB (baseline - 327) | hit |
| Tenant `docker stats` sum (7 services) | c0 181 (140-220), A 188 (150-230), B 213 (170-260) | c0 193.6 / 222.6, A 196.8-222.1, B 216.3-242.8 | hit |
| Shared services | at most 1% CPU (Postgres game 2%), memory near idle | gateway 0.05%, Nakama 0.02%, Postgres meta 0%, Redis 0.62%, Postgres game 5.2% (sampler) | Postgres game **missed** (10.5) |
| `gamestate` peak | A 5 (3-8), B 10 (6-16) | A 5-7, B 8 (8 already in c0-r1) | hit |
| Root disk used by the tenant | 100-300 MiB | 12 869 MiB free before the tenant, 12 697 after `c0-r2`: 172 MiB (includes the session archive and evidence) | hit |
| Start to ready | 30 (15-90) s | 18.3 s | hit |
| OOM kills, restarts | 0, 0 | 0, 0 | hit |

### 10.7 Footprint (3.9 item 4)

Map servers idle: 0.84-0.96% CPU, 45.5-72.3 MiB. The idle memory rises over the session as each server
has carried players (`map_01` 45.5 in `c0-r1` to 72.3 in `c0-r2`; `map_02` 49.6 to 55.5). Loaded:
11.0-13.8% CPU median, 53.0-74.6 MiB max. The other five services in `B-r2`, CPU median and memory
median: gateway 0.05% / 4.8 MiB, Nakama 0.02% / 18.4, Postgres meta 0% / 30.4, Postgres game 5.2% / 38.7,
Redis 0.62% / 4.2. Tenant seven-service sum: c0 193.6 then 222.6 MiB, A 196.8-222.1, B 216.3-242.8. The host
MemAvailable drop from the pre-tenant 5 406 MiB is c0 227 MiB, A 244-265, B 271-291, `c0-r2` 299.
"Memory outside `docker stats`" (drop minus sum): about 33 MiB in `c0-r1`, 77 in `c0-r2`, 48-55 in B. This
is an arithmetic residual, not a decomposition.

### 10.8 Limitations

- Everything in 3.10 applies: one shared burstable VM and one day, synthetic bots, 60 s windows, one
  container shape, dev-stack images, a bucket-bound histogram, policy gate values.
- **The instrument load is large on this host and not separated** (10.5). The registered `docker stats`
  loop and the 1 Hz `docker exec psql` sampler are the likeliest reason for the 71% idle busy, but no
  sampler-free control ran. Their `ps` CPU was not recorded per run, as 2.4 asked; only one `top`
  snapshot exists. A repeat should measure the sampler cost (for example, a c0 run with the samplers off)
  before the next co-hosted attempt.
- `docker stats` sampled every about 4.1 s, not 2 s: each `--no-stream` call takes about 2 s. That is
  within the 1.5-8 s validity band.
- The `gamestate` sampler used `docker exec` into the tenant's own `postgres-game` (same effect as the
  registered `docker compose exec -T`; read only). Its own superuser sessions show as role `game`
  (2 connections).
- The received ratio uses the first and last 1 Hz scrape inside each window, so the counter span is
  about 1-2 s shorter than loadtest's window. That edge inflates the ratio by up to about 3% (measured
  1.015-1.018, below the 1.05 bound).
- `/status` `attacks_received` rose during loaded runs (for example `map_01` 163 to 470 in `A-r1`) with
  `attack_kills` 0, although loadtest ran without `-attack` (`config.attack` absent). The source of
  these attacks was not determined. The "bots never attack" description of 2.3 may not describe what
  the server counted.
- Ap ran once (registered as supplementary), so the `map_02` reference range has one point.
- Evidence handling: no IP, host name, DNS name, account id, instance id, or secret is committed;
  temporary security-group rule ids are retained as teardown evidence. IPv4 values in raw evidence
  are replaced with `<loopback>` for loopback values or `<addr>` otherwise; values are otherwise
  unchanged. `cleanup/rules.json` proves the counts (4 created, 4 revoked, 0 remaining) and records
  those temporary rule ids where retained.
- Helper inputs are explicit environment values: `RPG_VM_SSH_KEY` is required for SSH and
  `Q2CO_OPERATOR_CIDR` is required for the temporary operator ingress rule. Neither value is written
  to evidence, and no helper supplies a default key path or address-discovery host.
- On 2026-12-21, after verification, the run lead requested that the literal loopback address in
  sections 1-3 be replaced by the words "the loopback address". No other byte of sections 1-3
  changed; `git diff 8ead4b86 -- backend/docs/measurements/2026-12-21-q2-cohost-load.md` shows it.
- The committed `standard-gen4.sh` is the as-run helper from commit `01b2c37e`. Generated command and
  summary text files were whitespace-normalized after the run (values unchanged)
  to remove trailing spaces and blank lines at EOF.
- On 2026-12-21, after the run, `session2.py`, `session3.py`, `remote3.py`, `session4.py`,
  `run_controller.py`, `preflight.py`, `access-preflight.py`, `host-sampler.py`, `host-sampler4.py`,
  `standard-arm.sh` and `standard-arm4.sh` were edited for hygiene. The loopback default changed from the loopback address to `localhost`, and the operator address now comes from `Q2CO_OPERATOR_CIDR` instead of a
  lookup; the as-run copies are at commit `2e8192fd` (`git show 2e8192fd:<path>`).
- The VM scratch directory kept the session-3 name `/home/ubuntu/q2co-session3-fb78ea4` (reused
  `remote3.py` expects it). It was removed at teardown.

### 10.9 Teardown and burn-in window (session 4)

| Item | Evidence / final state |
|---|---|
| Tenant | `stop`, `deprovision`, purge dry run, `purge --waiver q2-cohost-load-test-tenant --apply` all exit 0. Purge record 06:35:32Z; verify 06:35:34Z: 0 containers, volumes and networks by label and by prefix, 0 registry rows, 0 retired paths (`server-setup/cleanup/verify.json`, `purge-record.json`) |
| Throwaway age identity | shredded; absent (`server-setup/cleanup/identity.json`, 06:35:34Z) |
| VM and generator session directories | removed and verified absent (06:35:41Z, 06:35:43Z); generator env file shredded first |
| Temporary rules | `session4-2`: 4 created (2 TCP/22 /32 for SSH, 2 game UDP from the generator /32), 4 revoked by rule id, 0 remaining (`cleanup/rules.json`, 06:36:00Z). `session4-1`: 1 created, 1 revoked, 0 remaining. Independent verification: 1 more SSH /32, added and revoked, 0 remaining |
| Hold | cleared 06:35:50Z; both paths absent |
| Generator | `stopped` at 06:36:16Z (`cleanup/generator-stopped.json`) |
| Independent verification (06:37:34Z, not by the controller) | generator `stopped`; 0 `temp q2co` rules on either security group; both hold paths absent; 0 `rpgt-q2co*`/`rpg-t-q2co*` containers, 0 `q2co` volumes and networks; 0 `q2co-session*` files in `/dev/shm`; session directory absent; 16 `rpg-mmo-meta` containers running (`cleanup/independent-verify.json`) |
| `rpg-mmo-meta` | 17 of 17 containers unchanged (state, `StartedAt`, restart count, exit code) from preflight to after teardown; no S2 change in any run; collector timer left running |

**Burn-in tenant window of session 4: first provision 2026-12-21T06:10:11Z to purge
2026-12-21T06:35:32Z** (tenant start 06:10:16Z to 06:10:35Z). No command touched any `rpg-mmo-meta`
container, and no `rpg-mmo-meta` event was observed in the window.

### 10.10 Summary

One throwaway Standard tenant (`q2co`) on the shared `m7i-flex.large` VM ran the registered order
c0, A x3, B x3, A', c0 in 21 minutes, with 25 sealed bots per loaded map server. All 10 timed runs were
valid. Each loaded container stayed far inside the tick gate (p99 2.3-4.1 ms against 8.33), the
downstream gate (29-32 KiB/s against 48.83), the 250 ms gap (max 207 ms), memory (75 MiB max of 256) and
the database budget (8 of 20). With both maps loaded, `map_01` counted **3 tick overruns in one 60 s
window** (`q2co-20261221-s4-B-r1`), one more than P2 allows. **The final verdict is FAIL on P2 under
3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading.** The control rule counts no co-hosting effect, so
the failure is not attributed to co-hosting. The host was about 71% CPU-busy before any player, mostly
`dockerd` serving the samplers and co-tenants. That load was not separated, and it is the main open
question for a repeat. No capacity, CCU or price follows. TIER-SIZING 3.2 run 2, READINESS condition 11
and #566 stay open on this result.
## 11. Session 5 pre-registration (2026-12-22, before any session 5 data)

This section is registered before session 5 data and carries the same claim as section 1: one real
Standard tenant with `map_01` and `map_02` each carrying 25 sealed players at once is an UNKNOWN
co-hosting cell that must be closed before the first Standard customer goes live. It remains one
fixed 25 + 25 cell on the shared test VM. It is not a capacity, CCU, price, isolation or 2 x 50
claim. P1-P10 are unchanged from section 3.3: P1 p99 `< 8.33 ms`; P2 at most **2 overrun
increments in each 60 s window**; P3 `< 48.83 KiB/s` per client; P4 memory `< 256 MiB`, no OOM or
restart; P5 max gap `<= 250 ms`; P6 interval p99 `<= 2 x (1 / SIM_WORLD_HZ)`; P7 zero failed and
25/25 joined, sealed and verified; P8 host MemAvailable `>= 10%`; P9 peak `gamestate` `< 20` and no
SQLSTATE `53300`; and P10 received ratio `>= 0.95` (with `<= 1.05` for validity).

### 11.1 Instrument change and validity

Session 4's old instrument was a `docker stats --no-stream` loop (about one call every 4 s) plus a
1 Hz `docker exec psql` loop. Its B-r1 `map_01` window counted three overruns while the host was
already 71% busy at c0; `dockerd` was recorded at 91% of one core, and no sampler-free control
measured the share. The parallel offline analysis is at
`backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-overruns/overruns4.md`, with
machine-readable alignment in `overruns4.json`. It aligns each increment interval with sampler
calls, steal and run queue, and identifies absent GC/phase evidence; coincidence in the old
evidence cannot prove causation or measure the sampler's share.

Session 5 resolves all seven running tenant containers once at run start with `docker inspect`. It
requires `/sys/fs/cgroup` to be a `cgroup2fs` mount and expects the systemd-driver path
`/sys/fs/cgroup/system.slice/docker-<id>.scope`. Session 4's helper probed both that path and the
cgroupfs-driver path `/sys/fs/cgroup/docker/<id>` without recording which one answered, so the
layout is not assumed. Exactly one of the two must hold for all seven containers, with every
named field present. The layout found, the mount type and each path are written to
`cgroup-layout.json` per run. One Python process reads
`cpu.stat` (`usage_usec`, `nr_throttled`, `throttled_usec`), `memory.current`, and `memory.stat`
(`anon`, `file`, and working set = `max(0, memory.current - inactive_file)`) at a **2 s** rate.
This rate halves the accounting reads relative to 1 Hz while retaining about 30 samples per
60 s window; it replaces daemon calls with small local file reads in one process. Working set is
the replacement for Docker's Linux memory column in P4; `memory.current`, anon and file remain
separate raw columns. CPU is a usage delta per monotonic interval, percent of one core. `/metrics`
and `/status` remain 1 Hz; `vmstat 1` remains on both hosts. The all-container `docker stats
--no-stream` command runs once before and once after a window for co-tenant context only. There is
no docker-stats loop. PostgreSQL connections are counted from
`/proc/<postgres-pid>/net/tcp` and `tcp6` at the 1 Hz sampler rate, matching the 5432 listener;
this is an upper bound on `gamestate` because procfs has no role label. P9 therefore uses the peak
socket count as a conservative bound and says so. A count under 20 proves the sampled role count
was under 20; a count at least 20 can include other roles and cannot prove a role-specific breach.
As with the old 1 Hz SQL sample, connections born and closed between samples can be missed; no
claim about every instantaneous peak follows. The host sampler and both hosts' `vmstat` processes
record `utime+stime` from `/proc/<pid>/stat` at window start and end, with process starttime to
detect PID reuse. A sleeping window observer reads these files and `/proc/stat` only at the two
edges, records its own CPU too, and writes CPU-seconds and percent of two vCPUs. The observer is
present in ns and c0; it has no repeating sampler loop.

The old 1.5-8 s docker-stats spacing validity check is replaced by a fixed cgroup-sample check:
at least 25 cgroup samples in every 60 s loaded window and median spacing **1.5-3.5 s**. The
existing 50 one-second histogram and host-memory samples, vmstat, ratio, clock, container-set and
other section 3.5 gates remain in force; the old 12 docker-stats samples requirement is replaced
by 25 cgroup samples per container. `ns` deliberately has no HTTP/cgroup/socket/1 Hz memory
sampler: it requires vmstat, clean start/after status and two memory/OOM snapshots from the
window observer, not the full-sampler sample-count gates. The five-player, 15 s F14 smoke
requires at least 10 HTTP/host samples and 5 cgroup samples. A failed mount or layout check at
run start (before any load) is an operational stop of the session, not an INVALID run, because
a repeat would read the same host. A cgroup read error during a window, a missing sampler CPU
record or a missing procfs socket series makes that run INVALID; it is repeated once under
section 3.5.
P2 uses scrapes bracketing both 60 s window edges within 1.5 s. A counter increment whose scrape
interval straddles an edge cannot be assigned inside or outside and makes the run INVALID for
one repeat; zero movement across an edge is unambiguous. Counter resets are INVALID. This avoids
silently dropping the first or last part of the 60 s overrun window.

### 11.2 Fixed drift check and measured sampler share

The old defect was comparing raw `c0-r2` versus `c0-r1` host busy within 3 points on a host
dominated by sampler and co-tenant load, without a measured sampler-free noise control. Session 4
failed this rule by 0.5 points (3.5 measured). The replacement is fixed now. Let `n1,n2` be the
valid ns host-busy medians and `c1,c2` the adjacent valid c0 medians; define `s1=c1-n1` and
`s2=c2-n2`, all in percentage points of two vCPUs. Drift passes only if **`abs(n2-n1) <= 5.0`**,
**`abs(s2-s1) <= 2.0`**, `abs(c0 steal median difference) <= 1.0` and
`abs(c0 MemAvailable median difference) <= 150 MiB`. Five points bounds independent background
drift; two points bounds instability of the paired instrument increment instead of counting
every background change as sampler drift. These are policy tolerances fixed before data, not
estimated confidence intervals. The old raw c0 busy difference is still reported without a gate.

Before the loaded arms, and again after them, the controller interleaves the sampler-share arm:
`ns-r1`, `c0-r1`, `A-r1`, `B-r1`, `A-r2`, `B-r2`, `A-r3`, `B-r3`, optional `Ap-r1`, `c0-r2`,
`ns-r2`. `ns` has the tenant up with no players, no host-sampler or HTTP/PG sampler, only
`vmstat 1` and the controller's `/proc/stat` delta. `c0` has the same idle tenant and all session
5 samplers. The sampler share is the c0 minus ns host-busy median in percentage points of the
2-vCPU host; report s1, s2 and their median, not just a pooled subtraction. Also report the direct
CPU-seconds and percent-of-2-vCPU of each sampler and their sum. The fixed absolute bound is
**each share <= 3.0 points**, and summed direct server-sampler CPU **<= 3.0% of two vCPUs** in
every valid timed arm (3.6 CPU-seconds per 60 s). A negative pair below -3.0 points means the
background shift obscures the cost and is also INVALID for P2 attribution. Failure of either
share/direct bound prevents PASS and makes attribution INCONCLUSIVE; valid absolute B failures
are still reported. Expected direct sampler cost is below 1% of two vCPUs (below 1.2 CPU-seconds
per 60 s), because the repeating commands are local reads plus four loopback HTTP requests per
second. The expected idle host busy is **20-21.5% in ns**, and **20-24.5% in c0**: I1's idle
control was **16-17.5% of two vCPUs** on this VM (section 3.1 / I1 5.1-5.2), plus about **4 points**
for an idle Standard tenant (density idle refit 4.01 points per Starter tenant, section 3.2),
then at most 3 points for samplers. These are expectations, not new absolute gates. The
offline analysis found that session 4 never recorded host busy before the tenant existed, so
session 5 records 60 one-second `vmstat` rows on the server after setup and before provisioning
(`session/pre-tenant-server-vmstat.log`; the since-boot first row is dropped). That median splits
ns into co-tenant load and the idle tenant's share; it is context, not a gate. Session 4's c0
about 71% with the old samplers is an observed defect, not an expectation.

The ordinary controls are A x3 (`map_01` loaded, `map_02` idle), B x3 (both maps loaded), and the
optional Ap x1 (`map_02` loaded alone), with the order above, run ids
`q2co-20261222-s5-<arm>-r<n>`, and a three-hour timed cap. S1-S4 stop on OOM, restart/state change,
headroom below 10%, or root disk below 512 MiB. A second INVALID repeat of one slot stops the
session. The tenant is removed, the generator is stopped and verified stopped, temporary rules are
revoked by rule id, and the deploy hold is cleared in `finally`; the exact UTC tenant window is
recorded. The controller refuses to start unless this pre-registration commit is an ancestor of
`HEAD`, no `session5-*` results exist under
`backend/loadtest/results/2026-12-22-q2co-<shortsha>/`, the deploy hold is free, and either the
three-hour cap plus 45 minutes for setup/teardown fits before 09:30Z or the start is after 16:15Z
(nightly-smoke rule 2.5 item 3). It rechecks before provisioning and each arm, stops scheduling
arms by 09:15Z to reserve 15 minutes for purge, and uses a monotonic three-hour timed cap.
Helpers require `RPG_VM_SSH_KEY` and `Q2CO_OPERATOR_CIDR`, with no default key or operator address;
`Q2CO_LOOPBACK_HOST` explicitly supplies the local-only metrics endpoint. All evidence is masked
under section 2.5 item 8, retaining the float-fraction fix of section 8.2. The task lead commits
this section and helpers before any VM data. `session5.py --selftest` provides the offline
generator plan, synthetic cgroup parser and analyzer fixture without AWS/SSH; `--plan` prints
only the generator commands. Actual execution status belongs in section 12.

### 11.3 Validity, verdict and attribution

Validity is read before value. PASS requires three valid B runs with every B container passing
P1-P10, three valid A controls passing P1-P10, the fixed drift check, sampler share within 3.0
points, two valid ns/c0 pairs, completed teardown and no stop rule. The **single verdict is FAIL**
if any valid B run fails P1-P10 or S1-S4 fires during A/B, regardless of drift/control status;
otherwise it is PASS only when all PASS conditions hold, and INCONCLUSIVE in every other case.
INCONCLUSIVE includes
fewer than three valid B runs, an operational stop or a failed/missing control. A failed drift check
makes the control invalid and therefore makes the result INCONCLUSIVE for attribution; a failing B
run still makes the absolute result FAIL. Thus a failing B plus a failed drift check is recorded as
**verdict FAIL; co-hosting comparison INCONCLUSIVE**, never two alternative verdicts. This resolves the
two-reading ambiguity in section 10.4 and keeps P1-P10 as the only absolute gates.

For every overrun second, analysis records the histogram counter increment and aligns that second
with the sampler call interval, host `vmstat` steal and run queue, the cgroup CPU sample, and any
recorded server GC/tick-phase evidence. It reports coincidence and the evidence's limits; it does
not label a cause unless the registered control and sampler-share rules support that attribution.
The run cannot conclude a player-count ceiling, price, capacity, behavior on another host shape,
2 x 50 or mixed player counts, isolation, or whether a procfs socket belonged specifically to the
`gamestate` role. Counter increments localize an overrun to the interval between scrapes, not an
exact event timestamp; multiple increments in one interval are not assigned invented seconds.
Tick phases run structural changes, inline critical input/movement, due simulation groups and
world-rate snapshot gather; encode/send happen off-tick. An overrun counts a late base-tick
loop against the critical-rate budget, not a particular histogram bucket or GC event. Raw GC
and phase metrics (`/metrics` lines naming `gc`, `phase` or `group_duration`) are kept in every
1 Hz scrape, so a GC count or a group-duration bucket that moves in the same scrape interval as
an overrun increment is visible; session 4 had them only before and after each run. Map-server
logs are retained per run. Absence of those instruments is explicitly unknown, not zero. It
cannot separate an unmeasured co-tenant spike from server work when both move together. Sections 1-10 are unchanged, and **section 11 has no amendment after any session 5 data
exists**.

## 12. Addendum A5: session 5 and the burn-in window (2026-12-22, before any session 5 data)

This addendum is written and committed before any session 5 data exists. It changes no rule,
expected value, arm, run id, stop rule, verdict rule or analysis rule of section 11, and section 11
stays byte-identical to commit `43f9c8d8`. It only states how session 5 coexists with the
seven-day burn-in, which section 11 did not name.

1. **Burn-in window.** The burn-in of `2026-12-17-burn-in.md` ends at `2026-12-24T02:02:40Z` (its
   END), and its full-window addendum (its section 9.9) runs no earlier than `2026-12-24T02:33Z`
   (END + 30 min). For this record the burn-in window is treated as open until
   `2026-12-24T02:33Z`. Session 5 may run inside it.
2. **Session 5 is planned load inside that window.** It coexists under section 2.5 items 2-4,
   unchanged: no `rpg-mmo-meta` container, volume, network, env or image is touched; no tenant
   container runs between 09:41Z and 16:02Z, and teardown finishes before 09:30Z; the exact UTC
   tenant window (first tenant start to last container removed) is recorded. The burn-in record
   expects loads from other lanes on the shared VM during its seven days (its section 5.1).
3. **Reporting to the burn-in.** The session 5 tenant window goes to the burn-in addendum, marked as
   planned load from this lane. It does not explain any `rpg-mmo-meta` event: any event of that
   project inside the window is still a finding (section 2.5 item 4), and the burn-in's own
   classification rules (its section 4) are unchanged.
4. **Section numbers.** Section 11 says execution status belongs in section 12. With this addendum
   in section 12, the session 5 result is written as section 13. No further amendment is made after
   session 5 data exists.

## 13. Session 5 result: INCONCLUSIVE under 11.3 (drift check and sampler share failed); no valid B run failed P1-P10 — `q2co-20261222-s5-B-r2..r4` (2026-12-22 UTC)

**Verdict: INCONCLUSIVE under 11.3.** The mechanical reading of `summarize5.py` agrees, and I re-derived
it from `summary5.json` (13.12). Three valid B runs (`q2co-20261222-s5-B-r2`, `B-r3`, `B-r4`) passed
P1-P10 on both containers, with **0** overruns in every cell, so the single-FAIL condition of 11.3 does
not hold, and no stop rule fired. PASS needs two more conditions, and both **failed**: the fixed drift
check (ns medians 63.0 and 72.0, `|n2-n1| = 9.0` against 5.0; paired shares +11.5 and -14.5 points,
`|s2-s1| = 26.0` against 2.0) and the sampler share bound (+11.5 and -14.5 points against +-3.0). The
control is therefore not valid and the co-hosting comparison is INCONCLUSIVE too. The one run that
counted overruns, `q2co-20261222-s5-B-r1`, is **INVALID** (an increment straddles the window start) and
was repeated once. The three overrun increments in it are aligned with sampler, host, GC and group-duration
data in 13.7; they are coincidence data and assign no cause. Three more counter increments fell before their
run's window, 2-3 s after the generator start (`B-r4` both maps, `Ap-r1` `map_02`; correction of 2026-12-23 in
13.7); P2 counts only the window and does not count them. **No pass, no capacity, no CCU, no price follows (ADR-7).
The two-container cell stays open; #566 stays open; K1 condition 11 stays OPEN.** The redesigned samplers cost
**0.26-0.31% of two vCPUs** by direct measurement (13.2), a small number, but the host's own background load (a
pre-tenant host busy median of **99%** of two vCPUs, with the VM's CI runner busy throughout) moved the registered host-busy
medians by more than the cost being measured, so the pre-registered share arm could not resolve it.

Evidence: `../../loadtest/results/2026-12-22-q2co-d5c2300/session5-1/` (`summary5.json`, `analysis5.json`,
`attempt-notes.md`, per-run `session/analysis-<run>.json`, `server/<run>/`, `generator/<run>/`, `tenant/`,
`cleanup/`). Earlier attempts: `../../loadtest/results/2026-12-22-q2co-{43f9c8d,ee7fbee,994f2b4,fcc25a6}/session5-1/`.
Helpers: `2026-12-21-q2-cohost-load/{session5.py,host-sampler5.py,standard-arm5.sh,standard-gen5.sh,analyze5.py,summarize5.py}`,
as run at anchor commit `d5c2300a` (no helper changed after it). Session 4's offline overrun attribution, recorded in
13.7: `../../loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-overruns/` (`overruns4.md`, `overruns4.json`).
Sections 1-12 are unchanged by this section.

### 13.1 Validity (read before any value)

**Attempts.** Session 5 took five controller starts. Four stopped before any timed run; each stop came from
a helper or operations defect, none from a rule, and each fix was committed before the next start
(section 11: "the task lead commits this section and helpers before any VM data"). The results directory name
carries the anchor commit of the helpers (section 11.2: no `session5-*` results under
`2026-12-22-q2co-<shortsha>/`).

| Anchor | Outcome | Cause | Fix before the next start |
|---|---|---|---|
| `43f9c8d8` | STOPPED at the F14 smoke on `map_01`, 17:14:30Z; tenant window 17:11:25Z-17:14:45Z; no timed run | `host-sampler5.py` recorded `hist: null` whenever `gameserver_tick_overruns_total` was absent; the server exports that counter only after its first increment | `ee7fbee4`: a complete scrape without the series reads `overruns: 0.0` and records `overruns_series_present: false` (`host-sampler4.py` read it as 0 too); present-to-absent still reads as a decrease, so the INVALID rule on counter resets is intact |
| `ee7fbee4` | STOPPED at the hold renew, 17:28:33Z (SSH timeout); no generator start, no tenant, no data | the preflight SSH had relied on another lane's temporary security-group rule, which was removed meanwhile | none (this session adds its own rule at the next preflight); the hold was cleared by hand with the unchanged hold-clear script, one temporary rule added and revoked, 0 remaining |
| `994f2b4f` | STOPPED at the F14 smoke on `map_01`, 17:42:38Z; tenant window 17:40:10Z-17:42:52Z | the smoke required the analyzer's full validity including the P10 ratio, and the 15 s window gives 15/14 = 1.071 (the 1 Hz scrapes span 14 s) | `fcc25a68`: the smoke ignores only the received-ratio item, which brings it back to the sample-count wording of 11.1 for the smoke |
| `fcc25a68` | STOPPED in the first smoke with an empty reason, 17:59:36Z; tenant window 17:58:08Z-17:59:51Z | the controller read the generator start marker between file creation and the write of its line, and `ts('')` raised `ValueError('')` | `d5c2300a`: wait for a complete line (30 s), `repr` and traceback on a stop, salvage pull of the run directories |
| `d5c2300a` | **RAN**, all registered arms, 0 cleanup errors | | |

**Each helper fix changed no rule.** Section 11 is byte-identical to its registration commit `43f9c8d8` (the
only difference is the blank line before the section 12 heading), `analyze5.py`, `summarize5.py`,
`standard-arm5.sh` and `standard-gen5.sh` are unchanged since `43f9c8d8`, and the only files that changed
are `host-sampler5.py` (the absent-counter read above) and `session5.py` (the smoke item, the marker wait, the stop
diagnostics, and an anchor check that requires the anchor to descend from `43f9c8d8` and section 11 to match both commits).
`ee7fbee4` also narrowed the controller's existing-evidence refusal from any `session5-*` directory in the
repository to the anchor's own `2026-12-22-q2co-<anchor>/` directory. This is a **disclosed deviation** from the
controller as registered at `43f9c8d8`, whose refusal covered every `session5-*` directory; it is justified only because
no timed data existed before the run at `d5c2300a` (every earlier attempt stopped before its first timed run) and each
stopped attempt's notes stay in their own anchor directory.
No arm, rate, expected value, stop rule, verdict rule or analysis rule moved, and no value from a stopped attempt
is used anywhere below. Evidence of the four stopped attempts is kept append-only in their own directories.

**Operating window of the session that ran.** The run lead's CI-window rule asked for a quiet CI queue before the
hold. GO was given 19:24:25Z, and the controller started at the 40 minute cap, 20:05:10Z, because the queue never
cleared: the VM's self-hosted CI runner was online and busy in every one of the 35 polls, the second org runner
was offline, and queued workflow runs rose from 1 to 8 (`session/ci-window.log`). The deploy hold was taken
20:05:53Z (both paths free before) and cleared 20:43:15Z. A CI job already running is not stopped by the hold, and
`cd.yml` itself was not active before or after any run (`session/cd-by-run.json`: 14 of 14 `false`).

| Item | Value |
|---|---|
| Source | helpers and tenant scripts at anchor `d5c2300a`; pre-registration `43f9c8d8` plus pre-data addendum `e7dd621c` (section 12) |
| Hosts | the shared `m7i-flex.large` server (MemTotal 7776 MiB, 2 vCPU) and the separate-host generator `rpg-mmo-loadgen-i1` (`c7i-flex.large`), same VPC |
| Tenant | `q2co`, Standard, 2 map servers; provisioned 20:09:09Z; start to ready **23.8 s**, both `/status` ready 20:09:35Z |
| F14 smoke | 5 players for 15 s on `map_01` then `map_02`, passed by 20:11:47Z and 20:13:21Z: 5/5 joined, sealed and verified each time; the only analyzer item was the received ratio 1.071 (15/14, 11.1 smoke wording applies) |
| Timed phase | 20:13:21Z-20:42:44Z (**29.4 min**, cap 3 h); all load ended before 09:30Z |
| Run order as executed | `ns-r1`, `c0-r1`, `A-r1`, `B-r1` (INVALID), `B-r2` (repeat of slot 1), `A-r2`, `B-r3`, `A-r3`, `B-r4`, `Ap-r1`, `c0-r2`, `ns-r2` |
| Clocks | chrony synchronised on both hosts before and after every run; largest offset 6.3 µs |
| Memory, disk, OOM | host headroom minimum **61.3%** of MemTotal in every timed run (S3 line 10%); `oom_kill` delta 0 in every run; root disk free 5 655-5 665 MiB after the runs (S4 line 512 MiB); swap in use constant at about 835 MiB (pre-existing) and `pswpout` delta 0 in every window that read it |
| Co-tenants | the VM ran another lane's six-container tenant (`bklaunch`) for the whole session; its `StartedAt` and restart count are identical before the tenant and after teardown (`session/vm-pre-tenant.json`, `session/vm-after-teardown.json`) |
| Samplers | cgroup v2 files, 30 samples per 60 s window per container, median spacing **2.0 s**, 1 Hz `/metrics` and `/status`, 1 Hz `vmstat`; the layout probe passed on all seven containers; no cgroup read error and no missing sampler CPU record in any window |

**Run validity (11.1, 11.3).** 12 timed runs, **11 valid, 1 INVALID**:

- **`q2co-20261222-s5-B-r1` is INVALID:** `3.5 map01: overrun increment straddles a window edge`. The `map_01`
  overrun counter stepped in the scrape interval 20:21:18.369Z-20:21:19.369Z, which contains the window start
  (20:21:19.121Z). By 11.1 an increment whose interval straddles an edge cannot be assigned inside or outside the
  window, so the run is INVALID and repeated once. The repeat is **`B-r2`**: the controller numbers a repeat with
  the next run number, so the three B slots are `B-r2`, `B-r3` and `B-r4`. No second INVALID repeat, no
  operational stop. If that one increment had been counted inside the window, `map_01` would have read 2
  increments (the second is inside the window, 13.7), which P2 allows; the registered rule is applied, not this
  count, and the run stays INVALID.
- **Valid A: 3** (`A-r1..r3`). **Valid B: 3** (`B-r2..r4`). **`Ap-r1`** valid. **ns/c0 pairs: 2 valid**
  (`ns-r1` with `c0-r1`, `c0-r2` with `ns-r2`). S1-S4 did not fire in any run, valid or not (the S1-S4 evidence of
  `B-r1` was read).
- **Both smokes passed** under the 11.1 smoke wording (sample counts and 5/5/5 shape); the analyzer's received-ratio
  item (1.071) is a 15 s fence-post and is not applied to them.
- **P10 bias, kept as registered.** The 1 Hz `snapshots_sent` delta spans one second less than the window, so the
  received ratio carries an upward bias of 60/59 = 1.017 on a 60 s arm; every loaded run reads 1.016-1.017,
  inside the 1.05 validity bound and far above the 0.95 gate. `analyze5.py` and the bounds are not changed.

### 13.2 Sampler share (the measured sampler arm)

Registered in 11.2: `ns` (tenant up, no players, no host-sampler or HTTP/PG sampler, only `vmstat 1` and the
controller's `/proc/stat` delta) against `c0` (the same idle tenant, all session 5 samplers), before and after
the loaded arms. Share = c0 minus ns host-busy median, in percentage points of two vCPUs; fixed bounds: each share
at most 3.0 points, and direct server-sampler CPU at most 3.0% of two vCPUs (3.6 CPU-seconds per 60 s) in every valid
timed arm; a negative share below -3.0 means the background shift obscured the cost.

| Pair | ns median (host busy, % of 2 vCPU) | c0 median | Share (points) | Registered bound | Reading |
|---|---|---|---|---|---|
| 1: `ns-r1` / `c0-r1` | 63.0 | 74.5 | **+11.5** | at most +3.0 | **FAIL** |
| 2: `c0-r2` / `ns-r2` | 72.0 | 57.5 | **-14.5** | at least -3.0 | **FAIL** (background obscures the cost) |
| Median of the two shares | | | -1.5 | | not interpretable: the two shares disagree in sign by 26 points |

**Direct sampler CPU** (the sampler processes' own `utime+stime` from `/proc/<pid>/stat` at the window edges, with
start time checked against PID reuse): the host sampler used **0.31-0.36 CPU-seconds per 60 s window**, `vmstat`
0.00-0.01, the window observer 0.00; the sum is **0.31-0.37 CPU-seconds, that is 0.26-0.31% of two vCPUs** in the nine
valid arms that ran the samplers (maximum 0.308% in `B-r2`). The bound of 3.0% (3.6 CPU-seconds) holds with a factor
of about 10, and the expectation of below 1% of two vCPUs (below 1.2 CPU-seconds) was **hit**. The generator's
`vmstat` and window observer read 0.00 CPU-seconds.

Two further readings, not gated and not used for the verdict:

- **`/proc/stat` window delta** (the window observer's `(user+nice+system)/total` over the same 60 s, reported
  by `summarize5.py`): ns 52.5% and 53.1%, c0 52.3% and 53.1%, so the c0 minus ns shares are **-0.22 and +0.03
  points**. This instrument gives the same level in all four idle windows. The `vmstat` medians of the same
  windows (63.0, 74.5, 57.5, 72.0) do not.
- **Why the registered medians swing (my reading, not registered):** the 1 s `us+sy` series on this host is
  wide-spread and bursty. Over the whole `server-vmstat.log` of each idle run (about 96 rows, longer than the 60 s
  window): minimum 6-11%, maximum 88-100%, mean 52-55%, but median 46, 75, 71 and 71% (ns-r1, c0-r1, ns-r2, c0-r2),
  against window medians of 63.0, 74.5, 72.0 and 57.5%. A median of such a series moves with where the window
  falls. I did not measure what produced the bursts.

What the arm decides: the sampler's **direct** cost is 0.26-0.31% of two vCPUs and well inside its bound. What it
cannot decide: the **host-level** share, because the registered statistic (a median of 1 s samples) moved by 9 to
17 points between idle windows, far above a 0.3% effect; the two idle windows with samplers differ from each other
by 17 points. Neither the +11.5 nor the -14.5 is a measured sampler cost. The 0.3% is process CPU only; **dockerd's
share of serving any call is not measured here** (session 5 has no `docker stats` loop, only one all-container
snapshot before and after each window, and no `top` snapshot). Container-level evidence that the sampler change
removed the session 4 database-sampler load: the `postgres-game` container's CPU median was **0.03%** of one core in
`B-r2` (session 4: 5.2% in `B-r2`, mostly the sampler's own `psql` sessions, section 10.7).

### 13.3 Drift check (11.2) and the control rule

The old defect (stated in 11.2): comparing raw `c0-r2` against `c0-r1` host busy within 3 points on a host dominated
by sampler and co-tenant load, with no sampler-free noise control. The fixed rule (11.2): `|n2-n1| <= 5.0`,
`|s2-s1| <= 2.0`, `|c0 steal median difference| <= 1.0`, `|c0 MemAvailable median difference| <= 150 MiB`.

| Check | Measured | Limit | Result |
|---|---|---|---|
| `abs(n2-n1)`, ns host busy | 72.0 - 63.0 = **9.0** | 5.0 | **FAIL** |
| `abs(s2-s1)`, paired share | abs(-14.5 - 11.5) = **26.0** | 2.0 | **FAIL** |
| c0 steal median difference | 0.0 | 1.0 | pass |
| c0 MemAvailable median difference | -96.6 MiB | 150 MiB | pass |
| Raw c0 busy difference (reported, no gate) | 57.5 - 74.5 = -17.0 points | none | |

The drift check **fails**, so under 11.2-11.3 the **control is not valid** and the co-hosting comparison is INCONCLUSIVE
for attribution. A, B and Ap passed P1-P10 in every valid run; the control rule's other half is therefore met and
only the drift half fails.

**Control comparison (3.4), reported whatever the verdict (3.9 item 3); not counted, because the control is invalid:**

| Container | Reference | Reference median p99 (range) | B median p99 (range) | B minus reference | Threshold (range + max(0.5, 50% median)) | Exceeds? | Counted as an effect? |
|---|---|---|---|---|---|---|---|
| `map_01` | A, same container | 2.27 ms (2.22-2.34) | 2.31 ms (2.30-2.44) | **+0.03 ms** | 1.26 ms | no | no (control invalid) |
| `map_02` | A' (`Ap-r1`), one run | 2.50 ms | 4.05 ms (3.79-4.13) | **+1.55 ms** | 1.25 ms | **yes** | no (control invalid) |

On `map_01` the difference is far below the threshold. On `map_02` the raw difference **exceeds the threshold
against a reference of one run**. The record does not read this as "no effect on `map_02`": the comparison is not
valid, so the rule counts nothing, and it neither counts nor excludes an effect. Side by side, no rule attached
(reference median, then B median): CPU median 12.03 / 12.36% (`map_01`), 11.14 / 10.85% (`map_02`); mean tick
0.32 / 0.34 ms and 0.35 / 0.41 ms; interval p99 75.54 / 75.61 ms and 75.12 / 75.68 ms; KiB/s 30.22 / 30.31 and
29.54 / 29.86; host busy 77.0 / 83.0% and 79.0 / 83.0%. The p99 is read from a histogram with bucket edges at 1, 2.5,
5, 10 and 25 ms, so a few ticks moving across the 2.5 ms edge move the interpolated p99 by more than 1 ms
(10.6 and 3.2 of 3.10 apply). Session 4 read the same shape on `map_02` (B 2.87-4.13 ms against `Ap` 3.17 ms), also
without a counted effect.

### 13.4 Run table

One line per container per run. CPU is % of one core from cgroup `cpu.stat` deltas (30 samples, 2 s apart); memory
is the cgroup working set (`memory.current` minus `inactive_file`), which replaces Docker's memory column in P4
(11.1). KiB/s is per client, downstream (50 KB/s = 48.83 KiB/s). "Gap" is loadtest's `snapshot_interval.max_ms`. Host
busy is the server's `us+sy` median over the window, % of two vCPUs; MemAvail is the minimum over the window.
Run ids are `q2co-20261222-s5-<arm>-r<n>`; the `ns` rows list the whole host (no container is sampled). The
`gamestate` column is the peak procfs socket count on the Postgres 5432 listener, an upper bound (11.1).

| Run | Container | Load | Valid | Tick p99 ms | Mean ms | Highest bucket ms | Overruns | Hz | CPU med / max % | Mem max MiB | KiB/s | Interval p99 ms | Max gap ms | Received ratio | Joined / sealed / verified | Host busy % | MemAvail min MiB | `gamestate` peak |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `ns-r1` | both | no load, no sampler | yes | - | - | - | - | - | - | - | - | - | - | - | - | 63.0 | 4931 | - |
| `c0-r1` | map_01 | idle | yes | 0.49 | 0.020 | 0.5 | 0 | 59.99 | 0.72 / 0.81 | 46.3 | - | - | - | - | - | 74.5 | 4889 | 4 |
| `c0-r1` | map_02 | idle | yes | 0.50 | 0.023 | 1.0 | 0 | 60.00 | 0.80 / 1.09 | 49.9 | - | - | - | - | - | 74.5 | 4889 | 4 |
| `A-r1` | map_01 | 25 | yes | 2.27 | 0.322 | 10.0 | 0 | 59.99 | 10.19 / 25.97 | 56.5 | 30.22 | 75.88 | 101.58 | 1.017 | 25/25/25 | 77.0 | 4858 | 5 |
| `A-r1` | map_02 | idle | yes | 0.49 | 0.026 | 0.5 | 0 | 60.00 | 0.86 / 1.11 | 46.8 | - | - | - | - | - | 77.0 | 4858 | 5 |
| `B-r1` | map_01 | 25 | **NO** | 2.35 | 0.334 | 25.0 | n/a (edge) | 60.00 | 12.18 / 26.95 | 60.7 | 28.36 | 76.59 | 110.68 | 1.017 | 25/25/25 | 84.5 | 4849 | 8 |
| `B-r1` | map_02 | 25 | **NO** | 3.85 | 0.397 | 25.0 | 1 | 60.00 | 12.11 / 27.42 | 56.5 | 30.33 | 76.10 | 91.11 | 1.017 | 25/25/25 | 84.5 | 4849 | 8 |
| `B-r2` | map_01 | 25 | yes | 2.31 | 0.340 | 10.0 | 0 | 60.00 | 12.36 / 27.98 | 71.5 | 30.31 | 75.61 | 109.63 | 1.017 | 25/25/25 | 84.0 | 4825 | 8 |
| `B-r2` | map_02 | 25 | yes | 4.05 | 0.425 | 25.0 | 0 | 59.99 | 10.85 / 26.93 | 59.8 | 30.93 | 75.61 | 98.57 | 1.017 | 25/25/25 | 84.0 | 4825 | 8 |
| `A-r2` | map_01 | 25 | yes | 2.22 | 0.312 | 5.0 | 0 | 59.99 | 12.56 / 31.06 | 56.8 | 31.14 | 75.54 | 103.44 | 1.017 | 25/25/25 | 76.5 | 4837 | 8 |
| `A-r2` | map_02 | idle | yes | 0.49 | 0.024 | 0.5 | 0 | 60.00 | 0.75 / 0.92 | 56.4 | - | - | - | - | - | 76.5 | 4837 | 8 |
| `B-r3` | map_01 | 25 | yes | 2.30 | 0.323 | 5.0 | 0 | 59.99 | 10.62 / 27.41 | 67.8 | 31.01 | 74.83 | 100.44 | 1.017 | 25/25/25 | 83.0 | 4827 | 8 |
| `B-r3` | map_02 | 25 | yes | 4.13 | 0.412 | 25.0 | 0 | 59.99 | 11.07 / 27.29 | 67.4 | 29.86 | 76.31 | 93.33 | 1.017 | 25/25/25 | 83.0 | 4827 | 8 |
| `A-r3` | map_01 | 25 | yes | 2.34 | 0.320 | 25.0 | 0 | 60.00 | 12.03 / 28.31 | 74.9 | 29.39 | 75.27 | 99.37 | 1.016 | 25/25/25 | 79.5 | 4811 | 8 |
| `A-r3` | map_02 | idle | yes | 0.49 | 0.024 | 0.5 | 0 | 60.00 | 0.80 / 0.98 | 64.8 | - | - | - | - | - | 79.5 | 4811 | 8 |
| `B-r4` | map_01 | 25 | yes | 2.44 | 0.350 | 25.0 | 0 | 60.00 | 13.08 / 27.27 | 73.0 | 28.63 | 76.61 | 101.59 | 1.017 | 25/25/25 | 83.0 | 4805 | 8 |
| `B-r4` | map_02 | 25 | yes | 3.79 | 0.405 | 25.0 | 0 | 60.00 | 10.62 / 27.46 | 68.9 | 29.09 | 75.68 | 96.51 | 1.017 | 25/25/25 | 83.0 | 4805 | 8 |
| `Ap-r1` | map_01 | idle | yes | 0.50 | 0.023 | 1.0 | 0 | 60.00 | 0.82 / 0.99 | 68.3 | - | - | - | - | - | 79.0 | 4807 | 5 |
| `Ap-r1` | map_02 | 25 | yes | 2.50 | 0.350 | 10.0 | 0 | 59.99 | 11.14 / 24.92 | 71.5 | 29.54 | 75.12 | 102.55 | 1.017 | 25/25/25 | 79.0 | 4807 | 5 |
| `c0-r2` | map_01 | idle | yes | 0.50 | 0.022 | 1.0 | 0 | 60.00 | 0.81 / 1.17 | 68.2 | - | - | - | - | - | 57.5 | 4770 | 5 |
| `c0-r2` | map_02 | idle | yes | 0.50 | 0.024 | 1.0 | 0 | 60.00 | 0.76 / 0.84 | 67.9 | - | - | - | - | - | 57.5 | 4770 | 5 |
| `ns-r2` | both | no load, no sampler | yes | - | - | - | - | - | - | - | - | - | - | - | - | 72.0 | 4846 | - |

CFS throttled periods: **0** in every window of every container. Every loaded process had 0 failed players and 25
graceful leaves. Every window had 60 one-second histogram samples, 30 cgroup samples per container (median
spacing 2.0 s), about 3 540 ticks (the 60 Hz liveness signal) and the clock offsets above. Server steal median
was 0 and generator busy median 5% (A, Ap) and 8-9% (B), SQLSTATE `53300` 0 lines on both servers in every run,
`entities` 325 during load (300 enemies plus 25 bots) and 6 per idle map. `B-r1` is listed because it is
evidence; its figures enter no aggregate. The `ns` rows have no overrun or tick data by design.

### 13.5 Absolute rules (3.3), per valid B run and container

| Rule | B-r2 map_01 | B-r2 map_02 | B-r3 map_01 | B-r3 map_02 | B-r4 map_01 | B-r4 map_02 | A runs, map_01 |
|---|---|---|---|---|---|---|---|
| P1 p99 `< 8.33 ms` (16.67 ms reading: also below) | 2.31 pass | 4.05 pass | 2.30 pass | 4.13 pass | 2.44 pass | 3.79 pass | 2.22-2.34 pass |
| P2 overruns `<= 2` in window | 0 pass | 0 pass | 0 pass | 0 pass | 0 pass | 0 pass | 0 pass |
| P3 `< 48.83 KiB/s` | 30.31 pass | 30.93 pass | 31.01 pass | 29.86 pass | 28.63 pass | 29.09 pass | 29.39-31.14 pass |
| P4 working set `< 256 MiB`, no OOM, no restart | 71.5 pass | 59.8 pass | 67.8 pass | 67.4 pass | 73.0 pass | 68.9 pass | 56.5-74.9 pass |
| P5 max gap `<= 250 ms` | 109.63 pass | 98.57 pass | 100.44 pass | 93.33 pass | 101.59 pass | 96.51 pass | 99.37-103.44 pass |
| P6 interval p99 `<= 133.3 ms` | 75.61 pass | 75.61 pass | 74.83 pass | 76.31 pass | 76.61 pass | 75.68 pass | 75.27-75.88 pass |
| P7 0 failed, 25/25/25 | pass | pass | pass | pass | pass | pass | pass |
| P8 headroom `>= 10%` | 62.0% pass | 62.0% pass | 62.1% pass | 62.1% pass | 61.8% pass | 61.8% pass | 61.9-62.5% pass |
| P9 `gamestate` `< 20`, no `53300` | 8 pass | 8 pass | 8 pass | 8 pass | 8 pass | 8 pass | 5-8 pass |
| P10 ratio `>= 0.95` (validity `<= 1.05`) | 1.017 pass | 1.017 pass | 1.017 pass | 1.017 pass | 1.017 pass | 1.017 pass | 1.016-1.017 pass |

All of P1-P10 pass in all six valid B cells and in the loaded container of every valid A run and of `Ap-r1`
(`map_02`, p99 2.50 ms). P9 is a conservative bound (a procfs socket count, 11.1): a count under 20 proves the
role count was under 20. P2's zeros: the counter reads 0 in all six B cells, with the caveat of 3.10 that the
overrun counter is proven live only at higher player counts; here it is proven live by `B-r1` (13.7), in which
it stepped three times at 25 players per map. The B-r1 cells are not in this table (INVALID).

### 13.6 Expected (3.2) against measured

A prediction that missed is marked here and not edited in 3.2 (3.9 item 5). The cgroup working set and CPU are
different readouts from the `docker stats` values 3.2 was written against, so size comparisons carry that caveat.

| Quantity | Expected | Measured (valid runs) | Hit? |
|---|---|---|---|
| Tick p99 per loaded container | 1.0 (0.9-1.5) ms | A 2.22-2.34, Ap 2.50, B `map_01` 2.30-2.44, B `map_02` 3.79-4.13 | **missed** (higher), as in session 4 |
| Mean; highest bucket | 0.23 (0.2-0.3) ms; at most 5 (2.5-10) | 0.31-0.43 ms; 5-25 ms (25 ms in 5 of 10 valid loaded cells with 0 overruns) | **missed** |
| Overruns per container per window | 0 (0-1) | 0 in all 10 valid loaded cells; 3 increments in INVALID `B-r1`, 3 more before the window in `B-r4` and `Ap-r1` (13.7) | **hit** in valid cells |
| Achieved Hz | 60.00 (59.9-60.0) | 59.99-60.00 | hit |
| CPU median / max of a loaded container | 7.6 / 17 (6-10 / 12-30) | 10.2-13.1 / 24.9-31.1 | median **missed** (above); max hit except `A-r2` (31.06) |
| CFS throttled periods | 0 | 0 | hit |
| Memory max of a loaded container (working set) | 50 (45-60) MiB | 56.5-74.9 | **missed** in 7 of 10 valid loaded cells |
| Idle `map_02` in A: CPU / memory / tick bucket | 0.8 (0.5-1.5)% / 22 (17-30) MiB; every tick at most 0.5 ms | 0.75-0.86% / 46.8-64.8 MiB; highest bucket 0.5 ms | CPU and bucket hit; memory **missed** |
| Downstream per client | 28.4 (27-30) KiB/s | 28.63-31.14 | hit in 5 of 10 valid loaded cells; the other 5 are 30.22-31.14 |
| Snapshot interval p99 | 70 (68-75) ms | 74.83-76.61 | **missed** in 9 of 10 valid loaded cells (by up to 1.6 ms) |
| Max gap | 100 (80-170) ms | 93.33-109.63 | hit |
| Received ratio | 1.01 (0.99-1.03) | 1.016-1.017 (includes the 60/59 bias) | hit |
| Failed / sealed / verified | 0; 25/25 | 0; 25/25/25 everywhere | hit |
| Co-hosting effect (B-A p99) | none, at most 0.3 ms | `map_01` +0.03 ms; `map_02` +1.55 ms against one `Ap` run; neither counted (control invalid) | `map_01` hit; `map_02` difference **missed** |
| Host busy median (11.2 expected ns 20-21.5, c0 20-24.5) | ns 20-21.5%, c0 20-24.5% | ns 63.0 / 72.0, c0 74.5 / 57.5; A 76.5-79.5, B 83.0-84.0 | **missed**; pre-tenant median 99% |
| Direct sampler CPU | below 1% of two vCPUs (1.2 CPU-s per 60 s) | 0.26-0.31% (0.31-0.37 CPU-s) | **hit** |
| Steal, server / generator | at most 1% median | 0 / 0 | hit |
| Generator busy median | A 7 (4-14), B 14 (8-26) | A 5, B 8-9 | hit |
| `gamestate` peak | A 5 (3-8), B 10 (6-16) | A 5-8, B 8 | hit |
| Shared services | at most 1% CPU (Postgres game 2%), memory near idle | gateway 0.05%, Nakama 0.02%, Postgres meta 0.002%, Postgres game 0.03%, Redis 0.58% (`B-r2`, median) | hit |
| Start to ready | 30 (15-90) s | 23.8 s | hit |
| OOM kills, restarts | 0, 0 | 0, 0 | hit |
| MemAvailable drop from the pre-tenant baseline | c0 250, A 280, B 310 MiB | **not evaluable**: the baseline moved (13.9) | not evaluable |

### 13.7 Overrun attribution

**Session 5 overruns.** Across all 12 timed runs the overrun counter moved **six** times, in three runs (corrected
2026-12-23, see below). Three increments are in `B-r1` (INVALID), each in a different scrape interval, all at 25
players per map with the ramp complete. The other three fall **before** their run's window: `B-r4` `map_01` 2->3 and
`map_02` 1->2, and the supplementary `Ap-r1` `map_02` 2->3. Inside every other run's window, including the three valid B runs,
the counter did not move on either map. Alignment of the three `B-r1` increments with the sampler, host, cgroup, GC and
group-duration data (`session/analysis-q2co-20261222-s5-B-r1.json`, `overrun_alignment`; 1 Hz `/metrics` scrapes
keep the `gc`, `phase` and `group_duration` lines):

| Interval (UTC) | Map | Window | Run queue / host busy / steal | Sampler calls in the interval | GC collections in the interval (gen0 counter) and pause | Critical-group runs (about 60 in the interval) | World-group runs (about 15) |
|---|---|---|---|---|---|---|---|
| 20:21:18.369-19.369 | `map_01` | **straddles the start** (19.121) | 12 / 91% / 0 (corrected 2026-12-23; the analyzer printed 14 / 89%) | `/status` and `/metrics` at 18.372-18.377; cgroup read at 18.369-18.372 | 1 (generation-1 counter also +1), **9.93 ms** | one in 10-25 ms (sum 29.2 ms), 59 below 10 ms | all below 2.5 ms |
| 20:21:23.369-24.369 | `map_01` | inside | 10 / 93% / 0 | `/status` and `/metrics` at 23.370-23.382 | 1, **3.67 ms** | all at most 2.5 ms (sum 11.6 ms) | all at most 1 ms |
| 20:21:24.369-25.369 | `map_02` | inside | 3 / 90% / 0 | `/status` and `/metrics` at 24.382-24.386 | 1, **3.47 ms** | all at most 1 ms (sum 9.5 ms) | all at most 0.5 ms |

What the data shows, and no more: (1) the host was **90-93% busy with a run queue of 12, 10 and 3 on two
vCPUs** at the three overrun seconds, steal 0, no CFS throttling on any tenant container; its pre-tenant median busy
had been 99%. (2) Every interval holds one GC collection with a pause of 3.5-9.9 ms, but collections are frequent and not
specific to these seconds: the `map_01` generation-0 counter rose from 53 to 61 between 20:21:18.369Z and
20:21:24.369Z (8 collections in 6 s, 5 of them in seconds with no overrun) with a mean pause of 7.1 ms, and each pause
is below the 16.67 ms budget on its own. (3) In the first `map_01` interval one
critical-group run fell in the 10-25 ms bucket, which is long enough to be the late tick (a 9.93 ms pause plus
ordinary work); in the second `map_01` interval and in the `map_02` interval **every group run was at most 2.5
ms**, so the overrunning tick time is not visible in the group histograms there. Tick phases outside the group
timers (structural changes, inline input, snapshot gather) are not separately recorded, and a tick thread
descheduled on a host with a run queue of 10 would also read as a late tick. (4) Each sampler call is 1-8 ms
long, and the `/status` and `/metrics` calls run once per second, so a sampler call falls in every interval by
construction (the cgroup read, every 2 s, falls in some): coincidence with a sampler call is expected and does not
separate the sampler from the other loads.

**Correction (2026-12-23, host row of the first interval).** `analyze5.py` (frozen for session 5, line 317) filters
the `vmstat` rows to the run window before it aligns them, so for the interval that straddles the window start
(`map_01`, 20:21:18.369-19.369Z) `overrun_alignment` took the row stamped 20:21:20, which covers 20:21:19-20 and lies
outside the interval: run queue 14, `us+sy` 89%. The row that covers most of the interval is the one stamped 20:21:19
(it covers 20:21:18-19): run queue **12**, `us+sy` **91%** (`server/q2co-20261222-s5-B-r1/server-vmstat.log`). The
table and item (1) above carry the corrected values; the other two intervals already used their covering rows (20:21:24:
10 / 93%; 20:21:25: 3 / 90%). The committed `attempt-notes.md` and `analysis5.json` keep the analyzer's values as
evidence and are superseded here. Nothing in validity, P2 or the verdict uses these values. **Alignment rule for the
next session:** align each scrape interval with the `vmstat` rows that cover it, read from the unfiltered log, not
from rows filtered to the run window.

**Correction (2026-12-23, after the delta review of the integrated branch).** The first version of this section said
the counter moved only in `B-r1` and that every other run read 0. That was written from the per-window counts
(`overruns_window` in `analysis5.json`) and missed three increments outside the windows. The raw 1 Hz scrapes
(`server/<run>/tenant-q2co-map0N-1hz.ndjson`, field `hist.overruns`; the counter is cumulative over the container's
life, so `B-r4` starts from `B-r1`'s 2 and 1) show all six:

| Run | Map | Counter | Scrape interval (UTC) | From generator start | From window start | In P2 |
|---|---|---|---|---|---|---|
| `B-r1` (INVALID) | `map_01` | 0 -> 1 | 20:21:18.369-19.369 | +5.54 to +6.54 s | -0.75 to +0.25 s (straddles) | no, run INVALID |
| `B-r1` (INVALID) | `map_01` | 1 -> 2 | 20:21:23.369-24.369 | +10.54 to +11.54 s | +4.25 to +5.25 s | no, run INVALID |
| `B-r1` (INVALID) | `map_02` | 0 -> 1 | 20:21:24.369-25.369 | +11.54 to +12.54 s | +5.25 to +6.25 s | no, run INVALID |
| `B-r4` | `map_01` | 2 -> 3 | 20:33:17.253-18.253 | +2.07 to +3.07 s | -4.21 to -3.21 s | no, before the window |
| `B-r4` | `map_02` | 1 -> 2 | 20:33:17.253-18.253 | +2.07 to +3.07 s | -4.21 to -3.21 s | no, before the window |
| `Ap-r1` | `map_02` | 2 -> 3 | 20:35:35.736-36.736 | +1.62 to +2.62 s | -4.66 to -3.66 s | no, before the window |

Generator starts: `B-r1` 20:21:12.834Z, `B-r4` 20:33:15.183Z, `Ap-r1` 20:35:34.117Z; each window started 6.28-6.29 s
later (20:21:19.120Z, 20:33:21.462Z, 20:35:40.397Z). `/status` reported 25 players on the stepping map at both ends of
every interval above. **What the correction changes:** nothing in run validity, P2, the control rule or the verdict;
P2 counts increments in the 60 s window (3.3), the three new increments lie wholly before their windows (none
straddles an edge, so 11.1 assigns them outside), and `B-r4` stays valid. **Ramp adjacency is coincidence data:** four of the six increments (the three new ones and the first `B-r1`
one) fall 1.6-6.5 s after a generator start, and nothing recorded separates that phase from the other loads; the three new
intervals were not aligned with host, GC or group-duration data. It assigns no cause and is not a rate. The corrected count does not change what follows.

**What this decides:** under the registered B rule this run decides nothing (it is INVALID); counting the
straddling increment, `map_01` would read 2 and `map_02` 1, both within P2. **What it cannot decide:** whether the host's background load (a CI job or the other tenant),
the GC pause, the sampler or co-hosting caused the late ticks; counter increments localize an overrun to one scrape
interval and give no event time (11.3); no sampler-free arm ran with load, and the 0.3% direct cost bounds only the
sampler's own CPU. The window-median host busy of `B-r1` (84.5%) is within 1.5 points of the next three B windows
(83.0-84.0%), which had **no** overrun, so the host-busy median does not separate the windows with overruns
from those without. All of this is coincidence data, not a rate.

**Session 4's offline attribution** (`session4-offline-overruns/overruns4.md`, written from the committed session 4
evidence with no VM; recorded here per the task, not edited into section 10): the three `map_01` increments of
`q2co-20261221-s4-B-r1` were at 06:19:30Z, 06:19:32Z and 06:19:34Z with 25 players after the ramp, host busy
92%, 95% and 90%, run queue 11, 0 and 8, steal 0%; the cumulative tick histogram gained one count in 25-50 ms and one
in 50-75 ms (no new count above 25 ms for the third). `B-r2` `map_02` had three increments, the first (06:23:55Z)
before the window while 23 players were still ramping. The `docker stats` and PostgreSQL sampler calls were 4.1 s
apart and bracket each event; the sampler process used 0.30 CPU-seconds in 83 s (0.18% of two vCPUs), but that
excludes `dockerd`, which a `top` snapshot found at 91% of one core. **It decided:** the three increments were
distinct steps inside the registered window at 25 players. **It could not decide:** any cause (sampler, `dockerd`,
co-tenant, game server or co-hosting): there was no GC or group-duration data per second (only before and after
`/metrics`), no host busy before the tenant existed, and no sampler-free arm. Session 5 closes the three
instrument gaps (per-second GC and group-duration lines, a pre-tenant `vmstat`, an `ns` arm) but, by 13.2, did not
resolve the host-level sampler share, and the session 5 overruns (three in the INVALID `B-r1` window, three before
the windows of `B-r4` and `Ap-r1`) came from a different, equally saturated host state.

### 13.8 Footprint (3.9 item 4)

Map servers idle: 0.72-0.86% CPU median, 46.3-68.3 MiB working set (it rises over the session as each server has
carried players). Loaded: 10.2-13.1% CPU median, 56.5-74.9 MiB max. The other five services in `B-r2`, CPU median and
working set median: gateway 0.05% / 4.7 MiB, Nakama 0.02% / 19.1, Postgres meta 0.002% / 43.2, Postgres game 0.03% /
43.5, Redis 0.58% / 4.3. Tenant seven-service working set sum: c0 197.0 then 243.6 MiB, A 207.8-248.3, B 236.1-248.7.
It rises with every run, mostly the map servers.

**MemAvailable drop is not evaluable.** MemAvailable was **4 550 MiB** before the tenant (`session/vm-pre-tenant.json`),
at least 4 770 MiB in every timed window and **5 157 MiB after teardown**: the host's available memory rose by
607 MiB across the session while the tenant was running, so the co-tenants and the page cache moved more than
the tenant's own footprint. The expectation of 3.2 cannot be tested and no "memory outside the cgroups" residual is
computed. Root disk free read 5 805 MiB before the tenant and 5 813 MiB after teardown: no tenant disk footprint is
separable on a VM at 89% full.

### 13.9 Limitations

- Everything in 3.10 applies: one shared burstable VM and one day, synthetic bots that never attack, 60 s windows,
  one container shape, dev-stack images, a bucket-bound histogram, policy gate values.
- **Background load dominated.** The pre-tenant host busy median was **99%** of two vCPUs (60 one-second rows
  before provisioning, `session/pre-tenant-server-vmstat.log`; steal 0) against 16-17.5% in I1 and the
  20-21.5% this section expected for ns. The 28 all-container `docker stats` snapshots before and after the windows
  sum to 10-50% of one core, at most 25% of two vCPUs, so most of the load was **outside the containers**. The VM's
  CI runner was busy in every poll of the CI window; **a CI job is the likely source but which process it was is not
  recorded**, and the other lane's tenant ran beside the session. The deploy hold does not stop a CI job already
  running, so the CI-window rule could not clear while a long job ran. This is an operational limit for any repeat.
- **The share arm could not resolve its own effect.** The registered statistic (a median of 1 s `us+sy`) swung
  by 9-17 points between idle windows (13.2); the unregistered `/proc/stat` mean over the same windows is stable
  and shows no difference. No rule was changed after data. A repeat needs a quiet host, a different registered statistic
  or an ns/c0 interleave short enough to share one background state.
- **`dockerd` is not measured.** Session 4 saw the daemon at 91% of one core under the old samplers; session 5 does
  not call the daemon in a loop but did not measure the daemon either. The container-level evidence is the
  Postgres game container's CPU (0.03% against 5.2%).
- **The `map_02` B-minus-`Ap` difference (+1.55 ms) rests on one `Ap` run** and a bucketed p99; it is neither counted
  nor excluded (13.3).
- **P10 bias** of 60/59 (13.1) and a **15 s smoke ratio** of 15/14 are known fence-posts of the registered
  analyzer; neither is corrected.
- **Run numbering.** The controller numbers a repeat of an INVALID run with the next run number: `B-r2` is the repeat of
  slot 1, so there is no `B-r1` with data in any aggregate.
- **`attacks_received`.** Not re-examined; section 10.8 stands.
- Evidence handling: no IP, host name, DNS name, account id, instance id, secret or key path is committed; the
  security-group rule ids are masked as `<resource>` and the counts are kept (`cleanup/rules.json`: 4 created, 4
  revoked, 0 remaining). An audit scan over the 1 102 files of the result directory found 0 IPv4 values, 0 instance,
  security-group or rule ids, 0 cloud host or DNS names, 0 key paths and 0 secrets. Helpers read `RPG_VM_SSH_KEY`
  and `Q2CO_OPERATOR_CIDR` from the environment.

### 13.10 Teardown and burn-in window (session 5)

| Item | Evidence / final state |
|---|---|
| Tenant | `stop`, `deprovision` and `purge` verified 20:42:58Z (`cleanup/teardown-output.json`); server and generator session directories absent 20:43:06Z and 20:43:08Z |
| Temporary rules | 4 created (two SSH `/32`, two game UDP from the generator `/32`), 4 revoked by rule id, 0 remaining (`cleanup/rules.json`, 20:43:14Z-20:43:28Z). Independent check 20:44:18Z: 0 `q2co` rules on either security group |
| Hold | taken 20:05:53Z, cleared 20:43:15Z; both paths absent after the clear |
| Generator | `rpg-mmo-loadgen-i1` read `stopped` at 20:43:50Z (`cleanup/generator-stopped.json`) and again at the independent check 20:44:18Z |
| Independent verification (20:44:18Z, not by the controller) | generator `stopped`; 0 `q2co` rules; `session/vm-after-teardown.json` (before the hold clear) shows no `q2co` container, volume or network; 0 cleanup errors |
| Co-tenant and meta stack | the other lane's six `bklaunch` containers unchanged (`StartedAt`, restart count); no `rpg-mmo-meta` container changed state in any run (S2 did not fire) |

**Burn-in tenant window of session 5: first provision 2026-12-22T20:09:09Z to teardown verified
2026-12-22T20:42:58Z**, planned load from this lane (section 12 item 3). It lies outside 09:41Z-16:02Z, and the teardown
finished long before 09:30Z. The four stopped attempts add the tenant windows 17:11:25Z-17:14:45Z,
17:40:10Z-17:42:52Z and 17:58:08Z-17:59:51Z (the `ee7fbee4` attempt created no tenant), recorded in their own
`attempt-notes.md`. No `rpg-mmo-meta` event was observed in any window.

### 13.11 What follows from this result

- **No pass exists.** The six B cells passed P1-P10, but the PASS conditions of 11.3 include a passing drift check and a
  sampler share within 3.0 points, and both failed. The record does not round that to PASS.
- **No fail exists.** No valid B run failed any rule; no S1-S4 fired. Session 4's FAIL on P2 is neither reversed nor
  explained by this session: no valid B run here reproduced its 3 overruns, and no cause was found for either.
- TIER-SIZING 3.2 run 2 and READINESS K1 condition 11 get a dated line naming `q2co-20261222-s5-*` and this verdict;
  the two-container cell stays open, **#566 stays open**, and no capacity, CCU or price follows (ADR-7).
- What a repeat would need, from 13.9: a host with no co-resident CI runner or tenant (or a recorded per-process
  host profile), a registered share statistic that is stable under a bursty host (the mean over the window, or a
  longer paired interleave), and the `map_02` reference arm repeated three times.

### 13.12 Mechanical verdict re-derived from `summary5.json` (11.3)

| 11.3 condition | Field in `summary5.json` | Reading |
|---|---|---|
| Any valid B run fails P1-P10, or S1-S4 fires during A/B (verdict FAIL) | `B_rule_failures` = `[]`, `A_rule_failures` = `[]`, `stop_rules` = `[]` | not met |
| Three valid B runs, each container passing P1-P10 | `valid_B_runs` = 3; 6 of 6 cells pass | met |
| Three valid A runs passing P1-P10 | `valid_A_runs` = 3 | met |
| Fixed drift check | `drift.ok` = `false` (`ns_busy_diff_pts` 9.0, `paired_share_diff_pts` -26.0) | **not met** |
| Sampler share within 3.0 points; direct bound | `sampler_share.ok` = `false`; direct max 0.308% | share **not met**, direct met |
| Two valid ns/c0 pairs | `runs`: `ns-r1`, `c0-r1`, `c0-r2`, `ns-r2` all valid | met |
| Teardown completed, no stop rule | `cleanup/result.json`, `stop_rules` = `[]` | met |
| **Result** | `rule_outcome_mechanical_3_9` = `INCONCLUSIVE`; `comparison_outcome` = `INCONCLUSIVE` | **INCONCLUSIVE**: not FAIL, not PASS |

### 13.13 Summary

One throwaway Standard tenant on the shared `m7i-flex.large` ran the registered session 5 order (ns, c0, A x3, B x3 plus one
INVALID B repeat, Ap, c0, ns) with 25 sealed bots per loaded map server in 29.4 minutes, after four stopped attempts whose
fixes changed no rule. Eleven of twelve timed runs were valid. Every valid A, B and Ap cell passed P1-P10 (B tick
p99 2.30-4.13 ms against 8.33, 0 overruns in all six B cells, 28.63-31.01 KiB/s against 48.83). The redesigned samplers
cost 0.26-0.31% of two vCPUs, but the host was about 99% busy before the tenant existed and a registered median of 1 s
`us+sy` swung 9-17 points between idle windows, so the fixed drift check and the sampler share bound both failed. **The
result is INCONCLUSIVE under 11.3.** The session 4 overruns stay unexplained: no valid session 5 window counted an overrun; the six
counter increments (three in INVALID `B-r1`, coinciding with a host 90-93% busy, and three 2-3 s after a generator start
and before the windows of `B-r4` and `Ap-r1`) carry no cause. #566 and K1 condition 11 stay open; no capacity, CCU or
price follows.
