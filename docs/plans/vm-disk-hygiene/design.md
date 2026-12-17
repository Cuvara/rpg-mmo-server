# VM disk hygiene - design (task disk-hygiene, plan s6-d-vm-disk-hygiene)

## Incident (2026-12-17)

The cloud test VM root filesystem (29 GB EBS, at the free-tier limit; growing it costs
money) reached 100% (54 MB free). The run lead freed 2.9 GB with `docker builder prune -f`
and a journal vacuum. Goal: keep the VM below 80% without manual action, without touching
running stacks, named volumes, the images of any container, a running CI job's workspace or
anything held by another task.

## Measured on the VM (read-only, 2026-12-16 23:50 UTC)

| Item | Size | Notes |
|------|------|-------|
| `/` | 29 G, 26 G used, 2.9 G free, 90% | inodes 12% |
| `/var/lib/containerd` | 8.5 G | system dockerd uses the containerd image store (`io.containerd.snapshotter.v1`) |
| `/var/lib/docker` | 7.3 G | |
| system `docker system df` | images 87 (19 active) 8.47 GB, 1.33 GB reclaimable; containers 29 (26 running); volumes 38, 842 MB; build cache 48 records 2.02 GB, all reclaimable (`buildx du`) | |
| `rpg-mmo/gameserver-dotnet`, `rpg-mmo/gateway` tags | about 60 | 40-hex SHA tags from CD (`cd.yml` tags `:<sha>` and `:dev`), `cuvara-<sha>` tags from tenant deploys (`tenant/deploy-tenant.sh` keeps its own history), and task tags (`prev-*`, `drill-prev-*`, `alloc-reserve-fix`, `churn546-*`) |
| `/home/ghrunner` | 6.3 G | `.local/share/docker` 2.5 G (rootless dockerd, uid 1002, socket `/run/user/1002/docker.sock`: images 3, 676 MB reclaimable; 1 volume 1.4 GB in use), `actions-runner-1` 989 M, `actions-runner-2` 1.1 G, `.cache` 834 M (`ms-playwright` 701 M), `.dotnet` 629 M, `.npm` 215 M, `.nuget` 184 M |
| runner `_work` | `_tool` 411 M per ghrunner runner, `_temp` empty, repo workspaces 22-180 M, `_diag` 12-51 M | runners: `/home/gha-runner/actions-runner` (`oracle-a1-test-cloud`), `/home/ghrunner/actions-runner-1` (`cuvara-vm-1`, enabled), `/home/ghrunner/actions-runner-2` (`cuvara-vm-2`, unit disabled) |
| `/home/gha-runner` | 973 M | |
| journald | 145 M | `SystemMaxUse` unset |
| Docker / buildx | 29.10.1 / v0.39.1 | `docker builder prune` has `--max-used-space`, `--reserved-space`, `--min-free-space`; `--keep-storage` is the old name |

Existing host units: `ci-runner-gate.timer` (stops idle `cuvara-vm-*` runners while a deploy hold
exists; checks `pgrep -u ghrunner -x Runner.Worker`), `ci-runner-fence.timer`,
`rpg-offsite-backup.timer` (03:20 UTC). `rpg-notify-failure@.service` is **not** installed on
the VM. `/opt/rpg-mmo` does not exist on the VM.

## Script `backend/deploy/host/disk-hygiene.sh`

Bash, `set -euo pipefail`, runs as root from systemd. **Dry run by default**; `--apply`
performs deletions. `--help`. Configuration by environment (systemd `EnvironmentFile`
`/etc/rpg-mmo/disk-hygiene.env`, example `backend/deploy/host/disk-hygiene.env.example`):

