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
  live on the root disk. Do not size it at the provider minimum. A 29 GB root disk
  reached 100% on 2026-12-17; the daily `rpg-disk-hygiene` timer now keeps it down
  (see [Disk hygiene (timer)](#disk-hygiene-timer) in section 11).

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
  alerts stay local). **Superseded:** the webhook was set later. On 2026-12-14 the
  alerting drill found it set and delivering to Discord
  ([drill record](drills/2026-12-14-alerting.md)). Grafana, Prometheus, Alertmanager, Loki and OTLP are bound to
  `127.0.0.1` (`GRAFANA_BIND=127.0.0.1` was set in `.env`, replacing the compose
  default `0.0.0.0`); reach Grafana with `ssh -L 3000:127.0.0.1:3000 ubuntu@<vm-ip>`.
- **Gateway Redis sampling fixed (#578).** The gateway now probes Redis every
  15 seconds itself and refreshes `gateway_redis_up`; no `/readyz` curl is needed
  after a restart or to detect a later outage. The stale-gauge false alert seen
  in the baseline and the alerting drill is historical.
- **Stack identity and Source links (#584):** set `PROMETHEUS_ENV=rpg-mmo-meta`
  and `PROMETHEUS_EXTERNAL_URL=http://localhost:9090` in the manual stack's `.env`.
  The URL assumes each reader opens `ssh -L 9090:127.0.0.1:9090 ubuntu@<vm-ip>`;
  use a reachable authenticated proxy URL for shared access. An empty URL keeps
  the container-hostname default. Other stacks should use their own env label.
- **Map02 coverage (#580):** DNS discovery scrapes `gameserver-dotnet-map02:9101`
  over `gameserver-data` when the override service exists. Tick/reward rules retain
  its `game`/`map_id` labels. `GameServerMapTargetDown` warns on failed container
  scrapes after 2 minutes; removal from DNS drops map02's target and is not covered
  by that warning (the all-down rule remains).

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
```

`--no-recreate` is the guard: a container that already exists is left alone even if
its configuration changed. `GRAFANA_ADMIN_PASSWORD` must be a generated secret (§4
sets it). On this stack `ALERTMANAGER_DISCORD_WEBHOOK_URL` is set in `.env` (found set and
delivering on 2026-12-14, [alerting drill](drills/2026-12-14-alerting.md)). When it is
unset, alerts stay in the Alertmanager UI at `127.0.0.1:9093`.

Alertmanager runs on this VM, so it cannot report the VM itself going down. The external
`host-down-probe.yml` workflow (GitHub-hosted runners, repository secrets `HOST_PROBE_TARGET` and
`HOST_PROBE_WEBHOOK_URL`) is written to cover that case by probing the public gateway port. It is not
deployed or drilled on this VM yet: set-up and drill are in
[ONCALL.md](ONCALL.md#host-down-probe-setup), design in
[MONITORING.md](MONITORING.md#host-down-probe).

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

**`rpg-lgtm` unhealthy means Grafana or Prometheus died; it does not cover everything.**
The container healthcheck probes only Grafana (`http://localhost:3000/api/health`) and
Prometheus (`http://localhost:9090/-/ready`), both with `curl`. The image also bundles Loki
and the OTLP collector, and the healthcheck does **not** probe them: a dead Loki or OTLP
receiver leaves the container `healthy`. This was seen on 2026-12-23: the root disk filled,
Prometheus died, and metrics were lost for about 7 hours because the old check probed
Grafana only and the container stayed `healthy`.

Check Loki and the OTLP receiver by hand (Loki publishes `127.0.0.1:3100` on the host;
the OTLP ports are inside the container, so use `docker exec`):

```bash
curl -fsS http://127.0.0.1:3100/ready                     # Loki; expect "ready"
docker exec rpg-lgtm curl -sS -o /dev/null -w '%{http_code}\n' http://localhost:4318/   # OTLP HTTP; any HTTP code means the receiver listens, "000" means it is dead
```

The healthcheck window is `start_period: 30s` plus 12 retries every 10 s, about 150 s.
`alloy` has `depends_on: lgtm: condition: service_healthy`. If `lgtm` needs longer than
that to start (for example a long WAL replay after a crash), it is marked `unhealthy`
and `alloy` fails to start with a dependency error. Recovery: wait until `lgtm` reports
`healthy`, then start `alloy` again with the same `$DC` and `MON` variables as above:

```bash
docker inspect --format '{{.State.Health.Status}}' rpg-lgtm   # wait for "healthy"
$DC up -d --no-recreate alloy
```

Recovery (no volume removal, no config change):

```bash
df -h /                                   # free disk first if the root filesystem is full (see Disk hygiene)
docker restart rpg-lgtm                   # plain restart; keeps the lgtm-data volume
docker inspect --format '{{.State.Health.Status}}' rpg-lgtm   # expect "healthy" after the start period
docker exec rpg-lgtm curl -fsS http://localhost:3000/api/health
docker exec rpg-lgtm curl -fsS http://localhost:9090/-/ready
```

Both probes must succeed. A restart on a full disk fails again, so free space first.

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
ports for the gateway and the map_01 game server. Public client ports keep their
all-interface bindings; **internal TCP publications bind `127.0.0.1` by default**
through `BIND_INTERNAL`. The compose files keep Grafana's separate `GRAFANA_BIND`
setting; CD defaults it to `BIND_INTERNAL` unless explicitly overridden.
The table below shows the host mappings (the internal rows have the same
`${BIND_INTERNAL:-127.0.0.1}:` prefix in both compose files):

| Host port | Proto | Service | From `docker-compose.yml` (base) | From `docker-compose.override.yml` | Open to clients? |
|-----------|-------|---------|----------------------------------|-------------------------------------|------------------|
| **8000** | TCP | gateway (auth + redirect) | — | `8000:8000` | **Yes.** This is the port the client dials. |
| 8100 | TCP | gateway (same container port 8000) | `${GATEWAY_CONTAINER_PORT:-8100}:8000` (`.env.example` sets 8100) | — | No. Duplicate of 8000; close it. |
| **7350** | TCP | Nakama HTTP API + realtime socket | `${NAKAMA_HTTP_PORT:-7350}:7350` | — | **Yes.** |
| **9000** | **UDP** | game server map_01 (KCP) | — | `9000:9000/udp` | **Yes, UDP.** This is the address the game server advertises (§6). |
| 9200 | UDP | game server map_01 (same container port 9000) | `${GAMESERVER_CONTAINER_PORT:-9200}:9000/udp` (`.env.example` sets 9200) | — | No. Not advertised; close it. |
| 9002 | UDP | game server map_02 (KCP) | — (service exists only in the override) | `9002:9000/udp` | Only if testers must enter `map_02`. |
| **9101** | TCP | game server map_01 metrics, `/healthz`, `/status`, **`/content`** | `${GAMESERVER_CONTENT_BIND:-${BIND_INTERNAL:-127.0.0.1}}:${GAMESERVER_METRICS_PORT:-9101}:9101` | `${GAMESERVER_CONTENT_BIND:-${BIND_INTERNAL:-127.0.0.1}}:9101:9101` | **Not directly.** The stock client refuses plain-http content (§7, #550), so serve `/content` and `/status` through the TLS site of §13 ("TLS content and status site") and keep 9101 closed in the security group. Anything this port exposes (`/metrics`, `/healthz` too) is unauthenticated; use an SSH tunnel for direct operator access. |
| 9103 | TCP | game server map_02 metrics | — | `${BIND_INTERNAL:-127.0.0.1}:9103:9101` | No. |
| 9102 | TCP | gateway metrics, `/healthz` | `${BIND_INTERNAL:-127.0.0.1}:${GATEWAY_METRICS_PORT:-9102}:9102` | `${BIND_INTERNAL:-127.0.0.1}:9102:9102` | No. |
| 7349 | TCP | Nakama gRPC | `${BIND_INTERNAL:-127.0.0.1}:${NAKAMA_GRPC_PORT:-7349}:7349` | — | No. |
| 7351 | TCP | Nakama console | `${BIND_INTERNAL:-127.0.0.1}:${NAKAMA_CONSOLE_PORT:-7351}:7351` | — | No. |
| 9100 | TCP | Nakama Prometheus metrics | `${BIND_INTERNAL:-127.0.0.1}:${NAKAMA_METRICS_PORT:-9100}:9100` | — | No. |
| 5432 | TCP | PostgreSQL meta | `${BIND_INTERNAL:-127.0.0.1}:${POSTGRES_PORT:-5432}:5432` | — | No. |
| 5433 | TCP | PostgreSQL game state | `${BIND_INTERNAL:-127.0.0.1}:${POSTGRES_GAME_PORT:-5433}:5432` | — | No. |
| 6379 | TCP | Redis | `${BIND_INTERNAL:-127.0.0.1}:${REDIS_PORT:-6379}:6379` | — | No. |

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

The opt-in status page (`--profile status`, [STATUS-PAGE.md](STATUS-PAGE.md)) publishes its
Uptime Kuma admin port as `${BIND_INTERNAL:-127.0.0.1}:${STATUS_PAGE_PORT:-3005}` (TCP,
container port 3001), plus an optional second bind `STATUS_PAGE_PROXY_BIND` for a containerized
Caddy. Same rule: no security-group rule for 3005; the public page goes through Caddy on 443.

### The security group (inbound)

| Port | Proto | Source | Why |
|------|-------|--------|-----|
| 22 | TCP | **operator IP `/32` only** | SSH |
| 8000 | TCP | testers' addresses (or `0.0.0.0/0` for an open test) | gateway |
| 7350 | TCP | same | Nakama |
| 9000 | **UDP** | same | gameplay (KCP) |
| 80 | TCP | `0.0.0.0/0` | ACME (Let's Encrypt) for the TLS content site, §13 |
| 443 | TCP | testers' addresses (or `0.0.0.0/0`) | game content / status over https, §13 |
| 9002 | **UDP** | same, optional | map_02 |

Rows 80 and 443 apply only when a Caddy with the content site of §13 runs on the VM
(if that Caddy already serves another site on 80/443, the rules exist already).
Without it, the stock client cannot load content from this stack at all; opening
9101/tcp instead serves plain http, which the stock player refuses.

Everything else inbound stays **closed**, 9101 included: 8100, 9200/udp, 9101, 9102, 9103, 7349, 7351,
9100, 5432, 5433, 6379. Outbound: leave open (image pulls, apt, git).

> **Warning: `ufw` does not reliably protect published Docker ports.** Docker
> NAT/FORWARD rules can bypass INPUT rules. The internal compose publications
> now bind host loopback by default; retain the provider security group too.
> `BIND_INTERNAL=0.0.0.0` is an explicit local/scratch development opt-out and is
> refused by cloud preflight (`DEPLOY_ENVIRONMENT=dev` included). Only the local
> hybrid scripts have a dev-only exception; see [K3S.md](K3S.md#talking-to-the-host). Grafana
> uses a separate `GRAFANA_BIND` in compose; CD defaults it to `BIND_INTERNAL`
> unless explicitly overridden. Restrict any override separately.

`./stack.sh preflight` validates resolved publications without starting anything.
`stack.sh up`, CD's compose-stack helper and tenant start/deploy validate before
starting and inspect only their compose project's containers afterward. They do
not scan the other game stack or `studio-hub` on the shared VM.

**9101 rollout prerequisite (owner action, before the next `stack.sh up` or
CD meta deploy):** the live StudioHub Caddy container uses the network gateway
`192.168.250.1:9101`, recorded in section 13's worked example and
[`internet-smoke-a5a6.md`](../../docs/measurements/internet-smoke-a5a6.md).
Preserve that upstream without changing StudioHub by setting these two values
in **the manual `rpg-mmo-meta` stack's existing `.env` only**:

```dotenv
GAMESERVER_CONTENT_BIND=192.168.250.1
INTERNAL_BIND_ALLOW=192.168.250.1
```

Confirm that this is still StudioHub's bridge gateway before setting it; the
address comes from that deployment record, not a portable Docker default.
map_01 always publishes 9101 on `BIND_INTERNAL=127.0.0.1` for host probes. Setting
`GAMESERVER_CONTENT_BIND=192.168.250.1` adds a second 9101 publication for
StudioHub. When unset or equal to `BIND_INTERNAL`, Compose renders exactly one
publication. map_02 metrics on 9103 stay internal.
`INTERNAL_BIND_ALLOW` is an explicit space-separated list of permitted addresses,
empty by default. Unlisted private addresses and wildcard addresses (`0.0.0.0`,
`::`) fail on shared deployments, even if a wildcard is allow-listed. An isolated
local/scratch stack may still explicitly use the warned `BIND_INTERNAL=0.0.0.0`
opt-out. Host Caddy and `stack.sh`'s `do_health` reach `127.0.0.1:9101`;
StudioHub's Caddy container reaches `192.168.250.1:9101` through the added bind.
Verify `/content` and `/status` through public HTTPS after recreating the stack.
Without the bridge values, a manual `git pull && ./stack.sh up` rebinds 9101 to
loopback and StudioHub's Caddy can no longer reach `192.168.250.1:9101`; public
HTTPS `/content` and `/status` then fail. Setting only `GAMESERVER_CONTENT_BIND`
without its allow-list entry instead fails preflight before starting the stack.

MinIO API/console, Prometheus, OTLP, Loki and Alertmanager also default to host
loopback; containers use service DNS on the Docker network instead of host ports.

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
curl -fsS https://<content-host>/status -o /dev/null && echo ok   # open, only with the §13 TLS content site
nc -vz -w 3 <vm-public-ip> 9101            # must FAIL once content is served over TLS (§13)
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
| `-cuvara-status-url` | `CUVARA_STATUS_URL` | `http://127.0.0.1:9101/status` | `https://<content-host>/status` (§13 TLS content site) |
| `-cuvara-content-url` | `CUVARA_CONTENT_URL` | derived from the status URL | `https://<content-host>/content` |
| `-cuvara-nakama-scheme` | `CUVARA_NAKAMA_SCHEME` | `http` | `http` while Nakama TLS is off; `https` after §13 |
| `-cuvara-map` | `CUVARA_MAP_ID` | `map_01` | `map_02` to enter the second map |

`-cuvara-status-url` matters: the game content origin is derived from it (or from
`-cuvara-content-url` / `CUVARA_CONTENT_URL` when given), and `GameplayPanelDriver`
resolves its content from there. Left at the default, a remote client asks its own
machine for content.

The player refuses plain http for content with `Insecure connection not allowed`
(#550), so a remote client needs https URLs: set up the TLS content site of §13
first. The client's cloud-test BuildConfig profile has no status or content URL key,
so a player built from it needs these two flags (or the `CUVARA_*` variables) on
every launch; a profile key is a client follow-up.

```text
<player executable> -cuvara-gateway-host <vm-public-ip> -cuvara-gateway-port 8000 \
  -cuvara-nakama-host <vm-public-ip> -cuvara-nakama-port 7350 -cuvara-nakama-key <NAKAMA_SERVER_KEY> \
  -cuvara-transport-key <TRANSPORT_KEY> \
  -cuvara-status-url https://<content-host>/status -cuvara-content-url https://<content-host>/content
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

**Off-host retention on this VM is 35 days, enforced by the bucket lifecycle.** The instance
role cannot delete, so `/etc/rpg-mmo/offsite.env` must hold `OFFSITE_PRUNE_MODE=lifecycle` and
`OFFSITE_RETENTION_DAYS=35` (the old value `36500` is superseded). The script then never deletes
and warns `lifecycle overdue` when a set outlives the rule. Migration and the lifecycle check:
`DISASTER-RECOVERY.md`, "Migrate an existing Variant B host". This VM holds no tenant state, so
`rpg-tenant-retired-prune.timer` is not needed here; install it only on a host that runs tenants
(`TENANTS.md`, "Retired env retention").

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
`--volumes`, leaves volumes alone. On a VM that stays up, do not run
`docker system prune -a` by hand: it removes every image no container uses at that
moment, including images you may still need to roll back to. Use the daily
`rpg-disk-hygiene` timer or run it by hand, see
[Disk hygiene (timer)](#disk-hygiene-timer) in section 11.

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

### `rpg-tenant-watch` exited

**Symptom.** `docker ps -a` shows `rpg-tenant-watch` as `Exited (1)` after the root disk was full, although
compose sets `restart: unless-stopped`. `docker inspect` shows `RestartCount` 1 and a `State.Error` such as
`failed to mount : mkdir /var/lib/docker/rootfs/overlayfs/<container id>: no space left on device`.

**Cause.** A full disk made a textfile write fail and the script (under `set -eu`) ended. The daemon tried one
automatic restart, which failed on the same full disk. `dockerd` does not retry a failed automatic restart, under any
restart policy, so the container stays exited. Current `tenant-watch.sh` no longer exits on a failed run in loop mode
(it retries at the normal interval and keeps the previous textfile; a stale `rpg_tenant_watch_last_run_timestamp_seconds`
is the signal). A container started before that fix still runs the old script.

**Recovery.**

1. Free disk first (see [Disk hygiene (timer)](#disk-hygiene-timer)); confirm with `df -h /`.
2. Take a short deploy hold (see [Measurement deploy hold](#measurement-deploy-hold)), then
   `docker start rpg-tenant-watch` (this one container only; no compose, no volume or config change).
3. Check it runs (`docker inspect -f '{{.State.Status}} {{.RestartCount}}' rpg-tenant-watch`), that the textfile
   `tenant_watch.prom` in volume `rpg-mmo-meta_tenant-watch-textfile` is rewritten every 15 s, and that
   `rpg_tenant_probe_up` reaches Prometheus. Clear the hold.
4. If `docker exec rpg-node-exporter ls /textfile` fails, node-exporter predates the textfile mount: recreate it from the
   current compose under the `monitoring` profile (`up -d --no-deps node-exporter`, under a short hold).
5. The script is a single-file bind mount: a checkout update reaches a running container only after a restart.

Record: [drill 2026-12-24](drills/2026-12-24-tenant-watch-restart.md).

### Disk hygiene (timer)

#### CD host maintenance

CD builds the realtime images before it stops services. Before deployment, it checks free space on the deploy
filesystem and, in containers or Kubernetes mode, on the Docker filesystem. `CD_MIN_FREE_GB` is the minimum
required free space in GiB and defaults to `6`. Set the repository or environment variable `CD_MIN_FREE_GB` to a
non-negative integer to change the threshold; `0` disables the check. A check below the threshold fails the deploy
before services are stopped.

Host maintenance is disabled until an owner enables it. From a merged checkout on the VM, run the installer as
root once:

```bash
cd <merged-checkout>/backend/deploy
sudo ./host/install-disk-hygiene.sh
```

Check `/etc/rpg-mmo/host-maint.env` and confirm the host configuration is correct. Then set the repository
variable `HOST_MAINT_ENABLED` to `true`. CD runs the host-maintenance job only after a successful deploy
on `develop` with that variable enabled. The job installs the host scripts from the deployed commit through
`/usr/local/sbin/rpg-host-maint`, then runs `rpg-disk-hygiene --apply --scope cd` through `systemd-run --wait --pipe`
with the timer's `/etc/rpg-mmo/disk-hygiene.env` configuration and scheduling properties. Missing or unreadable
configuration refuses pruning with exit `2`. Operator settings, including tenant rollback protection, deploy holds
and `DISK_HYGIENE_SUPERSEDED=0`, apply to CD as well as the timer. The job has no GitHub environment and uses only
the repository variable for this gate. It does not stop services or runner units. The `cd` scope includes rootless
runner-daemon pruning. The previous `rootless_daemons=0` in CD run `51945282382` was caused by the rootless step
being inside the `all` scope block. The rootless user setting defaults to `ghrunner` when unset, so a commented-out
`DISK_HYGIENE_ROOTLESS_USERS` line is valid.
Superseded CD images are pruned on every hygiene run by default (`DISK_HYGIENE_SUPERSEDED=1`), while
images in use and rollback images remain protected.

In the GitHub Actions run, open **Host disk maintenance** and read the install and prune steps. A successful step
has exit code `0`; `75` means another maintenance run held the lock and the step was skipped with a warning. Exit
`1` reports an operational failure, and exit `2` reports invalid arguments, privileges, or unsafe/missing host
configuration. For prune, exit `4` means pruning completed but free space remains below the hygiene alert threshold;
CD records a warning and continues. The install step treats other nonzero exits as failures.

The install step accepts a checkout made under the Ubuntu default umask `0002` with user-private groups. The
source directory, its `.git` and every ancestor the source account owns must not be writable by others. Group
write (`775`, also `2775`) is accepted only when the entry's group is the source account's user-private group:
its primary group, a group of the same name with no members, not the primary group of any other account, and
neither the primary group of `gha-runner` nor one of its groups. Root-owned ancestors and
`/etc/rpg-mmo/host-maint.env` must not be writable by group or others at all. The wrapper still checks that
`gha-runner` cannot write any of these paths (this also catches ACLs), and a failed account lookup refuses with
exit `2`. Any other group- or other-writable source fails with `source is writable by group or others` or
`ancestor is writable by group or others`.

The wrapper never updates itself, so a fixed `rpg-host-maint` reaches the VM only when an operator reruns
`sudo ./host/install-disk-hygiene.sh` from a merged checkout (human-gated). Until then, an operator with a
wrapper that predates this rule can make the checkout pass the old check without loosening anything:

```bash
chmod g-w <source-checkout> <source-checkout>/.git
```

Git restores no directory modes, so this holds until the checkout is recreated.

**Incident, 2026-12-17.** The root filesystem of the cloud test VM (29 GB, at the
free-tier limit; growing it costs money) reached 100% with 54 MB free. The run lead freed
2.9 GB with `docker builder prune -f` and a journal vacuum. Measured consumers before the
fix (2026-12-16, 90% used, 2.9 GB free):

| Consumer | Size |
|----------|------|
| `/var/lib/containerd` (image store of the system dockerd) | 8.5 GB |
| `/var/lib/docker` | 7.3 GB |
| System images: 87, 19 in use | 8.47 GB, 1.33 GB reclaimable |
| System build cache: 48 records | 2.02 GB, all reclaimable |
| System volumes: 38 | 842 MB |
| `/home/ghrunner` (runners, rootless dockerd, caches) | 6.3 GB |
| `/home/gha-runner` | 973 MB |
| journald | 145 MB, no size cap |
| Tagged images `rpg-mmo/gameserver-dotnet` and `rpg-mmo/gateway` | about 60 tags, mostly CD SHA tags |

The timer `rpg-disk-hygiene.timer` runs the script `rpg-disk-hygiene` (source
`backend/deploy/host/disk-hygiene.sh`) twice a day (08:30 and 20:30 UTC) to keep the VM
below 80%. Design:
`docs/plans/vm-disk-hygiene/design.md`.

**What it does**, in this order, as root:

1. Skips the whole run while a deploy hold is valid (see below).
2. Builds one keep set (images a container uses, each tenant's current and previous
   release, the control-plane image in use and its rollback image; see "Image keep rules"
   below), then removes images created by CD that no container uses, keeping the newest N
   image IDs per repository and the rollback image (retention rules below), then prunes
   dangling images without touching the keep set.
3. Removes old unused images of every other repository (third-party pulls, other stacks'
   images; unused-image rules below), a step that is not an all-images prune.
4. Prunes the build cache of the default builder: records unused for 72 h, then a cap of
   1 GB. This runs after the image step because the containerd image store shares layers
   between images and cache, so cache freed by an image removal is pruned in the same run.
5. Prunes the same way (age, then cap) the cache of every buildx `docker-container`
   builder of the system daemon. Such a builder keeps its cache in a volume of its own that
   the default-builder prune does not reach. A builder and its volume are pruned, never
   removed.
6. On the rootless Docker daemon of each `ROOTLESS_USERS` user (`ghrunner`, the CI runner
   daemon), when its socket exists, and only while that user's `Runner.Worker` process is absent: prunes
   unused images older than `ROOTLESS_IMAGE_AGE_HOURS` (24) with `docker image prune -a`,
   then `volume prune -f` (no `-a`: unused anonymous volumes only, Docker 23+), then the build
   cache (age, then the cap) and the buildx builders as in step 5. Never a volume command on
   the system daemon. See "Rootless runner daemons" below.
7. Truncates to zero every container `json-file` log larger than `CONTAINER_LOG_MAX`
   (200M), only at the exact path `<DOCKER_ROOT>/containers/<id>/<id>-json.log`, and only
   for a regular file that is not a symlink. Rotated files and other paths are untouched.
8. For each idle self-hosted runner: removes stale entries under `_work/_temp`, stale
   repository workspaces (7 days) and `_diag` files (their own age, 2 days).
9. Runs `journalctl --vacuum-size=200M`.
10. Reads the disk once more and reports the disk alert (`disk_alert`, see "Disk alert"
    below). An `--apply` run that leaves the disk low exits 4.

An `--apply` run takes a single-instance lock first (below), so the timer and a manual run
never overlap. The steps are best effort: a failed step is counted in `step_failures`, the
remaining steps still run, the summary is printed and the exit code reports it.

**Image selection.** A CD tag is `<40 hex>` or `<game>-<40 hex>`; `cd.yml`
puts both on the same image ID. The script groups the tags of each configured repository
by image ID. An ID is a candidate only when every tag it carries is a CD tag. An ID with
any other tag (`dev`, `<game>-dev`, `prev-*`, `drill-*`, task tags) is kept whole. Of the
candidates it keeps the newest 3 IDs per repository, and removes the others created more
than 1 day ago and not used by any container, by `docker image rm <repo>:<tag>` for each
tag (no `-f`). CD builds several images a day, so the former 2-day age kept every candidate
and removed nothing (see the 2026-12-24 retention fix below).

The running image and its rollback image are always kept. An ID that any container uses
(any state) is never removed, and the next older candidate ID of the same repository (by
creation time) is kept too, because a CD rollback re-runs the previous SHA tag. This is
counted in `images_kept_rollback`.

**Unused-image step.** The CD-image step above only knows `IMAGE_REPOS`; images of other
repositories pile up otherwise. This step is keyed on image ID, with a (repository, ID) pair
as the unit, and is never an all-images prune on the system daemon (`docker image prune -a`
and `docker system prune` are never run there; the only `image prune -a` is the rootless
runner step below):

- An ID that any container uses, in any state (running or exited), is never removed.
- An ID that also carries a tag in `IMAGE_REPOS` or in `UNUSED_IMAGE_EXCLUDE_REPOS` is kept
  whole (`unused_images_kept_excluded`).
- Per repository the newest `UNUSED_IMAGE_KEEP` IDs (by creation time) are kept, so the
  latest image of a stopped stack survives. Every ID younger than `UNUSED_IMAGE_AGE_DAYS`
  (default 1), or with an unreadable creation date, is kept too.
- The rollback image of an ID in use is kept: in each repository, the ID right after an
  in-use ID when the IDs of that repository that are in use, kept by a rule or candidates are
  sorted newest first by creation time. This is the same rule as for the CD images and is
  counted in `unused_images_kept_rollback` (only when no earlier rule keeps that ID).
- The rest is removed by `docker image rm <repo>:<tag>` for each tag of that ID in that
  repository: never by bare ID and never with `-f`. If a container started using the image
  meanwhile, the daemon refuses to remove its last tag and the run counts
  `unused_images_rm_failed`.
- `unused_images_removed` (`unused_images_would_remove` in dry run) counts (repository, ID)
  pairs, not freed images. An ID that also carries a tag in another repository that stays is
  only untagged by this step, and `est_images` still counts it at its full size.
- Rows with tag `<none>` (dangling or digest-only) are not touched here; the dangling prune
  owns them. `UNUSED_IMAGE_AGE_DAYS=0` disables the step.
- If the container or image lookup fails, the step is skipped, and so is the CD-image step
  (`images_step_skipped=1`): nothing is removed.

This addresses the P6 pilot dry-run item 1.4 (`HostRootFilesystemUsageHigh` on the test VM).

**Image keep rules (tenant and control plane).** Before any image step the script builds one
keep set. The CD-image step, the unused-image step and the dangling step never remove an
image ID in it. An ID is in the keep set when:

- any container uses it, in any state (same rule as above);
- it is the current or the previous release of a tenant. For each `tenant-<id>` row of
  `<dir>/tenants.tsv` in each `TENANT_STATE_DIRS` directory, the script keeps
  `GAMESERVER_IMAGE` of `<dir>/env/<id>.env` (the last active `KEY=value` line, read as
  data, never sourced) and the last 2 distinct images with state `live` in
  `<dir>/history/<id>.tsv`. A reference (tag or `sha256:` ID) that does not resolve with
  `docker image inspect` is skipped and counted in `tenant_refs_unresolved`;
- it belongs to a `CONTROL_PLANE_REPOS` repository and is in use or is the rollback image:
  per repository, every ID a container uses plus the next older ID by creation time. When no
  ID of the repository is in use, the newest ID is kept.

A missing state directory, registry, env file or history file means nothing to keep. A
state directory or file that exists but cannot be read, or a malformed tenant id, fails
closed: no tagged or dangling image is removed in that run. The summary shows
`tenant_state_failed=1` and `images_step_skipped=1`, and an `--apply` run counts one failed
step (exit 3). Nothing is guessed.

The script's built-in default for `CONTROL_PLANE_REPOS` is empty: the control-plane image
repository comes from `HP_CONTROL_PLANE_IMAGE` at run time and is not recorded in this
repository. On a host that runs `hp-control-plane` the key must be set (the repository part
of the image, no tag); otherwise the control-plane image gets no rollback protection beyond
the in-use rule. `install-disk-hygiene.sh` sets it: it detects the repository from the
running `hp-control-plane` container or takes `--control-plane-repos`, and appends it to
`/etc/rpg-mmo/disk-hygiene.env` when the file has no active line for it (see "Install or
update"). The same applies to `TENANT_STATE_DIRS` and `--tenant-state-dirs`.

**Rootless runner daemons.** The rootless Docker daemons of `ROOTLESS_USERS` belong to the CI
runners and hold build images only (on the test VM the home `.local` of `ghrunner` held
7.3 GB). The step runs for both `--scope all` and `--scope cd`. If `DISK_HYGIENE_ROOTLESS_USERS`
is unset or commented out, it defaults to `ghrunner`:

- For each configured user, `pgrep -u <user> -x Runner.Worker` checks only that user's worker.
  Exit `0` means busy, `1` means idle, and any other result fails closed and skips that user's
  daemon. Each daemon skipped counts in `rootless_skipped_busy`. The check is repeated right
  before each daemon's prune, because a job may start meanwhile. A busy worker for one user
  does not block an idle user's daemon.
- For an idle daemon `--apply` runs `docker image prune -a -f --filter
  until=<ROOTLESS_IMAGE_AGE_HOURS>h` (default 24): unused images older than that. Docker
  never prunes an image a container uses. With `ROOTLESS_IMAGE_AGE_HOURS=0` the step keeps
  the earlier dangling-only prune (age `IMAGE_AGE_DAYS`).
- Then `docker builder prune` by `BUILD_CACHE_AGE` and by the `BUILD_CACHE_MAX` cap, and the
  buildx builders as for the system daemon. Never a system prune.
- Between the image prune and the cache prune each rootless daemon gets `docker volume prune -f`
  WITHOUT `-a`/`--all`: Docker 23+ then removes only unused anonymous volumes, and named volumes
  (for example buildx builder state) stay. It is never run on the system daemon and never in a
  dry run; a failure counts as a failed step. It runs only when `docker version --format
  '{{.Server.Version}}'` of that rootless daemon reports a major version >= 23; an older or
  unreadable version skips it and counts `rootless_volume_prune_skipped_old` (fail closed). The
  call also sets `DOCKER_API_VERSION=1.42` in its own env, overriding any inherited value: with
  an effective API version below 1.42 the daemon adds `all=true` to `volume prune` and would
  remove named volumes too, so an older server rejects the pinned request (a failed step,
  nothing pruned). `rootless_volumes_pruned` counts the daemons that got it (in dry run
  `rootless_volumes_would_prune`); both keys are at the end of the summary line.
- The aged `image prune -a --filter until=<ROOTLESS_IMAGE_AGE_HOURS>h` is also what removes the
  large unused CI images (for example the playwright image) once no job holds them and they
  are older than the age.
- `rootless_pruned` counts the daemons pruned (in dry run `rootless_would_prune`: the idle
  daemons an `--apply` run would prune). A dry run changes nothing. The rootless image prune
  is not part of the `est_*` estimate.

**Freeing the rootless daemons: drained-CI window.** On the VM some `Runner.Worker` is almost
always busy, so the timer run skips the rootless step (2026-12-25 drill:
`rootless_skipped_busy=1`, about 7 GB of rootless docker data never pruned). The script has no
automatic way around that: a runner listener cannot refuse a job locally, and stopping its unit
cancels a job it just accepted. Free the space by hand in a window where CI is drained
(`ci-runner-gate`, see "What the CI runner gate does under a hold"):

1. Set a deploy hold with an `expires=` at least 30 minutes ahead (run plus margin), with
   `deploy-hold.sh set` (see "Measurement deploy hold"). The queue drains and the gate pauses
   the runners as their jobs end.
2. Wait until no `Runner.Worker` runs: `pgrep -x Runner.Worker` prints nothing and exits 1
   (`deploy-hold.sh set` prints `runner_worker_running=`). Do not go on while one runs.
3. A run under the hold skips as a whole ("skipped, deploy hold present"). The hold is yours, so
   disable the hold check for these two runs only, through the transient unit (it loads the same
   env file as the service; the `-` makes the file optional like the unit does). The env file must
   not set `DISK_HYGIENE_HOLD_FILES` (an env file value wins over `-E`; the installer never adds
   it). Dry run first, read the summary (`rootless_would_prune=` and
   `rootless_volumes_would_prune=` must be above 0, `rootless_skipped_busy=0`), then apply:

   ```bash
   sudo systemd-run --pipe --wait -p EnvironmentFile=-/etc/rpg-mmo/disk-hygiene.env \
     -E DISK_HYGIENE_HOLD_FILES= /usr/local/sbin/rpg-disk-hygiene
   sudo systemd-run --pipe --wait -p EnvironmentFile=-/etc/rpg-mmo/disk-hygiene.env \
     -E DISK_HYGIENE_HOLD_FILES= /usr/local/sbin/rpg-disk-hygiene --apply
   ```

   `-E DISK_HYGIENE_HOLD_FILES=` sets the variable to the empty string, and the script keeps an
   empty value (`${DISK_HYGIENE_HOLD_FILES-default}`), so the hold check is off; a unit test
   covers this (`test_an_empty_hold_files_value_disables_the_hold_check_for_that_run`). Never
   do this under another task's hold.
4. Read the apply summary: `rootless_pruned`, `rootless_volumes_pruned`, `step_failures=0`, and
   `df -h /` for the space freed.
5. Clear the hold (`sudo -u gha-runner rm -f -- "$hold_file"`, or the path `deploy-hold.sh set`
   printed), then confirm the gate restarted the runner units:
   `systemctl list-units 'actions.runner.*' --state=active` lists every runner unit again (the
   gate timer runs every 20 s; `sudo systemctl start ci-runner-gate.service` runs it at once).

**Dangling step.** The dangling step honours the keep set. When no dangling (untagged) ID is
in use or in the keep set, it runs the bulk `docker image prune -f --filter until=<age>`
(`dangling_mode=bulk`). When one is (a tenant can run an untagged ID), it removes the
other dangling IDs older than `IMAGE_AGE_DAYS` one by one with `docker image rm <id>`,
never forced (`dangling_mode=per-id`). `dangling_mode=skipped` means the image steps did not
run; `none` means the step did not run at all (deploy hold). A refused per-ID removal is
counted in `dangling_rm_failed` but is not a failed step: it does not raise `step_failures`
and does not change the exit code.

**Disk alert.** After the cleanup the run reads `df` of `DF_PATH` and reports the disk
alert. The disk is low when free space is below `ALERT_MIN_FREE` (default `5G`), or the
used percent is above `ALERT_MAX_USE_PCT` (default `90`); a threshold of `0` turns that
check off. The summary ends with `disk_alert=ok|low|unknown` and
`disk_alert_reason=none|free|pct|both|unknown` (`unknown`: a value that a check needs
could not be read; a low result wins over unknown). A dry run reads the disk before the run
(nothing was deleted), so it shows the current state and never exits 4. An `--apply` run that
leaves the disk low prints `disk-hygiene: disk is low after cleanup (...)` to stderr and
exits 4, which fails the unit. `rpg-disk-hygiene.service` has
`OnFailure=rpg-notify-failure@%n.service`, so a failed run (any non-zero exit, 4 included)
raises the `OpsUnitFailed` alert through `monitoring/notify.sh`. The installer puts
`systemd/rpg-notify-failure@.service` on the host only when it is absent and never overwrites
an installed copy.

**Optional textfile metrics.** With `DISK_HYGIENE_TEXTFILE` set (an absolute path ending in
`.prom`), an `--apply` run writes these gauges through a temp file in the same directory and
a rename, so the collector never reads a partial file: `rpg_disk_hygiene_last_run_timestamp_seconds`,
`rpg_disk_hygiene_avail_bytes`, `rpg_disk_hygiene_alert` (1 when `disk_alert=low`),
`rpg_disk_hygiene_step_failures` and `rpg_disk_hygiene_est_free_bytes`. An unknown value is
left out; a write failure is a warning, never fatal. To have Prometheus read them, point the
path into the directory that node-exporter's textfile collector reads
(`--collector.textfile.directory`). In `docker-compose.yml` that directory is `/textfile`
inside the `rpg-node-exporter` container, mounted read-only from a named volume that
`tenant-watch` writes. A host path is not in it by default: mount a host directory there
(a compose change, human-gated) and set `DISK_HYGIENE_TEXTFILE` to a `.prom` file in that
host directory. The metrics are optional: the failure notifier and the `df` alerts work
without them.

**What it never does:**

- It never removes a named volume and never runs a volume command on the system daemon (the
  only volume command is `volume prune -f` without `-a` on the rootless runner daemons, which
  removes unused anonymous volumes only), never removes a buildx builder (no `buildx rm`) or a
  builder volume, and never runs `docker system prune`. It never runs `docker image prune -a`
  on the system daemon; the only all-images prune is on the rootless runner daemons, with no
  `Runner.Worker` running.
- It never deletes tenant data or backups, and never touches `/etc/docker/daemon.json` (only
  the installer does) or restarts dockerd.
- It never removes an image that any container uses, in any state (running or exited), nor
  the rollback image of one that a container uses.
- It never removes an image that carries a non-CD tag, and the CD-image step only touches
  the repositories in `DISK_HYGIENE_IMAGE_REPOS`. The unused-image step never touches
  `IMAGE_REPOS`, `UNUSED_IMAGE_EXCLUDE_REPOS` or an image any container uses.
- It never deletes in the workspace of a runner that has a running job
  (`Runner.Worker`). A worker it cannot attribute to a configured runner makes every
  runner busy, so nothing is deleted.
- It never touches runner `_tool`, `_actions`, runner binaries or credentials, and never
  follows a symlink out of the runner directory.
- It does nothing while a deploy hold is held (no Docker call, no file change, no journal
  vacuum, no log truncation). It prints `disk-hygiene: skipped, deploy hold present` and exits 0. An expired
  hold is ignored. A hold file with no `expires=` counts as held.

**Schedule.** `OnCalendar=*-*-* 08,20:30:00 UTC` (twice a day, since 2026-12-24; it was
once at 20:30) with `RandomizedDelaySec=15m`, so a run starts between 08:30 and 08:45 UTC
and between 20:30 and 20:45 UTC, away from
`rpg-offsite-backup` (03:20 UTC) and the tenant backups (04:45 UTC). `Persistent=true`:
a run missed while the VM was off starts at boot. The service is `Type=oneshot` with
`Nice=10` and idle I/O priority. It has `OnFailure=rpg-notify-failure@%n.service`: a
non-zero exit (a failed step, or exit 4 for a low disk) raises `OpsUnitFailed` once the
notifier unit is installed. Until it is, the disk alerts (`HostRootFilesystemUsageHigh` at
80%, `HostRootFilesystemUsageCritical` at 90%) are the safety net.

**Configuration.** `/etc/rpg-mmo/disk-hygiene.env` (root, 0644, no secrets), read through
`EnvironmentFile`. Every key is optional; the shipped file is `host/disk-hygiene.env.example`
with all lines commented (every value is the built-in default). The installer appends an
active line for `TENANT_STATE_DIRS` and `CONTROL_PLANE_REPOS` when the file has none, see
"Install or update". `DISK_HYGIENE_` keys:

| Key | Default | Meaning |
|-----|---------|---------|
| `HOLD_FILES` | `/var/lib/rpg-deploy-control/deploy-hold /home/gha-runner/deploy-hold` | Hold files; empty value disables the check |
| `BUILD_CACHE_AGE` | `72h` | Cache records unused for longer are pruned (default builder and buildx builders) |
| `BUILD_CACHE_MAX` | `1gb` | Cap for the remaining cache (same builders) |
| `IMAGE_AGE_DAYS` | `1` | Candidate images must be older than this (default was `2` until 2026-12-24) |
| `IMAGE_KEEP` | `3` | Newest candidate IDs kept per repository (the rollback image of a used ID is kept on top) |
| `IMAGE_REPOS` | `rpg-mmo/gameserver-dotnet rpg-mmo/gateway` | Repositories whose CD images may be removed |
| `UNUSED_IMAGE_AGE_DAYS` | `1` | Unused images of other repositories older than this many days are removed; `0` disables the step (default was `7` until s31) |
| `UNUSED_IMAGE_KEEP` | `1` | Newest unused image IDs kept per repository by that step (the rollback image of an ID in use is kept on top) |
| `UNUSED_IMAGE_EXCLUDE_REPOS` | empty | Repositories (space separated) that step never touches |
| `TENANT_STATE_DIRS` | `/opt/rpg-mmo/deploy/tenant/state` | Tenant state directories (space separated, absolute; empty = none) read for each tenant's current and previous release. The installer appends a detected or given value when the env file has none |
| `CONTROL_PLANE_REPOS` | empty | Control-plane image repositories (space separated, no tag). Must be set on a host that runs `hp-control-plane`; the installer detects or takes it, see "Install or update" |
| `ALERT_MIN_FREE` | `5G` | Disk is low below this much free space; bytes with optional `K`, `M` or `G` suffix; `0` disables |
| `ALERT_MAX_USE_PCT` | `90` | Disk is low above this used percent (0-100); `0` disables |
| `TEXTFILE` | empty | Absolute path ending in `.prom` for node-exporter textfile metrics (`--apply` only); empty = off |
| `DF_PATH` | `/` | Path whose file system `df` reads for the summary and the alert |
| `ROOTLESS_USERS` | `ghrunner` | Users whose rootless dockerd (runner daemon) gets the image, cache and buildx builder prune, only while no `Runner.Worker` runs; never a volume |
| `ROOTLESS_IMAGE_AGE_HOURS` | `24` | Unused images of those daemons older than this many hours are pruned (`image prune -a`); `0` keeps the dangling-only prune |
| `RUNNER_DIRS` | the three runner install dirs | Runners whose workspaces may be cleaned |
| `WORKSPACE_AGE_DAYS` | `7` | Runner `_work` entries untouched for longer are removed |
| `DIAG_AGE_DAYS` | `2` | Runner `_diag` files older than this are removed |
| `CONTAINER_LOG_MAX` | `200M` | A container `json-file` log above this is truncated; `K`, `M` or `G` suffix; `0` disables the step |
| `DOCKER_ROOT` | `/var/lib/docker` | Docker data root of the system daemon (absolute path); logs are truncated only under it |
| `GETENT` | `getent` | Command that finds the home of a rootless user (buildx state lives under it); tests put a fake here |
| `JOURNAL_MAX` | `200M` | `journalctl --vacuum-size` cap |
| `LOCK_FILE` | `/run/rpg-disk-hygiene.lock` | Lock file of the single-instance lock (`--apply` only) |

**Install or update** (from a checkout of this repo on the VM; idempotent, re-running with
identical files reports `unchanged`; the env file is copied only when absent, and two keys
are added to it as described below):

```bash
sudo bash backend/deploy/host/install-disk-hygiene.sh --dry-run   # show what would change
sudo bash backend/deploy/host/install-disk-hygiene.sh
systemctl list-timers rpg-disk-hygiene.timer

# Name the two values instead of detecting them (each option takes ONE argument):
sudo bash backend/deploy/host/install-disk-hygiene.sh \
  --tenant-state-dirs "/opt/rpg-mmo/deploy/tenant/state" \
  --control-plane-repos "registry.example/team/hp-control-plane"
```

It copies the script to `/usr/local/sbin/rpg-disk-hygiene` (a copy, not a link into the
checkout that CD rewrites), the read-only probe to `/usr/local/sbin/rpg-disk-hygiene-probe`,
the units to `/etc/systemd/system/`, then runs
`systemctl daemon-reload` and `systemctl enable --now rpg-disk-hygiene.timer`. After a CD
change to the script, run the install command again to update the installed copy. The
installer also copies `systemd/rpg-notify-failure@.service` (the target of the unit's
`OnFailure=`) only when it is absent from `/etc/systemd/system/`; it never overwrites an
installed copy. **Installing or updating on the VM is a human-gated step**: ask the run lead
for a window; do not run it from a worker session.

The installer also sets two host-level log caps (both idempotent):

- **journald.** It writes the drop-in `/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf`
  with `SystemMaxUse=200M` (0644) and restarts `systemd-journald` only when the drop-in
  changed. The daily vacuum then has a standing cap behind it.
- **Docker json-file logs.** It sets `log-driver` `json-file` with `log-opts` `max-size`
  `50m` and `max-file` `3` in `/etc/docker/daemon.json`: it creates the file when absent,
  merges the keys (python3 required) when the file exists without `log-driver` and
  `log-opts`, and keeps it untouched when it has either key. It refuses, before writing
  anything, a file that is not valid JSON or not a JSON object, and a missing python3 when
  the file exists. A real run validates the new file with `dockerd --validate` first.
  `--no-docker-log-caps` skips this step.

**Env keys the installer sets (s31 follow-up).** A fresh install used to leave
`DISK_HYGIENE_TENANT_STATE_DIRS` at a default path that need not exist on the host and
`DISK_HYGIENE_CONTROL_PLANE_REPOS` empty, so the timer kept neither the per-tenant previous
release nor the control-plane rollback image until an operator edited the file. Now, on
every run, the installer checks the env file (the installed one, else the example it is
about to copy) for an active `KEY=` line of each key, and appends one when there is none:

- **Never overwritten.** An active line, an empty value included, is never changed, and an
  option for that key is ignored with a warning. A commented line does not count as a value.
  The rest of the file is untouched. Re-running the installer appends nothing a second time.
- **Option.** `--tenant-state-dirs <dirs>`: absolute directories separated by spaces,
  characters `A-Za-z0-9._/-` only, as ONE argument. `--control-plane-repos <repos>`: image
  repositories separated by spaces, no tag or digest. `""` writes the key empty (explicitly
  none). An invalid value exits 2 before anything is written. An option skips detection for
  its key.
- **Detection of the tenant state dirs.** Every existing directory that holds a regular
  `tenants.tsv`, from these sources in order, each physical directory once: the deploy tree
  the installer runs from (`host/../tenant/state`); `TENANT_STATE_DIR` and
  `TENANT_PLATFORM_DIR` (`<dir>/tenant/state`) in `/etc/rpg-mmo/tenant-backup.env`, read as
  data; `/opt/rpg-mmo/deploy/tenant/state`; and runner checkouts
  `/home/*/actions-runner*/_work/*/*/backend/deploy/tenant/state`. A directory with
  characters outside `A-Za-z0-9._/-` is skipped with a message.
- **Detection of the control-plane repositories.** The images of the `control-plane`
  service of the `hp-control-plane` compose project (not its database service), from a
  read-only `docker ps -a`, with tag and digest cut; an ID-only image is skipped. This also
  runs in a dry run and with `--root`. The installer stays read-only towards Docker.
- **Nothing detected** appends nothing for that key and prints why; the built-in default then
  applies (the default tenant path, an empty control-plane list) and the message names the
  option to use.
- **What it prints**, one `env:` line per key: `env: <KEY>=<value> (detected)`,
  `env: <KEY>=<value> (option)` or `env: <KEY>=<value> (operator value kept)`, then
  `env: installed`, `env: updated`, `env: would be installed|updated (dry run)` or
  `env: kept (exists, never overwritten)`. `--dry-run` prints the same choices and writes
  nothing. The file is written once, through a temporary file and a rename, and carries a
  `# Set by install-disk-hygiene.sh (detected|option).` comment above each appended line.
- After the run, `grep -E '^DISK_HYGIENE_(TENANT_STATE_DIRS|CONTROL_PLANE_REPOS)=' /etc/rpg-mmo/disk-hygiene.env`
  shows the active values. The next timer run reads them; no restart is needed.

Tests: `tests/test_disk_hygiene_install.py`.

**dockerd is never restarted by the installer, and you must not restart it on the shared
VM.** `live-restore` is off, so a dockerd restart stops or restarts every container
(tenants, CI, monitoring). The `daemon.json` log options apply only to containers created
after the next planned dockerd restart. Until then, the script's log truncation
(`CONTAINER_LOG_MAX`) is the cap for existing containers.

**Run by hand.**

```bash
sudo rpg-disk-hygiene                              # dry run (default): changes nothing
sudo systemctl start rpg-disk-hygiene.service      # real run, same as the timer
journalctl -u rpg-disk-hygiene.service -n 5 -o cat # read the summary line
```

A real run is also `sudo rpg-disk-hygiene --apply`. Under a hold, the run skips. If the
hold is yours and you have confirmed that nothing else is measuring, run once with
`sudo env DISK_HYGIENE_HOLD_FILES= rpg-disk-hygiene --apply` (an empty value disables the
hold check for that one run only; do not put it in the env file). Never do this under
another task's hold.

**Read the summary.** One line, counts and sizes only, no image names or paths:

```
disk-hygiene: mode=apply held=0 use_before=90% use_after=84% avail_before=2.9G avail_after=4.5G build_cache_records=48 images_removed=40 images_rm_failed=0 images_kept_in_use=3 images_kept_newest=6 images_kept_other_tags=34 rootless_daemons=1 runners_idle=2 runners_busy=1 runner_entries_removed=3 journal_max=200M images_kept_rollback=2 buildx_builders=2 container_logs_over_cap=1 container_logs_truncated=1
```

This is a shape example: the first keys keep the values of the 2026-12-17 run, and the keys
added on 2026-12-24 are appended at the end, so a parser of the older line keeps working.
The new keys: `images_kept_rollback` (rollback image IDs kept), `buildx_builders` (buildx
`docker-container` builders pruned), `container_logs_over_cap` (logs above
`CONTAINER_LOG_MAX`) and `container_logs_truncated` (logs truncated; in dry run
`container_logs_would_truncate`).

The unused-image step adds, after those: `unused_images_removed` (in dry run
`unused_images_would_remove`), `unused_images_kept_in_use`, `unused_images_kept_newest`,
`unused_images_kept_young`, `unused_images_kept_excluded` and `unused_images_rm_failed`
(`unused_images_kept_rollback` is at the end of the line, below).
The estimate keys follow: `est_free_total`, `est_images`, `est_build_cache`, `est_journal`,
`est_container_logs` and `est_runner`. Each is a size such as `1.2G` (`4.8M` below 1 GiB, so a small
estimate does not read `0.0G`), or `?` when it could
not be read (an unknown part is left out of `est_free_total`; an estimate never fails the
run). Both modes compute them before deleting anything.

The keep set and the alert add the last keys: `images_kept_tenant`, `images_kept_control_plane`
(IDs the tenant and control-plane rules add), `tenant_refs_unresolved`, `tenant_state_dirs_read`,
`tenant_state_failed`, `images_kept_by_rule` (IDs an image step skipped because of a rule),
`dangling_mode` (`none`, `bulk`, `per-id`, `skipped`), `dangling_removed` (in dry run
`dangling_would_remove`), `dangling_kept`, `dangling_rm_failed`, `disk_alert` and
`disk_alert_reason`. The s31 follow-up appends, at the very end: `unused_images_kept_rollback`
(rollback IDs of other repositories kept), `rootless_skipped_busy` (rootless daemons skipped
because a `Runner.Worker` runs or `pgrep` failed) and `rootless_pruned` (in dry run
`rootless_would_prune`).

**Dry run: how much would it free.** A dry run prints one extra line before the summary:

```
disk-hygiene: dry run would free about 4.1G (images 2.3G, build cache 1.0G, journal 0.2G, container logs 4.8M, runner dirs 0.2G; images is an upper bound, shared layers)
```

Read `images` as an upper bound: each image is counted at its full size, so layers shared
with an image that stays are counted too, and the real gain is lower. The build cache part is
the sum of the sizes of the reclaimable records of `docker buildx du --filter until=<age>`
(`BUILD_CACHE_AGE`; buildx prints no total when a filter is set, so the rows are summed). A
shared record shows its size with a trailing `*` (for example `1.2GB*`); the `*` is ignored and
the record is counted in full, so like `images` the build cache part is an upper bound. It
covers the system builder's age-based prune only: the `BUILD_CACHE_MAX` cap and
`docker-container` builders may free more, and records that share layers with images are
counted in both parts. The other parts are read from the daemon (`journalctl --disk-usage`
above `JOURNAL_MAX`, log sizes, stale runner entries). Run it by hand with `sudo rpg-disk-hygiene` (no `--apply`); it
changes nothing.

`held=1` means it skipped. `images_*` count image IDs, not tags. `images_rm_failed` above 0
means a removal was refused (for example a container was created after the scan); it does
not abort the run, but it counts in `step_failures` and the run exits 3. So does `images_step_skipped=1` in `--apply` (container or image lookup failed, no image removed). `runners_busy` above 0 means those runner workspaces were left alone. In
dry run the counts are `would_` counts (`mode=dry-run`). Exit codes:

| Code | Meaning |
|------|---------|
| 0 | Done with no failed step, or skipped under a deploy hold, or skipped because another run holds the lock |
| 1 | The system Docker daemon is unreachable, or a runner unit the run stopped did not restart (wins over 3) |
| 2 | Usage or configuration error, including no `flock` binary or an unopenable lock file in `--apply` mode (nothing was changed) |
| 3 | The run finished but at least one step failed (`step_failures` above 0: a Docker prune, an image or workspace removal, a rootless prune or the journal vacuum) |
| 4 | `--apply` only: every step succeeded, but the disk is still low (`disk_alert=low`). A dry run never exits 4 |

When several apply, the order is 2, 1, 3, 4. A non-zero code fails `rpg-disk-hygiene.service` (the unit has no `SuccessExitStatus=`), so
`systemctl --failed` and `journalctl -u rpg-disk-hygiene.service` show it. A missing rootless
socket, runner directory or `journalctl` is skipped, not an error.

**Single-instance lock.** `--apply` opens `DISK_HYGIENE_LOCK_FILE` (default
`/run/rpg-disk-hygiene.lock`, a tmpfs file, so it is gone after a reboot) and takes
`flock -n` on it before any deletion or runner stop. It holds the lock until the process
exits, which includes the final runner restart. If another run holds it, the script prints
`disk-hygiene: skipped, another run holds the lock` and exits 0 without touching anything;
the other run is either the timer or a manual run, and it finishes the work. A dry run takes
no lock. Do not delete the lock file to force a run: the lock lives on the open file, not on
the path.

**Read-only probe (`rpg-disk-hygiene-probe`).** Source
`backend/deploy/host/disk-hygiene-probe.sh`, installed as
`/usr/local/sbin/rpg-disk-hygiene-probe`. It changes nothing, takes no lock, ignores the
deploy hold and runs no `docker` command, so it is safe at any time. It prints
`[section]` header lines followed by `key=value` lines:

- `[install]`: whether the service unit, timer unit, script and probe files are present;
  `timer.*` keys (`LoadState`, `UnitFileState`, `ActiveState`, `LastTriggerUSec`,
  `NextElapseUSecRealtime`) and `service.*` keys (`Result`, `ExecMainStatus`,
  `ExecMainExitTimestamp`, `ActiveState`) from `systemctl show`; `script_sha256_vs_source`
  (`match`, `differ` or `unknown`; set `DISK_HYGIENE_PROBE_SOURCE` to the checkout copy of
  `disk-hygiene.sh` to compare).
- `[last_run]`: `last_summary` (the newest `disk-hygiene: mode=` line of the journal),
  `last_exit_status` and `last_result`.
- `[df]`: `df_avail_bytes` and `df_use_pct` of `DISK_HYGIENE_PROBE_DF_PATH` (default `/`).
- `[local]`: for each home, `du -x -B1 --max-depth=3` of `<home>/.local`, biggest first, the
  top `DISK_HYGIENE_PROBE_TOP` (25) rows per home as
  `row home=~N size_bytes=... depth=... regenerable=... path=...`.

A value it cannot read prints `unknown`; the exit code is 0, or 2 for a usage error. The
probe reads **names and sizes only**: `du` reads directory metadata, and the only file data
it reads is the `sha256` of the installed script. It never opens a file under a home
directory. Homes print as labels (`~1`, `~2`, in the order probed), never a path or user
name, and `path=` is relative to `.local`, with control characters replaced by `?`.

The `regenerable` column marks what a row is:

| Value | Meaning | Matches (relative to `.local`) |
|-------|---------|--------------------------------|
| `yes` | A cache the tool rebuilds on demand: removing it costs only time | `share/pnpm`, `share/virtualenvs`, `share/pipx`, `share/uv`, `lib/python*/site-packages`, `share/Trash`, `state/*/logs` (and below) |
| `docker` | A container engine data root: prune it with the engine, never `rm` | `share/containers/storage`, `share/docker` (and below) |
| `no` | Everything else, including parents such as `share`: unknown content, look before touching | |

The probe only reports. Deleting anything it lists is a separate owner decision.

**Operator procedure.**

1. Run the probe, then a dry run, and read both:
   ```bash
   sudo rpg-disk-hygiene-probe
   sudo rpg-disk-hygiene
   ```
2. In the summary line, check `disk_alert`, the `dry run would free about` line,
   `tenant_state_failed` (must be `0`: otherwise the image steps are skipped, fix the
   unreadable state first), `tenant_refs_unresolved`, `images_kept_tenant`,
   `images_kept_control_plane`, `unused_images_kept_rollback`, `rootless_skipped_busy`,
   `rootless_would_prune` and `*_would_remove`. A host with `hp-control-plane` must have
   `images_kept_control_plane` above `0` once `DISK_HYGIENE_CONTROL_PLANE_REPOS` is set; the
   installer sets it, so check the two active lines in `/etc/rpg-mmo/disk-hygiene.env` after
   the install (`grep -E '^DISK_HYGIENE_(TENANT_STATE_DIRS|CONTROL_PLANE_REPOS)='`) and fix
   them by hand only when the detected value is wrong. `rootless_skipped_busy` above `0`
   means a runner job was running and the rootless daemons kept their images this run.
3. Only then, in a window the run lead grants and under your own deploy hold, run
   `sudo rpg-disk-hygiene --apply` (or start the service) and read the summary again.
   Exit 4 means the cleanup worked but the disk is still low: free space by an owner
   decision (see below), do not repeat the run.

Installing or updating the script on the VM (the env detection included), and any `--apply`
run there, are human-gated steps. A worker session must not run them.

**Limitations.**

- `backend/deploy/aws/bootstrap/templates/disk-hygiene.env.example` is a second copy of the
  env example that lacks the keys added here (`TENANT_STATE_DIRS`, `CONTROL_PLANE_REPOS`,
  `ALERT_MIN_FREE`, `ALERT_MAX_USE_PCT`, `TEXTFILE`, `ROOTLESS_IMAGE_AGE_HOURS`, and the
  `UNUSED_IMAGE_AGE_DAYS` default of 1). A host bootstrapped from it runs on the defaults
  until the file is updated (follow-up); the installer still appends the first two keys.
- The installer detects only what exists when it runs: a tenant state directory created, or an
  `hp-control-plane` container started, after the install is not picked up until the
  installer runs again or an operator edits the active line (the installer never changes an
  active line). A control-plane container that was removed is not detected (a stopped one is,
  `docker ps -a`): pass `--control-plane-repos`.
- A CI job can start between the `Runner.Worker` re-check and the rootless prune. `image prune
  -a` never removes an image a container uses, but an image that was pulled and not yet run
  can be removed; the job pulls it again.
- The rootless image prune does not enter the `est_*` estimates. A daemon is skipped while its
  configured user's `Runner.Worker` runs or when that user's worker check fails; a host with
  permanently busy workers for every configured rootless user never gets that daemon pruned.
- The tests (`tests/test_disk_hygiene.py`, `tests/test_disk_hygiene_install.py`) are
  Linux-only: they run the shell scripts. On Windows run them in WSL.
- The probe lists sizes; it does not free anything, and `.local` is not part of the timer's
  cleanup.

**If the disk alert fires.** Run the timer by hand (above) first. If `use_after` is still
over 80%, find what grew (`docker system df`, `sudo du -xh --max-depth=1 /var /home | sort -h`)
before deleting anything by hand; never prune volumes without a backup (section 8).

**2026-12-24 retention fix.** The root filesystem filled again (88% used, 5.9 GB free) with
the timer installed and running. Four causes: the 2-day image age kept every CD image
(`images_removed=0`), one container log reached 1.3 GB with no cap, the buildx
`docker-container` builders of the rootless daemon held about 3.3 GB of cache that no prune
reached, and `_diag` shared the 7-day workspace age. The script and installer now do what
this section describes. Measurements, commits, tests and the apply record:
[drills/2026-12-24-vm-disk-retention.md](drills/2026-12-24-vm-disk-retention.md).

**First run (2026-12-17).** Two real runs on the VM, each under the deploy hold of the
task that owns this timer, no runner job active.

- 00:11Z, first script revision: 91% before and after, about 6 MB freed. That revision
  matched images by tag, so it only untagged 11 commit-SHA tags whose layers other tags
  still used. The script now groups images by ID and prunes images before build cache.
- 00:31Z, current script (`--apply`, own hold only):

| | Before | After |
|-|--------|-------|
| `df /` use % | 93% | 92% |
| `df /` available (bytes) | 2,338,271,232 | 2,413,387,776 (+75 MB) |
| `docker system df` images (total / reclaimable) | 81, 8.472 GB / 1.357 GB | 48, 8.37 GB / 1.481 GB |
| `docker system df` build cache (size / reclaimable) | 53, 2.282 GB / 261.8 MB | 52, 2.282 GB / 463.5 MB |
| Running containers / named volumes | 26 / 38 | 26 (same IDs) / 38 |

Summary line: `images_removed=33 images_kept_newest=6 images_kept_young=15
images_kept_other_tags=10 runners_idle=3 runners_busy=0 runner_entries_removed=0
step_failures=0`. The real run freed little because almost nothing was past the age
limits: the 33 removed image IDs share most layers with the kept ones, all build cache was
younger than 72 h and shared with images, and no runner workspace was older than 7 days.
The timer keeps the disk from growing further; it does not get the VM below 80% by itself.
Where the space is (2026-12-17, `du -xsh`): `/var/lib/containerd` 8.7 GB (image store),
`/home/ghrunner` 6.3 GB (2.5 GB `~/.local/share` with the rootless Docker data, 0.8 GB
`~/.cache` including 0.7 GB Playwright browsers, 2.1 GB in two runner directories),
`/usr` 2.7 GB, `/var/lib/docker` 1.4 GB, `/home/gha-runner` 1.0 GB. Getting under the
80% warning needs an owner decision (a larger boot volume, or removing tools or images
the timer must not touch); see "If the disk alert fires" above.

### Burn-in collector (timer)

`rpg-burn-in-collect.timer` runs `rpg-burn-in-collect` (source `backend/deploy/host/burn-in-collect.sh`)
at minute 7 of every hour, UTC (`Persistent=true`, up to 60 s random delay). Each run appends **one
JSON line** to `/var/lib/rpg-burn-in/snapshots.jsonl`: host boot id, uptime and disk and memory
percentages; for every container (`docker ps -a`) its name, id, compose project, state, `RestartCount`,
`StartedAt` and `OOMKilled`; the result of the backup, disk-hygiene and tenant-backup service units; a
Nakama health probe; Prometheus target and alert counts; and the existence of the deploy hold files. It
writes counts, names and timestamps only: no address, URL, environment value or command line. A probe
that fails is recorded as an error code and the run still appends its line. Only an unwritable log makes
the run exit non-zero.

If Docker inspect fails while a short-lived container is removed, the collector re-lists and retries
once. A persistent `docker_ps` or `docker_inspect` error means the analyzer skips that row's container
diff and OOM scan and compares the next valid snapshot to the last valid one; host reboot detection
continues. Existing OOM flags at the first valid snapshot are information; subsequent OOM events are
counted only on a new flag or changed finish time. Service timestamps are collected with `TZ=UTC` and
`LC_ALL=C` even if the host uses another timezone or locale.
Rejected container names become stable `redacted-<12-hex-id>` placeholders with the error code
`container_name_redacted`. The analyzer counts and skips invalid individual container entries without
discarding the host, probe or valid-container evidence. A changed `StartedAt` on the same id is a start
event even if Docker has reset `RestartCount` to zero.

It reads and changes nothing on the stack, and it restarts no container. The evidence directory
`/var/lib/rpg-burn-in` is root-owned, mode 0750.

The timer exists for one purpose: the seven-day burn-in. The pre-registered record, with the pass rules,
the definition of a planned restart and the phase-2 procedure, is
[`../../docs/measurements/2026-12-17-burn-in.md`](../../docs/measurements/2026-12-17-burn-in.md). The
analysis is `backend/deploy/host/burn-in-analyze.py`.

**Install** (from a checkout on the VM; idempotent; the env file is copied only when absent, so write the
registration first):

Commit the pre-registration before installing. Its START must be strictly before 08:00 UTC or
strictly after 18:00 UTC; leave margin (before 07:30 or after 18:30) for the immediate first snapshot.
Check `date -u +%Y-%m-%dT%H:%M:%SZ` before starting the installer.

```bash
sudo install -d -m 0755 /etc/rpg-mmo
sudo cp backend/deploy/host/burn-in.env.example /etc/rpg-mmo/burn-in.env   # then set BURN_IN_ID
sudo bash backend/deploy/host/install-burn-in-collect.sh --dry-run          # show what would change
sudo bash backend/deploy/host/install-burn-in-collect.sh
```

The installer copies the script to `/usr/local/sbin/rpg-burn-in-collect` and the units to
`/etc/systemd/system/`, runs `systemctl daemon-reload`, enables the timer and starts the service once, so
the first snapshot exists at once. The time of that first snapshot is the burn-in START.

**Check:**

```bash
systemctl list-timers rpg-burn-in-collect.timer
sudo tail -n1 /var/lib/rpg-burn-in/snapshots.jsonl | python3 -m json.tool
journalctl -u rpg-burn-in-collect.service -n 5 -o cat
```

The last line should be less than 1 h old and its `collector.errors` list should be empty. A
`collector.errors` entry is a short code (for example `docker_inspect` or `prometheus_alerts`), never raw
output. A line with `"nakama_health":"fail"` is data, not a collector fault.

For phase 2, wait at least 30 min after END before fetching workflow evidence. Runs with an empty
conclusion leave R1 INCOMPLETE; fetch and analyze again after they finish. Operator-declared planned
windows longer than 2 h are reported and ignored by the analyzer. The full procedure is in the record.

**Uninstall** (after the burn-in; the log and the env file are kept on purpose):

```bash
sudo bash backend/deploy/host/install-burn-in-collect.sh --uninstall
```

It disables the timer, stops the service and removes the units and the script. Delete
`/var/lib/rpg-burn-in` only after the results of the burn-in are committed.

## 12. CD to this VM

The `test-cloud` GitHub Environment deploys `develop` to this VM through
`.github/workflows/cd.yml`: a self-hosted runner on the VM runs the same
`db-migrate` / `deploy` / `post-deploy-smoke` jobs the other environments use.
**A push to `develop` now deploys here automatically** whenever the repository
variable `TEST_CLOUD_ENABLED` is `true` (repository variable `DEVELOP_TARGET`
defaults to `test-cloud`; no `dev` runner exists). The Environment's required
reviewer was removed by the owner on 2026-12-14, so a develop push deploys without
approval, and a newer push supersedes a running or queued one. A measurement task can block the deploy
with a hold file, see [Measurement deploy hold](#measurement-deploy-hold).
Why a runner and not SSH, the guard and the variable semantics are in
`CICD.md`, section "test-cloud: CD to the cloud test VM". This section is the
owner's checklist.

**Set up on the VM on 2026-12-10 (ClickUp C3).** Every owner step below was done
on the cloud test VM. The record, including what the first run found, is in
[First run on the VM](#first-run-on-the-vm-2026-12-10) at the end of this section.
The VM is **AWS EC2** (m7i-flex.large, `ap-southeast-2`, security group
`rpg-test-sg`), Ubuntu 24.04.5. The SSH key used for it is named `oracle_a1`; the
name is historical and does not mean the VM is on Oracle Cloud.

The CD stack differs from the manual stack of §1-§11:

| | Manual stack (§1-§11) | CD stack (`test-cloud`) |
|---|---|---|
| Updated by | `git pull` + `./stack.sh up` by hand, or, when the owner enables `META_DEPLOY_ENABLED`, the `deploy-meta` job of `cd.yml` (fast-forward + `./stack.sh up`) | `cd.yml` on the runner (bundle sync) |
| Directory | `~/rpg-mmo-server/backend/deploy` | `/opt/rpg-mmo-test-cloud` |
| Compose project / container prefix | `rpg-mmo-meta` / `rpg` | `rpg-mmo-test-cloud` / `rpg-tc` |
| Client ports | 8000/tcp, 7350/tcp, 9000/udp; HTTPS content/status via §13 | 8030/tcp, 7380/tcp, 9230/udp; 9131/tcp is loopback-only |
| Secrets | `.env` on the VM (§4) | GitHub Environment secrets; `deploy/.env` is rewritten by every deploy |
| TLS, second map server | Yes (`TLS_DIR`, §13; `gameserver-dotnet-map02` from the override file) | No: `cd.yml` loads only `docker-compose.yml` |
| Monitoring profile | On (§0 "Monitoring baseline") | Off (`MONITORING_ENABLED=false`, see step 5) |

**How CD updates the manual stack.** Both stacks run side by side and CD updates
both from `develop`, but never through the same route. The `test-cloud` stack gets
the bundle deploy (`db-migrate`, `deploy`, `post-deploy-smoke`). The manual stack
(`rpg-mmo-meta`) gets the optional `deploy-meta` job, which runs after a green
`test-cloud` deploy **and** smoke in the same run. Pointing the bundle deploy at the
manual stack was analysed and rejected, because it cannot be done without weakening
the isolation guards or breaking the manual stack. `deploy-meta` answers each of
the five reasons by not using the bundle path at all:

1. *`environments.tsv` reserves the manual identity for the `dev` row, and
   `preflight-isolation.sh` compares every row regardless of host.* The bundle
   deploy keeps its own identity (`rpg-mmo-test-cloud`, `rpg-tc`, `/opt/rpg-mmo-test-cloud`),
   so the guard and the `dev` row are unchanged. `deploy-meta` does not resolve an
   `environments.tsv` row: the wrapper checks project `rpg-mmo-meta`, prefix `rpg`
   and the compose-project labels of both database containers itself.
2. *`cd.yml` syncs into `bin`, `deploy`, `scripts`, `run` and `logs` and `rm -rf`s
   `deploy/monitoring` and `deploy/db`, which would overwrite tracked files in the
   git checkout.* `deploy-meta` does no bundle sync. It runs
   `git merge --ff-only <built-sha>` in the checkout, and refuses tracked
   modifications, a detached HEAD, a branch other than `develop`, a divergent
   checkout and a commit outside `origin/develop`. It never resets, stashes or cleans.
3. *`deploy/.env` is regenerated from the Environment and only `docker-compose.yml`
   is loaded, which would lose the TLS overlay, map02 and `STACK_ADVERTISE_HOST`.*
   The existing `backend/deploy/.env` is required and kept as is. The wrapper runs
   `stack.sh up`, so the local compose override (map02) and both TLS overlays
   (from `TLS_DIR` in that `.env`) stay selected. It also refuses an absent or empty
   `GAMESERVER_CONTENT_BIND`, to keep the studio-hub content route (section 5).
4. *`gha-runner` cannot write into `/home/ubuntu`.* The job does not give it write
   access. It calls the root-owned `/usr/local/sbin/rpg-meta-deploy` through one
   sudoers rule that runs it **as `ubuntu`** (never root), with exactly three
   arguments: the full built SHA, the checkout path and the hold path. Host
   settings come only from the root-owned `/etc/rpg-meta-deploy.conf`.
5. *Every CD run would recreate the containers testers are connected to.* Not
   solved, only controlled: the job is off unless `META_DEPLOY_ENABLED` is exactly
   `true`, it backs up both manual databases first (a failed dump stops the job
   before the checkout update and `up`), and the measurement deploy hold stops it
   (see [Measurement deploy hold](#measurement-deploy-hold)). Expect the manual
   containers to be recreated by a `develop` push when the gate is on.

`deploy-meta` never touches studio-hub or any other compose project, never runs
`compose down`, and does not roll back: after a failure past the fast-forward the
checkout keeps the new commit for inspection. Do not update the manual stack by
hand while a CD run is in progress. Mechanics, the job graph and failure reporting:
`CICD.md`, "Manual meta stack after test-cloud".

**Side effect of sharing one Docker daemon:** the CD image build tags
`rpg-mmo/gateway:dev` and `rpg-mmo/gameserver-dotnet:dev`, the same tags the
manual stack's `.env` uses (`GATEWAY_IMAGE`, `GAMESERVER_IMAGE`). Running
containers are not affected. A manual-stack container recreated **without**
`./stack.sh up` (which rebuilds and retags) starts from the image CD built last.
Use `./stack.sh up` on the manual stack, not a bare `docker compose up`.

### Owner steps

Do them in this order. Steps 1-3 happen on the VM, 4-6 and 8 in GitHub, 7 at the
provider.

1. **Free the VM from the manual stack (or accept the RAM cost).** To retire it:
   `./stack.sh down` in `~/rpg-mmo-server/backend/deploy` (keeps volumes; add
   `--wipe` only after a backup, §8, §10). Keeping it running is allowed because
   the ports, project name and container names are disjoint, but the NativeAOT
   image build in step 9 needs the memory (§0). On 2026-12-10 the manual stack
   (with monitoring) and the unrelated `studio-hub-*` stack stayed up: before the
   first run the host had 5695 MiB available and 5.7 GB free on `/`; with the
   CD data tier up (postgres, postgres-game, redis, nakama) it was 5529 MiB and
   6.2 GB. Check `df -h /` first: the image build needs a few GB, and
   `docker builder prune -f` frees build cache.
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
3. **Create the runner group, then register the runner into it.** The runner is
   registered at the **organization** level so that it can sit in a runner group;
   a repository-level runner cannot be put in a group. The group is what keeps
   code from a fork pull request off this VM (see "Security check" below).
   Creating a custom group and restricting it to one workflow both worked on
   the organization's **Free** plan on 2026-12-10.

   ```bash
   # Group: this repository only, and only cd.yml from develop.
   gh api -X POST orgs/Cuvara/actions/runner-groups -f name=test-cloud -f visibility=selected
   echo '{"allows_public_repositories":true,"restricted_to_workflows":true,
     "selected_workflows":["Cuvara/rpg-mmo-server/.github/workflows/cd.yml@refs/heads/develop"]}' \
     | gh api -X PATCH orgs/Cuvara/actions/runner-groups/<group-id> --input -
   gh api -X PUT orgs/Cuvara/actions/runner-groups/<group-id>/repositories/$(gh api repos/Cuvara/rpg-mmo-server --jq .id)
   ```

   `allows_public_repositories` must be `true` (the repository is public; the
   `Default` group has it `false`). Then, on the VM, as `gha-runner`, download the
   current `actions-runner-linux-x64-<version>.tar.gz` into
   `/home/gha-runner/actions-runner` and check its SHA-256 against the release notes
   of `actions/runner` (the asset `digest` in the releases API gives the same
   value). Register with a one-time token (valid one hour), piped over SSH so it
   is never printed or written to a file:

   ```bash
   gh api -X POST orgs/Cuvara/actions/runners/registration-token --jq .token \
     | ssh ubuntu@<vm-ip> 'read -r T; sudo -u gha-runner -H bash -c "cd ~/actions-runner &&
         ./config.sh --unattended --url https://github.com/Cuvara --token \"\$1\" \
           --runnergroup test-cloud --name <vm-name> \
           --no-default-labels --labels self-hosted,test-cloud --work _work" _ "$T"'
   ```

   `--no-default-labels` drops `Linux` and `X64`, so the runner has exactly
   `self-hosted` and `test-cloud`, the labels `resolve` emits. Then install it as a
   service. `/home/gha-runner` is mode 0750, so `ubuntu` cannot `cd` into it: run
   the service commands through `sudo bash -c` (the service itself runs as
   `gha-runner`):

   ```bash
   sudo bash -c 'cd /home/gha-runner/actions-runner && ./svc.sh install gha-runner && ./svc.sh start && ./svc.sh status'
   ```

   Check Settings → Actions → General: keep "Require approval for all outside
   collaborators" for fork pull request workflows (API:
   `repos/Cuvara/rpg-mmo-server/actions/permissions/fork-pr-contributor-approval`
   returns `all_external_contributors`).
4. **Create the GitHub Environment `test-cloud`** (Settings → Environments → New
   environment). **Required:** add a deployment branch policy that allows
   `develop` only, and enable it **before** step 8 sets `TEST_CLOUD_ENABLED=true`.
   Required reviewers are recommended. The runner in step 3 is persistent (a weaker
   posture than the JIT runners in `RUNNER.md`): without the branch policy, anyone
   with write access could dispatch `cd.yml` from a branch with a modified
   workflow and run code on this VM (docker group = root; `deploy/.env` holds every
   secret). This risk is accepted only because the VM is a disposable test host
   with no production data or credentials. The auto-deploy job dispatches with
   `--ref develop`, so the branch policy does not block it. With the API (done
   this way on 2026-12-10, required reviewer = the owner, as on `dev`):

   ```bash
   echo '{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true},
     "reviewers":[{"type":"User","id":<owner-user-id>}],"prevent_self_review":false}' \
     | gh api -X PUT repos/Cuvara/rpg-mmo-server/environments/test-cloud --input -
   gh api -X POST repos/Cuvara/rpg-mmo-server/environments/test-cloud/deployment-branch-policies \
     -f name=develop -f type=branch
   ```

   With a required reviewer, **each** job bound to the Environment (`Back up
   databases`, then `Deploy to test-cloud`) waits in `waiting` until approved in
   the run page, or with
   `gh api -X POST repos/Cuvara/rpg-mmo-server/actions/runs/<run-id>/pending_deployments`
   and body `{"environment_ids":[<env-id>],"state":"approved","comment":"..."}`.
   `TEST_CLOUD_AUTO_DEPLOY` runs wait for that approval too.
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
   | `BIND_INTERNAL` | `127.0.0.1` (default) |
   | `INTERNAL_BIND_ALLOW` | unset/empty on test-cloud |
   | `GAMESERVER_CONTENT_BIND` | unset/empty; inherits `BIND_INTERNAL`, so 9131 stays loopback-only |
   | `GRAFANA_BIND` | `127.0.0.1` |
   | `MONITORING_ENABLED` | `false` while the manual stack runs monitoring (below) |

   - **`MONITORING_ENABLED=false` is required while the manual stack has its
     monitoring profile on** (§0). With monitoring on, the CD deploy cannot start:
     `PROMETHEUS_PORT` `9093` of this row equals the manual stack's Alertmanager
     port (`127.0.0.1:9093`), which the isolation preflight rejects, and `cd.yml`
     never writes `ALERTMANAGER_PORT` into `deploy/.env`, so the CD stack's own
     Alertmanager would also take the compose default `9093` and collide with its
     own Prometheus. The fix (an `ALERTMANAGER_PORT` per environment in `cd.yml` and
     `environments.tsv`) is a follow-up; it also affects dev, staging and
     production, which share one host and all default Alertmanager to `9093`.
     With monitoring off, `GRAFANA_ADMIN_PASSWORD` is not required, and `3004`,
     `9093`, `4347`, `4348` and `3130` are not published.
   - Git Bash on Windows rewrites a value that starts with `/` into a Windows path
     (`/opt/...` became `C:/Program Files/Git/opt/...`). Set `RPG_DEPLOY_DIR` with
     `MSYS_NO_PATHCONV=1 gh variable set RPG_DEPLOY_DIR --env test-cloud ...` and
     read it back with `gh variable list --env test-cloud`.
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

   On 2026-12-10 the secrets were **copied from the manual stack's `.env`** instead
   of generated, piping each value over SSH into `gh secret set` so it is never
   printed or written to a local file:

   ```bash
   ssh ubuntu@<vm-ip> "grep '^JWT_SECRET=' ~/rpg-mmo-server/backend/deploy/.env | tail -1 | cut -d= -f2- | tr -d '\n'" \
     | gh secret set JWT_SECRET --env test-cloud --repo Cuvara/rpg-mmo-server
   ```

   Set that way: `JWT_SECRET`, `JOIN_TOKEN_SECRET` (checked to differ),
   `POSTGRES_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`, `GRAFANA_ADMIN_PASSWORD`,
   `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`. Not set, because they are empty or
   absent in that `.env`: `REDIS_PASSWORD` (the CD Redis then runs without a
   password; it is published on `6409`, which stays closed at the provider),
   `TRANSPORT_KEY`, `ALERTMANAGER_DISCORD_WEBHOOK_URL`. Sharing the secrets means
   a client configured for the manual stack (same `NAKAMA_SERVER_KEY`) also
   works against the CD stack's ports.

7. **Security group (inbound) for the CD stack.** Replace the §5 table with:

   | Port | Proto | Source | Why |
   |------|-------|--------|-----|
   | 22 | TCP | operator IP `/32` only | SSH |
   | 8030 | TCP | testers' addresses | gateway |
   | 7380 | TCP | same | Nakama |
   | 9230 | **UDP** | same, **and the VM's own Elastic IP `/32`** | gameplay (KCP) |

   Nothing else inbound: in particular `5462`, `5463`, `6409`, `7379`, `7381`,
   `9130`, `9131`, `9132`, `3004` and `9093` stay closed. (Grafana is on loopback through
   `GRAFANA_BIND`.) The runner needs no inbound rule: it connects outbound only.
   The Elastic IP rule is needed because the post-deploy smoke test runs **on the
   VM** and dials `GAMESERVER_PUBLIC_ADDR`, the Elastic IP; those UDP packets leave
   through the internet gateway and come back, and without the rule the smoke join
   times out. `ufw` does not protect published Docker ports (§5): the provider
   security group is the control.

   **State on 2026-12-10** (security group `rpg-test-sg`,
   `sg-028ae3cac9bf9e296`): only the self rule was added, rule
   `sgr-025305820237ecb66`, `9230/udp` from `16.178.84.194/32`. The tester rules
   for `8030/tcp`, `7380/tcp` and `9230/udp` are **not** open on
   purpose: add them when testers start using the CD stack. Before that, a
   connect from outside to `8030/tcp` times out even with a listener on the port
   (checked with a temporary `nc -l 8030` on the VM).
8. **Turn the path on (repository variables).** Settings → Secrets and variables →
   Actions → Variables → Repository variables (not the Environment):
   - `TEST_CLOUD_ENABLED` = `true`. Until it is exactly `true`, every `test-cloud`
     run (push or dispatch) is skipped with a notice and a summary line, and stays
     green.
   - `DEVELOP_TARGET` is not needed: it defaults to `test-cloud`, so a push to
     `develop` deploys here. Set it to `dev` only when a runner with labels
     `self-hosted`, `dev` exists.
   - `TEST_CLOUD_AUTO_DEPLOY` only matters with `DEVELOP_TARGET=dev` (it chains a
     `test-cloud` deploy after a green `dev` deploy). Leave it unset.
   - `DEPLOY_HOLD_FILE`: repository variable defining the active hold path;
     unset/empty defaults to runner `$HOME/deploy-hold`
     (`/home/gha-runner/deploy-hold`). Once `deploy-meta` is enabled, set it to
     `/var/lib/rpg-deploy-control/deploy-hold` for both stacks (owner step 3 below).
9. **First run (a human decision).**

   ```bash
   gh workflow run cd.yml --repo Cuvara/rpg-mmo-server --ref develop -f environment=test-cloud
   gh run watch --repo Cuvara/rpg-mmo-server
   ```

   The image build on the VM is the slow part (§0). When the run is green, point a
   client at `<elastic-ip>:8030` (gateway) and `<elastic-ip>:7380` (Nakama).
   Port 9131 stays loopback-only: read status on the VM with
   `curl --fail http://127.0.0.1:9131/status`. The CD stack has no public client
   content route. The stock client refuses plain-http content; testers need a
   separately configured HTTPS content/status site (§13) targeting the intended
   stack. The existing StudioHub TLS site targets the manual stack's 9101,
   not test-cloud's 9131; do not change StudioHub as part of this rollout.

### Owner steps: CD for the manual stack (`rpg-mmo-meta`)

**Status:** enabled on the cloud test VM on 2026-12-14 UTC, first run green
([drill record](drills/2026-12-15-meta-cd-enable.md)). The steps stay here for a
rebuilt VM.

Optional, and off until step 5. The implementation never connects to the VM or
dispatches `cd.yml`; the owner does these steps, then the run lead watches the first
`develop` deploy. The full text with the file contents is in `CICD.md`, "Manual meta
stack after test-cloud".

With `META_DEPLOY_ENABLED=true`, incoming develop pushes and dispatches wait for
the active workflow run to finish instead of cancelling it. This lets
`deploy-meta` finish its backup, update, `up` and localhost health check even if
a newer commit arrives. The latest pending run starts afterward; older pending
runs may be superseded. Other refs and meta-disabled runs keep the existing
cancellation behavior. An operator can still cancel manually.

1. **Install the wrapper and its config on the VM**, as `ubuntu` from a clean
   `develop` checkout of `~/rpg-mmo-server`. Set a change hold first, at the path
   that is active **now**: while `DEPLOY_HOLD_FILE` is unset that is the legacy
   `/home/gha-runner/deploy-hold`. Step 3 migrates it to the shared path; clear it
   only after the dry run in step 5. Then:

   ```bash
   # Change hold at the path active now (legacy while DEPLOY_HOLD_FILE is unset).
   # Refuses if a hold already exists: wait for its owner instead.
   sudo -u gha-runner sh -c 'umask 0027; test ! -e "$1" && printf "owner=%s\ntask=%s\nexpires=%s\n" "$2" "$3" "$4" > "$1"' \
     sh /home/gha-runner/deploy-hold '<who>' '<task id>' "$(date -u -d '+90 min' +%Y-%m-%dT%H:%M:%SZ)"
   cd /home/ubuntu/rpg-mmo-server
   git status --short --untracked-files=no
   git branch --show-current                 # must be develop
   git fetch origin develop && git merge --ff-only origin/develop
   sudo install -d -o ubuntu -g ubuntu -m 0700 /var/backups/rpg-mmo-meta
   sudo install -d -o gha-runner -g ubuntu -m 2750 /var/lib/rpg-deploy-control
   sudo install -o root -g root -m 0755 backend/deploy/meta-deploy.sh /usr/local/sbin/rpg-meta-deploy
   sudoedit /etc/rpg-meta-deploy.conf
   sudo chown root:root /etc/rpg-meta-deploy.conf && sudo chmod 0644 /etc/rpg-meta-deploy.conf
   ```

   `/etc/rpg-meta-deploy.conf`:

   ```bash
   META_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server
   META_BACKUP_DIR=/var/backups/rpg-mmo-meta
   META_STACK_ADVERTISE_HOST=<elastic-ip>      # public IP or DNS name, no scheme or port
   DEPLOY_HOLD_FILE=/var/lib/rpg-deploy-control/deploy-hold
   ```

   Reinstall the wrapper by hand whenever `meta-deploy.sh` changes: CD does not
   update its own privileged entry point. `ubuntu` needs Docker access, Git fetch
   access, `bash`, GNU `date`, `realpath`, `flock`, `curl` and Python 3.
2. **Set the bridge variables in the manual `.env`** (`backend/deploy/.env`)
   before the first deploy, so studio-hub's Caddy keeps reaching the content
   listener (section 5; `GAMESERVER_CONTENT_BIND` must not be empty):

   ```dotenv
   GAMESERVER_CONTENT_BIND=192.168.250.1
   INTERNAL_BIND_ALLOW=192.168.250.1
   ```
3. **Move the hold file to the shared directory.** `/home/gha-runner` is mode 0750,
   so `ubuntu` cannot read a hold there. Copy an active hold first, and make sure no
   measurement relies on the old path:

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

   From then on create holds as `gha-runner` with `umask 0027` (file mode 0640).
4. **Add the sudoers rule** with `sudo visudo -f /etc/sudoers.d/rpg-meta-deploy`
   (this line only; the wrapper validates the arguments):

   ```sudoers
   gha-runner ALL=(ubuntu) NOPASSWD: /usr/local/sbin/rpg-meta-deploy *
   ```

   Then `sudo chmod 0440 /etc/sudoers.d/rpg-meta-deploy`,
   `sudo visudo -cf /etc/sudoers.d/rpg-meta-deploy` and `sudo -l -U gha-runner`.
   Without this rule `sudo -n` fails and the job goes red.
5. **Set the repository variables, the gate last** (`TEST_CLOUD_ENABLED=true` is
   also required):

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

   To switch it off, set `META_DEPLOY_ENABLED` to anything but `true`; the manual
   stack then goes back to `git pull` + `./stack.sh up`.

### Measurement deploy hold

A deploy recreates the containers, so one during a load, soak or churn run ruins
the measurement. Before such a run put a **hold file** on the runner host. CD's
`deploy-hold` job reads it (no Environment, so no approval wait) and skips
`db-migrate` and `deploy` while it is valid. **One hold stops both stacks:** the
`deploy-meta` job (the manual `rpg-mmo-meta` stack) needs `deploy-hold` too, re-checks
the same file after its own start, and the wrapper checks it before the fetch and
backup, after the backup and immediately before `up`. A held `deploy-meta` exits
75, which the job records as a successful intentional skip. A hold set after the
fast-forward can leave the manual checkout on the new commit with the containers
unchanged. Mechanics: `CICD.md`, "Measurement deploy hold" and "Manual meta stack
after test-cloud".

The **repository variable `DEPLOY_HOLD_FILE` is the source of the active path**.
When unset/empty it defaults to `$HOME/deploy-hold` of `gha-runner`, normally
`/home/gha-runner/deploy-hold`. Once `deploy-meta` is enabled (owner step 3 above),
set it to `/var/lib/rpg-deploy-control/deploy-hold`, so both `gha-runner` and
`ubuntu` can read it. The commands below resolve that repository variable once;
run them on the VM with authenticated `gh` access to the repository and keep
`hold_file` for the whole measurement. Do not change the variable during the run.
Format, `key=value`
lines: `owner=`, `task=`, `expires=<UTC ISO time>` (for example
`2026-12-14T18:00:00Z`), optional `note=`.

```bash
ssh ubuntu@<vm>
# Resolve the configured path; abort if GitHub cannot be read (no silent fallback).
hold_file=$(gh variable list --repo Cuvara/rpg-mmo-server --json name,value \
  --jq '.[] | select(.name == "DEPLOY_HOLD_FILE") | .value') || exit 1
runner_home=$(getent passwd gha-runner | cut -d: -f6)
test -n "$runner_home" || exit 1
hold_file=${hold_file:-$runner_home/deploy-hold}
printf 'Deploy hold path: %s\n' "$hold_file"

# Set (BEFORE the run starts). Expiry = run length plus margin, never open ended.
sudo -u gha-runner sh -c 'umask 0027; cat > "$1"' sh "$hold_file" \
  <<< $'owner=<who>\ntask=<task id>\nexpires=<UTC ISO time>'

# Check
sudo -u gha-runner cat "$hold_file"
date -u +%Y-%m-%dT%H:%M:%SZ      # compare with expires=

# Clear (when the run ends, also when it fails)
sudo -u gha-runner rm -f -- "$hold_file"
sudo -u gha-runner test ! -e "$hold_file"
```

If a different path is configured but `gha-runner` still has `$HOME/deploy-hold`,
the check fails closed: `held=true` with a warning naming the legacy path, even
when its expiry is past. Inspect both files and reconcile their measurement
owners before removing the legacy hold. Clearing the shared file alone does not
clear that legacy hold.

A hold does **not** stop a deploy already past its approval. A run that was waiting
for approval when the hold was set is refused (red) by the re-check at the start of
`db-migrate` and `deploy`. A held run shows "Deploy HELD by
<owner> for <task> until <expires>" in its summary and does not open or close the
`cd-red` issue. An expired hold is ignored with a warning and the file stays until
someone removes it.

**Preferred way to set the hold.** `deploy-hold.sh set` writes the file exclusively
(it refuses when a hold already exists or `expires` is not in the future), starts
`ci-runner-gate.service` at once instead of waiting for the next 20 s timer tick, and
prints `hold_file=<path>` and `runner_worker_running=yes|no|unknown`:

```bash
# On the VM as ubuntu, from the deploy directory. DEPLOY_HOLD_FILE is the resolved path
# from above. The hold directory belongs to gha-runner, so the file is written as that
# user while the gate trigger (sudo systemctl) runs as the calling sudoer:
DEPLOY_HOLD_FILE="$hold_file" ./deploy-hold.sh set --as gha-runner \
  --owner <who> --task <task id> --expires <UTC ISO time> [--note <text>]
```

Without `--as` the caller writes the file itself (only where it can write the hold
directory).

`--as <user>` writes the hold through `sudo -n -u <user>`. The manual `sudo -u
gha-runner sh -c ...` commands above remain the fallback; the timer then runs the gate
within 20 s. A failed gate trigger is only a warning for the same reason.

**What the CI runner gate does under a hold** (`host/ci-runner-gate`, installed to
`/usr/local/sbin` by `bootstrap.sh`, run by `ci-runner-gate.timer`):

- Each idle `actions.runner.Cuvara.cuvara-vm-*` unit is stopped at once, so it takes no
  new job. Queued jobs wait at GitHub.
- A runner that has its own `Runner.Worker` is **never stopped**. Stopping the unit
  cancels the running job: in actions/runner (commit
  `55f52e57985ab40b2bce0e5747564787525abaae`) `RunnerService.js` `gracefulShutdown`
  sends SIGINT to the listener and `JobDispatcher.ShutdownAsync` cancels the running
  job and signals the Worker. The gate polls every second and stops that unit about 1 s
  after its Worker exits (up to `CI_RUNNER_GATE_MAX_WAIT`, 900 s per run; the next
  timer tick resumes the wait). Each runner is judged alone.
- An unattributable Worker, a `pgrep` error or an empty runner directory counts as busy
  (fail closed: nothing is stopped).
- A job that still starts under a hold is parked by the job-started hook before any
  step runs.
- When the hold is gone the gate restarts the units it paused.

The VM runs this behaviour only after the next normal bootstrap (`bootstrap.sh`
copies `host/ci-runner-gate` and the systemd units); until then the old gate, which
pauses only when no Worker runs at all, is installed.

A job that was already running when the hold was set **keeps running** and still
competes for the host. Hence checklist step 3.

Checklist for measure and server-ops tasks on this VM:

1. Set the hold first, with an `expires=` no later than the run plus a margin. Never
   set a hold without `expires` (it then stays until removed, and `deploy-hold` warns).
   Prefer `deploy-hold.sh set` (above).
2. Read the file back (check command above).
3. Wait until `runner_worker_running=no` (`deploy-hold.sh set` prints it; re-check with
   `pgrep -u ghrunner -x Runner.Worker`, no output and exit 1 means none). Do not start
   the measurement while a Worker runs. Then check for CD runs that started before the hold:
   `gh run list --workflow cd.yml --branch develop --limit 5`. A run that is
   `in_progress` past its approval cannot be stopped by the hold: wait for it or
   cancel it. A run that is `queued` or `waiting` (for approval) is refused by the
   post-approval re-check in `db-migrate` and `deploy` (it goes red, which opens the
   `cd-red` issue); cancel it instead if you want no red run.
4. Run the measurement. Record the hold (owner, task, expiry) in the run record.
5. Clear the hold as soon as the run ends, and confirm the file is gone.
6. If develop moved while the hold was set, the newest push deploys on its own
   after the clear (the held run was skipped, not queued): dispatch
   `gh workflow run cd.yml --repo Cuvara/rpg-mmo-server --ref develop -f environment=test-cloud`
   if the VM should catch up.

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
| Run is green, summary says "deploy skipped: held" | A measurement hold file is valid on the runner host | The summary names owner, task and expiry; read the file (see "Measurement deploy hold"); remove it or wait for `expires` |
| `deploy-hold` job fails | Internal error of `deploy-hold.sh`, or the runner is offline | The job log; the script exits 0 for every hold state, so a red job is a real fault |
| `resolve` fails: `DEVELOP_TARGET` | The variable holds a value other than `test-cloud` or `dev` | Repository variables; delete it or fix the value |
| `deploy` job waits for a runner | Runner offline, or labels are not `self-hosted` + `test-cloud` (a `develop` push targets `test-cloud` by default; the next push cancels the waiting run only while the meta gate is off) | Settings → Actions → Runners; `sudo ./svc.sh status` |
| Deploy fails in "Isolation preflight" | A variable disagrees with the `test-cloud` row of `environments.tsv`, or the manual stack holds a port | The `::error::` names the value; `docker ps` on the VM |
| Deploy fails: `GAMESERVER_PUBLIC_ADDR is not set` | Step 5 skipped it | Environment variables |
| Smoke fails at the game server join | Missing Elastic IP source rule for `9230/udp`, wrong `GAMESERVER_PUBLIC_ADDR`, or `TRANSPORT_KEY` mismatch | Step 7; §11 first row |
| `Back up databases` or `Deploy to test-cloud` stays `waiting` | The Environment's required reviewer has not approved that job | Approve in the run page or through `pending_deployments` (step 4) |
| "Apply pending migrations" fails: ``version `GLIBC_2.43' not found`` | The bundle's NativeAOT game server was built on a newer Ubuntu than the VM (`ubuntu-latest` became 26.04) | `bundle` must run on `ubuntu-24.04` (fixed in `cd.yml`, see the first-run record) |
| Preflight: `port 9093 (prometheus) is published by container 'rpg-alertmanager'` | Monitoring on for the CD stack while the manual stack's Alertmanager holds `9093` | `MONITORING_ENABLED=false` (step 5) |

### Security check (2026-12-10)

The repository is public and the runner is persistent, so the paths by which
someone outside the organization could get code onto this VM were checked:

- **Triggers.** No workflow in `.github/workflows/` uses `pull_request_target`.
  The workflows with a `pull_request` trigger (`ci.yml`, `ci-dotnet.yml`,
  `arm64-images.yml`, `restore-drill.yml`, `sgl-identity.yml`,
  `sgl-release-reminder.yml`) all run on GitHub-hosted labels (`ubuntu-latest`,
  `ubuntu-24.04`, `ubuntu-24.04-arm`). Only `cd.yml` (`push` to
  develop/staging/release-*, `workflow_dispatch`) and `backup-dev.yml`
  (`workflow_dispatch`, label `dev`) use `self-hosted` labels. `cd.yml` has no
  `pull_request` trigger (a test asserts it).
- **Fork pull requests** need approval to run any workflow:
  `fork-pr-contributor-approval` is `all_external_contributors`. Default
  `GITHUB_TOKEN` permission is `read`.
- **A fork pull request that edits a workflow** to name `[self-hosted, test-cloud]`
  is the remaining path (a `pull_request` run uses the workflow file from the pull
  request). The runner group closes it: group `test-cloud` (id 3) is limited to
  `Cuvara/rpg-mmo-server` and to the workflow
  `Cuvara/rpg-mmo-server/.github/workflows/cd.yml@refs/heads/develop`, so a job
  from any other workflow or ref is not given this runner.
- **Write access.** The Environment `test-cloud` allows deployments from `develop`
  only (its required reviewer was removed on 2026-12-14; the branch rule is what
  keeps other refs out), so a `cd.yml` dispatched from another branch
  with a modified workflow cannot bind to it (nor read its secrets). The runner
  group's workflow restriction blocks such a run from using the runner at all.
- **Runner user.** `gha-runner` (uid 1001) is in the `docker` group and is not a
  sudoer (`sudo -l -U gha-runner`: not allowed). The service unit
  `actions.runner.Cuvara.oracle-a1-test-cloud.service` runs as `gha-runner`.

Not proven by a negative test: that GitHub refuses a job from another workflow
on this group. The restriction is configured and accepted by the API; the
positive case (`cd.yml` from develop gets the runner) is what the runs show.

### First run on the VM (2026-12-10)

Setup done (ClickUp C3): runner group `test-cloud` (id 3); runner
`oracle-a1-test-cloud`, actions-runner v2.338.2 linux-x64 (SHA-256 checked),
labels `self-hosted`, `test-cloud`, online; Environment `test-cloud` (develop only,
required reviewer); the step 5 variables plus `MONITORING_ENABLED=false`; the
step 6 secrets; security group rule `sgr-025305820237ecb66`; repository variable
`TEST_CLOUD_ENABLED=true`. `TEST_CLOUD_AUTO_DEPLOY` is not set.

| Run | Commit | Result |
|---|---|---|
| [48473912218](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48473912218) | `30d9963` | Red. Tests, bundle and backup green; `deploy` passed the isolation preflight, synced the bundle, wrote `deploy/.env`, built both images on the VM and started the data tier, then failed in "Apply pending migrations": ``/opt/rpg-mmo-test-cloud/bin/gameserver-dotnet: /lib/x86_64-linux-gnu/libm.so.6: version `GLIBC_2.43' not found``. The `bundle` job ran on `ubuntu-latest`, which is now Ubuntu 26.04 (glibc 2.43); the VM is Ubuntu 24.04.5 (glibc 2.39). The Go binaries of the same bundle run on the VM. Fix: `bundle` pinned to `ubuntu-24.04` in `cd.yml` (PR #547). |
| [48478700595](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48478700595) | `b1bdd55` | Red at the last check only. `deploy` green: migrations applied to version 4, the whole `rpg-tc` stack up. Smoke: 7 PASS (`nakama_health`, `device_auth`, `gateway_token_rpc`, `gateway_auth` with `server=16.178.84.194:9230 (kcp)`, `gameserver_join` with 15 snapshots through the security group self rule, `nakama_account`, `nakama_profile`), 1 FAIL: `gamestate_migrations: game-state schema is at version 4, want 2`. The smoketest default `DefaultExpectMigration` (`backend/smoketest/smoke/helpers.go`) was not raised when migrations 003 and 004 were added; already noted in `DISASTER-RECOVERY.md`. Fixed in PR #548. |
| [48483524717](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48483524717) | `428c2d8` | **Green.** Both Environment gates approved by the owner. Smoke `SMOKE=PASS`, 10 of 10: the seven above plus `gamestate_migrations` (`version=4 (004_economy_ops)`), `gamestate_player_row` and `gamestate_reload` (respawned at the persisted position after the 33 s hold). |

After the green run (2026-12-10, 06:12 UTC):

- `docker image prune -f` reclaimed 0 B; `docker builder prune -f` reclaimed 8.42 GB
  of build cache. Free space on `/` went from 6.1 GB to 14 GB. No image in use was
  removed (20 images before and after).
- Manual stack: `./stack.sh health` printed five OK lines (nakama `OK (https)`,
  gateway, game server, redis, registry `gs-dotnet-map_01 serves map map_01`).
  `studio-hub-*`: four containers up, three `healthy` (the proxy has no
  healthcheck).
- CD stack: six `rpg-tc-*` containers up; gateway `:9132/healthz` 200, game
  server `:9131/healthz` 200, Nakama `:7380/healthcheck` 200, `/status`
  `ok:true`, `achieved_tick_hz` 59.997. `docker stats` (one sample, no client):
  gateway 4.9 MiB, game server 18.8 MiB, Nakama 17.5 MiB, postgres 38.4 MiB,
  postgres-game 35.1 MiB, redis 4.5 MiB, about 119 MiB together.
- Host: 7776 MiB total, 2387 used, 5388 available, swap unused, load average
  0.20.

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

At every stage the content and status URLs must be https (the TLS content site
below): add `-cuvara-content-url https://<content-host>/content
-cuvara-status-url https://<content-host>/status`. They use the public certificate
of that site, so no PEM is copied for them.

The client pins both hops to that exact file (byte for byte, stricter than a CA);
`-cuvara-sealed 1` needs the protobuf encoding, which is the client default (do not
pass `-cuvara-encoding json`). Environment equivalents: `CUVARA_NAKAMA_SCHEME`,
`CUVARA_NAKAMA_TLS_CERT`, `CUVARA_GATEWAY_TLS`, `CUVARA_GATEWAY_TLS_CERT`,
`CUVARA_SEALED`. On Android, push the PEM next to `backend.env` and name it there:
`adb push tls.crt /sdcard/Android/data/<package>/files/tls.crt`, with
`CUVARA_NAKAMA_TLS_CERT` and `CUVARA_GATEWAY_TLS_CERT` set to that file's on-device path
in `backend.env`. The client's `[transport-security]` log lines report each hop.

A rendered-client smoke of this exact setup (TLS on both hops, sealed gameplay, one and
two Windows clients from outside the VM's network) is recorded in
[`internet-smoke-a5a6.md`](../../docs/measurements/internet-smoke-a5a6.md), including
the client flags used, RTT from the PC, and the open content-over-http finding (#550).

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

### 8. TLS content and status site (#550)

Separate from the pinned gateway and Nakama certificates above. The game server
serves `/content` and `/status` over plain http on 9101, and the stock player
refuses plain http for content. This site puts a publicly trusted certificate in
front of those two paths only, through a Caddy that already runs on the VM.

Prerequisites:

- A Caddy with a public hostname for the VM (a DNS name; `sslip.io` works:
  `content.<ip-with-dashes>.sslip.io` resolves to the IP) and 80/tcp and 443/tcp
  open in the security group (ACME HTTP-01 and the clients).
- The game stack up with 9101 published on the host (§5).

Steps:

1. Find the address at which Caddy reaches the host:
   `docker network inspect <caddy-network> --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}'`.
2. Back up the Caddyfile, then append `tls/caddy/content.Caddyfile` with
   `<content-host>` and `<host-gateway-ip>` replaced. Existing sites stay as they are.
3. Validate and reload without a restart:
   `docker exec <caddy> caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile`,
   then the same with `reload`.
4. Close 9101/tcp for clients in the security group (revoke the rule if it exists).
5. Give clients the two https flags of step 5.

Verify from outside the VM:

```bash
curl -fsS -o /dev/null -w '%{http_code}\n' https://<content-host>/content   # 200
curl -fsS -o /dev/null -w '%{http_code}\n' https://<content-host>/status    # 200
curl -sS  -o /dev/null -w '%{http_code}\n' https://<content-host>/metrics   # 404
curl -sS  -o /dev/null -w '%{http_code}\n' -X POST https://<content-host>/status   # 404
curl -sv https://<content-host>/status -o /dev/null 2>&1 | grep -E 'subject:|issuer:|expire date'   # public CA, no -k
nc -vz -w 3 <vm-public-ip> 9101                                             # must FAIL
```

Worked example (cloud test VM, 2026-12-10): host `content.16-178-84-194.sslip.io`
on the StudioHub Caddy (compose project `studio-hub`, upstream the network gateway
`192.168.250.1:9101`), Let's Encrypt certificate; `/content` and `/status` 200,
`/metrics`, `/healthz` and `/` 404, security-group rule for 9101/tcp revoked.
That capture predates loopback defaults (#560). The explicit bridge binding and
allow-list in section 5 preserve this upstream; verified after the first CD
recreate on 2026-12-14 ([drill](drills/2026-12-15-meta-cd-enable.md)). Evidence: [`internet-smoke-a5a6.md`](../../docs/measurements/internet-smoke-a5a6.md).

Rollback: remove the site block (or restore the Caddyfile backup), validate and
reload as in step 3, and reopen 9101/tcp only if a plain-http client must be served;
the stock player will refuse that content.

### 9. Status page (Uptime Kuma)

A public up/down page for the control plane, the portal and each host, run on this VM
with `docker compose --env-file .env --profile status up -d status-page`. It needs a
Caddy site (`tls/caddy/status.Caddyfile`, added and reloaded as in step 2 and 3 of section 8),
the loopback port from section 5, and the provisioner in `status/`. It does not probe game UDP,
and it goes down with the VM it runs on. Setup, provisioning, incident banner, backup and
rollback: [STATUS-PAGE.md](STATUS-PAGE.md).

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

---

## 15. Refresh the platform tenant tree

The hosting platform's control plane runs the tenant commands (`backend/deploy/tenant/`,
`backend/deploy/preflight-isolation.sh`) over SSH, as a non-sudo user that is a member of
`docker`, inside a **deployed copy of this repository**: a plain tree with no `.git`, laid
out like the repository root (the examples use `/srv/hosting-tenants` and the user
`hp-deploy`). Nothing updates that copy by itself, so a fix merged here does not reach the
runner until you refresh the tree. `host/sync-tenant-tree.sh` does it.

What it does: it overlays the tracked files of one commit over the tree and writes the
commit sha to `<target>/COMMIT`. It never deletes a file, and it never writes
`backend/deploy/tenant/state/` (registry, env files, TLS, secrets, history),
`backend/deploy/modules/*.so` (the built Nakama plugin) or any `.env`, even if a later
commit tracks one. It is a dry run unless you pass `--apply`. Both modes print a prerequisite
report for the tree's current needs (`prereq <name>: ok|missing (<fix>)`): the owner in the
`docker` group, `docker`, `age` and `age-keygen`, the owner's age identity under
`~<owner>/.config/rpg-mmo/tenant-secrets/identity` (regular file, owned by the owner,
mode 0600, outside the tree), `TENANT_RUNTIME_DIR` (default `/dev/shm/rpg-mmo-tenants-<uid>`
with `<uid>` from `id -u` of the effective account; tmpfs, creatable by the owner; an explicit
`TENANT_RUNTIME_DIR` is unchanged. The default is per account because a root created by another
account made provisioning refuse), `python3`, `openssl`, `curl` and `go` (or a prebuilt
`TENANT_SMOKETEST_BIN`, which the root environment of the script must export for the check to see it).

The script refuses (exit 3) while a tenant state lock exists at
`<target>/backend/deploy/tenant/state/.lock`, and while a valid deploy hold exists unless
you pass `--hold-ok`. A lock is never bypassed: wait for the tenant operation, or inspect a
stale lock by hand. Exit codes: 0 ok, 2 usage, 3 refused, 4 a prerequisite is still missing
after `--apply`, 5 at least one tenant recreate failed (the others were still tried), 1 other (not
root, unreadable archive, an archive that lacks `backend/deploy/tenant/tenant.sh` or
`backend/deploy/preflight-isolation.sh`).

**Running tenants are re-applied after an overlay change.** A tenant container keeps the compose
config and the bind-mounted `tenant/tenant-secret-entrypoint.sh` it was created with, so after a
refresh that changes `backend/deploy/docker-compose.yml`, `backend/deploy/docker-compose.tls.yml`,
any `backend/deploy/tenant/compose.*.yml` (the files `tenant_compose_args` in `tenant/lib.sh`
loads) or `tenant/tenant-secret-entrypoint.sh`, a running tenant can break on its next stop/start
(on 2026-12-25 the tenant `bklaunch` crash-looped this way). The script hashes those files in the
target before and after `--apply`. When they differ, it finds the running tenants (`tenant.sh list`
for the registry, then a running container with the `com.docker.compose.project` label of each
tenant's project) and runs `tenant/tenant.sh start <id> --apply` for each one, one after the other,
as `--owner`, from `<target>/backend/deploy`, passing `TENANT_RUNTIME_DIR` when it is set. That is
`docker compose up -d`: it recreates a container whose compose config changed (a new mount, port or
env var), which restarts that game server and drops its players. It does **not** pass
`--force-recreate`, so an entrypoint-only change recreates nothing: the running containers keep
working, and the next container start re-reads the bind-mounted file (safe, because the mount set
is unchanged). The script prints `start <id> --apply: ok` or `start <id> --apply: failed` per tenant,
tries the rest after a failure and exits 5. If `tenant.sh list` fails, it starts nothing, prints the
manual command and exits 5; if `docker ps` fails for one tenant, that tenant is skipped with a
message and the manual command, the others are still started, and the script exits 5. Stopped
tenants are left alone: their next `start` creates fresh containers. Unchanged overlay files start
nothing. The dry run prints `plan: would start <id> --apply` and starts nothing. This step runs
after the prerequisite report: while a prerequisite is missing it is skipped and the script exits 4.

`--no-recreate` skips it and prints `recreate-needed <id>` plus the exact command per running
tenant; use it to apply on your own schedule. The script compares file contents, so a second run
after a skipped or failed step sees no change and starts nothing: run the printed command
(`cd <target>/backend/deploy && sudo -u <owner> bash tenant/tenant.sh start <id> --apply`)
instead. **A config change restarts the tenant's game server and drops its players.** Never run the
refresh inside a measurement window or against a tenant that is being measured: take the deploy
hold below first, and use `--no-recreate` when a tenant must not restart yet.

Take your own short deploy hold first (the "Measurement deploy hold" procedure in §12, with
an `expires=` of at most 60 minutes), so no CD deploy or runner job runs against the tree
while it changes. Then, from a workstation with the repository checked out at the commit to
deploy:

```bash
sha=$(git rev-parse HEAD)          # the commit to lay down; push it first if the VM must not run unmerged code

# 1. Dry run: plan, refusal check, prerequisite report. Nothing on the host changes.
git archive --format=tar "$sha" | ssh <admin-user>@<vm-host> \
  sudo bash /srv/hosting-tenants/backend/deploy/host/sync-tenant-tree.sh \
  --archive - --commit "$sha" --hold-ok

# 2. Apply. Add --create-identity only when the report shows age-identity missing.
git archive --format=tar "$sha" | ssh <admin-user>@<vm-host> \
  sudo bash /srv/hosting-tenants/backend/deploy/host/sync-tenant-tree.sh \
  --archive - --commit "$sha" --hold-ok --apply
```

The very first refresh of a tree that predates this script has no copy of the script on
the host. Pipe it from the workstation instead: `ssh <admin-user>@<vm-host> sudo bash -s --
--archive <archive-on-host> --commit "$sha" --apply < backend/deploy/host/sync-tenant-tree.sh`,
after copying the archive to the host with `scp`. Refresh once with this form and the in-tree
copy exists from then on.

`--hold-ok` says that you hold the deploy hold yourself; leave it out while no hold of your
own exists and the script then refuses under anyone else's. `--create-identity` (with
`--apply`) creates a missing identity as the owner with `age-keygen`, mode 0600 in a 0700
directory, and prints only its **public** recipient line. The private key is never printed.
Record the recipient wherever the platform keeps its recovery recipients; do not copy the
identity off the host.

Then prove the refreshed tree with a dry-run provision, as the owner (the same user the
control plane uses), so the isolation preflight runs against the new scripts and nothing is
written or started:

```bash
ssh <owner>@<vm-host>
cd /srv/hosting-tenants/backend/deploy
cat ../../COMMIT                    # the sha you just applied
./tenant/tenant.sh provision <tenant-id>     # no --apply: dry run, prints the preflight result
```

A dry-run provision that stops at `Isolation preflight failed; nothing written or started`
names the failing check on the lines above it; fix that cause (see `TENANT-ISOLATION.md`)
and do not skip the preflight. Finally remove your hold file, confirm it is gone, and record
the hold window (start, end, purpose) in the run notes.
