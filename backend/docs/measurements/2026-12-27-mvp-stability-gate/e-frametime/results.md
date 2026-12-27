# Leg (e) result: 10 minute frame time at the Android default quality

Run `gate-e-20261227`. Phone window 14:53:53Z to 15:23:53Z (hard stop), parent FREEZE GO.
Last phone or status operation 15:12:47.847Z. The window END was reported by the first worker.
This file is the offline analysis of the captured data. No phone, adb or cloud I/O was done for it.

**Leg verdict: FAIL.** Validity: **VALID.**

The world p99 bound passes (50.273 ms <= 50.5 ms). The world share of intervals >= 45 ms fails
(20.183% > 14.36%). Both bounds are needed for PASS.

## Object

- Client `Cuvara/IndieRPGMMOAdventure` `develop` `17be89d9bfec4520188d168662e7832398ce69b9`,
  workflow Build / Development, environment cloud-test, Android run `52119321551` attempt 1,
  conclusion success, head SHA match. Artifact `17982696436` archive SHA-256
  `168c07b3ec68be67226b65c2c358cb369f1104a9b0ad5b209df5b2c2613cac96` matches the GitHub digest
  (`preflight.json`). Installed APK SHA-256
  `5a9f56ffaf1fb95c6c3253523e84eb023140d673f13bde9054779f41a74a87d0` (`installation.json`).
- Baker: cloud-test, server key supplied True, TLS pin supplied True, transport key supplied False,
  SGL identity match (`android-build-excerpts.txt`).
- Player: Release, IL2CPP, armeabi-v7a (`logcat-startup.txt`). Runtime line:
  `[FrameRateCap] targetFrameRate = 30 (platform default = 30 for Android; vSyncCount = 0 ...)`.
  Swappy on (`androidUseSwappy: 1`) and Android default quality Low (`m_PerPlatformDefaultQuality:
  Android: 2`, level 2 is Low) at the client SHA (`source-review.txt`).
- Phone: Samsung SM-A025F, Android 12, armeabi-v7a userland, 720x1600, 60 Hz (`device-start.json`).
- Install: the measured package was uninstalled and the APK installed fresh, so no saved quality
  choice existed. Guest login and a new measurement character, all by adb.
- Scene: `map_01`, stationary, 1 player, 75 enemies, 76 entities at start, mid and end (same
  population as the historical Low arm).

## Quality check

Settings was opened by adb after world entry and before the world arm (15:02:27Z). The Graphics
quality group shows **Low selected**, Mobile not selected (`quality-settings-untouched.png`, Settings
panel crop only). Nothing was changed. Back was tapped at 15:02:43Z; the world-start screenshot
(kept outside the repository) shows the HUD with Settings closed.

Limitation: the client logs no quality-application line at this SHA, so the runtime evidence is the
Settings UI state plus the source default, not a direct quality-index log. The picker control ran
before this inspection, because Settings is reachable only from the HUD.

## Results

Quantiles pool within-sample intervals only; no interval crosses a sample boundary. Nearest-rank
quantiles; the median is the middle observation. Values from `summary.json`.

| Metric | Picker control (6 samples) | World (20 samples) | Historical Low world | World minus historical |
|---|---:|---:|---:|---:|
| Retained frames / intervals | 759 / 753 | 2532 / 2512 | 2520 frames | |
| Median ms | 33.349 | 33.407 | 33.367 | +0.040 |
| Mean ms | 33.343 | 36.702 | 35.68 | +1.02 |
| p90 ms | 33.585 | 49.992 | 49.980 | +0.012 |
| p99 ms | 33.747 | **50.273** | 50.314 | -0.041 |
| Minimum ms | 32.527 | 16.626 | | |
| Maximum ms | 34.014 | 50.457 | 50.562 | -0.105 |
| >= 45 ms share % | 0.000 | **20.183** | 14.360 | **+5.823 points** |
| > 50 ms share % | 0.000 | 9.634 | 9.680 | -0.046 points |
| Median TOTAL PSS MiB | 354.04 | 367.19 | 362.69 | +4.50 |
| Median Java / Native / Graphics PSS MiB | 9.03 / 35.23 / 28.02 | 8.70 / 31.71 / 30.86 | 2.60 / 36.16 / 31.14 | |

Interval classes in the world arm: 1 interval below 25 ms (one 16.6 ms catch-up frame), 2004 between
25 and 45 ms (2 vsyncs), 265 between 45 and 50 ms and 242 above 50 ms (both 3 vsyncs, about 50 ms
with jitter), 0 at 58 ms or more (no 4-vsync interval). The first ten world samples have a >= 45 ms
share of 23.37%; the last ten have 16.99%. Two world samples (03, 16) have no >= 45 ms interval.
Per-sample values: `sample-table.md`.

The historical Low arm is `perf-b-20261227-52094320270` in
[`2026-12-27-android-perf-attribution.md`](../../2026-12-27-android-perf-attribution.md): another
session, another build (client `e5bbe442`, no explicit 30 fps target). It is a historical reference,
not a same-session control. Its Low picker control had a >= 45 ms share of 3.99%; this picker has 0%.

## Criteria

| Criterion (pre-registered) | Value | Result |
|---|---|---|
| World p99 <= 50.5 ms | 50.273 ms | PASS |
| World >= 45 ms share <= 14.36% | 20.183% | **FAIL** |
| Presentation minimum >= 15.67 ms | 16.626 ms pooled; every sample passes | PASS |
| At least 600 s in world | 603.38 s | PASS |
| 20 of 20 world samples valid | 20/20 (absolute bounds, quiet-gap rule, operation-log proof) | PASS |
| `/status` >= 1 player at start, mid, end, uptime increasing | 1/1/1 players; uptime 32316 -> 32617 -> 32917 s | PASS |
| Portrait lock and display rotation start/mid/end | 6/6 checkpoints locked and ROTATION_0 (picker and world) | PASS |
| Median about 33.3 ms (expected) | 33.407 ms | met |
| >= 45 ms share below 14.36% (expected) | 20.183% | not met |

