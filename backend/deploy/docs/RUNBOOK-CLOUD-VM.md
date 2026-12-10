# Runbook — single-host cloud test stack on a fresh Ubuntu 24.04 VM

Start: a fresh Ubuntu 24.04 VM at any cloud provider, reachable over SSH.
Finish: the whole backend (Nakama, two PostgreSQL instances, Redis, gateway,
game server) running from `stack.sh`, verified, with a Unity client pointed at it.

This is a **test stack** on one host, run by hand (§1-§11). It is not the
CD-managed environment path (that is `VPS-SETUP.md` and `CICD.md`) and not the
k3s/Agones path (`K3S.md`). Everything below was read from the tree at the commit
that added this file; every command, script, flag and variable named here exists
there.

**Manual stack and CD stack are alternatives for the same VM.** §12 describes how
the `test-cloud` GitHub Environment deploys to this VM through `cd.yml` instead,
on a different port set, project name and directory. Pick one as the way the VM is
updated; do not run both at once on a small VM (the ports are disjoint, the RAM is
not).

Related docs (linked, not repeated): `RUNBOOK-local-dev.md` (the same stack on a
laptop), `VPS-SETUP.md` (CD-managed VPS), `DATABASE.md` (backup, restore,
migrations), `DISASTER-RECOVERY.md` (what breaks when a dependency dies, Redis
backup/restore), `CICD.md`, `../../docs/NETWORKING.md` (ports, UDP).

Conventions: `<angle-bracket>` values are placeholders you fill in. Secrets are
never written into this file or into the repo; each is generated on the VM.

---

## 0. VM sizing note

- **No player or CCU number is given here, on purpose.** The per-game-server player
  ceiling is unknown and blocked on a separate load-generator machine (ADR-7 in
  `../../docs/ARCHITECTURE-DECISIONS.md`; `../../docs/BENCHMARK.md`). Size the VM for
  "the stack starts and a few test clients join", not for a launch.
- The only spec the repo states is the floor in `VPS-SETUP.md` (Prerequisites):
  2 vCPU / 4 GB RAM for the dev-alpha tier on Ubuntu 22.04 or 24.04. The
  `stack.sh up` image build (a NativeAOT build, "slow on a cold cache" per
  `stack.sh`) has been timed once, on an m7i-flex.large (2 vCPU / 8 GiB): the first
  full `up` took **4 min 36 s** and was not killed for memory
  ([drill 2026-12-09](drills/2026-12-09-dr-drill.md)). It has not been timed on
  4 GB. If the build is killed, suspect memory first and pick the next VM size up.
- **x86_64 (amd64) or arm64 (aarch64) VM.** `stack.sh up` builds the images on the VM,
  and `docker/Dockerfile.gameserver-dotnet` selects the NativeAOT runtime identifier from
  the BuildKit `TARGETARCH` (`amd64` -> `linux-musl-x64`, `arm64` -> `linux-musl-arm64`),
  so the same `up` works on either architecture. `docker/Dockerfile.gateway` is a static
  Go build that follows the build platform. The workflow `.github/workflows/arm64-images.yml`
  builds the gateway and game server images natively on GitHub's `ubuntu-24.04-arm` runner
  and checks that `docker image inspect` reports `arm64` and that the binary in each image
  is an `ELF 64-bit LSB ... ARM aarch64` file; the evidence is in that job's summary
  ([`CICD.md`](CICD.md), "Building for arm64"). That proves the images **build** for arm64.
  It does not prove the whole stack runs on an arm64 VM: no arm64 VM has been brought up by
  this runbook, and the amd64 VM (the one the baseline in this runbook was measured on)
  remains the reference. Build on the VM itself (BuildKit, Docker 23+): an arm64 image built
  under QEMU on an amd64 host is slow and not representative. The Nakama plugin must be
  built on the same architecture as the Nakama runtime that loads it, which `stack.sh up`
  on the VM guarantees.
- Give the VM a **static public IPv4** (an Elastic/reserved IP). The address is baked
  into what the game server tells clients (§6), so a changing IP breaks every client.
- Disk: Docker images, build cache, two PostgreSQL volumes, Redis AOF and backups all
  live on the root disk. Do not size it at the provider minimum.

### Monitoring baseline (measured 2026-12-10, A7)

What the `monitoring` profile (LGTM, Alertmanager, exporters, Alloy) costs on this
VM, measured on the manual stack with and without it. **Decision: keep it on.** The
measured cost is about 0.47 GiB of RAM, far below the 1.5 GiB limit set for keeping it.

- **Commit and VM:** `eea53a7` (develop). x86_64, 2 vCPU, 7776 MiB RAM, 4 GiB swap
  (0 used throughout), 29 GB root disk. The manual stack (project `rpg-mmo-meta`,
  container prefix `rpg`) shares the VM with an unrelated `studio-hub-*` compose
  stack, which was left alone and is listed on its own row.
- **Method:** `free -m` and `docker stats --no-stream` for all containers, 3 samples
  14 s apart per state, same script for all four states. Averages below.
  *Idle:* no synthetic load. *Light load:* a loop of five probes every 0.2 s
  plus their own run time (Nakama `/healthcheck` over pinned TLS, gateway and game
  server `/healthz`, game server `/status`, `redis-cli ping`), started 10 s before
  the first sample. **Limit:** `players_online` was `0` in every sample, so no
  rendered client (A5/A6) and no bot was connected. This is a probe load, not
  gameplay, and says nothing about the game server tick or memory per player.
  The VM has no Go toolchain, so `./stack.sh check` could not be used as the load.

MiB, average of 3 samples (`MemUsage` of `docker stats`):

| Container | No monitoring, idle | No monitoring, load | Monitoring, idle | Monitoring, load |
|---|---|---|---|---|
| rpg-gameserver (map_01) | 109.1 | 112.4 | 115.4 | 120.7 |
| rpg-gameserver-map02 | 131.3 | 131.1 | 131.2 | 131.3 |
| rpg-gateway | 6.2 | 6.3 | 11.4 | 11.8 |
| rpg-nakama | 20.4 | 23.8 | 22.9 | 24.6 |
| rpg-postgres | 39.9 | 39.7 | 41.4 | 41.4 |
| rpg-postgres-game | 40.7 | 39.4 | 42.7 | 41.5 |
| rpg-redis | 4.6 | 5.7 | 5.3 | 5.4 |
| **Stack subtotal (7 containers)** | **352.2** | **358.4** | **370.3** | **376.7** |
| rpg-lgtm | - | - | 337.8 | 333.0 |
| rpg-alloy | - | - | 74.8 | 74.9 |
| rpg-node-exporter | - | - | 22.6 | 22.9 |
| rpg-alertmanager | - | - | 12.1 | 12.1 |
| rpg-redis-exporter | - | - | 8.7 | 8.4 |
| rpg-postgres-exporter-game | - | - | 8.1 | 7.7 |
| rpg-postgres-exporter-meta | - | - | 7.9 | 8.9 |
| rpg-docker-proxy | - | - | 4.8 | 4.8 |
| **Monitoring subtotal (8 containers)** | **0** | **0** | **476.8** | **472.7** |
| studio-hub-* (4 containers, not ours) | 227.0 | 227.0 | 231.7 | 231.5 |
| **Host used** (`free -m`) | 1475 | 1488 | 1951 | 1961 |
| **Host available** | 6300 | 6288 | 5824 | 5814 |
| Host buff/cache | 6430 | 6431 | 6060 | 5991 |

- **Delta, monitoring minus none:** host used **+476 MiB idle, +474 MiB under light
  load** (about 0.46 GiB), host available -476 / -474 MiB. That equals the eight
  monitoring containers (477 / 473 MiB). The seven existing containers read +18 MiB
  together in `docker stats` (gateway +5, game server map_01 +6 to +8): scrape and
  probe traffic, not visible in host `used`, which is a different accounting.
- **CPU:** `rpg-lgtm` 1.4 to 2.7 %, `rpg-alloy` about 0.15 %, every other
  monitoring container under 2 % (of one core) in the samples. Host load average
  0.36 after enabling it.
- **Disk (the larger cost on this VM):** the images add about **3.4 GB** (`grafana/otel-lgtm`
  2.51 GB, `grafana/alloy` 648 MB, the rest under 135 MB each); free space on `/`
  went from 9.7 GB to 6.4 GB. `rpg-lgtm`'s `/data` was 104 MB ten minutes after
  start and grows to the 7-day Loki retention. `docker system df` shows 9.2 GB of
  reclaimable build cache from the image builds: `docker builder prune` frees it
  if the disk gets tight (not run).
