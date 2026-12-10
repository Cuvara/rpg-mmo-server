# Release and rollback drill 2026-12-10: server images on the cloud test VM

Release drill J3, sub-task `vm-drill`. Procedure under test:
`backend/docs/RELEASE-RUNBOOK.md` §3 (server image rollback),
`deploy/docs/CICD.md` §7 (container rollback by image), and
`deploy/docs/RUNBOOK-CLOUD-VM.md` §6, §9 (Upgrade) and §13 (TLS + sealed).

Target: the **manual stack** on the cloud test VM `16.178.84.194` only (compose
project `rpg-mmo-meta`, containers `rpg-*`, directory
`~/rpg-mmo-server/backend/deploy`). The CD stack (`rpg-tc-*`,
`/opt/rpg-mmo-test-cloud`) and `studio-hub-*` are out of scope and must stay
untouched. `cd.yml` is not run: it deploys `rpg-tc`, not this stack.

No tag is created and nothing is published by this drill.

## 1. Expected values (written BEFORE the first change on the VM)

Written at 2026-12-10T13:07Z, after read-only inspection only.

| Quantity | Expected | Why |
|---|---|---|
| Previous release | checkout `eea53a7`, gateway image `sha256:1ded6232f43f...`, game server image `sha256:adc1c22969b0...` | Read from `git rev-parse HEAD` and `docker inspect` on the VM |
| Previous `RepoDigests` | empty | The images are local `stack.sh` builds, never pushed to a registry |
| Previous revision label | `unknown` | They were built without `STACK_GIT_REVISION` |
| New release | `origin/develop` @ `7f3ded9` | Delta `eea53a7..7f3ded9`: game server `Net/Connection.cs` fix (650e858), Dockerfile changes (TARGETARCH RID, arm64 build notes), docs |
| `schema_migrations` max version before, after release, after rollback, after roll-forward | `4` at every point | No file under `GameServer/Persistence/Migrations/` changes between `eea53a7` and `7f3ded9`; both trees carry `001`-`004` |
| Release time (`stack.sh up` with image builds, 2 vCPU x86_64) | 6-15 min | NativeAOT game server build dominates; Docker layer cache is warm from earlier builds |
| Rollback time (command start to `stack.sh health` all OK, no build) | 20-60 s | Recreate three containers (gateway, map_01, map_02) and wait for Redis registration |
| Roll-forward time (same method) | 20-60 s | Same as rollback |
| Nightly remote smoke (TLS + sealed) per run | success, ~25 s job time | Last five runs (2026-12-08 to 2026-12-10) were all success in 22-51 s |
| `studio-hub` `https://16-178-84-194.sslip.io/` and `https://content.16-178-84-194.sslip.io/status` | `200` before and after | Not touched by the drill |
| `rpg-tc-gateway` / `rpg-tc-gameserver` image IDs | unchanged: `sha256:aca18adbe3e5...` / `sha256:44e55922dc08...`, started 2026-12-10T06:07Z | Not touched by the drill |

Known caveat before starting: the schema does not move in this release, so the
"previous image starts against the current schema" check is real (the previous
image must boot, run its migrator and find nothing to do) but weak: it cannot
prove tolerance of a newer schema, because there is no newer schema.

Pass criteria per step: `./stack.sh health` prints `OK` on every line, the
running image IDs equal the intended ones, `schema_migrations` max version is `4`,
and a Nightly remote smoke run dispatched after the step concludes `success`.

## 2. Result summary

