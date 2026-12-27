# Android frame-time and memory: SM-A025F, baked cloud-test build

Attempts: **Attempt 1** (`aft-20261226-51968822133`) completed with **DEGRADED** validity (orientation changed); **Attempt 2** (`aft2-20261227-52020626189`) completed with **VALID** validity for its analysed fixed-portrait arms: world median/p90/p99 **33.44 / 50.13 / 50.34 ms**, median PSS **363.41 MiB**, 26/26 non-overlap proofs. The six-sample unlocked startup diagnostic is excluded. Both attempts are retained presentation point samples, not complete frame traces or release budgets.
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

## Attempt 2 (2026-12-27)

### Measurement record (registered before GO and phone use)

- Claim: the rebuilt cloud-test Android client remains in populated `map_01` for ten stationary minutes with sampled presentation cadence and process PSS, under fixed portrait orientation and with sampler commands outside the retained presentation windows. This is an observation on one device, not a release budget.
- Object: `com.cuvara.indierpgmmo` on the same Samsung SM-A025F, Android 12, 32-bit userland; picker control then `map_01`, same process/session. Build / Development run **52020626189**, workflow attempt 1, success, develop **c52a01ab501ae6939714a6b2d4c93957b85b6585**. Artifact `IndieRPGMMOAdventure_0.5.0_18_development_android_apk`, version **0.5.0 / 18**. APK SHA-256 **43941fa5b70afff356858887213a4360f6f3c06cc05dd402a21d23f77b1ad650**, matching the UI rerun. Fresh download into a new empty directory outside this repository; aapt lists both ABIs and the ZIP contains **6 armeabi-v7a + 6 arm64-v8a .so libraries**. Build excerpts confirm cloud-test, status URL check passed, server key True, TLS pin True, transport key False; values are not retained.
- Metrics: pooled retained presentation-interval median/p90/p99/maximum (ms), strict **>50 ms** share (%), retained presentation/sample counts; App Summary TOTAL/Java Heap/Native Heap/Graphics PSS (MiB = KiB/1024). HWUI frame rows and any reported total are checked against the positive SurfaceView source, never interpreted as zero rendering.
- Expected cadence: median **30-36 ms**, p90 **33.3-66.7 ms**, p99 **33.3-133.3 ms**, >50 ms share **0-10%**, retaining Attempt 1's preregistered hypotheses because Unity's Android default 30-fps cap and the device class are unchanged. Maximum interval has **no registered performance budget** and will be reported. The fixed-orientation world arm is expected to have cadence no better than the picker, and PSS at least as high, because it adds world rendering, simulation and snapshot-driven entities; this directional hypothesis may be contradicted.
- Expected world memory: TOTAL **150-900 MiB**, Java **5-80 MiB**, Native **20-600 MiB**, Graphics **10-300 MiB**. Native's lower bound is revised before this run from 50 to 20 MiB: Attempt 1 observed 31.92-38.34 MiB in this Android accounting bucket, which excludes native allocations charged elsewhere. Other broad ranges are unchanged; none is a validated device release threshold.
- Absolute bounds: verify approximately **60 Hz**, hence approximately **16.7 ms** physical presentation floor with **1 ms tolerance** (minimum 15.67 ms); PSS and categories nonnegative, categories no greater than total. Three control minutes at **30 s** produce **6** samples; ten world minutes produce **20**. Host monotonic deadlines determine duration/cadence; phone presentation timestamps determine intervals. Quantiles use median and nearest-rank p90/p99, pool within-sample intervals, and never difference across cleared rings.
- Control arm: **3 min at the character picker after guest login**, then **10 min stationary in map_01**, no joystick input. Intended changed variable: client state picker -> world. Same phone, verified APK, session/PID, orientation, network, instrument and cadence. World state combines rendering, simulation and snapshots; it cannot isolate those costs. Join/loading time is excluded. One ordered pair does not remove warm-up or thermal drift.
- Setup/contract: server **f5b05e609e0db3f84978e1eaee01bcc908e58f99**, successful develop CD **51964962519**, protobuf, KCP/UDP, baked TLS pin and verified sealed session expected. The public status endpoint does not expose SHA/protocol range; deployed SHA is linked by CD evidence, not claimed as a live reading. Exact-SHA source gives server protocol **2..3**; client Netcode **v0.57.1**, lock **54a076d2e2c365add895b7e0be7286235eedb542**, Current **3**, compatible. Status rates, players, population and uptime will be recorded only after GO. No pre-GO cloud status request.
- Host preflight **00:21:16Z**: **18,474,684 KiB (17.62 GiB)** free RAM, above 4 GiB; **0** local Unity player/Docker/SSH processes, **0** `unity-test.lock` files in the checked client/workspace paths. No local player, Docker or SSH will be used. Factory's install record says STALE (record 0.5.0, source 1.11.0); the source is loaded in place. No Factory tooling is installed or changed by this task.
- Orientation validity fix: save exact original `accelerometer_rotation`, `user_rotation` and stay-awake values before modification; set system accelerometer_rotation **0**, user_rotation **0** (portrait), keep fixed through both arms, then restore exact originals and read back. Exact client source uses AutoRotation and permits all four rotations, so OS locking is required. Read both settings and device-filtered display rotation at start/middle/end of **each** arm; picker start/end and world start/mid/end screenshots must all be **720x1600**. A rotation change invalidates that arm and the comparison.
- Sampler validity fix: at each monotonic deadline read SurfaceFlinger latency **first**, clear its ring **second**, then run gfxinfo framestats, gfxinfo reset, meminfo, pidof and any rotation, screenshot or log read. Initial arm setup also uses a clear before post-clear diagnostics. Every phone command has host monotonic start/end timestamps in `operations.jsonl` and sample rows. For every sample, quiet gap = latency-read start minus end of the previous period's last non-SurfaceFlinger phone command; require **quiet gap > retained presentation span + 1 s**, expected **26/26**. Exclude any failing sample from all aggregates and count it. No separate host process may touch the phone in those gaps. Keeping gfxinfo repeats the same method and proves whether HWUI remains unusable.
- Validity rules: server deployment/restart or loss of the world session invalidates the world arm; process/session must stay the same between arms; rotation change invalidates the comparison; overlap failures are excluded. Missing/empty frame data is unavailable, never zero. Thermalservice and battery temperature are read at start/end; unusable HAL data remains unknown. Point-sampled short rings do not measure all ten minutes or sustained worst frames.
- Window: WAIT for explicit GO with START UTC and hard stop, parent deployment freeze and sequential device ownership; aim **22 min**, whole START-END **under 30 min**. Wake by adb, enable USB stay-awake, read status at START, install `-r` (uninstall only this package if signature mismatch), launch with monkey, guest login, select/create character. UI rerun found the declared GameActivity and a picker at portrait 720x1600; it required signature-mismatch reinstall and a fresh guest. Reuse this APK and observe this run's actual login state. Status at world start/mid/end must show >=1 player and increasing uptime. Force-stop only this package, restore all three settings, verify, and immediately send END. Zero owner clicks; undeliverable adb input is FAIL-blocked.
- Run id / evidence: **`aft2-20261227-52020626189`**, [`attempt-2/`](2026-12-26-android-device-frametime/attempt-2/). Scripts are copied/adapted from Attempt 1; Attempt-1 evidence is append-only and remains unchanged. Originals/screenshots stay outside the repository until reviewed and masked. Package metadata and layer names are filtered on-device to this app; no package list is saved. Privacy scan includes third-party package IDs and targeted identities.
- Attribution: SurfaceFlinger actual-present intervals are presentation cadence, not CPU/GPU execution time. Picker/world changes combine rendering, simulation and snapshot processing; process PSS is not GC allocation or server RAM. One run per build, possible different guest/session, server population and thermal/warm-up conditions prevent causal attribution of cross-attempt performance differences.