- **Ceiling, not measured:** the container limits in `docker-compose.yml` add up to
  2752 MiB (`lgtm` 2 GiB, `alloy` 256 MiB, `alertmanager` 128 MiB, five 64 MiB). At
  that cap the VM would still have about 3.5 GiB available, but the LGTM
  footprint after days of retention was not measured. Re-measure `rpg-lgtm` after
  24 h and after 7 days before treating 0.47 GiB as steady state.
- **Alerts and exposure after enabling:** all nine Prometheus targets are `up`
  (`gameserver`, `gameserver-container`, `gateway`, `gateway-container`, `nakama`,
  `node`, `postgres-game`, `postgres-meta`, `redis`), Grafana `/api/health` returns
  `database: ok` (12.2.1), Alertmanager `/-/healthy` returns 200 and starts with the
  Discord webhook unset (it logs `Discord webhook is empty; alerts remain in the UI`;
  alerts stay local). Grafana, Prometheus, Alertmanager, Loki and OTLP are bound to
  `127.0.0.1` (`GRAFANA_BIND=127.0.0.1` was set in `.env`, replacing the compose
  default `0.0.0.0`); reach Grafana with `ssh -L 3000:127.0.0.1:3000 ubuntu@<vm-ip>`.
- **`GatewayRedisUnreachable` fires falsely until `/readyz` is called once.**
  `gateway_redis_up` is only updated when the gateway's `/readyz` runs
  (`backend/gateway/cmd/gateway/main.go`, the `redis` readiness check is the
  sampler), and this compose stack has no probe that calls it. After a gateway
  restart the gauge reads `0`, and 2 minutes later the alert fires although Redis is
  fine. This happened here; `curl -s localhost:9102/readyz` set it to `1` and the
  alert cleared within a minute. The gauge then stays at its last value, so it also
  cannot show a later Redis outage until something probes `/readyz`. After starting
  or restarting the gateway on this stack, run that `curl` once. A permanent fix
  (a compose healthcheck or a periodic probe) is outside this section.

**Enable** (new containers only, nothing existing is recreated; run in
`~/rpg-mmo-server/backend/deploy`; the file list is what `stack.sh` builds for this
`.env`, which has `TLS_DIR` set: without `TLS_DIR` use only `-f docker-compose.yml
-f docker-compose.override.yml`):

```bash
cp -p .env ".env.bak-$(date +%Y%m%d)"
sed -i 's/^GRAFANA_BIND=.*/GRAFANA_BIND=127.0.0.1/' .env   # key exists in .env.example; add it if absent
DC="docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \
  -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env \
  --profile realtime --profile monitoring"
MON="lgtm alertmanager redis-exporter postgres-exporter-meta postgres-exporter-game node-exporter docker-socket-proxy alloy"
$DC up -d --no-recreate --dry-run $MON      # only the monitoring containers may show "Creating"
$DC up -d --no-recreate $MON                # first run pulls about 3.4 GB; took 71 s here
curl -s localhost:9102/readyz               # see the gateway_redis_up note above
```

`--no-recreate` is the guard: a container that already exists is left alone even if
its configuration changed. `GRAFANA_ADMIN_PASSWORD` must be a generated secret (§4
sets it). On this stack `ALERTMANAGER_DISCORD_WEBHOOK_URL` is unset, so alerts stay in
the Alertmanager UI at `127.0.0.1:9093`.

**Disable** (keeps the data volumes `lgtm-data`, `alertmanager-data`, `alloy-data`):

```bash
$DC stop $MON && $DC rm -f $MON
# to also free the disk: docker volume rm rpg-mmo-meta_lgtm-data rpg-mmo-meta_alertmanager-data rpg-mmo-meta_alloy-data
# and docker image rm grafana/otel-lgtm:0.11.15 grafana/alloy:v1.11.3
```

Run the disable commands before `./stack.sh down`: `stack.sh` names only the
`realtime` profile, and `down` leaving the monitoring containers on the project
network was not tested. `./stack.sh health` does not look at monitoring; a stack with
monitoring on or off reads the same five OK lines.

## 1. Provider firewall first

Create the security group / cloud firewall **before** the first `up`, from the table
in §5. It must exist at the provider, not only in `ufw`: see the warning in §5.

## 2. Docker Engine, git, Go

SSH in as a sudo-capable user, then install Docker Engine from Docker's official apt
repository (the Ubuntu-packaged `docker.io` is not what this runbook assumes):

```bash
sudo apt-get update
sudo apt-get install -y ca-certificates curl git openssl
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
sudo chmod a+r /etc/apt/keyrings/docker.asc
sudo tee /etc/apt/sources.list.d/docker.sources >/dev/null <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: $(. /etc/os-release && echo "${UBUNTU_CODENAME:-$VERSION_CODENAME}")
Components: stable
Signed-By: /etc/apt/keyrings/docker.asc
EOF
sudo apt-get update
sudo apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo usermod -aG docker "$USER"      # log out and back in for this to apply
docker compose version               # stack.sh calls `docker compose` (v2 plugin)
```

If Docker's instructions have moved on, Docker's own page for Ubuntu wins over this
block.

**Go (only for `stack.sh check`).** `stack.sh check` runs the smoke test with
`go run` on the VM (`../smoketest`). Install the Go version named on the `go` line of
`backend/smoketest/go.mod` (1.26 at this commit) from <https://go.dev/dl/> into
`/usr/local/go`; `stack.sh` looks there when `go` is not on `PATH`. Without Go,
`up` and `health` still work and `check` stops with a clear message.

**Backup restore tools (only if this VM will restore from the off-host bucket,
`DISASTER-RECOVERY.md` "Off-host backups").** `db/offsite-restore.sh` needs `age`,
the AWS CLI v2 and `sha256sum`. Neither the Ubuntu package nor any step above gives
you a working pair:

```bash
sudo apt-get install -y unzip
# age >= 1.3 is required for post-quantum identities (AGE-SECRET-KEY-PQ-1...).
# Ubuntu 24.04 apt ships 1.1.1, which fails with "unknown identity type". Use the release binary:
curl -fsSL https://github.com/FiloSottile/age/releases/download/v1.4.0/age-v1.4.0-linux-amd64.tar.gz | tar -xz
sudo install -m 0755 age/age age/age-keygen /usr/local/bin/
age --version                                   # 1.3 or newer
# AWS CLI v2:
curl -fsSL https://awscli.amazonaws.com/awscli-exe-linux-x86_64.zip -o awscliv2.zip
unzip -q awscliv2.zip && sudo ./aws/install
aws --version
```

The operator workstation that holds the identity needs `age` 1.3 or newer too. On
AWS, attach an instance role with get and list on the backup prefix instead of
storing a key on the VM.

**UDP socket buffers.** The game server asks for 4 MiB UDP buffers, and Linux caps
them at the host's `net.core.rmem_max`. `stack.sh` prints a WARNING when the cap is
below that. Set it now and keep it across reboots:

```bash
sudo tee /etc/sysctl.d/90-rpg-udp.conf >/dev/null <<'EOF'
net.core.rmem_max=8388608
net.core.wmem_max=8388608
EOF
sudo sysctl --system
```

(The values are the ones `stack.sh` itself suggests.)

## 3. Deploy key and clone

**The repository is public, so a clone over HTTPS needs no key:**

```bash
git clone --branch develop https://github.com/Cuvara/rpg-mmo-server.git ~/rpg-mmo-server
```

Use this for a recovery (`§14`) and do not block it on GitHub settings. The deploy
key below is only needed if the repository goes private (or you want the VM unable
to pull anything but this repository). Use a read-only deploy key so the VM can pull
and nothing else.

```bash
ssh-keygen -t ed25519 -N '' -C "rpg-cloud-vm-deploy" -f ~/.ssh/rpg_deploy
cat ~/.ssh/rpg_deploy.pub
```

In GitHub: repository `Cuvara/rpg-mmo-server` → Settings → Deploy keys → Add deploy
key. Paste the public key. **Leave "Allow write access" unchecked.** Then:

```bash
cat >> ~/.ssh/config <<'EOF'
Host github.com
  IdentityFile ~/.ssh/rpg_deploy
  IdentitiesOnly yes
EOF
chmod 600 ~/.ssh/config
git clone --branch <ref> git@github.com:Cuvara/rpg-mmo-server.git ~/rpg-mmo-server
cd ~/rpg-mmo-server/backend/deploy
git rev-parse --short HEAD      # write this down: it is the revision you run
```

`<ref>` is a branch or tag you chose on purpose (for example `develop`, or a release
tag). Pin to a tag or note the SHA for anything you want to reproduce.

All commands from here run in `~/rpg-mmo-server/backend/deploy`.

## 4. `.env` from `.env.example`, every secret generated