## Validity

**VALID.** Same process (one PID) for both arms. 26/26 samples pass the absolute bounds and the
quiet-gap rule (quiet gap 25.0 to 29.1 s against a retained span of 4.2 to 5.0 s plus 1 s margin),
and 26/26 quiet-gap proofs match the independent operation journal. Cadence 29.997 to 30.003 s on
the host monotonic clock. The SurfaceFlinger latency ring was read first and cleared second in
every sample. All checks are in `measurement-checks.json`.

## Interpretation

At the Android default (Low) with the explicit 30 fps target and Swappy on, the phone presents a
stable 30 fps cadence in the character picker (0% intervals >= 45 ms). In world it does not hold
that cadence: about one interval in five takes 3 vsyncs. The claim of the leg (a lower >= 45 ms
share than before the fix) is not supported; the observed share is 5.8 points higher than the
historical Low arm. The picker improved (3.99% to 0%), so the fix affects pacing, but the world
render/present cost still exceeds the 33.3 ms frame budget intermittently. The historical
attribution named the client render/present path with GPU-fence backpressure as the strongest
observed contributor; this leg captured no trace and adds no new cause.

This is one run without repeat variance. Enemy positions and screen coverage differ between runs
(75 enemies cluster on the player; respawn counter rose 82 -> 115 during the arm, comparable to
42 -> 75 in the historical Low arm). The difference from the historical arm is an observation, not
a measured effect of the fix.

## Blocking defect for the gate

Android world frame pacing at Low on SM-A025F: >= 45 ms presentation share 20.18% (bound 14.36%)
in stationary `map_01` with 75 enemies, client `17be89d9`, explicit 30 fps target with Swappy on.
Evidence: `summary.json`, `measurement-checks.json`, `sample-table.md`. Rerun id after a fix:
`gate-e-20261227-r2`.

## UTC timeline

| UTC | Event |
|---|---|
| 14:52:17 | Offline preflight: build run, SHA, artifact digest verified; 0 phone commands, 0 cloud requests |
| 14:53:18 | Host free RAM 16.4 GiB (>= 4 GiB) |
| 14:53:53 | Window START (parent FREEZE GO); hard stop 15:23:53 |
| 14:54:31 | Original OS settings saved; orientation locked (accelerometer_rotation 0, user_rotation 0) |
| 14:54:33 | `/status` start: 0 players, uptime 31823 s |
| 14:54:35-14:55:27 | Measured package uninstalled, APK installed (second attempt; first hash read failed), hash verified |
| 14:55:28 | App launched (`-cuvara-auto-login 0`); orientation relocked after launch |
| 14:56:18 | Guest login by adb tap |
| 14:57:10-14:57:32 | Measurement character created by adb; picker ready |
| 14:57:45-15:00:47 | Picker control arm, 6 samples |
| 15:02:00 | Play by adb tap; 15:02:02 in world (log) |
| 15:02:26 | Orientation relocked after world entry |
| 15:02:27-15:02:43 | Settings opened, Low verified untouched, Back |
| 15:02:44-15:12:47 | World arm, 20 samples; `/status` at start, mid, end |
| 15:12:47.847 | Last phone or status operation of leg e |

## Deviations and limitations

- **Cleanup deferred to leg d.** Leg e captured no end file (`end.json` absent): no force-stop and
  no restoration of OS settings by leg e. The task lead deferred them to leg d, which runs next on
  the same phone. The original values to restore are in `original-settings.json`:
  accelerometer_rotation 1, user_rotation 0, stay_on_while_plugged_in 7 (leg e ran
  `svc power stayon usb`). `analyze.py` reports cleanup as `DEFERRED_TO_LEG_D` and does not grade
  it; cleanup is not a pre-registered validity criterion of this leg.
- **No end thermal or battery reading.** Start only: thermal status 0 with the HAL not ready, battery
  25.7 C, level 100, USB powered. Thermal throttling during the arm is unknown, not absent.
- No runtime quality log exists at this client SHA (see Quality check).
- HWUI gfxinfo has 0 numeric frame rows in both arms, as in the historical record; SurfaceView
  presentations are the measured object.
- SurfaceFlinger readings are point samples of the retained ring (about 4.2 to 5.0 s per sample,
  92.2 s of intervals in the 603 s arm), not every frame.
- The analysis was redone by a second worker (Claude, SAME_MODEL fallback after a Codex 401) on the
  data the first worker captured. `analyze.py` was adapted to tolerate the missing `end.json` and to
  add the minimum, world-duration and historical-reference checks; the samples were not changed.

## Evidence files

- Results: `results.md` (this file), `summary.json`, `measurement-checks.json`, `sample-table.md`,
  `analysis-output.json`.
- Raw samples: `control-samples.jsonl`, `world-samples.jsonl`, `control-meta.json`,
  `world-meta.json`, `operations.jsonl`, `control-layer-probe.json`, `world-layer-probe.json`.
- Checkpoints: `rotation-*.json`, `status-*.json`, `logcat-*.txt`, `device-start.json`,
  `original-settings.json`, `installation.json`, `window.json`, `quality-settings-untouched.png`.
- Preflight: `preflight.json`, `host-preflight.json`, `android-build-excerpts.txt`, `source-review.txt`.
- Scripts: `analyze.py`, `capture.py`, `operate.py`, `preflight.py`, `host-preflight.py`,
  `window.py`, `review-images.py`, `scan-evidence.py`.
- Privacy: `privacy-scan.json`, `evidence-files.txt`.
