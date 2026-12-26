# Android frame-time and memory: SM-A025F, baked cloud-test build

Run id: `aft-20261226-51968822133`. **Ten-minute run completed; validity DEGRADED.** All 20 world samples and six picker samples were collected. World median/p90/p99 frame interval: **33.36 / 33.68 / 100.04 ms**; median process PSS: **367.25 MiB**. The picker/world comparison is confounded by a recorded orientation change. These are sampled presentation intervals, not a complete frame trace or a performance release gate.
The following claim, expectations and procedure were written before any phone interaction. Items marked "added after END" are post-run annotations.

## Measurement record (registered 2026-12-26, before START)

- Claim: this exact baked Android client can remain in populated `map_01` for ten minutes while its displayed frame intervals and process memory are sampled. This establishes a first observation for this device, not a performance release budget.
- Object: process `com.cuvara.indierpgmmo` on Samsung SM-A025F, Android 12, 32-bit userland; the same physical device used in J5 attempt 3. Android build run `51968822133`, attempt 2, client `2a7932826b103febab3d854a16f32552dd806316`, APK SHA-256 `2018e4759643e495b210a21e999952fd0fb10afcce25b761e0a8adb8a1958a70`; cloud-test profile, `map_01`, one stationary player. Window and arm timestamps are in the UTC timeline below.
- Metrics: displayed frame-interval median/p90/p99 (ms), frame count in each retained sample, janky interval share (%); `dumpsys meminfo` TOTAL PSS, Java Heap, Native Heap and Graphics PSS (KiB, converted to MiB by dividing by 1024); HWUI frame count and any Unity FPS log lines. Jank here means interval **>50 ms**, 1.5 times the expected 33.3 ms interval; Android HWUI's own jank statistic is a different metric.
- Expected frame interval: median approximately **33.3 ms** (working range 30–36 ms), p90 **33.3–66.7 ms**, p99 **33.3–133.3 ms**, janky share **0–10%**. J5's same-build `[FrameRateCap] targetFrameRate = -1 (vSyncCount = 0)` implies Unity's Android default of 30 fps, not an uncapped desktop render loop. The upper quantiles allow one to three missed 30-fps deadlines on this low-end device. These are registered hypotheses, not a previously validated device budget; misses will be reported without inventing a release threshold.
- Expected memory: total PSS **150–900 MiB**, Java Heap PSS **5–80 MiB**, Native Heap PSS **50–600 MiB**, Graphics PSS **10–300 MiB** in world. Reason: an IL2CPP Unity runtime and world assets should dominate native/graphics memory, with a smaller Android Java shell. No earlier memory baseline exists for this build/device; these intentionally broad hypotheses can be contradicted by the measurements. Picker memory is expected to be no higher than world memory because the world assets and snapshot-driven entities are absent.
- Absolute bounds: display refresh expected **60 Hz**, hence displayed frame intervals cannot physically be below approximately **16.7 ms** (allow 1 ms timestamp tolerance after verifying display mode). Memory PSS categories and total must be nonnegative and category values must not exceed total. Three control minutes at 30 s give **6 samples**; ten world minutes at 30 s give **20 samples**. Duration and cadence use host monotonic time; UTC labels correlate evidence, not rates.
- Control arm: **3 minutes at the character picker after guest login**, immediately before **10 minutes in world**. Exactly one experimental condition changes: client state (picker to `map_01`). Same phone, APK, process/session, network, commands and 30 s cadence. State change includes rendering and snapshot processing together, so the pair cannot separate their individual CPU/GPU/network costs. Stand still in both arms; no joystick input. Loading/join time between arms is excluded.
- Setup: server `f5b05e609e0db3f84978e1eaee01bcc908e58f99`, CD run `51964962519` (success), protobuf, KCP/UDP, baked TLS pins, sealed session; transport key absent by design. Client Netcode v0.57.1 resolves to `54a076d2e2c365add895b7e0be7286235eedb542`, `WireProtocolVersion.Current = 3`; server `[MinSupportedProtocolVersion, WireProtocolVersion] = [2, 3]`. Read public HTTPS `/status` with the documented content hostname as SNI for simulation rates, entities, enemies and players. No SSH or infrastructure mutation.
- Host load: preflight at 17:13:17Z found **6.68 GiB free RAM** of 31.78 GiB, above the required 4 GiB; no local Unity player is started, so `unity-test.lock` is not acquired. No local Docker. Other host workload is uncontrolled; Android rendering is on the phone. Recent server CD runs were complete at preflight; the task/run leads must freeze deployment for the device window.
- Window gate: no phone action before the task lead's GO and START UTC; total START–END must remain under **30 minutes**. The general VM access restriction is preserved: the preflight `/status` request is deferred to the start of the coordinated window rather than assumed to be separately authorized. That request will precede installation. No owner clicks or touches are required; all input uses adb.
- Run id / evidence: `aft-20261226-51968822133`, [`2026-12-26-android-device-frametime/`](2026-12-26-android-device-frametime/). Expectations are retained unchanged after sampling.
- Measured (added after END): completed, as recorded below; the registered expectations above are unchanged.
- Validity rule: a server deployment/restart or loss of the world session invalidates the world arm. Missing Unity frame data must not be reported as zero frame time. Actual validity (added after END) is DEGRADED for the limitations below.
- Attribution (added after END): the picker/world delta describes combined client rendering, world simulation, snapshots and their allocations. SurfaceFlinger gives presentation cadence, not CPU or GPU execution time. Memory is process PSS, not managed GC allocation or server memory. No bandwidth or network-latency claim follows.

