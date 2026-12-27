"""Export reviewed screenshots and scan only attempt-2 evidence and the record."""
import argparse
import json
import os
from pathlib import Path
import re
from PIL import Image, ImageDraw
from preflight import OUT

PACKAGE_ID = re.compile(r"(?<![\w.-])(?:com|org|net|io|co|me|vn|tv|app|ru|jp|kr|cn|edu|gov|id|info|uk|de|fr|us)\.[A-Za-z_][\w-]*(?:\.[A-Za-z_][\w-]*)*\b")
CODE = {"com.company.build-pipeline", "com.cuvara.netcode", "com.cysharp.unitask", "com.unity.modules.physics", "com.unity.modules.unitywebrequest", "org.nuget.system.runtime.compilerservices.unsafe", "com.unity3d.player.UnityPlayerGameActivity"}
PATTERNS = dict(addresses=r"\b(?:\d{1,3}\.){3}\d{1,3}\b", deployment_hosts=r"\b[\w.-]+[.](?:sslip|nip)[.]io\b", uuid_identities=r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", jwt_tokens=r"\beyJ[\w-]+\.[\w-]+\.[\w-]+\b", pem_blocks="-----BEGIN "+r"[A-Z ]+"+"-----", local_user_paths=r"[A-Z]:[/\\]Users[/\\](?!<)[^/\\\s]+")


def other_apps(text):
    text = text.replace(r"\n", "  ").replace(r"\r", "  ").replace(r"\t", "  ")
    return [m[0] for m in PACKAGE_ID.finditer(text) if m[0] not in CODE and not m[0].startswith("com.cuvara.indierpgmmo")]


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--export", action="store_true")
    a = p.parse_args()
    config = json.loads((OUT/"redaction.json").read_text())
    if a.export:
        raw = Path(os.environ["FRAMETIME_RAW"])
        for name, masks in config["screenshot_masks"].items():
            with Image.open(raw/name) as source:
                image = source.convert("RGB")
                draw = ImageDraw.Draw(image)
                for box in masks:
                    draw.rectangle(box, fill="black")
                image.save(OUT/name)
    paths = sorted(x for x in OUT.iterdir() if x.is_file() and x.suffix in (".py", ".json", ".jsonl", ".md", ".txt"))
    paths += [OUT.parents[1]/"2026-12-26-android-device-frametime.md", OUT.parents[1]/"README.md"]
    counts = {key: 0 for key in PATTERNS}
    counts.update(third_party_app_ids=0, adb_serial=0, local_username=0, character_name=0)
    finding_files = {}
    reviewed_code_metadata_matches = 0
    for path in paths:
        text = path.read_text(encoding="utf-8")
        hits = {key: len(re.findall(pattern, text, re.I)) for key, pattern in PATTERNS.items()}
        hits["third_party_app_ids"] = len(other_apps(text))
        searchable = text.replace(r"\n", "  ").replace(r"\r", "  ").replace(r"\t", "  ")
        reviewed_code_metadata_matches += sum(m[0] in CODE for m in PACKAGE_ID.finditer(searchable))
        for key, env in (("adb_serial", "FRAMETIME_ADB_SERIAL"), ("local_username", "USERNAME"), ("character_name", "FRAMETIME_CHARACTER")):
            hits[key] = text.count(os.environ[env]) if os.environ.get(env) else 0
        for key, count in hits.items():
            counts[key] += count
        if any(hits.values()):
            finding_files[path.name] = {k: v for k, v in hits.items() if v}
    config.update(text_files_scanned=len(paths), matches=counts, finding_files=finding_files, reviewed_code_metadata_matches=reviewed_code_metadata_matches, package_scan_scope="Reverse-domain pattern; measured app and explicit build dependencies/Unity activity class are technical metadata; unrelated installed-app IDs must be zero", scope="Attempt-2 files plus frame-time report and index; no attempt-1 evidence rewritten", originals="Outside repository; screenshot export requires explicit reviewed masks")
    (OUT/"redaction.json").write_text(json.dumps(config, indent=2)+"\n")
    print(json.dumps(config, indent=2))
    assert not any(counts.values()), "Privacy matches remain; only counts are printed"


if __name__ == "__main__":
    main()
