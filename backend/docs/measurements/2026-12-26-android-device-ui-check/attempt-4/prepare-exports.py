"""Offline Settings-only screenshot selection, log ranges and diagnostic audit."""
import json
import os
from pathlib import Path
import re
from PIL import Image, ImageDraw
from preflight import OUT, utc

raw = Path(os.environ["UI_CHECK_RAW"])
names = ["login", "picker-created", "settings-unobstructed", "settings-first",
         "volume-changed", "volume-closed", "volume-reopened", "quality-tapped",
         "quality-reopened", "language-tapped", "values-restored", "restored-reopened",
         "secure-open", "secure-closed", "logout-confirmation", "logout-login"]
masks = {"screen-" + name + ".png": [] for name in names}
masks["screen-picker-created.png"] = [[298, 735, 400, 755]]
windows = {
    "prerequisites": ["12-27 12:10:53", "12-27 12:12:12"],
    "settings-entry": ["12-27 12:12:12", "12-27 12:12:25"],
    "volume": ["12-27 12:12:25", "12-27 12:12:53"],
    "quality": ["12-27 12:12:53", "12-27 12:13:12"],
    "language": ["12-27 12:13:12", "12-27 12:13:18"],
    "persistence-restoration": ["12-27 12:13:18", "12-27 12:13:40"],
    "secure-account": ["12-27 12:13:40", "12-27 12:13:59"],
    "logout": ["12-27 12:13:59", "12-27 12:14:15"],
}
config = dict(screenshot_masks=masks, windows=windows,
              log_sources={label: "logout-login" for label in windows},
              screenshot_sources={"screen-" + name + ".png": name + ".png" for name in names},
              inspection="Selected source and exported screenshots inspected; picker name black-box masked. No notification icons or endpoints visible; system bars were not revealed. Originals and review sheet outside repository only.",
              log_coverage="One process, continuous non-overlapping step windows through final Login capture. Device UTC+7, about 0.6 second behind host; ranges include each input with margin. No later UI step before teardown.")
(OUT / "redaction.json").write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
log = (raw / "logcat-logout-login.txt").read_text(encoding="utf-8")
diagnostics = [line.strip() for line in log.splitlines() if "[Settings]" in line]
audit = dict(utc=utc(), diagnostics=diagnostics, markers={name: len(re.findall(pattern, log)) for name, pattern in {
    "settings_first_tap": r"\[Settings\] first tap", "settings_entry_pressed": r"\[Settings\] entry pressed",
    "settings_logout": r"\[Settings\] logout", "exception_mentions": r"\b\w*Exception\b",
    "unity_error_lines": r" E Unity\s*:", "class_not_found": "ClassNotFoundException",
    "asset_pack_manager": "AssetPackManager"}.items()},
    owner_clicks=0, peer_harness=False, worker_nakama_calls=0,
    volume=dict(original="maximum, normalized 1.00", changed="estimated 0.39 from thumb position", reopened="same thumb center x=300", restored="maximum, normalized 1.00", restored_reopened=True),
    quality=dict(before="Mobile", after="Mobile", choice_count=1, enabled=False, change_verdict="FAIL-blocked", reason="No alternate Android quality level ships"),
    language=dict(before="English", after="English", mode="render-only", verdict="PASS"),
    diagnostic_limitation="One-shot first-tap handler ran at guest-login tap, not Settings; picked guest in EconomyUI-container. Entry event independently confirms Settings tap.")
(OUT / "run-audit.json").write_text(json.dumps(audit, indent=2) + "\n", encoding="utf-8")
sheet = Image.new("RGB", (1080, 4 * 624), "#dddddd")
draw = ImageDraw.Draw(sheet)
for i, name in enumerate(names):
    picture = Image.open(raw / (name + ".png")).convert("RGB")
    picture.thumbnail((270, 600))
    x, y = i % 4 * 270, i // 4 * 624
    sheet.paste(picture, (x, y + 24))
    draw.text((x + 4, y + 4), name, fill="black")
sheet.save(raw / "review-source.png")
print(json.dumps(audit, indent=2))