## Instrument and procedure

Host-only scripts [`preflight.py`](2026-12-26-android-device-frametime/preflight.py) and [`capture.py`](2026-12-26-android-device-frametime/capture.py) retain redacted evidence. No file, certificate, profile override or backend flag is sent to the phone. The APK is downloaded into a newly created empty temporary directory outside the repository.

After GO, capture model/ABI/display, original USB-stay-awake value, device timezone and thermal/battery state. Use `adb install -r`, `monkey`, guest login, and pick the existing character or create one if necessary. Only the package under test may be uninstalled if its signature conflicts. Keep the phone awake using `svc power stayon usb`, restoring its exact previous setting afterward. No other process is stopped.

For each arm, reset HWUI and clear the selected Unity SurfaceView layer's latency ring, then sample at monotonic deadlines 30, 60, ... seconds. Each sample records UTC and executes:

```text
adb shell dumpsys gfxinfo com.cuvara.indierpgmmo framestats
adb shell dumpsys gfxinfo com.cuvara.indierpgmmo reset
adb shell dumpsys meminfo com.cuvara.indierpgmmo
adb shell dumpsys SurfaceFlinger --latency '<Unity SurfaceView layer>'
adb shell dumpsys SurfaceFlinger --latency-clear '<Unity SurfaceView layer>'
```

The exact layer is selected from `dumpsys SurfaceFlinger --list`. Unity draws into a SurfaceView, so HWUI can legitimately contain **zero Unity frames** while the selected layer presents frames. Prove that contrast from the same samples and use positive, non-sentinel actual-present timestamps (second SurfaceFlinger column) for intervals when HWUI has no Unity frames. Reject zero/sentinel timestamps, remove duplicates, sort within a sample and difference adjacent times; never difference across cleared samples. SurfaceFlinger's short ring (typically 128 frames) covers only the latest seconds of each 30 s period. Thus percentiles and jank summarize retained point samples, not every frame of the 10-minute window; total window frame count is unavailable.

Quantiles use the median and nearest-rank p90/p99. Arm quantiles pool retained within-sample intervals, not the per-sample percentiles. Memory comparisons use medians of the 30 s point readings. The frame table's HWUI column counts returned numeric framestats rows; an absent HWUI total is unavailable, not a reported total of zero. Android App Summary memory labels are accounting buckets: Native Heap does not include every IL2CPP/Unity native allocation, and Java Heap is not Unity's managed heap.

Read `/status` in world (`players_online >= 1`), retain filtered Unity logcat including FPS lines if any, and take picker/world screenshots. Read thermalservice again at the end, force-stop only the app under test, restore the USB-stay-awake setting, and immediately send `FRAMETIME END <UTC>` to the task lead. Redact addresses, hostnames, user/account/character identities, adb serial and local user name from evidence. No secret values or PEM content are retained.

## Pre-use evidence

