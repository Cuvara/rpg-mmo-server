# Tier sizing — draft customer tiers from measured cells only (I5)

**Status: DRAFT, 2026-12-14 (G1 rows updated 2026-12-17 from the G1 A/B record and 2026-12-25 from the G1 0.5 vCPU re-run; tenant density rows updated 2026-12-17 from the density record; Standard co-hosted rows updated 2026-12-21 from the Q2 record, result FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading, no passing cell; session 5 of 2026-12-22 added INCONCLUSIVE under the Q2 11.3 rules, still no passing cell; the other-CPU-quota attempt of 2026-12-23 ended INCONCLUSIVE, host busy, no cell run, so those cells stay UNKNOWN; its retry on a dedicated server host the same day ended INCONCLUSIVE with one run per level; the third attempt of 2026-12-24 bracketed 2 vCPU / 512 MiB at 100 / 125 and left 0.5 vCPU INCONCLUSIVE as registered, 75 / 100 only under a post-hoc amendment; brackets per container shape, never a capacity).** Task I5 of the hosting backlog. This document turns the
measurements that exist into a draft tier list. It adds no measurement and runs nothing.

**What this document is not.**

- **It is not a CCU ceiling (ADR-7).** The per-server player ceiling is UNKNOWN. A "last
  passing level" below bounds one container shape under synthetic bots. It is never a capacity.
- **It has no prices.** Pricing is a later owner decision.
- **It changes no gate.** Gate values and status stay in `READINESS-GATES.md`; this file only
  reads them.

**Rules of this file.**

1. Every number cites a run id, or a document section that cites one, in a form you can grep.
2. A cell that no run measured says `UNKNOWN` and names the run that would close it.
3. Sums of configured limits are arithmetic on cited config. They are labelled **configured**,
   never **measured**.
4. Units follow the sources. loadtest prints KiB/s; the G2 gate is written KB/s
   (1 KiB/s = 1.024 KB/s). Both are given where a verdict is near the gate.

Sources (all in this repository):

| Short name | Path |
|---|---|
| I1 | `backend/docs/measurements/2026-12-10-load-i1.md` (raw: `backend/loadtest/results/2026-12-10-develop-7f3ded9-load-i1/`) |
| G1 A/B | `backend/docs/measurements/2026-12-16-g1-ab.md` (raw: `backend/loadtest/results/2026-12-16-g1-ab-0bce2f3/`): A/B of three images on a dedicated server host, 2026-12-16 |
| G1 CPU shapes | `backend/docs/measurements/2026-12-23-g1-cpu-shapes.md` (raw: `backend/loadtest/results/2026-12-23-g1-cpu-shapes-95ea3b8/`): 0.5 and 2 vCPU container shapes on the shared test VM, 2026-12-23. **INCONCLUSIVE, host busy; no cell ran** (sections 5-6) |
| G1 CPU shapes retry | `backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md` (raw: `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`): 0.5 and 2 vCPU container shapes, server on the dedicated `c7i-flex.large` (reversal arm), generator on the shared test VM, 2026-12-23. **INCONCLUSIVE: one run per level, 15 base slots NOT RUN by the time stop rule** (sections 5-6) |
| G1 CPU shapes third attempt | `backend/docs/measurements/2026-12-25-g1-cpu-shapes-r3.md` (raw: `backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/`): 0.5 and 2 vCPU container shapes with a 1-vCPU anchor, server on the dedicated `c7i-flex.large`, generator on the shared test VM, run on 2026-12-24 UTC. **30 runs, 28 valid; 2 vCPU bracketed 100 / 125 at 8.33 ms; 0.5 vCPU INCONCLUSIVE as registered, 75 / 100 only under the post-hoc Amendment A1** (sections 5.4-5.5) |
| G1 0.5 vCPU re-run | `backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md` (raw: `backend/loadtest/results/2026-12-25-g1-half-cpu-r4/7d6fedb/`): 0.5 vCPU / 256 MiB with a 1-vCPU anchor, server on the dedicated `c7i-flex.large`, generator on the shared test VM in an owner-granted quiet window, 2026-12-25. **17 runs, 17 valid; 0.5 vCPU bracketed as registered, last pass 75 / first fail 100 at both thresholds** (sections 5.4-5.5) |
| G6 Nakama login round 2 | `backend/docs/measurements/2026-12-25-g6-nakama-login-r2.md` (raw: `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/`): `-auth nakama` against a pre-signed control on a throwaway tenant, 2026-12-24 UTC. **RESULT; first valid 100-player pair; round-2 100-player control INVALID** (sections 5, 8) |
| Density | `backend/docs/measurements/2026-12-17-tenant-density.md` (raw: `backend/loadtest/results/2026-12-17-density-c854df9/`, second session, sections 12-16; the first session `2026-12-17-density-9ba863a/` was BLOCKED before any timed run, sections 4-10): Starter tenant stacks provisioned by the real tenant scripts on a dedicated host, 2026-12-16 UTC |
| Q2 | `backend/docs/measurements/2026-12-21-q2-cohost-load.md` (raw: `backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-2/`, section 10; sessions 1-3 measured nothing and their run ids are void): one throwaway Standard tenant (two map-server containers, one stack) on the shared `m7i-flex.large` test VM, 25 + 25 sealed bots, 2026-12-21. **Verdict FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading** (section 10 and 3.2). **Session 5 (2026-12-22, raw `backend/loadtest/results/2026-12-22-q2co-d5c2300/session5-1/`, section 13; four earlier attempts stopped on helper or SSH defects before any timed run): INCONCLUSIVE under 11.3** (`q2co-20261222-s5-*`) |
| D1 | `backend/docs/measurements/2026-12-09-load-d1.md` |
| I2 | `backend/docs/measurements/2026-12-09-bandwidth-i2.md` |
| I3 | `backend/docs/measurements/2026-12-09-soak-i3.md` |
| I4 | `backend/docs/measurements/2026-12-09-churn-i4.md` |
| Gates | `backend/docs/READINESS-GATES.md` |
| ADR-7 | `backend/docs/ARCHITECTURE-DECISIONS.md`, section "ADR-7" |
| Compose | `backend/deploy/docker-compose.yml`, `backend/deploy/docker-compose.override.yml` |
| Env rows | `backend/deploy/environments.tsv` |
| Isolation | `backend/deploy/docs/TENANT-ISOLATION.md` |

---

## 1. Unit of sale

The unit of sale is one **map-server container** (1.1). It runs inside a **tenant stack**:
one compose project (see `environments.tsv`: one row per stack, one `compose_project` and one
`name_prefix` per row). Each stack carries one set of **shared services** (gateway, Nakama,
two Postgres, Redis; 1.2) that serves every map-server container of that stack. A tier in
section 4 is a number of map-server containers, not a number of stacks. The shared services
are a fixed cost per stack and do not multiply with the map-server count.

### 1.1 The map-server container

| Property | Value | Source |
|---|---|---|
| Service | `gameserver-dotnet` (container `${COMPOSE_NAME_PREFIX}-gameserver`), profile `realtime` | `docker-compose.yml:584`, `:600` |
| CPU limit | `GAMESERVER_CPU_LIMIT`, default **1.0** vCPU (CFS quota, 100 ms periods) | `docker-compose.yml:592`; `docker-compose.override.yml:53` |
| Memory limit | `GAMESERVER_MEM_LIMIT`, default **256M** | `docker-compose.yml:593`; `docker-compose.override.yml:54` |
| Process cap | `pids: 256` | `docker-compose.yml` (service block at `:584`) |
| Admission | `GAMESERVER_CAPACITY` 100 (policy limit, not a measured headroom) | I1 §2 ("Server config"); `deploy/CLAUDE.md` section 8 "Sizing notes" |
| Maps | One live server per `map_id` (ADR-2). A second map is a second container | `docker-compose.override.yml:68` (`gameserver-dotnet-map02`, limits `:76-:77`) |