### Results and window

**VALID for the analysed point-sampled arms.** The initial post-launch control is excluded: the OS accelerometer setting had returned to 1 after launch, despite the earlier lock. Its six samples and checks remain under `diagnostic-unlocked-*`; all observed display rotations stayed portrait. The lock was reapplied after launch, the complete three-minute control was restarted, and it was reapplied/verified again after world entry. No app relaunch, data reset, character creation or session change occurred between the analysed arms. This extra diagnostic adds warm-up relative to Attempt 1.

`adb install -r` succeeded without a signature mismatch, preserving the guest/character created during the UI rerun. Monkey opened Login; Guest (360,742) reached the existing picker, and Play (360,824) entered `map_01`. Inputs were adb only, with no joystick input. The retained log proves InWorld, map_01, server protocol 3 and a verified sealed session. The Development workflow's exact player identifies itself as Release / IL2CPP / armeabi-v7a.

GO START **2026-12-27T00:27:00+00:00**, parent deployment freeze ON, hard stop **2026-12-27T00:57:00+00:00**. Teardown END **2026-12-27T00:46:40.995+00:00**, **1180.995 s (19.68 min)** after START. Only the measured app was force-stopped. Exact settings restored/read back: stay-awake **7**, accelerometer_rotation **1**, user_rotation **0**; app PID absent. END was sent immediately after cleanup, before the hard stop. No later phone or cloud-server operation occurred.

