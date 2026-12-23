# Tenant restore at a realistic size on the launch host

This record covers Part B of task `s8-k3-eng-gaps/backup-launch-host`: seed the
throwaway tenant `bklaunch` on the launch host (the cloud test VM of
[RUNBOOK-CLOUD-VM.md](../RUNBOOK-CLOUD-VM.md)) with synthetic data of a realistic size,
back it up, restore the set into a second throwaway tenant on the same VM with the
unchanged `tenant/restore-tenant.sh`, and run the sealed smoke test against the
restored tenant. Part A (the backup timer) is
[2026-12-23-tenant-backup-launch-host.md](2026-12-23-tenant-backup-launch-host.md).

The file name keeps the planned date. The plan waited for the end of the R8 burn-in
(2026-12-24T02:33Z); the run lead lifted that wait on 2026-12-23 (owner decision, R8
passed), so the run is on **2026-12-23 UTC**.

The record and its evidence directory hold no IP address, host name, bucket name,
account id or secret value. The off-host base is written as `<offsite>`.

## 1. Plan (written before any seeding)

### 1.1 State found (read only, 2026-12-23 02:41 UTC)

| Item | Found |
|---|---|
| VM deploy checkout | `/home/ubuntu/rpg-mmo-server`, `HEAD` `fe029dd4` (CD moved it after Part A) |
| Disk | Root 48G, **4.1G free (92% used)**. `/tmp` is on the root disk. `/dev/shm` tmpfs 3.8G. Docker: images 11.55 GB, volumes 2.90 GB, build cache 3.57 GB (none of it this task's; not pruned) |
| Memory | 4781 MiB available |
| Disk hygiene | `rpg-disk-hygiene.timer` last 2026-12-22 20:36:07Z, next 2026-12-23 20:37:33Z: it does not run inside this window |
| Deploy hold | Directory empty (no hold file) |
| Tenant backup timer | Enabled; next run **2026-12-23 04:52:23Z**; never run (`LAST -`). `/var/backups/rpg-mmo-tenants/` does not exist yet |
| Tenants | `bklaunch` only (slot 0, ports 20000-20017, starter, TLS, `GAMESERVER_SEALED=require`); six services up 9 hours, data services healthy |
| `bklaunch` data | gamestate database 7868 kB, `player_states` 0, `character_state` 0; meta database 8780 kB, `users` 1 (the system user), `storage` 0. `max_wal_size` 1GB, `shared_buffers` 128MB |
| Tools | `go` 1.26.0, `age`, `age-keygen`, `aws` on the VM |

### 1.2 Target size and its basis

**The `>= 1.25 GB` plaintext target does not fit; the target is reduced to about
400 MB of plaintext dumps (32 times the 12.5 MB of 2026-12-15).** The lead
pre-authorised this reduction (at least 1 GB free at every peak).

Disk peaks, with `P` = plaintext set size (custom-format, compressed `pg_dump` output
plus the RDB), `D` = on-disk size of the seeded databases (tables, TOAST, indexes),
`W` = WAL:

| Phase | What is on disk at the same time | Estimate |
|---|---|---|
| Seed | source `D` + `W` (chunked inserts with a `CHECKPOINT` after each chunk) | `D` + 0.3 GB |
| Backup | source `D` + `W` + local dumps `P` (`backup.sh` keeps them) + staged ciphertexts `P` (`offsite-backup.sh` stages every `.age` in `mktemp -d` on `/tmp` before upload) | `D` + 2`P` + 0.3 GB |
| Restore | the restore tenant's copy `D` + its WAL (up to `max_wal_size` 1 GB during `pg_restore`) + work directory (downloaded ciphertexts `P` + plaintext `P`) | `D` + 2`P` + 1.0 GB |

Before the restore, the seeded rows are removed from `bklaunch` (`DELETE` plus
`VACUUM FULL` returns the space) and the drill's local dumps are deleted, so the source
copy and the restore copy are never on disk together. The source counts and checksums
are taken before that removal and compared with the restored ones.

`D` is about 2.5 `P` for this mix (text keys and JSON compress about 2-3 times in
`pg_dump -Fc`; indexes are not in the dump). With 4.1 GB free and a 1 GB margin,
3.1 GB is usable: restore peak `2.5P + 2P + 1.0 <= 3.1` gives `P <= 0.47 GB`. **Target
`P` = 0.40 GB**, about 1.0 GB of database on disk.

Composition (synthetic, every id derived from `md5('bkl-...')`, no customer data). The
basis is the largest offered plan's player figure: 50 concurrent players per stack
(Standard and Plus, [TIER-SIZING.md](../../../docs/TIER-SIZING.md) section 4). The
repository has no registered-accounts-per-CCU number, so the account count is set by
the size target, and the per-account shape follows the game-state schema
(`GameServer/Persistence/Migrations/001`-`004`) with retained history:

| Store | Per account | Note |
|---|---|---|
| `nakama.users` | 1 | unique username, create and update time |
| `nakama.storage` | 6 objects (`profile`, `inventory`, `quests`, `settings`, `achievements`, `mail`), JSON 300-800 B | collection `player` |
| `gamestate.player_states` | 1 | |
| `gamestate.character_state` | 2 characters | level, xp, position |
| `gamestate.character_items` | 24 per character (20 bag, 4 equipped) | FK to `character_state`, unique equipped slot |
| `gamestate.character_currencies` | 3 per character | `gold`, `gems`, `experience` |
| `gamestate.item_grants` | 60 per character | grant/consume history |
| `gamestate.character_changesets` | 30 per character | `entries` and `result` JSON |
| `gamestate.economy_ops` | 10 per character, state `done` | `changeset` JSON |
| Redis | not seeded | a tenant's Redis holds only the server registry and event streams; the restore still covers it |

A calibration chunk of 500 accounts measures plaintext bytes per account (a
`pg_dump -Fc` of each database to a byte count, nothing kept) and `D` per account. The
account count `N` for 0.40 GB is written in section 2 **before** the full seed. The
expected order is 10,000-15,000 accounts, that is 200-300 registered accounts per
concurrent player of the largest plan, which is a plausible year of retained accounts
for a small game. Stop rule: seeding stops early if root free space falls below
2.2 GB; the record then states the size actually reached.

**Calibration result and final target (written 2026-12-23 02:49Z, before the full
seed).** The 500-account chunk (accounts 1-500, 02:48:04.9-02:48:11.9Z,
[calibrate.log](2026-12-24-tenant-restore-realistic/calibrate.log)) measured
`pg_dump -Fc` output of 7,706,210 bytes (meta 686,324 + gamestate 7,019,886), that is
**15.4 KB of plaintext per account**, and database growth of 52.7 MB (meta 3.8 +
gamestate 48.9), **105 KB on disk per account**. So `D` is about **6.8 `P`**, not the
2.5 assumed above: text uuid keys compress about 7 times in the dump and the indexes
are not dumped. The restore peak becomes `6.8P + 2P + 1.0 GB WAL <= 3.2 GB` (4.2 GB
free at 02:48Z less the 1 GB margin), so `P <= 0.25 GB`. **Final target: N = 14,000
accounts, about 216 MB of plaintext dumps (17 times the 12.5 MB of 2026-12-15) and
about 1.5 GB of database on disk.** That is 280 registered accounts per concurrent
player of the largest plan, inside the 200-300 expected above. Expected peaks: backup
about 2.1 GB used (2.1 GB free), restore about 2.9 GB used (1.3 GB free). The
`>= 1.25 GB` plaintext set would need about 11 GB free on this host; it is a disk
limit of the launch host, not of the scripts. Expected RTO is revised to 3-8 min
(about 1.5 GB of `pg_restore`); RPO stays 1-4 min.

### 1.3 Expected values

| Quantity | Expected | Why |
|---|---|---|
| Plaintext set | 0.35-0.45 GB | Section 1.2 |
| Ciphertext set | plaintext + under 0.1% | age framing (2026-12-15: +0.07%) |
| RPO (last write to set id) | 1-4 min | The backup starts right after the last write and the checks; the set id is stamped after both `pg_dump`s finish (about 1-2 min for 1 GB). It measures the backup path, not the schedule; with the daily timer the worst case stays about 24 h plus run time |
| RTO (start of `restore-tenant.sh --apply` to `SMOKE=PASS`) | 4-10 min | Download and verify 0.4 GB in-region, decrypt, `pg_restore` of about 1 GB with index builds (most of it), roles, writer restart, counts and checksums, then smoke (about 40 s, including the 30 s disconnect hold) |
| Counts and md5 per table | equal to the source for all 9 tables | Restore replaces the stores of an empty tenant |
| Empty-tenant guard | passes on the fresh restore tenant | 2026-12-15 |
| Off-host objects | set: `manifest.txt` + 3 `.age`; `secrets/` copies of the tenant ciphertexts | `backup-tenants.sh` |
| Recipients of the drill backup | 2 (host recipient file + the drill key) | `offsite-backup.sh` adds `OFFSITE_AGE_RECIPIENTS` to `OFFSITE_AGE_RECIPIENTS_FILE` |

Pass criteria: `SMOKE=PASS` with `-sealed -encoding proto` against the restored tenant,
counts and checksums equal, RPO and RTO measured, cleanup complete, timer still enabled.

### 1.4 Procedure

Every VM step runs over SSH from the VM checkout's `backend/deploy` in a root child
shell with `TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants-root` (Part A, section 2.3).
Each gated step (db-backup-restore, shared-infra; owner blanket approval for this task
on the test VM) is announced to the task lead in one line before it runs.

1. **Hold.** Both hold paths absent, last `cd.yml` runs completed; set the hold with
   the drill copy of `hold.py` (owner `backup-launch-host`, note `ctx_296a4ea2c348`,
   expiry 110 minutes); container inventory `before.json`; `df`.
2. **Calibrate and seed** `bklaunch` with [seed.sh](2026-12-24-tenant-restore-realistic/seed.sh)
   (calibration, then the full count in chunks of 500 accounts, `CHECKPOINT` after
   each chunk, the stop rule). Record the last-write time, then counts and md5 per table
   with [checks.sh](2026-12-24-tenant-restore-realistic/checks.sh)
   (`md5(string_agg(md5(t::text), '' ORDER BY <key>))`: a per-row digest keeps the
   aggregate far below the 1 GB text limit), database sizes and `df`.
3. **Drill key.** `umask 077`; `/dev/shm/rrdrill` 0700; `age-keygen -pq -o
   /dev/shm/rrdrill/identity` (file 0600, the private key is never printed); only the
   public key's first 12 characters are recorded.
4. **Backup**, dry run then `--apply`, for `bklaunch` only:
   `set -a; . /etc/rpg-mmo/tenant-backup.env; set +a; export OFFSITE_AGE_RECIPIENTS=<drill public key> TENANT_BACKUP_NOTIFY_CMD=true; RPG_DEPLOY_DIR=<deploy dir> bash tenant/backup-tenants.sh [--apply] --tenant bklaunch`.
   The notifier is replaced so the drill sends nothing to Alertmanager, as on
   2026-12-15. Expected `recipients: 2 age key(s)`. Record the set id, plaintext and
   ciphertext sizes (from `manifest.txt`), the run TSV file name under
   `/var/backups/rpg-mmo-tenants/runs/` (so timer-observe can tell the scheduled run
   apart), `df` at the peak. `/etc/rpg-mmo/tenant-backup.env`, the recipients file and
   the units are not changed.
5. **Free the source.** Delete the drill's local dump files under
   `/var/backups/rpg-mmo-tenants/bklaunch/` (the run TSV and log stay); delete the
   seeded rows from `bklaunch` and `VACUUM FULL` the touched tables; `df`.
6. **Restore tenant.** `tenant.sh provision bkrestore --apply` (TLS default, sealed by
   default), `start --apply`, `status` until the data services are healthy.
7. **Copy the set** (drill-only step): `aws s3 cp --recursive <offsite>/rpg-mmo/test-cloud/tenants/bklaunch/<set>/ <offsite>/rpg-mmo/test-cloud/tenants/bkrestore/<set>/ --exclude 'secrets/*'`
   with the instance role. `restore-tenant.sh` derives the prefix from the tenant id and
   the manifest names no tenant, so the unchanged script restores the copy.
8. **Restore**: `restore-tenant.sh bkrestore --set <set> --identity /dev/shm/rrdrill/identity --dir <work dir on /home/ubuntu>`
   (dry run), then the same with `--apply` (**RTO start**). Right after
   `RESTORE_COMPLETE`: `shred -u` the identity, remove `/dev/shm/rrdrill`, shred and
   remove the work directory. Wait 5 s, check the registry TTLs, then `checks.sh` on
   `bkrestore`.
9. **Smoke**: the TENANTS.md snippet with `-sealed -encoding proto`, reading
   `JWT_SECRET`, `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and the app password from the
   tenant's decrypted secret store in memory (the snippet's `tenant_env_get` on the env
   file reads nothing since secrets moved to the store), **RTO stop** at `SMOKE=PASS`.
10. **Cleanup and close**: `bkrestore` stop, compose `down --volumes`, `deprovision
    --apply`, purge per TENANTS.md if a retired record remains; try to delete the
    copied prefix (the instance role is expected to lack delete; the bucket lifecycle
    then expires it); `after.json`, `df` back near 4.1G, timer still enabled with the
    same next run; clear the hold.

### 1.5 Safety

- No CD, studio, control-plane or manual-stack container is touched; no Docker image,
  volume or build cache that is not this drill's is pruned; no security-group rule is
  changed (the task lead owns the temporary SSH rule).
- The owner's offsite identity is not used or copied. The drill key lives only in
  `/dev/shm` with mode 0600 and is shredded right after the restore; the private part is
  never printed, logged or committed.
- `rpg-tenant-backup.timer` is not stopped, disabled or edited; the run ends before
  04:45Z if at all possible. `bklaunch` stays registered and running, with the seeded
  rows removed.
- Abort rule: if root free space falls below 1.0 GB at any point, stop the current
  step, remove the drill's dumps and work directory first, then the seeded rows.

## 2. Results

All times are UTC on 2026-12-23. Evidence is in
[2026-12-24-tenant-restore-realistic/](2026-12-24-tenant-restore-realistic/). The scripts
there are the ones that ran (`checks.sh` in its second version, section 2.7 item 3).
Logs were copied off the VM with the bucket, role ARN, account id and instance id
replaced by `<offsite>`, `<arn>`, `<account>` and `<instance>`.

### 2.1 Hold window (for the R8 addendum)

| Line | Time |
|---|---|
| **Hold set** (read back equal; both paths absent just before) | **2026-12-23T02:47:40.412Z** |
| **Hold cleared** (both paths absent afterwards) | **2026-12-23T03:23:57.311Z** |
| Duration | **36 min 17 s** |

`owner=backup-launch-host`, `task=s8-k3-eng-gaps/backup-launch-host`,
`note=ctx_296a4ea2c348`, `expires=2026-12-23T04:37:40Z`, `gha-runner:ubuntu 640`.
[hold-set.log](2026-12-24-tenant-restore-realistic/hold-set.log),
[hold-clear.log](2026-12-24-tenant-restore-realistic/hold-clear.log). The last five
`develop` `cd.yml` runs were `completed/success` before the set (newest created
01:22:10Z). The heavy I/O (seed, checks, backup, restore) ran from 02:48:04Z to
03:19:31Z inside the window.

### 2.2 Timeline

| Time | Step | Result |
|---|---|---|
| 02:47:40.197 | Pre-check | Both hold paths absent; 39 containers ([before.json](2026-12-24-tenant-restore-realistic/before.json)); root free 4,302,480 KiB |
| 02:47:40.412 | Hold set | Section 2.1 |
| 02:48:04.929-02:48:11.885 | Calibration seed, accounts 1-500 | Section 1.2 calibration result ([calibrate.log](2026-12-24-tenant-restore-realistic/calibrate.log)) |
| 02:48:11-02:48:15 | Calibration measure | meta dump 686,324 B, gamestate dump 7,019,886 B (to a byte count only, nothing kept) |
| 02:49 | Plan updated | Final target 14,000 accounts written in section 1.2 before the full seed |
| 02:49:2x-02:55:55.805 | Full seed, accounts 501-14,000 in 27 chunks of 500 | Exit 0, no stop-rule hit; free 2,486,512 KiB after the last chunk ([seed.log](2026-12-24-tenant-restore-realistic/seed.log)) |
| **02:55:55.815** | **Last write** | `LAST_WRITE` line of seed.log |
| 02:56:27-03:02:4x | Source checks, attempt 1 | **Cancelled** after 4 of 9 tables (an index-ordered aggregate read the heap at random; section 2.7 item 3). Its four rows equal attempt 2 ([checks-source-attempt1.log](2026-12-24-tenant-restore-realistic/checks-source-attempt1.log)) |
| 03:03:52.202-03:05:28.101 | Source checks, attempt 2 | 9 tables, section 2.5 ([checks-source.log](2026-12-24-tenant-restore-realistic/checks-source.log)); gamestate database 1,363,112,419 B, meta 104,042,979 B |
| 03:05:28-03:06:10 | Drill key | `/dev/shm/rrdrill` `root:root 700`, `identity` `root:root 600`, regular file, one private-key line, never printed; post-quantum public key, prefix `age1pq1vdrgw` |
| 03:06:10.077 | Backup dry run | Exit 0: `DRY RUN: tenant bklaunch containers rpgt-bklaunch-{postgres,postgres-game,redis}; dumps /var/backups/rpg-mmo-tenants/bklaunch; offsite <offsite>/rpg-mmo/test-cloud/tenants/bklaunch` ([backup-dryrun.log](2026-12-24-tenant-restore-realistic/backup-dryrun.log)) |
| 03:06:46.528-03:08:02.180 | `backup-tenants.sh --apply --tenant bklaunch` | Exit 0, `tenant bklaunch: success (offsite)`, **`recipients: 2 age key(s)`**, set **`20261223T030746Z`** complete ([backup-apply.log](2026-12-24-tenant-restore-realistic/backup-apply.log), [backup-detail.log](2026-12-24-tenant-restore-realistic/backup-detail.log)); min free 2,055,496 KiB |
| 03:09:37.708 | Free the source | The three drill dumps deleted (run TSV, log and `secrets/` ciphertext copies kept) |
| 03:09:37-03:09:42.466 | `seed.sh purge bklaunch` | `TRUNCATE` of the 7 game-state tables, `DELETE` + `VACUUM FULL` of the seeded Nakama rows; free 3,857,612 KiB ([purge.log](2026-12-24-tenant-restore-realistic/purge.log)) |
| 03:10:02.556-03:10:21.268 | `tenant.sh provision bkrestore --apply`, `start bkrestore --apply` | Exit 0 both. Slot 1, ports 20100-20117, starter, TLS on, sealed `require`, fresh secrets; local images, nothing built or pulled ([provision-bkrestore.log](2026-12-24-tenant-restore-realistic/provision-bkrestore.log)) |
| 03:10:41 | `status bkrestore` | data services and Nakama running healthy, gateway and game server running, roles job exited ([status-bkrestore.log](2026-12-24-tenant-restore-realistic/status-bkrestore.log)) |
| 03:11:25.488-03:11:27.246 | Set copy, attempt 1 | **Partial**: `manifest.txt` and the Redis object copied; both dumps refused, `AccessDenied` on `s3:GetObjectTagging` (section 2.7 item 4; [s3-copy-attempt1.log](2026-12-24-tenant-restore-realistic/s3-copy-attempt1.log)) |
| 03:11:27-03:12:30 | Go build cache warmed for root (`go build -o /dev/null ./cmd/smoketest`) | 1 min 3 s; outside the RTO window, like 2026-12-15 |
| 03:12:47.482-03:12:51.341 | Set copy, attempt 2 (`--copy-props none`, the two dumps only) | Exit 0; the copy holds 4 objects with the source sizes ([s3-copy2.log](2026-12-24-tenant-restore-realistic/s3-copy2.log)) |
| 03:14:26.759 | `restore-tenant.sh bkrestore --set 20261223T030746Z ...` dry run | `PLAN_COMPLETE` ([restore-run.log](2026-12-24-tenant-restore-realistic/restore-run.log)) |
| **03:14:26.820** | **RTO start**: the same with `--apply` | Guard passed: `player_states=0 users_without_system=0 redis.keys=5 redis.data_keys=0`, after the writer stop `redis.keys=3` |
| 03:16:31.782 | `RESTORE_COMPLETE tenant=bkrestore set=20261223T030746Z elapsed_seconds=125` | Exit 0. 3 ciphertexts verified (size and sha256), decrypted with the drill key; meta and gamestate restored (`jobs=2`); Redis 4 keys restored; roles reapplied, writers restarted |
| 03:16:31.788 | Identity shredded | `shred -u` of the identity and the public-key file |
| 03:16:32.777 | Work directory removed | 429,509,467 B (ciphertext + plaintext) shredded, `/dev/shm/rrdrill` removed |
| 03:16:37-03:16:38 | Registry, 5 s after the restart | `DBSIZE` 5; `servers:id:gs-dotnet-map_01` hash TTL 15; `servers:map:map_01` set TTL -1 |
| 03:16:38.840-03:18:53.228 | Restored checks | 9/9 equal to the source (section 2.5) |
| 03:18:53.230-**03:19:31.541** | Sealed smoke | **`SMOKE=PASS`**, 10 passed (section 2.6); **RTO stop** |
| 03:21:xx-03:21:48.800 | `tenant.sh stop bkrestore --apply` | Exit 0; containers and networks removed, one recorded anonymous volume removed ([stop-bkrestore.log](2026-12-24-tenant-restore-realistic/stop-bkrestore.log)) |
| 03:21:5x | `deprovision bkrestore --apply`, `purge bkrestore --waiver s8-backup-launch-host-drill-bkrestore` (dry run, then `--apply`) | Exit 0 each; 3 named volumes and the retired env file and certificate directory removed; 0 `bkrestore` volumes or containers left; `tenant/state/retired/` empty ([deprovision-purge.log](2026-12-24-tenant-restore-realistic/deprovision-purge.log)) |
| 03:22:xx | Delete the copied prefix | **Refused**, `AccessDenied` on `s3:DeleteObject` for all 4 objects, as expected ([s3-rm.log](2026-12-24-tenant-restore-realistic/s3-rm.log)) |
| 03:22:xx | Root Go caches removed | `/root/go` and `/root/.cache/go-build` (110 + 180 MB, created at 03:11:27 by this drill) |
| 03:23:xx | Close | `after.json` identical to `before.json` (39 containers, same ids, start times, restart counts, images); `bklaunch` 0 rows in all 9 tables, databases 8.4 MB and 9.3 MB; timer unchanged; free 3,860,552 KiB |
| **03:23:57.311** | Hold cleared | Section 2.1 |
| 03:24 | VM temp files | Drill directory under `/home/ubuntu` removed; `/dev/shm` holds no drill entry |

### 2.3 Set size

| File | Plaintext bytes | Ciphertext bytes |
|---|---:|---:|
| `meta-20261223T030647Z.dump` | 17,961,243 | 17,968,843 |
| `gamestate-20261223T030650Z.dump` | 196,761,422 | 196,812,670 |
| `redis-20261223T030745Z.rdb` | 715 | 3,931 |
| `manifest.txt` | - | 643 |
| **Total** | **214,723,380 (204.8 MiB)** | **214,786,087** |

That is **17.2 times** the 12,483,311 B of 2026-12-15, inside the reduced target of
section 1.2 (216 MB expected) and below the `>= 1.25 GB` floor, for the disk reason
given there. The source databases held 1.47 GB on disk (gamestate 1.36 GB, meta
0.10 GB); the restored ones 1.39 GB (1.29 + 0.10, without the seed's dead tuples).
Ciphertext overhead is 0.03%. The Redis RDB is small because a tenant's Redis holds
only the registry and three event streams (5 keys).

The set holds two recipients: `recipients: 2 age key(s)` (the host recipient file, one
`age1pq1` key, plus the drill key) and the drill key decrypted it. `backup-tenants.sh`
passed `OFFSITE_AGE_RECIPIENTS` through unchanged, so no script change was needed.

### 2.4 RPO and RTO: expected and measured

| Quantity | Expected (section 1.3) | Measured |
|---|---|---|
| RPO (last write to set id) | 1-4 min | **11 min 50.2 s** (02:55:55.815 to `20261223T030746Z`) |
| of which the backup path (run start to set id) | - | **59.5 s** (03:06:46.5 to 03:07:46); first dump 03:06:47, gamestate dump about 55 s; run complete at 03:08:02.2 (75.7 s) |
| of which the source checks before it | - | about 10 min 50 s, mostly the cancelled check attempt 1 (section 2.7 item 3) |
| RTO (start of `--apply` to `SMOKE=PASS`) | 3-8 min (revised) | **5 min 4.7 s** (03:14:26.820 to 03:19:31.541) |
| of which `restore-tenant.sh --apply` | - | 125.0 s (download, verify and decrypt 214.8 MB, three restores, roles, writer restart) |
| of which shred, wait and registry check | - | 7.1 s |
| of which counts and checksums | - | 134.4 s (9 tables, 3.6 M game-state rows) |
| of which smoke | about 40 s | 38.3 s; `gamestate_reload` waits 33.1 s for the disconnect hold |

- **RPO** here measures the drill's own pause between the last write and the backup,
  not the backup path: the path itself is about 1 min for 215 MB. With the daily
  04:45 timer the worst case stays about 24 h plus the run time.
- **RTO** excludes noticing the loss, deciding, provisioning the restore tenant
  (19 s here) and bringing an identity over. The counts and checksums are drill
  verification and take 44% of it; an operator restore without them would read about
  2 min 50 s. Do not extrapolate either number to sets much larger than 215 MB or to
  another disk: `pg_restore` here was bound by this volume's write rate and the
  checks by its read rate.

### 2.5 Counts and checksums

Source counted at 03:03:52-03:05:28 (after the last write, before the backup and the
purge); restore counted at 03:16:38-03:18:53, after `RESTORE_COMPLETE` and **before**
smoke. Checksum: `md5(string_agg(md5(t::text), '' ORDER BY <key>))`.

| Table | Order key | Source count | Restored count | md5 (both) | Match |
|---|---|---:|---:|---|---|
| `gamestate.player_states` | `user_id` | 14,000 | 14,000 | `5476c699a59070ecd0104eb2e61fa74c` | yes |
| `gamestate.character_state` | `character_id` | 28,000 | 28,000 | `46e08f8cbfd1600f07c5a23f71143c6a` | yes |
| `gamestate.character_items` | `instance_id` | 672,000 | 672,000 | `942fecce766cfbbce3204f08b966c57e` | yes |
| `gamestate.character_currencies` | `character_id, currency_id` | 84,000 | 84,000 | `11b2c0eb70606fc2cdf25ec7704968c1` | yes |
| `gamestate.item_grants` | `grant_id` | 1,680,000 | 1,680,000 | `713cb871397535a5d9b6b175367e03c6` | yes |
| `gamestate.character_changesets` | `operation_id` | 840,000 | 840,000 | `6c68c3e11108e92548a779634c279b01` | yes |
| `gamestate.economy_ops` | `operation_id` | 280,000 | 280,000 | `8a700bcafea990b028484132b681dbd6` | yes |
| `nakama.users` without the system user | `id` | 14,000 | 14,000 | `fd0ad3f3a22b86506d388daf4132fe58` | yes |
| `nakama.storage` | `collection, key, user_id` | 84,000 | 84,000 | `0e4bcbe150ebb8d70be5f08c4c35c075` | yes |

9/9 equal; 3,612,000 seeded rows in total. The counts equal the planned shape (per
account: 1 player row, 2 characters, 48 items, 6 currencies, 120 grants, 60
changesets, 20 economy operations, 1 user, 6 storage objects). The wrapper's own lines
agree: `player_states=14000 users_without_system=14000 redis.keys=4 redis.data_keys=0`
after the restore.

- **Restored, not fresh.** Smoke's `gamestate_migrations` read
  `applied=2026-12-22T17:19:40Z`, the migration time of `bklaunch` (set during
  Part A's `start bklaunch`, 17:19:29-17:19:41Z), not the 03:10 start of `bkrestore`.
- **Registry.** Five seconds after the writer restart `servers:id:gs-dotnet-map_01`
  was a hash with TTL 15 and `servers:map:map_01` a set with TTL -1, as
  DISASTER-RECOVERY.md expects.
- **Redis content** was not seeded and is not checksummed; the RDB restore itself
  was verified by `redis-restore.sh` (4 durable keys present, sentinel gone).

### 2.6 Smoke output

`bkrestore`, [smoke.sh](2026-12-24-tenant-restore-realistic/smoke.sh) (the TENANTS.md
snippet with `-sealed -encoding proto`, TLS pins on both hops, loopback database):

```
PASS  nakama_health               9ms  https://127.0.0.1:20108/healthcheck
PASS  device_auth                35ms  device_id=smoketest-68bd95ca47028f8b
PASS  gateway_token_rpc           2ms  user_id=d9bb9469-4032-4073-9ba4-a63675edeb31
PASS  gateway_auth               11ms  gateway=tcp map=map_01 server=:20102 (kcp)
PASS  gameserver_join           1.27s  snapshots=15 (keyframes=1 deltas=14) final_x=5.45 ack_tick=10 sealed=true binding_verified=false identity_key=true identity_checked=true key_hop_authenticated=true server_identity_verified=true
PASS  nakama_account              5ms  user=d9bb9469-4032-4073-9ba4-a63675edeb31 username=WwIlOZoNLM devices=1
PASS  nakama_profile              3ms  player/profile level=1 display_name=WwIlOZoNLM
PASS  gamestate_migrations       15ms  version=4 (004_economy_ops) applied=2026-12-22T17:19:40Z
PASS  gamestate_player_row        9ms  map=map_01 x=5.5303 y=0.0000 hp=99/100 updated_at=2026-12-23T03:18:58Z (1 polls)
PASS  gamestate_reload        33.149s  respawned at x=5.5303 y=0.0000 from persisted x=5.5303 y=0.0000 (waited 33s for hold)
SMOKE=PASS
```

10 passed, 0 failed, 0 skipped.

### 2.7 Deviations from the plan

1. **Date.** Run on 2026-12-23, not after the R8 burn-in end; the run lead lifted the
   wait (owner decision, R8 passed). The file name keeps the planned date.
2. **Size reduced** to 214.7 MB plaintext (section 1.2): the `>= 1.25 GB` set needs
   about 11 GB free on this host and it had 4.2 GB. Pre-authorised by the task lead;
   written before the full seed.
3. **Check attempt 1 cancelled.** `ORDER BY` inside `string_agg` made the planner walk
   the primary-key index and read the heap at random (`IO/DataFileRead`, 6% CPU);
   `item_grants` (1.68 M rows) was still running after 5 min. The query was cancelled
   with `pg_cancel_backend` and the script process stopped by its PID. Attempt 2 turns
   index and bitmap scans off for the session and sets `work_mem` to 256 MB: all 9
   tables in 96 s. The first four rows of both attempts are equal. This pause is most
   of the 11 min 50 s RPO.
4. **Set copy needed `--copy-props none`.** `aws s3 cp` copies objects above the
   multipart threshold with a tag read (`s3:GetObjectTagging`), which the instance role
   lacks. For about 80 s the copied prefix held only `manifest.txt` and the Redis
   object; nothing read it in that time. The retry copied the two dumps without
   properties, sizes equal to the source. No IAM change was made.
5. **Restore work directory in `/dev/shm`**, not on the root disk. After the purge the
   modelled restore peak on disk left about 0.9 GB free, below the 1 GB margin; the
   TENANTS.md procedure itself uses `/dev/shm/tenant-recovery/set`. The plaintext and
   ciphertext (429.5 MB) used tmpfs memory for 2 min 6 s and were shredded at once.
6. **Disk margin breached during `pg_restore`.** Root free fell to **832,940 KiB
   (0.79 GiB) at 03:16:15**, below the 1 GB margin; it was 1,000,896 KiB at smoke end
   and 3,860,552 KiB after cleanup. Not modelled: `db/restore.sh` stages each archive
   inside the target container (`/tmp/rpg-restore-*.dump`, 188 MB for gamestate, on the
   root disk through the container layer), and the Go caches (290 MB) were on disk.
   The restore tenant's `pg_wal` reached 1,025 MB as modelled. No other stack lost
   space it needed (0 restarts, `after.json`), but the drill went closer to a full
   disk than planned. The abort rule was not triggered because the low point lasted
   seconds inside `restore-tenant.sh` and was found in the 2 s `df` log afterwards.
7. **Smoke secrets from the store.** The TENANTS.md snippet reads `JWT_SECRET`,
   `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and `POSTGRES_GAME_APP_PASSWORD` with
   `tenant_env_get` on the env file; since Secrets at rest they live only in the
   encrypted store, so the snippet as written gets empty values. `smoke.sh` reads them
   with `tenant_secrets_load` and `tenant_secret_get` in memory.
8. **Notifier.** `TENANT_BACKUP_NOTIFY_CMD=true` for the on-demand run, as on
   2026-12-15, so the drill sent nothing to Alertmanager.
9. **`bklaunch` WAL residue.** After the purge `bklaunch`'s game-state `pg_wal` still
   held 433 MB of recycled segments (its size before the seed was not measured). PostgreSQL
   removes surplus segments over later checkpoints; it is not data. This is most of
   the 0.42 GB between the start (4,302,480 KiB) and end (3,860,552 KiB) free values.

### 2.8 Cleanup

| Item | State |
|---|---|
| `bkrestore` | Stopped, deprovisioned and purged (waiver `s8-backup-launch-host-drill-bkrestore`): 0 containers, 0 volumes, no env file, retired file or certificate directory; release and rotation history files retained by `purge` design |
| `bklaunch` | **Registered and running**, data services healthy; seeded rows removed (0 rows in all 9 tables; databases 8.4 MB and 9.3 MB, start 7.9 MB and 8.8 MB) |
| Local backup files | Drill dumps deleted. Kept for timer-observe: run TSV `/var/backups/rpg-mmo-tenants/runs/20261223T030646Z-0tSI5O.tsv` (this on-demand run; the scheduled run writes its own), log `bklaunch/logs/20261223T030646601424756Z-KxHYgB.log`, `bklaunch/secrets/{bklaunch.env.age,tls.key.age}` ciphertext copies |
| Drill age key | Shredded at 03:16:31.788, about 10.5 min after creation; `/dev/shm/rrdrill` removed. Never printed, copied off the VM or committed |
| Off-host set `tenants/bklaunch/20261223T030746Z/` | 4 objects + 2 `secrets/` objects retained; the role cannot delete; the bucket lifecycle expires them (current 35 days, noncurrent 7 days). Synthetic data only. It is the newest `bklaunch` set until the scheduled run |
| Copied prefix `tenants/bkrestore/20261223T030746Z/` | 4 objects retained, delete refused (`AccessDenied`); same lifecycle |
| Root Go caches | Removed |
| `rpg-tenant-backup.timer` | Unchanged: `UnitFileState=enabled`, `ActiveState=active`, `NextElapseUSecRealtime=Wed 2026-12-23 04:52:23 UTC`, `LastTriggerUSec` empty. `/etc/rpg-mmo/tenant-backup.env`, the recipients file and the units were not changed |
| Other stacks | `after.json` identical to `before.json`; burn-in collector ran at 03:07:59 (inside the window) and next at 04:07:14 |
| Deploy hold | Cleared 03:23:57.311 |

### 2.9 Verdict

| Criterion | Result |
|---|---|
| Restore at the recorded realistic size | **Met at the reduced size**: 214.7 MB plaintext, 3.61 M rows, 1.47 GB of database; the `>= 1.25 GB` floor was not met, for the recorded disk reason |
| `SMOKE=PASS` against the restored tenant | **Met**: 10/10, sealed, 03:19:31.541Z |
| Counts and checksums equal | **Met**: 9/9 |
| RPO and RTO measured | **Met**: RPO 11 min 50 s (backup path 59.5 s); RTO 5 min 4.7 s |
| Throwaway restore tenant and seeded data cleaned up; timer enabled | **Met**, with the off-host residue above |
| At least 1 GB free at every peak | **Not met**: 0.79 GiB at 03:16:15 (section 2.7 item 6) |

## 3. Residual risk

- **The launch host cannot hold a restore of a full-size tenant.** 4.2 GB free on a
  48 GB root disk carried a 215 MB set only by putting the work directory in tmpfs,
  and still dipped to 0.79 GiB. A restore of the 1.25 GB class needs about 11 GB free
  (`D` about 6.8 `P`, plus 1 GB WAL and the staged archive), or a restore on another
  host (the 2026-12-15 path). An in-place restore of a large tenant on this host would
  risk filling the disk shared with CD and the studio stack.
- **`db/restore.sh` stages the archive on the root disk** inside the target
  container. For a large set this doubles the dump's disk cost during the restore.
- **Restoring into a different tenant id needs a copy** in the off-host store, and
  `aws s3 cp` of objects above the multipart threshold needs `--copy-props none` with
  this role. TENANTS.md says to provision the same id; the copy path is undocumented.
- **TENANTS.md smoke snippet is stale** (section 2.7 item 7): copied as written it
  sends empty smoke secrets and an empty app password.
- **Off-host residue the host cannot delete**: two synthetic sets (one copy) stay
  until the lifecycle expires them. Any drill on this role leaves such residue.
- **RPO and RTO are for 215 MB on this volume.** They do not bound a larger set, a
  cold cache, another region or a restore on a new host.
- **No cross-store consistency**: meta, game state and Redis are dumped one after
  another (as on 2026-12-14 and 2026-12-15).

## Access window (task lead)

The task lead added a temporary SSH ingress rule for the operator PC at
2026-12-23T02:35:11Z and revoked it at 2026-12-23T03:29:26Z, after the hold
cleared. The rule was scoped to TCP 22 from one /32; no other security-group rule
changed.
