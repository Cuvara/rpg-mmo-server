# Leg (e) rerun result: 10 minute frame time at the Android default quality

Run `gate-e-20261227-r2`. Phone window 16:44:58Z to 17:14:58Z (hard stop), parent FREEZE GO
relayed by the task lead. Last phone or status operation 17:04:04.883Z; window END reported at
17:04:05Z. The analysis in this file is offline; it did no phone, adb or cloud I/O.

**Leg verdict: PASS.** Validity: **VALID.**

Both pre-registered bounds pass: world p99 50.289 ms <= 50.5 ms, and world share of intervals
>= 45 ms 13.635% <= 14.36%. The margin on the share is small (0.73 points), and the second half
of the arm is above the bound (see Results).

## Object

- Client `Cuvara/IndieRPGMMOAdventure` `develop` `f06da41fc5bbc7f0219acb9f0ebd7debcccbfa93`
  (PR #211), workflow Build / Development, environment cloud-test, Android run `52134758963`
  attempt 1, conclusion success, head SHA match. Artifact `17987687152` archive SHA-256
  `ea533cc6f44eac92efc120350e91a1d1e0d64aa1c412b2ca59f79001bfe324df` matches the GitHub digest.
  APK SHA-256 `33dadd9796aa62195e4e20f2d1602d2f9e09ff1549d521767c301589747360e0`; the installed
  APK hash on the phone is the same (`preflight.json`, `installation.json`).
- APK: package `com.cuvara.indierpgmmo`, versionCode 26, versionName 0.5.0, native code
  `arm64-v8a` and `armeabi-v7a` (6 libraries each), minSdk 26, targetSdk 36.
- Baker: cloud-test, server key supplied True, TLS pin supplied True, transport key supplied
  False, SGL identity match (`android-build-excerpts.txt`).
- Player: Release, IL2CPP, armeabi-v7a (`logcat-startup.txt`). Runtime line:
  `[FrameRateCap] targetFrameRate = -1 (platform default = 0 for Android; vSyncCount = 0; ...)`.
  Source at the client SHA: `DefaultTargetFps = 0` (uncapped everywhere), `androidUseSwappy: 0`,
  Android default quality index 2 = Low (`preflight.json` `source_configuration`,
  `source-review.txt`).
- Phone: Samsung SM-A025F, Android 12, armeabi-v7a userland, 720x1600, 60 Hz
  (`device-start.json`).
- Install: the measured package was present, so it was uninstalled first; then the APK was
  installed fresh. No saved quality choice existed. Guest login and a new measurement
  character, all by adb.
- Scene: `map_01`, stationary, 1 player, 75 enemies, 76 entities at start, mid and end (same
  population as `gate-e-20261227` and the historical Low arm).

## Quality check

Settings was opened by adb after world entry and before the world arm (16:53:44Z). The Graphics
quality group shows **Low selected** and Mobile not selected (`quality-settings-untouched.png`,
Settings panel crop only). Nothing was changed. Back was tapped at 16:53:53Z, before the
world arm started. The client logs no quality-application line at this SHA, so the runtime
evidence is the Settings UI state plus the source default.

## Results

Quantiles pool within-sample intervals only. No interval crosses a sample boundary. Quantiles
are nearest-rank; the median is the middle observation. Values come from `summary.json` and
`measurement-checks.json`.

| Metric | Picker control (6) | World (20) | `gate-e-20261227` world | Historical Low world | r2 minus r1 | r2 minus historical |
|---|---:|---:|---:|---:|---:|---:|
| Retained frames / intervals | 756 / 750 | 2521 / 2501 | 2532 / 2512 | 2520 frames | | |
| Median ms | 33.348 | 33.369 | 33.407 | 33.367 | -0.038 | +0.002 |
| Mean ms | 33.344 | 35.577 | 36.702 | 35.68 | -1.124 | -0.103 |
| p90 ms | 33.648 | 49.933 | 49.992 | 49.980 | -0.059 | -0.047 |
| p99 ms | 50.201 | **50.289** | 50.273 | 50.314 | +0.016 | -0.025 |
| Minimum ms | 16.049 | 16.420 | 16.626 | | -0.206 | |
| Maximum ms | 50.608 | 50.888 | 50.457 | 50.562 | +0.430 | +0.326 |
| >= 45 ms share % | 5.467 | **13.635** | 20.183 | 14.360 | **-6.549 points** | -0.725 points |
| > 50 ms share % | 2.933 | 8.317 | 9.634 | 9.680 | -1.317 points | -1.363 points |
| Median TOTAL PSS MiB | 352.21 | 366.61 | 367.19 | 362.69 | -0.58 | +3.93 |
| Median Java / Native / Graphics PSS MiB | 8.80 / 34.36 / 28.27 | 8.72 / 35.84 / 31.08 | 8.70 / 31.71 / 30.86 | 2.60 / 36.16 / 31.14 | | |

World interval classes: 6 below 25 ms (catch-up frames), 2154 from 25 to 45 ms (2 vsyncs), 133
from 45 to 50 ms and 208 above 50 ms (both 3 vsyncs), 0 at 58 ms or more (no 4-vsync interval).

The >= 45 ms share rises through the arm. **First ten world samples: 8.63%. Last ten: 18.64%**,
which is above the 14.36% bound. Four samples (01, 04, 09, 12) have no >= 45 ms interval; sample
13 has 40.0%. Per-sample shares: 0.0, 6.4, 12.7, 0.0, 7.2, 4.0, 12.0, 20.8, 0.0, 23.2, 7.2, 0.0,
40.0, 1.6, 12.8, 27.2, 19.2, 32.0, 16.8, 29.6 (`sample-table.md`). In `gate-e-20261227` the trend
went the other way (23.37% first ten, 16.99% last ten). Battery temperature rose from 27.6 C to
28.1 C over the window; the thermal HAL was not ready at start or end (status 0), so throttling is
unknown, not absent.

The picker control now has a 5.47% >= 45 ms share (r1: 0%; historical Low picker: 3.99%). With no
frame cap and Swappy off, the phone still presents at about 30 fps (median 33.35 ms) in both arms
and does not reach 60 fps.

References: `gate-e-20261227` (parent directory, client `17be89d9`, explicit 30 fps target,
Swappy on) and the Low arm `perf-b-20261227-52094320270` of
[`2026-12-27-android-perf-attribution.md`](../../../2026-12-27-android-perf-attribution.md)
(client `e5bbe442`, Swappy off, uncapped). Both are other sessions and builds on the same phone.
Neither is a same-session control.

## Criteria

| Criterion (pre-registered) | Value | Result |
|---|---|---|
| World p99 <= 50.5 ms | 50.289 ms | PASS |
| World >= 45 ms share <= 14.36% | 13.635% | PASS (margin 0.725 points) |
| Presentation minimum >= 15.67 ms | 16.420 ms pooled; every sample passes | PASS |
| At least 600 s in world | 603.11 s | PASS |
| 20 of 20 world samples valid | 20/20 (absolute bounds, quiet-gap rule, operation-log proof) | PASS |
| `/status` >= 1 player at start, mid, end, uptime increasing | 1/1/1 players; uptime 38986 -> 39286 -> 39586 s | PASS |
| Portrait lock and display rotation start/mid/end | 6/6 checkpoints locked and ROTATION_0 (picker and world) | PASS |
| Median about 33.3 ms (expected) | 33.369 ms | met |
| >= 45 ms share below 14.36% (expected) | 13.635% | met |

## Validity

**VALID.** One PID for both arms. 26/26 samples pass the absolute bounds and the quiet-gap rule,
and 26/26 quiet-gap proofs match the independent operation journal. Cadence 29.999 to 30.001 s on
the host monotonic clock. The SurfaceFlinger latency ring was read first and cleared second in
every sample. Cleanup is complete: app force-stopped and OS settings restored exactly
(`end.json`). All checks: `measurement-checks.json`.

## Interpretation

With PR #211 (no frame cap, Swappy off, Low default) the world arm meets both registered bounds.
The result returns the world >= 45 ms share to about the historical Low level (13.6% against
14.4%), and is 6.5 points below `gate-e-20261227` (30 fps target with Swappy on). This matches
the PR's premise that the explicit cap with Swappy made world pacing worse, but one run per build
cannot separate the build from run-to-run variance. The rising share in the second half (18.6% in
the last ten samples) shows the pass is not robust: a longer arm, or a run with more enemies on
screen, could fail the bound. Enemy positions and screen coverage are not controlled; the respawn
counter rose 667 -> 701 during the arm.

## UTC timeline

| UTC | Event |
|---|---|
| 16:44:58 | Window START (parent FREEZE GO, relayed); hard stop 17:14:58 |
| 16:48:13-16:48:51 | Offline preflight: build run, SHA, artifact digest, APK badging, baker lines; 0 phone commands, 0 cloud requests |
| 16:49:01 | Host free RAM 15.8 GiB (>= 4 GiB) |
| 16:49:07-16:49:10 | Original OS settings saved; orientation locked; `/status` start (0 players); device start |
| 16:49:15-16:49:27 | Measured package uninstalled; APK installed; installed hash verified |
| 16:49:28 | App launched (`-cuvara-auto-login 0`); orientation relocked after launch |
| 16:49:55 | Guest login by adb tap; orientation relocked |
| 16:50:10-16:50:20 | Measurement character created by adb; keyboard dismissed; picker ready; orientation relocked |
| 16:50:27-16:53:29 | Picker control arm, 6 samples |
| 16:53:35 | Play by adb tap; 16:53:37 in world (log) |
| 16:53:43 | Orientation relocked after world entry |
| 16:53:44-16:53:53 | Settings opened, Low verified untouched, Back; orientation relocked |
| 16:53:54-17:03:57 | World arm, 20 samples; `/status` at start, mid, end |
| 17:04:02 | Device end reading (thermal, battery, filtered package metadata) |
| 17:04:04.883 | App force-stopped; OS settings restored exactly; last phone operation |
| 17:04:05 | Window END reported to the task lead |

## Deviations and limitations

- One run per build, no repeat variance. Both comparisons are historical, not same-session
  controls.
- The pass margin on the >= 45 ms share is 0.725 points, and the last ten world samples are above
  the bound.
- The window opened about 3 minutes after START because the relayed GO arrived while the scripts
  were still being prepared; the offline build verification ran inside the window, before any
  phone command. All work finished 10.9 minutes before the hard stop.
- No runtime quality log exists at this client SHA (see Quality check).
- Thermal HAL not ready at start and end; throttling during the arm is unknown.
- HWUI gfxinfo has 0 numeric frame rows; SurfaceView presentations are the measured object.
- SurfaceFlinger readings are point samples of the retained ring (about 4.2 s per sample, 89.0 s
  of intervals in the 603 s arm), not every frame.
- No Windows player was started; no peer was used.

## Evidence files

- Results: `results.md` (this file), `summary.json`, `measurement-checks.json`, `sample-table.md`,
  `analysis-output.json`.
- Raw samples: `control-samples.jsonl`, `world-samples.jsonl`, `control-meta.json`,
  `world-meta.json`, `operations.jsonl`, `control-layer-probe.json`, `world-layer-probe.json`.
- Checkpoints: `rotation-*.json`, `status-*.json`, `logcat-*.txt`, `device-start.json`,
  `device-end.json`, `original-settings.json`, `installation.json`, `end.json`, `window.json`,
  `quality-settings-untouched.png`.
- Preflight: `preflight.json`, `host-preflight.json`, `android-build-excerpts.txt`,
  `source-review.txt`.
- Scripts: `analyze.py`, `capture.py`, `operate.py`, `preflight.py`, `host-preflight.py`,
  `window.py`, `review-images.py`, `scan-evidence.py`.
- Privacy: `privacy-scan.json`, `evidence-files.txt`.
