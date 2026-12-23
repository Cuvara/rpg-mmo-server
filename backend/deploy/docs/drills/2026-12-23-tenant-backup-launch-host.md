# Tenant backup timer on the launch host, 2026-12-23

This record covers Part A of task `s8-k3-eng-gaps/backup-launch-host`: install
`rpg-tenant-backup.timer` on the launch host (the cloud test VM of
[RUNBOOK-CLOUD-VM.md](../RUNBOOK-CLOUD-VM.md)) following
[PILOT-ONBOARDING.md step 5.1](../PILOT-ONBOARDING.md#51-host-schedule-once-per-host),
leave it enabled, and record its first **scheduled** run. Part B (a restore at a
realistic size) has its own record. The file date follows the first scheduled run
(2026-12-23 UTC); execution starts 2026-12-22 UTC.

The record and its evidence directory hold no IP address, host name, bucket name,
account id, rule id or secret value. The off-host base is written as `<offsite>`.

## 1. Plan (written before any VM change)

### 1.1 State found (read only, 2026-12-22 17:07-17:20 UTC)

| Item | Found |
|---|---|
| VM deploy checkout | `/home/ubuntu/rpg-mmo-server`, `HEAD` `358aad27` (same as this branch's base); only the two pre-existing untracked `backend/deploy/.env.bak-*` files. `pwd -P` of `backend/deploy` is `/home/ubuntu/rpg-mmo-server/backend/deploy` |
| Last 5 `cd.yml` runs on `develop` | All `completed`/`success`; newest at `358aad27`, created 16:44:20Z |
| Deploy hold | `DEPLOY_HOLD_FILE` = `/var/lib/rpg-deploy-control/deploy-hold`; at 17:07Z the hold directory held no file (legacy path still to be checked under the hold step) |
| Disk, memory | Root 48G, 6.7G free (86% used); 5408 MiB memory available |
| Tenant registry | `tenant.sh list` (as root): header only, **no tenant registered**. `tenant/state/` is root-owned 0700 and holds no `tenants.tsv` |
| Tenant-secrets age identity | **Absent** for root and for `ubuntu` (`~/.config/rpg-mmo/tenant-secrets/identity`). `provision --apply` and every backup need it (TENANTS.md, Secrets at rest) |
| Units in `/etc/systemd/system` | `rpg-tenant-retired-prune.{service,timer}` with drop-in `rpg-tenant-retired-prune.service.d/deploy-dir.conf` (`RPG_DEPLOY_DIR` = the checkout above); `rpg-offsite-backup`, `rpg-disk-hygiene`, `rpg-burn-in-collect`, `ci-runner-*`. **No** `rpg-tenant-backup.{service,timer}` and **no** `rpg-notify-failure@.service` |
| `/etc/rpg-mmo` | `offsite.env` (root:ubuntu 0640; keys `OFFSITE_S3_URI`, `OFFSITE_AGE_RECIPIENTS_FILE`, `OFFSITE_RETENTION_DAYS`, `AWS_DEFAULT_REGION`, `OFFSITE_PRUNE_MODE`; prune mode `lifecycle`, retention 35), `offsite-recipients.txt` (one line, a post-quantum `age1pq1` public recipient, 0 age private-key lines), `burn-in.env`, `disk-hygiene.env`. **No** `tenant-backup.env` |
| AWS credentials | Instance role present (IMDS lists one role); no static keys needed. The host offsite job runs as `ubuntu`; the tenant unit runs as root and reaches the same role through IMDS |
| Tools | `age` v1.4.0, `aws` CLI, systemd 255; in a tmpfs throwaway test (keys destroyed) a mixed classic + post-quantum recipient set encrypted with exit 0 and a post-quantum set round-tripped |
| Local images for a starter tenant | `postgres:16.4-alpine`, `heroiclabs/nakama:3.40.0`, `redis:7.4-alpine`, `rpg-mmo/gateway:dev`, `rpg-mmo/gameserver-dotnet:dev` all present; `modules/nakama.so` present (19 MB, 2026-12-20). Nothing to build or pull |
| Provision dry run `bklaunch` | Slot 0, ports 20000-20017 free, TLS on, sealed `require`, isolation preflight OK, `DRY RUN: nothing written` |
| R8 burn-in | `rpg-burn-in-collect.timer` hourly (last 17:07:40Z, next 18:07:28Z), 137 samples; `BURN_IN_UNITS` already lists `rpg-tenant-backup.service`. Burn-in runs until 2026-12-24T02:33Z: no heavy I/O |
| Containers | 29 running (manual `rpg-*`, CD `rpg-tc-*`, `studio-hub-*`, `hp-control-plane-*`) |

### 1.2 Procedure and expected values

Every command runs over SSH from the VM deploy checkout (`backend/deploy`). Gated
steps (shared-infra, db-backup-restore; owner blanket approval for this task on the
test VM, relayed by the run lead) are announced to the run lead in one line before
they run.

1. **Hold.** Re-check the last CD runs; read both hold paths; take the hold at
   `/var/lib/rpg-deploy-control/deploy-hold` with a copied drill `hold.py`
   (owner `backup-launch-host`, task `s8-k3-eng-gaps/backup-launch-host`, expiry
   90 minutes). Expected: both paths absent, set line read back equal. Capture
   `before.json` (every container: id, name, image, state, start time, restart count).
2. **Tenant.** Create the host's tenant-secrets identity once, as TENANTS.md
   "Create the key (once per host)" says, for root (the user that runs `tenant.sh`
   here because `tenant/state` is root-owned, and the user of the backup unit):
   `/root/.config/rpg-mmo/tenant-secrets/identity`, directory 0700, file 0600, private
   key never printed. Recovery recipient: the host's existing **public** offsite
   recipient (`TENANT_SECRETS_RECIPIENTS_FILE=/etc/rpg-mmo/offsite-recipients.txt`), so
   the offline offsite identity also opens the tenant-secret ciphertext in a backup set.
   Then `tenant.sh provision bklaunch --apply` (TLS default, no `--firewall`, no
   endpoint), `tenant.sh start bklaunch --apply` (local images, no build) and
   `tenant.sh status bklaunch`. Expected: registry row `tenant-bklaunch`, the realtime
   containers running/healthy plus one role job exited 0. `bklaunch` stays registered.
3. **Units.** Install `rpg-notify-failure@.service`, `rpg-tenant-backup.service` and
   `rpg-tenant-backup.timer` with the step 5.1 `install` commands (they are missing).
   Compose `/etc/rpg-mmo/tenant-backup.env` (root:root 0600) on the VM with `sed`/`awk`
   so that no value is printed. Expected keys, by name: `TENANT_OFFSITE_S3_BASE`
   (= `OFFSITE_S3_URI` of `offsite.env` without its trailing `/`, plus `/tenants`: the
   per-tenant layout of the 2026-12-14 and 2026-12-15 drills),
   `OFFSITE_AGE_RECIPIENTS_FILE=/etc/rpg-mmo/offsite-recipients.txt`,
   `AWS_DEFAULT_REGION`, `OFFSITE_PRUNE_MODE=lifecycle` and `OFFSITE_RETENTION_DAYS=35`
   (copied from the host's own offsite config: the instance role cannot delete, so the
   script-mode default would try deletes the bucket lifecycle already does), and
   `TENANT_SECRETS_RECIPIENTS_FILE` (TENANTS.md: "Set the same variables in
   `/etc/rpg-mmo/tenant-backup.env` for the backup timer"). `OFFSITE_AGE_RECIPIENTS` is
   left out on purpose: the example template leaves it empty and `offsite-backup.sh`
   accepts the file alone; an empty assignment is not written. **No** `RPG_DEPLOY_DIR`.
   Public-only proof: every recipient line starts `age1` (or is an ssh public key);
   a count of age private-key lines on the env file, the recipients file and `/etc/rpg-mmo/*`
   is 0; counts only are recorded.
4. **Drop-ins** exactly as step 5.1: `/etc/systemd/system/rpg-tenant-backup.service.d/override.conf`
   and `/etc/systemd/system/rpg-notify-failure@.service.d/override.conf`, each
   `[Service]` + `Environment="RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy"`
   (the file `systemctl edit` writes, created non-interactively). `daemon-reload`, then:
   - `systemctl show rpg-tenant-backup.service -p Environment -p EnvironmentFiles -p DropInPaths`
     expected `Environment=RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy`,
     `EnvironmentFiles=/etc/rpg-mmo/tenant-backup.env (ignore_errors=no)`,
     `DropInPaths=/etc/systemd/system/rpg-tenant-backup.service.d/override.conf`.
   - `systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p Environment -p DropInPaths`
     expected `Environment=RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy ALERTMANAGER_URL=http://<loopback>:9093`,
     `DropInPaths=/etc/systemd/system/rpg-notify-failure@.service.d/override.conf`.
   Stop if a path is wrong. Then the dry run `bash tenant/backup-tenants.sh --tenant bklaunch`
   in a root child shell with the env file exported. Expected one line
   `DRY RUN: tenant bklaunch containers rpgt-bklaunch-{postgres,postgres-game,redis}; dumps /var/backups/rpg-mmo-tenants/bklaunch; offsite <offsite>/rpg-mmo/test-cloud/tenants/bklaunch`.
5. **Timer.** `systemctl enable --now rpg-tenant-backup.timer` (the service is **not**
   started on demand). Expected `list-timers` next run `Wed 2026-12-23 04:45-04:55 UTC`
   (`OnCalendar=*-*-* 04:45:00`, `RandomizedDelaySec=10m`); `LastTriggerUSec` empty
   (`n/a`); `Persistent=true` does not fire on first enable because no stamp exists.
6. **Close.** `after.json`: same 29 container ids/start times/restart counts as
   `before.json`, plus only `rpgt-bklaunch-*`. Burn-in collector: last/next trigger and
   newest sample show no missed hour. Release the hold (clear line read back).
7. **Scheduled run** (filled by the next subtask, section 3). Expected for the first
   scheduled set: unit `Result=success`, `ExecMainStatus=0`; journal
   `[tenant-backup] tenant bklaunch: success (offsite)` and a run manifest path; the run
   manifest row `bklaunch offsite success <set-id> meta/...,gamestate/...,redis/...`;
   off-host under `<offsite>/rpg-mmo/test-cloud/tenants/bklaunch/<set-id>/`: 3 age
   ciphertexts (`meta-*.dump.age`, `gamestate-*.dump.age`, `redis-*.rdb.age`) +
   `manifest.txt`, plus `secrets/bklaunch.env.age` and `secrets/tls.key.age` (copied
   ciphertext, not re-encrypted). Burn-in records the unit as succeeded.

### 1.3 Safety and cleanup

- No CD, studio, control-plane or manual-stack container is touched. No security-group
  rule is added, changed or revoked (the task lead owns the temporary SSH rule).
- No private offsite identity is created, copied or read on the host. The new
  tenant-secrets identity is the host's runtime key (a different key, required on the
  host by design); it is never printed, copied off host or put in this record.
- Throwaway tenant `bklaunch`: synthetic, stays registered and running for the
  scheduled run and Part B; Part B deprovisions and purges it.
- Rollback for step 5.1 (only on failure before the timer is accepted):
  `systemctl disable --now rpg-tenant-backup.timer`, remove the two drop-ins, the three
  units and `tenant-backup.env`, `daemon-reload`.
- Temporary files: the copied `hold.py` and an evidence helper in a drill directory
  under `/home/ubuntu`; removed at close except what the scheduled-run observation needs
  (listed in section 2).

## 2. Results

All times are UTC on 2026-12-22. Evidence is in
[2026-12-23-tenant-backup-launch-host/](2026-12-23-tenant-backup-launch-host/). The step
scripts there are the ones that ran, with two edits made afterwards so the
evidence passes the record's redaction grep: `containers.sh` now truncates
container and image ids to 12 hex digits (`before.json` and `after.json` were
truncated the same way after capture), and the age private-key marker in
`step2-tenant.sh` and `step3-units.sh` is assembled from two halves. One value in
`step3.log` is redacted to `<loopback>` (the unit's shipped Alertmanager URL).

### 2.1 Timeline

| Time (UTC) | Step | Result |
|---|---|---|
| 17:13:16.314 | Hold, first attempt | **Refused, untouched.** `/var/lib/rpg-deploy-control/deploy-hold` held `owner=cohost-load`, `task=q2-cohost-load`, `expires=2026-12-22T17:32:49Z`, `note=registered session 2`; legacy path absent; 40 containers (running and exited). Reported to the run lead. [hold-refused.log](2026-12-23-tenant-backup-launch-host/hold-refused.log) |
| 17:13:57, 17:15:29 | Read-only poll | Hold still present at 17:13:57; **absent at 17:15:29** (cleared by its owner) |
| 17:15:55 | Re-check | Last five `develop` `cd.yml` runs `completed/success`; 29 containers running |
| **17:16:06.849** | Hold set | `owner=backup-launch-host`, `task=s8-k3-eng-gaps/backup-launch-host`, `expires=2026-12-22T18:46:06Z`, `note=ctx_f9c90d33e85f`; `gha-runner:ubuntu` 0640; read back equal. Both paths were absent just before. [hold-set.json](2026-12-23-tenant-backup-launch-host/hold-set.json), [hold-set.log](2026-12-23-tenant-backup-launch-host/hold-set.log) |
| 17:16:06 | Baseline (same command as the hold) | `before.json`: 32 containers (running and exited) |
| 17:16:39.509 | Tenant-secrets identity | Created `/root/.config/rpg-mmo/tenant-secrets/identity`: directory `root:root 700`, file `root:root 600`, regular file, one private-key line; never printed |
| 17:16:39.521-17:16:41.057 | `tenant.sh provision bklaunch --apply`, attempt 1 | **Exit 1, nothing written** (`tenant/state/` stayed empty): `tenant: TENANT_RUNTIME_DIR contains a path not owned by the effective user: /dev/shm/rpg-mmo-tenants`. That directory was empty, `ubuntu:ubuntu 0700`, created 17:14 during the other task's hold. Not touched. [provision-attempt1.log](2026-12-23-tenant-backup-launch-host/provision-attempt1.log) |
| 17:19:26.859-17:19:29.700 | Provision, attempt 2, with `TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants-root` (run lead decision, section 2.3) | Exit 0. Slot 0, ports 20000-20017, starter tier, TLS on, sealed `require`, isolation preflight OK. [provision.log](2026-12-23-tenant-backup-launch-host/provision.log) |
| 17:19:29.701-17:19:41.389 | `tenant.sh start bklaunch --apply` | Exit 0, `APPLIED: started rpg-t-bklaunch`; local images, nothing built or pulled; watch target file written. [start.log](2026-12-23-tenant-backup-launch-host/start.log) |
| 17:20:01.391 | `status`, `list` | `postgres`, `postgres-game`, `redis`, `nakama` running **healthy**; `gateway`, `gameserver-dotnet` running (no health check); `postgres-game-roles` exited with code 0. Game server `/status` `ok:true`. `list`: one row `bklaunch rpg-t-bklaunch 20000-20017 ... starter`. Secret scan of the four logs against the decrypted store: **0** value matches. [status.log](2026-12-23-tenant-backup-launch-host/status.log), [step2.log](2026-12-23-tenant-backup-launch-host/step2.log) |
| 17:20:54.803 | Units | The three units installed, each byte-identical to the checkout; `systemd-analyze verify` printed nothing |
| 17:20:55 | Environment file | `/etc/rpg-mmo/tenant-backup.env` `root:root 600`; keys `TENANT_OFFSITE_S3_BASE OFFSITE_AGE_RECIPIENTS_FILE AWS_DEFAULT_REGION OFFSITE_PRUNE_MODE OFFSITE_RETENTION_DAYS TENANT_SECRETS_RECIPIENTS_FILE`; 0 empty assignments; 0 `RPG_DEPLOY_DIR` lines; base shape `s3://<bucket>/<prefix>/tenants` matched (1) |
| 17:20:55 | Public-only proof | Recipients file: 1 recipient line, 1 starting `age1`, 0 ssh keys; age private-key lines: env file 0, recipients file 0, all of `/etc/rpg-mmo` 0 |
| 17:20:55.609 | Drop-ins, `daemon-reload` | Section 2.2. [step3.log](2026-12-23-tenant-backup-launch-host/step3.log) |
| 17:21:07.776 | Dry run with the env file exported | Exit 0, line in section 2.2. A transient unit with the same `EnvironmentFile` saw `HOME` unset, so the service resolves the identity at `/root/.config/rpg-mmo/tenant-secrets/identity` (`root:root 600`, regular file). [step4.log](2026-12-23-tenant-backup-launch-host/step4.log) |
| **17:21:45.925** | `systemctl enable --now rpg-tenant-backup.timer` | Exit 0; symlink in `timers.target.wants`. The service was **not** started: `ActiveState=inactive`, `ExecMainStartTimestamp` empty. [step5.log](2026-12-23-tenant-backup-launch-host/step5.log) |
| 17:22:04.326 | After | `after.json`: 39 = 32 + 7 new, all `bklaunch` (6 running + the exited role job); **0** existing containers gone or changed in status, start time, restart count or image. Burn-in collector `Result=success`, last trigger 17:07:40, next 18:07:46; newest samples 15:07:31, 16:07:51, 17:07:41 (hourly, no gap). Disk 6.6G free (87%), 5305 MiB memory available. [close.log](2026-12-23-tenant-backup-launch-host/close.log) |
| **17:22:18.262** | Hold cleared | Own hold cleared, both paths absent afterwards. [hold-clear.json](2026-12-23-tenant-backup-launch-host/hold-clear.json) |
| 17:22:34 | VM temp files | Drill directory under `/home/ubuntu` removed (scripts, copied `hold.py`, logs, JSON). Nothing drill-only stays on the VM |
| 17:24:03 | Read-only checks | Both tenant ciphertexts (`secrets/bklaunch.env.age`, `tls/bklaunch/tls.key.age`) carry **2** recipient stanzas (`mlkem768x25519` each: the host identity and the offsite recovery recipient). Root, with only the env file and a minimal `PATH`, listed the tenant off-host base through the instance role: exit 0 (upload not exercised) |

### 2.2 Effective unit configuration

```text
$ systemctl show rpg-tenant-backup.service -p Environment -p EnvironmentFiles -p DropInPaths
Environment=RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy
EnvironmentFiles=/etc/rpg-mmo/tenant-backup.env (ignore_errors=no)
DropInPaths=/etc/systemd/system/rpg-tenant-backup.service.d/override.conf

$ systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p Environment -p DropInPaths
Environment=RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy ALERTMANAGER_URL=http://<loopback>:9093
DropInPaths=/etc/systemd/system/rpg-notify-failure@.service.d/override.conf
```

Both drop-ins hold exactly:

```ini
[Service]
Environment="RPG_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server/backend/deploy"
```

The deploy directory equals `pwd -P` of the VM checkout's `backend/deploy`. All three
values match the expected values of section 1.2 step 4.

```text
[tenant-backup] DRY RUN: tenant bklaunch containers rpgt-bklaunch-{postgres,postgres-game,redis}; dumps /var/backups/rpg-mmo-tenants/bklaunch; offsite <offsite>/rpg-mmo/test-cloud/tenants/bklaunch
```

```text
$ systemctl list-timers rpg-tenant-backup.timer --no-pager
NEXT                        LEFT LAST PASSED UNIT                    ACTIVATES
Wed 2026-12-23 04:52:23 UTC  11h -         - rpg-tenant-backup.timer rpg-tenant-backup.service

$ systemctl show rpg-tenant-backup.timer -p NextElapseUSecRealtime -p LastTriggerUSec -p UnitFileState -p ActiveState
NextElapseUSecRealtime=Wed 2026-12-23 04:52:23 UTC
LastTriggerUSec=
ActiveState=active
UnitFileState=enabled
```

The next run, **2026-12-23 04:52:23 UTC**, is inside the expected 04:45-04:55 window.
`LastTriggerUSec` is empty as expected. `enable --now` created the persistent stamp
file in `/var/lib/systemd/timers/` without running the service.

### 2.3 Deviations from the plan and step 5.1

1. **Waited for another task's hold** (17:13:16 to 17:15:29); the hold was not read
   as stale, cleared or claimed.
2. **`TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants-root`** for every `bklaunch` verb.
   The default `/dev/shm/rpg-mmo-tenants` is owned by `ubuntu` and may belong to
   another task; the run lead chose to leave it alone. `tenant/state/` on this
   checkout is root-only, so `bklaunch` runs as root. **A later session must export
   the same value** in the root shell for `start`, `status`, `stop`, `deploy`,
   `rotate` and `restore-tenant.sh` (the restore path reads the runtime TLS
   directory). The backup timer does not need it: `backup-tenants.sh` decrypts only
   `REDIS_PASSWORD` in memory and never touches the runtime root.
3. **Step 5.1 `sudo install -d -m 0750 /etc/rpg-mmo` not run.** The directory exists
   (0755) and holds `offsite.env` and `offsite-recipients.txt`, which the `ubuntu`-run
   `rpg-offsite-backup.service` reads. A tmpfs test on the VM showed `install -d -m 0750`
   **changes the mode of an existing directory** (0755 to 0750). On this host it would
   remove `ubuntu`'s traverse permission on `root:root /etc/rpg-mmo`, so the offsite job
   could no longer read its recipients file. Reported to the run lead as a step 5.1
   wording fix.
4. **Env file keys beyond the two named in step 5.1:** `OFFSITE_PRUNE_MODE=lifecycle`
   and `OFFSITE_RETENTION_DAYS=35` (the host offsite job's values: the instance role
   cannot delete, and the script default is `script` mode), `AWS_DEFAULT_REGION`, and
   `TENANT_SECRETS_RECIPIENTS_FILE` (TENANTS.md "Set the same variables in
   `/etc/rpg-mmo/tenant-backup.env` for the backup timer"). `OFFSITE_AGE_RECIPIENTS`
   is not set: `OFFSITE_AGE_RECIPIENTS_FILE` names the same public recipient, and an
   empty assignment is not written.
5. **Tenant-secrets identity created** (not in step 5.1): the host had none, and
   `provision --apply` and every backup need one. It is the host's runtime key, a
   different key from the offsite backup identity, as TENANTS.md specifies.
6. **Drop-ins written as files**, with the content `systemctl edit` saves, because the
   session is non-interactive.

### 2.4 What stays on the VM

- `rpg-tenant-backup.timer` enabled and active; the three units, both drop-ins and
  `/etc/rpg-mmo/tenant-backup.env`.
- Tenant `bklaunch` registered and running (compose project `rpg-t-bklaunch`, slot 0,
  ports 20000-20017, no public endpoint, no firewall rule), its state under
  `tenant/state/`, its runtime root `/dev/shm/rpg-mmo-tenants-root`, its watch file.
  Part B seeds it and later deprovisions and purges it.
- The host tenant-secrets identity `/root/.config/rpg-mmo/tenant-secrets/identity`. It
  stays after Part B: the launch host needs it for any future tenant.
- No drill-only file. The scheduled-run observation needs only the journal, the run
  manifest under `/var/backups/rpg-mmo-tenants/runs/` and the off-host listing.

SSH access (task lead): one temporary security-group ingress rule (TCP 22, operator `/32`)
was added at 2026-12-22T17:01:52Z and revoked at 17:28:09Z, after this install. It is
re-added only for the scheduled-run observation and for Part B. The rule id and the
address are not recorded.

### 2.5 Acceptance (Part A install)

| Criterion | Result |
|---|---|
| At least one registered tenant for the scheduled run | **Met**: `bklaunch`, healthy at 17:20:01 |
| Timer enabled with verified drop-ins | **Met**: section 2.2; `UnitFileState=enabled`, `ActiveState=active` |
| One recorded scheduled run | **Met**: 2026-12-23 04:52:32-04:52:48, `Result=success`, set `20261223T045235Z` (section 3) |
| Hold released, other stacks untouched | **Met**: cleared 17:22:18; 0 existing containers changed; burn-in sampling continuous |

## 3. Scheduled run

Observed read-only on 2026-12-23 after the 04:45-04:55 UTC window. The service was
not started by hand. Evidence:
[observe.log](2026-12-23-tenant-backup-launch-host/observe.log) (the script
[observe.sh](2026-12-23-tenant-backup-launch-host/observe.sh) that produced it; the
host name and one log-file nanosecond stamp were redacted after capture),
[observe-extra.log](2026-12-23-tenant-backup-launch-host/observe-extra.log),
[hold-observe-set.log](2026-12-23-tenant-backup-launch-host/hold-observe-set.log),
[hold-observe-clear.log](2026-12-23-tenant-backup-launch-host/hold-observe-clear.log).
The hold helper is [hold-observe.py](2026-12-23-tenant-backup-launch-host/hold-observe.py):
the `hold.py` of section 2 with only `NOTE` changed to this dispatch.

### 3.1 Timeline

| Time (UTC) | Step | Result |
|---|---|---|
| 04:52:32.601 | Timer fires | `systemd[1]: Starting rpg-tenant-backup.service`; `LastTriggerUSec=Wed 2026-12-23 04:52:32 UTC` |
| 04:52:48.340 | Service ends | `Deactivated successfully`, `Finished rpg-tenant-backup.service`; 10.807 s CPU |
| 05:44:48 | Read-only pre-check | Both hold paths absent; last three `develop` `cd.yml` runs `completed/success` (newest created 01:22:10Z) |
| **05:48:15.946** | Hold set | `owner=backup-launch-host`, `task=s8-k3-eng-gaps/backup-launch-host`, `expires=2026-12-23T07:18:15Z`, `note=ctx_de7e00b30a39`; `gha-runner:ubuntu 640`; read back equal. Both paths absent just before |
| 05:48:52-05:48:55 | Observation | `observe.sh` (section 3.2); `observe-extra.log` at 05:49-05:50 |
| **05:51:29.779** | Hold cleared | Own hold cleared; both paths absent afterwards. VM drill directory removed (`drill_dir_removed`) |

Hold window for the R8 addendum: **2026-12-23T05:48:15.946Z to 05:51:29.779Z**
(3 min 14 s), read-only.

### 3.2 Evidence

```text
$ systemctl show rpg-tenant-backup.timer -p LastTriggerUSec -p NextElapseUSecRealtime -p UnitFileState -p ActiveState
NextElapseUSecRealtime=Thu 2026-12-24 04:51:41 UTC
LastTriggerUSec=Wed 2026-12-23 04:52:32 UTC
ActiveState=active
UnitFileState=enabled

$ systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus -p ExecMainStartTimestamp -p ExecMainExitTimestamp -p NRestarts
Result=success
NRestarts=0
ExecMainStartTimestamp=Wed 2026-12-23 04:52:32 UTC
ExecMainExitTimestamp=Wed 2026-12-23 04:52:48 UTC
ExecMainStatus=0

$ sudo journalctl -u rpg-tenant-backup.service --since '2026-12-23 04:40' --no-pager   (redacted)
04:52:32.601918 systemd[1]: Starting rpg-tenant-backup.service - Encrypted off-host backups for every registered RPG tenant...
04:52:48.266666 bash[1216002]: [tenant-backup] tenant bklaunch: success (offsite); log: /var/backups/rpg-mmo-tenants/bklaunch/logs/20261223T045232<ns>Z-PwAaYj.log
04:52:48.334697 bash[1216002]: [tenant-backup] run manifest: /var/backups/rpg-mmo-tenants/runs/20261223T045232Z-1Y1751.tsv
04:52:48.339864 systemd[1]: rpg-tenant-backup.service: Deactivated successfully.
04:52:48.340118 systemd[1]: Finished rpg-tenant-backup.service - Encrypted off-host backups for every registered RPG tenant.
04:52:48.340413 systemd[1]: rpg-tenant-backup.service: Consumed 10.807s CPU time.
```

**Timer-triggered, not on demand.** The timer's `LastTriggerUSec` (04:52:32) equals the
service's `ExecMainStartTimestamp` (04:52:32). systemd 255 logs no `Triggering` line at
the default log level, so that match is the proof, backed by two counts for
04:40-05:00: journal lines from `systemctl` **0** (`-- No entries --`), and `sudo`
journal lines naming `rpg-tenant-backup` **0** (of 11 `sudo` commands on the host in
that window, none touched the unit). The fire time is 9 s after the 04:52:23 that
`list-timers` showed at install: inside the 04:45-04:55 window, within the timer's
default `AccuracySec=1min`.

`rpg-notify-failure@rpg-tenant-backup.service.service`: `ActiveState=inactive`,
`ExecMainStartTimestamp` empty: no failure notification was started.

**Run manifest.** Two files exist under `/var/backups/rpg-mmo-tenants/runs/`:
`20261223T030646Z-0tSI5O.tsv` (Part B's on-demand by-hand backup at 03:06Z, set
`20261223T030746Z`, **not** this run) and the scheduled run's
`20261223T045232Z-1Y1751.tsv`, the one the journal names. Every row of the scheduled
run's manifest (columns 1-4; 1 row besides the header):

```text
tenant    step     result   offsite_set_id
bklaunch  offsite  success  20261223T045235Z
```

**Off-host set** `<offsite>/rpg-mmo/test-cloud/tenants/bklaunch/20261223T045235Z/`,
listed on the VM with its instance role (`aws s3 ls --recursive`, exit 0), names
redacted to their prefix:

| Bytes | Object |
|---|---|
| 49515 | `meta-<redacted>.dump.age` |
| 17176 | `gamestate-<redacted>.dump.age` |
| 2374 | `redis-<redacted>.rdb.age` |
| 603 | `manifest.txt` |
| 4670 | `secrets/bklaunch.env.age` |
| 4920 | `secrets/tls.key.age` |

Object count **6**: **4** at the top level (3 age ciphertexts + `manifest.txt`, as
expected) plus the 2 tenant-secret ciphertexts under `secrets/`, as expected.
`manifest.txt` has **9** lines: 6 header lines (`format=1`, `set_id=20261223T045235Z`,
`created_utc=2026-12-23T04:52:35Z`, `git_sha=unknown`, host redacted) and 3 `file=`
lines whose `bytes=` (49515, 17176, 2374) equal the listed sizes, each with a
`sha256`. The off-host write ran as root through the instance role: the first root
upload of this unit succeeded.

**Burn-in.** Newest sample 05:08:03Z lists `rpg-tenant-backup.service` with
`result=success`, `exec_main_status=0`, `last_exit_ts=2026-12-23T04:52:48Z`; collector
`Result=success`, last trigger 05:08:02, next 06:07:47.

**Read-only extras.**

| Check | Expected | Found |
|---|---|---|
| `stat -c '%a %U:%G' /etc/rpg-mmo` | `755 root:root`, unchanged by Part A | `755 root:root` |
| `systemctl show rpg-offsite-backup.service -p Result -p ExecMainStatus -p ExecMainExitTimestamp` | success after Part A | `Result=success`, `ExecMainStatus=0`, `ExecMainExitTimestamp=Wed 2026-12-23 03:18:55 UTC` |
| `tenant.sh list` | `bklaunch` registered | One row, `bklaunch rpg-t-bklaunch 20000-20017 ... starter` |
| Root disk | - | 48G, 4.4G free (91% used) at 05:48Z |

### 3.3 Acceptance (scheduled run)

| Expected (section 1.2 step 7) | Found |
|---|---|
| `Result=success`, `ExecMainStatus=0`, start 04:45-04:55 | Met: 04:52:32 start, 04:52:48 exit |
| Journal `tenant bklaunch: success (offsite)` and a run manifest path | Met |
| Manifest row `bklaunch offsite success <set-id>` | Met: set `20261223T045235Z` |
| 3 ciphertexts + `manifest.txt`, plus `secrets/bklaunch.env.age`, `secrets/tls.key.age` | Met: 6 objects, 4 top level |
| No failure notification | Met |
| Burn-in records the unit as succeeded | Met |
| Timer still enabled, next run on 2026-12-24 | Met: `UnitFileState=enabled`, next `Thu 2026-12-24 04:51:41 UTC` |

## 4. Residual risk

- **K1 condition 4 is open.** `offsite-recipients.txt` holds exactly one public
  recipient. A second recipient, and a second copy of the identity held by a different
  person, were not confirmed by this task. Until then one lost key loses every set.
- **Tenant-secrets identity on the same root disk.** It sits at the default path on
  the disk it protects (TENANTS.md threat table: disk theft opens the store). Its
  only other way in is the offsite recovery recipient (2 stanzas confirmed), so a
  host loss is recoverable only with the offline offsite identity. Moving it to
  tmpfs would make a reboot stop backups until an operator reloads it.
- **Restore of the scheduled set not exercised.** The first root upload succeeded
  (section 3); the set `20261223T045235Z` itself was not downloaded or decrypted. Part B
  restored its own on-demand set, which the same script wrote with the same recipients
  plus a drill key.
- **Reboot.** After a reboot the tenant runtime root in tmpfs is empty and `bklaunch`
  does not restart by itself; a backup then fails at the dump step and pages. The
  operator must run `tenant.sh start bklaunch --apply` with the
  `TENANT_RUNTIME_DIR` above.
- **No cross-store consistency.** Meta, game-state and Redis are dumped one after
  another (step 5.2 "What the set is not").
- **Disk headroom.** 4.4G free (91%) at 2026-12-23 05:48Z (6.6G, 87% at install) on a 48G root shared by local dumps, Docker and
  the burn-in. The scheduled `bklaunch` set is 79,258 bytes of ciphertext (6 objects).
  A realistic-size restore does not fit this host with a 1 GB margin: see the
  [2026-12-24 restore record](2026-12-24-tenant-restore-realistic.md), residual risk.
- **Shared runtime root.** `/dev/shm/rpg-mmo-tenants` belongs to another user. A
  second tenant tool on this host that assumes the default will meet the same
  refusal.