| Step | Result | Time | Smoke run (TLS + sealed) |
|---|---|---|---|
| 1. Record previous release | **FAIL, recovered**: the previous image IDs no longer existed in the image store (§3.1). The previous release was rebuilt from `eea53a7`, and its binaries are byte-identical to the ones that were running | rebuild 5 s (fully cached) | - |
| 2. Backup | PASS | 1 s | - |
| 3. Release `eea53a7` to `7f3ded9` (`git pull --ff-only` + `./stack.sh up`) | PASS | **224 s** command start to `health` OK (13:08:20Z to 13:12:04Z) | [48554995576](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48554995576) success |
| 4. Rollback to previous images (no build) | PASS | **4.5 s** command start to `health` OK (13:20:17.604Z to 13:20:22.080Z) | [48555239267](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48555239267) success |
| 5. Roll forward to develop images (no build) | PASS | **4.3 s** command start to `health` OK (13:21:41.783Z to 13:21:46.031Z) | [48555453307](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48555453307) success |
| Previous image against the current schema | PASS (weak, see §1) | - | `schema_migrations` max `4` before, after release, during rollback and after roll-forward. The previous image wrote a `player_states` row at 13:21:14.928Z |
| Final state | PASS | - | Stack on `7f3ded9` images, `health` all OK, `rpg-tc-*` and `studio-hub-*` unchanged, both studio-hub URLs `200` |

The runbook steps did not work exactly as written. The corrections are in §4.

## 3. Measured values

All times are UTC on 2026-12-10. Every command ran on the VM over
`ssh -i ~/.ssh/oracle_a1 ubuntu@16.178.84.194` from
`~/rpg-mmo-server/backend/deploy`, unless it is a `gh` or `curl` command run from
the operator PC.

### 3.1 Previous release (step 1)

```bash
git rev-parse HEAD                                   # eea53a7bde6d8b1fbe11f740ed1de73c9c645d92, clean except ?? .env.bak-20261210
docker inspect -f '{{.Name}} {{.Image}} {{.Config.Image}} {{index .Config.Labels "org.opencontainers.image.revision"}}' \
  rpg-gateway rpg-gameserver rpg-gameserver-map02
docker image inspect sha256:1ded6232f43f...          # "No such image"
docker info -f '{{.Driver}} {{json .DriverStatus}}'  # overlayfs [["driver-type","io.containerd.snapshotter.v1"]], Docker 29.10.1
```

| Container | Image ID (running) | `Config.Image` | Revision label | Image record |
|---|---|---|---|---|
| `rpg-gateway` | `sha256:1ded6232f43fba9178c4fa430cb3f95d1b07b93e14063afd787f1773e411841a` | `rpg-mmo/gateway:dev` | `unknown` | **gone** |
| `rpg-gameserver` | `sha256:adc1c22969b05941d7d85ee774a252ad570d24dc0b3d5bc75fea04adac6ca56f` | `rpg-mmo/gameserver-dotnet:dev` | `unknown` | **gone** |
| `rpg-gameserver-map02` | same as `rpg-gameserver` | same | `unknown` | **gone** |

The planned `docker tag <id> rpg-mmo/<svc>:drill-prev-eea53a7` failed with
`No such image`. This host uses the containerd image store. On that store an image
that loses its last tag is deleted, even while containers still run from it. CD
rebuilt `rpg-mmo/*:dev` for the `rpg-tc` stack at about 06:07Z (RUNBOOK-CLOUD-VM
§12), so the manual stack's images lost their only tag then. `RepoDigests` could
not be read for the same reason. There was no previous image to pin.

Recovery: rebuild the previous release from the checkout, which was still at
`eea53a7`, with the same Dockerfiles `stack.sh` uses, before pulling:

```bash
docker build -q -f docker/Dockerfile.gateway \
  --build-arg GIT_REVISION=eea53a7bde6d8b1fbe11f740ed1de73c9c645d92 -t rpg-mmo/gateway:drill-prev-eea53a7 ..
docker build -q -f docker/Dockerfile.gameserver-dotnet \
  --build-arg GIT_REVISION=eea53a7bde6d8b1fbe11f740ed1de73c9c645d92 -t rpg-mmo/gameserver-dotnet:drill-prev-eea53a7 ..
```

13:07:38Z to 13:07:43Z (5 s, every layer cached).

