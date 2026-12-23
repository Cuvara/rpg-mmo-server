# Tenant isolation harness

Evidence tool for ClickUp J1: **load or a crash in tenant A must not affect tenant B** when both run on one host as separate compose projects.

The harness lives in `backend/deploy/tests/isolation/`:

| File | What it does |
|------|--------------|
| `isolation-check.sh` | Static check. Reads two tenant env files (and optionally resolved compose config) and reports every place A and B share something. Never calls docker. |
| `noisy-neighbour.sh` | Live procedure. Prints a plan by default. With `--apply` it provisions two tenants, stresses A, measures B and writes a report. |
| `isolation_test.sh`, `noisy_neighbour_test.sh` | Offline shell tests with shims. They need no docker. |
| `fixtures/` | Env files used by the tests, including a deliberately clashing pair. |

**Status (2026-12-15, r4): closing rule PASS, condition 9 can be CLOSED.** Run `iso-r4-20261215-r1` repeated the six r3 phases on a new dedicated, since terminated `m7i-flex.large` VM with two throwaway sealed tenants at the default limits. The closing rule was fixed before measurement: every persistent in-container B latency median and p95 must be PASS in every phase, judged against r4's own A-idle baseline. All 24 inner checks (four metrics in each of six phases) passed with zero failed inner probes and zero NOT_MEASURED. B Postgres inner p95 peaked at 0.177 ms and B Redis inner p95 at 0.133 ms, against bounds of about 10.08 ms. The unchanged `docker exec` probes still FAIL in 10 checks (totals 116 PASS, 10 FAIL, 96 INFO, 0 NOT_MEASURED, exit 1), and the exec-only controls rose with them (Postgres exec median 58.918 ms at baseline, 83.801 / 90.043 / 76.740 ms in `cpu` / `pgbench` / `redis`), which supports exec/process-start contention as the cause. All 16 cross-tenant probes were refused, with zero B restarts and zero OOM kills. Limits: the inner bounds are dominated by the 10 ms floor (baselines about 0.05 ms), so they rule out 10 ms stalls only within the sampled windows, not relative rises (for example `pgbench` Postgres inner p95 0.079 to 0.124 ms). Each inner batch is 20 back-to-back queries of about 0.05 ms, about 1-3 ms of wall time in a 30 s phase; stalls outside those windows are not measured. This is a limit of the evidence, and CLOSED still follows from the stated rule; B was idle and each burst was 20 samples; the optional CPU-limit arm was not run; the tenant scripts expose no I/O-limit setting (finding). Record: [drills/2026-12-15-isolation-r4.md](drills/2026-12-15-isolation-r4.md), raw output in `drills/2026-12-15-isolation-r4/`. The run sets no tenants-per-host number; owner decision D3 is unchanged.

**Earlier status (2026-12-15, r3): one live run, verdict FAIL.** Run `iso-live-20261215-r3` ran on a dedicated, since terminated VM (`m7i-flex.large`, 2 vCPU, 8 GiB, Ubuntu 24.04, `ap-southeast-2`) with two throwaway tenants at the default limits. Final report totals: 80 metric PASS, 10 metric FAIL, 16 probe PASS, 0 NOT_MEASURED and 36 resource INFO rows. The 10 FAILs are all database probe latency of B (Postgres and Redis median or p95) in the `cpu`, `pgbench` and `redis` phases. Tick rate, tick p50/p99 and gateway RTT passed in all six phases, B had no failed probes, restarts or OOM kills, and every cross-tenant probe was refused. Record: [drills/2026-12-15-isolation-live.md](drills/2026-12-15-isolation-live.md), with raw output in `drills/2026-12-15-isolation-live/`. Two earlier attempts (`r1`: invalid zero-Hz control; `r2`: FAIL, plugin built too late) are retained there as diagnostics only.

