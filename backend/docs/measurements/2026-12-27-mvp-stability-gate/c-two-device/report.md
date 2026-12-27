# Leg (c): two devices in world see each other

Run id `gate-c-20261227`. **Leg verdict: PASS**, with one recorded deviation: the Windows player logged in through the client's `-autoLogin` switch, because posted window input did not reach the player (details below).

Window: parent FREEZE GO, START 15:49:49Z, hard stop 16:09:49Z (`window.json`). Device and player I/O ran from 15:50:19Z to 15:54:18Z. C WINDOW END was sent at 15:54:18Z. Client source for both builds: IndieRPGMMOAdventure `develop` `17be89d9bfec4520188d168662e7832398ce69b9`.

## Objects

| Object | Value |
|--------|-------|
| Android build | `Build / Development` run `52119321551`, attempt 1, success, `develop` at the client source SHA. Artifact `IndieRPGMMOAdventure_0.5.0_22_development_android_apk`, archive SHA-256 `168c07b3...cac96` matches the API digest. APK SHA-256 `5a9f56ff...a87d0`. `aapt`: package `com.cuvara.indierpgmmo`, versionCode 22, `native-code: 'arm64-v8a' 'armeabi-v7a'`, 7 libraries in `lib/armeabi-v7a`. Baker line: `server key supplied: True`, `TLS pin supplied: True`. See `preflight.json` and `android-build-excerpts.txt` |
| Windows build | `Build / Development` run `52128208767`, attempt 1, success, `develop` at the client source SHA. Artifact `IndieRPGMMOAdventure_0.5.0_25_development_windows`, archive SHA-256 `bb79fec94ecbb6f36b7abf328be4361c1eeb09e463d328fad5ba37df34fa7ff7` matches the API digest. Baker line: `server key supplied: True`, `TLS pin supplied: True`, `Baked backend profile cloud-test`. See `preflight.json` and `windows-build-excerpts.txt`. Earlier attempts on run `52119327529` failed with exit 137 (`windows-build-attempt-1.json`, `windows-build-attempt-2.json`); the task lead attributes them to a stale Library cache. The local build of the prior worker (`local-build*.json`) was not used |
| Phone | Samsung SM-A025F, Android 12, 32-bit userland, adb from the Unity 6000.3.9f1 Android SDK platform-tools |
| Windows host | Owner PC, 15.8 GiB free RAM before READY, no Unity process running, `unity-test.lock` absent |
| Server | cloud-test stack, `/status` over the content-site host name (public HTTPS 443), as in J5 attempt 3 |

## Criteria