| Variable | Default | Meaning |
|----------|---------|---------|
| `DISK_HYGIENE_HOLD_FILES` | `/var/lib/rpg-deploy-control/deploy-hold /home/gha-runner/deploy-hold` | Deploy hold files (space separated) |
| `DISK_HYGIENE_BUILD_CACHE_AGE` | `72h` | Build cache records unused for longer are pruned |
| `DISK_HYGIENE_BUILD_CACHE_MAX` | `1gb` | Then cap the remaining cache at this size (`--max-used-space`) |
| `DISK_HYGIENE_IMAGE_AGE_DAYS` | `3` | Unused tagged images created longer ago are candidates |
| `DISK_HYGIENE_IMAGE_KEEP` | `3` | Newest N candidate-eligible SHA tags kept per repository |
| `DISK_HYGIENE_IMAGE_REPOS` | `rpg-mmo/gameserver-dotnet rpg-mmo/gateway` | Only these repositories have tagged images removed |
| `DISK_HYGIENE_ROOTLESS_USERS` | `ghrunner` | Users whose rootless dockerd (`/run/user/<uid>/docker.sock`) gets builder prune + dangling image prune only; skipped when the socket is absent |
| `DISK_HYGIENE_RUNNER_DIRS` | `/home/gha-runner/actions-runner /home/ghrunner/actions-runner-1 /home/ghrunner/actions-runner-2` | Self-hosted runner install dirs; missing ones are skipped |
| `DISK_HYGIENE_WORKSPACE_AGE_DAYS` | `7` | Runner workspace / `_temp` / `_diag` entries untouched for longer are removed |
| `DISK_HYGIENE_JOURNAL_MAX` | `200M` | `journalctl --vacuum-size` cap |
| `DISK_HYGIENE_DOCKER`, `DISK_HYGIENE_JOURNALCTL`, `DISK_HYGIENE_PGREP` | `docker`, `journalctl`, `pgrep` | Command overrides (tests put fakes on `PATH` instead; both must work) |

Order of one run:

1. **Deploy hold.** For each hold file that exists: unreadable, no `expires=`, unparsable
   `expires=`, or `expires=` in the future -> held. An expired hold is ignored with a counts
   line `hold_expired=1`. Held -> print `disk-hygiene: skipped, deploy hold present` and the
   summary with `held=1`, exit 0, change nothing (no Docker, no files, no journal). Parse the
   file as data (`key=value` lines, `\r` stripped), never `source` it (same rule as
   `deploy-hold.sh`).
2. `df` of `/` before (used percent and available bytes, `df -P -B1 /`).
3. **System build cache:** `docker builder prune -f --filter until=<AGE>` then
   `docker builder prune -f --max-used-space <MAX>`. Dry run: only `docker buildx du` /
   `docker system df` read for the count, no prune.
4. **System dangling images:** `docker image prune -f --filter until=<AGE_DAYS*24>h`
   (dangling only, never `-a`).
5. **System tagged images**, only in `DISK_HYGIENE_IMAGE_REPOS`:
   - Protected image IDs: the `.Image` ID of **every** container in any state
     (`docker ps -aq` + `docker inspect --format '{{.Image}}'`), compared as full IDs.
   - Candidate tags: `docker image ls --no-trunc --format '{{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.CreatedAt}}'`
     where the tag is exactly 40 lowercase hex (CD SHA tags). Every other tag is left alone:
     `dev`, `cuvara-*` (tenant deploy history owns those), `prev-*`, `drill-*` and other task
     tags. They are counted as `images_kept_other_tags`.
   - Per repository, sort the SHA tags by creation time, keep the newest `IMAGE_KEEP`, and of
     the rest remove those created more than `IMAGE_AGE_DAYS` ago whose ID is not protected.
   - Remove with `docker image rm <repo>:<tag>` (no `-f`). A tag that shares its ID with
     another tag is only untagged by Docker; a failure (for example a container created
     between the scan and the removal) is counted in `images_rm_failed` and does not abort.
6. **Rootless daemons:** for each user in `DISK_HYGIENE_ROOTLESS_USERS` whose
   `/run/user/<uid>/docker.sock` exists, run as that user
   (`runuser -u <user> -- env XDG_RUNTIME_DIR=/run/user/<uid> DOCKER_HOST=unix:///run/user/<uid>/docker.sock docker ...`):
   builder prune with the same age filter and cap, and the dangling image prune. Nothing else
   (no tagged images, never volumes).
