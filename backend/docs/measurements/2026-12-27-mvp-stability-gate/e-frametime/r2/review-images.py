"""Offline privacy masks for screenshots; originals remain outside repositories."""
import argparse
import json
import os
from pathlib import Path

from PIL import Image, ImageDraw

BASE = Path(__file__).resolve().parent
PRIVATE = Path(os.environ["GATE_E_PRIVATE"])

p = argparse.ArgumentParser()
p.add_argument("label")
p.add_argument("--export-settings", action="store_true")
a = p.parse_args()
with Image.open(PRIVATE / ("screen-" + a.label + ".png")) as source:
    assert source.size == (720, 1600), "Inspect changed layout before using registered masks"
    image = source.convert("RGB")
    image.info.clear()
    if a.export_settings:
        # Settings panel only; excludes character identity and system status bars.
        image = image.crop((60, 305, 660, 1256))
        image.save(BASE / ("quality-" + a.label + ".png"))
    else:
        draw = ImageDraw.Draw(image)
        draw.rectangle((0, 0, 720, 305), fill="black")
        draw.rectangle((0, 1450, 720, 1600), fill="black")
        if "picker" in a.label:
            draw.rectangle((0, 650, 720, 810), fill="black")
        image.save(PRIVATE / ("review-" + a.label + ".png"))
print(json.dumps(dict(label=a.label, original_exported=False,
    settings_panel_exported=a.export_settings, visual_review_still_required=True)))
