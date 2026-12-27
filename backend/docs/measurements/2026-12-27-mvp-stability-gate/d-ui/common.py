"""Shared evidence helpers; importing this module performs no device/network I/O."""
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
from datetime import datetime, timezone

OUT = Path(__file__).resolve().parent
RAW = Path(tempfile.gettempdir()) / "cuvara-gate-d-20261227-ctx50fa"
CLIENT = "17be89d9bfec4520188d168662e7832398ce69b9"
RUN_ID = "gate-d-20261227"


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def redact(value):
    text = str(value)
    for name in ("USERNAME", "FRAMETIME_ADB_SERIAL", "UI_CHECK_CHARACTER", "CUVARA_PEER_SERVER_KEY", "CUVARA_PHONE_USER_ID", "CUVARA_PEER_USER_ID", "CUVARA_PEER_BASE_URL"):
        secret = os.environ.get(name)
        if secret:
            text = text.replace(secret, "<redacted>")
    text = re.sub(r"https?://[^\s\]\"<>]+", "<endpoint>", text)
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", text)
    text = re.sub(r"\b[\w.-]+[.]sslip[.]io\b", "<host>", text)
    text = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<account-or-character-id>", text)
    text = re.sub(r"(?i)[A-Z]:[/\\]Users[/\\][^\s\r\n\"<>]+", "<local-user-path>", text)
    text = re.sub(r"/data/app/[^\s\]]+", "<app-install-path>", text)
    text = re.sub(r"(?i)\b(username=|user_id=|device=|as\s+|id=)([^\s,)]+)", r"\1<identity>", text)
    text = re.sub(r"(\[DOTSNet\] character(?: picker)?: )[^\r\n]+", r"\1<character identity>", text)
    return text


def save(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


def run(args, timeout=120, binary=False):
    result = subprocess.run(args, capture_output=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(redact(result.stderr.decode("utf-8", "replace")))
    return result.stdout if binary else result.stdout.decode("utf-8", "replace")


def record(command, result):
    row = dict(utc=utc(), command=command, result=redact(result))
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as stream:
        stream.write(json.dumps(row) + "\n")
    print(json.dumps(row), flush=True)


def window_guard(cleanup=False):
    window = json.loads((OUT / "window.json").read_text(encoding="utf-8"))
    assert window["go"] is True, "Explicit parent GO required"
    now = datetime.now(timezone.utc)
    start = datetime.fromisoformat(window["start_utc"].replace("Z", "+00:00"))
    stop = datetime.fromisoformat(window["hard_stop_utc"].replace("Z", "+00:00"))
    assert now >= start, "Device window not started"
    assert cleanup or now < stop, "Hard stop reached; cleanup only"
