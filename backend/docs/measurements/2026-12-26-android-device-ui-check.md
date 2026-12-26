# Android device UI check: SM-A025F

**Result: FAIL. Six screens graded: 0 PASS, 3 FAIL, 3 FAIL-blocked.** Login reaches the picker, but fails the registered clean-log criterion; HUD overlaps revealed system bars; matchmaking cannot load its layout. Friends/chat reporting and settings could not be opened. Expectations below were written before phone input or cloud requests and are retained unchanged.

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