`stack.sh` loads `.env` from this directory. **If `.env` is missing, `stack.sh`
silently copies `.env.example` (dev defaults) and carries on.** So create `.env`
yourself, first, and edit it before any `stack.sh` call. `.env` is git-ignored; never
commit it, never paste it into a ticket or chat.

```bash
cp .env.example .env
chmod 600 .env

# set_env KEY VALUE — rewrites the existing KEY=... line in place.
# Values below are hex (openssl rand -hex), so they are safe inside sed and URLs.
set_env() { sed -i "s|^$1=.*|$1=$2|" .env; }

set_env POSTGRES_PASSWORD        "$(openssl rand -hex 24)"
set_env POSTGRES_GAME_PASSWORD   "$(openssl rand -hex 24)"
set_env REDIS_PASSWORD           "$(openssl rand -hex 24)"
set_env JWT_SECRET               "$(openssl rand -hex 32)"
set_env JOIN_TOKEN_SECRET        "$(openssl rand -hex 32)"
set_env NAKAMA_CONSOLE_PASSWORD  "$(openssl rand -hex 24)"
set_env NAKAMA_SERVER_KEY        "$(openssl rand -hex 32)"
set_env NAKAMA_HTTP_KEY          "$(openssl rand -hex 32)"
set_env TRANSPORT_KEY            "$(openssl rand -hex 32)"
set_env GRAFANA_ADMIN_PASSWORD   "$(openssl rand -hex 24)"

# The game-state app password lives in TWO keys. Generate once, write twice.
GAME_APP_PW="$(openssl rand -hex 24)"
set_env POSTGRES_GAME_APP_PASSWORD "$GAME_APP_PW"
set_env GAME_DB_URL "postgres://gamestate:${GAME_APP_PW}@localhost:5433/gamestate?sslmode=disable"
unset GAME_APP_PW
```

What each one is, and the traps:

| Key | Rule |
|-----|------|
| `POSTGRES_GAME_APP_PASSWORD` and `GAME_DB_URL` | **Change together.** The game server container builds its own DSN from `POSTGRES_GAME_APP_USER`/`POSTGRES_GAME_APP_PASSWORD` (`docker-compose.yml`, `GAME_DB_URL:` under the game server), and the one-shot `postgres-game-roles` service sets the `gamestate` role's password from the same value. `GAME_DB_URL` in `.env` is only read by tools on the host (`gameserver-dotnet --migrate-only`, the smoke test's `gamestate_*` checks), so a stale value there does not break `up` — it makes `check` SKIP or fail the database legs and sends a later `--migrate-only` run to a role with the wrong password. The user in the URL is the fixed role `gamestate`; the port is `POSTGRES_GAME_PORT` (5433). |
| `POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD` | PostgreSQL applies these **only when it initialises an empty data volume**. Set them before the first `up`. Changing them later in `.env` does not change the database; it just makes the containers' DSNs and `db/backup.sh` disagree with it. |
| `JWT_SECRET` | Shared by gateway and Nakama (Nakama also derives its session keys from it). |
| `JOIN_TOKEN_SECRET` | Signs join tokens (gateway) and is verified by the game server. **Must differ from `JWT_SECRET`.** `stack.sh up` runs the offline `check_secrets` and refuses an equal value; run it alone any time with `./stack.sh check-secrets`. |
| `NAKAMA_SERVER_KEY` | A *client* credential, so it cannot be secret: it is typed into every client (`-cuvara-nakama-key`, §7). Generate it anyway so you do not publish Nakama's well-known default. |
| `NAKAMA_HTTP_KEY` | Genuinely server-only: grants the reward and leaderboard RPCs. Never give it to a client. |
| `TRANSPORT_KEY` | Pre-shared key for the KCP/UDP datagrams (32-byte hex). Empty means plaintext datagrams and a startup WARN. A client with a different or missing key does not get a named error: its join **times out**. |
| `REDIS_PASSWORD` | Empty means no auth. Compose forwards it to gateway and game server and `stack.sh` reads it for its own probes. |
| `NAKAMA_CONSOLE_PASSWORD` | Console login (user `NAKAMA_CONSOLE_USER`). Port 7351 stays closed anyway (§5). |
| `GRAFANA_ADMIN_PASSWORD` | Only used by the `monitoring` profile, which `stack.sh up` does not start. Set it so the default is not left behind if someone starts it (§0 "Monitoring baseline" starts it by hand). |

Not secrets, leave alone: `NAKAMA_VERSION` (must match the pluginbuilder tag in
`nakama-plugin.Dockerfile`; bump both together), `POSTGRES_GAME_APP_USER` (fixed
role name `gamestate`, "do not change it" in `.env.example`), the port variables.
The `MINIO_*` keys are commented out because the `storage` profile is not part of
this stack. `ALLOCATOR` stays `none` (no Agones).

**Refuse to start with any default left.** Set `DEPLOY_ENVIRONMENT` in `.env` to a
non-dev name (for example the environment name, such as `staging` or `production`).
Then `stack.sh up` and `./stack.sh check-secrets` refuse the dev defaults and name the
variable and `openssl rand -hex 32`. Left unset, empty, `local` or `scratch`, the stack
counts as a dev stack and nothing is refused; `STACK_SECRETS_STRICT=1` forces the
strict check anywhere. Strict mode refuses:

- `NAKAMA_SERVER_KEY` empty or `defaultkey`
- `NAKAMA_HTTP_KEY` empty or `defaulthttpkey`
- `JWT_SECRET` empty or containing `dev-secret-change-me`
- `JOIN_TOKEN_SECRET` empty or containing `dev-join-secret-change-me`
- `POSTGRES_GAME_APP_PASSWORD` empty or `localdev-app`

An empty `TRANSPORT_KEY` only warns (the client needs the same key;
`GAMESERVER_SEALED=require` gives confidentiality without it). The guard does not cover
`POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`,
`GRAFANA_ADMIN_PASSWORD` or `REDIS_PASSWORD`, so also check yourself. The pattern matches only active `KEY=value`
lines whose value is exactly a published dev default, so comments that quote a default
(they stay in `.env.example`) and the commented-out `MINIO_*` lines never match. It
prints no secret you generated:

```bash
grep -nE '^(POSTGRES_PASSWORD=localdev|POSTGRES_GAME_PASSWORD=localdev|POSTGRES_GAME_APP_PASSWORD=localdev-app|JWT_SECRET=dev-secret-change-me|JOIN_TOKEN_SECRET=dev-join-secret-change-me|NAKAMA_CONSOLE_PASSWORD=password|NAKAMA_SERVER_KEY=defaultkey|NAKAMA_HTTP_KEY=defaulthttpkey|GRAFANA_ADMIN_PASSWORD=localdev)$|^GAME_DB_URL=[^ ]*:localdev-app@' .env \
  && echo "DEFAULTS LEFT IN .env — fix before up" || echo "no dev defaults found"
grep -nE '^(REDIS_PASSWORD|TRANSPORT_KEY)=$' .env \
  && echo "EMPTY SECRET — fix before up" || echo "no empty secrets"
./stack.sh check-secrets     # offline: JOIN_TOKEN_SECRET distinct from JWT_SECRET; with a non-dev DEPLOY_ENVIRONMENT also refuses the dev defaults listed above
```

`GAMESERVER_SEALED` is pinned `off` in compose (the encrypted-session mode needs a
client launched with `-cuvara-sealed 1`). Leave it for the first bring-up; §13 turns
it on together with TLS.

**Plaintext hops.** Gateway TLS (`GATEWAY_TLS_CERT`/`_KEY`) and Nakama TLS
(`NAKAMA_TLS_CERT`/`_KEY`) are empty, so the client's auth token and Nakama session
travel in the clear (explained in `.env.example`, ADR-23 and ADR-24). That is
acceptable for a short-lived test stack with throw-away accounts and not for
anything else. Bring the stack up plaintext first (§6, §7), then switch the three
hops on with §13.

## 5. Ports and firewall

### What compose actually publishes

`docker compose` merges `docker-compose.override.yml` into `docker-compose.yml`
whenever no `-f` is given, and `stack.sh` gives none for the default stack, so **both
files apply**. Lists under `ports:` are *added together*, not replaced. With the
values in `.env.example` the merged config (checked with `docker compose --env-file
.env --profile realtime config`) publishes **both** the base ports and the override
ports for the gateway and the map_01 game server, all on `0.0.0.0` (neither file
sets a host IP for these):

