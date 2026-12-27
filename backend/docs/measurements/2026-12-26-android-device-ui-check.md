# Android device UI check: SM-A025F

**Result: Attempt 1 FAIL (0 PASS, 3 FAIL, 3 FAIL-blocked); Attempt 2 FAIL (1 PASS, 3 FAIL, 2 FAIL-blocked).** Attempt 1: Login reaches the picker, but fails the registered clean-log criterion; HUD overlaps revealed system bars; matchmaking cannot load its layout. Friends/chat reporting and settings could not be opened. Expectations below were written before phone input or cloud requests and are retained unchanged.

## Objects and pre-use checks

Client develop `2a7932826b103febab3d854a16f32552dd806316`, Build / Development run `51968822133`, attempt 2, completed success; artifact `IndieRPGMMOAdventure_0.5.0_16_development_android_apk`. Fresh download outside the repository has SHA-256 `2018e4759643e495b210a21e999952fd0fb10afcce25b761e0a8adb8a1958a70`. Package `com.cuvara.indierpgmmo`, version 0.5.0 / 16. Aapt lists `armeabi-v7a` and `arm64-v8a`; ZIP contains six native libraries for each ABI. Build log confirms cloud-test baked, server key supplied True, TLS pin supplied True, transport key supplied False. No credential value is retained.

Client Netcode v0.57.1 resolves to `54a076d2e2c365add895b7e0be7286235eedb542`, protocol Current 3; server `f5b05e609e0db3f84978e1eaee01bcc908e58f99` supports 2 through 3. Protocol is compatible. Server CD run `51964962519` succeeded. Preflight free host RAM 7,724,252 KiB (7.37 GiB), above 4 GiB. No local Unity player, Unity lock, Docker or SSH is used.

Device: Samsung SM-A025F, Android 12, low-end, 32-bit userland (`armeabi-v7a,armeabi`). Measured physical display **720x1600**, density **280 dpi** (scale 1.75), portrait. Cutout safe inset top **45 px**, bounding rectangle **(272,0)-(448,45)**; waterfall insets zero. Status bar rectangle **(0,0)-(720,45)**; navigation rectangle **(0,1516)-(720,1600)**, height **84 px**. Both bars initially hidden in world, then revealed by adb swipe. Device serial is excluded. Host timestamps are UTC; device clock reads UTC+7 on the following calendar day. Device/log clocks differ from host by roughly one second, so correlation is approximate and no latency measurement is claimed.

Read PR #201 metadata and its 7,894-line diff. Exact-SHA sources confirm report buttons in friend/message rows and matchmaking screen registration. The local client checkout lacks the requested commit object: local git show failed, so read-only GitHub contents at the full SHA supplied the sources. Local Netcode git grep and server git show independently confirmed protocol constants. Source excerpts and artifact checks are in the sibling evidence folder.

## Registered procedure and PASS criteria

For each of the six screens, PASS requires: opens through adb input, relevant touch targets visibly respond, content and controls fit the measured display and do not overlap status bar, cutout or navigation bar, and no Unity error or exception occurs during that step. FAIL means an observed input, layout, safe-area or runtime defect. FAIL-blocked means a prerequisite or adb delivery prevents opening/testing the screen; state the cause, never infer a pass from source code.

| Screen | Planned opening | Expected visible result and touch check |
|---|---|---|
| Login | Install verified APK, monkey launch | Guest-login button visible; tap reaches picker |
| HUD in world | Guest login, pick/create character, Play | World HUD visible; touch a visible control and verify response |
| Settings | Visible settings control, or adb keyevent if needed | Settings panel visible; change a reversible control, then restore and close |
| Report from friends | Friends control / F keyevent, eligible row Report | Report modal fits, reason/note/cancel respond; cancel without submitting against real users |
| Report from chat | Chat control / T keyevent, eligible message Report | Same report modal checks; cancel; empty or disconnected chat is FAIL-blocked |
| Matchmaking | Matchmaking control / M keyevent | Panel fits; content/queue controls respond; if queue starts, cancel before leaving |

Only adb shell input tap/swipe/keyevent supplies interaction. Screenshots use adb exec-out screencap -p. Source shortcut drivers read Keyboard.current; whether Android injected keys reach them must be observed. Report submission is permitted only for a controlled guest or test/bot entity. No owner interaction is requested. No second guest will be created if it requires owner input.

