# RPG MMO Indie

Server-authoritative multiplayer RPG — mobile/PC client with open-world maps + instanced dungeons.

## Architecture

```
Unity Client
  ├── HTTPS/WebSocket ──→ Nakama (auth, economy, social, leaderboard)
  │
  ├── TCP/KCP ──→ Gateway          (auth + "which server?" ONLY)
  │                  │  returns {ServerAddr, JoinToken}
  │                  ├── Redis (sessions, registry, event streams)
  │                  └── PostgreSQL (meta DB via Nakama)
  │
  └── TCP/KCP ──→ Game Servers     (combat, movement, world state)
                     └── PostgreSQL (game state DB)
```

The gateway is a **redirector, not a proxy**: it authenticates the client and tells
it which game server to use, then the client opens a *second, direct* connection to
that server. Gameplay traffic never passes through the gateway.

📖 **[Architecture Decisions](backend/docs/ARCHITECTURE-DECISIONS.md)** — data ownership, sharding policy, gateway role, Redis roles, event delivery, crash recovery, and the benchmark plan. **Start here.**

📖 **[Core Flow](backend/docs/CORE_FLOW.md)** — end-to-end walkthrough: login→gameplay sequence, tick loop internals, cross-server events, deployment topology, extension seams. ⚠️ Written against the deleted Go game server; parts of it are stale — Architecture Decisions wins any conflict.

🗺️ **[Client/server flow diagram](backend/docs/CLIENT-SERVER-FLOW.drawio)** — draw.io, two pages: the k3d + Agones topology, and the join sequence including all four `FindServer` outcomes and which of them allocate. Shows the post-MVP k3d + Agones topology, not the MVP deploy path (docker compose). Drawn against a live cluster and a passing deploy; the state it depicts is stamped on the diagram.

### Backend Modules

| Module | Path | Description |
|--------|------|-------------|
| **shared** | `backend/shared/` | Config, JWT, wire protocol, storage interfaces, error codes |
| **gateway** | `backend/gateway/` | TCP/KCP listener (auth + redirect, not a gameplay proxy), JWT auth, session manager, server registry, map assignment, event relay |
| **gameserver-dotnet** | `backend/gameserver-dotnet/` | C# .NET 10 game server — tick loop, combat, input validation, AOI, persistence. Shared game logic with Unity client |
| **nakama** | `backend/nakama/` | Nakama Go plugins — auth, economy, leaderboard, social (planned) |
| **deploy** | `backend/deploy/` | Docker compose (MVP deploy path), k3s/Agones manifests (post-MVP), CI/CD, dev observability (`grafana/otel-lgtm` — see `backend/deploy/docs/MONITORING.md`) |

### Connection Flow

```
1. Client → Gateway:    MsgAuth { JWT }
2. Gateway → Client:    MsgAuthResp { OK, UserID }
3. Client → Gateway:    MsgEnterWorld { MapID }
4. Gateway → Client:    MsgEnterWorldResp { ServerAddr, JoinToken }
5. Client → GameServer: MsgJoinToken { Token }
6. GameServer → Client: MsgJoinTokenResp { OK }
7. Client → GameServer: MsgInput { MoveX, MoveY, AttackTargetID }  (per tick)
8. GameServer → Client: MsgSnapshot { Tick, Entities[] }            (per tick)
```

## Quick Start

### Run the whole backend — one command

```bash
cd backend/deploy
./stack.sh up        # build every image and start the whole stack
./stack.sh check     # prove the full client flow end to end
./stack.sh down      # stop it
```

This brings up Nakama, both PostgreSQL instances, Redis, the Go gateway and the
C# game server, wired with matching secrets, and waits until the game server has
registered itself so `MsgEnterWorld` can be answered. `check` runs
`backend/smoketest`, which walks the same path a Unity client walks — device
auth → `gateway_token` → `MsgAuth` → `MsgEnterWorld` → game-server join →
input/snapshot → clean disconnect — and prints a PASS line per step.

