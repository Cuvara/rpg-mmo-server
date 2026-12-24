# Host-down probe

`host_probe.py` checks from outside that the host running the hosting-platform
control plane (the cloud test VM) is reachable, and posts to the on-call Discord
webhook when it goes down and when it comes back. Alertmanager runs on that host and
dies with it, so this check runs somewhere else: the scheduled workflow
`.github/workflows/host-down-probe.yml` on GitHub-hosted runners. Additional tenant
hosts are covered by the control plane's SSH prober instead (`docs/MONITORING.md`).

Python 3 standard library only.

## Behaviour

- Probe: a TCP connect (`HOST_PROBE_MODE=tcp`, the default) or a TLS handshake
  without certificate verification (`tls`) to `HOST_PROBE_TARGET`. Up to
  `HOST_PROBE_ATTEMPTS` attempts (default 3), `HOST_PROBE_RETRY_DELAY` seconds
  apart (default 20), `HOST_PROBE_TIMEOUT` seconds each (default 10). One success
  means up; down only when every attempt fails.
- State: `HOST_PROBE_STATE_FILE` (default `host-probe-state.json`), schema
  `rpg-host-probe-state/1` with `state`, `since`, `last_check`, `last_notified`.
  The workflow keeps it in the Actions cache. A missing or corrupt file means
  unknown.
- Messages: `[host-down]` when the host goes down from up or unknown,
  `[host-recovered]` (with the outage duration) when it comes back, nothing while
  the state stays the same. One outage sends one down and one recovery message.
- Drill: `HOST_PROBE_DRILL=true` sends one `[DRILL]` message through the real
  webhook and never changes the saved state. A real transition in the same run is
  still sent.
- Exit status: 0 done (also when the host is down and the alert was delivered),
  1 a message could not be delivered (the state is not advanced, so the next run
  sends it again), 2 a secret or setting is missing or malformed.

## Secrets

`HOST_PROBE_TARGET` (`<host>:<port>`) and `HOST_PROBE_WEBHOOK_URL` come from
repository secrets, never from a variable or a literal. The script never prints
either: under GitHub Actions it first emits `::add-mask::` lines for the target,
its host, the webhook URL and its token, and every other line, the step summary,
the state file and each message has those fragments replaced by `<redacted>`.
Errors are reported as the exception class plus a redacted message. Setup steps:
`docs/ONCALL.md`.

## Run locally

```bash
HOST_PROBE_TARGET=127.0.0.1:7000 \
HOST_PROBE_WEBHOOK_URL=http://127.0.0.1:8099/api/webhooks/1/test \
HOST_PROBE_ATTEMPTS=1 HOST_PROBE_RETRY_DELAY=0 \
python3 backend/deploy/monitoring/host-probe/host_probe.py
```

Plain `http` is accepted only for a loopback webhook (local tests); any other
webhook must be `https`. Tests: `backend/deploy/tests/test_host_down_probe.py`.
