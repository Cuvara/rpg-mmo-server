# Device UI leg: gate-d-20261227

**Leg verdict: PASS (10 of 10 rows PASS, 0 FAIL, 0 FAIL-blocked, 0 NOT_RUN).** The two parent-side report reads are still pending after END.

Run id `gate-d-20261227`. Android build run 52119321551 at client develop `17be89d9bfec4520188d168662e7832398ce69b9`, cloud-test profile, with Low as the default. `preflight.json` and `android-build-excerpts.txt` verify the artifact. Phone: Samsung SM-A025F, Android 12, 720x1600, 280 dpi, portrait. The leg reused the app that leg e installed. This worker ran zero installs and zero uninstalls.

This is a redispatch on Claude (SAME_MODEL fallback after Codex returned 401 token_revoked). The offline preparation in this directory came from the earlier Codex worker and was reused unchanged, except that this worker added `redaction.json`.

Criteria: the preregistered rows in [the gate record](../../2026-12-27-mvp-stability-gate.md). These are the attempt 3/4 rules from `2026-12-26-android-device-ui-check.md`. Each screen must open, respond to touch and fit the safe area. Each step's own logcat time range must contain zero Unity `E` lines and zero `Exception` mentions.

## Window

| Item | Value |
|---|---|
| Parent FREEZE GO | START 2026-12-27 15:31:42Z, hard stop 16:01:42Z (`window.json`) |
| First phone command | 15:33:04Z (`device-start.json`, `operations.jsonl`) |
| Phone I/O END | **15:43:18.1Z**, so the run took 11 min 36 s of the 30 min window |
| End state | App force-stopped (pid absent). Quality Low, master volume at maximum. The OS settings were restored to the leg e originals from `../e-frametime/original-settings.json`: `accelerometer_rotation 1`, `user_rotation 0`, `stay_on_while_plugged_in 7`, all read back (`end.json`) |
| Host | No Windows player was used. No VM access. Phone input went only through adb, and the owner made zero clicks |

Leg e left the app running, with no end file. At this leg's start the phone read `accelerometer_rotation 0` and `user_rotation 0`, with stay-awake at 2 (`device-start.json`). The coordinator gave this leg the cleanup duty, so `end.json` restores the values that leg e recorded before its own window. It does not restore the values seen at this leg's start.

## Results

The log columns count Unity lines in each step's device-clock range (UTC+7). `redaction.json` gives the exact ranges, and the redacted excerpts are in `logcat-<step>.txt`. Screenshots are `screen-*.png`, with identity text masked.