[`preflight.json`](2026-12-26-android-device-frametime/preflight.json) rechecks the build conclusion/SHA/attempt, APK SHA-256, package/version, native-code badging, six `lib/armeabi-v7a` and six `lib/arm64-v8a` libraries, exact Netcode lock hash, both protocol ends, deployment conclusion, recent CD state and host RAM. [`build-log-excerpts.txt`](2026-12-26-android-device-frametime/build-log-excerpts.txt) contains only BuildEnv, SGL check and baker/hook lines: server key True, transport key False, TLS pin True, cloud-test baked. The earlier pre-build SGL `skipped` line is distinct from the later build-time `match`.

## Results and verdicts

### UTC timeline (2026-12-26)

The device clock is UTC+7 (device `2026-12-27 00:22:30` is `2026-12-26 17:22:30Z`). Log times are converted by that timezone; the phone and PC clocks are not proven synchronized below one second. Sampling deadlines and durations use the PC monotonic clock. Frame intervals use the phone's presentation timestamps.

| UTC | Event and evidence |
|---|---|
| 17:10–17:13 | Fresh artifact download outside the repository; build conclusion, hash, both ABIs, bake log, protocol compatibility, server CD and host RAM checked (`preflight.json`). No phone/VM step yet. |
| Before 17:15 | Measurement record and sampler written; `READY FOR FRAMETIME START` sent. The preflight status request was explicitly deferred until GO. |
| 17:15:00 | Task lead GO, deployment/merge freeze ON, hard stop 17:45Z; public HTTPS status reads included (`window.json`). |
| 17:16:43.700 | First status GET: HTTP 200, zero players, six entities/enemies; rates 60/15/5 Hz. Start device/thermal capture: SM-A025F, Android 12, ARMv7 userland, 60 Hz display. |
| 17:16–17:17 | An initial install command used the wrong local APK subdirectory and failed to stat the file; it did not install or launch anything. Retried with the verified APK at its actual extracted path. |
| 17:17:54.394 | `adb install -r` succeeded; no uninstall or data reset. |
| 17:17:56–17:17:57 | USB stay-awake enabled, wake key, logcat cleared, app launched with `monkey` (`operations.jsonl`). Original stay-awake setting was 7. |
| 17:18:17.350 | adb tap on Play as guest. Log: guest authenticated, character picker waiting. Existing character selected only when Play was later pressed; no character was created. |
| 17:18:31–17:19:25 | Initial sampler mistakenly selected **Background for SurfaceView**; its one 17:19:01 sample had no presentation history. Only that worker-started host sampler PID was stopped. Diagnostic evidence is retained and excluded from all aggregates. Layer selection was corrected to probe positive presentation timestamps. |
| 17:19:25.509–17:22:26.594 | Picker control, same app PID 21539: **180.915 s**, six samples at 30 s deadlines. Status at 17:21:01.226 still zero players, six enemies. |
| 17:22:28.872 | adb tap on Play. Converted Unity log: `IN WORLD` at 17:22:30.569, `map_01`, gateway authentication and sealed session verified. No backend flags, override files or pushed files. |
| 17:22:41–17:22:42 | World-start screenshot is portrait 720x1600. Status: one player, 63 entities, 62 enemies. |
| 17:23:02.037–17:33:03.142 | World sampling arm: **600.934 s**, 20 samples, first 17:23:32.211 and last 17:33:02.209; unchanged PID 21539. No joystick/movement input. |
| 17:26:45–17:26:46 | Mid-world status: one player, 76 entities, 75 enemies. Screenshot is now **landscape 1600x720**; the rotation time and cause were not captured. No rotation command was sent. |
| 17:33:04–17:33:09.136 | Final screenshot still landscape; final thermal capture; status still one player, 76 entities, 75 enemies. Server uptime rises continuously at the five reads; no new server CD run (`cd-after.json`). |
| 17:33:09.556–17:33:09.771 | App force-stopped, original stay-awake value **7** restored, `pidof` empty (`end.json`). END recorded immediately on the task; the CLI treated that status as passive, so END was also delivered by reply to the GO thread, message `msg_fdcaa4f1a235`. |
| 17:33:09.771 | **FRAMETIME END**. Whole START–END window **1089.771 s (18 min 9.771 s)**, below 30 minutes. No later phone or VM request was made. |

All input was delivered by this worker through adb. No owner click/touch was requested. No local Unity player, Docker, SSH or infrastructure change was used, and no other app was stopped.

### Aggregate measurements and expected values

