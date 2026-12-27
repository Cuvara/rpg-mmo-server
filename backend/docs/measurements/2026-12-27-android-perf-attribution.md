# Android Mobile versus Low and 3-vsync attribution

<!-- outcome -->
**Completed: Mobile and Low are VALID for sampled cadence/PSS; world >=45 ms shares 31.55% and 14.36%, respectively. Render/present waits are measured; a unique CPU/GPU/pacing cause is not attributable. Mobile and OS settings are restored.**
<!-- /outcome -->

The measurement record was registered before either device window; results and limitations follow it.

## Registered measurement record

- Claim: compare retained presentation cadence and process PSS in stationary `map_01` at Mobile and Low on one SM-A025F, then investigate the approximately 50 ms presentation cluster with a separate post-arm Perfetto capture. This is a device observation, not a validated release frame budget.
- Object: `com.cuvara.indierpgmmo`, Samsung SM-A025F, Android 12, 32-bit userland. One fresh cloud-test APK from client develop `e5bbe442d69eeeea3a185e27eee16ab8ac9960ad`, Build / Development run `52094320270`; verify success, exact SHA, APK hash, both native ABIs and cloud-test baker booleans before GO. The build workflow name does not prove that the player is Development/debuggable; record its actual player declaration and manifest. A Release player cannot provide a Unity Profiler connection.
- Server object: latest successful develop `cd.yml` run observed during preparation is `52065007091`, SHA `5ee299be4c2496bc8257703fd06ccfe737394555`. Verify client Netcode lock hash and protocol Current against that server's exact-SHA minimum/maximum source. Recheck CD before/after windows; public status does not prove a deployed SHA.
- Metrics: retained SurfaceFlinger actual-present timestamp intervals, pooled median/p90/p99/maximum in ms, shares >=45 ms and strictly >50 ms in percent, retained frame counts; App Summary TOTAL/Java Heap/Native Heap/Graphics PSS in MiB (KiB/1024). HWUI is an availability check, not the Unity frame source. A ring is a point sample, not every frame during ten minutes.
- Expected Mobile world cadence: median **30-36 ms**, p90 **33.3-66.7 ms**, p99 **33.3-133.3 ms**. The prior valid fixed-portrait run `aft2-20261227-52020626189` measured **33.44/50.13/50.34 ms**; the same device class and Android frame cap motivate these preregistered ranges. Expected >=45 ms share **20-45%**, >50 ms **10-30%**, around that run's **32.09% / 19.38%**. No maximum-interval budget is invented.
- Expected Low world: median **30-36 ms**, p90 **33.3-66.7 ms**, p99 **33.3-133.3 ms**; >=45 ms and >50 ms shares no greater than Mobile, because Low removes shadows and additional lighting. This is a directional hypothesis, not a promised gain; the Android frame cap may dominate both. PSS is expected **150-900 MiB total**, **1-80 MiB Java**, **20-600 MiB native**, **10-300 MiB graphics** in either world arm; prior values were approximately **363/2/33/31 MiB**. Low graphics PSS is expected no greater than Mobile. These broad predictions are not release thresholds.
- Control: each quality window has its own **3-minute character-picker control (6 samples)** before its **10-minute world arm (20 samples)**, same process, guest, APK and portrait geometry. Mobile versus Low changes one intended variable, quality. The order is fixed Mobile then Low, with a process restart and window gap; thermal, server population/combat, time/order, cache and warm-up differences remain potential confounders. No causal optimisation claim without repeat variance.
- Absolute bounds: physical refresh expected about **60 Hz**, presentation minimum **15.67 ms** (16.67 ms minus 1 ms tolerance). Memory categories are nonnegative and no larger than total. Six control and twenty world samples at **30 s host-monotonic deadlines**; world duration at least **600 s**. Positive Unity SurfaceView timestamps prove a zero HWUI reading is not zero rendering. Stable process within each window; portrait lock/display rotation checks start/mid/end of both arms; status world-start/mid/end must have >=1 player and increasing uptime. Equal population is required for an unconfounded quality comparison; any mismatch is explicitly graded.
- Sampler exclusion: SurfaceFlinger latency read FIRST, immediately latency-clear, then all other phone commands. Every sample needs **quiet gap > retained timestamp span + 1 s** using the independently logged last non-SurfaceFlinger command. Exclude failed samples, never silently pool them. No external phone commands during a sampler arm.
- Setup and thermal: parent deployment freeze and sequential device ownership, two separately approved windows, each START-END **<30 minutes**, aim <=22 minutes. Save/restore exact `stay_on_while_plugged_in`, `accelerometer_rotation`, `user_rotation` including absent/null settings. Wake and input through adb only. Relock portrait after launch and after entering the world because Samsung resets autorotation. Thermalservice and battery temperature at each window start/end; unavailable thermal sensors mean throttling is unknown. Host free RAM >=4 GiB; no local Unity player, Docker or SSH.
- Window A: install verified APK with `-r`, monkey launch, relock, guest login/existing character, confirm Mobile in Settings when reachable, picker control, Play, relock, stationary world, separate 20 s Perfetto, set/persist Low, force-stop and exact restoration. Window B: launch/relock, verify persisted Low in Settings, same picker/world procedure, separate Perfetto, restore Mobile, force-stop and exact restoration. Settings is a HUD screen: if it cannot be inspected at the picker, log the observed startup and inspect the selection before world sampling, explicitly recording this ordering limitation. Do not add a preparatory world/login cycle or alter game data to conceal it. Missing Low still permits Mobile and is reported as a blocked comparison.
- Attribution: Perfetto only AFTER analysed world arms. Request sched_switch/wakeup, CPU frequency/idle, GPU frequency/fences if supported, gfx/view/input/sched/freq/hal, process stats and SurfaceFlinger frame timeline, app-filtered atrace. Raw trace contains unrelated processes: retain only outside the repository. Export app-own thread running/runnable/sleeping breakdown and per-frame intervals, UnityMain CPU core/frequency, relevant SurfaceFlinger/HWC/GPU fence summaries. Name CPU main/render/GPU/compositor/frame pacing only when observed numbers support it; otherwise **not attributable**, with unavailable events/markers and reasons. Static frame-rate source is a hypothesis, not profiling evidence.
- Source finding before GO: the exact client SHA has Mobile and Low enabled on Android, but no quality-application log in `SettingsRuntime`/`SettingsViewModel`. Retain picked-element/entry logs and visible selection/persistence evidence; explicitly report the absent requested quality line. `FrameRateCap` sets `Application.targetFrameRate=-1` by default and logs vSyncCount; on mobile this can select Unity's default 30 fps rather than an uncapped renderer. Verify runtime line before making a recommendation.
- Run IDs: **`perf-a-20261227-52094320270`** (Mobile), **`perf-b-20261227-52094320270`** (Low). Evidence: [`2026-12-27-android-perf-attribution/`](2026-12-27-android-perf-attribution/). Scripts copied/adapted from s36 valid attempt 2; original evidence untouched. Raw APK/screenshots/trace outside repository, filtered app-only evidence inside. No phone/cloud-status read before GO. No secrets, endpoint hosts, IPs, serials, user/character IDs, local user paths or unrelated package lists exported.

