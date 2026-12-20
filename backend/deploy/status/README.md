# Uptime Kuma provisioner

Targets Uptime Kuma **1.23.16** through `uptime-kuma-api==1.2.1`. Planning and
offline dry runs need only Python 3.10+; the client is imported only for a live
connection. Initialize the Kuma administrator through its UI before provisioning.

Copy `hosts.example.tsv` to a root-controlled location **outside Git**, replace
the documentation addresses/URLs, and keep the header and tabs. Explicit monitor
rows use `group`, `name`, `type` (`http`, `keyword`, `port`), `target`, and `port`.
HTTP targets include the scheme and optional port; leave their port column empty.
Keyword checks also require the optional `keyword` column. URLs must not contain
credentials, queries or fragments. Names must be unique; groups must be exactly
`Control plane`, `Portal`, or `Hosts`, with at least one component in each group.

An environment mapping uses `group=Hosts`, a display `name`, host address in
`target`, a nonempty `environment`, and **blank type and port**. It expands to
`<name> gateway` (TCP) and `<name> Nakama` (`/healthcheck`). The environment must
exist in `../environments.tsv`: its first port is the gateway; its ninth port is
the Nakama HTTP API (7350 for dev, with environment offsets). This follows the
existing ordered inventory contract; revisit the index if that contract changes.
Only environments explicitly mapped in the local inventory become components.
Raw IPv6 host addresses are supported. Add explicit rows for bespoke ports.

```bash
python3 backend/deploy/status/provision.py \
  --inventory backend/deploy/status/hosts.example.tsv --dry-run --offline

# On the VM, prompts for credentials; only reads current state:
bash backend/deploy/status/run.sh /root/status-hosts.tsv \
  --url http://127.0.0.1:3005 --dry-run

# Apply desired state, using a pre-existing root-owned 0600 password file:
export KUMA_USERNAME=admin
export KUMA_PASSWORD_FILE=/root/kuma-admin-password
bash backend/deploy/status/run.sh /root/status-hosts.tsv --url http://127.0.0.1:3005
```

Use Kuma's actual loopback port in `--url` (3001 is Kuma's default; the compose
published port may differ). For a direct Python run, install `requirements.txt`
in a virtual environment and provide **only** `KUMA_USERNAME` and `KUMA_PASSWORD`
environment variables. `run.sh` converts the root-only file or hidden prompt to
that environment interface, passes variable names to Docker, mounts inputs read
only, uses host networking, and runs the pinned Python slim image. Do not enable
tracing or store passwords in the repository, inventory, command arguments, or
shell history. Administrators with Docker access can inspect container environment
variables. Use the wrapper on Linux; no Docker socket is mounted into the container.

`--dry-run --offline` does not connect and plans against empty state (every desired
monitor/page is `create`). Connected `--dry-run` authenticates and reads current
state without any write calls. Exit codes: 0 success, 2 invalid configuration,
1 live dependency/connection/reconciliation failure. Both modes print monitor
actions and all page groups without printing targets or credentials.

Reconciliation matches unique monitor names and requires the tag
`managed-by=status-provisioner` on existing matches. Same-name unmanaged monitors
cause a pre-write refusal; rename them or review and explicitly tag them in Kuma
before rerunning. Other unmanaged monitors remain untouched. Missing monitors are
created and tagged immediately; changed managed fields are updated. Notifications,
maintenance and other unmanaged monitor settings are preserved by client edits.
Interrupted creation between monitor creation and tagging requires manual review;
the script refuses to assume ownership on retry. No concurrent provisioners should
run against the same page. Obsolete tagged monitors remain unless `--prune` is
explicit; pruning first updates the page references, then deletes those monitors.

The default public page is `/status/rpg-status`; customize `--slug` and `--title`.
The provisioner owns its title, description, published flag and public groups,
preserves other page settings, and does not modify incident banners or maintenance.
It publishes display names while leaving `sendUrl=false` on component entries.
The page always carries the UDP limitation note. TCP/HTTP checks do not establish
gameplay health. A changed slug creates another page; it does not delete the old one.

Incident banners are posted or cleared without an inventory: omit the inventory
path, because `run.sh` accepts `--incident-post` or `--incident-clear` in its
place. Credentials are read as for any live run (`KUMA_USERNAME` plus
`KUMA_PASSWORD_FILE` or a prompt). Preview first with `--dry-run` (add
`--offline` to avoid any connection):

```bash
bash backend/deploy/status/run.sh --incident-post --dry-run --incident-title "API maintenance" --incident-content "Updates at 15:00 UTC." --incident-style warning
bash backend/deploy/status/run.sh --incident-post --incident-title "API maintenance" --incident-content "Updates at 15:00 UTC." --incident-style warning
bash backend/deploy/status/run.sh --incident-clear
```

`--incident-post` requires both title and content; `--incident-style` is one of
`info` (default), `warning`, `danger`, `primary`, `light`, `dark`. Title and
content are rejected with `--incident-clear`, and `--prune` cannot be combined
with an incident operation. The page defaults to `--slug rpg-status`.

The launcher resolves transitive dependencies on each invocation. Only the direct
client is version-pinned; this is not a fully hashed dependency lock. The PyPI
1.2.1 source archive SHA-256 is
`b59e659f7b32e96e512dcc23ccb6e1a1b08d2db1d72215c8ceb70e5421be67e1`.
For reproducible offline installation, produce and review a full transitive lock
and wheelhouse before deployment. The image digest was resolved from Docker Hub
for `python:3.12-slim-bookworm`; refresh deliberately for security updates.

Verification commands (the pipeline verification session runs these):

```bash
python3 -m unittest discover -s backend/deploy/tests -p test_status_provisioner.py
bash backend/deploy/tests/status_provisioner_test.sh
```

Optional inventory columns `ignore_tls` and `active` accept `yes`/`no` (defaults `no` and `yes`); `description` is sent to Kuma. `active=no` keeps a component listed while pausing its monitor.