### UTC timeline

| UTC | Event |
|---|---|
| 00:21:16 | Fresh artifact, exact-SHA protocol/CD evidence and host checks complete; no phone or cloud-status request |
| Before GO | Expected units/reasons, control, bounds and exclusion rules registered; READY sent; HOLD respected |
| 00:27:00 | GO and parent deployment freeze begin; hard stop 00:57Z |
| 00:28:08-14 | Original settings saved, wake/USB stay-awake, initial portrait lock, START status and thermal/device checks |
| 00:28:14-00:29:15 | Verified APK install succeeds; monkey launch; Guest reaches existing picker |
| 00:29:15.650-00:32:17 | Initial diagnostic control: six samples excluded because OS accelerometer rotation was 1 after launch; physical rotation stayed 0 |
| 2026-12-27T00:32:38.753+00:00 to 2026-12-27T00:35:40.905+00:00 | Analysed locked picker: 182.152 s; six 30-s samples |
| About 00:36:00 | Play; log proves InWorld/map_01, protocol 3 and verified sealed session; lock reapplied before world sampling |
| 2026-12-27T00:36:23.311+00:00 to 2026-12-27T00:46:26.508+00:00 | Locked stationary world: 603.197 s; twenty 30-s samples; integrated start/mid/end status/rotation/screenshots |
| 2026-12-27T00:46:40.995+00:00 | App stopped, three settings restored and read back, END sent |

### Aggregate measurements and expected values

All numbers below belong to `aft2-20261227-52020626189`; frame quantiles pool included within-sample intervals. Memory values are medians (minimum-maximum) of the included point readings. Excluded startup diagnostic readings do not enter these aggregates.

| Metric | Registered expected world value | Picker control | World | World vs expectation |
|---|---|---:|---:|---|
| Median interval, ms | 30-36 | 33.37 | 33.44 | Within |
| p90 interval, ms | 33.3-66.7 | 50.08 | 50.13 | Within |
| p99 interval, ms | 33.3-133.3 | 50.36 | 50.34 | Within |
| Maximum retained interval, ms | No maximum budget registered | 50.46 | 50.59 | No budget |
| Intervals >=45 ms, % | Not registered | 23.57 | 32.09 | Observed |
| Intervals >50 ms, % | 0-10 | 13.85 | 19.38 | OUTSIDE |
| TOTAL PSS, MiB | 150-900 | 347.80 (347.75-347.83) | 363.41 (362.17-364.68) | Within |
| Java Heap PSS, MiB | 5-80 | 2.17 (2.16-2.24) | 2.13 (2.12-2.26) | OUTSIDE |
| Native Heap PSS, MiB | 20-600; revised before run | 30.40 (30.33-30.43) | 33.05 (31.58-33.07) | Within |
| Graphics PSS, MiB | 10-300 | 27.25 (27.25-27.25) | 31.47 (31.24-31.47) | Within |
| Retained presentations / included samples | Nonempty frame source; 6 control / 20 world | 757 / 6 | 2522 / 20 | Counts met |