## Pre-use verification (before Window A GO)

At **2026-12-27T11:12:52.491Z**, build `52094320270` attempt 1 is **success**, exact develop SHA `e5bbe442d69eeeea3a185e27eee16ab8ac9960ad`. Artifact `IndieRPGMMOAdventure_0.5.0_21_development_android_apk` was downloaded into a new directory outside the repository. APK SHA-256 **`53c3b59da18ecb9803af257ffa9cb60fe4ef903d92605705166667cbd78e017e`**; package `com.cuvara.indierpgmmo`, version **0.5.0 / 21**, minimum SDK **26**, target SDK **36**. Aapt lists **armeabi-v7a and arm64-v8a**, ZIP inspection finds **6 native libraries per ABI**. Manifest has no debuggable/profileable flag, so this artifact is **not debuggable**; the actual Release/Development player declaration remains to be captured after GO.

Allowlisted build excerpts confirm baked `cloud-test`, status URL check passed, server key supplied **True**, TLS pin supplied **True**, transport key supplied **False**, SGL identity match. Only booleans and technical metadata are retained. Client Netcode **v0.57.1**, exact resolved hash `54a076d2e2c365add895b7e0be7286235eedb542`, protocol Current **3**; latest successful develop CD `52065007091`, server `5ee299be4c2496bc8257703fd06ccfe737394555`, exact-SHA supported range **2..3**. No active/newer CD was observed. Free RAM **12,709,216 KiB (12.12 GiB)**; local Unity player/Docker/SSH count **0**, checked root Unity lock count **0**. Device touched **false**, cloud `/status` reads **0**.

Offline instrument preparation: official Perfetto Python **0.60.0**, pinned Windows trace processor **v60.0** downloaded outside the repository and verified against upstream SHA-256 `3227674c9abb7338a6e2480dc887b09bb0d9dc8fd7a4ec840c8684e747327f4e`. Processor startup succeeds; **20,000 ms / 4-source** config parses, **13/13** analysis SQL queries compile against an empty trace (availability/syntax only), **10/10** Python scripts parse, **2/2** source JSON documents parse; **0 privacy findings across 16 text files**. Test suites are **NOT_RUN** under this implementation spec. Record and scripts are ready; phone and cloud-status steps await explicit Window A GO.

## Device-access diagnostic (first Window A approval)

GO `msg_a2d2ad2bca1f` authorized parent FREEZE ON, START **2026-12-27T11:14:00Z**, hard stop **11:44:00Z**. Two SDK `adb devices` enumerations during that approval reported **0 device entries**; the state-only confirmation at **11:15:38.837Z** had no device states. Consequently no SM-A025F serial could be selected and no input could be delivered. This access attempt is **FAIL-blocked**, not a frame-time observation. The wrapper's subsequent start could not load a private serial configuration and executed no phone command. One separate inline Python diagnostic had a host-only PowerShell quoting error; the corrected PowerShell enumeration independently confirmed zero attached devices.

No phone settings were read or changed, no APK installed or app launched, and no cloud `/status` request made. There was no changed setting to restore; app-stop verification was unavailable because the phone was absent. **PERF WINDOW A END 2026-12-27T11:15:38Z** was sent immediately in `msg_5893a6540a03`. The coordinator confirmed absence of an Android USB device in `msg_9eaa180a8fe5`, escalated it, and instructed this worker to retain the build/record/scripts, leave both arms pending and wait for a new GO. Diagnostic evidence: [`mobile/access-attempt-1.json`](2026-12-27-android-perf-attribution/mobile/access-attempt-1.json). No performance zero or attribution claim is inferred from this absence.

## Measured results

### Verified build and contract objects

Client build **e5bbe442d69eeeea3a185e27eee16ab8ac9960ad**, run **52094320270**, conclusion **success**, attempt **1**; APK SHA-256 **53c3b59da18ecb9803af257ffa9cb60fe4ef903d92605705166667cbd78e017e**. Both ABIs are present; native libraries: **6 ARMv7 / 6 ARM64**. Manifest debuggable: **False**. Actual player declaration is retained in each window's app log.

Server CD **52065007091 / 5ee299be4c2496bc8257703fd06ccfe737394555**, success; client protocol **3** is inside server range **2..3**. Netcode resolved hash **54a076d2e2c365add895b7e0be7286235eedb542**. Host free RAM **12.12 GiB**; local player/Docker/SSH count **0**; pre-GO cloud-status reads **0**.

Aapt filtered badging:

```text
package: name='com.cuvara.indierpgmmo' versionCode='21' versionName='0.5.0' platformBuildVersionName='16' platformBuildVersionCode='36' compileSdkVersion='36' compileSdkVersionCodename='16'
sdkVersion:'26'
targetSdkVersion:'36'
application-label:'IndieRPGMMOAdventure'
native-code: 'arm64-v8a' 'armeabi-v7a'
```

All cadence quantiles pool within-sample intervals only. PSS columns are medians of point readings.

| Metric | Mobile picker | Mobile world | Low picker | Low world |
|---|---:|---:|---:|---:|
| Median ms | 33.42 | 33.44 | 33.34 | 33.37 |
| Mean ms | 33.32 | 38.60 | 33.34 | 35.68 |
| p90 ms | 50.08 | 50.14 | 33.62 | 49.98 |
| p99 ms | 50.33 | 50.37 | 50.19 | 50.31 |
| Maximum ms | 50.47 | 50.53 | 50.38 | 50.56 |
| >=45 ms % | 26.20 | 31.55 | 3.99 | 14.36 |
| >50 ms % | 16.49 | 19.91 | 2.80 | 9.68 |
| TOTAL PSS MiB | 349.80 | 364.28 | 347.34 | 362.69 |
| Java PSS MiB | 2.54 | 2.33 | 2.59 | 2.60 |
| Native PSS MiB | 35.41 | 31.62 | 34.66 | 36.16 |
| Graphics PSS MiB | 28.48 | 31.45 | 28.11 | 31.14 |

### Mobile window

Run `perf-a-20261227-52094320270`: **VALID** for retained cadence/PSS sampling; START 2026-12-27T12:17:00Z, hard stop 2026-12-27T12:47:00Z, END 2026-12-27T12:37:29.620+00:00; duration **1229.620 s**. Cleanup: app stopped **True**, exact restoration **True**.

| UTC | Event |
|---|---|
| 2026-12-27T12:17:00Z | Parent FREEZE GO START; hard stop 2026-12-27T12:47:00Z |
| 2026-12-27T12:22:11.383+00:00 | control sampling starts |
| 2026-12-27T12:25:13.499+00:00 | control sampling ends |
| 2026-12-27T12:26:00.462+00:00 | world sampling starts |
| 2026-12-27T12:36:03.515+00:00 | world sampling ends |
| 2026-12-27T12:36:28.688+00:00 | Separate post-world Perfetto starts |
| 2026-12-27T12:36:51.463+00:00 | Trace retained privately; capture completes |
| 2026-12-27T12:37:29.620+00:00 | App stopped and settings restored; window END |

