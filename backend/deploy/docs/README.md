# Deploy — Infrastructure & DevOps

Infrastructure configs for the RPG MMO backend. Supports 4 deployment tiers.
All open-source, $0 license: Docker, k3s, Agones, PostgreSQL, Redis, Grafana, Prometheus.

## What exists today

| Area | Files | Status |
|------|-------|--------|
| Local dev backing stack | `docker-compose.yml`, `nakama-plugin.Dockerfile`, `Makefile`, `.env.example` | ✅ Usable |
| Agones game server fleet (legacy dev, `rpg-realtime`) | `agones/fleet-map-dotnet-dev.yaml`, `agones/secret-example.yaml`, `agones/allocation-dev.yaml` | ✅ Deployed and since **retired** — `dev-up.sh` scales it to 0 on every deploy. Kept as the **rollback target** of `k8s/rollback-to-compose.sh`, which scales it back to 1; that is the only reason these three files still exist (ADR-14 stage 8) |
| Agones fleets, app tier (`rpg-k8s-realtime`) | `k8s/app/50-fleet-map.yaml`, `k8s/app/60-fleet-dungeon.yaml`, `k8s/app/70-fleetautoscaler-dungeon.yaml` | ✅ Live on `k3d-rpg-dev`. Map fleet `replicas: 1` and **no** autoscaler (ADR-18); dungeon fleet with a Buffer autoscaler, legal there because its pods pin no map id (ADR-26 decision 8) |
| Build automation | `scripts/build-all.sh` (repo root) | ✅ Usable |
| CD pipeline | `.github/workflows/cd.yml`, `scripts/deploy-local.sh` | ✅ Two modes: host binaries or full-docker (`vars.DEPLOY_MODE`) |
| VPS bootstrap | `scripts/bootstrap-vps.sh` | ✅ Docker + deploy user + Actions runner + ufw, idempotent, `--dry-run` |
| Gateway / gameserver images | `docker/Dockerfile.gateway`, `docker/Dockerfile.gameserver-dotnet` | ✅ Built + smoke-tested |
| k3s / Agones dev bootstrap | `k3s/setup-dev.sh`, `k3s/teardown-dev.sh`, `k3s/lib.sh`, `k3s/namespaces.yaml`, `k3s/validate-manifests.py` | ✅ Authored + manifests schema-validated (needs a live cluster) |
| Full k8s dev stack (Nakama, gateway, Redis, both PostgreSQL, Agones fleet) | `k8s/data/`, `k8s/app/`, `k8s/dev-up.sh`, `k8s/rollback-to-compose.sh`, `k8s/verify/` | ✅ Dev runs on it. **One replica of everything and `Recreate` on the two `hostPort` workloads — see `k8s/README.md` §Availability posture and ADR-17** |
| Log collector of the k8s stack (pod logs → the compose Loki) | `k8s/logging/` (namespace `rpg-k8s-logging`, Alloy DaemonSet, Roles, `connect-loki.sh`, `generate-config.py`), applied by `k8s/dev-up.sh`; check `cluster.log_collector` in `k8s/verify/`; contract `k3s/logging_contract.py` | Authored and covered by offline tests that run in CI. **Nothing was applied to a cluster, so no line has been seen arriving in Loki** (`docs/MONITORING.md` §Logs on k8s lists what the first live run must observe). the attach joins the whole `lgtm` container to the cluster's Docker network, so Loki (unauthenticated), Prometheus, OTLP and the Grafana login are reachable from every pod of that cluster (`docs/MONITORING.md`, "What the attach exposes"); known gap: in `DEPLOY_MODE=k8s`, `cd.yml` does not start or update `lgtm` |
| Per-game app tier for a non-default game (ADR-33 leg 5) | `k8s/games/render.py`, `k8s/games/README.md` | Authored + rendered in memory by `k3s/validate-manifests.py`. **No second game is instantiated**; nothing applies it |
| Studio hub identity on the k8s stack (an operator web tool outside the cluster) | `k8s/hub/` (namespace `rpg-k8s-hub`, ServiceAccount `studio-hub`, Roles + RoleBindings in `rpg-k8s-realtime` and `rpg-k8s-data`, the cluster-scoped admission policy `15-admission-policy.yaml` that makes `patch deployments` a restart only, opt-in `optional/node-access.yaml`), the per-game pair in `k8s/games/render.py`, `k3s/hub_contract.py` (the allow-list), `k8s/verify` check `cluster.hub_rbac` | Authored, validated offline by `k3s/validate-manifests.py`, `k3s/hub_contract.py` and the offline tests in CI. **Not yet applied to a live cluster by this change.** `dev-up.sh` applies the namespaced part; the per-game pair is applied by `render.py \| kubectl apply -f -`; the node file is an operator's opt-in |
| DB init + backup scripts, prod Redis config (Sentinel, eviction) | — | Planned |
| Dev observability (Grafana + Prometheus + Loki + Tempo) | `docker-compose.yml` profile `monitoring`, `monitoring/` | ✅ Usable (`make monitoring-up`) |
| Compose log shipping (container logs → Loki, 7-day retention) | `docker-compose.yml` services `alloy` and `docker-socket-proxy` (profile `monitoring`), `monitoring/alloy/config.alloy`, `monitoring/loki-config.yaml`, `monitoring/check-log-shipping.sh`, `tests/` | Authored and covered by offline tests that run in CI. **The live check has not been run yet** (`docs/MONITORING.md` §Logs). Needs the GitHub Environment variable `LOKI_PORT` set to `3120` (staging) and `3110` (production) before their next deploy |
| Object storage for assets (MinIO, ADR-34 decision 11) | `docker-compose.yml` services `minio` and `minio-buckets` (profile `storage`, volume `minio-data`), `k8s/data/minio.yaml`, `k8s/data/job-minio-buckets.yaml`, Secret `minio` in `k8s/data/secrets.example.yaml`, ports in `environments.tsv`, `tests/test_object_storage.py` | Authored and covered by offline tests. **Nothing was started on a host or applied to a cluster.** Profile-gated because `cd.yml` does not pass the `MINIO_*` values yet; no CD deploy starts it until it does (`docs/OBJECT-STORAGE.md`, known gap) |