The world >50 ms share exceeds the registered 0-10% range; the picker also exceeds it. Intervals >=45 ms account for 23.57% of control and 32.09% of world intervals; the strict >50 ms shares are 13.85% and 19.38%, respectively. Java Heap PSS is below the registered 5 MiB lower bound, so that forecast is contradicted; it is not revised after sampling. Android Java PSS is not Unity's managed heap. World median PSS exceeds picker as expected; cadence quantiles are shown without a formal significance claim.

World-minus-picker median PSS is **+15.61 MiB**. The directional hypotheses are observational, without repeat variance or a release threshold. HWUI returns **0 control / 0 world** numeric framestats rows and no reported total, while the same rows contain positive SurfaceView presentations. Thus SurfaceFlinger actual-present timestamps remain the frame source; gfxinfo was retained to repeat the method and prove its missing Unity timing. Unity FPS measurement lines: **0**; the targetFrameRate cap line is configuration, not measured FPS.

Absolute checks: display **60.000004 Hz**, layer refresh 16,666,666 ns; minimum included interval **16.19 ms**, against **15.67 ms** with the registered tolerance. All **26/26** analysed memory readings satisfy nonnegative/category-below-total bounds. Retained interval coverage is **25.06 s control / 96.81 s world**, rather than every frame of the full arms.

### Non-overlap, orientation and session proof

**26/26 samples pass; 0 overlap failures excluded** from the main aggregates. Recomputed quiet gaps are **27.419-29.156 s**, retained spans **4.152-5.435 s**; each gap exceeds that sample's span plus **1 s**. `sample-table.md` and the per-sample table below show both values. `operations.jsonl` independently matches the last non-SurfaceFlinger command for **26/26** samples. Each row records every adb command's start/end monotonic times. SurfaceFlinger latency then clear are first; all gfxinfo/reset/meminfo/pid, rotation, screencap and logcat operations follow clear. Nothing else on the host was run that touches the phone during those quiet gaps; the sampler was the sole phone client. Server HTTPS reads were integrated after clear as well.

Analysed-arm orientation checks: all six start/mid/end checks have both settings **0**, display **ROTATION_0**, and all five required picker/world screenshots are **720x1600 portrait**. The pre-install lock and post-launch/post-join relock evidence are also retained. The only spontaneous setting change observed was accelerometer_rotation **0 -> 1** after launch; `operations.jsonl` records no settings write inside either analysed arm. Therefore a **0** reading at each arm end, together with **ROTATION_0** at every checkpoint, bounds the whole arm under the observed change direction. The initial unlocked diagnostic is explicitly outside this claim. Both analysed arms use the same PID **7060**, process, guest and APK.

Four public status reads returned HTTP 200: START plus world start/mid/end. World players are **1, 1, 1**; server uptime increases **33156, 33650, 33951, 34251 s**, rates **60/15/5 Hz**. World enemies are **75, 75, 75**; respawns rise **110 -> 143**. This is stationary input in a populated combat world, not static entities. GitHub CD-after review at **2026-12-27T00:46:56.0248581Z** still shows successful **51964962519 / f5b05e60** as latest, with no newer CD; this agrees with the parent freeze and increasing uptime. The endpoint exposes no SHA/protocol range.

### Comparison with Attempt 1

| Metric | Attempt 1 picker | Attempt 2 picker | Attempt 1 world | Attempt 2 world |
|---|---:|---:|---:|---:|
| Median ms | 33.36 | 33.37 | 33.36 | 33.44 |
| p90 ms | 50.04 | 50.08 | 33.68 | 50.13 |
| p99 ms | 133.40 | 50.36 | 100.04 | 50.34 |
| >=45 ms % | Not calculated | 23.57 | Not calculated | 32.09 |
| >50 ms % | 11.87 | 13.85 | 5.96 | 19.38 |
| Maximum ms | 233.39 | 50.46 | 716.93 | 50.59 |
| Median TOTAL PSS MiB | 351.23 | 347.80 | 367.25 | 363.41 |
| Validity | DEGRADED: orientation changed | VALID; startup diagnostic excluded | DEGRADED: orientation changed | VALID; fixed portrait and overlap proof |

