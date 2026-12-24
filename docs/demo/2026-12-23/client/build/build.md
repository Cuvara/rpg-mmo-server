# Windows cloud-test player build (S12 owner demo, 2026-12-23)

Result: **success**. A Windows x64 player of `Assets/Scenes/MainScene.unity` was built locally in
batch mode from IndieRPGMMOAdventure `origin/develop`, with the `cloud-test` backend profile
baked in and the build-time SGL id gate passing. This step did not connect to the VM.

## Path chosen and why

Path (b), local batch build (task lead decision):

- `10-build-development.yml` only offers `environment` `development` or `staging`. It cannot
  bake the `cloud-test` profile, so a CI player would target the wrong backend.
- That workflow takes about 48 min on the self-hosted runner. A local build from a project whose
  `Library` is already imported is faster.
- Changing the client workflow to offer `cloud-test` is a follow-up. The client repo was not
  changed.

## Provenance

| Item | Value |
|---|---|
| Client repo | `Cuvara/IndieRPGMMOAdventure` |
| Branch | `origin/develop` (detached worktree; `origin/develop` resolved to the same commit at build time) |
| Commit | `4e5465cd72d5dced3372fdb1336026ab6cdaf806` (merge of PR #193, `fix/testlab/c4-binder-probe`, committed 2026-12-22T10:24:20+07:00) |
| Project | existing client worktree `.wt-client-g3win` (run lead approved its use) |
| Unity | 6000.6.7f1 (b22767f04f04), from `ProjectSettings/ProjectVersion.txt` and log line 5 |
| Netcode | `com.cuvara.netcode` `v0.53.0` (PackageCache `07b50e313b7b`) |
| UnityDots | `com.cuvara.dots` `v0.35.0` (PackageCache `1807fae6746d`) |
| UIToolkit | `com.cuvara.uitoolkit` `v0.10.0` (PackageCache `687a36b8756b`) |
| Shared.GameLogic | `com.rpgmmo.shared-gamelogic` `sgl-v0.10.0` (Shared.GameLogic 0.10.0) |
| Backend profile | `cloud-test` (`BuildConfig/cloud-test.json` over `BuildConfig/base.json`) |
| Scripting backend | Mono, development build (from `BuildConfig/cloud-test.json`) |
| Scenes | 1 (`Assets/Scenes/MainScene.unity`, no `-bootScene`) |

Package versions come from the worktree `Packages/manifest.json` and match the resolved packages
the editor log lists (log lines 313-316).

### Worktree state (not clean)

`git -C .wt-client-g3win rev-parse HEAD` gave `4e5465cd72d5dced3372fdb1336026ab6cdaf806`.
`git -C .wt-client-g3win status -s` was the same before and after the build:

```
 M Assets/Settings/DefaultVolumeProfile.asset
 M Assets/Settings/PC_RPAsset.asset
 M Assets/Settings/UniversalRenderPipelineGlobalSettings.asset
 M "Assets/UI/PenpotTest/Fonts/SourceSansPro-Bold SDF.asset"
 M "Assets/UI/PenpotTest/Fonts/SourceSansPro-Regular SDF.asset"
 m Packages/com.gdk.core
 M ProjectSettings/GraphicsSettings.asset
```

These changes come from an earlier lane, not from this build. They are render pipeline, font
asset and graphics settings, plus a dirty `Packages/com.gdk.core` submodule. They do not touch
`BuildConfig/`, `Assets/BuildScripts/` or the package pins. This build did not touch them. The
build changed no tracked file, and `Packages/packages-lock.json` is unchanged.
`BackendProfileBaker.Cleanup` removed the generated `Assets/BuildScripts/BakedProfile/` folder
after the build.

## Command

Run from Git Bash. `CUVARA_BUILD_NAKAMA_KEY` and `CUVARA_BUILD_TRANSPORT_KEY` were explicitly
unset, so no secret was baked:

```bash
env -u CUVARA_BUILD_NAKAMA_KEY -u CUVARA_BUILD_TRANSPORT_KEY \
  "C:/Program Files/Unity/Hub/Editor/6000.6.7f1/Editor/Unity.exe" \
  -quit -batchmode -nographics \
  -projectPath 'C:\Workspaces\UnityIndie\.wt-client-g3win' \
  -buildTarget Win64 \
  -executeMethod PlayerBuilder.Build \
  -backendProfile cloud-test \
  -buildOutput 'C:\Workspaces\UnityIndie\.wt-client-g3win\Builds\CloudTest-s12' \
  -logFile 'C:\Workspaces\UnityIndie\.wt-client-g3win\Builds\cloudtest-s12-build.log'
```

The command took the machine-wide Unity lock (`unity-test.lock`) from 2026-12-23T03:17:37Z to
03:57:48Z, after Unity had exited. Free RAM was 2.7 GB at first. The build waited until more than
4 GB was available (8 GB at 03:16Z), so AnyDesk did not need to be stopped.

## Timing

| Item | UTC |
|---|---|
| Unity start | 2026-12-23T03:17:51Z |
| `[PlayerBuilder] Building StandaloneWindows64 ...` | about 03:23:16Z (nearest timestamp in the log) |
| `Build Finished, Result: Success.` | between 03:54:21Z and 03:57:01Z (seen by the log watcher; the log line has no timestamp) |
| Unity exit (last log write) | 2026-12-23T03:57:18Z |
| Duration | 39 min 27 s |

About 28 min of that was IL post-processing starvation. This is the known host issue (see
`backend/docs/measurements/internet-smoke-a5a6.md` line 74): `Unity.ILPP.Runner` ran at
`BelowNormal` priority, and single assemblies took 314-978 s in EILPP. For example, this log line:

```
  - EILPP : Unity.Transforms : : 977916ms (~354461ms)
```

At 03:51:47Z the runner (one PID) was raised to `Normal` priority. The rest of the build then
finished in about 5 min. While the runner starved, the log also shows 18 copies of
`Error when executing service method 'PostProcessAssembly'.` /
`System.IO.IOException: The request stream was aborted.` These are gRPC calls from the ILPP runner
that faulted. The build still succeeded.

## Output

| Item | Value |
|---|---|
| Executable | `Builds/CloudTest-s12/StandaloneWindows64/IndieRPGMMOAdventure.exe` (in the client worktree; not committed) |
| Exe size | 667136 bytes |
| Exe SHA-256 | `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2` |
| `UnityPlayer.dll` SHA-256 | `38db99e19730fad74e8cc21758c87ffe7387b7774ebd9a14405c62ae481f2550` |
| Player folder size | 136090488 bytes (the same value as PlayerBuilder's "uncompressed content") |
| Unity exit code | 0 (`Application will exit with return code 0`) |

The exe is the small Unity launcher. The game code and data live in `IndieRPGMMOAdventure_Data/`
and `UnityPlayer.dll` next to it, so copy the whole `StandaloneWindows64/` folder. The
`IndieRPGMMOAdventure_BackUpThisFolder_ButDontShipItWithYourGame` folder is Unity's debug-symbol
backup and is not needed to run.

## Key log lines

SGL id gate. The line appears at log lines 2505 and 12706, because `PlayerBuilder.Build` and the
`IPreprocessBuildWithReport` hook each run it once:

```
[SglIdentityBuildCheck] match: SglIdentity.Id sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5 (Shared.GameLogic 0.10.0) equals the expected id from backend.expectedSglId in BuildConfig/cloud-test.json.
```

The expected client SGL id for `sgl-v0.10.0` is
`sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5`, so they match.
This proves only that the client and the profile agree. Whether the VM game server reports the
same id is checked in the connection step, against its `/status` `sgl.id`.

Baked profile (log line 2668):

```
[BackendProfileBaker] Environment cloud-test; fields set: backend.expectedSglId, backend.gatewayHost, backend.gatewayPort, backend.gatewayTls, backend.gatewayTlsCertFile, backend.mapId, backend.nakamaHost, backend.nakamaPort, backend.nakamaScheme, backend.nakamaTlsCertFile, backend.profileName, backend.sealed; server key supplied: False; transport key supplied: False
```

Build result (log lines 2529, 29530 and 30109):

```
[PlayerBuilder] Building StandaloneWindows64 -> C:\Workspaces\UnityIndie\.wt-client-g3win\Builds\CloudTest-s12\StandaloneWindows64\IndieRPGMMOAdventure.exe (1 scene(s))
Build Finished, Result: Success.
[PlayerBuilder] Build succeeded: C:\Workspaces\UnityIndie\.wt-client-g3win\Builds\CloudTest-s12\StandaloneWindows64\IndieRPGMMOAdventure.exe is 667136 bytes (uncompressed content 136090488 bytes)
```

The last 40 log lines are in [build-log-tail.txt](build-log-tail.txt). The Windows user name is
replaced with `<user>`. That excerpt has no IP address or host name.

## What the player needs at launch

- **Nakama server key.** It is not baked (`server key supplied: False`, by design). Pass it at
  launch with `-cuvara-*` flags or `CUVARA_NAKAMA_SERVER_KEY`, taken from private state. Never
  put it in the repo.
- **Transport key.** It is not baked either. Pass it only if the VM sets `TRANSPORT_KEY`.
- **TLS pins.** Copy `gateway.pem` and `nakama.pem` (both are the VM's public `tls.crt`) into the
  player's `Application.persistentDataPath`. See `docs/BACKEND-PROFILE.md` "Building
  `cloud-test`" in the client repo, and `RUNBOOK-CLOUD-VM.md` section 13.
- **Hosts.** The gateway and Nakama hosts come from the committed `BuildConfig/cloud-test.json`,
  shown here as `<vm-host>`. If the VM address has changed since that overlay was written,
  override the hosts at launch with flags or environment variables.

## Other log notes (not blocking)

- Two `MissingFieldException: Field not found: System.Action`1<UnityEngine.UIElements.IMGUIContainer> UnityEngine.UIElements.UIElementsUtility.s_BeginContainerCallback`
  lines appear at editor start (log lines 1735 and 1760). They come from an editor-only plugin
  that reflects on a UIElements internal that is missing in 6000.6.7f1. They do not affect the
  player.
- `warning UAC0009: DEVELOPMENT_BUILD preprocessor directive has been deprecated` appears in
  `Packages/com.gdk.core` and `Packages/com.gdk.3rd`. These packages are out of scope here.
- `Curl error 7: Failed to connect to config.uca.cloud.unity3d.com port 443` is the Unity cloud
  config endpoint. It has no effect on the build.
- The build log itself (`Builds/cloudtest-s12-build.log`, 30148 lines) stays in the client
  worktree. It contains LAN adapter addresses, so it is not copied into this repo.