| Arm | Duration s | Samples | Non-overlap | Absolute bounds | Cadence min/max s |
|---|---:|---:|---:|---:|---:|
| control | 182.116 | 6 | 6 | 6 | 29.999602 / 30.000305 |
| world | 603.053 | 20 | 20 | 20 | 29.998630 / 30.001237 |

| Status point | UTC | Players | Enemies | Entities | Uptime s |
|---|---|---:|---:|---:|---:|
| status-start.json | 2026-12-27T12:18:33.379+00:00 | 0 | 6 | 6 | 22462 |
| status-world-start.json | 2026-12-27T12:26:02.758+00:00 | 1 | 75 | 76 | 22912 |
| status-world-mid.json | 2026-12-27T12:31:04.615+00:00 | 1 | 75 | 76 | 23213 |
| status-world-end.json | 2026-12-27T12:36:03.514+00:00 | 1 | 75 | 76 | 23512 |

#### Per-sample readings

| Arm/sample | UTC | Frames | Median ms | p90 ms | p99 ms | >=45 ms % | >50 ms % | PSS MiB | Java MiB | Native MiB | Graphics MiB | Quiet s | Span s | Included |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| control/01 | 12:22:41.384Z | 126 | 33.39 | 50.07 | 50.34 | 22.40 | 14.40 | 346.05 | 2.39 | 35.38 | 28.48 | 28.72 | 4.17 | yes |
| control/02 | 12:23:11.384Z | 127 | 33.36 | 50.14 | 50.38 | 25.40 | 19.84 | 349.79 | 2.57 | 35.40 | 28.48 | 29.09 | 4.20 | yes |
| control/03 | 12:23:41.384Z | 126 | 33.44 | 50.12 | 50.27 | 25.60 | 16.80 | 349.80 | 2.54 | 35.41 | 28.48 | 29.15 | 4.15 | yes |
| control/04 | 12:24:11.384Z | 126 | 33.40 | 50.09 | 50.35 | 29.60 | 19.20 | 349.85 | 2.54 | 35.41 | 28.48 | 28.72 | 4.17 | yes |
| control/05 | 12:24:41.384Z | 127 | 33.45 | 50.05 | 50.20 | 26.19 | 15.08 | 349.87 | 2.54 | 35.41 | 28.48 | 29.16 | 4.22 | yes |
| control/06 | 12:25:11.384Z | 126 | 33.43 | 50.05 | 50.28 | 28.00 | 13.60 | 348.82 | 2.51 | 35.43 | 28.48 | 29.14 | 4.15 | yes |
| world/01 | 12:26:30.462Z | 126 | 33.56 | 50.22 | 50.39 | 47.20 | 30.40 | 363.74 | 2.59 | 35.91 | 31.32 | 28.21 | 5.15 | yes |
| world/02 | 12:27:00.462Z | 126 | 33.42 | 50.12 | 50.37 | 31.20 | 19.20 | 363.69 | 2.35 | 34.45 | 31.38 | 29.12 | 4.82 | yes |
| world/03 | 12:27:30.463Z | 126 | 33.70 | 50.17 | 50.42 | 49.60 | 24.80 | 364.35 | 2.34 | 31.73 | 31.41 | 29.12 | 5.20 | yes |
| world/04 | 12:28:00.462Z | 126 | 33.41 | 50.13 | 50.35 | 31.20 | 20.80 | 364.38 | 2.35 | 31.74 | 31.41 | 29.13 | 4.82 | yes |
| world/05 | 12:28:30.462Z | 126 | 33.41 | 50.11 | 50.41 | 25.60 | 17.60 | 363.04 | 2.35 | 31.73 | 31.41 | 29.13 | 4.70 | yes |
| world/06 | 12:29:00.462Z | 127 | 49.83 | 50.21 | 50.46 | 59.52 | 33.33 | 363.59 | 2.35 | 31.72 | 31.41 | 29.15 | 5.45 | yes |
| world/07 | 12:29:30.462Z | 126 | 33.36 | 49.96 | 50.23 | 12.80 | 8.80 | 364.48 | 2.33 | 31.71 | 31.42 | 29.13 | 4.43 | yes |
| world/08 | 12:30:00.462Z | 126 | 33.45 | 50.10 | 50.51 | 29.60 | 16.80 | 364.52 | 2.33 | 31.72 | 31.43 | 29.16 | 4.78 | yes |
| world/09 | 12:30:30.463Z | 126 | 33.56 | 50.24 | 50.37 | 42.40 | 24.80 | 364.54 | 2.33 | 31.72 | 31.43 | 29.13 | 5.05 | yes |
| world/10 | 12:31:00.462Z | 126 | 33.44 | 50.19 | 50.47 | 36.00 | 24.00 | 363.66 | 2.33 | 31.72 | 31.44 | 29.12 | 4.92 | yes |
| world/11 | 12:31:30.463Z | 126 | 33.47 | 50.09 | 50.39 | 35.20 | 23.20 | 364.19 | 2.33 | 31.53 | 31.46 | 27.42 | 4.90 | yes |
| world/12 | 12:32:00.462Z | 126 | 33.41 | 50.07 | 50.27 | 27.20 | 16.80 | 364.80 | 2.32 | 31.41 | 31.46 | 29.13 | 4.73 | yes |
| world/13 | 12:32:30.462Z | 126 | 33.41 | 50.10 | 50.33 | 26.40 | 18.40 | 364.89 | 2.32 | 31.41 | 31.48 | 29.12 | 4.72 | yes |
| world/14 | 12:33:00.462Z | 126 | 33.41 | 50.04 | 50.31 | 24.00 | 16.00 | 363.52 | 2.32 | 31.41 | 31.48 | 29.14 | 4.67 | yes |
| world/15 | 12:33:30.462Z | 126 | 33.41 | 50.14 | 50.37 | 25.60 | 19.20 | 363.99 | 2.32 | 31.41 | 31.48 | 29.13 | 4.70 | yes |
| world/16 | 12:34:00.462Z | 126 | 33.36 | 33.74 | 50.24 | 9.60 | 6.40 | 364.34 | 2.32 | 31.41 | 31.48 | 29.12 | 4.37 | yes |
| world/17 | 12:34:30.464Z | 126 | 33.40 | 49.98 | 50.32 | 15.20 | 9.60 | 364.45 | 2.32 | 31.41 | 31.48 | 29.12 | 4.48 | yes |
| world/18 | 12:35:00.462Z | 126 | 33.36 | 50.14 | 50.33 | 26.40 | 19.20 | 364.43 | 2.31 | 31.41 | 31.48 | 29.12 | 4.72 | yes |
| world/19 | 12:35:30.462Z | 126 | 33.50 | 50.23 | 50.35 | 40.80 | 27.20 | 363.88 | 2.32 | 31.39 | 31.48 | 29.16 | 5.02 | yes |
| world/20 | 12:36:00.462Z | 126 | 33.45 | 50.20 | 50.32 | 35.20 | 21.60 | 364.23 | 2.30 | 31.41 | 31.48 | 29.15 | 4.90 | yes |

### Low window