The I1 run used exactly these limits: `NanoCpus=1000000000` and 256 MiB (I1 §2 "Container
limits"). Every per-container cell in section 2 is for this shape.

### 1.2 Shared services of one tenant stack (one set per stack, not per container)

Limits are the compose defaults (`*_CPU_LIMIT` / `*_MEM_LIMIT`). Overrides come from a tenant
or stack `.env`; `.env.example:459-505` repeats the same defaults.

| Service | Profile | CPU limit | Memory limit | Source line (`docker-compose.yml`) |
|---|---|---|---|---|
| `postgres` (meta, owned by Nakama) | default | 1.0 | 512M | `:77-:78` |
| `postgres-game` (game state) | default | 1.0 | 512M | `:114-:115` |
| `postgres-game-roles` (one-shot init) | default | 0.25 | 128M | `:145-:146` |
| `nakama` | default | 1.0 | 1G | `:253-:254` |
| `redis` | default | 0.5 | 256M | `:389-:390` |
| `gateway` | `realtime` | 0.5 | 128M | `:461-:462`; override `docker-compose.override.yml:43-:44` |
| `gameserver-dotnet` (the map server) | `realtime` | 1.0 | 256M | `:592-:593` |
| `gameserver-dotnet-map02` (second map, optional) | `realtime` | 1.0 | 256M | `docker-compose.override.yml:76-:77` |
| `minio`, `minio-buckets` | `storage` | 1.0 + 0.25 | 1G + 256M | `:179-:180`, `:207-:208` |
| `lgtm` | `monitoring` | 1.0 | 2G | `:932-:933` |
| `alertmanager` | `monitoring` | 0.25 | 128M | `:999-:1000` |
| `redis-exporter` | `monitoring` | 0.25 | 64M | `:1031-:1032` |
| `postgres-exporter-meta`, `postgres-exporter-game` | `monitoring` | 0.25 each | 64M each | `:1045-:1046`, `:1060-:1061` |
| `node-exporter` | `monitoring` | 0.25 | 64M | `:1088-:1089` |
| `docker-socket-proxy` | `monitoring` | 0.25 | 64M | `:1126-:1127` |
| `alloy` | `monitoring` | 0.3 | 256M | `:1179-:1180` |

### 1.3 Sum of configured limits (configured, not measured)

| Group | Members | CPU (sum of limits) | Memory (sum of limits) |
|---|---|---|---|
| Core stack with one map server | postgres, postgres-game, nakama, redis, gateway, gameserver-dotnet | **5.0** | **2688M** (512+512+1024+256+128+256) |
| plus the one-shot roles init | postgres-game-roles | +0.25 | +128M |
| plus a second map server | gameserver-dotnet-map02 | +1.0 | +256M |
| Monitoring profile | lgtm, alertmanager, 3 exporters, node-exporter, docker-socket-proxy, alloy | 2.8 | 2752M (2048+128+64x5+256) |
| Storage profile | minio, minio-buckets | 1.25 | 1280M |

Reading this table:

- The core stack's CPU limits sum to **5.0 vCPU**. The only measured host has **2 vCPU**
  (section 3). Limits are quotas, not reservations (`TENANT-ISOLATION.md`, known gap "CPU
  limits are quotas, not reservations"). So the sum says what the stack may ask for, not what
  it needs. It cannot be used to pack stacks onto a VM.
- Memory limits can also sum above host RAM (`TENANT-ISOLATION.md`, known gap "Memory
  overcommit"). The harness does not check the sum.

### 1.4 Measured footprint (only where a run recorded it)

| Component | Measured footprint | Run id / section | Conditions |
|---|---|---|---|
| Map-server container, idle | CPU median 0.90 / 0.95% of the 1-vCPU quota; memory 17.2-27.8 MiB and 17.5-27.6 MiB | `i1-20261210-c0-idle-r1`, `i1-20261210-c0-idle-r2` (I1 §5.1); D1: 0.9% / 17.6 MiB, `d1-20261209-c0-idle` (D1 §5.1) | 0 players, 6 entities |
| Map-server container, loaded: working set (loadtest scrape) / `docker stats` max | **76 / 53 MiB at 25**, 84 / 60 at 50, 105 / 82 at 100, 111 / 90 at 125, 142 / 119 at 150, 162 / 140 at 200 | `i1-20261210-p025-r1..r3` ... `i1-20261210-p200-r1..r3` (I1 §5.2) | sealed, 300 enemies, never OOM-killed (I1 §4) |
| Map-server container, loaded: CPU median / max (% of quota) | 7.6 / 17.2 at 25; 14.6 / 35.7 at 50; 33.8 / 71.4 at 100; 45.9 / 87.6 at 125; 62.6 / 98.4 at 150; 94.7 / 99.9 at 200 | I1 §5.2 (same run ids) | |
| Map-server container, 1 h at 10 bots | CPU median / max 4.6 / 7.2%; RSS 64.7 MiB at 10 min, +7.3 MiB by 60 min (about 0.15 MiB/min) | `soak-i3-cloudsoak-20261209T042551Z` (I3 §5.1 rows "Server container CPU" and "Server RSS") | server side only, 10 Go bots |
| Gateway, Redis, Postgres x2, Nakama: under login load, CPU median / max (% of one core) and memory median / max (MiB) | Gateway (0.5 CPU, 128 MiB): idle 0.1 / 0.2 %, 9.6 / 10.1 MiB; 25 players 0.1 / 0.4 % and 11.1 / 11.4 (ramp r1), 0.1 / 0.7 % and 13.5 / 14.4 (churn r1); 50 players 0.2 / 1.7 % and 14.3 / 14.6, 0.4 / 2.8 % and 15.3 / 16.3; 100 players 0.4 / 3.1 % and 17.2 / 17.8, 0.6 / 3.5 % and 18.0 / 18.6. Redis (0.5 CPU, 256 MiB): idle 0.5 / 0.8 %, 10.5 / 10.7; 100 players 0.6-0.7 / 4.5-6.6 %, 10.7 / 10.9-14.3. Postgres game (1 CPU, 512 MiB): idle 0.0 / 2.8 %, 21.2 / 21.2; 100 players 0.0-0.3 / 6.9-9.3 %, 24.5-30.2 / 30.6-31.9. Postgres meta: idle 0.0 / 3.2 %, 17.7 / 17.8; 100 players 0.0 / 4.4-7.4 %, 17.7 / 17.9-21.6 (not on the path). Nakama (1 CPU, 1 GiB): idle 0.0 / 4.7 %, 19.2 / 19.2; 100 players 0.0-0.1 / 5.1-5.8 %, 22.9-23.9 / 23.3-24.6 (not on the path). Highest memory over the 14 runs: gateway 19.2, Redis 14.6, Postgres game 34.1, Postgres meta 22.1, Nakama 25.9 MiB. 25 and 50 players lie between idle and the 100 rows (the record's results README) | `g6-ramp-p25-r1-20261215T214045Z`, `g6-churn-p25-r1-20261215T214456Z`, `g6-ramp-p50-r1-20261215T215019Z`, `g6-churn-p50-r1-20261215T215442Z`, `g6-ramp-p100-r1-20261215T220005Z`, `g6-churn-p100-r1-20261215T220431Z` and the r2 repeats (same ids with `r2`); idle `g6-idle-p0-r1-20261215T213023Z` (G6 record §5.4; `backend/loadtest/results/2026-12-16-g6-gateway-leg-4b90335/README.md`) | Go bots through the gateway, TLS on, pre-signed JWTs (Nakama not on the path), `docker stats` over the generator window; ramp 10/s then steady, or graceful churn about one login per bot per 75 s; map servers `rpg-gameserver` and `rpg-gameserver-map02` on the same host; no container restarted or was OOM-killed. These containers read lower at idle than the I1 rows below (the two Postgres and Nakama about half): older builds and containers |
| Gateway, Nakama, Postgres x2, Redis: CPU | **Idle** (no client of ours): median 1.0-5.3% of one core for the five together, largest 2 s sample 26.9% | I1 §5.3 ("rest of `rpg-mmo-meta`") | idle, `-join direct` |
| Gateway, Nakama, Postgres x2, Redis: memory | **Idle**, `docker stats` over 42 samples per run: `rpg-gateway` 11.9-12.2 MiB (r1) and 12.2-12.8 (r2) of 128 MiB; `rpg-nakama` 31.3-31.5 and 35.8-35.9 of 1 GiB; `rpg-postgres` (meta) 41.5-41.8 and 41.5-45.4 of 512 MiB; `rpg-postgres-game` 43.4-47.5 and 41.9-43.9 of 512 MiB; `rpg-redis` 5.4-5.9 and 5.4-5.9 of 256 MiB. Sum of the five, first sample of r1: 134.0 MiB (12.16 + 31.27 + 41.53 + 43.4 + 5.676) | `i1-20261210-c0-idle-r1`, `i1-20261210-c0-idle-r2`; raw: `backend/loadtest/results/2026-12-10-develop-7f3ded9-load-i1/server/<run id>/docker-stats.log` (first sample, lines 3, 23-26; not summarised in the I1 record, read from the log) | 0 players, shared services idle; the G6 row above records them under login load |
| Second map server `rpg-gameserver-map02` (idle) | CPU median 0.7-0.8% of one core, max 1.2% (I1 §5.3). Memory **177.8-178.1 MiB (r1) and 181.7-182.3 MiB (r2) of 256 MiB** | I1 §5.3; `docker-stats.log` of `i1-20261210-c0-idle-r1` and `i1-20261210-c0-idle-r2` | idle, no players, **container up 26 hours** (`docker-ps-before.txt`); the first map container was recreated before each run and idles at 17.2-27.8 MiB. **Cause known and fixed (#557):** idle enemy churn leaked about 0.10 MiB/min of retained memory per map server (one stable key and record per minted enemy id), so the gap is uptime, not map content or page cache. After the fix retained memory is flat at idle; fresh `map_01` and `map_02` are within 0.2 MiB idle and 1.6 MiB at 25 players (`m557-20261215-*`, `measurements/2026-12-15-map02-memory-557.md`) |
| Monitoring stack | CPU median 2.1-3.2% of one core, max 15.7% (I1 §5.3). Memory, largest member `rpg-lgtm` 440.4-481.9 MiB of 2 GiB; `rpg-alloy` 93.9-94.4 of 256 MiB | I1 §5.3; the same two `docker-stats.log` files | idle |
| Monitoring stack, under login load (8 containers summed) | Idle 1.9 / 13.0 % CPU median / max, 491 / 498 MiB. 100 players: 1.9-2.3 / 17.4-21.4 %, 491-517 / 496-524 MiB. Highest 524 MiB, of which `rpg-lgtm` 379.5 | G6 record §5.4; run ids as the gateway row, idle `g6-idle-p0-r1-20261215T213023Z` | flat against idle; the 8 containers' limits sum to 2.8 CPU, 2752 MiB |

**UNKNOWN, and the run that would close each:**

- Memory and CPU of Nakama **under Nakama login load**. The first G6 leg (table above) used
  pre-signed JWTs, so Nakama and the meta Postgres were not on the login path and read flat. The
  gateway, Redis and game Postgres are now recorded under 25, 50 and 100 players, not beyond 100
  (registry `capacity` 100), and not from many source addresses. The `-auth nakama` runs now
  exist (round 2, `g6n2-*`, and the 2026-12-23 reading). Raw Nakama samples exist in every
  `g6n2-*` cell's `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/server/<run id>/docker-stats.log`,
  but no record summarises them, so the footprint stays UNKNOWN until they are. Closing step:
  summarise those logs per cell (Nakama and meta Postgres container memory and CPU); no new run
  is needed.
- Postgres size and write rate at N tenants' worth of players. No run. Closing run: a
  multi-hour loadtest with save-on-leave churn (the I4 churn harness) that samples
  `pg_database_size` and `pg_stat_database` (xact_commit, tup_inserted, tup_updated) on
  `rpg-postgres-game` at start and end.

---

## 2. Players per map-server container, per gate

One container, shape from 1.1 (1-vCPU quota, 256 MiB). Host: the AWS `m7i-flex.large` test
VM (2 vCPU, 7.6 GiB, shared with other stacks — section 3). Generator: `c7i-flex.large` on a
separate host in the same VPC and AZ. Mix of every I1/D1 run: sealed (`chacha20-poly1305`),
Protobuf, `-movement cluster`, 300 enemies inside the AOI, enemy AI on, bots never attack,
`-join direct`, 60 s window (I1 §2, D1 §2). I1 has three runs per level; D1 has one.

### 2.1 The table

"Last pass" means all three runs passed (I1 §3.7). Levels not run are not interpolated.

| Gate | Threshold | Last pass (players) | First fail (players) | Evidence (run ids) | Container, mix |
|---|---|---|---|---|---|
| **G1** base-tick p99 | `< 8.33 ms` (half of `1/SIM_CRITICAL_HZ`; **ASSUMPTION**, Gates G1 "Source") | **100**: p99 median 7.36 ms (6.57-7.90) | **125**: 9.37 ms (8.88-9.54), 3/3 runs fail | `i1-20261210-p100-r1..r3`, `i1-20261210-p125-r1..r3` (I1 §8). Corroborating single runs: `d1-20261209-r2-p100` 4.72 ms PASS, `d1-20261209-r2-p200` 21.64 ms FAIL | 1 vCPU / 256 MiB, cluster, 300 enemies |
| **G1** base-tick p99 | `< 16.67 ms` (full `1/SIM_CRITICAL_HZ`) | **125**: 9.37 ms | **150**: 18.38 ms (16.94-19.13), 3/3 runs fail | `i1-20261210-p125-r1..r3`, `i1-20261210-p150-r1..r3` (I1 §8) | same |
| **G1** on a dedicated server host (G1 A/B) | `< 8.33 ms` and `< 16.67 ms`, zero overruns in the window | the **highest level run** is **100**, not a last pass of a bracket: p99 4.59 ms (4.45-4.60) for current develop, 3/3 pass both thresholds; 25 and 50 players read 0.93 and 2.22 ms (`g1ab-20261216-b-p025-r1..r3`, `b-p050-r1..r3`, `b-p100-r1..r3`) | **not found**: no level above 100 was run, no run failed either threshold (highest p99 of 33 runs 6.33 ms, no CPU limit, `g1ab-20261216-b-nocap-p100-r3`) | G1 A/B §5, §7.3. Images A (pre-hooks), C (hooks merge) and B (develop) read the same within the noise band at every level (`g1ab-20261216-{a,c,b}-p{025,050,100}-r1..r3`, 45 comparisons, 0 counted) | 1 vCPU / 256 MiB, cluster, 300 enemies, in-memory store, server host `c7i-flex.large` with nothing else running, generator on the shared test VM. Not a bracket and not a ceiling (ADR-7) |
| **G1** at 0.5 and 2 vCPU on a dedicated server host (G1 CPU shapes retry; **superseded by the third-attempt row below**) | `< 8.33 ms` and `< 16.67 ms`, zero sustained overruns | **UNKNOWN** in this attempt: no level has three runs. Single runs: 0.5 vCPU / 256 MiB 25 players 0.95 ms and 50 players 2.25 ms, PASS / PASS (`g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`); 2 vCPU / 512 MiB 100 players 7.14 ms, PASS / PASS (`g1csr-20261223-rv-cpu200-p100-r1`) | **UNKNOWN as a bracket.** 0.5 vCPU at 100 players fails both in its one run: 8.60 ms, 19 sustained overruns in 8 s, CFS-throttled in 15.8% of periods, quota-bound (`g1csr-20261223-rv-cpu050-p100-r1`); so the 0.5 vCPU first fail is at most 100 | Retry record §5.2, §6. Anchor 1 vCPU at 100: 4.93, 4.69 ms (`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`), tie to the G1 A/B not evaluated | cluster, 300 enemies, in-memory store, server host `c7i-flex.large` with nothing else running, generator on the shared test VM. Not a bracket and not a ceiling (ADR-7) |
| **G1** at 0.5 and 2 vCPU on a dedicated server host (G1 CPU shapes third attempt) | `< 8.33 ms` and `< 16.67 ms`, zero sustained overruns | **2 vCPU / 512 MiB: 100** at 8.33 ms, p99 6.36-7.52 ms (`g1cs3-20261225-cpu200-p100-r1..r3`); at 16.67 ms also 100, but labelled **mixed** (one run with sustained overruns), p99 under 16.67 ms to 150 (9.77-9.91 ms). **0.5 vCPU / 256 MiB: INCONCLUSIVE as registered** (2 valid runs at 25 and 50 after rule (h) fired on a co-tenant-starved run); **75** only under the post-hoc Amendment A1 (`cpu050-p075-r1..r3` pass). **1 vCPU anchor at 100:** 4.85 ms median, tie evaluated and held (`cpu100-p100-r1..r3`) | **2 vCPU: 125** at 8.33 ms, p99 9.08-9.22 ms (`cpu200-p125-r1..r3`); at 16.67 ms 125 is labelled mixed, and 200 fails at 20.5-21.2 ms with sustained overruns. **0.5 vCPU: 100** only under A1: fails on sustained overruns, p99 5.30-7.35 ms, CFS-throttled 11.5-14.5% (`cpu050-p100-r1..r3`); first fail at most 100 under the as-registered reading (no bracket) | G1 CPU shapes third attempt record §5.4-5.5, §9. Run ids `g1cs3-20261225-*` (30 runs, 28 valid, 2 INVALID, 0 NOT RUN), pre-registered `f0c18490`, Amendment A1 `1f36dadf`, run on 2026-12-24 UTC | cluster, 300 enemies, server host `c7i-flex.large` with nothing else running, generator on the shared test VM, bots never attack. **A bracket per container shape (one dedicated 2-vCPU host, no combat), not a players-per-server ceiling (ADR-7)** |
| **G1** at 0.5 vCPU on a dedicated server host (G1 0.5 vCPU re-run) | `< 8.33 ms` and `< 16.67 ms`, zero sustained overruns | **0.5 vCPU / 256 MiB: 75** at both thresholds, p99 3.54-3.84 ms, overruns isolated (`g1hc4-20261225-cpu050-p075-r1..r3`); 25 and 50 pass 3 of 3. **1 vCPU anchor at 100:** 4.74 ms median, tied (`g1hc4-20261225-cpu100-p100-r1..r3`) | **0.5 vCPU: 100** at both thresholds, 3 of 3 runs, on sustained overruns (6 s per window), p99 6.52-7.86 ms, CFS-throttled 13.7-16.2% (`g1hc4-20261225-cpu050-p100-r1..r3`) | G1 0.5 vCPU re-run record §5.4-5.5. Run ids `g1hc4-20261225-*` (17 runs, 17 valid, 0 NOT RUN), pre-registered `7d6fedbb`, Amendment B1 `79864af1` (stopped co-tenants not counted as events) | cluster, 300 enemies, server host `c7i-flex.large` with nothing else running, generator on the shared test VM with a whole-window deploy hold and three co-tenant projects stopped, bots never attack. **Supersedes the third attempt's 0.5 vCPU cell. A bracket for one container shape, not a players-per-server ceiling (ADR-7)** |
| **G1** sustained overruns | zero sustained at steady state | 25 and 50 read 0 in every window; 100 reads 0-2 per 60 s (isolated: 2, 0, 1) | 125 reads 2-6; 150 reads 14-21; 200 reads 71-83 (sustained) | I1 §8; counter proven live at 100+ (I1 §3.5, §8 "Zero sustained overruns") | same |
| **G1** at 200 | — | — | **200** fails both thresholds: 24.05 ms (23.98-24.41); CFS throttled in 48.3% of periods (46.1-51.5%); **quota-bound** | `i1-20261210-p200-r1..r3` (I1 §5.2, §7.1) | same |
| **G2** downstream, declared mix | `< 50 KB/s` per client at 25 players + 300 enemies | **25**: 28.4 KiB/s (28.3-29.2) = **29.0 KB/s**, PASS | not applicable at the declared mix | `i1-20261210-p025-r1..r3` (I1 §8); D1 `d1-20261209-r2-p025` 29.7 KiB/s. Owner decision 2026-12-14 (Gates G2 "Owner decision") | same; the declared mix |
| **G2** beyond the declared mix | same threshold | 50 players: 38.5 KiB/s = 39.4 KB/s (numeric PASS, **outside the declared mix, not committed**) | **100**: 56.9 KiB/s = **58.3 KB/s** FAIL; 125: 68.4; 150: 77.1; 200: 91.3 KB/s | `i1-20261210-p050-r1..r3`, `i1-20261210-p100-r1..r3`, `p125`, `p150`, `p200` (I1 §8); D1 `d1-20261209-r2-p100` 57.6 KiB/s, `d1-20261209-r2-p200` 93.5 KiB/s | 300 enemies in every AOI |
| **G3** snapshot delivery gap | `snapshot_cadence` max gap 250 ms; `snapshot_update_gap` 200 ms (policy, unvalidated) | **NOT SETTLED.** Server side only: no gap above 250 ms at 10 sealed bots for 3600 s (bot interval max 85.4 ms) | — | `soak-i3-cloudsoak-20261209T042551Z`, control `soak-i3-cloudctrl-20261209T041457Z` (I3 §5.1; §6). Rendered-client soak `20261023T071851Z-S09-i9fl` FAILED (4695 ms freeze, Gates G3). #473 not reproduced | G3 is **open**: it needs a rendered-client S09 on a quiet host. The I3 path was in-VPC only, **not a WAN or internet path** (I3 §3.4, §7). No players-per-container number from G3 |
| **G5** reconnect inside the hold | 100% of attempts resume entity, position, hp | **Partly met.** 999/999 rejoins resumed the same entity at 25 Go bots; 0 leaks; hp/position continuity read 147-166 of 199-200 per cell (FAIL, harness issue) | — | I4 run ids: `churn-i4-c1-abrupt-20261209T125233Z`, `churn-i4-c2-graceful-20261209T130605Z`, `churn-i4-c3-abrupt-long-20261209T131939Z`, `churn-i4-lc1-loss5-abrupt-20261209T141241Z`, `churn-i4-lc2-jitter-abrupt-20261209T142616Z`, control `churn-i4-c0-ctrl-20261209T123944Z` (Gates G5 "Status") | AWS stack, develop `eea53a7`, TLS, sealed; 25 bots only. Open: #544, #545, #546 |
| **G6** gateway auth p99 `< 100 ms` | `< 100 ms` for `result="ok"` | **100** (the highest level run): p99 3.67-4.91 ms in all twelve valid ramp and churn cells at 25, 50 and 100 | none reached | `g6-ramp-p{25,50,100}-r{1,2}-*`, `g6-churn-p{25,50,100}-r{1,2}-*` (G6 record §5.1, §7; first run ids `g6-ramp-p25-r1-20261215T214045Z`, last `g6-churn-p100-r2-20261215T223405Z`). Not a players-per-container limit: a gateway latency on this stack | gateway hop, TLS on, pre-signed JWTs, one source address, connection limiter disabled for the cells; 0.5 CPU / 128 MiB gateway. Nakama login, a WAN path and more than 100 players not measured in this first run (Nakama login: see the next row) |
| **G6** gateway auth p99 `< 100 ms` with Nakama-minted tokens (G6 Nakama login round 2) | `< 100 ms` for `result="ok"` | **100** (the highest level run): **PASS in 11 of 11 valid `nak-*` cells** at 25, 50 and 100; 1233 of 1233 `ok` observations in `le=0.1`, 0 non-`ok`, 0 auth failures; p99 4.50-9.27 ms; record outcome **RESULT** | none reached | `g6n2-*` (G6 Nakama login r2 record §5.2, §8). First valid 100-player pair: `g6n2-pre-ramp-p100-r1-20261224T190716Z` (control) and `g6n2-nak-ramp-p100-r1-20261224T190932Z`; churn rejoins 558 of 558. Pre-registered `f37323c4`, run on 2026-12-24 UTC | `-auth nakama` against a pre-signed control on a throwaway tenant. Host us+sy 62-87% in valid cells, 7 cells INVALID at 90-96%. **Not measured:** a WAN path, more than 100 players, returning-user login, many source addresses with the limiter on. The round-2 100-player control is INVALID (`pre-ramp-p100-r2`, host 90.0 and 92.5) |
| **G7** memory `< 256 MiB` per pod | container limit 256 MiB | 200 players: working set 162 MiB, `docker stats` max 140 MiB, never OOM-killed | not reached | `i1-20261210-p200-r1..r3` (I1 §5.2; Gates G7) | 1 vCPU / 256 MiB, sealed, AI on |

G4 (client frame time) is a client gate and does not depend on the server container.

### 2.2 Controls that make these cells readable

- Idle controls at both ends of the I1 session: `i1-20261210-c0-idle-r1`,
  `i1-20261210-c0-idle-r2`. Every tick in the first bucket (`<= 0.5 ms`), 60.00 Hz, container
  CPU 0.90 / 0.95%. The drift check failed on `load1` only (+0.60, bound ±0.3), attributed to
  the lag of that 1-minute average (I1 §5.1).
- The overrun counter is proven live (non-zero from 100 players up), so the zeros at 25 and
  50 are results (I1 §3.5, §8).
- Generator not the bottleneck: median CPU at most 53% of 2 vCPU, steal at most 1% (I1 §4,
  §7.1).
- No run was INVALID (I1 §4).

---

## 3. Per VM size

### 3.1 The one measured host

| Property | Value | Source |
|---|---|---|
| Instance | EC2 `i-0e0b34428ab071e3c` | I1 §2; D1 §2; I3 §3.4 |
| Type | `m7i-flex.large` (burstable-family; the host may be shared with tenants outside this account) | I1 §3.8, §9 |
| vCPU / RAM | **2 vCPU / 7.6 GiB** | D1 §2; I4 (stack row "2 vCPU, 7.6 GiB") |
| Zone | ap-southeast-2b | I1 §2 |
| Generator host (separate) | `c7i-flex.large`, 2 vCPU, same VPC and AZ. I1: `i-06c39713c4bc8202d`; D1: `i-05860f90c113e8bd8`; I3: `i-0af6322052dc37bb5` | I1 §4; D1 §2; I3 §3.4 |
| What ran on it | One loaded map-server container (`rpg-gameserver`, 1 vCPU / 256 MiB) and the rest of the `rpg-mmo-meta` stack idle (Nakama, gateway with TLS, `rpg-gameserver-map02`, two Postgres, Redis, monitoring), plus the `rpg-tc-*` test-cloud stack and `studio-hub` | I1 §2 ("Co-tenants") |
| Idle host busy (control) | `us+sy` 16.0% (`i1-20261210-c0-idle-r1`) and 17.5% (`i1-20261210-c0-idle-r2`) of 2 vCPU. Later the same VM read higher with no player: 71.0% and 74.5% (`q2co-20261221-s4-c0-r1`, `-r2`), and on 2026-12-23 the pre-run host gate read medians of 48.5-65.5% over 20 checks with one idle server container (gate readings of `g1cs-20261223-c0-idle-r1` and `-r2`, both NOT RUN, not a control); in the retry the arm gate read medians of 47.0-70.0% over 5 checks with one idle server container and a CI job running (`g1csr-20261223-gate-1..5`, not a control) | I1 §5.1; Q2 §10.4; G1 CPU shapes record §5.2; G1 CPU shapes retry record §4.4 |
| Host busy median / max with one loaded container | 22.5 / 45% at 25; 26.5 / 51% at 50; 38.0 / 68% at 100; 44.5 / 77% at 125; 52.5 / 84% at 150; 69.0 / 87% at 200 | I1 §5.2 |
| Host steal max; `load1` max | 1% at every level; `load1` max 0.78 at 25, 2.26 at 100, 2.81 at 150 | I1 §5.2 |
| Co-tenant CPU during the runs | `rpg-tc-*` median 1.5-5.4% of one core (max 22.0%); `studio-hub-*` 0.1% (max 24.9%); monitoring 2.1-3.2% (max 15.7%) | I1 §5.3 |

### 3.2 What is known and unknown per VM size

| VM size | Map-server containers loaded at once | Tenant stacks | Evidence |
|---|---|---|---|
| `m7i-flex.large`, 2 vCPU / 7.6 GiB | **1** measured (sections 2 and 3.1). **2 loaded at once, inside one Standard stack, 25 + 25 players: measured once, verdict FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading, no passing cell** (Q2 record section 10). `map_01` counted **3** tick overruns in one 60 s window with both containers loaded (`q2co-20261221-s4-B-r1`; P2 allows at most 2). Every other rule passed on both containers in all three valid B runs: base-tick p99 2.55-4.13 ms against 8.33 ms (`q2co-20261221-s4-B-r1..r3`; `q2co-20261221-s4-A-r1..r3` with only `map_01` loaded: 2.33-2.39 ms), downstream 29.22-31.22 KiB/s per client against 48.83, max snapshot gap 96.66-206.96 ms against 250, 8 of 20 `gamestate` connections at peak, 0 failed players. The control rule counts **no co-hosting effect** (B minus control median p99 +0.65 ms on both containers, below the 1.25 and 1.59 ms thresholds), so the P2 failure is **not attributed to co-hosting**; the control is formally not valid because the drift check failed by 0.5 points of host busy (`q2co-20261221-s4-c0-r2` against `q2co-20261221-s4-c0-r1`, +3.5 against a limit of 3), and record 10.4's control-invalid alternative is included in the final wording above. The host read 71.0% and 74.5% busy with no player (`q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-c0-r2`), against 21% expected, mostly `dockerd` serving the registered samplers and co-tenant collectors; that load was not separated. **Session 5, 2026-12-22 (Q2 record section 13, run ids `q2co-20261222-s5-*`): INCONCLUSIVE under 11.3, no passing cell.** Redesigned cgroup-file samplers; three valid B runs (`q2co-20261222-s5-B-r2..r4`) passed P1-P10 on both containers (base-tick p99 2.30-4.13 ms against 8.33 ms, 0 overruns in all six cells, downstream 28.63-31.01 KiB/s against 48.83), but the fixed drift check and the sampler-share bound failed: the host read about 99% busy before the tenant existed and the registered host-busy median swung 9-17 points between idle windows, while the samplers' direct CPU measured 0.26-0.31% of two vCPUs. The control is therefore invalid, the comparison is not counted, and no valid window counted an overrun: the six counter increments (three in `q2co-20261222-s5-B-r1`, INVALID window edge, and three before the windows of `q2co-20261222-s5-B-r4` and `q2co-20261222-s5-Ap-r1`, 2-3 s after the generator start, outside P2; Q2 record 13.7, correction of 2026-12-23) have no assigned cause. This is one shape, one VM and one day, not a capacity (ADR-7). **Tenant stacks at 2 or more loaded containers: UNKNOWN** | **UNKNOWN.** The host already ran two compose projects (`rpg-mmo-meta`, `rpg-tc-*`) plus `studio-hub`, but only one carried load and neither carried players in I1; in Q2 one throwaway Standard tenant ran beside them | `i1-20261210-p025-r1..r3` ... `p200`; I1 §2, §5.3; `q2co-20261221-s4-c0-r1`, `s4-A-r1..r3`, `s4-B-r1..r3`, `s4-Ap-r1`, `s4-c0-r2` (Q2 §10.2, §10.4) |
| Any other size (for example 2 vCPU larger RAM, 4, 8, 16 vCPU) | UNKNOWN (measured) | UNKNOWN (measured). A labelled **ESTIMATE (linear), not measured** projection for nominal 4, 8, 16 and 32 GiB hosts is in 3.3; it is arithmetic on the one measured host, not a reading | no run on any other size |
| A dedicated host with no co-tenant stack (`c7i-flex.large`, 2 vCPU / 3 812 MiB, 2026-12-16) | **1** measured at 25, 50 and 100 players, plus one no-limit cell at 100. **2 or more simultaneously loaded: UNKNOWN** | **UNKNOWN in that record** (no tenant stack ran there); the density run in the next row measured it | `g1ab-20261216-b-p025-r1..r3`, `b-p050-r1..r3`, `b-p100-r1..r3`, `b-nocap-p100-r1..r3` (G1 A/B §5); host idle busy 2.0%, `g1ab-20261216-c0-idle-r1`, `-r2`; G1 CPU shapes retry, 2026-12-23: idle controls 2.0% busy (`g1csr-20261223-rv-c0-idle-r1`, `-r2`), 1-vCPU anchor at 100 players 4.93 and 4.69 ms (`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`), one run each at 0.5 and 2 vCPU (`g1csr-20261223-rv-cpu050-p{025,050,100}-r1`, `g1csr-20261223-rv-cpu200-p100-r1`) |
| Same dedicated host shape (`c7i-flex.large`, 2 vCPU / 3 812 MiB, no swap, 8 GiB root volume), **N Starter tenant stacks at once**, each provisioned by the real tenant scripts (six long-running services, one map-server container each, 25 sealed bots per tenant when loaded) | **6** loaded at once (one container per Starter stack, 25 sealed bots each), first fail at 7 on rule S2 (tick). This is six separate stacks, not the Standard shape (two containers sharing one stack), which stays UNKNOWN | **Loaded: 6 last pass / 7 first fail, binding rule S2 (tick).** **Idle: 9 last pass / 10 first fail, binding rule S7 (tenant start, Docker address-pool exhaustion), not memory.** One host shape, one mix, synthetic bots that never attack; neither number is a capacity (ADR-7). See 3.3 | Loaded `dens-20261217-n01-p025-r1..r3` ... `n06-p025-r1..r3` (3 valid runs each) and the stop run `dens-20261217-n07-p025-r1`; idle `dens-20261217-n01-idle-r1,r2,r4` (r3 INVALID, generator CPU/steal) and `n02-idle-r1..r3` ... `n09-idle-r1..r3`; controls `dens-20261217-c0-r1..r3`; density record §14.1, §14.2 |

**Closing runs, by name:**

1. **Noisy-neighbour (ClickUp J1).** Whether load or a crash in tenant A moves tenant B on one
   host. The live run has **not** been done (`TENANT-ISOLATION.md`, "Status: the live run has
   not been done", line 14). Command, scratch host only, human-gated:
   `cd backend/deploy && bash tests/isolation/noisy-neighbour.sh --apply --scratch-host-ack`.
   Its tolerance (20%) and latency floor (10 ms) are an unmeasured proposal until that run
   calibrates them. It measures isolation, not capacity.
2. **Multi-container per-host sweep.** An I1-style sweep with N map-server containers
   loaded at once on one host, three runs per N, idle controls at both ends. **Done for N Starter
   tenant stacks of one container each on the dedicated `c7i-flex.large` (3.3; density record
   §14; `dens-20261217-*`).** Two containers loaded at once inside one stack (the Standard shape;
   the tenant scripts can provision it, issue #566, see 4.2.1) **ran once on the shared
   `m7i-flex.large` on 2026-12-21 (Q2 record, run ids `q2co-20261221-s4-*`) with result **FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading**:
   `map_01` counted 3 tick overruns in one window with both containers loaded
   (`q2co-20261221-s4-B-r1`), one above the allowed 2. Every other rule passed on both containers
   in three of three valid B runs, and the control rule counts no co-hosting effect (the failure is
   not attributed to co-hosting). The host was already about 71% busy with no player, so this
   reading is not a clean one (control formally not valid, drift check failed by 0.5 points).
   **The run is not closed: no passing co-hosted cell exists.** Next, per Q2 section 10.8, a new
   pre-registration that first measures the sampler cost (for example a no-player control with the
   samplers off), then repeats the B arm for three valid runs. Not done: any other VM size.
   **Status 2026-12-22 (session 5, Q2 record section 13, run ids `q2co-20261222-s5-*`): that repeat ran
   and is INCONCLUSIVE under 11.3; run 2 is still open.** Three valid B runs
   (`q2co-20261222-s5-B-r2..r4`) passed P1-P10 on both containers with 0 overruns, but the fixed drift
   check and the sampler-share bound failed (host about 99% busy before the tenant existed; direct sampler
   CPU 0.26-0.31% of two vCPUs), so the control is invalid and there is no pass. The next repeat needs a
   host without a co-resident CI job and a share statistic that is stable under a bursty host (13.11).
   Open follow-ups from that record: a Docker address-pool setting so the idle bracket is not
   cut by the pool, a received-snapshot ratio with remote metrics off, a paced N=0 control and
   `c0post` drift runs.
3. **Dedicated host without co-tenants.** The I1 sweep repeated on a server host that runs
   nothing else. **Done for one container at 25, 50 and 100 players (G1 A/B, 2026-12-16;
   `g1ab-20261216-*`)**: it read the same as I1 at 25 and 50 players and 2.8 ms (38%) lower at 100
   (B `b-p100-r1..r3` 4.59 ms against `i1-20261210-p100-r1..r3` 7.36 ms), with five things
   different at once (G1 A/B §7.3), so host contention is not separated from container cost. It
   found no failing level, so it is not a bracket; the sweep above 100 players on a dedicated host
   is not run.
4. **One run per other VM size** the owner wants to sell, using run 2.

Until run 1 and a passing Standard-shape part of run 2 exist (the 2026-12-21 attempt failed P2), the only stacks-per-VM readings in this
file are the 3.3 brackets for Starter stacks on one dedicated host shape; no number here says how
many stacks or map servers fit on any other VM, and none is a capacity.

### 3.3 Tenant density on the dedicated host (2026-12-16 UTC)

Source: density record `backend/docs/measurements/2026-12-17-tenant-density.md`, second session
(sections 12-16; raw `backend/loadtest/results/2026-12-17-density-c854df9/`, session commit
`c854df93b59f06b3fa4cd5159554831bbf9e7fcf`). The first session (`2026-12-17-density-9ba863a/`,
record sections 4-10) was **BLOCKED** at an image precondition and measured nothing; it supplies
no number. Run ids use the prefix `dens-20261217-`. The object is the **Starter tier as sold**:
one tenant stack of six long-running services (configured sum 5.0 CPU, 2 688 MiB, 1.3), one
map-server container, provisioned by `tenant.sh` with the pilot defaults (sealed, TLS), on the
dedicated `c7i-flex.large` host (2 vCPU, 3 812.18 MiB, no swap), loaded with 25 sealed bots per
tenant from the shared test VM.

| Reading | Value | Run ids and record section |
|---|---|---|
| Loaded: last pass / first fail | **6 / 7 tenants, rule S2 (tick).** Cells N=1..6 have 3 valid runs each and no stop rule. The first N=7 run fires S2 and ends the loaded series (N=7 r2, r3 and above NOT RUN) | `n01-p025-r1..r3` ... `n06-p025-r1..r3`; stop run `n07-p025-r1` (§14.1, §14.2) |
| Loaded N=7 stop run | tick p99 per tenant 19.95, 6.44, 8.94, 25.60, 13.80, 16.16, 35.71 ms against 8.33 ms (six of seven above) and 16.67 ms (three of seven above). Host busy median 76.5% of two vCPU, minimum memory headroom 43.1%: the memory rule did not fire. One run; it does not separate scheduling, GC and cgroup throttling | `n07-p025-r1` (§14.1) |
| Loaded N=6 (last pass) | worst tick p99 (median of repeats) 4.34 ms; minimum memory headroom 49.4%; host busy median 66.5% of two vCPU | `n06-p025-r1..r3` (§14.2, §14.2 CPU paragraph) |
| Idle: last pass / first fail | **9 / 10 tenants, rule S7 (tenant start).** Cells N=1..9 have 3 valid runs each (N=1 uses r1, r2, r4; r3 INVALID, generator CPU/steal). `tenant-up dens-10` failed in Docker Compose with "all predefined address pools have been fully subnetted"; no N=10 container or run exists | `n01-idle-r1,r2,r4`, `n02-idle-r1..r3` ... `n09-idle-r1..r3` (§14.2) |
| Idle N=9 (last pass) | minimum memory headroom 34.4%; worst tick p99 (median of repeats) 0.495 ms; minimum free root disk 1 649 MiB | `n09-idle-r1..r3` (§14.2) |
| Kernel OOM kills / tick overruns | 0 OOM kills in every valid run (no positive control; the host has no swap device, so the swap rule cannot fire). 0 tick overruns in valid idle runs, 266 in valid loaded runs | all valid runs (§14.2, §16) |
| Binding resource | **Loaded: tick (S2). Idle: Docker network address pool at tenant start (S7).** Memory was **not** the binding resource in either mode: the lowest headroom at a last-pass cell was 34.4% idle and 49.4% loaded, against the 10% rule | §14.1, §14.2 |
| Memory per added tenant (host MemAvailable slope) | **214.8 MiB idle, 221.4 MiB loaded**; `docker stats` six-service sum 156.3 idle and 162.9 loaded (median over tenant windows); outside `docker stats` 58.5 MiB (arithmetic residual; `containerd-shim` and `docker-proxy` RSS grow, RSS includes shared pages and is not a decomposition) | `c0-r1..r3` plus all valid idle and loaded runs (§14.2). The c0 baseline is sampled while a no-sleep `docker stats` loop runs (§13 item 1), so the slope carries that uncertainty |
| Host CPU per added tenant, registered fit including c0 | 0.89 points idle, 5.18 points loaded, of two vCPU. **Both slopes are instrument-contaminated**: all three N=0 controls read 58% busy because of the no-sleep Docker CLI loop. Neither is an incremental CPU cost per tenant | §13 item 1, §14.2 |
| Host CPU per added tenant, N>=1 refit | **4.01 points idle, 10.91 points loaded**, of two vCPU. **Post-hoc descriptive** least-squares slopes of per-run host busy medians, with a fitted intercept; 27 valid idle runs at N=1..9 and 19 valid loaded runs at N=1..7, including the single N=7 stop run. Excludes all three c0 controls, the invalid idle attempt and smoke | Committed `summary.json`; reproducible selection and formula in §14.2. No CPU capacity or tick prediction follows |
| Root disk per tenant start | 94 MiB median (dens-01..dens-09); WAL and log growth later is separate | §14.2 |
| Start to ready | about 14-15 s for dens-01..dens-09 | §14.4 |
| Gateway and Nakama path probes | all samples succeeded: 1 080 idle gateway, 2 700 idle Nakama, 560 loaded gateway, 1 400 loaded Nakama. Medians 16.4-35.8 ms (idle gateway), 58.3-72.9 ms (idle Nakama), 18.4-40.8 ms (loaded gateway), 60.3-75.7 ms (loaded Nakama). **Probe elapsed time, including per-connection TLS context construction; not service latency** | §13 item 3, §14.3 |

**Two tenants per host.** The hosting plan assumes two tenants per host. Two Starter tenants
loaded at 25 players each passed the committed analyzer three times on this shape
(`n02-p025-r1..r3`), and the measured loaded maximum is 6, so this run does not contradict the
assumption. It sets no number: the owner's tenants-per-host number stays decision D3, and it
supplies no cost or price.

**ESTIMATE (linear), not measured.** Memory-only projection from the measured baseline and the
221.4 MiB loaded slope, carried to nominal host sizes (§14.2; 3.10 rule 5 of the record): about
**12, 28, 59 and 121** tenants on 4, 8, 16 and 32 GiB hosts, or about **10, 25, 56 and 118**
after subtracting the separately measured 524 MiB monitoring allowance (1.4). These figures
ignore CPU and the Docker address pool, and **memory did not bind in the measured run**: on the
4 GiB-class host the measured loaded maximum is 6 (tick-bound), so the memory-only 12 must not be
read as a tenant count. A CPU projection for the same six loaded tenants scales host busy from
66.5% (two vCPU) to 66.5%, 66.5%, 33.3% and 16.6% for assumed 2, 2, 4 and 8 vCPU; it predicts
neither tick p99 nor a higher tenant count. No other host shape or tenant shape (Standard, Plus)
was run. The 12 for a 4 GiB host and the other figures stay estimates until a run on that shape.

**What this does not show (density record §13, §15, §16).** No received-snapshot ratio was
available (`-gameserver-metrics ''`), so the `> 1.05` validity check did not run meaningfully
and every loaded result carries that limit. The N=0 CPU control is instrument-contaminated.
`c0post-r1..r3` (drift after teardown) was NOT RUN because teardown failed at the purge step, so
no leak or drift claim exists. Also not shown: real combat, uneven tenant mixes, long-lived disk
and log growth, isolation under neighbour stress, and a Docker address-pool setting other than
the default (the idle stop at 10 is a property of this host's Docker configuration under the real
scripts, not of memory). The loaded cell is a 60 s synthetic window per run.

---

## 4. Draft tiers

**Draft. No prices.** Pricing is a later owner decision. A tier below is expressed only as
**map-server containers** and **players per container**, taken from section 2. **It is not a
CCU ceiling (ADR-7)**; it is the load level this project has a reading for and the owner has
committed to.

### 4.1 Sizing rule and margin

Size to the cells below, not to the first failing level:

1. **G2 at the declared mix is the binding commitment.** The owner decision of 2026-12-14
   commits G2 only at 25 players + 300 enemies per map server (29.0 KB/s, 28.4 KiB/s,
   `i1-20261210-p025-r1..r3`; Gates G2 "Owner decision"). So players per container is **25**.
   The same owner decision says tier sizing quotes G2 at the declared mix only.
2. **G1 margin at 25 players.** The 8.33 ms gate last passed at 100 players
   (`i1-20261210-p100-r1..r3`), a factor of **4** in players. Tick p99 at 25 players is 0.99 ms
   (0.99-1.48), against 8.33 ms: a factor of about **8.4** in p99 (8.33 / 0.99). Container CPU
   median is 7.6% of quota (max 17.2%) and there is no throttling (`i1-20261210-p025-r1..r3`,
   I1 §5.2).
3. **G2 margin at 25 players.** 29.0 KB/s against 50 KB/s: 21 KB/s below (50 − 29.0), a factor
   of about 1.7 (50 / 29.0). Shed is 0.87% of gathered updates (I1 §5.2), so the pass is not a
   shed artefact.
4. **Memory margin.** Working set 76 MiB at 25 players against a 256 MiB limit (I1 §5.2); the
   limit does not bind until well past this load.
5. **Why a factor of 4 and not less.** The brackets bound one container shape, on a shared
   burstable host, with bots that never attack, so real gameplay load is not in any cell (I1
   §9). The 100-player p99 moved 56% between D1 and I1 (section 5.1; the A/B of 2026-12-16 rules out the
   engine-hooks change and leaves the co-tenant share unmeasured), which shows that the tail at
   the upper cells is not stable across hosts and days. A tier that sits at a measured pass
   edge would be sized on a cell the project cannot reproduce. The 8.33 ms gate itself is an
   ASSUMPTION (Gates G1 "Source").
6. **Why not size to the 16.67 ms budget.** Last pass 125, first fail 150 are 25 players apart,
   the overrun count already reads 2-6 per minute at 125 and 14-21 at 150 (I1 §8), and from about
   45% container CPU up the histogram includes GC pauses, throttling and host scheduling delay
   that no arm separates (I1 §9). No tier uses it.

### 4.2 The tiers

| Tier (draft names) | Map-server containers | Players per container | Players per stack (arithmetic) | Status of each number |
|---|---|---|---|---|
| **Starter** | 1 | 25 | 25 | Fully covered: G1 `i1-20261210-p025-r1..r3`, G2 at the declared mix (owner decision), G7 `i1-20261210-p025-r1..r3`. G3 open, G5 partly met (section 2.1) |
| **Standard** | 2 (`map_01` and `map_02`; ADR-2 gives each map its own container), sharing one set of shared services | 25 | 50 | **Per-container cells only; the one co-hosted run: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading.** Two containers loaded at once on one host was run once on the shared `m7i-flex.large` (2026-12-21, Q2 record section 10): `map_01` counted 3 tick overruns in one 60 s window with both containers loaded at 25 players each (`q2co-20261221-s4-B-r1`; P2 allows at most 2), every other rule passed on both containers in all three valid B runs (`q2co-20261221-s4-B-r1..r3`, tick p99 2.55-4.13 ms), and the control rule counts no co-hosting effect, so the failure is not attributed to co-hosting. The control is formally not valid (drift check failed by 0.5 points of host busy) and the host read 71.0-74.5% busy with no player (`q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-c0-r2`). **No passing cell exists, so the two-container cell stays open** (section 3.2, closing run 2; the 2026-12-22 repeat, session 5, `q2co-20261222-s5-*`, was INCONCLUSIVE under 11.3 with three valid B runs passing P1-P10 and no passing control, Q2 record section 13); it is not a capacity, a CCU or a price (ADR-7). The second-map container exists in compose (`docker-compose.override.yml:68`) and has been measured **idle in I1; loaded once in Q2 (see above)**: 0.7-0.8% CPU (I1 §5.3) and 177.8-182.3 MiB of 256 MiB memory (`i1-20261210-c0-idle-r1`, `i1-20261210-c0-idle-r2`, 1.4). Its 8x idle memory was the #557 idle leak (about 0.10 MiB/min of uptime), now fixed: after the fix both containers idle at the same memory and load 25 players at 45.8-48.2 MiB `docker stats` max on the default enemy mix (`m557-20261215-loaded2-base`, `m557-20261215-loaded2-fix`, `measurements/2026-12-15-map02-memory-557.md`; dev PC, not the I1 VM). **Headroom:** 256 MiB per map container stays. The largest measured working set is 162 MiB at 200 players (I1), and with the leak fixed uptime no longer eats into the margin. A passing two-container reading does not exist (section 3.2 run 2: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading, `q2co-20261221-s4-B-r1`) |
| **Plus** (owner decision 2026-12-14) | 1 | 50 | 50 | G1 passes both thresholds 3/3 (2.42 ms, `i1-20261210-p050-r1..r3`, margin 3.4x to 8.33 ms), G2 39.4 KB/s (38.5 KiB/s) PASS. The owner widened the committed mix to 50 players + 300 enemies per map server on 2026-12-14 (section 4.3), so this cell is now committed. Margin to the 8.33 ms last pass (100) is a factor of 2, not 4 |

### 4.2.1 Provisioning Standard (issue #566)

The tenant scripts can now provision the Standard shape: one stack with `map_01` and `map_02`, each in its own
map-server container, sharing one set of gateway, Nakama, two Postgres and Redis.

```bash
cd backend/deploy
tenant/tenant.sh provision <id> --tier standard --apply   # 20-port block, both game UDP ports
tenant/tenant.sh tier <id> --to standard [--apply]        # upgrade an existing Starter tenant (dry run by default)
```

Operator detail, the port layout (indices 18 and 19), the `gamestate` connection budget (`2 x 8 + 4 = 20 <= 20`,
issue #565) and the downgrade refusal rules are in `deploy/docs/TENANTS.md`, section "Standard tier: two map
servers".

**This is provisioning only; it adds no measurement.** The loaded co-hosted run (section 3.2, closing run 2: both
containers loaded at once on one host, `docker stats` on both) is **still open**. **Status 2026-12-21:** it ran
once on a throwaway Standard tenant (Q2 record, `q2co-20261221-s4-*`) with result **FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading** (`map_01`, 3 tick
overruns in one window, `q2co-20261221-s4-B-r1`); the other rules passed, no co-hosting effect is counted, and
the control is formally not valid, so it did not close. **Status 2026-12-22:** the repeat with the redesigned
samplers ran as session 5 (`q2co-20261222-s5-*`, section 13) with result **INCONCLUSIVE under 11.3** (three valid
B runs passed P1-P10, the fixed drift check and the sampler-share bound failed), so it did not close either. The #557 follow-up named in 4.3 is measured and fixed
(GitHub issue closed 2026-12-15). Until a co-hosted run passes, no capacity, player ceiling or tier CCU is claimed
for a Standard tenant; the per-container cells in 4.2 are the only passing readings. The tenant watch probe covers `map_01` only, so a Standard
tenant's `map_02` server is not alerted on.

### 4.3 Owner decisions (2026-12-14)

1. **Standard is offered** although two loaded containers on one host are still UNKNOWN. This is
   an accepted risk, not a measured cell. Before the first Standard customer goes live, close the
   section 3.2 run 2 (both containers loaded, `docker stats` on both) and issue #557 (idle
   `map02` memory); until then Standard is sold with the per-container numbers only.
   **#557 status (2026-12-15):** cause measured and fixed (idle enemy-id churn leak, about
   0.10 MiB/min of uptime; `measurements/2026-12-15-map02-memory-557.md`). The container limit
   stays 256 MiB: the leak, not content, used the headroom, and the fixed server no longer
   consumes it with uptime. The GitHub issue is closed (2026-12-15).
   **Section 3.2 run 2 status 2026-12-21: attempted once with result FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading, so it is still open.**
   One throwaway Standard tenant, 25 + 25 sealed bots, three valid B runs (`q2co-20261221-s4-B-r1..r3`):
   `map_01` counted 3 tick overruns in one window in `q2co-20261221-s4-B-r1` (P2 allows 2); every
   other rule passed on both containers, no co-hosting effect is counted, and the control is formally
   not valid (drift check failed by 0.5 points of host busy). The host read 71.0-74.5% busy with no
   player (`q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-c0-r2`). Record:
   `measurements/2026-12-21-q2-cohost-load.md` section 10. **Status 2026-12-22: repeated once as session 5
   (`q2co-20261222-s5-*`, record section 13), result INCONCLUSIVE under 11.3**: three valid B runs
   (`q2co-20261222-s5-B-r2..r4`) passed P1-P10 on both containers with 0 overruns, but the fixed drift check and
   the sampler-share bound failed on a host about 99% busy before the tenant existed, so there is still no
   passing cell. This item stays a condition before the first Standard customer goes live.
2. **The committed mix is widened to 50 players + 300 enemies per map server**, so the 1x50 cell
   becomes the **Plus** tier. G2 is now committed at 25 and at 50 players (28.4 and 38.5 KiB/s,
   `i1-20261210-p025-r1..r3`, `i1-20261210-p050-r1..r3`); 100 and 200 players stay an accepted
   limit (Gates G2 "Owner decision"). Plus has a smaller G1 margin than Starter (factor 2 to the
   100-player last pass, against factor 4), which section 4.1 item 5 flags as the less stable
   region.
3. **Pricing** is still open.

For all tiers:

- **VM size: UNKNOWN** (section 3). A tier is not tied to an instance type yet. Starter density
  is bracketed on one dedicated `c7i-flex.large` (3.3: 6 loaded / 9 idle last pass, not a
  capacity); no other VM size was run.
- **Shared services:** one set of gateway, Nakama, two Postgres and Redis per stack, shared by
  the stack's map-server containers (section 1.2). Their idle memory is measured (section 1.4);
  their footprint under player load is UNKNOWN.
- **Dungeon servers:** not sized here. No run measured a dungeon container (Gates G5 "Gap":
  dungeon holds not covered).
- **The tier list is not a statement about CCU.** "Players per stack" is the product of two
  cited cells, nothing more.

---

## 5. Caveats

### 5.1 The 100-player p99 drift, I1 against D1: the code is ruled out, the co-tenant share is not measured

| Run | p99 at 100 players | Build | Host |
|---|---|---|---|
| `d1-20261209-r2-p100` (single run) | **4.72 ms** | `develop@6b52a5b` | shared VM |
| `i1-20261210-p100-r1..r3` (median; range) | **7.36 ms** (6.57-7.90) | `develop@7f3ded9` | shared VM |
| `g1ab-20261216-a-p100-r1..r3` (image A, before the engine hooks) | 4.95 ms (4.73-5.54) | `ffc164c8` | dedicated host |
| `g1ab-20261216-c-p100-r1..r3` (image C, the hooks merge) | 4.75 ms (4.53-4.83) | `eea53a7b` | dedicated host |
| `g1ab-20261216-b-p100-r1..r3` (image B, develop) | 4.59 ms (4.45-4.60) | `7723aa3f` | dedicated host |

I1 is 56% above D1 (7.36 / 4.72 = 1.56), and all three I1 runs are above D1's. The A/B of
2026-12-16 (G1 A/B §7.1, §7.4) separated the candidates this section used to list:

- **The Shared.GameLogic engine-hooks refactor is not the cause.** A, C and B read within the noise
  band of each other at 25, 50 and 100 players (no counted difference), and C and B, the two
  builds on either side of I1's `7f3ded9`, both read 4.59-4.75 ms. A regression that appeared and was fixed between C and B would
  not show (`7f3ded9` was not built).
- **The pre-registered rule credits the shared host's co-tenants** (B's range sits 1.97 ms below
  I1's, more than the 1.10 ms band). That is a result of eliminating the code in a bundle of five
  simultaneous differences (host family, co-tenants, PostgreSQL and Redis path, generator host,
  build). **The share of the co-tenants is not measured**, and D1, one day earlier on the same
  shared host, read 4.72 ms, at the dedicated host's level.
- **D1 being one run** is no longer needed to explain it: A on the dedicated host reads D1's level.

Until the other candidates are separated, the I1 reading stays "this build on this host on this
day". It is why section 4.1 keeps a factor of 4 below the last passing level.

### 5.2 Bandwidth beyond the declared mix is an accepted limit

At 300 engaged enemies, G2 fails from 100 players: 58.3 KB/s at 100, 68.4 at 125, 77.1 at 150,
91.3 at 200 (`i1-20261210-p100`, `p125`, `p150`, `p200`, `r1..r3`; I1 §8). The 200-player reading
is 4.6% below D1's 93.5 KiB/s because the receive ratio was 94.3% while the container was
throttled, not because the server sent less per snapshot (I1 §7.2). The owner accepted this
limit on 2026-12-14 and did not turn on `w20bt` or `cap3300` (Gates G2 "Owner decision"; priced
in I2). Position quantization on the wire is the chosen long-term lever, in the hosting backlog
(ClickUp 86ez0ffwp), not scheduled. A cell that passes G2 only by shedding is not accepted
(I2: `cap3300` 48.7 KiB/s with 45.6-61.7% of mentions shed).

### 5.3 The 1-vCPU CFS quota binds at 200

At 200 players the container median CPU is 94.7% of quota and it is throttled in **48.3%** of
periods (46.1-51.5%; 7.14 s of the 60 s window): `i1-20261210-p200-r1..r3` (I1 §5.2). The
200-player failure bounds this container shape, not the server code. What the code does with
more than one vCPU is not measured. Every GC at 200 is a gen1 collection (572 gen0 and 572 gen1
in the window), against 6 gen1 at 100-150 (I1 §7.1).

### 5.4 Other limits of the readings

- **Synthetic bots that never attack.** No death, respawn, projectile or loot load is in any
  cell (D1 §9; I1 §9). Enemies chase and decide attacks, but no player dies.
- **Shared, burstable host (I1).** Co-tenants were idle background, measured and not controlled
  (I1 §5.3, §9). The dedicated host of 2026-12-16 removed them for one container (G1 A/B). Another day can differ; the `load1` drift flag in I1 §5.1 shows how little
  moves a host figure.
- **Few container shapes.** I1 swept 1 vCPU / 256 MiB (I1 §3.8). 2 vCPU / 512 MiB is bracketed
  100 / 125 at 8.33 ms by the third attempt below and 0.5 vCPU / 256 MiB 75 / 100 at both
  thresholds by the 0.5 vCPU re-run below; CPU quotas above 2 vCPU are UNKNOWN. Closing run: the I1 sweep repeated at another
  `GAMESERVER_CPU_LIMIT`.
  **Attempt 2026-12-23 (G1 CPU shapes record, sections 5-6): INCONCLUSIVE, host busy; no cell
  ran.** It was pre-registered for 0.5 vCPU / 256 MiB and 2 vCPU / 512 MiB with a 1-vCPU anchor
  at 100 players on the shared test VM, separate-host generator. The pre-run host gate (`us + sy`
  median at most 40% of 2 vCPU over the 20 s settle) failed 20 of 20 checks in two 10-minute
  windows (medians 48.5-65.5% with only an idle server container of the session running), so both
  control attempts are NOT RUN (`g1cs-20261223-c0-idle-r1`, `g1cs-20261223-c0-idle-r2`) and no tick,
  CPU or throttling figure exists for either shape. 0.5 and 2 vCPU stay **UNKNOWN**; the closing
  run is unchanged (a quieter window on that VM, or a new pre-registration on another host
  arrangement, record section 12).
  **Retry 2026-12-23 (G1 CPU shapes retry record, sections 5-6): INCONCLUSIVE, one run per
  level.** The arm gate failed on the shared VM (5 of 5 checks, `g1csr-20261223-gate-1..5`), so
  the server ran on the dedicated `c7i-flex.large` with the generator on the shared VM. 8 runs,
  all valid; 15 base slots NOT RUN by the time stop rule. 0.5 vCPU / 256 MiB: 25 and 50 players
  pass in one run each, 100 players fails both thresholds in one run
  (`g1csr-20261223-rv-cpu050-p100-r1`, quota-bound). 2 vCPU / 512 MiB: 100 players passes in one
  run (`g1csr-20261223-rv-cpu200-p100-r1`). 0.5 and 2 vCPU stay **UNKNOWN** as brackets; the
  closing run is the same design with three runs per level in a slot long enough for it (record
  section 10).
  **Third attempt 2026-12-24 (G1 CPU shapes third attempt record, sections 4-5):** 30 runs,
  28 valid, run ids `g1cs3-20261225-*`, server on the dedicated `c7i-flex.large`, generator on the shared
  test VM, 1-vCPU anchor tied (median 4.85 ms, `g1cs3-20261225-cpu100-p100-r1..r3`). **Per-game-server
  result, one bracket per container shape, not a capacity (ADR-7):** 2 vCPU / 512 MiB last pass 100 /
  first fail 125 at 8.33 ms (`cpu200-p100-r1..r3` p99 6.36-7.52 ms; `cpu200-p125-r1..r3` 9.08-9.22 ms),
  16.67 ms last pass 100 / first fail 125 labelled mixed, p99 under 16.67 ms to 150 and over it at 200
  (`cpu200-p150-r1..r3`, `cpu200-p200-r1`, `-r3`). 0.5 vCPU / 256 MiB: **INCONCLUSIVE as registered**
  (2 valid runs at 25 and 50 after rule (h) fired on a co-tenant-starved run); last pass 75 / first
  fail 100 at both thresholds **only under the post-hoc Amendment A1** (`cpu050-p075-r1..r3` pass,
  `cpu050-p100-r1..r3` fail on sustained overruns with p99 5.30-7.35 ms, CFS-throttled 11.5-14.5%).
  Each is one dedicated 2-vCPU host, synthetic bots that never attack, no combat. 4, 8 and 16 vCPU
  stay **UNKNOWN**; 0.5 vCPU is UNKNOWN as a registered bracket in that attempt.
  **0.5 vCPU re-run 2026-12-25 (G1 0.5 vCPU re-run record, sections 4-5):** 17 runs, 17 valid, run ids
  `g1hc4-20261225-*`, same host roles, generator host quieted for the window (one deploy hold, three
  co-tenant projects stopped; one CI job ran throughout), anchor tied (median 4.74 ms). **0.5 vCPU /
  256 MiB: last pass 75 / first fail 100 at both thresholds, as registered** (`cpu050-p075-r1..r3` p99
  3.54-3.84 ms; `cpu050-p100-r1..r3` fail on sustained overruns, p99 6.52-7.86 ms, CFS-throttled
  13.7-16.2%). One dedicated 2-vCPU host, synthetic bots, no combat: a bracket, not a ceiling.
- **No sealing or GC share.** Neither has an arm that turns it off (I1 §9).
- **Gateway and TLS hop not in the path of the I1 cells.** `-join direct` (I1 §8). The G6 leg (section 2.1, G6 row) covers the gateway with TLS on, separately, with pre-signed JWTs; the G6 Nakama login round 2 rows cover Nakama-minted tokens at 25-100 players.
- **Max tick is a bucket bound** (I1 §9).
- **The 8.33 ms threshold is an ASSUMPTION** (Gates G1 "Source").

### 5.5 Gates still open

- **G3 is open.** It needs a clean rendered-client S09 on a quiet host (#473, Gates G3). The
  server-side soak `soak-i3-cloudsoak-20261209T042551Z` did not reproduce it (I3 §6) and does
  not close it.
- **G3 internet path: open.** Every server-side reading in this file came from a generator in
  the same VPC and AZ as the server, with in-VPC RTT well under 1 ms (I3 §3.4). I3 states that
  the soak is not a WAN path: "The generator is in the VPC; the owner's real clients are not"
  (I3 §3.4, §7). So no cell here says what a customer's player on the internet sees: snapshot
  gaps, loss, jitter and reconnect behaviour over a WAN are **UNKNOWN**. Closing run: a
  rendered-client S09 soak (#473) whose client reaches the server across the internet, on a
  quiet host. No run id exists yet. The I4 loss and jitter arms
  (`churn-i4-lc1-loss5-abrupt-20261209T141241Z`, `churn-i4-lc2-jitter-abrupt-20261209T142616Z`)
  injected uplink impairment on the generator's namespace of the AWS stack, not a WAN path
  (Gates G5 "Status" and "Gap").
- **G5 is partly met.** The #546 hold-start continuity and #544 graceful-leave harness fixes
  were measured in [churn-546](measurements/2026-12-14-churn-546.md) and
  [graceful-544](measurements/2026-12-14-graceful-544.md). Downlink loss and delay are measured in
  [downlink-g5](measurements/2026-12-14-downlink-g5.md), with one DC1 hold-start hp continuity
  miss; G5 remains open. The #545 fix passed its measurement 2026-12-15 on all six cells
  (25-player simultaneous release, 150 of 150 players persisted, 0 failed saves, 0 `53300`, peak
  5 `gamestate` connections against the limit of 20;
  [churn545-fix](measurements/2026-12-15-churn545-fix.md); runs
  `churn545-c0-r1-20261215T180049Z` to `churn545-c2-r2-20261215T190944Z`). Issues #544, #545
  and #546 are all CLOSED on GitHub (checked 2026-12-15 with `gh issue view`; closed
  2026-12-14T11:43Z, 09:39Z and 09:19Z). A WAN path, dungeon holds, map transfer, graceful
  churn under downlink faults and the Unity client's reconnect policy remain uncovered
  (Gates G5 "Gap").
- **G6 auth gate: PASS on this stack** (section 2.1). Nakama login under load is now read at 25-100
  players ([g6-nakama-login-r2](measurements/2026-12-25-g6-nakama-login-r2.md), `g6n2-*`, RESULT,
  gateway auth PASS in 11 of 11 valid cells). **Still open:** the round-2 100-player control
  (INVALID, host 90.0 and 92.5), run-to-run spread at 25 and 100 players, a quiet host (22 of 23
  cells ran unheld beside a `Runner.Worker`), returning-user login, many source addresses with the
  limiter on, a WAN path, more than 100 players, and the Unity client's login path.

---

## 6. Run id index

For a reviewer who wants to grep. Raw results live under `backend/loadtest/results/`.

| Record | Run ids used in this file |
|---|---|
| I1 (`develop@7f3ded9`) | `i1-20261210-p025-r1..r3`, `i1-20261210-p050-r1..r3`, `i1-20261210-p100-r1..r3`, `i1-20261210-p125-r1..r3`, `i1-20261210-p150-r1..r3`, `i1-20261210-p200-r1..r3`, `i1-20261210-c0-idle-r1`, `i1-20261210-c0-idle-r2` |
| G1 A/B (`ffc164c8`, `eea53a7b`, `7723aa3f`) | `g1ab-20261216-{a,c,b}-p{025,050,100}-r1..r3`, `g1ab-20261216-b-p100-r4..r6`, `g1ab-20261216-b-nocap-p100-r1..r3`, `g1ab-20261216-c0-idle-r1`, `g1ab-20261216-c0-idle-r2` |
| D1 (`develop@6b52a5b`) | `d1-20261209-r2-p025`, `d1-20261209-r2-p050`, `d1-20261209-r2-p100`, `d1-20261209-r2-p200`, `d1-20261209-c0-idle` |
| I2 (bench, not a load run) | `bwi2-<arm>-<movement>-02` (cited only through Gates G2) |
| I3 | `soak-i3-cloudsoak-20261209T042551Z`, `soak-i3-cloudctrl-20261209T041457Z` |
| Tenant density (`c854df93`; second session of `2026-12-17-tenant-density.md`) | `dens-20261217-c0-r1..r3`, `dens-20261217-smoke-n01`, `dens-20261217-n01-idle-r1,r2,r4` (r3 INVALID), `dens-20261217-n02-idle-r1..r3` ... `n09-idle-r1..r3`, `dens-20261217-n01-p025-r1..r3` ... `n06-p025-r1..r3`, `dens-20261217-n07-p025-r1` (stop run). `n10` idle was not run (tenant start failed); `c0post-r1..r3` NOT RUN. The first session (`9ba863a`) issued no run id |
| I4 | `churn-i4-c0-ctrl-20261209T123944Z`, `churn-i4-c1-abrupt-20261209T125233Z`, `churn-i4-c2-graceful-20261209T130605Z`, `churn-i4-c3-abrupt-long-20261209T131939Z`, `churn-i4-lc1-loss5-abrupt-20261209T141241Z`, `churn-i4-lc2-jitter-abrupt-20261209T142616Z` |
| #557 idle memory (`07d649c0` against the fix, dev PC) | `m557-20261215-idle-before`, `m557-20261215-idle-noenemies`, `m557-20261215-idle-after`, `m557-20261215-loaded2-base`, `m557-20261215-loaded2-fix`, `m557-20261215-retain-bench` |
| Q2 co-hosted Standard tenant (`fb78ea48`; session 4 of `2026-12-21-q2-cohost-load.md`, section 10) | `q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-A-r1..r3`, `q2co-20261221-s4-B-r1..r3`, `q2co-20261221-s4-Ap-r1`, `q2co-20261221-s4-c0-r2` (10 timed runs, all valid). Sessions 1-3 issued no valid run id; the session-3 ids (`session3-run2` .. `run10`) are void |
| Q2 co-hosted Standard tenant, session 5 (anchor `d5c2300a`; `2026-12-21-q2-cohost-load.md`, section 13; raw `backend/loadtest/results/2026-12-22-q2co-d5c2300/session5-1/`) | `q2co-20261222-s5-ns-r1`, `s5-c0-r1`, `s5-A-r1..r3`, `s5-B-r1` (INVALID, window edge), `s5-B-r2..r4`, `s5-Ap-r1`, `s5-c0-r2`, `s5-ns-r2` (12 timed runs, 11 valid), plus smokes `s5-smoke-m01`, `s5-smoke-m02`. Four earlier attempts (anchors `43f9c8d8`, `ee7fbee4`, `994f2b4f`, `fcc25a68`) stopped before any timed run and issued no valid run id |
| G1 CPU shapes (pre-registration `95ea3b83`; `2026-12-23-g1-cpu-shapes.md`, sections 5-6; raw `backend/loadtest/results/2026-12-23-g1-cpu-shapes-95ea3b8/`) | `g1cs-20261223-c0-idle-r1`, `g1cs-20261223-c0-idle-r2`: both **NOT RUN** (host busy at the pre-run gate). No cell id (`g1cs-20261223-cpu050-*`, `cpu100-*`, `cpu200-*`) was issued a window; none carries a number |
| G1 CPU shapes retry (pre-registration `4e32e457`; `2026-12-23-g1-cpu-shapes-retry.md`, sections 5-6; raw `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`) | `g1csr-20261223-rv-c0-idle-r1`, `g1csr-20261223-rv-cpu100-p100-r1`, `g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`, `-p100-r1`, `g1csr-20261223-rv-cpu200-p100-r1`, `g1csr-20261223-rv-cpu100-p100-r2` (closing anchor), `g1csr-20261223-rv-c0-idle-r2` (8 timed runs, all valid); arm-gate checks `g1csr-20261223-gate-1..5` (not runs). No primary-arm id (`g1csr-20261223-cpu*`, `g1csr-20261223-c0-*`) was issued a window |
| G1 CPU shapes third attempt (pre-registration `f0c18490`, Amendment A1 `1f36dadf`; `2026-12-25-g1-cpu-shapes-r3.md`, sections 4-5; raw `backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/`) | `g1cs3-20261225-c0-idle-r1`, `-r2`; `g1cs3-20261225-cpu100-p100-r1..r3` (anchor); `g1cs3-20261225-cpu050-p025-r1`, `-r2`, `-r3` (INVALID), `-r4`; `cpu050-p050-r1..r3`; `cpu050-p075-r1..r3`; `cpu050-p100-r1..r3`; `g1cs3-20261225-cpu200-p100-r1..r3`; `cpu200-p125-r1..r3`; `cpu200-p150-r1..r3`; `cpu200-p200-r1`, `-r2` (INVALID), `-r3` (30 runs, 28 valid, 0 NOT RUN) |
| G1 0.5 vCPU re-run (pre-registration `7d6fedbb`, Amendment B1 `79864af1`; `2026-12-25-g1-half-cpu-r4.md`, sections 4-5; raw `backend/loadtest/results/2026-12-25-g1-half-cpu-r4/7d6fedb/`) | `g1hc4-20261225-c0-idle-r1`, `-r2`; `g1hc4-20261225-cpu100-p100-r1..r3` (anchor); `g1hc4-20261225-cpu050-p025-r1..r3`; `cpu050-p050-r1..r3`; `cpu050-p075-r1..r3`; `cpu050-p100-r1..r3` (17 runs, 17 valid, 0 NOT RUN) |
| G6 Nakama login round 2 (pre-registration `f37323c4`; `2026-12-25-g6-nakama-login-r2.md`, section 5; raw `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/`) | `g6n2-<arm>-p<N>-r<n>-<UTC stamp>`; valid pairs `g6n2-pre-ramp-p100-r1-20261224T190716Z` / `g6n2-nak-ramp-p100-r1-20261224T190932Z`, `g6n2-pre-ramp-p50-r1-20261224T191544Z` / `g6n2-nak-ramp-p50-r1-20261224T191756Z`, `g6n2-pre-ramp-p50-r2-20261224T194022Z` / `g6n2-nak-ramp-p50-r2-20261224T194241Z`, `g6n2-pre-ramp-p25-r2-20261224T194805Z` / `g6n2-nak-ramp-p25-r2-20261224T195020Z`; 23 starts, 7 INVALID, full list in record section 5.1 |
| Rendered-client soak (outside this repo's measurements) | `20261023T071851Z-S09-i9fl` (Gates G3) |

Related: `READINESS-GATES.md`, `ARCHITECTURE-DECISIONS.md` (ADR-7), `deploy/docs/TENANT-ISOLATION.md`,
`MEASUREMENT.md`.
