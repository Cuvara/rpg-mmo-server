"""Retain inspected, masked screenshots and per-step diagnostic headlines only."""
import json
import os
from pathlib import Path
import re
from PIL import Image, ImageDraw
from preflight import OUT, redact, utc

raw = Path(os.environ["UI_CHECK_RAW"])
config = json.loads((OUT / "redaction.json").read_text())
counts = {}
for label, window in config["windows"].items():
    lines = (raw / ("logcat-" + config.get("log_sources", {}).get(label, label) + ".txt")).read_text(encoding="utf-8").splitlines()
    selected = []
    errors = 0
    for line in lines:
        match = re.match(r"(\d\d-\d\d \d\d:\d\d:\d\d)\.\d+\s+\d+\s+\d+\s+([A-Z]) Unity\s*:\s*(.*)", line)
        if not match or not window[0] <= match[1] < window[1]:
            continue
        severity, message = match[2], match[3]
        errors += severity == "E"
        headline = re.match(r"(?:[\w.]+Exception\b|Curl error|Unable to|Error\b)", message)
        warning = severity == "W" and bool(message) and not re.match(r"[\w.`]+(?:[:<]|\()", message)
        if message.startswith("[") or headline or warning:
            selected.append(redact(line))
    (OUT / ("logcat-" + label + ".txt")).write_text("Device clock UTC+7; " + window[0] + " <= timestamp < " + window[1] + ".\nUnity diagnostic headlines only; stack frames omitted.\n" + ("\n".join(selected) + "\n" if selected else ""), encoding="utf-8")
    counts[label] = dict(headlines=len(selected), error_lines_including_stack=errors, device_start=window[0], device_end_exclusive=window[1])
for name, rectangles in config["screenshot_masks"].items():
    image = Image.open(raw / config.get("screenshot_sources", {}).get(name, name.removeprefix("screen-"))).convert("RGB")
    draw = ImageDraw.Draw(image)
    for rectangle in rectangles:
        draw.rectangle(rectangle, fill="black")
    image.save(OUT / name)
config.update(utc=utc(), screenshot_count=len(config["screenshot_masks"]), logs=counts, raw_originals="Outside repository only", redaction_regex="Word boundaries anchor identity prefixes; diagnostic phrase 'was thrown' is preserved")
(OUT / "redaction.json").write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
sheet = Image.new("RGB", (1080, 4 * 624), "#dddddd")
draw = ImageDraw.Draw(sheet)
for i, name in enumerate(config["screenshot_masks"]):
    picture = Image.open(OUT / name).convert("RGB")
    picture.thumbnail((270, 600))
    x, y = i % 4 * 270, i // 4 * 624
    sheet.paste(picture, (x, y + 24))
    draw.text((x + 4, y + 4), name.removeprefix("screen-"), fill="black")
sheet.save(raw / "review-exported.png")
print(json.dumps(dict(screenshots=config["screenshot_count"], logs=counts), indent=2))
