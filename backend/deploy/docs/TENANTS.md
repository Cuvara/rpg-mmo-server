# Tenants: one customer = one isolated stack on one host

**Status: spike.** This documents `backend/deploy/tenant/`. It prepares separate
compose identities, port blocks and secrets for customer stacks on a host that
already runs `dev`, `staging` and `production`. Live stack isolation has not been
verified by the offline tests. It is not
wired into CD and has not been load tested. See [Limitations](#limitations).

The scripts only prepare files and **print** commands. They never run
`docker compose`, `stack.sh up/down`, or any container start or stop.
`deprovision-tenant.sh --apply` makes one read-only `docker ps -a` query
(see [Teardown order](#teardown-order)). Provisioning runs
`preflight-isolation.sh` unless `TENANT_PREFLIGHT=skip`; that preflight makes
read-only `docker ps`, `docker inspect` and `docker port` queries when Docker
is on PATH.

## Files

| Path | Role |
|------|------|
| `tenant/provision-tenant.sh <id> [--apply]` | Allocate ports, build the env file, add the registry row, print the up command |
| `tenant/deprovision-tenant.sh <id> [--apply [--force]]` | Print the down and volume-removal commands; with `--apply`, refuse while containers exist, else remove the row and env file |
| `tenant/lib.sh` | Shared helpers, sourced by both scripts |
| `tenant/state/tenants.tsv` | Tenant registry (gitignored) |
| `tenant/state/env/<id>.env` | Per-tenant env file, mode 600 (gitignored) |
| `tests/tenant/tenant_test.sh` | Bash tests |

`tenant/state/` is listed in `backend/deploy/.gitignore`. Nothing under it is committed.

## Usage

Run from `backend/deploy`.

```bash
# Dry run (default): prints everything, writes nothing
./tenant/provision-tenant.sh acme

# Write the env file and registry row
./tenant/provision-tenant.sh acme --apply

# Teardown: run the printed down command FIRST, then --apply
./tenant/deprovision-tenant.sh acme
./tenant/deprovision-tenant.sh acme --apply
./tenant/deprovision-tenant.sh acme --apply --force   # skip the container check
```

Exit codes: `0` ok, `1` refused (tenant exists, no free port block, preflight failed,
missing or empty resource limits in the template, tenant unknown on deprovision,
containers still present or `docker ps` failed on
`--apply` without `--force`), `2` usage or invalid id.

`--apply` on provision writes the env file and appends the row (temp file plus `mv`).
If the id already exists it exits 1 and changes nothing. `--apply` on deprovision
removes the row (other rows stay byte-identical) and the env file. A dry run never
writes.

### Teardown order

Run the printed `down` (or `down --volumes`) command **before**
`deprovision-tenant.sh --apply`. Those commands read `tenant/state/env/<id>.env`,
and `--apply` deletes that file. Without it the project's containers and volumes
cannot be addressed by the printed commands.

`--apply` therefore checks first. It runs one read-only
`docker ps -a --filter label=com.docker.compose.project=rpg-t-<id>`. If any
container exists, or `docker` fails, it exits 1 and changes nothing. `--force` skips
that refusal and prints a warning; use it only when the containers are already
handled or Docker is unavailable. A dry run does not call Docker.

## Identity derivation

Everything derives from the tenant id.

| Item | Value |
|------|-------|
| Environment | `tenant-<id>` |
| Compose project | `rpg-t-<id>` |
| Name prefix | `rpgt-<id>` |
| Deploy dir | `$TENANT_DEPLOY_ROOT/<id>` (default `/opt/rpg-mmo-tenants/<id>`) |

The id must match `^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$`: 1 to 24 characters,
lowercase letters, digits and `-`, no leading or trailing `-`, no `--`. The names
`dev`, `staging`, `production`, `local` and `scratch` are rejected. So is any id whose
derived environment, project, prefix or deploy dir equals a value already in
`environments.tsv`.

## Port block scheme

Each tenant owns a block of 18 consecutive host ports. Slot `n` (0 to 99) has base
`20000 + 100*n`, and port `i` is `base + i`. The whole range stays below 32768, the
usual Linux ephemeral-range start; a host with a customized ephemeral range needs
a separate check.

Fixed order, same as the `environments.tsv` `ports` column:

| i | Port | Env var | i | Port | Env var |
|---|------|---------|---|------|---------|
| 0 | gateway | `GATEWAY_CONTAINER_PORT` | 9 | nakama-console | `NAKAMA_CONSOLE_PORT` |
| 1 | gateway-metrics | `GATEWAY_METRICS_PORT` | 10 | nakama-metrics | `NAKAMA_METRICS_PORT` |
| 2 | gameserver (UDP) | `GAMESERVER_CONTAINER_PORT` | 11 | grafana | `GRAFANA_PORT` |
| 3 | gameserver-metrics | `GAMESERVER_METRICS_PORT` | 12 | prometheus | `PROMETHEUS_PORT` |
| 4 | postgres | `POSTGRES_PORT` | 13 | otlp-grpc | `OTLP_GRPC_PORT` |
| 5 | postgres-game | `POSTGRES_GAME_PORT` | 14 | otlp-http | `OTLP_HTTP_PORT` |
| 6 | redis | `REDIS_PORT` | 15 | loki | `LOKI_PORT` |
| 7 | nakama-grpc | `NAKAMA_GRPC_PORT` | 16 | minio | `MINIO_PORT` |
| 8 | nakama-http | `NAKAMA_HTTP_PORT` | 17 | minio-console | `MINIO_CONSOLE_PORT` |

The allocator picks the **lowest** slot whose 18 ports are all outside the reserved
set. It is first-fit, so a deprovisioned slot is reused. If no slot is free it exits 1.

Reserved set:

- every port of every `environments.tsv` row
- every port of every `tenants.tsv` row
- the `stack.sh --scratch` ports: 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100
- the `docker-compose.override.yml` host ports: 8000 9000 9002 9101 9103
- the k3d range 7000 to 7100

## Registry: `tenants.tsv`

`tenants.tsv` uses the same tab-separated columns as `environments.tsv`
(`environment deploy_dir compose_project name_prefix ports`), one row per tenant.

It is a separate file on purpose:

- The three tracked rows in `environments.tsv` are the reviewed reserved-identity
  registry (see [CICD.md, reserved-identity registry](CICD.md#the-reserved-identity-registry-and-the-preflight-guard)).
  A customer id is runtime data and must not need a PR to that file.
- `environments.tsv` is read only here. The scripts never write it and its format is unchanged.
- `tenants.tsv` is gitignored, so tenant names and ports do not leak into the repo.

`preflight-isolation.sh` reads `environments.tsv` for its static check, not
`tenants.tsv`. See [Limitations](#limitations).

## Env file and secrets

`tenant/state/env/<id>.env` starts from `.env.example`. For each managed key the
script replaces the existing `KEY=` line in place, uncomments a `# KEY=` line, or
appends the key when absent.

- **Identity:** `COMPOSE_PROJECT_NAME`, `COMPOSE_NAME_PREFIX`, `DEPLOY_ENVIRONMENT`,
  all 18 port variables, `GAMESERVER_PUBLIC_ADDR=:<gameserver port>`, and `GAME_DB_URL`
  rebuilt with the tenant's game-DB app password and postgres-game port.
- **Secrets:** each gets its own `openssl rand -hex 32` value, distinct per key and
  per tenant: `POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `POSTGRES_GAME_APP_PASSWORD`,
  `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `NAKAMA_CONSOLE_PASSWORD`,
  `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `GRAFANA_ADMIN_PASSWORD`, `TRANSPORT_KEY`,
  and every MinIO credential key that `.env.example` names, commented or not.

After generation the script checks that no secret key still holds a value found in
`.env.example`. It aborts if one does. The file is created with mode 600. Secret
values are never printed: a dry run shows the key names with `<random>`.

## Resource limits

The printed tenant command enables only `--profile realtime` in
`docker-compose.yml`. It starts these services, including the services without a
profile and the one-shot database-role provisioner:

| Service | CPU variable | Memory variable |
|---------|--------------|-----------------|
| `postgres` | `POSTGRES_META_CPU_LIMIT` | `POSTGRES_META_MEM_LIMIT` |
| `postgres-game` | `POSTGRES_GAME_CPU_LIMIT` | `POSTGRES_GAME_MEM_LIMIT` |
| `postgres-game-roles` | `POSTGRES_GAME_ROLES_CPU_LIMIT` | `POSTGRES_GAME_ROLES_MEM_LIMIT` |
| `nakama` | `NAKAMA_CPU_LIMIT` | `NAKAMA_MEM_LIMIT` |
| `redis` | `REDIS_CPU_LIMIT` | `REDIS_MEM_LIMIT` |
| `gateway` | `GATEWAY_CPU_LIMIT` | `GATEWAY_MEM_LIMIT` |
| `gameserver-dotnet` | `GAMESERVER_CPU_LIMIT` | `GAMESERVER_MEM_LIMIT` |

Each tenant env file carries every `*_CPU_LIMIT` and `*_MEM_LIMIT` default from
`.env.example`, including those for inactive monitoring and storage services.
Commented assignments are included, the last assignment wins, and each limit
appears once, uncommented. Provisioning refuses a template with no limit keys or
an empty final limit value before writing anything. Both dry run and `--apply`
print one sorted `Limits:` line with the resolved defaults.

To override a tenant's limits, edit the corresponding `KEY=value` in
`tenant/state/env/<id>.env`, then re-run its printed `up -d` command. Compose
recreates the affected container with the new limits. Do this before the first
start or repeat it for an existing tenant; provisioning an existing id is refused.

Defaults are partly sourced from k8s manifest resource limits and partly
**PROVISIONAL and unmeasured**; `.env.example` records the source for each value.
Manifest limits are sizing choices, not idle measurements. Setting a memory
limit too low OOM-kills a service. These are per-service limits; the combined
stacks still need to fit the host's resources.

## Printed commands

Run from `backend/deploy`. The scripts print these; the operator runs them.

```bash
# up
docker compose -p rpg-t-<id> -f docker-compose.yml \
  --env-file tenant/state/env/<id>.env --profile realtime up -d

# down (keeps volumes)
docker compose -p rpg-t-<id> -f docker-compose.yml \
  --env-file tenant/state/env/<id>.env --profile realtime down

# down and delete volumes (DELETES THE TENANT DATABASES)
docker compose -p rpg-t-<id> -f docker-compose.yml \
  --env-file tenant/state/env/<id>.env --profile realtime down --volumes
```

Two choices to keep:

- **Only `docker-compose.yml`.** `docker compose` merges `docker-compose.override.yml`
  automatically, but only when no `-f` is given. Passing `-f docker-compose.yml`
  excludes it. The override publishes the default stack's fixed ports (8000, 9000,
  9002, 9101, 9103), which would collide with `dev` and with other tenants.
- **Relative `--env-file`.** On the dev host Docker Desktop's WSL shim cannot translate
  an absolute Linux path. This is the path-translation rule in
  [CICD.md](CICD.md). A relative path from `backend/deploy` works.

Volumes and containers are namespaced by the project name `rpg-t-<id>`, so two
tenants cannot share state.

## Preflight

Unless `TENANT_PREFLIGHT=skip`, provisioning runs `../preflight-isolation.sh`
([source](../preflight-isolation.sh)) with `DEPLOY_ENVIRONMENT=tenant-<id>`,
`RPG_DEPLOY_DIR`, `COMPOSE_PROJECT_NAME`, `COMPOSE_NAME_PREFIX` and
`ISOLATION_PORTS="label:port ..."` for the 18 ports. The script is read only
(`docker ps/inspect/port`, `ss`). A failure fails provisioning with exit 1 before
anything is written.

## Environment overrides

| Variable | Default |
|----------|---------|
| `TENANT_STATE_DIR` | `<deploy>/tenant/state` |
| `TENANT_ENVIRONMENTS_TSV` | `<deploy>/environments.tsv` (read only) |
| `TENANT_ENV_EXAMPLE` | `<deploy>/.env.example` (read only) |
| `TENANT_DEPLOY_ROOT` | `/opt/rpg-mmo-tenants` |
| `TENANT_PREFLIGHT` | `auto` (run preflight); `skip` to omit |

The tests set these to run in a temp dir.

## Tests

```bash
bash backend/deploy/tests/tenant/tenant_test.sh
```

The file prints numbered cases, then `RESULT=PASS` or `RESULT=FAIL` and a case count.
It exits 0 only when every case passes and the count is above 0. It covers id
validation, dry runs, port allocation across 3 tenants with no overlap or
reserved-port hit, fresh distinct secrets, identity keys, duplicate refusal,
resource defaults (including commented and repeated assignments), missing or empty
limit refusal, deprovision cleanup, the deprovision `--apply` refusal while
containers exist
(and its `--force` override) and slot reuse. Fixtures and state stay in a `mktemp`
directory. A Docker shim stands in for `docker`: provision must never call it, and
deprovision `--apply` makes exactly one read-only `docker ps` call. The tests need no
Docker and no network (`TENANT_PREFLIGHT=skip`).

## Limitations

This is a spike. Do not read it as a hosting product.

- **No CD integration.** Nothing in `cd.yml` provisions, deploys or removes a tenant.
  An operator runs the printed commands by hand.
- **Single host.** All tenants share one machine, one Docker daemon and one kernel.
  Per-service CPU and memory limits constrain each container, but there is no
  aggregate tenant budget or host admission check; disk and network remain shared.
- **Preflight static check is blind to tenants.** It reads `environments.tsv`, not
  `tenants.tsv`. Only its live checks (containers, ports in use) see a tenant. Tenant
  uniqueness is enforced by these scripts alone.
- **Agones and k3d ports.** The allocator avoids the k3d range 7000 to 7100 and the
  fixed ports listed above. Agones fleets and other cluster ports are not modelled.
  A host running them may need more reserved ports.
- **Per-tenant stack and unused ports.** The printed command enables only
  `--profile realtime`. Per `docker-compose.yml`, a tenant therefore starts
  `postgres`, `postgres-game`, `postgres-game-roles`, `nakama`, `redis`, `gateway`
  and `gameserver-dotnet`. Grafana (`lgtm`), Prometheus, Loki, Alertmanager, the
  exporters and Alloy sit in the `monitoring` profile, and MinIO in the `storage`
  profile; none runs. Every tenant reserves 18 ports, of which 11 are published:
  postgres (1), postgres-game (1), nakama (4), redis (1), gateway (2) and
  gameserver-dotnet (2). The 7 unused ports are still allocated and written to
  the env file as `GRAFANA_PORT`, `PROMETHEUS_PORT`, `OTLP_GRPC_PORT`,
  `OTLP_HTTP_PORT`, `LOKI_PORT`, `MINIO_PORT` and `MINIO_CONSOLE_PORT`.
  Enabling a monitoring or storage profile per tenant was not tried, and sharing
  one monitoring stack was not tried either.
- **Secrets at rest on the host.** The env file holds every secret in plain text,
  mode 600, on the host disk. There is no vault, rotation or encryption at rest.
- **No backup integration.** `db/` backup scripts and
  [DISASTER-RECOVERY.md](DISASTER-RECOVERY.md) do not know about tenants. The volume
  removal command deletes data with no backup step.
- **Tenant capacity per host is not measured.** The 100-slot limit is a port-scheme
  limit, not a capacity claim. How many tenants one host carries is unknown. See the
  per-server capacity warning in the module `CLAUDE.md`.
- **Public address.** `GAMESERVER_PUBLIC_ADDR` is set to `:<port>`. A real customer
  needs a public host name or IP and firewall rules. Those are not handled.
