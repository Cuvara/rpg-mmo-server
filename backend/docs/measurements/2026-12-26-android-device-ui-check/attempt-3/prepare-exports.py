"""Offline, explicit selection of inspected screenshots and continuous log windows."""
import json
import os
from pathlib import Path
import re
from preflight import OUT, utc

raw = Path(os.environ["UI_CHECK_RAW"])
names = [
    "login", "picker-created", "hud", "hud-system-bars", "hud-secure-final",
    "friends-invite", "report-friends-open", "report-friends-reason",
    "report-friends-filled", "report-friends-result", "chat-after-back",
    "report-chat-open", "report-chat-reason", "report-chat-filled", "report-chat-result",
    "matchmaking-empty", "matchmaking-empty-tap", "matchmaking-content-ready",
    "matchmaking-ticket", "matchmaking-cancel-result", "settings-unobstructed",
    "settings-first", "settings-final",
]
masks = {"screen-" + name + ".png": [] for name in names}
masks["screen-picker-created.png"] = [[305, 736, 398, 754]]
masks["screen-hud-system-bars.png"] = [[106, 0, 207, 45]]
masks["screen-friends-invite.png"] = [[4, 73, 79, 91]]
for name in ("report-friends-open", "report-friends-reason", "report-friends-filled"):
    masks["screen-" + name + ".png"] = [[292, 725, 445, 750]]
masks["screen-chat-after-back.png"] = [[3, 74, 43, 101]]
for name in ("report-chat-open", "report-chat-reason", "report-chat-filled"):
    masks["screen-" + name + ".png"] = [[292, 720, 445, 750]]
windows = {
    "login": ["12-27 09:34:37", "12-27 09:35:59"],
    "hud-early": ["12-27 09:35:59", "12-27 09:36:20"],
    "friends": ["12-27 09:36:19", "12-27 09:39:32"],
    "chat": ["12-27 09:39:32", "12-27 09:42:26"],
    "matchmaking-empty": ["12-27 09:42:26", "12-27 09:43:38"],
    "relaunch": ["12-27 09:43:58", "12-27 09:44:52"],
    "matchmaking-content": ["12-27 09:44:52", "12-27 09:46:36"],
    "hud-touch": ["12-27 09:46:36", "12-27 09:47:32"],
    "settings": ["12-27 09:47:32", "12-27 09:48:40"],
}
sources = {name: "hud-secure" if name in ("login", "hud-early", "friends", "chat", "matchmaking-empty") else "settings-final" for name in windows}
config = dict(screenshot_masks=masks, windows=windows, log_sources=sources,
              screenshot_sources={"screen-" + name + ".png": name + ".png" for name in names},
              inspection="All 23 selected source screenshots visually inspected; identity masks on picker, friend row, chat rows and report targets, plus notification icons. Exported results must be inspected again. All intermediate/raw images remain outside repository.",
              log_coverage="Continuous step ranges in each process; first cumulative source ends at 09:43:37, before force-stop/relaunch 09:43:52. No phone input in the unrecorded idle interval. Second process Unity diagnostics start 09:43:58. Device UTC+7; host UTC; about one second offset, no latency claim.")
(OUT / "redaction.json").write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
markers = {}
for label, source in (("initial_process", "hud-secure"), ("content_process", "settings-final")):
    text = (raw / ("logcat-" + source + ".txt")).read_text(encoding="utf-8")
    markers[label] = {name: len(re.findall(pattern, text, re.I)) for name, pattern in {
        "class_not_found": "ClassNotFoundException", "asset_pack_manager": "AssetPackManager",
        "settings_entry_pressed": r"\[Settings\] entry pressed", "unknown_content": "unknown content",
        "exception_mentions": r"\b\w*Exception\b", "unity_error_lines": r" E Unity\s*:"
    }.items()}
peer_rows = [json.loads(line) for line in (OUT / "peer-operations.jsonl").read_text().splitlines()]
audit = dict(utc=utc(), markers=markers, peer=dict(authentications=sum(row["action"] == "authenticate" for row in peer_rows),
    total_test_chat_messages=sum(row.get("messages", 0) for row in peer_rows), reports_submitted=2,
    report_target="peer-1 (third guest only)", phone="phone-1", account_cleanup="All three guests left per parent instruction; no delete called",
    alias_limitation="As-run peer process logs reused peer-1 across restarts; authentication rows in order identify auxiliary guest 1, auxiliary guest 2, then the sole report-target peer. The second and third guests each posted one message; the third alone friended phone-1.",
    harness_deviations=["First noninteractive serve authenticated then stdin EOF ended the process; token/device id unrecoverable.", "Second interactive peer native friends REST calls refused by server hooks; it posted one TEST message then quit.", "Harness corrected to game-scoped friend_add/friend_list RPCs, requiring a third guest because credentials were memory-only."]),
    submits=[dict(dialog="friends", utc="2026-12-27T02:39:02.943Z", reason="other", note="TEST_FRIENDS_CONTROLLED_PEER", ui_success=True),
             dict(dialog="chat", utc="2026-12-27T02:41:58.425Z", reason="other", note="TEST_CHAT_CONTROLLED_PEER", ui_success=True)],
    source="Marker counts from cumulative Unity-filtered phone logs; submit timestamps from audited adb input; parent read tracked separately")
(OUT / "run-audit.json").write_text(json.dumps(audit, indent=2) + "\n", encoding="utf-8")
print(json.dumps(audit, indent=2))