| Image | ID | Revision label |
|---|---|---|
| `rpg-mmo/gateway:drill-prev-eea53a7` | `sha256:9ef62e8a7f726d8bcfd84c053c89752a507b8f3dacf7f5bfa2aaf1287c6a5ca4` | `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92` |
| `rpg-mmo/gameserver-dotnet:drill-prev-eea53a7` | `sha256:902cf71b0ee168ebb18134d70eea01c0b49bb03fcd9e87e0d420046ebf9602a4` | `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92` |

The image IDs differ from the lost ones because the revision label and the
creation time differ. To check that the rebuild is the same software, compare the
binaries in the running pre-drill containers with the rebuilt images
(`docker cp <container>:<path> - | sha256sum`):

| Binary | Running before the drill | Rebuilt `drill-prev` image |
|---|---|---|
| `/usr/local/bin/gateway` | `234cb14f71e2a73fc64a5a35cb9e8325e50768ef6b1f41baf32594b75304fef9` | `234cb14f71e2a73fc64a5a35cb9e8325e50768ef6b1f41baf32594b75304fef9` |
| `/app/GameServer` | `40c8a0ad36b5caf13449c376a1e21d6d7e4bd6d3c242dc34bfe3f38624994589` | `40c8a0ad36b5caf13449c376a1e21d6d7e4bd6d3c242dc34bfe3f38624994589` |

Byte-identical. The rollback target is the previous release's code, although it is
not the previous image record. Two limits apply. This only worked because the
build cache still held the `eea53a7` layers. A cold rebuild of a NativeAOT binary
is not proven to be byte-identical.

Other state before the release:

| Item | Value |
|---|---|
| `schema_migrations` (`rpg-postgres-game`) | versions `1`-`4`, all applied 2026-12-08T04:14:26Z |
| `./stack.sh health` | all five lines `OK` (`nakama OK (https)`) |
| TLS / sealed | `TLS_DIR` set in `.env`, `GAMESERVER_SEALED=require` (names checked only, no values read) |
| `.env` | 417 lines, sha256 prefix `3b618945243d60d1`. `GATEWAY_IMAGE=rpg-mmo/gateway:dev`, `GAMESERVER_IMAGE=rpg-mmo/gameserver-dotnet:dev` |
| Host | x86_64, 2 vCPU, 7 GiB RAM, `/` 15G of 29G used |

### 3.2 Backup (step 2)

```bash
db/backup.sh --dir ~/backups
```

13:08:07Z. `meta-20261210T130807Z.dump` (60K) and `gamestate-20261210T130808Z.dump`
(56K). Retention kept two dumps per database (limit 7), so nothing was pruned. PASS.

### 3.3 Release (step 3)

```bash
git fetch origin && git status -sb                 # develop...origin/develop [behind 32]
git pull --ff-only                                 # eea53a7 -> 7f3ded9bb1b6061d7385e3895517f098789d42a8
git diff --stat eea53a7 HEAD -- .env.example       # empty: no new or renamed key
export STACK_ADVERTISE_HOST=16.178.84.194 STACK_GIT_REVISION=7f3ded9bb1b6061d7385e3895517f098789d42a8
./stack.sh up && ./stack.sh health
```