Before install, read public HTTPS /status once in the authorized window, with the documented content hostname as SNI; no cloud request before GO. Wake with KEYCODE_WAKEUP, save stay_on_while_plugged_in, enable svc power stayon usb, and restore the exact value at end. Read wm size/density and display/window cutout/insets. Capture per-step filtered Unity logcat and screenshots, originals only outside repository; mask addresses and all visible identities in retained images. Force-stop only the tested package, restore awake setting, and immediately report END. Window must be under 40 minutes and follow device-frametime without overlap.

## Results

GO from the run lead: **START 2026-12-26 17:41Z**, deployment freeze ON since 17:40Z, hard stop 18:10Z. Previous device-frametime operations ended at 17:33:09Z; the runs did not overlap. Actual END **17:46:21.802Z**, 5 min 21.8 s after START. Force-stop completed at 17:46:21.688Z, original stay-awake value **7** restored at 17:46:21.801Z and read back as 7; app PID absent. END was sent immediately to the run lead and task lead. No report was submitted and no matchmaking queue started.

All screenshot/log paths below are relative to [`2026-12-26-android-device-ui-check/`](2026-12-26-android-device-ui-check/). A screenshot for an unreachable screen shows the resulting world view, not that screen.

| Screen | How opened / screenshot | Touch | Safe area | Layout | Unity logcat | Verdict and cause |
|---|---|---|---|---|---|---|
| Login | Monkey launch; `screen-login.png`, then `screen-picker.png` | Guest tap (360,760) reaches picker; character tap (355,765) and Play (360,844) work | Centered panel clear of cutout and both bar regions | Fits, but guest target about 113x14 px and text very small; no minimum touch size was preregistered | `logcat-login.txt`: asset-pack `ClassNotFoundException` at launch; repeated social `TlsException` after guest login | **FAIL**: clean-log criterion violated despite successful guest login |
| HUD in world | Play reaches `map_01`; `screen-hud.png`, `screen-screen-menu.png`, `screen-hud-system-bars.png` | Refresh tapped (657,142); Secure account tap (692,1587) visibly opens modal; Close (360,870) dismisses it | **FAIL**: revealed status bar covers Level/Mana; Secure account button remains inside navigation-bar region | World and panel render, but HUD is tiny and Level/Mana show placeholders; no responsive repositioning for revealed bars | `logcat-hud.txt`: InWorld and verified sealed session, content fetch warnings and recurrent social TLS exceptions | **FAIL**: observed system-bar overlap, plus errors during step |
| Settings | Inspected visible HUD; Escape then Menu; `screen-settings-escape.png`, `screen-settings-menu.png` | adb key commands succeed; no settings panel or visible settings target appears | Unavailable: panel never opened | Unavailable | `logcat-settings-escape.txt`, `logcat-settings-menu.txt`: ongoing social TLS exceptions; no settings-open confirmation | **FAIL-blocked**: no reachable settings control found, Escape/Menu do not open settings; no setting changed |
| Report from friends | F keyevent; `screen-friends-key.png` | Event reaches social driver; friends list refuses opening, so no Report tap possible | Unavailable: report dialog never opened | Unavailable | `logcat-friends-key.txt`: `Cannot open a social screen while services are disconnected` | **FAIL-blocked**: disconnected social service prevents eligible friend row and report dialog; this is not evidence of an empty list |
| Report from chat | T keyevent; `screen-chat-key.png` | Event reaches chat driver; no chat or message row opens | Unavailable: report dialog never opened | Unavailable | `logcat-chat-key.txt`: `Cannot open chat while social services are disconnected`, TLS trust failure | **FAIL-blocked**: disconnected social service prevents message/report entry; no second guest could fix this service prerequisite |
| Matchmaking | M keyevent; `screen-matchmaking-key.png` | Event reaches matchmaking driver; panel fails to open; no queue/cancel controls available | Unavailable: panel never opened | Unavailable: layout key unresolved | `logcat-matchmaking-key.txt`: `InvalidKeyException`, `No Location found for Key=Social/Matchmaking`; driver reports `KeyNotFoundException` | **FAIL**: observed build/runtime layout resolution defect; queue never started |

