# Tenant container log rotation budget

The tenant helper always adds `tenant/compose.logs.yml` after the base and optional
TLS overlay. It covers the default services plus the `realtime` profile: postgres,
postgres-game, postgres-game-roles, nakama, redis, gateway and gameserver-dotnet.
Monitoring and storage profiles are outside the tenant stack. The overlay merges
labels, preserving the base game server's `cuvara.log.game` and `cuvara.log.server_id`.
The three new labels are `cuvara.tenant.id`, `cuvara.tenant.stack` and
`cuvara.tenant.service`; the last uses `gameserver` for gameserver-dotnet and the
compose service name for the other six services.

## Evidence and workload assumptions

These are conservative planning rates, not measured production percentiles or a
guarantee under an unlimited error flood. A busy tenant stack here means **one game
server at about 200 concurrent connected players (CCU)**, with ongoing reconnects
and activity within the sustained log rates below. This is the top of the measured
I1 bracket in `CLAUDE.md`, not a proven player capacity: that document still marks
players per game server as unknown and records CPU throttling at 200 players for
the measured container shape. No live load test was run for this change.

- `backend/deploy/docker-compose.yml` sets `GAMESERVER_LOG_LEVEL` to Information.
  `backend/gameserver-dotnet/GameServer/Program.cs` accepts a runtime override.
  `GameServer/Input/InputHandler.cs` puts per-input and attack diagnostics at Debug;
  these do not emit at Information. `GameServer/Server/TickLoop.cs` logs startup and
  stop at Information, not every healthy tick. It can warn every tick for overruns
  above twice the budget and when dropping backlog. Allocate 5 lines/s at 512
  bytes/line for lifecycle, connection activity and intermittent failures. A
  continuously overloaded 60 Hz loop can exceed this rate and needs remediation.
- `backend/shared/config/config.go` defaults gateway `LOG_LEVEL` to info and
  `backend/shared/logger/logger.go` writes JSON to stdout. In
  `backend/gateway/server/server.go`, accepted connections are Debug; auth success,
  world assignment and authenticated disconnection are Info. Budget three Info
  lines per session at one session turnover/s (3 lines/s), plus two lines/s
  for events, warnings and housekeeping: 5 lines/s at 512 bytes/line. Healthy
  heartbeat traffic is not an Info log per heartbeat; timeout is Info in
  `backend/gateway/server/connection.go`.
- Nakama's upstream normal logger level is Info, but this compose command explicitly
  passes `--logger.level DEBUG`. Size for the deployed DEBUG setting, including
  runtime/RPC diagnostics: 20 lines/s at 512 bytes/line. The plugins and request
  mix can change this; observe actual volume before increasing tenant density.
- Both Postgres 16.4 instances use image defaults: no `log_statement=all`, no
  per-query duration logging override. Startup, checkpoints and errors dominate.
  Budget one line/s at 512 bytes/line **per instance**, including error allowance.
- Redis 7.4 uses default notice verbosity, AOF everysec and `--save 60 1000`.
  Commands are not individually logged. Snapshot/AOF/startup diagnostics are
  intermittent; budget one line/s at 256 bytes/line, above routine healthy output.
- postgres-game-roles is a one-shot script (`backend/deploy/db/provision-default-role.sh`),
  with a small provisioning result or failure output rather than request traffic.
  Use 0.01 lines/s at 512 bytes/line as a full-day equivalent (864 lines/day),
  allowing restarts and verbose diagnostics without an unbounded driver.

## Arithmetic and configured limits

One day is 86,400 seconds. `daily bytes = lines/s * bytes/line * 86400`.
MiB means 1,048,576 bytes; Docker's `m` size suffix uses this unit. Add **50%** for
record framing, timestamp overhead and burst margin. Compression is enabled on
the `local` driver, but the calculation takes **no compression credit**.

`max-file` includes the active file. Immediately after rotation the active file
can be empty, so the retention test uses `(max-file - 1) * max-size`, not the full
nominal capacity. Every row's conservative retained budget exceeds 1.5 times its
24-hour volume.

| Service | Lines/s | Bytes/line | 24 h raw MiB | 24 h with 50% margin MiB | max-size | max-file | Conservative retained MiB | Nominal cap MiB |
| --- | ---: | ---: | ---: | ---: | --- | ---: | ---: | ---: |
| gameserver-dotnet | 5 | 512 | 210.938 | 316.406 | 64m | 8 | 448 | 512 |
| gateway | 5 | 512 | 210.938 | 316.406 | 64m | 8 | 448 | 512 |
| nakama | 20 | 512 | 843.750 | 1265.625 | 128m | 12 | 1408 | 1536 |
| postgres | 1 | 512 | 42.188 | 63.281 | 16m | 8 | 112 | 128 |
| postgres-game | 1 | 512 | 42.188 | 63.281 | 16m | 8 | 112 | 128 |
| redis | 1 | 256 | 21.094 | 31.641 | 8m | 8 | 56 | 64 |
| postgres-game-roles | 0.01 | 512 | 0.422 | 0.633 | 4m | 2 | 4 | 8 |

The per-tenant worst-case **configured log payload** total is
`512 + 512 + 1536 + 128 + 128 + 64 + 8 = 2888 MiB` (2.820 GiB).
Reserve at least **3.5 GiB per tenant for logs alone**, separately from databases,
images, backups and other host workloads. The nominal sum is not a filesystem
quota: record overshoot, filesystem metadata, compression work and concurrent
`docker logs` decompression reads can need temporary extra space. Admission must
also account for removed/replaced containers whose logs have not been deleted;
rotation limits apply per container, not across all historical containers.

At the stated rates the minimum configured retention exceeds 24 hours even with
the margin. A stack above the 200-CCU planning shape, higher verbosity, longer
lines, sustained overload, attacks or error loops can rotate logs sooner than
24 hours. Size-based rotation does not delete quiet logs at
24 hours. Log deletion on container removal also ends local retention immediately;
this is local diagnostic retention, not an archive or an audit trail.

The driver is `local` because it supports `docker logs`, rotates by size/count and
compresses rotated files. Leave default blocking delivery in place; non-blocking
delivery could drop records before they reach these files. Existing containers
must be recreated through tenant start/deploy to adopt the new labels and driver;
editing the overlay does not change an already-created container's logging driver.

`tests/tenant/labels_test.sh` checks the service set parsed from base/TLS YAML,
canonical labels, per-service caps, the retention inequality and the 2888 MiB
total without Docker or PyYAML. It also checks TLS/plaintext compose argument
ordering, legacy env files and provisioned identity. `tenant_test.sh` invokes it,
so `.github/workflows/ci.yml`'s `test-deploy-scripts` tenant step includes it.