Run `perf-b-20261227-52094320270`: **VALID** for retained cadence/PSS sampling; START 2026-12-27T12:42:35Z, hard stop 2026-12-27T13:12:35Z, END 2026-12-27T13:00:25.624+00:00; duration **1070.624 s**. Cleanup: app stopped **True**, exact restoration **True**.

| UTC | Event |
|---|---|
| 2026-12-27T12:42:35Z | Parent FREEZE GO START; hard stop 2026-12-27T13:12:35Z |
| 2026-12-27T12:44:39.782+00:00 | control sampling starts |
| 2026-12-27T12:47:41.850+00:00 | control sampling ends |
| 2026-12-27T12:49:10.134+00:00 | world sampling starts |
| 2026-12-27T12:59:13.227+00:00 | world sampling ends |
| 2026-12-27T12:59:28.136+00:00 | Separate post-world Perfetto starts |
| 2026-12-27T12:59:50.874+00:00 | Trace retained privately; capture completes |
| 2026-12-27T13:00:25.624+00:00 | App stopped and settings restored; window END |

| Arm | Duration s | Samples | Non-overlap | Absolute bounds | Cadence min/max s |
|---|---:|---:|---:|---:|---:|
| control | 182.068 | 6 | 6 | 6 | 29.999289 / 30.001179 |
| world | 603.094 | 20 | 20 | 20 | 29.994711 / 30.005137 |

| Status point | UTC | Players | Enemies | Entities | Uptime s |
|---|---|---:|---:|---:|---:|
| status-start.json | 2026-12-27T12:43:30.434+00:00 | 0 | 6 | 6 | 23959 |
| status-world-start.json | 2026-12-27T12:49:12.126+00:00 | 1 | 75 | 76 | 24301 |
| status-world-mid.json | 2026-12-27T12:54:13.079+00:00 | 1 | 75 | 76 | 24602 |
| status-world-end.json | 2026-12-27T12:59:13.226+00:00 | 1 | 75 | 76 | 24902 |

#### Per-sample readings

| Arm/sample | UTC | Frames | Median ms | p90 ms | p99 ms | >=45 ms % | >50 ms % | PSS MiB | Java MiB | Native MiB | Graphics MiB | Quiet s | Span s | Included |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| control/01 | 12:45:09.782Z | 126 | 33.34 | 33.61 | 49.98 | 3.20 | 0.80 | 344.74 | 4.17 | 34.64 | 28.11 | 28.69 | 4.17 | yes |
| control/02 | 12:45:39.783Z | 126 | 33.35 | 33.59 | 50.11 | 2.40 | 1.60 | 347.30 | 2.63 | 34.66 | 28.11 | 29.12 | 4.17 | yes |
| control/03 | 12:46:09.783Z | 126 | 33.34 | 33.69 | 50.23 | 5.60 | 5.60 | 347.33 | 2.59 | 34.68 | 28.11 | 29.10 | 4.17 | yes |
| control/04 | 12:46:39.782Z | 127 | 33.34 | 33.57 | 50.18 | 3.17 | 2.38 | 347.35 | 2.59 | 34.66 | 28.11 | 28.73 | 4.20 | yes |
| control/05 | 12:47:09.783Z | 126 | 33.34 | 33.66 | 50.22 | 5.60 | 3.20 | 347.37 | 2.59 | 34.66 | 28.11 | 29.12 | 4.17 | yes |
| control/06 | 12:47:39.782Z | 126 | 33.35 | 33.63 | 50.12 | 4.00 | 3.20 | 347.41 | 2.59 | 34.64 | 28.11 | 29.13 | 4.17 | yes |
| world/01 | 12:49:40.134Z | 126 | 33.36 | 49.87 | 50.28 | 11.20 | 8.80 | 361.32 | 2.80 | 36.77 | 30.85 | 28.48 | 4.40 | yes |
| world/02 | 12:50:10.134Z | 126 | 33.34 | 33.60 | 50.33 | 6.40 | 5.60 | 361.68 | 2.60 | 36.79 | 30.86 | 29.20 | 4.17 | yes |
| world/03 | 12:50:40.134Z | 126 | 33.38 | 49.90 | 50.11 | 12.00 | 8.80 | 362.18 | 2.60 | 36.79 | 30.97 | 29.17 | 4.42 | yes |
| world/04 | 12:51:10.135Z | 126 | 33.36 | 50.02 | 50.40 | 12.00 | 10.40 | 362.75 | 2.66 | 36.29 | 31.05 | 29.13 | 4.42 | yes |
| world/05 | 12:51:40.134Z | 126 | 33.34 | 49.98 | 50.28 | 12.80 | 8.80 | 362.73 | 2.59 | 36.30 | 31.07 | 29.16 | 4.43 | yes |
| world/06 | 12:52:10.134Z | 126 | 33.33 | 50.20 | 50.35 | 20.00 | 16.80 | 361.76 | 2.60 | 36.29 | 31.07 | 29.15 | 4.58 | yes |
| world/07 | 12:52:40.134Z | 126 | 33.34 | 33.51 | 33.61 | 0.00 | 0.00 | 362.12 | 2.60 | 36.16 | 31.11 | 29.13 | 4.17 | yes |
| world/08 | 12:53:10.134Z | 126 | 33.38 | 50.00 | 50.31 | 16.00 | 9.60 | 362.70 | 2.60 | 36.16 | 31.11 | 29.17 | 4.50 | yes |
| world/09 | 12:53:40.134Z | 126 | 33.40 | 49.86 | 50.29 | 14.40 | 7.20 | 362.77 | 2.60 | 36.16 | 31.13 | 29.15 | 4.47 | yes |
| world/10 | 12:54:10.134Z | 126 | 33.34 | 33.59 | 50.07 | 3.20 | 3.20 | 362.79 | 2.60 | 36.16 | 31.14 | 29.15 | 4.23 | yes |
| world/11 | 12:54:40.134Z | 126 | 33.34 | 33.58 | 49.96 | 1.60 | 0.80 | 362.09 | 2.60 | 36.15 | 31.14 | 27.51 | 4.20 | yes |
| world/12 | 12:55:10.134Z | 126 | 33.38 | 50.10 | 50.31 | 24.00 | 17.60 | 362.68 | 2.60 | 36.14 | 31.15 | 29.16 | 4.67 | yes |
| world/13 | 12:55:40.134Z | 126 | 33.39 | 49.82 | 50.18 | 12.80 | 5.60 | 363.13 | 2.60 | 36.15 | 31.15 | 29.16 | 4.43 | yes |
| world/14 | 12:56:10.134Z | 126 | 33.37 | 50.10 | 50.35 | 25.60 | 16.00 | 363.10 | 2.60 | 36.12 | 31.15 | 29.12 | 4.70 | yes |
| world/15 | 12:56:40.134Z | 126 | 33.39 | 50.07 | 50.27 | 20.80 | 14.40 | 363.11 | 2.60 | 36.13 | 31.15 | 29.15 | 4.60 | yes |
| world/16 | 12:57:10.134Z | 126 | 33.39 | 49.94 | 50.21 | 13.60 | 8.00 | 361.97 | 2.60 | 36.14 | 31.15 | 29.13 | 4.45 | yes |
| world/17 | 12:57:40.134Z | 126 | 33.46 | 50.14 | 50.34 | 33.60 | 22.40 | 362.54 | 2.59 | 36.14 | 31.15 | 29.12 | 4.87 | yes |
| world/18 | 12:58:10.139Z | 126 | 33.35 | 33.58 | 50.25 | 3.20 | 1.60 | 362.87 | 2.59 | 36.13 | 31.15 | 29.12 | 4.22 | yes |
| world/19 | 12:58:40.134Z | 126 | 33.35 | 33.67 | 50.18 | 8.80 | 5.60 | 362.88 | 2.60 | 36.14 | 31.15 | 29.17 | 4.35 | yes |
| world/20 | 12:59:10.134Z | 126 | 33.42 | 50.12 | 50.35 | 35.20 | 22.40 | 361.70 | 2.60 | 36.14 | 31.17 | 29.08 | 4.90 | yes |