The HUD's Refresh tap alone produced no distinct value change, so it is not counted as proof of touch response; the Secure account modal open/close provides the positive touch observation. The modal was only inspected and closed: no email, password or linking request was entered. No owner clicks were used.

### UTC timeline

| UTC, 2026-12-26 | Action / evidence |
|---|---|
| 17:39:04 | Artifact/profile/protocol/RAM preflight completed without device or cloud access |
| Before 17:41 | Six-screen expectations written; READY requested; HOLD respected |
| 17:41:39.255 | Authorized public HTTPS status read: HTTP 200, ok true, 0 players, 6 entities, 6 enemies, achieved tick about 59.99 Hz; sole explicit status read |
| 17:41:40-41 | Device geometry/stay-awake saved; wake and keep-awake enabled |
| 17:41:51-53 | APK install Success; monkey launch |
| 17:42:34 | Guest login tap |
| 17:42:55 | Existing character selected |
| 17:43:05 | Play tapped; device log InWorld at 00:43:07 UTC+7 |
| 17:43:41-42 | HUD Refresh tap; M key reaches missing matchmaking layout |
| 17:44:05-08 | Friends F and chat T attempts blocked by social disconnect |
| 17:44:10 | Secure account modal opened by touch |
| 17:44:53-54 | Modal closed; Escape settings attempt |
| 17:45:29-31 | Menu settings attempt; in-world display/insets captured |
| 17:45:54 | Bottom-edge swipe reveals bars; HUD overlap screenshot |
| 17:46:21 | App force-stopped, stay-awake restored and confirmed; END reported |

### Evidence and verification

[`preflight.json`](2026-12-26-android-device-ui-check/preflight.json) and `build-log-excerpts.txt` establish build identity, ABI libraries, profile and protocol; `status-start.json` records the sole status read; `device-start.json` and `device-in-world.json` retain geometry/cutout/bar excerpts; `operations.jsonl` records inputs and teardown; `end.json` confirms cleanup. `source-review.txt` retains exact-SHA source excerpts, not a claim that those screens rendered.

Eleven screenshots are retained. The picker character name is black-box masked; the remaining inspected images contain no visible endpoint or identity. Originals are outside the repository only. `redaction.json` records screenshot masks and per-step log ranges. Filtered logs retain diagnostic headlines and omit repeated stack frames; the error-line counters include stack frames and are not counts of distinct exceptions. The login/picker and world-loading/HUD windows intentionally overlap; do not sum them. Device logs use UTC+7; the operations timeline uses host UTC. No errors are inferred from source-only inspection.

`evidence-files.txt` lists all **39 evidence files**: 11 screenshots, 11 log excerpts, 8 JSON documents, 1 JSONL operation stream, 5 Python scripts, 2 source/build excerpt files and the inventory. `checks.json` records **5/5 Python syntax checks passed, 8/8 JSON documents parsed, 18/18 JSONL records parsed across 1 file**, with zero failures. Python compilation and JSON parsing are the only executable checks; test suites are **NOT_RUN** by implementation-spec instruction (the verify session owns tests). A static redaction scan found zero targeted device serial, local user, character name, raw IPv4, endpoint-host or private-key markers; all 11 screenshots were inspected, with 1 identity mask. No files were staged or committed.

## Limitations

One phone, one resolution, low-end hardware, existing guest account. Report forms, their reason/note controls, submission payloads, settings controls, and matchmaking queue/cancel behavior remain untested because their screens were unreachable. The report rows are not graded visually from source. No second account, backend override, certificate copy, infrastructure change, SSH or owner input was used. Device-frametime procedure and J5 attempt 3 were read without changing that worktree.

Out-of-scope findings: social WebSocket TLS trust failures repeat throughout the session despite successful pinned HTTP authentication and sealed game connection; the content request uses an unreachable baked origin, leaving economy/HUD data unavailable; the optional Android asset-pack class is absent at startup. These were already related follow-ups in J5 attempt 3; this run records their observed UI impact without changing code or infrastructure. The missing `Social/Matchmaking` location is directly evidenced; the packaging cause was not investigated or fixed in this documentation-only task.

## Attempt 2 (2026-12-27)

### Objects and pre-use checks