The fixes directly establish two methodological differences: fixed portrait geometry throughout the analysed arms, and exclusion of sampler dumpsys work from their retained presentation windows. The world p90 moved from **33.68 ms** in Attempt 1 to **50.13 ms** in Attempt 2 as more presentations fell on the roughly **50 ms (3-vsync) cluster**, a real presentation-cadence observation. In Attempt 2, intervals >=45 ms were **23.57%** for control and **32.09%** for world, while intervals >50 ms were **13.85%** and **19.38%**, respectively. No numerical frame-time or memory change versus Attempt 1 can be assigned solely to either fix: the client build changed, this guest was created during the signature-mismatch UI reinstall, server population/combat and warm-up differ, and there is one ordered pair per attempt. Attempt 1's samples were not retroactively cleaned or reinterpreted. Lower quantiles/jank, if observed, do not establish an optimisation effect.

### Validity, attribution and limitations

**VALID for the retained presentation/PSS observation and fixed-portrait picker/world comparison**, subject to the finite checkpoints and single-pair scope. The six unlocked startup diagnostic samples are excluded separately from the **0** non-overlap exclusions. SurfaceFlinger cadence is not CPU/GPU frame execution; picker->world mixes rendering, snapshots, simulation and memory residency. No GC allocation, CPU/GPU breakdown, bandwidth, network-latency, leak, sustained worst-frame, player-capacity or performance-release conclusion is supported.

Thermalservice start/end both report **Thermal Status 0, HAL Ready false**, without usable cached temperatures: throttling remains **unknown**. Battery temperature changed **20.0 -> 22.5 degrees C**, battery 100%, USB powered. One ordered pair and the extra excluded picker diagnostic cannot separate thermal drift or warm-up. Host workload is uncontrolled beyond the recorded free-RAM/no-player/no-Docker/no-SSH checks. No local Unity player, Docker, SSH, infrastructure change, account reset, copied certificate or backend override was used.

Known launch **ClassNotFoundException: 1 headline(s)** for the optional Play asset-pack probe; world join succeeds, so it is recorded as nonfatal and not a frame-time blocker. Retained final diagnostics have **0 TLS exception headlines** and **0 Economy/Content failure lines**. These scoped log counts do not audit all subsystem correctness. Other out-of-scope findings: the OS autorotation setting changed after launch and required a post-launch relock; the Settings/UI defects remain owned by the UI task, with no code fix attempted here.

### Acceptance verdicts

| Check | Verdict | Evidence / scope |
|---|---|---|
| 10-minute run completed | PASS | 603.197 s, 20/20 samples, same PID and world-start/mid/end evidence |
| Samples every 30 s recorded | PASS | 6/6 analysed control and 20/20 world, monotonic deadlines; control cadence 29.991055-30.000727 s; world 29.998084-30.002113 s |
| Expected value and control arm stated | PASS | Units, reasons, bounds and directional picker/world hypotheses registered before GO; Native lower bound revised before data |
| Orientation locked for the whole run | PASS for analysed arms | Start/mid/end settings/display proof and five portrait screenshots; initial unlocked startup diagnostic excluded in full |
| Sampler outside analysed presentation windows | PASS | 26/26 quiet-gap proofs; 0 excluded overlap failures |
| Window, zero owner clicks and cleanup | PASS | Adb input only; 19.68 min; tested app stopped; all settings exactly restored |
| Acceptance: frame-time and memory recorded with validity stated | PASS, VALID | Named run, raw retained source, pooled/per-sample tables, exclusions and limitations |

### Per-sample readings

Run `aft2-20261227-52020626189`; retained presentations only; memory is App Summary PSS (MiB).