What the run does and does not show: it measured increased end-to-end database probe latency under A's load, at idle B (no connected players). The evidence points mostly to `docker exec`/client-start overhead on a contended host: baseline probes already take about 60 ms, B's game Postgres CPU samples in the FAIL phases are 0.00-0.02%, and both database probes rise together even when only one of A's databases is stressed. No in-container service latency or exec-only control was measured in r3, so attribution was incomplete then; r4 (above) measured both. Gateway RTT also rose slightly while staying inside the bound; tick metrics passed. r3's own verdict stays FAIL; r4 supersedes its open question for the harness path, and owner decision D3 remains the alternative. The run sets no tenants-per-host number, capacity or availability figure. The static check proves only that the configuration of two tenants does not collide.

Related: `backend/deploy/tenant/` (the scripts that provision, start and stop tenants; provisioning writes `GAMESERVER_SEALED=require` by default, so the harness append of `GAMESERVER_SEALED=require` when no active assignment exists is kept only as a safety net for env files that predate that default, and it aborts the run if it fails; the harness then starts each tenant with `--build-plugin`), `backend/deploy/preflight-isolation.sh` (host preflight, owned separately), and `docs/TENANTS.md`.

## What is checked statically

Run:

```bash
cd backend/deploy
bash tests/isolation/isolation-check.sh <tenantA.env> <tenantB.env>
# optional: compare fully resolved compose output too
bash tests/isolation/isolation-check.sh A.env B.env --compose-config a.json b.json [--compose-file docker-compose.yml]
```

Env files are the ones written by `tenant/provision-tenant.sh`. They are parsed as `KEY=VALUE` text and never sourced. The last active assignment of a key wins; commented lines are ignored. For `--compose-config`, produce each JSON with `docker compose ... config --format json` for that tenant. That needs `jq` or `python3`; without either the check prints `SKIP compose-config`.

Output is one line per result: `PASS <check>`, `FAIL <check>: <detail>`, `WARN known-gap <bind>`, or `INFO ...`. Details name keys, never secret values (secrets are compared by hash). Exit codes: `0` no FAIL, `1` at least one FAIL (the line names the clash), `2` usage error or unreadable input.