| Item | Value |
|---|---|
| Start / health OK | 13:08:20Z / 13:12:04Z, **224 s** |
| What `up` did | Rebuilt `modules/nakama.so` (13:09:07Z), built both images, recreated `rpg-gateway`, `rpg-gameserver`, `rpg-gameserver-map02`, restarted `rpg-nakama` |
| `rpg-gateway` | `sha256:cfd98faf378b025067ca758d8891facb971c822cc4ece30cf3974bb24f197879`, revision `7f3ded9b...` |
| `rpg-gameserver`, `rpg-gameserver-map02` | `sha256:b3c15686359731985df73bb6caa7dc0584beca24b29d4660dbce4b2d2fc93953`, revision `7f3ded9b...` |
| `RepoDigests` | `rpg-mmo/gateway@sha256:cfd98faf...` and `rpg-mmo/gameserver-dotnet@sha256:b3c15686...`. On the containerd store a local build reports its own manifest digest here, which equals the image ID. It is not a registry digest |
| `schema_migrations` | max `4`, count `4` (no migration ran) |
| Game server log | `using postgres player store`, `Sealed session: REQUIRED`. Gateway log: `"tls":true,"encrypted":true` |
| `./stack.sh health` | all `OK` |
| Smoke | `gh workflow run nightly-remote-smoke.yml --repo Cuvara/rpg-mmo-server --ref develop` at 13:19:27Z. Run [48554995576](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48554995576): success, `SMOKE=PASS`, `nakama_health` over `https://16.178.84.194:7350`, `gameserver_join ... sealed=true`. The DB legs are SKIP by design: the remote runner has no DB access |

Nakama outage during the release: `stack.sh` stops `rpg-nakama` before it builds
the plugin and starts it again only after both image builds. Nakama was down from
about 13:08:20Z to 13:12:03Z (about 3.7 min). Gateway and game servers kept serving
until their recreate at about 13:12:03Z. No Go source and no
`nakama-plugin.Dockerfile` changed in `eea53a7..7f3ded9`. The plugin was already
older than one of its sources before the drill, and the cause was not determined.

### 3.4 Rollback to the previous images (step 4)

First, a probe that replays the way `stack.sh` loads `.env` (`set -a; . ./.env`):

```bash
GATEWAY_IMAGE=rpg-mmo/gateway:drill-prev-eea53a7 bash -c 'set -a; . ./.env; set +a; echo $GATEWAY_IMAGE'
# -> rpg-mmo/gateway:dev
```

The command-line value is overwritten. `GATEWAY_IMAGE=... ./stack.sh up --no-build`
would recreate nothing and roll nothing back, and it would print no warning (§4,
correction 3). So the rollback edits the two image lines in `.env` and keeps every
other line:

```bash
install -m 600 .env /tmp/env.drill-orig          # byte copy, removed at the end of the drill
export STACK_ADVERTISE_HOST=16.178.84.194
sed -i -e 's|^GATEWAY_IMAGE=rpg-mmo/gateway:dev$|GATEWAY_IMAGE=rpg-mmo/gateway:drill-prev-eea53a7|' \
       -e 's|^GAMESERVER_IMAGE=rpg-mmo/gameserver-dotnet:dev$|GAMESERVER_IMAGE=rpg-mmo/gameserver-dotnet:drill-prev-eea53a7|' .env
./stack.sh up --no-build && ./stack.sh health
```

| Item | Value |
|---|---|
| Start / health OK | 13:20:17.604Z / 13:20:22.080Z, **4.5 s** |
| Recreated | `rpg-gateway`, `rpg-gameserver`, `rpg-gameserver-map02` only. Nakama, Postgres and Redis kept running. The TLS overlay and map02 stayed in place, because `stack.sh` built the compose command |
| `rpg-gateway` | `sha256:9ef62e8a...` (`drill-prev-eea53a7`), revision `eea53a7b...`, restarts 0 |
| `rpg-gameserver`, `rpg-gameserver-map02` | `sha256:902cf71b...` (`drill-prev-eea53a7`), revision `eea53a7b...`, restarts 0 |
| Binary hashes in the running containers | gateway `234cb14f...`, GameServer `40c8a0ad...`: identical to before the drill |
| Registry | `servers:id:gs-dotnet-map_01` `identity_key` = the identity the new pod logged at 13:20:21.462Z, `addr 16.178.84.194:9000` |
| Previous image against current schema | `schema_migrations` max `4`, count `4`, unchanged. `using postgres player store` logged. 0 `ERROR` lines in the game server, 0 in the gateway. `player_states` max `updated_at` 13:21:14.928Z: the previous image saved the smoke player's row |
| Smoke | Run [48555239267](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48555239267) (13:20:49Z to 13:21:17Z): success, `SMOKE=PASS`, `sealed=true identity_checked=true` |

