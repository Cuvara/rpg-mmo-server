# Unity reference client against the live VM (S12 owner demo, 2026-12-23)

Result: **blocked at the game-server join by an SGL version mismatch.** The Windows
`cloud-test` player logged in to Nakama over pinned https and authenticated with the gateway
over pinned TLS. The gateway then assigned `map_01`. The game server refused the join because
the player was built against Shared.GameLogic 0.10.0 and the VM runs 0.12.0. The VM refuses a
mismatched `sgl_id`, so world entry, movement, combat and two-client visibility could not run.
As the task lead instructed, the connection step stopped after one attempt with client A.

## Build used

| Item | Value |
|---|---|
| Player | Local batch build, see [build/build.md](build/build.md) |
| Client commit | IndieRPGMMOAdventure `origin/develop` `4e5465cd72d5dced3372fdb1336026ab6cdaf806` |
| Exe SHA-256 | `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2` |
| Profile | `cloud-test` (`BuildConfig/cloud-test.json` over `BuildConfig/base.json`), Mono development build |
| Unity | 6000.6.7f1 |
| Client pins | `com.cuvara.netcode` `v0.53.0`, `com.cuvara.dots` `v0.35.0`, `com.cuvara.uitoolkit` `v0.10.0`, `com.rpgmmo.shared-gamelogic` `sgl-v0.10.0` |

## VM versions

The VM values come from the task lead's brief and from the VM's https `/status` (read at
about 2026-12-23T04:09Z, before the run).

| Item | Value |
|---|---|
| Stack | manual stack, `map_01` |
| Server | `rpg-mmo-server` `develop` `fe029dd4` |
| Shared.GameLogic | 0.12.0 (`/status` `sgl.version`) |
| SGL mismatch mode | `refuse` (`/status` `sgl.sgl_mismatch`; `GAMESERVER_SGL_MISMATCH` unset). A mismatched `sgl_id` is refused. An absent `sgl_id` is admitted (`sgl.require_sgl_id` `False`) |
| Schema version | DB 4, binary 4 |
| Gateway hop | TLS, pinned to the VM's self-signed `tls.crt` |
| Nakama | https, pinned |
| Gameplay hop | KCP/UDP, sealed session required (`GAMESERVER_SEALED=require`), no transport key |

## SGL id check

| Side | SGL id | Version | Source |
|---|---|---|---|
| Player (expected) | `sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5` | 0.10.0 | [build/build.md](build/build.md), `[SglIdentityBuildCheck] match` line |
| VM game server | `sgl1-sha256:c3025fe396c73827ff0fe8066e30bb57caace3a7539e38cbca366b8dcf8fdbc3` | 0.12.0 | `https://<content-host>/status`, field `sgl.id` |

**The two ids differ.** The VM is in `refuse` mode, so the join is expected to fail. One
client was launched only to record what works before the refusal, and the refusal itself.

## Steps

The connection values were read from private state outside the repo. A private launcher,
also outside the repo, mapped them to the flags below. No value was written into this repo.
The flags follow `backend/deploy/docs/RUNBOOK-CLOUD-VM.md` section 7 and section 13.5.

```text
IndieRPGMMOAdventure.exe \
  -screen-width 1280 -screen-height 720 -screen-fullscreen 0 \
  -logFile <temp-dir-outside-repo>/client-A.log \
  -cuvara-device s12-demo-client-A -cuvara-instance A \
  -cuvara-gateway-host <vm-host> -cuvara-gateway-port 8000 \
  -cuvara-nakama-host <vm-host> -cuvara-nakama-port 7350 -cuvara-nakama-key <NAKAMA_SERVER_KEY> \
  -cuvara-nakama-scheme https -cuvara-nakama-tls-cert <private-dir>/nakama-tls.crt \
  -cuvara-gateway-tls 1 -cuvara-gateway-tls-cert <private-dir>/tls.crt \
  -cuvara-sealed 1 \
  -cuvara-status-url https://<content-host>/status -cuvara-content-url https://<content-host>/content \
  -cuvara-map map_01
```

`-cuvara-transport-key` was not passed, because the VM sets no `TRANSPORT_KEY`.

1. Read the VM `/status` over https and compare `sgl.id` with the player's expected id
   (table above): mismatch.
2. Launch client A once with the flags above.
3. Wait for the session result in the player log.
4. Take a screenshot of the window.
5. Close the player by its PID.

Client B was not launched. Nothing was retried. The VM mode was not changed, and no pin was
bumped.