7. **Runner work dirs**, per runner dir that exists:
   - Busy check: list `pgrep -a -x Runner.Worker` (pid and command line). A worker whose
     command line starts with `<runner dir>/bin/` makes that runner busy. A worker that cannot
     be attributed to any configured runner dir makes **every** runner busy (fail closed). A
     busy runner is skipped (`runners_busy` count).
   - Idle runner: under `<runner>/_work`, remove top-level entries of `_temp`, top-level
     repository workspaces (entries not starting with `_`) and files in `<runner>/_diag`
     whose newest modification anywhere inside is older than `WORKSPACE_AGE_DAYS`
     (`find <entry> -newermt` / `-mmin` check: stale only when **no** file inside is newer).
     Never touch `_tool`, `_actions`, `_PipelineMapping`, the runner binaries, `.runner`,
     `.credentials*` or anything outside `_work` and `_diag`.
   - Re-check the busy state immediately before each removal; stop for that runner if it
     became busy.
   - Never follow symlinks out of the runner dir (`rm -rf --one-file-system` on the entry,
     entries resolved with `realpath` must stay under the runner dir).
8. **Journald:** `journalctl --vacuum-size=<MAX>`.
9. `df` after; print one summary line, counts and bytes only (no image names, no paths, no
   hostnames, no IPs):

   `disk-hygiene: mode=apply held=0 use_before=90% use_after=84% avail_before=2.9G avail_after=4.5G build_cache_records=48 images_removed=40 images_rm_failed=0 images_kept_in_use=3 images_kept_newest=6 images_kept_other_tags=34 rootless_daemons=1 runners_idle=2 runners_busy=1 runner_entries_removed=3 journal_max=200M`

   In dry run the same keys, with `would_` counts (`mode=dry-run`, `images_would_remove=...`).

Exit codes: 0 success or skipped under hold; 2 usage error; 1 a step failed in a way that
leaves state unknown (Docker unreachable for the system daemon). A missing rootless socket,
runner dir or `journalctl` is skipped and counted, not an error.

## Tests `backend/deploy/tests/test_disk_hygiene.py`

Python `unittest` (CI runs `python -m unittest discover -s backend/deploy/tests -p "test_*.py"`
on ubuntu). Each test builds a temp dir with fake `docker`, `journalctl`, `pgrep`, `runuser`,
`df` on `PATH` that log every call to a file and answer from fixture files, plus fixture runner
dirs. Cases at least: dry run calls no mutating command; a valid hold skips everything; an
expired hold does not; a hold without `expires=` holds; images used by any container (running
or exited) are never removed; non-SHA tags never removed; newest `KEEP` kept; images younger
than the age kept; a busy runner's workspace untouched; an unattributed worker blocks all
runners; stale workspace removed, fresh one kept, `_tool` never touched; a symlink entry
pointing outside is not followed; rootless prune runs only when the socket exists; summary
line has no image names or paths; volumes are never pruned (no `volume` and no `system prune`
call ever).

## Revision 1 (after the first real run, 2026-12-17 00:11 UTC)

The first `--apply` run on the VM removed 11 SHA tags and freed **6 MB** (91% before and
after). Two causes, both measured on the VM:

1. `cd.yml` (line ~1403) tags every gameserver build `:<game>-<sha>` **and** `:<sha>` (plus
   `:<game>-dev` / `:dev`) on the **same image ID**. Tags `cuvara-<40 hex>` are CD tags, not
   tenant tags (the VM has no tenant history files). Removing only `:<sha>` untags; the image
   stays.
2. With the containerd image store, the 2.02 GB build cache shares its layers with those
   images (`docker buildx du`: private 4 MB). Pruning the cache before the images frees
   nothing.

Changes to the image step (replace the tag-based selection above):