### 3.5 Roll forward to develop (step 5)

```bash
docker image inspect -f '{{.Id}}' rpg-mmo/gateway:dev rpg-mmo/gameserver-dotnet:dev   # still cfd98faf... / b3c15686...: CD had not moved :dev
export STACK_ADVERTISE_HOST=16.178.84.194
install -m 600 /tmp/env.drill-orig .env          # restore the original .env byte for byte
./stack.sh up --no-build && ./stack.sh health
```

| Item | Value |
|---|---|
| Start / health OK | 13:21:41.783Z / 13:21:46.031Z, **4.3 s** |
| Registry at health time | `identity_key` differed from the rolled-back pod's: the `registry OK` line read the new pod, not a stale entry |
| `rpg-gateway` | `sha256:cfd98faf...` (`rpg-mmo/gateway:dev`), revision `7f3ded9b...` |
| `rpg-gameserver`, `rpg-gameserver-map02` | `sha256:b3c15686...` (`rpg-mmo/gameserver-dotnet:dev`), revision `7f3ded9b...` |
| `.env` | sha256 prefix `3b618945243d60d1`, identical to before the drill |
| `schema_migrations` | max `4` |
| Smoke | Run [48555453307](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48555453307) (13:21:57Z to 13:22:20Z): success, `SMOKE=PASS`, `sealed=true` |

### 3.6 Final state (13:22:42Z)

| Check | Result |
|---|---|
| Checkout | `7f3ded9` (= `origin/develop`), `git status` only `?? .env.bak-20261210` (pre-existing, left alone) |
| `./stack.sh health` | nakama OK (https), gateway OK, game server OK, redis OK, registry OK |
| map_02 | `servers:id:gs-dotnet-map_02` `addr 16.178.84.194:9002`, `transport kcp`, 0 `ERROR` lines |
| `rpg-tc-gateway` / `rpg-tc-gameserver` | `sha256:aca18adbe3e5...` / `sha256:44e55922dc08...`, started 06:07:18Z / 06:07:19Z: unchanged |
| `rpg-tc-nakama`, `rpg-tc-redis` | running, healthy, start times unchanged (04:57Z) |
| `studio-hub-*` (4 containers) | running, healthy, started 2026-12-09T12:01Z: unchanged |
| `https://16-178-84-194.sslip.io/`, `https://content.16-178-84-194.sslip.io/status` | `200`, `200` (also `200`/`200` at 13:06:39Z before the drill) |
| Images kept | `rpg-mmo/gateway:drill-prev-eea53a7`, `rpg-mmo/gameserver-dotnet:drill-prev-eea53a7` are kept on purpose: they are the rollback target for the current release. The corrected runbook procedure names such tags `prev-<sha>`, so the next release's operator looks for `drill-prev-eea53a7` (or retags it `prev-eea53a7` with `docker tag`) to find this rollback target. Remove with `docker image rm` once a later release is tagged the same way |
| Disk | `/` 19G of 29G (was 15G). Build cache 4.4 GB, 4.1 GB of it reclaimable (`docker builder prune`, not run) |
| Temporary files | `/tmp/env.drill-orig` removed |

### 3.7 Live state read (row "4 deploy | Live state"), added after the drill

This read was made **after** the drill, at the final roll-forward state
(containers started 13:21:45Z). It was **not** taken after each step (release,
rollback, roll-forward), so it proves the end state only.

Read-only, from the VM, at 2026-12-10T13:43:00Z to 13:43:07Z. Nothing was
restarted, changed or deployed. The two game server containers publish their
metrics and `/status` listener on host ports 9101 (map_01) and 9103 (map_02).