| Check | A clash (FAIL) is |
|-------|-------------------|
| `project` | `COMPOSE_PROJECT_NAME` empty, or the same in A and B. Volumes and networks are per project, so the same project means the same Postgres data. |
| `prefix` | `COMPOSE_NAME_PREFIX` empty (the compose default `rpg` is shared) or equal in A and B; any `container_name` in an unprofiled or `realtime` service in the compose file that does not use the prefix; any resolved container name used by both. |
| `ports` | Any of the 18 port keys (gateway, game server, both Postgres, Redis, Nakama, Grafana, Prometheus, OTLP, Loki, MinIO) missing, invalid, duplicated inside one tenant, or equal between A and B. `GAMESERVER_PUBLIC_ADDR` port is included. |
| `db` | Postgres host ports (`POSTGRES_PORT`, `POSTGRES_GAME_PORT`, the port in `GAME_DB_URL`) shared, or the same project name. The same database name in two distinct instances is only an `INFO`. |
| `credentials` | A secret key empty, a `<random>` or `<reused>` placeholder, or equal (by hash) between A and B. Keys: Postgres and game DB passwords, `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, Nakama console/server/HTTP keys, Grafana admin password, `TRANSPORT_KEY`, and any `MINIO_*` user, password, key or token present. |
| `redis` | `REDIS_PORT` missing, shared; `REDIS_PASSWORD` empty (Redis would run without auth), a placeholder, or shared. |
| `tls` | Both tenants have the same non-empty `TLS_DIR` after path normalisation, or their `tls.crt` resolves to the same file (including symlinks and hardlinks), or readable certificates have identical bytes. Each tenant must hold its own certificate and private key; sharing a certificate implies shared access to its identity. The check reads only the public certificate, never the private key, and reports key names without certificate content. Empty or absent `TLS_DIR` is allowed for plaintext local tests. Fixed in-container `GATEWAY_TLS_*`, `NAKAMA_TLS_*`, `NAKAMA_TLS_PIN` and `NAKAMA_URL` values may match. |
| `networks-volumes` | A top-level network or volume in the compose file with an explicit `name:` that does not use the project or prefix variable, or `external: true`. Both are shared across projects. |
| `host-namespaces` | An unprofiled or `realtime` service with `network_mode: host`, `pid: host` or `ipc: host`; services exclusive to other profiles are skipped. |
| `bind-mounts` | A writable absolute host bind (for example `/var/lib/...:/data`) in an unprofiled or `realtime` service; services exclusive to other profiles are skipped. |
| `compose-config` (only with `--compose-config`) | Resolved project name, container name, network name, volume name or writable bind source used by both tenants, or a host namespace. TLS directory mounts at `/nakama/tls` and `/etc/gateway/tls`, and certificate mounts at their `tls.crt` paths, are also compared using the `tls` rules, even when read-only and without `TLS_DIR` env hints. |

The compose-file parser checks unprofiled services and services that include the `realtime` profile, matching tenant startup. Service records in other profiles are ignored; top-level network and volume checks still apply. Block list items under `profiles:` and `volumes:` must be indented beyond the attribute; indentless lists are unsupported (an indentless realtime entry can cause a service to be skipped). Use resolved `--compose-config` JSON for that layout.

Allowed binds in that service scope, reported as `WARN known-gap` and not as FAIL:

- Read-only absolute host binds (`:ro`). They cannot be written, but they expose host-global state to the container. The Docker socket proxy and node-exporter's `/proc`, `/sys` and `/` binds are outside the realtime profile, so the checked-in compose file emits no warnings for them. Shared TLS material is checked separately and fails even when mounted read-only. See the gaps below.
- A **writable repo-relative bind**. Every tenant started from `backend/deploy` would share that directory. The Nakama service's `./modules` bind was one; it is mounted `:ro` since the hosting-w6 change, so it is no longer reported.

## Live procedure

`noisy-neighbour.sh` without `--apply` prints the numbered plan with every command, resolved from the tenant env files when they exist and with placeholders otherwise. It makes no docker call and writes no file. Use it to review exactly what a run would do.

```bash
bash tests/isolation/noisy-neighbour.sh                                  # plan only
bash tests/isolation/noisy-neighbour.sh --apply --scratch-host-ack       # the run
```

`--apply` provisions two tenants, floods ports and kills a game server. It is refused without `--scratch-host-ack` (or `ISOLATION_SCRATCH_HOST=1`), and refused while a non-tenant compose project listed in `environments.tsv` is running on the host. **Run it on a scratch host only.**

Options: `--tenant-a` and `--tenant-b` (defaults `iso-a` and `iso-b`; A is stressed, B is measured), `--run-id`, `--out` (default `./isolation-runs/<run id>`), `--duration` (seconds per stress phase, default 30), `--samples` (probes per measurement, default 20), `--tolerance-pct` (default 20), `--floor-ms` (default 10), `--keep` (leave both tenants running).

Before the first run on a cold host, pre-pull the Redis inner-probe sidecar image: `docker pull python:3.12-alpine`. The image name is hard-coded, not digest-pinned, and the harness does not pull it. A cold pull inside the 30 s probe timeout can leave the baseline `NOT_MEASURED`. A failed exec-only control (INFO) also makes the run INCOMPLETE (exit 3), because the `NOT_MEASURED` check runs before the INFO check.

Steps of a run:

1. Check the scratch-host acknowledgement and that no registered non-tenant stack runs.
2. Write the report header, including the expected values, **before any measurement**.
3. Provision both tenants with `tenant/tenant.sh`, append `GAMESERVER_SEALED=require` to each env file only if no active `GAMESERVER_SEALED` assignment exists (preserve existing values), then start both with `tenant/tenant.sh start <id> --build-plugin --apply`. The plan prints this conditional append and the startup commands.
4. Run `isolation-check.sh` on the two env files. FAIL aborts the run.
5. Wait for B's game server to answer `/status`.
6. Record B's baseline.
7. For each stress phase, start the stress container (what bounds each one is in the table below), measure B halfway through, then remove it.
8. Run the cross-tenant reachability probes.
9. Write the verdict.
10. Cleanup: a trap removes every stress container by run-id label and stops the tenants this run provisioned, unless `--keep`. The run does **not** deprovision them (see Cleanup below).

Stress phases, all against A. Every stress container carries two labels: `cuvara.isolation.run=<run id>` (cleanup) and `com.docker.compose.project=<A's project>` (so `docker ps` lists it with A). **The project label is bookkeeping only. It does not limit anything.** What bounds each container is its own `--cpus` and `--memory`, in the table. `GAMESERVER_CPU_LIMIT` and `GAMESERVER_MEM_LIMIT` are read from A's env file (defaults 1.0 and 256M).