## Attribution and verdicts

See the evidence-derived interpretation below; no cause is inferred solely from presentation intervals.

### Mobile post-arm trace

Trace **20.011932 s**; frame source: SurfaceFlinger actual-present timestamps in trace tail; MONOTONIC clock-snapshot aligned. App FrameTimeline rows **0**, Choreographer rows **0**, app thread-state rows **128546**, app CPU slices **46583**, positive data-loss statistics **0**.

| Frame class | Intervals | Group | Median running ms | Median runnable ms | Median sleeping/blocked ms |
|---|---:|---|---:|---:|---:|
| under45ms | 84 | UnityMain | 13.765 | 0.541 | 19.063 |
| under45ms | 84 | render | 7.712 | 1.593 | 23.874 |
| under45ms | 84 | Job.Worker | 2.896 | 10.260 | 219.837 |
| atleast45ms | 26 | UnityMain | 30.332 | 1.206 | 18.682 |
| atleast45ms | 26 | render | 19.043 | 3.046 | 27.218 |
| atleast45ms | 26 | Job.Worker | 5.279 | 22.254 | 323.605 |

Groups sum app-owned threads; Job.Worker totals may exceed the wall interval. CPU scheduling time is not a Unity method or GPU duration.

| Native graphics operation (wall time) | Count | Median ms | p90 ms | p99 ms | Maximum ms |
|---|---:|---:|---:|---:|---:|
| GPU completion helper wait | 528 | 37.273 | 37.650 | 37.948 | 39.589 |
| Vulkan present call | 528 | 23.221 | 26.721 | 28.854 | 29.442 |
| Vulkan submit call | 529 | 0.404 | 0.837 | 2.030 | 2.844 |
| render fence wait | 528 | 21.276 | 25.038 | 27.311 | 28.105 |

These operations overlap/nest; fence and helper waits include queued work and synchronization, and are not pure GPU execution durations.

| Frame class | Native operation overlap | Median ms | p90 ms |
|---|---|---:|---:|
| under45ms | GPU completion helper wait | 33.147 | 33.426 |
| under45ms | Vulkan present call | 22.607 | 25.957 |
| under45ms | Vulkan submit call | 0.384 | 0.857 |
| under45ms | render fence wait | 20.877 | 24.548 |
| atleast45ms | GPU completion helper wait | 49.914 | 50.251 |
| atleast45ms | Vulkan present call | 23.095 | 26.890 |
| atleast45ms | Vulkan submit call | 0.739 | 1.142 |
| atleast45ms | render fence wait | 21.123 | 24.819 |

| App thread | Running ms | Runnable ms | Sleeping/blocked ms |
|---|---:|---:|---:|
| Unity Main Thre | 9852.207 | 515.636 | 9423.305 |
| UnityGfxDeviceW | 5701.842 | 1308.497 | 12779.636 |
| Job.Worker 2 | 478.597 | 1436.145 | 17874.462 |
| Job.Worker 1 | 474.414 | 1509.310 | 17805.422 |
| Thread-4 | 309.302 | 315.509 | 19181.881 |
| Job.Worker 3 | 224.007 | 1045.927 | 18518.981 |
| Job.Worker 4 | 212.316 | 996.203 | 18580.421 |
| Thread-11 | 177.178 | 359.830 | 19237.796 |
| Thread-10 | 175.024 | 308.810 | 19219.962 |
| Job.Worker 5 | 167.203 | 831.443 | 18790.258 |

| Unity main CPU | Frequency kHz | Running ms |
|---:|---:|---:|
| 5 | 1036800.0 | 1017.042 |
| 4 | 652800.0 | 1001.641 |
| 4 | 1036800.0 | 934.023 |
| 6 | 1036800.0 | 882.734 |
| 7 | 1036800.0 | 872.635 |
| 5 | 652800.0 | 847.591 |
| 7 | 652800.0 | 649.907 |
| 6 | 652800.0 | 592.080 |
| 4 | 1401600.0 | 561.797 |
| 5 | 1401600.0 | 552.996 |

| System pipeline | Category | Slices | Aggregate ms (may nest) | Max slice ms |
|---|---|---:|---:|---:|
| HWC | composition | 1058 | 599.823 | 1.133 |
| HWC | other pipeline slices | 1587 | 502.525 | 0.989 |
| HWC | present | 529 | 218.330 | 0.829 |
| SurfaceFlinger | other pipeline slices | 27485 | 5434.206 | 6.135 |
| SurfaceFlinger | present | 3174 | 4167.380 | 4.042 |
| SurfaceFlinger | vsync | 3493 | 3726.849 | 8.067 |
| SurfaceFlinger | composition | 4761 | 3221.041 | 2.229 |
| SurfaceFlinger | other wait | 1144 | 751.408 | 1.645 |
| SurfaceFlinger | fence wait/completion | 2124 | 637.358 | 2.189 |
| SurfaceFlinger | acquire | 529 | 4.025 | 0.124 |

GPU frequency counter groups **0**; unavailable queries **0**; positive producer/parser error statistics **1**. Per-frame main CPU placement matches scheduler running time **110/110** and main-state coverage matches interval wall time **110/110**, tolerance **0.001 ms**. Per-frame CPU/frequency placements are retained in `perfetto-app-frames.jsonl`. App-specific fence waits are reported above; GPU execution and a unique critical path require stronger instrumentation.

Positive overwrite/discard statistics **0**. System display FrameTimeline categories (system-wide; no app-frame identification):

| Jank type | Present type | Count | Maximum slice ms |
|---|---|---:|---:|
| Display HAL | Late Present | 534 | 49.191 |

### Low post-arm trace

Trace **20.014088 s**; frame source: SurfaceFlinger actual-present timestamps in trace tail; MONOTONIC clock-snapshot aligned. App FrameTimeline rows **0**, Choreographer rows **0**, app thread-state rows **125693**, app CPU slices **44299**, positive data-loss statistics **0**.

