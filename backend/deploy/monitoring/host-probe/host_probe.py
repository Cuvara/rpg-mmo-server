#!/usr/bin/env python3
"""External host-down probe for the host that runs the hosting-platform control plane.

Alertmanager runs on the host it watches, so it cannot page when that host dies.
This script runs somewhere else (the scheduled GitHub workflow
.github/workflows/host-down-probe.yml), probes one public TCP endpoint of the host,
and posts straight to a Discord webhook:

- one [host-down] message when the host goes from up (or unknown) to down,
- one [host-recovered] message when it comes back,
- nothing while the state does not change (deduplicated through a small state file),
- one [DRILL] message when HOST_PROBE_DRILL=true, through the same delivery path.

Python 3 standard library only. Configuration comes from the environment only:

  HOST_PROBE_TARGET        required, "<host>:<port>" (or "[v6]:<port>"); a secret
  HOST_PROBE_WEBHOOK_URL   required, Discord webhook URL; a secret
  HOST_PROBE_MODE          tcp (default) or tls (handshake, certificate not verified)
  HOST_PROBE_ATTEMPTS      attempts before the host counts as down (default 3)
  HOST_PROBE_RETRY_DELAY   seconds between failed attempts (default 20)
  HOST_PROBE_TIMEOUT       seconds per attempt (default 10)
  HOST_PROBE_LABEL         name used in messages (default "control-plane host (cloud test VM)")
  HOST_PROBE_STATE_FILE    state file path (default host-probe-state.json in the cwd)
  HOST_PROBE_DRILL         "true" sends a drill message

Exit status: 0 the run finished and every message it had to send was delivered
(also when the host is down); 1 a message could not be delivered (the state is not
advanced, so the next run sends it again); 2 configuration error.

Secrets: the target, its host and port, and the webhook URL and its token never
appear in any output, the step summary, the state file or a message. Under GitHub
Actions the script first prints ::add-mask:: lines for them; those lines are the
only output that holds a secret value. Error text is reported as the exception
class name plus a message with every secret fragment replaced by <redacted>.
"""

import datetime
import ipaddress
import json
import os
import re
import socket
import ssl
import sys
import time
import urllib.parse
import urllib.request

SCHEMA = "rpg-host-probe-state/1"
DEFAULT_LABEL = "control-plane host (cloud test VM)"
USER_AGENT = "rpg-host-probe"
REDACTED = "<redacted>"
LOOPBACK_NAMES = ("localhost", "127.0.0.1", "::1")

EXIT_OK = 0
EXIT_DELIVERY = 1
EXIT_CONFIG = 2


class ConfigError(Exception):
    """A required setting is missing or malformed. The message never holds a value."""


class Redactor:
    """Replaces every known secret fragment in a text with <redacted>."""

    def __init__(self):
        self.fragments = []
        self.port_patterns = []

    def add(self, value):
        if value and value not in self.fragments:
            self.fragments.append(value)
            self.fragments.sort(key=len, reverse=True)

    def add_port(self, port):
        if port:
            self.port_patterns.append(re.compile(r"(?<!\d)" + re.escape(str(port)) + r"(?!\d)"))

    def __call__(self, text, ports=False):
        """Redact fragments; with ports=True also bare port numbers (error text only,
        because a bare number would otherwise also match inside timestamps)."""
        text = str(text)
        for fragment in self.fragments:
            text = text.replace(fragment, REDACTED)
        if ports:
            for pattern in self.port_patterns:
                text = pattern.sub(REDACTED, text)
        return text


REDACT = Redactor()


def out(line=""):
    print(REDACT(line), flush=True)


def err(line):
    print(REDACT(line), file=sys.stderr, flush=True)


def describe_error(exc):
    """Class name plus redacted message; never the raw text of a socket or urllib error."""
    message = REDACT(exc, ports=True)
    return "%s: %s" % (type(exc).__name__, message) if message else type(exc).__name__


def now_utc():
    return datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0)


def iso(moment):
    return moment.strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_iso(text):
    try:
        return datetime.datetime.strptime(text, "%Y-%m-%dT%H:%M:%SZ").replace(
            tzinfo=datetime.timezone.utc)
    except (TypeError, ValueError):
        return None


