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

## 3. Resumed run, 2026-12-14

### 3.1 Resumption plan and preflight

The run lead authorized the exclusive VM window after lane F cleared its hold and revoked its SSH rule, at approximately `17:53Z`. Section 2 remains the history of the first attempt. The resumed run follows section 1.3; lane F's unmerged Prometheus changes are not a dependency.

- A new temporary SSH `/32` rule was created for this drill: `sgr-0c60bfd5e366b800a`, description naming `s4-d-backups`. The operator address is deliberately not recorded.
- At `18:07:02Z`, both `/home/gha-runner/deploy-hold` and `/var/lib/rpg-deploy-control/deploy-hold` were absent. GitHub's `DEPLOY_HOLD_FILE` variable is unset, so the active path is `/home/gha-runner/deploy-hold`. No `cd.yml` run was in progress when checked before taking the hold.
- VM `develop` checkout: `c65c182`; only the same two pre-existing untracked `.env.bak-*` files. The running manual gateway image labels report `2b79bba0c97ec6a554625b88d59d4bcf9b051a84`. There are 15 manual, 6 CD and 4 studio containers. The existing offsite timer is active/enabled; no tenant-backup/notifier units or tenant-backup environment file exist.
- Discord total is `82`; all 13 failed-counter reasons are `0`. At `18:07:40Z`, `stack.sh health` reports all five checks OK. Disk has 7.2 GiB available; memory has 5411 MiB available.
- Before the timed work, take the hold as `s4-d-backups/oncall-backups`, with a short bounded expiry. Install committed revision `a358de5c` as a separate archive snapshot at `/home/ubuntu/s4-d-backups-oncall-backups`; do not change the VM's `develop` checkout. Provision only `bkdrill` with default TLS and populate all three stores with test data.
- Install the branch's units with an isolated deploy-path override and a root-only environment derived on the VM from the existing offsite configuration. First use a near-future timer calendar, then restore the daily `04:45` schedule. Expect one off-host set containing three age ciphertexts and the final manifest; expect a forced Redis failure to page through `TenantBackupFailed` and the service's `OnFailure` notifier.
- Cleanup includes the throwaway project's volumes, local dumps/state and isolated snapshot; restore the original absent tenant-unit state after demonstrating the empty-registry behavior. Preserve the existing offsite timer, revoke this drill's rule and clear only this drill's hold. No secret, private decryption key, webhook or operator address is copied into evidence.

### 3.2 Resumed results

The hold was set at `18:10:11Z` with `owner=s4-d-backups`,
`task=oncall-backups`, and expiry `19:40:11Z`; it was cleared early after the drill.
The temporary rule ID was `sgr-0c60bfd5e366b800a`; no operator address is recorded.

#### Alert delivery

- The helper test ran at `18:13:27Z` and was observed at `18:13:57Z`. The Discord
  notification counter moved `82 -> 83` and the sum of all Discord failure reasons
  stayed `0 -> 0`. The unique group label was
  `job=s4-d-backups-oncall-20261214`. The total counts attempts; the unchanged
  failure counters and isolated group timing support Discord HTTP delivery
  acceptance. They do not prove that a person saw the message in Discord.
- The first forced failure at `18:23:37Z` failed the service and exercised both the
  backup and `OnFailure` routes. For an attributable counter measurement, the run was
  repeated with `job=s4-d-backups-failure-proof-20261214`: baseline `18:25:11Z`
  was total `86`, failed `0`; the service returned `1` at `18:25:13Z`; at
  `18:25:44Z` the total was `87`, failed `0` (delta `+1`, `+0`). The active alert
  carried `TenantBackupFailed`, `tenant=bkdrill`, `severity=critical`,
  `source=backup`, and the unique job label. Redis was restored healthy before the
  counter observation. The synthetic drill alerts were ended before the final health
  check; no drill alert remained active.

#### Tenant and scheduled backup

- `bkdrill` was provisioned with TLS at `18:15:31Z` and started by `18:15:42Z`.
  A marker row was written to both PostgreSQL databases and a marker key to Redis;
  all three read back successfully at `18:16:43Z`.
- Units were installed from the isolated archive of `a358de5c` at
  `/home/ubuntu/s4-d-backups-oncall-backups`, with a `0600` root-owned environment.
  The near-future timer fired at `18:19:30Z`; the service completed successfully at
  `18:19:40Z`. The run manifest recorded set `20261214T181932Z` and all three local
  dump names. The configured recipient file contained one public native recipient
  and no private identity. No decryption identity was copied or generated by the drill.
- The off-host set contains exactly four objects (the three encrypted dumps and the
  final manifest):

  | Object | Bytes | SHA-256 |
  |---|---:|---|
  | `meta-20261214T181931Z.dump.age` | 50,344 | `d48d67678779225fef2d822f107cdad83a571acbcbc341a244e9384d214f4668` |
  | `gamestate-20261214T181931Z.dump.age` | 18,294 | `268fc1a1e85f88110256a2910aa8a775d527346870b1eb9882a79ed9efb68006` |
  | `redis-20261214T181932Z.rdb.age` | 2,404 | `9e44a26a996095462142ae9bd1a80ff349ac522b8828eaffae19e526db5d8083` |
  | `manifest.txt` | 603 | — |

  Each ciphertext began with `age-encryption.org/v1`; downloaded object sizes and
  hashes matched the manifest. The manifest's host field was not copied into this
  record.

#### Cleanup and restoration

- The tenant was stopped and deprovisioned at `18:26:49Z`; its compose volumes,
  containers, network, retired state, local dumps and logs were removed. A final
  empty-registry service run returned success and printed `no tenants selected`.
  Decision: disable and remove the tenant timer because no tenant timer existed
  before the drill; the empty-registry run proved that a future enabled timer would
  exit `0` safely. The temporary tenant units and environment were then removed,
  restoring their preflight absence. The original `rpg-offsite-backup.timer` remains active and
  enabled with its pre-run configuration hash; the manual stack's five health checks
  remain `OK`.
