# Tenant backup and on-call drill, 2026-12-14

This record covers the on-call notification path and the per-tenant backup rehearsal authorized by plan `s4-d-backups`. The live run is recorded with UTC timestamps; the file name follows the plan date.

## 1. Plan (written before the drill)

### 1.1 State found and target

- Repository: `rpg-mmo-server`, branch `feat/deploy/tenant-backups-oncall-backups`; the VM checkout will be a separate checkout under `/opt` or the operator home so its `develop` checkout is not changed.
- Target: the AWS cloud test VM described by `RUNBOOK-CLOUD-VM.md` (manual compose project `rpg-mmo-meta`, container prefix `rpg`, Alertmanager on loopback). The CD stack (`rpg-tc-*`) and `studio-hub-*` remain untouched.
- The manual stack's Alertmanager/Discord route is the existing notification path. I will read only its notification counters and health endpoints; the Discord webhook value will never be read, printed, copied, or written to this record.
- The existing `rpg-offsite-backup` timer and its data remain untouched. The tenant timer is installed as a separate unit and uses the existing offsite bucket and public age recipient configured on the VM.
- Expected baseline: Alertmanager's Discord notification counter is readable; the matching failed counter is readable; both are recorded before and after the test alert. The tenant registry may be empty before provisioning.

### 1.2 Safety and restoration

- Set the measurement deploy hold for the timed work and clear it at the end, recording UTC times and the hold path. Do not touch CD or studio containers.
- Add one temporary AWS security-group SSH `/32` rule with a drill description only if access requires it; record its rule id without recording operator IP details, and revoke it before completion.
- Use only the existing SSH key and the VM's public address from the runbook; no key material, webhook, passwords, bucket credentials, or private age key may enter a file, log, command output, or this record.
- Install branch files in an isolated checkout. The only tenant mutation is a throwaway tenant provisioned with `tenant.sh`; kill only processes/containers started by this drill.
- Restore stopped containers and files, remove local test dumps, stop/deprovision the test tenant, remove its volumes, remove off-host test objects only if the VM role allows deletion (otherwise record lifecycle cleanup), revoke the temporary rule, clear the hold, and verify manual-stack health is unchanged.

### 1.3 Procedure and expected evidence

1. Capture UTC time, checkout revision, stack/container inventory, deploy-hold state, and the two Discord counters without exposing secrets.
2. Run `monitoring/notify.sh --alertname OnCallTestAlert --severity warning --source test --summary ...` with a unique label. After Alertmanager's group wait and scrape interval, expect the Discord total to increase by exactly one attributable notification and the failed counter to remain unchanged.
3. Provision tenant `bkdrill` with default TLS using `tenant.sh provision --apply`, start it, confirm health, and write a small non-trivial row/request through its own endpoint or container.
4. Install `rpg-notify-failure@.service`, `rpg-tenant-backup.service`, `rpg-tenant-backup.timer`, and a root-only `/etc/rpg-mmo/tenant-backup.env` derived from the existing offsite recipient and bucket without printing values. Trigger one near-scheduled timer run and restore the daily schedule. Expect a per-tenant S3 prefix containing age-encrypted meta, game-state, and Redis objects plus a manifest with sizes and SHA-256 lines.
5. Force one tenant backup failure by stopping or misnaming only the test tenant's Redis, run the backup unit, and expect a failed unit, a `TenantBackupFailed` alert, one additional Discord notification, and no failed-notification counter increase. Restore Redis afterward.
6. Clean up the tenant, local dumps and permitted remote test sets; decide from evidence whether the tenant timer remains enabled with an empty registry; verify manual stack health and that CD/studio stacks are unchanged.
7. Append results with UTC times, exact counter values/deltas, S3 object listing without account identifiers, deviations, and the limits of proof (Alertmanager acceptance versus a human checking Discord display).

Expected acceptance values: one successful scheduled tenant backup set off-host with a manifest; one forced failure alert; no private key on the VM; temporary SSH rule revoked; deploy hold cleared; test tenant removed.

## 2. Results

### 2.1 Preflight evidence

- At `2026-12-14T17:16:06Z`, the VM read-only snapshot succeeded over SSH. The manual stack had the expected `rpg-*` containers, the CD stack had `rpg-tc-*` containers, and `studio-hub-*` was present. `rpg-offsite-backup.timer` reported `active` and `enabled`.
- The VM had an existing legacy hold at `/home/gha-runner/deploy-hold`, owned by `monitoring-fixes` (`task=s4-f-monitoring/monitoring-fixes VM verification (#578 #584 #580)`, expiry `2026-12-14T20:48:56Z`). The shared hold path was absent. I did not modify, clear, or claim this hold.
- The plan was written before any VM mutation. No test alert was posted, no tenant was provisioned, no unit or environment file was installed, and no backup or cleanup command was run.

### 2.2 Blocked execution

A subsequent read-only SSH check, using the same documented host and key, timed out on port 22. The temporary security-group access used by the earlier task was no longer available. Because the run lead did not provide an exclusive VM window and the standing instruction was to preserve the other task's hold, the live drill could not proceed safely.

### 2.3 Acceptance and limitations

- On-call routing and the reusable helper were reviewed locally, but the required live counter delta and Discord test alert were **not run**.
- The scheduled off-host tenant backup and manifest were **not run**; no S3 objects were created by this drill.
- The forced failure and `TenantBackupFailed` alert were **not run**.
- Tenant cleanup, timer restoration, security-group revocation, and hold clearing were **not performed by this worker** because no tenant or timer was created and the hold/access belonged to another task.
- A coordinator with an exclusive VM window must resume from section 1.3. The existing legacy hold and SSH rule state must be reconciled by its owner first.

