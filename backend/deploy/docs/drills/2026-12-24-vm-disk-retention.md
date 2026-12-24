# Drill 2026-12-24: cloud test VM root disk filling again, retention fix

Task `s13-platform-gaps/srv-vm-disk-retention`. This record covers why the root filesystem of the cloud test VM
filled up although the disk hygiene timer was installed, what was measured, what was fixed, and the apply on the VM.
It contains no IP address, host name, key path or cloud resource id: the VM is `<vm-host>`. All times are UTC.

## Symptom

On 2026-12-23 at about 17:00Z the root disk reached 0 bytes free. That killed Prometheus and `rpg-tenant-watch`. The
run lead pruned unused images older than 24 h at 17:05Z (4.0 GB) as a stopgap. By 2026-12-24 08:28Z the disk was
filling again: 48 GB, 42 GB used, 5.9 GB free (88%), inodes 12%.

## Measurement (read-only)

Window 1, 08:27:30Z-08:33:01Z. No deploy hold, nothing changed, no `Runner.Worker` running at 08:28Z.

Top level: `/home` 17 GB, `/var` 17 GB, `/usr` 3.4 GB, `/opt` 430 MB, `/srv` 388 MB, `/tmp` 120 MB.

| Category | Size | Notes |
|---|---|---|
| System containerd image store (`/var/lib/containerd`, snapshots 9.9 GB + content 2.4 GB) | 13 GB | `docker system df`: 41 images, 8.93 GB, 23 active |
| `rpg-mmo/gameserver-dotnet` | 22 tags on 11 image IDs, 183 MB each (layers shared), 1 h to 42 h old | every ID is younger than 2 days |
| `rpg-mmo/gateway` | 11 tags on 11 IDs, 30 MB each, 32 h to 42 h old | |
| Other system images | otel-lgtm 2.51 GB, studio-os/api 1.27 GB, studio-os/site 935 MB, uptime-kuma 710 MB, alloy 648 MB, control-plane 589 MB, prometheus 440 MB, postgres x2, nakama, ... | all used by a container |
| System build cache (default builder) | 3.477 GB, 64 records, 3.303 GB reclaimable | 24 records last used 7 days ago are still there, although the timer prunes with `--filter until=72h` and `--max-used-space 1gb` |
| Container json logs | 1.4 GB | **one log 1.3 GB: `rpg-docker-proxy`**, `json-file {}` with no caps; the next logs are 52 MB and 11 MB |
| `/etc/docker/daemon.json` | absent | dockerd 29.10.1, json-file driver, `live-restore=false`, containerd snapshotter |
| Docker volumes (system) | 2.1 GB, 61 volumes, 23 linked | largest: lgtm-data 725 MB, a tenant game database 485 MB; unlinked: `rpg-mmo-scratch_*` (about 155 MB) and one tenant's volumes (about 131 MB), tenant and scratch data, **not touched** |
| Rootless dockerd of the CI user | 8.9 GB | images 5.04 GB (4.67 GB reclaimable: playwright 3.65 GB, postgres 671 MB, sgl-scan 328 MB, buildkit 366 MB), default build cache 1.34 GB, **two buildx `docker-container` builders** (one up 7 days, one up 16 hours) with state volumes of 1.5 GB + 1.8 GB = 3.3 GB that the hygiene `builder prune` never reached |
| CI user caches (`.cache` 834 MB incl. ms-playwright 701 MB, `.dotnet` 629 MB, `.nuget` 524 MB, `.npm` 255 MB) | about 2.2 GB | out of scope |
| Runner `_work` | 734 MB, 696 MB, 440 MB | three runners |
| Runner `_diag` | 37 MB (124 of 169 files under 7 days), 165 MB (448 of 680 files under 7 days), 12 KB | the 7-day workspace age kept most of it |
| journald | 238.8 MB | no `journald.conf.d`, no `SystemMaxUse`; only the daily `--vacuum-size=200M` |
| Tenant backup roots | 284 KB, 2.5 MB, 9.5 MB | small |
| Tenant trees | 184 MB, 135 MB | |

Running and rollback tags at 08:28Z: the test-cloud stack runs the gateway and game server images with a 40-hex CD
tag, the meta stack runs `:dev`, and the tenant stack runs untagged image IDs. A rollback re-runs a previous CD run,
which redeploys the previous SHA tag; the previous test-cloud SHA is the newest CD image ID older than the running
one in each repository.

