"""Export manually reviewed screenshots and complete per-step diagnostic counts."""
import json
import re
from PIL import Image, ImageDraw
from common import OUT, RAW, redact, save, utc


def main():
    config = json.loads((OUT / "redaction.json").read_text(encoding="utf-8"))
    counts = {}
    for label, item in config["steps"].items():
        lines = (RAW / ("logcat-" + item["source"] + ".txt")).read_text(encoding="utf-8").splitlines()
        selected = []
        errors = exceptions = 0
        for line in lines:
            match = re.match(r"(\d\d-\d\d \d\d:\d\d:\d\d\.\d+)\s+\d+\s+\d+\s+([A-Z]) Unity\s*:\s*(.*)", line)
            if not match or not item["start"] <= match[1] < item["end"]:
                continue
            severity, message = match[2], match[3]
            errors += severity == "E"
            exceptions += bool(re.search(r"\b\w*Exception\b", message))
            # Keep every error/exception and all diagnostic headlines. No E-line can be hidden by headline filtering.
            if severity == "E" or re.search(r"\b\w*Exception\b", message) or message.startswith("[") or re.match(r"(?:Curl error|Unable to|Error\b)", message):
                selected.append(redact(line))
        header = "Device clock UTC+7; " + item["start"] + " <= timestamp < " + item["end"] + ".\n"
        (OUT / ("logcat-" + label + ".txt")).write_text(header + "\n".join(selected) + "\n", encoding="utf-8")
        counts[label] = dict(error_lines=errors, exception_mentions=exceptions, retained_lines=len(selected), **item)
    for name, item in config["screenshots"].items():
        assert item["reviewed"] is True, "Review original pixels before export"
        picture = Image.open(RAW / item["source"]).convert("RGB")
        draw = ImageDraw.Draw(picture)
        for box in item["masks"]:
            draw.rectangle(box, fill="black")
        picture.save(OUT / name)
    config.update(utc=utc(), logs=counts, originals="Outside repositories only")
    save("redaction.json", config)
    print(json.dumps(dict(screenshots=len(config["screenshots"]), logs=counts), indent=2))


if __name__ == "__main__":
    main()