def format_duration(seconds):
    seconds = max(0, int(seconds))
    hours, rest = divmod(seconds, 3600)
    minutes, secs = divmod(rest, 60)
    if hours:
        return "%dh %02dm %02ds" % (hours, minutes, secs)
    if minutes:
        return "%dm %02ds" % (minutes, secs)
    return "%ds" % secs


# --- configuration -----------------------------------------------------------------


def lenient_split_target(raw):
    """Best-effort (host, port) split used only to mask and redact, never to connect."""
    raw = raw.strip()
    if raw.startswith("[") and "]" in raw:
        host, _, rest = raw[1:].partition("]")
        return host, rest.lstrip(":")
    host, sep, port = raw.rpartition(":")
    if not sep:
        return raw, ""
    return host, port


def parse_target(raw):
    raw = raw.strip()
    if not raw:
        raise ConfigError("HOST_PROBE_TARGET is not set (repository secret HOST_PROBE_TARGET)")
    if raw.startswith("["):
        match = re.fullmatch(r"\[([0-9A-Fa-f:.]+)\]:(\d{1,5})", raw)
        if not match:
            raise ConfigError("HOST_PROBE_TARGET is malformed: expected <host>:<port>")
        host, port_text = match.group(1), match.group(2)
    else:
        host, sep, port_text = raw.rpartition(":")
        if not sep or not host or ":" in host or not port_text.isdigit():
            raise ConfigError("HOST_PROBE_TARGET is malformed: expected <host>:<port>")
        if not re.fullmatch(r"[A-Za-z0-9.-]+", host):
            raise ConfigError("HOST_PROBE_TARGET is malformed: expected <host>:<port>")
    port = int(port_text)
    if not 1 <= port <= 65535:
        raise ConfigError("HOST_PROBE_TARGET is malformed: port out of range")
    return host, port


def webhook_token(raw):
    path = urllib.parse.urlsplit(raw.strip()).path
    segments = [segment for segment in path.split("/") if segment]
    return segments[-1] if segments else ""


def parse_webhook(raw):
    raw = raw.strip()
    if not raw:
        raise ConfigError(
            "HOST_PROBE_WEBHOOK_URL is not set (repository secret HOST_PROBE_WEBHOOK_URL)")
    try:
        parts = urllib.parse.urlsplit(raw)
        hostname = parts.hostname or ""
    except ValueError:
        raise ConfigError("HOST_PROBE_WEBHOOK_URL is malformed: expected an https URL") from None
    if not hostname or not parts.path.strip("/"):
        raise ConfigError("HOST_PROBE_WEBHOOK_URL is malformed: expected an https URL")
    if parts.scheme == "https":
        return raw
    if parts.scheme == "http" and hostname in LOOPBACK_NAMES:
        return raw  # local test webhook only
    raise ConfigError("HOST_PROBE_WEBHOOK_URL is malformed: expected an https URL")


def env_number(name, default, cast, minimum):
    raw = os.environ.get(name, "").strip()
    if not raw:
        return default
    try:
        value = cast(raw)
    except ValueError:
        raise ConfigError("%s is malformed: expected a number" % name) from None
    if value < minimum:
        raise ConfigError("%s is out of range: minimum %s" % (name, minimum))
    return value


def register_secrets(target_raw, webhook_raw, github_actions):
    """Mask (under Actions) and register for redaction every secret fragment."""
    host, port = lenient_split_target(target_raw) if target_raw.strip() else ("", "")
    token = webhook_token(webhook_raw) if webhook_raw.strip() else ""
    masks = [target_raw.strip(), host, webhook_raw.strip(), token]
    if github_actions:
        for value in masks:
            if value:
                # The only lines that may hold a secret value; printed before any other output.
                print("::add-mask::%s" % value, flush=True)
    for value in masks:
        REDACT.add(value)
    if host and port:
        REDACT.add("%s:%s" % (host, port))
        REDACT.add("[%s]:%s" % (host, port))
    if port.isdigit():
        REDACT.add_port(port)
    if webhook_raw.strip():
        try:
            parts = urllib.parse.urlsplit(webhook_raw.strip())
            REDACT.add(parts.path)
            REDACT.add(parts.query)
            REDACT.add(parts.netloc)
            for segment in parts.path.split("/"):
                if len(segment) >= 6 and segment != "webhooks":
                    REDACT.add(segment)
        except ValueError:
            pass