Docs:
- `OBJECT-STORAGE.md` — MinIO asset storage (ADR-34 decision 11): endpoints per stack
  and environment, the GitHub Environment variables (`MINIO_PORT`,
  `MINIO_CONSOLE_PORT`, `ASSET_PUBLIC_BASE_URL`), the bucket and key layout
  (`assets/<game>/<sha256>.<ext>`, `content/<game>/<content version>/`), the anonymous
  read policy and the uploader identity, setup and verification, credential
  rotation, a CDN in front later, R2/S3 as an alternative, and the frozen-image risk.
- `RUNBOOK-local-dev.md` — start/stop/debug/reset the local stack, verification steps, REDIS_ADDR wiring.
- `RUNBOOK-CLOUD-VM.md` — fresh Ubuntu 24.04 VM to a running single-host cloud test stack:
  VM sizing note (no capacity claim), Docker install, deploy key and clone, `.env` with
  every secret generated, firewall / security-group ports, `stack.sh up` / `health` /
  `check`, Unity client launch flags, backups, upgrade and teardown.
- `AWS-ACCOUNT-MOVE.md` — moving the cloud test VM and its data to a new AWS account:
  data in scope, final offsite backup in the old account, bucket-to-bucket copy of the
  encrypted objects (via the operator PC or a temporary cross-account bucket policy; nothing
  decrypted on the way), restore with the existing scripts, the StudioHub (libSQL) and
  control-plane (PostgreSQL) databases, the R8 restore spot-check, the checklist of every
  IP- and URL-dependent item (certificate pins, Paddle, GitHub App, runners, status monitors,
  client builds), the GitHub secret and variable names, the downtime estimate and the
  rollback. The infrastructure side is [`../aws/README.md`](../aws/README.md) (inventory,
  CloudFormation template, host bootstrap, `migrate/` scripts). The short step list with
  time budgets is [`../../docs/operations/move-to-new-aws-account.md`](../../docs/operations/move-to-new-aws-account.md).