| Arm/sample | UTC | Frames | HWUI | Median ms | p90 ms | p99 ms | >50 ms % | Total MiB | Java MiB | Native MiB | Graphics MiB | Quiet gap s | Retained span s | Included |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| control/01 | 00:33:08.762Z | 126 | 0 | 33.35 | 50.08 | 50.33 | 12.00 | 347.80 | 2.24 | 30.42 | 27.25 | 28.72 | 4.15 | yes |
| control/02 | 00:33:38.753Z | 126 | 0 | 33.37 | 50.06 | 50.22 | 12.80 | 347.79 | 2.17 | 30.43 | 27.25 | 29.10 | 4.17 | yes |
| control/03 | 00:34:08.753Z | 126 | 0 | 33.38 | 50.00 | 50.24 | 10.40 | 347.82 | 2.17 | 30.39 | 27.25 | 29.12 | 4.18 | yes |
| control/04 | 00:34:38.753Z | 126 | 0 | 33.39 | 50.12 | 50.32 | 16.00 | 347.75 | 2.16 | 30.37 | 27.25 | 28.59 | 4.17 | yes |
| control/05 | 00:35:08.754Z | 126 | 0 | 33.36 | 50.08 | 50.45 | 15.20 | 347.80 | 2.16 | 30.40 | 27.25 | 29.05 | 4.17 | yes |
| control/06 | 00:35:38.754Z | 127 | 0 | 33.34 | 50.10 | 50.36 | 16.67 | 347.83 | 2.17 | 30.33 | 27.25 | 29.13 | 4.22 | yes |
| world/01 | 00:36:53.311Z | 126 | 0 | 33.53 | 50.18 | 50.31 | 23.20 | 363.32 | 2.26 | 33.05 | 31.24 | 28.12 | 5.08 | yes |
| world/02 | 00:37:23.311Z | 126 | 0 | 33.35 | 33.55 | 50.25 | 4.80 | 363.39 | 2.16 | 33.05 | 31.28 | 29.04 | 4.27 | yes |
| world/03 | 00:37:53.311Z | 127 | 0 | 49.85 | 50.24 | 50.34 | 34.92 | 364.01 | 2.15 | 33.05 | 31.40 | 29.10 | 5.44 | yes |
| world/04 | 00:38:23.312Z | 126 | 0 | 33.38 | 50.05 | 50.26 | 16.00 | 364.62 | 2.13 | 33.07 | 31.45 | 29.06 | 4.64 | yes |
| world/05 | 00:38:53.313Z | 126 | 0 | 33.38 | 50.15 | 50.40 | 16.80 | 364.68 | 2.14 | 33.07 | 31.45 | 29.03 | 4.67 | yes |
| world/06 | 00:39:23.311Z | 126 | 0 | 33.50 | 50.19 | 50.35 | 32.00 | 363.55 | 2.13 | 33.07 | 31.47 | 29.12 | 5.10 | yes |
| world/07 | 00:39:53.312Z | 126 | 0 | 33.45 | 50.17 | 50.29 | 23.20 | 364.03 | 2.12 | 33.07 | 31.47 | 29.16 | 4.90 | yes |
| world/08 | 00:40:23.311Z | 126 | 0 | 49.70 | 50.20 | 50.44 | 32.00 | 364.66 | 2.13 | 33.06 | 31.47 | 29.15 | 5.24 | yes |
| world/09 | 00:40:53.311Z | 126 | 0 | 33.44 | 50.16 | 50.35 | 20.80 | 364.68 | 2.13 | 33.07 | 31.47 | 29.11 | 4.85 | yes |
| world/10 | 00:41:23.313Z | 126 | 0 | 33.45 | 50.05 | 50.33 | 14.40 | 363.43 | 2.12 | 33.05 | 31.47 | 29.15 | 4.83 | yes |
| world/11 | 00:41:53.311Z | 126 | 0 | 33.42 | 50.15 | 50.31 | 20.80 | 364.01 | 2.13 | 33.05 | 31.47 | 27.42 | 4.82 | yes |
| world/12 | 00:42:23.311Z | 126 | 0 | 33.43 | 50.12 | 50.26 | 20.80 | 364.41 | 2.12 | 33.05 | 31.47 | 29.14 | 4.78 | yes |
| world/13 | 00:42:53.312Z | 126 | 0 | 33.49 | 50.06 | 50.31 | 15.20 | 362.96 | 2.13 | 31.60 | 31.47 | 29.11 | 4.87 | yes |
| world/14 | 00:43:23.311Z | 127 | 0 | 33.38 | 49.91 | 50.18 | 7.14 | 362.17 | 2.13 | 31.61 | 31.47 | 29.09 | 4.48 | yes |
| world/15 | 00:43:53.311Z | 126 | 0 | 33.39 | 50.10 | 50.29 | 12.00 | 362.73 | 2.13 | 31.60 | 31.47 | 29.13 | 4.68 | yes |
| world/16 | 00:44:23.311Z | 126 | 0 | 33.51 | 50.10 | 50.29 | 23.20 | 362.98 | 2.12 | 31.61 | 31.47 | 29.12 | 5.05 | yes |
| world/17 | 00:44:53.312Z | 126 | 0 | 33.48 | 50.18 | 50.39 | 20.00 | 362.98 | 2.12 | 31.61 | 31.47 | 29.11 | 4.93 | yes |
| world/18 | 00:45:23.312Z | 126 | 0 | 33.42 | 50.05 | 50.21 | 14.40 | 362.20 | 2.13 | 31.61 | 31.47 | 29.14 | 4.67 | yes |
| world/19 | 00:45:53.311Z | 126 | 0 | 33.47 | 50.19 | 50.47 | 21.60 | 362.57 | 2.13 | 31.60 | 31.47 | 29.13 | 4.84 | yes |
| world/20 | 00:46:23.311Z | 126 | 0 | 33.40 | 50.12 | 50.40 | 14.40 | 362.91 | 2.13 | 31.58 | 31.47 | 29.14 | 4.67 | yes |