Only Docker is required. **A client connects to the gateway on `localhost:8100`
and to Nakama on `http://localhost:7350`**; it learns the game-server address at
runtime from `MsgEnterWorldResp` and dials it directly (ADR-3). Ports, secrets,
pointing a Unity client at it, running a second isolated stack, and
troubleshooting: **[`backend/deploy/docs/RUNBOOK-local-dev.md`
§0](backend/deploy/docs/RUNBOOK-local-dev.md#0-run-the-whole-thing-locally)**.

The sections below are for working *on* a single service, where you want host
processes and a debugger rather than containers.

### Prerequisites

- Docker + `docker compose` v2 (for the stack above)
- Go 1.26+ and .NET 10 SDK (to run services on the host, and for the tests)

### Run Tests

```bash
# Go modules (each is its own Go module — cd first)
cd backend/shared && go test ./... -race
cd backend/gateway && go test ./... -race
cd backend/nakama && go test ./... -race
cd backend/integration_test && go test -tags integration -v -race -timeout 300s

# C# game server (.NET 10)
cd backend/gameserver-dotnet && dotnet test
```

`-race` needs cgo (a C toolchain). Drop it if `gcc` is unavailable — the suites
are identical otherwise.

### Run Servers

In-memory mode (single process each, no external dependencies):

```bash
# Terminal 1 — Game Server (C# .NET 10)
cd backend/gameserver-dotnet
dotnet run --project GameServer/ -- --addr=:9000 --map-id=map_01

# Terminal 2 — Gateway (Go)
cd backend/gateway
go run ./cmd/gateway/ --addr=:8000
```

Redis mode (shared server registry, sessions and event stream — required for
the gateway to see game servers running in other processes):

```bash
# Terminal 0 — Redis
redis-server --port 6379

# Terminal 1 — Game Server (C# .NET 10)
cd backend/gameserver-dotnet
dotnet run --project GameServer/ -- --addr=:9000 --map-id=map_01 --redis --redis-addr=localhost:6379

# Terminal 2 — Gateway (an exported REDIS_ADDR selects the redis backend;
# --backend=redis forces it explicitly)
cd backend/gateway
REDIS_ADDR=localhost:6379 go run ./cmd/gateway/ --addr=:8000 --backend=redis
```

### Test with netcat

```bash
# Connect to gateway, then send JSON messages manually
nc localhost 8000
```

## Design Principles

- **Server-authoritative**: all game logic validated server-side
- **Interfaces everywhere**: DB, Redis, transport behind interfaces — swap in-memory for production impls
- **Extensible**: TCP → KCP, JSON → Protobuf, in-memory → PostgreSQL/Redis — zero business logic changes

### Extension Seams

| Layer | MVP (current) | Production |
|-------|---------------|------------|
| Transport | TCP default; KCP implemented (`xtaci/kcp-go`, `--transport=kcp`) | KCP everywhere |
| Encoding | **Protobuf + entity-type enum + id interning** (`shared/proto/wire.proto`, one schema -> Go + C#), **81% smaller than the JSON it replaced**; legacy JSON still accepted, distinguished by the first body byte (ADR-9) | Protobuf only, once no pre-Protobuf client remains |
| Player Store | In-memory default; PostgreSQL implemented (`GAME_DB_URL`) | PostgreSQL |
| Session Store | In-memory default; Redis implemented (`--backend=redis`) | Redis |
| Server Registry | In-memory default; Redis implemented (`--backend=redis`) | Redis hash |
| Event Stream | Go channels default; Redis Streams implemented (+ACK). C# publishes into `events:game` when `REDIS_ADDR` is set, noop otherwise (ADR-5) | Redis Streams end to end |
| JWT | Custom HS256 | `golang-jwt/jwt/v5` |
| AOI | Brute-force | Spatial grid / quadtree |
| Orchestration | Docker compose (`DEPLOY_MODE=containers`) | Agones on k3s (post-MVP) |

## Test Results

Measured 2026-08-22. These drift, so the command that produces each number is
given rather than a total to quote:

| Module | Count | How to reproduce |
|--------|-------|------------------|
| gameserver-dotnet | ~503 | `grep -rh '\[Fact\]\|\[Theory\]' backend/gameserver-dotnet --include=*.cs \| wc -l` |
| gateway | ~126 | `grep -rh '^func Test' backend/gateway --include=*_test.go \| wc -l` |
| shared | ~124 | `grep -rh '^func Test' backend/shared --include=*_test.go \| wc -l` |
| nakama | ~15 | `grep -rh '^func Test' backend/nakama --include=*_test.go \| wc -l` |
| integration (E2E) | 9 | requires `-tags integration`; see below |

Go counts are top-level test functions, most table-driven with several subtests
each; the C# figure counts xUnit attributes, so `[Theory]` cases inflate it
relative to a Go function. Neither is a pass count — run the suites for that.

**`integration_test/` needs its build tag.** Every file there carries
`//go:build integration`, so `go test ./...` without `-tags integration` compiles
zero tests and exits green. That is a passing run that verified nothing.

## Deployment Tiers

**The players-per-game-server ceiling is currently unknown.** This section used
to state 150, measured when snapshot JSON serialisation was the bottleneck. That
bottleneck no longer exists: Protobuf, the entity-type enum and entity-id
interning removed **81%** of the wire (ADR-9), which is the constraint the 150
came from. Quoting it now would be quoting a number about a system that no
longer runs.

What *is* measured: load run I1 (2026-12-14, develop `7f3ded9`, sealed, 300 enemies
in every AOI, one **1-vCPU / 256 MiB** game server container, load generator on its
own host in the same VPC, three runs per level, run ids
`i1-20261210-p<level>-r1..r3`, write-up
[`2026-12-10-load-i1.md`](backend/docs/measurements/2026-12-10-load-i1.md)):

| Metric | Measured |
|--------|----------|
| Base-tick p99 (median of 3; 60 Hz budget 16.67 ms) | **0.99 ms at 25**, **2.42 at 50**, **7.36 at 100**, **9.37 at 125**, **18.38 at 150**, **24.05 at 200** players. At 200 the container's CPU quota binds (CFS-throttled in 48% of periods) |
| Downstream bandwidth per client | **29.0 KB/s at 25 players** (the declared mix), **58.3 at 100**, **91.3 at 200** — passes ADR-7's `< 50 KB/s` at 25 and 50 players, fails from 100 on this mix |
| Working set (256 MiB container) | **76 MiB at 25**, **105 at 100**, **162 at 200** players; idle about 17-28 MiB |
| Wire encoding | Protobuf + type enum + id interning, **81% smaller than the original JSON** |

These bound **one container shape** (a 1-vCPU quota on a host shared with other
stacks, synthetic bots that never attack). They are not a players-per-server
ceiling: what the code does with more CPU, on a dedicated host or under real
combat is not measured (ADR-7). The earlier co-located tick readings (tick p99 swung
**3.3×** with host load) remain lower bounds of unknown tightness and the older
45.9 KB/s at 200 players (2026-08-07, different build and mix) is superseded.
Draft customer tier sizing built only from these measured cells (no prices; unmeasured cells UNKNOWN): [`backend/docs/TIER-SIZING.md`](backend/docs/TIER-SIZING.md).

Further container shapes, a dedicated server host and an A/B of the two builds are
tracked in [ADR-7](backend/docs/ARCHITECTURE-DECISIONS.md). Full report:
[BENCHMARK.md](backend/docs/BENCHMARK.md).

> **⚠️ Costs and tier CCU below are estimates** — no VPS load test has been run.

| Tier | Cost/mo ⚠️ | CCU ⚠️ |
|------|---------|-----|
| Dev/Alpha | $40-60 | < 200 |
| Beta | $80-150 | 200-500 |
| Soft Launch | $200-400 | 500-2000 |
| Growth | $400-1000+ | 2000-5000+ |

The **"Game servers @ 150" column has been removed.** It divided tier CCU by a
retracted figure, propagating it into the one place someone sizing a fleet would
actually read.

All open-source stack: Nakama, k3s, Agones, PostgreSQL, Redis — $0 license.

## CI/CD

GitHub Actions pipeline: test shared → test gameserver-dotnet + gateway (parallel) → integration test → build binaries.

CD deploys run a post-deploy smoke test (`backend/smoketest`) that exercises the full login → gameplay flow against the freshly deployed stack; any broken step fails the deploy.

Alongside the binary bundle, CD builds container images for gateway (distroless) and gameserver-dotnet (NativeAOT) (`backend/deploy/docker/`) and pushes them to `ghcr.io/dycuong03/rpg-mmo-{gateway,gameserver}` — production refs only, or `workflow_dispatch` with `build_images=true`. The MVP deploy path runs these images under docker compose; the post-MVP Agones fleets pull the same images. Locally: `scripts/build-all.sh --images`.

A separate `ci-dotnet.yml` workflow handles the C# game server: `dotnet build` + `dotnet test` on each push.

## Deploy

🚀 **[VPS Setup](backend/deploy/docs/VPS-SETUP.md)** — bring a new machine online as a deploy target, start to finish: bootstrap the box, create the GitHub Environment (complete secret/variable reference), first deploy, verification checklist, moving an environment between machines, troubleshooting. **Start here for anything deployment-related.**

Two commands, no code changes:

```bash
sudo RUNNER_TOKEN=<token> ./scripts/bootstrap-vps.sh --labels staging   # on the VPS
./scripts/setup-github-env.sh staging --generate                        # anywhere with gh
```

Supporting docs: [CICD.md](backend/deploy/docs/CICD.md) (pipeline internals, deploy modes, rollback) · [MONITORING.md](backend/deploy/docs/MONITORING.md) (Grafana/Prometheus) · [RUNBOOK-local-dev.md](backend/deploy/docs/RUNBOOK-local-dev.md) (laptop stack) · [K3S.md](backend/deploy/docs/K3S.md) (k3s + Agones tier, post-MVP; see [MVP deploy path](backend/deploy/docs/K3S.md#mvp-deploy-path-recorded-2026-12-23)).

## Project Structure

```
backend/
├── shared/              # Foundation — no deps
│   ├── config/          # Env-based config
│   ├── constants/       # Tick rates, TTLs, Redis keys
│   ├── errors/          # Error codes
│   ├── jwt/             # HS256 sign/verify
│   ├── logger/          # slog wrapper
│   ├── messages/        # Wire protocol (Envelope + codec)
│   └── storage/         # Interfaces + in-memory impls
├── gameserver-dotnet/   # C# .NET 10 game server (NativeAOT)
│   ├── GameServer/      # Entry point, tick loop, Arch ECS world, AOI, persistence
│   ├── Shared.GameLogic/  # Deterministic sim, shipped to Unity as a UPM package
│   └── GameServer.Tests/  # xUnit suite, incl. the golden-vector conformance gate
├── gateway/             # Depends on shared
│   ├── cmd/gateway/     # Entry point
│   ├── server/          # Gateway server, connections
│   ├── session/         # JWT verify, session manager
│   ├── registry/        # Server registry, allocator stub
│   ├── transfer/        # Join token, map assignment
│   └── events/          # Event relay stub
├── integration_test/    # E2E tests
├── nakama/              # Auth + economy modules (social/matchmaking not started)
└── deploy/              # Agones, k8s, k3s, docker, monitoring
```

## License

Private — all rights reserved.
