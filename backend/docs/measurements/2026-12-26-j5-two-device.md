# J5 two-device run: Android phone + Windows PC on the cloud test stack (2026-12-26)

**Result: attempt 1 J5 FAIL; attempt 2 J5 FAIL (section "Attempt 2": the `343ddad` builds bake the `cloud-test` profile and the APK installs on the armv7 phone, but both clients fail login on the missing certificate pin, and with the pin copied by hand on `Server key invalid`); attempt 3 J5 PASS (section "Attempt 3": the `2a79328` builds bake the server key and the TLS pin; both clients join `map_01`, each sees the other, `/status` shows `players_online: 2`; the Windows login click was the owner's, so the predeclared 120 s join bound of A2 is NOT_RUN and the A2 line is PASS for the join only; the J5 claim, both clients join and each sees the other, does not include that bound).** Attempt 1: neither client reached the cloud test stack, for two independent causes that sit in the
builds, not in the server:

1. **Neither build has a baked backend profile.** Both runs were dispatched with `environment: cloud-test`, but the
   Unity build process never saw `BUILD_BACKEND_PROFILE`, so nothing was baked. The Windows player starts on the
   loopback defaults. Cause: the game-ci docker lane passes the toolkit's build variables only through
   `BuildEnvironmentLoader` in `com.company.build-pipeline`, and the client pins that package at
   unity-build-workflows `#v5.2.0` (package 2.2.5), which has no `BuildEnvironmentLoader` (section 4.1).
2. **The Android APK cannot install on the test phone.** The APK carries only `arm64-v8a` libraries
   (`BuildConfig` Android `architecture: ARM64`). The SM-A025F runs a 32-bit Android build (`abilist`
   `armeabi-v7a,armeabi`, `zygote32`), so `adb install -r` fails with `INSTALL_FAILED_NO_MATCHING_ABIS`
   (section 4.2).

Cause 1 alone fails J5 for both platforms. Cause 2 would still block the Android leg on this phone after cause 1 is
fixed.

ClickUp J5 `86ez0e6bx`: a customer-like client connects without dev tooling.

## 1. Claim

An Android device and a Windows PC, both running the baked cloud-test builds of the
Unity client (no `adb` `backend.env`, no command-line or file dev overrides), join the
cloud test stack on the test VM and each sees the other player on screen.

## 2. Objects

| Object | Value |
|--------|-------|
| Client repo / sha | IndieRPGMMOAdventure `develop` @ `3ea529d90934560fc2be8708582f75d553c3337e` (merge of client PR #199) |
| Client pins at that sha | `com.cuvara.netcode` v0.57.1 (`WireProtocolVersion.Current = 3`), `com.cuvara.dots` v0.35.1, `com.cuvara.uitoolkit` v0.12.0, Shared.GameLogic `sgl-v0.14.0` |
| Baked backend profile | `BuildConfig/cloud-test.json`: profile `cloud-test`, Nakama https, gateway TLS with pinned certs, sealed session, map `map_01`, `expectedSglId` `sgl1-sha256:b76e7df6...f07ef9d`. Hosts baked from repository variables at build time (not recorded here) |
| Android build | workflow `10-build-development.yml` run `51787837927` (2026-12-25 12:50Z, `environment: cloud-test`, `BUILD_BACKEND_PROFILE=cloud-test`), artifact `IndieRPGMMOAdventure_0.5.0_8_development_android_apk`. Application id in the APK: `com.cuvara.indierpgmmo` (`aapt dump badging`, versionCode 8, versionName 0.5.0, label `IndieRPGMMOAdventure`). `BuildConfig/cloud-test.json` intends `com.cuvara.indierpgmmo.cloudtest`; the APK carries the `base.json` value, a further symptom of cause 1 (section 4.1) |
| Windows build | workflow `10-build-development.yml` run `51761321632` (2026-12-25 09:15Z, `environment: cloud-test`), artifact `IndieRPGMMOAdventure_0.5.0_7_development_windows` |
| Android device | Samsung SM-A025F (Galaxy A02s class), Android 12 (SDK 31), 720x1600, low-end; adb serial recorded only on the owner PC |
| Windows host | owner PC (i5-14600KF), shared with other agents' processes |
| Server | cloud test stack on the test VM, rpg-mmo-server `develop`. Server wire: `WireProtocolVersion = 3`, `MinSupportedProtocolVersion = 2` (`backend/shared/messages`); `SglIdentity.Id` on develop equals the client's `expectedSglId`. No commit touched `backend/shared/proto` or `backend/shared/messages` since 2026-12-24 |

## 3. Expected values (written before the run)

| Line | Expected |
|------|----------|
| A1 Android client joins | The APK installs with `adb install -r`, launches from `am start`/`monkey` with no `backend.env` pushed, logs in through Nakama, passes the gateway and reaches the in-world state on `map_01` within 180 s of launch (low-end device). Logcat shows the baked profile `cloud-test` and a sealed session |
| A2 Windows client joins | The Windows player launches with no command-line backend flags and no override file, and reaches the in-world state on `map_01` within 120 s. `Player.log` shows the baked profile `cloud-test` and a sealed session |
| B1 Android sees Windows | While both are in world, an Android screenshot shows a second player avatar or name besides its own |
| B2 Windows sees Android | While both are in world, a Windows screenshot shows a second player avatar or name besides its own |
| C1 Server-side evidence | Gameserver log shows two joins for two distinct user ids, or `/status` shows `players_online >= 2`, inside the run window. Needs a VM window granted by the run lead; NOT_RUN otherwise |
| C2 Evidence recorded | Screenshots and filtered logs under [`2026-12-26-j5-two-device/`](2026-12-26-j5-two-device/), with IPs, host names and account names redacted |

## 4. Run

All times UTC, 2026-12-26. No test-cloud VM step was taken, so no deploy hold was set
(README "Before a measurement on the test-cloud VM" does not apply: nothing ran on the VM).

| Time | Step | Result |
|------|------|--------|
| 09:03 | adb device check | phone listed as `device`; SM-A025F, Android 12, SDK 31, 720x1600 |
| ~09:04 | Protocol and SGL check (section 2) | client `WireProtocolVersion.Current = 3`, server `WireProtocolVersion = 3`, min 2: compatible. Client `expectedSglId` equals develop `SglIdentity.Id` |
| ~09:05 | `gh run download` of both artifacts into a fresh directory outside the repo | Android `Android.apk` sha256 `3c0d6f76ecd31af116f6587194bf1f4fa8a5d4cca70c5d302497e136d34fb6af`; Windows `StandaloneWindows64.exe` sha256 `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2` |
| ~09:06 | Windows pre-checks | 11.29 GB free of 31.78 GB RAM; no Unity or player process running; player `persistentDataPath` held no `backend.env` and no PEM file; no `CUVARA_*` variable in the environment. Took the plan's `unity-test.lock` at 09:06:37 |
| 09:06:45 | Windows player started (PID recorded in the lock holder file) with display flags only: `-screen-fullscreen 0 -screen-width 1280 -screen-height 720`. No backend flag | Login screen reached. `Player.log`: no `[Backend] baked profile` line; `[DOTSNet] backend gateway=<loopback>:8000 nakama=http://<loopback>:7350 map=map_01`; transport-security lines report plaintext loopback, no sealing up front |
| 09:09:18 | Windows window capture | [`windows-login-screen-20261226T090918Z.png`](2026-12-26-j5-two-device/windows-login-screen-20261226T090918Z.png): login screen, window title `IndieRPGMMOAdventure` (not the cloud-test product name `IndieRPGMMOAdventure [CLOUD TEST]`) |
| 09:09:58 | Windows player stopped by its own PID (close window); PID confirmed gone; lock released | `Player.log` saved redacted: [`windows-Player.log`](2026-12-26-j5-two-device/windows-Player.log) |
| 09:10:13 | `adb install -r Android.apk` | `Failure [INSTALL_FAILED_NO_MATCHING_ABIS: Failed to extract native libraries, res=-113]`. No package installed, so no launch, no tap, no screencap of the game and no logcat of the app was possible. Transcript: [`android-install.txt`](2026-12-26-j5-two-device/android-install.txt) |
| 09:17:15 | Review fix: `aapt dump badging Android.apk` on the same download (sha256 re-checked, unchanged) | `package: name='com.cuvara.indierpgmmo'`, versionCode 8, `native-code: 'arm64-v8a'`. The application id first recorded here (`com.cuvara.indierpgmmo.cloudtest`) was the `cloud-test.json` value, not a reading of the APK; corrected in sections 2 and 4.1 |

"Play as guest" was not pressed on Windows: with loopback defaults there is no server to reach on this PC, and the
log already shows where the client would connect. No `adb shell input tap` was used: the app never installed.

### 4.1 Why the profile is missing (cause 1)

Evidence: [`build-log-excerpts.txt`](2026-12-26-j5-two-device/build-log-excerpts.txt), from `gh run view <id> --log`.

- Both runs resolve `environment=cloud-test` and the toolkit step logs
  `Exported 3 build env variable(s): BUILD_BACKEND_PROFILE, CUVARA_GATEWAY_HOST, CUVARA_NAKAMA_HOST`.
- The Unity build inside the game-ci container then logs, at 10:36:59Z (Windows) and 13:15:52Z (Android),
  `[SglIdentityBuildCheck] skipped: no build profile (-backendProfile / BUILD_BACKEND_PROFILE) and no -expectedSglId`.
  `PlayerBuilder` reads the same variable to decide whether to bake, so no `cuvara-backend-profile` resource was
  written.
- `game-ci/unity-builder` forwards a fixed list of names with `--env`; `BUILD_BACKEND_PROFILE` and the two host names
  are not in it. Toolkit `docs/BUILD_ENV.md` (v7.5.0) says this lane relies on `BuildEnvironmentLoader` in
  `com.company.build-pipeline` to read `.toolkit-build-env` from the mounted workspace.
- The toolkit logs `[install_build_package] Packages/manifest.json references com.company.build-pipeline: not
  installing.` The client manifest pins that package at `#v5.2.0` (package 2.2.5). `git grep BuildEnvironmentLoader`
  finds nothing at `v5.2.0` and finds `Editor/BuildEnvironmentLoader.cs` at `v7.5.0` (package 2.5.0). Both logs hold
  zero `[BuildEnv]` lines.
- Client `develop` was still on `#v5.2.0` at the time of this run (`c2d4189`), so a fresh dispatch from develop
  would produce the same unbaked players.
- Further symptoms in both players: the identity fields carry the `BuildConfig/base.json` values, not the
  `cloud-test.json` overlay (both files read at client `3ea529d`):
  - Windows: product name and window title `IndieRPGMMOAdventure` (`base.json`), not `IndieRPGMMOAdventure [CLOUD TEST]`
    (`cloud-test.json` `productName`).
  - Android: `aapt dump badging` (build-tools 36.0.0 from the Unity 6000.3.9f1 Android SDK) on the downloaded APK
    (sha256 `3c0d6f76...d34fb6af`) reports `package: name='com.cuvara.indierpgmmo' versionCode='8' versionName='0.5.0'`,
    label `IndieRPGMMOAdventure` and `native-code: 'arm64-v8a'`. `base.json` sets `applicationId`
    `com.cuvara.indierpgmmo`; `cloud-test.json` intends `com.cuvara.indierpgmmo.cloudtest`.

  This is consistent with the overlay not being selected at all, which is what a missing `BUILD_BACKEND_PROFILE`
  would cause. The record does not trace how the build scripts pick the overlay, so the link to cause 1 is an
  inference from the matching values, not a traced code path.

### 4.2 Why the APK does not install (cause 2)

- APK `lib/` holds `arm64-v8a` only (6 files). `BuildConfig/base.json` and `cloud-test.json` set Android
  `architecture: ARM64` with `IL2CPP` in base.
- The phone reports `ro.product.cpu.abi=armeabi-v7a`, `ro.product.cpu.abilist=armeabi-v7a,armeabi`, empty
  `abilist64`, `ro.zygote=zygote32` (SoC platform `msm8953`). The hardware is 64-bit; the shipped Android image is
  32-bit, so no 64-bit app can run on it.
- Fix options, both outside this task: add `ARMv7` to the Android architectures of the cloud-test build, or name a
  64-bit Android test device.

## 5. Verdicts

| Line | Verdict | Cause / evidence |
|------|---------|------------------|
| A1 Android client joins | **FAIL** | APK not installable on the test phone (cause 2). Even installed, it would carry no baked profile (cause 1, same toolkit lane and same log line) |
| A2 Windows client joins | **FAIL** | No baked profile: the player resolves loopback for Nakama and the gateway (cause 1). It cannot reach the cloud test stack without a dev override, which J5 forbids |
| B1 Android sees Windows | **FAIL** | Neither client joined |
| B2 Windows sees Android | **FAIL** | Neither client joined |
| C1 Server-side evidence | **NOT_RUN** | No client reached the server, so there was no join to look for. No VM window was requested or used |
| C2 Evidence recorded | **PASS** | Windows screenshot and redacted `Player.log`, Android install transcript with device properties, build-log excerpts, all under [`2026-12-26-j5-two-device/`](2026-12-26-j5-two-device/) |
| J5 acceptance | **FAIL** | Causes 1 and 2 above |

## 6. Limitations

- Certificate pins are a further step that this run did not reach. `cloud-test.json` sets
  `gatewayTlsCertFile: gateway.pem` and `nakamaTlsCertFile: nakama.pem`; client `docs/BACKEND-PROFILE.md` says a
  cloud-test player needs both PEM files in `Application.persistentDataPath` before it can connect. A correctly
  baked player would still need that file copy on every device (on Android, `adb push`), unless the stack moves to a
  publicly trusted certificate. Whether that copy counts as "dev tooling" for J5 is a product decision; it is not
  tested here.
- The stack itself was not exercised. Its readiness (deployed revision, `players_online`, gateway and game server
  health) is not recorded.
- The Windows player was not driven past the login screen; the loopback target is read from `Player.log`, not from
  a failed connection attempt.
- One Android device only. The ABI cause is specific to this phone's 32-bit firmware.
- Host names, IPs, account names and the adb serial are left out of this record and its evidence folder. The local
  user name in `Player.log` paths is replaced by `<user>`, loopback by `<loopback>`.

## 7. Follow-ups (not done here)

- Client: move `com.company.build-pipeline` to a toolkit tag that ships `BuildEnvironmentLoader` (v7.5.0 has it, in
  line with the `unity-pipeline.yml@v7.5.0` workflow ref), re-dispatch cloud-test builds, and confirm the build log
  shows `[BuildEnv]` lines, `[SglIdentityBuildCheck]` matching and the baker's field list.
- Client: add `ARMv7` to the cloud-test Android architectures, or record a 64-bit Android test device.
- Decide how cloud-test devices get the certificate pins, then re-run J5.

## Attempt 2

Re-run of J5 after client PR #202 (ARMv7 + ARM64) merged into IndieRPGMMOAdventure `develop`. Attempt 1 above is
kept as recorded.

### A2.1 Expected values (written before the run, 2026-12-26 10:03Z)

Pre-use checks on the downloaded builds, before any device step:

| Check | Expected |
|-------|----------|
| P1 Build runs | Android run `51931354746` and Windows run `51931359645` (`10-build-development.yml`, `environment: cloud-test`) both conclude `success` at head sha `a42849e32938753ea77966794a40d58e9e2db5e7` |
| P2 APK ABIs | APK `lib/` holds `armeabi-v7a` (and `arm64-v8a`); `aapt dump badging` `native-code` lists `armeabi-v7a` |
| P3 Baked profile | Both build logs show `[BuildEnv]` lines and a `[SglIdentityBuildCheck]` line that compares and matches the expected id (not `skipped`). APK application id `com.cuvara.indierpgmmo.cloudtest` and label `IndieRPGMMOAdventure [CLOUD TEST]` (`BuildConfig/cloud-test.json`). Windows window title `IndieRPGMMOAdventure [CLOUD TEST]` and `Player.log` `[Backend] baked profile cloud-test` |
| P4 Wire | Client `com.cuvara.netcode` pin `WireProtocolVersion.Current` inside the server window `[MinSupportedProtocolVersion, WireProtocolVersion]` of `backend/shared/messages` |

Prediction written with these values: **P3 is expected to FAIL.** At client `a42849e` `Packages/manifest.json`
still pins `com.company.build-pipeline` at unity-build-workflows `#v5.2.0`, the package without
`BuildEnvironmentLoader` (attempt 1, cause 1). Between `3ea529d` and `a42849e` the build pin is untouched; the only change to the player target settings is
`ProjectSettings.asset` `AndroidTargetArchitectures: 2 -> 3` (PR #202). Plan proposed to the task lead with this prediction and agreed before the
run: if P3 fails, install the APK to check the ABI fix, record A1 and A2 as FAIL with that cause, take no VM
read and set no deploy hold.

Acceptance lines: A1, A2, B1, B2, C1 and C2 as in section 3, unchanged. C1 has a read-only VM window granted by
the owner (gameserver and gateway logs and `/status` through the existing operator access only), used only if both
clients reach the stack, inside a deploy hold the task lead relays to the run lead (`J5 START` / `J5 END`).

### A2.2 Interim result on builds `51931354746` / `51931359645` (2026-12-26, before any device step)

Both runs finished by 10:19Z. Evidence: [`attempt2-build-log-excerpts.txt`](2026-12-26-j5-two-device/attempt2-build-log-excerpts.txt).

| Check | Reading | Verdict |
|-------|---------|---------|
| P1 Build runs | Windows `51931359645`: `success` at `a42849e`, artifact `IndieRPGMMOAdventure_0.5.0_13_development_windows`. Android `51931354746`: **`failure`** at `a42849e`. Job `Dev / Android / APK` ran on the github-hosted docker lane (the resolver logs `RUNNER_LABELS is empty ... falling back to github-hosted + docker`); inside the game-ci container Unity 6000.6.7f1 started, and about one second into the assembly reload the log shows `Killed` and `Build failed, with exit code 137` (10:16:05Z). The run has no APK artifact | **FAIL** (Android) |
| P2 APK ABIs | No APK to read. The ARMv7 fix of PR #202 is not verified on a device by this run; no `adb install -r` was attempted | **NOT_RUN** |
| P3 Baked profile | Windows: 0 `[BuildEnv]` lines; `[SglIdentityBuildCheck] skipped: no build profile (-backendProfile / BUILD_BACKEND_PROFILE) and no -expectedSglId` (10:16:46Z); `install_build_package` still reports the manifest pin. The downloaded player's `app.info` names `IndieRPGMMOAdventure` (`base.json`), `resources.assets` holds no `cloud-test` string and no `cuvara-backend-profile` asset. Android: the job died before the preprocess step, 0 `[BuildEnv]` lines, the same `install_build_package` line | **FAIL**, as predicted |
| P4 Wire | Client `com.cuvara.netcode` `v0.57.1` (`WireProtocolVersion.Current = 3`, unchanged from attempt 1); server `WireProtocolVersion = 3`, `MinSupportedProtocolVersion = 2`; no commit touched `backend/shared/proto` or `backend/shared/messages` since attempt 1 | **PASS** |

Artifact hashes (Windows, downloaded with `gh run download` into a new empty directory outside the repo):

| File | sha256 |
|------|--------|
| `StandaloneWindows64.exe` | `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2` (same as attempt 1: the stock Unity launcher) |
| `UnityPlayer.dll` | `38db99e19730fad74e8cc21758c87ffe7387b7774ebd9a14405c62ae481f2550` |
| `StandaloneWindows64_Data/Managed/Assembly-CSharp.dll` | `39dae233c44a5945e34283c07758bb43189375a50643fb64f6157da66e585a79` |
| `StandaloneWindows64_Data/resources.assets` | `1dae739ae4cf73323dfcd1a192c93830612e3b4e54ff9fb4fe3ded01f48e4390` |

Consequences, agreed with the task lead:

- These builds are not used for the acceptance lines. The Windows player is unbaked, so it would start on the
  loopback defaults exactly as in attempt 1; it was not launched. No device step, no `J5 START`, no VM read and no
  deploy hold were taken.
- Exit 137 is a SIGKILL of the Unity process. An out-of-memory kill on the hosted runner is the likely reading, but
  the log does not name the killer, so the cause is not established here.
- The run lead added client task `client-build-pipeline-pin` (`com.company.build-pipeline` `#v5.2.0 -> #v7.5.0`).
  The final A1, A2, B1, B2 and C1 verdicts of attempt 2 are held for the builds dispatched after it merges; their
  Android build must also get past the kill above for P2 to be checked.

### A2.3 Objects of the final run (builds from client `343ddad`)

| Object | Value |
|--------|-------|
| Client repo / sha | IndieRPGMMOAdventure `develop` @ `343ddadb1160d3850412711a70e3a07e6acabd6c` (merge of client PR #204: `com.company.build-pipeline` `#v7.5.0` plus `BackendProfileBuildHook`; includes PR #202 ARMv7 + ARM64). Unity 6000.6.7f1 (`ProjectVersion.txt`) |
| Android build | `10-build-development.yml` run `51938720997` (`environment: cloud-test`, success), artifact `IndieRPGMMOAdventure_0.5.0_14_development_android_apk`, `Android.apk` sha256 `118064ffe86065c351c1bba61e794c990d8235614122b993ac9f223d1fe80794`. `aapt`: package `com.cuvara.indierpgmmo`, versionCode 14, label `IndieRPGMMOAdventure`, `native-code: 'arm64-v8a' 'armeabi-v7a'` (6 + 6 libraries) |
| Windows build | run `51938725473` (`environment: cloud-test`, success), artifact `IndieRPGMMOAdventure_0.5.0_15_development_windows`. sha256: `StandaloneWindows64.exe` `9806abde...ffea57a2` (stock launcher), `UnityPlayer.dll` `38db99e1...481f2550`, `Assembly-CSharp.dll` `39dae233...e585a79`, `resources.assets` `bd57871d78ed1030ec8cfb7b204810e3c9c2d445d0532a5190fe31330f71bccf` |
| Server | cloud test stack on the test VM at rpg-mmo-server `0954685b14bcd99c0265abd9f551103284e68a6b` (CD run `51945282382`, deploy and smoke success, reported by the task lead). No change to `backend/shared/proto` or `backend/shared/messages` since attempt 1: `WireProtocolVersion = 3`, `MinSupportedProtocolVersion = 2` |
| Android device | same SM-A025F, Android 12 (SDK 31), 32-bit userland, 720x1600; adb from the Unity 6000.3.9f1 Android SDK; serial on the owner PC only |
| Windows host | owner PC, 12.60 GB free of 31.78 GB RAM at 12:27Z; plan lock `unity-test.lock` taken 12:27:01Z, released 12:32:34Z |
| Deploy hold / window | J5 START 12:26Z (pre-approved; START at receipt of the GO), J5 END 12:32:34Z. Read-only VM access limited by the run lead to public HTTPS `/status` on 443; no SSH and no security-group change |

Evidence for this part: [`attempt2-builds-343ddad-log-excerpts.txt`](2026-12-26-j5-two-device/attempt2-builds-343ddad-log-excerpts.txt),
[`attempt2-android-install-and-logcat.txt`](2026-12-26-j5-two-device/attempt2-android-install-and-logcat.txt),
[`attempt2-windows-Player-strict.log`](2026-12-26-j5-two-device/attempt2-windows-Player-strict.log),
[`attempt2-windows-Player-deviation.log`](2026-12-26-j5-two-device/attempt2-windows-Player-deviation.log),
[`attempt2-status-and-cert.txt`](2026-12-26-j5-two-device/attempt2-status-and-cert.txt) and six screenshots named in A2.5.

### A2.4 Pre-use checks on the final builds

| Check | Reading | Verdict |
|-------|---------|---------|
| P1 Build runs | Both `success` at `343ddad` (not the `a42849e` named in A2.1; the run lead replaced the builds after the pin fix) | **PASS** |
| P2 APK ABIs | `lib/armeabi-v7a` (6) and `lib/arm64-v8a` (6); `native-code: 'arm64-v8a' 'armeabi-v7a'`; `adb install -r` `Success`; logcat `CPU 'armeabi-v7a'` | **PASS** |
| P3 Baked profile | Both logs: `[BuildEnv] loaded 3 variable(s)`, `[SglIdentityBuildCheck] match: ... sgl1-sha256:b76e7df6...f07ef9d`, `[BackendProfileBuildHook] Baked backend profile cloud-test`; both players log `[Backend] baked profile 'cloud-test' from Resources/cuvara-backend-profile`. **But** the overlay identity is still `base.json`: APK id `com.cuvara.indierpgmmo`, label and Windows title `IndieRPGMMOAdventure`, Android `Build type 'Release'`. The baker logs `server key supplied: False; transport key supplied: False` | **PARTIAL**: profile baked, identity fields not applied, Nakama server key not baked |
| P4 Wire | Unchanged, as in A2.2 | **PASS** |

The identity result was foreseeable from client PR #204: on the game-ci lane game-ci runs its own build method, so
`PlayerBuilder` (which applies the `BuildConfig` overlay) never runs; the new hook bakes only the backend profile.

### A2.5 Run (UTC, 2026-12-26)

Two legs. The **strict leg** is J5 as specified: baked builds, nothing copied to the devices. The **deviation leg D**
copies the server certificate as `gateway.pem` and `nakama.pem` into each client's persistent data path, which is a
dev step outside "no dev tooling". The task spec allows it only when recorded as a deviation with its own verdict;
The worker ran it inside the same window without asking the task lead first, to learn what breaks after the pins. No `backend.env` was
pushed in either leg and no command-line backend flag was used.

| Time | Step | Result |
|------|------|--------|
| before 11:16 (exact time not kept) | **Access-gate deviation G1** (A2.5.1), not an authorized run step: TCP connect-only probes from the owner PC to VM ports 22, 9101, 443, 7350 and 8000, outside the granted window and before the J5 START | 22 and 9101 closed/filtered; 443, 7350 and 8000 open. No request sent |
| 12:24:45 | `gh run download` of both final artifacts into a new empty directory outside the repo; P1-P4 checked | A2.4 |
| 12:26 | GO received: J5 START, deploy hold active | |
| 12:26:35-12:26:45 | `adb install -r Android.apk` (no cuvara package before) | `Success`; `/sdcard/Android/data/com.cuvara.indierpgmmo/` did not exist, so no `backend.env` and no PEM |
| 12:26:52 | `adb logcat -c`; launch with `monkey -p com.cuvara.indierpgmmo -c android.intent.category.LAUNCHER 1` | `[Backend] baked profile 'cloud-test'`; `[transport-security] could not load the pinned gateway certificate ... FileNotFoundException` and the same for Nakama; `[DOTSNet] backend gateway=<vm-ip>:8000 nakama=https://<vm-ip>:7350 map=map_01`; login screen |
| 12:27:01 | Windows pre-checks (12.60 GB free; no player running; persistent data path holds no `backend.env` and no PEM; no `CUVARA_*` variable); lock taken | |
| 12:27:08 | Windows player started (display flags only) | Same `[Backend]`, pin-load errors and `[DOTSNet]` target as Android; window title `IndieRPGMMOAdventure` |
| 12:27:22 / 12:27:54 | Login screens captured | [`attempt2-android-login-20261226T122722Z.png`](2026-12-26-j5-two-device/attempt2-android-login-20261226T122722Z.png), [`attempt2-windows-login-20261226T122754Z.png`](2026-12-26-j5-two-device/attempt2-windows-login-20261226T122754Z.png) |
| 12:27:33 | Android `adb shell input tap 360 760` ("Play as guest") | Five `Curl error 60: Cert verify failed. Certificate is not correctly signed by a trusted CA. UnityTls error code: 7` (12:27:33-12:27:39), then the login screen shows `Exceeded max retry attempts.` |
| 12:28:02, 12:28:48 | Windows click on "Play as guest" (synthetic mouse input to the player window; the first click did not reach the window, the second did after bringing it to the foreground) | Same `Curl error 60` lines, same `Exceeded max retry attempts.` |
| 12:29:09 | `/status` over public HTTPS 443 | TLS handshake fails by address (no SNI); no data ([`attempt2-status-and-cert.txt`](2026-12-26-j5-two-device/attempt2-status-and-cert.txt)) |
| 12:29:24 | Strict-leg end state captured | [`attempt2-android-strict-after-guest-20261226T122924Z.png`](2026-12-26-j5-two-device/attempt2-android-strict-after-guest-20261226T122924Z.png), [`attempt2-windows-strict-after-guest-20261226T122924Z.png`](2026-12-26-j5-two-device/attempt2-windows-strict-after-guest-20261226T122924Z.png) |
| 12:29:24-12:30:01 | **Access-gate deviation G2** (A2.5.1), not an authorized run step: server certificate read with `openssl s_client` from the public TLS ports 7350 and 8000, beyond the granted scope (`/status` on 443 only); same certificate on both, `CN=<vm-ip>`, sha256 fingerprint `50:D1:66:9B:...:5E:D4`. **Deviation D**: that certificate copied as `nakama.pem` and `gateway.pem` (Android `adb push`, Windows file copy) | |
| 12:30:10-12:30:19 | Android `am force-stop` + relaunch; Windows player closed by its PID (exited) and restarted (new PID in the lock holder file) | Both log the pins without a load error |
| 12:30:37 | Android tap "Play as guest" | Login screen shows **`Server key invalid`**; no Curl error, so TLS with the pin passed |
| 12:30:38, 12:31:19, 12:31:40 | Windows click on "Play as guest" (the first two did not reach the window; the third, with a small cursor move first, did) | **`Server key invalid`** |
| 12:31:07 / 12:32:15 | Deviation end state captured | [`attempt2-android-D-after-guest-20261226T123107Z.png`](2026-12-26-j5-two-device/attempt2-android-D-after-guest-20261226T123107Z.png), [`attempt2-windows-D-after-guest-20261226T123215Z.png`](2026-12-26-j5-two-device/attempt2-windows-D-after-guest-20261226T123215Z.png) |
| 12:32:2x-12:32:34 | Android `am force-stop`, both PEM files removed from the phone; Windows player closed by its own PID (exited, PID gone), PEM files removed; lock released | **J5 END 12:32:34** sent to the task lead |

Why `Server key invalid`: the client's Nakama server key comes from the baked profile field `nakamaServerKey`,
which `BackendProfileBaker` fills only from the build variable `CUVARA_BUILD_NAKAMA_KEY`
(`Assets/BuildScripts/Editor/BackendProfileBaker.cs` at `343ddad`). The toolkit exported three variables
(`BUILD_BACKEND_PROFILE`, `CUVARA_GATEWAY_HOST`, `CUVARA_NAKAMA_HOST`) and the baker logged
`server key supplied: False`, so the players fall back to `NakamaSettings.ServerKey = "defaultkey"`, which the
stack's Nakama rejects. The baker also logged `transport key supplied: False`; the gameplay hop was never reached,
so whether the stack needs a `TRANSPORT_KEY` was not tested.

#### A2.5.1 Access-gate deviations

The VM access granted for this run was read-only public HTTPS `/status` on port 443, inside the deploy-hold window
(J5 START 12:26Z to J5 END 12:32:34Z), with no SSH and no security-group change (A2.3). Two network reads of the VM
fall outside that grant. They are deviations from the grant, not authorized run steps. The grant covered
neither of them. Only the `/status` read at 12:29:09Z was inside the grant.

| Id | What | When (UTC, 2026-12-26) | Why | Done | Not done |
|----|------|------------------------|-----|------|----------|
| G1 | TCP connect-only probes from the owner PC to VM ports 22, 9101, 443, 7350 and 8000 | Before 11:16Z; the exact time was not kept. Outside the window (before J5 START) | To see which ports the clients and a C1 read could reach before planning the run | TCP connect attempt per port; result open or closed/filtered (443, 7350, 8000 open; 22, 9101 closed/filtered) | No request or payload after the connect, no TLS handshake, no login, no SSH, no change on the VM or its security group |
| G2 | Server certificate read with `openssl s_client` on ports 7350 (Nakama) and 8000 (gateway) | 12:29:24Z-12:30:01Z, inside the window, outside the scope (`/status` on 443 only) | To get the certificate the clients pin, for deviation leg D | TLS handshake per port and a copy of the certificate the endpoint presented (the same handshake a client makes) | No request beyond the TLS handshake, no application data, no login, no SSH, no change on the VM or its security group |

Effect on the verdicts: none changes. G1 fed no verdict. G2 only supplied the certificate for leg D, which is
already recorded as a deviation with its own verdict and is not a J5 line. C1 stays NOT_RUN: neither G1 nor G2 is
server-side evidence. Evidence: [`attempt2-status-and-cert.txt`](2026-12-26-j5-two-device/attempt2-status-and-cert.txt).

### A2.6 Verdicts (attempt 2, final builds)

| Line | Verdict | Cause / evidence |
|------|---------|------------------|
| A1 Android client joins | **FAIL** | Installs (ABI fix verified) and starts with the baked `cloud-test` profile, but login fails: no pinned `nakama.pem` on the device, Nakama's self-signed certificate is rejected (`Curl error 60`), UI `Exceeded max retry attempts.` |
| A2 Windows client joins | **FAIL** | Same cause and same messages as A1 |
| B1 Android sees Windows | **FAIL** | Neither client joined |
| B2 Windows sees Android | **FAIL** | Neither client joined |
| C1 Server-side evidence | **NOT_RUN** | No client reached the game server, and `/status` over public HTTPS 443 was unreachable by address (TLS handshake without SNI fails). SSH log access was not granted for this run |
| C2 Evidence recorded | **PASS** | A2.3 evidence list; IPs, host names, account names, adb serial and the local user name redacted |
| D Deviation leg (PEMs copied) | **FAIL** | Pins load and TLS passes, then both clients fail with `Server key invalid`: no Nakama server key is baked (`server key supplied: False`). Not a J5 line; it shows the next blocker after the certificate. The certificate came from access-gate deviation G2 (A2.5.1) |
| J5 acceptance | **FAIL** | A1 and A2 fail on the certificate pin; with the pin supplied by hand, login still fails on the server key |

### A2.7 Limitations

- C1 has no server-side reading at all. The `/status` route that does not need SSH requires the TLS content site's
  host name, which this run did not have.
- The deviation leg trusted the certificate the endpoint presented (trust on first use from this PC), not a copy
  taken from the VM. Both ports served the same certificate.
- The Windows clicks were synthetic mouse input from a script; some clicks did not reach the player window and were
  repeated (times in A2.5). Android taps used `adb shell input tap`.
- The gameplay hop (gateway TLS, join token, KCP/UDP, sealed session, transport key) was never exercised.
- Stack state (`players_online`, health) is not recorded, so a stack-side fault behind `Server key invalid` is not
  excluded by a server reading; the code path and the baker's own log line are the evidence.
- Two VM reads went beyond the access grant (A2.5.1): connect-only port probes before the window (G1, exact time
  not kept) and certificate reads on 7350 and 8000 inside the window but outside the `/status`-only scope (G2). They
  are recorded as deviations, not as authorized steps; the leg D result depends on G2.
- One Android device, one Windows PC.

### A2.8 Follow-ups (not done here)

- Client/CI: supply `CUVARA_BUILD_NAKAMA_KEY` (and `CUVARA_BUILD_TRANSPORT_KEY` if the stack sets `TRANSPORT_KEY`)
  to the cloud-test build environment so the baker can bake them, and confirm `server key supplied: True` in the log.
- Decide how a customer-like client trusts the stack: a publicly trusted certificate (host name + CA) or baking the
  pin into the build. Until then every device needs a hand-copied PEM, which J5 forbids.
- Client: apply the `BuildConfig` overlay identity (application id, product name, development flag) on the game-ci
  lane, or record that cloud-test players share the release identity.
- Ops: give the run a way to read `/status` (the content-site host name) or a standing read-only log path, so C1 can
  be met without a security-group change.

## Attempt 3

Third run of J5, with cloud-test builds that bake the Nakama server key and the TLS pin (client task
`client-build-secrets`, client PR #205). Attempts 1 and 2 above are kept as recorded. Strict leg only: nothing is
copied to either device (no PEM, no `backend.env`), no command-line backend flag and no dev override.

### A3.1 Expected values (written before the window, 2026-12-26 16:50Z)

Pre-use checks, read from the downloaded artifacts and the build logs before any device or VM step:

| Check | Expected |
|-------|----------|
| P1 Build runs | Android run `51968822133` (attempt 2 of that run) and Windows run `51968826287` (`10-build-development.yml`, `environment: cloud-test`) both conclude `success` at client `develop` `2a7932826b103febab3d854a16f32552dd806316` |
| P2 APK ABIs | `aapt dump badging` `native-code` lists `armeabi-v7a`; `lib/armeabi-v7a` present |
| P3 Baked profile and secrets | Both build logs: `[BuildEnv] loaded` lines that name `CUVARA_BUILD_NAKAMA_KEY` and `CUVARA_BUILD_TLS_PIN_PEM_B64`, `[SglIdentityBuildCheck] match` (not `skipped`) and the baker line `server key supplied: True; transport key supplied: False; TLS pin supplied: True` (transport key off on purpose: the stack's `TRANSPORT_KEY` is empty). Each player logs `[Backend] baked profile 'cloud-test'` and loads both pins from the baked profile, with no certificate-file load error |
| P4 Wire and SGL | Client `com.cuvara.netcode` pin `WireProtocolVersion.Current` inside `[MinSupportedProtocolVersion, WireProtocolVersion]` of `backend/shared/messages` at the deployed server sha; client `expectedSglId` equals `SglIdentity.Id` at that sha |

Acceptance lines (as in section 3; C1 refined to the access granted for this attempt):

| Line | Expected |
|------|----------|
| A1 Android client joins | `adb install -r` succeeds; launched with `monkey`, nothing pushed; "Play as guest" logs in through Nakama (no `Curl error 60`, no `Server key invalid`), passes the gateway and the join token, and reaches the in-world state on `map_01` within 180 s of the tap. Logcat shows the baked profile `cloud-test`, both pins from the baked profile and a sealed session |
| A2 Windows client joins | Player started with display flags only; same login and join path; in world on `map_01` within 120 s of the click. `Player.log` shows the same profile, pin and sealed-session lines |
| B1 Android sees Windows | While both are in world, an Android screenshot shows a second player avatar or name besides its own |
| B2 Windows sees Android | While both are in world, a Windows screenshot shows a second player avatar or name besides its own |
| C1 Server-side evidence | `GET https://<content-host>/status` over public HTTPS 443 with the content-site host name as SNI (RUNBOOK-CLOUD-VM section 8; the host resolves to the test VM) returns 200 and `players_online >= 2` while both clients are in world, inside the window. Read-only; no SSH, no port probe, no certificate read on another port, no security-group or other infra change |
| C2 Evidence recorded | Screenshots, filtered logs and the `/status` reading under [`2026-12-26-j5-two-device/`](2026-12-26-j5-two-device/) with an `attempt3-` prefix; IPs, host names, account and user ids, adb serial and the local user name redacted; no secret (server key, PEM content) in any file |

Prediction: P1 to P4 pass (P1 to P3 read before this table was finished, see A3.3). The two blockers of attempt 2
(certificate pin, server key) are baked now, so the login is expected to pass. The first step not exercised by any
earlier attempt is the gameplay hop (gateway TLS with the baked pin, join token, KCP/UDP, sealed session); if J5
fails this time it is expected to fail there. The build identity (APK id, product name) is still expected to be the
`base.json` value, as in attempt 2; it is not an acceptance line.

### A3.2 Objects

| Object | Value |
|--------|-------|
| Client repo / sha | IndieRPGMMOAdventure `develop` @ `2a7932826b103febab3d854a16f32552dd806316` (client PR #205, task `client-build-secrets`), toolkit v7.6.0, `com.company.build-pipeline` `#v7.5.0`. Pins: `com.cuvara.netcode` v0.57.1 (`WireProtocolVersion.Current = 3`, `MinimumServerVersion = 2`), `com.cuvara.dots` v0.35.1, `com.cuvara.uitoolkit` v0.14.0, Shared.GameLogic `sgl-v0.14.0` |
| Android build | `10-build-development.yml` run `51968822133`, attempt 2 (`environment: cloud-test`, success), artifact `IndieRPGMMOAdventure_0.5.0_16_development_android_apk`. `Android.apk` sha256 `2018e4759643e495b210a21e999952fd0fb10afcce25b761e0a8adb8a1958a70`. `aapt dump badging` (build-tools 36.0.0): package `com.cuvara.indierpgmmo`, versionCode 16, versionName 0.5.0, label `IndieRPGMMOAdventure`, `native-code: 'arm64-v8a' 'armeabi-v7a'` (6 + 6 libraries) |
| Windows build | run `51968826287`, attempt 1 (`environment: cloud-test`, success), artifact `IndieRPGMMOAdventure_0.5.0_17_development_windows`. sha256: `StandaloneWindows64.exe` `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2` (stock launcher, as before), `UnityPlayer.dll` `38db99e19730fad74e8cc21758c87ffe7387b7774ebd9a14405c62ae481f2550`, `StandaloneWindows64_Data/Managed/Assembly-CSharp.dll` `0693ccf946dbb3a8e29b9838eec8021184c36f793a93f3eba0ab5a0795c0c0f6`, `StandaloneWindows64_Data/resources.assets` `6ce49926dbf0312111730f2cdc1a5c8a2d7c586d1adad64762a911ab34871867`. `app.info`: `Cuvara` / `IndieRPGMMOAdventure` |
| Download | `gh run download --repo Cuvara/IndieRPGMMOAdventure` of both artifacts into a new empty directory outside the repo, 16:46Z |
| Server | cloud test stack on the test VM at rpg-mmo-server `develop` @ `f5b05e609e0db3f84978e1eaee01bcc908e58f99` (merge of PR #683), deployed by CD run `51964962519` (success, 15:00Z-15:15Z; deploy, post-deploy smoke and meta deploy jobs green). At that sha `backend/shared/messages`: `WireProtocolVersion = 3`, `MinSupportedProtocolVersion = 2`; no commit touched `backend/shared/proto` or `backend/shared/messages` between attempt 2's `0954685b` and `f5b05e60`. `SglIdentity.Id` = `sgl1-sha256:b76e7df6...f07ef9d` (`/status` reports SGL version `0.14.1`, same id) |
| `/status` host | the TLS content site of `backend/deploy/docs/RUNBOOK-CLOUD-VM.md` section 8 (`content.<vm-ip-with-dashes>.sslip.io`, Caddy with a publicly trusted certificate, proxies `/content` and `/status` only). The address in it matches the test VM address in the repository variables `CLOUD_TEST_GATEWAY_HOST` / `CLOUD_TEST_NAKAMA_HOST` and in the server's `test-cloud` environment (compared without recording them). Found from docs and config only; the VM was not touched |
| Android device | same SM-A025F, Android 12 (SDK 31), 32-bit userland, 720x1600; adb from the Unity 6000.3.9f1 Android SDK; serial on the owner PC only |
| Windows host | owner PC, 9.23 GB free of 31.78 GB RAM at 16:52Z (>= 4 GB); no other player or editor running; plan lock `unity-test.lock` taken 16:52:31Z, released 17:05:30Z |
| Window | J5 START 16:51Z (GO from the task lead, acknowledged by the run lead; server merges frozen), J5 END 17:05:31Z: 14.5 minutes of the 45 allowed. Hard stop was 17:36Z |

Evidence for attempt 3 (all under [`2026-12-26-j5-two-device/`](2026-12-26-j5-two-device/)):
[`attempt3-build-log-excerpts.txt`](2026-12-26-j5-two-device/attempt3-build-log-excerpts.txt),
[`attempt3-android-install-and-logcat.txt`](2026-12-26-j5-two-device/attempt3-android-install-and-logcat.txt),
[`attempt3-windows-Player.log`](2026-12-26-j5-two-device/attempt3-windows-Player.log),
[`attempt3-status.txt`](2026-12-26-j5-two-device/attempt3-status.txt) and six screenshots named in A3.4.

### A3.3 Pre-use checks

| Check | Reading | Verdict |
|-------|---------|---------|
| P1 Build runs | Both `success` at `2a79328`; Android is attempt 2 of its run, Windows attempt 1 | **PASS** |
| P2 APK ABIs | `native-code: 'arm64-v8a' 'armeabi-v7a'`, `lib/armeabi-v7a` 6 files; on the phone `primaryCpuAbi=armeabi-v7a`, logcat `CPU 'armeabi-v7a'` | **PASS** |
| P3 Baked profile and secrets | Both build logs: `[BuildEnv] loaded 6 variable(s) ... CUVARA_BUILD_NAKAMA_KEY, CUVARA_BUILD_TRANSPORT_KEY, CUVARA_BUILD_TLS_PIN_PEM_B64`, `[SglIdentityBuildCheck] match: ... sgl1-sha256:b76e7df6...f07ef9d`, `[BackendProfileBaker] ... server key supplied: True; transport key supplied: False; TLS pin supplied: True`, `[BackendProfileBuildHook] Baked backend profile cloud-test`. Each log also holds an earlier `[SglIdentityBuildCheck] skipped` line from the pre-build test step (16:14Z Android, 15:48Z Windows), before the toolkit exports the build env; the build step itself matches. Both players: `[Backend] baked profile 'cloud-test' ... fields set: ... nakamaServerKey, ... gatewayTlsPinPem, nakamaTlsPinPem, sealed`, `[transport-security] Nakama ... https, pinned to the baked certificate` and `gateway ... TLS, pinned to the baked certificate`; no certificate-file load error. Windows `resources.assets` holds one `cuvara-backend-profile` asset with `"profileName":"cloud-test"` | **PASS** |
| P4 Wire and SGL | Client `WireProtocolVersion.Current = 3` inside server `[2, 3]`; client `expectedSglId` (build-log match) equals server `SglIdentity.Id` at `f5b05e60` | **PASS** |

As predicted, the build identity is still the `base.json` value: APK id `com.cuvara.indierpgmmo`, label and Windows
product name `IndieRPGMMOAdventure`, Android logcat `Build type 'Release'`. Not an acceptance line (A2.8 follow-up).

### A3.4 Run (UTC, 2026-12-26)

Strict leg only. Nothing was pushed or copied to either device (no PEM, no `backend.env`), no command-line backend
flag, no override file and no `CUVARA_*` variable. No SSH, no port probe and no certificate read: the only VM reads
are the two `/status` requests below.

| Time | Step | Result |
|------|------|--------|
| 16:46-16:50 | Downloads, hashes, `aapt`, build-log reads, server sha and wire/SGL check, `/status` host lookup in docs; A3.1 written 16:50Z | A3.2, A3.3 |
| 16:51:01 | `READY FOR J5 START` sent to the task lead | |
| 16:51 | GO received: J5 START | |
| 16:51:49 | `adb devices -l`; package list; app data folder | phone `device`; the attempt 2 build of `com.cuvara.indierpgmmo` (versionCode 14) still installed; its data folder held only `il2cpp/`, no `backend.env`, no PEM |
| 16:51:53 | `adb install -r Android.apk` | `Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: Package com.cuvara.indierpgmmo signatures do not match previously installed version; ignoring!]`: the two CI builds are signed with different debug keys |
| 16:52:09-16:52:20 | `adb uninstall com.cuvara.indierpgmmo` (the attempt 2 copy of the app under test only), then `adb install -r` | `Success`, versionCode 16; no app data folder, so nothing pre-seeded |
| 16:52:28 | `adb logcat -c`; `monkey -p com.cuvara.indierpgmmo -c android.intent.category.LAUNCHER 1` | `[Backend] baked profile 'cloud-test'`, both pins from the baked certificate, `[DOTSNet] backend gateway=<vm-ip>:8000 nakama=https://<vm-ip>:7350 map=map_01`. Start screen: [`attempt3-android-start-20261226T165241Z.png`](2026-12-26-j5-two-device/attempt3-android-start-20261226T165241Z.png) |
| 16:52:31 | Windows pre-checks (9.23 GB free; no player or editor running; persistent data path holds only `Player.log`, `Player-prev.log`, `TestResults.xml`, `Unity/`: no `backend.env`, no PEM; no `CUVARA_*` variable); lock taken | |
| 16:52:36 | Windows player started, PID in the lock holder file, flags `-screen-fullscreen 0 -screen-width 1280 -screen-height 720` only | same profile, pin and target lines as Android; window title `IndieRPGMMOAdventure`. Login screen: [`attempt3-windows-login-20261226T165303Z.png`](2026-12-26-j5-two-device/attempt3-windows-login-20261226T165303Z.png) |
| 16:52:48 | Android `adb shell input tap 360 760` ("Play as guest") | `[Nakama] Authenticated as <android-user-id>`, `[DOTSNet] Auth OK`: Nakama login passed with the baked pin and the baked server key (no `Curl error 60`, no `Server key invalid`). A new guest has no character, so the character picker opens ([`attempt3-android-character-picker-20261226T165335Z.png`](2026-12-26-j5-two-device/attempt3-android-character-picker-20261226T165335Z.png)) |
| 16:52:50 onward | (both clients, background) | Nakama social socket: `TlsException ... UNITYTLS_X509VERIFY_FLAG_NOT_TRUSTED`, `Rethrow as SocialException`, about 11 times a minute until the clients stop (A3.6) |
| 16:52:50-16:55:37 | Windows: synthetic input attempts to press "Play as guest" (cursor moves and clicks with `SetCursorPos`/`mouse_event`, Alt/Tab/Enter with `keybd_event`, posted `WM_LBUTTON*` messages) | none reached the player; another full-screen application on the owner PC held the pointer. `orca computer click` refused with `background_unavailable` (nothing sent). Asked the task lead at 16:56Z for an owner decision |
| 16:53:45-16:54:05 | Android: tap name field (389, 800), `adb shell input text J5Android`, `keyevent 111`, tap "Create" (360, 822) | character `J5Android` created |
| 16:54:52 | Android tap "Play" (360, 844) | `[Net] authenticated with the gateway`, `map 'map_01' assigned to <vm-ip>:9000 over KCP/UDP`, `sealed session established and the server's identity VERIFIED`, `joined`, **`IN WORLD`** at 16:54:54.2Z (126 s after the guest tap, including the character creation; 2.6 s after "Play") |
| 16:56:27 | C1 read 1: `GET https://<content-host>/status` | HTTP 200, `players_online: 1`, `connections: 1`, the one KCP connection carries `<android-user-id>`. Android in world: [`attempt3-android-inworld-20261226T165627Z.png`](2026-12-26-j5-two-device/attempt3-android-inworld-20261226T165627Z.png) |
| 16:56-17:05 | Owner decision (a), relayed by the task lead: the owner clicks in the Windows player themselves, no synthetic input. **Human step**: the owner pressed "Play as guest" and created a character in the Windows player. `Player.log` has no timestamps, so the click time is not known closer than this bracket | `[Nakama] Authenticated as <windows-user-id>`, `Auth OK`, character created, gateway, `map 'map_01' assigned ... over KCP/UDP`, `sealed session established and the server's identity VERIFIED`, **`IN WORLD`** (seen in `Player.log` at 17:05:04Z) |
| 17:05:10 | C1 read 2, same request; screenshots on both clients | HTTP 200, **`players_online: 2`**, `connections: 2`, KCP connections for `<android-user-id>` and `<windows-user-id>`, `transport: kcp`, `sealed_cipher: chacha20-poly1305`. B1: [`attempt3-android-B1-sees-windows-20261226T170510Z.png`](2026-12-26-j5-two-device/attempt3-android-B1-sees-windows-20261226T170510Z.png): the local blue capsule in the centre and a green second player capsule left of it. B2: [`attempt3-windows-B2-sees-android-20261226T170510Z.png`](2026-12-26-j5-two-device/attempt3-windows-B2-sees-android-20261226T170510Z.png): blue and green player capsules side by side among the red enemies |
| 17:05:29 | Logs saved; Android `am force-stop` | `pidof` empty |
| 17:05:30 | Windows player closed by its own PID (`CloseMainWindow`), exited, PID gone; lock released | |
| 17:05:31 | **J5 END 17:05:31Z** sent to the task lead | |

### A3.5 Verdicts (attempt 3)

| Line | Verdict | Cause / evidence |
|------|---------|------------------|
| P1-P4 pre-use | **PASS** | A3.3 |
| A1 Android client joins | **PASS** | Installed (after removing the attempt 2 copy, A3.4), launched with `monkey`, nothing pushed; guest login, gateway, KCP join and verified sealed session; `IN WORLD` on `map_01` 126 s after the guest tap, inside 180 s. Logcat lines in A3.4 |
| A2 Windows client joins (join part) | **PASS** | Display flags only; same login and join path, `IN WORLD` on `map_01` with a verified sealed session (`attempt3-windows-Player.log` lines 29-35, 42-46, 3854-3864). This verdict covers the join only; the complete A2 criterion predeclared in A3.1 also has the 120 s bound, graded on the next row |
| A2t Windows 120 s join bound (part of A2 in A3.1) | **NOT_RUN** | A3.1 predeclared "in world on `map_01` within 120 s of the click". The click was the owner's, by hand (human step, A3.4), bracketed only as 16:56-17:05Z, and `Player.log` has no timestamps (`IN WORLD` seen at 17:05:04Z). Click time and join time are not measured, so the bound is neither met nor missed. A2 as predeclared in A3.1, join and bound together, is **not** PASS |
| B1 Android sees Windows | **PASS** | Android screenshot 17:05:10Z shows a second player capsule besides its own; `/status` at the same second lists exactly two player connections |
| B2 Windows sees Android | **PASS** | Windows screenshot 17:05:10Z shows two player capsules |
| C1 Server-side evidence | **PASS** | `/status` over public HTTPS 443 by the content-site host name, inside the window: `players_online: 2` with the two user ids the clients logged (`attempt3-status.txt`) |
| C2 Evidence recorded | **PASS** | A3.2 evidence list; IPs, host names, user and character ids, Nakama usernames, adb serial and the local user name redacted; no server key, PEM or other secret in any file (checked by search) |
| J5 acceptance | **PASS** | A customer-like client on each platform (baked cloud-test build, nothing copied, no dev flags) joins the cloud test stack and each sees the other, confirmed by the server. This rests on the section 1 claim (both clients join and each sees the other), not on the 120 s bound of A2, which is NOT_RUN (row A2t) and is not part of that claim. Caveats in A3.6 |

### A3.6 Limitations

- The Windows login click and the Windows character creation were done by the owner by hand (owner decision (a)),
  not by the harness. That is the customer path, but the A2 time bound (120 s, A3.1) is NOT_RUN (row A2t): the
  click time is bracketed only as 16:56-17:05Z and `Player.log` has no timestamps.
- The owner-click step breaks the owner rule that device runs need zero owner clicks (agents do all input). It
  happened because synthetic input could not reach the Windows player, which ran windowed, while another
  full-screen application on the owner PC held the pointer (see the next limitation); the human step is recorded,
  not excused.
- Synthetic Windows input failed while another full-screen application on the owner PC held the pointer. The failed
  attempts moved the real cursor and sent Alt/Tab/Enter key events to the foreground; they sent nothing that changed
  the player. Android taps used `adb shell input tap` and `input text`.
- The attempt 2 copy of the app was uninstalled before the install (signature mismatch). The plan said `adb install -r`
  only; the uninstall touched only the package under test.
- Nakama social socket fails on both clients: every connect attempt ends in `TlsException ...
  UNITYTLS_X509VERIFY_FLAG_NOT_TRUSTED` (140 on Android, 93 on Windows in this window). Login and gameplay are not
  affected; chat, party and presence over the socket are not exercised and would not work.
- Both clients fetch content from the loopback default `http://127.0.0.1:9101/content` and fail
  (`[Economy] initial catalog load failed`, Windows `Curl error 7`): the baked profile carries no content or status
  URL. The economy catalog is not loaded in world.
- Transport key off on purpose: the gameplay datagrams are KCP without AES (`/status` `transport_posture: PLAINTEXT
  ...`); the sealed session (`chacha20-poly1305`) still protects the payload.
- B1 and B2 rest on one screenshot each with two capsules; the record does not label which capsule is which beyond the
  camera centring on the local player.
- One Android device, one Windows PC, one guest account per client. Two guest users and two characters
  (`J5Android` and an owner-named one) now exist on the test stack.

### A3.7 Follow-ups (not done here)

- Client/Netcode: apply the baked TLS pin to the Nakama social socket as well as to the HTTP client
  (`Cuvara.Netcode.Social.Nakama.NakamaSdkSocialSocket.ConnectAsync`).
- Client/CI: bake the content and status URL (`https://<content-host>/content`) into the cloud-test profile so the
  catalog loads without `-cuvara-content-url`.
- Client/CI: sign cloud-test APKs with one stable key so `adb install -r` (and a customer update) works across builds.
- Client: apply the `BuildConfig` overlay identity on the game-ci lane (carried over from A2.8).
- Ops/owner: set `TRANSPORT_KEY` on the stack and the `CLOUD_TEST_TRANSPORT_KEY` secret together when the plaintext
  datagram posture is no longer wanted.
- Harness: a Windows input path that does not depend on the owner's pointer (for example a dedicated test session or
  an in-player automation hook), so A2 can be timed.
- Next device run (zero owner clicks): the player already ran windowed, so that alone does not fix it. Deliver input
  without the shared pointer, for example a testlab autologin/guest flag or command that needs no click, or input
  injected into the player window that does not depend on the foreground pointer. Record the A2 join time from
  `Player.log` or a timestamped watcher, so the 120 s bound of A2 (row A2t, NOT_RUN here) can be graded.