- `PILOT-ONBOARDING.md` — the operator procedure for one concierge pilot customer, in
  order: pre-checks, StudioHub org and owner account with the first password, tenant
  provisioning with `tenant.sh` (TLS on, `GAMESERVER_SEALED=require`, public endpoint and
  firewall, watch registration), the handover data (endpoints, TLS certificate pins, client
  flags, the one-time Nakama server key reveal), per-tenant backup enrolment, the contract
  checklist (resources only, no CCU or availability figure) and offboarding. Each step
  names who runs it, the evidence and the rollback. The VM dry run did not happen
  (`NOT_RUN`, SSH unreachable): [`drills/2026-12-15-pilot-onboarding.md`](drills/2026-12-15-pilot-onboarding.md).
- `RUNBOOK.md` — operator procedures for the k8s deployment. Today: the Studio hub's
  access to the cluster. Mint a time-bounded token bound to an empty Secret (and why
  not a never-expiring Secret token), read its expiry, rotate it, revoke it (one
  Secret, or the whole ServiceAccount), read the cluster CA, reach the API through an
  SSH forward to the node's loopback (which address and port, and that the API
  certificate must be valid for the name the hub dials, `tls-san` otherwise), enable
  and disable the opt-in node ClusterRole, and check the grant with
  `kubectl auth can-i --list` and `verify`'s `cluster.hub_rbac`. The rule table of what
  the hub can and cannot do is in [`../k8s/README.md`](../k8s/README.md), "The Studio
  hub identity".
- `BUILD-OFFLINE.md` — offline game server image with a substituted Shared.GameLogic
  (customer SGL): `docker/build-offline.sh`, prefetch stage then a compile stage under
  `RUN --network=none`, the strip that keeps only `.cs` customer files, SGL labels, the
  per-step build timeout, and what the hosting-platform builder will call.
- `CICD.md` — `build-all.sh` / `deploy-local.sh` usage, `cd.yml` job matrix, self-hosted
  runner registration + labels, Environment secrets, branch strategy, rollback.
- `DATABASE.md` — per-game game-state database provisioning
  (`db/provision-gamestate.sh`, ADR-33 D5), numbered game-state migrations (how
  to add one, the backward-compatibility rule), `db/backup.sh` / `db/restore.sh`,
  and the disaster recovery runbook.
- `DISASTER-RECOVERY.md` — what breaks when each dependency dies (Redis, both
  PostgreSQL instances, Nakama, gateway, game server, lgtm), what players
  experience, recovery commands, RTO/RPO, `db/redis-backup.sh` / `db/redis-restore.sh`,
  the open code gaps that make Redis data loss an unbounded outage, and the
  Sentinel upgrade path, and the per-tenant encrypted off-host backups
  (`tenant/backup-tenants.sh`, systemd units, failure alert).
- `MONITORING.md` — `make monitoring-up` (one `grafana/otel-lgtm` container), scrape
  targets, the "RPG Gameplay" dashboard, metric contracts, log shipping (Alloy →
  Loki: socket-proxy decision, label contract, 7-day retention, LogQL; and on k8s
  the Alloy DaemonSet, how it reaches Loki and the residual risk, its RBAC, labels
  and log knobs), Grafana Cloud / k3s paths.
- `STATUS-PAGE.md` — operator guide for the public Uptime Kuma status page (compose
  profile `status`, Caddy site, `status/` provisioner): what is probed (not game UDP),
  incident banner, maintenance, adding a host, backup/upgrade/rollback, the
  shared-VM limitation and the DNS switch.
- `ONCALL.md` — who is paged (the owner), routing and escalation limits, alert sources
  and which are still unwired, and the `monitoring/notify.sh` helper that posts a test
  or failure alert to the existing Alertmanager/Discord path.