| Row | Input and observation | Unity E / Exception | Verdict |
|---|---|---|---|
| Login | Force-stop, then launch with `-cuvara-auto-login 0`. The Login panel renders (`screen-01-login.png`). Play as guest (360,741) reaches the character picker (`screen-01-picker.png`). Play (360,824) reaches `map_01` with a sealed, verified session. The panel is centred, clear of the 45 px cutout and of both bars | 0 / 0 | **PASS** |
| HUD | In world: Level 1, Mana 100, Gold/Gem/Experience 0, Inventory (0), the lower-left Settings button and the Secure account button (`screen-02-hud.png`). Everything fits between the bars | 0 / 0 | **PASS** |
| Settings: open | One tap on the Settings button (80,1449) opens the panel. Log: `[Settings] entry pressed: opening`. Panel shows Master volume, Graphics quality (Mobile, Low with Low selected), Language (English), Log out and Back (`screen-03-settings-open.png`). This fixes the attempt 3 Settings FAIL | 0 / 0 | **PASS** |
| Settings: volume | Slider tap (360,497) moves the thumb from maximum to 50% (`screen-04-...`). It was later restored with a tap at (630,497) and confirmed at maximum in `screen-19-logout-confirm-low.png` | 0 / 0 | **PASS** |
| Settings: quality Low -> Mobile -> Low | Each tap re-creates the URP pipeline. The log shows `UniversalRenderPipelineAsset:CreatePipeline` with its `Additional Lights Cookie Format` W line at 22:35:24.854 (Mobile), 22:35:29.142 (Low), 22:35:56.350 (Mobile again, for persistence) and 22:36:50.041 (Low restored). The checkbox state matches each tap. The client prints no dedicated quality line, so pipeline re-creation is the applied-proof | 0 / 0 | **PASS** |
| Settings: language | The build ships one choice. The panel reads "English is the available client language.", and a tap on English (100,917) leaves English selected with no error. Under the preregistered single-locale rule, no change-and-back is possible and no switch is claimed | 0 / 0 | **PASS** (single-locale rule) |
| Settings: persistence | Set Mobile with volume at 50%, Back, force-stop and relaunch, then guest, Play and Settings: Mobile and 50% are kept (`screen-05-persistence-after-relaunch.png`). Then restored to Low and maximum volume | 0 / 0 | **PASS** |
| Secure account | The Secure account button (690,1503) opens "Secure your account" with Email, Password, Link email and Close (`screen-18-secure-account.png`). Close (360,849) dismisses it. Nothing was typed and no identity was linked | 0 / 0 | **PASS** |
| Report from friends | Scripted peer-1 sent `friend_add` (peer `friend_list` read `invite_sent`). A long-press F opens Friends with an incoming row (Accept, Remove, Report) (`screen-06`). Report (184,79) opens "Report player" for peer-1. Reason Other, note `TEST_FRIENDS_CONTROLLED_PEER_GATE_D`, keyboard hidden, then **one** Send report at 15:39:40.091Z shows "Report sent. Thank you." (`screen-07..09`) | 0 / 0 | **PASS**; parent read pending |
| Report from chat | Peer-1 posted one TEST zone message to `zone.cuvara.map_01` over a TLS-verified realtime socket. A long-press T opens Zone chat with three TEST rows: peer-1's row on top, and two older rows from the attempt 3 peers. Report on peer-1's row (147,77) opens "Report player … about a chat message" naming the same peer-1. Reason Other, note `TEST_CHAT_CONTROLLED_PEER_GATE_D`, then **one** Send report at 15:40:43.741Z shows "Report sent. Thank you." (`screen-10..13`) | 0 / 0 | **PASS**; parent read pending |
| Matchmaking: empty catalog | A long-press M opens Matchmaking with "Not queued." and `No matchmaking content is available in this build.` (`screen-14`). A tap on Queue (317,808) leaves it Not queued and sends no request | 0 / 0 | **PASS** |
| Matchmaking: dungeon_01 queue + cancel | Force-stop, then relaunch with `-cuvara-matchmaking-content dungeon_01`, guest and Play. M opens with content `dungeon_01` (`screen-15`). Queue (317,818) gives "Queued for dungeon_01 since 15:42:05 UTC." (`screen-16`). Cancel queue (359,801) gives "Not queued." (`screen-17`). No match was expected with one player | 0 / 0 | **PASS** |
| Logout (last) | Settings shows Low and maximum volume. Log out (360,1074) asks "Log out and return to login?" (`screen-19`). Confirm logout (360,1211) logs `[Settings] logout` and `State -> Ended`, and the Login panel returns (`screen-20`) | 0 / 0 | **PASS** |

Counted as the ten preregistered steps in `redaction.json` (login, HUD, settings volume/quality/language, persistence, friends, chat, matchmaking empty, matchmaking content, secure account, logout): **10 PASS**. Across all four app processes this leg started (pids redacted; the excerpts come from the final full-process logcat of each), there are **0** Unity `E` lines and **0** `Exception` mentions. The W lines are the URP cookie-format fallback on each pipeline creation, plus stack frames.

## Pending parent evidence

The parent should read `moderation_reports_list` on the VM after END. Expected: two open reports from phone-1 against the same peer-1. Notes `TEST_FRIENDS_CONTROLLED_PEER_GATE_D` (Submit 15:39:40Z) and `TEST_CHAT_CONTROLLED_PEER_GATE_D` (Submit 15:40:43Z). The client does not display a server report id. The peer account, its friend request and the reports are left in place.

