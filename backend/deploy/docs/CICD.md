# CI/CD — Build automation & continuous deployment

Several workflows plus one reusable building block:

| Workflow | File | Trigger | Purpose |
|----------|------|---------|---------|
| CI | `.github/workflows/ci.yml` | push/PR to `main`/`master` (`backend/**`, `.github/workflows/**`), `workflow_dispatch` | Validate — per-module vet + test + build. Never deploys. |
| Restore rehearsal | `.github/workflows/restore-drill.yml` | pull requests to `main`/`master`/`develop`/`staging`, weekly schedule, `workflow_dispatch` | Exercise PostgreSQL and Redis backups and restores on disposable GitHub-hosted services. The runner is pinned to Ubuntu 24.04; clients use PostgreSQL 16 and Redis 7.4. |
| Dev backup rehearsal | `.github/workflows/backup-dev.yml` | `workflow_dispatch` only | Backup dev PostgreSQL and Redis without deployment; optional isolated scratch restore. Requires Environment `dev` protection (pending admin setup, see [RUNNER.md](RUNNER.md)) and a `[self-hosted, dev]` runner. |
| CD | `.github/workflows/cd.yml` | push to `develop`, `staging`, `release-*`; `workflow_dispatch`. A push to `develop` deploys to `test-cloud` by default (repository variable `DEVELOP_TARGET`, see [Ref → environment → runner labels](#ref--environment--runner-labels)) | Build the deployable bundle, then deploy it to a self-hosted runner. |
| SGL template release | `.github/workflows/sgl-template-release.yml` | push of tags `sgl-v*`, `workflow_dispatch` (input `tag`) | Build the byte-reproducible `sgl-template-<version>-contract<MAJOR.MINOR>.tar.gz` plus `.sha256` with `tools/sgl-template/release-asset.sh` after `export_test.sh` passes, then create the GitHub release if missing or `gh release upload --clobber`. Tags pushed with `GITHUB_TOKEN` (`publish-shared-gamelogic.yml`) do not trigger it: dispatch by hand. See `tools/sgl-template/RELEASE-ASSET.md`. |
| Host-down probe | `.github/workflows/host-down-probe.yml` | `schedule` (`7,22,37,52 * * * *`, every 15 minutes) and `workflow_dispatch` (input `drill`, default `false`) only. Never `push`, `pull_request`, `pull_request_target` or `workflow_run` | Probe the public gateway port of the host that runs the control plane from a GitHub-hosted runner and post `[host-down]` / `[host-recovered]` straight to the on-call Discord webhook, because Alertmanager dies with the host. `permissions: contents: read`, concurrency group `host-down-probe` (no cancel), 10-minute timeout, no self-hosted runner. GitHub may delay or drop scheduled runs, so it is best effort. Written and tested offline; not deployed or drilled live yet. See [MONITORING.md](MONITORING.md#host-down-probe) and [Host-down probe secrets](#host-down-probe-secrets). |
| _(reusable)_ | `.github/workflows/_go-module.yml` | `workflow_call` only | vet + test (+ optional build / artifact upload) for **one** Go module. |

The self-hosted runner trust boundary, ephemeral JIT lifecycle, dev soak exclusion, and backup rehearsal procedures are documented in [RUNNER.md](RUNNER.md). The dev backup workflow uses its own `backup-dev` group; it is not serialized with CD, so schedule a no-CD window (see [RUNNER.md](RUNNER.md)). It uploads metadata only and does not deploy.

Every job that touches Go in either workflow is a call of `_go-module.yml`, so
the per-module recipe (checkout, setup-go with a module-scoped cache, vet, test,
build) exists in exactly one place. **Adding a module or a binary to both
pipelines is one additive `uses:` block** — no step duplication.

`_go-module.yml` inputs:

| Input | Type | Default | Meaning |
|-------|------|---------|---------|
| `module_dir` | string | *(required)* | Module path from the repo root, e.g. `backend/gateway`. All steps run with this as working directory. |
| `go_version` | string | `1.26` | Toolchain version. |
| `cache_dependency_path` | string | `<module_dir>/go.sum` | `setup-go` cache key file. Modules with **no external deps have no `go.sum`** (`backend/smoketest`) — pass their `go.mod` instead, otherwise `setup-go` fails to resolve the path. |
| `run_tests` | bool | `true` | `false` skips `go test` (used by build-only jobs and by the CD `skip_tests` dispatch input, which keeps the job graph intact instead of skipping jobs). |
| `test_flags` | string | `-race -timeout 120s` | Appended to `go test ./...`. |
| `needs_docker` | bool | `false` | Sets up Docker Buildx before `run_build` (used by the nakama plugin job). |
| `run_build` | string | `''` | Optional shell command run after vet/test. Empty = no build step. |
| `artifact_name` / `artifact_path` | string | `''` | If `artifact_name` is set, `artifact_path` (repo-root relative) is uploaded. |
| `artifact_retention_days` | number | `14` | Artifact retention. |

`scripts/build-all.sh` remains the **local dev** one-shot (vet + test + build
every module, `--plugin`, `--images`). CI/CD no longer call it — they run the
per-module commands directly so each module is its own job with its own log,
cache and failure signal. Keep the module list in `build-all.sh` and the job
list in the workflows in sync when adding a module.

### CI job `test-deploy-scripts`

`ci.yml` job `test-deploy-scripts` ("Test deploy shell scripts offline") runs the
deploy shell tests on `ubuntu-latest`, in two steps:

1. `bash backend/deploy/tests/tenant/tenant_test.sh` — the tenant provision and
   deprovision scripts.
2. `bash backend/deploy/tests/stack_advertise_test.sh` — the `stack.sh` advertise
   logic.

It uses `bash`, coreutils and `openssl` from the runner image (OpenSSL generates
the tenant secret fixtures). It uses no Docker, no
services and no secrets, installs no toolchain, and has no `needs:`, so it runs in
parallel with every other job and fails independently of them.

The isolation preflight (`preflight-isolation.sh`) also warns when a compose service
has no cpu or memory limit. The warning is non-fatal: it never fails the deploy.

---

## 1. `scripts/build-all.sh` — build everything

Runs `go vet` + `go test` + `go build` across every module, then optionally the
Nakama Go plugin via Docker.

```bash
scripts/build-all.sh                 # vet + test + build all modules
scripts/build-all.sh --skip-tests    # vet + build only (fast compile check)
scripts/build-all.sh --race          # add -race (needs gcc/cgo — plain WSL often lacks it)
scripts/build-all.sh --plugin        # also build backend/deploy/modules/nakama.so via docker
scripts/build-all.sh --images        # also build the gateway + gameserver container images
```

`--images` builds `backend/deploy/docker/Dockerfile.{gateway,gameserver}` with
context `backend/`, tagging `$IMAGE_PREFIX/<svc>:$IMAGE_TAG`
(default `rpg-mmo/<svc>:dev`). Same docker/docker.exe auto-detection as
`--plugin`.

Coverage, in order (fail-fast):

| Module | vet | test | build |
|--------|-----|------|-------|
| `backend/shared` | ✅ | ✅ | — (library) |
| `backend/gateway` | ✅ | ✅ | `bin/gateway` |
| `backend/gameserver` | ✅ | ✅ | `bin/gameserver` |
| `backend/nakama` | ✅ | ✅ | compile check only (real artifact is `-buildmode=plugin`, built in Docker) |
| `backend/smoketest` | ✅ | ✅ | `bin/smoketest` |
| `backend/integration_test` | — | ✅ (E2E, `-v`) | — |

Toolchain detection:

- **go** — `PATH`, then `$HOME/go/bin/go`, then `/usr/local/go/bin/go`.
- **docker** (only with `--plugin`) — `docker`, then `docker.exe` (Docker Desktop
  from WSL). Each candidate must answer `docker info`, so a stub binary with no
  daemon is rejected rather than silently used.

`--race` is **off by default** because typical WSL dev boxes have no C toolchain;
CI turns it on explicitly. Env overrides: `TEST_TIMEOUT` (default `120s`),
`NAKAMA_VERSION` (default `3.40.0`, must match the server tag — Go plugins are
ABI-locked).

---

## 2. `scripts/deploy-local.sh` — restart services on the target machine

Run by the CD `deploy` job on the runner, and usable by hand on any VPS.

```bash
scripts/deploy-local.sh start|stop|restart|status|health
```

- **Supervision** — if `rpg-gateway.service` / `rpg-gameserver.service` exist,
  `systemctl restart` is used. Otherwise a nohup + pidfile fallback: old process
  is SIGTERM'd (15s grace, then SIGKILL) via `$RPG_DEPLOY_DIR/run/<name>.pid`,
  the new binary starts detached with output appended to
  `$RPG_DEPLOY_DIR/logs/<name>.log`.
- **Env** — sourced from the first readable of `/etc/rpg-mmo/env`,
  `$RPG_DEPLOY_DIR/.env`. Values are never echoed; only the file path is logged.
- **Healthcheck** — TCP connect (`nc -z`, fallback bash `/dev/tcp`) to the
  gateway port, and HTTP `/healthz` on the game server's metrics port
  (`GAMESERVER_METRICS_PORT`, default 9101) — the game port is KCP/UDP only, so
  a TCP connect to it is always refused and a UDP probe proves nothing. Both
  retried once a second for 30s, plus a best-effort
  `curl` of the Nakama `/healthcheck` (warn-only — the meta stack may still be
  migrating).

Layout (override with `RPG_DEPLOY_DIR`, default `/opt/rpg-mmo`):

```
/opt/rpg-mmo/
  bin/{gateway,gameserver-dotnet,smoketest}   current binaries (+ .prev for manual rollback)
  deploy/docker-compose.yml         meta stack (postgres ×2 + redis + nakama + lgtm + alloy + docker-socket-proxy [+ realtime])
  deploy/.env                       generated by CD from Environment secrets, mode 0600
  deploy/modules/nakama.so          plugin, mounted by compose
  deploy/monitoring/                prometheus.yaml, loki-config.yaml + Grafana dashboards (lgtm), alloy/config.alloy (alloy)
  deploy/db/init-gamestate.sql      first-boot seed, mounted by postgres-game
  deploy/db/migrations/gamestate/   numbered migrations (ops copies; see docs/DATABASE.md)
  deploy/db/{backup,restore}.sh     pg_dump / pg_restore helpers
  scripts/deploy-local.sh
  run/*.pid   logs/*.log   COMMIT
```

`deploy-local.sh` is only used in **host** mode — see §2c below.

---

## 2b. Server registration — nothing to run

The gateway answers `MsgEnterWorld` by looking the map up in the Redis server
registry (`servers:map:{map_id}` → `servers:id:{server_id}`,
`shared/storage/redisstore/registry.go`).

**The C# game server writes that entry itself.** On startup it registers, then
heartbeats every 5s to re-arm the 15s TTL, and deregisters on graceful shutdown.
A missing entry is re-created by the next heartbeat, so a wiped Redis heals in
about 5s with no human step. This replaced `scripts/register-gameserver.sh`,
which wrote the entry once at deploy time with a 3600s TTL and no refresh.

Two environment variables drive it, both supplied from `deploy/.env`:

| Variable | Meaning |
|----------|---------|
| `REDIS_ADDR` | Registry to publish into. Unset = no self-registration, and the gateway will not find this server. |
| `GAMESERVER_PUBLIC_ADDR` | The address handed to CLIENTS, verbatim, in `MsgEnterWorldResp.ServerAddr`. It is **not** the listen address whenever containers map ports (listen `:9000`, published `:9200`). Falls back to `GAMESERVER_ADDR`, which is right in host mode. On a VPS set it to `<public-host>:<published-port>`. |

## 2c. `scripts/bootstrap-vps.sh` — prepare a fresh VPS

One idempotent command turns a bare Ubuntu 22.04/24.04 box into a deploy target:
Docker CE, the deploy user and directory, the Actions runner as a systemd
service, and a ufw policy.

```bash
sudo RUNNER_TOKEN=<registration-token> ./scripts/bootstrap-vps.sh --labels staging
./scripts/bootstrap-vps.sh --dry-run --skip-runner      # preview, change nothing
```

**Full flag reference and the reasoning behind each step live in
[`VPS-SETUP.md`](VPS-SETUP.md) §1** — kept in one place so they cannot drift
from the script.

---

## 3. `cd.yml` — jobs

Every job is single-purpose; scaling out (a new module, a new binary, a new
environment) adds a job instead of growing an existing one.

```
resolve ──────────────────────────────────────────────────────────┐
                                                                  │
test-shared ─┬─ test-gateway ─────┬─ build-gateway ───────────┐    │
             ├─ test-gameserver ──┼─ build-gameserver ────────┤    │
             ├─ test-smoketest ───┼─ build-smoketest ─────────┤    │
             ├─ test-nakama ──────┼─ build-plugin ────────────┤    │
             ├───────────────────-┴─ build-verify-probe ──────┤    │
             └──────────────────── test-integration ──────────┤    │
                                                              ▼    │
                                   build-images (*)         bundle │
                                                              │    │
                                                              ▼    ▼
                                                            deploy
                                                              │
                                                              ▼
                                                    post-deploy-smoke
                                                              │
                                                              ▼
                                          deploy-meta (optional) → summary / alert
```

`(*)` `build-images` needs `resolve` + the two binary builds and only runs for
production / `build_images=true`; it is **not** on the deploy path.

| Job | Runner | What it does |
|-----|--------|--------------|
| `resolve` | `ubuntu-latest` | Maps the ref (or the dispatch input) to an environment name and a runner-label JSON array. Unmapped refs fail loudly. A push to `develop` maps to the repository variable `DEVELOP_TARGET` (`test-cloud` when unset or empty, or `dev`; any other value fails with `::error::`). Also emits `deploy_enabled`: always `true` for `dev` / `staging` / `production`; for `test-cloud` `true` only while the repository variable `TEST_CLOUD_ENABLED` is exactly `true` (otherwise a `::notice::`, a step-summary line naming the variable, and `false`, exit 0). Runs in parallel with all test jobs. See [test-cloud](#test-cloud-cd-to-the-cloud-test-vm). |
| `deploy-hold` | same labels as `deploy` | "Check measurement deploy hold". Needs `resolve`; runs only when `deploy_enabled` is `true`. Sparse-checks out `backend/deploy/deploy-hold.sh` and runs it against the hold file on the runner host (`vars.DEPLOY_HOLD_FILE`, default `$HOME/deploy-hold`). Outputs `held` and `hold_reason`. **Binds to no Environment**, so it runs without the reviewer approval that `db-migrate` and `deploy` wait for. A failed check fails the run; it never deploys silently. See [Measurement deploy hold](#measurement-deploy-hold). |
| `test-shared` | `ubuntu-latest` | `_go-module.yml` on `backend/shared`. Gate for the other module tests. |
| `test-gateway`, `test-gameserver`, `test-nakama`, `test-smoketest` | `ubuntu-latest` | `_go-module.yml`, one job per module, all parallel after `test-shared`. |
| `test-integration` | `ubuntu-latest` | `_go-module.yml` on `backend/integration_test` (E2E, gateway + gameserver in-process). Needs the four module tests. |
| `build-gateway` / `build-gameserver` / `build-smoketest` | `ubuntu-latest` | `_go-module.yml` with `run_tests: false`; each needs only *its own* module test, so it starts before integration finishes. Uploads `bin-<name>-<sha>`. |
| `build-verify-probe` | `ubuntu-latest` | `_go-module.yml` on `backend/deploy/k8s/verify/probe` with `run_tests: false`. Uploads `bin-verify-probe-<sha>`. Exists because the k8s post-deploy verification must not compile anything on the deploy runner — see §4 below. |
| `build-plugin` | `ubuntu-latest` | `_go-module.yml` with `needs_docker: true` → `docker build -f nakama-plugin.Dockerfile --target export` → uploads `nakama-plugin-<sha>`. Parallel with the binary builds. |
| `build-images` | `ubuntu-latest` | Gateway + gameserver container images → GHCR, a matrix with one leg per game (the gateway is built in the `cuvara` leg only). Conditional (see below). |
| `bundle` | `ubuntu-latest` | Downloads `bin-*-<sha>` (`merge-multiple`) + `nakama-plugin-<sha>`, adds `docker-compose.yml`, `Makefile`, `.env.example`, `deploy-local.sh`, `COMMIT`, asserts every expected file is present, uploads `deploy-bundle-<sha>` (14 days, `include-hidden-files` for `.env.example`). Compiles nothing. |
| `deploy` | `${{ fromJSON(resolve.runner_labels) }}` | Runs only when `deploy_enabled == 'true'` **and** `deploy-hold` reports `held != 'true'` (the same condition gates `db-migrate`). Checkout → download bundle → `install` into `$RPG_DEPLOY_DIR` (keeping `.prev` binaries) → write `.env` from Environment secrets → **bring up the data tier** (postgres, redis, nakama; no `realtime` profile) → **apply pending migrations** → `docker compose up -d` with the remaining profiles → then **either** `deploy-local.sh restart` (host mode) **or** build images + bring up the `realtime` profile + register the game server (containers mode). Outputs `deploy_dir`, `deploy_mode`. See §3b. |
| `deploy-meta` | `self-hosted`, `test-cloud` | Optional, after a successful `test-cloud` deploy **and** its smoke in the same run, from `develop` only. Repository variable `META_DEPLOY_ENABLED=true` enables it. Uses an owner-installed root-owned script as `ubuntu` to back up, fast-forward the manual checkout to the exact built SHA, run `stack.sh up`, then `stack.sh health`. Preserves the manual `.env`, TLS and map02. See [Manual meta stack after test-cloud](#manual-meta-stack-after-test-cloud). `summary` and `alert` wait for its result. |

> **Why migrations run inside `deploy` and not in `db-migrate`.** They were in the earlier
> job, which cannot work on an environment that has never been deployed: the database does
> not exist yet, `--migrate-only` fails on connect, and `deploy` — the job that would have
> created it — is gated on that migration succeeding. A first production deploy failed
> exactly that way with `Failed to connect to 127.0.0.1:5443`, having already pushed its
> images.
>
> Splitting the stack in two keeps the ordering that mattered and fixes the one that did
> not: the data tier comes up, migrations run against it, and only then does the `realtime`
> profile start. **Schema is still migrated before any new binary serves traffic.** The
> data-tier step deliberately omits `--remove-orphans` and the `realtime` profile, so it
> cannot disturb a running gateway or game server while the schema changes, and it waits on
> `pg_isready` rather than on compose reporting the container started — on a first deploy
> postgres has an empty data directory to initialise first.
>
> `db-migrate` is now backup-only, and its display name says so. The job id is unchanged
> because `deploy` depends on it and the backup is still what gates the deploy.
| `post-deploy-smoke` | same labels as `deploy` | Sources `$RPG_DEPLOY_DIR/deploy/.env`, overrides the two client-facing addresses (below), and runs `bin/smoketest` (Nakama health → device auth → `gateway_token` RPC → gateway `MsgAuth`/`MsgEnterWorld` → game server join → input/snapshot → disconnect). Separate job so "deploy broke" and "the flow broke" are distinguishable at a glance. Takes the deploy dir from `needs.deploy.outputs.deploy_dir`, so it needs no `environment:` (no second production approval). |
| `post-deploy-smoke` | same labels as `deploy` | Sources `$RPG_DEPLOY_DIR/deploy/.env` and runs `bin/smoketest` (Nakama health → device auth → `gateway_token` RPC → gateway `MsgAuth`/`MsgEnterWorld` → game server join → input/snapshot → disconnect). Separate job so "deploy broke" and "the flow broke" are distinguishable at a glance. Takes the deploy dir from `needs.deploy.outputs.deploy_dir`, so it needs no `environment:` (no second production approval). |
| `trigger-test-cloud` | `ubuntu-latest` | Optional chain, only for `DEVELOP_TARGET=dev` (`resolve.environment == 'dev'`): after a green `dev` deploy of a `develop` push, dispatches `cd.yml` for `test-cloud` (`gh workflow run`, `actions: write`). Skipped unless `TEST_CLOUD_ENABLED` **and** `TEST_CLOUD_AUTO_DEPLOY` are both `true`. When `develop` already targets `test-cloud` the job is skipped, so there is no double deploy. See [test-cloud](#test-cloud-cd-to-the-cloud-test-vm). |
| `alert` | `ubuntu-latest` | Opens or closes the `cd-red` issue from the deploy result. Needs `deploy-hold`; it runs only when `deploy_enabled == 'true'` and `held != 'true'`, so a deliberate skip (test-cloud disabled, or a measurement hold) neither opens nor closes the issue. |
| `summary` | `ubuntu-latest` | `if: always()` — step-summary table with ref, commit, runner, deploy enabled, **deploy hold**, **hold reason**, deploy dir and the `deploy` / `post-deploy-smoke` results. |

**`post-deploy-smoke` inputs.** `deploy/.env` is written for the **services**, and the
smoke test is a **client**, so sourcing it is not sufficient — two of the addresses it
needs are listen addresses, not dialable ones. The step therefore exports these on top,
after sourcing:

| Variable | Value exported | Why not `deploy/.env` |
|---|---|---|
| `NAKAMA_URL` | `http://127.0.0.1:${NAKAMA_HTTP_PORT}` | Absent from `.env` by design (compose gives the game server the in-network `http://nakama:7350`). A host-mode game server inherits `.env`, and `NAKAMA_URL` unset is what **disables** its Nakama S2S integration. |
| `GATEWAY_ADDR` | `127.0.0.1:${GATEWAY_CONTAINER_PORT}` | `.env`'s value is the gateway's listen address, which also feeds the derivation of `GATEWAY_CONTAINER_PORT` and must keep matching the container's hardcoded `--addr=:8000`. |

`GATEWAY_CONTAINER_PORT` equals the listen port in host mode and is mapped onto it in
containers mode, so one expression is correct for both. The game-server hop needs no
override: the smoke test dials whatever `EnterWorldResponse.ServerAddr` carries, i.e.
`GAMESERVER_PUBLIC_ADDR`, which "Write environment file" already validates as dialable.

> Anything the smoke test reads that is left to its own default is only correct while the
> environment happens to use the default port. Dev and staging do; production does not, and
> was the first deploy to fail on it. The healthcheck in `deploy` does **not** cover this —
> it probes the *metrics* ports, which are forwarded per-environment, so it goes green
> while the client-facing path is unreachable.

**Artifact flow:** `bin-{gateway,gameserver,smoketest,verify-probe}-<sha>` + `nakama-plugin-<sha>`
→ `bundle` → `deploy-bundle-<sha>` → `deploy`. All names carry `<sha>` so
re-runs and concurrent branches never collide. Artifact uploads do not preserve
the executable bit, which is why `deploy` uses `install -m 0755`.

**`skip_tests`** flips `run_tests: false` on the test jobs rather than skipping
them, keeping the `needs:` graph (and therefore the deploy path) intact — the
jobs still run `go vet`.

### 3b. Deploy modes — `vars.DEPLOY_MODE`

The `deploy` job can put the realtime services on the box two ways. It is a
per-environment variable, so one environment can move without touching any
other, and the switch is reversible.

| | `host` (default) | `containers` |
|---|---|---|
| What runs | `bin/gateway` + `bin/gameserver-dotnet` from the bundle | `rpg-gateway` + `rpg-gameserver` containers |
| Supervision | `scripts/deploy-local.sh` — systemd unit if present, else `setsid nohup` + pidfile | `restart: unless-stopped` (docker) |
| Images | — | built **on the runner** from `backend/deploy/docker/Dockerfile.{gateway,gameserver-dotnet}`, tagged `rpg-mmo/<svc>:<sha>` |
| Compose profiles | `monitoring` | `monitoring` + `realtime` |
| Redis / game DB | over the published host ports (`localhost:6379`, `localhost:5433`) | in-network service names (`redis:6379`, `postgres-game:5432`) |
| Healthcheck | TCP connect to the gateway port + HTTP `/healthz` on the game server's metrics port (`deploy-local.sh health`) | HTTP `/healthz` on each metrics port, TCP on the gateway port, and (Agones) `transport=kcp` on the registration. The game port is UDP; its reachability is proven by the smoke job's KCP join |
| Registration | the game server self-registers (`REDIS_ADDR`) | the game server self-registers (`REDIS_ADDR`) |
| Ports | the process binds `GATEWAY_ADDR` / `GAMESERVER_ADDR` directly | the container publishes `GATEWAY_CONTAINER_PORT` / `GAMESERVER_CONTAINER_PORT`, which **default to the ports those same addresses name** — so `:8000` / `:9200` stay true either way |

Order of operations in containers mode: **stop host-mode services first**
(`deploy-local.sh stop`, a no-op when nothing is running) — otherwise the old
host processes still own the ports the containers are about to publish. Then
build, `compose up`, register, probe.

Images are built on the target rather than pulled because dev/staging have no
registry credentials and the images never leave the box. The `build-images` job
(GHCR) stays the production/k8s path and is unaffected.

Switching an environment back is one variable: set `DEPLOY_MODE=host` and
redeploy — the `realtime` profile drops out and `--remove-orphans` removes the
containers before `deploy-local.sh` starts the binaries again.

### Ref → environment → runner labels

| Branch | GitHub Environment | Runner labels |
|--------|--------------------|---------------|
| `develop` | `DEVELOP_TARGET` (default `test-cloud`; `dev` only when set) | `self-hosted`, `test-cloud` (or `self-hosted`, `dev` when `DEVELOP_TARGET=dev`) |
| `staging` | `staging` | `self-hosted`, `staging` |
| `release-*` | `production` | `self-hosted`, `production` |

**`DEVELOP_TARGET`** is a **repository** variable: `test-cloud` (the default when
unset or empty) or `dev`. Any other value makes `resolve` fail with `::error::`.
Set it to `dev` only when a runner with the labels `self-hosted`, `dev` is
registered; today the only self-hosted runner is `oracle-a1-test-cloud` (labels
`self-hosted`, `test-cloud`). The `staging` and `release-*` rows are unchanged.

`workflow_dispatch` accepts an `environment` choice (`dev` / `staging` /
`production` / `test-cloud`, default `dev`) that **wins over** the ref mapping, a
`skip_tests` boolean for emergency builds, and a `build_images` boolean. `cd.yml`
has no `pull_request` trigger.

**Concurrency.** The workflow-level group is
`cd-<dispatch environment | DEVELOP_TARGET for develop | staging | production>`.
A `develop` push and a `test-cloud` dispatch share `cd-test-cloud`. Normally a
newer run cancels the active one. When repository variable `META_DEPLOY_ENABLED`
is exactly `true`, incoming develop runs (push or dispatch) do not cancel the
active run; it finishes before the newest pending run starts. See the manual
meta flow below. Other refs and meta-disabled runs retain cancellation.

**A push run never waits forever for a missing runner.**
`develop` maps only to a runner label that exists by default (`test-cloud`).
While `TEST_CLOUD_ENABLED` is not `true`, no job binds to the runner, so nothing
queues. A job queued for a label no runner has is failed by GitHub after 24 h and
cancelled much earlier by the next push (concurrency). Before this change `develop`
mapped to `dev`, which has no runner, so every push run queued until the next push
cancelled it. An Environment **approval** wait (required reviewers) is the owner's
setting, not a missing runner (see [test-cloud](#test-cloud-cd-to-the-cloud-test-vm)).

### Two environments on one runner

Nothing stops one machine from carrying several of those labels, and today one
does. When it happens, the environments must be told apart or they will fight,
and **a different `RPG_DEPLOY_DIR` alone is not enough** — that moves the files
and leaves everything else shared. Six variables decide isolation:

| Variable | Default | Isolates |
|---|---|---|
| `COMPOSE_PROJECT_NAME` | the compose file's `name:` (`rpg-mmo-meta`) | the network and the **named volumes** — i.e. the postgres and redis *data* |
| `COMPOSE_NAME_PREFIX` | `rpg` | container names (`rpg-gateway`, `rpg-postgres`, …) |
| `RPG_DEPLOY_DIR` | `/opt/rpg-mmo` | binaries, `deploy/.env`, logs, backups |
| `GAME_DB_URL` | *(unset → in-memory store)* | which game database migrations run against |
| `REDIS_ADDR` | `localhost:6379` | which registry the game server publishes into |
| every `*_PORT` | compose's own defaults | what each service publishes on the host |

The port set is `POSTGRES_PORT`, `POSTGRES_GAME_PORT`, `REDIS_PORT`,
`NAKAMA_GRPC_PORT`, `NAKAMA_HTTP_PORT`, `NAKAMA_CONSOLE_PORT`,
`NAKAMA_METRICS_PORT`, `GATEWAY_CONTAINER_PORT`, `GATEWAY_METRICS_PORT`,
`GAMESERVER_CONTAINER_PORT`, `GAMESERVER_METRICS_PORT`, `GRAFANA_PORT`,
`PROMETHEUS_PORT`, `OTLP_GRPC_PORT`, `OTLP_HTTP_PORT`, `LOKI_PORT`.

**Every default reproduces what is in use today**, so an environment that sets
none of these keeps behaving as it did. Two consequences worth stating outright:

- **Do not rename `COMPOSE_PROJECT_NAME` on a live environment.** Compose would
  no longer recognise the running containers or the volumes holding their data;
  the stack would come up empty beside the old one rather than replacing it.
- **The backup scripts follow `COMPOSE_NAME_PREFIX`.** `cd.yml` derives
  `META_CONTAINER`, `GAME_CONTAINER` and `REDIS_CONTAINER` from it. If they are
  ever set by hand, set them consistently — a prefix mismatch makes the pre-deploy
  dump target the *other* environment's databases and still report success, and the
  migration it exists to protect then runs with no usable checkpoint.

#### The reserved-identity registry and the preflight guard

The section above is advice, and advice is exactly what failed: `staging` was
created with **no** isolation variables at all, so it resolved to dev's
`RPG_DEPLOY_DIR`, dev's compose project, dev's container names and dev's ports.
Nothing in the pipeline objected. A staging deploy would have regenerated dev's
`deploy/.env` from staging's variables (silently dropping `ALLOCATOR=agones`,
which staging does not set) and taken dev's containers over.

Two things now stand between that and the stack:

1. **`backend/deploy/environments.tsv`** — one row per GitHub Environment,
   declaring the deploy directory, compose project, container prefix and every
   published port that environment is allowed to own. It is an *assertion over*
   the GitHub Environment variables, not a source of truth: changing a value
   here does not change a deploy. It exists because the variables themselves are
   invisible to code review, and this file is not.

2. **`backend/deploy/preflight-isolation.sh`**, run by the `deploy` job as
   **Isolation preflight**, immediately after the checkout and *before* the
   bundle sync — the first step that would otherwise write into the deploy
   directory. It fails the deploy when:
   - the resolved deploy dir / compose project / prefix / any port is reserved
     for a **different** row in `environments.tsv` (this needs nothing running,
     and is the check that catches "staging is configured exactly like dev");
   - the resolved values contradict this environment's **own** row (drift
     between the variables and the reviewed file, in either direction);
   - `$RPG_DEPLOY_DIR/deploy/.env` carries a `DEPLOY_ENVIRONMENT` stamp naming
     another environment (deploys now write that stamp);
   - a container named `<prefix>-<service>` exists under a **different** compose
     project — `up -d` would adopt it;
   - a port it is about to publish is already published by a container in
     another compose project, or bound by any non-docker process.

   What it **cannot** catch is listed at the bottom of the script itself and is
   worth reading before trusting it: an unlisted environment that is not
   currently running, two rows in `environments.tsv` edited to agree with each
   other but wrong, ports opened after the check (Agones fleet GameServers, a
   binary someone starts by hand), races between two simultaneous deploys, and
   anything on another host.

**Changing a port for an environment is therefore a two-sided edit**: the GitHub
Environment variable *and* its row in `environments.tsv`, in the same change.
Doing one without the other fails the next deploy loudly, which is the intent.

#### The four reserved port sets

Offsets are `dev` → `+10` production → `+20` staging → `+30` test-cloud, which keeps them readable.
`7000–7100` is deliberately skipped everywhere: k3d's serverlb publishes that
whole range for the Agones fleet.

| | dev | production | staging | test-cloud |
|---|---|---|---|---|
| `RPG_DEPLOY_DIR` | `/mnt/e/rpg-mmo-deploy` | `/mnt/e/rpg-mmo-deploy-prod` | `/mnt/e/rpg-mmo-deploy-staging` | `/opt/rpg-mmo-test-cloud` |
| `COMPOSE_PROJECT_NAME` | *(unset → `rpg-mmo-meta`)* | `rpg-mmo-prod` | `rpg-mmo-staging` | `rpg-mmo-test-cloud` |
| `COMPOSE_NAME_PREFIX` | *(unset → `rpg`)* | `rpg-prod` | `rpg-stg` | `rpg-tc` |
| gateway / metrics | 8000 / 9102 | 8010 / 9112 | 8020 / 9122 | 8030 / 9132 |
| gameserver / metrics | 9200 / 9101 | 9210 / 9111 | 9220 / 9121 | 9230 / 9131 |
| postgres / postgres-game | 5432 / 5433 | 5442 / 5443 | 5452 / 5453 | 5462 / 5463 |
| redis | 6379 | 6389 | 6399 | 6409 |
| nakama gRPC / HTTP / console / metrics | 7349 / 7350 / 7351 / 9100 | 7359 / 7360 / 7361 / 9110 | 7369 / 7370 / 7371 / 9120 | 7379 / 7380 / 7381 / 9130 |
| grafana / prometheus | 3001 / 9090 | 3002 / 9091 | 3003 / 9092 | 3004 / 9093 |
| OTLP gRPC / HTTP | 4317 / 4318 | 4327 / 4328 | 4337 / 4338 | 4347 / 4348 |
| Loki (loopback only) | 3100 | 3110 | 3120 | 3130 |
| MinIO / console (`storage` profile) | 9400 / 9401 | 9410 / 9411 | 9420 / 9421 | 9430 / 9431 |

`test-cloud` is a **separate VM**, so its ports cannot collide with the others at
run time. Its row is still held disjoint from every other row, because the
preflight compares all rows regardless of host: a row that reused another
environment's value would fail the guard on any machine.

**No human step is needed for the Loki port.** `cd.yml` defaults `LOKI_PORT` per
environment (`dev` 3100, `staging` 3120, `production` 3110, `test-cloud` 3130: the Loki column of
`environments.tsv`), in the isolation preflight step and in the environment file
step, so the first deploy of an environment that never had the variable resolves its
own reserved port and passes the preflight. An explicit `LOKI_PORT` GitHub
Environment variable still wins, and then has to agree with the row (the
preflight compares them), exactly like every other port. An environment name that
is none of the four resolves `3100`, like the other ports resolve dev's value.
Loki has no authentication, so its port is always bound to `127.0.0.1`; there is no
`LOKI_BIND`. The log-shipping services are described in `MONITORING.md` §Logs.
`tests/test_cd_deploy.py` pins this: it evaluates the two workflow expressions for
the four environments and runs the real preflight on the result.

`dev` keeps the unset defaults on purpose: renaming `COMPOSE_PROJECT_NAME` on a
live stack orphans its containers **and its data volumes** (see the warning
above), and dev is the only proven Agones environment here.

#### `DEPLOY_MODE=host` isolates too, but through systemd

`scripts/deploy-local.sh` derives its unit names from `COMPOSE_NAME_PREFIX`
(`${prefix}-gateway.service`), because systemd unit names are global to the host
and a fixed `rpg-` prefix meant a host-mode staging deploy would restart dev's
units. Pidfiles and logs were already per-`RPG_DEPLOY_DIR`. Note the preflight
guard sees a pure host-mode environment only through its ports — it has no
containers to check.

`GAMESERVER_PUBLIC_ADDR` is not isolation but is easy to get wrong alongside it:
it is what the game server self-registers into Redis and what the gateway hands
back in `MsgEnterWorldResp`, so it must name a host and port a **client** can
reach — not the container port, and not a placeholder.

### Container images (GHCR)

Two workflows push `ghcr.io/cuvara/rpg-mmo-gateway` and
`ghcr.io/cuvara/rpg-mmo-gameserver-dotnet`:

| Workflow | When | Tags |
|---|---|---|
| `publish-images.yml` | every develop push touching the images or `backend/content/`, every `core-baseline-*` tag, `workflow_dispatch` (`ref`, optional `tag`) | `<short-sha>` + `develop` / the tag name; gameserver also `<game>-<short-sha>` + `<game>-develop` / `<game>-<tag>` per game |
| `cd.yml` `build-images` | production deploy (`release-*`) or `build_images=true` | `<short-sha>` + **`latest`**; gameserver also `<game>-<short-sha>` + `<game>-latest` per game |

The unprefixed gameserver tags (`<short-sha>`, `develop`, `latest`, a `core-baseline-*`
tag) are **cuvara's**, exactly as before games existed; see "Images per game" below.

`latest` therefore means "what production runs"; `develop` is the newest develop build.
`publish-images.yml` exists because `cd.yml` alone left the registry exactly as old as the
last production deploy — 5+ weeks and 565 develop commits behind on 2026-09-25, with
nothing failing, because no environment pulls from GHCR. Both stamp
`org.opencontainers.image.revision` via `GIT_REVISION`. In `cd.yml`, `build-images` runs
**only when** the resolved environment is `production` **or** `workflow_dispatch` set
`build_images=true`. Auth is `docker/login-action@v3` with the built-in
`GITHUB_TOKEN` (`permissions: packages: write` on that job); layers are cached
with `type=gha`. Dev/staging deploys skip this entirely and keep using the host
binaries from the artifact bundle. No Agones manifest references a GHCR image any
more — the prod fleets were deleted with the Go server (see `K3S.md`), and the
only fleet, `agones/fleet-map-dotnet-dev.yaml`, uses the local tag
`rpg-mmo/gameserver-dotnet:dev`.

> **Done 2026-09-25:** `cd.yml` and `publish-images.yml` pass `GIT_REVISION` to both image
> builds. The original note follows. **`cd.yml` should pass `--build-arg GIT_REVISION=$(git rev-parse HEAD)` to the
> gameserver image build.** `docker/Dockerfile.gameserver-dotnet` stamps it into
> `org.opencontainers.image.revision`, which is what makes "was this image built
> from the commit under test?" answerable — a question that has already been
> answered wrongly once (see `K3S.md`, "Deploying the dotnet fleet"). Without the
> arg the label reads `unknown` and `validate-manifests.py --check-image` fails,
> which is the intended behaviour, not a bug. The workflow lives outside
> `deploy/` and has not been changed here.

### Images per game (ADR-33 leg 5)

There is **one gameserver image per game**: the server code is the same, the baked-in
content differs, and the game is told apart at run time only by `GAMESERVER_GAME_ID`
(ADR-33 D3/D6). The gateway serves every game and stays one image.

**Dockerfile.** `docker/Dockerfile.gameserver-dotnet` takes `--build-arg CONTENT_DIR`,
the game's content directory relative to the `backend/` build context, and copies it to
`/app/content`. The default is `content`, i.e. `backend/content`, which is cuvara's, so a
build without the arg is today's image (an `ARG` adds no layer, and it is declared in
the runtime stage only, so the NativeAOT build stage and its cache are untouched). A
non-default game's content lives in `backend/content/<game>`:

```bash
cd backend
docker build -f deploy/docker/Dockerfile.gameserver-dotnet \
  --build-arg CONTENT_DIR=content/ember --build-arg GIT_REVISION="$(git rev-parse HEAD)" \
  -t rpg-mmo/gameserver-dotnet:ember-dev .
```

**The games list.** CI builds one image per entry of a games list that today holds only
`cuvara` (`content_dir: content`). It appears three times and the three must agree:

| Where | Shape |
|---|---|
| `publish-images.yml`, job `gameserver` | `strategy.matrix.include`: `{game, content_dir}` |
| `cd.yml`, job `build-images` | `strategy.matrix.include`: `{game, content_dir}` |
| `cd.yml`, step "Build realtime images on the runner" | shell loop over `<game>:<content_dir>` |

Adding a game is one entry in each, e.g. `game: ember, content_dir: content/ember` and
`ember:content/ember`. Each leg refuses a game id that fails `^[a-z][a-z0-9]{1,23}$`
(same rule as `shared/gameid` and `k8s/games/render.py`) and a content directory without
`items.json`, so a typo fails the build instead of shipping a server that cannot boot.

**Tags.** Every game's image gets `<game>-`prefixed tags; cuvara additionally keeps every
unprefixed tag it had, so nothing that pulls cuvara's image today changes:

| Build | Every game | cuvara also |
|---|---|---|
| `publish-images.yml` (GHCR) | `<game>-<short-sha>`, `<game>-<extra>` (`<game>-develop`, `<game>-core-baseline-…`) | `<short-sha>`, `<extra>` |
| `cd.yml` `build-images` (GHCR) | `<game>-<short-sha>`, `<game>-latest` | `<short-sha>`, `latest` |
| `cd.yml` runner build (local, containers/k8s mode) | `rpg-mmo/gameserver-dotnet:<game>-<sha>`, `:<game>-dev` | `:<sha>`, `:dev` (what `GAMESERVER_IMAGE` and the manifests use) |

`<game>-develop` is the default `--image` `k8s/games/render.py` renders for a game, so a
game's fleets point at an image this workflow publishes. Because the prefix takes up to
25 characters of Docker's 128-character tag limit, `publish-images.yml` now refuses an
extra tag longer than 103 characters (it used to allow 128). The default game is never
prefixed-only: its unprefixed tags are what `k8s/app/`, compose and `GAMESERVER_IMAGE`
pull, and a non-default game can never write one of them.

**Cache.** One `type=gha` scope per game: cuvara keeps `gameserver-dotnet`, so its cache
stays warm across this change; any other game uses `gameserver-dotnet-<game>`, so two
games' content layers never evict each other's entries.

**Jobs.** `publish-images.yml` is now three jobs: `meta` resolves the revision and the
extra tag once, then `gateway` and the `gameserver` matrix build from that same commit.
Both matrices run with `fail-fast: false`, so one game's failed build does not cancel
another game's push. A branch-protection rule or a script that named the old single job
(`Build & push gateway + gameserver-dotnet`) or the unsuffixed `Build & push container
images` must be updated to the new job names.

Limitation: `backend/content` is cuvara's directory **and** the parent of every other
game's `content/<game>`, so once a second game's content exists, cuvara's image also
carries it under `/app/content/<game>`. The server's content loader opens named files and
enumerates no directory, so this costs image size, not behaviour; moving cuvara to `content/cuvara` would remove
it at the price of changing the default build, which this change deliberately does not.

### test-cloud: CD to the cloud test VM

`test-cloud` is the default target of a push to `develop` (repository variable
`DEVELOP_TARGET`, default `test-cloud`) and of a dispatch that names it. It deploys to the single AWS
test VM described in [`RUNBOOK-CLOUD-VM.md`](RUNBOOK-CLOUD-VM.md), through the
same `db-migrate` / `deploy` / `post-deploy-smoke` jobs the other environments
use. Nothing in those jobs is specific to it: it is one more row in
`environments.tsv`, one more runner-label mapping in `resolve`, and a Loki
default. The owner steps, in order, are in RUNBOOK-CLOUD-VM.md §12. They were
done on the VM on 2026-12-10 (runner group, runner, Environment, variables,
secrets, security group self rule). The first green run is
[48483524717](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48483524717)
(develop `428c2d8`, smoke 10/10 PASS); the two red runs before it, the security
check and the fixes they needed are in RUNBOOK-CLOUD-VM.md §12 "Security check"
and "First run on the VM". The offline tests in `tests/test_cd_deploy.py` cover the
workflow logic and the registry row.

**Two compose projects.** The VM also runs the manual stack
(`rpg-mmo-meta`, prefix `rpg`). `test-cloud` deploys a second stack beside it
(`/opt/rpg-mmo-test-cloud`, `rpg-mmo-test-cloud`, `rpg-tc`). The bundle deploy
continues to use that identity and directory. The optional `deploy-meta` job
updates the manual checkout separately, using the same `stack.sh` route as an
operator; it never points the bundle sync or environment generator at that
checkout. The constraints behind this split are in RUNBOOK-CLOUD-VM.md §12;
the opt-in procedure is [below](#manual-meta-stack-after-test-cloud).

**Off until the owner turns it on.** `resolve` reads the **repository** variable
`TEST_CLOUD_ENABLED`. Anything other than the exact string `true` (unset, empty,
`false`, `TRUE`) makes `resolve` print a `::notice::`, set `deploy_enabled=false`
and exit 0. `db-migrate` and `deploy` carry
`if: needs.resolve.outputs.deploy_enabled == 'true'`, so they are skipped, and
`post-deploy-smoke` is skipped with them. A dispatch for `test-cloud` before the
owner is ready is therefore a green run with a notice: not a red run, and not a
job queued forever. For `dev`, `staging` and `production` `deploy_enabled` is
always `true`, so those paths behave exactly as before.

*Why a repository variable and not an Environment variable:* an Environment
variable is readable only inside a job bound to that Environment. The guard has
to decide before any job binds to `test-cloud` or requests a runner with the
`test-cloud` label, because a job queued for a label that no runner has yet
waits; it is not skipped. `resolve` binds to no Environment, so it can read a
repository variable.

**Triggers.**

| Trigger | When it deploys test-cloud |
|---|---|
| `workflow_dispatch`, `environment: test-cloud` | Whenever `TEST_CLOUD_ENABLED=true`: `gh workflow run cd.yml --ref develop -f environment=test-cloud` |
| Push to `develop`, `DEVELOP_TARGET` unset, empty or `test-cloud` (default) | Directly, whenever `TEST_CLOUD_ENABLED=true`. With the variable off the run is green with a notice and a step-summary line naming `TEST_CLOUD_ENABLED`; no job binds to the runner |
| Push to `develop`, `DEVELOP_TARGET=dev` | Only through the `trigger-test-cloud` job, and only when `TEST_CLOUD_ENABLED=true` **and** `TEST_CLOUD_AUTO_DEPLOY=true` |

Either way a measurement hold ([below](#measurement-deploy-hold)) can skip the deploy.

`trigger-test-cloud` exists only for `DEVELOP_TARGET=dev` and runs after the `dev` deploy is green. `post-deploy-smoke` is
skipped on `dev` (it runs `DEPLOY_MODE=k8s`), so the job accepts a skipped smoke
and refuses a failed or cancelled one. It dispatches a **new** run of `cd.yml`
(`gh workflow run`, token permission `actions: write`; a `GITHUB_TOKEN` may start
`workflow_dispatch` runs). That run is not a push, so the chain cannot loop. The
dispatch names `--ref develop`, so it deploys develop's HEAD **at dispatch time**,
which can be newer than the commit that started the chain. The dispatched run has
its own concurrency group `cd-test-cloud`, so `dev` and `test-cloud` never cancel
each other. When `develop` targets `test-cloud` directly, the push run itself is
in `cd-test-cloud`. Newer runs supersede older runs unless the meta gate is on;
then the active run completes and only pending runs are superseded.

**Transport: a self-hosted runner on the VM (chosen).** Labels `self-hosted`,
`test-cloud`, installed as a systemd service under a dedicated non-root user
`gha-runner`, registered once by the owner.

- *Fewer standing credentials.* The runner connects **outbound** only (HTTPS long
  poll), so no inbound port opens for CD. The registration token is single use
  and expires in one hour. The runner's own credential lives on the VM only, is
  scoped to that one runner, and is revoked by removing the runner in GitHub.
  No private key sits in a GitHub secret.
- *Local deploy jobs.* `db-migrate`, `deploy` and `post-deploy-smoke` already run
  their steps locally on `runs-on: fromJSON(runner_labels)`. `test-cloud` reuses
  them. The optional manual-stack job uses the same runner after its smoke.
- *What the runner user can do.* `gha-runner` is in the `docker` group, which is
  **root-equivalent on that host**. That is acceptable only because the VM is
  single purpose. It owns `/opt/rpg-mmo-test-cloud`.
- *Public repository exposure.* GitHub warns that a self-hosted runner on a public
  repository can be made to run code from a fork pull request. Mitigations:
  `cd.yml` has no `pull_request` trigger; the runner is registered at the
  organization level in runner group `test-cloud`, limited to this repository
  and to the workflow `cd.yml@refs/heads/develop` (both available on the Free
  plan, checked 2026-12-10), so a fork pull request that edits a workflow to
  name the `test-cloud` label is not given the runner; fork workflows need
  approval (`all_external_contributors`); no other workflow uses the
  `test-cloud` label.
- *Weaker posture than dev (accepted risk).* `dev` uses repo-scoped, one-job,
  ephemeral JIT runners ([RUNNER.md](RUNNER.md)). `test-cloud` uses a
  **persistent** registered runner, which is a weaker posture. Anyone with write
  access who can dispatch `cd.yml` from a branch with a modified workflow could
  run code on the VM: the `docker` group is root, and `deploy/.env` holds every
  `test-cloud` secret. This is accepted **only** because the VM is a disposable
  test host that holds no production data or credentials. The stronger option is
  the JIT procedure in [RUNNER.md](RUNNER.md).
- *Required owner step: deployment branch policy.* The Environment `test-cloud`
  **must** have a deployment branch policy that allows `develop` only (and
  required reviewers are recommended). Enable it **before** setting
  `TEST_CLOUD_ENABLED=true`. The `trigger-test-cloud` job dispatches with
  `--ref develop`, so the branch rule does not block it.

**Rejected: an SSH deploy job on a GitHub-hosted runner.** It would need a
long-lived private key in a GitHub secret (a standing credential readable by any
run that can read the secret), inbound `22/tcp` open to GitHub's hosted-runner
address ranges (thousands of CIDRs that change) or to a bastion, host-key pinning
through a `known_hosts` secret, and every deploy step rewritten as remote
commands. No agent forwarding would be used. It means more standing credentials
and a larger attack surface for the same result, so it was not built.

**Deploy mode.** Use `DEPLOY_MODE=containers` (§3b): Docker Engine on the VM, the
two realtime images built **on the VM** on every deploy. The game-server image is
a NativeAOT build, so memory on the VM matters (RUNBOOK-CLOUD-VM.md §0).

**GitHub Environment `test-cloud`: variables.** The values come from the
`test-cloud` row of `environments.tsv`; the preflight fails the deploy if they
disagree with it.

| Variable | Value |
|---|---|
| `RPG_DEPLOY_DIR` | `/opt/rpg-mmo-test-cloud` |
| `COMPOSE_PROJECT_NAME` | `rpg-mmo-test-cloud` |
| `COMPOSE_NAME_PREFIX` | `rpg-tc` |
| `DEPLOY_MODE` | `containers` |
| `GATEWAY_CONTAINER_PORT` / `GATEWAY_METRICS_PORT` | `8030` / `9132` |
| `GAMESERVER_CONTAINER_PORT` / `GAMESERVER_METRICS_PORT` | `9230` / `9131` |
| `GAMESERVER_PUBLIC_ADDR` | `<elastic-ip>:9230` (required: there is no default off the dev box) |
| `POSTGRES_PORT` / `POSTGRES_GAME_PORT` | `5462` / `5463` |
| `REDIS_PORT` | `6409` |
| `NAKAMA_GRPC_PORT` / `NAKAMA_HTTP_PORT` / `NAKAMA_CONSOLE_PORT` / `NAKAMA_METRICS_PORT` | `7379` / `7380` / `7381` / `9130` |
| `GRAFANA_PORT` / `PROMETHEUS_PORT` | `3004` / `9093` |
| `OTLP_GRPC_PORT` / `OTLP_HTTP_PORT` | `4347` / `4348` |
| `GAME_DB_URL` | `postgres://gamestate:<app-password>@localhost:5463/gamestate?sslmode=disable` (the host-side URL the migration step uses; see the note below) |
| `BIND_INTERNAL` | optional; defaults to `127.0.0.1` for internal host publications; `0.0.0.0` is refused on shared deployments |
| `INTERNAL_BIND_ALLOW` | optional; empty by default; space-separated, explicit bridge addresses permitted by the internal-port preflight; wildcards are forbidden |
| `GAMESERVER_CONTENT_BIND` | optional; empty by default, so compose inherits `BIND_INTERNAL`; keep unset on test-cloud so `9131/tcp` stays loopback-only |
| `GRAFANA_BIND` | optional; CD defaults to `BIND_INTERNAL`, then `127.0.0.1`; set explicitly to override the CD default |
| `MONITORING_ENABLED` | `false` while the manual stack on the same VM runs its monitoring profile (see below) |
| `LOKI_PORT` | optional; defaults to `3130` for this environment |

> **Known gap: Alertmanager's host port is not per environment.** `cd.yml` never
> writes `ALERTMANAGER_PORT` into `deploy/.env`, so every compose stack publishes
> Alertmanager on the default `127.0.0.1:9093`. For `test-cloud` that is also its
> own `PROMETHEUS_PORT`, and on the VM the manual stack's Alertmanager already
> holds it: with monitoring on, the preflight refuses the deploy. dev, staging and
> production share one host and would collide on `9093` the same way. Follow-up:
> an `ALERTMANAGER_PORT` column in `environments.tsv` and its plumbing in
> `cd.yml`. Until then `test-cloud` runs with `MONITORING_ENABLED=false`.

`GATEWAY_ADDR` and `GAMESERVER_ADDR` stay at their defaults (`:8000`, `:9000`):
they are the in-container listen addresses. Because `*_CONTAINER_PORT` is set
explicitly, the published ports do not depend on them. `REDIS_ADDR` can stay at
its default: containers reach Redis by service name, and only host-mode processes
use it.

> `cd.yml` does not write `POSTGRES_GAME_APP_PASSWORD` into `deploy/.env`
> (`VPS-SETUP.md` §2 records the same gap), so compose creates the `gamestate`
> role with its default `localdev-app`, and the `<app-password>` in `GAME_DB_URL`
> must be that value. Port `5463` is loopback-only by default (`BIND_INTERNAL`);
> keep it closed at the security group too. Wiring a real password through CD is a
> follow-up, not part of this change.

**Environment secrets.** Hard requirements: `JWT_SECRET` and `JOIN_TOKEN_SECRET`
(they must differ), `POSTGRES_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`, and
`GRAFANA_ADMIN_PASSWORD` while monitoring is on. Also set `REDIS_PASSWORD`,
`NAKAMA_SERVER_KEY` and `NAKAMA_HTTP_KEY` so no published default is left.
Optional: `TRANSPORT_KEY`, `ALERTMANAGER_DISCORD_WEBHOOK_URL`. Generate each with
`openssl rand -hex 32`, or copy them from the VM's manual-stack `.env` through
stdin as RUNBOOK-CLOUD-VM.md §12 step 6 shows (done on 2026-12-10; that `.env`
has no `REDIS_PASSWORD`, so the CD Redis runs without one).

**No required reviewer (owner decision 2026-12-14).** The owner removed the
Environment's required reviewer, so a `develop` push deploys to `test-cloud`
without approval. The deployment-branch rule (`develop` only) stays. The deploy
hold is therefore the only way to keep a deploy out of a measurement: set it
before the measurement starts. If a reviewer is added back, each job bound to the
Environment (`Back up databases`, `Deploy to test-cloud`) waits for approval and a
newer push cancels the waiting run when the meta gate is off. Meta-enabled
develop runs instead let the active run finish before the next one starts.

**Repository variables.** `TEST_CLOUD_ENABLED` (turns the path on), `DEVELOP_TARGET`
(`test-cloud` default, or `dev`; see above), `DEPLOY_HOLD_FILE` (optional path of
the hold file on the runner host) and the optional `TEST_CLOUD_AUTO_DEPLOY`
(chains a `test-cloud` deploy after a green `dev` deploy; only meaningful with
`DEVELOP_TARGET=dev`).

#### Manual meta stack after test-cloud

`META_DEPLOY_ENABLED` is a **repository variable**, off unless its value is
exactly `true`. Merging the workflow does not enable manual-stack deployment.
Once the owner opts in, a `develop` run targeting `test-cloud` follows this order:

```text
deploy-hold -> db-migrate (rpg-tc backup) -> deploy (rpg-tc) -> post-deploy-smoke
                                                           |
                                                           v
                                          deploy-meta (rpg-mmo-meta backup,
                                            checkout update, up, health)
                                                           |
                                                     summary / alert
```

`deploy-meta` needs `resolve`, `deploy-hold`, `deploy` and `post-deploy-smoke`.
It requires a successful deploy and a **successful**, rather than skipped,
smoke in the same run. It runs on `[self-hosted, test-cloud]`, bound to Environment
`test-cloud`, after those jobs have finished. The VM has one runner; the needs
edges serialize the two stacks even if another matching runner is later added.
`dev`, staging, release branches and other refs cannot use this path. A dispatch
from `develop` to `test-cloud` has the same gates. The optional chain from `dev`
reaches it through the later test-cloud run.

**Cancellation safety.** With `META_DEPLOY_ENABLED=true`, workflow-level
`cancel-in-progress` is false for incoming develop runs, including manual
dispatches. This protects the entire active run, including `deploy-meta`'s
backup, checkout update, `up` and localhost health check, from a newer push.
A job-level concurrency group alone would not stop workflow cancellation.
The newest pending run starts after the active run finishes; GitHub may replace
older pending runs. With the gate off, the existing test-cloud cancellation
behavior is unchanged. This does not prevent an operator cancelling manually.

The thin job calls `/usr/local/sbin/rpg-meta-deploy` with the full `${{ github.sha }}`,
the expected checkout path, and the common hold path. Install
`backend/deploy/meta-deploy.sh` at that fixed path, **root-owned**, and run it as
the checkout owner `ubuntu`. It accepts exactly those three arguments and reads
only the fixed owner-installed `/etc/rpg-meta-deploy.conf` for host configuration.
The directory and hold arguments must match that configuration. No arbitrary
script, command, user, config path or compose project can be passed by the job.
Never grant permission to sudo a script in the runner workspace or an
owner-writable checkout. This script itself must be reinstalled by the owner
when its implementation changes; CD does not self-update the privileged entry.

The script refuses tracked modifications, a detached HEAD, a branch other than
`develop`, a commit outside `origin/develop`, or a checkout ahead of/diverged
from the built SHA. It fetches `origin/develop`, then uses only
`git merge --ff-only <built-sha>`; it never resets, stashes, cleans or switches
branches. An older run cannot roll a newer manual checkout back. An existing
ignored `backend/deploy/.env` is required and retained. The script also requires
an explicit `GAMESERVER_CONTENT_BIND` there, to preserve the HTTPS content route
from studio-hub. It verifies project `rpg-mmo-meta` / prefix `rpg` and both
database containers' compose-project labels before invoking `db/backup.sh` with
`META_CONTAINER=rpg-postgres`, `GAME_CONTAINER=rpg-postgres-game`, `--db all`,
and a dedicated backup directory **outside the checkout**. It never tolerates
missing databases. Either dump failing prevents checkout update and `up`.

After backup and another clean-checkout check, it re-checks the measurement
hold, fast-forwards to the built SHA, re-checks the hold again and runs
`stack.sh up` with `STACK_GIT_REVISION=<built-sha>` and the configured
`STACK_ADVERTISE_HOST`. This rebuilds from that exact source. `stack.sh` retains
the local compose override containing map02, and selects both TLS overlays from
the retained `.env`'s `TLS_DIR`. `stack.sh health` then probes the manual stack's
own ports and pins. There is no bundle sync, `.env` regeneration, compose `down`,
or operation on studio-hub or another compose project. Do not perform a manual
checkout or stack update concurrently with CD.

**Owner setup, before enabling the gate.** These are instructions for the owner;
the implementation session does not connect to the VM or dispatch CD.

1. Keep `META_DEPLOY_ENABLED` unset or `false`. As `ubuntu` on the VM, ensure
   `/home/ubuntu/rpg-mmo-server` is a clean `develop` checkout containing the
   merged helpers. Resolve local work yourself; do not reset or stash it as part
   of CD setup. Set a change hold first, at the path that is active **now**: while
   `DEPLOY_HOLD_FILE` is unset that is the legacy `/home/gha-runner/deploy-hold`.
   Step 3 migrates it to the shared path; clear it only after the dry run in
   step 5. Then prepare directories and install the fixed wrapper:

   ```bash
   # Change hold at the path active now (legacy while DEPLOY_HOLD_FILE is unset).
   # Refuses if a hold already exists: wait for its owner instead.
   sudo -u gha-runner sh -c 'umask 0027; test ! -e "$1" && printf "owner=%s\ntask=%s\nexpires=%s\n" "$2" "$3" "$4" > "$1"' \
     sh /home/gha-runner/deploy-hold '<who>' '<task id>' "$(date -u -d '+90 min' +%Y-%m-%dT%H:%M:%SZ)"
   cd /home/ubuntu/rpg-mmo-server
   git status --short --untracked-files=no
   git branch --show-current                 # must be develop
   git fetch origin develop
   git merge --ff-only origin/develop
   sudo install -d -o ubuntu -g ubuntu -m 0700 /var/backups/rpg-mmo-meta
   sudo install -d -o gha-runner -g ubuntu -m 2750 /var/lib/rpg-deploy-control
   sudo install -o root -g root -m 0755 backend/deploy/meta-deploy.sh /usr/local/sbin/rpg-meta-deploy
   sudoedit /etc/rpg-meta-deploy.conf
   ```

   Write this configuration (replace the advertise host with the VM's Elastic
   IP or public DNS name, without a port or scheme; keep the exact paths in sync
   with the repository variables):

   ```bash
   META_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server
   META_BACKUP_DIR=/var/backups/rpg-mmo-meta
   META_STACK_ADVERTISE_HOST=<elastic-ip>
   DEPLOY_HOLD_FILE=/var/lib/rpg-deploy-control/deploy-hold
   ```

   Then `sudo chown root:root /etc/rpg-meta-deploy.conf` and
   `sudo chmod 0644 /etc/rpg-meta-deploy.conf`. `ubuntu` needs Docker access,
   Git fetch access to the repository, and `bash`, GNU `date`, `realpath`, `flock`,
   `curl`, Python 3 and the existing stack build tools. No write access to
   `/home/ubuntu` is granted to `gha-runner`.

2. In the manual `backend/deploy/.env`, retain the credentials, `TLS_DIR`, pins,
   sealing mode and other manual settings. Ensure these explicit bridge settings
   exist **before** the first deploy (studio-hub's Caddy reaches this content
   listener at `192.168.250.1:9101`):

   ```dotenv
   GAMESERVER_CONTENT_BIND=192.168.250.1
   INTERNAL_BIND_ALLOW=192.168.250.1
   ```

   The wrapper refuses an absent or empty `GAMESERVER_CONTENT_BIND` and validates
   that it is loopback or explicitly listed in `INTERNAL_BIND_ALLOW` before backup.
   The internal publication preflight also checks the allowed bridge binding. This preserves the
   public TLS content route through Caddy without modifying studio-hub.

3. Use **one readable hold file for both users**. `/home/gha-runner` is mode 0750,
   so the default hold there is not readable by `ubuntu`. The shared directory
   above is writable by `gha-runner` and traversable/readable by group `ubuntu`;
   its setgid bit gives newly created files that group. Create future holds as
   `gha-runner` with `umask 0027` (file mode 0640), or install them with those
   explicit ownership/modes. If an active hold exists at the old path, copy it
   **before changing** `DEPLOY_HOLD_FILE`; reconcile any existing destination
   first, and ensure no measurement relies on the old path:

   ```bash
   sudo test ! -e /home/gha-runner/deploy-hold || sudo install -o gha-runner -g ubuntu -m 0640 /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold
   sudo -u ubuntu test -r /var/lib/rpg-deploy-control
   ```

   The copy leaves the legacy file in place. While
   `/home/gha-runner/deploy-hold` exists, the fail-closed migration guard keeps
   **both stacks held**, even after that legacy hold expires or the shared hold
   is cleared. Set the repository variable `DEPLOY_HOLD_FILE` now (the
   `META_DEPLOY_DIR` and `DEPLOY_HOLD_FILE` commands of step 5, with
   `MSYS_NO_PATHCONV=1` from Git Bash): while it is unset the legacy path is the
   active one, so removing that file first would drop a change hold. After
   verifying the shared copy is readable by `ubuntu` and no measurement relies on
   the old path, remove the legacy file:

   ```bash
   sudo test ! -e /home/gha-runner/deploy-hold || {
     sudo cmp /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold &&
       sudo -u ubuntu test -r /var/lib/rpg-deploy-control/deploy-hold &&
       sudo rm -f /home/gha-runner/deploy-hold
   }
   ```

4. Use `sudo visudo -f /etc/sudoers.d/rpg-meta-deploy` to install **only** this
   command permission (the wrapper validates the wildcard arguments):

   ```sudoers
   gha-runner ALL=(ubuntu) NOPASSWD: /usr/local/sbin/rpg-meta-deploy *
   ```

   Validate with `sudo chmod 0440 /etc/sudoers.d/rpg-meta-deploy`,
   `sudo visudo -cf /etc/sudoers.d/rpg-meta-deploy` and `sudo -l -U gha-runner`.
   The run-as user is `ubuntu`, never root; no general shell or Git permission
   is added. `sudo -n` fails red if this setup is missing.

5. Keep the Environment's `develop` branch policy and the single test-cloud
   runner restrictions described above. Set repository variables, enabling the
   new gate **last** (the existing `TEST_CLOUD_ENABLED=true` is also required):

   Before the gate, prove the setup without touching the stack: with the shared
   hold still set (see step 3), run the wrapper exactly as the job does. It must
   exit 75 with `held=true`. Any other code is a setup error to fix first, for
   example the sudoers rule, the config, the hold's readability by `ubuntu`, the
   directory/hold agreement, a dirty checkout or a missing backup directory:

   ```bash
   sha=$(git -C /home/ubuntu/rpg-mmo-server rev-parse HEAD)
   sudo -u gha-runner sudo -n -H -u ubuntu /usr/local/sbin/rpg-meta-deploy \
     "$sha" /home/ubuntu/rpg-mmo-server /var/lib/rpg-deploy-control/deploy-hold; echo "rc=$?"   # rc=75
   ```

   Then clear the hold on the VM. After step 3 only the shared file exists; both
   paths must be empty before the gate, or the first run is held (or, for the
   legacy file, held regardless of expiry):

   ```bash
   sudo -u gha-runner rm -f -- /var/lib/rpg-deploy-control/deploy-hold
   sudo test ! -e /var/lib/rpg-deploy-control/deploy-hold && sudo test ! -e /home/gha-runner/deploy-hold && echo holds-clear
   ```

   Then set the variables, the gate last. `META_DEPLOY_DIR` and
   `DEPLOY_HOLD_FILE` are already set in step 3; repeating them is harmless. From Git Bash on Windows, keep
   `MSYS_NO_PATHCONV=1`: without it Git Bash rewrites `/var/lib/...` to
   `C:/Program Files/Git/var/lib/...` before `gh` stores it, and both stacks then
   fail red on the path mismatch. Read the values back:

   ```bash
   export MSYS_NO_PATHCONV=1    # Git Bash only; harmless elsewhere
   gh variable set META_DEPLOY_DIR --repo Cuvara/rpg-mmo-server --body /home/ubuntu/rpg-mmo-server
   gh variable set DEPLOY_HOLD_FILE --repo Cuvara/rpg-mmo-server --body /var/lib/rpg-deploy-control/deploy-hold
   gh variable list --repo Cuvara/rpg-mmo-server --json name,value \
     --jq '.[] | select(.name | test("META_DEPLOY_DIR|DEPLOY_HOLD_FILE")) | .name + "=" + .value'
   gh variable set META_DEPLOY_ENABLED --repo Cuvara/rpg-mmo-server --body true
   ```

   The first `deploy-meta` after #560 also recreates `rpg-postgres`,
   `rpg-postgres-game`, `rpg-redis` and `rpg-nakama`, because their publications
   move to loopback; expect a short data-tier restart. The host-port Prometheus
   jobs `gateway` and `gameserver` then read DOWN by design (containers mode,
   `MONITORING.md` "Behaviour per deploy mode"); no alert fires.

   The next `develop` test-cloud deploy can now update both stacks. The run lead
   watches that first deployment after merge; do not dispatch `cd.yml` as part
   of implementation or offline verification. Unset the gate or set it to
   `false` to disable future manual-stack updates.

**Hold and failure reporting.** The initial `deploy-hold` job gates both stacks.
`deploy-meta` re-runs the same check after its Environment approval. The wrapper
checks before fetch/backup, after backup, and immediately before `up`; it reads
the shared file through `deploy-hold.sh`. A held meta invocation returns 75,
which the job records as `held=true` and a successful intentional skip. A hold
set after checkout update can leave HEAD advanced, with containers unchanged.
A hold does not interrupt a build or recreation already past the final check.
Unreadable holds or a failed hold check fail red. Backup, Git, sudo setup, `up`
and post-deploy health failures also fail red with an error annotation; failures
after fast-forward retain that checkout commit for operator inspection, with no
automatic rollback. The pipeline summary reports the meta job and hold result.
The develop alert treats a meta failure as red, and leaves the existing cd-red
issue unchanged when meta is held or cancelled; a disabled meta gate preserves
the usual test-cloud alert behavior.

`tests/test_cd_meta_deploy.py` covers the job gates, graph, result reporting and
bundle policy. `bash backend/deploy/tests/meta_deploy_test.sh` exercises the
installed-script logic offline with fake Git/Docker and fixture helpers. The
verification session runs these with the deploy suite; no real backup, stack,
VM or workflow is used.

#### Measurement deploy hold

A deploy replaces the containers on the VM, so a deploy during a load, soak or
churn run ruins the measurement. A **hold file** on the runner host tells CD to skip
the deploy.

| | |
|---|---|
| Script | `backend/deploy/deploy-hold.sh`, run by the `deploy-hold` job |
| Path | Repository variable `DEPLOY_HOLD_FILE` is the documented source for the active path. If unset/empty, use runner `$HOME/deploy-hold` (`/home/gha-runner/deploy-hold` on the VM). Once `deploy-meta` is enabled, set it to `/var/lib/rpg-deploy-control/deploy-hold` so both users can read the same hold; see the path-resolving commands in RUNBOOK-CLOUD-VM section 12. |
| Format | `key=value` lines: `owner=`, `task=`, `expires=<ISO-8601 UTC>` (parseable by `date -u -d`, e.g. `2026-12-14T18:00:00Z`), optional `note=`. The file is read line by line in bash as data, never sourced |
| No file | `held=false`, summary line "no deploy hold" |
| `expires` in the future | `held=true`, `::notice::` and summary "Deploy HELD by <owner> for <task> until <expires>: deploy skipped; remove <path> or wait for expiry" |
| `expires` in the past | `held=false`, `::warning::` "expired deploy hold ignored"; the file stays in place |
| `expires` missing or unparseable | `held=true`, `::warning::` "deploy hold has no valid expires=; honoured until the file is removed" |
| Legacy `$HOME/deploy-hold` exists while a different `DEPLOY_HOLD_FILE` is set | `held=true`, `::warning::` naming the legacy path, regardless of its expiry; reconcile both paths before clearing the legacy file |

The script writes `held` and `hold_reason` to `$GITHUB_OUTPUT` and the summary, and
exits 0 in every case above (non-zero only on an internal error). `db-migrate` and
`deploy` run only when `held != 'true'`; `alert` does too, so a held run neither
opens nor closes the `cd-red` issue. A failed hold check fails the run, so a skipped
deploy turns red instead of deploying silently. Because `deploy-hold` runs before
the Environment approval, `db-migrate` and `deploy` re-run the script as their first
step after the checkout ("Re-check measurement hold after approval"): a hold set
while the run waited for approval refuses the job (red, with an `::error::` and a
summary line) before it touches the host. A hold does **not** stop a job already past
that re-check. Set and clear commands and the checklist for measurement tasks:
[RUNBOOK-CLOUD-VM.md §12 "Measurement deploy hold"](RUNBOOK-CLOUD-VM.md#measurement-deploy-hold).

**Disk check and host maintenance.** After the hold re-check, the `deploy` job runs
two steps before it touches the host. "Prune superseded CD images before the disk
check" runs only when the repository variable `HOST_MAINT_ENABLED` is `true`. It calls
`sudo -n /usr/local/sbin/rpg-host-maint prune`, which keeps in-use, rollback, tenant
and control-plane images (`rpg-disk-hygiene --scope cd`). It exists because the
`host-maintenance` job prunes only after a green deploy: a VM already below the
threshold would fail the check on every run and never recover. The step never fails
the job. Exit 0 and 4 continue (4 adds a `::notice::` that the disk check decides),
75 (another run holds the lock) adds a `::warning::`, and any other exit adds a
`::warning::` naming the exit code. "Check free disk space" then stays the gate: it
requires `CD_MIN_FREE_GB` GiB (default `6`; `0` disables it) on the deploy filesystem
and, in containers or Kubernetes mode, on the Docker filesystem, and fails the deploy
before any service is stopped. The post-deploy `host-maintenance` job (develop only,
`HOST_MAINT_ENABLED == 'true'`) is unchanged: it installs the host scripts from the
deployed commit, then prunes again. Setup and variables:
[RUNBOOK-CLOUD-VM.md](RUNBOOK-CLOUD-VM.md).

**Realtime rebuild disk budget (2026-12-26).** The incident planning figures are
about **6 GB per realtime rebuild** on the VM system Docker daemon and **4-5 GB/h**
of rootless CI refill. These are capacity estimates, not guaranteed reclaimable
bytes. `CD_MIN_FREE_GB=6` checks **6 GiB** at one point before the build; it does
not reserve that space against concurrent CI writes. An hour of CI refill plus
one rebuild therefore budgets roughly 10-11 GB of writes before reclamation.
The [capacity drill](drills/2026-12-26-vm-disk-capacity.md) records 0.41 GiB free
after a failed build, 2.877 GB recovered from 54 inactive system build-cache records,
and **0 B** recovered by dangling-image pruning on either daemon. Its final
11.81 GiB free was a snapshot after draining CI, not a steady-state guarantee.

The chosen approach retains the existing BuildKit cache reuse and documents the
remaining rebuild cost; this change claims **no measured reduction** from 6 GB.
The runner's ordinary `docker build` uses BuildKit on the supported modern Docker
engine. Both Dockerfiles declare `GIT_REVISION` in the final runtime stage after
the binary copy, so a revision-only change reuses compilation layers and stamps
the new revision label. The gameserver also copies content in the runtime stage,
so a content-only change can reuse NativeAOT output. Keep building with the new
`GITHUB_SHA`, without `--no-cache`, and retain the SHA tags used for deployment
and rollback. The options considered are:

| Option | Decision and disk implications |
|---|---|
| Reuse BuildKit layers with the current builds | Retained. Avoids unnecessary compilation when inputs match; source changes can still incur the approximately 6 GB rebuild budget. No new builder or exported cache store is created. |
| Prune cache immediately after each build | Deferred. `docker builder prune` targets the selected builder's cache, not one build's records; `until` is an age/last-use filter, not a build identifier. A conservative age filter can miss the fresh records, while aggressive pruning loses reuse and increases later cold-build work. Keep cleanup in the existing host-maintenance policy, which preserves deployed and rollback images. The drill's 2.877 GB recovery was after a failed build, not a measured saving on every successful deploy. |
| Skip an unchanged image and retag an older revision | Rejected. Retagging does not update `org.opencontainers.image.revision`; `k8s/dev-up.sh` checks that label against the deployed commit. Running the cached build stamps the correct revision without recompiling unchanged layers. |
| Prune dangling images or use broad image/system pruning | No extra prune in the build step. Dangling-image pruning recovered 0 B in the incident; broad image removal can lose the new SHA image before containers reference it or remove rollback tags. |

Measure a cold source build and a warm revision-only build in an owner-granted
VM window before selecting more aggressive cleanup: record filesystem free
bytes and system `docker system df` before/after build and after maintenance,
plus cache hits and elapsed time. No local Docker or VM measurement was run for
this change. A post-build cleanup cannot reduce the peak space needed to finish
that same build; the pre-build gate and continuous rootless hygiene remain needed.

**Smoke from the VM.** `post-deploy-smoke` runs **on the VM** and dials
`GAMESERVER_PUBLIC_ADDR`, the Elastic IP. The UDP packets leave through the
internet gateway and come back, so the security group must allow the VM's own
Elastic IP as a source for `9230/udp`, or the smoke join times out.

### Building for arm64

The backend images build for `linux/amd64` (default) and `linux/arm64`; BuildKit sets
`TARGETARCH` from `--platform`. Run from `backend/`:

```bash
docker build --platform linux/arm64 -f deploy/docker/Dockerfile.gameserver-dotnet -t rpg-mmo/gameserver-dotnet:arm64 .
docker build --platform linux/arm64 -f deploy/docker/Dockerfile.gateway -t rpg-mmo/gateway:arm64 .
docker build --platform linux/arm64 -f deploy/docker/Dockerfile.nakama -t rpg-mmo/nakama:arm64 .

# Check the RID mapping without compiling (prints "Selected NativeAOT RID: linux-musl-arm64"):
docker build --progress=plain --no-cache --target rid-probe --build-arg TARGETARCH=arm64 -f deploy/docker/Dockerfile.gameserver-dotnet .
```

- `Dockerfile.gameserver-dotnet` maps `amd64` to `linux-musl-x64` and `arm64` to
  `linux-musl-arm64`; any other `TARGETARCH` fails the build with an explicit message.
  The SDK stages run on the target platform, because NativeAOT does not cross-compile
  across architectures on Linux without a cross toolchain.
- `Dockerfile.gateway` is a static `CGO_ENABLED=0` Go build; `GOARCH` defaults to the
  build platform, so a native arm64 build yields an arm64 binary.
- `Dockerfile.nakama` builds the CGO Nakama plugin: build it on the same architecture as
  the Nakama runtime that loads it.
- An arm64 build on an amd64 host runs every build step under QEMU emulation. Docker Desktop
  ships QEMU binfmt (`docker buildx ls` lists `linux/arm64` while it runs); a plain Docker
  Engine host needs `docker run --privileged --rm tonistiigi/binfmt --install arm64` first.
  An emulated NativeAOT compile is slow and not representative, so the authoritative arm64
  build runs natively (see "Native arm64 proof" below).
- The builds need BuildKit (the default since Docker 23 and in Docker Desktop): the legacy
  builder (`DOCKER_BUILDKIT=0`) leaves `TARGETARCH` empty, and the gameserver build then
  fails with `Unsupported TARGETARCH ''`.
- Published images (`publish-images.yml`, `cd.yml`) are still amd64-only. Multi-arch
  publishing is a follow-up.

**Native arm64 proof.** `.github/workflows/arm64-images.yml` builds the gateway and the
game server image on GitHub's free hosted `ubuntu-24.04-arm` runner (no QEMU) and fails
unless both of these hold for each image, printing both into the job summary:

- `docker image inspect --format '{{.Architecture}}' <image>` prints `arm64`;
- `file` on the binary copied out of the image (`docker create` + `docker cp`:
  `/usr/local/bin/gateway`, `/app/GameServer`) reports `ELF 64-bit LSB ... ARM aarch64`.

Triggers: `pull_request` touching `backend/deploy/docker/**` or the workflow file, and
`workflow_dispatch`. It builds and pushes nothing, and has `permissions: contents: read`.
It uses GitHub-hosted runners only: the repository is public and the self-hosted
`test-cloud` runner must never receive a pull-request job. The Nakama images are not
built by it (the base image is multi-arch and the plugin needs the runtime's architecture).

### Concurrency

`concurrency.group` is `cd-<environment>`: one deploy per environment at a time.
Newer runs cancel running ones except for incoming meta-enabled develop runs,
which wait for the active run to finish and may supersede only pending runs.
Two `release-*` branches share the production lock and retain cancellation.

---

## 4. Self-hosted runner setup (per environment)

The runner machine **is** the target — your VPS, or your own machine for `dev`.

**Setting one up is documented once, in [`VPS-SETUP.md`](VPS-SETUP.md) §1**, and
automated by `scripts/bootstrap-vps.sh`: Docker CE, the deploy user and
directory, the runner registered with the right labels and installed as a
systemd service, and the firewall. Do not duplicate those steps here — they
drift.

What this pipeline relies on the runner providing:

| Requirement | Why |
|-------------|-----|
| Labels `self-hosted` + the environment name (`dev` / `staging` / `production` / `test-cloud`) | `resolve` emits those labels and `deploy` runs on them. A missing label means the run queues forever. |
| `docker` + `docker compose` v2, runner user in the `docker` group | The meta stack, and the image builds in containers mode. |
| `curl`, and `nc` or bash `/dev/tcp` | Health probes. |
| Write access to `$RPG_DEPLOY_DIR` | The bundle is installed there. |
| Installed as a systemd service | Deploys survive logout and reboot. |

| `kubectl` (k8s mode), `python3`, `bash` >= 4 | `dev-up.sh` and the post-deploy verification suite. |

Go and the .NET SDK are **not** needed — only prebuilt binaries land there, and
that is a constraint on the workflow, not just an observation about the box.

**Anything the `deploy` job needs to run must be built by an `ubuntu-latest` job
and travel in the bundle.** The k8s post-deploy verification broke this twice at
once: `verify.sh` built `verify/probe` on demand and `verify/lib/checks_flow.sh`
built `backend/smoketest` on demand, both with a bare `go build`. On the dev
runner Go is not on the default non-login PATH, so CD run 32207995779 reported
`data.nakama_plugin` FAIL ("probe build failed"), `flow.smoke` FAIL ("go: command
not found") and `flow.stack_identity` SKIP. The fix is the bundle, not
`actions/setup-go` on the deploy job: a compiler there would produce binaries no
CI job had gated, and would make the apply-artifacts-to-a-cluster job depend on a
toolchain it has no reason to carry. The verification step now exports
`VERIFY_SMOKETEST_BIN=$GITHUB_WORKSPACE/dist/bin/smoketest` and
`VERIFY_PROBE_BIN=$GITHUB_WORKSPACE/dist/bin/verify-probe`, and fails the step
with `::error::` if the bundle is missing either — a pipeline defect must not be
reported as a broken deployment.

That fix left one gap, now closed: building the probe in CD made a deploy the
first place a non-compiling probe could surface, on a change already merged.
`ci.yml` gates it at PR time as `test-verify-probe`: `go vet`, `go test -race`
and a build. The tests (`probe/main_test.go`, added with the KCP join in #451)
drive the join against a loopback KCP listener and pin that `kcp_join=ok` is
printed only after a received `MsgJoinTokenResp`. Before they existed the job
deliberately skipped `go test`, because a green `[no test files]` is the
ambiguous "passed while asserting nothing" signal this pipeline refuses
elsewhere. The probe links against
`backend/shared` through a `replace` directive, so a wire-format change can break
it there and nowhere else in CI.

### 4a. The `dev` runner is WSL, and `docker` there is a shim

**Read this before debugging a failed `dev` deploy.** It is the least obvious
thing about this pipeline and it is not visible from any workflow file.

The `dev` runner is a WSL2 Ubuntu distro on a Windows box with Docker Desktop.
**Docker Desktop's WSL integration is DISABLED for this distro**, so the
Linux-native Docker CLI cannot reach a daemon:

```
$ ls -l /usr/bin/docker
/usr/bin/docker -> /mnt/wsl/docker-desktop/cli-tools/usr/bin/docker

$ /usr/bin/docker version
Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?

$ curl --unix-socket /var/run/docker.sock http://localhost/_ping
curl: (56) Recv failure          # the socket file exists but nothing is listening
```

The fix in place is a two-line shim that forwards to the Windows CLI:

```sh
# /usr/local/bin/docker   (mode 0755)
#!/bin/sh
exec docker.exe "$@"
```

It works because the runner's `PATH` (`~/actions-runner/.path`, captured at
`svc.sh install` time) lists `/usr/local/bin` **before** `/usr/bin`:

```
… :/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin: …
$ PATH="$(cat ~/actions-runner/.path)" command -v docker
/usr/local/bin/docker
```

Notes that will save you time:

- The `.path` file is a **snapshot**. Changing your interactive shell's `PATH`
  does not change the runner's. There is a second, identical shim at
  `~/cuongnd/bin/docker` for interactive use; `~/bin` is **not** on the runner's
  `PATH`, which is exactly why the `/usr/local/bin` one had to be added.
- Because `/usr/local/bin` wins, **the shim shadows `/usr/bin/docker`
  unconditionally.** Enabling WSL integration later would change nothing on its
  own — see [§4b](#4b-why-we-have-not-enabled-wsl-integration).
- A CD deploy failed on exactly this after a reboot, before the shim existed.

#### The path-translation rule this forces on every script

`docker.exe` is a Windows binary. It does not understand Linux absolute paths,
and — critically — **it does not reject them.** It resolves them against the
current drive:

```
$ docker.exe compose -f /mnt/e/SecretProject/rpg-mmo-server/backend/deploy/docker-compose.yml ps
open E:\mnt\e\SecretProject\rpg-mmo-server\backend\deploy\docker-compose.yml: The system cannot find the path specified.
```

For `-f` that is a loud error. **For a bind mount it is silent:**

```
$ docker.exe run --rm -v /mnt/e/SecretProject/rpg-mmo-server/backend/deploy:/x alpine ls /x
$ echo $?
0                        # exit 0, and /x is an EMPTY directory
```

Docker Desktop creates the nonexistent `E:\mnt\e\…` on the Windows side and
mounts *that*. The container sees an empty directory and the command succeeds.
This is the same failure shape as the Redis restore bug in
[`DISASTER-RECOVERY.md`](DISASTER-RECOVERY.md#4-the-bug-the-drill-found---mode-live-restored-nothing-and-said-done):
a wrong result reported as success.

**`$PWD` is an absolute path, so it is affected too** — this is the trap most
likely to bite someone:

```
$ cd backend/deploy
$ docker.exe run --rm -v "$PWD:/x" alpine sh -c 'ls /x | wc -l'
0                        # silently empty
$ docker.exe run --rm -v ".:/x"   alpine sh -c 'ls /x | wc -l'
12                       # correct
```

So the rule is narrower than "keep paths cwd-relative": **the mount source must
be a literal relative path (`.`, `./monitoring`), never `$PWD` or `$(pwd)`.**

Current state — verified 2026-08-06, nothing in the repo violates this:

| Consumer | Why it is safe |
|---|---|
| `docker-compose.yml` | Every bind mount is relative (`./db/…`, `./modules`, `./monitoring/…`); `cd.yml` `cd`s into `$RPG_DEPLOY_DIR/deploy` first |
| `db/backup.sh`, `db/restore.sh`, `db/redis-backup.sh`, `db/redis-restore.sh` | Move bytes through `docker exec` / `docker run -i` **stdio**, never a host bind mount. Where they do use `-v`, the source is a **named volume**, which is immune to path translation |
| `scripts/build-all.sh`, all four `db/` scripts | Ship a `detect_docker()` that tries `docker` then `docker.exe`, so they work on the VPS and under WSL without the shim |
| `cd.yml` image builds | `working-directory: backend` + relative `-f deploy/docker/…` |

Bind mounts were confirmed live, not just read: `prometheus.yaml` (3917 B),
`rpg-dashboards.yaml` (518 B), the dashboards dir and `nakama.so` (18 MB) are
all present *inside* the running containers, so nothing silently mounted empty.

None of this applies to a real Linux VPS, where `docker` is `docker` and
absolute paths are absolute paths. The constraint is WSL-dev-only and costs
nothing to keep.

### 4b. Why we have not enabled WSL integration

Docker Desktop can expose a working `/var/run/docker.sock` inside this distro
(Settings → Resources → WSL integration → toggle `Ubuntu`). That would retire
the shim and the path-translation rule. **Recommendation: not now.** Evidence:

| | |
|---|---|
| **What it would fix** | The silent-empty-mount landmine above, permanently. That is the whole benefit, and it is a latent risk, not a live bug — no current code trips it |
| **Speed** | Not an argument. `docker.exe` costs **~85 ms per invocation** (measured, 10× `docker version`) vs ~25 ms native. Across a CD run that is a few seconds |
| **Bind-mount throughput** | Unchanged. The repo and `$RPG_DEPLOY_DIR` both live on `/mnt/e`, a Windows NTFS drive. Container I/O against it crosses the same 9p/drvfs boundary either way |
| **The toggle alone does nothing** | `/usr/local/bin` precedes `/usr/bin` in the runner's frozen `.path`, so `docker` keeps resolving to the shim. Switching is a **two-step** change: flip the toggle **and** remove the shim. Flipping only the toggle produces no observable difference, which is a great way to conclude it "did not work" |
| **Blast radius** | Every deploy path changes daemon endpoint at once: image builds, `compose up`, the health probes, the four `db/` scripts, and the Agones/k8s containers currently running on Docker Desktop's Kubernetes. All of it is re-validated only by running a real deploy |
| **Timing** | G1 (self-registration) is mid-flight and the security change has just landed. Swapping the container runtime plumbing underneath that, for a latent-risk fix worth a few seconds per deploy, is a bad trade |

**Revisit when** someone actually needs an absolute host bind mount, or when the
`dev` runner moves off WSL. Until then the cost of staying is one documented
shim and one rule (`.` not `$PWD`), both now written down here instead of living
in one person's head.

If we do switch, the procedure and its rollback:

```bash
# 1. Docker Desktop → Settings → Resources → WSL integration → enable "Ubuntu" → Apply & restart
#    (GUI, user action — cannot be scripted from here)

# 2. Verify the socket is actually live BEFORE touching the shim
curl --unix-socket /var/run/docker.sock http://localhost/_ping   # want: OK
/usr/bin/docker version --format '{{.Server.Version}}'           # want: a version, not an error

# 3. Only then retire the shim (keep a copy — this is the rollback)
sudo mv /usr/local/bin/docker /usr/local/bin/docker.shim.bak
PATH="$(cat ~/actions-runner/.path)" command -v docker           # want: /usr/bin/docker

# 4. Re-run a full dev deploy and re-verify the bind mounts landed non-empty:
docker exec rpg-lgtm ls -l /otel-lgtm/prometheus.yaml
docker exec rpg-nakama ls -l /nakama/data/modules/nakama.so

# ROLLBACK (any step fails):
sudo mv /usr/local/bin/docker.shim.bak /usr/local/bin/docker
#   The shim is self-contained and needs no daemon-side state, so restoring it
#   is instant and does not depend on the toggle being flipped back.
```

Do **not** delete the shim before step 2 passes: with the toggle off and the
shim gone, the runner has no working `docker` at all and every deploy fails.

### Optional: systemd units for host mode

Recommended for staging/production when `DEPLOY_MODE=host`. `deploy-local.sh`
auto-detects `rpg-gateway.service` / `rpg-gameserver.service` and uses
`systemctl` instead of its nohup fallback, which gives you restart-on-crash and
survival across reboots.

```ini
# /etc/systemd/system/rpg-gateway.service
[Unit]
Description=RPG MMO Gateway
After=network.target docker.service

[Service]
Type=simple
EnvironmentFile=-/etc/rpg-mmo/env
ExecStart=/opt/rpg-mmo/bin/gateway --addr=:8000
Restart=always
RestartSec=3
User=rpg

[Install]
WantedBy=multi-user.target
```

…and `rpg-gameserver.service` with
`ExecStart=/opt/rpg-mmo/bin/gameserver-dotnet --addr=:9200 --map-id=map_01`.
Then `sudo systemctl daemon-reload && sudo systemctl enable --now rpg-gateway rpg-gameserver`,
and grant the runner user passwordless restart rights in
`/etc/sudoers.d/rpg-mmo`:

```
runner ALL=(root) NOPASSWD: /bin/systemctl restart rpg-gateway, /bin/systemctl stop rpg-gateway, /bin/systemctl restart rpg-gameserver, /bin/systemctl stop rpg-gameserver
```

In `DEPLOY_MODE=containers` none of this applies — `restart: unless-stopped`
does the same job.

---

## 5. Secrets & variables (GitHub Environments)

**The complete catalogue — every secret and variable, with meaning, default and
whether it is required — is [`VPS-SETUP.md`](VPS-SETUP.md) §2**, along with
`scripts/setup-github-env.sh`, which sets all of them for a new environment in
one command. This section covers only how the pipeline *treats* them.

Environments are `dev`, `staging`, `production` and `test-cloud` (Settings → Environments).
Put protection rules (required reviewers, branch restriction to `release-*`) on
**production**. `test-cloud` is off until `TEST_CLOUD_ENABLED=true`; a
deployment-branch rule limiting it to `develop` is **required** (enable it before
setting that variable). The live Environment has no required reviewer (owner
decision 2026-12-14), so every `develop` push deploys without approval.

**Repository variables for the cloud test VM** (Settings → Secrets and variables →
Actions → Variables, not an Environment): `TEST_CLOUD_ENABLED` (the exact string
`true` turns the `test-cloud` path on), `DEVELOP_TARGET` (`test-cloud` default, or
`dev`: where a `develop` push deploys), `DEPLOY_HOLD_FILE` (optional hold-file
path) and `TEST_CLOUD_AUTO_DEPLOY` (the exact string `true`, together with
`TEST_CLOUD_ENABLED` and `DEVELOP_TARGET=dev`, chains a `test-cloud` deploy after a
green `dev` deploy). The full `test-cloud` Environment variable and secret list
is in [test-cloud](#test-cloud-cd-to-the-cloud-test-vm).

**Hard requirements.** The deploy job fails loudly if any of these is empty:
`JWT_SECRET`, `JOIN_TOKEN_SECRET`, `POSTGRES_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD` — plus
`GRAFANA_ADMIN_PASSWORD` whenever `vars.MONITORING_ENABLED` is not exactly
`false`, because a Grafana published with a default password is an open door.
It also fails when `JOIN_TOKEN_SECRET` equals `JWT_SECRET`: the split exists so a
compromised game server cannot mint client auth tokens, and one shared value
silently gives that up. The game server no longer reads `JWT_SECRET` at all
(ADR-33 D7), so it cannot detect the reuse itself; this CD check, the
`k8s/dev-up.sh` check on `rpg-app-secrets` and `./stack.sh check-secrets` (also
run by `./stack.sh up`) are where it is caught.

**`NAKAMA_TLS_CERT` and `NAKAMA_TLS_KEY` are variables, not secrets.** Both are
in-container file paths (compose passes them to `nakama --socket.ssl_certificate` and
`--socket.ssl_private_key`; CD trims them because they are paths). The private key
file must be provisioned on the host. Never put key content in a variable.

**`ALERTMANAGER_DISCORD_WEBHOOK_URL` is an optional environment secret.**

| | |
|---|---|
| Scope | GitHub Environment secret (`dev`, `staging`, `production`) |
| Required | No. Empty never fails the deploy |
| Empty means | The deploy prints one `::warning::` naming the secret (never a value) while `vars.MONITORING_ENABLED` is not `false`, and Alertmanager runs without Discord delivery. Prometheus still evaluates the rules and the Alertmanager UI still lists them |
| Where it goes | `deploy/.env` (mode 600, never echoed). The alertmanager container entrypoint copies it to a tmpfs file that `monitoring/alertmanager.yml` reads through `webhook_url_file`. A host file would not work: the container runs as `nobody` and cannot read a mode-600 file owned by the deploy user |
| Why CD sets it | `deploy/.env` is regenerated wholesale on every deploy, so a value set by hand on the host was wiped by the next deploy |

It is separate from `DISCORD_WEBHOOK_URL` on purpose. `DISCORD_WEBHOOK_URL` is
repository-level and only the `alert` job uses it, for CD-red notices on
`develop`. Alertmanager alerts are per environment, so each environment can post
to its own channel, and `ALERTMANAGER_DISCORD_WEBHOOK_URL` is already the
variable name that `docker-compose.yml` and
[`MONITORING.md`](MONITORING.md) ("Routing and the Discord webhook") use.

#### Host-down probe secrets

`host-down-probe.yml` uses two **repository** secrets and one optional **repository** variable (Settings,
Secrets and variables, Actions; not an Environment, because the workflow has no `environment:`). Names only;
a value never appears in the repository, a log or this document:

| Name | Kind | Meaning |
|---|---|---|
| `HOST_PROBE_TARGET` | repository secret | `<host>:<port>` of the public gateway TCP endpoint of the host that runs the control plane. A secret, not a variable, because the repository and its logs are public |
| `HOST_PROBE_WEBHOOK_URL` | repository secret | Discord webhook URL of the on-call channel (the value of `ALERTMANAGER_DISCORD_WEBHOOK_URL` may be reused). Separate from `DISCORD_WEBHOOK_URL` (CD-red notices) |
| `HOST_PROBE_MODE` | repository variable, optional | `tcp` (default) or `tls` |

Both secrets reach the script only through the step's `env:` block, never inside a `run:` line, and the script
masks them with `::add-mask::`. Set them with `gh secret set <NAME> --repo <owner>/<repo>` reading the value
from stdin, as in [ONCALL.md](ONCALL.md#host-down-probe-setup). Dispatching the workflow (including the
`drill=true` drill) is a human gate.

**`stack.sh` secure-defaults guard.** CD does not run `stack.sh` (it uses
`compose-stack.sh` and already refuses the Nakama defaults), but `./stack.sh up` and
`./stack.sh check-secrets` run `check_secrets`, which refuses well-known dev values
on a non-dev stack:

- A stack is a **dev stack** when `--scratch` is used, or when `DEPLOY_ENVIRONMENT`
  is unset, empty, `local` or `scratch`. Local dev with `.env` from `.env.example`
  works unchanged.
- Any other `DEPLOY_ENVIRONMENT` (`dev`, `staging`, `production`, a tenant name) is
  **strict**. `STACK_SECRETS_STRICT=1` forces strict anywhere.
- Strict refuses, naming the variable and suggesting `openssl rand -hex 32`:
  `NAKAMA_SERVER_KEY` empty or `defaultkey`; `NAKAMA_HTTP_KEY` empty or
  `defaulthttpkey`; `JWT_SECRET` empty or containing `dev-secret-change-me`;
  `JOIN_TOKEN_SECRET` empty or containing `dev-join-secret-change-me`;
  `POSTGRES_GAME_APP_PASSWORD` empty or `localdev-app`.
- An empty `TRANSPORT_KEY` only warns: the client must be given the same key, and
  `GAMESERVER_SEALED=require` gives confidentiality without it.

No new GitHub variable or secret name is introduced by this guard.

**Handling.** Secrets are passed to the step as environment variables, checked
for emptiness *by name only*, and written to `$RPG_DEPLOY_DIR/deploy/.env` under
`umask 077` + `chmod 600`. The log prints the variable count, never a value.
That single `.env` is what both `docker compose` and the host binaries read, so
the meta stack and the realtime services cannot disagree about a secret.

**Scope matters.** These are *environment*-scoped. A repository-level secret of
the same name does not satisfy `secrets.X` inside a job with
`environment: <name>` — it resolves to empty and fails the check above.

> **Nakama key constraint (runtime-fatal):** `session.encryption_key` and
> `session.refresh_encryption_key` must differ — Nakama refuses to start when they
> are identical. `docker-compose.yml` therefore passes
> `--session.refresh_encryption_key "$${JWT_SECRET}-refresh"` while
> `--session.encryption_key` stays the raw `JWT_SECRET` (the value the gateway
> verifies against; the game server does not receive it). Do not "simplify" these to the same value.

---

## 6. Branch strategy

```
feature/*  ──PR──►  main      (ci.yml validates; no deploy)
                      │
                      ├──►  develop     ──► CD ──► test-cloud VM (DEVELOP_TARGET, default; `dev` VPS only when set)
                      ├──►  staging     ──► CD ──► staging VPS
                      └──►  release-X.Y ──► CD ──► production VPS
```

- `main` stays the integration trunk validated by `ci.yml`.
- `develop` / `staging` are long-lived deploy branches — fast-forward from `main`.
- `release-X.Y` is cut from `main` for a production push; hotfixes land on the
  release branch and are cherry-picked back.

### 6b. Which workflow gates which PR

In practice feature branches PR into **`develop`**, not `main` — the diagram
above describes the intended trunk flow, not what the team does day to day. That
mismatch is what hid the following bug until 2026-08-06:

> `ci.yml` listed only `[main, master]` under `pull_request`, so **every PR into
> `develop` reported no checks at all**. `gh pr checks <n>` answered "no checks
> reported on the ... branch", which is visually easy to mistake for "nothing
> failing". Go changes merged into `develop` with zero CI for the life of the
> project.

Current, after the fix:

| Workflow | Runs on PR into | Path filter on PR | What it proves |
|---|---|---|---|
| `ci.yml` (Go) | `main`, `master`, `develop`, `staging` | **none** — every PR runs it | shared/gateway/nakama/smoketest/integration compile + unit tests pass; gateway and smoketest binaries build |
| `ci-dotnet.yml` (C#) | `main`, `master`, `develop`, `staging` | **none** — every PR runs it | `gameserver-dotnet` restores, builds, and its xUnit suite passes |
| `cd.yml` | never — `push` only, to `develop` / `staging` / `release-*` | n/a | deployment; **not** a PR gate |

Two deliberate choices:

- **No `paths:` filter on `pull_request`.** A path-filtered workflow that does
  not match never runs, and GitHub then reports the PR as having no checks —
  indistinguishable at a glance from a passing PR, and a permanent block if a
  required status check is ever added to branch protection. Every PR into a
  protected branch therefore runs the full suite, including docs-only PRs. A few
  minutes of hosted-runner time is cheaper than one silently ungated merge. The
  `push` triggers keep their filters.
- **`cd.yml` is not a PR gate and cannot become one.** It runs on the
  self-hosted runner and needs Docker on that machine; a paused daemon makes it
  fail with `[backup] ERROR: docker not available (tried docker, docker.exe)`.
  That is correct fail-fast behaviour for a deploy, but it must never be what
  stands between a PR and a merge. PR gating is GitHub-hosted only.

#### "no checks reported" has FOUR causes, and they look identical

The bug above was fixed, and the symptom was not retired with it. `gh pr checks
<n>` answering **`no checks reported on the ... branch`** is not one condition —
it is the shared symptom of at least four, every one of which reads as *nothing
is wrong*. All four were hit on a single day (2026-09-10), three of them on one
PR, and two of them *while fixing another one of them*.

| # | Cause | Tell | Fix |
|---|---|---|---|
| 1 | **The PR has conflicts.** GitHub cannot compute a merge commit, so it runs nothing | `gh pr view <n> --json mergeable,mergeStateStatus` → `mergeable: CONFLICTING`, `mergeStateStatus: DIRTY` | rebase; CI starts on push |
| 2 | **The base is not a listed branch.** A *stacked* PR — base is another feature branch — matches no `pull_request: branches:` entry | `gh pr view <n> --json baseRefName` is not one of `main`/`master`/`develop`/`staging` | merge the parent, then retarget — **and see 3** |
| 3 | **The base was changed after opening.** Retargeting fires `pull_request: edited`, which is not in the default activity types, so **fixing cause 2 does not start CI** | base is correct, checks still empty, no new run appears | `gh workflow run <workflow> --ref <branch>` on **both** workflows, or push any commit |
| 4 | **A `paths:` filter excluded the PR.** The original bug's shape | the workflow has a `paths:` filter on `pull_request` | none here by design — see the bullet above |

**`CONFLICTING` and `DIRTY` are two different fields, and the mistake is easy.**
`CONFLICTING` is a **`mergeable`** value; `mergeStateStatus` has no such value at
all. Checking `mergeStateStatus` for `CONFLICTING` therefore never matches, and
the reader concludes cause 1 does not apply to them:

```
$ gh api graphql -f query='{ __type(name:"MergeStateStatus"){enumValues{name}} }'
DIRTY UNKNOWN BLOCKED BEHIND UNSTABLE HAS_HOOKS CLEAN

$ gh api graphql -f query='{ __type(name:"MergeableState"){enumValues{name}} }'
MERGEABLE CONFLICTING UNKNOWN
```

And do **not** read `BLOCKED` as a problem: it is what a *healthy* PR shows while
its checks are pending or a review is outstanding. A PR blocked by cause 1 reads
`DIRTY`.

Two rules follow, and they are the point of this table:

- **Never read an empty check list as green.** "No checks" and "all checks
  passed" are rendered almost identically and mean opposite things. Confirm with
  `gh pr checks <n>` showing an actual count, not with the absence of red.
- **Verify the fix started a run, not merely that the cause is gone.** Cause 3
  exists entirely because someone fixed cause 2 and assumed CI would follow. The
  check is `gh run list --branch <branch>`, and a new run must appear.

`gh pr edit` is also a silent no-op on this repo — it fails on a deprecated
GraphQL `projectCards` field. Use the REST API instead:

```bash
gh api -X PATCH repos/<owner>/<repo>/pulls/<n> -f base=develop
```

#### `Publish AOT` verifies its prerequisites, it does not install them

The `Publish AOT` job in `ci-dotnet.yml` needs `clang` and the zlib development
headers to link the NativeAOT binary. It used to get them with an unconditional
`sudo apt-get update && sudo apt-get install -y clang zlib1g-dev`.

**Both are already on the `ubuntu-24.04` runner image**, so that step installed
nothing of substance — the image ships Clang 16/17/18 with an unversioned
`clang` alternative, and job logs show `zlib1g-dev is already the newest
version` with `0 upgraded, 1 newly installed` (the `clang` metapackage, 20.5 kB).
What it did do is contact the Ubuntu mirrors on every run. On 2026-08-19 that
`apt-get update` hung four times — twice for 15-25 minutes, against the job's
`timeout-minutes: 25` — and produced red Xs on PRs #169, #171 and #172 that had
nothing to do with the code under test.

The step is now a **probe**: `command -v clang` plus a `dpkg-query -s
zlib1g-dev` / `/usr/include/zlib.h` check. On the common path it does no network
I/O at all. It falls back to `apt-get` (3 attempts, backoff) only for what is
genuinely missing, and it exits 1 with an explicit `::error::` if a prerequisite
is still absent afterwards — a future image that drops Clang must fail here with
a clear message, not as an obscure link error inside `dotnet publish`. The step
carries `timeout-minutes: 5`, so a mirror hang costs five minutes instead of the
job's entire budget.

**What did not change:** every step after it. Per ADR-11 decision 4 a clean
NativeAOT publish does *not* imply a working binary — Arch allocates chunk
backing arrays through `System.Array.CreateInstance(Type, int)`, so an
un-hinted component publishes without warning and throws `NotSupportedException`
on the first archetype creation, i.e. the first player spawn. The job's
smoke-run therefore performs a **real join**, not a start-and-ping, and must
stay unconditional.

#### Known gap: wire-compat coverage

The Go gateway and the C# game server share a wire protocol
(`backend/shared/messages/` ⇄ `Shared.GameLogic`). Dropping the `paths:` filter
means a Go-side wire change now also runs the C# suite — but **a green
`ci-dotnet.yml` does not prove wire compatibility.** Those tests exercise C# in
isolation and never observe the Go encoder, so a mismatched field name or tag
passes both suites independently.

The only check that catches a real wire break is the cross-language E2E suite in
`backend/integration_test`, which needs both binaries running together. Today it
executes only inside `cd.yml` on push, so **a wire break is caught after merge,
at deploy time, not on the PR.** Closing this properly means running the
integration suite on GitHub-hosted runners as a PR gate, which needs the C#
gameserver published in-workflow. Not attempted here — it is a separate change
with its own failure modes.

## 7. Rollback

1. **Preferred — re-run the last good deploy.** Actions → CD → pick the previous
   successful run → *Re-run all jobs*. It re-deploys that commit's artifact
   (available for 14 days).
2. **Or dispatch an older ref.** Actions → CD → *Run workflow* → pick the branch/tag
   and the target environment.
3. **Fast local rollback (binaries only)** on the runner box:

   ```bash
   cd /opt/rpg-mmo/bin
   mv gateway.prev gateway && mv gameserver.prev gameserver
   /opt/rpg-mmo/scripts/deploy-local.sh restart
   ```

   The deploy job keeps one previous copy of each binary as `*.prev`. In
   containers mode the equivalent is re-tagging: every deploy also leaves
   `rpg-mmo/<svc>:<sha>` in the local image store, so
   `GATEWAY_IMAGE=rpg-mmo/gateway:<old-sha>` in `deploy/.env` followed by
   `docker compose --profile realtime --profile monitoring up -d` rolls back
   without a rebuild. That raw `docker compose` command fits only the
   CD-generated `.env` of a containers-mode deploy (the `rpg-tc` stack).

   **Do not use it on the manual stack** (`rpg-mmo-meta`, started with
   `stack.sh`). Plain `docker compose` loads only `docker-compose.yml` and
   `docker-compose.override.yml`, so it drops the TLS overlays that `stack.sh`
   adds when `TLS_DIR` is set, and it does not set `LOCAL_ADVERTISE_HOST`, so the
   map servers would advertise `127.0.0.1`. The drilled method (2026-12-10,
   4.5 s rollback, 4.3 s roll-forward): tag the image ID of the running
   containers `prev-<sha>` before the release (`docker tag "$(docker inspect -f
   '{{.Image}}' rpg-gateway)" rpg-mmo/gateway:prev-<sha>`, same for
   `rpg-gameserver`; never tag `rpg-mmo/*:dev`, because `cd.yml` rebuilds `:dev`
   for `rpg-tc` on the same VM and it can point at that build; the manual
   stack's image is lost on every CD run, not only on release), edit `GATEWAY_IMAGE` and `GAMESERVER_IMAGE` in `.env`
   (a command-line `GATEWAY_IMAGE=... ./stack.sh up` is silently overridden by
   `.env`, because the names are not in `STACK_OVERRIDABLE`), then
   `export STACK_ADVERTISE_HOST=<vm-public-ip>` and
   `./stack.sh up --no-build && ./stack.sh health`. Locally built images have
   no registry digest, and the containerd image store deletes an image once it
   loses its last tag. See `drills/2026-12-10-release-rollback.md` section 3.4
   and 4, and `backend/docs/RELEASE-RUNBOOK.md` section 3.
4. **Meta stack** — `docker compose` images are version-pinned via
   `NAKAMA_VERSION`; roll back by setting the environment variable to the old tag
   and re-running the deploy. Postgres/Redis volumes are untouched by deploys.

## 8. Moving to a VPS

**Nothing in the code, and nothing in these workflows.** A VPS is just another
self-hosted runner with its own GitHub Environment: bootstrap the box, create
the environment, push the branch.

The step-by-step is [`VPS-SETUP.md`](VPS-SETUP.md) — §1 bootstrap, §2
environment, §3 first deploy, §4 verification checklist, §5 moving an
environment between machines.

The one value that is *wrong* by default off-box is
`GAMESERVER_PUBLIC_ADDR`: it defaults to a listen-style `:9200`, which is handed
to clients verbatim and is not dialable by them. Set it to
`<public-host-or-ip>:<port>`.

---

## 9. Known limits / unverified

- GitHub Actions cannot be executed locally; `cd.yml` is syntax-validated only.
  The `resolve` → `deploy` label plumbing (`fromJSON`) and the Environment secret
  wiring need one real run per environment to confirm.
- The `deploy` job assumes `docker compose` v2 and a Linux runner.
- Host mode healthchecks the gateway with a TCP connect (it is a TCP listener)
  and the game server with `/healthz`, since its KCP/UDP game port cannot be
  TCP-probed. The gateway could move to `/healthz` too.
- Containers mode is verified on the dev runner. On a real VPS,
  `bootstrap-vps.sh` itself has only been exercised via `--dry-run` plus
  `bash -n` — the apt/runner/ufw paths need one real box to confirm.
- No blue/green or drain step — `deploy-local.sh restart` is a hard restart and
  drops in-flight realtime connections. Acceptable at Dev/Beta tier; revisit at
  Soft Launch (Agones handles this for game servers).