```
ssh -i ~/.ssh/oracle_a1 ubuntu@16.178.84.194
curl -s -m 5 localhost:9101/status        # rpg-gameserver
curl -s -m 5 localhost:9103/status        # rpg-gameserver-map02
docker inspect -f 'label revision={{index .Config.Labels "org.opencontainers.image.revision"}} image={{.Image}} started={{.State.StartedAt}}' rpg-gameserver rpg-gameserver-map02
```

| Container | `/status` | Revision label | Image ID |
|---|---|---|---|
| `rpg-gameserver` (map_01) | `ok true`, `tick_rate 60`, `achieved_tick_hz 60.0`, `map_id map_01`, `sgl.version 0.10.0`, `uptime_seconds 1275`, `postgres connected`, `redis connected`, `sealed_required true` | `7f3ded9bb1b6061d7385e3895517f098789d42a8` | `sha256:b3c156863597...` |
| `rpg-gameserver-map02` (map_02) | `ok true`, `tick_rate 60`, `achieved_tick_hz 59.99`, `map_id map_02`, `sgl.version 0.10.0`, `uptime_seconds 1274`, `postgres connected`, `redis connected`, `sealed_required true` | `7f3ded9bb1b6061d7385e3895517f098789d42a8` | `sha256:b3c156863597...` (same image) |

Result: **PASS for revision and `tick_rate`; the protocol version is not on `/status`.**

- Revision: both containers carry label `7f3ded9bb1b6...`, which is the expected
  `7f3ded9`. This comes from the image label, because **`/status` has no
  `revision` field** in this build.
- `tick_rate`: `60` on both, as expected.
- Protocol version: **`/status` has no protocol field either**. The wire protocol
  version of the running build is the source constant
  `WireProtocol.ProtocolVersion = 3` (window `MinSupportedProtocolVersion = 2`)
  in `gameserver-dotnet/GameServer/Net/WireProtocol.cs` at `7f3ded9`. It was
  read from the source, not from the running process. The startup logs say
  "protocol 2 geometry" and "protocol-2 protobuf clients" (field delta), which
  are feature notes, not the build's protocol version.

So the runbook §2 row "Live state" names fields (`revision`, protocol) that
`/status` does not publish. The row is corrected to say where each value is
actually read (see `RELEASE-RUNBOOK.md` §2). Follow-up: publish `revision` and
`protocol_version` on `/status`; that is a game server change and is out of
scope for this docs drill.

## 4. What the runbooks got wrong, and the corrections

1. **"Redeploy the previous image digest" (RELEASE-RUNBOOK §3) does not work for
   this stack unless the previous image is tagged before the release.** The
   manual stack builds `rpg-mmo/*:dev` locally. On the containerd image store, the
   previous build is deleted as soon as `:dev` moves, by the next `stack.sh up` or
   by a CD run that rebuilds `:dev` on the same host. Correction: add as the first
   step of an image release on a host that builds locally:
   ```bash
   old=$(git rev-parse --short HEAD)
   docker tag "$(docker inspect -f '{{.Image}}' rpg-gateway)" rpg-mmo/gateway:prev-$old
   docker tag "$(docker inspect -f '{{.Image}}' rpg-gameserver)" rpg-mmo/gameserver-dotnet:prev-$old
   docker inspect -f '{{ index .Config.Labels "org.opencontainers.image.revision" }}' \
     rpg-mmo/gateway:prev-$old rpg-mmo/gameserver-dotnet:prev-$old
   ```
   Tag the image ID of the **running container**, not `rpg-mmo/*:dev`. `cd.yml`
   rebuilds `rpg-mmo/*:dev` for the `rpg-tc` stack on this same VM (this drill saw
   it at about 06:07Z, §3.1), so `:dev` can point at the `rpg-tc` build. Tagging
   `:dev` would then record the wrong commit and a rollback would run it. Check
   the revision label of each `prev-` tag. The manual stack's image is lost on
   every CD run, not only on release, so tag it before any such run too.
   Always build with `STACK_GIT_REVISION=<sha>`, so the revision label says
   what is running. When the image is already lost, rebuild the old commit.
   §3.1 measured that this gives byte-identical binaries with a warm build cache.
