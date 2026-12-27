"""Offline privacy and syntax checks; no device/cloud I/O, no test suite."""
import json
import os
from pathlib import Path
import re
from common import OUT, RAW, save, utc


def main():
    paths = sorted(p for p in OUT.iterdir() if p.is_file() and p.suffix in (".py", ".md", ".txt", ".json", ".jsonl") and p.name not in ("privacy-scan.json", "evidence-files.txt"))
    texts = {p.name: p.read_text(encoding="utf-8-sig") for p in paths}
    checks = dict(python_files=0, json_files=0, jsonl_files=0, jsonl_rows=0)
    for path in paths:
        text = texts[path.name]
        if path.suffix == ".py":
            compile(text, path.name, "exec")
            checks["python_files"] += 1
        elif path.suffix == ".json":
            json.loads(text)
            checks["json_files"] += 1
        elif path.suffix == ".jsonl":
            rows = [json.loads(line) for line in text.splitlines() if line.strip()]
            checks["jsonl_files"] += 1
            checks["jsonl_rows"] += len(rows)
    patterns = dict(raw_ipv4=r"\b(?:\d{1,3}\.){3}\d{1,3}\b", endpoint_host=r"\b[\w.-]+[.]sslip[.]io\b", account_character_uuid=r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", local_user_path=r"(?i)[A-Z]:[/\\]Users[/\\][^\s]+", private_key_marker="BEGIN " + r"(?:RSA |EC |OPENSSH )?PRIVATE" + " KEY")
    findings = {label: {name: len(re.findall(pattern, value)) for name, value in texts.items() if re.search(pattern, value)} for label, pattern in patterns.items()}
    targets = {name: value for name in ("USERNAME", "FRAMETIME_ADB_SERIAL", "UI_CHECK_CHARACTER") if (value := os.environ.get(name))}
    secret_dir = Path.home() / ".cuvara-s38-peer"
    for name in ("nakama_server_key", "nakama_url"):
        path = secret_dir / name
        if path.is_file():
            targets[name] = path.read_text().strip()
    for name in ("phone-id", "peer-id"):
        path = RAW / name
        if path.is_file():
            targets[name] = path.read_text().strip()
    target_counts = {name: sum(text.count(value) for text in texts.values()) for name, value in targets.items() if value}
    counts = {name: sum(files.values()) for name, files in findings.items()}
    redaction = OUT / "redaction.json"
    screenshots = json.loads(redaction.read_text()).get("screenshots", {}) if redaction.exists() else {}
    result = dict(utc=utc(), scanned_text_files=len(paths), counts=counts, finding_files=findings, literal_target_counts=target_counts, syntax=checks, screenshots=dict(exported=len(screenshots), manually_reviewed=sum(item.get("reviewed") is True for item in screenshots.values()), masked=sum(bool(item.get("masks")) for item in screenshots.values())), limitations="Static scan cannot inspect pixels; final literal-value scan before push is parent-owned")
    save("privacy-scan.json", result)
    (OUT / "evidence-files.txt").write_text("\n".join(sorted(p.name for p in OUT.iterdir() if p.is_file())) + "\n", encoding="utf-8")
    print(json.dumps(result, indent=2))
    assert not any(counts.values()) and not any(target_counts.values()), "Privacy findings require review"


if __name__ == "__main__":
    main()
