#!/usr/bin/env python3
"""Drill-only host-probe runner; never writes a webhook or target value."""

import json
import contextlib
import io
import os
import subprocess
import sys
import urllib.parse
import urllib.request


sys.dont_write_bytecode = True

DELIVERIES = []
ORIGINAL_URLOPEN = urllib.request.urlopen


def fetch_webhook():
    ssh_host = os.environ["PROBE_SSH_HOST"]
    key = os.environ.get("PROBE_SSH_KEY", r"C:\Users\duycu\.ssh\oracle_a1")
    try:
        result = subprocess.run(
            [
                "ssh.exe",
                "-i",
                key,
                "-o",
                "BatchMode=yes",
                ssh_host,
                "docker exec rpg-alertmanager cat /run/alertmanager-secrets/discord-webhook-url",
            ],
            check=True,
            capture_output=True,
            text=True,
        )
    except (OSError, subprocess.CalledProcessError) as exc:
        raise RuntimeError("webhook fetch failed") from exc
    return result.stdout.strip()


def capture_urlopen(request, timeout):
    """Instrument the unchanged host_probe.post HTTP call."""
    parts = urllib.parse.urlsplit(request.full_url)
    query = urllib.parse.parse_qsl(parts.query, keep_blank_values=True)
    query.append(("wait", "true"))
    request.full_url = urllib.parse.urlunsplit(parts._replace(query=urllib.parse.urlencode(query)))
    try:
        response = ORIGINAL_URLOPEN(request, timeout=timeout)
        status = response.status
        payload = response.read().decode("utf-8", "replace")
    except Exception as exc:  # noqa: BLE001 - caller applies its normal redaction
        DELIVERIES.append({"status": getattr(exc, "code", 0), "message_id": None,
                           "error": type(exc).__name__})
        raise
    try:
        message_id = json.loads(payload).get("id")
    except (TypeError, ValueError):
        message_id = None
    DELIVERIES.append({"status": status, "message_id": message_id})
    return response


def main():
    import host_probe

    if len(sys.argv) != 2:
        raise SystemExit("usage: probe_wrapper.py <target>")
    target = sys.argv[1]
    webhook = fetch_webhook()
    os.environ["HOST_PROBE_TARGET"] = target
    os.environ["HOST_PROBE_WEBHOOK_URL"] = webhook
    urllib.request.urlopen = capture_urlopen
    captured_out = io.StringIO()
    captured_err = io.StringIO()
    with contextlib.redirect_stdout(captured_out), contextlib.redirect_stderr(captured_err):
        exit_code = host_probe.main()
    output = captured_out.getvalue()
    errors = captured_err.getvalue()
    token = host_probe.webhook_token(webhook)
    host, _ = host_probe.lenient_split_target(target)
    checks = {
        "webhook_absent": webhook not in output + errors,
        "token_absent": not token or token not in output + errors,
        "target_absent": target not in output + errors,
        "address_absent": host not in output + errors,
    }
    if not all(checks.values()):
        print("wrapper redaction check failed; output withheld")
        return 2
    sys.stdout.write(output)
    sys.stderr.write(errors)
    print("REDACTION_CHECKS=" + json.dumps(checks, sort_keys=True))
    print("DELIVERIES=" + json.dumps(DELIVERIES, sort_keys=True))
    return exit_code


if __name__ == "__main__":
    try:
        result = main()
    except Exception as exc:  # noqa: BLE001 - no raw command, address or response
        print("wrapper setup failed: " + type(exc).__name__)
        result = 2
    raise SystemExit(result)
