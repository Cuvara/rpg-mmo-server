# Concierge pilot on-call

The **owner is the single on-call person**. There is no rota yet. The owner
names any second person and arranges their access before relying on them.
Support hours and the response target are **owner decisions**, still to be set;
this guide does not promise a response time.

The paging channel is the Discord channel behind the manual stack's Alertmanager
`discord` receiver. Channel access belongs to the owner and any named second
person. The helper never reads or needs the receiver's webhook.

## Routing and escalation

[`monitoring/alertmanager.yml`](../monitoring/alertmanager.yml) routes `warning`
and `critical` to `discord`; `info` goes to `null` and does not page. Alerts are
grouped by `alertname, job, game, map_id`: `group_wait` is 30 seconds,
`group_interval` is five minutes, and `repeat_interval` is four hours. Resolved
notices are enabled. Tenant labels are attached to alerts but are not a grouping
key, so several tenants' failures can share one notification.

There is **no automated escalation** and Discord has no acknowledgement workflow.
The owner checks the channel within the response target they set, investigates,
and records the incident and recovery. If help is needed or the incident remains
unresolved at the owner's chosen escalation point, the owner manually contacts
the named second person. The owner must choose that person, an alternative
contact method, the response target and escalation point before treating this
as staffed coverage. A Discord repeat is a reminder, not an acknowledgement or
escalation.

## Alert sources