| Frame class | Intervals | Group | Median running ms | Median runnable ms | Median sleeping/blocked ms |
|---|---:|---|---:|---:|---:|
| under45ms | 107 | UnityMain | 14.951 | 1.003 | 17.353 |
| under45ms | 107 | render | 7.872 | 1.538 | 23.876 |
| under45ms | 107 | Job.Worker | 2.302 | 8.415 | 222.572 |
| atleast45ms | 0 | UnityMain | N/A | N/A | N/A |
| atleast45ms | 0 | render | N/A | N/A | N/A |
| atleast45ms | 0 | Job.Worker | N/A | N/A | N/A |

Groups sum app-owned threads; Job.Worker totals may exceed the wall interval. CPU scheduling time is not a Unity method or GPU duration.

| Native graphics operation (wall time) | Count | Median ms | p90 ms | p99 ms | Maximum ms |
|---|---:|---:|---:|---:|---:|
| GPU completion helper wait | 597 | 31.957 | 33.385 | 33.924 | 34.962 |
| Vulkan present call | 597 | 5.596 | 23.610 | 25.633 | 26.333 |
| Vulkan submit call | 597 | 0.374 | 0.556 | 1.035 | 2.097 |
| render fence wait | 598 | 4.172 | 22.137 | 24.438 | 25.216 |

These operations overlap/nest; fence and helper waits include queued work and synchronization, and are not pure GPU execution durations.

| Frame class | Native operation overlap | Median ms | p90 ms |
|---|---|---:|---:|
| under45ms | GPU completion helper wait | 30.674 | 33.370 |
| under45ms | Vulkan present call | 1.636 | 3.589 |
| under45ms | Vulkan submit call | 0.448 | 0.582 |
| under45ms | render fence wait | 0.019 | 2.160 |
| atleast45ms | GPU completion helper wait | N/A | N/A |
| atleast45ms | Vulkan present call | N/A | N/A |
| atleast45ms | Vulkan submit call | N/A | N/A |
| atleast45ms | render fence wait | N/A | N/A |

| App thread | Running ms | Runnable ms | Sleeping/blocked ms |
|---|---:|---:|---:|
| Unity Main Thre | 8985.863 | 588.283 | 10352.912 |
| UnityGfxDeviceW | 4680.574 | 921.950 | 14340.519 |
| Job.Worker 2 | 368.791 | 1104.789 | 18422.339 |
| Job.Worker 1 | 367.732 | 1087.395 | 18441.226 |
| Thread-4 | 321.403 | 206.260 | 19395.794 |
| Job.Worker 3 | 175.573 | 865.834 | 18854.326 |
| Thread-10 | 164.197 | 145.913 | 19580.928 |
| Thread-9 | 162.233 | 143.639 | 19526.563 |
| Job.Worker 4 | 156.872 | 851.551 | 18887.057 |
| Binder:20368_5 | 154.353 | 247.786 | 19367.871 |

| Unity main CPU | Frequency kHz | Running ms |
|---:|---:|---:|
| 5 | 1036800.0 | 1202.322 |
| 4 | 1036800.0 | 1111.597 |
| 7 | 1036800.0 | 995.873 |
| 6 | 1036800.0 | 881.683 |
| 5 | 1401600.0 | 783.532 |
| 6 | 1401600.0 | 780.997 |
| 4 | 1401600.0 | 681.269 |
| 7 | 1401600.0 | 651.308 |
| 4 | 1804800.0 | 259.551 |
| 5 | 1804800.0 | 250.129 |

| System pipeline | Category | Slices | Aggregate ms (may nest) | Max slice ms |
|---|---|---:|---:|---:|
| HWC | composition | 1197 | 583.541 | 1.080 |
| HWC | other pipeline slices | 1797 | 487.836 | 0.820 |
| HWC | present | 599 | 196.909 | 0.633 |
| SurfaceFlinger | other pipeline slices | 28362 | 5064.168 | 5.897 |
| SurfaceFlinger | present | 3591 | 4342.516 | 4.079 |
| SurfaceFlinger | composition | 5385 | 3371.679 | 2.034 |
| SurfaceFlinger | vsync | 2946 | 3215.181 | 7.275 |
| SurfaceFlinger | fence wait/completion | 2395 | 646.925 | 1.678 |
| SurfaceFlinger | other wait | 875 | 347.531 | 1.467 |
| SurfaceFlinger | acquire | 599 | 3.700 | 0.083 |

GPU frequency counter groups **0**; unavailable queries **0**; positive producer/parser error statistics **0**. Per-frame main CPU placement matches scheduler running time **107/107** and main-state coverage matches interval wall time **107/107**, tolerance **0.001 ms**. Per-frame CPU/frequency placements are retained in `perfetto-app-frames.jsonl`. App-specific fence waits are reported above; GPU execution and a unique critical path require stronger instrumentation.

Positive overwrite/discard statistics **1**. System display FrameTimeline categories (system-wide; no app-frame identification):

| Jank type | Present type | Count | Maximum slice ms |
|---|---|---:|---:|
| Display HAL | Late Present | 598 | 48.799 |
| None | On-time Present | 2 | 15.149 |

### Paired result and scope

**Both quality arms are VALID for the retained presentation/PSS observation.** Mobile is `perf-a-20261227-52094320270`; Low is `perf-b-20261227-52094320270`. Each has its own six-sample picker control and twenty-sample stationary `map_01` arm. Across both windows, **52/52 samples** pass absolute bounds, quiet-gap exclusion and independent operation-log proof; **12/12 analysed orientation checkpoints** prove locked portrait. There is one stable app PID per window, with the expected process restart between windows. The earlier zero-device access diagnostic is excluded in full.

Mobile world median/p90/p99/maximum are **33.439/50.137/50.374/50.527 ms**, >=45 ms **31.547%**, >50 ms **19.912%**, median TOTAL PSS **364.283 MiB**. Low world is **33.367/49.980/50.314/50.562 ms**, >=45 ms **14.360%**, >50 ms **9.680%**, median TOTAL PSS **362.688 MiB**. The raw >=45 ms difference is **-17.187 percentage points**; >50 ms is **-10.232 points**. Means are approximately **38.60 -> 35.68 ms**. These are observations of retained rings, not all frames during ten minutes and not a proven optimisation percentage or release threshold.

The controls matter: Mobile picker has >=45 ms **26.197%**, >50 ms **16.489%**, p90 **50.082 ms**; Low picker has **3.995%**, **2.796%**, p90 **33.619 ms**. Both picker means remain approximately **33.3 ms**, consistent with a 30 fps cap, while their distribution among vsync clusters changes. The world-minus-own-picker >=45 ms penalty is **+5.351 points** at Mobile and **+10.365 points** at Low. A raw reduction in long-interval share cannot by itself isolate world rendering, a quality effect, or startup/vsync phase. The fixed Mobile-then-Low order, one pair without repeat variance, differing warm-up and thermal history prevent a causal performance-release claim. The reviewed world screenshots also show different enemy positions and screen coverage despite equal counts: visible geometry/overdraw is not held constant. The **quality-only causal comparison is DEGRADED**, while the per-arm cadence/PSS observations remain VALID.