# --- probe -------------------------------------------------------------------------


def probe_once(host, port, mode, timeout):
    with socket.create_connection((host, port), timeout=timeout) as raw:
        if mode == "tls":
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
            context.check_hostname = False
            context.verify_mode = ssl.CERT_NONE
            try:
                ipaddress.ip_address(host)
                server_name = None
            except ValueError:
                server_name = host
            raw.settimeout(timeout)
            with context.wrap_socket(raw, server_hostname=server_name):
                pass  # any completed handshake counts as up


def probe(host, port, mode, attempts, retry_delay, timeout):
    """Return (up, attempts_made, last_error_text)."""
    last_error = ""
    for attempt in range(1, attempts + 1):
        try:
            probe_once(host, port, mode, timeout)
            out("Attempt %d/%d: reachable (%s)" % (attempt, attempts, mode))
            return True, attempt, ""
        except (OSError, ssl.SSLError, ValueError) as exc:
            last_error = describe_error(exc)
            out("Attempt %d/%d failed (%s): %s" % (attempt, attempts, mode, last_error))
        if attempt < attempts:
            time.sleep(retry_delay)
    return False, attempts, last_error


# --- state -------------------------------------------------------------------------


def load_state(path):
    try:
        with open(path, "r", encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, ValueError):
        return None
    if not isinstance(data, dict) or data.get("schema") != SCHEMA:
        return None
    if data.get("state") not in ("up", "down"):
        return None
    return data


def save_state(path, state):
    directory = os.path.dirname(os.path.abspath(path))
    temp = os.path.join(directory, ".%s.tmp" % os.path.basename(path))
    with open(temp, "w", encoding="utf-8") as handle:
        handle.write(REDACT(json.dumps(state, indent=2, sort_keys=True)) + "\n")
    os.replace(temp, path)


# --- delivery ----------------------------------------------------------------------


def run_url():
    server = os.environ.get("GITHUB_SERVER_URL", "").strip()
    repo = os.environ.get("GITHUB_REPOSITORY", "").strip()
    run_id = os.environ.get("GITHUB_RUN_ID", "").strip()
    if server and repo and run_id:
        return "%s/%s/actions/runs/%s" % (server.rstrip("/"), repo, run_id)
    return ""


def post(webhook, content, timeout):
    """Post one Discord message. Return "" on success, else a redacted error text."""
    body = json.dumps({"content": REDACT(content), "allowed_mentions": {"parse": []}}).encode()
    request = urllib.request.Request(
        webhook,
        data=body,
        method="POST",
        headers={"Content-Type": "application/json", "User-Agent": USER_AGENT},
    )
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            status = response.status
    except Exception as exc:  # noqa: BLE001 - every failure is reported redacted
        return describe_error(exc)
    if not 200 <= status < 300:
        return "HTTP status %d" % status
    return ""


def build_message(kind, label, moment, up, attempts_made, attempts, mode, since=None):
    link = run_url()
    tail = (" Run: %s" % link) if link else ""
    when = iso(moment)
    if kind == "down":
        return ("[host-down] %s is unreachable: %d/%d %s probe attempts failed at %s UTC. "
                "Alertmanager on that host cannot page for this.%s"
                % (label, attempts, attempts, mode, when, tail))
    if kind == "recovered":
        started = parse_iso(since) if since else None
        outage = (" after an outage of %s (first failed check %s UTC)"
                  % (format_duration((moment - started).total_seconds()), iso(started))
                  if started else "")
        return ("[host-recovered] %s is reachable again at %s UTC%s (%s probe, attempt %d/%d).%s"
                % (label, when, outage, mode, attempts_made, attempts, tail))
    result = ("UP (attempt %d/%d)" % (attempts_made, attempts) if up
              else "DOWN (%d/%d attempts failed)" % (attempts, attempts))
    return ("[DRILL] Drill of the host-down alert path for %s. This is a drill; no action is "
            "needed. Current %s probe result: %s at %s UTC.%s"
            % (label, mode, result, when, tail))


def write_summary(lines):
    path = os.environ.get("GITHUB_STEP_SUMMARY", "").strip()
    if not path:
        return
    try:
        with open(path, "a", encoding="utf-8") as handle:
            handle.write(REDACT("\n".join(lines)) + "\n")
    except OSError as exc:
        err("::warning::could not write the step summary: %s" % describe_error(exc))


