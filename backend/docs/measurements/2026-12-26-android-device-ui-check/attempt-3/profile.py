"""Read the baked profile into memory only; never emit credential values."""
import json
import os
from pathlib import Path
import re
import zipfile


def load_profile():
    apk = next(Path(os.environ["UI_CHECK_ARTIFACT"]).rglob("*.apk"))
    found = []
    with zipfile.ZipFile(apk) as archive:
        for entry in archive.infolist():
            if entry.filename.endswith((".assets", ".json", ".txt")):
                data = archive.read(entry)
                for match in re.finditer(rb'\{[^{}]{0,12000}"nakamaServerKey"[^{}]{0,12000}\}', data):
                    try:
                        candidate = json.loads(match[0])
                    except (ValueError, UnicodeError):
                        continue
                    if candidate.get("profileName") == "cloud-test" and candidate.get("nakamaServerKey"):
                        found.append(candidate)
    assert len(found) == 1, "Expected one cloud-test baked profile; credential extraction failed"
    profile = found[0]
    assert profile["nakamaScheme"] == "https"
    os.environ["CUVARA_PEER_SERVER_KEY"] = profile["nakamaServerKey"]
    return profile


if __name__ == "__main__":
    profile = load_profile()
    print(json.dumps(dict(profile=profile["profileName"], server_key_in_process_env=bool(os.environ["CUVARA_PEER_SERVER_KEY"]), scheme=profile["nakamaScheme"], port=profile["nakamaPort"], credential_written=False)))