- A **CD tag** is `^([a-z0-9][a-z0-9_.-]*-)?[0-9a-f]{40}$` (bare SHA or `<game>-<sha>`).
- Group the tags of each configured repository by **image ID**. An ID is a candidate only
  when **every** tag it carries in that repository is a CD tag. An ID with any other tag
  (`dev`, `cuvara-dev`, `prev-*`, task tags) is kept whole and counted in
  `images_kept_other_tags` (count IDs, not tags).
- Per repository, sort candidate IDs by creation time; keep the newest `IMAGE_KEEP` IDs; of
  the rest, remove those created more than `IMAGE_AGE_DAYS` ago and not used by any container
  (protected IDs as before). Removing an ID = `docker image rm <repo>:<tag>` for each of its
  tags (no `-f`); `images_removed` counts IDs fully removed, `images_rm_failed` counts IDs
  where any `rm` failed.
- Default `DISK_HYGIENE_IMAGE_AGE_DAYS` becomes `2` (the VM builds several images a day; at
  3 days 47 of 64 SHA tags were still "young").
- **Order:** the tagged-image step and the dangling-image prune run **before** the build cache
  prune (system and rootless), so cache records freed by image removal are pruned in the same
  run.
- Summary keys stay the same; image counts are image IDs, not tags.
- Tests: an ID tagged `<sha>` and `cuvara-<sha>` is removed by both tags; an ID that also
  carries `dev` or `prev-x` is kept; keep-newest counts IDs; image steps run before the
  builder prune (check the fake docker call log order); the env example shows age 2.

## Install

`backend/deploy/host/install-disk-hygiene.sh` (root, idempotent): installs the script to
`/usr/local/sbin/rpg-disk-hygiene` (root:root 0755, copied, not linked to a checkout that CD
rewrites), units `backend/deploy/systemd/rpg-disk-hygiene.service` and `.timer` to
`/etc/systemd/system/`, `/etc/rpg-mmo/disk-hygiene.env` from the example **only if absent**,
then `systemctl daemon-reload` and `systemctl enable --now rpg-disk-hygiene.timer`. Re-running
it changes nothing when files are identical (`cmp` first, report `unchanged`/`updated`).
`--dry-run` prints what it would do. `--root <dir>` prefix for tests (then no `systemctl`).

Service: `Type=oneshot`, `ExecStart=/usr/local/sbin/rpg-disk-hygiene --apply`,
`EnvironmentFile=-/etc/rpg-mmo/disk-hygiene.env`, `Nice=10`, `IOSchedulingClass=idle`,
`After=docker.service`. No `OnFailure=` (the notify unit is not on this VM; the disk alerts
are the safety net). Timer: `OnCalendar=*-*-* 20:30:00` UTC (03:30 ICT, owner's night, away
from `rpg-offsite-backup` 03:20 UTC and tenant backups 04:45 UTC), `RandomizedDelaySec=15m`,
`Persistent=true`.

## Revision 2 (verify FAIL at a08d519b, review P1)

Finding: a runner listener can start a job after the last `Runner.Worker` check and before or
during `rm`, so the job's workspace could be deleted. Fix: **fence job acceptance** while a
runner is cleaned, the same way `ci-runner-gate` on the VM pauses runners under a hold.

Measured on the VM: every runner dir has a `.service` file naming its unit
(`actions.runner.Cuvara.<name>.service`), and the units run with `KillMode=process`, so
`systemctl stop` on the unit stops only the Listener; a Worker already running keeps running.

Per runner dir, in `--apply` mode, only when at least one entry is stale (dry run never stops
anything):

1. Read `<runner>/.service`; accept only `^actions\.runner\.[A-Za-z0-9._-]+\.service$`. Unit
   unknown (no file, invalid content) and a `Runner.Listener` whose command line starts with
   `<runner>/bin/` is running (`pgrep -a -x Runner.Listener`, attributed like workers) ->
   skip the runner (`runners_busy`), it cannot be fenced. Unit unknown and no listener -> no
   one can start a job; clean without stopping.