- `REALTIME-FLOW.md` — what happens hop by hop when a player enters a map: the
  compose flow that runs today (deploy → `.env` → handshake → direct gameplay
  connection), the Agones flow as it stands (fleets Ready, `ALLOCATED 0`, and the
  address the gateway would hand out if they did), and what a working Agones path
  would require. Also the one-command checks for telling which of the three you
  are looking at.
- `K3S.md` — dev cluster bootstrap (`k3s/setup-dev.sh`), Agones install + fleets,
  cluster options on WSL2, offline manifest validation, graduation to a real k3s VPS.
- `../k8s/README.md` — the k8s dev stack that actually runs (namespaces `rpg-k8s-data`,
  `rpg-k8s-realtime`, the log collector's `rpg-k8s-logging` and the Studio hub's `rpg-k8s-hub`): bring-up, ports, logs, the hub's rights, verification, rollback, and the
  **availability posture** — one replica everywhere, why `Recreate` is required on the
  `hostPort` workloads, and what a gateway rollout costs (ADR-17).
- `../k8s/games/README.md` — a non-default game's namespace, quota, `<game>-` fleets,
  Secret template, gateway env, the log collector's read Role and the Studio hub's Role, rendered from
  `k8s/app/` by `render.py` (ADR-33 leg 5).

## Local dev backing stack

`docker-compose.yml` runs the backing services the backend needs locally:

| Service | Image (pinned) | Ports | Notes |
|---------|----------------|-------|-------|
| `postgres` | `postgres:16.4-alpine` | 5432 | Nakama meta DB, `pg_isready` healthcheck, named volume `postgres-data` |
| `redis` | `redis:7.4-alpine` | 6379 | Sessions, server registry, event streams; AOF + RDB persistence on volume `redis-data`; `redis-cli ping` healthcheck; auth only when `REDIS_PASSWORD` is non-empty |
| `nakama` | `heroiclabs/nakama:3.40.0` | 7349 / 7350 / 7351 / 9100 | Waits for postgres healthy, runs `migrate up`, then serves; mounts `./modules` for the Go plugin |

The realtime services (gateway, gameserver) do have container images (see
"Gateway & gameserver container images" below), but the default local-dev flow
still runs them on the host (`go run` for gateway, `dotnet run` for
gameserver-dotnet), sharing secrets and `REDIS_ADDR` with the stack. The
gateway reads `JWT_SECRET`; the game server does not, and holds only
`JOIN_TOKEN_SECRET` (ADR-33 D7):

```bash
export JWT_SECRET=dev-secret-change-me   # gateway only; never the game server
export JOIN_TOKEN_SECRET=dev-join-secret-change-me   # must match .env; NOT JWT_SECRET
export REDIS_ADDR=localhost:6379   # container-to-container it would be redis:6379
export REDIS_PASSWORD=             # must match .env
```

Env names come from `backend/shared/config` (`JWT_SECRET`, `REDIS_ADDR`,
`REDIS_PASSWORD`, `META_DB_URL`). Defaults already point at this stack.

```bash
cd backend/deploy
cp .env.example .env
make plugin     # compile backend/nakama -> modules/nakama.so
make up         # start postgres + redis + nakama
make health     # nakama /healthcheck + redis PING
make logs       # tail
make down       # stop (keeps data volumes) | make reset = stop + wipe volumes + plugin
```

Nakama console: <http://localhost:7351> — default `admin` / `password` (from `.env`).

### Nakama plugin build

`nakama-plugin.Dockerfile` is a multi-stage build on
`heroiclabs/nakama-pluginbuilder:3.40.0`. The build context **must be `backend/`**
because `backend/nakama/go.mod` has `replace github.com/duycuong/rpg-mmo/shared => ../shared`.

```bash
# from repo root — export nakama.so to the host (what compose mounts)
DOCKER_BUILDKIT=1 docker build -f backend/deploy/nakama-plugin.Dockerfile \
  --target export --output type=local,dest=backend/deploy/modules backend/

# or bake it into a runnable image (k3s / CI)
docker build -f backend/deploy/nakama-plugin.Dockerfile \
  --target runtime -t rpg-mmo/nakama:3.40.0 backend/
```