Build / Development run **52020626189**, workflow attempt 1, succeeded on develop **c52a01ab501ae6939714a6b2d4c93957b85b6585** (PR #206 merged), cloud-test. Artifact `IndieRPGMMOAdventure_0.5.0_18_development_android_apk` was downloaded into a new empty directory outside the repository. APK SHA-256 **43941fa5b70afff356858887213a4360f6f3c06cc05dd402a21d23f77b1ad650**; package `com.cuvara.indierpgmmo`, version 0.5.0 / **18**. Aapt lists `armeabi-v7a` and `arm64-v8a`, with **6 native .so libraries per ABI** in the ZIP. Build excerpts confirm gateway/Nakama hosts and status URL from env True, status URL check passed, server key True, TLS pin True, transport key False; no values retained.

Manifest and lock read through GitHub contents at the full client SHA resolve Netcode v0.57.1 to **54a076d2e2c365add895b7e0be7286235eedb542**, `WireProtocolVersion.Current = 3`. The single authorized pre-GO public HTTPS `/status` GET (hostname used as SNI) returned **HTTP 200 at 2026-12-26 23:41:04.746Z**, ok true, zero players, six entities and six enemies. **It exposes neither protocol range nor deployed SHA.** The task lead explicitly authorized CD evidence instead: latest develop `cd.yml` run **51964962519**, success, head **f5b05e609e0db3f84978e1eaee01bcc908e58f99**, no newer CD run at review. Read-only exact-SHA `messages.go` / `version.go` give supported range **2..3**, containing Current 3. This deployed-SHA link is CD-run evidence, not a live server reading. No other pre-GO cloud request is made.

Preflight host free RAM **18,691,740 KiB (17.83 GiB)**, above 4 GiB. No Unity player, Docker or SSH process was found; no `unity-test.lock` was found in workspace/client searches. No local player, Docker or SSH is used. Phone remains untouched before GO. Target is the same SM-A025F, Android 12, 32-bit userland; geometry will be measured inside the window.

Read-only `git show` at the exact client SHA confirms a session-gated lower-left Settings HUD entry with `DocumentSafeArea`, volume slider, quality/language controls and confirmed logout; F/T social shortcuts and M matchmaking shortcut remain the opening routes. Friend/message Report controls require an eligible non-self row. `BackendCommandLine` reads `Environment.GetCommandLineArgs`; the Android launch will try Unity's `unity` intent extra `-cuvara-auto-login 0`, with effectiveness determined by observation. If startup auto-login persists, reach Login through Settings logout and record that route. No client checkout or source is edited.

### Registered procedure and PASS criteria (written before phone use)

The six-screen rules from Attempt 1 apply unchanged: PASS requires opening through adb, visibly responsive relevant controls, fit within measured display/cutout/status/navigation safe regions, and no Unity error or exception during the step. Observed touch/layout/safe-area/runtime defects are FAIL. A missing prerequisite or undeliverable adb input is FAIL-blocked with cause; source presence cannot establish PASS.

| Screen | Planned opening | Expected visible result and touch check |
|---|---|---|
| Login | Install verified APK; launch with auto-login override, or Settings logout if needed | Guest-login visible; tap reaches picker |
| HUD in world | Guest login, pick/create character, Play | HUD values real rather than placeholders; visible control responds; measure safe area with bars hidden and revealed by swipe |
| Settings | Lower-left HUD entry | Panel opens; change volume and restore original position/value; quality and language controls render; logout confirmation leads to Login |
| Report from friends | F keyevent, eligible friend row Report | Modal fits; reason/note/cancel respond; cancel unless target is controlled guest/test/bot |
| Report from chat | T keyevent, eligible message Report | Same modal checks; cancel; no eligible row is FAIL-blocked with cause |
| Matchmaking | M keyevent | Panel fits and controls respond; cancel any started queue before leaving |

Zero owner clicks. Every interaction is `adb shell input tap/swipe/keyevent`; screenshots use `exec-out screencap -p`. Wake with KEYCODE_WAKEUP, save stay-awake value, enable `svc power stayon usb`, restore the exact value at end. Read `/status` once at START after explicit GO, then install with `-r` (uninstall only tested package on signature mismatch). Only phone runs; no Windows player. Queue cancellation and all social checks precede final Settings logout where feasible. No report against an uncontrolled user is submitted. A second guest is optional only without owner input. Force-stop only the tested package, restore stay-awake and immediately send END; window under 40 minutes.

Attempt-2 evidence is isolated in [`attempt-2/`](2026-12-26-android-device-ui-check/attempt-2/). Originals stay outside the repository; only geometry lines from dumpsys are retained, no installed-package lists, and screenshot identities/endpoints must be black-box masked after inspection. The copied redactor anchors identity prefixes on word boundaries so `was thrown` remains intact.

### Results and window

GO/freeze START **2026-12-26 23:44Z**, deployment freeze on from 23:44Z, maximum 30 minutes, hard stop **2026-12-27 00:14Z**. Actual teardown recorded **2026-12-26 23:50:43.846Z**, **6 min 43.846 s** after START. Force-stop completed at 23:50:43.736Z; exact original stay-awake **7** restored at 23:50:43.846Z, then read back as 7 with app PID absent (`end.json`). END was sent immediately and relayed through the GO message thread; its message rounded teardown to the same second. No phone/cloud operations followed teardown. Zero owner clicks; all interaction used adb input. No report submitted, no queue started.

Device measurements match Attempt 1: **720x1600**, **280 dpi**, portrait, `armeabi-v7a,armeabi` on Android 12. Cutout inset top **45 px**, bounding rectangle **(272,0)-(448,45)**, waterfall zero. Status bar **(0,0)-(720,45)** and navigation **(0,1516)-(720,1600)**, height **84 px**. World geometry and bar visibility captured in `device-in-world.json`. With bars revealed, economy text starts below y=45, Level/Mana panel starts about y=51, Settings occupies about x=20..140/y=1402..1497, and Secure account sits about y=1498..1509: all stay above navigation y=1516. Content is still very small in the existing HUD/social panels; no minimum touch size was preregistered.

`adb install -r` encountered a signature mismatch, so only the tested package was uninstalled and the verified APK installed successfully. The initially assumed Unity activity did not produce a running app; two early screenshot attempts failed at PID lookup and their launcher images were excluded. Aapt identified the declared **UnityPlayerGameActivity**; launching that activity with Unity's `unity` extra `-cuvara-auto-login 0` displayed Login, with the log confirming `login: waiting for the login screen`. Because the package had been uninstalled first, Login would have appeared with or without the override; the override's effect is not established. The committed driver's launch line was corrected after the run; `operations.jsonl` row 5 is the as-run `UnityPlayerActivity` record, and the later launch attempt used the declared `UnityPlayerGameActivity`. No owner interaction or client change was used. Reinstall created a fresh guest; a character was created with adb keyevents, then Play entered the world. Early screenshots can precede asynchronous navigation; later captures establish the rendered Friends/Zone chat views.

All screenshot/log names in this table are relative to the attempt-2 folder. A Settings screenshot shows the world and visible entry because its panel never opened.

| Screen | How opened / screenshot | Touch | Safe area | Layout | Unity logcat | Verdict and cause |
|---|---|---|---|---|---|---|
| Login | Declared GameActivity with auto-login override; `screen-login.png`, `screen-picker.png` | Guest (360,742) reaches picker; name entered with keyevents, Create (360,803), Play (360,824) respond | Centered panel clear of cutout and bars | Fits, still tiny | `logcat-login.txt`: **1 E line**, launch `ClassNotFoundException` for optional AssetPackManager; auth succeeds, no social TLS exception in retained window | **FAIL**: unchanged clean-log rule is violated despite working guest login |
| HUD in world | Guest character / Play; `screen-hud.png`, `screen-hud-system-bars.png`, `screen-hud-touch.png` | Secure account (690,1503) opens modal; Close (360,850) dismisses it. Refresh (658,186) alone has no distinct visible change | **PASS**: measured cutout/status/navigation areas remain clear, including revealed bars | Real **Level 1, Mana 100, Gold 0, Gem 0, Experience 0**, Inventory (0), not placeholders after world load; fits | `logcat-hud.txt`: InWorld, verified sealed session, server protocol 3; **0 E lines**, no exception/content-fetch headline | **PASS**: visible touch response, real values, safe area and clean step log |
| Settings | Lower-left visible entry; `screen-settings-first.png`, `screen-settings-final.png` | First center tap (80,1450) at 23:49:19.4 landed while Zone chat still covered the screen; `screen-chat.png` is the capture taken 1.3 s after that tap. Later taps at 23:49:28.9, 23:49:37.8 and 23:50:08 were on the bare world; Enter retry and short swipe deliver successfully but never open panel | Entry itself fits above navigation; panel unavailable | Entry renders; panel/volume/quality/language/logout unavailable | `logcat-settings.txt`: **0 E lines**, no Settings navigation error; no open confirmation | **FAIL**: observed visible entry does not respond by opening its panel. Settings exists in this build, so this is an input failure rather than the Attempt-1 missing-screen FAIL-blocked; reversible control and logout steps remain untested |
| Report from friends | F retry opens Friends; `screen-friends.png` | Close (699,60) responds; no row Report target | Friends view fits between bars; report dialog unavailable | Friends shows **List is empty** | `logcat-friends.txt`: **0 E lines**, no disconnect/exception headline | **FAIL-blocked**: no eligible friend row; report dialog/reason/note/cancel cannot be tested |
| Report from chat | T retry opens Zone chat; `screen-chat.png` | Close (699,60) responds; no message Report target | Chat view fits between bars; report dialog unavailable | Zone chat shows **List is empty** | `logcat-chat.txt`: **0 E lines**, no disconnect/exception headline | **FAIL-blocked**: no eligible message row; no report dialog. Own messages would not create a non-self target |
| Matchmaking | M; `screen-matchmaking.png`, `screen-matchmaking-response.png` | Content field accepts keyevents; Queue (315,811) shows rejection; Close (402,802) responds | Centered panel clear of cutout and bars | Layout now resolves and fits; response remains **Not queued** with visible content/leader eligibility explanation | `logcat-matchmaking.txt`: **0 E lines**, but handled **MatchmakingClientException / InvalidArgument** warning after Queue | **FAIL** under the strict no-exception criterion. Layout defect is fixed; entered probe content was not known configured content, so this rejection does **not** establish a valid-content queue defect. No queue started, cancellation unavailable |

### Comparison with Attempt 1

| Screen | Attempt 1 -> Attempt 2 |
|---|---|
| Login | FAIL -> FAIL: guest navigation works both times; asset-pack launch exception remains, social TLS errors are absent from Attempt-2 captured diagnostics |
| HUD | FAIL -> PASS: revealed-bar overlap fixed; Level/Mana and economy values now real; no content-fetch warning in retained run diagnostics |
| Settings | FAIL-blocked -> FAIL: new visible, correctly placed entry exists, but repeated touches never open its panel; controls and logout untested |
| Report from friends | FAIL-blocked -> FAIL-blocked: prerequisite improved from disconnected service to an observed open, empty Friends list |
| Report from chat | FAIL-blocked -> FAIL-blocked: prerequisite improved from disconnected service to an observed open, empty Zone chat list |
| Matchmaking | FAIL -> FAIL: missing layout fixed; panel/touch/rejection render, but handled InvalidArgument exception violates strict rule; successful queue still untested |

### UTC timeline

| UTC | Action / evidence |
|---|---|
| 2026-12-26 23:41:04.746 | Sole authorized pre-GO status GET, HTTP 200; protocol/SHA not exposed |
| Before 23:44 | Expectations recorded; READY requested; HOLD respected without phone/cloud access |
| 23:44 | GO; freeze begins; hard stop 00:14Z |
| 23:45:00.683-23:45:03 | START status GET, geometry/stay-awake saved; wake and USB keep-awake enabled |
| 23:45:13-22 | Signature mismatch requires tested-package uninstall; install succeeds; initial activity assumption gives no running app |
| 23:45:50 | Declared GameActivity launched with auto-login override |
| 23:46:08-27 | Login captured, guest tapped, empty character picker reached |
| 23:46:45-23:47:17 | Character created via keyevents; Play tapped; world begins |
| 23:47:19 | InWorld and verified sealed session; server protocol 3 logged (device clock UTC+7) |
| 23:47:28-48 | Real HUD captured, bars revealed and measured, Secure account modal opened/closed |
| 23:47:48-23:49:20 | Social retries; Friends and Zone chat eventually render empty lists; no eligible report row |
| 23:48:13-40 | Matchmaking opens; probe content entered, Queue rejected as InvalidArgument, remains Not queued; panel closed |
| 23:49:28-23:50:33 | Settings entry repeatedly touched; panel never opens; final screenshot/log captured |
| 23:50:43 | App force-stopped; original stay-awake 7 restored and confirmed; END sent |

### Evidence, checks and limitations

`preflight.json`, `build-log-excerpts.txt` and `source-review.txt` establish exact build/profile/protocol inputs. `status-preflight.json` and `status-start.json` retain allowlisted health/contract fields only, excluding account/entity lists; hostnames never enter the repository. `device-start.json` and `device-in-world.json` contain only selected device facts and filtered geometry; raw dumpsys/package inventories are not retained. `operations.jsonl` records inputs and teardown. `redaction.json` specifies screenshot source mapping, masks and per-step device-clock log ranges. The retained log windows leave device time **06:47:49-06:48:13 UTC+7** uncovered, including the first Friends (F) and chat (T) attempts; raw logs are outside the repository and no retained raw source is available to widen the windows. Device clock is UTC+7, roughly one second behind host; correlation is approximate, and no latency result is claimed. Step windows overlap at transitions and must not be summed.

Eleven retained screenshots were visually inspected; the picker name and the notification-icon strip in `screen-hud-system-bars.png` are black-box masked, with the clock and status-bar geometry left readable. `screen-chat.png` was captured 1.3 s after the first Settings tap at 23:49:19.4, while Zone chat still covered the screen. Originals, early launcher images showing unrelated apps, intermediate captures and cumulative logs remain outside the repository. App install paths and the optional Android class package were redacted from the retained launch diagnostic while preserving its exception type and AssetPackManager cause. Only diagnostic headlines remain; a handled matchmaking exception at W severity is explicitly counted against the registered no-exception rule despite zero E lines for that step.

Limitations: one low-end phone/resolution, a fresh guest after signature-mismatch reinstall. No eligible non-self friend/message existed; a second guest was not created because one phone supplies no concurrent peer and the friend UI requires a peer identifier. No owner login, second device/player, backend override, infrastructure change, certificate copy, Docker or SSH was used. No report payload/submission, successful queue/cancel, Settings control restoration or Settings logout was tested. Input delivery succeeded, but the Settings entry did not open; the report records that observed UI defect without claiming its implementation cause. Matchmaking used probe content without evidence it was configured, so valid-content queue behavior is unresolved.

Out-of-scope findings: optional asset-pack class absence persists at launch; unsupported additional-light cookie format falls back to RGBA8. New Settings input interception is a possible implementation explanation only, not proven by this phone check. Social screen opening and the absence of repeated TLS errors support improvement, but no wire-level socket-handshake audit is claimed. Measurement tooling initially assumed the wrong Unity activity and attempted screenshots before a PID existed; the route was corrected using aapt, and those captures are excluded. No code/infrastructure fix was attempted.

Final verification: [`evidence-files.txt`](2026-12-26-android-device-ui-check/attempt-2/evidence-files.txt) lists **36 files**: 11 screenshots, 6 per-screen log excerpts, 6 Python scripts, 9 JSON documents, 1 JSONL stream and 3 TXT files (build/source excerpts and inventory). [`checks.json`](2026-12-26-android-device-ui-check/attempt-2/checks.json) records **6/6 Python syntax checks passed, 9/9 JSON documents parsed, 64/64 JSONL records parsed across 1 file**, zero failures, and no bytecode/cache files created. Command: `python -B backend/docs/measurements/2026-12-26-android-device-ui-check/attempt-2/check-evidence.py` with `RPG_FACTORY_WORKSPACE` set. Test suites: **NOT_RUN**, command `test suites`, implementation-spec instruction reserves them for verification.

[`privacy-scan.json`](2026-12-26-android-device-ui-check/attempt-2/privacy-scan.json) scans **24 text files**, including this report: **0** raw IPv4, endpoint-host, user/character UUID or private-key markers; **0** targeted device serial, local user or character-name values. The third-party package-ID pattern has **5** reviewed technical matches: **4** Unity launch-activity namespace references in driver/operation evidence and **1** optional class package in the redaction rule; **0** unrelated installed-app package IDs. No `CLOUD_TEST_*` values were available in this worker environment for targeted matching (count **0**); build extraction retains only named profile diagnostics, never environment dumps. All **11/11** exported screenshots were inspected; **2** screenshots have masks: the picker name and the system-bar notification-icon strip. No attempt-1 evidence file was modified; its section content is preserved apart from the explicitly authorized top result-line update.
