# Leg (f): four-client soak

Run id: `gate-f-20261227`. Leg verdict: **PASS**. All 9 checks PASS,
including criterion (2), zero server errors and exceptions, from the
parent-verified server log check (`parent-server-check.json`). Machine-readable
result: `results.json`.

Soak span (host monotonic clock 1800.56 s): **2026-12-27T15:57:17.202Z to
2026-12-27T16:27:17.758Z**. Freeze window: GO START 15:55:17Z, hard stop
16:40:17Z (45 minutes, parent exception to the usual 30). First device or
stack command 15:55:51Z, END 16:29:54Z.

## Results per criterion

| # | Criterion (pre-registered) | Result | Value |
|---|---|---|---|
| 1 | Zero client disconnects and reconnects, 4 clients | PASS | Phone 0/0, Windows 0/0 in the soak log segments; the same phone PID and a live Windows PID in 31 of 31 samples; peers 2 of 2 joined, 0 failed, no failure phase, 2 graceful leaves at the end, 0 disconnect send failures, 0 ACK timeouts. See the limitation on the rendered-client logs below |
| 2 | Zero server error lines and exceptions in the window | PASS | Parent-verified (`docker logs` on the VM, 15:57:17Z to 16:27:18Z, covering the soak span). `rpg-gateway` 396 lines, all INFO, 0 errors, 0 exceptions; `rpg-gameserver` 0 lines in the span (low-volume logger, all 115 lines since its 06:04Z start are INFO); `rpg-gameserver-map02` and the other stack's gateway and game server 0 lines. Filters and positive control in `parent-server-check.json`: the ERROR filter matches a `"level":"fatal"` line and plain ERROR lines in out-of-scope containers. No container restart. `/status` error and failure counters (`player_saves_error`, `player_saves_failed`, `player_save_error_ratio`, `event_stream_consecutive_failures`, `event_publish_failures`) were 0 in all 31 samples |
| 3 | `/status` every 60 s, >= 29 samples, `players_online` 4 in every sample | PASS | 31 of 31 valid, 0 missing, maximum gap 60.0 s, `players_online` 4 in 31 of 31 |
| 4 | Tick rate inside +/-5% of the configured rate | PASS | Band fixed before the soak (`tick-band.json`): `sim_critical_hz` 60, band 57.0 to 63.0 Hz on `achieved_tick_hz`. Observed 59.955 to 60.036 Hz, 31 of 31 in band |
| 5 | No restart: `uptime_seconds` monotonic | PASS | 35587 to 37387, strictly increasing in all 31 samples |
| - | Duration >= 1800 s, host monotonic clock | PASS | 1800.56 s |
| - | Peers join, zero connection failures | PASS | 2 of 2 joined, 2 sealed sessions |
| - | Cleanup | PASS | Phone app force-stopped; Windows player, peer and logcat stopped by their own recorded PIDs; `accelerometer_rotation` 1, `user_rotation` 0, `stay_on_while_plugged_in` 7 restored exactly (`cleanup.json`) |

Control: idle `/status` before any client joined (`status-idle-baseline.json`,
15:55:52Z): `players_online` 0, `entities` 4, `achieved_tick_hz` 59.99,
`uptime_seconds` 35501, `sealed_required` true. `entities` during the soak
ranged from 150 to 214 (enemies respawn), which `/status` reports and this leg
does not judge.

## UTC timeline

| UTC | Event |
|---|---|
| 15:55:17 | Parent FREEZE GO START (hard stop 16:40:17) |
| 15:55:49 | Original phone settings saved; wake, stay-awake on USB, portrait lock |
| 15:55:52 | Idle `/status` baseline, 0 players |
| 15:56:07 | APK installed (`install -r`, same verified APK) and launched; portrait relocked after launch |
| 15:56:08 | Windows player launched windowed 1280x720, `SW_SHOWNOACTIVATE`, `-autoLogin`; in world in its log by 15:56:35 with the baked `cloud-test` profile and a sealed session with the server identity verified |
| 15:56:43 | Phone tap "Play as guest" (360, 741) |
| 15:56:59 | Phone tap "Play" on the existing character (360, 824); `IN WORLD` in logcat |
| 15:57:06 | Portrait relocked after world entry |
| about 15:57:12 | Scripted peers started |
| 15:57:17.100 | Pre-soak `/status`: `players_online` 4; tick band written |
| 15:57:17.202 | Soak start, sample 0 |
| 16:27:17.758 | Soak end, sample 30 |
| 16:29:49 | Peers finished their 1950 s run, result written |
| 16:29:54 | Cleanup complete, END |
| 16:31:52 | Parent FREEZE OFF |

Owner clicks: 0. Phone input: 2 adb taps plus keyevents; Windows input: none.

## Clients and method