The pluginbuilder tag must match the nakama server tag exactly — Go plugins are
ABI-locked. See RUNBOOK-local-dev.md § "Version pinning rule".

### Secrets

`.env` values are local-dev defaults only (`localdev`, `admin/password`,
`dev-secret-change-me`, `defaultkey`; Redis runs with no auth by default).
`JWT_SECRET` must match the value used by
the gateway (`backend/shared/config`, env `JWT_SECRET`) — Nakama signs
session tokens with it and the gateway verifies them locally. The game server
does not receive `JWT_SECRET` (ADR-33 D7, owner decision 5): it holds only
`JOIN_TOKEN_SECRET`, which must differ from `JWT_SECRET`. `./stack.sh
check-secrets` checks that offline (no docker, compose or network) against the
loaded `.env`, including every comma-separated rotation key and any set
`JOIN_TOKEN_SECRET_<GAME>`, and names variables, never values; `./stack.sh up`
runs the same check before building or starting anything. From Beta tier
onward these move to k8s Secrets.

Nakama refuses to start when `session.encryption_key` and
`session.refresh_encryption_key` are identical, so compose passes
`--session.refresh_encryption_key "$${JWT_SECRET}-refresh"` while
`--session.encryption_key` keeps the raw `JWT_SECRET` that the gateway
verifies against. Do not collapse the two into one value.

For deployed environments (dev/staging/production) these values come from GitHub
Environment secrets and are written to `.env` by the CD workflow — see
`CICD.md`.

## Gateway & gameserver container images

`docker/Dockerfile.gateway` and `docker/Dockerfile.gameserver-dotnet` produce the
images the Agones fleets reference.

**Gateway** (Go, multi-stage):

| Stage | Base | Notes |
|-------|------|-------|
| builder | `golang:1.26-alpine` | matches the `go 1.26` toolchain in every `go.mod`; `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w"` |
| runtime | `gcr.io/distroless/static-debian12:nonroot` | static binary; runs as uid 65532 |

Size: **gateway ~ 16.1 MB**.