# --- main --------------------------------------------------------------------------


def main():
    github_actions = os.environ.get("GITHUB_ACTIONS", "") == "true"
    target_raw = os.environ.get("HOST_PROBE_TARGET", "")
    webhook_raw = os.environ.get("HOST_PROBE_WEBHOOK_URL", "")
    register_secrets(target_raw, webhook_raw, github_actions)

    try:
        host, port = parse_target(target_raw)
        webhook = parse_webhook(webhook_raw)
        mode = os.environ.get("HOST_PROBE_MODE", "").strip().lower() or "tcp"
        if mode not in ("tcp", "tls"):
            raise ConfigError("HOST_PROBE_MODE is malformed: expected tcp or tls")
        attempts = env_number("HOST_PROBE_ATTEMPTS", 3, int, 1)
        retry_delay = env_number("HOST_PROBE_RETRY_DELAY", 20.0, float, 0)
        timeout = env_number("HOST_PROBE_TIMEOUT", 10.0, float, 0.1)
    except ConfigError as exc:
        err("::error::%s" % exc)
        return EXIT_CONFIG

    label = os.environ.get("HOST_PROBE_LABEL", "").strip() or DEFAULT_LABEL
    state_path = os.environ.get("HOST_PROBE_STATE_FILE", "").strip() or "host-probe-state.json"
    drill = os.environ.get("HOST_PROBE_DRILL", "").strip().lower() == "true"

    out("Probing %s (%s, %d attempt(s))" % (label, mode, attempts))
    up, attempts_made, last_error = probe(host, port, mode, attempts, retry_delay, timeout)
    moment = now_utc()
    previous = load_state(state_path)
    previous_state = previous["state"] if previous else None

    transition = "none"
    if not up and previous_state != "down":
        transition = "down"
    elif up and previous_state == "down":
        transition = "recovered"

    messages = []
    if transition != "none":
        messages.append(("real", build_message(
            transition, label, moment, up, attempts_made, attempts, mode,
            since=previous.get("since") if previous else None)))
    if drill:
        messages.append(("drill", build_message(
            "drill", label, moment, up, attempts_made, attempts, mode)))

    sent = []
    failure = ""
    for kind, content in messages:
        failure = post(webhook, content, timeout)
        if failure:
            err("::error::could not deliver the %s message: %s"
                % (transition if kind == "real" else "drill", failure))
            break
        sent.append(kind)

    status = "UP" if up else "DOWN"
    out("Result: %s; transition: %s; drill: %s; messages sent: %d"
        % (status, transition, "yes" if drill else "no", len(sent)))
    if not up and last_error:
        out("Last error: %s" % last_error)

    exit_code = EXIT_DELIVERY if failure else EXIT_OK
    real_delivered = transition != "none" and "real" in sent

    # A failed delivery never advances the state, so the next run sends the message again.
    # A drill never changes the saved state: a drill run writes only when it also carried
    # a real transition message, and then also when only the drill message failed, so the
    # delivered real message is not sent twice.
    write = real_delivered if drill else not failure
    if write:
        current = "up" if up else "down"
        if transition == "none" and previous and previous_state == current and previous.get("since"):
            since = previous["since"]
        else:
            since = iso(moment)
        state = {
            "schema": SCHEMA,
            "state": current,
            "since": since,
            "last_check": iso(moment),
            "last_notified": ({"down": "down", "recovered": "up"}[transition]
                              if transition != "none"
                              else (previous.get("last_notified") if previous else None)),
        }
        try:
            save_state(state_path, state)
        except OSError as exc:
            err("::error::could not save the state file: %s" % describe_error(exc))
            exit_code = EXIT_DELIVERY

    write_summary([
        "### Host-down probe",
        "",
        "- Host: %s" % label,
        "- State: %s (%s probe, %d attempt(s) made of %d)" % (status, mode, attempts_made, attempts),
        "- Previous state: %s" % (previous_state or "unknown"),
        "- Transition: %s" % transition,
        "- Drill: %s" % ("yes" if drill else "no"),
        "- Message sent: %s" % ("yes (%d)" % len(sent) if sent else "no"),
        "- Delivery: %s" % ("FAILED, state not advanced" if failure else "ok"),
    ])
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
