"""Scan generated evidence and private literal targets without printing targets.

Scripts contain regexes and public package names; generic patterns scan generated
text. Private literal checks scan every text file, including the scripts. Pixel
review is documented independently in redaction.json.
"""
import argparse
import json
import os
from pathlib import Path
import re
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate

p = argparse.ArgumentParser()
p.add_argument("private", type=Path)
a = p.parse_args()
gate.PRIVATE = a.private.resolve()
patterns = dict(ipv4=r"\b(?:\d{1,3}\.){3}\d{1,3}\b", private_host=r"\b[\w.-]+\.sslip\.io\b",
                uuid=r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
                local_path=r"(?i)\b[A-Z]:[/\\]|/home/|/data/app/|/data/user/",
                secret_material=r"-----BEGIN (?:CERTIFICATE|.*PRIVATE KEY)-----|\beyJ[A-Za-z0-9_-]{30,}\.[A-Za-z0-9_-]+")
counts = {key: 0 for key in patterns}
targets = [v for v in gate.identity().values() if isinstance(v, str) and len(v) > 3]
if os.environ.get("USERNAME"):
    targets.append(os.environ["USERNAME"])
literal_counts = [0] * len(targets)
text_files = []
generated = []
findings = []
for path in sorted(gate.BASE.rglob("*")):
    if not path.is_file() or path.name in ("privacy-scan.json", "evidence-files.txt") or path.suffix.lower() in (".png", ".jpg", ".pyc"):
        continue
    text = path.read_text(encoding="utf-8")
    text_files.append(path.name)
    for index, target in enumerate(targets):
        literal_counts[index] += text.casefold().count(target.casefold())
    if path.suffix == ".py":
        continue
    generated.append(path.name)
    for key, pattern in patterns.items():
        hits = len(re.findall(pattern, text))
        counts[key] += hits
        if hits:
            findings.append(dict(file=path.name, kind=key, count=hits))
redactions = gate.BASE / "redaction.json"
pixels = json.loads(redactions.read_text()) if redactions.exists() else dict(screenshots=[])
result = dict(utc=gate.utc(), text_files_scanned=len(text_files), generated_text_files_scanned=len(generated),
              generic_counts=counts, private_literal_target_count=len(targets),
              private_literal_matches=sum(literal_counts), findings=findings,
              screenshot_count=len(pixels["screenshots"]),
              pixel_review="Each exported screenshot must be visually inspected and listed in redaction.json; text scan cannot inspect pixels",
              peer_secrets_used=False, parent_final_literal_scan_required=True)
gate.save("privacy-scan.json", result)
print(json.dumps(result, indent=2))
assert not findings and not any(literal_counts), "Privacy findings require redaction before report"
