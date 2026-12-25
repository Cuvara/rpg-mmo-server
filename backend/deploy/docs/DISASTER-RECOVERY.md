# Disaster Recovery

What breaks when each dependency dies, what a player sees, how to get it back,
and how long that takes. Companion to `DATABASE.md` (backup/restore mechanics)
and `RUNBOOK-local-dev.md` (day-to-day operations).

Scope: the compose stack in `backend/deploy/docker-compose.yml` — the same
topology CD deploys (`docs/CICD.md`). k3s/Agones changes the recovery commands
but not the blast radii.

> **Read this first — G1 is FIXED.** This document used to open by warning that
> **no game server ever registered itself**: the entry was written once by
> `scripts/register-gameserver.sh` at deploy time with a 3600s TTL, nothing
> heartbeated it, and any event that emptied Redis made every game server
> invisible *forever* until a human re-ran that script.
>
> **That was measured, not theorised, on 2026-08-06.** A clean Redis restart put
> the world back in **2.3 seconds** with no human involved, but a *deleted
> registry* left a perfectly healthy game server invisible for as long as anyone
> cared to watch. Same containers, same processes; the only difference was
> whether Redis kept its keys. [Measured results](#measured-results).
>
> **That second case no longer exists.** The C# game server registers itself on
> startup, heartbeats every 5s (TTL 15s, `constants.ServerHeartbeatTTL`), and
> deregisters on graceful shutdown. A wiped Redis now self-heals within one
> heartbeat interval — **measured at ~4s from Redis returning to a repaired
> registry, followed by a passing smoke run** — with no human intervention, and a
> crashed server stops attracting joins after 15s instead of an hour. The
> registration script is deleted. See [Code gaps](#code-gaps-open) G1.

---

## Terminology

- **RTO** — recovery time objective: how long from failure to service restored.
- **RPO** — recovery point objective: how much data loss is acceptable/expected.

Numbers below are marked **measured** (from the drill in
[Failure drill](#failure-drill-redis)) or **estimated** (derived from code and
config, not yet exercised). Do not size a launch on an estimate — that is the
standing rule from `backend/docs/ARCHITECTURE-DECISIONS.md` ADR-7.

---

## Blast radius at a glance

| Dependency | In-progress gameplay | New logins / map join | Data at risk | RTO | RPO |
|---|---|---|---|---|---|
| **Redis** (`rpg-redis`) | ✅ unaffected — registry errors are caught and retried off the tick loop (`GameServer/Registry/RegistrationService.cs`) | ❌ dead while Redis is down: auth and `MsgEnterWorld` both fail | Sessions (expendable), server registry (**rebuilt automatically** by each server's heartbeat since G1), event stream backlog | **2.3s measured** if the volume is intact; **~4s measured** even if the dataset is lost, since servers re-register themselves | 0 on a clean restart (measured); ≤1s on a host crash (`appendfsync everysec`) |
| **Game PostgreSQL** (`rpg-postgres-game`) | ✅ continues — the tick loop never blocks on the DB; the 30s save sweep just fails | ⚠️ new players cannot load their saved state | ≤30s of position/HP (ADR-6) | minutes (restore.sh) | last backup, or ≤30s if the instance survives |
| **Meta PostgreSQL** (`rpg-postgres`) | ✅ continues (combat/movement are not meta) | ❌ Nakama cannot authenticate → no JWT → no gateway auth | Accounts, currency, inventory, leaderboards — **the valuable data** | minutes (restore.sh) | last backup (daily cron / per-deploy) |
| **Nakama** (`rpg-nakama`) | ✅ continues | ❌ no new JWTs issued; existing valid JWTs still work until expiry | none (state is in meta PG) | ~30s (container restart) | 0 |
| **Gateway** (`rpg-gateway`) | ✅ continues — the gateway is a redirector, not a proxy (ADR-3) | ❌ no auth, no map assignment | none (state is in Redis) | ~10s (container restart) | 0 |
| **Game server** (`rpg-gameserver`) | ❌ **everyone on that map drops** | ⚠️ that map is unjoinable; the registry entry is removed on a graceful stop, or expires within 15s on a crash | ≤30s of unsaved state on a crash; a graceful SIGTERM now saves before exiting (ADR-6) | ~30s restart, self-registers on boot | ≤30s |
| **lgtm** (`rpg-lgtm`) | ✅ | ✅ | observability only — you fly blind | ~1min | metrics gap for the outage |

Two things the table makes obvious:

1. **Redis and the gateway are not in the gameplay path.** Players already in a
   world keep playing through both outages. This is the ADR-3 redirector design
   paying off, and it is the one genuinely good resilience property of the
   stack today.
2. **Every failure is a "cannot join" failure, not a "cannot play" failure —
   except the game server itself, which is a hard single point of failure per
   `map_id` (ADR-2, one live server per map).**

---

### On k8s, the same blast radii — plus a planned one, every deploy

The dev environment now runs entirely in `k3d-rpg-dev` (`backend/deploy/k8s/`). The
table above still holds there: it describes what each dependency owns, and moving a
process into a pod does not change that. Two things it does **not** cover:

- **There is exactly one replica of everything** — `gateway`, `nakama`, `redis`,
  `postgres-meta`, `postgres-game`, and the `map-servers-dotnet-k8s` Fleet. Kubernetes is
  providing scheduling and lifecycle, not redundancy, and no row above becomes less severe
  for being scheduled by a controller.
- **`gateway` and `nakama` deploy with `strategy: Recreate`,** because both bind a
  `hostPort` and a rolling update deadlocks on a single node. So every rollout of either is
  a **planned** instance of its row in the table: nothing can authenticate or join until the
  replacement pod is Ready, while in-progress gameplay carries on (ADR-3). It is not a
  failure and there is nothing to recover; it is a window to schedule around. The duration
  is unmeasured.

Both are recorded as **ADR-17** in `backend/docs/ARCHITECTURE-DECISIONS.md`, with the full
posture and the decisions that must precede any tier above dev in
[`../k8s/README.md`](../k8s/README.md) §Availability posture.

---

## Failure drill: Redis

> **Status: EXECUTED 2026-08-06 10:03–10:11 UTC.** See
> [Measured results](#measured-results). The estimate table below is kept as-is,
> unedited, so the delta between what the code was expected to do and what it
> actually did stays visible — two of its rows were wrong, and one of them was
> wrong in a way that destroys data.

### Procedure

```bash
cd backend/deploy                                    # cwd MUST be here (docker.exe rejects absolute /mnt paths)

# 0. baseline
docker.exe compose --profile realtime ps
docker.exe exec rpg-redis redis-cli DBSIZE
docker.exe exec rpg-redis redis-cli --scan --pattern 'servers:*'
../../scripts/…/smoketest                            # a full auth -> enter-world -> join -> tick flow

# 1. kill redis, keep a client in-world
date -u +%H:%M:%S; docker.exe stop rpg-redis
#    observe: does the in-world client keep receiving MsgSnapshot?   (expected: YES)
#    observe: does a NEW client get past MsgAuth?                    (expected: NO)
#    observe: gateway process alive?                                 (expected: YES, degraded)
docker.exe logs --since 2m rpg-gateway
docker.exe logs --since 2m rpg-gameserver

# 2. bring it back
date -u +%H:%M:%S; docker.exe start rpg-redis
#    observe: seconds until a new login succeeds again
#    observe: docker.exe exec rpg-redis redis-cli --scan --pattern 'servers:*'   <- is the server back?
#    observe: does the event relay resume, or hot-loop on NOGROUP?
```

### Expected results (estimated from code — replace with measurements)

| Observation | Expectation | Evidence |
|---|---|---|
| In-world clients keep receiving snapshots | **Yes**, indefinitely | `GameServer/Program.cs:153-155` — no Redis client exists; `EventStream = new NoopEventStream()` |
| New `MsgAuth` | Fails after ~5s (go-redis default DialTimeout) with `MsgAuthResp{OK:false, Error:"session creation failed"}` | `gateway/server/server.go:296-301` |
| Existing authenticated connections | **De-authenticated on their next frame** — a Redis error is indistinguishable from an expired session, so the gateway resets `State`/`UserID` and replies `"session expired"` | `gateway/server/server.go:246-278` |
| `MsgEnterWorld` | Fails; the client receives the **raw internal error string**, e.g. `assign map: find servers: … dial tcp …: connection refused` | `gateway/server/server.go:347` (`sendEnterWorldError(cc, err.Error())`) |
| Gateway crashes? | **No if Redis dies after boot** (degrades). **Yes — crash loop — if Redis is down at boot**: `Run()` → `relay.Start` → `XGROUP CREATE` fails → `os.Exit(1)` | `gateway/cmd/gateway/main.go:187-190`, `gateway/server/server.go:120-124` |
| Game server crashes? | No. Registry failures are caught and retried on the next heartbeat; the tick loop and connected players are untouched | `GameServer/Registry/RegistrationService.cs` (every call wrapped, `AbortOnConnectFail=false`) |
| Automatic reconnect when Redis returns | **Yes** for the connection itself — go-redis reconnects transparently on the next command; no process restart needed | `shared/storage/redisstore/session.go:22-27` |
| Time to healthy after `docker start` | Redis boot + AOF load (sub-second on this dataset) + next client attempt. **Estimated <5s** *if the data survived* | `docker-compose.yml:134-153` healthcheck `interval: 5s` |
| Registry entry back? | **Yes, always, within one heartbeat interval (~5s)** — whether or not the AOF survived. Every heartbeat is also a repair: if the entry is missing the server re-registers it, rebuilding the hash and the map index | `GameServer/Registry/RegistrationService.cs` (re-register when `HeartbeatAsync` returns false) |
| Event-stream consumer group survives? | Survives a clean restart (it is in the AOF). **After data loss the group is gone and `XREADGROUP` fails `NOGROUP` in a silent 2 Hz retry loop forever** — the relay is dead but the process looks healthy | `shared/storage/redisstore/stream.go:118-121` (created once), `:132-168` (loop never re-creates, never logs) |
| Does `/healthz` reflect any of this? | **No.** Liveness only, on both services | `gateway/metrics/metrics.go:194-205`, `GameServer/Observability/MetricsEndpoint.cs:151-172` |

### Measured results

**Drill run: 2026-08-06, 10:03–10:11 UTC.** All timestamps below are UTC and
come from `date -u +%H:%M:%S.%3N` taken immediately around each action.

#### What was under test

| | |
|---|---|
| Deployed commit | `4c4c58ae4522f84520febbd5ee6d2252e446fc44` — the tag on **both** `rpg-gateway` and `rpg-gameserver` images, i.e. gateway and game server are provably from one build |
| How it was determined | `docker inspect <c> --format '{{.Config.Image}}'` — the image tag on both containers, which additionally proves single-build provenance. **Corrected 2026-08-06:** the original text here claimed `$RPG_DEPLOY_DIR/COMMIT` does not exist on this host. **That was wrong.** It does exist, at `/mnt/e/rpg-mmo-deploy/COMMIT` — `vars.RPG_DEPLOY_DIR` is `/mnt/e/rpg-mmo-deploy`, not the `/opt/rpg-mmo` default that was checked. Both sources agree on `4c4c58a` for the drill window (`COMMIT` was rewritten to `184a779` at 10:19 UTC, eight minutes after the drill ended), so **no measurement below is affected** — only the provenance note was. Prefer `$RPG_DEPLOY_DIR/COMMIT`; read `vars.RPG_DEPLOY_DIR` rather than assuming the default |
| Redis | 7.4.10, `run_id af6e15c0f39c4debdc1679bc34aab22295970a93`, uptime 1617s at baseline |
| Client used | `backend/smoketest` — real `MsgAuth` → `MsgEnterWorld` → `MsgJoinToken` → `MsgInput`/`MsgSnapshot` flow, not a synthetic Redis client |

> **`develop` has moved since these numbers were taken.** They were measured
> against `4c4c58a`; `develop` is now `184a779`, which added gateway rate
> limiting, split secrets and client→gateway KCP encryption (#22). None of that
> touches the Redis client or the persistence path, so §0–§4 stand — but **G11
> (no `MsgAuth` response while Redis is down) sits in the auth path that #22
> changed**, so re-confirm G11 against `184a779` before anyone acts on it.
>
> **Done — G11 re-confirmed 2026-08-07 against `e3909d3`**, four releases past
> `184a779` and well past #22. Behaviour is unchanged; see
> [G11 re-confirmation](#g11-re-confirmation-2026-08-07-against-e3909d3).

> **This is a pre-G1 baseline, deliberately.** The drill measures the world as it
> is *before* game-server self-registration and heartbeating land. Everything
> below about "the registry never comes back on its own" is a measurement of the
> G1 gap, not a prediction of it. When G1 ships, re-run the drill: the
> [forced-DEL](#g1-evidence-forced-del-not-expiry) result is the one that should
> change, and it is the whole point of the fix.

#### 0. Baseline

`DBSIZE` **6**, full keyspace with type and TTL:

```
servers:id:gs-dotnet-map_01   hash     ttl=3268
servers:map:map_01            set      ttl=-1
servers:map:map_kcp           set      ttl=-1     <- stale, see below
events:game                   stream   ttl=-1
events:global                 stream   ttl=-1
pixel:events                  stream   ttl=-1
```

Smoke test green:

```
PASS  gateway_auth                3ms  transport=tcp map=map_01 server=:9200 (tcp)
PASS  gameserver_join          1.122s  snapshots=15 (keyframes=1 deltas=14) final_x=3.33 ack_tick=10
SMOKE=PASS
```

**Finding B1 — only the id hash carries a TTL; the map index set does not.**
`servers:id:*` expires (3600s, `register-gameserver.sh:55`), `servers:map:*` is
a set with `ttl=-1`. The baseline caught this mid-divergence: an older
registration `gs-kcp-final` had **already expired naturally** — no operator
action, just the 3600s TTL elapsing — leaving `servers:map:map_kcp` holding a
member whose hash was gone (`EXISTS servers:id:gs-kcp-final` → `0`).

Joining that map behaves correctly and self-heals:

```
FAIL  gateway_auth   3ms  error: enter world rejected: assign map: no available server for map map_kcp
# afterwards:  SMEMBERS servers:map:map_kcp -> (empty),  DBSIZE 6 -> 5
```

So the gateway `SREM`s dead members when it looks a map up, and an emptied set
disappears with it. The leak is real but bounded and lazy: an index set for a
map **nobody ever queries** is never cleaned. Error handling is graceful — no
crash, no stack trace to the client, correct "no available server" message.

#### 1. Redis killed (natural, non-destructive outage)

`docker stop rpg-redis` issued **10:04:45.830**, returned **10:04:46.725**.
Restarted at 10:05:44 → outage window ≈ **58s**.

| Observation | Measured | vs estimate |
|---|---|---|
| In-world client keeps receiving snapshots | ✅ **Yes.** A client that joined at ~10:04:43 stayed in-world for **42.2s spanning the entire outage** and received **286 `MsgSnapshot`** with correct movement. (Its `SMOKE=FAIL` line is my own `--min-snapshots 300` threshold being set above the ~6.8 snapshots/s the server actually delivers — not a server fault) | ✅ matches |
| Game server crashes | ✅ No. Container up throughout, tick loop uninterrupted | ✅ matches |
| Gateway crashes | ✅ No. Degraded, stayed up (Redis died *after* boot — the boot-time crash-loop G3 was not exercised) | ✅ matches |
| **New `MsgAuth`** | ❌ **Estimate was wrong.** Predicted `MsgAuthResp{OK:false, Error:"session creation failed"}` after ~5s. Actual: **the gateway sends no response at all.** The client hung and died on its own 10s deadline: `gateway auth: recv: read length: read tcp 127.0.0.1:48574->127.0.0.1:8000: i/o timeout` (attempt at 10:04:49.3, gave up 10:04:59.4) | ❌ **worse than estimated** — a real client gets a hang, not a rejection, so it cannot show the player an error or fail over |
| Operator-visible logging | ❌ **Zero application-level logs.** The gateway logged nothing about the failed auth. The only output was go-redis's own pool chatter, ~every 6–14s | new finding |

Gateway log for the whole outage — this is *everything* it said:

```
redis: 10:04:46 pool.go:762: redis: connection pool: failed to dial after 5 attempts: dial tcp 172.19.0.3:6379: connect: connection refused
redis: 10:05:00 pool.go:762: redis: connection pool: failed to dial after 5 attempts: dial tcp: lookup redis on 127.0.0.11:53: no such host
redis: 10:05:06 pool.go:762: ... no such host
redis: 10:05:20 pool.go:762: ... no such host
redis: 10:05:28 pool.go:762: ... no such host
redis: 10:05:39 pool.go:762: ... no such host
redis: 10:05:45 pool.go:762: ... connect: connection refused
```

**Finding B2 — the error changes shape mid-outage.** `connection refused` while
the container exists, then `lookup redis on 127.0.0.11:53: no such host` once
Docker deregisters the name. Any alert or retry logic that pattern-matches on
"connection refused" will miss most of a real outage.

#### 2. Recovery (clean restart, data intact)

| Event | Time | Δ |
|---|---|---|
| `docker start rpg-redis` issued | 10:05:44.377 | — |
| `docker start` returned | 10:05:45.532 | +1.15s |
| **First login attempt after start → `SMOKE=PASS`** | 10:05:46.707 | **+2.33s from issue** |

`gateway_auth` on that first attempt took 35ms (vs 3ms baseline — one
reconnect), the next run was back to 3ms. **No gateway restart was needed**;
go-redis reconnected transparently, as estimated. Measured RTO for a clean
Redis restart is **~2.3s**, comfortably inside the "<5s" estimate.

State after the restart:

```
DBSIZE 5
servers:id:gs-dotnet-map_01   ttl=3123      # was 3268 at 10:03; 145s elapsed -> TTL is
servers:map:map_01                          # absolute and persisted, it did NOT reset
XINFO GROUPS events:game    -> name gateway  consumers 1  pending 0
XINFO GROUPS events:global  -> name gateway  consumers 0  pending 0
grep -c NOGROUP <gateway logs>  -> 0
```

✅ Registry survived, ✅ consumer groups survived, ✅ relay resumed with no
`NOGROUP` hot-loop. **G4 is confirmed to be a data-loss-only failure mode, not a
restart failure mode** — a clean restart is safe.

#### G1 evidence (forced DEL, not expiry)

Everything above came from a **natural** event (a container stop, and a TTL that
expired on its own). This section is the opposite: a **deliberate, operator-issued
`DEL`** simulating data loss. Stated explicitly because the two are easy to
conflate and only one of them is a real-world spontaneous event.

```
DEL servers:id:gs-dotnet-map_01 servers:map:map_01   -> (integer) 2      DBSIZE 5 -> 3
```

Immediately after:

```
FAIL  gateway_auth   2ms  error: enter world rejected: assign map: no available server for map map_01
SMOKE=FAIL
```

The `rpg-gameserver` container was **healthy and ticking throughout**. It was
simply invisible. Polled every 10s for **70s**:

```
t+10s servers keys: []   t+20s []   t+30s []   t+40s []   t+50s []   t+60s []   t+70s []
```

**G1 confirmed by measurement: nothing re-registers. Ever.** The world stayed
unjoinable until a human restored it. This is the difference between a 2.3s
outage (§2, data survived) and an unbounded one (here, data lost) — same
process, same containers, same everything except whether Redis kept its keys.

##### Re-run after G1 shipped — this result inverted

As the pre-G1 note above asked for, the drill was re-run against a game server
built from `GameServer/Registry/` (the NativeAOT binary, not `dotnet run`). Same
disaster shape, harsher than a forced `DEL`: Redis was **stopped for 25s and
restarted**, so the entry expired on its own and nobody touched anything.

```
10:27:41  registry before  exists=1 ttl=14
10:27:41  docker stop rpg-redis
10:27:42  REDIS DOWN — no human will touch anything from here on
10:28:09  25s down. gameserver process alive=YES
10:28:09  docker start rpg-redis
10:28:10  REDIS UP
10:28:14  REGISTRY SELF-HEALED  ttl=15 mapidx=gs-drill
10:28:14  re-running smoke...
PASS  gateway_auth                5ms  transport=tcp map=map_drill server=127.0.0.1:19346 (tcp)
PASS  gameserver_join          1.107s  snapshots=15 (keyframes=1 deltas=14) final_x=3.33 ack_tick=10
SMOKE=PASS
```

**~4 seconds from Redis returning to a repaired registry — hash and map index
both — followed by a passing smoke run, with no human step.** The unbounded
outage is gone; what remains is bounded by how long Redis itself is down, which
is now G8's problem (the gateway still reads Redis on every `MsgEnterWorld`).

Run on a scratch `map_drill` against the live gateway so `map_01` was never
disturbed, which also proves wire compatibility: the gateway found an entry the
**C# server wrote**, with no gateway change.

#### 3. Backup and restore scripts — first real runtime exercise

Both scripts had been written but never run against a live stack until now.

`db/redis-backup.sh --dir /tmp/rb --keep 3` — **worked first try, 1.24s**:

```
[redis-backup] live dataset: 5 keys
[redis-backup] issuing BGSAVE (lastsave=1786010745)
[redis-backup] BGSAVE ok
[redis-backup]   ok: redis-20260806T100603Z.rdb (4.0K, 5 keys)
[redis-backup]   retention: 1 kept (limit 3)
```

`db/redis-restore.sh --file <rdb>` (scratch rehearsal) — **worked first try,
2.49s**, live instance untouched:

```
[redis-restore] RDB loaded cleanly
[redis-restore] restored dataset: 5 keys
[redis-restore]     2  servers:*    2  events:*    1  pixel:*
[redis-restore] rehearsal OK -- this backup is restorable
```

#### 4. The bug the drill found: `--mode live` restored nothing, and said `done`

Running the **same, just-rehearsed, provably-good 5-key RDB** through the live
path destroyed the dataset and reported success:

```
[redis-restore] wiping AOF + RDB on volume 'rpg-mmo-meta_redis-data' and injecting the snapshot
[redis-restore] starting 'rpg-redis'
[redis-restore] restored dataset: 0 keys          <-- five keys went in
[redis-restore] WARNING: the restored dataset is EMPTY -- was the backup taken from an idle stack?
[redis-restore] done                              <-- exit code 0
```

`DBSIZE` **0**. The dataset that existed before the restore was gone, the
snapshot had not been loaded, and the operator was told the restore was `done`.

**Root cause.** The header comment on the old script was half right. It knew the
AOF has to be deleted, and deleted it. What it got wrong was the next step: with
`--appendonly yes` and **no AOF manifest on disk**, Redis 7 does *not* fall back
to `dump.rdb`. It initialises an empty dataset and writes a fresh AOF base from
it. The startup log is unambiguous — no `Done loading RDB` line at all:

```
10:08:08.551 * Server initialized
10:08:08.555 * Creating AOF base file appendonly.aof.1.base.rdb on server start
10:08:08.561 * Ready to accept connections tcp
```

(Not a permissions problem — the container runs as uid 0, `dump.rdb` was present
at 460 bytes with a valid `REDIS0012` magic, `dir=/data`, `dbfilename=dump.rdb`.
Redis simply never opened it. This is the same reason the Redis manual says to
enable AOF with a runtime `CONFIG SET appendonly yes` rather than by restarting
into it.)

**Why the rehearsal did not catch it — the important part.** Scratch mode starts
its throwaway container with `--appendonly no`, so it loads the RDB and reports
5 keys. Live mode starts the compose container, which has `--appendonly yes`.
The two modes exercised *different Redis startup paths*, so a green rehearsal
was evidence about the file only, never about the restore. **A rehearsal that
does not run the production code path is not a rehearsal.**

**Fix (same PR).** `--mode live` no longer hands the RDB to the live container.
After wiping the AOF and injecting the snapshot it starts a short-lived **seed**
container over the live volume with `--appendonly no` (which does load the RDB),
issues `CONFIG SET appendonly yes` so Redis rewrites `appendonlydir` *from the
loaded dataset*, waits for `aof_rewrite_in_progress:0` +
`aof_last_bgrewrite_status:ok`, shuts it down, and only then starts the real
container — which now finds an AOF containing the snapshot. A **hard
verification gate** compares the live key count against the seed's and `die`s on
mismatch, because the failure mode was silent and silence is what made it
dangerous.

Re-run of the identical command with the fix, which is also how the stack was
recovered from the forced `DEL` above:

```
[redis-restore] seeding the AOF from the snapshot (temporary container, appendonly off)
[redis-restore] snapshot contains 5 keys; rewriting AOF from it
[redis-restore] AOF seeded
[redis-restore] starting 'rpg-redis'
[redis-restore] restored dataset: 5 keys
[redis-restore]     2  servers:*    2  events:*    1  pixel:*
```

**8.5s wall clock**, and end-to-end verification afterwards:

```
servers:map:map_01 / servers:id:gs-dotnet-map_01 present (ttl=2862)
aof_enabled:1   aof_last_write_status:ok
XINFO GROUPS events:game -> name gateway consumers 1 pending 0
PASS  gateway_auth      3ms  transport=tcp map=map_01 server=:9200 (tcp)
PASS  gameserver_join  1.12s  snapshots=15 (keyframes=1 deltas=14) final_x=3.33 ack_tick=10
SMOKE=PASS
```

#### Summary of RTO/RPO, now measured

| Scenario | RTO | RPO | Confidence |
|---|---|---|---|
| Redis container restart, volume intact | **2.3s** (measured, `docker start` → verified join) | **0** — AOF replayed, TTLs preserved absolutely | measured |
| Redis dataset lost, restore from backup | **~8.5s** of script + however long the operator takes to notice and pick a file | age of the newest RDB (per-deploy + cron) | measured |
| Redis dataset lost, **no** re-registration (today) | **unbounded** — measured at 70s and counting, ends only when a human runs `register-gameserver.sh` | — | measured (forced DEL) |
| In-progress gameplay, any of the above | **0** — 286 snapshots delivered across a 58s Redis outage | 0 | measured |

#### Corrections this drill forces on the rest of this document

1. The "New `MsgAuth` fails after ~5s with `MsgAuthResp{OK:false}`" row in the
   estimate table is **wrong**: there is no response, the client hangs to its
   own timeout. Worth filing alongside G6/G7 — call it **G11: the gateway
   silently stops responding to `MsgAuth` when Redis is down, instead of
   rejecting.** Evidence: this drill, §1.
2. `db/redis-restore.sh --mode live` **could not restore anything** before this
   PR. Any statement elsewhere that Redis backups were verified restorable was
   true only of the scratch path.

---

### G11 re-confirmation, 2026-08-07, against `e3909d3`

The original G11 measurement was taken on `4c4c58a`, before #22 changed the auth
path (gateway rate limiting, split `JOIN_TOKEN_SECRET`, client→gateway KCP
encryption). That made G11 the one drill result that could not be trusted to have
survived, so it was re-measured.

**It did survive. G11 is unchanged.**

| | |
|---|---|
| Deployed commit | `e3909d34b32b92b96204a813cda84dcc92690778` — `$RPG_DEPLOY_DIR/COMMIT` and the image tag on **both** `rpg-gateway` and `rpg-gameserver` agree |
| Gateway backend | `--backend=redis` **explicit** in `.Config.Cmd`, `REDIS_ADDR=redis:6379` — checked rather than assumed, because G10 means an unset `REDIS_ADDR` would have silently selected the in-memory backend and the whole drill would have measured nothing while passing |
| Client | `backend/smoketest`, real `MsgAuth` flow |

```
10:53:43.812  baseline           SMOKE=PASS   gateway_auth 5ms
10:53:57.055  REDIS DOWN
              FAIL gateway_auth  10.009s  i/o timeout          <- no response frame
10:54:07.135  smoketest returned (elapsed 10.07s)
10:54:08.436  redis restarted
10:54:26.347  registry present, ttl=11
10:54:27.541  SMOKE=PASS         gateway_auth 5ms
```

**No `MsgAuthResp`, no error frame, nothing** — the client burns its full 10s
deadline exactly as in the first drill. Gateway application logs for the whole
outage: **zero lines.** The only output was go-redis pool chatter, which is
library-level and says nothing about the request that was dropped.

**One detail the first drill did not capture.** The pool error changed partway
through the outage:

```
10:53:56  dial tcp 172.19.0.3:6379: connect: connection refused
10:54:06  dial tcp: lookup redis: i/o timeout          <- DNS, not TCP
```

Stopping the container removes its Docker DNS record, so after a few seconds the
failure stops being a fast refused-connection and becomes a **DNS resolution
timeout**. That makes G5 (no dial/read/write timeouts configured at all) worse
than it reads: the stall budget is not just the 5s dial default, it also includes
resolver timeouts nobody has bounded. A Redis outage on a real host — where the
DNS name may resolve but the host blackholes packets — can therefore hang longer
than the 10s seen here, not less.

**On the recovery number, deliberately not quoted as a heal time.** Redis was back
at 10:54:08 and the first registry probe ran at 10:54:26, so the entry was already
present when it was first looked at. That is an **upper bound of 18s, not a
measurement**. The properly-measured self-heal figure remains the ~4s from the
[post-G1 re-run](#re-run-after-g1-shipped--this-result-inverted); this run only
confirms recovery happens and is not a new, better number.

---

## Failure drill: PostgreSQL restore

**Drill run: 2026-09-24, against `k3d-rpg-dev`.** The first time either PostgreSQL
database was ever restored from a backup. Until then `db/restore.sh` had been written and
never run, and the Redis drill above was the only rehearsal.

### What the drill found before it restored anything

**CD's backup had been backing up nothing.** Dev and staging keep their databases in the
cluster (`statefulset/postgres-meta`, `statefulset/postgres-game`), but `db/backup.sh`
only knew the compose containers — which the k8s deploy stops. Called with
`--skip-missing`, as CD calls it, it printed:

```
[backup] WARNING: container 'rpg-postgres' not running -- skipping meta
[backup] WARNING: container 'rpg-postgres-game' not running -- skipping gamestate
[backup] done
```

and the `Back up databases` job went green. That is the checkpoint that gates schema
migrations. Both scripts now take `--kube-context` (CD passes it when
`vars.DEPLOY_MODE == 'k8s'`), and `backup.sh` reports how many databases it actually
dumped, raising a `::warning::` annotation when the answer is zero.

### The restore failed the first time — and the check that should have caught it could not

| Database | First attempt | Cause |
|---|---|---|
| gamestate (16 KiB) | restored | fits in one transport chunk |
| **meta (130 KiB)** | **`could not read from input file: end of file` — 0 users restored** | the staged archive was truncated |

`restore.sh` staged the archive inside the database pod with `kubectl exec -i … cat >`.
Measured directly, that transport truncates **nondeterministically at 32 KiB multiples**
— a 133030-byte archive arrived as 32768, 98304 and 131072 bytes on three tries — while
`kubectl cp` was exact 5/5 in both directions and `docker exec -i` (compose mode) was exact
5/5. Streaming *out* through `kubectl exec` stdout was exact 3/3, so the dumps themselves
were intact; only uploads were affected.

The verification that should have caught a bad archive could not. Both scripts checked
with `pg_restore --list`, which reads only the table of contents at the **head** of the
file. Negative control: an archive truncated to 131072 of 133030 bytes —

| Check | Result on the truncated archive |
|---|---|
| `pg_restore --list` (old) | **passed — would have been accepted as a valid backup** |
| `pg_restore -f /dev/null` (new, reads every data block) | rejected |

Now: k8s mode stages with `kubectl cp`, every staged copy is compared to the local file by
md5 before anything reads it, and both scripts verify with a full read. `restore.sh`
verifies *after* staging, against the staged copy, and refuses before creating anything.

### Result after the fixes

Fresh backup in k8s mode, each database restored into a scratch database in the same
instance, compared with the live one (no writes to live after the dump, so equality means
something):

| | Live | Restored |
|---|---|---|
| meta: tables | 20 | 20, **exact row counts identical** |
| meta: users / devices / wallet ledger / storage | 500 / 499 / 25 / 560 | same |
| meta: md5 over every user's id, username and wallet | `74d88c27916d…` | `74d88c27916d…` |
| gamestate: `player_states` | 316 rows, md5 `a96b7f1ea64e…` | identical |
| gamestate: `schema_migrations` | `1` (2026-08-18) | identical |

Truncated archive fed to `restore.sh`: refused with `not a complete, readable pg_restore
archive`, exit 1, and no scratch database created.

**Rehearse with:**

```bash
db/backup.sh  --kube-context k3d-rpg-dev --dir /tmp/bk
db/restore.sh --kube-context k3d-rpg-dev --file /tmp/bk/meta/meta-<stamp>.dump \
              --db meta --target nakama_drill --yes
# compare, then: DROP DATABASE nakama_drill
```

**Redis** had the same compose-only target and was fixed separately (#430) — see
"Failure drill: Redis on k3d" below.

## Failure drill: Redis on k3d

**Drill run: 2026-09-24, against `k3d-rpg-dev` and the dev compose Redis.** Closes #430.

`redis-backup.sh` targeted the compose `rpg-redis`, which the k8s deploy stops, so every dev
and staging deploy logged `container 'rpg-redis' not running -- skipping redis backup` and
moved on. Both Redis scripts now take `--kube-context` (CD already passes
`BACKUP_KUBE_CONTEXT` for k8s environments, so no workflow change was needed).

### The verification was the same weak kind the PostgreSQL one was

| Check | On an RDB truncated by 40 bytes (10039 of 10079) |
|---|---|
| old: `REDIS` magic + size > 16 (its comment said it "catches truncation") | **passed** |
| new: `redis-check-rdb` inside the container (whole file, CRC64) + md5 of the local copy against the file in the container | rejected |

### Live restore on k3d, and why a key count is not a verification

k8s live mode mirrors the compose procedure: scale `statefulset/redis` to 0, seed the PVC
from a pod running `--appendonly no` (so the RDB is actually loaded), `CONFIG SET appendonly
yes` so `appendonlydir` is rewritten from the loaded data, scale back to 1.

The gate used to be `live DBSIZE == snapshot DBSIZE`. That cannot tell "restored" from "kept
the old dataset of the same size" — the exact failure the August drill found — and it is
flaky against a correct restore, because `servers:id:*` carry a 10–15 s TTL (a snapshot of 7
keys loads as 4 once they expire) and live servers re-register the moment Redis is back. Both
modes now use:

1. **A sentinel** written into the live Redis just before it stops. It cannot be in any
   earlier snapshot, so if it survives the restore, the old dataset did.
2. **Every durable key** (no TTL) in the snapshot must exist afterwards with the same type;
   extra keys from live writers are allowed.

**Mutation:** re-introducing the August bug (drop `dump.rdb` next to the old AOF and restart)
makes the script fail with `the sentinel written before the restore is still there -- the
OLD dataset survived`.

### Results

| | k3d dev | compose dev |
|---|---|---|
| backup | `ok … 7 keys`, verified | `ok … 11 keys` (736 KB), verified |
| marker written **after** the backup | gone after restore | gone after restore |
| key written **before** the backup | — | kept |
| durable keys after restore | all 4 present with types | all 11 present |
| registry after restore | 3 `servers:id:*` re-registered within ~20 s | — |
| second restart | **identical** durable set, `DB loaded from append only file` | — |
| environment afterwards | verify layers 2–4: **11 PASS, 0 FAIL**, full smoke | — |

The second-restart row is the one that matters: the in-memory dataset after a restore proves
nothing about durability — only an AOF rebuilt from the snapshot survives the next restart.

**Rehearse with:**

```bash
db/redis-backup.sh  --kube-context k3d-rpg-dev --dir /tmp/rb
db/redis-restore.sh --file /tmp/rb/redis-<stamp>.rdb                      # scratch, safe
db/redis-restore.sh --file /tmp/rb/redis-<stamp>.rdb --mode live --yes \
                    --kube-context k3d-rpg-dev                            # DESTRUCTIVE
```

## Data durability: Redis

Config in effect (`docker-compose.yml:134-143`):

```
--appendonly yes          # AOF on: every write appended
--appendfsync everysec    # fsync once per second  -> worst-case loss window = 1s
--save 60 1000            # RDB snapshot if >=1000 keys changed in 60s
--maxmemory-policy noeviction   # ADR-4: this is a system of record, not a cache
--maxmemory 128mb         # #202: refuse writes while alive, do not get OOM-killed
```

Verify it is actually applied (config drift is real — the compose file is not
proof):

```bash
cd backend/deploy
docker.exe exec rpg-redis redis-cli CONFIG GET appendonly appendfsync save maxmemory-policy maxmemory
docker.exe exec rpg-redis redis-cli INFO persistence | grep -E 'aof_enabled|rdb_last_bgsave_status|aof_last_write_status'
```

- **RPO on a clean container restart: 0.** The AOF is fsynced and replayed.
- **RPO on an unclean host crash: ≤1s** of writes (`appendfsync everysec`).
- **RPO on volume loss: total** → and total loss of the registry is the
  unbounded outage described at the top. Back Redis up (below).

`maxmemory` is set to `128mb` (#202), half the cluster pod's `limits.memory:
256Mi`, and `noeviction` is what it enforces: at the ceiling Redis refuses writes
with `OOM command not allowed when used memory > 'maxmemory'` and keeps serving
reads, rather than being OOM-killed by the kernel and losing sessions, the
registry and the stream together. **Treat that error as a capacity page, not an
incident to silence** — the instance is healthy and the data is intact; what is
full is the budget. Do not raise `maxmemory` on its own: the gap to the pod limit
is the room a persistence fork needs for copy-on-write, so both move together.

Until #202 this was unset, and `noeviction` therefore had nothing to enforce.
If you are reading an older backup's config, expect no `maxmemory` line and no
`MAXLEN` on the stream.

---

## Backup and restore: Redis

New in this change, mirroring the PostgreSQL pair in `DATABASE.md`:

| Script | What it does |
|---|---|
| `backend/deploy/db/redis-backup.sh` | `BGSAVE`, wait for `LASTSAVE` to advance, verify `rdb_last_bgsave_status=ok`, stream `/data/dump.rdb` out over `docker exec cat`, verify the `REDIS` magic, timestamp, prune to `--keep` |
| `backend/deploy/db/redis-restore.sh` | Loads an RDB into a **throwaway scratch container** (default) or over the live instance (`--mode live --yes`) |

```bash
cd backend/deploy

db/redis-backup.sh                          # -> $BACKUP_DIR/redis/redis-<UTC>.rdb, keep 7
db/redis-backup.sh --dir /tmp/rb --keep 3
db/redis-backup.sh --skip-missing           # container absent -> warn, exit 0

db/redis-restore.sh --file /tmp/rb/redis-20260806T041500Z.rdb          # rehearse (safe)
db/redis-restore.sh --file <rdb> --mode live --yes                     # real recovery
```

CD runs `redis-backup.sh --skip-missing` in the `db-migrate` job alongside the
PostgreSQL dumps, so every deploy leaves a Redis checkpoint under
`$BACKUP_DIR/redis/`.

**The Redis step is deliberately non-fatal; the PostgreSQL step is not.** The PG
dump gates a schema migration — deploying past a failed dump risks
unrecoverable data — so a failure there aborts the deploy. Redis holds only
transient or reconstructible state per ADR-4: sessions expire and clients
re-auth, and the registry and event streams are rebuilt by running servers. A
missing Redis checkpoint is worth a `::warning::`, never a blocked deploy.

(This is now literally true rather than aspirational: with G1 fixed, the registry
*is* rebuilt by running servers, within one heartbeat interval of Redis coming
back. No manual step, and no reason to block a deploy on a Redis dump.)

Cron it on the VPS the same way as the DB backups:

```cron
17 3 * * * cd /opt/rpg-mmo/deploy && db/redis-backup.sh --skip-missing >> /var/log/rpg-backup.log 2>&1
```

### The AOF trap (why a naive restore silently does nothing)

The server runs with `--appendonly yes`. **On startup Redis prefers the AOF over
the RDB.** Dropping a `dump.rdb` next to an existing `appendonlydir` restores
*nothing*: the server comes back with the old dataset and the operator believes
the restore worked. `redis-restore.sh` therefore removes
`appendonlydir`/`appendonly.aof` before injecting the RDB, in both modes. Do not
hand-roll this with `docker cp`.

**And deleting the AOF is still not enough** — the trap inside the trap, found
by the [drill](#4-the-bug-the-drill-found---mode-live-restored-nothing-and-said-done)
and fixed in the same change. With `appendonly yes` and *no* AOF manifest on
disk, Redis 7 does **not** fall back to `dump.rdb`: it starts **empty** and
writes a fresh AOF base from that empty dataset. The naive sequence "wipe AOF →
drop RDB → start" therefore destroys the dataset and loads nothing, with a
zero exit code. This document previously asserted the opposite; it was wrong.

`redis-restore.sh --mode live` never hands the RDB to the live container. It
runs a short-lived **seed** container over the live volume with `--appendonly
no` (which *does* load the RDB), flips `CONFIG SET appendonly yes` so Redis
rewrites the AOF **from the loaded dataset**, waits for the rewrite to finish,
then starts the real container — and finally compares key counts, failing hard
on mismatch.

**Consequence for rehearsals:** scratch mode starts Redis with `--appendonly no`
and live mode does not, so the two exercise different startup paths. A green
rehearsal proves the *file* is restorable. It does not prove the *live restore
path* works. Both matter; never read one as the other.

(`docker cp` is also avoided for a second reason: under WSL, `docker.exe`
translates host paths and absolute `/mnt/*` destinations fail. Both scripts move
bytes through `docker exec`/`docker run -i` stdio instead.)

### After any Redis restore — the step people forget

There is no longer a step people forget: sessions in the snapshot are stale
(clients re-auth, which is fine) and the **server registry repairs itself**. Any
entry the snapshot restored is either refreshed by its owner or expires within
15s, and every live server re-registers within one heartbeat interval. Verify
rather than repair:

```bash
docker.exe exec rpg-redis redis-cli --scan --pattern 'servers:*'
# Expect one servers:id:<server_id> per live server within ~5s, each with a TTL
# between 1 and 15. A key with TTL -1 (no expiry) would be a bug — nothing
# writes a TTL-less registry entry any more.
docker.exe exec rpg-redis redis-cli TTL servers:id:gs-dotnet-map_01
```

---

## Off-host backups

Everything above writes its dumps to a directory **on the same host** as the
databases (`BACKUP_DIR`, default `/var/backups/rpg-mmo`). Losing the VM, its disk
or the provider account loses the live data **and** every backup of it. Off-host
backups close that gap: `db/offsite-backup.sh` encrypts the newest local dump
set and copies it to an S3-compatible bucket, and `db/offsite-restore.sh` brings
a set back.

> **Status: running on the cloud test VM, and restored once onto a fresh VM.**
> The unit tests in `db/tests/` replace `age` and the `aws` CLI with local fakes,
> so they prove the script logic (nothing unencrypted is uploaded, a bad checksum
> is refused, retention picks only old sets). Beyond that:
>
> - `rpg-offsite-backup.timer` on the live test VM has written complete sets to
>   the real bucket (variant B, `rpg-mmo/test-cloud/`, `ap-southeast-2`) daily
>   since 2026-12-08T16:34Z.
> - On 2026-12-09 the newest set (`20261209T032133Z`) was downloaded, verified,
>   decrypted and restored onto a **fresh** VM, and a smoke test passed against
>   it. Record, timings and gaps found: [`drills/2026-12-09-dr-drill.md`](drills/2026-12-09-dr-drill.md).
> - Per-tenant sets (task 10.5) were backed up off host once on the same VM, from a
>   throwaway tenant, by a timer-triggered run on 2026-12-14; a forced failure raised
>   `TenantBackupFailed`. The tenant units were removed afterwards, so no tenant timer
>   runs there now. See
>   [Per-tenant backups](#per-tenant-backups) and
>   [`drills/2026-12-14-tenant-backups.md`](drills/2026-12-14-tenant-backups.md).
> - On 2026-12-15 a throwaway tenant with 12.5 MB of plaintext dumps was backed up on
>   the test VM and restored with `tenant/restore-tenant.sh` on a **second** VM. All
>   counts and checksums matched and a sealed smoke test passed. Measured: RPO 10.8 s
>   (backup right after the last write), RTO 1 min 17 s (restore start to smoke PASS).
>   See [Per-tenant restore](#per-tenant-restore) and
>   [`drills/2026-12-15-tenant-restore.md`](drills/2026-12-15-tenant-restore.md).
>
> The 2026-12-09 drill restored about 85 KB of plaintext dumps. **Do not extrapolate its
> timings to real data.** Rows in the RPO/RTO tables below that the drill did not
> exercise stay UNMEASURED.
>
> **Open risks from the drill (owner action):** the live VM encrypts to a single
> age recipient and the matching identity exists on one machine only. This
> document requires two recipients and two copies (see
> [Encryption](#encryption-age-public-keys-only)); until that is done, losing
> that one identity makes every off-host set unreadable.

### What is copied

The newest file of each kind, picked by the UTC stamp in its name (the names
`backup.sh` and `redis-backup.sh` already write):

| Local file | Written by |
|---|---|
| `$BACKUP_DIR/meta/meta-<stamp>.dump` | `db/backup.sh` |
| `$BACKUP_DIR/gamestate/gamestate-<stamp>.dump` | `db/backup.sh` |
| `$REDIS_BACKUP_DIR/redis-<stamp>.rdb` (default `$BACKUP_DIR/redis`) | `db/redis-backup.sh` (skip with `--no-redis` or `OFFSITE_INCLUDE_REDIS=0`) |

Each one becomes one remote object. A run is one **set**, named by the UTC time
of the offsite run:

```
<OFFSITE_S3_URI>/<SET_ID>/meta-<stamp>.dump.age
<OFFSITE_S3_URI>/<SET_ID>/gamestate-<stamp>.dump.age
<OFFSITE_S3_URI>/<SET_ID>/redis-<stamp>.rdb.age
<OFFSITE_S3_URI>/<SET_ID>/manifest.txt             # uploaded last
```

`manifest.txt` is plain text: the set id, creation time, git sha of the deploy
repo, host name, and one line per object with the **ciphertext** sha256, size and
the source dump name. It is uploaded last, so **a set without `manifest.txt` is
incomplete** and restore ignores it. It holds no secret, but it does reveal the
host name and file sizes to anyone who can read the bucket.

The manifest and its sha256 values guard against **corruption** (a truncated or
damaged download), not against **forgery**. `manifest.txt` is not signed: a party
that can write to the bucket can replace a set together with its manifest, and
restore will accept it if the hashes match and it decrypts. Protect the bucket
write key accordingly: keep it on the VM only in a root-only file, scope it to
this prefix, and rotate it if the VM is ever suspected of compromise.

**Not in the set:** `.env` files, TLS keys, JWT/Nakama secrets and the MinIO
object-storage buckets (`OBJECT-STORAGE.md`). A restored database is useless
without the secrets the services were running with: keep those in your secret
store, separately from this bucket.

### Encryption: age, public keys only

Files are encrypted with [age](https://age-encryption.org) to one or more
**recipient public keys** before they leave the host. The VM holds public keys
only. **The private key (the age identity) must never be on the VM.** Anyone who
roots the VM can then read the bucket credentials but still cannot decrypt the
backups.

Create the identity on an operator workstation, never on the server:

```bash
age-keygen -o rpg-offsite-identity.txt     # prints "Public key: age1..."; the file holds the private key
age-keygen -y rpg-offsite-identity.txt     # print the public key again
```

- **age version.** A post-quantum recipient (`age1pq1...`, identity
  `AGE-SECRET-KEY-PQ-1...`) needs **age 1.3 or newer**, on the VM that encrypts
  and on every machine that decrypts. Ubuntu 24.04 `apt install age` ships 1.1.1,
  which cannot read such an identity and fails with
  `age: error: ... unknown identity type` (the restore script stops before it
  decrypts anything). Install the release binary instead:

  ```bash
  curl -fsSL https://github.com/FiloSottile/age/releases/download/v1.4.0/age-v1.4.0-linux-amd64.tar.gz | tar -xz
  sudo install -m 0755 age/age age/age-keygen /usr/local/bin/
  age --version        # must print 1.3 or newer
  ```

  `/usr/local/bin` comes before `/usr/bin` in `PATH`, so it wins over an apt copy.
- Put **only the `age1...` public key** on the VM (`OFFSITE_AGE_RECIPIENTS` or a
  recipients file, `OFFSITE_AGE_RECIPIENTS_FILE`).
- Keep the identity file in at least **two** places held by different people
  (password manager plus an offline copy). **A lost identity means every
  off-host backup is unreadable.** That is the price of the VM never holding it.
- Use **two recipients** from the start (the operator's key and an escrow key
  kept by someone else). Either identity can decrypt. To rotate, add the new
  public key, run, and keep the old identity until the last set encrypted only to
  it has aged out (`OFFSITE_RETENTION_DAYS`).

The script is **fail closed**: no recipient, a missing tool (`age`, `aws`,
`sha256sum`), an unset `OFFSITE_S3_URI`, an encryption failure, an upload failure
or a size mismatch after upload all exit non-zero with a message naming the step.
It never falls back to uploading plaintext, and refuses to upload any file that
is not an age ciphertext produced in the same run.

### Why the `aws` CLI and not rclone

Both would work. The `aws` CLI is the smaller change: one binary, nothing to
configure, and credentials come only from the standard environment
(`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`,
`AWS_DEFAULT_REGION`), an `AWS_PROFILE`, or the instance role. The same CLI
talks to AWS S3, Cloudflare R2, Backblaze B2 (S3 API) and MinIO by adding
`--endpoint-url`, which the script does when `OFFSITE_S3_ENDPOINT` is set.
rclone needs a remote definition in `rclone.conf`: one more file on the VM that
holds credentials.

Credentials are **never accepted as arguments and never printed**. Install
`aws` (v2), `age` and `sha256sum` on the VM; the scripts check for them first.

### Configuration

All keys are optional until you enable the feature. `.env.example` lists them,
commented and empty.

| Key | Default | Meaning |
|---|---|---|
| `OFFSITE_S3_URI` | none (required) | `s3://bucket/prefix`. One prefix per stack or tenant |
| `OFFSITE_S3_ENDPOINT` | AWS S3 | Endpoint URL for R2, B2, MinIO |
| `OFFSITE_AGE_RECIPIENTS` | none | Space- or comma-separated `age1...` public keys |
| `OFFSITE_AGE_RECIPIENTS_FILE` | none | Recipients file, one key per line. Use either or both; none at all fails |
| `OFFSITE_RETENTION_DAYS` | `35` | Script mode: remote sets older than this are deleted. Lifecycle mode: the bucket's expected current-version window, used only for reporting. Integer >= 1 |
| `OFFSITE_PRUNE_MODE` | `script` | `script`: the script deletes expired sets after a successful upload (Variant A). `lifecycle`: the script never calls `aws s3 rm`; the bucket lifecycle deletes (Variant B). Any other value exits `2` |
| `OFFSITE_KEEP_MIN` | `7` | Script mode: the newest N complete sets (with `manifest.txt`; the set uploaded in this run included) are never deleted, even when older than the window. Integer >= 1, else exit `2` |
| `OFFSITE_MAX_AGE_HOURS` | `26` | The newest local dump older than this fails the run instead of shipping a stale set |
| `OFFSITE_INCLUDE_REDIS` | `1` | `0` skips the Redis RDB |
| `BACKUP_DIR`, `REDIS_BACKUP_DIR` | as in `backup.sh` / `redis-backup.sh` | Where to find the local dumps |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_DEFAULT_REGION` | none | Bucket credentials. Not needed on AWS with an instance role |

Set the credentials in the environment of the backup job (see
[Scheduling](#scheduling-systemd-timer-preferred)), **not** in a file inside the
repository checkout.

### Bucket notes

Use a dedicated bucket, or at least a dedicated prefix per stack, and a key that
can reach only that prefix. Two supported variants:

- **Variant A (delete-capable key):** **put, get, list and delete on the prefix,
  nothing else.** Delete is needed because the script prunes old sets
  (`OFFSITE_PRUNE_MODE=script`, the default, 35 days, newest 7 sets always kept). For restore
  use a second key that can only **get and list**.
- **Variant B (no-delete role):** put, get and list only; retention is the bucket
  lifecycle, and `OFFSITE_PRUNE_MODE=lifecycle` with `OFFSITE_RETENTION_DAYS=35` makes the
  script report only and never delete. See
  [Variant B](#variant-b-no-delete-role-retention-by-bucket-lifecycle-aws-s3).

The rest of this section describes variant A unless it says otherwise.

| Provider | `OFFSITE_S3_ENDPOINT` | `AWS_DEFAULT_REGION` | Notes |
|---|---|---|---|
| AWS S3 | leave empty | bucket region | IAM policy below. Prefer an instance role over a stored key |
| Cloudflare R2 | `https://<account-id>.r2.cloudflarestorage.com` | `auto` | Create an API token scoped to the one bucket |
| Backblaze B2 | `https://s3.<region>.backblazeb2.com` | the region in the endpoint | Create an application key restricted to the one bucket and a file-name prefix |
| MinIO | `https://<host>:9000` (your URL) | `us-east-1` | Policy limited to the prefix |

AWS IAM policy for the backup key (placeholders: `my-bucket`, `rpg-mmo/tenant-a`):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["s3:ListBucket"],
      "Resource": "arn:aws:s3:::my-bucket",
      "Condition": { "StringLike": { "s3:prefix": ["rpg-mmo/tenant-a/*", "rpg-mmo/tenant-a/"] } } },
    { "Effect": "Allow", "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::my-bucket/rpg-mmo/tenant-a/*" }
  ]
}
```

`GetObject` is needed on the backup key too, because the script verifies each
upload with a `head-object` call.

Two cautions that were not needed on AWS S3 with an instance role (the only
provider exercised, in variant B), and have not been tried on other providers:

- Recent `aws` CLI v2 releases add integrity checksums to uploads by default, and
  some S3-compatible providers reject them. If a provider answers with a checksum
  or "not implemented" error, set `AWS_REQUEST_CHECKSUM_CALCULATION=when_required`
  in the job environment.
- The backup key can delete, so whoever takes the VM can delete the remote
  backups too. **Optional hardening:** enable bucket versioning or object lock
  (R2, B2 and MinIO have equivalents) so deleted or overwritten objects stay
  recoverable for a period. It costs extra storage and is not required by the
  scripts. The next section describes a stronger variant: a role that cannot
  delete at all.

#### Variant B: no-delete role, retention by bucket lifecycle (AWS S3)

This is the variant used on the cloud test VM. It is a supported alternative to
the delete-capable key above (variant A, which stays valid). Whoever takes the
VM can add objects but cannot delete them, because the role holds no
`s3:DeleteObject`. `PutObject` can still overwrite a current version. An
overwritten or expired object stays recoverable as a noncurrent version for 7
days, until the noncurrent lifecycle rule purges it.

| Part | Setting |
|---|---|
| Bucket | Versioning **on**. Dedicated bucket, or one prefix per stack |
| Lifecycle | Expire current versions after **35 days**; expire noncurrent versions after **7 days**; abort incomplete multipart uploads after **2 days** |
| Credentials | An EC2 **instance role** on the VM (no stored access key; leave `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` unset) |
| Role scope | One prefix: `s3:ListBucket` conditioned on the prefix; `s3:PutObject` and `s3:GetObject` on the prefix objects; **no** `s3:DeleteObject` |
| Script | `OFFSITE_PRUNE_MODE=lifecycle` and `OFFSITE_RETENTION_DAYS=35` |

Why `OFFSITE_PRUNE_MODE=lifecycle`: in script mode, after a successful upload the script
runs `aws s3 rm --recursive` on each set older than the retention window (see
[Retention](#retention)). The role cannot delete, so that call would fail with
access denied and the run would exit 1 even though the new set is complete. In
lifecycle mode the script **never** calls `aws s3 rm`; retention is only the bucket
lifecycle. `OFFSITE_RETENTION_DAYS=35` is then the lifecycle's current-version window
as the script expects it (see [Lifecycle check](#lifecycle-check-variant-b)). Keep the
lifecycle window (35 days) at least as long as the retention you want to restore from.

> **Superseded:** earlier revisions of this page set `OFFSITE_RETENTION_DAYS=36500`
> (about 100 years, so no set was ever old enough to delete). That still works, because
> the script never finds an expired set, but it is superseded by
> `OFFSITE_PRUNE_MODE=lifecycle`: `36500` hides a missing or too long lifecycle rule,
> while lifecycle mode reports it.

The script needs only what the role grants: `aws s3 ls` on the prefix
(`ListBucket`), `aws s3 cp` uploads (`PutObject`), and `head-object` size checks
(`GetObject`). `AbortMultipartUpload` is not granted, so an upload that dies
midway leaves its parts until the 2 day lifecycle rule removes them.

Example instance-role policy (placeholders: `example-backup-bucket`,
`rpg-mmo/tenant-a`):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["s3:ListBucket"],
      "Resource": "arn:aws:s3:::example-backup-bucket",
      "Condition": { "StringLike": { "s3:prefix": ["rpg-mmo/tenant-a/*", "rpg-mmo/tenant-a/"] } } },
    { "Effect": "Allow", "Action": ["s3:PutObject", "s3:GetObject"],
      "Resource": "arn:aws:s3:::example-backup-bucket/rpg-mmo/tenant-a/*" }
  ]
}
```

Example lifecycle configuration (apply with
`aws s3api put-bucket-lifecycle-configuration --bucket example-backup-bucket --lifecycle-configuration file://lifecycle.json`):

```json
{
  "Rules": [
    {
      "ID": "expire-offsite-backups",
      "Status": "Enabled",
      "Filter": { "Prefix": "rpg-mmo/tenant-a/" },
      "Expiration": { "Days": 35 },
      "NoncurrentVersionExpiration": { "NoncurrentDays": 7 },
      "AbortIncompleteMultipartUpload": { "DaysAfterInitiation": 2 }
    }
  ]
}
```

Enable versioning first:
`aws s3api put-bucket-versioning --bucket example-backup-bucket --versioning-configuration Status=Enabled`.
On a versioned bucket, expiring a current version adds a delete marker and
keeps the data as a noncurrent version for 7 more days; the noncurrent rule then
removes it.

If the bucket policy must also be locked down, deny `s3:DeleteObject*` and
`s3:PutBucketVersioning` for the role principal, for example
`arn:aws:iam::<ACCOUNT_ID>:role/example-backup-role`. Restore from a different
principal that has get and list only, as in variant A.

Limits of this variant: a restore to a point older than 35 days is impossible,
and the lifecycle, not the script, decides what is kept. In lifecycle mode the dry run
prints `retention would delete: nothing (lifecycle mode; bucket lifecycle expires sets after 35 days)`.

##### Lifecycle check (Variant B)

In lifecycle mode the script reports on the bucket rule so a missing or wrong rule shows up
before it costs a restore point:

- **Overdue sets (dry run and `--apply`).** A set whose id is older than
  `OFFSITE_RETENTION_DAYS` + 2 days is printed as
  `WARNING: retention: lifecycle overdue: <set>` on stderr. The 2 days cover S3 rounding
  expiry to the next UTC midnight and running it asynchronously. A warning means the bucket rule
  is missing, disabled or longer than `OFFSITE_RETENTION_DAYS`. The run does not fail.
- **Rule check (dry run only, best effort).** The script calls
  `aws s3api get-bucket-lifecycle-configuration --bucket <bucket>` and prints each enabled
  rule that covers the configured prefix with its `Expiration.Days` and
  `NoncurrentVersionExpiration.NoncurrentDays`. It warns when no enabled rule covers the
  prefix or when `Expiration.Days` differs from `OFFSITE_RETENTION_DAYS`. When the rule is
  unreadable it prints one `lifecycle: cannot read bucket lifecycle (<reason>); verify it as an operator`
  line, where `<reason>` is the AWS error code (for example `AccessDenied`) or `aws exit <n>`, and goes on.
  **The Variant B instance role has no `s3:GetLifecycleConfiguration` by design**, so on a
  Variant B host this line is the expected output, not a fault; the operator checks the rule from
  an admin principal (step 3 below). The check never fails the dry run, and rules that filter by tag or `And`
  are not evaluated.

##### Migrate an existing Variant B host (operator steps)

Not applied by any automated session. The cloud test VM still has `OFFSITE_RETENTION_DAYS=36500`
until an operator does this:

1. Edit `/etc/rpg-mmo/offsite.env`: replace `OFFSITE_RETENTION_DAYS=36500` with
   `OFFSITE_RETENTION_DAYS=35` and add `OFFSITE_PRUNE_MODE=lifecycle`.
2. Dry run with the same environment as the service:
   `sudo systemd-run --pty --wait -p EnvironmentFile=/etc/rpg-mmo/offsite.env bash -c 'cd /opt/rpg-mmo/deploy && db/offsite-backup.sh'`
   (or, from a shell that already exports those variables, `db/offsite-backup.sh`). Expect
   `retention would delete: nothing (lifecycle mode; ...)` and no `lifecycle overdue` warning.
3. Verify the bucket lifecycle from an admin principal (the instance role cannot read it):
   `aws s3api get-bucket-lifecycle-configuration --bucket <bucket>`. It must show
   `Expiration.Days` 35, `NoncurrentVersionExpiration.NoncurrentDays` 7 and
   `AbortIncompleteMultipartUpload.DaysAfterInitiation` 2 on the prefix.
   Measured on the cloud test VM bucket on 2026-12-17 (admin principal): one enabled rule
   `expire-backups` with an empty prefix (the whole bucket), `Expiration.Days` 35,
   `NoncurrentVersionExpiration.NoncurrentDays` 7 and `AbortIncompleteMultipartUpload.DaysAfterInitiation` 2. It already
   matches, so no lifecycle change is needed there; only the env file edit in step 1.
4. Only if the lifecycle is not 35/7/2 (a bucket that does not match): apply the example above with
   `aws s3api put-bucket-lifecycle-configuration --bucket <bucket> --lifecycle-configuration file://lifecycle.json`.
   This changes what the bucket deletes and needs run-lead or operator authorization; the
   instance role has no permission for it, so run it from an operator principal.

### Dry run and `--apply`

**The default is a dry run.** It validates the configuration and the tools,
prints the plan (which local files, which remote keys, which remote sets
retention would delete) and changes nothing remote. It does not encrypt. Listing
the bucket for the prune plan is read-only and is allowed; if that listing fails
the dry run prints a warning.

```bash
cd backend/deploy
db/offsite-backup.sh                      # dry run: print the plan only
db/offsite-backup.sh --apply              # encrypt, upload, verify, write manifest, prune
db/offsite-backup.sh --apply --no-redis   # PostgreSQL only
db/offsite-backup.sh --apply --dir /tmp/bk
```

`--apply` encrypts each file into a private temporary directory (mode 0700,
removed on exit), uploads each `.age` object, checks the remote size with
`head-object` against the local ciphertext size, uploads `manifest.txt` last, and
only then prunes. Exit codes: `0` ok, `1` failure, `2` bad usage.

**Run the dry run first on every new host**, check the plan, then `--apply` once
by hand before scheduling it.

### Retention

After a successful upload, in `OFFSITE_PRUNE_MODE=script` (default) remote sets whose
`SET_ID` is older than `OFFSITE_RETENTION_DAYS` (default 35) are deleted. The age comes from the
`SET_ID` in the prefix name, **not** the object's `LastModified`. Prefixes that
are not a set id are never touched, and the set uploaded in this run is never
pruned. A failed upload prunes nothing. The local retention (`BACKUP_KEEP`,
default 7 per database) is independent.

- **Keep-min.** The newest `OFFSITE_KEEP_MIN` (default 7) complete set ids (a `manifest.txt`
  present; found with one recursive listing), counted in lexical order of the stamp and including
  the set just uploaded, are never deleted, even when older than the window. An incomplete set
  left by a failed upload takes no keep-min slot, so failed runs cannot push the last complete
  sets out of the protected window; expired incomplete sets are deleted. This protects the last restore points when backups stopped for a
  long time. The dry run prints `retention would keep (newest N): <set>` for each expired set
  it protects and `retention would delete: <uri>/<set>/` for the others.
- **Lifecycle mode** (`OFFSITE_PRUNE_MODE=lifecycle`): nothing is deleted by the script. Sets
  older than window + 2 days are reported as `lifecycle overdue` warnings; see
  [Lifecycle check](#lifecycle-check-variant-b).
- **Real run vs dry run.** Always dry run first (`db/offsite-backup.sh`, no `--apply`): it lists what
  retention would delete and changes nothing remote.

#### Retention schedule

| Class id | Mechanism | Period |
|---|---|---|
| `db_dumps_local` | `BACKUP_KEEP` in `db/backup.sh` | 7 newest per database |
| `db_dumps_offsite` | Script (Variant A) or bucket lifecycle (Variant B) | 35 days; script mode keeps at least the newest 7 sets |
| `tenant_backups_offsite` | Bucket lifecycle on the tenant prefix | 35 days current + 7 days noncurrent |
| `retired_env_files` | `tenant/prune-retired.sh` on `rpg-tenant-retired-prune.timer` | 30 days after deprovision, see [TENANTS.md](TENANTS.md#retired-env-retention) |

Source of the periods: StudioHub `docs/retention.md` (owner decision of 2026-12-17).

### Restore walkthrough

Run it on the host that will receive the data, with `age` (**1.3 or newer**, see
[Encryption](#encryption-age-public-keys-only)), `aws` and `sha256sum` installed
and read access to the bucket (the **get/list** key, or the instance role). Bring
the identity file from where you keep it for the duration of the restore only.

Install the AWS CLI v2 on a fresh Ubuntu host (needs `unzip`):

```bash
sudo apt-get install -y unzip
curl -fsSL https://awscli.amazonaws.com/awscli-exe-linux-x86_64.zip -o awscliv2.zip
unzip -q awscliv2.zip && sudo ./aws/install
aws --version
```

**This walkthrough assumes the stack is already running on the receiving host.**
`restore.sh` and `redis-restore.sh` `docker exec` into `rpg-postgres`,
`rpg-postgres-game` and `rpg-redis`, so those containers must exist. If the host
is new, follow [Host lost: restore onto a fresh VM](#host-lost-restore-onto-a-fresh-vm)
below instead of running step 4 directly.

```bash
cd backend/deploy

# 1. What is there? Lists sets that have a manifest.txt, newest first, with file counts.
db/offsite-restore.sh --list

# 2. Download, verify, decrypt. Prints the restore commands and runs none of them.
db/offsite-restore.sh --set latest --identity /secure/rpg-offsite-identity.txt --dir /restore/set

# 3. Rehearse first: restore one dump into a scratch database (live data untouched).
db/restore.sh --file /restore/set/gamestate-<stamp>.dump --db gamestate --target gamestate_scratch --yes

# 4. The real restore: the same command with --yes runs them in order meta, gamestate, redis.
db/offsite-restore.sh --set <SET_ID> --identity /secure/rpg-offsite-identity.txt --dir /restore/set --yes
```

What it does, in order: downloads `manifest.txt` and every object it lists;
checks the **sha256 and byte size of each ciphertext against the manifest before
decrypting anything**; on any mismatch it exits 1 and decrypts nothing; then
decrypts with `age -d -i <identity>`. It finally prints the `db/restore.sh` and
`db/redis-restore.sh` commands for the decrypted files. **Without `--yes` it does
not run them** (`not run: pass --yes`), the same rule as `db/restore.sh`: a
restore overwrites live data.

**`--yes` is a LIVE restore of all three stores.** It runs, in order and stopping
at the first failure:

```bash
db/restore.sh --file <dir>/meta-<stamp>.dump --db meta --yes
db/restore.sh --file <dir>/gamestate-<stamp>.dump --db gamestate --yes
db/redis-restore.sh --file <dir>/redis-<stamp>.rdb --mode live --yes   # only if the set has a Redis RDB
```

There is no scratch mode behind `--yes`. To rehearse, run without `--yes` and
use the printed files with the scratch-target commands (step 3 above).

**`--yes` does not do the surrounding steps.** It does not stop the writers
(Nakama, gateway, game servers), and it does not re-run `postgres-game-roles`
after the game-state restore (`DATABASE.md` §4). Stop the writers first and
re-run the roles after, as in the fresh-VM sequence below.

**Known false failure on a password-protected Redis (found by the
[2026-12-09 drill](drills/2026-12-09-dr-drill.md)).** Every stack built with
`RUNBOOK-CLOUD-VM.md` §4 sets `REDIS_PASSWORD`. In `--mode live`, the final
verification of `db/redis-restore.sh` calls `redis-cli` without a password, gets
`NOAUTH`, prints `restore verification FAILED: durable snapshot keys missing or
retyped` and exits 1, although the data is restored. The seed container has no
password, so you may also see the harmless
`AUTH failed: ERR AUTH <password> called without any password configured`.
Because of the exit code, `offsite-restore.sh --yes` stops there. On that message,
verify by hand:

```bash
set -a; . ./.env; set +a
R="docker exec -e REDISCLI_AUTH=$REDIS_PASSWORD rpg-redis redis-cli --no-auth-warning"
$R DBSIZE                          # the snapshot's key count
$R EXISTS redis-restore:sentinel   # must be 0 (the old dataset is gone)
$R --scan | while read -r k; do echo "$k $($R TYPE "$k") ttl=$($R TTL "$k")"; done   # durable keys: ttl=-1
```

The script's closing note that "nothing in the running code re-registers a game
server" is also stale: G1 is fixed. Fixing both is a follow-up in the script; it
was not changed by the drill.

After the restore, follow the same checks as the on-host procedures above
([PostgreSQL](#postgresql-meta-and-game), [Redis](#after-any-redis-restore--the-step-people-forget)).

Afterwards **delete the restore directory**: it holds the decrypted dumps in
plain text. The identity is passed by file path only and is never copied.

### Host lost: restore onto a fresh VM

The sequence the 2026-12-09 drill used and proved (record:
[`drills/2026-12-09-dr-drill.md`](drills/2026-12-09-dr-drill.md)). The order
matters: the stack must be up before any restore, and the writers must be stopped
during it.

1. **Fresh VM and empty stack.** Provision per `RUNBOOK-CLOUD-VM.md` §1-§4 (plus
   §13 if the lost stack had TLS), including `age` 1.3+ and the AWS CLI, with read
   access to the bucket (instance role or get/list key). Run `./stack.sh up` on
   the empty databases and let it finish.
2. **Fetch, verify, decrypt (no `--yes`).** Put the identity on tmpfs only:

   ```bash
   mkdir -m 0700 /dev/shm/drill      # copy the identity here with scp, mode 0600
   db/offsite-restore.sh --set latest --identity /dev/shm/drill/identity.txt --dir /dev/shm/drill/set
   shred -u /dev/shm/drill/identity.txt
   ```

   Or decrypt on the operator workstation and copy the plaintext dumps over SSH.
   Never write the identity or the plaintext dumps to the persistent disk. The
   script checks sha256 and size of all ciphertexts before it decrypts anything.
3. **Stop the writers:** `docker stop rpg-nakama rpg-gateway rpg-gameserver rpg-gameserver-map02`
   (container names with the default `rpg` prefix).
4. **Run the three printed commands in order** (meta, gamestate, redis), after
   `set -a; . ./.env; set +a` so `redis-restore.sh` has `REDIS_PASSWORD`. Expect the
   false Redis failure above and verify by hand.
5. **`./stack.sh up --no-build`.** This re-runs the one-shot `postgres-game-roles`
   (re-applies the `gamestate` role password and table ownership) and starts the
   stopped writers. The game server applies any newer migrations at boot.
6. **Verify:** `./stack.sh health` (all five lines OK), row counts against the
   source if it still exists, and a smoke test. The offsite manifest holds no row
   counts (it lists only set_id, created_utc, git_sha, host and per-file sha256 and
   bytes). If the source is gone, rely on health, the smoke test and the last known
   counts. Adding counts to the manifest is a follow-up. Then delete the decrypted
   directory.

**What the new stack does and does not inherit.** The set holds no secrets (see
[What is copied](#what-is-copied)). The drill generated fresh secrets and the
restored data worked with them, but the consequences are yours to plan for:

- Every existing session token is invalid (new `JWT_SECRET`). Clients need the new
  `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and TLS certificate, unless the old values
  come back from your secret store. Without a new certificate, pinned clients
  refuse the stack.
- A new VM has a new public IP unless an Elastic IP is moved to it. Clients need
  the new address, and `STACK_ADVERTISE_HOST` must be set to it for `up`.
- The PostgreSQL admin passwords are applied only when a data volume is first
  initialised, so they come from the new `.env` and nothing needs to match the
  lost host.

**Smoke test from the operator machine.** Open `8000/tcp`, `7350/tcp` and `9000/udp`
in the VM's security group from the operator IP only. The database legs need
`ssh -L 15433:localhost:5433 <vm>` with `GAME_DB_URL` rewritten to
`127.0.0.1:15433`. The smoke test's default expected migration version is stale
(2 against migrations 001-004), so pass `-expect-migration-version 4` until it is
fixed, and `gamestate_player_row` can fail on `y == 0` on a map with live
enemies. Both were seen in the drill and are smoke-test issues, not restore
damage.

**Restore principal.** The drill restored with the uploader instance role
(put/get/list). That is enough. The recommendation of a separate principal with
get and list only was not exercised.

### Scheduling: systemd timer (preferred)

Run the off-host copy **after** `backup.sh` and `redis-backup.sh`. The examples
elsewhere in these docs run both at 03:17, so the timer fires at 04:15. If the
local dump is missing or older than `OFFSITE_MAX_AGE_HOURS`, the run fails
instead of shipping an old set, which makes a missed local backup visible.

Credentials live in a root-only environment file outside the repository:

```bash
sudo install -d -m 0750 /etc/rpg-mmo
sudo install -m 0600 /dev/null /etc/rpg-mmo/offsite.env   # then edit; owner root, mode 0600
```

`/etc/rpg-mmo/offsite.env` (plain `KEY=value` lines; fill in on the host, never commit):

```
OFFSITE_S3_URI=s3://my-bucket/rpg-mmo/tenant-a
OFFSITE_S3_ENDPOINT=
OFFSITE_AGE_RECIPIENTS=age1...operator,age1...escrow
AWS_ACCESS_KEY_ID=
AWS_SECRET_ACCESS_KEY=
AWS_DEFAULT_REGION=
```

`/etc/systemd/system/rpg-offsite-backup.service`:

```ini
[Unit]
Description=Encrypt and copy the newest rpg-mmo backup set off-host
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
WorkingDirectory=/opt/rpg-mmo/deploy
EnvironmentFile=/etc/rpg-mmo/offsite.env
ExecStart=/opt/rpg-mmo/deploy/db/offsite-backup.sh --apply
Nice=10
IOSchedulingClass=idle
```

`/etc/systemd/system/rpg-offsite-backup.timer`:

```ini
[Unit]
Description=Daily off-host backup of the rpg-mmo dump set

[Timer]
OnCalendar=*-*-* 04:15:00
RandomizedDelaySec=300
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now rpg-offsite-backup.timer
systemctl list-timers rpg-offsite-backup.timer
sudo systemctl start rpg-offsite-backup.service      # first run by hand
journalctl -u rpg-offsite-backup.service -n 50
```

A non-zero exit leaves the unit in the `failed` state. Add
`OnFailure=rpg-notify-failure@%n.service` (template `systemd/rpg-notify-failure@.service`,
which calls `monitoring/notify.sh`) to the service's `[Unit]` section, so the owner is
paged through Alertmanager and Discord; see [ONCALL.md](ONCALL.md) for routing,
escalation and limits. The per-tenant unit already has it
([Per-tenant backups](#per-tenant-backups)); this host-level unit does not until you
add the line. **A job nobody is told about failing is the same as no backup.**

Cron equivalent (same schedule; the credentials file is read with `set -a`):

```cron
15 4 * * * cd /opt/rpg-mmo/deploy && set -a && . /etc/rpg-mmo/offsite.env && set +a && db/offsite-backup.sh --apply >> /var/log/rpg-offsite-backup.log 2>&1
```

This is deliberately **not** part of `cd.yml`: CD runs on the CI runner, while
the copy has to run on the host that holds the dumps and as the user that can
read them.

### Per-tenant backups

`tenant/backup-tenants.sh` runs the three existing helpers once per registered
tenant: `db/backup.sh` (meta and game-state PostgreSQL), `db/redis-backup.sh`
(Redis RDB) and `db/offsite-backup.sh` (age encryption and S3 copy). It adds no new
dump or crypto code. Evidence for every live claim below:
[`drills/2026-12-14-tenant-backups.md`](drills/2026-12-14-tenant-backups.md).

**Which tenants.** The list comes from the tenant registry
`tenant/state/tenants.tsv` (override the directory with `TENANT_STATE_DIR`), read
once at the start of a run. This is a stopgap until the control plane store
(E1 task 1.1) exists. An empty or missing registry is not an error: the run prints
`no tenants selected` and exits 0 (proved in the drill's empty-registry run).
`--tenant <id>` (repeatable) limits a run; an unregistered id exits 1. Without
`--apply` the script only prints what it would do.

**What is dumped, per tenant.** The tenant's meta database, game-state database and
Redis, from the containers `<name_prefix>-postgres`, `<name_prefix>-postgres-game` and
`<name_prefix>-redis` (`name_prefix` is a column of the registry row, not the compose
project name). Connection
names are read from `tenant/state/env/<id>.env` by key name and the Redis password is
decrypted from `tenant/state/secrets/<id>.env.age`; the env file is never sourced, and
credentials reach the helpers through child environment variables, not arguments. Local logs are redacted before they
are written (secrets only, see below).

**Upgrade before the next backup timer run.** Run
`tenant/tenant.sh secrets-migrate --all --apply` after configuring the tenant-secrets identity.
An unmigrated tenant fails at step `env` and its private log names
`tenant.sh secrets-migrate <id> --apply`; the run alerts and continues with the other tenants.
Backups resume for that tenant after migration. The backup never falls back to plaintext env secrets.

**Local layout** (root `TENANT_BACKUP_ROOT`, default `/var/backups/rpg-mmo-tenants`):

```
<root>/<id>/meta/meta-<stamp>.dump
<root>/<id>/gamestate/gamestate-<stamp>.dump
<root>/<id>/redis/redis-<stamp>.rdb
<root>/<id>/secrets/<id>.env.age         # ciphertext copy of the tenant secret store
<root>/<id>/secrets/tls.key.age          # ciphertext copy of the TLS key, TLS tenants only
<root>/<id>/logs/<stamp>.log             # newest 14 kept
<root>/runs/<stamp>-<rand>.tsv           # run manifest, one row per tenant
```

The run manifest columns are `tenant, step, result, offsite_set_id, local_dumps,
log_file`. `step` is the last step reached (`env`, `config`, `postgres`, `redis`,
`offsite`), which is where a failed tenant stopped.

**Off-host layout.** Each set is encrypted with age to the public recipients and
copied to `<TENANT_OFFSITE_S3_BASE>/<id>/<set-id>/`. The set holds three age
ciphertexts and a `manifest.txt` (sizes and SHA-256 lines), written last:

```
meta-<stamp>.dump.age
gamestate-<stamp>.dump.age
redis-<stamp>.rdb.age
manifest.txt
secrets/<id>.env.age                     # tenant secret store, ciphertext (see below)
secrets/tls.key.age                      # TLS private key, ciphertext, TLS tenants only
```

The tenant prefix is the isolation boundary: a tenant's sets never share a prefix
with another tenant or with the host-level `rpg-offsite-backup` sets. Retention is
the existing offsite behaviour (`OFFSITE_RETENTION_DAYS`, 35 days by default, or bucket lifecycle on a
no-delete role, see [Variant B](#variant-b-no-delete-role-retention-by-bucket-lifecycle-aws-s3)). `tenant.sh purge` does not delete off-host sets; see [Tenant purge and backup retention](#tenant-purge-and-backup-retention).

**Configuration** (`/etc/rpg-mmo/tenant-backup.env`, root-only, mode 0600; template
`systemd/tenant-backup.env.example`):

| Key | Required | Meaning |
|-----|----------|---------|
| `TENANT_OFFSITE_S3_BASE` | yes | `s3://bucket/prefix`; the tenant id is appended |
| `OFFSITE_AGE_RECIPIENTS` | yes (or file) | Public age recipients, comma separated |
| `OFFSITE_AGE_RECIPIENTS_FILE` | optional | File of public recipients only |
| `TENANT_STATE_DIR`, `TENANT_BACKUP_ROOT` | optional | Registry directory, local dump root |
| `OFFSITE_S3_ENDPOINT`, `OFFSITE_RETENTION_DAYS`, `OFFSITE_PRUNE_MODE`, `OFFSITE_KEEP_MIN`, `OFFSITE_MAX_AGE_HOURS`, `BACKUP_KEEP` | optional | Passed to the existing helpers; omit to keep their defaults (do not set empty) |
| `AWS_PROFILE`, `AWS_DEFAULT_REGION`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` | optional | Accepted by the loader, but leave the credential keys unset: offsite uses the instance role and no credential value belongs on disk (see [Release backup through sudo](#release-backup-through-sudo-platform-deploy-account)) |
| `ALERTMANAGER_URL` | optional | Alertmanager for failure alerts (default `http://127.0.0.1:9093`) |

The private age identity of the **dumps** must never be installed on the host; the file holds public
recipients only. The tenant secrets use a different key pair: the host holds that identity (outside the
deploy tree) because `backup-tenants.sh` decrypts the Redis password with it, so set
`TENANT_SECRETS_IDENTITY` (and `TENANT_SECRETS_RECIPIENTS_FILE`) in this file too. See
[Tenant secrets in backups](#tenant-secrets-in-backups).

**Which registries the run reads.** The run always reads the registry of the checkout named by `RPG_DEPLOY_DIR`
(`tenant/state/tenants.tsv`, or `TENANT_STATE_DIR`). Tenants the hosting-platform control plane provisions are in the
**runner** tree's registry. Set `TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy` (absolute path) in this file and
the same run also backs them up, each with the runner tree's state dir and its own age identity. The identity is
`.config/rpg-mmo/tenant-secrets/identity` under the home of the uid that owns
`<runner-tree>/backend/deploy/tenant/state`; `TENANT_PLATFORM_SECRETS_IDENTITY` in this file names another path.
The identity is read in place, never copied, and the backup root, run lock, manifest and failure alerts are shared.
A tenant id registered in both trees is refused for that id only (manifest `registry` / `failed`, `TenantBackupFailed`);
the other tenants still run. If the platform identity cannot be resolved, platform tenants fail and operator tenants do
not. Editing this file and starting the unit are human-gated operator steps. Verify without writing anything:
`TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy bash tenant/backup-tenants.sh --tenant <runner-tenant-id>` prints a
`DRY RUN ... tree platform` line; the real proof is a `success` manifest row after
`sudo systemctl start rpg-tenant-backup.service`. Both keys are on the loader allowlist; an unknown key still refuses the
run. Do not put `RPG_DEPLOY_DIR` here.

**Units** (shipped in `backend/deploy/systemd/`; the **operator installs** them,
nothing installs them automatically):

| File | Role |
|------|------|
| `rpg-tenant-backup.service` | Oneshot: `cd $RPG_DEPLOY_DIR` then `tenant/backup-tenants.sh --apply`; `OnFailure=rpg-notify-failure@%n.service` |
| `rpg-tenant-backup.timer` | Daily at 04:45, `RandomizedDelaySec=10m`, `Persistent=true` (after the 04:15 host-level offsite timer) |
| `rpg-notify-failure@.service` | Generic failure notifier template, calls `monitoring/notify.sh` |
| `tenant-backup.env.example` | Template for the environment file |

```bash
sudo install -m 0644 systemd/rpg-notify-failure@.service systemd/rpg-tenant-backup.service \
  systemd/rpg-tenant-backup.timer /etc/systemd/system/
sudo install -d -m 0750 /etc/rpg-mmo
sudo install -m 0600 systemd/tenant-backup.env.example /etc/rpg-mmo/tenant-backup.env  # then fill in
sudo systemctl daemon-reload && sudo systemctl enable --now rpg-tenant-backup.timer
```

Both units default `RPG_DEPLOY_DIR=/opt/rpg-mmo/deploy`. If the checkout lives
elsewhere, do not edit the shipped unit line; a `git pull` or reinstall would
overwrite it. Set a systemd drop-in instead (`sudo systemctl edit rpg-tenant-backup.service`),
with the absolute deploy directory (`pwd -P`):

```ini
[Service]
Environment="RPG_DEPLOY_DIR=<absolute-deploy-directory>"
```

Keep the variable out of `/etc/rpg-mmo/tenant-backup.env`, because an environment
file value would override the drop-in. Check it with
`systemctl show rpg-tenant-backup.service -p Environment`. Procedure with the
verification step: [PILOT-ONBOARDING.md](PILOT-ONBOARDING.md) step 5.1.
`rpg-tenant-retired-prune.service` has the same `RPG_DEPLOY_DIR` default and
needs the same drop-in on a host that runs tenants (see
[TENANTS.md](TENANTS.md#retired-env-retention)). The unit has no `User=`, so it runs as root, which can use Docker and read
`tenant/state/env/`; a drop-in can select another user with the same access.

**Failure alert.** One tenant failing does not stop the others. For each failed
tenant the script calls `monitoring/notify.sh` (alert `TenantBackupFailed`,
`critical`, `source=backup`, label `tenant=<id>`, `--minutes 1500`), and the script exits 1, so the
unit fails and `OnFailure=` additionally sends `OpsUnitFailed` through
`rpg-notify-failure@`. Both go to the manual stack's Alertmanager and then Discord;
routing, escalation and limits are in [ONCALL.md](ONCALL.md). Proof in the drill:
with the tenant's Redis stopped, the run failed at the `redis` step and the isolated
counter measurement showed Discord notifications `+1`, failures `+0` (87 from 86).
This proves Alertmanager accepted and sent the notification, not that a person saw
it in Discord.

**Live evidence.** On the cloud test VM, a throwaway tenant `bkdrill` was backed up
by a timer-triggered run at `2026-12-14T18:19:30Z` (service exit 0 in 10 seconds).
The off-host set held exactly four objects (three age ciphertexts of 50,344,
18,294 and 2,404 bytes, plus the manifest); sizes and SHA-256 matched the manifest
and each ciphertext began with the age header. These are about 71 KB of test data:
do not extrapolate timings. The tenant, its volumes and the temporary tenant units
were removed after the drill, so **no tenant timer runs on that VM now**. The test
set could not be deleted (the VM's no-delete role returned `AccessDenied`); the
bucket lifecycle expires it (current objects 35 days, noncurrent versions 7 days).

**Run lock and alert lifecycle.** `backup-tenants.sh --apply` takes a non-blocking
`flock` on `<TENANT_BACKUP_ROOT>/.backup-tenants.lock` before it writes any manifest or
dump. A second `--apply` run on the same root exits 1 with `another backup run holds
the run lock` and does not page a tenant failure. A dry run takes no lock.
`TenantBackupFailed` is sent with `--minutes 1500`. A later good run of the same tenant
sends `monitoring/notify.sh --resolve` with the same labels, so a RESOLVED notice
means a later good run. With no later run the alert expires after 25 hours. See
[ONCALL.md](ONCALL.md#reusable-notification-helper).

#### Release backup through sudo (platform deploy account)

The hosting platform takes a backup before each tenant release as the deploy
account (`hp-deploy`), which cannot read the backup root or the offsite settings.
The backup root `TENANT_BACKUP_ROOT` stays `root:root 0700` and is never made
group-writable. The offsite settings stay in `/etc/rpg-mmo/tenant-backup.env`
(`root:root 0600`) and are never copied to the deploy account. The platform calls
exactly:

```bash
sudo -n /usr/local/sbin/rpg-tenant-backup --apply --tenant <id>
```

| Part | What it is |
|------|------------|
| Sudoers rule | `/etc/sudoers.d/rpg-tenant-backup` (`root:root 0440`, validated with `visudo -c`). Allows only that wrapper path, as root, `NOPASSWD`, with the argument string `--apply --tenant <id>` (a whole-string regular expression). Nothing else runs as root. |
| Wrapper | `/usr/local/sbin/rpg-tenant-backup`. Checks the arguments again, then runs `tenant/backup-tenants.sh --apply --tenant <id>` from a root-owned copy under `/usr/local/lib/rpg-tenant-backup/` with a clean environment. The caller cannot set the code path, the state directory, the env file or any variable. |
| Code copy | Root-owned copy of `backup-tenants.sh` and the scripts it needs. The platform tree belongs to the deploy account, so sudo never runs code from it. |
| Installer | Bootstrap phase `tenant-backup` installs the copy, the wrapper and the rule. |
| Env file | `/etc/rpg-mmo/tenant-backup.env`, read by `backup-tenants.sh` when it runs as root. The root timer unit uses the same file. |

Offsite upload uses the instance role. The env file holds no credential values:
leave the `AWS_*` credential keys unset.

**`backup-tenants.sh` refuses the env file** unless it is a regular file (not a
symlink), owned by the running uid (root) and mode `0600` or `0400`. It also
refuses a malformed line, a key outside its allowlist and a duplicate key. A
missing file is a refusal too, so the run fails closed before any backup work.
Messages name a key or a line number, never a value, and the success line only
counts the keys it loaded. The file is parsed, never sourced.

**Upgrade an existing host before its timer checkout moves to this loader.**
Older bootstraps rendered `/etc/rpg-mmo/tenant-backup.env` as `root:ubuntu 0640`.
The root loader refuses that mode, so the nightly `rpg-tenant-backup.service` fails
from the first run after `/opt/rpg-mmo/deploy` is updated. Fix the file first, then
update the checkout and rerun phase `tenant-backup`:

```bash
sudo chown root:root /etc/rpg-mmo/tenant-backup.env && sudo chmod 0600 /etc/rpg-mmo/tenant-backup.env
sudo stat -c '%U:%G %a' /etc/rpg-mmo/tenant-backup.env   # root:root 600
```

**The tenant secrets identity is read in place, never copied.** The wrapper points
root at the deploy account's identity
(`/home/hp-deploy/.config/rpg-mmo/tenant-secrets/identity`, `hp-deploy` 0600).
`tenant/secrets.sh` accepts an identity owned by another uid only when the
effective uid is 0, and then only as a regular file that is not a symlink, has no
group or other permission bits, and lies outside the code directory and the state
directory. A non-root caller may still use only an identity it owns. Do not make a
root-owned copy of the key.

**Ciphertext sources must be regular files.** Root copies the encrypted store
(`state/secrets/<id>.env.age`) and the TLS key ciphertext
(`state/tls/<id>/tls.key.age`) from the deploy account's state directory into the
backup root. If either is a symlink or not a regular file, the tenant fails at step
`env` and nothing is copied. The copy itself does not follow a symlink swapped in
after the check.

**Refresh after a merge.** The code copy does not follow the repository. After a
merge that changes `backup-tenants.sh`, a script it needs, the wrapper or the
sudoers template, rerun the phase from a clean archive of the merged commit, under
a short deploy hold:

```bash
bash backend/deploy/aws/bootstrap/bootstrap.sh --dry-run --phase tenant-backup
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase tenant-backup
sudo -l -U hp-deploy   # lists the wrapper rule and nothing else new
```

The rerun overwrites the copy, the wrapper and the rule. It does not touch the env
file, the backup root or the timer. Procedure and file layout:
[`aws/bootstrap/OPERATOR-STEPS.md`](../aws/bootstrap/OPERATOR-STEPS.md#tenant-backup-wrapper-tenant-backup-phase).

| Message | Cause | Action |
|---------|-------|--------|
| `tenant-backup: refusing env file <path>: owner uid <n> is not the running uid <n>` | The env file is not owned by root | `chown root:root` the file |
| `tenant-backup: refusing env file <path>: mode <m>, expected 0600 or 0400` | Wrong mode | `chmod 0600` the file |
| `tenant-backup: refusing env file <path>: does not exist` | No env file at the default path or at `TENANT_BACKUP_ENV_FILE` | Render it from `systemd/tenant-backup.env.example`, then `0600 root:root` |
| `tenant-backup: refusing env file <path>: is a symlink` / `line <n> is malformed` / `key <KEY> is not allowed` / `key <KEY> appears more than once` | Bad file content | Fix the named line or key; do not paste values into tickets |
| `rpg-tenant-backup: refusing: <path> has an untrusted owner` / `is group- or other-writable` / `is a symlink` / `is not a regular file` | A file or directory of the code copy, or a parent up to `/`, is not root-owned, is writable by others or is a symlink | Rerun phase `tenant-backup`; check who changed the path |
| `rpg-tenant-backup: refusing: uid <n> is not the owner uid` | The wrapper did not run as root | Call it through `sudo -n`, not directly |
| `tenant: Tenant secrets identity must have no group or other permissions` (tenant log, step `env`) | The deploy account's identity has group or other bits | `chmod 0600` the identity as `hp-deploy` |
| `tenant: Tenant secrets identity is missing: <path>` (tenant log, step `env`) | No identity at the wrapper's path, or it is a symlink | Restore the identity file there, as a regular file owned by `hp-deploy` |
| `tenant: encrypted tenant secrets for <id> are not a regular file` / `TLS key ciphertext for <id> is not a regular file` (tenant log, step `env`) | A symlink or other non-regular file in the tenant state directory | Replace it with the real ciphertext file; check who changed it |
| `usage: rpg-tenant-backup --apply --tenant <id>` (exit 2) | Arguments are not exactly `--apply --tenant <id>` or the tenant id is invalid | Fix the call |
| `sudo: a password is required` / `sudo: a terminal is required` | The sudoers rule is missing or the arguments do not match it | Run `sudo -l -U hp-deploy`; rerun phase `tenant-backup` |

**Log redaction.** The local run log masks secrets only: `REDIS_PASSWORD`, every
`POSTGRES_*PASSWORD` key in the tenant env file, and AWS credentials. Database names
such as `game` and `gamestate`, and user names, stay readable.

#### Per-tenant restore

`tenant/restore-tenant.sh` restores one tenant set through the existing
`db/offsite-restore.sh`, `db/restore.sh` and `db/redis-restore.sh`. Steps and
prerequisites: [TENANTS.md, Restore a tenant](TENANTS.md#restore-a-tenant).

```bash
tenant/restore-tenant.sh <id> (--set <YYYYMMDDTHHMMSSZ> | --latest) \
  --identity <age-key-file> [--dir <work-dir>] [--apply] [--force]
```

- **Dry run by default.** It prints the plan and makes no Docker call, download,
  decryption or write. `--apply` acts.
- **Set.** `--set <id>` names one set; `--latest` takes the newest. The set comes from
  `<TENANT_OFFSITE_S3_BASE>/<id>`.
- **Identity.** `--identity` is the offline age private key file; it must be readable.
- **Guards.** The tenant must be registered. Its three containers must run and be
  healthy. The script refuses a tenant that already has data (game-state
  `player_states` rows, non-system Nakama users, or non-bootstrap Redis keys) unless
  you pass `--force`. It takes the tenant lock and stops the tenant's writers during
  the restore. If the data check after the writer stop refuses, nothing is restored and
  the writers are restarted. If a restore step fails midway, the writers stay stopped.
- **Work directory.** Without `--dir` the script creates a private temporary directory
  for the decrypted dumps and removes it on exit, success or failure. A `--dir` you pass
  must be new or empty and is kept, so remove its plaintext yourself.
- **Containers.** They are `<name_prefix>-postgres`, `<name_prefix>-postgres-game`
  and `<name_prefix>-redis`. `name_prefix` is the `name_prefix` column of the tenant
  registry row, not the compose project name.

**Status: tested offline** (`bash tests/tenant/restore_test.sh`, fake docker, age and
aws) **and in one live cross-host drill** on 2026-12-15:
[`drills/2026-12-15-tenant-restore.md`](drills/2026-12-15-tenant-restore.md). A
throwaway tenant was backed up with `backup-tenants.sh` on the cloud test VM
(`rpg-test`) and restored with `restore-tenant.sh --apply` on a new VM in the same
region (`rpg-mmo-tenant-restore-drill`, c7i-flex.large, terminated afterwards).

| Quantity | Measured (2026-12-15) |
|---|---|
| Data size | 12,483,311 B plaintext (meta 5.5 MB, gamestate 6.8 MB, Redis RDB 0.16 MB): 200,000 player rows, 20,000 users, 60,000 storage objects, 2,000 Redis keys, 5,000 stream entries |
| RPO (last write to set time) | **10.8 s**, because the backup ran right after the load. With the daily tenant timer the worst case is about 24 h plus the run time |
| RTO (start of `restore-tenant.sh --apply` to `SMOKE=PASS`) | **1 min 17 s**: restore wrapper 33.7 s, checks 6.5 s, smoke 36.4 s (33 s of it is `gamestate_reload` waiting for the disconnect hold) |
| Restore host, launch to tenant running | 7 min 26 s on 2 vCPU / 4 GiB, including the image builds (no memory kill) |
| Counts and checksums | 11 of 11 equal: row counts and md5 of `player_states`, `users`, `storage`, Redis stream and keys |

The RTO excludes noticing the loss, deciding, building the host and fetching the
identity. Do not extrapolate it to data much larger than 12.5 MB. On a fresh host,
build the gateway and game server images before `tenant.sh start` (the drill's gap 1),
and run the sealed smoke test with `-sealed -encoding proto` against a tenant whose env
file sets `GAMESERVER_SEALED=require` (gap 2).

**Limits.** No tenant lock is taken: a provision or deprovision during a run fails
the affected backup (and pages). Backups are not application-consistent across the
three stores (each is dumped separately). `deprovision` and the volume-removal command do not
run a backup; see [TENANTS.md, Teardown order](TENANTS.md#teardown-order).
Tests: `bash tests/tenant/backup_test.sh` (offline, fake docker, age and aws).

#### Tenant secrets in backups

Tenant secrets are encrypted at rest on the host (see [TENANTS.md, Secrets at rest](TENANTS.md#secrets-at-rest)),
and the backup carries them as **ciphertext only**. After the dumps, `backup-tenants.sh` copies
`state/secrets/<id>.env.age` and, for a TLS tenant, `state/tls/<id>/tls.key.age` byte for byte into
`<root>/<id>/secrets/` and uploads both next to the set:
`<TENANT_OFFSITE_S3_BASE>/<id>/<set-id>/secrets/`. It checks the `age-encryption.org/v1` header of every
file before it uploads. A missing store fails at step `env`; a failed ciphertext copy fails at step
`secrets`, with the usual alert. Migrate legacy tenants before the next backup timer run as described
above. Plaintext is never written. The run needs the tenant-secrets identity, because it decrypts
`REDIS_PASSWORD` to dump Redis.

The files are encrypted to the host identity **and** to every recipient in `TENANT_SECRETS_RECIPIENTS_FILE`.
This is a different key from the one that encrypts the dumps (`OFFSITE_AGE_RECIPIENTS`), but the public key
of the offline offsite identity can be listed in that file so one offline private key opens both. A
backup copy of the secrets is therefore only as safe as that offline key, and **a host without a recovery
recipient cannot get its secrets back from a backup once its own identity is gone**. Check once, before you
need it, that the recovery key opens the newest set:

```bash
age -d -i /dev/shm/recovery/identity.txt secrets/<id>.env.age | cut -d= -f1    # key names only; never print the values
```

**What the backup does not hold.** The non-secret env file (ports, public host, image references) and
`tls.crt` are not in the set. `tls.crt` is public: keep the copy that was handed to the client as the pin. The
configuration is regenerated by `provision`; `tenant.sh endpoint --host ... --apply` restores the public host.

**Recover the secrets after host loss.** Needed so the new tenant keeps the credentials and the certificate
pin that shipped inside the clients (`NAKAMA_SERVER_KEY`, `TRANSPORT_KEY`, `tls.crt`). The dumps
themselves restore into any credentials; without the secrets you provision fresh ones and every client needs a
release. Not drilled live; the steps follow `provision --reuse-secrets` as implemented.

1. On the new host, build the images and create its identity as in
   [TENANTS.md, Operator commands](TENANTS.md#operator-commands); keep the recovery private key in
   tmpfs, mode 0600, and download the two files of the chosen set with the restore role:
   `aws s3 cp "$TENANT_OFFSITE_S3_BASE/<id>/<set-id>/secrets/<id>.env.age" .` and the same for `tls.key.age`.
2. Re-encrypt both files to the new host identity and the recovery key. The recovery identity is used only
   in these pipelines; the plaintext is in the pipe and never in a file:

   ```bash
   cd backend/deploy; id=acme; set_dir=/dev/shm/recovery/set
   new_pub=$(age-keygen -y "$TENANT_SECRETS_IDENTITY"); rec_pub=$(age-keygen -y /dev/shm/recovery/identity.txt)
   mkdir -p -m 700 tenant/state/retired/$id.tls
   age -d -i /dev/shm/recovery/identity.txt "$set_dir/$id.env.age" | age -r "$new_pub" -r "$rec_pub" > tenant/state/retired/$id.secrets.age
   age -d -i /dev/shm/recovery/identity.txt "$set_dir/tls.key.age" | age -r "$new_pub" -r "$rec_pub" > tenant/state/retired/$id.tls/tls.key.age
   cp /path/to/pinned/tls.crt tenant/state/retired/$id.tls/tls.crt
   printf '# recovered: configuration regenerated by provision\n' > tenant/state/retired/$id.env
   chmod 600 tenant/state/retired/$id.secrets.age tenant/state/retired/$id.tls/tls.key.age tenant/state/retired/$id.env
   ```

3. Provision the same id with the stored secrets, start it and restore the data
   ([TENANTS.md, Restore a tenant](TENANTS.md#restore-a-tenant)):
   `tenant.sh provision <id> --reuse-secrets --apply`, then `tenant.sh start <id> --apply`, then
   `restore-tenant.sh`.
4. Wipe `/dev/shm/recovery` and re-run `tenant.sh endpoint <id> --host <public-host> --apply` if the tenant
   had a public endpoint.

If the store was encrypted only to the lost host's identity, it cannot be opened: provision with new
secrets and ship a client release.

**Purge and rotation.** `purge` removes the local `<root>/<id>/secrets/` with the rest of the local backup copies
and the retired store; the off-host sets, ciphertext included, stay until the bucket lifecycle expires them, and the
recovery key opens them until then. A rotation does not touch old sets: each holds the values that were current
when it was taken, so recover the secrets from the newest set.

#### Customer export versus backups

`tenant/tenant.sh export <id> --apply` produces a customer data export. It is not a backup.

| | Backup | Customer export |
|---|---|---|
| Purpose | Recover the tenant after a loss | Give the customer a copy of their data |
| Form | Age-encrypted sets, copied offsite | Plain files on the host, mode 0700 / 0600 |
| Trigger | Daily timer (`backup-tenants.sh`) | Operator, on request |
| Restore | `restore-tenant.sh` | The customer, with standard `pg_restore` |
| Contents | Meta DB, game-state DB, Redis | Meta DB and game-state DB; no Redis, no secrets |
| Lifetime | Offsite retention | On the host at most 7 days after hand-off, then deleted |

Do not use an export to recover a tenant, and do not count it in RPO or RTO. The export uses
the same `pg_dump` custom format as the backups, so the customer restores it with standard
`pg_restore`. Redis is not exported: it holds sessions and a server registry that rebuild
themselves, and it is not customer data. Procedure, contents and the JSON summary:
[TENANTS.md, Customer data export](TENANTS.md#customer-data-export).

#### Tenant purge and backup retention

`tenant/tenant.sh purge <id>` ends a tenant's life on the host (see
[TENANTS.md, Purge a tenant](TENANTS.md#purge-a-tenant)). Its interaction with backups:

| Copy of the tenant's data | After `purge --apply` |
|---|---|
| Docker volumes (named and anonymous) | Removed |
| Local backup copies `<TENANT_BACKUP_ROOT>/<id>/` and the tenant's rows in `<root>/runs/*.tsv` | Removed; other tenants' rows stay |
| Off-host encrypted sets `<TENANT_OFFSITE_S3_BASE>/<id>/<set-id>/` | **Not deleted.** The backup role has no delete permission ([Variant B](#variant-b-no-delete-role-retention-by-bucket-lifecycle-aws-s3)); they expire by the bucket lifecycle |
| Customer export directory | Not touched; delete it by the export procedure (at most 7 days after hand-off) |

- **Expiry.** With Variant B, a set is eligible for expiry 35 days after upload (rounded up to the
  next UTC midnight; S3 runs the rule asynchronously) and its noncurrent version 7 days later. The purge
  record `state/purged/<id>.json` lists every off-host set id found in the local run manifests with
  `current_expiry_eligible_at` and `noncurrent_expiry_eligible_at`, computed from the set id timestamp
  and marked as estimates. Purge does not query the bucket. A set that no local manifest names is not
  listed; check the prefix `<id>/` in the bucket if this matters.
- **Retired env pruning.** A deprovisioned tenant's retired env file is deleted by
  `rpg-tenant-retired-prune.timer` 30 days after deprovision, leaving a non-secret tombstone
  `state/retired/<id>.env.pruned` that `purge` accepts as proof. The pruner never touches volumes,
  certificate directories, local backups or off-host sets. See
  [TENANTS.md, Retired env retention](TENANTS.md#retired-env-retention).
- **A purged tenant stays restorable until its sets expire.** `restore-tenant.sh` reads the registry row and env file, so an operator would first have to provision the id again (new secrets); only
  an operator who holds the age identity can then restore, within that
  window. State this to the customer: deletion of backup copies is complete only after the noncurrent
  window ends. An earlier lifecycle or manual deletion with a privileged principal shortens it; a
  tenant-specific deletion deadline stricter than 42 days needs a privileged delete outside this tooling.
- **Daily backups stop.** A deprovisioned tenant is no longer in the registry, so `backup-tenants.sh`
  creates no new set after deprovision. Purge refuses while a backup run holds
  `<root>/.backup-tenants.lock`, so a run cannot recreate local copies during the purge.
- **Order.** Take a final backup, export or waive, `stop`, `deprovision`, then `purge`. Purge does not
  replace the backup: it requires proof of an export or a waiver, not a backup.

### RPO and RTO targets for a hosted customer stack

> **These are TARGETS, not results.** They are what the stack should meet, derived
> from the backup cadence and the restore times already measured in this
> document. One end-to-end drill against a real bucket exists
> ([2026-12-09](drills/2026-12-09-dr-drill.md), see
> [Measured: host-loss drill](#measured-host-loss-drill-2026-12-09)); it used
> about 85 KB of data. Do not quote a target as a measurement, and do not promise
> one to a customer before the UNMEASURED rows have a number at realistic size.

**Cadence the targets are derived from:** local `backup.sh` and `redis-backup.sh`
once a day at 03:17 (plus one dump before every deploy, `DATABASE.md` §5);
off-host copy once a day at 04:15.

#### Targets

| Scenario | RPO target | RTO target | Basis |
|---|---|---|---|
| One database or volume lost, host alive, local dumps intact | **<= 24h** (one backup interval; less if a deploy dump is newer) | **<= 1h** | Local dump interval. Restore steps: `DATABASE.md` §4 |
| **Host or VM lost, off-host set available** | **<= 26h**: 24h cadence plus the upload window; equals the `OFFSITE_MAX_AGE_HOURS` default | **<= 4h** from the decision to restore | Allocation below |
| Off-host job failed and nobody noticed for one cycle | <= 50h (two cadences + window) | as above | Why the failure alert above is part of the target: the target holds only if a failed run is noticed within a day |
| Redis only | same as the row above that applies | **<= 15 min** | Redis is reconstructible (ADR-4); servers re-register by themselves within one heartbeat |
| Bucket or provider account lost together with the host | **not covered** | not covered | One bucket is one copy. A second bucket or object lock is a separate decision |

The PostgreSQL RPO is the weak point and covers the valuable data (accounts,
currency, inventory). Tightening it needs a shorter dump interval or WAL
archiving, which this change does not add.

**RTO allocation for "host or VM lost"** — how the 4h is spent. This is a
budget, not a prediction:

| Step | Budget | Measured? |
|---|---|---|
| Notice, decide, find the identity file | 15 min | **UNMEASURED.** The existing planning figure for a Redis outage is 2–5 min to notice (below); that is a Redis figure |
| Provision a replacement VM, install Docker, `age`, `aws` | 60 min | Drill 2026-12-09: **40 s** to SSH, **33 s** for the install block (Docker, git, AWS CLI, Go, sysctl; apt `age` 1.1.1 was installed there and had to be replaced by the 1.4.0 release binary, see [Encryption](#encryption-age-public-keys-only)). Small data does not affect this step, but provider quota and image availability do |
| Bring the stack up with empty databases, restore `.env` and secrets | 30 min | Drill: **23 s** for clone, `.env` and TLS material, then **4 min 36 s** for the first `stack.sh up` (image build on 2 vCPU / 8 GiB, no memory kill). The drill generated fresh secrets; fetching old ones from a secret store is not measured |
| Download the set from the bucket | 30 min | Drill: seconds for 3 ciphertexts totalling ~90 KB. **UNMEASURED at realistic size** |
| sha256 verify and `age` decrypt | within the 30 min above | Drill: **6.4 s** for download, verify and decrypt together (~85 KB). **UNMEASURED at realistic size** |
| PostgreSQL restore (`restore.sh`, meta and gamestate) | 30 min | Drill: both restores plus the Redis step took **6.3 s** in total (~85 KB). **UNMEASURED at realistic data size**; see the table below for what else was measured |
| Redis restore (`redis-restore.sh --mode live`) | 5 min | measured **8.5s** on a 5-key dataset (2026-08-06); in the drill the restore worked but the script reported a false failure (see [Restore walkthrough](#restore-walkthrough)) |
| Smoke test, DNS or address change, announce | 30 min | Drill: `up --no-build`, `health` and smoke PASS in **~1 min** after the restores. DNS or client reconfiguration **not measured** (registry self-heal after Redis is back: ~4s, measured) |
| **Margin** | ~1h | — |

#### Measured numbers these targets lean on (kept separate)

Taken from this document, except the host-loss drill section that follows this
table.

| Measurement | Value | Source |
|---|---|---|
| Redis restart, volume intact, to verified joinable | **2.3s** | Drill 2026-08-06, [Recovery](#2-recovery-clean-restart-data-intact) |
| `redis-backup.sh` | **1.24s** (5 keys, 4.0K RDB) | Drill 2026-08-06, [§3](#3-backup-and-restore-scripts--first-real-runtime-exercise) |
| `redis-restore.sh` scratch rehearsal | **2.49s** (5 keys) | Same |
| `redis-restore.sh --mode live` | **8.5s** wall clock (5 keys) | [§4](#4-the-bug-the-drill-found---mode-live-restored-nothing-and-said-done) |
| Registry self-heal after Redis returns | **~4s** | [Re-run after G1](#re-run-after-g1-shipped--this-result-inverted) |
| PostgreSQL restore, size only | meta archive 133030 bytes (~130 KiB); gamestate ~16 KiB; both restored and compared exact | [PostgreSQL restore drill](#failure-drill-postgresql-restore), 2026-09-24. **No wall-clock time was recorded** |

These datasets are tiny. A hosted customer's dumps will be larger, so **do not
extrapolate** restore time from the figures above.

#### Measured: host-loss drill (2026-12-09)

One end-to-end rehearsal: a fresh VM (m7i-flex.large, Ubuntu 24.04, same subnet)
restored from the newest off-host set `20261209T032133Z` of the cloud test VM
(bucket variant B), then smoke-tested from the operator PC. The live VM was only
read. Full timeline, commands and gaps:
[`drills/2026-12-09-dr-drill.md`](drills/2026-12-09-dr-drill.md).

| Measure | Target | Pre-registered expectation | Measured |
|---|---|---|---|
| **RTO** (`run-instances` to smoke PASS) | <= 4 h | 45-60 min | **8 min 08 s** (8 min 31 s from the first operator action) |
| **RPO** (oldest dump stamp of the set, to the start of the drill) | <= 26 h | ~0.5 h | **14 min 47 s** |

How to read them:

- **RTO excludes** "notice, decide, find the identity" (budgeted at 15 min above)
  and DNS or client reconfiguration. The dominant step was the first
  `stack.sh up` image build, 4 min 36 s.
- **RPO is luck of timing.** The drill ran 14 min after the daily timer wrote the
  set. With a daily timer the worst case stays about 24 h plus the upload window.
- **Data size was about 85 KB** of plaintext dumps (meta 49399 B, gamestate
  34336 B, redis 1192 B). Do not extrapolate restore time to real data.
- **Row counts matched the source VM** (both read at 03:46Z, rows older than the
  backup stamp, md5 over every row): `nakama.users` 10 / 10 and
  `gamestate.player_states` 408 / 408, with equal md5 on both sides. Before the
  restore the fresh stack held 1 user and 0 player states, so the match is not a
  coincidence of empty tables.
- Redis after restore held the 5 durable keys of the set with TTL -1, and the
  registry self-healed: the smoke test was redirected to the drill VM's address.
- **Smoke:** `SMOKE=PASS` with TLS pinned on both hops, sealed, protobuf,
  `-skip-db`. The database legs failed for two pre-existing smoke-test reasons
  (see [Host lost: restore onto a fresh VM](#host-lost-restore-onto-a-fresh-vm)), not because of
  the restore.

#### What is still UNMEASURED

- `offsite-backup.sh --apply` duration, upload throughput and the bucket round
  trip at realistic size (the timer runs it daily, but nobody has timed it).
- Download, sha256 verification and `age` decryption time at realistic size. The
  drill's ~85 KB took 6.4 s in total.
- PostgreSQL restore time at a realistic data size, on compose or on k3s.
- Restore from a principal with get and list only (the drill used the uploader
  role).
- Fetching the old secrets from a secret store, DNS change and client
  reconfiguration.
- Recovery when the `age` identity has two copies. Today there is one.

**To turn the remaining targets into measurements:** repeat the drill with a
realistic data set, run `db/offsite-restore.sh` under `time`, record each step,
and replace the UNMEASURED cells above with the numbers, the date and the data
size.

---

## Per-dependency recovery procedures

All commands assume `cd backend/deploy` (compose needs a cwd-relative context;
`docker.exe` rejects absolute `/mnt/*` paths).

### Redis

| Symptom | Action |
|---|---|
| Container down, volume intact | `docker.exe start rpg-redis` → AOF replays → verify `redis-cli DBSIZE` and `--scan --pattern 'servers:*'` |
| Container up, dataset empty | `db/redis-restore.sh --file <latest rdb> --mode live --yes`. No registration step — live servers re-register themselves within ~5s |
| Volume lost entirely | `docker.exe compose up -d redis` → restore as above → re-register → restart `rpg-gateway` (its event-stream consumer group is gone and the loop will not re-create it — G4) |
| Gateway crash-looping at boot | Redis is unreachable. Fix Redis first; the gateway cannot start without it (G3) |

**RTO, measured 2026-08-06:** `docker start` on an intact volume → verified
joinable in **2.3s**. A full `--mode live` restore from an RDB takes **8.5s** of
script. Both are dominated by the operator noticing, so 2–5 minutes remains the
right planning figure end to end — but the mechanical part is seconds, and that
is now measured rather than assumed. See [Measured results](#measured-results).

### PostgreSQL (meta and game)

Full procedure in `DATABASE.md`. Short form:

```bash
db/backup.sh --db gamestate --dir /var/backups/rpg-mmo-forensic   # snapshot the broken state FIRST
db/restore.sh --file <dump> --db gamestate --target gamestate_scratch --yes   # rehearse
db/restore.sh --file <dump> --db gamestate --yes                              # real
```

RPO = age of the newest backup (per-deploy + daily cron). **This is the weakest
RPO in the stack and it covers the most valuable data (currency, inventory,
accounts).** Anything of value must be written through Nakama transactionally at
grant time, never left to the 30s sweep (ADR-6).

### Nakama

Stateless — all state is in meta PG. `docker.exe compose up -d nakama`. If it
will not start, the fault is meta PG or the plugin build (`nakama-plugin.Dockerfile`).

### Gateway

Stateless. `docker.exe compose --profile realtime up -d gateway`. Reconnecting
clients re-auth. Note that a restart also re-issues `XGROUP CREATE`, which is
the current workaround for a dead event relay (G4).

### Game server

**Hard SPOF per map** (ADR-2: one live server per `map_id`). Everyone on that
map drops and loses ≤30s of position/HP.

```bash
docker.exe compose --profile realtime up -d gameserver-dotnet
```

That is the whole procedure. The server registers itself as soon as it is
listening, so the map is joinable within a second or two of the container being
healthy — no second command, and nothing to forget (G1, fixed).

### lgtm (Grafana/Prometheus/Loki/Tempo)

`docker.exe compose --profile monitoring up -d lgtm`. Losing it costs
observability only; the metrics gap for the outage window is unrecoverable
(Prometheus scrapes are not backfilled). Grafana at `:3001`.

---

## Code gaps (open)

Infrastructure cannot fix these — they are in the Go/C# modules and are out of
DevOps scope. Filed here with evidence so they can be assigned.

| # | Gap | Evidence | Impact |
|---|---|---|---|
| ~~**G1**~~ **FIXED** | The C# game server self-registers on startup, heartbeats every 5s (TTL 15s) and deregisters on graceful shutdown. Every heartbeat is also a repair, so a missing entry is re-created without intervention | `GameServer/Registry/RedisServerRegistry.cs`, `GameServer/Registry/RegistrationService.cs`; wired in `GameServer/Server/GameServer.cs`. `scripts/register-gameserver.sh` deleted | Redis data loss is now a ~5s blip, not an unbounded outage, and a crashed server stops attracting joins after 15s instead of an hour |
| ~~**G2**~~ **FIXED** | The 3600s TTL came from the deploy script, which is deleted. The C# server now arms the same `ServerHeartbeatTTL` the Go code assumes | `GameServer/Registry/RegistrationService.cs` (`RegistryDefaults.HeartbeatTtl = 15s`, mirroring `shared/constants/ttl.go:9`) | Entries no longer outlive their design window by 240× |
| **G3** | Gateway **crash-loops** if Redis is unavailable at boot | `gateway/server/server.go:120-124` → `gateway/cmd/gateway/main.go:187-190` (`os.Exit(1)`) | Redis blip during a deploy takes the gateway with it; no degraded start |
| **G4** | Event-stream consumer group created **once**; after a Redis wipe the loop retries `NOGROUP` at 2 Hz **forever, silently** — no logging, no re-create, no backoff growth | `shared/storage/redisstore/stream.go:118-121` (create), `:132-168` (loop), `:164` (`_ = XAck`) | Cross-server events silently stop while every health signal stays green |
| **G5** | Redis client has **zero** tuning: no dial/read/write timeouts, no retry policy, no pool config | `shared/storage/redisstore/session.go:22-27` — `redis.NewClient(&redis.Options{Addr, Password})` | All-defaults behaviour (5s dial, 3s read); a slow Redis stalls the gateway accept path with no backpressure |
| **G6** | A transient Redis error is indistinguishable from an expired session, so it **de-authenticates live connections** | `gateway/server/server.go:246-278` — resets `cc.State`/`cc.UserID`, replies `"session expired"` | A 1s Redis hiccup logs out everyone who sent a frame during it |
| **G7** | Raw internal errors are sent to clients verbatim | `gateway/server/server.go:347` — `sendEnterWorldError(cc, err.Error())` | Info leak: clients see `dial tcp 172.x.x.x:6379: connection refused` |
| **G8** | No registry caching — every `MsgEnterWorld` hits Redis; no last-known-good fallback | `gateway/registry/registry.go:82`, `shared/storage/redisstore/registry.go:135-163` | Redis down = 100% join failure, where a 15s cache would absorb most blips |
| **G9** | `/healthz` is liveness-only on both services and never reflects dependency health; no `redis_up` gauge | `gateway/metrics/metrics.go:194-205`; `GameServer/Observability/MetricsEndpoint.cs:151-172`; metric registrations at `metrics.go:83,105` | Alerting cannot distinguish "up" from "up and useless" |
| **G10** | With `REDIS_ADDR` unset the gateway **silently** selects the in-memory backend | `gateway/cmd/gateway/main.go:215-233` | A misconfigured deploy comes up "healthy" but stateless and single-process |
| **G11** | With Redis down the gateway **does not answer `MsgAuth` at all** — no `MsgAuthResp{OK:false}`, no error frame, nothing. The client hangs until its own deadline | **Measured twice** — [drill §1](#1-redis-killed-natural-non-destructive-outage) on `4c4c58a`, and [re-confirmed on `e3909d3`](#g11-re-confirmation-2026-08-07-against-e3909d3) after #22 rewrote the auth path: 10.009s client-side `i/o timeout`, zero application-level gateway logs, only go-redis pool chatter | A real client cannot distinguish "backend down" from "network dead", cannot show the player an error, and cannot fail over. Also invisible to operators — zero application-level logs for the whole 58s outage |
| **G12** | `servers:map:*` index sets carry **no TTL** while `servers:id:*` hashes do, so an expired registration leaves an orphan member behind | **Measured**: `servers:map:map_kcp` held `gs-kcp-final` after its hash expired naturally | Bounded — the gateway `SREM`s dead members on lookup and drops the emptied set — but an index for a map nobody queries leaks forever. Low severity; fold into the G1 fix |

Suggested order: **~~G1~~ → G3 → G4 → G6 → G8 → G5 → G9 → ~~G2~~/G7/G10.** G1 is
done: it converted the worst-case Redis outage from "unbounded, needs a human"
into "one heartbeat interval, self-healing". The remaining top item is G3.

Note that G8 (no registry caching) is now the binding constraint on join
availability during a Redis outage: the entry repairs itself, but the gateway
still reads Redis on every `MsgEnterWorld`, so joins fail for as long as Redis is
actually down.

---

## Production upgrade path

Today: **one Redis, no replica, no Sentinel, no failover.** That is defensible
for Dev/Alpha and Beta given that Redis is not in the gameplay path. With G1
fixed, a Redis restart is a degraded-join event that ends when Redis returns —
not a manual-recovery event.

| Tier | CCU | Redis posture | Trigger to adopt |
|---|---|---|---|
| Dev/Alpha | <200 | Single instance, AOF, nightly + per-deploy RDB backup (today) | — |
| Beta | 200–500 | Add a replica on the second VPS (`replicaof`), reads still go to the primary; promote by hand | When a manual Redis recovery would exceed the acceptable downtime |
| Soft Launch | 500–2000 | **Sentinel, 3 nodes** (primary + replica + a quorum-only third), clients use the Sentinel-aware go-redis constructor | When "no logins for 5 minutes" stops being acceptable |
| Growth | 2000+ | Sentinel across k3s nodes with anti-affinity, or a managed Redis; consider splitting the event stream onto its own instance | When registry + streams contend, or when Redis restarts start costing money |

Sketch for the Beta replica (compose):

```yaml
  redis-replica:
    image: redis:7.4-alpine
    container_name: rpg-redis-replica
    restart: unless-stopped
    command:
      - /bin/sh
      - -ec
      - |
        exec redis-server \
          --replicaof redis 6379 \
          --appendonly yes \
          --appendfsync everysec \
          --maxmemory-policy noeviction \
          --replica-read-only yes \
          $${REDIS_PASSWORD:+--requirepass "$${REDIS_PASSWORD}"} \
          $${REDIS_PASSWORD:+--masterauth "$${REDIS_PASSWORD}"}
    depends_on:
      redis:
        condition: service_healthy
    volumes:
      - redis-replica-data:/data
```

Note this buys **durability and a fast manual promote, not automatic failover** —
the gateway points at a fixed `REDIS_ADDR` (`shared/config/config.go:54`). Real
failover needs Sentinel plus a `redis.NewFailoverClient` in
`redisstore.NewRedisClient`, which is code work (extends G5).

A replica protects against data loss, which used to be beside the point while
nothing rewrote the registry. Now that servers rebuild their own entries, the
remaining reason to want one is availability during the outage itself — so weigh
it against G8 (gateway-side registry caching), which addresses the same window
more cheaply.

---

## Drill cadence

Rehearse, do not assume. Minimum:

- **Per deploy** (automatic): CD takes PG + Redis backups in `db-migrate`.
- **Per pull request** (automatic): `.github/workflows/restore-drill.yml` applies the
  game-state migrations and restores synthetic PostgreSQL and Redis data into fresh
  disposable services/containers. This CI rehearsal checks tables, rows and key values;
  it complements, but does not replace, the live-mode release drill below.
- **Isolated workstation rehearsal**: after soak #11 has completed and the Lead confirms
  a no-soak window, run `bash backend/deploy/db/rehearsal.sh
  /mnt/c/Workspaces/UnityIndie/.testlab-runs/r1` from the server repo in WSL. It creates
  an internal network and dedicated `rpgr-*` PostgreSQL/Redis sources with no host ports
  published, plus fresh PostgreSQL restore targets; it seeds only synthetic meta rows, repository
  game-state migrations and synthetic Redis keys. It invokes the repository backup and
  restore scripts, checks restored schemas (full table/index/constraint signature), row counts and values, records normal
  `rpg-*` Docker state before and after (container id, image, `StartedAt`/`FinishedAt`,
  `RestartCount`, health, volumes, networks; a restart fails the run), starts from a
  sanitised environment and refuses any non-`rpgr-<run-id>` target, and removes only
  resources it created: every container, volume and network (including the Redis scratch
  restore resources made by `redis-restore.sh`) carries the label
  `org.rpg.rehearsal.run=<run-id>` and its exact name is written to
  `ownership-manifest.tsv` in the run directory before it is created. Cleanup deletes
  only entries that are in the manifest AND still carry that label; any other
  `rpgr-r1-<run-id>-*` resource is left in place and named in `cleanup.log` as
  `left untouched`. `bash backend/deploy/db/tests/rehearsal_test.sh`
  proves these guards offline. Its dated directory retains the dump/RDB files, checksums and logs under
  `.testlab-runs/r1/`; review `docker-ps-before.txt`, `docker-ps-after.txt`,
  `metadata.tsv` and `rehearsal.log`. This does not exercise the dev cluster or prove a
  production restore. The JIT alternative is `.github/workflows/backup-dev.yml` with
  `target=rehearsal` from `develop`; its protected `dev` environment requires an
  explicit reviewer approval click and `R1_REHEARSAL_ROOT` must point to durable,
  restricted runner storage. See [RUNNER.md](RUNNER.md).
- **Monthly**: `db/redis-restore.sh --file <newest>` and
  `db/restore.sh --target <scratch> --yes` — a backup nobody has restored is a
  hypothesis, not a backup. **The monthly scratch rehearsal is not sufficient on
  its own**: it starts Redis with different flags than production does, which is
  exactly how a completely broken `--mode live` survived code review (drill §4).
  At least once per release, rehearse `--mode live` against a throwaway stack.
- **Monthly, once off-host backups are enabled**: restore the newest off-host set
  with `db/offsite-restore.sh` (without `--yes`, then a scratch restore of each
  file) using the identity from where it is kept. This is the only thing that
  proves the identity still opens the backups, and it is how the UNMEASURED rows
  in [Off-host backups](#rpo-and-rto-targets-for-a-hosted-customer-stack) get
  their numbers.
- **Per release milestone**: re-run the [Redis failure drill](#failure-drill-redis)
  and update the measured table. The numbers only stay true until the next
  change to the gateway's Redis paths.