| Phase | What runs | What bounds it |
|-------|-----------|----------------|
| `cpu` | A container on A's network that runs one busy loop per started CPU of its cap. | `--cpus` = A's `GAMESERVER_CPU_LIMIT` (the most CPU one of A's services may use). Loops are the cap rounded up, at least one. It does not saturate the host: a tenant cannot, so the phase does not claim to. |
| `memory` | A container on A's network that allocates until its cgroup limit kills it. **This exercises only that container's limit, not A's game server memory.** | `--memory` and `--memory-swap` = A's `GAMESERVER_MEM_LIMIT`; `--cpus` = A's `GAMESERVER_CPU_LIMIT`. |
| `connections` | A container on the **host network** that opens many TCP connections to A's gateway port and sends UDP datagrams to A's game port on the host loopback. | `--cpus` = `ISOLATION_CLIENT_CPUS` (default 1.0). The packet rate is bounded by the client CPU and the host, not by A. |
| `pgbench` | `pgbench` (16 clients) from a client container on A's network against A's game Postgres. | Client container `--cpus` = `ISOLATION_CLIENT_CPUS` (default 1.0). The load it creates lands on A's Postgres, which has its own `POSTGRES_GAME_CPU_LIMIT` and `POSTGRES_GAME_MEM_LIMIT`. |
| `redis` | `redis-benchmark` from a client container on A's network against A's Redis. | Client container `--cpus` = `ISOLATION_CLIENT_CPUS` (default 1.0). The target has `REDIS_CPU_LIMIT` and `REDIS_MEM_LIMIT`. |
| `kill` | `docker kill -s KILL` of A's game server (kill -9). | Nothing to bound; one container. |

The client CPU of the load generators is therefore capped, but it is still host CPU that tenant A's own services could not use. A full host-saturation phase (no cap) is **not** part of the harness: it would measure the kernel scheduler under a load no tenant configuration can produce, and B's result would not say anything about isolation between tenants. It stays a known gap (CPU limits are quotas, below).

Metrics recorded for B at baseline and in each phase:

- Tick rate from `/status` (`achieved_tick_hz`). A zero-Hz reading (the game server's first `/status` interval has not elapsed) is rejected as a baseline and re-read.
- Tick p50 and p99. `/status` has no tick percentile field today, so `tick_p50_ms` and `tick_p99_ms` come from the `/metrics` tick-duration histogram, computed from the same pair of scrapes, and are histogram bucket upper bounds. If neither works, the metric is `NOT_MEASURED`. With no connected players B stayed in the first 0.5 ms bucket in every phase, so these two metrics have little resolving power at idle.
- Gateway RTT (`rtt_median_ms`, `rtt_p95_ms`): timed TCP connect from the host to B's published gateway port, `--samples` probes. It includes process overhead and covers loopback connection setup only, not WAN, player or gameplay latency.
- Postgres and Redis latency (`pg_*`, `redis_*`): `--samples` timed probes through `docker exec`, with median, p95 and failed-probe count. The probes include docker-exec overhead, which is why a latency floor exists. These are the original probes, unchanged, and are still judged.
- Persistent in-container latency (`pg_inner_*`, `redis_inner_*`): one long-lived `psql` connection inside B's game Postgres with `\timing`, and one stdlib Python RESP connection in a `python:3.12-alpine` sidecar that shares B Redis's network namespace. Each measures `--samples` trivial queries (`select 1`, `PING`) per phase, so docker-exec and client startup are outside the timers (authentication and startup happen before timing). Median, p95 and failed-probe count are judged with the same latency bound as above. A missing or invalid batch is `NOT_MEASURED`, never a pass. The Postgres probe uses the Unix socket inside its container and Redis uses loopback in its namespace, so they exclude the Docker network path.
- Exec-only controls (`exec_pg_*`, `exec_redis_*`): `--samples` timed `docker exec <B container> true` runs against both B database containers, at baseline and in every phase. They are `INFO`, not judged. `pg_minus_exec_*` and `redis_minus_exec_*` are old-probe percentile minus control percentile, also `INFO`. The percentiles come from independent samples, so the differences can be negative and are not a corrected service latency.
- Restart count, OOM-killed containers and whether B's game server is up.
- CPU and memory percent per B container. These are recorded but not judged, because a neighbour on shared cores may legitimately move them.

Cross-tenant reachability probes run from a throwaway container on **A's network**. They try B's Postgres (5432), game Postgres (5432), Redis (6379), gateway (8000), game server metrics port (9101) and Nakama (7350), each by container name and by **every IP** of that container (one per network it is attached to, read from `.NetworkSettings.Networks`). Every probe must be REFUSED. A **control probe** first connects to A's own Redis. If the control fails, the probe container cannot reach anything, a refusal would prove nothing, and the probes are `NOT_MEASURED`.

The probe container and the stress containers join the network `<project>_default` of A. That name is an assumption: `docker-compose.yml` declares no top-level `networks:` today, so compose creates the default network. If the compose file later splits services over several networks (for example separate data and edge networks), the harness keeps using `<project>_default` for its own containers. The probes by IP still try every IP of B, but a path through a new network is not exercised from A's side until `network()` in `noisy-neighbour.sh` is changed.

The probes do **not** cover ports that a tenant publishes on `0.0.0.0` of the host. Those are reachable from A's containers through the host address by design, so they are not probed. This is a gap (see below), not a pass.

## Cleanup

`noisy-neighbour.sh` stops the tenants it provisioned (unless `--keep`) and removes its stress containers by label. It does **not** deprovision the tenants. Their registry rows, env files and volumes stay, so a second run with the default ids stops at `provision iso-a failed`. Remove them, one command per tenant, from `backend/deploy`:

```bash
bash tenant/tenant.sh deprovision iso-a            # dry run: prints the teardown commands
bash tenant/tenant.sh deprovision iso-a --apply    # deletes the tenant databases and other named volumes
bash tenant/tenant.sh deprovision iso-b --apply
```

`deprovision` refuses while containers of the tenant still exist (`--keep` leaves them). Run `tenant.sh stop <id> --apply` first. Alternatively pick other `--tenant-a` and `--tenant-b` ids for the next run. If a run is killed hard, remove leftover stress containers with `docker rm -f $(docker ps -aq --filter label=cuvara.isolation.run=<run id>)`.

## How to read the report

The run writes `<out>/report.md` (for people) and `<out>/report.tsv` (columns `run_id kind phase metric baseline stressed delta_pct limit verdict`), plus raw `measure-<phase>.tsv` and metrics scrapes.

- **Run id**, git SHA, host, date, durations and the tolerance are at the top of `report.md`.
- **Expected values** come next. They are written before the first measurement, so the verdict cannot be adjusted to fit the result.
- Each metric has a verdict:
  - `PASS`: B is within the limit.
  - `FAIL`: B moved outside the limit.
  - `NOT_MEASURED`: the baseline or the stressed value could not be read, or the stress command failed. This is never a pass.
  - `INFO`: recorded, not judged (CPU and memory percent).
- Closing rule (fixed before the r4 run): condition 9 can close only when every persistent in-container B latency median and p95 is PASS in every phase; any missing or failing inner metric leaves it open. The old exec-probe verdict and the exit code are unchanged by this rule, so a run can exit 1 on exec-probe FAILs and still satisfy it; read the two separately. The inner bound is `max(baseline * 1.2, baseline + 10 ms)`, so with baselines near 0.05 ms the 10 ms floor decides: it rules out 10 ms stalls only within the sampled windows (each inner batch is 20 back-to-back queries of about 0.05 ms, about 1-3 ms of wall time in a 30 s phase; stalls outside those windows are not measured), not relative rises. This is a limit of the evidence; CLOSED still follows from the stated rule.
- Limits: tick rate must stay at or above baseline minus the tolerance. Tick p99 and the latency medians and p95 must stay at or below baseline plus the tolerance, or baseline plus the floor, whichever is larger. Failed probes and restarts must not exceed baseline. OOM-killed containers must be 0. B's game server must be up.
- Tick p50 and p99, RTT median and p95 use the same latency bound as the database probes.
- **The tolerance (20%) and the latency floor (10 ms) are still a PROPOSAL, not calibrated.** Runs `iso-live-20261215-r3` and `iso-r4-20261215-r1` applied them as fixed before measurement, on one host class, idle B, one run each. The record does not claim calibration. r3's numbers show the limit is tight for the docker-exec database probes: baseline B Postgres median was 63.047 ms (limit 75.656), and the `cpu`, `pgbench` and `redis` phases reached 89.374, 96.215 and 81.767 ms. A PASS still means "within an unvalidated guess", and so does a FAIL on those probes: more than one run is needed to separate noise from contention.
- A run that stops early ends with `Verdict: ABORTED`. Nothing above that line proves isolation.

Exit codes of `noisy-neighbour.sh`: `0` PASS (nothing FAILed and nothing NOT_MEASURED), `1` FAIL or the run aborted, `2` usage error or refused to run, `3` INCOMPLETE (no FAIL, but some metric or probe is NOT_MEASURED, so the run proves nothing about it).

A PASS from one run on one scratch host does not prove isolation under production load. r3 FAILed on end-to-end database probe latency; r4 resolved that for the harness path: the persistent in-container probes passed in every phase and the exec-only controls rose with the old probes. r4 measured idle B in 20-sample bursts at the default limits. The optional second arm with explicit CPU limits on A was not run (`*_CPU_LIMIT` keys are copied from the env template and used by compose, so it is possible), and no tenant I/O-limit setting exists, so none was tried; that is a finding, and the tenant scripts were not changed. A future run should add a loaded-B workload and fix thresholds before measurement.

## Host ports across tenant trees

The static `ports` check compares two env files, and the allocator in `tenant/provision-tenant.sh` reads only its own tree's registry (`tenant/state/tenants.tsv`) plus `environments.tsv`. Two tenant trees with separate registries on one Docker host cannot see each other's blocks there. In the s12 drill a fresh provision chose slot 0 while another tree's tenant containers published ports 20000 to 20010, and `preflight-isolation.sh` (check 3) refused it correctly.

The allocator now also consults the live host for a fresh block (and for the stored block of `--reuse-secrets` when the tenant has no registry row): host ports published by running containers (`docker ps`, `docker port`) and TCP and UDP listeners from `ss -ltun`. Ports held by containers of the tenant's own compose project never count. A slot with any other held port is skipped (`Live port check: skipped slot N (port P held on this host)`). Under `--apply` the check fails closed when Docker is unavailable; `TENANT_PORT_CHECK=skip` bypasses it explicitly. Details: [TENANTS.md, Live host ports](TENANTS.md#live-host-ports).

This only steers the allocator. `preflight-isolation.sh` stays the authority on ports and container names and still runs before anything is written; a port taken between allocation and start is still refused there. Two tenant trees on one host also need distinct tenant ids, because the container names `rpgt-<id>-*` would collide (the preflight checks container names).

## Known gaps

A compose-per-tenant setup on one host separates names, networks, volumes, credentials and cgroup limits. It cannot close the gaps below. The harness does not measure them away, and a PASS does not cover them.

| Gap | Why it stays open | What would close it |
|-----|-------------------|---------------------|
| Shared kernel | Containers are cgroups and namespaces. A kernel bug, a kernel panic or an escape hits every tenant. | A separate VM or host per tenant (or a microVM runtime). |
| Shared disk I/O | No `blkio`/io limits are set. One tenant's `pgbench` or fsync storm can starve another's WAL fsync, and the memory and CPU limits do not help. The harness probes latency but does not isolate the disk. | A separate disk or volume per tenant, or io limits (`blkio` weights and `device_*_bps/iops`) with a measured value. |
| Shared NIC and host network stack | Bandwidth, the conntrack table, UDP receive buffers and the ephemeral port range are host-global. A UDP or connection flood on A can fill conntrack or drop B's packets. | Per-tenant NIC or VLAN, traffic shaping (`tc`) per tenant, per-tenant conntrack limits, or separate hosts. |
| Shared Docker daemon | A daemon restart or hang stops every tenant. The Docker socket is reachable through the socket-proxy bind, and a compromise there reaches all tenants. | A daemon per tenant (VM or rootless daemon), or separate hosts. |
| Host-global read-only binds | node-exporter binds `/proc`, `/sys` and `/` read-only; the socket proxy also mounts the Docker socket read-only. These services are outside the realtime tenant profile and the static compose-file check skips them (no WARN in the checked-in compose file). If included in its service scope, read-only absolute binds produce WARN. They expose host state of every tenant to that container when enabled. | Run the exporter once per host, outside tenant projects, or drop the binds. |
| Host ports published on `0.0.0.0` | Reachable from A's containers through the host address by design. The reachability probes do not cover them. | Bind published ports to `127.0.0.1` or a per-tenant interface, plus host firewall rules. |
| Memory overcommit | Limits can sum to more than host RAM. When the host runs out, the kernel OOM killer picks a victim from any tenant, and the memory phase does not test this (it only hits one container's own limit). | Keep the sum of limits below host RAM (the harness does not check this), or give tenants separate hosts. |
| CPU limits are quotas, not reservations | A quota caps a tenant. It does not guarantee it cores, so A's burn on shared cores can still slow B under contention. The `cpu` phase burns exactly A's quota, so it measures that case; whole-host saturation is not measured. Run `iso-live-20261215-r3` saw it: B's database probe latency FAILed the bound in the `cpu` phase (Postgres median 89.374 ms against 75.656) on 2 shared vCPUs. | CPU pinning (`cpuset`) or reserved shares, measured, or separate hosts. |

Observed in run `iso-live-20261215-r3` (see the record; r4 repeated the phases and saw the same exec-probe rise with in-container latency staying under 0.2 ms): the `pgbench` and `redis` phases also moved B's Postgres and Redis probe latency past the bound. The common rise points mostly to the shared exec/process-start path on contended host CPU; the run cannot quantify the portion inside B's services or establish a disk-I/O cause. Shared disk, CPU and Docker daemon gaps remain open. Still unmeasured: host published ports, full NIC saturation, shared kernel or daemon failure, host OOM, loaded-player RTT, and reachability from A's `game-data` and `edge` networks (the probe origin is the default network only).

## Related

- `backend/deploy/tenant/`: provision, start, stop and deprovision scripts used by the live run.
- `backend/deploy/preflight-isolation.sh`: host-level preflight, separate from this harness.
- `backend/deploy/docs/TENANTS.md`: tenant model.
