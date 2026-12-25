# Drill 2026-12-25: disk hygiene install-env follow-up applied on the cloud test VM

Plan `s31-management-features`, follow-up `disk-hygiene-install-env` (installer detects tenant state dirs and
control-plane repositories; rootless runner prune gated on idle runners; other-repository rollback image kept). This
record covers the install and the first `--apply` run of that version on the VM. It contains no IP address, host name,
key path, cloud resource id or control-plane image name: the VM is `<vm-host>`. All times are UTC.

## Window

2026-12-25 20:15:28Z to 20:24:30Z, granted by the owner run for 30 minutes, with a develop merge freeze until it was
released. Access: a temporary port-22 rule for one `/32` and a 60 s EC2 Instance Connect key per ssh call; the rule was
revoked at the end and the read-back showed only the standing rule. No tenant compose project was stopped or started.

## Preconditions

- The host checkout of this repository was already on develop at the merge commit of the follow-up (CD had updated
  it); nothing was changed in git on the host.
- No deploy hold file existed.
- `/etc/rpg-mmo/disk-hygiene.env` already had active lines for `DISK_HYGIENE_TENANT_STATE_DIRS` (two directories) and
  `DISK_HYGIENE_CONTROL_PLANE_REPOS` (one repository), set by an operator earlier; the installer keeps operator values.
- Two of the three self-hosted runners were running a job (`Runner.Worker` present).

## Dry runs

`sudo bash backend/deploy/host/install-disk-hygiene.sh --dry-run`, exit 0:

| Item | Result |
|---|---|
| script | would be updated |
| probe, service, timer | unchanged |
| failure notifier | kept (exists, never overwritten) |
| env file | kept; both keys reported as operator values kept |
| journald drop-in | unchanged |
| `daemon.json` | kept (log settings already present) |

The new script from the checkout in dry run, under the unit's environment
(`systemd-run --pipe --wait -p EnvironmentFile=/etc/rpg-mmo/disk-hygiene.env ... --dry-run`), exit 0: would free about
654.5M (images 204.0M, an upper bound because of shared layers; build cache 450.5M). Would remove two CD images, nothing
else:

| Repository | Image ID | Created | Containers using it | Tenant reference |
|---|---|---|---|---|
| `rpg-mmo/gameserver-dotnet` | `353b6601ee13` | 2026-12-24 18:36 | 0 | none |
| `rpg-mmo/gateway` | `09a49cb3a4c6` | 2026-12-23 00:26 | 0 | none (tenant references are game server images only) |

## Gate

Apply only if every item holds; all held:

| Check | Value |
|---|---|
| `tenant_state_failed` | 0 (`tenant_state_dirs_read=2`) |
| `images_step_skipped` | 0 |
| `tenant_refs_unresolved` | 0 |
| keep set | `images_kept_tenant=1`, `images_kept_control_plane=2`, `images_kept_by_rule=1` |
| removal list vs keep set and containers | no overlap; both IDs used by 0 containers, in no tenant env file and in no `live` history row (one tenant runs `:dev`; another's live history names a game server image created on 2026-12-25, kept as young) |
| deploy hold | none (`held=0`) |
| rootless prune | skipped while runners are busy (`rootless_skipped_busy=1`), as designed |

## Apply

`sudo bash backend/deploy/host/install-disk-hygiene.sh`: script updated, `daemon-reload` done, timer enabled, exit 0.
Then one run of the installed unit, `sudo systemctl start rpg-disk-hygiene.service`: `Result=success`,
`ExecMainStatus=0`.

Summary counters: `mode=apply step_failures=0 images_removed=2 images_rm_failed=0 unused_images_removed=0
unused_images_kept_in_use=16 dangling_mode=per-id dangling_removed=0 dangling_kept=3 runner_entries_removed=0
container_logs_truncated=0 rootless_pruned=0 rootless_skipped_busy=1 disk_alert=ok`.

| `df /` | Available | Used |
|---|---|---|
| before | 5402279936 B (5.0 GiB) | 90% |
| after | 5510582272 B (5.1 GiB) | 90% |

About 103 MiB freed. The build cache estimate (450.5M) did not turn into free space in this run: the remaining cache
records were younger than `BUILD_CACHE_AGE` and the images share layers with images that stay.

Timer after the run: `rpg-disk-hygiene.timer` enabled, next run 2026-12-25 20:41:38Z.

## Follow-ups

- The disk stays at 90% with 5.1 GiB free, just above `ALERT_MIN_FREE` (5G). The space is held by images in use (25
  image IDs used by containers), volumes and runner caches, which this script does not remove by design. Capacity needs
  its own decision (disk growth costs money; human gate).
- CI flake seen on the merge commit: `TestCrossGatewayDupLoginRace/round_19` in `backend/integration_test` failed with
  a gateway read i/o timeout on attempt 1; the rerun passed. Unrelated to this change (deploy scripts and docs only).
