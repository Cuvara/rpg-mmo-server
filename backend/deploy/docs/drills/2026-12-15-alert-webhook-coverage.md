# 2026-12-15 alert webhook coverage audit

Issue #579 item 4. Question: for each environment, can an alert reach a person?
Read-only audit. No container, file or setting changed on the VM. No webhook URL,
token or IP was read, printed or stored: the webhook file was measured by byte
count only, and the VM appears as `<vm>`.

Audit window: 2026-12-15 14:10:12Z to 14:10:31Z (VM clock, UTC). VM: the cloud test VM
(`rpg-test`), over the existing SSH `/32` rule `temp-run-lead-2026-12-15`, which was
not changed or revoked.

## Coverage

| Environment | Alert source | Receiver | Webhook | Evidence command (secrets elided) | Time UTC |
|-------------|--------------|----------|---------|-----------------------------------|----------|
| Cloud test VM, manual stack (compose project `rpg-mmo-meta`, `rpg-alertmanager`) | Prometheus rules in `monitoring/alerts.yaml`; `monitoring/notify.sh` (backup and unit failures) | `discord` for `warning` and `critical`; `null` for `info` | **configured**: file non-empty, 121 bytes, value not read; Alertmanager `/-/healthy` returns `OK` | `ssh ubuntu@<vm> 'docker exec rpg-alertmanager sh -c "wc -c < /run/alertmanager-secrets/discord-webhook-url"'` prints `121`; `docker exec rpg-alertmanager wget -qO- http://localhost:9093/-/healthy` prints `OK` | 14:10:12 |
| Cloud test VM, CD stack (compose project `rpg-mmo-test-cloud`, `rpg-tc-*`) | None. The stack runs `gameserver`, `gateway`, `nakama`, `postgres`, `postgres-game`, `redis` only | None | **not-applicable**: no Alertmanager, Prometheus or LGTM container (count of `rpg-tc-(lgtm\|prometheus\|alertmanager)` is 0). Monitoring is off, as `RUNBOOK-CLOUD-VM.md` requires while the manual stack holds port 9093. Its `.env` could not be read (permission denied, and `.env` is a secret file), so `MONITORING_ENABLED` is inferred from the running containers, not read | `docker compose ls --all`; `docker ps --format '{{.Names}}' \| grep -cE '^rpg-tc-(lgtm\|prometheus\|alertmanager)'` prints `0` | 14:10:23 to 14:10:31 |
| Tenant stacks (`backend/deploy/tenant/`, issue #567) | `tenant-watch` probe feeding rules `TenantGameServerDown`, `TenantGatewayDown`, `TenantWatchStale` on the platform Prometheus | Platform Alertmanager (`discord`) | **not-applicable per stack**: a tenant stack has no Prometheus or Alertmanager by design (`TENANTS.md`, decision on how a tenant is watched). The path exists only through the platform stack with the opt-in `tenant-watch` profile. **That path is not running on the VM**: 0 `tenant-watch` containers, `tenant/watch/` holds 1 entry (no `<id>.targets` file expected), no tenant compose project is listed | `docker ps -a --format '{{.Names}}' \| grep -ci tenant-watch` prints `0`; `ls -A backend/deploy/tenant/watch \| wc -l` prints `1` | 14:10:23 to 14:10:31 |
| Control-plane host-down monitor | None found | None | **missing**: `ONCALL.md` lists "Host down" as NOT wired (E3 task 3.5 supplies it later). No script, workflow, systemd unit or compose service in `backend/deploy` or `.github/workflows` implements it. Local node-exporter rules die with the host and cannot page for it | `grep -niE 'host.?down' backend/deploy/docs/ONCALL.md`; `grep -rniE 'host.?down\|uptime' .github backend/deploy/systemd` finds no monitor | repo read |
| Systemd unit failures on the VM | `rpg-notify-failure@.service` through `OnFailure=` | Manual-stack Alertmanager via `notify.sh` | **missing for the unit that exists**: the only rpg timer on the VM is `rpg-offsite-backup.timer`, and its service has no `OnFailure=rpg-notify-failure@` (matching lines: 0). `rpg-tenant-backup.service` in the repo does have it but is not installed | `systemctl cat rpg-offsite-backup.service \| grep -ciE 'OnFailure=.*notify'` prints `0`; `systemctl list-timers` | 14:10:31 |

## Limits of this audit

- The webhook is proven present, not proven valid. Delivery was proven on 2026-12-14
  ([alerting drill](2026-12-14-alerting.md)): Discord acknowledged 52 notifications and the failed
  counter stayed 0. This audit adds no delivery test.
- The CD stack `.env` was not read. The no-monitoring state rests on container evidence.
- Only this VM was audited. Production, staging and any k3s environment were out of scope and
  not reached.
- The webhook is one shared channel for the manual stack. A tenant alert and a platform alert
  land in the same Discord channel.

## Gaps and follow-up items

1. **Host down has no source (missing).** If the VM dies, Prometheus and Alertmanager die with it
   and nothing pages. Needs an external checker (outside the VM) that calls a webhook or a
   dead-man's-switch service. Owner: E3 task 3.5. Do not close #579 item 4 as covered.
2. **Tenant watch is not deployed on the test VM.** Start it with
   `docker compose --profile monitoring --profile tenant-watch up -d` when the first tenant
   goes live, and add it to the tenant onboarding checklist. `TenantWatchStale` does not cover a
   probe that never started (`MONITORING.md`, Tenant watch, Limits).
3. **Tenant hosts other than this VM have no alert path.** A tenant on its own host would need
   its own platform monitoring stack and webhook, or a remote probe. Undecided in
   `TENANTS.md`.
4. **`rpg-offsite-backup.service` has no failure notification.** Add
   `OnFailure=rpg-notify-failure@%n.service` as `rpg-tenant-backup.service` does, and install
   `rpg-notify-failure@.service` on the VM.
5. **CD stack has no alerting.** Accepted while the manual stack runs monitoring. Revisit when
   the manual stack goes away: `cd.yml` needs a per-environment `ALERTMANAGER_PORT` and the
   `ALERTMANAGER_DISCORD_WEBHOOK_URL` Environment secret (`RUNBOOK-CLOUD-VM.md`).
6. **Alertmanager has one receiver.** No second channel exists if the Discord webhook is revoked
   or the channel is deleted.
