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
| Host down | **NOT wired yet:** E3 task 3.5 supplies the host-down source later. A future external host check can call the helper with `--source host --severity critical` on a live monitoring host. Local host metrics rules do not provide an independent host-down page. |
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

## Limits

Alertmanager currently runs only on the **manual stack**, so this helper must run
on that host and reach its loopback API. The CD and tenant stacks do not each
have their own Alertmanager. If the manual stack's monitoring profile is down,
**nothing pages through this path**. Loss of that host also loses its local
notifier; independent host monitoring is deferred to E3 task 3.5. This is a
single monitoring host and a single human, without an independent fallback.

Offline helper contract checks are in `tests/monitoring/notify_test.sh`; run
`bash tests/monitoring/notify_test.sh` from the deploy directory in the verify
session. They use fake curl and do not contact the stack or Discord.