### Evidence and offline checks

[`evidence-files.txt`](2026-12-26-android-device-frametime/attempt-2/evidence-files.txt) lists all attempt-2 files. Build/protocol/host evidence: `preflight.json`, `build-log-excerpts.txt`, `orientation-source.txt`, `cd-after.json`, `window.json`. Main source: control/world meta, app-only layer probes and sample JSONL; commands in `operations.jsonl`; device/thermal, original-settings, rotation, four allowlisted status JSONs, diagnostic headlines and six reviewed screenshots. `excluded-diagnostic.json` identifies the excluded startup control. `summary.json`, `sample-table.md`, `measurement-checks.json` and `redaction.json` hold derived evidence. Originals and diagnostic screenshots remain outside the repository.

Offline commands (with `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`): `python -B attempt-2/analyze.py`, `python -B attempt-2/redact-evidence.py`, `python -B attempt-2/finalize-record.py`; use these from the parent evidence directory, or full paths from repository root. `analyze.py` uses ast.parse for all edited Python files and parses every JSON/JSONL file; no bytecode/cache is created. Test suites / `run-checks.py --repo server --paths backend/docs/measurements/2026-12-26-android-device-frametime.md backend/docs/measurements/README.md`: **NOT_RUN**, implementation spec reserves suites for the task's verification session.

Privacy scope: app version/ABI/install metadata is filtered on-device, SurfaceFlinger layer listing is app-filtered on-device, window/display output is limited to rotation/geometry/refresh. No package list or other apps' data is retained. Screenshots are exported only after local review, with black-box character-label masks on picker images. Reverse-domain scanning distinguishes explicit build/Unity code metadata from unrelated installed-app IDs. Pattern scans cannot prove arbitrary secrets absent, and screenshot pixels require visual review. Attempt-1 evidence and content are preserved apart from the authorized top result-line change. No commit, stage, stash, merge or push.

Final offline verification: **6/6 Python syntax checks, 33/33 JSON documents, 352/352 JSONL records across 4 files**, **0 syntax/parse errors**. JSONL counts: 6 analysed control + 20 world + 6 excluded diagnostic + 320 command operations. All 26/26 absolute-bound and quiet-gap checks pass; independent command-log proof is 26/26. Attempt-1's **68 table rows** and all content after its result line compare unchanged with the recorded baseline HEAD; no parent evidence file changed. **6/6 screenshots** were visually reviewed, **2** masked. Privacy scan: **61 text files**, **0 matches in each of 10 categories**, including unrelated package IDs and targeted serial/local-user/character values; **469** explicit build-dependency/Unity-activity metadata occurrences reviewed separately. Inventory: **65 evidence files**, plus this report and the one updated index line (**67 changed paths**). `git diff --check`: **0 whitespace errors**. Test suites remain NOT_RUN as above.