| Host port | Proto | Service | From `docker-compose.yml` (base) | From `docker-compose.override.yml` | Open to clients? |
|-----------|-------|---------|----------------------------------|-------------------------------------|------------------|
| **8000** | TCP | gateway (auth + redirect) | — | `8000:8000` | **Yes.** This is the port the client dials. |
| 8100 | TCP | gateway (same container port 8000) | `${GATEWAY_CONTAINER_PORT:-8100}:8000` (`.env.example` sets 8100) | — | No. Duplicate of 8000; close it. |
| **7350** | TCP | Nakama HTTP API + realtime socket | `${NAKAMA_HTTP_PORT:-7350}:7350` | — | **Yes.** |
| **9000** | **UDP** | game server map_01 (KCP) | — | `9000:9000/udp` | **Yes, UDP.** This is the address the game server advertises (§6). |
| 9200 | UDP | game server map_01 (same container port 9000) | `${GAMESERVER_CONTAINER_PORT:-9200}:9000/udp` (`.env.example` sets 9200) | — | No. Not advertised; close it. |
| 9002 | UDP | game server map_02 (KCP) | — (service exists only in the override) | `9002:9000/udp` | Only if testers must enter `map_02`. |
| **9101** | TCP | game server map_01 metrics, `/healthz`, `/status`, **`/content`** | `${GAMESERVER_METRICS_PORT:-9101}:9101` | `9101:9101` | **Yes** for the stock client: it fetches game content from here (§7). Anything it exposes is unauthenticated; accept that or put it behind a proxy. |
| 9103 | TCP | game server map_02 metrics | — | `9103:9101` | No. |
| 9102 | TCP | gateway metrics, `/healthz` | `${GATEWAY_METRICS_PORT:-9102}:9102` | `9102:9102` | No. |
| 7349 | TCP | Nakama gRPC | `${NAKAMA_GRPC_PORT:-7349}:7349` | — | No. |
| 7351 | TCP | Nakama console | `${NAKAMA_CONSOLE_PORT:-7351}:7351` | — | No. |
| 9100 | TCP | Nakama Prometheus metrics | `${NAKAMA_METRICS_PORT:-9100}:9100` | — | No. |
| 5432 | TCP | PostgreSQL meta | `${POSTGRES_PORT:-5432}:5432` | — | No. |
| 5433 | TCP | PostgreSQL game state | `${POSTGRES_GAME_PORT:-5433}:5432` | — | No. |
| 6379 | TCP | Redis | `${REDIS_PORT:-6379}:6379` | — | No. |

Where base and override differ, in one line: **the base file only publishes the
"offset" ports 8100 and 9200/udp (the `.env.example` defaults, there so containers
can sit beside host-run processes); the override adds the canonical 8000 and
9000/udp, and also the map_02 server (9002/udp, 9103).** If you edit
`GATEWAY_CONTAINER_PORT` or `GAMESERVER_CONTAINER_PORT` in `.env` the base ports move
with it; the override ports are literals and do not.