## UTC timeline (2026-12-27)

| UTC | Action |
|---|---|
| 15:31:42 | Parent GO, freeze START |
| 15:33:04-07 | Device facts and original settings saved, wake, USB stay-awake, portrait lock verified 0/0 |
| 15:33:14 | Launch brought leg e's still-running process to front, already in world (`01-login` capture is not used) |
| 15:33:51-15:34:45 | Force-stop and fresh launch, Login, guest, picker, Play, in world. Phone account reference read to an outside-repository bridge |
| 15:34:53-55 | Peer-1 authenticates (TLS verified), `friend_add` to phone-1, `friend_list` invite_sent, one TEST zone message |
| 15:35:05-36 | Settings opens. Volume 50%, Mobile, Low, English tap |
| 15:35:56-15:36:41 | Mobile set, Back, force-stop and relaunch, guest, Play, Settings shows Mobile and 50% kept |
| 15:36:50-55 | Restore Low and maximum volume, Back |
| 15:36:57-15:38:24 | Plain `input keyevent` F, Escape+F and M give no response (see deviations) |
| 15:38:37 | Long-press F opens Friends |
| 15:38:50-15:39:45 | Friends report: open, Other, TEST note, one Submit 15:39:40.091, sent |
| 15:39:58-15:40:49 | Chat report: long-press T, open, Other, TEST note, one Submit 15:40:43.741, sent |
| 15:41:02-15:41:15 | Matchmaking empty catalog, Queue tap stays Not queued, Close |
| 15:41:15-15:42:22 | Content-arm relaunch, in world, M, Queue 15:42:05, Cancel, Not queued |
| 15:42:35-15:42:44 | Secure account opens, Close |
| 15:42:46-15:43:07 | Settings (Low, maximum volume), Log out, Confirm, Login screen |
| 15:43:17.8-15:43:18.1 | Force-stop, restore stay-awake 7 and rotation 1/0, read back, END |

## Deviations and limitations

- **Keyboard shortcuts need a long press at 30 fps.** A plain `adb shell input keyevent KEYCODE_F` (and `KEYCODE_M`) was ignored three times. `input keyevent --longpress` worked on the first try for F, T and M. The client polls `Keyboard.current.<key>.wasPressedThisFrame` (`SocialSceneDriver`, `MatchmakingSceneDriver` at the client SHA). A press and release delivered inside one 33 ms frame, now that Android targets 30 fps, is likely dropped. This is test harness input only; touch players do not use these shortcuts. Out of scope, but worth noting for future device runs: use `--longpress`.
- The first `launch` found leg e's process still running and in world. A fresh force-stop and launch provided the observed Login row.
- The friends report used the pending incoming request row (Report next to Accept/Remove), without accepting first. Attempt 3 accepted first. Both are controlled peer rows.
- The persistence step's last ~3 s before force-stop (22:35:57-22:36:00 device clock) is not in a retained logcat. The relaunched process's whole log is covered.
- The quality applied-proof is URP pipeline re-creation plus checkbox state, because the client logs no explicit quality line.
- Language is single-locale (English only), so no change-and-back was possible. This was registered beforehand and is not a FAIL.
- One phone, one resolution, one guest account per process (the same phone account across the relaunches).
- Raw screenshots, full logcats and identity bridges stay outside the repository in the OS temp directory. Peer secrets were read only into process memory from the parent's 0600 files and were never printed.

## Files

Scripts reused from the prep: `common.py`, `device.py`, `peer.py`, `export-evidence.py`, `scan-evidence.py`, `preflight.py`. Records: `window.json`, `device-start.json`, `installed-package.json`, `operations.jsonl`, `peer-operations.jsonl`, `report-submissions.json`, `end.json`, `redaction.json`, `logcat-*.txt` (10), `screen-*.png` (21), `privacy-scan.json`, `evidence-files.txt`.