- Deleting the exact four-object test set returned `AccessDenied` (the role cannot
  delete it). It remains under the tenant prefix. The bucket lifecycle is enabled:
  current objects expire after 35 days and noncurrent versions after 7 days. No
  credential, webhook, private age key or operator address was written to the repo,
  VM evidence or this record.
- Final VM evidence at `18:29:20Z`: manual stack health `nakama OK (https)`,
  `gateway OK`, `game server OK`, `redis OK`, and `registry OK`; manual container
  inventory hash unchanged; checkout remains `c65c182` with only the two pre-existing
  `.env.bak-*` files; zero `bkdrill` containers, volumes and networks. The CD
  (`rpg-tc-*`) and `studio-hub-*` stacks were not touched.
- The `s4-d-backups` hold was cleared after cleanup. Revocation was submitted for
  `sgr-0c60bfd5e366b800a`; the subsequent describe returned `NotFound` and a group
  listing confirmed zero rules with a `s4-d-backups` description. An owner-unknown
  22/tcp rule was preserved rather than risk revoking another operator's access.
  At `18:35:35Z`, both hold paths were absent, all six checked temporary paths were
  absent, the command helper was removed, and the original offsite timer remained
  active/enabled.

#### Command shapes and deviations

Commands below omit public addresses, bucket/account names, credentials and key values.

| Check | Command shape | Observed result |
|---|---|---|
| Live helper | `bash monitoring/notify.sh --alertname OnCallTestAlert --severity warning --source test --summary <drill-summary> --label job=<unique-group> --minutes 5` | 1 notification attempt; 0 additional failures, in 30 seconds |
| Tenant lifecycle | `bash tenant/tenant.sh provision bkdrill --apply`; `start bkdrill --apply`; `status bkdrill` | 6 runtime containers running; one role-provisioning job exited successfully; TLS on |
| Scheduled run | Timer drop-in clears `OnCalendar`, sets `2026-12-14 18:19:23 UTC`, `RandomizedDelaySec=0`, `Persistent=false`; `systemctl enable --now rpg-tenant-backup.timer` | Timer `LastTriggerUSec=18:19:30Z`; backup service exit 0 in 10 seconds |
| Off-host evidence | `aws s3api list-objects-v2 --bucket <existing-bucket> --prefix rpg-mmo/test-cloud/tenants/bkdrill/20261214T181932Z/`; `aws s3 cp`; `sha256sum`; `head -c 21` | 4 objects; 3/3 ciphertext sizes, hashes and age headers matched |
| Failure injection | `docker stop rpgt-bkdrill-redis`; `systemctl start rpg-tenant-backup.service`; `docker start rpgt-bkdrill-redis` | 2 intentional failed runs, each at Redis; 1 isolated counter proof, delta +1 total / +0 failed; Redis restored healthy |
| Cleanup | `tenant.sh stop`; exact tenant `docker compose ... down --volumes`; `tenant.sh deprovision`; empty-registry service run | 0 tenant containers, volumes or networks; empty-registry exit 0; original absent unit state restored |
| Daily schedule | Remove drill timer drop-in; `systemctl cat rpg-tenant-backup.timer` before removing temporary units | `OnCalendar=*-*-* 04:45:00`, `RandomizedDelaySec=10m`, `Persistent=true` |
| Existing infrastructure | `bash stack.sh health`; hashes of existing container IDs/start times and offsite timer definition | 5/5 health checks OK; 25 existing container IDs/start times unchanged; timer hash unchanged |
| Remote retention | Exact-set `aws s3 rm --recursive`; exact `aws s3api delete-object`; lifecycle configuration read | Delete denied (exact API exit 254, `AccessDenied`); 4 objects retained; enabled whole-bucket expiry 35 days / noncurrent 7 days |

- The snapshot is a git archive, not a Git working tree. Its manifest reports
  `git_sha=unknown`; the input revision is recorded here as `a358de5c`.
- The backup service ran as `ubuntu` through a temporary drop-in to reuse the
  VM's existing AWS credential provider without copying credentials. Its public
  configuration used the allowed existing `rpg-mmo/test-cloud/` namespace with
  the new `tenants/bkdrill/` sub-prefix. IAM was not changed.
- The first failure's shell transport lost the buffered counter output when
  systemd reported the expected failure on stderr. A second run used an isolated
  job label via a temporary `TENANT_BACKUP_NOTIFY_CMD` override (same committed
  helper, with `--label job=... --minutes 2`) and captured an exact before/after
  pair. Both failure alerts and the `OpsUnitFailed` notification were visible in
  Alertmanager; only the isolated pair is claimed as the measured +1.
- Operator command corrections were needed for PowerShell binary piping, S3 path
  joining and age-header length; the committed backup/notification scripts needed
  no edits. During an unnecessary cleanup access-rule attempt, AWS's duplicate-rule
  error echoed the operator address into tool diagnostics. It was not persisted
  in repository or VM evidence; no address is reproduced here. No additional rule
  was created, and unrelated rules were left untouched.

#### Acceptance and limits

The resumed run proves on-call routing acceptance, a timer-triggered per-tenant backup
with a manifest and age-encrypted off-host objects, and a forced backup failure that
raises `TenantBackupFailed` while Discord failure counters stay unchanged. It does
not prove human display or acknowledgement in Discord, because Alertmanager exposes
delivery acceptance but the webhook API has no message listing. The retained test set
will be removed by the bucket lifecycle because the VM role lacks delete permission.