Every value in this section belongs to `aft-20261226-51968822133`; raw arms and `summary.json` are in the sibling evidence directory. Parentheses show the range of memory point readings; the leading memory number is their median. Frame quantiles pool **750 control** and **2500 world** retained within-sample intervals.

| Metric | Registered expected value in world | Picker control | World arm | Interpretation |
|---|---|---:|---:|---|
| Frame interval median, ms | 30–36 (about 33.3) | 33.36 | 33.36 | Within forecast; consistent with a default 30-fps target. |
| Frame interval p90, ms | 33.3–66.7 | 50.04 | 33.68 | Within forecast; comparison confounded. |
| Frame interval p99, ms | 33.3–133.3 | 133.40 | 100.04 | World within forecast; comparison confounded. |
| Intervals >50 ms, % | 0–10 | 11.87 | 5.96 | World within forecast; control exceeds this range. Strict threshold is sensitive to timestamp noise around 50 ms. |
| Maximum retained interval, ms | No registered maximum budget | 233.39 | **716.93** | World sample 03 contains this stall; p99 does not describe the worst frame. |
| Total PSS, MiB | 150–900 | 351.23 (350.72–352.14) | 367.25 (366.00–368.14) | Within forecast. World minus picker median **+16.02 MiB**, observational. |
| Java Heap PSS, MiB | 5–80 | 8.25 (8.24–8.32) | 8.19 (8.16–8.43) | Within forecast. This is Android Java, not Unity managed GC memory. |
| Native Heap PSS, MiB | 50–600 | 35.74 (35.43–36.09) | **38.21 (31.92–38.34)** | **Below the forecast**. The registered lower bound was wrong for this accounting bucket. |
| Graphics PSS, MiB | 10–300 | 27.16 (27.16–27.16) | 31.40 (31.33–31.49) | Within forecast; median difference **+4.24 MiB**, observational. |
| Retained presentations / samples | 20 world samples; nonempty frame source | 756 / 6 | 2520 / 20 | Every sample has 126 valid unique present timestamps. These are not whole-window frame totals. |

**Zero check:** every raw HWUI dump recognizes the app PID/view hierarchy but exposes zero numeric framestats rows and no reported total. Those zeros do not establish zero rendering. The same samples expose 126 positive Unity SurfaceView presentation timestamps each. Therefore **SurfaceFlinger actual-present timestamps are the frame-time source**, and HWUI frame timing is unavailable. World sample 13 has zero >50 ms intervals among 125 valid intervals; other samples have nonzero jank, proving that jank's zero can move. No Unity FPS lines were present (**0**); the cap configuration line is not an FPS measurement.

**Absolute bounds:** the phone reports 60.000004 Hz, and the layer reports 16,666,666 ns refresh. Minimum retained interval is 16.20 ms in control and 16.43 ms in world, above the registered 15.67 ms bound including timestamp tolerance. All 26 memory samples are nonnegative and each reported category is below total PSS. World inter-sample cadence is **29.998543–30.001059 s**; control is **29.999589–30.000255 s**. The ring retains only **90.88 s** of world intervals (about 15.1% of ten minutes), and **26.46 s** of picker intervals; frames between retained buffers were not measured.

### Validity and attribution

**Overall DEGRADED.** The world session completed, both arms used the same process/build/device/login and all samples are present. The **control comparison is CONFOUNDED**: portrait picker and world-start screenshots differ from landscape world-mid/end screenshots. Client state was the only intended changed variable, but display orientation also changed. The exact transition time/cause is unknown; no rotation input was sent. Thus the smaller pooled world p90/jank is **not evidence that world rendering is cheaper**, and a strict one-variable comparison was not achieved. A future comparison needs a fixed, verified orientation throughout both arms.

The memory median difference describes combined world state/rendering/snapshot processing plus any orientation/warm-up effects. No CPU main-thread, GPU execution, managed GC, bandwidth or network-latency instrument was collected, so the result cannot assign cost among those subsystems. No server-capacity claim follows. Android Native Heap PSS excludes allocations that appear in other accounting buckets; this does not rescue its missed forecast or turn it into a total native-allocation measurement.

The server was an existing populated stack, not freshly restarted: six NPC entities and zero players before join, 62 then 75 enemies with one player. Status rates stayed 60/15/5 Hz, achieved tick rate approximately 59.99 Hz; uptime increased from 7268 to 8254 s and no newer CD appeared. The stationary player was attacked and respawned: server `player_respawns` rose from 49 at world-start to 84 at world-end. This is an enemy-populated, no-movement-input session, not a static-entity or motion benchmark.

