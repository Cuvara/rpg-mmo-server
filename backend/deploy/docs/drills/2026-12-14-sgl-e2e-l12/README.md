# L12 drill artifacts (2026-12-14)

Record: [`../2026-12-14-sgl-e2e-l12.md`](../2026-12-14-sgl-e2e-l12.md).

These three files are the drill-only tooling used for L12 steps 2 to 5. They are kept
so a reviewer can read exactly what produced the numbers in the record. **They are not
part of the product**: nothing here is built, tested or shipped by CI, and none of it is
a supported client or deploy path. Issue
[rpg-mmo-server#563](https://github.com/Cuvara/rpg-mmo-server/issues/563) tracks the
missing product-side way for a Go client to send `sgl_id`.

## Files

| File | What it is |
|---|---|
| `l12probe.go.txt` | Source of the probe `l12probe`. Verbatim copy of the file used in the drill. The `.txt` suffix keeps Go tooling from compiling it. sha256 of the committed (LF) file `4185291d514f8ddb0b3028adcf976cc2979a783c63dcf4f6307202bd1c702c54`; the drill copy had CRLF line endings (sha256 `b67af7e35bef6eb9be0db5f5f1dd90070bf0975af7c26f440ee34dccaf311757`) and is otherwise identical. |
| `probe.sh` | Runs on the VM. Reads `NAKAMA_SERVER_KEY` and `TRANSPORT_KEY` from the tenant env file, runs `l12probe` against the tenant's loopback ports, and prints only lines matching a fixed filter. It prints no key. |
| `deploy.sh` | Runs on the VM. Reads `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and `JWT_SECRET` from the tenant env file, exports them for the tenant smoketest (workaround for issue [#561](https://github.com/Cuvara/rpg-mmo-server/issues/561)), runs `tenant.sh deploy ... --apply`, and prints the timing and a filtered log excerpt. It prints no key. |

## Origin of the probe

`l12probe.go.txt` derives from `backend/smoketest/cmd/killprobe/main.go` at engine base
`c65c1820`. Everything up to the join is the unchanged killprobe flow (Nakama device
auth, `gateway_token` RPC, gateway `MsgAuth` and `MsgEnterWorld`, KCP join with
`TRANSPORT_KEY`, sealed session, walk to a mob and attack it). The drill added:

- `-sgl-id`: the SGL id sent as `JoinTokenRequest.sgl_id` in `MsgJoinToken`. The probe
  prints the join reply (`L12 join: sent sgl_id=... ok=... error=... server sgl_id=...`)
  and, on a refusal, `L12_JOIN_REFUSED error=... server_sgl_id=...`, then exits 3.
- `-hits N` (default 4): stop after N damage events dealt by this player.
- Damage-event capture: records `GAME_EVENT_TYPE_DAMAGE` events whose source is this
  player (the event amount is the damage applied after mitigation) and prints
  `L12_DAMAGE_DEALT [...]`.

## Known defects (not fixed: the source is the verbatim drill artifact)

1. **Damage attribution is not proof.** `l12probe.go.txt` line 201 decides that a damage
   event is the player's by `ev.Source == me.Handle`. `me` is refreshed from the
   snapshot's state only **after** that snapshot's events are processed, so the handle
   is the one from the **previous** snapshot. `source_id` is empty on Protobuf
   connections (`wire.proto`), so the handle is the only attribution the probe has. If a
   keyframe reassigns handles, the probe could count another entity's damage or miss the
   player's.
   Residual-risk reasoning: the control arm used the same binary and read 8 per hit;
   with the customer image four consecutive events read exactly 16 = 2 x 8, matching the
   new golden vector; a misattribution needs a handle reassignment between snapshots,
   and the probe did not log handle changes, so whether one happened is unknown. The
   measurement is credible but **not attribution-proof**.
2. **Deploy phases are not timestamped** by `deploy.sh` or the tenant deploy script, so
   the health and smoke sub-phase durations are NOT MEASURED (see "Recorded results").

Both are recaptured in the L12b re-run, tracked in ClickUp task 86ez0fh61: attribute by
stable entity id and timestamp every deploy phase, health included.

## Build

The probe is a copy of a `smoketest` command, so it builds inside the `backend/smoketest`
module, whose `go.mod` has `replace github.com/duycuong/rpg-mmo/shared => ../shared`. To
rebuild it, copy the source into the module as a `main` package and build for the VM
(Linux amd64) from `backend/smoketest`:

```bash
cd backend/smoketest
mkdir -p cmd/l12probe
cp ../deploy/docs/drills/2026-12-14-sgl-e2e-l12/l12probe.go.txt cmd/l12probe/main.go
GOOS=linux GOARCH=amd64 go build -o l12probe ./cmd/l12probe
rm -r cmd/l12probe   # drill only: never commit it
```

In the drill the binary was built locally, copied to `~/l12-drill/l12probe` on the VM,
and the source was removed from the worktree afterwards.

## Invocations used in the drill

On the VM, against tenant `l12test` (loopback ports 20000 gateway and 20008 Nakama HTTP):

```bash
probe.sh <sgl-id> <label>
deploy.sh <image-ref> <label>
```

`probe.sh` runs `l12probe -nakama http://127.0.0.1:20008 -server-key <from env file>
-gateway 127.0.0.1:20000 -map map_01 -budget 120s -hits 4 -sgl-id <sgl-id>` with
`TRANSPORT_KEY` from the env file. `deploy.sh` runs `./tenant/tenant.sh deploy l12test
--image <image-ref> --apply`.

SGL ids: base (engine) `sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5`,
customer `sgl1-sha256:302db719c11090bfee0a15c54ed224ea1a24c1e7f726527bf2ed7936255e832e`.
Images: `rpg-mmo/gameserver-dotnet:l12-base`, `rpg-mmo/gameserver-dotnet:l12-cust`.

## Recorded results

Copied from the drill evidence notes (task lead notes, all times UTC). The probe
output was recorded as the lines below; the full raw console output was not kept.
Ids are shortened with `...` exactly as recorded.

### `deploy.sh`

Deploy attempt 1, `deploy.sh rpg-mmo/gameserver-dotnet:l12-cust` with `NAKAMA_SERVER_KEY`
and `TRANSPORT_KEY` exported (no `JWT_SECRET` yet):

```text
09:19:25.100Z -> 09:19:31.997Z, 6.9 s, exit 1.
Health passed on attempt 1, smoketest failed "config: JWT_SECRET is required (env or --jwt-secret)",
automatic rollback: "ROLLED BACK: gameserver-dotnet serves rpg-mmo/gameserver-dotnet:l12-base again".
```

Deploy attempt 2, `JWT_SECRET` also exported:

```text
09:19:48.404Z -> 09:19:53.024Z, 4.62 s, exit 0, "APPLIED: gameserver-dotnet live on rpg-mmo/gameserver-dotnet:l12-cust".
Phases from the log: image inspect, graceful stop, env swap, up -d --no-deps, health attempt 1
"container=ok heartbeat=ok status=ok", smoketest (SMOKE_SEALED=1 SMOKE_ENCODING=proto) 7 PASS incl.
gameserver_join 1.114s snapshots=15 sealed=true.
```

Rollback, `deploy.sh rpg-mmo/gameserver-dotnet:l12-base`:

```text
09:20:09.766Z -> 09:20:14.442Z, 4.68 s, exit 0, health attempt 1 ok, SMOKE=PASS,
"APPLIED: gameserver-dotnet live on rpg-mmo/gameserver-dotnet:l12-base"; container image sha256:1b5cec5a....
```

Release history as printed by `tenant.sh history l12test`:

```text
2026-12-14T09:19:31Z l12test l12-base -> l12-cust rolled-back "smoketest: failed (exit 1)"
2026-12-14T09:19:53Z l12test l12-base -> l12-cust live "healthy and smoke passed"
2026-12-14T09:20:14Z l12test l12-cust -> l12-base live "healthy and smoke passed"
```

The deploy script does not timestamp the phases inside the whole-command time.

### `probe.sh`

Expected values were written before the runs: old rule 10-2 = 8 per hit, new rule
2*(10-2) = 16 per hit.

```text
Control (base image, base SGL id), 09:17:59.915Z:
  join ok, server sgl_id 76940bea..., L12_DAMAGE_DEALT [8 8 8 8].

New (customer image live, customer SGL id), 09:20:00.149Z:
  join ok, server sgl_id 302db719..., L12_DAMAGE_DEALT [16 16 16 16]
  (enemies at 16/16 HP die in one hit). /status sgl.id = 302db719..., sgl_mismatch "refuse".

Old SGL id against the customer image, base SGL id 76940bea..., 09:20:01.922Z:
  join reply ok=false error="sgl_version_mismatch", server sgl_id=302db719...; exit 3.
  Server log WARN "Handshake from 172.28.0.1:40866 refused: client runs SGL sgl1-sha256:76940bea...,
  this server runs sgl1-sha256:302db719...".

After rollback, base SGL id, 09:20:14.470Z:
  join ok, L12_DAMAGE_DEALT [8 8 8 8] (old rule back).

After rollback, customer SGL id, 09:20:17.574Z:
  L12_JOIN_REFUSED sgl_version_mismatch, server sgl_id 76940bea....
```