## Why the timer did not keep the disk down

`rpg-disk-hygiene.timer` was enabled and the installed script matched the repository at that time. The last run
(2026-12-23 20:37Z, defaults since 2026-12-17) printed:
`use_before=87% use_after=85% avail_before=6.5G avail_after=7.2G build_cache_records=46 images_removed=0
images_kept_newest=6 images_kept_young=10 images_kept_other_tags=2 rootless_daemons=1 runners_idle=2 runners_busy=1
runner_entries_removed=183 runners_fenced=1 step_failures=0`. Four causes:

1. `IMAGE_AGE_DAYS=2` with CD building several images a day: every candidate was "young", so nothing was removed
   (`images_removed=0`).
2. No log cap: one container log reached 1.3 GB.
3. The buildx `docker-container` builders of the rootless daemon hold 3.3 GB of cache; the script pruned only the
   default builder.
4. The system build cache kept records older than 72 h (cause to be confirmed in the apply, see Limitations).

Also: `_diag` shared the 7-day workspace age, so 124 and 448 recent files stayed; journald had only the once-daily
vacuum behind it and no standing cap.

## Fix

| Commit | Change |
|---|---|
| `93fb29e9` | `install-disk-hygiene.sh`: journald drop-in `60-rpg-disk-hygiene.conf` (`SystemMaxUse=200M`, journald restarted only when it changed) and `/etc/docker/daemon.json` json-file caps (`max-size` 50m, `max-file` 3): created when absent, merged when present without log keys, kept when log keys exist, refused for invalid JSON or a non-object, validated with `dockerd --validate` on a real run, `--no-docker-log-caps`. dockerd is never restarted. |
| `2705d043` | `disk-hygiene.sh`: `IMAGE_AGE_DAYS` default 1; keep-last-N by image ID that also keeps the rollback image of a used ID (`images_kept_rollback`); prune of buildx `docker-container` builders on the system and rootless daemons, never a builder removal; truncation of container json logs above `CONTAINER_LOG_MAX` (200M) at the exact docker path; `_diag` with its own `DIAG_AGE_DAYS` (2); new summary keys appended at the end; timer twice a day (08:30 and 20:30 UTC); env examples. |
| `cb3e8617` | Test fixes: the buildx tests ignore the record count; the installer python is overridable for tests. |
| `<docs commit>` | Runbook section "Disk hygiene (timer)" and this record. |

## Tests

WSL: `tests/test_disk_hygiene.py` and `tests/test_disk_hygiene_install.py`, 133 passed, 27 subtests. `shellcheck
-S warning` is clean on `disk-hygiene.sh` and `install-disk-hygiene.sh`.

## Apply on the VM

Filled in by the task lead after the apply.

| Item | Value |
|---|---|
| Free disk before | `<before>` |
| Free disk after | `<after>` |
| Deploy hold | `<hold start>` - `<hold end>` |
| Summary line | `<summary line>` |
| Running tags kept | `<running tags kept>` |
| Rollback tags kept | `<rollback tags kept>` |

No tenant data, backup or in-use volume is removed by the script or the installer.

## Windows

| What | Start | End | Purpose |
|---|---|---|---|
| Temporary SSH ingress rule, window 1 | 08:27:30Z | 08:33:01Z | read-only measurement, no deploy hold |
| Temporary SSH ingress rule, window 2 | `<start>` | `<end>` | apply |
| Deploy hold, window 2 | `<hold start>` | `<hold end>` | apply |

## Limitations / follow-up

- The `daemon.json` caps wait for a dockerd restart: `live-restore` is off, so a restart stops or restarts every
  container on the shared VM, and it was not done. The caps apply to containers created after the next planned
  restart. Until then, the script's log truncation (`CONTAINER_LOG_MAX`) is the cap for existing containers, such as
  the 1.3 GB `rpg-docker-proxy` log.
- Rootless CI images, such as the 3.65 GB playwright image, are not pruned by design: the rootless daemon gets cache,
  buildx and dangling prune only.
- Unlinked tenant and scratch volumes are left untouched on purpose.
- CI user caches (about 2.2 GB) are out of scope.
- The system build cache kept 7-day-old records under the old prune. The cause is to be confirmed in the apply.