- Builds, client SHA `17be89d9bfec4520188d168662e7832398ce69b9`, workflow
  `Build / Development`, profile `cloud-test` (`build-provenance.json`):
  Android run `52119321551` (APK SHA-256
  `5a9f56ffaf1fb95c6c3253523e84eb023140d673f13bde9054779f41a74a87d0`,
  package `com.cuvara.indierpgmmo`, versionCode 22, `armeabi-v7a` and
  `arm64-v8a` libraries); Windows run `52128208767` (artifact ZIP SHA-256
  `bb79fec94ecbb6f36b7abf328be4361c1eeb09e463d328fad5ba37df34fa7ff7`,
  `StandaloneWindows64.exe` SHA-256
  `9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2`). Both
  artifact digests match the API; baker lines show server key supplied True and
  TLS pin supplied True. The originally specified Windows run `52119327529`
  failed with exit 137 (`windows-build-attempt-1.json`).
- Phone: SM-A025F, adb only, `KEYCODE_WAKEUP` before input, portrait lock
  reapplied after launch and world entry. Quality settings were not opened or
  changed. The phone logged in as its existing guest account and used its
  existing character.
- Windows: `-screen-fullscreen 0 -screen-width 1280 -screen-height 720
  -logFile <outside repositories> -autoLogin`, the zero-click method leg (c)
  proved. Same machine guest account and last-used character as leg (c).
- Scripted peers: two game clients from a **private, patched copy of the Go
  load generator** `backend/loadtest`, built by `build-peers.py` outside every
  repository; the repository is not modified and the diff is
  `peer-patch.diff`. The stock loadtest seals as a harness and verifies the join
  token with the join-token secret, which the peers do not hold, and cloud-test
  reports `sealed_required` true. The copy seals like the shipped client: it
  reads the jti without verifying the HMAC and requires the server's Ed25519
  identity key from `EnterWorldResponse.server_public_key`, so a session
  without a verified server signature fails. `sealed_binding_verified` is 0 by
  design for that reason (binding verification needs the secret);
  `sealed_players` is 2. Nakama HTTPS and gateway TLS trust only the supplied
  certificate; verification was never disabled. Full path: Nakama device auth,
  gateway TLS, KCP/UDP game server, protobuf. Flags, private paths omitted:

  ```text
  -players 2 -duration 1950s -warmup 5s -auth nakama -join gateway
  -encoding proto -map-id map_01 -movement still -attack off -sealed
  -gateway-tls -gateway-ca <supplied-certificate>
  -gameserver-metrics= -gateway-metrics=
  -run-id gate-f-20261227 -json <private-output>
  ```

  `JWT_SECRET` held a placeholder only because config validation requires it;
  in this mode the patched copy never signs or verifies with it. Peer secrets
  were read into the child process environment only.

## Limitations

- **Rendered-client logs were silent during the soak.** The phone logcat stream
  (`--pid` of the app, `Unity:V`) and the Windows `Player.log` segment after the
  pre-soak offset are both 0 bytes (`client-log-segments.json`). The same
  filters captured 4 `State ->` transitions and 1 `IN WORLD` line per client
  during setup, and the client logs every network state change, with a
  reconnect passing through `Ended` and `Reconnecting`. Zero disconnects and
  reconnects therefore rest on that silence, on process liveness in every
  sample and on `players_online` 4 in every sample, not on a positive
  per-minute client heartbeat.
- Server errors were judged by the parent, not by this worker; criterion (2)
  rests on the relayed parent result. The game server wrote no log line in the
  span, so its zero is a zero of a quiet logger, backed by `/status` counters
  and no restart. The parent reported the positive control as matching without
  a line count; `pattern_positive_control_matches` 1 encodes "matched".
- Loadtest connection-failure phases exist only in the final peer result; each
  sample records only that the peer process was alive.
- Phone logcat timestamps are device local time; UTC comes from the host.
- Four idle clients, no combat, one stack: no capacity or ceiling claim
  (ADR-7).
- The redaction collapses some log words (for example `State -> Authenticating`
  can appear as `As<identity>`); this removes text, never adds it.

## Evidence files

`window.json`, `operations.jsonl`, `original-settings.json`,
`status-idle-baseline.json`, `status-pre-soak.json`,
`status-sample-00.json` to `status-sample-30.json`, `samples.jsonl`,
`tick-band.json`, `soak-span.json`, `client-events.json`,
`client-log-segments.json`, `peer-result-redacted.json`, `cleanup.json`,
`parent-server-check.json`,
`results.json`, redacted setup logs (`phone-setup-redacted.txt`,
`windows-setup-redacted.txt`, `logcat-phone-*.txt`), build provenance
(`build-provenance.json`, `windows-build-attempt-1.json`), scripts (`prepare.py`,
`build-peers.py`, `peer-main.go`, `peer-patch.diff`, `window.py`,
`analyze.py`, `audit.py`), `audit.json`, `evidence-files.txt`. Screenshots and
raw logs stay outside repositories.
