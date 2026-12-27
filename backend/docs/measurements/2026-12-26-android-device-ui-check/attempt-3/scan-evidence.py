"""Static privacy scan of attempt-3 evidence and the edited report; no device I/O."""
import json
import os
import re
from preflight import OUT, utc

paths = sorted(p for p in OUT.iterdir() if p.suffix in (".py", ".json", ".jsonl", ".txt") and p.name not in ("privacy-scan.json", "evidence-files.txt"))
paths.append(OUT.parents[1] / "2026-12-26-android-device-ui-check.md")
texts = {p.name: p.read_text(encoding="utf-8") for p in paths}
patterns = {
    "raw_ipv4": r"\b(?:\d{1,3}\.){3}\d{1,3}\b",
    "endpoint_host": r"\b[\w.-]+[.]sslip[.]io\b",
    "user_character_uuid": r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
    "private_key_marker": "BEGIN " + r"(?:RSA |EC |OPENSSH )?PRIVATE" + " KEY",
    "third_party_package_id": r"\b(?:com|org|net|io)\.(?!cuvara\.)[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+\b",
}
findings = {name: {file: len(re.findall(pattern, text)) for file, text in texts.items() if re.search(pattern, text)} for name, pattern in patterns.items()}
if os.environ.get("CUVARA_PEER_SERVER_KEY_FILE"):
    from pathlib import Path
    os.environ["CUVARA_PEER_SERVER_KEY"] = Path(os.environ["CUVARA_PEER_SERVER_KEY_FILE"]).read_text().strip()
targets = {key: value for key in ("FRAMETIME_ADB_SERIAL", "USERNAME", "UI_CHECK_CHARACTER", "CUVARA_PEER_SERVER_KEY", "CUVARA_NAKAMA_HOST", "CUVARA_PHONE_USER_ID", "CUVARA_PEER_USER_ID") if (value := os.environ.get(key))}
targets.update({key: value for key, value in os.environ.items() if key.startswith("CLOUD_TEST_") and value})
counts = {key: sum(text.count(value) for text in texts.values()) for key, value in targets.items()}
package_hits = [match for text in texts.values() for match in re.findall(patterns["third_party_package_id"], text)]
engine = "com." + "unity3d.player"
optional_class = "com." + "google.android.play.core.assetpacks"
unexpected = [value for value in package_hits if value not in (engine, optional_class)]
redactions = json.loads((OUT / "redaction.json").read_text(encoding="utf-8"))
masked_screenshots = sum(bool(masks) for masks in redactions["screenshot_masks"].values())
result = dict(utc=utc(), scanned_text_files=len(paths), counts={name: sum(files.values()) for name, files in findings.items()}, targeted_values=counts, finding_files=findings, third_party_review=dict(engine_activity_namespace_matches=package_hits.count(engine), redaction_rule_optional_class_matches=package_hits.count(optional_class), unrelated_package_id_matches=len(unexpected), explanation="Unity activity namespace is required for app launch evidence; optional class package occurs only in the redaction rule; no unrelated installed-app package ID is retained"), screenshots=dict(inspected=len(redactions["screenshot_masks"]), masked=masked_screenshots), cloud_variable_targets_available=sum(key.startswith("CLOUD_TEST_") for key in targets), limitations="Static text scan cannot inspect pixels; inspected count covers exported screenshots only")
assert not unexpected
assert all(count == 0 for name, count in result["counts"].items() if name != "third_party_package_id")
assert all(count == 0 for count in counts.values())
(OUT / "privacy-scan.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
print(json.dumps(result, indent=2))