| # | Criterion | Result | Value and evidence |
|---|-----------|--------|--------------------|
| 1 | Both clients log in with nothing copied to either device by hand | **PASS** | Nothing pushed to the phone and no file placed beside the Windows player. No `backend.env`, no `CUVARA_*` variable, no `-cuvara-*` backend flag. Phone: guest login by adb tap, `Auth OK` at 15:51:09.2Z (device clock). Windows: `[DOTSNet] login: automatic (auto-login flag)`, then `Auth OK` observed at 15:51:36.690Z (`windows-log-watcher-auto.jsonl`) |
| 2 | Both join `map_01` over KCP with a verified sealed session | **PASS** | Phone (`android-play.log`): `map 'map_01' assigned to <address>:9000 over KCP/UDP` at 22:51:33.335, `sealed session established and the server's identity VERIFIED` at 22:51:33.855, `IN WORLD` at 22:51:33.936 (device clock, UTC+7; device is 0.43 s behind host, `clock-start.json`). Windows (`windows-log-watcher-auto.jsonl`): the same three lines observed at 15:51:38.433Z, 15:51:38.744Z and 15:51:38.745Z |
| 3 | Each client shows the other as a remote entity | **PASS** | Windows: `screen-win-sees-phone-1.png`, `-2`, `-3` and `screen-win-end.png` show the local blue capsule and the remote green capsule (the phone player) in every capture. Phone: `screen-phone-burst-6.png` shows the local blue capsule and the remote green capsule (the Windows player). Phone captures 5 to 8 of an 8-capture burst (about 15:52:50Z to 15:53:15Z) all contain both capsules (pixel count: blue about 978, green 648 to 694). The phone's portrait view is narrower, so the remote capsule is off-frame in some captures (`screen-phone-sees-windows-2.png`, `screen-phone-end.png`). The first phone capture, `screen-phone-sees-windows-1.png` at 15:51:46Z, shows only a green capsule. This one capture is not explained; it is not counted as evidence for or against |
| 4 | `/status` shows `players_online >= 2` containing both players | **PASS** | Control: baseline at 15:50:19Z, `players_online` 0, `connections` 0 (`status-baseline.json`). At 15:52:02Z, `players_online` 2, `connections` 2, both logged user ids present (`members.phone.in_status` and `members.windows.in_status` true, aliases `<player-1>` phone and `<player-2>` windows; `status-both-in-2.json`). At 15:54:07Z, the same (`status-end.json`). Delta 2 equals the number of clients joined; no scripted peer was present. `status-both-in.json` (15:51:45Z) also shows 2/2; its phone membership reads false only because the private phone log was then still redacted (fixed in `gate.py` before the next read) |
| 5 | Zero owner clicks | **PASS** | Phone input only by `adb shell input` (`operations.jsonl`). Windows input only by messages posted to the player's own window, and then no input at all (`-autoLogin`). The owner did nothing |
| 6 | Join within 120 s of Play on each client | **PASS** | Phone: Play tap at 15:51:32.022Z (host), `IN WORLD` at 15:51:33.936 device clock, about 15:51:34.37Z host time: **2.3 s**. From the guest tap (15:51:08.638Z), it took 25.7 s, including the picker. Windows: there is no Play click on the `-autoLogin` path, so the bound is timed from launch. Launch at 15:51:31.640Z, `IN WORLD` observed at 15:51:38.745Z: **7.1 s** (the watcher polls every 100 ms) |
| 7 | Both stay in world >= 120 s with no disconnect | **PASS** | Both were in world from 15:51:38.745Z to at least 15:54:07.5Z, the last `/status` read: **148.8 s**. Both KCP connections kept the same `conn_id` (14 and 16) from 15:52:02Z to 15:54:07Z, so there was no reconnect. Client logs to 15:54:08Z: no `State ->` change after `InWorld`, 0 `Exception` lines (`android-end.log`, `windows-end.log`) |

Cleanup (`cleanup.json`): phone app force-stopped and still installed (`pidof` empty). Windows player closed by its own PID after an executable-path check. Phone settings restored exactly to the values found at start: `accelerometer_rotation` 1, `user_rotation` 0, `stay_on_while_plugged_in` 7. Portrait lock (0/0) was applied before install, after launch, after world entry, at mid-run and at the end (`rotation-*.json`). Settings were not opened and quality was not changed on the phone.

## Timeline (UTC, 2026-12-27)

| Time | Step |
|------|------|
| 15:50:19 | Window opened: one authorized device, model SM-A025F; clock offset read; `/status` baseline 0 players |
| 15:50:25 | Windows player launched windowed 1280x720 without extra flags (`windows-launch-ui.json`); it shows the login screen (`screen-win-login-1.png`) |
| 15:50:28-15:50:41 | Phone: originals saved, wake, stay-awake, portrait lock; prior package present, so it was uninstalled (leg d changed quality and tested its persistence, so a saved choice would remain); verified APK installed (`Success`); logcat cleared; monkey launch; portrait relocked |
| 15:50:54 | Windows: posted `WM_ACTIVATEAPP`, `WM_NCACTIVATE`, `WM_ACTIVATE` and `WM_SETFOCUS`, then a posted mouse move, down and up on "Play as guest" (640, 298). All posts returned 1; the log did not change |
| 15:51:08 | Phone: guest tap (360, 741), `Auth OK`; the picker shows the account's existing character, 1 of 4 (`screen-phone-after-guest.png`, name masked). Windows: activation messages plus a posted Return; the log did not change |
| 15:51:21-15:51:23 | Posted-message path recorded as failed; Windows player stopped by its own PID |
| 15:51:31.640 | Windows player relaunched with `-autoLogin` (`windows-launch-auto.json`) |
| 15:51:32.022 | Phone: Play tap (360, 824) |
| 15:51:34.4 | Phone `IN WORLD` (device clock 15:51:33.936) |
| 15:51:38.745 | Windows `IN WORLD`; roster `1/4 -> use '<character name>' (last used)` |
| 15:51:45-15:53:33 | `/status` reads 2/2; screenshots from both sides; phone burst |
| 15:54:07 | Final `/status` 2/2, same connection ids |
| 15:54:16-15:54:18 | Cleanup; C WINDOW END sent |

