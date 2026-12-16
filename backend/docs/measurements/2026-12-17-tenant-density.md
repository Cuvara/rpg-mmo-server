# Tenant density: how many Starter tenant stacks one dedicated host carries, idle and loaded (2026-12-17)

**Outcome (2026-12-17): MEASURED in the second session. Loaded: 6 last pass / 7 first fail
(tick); idle: 9 / 10 (tenant start, Docker address pools). Dedicated instance STOPPED; no runner
was paused or required restart. Results and limitations are in sections 12-16.**

**Status: PRE-REGISTERED 2026-12-17. Sections 1-3 only; no run has happened.** Sections 1-3 are
written before the dedicated host is started, before any tenant is provisioned on it and before any
load runs; the commit that adds them is the proof of order. The results directory is named after
the short sha of that commit: `backend/loadtest/results/2026-12-17-density-<shortsha>/`. Results go
into sections 4 and later and do not edit sections 1-3: a wrong expectation is marked in the
results, not corrected here. **Feasibility (2.5): FEASIBLE, with five conditions checked at setup
time; each one stops the session with a named reason instead of a workaround.** No run id of this
record exists yet.

## 1. Claim under test

The pricing option A of the rental plan (ClickUp R7, `86ez0fkhf`, as quoted in the run plan of this
task) assumes **two tenant stacks per host**. Nobody has measured it. In the hosting platform
(`origin/main` `7dfd9ea`), `rental-mvp-backlog.md` line 589 asks for "a cost per tenant, which needs
the tenant-density measurement", and ADR 0001 line 318 says "the number of tenants per host is chosen
by the operator with headroom and is not a published figure". `READINESS-REVIEW.md` lists tenants per
host as UNKNOWN (condition 9, D3). The backlog text carries no "2 per host" figure; the figure is the
plan's. This record states no price and no cost.

Questions, in order, each with a rule in 3.10 that fixes in advance what counts as an answer:

1. **Idle density.** How many Starter tenant stacks (2.1), provisioned and started by the real tenant
   scripts, run on the dedicated host before a stop rule of 3.4 fires, with no player connected?
2. **Loaded density.** The same with every tenant carrying the reference load at once: 25 sealed
   players per tenant on the I1/G1 "engaged" mix (2.3).
3. **Binding resource.** Which stop rule fires first in each mode: host memory headroom below 10%,
   a tenant's base-tick p99 at or above the G1 limit, an OOM kill, swap, or something the record
   names (disk, a tenant that does not start, the generator).
4. **Per-tenant fixed footprint.** Host memory (MemAvailable) and host CPU per added tenant, idle and
   loaded, and how much of it `docker stats` does not show.
5. **Other host sizes.** What the per-tenant footprint implies for the "4 GiB" host class this host
   belongs to and for bigger shapes, as a **linear estimate labelled as such**, never as a measured
   number.

**What this is not.** Not a capacity figure and not a players-per-server figure (ADR-7): the load is
one fixed cell per tenant. Not an isolation result (that is J1, `drills/2026-12-15-isolation-r4.md`):
no tenant is stressed beyond the reference load and no cross-tenant latency is judged. Not a price.

## 2. Object measured

### 2.1 Tenant stack shape: the Starter tier as sold

`READINESS-REVIEW.md` section 1: Starter is "1 map-server container, 25 players"; PILOT-ONBOARDING
step 6 item 2: "one operator-provisioned tenant stack, one map-server container on the default engine
image, CPU limit, memory limit". `TIER-SIZING.md` 4.2: Starter = 1 map-server container. Issue #566
(open): tenant stacks have no second map server, so Starter is the only shape the tenant scripts can
provision today.

Resolved by the tenant scripts' own compose call for one tenant (`dry-run-local.txt` part 3,
`docker compose -p rpg-t-<id> -f docker-compose.yml --env-file <tenant env> --profile realtime config`):

| Service (container `rpgt-<id>-<service>`) | Image | CPU limit | Memory limit | Published ports (host side) |
|---|---|---|---|---|
| `gameserver` (`gameserver-dotnet`) | `rpg-mmo/gameserver-dotnet:dev` | 1.0 | 256 MiB | game UDP `0.0.0.0:<base+2>`; metrics `127.0.0.1:<base+3>` |
| `gateway` | `rpg-mmo/gateway:dev` | 0.5 | 128 MiB | TCP `0.0.0.0:<base+0>`; metrics `127.0.0.1:<base+1>` |
| `nakama` | `heroiclabs/nakama:3.40.0` + `modules/nakama.so` (read-only bind) | 1.0 | 1 GiB | HTTP(S) `0.0.0.0:<base+8>`; gRPC, console, metrics on `127.0.0.1` |
| `postgres` (meta) | `postgres:16.4-alpine` | 1.0 | 512 MiB | `127.0.0.1:<base+4>` |
| `postgres-game` | `postgres:16.4-alpine` | 1.0 | 512 MiB | `127.0.0.1:<base+5>` |
| `redis` | `redis:7.4-alpine` | 0.5 | 256 MiB | `127.0.0.1:<base+6>` |
| `postgres-game-roles` (one-shot, exits 0) | `postgres:16.4-alpine` | 0.25 | 128 MiB | none |

Sum of the six long-running services: **5.0 CPU, 2 688 MiB** (`TIER-SIZING.md` 1.3). The host has 2
vCPU and 3 812 MiB, so CPU limits overcommit from N=1 and memory limits from N=2: limits are quotas,
not reservations (`TENANT-ISOLATION.md`, known gaps). Named volumes per tenant: `postgres-data`,
`postgres-game-data`, `redis-data` under project `rpg-t-<id>`.

As provisioned by `tenant.sh provision <id> --apply` with no option (the pilot default,
PILOT-ONBOARDING 3.2): TLS on for gateway and Nakama with a per-tenant self-signed pair,
`GAMESERVER_SEALED=require`, 15 random secrets including `TRANSPORT_KEY` (the KCP datagram PSK),
`GAMESERVER_PUBLIC_ADDR=:<base+2>`, port block `20000 + 100 x slot` (18 ports), limits from
`.env.example`. Game server configuration is the compose default: `map_01`, `GAMESERVER_ID
gs-dotnet-map_01`, `SIM_CRITICAL_HZ` 60, `SIM_WORLD_HZ` 15, AOI 50, enemies on,
`GAMESERVER_CAPACITY` unset (compiled-in default), Postgres player store (`GAME_DB_URL`), Redis
registry and events, Nakama TLS pin. Tenant ids are `dens-01`, `dens-02`, ... (slot 0, 1, ...).

**Differences from a pilot tenant, stated once (they apply to every cell):**

| Pilot procedure (PILOT-ONBOARDING) | This record | Why |
|---|---|---|
| 3.4 and 3.6 `tenant.sh endpoint <id> --host ... --apply --firewall aws-sg` set the public address and open three ports per tenant to the customer's range | not run; one session SG rule opens UDP and TCP 20000-21999 to the generator's private `/32` only | no tenant is public; the rule is revoked at cleanup |
| 3.7 `tenant.sh deploy <id> --image <release-image>` pins a release image | the compose default tags `rpg-mmo/gameserver-dotnet:dev` and `rpg-mmo/gateway:dev`, loaded from the images the shared VM's dev stack runs (2.5 F5), revision labels recorded | the dedicated host cannot build (G1 A/B 4.2 deviation 1); the deploy verb adds a smoke and history, not a resident cost |
| 3.8 the platform's `monitoring` and `tenant-watch` profiles run once per host | not run | a per-host fixed cost, measured elsewhere: the monitoring stack idles at 491-524 MiB (G6 record 5.4, `TIER-SIZING.md` 1.4). 3.10 rule 5 subtracts it as an estimate |
| players log in through Nakama and the gateway | `-join direct` (2.3): the gateway and Nakama are up but idle, and are probed (2.3) | the gateway's per-source limit (10 per minute) cannot admit 25 players per tenant from one generator address; G1, I1 and D1 used the same path |

### 2.2 Hosts