Thermalservice at start and end returned `Thermal Status: 0`, **HAL Ready: false**, no cached temperatures. Thermal throttling is therefore **unknown**. Battery temperature increased from **23.6 to 25.5 degrees C**, battery remained 100%, USB powered. One ordered picker/world pair cannot separate warm-up or thermal drift. ADB/dumpsys sampling may itself disturb the workload; both arms used the same commands/cadence. One phone, one guest session and one player online are the scope. The workflow is called Development, but this exact player logs **Release / IL2CPP / armeabi-v7a**.

### Acceptance verdicts

| Check | Verdict | Evidence / limitation |
|---|---|---|
| 10-minute run completed | **PASS** | `world-meta.json`: 600.934 s; all 20 samples, same PID; three in-world status reads with one player; final screenshot and force-stop. |
| Samples every 30 s recorded | **PASS** | 20/20 world and 6/6 control; cadence bounds above; raw gfxinfo/reset, meminfo, SurfaceFlinger/clear and UTC in each row. |
| Expected value and control arm stated | **PASS** (registration and collection) | Expected units/reasons/bounds and picker control were written before GO; actual one-variable comparison is confounded, as stated above. |
| Strict one-variable executed control | **NOT MET** | Orientation differs; no causal picker/world performance comparison is valid. |
| Raw evidence / frame-source validation | **PASS** | Nonempty SurfaceFlinger source in 26/26 samples; empty HWUI is not used as frame timing. One initial wrong-layer diagnostic excluded. |
| Window, cleanup and input scope | **PASS** | 18 min 9.771 s; app stopped, awake setting restored; adb input only; END delivered. |
| Task acceptance: frame time and memory recorded with run id | **PASS, DEGRADED validity** | Observational device measurements are recorded; there is no performance-budget verdict. |

### Out-of-scope findings and follow-ups

- The previously reported Nakama social TLS failure continues: **164** `TlsException` header lines with the untrusted-certificate flag in final logcat. Login/gameplay still work; retry work is part of this client's measured workload. Fix belongs to Client/Netcode; this task changes no client code.
- The baked content URL still resolves to the loopback default (address redacted in logs): two Economy/Content failure lines at world join. The catalog is unavailable, so the run does not represent a fully loaded economy UI. Fix belongs to client build-profile wiring.
- A nonfatal startup `ClassNotFoundException` names the Play AssetPackManager class. The app still joins; APK packaging investigation is outside this task.
- Re-run a control comparison with orientation fixed/verified and an interleaved repeat; use a continuous frame instrument and usable thermal telemetry for a frame-time baseline. The retained data here cannot support a leak, sustained worst-frame, CPU/GPU or network attribution claim.

### Evidence files and reproduction

All paths below are within [`2026-12-26-android-device-frametime/`](2026-12-26-android-device-frametime/):

- Artifact/contract/window: `preflight.json`, `build-log-excerpts.txt`, `window.json`, `cd-after.json`.
- Sampler raw data: `control-meta.json`, `control-layer-probe.json`, `control-samples.jsonl`, `world-meta.json`, `world-layer-probe.json`, `world-samples.jsonl`.
- Excluded instrument diagnostic: `diagnostic-background-layer-meta.json`, `diagnostic-background-layer-samples.jsonl` (one sample, zero retained frames, excluded).
- Device/cleanup/actions: `device-start.json`, `device-end.json`, `operations.jsonl`, `end.json`.
- Server reads: `status-preflight.json`, `status-control.json`, `status-world-start.json`, `status-world-mid.json`, `status-world-end.json` (five HTTP 200 reads).
- Filtered Unity logs: `logcat-launch.txt`, `logcat-picker.txt`, `logcat-world-start.txt`, `logcat-final.txt` (tag/exception lines; matching exception stack frames are retained).
- Screenshots: `screen-login.png` (early blank startup), `screen-picker.png` (sign-in transition), `screen-picker-ready.png` (actual picker, character identity masked), `screen-world-start.png`, `screen-world-mid.png`, `screen-world-end.png`.
- Derived/verification: `summary.json`, `sample-table.md`, `measurement-checks.json`, `redaction.json`.
- Host-only reproduction scripts: `preflight.py`, `capture.py`, `operate.py`, `analyze.py`, `redact-evidence.py`. Set `FRAMETIME_ADB_SERIAL` locally rather than storing the serial. `python analyze.py` regenerates the table and checks from retained data without touching the phone or server; `capture.py`/`operate.py` require a new coordinated GO before any future device run.