**Game Server** (C# .NET 10 NativeAOT, multi-stage):

| Stage | Base | Notes |
|-------|------|-------|
| builder | `mcr.microsoft.com/dotnet/sdk:10.0` | `dotnet publish -c Release -r linux-x64 /p:PublishAot=true` |
| runtime | `gcr.io/distroless/static-debian12:nonroot` | NativeAOT self-contained binary; runs as uid 65532 |

`EXPOSE 8000/tcp` (gateway) / `9000/udp` (gameserver, KCP only, matching the
`protocol: UDP` `containerPort` in the fleet manifests) / `9101/tcp` (gameserver
metrics + `/healthz`).

The gateway build **context must be `backend/`** — `go.mod` carries
`replace github.com/duycuong/rpg-mmo/shared => ../shared`, so `shared/` has to be
visible. Same rule as `nakama-plugin.Dockerfile`. The gameserver-dotnet build
context is `backend/gameserver-dotnet/`.

```bash
# local (WSL: use docker.exe and run from backend/deploy — absolute /mnt/* paths
# do not survive the Windows CLI's path translation, cwd-relative ones do)
cd backend/deploy
docker build -f docker/Dockerfile.gateway -t rpg-mmo/gateway:dev ..
# Context is backend/ (`..`), NOT backend/gameserver-dotnet — the Dockerfile
# COPYs gameserver-dotnet/... from it. The tag is gameserver-DOTNET; plain
# rpg-mmo/gameserver:dev was the deleted Go server.
# GIT_REVISION is stamped into org.opencontainers.image.revision so the tag's
# contents can be checked later — see K3S.md.
docker build -f docker/Dockerfile.gameserver-dotnet \
  --build-arg GIT_REVISION="$(git rev-parse HEAD)" \
  -t rpg-mmo/gameserver-dotnet:dev ..

# or via the build script (auto-detects docker vs docker.exe)
scripts/build-all.sh --images                        # -> rpg-mmo/{gateway,gameserver}:dev
IMAGE_PREFIX=ghcr.io/cuvara IMAGE_TAG=v1 scripts/build-all.sh --images --skip-tests
```

Smoke-check a built image (distroless has no shell, so probe from the host):

```bash
docker run --rm -d --name gw -e JWT_SECRET=dev-secret-change-me -p 8100:8000 \
  rpg-mmo/gateway:dev --addr=:8000
docker logs gw     # expect: {"level":"INFO","msg":"gateway listening","addr":"[::]:8000"}
docker stop gw
```

### CI images & fleet linkage

`cd.yml` builds and pushes to GHCR **only** when the ref resolves to the
`production` environment (a `release-*` branch, or `workflow_dispatch` with
`environment=production`) **or** `workflow_dispatch` is run with
`build_images=true`. Dev/staging deploys keep shipping host binaries in the
artifact bundle.

| Image | Tags |
|-------|------|
| `ghcr.io/cuvara/rpg-mmo-gateway` | `<short-sha>`, `develop`, `core-baseline-*`, `latest` (production) |
| `ghcr.io/cuvara/rpg-mmo-gameserver-dotnet` | cuvara: `<short-sha>`, `develop`, `core-baseline-*`, `latest` (production). Every game in the CI games list (today only cuvara) also: `<game>-<short-sha>`, `<game>-develop`, `<game>-core-baseline-*`, `<game>-latest` |

`develop` and `core-baseline-*` come from `.github/workflows/publish-images.yml`, which
publishes without deploying; `latest` only from a production deploy in `cd.yml`.
There is one gameserver image per game (ADR-33 leg 5): the Dockerfile's `CONTENT_DIR`
build arg (default `content`, cuvara) picks the content baked in; see `CICD.md`,
"Images per game".

No Agones manifest references a GHCR image any more: the prod fleets were
deleted with the Go game server, and `agones/fleet-map-dotnet-dev.yaml` uses the
local tag `rpg-mmo/gameserver-dotnet:dev`. See `K3S.md` — and note that a
mutable local tag is a claim about content, which is why the Dockerfile now
stamps `org.opencontainers.image.revision` from a `GIT_REVISION` build arg and
`k3s/validate-manifests.py --check-image` can assert it.

### Compose parity testing (optional)

`docker-compose.yml` carries profile-gated `gateway` and `gameserver` services.
They are **off by default** — normal local dev runs both on the host with
`go run`. Start them only for container parity checks:

```bash
scripts/build-all.sh --images
cd backend/deploy && docker compose --profile realtime up -d
```

They join the compose network (`REDIS_ADDR=redis:6379`,
`GAME_DB_URL=…@postgres-game:5432/gamestate`) and publish on host ports
**8100 / 9300** so a host-run gateway (:8000) and gameserver (:9000) can run
alongside. No compose healthcheck: distroless has no `nc`/`curl` — probe the
gateway with `nc -z localhost 8100` from the host (TCP). Probe the game server
with `curl -fsS localhost:9101/healthz`, **not** its game port: that port is
KCP/UDP only, a TCP probe is always refused and a UDP probe proves nothing.

## Build & deploy automation

```bash
scripts/build-all.sh                # vet + test + build every module -> bin/
scripts/build-all.sh --plugin       # also build modules/nakama.so via docker (docker.exe on WSL)
scripts/build-all.sh --images       # also build the gateway + gameserver container images
scripts/deploy-local.sh restart     # stop/start gateway+gameserver on this machine, then healthcheck
```

`.github/workflows/cd.yml` builds the same bundle on `ubuntu-latest` and deploys
it to a self-hosted runner: `develop` → `DEVELOP_TARGET` (default `test-cloud`), `staging` → staging, `release-*` →
production. Full details in `CICD.md`.

## Agones (k3s)

`agones/` holds Fleet definitions for map and dungeon servers, a buffer-based
FleetAutoscaler, and an allocation policy for dungeon instances.

```bash
kubectl apply -f agones/
```

## Tiers

> **⚠️ COSTS AND TIER CCU ARE ESTIMATES, AND THE PLAYER CEILING IS UNKNOWN.** No
> load test has been run on VPS hardware, and the per-game-server ceiling cannot
> be measured on the current box — see `backend/docs/BENCHMARK.md`.

**What is measured, and worth planning on: bandwidth.** **45.9 KB/s per client at
200 players**, inside ADR-7's < 50 KB/s mobile threshold, reproduced to **0.3%**
across six runs. RAM **~30 MiB idle → ~82 MiB at 200 players**.

**What is not measured: the player ceiling.** The former "150 players, bottleneck
= JSON serialization" figure is **retracted**. It predates Protobuf, the
entity-type enum and id interning — three changes that removed 81% of the wire
and with it the constraint that produced 150. Separately, the load generator
shares this host with the server under test and uses more CPU than it: under a
deploy competing for the box, tick p99 moved **3.3×** while bytes per client
moved 0.3%. Tick and CCU figures describe the measuring rig; bandwidth describes
the protocol. ADR-7 item 6 (generator on separate hardware) is a ⛔ **BLOCKER** on
any capacity claim.

Two configured ceilings bite before any performance limit does, and both matter
when sizing a deployment:

| Setting | Default | Effect |
|---|---|---|
| `GAMESERVER_CAPACITY` | 100, and **set explicitly in both map fleets** | Join is refused with "Server is full", and the refusal is now logged at Warning with the count and the limit — a full server and a broken one used to produce identical (empty) logs. A **policy limit, not headroom against a measured ceiling** — there is no measured ceiling to have headroom against. What 100 *is* justified by: 100 players observed running with tick p99 0.49 ms against a 66.67 ms budget and 0% of ticks over budget. Why it is not higher: the load generator shares the box (ADR-7) and k3d's `serverlb` sits in the gameplay data path (#143), so headroom at 100 says nothing about 150. Raise it when those two are cleared and a run brackets a real ceiling — #145. |
| `GATEWAY_CONN_RATE_PER_MIN` | 10 per source IP | Fine for real clients (one connect each), but it blocks load testing and any NAT with many players behind one address. Raise it if a carrier NAT is expected. |
| `GATEWAY_REQUIRE_SGL_ID` | `false` (compose env; k8s `gateway-config` key `require-sgl-id`, unset = default) | `true` refuses an EnterWorld whose client sends no SGL id or engine contract. The default admits legacy clients, as before. Watch `gateway_sgl_compat_total{outcome="not_checked"}` go flat before turning it on. Turning it on in production is a human decision. |
| `GATEWAY_SGL_MISMATCH` | `refuse` (compose env; k8s `gateway-config` key `sgl-mismatch`, unset = default) | `refuse` rejects a client whose SGL id or engine contract does not match the gateway's compatible servers. `warn` admits it and only logs and counts the mismatch, for a rollout. |

| Tier | Cost/mo ⚠️ | Setup | CCU ⚠️ |
|------|---------|-------|-----|
| Dev/Alpha | $40-60 | 1 VPS all-in-one | < 200 |
| Beta | $80-150 | 2 VPS (app + DB) | 200-500 |
| Soft Launch | $200-400 | 3 VPS separated | 500-2000 |
| Growth | $400-1000+ | Multi-node k3s | 2000-5000+ |

The "game servers @ 150" column has been **removed rather than updated**. Every
value in it was tier CCU divided by the retracted 150 figure — arithmetic on a
number that no longer exists, presented with the confidence of a measurement. It
returns when a ceiling is measured on separate hardware, not before.

## Quick Start (Dev Tier, k3s — planned)

```bash
./k3s/setup.sh                      # planned
kubectl apply -k k8s/overlays/dev/  # planned
kubectl apply -f agones/
```