| Source | State and route |
|---|---|
| Prometheus rules | **Wired:** 13 rules feed Alertmanager. Warning/critical page; the info rule does not. Meanings and response checks: [MONITORING.md, Alerting](MONITORING.md#alerting). Coverage and limitations: [2026-12-14 alerting drill](drills/2026-12-14-alerting.md). |
| Failed per-tenant backup | **Wired by `tenant/backup-tenants.sh`**, using `monitoring/notify.sh` with `source=backup` and the tenant ID. See [DISASTER-RECOVERY.md](DISASTER-RECOVERY.md) for scheduling, manifests and evidence. |
| Failed operation | **OnFailure template available:** `systemd/rpg-notify-failure@.service` sends `OpsUnitFailed`, warning, `source=operation`, with the failed unit name. Each operation must opt in with `OnFailure=`; installing the template alone does not monitor all jobs. |
| Host down | **Written, not deployed or drilled live yet.** The host that runs the control plane (the cloud test VM) is covered by `.github/workflows/host-down-probe.yml`, which runs on GitHub-hosted runners and posts straight to the Discord webhook, because Alertmanager dies with the host. Each additional tenant host is covered by the hosting-platform control plane SSH prober, with `ONCALL_WEBHOOK_URL` set to the test VM's Alertmanager. Until the secrets below are set and the drill has run, treat host down as **not wired**. See [Host-down probe](#host-down-probe-setup) and [MONITORING.md](MONITORING.md#host-down-probe). Local host metrics rules do not provide an independent host-down page. |
| Certificate expiry | **NOT wired:** tenant certificates have no expiry reminder; see [TENANTS.md, Limitations](TENANTS.md#limitations). A future scheduled certificate check can call `notify.sh --alertname TenantCertificateExpiring --severity warning --source certificate --tenant <id> --summary <expiry details>` before expiry. Rotation remains manual. |

## Reusable notification helper

`TenantBackupFailed` uses the stable labels `alertname=TenantBackupFailed`,
`severity=critical`, `source=backup` and `tenant=<id>`. A failure sets a
1500-minute (25-hour) expiry, longer than the daily backup cadence. A later
successful backup of that tenant sends the same labels with `--resolve`, ending
the alert immediately. Resolution delivery is best effort: a failed send is
logged but does not turn a successful backup into a failed run.

A RESOLVED notice normally means that a later backup succeeded. If no later run
happens, or resolution delivery fails, Alertmanager also expires the alert after
25 hours from the last delivered failure. That expiry is not proof of recovery;
check the tenant's latest successful run manifest and offsite set. This path
does not detect a scheduler that stops running.

Applied backups sharing `TENANT_BACKUP_ROOT` hold its `.backup-tenants.lock`
with non-blocking `flock` for the whole run. A second apply exits non-zero with
an explicit lock message before writing a manifest or sending tenant alerts.
It does not page as `TenantBackupFailed`; a systemd `OnFailure` hook may still
report the failed unit. Dry runs need no lock. Do not delete the lock file to
bypass an active run.

Run from the deploy directory on the manual-stack host:

```bash
bash monitoring/notify.sh --alertname OncallTest --severity warning \
  --source test --summary 'Concierge on-call delivery test' \
  --label job=oncall-test --minutes 5
```

`ALERTMANAGER_URL` defaults to `http://127.0.0.1:9093`. The helper posts exactly
one alert to `/api/v2/alerts`. It returns 0 for HTTP 2xx (API acceptance), 1 for
delivery failure with a sanitized HTTP status, and 2 for usage errors. Acceptance
does not prove Discord delivery. It does not retry. `source` defaults to
`operation`; `--tenant` is optional. Additional `--label key=value` options can
repeat with distinct, non-reserved label names. Values and summary are JSON
escaped. Lifetime defaults to 30 minutes; `--minutes` accepts a positive integer
up to 525600. `--resolve` sets `endsAt` to the current time; use exactly the
firing alert's labels to resolve it. `--dry-run` prints the JSON and sends
nothing. Do not put secrets in labels or summaries: those are visible in
notifications and dry-run output.
The helper needs Bash, GNU date and curl, with no jq dependency.
`NOTIFY_CURL_CMD` overrides the curl executable for offline testing.

For a systemd operation, install the template under `/etc/systemd/system/`, then
add this to the operation's `[Unit]` section or a drop-in:

```ini
[Unit]
OnFailure=rpg-notify-failure@%n.service
```

The template's `Environment=RPG_DEPLOY_DIR=/opt/rpg-mmo/deploy` follows the
checkout convention in [DISASTER-RECOVERY.md](DISASTER-RECOVERY.md). If the
checkout is elsewhere, do not edit the shipped line. Run
`sudo systemctl edit rpg-notify-failure@.service` and add a drop-in with
`[Service]` and `Environment="RPG_DEPLOY_DIR=<absolute deploy dir>"`, as in
[PILOT-ONBOARDING.md](PILOT-ONBOARDING.md) step 5.1. The tenant units
`rpg-tenant-backup.service` and `rpg-tenant-retired-prune.service` use the same
default and need the same drop-in (see
[TENANTS.md](TENANTS.md#retired-env-retention)). The helper runs through Bash. Reload systemd after unit
installation or changes. The notifier does not have its own `OnFailure`, so a
delivery failure cannot recursively trigger more notifier units. It reports
failure-state transitions, not successful jobs or jobs that never start.

## Proving delivery

Before sending the test above, capture the manual stack's counters, then capture
them again after the group wait and delivery. Read metrics only; no receiver
secret is needed:

```bash
curl -fsS http://127.0.0.1:9093/metrics \
  | grep -E '^alertmanager_notifications(_failed)?_total\{.*integration="discord"'
```

Record UTC times, the before/after values and the test's unique labels in the
task's drill record. `alertmanager_notifications_total{integration="discord"}`
must increase, while every matching
`alertmanager_notifications_failed_total{integration="discord"}` counter stays
unchanged. The total counts attempts, so an increase alone is insufficient.
Attribute the increase to this test using its Alertmanager group and timing;
unrelated firing or resolved notices can also increment it. Allow for the
five-minute group interval when reusing an existing group, or use a unique
`--label job=...` for a fresh group. Resolved notices later increment counters
too. A human must also check that the alert appears in the intended Discord
channel; the counter cannot prove its display or that the owner read it.

The [existing alerting drill](drills/2026-12-14-alerting.md) proves the manual
stack's prior synthetic route. A new helper run and a forced operation or backup
failure need their own evidence; this guide is not a record of those runs.

## Host-down probe setup

`host-down-probe.yml` is the page for loss of the host that runs the control plane. Its design, state
handling and limits are in [MONITORING.md, Host-down probe](MONITORING.md#host-down-probe). Nothing in
this section has been run on the live repository yet; the live set-up and the first drill belong to a later
task (`alert-vm`).

Set the two repository secrets (Settings, Secrets and variables, Actions; repository level, not an
Environment). Run each command, then type or paste the value at the prompt and finish with Ctrl-D. Never
put a value on the command line, in a file in the repository, in a variable or in a chat message:

```bash
gh secret set HOST_PROBE_TARGET --repo Cuvara/rpg-mmo-server < /dev/stdin
gh secret set HOST_PROBE_WEBHOOK_URL --repo Cuvara/rpg-mmo-server < /dev/stdin
```

| Name | Kind | Content |
|---|---|---|
| `HOST_PROBE_TARGET` | repository secret | `<host>:<port>` of the control-plane host's public gateway TCP endpoint |
| `HOST_PROBE_WEBHOOK_URL` | repository secret | Discord webhook URL of the same on-call channel Alertmanager posts to (the value of `ALERTMANAGER_DISCORD_WEBHOOK_URL` may be reused) |
| `HOST_PROBE_MODE` | repository variable, optional | `tcp` (default) or `tls`. Set it with `gh variable set HOST_PROBE_MODE --repo Cuvara/rpg-mmo-server --body tls`. It holds no secret |

The target is a secret because the repository and its Actions logs are public. Rotate the webhook by
setting the secret again; the next run uses the new value.

**Drill.** Prove the real delivery path without taking the host down:

```bash
gh workflow run host-down-probe.yml --repo Cuvara/rpg-mmo-server -f drill=true
```

Dispatching the workflow is a human gate (`workflow-dispatch`): the owner or operator runs it, not an
agent. Expect one message that starts with `[DRILL]` in the on-call channel and a green run. A drill never
changes the saved state. Record the run URL and UTC time in the drill record.

**What a message means.**

- `[host-down]`: the probe could not open a connection to the gateway port in every attempt (3 attempts,
  20 s apart by default). The host, its network, a provider firewall rule or the gateway port may be gone.
  It is sent once per outage.
- `[host-recovered]`: the next successful probe after a down message, with the outage duration. It does
  not prove that the game works.
- `[DRILL]`: a test; no action is needed.

**First actions on `[host-down]`.** Check the provider console for the instance state and the firewall rules
for the gateway port. Try SSH from the operator machine. If the instance is running, check `docker ps` and
the gateway on the host ([RUNBOOK-CLOUD-VM.md](RUNBOOK-CLOUD-VM.md)). Decide whether it is the host or only
the probe: a wrong `HOST_PROBE_TARGET` after a port or address change looks the same as an outage.
No message for a long time is not proof that all is well: GitHub may delay or drop scheduled runs, and
disables them after 60 days without repository activity. Open the Actions tab for `Host-down probe` and
check the last run time. A run that failed with a redacted `::error::` could not deliver the message and
retries on the next run.

**Additional tenant hosts.** The GitHub probe does not cover them. Their host-down alert comes from the
control plane SSH prober (hosting-platform `docs/operations/host-down-alerts.md`) through the test VM's
Alertmanager, and each of them runs its own Alertmanager for tenant alerts
([MONITORING.md, coverage split](MONITORING.md#host-down-coverage-split)). If the test VM is down, only the
GitHub probe pages, and it pages for the VM only.

## Tenant watch readiness

A host with registered tenants must run the tenant watch, or a dead tenant pages nobody. Run
`./tenant/tenant.sh check` from the deploy directory: `Host: READY ...` exit 0 is the evidence, `Host: NOT
READY ...` exit 1 means start `docker compose --profile monitoring --profile tenant-watch up -d`
([PILOT-ONBOARDING.md](PILOT-ONBOARDING.md) step 3.8, [MONITORING.md](MONITORING.md#tenant-watch)).

## Limits

Alertmanager currently runs only on the **manual stack**, so this helper must run
on that host and reach its loopback API. The CD and tenant stacks do not each
have their own Alertmanager. If the manual stack's monitoring profile is down,
**nothing pages through this path**. Loss of that host also loses its local
notifier; the external host-down probe above is written to page for that case
but is not deployed or drilled live yet, and it is best effort (GitHub may delay
scheduled runs). This is a single monitoring host and a single human, without an
independent fallback.

Offline helper contract checks are in `tests/monitoring/notify_test.sh`; run
`bash tests/monitoring/notify_test.sh` from the deploy directory in the verify
session. They use fake curl and do not contact the stack or Discord.