| | |
|---|---|
| Server host | EC2 `i-06c39713c4bc8202d`, Name `rpg-mmo-loadgen-i1`, `c7i-flex.large`: 2 vCPU (1 core x 2 threads), **3 812 MiB** MemTotal, **no swap**, 8 GiB root volume (6.8 GiB filesystem), Ubuntu 24.04, ap-southeast-2b, private `172.31.46.50`, security group `sg-0ba3b602ecdcea981` (G1 A/B 4.1; `loadtest/results/2026-12-16-g1-ab-0bce2f3/session/server-facts/host-facts.txt`: `Mem: 3812 total, 545 used, 3266 available`, `Swap: 0`). Stopped between sessions; started for this one and stopped at cleanup; no type change, no new instance, no volume change. |
| What runs on it | Docker and the tenants under test, nothing else. The apt timers and `unattended-upgrades` are stopped from setup to cleanup (as G1). `run-start` fails a run (INVALID, 3.5) when any running container is not one of the six services of a tenant under test. |
| Load generator | The shared test VM `i-0e0b34428ab071e3c` (`m7i-flex.large`, private `172.31.45.78`), which hosts the live dev stack, `rpg-tc-*`, `studio-hub`, monitoring and the GitHub runners. One `loadtest` process per tenant. |
| Generator binary | `backend/loadtest` at the pre-registration commit, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath` on the workstation; sha256 and `go version -m` recorded; one binary for every run. |

### 2.3 Load, latency probes and what is sampled

**Reference load per tenant**, the I1/G1 engaged mix (G1 A/B 2.1 "Generator flags"), one `loadtest`
per tenant, all N started together: `-join direct -sealed -encoding proto -movement cluster
-baseline-entities 300 -duration 60s -warmup 5s -ramp 20 -players 25 -gameserver-addr
172.31.46.50:<base+2> -server-id gs-dotnet-map_01 -gateway-metrics '' -gameserver-metrics ''`, with
the tenant's `JOIN_TOKEN_SECRET` and `TRANSPORT_KEY` and a random `JWT_SECRET` (loadtest refuses to
start without one; nothing reads it with `-join direct`) in a mode-0600 env file on the VM, never in
argv. 25 players is the Starter cell (`TIER-SIZING.md` 4.2). The bots never attack.

**Tick sampling moves to the host.** The game server metrics port is published on `127.0.0.1` only
(resolved compose, 2.1), so loadtest cannot scrape it from the VM. `host-sampler.py` reads every
tenant's `/status` and `/metrics` once per second on the host and the analysis differences the tick
histogram over each tenant's window, the same arithmetic as G1 A/B 3.2 and I1.

**Gateway and Nakama latency** (`latency-probe.py`, from the VM, in every idle and loaded run): per
tenant, 8 samples of TCP connect plus TLS handshake to the gateway port (8 stays under the gateway's
10 per minute per source), and 20 samples of a new TLS connection plus `GET /healthcheck` to Nakama's
HTTP port, spread over the window, tenants interleaved. Median and p95 per tenant. This is a
**path latency** (network, TLS, accept on a contended host), not login or auth latency: the gateway's
auth p99 is G6's instrument and Nakama login is not on any path here.

### 2.4 Operating rules

Shared VM (as G1 A/B 2.2): read both hold files first and **wait** (up to 30 min) while another task
holds either; take the hold as `task=tenant-density` with a 25-minute expiry, renewed before every
run, only while this session changes or times something on the VM (artifact copy and generator
setup, then the timed phase), and clear it after. Check `cd.yml` before every run. Record runner
state (`gh api`) and runner-service cgroup CPU in every run. Nothing is deployed to, restarted on or
removed from the shared VM; the only writes are this session's own directory `/home/ubuntu/density`
(removed at cleanup) and the hold file. Reading the dev stack's images and `nakama.so` (`docker
inspect`, `docker save`, `cat`) changes nothing. No runner is paused by this plan; if the run lead
pauses one, `control.py cleanup` resumes exactly the units recorded in `runner-paused.json` and the
record says so.

Dedicated host: started only from `stopped` (a host in any other state may be another task's; the
session waits and never takes it over), stopped at cleanup, start and stop times recorded. Lane F's
Q2 (#566 and the co-hosted two-container run) may want the same host; `preflight` reads its state
and this session never runs while another task holds it.

Network and data: temporary ingress on `sg-0ba3b602ecdcea981` for UDP and TCP 20000-21999 from
`172.31.45.78/32` only, description `temp density 2026-12-17`, revoked at cleanup and verified. SSH
reuses the existing rule; only if the host is not reachable does the controller add a temporary SSH
`/32` for the workstation, stored by rule id only and revoked at cleanup. Every evidence file passes
through a mask (public IPv4 to `<addr>`, every secret value seen by the controller to `<secret>`) and
`control.py audit` scans the results directory before it is committed. No operator address, secret or
price is written anywhere.

### 2.5 Feasibility (checked before any run)

Evidence: `2026-12-17-tenant-density/dry-run-local.txt` (operator workstation, Git Bash, Docker CLI
with no daemon, **no AWS call, no instance started**; state in a throwaway temp directory deleted
afterwards; HEAD `0cc60028`).

| # | Question | Finding | Evidence |
|---|---|---|---|
| F1 | Does the Starter shape resolve from the real scripts? | Yes: 7 services under `--profile realtime` (6 long-running and the one-shot roles init), 5 images, limits as 2.1 | part 3 (`config --images`, `config --format json`) |
| F2 | Does the provision path work, dry run first? | Yes. `tenant.sh provision dens-t1` (no `--apply`): plan printed, isolation preflight OK, "DRY RUN: nothing written", state directory not created. Local-state `--apply` (with `--no-tls`, because the TLS step needs `sudo -n chown 65532`, which the workstation has not; the host has passwordless sudo) gave slot 0 and slot 1 to two tenants; `start`, `stop` and `deprovision` dry runs print the exact compose commands (`up -d`, `down`, `down --volumes`) and exit 0 | part 1, part 2 |
| F2a | Expected refusals | `status` needs a Docker daemon (exit 1, "Docker compose status failed"); `purge` refuses a registered tenant ("deprovision first", exit 1). On the host the order is `stop --apply`, `deprovision --apply`, `purge --waiver --apply` (`server-arm.sh teardown`) | part 2 |
| F3 | Can the scripts target the dedicated host? | Yes, by running them **on** it from a `git archive` of `backend/deploy` at the pre-registration commit: they drive the local Docker daemon and make no network call (the only cloud call, `--firewall aws-sg`, is not used). Requirements, each checked by `server-arm.sh setup` / `images-check` before N=1: (a) `docker compose` that supports `config --environment` and `config --format json` (the tenant scripts call both); Ubuntu's `docker-compose-v2` is tried first, and if it fails the host switches to Docker's official packages exactly as `RUNBOOK-CLOUD-VM.md` section 2 and the isolation r4 drill did (`drills/2026-12-15-isolation-r4.md` setup), recorded; (b) `sudo -n chown` (TLS key ownership), `openssl`, `python3` (purge); (c) `modules/nakama.so` in the checkout (`start --apply` refuses without it, #562); (d) the five images present | `server-arm.sh setup`, `images-check`; `tenant/lib.sh` `tenant_plugin_check`, `tenant_internal_ports` |
| F4 | Disk on the 8 GiB root volume | 6.8 GiB filesystem; 3.1 GiB available at G1's setup and **2 890 MiB after G1 loaded its three 183 MB images** (`results/2026-12-16-g1-ab-0bce2f3/session/dedicated-disk-after-load.txt`). G1's cleanup removed only the shared VM's build tags, so those images may still be on the host. This session adds about 0.7 GiB of images (the game server image is 182.7 MB in G1 4.2; Postgres, Nakama, Redis and the gateway are estimated at 0.5 GiB together) and about 120 MiB per tenant (3.2). **Gate before N=1: at least 1.5 GiB free after the images**, else the session stops before any cell with reason "disk" and the run lead decides; no volume resize is authorised and no image this session did not add is removed without that decision. Disk is also a stop rule during the cells (3.4 S6) | G1 A/B 4.1, 4.2 |
| F5 | Where the images come from | No build on the dedicated host (G1 A/B 4.2 deviation 1: the 8 GiB volume cannot hold the .NET build). The session saves, read only and under the hold, the images the shared VM's dev stack is running (`rpg-gameserver`, `rpg-gateway`; it refuses if the tag no longer resolves to the running image) and copies that stack's `nakama.so` (refused unless the stack runs `heroiclabs/nakama:3.40.0`, the tenant stack's version), transfers them through the workstation, tags them as the compose defaults and checks the layer list on both sides. Revision labels and sha256 recorded. The three third-party images are pulled on the host. This is "the default engine image" the operator deploys, not a build of this commit | `control.py fetch_artifacts`, `server_setup` |
| F6 | Can the generator load a tenant? | Yes: `loadtest` reads `TRANSPORT_KEY` from its environment (`load/config.go:314`), takes `-server-id` (the template's `gs-dotnet-map_01`) and `-gameserver-metrics ''` ("'' to skip", `load/config.go:380`). The game UDP, gateway TCP and Nakama HTTP ports are published on `0.0.0.0` (part 3), reachable from the VM through the session SG rule | part 3; `load/config.go` |
| F7 | Can the session remove every test tenant? | Yes: `stop --apply` (compose `down`), `deprovision --apply` (registry row removed, env and TLS retired), `purge --waiver density-20261217-test-tenant --apply` (named and recorded anonymous volumes removed, retired state removed; `purge-tenant.sh`). `teardown` then lists containers, volumes, networks and registry rows of `dens-*` and fails unless all four lists are empty | `tenant/deprovision-tenant.sh`, `tenant/purge-tenant.sh`, `server-arm.sh teardown` |

**Verdict: FEASIBLE.** Conditions F3 (a)-(d) and the F4 disk gate are checked on the host before
N=1; F5 stops if the shared stack's images or Nakama version do not match. None of them has a
workaround in this plan: a failed condition is a stop with its reason, and the record is then marked
BLOCKED with it.

## 3. Expected values (written before any run)

### 3.1 Reference values used

| Quantity | Value | Source |
|---|---|---|
| Host idle, Docker only | MemAvailable 3 266 MiB of 3 812; busy `us+sy` 2.0% of 2 vCPU; steal max 0-1%; `load1` max 0.00-0.11 | G1 A/B server facts; `g1ab-20261216-c0-idle-r1`, `-r2` (G1 A/B 4.4) |
| Tenant services idle, `docker stats` (MiB) | gateway 11.9-12.8, Nakama 31.3-35.9, Postgres meta 41.5-45.4, Postgres game 41.9-47.5, Redis 5.4-5.9: **134 MiB** for the five | `i1-20261210-c0-idle-r1`, `-r2` (`TIER-SIZING.md` 1.4) |
| Same, older containers | gateway 9.6, Redis 10.5, Postgres game 21.2, Postgres meta 17.7, Nakama 19.2: **78 MiB** | `g6-idle-p0-r1-20261215T213023Z` (`TIER-SIZING.md` 1.4) |
| Map server idle / 25 players | 17.2-27.8 MiB idle; `docker stats` max 51-52 MiB at 25 (working set 69-72); CPU median 7.7% of one core at 25; host busy 6.0% at 25 against 2.0% idle | I1 5.1; `g1ab-20261216-b-p025-r1..r3` (G1 A/B 5) |
| Shared services under load (100 players through the gateway) | Postgres game 24.5-30.2 MiB, Redis 10.7, gateway 17-18 MiB; CPU medians at most 0.6% of one core | G6 5.4 (`TIER-SIZING.md` 1.4) |
| Tick p99 at 25, dedicated host | 0.93 ms (0.92-0.94), mean 0.216 ms, 0 overruns | `g1ab-20261216-b-p025-r1..r3` |
| Generator (shared VM) busy | median 11.0-16.0% at 25 players, 17-20% at 50, up to 28% at 100 (runner state varied) | G1 A/B 4.3 |
| Monitoring stack (not in the cells) | 491-524 MiB, CPU median 1.9-2.3% of one core | G6 5.4 |
| Isolation r4 tenant, idle | game server 6.79% of 256 MiB (17 MiB), Postgres game 5.29% of 512 MiB (27 MiB), Redis 1.56% of 256 MiB (4 MiB) | `iso-r4-20261215-r1` (`drills/2026-12-15-isolation-r4.md`) |

### 3.2 Expected per-tenant footprint and density

Point value with the range I would not be surprised by.

| Quantity | Idle | Loaded (25 players) | Reason |
|---|---|---|---|
| `docker stats` sum of a tenant's six services (MiB) | **150** (95-185) | **185** (130-230) | 134-160 MiB from I1's idle stack plus an idle map server; G6's lower readings set the floor. Loaded adds about 30 MiB to the map server (20 to 51) and a few MiB to Postgres game and Redis |
| Host memory outside `docker stats`, per tenant (MiB) | **110** (50-200) | **115** (50-210) | one `containerd-shim` per running container (6), one `docker-proxy` per published host port and address family (11 published ports, 3 of them on `0.0.0.0`), Docker's per-container state, cgroup, netns and veth kernel memory. Not measured on this stack before; `rss-by-comm` files attribute it (3.6) |
| **MemAvailable drop per added tenant (MiB)** | **260** (170-380) | **300** (200-430) | the two rows above |
| Host busy per added tenant (points of 2 vCPU) | **1.5** (0.5-3) | **5** (3.5-7) | idle: five shared services at 1.0-5.3% of one core (I1 5.3) plus a 60 Hz map server at about 1%; loaded: G1's +4 points at 25 players plus Postgres saves every 30 s |
| Root disk per tenant (MiB) | **120** (70-200) | same | two Postgres clusters after `initdb` and Nakama's migrations (about 40-60 MiB each with WAL), Redis, container layers and json logs (no log size limit in compose) |
| Tenant start to ready (s) | **60** (30-150), rising with N | | Postgres init, Nakama migrate, healthchecks |

**Density, from the memory budget.** Budget = MemAvailable at N=0 minus 10% of MemTotal =
3 250 - 381 = **2 869 MiB** (c0 expected at 3 250, 3.3).

| | Expected max N (last pass) | First failing N | Binding resource | Confidence in the binding |
|---|---|---|---|---|
| **Idle** | **11** (7-16) | 12 | **memory** (headroom < 10%) | about 70%; the runner-up is **disk** (about 2.0 GiB free at N=1 minus 120 MiB per tenant reaches 512 MiB at N of about 12-13) |
| **Loaded** | **9** (6-14) | 10 | **memory** (headroom < 10%) | about 75%; the runner-up is **tick** (host busy about 47% at N=9, p99 rising with run-queue delay); the generator could become invalid near N=11-12 (3.3), which would end the loaded series without a bracket |

**Against the pricing assumption.** Two tenants per host is expected to pass both modes with a
large margin (expected loaded max 9, range 6-14). If the measured loaded max is below 2, the
assumption is contradicted; if it is 2 or more, the record says by how much and with which binding
resource, nothing about prices.

### 3.3 Expected values per cell

Memory in MiB, busy in % of 2 vCPU, p99 in ms (worst tenant of the cell, median of three runs).
Linear in N from 3.2 unless stated.

| N | Mode | MemAvailable median | Headroom min (%) | Host busy median | Worst tenant tick p99 | Highest non-empty bucket | Generator busy median | Root free (MiB) | Verdict expected |
|---|---|---|---|---|---|---|---|---|---|
| 0 (`c0`) | control | 3 250 (3 100-3 400) | 85 | 2 (1-5) | n/a | n/a | 9 (6-14) | 2 000 (1 400-2 600) after images | n/a |
| 1 | idle | 2 990 | 78 | 3.5 | 0.50 (<= 0.5 bucket) | 0.5 ms | 9 | 1 880 | pass |
| 1 | loaded | 2 950 | 77 | 8 (6-11) | 1.0 (0.6-1.6) | 2.5 ms | 15 (10-20) | 1 880 | pass |
| 2 | idle / loaded | 2 730 / 2 650 | 71 / 69 | 5 / 12 | 0.5 / 1.0 | 0.5-1 / 2.5 ms | 9 / 20 | 1 760 | pass |
| 4 | idle / loaded | 2 210 / 2 050 | 57 / 53 | 8 / 22 | 0.5 / 1.2 (0.7-2.5) | 1 / 2.5-5 ms | 9 / 30 | 1 520 | pass |
| 6 | idle / loaded | 1 690 / 1 450 | 44 / 38 | 11 / 32 | 0.6 / 1.5 (0.8-4) | 1 / 5 ms | 9 / 40 | 1 280 | pass |
| 8 | idle / loaded | 1 170 / 850 | 30 / 22 | 14 / 42 | 0.7 / 1.8 (0.9-5) | 2.5 / 5-10 ms | 9 / 50 | 1 040 | pass |
| 9 | idle / loaded | 910 / 550 | 23 / 14 | 15.5 / 47 (33-65) | 0.7 / 2.0 (1.0-6.0) | 2.5 / 10 ms | 9 / 55 (40-70) | 920 | pass / **pass, last loaded** |
| 10 | idle / loaded | 650 / 250 | 17 / **6.6** | 17 / 52 | 0.8 / 2.2 | 2.5 / 10 ms | 9 / 60 | 800 | pass / **fail: memory** |
| 11 | idle | 390 | **10.2** | 18.5 | 0.8 | 2.5 ms | 9 | 680 | pass, **last idle** (barely) |
| 12 | idle | 130 | **3.4** | 20 | 0.9 | 2.5 ms | 9 | 560 | **fail: memory** (disk close to 512) |

Also expected in every run: achieved tick 60.00 Hz (59.9-60.0) for every tenant, 0 overruns in the
window (at most 1-2 isolated in loaded cells from N of about 8), no container restart, no OOM kill,
swap 0 (no swap device), steal max <= 2% on the server host, received ratio 0.99-1.01, downstream
per client 28.4 KiB/s (27-30) as G1 (independent of N, since the tenants do not share a world).
Gateway probe (TCP + TLS): median **2.0 ms** (0.8-5), p95 4 (1.5-10). Nakama probe (TLS +
`/healthcheck`): median **3.0 ms** (1.2-8), p95 6 (2-15). Both are expected to rise by at most 50%
from N=1 to the last loaded pass, with 0 failed probes. The sampler's own CPU (`sampler-cpu.txt`) is
expected below 1% of one core at N=10.

### 3.4 Thresholds and stop rules

| # | Rule | Fires when, in any run | Effect |
|---|---|---|---|
| S1 | **Memory headroom** | min over the window of MemAvailable / MemTotal `< 10%` (`/proc/meminfo`, 1 Hz) | the cell fails; in a loaded run the loaded series ends and the idle series continues; in an idle run both end |
| S2 | **Tick** (G1 limit) | any tenant's base-tick p99 over its window `>= 8.33 ms` (half of `1 / SIM_CRITICAL_HZ`; proposed G1 threshold, ASSUMPTION A4 OE-01, `READINESS-GATES.md` G1). The 16.67 ms budget is reported beside it | as S1; counted only in a valid run |
| S3 | **OOM** | `/proc/vmstat` `oom_kill` rises anywhere in the run, or any tenant container reads `OOMKilled` | the cell fails and the **session stops** (the host state is no longer known) |
| S4 | **Swap** | swap in use or `pswpout` rises. The host has **no swap device** (2.2), so S4 cannot fire here; memory exhaustion shows as S1 or S3. Reported as such, not as "no swap observed" | as S1 |
| S5 | **Restart** | any tenant container restarted, exited or changed `StartedAt` | the cell fails and the session stops |
| S6 | **Disk** | root filesystem free `< 512 MiB` after a run (`df`) | the cell fails and the session stops (host protection); disk is then the binding resource of that mode |
| S7 | **Tenant start** | `tenant-up` of tenant N fails or is not ready within 300 s (all six services running, healthy where a healthcheck exists, `/status` players 0, connections 0, advancing tick) | N is the first failing N of every active mode, binding "tenant-start" with the cause from the evidence; the session stops |

A stop-rule run ends its cell at once: the remaining repeats are NOT RUN. A cell **passes** only
with three valid runs and no stop rule.

Operational stops (the remaining cells are NOT RUN with the reason, never skipped silently): a smoke
run that does not join, seal and verify 5/5 players; a second INVALID run in the same cell (in a
loaded cell, two consecutive INVALID runs caused by the generator rule end only the loaded series
and the record says the loaded max is a **lower bound**, not a bracket); the deploy hold lost or held
by another task for 30 min; a `cd.yml` run active for 30 min; the timed phase reaching **4 hours**;
N reaching 20 (`dens-20`, the planned id range).

### 3.5 Validity (read before any value)

A run is **INVALID**, excluded from every aggregate and listed with its reason, when:

- a tenant under test did not start clean (`ready.json`: players 0, connections 0, advancing tick);
- any running container on the host is not one of the six services of a tenant under test;
- in a loaded run, any tenant's loadtest is missing its `result.json`, or any player failed to join
  or dropped, or did not complete the sealed handshake with a verified binding, or the received
  ratio is above 1.05;
- fewer than 50 one-second samples inside the window for any tenant's tick histogram or for the
  host memory series; vmstat missing on either host; container facts missing;
- server host steal median above 10%;
- the **generator** exceeded 70% busy (`us+sy` median of 2 vCPU) or 10% steal median (the
  generator rule, as G1);
- the shared VM's container list changed during the run, or a `cd.yml` run was active;
- `chronyc tracking` offset above 0.2 s or not synchronised on either host.

S1, S3, S5 and S6 are read from an INVALID run too, because their evidence (kernel counters,
container state, `df`) does not depend on what made the run invalid; S2 is read from valid runs
only. An INVALID run is repeated once with the next free `k`, run immediately. DEGRADED loadtest
verdicts are results, not exclusions.

**Zeros that cannot move here.** `oom_kill` is a kernel counter; no positive control is planned (it
would mean killing a container on purpose), so "0" is reported as "no OOM kill counted". S4 cannot
fire without swap. Overruns: the counter was proven live at 100+ players on the same code path (I1),
not on this host.

### 3.6 Instruments

| Quantity | Instrument |
|---|---|
| Host memory, headroom, swap, OOM | `host-sampler.py` 1 Hz: `/proc/meminfo` (MemTotal, MemAvailable, MemFree, Cached, Shmem, SwapTotal, SwapFree), `/proc/vmstat` (`oom_kill`, `pswpin`, `pswpout`), `load1`; `dmesg` OOM lines after every run |
| Host CPU, steal | `vmstat -t 1` on both hosts (`us+sy`, `st`) |
| Per container CPU and memory | `docker stats --no-stream` in a loop (about every 2 s) for every container |
| Memory outside `docker stats` | `ps` RSS summed by command (`dockerd`, `containerd`, `containerd-shim-runc-v2`, `docker-proxy`, ...) before and after every run |
| Tick p50 / p99 / mean, overruns, achieved Hz | per tenant, `gameserver_tick_duration_seconds` histogram and `gameserver_tick_overruns_total` from `127.0.0.1:<metrics>` at 1 Hz, bucket-differenced over the tenant's window; `/status` `achieved_tick_hz`. p50/p99 are interpolated inside a bucket (edges 0.5, 1, 2.5, 5, 10, 25 ms ...); the 8.33 ms limit sits inside the 5-10 ms bucket |
| Join, seal, received ratio, downstream | loadtest `result.json` per tenant |
| Gateway / Nakama latency | `latency-probe.py` (2.3) |
| Disk | `df -Pm /` before and after every run; `du` of `/var/lib/docker/{volumes,containers,overlay2}` after |
| Sampler cost | `sampler-cpu.txt` (user+system seconds of `host-sampler.py` per run) |
| Generator context | container list before and after, runner state, runner-service cgroup CPU every 5 s, chrony |
| Tenant start | `tenants/<id>/`: provision and start output (dry run and apply), start-to-ready seconds, compose state, MemAvailable and disk before and after |

### 3.7 Control arm

**Idle host, shared layer only, same session:** the host with Docker running and no tenant (N=0),
samplers and probes as in an idle run. Three runs `c0-r1..r3` before the first tenant, and three runs
`c0post-r1..r3` after every test tenant has been torn down and a **180 s quiet gap**. Expected (3.3):
MemAvailable 3 250 (3 100-3 400), busy 2% (1-5), steal <= 1, `load1` < 0.3. The c0 median is the N=0
point of every footprint fit (3.10 rule 4) and the base of the memory budget.

**Drift and leak check.** `c0post` against `c0`: MemAvailable within 150 MiB (images and page cache
can differ), busy within 2 points, steal within 1 point. A larger MemAvailable loss after teardown is
reported as memory the tenants left on the host (with `rss-by-comm` and `docker system` facts) before
any cell is read.

### 3.8 Design: cells, order, run ids, procedure, evidence

Run ids, prefix `dens-20261217-`:

| Run id | What |
|---|---|
| `c0-r1`, `c0-r2`, `c0-r3` | control, before any tenant |
| `smoke-n01` | after `dens-01` is up: 5 players, 15 s, must join, seal and verify 5/5 (not analysed) |
| `nNN-idle-rK` | N tenants up, no players, 60 s window, K = 1..3 (next free K for a repeat) |
| `nNN-p025-rK` | N tenants up, 25 players on every tenant at once, 60 s window |
| `c0post-r1..r3` | control after teardown and the quiet gap |

Order: `c0-r1..r3`; up `dens-01`; smoke; then for N = 1, 2, 3, ...: (N > 1) up `dens-NN`, wait 60 s,
`nNN-idle-r1..r3`, then `nNN-p025-r1..r3` while the loaded series is active. A loaded fail (S1, S2,
S4) ends the loaded series and N keeps rising with idle cells only; an idle fail ends both. After the
last cell: teardown, 180 s, `c0post-r1..r3`. Ascending N with no rotation: the cells are not
comparisons of arms but a sweep, and each new tenant is added to a running host as a sold tenant would
be. Consequence stated now: an idle cell at N >= 2 follows the loaded runs of N - 1, so idle memory is
"warm idle" (caches the earlier load left), which is the state of a host whose tenants have served
players.

Per run: `run-start` (container set and clean-start check, samplers), 10 s, the generator (idle:
70 s of samplers and probes, window = start + 5 s to + 65 s; loaded: N loadtests, window per tenant
= started + ramp + warmup to + 60 s, as I1 and G1), `run-stop` (after-facts), pull and mask, then
`analyze.load_run` decides INVALID and the stop rules before the next run.

Per tenant start (`server-arm.sh tenant-up`): `tenant.sh provision <id>` (dry run), `provision <id>
--apply`, `start <id>` (dry run), `start <id> --apply`, wait for ready, record. The game server's
`/status` must read `sealed_required` true and `sim_critical_hz` 60, else the session stops (shape
check). Its two generator secrets go from the host to a mode-0600 file on the VM through the
controller's memory only.

Expected duration: about 15 min per N with both modes, 7 min per idle-only N; N=1..10 plus idle
N=11-12 plus controls, teardown and post controls is about 3 h, inside the 4 h stop. If the cap is
hit first, the max N of each unfinished mode is a lower bound.

Evidence: `backend/loadtest/results/2026-12-17-density-<shortsha>/` with `server/<run>/`,
`generator/<run>/`, `tenants/<id>/`, `teardown/`, `session/` (instance times, setup, artifacts and
image transfers, holds, SG rules, run log, audit) and `cleanup/`. Append-only: INVALID runs stay.

### 3.9 Cleanup (mandatory, in `run-session.py`'s `finally`)

1. **Every test tenant is removed**: `stop --apply`, `deprovision --apply`, `purge --waiver
   density-20261217-test-tenant --apply`, newest first; `teardown/verify.txt` lists `dens-*`
   containers, volumes, networks and registry rows and must be empty.
2. Dedicated host: images this session added are removed (the list taken at setup decides), apt
   timers and `unattended-upgrades` started again, the session directory removed. A switch to
   Docker's official packages (F3) stays and is recorded.
3. Shared VM: the tenant env files shredded, `/home/ubuntu/density` removed.
4. SG rules of this session revoked and verified absent (and the SSH rule, if one was added).
5. Deploy hold: ours removed, another task's never touched.
6. Runners: only units recorded in `runner-paused.json` are started again; the record states whether
   any runner was paused and restarted, and by whom if it was not this session (G1 A/B 4.3).
7. **The dedicated host is stopped** and `describe-instances` reads `stopped`.
8. Workstation: the saved image files removed. `audit` over the results directory.

The results section states, with timestamps: tenants purged, instance stopped, SG rules revoked, hold
cleared, runners restarted or "no runner paused".

### 3.10 Analysis rules (fixed now)

1. **Max tenants per host, per mode** = the largest N such that every cell 1..N of that mode passed
   (3.4). The **first failing N** is the cell that failed; it is a bracket only when it is max + 1.
   If no cell failed, the max is a lower bound and the stop that ended the series is named.
2. A loaded result needs **three valid runs per cell**; no cell is interpolated or extrapolated, and
   a single failing run fails its cell (conservative).
3. **Binding resource** = the stop rule of the failing cell. When one run carries several, the order
   is OOM, restart, memory, swap, tick, disk, tenant start, and all are listed. Generator-bound or
   time-capped series name no binding resource.
4. **Per-tenant fixed footprint**, per mode: the least-squares slope of the MemAvailable median per
   run against N over the valid runs (the c0 runs at N=0 included), and of host busy median against
   N. Beside it, the median per tenant of the `docker stats` sum of its six services; the difference
   is the memory outside `docker stats`, attributed from `rss-by-comm`. Disk per tenant from `df`
   before and after `tenant-up`.
5. **Other host sizes, ESTIMATE only.** `analyze.estimate_shapes`: tenants by memory on a host of G
   GiB = floor((G x 1024 x r - B - 0.10 x G x 1024 x r) / f), with r = MemTotal / 4096 of this host,
   B = MemTotal - MemAvailable at c0, f = the loaded per-tenant slope; quoted for 4, 8, 16 and 32 GiB
   and labelled "ESTIMATE (linear), not measured". It assumes B and f carry over and ignores CPU
   unless S2 bound here, in which case the CPU estimate is the host busy at the last loaded pass
   scaled by vCPU, also labelled. A host that also runs the platform's monitoring stack: subtract
   524 MiB (G6 5.4) from the budget, labelled the same way.
6. **The pricing assumption**: the measured loaded max against 2, with its binding resource and run
   ids. No price, no cost.
7. Every figure carries its run ids. A prediction that missed is marked in the results, not edited in
   3.2-3.3.

### 3.11 What this run cannot conclude, decided in advance

- **One host type and size.** `c7i-flex.large`, 2 vCPU, 3.8 GiB. Other sizes are estimates (rule 5).
  A flex instance's sustained-CPU behaviour over days is not observed in a 3-4 h session.
- **Synthetic load, one cell per tenant, all tenants alike.** 25 bots that never attack; no login
  through Nakama, no gateway auth under load, no real combat, no uneven tenants (one busy, many idle)
  and no tenant growing over days (Postgres size, logs without a size limit).
- **Steady state, not bursts.** CPU limits sum to 5 vCPU per tenant on a 2 vCPU host; a tenant may
  burst beyond its steady share, and this run does not measure what happens when several do. Memory
  limits overcommit from N=2: a density that passes here is not protected by the limits.
- **No platform monitoring or tenant-watch** on the host (2.1): their cost is an estimate (rule 5).
- **Not an isolation verdict.** Latency of one tenant while another is stressed is J1's question.
- **Images of the shared dev stack**, not a pinned release image; the build is recorded, not chosen.
- **Max tick is a bucket bound**; the 8.33 ms limit is an ASSUMPTION.

## 4. Session facts and outcome

**BLOCKED before the first timed run. No density was measured.** The committed image precondition
check failed on a missing metadata field in the Postgres image. The session stopped at that point,
as required by 2.5; it did not substitute an image, change the stack, bypass the check or resume the
sweep. Sections 1-3 and the registered driver scripts remain unchanged.

The pre-registration commit is `9ba863a90909f0fe0b692f7b147db8de0c80d237`, also the session HEAD.
Evidence is in [`../../loadtest/results/2026-12-17-density-9ba863a/`](../../loadtest/results/2026-12-17-density-9ba863a/).
The record's date is local (Asia/Bangkok); the timestamps below are UTC on 2026-12-16.

| Event | UTC | Evidence under the results directory |
|---|---|---|
| Read-only preflight | 20:25:19-20:25:30 | `session/preflight-*`: dedicated host stopped, shared VM running, both holds absent, no active CD run |
| Registered driver started | 20:25:55 | `session/timed-driver-state.json` |
| Shared-VM hold taken / cleared | 20:26:03 / 20:27:00 | `session/hold-taken-202603.txt`, `session/hold-cleared-202700.txt` |
| Dedicated-host start requested / running / status checks OK | 20:27:02 / 20:27:21 / 20:29:09 | `session/instance-times.json` |
| Host setup | 20:29:15-20:29:25 | `session/run-log.ndjson`, `session/server-setup.txt` |
| Precondition failed; cleanup started | 20:30:03 | `session/abort-traceback.txt`, `cleanup/cleanup.txt` |
| First cleanup stop requested / instance verified stopped | 20:30:17 / 20:30:51 | `session/instance-times.json`, `cleanup/verify.json` |

Generator: built on the workstation from the pre-registration commit, Go 1.27.0, Linux/amd64,
CGO disabled; exact build details and binary SHA-256 are in `session/generator-build.txt`.
The shared stack's game-server and gateway images both have revision
`0cc600286d1d88340589077d4d04967736d3b2b3`. Their saved artifacts and the Nakama plugin are identified
in `session/artifacts.json`; both transferred layer lists matched (`session/image-transfers.json`).
No shared-VM service or container was restarted, and this session paused no runner.

## 5. Failed precondition and validity

`server-arm.sh images-check` uses this template for each of the five images:

```
id={{.Id}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} size={{.Size}}
```

For `postgres:16.4-alpine`, Docker returned `map has no entry for key "Labels"` while evaluating
`.Config.Labels`. The script then printed `MISSING postgres:16.4-alpine` and exited 4. The controller
raised from `cmd_server_setup`, and `run-session.py` recorded an aborted outcome and exited 1 after
cleanup. The failure is in the precondition instrument; it does not establish that the image is
absent or that any resource limit was reached. The later cleanup-only inspection records image
presence separately in `cleanup/recovery-r2/image-presence.json`: all five expected images existed;
Postgres and Redis both lacked `Config.Labels`. The printed `MISSING` was therefore misleading.

F3's complete image gate and F4's post-image disk gate were not passed. No control, smoke, tenant
provision command or timed cell was reached. There is no valid run, invalid run, failing density
cell or measured binding resource. No control drift check or footprint fit is available.

**Empty-analysis caveat:** the unchanged analyzer emitted `max_n: 0` for both modes in `summary.json`
and "max tenants per host 0" in `analysis.md` despite having an empty run list. Those are its initial
accumulator values, **not measured density, not a failed N=1, and not a density lower bound**. The
interpretation in this record and the results README is authoritative: both maxima are NOT_MEASURED.

## 6. Run index and cell results

| Planned run ids (prefix `dens-20261217-`) | Executed | Valid / invalid | Result |
|---|---:|---|---|
| `c0-r1..r3` | 0 / 3 | n/a | NOT_RUN: setup image gate failed |
| `smoke-n01` | 0 / 1 | n/a | NOT_RUN: no tenant provisioned |
| `n01-idle-r1..r3`, then N=2..20 as the stop rules allow | 0 | n/a | NOT_RUN: setup image gate failed |
| `n01-p025-r1..r3`, then N=2..20 as the stop rules allow | 0 | n/a | NOT_RUN: setup image gate failed |
| `c0post-r1..r3` after teardown and quiet gap | 0 / 3 | n/a | NOT_RUN: the timed phase was never entered |

There are **0 executed timed runs, 0 executed smoke runs, 0 measured cells and 0 provisioned test
tenants**. These are execution counts from the phase log, not zero resource readings. No run id
was issued to either host, so no per-run server or generator directory exists. Teardown still ran
and listed zero test containers, volumes, networks and registry rows (`teardown/verify.txt`).

## 7. Expected versus measured; sizing analysis

| Claim / object | Expected in sections 2-3 | Measured | Evidence and validity |
|---|---|---|---|
| Maximum idle Starter stacks on this host | 11 (7-16), memory binding | NOT_MEASURED | No N=1 cell or control; setup blocked |
| Maximum loaded Starter stacks, 25 sealed bots each | 9 (6-14), memory binding | NOT_MEASURED | No loaded cell or control; setup blocked |
| Binding resource, idle / loaded | Memory; disk runner-up idle, tick runner-up loaded | NOT_MEASURED | Metadata-template failure is an operational blocker, not a density resource bound |
| Fixed memory / host CPU per tenant | 260 / 300 MiB idle / loaded; slopes from 3.2 | NOT_MEASURED | No samples or distinct N values; no `docker stats` or host fit |
| Gateway / Nakama path latency | Gateway median 2 ms; Nakama median 3 ms | NOT_MEASURED | No probes executed |
| Two tenants per host assumption | Expected to pass both modes | UNTESTED | Neither supports nor contradicts the assumption; no measured margin |
| Nominal 4 GiB host and larger shapes | Linear estimate using measured baseline and loaded slope (3.10 rule 5) | NOT_ESTIMATED | Neither input was measured; no numerical projection is justified |

The host remained the registered `c7i-flex.large`; it was not resized and no volume was changed.
This session provides no measured tenant count for the 4 GiB class and no evidence about bigger
tenant shapes. A later 4/8/16/32 GiB projection must be labelled **ESTIMATE (linear), not measured**
and use a successful session's baseline and loaded slope, including the separately stated monitoring
allowance. The pre-run expectations above remain predictions, not sizing recommendations.

## 8. Deviations and limitations

- No registered script or section 1-3 was edited, and no setup gate was bypassed. The failed
  precondition ended the session before the timed phase.
- The automatic host cleanup returned exit 1. Its evidence is retained in `cleanup/cleanup.txt`;
  the controller continued the remaining cleanup steps, stopped the instance and ran the analyzer.
  That first cleanup report alone therefore does not prove all host housekeeping completed.
- A separate `cleanup-recovery.py` was added after the abort and syntax checked before execution.
  It performs a cleanup-only restart, captures the saved image inventory and image-presence facts,
  preserves pre-existing images, resumes apt services, removes the session directory and stops the
  instance again in `finally`. It executes no control, tenant command or load. Its timestamps and
  outcomes are retained in `cleanup/recovery/report.json` and `cleanup/recovery-r2/report.json`.
  Created at 20:32:20 UTC, the first recovery ran 20:32:47-20:35:43. Its inventory guard found the
  imported images had moved two pre-existing `:dev` tags; it preserved the images and stopped the
  instance without proceeding. At 20:36:39 the helper was amended to restore the exact saved image
  IDs and remove only the imported IDs. The second recovery ran 20:36:41-20:39:34 and completed.
  These are cleanup deviations after the aborted measurement, not additional measurement attempts.
- Factory's installed plugin reported 1.9.2 while its source reported 1.11.0 (STALE). The executed
  measurement scripts were the committed repository drivers, not scripts from either plugin copy.
- All limits in 3.11 remain. With no measured run, no conclusion about density, isolation, tick
  behaviour, sustained load, per-tenant footprint or gateway/Nakama performance follows.

## 9. Final cleanup state

**Cleanup complete after the disclosed recovery; dedicated instance STOPPED.** Evidence in the
original cleanup report is retained, including its host-housekeeping failure. Final evidence is
`cleanup/recovery-r2/report.json`, `cleanup/recovery-r2/housekeeping.txt`, and
`cleanup/final-verify.json`; the last file comes from fresh read-only EC2, SG and shared-VM checks.

| Item | Final state | Evidence / UTC timestamp |
|---|---|---|
| Test tenants | 0 provisioned; none to deprovision or purge. Teardown ran and verified 0 containers, 0 volumes, 0 networks, 0 registry rows | `teardown/verify.txt`, `teardown/exit.txt` (exit 0); repeated container/volume/network check in recovery housekeeping |
| Dedicated-host images | 2 original `:dev` tags restored to their saved image IDs; 2 imported image IDs removed; complete tag/ID inventory matches the pre-session baseline | `cleanup/recovery-r2/restored-tags.json`, `image-remove-id-*.txt`, `images-before-session.txt`, `images-after-recovery.txt`, `report.json` |
| Apt services | `apt-daily.timer`, `apt-daily-upgrade.timer`, `unattended-upgrades` all active before final stop | `cleanup/recovery-r2/housekeeping.txt`, 20:38:57 |
| Dedicated-host session directory | `/home/ubuntu/density` removed; absence checked | Same housekeeping evidence, 20:38:57 |
| Shared-VM session directory / generator env files | Session directory removed and absence checked again; no tenant env file was ever created | Original cleanup and `cleanup/final-shared-vm.txt` |
| Temporary SG ingress | No measurement or SSH rule was added: `net_open` was never reached and existing SSH ingress worked. No session rule needed revocation; 0 matching rules remain | `cleanup/final-verify.json`; original cleanup says no open session rule and no session SSH rule |
| Deploy holds | This session's setup hold cleared at 20:27:00; both hold files absent at final verification | `session/hold-cleared-202700.txt`, `cleanup/final-verify.json` |
| Runners | **No runner paused by this session; none required restart.** The pre-existing offline `cuvara-vm-2` stayed offline; it was not taken over | `session/preflight-runners.txt`, `cleanup/runner-resume.txt`, `cleanup/final-verify.json` |
| Workstation saved image artifacts | Removed; absence checked | Original cleanup and `cleanup/final-verify.json` |
| Dedicated instance | `i-06c39713c4bc8202d` **stopped**, confirmed by `describe-instances` after final stop | `cleanup/recovery-r2/report.json`, 20:39:34; fresh check in `cleanup/final-verify.json` |
| Shared VM | Still running | `cleanup/final-verify.json` |

The first automatic host cleanup had **0 new tag names** to remove: its before/after inventories
had the same 11 tag names, although two pointed to different image IDs. Consequently the empty
`comm ... | grep -v '<none>' | while ...` pipeline returned 1 under `pipefail`, exiting before apt
service restart and directory removal. The recovery restores tag identities as well as tag names;
it does not run the registered cleanup's broad image prune. No pre-existing image was removed.

## 10. Checks and follow-ups

No test suite was run: this implementation dispatch permits only syntax checks for edited files;
the separate verify session owns test execution. The added cleanup helper was syntax checked
before each execution. Final evidence-format checks, pre-registration preservation and the
controller's secret/address audit are indexed in the results directory's `session/worker-report.md`.
The audit must show zero findings before these files are committed by the task lead.

The following remain for the task lead; they were not worked around in a live density run:

1. Make the image precondition handle an absent `Config.Labels` field while still checking image
   existence and the revision labels of the two first-party images. All five images were present;
   the missing metadata field stopped this run.
2. Make the registered cleanup handle an empty added-image list and restore overwritten baseline
   tags. Keep image removal restricted to session imports; retain the failed cleanup evidence.
3. Make the analyzer report NOT_MEASURED when no runs exist, rather than displaying a zero maximum.
4. Run a fresh authorized density session after those fixes and their required verification. This
   session does not supply the requested N=1.. sweep, 3-repeat cells, footprint, density bracket,
   binding resource or larger-shape estimate. The two-per-host assumption remains unmeasured.

No commit, stage, stash, branch switch, merge or push was performed by this worker. Updates to
`TIER-SIZING.md`, `READINESS-REVIEW.md` and `CHANGELOG` belong to the task lead; this subtask edited
only its assigned measurement record/script directory and results directory.

## 11. Amendment before the second session

Date: **2026-12-17**. This amendment fixes the driver after the first session's setup abort;
it authorizes no host action or load. **No timed cell has run under the registered rules.**
Sections **1-3**, including expected values, stop rules, validity and analysis rules, are
unchanged. Sections **1-10** and the first session's raw results are preserved unchanged.

- `image-tools.py` now reads complete Docker image-inspect JSON, records every image's full
  image ID/config digest, and treats missing/null/empty `Config.Labels` as absent metadata.
  A genuinely missing image still fails. Gateway and gameserver still require the revision
  label because they are repo-built images. The current Nakama image is third-party; its
  mounted plugin continues to be identified by the recorded `nakama.so` SHA256. A future
  repo-built plugin image must also be registered as requiring revision metadata.
  `server-arm.sh images-check` delegates to this helper, avoiding the template error that
  falsely reported present Postgres/Redis images as missing.
- `control.py` uploads the helper before setup and wraps each load, pull and retag with an
  import journal. The journal captures changes even when an import command fails. Setup
  saves full baseline image IDs once, preserving the baseline across retries. Registered
  cleanup restores overwritten or missing baseline tags to their saved IDs, removes only
  journaled added tags and non-baseline imported IDs, and verifies the complete inventory.
  It has no added-tag grep pipeline and no broad image prune, so an empty added-tag list
  succeeds and pre-existing dangling images are preserved. These changes incorporate the
  tag-identity and empty-pipeline lessons from `cleanup-recovery.py` into normal cleanup.
- Host cleanup resumes and checks apt services even after an image-cleanup failure, retaining
  the session directory and its inventories/journal on failure. `control.py cleanup` retains
  full host cleanup stdout/stderr in `cleanup/server-cleanup.txt` and continues its remaining
  cleanup steps, including runner resume and the dedicated-instance stop.
- `analyze.py` reports **NOT_MEASURED** in JSON and Markdown maxima when no passing cell or
  recorded stop establishes a density outcome, including empty, invalid-only and incomplete
  evidence. A recorded N=1 stop can still establish a zero outcome. The density, validity and
  stop-rule calculations for measured cells are unchanged; this fixes missing-data reporting.
- Offline regression cases cover unlabelled third-party images, a genuinely missing image,
  required repo-image revisions (including a potential plugin image), empty cleanup, exact
  baseline restoration, import-only removal, failed-import journaling and unmeasured maxima.
  `README.md` documents the helper and cleanup ownership limits. The implementation worker
  runs syntax checks only; `analyze.py --self-test` and `image-tools.py --self-test` remain
  for the separate verify session, as required by the dispatch.

No AWS action, instance start, load, tenant provisioning, runner pause or runner restart was
performed for this amendment. The stopped-instance and unpaused-runner states in section 9
remain the last recorded live observations; this amendment makes no fresh infrastructure claim.

## 12. Second session: facts

Session HEAD: **`c854df93b59f06b3fa4cd5159554831bbf9e7fcf`**, which commits the section 11
amendment and repaired driver. The pre-registration commit remains `9ba863a90909f0fe0b692f7b147db8de0c80d237`.
Second-session evidence is in
[`../../loadtest/results/2026-12-17-density-c854df9/`](../../loadtest/results/2026-12-17-density-c854df9/).
The first session's directory and sections 1-11 are preserved. Dates in this record are local
(Asia/Bangkok); session timestamps are UTC on 2026-12-16.

The registered `run-session.py` was launched after read-only preflight confirmed the dedicated
host stopped, the generator running, both deploy holds absent and no active `cd.yml` run.
The same dedicated `c7i-flex.large` host exposes 3,812.18 MiB RAM, two vCPU and no swap; neither
its type nor its volume was changed. Its image gate passed all five images, including the
unlabelled Postgres and Redis images; the post-image disk reading was **2,805 MiB**, above the
1,536 MiB gate (`session/images-check.txt`, `session/server-facts/host-facts.txt`).

The game-server and gateway images came from the shared dev stack, both at revision
`0cc600286d1d88340589077d4d04967736d3b2b3`; transferred layer fingerprints matched. The mounted
Nakama plugin SHA256 is `55d8aea07b979e755ff4335f1a58a5311946d3c1c99941295dd694ee5c719d1f`.
The generator was built from the original pre-registration commit as registered; its binary
fingerprint and Go build metadata are in `session/generator-build.txt`.

The shared-VM hold was taken for artifact transfer and generator setup, cleared before the
dedicated host started, then taken again for the timed phase. Temporary UDP and TCP ingress
20000-21999 was restricted to **172.31.45.78/32**. Rule IDs, creation time and final revocation
belong to `session/security-rules.json`. This session did not pause any runner.

## 13. Second session: validity and instrument limitations

The committed analyzer's verdict is retained for each run, including excluded generator-bound
attempts. A short smoke is tested only for the registered five-player join/seal/binding
requirement; its 15-second window cannot satisfy the 50-sample measurement criterion and is
excluded from cell aggregates regardless of its printed analyzer verdict.

Three instrument limitations were identified during the session, without editing the driver:

1. **N=0 CPU control includes a fast Docker CLI loop.** `server-arm.sh run-start` loops over
   `docker stats --no-stream` with no sleep. With zero containers this returns immediately:
   `server/dens-20261217-c0-r1/docker-stats.log` starts with timestamps about 14 ms apart, rather
   than the approximately two-second sampling expected in section 3.6. All three initial
   controls report median host busy 58%; the first N=1 idle run reports 5%. This makes the
   registered CPU regression through N=0 an instrument-contaminated fit, not an incremental
   CPU cost per tenant. The host sampler itself used 0.05 CPU-seconds in 95.0 seconds in c0-r1
   (`sampler-cpu.txt`); that does not account for the Docker CLI loop's CPU. The control's
   memory baseline is also sampled while that loop runs; its uncertainty carries into memory
   slopes and projections. No sampler setting was changed during the session.
2. **Received-snapshot ratio is unavailable.** The registered `-gameserver-metrics ''` means
   loadtest has no server-sent snapshot count. Its result omits both
   `client.snapshots_received_ratio` and `client.snapshots_received_ratio_raw` (zero-valued
   fields use `omitempty`; `load/result.go`). `analyze.load_run` reads the absent ratio as
   `None` and its comparison substitutes zero, so the `> 1.05` validity check does not run
   meaningfully. A driver-valid loaded run therefore proves the recorded join/seal/binding,
   host and tick checks, but **does not prove the received-ratio criterion**. Missing ratios
   are never reported as observed zero ratios or as successful delivery-ratio checks. The
   raw result and analyzer verdict are preserved rather than silently repaired in flight.
3. **Latency probes include client TLS-context construction.** Both `gateway()` and `nakama()`
   in `latency-probe.py` start the timer before calling `ctx()`, which calls
   `ssl.create_default_context()` for every connection. Certificate-store/context setup on the
   generator is therefore inside the elapsed reading, along with TCP, TLS and (for Nakama)
   the HTTP response. The results are reported as **probe elapsed time**, not isolated network
   or server-service latency. No separate context-cost arm exists, so its share of the
   difference from the 2/3 ms expectations cannot be quantified or subtracted.

## 14. Second session: density results and binding resource

### 14.1 Loaded bracket

**The committed analyzer's loaded bracket is max N=6, first failing N=7, binding rule S2
(tick).** Every loaded cell N=1..6 has three valid runs and no stop rule. The first N=7
loaded run, **`dens-20261217-n07-p025-r1`**, is valid under the committed analyzer and fires
S2. It ends the loaded cell immediately; N=7 loaded repeats r2/r3 and all later loaded cells
are NOT_RUN by the registered stop rule. The idle series continues separately.

| Tenant in `dens-20261217-n07-p025-r1` | Tick p99 (ms) | Against 8.33 ms / full 16.67 ms |
|---|---:|---|
| `dens-01` | 19.95 | above / above |
| `dens-02` | 6.44 | below / below |
| `dens-03` | 8.94 | above / below |
| `dens-04` | 25.60 | above / above |
| `dens-05` | 13.80 | above / below |
| `dens-06` | 16.16 | above / below |
| `dens-07` | 35.71 | above / above |

Host busy median is **76.5%** of two vCPU, generator busy median **50.0%**, and minimum memory
headroom **43.1%** in that run. The stop is therefore the measured tick rule, not the 10%
memory rule; the run does not isolate scheduling, GC, cgroup throttling or other causes of
the tick excursion. The histogram interpolates within wide buckets (3.6), and the result is
a conservative one-run failure by 3.10, not a repeated stress threshold.

The loaded prediction in 3.2 was **9** (range 6-14), memory binding. The measured bracket
misses that point prediction and its predicted binding resource: **6 / 7 on tick**. It lies
at the low end of the predicted range. This is the fixed synthetic 25-player cell per tenant,
not a players-per-server ceiling, isolation verdict, or a sustained production density.
Section 13's unavailable received-ratio criterion still qualifies every loaded result.

### 14.2 Idle bracket and footprint

**The committed analyzer's idle bracket is max N=9, first failing N=10, binding rule S7
(tenant start).** Idle cells N=1..9 each have three valid repeats. N=10 did not enter a
timed cell: `tenant-up dens-10` completed its dry run and provision, then Docker Compose
failed to create `rpg-t-dens-10_default` with **“all predefined address pools have been fully
subnetted”**. No tenant N=10 container or measurement run exists. The stop is therefore a
Docker network address-pool capacity of the real tenant scripts, not memory, disk, OOM, swap,
restart or tick. It brackets idle N=9 / N=10 under rule 3.10, but it is not evidence that
the tenant stack could consume N=10's service memory.

| Mode | Max / first fail | Valid repeats | Minimum headroom at max | Worst tick p99 (median of repeats) | Free disk minimum at max |
|---|---:|---:|---:|---:|---:|
| Idle | **9 / 10 (tenant-start)** | 3 at each N=1..9 | 34.4% at N=9 | 0.495 ms | 1,649 MiB |
| Loaded | **6 / 7 (tick)** | 3 at each N=1..6; one valid stop run at N=7 | 49.4% at N=6 | 4.34 ms at N=6 | 2,031 MiB |

Run IDs for every cell, excluded attempts, per-tenant values and probe samples are in
`cell-results.md`, `run-index.tsv`, `per-tenant-results.csv` and `session/analysis-details.json`
under the results directory. Across valid idle runs there were **0 tick overruns and 0 kernel
OOM kills**; across valid loaded runs there were **266 tick overruns and 0 kernel OOM kills**.
The first N=7 loaded stop run is retained with its 6 tick stop reasons and 0 OOM kills.

The analyzer's least-squares footprint (including the valid c0 controls) is:

| Quantity | Idle | Loaded | Attribution / limitation |
|---|---:|---:|---|
| MemAvailable drop per tenant | **214.8 MiB** | **221.4 MiB** | slope over valid runs; c0 memory is sampled while the no-sleep Docker-stats loop runs |
| `docker stats` six-service sum | 156.3 MiB | 162.9 MiB | median over tenant windows |
| Outside `docker stats` | 58.5 MiB | 58.5 MiB | slope minus container sum; RSS-by-command records `containerd-shim` and `docker-proxy` growth |
| Host busy per added tenant, registered fit including c0 | 0.89 points | 5.18 points | **Both slopes are instrument-contaminated** by the three c0 CPU controls (section 13); neither is an incremental CPU cost per tenant |
| Host busy per added tenant, N>=1 refit | **4.01 points** | **10.91 points** | **Post-hoc descriptive** fit excluding all three c0 controls; method and run counts below |
| Root disk drop per tenant-up | **94 MiB** | same | median of dens-01..dens-09 before/after; dens-10 had no post-start reading |

The **post-hoc descriptive** CPU refit uses only the committed
`backend/loadtest/results/2026-12-17-density-c854df9/summary.json`, without changing the
registered analysis or raw results. Select `runs` where `valid` is true, `kind` is `cell`,
`n >= 1`, and `mode` is respectively `idle` or `loaded`; use `x = n` and
`y = server_cpu.busy_med`. Fit a free intercept and slope
`b = sum((x - mean(x)) * (y - mean(y))) / sum((x - mean(x))^2)` over individual runs,
without rounding or aggregating repeat medians first. This retains **27 idle runs at N=1..9**
(N=1 r1, r2, r4) and **19 loaded runs at N=1..7**, including the single N=7 tick-stop run.
It excludes the three c0 controls, invalid N=1 idle r3 and smoke. Slopes are
**4.0083333333 idle** and **10.9055829228 loaded** percentage points of two vCPU per tenant,
rounded to 4.01 and 10.91 above. These describe the sampled N>=1 runs; they do not establish
a clean N=0 baseline, causal CPU cost, tick behaviour, sustained density or a capacity ceiling.
The registered memory slopes and their c0 uncertainty remain as reported above.

The loaded memory-only projections are **ESTIMATE (linear), not measured**: approximately 12,
28, 59 and 121 tenants by memory on nominal 4, 8, 16 and 32 GiB hosts, respectively, assuming
the measured baseline and 221.4 MiB loaded slope carry over. Subtracting the separately measured
524 MiB monitoring allowance gives approximately 10, 25, 56 and 118 tenants by memory. These
figures ignore CPU and Docker network-pool limits; the measured loaded result is tick-bound first.

For rule 3.10's CPU estimate, the **same six loaded tenants** at the last pass read median
host busy **66.5%** on two vCPU (`dens-20261217-n06-p025-r1..r3`). Pure proportional scaling
gives 66.5%, 66.5%, 33.3% and 16.6% for the 4/8/16/32 GiB shapes' assumed 2/2/4/8 vCPU.
These are **ESTIMATE (linear), not measured**, for the same six-tenant workload; they do not
predict tick p99 or a higher tenant count. On the nominal 4 GiB host itself, the memory-only
estimate of 12 cannot replace the measured tick-bound loaded maximum of 6. Configuring a
larger Docker address pool or resizing a host was not part of this session.

The raw RSS attribution is visible at N=9 (`server/dens-20261217-n09-idle-r3/rss-by-comm-before.txt`):
54 `containerd-shim` processes sum to 651,864 KiB RSS and 126 `docker-proxy` processes to
582,236 KiB, versus none in c0. `dockerd` rises from 89,864 KiB to 150,144 KiB and `containerd`
from 53,068 KiB to 73,020 KiB relative to c0-r3 after-facts. RSS includes shared pages and cannot
be added to the MemAvailable slope or read as a decomposition of the 58.5 MiB residual.

### 14.3 Pricing assumption and probe results

The measured loaded maximum **6** is above the hosting plan's unmeasured two-tenant assumption,
so this run does not contradict that assumption. It supplies no price or cost. The N=2 loaded
cell has three valid runs (`dens-20261217-n02-p025-r1..r3`); all tenants joined 25 players and
verified 25 sealed bindings in each loaded run. The missing received-ratio field remains the
limitation in section 13.

Probe results are elapsed probe times from the generator, including per-connection TLS context
creation (section 13), not isolated service latency. Across valid runs, all **1,080 idle gateway**,
**2,700 idle Nakama**, **560 loaded gateway** and **1,400 loaded Nakama** samples succeeded with
zero failed probes. Medians ranged 16.4–35.8 ms for idle gateway and 58.3–72.9 ms for idle
Nakama; loaded ranges were 18.4–40.8 ms and 60.3–75.7 ms. The maximum p95s were 40.8 ms idle
gateway, 84.2 ms idle Nakama, 154.0 ms loaded gateway and 151.3 ms loaded Nakama. They are
reported as path-probe evidence only.

### 14.4 Expected versus measured

| Claim / object | Expected in section 3 | Observed, with run evidence |
|---|---|---|
| Idle last pass / first fail | 11 / 12, memory | **9 / 10, tenant-start**; n01..n09 idle r1..r3 (n01 r4 replaces r3); tenant-start-stops.json; point prediction and resource missed |
| Loaded last pass / first fail | 9 / 10, memory | **6 / 7, tick**; n01..n06 loaded r1..r3, n07 loaded r1; point prediction and resource missed |
| Host memory drop per tenant | idle 260, loaded 300 MiB | **214.8 / 221.4 MiB**, 30 idle-fit points and 22 loaded-fit points including c0; within predicted ranges but lower point values |
| Container memory sum per tenant | idle 150, loaded 185 MiB | **156.3 / 162.9 MiB**, median of tenant windows in the same valid runs |
| Memory outside container stats | idle 110, loaded 115 MiB | **58.5 / 58.5 MiB**, arithmetic residual, within predicted range; RSS is supporting attribution only |
| Root disk drop at tenant start | 120 MiB | **94 MiB** median for dens-01..09, within the 70-200 MiB prediction; subsequent WAL/log growth is separate |
| Start-to-ready | 60 s (30-150) | about **14-15 s** for dens-01..09, below the predicted range; dens-10 failed |
| Initial host memory baseline | 3,250 MiB (3,100-3,400) | **3,226.7 MiB** median over c0-r1..r3, within range |
| Initial host busy | 2% (1-5) | **58%** each c0; misses expectation because the instrument has no sleep at N=0 |
| Drift after teardown | memory within 150 MiB, busy within 2 points, steal within 1 point | **NOT_MEASURED**: c0post did not run after teardown failed; no leak/drift claim |
| Gateway / Nakama median | 2 / 3 ms | much higher elapsed probes (14.3); context construction included, no isolated latency comparison |
| Two tenants per host | expected to pass both modes | both cells passed the committed analyzer; received-ratio validity remains unavailable |

## 15. Second session: cleanup and run index

The timed phase ended at N=10 idle tenant start. The committed driver's first teardown stopped
and deprovisioned all ten IDs, but its purge step failed before removing volumes because the
Ubuntu user could not create `/var/backups/rpg-mmo-tenants` for the backup lock. This failure is
retained in `teardown/teardown.txt`, `teardown/verify.txt` and `cleanup/cleanup.txt`; it did not
silently become a successful cleanup.

Cleanup-only recovery then restarted the already stopped instance, uploaded the deploy scripts
from the session commit and reran the **official** purge for `dens-10` through `dens-01` with a
writable session-owned backup root. It verified ownership labels for all 27 named volumes before
purging them. Recovery evidence is `cleanup/purge-recovery/report.json` and `verify.txt`:
all ten purges exited 0, 27 named volumes were removed, the containers/volumes/networks/registry
inventory is empty, the original image inventory matches byte-for-byte, apt services are active,
the session directories are absent and the dedicated instance is **STOPPED** at
`2026-12-16T22:56:20Z` UTC. The shared VM remained running. No runner was paused by this session,
so none required restart; runner snapshots remain in each run and `cleanup/final-shared-vm.txt`.

The first session's `2026-12-17-density-9ba863a/` directory and the pre-registration sections
1-11 are unchanged. The run index is:

| Planned group | Executed | Valid / excluded | Result |
|---|---:|---|---|
| c0-r1..r3 | 3 | 3 / 0 | valid controls; CPU baseline instrument contaminated as section 13 |
| smoke-n01 | 1 | join/seal 5/5; excluded from measurements | registered smoke passed; short-window validity exclusion |
| idle N=1..9 | 28 | 27 / 1 | all cells pass; N=10 tenant-start stop |
| loaded N=1..6 | 18 | 18 / 0 | all cells pass |
| loaded N=7 | 1 | valid stop run | tick stop; loaded series ends |
| idle N=10 | 0 timed runs | n/a | tenant-start failed before run |
| c0post-r1..r3 | 0 | n/a | NOT_RUN after tenant-start stop and cleanup path |

No conclusion follows about a product capacity ceiling, alternate host sizes beyond the labelled
linear estimates, long-lived disk/log growth, network address-pool configuration, snapshot
delivery ratio, real combat, uneven tenant mixes or isolation under neighbour stress.

### 15.1 Cleanup recovery deviation and final state

The automatic driver exited **1** with `aborted: RuntimeError: teardown incomplete`, despite
having finished both density series. `session/timed-driver-state.json` and the original
failed teardown are retained. Since the registered cleanup removed its session checkout and
retired files even after that failure, the recovery could not reuse the old retired envs.
The new `session/recover-purge.py` / `recover-purge.sh` make **explicit recovery markers**
for the ten IDs whose original `deprovision exit=0` lines were checked before the restart.
They do not reconstruct credentials or start containers. Each official purge is dry-run first,
then applied with the original test-data waiver and a session-owned writable backup root.
The ten successful purge receipts are retained under `cleanup/purge-recovery/`.

| Action / final state | UTC / evidence under results |
|---|---|
| Dedicated host start requested / status OK | 20:54:18 / 20:56:10, session/instance-times.json |
| Timed phase / N=10 tenant-start stop | 20:57:32 / 22:48:21, session/timed-start.txt and tenant-start-stops.json |
| Automatic teardown failed (27 named volumes left) | 22:48:56, teardown/exit.txt and verify.txt |
| Both temporary SG rules revoked, verified absent | 22:49:06, session/security-rules.json (remaining_matching 0) |
| This session's deploy hold cleared | 22:49:09, session/hold-cleared-224909.txt |
| First automatic instance stop confirmed | 22:49:44, session/instance-times.json |
| Cleanup-only restart / reachable | 22:52:26 / 22:55:23, cleanup/purge-recovery/report.json |
| 10 official purges, 27 named volumes removed; four inventories empty | 22:55:33-22:55:41, cleanup/purge-recovery/output.txt and verify.txt |
| Original complete image inventory restored and preserved | cleanup/purge-recovery/images-before.txt and images-after.txt equal session/images-before-session.txt |
| All three apt services active; both session directories removed | cleanup/purge-recovery/output.txt and housekeeping.txt |
| Final dedicated instance STOPPED | 22:56:20, cleanup/purge-recovery/report.json |
| No runner paused; none required restart | cleanup/runner-resume.txt, final-verify.json |
| Fresh read-only verification: stopped, 0 session SG rules, no own hold, no session artifacts, shared VM running | 23:01:10, cleanup/final-verify.json |

The later read-only check found another task's `task=status-page` deploy hold. It was left
untouched; the density hold had been cleared before that task took ownership. No runner was
paused or resumed, no shared-VM container was restarted, and no session SG rule remains.

## 16. Second session: checks, deviations and handoff

**Results-directory naming deviation.** The pre-registration specified a directory named after
the pre-registration commit (`9ba863a90909f0fe0b692f7b147db8de0c80d237`, opening banner).
The second session instead used `2026-12-17-density-c854df9/`, named after its amended driver
and session HEAD `c854df93b59f06b3fa4cd5159554831bbf9e7fcf` (section 12), rather than the
pre-registration SHA. The first session remains in `2026-12-17-density-9ba863a/`; neither
directory nor its evidence was renamed or rewritten to match the convention.

No committed measurement driver was edited during the session: **8/8 files are byte-identical
to session HEAD**. The recovery and local result-rendering/verification helpers were added under
the new results directory and are disclosed above. They were syntax checked, not test suites.
No commit, stage, stash, branch switch, merge or push was performed.

Final evidence is `session/evidence-checks.json`, `session/syntax-check.txt` and
`session/worker-report.md`. The format check handles the nine tenant `status.json` captures
as a command trace followed by a JSON object; it does not rewrite those raw files. No fixture,
measurement or stopped counter is presented as a successful zero. OOM is reported as no kernel
kill counted, without a positive control; the host has no swap device. Tick overruns are nonzero
in the loaded series, so that counter was observed to move in this session.

Remaining work belongs to the task lead and separate verify session: audit these conditional
density readings, update the allowed sizing/readiness/changelog documents, and run the planned
tests once. Follow-ups outside this worker's scope are Docker address-pool configuration,
purge backup-root permissions, preserving retired state on teardown failure, pacing N=0 Docker
stats, providing a received-snapshot ratio when remote metrics are disabled, and separating TLS
context construction from latency-probe timing. No rerun was started after the registered stops.