## Deviations

- **Windows login used `-autoLogin`, not the login screen.** The client switch performs device (guest) authentication and picks the character with `CharacterSelection.Decide`, then enters the world (`BackendCommandLine.AutoLoginOf`, `LoginPolicy.ShouldAutoLogin` at the client source SHA). It is a login-flow switch. It changes no endpoint, key or pin. The task lead accepted it as the fallback before GO. The Windows login screen and character picker were therefore not exercised by synthetic input in this leg. The Windows join bound is timed from launch.
- **Posted window input does not reach the player.** Two attempts (activation plus click, activation plus Return) produced no log transition. This matches J5 attempt 3. A likely cause is the Input System default background behaviour, which disables mouse and keyboard while the player is not the foreground window. This is not verified.
- **Accounts were not new.** On Windows, auto-login restored the machine's persisted guest session; its existing last-used character was used. On the phone, the guest account survived the uninstall (same device id) and still had its character from leg d. No character was created in this leg.
- The phone's orientation values at start were `accelerometer_rotation` 1 and `user_rotation` 0, not 0/0 as the spec text lists. They were restored exactly as found.
- `phone-log` first kept a redacted private copy, so the first `/status` membership check could not find the phone id. `gate.py` now keeps the private copy unredacted and redacts only the repository copy. Later reads are valid.

## Zero-click Windows method for leg (f)

```text
StandaloneWindows64.exe -screen-fullscreen 0 -screen-width 1280 -screen-height 720 -logFile <path outside repos> -autoLogin
```

Start it with `STARTF_USESHOWWINDOW` and `SW_SHOWNOACTIVATE` (`gate.py windows_launch`). With this command, no input is needed. Take screenshots of the covered player window with `PrintWindow(PW_CLIENTONLY | PW_RENDERFULLCONTENT)` from a per-monitor-DPI-aware process (`gate.py windows_snap`). Posted mouse or keyboard messages do not work.

## Evidence files

- Scripts: `gate.py` (window-gated controls), `watch-player.py` (timestamped Player.log watcher), `preflight.py` (offline build check), `privacy-scan.py`, `build-state.py`, `local-build.py` (prior worker, unused output).
- Builds: `preflight.json`, `android-build-excerpts.txt`, `windows-build-excerpts.txt`, `android-build-attempt-1.json`, `windows-build-attempt-1.json`, `windows-build-attempt-2.json`, `local-build*.json`, `local-build-excerpts.txt`.
- Run: `window.json`, `operations.jsonl`, `clock-start.json`, `original-settings.json`, `fresh-install.json`, `rotation-*.json`, `status-baseline.json`, `status-both-in.json`, `status-both-in-2.json`, `status-end.json`, `windows-launch-ui.json`, `windows-launch-auto.json`, `windows-log-watcher-ui.jsonl`, `windows-log-watcher-auto.jsonl`, `windows-ui-login.log`, `windows-auto.log`, `windows-end.log`, `android-start.log`, `android-guest.log`, `android-play.log`, `android-inworld-1.log`, `android-end.log`, `cleanup.json`.
- Screenshots (11, listed with capture times in `redaction.json`): `screen-phone-*.png`, `screen-win-*.png`.

## Privacy

The logs and JSON files are redacted: addresses, endpoints, host names, user, character and connection-member ids, usernames, character names, the adb serial, local paths and the local user name. `/status` user ids are replaced by stable aliases. The one picker screenshot is masked over the character-name row. The other screenshots show no identity text; all 11 were visually inspected. Unmasked originals and raw logs stay outside the repository. Privacy scan (`privacy-scan.json`): 45 text files, 0 IPv4, 0 private host, 0 UUID, 0 local path, 0 secret material, 0 private-literal matches (3 targets). A separate literal check of 6 private identity values from the raw logs (usernames, user ids, character names) found 0 matches. No peer secret was used in this leg. The parent runs the final literal-value scan before push.

## Limitations

- One phone and one Windows host, one run. The 120 s bound and the hold are single observations.
- The Windows join time is the watcher's first-observation time; Player.log has no timestamps. Phone times are on the device clock, corrected by an offset read once at start.
- The phone's view of the remote player rests on screenshots, not a log line. The first phone capture is unexplained (see criterion 3).
- Server-side errors are not checked in this leg; `/status` shows `handshakes_rejected` 0 and `players_kicked` 0.
