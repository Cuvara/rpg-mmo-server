"""Offline syntax, JSON, whitespace and privacy audit of this leg only."""
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re

OUT = Path(__file__).resolve().parent
TEXT_SUFFIXES = {".py", ".go", ".md", ".txt", ".json", ".jsonl", ".diff"}


def main():
    paths = sorted(p for p in OUT.rglob("*") if p.is_file() and p.name not in ("audit.json", "evidence-files.txt"))
    assert all(p.suffix in TEXT_SUFFIXES for p in paths), "unexpected binary or cache inside evidence"
    texts = {str(p.relative_to(OUT)): p.read_text(encoding="utf-8") for p in paths}
    syntax = []
    parsed = []
    whitespace = []
    for name, text in texts.items():
        if name.endswith(".py"):
            compile(text, name, "exec")
            syntax.append(name)
        if name.endswith(".json"):
            json.loads(text)
            parsed.append(name)
        elif name.endswith(".jsonl"):
            for line in text.splitlines():
                if line.strip():
                    json.loads(line)
            parsed.append(name)
        for index, line in enumerate(text.splitlines(), 1):
            # A unified diff marks a blank context line with one space; that is format, not an error.
            if line.rstrip() != line and not (name.endswith(".diff") and line == " "):
                whitespace.append(dict(file=name, line=index))
    patterns = {
        "ipv4": r"\b(?:\d{1,3}\.){3}\d{1,3}\b",
        "cloud_hostname": r"\b[\w.-]+[.]sslip[.]io\b",
        "identity_uuid": r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
        "local_user_path": r"(?i)[A-Z]:[/\\]Users[/\\][^\s/\\]+",
        "unix_user_path": r"/(?:home|Users)/[A-Za-z0-9_.-]+",
        "private_key": "BEGIN " + r"(?:RSA |EC |OPENSSH )?PRIVATE" + " KEY",
        "certificate": "BEGIN " + "CERTIFICATE",
        "token": r"\beyJ[A-Za-z0-9_-]+[.][A-Za-z0-9_-]+[.][A-Za-z0-9_-]+",
    }
    counts = {key: sum(len(re.findall(pattern, text)) for text in texts.values()) for key, pattern in patterns.items()}
    targets = {"local_username": os.environ.get("USERNAME", "")}
    peer = Path.home() / ".cuvara-s38-peer"
    for name in ("nakama_server_key", "nakama_url", "tls.crt"):
        if (peer / name).exists():
            targets[name] = (peer / name).read_text().strip()
    raw = Path(os.environ["SOAK_RAW"])
    if (raw / "state.json").exists():
        targets["adb_serial"] = json.loads((raw / "state.json").read_text()).get("serial", "")
    targeted = {key: sum(text.count(value) for text in texts.values()) for key, value in targets.items() if value}
    # A public Go module namespace can contain the same character sequence as
    # the local login. Review that longer public word, without publishing the
    # login value or mistaking it for a filesystem/account disclosure.
    reviewed = 0
    username = targets["local_username"]
    if username:
        for line in texts.get("peer-main.go", "").splitlines():
            if line.strip().startswith('"github.com/') and line.strip().endswith('/load"'):
                reviewed += line.count(username)
    residual = dict(targeted)
    if "local_username" in residual:
        residual["local_username"] -= reviewed
    report = dict(utc=datetime.now(timezone.utc).isoformat(), text_files=len(paths), python_syntax_pass=len(syntax), json_jsonl_parse_pass=len(parsed), whitespace_errors=len(whitespace), privacy_counts=counts, targeted_literal_counts=targeted, reviewed_public_module_substring_matches=reviewed, residual_literal_counts=residual, screenshots_exported=0, server_log_check="parent-verified, see parent-server-check.json", test_suites="NOT_RUN: task specification prohibits test suites", files=[dict(path=str(p.relative_to(OUT)), sha256=hashlib.sha256(p.read_bytes()).hexdigest()) for p in paths])
    (OUT / "audit.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    (OUT / "evidence-files.txt").write_text("\n".join(str(p.relative_to(OUT)) for p in paths) + "\naudit.json\nevidence-files.txt\n", encoding="utf-8")
    print(json.dumps({k: v for k, v in report.items() if k != "files"}, indent=2))
    assert not whitespace and not any(counts.values()) and not any(residual.values())


if __name__ == "__main__":
    main()