Addresses, deployment hostnames, user/account/character identities, adb serial and local user name are redacted. The picker character label is masked; the original unmasked label is not retained. No server key value, token or PEM content is stored. Screenshot dimensions are part of the validity evidence.

Privacy correction (added after END): both device JSON `package` fields now retain only the measured app's versionCode/versionName, primaryCpuAbi, firstInstallTime/lastUpdateTime and signature hash. Global package history, skipped APK lists and other package sections are discarded. `capture.py` applies the same allowlist before saving, so a future capture cannot retain those sections. `redact-evidence.py` scans all evidence text, including Python and logcat files, plus this record and the index; other application identifiers are replaced with `<other-app>`. Explicit build dependency identifiers and the Unity activity class are code metadata, not installed-app evidence. The scan counts are in `redaction.json`. All measured values and acceptance verdicts remain unchanged; this correction used only local files.

Changed paths: this record, **40 evidence files** listed above, and one added index line in `backend/docs/measurements/README.md` (**42 files total**). Existing branch `test/measure/s36-j5-two-device-device-frametime` was retained. No other tracked path changed.

Validation commands and counts:

- `python -m py_compile preflight.py capture.py operate.py analyze.py redact-evidence.py`: **5 files, 0 syntax errors** (workspace environment set for the check).
- `python analyze.py`: **19 JSON files** and **4 JSONL files / 37 records** parsed, **0 parse errors**. JSONL records are 6 control + 20 world + 1 excluded diagnostic + 10 operations. **26/26** arm samples meet the recorded frame/memory absolute bounds. Counts, cadence and cleanup checks are in `measurement-checks.json`.
- Privacy pattern scan after the correction: **34 evidence text files + 2 documents = 36 files, 0 matches in each of 9 categories**: addresses, deployment hosts, UUID identities, JWTs, PEM blocks, local user paths, the actual adb serial, local username and third-party application identifiers. Both device `package` fields contain only the **6** permitted metadata lines. All **6 screenshots** retain the earlier inspection; **1** character label remains masked. This is a scoped pattern/manual review, not a general secret-detector guarantee.
- Privacy correction checks (added after END): `ast.parse` checked **2 edited Python files, 0 syntax errors**; JSON parsing checked **19 JSON files** and **4 JSONL files / 37 records, 0 parse errors**. The original package fields contained **38** third-party identifier occurrences; filtering removed those sections. All **68 table rows** and **120 numeric tokens** in the registration remain unchanged. Both device objects retain identical non-package fields, and **35/40 evidence files** remain byte-identical, including all sampler data, derived measurements, logcat files and screenshots.
- `git diff --check` after the privacy correction: **6 changed paths, 0 whitespace errors**. Full repository suites / `run-checks.py --repo server --paths backend/docs/measurements/2026-12-26-android-device-frametime.md backend/docs/measurements/README.md`: **NOT_RUN**, because the task's verify session owns that run. No device, VM or `/status` access occurred during the correction.

No commit, staging, stash, merge or push.

### Per-sample readings

The HWUI column below is returned framestats-row count, not a reported total of rendered Unity frames.

All rows: run `aft-20261226-51968822133`; memory in MiB of App Summary PSS; frames are retained SurfaceFlinger presentations, not the complete arm.