The banner `stack.sh up` prints ("gateway tcp localhost:8100", "game server udp
localhost:9200") reads the *base* variables, so on this stack it names the offset
ports. The ports clients use are **8000/tcp and 9000/udp**. Trust this table, not the
banner.

The monitoring (3000, 3100, 4317, 4318, 9090, 9093) and storage (9400, 9401) profiles are not
started by `stack.sh up` and are not in the table. Monitoring is enabled by hand on this
VM and bound to loopback only: §0 "Monitoring baseline" has the command, so none of those
ports needs a security-group rule.

### The security group (inbound)

| Port | Proto | Source | Why |
|------|-------|--------|-----|
| 22 | TCP | **operator IP `/32` only** | SSH |
| 8000 | TCP | testers' addresses (or `0.0.0.0/0` for an open test) | gateway |
| 7350 | TCP | same | Nakama |
| 9000 | **UDP** | same | gameplay (KCP) |
| 9101 | TCP | same | game content / status for the stock client |
| 9002 | **UDP** | same, optional | map_02 |

Everything else inbound stays **closed**: 8100, 9200/udp, 9102, 9103, 7349, 7351,
9100, 5432, 5433, 6379. Outbound: leave open (image pulls, apt, git).

> **Warning: `ufw` does not reliably protect published Docker ports.** Docker
> programs its own iptables NAT and FORWARD rules for published ports, and traffic
> to them does not pass through the `ufw` INPUT rules, so `ufw deny 5432` does not
> close a published 5432. This runbook did not test that on a VM; it is documented
> Docker behaviour (`VPS-SETUP.md` makes the related point that a provider firewall
> sits in front of `ufw`), and the reason the **provider's security group is the
> control** here. PostgreSQL, Redis and the Nakama
> console are published on `0.0.0.0` by this compose file; the only thing between
> them and the internet is the security group. Check it from outside the VM after
> `up` (§6).

A UDP rule alone is not enough for the game port: the gateway port is TCP and the
game port is UDP-only (no TCP fallback, ADR-32). A rule that opens `9000/tcp` instead
of `9000/udp` leaves every join timing out.

## 6. Bring the stack up, health, check

Tell the stack which address clients must dial for the game server. The override pins
`GAMESERVER_PUBLIC_ADDR` to `${LOCAL_ADVERTISE_HOST:-127.0.0.1}:9000` for map_01 (and
`:9002` for map_02), and `stack.sh` sets `LOCAL_ADVERTISE_HOST` from
`STACK_ADVERTISE_HOST`. A `GAMESERVER_PUBLIC_ADDR` line in `.env` does **not** win
over the override. Without this, clients are told `127.0.0.1:9000`, log in fine
(gateway is TCP) and then time out on the UDP join.

```bash
export STACK_ADVERTISE_HOST=<vm-public-ip>     # the static public IPv4, not the private address
./stack.sh up
```

Use the public address even on clouds where the VM only sees a private one on its
interface (the provider NATs it); the client needs the public one. Export it in every
shell that runs `stack.sh` (a later `./stack.sh up` without it re-creates the game
server advertising loopback) — putting `export STACK_ADVERTISE_HOST=...` in `~/.profile`
is the simple way.

`up` does, in order (all from `stack.sh`): `check_secrets`; build
`modules/nakama.so` when missing or older than its Go sources; `docker build` the
gateway and the game server images (tags `rpg-mmo/gateway:dev`,
`rpg-mmo/gameserver-dotnet:dev`; `STACK_GIT_REVISION=<sha>` stamps them); `docker
compose --profile realtime up -d`; wait up to 60 s for the game server to register in
Redis. The first run is the slow one.

```bash
./stack.sh health        # nakama / gateway / game server / redis / registry: OK or FAIL, exit 1 on any FAIL
./stack.sh ps            # container status
./stack.sh check         # smoke test: Nakama device auth -> gateway -> game server join -> input/snapshot -> disconnect
```

`check` needs Go (§2). Extra smoke-test flags go in `SMOKE_FLAGS`, for example
`SMOKE_FLAGS='-skip-db' ./stack.sh check` skips the database legs. All five
`health` lines must read `OK`; `check` must exit 0. A failing line is
the finding: do not hand the stack to testers until both pass. Logs:
`./stack.sh logs` (gateway + game server, follows).

**Confirm what clients are told to dial** (must be `<vm-public-ip>:9000`):

```bash
set -a; . ./.env; set +a
docker exec rpg-redis redis-cli -a "$REDIS_PASSWORD" --no-auth-warning HGETALL servers:id:gs-dotnet-map_01
```

(Container names use the prefix `rpg` unless `COMPOSE_NAME_PREFIX` is set; the
`addr` field must be reachable from a client, not just from the VM.)

**Check the firewall from outside the VM** (from the operator's machine):

```bash
nc -vz <vm-public-ip> 8000                 # open
curl -fsS http://<vm-public-ip>:7350/healthcheck && echo ok   # open
curl -fsS http://<vm-public-ip>:9101/healthz && echo ok       # open
nc -vz -w 3 <vm-public-ip> 5432            # must FAIL (timeout / refused)
nc -vz -w 3 <vm-public-ip> 6379            # must FAIL
nc -vz -w 3 <vm-public-ip> 7351            # must FAIL
```

UDP cannot be proven with `nc`: it reports success for UDP whether or not anything
listens. The proof of 9000/udp is a real client join (§7), or the smoke test run from a
second machine with network access to the VM.

## 7. Launch a Unity client against the stack

Flags and the environment variables behind them were read in
`IndieRPGMMOAdventure/Assets/Scripts/Session/BackendCommandLine.cs` (resolution order:
command line, then `CUVARA_*` environment, then the `backend.env` file in
`Application.persistentDataPath`, then the defaults the caller passes; the defaults
for the MainScene player come from `Assets/Scripts/DI/GameLifetimeScope.cs`).

| Flag | Environment variable | Default | Set it to |
|------|----------------------|---------|-----------|
| `-cuvara-gateway-host` | `CUVARA_GATEWAY_HOST` | `127.0.0.1` | `<vm-public-ip>` |
| `-cuvara-gateway-port` | `CUVARA_GATEWAY_PORT` | `8000` | `8000` |
| `-cuvara-nakama-host` | `CUVARA_NAKAMA_HOST` | `127.0.0.1` | `<vm-public-ip>` |
| `-cuvara-nakama-port` | `CUVARA_NAKAMA_PORT` | `7350` | `7350` |
| `-cuvara-nakama-key` | `CUVARA_NAKAMA_SERVER_KEY` | `defaultkey` | the `NAKAMA_SERVER_KEY` value from the VM's `.env` |
| `-cuvara-transport-key` | `CUVARA_TRANSPORT_KEY` | none (plaintext) | the `TRANSPORT_KEY` value (64 hex characters) |
| `-cuvara-status-url` | `CUVARA_STATUS_URL` | `http://127.0.0.1:9101/status` | `http://<vm-public-ip>:9101/status` |
| `-cuvara-nakama-scheme` | `CUVARA_NAKAMA_SCHEME` | `http` | `http` while Nakama TLS is off; `https` after §13 |
| `-cuvara-map` | `CUVARA_MAP_ID` | `map_01` | `map_02` to enter the second map |

`-cuvara-status-url` matters: the game content origin is derived from it (or from
`-cuvara-content-url` / `CUVARA_CONTENT_URL` when given), and `GameplayPanelDriver`
resolves its content from there. Left at the default, a remote client asks its own
machine for content.

```text
<player executable> -cuvara-gateway-host <vm-public-ip> -cuvara-gateway-port 8000 \
  -cuvara-nakama-host <vm-public-ip> -cuvara-nakama-port 7350 -cuvara-nakama-key <NAKAMA_SERVER_KEY> \
  -cuvara-transport-key <TRANSPORT_KEY> -cuvara-status-url http://<vm-public-ip>:9101/status
```

On Android (no command line, no settable environment) put the same `CUVARA_*` names,
one `KEY=VALUE` per line, in `backend.env` inside the app's persistent data path;
`adb push backend.env /sdcard/Android/data/<package>/files/backend.env`.

A client whose `-cuvara-transport-key` differs from the server's, or is missing
while the server has one, logs in and then times out at the join. Wrong host, wrong
UDP rule and wrong key all look the same from the client; check them in that order.

## 8. Backups

`db/backup.sh` dumps both PostgreSQL instances with `pg_dump -Fc` through `docker
exec`, so no psql client and no password is needed. Its defaults match the stack
(`POSTGRES_USER`/`POSTGRES_DB` `nakama`, `POSTGRES_GAME_USER` `game`,
`POSTGRES_GAME_DB` `gamestate`, containers `rpg-postgres` and `rpg-postgres-game`);
set those variables in the environment only if you changed them in `.env`. Full detail: `DATABASE.md` §2–3.

```bash
mkdir -p ~/backups
db/backup.sh --dir ~/backups --keep 7          # both DBs
db/backup.sh --db gamestate --dir ~/backups    # one
set -a; . ./.env; set +a                       # redis-backup.sh reads REDIS_PASSWORD
db/redis-backup.sh --dir ~/backups/redis       # Redis is a system of record (ADR-4)
```

The default destination is `/var/backups/rpg-mmo` (`BACKUP_DIR`), which needs root to
create; the commands above use a home directory instead. Each dump is verified with
`pg_restore --list` before it is renamed into place. To run daily:

```cron
17 3 * * * cd /home/<user>/rpg-mmo-server/backend/deploy && db/backup.sh --dir /home/<user>/backups --skip-missing >> /home/<user>/rpg-backup.log 2>&1
```

Backups on the same disk are not backups for a disk or VM loss: copy the directory
off the VM (`scp`/`rsync` to the operator machine, or provider object storage).
The encrypted off-host copy and its restore are in `DISASTER-RECOVERY.md`
("Off-host backups"); restoring onto a new VM is §14.

**Rehearse a restore once, into a scratch database**, never first over live data:

```bash
db/restore.sh --file ~/backups/gamestate/<file>.dump --db gamestate --target gamestate_scratch --yes
```

`db/restore.sh --file <dump> --db <meta|gamestate> --yes` without `--target` restores
**over the live database** and is destructive. What to do when a database or Redis is
lost: `DISASTER-RECOVERY.md` and `DATABASE.md` §4.

## 9. Upgrade

```bash
cd ~/rpg-mmo-server/backend/deploy
db/backup.sh --dir ~/backups                                # always first
git fetch origin && git status -sb                          # the tree must be clean
git checkout <new-ref> && git pull --ff-only                # on a branch; `git checkout <tag>` for a tag
git diff --stat <old-sha> HEAD -- .env.example              # new or renamed keys?
export STACK_ADVERTISE_HOST=<vm-public-ip>
./stack.sh up
./stack.sh health && ./stack.sh check
```

- Diff `.env.example` against your `.env` before `up` and add any new key by hand.
  Never copy `.env.example` over `.env`.
- `up` rebuilds both images and, when a Go source changed, the Nakama plugin. The game server applies pending numbered game-state
  migrations at boot (`DATABASE.md` §1), which is why the backup is first. `--no-build`
  skips the image builds when you only changed `.env`.
- Rollback: `git checkout <old-sha>`, `./stack.sh up`. Schema migrations are
  forward-only; if a migration ran and the old build cannot cope, restore the pre-upgrade
  dump (`DATABASE.md` §3, `DISASTER-RECOVERY.md`).
- A changed `NAKAMA_VERSION` must change in `nakama-plugin.Dockerfile` in the same
  commit (Go plugins are ABI-locked to the server).

## 10. Teardown

```bash
./stack.sh down            # stops and removes the containers, KEEPS the data volumes
./stack.sh down --wipe     # also deletes the volumes: both PostgreSQL databases and Redis are GONE
```

`--wipe` is irreversible. Take a backup first (§8) unless the stack is truly
disposable. To retire the VM: run `down --wipe`, delete the deploy key in GitHub
(Settings → Deploy keys), remove `~/.ssh/rpg_deploy*`, then delete the VM, its static
IP and its security group at the provider. Docker images and build cache stay on the
disk until the VM goes; `docker system prune -a` reclaims them and, without
`--volumes`, leaves volumes alone.

## 11. Troubleshooting (this stack only)

| Symptom | Cause | Check |
|---------|-------|-------|
| Login works, join times out | Game server advertises loopback or a private IP, or UDP 9000 closed, or `TRANSPORT_KEY` mismatch | `HGETALL servers:id:gs-dotnet-map_01` (§6), security group rule is **UDP**, client key |
| `health` `registry FAIL` | Game server did not register in Redis | `./stack.sh logs`; wrong `REDIS_PASSWORD`; JOIN secret missing |
| `up` exits at `check_secrets` | Either `JOIN_TOKEN_SECRET` is empty or shares a key with `JWT_SECRET`, or `DEPLOY_ENVIRONMENT` is a non-dev name (or `STACK_SECRETS_STRICT=1`) and a refused dev default is left in `.env` | `./stack.sh check-secrets`. For the second cause the ERROR line names the variable: set it to a new value from `openssl rand -hex 32` (§4 lists what is refused) |
| `check` says `go` not found | Go not installed on the VM | §2 |
| `check` database legs SKIP | `GAME_DB_URL` unset or stale | §4 |
| Game server cannot reach PostgreSQL after a password edit | Only `POSTGRES_GAME_PASSWORD` (and `POSTGRES_PASSWORD`) are init-only. `POSTGRES_GAME_APP_PASSWORD` is reapplied by the one-shot `postgres-game-roles` service (`ALTER ROLE gamestate PASSWORD`, `db/provision-default-role.sh`) on every `up`, so a failure means that service failed, or `POSTGRES_GAME_PASSWORD` was edited so it cannot log in as the admin user | `docker compose ps -a postgres-game-roles` and `docker compose logs postgres-game-roles` for its exit status; restore the old `POSTGRES_GAME_PASSWORD`, then re-run `./stack.sh up`; see `DATABASE.md` |
| WARNING `net.core.rmem_max=...` in `up` output | UDP buffer cap | §2 |
| Build killed during `up` | Out of memory on the VM | §0 |

For gameplay-network failures beyond this list: `../../docs/NETWORKING.md`
(troubleshooting table).

## 12. CD to this VM

The `test-cloud` GitHub Environment deploys `develop` to this VM through
`.github/workflows/cd.yml`: a self-hosted runner on the VM runs the same
`db-migrate` / `deploy` / `post-deploy-smoke` jobs the other environments use.
Why a runner and not SSH, the guard and the variable semantics are in
`CICD.md`, section "test-cloud: CD to the cloud test VM". This section is the
owner's checklist.

**Not verified on a VM.** The workflow logic and the `test-cloud` registry row are
covered by offline tests (`tests/test_cd_deploy.py`). No step below has been run on
a real VM by the author of this section; expect to fix small things on the first
run, and treat the first run as the test.

The CD stack differs from the manual stack of §1-§11:

| | Manual stack (§1-§11) | CD stack (`test-cloud`) |
|---|---|---|
| Updated by | `git pull` + `./stack.sh up` | `cd.yml` on the runner |
| Directory | `~/rpg-mmo-server/backend/deploy` | `/opt/rpg-mmo-test-cloud` |
| Compose project / container prefix | `rpg-mmo-meta` / `rpg` | `rpg-mmo-test-cloud` / `rpg-tc` |
| Client ports | 8000/tcp, 7350/tcp, 9000/udp, 9101/tcp | 8030/tcp, 7380/tcp, 9230/udp, 9131/tcp |
| Secrets | `.env` on the VM (§4) | GitHub Environment secrets; `deploy/.env` is rewritten by every deploy |

### Owner steps

Do them in this order. Steps 1-3 happen on the VM, 4-6 and 8 in GitHub, 7 at the
provider.

1. **Free the VM from the manual stack (or accept the RAM cost).** To retire it:
   `./stack.sh down` in `~/rpg-mmo-server/backend/deploy` (keeps volumes; add
   `--wipe` only after a backup, §8, §10). Keeping it running is allowed because
   the ports, project name and container names are disjoint, but the NativeAOT
   image build in step 9 needs the memory (§0).
2. **Create the runner user and the deploy directory.**

   ```bash
   sudo useradd --create-home --shell /bin/bash gha-runner
   sudo usermod -aG docker gha-runner
   sudo install -d -o gha-runner -g gha-runner -m 0755 /opt/rpg-mmo-test-cloud
   ```

   `gha-runner` is **not** a sudoer. Membership of the `docker` group is
   root-equivalent on this host (anything that runs as `gha-runner` can start a
   privileged container); that is accepted because the VM is single purpose.
   Docker Engine and the UDP buffer sysctl from §2 must already be in place. The
   runner also needs `curl`, `git`, `openssl` and `nc` (see `CICD.md` §4 for what
   the pipeline expects of a runner).
3. **Register the runner.** In GitHub: repository `Cuvara/rpg-mmo-server` →
   Settings → Actions → Runners → New self-hosted runner → Linux x64. Follow the
   download and checksum commands GitHub shows (the version changes). Run them as
   `gha-runner`, in `/home/gha-runner/actions-runner`. Configure it with the
   one-time token from that page (it expires in one hour):

   ```bash
   ./config.sh --url https://github.com/Cuvara/rpg-mmo-server --token <one-time-token> \
     --labels test-cloud --name <vm-name> --unattended
   ```

   `config.sh` adds the `self-hosted` label itself; the runner must end up with
   exactly `self-hosted` and `test-cloud`, which are the labels `resolve` emits.
   Then install it as a service (the two commands need sudo; the service runs as
   `gha-runner`):

   ```bash
   sudo ./svc.sh install gha-runner
   sudo ./svc.sh start
   sudo ./svc.sh status
   ```

   Put the runner in a runner group limited to this repository (Settings →
   Actions → Runner groups), and where the plan allows, to the `cd.yml` workflow.
   Check Settings → Actions → General: keep "Require approval for all outside
   collaborators" for fork pull request workflows. The repository is public and a
   self-hosted runner can be made to run code from a fork pull request; `cd.yml`
   has no `pull_request` trigger and no other workflow uses the `test-cloud`
   label, which is what limits the exposure.
4. **Create the GitHub Environment `test-cloud`** (Settings → Environments → New
   environment). **Required:** add a deployment branch policy that allows
   `develop` only, and enable it **before** step 8 sets `TEST_CLOUD_ENABLED=true`.
   Required reviewers are recommended. The runner in step 3 is persistent (a weaker
   posture than the JIT runners in `RUNNER.md`): without the branch policy, anyone
   with write access could dispatch `cd.yml` from a branch with a modified
   workflow and run code on this VM (docker group = root; `deploy/.env` holds every
   secret). This risk is accepted only because the VM is a disposable test host
   with no production data or credentials. The auto-deploy job dispatches with
   `--ref develop`, so the branch policy does not block it.
5. **Set the Environment variables** (Environment → Variables). Values come from the
   `test-cloud` row of `backend/deploy/environments.tsv`; the isolation preflight
   fails the deploy if they disagree with that row.

   | Variable | Value |
   |---|---|
   | `RPG_DEPLOY_DIR` | `/opt/rpg-mmo-test-cloud` |
   | `COMPOSE_PROJECT_NAME` | `rpg-mmo-test-cloud` |
   | `COMPOSE_NAME_PREFIX` | `rpg-tc` |
   | `DEPLOY_MODE` | `containers` |
   | `GATEWAY_CONTAINER_PORT` | `8030` |
   | `GATEWAY_METRICS_PORT` | `9132` |
   | `GAMESERVER_CONTAINER_PORT` | `9230` |
   | `GAMESERVER_METRICS_PORT` | `9131` |
   | `GAMESERVER_PUBLIC_ADDR` | `<elastic-ip>:9230` |
   | `POSTGRES_PORT` / `POSTGRES_GAME_PORT` | `5462` / `5463` |
   | `REDIS_PORT` | `6409` |
   | `NAKAMA_GRPC_PORT` / `NAKAMA_HTTP_PORT` / `NAKAMA_CONSOLE_PORT` / `NAKAMA_METRICS_PORT` | `7379` / `7380` / `7381` / `9130` |
   | `GRAFANA_PORT` / `PROMETHEUS_PORT` | `3004` / `9093` |
   | `OTLP_GRPC_PORT` / `OTLP_HTTP_PORT` | `4347` / `4348` |
   | `GAME_DB_URL` | `postgres://gamestate:localdev-app@localhost:5463/gamestate?sslmode=disable` |
   | `GRAFANA_BIND` | `127.0.0.1` |

   - `LOKI_PORT` is optional: `cd.yml` defaults it to `3130` for this environment.
   - Leave `GATEWAY_ADDR` and `GAMESERVER_ADDR` unset. They are the in-container
     listen addresses (`:8000`, `:9000`); with `*_CONTAINER_PORT` set explicitly
     the published ports do not depend on them. Leave `REDIS_ADDR` unset too:
     containers reach Redis by service name.
   - `GAMESERVER_PUBLIC_ADDR` is handed to clients verbatim, so it must be the
     Elastic IP (§0) and the **published** UDP port, `9230`. The deploy fails
     without it on this environment.
   - `GAME_DB_URL` carries the default `gamestate` password `localdev-app` because
     `cd.yml` does not yet write `POSTGRES_GAME_APP_PASSWORD` into `deploy/.env`
     (`VPS-SETUP.md` §2 records this gap). Keep `5463` closed at the provider
     (step 7); that is what protects it.
6. **Set the Environment secrets** (Environment → Secrets). Generate each on your
   own machine with `openssl rand -hex 32` and paste it into GitHub; do not write
   them in a file in the repo.

   | Secret | Rule |
   |---|---|
   | `JWT_SECRET`, `JOIN_TOKEN_SECRET` | Required; **must differ** |
   | `POSTGRES_PASSWORD` | Required |
   | `NAKAMA_CONSOLE_PASSWORD` | Required |
   | `GRAFANA_ADMIN_PASSWORD` | Required while monitoring is on (it is, by default) |
   | `REDIS_PASSWORD` | Recommended |
   | `NAKAMA_SERVER_KEY` | Recommended; it is typed into every client, so it cannot be secret (§4) |
   | `NAKAMA_HTTP_KEY` | Recommended; server-only |
   | `TRANSPORT_KEY` | Optional; if set, give the same key to clients (§7) |
   | `ALERTMANAGER_DISCORD_WEBHOOK_URL` | Optional; empty only prints a warning |

7. **Security group (inbound) for the CD stack.** Replace the §5 table with:

   | Port | Proto | Source | Why |
   |------|-------|--------|-----|
   | 22 | TCP | operator IP `/32` only | SSH |
   | 8030 | TCP | testers' addresses | gateway |
   | 7380 | TCP | same | Nakama |
   | 9230 | **UDP** | same, **and the VM's own Elastic IP `/32`** | gameplay (KCP) |
   | 9131 | TCP | same | game content / status for the stock client |

   Nothing else inbound: in particular `5462`, `5463`, `6409`, `7379`, `7381`,
   `9130`, `9132`, `3004` and `9093` stay closed. (Grafana is on loopback through
   `GRAFANA_BIND`.) The runner needs no inbound rule: it connects outbound only.
   The Elastic IP rule is needed because the post-deploy smoke test runs **on the
   VM** and dials `GAMESERVER_PUBLIC_ADDR`, the Elastic IP; those UDP packets leave
   through the internet gateway and come back, and without the rule the smoke join
   times out. `ufw` does not protect published Docker ports (§5): the provider
   security group is the control.
8. **Turn the path on (repository variables).** Settings → Secrets and variables →
   Actions → Variables → Repository variables (not the Environment):
   - `TEST_CLOUD_ENABLED` = `true`. Until it is exactly `true`, every `test-cloud`
     run is skipped with a notice and stays green.
   - Optional `TEST_CLOUD_AUTO_DEPLOY` = `true`: after every green `develop` deploy,
     CD dispatches a `test-cloud` deploy of develop's HEAD.
9. **First run (a human decision).**

   ```bash
   gh workflow run cd.yml --repo Cuvara/rpg-mmo-server --ref develop -f environment=test-cloud
   gh run watch --repo Cuvara/rpg-mmo-server
   ```

   The image build on the VM is the slow part (§0). When the run is green, point a
   client at `<elastic-ip>:8030` (gateway) and `<elastic-ip>:7380` (Nakama), and
   `http://<elastic-ip>:9131/status` for content (§7, with those ports in place of
   8000, 7350 and 9101).

### Switching it off, and removing the runner

- **Stop deploys:** set `TEST_CLOUD_ENABLED` to anything but `true` (or delete it).
  Runs skip with a notice; the stack on the VM keeps running.
- **Stop the stack:** in `/opt/rpg-mmo-test-cloud/deploy`, as `gha-runner`,
  `docker compose --env-file .env -p rpg-mmo-test-cloud down` (add `-v` only if the
  data is disposable; it deletes both PostgreSQL volumes and Redis).
- **Remove the runner:** `sudo ./svc.sh stop && sudo ./svc.sh uninstall`, then
  `./config.sh remove --token <removal-token>` (the token is on the runner's page
  in GitHub), then delete the runner in GitHub if it is still listed.

### Troubleshooting (CD stack)

| Symptom | Cause | Check |
|---|---|---|
| Run is green but nothing deployed | `TEST_CLOUD_ENABLED` is not exactly `true` | The `resolve` job notice and the run summary |
| `deploy` job waits for a runner | Runner offline, or labels are not `self-hosted` + `test-cloud` | Settings → Actions → Runners; `sudo ./svc.sh status` |
| Deploy fails in "Isolation preflight" | A variable disagrees with the `test-cloud` row of `environments.tsv`, or the manual stack holds a port | The `::error::` names the value; `docker ps` on the VM |
| Deploy fails: `GAMESERVER_PUBLIC_ADDR is not set` | Step 5 skipped it | Environment variables |
| Smoke fails at the game server join | Missing Elastic IP source rule for `9230/udp`, wrong `GAMESERVER_PUBLIC_ADDR`, or `TRANSPORT_KEY` mismatch | Step 7; §11 first row |

---

## 13. TLS on gateway and Nakama, sealed gameplay (manual stack)

Turns on all three hop protections for the manual stack of §1-§11: gateway TLS
(ADR-23), Nakama TLS (ADR-24) and the sealed gameplay session
(`GAMESERVER_SEALED=require`, ADR-22), in two separately verified stages: TLS on
both hops first (steps 2-3, B1), sealing only after that has passed (step 4, B2).
Every client of this stack then needs the flags of the stage it is on; a client
without them is **refused**, by design, with no plaintext fallback. It does not apply to the CD stack of §12, whose `.env` is rewritten by
every deploy.

How it fits together: `TLS_DIR` names a host directory with `tls.crt` and
`tls.key`. When it is set, `stack.sh` adds the checked-in overlays
`docker-compose.tls.yml` and `docker-compose.override.tls.yml`, which mount it
read-only:

| Service | Mount | Reads |
|---------|-------|-------|
| `nakama` | `<TLS_DIR>` -> `/nakama/tls` | `tls.crt`, `tls.key` (runs as root) |
| `gateway` | `<TLS_DIR>` -> `/etc/gateway/tls` | `tls.crt`, `tls.key` (uid 65532) |
| `gameserver-dotnet`, `gameserver-dotnet-map02` | `<TLS_DIR>/tls.crt` -> `/nakama/tls/tls.crt` | the certificate only, as its `NAKAMA_TLS_PIN` (uid 65532, read-only root filesystem) |

The game servers get the certificate **file**, never the directory: they run as the
same uid 65532 that owns the key, so only the mount keeps the key out of them.
Mounting turns nothing on by itself; the keys in step 2 do. `TLS_DIR` empty (the
default) loads neither overlay, and the rendered compose configuration is identical
to a stack that never heard of it.

### 1. Generate the certificate (on the VM)

```bash
cd ~/rpg-mmo-server/backend/deploy
sudo tls/make-self-signed.sh <vm-public-ip>          # add a DNS name too if clients use one
```

It writes `tls/certs/tls.crt` (0644) and `tls/certs/tls.key` (0400, owned by
`65532:65532` because it ran as root; without `sudo` it prints the `chown` to run,
and `stack.sh up` warns, naming the same command, while the key is owned by any uid
other than 65532 — the gateway could not read it).
SANs: your arguments plus `nakama`, `gateway`, `localhost` and `127.0.0.1`. It
prints the SHA-256 fingerprint and never the key. `tls/certs/` is git-ignored. It
refuses to overwrite an existing pair (`TLS_FORCE=1` replaces it; see step 6).

### 2. Set the TLS keys in `.env` (B1)

Paths are **inside** the containers, except `TLS_DIR`. `set_env` from §4 only
rewrites a line that exists, and `.env.example` has no `NAKAMA_URL` or
`GAMESERVER_SEALED` line, so this variant appends a missing key. Leave
`GAMESERVER_SEALED` alone in this step:

```bash
set_env() { grep -q "^$1=" .env && sed -i "s|^$1=.*|$1=$2|" .env || echo "$1=$2" >> .env; }
set_env TLS_DIR           ./tls/certs
set_env NAKAMA_TLS_CERT   /nakama/tls/tls.crt
set_env NAKAMA_TLS_KEY    /nakama/tls/tls.key
set_env NAKAMA_URL        https://nakama:7350
set_env NAKAMA_TLS_PIN    /nakama/tls/tls.crt
set_env GATEWAY_TLS_CERT  /etc/gateway/tls/tls.crt
set_env GATEWAY_TLS_KEY   /etc/gateway/tls/tls.key
grep -E '^(TLS_DIR|NAKAMA_TLS_|NAKAMA_URL|GATEWAY_TLS_|GAMESERVER_SEALED)' .env   # paths and modes only, no secrets
```

`NAKAMA_URL` must move to `https://` with the certificate: the game servers call the
reward RPC over that hop, and `stack.sh up` refuses `NAKAMA_TLS_CERT` with a plain
`http://` URL. `up` also refuses a `TLS_DIR` without `tls.crt` or `tls.key` (a missing
bind-mount source would become an empty directory in the container), and warns about
an `https://` `NAKAMA_URL` with no `NAKAMA_TLS_PIN` and about a key not owned by 65532.

### 3. Bring up and verify TLS (B1)

```bash
export STACK_ADVERTISE_HOST=<vm-public-ip>
./stack.sh up --no-build          # only .env changed; drop --no-build after a code update
./stack.sh health                 # "nakama      OK (https)": curl --cacert tls/certs/tls.crt, never -k
./stack.sh check                  # smoke test: https + pinned Nakama, pinned gateway TLS (unsealed, JSON)
```

`up` prints `nakama https localhost:7350` and the certificate to hand to clients.
`check` derives the Nakama scheme from `NAKAMA_TLS_CERT` and the pins
(`-nakama-tls-cert`, `-gateway-tls-cert`) from `TLS_DIR`; no `SMOKE_FLAGS` are needed,
and any you pass still come last and win. Then read the startup lines (`docker
compose logs` needs the same file set `stack.sh` uses, so use `docker logs`):

```bash
docker logs rpg-nakama 2>&1 | grep 'nakama: TLS ON'
docker logs rpg-gateway 2>&1 | grep '"msg":"gateway listening"'   # expect "tls":true,"encrypted":true
docker logs rpg-gameserver 2>&1 | grep 'NakamaTLS:'
docker logs rpg-gameserver-map02 2>&1 | grep 'NakamaTLS:'
```

Expected: `nakama: TLS ON for :7350 (console :7351 and metrics :9100 stay PLAINTEXT — ADR-24)`;
`NakamaTLS:` naming the pinned certificate (not "platform trust store" and not
"PLAINTEXT"). Console 7351 and metrics 9100/9101/9102 stay plaintext; 7351 stays
closed (§5). From the operator machine the firewall check of §6 changes scheme:
`curl -fsS --cacert tls.crt https://<vm-public-ip>:7350/healthcheck` (with the copied
certificate; the public IP is in its SANs).

Launch a client with the B1 flags of step 5 and log in before going on. **Do not
start step 4 until `health`, `check`, the log lines and a client login all pass.**

### 4. Then seal the gameplay hop (B2)

```bash
set_env GAMESERVER_SEALED require
./stack.sh up --no-build
./stack.sh check                  # now also SMOKE_SEALED=1 SMOKE_ENCODING=proto, derived from GAMESERVER_SEALED
docker logs rpg-gameserver 2>&1 | grep 'Sealed session: REQUIRED'
docker logs rpg-gameserver-map02 2>&1 | grep 'Sealed session: REQUIRED'
```

Expected: `Sealed session: REQUIRED (chacha20-poly1305 over authenticated X25519)` on
both game servers, and `check` exits 0 over a sealed protobuf join.

**Negative test** (must FAIL): an unsealed JSON client is refused at the join.

```bash
SMOKE_SEALED=0 SMOKE_ENCODING=json ./stack.sh check; echo "exit=$?"    # expect non-zero
docker logs --since 2m rpg-gameserver 2>&1 | grep encoding_cannot_seal
```

`stack.sh` warns first that the run will be refused; the exit status must be non-zero
and the game server log must name `encoding_cannot_seal`. A zero exit here means the
stack is not sealed. Clients now also need `-cuvara-sealed 1` (step 5).

### 5. Clients

Copy `tls/certs/tls.crt` (public; **never** `tls.key`) to each client machine. After
B1, add to the §7 command line:

```text
-cuvara-nakama-scheme https -cuvara-nakama-tls-cert <path>/tls.crt \
-cuvara-gateway-tls 1 -cuvara-gateway-tls-cert <path>/tls.crt
```

After B2, also `-cuvara-sealed 1`.

The client pins both hops to that exact file (byte for byte, stricter than a CA);
`-cuvara-sealed 1` needs the protobuf encoding, which is the client default (do not
pass `-cuvara-encoding json`). Environment equivalents: `CUVARA_NAKAMA_SCHEME`,
`CUVARA_NAKAMA_TLS_CERT`, `CUVARA_GATEWAY_TLS`, `CUVARA_GATEWAY_TLS_CERT`,
`CUVARA_SEALED`. On Android, push the PEM next to `backend.env` and name it there:
`adb push tls.crt /sdcard/Android/data/<package>/files/tls.crt`, with
`CUVARA_NAKAMA_TLS_CERT` and `CUVARA_GATEWAY_TLS_CERT` set to that file's on-device path
in `backend.env`. The client's `[transport-security]` log lines report each hop.

### 6. Replacing the certificate

`sudo TLS_FORCE=1 tls/make-self-signed.sh <vm-public-ip>` replaces the pair, but the
running containers keep the old one: each process reads its certificate at startup,
the game servers bind-mount `tls.crt` as a file (the new file is a new inode they do
not see), and a plain `./stack.sh up` changes no configuration, so compose recreates
nothing. `stack.sh` does not pass flags through to compose, so recreate the four
services directly, with the file set `stack.sh` uses (the script prints this too):

```bash
LOCAL_ADVERTISE_HOST=<vm-public-ip> docker compose -p rpg-mmo-meta \
  -f docker-compose.yml -f docker-compose.override.yml \
  -f docker-compose.tls.yml -f docker-compose.override.tls.yml \
  --env-file .env --profile realtime \
  up -d --force-recreate nakama gateway gameserver-dotnet gameserver-dotnet-map02
./stack.sh health && ./stack.sh check
```

`LOCAL_ADVERTISE_HOST` is what `stack.sh` derives from `STACK_ADVERTISE_HOST`;
without it the game servers are recreated advertising `127.0.0.1`. Then give every
client the new `tls.crt`: a client pinning the old one is refused.

### 7. Rollback (reverse order)

Switch off in the reverse order of the dependencies, one `up` per step, so each step
can be checked on its own:

```bash
set_env GAMESERVER_SEALED off                                    # 1. gameplay hop (undo B2)
./stack.sh up --no-build && ./stack.sh check
set_env GATEWAY_TLS_CERT ''; set_env GATEWAY_TLS_KEY ''          # 2. gateway hop
./stack.sh up --no-build && ./stack.sh check
set_env NAKAMA_TLS_CERT ''; set_env NAKAMA_TLS_KEY ''            # 3. meta hop: all four together
set_env NAKAMA_URL http://nakama:7350; set_env NAKAMA_TLS_PIN ''
./stack.sh up --no-build && ./stack.sh check
set_env TLS_DIR ''                                               # 4. drop the mounts
./stack.sh up --no-build && ./stack.sh health && ./stack.sh check
```

Clients drop the matching flags at each step (a client still passing
`-cuvara-gateway-tls 1` cannot reach a plaintext gateway). The certificate files can
stay in `tls/certs/`; they are git-ignored and unused once `TLS_DIR` is empty.

---

## 14. Restore onto a fresh VM (host lost)

Use this when the VM, its disk or its Docker volumes are gone and the data must come
back from the off-host bucket. It was rehearsed end to end on 2026-12-09: a fresh VM
reached a passing smoke test **8 min 08 s** after `run-instances`, with about 85 KB of
data ([drill record](drills/2026-12-09-dr-drill.md); do not extrapolate that time to
real data). What the bucket holds, the encryption and the targets are in
`DISASTER-RECOVERY.md` ("Off-host backups"); the restore commands are in its
"Host lost: restore onto a fresh VM". This section is the VM side.

**The set holds no secrets.** `.env`, the TLS key and the keys of §4 and §13 are not
in the bucket. Get them back from your secret store, or generate new ones as in §4.
New ones are safe for the data (the drill restored with fresh secrets and everything
worked) but every existing session token dies, and clients need the new
`NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and TLS certificate.

1. **Launch the VM** (example for AWS with the CLI; adapt the ids). Same subnet as
   the lost VM, the instance profile that can read the backup prefix, and its own
   security group with the §5 ports from the operator IP only:

   ```bash
   export MSYS_NO_PATHCONV=1      # Git Bash on Windows rewrites /dev/sda1 without this
   aws ec2 run-instances --region <region> --image-id <ubuntu-24.04-amd64-ami> \
     --instance-type m7i-flex.large --subnet-id <subnet> --security-group-ids <sg> \
     --iam-instance-profile Name=<profile-with-bucket-read> --key-name <key> \
     --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=30,VolumeType=gp3}' \
     --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=<name>}]'
   ```

   Use an explicit AMI id. The SSM public parameter
   `/aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id`
   returned `ParameterNotFound` in `ap-southeast-2` during the drill.
2. **Install** Docker, git, openssl, Go and the sysctl of §2, plus `unzip`, `age`
   1.3+ and the AWS CLI from the "Backup restore tools" block of §2.
3. **Clone over HTTPS** (§3), no deploy key. Write down the SHA.
4. **`.env`** per §4 with the recovered or newly generated secrets, and a non-dev
   `DEPLOY_ENVIRONMENT`. If the lost stack had TLS, do §13 steps 1-2 and 4 (certificate
   for the **new** public IP, TLS keys, `GAMESERVER_SEALED=require`). `./stack.sh check-secrets`
   must pass.
5. **Empty stack first:** `export STACK_ADVERTISE_HOST=<new-public-ip>` and
   `./stack.sh up`. The restore scripts `docker exec` into the database and Redis
   containers, so they must exist. Expect the image build to dominate (4 min 36 s on
   2 vCPU / 8 GiB).
6. **Restore** with the sequence in `DISASTER-RECOVERY.md` "Host lost: restore onto
   a fresh VM": fetch and decrypt with the identity on tmpfs, stop the four writers,
   run the three printed restore commands, `./stack.sh up --no-build`. Expect
   `redis-restore.sh --mode live` to report a false failure on this stack
   (`REDIS_PASSWORD` is set) and verify Redis by hand as described there.
7. **Verify:** `./stack.sh health` (5/5 OK), row counts of `users` (Nakama) and
   `player_states` (game state) against the source if it still exists, then a smoke test.
   The offsite manifest holds no row counts (only set_id, created_utc, git_sha, host and
   per-file sha256 and bytes). If the source is gone, rely on health, the smoke test and
   the last known counts. Adding counts to the manifest is a follow-up.
   From the operator machine the database legs need an SSH tunnel to 5433 and
   `-expect-migration-version 4` (see `DISASTER-RECOVERY.md`).
8. **Point clients at the new address,** or move the Elastic IP to the new VM.
   Retire the old security group and the old VM's leftovers (§10).

**If the rehearsal is a drill,** terminate the VM and delete its security group when
done, and prove it with `aws ec2 describe-instances` and `describe-security-groups`.
Never stop or change the live VM to run one.
