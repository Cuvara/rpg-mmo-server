"""Keep diagnostic excerpts and masked screenshots; raw captures stay outside git."""
from collections import Counter
import json
import os
from pathlib import Path
import re
import shutil
from PIL import Image, ImageDraw
from preflight import OUT, redact, utc

raw = Path(os.environ["UI_CHECK_RAW"])
backup = raw / "original-text"
backup.mkdir(exist_ok=True)
for path in OUT.iterdir():
    if path.suffix in (".txt", ".json", ".jsonl"):
        if not (backup / path.name).exists():
            shutil.copy2(path, backup / path.name)

# Retain only this display's geometry and tested app focus, excluding other apps.
for name in ("device-start.json", "device-in-world.json"):
    data = json.loads((backup / name).read_text(encoding="utf-8"))
    for key in ("display", "window"):
        data[key] = [redact(line.strip()) for line in data[key].splitlines() if any(token in line for token in ("mStableDisplaySize=", "initCutout=", "baseCutout=", "mDisplayCutout=", "InsetsSource type=ITYPE_STATUS_BAR", "InsetsSource type=ITYPE_NAVIGATION_BAR", "mCurrentFocus="))]
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")

# Preserve salient diagnostic headlines, excluding stack-frame repetition.
windows = {
    "login": ("00:41:52", "00:42:55"),
    "picker": ("00:42:33", "00:43:04"),
    "world-loading": ("00:43:04", "00:43:08"),
    "hud": ("00:43:04", "00:43:41"),
    "matchmaking-key": ("00:43:41", "00:44:05"),
    "friends-key": ("00:44:05", "00:44:07"),
    "chat-key": ("00:44:07", "00:44:10"),
    "screen-menu": ("00:44:10", "00:44:54"),
    "settings-escape": ("00:44:54", "00:45:29"),
    "settings-menu": ("00:45:29", "00:45:54"),
    "hud-system-bars": ("00:45:54", "00:46:00"),
}
all_lines = (backup / "logcat-hud-system-bars.txt").read_text(encoding="utf-8").splitlines()
counts = {}
for label, (start, end) in windows.items():
    selected = []
    errors = 0
    for line in all_lines:
        match = re.match(r"12-27 (\d\d:\d\d:\d\d)\.\d+\s+\d+\s+\d+\s+([A-Z]) Unity\s*:\s*(.*)", line)
        if not match or not start <= match[1] < end:
            continue
        severity, message = match[2], match[3]
        errors += severity == "E"
        headline = re.match(r"(?:[\w.]+Exception\b|Curl error|Unable to|Error\b)", message)
        warning_headline = severity == "W" and bool(message) and not re.match(r"(?:[\w.]+(?:[:<]|\())", message)
        if message.startswith("[") or headline or warning_headline:
            selected.append(redact(line))
    text = "Device clock UTC+7; 2026-12-27 " + start + " <= timestamp < " + end + ".\nUnity diagnostic headlines only; stack frames omitted.\n" + "\n".join(selected) + "\n"
    (OUT / ("logcat-" + label + ".txt")).write_text(text, encoding="utf-8")
    counts[label] = dict(headlines=len(selected), error_lines_including_stack=errors, device_start=start, device_end_exclusive=end)

# Keep short source excerpts with original source line numbers.
source = (backup / "source-review.txt").read_text(encoding="utf-8")
parts = re.split(r"\n\n(?=Assets/|docs/)", source)
source_out = ["Read-only GitHub contents at exact client SHA; local git object unavailable."]
for part in parts:
    lines = part.splitlines()
    if not lines:
        continue
    excerpt = [f"{i}: {line}" for i, line in enumerate(lines[1:], 1) if any(token in line for token in ("Keyboard.current", "Key.wasPressedThisFrame", "keyboard.mKey", "Cannot open", "IsConnected", "reportButton", "ReportPlayer", "RegisterScreen<", "SecureAccount", "KeyNotFoundException", "did not open", "public const string AssetKey"))]
    if excerpt:
        source_out.append(lines[0] + "\n" + "\n".join(excerpt))
(OUT / "source-review.txt").write_text(redact("\n\n".join(source_out)) + "\n", encoding="utf-8")

masks = {}
for path in raw.glob("*.png"):
    if path.name == "hud-detail.png":
        continue
    image = Image.open(path).convert("RGB")
    rectangles = [(298, 754, 402, 780)] if path.stem == "picker" else []
    draw = ImageDraw.Draw(image)
    for rectangle in rectangles:
        draw.rectangle(rectangle, fill="black")
    image.save(OUT / ("screen-" + path.name))
    masks["screen-" + path.name] = rectangles

for path in OUT.iterdir():
    if path.suffix in (".json", ".jsonl", ".txt"):
        path.write_text(redact(path.read_text(encoding="utf-8")).replace("https://github.com/", "source:"), encoding="utf-8")
result = dict(utc=utc(), screenshot_count=len(masks), screenshot_masks=masks, mask_reason="Character display name at picker; no other visible identity or endpoint in inspected screens", logs=counts, raw_originals="Outside repository only", text_scope="App diagnostic headlines; display/cutout/bar geometry; exact source excerpts")
(OUT / "redaction.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
print(json.dumps(result, indent=2))