## What worked

Log lines from `client-A.log`. Ids, addresses and local paths are replaced with `<...>`.

Transport security (both hops pinned, sealed session requested):

```text
[transport-security] Nakama (auth, meta) → <vm-ip>: https, pinned to <private-dir>/nakama-tls.crt
[transport-security] gateway → <vm-ip>: TLS, pinned to <private-dir>/tls.crt
[transport-security] game server (address assigned at join): will REQUEST a sealed session (ADR-22) over protobuf. Whether it is sealed is decided at the join by the server's GAMESERVER_SEALED; there is no negotiation and no cleartext fallback, so against a server with sealing off the join will time out rather than downgrade.
```

Nakama login over pinned https, with a character created on first login:

```text
[DOTSNet] Authenticating device=s12-demo-client-A
[Nakama] Authenticated as <user-id> (username=<username>)
[DOTSNet] Auth OK, user_id=<user-id>
[DOTSNet] character roster: 0/4 -> create 'Hero_<id>' (empty roster)
[DOTSNet] character: Hero_<id> (id=<character-id>, created)
```

Gateway TLS authentication and the enter-world redirect:

```text
[DOTSNet] State -> Authenticating
[Net] authenticated with the gateway as '<user-id>'
[DOTSNet] State -> Assigning
[Net] map 'map_01' assigned to <vm-ip>:9000 over KCP/UDP
[DOTSNet] State -> Joining
```

## What failed

The game server refused the join over KCP/UDP:

```text
[DOTSNet] State -> Disconnected
[DOTSNet] FATAL: Cuvara.Netcode.Client.NetworkException: game server refused the join: this client was built against Shared.GameLogic sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5, the server runs sgl1-sha256:c3025fe396c73827ff0fe8066e30bb57caace3a7539e38cbca366b8dcf8fdbc3; update the client
[DOTSNet] SGL version mismatch: client=sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5 server=sgl1-sha256:c3025fe396c73827ff0fe8066e30bb57caace3a7539e38cbca366b8dcf8fdbc3; the player is told to update the client
```

The second line is the `SessionFailureMapper` SGL mismatch log. On screen the player shows:

> Disconnected: Your game version is out of date. Please update your client.

![Client A after the refused join](media/01-sgl-refusal.png)

The screenshot shows no IP address, host, URL, account id or device id.

## Demo checklist

| Step | Status | Reason or evidence |
|---|---|---|
| Login (Nakama, pinned https) | **Shown** | `[DOTSNet] Auth OK` |
| Gateway auth (pinned TLS) and map assignment | **Shown** | `[Net] authenticated with the gateway`, `[Net] map 'map_01' assigned ... over KCP/UDP` |
| World entry (`IN WORLD as`) | **BLOCKED** | Join refused: client SGL `sgl1-sha256:76940bea…f896b5` (0.10.0) is not the VM SGL `sgl1-sha256:c3025fe3…8fdbc3` (0.12.0) |
| Movement | **BLOCKED** | Needs world entry; same SGL mismatch |
| Combat (attack a mob) | **BLOCKED** | Needs world entry; same SGL mismatch |
| Client A sees client B | **BLOCKED** | Needs world entry; client B was not launched, as instructed |
| Chat, friends, guild, moderation | **Missing in client, server RPCs exist** | The client has no social UI. The s9-social-client lane is wiring it |

## Follow-ups (not done here)

- **Client SGL pin bump to `sgl-v0.12.0`.** This removes the blocker. It is in flight in the
  s9 lanes. With a bumped build, rerun the full flow: two clients, world entry, movement,
  combat and A sees B.
- **`10-build-development.yml` cannot select `cloud-test`.** It offers only `development` and
  `staging`, so a `cloud-test` player has to be built locally (see [build/build.md](build/build.md)).
  A workflow change is a client follow-up.
- **The `cloud-test` profile has no status or content URL key.** Every launch needs
  `-cuvara-status-url` and `-cuvara-content-url` (RUNBOOK section 7 already records this).

## Client run window (demo load for the R8 note)

| Item | UTC |
|---|---|
| Start (client A launched) | 2026-12-23T04:10:29Z |
| End (client A closed by PID) | 2026-12-23T04:11:36Z |

Load on the VM in this window: one Nakama device login and character create, one gateway TLS
authentication with a map assignment, and one refused KCP join. No gameplay traffic. The
`/status` and `/content` reads over https happened just before the window.