2. Unit known and `systemctl is-active -q <unit>`: re-check the runner idle, then
   `systemctl stop <unit>` and remember to restart it. After the stop, re-check that no
   `Runner.Worker` belongs to this runner and no attributed `Runner.Listener` is still
   running; if either, do not clean (count `runners_busy`) and restart the unit.
3. Clean the stale entries (existing rules: no symlinks, stay under the runner dir).
4. Restart every unit this run stopped (`systemctl start <unit>`), also on error or signal:
   an `EXIT`/`INT`/`TERM` trap restarts any unit still recorded as stopped. A unit that was
   inactive (for example `cuvara-vm-2`, disabled) is never started. Count
   `runners_fenced` (units stopped and started) and `runner_restart_failed`; a restart failure
   is a step failure (`step_failures`) and the script exits 1 at the end so systemd marks the
   run failed.
5. `systemctl` is `DISK_HYGIENE_SYSTEMCTL` (default `systemctl`); tests fake it on `PATH`.

Tests: an idle runner with an active unit is stopped before the first `rm` and started after
the last (call-log order); a worker appearing after the stop (fake pgrep switches state when
`systemctl stop` is called) means nothing is removed and the unit is restarted; an inactive
unit is never started; no `.service` with a live attributed listener -> skipped; no
`.service`, no listener -> cleaned without systemctl; dry run never calls `systemctl stop`; a
failed restart exits 1 and counts; the trap restarts the unit when `rm` is interrupted (fake
`rm` failure path or a signal is enough to prove the trap); no stale entries -> no stop.

## Revision 3 (verify FAIL at 90611f51, review P1 and P2)

P1: the systemd timer and a manual `rpg-disk-hygiene --apply` shared no lock, so one run could
clean a runner whose unit the other had stopped, and the other would restart it mid-clean.
Fix: a single-instance lock in `--apply` mode only. Before any deletion, runner stop or Docker
call the script checks that `flock` exists, opens `DISK_HYGIENE_LOCK_FILE` (default
`/run/rpg-disk-hygiene.lock`) on fd 9 and takes `flock -n -E 75 9`. The fd stays open until
the process exits, so the lock covers the cleanup and the final runner restart in the `EXIT`
trap. Lock busy: print `disk-hygiene: skipped, another run holds the lock` and exit 0 without
touching anything (the owner of the lock does the work, so this is not a failure). No `flock`
binary, an unopenable lock file or any other `flock` error: exit 2 before any change. A dry run
changes nothing, so it takes no lock and never opens the lock file.

P2: failures of Docker prune, image removal, workspace removal and journald vacuum only
incremented `step_failures`, and the run still exited 0, so the unit looked healthy. Fix: the
steps stay best effort (every remaining step still runs and the summary is printed), then the
script exits 3 when `step_failures` is above 0. An image removal that fails now counts as a
step failure too. Exit 1 (system Docker daemon unreachable, or a stopped runner unit that did
not restart) wins over 3, because a runner that stays stopped blocks CI. The unit has no
`SuccessExitStatus=`, so exit 3 fails the service and shows in `systemctl --failed`; the unit
file is unchanged. Dry run never exits 3.

Tests: a busy lock (fake `flock` exits 75) exits 0 with the skipped line and only the `flock`
call in the log; the lock is taken once, with `-n -E 75 9`, before any Docker, `systemctl`,
`journalctl` or `df` call; a dry run works with a missing `flock` and an unwritable lock path;
a missing `flock`, an unopenable lock file and a `flock` error other than busy exit 2 with no
call logged; with real util-linux `flock` (skipped where absent) a held lock makes a run skip
and the lock is free again after a normal run and after exits 1 and 3; a failing builder prune,
journal vacuum, workspace removal or image removal still runs the later steps, prints the
summary and exits 3; a failed runner restart together with a failed prune exits 1.
