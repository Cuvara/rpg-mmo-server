# Drill 2026-12-26: disk capacity window on the cloud test VM (10 GB target not met)

Plan `s34-vm-disk-capacity`, task `vm-disk-capacity`. The goal was at least 10 GB free on the cloud test VM root
filesystem with the CI runners resumed and no tenant touched. **The 10 GB target was not met**: free space went from
2.48 GiB to 4.12 GiB. This record covers the window, what was removed, why the target was missed, and the follow-up.
It contains no IP address, host name, key path, cloud resource id, container name or image hash: the VM is
`<vm-host>`. All times are UTC.

## Window

2026-12-26 03:12:27Z to 03:46:14Z, granted by the parent run. Access: a temporary port-22 rule for one `/32`
(added 03:14:22Z) and a 60 s EC2 Instance Connect key per ssh call. The rule was revoked at 03:46Z; the read-back
showed only the standing owner rule and no rule for the `/32`. No deploy hold was set.

## Preconditions

- `df /` showed 95% used with 2.48 GiB available.
- Both `ghrunner` runners (`vm-1`, `vm-2`) were running a job (`Runner.Worker` present for each); a third runner unit
  was also active.
- The installed `ci-runner-gate` is the old version: it pauses runners only when no `Runner.Worker` runs at all.
  Stopping a busy runner unit cancels its job, so no unit was stopped while its worker ran.
- No deploy hold file was found.

## Read-only survey (03:15Z to 03:18Z)

| Item | Size |
|---|---|
| `/var/lib/containerd` | 12 G |
| `/home/ghrunner` | 18 G (of which rootless docker data 8.4 G, runner `_work` 3.7 G and 2.2 G, `.cache` 846 M, `.dotnet` 629 M, `.nuget` 524 M, `.npm` 258 M) |
| `/home/ubuntu` | 2.4 G (two repository checkouts about 780 M and 730 M, `.cache` 180 M) |
| `/home/gha-runner` | 1.5 G |
| `/var/lib/docker` | 2.3 G |
| `/var/log` | 520 M |
| `/tmp` | 300 M |
| `/var/cache/apt` | 241 M |
| journal | 207 M |
| system docker | images 12.17 GB (3.609 GB reclaimable), volumes 2.173 GB (283 MB reclaimable), build cache 0 |
| rootless docker | images 5.551 GB (1.478 GB reclaimable), volumes 2.254 GB (1.525 GB reclaimable), build cache 1.336 GB (1.002 GB reclaimable) |

## Removals

| Item | Size | Check before removal |
|---|---|---|
| `~/s32-src` and `~/s32-build.log` (ubuntu home) | 22 M and 32 K | `lsof` and cwd checks: nothing in use |
| `~/.npm/_cacache` (ubuntu user) | 39 M | cache only |
| apt package cache (`apt-get clean`) | 241 M to 20 K | cache only |
| `rpg-disk-hygiene.service --apply` | 9 images removed | dry run first, gate clean (below) |

The disk hygiene dry run: `mode=dry-run avail_before=4.1G images_would_remove=9 images_kept_newest=6
images_kept_young=3 images_kept_other_tags=3 images_kept_tenant=1 images_kept_control_plane=2 images_kept_by_rule=1
tenant_state_dirs_read=2 tenant_state_failed=0 tenant_refs_unresolved=0 unused_images_kept_in_use=16
est_free_total=1.6G est_images=1.5G runners_idle=2 runners_busy=1 rootless_skipped_busy=1 disk_alert=low`.

Gate before apply: `tenant_state_failed=0`, `tenant_refs_unresolved=0`, `images_step_skipped=0`; all held.

Apply result: `images_removed=9`, `rm_failed=0`, `step_failures=0`, `runner_entries_removed=5`. `ExecMainStatus=4`
means `disk_alert=low`, by design (free space still under the alert threshold). Little space came back: the 9 images
share layers with images that stay.

## Runner pause attempts