2. **The "previous digest" on this stack is the image ID plus the revision label.**
   `RepoDigests` of a local build on the containerd store is
   `<repo>@<image id>`, not a registry digest (§3.3). It is a good identity on this
   host and means nothing on another host.
3. **`GATEWAY_IMAGE=... ./stack.sh up --no-build` silently does nothing.**
   `stack.sh` sources `.env` with `set -a`, and `.env` (from `.env.example`)
   sets `GATEWAY_IMAGE` and `GAMESERVER_IMAGE`. Neither name is in
   `STACK_OVERRIDABLE` (§3.4 probe). Correction: change the two lines in `.env`,
   as CICD.md §7 says, then run `./stack.sh up --no-build`. Out-of-scope code
   follow-up: add both names to `STACK_OVERRIDABLE` in `stack.sh`.
4. **The CICD.md §7 command `docker compose --profile realtime --profile monitoring up -d`
   is wrong for the manual stack with TLS.** Plain `docker compose` loads only
   `docker-compose.yml` + `docker-compose.override.yml`. It drops
   `docker-compose.tls.yml` and `docker-compose.override.tls.yml`, which
   `stack.sh` adds when `TLS_DIR` is set. It also does not set
   `LOCAL_ADVERTISE_HOST`, so map_01 and map_02 would advertise `127.0.0.1`. This
   finding comes from reading `stack.sh`; the drill did not run that command.
   Correction for the manual stack: edit `.env` (item 3),
   `export STACK_ADVERTISE_HOST=<vm-public-ip>`, then `./stack.sh up --no-build`.
   The §7 command fits only the CD-generated `.env` of a containers-mode deploy.
5. **The RUNBOOK-CLOUD-VM §9 rollback (`git checkout <old-sha>`, `./stack.sh up`)
   is the slow path.** It rebuilds images (minutes) and leaves a detached HEAD.
   The image-pin rollback measured 4.5 s. Keep the §9 path for a rollback that
   also needs an old `.env.example` or compose file.
6. **`./stack.sh health` can read a stale registry entry right after a recreate.**
   The registry line checks that `servers:map:<map>` has a member. The old pod's
   entry lives for up to 15 s (heartbeat TTL), and health ran about 1 s after the
   new pod started. In this drill, the identity check proved the line read the new
   pod (§3.4, §3.5), but `health` alone does not prove it. After a recreate, also
   compare `HGET servers:id:gs-dotnet-map_01 identity_key` before and after, or
   rely on the smoke run.
7. **A release can take Nakama down for the length of the image builds.** When
   `stack.sh up` decides the plugin is stale, it stops Nakama before the plugin
   build and starts it only after both image builds: 3.7 min on this host (§3.3).
   Plan the release window for it, or build the images first with `stack.sh` not
   involved and then run `./stack.sh up`.

## 5. Not drilled here

- A server image built by `publish-images.yml` and pinned by registry digest.
  This stack has no registry images. The CD stack (`rpg-tc`) and `cd.yml` were
  out of scope.
- A release that carries a migration. The schema did not move (`4` before and
  after), so "the previous image tolerates the newer schema" was only tested for
  "no newer schema".
- A cold-cache rebuild of an old commit (item 1 recovery). Only the warm-cache
  rebuild was measured to give identical binaries.
- The CICD.md §7 raw `docker compose` command (item 4), on purpose.
- The live state read (§3.7) was taken once, at the final state, not after the release and the rollback; and `/status` itself does not show the revision or the protocol version.


See also: [`2026-12-10-release-verification.md`](2026-12-10-release-verification.md) (pin verification and client-pin rollback rehearsal) and `backend/docs/RELEASE-RUNBOOK.md` (status DRILLED 2026-12-10).
