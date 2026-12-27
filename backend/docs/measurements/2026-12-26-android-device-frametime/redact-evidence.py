"""Apply text redaction and documented screenshot identity masks locally."""
import json
import re
import os
from PIL import Image, ImageDraw

from capture import package_metadata
from preflight import OUT, redact


TEXT_SUFFIXES = (".txt", ".json", ".jsonl", ".md", ".py")
PACKAGE_ID = re.compile(r"(?<![\w.-])(?:com|org|net|io|co|me|vn|tv|app|ru|jp|kr|cn|edu|gov|id|info|uk|de|fr|us)\.[A-Za-z_][\w-]*(?:\.[A-Za-z_][\w-]*)*\b")
SYSTEM_PREFIXES = ("com.android.", "android.", "com.samsung.", "com.sec.", "com.google.android.")
# These are build dependency identifiers / the app's Unity activity class,
# not evidence of other installed applications on the phone.
CODE_IDENTIFIERS = {
    "com.company.build-pipeline",
    "com.cuvara.netcode",
    "com.cysharp.unitask",
    "com.unity.modules.physics",
    "com.unity.modules.unitywebrequest",
    "org.nuget.system.runtime.compilerservices.unsafe",
    "com.unity3d.player.UnityPlayerGameActivity",
}
PRIVACY_PATTERNS = {
    "addresses": re.compile(r"\b(?:\d{1,3}\.){3}\d{1,3}\b"),
    "deployment_hosts": re.compile(r"\b[\w.-]+\.(?:sslip|nip)\.io\b", re.IGNORECASE),
    "uuid_identities": re.compile(r"\b[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\b", re.IGNORECASE),
    "jwt_tokens": re.compile(r"\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b"),
    "pem_blocks": re.compile(r"-----BEGIN [A-Z ]+-----"),
    "local_user_paths": re.compile(r"[A-Z]:[/\\]Users[/\\](?!<)[^/\\\s]+", re.IGNORECASE),
}


def other_app_ids(text):
    # Preserve offsets while treating JSON-escaped line breaks as boundaries.
    searchable = text.replace(r"\n", "  ").replace(r"\r", "  ").replace(r"\t", "  ")
    return [match for match in PACKAGE_ID.finditer(searchable)
            if match[0] not in CODE_IDENTIFIERS
            and match[0] != "com.cuvara.indierpgmmo"
            and not match[0].startswith(("com.cuvara.indierpgmmo.", "com.cuvara.indierpgmmo-"))
            and not any(match[0].startswith(prefix) or match[0] + "." == prefix for prefix in SYSTEM_PREFIXES)]


def redact_other_apps(text):
    for match in reversed(other_app_ids(text)):
        text = text[:match.start()] + "<other-app>" + text[match.end():]
    return text


def scan(paths):
    counts = {key: 0 for key in PRIVACY_PATTERNS}
    counts.update(third_party_app_ids=0, adb_serial=0, local_username=0)
    for path in paths:
        text = path.read_text(encoding="utf-8")
        for key, pattern in PRIVACY_PATTERNS.items():
            counts[key] += len(pattern.findall(text))
        counts["third_party_app_ids"] += len(other_app_ids(text))
        for key, variable in (("adb_serial", "FRAMETIME_ADB_SERIAL"), ("local_username", "USERNAME")):
            value = os.environ.get(variable)
            if value:
                counts[key] += text.count(value)
    return counts


def main():
    changed = []
    evidence_paths = sorted(path for path in OUT.rglob("*") if path.is_file() and path.suffix in TEXT_SUFFIXES)
    document_paths = [OUT.with_suffix(".md"), OUT.parent / "README.md"]
    paths = evidence_paths + document_paths
    before_counts = scan(paths)
    package_fields_reduced = []
    package_fields_minimized = []
    for path in paths:
        before = path.read_text(encoding="utf-8")
        after = before
        if path.name in ("device-start.json", "device-end.json"):
            data = json.loads(before)
            if re.search(r"(?m)^Packages:\r?$", data["package"]):
                data["package"] = package_metadata(data["package"])
                after = json.dumps(data, indent=2) + "\n"
                package_fields_reduced.append(path.name)
            metadata_lines = data["package"].splitlines()
            required = {"versionCode", "versionName", "primaryCpuAbi", "firstInstallTime", "lastUpdateTime"}
            if (not all(re.fullmatch(r"(?:versionCode|versionName|primaryCpuAbi|firstInstallTime|lastUpdateTime|signatures)=[^\r\n]+", line)
                        for line in metadata_lines)
                    or not required.issubset({line.split("=", 1)[0] for line in metadata_lines})):
                raise ValueError("Unrecognized package metadata; raw dump is not retained")
            package_fields_minimized.append(path.name)
        # Package IDs can be removed safely from all text formats. Identity
        # patterns intended for raw logs must never rewrite source or prose.
        if path in evidence_paths and path.suffix != ".py":
            after = redact(after)
        after = redact_other_apps(after)
        if before != after:
            path.write_text(after, encoding="utf-8")
            changed.append(path.relative_to(OUT.parent).as_posix())
    masks = {"screen-picker-ready.png": [(300, 754, 400, 780)]}
    for name, rectangles in masks.items():
        path = OUT / name
        if path.exists():
            img = Image.open(path).convert("RGB")
            draw = ImageDraw.Draw(img)
            for rect in rectangles:
                draw.rectangle(rect, fill="black")
            img.save(path)
    counts = scan(paths)
    report = dict(text_files_changed=changed, package_fields_reduced=package_fields_reduced,
                  package_fields_minimized=package_fields_minimized,
                  evidence_text_files_scanned=len(evidence_paths), document_files_scanned=len(document_paths),
                  total_text_files_scanned=len(paths), matches_before=before_counts, matches_after=counts,
                  third_party_app_id_replacement="<other-app>",
                  package_scan_scope="Reverse-domain application identifiers; measured app and Android/Samsung/Google system prefixes allowed; explicit build dependency identifiers and Unity activity class are not installed-app evidence",
                  screenshot_masks=masks, mask_reason="Character display identity; gameplay view and timing evidence retained")
    (OUT / "redaction.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    # Include the newly written report in the final scan, too.
    if scan(paths) != counts or any(counts.values()):
        raise ValueError("Privacy scan has remaining matches; inspect counts without printing identities")
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