Mobile's registered cadence/share and PSS predictions are within their stated ranges. Low's cadence ranges, non-increasing long-interval shares and non-increasing Graphics PSS prediction are met observationally. Low Graphics PSS median is **31.145 MiB**, versus Mobile **31.453 MiB**. Native and Java buckets move differently and are not Unity managed-heap or GPU-allocation measurements. No maximum-frame budget was registered. HWUI provides **0 numeric frame rows** for all four arms, while SurfaceView provides **758/2521 Mobile picker/world** and **757/2520 Low picker/world** presentations; therefore the HWUI absence is not zero rendering. Quantiles pool **6504 within-sample intervals**; no interval crosses a ring boundary.

### Windows, population, thermal and restoration

| Object | Mobile | Low |
|---|---|---|
| Parent FREEZE GO START | 12:17:00Z | 12:42:35Z |
| Hard stop | 12:47:00Z | 13:12:35Z |
| Verified cleanup END | 12:37:29.620Z | 13:00:25.624Z |
| START-to-END duration | 1229.620 s / 20.494 min | 1070.624 s / 17.844 min |
| Picker duration | 182.116 s | 182.068 s |
| World duration | 603.053 s | 603.094 s |
| World start/mid/end population | 1 player / 75 enemies / 76 entities at all three | Same at all three |
| World respawns, start -> mid -> end | 2 -> 18 -> 35 | 42 -> 59 -> 75 |
| Battery temperature, window start -> end | 23.4 -> 27.0 degrees C | 25.6 -> 27.1 degrees C |
| Thermalservice | Status 0, HAL Ready false, no usable sensor temperatures | Same |
| Exact settings restored | stay-awake 7, accelerometer_rotation 1, user_rotation 0 | Same |
| App PID after force-stop | Absent | Absent |

END was reported immediately after each cleanup; the coordinator confirmed relay to the run lead. There were **4 allowlisted status reads per successful window**, all inside its GO. No phone or status operation occurred after either END. Server uptime increases across all checkpoints and windows; latest successful CD is unchanged in both host preflights. The public endpoint exposes neither deployed SHA nor protocol range: the successful exact-SHA CD/source, parent freeze and increasing uptime establish the contract inference. Combat/respawn state differs despite equal population. Thermal throttling remains **unknown**, not absent; the unavailable HAL cannot prove otherwise.

APK install in Mobile required a signature-conflict uninstall of only the measured package. The resulting fresh guest had no character; a measurement character was created through adb and reused at Low. Low resumed the same installed APK without reinstall or data reset; package install/update timestamps remain identical. Every worker UI input used adb; there was no owner click, joystick input, backend override, copied certificate, local player, Docker or SSH.

Settings visibly showed **Mobile selected** before Mobile world sampling. After its analysed arm, Low was selected and survived panel close/reopen. Low remained selected after the process restart and before Low world sampling. After the Low trace, Mobile was restored and survived another close/reopen before force-stop. The six reviewed Settings-only crops are listed in `visual-review.json`. Quality application emits **no runtime quality log** at this client SHA. The picker precedes the HUD-only Settings inspection; exact-SHA `SettingsEntryPoint.Start()` applies saved preferences before constructing the entry document. This source/UI evidence is explicit, and is not a direct runtime quality-index instrument.

### Attribution: observed costs, unique cause not established

**The strongest observed contributor is the client render/present path, including GPU-fence backpressure; a unique CPU, GPU or frame-pacing root cause is not attributable from these captures.** The tables above name the CPU and graphics costs rather than assigning presentation intervals to one subsystem without a matching critical path. Attribution instrumentation is **DEGRADED for root-cause identification**, for the source omissions and trace diagnostics below; this does not invalidate the separately collected cadence/PSS arms.

- The actual player is **Release / IL2CPP / armeabi-v7a**, and the manifest is not debuggable. The Development workflow name does not make a Unity Profiler connection possible for this player. There are no Unity CPU-phase/call-stack samples or app FrameTimeline/Choreographer slices to establish a Unity frame's start, end and dependency chain.
- In the approximately **20.012 s Mobile** trace, the main thread (`Unity Main Thre`) runs **9852.207 ms**, is runnable **515.636 ms**, and sleeps **9423.305 ms**; the graphics worker runs **5701.842 ms**, with **1308.497 ms runnable**. In the approximately **20.014 s Low** trace, main runs **8985.863 ms**, runnable **588.283 ms**, and sleeps **10352.912 ms**; graphics runs **4680.574 ms**, runnable **921.950 ms**. Job.Worker running/runnable/sleeping costs are separately retained per presentation interval. These CPU totals are not GPU execution or additive end-to-end frame durations.
- The render worker's **QueuePresentKHR** wall median falls **23.221 -> 5.596 ms**; its **waitForever** fence median falls **21.276 -> 4.172 ms**. The GPU-completion helper's wait median falls **37.273 -> 31.957 ms**, with p90 **37.650 -> 33.385 ms**; **528 Mobile / 597 Low** completed present calls were observed. These are concrete graphics synchronization costs, supporting render/present pressure as a contributor. Present, nested fence and asynchronous helper waits overlap and include queued work; none is a pure GPU execution-duration measurement.
- SurfaceFlinger actual-present timestamps are aligned to recorded MONOTONIC clock snapshots. In Mobile's retained trace tail, **26 of 110** intervals are >=45 ms. Main running median is **30.332 ms** in those intervals versus **13.765 ms** in the **84** shorter intervals; render running median is **19.043 vs 7.712 ms**. Low's retained trace tail has **107** shorter intervals and **0** >=45 ms intervals; unavailable long-frame costs are **N/A**, not zero. Thus Low's residual long frames from the ten-minute arm were not directly captured in that tail. Work inside a physical presentation interval can belong to adjacent pipelined engine frames, so these sums do not prove a single Unity-main-frame overrun.
- Per-frame main CPU core/frequency placement and thread-state coverage independently agree in **110/110 Mobile + 107/107 Low intervals**, tolerance **0.001 ms**. Frequency/core bins are reported above and in the frame JSONL; no thermal or CPU-governor cause is inferred from DVFS values alone. GPU frequency tracks are **unavailable** in both captures.
- Compositor evidence is not discriminative enough to name a compositor root cause: the system display FrameTimeline labels **534/534 Mobile** frames and **598/600 Low** frames `Display HAL / Late Present`, although Low's retained actual-present tail contains no >=45 ms interval. These are system display classifications, not app-frame markers or the same metric as presentation interval. SurfaceFlinger/HWC composition, present, acquire and fence slice costs are tabulated; they do not identify which app/driver/pacing dependency missed a phase.
- Positive data-loss-severity statistics are **0** in both traces, but this does not erase other diagnostics: Mobile reports **2 negative timestamps dropped** in one parser-error statistic; Low reports **1 traced chunk discarded**. The used tail's scheduler/coverage checks still pass, but complete trace/critical-path certainty is not claimed. These limitations accompany the source omissions and the post-arm, instrumented 20-second scope.

Raw traces remain outside the repository: Mobile **29,863,377 bytes**, SHA-256 `28d9d2ef1fc075ef3ec2118b0deb1ebf5dc45e81a49019a330a84da9df582d5d`; Low **30,883,312 bytes**, SHA-256 `59bd6f22f443b6fc667fb1bd641fe0ac6cd322014589423f0ceff0c69ed47ae2`. Only app-owned thread and system-pipeline summaries, queries and per-frame derived values are exported. One initial Mobile config was rejected before capture because Android 12 lacks `SysStatsConfig.cpufreq_period_ms`; the successful **three-source config is the same for both captures**. The rejected command remains in the operation journal.