| Arm/sample | UTC (2026-12-26) | Frames | HWUI | Median ms | p90 ms | p99 ms | >50 ms % | Total PSS MiB | Java MiB | Native MiB | Graphics MiB |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| control/01 | 17:19:55.679Z | 126 | 0 | 33.36 | 49.91 | 50.37 | 8.80 | 350.72 | 8.32 | 35.43 | 27.16 |
| control/02 | 17:20:25.679Z | 126 | 0 | 33.35 | 50.04 | 133.39 | 12.00 | 351.25 | 8.26 | 35.54 | 27.16 |
| control/03 | 17:20:55.679Z | 126 | 0 | 33.36 | 50.02 | 100.12 | 10.40 | 350.93 | 8.25 | 35.61 | 27.16 |
| control/04 | 17:21:25.679Z | 126 | 0 | 33.37 | 50.17 | 149.96 | 17.60 | 351.92 | 8.25 | 35.86 | 27.16 |
| control/05 | 17:21:55.679Z | 126 | 0 | 33.34 | 50.04 | 133.40 | 12.00 | 351.22 | 8.24 | 36.09 | 27.16 |
| control/06 | 17:22:25.679Z | 126 | 0 | 33.42 | 50.02 | 133.11 | 10.40 | 352.14 | 8.25 | 36.05 | 27.16 |
| world/01 | 17:23:32.211Z | 126 | 0 | 33.66 | 50.18 | 100.00 | 28.80 | 366.00 | 8.29 | 37.77 | 31.33 |
| world/02 | 17:24:02.209Z | 126 | 0 | 33.34 | 33.61 | 50.35 | 4.80 | 367.29 | 8.43 | 38.28 | 31.40 |
| world/03 | 17:24:32.209Z | 126 | 0 | 33.37 | 49.98 | 50.26 | 8.80 | 366.46 | 8.21 | 38.14 | 31.40 |
| world/04 | 17:25:02.210Z | 126 | 0 | 33.35 | 33.61 | 150.33 | 6.40 | 367.45 | 8.21 | 38.25 | 31.40 |
| world/05 | 17:25:32.209Z | 126 | 0 | 33.35 | 33.58 | 99.95 | 4.80 | 366.03 | 8.20 | 38.17 | 31.40 |
| world/06 | 17:26:02.210Z | 126 | 0 | 33.37 | 33.65 | 50.34 | 4.80 | 367.66 | 8.21 | 38.07 | 31.40 |
| world/07 | 17:26:32.209Z | 126 | 0 | 33.36 | 33.59 | 116.57 | 3.20 | 366.90 | 8.19 | 38.27 | 31.40 |
| world/08 | 17:27:02.209Z | 126 | 0 | 33.36 | 49.77 | 100.12 | 6.40 | 367.87 | 8.19 | 38.02 | 31.40 |
| world/09 | 17:27:32.209Z | 126 | 0 | 33.35 | 33.68 | 150.11 | 6.40 | 366.34 | 8.20 | 38.08 | 31.40 |
| world/10 | 17:28:02.209Z | 126 | 0 | 33.35 | 33.55 | 116.84 | 2.40 | 367.22 | 8.19 | 38.20 | 31.40 |
| world/11 | 17:28:32.209Z | 126 | 0 | 33.37 | 49.67 | 50.28 | 6.40 | 366.99 | 8.18 | 38.23 | 31.40 |
| world/12 | 17:29:02.209Z | 126 | 0 | 33.37 | 33.60 | 99.93 | 3.20 | 367.89 | 8.18 | 38.31 | 31.40 |
| world/13 | 17:29:32.209Z | 126 | 0 | 33.35 | 33.54 | 33.64 | 0.00 | 367.34 | 8.18 | 38.34 | 31.40 |
| world/14 | 17:30:02.209Z | 126 | 0 | 33.35 | 33.68 | 99.92 | 7.20 | 368.04 | 8.21 | 38.27 | 31.40 |
| world/15 | 17:30:32.209Z | 126 | 0 | 33.35 | 33.60 | 100.05 | 4.80 | 367.20 | 8.18 | 38.31 | 31.40 |
| world/16 | 17:31:02.209Z | 126 | 0 | 33.35 | 33.68 | 50.34 | 5.60 | 368.14 | 8.18 | 38.23 | 31.40 |
| world/17 | 17:31:32.209Z | 126 | 0 | 33.37 | 33.58 | 100.25 | 3.20 | 366.56 | 8.18 | 38.13 | 31.40 |
| world/18 | 17:32:02.209Z | 126 | 0 | 33.36 | 33.56 | 50.15 | 2.40 | 367.88 | 8.17 | 38.33 | 31.40 |
| world/19 | 17:32:32.209Z | 126 | 0 | 33.39 | 49.87 | 100.05 | 8.80 | 367.03 | 8.37 | 36.62 | 31.49 |
| world/20 | 17:33:02.209Z | 126 | 0 | 33.35 | 33.53 | 33.72 | 0.80 | 367.47 | 8.16 | 31.92 | 31.49 |