The runners were fenced one at a time, each only after its own worker had exited, with a trap that always restarted the
unit. The goal was a moment with both runners idle so the rootless prune could run.

| Attempt | Fenced | Result | Pause |
|---|---|---|---|
| 1 | `vm-1` at 03:23:37Z | `vm-2` stayed busy for the whole 600 s wait (job over 30 min); timeout, `vm-1` restarted 03:32:41Z | 9 min 4 s |
| 2 | `vm-2` at 03:36:04Z | `vm-1` had already taken a new job; timeout, `vm-2` restarted 03:38:55Z | 2 min 51 s |

Both pauses were under the 15 min limit. No rootless prune ran, because both runners were never idle at once. No job
was cancelled. At 03:45:13Z both runner units were active and `/var/lib/ci-runner-gate` held no paused marker.

## Not done

- `ghrunner` caches (npm, playwright, NuGet): no moment without a runner job.
- Rootless docker data: untouched, same reason.

## Result

| `df /` | Available | Used |
|---|---|---|
| before | 2664017920 B (2.48 GiB) | 95% |
| after | 4422991872 B (4.12 GiB) | 92% |

About 1.64 GiB freed. **Target not met**: at least 10 GB free was required. Acceptance status:

| Criterion | Status |
|---|---|
| at least 10 GB free | not met (4.12 GiB) |
| runners resumed | met (both units active) |
| no tenant touched | met |

Post-window `docker system df`: rootless images 12 total, 2 active, 5.551 GB with 5.148 GB reclaimable (the 3.65 GB
playwright image is unused while no job holds it); volumes 108 total, 4 active, 2.349 GB with 1.621 GB reclaimable;
build cache 50 records, 1.336 GB with 1.002 GB reclaimable. System docker: images 39 total, 24 active, 12.07 GB with
3.609 GB reclaimable; volumes 71 (24 active) 2.178 GB; no build cache.

## Why the target was missed

Reaching 10 GB needs the rootless prune (about 5 GB of images, 1 GB of build cache, 1.6 GB of unused volumes) plus the
runner caches. That prune needs both `ghrunner` runners idle at once. The live CI queue never allowed it in 15 min.
The old `ci-runner-gate` pauses only when no worker runs, and stopping a busy unit cancels its job, so a pause could
not be forced without losing CI work.

## Safety statement

No tenant touched. No tenant compose project (`rpg-t-*`, `rpg-mmo-*`, studio hub, control plane) was stopped or
started. No volume in use, tenant directory, backup, database data, `.env` file or age key was touched. No process was
killed. No secret, host name or IP was printed.

## Follow-ups

- Durable rule, in this PR: the disk-hygiene rootless step also runs `docker volume prune -f` without `-a` on the
  rootless runner daemons, pinned to `DOCKER_API_VERSION=1.42` and only on Docker 23 or newer. Unused anonymous
  volumes go and named volumes stay. Tests are in `backend/deploy/tests/test_disk_hygiene.py`.
- Dropped: a low-disk fence-and-prune rule (stop each runner listener as its own job ends, then prune) was written
  and then removed after review. A runner listener cannot refuse jobs locally: stopping its unit cancels a job it
  has just accepted, and a job cancelled during the stop cannot always be detected afterwards. ci-runner-gate has
  the same check-then-stop race (out of scope here). Follow-up: block acceptance before the fence through the
  GitHub API (for example by removing the runner labels), which needs a token and its own plan.
- After merge: install the script on the VM (`install-disk-hygiene.sh`, human-gated window).
- Second window, with CI drained first, to reach and confirm at least 10 GB free. Set a deploy hold 30 min or more
  ahead, so ci-runner-gate pauses the runners as their jobs end. Then run the rootless prune by the operator
  sequence in `RUNBOOK-CLOUD-VM.md` and clear the hold.
- Capacity still needs its own decision (disk growth costs money; human gate) if the prune does not reach 10 GB.
