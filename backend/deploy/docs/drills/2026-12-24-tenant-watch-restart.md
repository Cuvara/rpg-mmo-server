# Drill 2026-12-24: `rpg-tenant-watch` stayed exited after the disk filled

Task `s13-platform-gaps/srv-tenant-watch-restart`. This record covers why the container `rpg-tenant-watch` on the
cloud test VM stayed stopped after a full disk although its restart policy is `unless-stopped`, the restart, the fix
and the follow-ups. It contains no IP address, host name, instance id, security group id, URL or key path: the VM is
`<vm-host>`. All times are UTC.

## Symptom

Found by the parent R8 burn-in addendum. The container `rpg-tenant-watch` exited with code 1 on 2026-12-23 at
17:00:39Z, the moment the root disk of the test VM reached 0 bytes free. It was still exited on 2026-12-24 at 05:07Z.
`RestartCount` went from 0 to 1 and then stopped.

## Diagnosis (read-only)

Read-only inspection on 2026-12-24 between 07:19:17Z and 07:19:40Z: `docker inspect`, `docker logs`, the `dockerd`
journal, `df` and both deploy hold files.

- `State`: `Status=exited`, `ExitCode=1`, `OOMKilled=false`, `StartedAt=2026-12-22T14:54:23Z`,
  `FinishedAt=2026-12-23T17:00:39.059Z`.
- `State.Error`: `failed to mount : mkdir /var/lib/docker/rootfs/overlayfs/<container id>: no space left on device`.
- `RestartCount=1`, `HostConfig.RestartPolicy={"Name":"unless-stopped","MaximumRetryCount":0}`.
- Last log lines: `tenant-watch: malformed service in /watch/bklaunch.targets` (repeated every 15 s before the
  exit), then `sh: write error: No space left on device`.
- `dockerd` journal 17:00:25-17:00:28: many `no space left on device` (health-check exec, json-file log writes, the
  alloy positions file).
- Free disk at diagnosis: 5.9G of 48G (88% used). Both hold files were absent.

## Exit cause

1. At 17:00:39Z the root disk was full. The script runs under `set -eu`. The textfile write
   (`{ echo ...; } > "$tmp"`) got `ENOSPC` in the builtin `echo` (`sh: write error: No space left on device`), the
   command returned non-zero, `errexit` ended the script, and the container exited with code 1.
2. The restart policy `unless-stopped` made the daemon try once (`RestartCount` 0 to 1). That restart failed too: the
   overlayfs mount needed `mkdir` on the full disk (`State.Error` above). When the automatic restart of the daemon
   fails to start the container, `dockerd` does not retry. The container stays exited for good, under any policy
   (`always` and `on-failure` behave the same).

So no restart policy alone recovers this case. The script itself must not exit on a transient error.

The `malformed service` lines came from an older `tenant-watch.sh`. The script is a single-file bind mount of the
checkout. A git checkout update replaces the file (new inode), so a running container keeps the old content until it
restarts. After the restart below (checkout at `c4919b92`) the warning is gone.

## Restart

Under a short deploy hold, one container only (no compose, no volume or config change):

- `docker start rpg-tenant-watch` at 07:20:13.9Z.
- 20 s later: running, `RestartCount=0`, `StartedAt` 07:20:13.816Z, no stderr lines since the start.
- Textfile `tenant_watch.prom` in volume `rpg-mmo-meta_tenant-watch-textfile`:
  `rpg_tenant_probe_up{tenant="bklaunch",service="gameserver|gateway|nakama"} 1`, `rpg_tenant_watch_targets 3`, a fresh
  last-run timestamp. File mtime 07:22:29Z (rewritten every 15 s).
- At 07:22:50Z: still running, `RestartCount=0`.

## Prometheus check

- The tenant-scrape agent path works: `count by (job,tenant) (up{tenant!=""})` returns `job="tenant"`,
  `tenant="bklaunch"` with value 3.
- The probe textfile path does **not** reach Prometheus: `rpg_tenant_probe_up` and
  `rpg_tenant_watch_last_run_timestamp_seconds` return empty. Cause: the container `rpg-node-exporter` was started on
  2026-12-14 at 14:48Z, before the compose file added the `tenant-watch-textfile:/textfile:ro` mount and
  `--collector.textfile.directory` (2026-12-15). `docker exec rpg-node-exporter ls /textfile` fails with
  `No such file or directory`, and `node_textfile_scrape_error` is 0 with no `rpg_tenant` series. The meta deploy
  (`stack.sh up`, `--profile realtime`) never recreates containers of the `monitoring` profile.
- Not fixed in this task: recreating node-exporter changes another service's container. See follow-ups.

## Fix

- `tenant-watch.sh` no longer exits on a failed run in loop mode. It retries at the normal interval and keeps the
  previous textfile. A stale `rpg_tenant_watch_last_run_timestamp_seconds` is the signal that runs fail.
- The restart policy stays `unless-stopped`: a different policy would not help, because `dockerd` does not retry a
  failed automatic restart under any policy.

| Commit | Change |
|---|---|
| `a1ff2c5d` | `tenant-watch.sh` survives a failed run in loop mode; tests in `watch_test.sh` and `test_monitoring_config.py`. |
| `cf8ba5d3` | This drill record and the `rpg-tenant-watch exited` entry in `RUNBOOK-CLOUD-VM.md`. |

## Tests

| Suite | Result |
|---|---|
| `tests/tenant/watch_test.sh` (WSL, dash; busybox not installed there) | PASS, 25 cases, 0 failures (3 new: loop survives failed mv, once-mode failure exits 1 with no partial file, loop retries when the out dir cannot be created) |
| `tests/test_monitoring_config.py` (pytest) | 9 passed, 8 subtests passed |

## Windows

All times on 2026-12-24.

| What | Start | End | Purpose |
|---|---|---|---|
| Temporary SSH ingress rule `temp-s13-srv-tenant-watch-restart-20261224T071439Z` (/32) | 07:14:39Z | 07:22:59Z | diagnosis and restart |
| Read-only diagnosis | 07:19:17Z | 07:19:40Z | `docker inspect`, `docker logs`, journal, `df`, hold files |
| Deploy hold (expiry 07:40:09Z, owner `s13-lead`) | 07:20:13.4Z | 07:22:50.8Z | restart of `rpg-tenant-watch` only |

The rule was revoked at the end time above and verified gone. Both hold files (shared and legacy) were absent before
the hold and after clearing it. The last `cd.yml` run before the window was at 06:56:38Z (success); it did not restart
tenant-watch. No tenant was created or removed (no `rpg-t-*` container started). Free disk at the end: 5.9G of 48G
(88% used).

## Limitations / follow-up

- **`rpg-node-exporter` must be recreated** from the current compose (`monitoring` profile, `up -d --no-deps
  node-exporter`, under a short hold) so `rpg_tenant_probe_up` reaches Prometheus. Not done in this task.
- **Single-file bind mount.** A checkout update reaches a running `rpg-tenant-watch` only after a restart of that
  container. The fixed script is live on the VM only after such a restart.
- **Disk at 88%.** The cause of the exit is a full disk. The disk-hygiene timer keeps the VM below its target; see the
  runbook section on disk hygiene.