### Recommended client follow-up and out-of-scope findings

**Candidate cheap client follow-up, not a confirmed fix:** runtime logs in both windows show `Application.targetFrameRate=-1`, `vSyncCount=0`; exact-SHA ProjectSettings has **`androidUseSwappy: 0`**. The source comment describes -1 as uncapped, but Unity's mobile default can be 30 fps, consistent with both picker means. Ask the client owner to make the Android target explicit at **30 fps**, preserve desktop behavior, and measure a single-variable optimized-frame-pacing/Swappy change before claiming it fixes the 50 ms cluster. This is a focused follow-up for the run lead before the stability gate, with the present/fence waits and control distributions as evidence; no client code or asset was changed here. A real Development/profileable build with Unity markers and GPU timing is the fallback if the pacing change does not establish the cause. Raising the cap to 60 fps is not supported by this measurement.

Source clarification discovered during attribution: Mobile/Low URP assets differ in **HDR 1 -> 0**, **render scale 0.8 -> 0.7**, and **main-light shadow support 1 -> 0**. However, both keep **additional-light rendering mode 1 and per-object limit 4**. The preregistered statement that Low removes additional lighting was an incorrect rationale for the URP asset; it is preserved above rather than rewritten after data. Legacy `pixelLightCount: 0` is not evidence that the URP additional-light path is disabled. Active additional-light count and individual render-feature cost were not instrumented, so disabling that path is not called a proven fix.

Other limitations/findings: one device, one ordered pair, fresh guest after signature conflict, unequal preparation/warm-up, thermal/order/combat confounders, retained rings rather than continuous ten-minute traces, PSS rather than allocations/leak evidence, and no server-capacity or performance-release budget claim. One host-only PowerShell JSON-array check falsely rejected an unchanged CD; a Python refresh confirmed it and >18 GiB free RAM before both arms. One wrapper flag-forwarding error occurred before sampling and was corrected before the complete control began. Analysis corrected this Unity version's main-thread name and a SQL category alias collision before producing the final summaries. No measured raw sample was rewritten, dropped or pooled across a failed quiet-gap proof.

### Verdicts

| Check / acceptance | Verdict | Evidence |
|---|---|---|
| Both quality arms VALID | **PASS, for sampled cadence/PSS** | 52/52 samples/bounds/quiet-gap/independent command proofs, 12/12 rotation checkpoints, one PID per window, 20 world samples and >=600 s each, same population, both exact cleanups within separate <30 min gates |
| Quality-only causal comparison | **DEGRADED** | Equal entity counts do not hold enemy positions, visible screen coverage, combat, temperature, startup phase or warm-up constant; one fixed-order pair with different picker distributions |
| Attribution named with evidence | **INCONCLUSIVE for a unique top cause** | Main/render CPU and native present/fence costs are named; missing Unity frame/phase and pure GPU-duration evidence, non-discriminative display flags, trace diagnostics and differing control distributions prevent choosing one root cause |
| Acceptance: Mobile vs Low numbers recorded | **PASS** | Both world and own-picker rows, PSS buckets, per-sample readings, run IDs, hashes and UTC timelines |
| Acceptance: top cause named or documented as not attributable with reasons | **PASS via documented not-attributable outcome** | Explicit candidate region, quantitative evidence and reasons above; no invented shader/system/GPU percentage |
| Settings persistence and final default restoration | **PASS for observed UI/source scope** | Low survives process restart; Mobile restored and retained after reopen; six reviewed panel crops, app stopped, exact OS settings restored |
| Performance release budget | **NOT EVALUATED** | No validated device budget or repeat variance was registered; expected ranges are hypotheses, not release thresholds |

### Evidence and validation

`evidence-files.txt` lists the retained files. `preflight.json`, allowlisted build excerpts, exact-SHA source review, tools provenance and both host preflights establish objects/contracts. Each quality directory contains the window, settings, rotation, thermal/app metadata, four allowlisted status responses, control/world samples and operation journal, derived cadence checks/tables, private-trace hash metadata, app/system Perfetto summaries/queries and per-frame CPU/frequency records. Six Settings-only crops and `visual-review.json` establish the visible selections; ten analysed picker/world screenshots were additionally reviewed privately for orientation and scene/overlay state. Full screenshots, APK, serial/character values and raw traces remain outside this repository; no full package dump or unrelated app list is exported.

Reproduction (repository root, `RPG_FACTORY_WORKSPACE` set to the workspace): `python -I -B backend/docs/measurements/2026-12-27-android-perf-attribution/analyze.py mobile low`; `python -I -B backend/docs/measurements/2026-12-27-android-perf-attribution/trace-analysis.py mobile` and `low` (private raw traces/tools required); `python -I -B backend/docs/measurements/2026-12-27-android-perf-attribution/finalize-record.py`; `python -I -B backend/docs/measurements/2026-12-27-android-perf-attribution/redact-evidence.py`. The privacy scanner reports syntax/JSON/JSONL counts and targeted/pattern checks. Pattern checks cannot prove absence of arbitrary secrets; exported pixels were separately reviewed. Literal cloud-key matching is not claimed from an environment without those values.

Test suites / `python -B "${PLUGIN_ROOT}/scripts/run-checks.py" --repo server --paths backend/docs/measurements/2026-12-27-android-perf-attribution.md backend/docs/measurements/README.md`: **NOT_RUN**, because the implementation spec reserves suites for the verification session. `${PLUGIN_ROOT}` denotes the configured rpg-factory plugin root, not a committed local user path. Only instrument analysis, syntax/parse/privacy checks and whitespace checks were run. No stage, stash, commit, merge or push was performed; the task lead owns integration.

### Final verification counts

Latest audit: **11/11 Python files**, **66/66 source JSON documents**, **861/861 JSONL records across 8 streams**, **0 syntax/parse errors**. Privacy: **113 text files**, **0 matches in all 13 categories**, including both targeted serial and character values. The audit output itself is excluded from its source-document count. **6/6 Settings crops** were visually reviewed and exported without source metadata; **10/10 analysed arm screenshots** were reviewed privately for orientation and scene/overlay state.

Official tool hash verified; compatible config **20000 ms / 3 sources**; **19/19 SQL queries** compile against an empty trace. The real traces additionally prove **217/217** frame-placement and main-state-coverage matches, not just query availability. All **52/52** sample bounds, quiet-gap proofs and independent journal checks pass. Whitespace audit covers all task text, including untracked files; `git diff --check` covers tracked changes; both report **0 errors**. Test suites remain **NOT_RUN** under the implementation spec.

Scope audit: **120 changed paths** = **118 evidence files** plus this record and its one index line; **0 outside-scope paths**, **0 staged task paths**, exact evidence inventory **True**, unexpected evidence types **0**. Branch remains `test/measure/s38-mvp-stability-gate-device-perf-attribution`.
