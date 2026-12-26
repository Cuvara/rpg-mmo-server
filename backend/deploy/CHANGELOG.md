# Changelog — Deploy / Infrastructure

All notable changes to deployment and infrastructure will be documented in this file.
Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed
- VM disk steady state (s37). `rpg-disk-hygiene` no longer skips a rootless runner daemon while its user owns a
  `Runner.Worker` (it was busy almost always, so `rootless_skipped_busy=1` and rootless images were never reclaimed).
  While busy it still runs `image prune -a --filter until=<DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS>h` (default lowered
  from 24 to 2; Docker never removes an image any container uses) and the rootless build cache prune by the new
  `DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS` (default 2, minimum 1) plus the size cap. The anonymous-volume prune stays
  idle-only. Rootless `buildx_buildkit_*` containers of image `moby/buildkit` older than the new
  `DISK_HYGIENE_BUILDX_STALE_DAYS` (default 2, `0` disables) are removed through buildx with metadata and state;
  orphans lose only their container and exact `<name>_state` volume, and running builders require a freshly checked
  idle user. The accepted 2-hour busy-time image prune race can untag a pulled, fully cached local build or loaded
  image before container creation: registry images are pulled again, while local/loaded images can fail the step
  and require re-running the job. New summary keys `rootless_busy_pruned` and
  `buildx_stale_removed` (dry run: `*_would_*`); `rootless_skipped_busy` now counts only skipped volume prunes.
  The CD prune before the `CD_MIN_FREE_GB` gate is pinned by a test, and CICD.md documents the per-deploy
  rebuild budget (about 6 GB) and the reduction options considered, with no measured reduction yet.
- CD now builds the realtime images before stopping services, preventing a runner disk-full build failure from
  taking down the running stack (fix for run 51913884276). A pre-deploy free-space check uses
  `vars.CD_MIN_FREE_GB` (default `6`) and stops the run when available space is below the configured minimum.
- After a successful deploy on `develop`, the optional host-maintenance job runs when
  the repository variable `HOST_MAINT_ENABLED` is `true`. It installs host scripts from the deployed commit through
  the root-owned `rpg-host-maint` wrapper, then prunes with `rpg-disk-hygiene --apply --scope cd` through `systemd-run`.
  CD requires the timer's `/etc/rpg-mmo/disk-hygiene.env` configuration, preserving operator settings and rollback
  protection; a missing or unreadable file exits `2` without pruning. Each hygiene run considers superseded
  CD images for removal when `DISK_HYGIENE_SUPERSEDED=1` (the default), while retaining in-use and rollback images.
- The one-time `install-disk-hygiene.sh` setup installs `rpg-host-maint` and its restricted sudoers rule; CD does
  not install or update these entry points until that human-gated setup is done. See the cloud VM runbook's
  "CD host maintenance" section.
- Disk hygiene install env and image keep rules (s31 follow-up to the VM disk-hygiene window). A fresh
  `install-disk-hygiene.sh` left `DISK_HYGIENE_TENANT_STATE_DIRS` at a default path that did not exist on the test VM
  and `DISK_HYGIENE_CONTROL_PLANE_REPOS` empty, so the timer kept neither the per-tenant previous release nor the
  control-plane rollback image until an operator set both by hand. The installer now appends an active line for each
  key to `/etc/rpg-mmo/disk-hygiene.env` when the file has none, and never changes an active line (an empty value
  included). The value is the new option `--tenant-state-dirs <dirs>` / `--control-plane-repos <repos>` or, without it,
  what is detected: every existing directory holding `tenants.tsv` (this deploy tree, `tenant-backup.env`,
  `/opt/rpg-mmo/deploy/tenant/state`, runner checkouts under `/home`), and the repository of the `control-plane`
  container of the `hp-control-plane` compose project (read-only `docker ps -a`). It prints what it chose and why
  nothing was chosen, and `--dry-run` writes nothing. `rpg-disk-hygiene` also (1) prunes the rootless runner daemons
  (`DISK_HYGIENE_ROOTLESS_USERS`) with `image prune -a` for images unused longer than the new
  `DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS` (24; `0` = dangling only), then the capped build cache, only while no
  `Runner.Worker` process runs (re-checked per daemon, fail closed, never a volume); (2) keeps the rollback image of an
  in-use image in every other repository, like the CD images, and `DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS` now defaults
  to 1 (was 7). New summary keys: `unused_images_kept_rollback`, `rootless_skipped_busy` and `rootless_pruned`
  (`rootless_would_prune` in dry run). Tests: `tests/test_disk_hygiene_install.py` (detection, option, never-overwrite,
  dry run) and `tests/test_disk_hygiene.py` (rootless gate, rollback keep). Docs: `RUNBOOK-CLOUD-VM.md` "Disk hygiene
  (timer)" and `host/disk-hygiene.env.example`. Installing or applying on the VM stays a human-gated step.

### Added
- A gated CD host-maintenance job and the `rpg-host-maint` wrapper for installing host scripts and pruning
  superseded CD images after deployment. The operator sets the repository variable `HOST_MAINT_ENABLED=true` after the
  one-time root installation; details and exit codes are in `RUNBOOK-CLOUD-VM.md`.
- Drill record `docs/drills/2026-12-26-vm-disk-capacity.md`: second and third windows. Second: the disk was full
  after a failed CD build. disk-hygiene was installed from `b1c4faeb` and the system-daemon build cache of the failed
  build pruned (2.877 GB), taking free space from 0.41 GiB to 3.21 GiB. The queue could not drain under the old
  `ci-runner-gate`. Third: runners drained by removing their GitHub label. The rootless prune with the anonymous volume
  prune, a rootless `system prune -a` and the CI caches took free space to 11.81 GiB (76%): the 10 GB target is met.
  Follow-ups: CD does not install disk-hygiene; install the current gate.
- Disk hygiene rootless anonymous-volume prune and drained-CI window (s34 vm-disk-capacity). `rpg-disk-hygiene
  --apply` now also runs `docker volume prune -f` WITHOUT `-a`/`--all` on each idle rootless runner daemon, between the
  image and the build cache prune: unused anonymous volumes only, named volumes such as buildx builder state stay. It
  runs only when `docker version` of that rootless daemon reports a server major version >= 23 (an older or unreadable
  version skips it and counts `rootless_volume_prune_skipped_old`) and sets `DOCKER_API_VERSION=1.42` in that one call's
  env, overriding any inherited value, because below API 1.42 the daemon adds `all=true` and would prune named volumes
  too (an older server rejects the request: a failed step, nothing pruned). Never on the system daemon, never in a dry
  run, a failure counts as a failed step. New summary keys `rootless_volumes_pruned` (`rootless_volumes_would_prune` in
  dry run) and `rootless_volume_prune_skipped_old`, appended at the end of the line. The rootless step is unchanged
  otherwise: it still runs only while no `Runner.Worker` process exists. A low-disk fence-and-prune that would stop the
  runner listeners to get that window was considered and dropped, because a runner listener cannot refuse jobs locally
  and stopping its unit cancels a job it just accepted (the same race exists in `ci-runner-gate`); a label-based
  acceptance block through the GitHub API is a follow-up. Tests: `tests/test_disk_hygiene.py` (no `-a`, never the
  system daemon, API pin with an inherited `1.41`, rejected pinned request, Docker 23 gate, unreadable version, dry run,
  failing prune, image prune `-a` with 24h, empty `DISK_HYGIENE_HOLD_FILES` disables the hold check). Docs:
  `RUNBOOK-CLOUD-VM.md` "Rootless runner daemons" with the drained-CI window sequence (deploy hold 30+ min ahead, no
  `Runner.Worker`, dry run and apply through `systemd-run` with `-E DISK_HYGIENE_HOLD_FILES=`, clear the hold, confirm
  the gate restarted the runners), `host/disk-hygiene.env.example`.
- Drill record `docs/drills/2026-12-25-disk-hygiene-apply.md`: the s31 disk hygiene follow-up installed and run once with
  `--apply` on the cloud test VM after a dry run and a keep-set gate (2 CD images removed, step failures 0, about
  103 MiB freed, disk still at 90%), plus the capacity and CI flake follow-ups.
- Disk hygiene gaps (s31, test VM at 3.45 GiB free of 47.39 with a 2.9 GB build cache and 3.8 GB of unused tagged
  images). `rpg-disk-hygiene` builds one keep set before any image step: every image a container uses, each tenant's
  current and previous release (`DISK_HYGIENE_TENANT_STATE_DIRS`, read as data) and, per
  `DISK_HYGIENE_CONTROL_PLANE_REPOS` repository (empty by default; set it on a host running `hp-control-plane`), the
  image in use and its rollback image. The CD-image, unused-image and dangling steps skip that set, an unreadable
  tenant state fails closed (`tenant_state_failed=1`), and the dangling step removes by ID instead of the bulk prune
  when the set holds an untagged ID. The summary reports `disk_alert=ok|low|unknown` against `DISK_HYGIENE_ALERT_MIN_FREE`
  (5G) and `DISK_HYGIENE_ALERT_MAX_USE_PCT` (90); an `--apply` run that leaves the disk low exits 4, the unit gains
  `OnFailure=rpg-notify-failure@%n.service`, and `DISK_HYGIENE_TEXTFILE` writes optional node-exporter textfile
  metrics. `DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS` defaults to 7. New read-only `rpg-disk-hygiene-probe` reports the
  timer install state, the last result, `df` and a depth-3 `du` breakdown of each home's `.local` (names and sizes
  only, regenerable caches marked). Tests: `tests/test_disk_hygiene.py` (Linux-only, run in WSL on Windows). Docs:
  `RUNBOOK-CLOUD-VM.md` "Disk hygiene (timer)", including the operator procedure and the limitation that
  `aws/bootstrap/templates/disk-hygiene.env.example` is a second env copy without the new keys (follow-up).
  Installing or applying on the VM stays a human-gated step.

### Fixed
- Rootless runner pruning now runs for both `--scope all` and `--scope cd`, fixing CD summaries that reported
  `rootless_daemons=0` because the rootless step was inside the all-scope block. The busy check is per configured
  rootless user (`pgrep -u <user> -x Runner.Worker`), fails closed on errors, and is repeated immediately before each
  daemon prune; a busy runner no longer blocks pruning on a different idle user's daemon. Unset
  `DISK_HYGIENE_ROOTLESS_USERS` still defaults to `ghrunner`, so a commented env line is sufficient. Existing keep
  rules remain: `image prune -a` uses `DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS` (default 24; `0` means dangling only),
  does not remove images used by containers, and build cache and supported anonymous-volume pruning remain. Docs:
  `RUNBOOK-CLOUD-VM.md` and `host/disk-hygiene.env.example`.
- `rpg-host-maint install` refused a source checkout made under the Ubuntu default umask `0002` with user-private
  groups (CD run 51934422101, job "Host disk maintenance", exit `2`: `source is writable by group or others`). The
  checkout and its `.git` were `775`. Other-write is still always refused. Group-write is now accepted only on an
  entry the source account owns whose group is that account's user-private group: the account's primary gid, a group
  of the same name with no members, no other account's primary gid, and neither gha-runner's gid nor one of its
  groups. Root-owned ancestors and the configuration stay strict, the gha-runner write-access check still runs, the
  group verdict is computed once and only when an entry is group-writable, and any account lookup failure refuses
  with exit `2`. `stat` now reads `%u %g %a`. The wrapper never updates itself: the fix reaches a host only through
  the human-gated `install-disk-hygiene.sh` setup. Tests: `tests/test_host_maint.py`. Docs: `RUNBOOK-CLOUD-VM.md`
  "CD host maintenance".
- CD runs `rpg-host-maint prune` before the "Check free disk space" step when `HOST_MAINT_ENABLED` is `true`, so a
  host below `CD_MIN_FREE_GB` can recover without first needing a green deploy. The prune keeps the disk-hygiene
  keep rules (in-use and rollback images, operator settings and deploy holds).
- Host disk retention (s23 p6, dry-run item 1.4, `HostRootFilesystemUsageHigh`). `rpg-disk-hygiene` gains an
  unused-image step for repositories outside `DISK_HYGIENE_IMAGE_REPOS`: keyed on image ID, it never removes an
  image any container uses in any state, keeps the newest `DISK_HYGIENE_UNUSED_IMAGE_KEEP` (1) IDs per repository and
  every ID younger than `DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS` (14; `0` disables), skips `DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS`,
  and removes by `<repo>:<tag>` without force (never an all-images prune). Both modes estimate the bytes freed
  (images, build cache, journal, container logs, runner dirs); a dry run prints a `would free about` line (the images
  part is an upper bound) and the summary gains `unused_images_*` and `est_*` keys. Docs: `RUNBOOK-CLOUD-VM.md`
  "Disk hygiene (timer)". Updating the installed script on a host stays a human-gated operator step.
- Disk hygiene build-cache estimate (s23 p6, review fix). `est_build_cache` is now the sum of the sizes of the
  reclaimable records of `docker buildx du --filter until=<age>`; buildx prints no `Reclaimable:`/`Total:` summary
  when a filter is set, so the earlier read of that line always gave `?` on a real host. A missing header or an
  unparsable row still gives `?`. Real buildx marks a shared record with a trailing `*` on SIZE (`1.2GB*`): the
  `*` is stripped and the record counted in full (upper bound, like images), and the go-units sizes up to `YB` are
  read. `est_*` sizes below 1 GiB print in M with one decimal (`4.8M`) instead of `0.0G`. The runbook states that the build-cache part ignores the `BUILD_CACHE_MAX` cap, and
  that `unused_images_removed` counts (repository, ID) pairs, so an ID that keeps a tag elsewhere is only untagged.
- Tenant tree unification (s23 p6, drill findings F3, F1, F4). The runner tree (control plane, `/srv/hosting-tenants`
  by default) and the operator tree now share one host variable, `TENANT_PLATFORM_DIR` (absolute path of the runner
  tree's `backend/deploy`; unset keeps the old behaviour).
  - Tenant watch (3.8, F3): `tenant-watch` and `tenant-scrape` also mount `<runner-tree>/tenant/watch` at
    `/watch-platform`; the probe and `prometheus-tenant.yaml` read both directories and probe a tenant id once.
    `tenant.sh check` counts the runner registry, requires the `/watch-platform` mount of the running watch
    (`NOT READY` otherwise), and `--json` gains `platform_tenants`. `.env.example` documents the key.
  - Nightly backup (5.2, F1): `backup-tenants.sh` and `rpg-tenant-backup.service` also read the runner registry when
    `TENANT_PLATFORM_DIR` is set in `/etc/rpg-mmo/tenant-backup.env`, each tenant with its own tree's state dir and age
    identity (`TENANT_PLATFORM_SECRETS_IDENTITY` overrides the default); an id in both trees is refused for that id
    only. Both keys are on the env-file allowlist.
  - Nakama TLS log line (3.7b, F4): the tenant entrypoint prints `nakama: TLS ON for :7350 ...` again; Nakama's own
    `SSL mode enabled` line stays. A container started before the fix prints only the latter until its next start.
  - Docs: `PILOT-ONBOARDING.md` steps 3.7, 3.8, 5.1, 5.2 (and the F1/F3/F4 rows), `TENANTS.md`, `MONITORING.md`,
    `DISASTER-RECOVERY.md`. Setting the key, recreating the watch profile and starting the backup unit on a host are
    human-gated operator steps; the drill record rows stay as recorded.
- P6 pilot onboarding dry run (s22). New run record `docs/drills/2026-12-25-p6-pilot-dry-run.md` (32 rows: 18 PASS,
  8 FAIL, 6 NOT_RUN; a throwaway org and stack created, the stack sealed-smoked, stopped and deleted through the
  control plane on the cloud test VM; the org remains, there is no org delete API). `docs/PILOT-ONBOARDING.md` corrected from findings F1-F15: control plane path beside
  the shell path (`createTenant`, `createStack`, `deleteStack`, `409 no-host-capacity`, budget gate), the backup
  and tenant-watch registry split between the runner and operator trees, the hostless `GAMESERVER_PUBLIC_ADDR` on a
  control plane stack, the encrypted secret store in the negative test and the key reveal, the Nakama `SSL mode
  enabled` log line, the stale "no export verb", "no purge verb" and "Hub predates PR #17" statements, and the rule
  that a test org stays (no org delete API). Known code gaps are marked as limitations in the steps, not fixed
  here. Docs only.
- Hygiene follow-ups to the tenant backup and restore docs (s22 s8). `docs/TENANTS.md`: the restore smoke snippet now
  reads secrets from the encrypted store (`tenant_secrets_load` / `tenant_secret_get`) instead of `tenant_env_get`, and
  a new subsection describes restoring a backup set into a different tenant id through a staging S3 base (not drilled).
  `db/redis-restore.sh`: the closing note no longer says servers must be re-registered by hand; G1 is fixed and game
  servers re-register on their heartbeat. Two stale "not deployed or drilled" sentences in this file (alert path for
  additional tenant hosts, host-down probe) now point to the alert coverage drill record
  (`docs/drills/2026-12-23-alert-coverage.md`). Docs only.
- Tenant recreate after an overlay change (s20). On 2026-12-25 the tenant `bklaunch` crash-looped after a plain
  stop/start. Its containers predated `f7f290ad`, which added the `REDIS_PASSWORD` and `ANALYTICS_PLAYER_KEY` mounts.
  The refreshed, bind-mounted `tenant/tenant-secret-entrypoint.sh` then failed closed on the missing files. Two fixes:
  - `tenant/tenant-secret-entrypoint.sh` tolerates old mounts for the analytics-only secrets. When the file is not
    mounted, it prints a warning that names the key and the fix, then starts with analytics disabled. Every other
    secret, and a symlinked or unreadable analytics file, still fails closed (`tests/tenant/entrypoint_compat_test.sh`).
  - `host/sync-tenant-tree.sh` compares the compose files a tenant loads (`docker-compose.yml`, `docker-compose.tls.yml`,
    `tenant/compose.*.yml`) and the entrypoint before and after `--apply`. When they changed, it runs
    `tenant/tenant.sh start <id> --apply` (`docker compose up -d`) for each running tenant as `--owner`; compose recreates a
    container only when its config changed, so an entrypoint-only change recreates nothing. A failed list, inspect or start
    exits 5. `--no-recreate` prints the commands instead (`tests/tenant/sync_tree_test.sh`, `docs/RUNBOOK-CLOUD-VM.md`
    section 15).
    `tests/tenant/tenant_test.sh` now also runs `sync_tree_test.sh`, so CI covers it.

### Added
- S13 platform gaps: root-owned tenant backup wrapper `/usr/local/sbin/rpg-tenant-backup` with a single sudoers rule
  (`templates/sudoers-tenant-backup`: the deploy account may run only `--apply --tenant <id>` as root), a
  `tenant-backup` bootstrap phase and a root-only env-file loader. The backup root stays root 0700 and the offsite
  config root-only 0600. Covered by `tests/test_sudoers_backup.py` and `tests/tenant/backup_test.sh`; live apply
  recorded in `docs/drills/2026-12-23-backup-sudo.md`.
- S13 platform gaps: `host/sync-tenant-tree.sh` brings the operator tenant tree and the platform tenant tree onto one
  registry, so the allocator and preflight see the same port slots (`tests/tenant/sync_tree_test.sh`, runbook section
  in `docs/RUNBOOK-CLOUD-VM.md`, drill `docs/drills/2026-12-23-tenant-preflight.md`).
- Per-tenant `ANALYTICS_PLAYER_KEY` for the analytics export (ADR 0004): 32 random bytes as 64 lowercase hex, generated by `provision --apply` into the age-encrypted tenant store under its own secret class `analytics`, never printed, and masked by the log redactors. It is published as a read-only 0400 tmpfs runtime file and mounted into `nakama`, `gameserver-dotnet` and `gameserver-dotnet-map02`. A legacy store without the key runs with analytics disabled (empty runtime file); a malformed or empty stored value is refused at start, deploy, rotate and migrate. `purge` deletes the key with the retired store. `docs/TENANTS.md` section "Analytics events export (ADR 0004)".
- `tenant.sh secrets-migrate <id>|--all` adds the key to existing live and retired stores (dry run, `--apply`, idempotent); the services pick it up on the next start or deploy. The dry run now decrypts an existing store and needs the age identity.
- The `nakama` service (`docker-compose.yml` and the tenant Compose files) passes `REDIS_ADDR`, `REDIS_PASSWORD`, `ANALYTICS_PLAYER_KEY` and `ANALYTICS_STREAM_MAXLEN` to the plugin as `--runtime.env` flags; the tenant entrypoint reads the password and the key from runtime secret files.
- Game server services (compose gameserver-dotnet and gameserver-dotnet-map02, agones/fleet-map-dotnet-dev.yaml, k8s/app/50-fleet-map.yaml, k8s/app/60-fleet-dungeon.yaml) pass ANALYTICS_PLAYER_KEY (secret, optional) and ANALYTICS_STREAM_MAXLEN (optional) for the events:analytics export (ADR 0004); unset key = analytics disabled.
- Closed verb `tenant.sh read-analytics-events <id> <after> <count>` (`tenant/analytics-tenant.sh`): read-only `XRANGE` of `events:analytics` in the tenant's Redis container, no consumer group, exactly three arguments (`after` `^[0-9]+-[0-9]+$`, `0-0` first; `count` 1..200). It prints `cuvara-analytics-read/1`, `first_id`, `last_id`, `entry` lines and `end`, at most 1 MiB, and exits 0 only after `end`; any malformed reply fails closed. `TENANT_ANALYTICS_TIMEOUT` (1..60 s, default 10) bounds it.
- Tests: `tests/tenant/analytics_test.sh` (26 cases: arguments, output format, empty stream, trimmed range, cap, fail-closed replies), run by `tenant_test.sh`; new key cases in `secrets_test.sh`, `rotate_test.sh` and `purge_test.sh`.
- `deploy-hold.sh set --owner <o> --task <t> --expires <UTC ISO> [--note <n>] [--as <user>]` writes the hold file exclusively (refuses an existing hold, an invalid or past expiry and multi-line values), starts `ci-runner-gate.service` at once with `sudo -n systemctl start --no-block` (a failed trigger is a warning; the timer still runs within 20 s) and prints `hold_file=` and `runner_worker_running=yes|no|unknown` with a warning when a Worker may still run. `--as <user>` writes the file through `sudo -n -u <user>` (for example `gha-runner`) while the trigger runs as the caller. With no argument the script keeps its CD check output unchanged. Documented in `docs/RUNBOOK-CLOUD-VM.md` "Measurement deploy hold". Test: `tests/ci_runner_gate_test.sh`.
- Tenant monitoring now uses the P3 `.targets` registry to generate per-tenant
  file_sd JSON and a host-networked Prometheus agent (`tenant-scrape`) that
  filters the gateway, game-server and Nakama allowlist before remote-writing
  to LGTM. The agent, retention flags, loopback-only path, cardinality budget,
  and human-gated VM checks are documented in `docs/MONITORING.md`.
- `tenant_watch_register` / `tenant_watch_unregister` write and remove
  `<tenant>.json` file_sd files from the same `.targets` registry, which now
  includes Nakama and standard-tier `gameserver-map02`. `tenant-watch.sh`
  accepts those services; `tests/tenant/watch_test.sh` covers generation,
  validation and lifecycle cleanup. `docs/TENANTS.md` documents the registry.

### Changed
- S17 followups: the tenant runtime root default is per account, `/dev/shm/rpg-mmo-tenants-<uid>`, so another
  account's leftover root cannot refuse provisioning (an explicit `TENANT_RUNTIME_DIR` is unchanged). A caller-owned
  legacy `/dev/shm/rpg-mmo-tenants/<id>` is moved by `tenant.sh start <id> --apply` and cleaned by stop, deprovision
  and purge; deploy, rotate and restore refuse while a container still mounts it. Upgrade steps: `docs/TENANTS.md`.
  `TENANT_RUNTIME_DEFAULT_PREFIX` is a test seam only.
- S13 platform gaps: the `rpg-lgtm` healthcheck also requires Prometheus readiness (`/-/ready`) next to the Grafana
  health check; `docs/RUNBOOK-CLOUD-VM.md` documents the unhealthy-lgtm restart step (`tests/test_monitoring_config.py`).
- S13 platform gaps: `host/disk-hygiene.sh` keeps the last N images by ID together with the running and rollback
  images, prunes buildx `docker-container` builder caches on the system and rootless daemons, truncates container
  json logs above `CONTAINER_LOG_MAX` and ages runner `_diag` separately. `host/install-disk-hygiene.sh` caps journald
  at 200M and Docker json-file logs (50m x 3, applies to containers created after the next dockerd restart). The
  timer runs twice daily. Covered by `tests/test_disk_hygiene.py` and `tests/test_disk_hygiene_install.py`; apply
  recorded in `docs/drills/2026-12-24-vm-disk-retention.md`.
- S13 platform gaps: root may use the deploy account's 0600 tenant identity; a non-root operator may use only an
  identity it owns. `tests/tenant/secrets_test.sh` pins both rules and runs with the real `id`/`stat` even under the
  fake-root shim of `tests/tenant/tenant_test.sh`.
- `rotate <id> redis` now also recreates `nakama`, which holds the Redis password for the analytics emitter. `rotate <id> analytics` is refused (exit 2): there is no rotation class for the pseudonym key in v0, and erasure is `purge`.
- `docs/K3S.md` gains the section "MVP deploy path (recorded 2026-12-23)": the MVP deploy path is docker compose (`DEPLOY_MODE=containers`), k3s/Agones is post-MVP, no cluster exists so no `k8s/verify` run or Agones allocation exists at develop `fe029dd4`, the `dev` and `staging` `DEPLOY_MODE=k8s` variables are stale (edit is a human gate), the offline CI contract jobs stay valid, and the steps for a first cluster run are listed. `k8s/README.md`, `k8s/verify/README.md` and the root `README.md` point to or state this. No cluster was created or changed.
- Alert path for additional tenant hosts is decided and documented (gap 3 of `docs/drills/2026-12-15-alert-webhook-coverage.md`): each additional tenant host runs the platform `monitoring` and `tenant-watch` profiles with its own Alertmanager on the same Discord webhook secret, host down of an additional host is detected by the hosting-platform control plane SSH prober with `ONCALL_WEBHOOK_URL` set to the test VM's Alertmanager, and the external GitHub probe covers the host that runs the control plane (if the test VM is down only the GitHub probe pages). `docs/TENANTS.md` ("Additional tenant hosts") and `docs/MONITORING.md` ("Host-down coverage split") state it; `docs/ONCALL.md` host-down row and limits, `docs/RUNBOOK-CLOUD-VM.md` and `docs/PILOT-ONBOARDING.md` (step 1.4 probe and drill, the K1 and state tables) follow. `docs/PILOT-ONBOARDING.md` step 3.8 now makes starting the tenant watch a required step, with `tenant.sh check` output and a `docker ps` line as its evidence. Live state since then: see the alert coverage drill entry (`docs/drills/2026-12-23-alert-coverage.md`), which also lists what stays open (`ONCALL_WEBHOOK_URL` unset, SSH host prober unconfigured, no additional tenant host yet).
- Fix round for the tenant scrape: platform alert rules in `monitoring/alerts.yaml` that tenant series could reach (`GatewayTargetDown`, `GameServerTargetDown`, `GameServerMapTargetDown`, `GameServerTickOverrun`, `NakamaRewardsNotLanding`, `NakamaRewardPathSilent`, `GatewayRedisUnreachable`) now select `tenant=""`, so remote-written tenant series cannot mask a dead platform target or feed the platform overrun ratio; `alerts_test.yaml` gains cases (promtool not run locally). `tenant/purge-state.py` also purges `watch/<id>.json`. `tests/tenant/tenant_test.sh` runs `watch_test.sh`. `tests/test_monitoring_config.py` expects the explicit retention flags and covers the retention overrides. `docs/MONITORING.md` and `docs/TENANTS.md` state why the tenant job lives in `prometheus-tenant.yaml`, the `PROMETHEUS_BIND` requirement, the 127.0.0.1:19190 listener and the upgrade/restart behaviour of the watch files.
- Offsite database dump retention is 35 days (`db_dumps_offsite`, StudioHub `docs/retention.md`): `db/offsite-backup.sh` defaults `OFFSITE_RETENTION_DAYS` to 35 (was 30), and `docs/DISASTER-RECOVERY.md` documents `OFFSITE_PRUNE_MODE=lifecycle` with `OFFSITE_RETENTION_DAYS=35` for Variant B instead of `36500` (still accepted, superseded). `docs/RUNBOOK-CLOUD-VM.md` section 8 points to the new settings. The cloud test VM's `/etc/rpg-mmo/offsite.env` still needs the operator migration steps.

### Fixed
- S17 followups: the aws bootstrap now installs the journald drop-in and merges the docker `daemon.json` log caps from
  `host/install-disk-hygiene.sh`; previously a fresh VM lost them.
- S17 followups (docs): `docs/RUNBOOK-CLOUD-VM.md` states the real `rpg-lgtm` healthcheck coverage (Grafana and
  Prometheus only; a dead Loki or OTLP receiver does not turn it unhealthy), how to check those by hand, and the
  recovery when a slow lgtm start fails `alloy`. `docs/PILOT-ONBOARDING.md` preflight names the real
  `sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe` probe. The disk-retention drill record units are
  corrected (GiB/GB).
- S13 platform gaps: the tenant port allocator skips slots whose ports are held live by another tenant tree, so a
  platform stack create no longer fails isolation preflight check 3 on a shared host. The non-root provision precheck
  probes only the chown it needs (`sudo -n -l /usr/bin/chown 65532:65532 -- ...`) instead of `sudo -n true`.
  Regression cases in `tests/tenant/tenant_test.sh`, `tests/tenant/secrets_test.sh` and
  `tests/test_tenant_watch_registration.py` (whose sudo double now answers the `-l` precheck and pins its refusal).
- S13 platform gaps: `monitoring/tenant-watch.sh` retries a failed run instead of exiting, so `rpg-tenant-watch`
  survives a transient failure such as a full disk (`tests/tenant/watch_test.sh`); the runbook documents its restart.
  Drill: `docs/drills/2026-12-24-tenant-watch-restart.md`.
- S13 platform gaps: drill `docs/drills/2026-12-24-node-exporter-textfile.md` records recreating `rpg-node-exporter`
  from the current compose so its textfile mount and `rpg_tenant_probe_up` reach Prometheus (no compose change needed).
- `host/burn-in-analyze.py` output is now reproducible: containers that disappear in the same interval are listed in name order. They were listed in set order, which follows Python's string hash randomisation, so two runs on the same log printed the same verdict with the events in a different order. A test covers the order.
- Burn-in R2 no longer reads a false PASS from stale `cd.yml` runs: `host/burn-in-analyze.py` built each deploy window as `[createdAt, updatedAt + grace]`, but GitHub moves `updatedAt` when it expires logs or artifacts, so 89 runs created 2026-09-07..2026-12-16 (updated 2026-12-21..2026-12-24) became windows of about 100 days that covered the whole seven-day window and made every event PLANNED. A run longer than the new `--max-deploy-run-hours` (default 6, must be finite and > 0, else exit 2) now gives no window and is listed in `information.rejected_deploy_runs` (`id`, `start`, `end`, `reason` `exceeds_max_run`) when it would have overlapped the analysis window. The fix can only remove planned windows. Regression tests in `tests/test_burn_in_analyze.py`.
- CI runner gate race: `host/ci-runner-gate` paused the runners only when no `Runner.Worker` ran, so a job picked up seconds after a measurement hold was set (hosting-platform run 51313156841, picked 1 s after the g1-retry hold) ran for the whole measurement window. Now each idle `actions.runner.Cuvara.cuvara-vm-*` unit is stopped at once, a runner with its own Worker is never stopped (stopping the unit cancels the running job: actions/runner `RunnerService.js` `gracefulShutdown` SIGINT, `JobDispatcher.ShutdownAsync` cancels the job, commit `55f52e57985a`) and is stopped about 1 s after its Worker exits, polling every `CI_RUNNER_GATE_POLL` s up to `CI_RUNNER_GATE_MAX_WAIT` s. Unattributable Workers, `pgrep` errors and empty runner directories fail closed. The gate prints `runner_worker_running=`, and the G1 CPU-shapes drivers wait for no Worker before their first gate check (post-data tooling fix, recorded data unchanged). Regression test: `tests/ci_runner_gate_test.sh` (stubbed systemctl, pgrep, logger and sleep; hold with a Worker running, hold idle, hold cleared, `deploy-hold.sh set`). Rollout: the next normal bootstrap/deploy installs the gate; nothing was applied to a host.
- The tenant runtime-secret entrypoint (`tenant/tenant-secret-entrypoint.sh`, `nakama` wrapper) now forwards the same four optional matchmaking flags as the shared `docker-compose.yml` (`--runtime.env MATCHMAKING_CONTENT=...`, `--runtime.env MATCHMAKING_TICKET_TTL=...`, `--matchmaker.interval_sec`, `--matchmaker.max_intervals`), each only when its variable is non-empty, keeping the tenant drift check in `tests/tenant/secrets_test.sh` green.
- CI fix for the tenant scrape (PR 646, job "Test deploy contracts offline"): `.env.example` gains `TENANT_SCRAPE_CPU_LIMIT=0.5` and `TENANT_SCRAPE_MEM_LIMIT=256M` (the `tenant-scrape` Compose fallbacks; `test_resource_limits`), `docs/MONITORING.md` gains the `tenant-scrape` row in "Canonical service values" and names the new limit keys (`test_service_labels`), and `tests/test_tenant_watch_registration.py` expects the new registry output (Nakama line, `gameserver-map02` for the standard tier, mode 644 `<tenant>.json` file_sd file present after start and absent after stop and deprovision) instead of the old two-line `.targets`.
- Burn-in R4 no longer prints a false FAIL before END: `host/burn-in-analyze.py` used to close the last backup interval at the future analysis end, so the pre-registered window analysed on 2026-12-21 read R4 FAIL (`max_interval_hours` 94.68) with the last completion at 03:21Z on 2026-12-20. Before the analysis end the open tail now ends at the last snapshot, R4 is INCOMPLETE unless an interval already observed exceeds 26 h, and the R3 gap list uses the same horizon; after the end the rule is unchanged. Regression tests in `tests/test_burn_in_analyze.py`; found in phase 2 and recorded in `../docs/measurements/2026-12-17-burn-in.md` section 9.7.
- `tenant/provision-tenant.sh --apply` runs the `sudo -n true` preflight for every non-root operator, not only with TLS on: runtime secret files are chowned to 65532 with `sudo -n` at start, deploy and rotate whatever the TLS setting, so a `--no-tls` non-root provision without sudo now refuses before any state is written. `tests/tenant/tenant_test.sh` covers the refusal (and root `--no-tls` still provisioning without sudo). `docs/TENANTS.md` says the 2026-12-20 drill covered the pre-file-delivery implementation and points to the file-delivery re-drill recorded in `docs/drills/`.
- Tenant start/stop plans print consistent Compose commands: start includes its non-secret runtime path export, stop omits it, and isolation preflight rejects before decryption or runtime file creation. Lifecycle tests cover the output and transient runtime writes; the secret suite checks the duplicated Nakama/Redis startup flag lists against shared Compose with deliberate drift controls. The tenant design contract now describes file delivery and the remaining in-memory process-argv exposure.
- Tenant-only secret file delivery closes the Docker `config.v2.json` residual: `compose.runtime-secrets.yml` removes secret environment entries and inline startup arguments, mounts only each service's required 0400 files from an operator-owned 0700 tmpfs directory, and uses native file settings or `tenant-secret-entrypoint.sh`. Compose receives no decrypted values; stop, deprovision and purge remove runtime files, while failed operations preserve mounted files. Rotation atomically replaces files before recreation, skips rollback recreation when the forward path never reached it, and leaves a running stack intact when runtime preparation fails. TLS preparation publishes the key before the certificate. Compose >= 2.24.4 is required; run `tenant.sh start <id> --apply` once to recreate every legacy container before relying on secret-free Docker metadata. Offline coverage includes merged configuration audits (or explicitly labelled `NOT_AVAILABLE` argument checks), runtime permissions, unsafe paths, cleanup, rotation and rollback; the new delivery path awaits the separate verification session and live drill.
- `tenant/prune-retired.sh` now prunes each retired `state/retired/<id>.secrets.age` store with its env file (or by the store's own age when no env remains), records the removal in the tombstone, and keeps dry-run, registry and invalid-entry safeguards.
- AWS portability review fixes: pin a plain AMI ID from SSM only on first create and reuse the existing test instance image on updates, retaining instances on replacement; require a private monthly budget limit with percentage notifications; create the SSM DHMC role; pass `bootstrap/user-data.yaml` as EC2 UserData; wait for imported keys; reconcile stale tagged self-hairpin rules and propagate AWS errors. Inventory redacts the old account ID, rehearsal commands use the repository root, host-reference scanning covers both runners and status/StudioHub files, burn-in windows default to empty until operator approval, and the captured hp-deploy sudoers permission is documented. Validation and linting do not prove a second-account migration.
- Retention follow-ups: `tenant/prune-retired.sh` also prunes retired TLS certificate directories `state/retired/<id>.tls` with the same 30-day rule (`TENANT_RETIRED_ENV_DAYS`/`--days`, dry run by default, `--apply` deletes, registered tenants and tenants with a live env file or `state/tls/<id>` are kept) and prints a separate `retired TLS directories:` summary line; `deprovision --apply` touches the retired TLS directory so its window starts at deprovision. `tests/tenant/prune_retired_test.sh` adds four TLS cases and skips only the mode-600 and symlink assertions off Linux (Git Bash/NTFS) with a printed reason; Linux runs them in full. `docs/TENANTS.md`, `DISASTER-RECOVERY.md`, `ONCALL.md` and `PILOT-ONBOARDING.md` install `RPG_DEPLOY_DIR` through a systemd drop-in (`systemctl edit`) instead of editing the shipped unit line, including for `rpg-tenant-retired-prune.service`. `docs/STATUS-PAGE.md` and `status/README.md` describe `status/run.sh --incident-post`/`--incident-clear` (no inventory) as the primary incident-banner procedure, matching `status/provision.py`, with the UI as the alternative.
- Offsite and retired-env retention review follow-ups: `db/offsite-backup.sh` keep-min counts only complete sets (with `manifest.txt`, one `s3 ls --recursive`), so incomplete sets left by failed uploads no longer take protected slots; the lifecycle check maps an empty-string rule prefix (whole-bucket rule) to `None` in its query, so `read` no longer shifts the fields and warns about a covering rule; lifecycle mode skips the keep-min listing it never uses. `systemd/rpg-tenant-retired-prune.timer` runs at 05:30 UTC (was host-local time). `provision --reuse-secrets` names the pruned-env tombstone when it refuses, and `docs/TENANTS.md` says a pruned tenant id needs `purge` before a fresh provision.
- Burn-in analysis detects starts after Docker resets `RestartCount`, reports and ignores operator windows longer than 2 h, treats unfinished smoke runs as INCOMPLETE, and retains snapshots with invalid individual container entries. The collector replaces rejected names with stable redacted names. The pre-registration requires START outside 08:00-18:00 UTC, waits at least 30 min after END for phase 2, and distinguishes the VM's observed backup timer override from the DR documentation.
- Burn-in analysis skips failed Docker collections while preserving container history and host reboot checks, reports pre-existing OOM flags as information, and counts subsequent OOM transitions once. The collector retries inspect races once and requests UTC service timestamps on hosts in any timezone. Regression tests cover collection gaps, partial inspect output, OOM transitions, non-UTC hosts and the timer-phase coverage tolerance; the record and runbook also use privileged log reads.

### Added
- Tenant backup timer installed on the launch host (2026-12-22/23, `docs/drills/2026-12-23-tenant-backup-launch-host.md`): `rpg-tenant-backup.timer` and `rpg-notify-failure@.service` with `RPG_DEPLOY_DIR` drop-ins verified by `systemctl show`, root-only `/etc/rpg-mmo/tenant-backup.env` with public age recipients only; the first scheduled run (2026-12-23 04:52Z) exited 0 with a 6-object off-host set and manifest.
- Tenant restore drill at a realistic size on the launch host (2026-12-23, `docs/drills/2026-12-24-tenant-restore-realistic.md`): 14,000 synthetic accounts, 214.7 MB set, restored into a second tenant id on the same VM with the unchanged `restore-tenant.sh` and a drill-only age recipient; SMOKE=PASS, 9/9 tables equal, RTO 5 min 5 s, RPO 11 min 50 s. The planned 1.25 GB set did not fit the host disk (about 11 GB needed, 4.2 GB free).
- SGL template release asset: `.github/workflows/sgl-template-release.yml` runs on a push of `sgl-v*` tags and on `workflow_dispatch` (input `tag`). It runs `tools/sgl-template/tests/export_test.sh` with .NET 10, builds `sgl-template-<version>-contract<MAJOR.MINOR>.tar.gz` and its `.sha256` with `tools/sgl-template/release-asset.sh`, and creates the GitHub release (title `Shared.GameLogic <version>`) when missing or uploads both files with `gh release upload --clobber`. Permissions are `contents: write`, concurrency is per tag. The archive is byte-reproducible from the tag; the script refuses a tag that is not `sgl-v*` or whose `package.json` version differs. Tags pushed by `publish-shared-gamelogic.yml` with `GITHUB_TOKEN` do not trigger it, so the owner dispatches it by hand. Tests: `tools/sgl-template/tests/release_asset_test.sh` (offline) and `tests/unity_import_test.sh` (Unity batch, human gate). Docs: `tools/sgl-template/RELEASE-ASSET.md`, `docs/CICD.md`.
- Nakama matchmaking knobs in `k8s/data/nakama.yaml` (ADR-37 decision 5): four opt-in variables read from optional `nakama-config` ConfigMap keys, like `GAMES`: `MATCHMAKING_CONTENT` (`matchmaking-content`), `MATCHMAKING_TICKET_TTL` (`matchmaking-ticket-ttl`), `NAKAMA_MATCHMAKER_INTERVAL_SEC` (`matchmaker-interval-sec`) and `NAKAMA_MATCHMAKER_MAX_INTERVALS` (`matchmaker-max-intervals`). They are off by default and no value ships: without them the plugin refuses every ticket as unknown content, the ticket TTL is the plugin default (5m) and the matchmaker uses Nakama's own defaults. The plugin reads the first two only from the Nakama runtime env, so the start script passes them as `--runtime.env KEY=VALUE` flags (the other two as `--matchmaker.interval_sec` and `--matchmaker.max_intervals`), each only when non-empty. UNVERIFIED on a running Nakama 3.40.0: whether a `--runtime.env` value with commas (the content JSON) survives flag parsing; if the plugin logs a matchmaking config error at start, move it to a Nakama YAML config file. The compose `nakama` service in `docker-compose.yml` takes the same four variables from the shell or `.env` (default empty) and appends the same flags the same way. ADR-37 names no `CHAT_*` or `MODERATION_*` plugin knobs, so none were added.
- Gateway SGL compatibility flags reach the deploy manifests: `docker-compose.yml` passes `GATEWAY_REQUIRE_SGL_ID` (default `false`) and `GATEWAY_SGL_MISMATCH` (default `refuse`) to the gateway, `.env.example` documents them, and `k8s/app/40-gateway.yaml` reads the optional `gateway-config` keys `require-sgl-id` and `sgl-mismatch`. No key is shipped, so an unset key leaves the gateway defaults and no environment changes behaviour. Turning `GATEWAY_REQUIRE_SGL_ID` on in production is a human decision. `docs/README.md` lists both settings.
- Alert coverage drill on the cloud test VM, 2026-12-22 UTC (record `docs/drills/2026-12-23-alert-coverage.md`, evidence in `docs/drills/2026-12-23-alert-coverage/`; gaps 1-3 of `docs/drills/2026-12-15-alert-webhook-coverage.md`, follow-up appended there). Live state it established: `rpg-tenant-watch` runs on the manual stack (started alone with `--no-deps`; 31 of 31 baseline containers unchanged; `tenant.sh check` exit 0, 0 registered tenants); the repository secrets `HOST_PROBE_TARGET` and `HOST_PROBE_WEBHOOK_URL` are set for `host-down-probe.yml`; one `[host-down]` and one `[host-recovered]` drill message were delivered through the real `host_probe.py` path (Discord HTTP 200 each, ids `1584958255560531974` and `1584958528374710384`). The host registry has one host and no additional tenant host. Not established, all recorded as open: `ONCALL_WEBHOOK_URL` stays unset (no private route from the control plane to Alertmanager), the SSH host prober is unconfigured, node-exporter does not yet mount the tenant-watch textfile volume (no Prometheus series), and the GitHub-run drill and first scheduled run are pending until the PR merges to `develop`.
- Host-down probe (gap 1 of `docs/drills/2026-12-15-alert-webhook-coverage.md`): `.github/workflows/host-down-probe.yml` runs on GitHub-hosted runners on a 15-minute schedule (GitHub may delay or drop scheduled runs: best effort) and `workflow_dispatch` only, with read-only `contents` permission, and runs `monitoring/host-probe/host_probe.py` (stdlib Python). The script makes a TCP connect or TLS handshake to the public gateway endpoint in repository secret `HOST_PROBE_TARGET` (mode from the optional variable `HOST_PROBE_MODE`), retries before declaring the host down, and posts `[host-down]` and `[host-recovered]` messages (one of each per outage, deduplicated through a state file kept in the Actions cache) straight to the Discord webhook in repository secret `HOST_PROBE_WEBHOOK_URL`, because Alertmanager dies with the host. It masks both secrets and prints neither. `workflow_dispatch` input `drill=true` posts one `[DRILL]` message through the real path without changing the state. Tests: `tests/test_host_down_probe.py`. Docs: `docs/MONITORING.md` "Host-down probe", `docs/ONCALL.md` "Host-down probe setup", `docs/CICD.md` workflow and secrets lists. The repository secrets were set and a drill message went through the real path afterwards: see the alert coverage drill entry (`docs/drills/2026-12-23-alert-coverage.md`).
- `tenant.sh check [--json]` and a readiness warning (gap 2 of the same drill): read-only; a host with one or more registered tenants and no running `tenant-watch` container is `Host: NOT READY` (stderr, exit 1), otherwise `Host: READY ...` (exit 0). `provision --apply` and `start --apply` run the same check afterwards and print a loud `WARNING` block when the host is not ready, without changing their exit status. Tests: `tests/test_tenant_watch_registration.py`. Docs: `docs/TENANTS.md` "Tenant watch readiness", `docs/MONITORING.md` Tenant watch, `docs/PILOT-ONBOARDING.md` step 3.8.
- `host/burn-in-analyze.py --cut <ISO>`: analyses an owner-decided shortened window from START to the cut (between START + 24 h and END). The report is labelled SHORTENED, R1 requires `floor(hours / 24)` scheduled runs (4 for 97 h; the pre-registered 7 stays for the full window), and R3 and R5 use the cut. Snapshots, completions, runs and deploys after the cut are ignored. Used once, for the phase 2 run of `burnin-20261217` on 2026-12-21 (97 h of 168 h, owner decision); the addendum for the full window runs without `--cut`. Tests in `tests/test_burn_in_analyze.py`; results in `../docs/measurements/2026-12-17-burn-in.md` section 9.
- Standard tenant tier (#566): `tenant.sh provision <id> --tier starter|standard` (default `starter`, existing tenants unchanged). A `standard` tenant runs `map_01` and `map_02` (`gameserver-dotnet`, `gameserver-dotnet-map02` from `tenant/compose.map02.yml`, plus `compose.map02-tls.yml` with TLS) in one stack and owns a 20-port block (`base+18` map_02 game UDP, `base+19` map_02 metrics); the tier is the `ports` column length in the registry row (18 or 20) and `TENANT_TIER` in the env file, and a disagreement fails with `Tenant tier mismatch`. Connection budget for the `gamestate` role limit of 20 (#565): `servers x GAMESERVER_DB_MAX_POOL_SIZE + 4 reserved <= 20` and save concurrency <= pool (starter 12, standard 20 with the defaults), checked before any state is written. `endpoint`, `deploy`, `restore`, `rotate`, `smoke`, `list` and `status` cover both services. New verb `tenant.sh tier <id> --to standard|starter [--apply]` (`tenant/tier-tenant.sh`): dry run by default; upgrade writes env keys and the row and starts no container; downgrade is refused while `map_02` has players or `player_states`/`characters` rows. The watch probe still covers `map_01` only. The loaded co-hosted run (TIER-SIZING.md 3.2 run 2) and #557 stay open: no capacity is claimed. Tests: `tests/tenant/tier_provision_test.sh`, `tests/tenant/tier_upgrade_test.sh`. Docs: `docs/TENANTS.md` "Standard tier: two map servers", `../docs/TIER-SIZING.md` 4.2.1.
- Tenant logs v0: every tenant container carries `cuvara.tenant.id`, `cuvara.tenant.stack` and `cuvara.tenant.service` labels and a bounded `local` log driver (`tenant/compose.logs.yml`, added by `tenant_compose_args` after the base, TLS and runtime TLS files and before the runtime secrets overlay, by absolute path; per-service `max-size`/`max-file` from 4m x 2 to 128m x 12, compressed, blocking delivery), sized so every service retains more than 1.5 times its 24-hour volume at the planning rates of a stack with about 200 players (math in `docs/plans/logs-host/rotation-math.md`: 2888 MiB configured payload per tenant, reserve 3.5 GiB). New read-only verb `tenant.sh logs <id> --since <RFC3339|unix> [--until ...] [--service <name>] [--max-lines N] [--max-bytes N] [--json]` (`tenant/logs-tenant.sh`, `tenant/logs-redact.py`): selects containers by project and tenant label, takes no lock and writes nothing, caps the window at 24 hours, the lines at 5000 and the bytes at 4 MiB (defaults 1000 and 1 MiB), keeps whole newest records, reads Docker without `--tail` (Docker applies it before `--since`/`--until`), parses 9-digit Docker timestamps on Python 3.10, and redacts secret-named or long tenant env file values, bearer tokens, JWTs, join tokens, authorization headers and database URL credentials. Because tenant secrets are age encrypted at rest, `tenant/logs-tenant.sh` also decrypts the tenant's `state/secrets/<id>.env.age` with the operator identity when that identity is readable (regular file, owned by the caller, no group or other permissions) and passes the plaintext to `logs-redact.py` through a pipe, so the values are masked without touching disk, argv or the environment; the result reports `secret_store` (`applied`, `unavailable` when the store could not be read so only env file and pattern redaction ran, `none` for a plaintext tenant). Redaction is pattern based, not a guarantee. Commands printed for manual use now start with `export TENANT_ID=<id>`, so env files written before tenant logs (no `TENANT_ID` key) still work with the overlay. The `tenant.sh logs` example in `docs/TENANTS.md` uses a window of at most 24 hours. Logs are host-local; rotation, not time, bounds retention. Existing tenants get the labels and driver when their containers are next recreated (`start --apply`, `deploy --apply`). Tests: `tests/tenant/labels_test.sh` and `tests/tenant/logs_test.sh`, run from `tests/tenant/tenant_test.sh`. Docs: `docs/TENANTS.md` "Logs and retention", `docs/MONITORING.md` cross-reference.
- Tenant secrets file-delivery live re-drill, 2026-12-20 at `803659a5` (record `docs/drills/2026-12-20-tenant-secrets-files.md`, harness and evidence in `docs/drills/2026-12-20-tenant-secrets-files/`): on the cloud test VM, a throwaway tenant was provisioned, started, deployed and rotated once per class (database, redis, token, nakama, client, unused, tls) with 17 smokes at 119 passed, 0 failed, 51 skipped (no `GAME_DB_URL`). Eleven plaintext audits found 0 files holding a tenant secret in Docker `config.v2.json`/`hostconfig.json`, `docker inspect` output, state, deploy directory, Compose files and host temp directories (positive controls found); runtime secrets were 17 tmpfs files, mode 0400, uid 65532. A simulated reboot (tmpfs runtime directory removed) made plain `docker start` fail closed for all 6 containers and `start --apply` recovered; a real host or Docker daemon restart was not drilled. Purge left no tenant resource or runtime directory and all 31 other containers were unchanged.
- Tenant secrets encrypted at rest with age (task `tenant-secrets`, plan `s4-e-tenant-secrets`). `tenant/secrets.sh` keeps every tenant secret (`POSTGRES_*`, `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `NAKAMA_*`, `TRANSPORT_KEY`, `GRAFANA_ADMIN_PASSWORD`, `MINIO_*`, `GAME_DB_URL`) in `tenant/state/secrets/<id>.env.age` and the TLS private key in `state/tls/<id>/tls.key.age`; the env file keeps non-secret configuration only. Container creation uses protected tmpfs files, native file settings and runtime wrappers, with no decrypted values in Compose. The age identity (`TENANT_SECRETS_IDENTITY`) must be a 0600 file of the effective user outside the deploy and state directories; `TENANT_SECRETS_RECIPIENTS_FILE` adds offline recovery recipients. `docs/TENANTS.md` has the design note (threat model, key placement, residuals) and the operator commands; `docs/DISASTER-RECOVERY.md` has "Tenant secrets in backups".
- `tenant.sh secrets-migrate (<id> | --all) [--apply]` (`tenant/secrets-migrate.sh`): idempotent, dry run by default; encrypts the secrets of live and retired plaintext tenants and their TLS key, verifies the round trip before rewriting the env file, and removes the plaintext with `shred -u` when available. `start`, `deploy` and `rotate` refuse an unmigrated tenant.
- `tenant.sh rotate <id> <database|redis|token|nakama|client|unused|tls> [--apply] [--client-release]` (`tenant/rotate-tenant.sh`): transactional rotation of one secret class with `ALTER ROLE` for `database`, recreation of the class's services, health check and smoketest with the new values, automatic rollback and a key-names-only log in `state/history/<id>.secrets.tsv`. `client` and `tls` require `--client-release`.
- Offline tests `tests/tenant/secrets_test.sh` and `tests/tenant/rotate_test.sh` (run by `tenant_test.sh`) for migration, deploy-time decryption and cleanup, rotation and rollback, and the no-plaintext-on-disk check, using real `age` when installed and `tests/tenant/fake-age.sh` otherwise; the backup, export, purge and deploy suites cover encrypted tenants.
- AWS account portability: the cloud test footprint can be rebuilt in a new AWS account and its data moved over. `aws/INVENTORY.md` records the old footprint without addresses, secrets or prices; `aws/cloudformation/footprint.yaml` recreates every inventoried resource (dedicated VPC and subnet, security groups, test instance, optional load generator, uploader role and instance profile, offsite bucket with versioning, encryption, lifecycle and Block Public Access, key pair, budget, Default Host Management) with all account-specific values as parameters and no state file; `aws/scripts/` validates and deploys it (`validate.sh`; `deploy-footprint.sh`, a dry run by default, with optional `--enable-eip`, `--enable-loadgen`, `--public-key-file`, `--bucket-suffix`, `--key-pair-name` and `--instance-type` that never print the admin CIDR, budget email or public key; `inventory.sh`) and adds the UDP 9230 self-hairpin rule (`add-self-hairpin.sh`). `aws/bootstrap/` (`bootstrap.sh`, dry run by default, cloud-init, env and compose templates, the captured host scripts `ci-runner-fence`, `ci-runner-gate` and `rpg-hold-check`, `OPERATOR-STEPS.md` for what only a person can do, and a container rehearsal) plus the missing systemd units in `systemd/` rebuild the host from a fresh Ubuntu 24.04 VM. `docs/AWS-ACCOUNT-MOVE.md` is the data migration runbook (final offsite backup, bucket-to-bucket copy of the encrypted objects with nothing decrypted, restore with the existing scripts, StudioHub libSQL and control-plane PostgreSQL databases, R8 restore spot-check, a 22-row checklist of IP- and URL-dependent items, GitHub secret and variable names, a downtime estimate that is not yet measured, and the rollback); `aws/migrate/s3-copy.sh` (dry run by default, verifies object keys and sizes at both ends) and `aws/migrate/find-host-refs.sh` (prints only paths, line numbers and key names, never the old host or any value) support it. `aws/README.md` indexes the directory and states its principles, `../docs/operations/move-to-new-aws-account.md` is the timed step list with human gates, and `docs/README.md` links the new documents. Nothing was exercised in a second account; the first real move is the rehearsal.
- `OFFSITE_PRUNE_MODE` (`script` default, or `lifecycle`: the script never calls `aws s3 rm`, reports `lifecycle overdue` sets and, on a dry run, checks the bucket lifecycle best effort) and `OFFSITE_KEEP_MIN` (default 7: the newest sets are never deleted by the script), both passed through by `tenant/backup-tenants.sh`. Documented in `docs/DISASTER-RECOVERY.md` with a retention schedule table and the Variant B migration steps.
- `tenant/prune-retired.sh` (`tenant.sh prune-retired [--apply] [--days N]`) deletes `state/retired/<id>.env` older than 30 days (`retired_env_files`), skipping registered or active tenants, and leaves a non-secret tombstone `state/retired/<id>.env.pruned` that `purge` accepts as proof. `deprovision --apply` now touches the retired env file so its mtime is the retirement time. `systemd/rpg-tenant-retired-prune.service` and `.timer` run it daily at 05:30 UTC; the operator installs them. See `docs/TENANTS.md`, "Retired env retention".
- Seven-day burn-in tooling for the manual stack `rpg-mmo-meta` on the cloud test VM (burn-in id `burnin-20261217`, record `../docs/measurements/2026-12-17-burn-in.md`). `host/burn-in-collect.sh` appends one counts-only JSON line (schema `rpg-burn-in/1`: host boot id, uptime, disk and memory percentages, every container's `RestartCount`, `StartedAt` and `OOMKilled`, backup and hygiene unit results, Nakama and Prometheus probe counts, deploy hold existence) to `/var/lib/rpg-burn-in/snapshots.jsonl`; a failed probe is recorded and never stops the run, an unwritable log exits non-zero. `systemd/rpg-burn-in-collect.service` and `.timer` run it hourly at minute 7 UTC (`Persistent=true`). `host/install-burn-in-collect.sh` (idempotent, `--dry-run`, `--root`, `--uninstall` that keeps the log and the env file) installs it with `host/burn-in.env.example`. `host/burn-in-analyze.py` reads the log, the nightly-smoke and CD run lists, a planned-window list and the spot-check result and prints the R1-R5 verdict table (exit 0 PASS, 1 FAIL, 3 INCOMPLETE, 2 input error). `host/burn-in-restore-spotcheck.sh` is the single day 3-5 restore spot-check of the newest off-host set into throwaway `rpgbi-spot-*` containers (human gate `db-backup-restore`: needs the run lead's go and a temporary age identity). Tests: `tests/test_burn_in_collect.py`, `tests/test_burn_in_collect_install.py`, `tests/test_burn_in_analyze.py`, `tests/test_burn_in_spotcheck.py`. Docs: `docs/RUNBOOK-CLOUD-VM.md` section 11 "Burn-in collector (timer)"; `docs/REMOTE-SMOKE.md` notes that a skipped smoke step is not a pass for the burn-in.
- VM disk hygiene (incident 2026-12-17: the 29 GB root disk of the cloud test VM reached 100%). `host/disk-hygiene.sh` (dry run by default, `--apply` to act) removes CD-tagged images no container uses (grouped by image ID, newest kept), prunes the build cache by age and size cap, cleans stale workspaces of idle self-hosted runners, vacuums journald, and skips while a deploy hold is held; it never touches volumes; an `--apply` run takes a single-instance `flock` (`DISK_HYGIENE_LOCK_FILE`, default `/run/rpg-disk-hygiene.lock`) and exits 0 with "skipped, another run holds the lock" when another run has it, and the run exits 3 when a cleanup step failed (1 for an unreachable Docker daemon or a failed runner restart, 2 for configuration errors). `host/install-disk-hygiene.sh` (idempotent, `--dry-run`, `--root`) installs it to `/usr/local/sbin/rpg-disk-hygiene` with `systemd/rpg-disk-hygiene.service` and `.timer` (daily 20:30 UTC plus up to 15m) and `host/disk-hygiene.env.example`. Tests: `tests/test_disk_hygiene.py`, `tests/test_disk_hygiene_install.py`. `HostRootFilesystemUsageHigh` (80%) and `HostRootFilesystemUsageCritical` (90%) keep their thresholds and their descriptions now name `rpg-disk-hygiene` and the runbook. Docs: `docs/RUNBOOK-CLOUD-VM.md` section 11 "Disk hygiene (timer)" (incident, behaviour, config, install, run by hand, summary line, first-run record; the VM install is recorded there), `docs/MONITORING.md` host alert guidance, design `../../docs/plans/vm-disk-hygiene/design.md`. Installed on the VM 2026-12-17; the first real run with the current script freed 75 MB (93% to 92%), because almost nothing was past the age limits, so the VM still needs an owner decision to get under 80% (runbook section 11).
- Status page provisioner follow-up: executable `/tmp` for the venv, port 3005 default, `ignore_tls`, paused `active`, monitor `description`, and dry-run-safe incident post/clear commands. The not-yet-deployed control plane is paused and manual Nakama self-signed TLS is documented.
- Public status page: `docs/STATUS-PAGE.md` operator guide (Uptime Kuma service `status-page` under compose profile `status`, Caddy site `tls/caddy/status.Caddyfile`, `status/` provisioner with dry run). Covers what is probed and that game UDP is not, first-time setup, provisioning and prune, adding a host, incident banner, maintenance, volume backup, upgrade by digest, rollback, the shared-VM limitation with off-host follow-ups, and the DNS switch. Cross-links in `docs/RUNBOOK-CLOUD-VM.md` (section 5 ports, new section 13.9), `docs/MONITORING.md` and `docs/README.md`; `status-page` row added to the canonical `service` table in `docs/MONITORING.md`.
- Migration release drill and client revert dry run, 2026-12-16 (UTC 2026-12-15), records `docs/drills/2026-12-16-migration-release.md` (evidence in `docs/drills/2026-12-16-migration-release/`) and `docs/drills/2026-12-16-client-revert-rollback.md`. On the cloud test VM manual stack under the shared deploy hold, a drill-only additive migration `005_drill_additive` (not committed) moved the game-state schema 4 to 5; the previous images (`prev-a2e9bcd2`) then ran against schema 5 with a passing sealed smoke (10 passed, 0 failed, 0 skipped; four smokes 40/0/0) and persisted and reloaded a player row, and a roll-forward passed too. The previous image booted with no warning for the unknown newer row (`NullLogger`). The VM was restored (schema 4, original `.env` and image IDs) and the hold cleared. The client revert of the latest SGL pin bump was clean in an isolated clone and the three package-pin checks passed; Unity compile and CI are NOT_RUN. `../docs/RELEASE-RUNBOOK.md` now states the expand-then-contract migration rule and marks both drills done; `../docs/READINESS-REVIEW.md` O4 and condition 15 carry the result.
- Tenant purge live drill on committed `82352800`: anonymous-volume stop cleanup, verified export, active-tenant refusal, dry run, named-volume and local-backup removal; all 37 pre-existing volumes and 28 containers preserved, main-stack health 5/5. Record: [2026-12-15 tenant purge](docs/drills/2026-12-15-tenant-purge.md).
- `tenant.sh purge <id> (--export-manifest <path> | --waiver <id>) [--apply] [--json]` (`tenant/purge-tenant.sh`, `tenant/purge-state.py`, E9 9.7): permanent cleanup of a deprovisioned tenant. Dry run by default. It refuses a tenant that is registered, has an active env file or certificate directory, has any container (running or stopped), is unknown, was already purged in this lifecycle, or has no proof; the proof is exactly one of a verified export manifest of that tenant (schema, tenant id, file list, sizes and sha256 against `manifest.json` and `SHA256SUMS`) or a waiver id that is recorded verbatim. `--apply` writes the purge record `state/purged/<id>.json` first (state `incomplete`, retry-safe), then removes the tenant's named and anonymous volumes, the retired env file and certificate directory, the anonymous ledger, local backup copies (`<TENANT_BACKUP_ROOT>/<id>/` and the tenant's rows in the shared run manifests) and the watch file, and marks the record `purged`; it holds the backup run lock while it does so. Off-host backup sets are not deleted (no-delete role): the record lists each set with an estimated expiry per the bucket lifecycle (35 days, then 7 days noncurrent), which is an estimate and not a deletion proof. Release history is kept. The record holds no secrets. Another tenant and the main stack are never touched. Tests: `tests/tenant/purge_test.sh` (18 refusal modes, export and waiver paths, dry run, retry, backup-lock refusal, header preservation, reused id and volume statuses), run from `tests/tenant/tenant_test.sh`. Docs: `docs/TENANTS.md` "Purge a tenant", `docs/DISASTER-RECOVERY.md` "Tenant purge and backup retention".
- Purge preserves the backup manifest header for the valid tenant id `tenant`, records each volume as `removed` or `absent` from its inspect/removal result, and permits a re-provisioned then deprovisioned tenant id to be purged again. A new apply archives the old completed record as `state/purged/<id>.<UTC>.json`, retaining its proof and backup inventory; dry runs never archive it. The purge entry points are executable.
- Alert drill under load (#579 items 1-3 and 5), 2026-12-15, record `docs/drills/2026-12-15-alert-drill-load.md` (plan written before the drill, evidence in `docs/drills/2026-12-15-alert-drill-load/`). On the cloud test VM manual stack, with attacking Go bots (`backend/loadtest -attack nearest`): `NakamaRewardsNotLanding` fired at its production threshold on `map_02` with every reward answer `unknown` after the game server's own network namespace refused tcp/7350, and reached Discord; `GameServerTickOverrun` fired at its production 5% on `map_01` with 50 attacking bots and `docker update --cpus 0.25` (16-17% of base ticks overran), and reached Discord; `NakamaRewardPathSilent` was fixed (below) and then fired on `map_01` with `NAKAMA_URL` empty and one bot, under receiver `null`, with no Discord step. Discord counter 91 to 99, every step attributed, failures 0. All changed settings restored; `rpg-lgtm` was recreated before the drill because it was still reading a day-old `prometheus.yaml`/`alerts.yaml` (no `gameserver-map02` scrape) and was left on the `HEAD` config. The 85-minute deploy hold kept CI jobs of other repositories waiting in the `cuvara-vm` runners' `job-started.sh` hook (one StudioHub job was cancelled while waiting); the waiting job resumed once the hold was cleared. Smoke run with presigned bots fired `NakamaRewardsNotLanding` for real (Nakama answers `not_granted` for unknown users and the batcher retries), which the record lists as a finding. Webhook coverage per environment (#579 item 4) is the separate record `docs/drills/2026-12-15-alert-webhook-coverage.md`.
- `monitoring/alerts_test.yaml`: `promtool test rules` cases for `NakamaRewardPathSilent` (never paid, paid then silent, paid, empty map), `NakamaRewardsNotLanding` and `GameServerTickOverrun` at the production thresholds. The never-paid case fails on the previous `NakamaRewardPathSilent` expression. `docs/MONITORING.md` "Offline validation" has the command.
- Live tenant isolation drill r4, 2026-12-15, record `docs/drills/2026-12-15-isolation-r4.md` (run `iso-r4-20261215-r1`, raw output in `docs/drills/2026-12-15-isolation-r4/`). Same phases as r3 on a new dedicated `m7i-flex.large` VM (terminated afterwards, with its security group and temporary key pair; zero tagged instances or volumes remain). Closing rule, stated before measurement: every persistent in-container B latency median and p95 PASS in every phase. Result: all 24 inner metric/phase checks PASS (Postgres inner p95 peaks at 0.177 ms, Redis inner p95 at 0.133 ms, against bounds of about 10.08 ms), zero failed inner probes, zero NOT_MEASURED. The unchanged exec-probe path still reports FAIL (10 latency FAILs; totals 116 PASS, 10 FAIL, 96 INFO, 0 NOT_MEASURED), and the exec-only controls rise with the old probes, which supports exec/process-start contention as the cause. Cross-tenant probes: 16 PASS. The inner bounds are dominated by the 10 ms floor (baselines about 0.05 ms), so they rule out 10 ms stalls only within the sampled windows, not relative rises (each inner batch is 20 back-to-back queries of about 0.05 ms, about 1-3 ms of wall time in a 30 s phase; stalls outside those windows are not measured, a limit of the evidence, and CLOSED still follows from the stated rule); B was idle with 20-sample bursts; the optional CPU-limit arm was not run; the tenant scripts expose no I/O-limit setting.
- `tests/isolation/noisy-neighbour.sh`: persistent in-container probes for tenant B (one `psql` connection with `\timing` in B's game Postgres, and a stdlib Python RESP client in a `python:3.12-alpine` sidecar sharing B Redis's network namespace), reported next to the unchanged `docker exec` probes with their own bounds, and a per-phase `docker exec <container> true` control for both B database containers (INFO, with old-probe minus control differences). Eight new offline cases cover inner parsing, invalid and empty output, failed batches, thresholds, controls, control failures and sealed setup failures (`noisy_neighbour_test.sh` 58/58, `isolation_test.sh` 70/70, per the record).
- `tenant.sh export <id> [--dir <export-root>] [--apply] [--json]` (`tenant/export-tenant.sh`, E9 9.4, operator part): plain customer data export of one tenant. Dry run by default; `--apply` writes `meta.dump` and `gamestate.dump` (`pg_dump -Fc`, restorable with standard `pg_restore`), plain SQL copies rendered from those verified archives, `manifest.json` (tenant id, time, versions, sha256 per file) and `SHA256SUMS` into `<export-root>/<id>/<UTC time>` (new directories 0700, files 0600). Pre-existing export parents must be real directories owned by the effective user with no group/other permissions; unsafe parents are refused without chmod, and the root's parent must exist. Failed database commands report at most five diagnostic lines with tenant secrets redacted and remove their private temporary log. Env-file values, keys, certificates, Redis and other tenants' data are never included. Nakama operator console-user credentials (including MFA) and console audit rows are excluded from both meta copies while their schemas remain; the manifest records `nakama-console-users`. The verb, flags and `--json` summary are the stable control-plane interface; asynchronous, idempotent orchestration belongs to the control plane (ADR 0001 Follow-up 3). Tests: `tests/tenant/export_test.sh`, run from `tests/tenant/tenant_test.sh`. Docs: `docs/TENANTS.md` "Customer data export" (scope limits, same-second collision refusal, operator hand-off, 7-day retention, deletion), `docs/DISASTER-RECOVERY.md` "Customer export versus backups", and the [tenant-export drill](docs/drills/2026-12-15-tenant-export.md).
- Live tenant isolation drill, 2026-12-15, record `docs/drills/2026-12-15-isolation-live.md` (run `iso-live-20261215-r3`, raw output in `docs/drills/2026-12-15-isolation-live/`). `tests/isolation/noisy-neighbour.sh --apply` ran on a dedicated `m7i-flex.large` VM (terminated afterwards, with its security group) against two throwaway tenants at the default limits. Verdict FAIL: 80 metric PASS, 10 FAIL, 16 probe PASS, 0 NOT_MEASURED. B's Postgres and Redis probe latency left the 20% / 10 ms bound in the `cpu`, `pgbench` and `redis` phases (baseline Postgres median/p95 63.047/86.706 ms, up to 96.215/143.164 ms under stress); tick rate, tick p50/p99, gateway RTT, restarts, OOM kills and all cross-tenant probes passed. The tolerance stays an uncalibrated proposal and the run sets no tenants-per-host number. `docs/TENANT-ISOLATION.md` and `../docs/READINESS-REVIEW.md` (S6, 3.6, condition 9) carry the result.
- `tests/isolation/noisy-neighbour.sh` records B's tick p50 (from the same histogram window as p99) and gateway TCP connect RTT median/p95, in the report and `report.tsv`. Tests: `tests/isolation/noisy_neighbour_test.sh`.
- Tenant provisioning now writes `GAMESERVER_SEALED=require` by default, independently of TLS; `--no-sealed` explicitly writes `off` for local tests only. Reusing live or retired secrets preserves the existing sealed value unless the flag overrides it; a missing key defaults to `require`. Dry run and apply print the sealed policy beside TLS and the `tenant.sh endpoint <id> --host <public-dns-or-ip> --apply` hint to replace the hostless public address. Added nine offline regression cases and updated the existing TLS default expectation in `tests/tenant/tenant_test.sh`. `docs/TENANTS.md` documents the default and opt-out, and its teardown backup uses the configured service so `/etc/rpg-mmo/tenant-backup.env` is loaded, as in pilot onboarding step 5.
- Live cross-host per-tenant restore drill, 2026-12-15, record `docs/drills/2026-12-15-tenant-restore.md`. Source tenant on `rpg-test` was backed up with `tenant/backup-tenants.sh` and restored on a second VM, `rpg-mmo-tenant-restore-drill` (terminated afterwards), with `tenant/restore-tenant.sh --apply`. Data 12,483,311 B plaintext, RPO 10.8 s, RTO 1 min 17.0 s (start of restore to smoke PASS), 11/11 row count and md5 checks match, smoke 10/10. Both throwaway tenants and the age key on the restore host were removed. Findings now in `docs/TENANTS.md` "Restore a tenant": the smoke snippet needs `-sealed -encoding proto` (`-sealed` alone is rejected) and a tenant env file with `GAMESERVER_SEALED=require` (`provision` does not write it); on a fresh host the gateway and game server images must be built first, because the tenant compose files have no `build:` section and `tenant.sh start` fails with `pull access denied for rpg-mmo/gateway`.
- `tenant/restore-tenant.sh` (K2 10.6, code part) with `tests/tenant/restore_test.sh`: restores one tenant's off-host set through `db/offsite-restore.sh`, `db/restore.sh` and `db/redis-restore.sh`. Dry run by default, `--apply` acts, `--set <id>` or `--latest`, `--identity <age-key-file>`; refuses a tenant that already has data unless `--force`. A work directory the wrapper creates for the decrypted dumps is removed on exit; a `--dir` passed by the operator is kept. `tests/tenant/tenant_test.sh` (the CI tenant command) now also runs `restore_test.sh`. Tested offline only; the cross-host restore drill is pending, so per-tenant restore RPO and RTO are not measured. Docs: `docs/DISASTER-RECOVERY.md` "Per-tenant restore", `docs/TENANTS.md` "Restore a tenant".
- Per-tenant encrypted off-host backups (K2 10.5): `tenant/backup-tenants.sh` reads the tenant registry and, for each tenant, runs `db/backup.sh`, `db/redis-backup.sh` and `db/offsite-backup.sh` to dump the meta DB, game-state DB and Redis, age-encrypt to the existing public recipients and copy them to `<TENANT_OFFSITE_S3_BASE>/<id>/<set-id>/` with a `manifest.txt`; one failing tenant does not stop the others, and each failure raises `TenantBackupFailed` through the helper. Systemd units `rpg-tenant-backup.service`, `rpg-tenant-backup.timer` (daily 04:45) and `tenant-backup.env.example` ship in `systemd/` and are installed by the operator; they are not installed on any host by this change. The restore wrapper `tenant/restore-tenant.sh` landed afterwards (see the entry above); restoring a tenant set on another host stays untested until the cross-host drill of task 10.6. Docs: `docs/DISASTER-RECOVERY.md` "Per-tenant backups" (the off-host status block and the scheduling failure-alert advice now point at `rpg-notify-failure@` and `docs/ONCALL.md`), `docs/TENANTS.md` (files, tests, teardown order now starts with a backup, limitation rewritten). Test: `tests/tenant/backup_test.sh`.
- Pilot onboarding runbook (K1 conditions 2 and 7): `docs/PILOT-ONBOARDING.md` is the operator procedure for one concierge pilot customer: pre-checks, StudioHub org and owner account, tenant provisioning with TLS and `GAMESERVER_SEALED=require`, handover of endpoints, certificate pins and the one-time Nakama server key, per-tenant backup enrolment, a contract checklist that names resources only (no CCU, player-count or availability figure, no price) and offboarding without `--volumes`. The backup procedure verifies checkout-path drop-ins for the backup service and notifier before enabling the timer, and starts the configured service (all registered tenants) for first and final sets so the root-only environment file is loaded. Dry run record `docs/drills/2026-12-15-pilot-onboarding.md`: the VM was unreachable, so only the local `provision` dry run passed and the other steps are `NOT_RUN`; the procedure is unproven on a VM. `docs/README.md` indexes both; `../docs/READINESS-REVIEW.md` conditions 2 and 7 carry a 2026-12-15 status line.
- Tenant watch v0 (#567): tenant stacks run no Prometheus, so the platform stack now probes them. `tenant.sh start --apply` writes `tenant/watch/<id>.targets` (game server `/status` and gateway `/metrics` on the tenant's loopback ports; no secret, no public port); `stop --apply` and `deprovision --apply` remove it; `provision` does not write it. New `tenant-watch` compose service in its own opt-in profile `tenant-watch` (`--profile monitoring --profile tenant-watch`), not in `monitoring`, because the CD stack has no tenants and its bundle does not stage `tenant/watch`. It runs `monitoring/tenant-watch.sh` on the pinned node-exporter image with `network_mode: host`, and writes `rpg_tenant_probe_up{tenant,service}` into a node-exporter textfile that the existing `node` scrape carries. New rules `TenantGameServerDown` and `TenantGatewayDown` (critical, 1m, `tenant` label) and `TenantWatchStale` (warning); the Alertmanager `group_by` gains `tenant`. `tenant.sh status` reports `Watch: on|off` and `"watched"` in `--json`. `TENANT_WATCH_DIR` must be the same for `tenant.sh` and the `tenant-watch` service. Decision and limits: `docs/TENANTS.md` ("Decision: how a tenant is watched"), `docs/MONITORING.md` ("Tenant watch"). The `environments.tsv` capacity-columns half of #567 is owned by the Sprint 4 Fleet manager epic and no column was added. Tests: `tests/test_tenant_watch_probe.py`, `tests/test_tenant_watch_registration.py`, `tests/tenant/tenant_test.sh`, `tests/test_monitoring_alerts.py`.
- Per-tenant encrypted off-host backups (K2 10.5): `tenant/backup-tenants.sh` reads the tenant registry and, for each tenant, runs `db/backup.sh`, `db/redis-backup.sh` and `db/offsite-backup.sh` to dump the meta DB, game-state DB and Redis, age-encrypt to the existing public recipients and copy them to `<TENANT_OFFSITE_S3_BASE>/<id>/<set-id>/` with a `manifest.txt`; one failing tenant does not stop the others, and each failure raises `TenantBackupFailed` through the helper. Systemd units `rpg-tenant-backup.service`, `rpg-tenant-backup.timer` (daily 04:45) and `tenant-backup.env.example` ship in `systemd/` and are installed by the operator; they are not installed on any host by this change. Restoring a tenant set is untested until task 10.6. Docs: `docs/DISASTER-RECOVERY.md` "Per-tenant backups" (the off-host status block and the scheduling failure-alert advice now point at `rpg-notify-failure@` and `docs/ONCALL.md`), `docs/TENANTS.md` (files, tests, teardown order now starts with a backup, limitation rewritten). Test: `tests/tenant/backup_test.sh`.
- On-call channel and notify helper (K2 10.4): `docs/ONCALL.md` (owner is the single on-call person, routing, escalation limits, alert sources and which are unwired: host down from E3 3.5, certificate expiry), `monitoring/notify.sh` (posts one alert to the existing Alertmanager `/api/v2/alerts` without reading or printing the Discord webhook) and the `systemd/rpg-notify-failure@.service` `OnFailure=` template. `docs/MONITORING.md` points to `ONCALL.md`. Test: `tests/monitoring/notify_test.sh`.
- Tenant backup and on-call drill, 2026-12-14, record `docs/drills/2026-12-14-tenant-backups.md` (plan written before the run). On the cloud test VM: a helper test alert moved the Alertmanager Discord notification counter 82 to 83 with failures 0 to 0; a timer-triggered run backed up throwaway tenant `bkdrill` off host (three age ciphertexts plus a manifest, sizes and SHA-256 matched); a forced Redis failure raised `TenantBackupFailed` (isolated measurement 86 to 87, failures 0). The tenant, its volumes and the temporary units were removed afterwards, so the VM runs no tenant timer. The test set could not be deleted (no-delete role, `AccessDenied`); bucket lifecycle expires it. Counters prove Alertmanager acceptance, not that a person saw the message in Discord.
- Meta CD enabled on the cloud test VM (2026-12-14 UTC), record `docs/drills/2026-12-15-meta-cd-enable.md`: wrapper, config, sudoers rule (wrapper only, `visudo -c` clean), shared hold `/var/lib/rpg-deploy-control/deploy-hold` with `DEPLOY_HOLD_FILE`, bridge keys `GAMESERVER_CONTENT_BIND`/`INTERNAL_BIND_ALLOW` in the manual `.env`, then `META_DEPLOY_ENABLED=true`. First run `49363037744` green; `deploy-meta` moved the manual gateway and both game servers to `develop` `5b9c3c04`, and studio-hub HTTPS content still answers 200. `docs/CICD.md` and `docs/RUNBOOK-CLOUD-VM.md` section 12 fixed: take the change hold at the active path first and clear the shared hold before the gate (explicit commands for both), set `DEPLOY_HOLD_FILE` before removing the legacy hold (the old order dropped the hold), dry-run the wrapper under the hold (exit 75) before the gate, prefix `gh variable set` with `MSYS_NO_PATHCONV=1` from Git Bash (it stored `C:/Program Files/Git/...` paths), and expect the first run to recreate the data tier.
- K2 2.6 tenant endpoint and firewall step: `tenant.sh endpoint <id> (--host <public-dns-or-ip> | --close) [--apply] [--firewall aws-sg]` (`tenant/endpoint-tenant.sh`). It records the operator-supplied public host as `TENANT_PUBLIC_HOST` and sets `GAMESERVER_PUBLIC_ADDR=<host>:<udp-port>` in the tenant env file, and plans the cloud firewall change: exactly block indices 0 (gateway, TCP), 2 (game, UDP) and 8 (Nakama HTTP(S), TCP), one single-port rule each, never a range, so the other 15 ports of the block stay closed. The default only prints the plan; `--apply` writes the env file; `--apply --firewall aws-sg` runs the AWS commands using `TENANT_FIREWALL_SG_ID`, `TENANT_FIREWALL_CIDR` (default `0.0.0.0/0`) and `TENANT_FIREWALL_REGION`, idempotently (duplicate and not-found count as done). `deprovision --apply --firewall aws-sg` and `endpoint --close` revoke the same three rules. `status` and `status --json` report `public_host` and the `gateway_tcp`, `game_udp` and `nakama_http` endpoints. The host and the group id are never committed. Docs: `docs/TENANTS.md` (new "Public endpoint and firewall" section, limitations). Authorization records the applied CIDR, group and optional region in the gitignored tenant env file, including recovery state for partial AWS failures; close and deprovision prefer that record over changed operator configuration, and successful close clears it. Deprovision without `--firewall` warns when recorded ingress rules remain open. Drill evidence uses home-directory placeholders and normalized trailing whitespace. Reauthorization with a changed CIDR, security group or region now refuses before any env write or AWS call and directs the operator to close the recorded rules first; same-configuration retries allow host changes, and an apply without `--firewall` preserves the record. Deprovision skips env reads when its env file is missing, preserving its exit behavior without stderr noise. Tests: `tests/tenant/endpoint_test.sh` (36 cases). Reusing secrets now keeps the public host and four applied-firewall keys from live or retired state, rebuilds the game address for the chosen port block and redacts firewall values in plans and notes. Successful firewall deprovision clears the record before retirement; failed or omitted revokes retain it. Region validation requires `^[a-z0-9-]+$` and exits `2` for malformed input; the changed-config refusal names the tenant id. Added live/retired reuse regression cases and invalid-region coverage, and extended the existing relocated-block reuse case to check the host. The drill record names later changes that were not live-tested and retains counts and equality results instead of the other stacks' full inventory.
- K1 readiness review signed by the owner on 2026-12-14: conditional go for the concierge pilot, conditions 1-16 and decisions D1-D11 at their defaults (`../docs/READINESS-REVIEW.md` section 7, with the condition status at signing). Alerting drill record §2.3: the owner's display check is done; the Discord messages show the alerts with labels and annotations. Filed #584: the message Source link uses the Prometheus container id (no `--web.external-url`) and `env=dev` is static in `monitoring/prometheus.yaml`.
- `compose-stack.sh` and `internal-ports.sh`: the post-start live internal-port check covers only the services that `compose_up_stack` just started (`INTERNAL_PORTS_LIVE_SERVICES`). The data-tier step of the first loopback rollout judged the old, not yet recreated realtime containers by their pre-#560 bindings, and the deploy failed (CD run 49326272272).
- Alerting drill (2026-12-14), record `docs/drills/2026-12-14-alerting.md`. The plan was committed before the drill. Every rule in `monitoring/alerts.yaml` was fired or covered once on the cloud test VM manual stack (`rpg-mmo-meta`): 7 at their production threshold by stopping a container briefly or filling the disk with a 2.5 GB filler file (removed by a trap); `GameServerTickOverrun`, `HostRootFilesystemUsageCritical`, `HostMemoryAvailableLow` and `RedisMemoryNearMax` through a drill-only threshold override added to the running Prometheus by `SIGHUP`; the two reward-path rules as synthetic alerts. The record has the trigger, fire, Discord and resolve times for each rule. Discord accepted 28 of 28 notifications, 13 firing and 15 resolved (`alertmanager_notifications_total{integration="discord"}` 52 to 80, 0 failed), and `info` went to the `null` receiver. The owner still has to confirm that the messages were displayed in the channel. Restored: containers, CPU limit, `alerts.yaml` (hash equals `HEAD`), disk; `./stack.sh health` 5 OK, 9 of 9 targets up; deploy hold cleared; temporary SSH rule revoked. The hold refused CD run 49311072189 (develop `4b99de5`), which went red and opened #577. Issues filed: #578 (`GatewayRedisUnreachable` pages falsely on compose because `gateway_redis_up` is sampled only by `/readyz`; it had paged for four days), #579 (reward-path rules and the 5% tick-overrun threshold need a drill under load), #580 (`map02` is not scraped). Docs: `docs/MONITORING.md` (drill pointer, the in-place override and `SIGHUP` reload mechanics, why the tick-overrun trigger needs bots), `docs/RUNBOOK-CLOUD-VM.md` §0 (the Discord webhook is set on the manual stack; the "unset" record is superseded), `../docs/READINESS-REVIEW.md` O1 and §4.1. No config, compose or script change.

### Fixed
- Tenant TLS reboot recovery: `tenant/compose.runtime-tls.yml` prevents Docker from creating missing tmpfs bind sources. After loading the identity, run `tenant.sh start <id> --apply` after reboot; start, stop and retirement refuse foreign-owned runtime paths before mutation and print scoped cleanup commands. Deploy reuses live runtime TLS directories and preserves them on pull failure or failed rollback. Migration atomically publishes non-secret configuration before scrubbing the old env inode; failed provisioning removes an unpublished encrypted store and checks noninteractive sudo before publishing TLS state. Legacy backup failures now name the required migration command; migrate before the next backup timer run. Live secrets drill: [2026-12-20](docs/drills/2026-12-20-tenant-secrets.md).
- Restore rehearsal CI (`.github/workflows/restore-drill.yml`): `redis-cli` 7.4 now runs from the Docker Official Image `redis:7.4` pinned by index digest (`sha256:6b645a37…b738`, 7.4.12) through a wrapper on `PATH`, instead of `redis-tools` from the packages.redis.io apt repository. Since 2026-12-16 that repository's Release file is signed by key `1DAFBC586C45B649`, which is not the key published at packages.redis.io/gpg, with no announced rotation and shortly after Redis engineer accounts were hijacked, so `apt-get update` failed (`NO_PUBKEY 1DAFBC586C45B649`) and the repository is treated as untrusted; the key is deliberately not imported. `postgresql-client-16` still comes from the Ubuntu archive, and the 16.x / 7.4.x version checks are kept.
- `monitoring/alerts.yaml` `NakamaRewardPathSilent` could not fire for the case it names: the outcome counter is exported only after the first reward answer, so a game server with `NAKAMA_URL` unset never has the series and `rate(...) == 0` returned nothing. The rule is now `sum by (game, map_id) (gameserver_players_online) > 0 unless on (game, map_id) sum by (game, map_id) (rate(gameserver_nakama_reward_outcomes_total[15m])) > 0`; `for: 30m` and severity `info` are unchanged. Measured live in the drill above (the old expression returned no series while a bot was online and the new one did).

### Changed
- `docs/MONITORING.md` "How to test-fire each rule": the `GameServerTickOverrun` trigger is now attacking bots plus `docker update --cpus 0.25` (replaces `GAMESERVER_BOTS` plus `--cpus 0.1`, never shown to produce overruns), with a 30 s overrun-ratio check before waiting. The two reward-rule rows describe the bot procedure (`-auth nakama`, because presigned bots are paid `not_granted` on a healthy path), why a wrong-scheme `NAKAMA_URL` now restart-loops at boot (`catalog_get returned HTTP 400`) instead of playing unpaid, the post-start tcp/7350 block that reproduces ADR-24 §8.1, and the compose override needed to make `NAKAMA_URL` empty. New mechanics: check that `rpg-lgtm` reads the checkout's `alerts.yaml` before an in-place edit (`git pull` replaces the file and neither `stack.sh up` nor `deploy-meta` recreates `lgtm`), and send `SIGHUP` through the container shell.
- `docs/TENANT-ISOLATION.md`: r4 status, the new in-container and exec-control metrics and how they are judged, and the sealed wording (provisioning writes `GAMESERVER_SEALED=require` by default; the harness append is a safety net for older env files). The harness sealed append now aborts the run on failure instead of ignoring its exit status (PR #597 nit).
- Isolation live-run attribution: the 10 database-probe FAILs point mostly to `docker exec`/client-start overhead on a contended host, based on approximately 60 ms baseline probes, 0.00-0.02% B game-Postgres CPU samples and both probes rising together under either database stress. In-container service latency and exec-only controls were not measured, so some real B service latency remains possible; verdict FAIL and readiness condition 9 OPEN are preserved. The drill record, harness guide and readiness review propose persistent in-container probes, per-phase `docker exec true` controls and optional A CPU/I/O limits for the next run; D3 remains the owner's alternative.
- Isolation harness review fixes: the dry-run plan and `--apply` share the conditional `GAMESERVER_SEALED=require` append and tenant startup command builders, including `--build-plugin`. A regression case covers printed setup order, paths with spaces, idempotence and preservation of existing sealed settings. `docs/TENANT-ISOLATION.md` documents the realtime service scope (socket-proxy and node-exporter binds are skipped), startup setup and indentless YAML list limitation; readiness S6 now leads with the live FAIL evidence.
- Internal compose publications now default to `BIND_INTERNAL=127.0.0.1` (#560), including game-server content/status on 9101; client gateway/Nakama HTTP and game UDP ports stay public. Stack, CD compose-stack and tenant commands validate resolved config before start and the project's own Docker publications afterward; only local/scratch stacks may explicitly widen bindings. Preserve the StudioHub content upstream with the documented narrow `GAMESERVER_CONTENT_BIND` / `INTERNAL_BIND_ALLOW` bridge exception before rollout (RUNBOOK-CLOUD-VM sections 5 and 13): without those values, a manual `git pull && ./stack.sh up` rebinds 9101 to loopback and breaks public HTTPS `/content` and `/status` through StudioHub's Caddy. Existing monitoring bind overrides inherit `BIND_INTERNAL`.
- CD now defaults `GRAFANA_BIND` to `BIND_INTERNAL`, falling back to `127.0.0.1`, instead of `0.0.0.0`; an explicit `GRAFANA_BIND` still wins, while compose's standalone default stays `0.0.0.0`. CD also passes `GAMESERVER_CONTENT_BIND` through to the generated `.env` (empty by default, so compose inherits `BIND_INTERNAL`); test-cloud port 9131 remains loopback-only, with no public client content route.
- `.github/workflows/cd.yml`: `db-migrate` and `deploy` empty the runner workspace before their checkout and assert that `backup.sh` and `deploy-hold.sh` are present, because `git sparse-checkout disable` did not restore the files (run 49278384596 still lost `backup.sh`).
- `.github/workflows/cd.yml`: `deploy-hold` checks out into `deploy-hold-src/`, and `db-migrate` and `deploy` reset a leftover sparse checkout before their full checkout. The deploy-hold sparse checkout had stayed in the self-hosted runner's shared workspace root, so `Back up databases` could not find `backend/deploy/db/backup.sh` (run 49273591079, the first automatic develop deploy).
- `docs/CICD.md`, `docs/RUNBOOK-CLOUD-VM.md`: the `test-cloud` Environment has no required reviewer since 2026-12-14 (owner decision), so a `develop` push deploys without approval and the deploy hold is the only guard for measurements; the `develop`-only branch rule stays.
- `cd.yml`: a push to `develop` now targets the repository variable `DEVELOP_TARGET` (`test-cloud` when unset or empty, or `dev`; any other value fails `resolve` with `::error::`). Before, `develop` mapped to `dev`, which has no runner, so every develop push run queued for the labels `self-hosted`, `dev` until the next push cancelled it. A `test-cloud` target still needs `TEST_CLOUD_ENABLED=true`; otherwise `resolve` notices it, writes a step-summary line and binds no job to the runner. The workflow concurrency group is `cd-<target>`, so a develop push and a `test-cloud` dispatch share `cd-test-cloud` and only the newest deploys. `trigger-test-cloud` now runs only for `DEVELOP_TARGET=dev`, so there is no double deploy. The Environment's required reviewer is unchanged: each develop push deploy waits for approval. `staging` and `release-*` mappings are unchanged. Docs: `docs/CICD.md` (job table, ref mapping, test-cloud triggers, repository variables, branch strategy), `docs/RUNBOOK-CLOUD-VM.md` section 12.

### Added
- Tenant TLS by default (#564): `tenant.sh provision` creates a per-tenant self-signed certificate and key in `tenant/state/tls/<id>/` (cert 0644, key 0400 owner 65532) and the tenant gateway TCP hop and Nakama HTTPS run over TLS. `--tls-host <ip-or-dns>` (repeatable) adds SANs; `--no-tls` is the explicit opt-out for local tests. `docker-compose.tls.yml` joins every tenant compose command (the env file's `TLS_DIR` decides), `deploy` runs the smoketest over `https` with `-nakama-tls-cert` and `-gateway-tls-cert`, `status` reports the certificate fingerprint, `deprovision` retires the certificate directory and `--reuse-secrets` restores the exact pair. The isolation check gains a `tls` check that fails when two tenants share certificate material. `tls/make-self-signed.sh` gains `TLS_REQUIRE_OWNER=1`. KCP sealing is unchanged. Docs: `docs/TENANTS.md` (new TLS section, the "No TLS smoke pins" limitation is removed), `docs/TENANT-ISOLATION.md`. Tests: TLS cases in `tests/tenant/tenant_test.sh`, `tests/tenant/deploy_test.sh` and `tests/isolation`.
- CD can update the manual `rpg-mmo-meta` stack from `develop`: the optional `deploy-meta` job in `cd.yml` (off unless the repository variable `META_DEPLOY_ENABLED` is exactly `true`) runs after a green `test-cloud` deploy and smoke of the same run, and calls the owner-installed, root-owned `meta-deploy.sh` (`/usr/local/sbin/rpg-meta-deploy`) as `ubuntu` through one sudoers rule. The wrapper backs up both manual databases first, fast-forwards the manual checkout to the built SHA (never reset, stash or clean), keeps the manual `.env`, TLS overlays and map02, runs `stack.sh up` and `stack.sh health`, and never touches studio-hub. The measurement deploy hold stops both stacks: `deploy-meta` needs `deploy-hold` and the wrapper re-checks the hold before the backup, after it and before `up`. Docs: `docs/CICD.md` "Manual meta stack after test-cloud" and `docs/RUNBOOK-CLOUD-VM.md` section 12 (update table, how each of the five former reasons against deploying into the manual stack is answered, owner steps: wrapper and config, `.env` bridge variables, shared hold file at `/var/lib/rpg-deploy-control/deploy-hold`, sudoers rule, repository variables). Tests: `tests/test_cd_meta_deploy.py`, `tests/meta_deploy_test.sh`.
- Measurement deploy hold: `deploy-hold.sh` and the `deploy-hold` job in `cd.yml`. A hold file on the runner host (`$HOME/deploy-hold`, or the repository variable `DEPLOY_HOLD_FILE`; `owner=`, `task=`, `expires=` UTC ISO lines) makes `db-migrate` and `deploy` skip with a clear job summary while it is valid, so a deploy cannot recreate the containers during a load, soak or churn run. An expired hold is ignored with a warning; a hold without a valid `expires=` is honoured until removed. The hold check binds to no Environment, `db-migrate` and `deploy` re-check it after approval and refuse (red) a hold set while the run waited, and the `alert` job ignores held runs but still fires on a failed `resolve`. `docs/RUNBOOK-CLOUD-VM.md` section 12 "Measurement deploy hold" has the set, check and clear commands and the checklist; `backend/docs/measurements/README.md` points to it.

### Fixed
- `tenant.sh stop`, `start` and `deprovision` now remove a tenant's anonymous Docker volumes, which `compose down` without `--volumes` left behind (Closes #594). The anonymous volumes of the tenant's own compose project are recorded in `state/volumes/<id>.anonymous` while its containers exist (a volume is recorded only when it is mounted by that project's containers, has a 64-hex name and carries the anonymous label with no Compose project), then removed after `down` and at `deprovision`; labels are rechecked before each removal, a failed removal keeps its ledger entry for retry and never blocks retirement, and another tenant's volumes, the main stack's volumes and named volumes are never touched. A failed record makes `stop` abort before `down`. The `deprovision --apply` message now reads `containers and named volumes retained; recorded anonymous volume cleanup attempted`. `docs/TENANTS.md` drops the stale "no purge verb" and manual `down --volumes` advice and gains "Anonymous volumes". Tenants stopped before this change have no ledger and their old anonymous volumes stay; review them by hand.
- `tests/isolation/noisy-neighbour.sh` (found by the live run): a zero-Hz first `/status` reading is rejected as a baseline instead of becoming an invalid control; the run sets `GAMESERVER_SEALED=require` in each tenant env file after `provision` and starts tenants with `--build-plugin` (the plugin is built through tenant start, not before the harness). `tests/isolation/isolation-check.sh` scopes the host namespace and bind checks to the realtime tenant profile, with regression coverage. The offline Docker shims accept plugin builds and keep watcher output in their temporary directory. Tests: `noisy_neighbour_test.sh` 50/50, `isolation_test.sh` 70/70 (the counts measured in PR #597 QA).
- `tenant/backup-tenants.sh` takes a non-blocking `flock` on `<TENANT_BACKUP_ROOT>/.backup-tenants.lock`, so two `--apply` runs cannot overlap; contention exits 1 without paging a tenant failure and a dry run takes no lock.
- `TenantBackupFailed` is sent with `--minutes 1500` and a later good run of the same tenant sends `notify.sh --resolve` with the same labels, so RESOLVED means a later good run (without one the alert expires after 25 hours).
- Tenant backup log redaction masks secrets only (`REDIS_PASSWORD`, `POSTGRES_*PASSWORD`, AWS credentials); database names such as `game` and `gamestate` stay readable. An unused local was removed from `backup-tenants.sh`.
- `docs/drills/2026-12-14-tenant-backups.md`: removed a byte order mark. `docs/DISASTER-RECOVERY.md` names tenant containers `<name_prefix>-postgres`, `<name_prefix>-postgres-game` and `<name_prefix>-redis` (the registry `name_prefix` column, not the compose project name).
- Monitoring (#584): Prometheus external `env` labels now follow `PROMETHEUS_ENV` (default: Compose project), and optional `PROMETHEUS_EXTERNAL_URL` makes Discord Source links reachable. A read-only, executable copy of the image startup script preserves stock flags and keeps internal API paths at `/`; Prometheus 3.x expands external labels automatically. Re-check the script on LGTM image bumps. CD validates and writes both variables into its generated environment file, checks that the startup script is bundled, and restores its executable mode after downloading the artifact.
- Monitoring (#580): discover optional map02 metrics through Docker DNS without a permanently down target on stacks lacking the override. Tick/reward rules cover its exported game/map labels; `GameServerMapTargetDown` warns per container after 2 minutes while retaining the all-down rule. A map02 container removed from DNS drops out of this per-target warning. Monitoring and cloud VM docs also replace the stale `/readyz` workaround with the gateway's 15-second Redis sampler (#578).
- `tenant/deploy-tenant.sh` passes the tenant's `JWT_SECRET`, `NAKAMA_SERVER_KEY` and `TRANSPORT_KEY` from its env file to the smoketest (#561). The smoketest got no tenant secrets, could not authenticate and every `tenant.sh deploy` rolled back. The env file overrides operator exports, the secrets reach only the smoketest process, and the `+ ` command echo prints them as `<redacted>`. A missing or empty `JWT_SECRET` aborts before any container stops. New `TENANT_SMOKETEST_BIN` runs a prebuilt smoketest, so `go` is no longer needed with it. Docs: `docs/TENANTS.md` (Smoketest credentials, limitations).
- `tenant.sh start --apply` refuses when `modules/nakama.so` is missing or empty (#562). A fresh checkout has no plugin, so Nakama started without its RPCs and `gateway_token` answered 404. The refusal prints the build command, which needs no `make`; `start --build-plugin` builds it first and `provision --apply` warns. `TENANT_PLUGIN_CHECK=skip` is for offline test harnesses. Docs: `docs/TENANTS.md` (Nakama plugin).
- Preserve localhost 9101 health/Caddy access alongside the allow-listed StudioHub bridge bind; support the warned local hybrid dev Redis/Postgres bind exception while cloud preflight refuses it; correct MinIO's loopback/public-URL documentation; queue meta-enabled develop CD runs so a newer push or dispatch cannot cancel an active meta deployment.
- Tenant port preflight now builds compose arguments inside a subshell, preserving the prepared `up -d` action for `tenant.sh start --apply`. Loki retains a literal `127.0.0.1` publication independent of `BIND_INTERNAL`; config/live port guards reject a non-loopback Loki bind even with a local opt-out or address allow-list. Offline contracts cover these Loki exceptions. RUNBOOK-CLOUD-VM section 12 explains that copying a legacy hold keeps both stacks held until the legacy file is removed, with a verified-copy removal command.
- Hold migration fails closed: when `DEPLOY_HOLD_FILE` selects a different path, an existing runner-home `$HOME/deploy-hold` blocks deployment with a warning naming the legacy path, regardless of expiry. RUNBOOK-CLOUD-VM section 12 resolves the repository variable once for set/check/clear, including the shared `/var/lib/rpg-deploy-control/deploy-hold` path used with meta deployment. The meta wrapper validates the content-bind allow-list before backup and fast-forward; tenant lifecycle tests retain ordering checks while excluding read-only port inspections.
- Save bursts exceeding the game-state role connection budget (#545): pass `GAMESERVER_DB_MAX_POOL_SIZE` and `GAMESERVER_SAVE_CONCURRENCY` through both compose map servers and all three gated fleets. Compose defaults remain 8/4 (2 x 8 = 16); Kubernetes uses map 6/4 plus dungeon 2/2 (1 x 6 + 6 x 2 = 18), against the role limit of 20 with operational headroom. `docs/DATABASE.md` explains sizing before raising the dungeon autoscaler.
- k8s verify: `VERIFY_GAME_MIGRATION` is derived from the highest `NNN_*.sql` in `db/migrations/gamestate` (`latest_game_migration` in `k8s/verify/lib/common.sh`) instead of the literal default `2`, which went stale with migrations 003 and 004 and failed `data` and `flow.smoke` checks against a correctly migrated database. The targets `dev-agones`, `k8s-dev` and `k8s-stg` no longer pin `2`; a target may still set it. `verify.sh` exits 2 when it can derive no value. Test: `k8s/verify/tests/game_migration_default_test.sh` (5 cases, run by `ci.yml`; 2 fail against the old `verify.sh`). The smoketest default is fixed in the same change.
- `cd.yml` job `bundle` runs on `ubuntu-24.04` instead of `ubuntu-latest`. `ubuntu-latest` moved to Ubuntu 26.04 (glibc 2.43), and the bundled NativeAOT game server links against the build host's glibc, so the `Apply pending migrations` step (`gameserver-dotnet --migrate-only`) failed on the Ubuntu 24.04 cloud test VM (glibc 2.39) with ``version `GLIBC_2.43' not found`` (run 48473912218, first `test-cloud` deploy). Every deploy host on Ubuntu older than 26.04 that runs the bundled game server binary was exposed. Test: `test_the_bundle_is_built_on_a_pinned_ubuntu_not_latest` in `tests/test_cd_deploy.py` (fails against the previous `cd.yml`).
- `tools/sgl-identity` (and its copy in `tools/sgl-template`): the SGL content id now skips symlinked and other non-regular `.cs` entries, as the offline build strip (`find -type l -delete`) does, so the id matches what the offline build compiles; ids of normal trees are unchanged (the pinned known vector still passes). The tests no longer write bytecode for the loaded script, and `tools/sgl-identity/.gitignore` ignores the `__pycache__/` that `unittest discover` still writes for the test module itself unless run with `python -B`. Tests: four symlink cases in `tools/sgl-identity/test_sgl_identity.py` (skipped where symlinks cannot be created).
- `tenant/deploy-tenant.sh --apply` checks that `go` and `curl` are on PATH before it touches anything, so a host without them aborts (exit 1, history result `aborted`, reason `preflight: <tool> not found`) instead of stopping the game server, disconnecting the players and failing the health or smoke step afterwards. The smoketest step now honours a sealed tenant: with `GAMESERVER_SEALED=require` in the tenant env file it runs with `SMOKE_SEALED=1` and `SMOKE_ENCODING=proto`, derived the way `stack.sh check` does (exported `SMOKE_SEALED` and `SMOKE_ENCODING` win; `SMOKE_ENCODING` other than `proto` with sealing on is refused before any docker call). The dry-run plan shows the same environment. Previously a sealed tenant was refused at the join by its own smoketest and every deploy rolled back. Tests: six new cases in `tests/tenant/deploy_test.sh`.
- `docker-compose.yml` and `docker-compose.override.yml`: `stop_grace_period` of `${GAMESERVER_STOP_GRACE_PERIOD:-60s}` on `gameserver-dotnet` and `gameserver-dotnet-map02`. Compose waited the default 10 s after SIGTERM, which is shorter than the server's shutdown (2 s client drain, up to 5 s allocation gate, deregistration, economy flush, then the sequential ADR-6 final save of every player), so a stop or `tenant.sh deploy` could SIGKILL the server mid-save. The reasoning is in a comment at the setting.
- `docs/REMOTE-SMOKE.md`: states that `SMOKE_SEALED` takes `0`/`1` while `GAMESERVER_SEALED` takes `off`/`require`, with a mapping table and which tools convert one to the other.
- Disaster recovery docs after the first host-loss drill from the off-host bucket (ClickUp J2, record `docs/drills/2026-12-09-dr-drill.md`): a fresh VM was built and restored from set `20261209T032133Z` (variant B bucket) in 8 min 08 s from launch to smoke PASS (target 4 h), RPO 14 min 47 s (target 26 h), `users` 10/10 and `player_states` 408/408 with identical row checksums. `docs/DISASTER-RECOVERY.md` and `docs/RUNBOOK-CLOUD-VM.md` now cover what the drill found missing: age >= 1.3 for the post-quantum identity (Ubuntu's apt age 1.1.1 fails with `unknown identity type`), the AWS CLI install, an HTTPS clone of the public repository, the restore-onto-a-fresh-VM order (stack up, stop writers, restore, re-run `postgres-game-roles`, start), the false `redis-restore.sh --mode live` failure on a password-protected Redis, the secrets a set does not hold, and measured numbers in place of UNMEASURED rows. Docs only; no script changed.
- `k8s/app/40-gateway.yaml` comments: the gateway-hop TLS block no longer says the Unity client cannot speak TLS to the gateway (it can, pinned with `-cuvara-gateway-tls`; PR #531 already corrected the compose side) and no longer carries a second, contradictory enablement recipe with literal paths. It now describes one path (the `gateway-tls` Secret plus the optional `gateway-config` keys) and points at the compose `TLS_DIR` overlay. Comments only; the parsed manifest is identical.
- Further stale TLS statements corrected, comments and docs only (every touched manifest parses identical to before): `k8s/data/nakama.yaml` no longer says `NAKAMA_TLS_*` are "pinned as literal empty strings" (they read optional `nakama-config` keys and stay unset when absent, which is TLS off, like `GATEWAY_TLS_*`); `k8s/data/README.md` "The same thing under docker compose" no longer tells the operator to hand-mount `./tls:/nakama/tls:ro` and now uses `TLS_DIR` with the `docker-compose.tls.yml` / `docker-compose.override.tls.yml` overlays, notes that `tls.key` must be owned by uid 65532 for the gateway, and points at `docs/RUNBOOK-CLOUD-VM.md` section 13; `k8s/app/50-fleet-map.yaml` and `k8s/app/60-fleet-dungeon.yaml` no longer say to "uncomment" the always-present, optional `nakama-tls-pin` volume mount and volume; `k8s/app/20-configmaps.yaml` says Nakama terminates no TLS by default rather than never. The remaining k8s manifests, READMEs and scripts (`dev-up.sh`, `games/`, `verify/`, `hub/`, `registry/`, `logging/`, `rollback-to-compose.sh`) were swept and need no change.
- Documented, not fixed: on the manual compose stack `gateway_redis_up` is `0` after a gateway start until `/readyz` is called once (the gauge is sampled only by that probe and compose has no caller), so `GatewayRedisUnreachable` fires after 2 minutes with Redis healthy. Observed on the cloud test VM on 2026-12-10; `curl localhost:9102/readyz` clears it. k8s is unaffected (the kubelet probes `/readyz`). Workaround in `docs/MONITORING.md`.

### Changed
- `docs/CICD.md` section 7: the raw `docker compose ... up -d` rollback is marked as fitting only the CD-generated `.env` of a containers-mode deploy. On the manual `stack.sh` stack it drops the TLS overlays and `LOCAL_ADVERTISE_HOST`; the section now points to the drilled method (tag previous images, edit `GATEWAY_IMAGE` and `GAMESERVER_IMAGE` in `.env`, `./stack.sh up --no-build`). Follow-up, not done here: add both names to `STACK_OVERRIDABLE` in `stack.sh`, because a command-line `GATEWAY_IMAGE=...` is silently overridden by `.env`.
- `docs/RUNBOOK-CLOUD-VM.md` sections 5, 6 and 7: the cloud VM no longer opens 9101/tcp to clients (the security group lists 80 and 443 for the TLS content site instead; the firewall check expects 9101 closed), and the client flag table and launch command use `https://<content-host>/status` and `-cuvara-content-url https://<content-host>/content`. Notes that the client's cloud-test BuildConfig profile has no status or content URL key (client follow-up). Docs only.

### Added
- SGL end-to-end drill L12 (2026-12-14) record: `docs/drills/2026-12-14-sgl-e2e-l12.md`. **L12 acceptance (build id and release id through the Hub) is NOT met**: no hosting-platform server implements builds, releases or rollback ([hosting-platform#6](https://github.com/Cuvara/hosting-platform/issues/6)) and the VM Hub has no hosting integration configured ([StudioHub#15](https://github.com/Cuvara/StudioHub/issues/15)), so the drill ran an operator fallback with the tenant scripts on a throwaway tenant `l12test`. Results: a customer repo (private `Cuvara/sgl-customer-l12-test`) with one rule change and its golden vectors passes 220 tests (the old vectors fail 4); the customer image built in 151.9 s (warm cache) and deployed in 4.62 s; the server applied the new rule (16 per hit against 8 for the control, 8 again after rollback) over a sealed join; a client with the old SGL id was refused with `sgl_version_mismatch`; the operator rollback took 4.68 s; the tenant was deprovisioned and purged and the temporary SSH rule revoked. Not proved: the Hub, a platform build id, a registry push, the gateway TLS hop and a Unity client run. Product issues filed: [rpg-mmo-server#561](https://github.com/Cuvara/rpg-mmo-server/issues/561) (tenant deploy smoketest gets no tenant secrets, every deploy rolls back), [#562](https://github.com/Cuvara/rpg-mmo-server/issues/562) (Nakama plugin missing on a fresh checkout), [#563](https://github.com/Cuvara/rpg-mmo-server/issues/563) (Go clients cannot send `sgl_id`), [#564](https://github.com/Cuvara/rpg-mmo-server/issues/564) (tenant stacks have no gateway or Nakama TLS option). The drill-only probe (`l12probe`, a copy of `smoketest/cmd/killprobe` with `-sgl-id` and damage-event capture), its two VM wrappers and the recorded result lines are retained in `docs/drills/2026-12-14-sgl-e2e-l12/`; the probe is not part of the product. Two limits are recorded: the probe attributes damage by the previous snapshot's entity handle (credible, not attribution-proof) and the health and smoke sub-phase durations were not timestamped (NOT MEASURED); both are recaptured in the L12b re-run (ClickUp 86ez0fh61). Docs only; no script changed.
- Release and rollback drill J3 (2026-12-10) evidence: `docs/drills/2026-12-10-release-rollback.md` (server image release 224 s, rollback 4.5 s and roll-forward 4.3 s on the manual cloud test VM stack, each followed by a passing TLS + sealed remote smoke; previous image run against `schema_migrations` version 4) and `docs/drills/2026-12-10-release-verification.md` (read-backs of the pinned SGL, Netcode, UnityDots and UIToolkit tags, client-pin rollback rehearsal). No tag, publish or merge. The rollback doc §3.7 records the live `/status` and revision-label read of both game server containers after the final roll-forward (revision `7f3ded9`, `tick_rate` 60), and that `/status` publishes neither `revision` nor the wire protocol version.
- `docs/DATABASE.md` section 1 "Adding a migration": states the additive-only migration rule (the previous image must run against the newer schema; no drop, rename or tightened constraint in the same release) and cites the drill result, which proved the rollback mechanics only because that release carried no migration.
- CD to the cloud test VM set up (ClickUp C3), `docs/RUNBOOK-CLOUD-VM.md` section 12 and `docs/CICD.md` "test-cloud". Done on 2026-12-10: org runner group `test-cloud` limited to this repository and to `cd.yml@refs/heads/develop` (works on the Free plan); runner `oracle-a1-test-cloud` (actions-runner v2.338.2, SHA-256 checked) registered org-level into that group with exactly the labels `self-hosted` and `test-cloud`, as a systemd service under the non-root user `gha-runner` (docker group, not a sudoer); Environment `test-cloud` with a develop-only deployment branch policy and a required reviewer; its variables plus `MONITORING_ENABLED=false`, and its secrets copied from the VM's manual-stack `.env` through stdin; security group self rule for `9230/udp` (the tester ports stay closed); `TEST_CLOUD_ENABLED=true`. The runbook records the security check (no `pull_request_target`, every `pull_request` workflow on GitHub-hosted runners, fork approval `all_external_contributors`), why CD runs a separate stack beside the manual one (five reasons), the `:dev` image tag both stacks share, that the VM is AWS EC2 and not Oracle, and the runs: [48483524717](https://github.com/Cuvara/rpg-mmo-server/actions/runs/48483524717) (develop `428c2d8`) is green with smoke 10/10 PASS, after two red runs that found the `bundle` glibc mismatch (PR #547) and the stale smoketest migration default (PR #548). Documented gap, not fixed: `cd.yml` never sets `ALERTMANAGER_PORT`, so every compose stack publishes Alertmanager on `127.0.0.1:9093`, which equals the `test-cloud` `PROMETHEUS_PORT` and the manual stack's Alertmanager; `test-cloud` therefore runs without monitoring, and dev, staging and production on one host would collide on `9093` the same way.
- Monitoring baseline on the cloud test VM (ClickUp A7), `docs/RUNBOOK-CLOUD-VM.md` section 0 "Monitoring baseline" and `docs/MONITORING.md` "The manual compose stack on the cloud test VM". The `monitoring` profile (LGTM, Alertmanager, three exporters, node exporter, Alloy, socket proxy) was started on the manual stack at `eea53a7` with `up -d --no-recreate`, so no existing container was recreated (same container ids and creation times before and after). Measured with `free -m` and `docker stats`, 3 samples per state, idle and under a probe load (no client connected): the eight monitoring containers use 477 MiB idle and 473 MiB under load, host `used` rises 476 and 474 MiB, the images add about 3.4 GB of disk. Decision: keep it on (limit was 1.5 GiB). All nine Prometheus targets are up, Grafana `/api/health` is ok, Alertmanager starts with the Discord webhook unset, and every port is on `127.0.0.1` (`GRAFANA_BIND=127.0.0.1` set in the VM's `.env`). The runbook now has the enable and disable commands for the manual stack. Not measured: LGTM memory after days of retention, and any gameplay load. Docs only; no compose or script change.
- TLS site for the game server's `/content` and `/status` (#550): `tls/caddy/content.Caddyfile` (template for an existing Caddy; GET/HEAD of those two paths only, everything else 404, never `/metrics` or `/healthz`) and `tls/caddy/README.md`, with `docs/RUNBOOK-CLOUD-VM.md` section 13 step 8 (prerequisites, steps, verification curls, rollback, worked example) and the https client flags in section 13 step 5. The stock player refuses plain-http content, so a remote client could not load content from the stack. No compose or manifest change.
- Offline game server build enforces the SGL content id (`tools/sgl-identity`): `docker/build-offline.sh` reads the `Id` of the customer's `SglIdentity.cs` before any docker call, recomputes it when a Python 3 runs, and exits 2 with the regenerate command when the file is missing or stale. The `compile` stage of `docker/Dockerfile.gameserver-dotnet.offline` rechecks the stripped `.cs` tree (`SGL_ID_MISSING`, `SGL_ID_STALE`, `SGL_ID_ARG_MISMATCH`) and never rewrites the file, because the customer's client compiles the same one. The image gets label `io.cuvara.sgl.id` (build arg `SGL_ID`) and ENV `GAMESERVER_SGL_TREE_ID`, `GAMESERVER_SGL_TREE_ID_KIND` and `GAMESERVER_BUILD_ID`, which `/status` reports under `sgl.*`; it sets no admission knob. Tests: `tests/test_build_offline.py` (`SglIdentityDockerfileTests`, `SglIdentityCheckHeredocTests`, and the stale, missing and fresh id cases in `ScriptRunTests`). Docs: `docs/BUILD-OFFLINE.md` sections "SGL content id check" and "ENV and knobs of the image", `docs/RUNBOOK-local-dev.md`.
- Pass `GAMESERVER_REQUIRE_SGL_ID` (`0`|`1`) and `GAMESERVER_SGL_MISMATCH` (`refuse`|`warn`) through to the game server, the same way as `GAMESERVER_MIN_PROTOCOL_VERSION`: `docker-compose.yml` and `docker-compose.override.yml` use `${VAR:-}`; `agones/fleet-map-dotnet-dev.yaml`, `k8s/app/50-fleet-map.yaml` and `k8s/app/60-fleet-dungeon.yaml` read the optional `gameserver-config` keys `require-sgl-id` and `sgl-mismatch`. An empty or absent value means the server default (`0`, `refuse`), so behaviour does not change.
- `docs/REMOTE-SMOKE.md` documents the nightly remote smoke workflow `.github/workflows/nightly-remote-smoke.yml` (cron `17 22 * * *` UTC plus `workflow_dispatch`): it runs `backend/smoketest --skip-db --strict-addr` against the cloud test stack, goes green with a notice while the Environment `remote-smoke` is not configured, and on failure stays red, uploads the log as a 7-day artifact and posts to a Discord webhook. The doc lists the variables (`SMOKE_HOST` and others) and secrets (`JWT_SECRET`, `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY`, `SMOKE_DISCORD_WEBHOOK_URL`) to create, the manual run commands and how to read a failure. Not covered: a headless Unity client join and remote game-state database checks.
- `docs/DISASTER-RECOVERY.md` "Bucket notes": documented variant B, a no-delete offsite bucket used on the cloud test VM (versioning on; lifecycle expiring current versions after 35 days, noncurrent after 7 days, aborting incomplete multipart uploads after 2 days; EC2 instance role limited to one prefix with `s3:ListBucket` on the prefix, `s3:PutObject` and `s3:GetObject`, no `s3:DeleteObject`; `OFFSITE_RETENTION_DAYS=36500` so the script never prunes), with example IAM and lifecycle JSON using placeholder names. The delete-capable key stays documented as variant A. Docs only; the backup scripts are unchanged.
- `tenant/tenant.sh deploy <id> --image <ref> [--apply]` (ClickUp L7, `tenant/deploy-tenant.sh`) and `tenant/tenant.sh history <id> [--json]`. Dry run by default; `--apply` takes the tenant lock, verifies the image locally or pulls it, records the running image, stops the game server gracefully (no `-t`, so the compose stop grace period and the ADR-6 final save apply), writes `GAMESERVER_IMAGE` into the tenant env file atomically, starts `gameserver-dotnet` with `up -d --no-deps`, waits within `TENANT_DEPLOY_TIMEOUT` (default 120 s, poll `TENANT_DEPLOY_POLL`) for the container on the new image, the Redis `servers:id:<GAMESERVER_ID>` heartbeat and `/status`, then runs the same smoketest command as `stack.sh check` with the tenant's ports (`TENANT_SMOKE_TIMEOUT`, `TENANT_SMOKE_FLAGS`). Any failure restores the previous image by itself and re-checks health. Every attempt is appended to `tenant/state/history/<id>.tsv` (time, tenant, from-image, to-image, result `live`, `rolled-back`, `failed-rollback` or `aborted`, reason). After a `live` deploy the last `TENANT_IMAGE_KEEP` (default 3) images stay and older ones are removed only when no tenant or container uses them. Tests: `tests/tenant/deploy_test.sh` (run by `tenant_test.sh`). Docs: `docs/TENANTS.md` "Deploy, rollback and history". Limits: no TLS smoke pins, a signal during the swap does not roll back, one game server service.
- Offline game server build with a substituted Shared.GameLogic (ClickUp L5, ADR 0002 Follow-up 16): `docker/Dockerfile.gameserver-dotnet.offline` and `docker/build-offline.sh`. A prefetch stage restores NuGet packages from nuget.org with platform-owned project files only. The compile stage takes the customer SGL through `--build-context sgl=DIR`, deletes symlinks, FIFOs/sockets/device nodes and every file that is not `.cs`, puts the platform `Shared.GameLogic.csproj` and restore output back, proves it has no network, and runs `dotnet publish --no-restore` (NativeAOT) under `RUN --network=none`. Labels: `org.opencontainers.image.revision`, `io.cuvara.sgl.tree-id` and `io.cuvara.sgl.tree-id-kind`, `io.cuvara.sgl.version`, `io.cuvara.build.id`. The script prints every command, bounds each `docker build` with `--timeout` (default 3600 s, `BUILD_OFFLINE_TIMEOUT`), and never pushes. Tests: `tests/test_build_offline.py` (run by the existing `ci.yml` unittest step). Docs: `docs/BUILD-OFFLINE.md`. The existing `Dockerfile.gameserver-dotnet` and `publish-images.yml` are unchanged.
- Opt-in TLS certificate mounts for a single compose host (cloud test VM). `TLS_DIR` (new `.env.example` key, empty by default) makes `stack.sh` add the checked-in overlays `docker-compose.tls.yml` (nakama `<TLS_DIR>` -> `/nakama/tls`, gateway `<TLS_DIR>` -> `/etc/gateway/tls`, gameserver-dotnet `<TLS_DIR>/tls.crt` -> `/nakama/tls/tls.crt`, all read-only) and `docker-compose.override.tls.yml` (the same certificate file for gameserver-dotnet-map02; skipped by `--scratch`, which never loads the override). The game servers get the certificate file only, never the key: they run as the same uid 65532 that owns it. An overlay because compose cannot mount conditionally; with `TLS_DIR` empty the rendered config of base, base+override and base+override+agones is byte-identical to before. The `*_TLS_*`, `NAKAMA_URL` and `NAKAMA_TLS_PIN` keys still decide which hop is TLS.
- `stack.sh check` and `health` derive the Nakama scheme from `NAKAMA_TLS_CERT` (https when set) and pin the host copy `$TLS_DIR/tls.crt`: `check` passes `-nakama-tls-cert` and, when `GATEWAY_TLS_CERT` is set, `-gateway-tls-cert` (before `SMOKE_FLAGS`, which still win); `health` uses `curl --cacert`, never `-k`. Previously the smoke test always got `http://` and read `NAKAMA_TLS_CERT` (an in-container path) from the loaded `.env`, so a TLS stack could not be checked without overrides. With TLS off the smoke test command line is unchanged. `TLS_DIR` is in `STACK_OVERRIDABLE`.
- `stack.sh up` TLS preflight: refuses a `TLS_DIR` without `tls.crt`/`tls.key` and `NAKAMA_TLS_CERT` with a non-`https://` `NAKAMA_URL`; warns on mounts with every hop off, Nakama TLS without `TLS_DIR`, an https `NAKAMA_URL` without `NAKAMA_TLS_PIN`, and a `tls.key` not owned by uid 65532 (`stat -c %u`; names the `chown`), which the gateway could not read.
- `tls/make-self-signed.sh <ip-or-dns>...`: self-signed RSA-2048 certificate with SANs for the arguments plus `nakama`, `gateway`, `localhost`, `127.0.0.1`; writes `tls/certs/tls.crt` (0644) and `tls.key` (0400, chowned to 65532:65532 as root, otherwise prints the `chown`); never prints the key; refuses to overwrite a pinned pair without `TLS_FORCE=1`, and after a replacement prints the `docker compose ... up -d --force-recreate` command for the four services (running containers keep the old certificate, and `stack.sh` passes no flags to compose). `tls/certs/` and key/cert files under `tls/` are git-ignored.
- `tests/stack_tls_test.sh` (70 checks, offline, stubbed compose/go/curl; 22 of them fail against the stack.sh that predates TLS_DIR) and its `tests/test_stack_tls.py` wrapper: TLS-off command lines and compose file selection unchanged, TLS-on overlays, scheme, pins, sealed+TLS derivation, the refusals, and the certificate helper.
- `docs/RUNBOOK-CLOUD-VM.md` §13: TLS on gateway and Nakama plus `GAMESERVER_SEALED=require` on the manual stack, in two verified stages (TLS first, B1; sealing only after it passes, B2) - certificate, `.env` keys, `up`, `health`/`check`, expected log lines, the `encoding_cannot_seal` negative test, client flags and PEM placement, certificate replacement with a forced recreate, rollback in reverse order.
- `test-cloud` environment for the cloud test VM: an `environments.tsv` row (port base +30, `/opt/rpg-mmo-test-cloud`, project `rpg-mmo-test-cloud`), a `cd.yml` dispatch option and deploy path through a self-hosted runner on the VM (labels `self-hosted,test-cloud`). The path is skipped with a notice until the repository variable `TEST_CLOUD_ENABLED` is `true`; `TEST_CLOUD_AUTO_DEPLOY` chains it after a develop deploy. Owner steps are in `docs/RUNBOOK-CLOUD-VM.md` section 12 and `docs/CICD.md`.
- Game server runtime hardening in `docker-compose.yml`: user 65532, read-only root filesystem with a `/tmp` tmpfs only, `cap_drop: ALL`, `no-new-privileges`, a pids limit of 256, and an internal `gameserver-data` network so the game server reaches only Redis, Postgres, Nakama and the OTLP collector inside the stack. `preflight-isolation.sh` check 5 verifies each control; `tests/test_runtime_hardening.py`; `docs/SECURITY.md` lists what is enforced and what is not (internet egress and host addresses are not blocked without the documented host firewall rules).
- Tenant isolation harness: `tests/isolation/isolation-check.sh` (static cross-tenant check of projects, containers, networks, volumes, ports, databases, credentials and mounts) and `tests/isolation/noisy-neighbour.sh` (live noisy-neighbour run; prints the plan by default, needs `--apply` and `--scratch-host-ack`, writes expected values before measuring; tolerances are unmeasured proposals). Tests `tests/isolation/isolation_test.sh` (56 cases, no docker). `docs/TENANT-ISOLATION.md` lists the gaps a compose-per-tenant setup cannot close.
- `db/offsite-backup.sh`: encrypt the newest local PostgreSQL and Redis dump set with age to public-key recipients and upload it to an S3-compatible bucket (AWS S3, R2, B2, MinIO through `OFFSITE_S3_ENDPOINT`); dry run by default, `--apply` to act, size-verified uploads, manifest with ciphertext sha256, retention by `OFFSITE_RETENTION_DAYS`; fails closed and never uploads plaintext.
- `db/offsite-restore.sh`: list complete off-host sets, download one, verify size and sha256 of each ciphertext against `manifest.txt` before decrypting with an age identity given by path, and print (or with `--yes` run) the `restore.sh` / `redis-restore.sh` commands in the order meta, gamestate, redis.
- Offline tests `db/tests/offsite_backup_test.sh` (134 checks) and `db/tests/offsite_restore_test.sh` (72 checks) with age and aws shims. They are not yet run by `ci.yml`.
- `OFFSITE_*` keys in `.env.example` (empty, commented).
- `docs/DISASTER-RECOVERY.md`: "Off-host backups" section with key custody, bucket notes, systemd timer and cron line, restore walkthrough, and RPO/RTO targets kept apart from measured numbers, with unmeasured parts marked.
- `tenant/tenant.sh` verb facade: `list [--json]`, `status <id> [--json]` (read-only compose ps), `start|stop <id> [--apply]`. Each prints the exact compose command and runs it only with `--apply`. `start` runs the isolation preflight first, and `stop` never removes volumes.
- `node-exporter` service in the `monitoring` profile (in-network only, read-only host mounts, `NODE_EXPORTER_VERSION`/`NODE_EXPORTER_CPU_LIMIT`/`NODE_EXPORTER_MEM_LIMIT`) and Prometheus job `node`.
- Host alerts: `HostRootFilesystemUsageHigh` (>80% for 10m, warning), `HostRootFilesystemUsageCritical` (>90% for 5m, critical), `HostMemoryAvailableLow` (<10% available for 10m, warning), `HostMetricsDown`.
- CD writes the optional GitHub Environment secret `ALERTMANAGER_DISCORD_WEBHOOK_URL` into the generated `deploy/.env` (never echoed); an empty secret prints a `::warning::` and the deploy continues.
- Per-service resource limits: every service in `docker-compose.yml` and `docker-compose.override.yml` has `deploy.resources.limits` with `cpus` and `memory`, parameterised by `<SERVICE>_CPU_LIMIT` and `<SERVICE>_MEM_LIMIT` with defaults in `.env.example`, so one stack cannot starve another on a shared host. Some defaults are sourced from the k8s manifest `resources:` blocks; the rest are provisional and unmeasured. `tenant/provision-tenant.sh` writes the limit keys into each tenant env file, and `preflight-isolation.sh` warns (never fails) on a service without limits. New `tests/test_resource_limits.py` and new cases in `tests/tenant/tenant_test.sh`. No CCU or player count is implied by any default.
- `tenant/deprovision-tenant.sh --apply` runs one read-only `docker ps -a --filter label=com.docker.compose.project=rpg-t-<id>` and refuses (exit 1, nothing changed) while any container of the tenant exists, or when docker fails (fail closed). New `--force` skips the refusal and prints a warning. The tenant scripts are now mode 100755.
- CI job `test-deploy-scripts` in `.github/workflows/ci.yml` runs `tests/tenant/tenant_test.sh` and `tests/stack_advertise_test.sh` (bash only, no docker, no secrets, no `needs`).
- `stack.sh check_secrets` (run by `stack.sh up` and `stack.sh check-secrets`) refuses well-known dev values on a non-dev stack, naming the variable and suggesting `openssl rand -hex 32`: `NAKAMA_SERVER_KEY` empty or `defaultkey`, `NAKAMA_HTTP_KEY` empty or `defaulthttpkey`, `JWT_SECRET` empty or `dev-secret-change-me`, `JOIN_TOKEN_SECRET` empty or `dev-join-secret-change-me`, `POSTGRES_GAME_APP_PASSWORD` empty or `localdev-app`; an empty `TRANSPORT_KEY` only warns. A stack is dev when `--scratch` is used or `DEPLOY_ENVIRONMENT` is unset, empty, `local` or `scratch`; any other `DEPLOY_ENVIRONMENT` is strict, and `STACK_SECRETS_STRICT=1` forces strict anywhere. Local dev is unchanged. Tests: `tests/secure_defaults_test.sh`, `tests/test_secure_defaults.py`. Docs: `docs/CICD.md` §5, `docs/RUNBOOK-CLOUD-VM.md` §4. No new GitHub variable or secret name.
- `cd.yml`: comment at `NAKAMA_TLS_CERT` / `NAKAMA_TLS_KEY` stating they are in-container file paths (so they stay `vars`) and that the private key file is provisioned on the host. No behavior change.
- `docs/RUNBOOK-CLOUD-VM.md`: runbook from a fresh Ubuntu 24.04 (x86_64) VM to a running single-host cloud test stack - Docker install, deploy key and clone, `.env` with every secret generated, firewall ports from the base and override compose files, `stack.sh up`/`health`/`check`, client launch flags, backups, upgrade and teardown. Linked from `docs/README.md`.
- Tenant spike: `tenant/provision-tenant.sh` and `tenant/deprovision-tenant.sh` plan one isolated compose stack per customer on one host (own compose project, container prefix, first-fit 18-port block clear of every `environments.tsv` row, other tenants and fixed scratch/override/k3d ports, every secret from `openssl rand -hex 32`), record it in the gitignored `tenant/state/` registry and print the compose commands; dry run by default, `--apply` writes files, neither starts or stops containers. _Correction: `deprovision-tenant.sh` does query docker, read-only (see the `--apply` refusal entry above); `provision-tenant.sh` never calls docker. A tenant runs the `realtime` profile only, not `monitoring` or `storage`._ Offline tests in `tests/tenant/tenant_test.sh`; docs in `docs/TENANTS.md`. Run `down` before `deprovision-tenant.sh --apply`: it removes the env file the printed `down` commands need.
- Alertmanager (monitoring profile) routing warning/critical alerts to a Discord webhook read from `ALERTMANAGER_DISCORD_WEBHOOK_URL` (never in git); redis_exporter and postgres_exporter scrape jobs (`redis`, `postgres-meta`, `postgres-game`); alert rules for gateway/game server target down, game server tick overrun ratio, Postgres down, Redis down, gateway Redis unreachable and Redis memory above 80% of maxmemory; CD ships `alertmanager.yml` and restarts alertmanager on a monitoring config change; `make monitoring-down` stops the new services; `docs/MONITORING.md` Alerting section with test-fire steps. _Superseded: CD now writes `ALERTMANAGER_DISCORD_WEBHOOK_URL`, and `node-exporter` with host disk and memory alerts exists (entries above)._
- S3-compatible object storage for assets (ADR-34 decision 11, ops leg). Compose: service `minio` (`minio/minio:RELEASE.2025-04-22T22-12-26Z`, profile `storage`, volume `minio-data`, S3 API on host port `MINIO_PORT` default `9400` because 9000 is the game server's and 9300/9301 are used by `stack.sh --scratch` and `encoding-sweep.sh`, console on `127.0.0.1:MINIO_CONSOLE_PORT` default `9401`, healthcheck `mc ready local`) and the one-shot, idempotent `minio-buckets` (`minio/mc:RELEASE.2025-04-16T18-13-26Z`): bucket `rpg-assets` (`MINIO_BUCKET`), an anonymous policy applied with `mc anonymous set-json` that allows only `s3:GetObject` under `assets/*` and `content/*` (no anonymous listing, write or other key), and the uploader user with policy `rpg-assets-upload` (put/get/delete under the two prefixes, list on the bucket); root credentials are used only by the bootstrap. Credentials are `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD`, `MINIO_UPLOAD_ACCESS_KEY`, `MINIO_UPLOAD_SECRET_KEY`, defaulting to published dev placeholders.
- k8s data tier: `k8s/data/minio.yaml` (headless Service `minio`, ports `s3` 9000 and `console` 9001; StatefulSet `minio`, one replica, non-root, health probes, 10Gi `data` PVC) and `k8s/data/job-minio-buckets.yaml` (ConfigMap `minio-bucket-policy` with both policies, Job `minio-buckets` running the same steps), both listed in `k8s/data/kustomization.yaml`; Secret `minio` with the four keys in `k8s/data/secrets.example.yaml` (placeholders only), referenced by name and key; `k8s/data/README.md` section.
- `environments.tsv` reserves the MinIO host ports per row: dev `9400,9401`, production `9410,9411`, staging `9420,9421`.
- `docs/OBJECT-STORAGE.md` (new runbook): endpoints, GitHub Environment variables `MINIO_PORT`, `MINIO_CONSOLE_PORT`, `ASSET_PUBLIC_BASE_URL`, key layout `assets/<game>/<sha256>.<ext>` and `content/<game>/<content version>/`, both policies verbatim and why listing is not public, setup and verification for compose and k8s, credential rotation, a CDN in front later, R2/S3 as an alternative, the risk that MinIO's community images are frozen at the pinned release; linked from `docs/README.md`.
- `tests/test_object_storage.py`: offline render checks of the compose and k8s object storage (persistent storage, prefix-limited anonymous policy, secrets referenced only, no real key material).
- Nothing was started on a host or applied to a cluster. Known gaps, not fixed here: `cd.yml` neither writes the `MINIO_*` values into `deploy/.env` nor claims the MinIO ports in `ISOLATION_PORTS`, which is why both MinIO services sit behind the compose profile `storage` that no CD deploy enables (otherwise staging or production would start MinIO on dev's ports with placeholder credentials); `stack.sh --scratch` does not offset `MINIO_PORT`; `dev-up.sh` does not check that Secret `minio` exists; no k8s environment exposes MinIO publicly; MinIO is neither backed up nor monitored.
- Studio hub, `k8s/hub/15-admission-policy.yaml`: a `ValidatingAdmissionPolicy` and its `ValidatingAdmissionPolicyBinding`, both `studio-hub-restart-only`. A `matchCondition` limits it to the user `system:serviceaccount:rpg-k8s-hub:studio-hub`; for an UPDATE of a Deployment it allows the request only when nothing changed except the pod template annotation `kubectl.kubernetes.io/restartedAt` (nine validations at first, twelve since the live QA of round 2, see Fixed: the whole pod spec, template labels, template finalizers, every other template annotation neither added nor removed, replicas/selector/strategy/revisionHistoryLimit/progressDeadlineSeconds, minReadySeconds/paused, the Deployment's labels and annotations; each expression is explained next to it and written with `has()` for absent maps). `failurePolicy: Fail`, `validationActions: [Deny]`, a clear message. The binding has no namespace selector (the hub has a Role in every game namespace `render.py` creates later and no label is common to exactly those; a selector would fail open on a new one), which is safe because the policy is keyed on the username.
- Studio hub `k3s/hub_contract.py`: `POLICY_SPEC` and `BINDING_SPEC` (the expected policy, single copy in code, defaults filled in on both sides), `policy_problems`, `check_admission_manifests`, `outside_namespaces_problems`, `secrets_problems`; CLI `policy --kind policy|binding`, `secrets` and `bindings --scope all-namespaces --expected NS,...`. `k3s/validate-manifests.py` knows the two new kinds.
- Studio hub `cluster.hub_rbac` additionally FAILs when the policy or its binding is absent, unreadable (an API older than Kubernetes 1.30) or differs from the repository's (an expression, `matchConditions`, `failurePolicy`, the resource rules, an exclusion, a `namespaceSelector` or `paramRef`, `validationActions` other than `[Deny]`, another `policyName`), when a RoleBinding in ANY namespace outside the expected list names the account (as ServiceAccount, User or Group; one `kubectl get rolebindings -A`), and when a Secret of type `kubernetes.io/service-account-token` exists for the account in `rpg-k8s-hub` (a `jsonpath` over names and types: no `data` is requested; none is documented). Not seen, documented: a broad role bound to Group `system:authenticated`.
- `k8s/dev-up.sh` preflight (`# BEGIN studio hub preflight`, before the data tier is applied; reads only): stops with an error, applying nothing, when the API server does not serve `admissionregistration.k8s.io/v1` ValidatingAdmissionPolicy (Kubernetes older than 1.30) and when a non-default game in `gateway-config`'s `games` has no Role `studio-hub`, naming each game and its `render.py ... | kubectl apply` command. The apply block now applies the policy before the Role, and a failed apply of the policy stops the script (exit 1, not a warning) without applying the Role.
- Offline tests: `verify/tests/hub_rbac_test.sh` (every policy, binding, outside-binding and legacy-token case above; the "no Secret was read" invariant now allows only the one names-and-types listing), `verify/tests/dev_up_hub_test.sh` (both blocks, 49 cases), `k3s/tests/test_hub_contract.py` (`AdmissionPolicy`, `WriteSurface`, `OutsideNamespaces`, `LegacyTokenSecrets`, `NewCli`: the policy's text and each departure from it, that every DeploymentSpec field is covered, that no write rule other than `patch deployments` carries a pod template, no StatefulSet/ReplicaSet/DaemonSet write). **Not proven offline:** no CEL evaluator is available to the repository's toolchain (no `cel-go` in the module cache, no Python CEL package), so the expressions are pinned as text and not evaluated; the server-side dry runs in `docs/RUNBOOK.md` ("Studio hub: the live check", restart allowed; image, env, privileged/hostPath, replicas and label changes denied; an admin change unaffected; whether Agones serves `fleets/scale`) are the proof and have not been run.
- `docs/RUNBOOK.md`: "Studio hub: the live check" (corrected command list: a context guard, the token in a mode-600 file through a `tokenFile` kubeconfig and never on a command line, `verify.sh --layer 1` since `--only` does not exist, the policy cases as server-side dry runs, a `patch fleets` negative, a revoke retry loop, cleanup) and "Deploying the hub to an existing cluster".
- Studio hub identity on the k8s stack (the hub is an operator web tool outside the cluster): `k8s/hub/` holds the namespace `rpg-k8s-hub` (nothing ever runs in it, so the only way to act as the hub is a token an operator minted), the ServiceAccount `studio-hub` (`automountServiceAccountToken: false`) and, in `20-rbac.yaml`, a Role + RoleBinding `studio-hub` in `rpg-k8s-realtime` (realtime shape) and `rpg-k8s-data` (data shape: the first six rows, no Agones group). Every non-default game namespace `rpg-k8s-realtime-<game>` gets the same realtime-shape pair from `k8s/games/render.py`. Reads: pods, `pods/log`, events (both API groups), services, Deployments, StatefulSets, ReplicaSets and the Agones Fleets, GameServers, GameServerSets, FleetAutoscalers. Writes: delete pods and GameServers, patch Deployments (rollout restart), scale a Fleet through `fleets/scale`, patch and update FleetAutoscalers, create GameServerAllocations. No Secrets and no ConfigMaps in any namespace, no ClusterRole outside the opt-in file, and nothing in `rpg-k8s-hub`, `rpg-k8s-logging`, `agones-system` or `kube-system`. The exact rule table is in `k8s/README.md`, "The Studio hub identity".
- Studio hub decisions: its own namespace rather than `rpg-k8s-realtime` (a ServiceAccount can be mounted by any pod in its namespace); `fleets/scale` rather than `patch fleets` (a patch could rewrite the whole template, the subresource only moves replicas); no StatefulSet restart (each database and Redis has one replica, so deleting the pod is the restart); no ConfigMaps. Costs stated in `k8s/README.md` and in the manifest comments: `patch deployments` cannot be narrowed to a restart by RBAC; the admission policy `studio-hub-restart-only` (see the Security entry below) is what narrows it. Without that policy the token could change a pod template (a privileged hostPath pod, i.e. root on the node), not merely read a Secret through `pods/log`; with it the token is still an operator credential (delete pods, scale fleets to zero, edit autoscalers). An earlier wording of this entry called the cost "an indirect path to a Secret value" and said the hub "cannot run anything in a pod": both were wrong without the policy.
- `k8s/hub/optional/node-access.yaml`: opt-in ClusterRole + ClusterRoleBinding `studio-hub-nodes` (`nodes` get/list/watch/patch, `pods` list, `pods/eviction` create) for cordon and drain, in a subdirectory so no glob picks it up; `dev-up.sh` never applies it. Costs: `pods list` and `pods/eviction create` are cluster-wide, and `patch nodes` covers labels and taints. Without it the hub shows node features as not granted. Decision: the node ClusterRole grants no owner reads (no `apps/daemonsets` get), so the hub's drain is its own eviction loop over pods listed by node; a kubectl-style drain that looks up owners is not supported with this identity.
- `docs/RUNBOOK.md` (new), "Studio hub token" and "Studio hub: node access": mint a time-bounded token bound to an empty Secret (`kubectl create token --bound-object-kind Secret`, recommended 720h, with the trade-off against a never-expiring Secret token), read its expiry, rotate, revoke (the binding Secret, or the ServiceAccount), read the cluster CA, the SSH forward to the node's loopback API port and the rule that the API certificate must be valid for the name the hub dials (`tls-san` otherwise, an operator action this change does not make), enable and disable the node ClusterRole, and check the grant. Statements about the k3s API port and certificate that `K3S.md` and `VPS-SETUP.md` do not support are marked unverified. SelfSubjectRulesReview needs no extra grant (Kubernetes' default `system:basic-user` binding); it is per namespace, so the hub must be configured with its namespaces.
- `k3s/hub_contract.py` is the single copy of the allow-list in code (realtime, data, node); `k3s/validate-manifests.py` runs its checks, and `k3s/tests/test_hub_contract.py` shows each rule rejecting a mutation. `k8s/dev-up.sh` applies exactly `k8s/hub/00-namespace.yaml`, `10-serviceaccount.yaml`, `15-admission-policy.yaml` and `20-rbac.yaml` (the policy before the Role) and, in its end-of-run block, warns for a listed game namespace that has no Role `studio-hub` (a preflight earlier in the script now stops for it, see Added): the per-game pair is applied by `render.py | kubectl apply -f -`, not by `dev-up.sh`.
- `k8s/verify`: check `cluster.hub_rbac` (layer 1, declared per target by `VERIFY_HUB_RBAC`, set to `rpg-k8s-hub/studio-hub` in `k8s-dev` and `k8s-stg`): FAIL when the ServiceAccount is missing, when a Role differs from the allow-list by one triple in either direction (rules compared, not names), when a Role or RoleBinding is missing or a binding has another subject or `roleRef`, when another binding names the account (as a ServiceAccount, as User `system:serviceaccount:rpg-k8s-hub:studio-hub` or as Group `system:serviceaccounts:rpg-k8s-hub` / `system:serviceaccounts`; `system:authenticated` is not covered, since Kubernetes binds its own defaults to it), when `gateway-config` cannot be read (NotFound or another error: the game list is unknown, so the per-game Roles are unverified; an existing ConfigMap with an empty `games` still PASSes over realtime and data), or when the node ClusterRole is not exact; PASS says whether node access is granted. Blind spot, documented: RoleBindings are read only in the expected namespaces (`rpg-k8s-realtime`, `rpg-k8s-data` and the games in `gateway-config`). Offline tests with fixtures (`verify/tests/hub_rbac_test.sh`, `dev_up_hub_test.sh`), including a rendered non-default game, run in the CI offline deploy job.
- Deploy consequence, stated exactly: because both k8s targets declare the hub, `cluster.hub_rbac` FAILs where `k8s/hub` was not applied. **A cluster that serves only the default game needs no manual step**: CD's `dev-up.sh` applies `k8s/hub` (the admission policy, then the Roles) before `verify` runs. **A cluster whose `gateway-config` `games` names a non-default game must have that game's namespace re-rendered and applied BEFORE this change is deployed**: `python backend/deploy/k8s/games/render.py --game <game> --nakama-tls <on|off> | kubectl --context <ctx> apply -f -` for each such game (read `k8s/games/README.md` first: the apply also re-applies the game's fleet and quota), then `k8s/dev-up.sh`. Without that, `dev-up.sh`'s new preflight stops the run before the data and app tiers change (before the preflight the same state failed `verify` after the stack was already updated and restarted). The cluster must also serve `ValidatingAdmissionPolicy` v1 (Kubernetes 1.30 or newer; documented clusters run k3s v1.31.5 and v1.34.1, a VPS k3s is installed unpinned).
- Docs: `k8s/README.md` (what the hub can and cannot do, the rule table, decisions, costs), `k8s/verify/README.md`, `k8s/games/README.md`, `docs/README.md`, `CLAUDE.md`.
- Compose log shipping: container stdout of the stack's compose project is shipped to the Loki bundled in `lgtm`. Two services in the `monitoring` profile: `alloy` (`grafana/alloy`, `ALLOY_VERSION`, default `v1.11.3`, config `monitoring/alloy/config.alloy`, read positions in the `alloy-data` volume, no published port, no Docker socket) and `docker-socket-proxy` (`tecnativa/docker-socket-proxy`, `DOCKER_SOCKET_PROXY_VERSION`, default `0.3.0`; the only container that mounts the socket, GET-only on container, network, ping and version endpoints, on an `internal` network with no published port). Reading the engine's log files was rejected because Docker Desktop/WSL hosts cannot bind-mount that directory from the deploy directory. Residual risk: container inspect exposes each container's environment, secrets included, to the collector; `CONTAINERS=1` also lets `archive`, `export` and `GET /containers/{id}/attach/ws` through, untested. Details and decision record: `docs/MONITORING.md` §Logs.
- Loki labels are exactly `env` (`DEPLOY_ENVIRONMENT`), `service` (the compose service name, except that every game server service is `gameserver`: one canonical value per role, table in `docs/MONITORING.md`, shared with the k8s collector), `level` (parsed from JSON lines only, one spelling per level, `unknown` for plain or unparseable lines), and on game servers `game` and `server_id` from the new compose labels `cuvara.log.game` / `cuvara.log.server_id` (default game `cuvara`). A stream without `game` is stack-wide. Only containers of this compose project are collected (`COMPOSE_PROJECT_NAME`); lines are shipped unchanged. Spellings written: gateway `INFO WARN ERROR DEBUG`, Nakama `info warn error debug dpanic panic fatal`, game server JSON logger `TRACE DEBUG INFO WARN ERROR CRITICAL` (`information` and `warning` are accepted only as aliases). The C# game server logs JSON by default; there is deliberately no regex for the plain .NET header (it would split one event over two streams), so its lines ship with `level="unknown"` for as long as `GAMESERVER_LOG_FORMAT=text` is set.
- Loki retention of 7 days: `monitoring/loki-config.yaml` replaces the image's Loki config (copy of `grafana/docker-otel-lgtm` v0.11.15 plus the `compactor` and `limits_config` blocks, which upstream does not have; compared with the repository file at the tag on 2026-11-16, not with the file inside the image, which is on the first-live-run list; re-copy on an `OTEL_LGTM_VERSION` bump), because the image has no extra-args hook for Loki. Loki is published on `127.0.0.1` only, with a literal bind and no `LOKI_BIND`, on a port per environment (`LOKI_PORT`: dev 3100, production 3110, staging 3120, scratch stack 4100) reserved in `environments.tsv` and checked by `preflight-isolation.sh`, which also treats `alloy` and `docker-proxy` as stack containers.
- CD: `monitoring/alloy/config.alloy`, `monitoring/loki-config.yaml` and `monitoring/alerts.yaml` (bind-mounted into `lgtm`, missing from the list before) are in the required bundle files; `LOKI_PORT` and an optional `ALLOY_VERSION` go into `deploy/.env`; `alloy` is restarted with `lgtm` when the monitoring config changed. `cd.yml` resolves `LOKI_PORT` from the environment when no GitHub Environment variable is set (dev 3100, staging 3120, production 3110, the rows of `environments.tsv`; an explicit `vars.LOKI_PORT` still wins), so no human step is needed before the first staging or production deploy.
- `monitoring/check-log-shipping.sh`: live check against a running `monitoring` profile (Loki bound to loopback, retention 168h with the compactor on, a JSON (`WARN` -> `warn`) and a plain marker line found with the expected labels, gateway and game server streams when `realtime` is up; the game server stream must carry a real level and the check FAILs with a pointer to JSON logging when it is `unknown`). `tests/test_log_shipping.py`: offline tests for the compose file, Alloy config, Loki config and `environments.tsv`, run by the `test-deploy-offline` job in `ci.yml`. Not verified: the live check has not been run and no stack was started, so no line has been seen in Loki and the bundled Loki and Alloy have not been observed loading their configs.
- Docs: `docs/MONITORING.md` (Logs section; stale file, port, variable and Grafana Cloud statements updated), `docs/RUNBOOK-local-dev.md` (seeing logs, the check, a missing line), `docs/README.md`, `docs/CICD.md` (Loki port, `LOKI_PORT` human step).
- k8s log shipping: pod logs of every `rpg-k8s-*` namespace are shipped to the same Loki by an Alloy DaemonSet (`grafana/alloy` `v1.11.3`, the compose `ALLOY_VERSION`) in its own namespace `rpg-k8s-logging` (`k8s/logging/`: namespace with Pod Security `restricted` in `warn`/`audit`, ServiceAccount `rpg-log-collector`, Roles, ConfigMaps `alloy-env` and `alloy-config`, the DaemonSet, the selector-less Service `loki`, `connect-loki.sh`). Logs are read through the Kubernetes API (`discovery.kubernetes` + `loki.source.kubernetes`), only for the pods of the DaemonSet's own node. **RBAC: no ClusterRole and no hostPath.** Each collected namespace (`rpg-k8s-realtime`, `rpg-k8s-data`, `rpg-k8s-logging`, and every `rpg-k8s-realtime-<game>`) has a Role and RoleBinding `rpg-log-collector` of exactly two rules: `pods` get/list/watch and `pods/log` get. The pod object shows literal env values and only the `secretKeyRef` names of Secret-backed ones, never Secret values; the collector cannot read Secrets or ConfigMaps. The container is non-root, with a read-only root filesystem, all capabilities dropped and the `RuntimeDefault` seccomp profile.
- k8s labels: `env` from ConfigMap `alloy-env` (set by `dev-up.sh`: `DEPLOY_ENVIRONMENT`, else `dev` for `k3d-rpg-dev` and `staging` for `k3d-rpg-stg`; another context must set it or `dev-up.sh` stops before applying anything), `service` = the container name, which is the canonical value (the container `postgres` of the StatefulSet `postgres-game` is relabelled `postgres-game`), `level` from the compose collector's shared stage, and on game server pods (Agones role label) `game` from the namespace (`rpg-k8s-realtime` is `cuvara`, `rpg-k8s-realtime-<game>` is `<game>`) and `server_id` = the pod name, which is the id of the Redis registry. The gateway and the data namespace have no `game`. The `level` stage is not copied by hand: `k8s/logging/generate-config.py` copies it from `monitoring/alloy/config.alloy` between its `shared level pipeline` markers into the generated `40-alloy-config.yaml` (`--check` fails on drift, CI runs it).
- How the DaemonSet reaches Loki (decision of the run lead, option A): `k8s/logging/connect-loki.sh` attaches the compose `lgtm` container to the cluster's Docker network (`k3d-<cluster>`) and writes its address into the EndpointSlice `loki-lgtm` of the Service `loki`; no port is published and the loopback bind of Loki is unchanged. **Residual risk:** the attach joins the whole `lgtm` container to that network, so every pod of that cluster can reach everything `lgtm` listens on, not only Loki: Loki (read and write, no authentication), Prometheus (query API, no authentication), the OTLP ports (send telemetry in, no authentication) and the Grafana login; Loki, Grafana, Prometheus and OTLP bind all interfaces inside the container (inferred from how Docker publishes them and from `loki-config.yaml`, not observed), the others in the image were not checked. A compromised pod of one game could read another game's logs and metrics on that cluster; a recreated `lgtm` loses the attachment until the script or `dev-up.sh` runs again. Option B (an authenticated push-only proxy in compose, attached to the cluster network instead of `lgtm`, so a pod could push logs and nothing else) is the recorded follow-up; a NetworkPolicy was considered and not done. This concerns dev and staging k3d only (production runs compose). When docker cannot be asked at all (a `docker ps` that exits non-zero with no output: daemon down, or docker missing) the state of `lgtm` is unknown, not stopped: the script warns and leaves the existing EndpointSlice as it is; it deletes it only when docker answered and the container is not listed, or it has no address after the attach (fixtures in `k8s/logging/tests/test_connect_loki.py`).
- `k8s/dev-up.sh` resolves the environment before its first apply and applies the collector (namespace, ServiceAccount, Roles, `alloy-env` with the environment and the namespace list, config, DaemonSet, Service), restarts the DaemonSet when one of its ConfigMaps changed, warns about a game namespace without the Role, runs `connect-loki.sh` (a missing `lgtm` warns and does not fail the deploy) and waits for `daemonset/alloy`. A collector that does not become Ready within `LOG_ROLLOUT_TIMEOUT` only warns (a `::warning::` line and a WARN with the log tail and the commands to look at it): logs are not in the client path, `verify`'s `cluster.log_collector` FAILs on it, and CD runs verify after the script, so the deploy still fails there, after the rest of the stack is up and verified. Offline test: `k8s/verify/tests/dev_up_logging_test.sh`.
- `k8s/verify`: check `cluster.log_collector` (layer 1, declared per target by `VERIFY_LOG_COLLECTOR`, set to `rpg-k8s-logging/alloy` in `k8s-dev` and `k8s-stg`, which also list `rpg-k8s-logging` in `VERIFY_NAMESPACES`): FAIL when the namespace or DaemonSet is absent, desired is 0 or ready differs from desired; WARN when Ready but the Service `loki` has no EndpointSlice address; SKIP when a target declares none. Shown offline with fixtures by `verify/tests/log_collector_test.sh`.
- Log knobs in the k8s ConfigMaps: `gateway-config` `log-level` (`LOG_LEVEL`, default `info`), and `gameserver-config` `log-level` (`GAMESERVER_LOG_LEVEL`, default `Information`) and `log-format` (`GAMESERVER_LOG_FORMAT`, default `json`), read with `optional: true` by the gateway and both fleets; `games/render.py` copies them into every game's ConfigMap and renders the per-game `rpg-log-collector` Role and RoleBinding. The game server reads both; it logs JSON by default and `text` gives level `unknown`.
- Log knobs forwarded on every deployment path: `docker-compose.yml` (`gameserver-dotnet`) and `docker-compose.override.yml` (`gameserver-dotnet-map02`) pass `GAMESERVER_LOG_LEVEL` (default `Information`) and `GAMESERVER_LOG_FORMAT` (default `json`), `.env.example` documents both (commented out, with the allowed values and why `json` matters to the collector), and `agones/fleet-map-dotnet-dev.yaml` reads them as optional `configMapKeyRef` of `gameserver-config` keys `log-level` and `log-format`, like the k8s fleets. Stale wording that said the knobs are ignored, or not forwarded by compose, until the `gameserver-json-logs` task is in the image is corrected in the manifests, `games/render.py`'s neighbours, `monitoring/alloy/config.alloy` (comments in the shared level block; `k8s/logging/40-alloy-config.yaml` regenerated), `check-log-shipping.sh` and the docs.
- `k3s/logging_contract.py` and `k3s/validate-manifests.py` enforce the collector contract offline (no ClusterRole, a Role of exactly the two rules, a hardened DaemonSet, a selector-less Service `loki`, the per-game Role and log keys); offline tests in `k8s/logging/tests/` and `k3s/tests/`, run by the `test-deploy-offline` job in `ci.yml`.
- Docs: `docs/MONITORING.md` (§Logs on k8s: the flow, the decision record and residual risk, exactly what the RBAC allows, the label contract on k8s, LogQL examples, the known gap and the list for the first live run), `docs/RUNBOOK-local-dev.md` (checking the collector, re-attaching Loki, changing a log level and what restarts), `k8s/README.md`, `k8s/verify/README.md`, `k8s/games/README.md`, `k8s/app/README.md`, `docs/K3S.md`, `docs/README.md`. Not verified: nothing was applied to a cluster, so no line has been seen arriving in Loki, Alloy has not been observed loading the generated config, and it has not been observed that a pod reaches the `lgtm` container's address on the k3d network.
- Known gap, not fixed here: in `DEPLOY_MODE=k8s`, `cd.yml` neither starts nor updates `lgtm` nor the compose collector, so nothing guarantees that the Loki the cluster collector pushes to is running. Not fixed here (`cd.yml` and `docker-compose.yml` were out of scope). Follow-ups: that, an external Docker network in `docker-compose.yml` so that a recreated `lgtm` keeps the attachment, and option B.

### Changed
- Stale comments corrected in `docker-compose.yml`, `docker-compose.override.yml`, `.env.example` and the `stack.sh` header: the Unity client can speak TLS to the gateway (pinned, `-cuvara-gateway-tls`), and the smoke test can seal over protobuf, so a `require` stack is verifiable. The commented-out certificate mounts are replaced by pointers to the overlay. `docs/RUNBOOK-CLOUD-VM.md` §4 and §7 no longer say not to enable TLS.
- Deploying this version recreates `redis`, `postgres-game`, `nakama`, `lgtm` and the game servers once, because of the new game server networks.
- The registry tests in `tests/test_log_shipping.py` and `tests/test_object_storage.py` cover four environments.
- Deprovision `--apply` retires the tenant env file to `tenant/state/retired/<id>.env` instead of deleting it.
- The tenant state lock waits up to `TENANT_LOCK_TIMEOUT` seconds (default 30), so concurrent provisions serialise and get distinct port blocks.
- `make monitoring-down` also stops and removes `node-exporter`.
- `docs/DATABASE.md` links the off-host copy from the scheduling section.
- `monitoring/alerts.yaml` no longer lists "no host disk rule" as a known gap.

### Fixed
- Tenant scripts: the state lock no longer relies on `mkdir` being atomic. uutils coreutils `mkdir` (the default on GitHub's newer Ubuntu runners) returns success when a concurrent `mkdir` of the same directory wins, so two provisions could hold `.lock` at once, allocate the same port block and lose a registry row. Ownership is now claimed by creating `.lock/pid` exclusively (noclobber/O_EXCL), release happens only from the owning main shell, and provision/deprovision verify they still hold the lock before publishing. New test: a held lock stays held even when `mkdir` lies; the concurrent-provision test prints the compared values on failure.
- Re-provisioning a tenant id that has a registry row, env file, retired env file or Docker volumes is refused by default. `--reuse-secrets` reuses the stored secrets and never generates new ones against old databases.
- A hand-set Alertmanager webhook in `deploy/.env` was wiped by every deploy; CD now supplies it.
- `READINESS-GATES.md` G7 and the ADR-7 threshold table (`backend/docs/ARCHITECTURE-DECISIONS.md`) now state the game server pod memory threshold as < 256Mi, the Agones memory limit (request 128Mi), matching the fleet manifests.
- `stack.sh` no longer exits silently with status 1 on every subcommand on non-WSL hosts when `STACK_ADVERTISE_HOST` is unset (`advertise_gameplay_addr` returned the failed test status under `set -e`). Regression test `tests/stack_advertise_test.sh`.
- `docs/RUNBOOK.md`, "Studio hub token": the k3d row no longer says the hub dials k3d's published API port directly with no SSH forward. The hub reaches a Kubernetes API only through an SSH host, so a k3d dev cluster needs one from which the published port is reachable. This was found in the hub's live check on k3d (StudioHub ledger K8S-127). Docs only.
- Studio hub, `cluster.hub_rbac` no longer FAILs on a stock cluster (live QA round 2, k3s v1.35.5). Kubernetes' default `ClusterRoleBinding` `system:service-account-issuer-discovery` binds Group `system:serviceaccounts`, and the check counted that as a binding that names the hub, so `verify.sh --target k8s-dev` was red after a clean `dev-up.sh` and CD in `DEPLOY_MODE=k8s` with it. `k3s/hub_contract.py` now decides BY SUBJECT: a `ServiceAccount` `studio-hub`, the `User` `system:serviceaccount:rpg-k8s-hub:studio-hub` and the `Group` `system:serviceaccounts:rpg-k8s-hub` name the hub; the groups that contain every ServiceAccount or every user (`system:serviceaccounts`, `system:authenticated`, `system:unauthenticated`, `BROAD_GROUP_NAMES`) do not, so no list of binding names exists to go stale. A binding that lists the hub beside a broad group is still foreign. What the check therefore cannot see (rights every ServiceAccount has through a binding to a broad group) and the Kubernetes defaults bound that way are in `k8s/verify/README.md`. Tests first: `STOCK_DEFAULTS` (the object the QA read plus `system:basic-user`, `system:discovery`, `system:public-info-viewer`) in `k3s/tests/test_hub_contract.py` and the same in every fixture of `hub_rbac_test.sh`, plus PASS cases for a broad group in a RoleBinding and a ClusterRoleBinding; the foreign cases (ServiceAccount, User, hub-namespace Group, a default-looking name that lists the hub) still FAIL.
- Studio hub, the admission policy let the hub change a Deployment's own `metadata.ownerReferences` and `metadata.finalizers` (live QA round 2): a made-up owner reference made the garbage collector delete the Deployment, a delete the Role does not grant, and a finalizer made every delete of it wait. Validations 1 to 8 compared the pod template, the labels and the annotations and never looked at those fields (the template's finalizers, validation 3, are a different field). `POLICY_VALIDATIONS` and `15-admission-policy.yaml` gain validations 9 (`ownerReferences`), 10 (`finalizers`) and 11 (`name`, `namespace`, `generateName`), all of the present-on-both-or-absent-and-equal shape, so the policy is now 12 expressions. Every other field of the object outside `spec` was gone through and is stated in `k8s/README.md` (compared, decided by the API server, or deliberately not compared: `managedFields`, which the field manager rewrites on every patch, so an equality check would deny the restart itself). The pinned contract, the fixtures (three new policy mutations) and the docs' claim table follow. **Accepted, not closed:** a FleetAutoscaler `patch`/`update` can still carry an `ownerReference` (the autoscaler is deleted) or a finalizer; no second policy, because the hub already edits the autoscaler's whole spec (which stops autoscaling as well as deleting it) and the object is re-created by `k8s/app/`; reasons and the condition for changing that are in `k8s/README.md`. `fleets/scale` takes no metadata (the live check confirms it).
- `k8s/dev-up.sh` preflight no longer reports "the API server does not serve ValidatingAdmissionPolicy" on a cluster that does, under Git Bash on Windows. `kubectl get --raw /apis/...` has an argument that starts with `/`, which MSYS rewrites into `C:/Program Files/Git/apis/...`; the probe is now `kubectl api-resources --api-group=admissionregistration.k8s.io -o name`, matched whole-line for both kinds, with no argument a path converter can touch and no environment variable to set (`MSYS_NO_PATHCONV=1` for the script would break the image rebuild's Docker context). `verify/tests/dev_up_hub_test.sh`: the fake `kubectl` now answers an argument that starts with `/` and is not an existing file the way `kubectl.exe` does under MSYS (NotFound), so the old probe fails the happy-path cases, and a static case forbids `--raw /` in `dev-up.sh`; new cases for one of the two kinds missing and for a name that only contains the resource name. The same `--raw /apis/...` pattern in `docs/RUNBOOK.md`'s live check is fixed (`MSYS2_ARG_CONV_EXCL='*'` for that one command, and `api-resources` for the policy API).
- Docs: `docs/RUNBOOK.md` live check: `kubectl rollout restart --dry-run=server` is not a flag (`unknown flag: --dry-run`) and is replaced by the real restart followed by `rollout status`; the live-check list gains the cases the QA ran and it lacked (`ownerReferences`, `finalizers`, `generateName`, `hostPID`, `serviceAccountName`, strategy, removal of the annotations map when a second annotation exists, a real patch on a throwaway Deployment, the `fleets/scale` metadata case, and the FleetAutoscaler dry run that shows the accepted power), and says what a previous run leaves on `rpg-dev` (a local matter, nothing to change in the repository). `.github/workflows/ci.yml`: the comments of the two hub steps describe what the tests now do.
- Docs: the label contract in `docs/MONITORING.md` says that Loki adds a `service_name` index label (equal to `service`) on ingest, seen in the first live compose run; the labels Alloy sends are unchanged.
- CD: the Loki port no longer depends on a GitHub Environment variable that nobody has set. `cd.yml` defaults `LOKI_PORT` per environment in the isolation preflight step and in the environment file step (dev 3100, staging 3120, production 3110, equal to `environments.tsv`; unknown environment: 3100 like the other ports; `vars.LOKI_PORT` overrides), so the first staging or production deploy no longer fails `preflight-isolation.sh` with "port 3100 (loki) is reserved for environment 'dev'". Offline: `tests/test_cd_deploy.py` evaluates the workflow expressions for the three environments and runs the real preflight on the result.
- CD: log shipping is best effort in the compose deploy modes (`host` and `containers`). The data-tier step and the stack step bring the stack up through `compose-stack.sh`: one fatal `up -d` for every service of the active profiles except `alloy` and `docker-socket-proxy` (so an `lgtm`, game or data service failure fails the step exactly as before), then a second `up -d alloy docker-socket-proxy`. If that cannot pull or start (registry outage, a tag that does not exist), the step prints `::warning title=Log collector not started::` with the command to retry, adds a line to the job summary, and carries on; the game stack is deployed and its checks run. With `MONITORING_ENABLED=false` the collector is not attempted. `DEPLOY_MODE=k8s` skips both compose steps; there the collector is applied by `dev-up.sh` (a collector that is not Ready warns there) and `verify`'s `cluster.log_collector` still FAILs on it, after the game stack is up and verified: that was not changed. Offline: `tests/test_cd_deploy.py` runs `compose-stack.sh` against a stub `docker`.
- CD: the k8s deploy step passes `DEPLOY_ENVIRONMENT` (`needs.resolve.outputs.environment`) to `dev-up.sh`, which stops before its first apply on any kube context other than `k3d-rpg-dev` and `k3d-rpg-stg` when it is unset.
- Loki `service` is one value per role on both collectors: the compose game servers (`gameserver-dotnet`, `gameserver-dotnet-map02`) are relabelled `gameserver` like the k8s container, and the k8s `postgres` container of the StatefulSet `postgres-game` is relabelled `postgres-game` like the compose service, so the two databases differ. The table is in `docs/MONITORING.md` ("Canonical service values"); `monitoring/check-log-shipping.sh` queries `service="gameserver"`. The second compose map server has the same `service` and a different `server_id`. A saved query on `service="gameserver-dotnet"` finds nothing from the next deploy on. Tests: `tests/test_service_labels.py` (compose) and `CanonicalServiceTests` in `k8s/logging/tests/test_collector_manifests.py` (k8s) parse the table and fail when a compose service, a manifest container or a relabel rule disagrees with it.
- Docs: `docs/MONITORING.md`, `k8s/logging/connect-loki.sh` and `k8s/logging/60-loki-service.yaml` now say what the attach really exposes (the whole `lgtm` container, not only Loki), which listeners bind all interfaces and what is only inferred, and what option B would change; `docs/README.md` likewise.

### Security
- The Nakama plugin directory is mounted read-only (`./modules:/nakama/data/modules:ro`); every stack run from `backend/deploy` shares it, so a writable mount let one tenant's Nakama change another's plugin.
- Studio hub: `patch deployments` is narrowed to a rollout restart by an admission policy, not by words. Before this, RBAC could not narrow `patch` on a Deployment and the hub token could rewrite a pod template (image, env, `privileged`, `hostPath`) in namespaces without Pod Security labels (every `rpg-k8s-*` namespace but the logging one), which runs code as root on the node: the token was node-root-equivalent. The two admission objects are **cluster-scoped**, so the property "no cluster-scoped object by default" is now "**no ClusterRole or ClusterRoleBinding by default; one admission policy that only restricts the hub**". What remains with the policy in place, all real powers: delete pods (the databases' too) and GameServers, scale Fleets through `fleets/scale` (to zero), edit FleetAutoscalers (including a `Webhook` policy the Agones controller calls), create GameServerAllocations, read logs, events and workload specs. No other write rule carries a pod template the hub can set (checked, and pinned by `WriteSurface`): `fleets` only through `fleets/scale`, `gameservers` and `pods` only `delete`, no StatefulSet, ReplicaSet or DaemonSet write, no `deployments/scale`. Requires Kubernetes 1.30 or newer; the documented clusters run k3s v1.31.5 (k3d) and v1.34.1 (docker-desktop), a VPS k3s is installed unpinned.
- `k8s/dev-up.sh` now checks the join keyring of every game in gateway-config's
  `games`, not only cuvara's: it refuses the deploy when any join key equals a
  `jwt-secret` key, when two games share a join key, when a listed game has no
  `join-token-secret-<game>`, or when a game namespace's `rpg-app-secrets`
  `join-token-secret` differs from the gateway's `join-token-secret-<game>`.
  Keys are split and trimmed exactly like the gateway (Go `strings.TrimSpace`,
  any locale). Messages name games and Secret keys only (MULTI-GAME-CROSS-REVIEW MG-02).
- `stack.sh check-secrets` also refuses keys shared between the default and
  per-game join keyrings, with Go-compatible whitespace trimming in any locale.
- `k8s/dev-up.sh` refuses an empty, unreadable or non-PEM source `tls.crt`, or
  a certificate bundle containing a private key, before copying it into game namespaces.
- MG-01: the default game `cuvara` no longer connects as the PostgreSQL bootstrap superuser. New `db/provision-default-role.sh` (idempotent, superuser connection) creates the restricted login `gamestate` (NOSUPERUSER, NOINHERIT, 20 connections), moves ownership of the existing `gamestate` database and its non-system objects to it in place (no copy, no `REASSIGN OWNED`), revokes PUBLIC CONNECT on the other databases and fails if the role can reach another database or has role memberships. Compose and k8s game DSNs, `.env.example`, `stack.sh`, `k3s/setup-dev.sh` and the Agones secret example now use it; the bootstrap user stays for provisioning, backups/restores and administrative migrations. Upgrade: compose runs the one-shot `postgres-game-roles` on every `up`; k8s runs the manual `default-role` Job (ConfigMap `gamestate-default-role` from `k8s/data/apply.sh`, `GAMESTATE_ROLE_PASSWORD` in Secret `postgres-game`); a bare host runs the script with `PSQL_CMD`. Roles relying on PUBLIC CONNECT lose new connections to other databases. Rollback: point `GAME_DB_URL` back at the bootstrap user. Tests: `provision_test.sh` 59/0, `default_role_test.sh` 118/0, `default_role_live_test.sh` 24/0/0 (a throwaway postgres:16.4-alpine container; shows in-place upgrade with data present and isolation in both directions). Unverified: nothing was applied to a cluster or host. In CD's `DEPLOY_MODE=host`, `GAME_DB_URL` is the game server's own DSN and also feeds `--migrate-only`; it is an operator-set secret this change cannot change, so it must name `gamestate` (`docs/VPS-SETUP.md`, `docs/DATABASE.md`). CD does not set `POSTGRES_GAME_APP_PASSWORD` yet, so CD stacks use the compose default. See `docs/DATABASE.md`.

### Fixed
- CD stops waiting for the role provisioner after 300 seconds and points operators to its logs.
- CD waits for the `postgres-game-roles` one-shot to exit successfully before migrations;
  missing containers, wait errors and nonzero job exits stop deployment with a clear error.
- `db/provision-default-role.sh` uses `POSTGRES_GAME_DB` (default `gamestate`) for database
  ownership, grants, isolation checks and the DSN hint. It validates and quotes the identifier;
  compose and the k8s Job pass the same database setting used for their admin connection.
- Renderer examples and `dev-up.sh` diagnostics include a usable TLS choice. The CLI requires
  `--nakama-tls` for manifests and `--out`, while standalone Secret/gateway snippets may omit it.
- Cluster verification strips line-ending CRs from Python output on Windows, preventing false
  autoscaler failures and preserving field parsing in the other cluster checks.
- Root `.gitattributes` pins shell scripts to LF so Windows checkouts remain usable as mounts.
- Deployment scripts and test harnesses added or edited by the multi-game fixes are executable.
- MG-04: rendering a non-default game no longer puts it on plaintext Nakama when the stack's
  Nakama terminates TLS. `k8s/games/render.py` requires `--nakama-tls on|off` for manifests and `--out` (the stack's
  decision: `rpg-k8s-data/nakama-config` key `tls-cert-path` set means on) and optional
  `--nakama-url` / `--nakama-tls-pin`. With TLS on it writes an `https://` URL and the pin
  `/etc/nakama-tls/tls.crt` into the game's `gameserver-config`, and the manifests header names
  the `nakama-tls-pin` Secret the game namespace needs. With TLS off it writes `http://` and an
  empty pin. Any mismatch (TLS on with http or without an absolute pin, TLS off with https or a
  pin, another scheme, no host, whitespace) is refused with exit 2. `render()` keeps a Python
  default of off, so `k3s/validate-manifests.py` is unchanged. New test:
  `k8s/games/test_render.py`.
- MG-04: `k8s/dev-up.sh` repairs and checks the meta-hop TLS settings in every rendered game
  namespace (`rpg-k8s-realtime-<game>` for each non-default game in `gateway-config` `games`), not
  only `rpg-k8s-realtime`. With TLS on it patches each namespace's `gameserver-config` to https plus
  the pin and copies the public certificate in `rpg-k8s-realtime/nakama-tls-pin` into each game
  namespace without printing it. It refuses a listed game whose `gameserver-config` is absent, a
  missing source pin Secret, and (TLS off) any https URL or pin in any namespace. New offline test
  with a fake kubectl: `k8s/games/tests/dev_up_tls_test.sh`. `k8s/games/README.md` also documents
  the per-game join keyring onboarding step from MG-02.
- Comments only: `k8s/data/secrets.example.yaml` no longer names the game server as a reader of
  `JWT_SECRET` (only the gateway and Nakama read it), and `k8s/app/40-gateway.yaml` no longer
  refers to a literal `GAMES` entry in the `render.py` gateway-env snippet, which it does not emit.

### ADR-33 leg 5: per-game ops — template, gateway and Nakama games env, image per game, per-game monitoring (D2 S1, D3, D6, D7)

Nothing here is instantiated for a real second game, applied to a cluster, or run in CI:
no workflow was dispatched and no image was built or pushed. With the single game,
`cuvara`, every manifest, fleet, image tag and env renders as before apart from the
additions below.

#### Added
- `k8s/games/render.py` and `k8s/games/README.md`: renders a NON-default game's app tier from `k8s/app/` (the source of truth; the renderer only renames, re-namespaces, re-labels and re-images): namespace `<stack namespace>-<game>` (`rpg-k8s-realtime-<game>`, D7) with a ResourceQuota (`game-quota`, derived from the fleets' requests) and a requests-only LimitRange for the Agones sidecar; the `agones-sdk` ServiceAccount/RoleBinding; its own `gameserver-config` with `game-id: <game>`, which is how `GAMESERVER_GAME_ID` reaches the pods; fleets `<game>-map-servers-dotnet-<env>` and `<game>-dungeon-servers-dotnet-<env>` plus the dungeon FleetAutoscaler (the `<game>-` prefix is D2 S1: Agones names every GameServer, pod and therefore server id after its fleet); and a Role/RoleBinding granting the stack namespace's `rpg-gateway` ServiceAccount `create` on `gameserverallocations` in the game namespace only. Separate outputs: a placeholder-only Secret template (`game-db-url`, `join-token-secret`, ...; no `jwt-secret`, ADR-8) and the gateway env snippet. It refuses an invalid, reserved (`gs`, `map`, `dungeon`, `other`) or default game id and any fleet name over 51 characters. Never talks to a cluster and never reads or writes a secret value.
- The 12-character GameServer/pod suffix budget, confirmed against Agones 1.59.0 source (Fleet → GameServerSet → GameServer `generateName`, pod name = GameServer name, plus 5 random characters): a fleet of at most 51 characters keeps the pod name within 63. Recorded in `docs/K3S.md` with the source lines to re-check when the Agones pin moves.
- `k3s/validate-manifests.py` with no arguments also renders a sample game and the longest legal id in memory, validates the result against the Agones schemas and the fleet contract, checks the game invariants (namespace, quota, prefixed fleets, game id, Secret template placeholders, gateway env) and asserts that invalid, reserved, default and too-long ids are refused.
- Gateway games env (leg 3 names, empty for the single game): `k8s/app/40-gateway.yaml` reads `GAMES` from ConfigMap `gateway-config` key `games` (`optional: true`, absent today = cuvara only) and documents the per-game `ALLOCATOR_FLEET_MAP_<GAME>`, `ALLOCATOR_FLEET_DUNGEON_<GAME>`, `ALLOCATOR_NAMESPACE_<GAME>` and `JOIN_TOKEN_SECRET_<GAME>`; `k8s/app/10-rbac.yaml` explains why the per-game allocate grant is a namespaced Role rendered by `render.py`, not a ClusterRole; `docker-compose.yml` passes `GAMES: ${GAMES:-}` to the gateway with the per-game entries as a commented block.
- Nakama games env, absent for the single game: `k8s/data/nakama.yaml` reads `GAMES` from ConfigMap `nakama-config` key `games` (`optional: true`), with the patch-and-restart recipe (the plugin creates each game's leaderboards at module load); `docker-compose.yml` passes the same `${GAMES:-}` to Nakama, so one `.env` line sets both locally.
- One gameserver image per game (D6). `docker/Dockerfile.gameserver-dotnet` takes `--build-arg CONTENT_DIR`, the game's content directory relative to the `backend/` context, copied to `/app/content`; the default `content` is cuvara's `backend/content`, so a build without the arg is today's image (the `ARG` sits in the runtime stage and adds no layer). `publish-images.yml` (now jobs `meta`, `gateway` and a `gameserver` matrix) and `cd.yml` `build-images` (a matrix; the gateway is built in the cuvara leg only) build one gameserver image per entry of a games list that holds only `cuvara`, tagging `<game>-<short-sha>` plus `<game>-develop` / `<game>-<tag>` (publish-images) or `<game>-latest` (cd.yml), while cuvara keeps every unprefixed tag it had (`<short-sha>`, `develop`, `core-baseline-*`, `latest`). The runner-side build in `cd.yml` loops over the same list and also tags `<game>-<sha>` / `<game>-dev`, keeping cuvara's `:<sha>` and `:dev`. Per-game `type=gha` cache scope; cuvara keeps `gameserver-dotnet`. Each leg refuses an invalid game id or a content directory without `items.json`. `publish-images.yml` also triggers on `backend/content/**`, since content is baked into the image. Documented in `docs/CICD.md`, "Images per game".

#### Changed
- Monitoring groups by `(game, map_id)`, never by `map_id` alone (D3: a map id is only unique within a game). `monitoring/dashboards/rpg-gameplay.json`: tick p99 `by (le, game, map_id)` and players online `by (game, map_id)`, legends `<game>/<map_id>`. `monitoring/alerts.yaml`: `NakamaRewardsNotLanding` and `NakamaRewardPathSilent` group `by (game, map_id)`, join `on (game, map_id)` and name `<game>/<map_id>` in their annotations. `docs/MONITORING.md` says so, and its metric tables now match `GameServer/Observability/GameMetrics.cs` (every `gameserver_*` series carries `map_id` and `game`) and `gateway/metrics` (`game` on `gateway_auth_total`, `gateway_enter_world_total`, `gateway_allocations_total` and `gateway_session_checks_total`; unverified or unconfigured ids count as `game="other"`).
- `render.py --game <game> --nakama-tls off --print gateway-env` no longer emits a `GAMES` env entry: `40-gateway.yaml` already reads `GAMES` from `gateway-config` and a second variable of the same name would duplicate it. The value is returned as `gateway-games` and printed in the snippet header as the `kubectl patch configmap gateway-config` command; `validate-manifests.py` asserts the snippet has no `GAMES` entry and that `gateway-games` lists the game.
- `publish-images.yml` refuses an extra image tag longer than 103 characters (was 128), leaving room for the `<game>-` prefix within Docker's 128-character limit.
- Job names changed: `publish-images.yml`'s single `Build & push gateway + gameserver-dotnet` job is now `Resolve revision and tags`, `Build & push gateway` and `Build & push gameserver-dotnet (<game>)`; `cd.yml`'s `Build & push container images` gains a ` (<game>)` suffix. A branch-protection rule naming the old checks must be updated.

#### Fixed
- `docs/RUNBOOK-local-dev.md`: the `stack.sh` join/JWT error string now matches what `stack.sh` prints, the local-run recipe starts the C# game server (`dotnet run --project GameServer`) instead of the retired Go one, and a new section covers serving more than one game.

#### Known limitations
- `backend/content` is cuvara's content directory and the parent of every other game's `content/<game>`, so once a second game's content exists cuvara's image also carries it (size only; the loader opens named files and enumerates no directory).
- The games list appears three times (`publish-images.yml`, `cd.yml` `build-images`, the `cd.yml` runner build) and the three must be kept in step by hand.
- The cuvara default build being identical to today's is by construction, not by measurement: no `docker build` ran in this change (human gate).

### ADR-33 leg 5: secrets and game-state databases (D5, D7, owner decision 5)

#### Removed
- `JWT_SECRET` from every game-server pod and the compose game server: `agones/fleet-map-dotnet-dev.yaml`, `k8s/app/50-fleet-map.yaml`, `k8s/app/60-fleet-dungeon.yaml`, and the game-server services in `docker-compose.yml` and `docker-compose.override.yml`. A compromised game-server pod holding it could sign a gateway token for any user and any `gid`, authenticate to the gateway, and receive a legitimate join token for another game; a per-game join secret does not stop that (ADR-33 D7, owner decision 5, decided for every stack including the single-game one). The gateway and Nakama still receive `JWT_SECRET`. The game server holds only `JOIN_TOKEN_SECRET`, still mandatory.

#### Added
- Deploy-time check that the join secret differs from `JWT_SECRET`, which the game server can no longer make at startup. `k8s/dev-up.sh` reads `rpg-app-secrets`' `join-token-secret` and `jwt-secret` as the comma-separated keyrings the gateway parses (split on `,`, whitespace trimmed, empty entries dropped) and compares them key by key: it refuses a join keyring with no non-empty key or with any key equal to any `jwt-secret` key, so a rotation list `new,<jwt>` or a `jwt-secret` of `new,old` with join `old` is refused. It runs with the Nakama/gateway `JWT_SECRET` comparison before the first workload apply; only the data and app namespaces are applied first. `./stack.sh check-secrets` makes the compose check offline (no docker, compose or network) against the loaded `.env` with compose's `:-` defaults: `JWT_SECRET` and `JOIN_TOKEN_SECRET` are both read as keyrings and compared key by key, so every whitespace-trimmed key of `JOIN_TOKEN_SECRET` must differ from every key of the effective `JWT_SECRET` keyring, and any set `JOIN_TOKEN_SECRET_<GAME>` must be a non-empty keyring sharing no key with it or any other join setting. `./stack.sh up` runs the same check before building or starting anything. Diagnostics name variables and keys, never values. Offline test: `k8s/verify/tests/secret_check_test.sh` covers both halves: the compose cases run `stack.sh check-secrets` on temporary copies, and the k8s cases extract only the read-only check block of `dev-up.sh` (which imports images and applies namespaces before its checks) and run it against a fake `kubectl` on a nonexistent context; `k8s/data/README.md` documents the same dry run.
- `db/provision-gamestate.sh <game>`: human-run, db-schema-write-gated provisioning of one non-default game's database and login role `gamestate_<game>` on the shared game PostgreSQL instance (ADR-33 D5). It validates the game id (`^[a-z][a-z0-9]{1,23}$`, reserved ids refused, `cuvara` refused because it keeps the existing `gamestate` database), makes the role the database owner with restricted attributes, sets `CONNECTION LIMIT` on both role and database (default 20, `--connection-limit N`) so one game cannot take the shared instance's connections (D7), revokes PUBLIC CONNECT/TEMPORARY on the new database, and fails if the role can still connect to any other database (`--revoke-public-connect` hardens those). The role password is read by psql with `\getenv` from `GAMESTATE_ROLE_PASSWORD` and never appears in argv, SQL text, output or the `--dry-run` preview. Never part of deploy or boot automation, and not run against any database in this change. Offline test with a fake psql: `db/tests/provision_test.sh`. Documented in `docs/DATABASE.md`.

#### Changed
- Fleet, compose, `.env.example`, `agones/secret-example.yaml` and `k8s/app/30-secret-template.yaml` comments now say the game server holds only `JOIN_TOKEN_SECRET`; the old fleet comment that justified a non-optional `jwt-secret` is gone. The `jwt-secret` key stays in `rpg-realtime-secrets` only because `k3s/setup-dev.sh` still writes it; no fleet mounts it.
- `docs/README.md`, `docs/RUNBOOK-local-dev.md`, `docs/K3S.md`, `docs/CICD.md`, `docs/VPS-SETUP.md` and `docs/REALTIME-FLOW.md` no longer say the game server receives `JWT_SECRET`, and point at `./stack.sh check-secrets`.

#### Security
- Rollout order does not matter. A game server image older than l2-core read `JWT_SECRET` only for two startup warnings ("`JWT_SECRET` not set" and "`JOIN_TOKEN_SECRET` and `JWT_SECRET` are the same value") and an option nothing read (`gameserver-dotnet/CHANGELOG.md`, Removed), and verified join tokens with `JOIN_TOKEN_SECRET`. Such an image started without `JWT_SECRET` logs the "not set ... will reject all tokens" warning, which is misleading but harmless: joins still succeed. An l2-core image ignores `JWT_SECRET` if it is still set.

### Fixed

- Route the scratch stack's Nakama plugin stop through `dc()` so it uses the same explicit compose file set as every other operation and never auto-loads the default override.

### Added
- Pass `GAMESERVER_GAME_ID` through `docker-compose.yml`, `docker-compose.override.yml`, `agones/fleet-map-dotnet-dev.yaml`, `k8s/app/50-fleet-map.yaml`, and `k8s/app/60-fleet-dungeon.yaml`; fleets read the optional `gameserver-config` ConfigMap key `game-id`.
- Backend images can be built for `linux/arm64` as well as `linux/amd64` (amd64 stays the default). `Dockerfile.gameserver-dotnet` maps the BuildKit `TARGETARCH` to the NativeAOT RID in a new `rid-probe` stage (`amd64` -> `linux-musl-x64`, `arm64` -> `linux-musl-arm64`) and fails the build with `Unsupported TARGETARCH '<value>'; supported values: amd64, arm64` for any other value; `docker build --progress=plain --target rid-probe --build-arg TARGETARCH=arm64 ...` prints the selected RID without compiling. The SDK stages stay on the target platform because NativeAOT does not cross-compile across architectures on Linux without a cross toolchain. `Dockerfile.gateway` needed no change (`CGO_ENABLED=0`; GOARCH defaults to the build platform), and `Dockerfile.nakama` / `Dockerfile.nakama-plugin` needed none either (Nakama 3.40.0 images are multi-arch); each gained a comment on the arm64 behaviour. The Nakama plugin must be built on the same architecture as the Nakama runtime that loads it. Published images (`publish-images.yml`, `cd.yml`) are still amd64-only; multi-arch publishing is a follow-up. See `docs/CICD.md`, "Building for arm64".
- `.github/workflows/arm64-images.yml` builds the gateway and game server images natively for `linux/arm64` on GitHub's hosted `ubuntu-24.04-arm` runner (no QEMU) and fails unless `docker image inspect` reports `arm64` and the binary extracted from each image (`docker create` + `docker cp`) is an `ELF 64-bit LSB ... ARM aarch64` file; both outputs go to the job summary. Runs on `pull_request` for `backend/deploy/docker/**` and the workflow file, plus `workflow_dispatch`; `permissions: contents: read`, hosted runners only (never the self-hosted `test-cloud` runner), builds and pushes nothing.
- `docs/RUNBOOK-CLOUD-VM.md` section 0 no longer says arm64 is unsupported: the images build for arm64 and the new workflow proves it; no arm64 VM has run the whole stack, so amd64 stays the reference.
- `db/rehearsal.sh` runs a local backup/restore rehearsal using only uniquely named `rpgr-*` Postgres and Redis test resources, synthetic migration-backed data, retained dated archives, before/after normal-stack snapshots, and exact-name teardown. The protected backup workflow adds an explicit `target=rehearsal` dispatch path; it stores archives at `R1_REHEARSAL_ROOT` and uploads metadata only. `redis-restore.sh` accepts an optional scratch resource prefix and network for isolated test targets. The rehearsal unsets every environment variable the backup/restore scripts honour (`BACKUP_KUBE_*`, `DB_CONNECTION_MODE`, `REDIS_CONNECTION_MODE`, `PG*`, `POSTGRES_*`, `REDIS_*`, `BACKUP_*`, `DATABASE_URL`, ...) and runs each child under an `env -i` allowlist with only `rpgr-*` targets; asserts that every container, volume and network is a labelled `rpgr-r1-<run-id>-*` object on the run network and that the restore database is absent before any backup or restore; compares the normal `rpg-*` stack by container id, image, `State.StartedAt`/`FinishedAt`, `RestartCount`, health, volumes and networks (a restart fails the run; uptime text is informational only); and compares full table/index/constraint signatures of source and restored databases. Offline tests: `db/tests/rehearsal_test.sh` (fake docker, no daemon), run by the restore-drill workflow.
- `docs/RUNNER.md` documents the dev self-hosted runner trust boundary and JIT lifecycle, manual soak exclusion, and metadata-only backup rehearsal. `.github/workflows/backup-dev.yml` adds a `develop`-only, write/admin-guarded, dispatch-only backup path with fatal missing-target behavior and optional scratch restore; it never deploys or uploads database dumps. The dev Environment's required reviewer and develop-only deployment policy were verified on 2026-10-28; backup concurrency is isolated from CD's `cd-dev` group and does not cancel in-progress runs.
- The restore rehearsal now runs weekly and on manual dispatch, uses PostgreSQL 16 and Redis 7.4 clients, and verifies restored string, hash, stream, and expiring-key data.
- `docs/RELEASE-RUNBOOK.md` and `docs/READINESS-GATES.md` (backend docs): the cross-repo release
  order (SGL tag, Netcode/UnityDots tags, client pins, server image) with per-step verification
  and per-component rollback, and the provisional engineering gates with their instruments.
  Docs only. The runbook is proposed and undrilled; the gates quote no capacity ceiling and leave
  target CCU, entity mix, device tier and RTT budget as open human decisions (audit A4
  OE-01/02/05).
- Pull requests run `.github/workflows/restore-drill.yml`, which applies the shipped
  game-state migrations to disposable PostgreSQL 16.4 and Redis 7.4 services, exercises
  the backup and restore scripts, and checks restored rows and keys. The PostgreSQL and
  Redis backup scripts have opt-in host-client modes, and `redis-restore.sh` accepts an
  image override for its scratch container; existing Docker and Kubernetes behavior
  remains the default. See `docs/DATABASE.md` and
  `docs/CICD.md`.
- `stack.sh up` stamps the gateway and game server images with `STACK_GIT_REVISION=<sha>` (env)
  as the `org.opencontainers.image.revision` label. Before this change every stack-built image read
  `unknown`, so a scratch stack could not be traced to a commit. The SHA comes from the caller,
  because git inside WSL cannot resolve a Windows-created worktree. Unset keeps `unknown`;
  a value that is not a hex SHA exits 2. Documented in `docs/RUNBOOK-local-dev.md`.
- Compose passthrough for `GAMESERVER_SNAPSHOT_TRACE` (rpg-mmo-server#473) in
  `docker-compose.yml` and `docker-compose.override.yml`: the snapshot delivery trace file
  path, dev and test only. Deliberately **not** declared in the Agones fleet or the k8s fleets
  (`FleetEnvPassthroughTests` excludes it with the reason: unbounded file growth on the pod
  and every player's user id). `docs/RUNBOOK-local-dev.md` says how to get the file out.
- Passthrough for `GAMESERVER_ENEMY_SEPARATION`, `GAMESERVER_ENEMY_BUDGET` and
  `GAMESERVER_SPAWN_SCATTER` (rpg-mmo-server#468, #469) in `docker-compose.yml`,
  `docker-compose.override.yml`, the Agones fleet and both k8s fleets (optional
  `gameserver-config` keys `enemy-separation`, `enemy-budget`, `spawn-scatter`). Unset keeps
  the server defaults.

### Fixed
- `db/rehearsal.sh` cleanup no longer adopts resources by name prefix (review finding F9). Every container, volume and network of a run carries `org.rpg.rehearsal.run=<run-id>` and its exact name is recorded in `ownership-manifest.tsv` before it is created, including the Redis scratch restore container, volume and inject helper: `redis-restore.sh` takes the new optional `REDIS_RESTORE_RUN_LABEL` and `REDIS_RESTORE_MANIFEST` and labels and records what it creates. Cleanup deletes only objects that are in the manifest AND carry the run label; a prefix-matching object that is unowned, labelled but unrecorded, or recorded but carrying another label survives and is reported in `cleanup.log`. `db/tests/rehearsal_test.sh` gains three fake-docker tests for this (16 total).
- **`stack.sh --scratch` collided with the default stack.** Compose loads
  `docker-compose.override.yml` whenever no `-f` is given, and that file publishes the default
  stack's fixed host ports (8000, 9101/9102, 9000/udp, 9002/udp, 9103). It also pinned
  `GAMESERVER_PUBLIC_ADDR` to `:9000`, so a scratch stack bound the default stack's ports and
  advertised its UDP port. Scratch mode now passes `-f docker-compose.yml` explicitly and
  uses its own image tags (`:scratch`), so building a scratch stack from a branch no longer
  retags the `:dev` images the default stack recreates from.

- **`registry.addr_kcp_join` could never pass: the verify probe did not perform the KCP join.**
  `k8s/verify/probe` declared `-kcp-join` / `PROBE_KCP_JOIN` and read `TRANSPORT_KEY`, but
  `probe enterworld` stopped at the gateway hop and never printed `kcp_join=`, so the check
  failed on every target. Found recreating `k3d-rpg-stg` (2026-10-14): `flow.smoke` passed a
  sealed KCP join while `registry.addr_kcp_join` reported "no KCP join". The probe now dials
  the advertised address over KCP/UDP with `TRANSPORT_KEY` and sends `MsgJoinToken`;
  `kcp_join=ok` when a join reply arrives (accepted, or the `encoding_cannot_seal` refusal a
  `require` server gives a JSON client after verifying the token); `kcp_join=timeout` on a
  read deadline, `kcp_join=rejected` on any other refusal, `kcp_join=error` otherwise. Unit
  tests (`probe/main_test.go`) drive it against a loopback KCP listener: `ok` only after a
  received `MsgJoinTokenResp`, never on silence, a wrong key, other frames, other refusals
  or an undecodable reply; `ci.yml` `test-verify-probe` now runs them (`-race`) instead of
  skipping `go test` for a module with no tests. Measured on `k3d-rpg-stg`:
  staging key -> `kcp_join=ok join_reply=refused_encoding_cannot_seal` (from WSL and from
  Windows); random key -> `kcp_join=timeout`; `verify.sh --target k8s-stg` 23 PASS, 0 FAIL,
  2 SKIP (Unity results, allocation opt-in).
  **The check is a real join with side effects, even when refused.** The game server makes
  the `encoding_cannot_seal` decision after admitting the player (admission slot,
  `PlayerJoined`, registry player-count refresh, Agones `Allocate`, the ever-had-a-player
  latch), so one run spawns an entity for a fresh `verify-*` user, saves its state on hold
  expiry, and turns a `Ready` GameServer `Allocated`; on a dungeon pod the latch lets it shut
  down once empty. On a server not in `require` mode the probe is accepted into the world.
  Do not aim it at a `Ready` server you do not want allocated; production targets need
  explicit authorization. `PROBE_KCP_JOIN=0` stops the probe at the gateway hop.

### Added
- `STACK_SCRATCH_EXTRA_ENV=<file>`: KEY=value lines appended last to `.env.scratch`, so a
  caller (the rpg-factory testlab) can set game server knobs on the scratch stack without
  editing `.env`.
- Compose passthroughs: `GAMESERVER_DEBUG_ENTITIES` (both game servers, dev and test only),
  `GAMESERVER_ENEMY_SEED` (both game servers and all three fleets), and the gateway's
  `GATEWAY_CONN_RATE_PER_MIN` / `GATEWAY_CONN_BURST` (defaults unchanged at 10). Every local
  client reaches the gateway from the same docker bridge address, so the 11th join within a
  minute was refused with `connection rate limited`. A local or scratch stack can now raise
  the limit.

### Changed
- `k8s/dev-up.sh` runs its app-secret and join-keyring checks before the first
  workload apply; only the data and app namespaces are applied before them.
- `k8s/verify/tests/secret_check_test.sh` extracts the check between the
  `# BEGIN/END app-secret and join-keyring checks` markers and covers the per-game,
  ordering and Unicode-trim cases.
- CI runs the six offline deploy contract suites on Ubuntu without services or secrets.
- **Host UDP buffer limits for the KCP game socket.** `scripts/bootstrap-vps.sh` writes
  `/etc/sysctl.d/90-rpg-kcp.conf` (`net.core.rmem_max` / `wmem_max` = 8 MiB); `stack.sh` warns
  when the host caps them below 4 MiB; `NETWORKING.md` documents the requirement (also for k8s
  nodes and WSL2) and the `RcvbufErrors` / mass `dead_link` troubleshooting row.
- **Local stack under WSL2 NAT advertises the WSL VM address for gameplay.** Measured
  2026-10-08: a Windows process sending UDP to `127.0.0.1:<game port>` gets no answer
  (Windows localhost forwarding carries TCP only) while the same datagram to the WSL VM
  address is echoed, and a real Windows client against a stack advertising `127.0.0.1:9000`
  failed every join with a KCP/UDP connect timeout. `stack.sh` now detects WSL2 NAT
  (`wslinfo --networking-mode`) and exports `LOCAL_ADVERTISE_HOST=<wsl-ip>`, which
  `docker-compose.override.yml` uses for both game servers' `GAMESERVER_PUBLIC_ADDR`, and
  rewrites a loopback/host-less `GAMESERVER_PUBLIC_ADDR` the same way.
  `STACK_ADVERTISE_HOST=<host>` overrides the detected address; `STACK_ADVERTISE_HOST=keep`
  disables it.
- **Per-source-IP KCP session cap raised where every client shares one address.** Local
  compose (`GAMESERVER_KCP_MAX_SESSIONS_PER_IP` default 4096) and the k3d ConfigMap
  (`kcp-max-sessions-per-ip: "4096"`, the serverlb relays every client from one address).
  The compiled default of 16 would refuse the 17th local player or load-test bot. Global cap
  and rate limits unchanged.
- **Realtime gameplay is KCP/UDP only (ADR-32); every deploy path now says so.**
  - Game port is UDP everywhere: Agones/k8s fleet ports `game` are `protocol: UDP`
    (`agones/fleet-map-dotnet-dev.yaml`, `k8s/app/50-fleet-map.yaml`, `60-fleet-dungeon.yaml`);
    compose publishes `${GAMESERVER_CONTAINER_PORT}:9000/udp`, and the override `9000:9000/udp`
    / `9002:9000/udp`; `Dockerfile.gameserver-dotnet` exposes `9000/udp` (+ `9101/tcp`) and
    `Dockerfile.gateway` `8000/tcp`. Metrics/status ports and the gateway port stay TCP.
  - `TRANSPORT_KEY` is now actually delivered: all three fleets read Secret key `transport-key`
    (`optional: true`); both compose game-server services forward `TRANSPORT_KEY`; `cd.yml`
    writes it from the environment secret `TRANSPORT_KEY`; `deploy-local.sh` exports it.
  - Removed `ALLOCATOR_TRANSPORT` (gateway manifest, compose, `.env.example`, `cd.yml` env and
    generated `.env`) and `GAMESERVER_TRANSPORT` (both compose services).
  - Forwarded the new KCP listener knobs `GAMESERVER_KCP_MAX_SESSIONS`,
    `GAMESERVER_KCP_MAX_SESSIONS_PER_IP`, `GAMESERVER_KCP_NEW_SESSIONS_PER_SEC`,
    `GAMESERVER_KCP_DATAGRAMS_PER_SEC` in both compose services and all three fleets
    (ConfigMap keys `kcp-*`, optional).
  - Health checks no longer TCP-connect to the game port (always refused on UDP; a UDP probe
    proves nothing): `deploy-local.sh health` uses the game server's `/healthz`; `cd.yml`'s
    containers-mode healthcheck drops the game-port TCP probe and, under Agones, asserts the
    registration's `transport=kcp`; `loadtest/scripts/encoding-sweep.sh` waits for the
    "Game server listening on" log line and publishes `9000/udp`.
  - `k8s/verify`: `registry.addr_dialable` (TCP connect) replaced by `registry.transport_kcp`
    and `registry.addr_kcp_join` (the verify probe's real KCP join); an empty registry
    transport no longer reads as `tcp`; `VERIFY_TRANSPORT_KEY` (k8s targets read it from the
    cluster Secret) is passed to the smoketest and probe as `TRANSPORT_KEY`. Staging no longer
    exempts an empty `transport-key`; only `k8s-dev` may run plaintext datagrams.
  - `k8s/dev-up.sh` stops when the k3d serverlb does not publish the Agones range as `/udp`,
    and prints the `k3d cluster edit --port-add` fix. k3d flags documented for dev and staging.
  - `preflight-isolation.sh` checks UDP as well as TCP listeners (`ss -ltun`).
  - `scripts/bootstrap-vps.sh`: gateway port TCP only, game port UDP only; re-runs delete the
    old gateway/udp and gameserver/tcp rules.
  - Docs: new `backend/docs/NETWORKING.md`; deploy docs (`CICD.md`, `K3S.md`, `README.md`,
    `REALTIME-FLOW.md`, `RUNBOOK-local-dev.md`, `VPS-SETUP.md`), k8s READMEs, secret templates
    and `.env.example` updated; `stack.sh` prints the game port as UDP and the key status.
- Expected game-state schema version is now 2 (`002_characters`, ADR-31): smoketest
  `DefaultExpectMigration` and the k8s verify `VERIFY_GAME_MIGRATION` defaults and targets.

### Added
- **Game-state migration `002_characters`** (ADR-31) — ops copy
  `db/migrations/gamestate/002_characters.sql` of the embedded canonical file: tables
  `character_state`, `character_items`, `item_grants`. Expand only; `init-gamestate.sql` and
  `001_init.sql` unchanged. `docs/DATABASE.md` lists both migrations.

### Fixed

- **The GHCR packages were 5+ weeks old, and nothing said so.** `cd.yml` pushes images only
  when it deploys production (a `release-*` branch). No environment pulls from GHCR, so on
  2026-09-25 `rpg-mmo-gateway` and `rpg-mmo-gameserver-dotnet` still held the 2026-08-17
  build, 565 develop commits behind, with every run green.
  - New `.github/workflows/publish-images.yml` publishes without deploying:
    - `:<sha>` + `:develop` on every develop push that touches the images;
    - `:<sha>` + `:<tag>` on `core-baseline-*` tags;
    - on `workflow_dispatch`, a chosen `ref` plus an optional `tag`.
  - `:latest` stays production-only.
  - A separate workflow and not a tag trigger on `cd.yml`, because `cd.yml` resolves any
    other ref to the production environment.
  - Both workflows now pass `GIT_REVISION`, so `org.opencontainers.image.revision` names the
    commit instead of `unknown`.
  - The docs also named the gameserver package `rpg-mmo-gameserver`; it is
    `rpg-mmo-gameserver-dotnet`.

- **Redis on dev and staging was backed up by nothing, and a Redis restore was verified by a
  check that could not see a bad one (#430).** Found and proved by a drill on k3d
  (`docs/DISASTER-RECOVERY.md`, "Failure drill: Redis on k3d"):
  - `redis-backup.sh` and `redis-restore.sh` take `--kube-context` and reach
    `statefulset/redis`; CD's existing `BACKUP_KUBE_CONTEXT` now reaches the Redis backup too.
  - Backup verification read only the 5-byte `REDIS` magic and **passed an RDB truncated by 40
    bytes**. It now runs `redis-check-rdb` on the file in the container (whole file, CRC64) and
    compares the local copy's md5 with it.
  - k8s live restore: stop the StatefulSet, seed the PVC with `--appendonly no`, rebuild the AOF
    from the loaded data, start again. Uploads use `kubectl cp` (never `kubectl exec -i`, which
    truncates here).
  - Both live modes replaced the key-COUNT gate -- blind to a restore that kept the old dataset,
    and flaky against volatile `servers:id:*` keys -- with a sentinel written before the stop
    (must be gone afterwards) and a durable-key check. Re-introducing the August bug as a
    mutation now fails with `the OLD dataset survived`.

  Drilled on k3d dev and compose dev: marker written after the backup gone, durable keys back,
  registry re-registered, the restored data identical after a second restart (loaded from the
  AOF), and dev's verification 11 PASS / 0 FAIL afterwards.

### Fixed

- **The verification suite pinned every cluster's gateway against DEV's certificate.**
  `checks_flow.sh` fell back to `${RPG_K8S_RUN_DIR:-/tmp/claude-1000/rpg-k8s-dev}/gateway-tls.crt`,
  and CD sets `RPG_K8S_RUN_DIR` on the deploy step only, so the verify step always took dev's
  directory. Correct on dev by accident; wrong everywhere else. The first staging deploy with
  gateway TLS failed `gateway certificate does not match the pin (presented 930 bytes, pinned
  930)` -- dev's certificate (sha256 `5A:AA:6F...`) against staging's (`39:45:51...`), same
  size, different key. The pin is now read out of the **target cluster's own** `gateway-tls`
  Secret, the same principle the Nakama pin follows. Verified against staging with the run
  directory deliberately left pointing at dev: `gateway_auth` passes, and the whole smoke
  passes over TLS on both hops.
- **Turning the meta hop's TLS on did not take effect until Nakama restarted, and the
  procedure did not say so.** Nakama reads `nakama-config` at start-up and a ConfigMap change
  does not restart a pod; `apply.sh` rolls Nakama only when its Deployment spec changes, which
  is true the first time the optional TLS refs arrive and false on any cluster that already
  has them. `k8s/data/README.md` Step 4 now restarts it explicitly, and `dev-up.sh`'s https
  probe failure names the cause when Nakama still answers plaintext.

### Changed

- **TLS is ON for both client hops on staging** (ADR-23, ADR-24), with its own pinned
  self-signed pair (not dev's). Cluster-side opt-in only -- Secrets and ConfigMap keys --
  no manifest change. Production stays off until it has a host (#425).

### Fixed

- **Backups of dev and staging backed up nothing, and a restore of the meta database did
  not work.** Found by the first PostgreSQL restore drill ever run (`docs/DISASTER-RECOVERY.md`,
  "Failure drill: PostgreSQL restore"):
  - `db/backup.sh` only knew the compose containers. Dev and staging keep their databases in
    k3d, and the k8s deploy stops the compose containers, so CD's `Back up databases` skipped
    both, printed `done` and went green -- the checkpoint that gates migrations covered
    nothing. Both `backup.sh` and `restore.sh` take `--kube-context`; CD passes it when
    `vars.DEPLOY_MODE == 'k8s'`; `backup.sh` reports how many databases it dumped and raises
    a `::warning::` when it is zero.
  - `restore.sh` staged the archive through `kubectl exec -i`, which truncates uploads at 32
    KiB multiples (measured 32768 / 98304 / 131072 of 133030 bytes). The meta restore failed
    with 0 users. k8s mode now uses `kubectl cp`, and every staged copy is md5-checked.
  - Both scripts verified with `pg_restore --list`, which reads only the table of contents
    and **accepted an archive truncated to 131072 of 133030 bytes**. They now read every data
    block (`pg_restore -f /dev/null`); the same archive is rejected and `restore.sh` stops
    before creating anything.

  After the fixes: meta restored with all 20 tables' exact row counts and a user+wallet
  checksum identical to live (500 users, 25 wallet-ledger entries); gamestate identical row
  for row.

### Added

- **An issue opens itself when CD on develop goes red, and closes on recovery.** CD failed on
  every develop run from 2026-09-13 to 2026-09-24 and nobody noticed: CI stayed green beside
  it and a red run notifies no one. The new `alert` job in `cd.yml`
  (`.github/scripts/cd-red-alert.sh`) keeps one `cd-red` issue open while it is red,
  comments on each further red run, and closes it on the next green one; it also posts to
  Discord if `DISCORD_WEBHOOK_URL` is set, but needs no secret. Push to develop only.
  A superseded (cancelled) run says nothing either way; a skipped deploy (an upstream job
  failed) counts as red. All seven verdict branches exercised against a stubbed `gh`.

### Fixed

- **CD on `develop` was red on every run for eleven days, for four independent reasons.**
  The last green `CD — Build & Deploy` on `develop` was 2026-09-13 05:52 (`14522e9`); every
  run since failed or was cancelled. The dev cluster's `nakama-config` TLS opt-in was created
  at 08:41 the same morning. Grouped by the job that failed rather than by the last line
  printed, the failures split into four defects -- three of them silent, which is why a
  green `CI` beside a red `CD` went unexamined. They also **masked a fifth**, in the game
  server: once the deploy got past them, the smoke test found a player killed during the
  reconnect hold (see `backend/gameserver-dotnet/CHANGELOG.md`).

  1. **`data.nakama_health` probed a TLS Nakama over plain HTTP** (the dominant one). The dev
     cluster is opted into meta-hop TLS (ADR-24) through the optional `nakama-config` keys.
     `dev-up.sh` discovers that and exports the https URL and pin -- **inside its own
     process**. CD runs `dev-up.sh` and `verify.sh` in separate steps, so the export never
     arrived, `targets/k8s-dev.env` fell back to its literal `http://127.0.0.1:7001`, and
     every deploy failed with `status 400` -- Nakama's answer to "Client sent an HTTP
     request to an HTTPS server". Both k8s targets now resolve the scheme from the cluster
     through `verify/lib/nakama_endpoint.sh`, the way they already read the server key.
     Measured on the same cluster: develop's target `FAIL data.nakama_health`; this one 6/6
     on layer 2. Staging, which did not opt in, resolves to `http://` and answers 200.
  2. **`printf ... | grep -qx` under `pipefail` reported a match as a miss.** `grep -q` exits
     on the first hit, `printf` takes SIGPIPE, and the pipeline status is `printf`'s. In
     `dev-up.sh`'s "stop the compose dev stack" a running container therefore read as
     stopped (CD logged `printf: write error: Broken pipe`). Reproduced deterministically:
     50 of 50 misses with the match on line 1 of a long list, 0 of 50 with a here-string.
     All five sites (`dev-up.sh` x2, `rollback-to-compose.sh` x2, `checks_registry.sh`) now
     use `grep -qx ... <<<"$list"`.
  3. **The image-import step died silently.** `rev=$(docker image inspect ... 2>/dev/null)`
     under `set -e`: one Docker Desktop shim flake failed the assignment, the script exited,
     and `2>/dev/null` had already discarded the only message. The log showed the step
     heading, then `exit 1`. Now retried five times, stderr kept out of the revision value
     (so shim chatter cannot trip the revision-mismatch refusal), and a persistent failure
     names itself.
  4. **`Back up databases` made one shim flake fatal.** `detect_docker` tried `docker info`
     once per candidate; it failed on develop after nine consecutive successes on the same
     runner, and the PostgreSQL dump it gates is deliberately fatal. Retried in `backup.sh`,
     `redis-backup.sh` and `redis-restore.sh`.

- **Every re-deploy briefly ran five-week-old game servers, and one split the world.**
  `dev-up.sh` applied the raw manifests, which name the moving `:develop` image, and pinned
  the real image afterwards. `:develop` is hand-retagged and lags the branch: in the dev node
  it was `307f1e8`, 2026-08-17, older than dungeon-mode registration (ADR-26). The dungeon
  manifest's `replicas: 0` exists to stop exactly this, but only works on a **first** deploy
  -- once the fleet and its Buffer autoscaler exist, the autoscaler holds the floor and Agones
  rolled real pods onto `:develop` before the pin. A five-week-old dungeon pod registers
  `map_01` like a map server, and its registry entry outlives the pod until its heartbeat
  expires. CD caught it once: the smoke test was routed to `dungeon-servers-...-7vh8n` on
  `map_01`, its join died with EOF, and the entry expired three seconds later -- a previous
  run had passed only by timing. The gateway manifest had the same shape.

  `apply` is now image-neutral: each manifest is rendered with the image the cluster is
  already running (the pinned one on a first deploy), and refused if the line to pin is
  missing or a moving image survives. The existing drain-and-pin logic still owns every
  image change. Checked on the live cluster: `kubectl diff` of the raw dungeon manifest shows
  the image going `42e484a -> :develop`; the rendered one shows no image change at all, and a
  server-side dry run accepts all three objects.

- **`cluster.restarts` failed forever on a completed init container.** The classifier read
  every container that is not `running` as a crash loop, "at any age". An init container is
  *supposed* to end `terminated` with exit 0, so any pod whose init container had restarted
  once -- a host reboot is enough -- failed every deploy until someone deleted the pod: the
  permanent-red trap the check's own `restartCount` note exists to prevent. Surfaced on the
  first deploy that reached verification: Nakama's `migrate` init container, restarted once
  by a reboot, now `Completed`. A completed init container (exit 0) is now settled and aged
  by its completion time; a failed init container, a crash-looping one, a terminated **main**
  container and a restart inside the window all still fail. Six fixtures cover exactly those
  cases; on the live dev cluster develop's classifier reports 1 RECENT, this one 0 RECENT and
  10 OLD, the `migrate` container still named as a warning rather than dropped.

- **`verify.sh` reported `VERIFY=PASS` for a run that verified nothing.** Found while fixing
  the above: `--layer data` (layers are numbered) selected zero checks and printed
  `checks: 0 ... VERIFY=PASS`, exit 0. An empty run, or one where every check skipped, now
  fails and names which. Proved both ways: the empty selection exits 1, layer 2 still exits
  0 with 6/6.

  **Why the compose dev stack keeps going down.** `COMPOSE_DEV_CONTAINERS` names
  `rpg-gateway rpg-nakama rpg-redis rpg-postgres rpg-postgres-game`, and every k8s-mode dev
  deploy stops them by design -- the cluster replaces them. Anyone using the compose stack on
  the same box will see Nakama and the gateway `Exited (0)` after a `develop` push. That is
  intended, and recorded here because it reads as a crash.

### Added

- **The three Agones fleet manifests now declare 48 `GAMESERVER_*` names instead of 9, and a
  test keeps them that way.** Closes #400.

  `50-fleet-map.yaml`, `agones/fleet-map-dotnet-dev.yaml` and `60-fleet-dungeon.yaml` each
  declared nine `GAMESERVER_*` names against compose's 41. A container receives nothing its
  spec did not name, so **24 gameplay knobs were unreachable on a cluster** — the whole enemy
  AI, combat and bot surface. A staging or production fleet ran the built-in defaults
  (enemies attacking, respawn on, `30 + 45/player`, an 8192-byte snapshot budget) with no way
  to change any of it short of editing the manifest.

  Each added knob is a `configMapKeyRef` against the existing `gameserver-config` ConfigMap
  with `optional: true`, so an absent key is not an error and a cluster that sets nothing
  behaves exactly as it did before. That matters here specifically: this manifest set is
  applied **unchanged to dev and staging**, so a required key would wedge every pod in the
  cluster that had not opted in. No new ConfigMap and no new apply step — operators add only
  the keys they actually set.

  Names are written out one per entry rather than pulled in with `envFrom`. `envFrom` reads
  as more flexible and is worse here: nothing in the repository would state which knobs a
  fleet supports, the gate would have no list to check, a key misspelled in the ConfigMap
  would be silently dropped instead of failing, and an explicit `env:` entry silently
  overrides an `envFrom` value — a precedence trap in the exact area this change is
  hardening.

  `GAMESERVER_JOIN_DEADLINE_SECONDS` was added to the **dungeon** fleet only, and it had
  never been passed to it. That is the one fleet running `GAMESERVER_MODE: dungeon` and
  therefore the only deployment where the knob does anything: without it an allocated dungeon
  pod that is never joined sits Allocated forever, because Agones does not reclaim an
  Allocated pod, and the replica is lost until an operator releases it by hand (ADR-26).

  **Three fleets, not the one the issue names.** Each declares its own `env:` list and
  inherits nothing from the others, so a fix applied to one leaves the rest on different
  configurations from the same ConfigMap — the fleet-side version of the `map02` divergence
  that has now happened twice under compose. The gate reads all three.

  Exclusions here are real, unlike the compose gate's empty dictionary, and each says what
  would happen if the name *were* declared: `GAMESERVER_ID` is forbidden (it beats
  `POD_NAME`, so every pod registers under one hardcoded id and every join is rejected with
  `Token is for a different server`); `GAMESERVER_PUBLIC_ADDR` cannot carry a port assigned
  at scheduling time under `portPolicy: Dynamic`; `GAMESERVER_TRANSPORT` is coupled to the
  port's `protocol:`, so forwarding it alone would advertise KCP through the registry while
  the port still speaks TCP and every client would fail against a fleet that is Ready and
  healthy; `GAMESERVER_MIGRATE_ONLY` would make a pod exit at boot and present as a
  CrashLoopBackOff whose logs show a successful migration.

### Changed

- **Eight more knobs are forwarded to both compose game-server services**
  (`GAMESERVER_CAPACITY`, `_MAX_PENDING_HANDSHAKES`, `_HANDSHAKE_TIMEOUT_MS`,
  `_MIN_PROTOCOL_VERSION`, `_MAX_INPUTS_PER_TICK`, `_MAX_PENDING_INPUTS`, `_GATHER_WORKERS`,
  `_TRANSPORT`). Part 2 of #404.

  Fifteen names were missing; seven were deliberately **not** added and are excluded by name
  with a reason, because a list assembled to make a gate pass is how a gate stops gating:

  | Name | Why it is not forwarded from `.env` |
  |---|---|
  | `GAMESERVER_ADVERTISE_HOST` | Agones only; compose declares no `AGONES_ENABLED`. Its compose counterpart `GAMESERVER_PUBLIC_ADDR` is forwarded, and exactly one of the two ever applies. |
  | `GAMESERVER_REGISTER_ON_ALLOCATED` | Agones only, same reason. Gated on the three fleets instead. |
  | `GAMESERVER_TICK_RATE` | Cannot take effect: the legacy scalar applies only when no `SIM_*` rate is set, and compose sets all three unconditionally. Set the `SIM_*` rates. |
  | `GAMESERVER_JOIN_DEADLINE_SECONDS` | Dungeon mode only; compose has no dungeon service — both game-server services pin `GAMESERVER_MODE: map`. Gated on the dungeon fleet. |
  | `GAMESERVER_MIGRATE_ONLY` | A one-shot invocation mode, not configuration. The one entry here that would be actively harmful: set once in a shared `.env`, every long-running server exits at boot instead of serving. |
  | `GAMESERVER_MAP_WIDTH` | A property of the map. The two services are two different maps, and one shared value would resize both — and `GAMESERVER_AOI_RADIUS` is validated against it. Set as a literal in the service's own block, next to `GAMESERVER_MAP_ID`. |
  | `GAMESERVER_MAP_HEIGHT` | As above; the two are set together, since `MapBounds.FromSize` takes both. |

- **`GAMESERVER_FIELD_DELTA` now reaches `gameserver-dotnet-map02`.** The seventh passthrough
  instance, and the second of exactly this shape: it had been added to `gameserver-dotnet`
  and never here, so field-level delta encoding was on for the map anyone would test on and
  off for the other, for as long as the knob had existed. Found automatically by
  `ComposeEnvPassthroughTests` the moment #404 declared the name as a constant; as an inline
  literal in `Program.cs` it was invisible to the gate.

### Fixed
- **Four bot-stat knobs reached neither game-server service.** `GAMESERVER_BOT_HP`,
  `GAMESERVER_BOT_ATTACK`, `GAMESERVER_BOT_DEFENSE` and `GAMESERVER_BOT_SPEED` are declared
  by the server, documented in `gameserver-dotnet/docs/README.md` and strictly parsed, and
  were absent from the `environment:` block of both `gameserver-dotnet` (in
  `docker-compose.yml`) and `gameserver-dotnet-map02` (in `docker-compose.override.yml`) —
  so setting any of them in `.env` reached nothing and the bots ran compiled defaults while
  the manifest said otherwise. Added to both.

  This is the **fourth** instance of the same failure in this file's history, after the
  `GAMESERVER_IMPORTANCE_W_*` weights and the `GAMESERVER_ENEMY_ATTACK*` family. It was not
  found by review: it was found by the new
  `gameserver-dotnet` test `ComposeEnvPassthroughTests` on its first run, which is the point
  of that test. A comment above each block has now failed four times, so the link between
  "add a knob" and "list it in two services" is mechanical from here.

- **`gameserver-dotnet-map02` never received the four importance weights.**
  `GAMESERVER_IMPORTANCE_W_{DISTANCE,CHANGE,TYPE,COMBAT}` were added to `docker-compose.yml`
  when that gap was first found and never to `docker-compose.override.yml`, so setting one
  in `.env` changed map_01's replication policy and silently left map_02 running the
  profile's own weights. **Two maps running different policies from one file is worse than
  the original gap**, because the knob demonstrably works and only works somewhere — the
  exact reason the passthrough gate checks both services rather than one. Added to map_02.

  This is the **fifth** instance, and it only became visible once the four names were
  declared as `const string` in `ImportanceSettings`: they had been assembled from a prefix
  and a suffix, so nothing — no reflection, no grep — could enumerate them.

- **`GAMESERVER_ENEMY_ATTACK_INTERVAL` now carries its floor where an operator will read
  it.** An enemy attack travels the ordinary input path, so `InputHandler` charges it the
  same 500 ms `GameConstants.AttackCooldownMs` it charges a player: the effective interval
  is `max(knob, 0.5s)` and a smaller value buys nothing. The knob reads like it would work,
  which makes it look like a broken setting rather than a documented floor, so both compose
  files now say so beside the variable along with the worst-case damage-per-second
  arithmetic and a pointer to `GAMESERVER_ENEMY_ATTACKERS_PER_TARGET` as the actual lever.

- **`docker-compose.yml` never passed `GAMESERVER_IMPORTANCE_W_{DISTANCE,CHANGE,TYPE,COMBAT}`
  to the game server**, while the comment directly above `GAMESERVER_IMPORTANCE` documented
  all four. Compose forwards only what the service lists, so setting one in `.env` reached
  nothing: no error, no warning, and `/status` went on reporting the profile's own weights.
  The knob read as "tried it, made no difference" — which is how it was found, while
  measuring `W_TYPE=7` against a live play session. Now listed with empty defaults, and an
  empty value is an absent variable to the server, so an operator who sets none of them gets
  exactly the profile's weights as before.
- **The verification suite could not verify a deployment with the meta hop's TLS on — three more
  consumers that had not moved with the flag.** Found by running `verify.sh` against the dev
  cluster after `dev-up.sh` finally succeeded:

  | Consumer | Symptom |
  |---|---|
  | `lib/checks_data.sh` | `curl` without `--cacert` printed **`observed: 000`** — a code that names no cause |
  | `verify/probe` | plaintext GET **hung** until the deadline, reporting Nakama as dead |
  | `lib/checks_flow.sh` | never passed the pin to the smoketest, so the flow check could not run |

  All three now take the pin, and `targets/k8s-dev.env` makes `VERIFY_NAKAMA_URL` and
  `VERIFY_NAKAMA_TLS_CERT` **overridable** so `dev-up.sh`'s exports win — it already writes the
  pin out of the cluster's own `nakama-tls` Secret.

  **`--cacert`/`RootCAs`, never `-k`.** An accept-anything probe passes against anything at all,
  which is the failure these checks exist to catch.

### Measured
- **`verify.sh --target k8s-dev` against the dev cluster, both hops on: 19 PASS, 1 FAIL, 2 SKIP,
  2 WARN.** `flow.smoke` reports `SMOKE=PASS` with a **sealed gameplay hop
  (chacha20-poly1305 over protobuf), TLS gateway hop, certificate PINNED**, plus persistence and
  a 30 s hold-window reload. Before these fixes the same cluster reported 6 PASS / 9 FAIL.

  The one FAIL is `refusal.alloc_wait`, which needs `docker run` and hit this box's intermittent
  docker (`exec: docker.exe: not found`; the daemon probe fails ~8 times in 10 here). Not a code
  result either way.

## [Unreleased]

### Fixed
- **`dev-up.sh`'s own Nakama health probe still spoke plaintext, and failed the whole deploy the
  first time the meta hop's TLS was on.** Nakama was healthy and answering TLS on that exact
  port; the script reported `ERROR: Nakama does not answer /healthcheck on the published port
  7001` and exited 1. A probe that has not moved with the thing it probes does not merely fail —
  it reports the **wrong cause**, and sends the reader to look at Nakama.

  The scheme now follows the flag, from the same `nakama-config` source of truth the game
  server's half is derived from. The pin is written out of the cluster's **own** `nakama-tls`
  Secret, like the gateway pin beside it, because a copy kept anywhere else can go stale and a
  stale pin fails in the one way that does not name itself.

  **`--cacert`, not `-k`.** Skipping verification would make the probe pass against anything at
  all, which is the failure it exists to catch. The certificate carries `IP:127.0.0.1` as a SAN
  for exactly this. `VERIFY_NAKAMA_TLS_CERT` is exported so the verification suite and any
  client this deploy hands the pin to check the same bytes.

  Measured: `./dev-up.sh` against `k3d-rpg-dev` with both hops on now exits **0** and prints
  `nakama answers https on 127.0.0.1:7001`. Before the fix, the same cluster and the same
  healthy Nakama exited 1.

  This is the fourth consumer of the meta hop found not to have moved with it — after the game
  server's ConfigMap (#358), the `killprobe` harness (#353) and the recipe's own verification
  commands (#351). Each was invisible until something exercised it.

## [Unreleased]

### Fixed
- **The meta hop's opt-in did not survive a deploy, and the way it failed hid itself.**
  `app/20-configmaps.yaml` is repo state carrying the plaintext defaults, so every `apply`
  resets `nakama-url` and `nakama-tls-pin` — while `nakama-config` in `rpg-k8s-data` is
  cluster-only and survives untouched. Half the flag reverted and half did not: Nakama kept
  terminating TLS and the game server was told to speak plaintext to it. My defect, from #354.

  **It does not show up when it happens.** Environment variables are fixed at pod creation, so
  the running game servers keep the values they started with and everything keeps working —
  until the next pod is created, by a crash or a scale or a rollout nobody connects to this.
  Measured today: a CD run reset the ConfigMap at 09:51, `killprobe` still reported `REWARDED`
  minutes later off the stale pods, and the cluster was one pod replacement away from every
  reward RPC failing.

  `nakama-config` is now the **one** source of truth and the game server's half is derived
  from it immediately after the apply, rather than maintained in parallel and checked later.
  The scheme is swapped rather than a host hardcoded, so the host keeps coming from the
  manifest.

  Verified against the live cluster in the exact state CD left behind:

  | | result |
  |---|---|
  | block run on the broken state | `http` + empty pin → `https` + `/etc/nakama-tls/tls.crt` |
  | the gate that failed CD, after | passes |
  | run a second time | idempotent, same values |
  | staging (no `nakama-config`) | **silent no-op**, stays `http` |
  | a freshly created pod | comes up `https` with the pin |

  That last row is the one that matters: the old state passed every check that reads a running
  pod, and only a **new** pod exposed it.

### Added
- **`dev-up.sh`'s gate proved itself on the real pipeline.** It failed the CD deploy at
  `1ce2bb7` with `ERROR: Nakama terminates TLS but gameserver-config nakama-url is
  'http://...'` — refusing exactly the half-disabled state described above, on a run nobody
  staged. A gate that has only ever been fired by hand is not known to fire.

## [Unreleased]

### Fixed
- **`docs/MONITORING.md` still named `gameserver_save_errors_total` twice.** #356 fixed the
  Grafana panel that queried it and left the document that told you to query it — so the
  dashboard was right and the instructions were still wrong. The metric **has never existed**:
  the instrument is `gameserver.player.saves`, exported as `gameserver_player_saves_total` with
  a `status` label, and `status="error"` was verified at the source
  (`_saveErrorTags`, `RecordPlayerSaveError`) rather than assumed.

  **Every other metric named in that file was checked against a running pod's `/metrics`**,
  because one wrong name is a typo and a pattern is a process problem. All nine exist. The
  save-errors name is the only casualty, so #356's finding was complete in scope as well as
  correct.

  Worth recording how nearly that check went wrong: the first sweep `exec`-ed into the gateway
  pod, which has no `wget`, got empty output, and reported five live gateway metrics as
  missing. Scraping the metrics **service** from a pod that does have a client returned all
  ten. A scrape that fails silently reads exactly like a metric that does not exist — the same
  shape as the panel this entry is about, met while fixing it.

## [Unreleased]

### Added
- **`GAMESERVER_IMPORTANCE=balanced` on the DEV stack only, and only the ordering half.**
  `docker-compose.override.yml` and the Agones **dev** fleet; the k8s manifests are
  untouched because one manifest set serves dev and staging, so turning it on there would
  turn it on for both.
  - Ordering decides which entities are emitted FIRST when the per-connection downlink
    budget bites. It defers nothing and adds no staleness — the worst case is that a
    different entity is a beat late than would otherwise have been — and the budget does
    bite at density: a 200-player cluster run shed hundreds of thousands of entity updates.
  - `GAMESERVER_REPLICATION_SCHEDULE` stays **off** everywhere. That half buys its 47 % by
    replicating player positions at 7.5 Hz (BENCHMARK.md Part XIV §44), which is not a
    dev-box decision.
- **`GAMESERVER_REPLICATION_SCHEDULE` wired into every game-server deployment**, set
  explicitly to `off` — every dirty entity due every world tick — so **nothing changes
  behaviourally**. It decides how often an entity of a given importance is re-sent; it
  changes neither the byte cap nor the candidate set. `tiered` without
  `GAMESERVER_IMPORTANCE` weights **exits 2 at startup** rather than degrading into a
  uniform staleness increase. Intervals are configured in milliseconds and converted through
  `SIM_WORLD_HZ`, so raising the world rate does not silently halve the staleness a manifest
  asked for. Read `replication_schedule` off `/status` on the pod — a fleet update reaches
  only NEW pods.
- **`GAMESERVER_IMPORTANCE` wired into every game-server deployment**, set explicitly to
  `legacy` — the pre-importance ordering — so **nothing changes behaviourally** and turning
  it on is a one-line manifest edit. It decides which entities are emitted first when the
  per-connection downlink budget bites; it changes neither the byte cap
  (`GAMESERVER_MAX_SNAPSHOT_BYTES`) nor the candidate set (`GAMESERVER_AOI_RADIUS`). An
  unknown profile, a malformed weight, or a weight on a factor the server has no data for
  all **exit 2 at startup**. As with every other game-server env var, a fleet update reaches
  only NEW pods — read `importance_profile` off `/status` on the pod rather than trusting
  the manifest.
- **`GAMESERVER_AOI_RADIUS` wired into every game-server deployment** — `.env.example`,
  `docker-compose.yml`, `docker-compose.override.yml`, `k8s/app/50-fleet-map.yaml`,
  `k8s/app/60-fleet-dungeon.yaml` and `agones/fleet-map-dotnet-dev.yaml` — set explicitly to
  `50`, which is the compiled-in default, so **nothing changes behaviourally** and tuning it
  becomes a one-line manifest edit rather than a code change. It is the largest single lever
  on downstream bandwidth (population inside a circle grows with the square of the radius).
  Two operational notes: an unparseable or non-positive value **exits 2 at startup** rather
  than falling back to the default, and because a GameServer's environment is fixed at pod
  creation, a fleet update reaches only NEW pods — read `aoi_radius` off `/status` on the pod
  rather than trusting the manifest.
- **The first alert rule in this repository** (`monitoring/alerts.yaml`, wired via
  `rule_files:` in `monitoring/prometheus.yaml` and mounted in compose). Until now
  monitoring was one scrape config and one dashboard: every number was visible to someone
  already looking and said nothing to anyone who was not, which ADR-24 §8.1 named as the
  reason a quietly broken reward path was only ever found by a human reading pod logs.

  `NakamaRewardsNotLanding` fires when more than half of `reward_kills` answers on a map
  have not landed for ten minutes -- a RATIO, not a rate, because an absolute threshold is
  wrong on an idle map in both directions. `NakamaRewardPathSilent` is its info-level
  companion for no answers at all while players are online, which is how the k8s fleet ran
  for weeks with `NAKAMA_URL` unset and every deploy green. No Alertmanager in this stack,
  so a firing rule surfaces on Prometheus' Alerts page and in Grafana -- stated in the file
  rather than implied.

### Fixed
- **A Grafana panel that has always read "No data".** `rpg-gameplay.json` queried
  `gameserver_save_errors_total`, which does not exist and never has -- the instrument is
  `gameserver.player.saves`, exported as `gameserver_player_saves_total` with a `status`
  label. Verified by grepping the whole module for the name (zero hits outside the
  dashboard) and by reading the live `_total` names off a running pod. Same shape as the
  `agones.dev/fleet` selector fixed yesterday: a query that silently returns nothing reads
  as good news.


### Fixed
- **The "turning it back off" instruction still described the mechanism its own section had
  just replaced.** #354 rewrote the meta-hop TLS recipe from "uncomment four files" to two
  ConfigMaps, and left a line eight paragraphs down saying turning it off is "the same four
  files in reverse". Mine, shipped in the same PR as the rewrite: I changed the section and
  did not re-read what sat under it.

  That is the exact failure this file now warns about twice — in the compose block, and in the
  four manifest comments — arriving a third time, in the document doing the warning. A
  paragraph is no more self-checking than a comment: nothing compiles either.

  **Both directions are now measured on `k3d-rpg-dev` rather than described**, which is what
  made the correction worth more than a one-line edit:

  | | off | back on |
  |---|---|---|
  | `NAKAMA_TLS_CERT` in the pod | empty | `/nakama/tls/tls.crt` |
  | `SSL mode enabled` in the log | absent | present |
  | `:7350` plaintext via the API proxy | `{}` | **BadRequest** |
  | `:7350` TLS via the API proxy | — | `{}` |
  | `dev-up.sh` gate says | plaintext (ADR-24's default) | terminates TLS |
  | `killprobe` end to end | — | `REWARDED: wallet map[] -> map[gold:20]` |

  The two Secrets were left in place across the cycle on purpose, and the off column proves
  the claim made about them: the files stay mounted and **nothing reads them** while the
  ConfigMap keys are absent. That is what `optional: true` buys, stated as a measurement
  instead of an assurance.

## [Unreleased]

### Fixed
- **A commented-out compose block that would have broken the file the moment anyone
  followed its own instruction.** The `gameserver-dotnet` TLS mount was written *inside*
  the `environment:` mapping, between `NAKAMA_TLS_PIN` and `GAME_DB_URL`. Commented it
  parses, so CI stayed green; uncommented -- which is what the comment tells the reader to
  do -- `volumes:` at four spaces closes `environment:` and the next entry is a syntax
  error. It is now a sibling of `environment:`, and **the check is the point**: the
  uncommented form is parsed, not read. A commented block is only as correct as the file it
  becomes, and nothing in CI reads comments.

  The harness caught its own bug first, which is worth recording: the initial version
  matched comment lines by exact stripped text, missed one by an indent, and reported a
  pass with `gameserver.volumes = None`. Matching by shape found all three.
- **`kubectl logs -l agones.dev/fleet=...` matches nothing, and says so quietly.** That
  label is on the GameServer CR, **not on the pod** -- the pods carry only
  `agones.dev/gameserver`, `agones.dev/role` and `agones.dev/safe-to-evict` (measured on
  k3d-rpg-dev). The verification step therefore answered `No resources found`, which reads
  like a quiet pass rather than a broken command. Now `-l agones.dev/role=gameserver
  --prefix`; `--prefix` is load-bearing because it names the pod each line came from, which
  is what separates one stale `Allocated` GameServer on the old plaintext `NAKAMA_URL` from
  a fleet-wide failure.
- **Comments left describing a mechanism that no longer exists.** The ConfigMap-driven
  opt-in replaced "four coordinated edits, uncomment these volumes", but four comments
  still told the reader to uncomment blocks that now ship uncommented and optional --
  `k8s/data/nakama.yaml` (env plus both volume blocks), both fleet files, and
  `20-configmaps.yaml`. Rewritten to say what the mechanism is now, and to say that they
  used to say otherwise.

### Added
- The compose half of the recipe now provides the mount it was telling operators to add by
  hand: `./tls:/nakama/tls:ro` on `nakama`, and the **public certificate only** on
  `gameserver-dotnet`. The k8s half was uncomment-and-apply and the compose half was prose.
- A pull-free alternative for the first verification step, for a cluster that cannot fetch
  `curlimages/curl`: the API server proxies it, and the `https:` prefix on the service name
  is what makes it speak TLS to the backend. The unprefixed form is the negative control.


### Changed
- **The meta hop's TLS (ADR-24) is a per-CLUSTER opt-in, not a manifest edit — and it is ON in
  dev.** The recipe used to be "uncomment blocks in four files", which cannot work: these
  manifests are applied **unchanged to dev and staging**, so an edit turned the flag on in both
  or neither, and a required Secret volume would have wedged every pod in the cluster that had
  not opted in.

  The mounts now ship uncommented with `optional: true`, and the paths come from ConfigMap keys
  that are also optional, so **an absent key is the flag off**. Turning it on is two ConfigMaps
  and two Secrets; turning it off is deleting them. This is the shape ADR-23's gateway TLS
  already uses, for the same reason.

  **Measured on both clusters with the same manifests, 2026-09-13:**

  | | dev (opted in) | staging (not opted in) |
  |---|---|---|
  | `NAKAMA_TLS_CERT` in the pod | `/nakama/tls/tls.crt` | empty |
  | files in `/nakama/tls` | the pair | **0** |
  | Nakama's log | `SSL mode enabled` | nothing |
  | `:7350` over plaintext | **`http:400`** | `http:200` |
  | `:7350` over TLS | `https:200` | — |

  The staging column is the control: the cluster that did not opt in was applied the same
  files and stayed plaintext and healthy.

### Added
- **A `dev-up.sh` gate for the meta hop, mirroring the gateway's.** It refuses the halfway
  states rather than deploying them:

  - exactly one of `tls-cert-path` / `tls-key-path` → error;
  - TLS paths named but no `nakama-tls` Secret → error (the volume is optional, so the paths
    would point at an empty directory);
  - **Nakama on TLS with the game server still on `http://`** → error. This is the dangerous
    one and it is not hypothetical: it happened here on 2026-09-13, and every reward RPC failed
    with `BadRequest code=-1 Client sent an HTTP request to an HTTPS server` **while the game
    itself kept working perfectly**. It is a `LogWarning` with no counter and no alert, so
    nothing but a human reading pod logs would ever have noticed;
  - `https` URL with no pin, or a pin whose Secret is absent → error (Nakama's certificate is
    self-signed by design, so .NET's own validation correctly refuses it and every reward RPC
    fails on the certificate);
  - a pin set while Nakama terminates no TLS → error, because a pin on a plaintext hop protects
    nothing while reading as though it does.

  The gate was exercised against the live cluster rather than reasoned about: it passes dev
  (opted in) and staging (not), and both dangerous states were **created on purpose** on dev
  and refused with `exit=1` before being restored.

### Fixed
- **`k8s/data/README.md` told you to create a Secret in a namespace that does not exist.**
  Steps 2 and the verification block said `rpg-k8s-app`; the namespace is `rpg-k8s-realtime`,
  and `rpg-k8s-app` appears in no manifest anywhere in the repo. Anyone following the recipe
  hit `error: failed to create secret namespaces "rpg-k8s-app" not found` at step 2 — which is
  at least loud. The verification command would have been worse: it would have reported no
  matching pods rather than a failure.
- **The README now records that a fleet update does NOT recreate an `Allocated` GameServer.**
  Environment variables are fixed at pod creation and a ConfigMap patch never reaches a running
  pod, so the new spec reaches only new pods — which is how the reward path above came to be
  broken on one server while the fleet looked fully rolled out.

## [Unreleased]

### Documentation
- **The probe move's real cost is now a named open item, not a reassuring sentence
  (ADR-24 §8.1, `k8s/data/README.md`).** The first write-up said the change was "not a
  regression, because the old target checked nothing either". That is true of *dependency*
  checking and false of one thing that matters: the old liveness probe would have
  **restarted the pod** when the `:7350` server itself stopped answering, and the new one
  will not. A narrow class of failure has lost its automatic recovery -- still the right
  trade against the four measured alternatives, but a cost, and now written where it will
  be found rather than re-derived.

  **Nothing else closes it in steady state**, checked rather than assumed: the gateway is
  not a consumer of this hop at all; the C# game server is the only in-cluster one and its
  Nakama failures are `LogWarning` with no counter and nothing on `/metrics`; there are **no
  alert rules anywhere** in `deploy/monitoring/`; and `dev-up.sh`, `checks_flow.sh` and the
  smoketest exercise the hop for real but only at deploy time. First notice is a human, when
  players cannot authenticate. The cheapest close is named and deliberately **not** built
  here -- a counter on the game server's existing Nakama outcome cases plus an alert on the
  failure rate, which catches the wedge and a certificate misconfiguration from the
  consumer's side.

### Fixed
- **Nakama's k8s probes and compose healthcheck no longer break when the meta hop's TLS is
  turned on (ADR-24 §8.1).** All three probes were `httpGet` on `:7350` with no `scheme` --
  the one port `--socket.ssl_certificate` converts to TLS -- so with the flag on they failed
  with `client sent an HTTP request to an HTTPS server` and the pod never became Ready
  (measured on k3d-rpg-dev 2026-09-12, rollout timing out with a healthy container). They now
  GET `/` on the metrics listener `:9100`, which the flag does not cover, so **one spec works
  in both modes** and no per-environment overlay is needed.

  **Compose had the same bug and nobody had recorded it.** Its healthcheck was bare
  `/nakama/nakama healthcheck`, and Nakama v3.40.0's subcommand is
  `http.Get("http://localhost:" + port)` -- hardcoded plaintext, no TLS branch -- so with TLS
  on the container would be marked unhealthy and every `depends_on: service_healthy` in the
  file would block. It is now `healthcheck 9100`, using the subcommand's port argument.

  The alternatives were rejected on measurements, not preference: `scheme: HTTPS` is wrong
  whenever TLS is off, which is the default at every deploy path; an exec probe cannot use
  `curl` or `wget` because `heroiclabs/nakama:3.40.0` is Debian 12 and ships neither (nor
  `nc`, `python3`, `openssl` -- measured in the running pod); and `tcpSocket` cannot tell a
  wedged Nakama from a healthy one. **The cost is stated rather than glossed:** `:9100` is a
  different `http.Server` in the same process, so the probes prove the process is serving
  HTTP, not that the client-API mux answers -- narrow, because the old target was a static
  200 that checked no dependency.

### Added
- **`NAKAMA_TLS_PIN`: the game server's end of the meta-hop trust decision (ADR-24 §8.2).**
  An `https://` `NAKAMA_URL` against a self-signed Nakama fails .NET's certificate validation
  and every reward RPC with it, while the game keeps working -- the quiet failure this hop
  specialises in. The new variable names a PEM the server pins byte for byte. Wired through
  compose (both files), `20-configmaps.yaml` as `nakama-tls-pin`, both Agones fleets, and
  `STACK_OVERRIDABLE`. Empty everywhere, which means .NET's own validation.
- **An enable recipe that can be followed verbatim**, in `k8s/data/README.md` §"Turning the
  meta hop's TLS on": certificate generation with the SANs both clients need, the two Secrets
  (private key in `rpg-k8s-data`, **public half only** in `rpg-k8s-app`), the four files that
  must move together, per-consumer verification commands, how to hand the pin to a Unity
  player, a docker-compose variant, and what the flag still does not cover. The manifests
  carry commented-out volume and volumeMount blocks so the recipe is uncomment-and-apply.

### Added
- **Gateway-hop TLS is ON for dev (ADR-23), and enablement is a per-cluster Secret rather than a
  manifest edit.** `GATEWAY_TLS_CERT`/`GATEWAY_TLS_KEY` now read from **optional** `gateway-config`
  keys. That shape is load-bearing: `40-gateway.yaml` is applied unchanged to dev and staging, so a
  literal path turns TLS on for both at once and the cluster without a `gateway-tls` Secret then fails
  to start -- both-or-neither is a deliberate startup error. Same trap ADR-26 hit with
  `GAMESERVER_SEALED`, where one value sealed two environments.

  `dev-up.sh` gains gates for the three half-configured shapes, and the third is the dangerous one:
  **a Secret present with no ConfigMap paths means TLS is silently OFF while someone believes they
  turned it on**, and nothing about a healthy gateway distinguishes that from success. It also writes
  the pin out of the cluster's own Secret on every deploy, so clients pin what the gateway actually
  serves instead of a copy someone remembered to update.

- **`verify.sh`'s `flow.smoke` pins the gateway certificate, and reads whether TLS is on from the
  CLUSTER.** Not from the target file, and not from whether a pin file happens to exist -- both can
  disagree with the deployment, and each disagreement blames the wrong thing. A pin supplied against
  a plaintext gateway now FAILS rather than being ignored, because somebody believing that hop is
  encrypted when it is not is exactly the state nothing else here would reveal.

  Without this the check would have become the thing that broke when TLS was turned on: an unpinned
  run against a TLS gateway fails with a bare `read length: EOF`, naming nothing from either end.

### Documentation
- **`CORE-COMPLETION.md`: every C item is done, and C5 was proven with two real built players.**
  Not a probe this time -- two Windows players, one creating a party through Nakama and one
  joining it by id, both entered the **same** dungeon instance (`127.0.0.1:7019`), which
  reported `players_online: 2` and `sealed_cipher: chacha20-poly1305`. Both were refused on
  their first join for not sealing and escalated themselves, which is the shipped default.

  The correction block added on 2026-09-12 -- when C1 was marked done on the strength of a Go
  probe while the client could not ask for a dungeon at all -- is marked resolved rather than
  deleted. The gap closed in a day; the lesson outlives it.

### Documentation
- **The join deadline and the dungeon autoscaler are now MEASURED on dev, not only
  unit-tested.** Both shipped with an explicit "never run on a cluster" caveat. The two
  `dungeonprobe` runs that leaked a two-replica fleet permanently on 2026-09-12 were repeated
  against the fix and the fleet watched every 20s: both leaked instances released themselves
  between **t+80s and t+100s** -- the 90s deadline -- and the fleet returned to its buffer.

  The same observation is the first live evidence for the autoscaler: **four** GameServers at
  t+20s is two allocated plus the two Ready spares the buffer maintains, converging back to
  two. Recorded in ADR-26's consequence, which now says measured rather than closed.

### Added
- **A buffer `FleetAutoscaler` on the dungeon fleet -- the first one in this project**
  (`k8s/app/70-fleetautoscaler-dungeon.yaml`, ADR-14 stage 7). Buffer policy, `bufferSize: 2`,
  `minReplicas: 2`, `maxReplicas: 6`, 30s fixed sync, on
  `rpg-k8s-realtime/dungeon-servers-dotnet-k8s`. ADR-18 forbids an autoscaler on a fleet that
  pins one `GAMESERVER_MAP_ID` for every replica, because the C# server self-registers at
  **startup** and a spare Ready pod is then a second live server for that map -- measured on
  k3d, `1 -> 2` put two members into `servers:map:map_01` 5.38s later with no allocation
  involved. **That argument does not reach this fleet**: its pods pin no map id and register
  nothing into the map index (ADR-26 decision 8), so a spare Ready pod is an idle instance
  waiting for a party, which is the exact shape ADR-18 decision 4 names as the unlock. The map
  fleet is unchanged: `replicas: 1`, no autoscaler.
  - `bufferSize: 2` counts **parties about to enter**, not players -- an instance holds one
    party (ADR-26 decision 2) and a party is capped at 4. Two is the figure dev already runs
    (`K8S_DUNGEON_REPLICAS` defaults to 2), so this codifies the standing number rather than
    inventing one. It buys the removal of a 5.38s cold pod start from inside the client's
    `EnterWorld` budget and claims **nothing** about capacity; no dungeon has ever run under
    load.
  - `maxReplicas: 6` is a **bound on ADR-26's measured instance leak**, not a capacity ceiling.
    A pod that is Allocated and never joined never self-shuts down (`everHadPlayer` stays
    false) and Agones never reclaims an Allocated pod; with no ceiling the autoscaler replaces
    every leaked pod indefinitely, turning a visible outage into an unbounded one. Raise it
    when the bounded join deadline ADR-26 asks for exists, not before.
- **`k8s/verify/tests/autoscaler_rule_test.sh`** -- runs the `cluster.autoscaler` decision
  offline against canned `kubectl get -o json` documents carrying the **real** shape of both
  fleets, and asserts three verdicts: PASS with no autoscaler, **FAIL** with one on the
  map-pinned fleet, PASS with one on the map-less fleet. It exists because the only live proof
  of a prohibition is to create the forbidden object on a shared cluster -- which is how the
  2026-08-18 proof had to be done -- and that manufactures the ADR-2 split-world hazard on
  purpose. No cluster, no mutation, both answers in one run.

### Changed
- **`cluster.autoscaler` now sweeps every Fleet in `VERIFY_NAMESPACES`**, not just the single
  fleet a target file names in `VERIFY_FLEET` (`k8s/verify/lib/checks_cluster.sh`). The old
  form was complete when there was one fleet and covered half the fleets once the dungeon fleet
  landed: an autoscaler placed on the fleet a target does not name was neither refused nor
  reported. **The map-id condition itself was not loosened** -- a pod template with no
  `GAMESERVER_MAP_ID` at all already returned empty from `fleet_wide_map_id` and already read
  as "not pinned", so admitting the dungeon autoscaler required no exemption. What it lacked
  was reach. `VERIFY_FLEET`, when set, is still asserted to exist.
  - The rule moved into `classify_fleets()`, which takes two JSON documents out of the
    environment and touches no cluster, so it can be tested offline. The separator between its
    fields is `|` and **not** a tab: tab is IFS whitespace, so `IFS=$'\t' read` collapses two
    adjacent tabs and a fleet with no map id would have had its autoscaler list read back as
    its map id -- which renders as a PASS on exactly the fleet the rule is about. Caught by the
    new test before it could be believed.
- **`dev-up.sh` applies the autoscaler after pinning the dungeon image, and deletes it when
  `K8S_DUNGEON_REPLICAS=0`.** A `minReplicas` floor overrides a manual scale, which collides
  with two existing deliberate behaviours. `60-fleet-dungeon.yaml` ships `replicas: 0` so
  `apply` cannot create a pod on the moving `:develop` tag before the pin -- on 2026-09-12 that
  race put three live servers on map_01 -- and an autoscaler in the bulk apply defeats that
  within one sync interval, so `70-*.yaml` is deliberately **not** in the bulk apply.
  `K8S_DUNGEON_REPLICAS=0` is the documented way to take dungeons out of service without
  editing a manifest, and a floor of 2 would undo it within 30s, so that path deletes the
  autoscaler instead. In steady state the two agree on the number (`allocated + 2` == 2 with
  nothing allocated); only the order matters.
- **`rollback-to-compose.sh` now retires the dungeon fleet too, autoscaler first.** It drained
  only the map fleet, leaving dungeon pods that nothing could allocate -- the compose gateway
  sets no `ALLOCATOR_FLEET_DUNGEON`. Deleting the `FleetAutoscaler` before the drain is not
  tidiness: with the floor still in place the scale-down reverses itself within 30s.

### Documentation
- **ADR-14 stage 8 closes as "retired and documented", not "deleted", and the report says
  which.** Checked before deleting anything: the Go-image manifests
  (`fleet-map.yaml`, `fleet-dungeon.yaml`, `fleet-map-dev.yaml`, `fleet-dungeon-dev.yaml`,
  `allocation.yaml`, `autoscaler.yaml`, `autoscaler-dev.yaml`) were **already** deleted in
  `6281c72`, and `map-servers-dev` / `dungeon-servers-dev` are gone from `k3d-rpg-dev`
  (verified read-only). The three files left in `deploy/agones/` are **not** Go manifests:
  `fleet-map-dotnet-dev.yaml`, `allocation-dev.yaml` and `secret-example.yaml` are the C# dev
  fleet in `rpg-realtime`, applied by `k3s/setup-dev.sh`, verified by the `dev-agones` target,
  named by `docker-compose.yml`/`.env.example` through `ALLOCATOR_FLEET_MAP`, and scaled
  **back to 1** by `k8s/rollback-to-compose.sh`. Deleting them deletes the documented rollback
  out of the k8s app tier, so they stay and the documentation that called them live was fixed
  instead.
- **`docs/K3S.md`'s manifest table listed the deleted Go manifests twice**, in two blocks that
  disagreed with each other and with the directory. Rewritten to the three files that exist,
  with a pointer to the app-tier fleets, which are a different set in a different namespace.
  "Why there is no autoscaler" is now "Why there is no autoscaler on a MAP fleet (and why the
  dungeon fleet has one)" and carries the stage-7 outcome plus the two ordering rules.
- **`k8s/app/README.md` no longer claims "this does not replace anything".** That stopped being
  true when `dev-up.sh` gained its retire step; the legacy fleet is the rollback target, not
  the live one. Adds the `70-*.yaml` row and a table of the three ways a manual scale and the
  autoscaler would fight, with the resolution for each.
- **ADR-18 and ADR-26 amended rather than rewritten.** ADR-18 gains an amendment recording that
  its decision-4 unlock arrived as a *second fleet* rather than as either named mechanism, that
  decision 1 is untouched, and that the check was widened rather than weakened. ADR-26's
  "cluster.autoscaler needs a second look" consequence records what the second look actually
  found: not the feared false FAIL, but a check that inspected only one fleet.
- **`CORE-COMPLETION.md` C4 marked done**, which closes the last C item.
- **`60-fleet-dungeon.yaml` carried two near-identical copies of its own header comment**, both
  still opening "TWO, and this is the fleet where a spare is meaningful" while the value below
  had become `replicas: 0`, and both still saying "STILL NO FleetAutoscaler ... the check moves
  first". Collapsed to one block that keeps the map_01-fallback history (which is why the rule
  is worded "registers no map" rather than "pins no map id") and records that the check did
  move first and the autoscaler now exists in its own file.
- `deploy/CLAUDE.md`, `docs/README.md`, `k8s/README.md` and `k8s/verify/README.md` updated for
  the new manifest and the check's new scope. `docs/REALTIME-FLOW.md` was left alone
  deliberately: its header scopes it as historical analysis dated 2026-08-17, and the fleet
  listing in it is evidence from that date rather than a claim about today.

### Fixed
- **`CORE-COMPLETION.md` said the gate was open; it is open on the backend only.** C1 and C2
  were proven by a Go probe, and the Unity client has **none** of either: `party_id` appears
  nowhere in `com.cuvara.netcode`, nothing in `Assets/Scripts/` mentions a party or a dungeon,
  and the client is pinned to a netcode version predating the wire field. A real player cannot
  ask for a dungeon — there is no field to ask with. Added as **C5**, and the correction states
  the lesson rather than only the fact: "measured on dev" meant measured with the tool that was
  easiest to write, and a probe speaking the protocol directly proves a backend while proving
  nothing about whether anyone can reach it.

### Documentation
- **`CORE-COMPLETION.md`: the gate is open.** C1 (dungeon instancing) is marked done and
  measured, not asserted -- a party created through Nakama, two members entering, both handed
  the **same** instance address, an outsider refused by name, and map entry unaffected on the
  same gateway. The file now states what content may be written against and, more usefully,
  what it must not: position inside a dungeon is not durable (ADR-26 decision 5), encounters
  are not resumable (decision 4 defers encounter checkpointing), and the per-server player
  ceiling is still unknown (ADR-7, blocked on hardware).

### Fixed
- **The dungeon fleet ran an unpinned image and put three live servers on `map_01`.** Caught
  by `verify.sh` on the dev deploy (`registry.one_server` FAILED) -- after the pods were live.

  `dev-up.sh` pins the resolved commit over the manifests' moving `:develop` tag, but it only
  did so for the **map** fleet; adding the dungeon fleet to the `apply` line without adding it
  to the pin left its pods on whatever `:develop` happened to be. That image predated
  dungeon-mode registration, so the pods self-registered into `servers:map:map_01` exactly
  like map servers. Measured in Redis: `SMEMBERS servers:map:map_01` held both dungeon pods
  alongside the map pod, and the dungeon pods carried `rpg-mmo/gameserver-dotnet:develop`
  while the map pod carried the pinned commit.

  Two changes, because pinning alone is not enough: `apply` creates pods the instant it runs,
  **before** the pin. So the manifest now ships **`replicas: 0`** and `dev-up.sh` scales it to
  `K8S_DUNGEON_REPLICAS` (default 2) only after pinning. A fleet that cannot run the wrong
  build beats a fleet that runs it briefly, and "briefly" here means long enough to break
  ADR-2 and fail a deploy. Applying the file by hand now yields zero pods, for the same reason
  a hand-apply would get the unpinned image.

  No drain-on-image-change for this fleet, unlike the map fleet, and that is deliberate: its
  pods claim no map, so old and new replicas running together is not a split world -- they are
  interchangeable instances, and a party allocated to an old one keeps it until the run ends.

### Changed
- **The dungeon fleet runs `replicas: 2` now that dungeon-mode registration has landed.** It
  shipped at 0 for one reason, recorded here because the reason is the interesting part:
  `Program.cs` resolves `--map-id ?? GAMESERVER_MAP_ID ?? "map_01"`, and this fleet pins no
  map id **on purpose** -- so every pod of it fell back to `map_01` and self-registered
  there, which with the map fleet's pod is three live servers for one map. The fallback was
  the hazard, not a missing value.

  That is closed: in dungeon mode the server writes its `servers:id:` hash and is never added
  to `servers:map:`, whatever map id the fallback hands it, pinned by a test that names the
  fallback. Raising the count is therefore safe **after** that change and was not safe before,
  which is why it is a separate commit rather than the one the manifest comment asked for --
  the property that matters is the order, and this is the order.

### Fixed
- **The dungeon fleet ships at `replicas: 0` until the game-server half lands.** As merged it
  was `replicas: 2`, and that was one deploy away from splitting dev's world. The fleet
  deliberately pins no `GAMESERVER_MAP_ID` -- but `Program.cs` resolves
  `--map-id ?? GAMESERVER_MAP_ID ?? "map_01"`, so **today** every pod from it falls back to
  `map_01` and self-registers under it. Three live servers for one map: the exact ADR-2
  invariant ADR-26 was written to protect. `verify.sh`'s `registry.one_server` would have
  caught it and turned the deploy red, so it would have failed loudly rather than silently --
  it would still have split the world first. ADR-26 decision 8 (in dungeon mode the server
  publishes its own `servers:id:` entry and registers no map) is what makes a non-zero replica
  count correct, and the count moves back to 2 in the same change that lands it.

### Added
- **`app/60-fleet-dungeon.yaml`: the dungeon fleet (ADR-26 / ADR-14 stage 6).** Two things
  make it not-a-second-map-fleet, and both are ADR-26 on the deployment side.

  It **pins no `GAMESERVER_MAP_ID`**. A map pod claims `map_01` at boot and is found through
  `servers:map:map_01`; a dungeon pod claims nothing and is allocated to a party, with the
  gateway recording that mapping itself. A map id here would put every replica into the map
  index and let `FindServer` hand a passing player someone else's dungeon.

  It runs **`replicas: 2`, and spare Ready pods are correct on this fleet.** ADR-18 forbids
  that on the map fleet because every replica self-registers under one map id, so a spare is
  a second live server for one world. None of it applies to a fleet whose pods register no
  map -- ADR-18 names exactly this shape as the condition that unlocks `replicas > 1`. A
  spare is what makes dungeon entry fit inside the client's EnterWorld budget instead of
  paying a cold pod start inside it. **Still no `FleetAutoscaler`**, although one is now
  defensible: `verify.sh`'s `cluster.autoscaler` check fails on any autoscaler it finds and
  stands down only for a per-pod-map-id fleet, so adding one before the check knows about
  this fleet turns every deploy red on a healthy stack. The check moves first.

  Capacity is **8**, and it is not a tuning knob: a dungeon instance holds one party, the
  party cap is 4, and the slack covers a reconnecting member still inside the 60s hold being
  counted alongside their replacement. Resources are bounds scaled from the map fleet's
  measurements, **not** dungeon measurements -- no dungeon has ever run.

### Changed
- `40-gateway.yaml` sets `ALLOCATOR_FLEET_DUNGEON` (it was `""` because no such fleet
  existed) and gains `NAKAMA_URL`/`NAKAMA_HTTP_KEY`, both **optional**, used for one
  question asked once per dungeon entry: is this user in the party they named. Absent, the
  gateway refuses dungeon entry with a message saying dungeons are not configured and map
  play is untouched -- which is why these are optional here while the game server's
  identically-named variables are not: there an absent URL silently awards no rewards, here
  it closes one door loudly.
- `dev-up.sh` applies the new fleet alongside the map fleet.

### Documentation
- **`CORE-COMPLETION.md` C3 (Android) is done, and was measured rather than assumed.** An
  Android player built for `arm64,x86_64` ran on an x86_64 emulator against the dev cluster,
  reached IN WORLD, was kicked `no_sealed_session`, reconnected with sealing, established the
  session and stayed in world -- the full ADR-22 escalation path, on the platform the game
  targets, for the first time. Server side: `players_online: 1`,
  `sealed_cipher: chacha20-poly1305`. Two client gaps were found doing it (arm64-only builds
  install on no usable emulator; an Android build could not be pointed at a backend at all)
  and are fixed in the client repo. The gate itself is unchanged: **C1 and C2 still stand
  between here and gameplay content.**

### Documentation
- **`docs/CORE-COMPLETION.md`: the checklist that says when the gameplay-content gate
  opens.** "Is the core done?" was being answered from memory, and both places that record
  state have been caught describing a state that had changed under them. Its rule is ADR-14's
  own: a row is ✅ only when it has been *demonstrated*, not when the code exists. The audit
  finds **two** items standing between here and gameplay content -- dungeon instancing
  (ADR-14 stage 6; `--mode=dungeon` changes exactly one thing today, the hold TTL, and the
  word "checkpoint" appears in no `.cs` or `.go` file in the repo) and party/social in Nakama
  (`backend/nakama/` has `auth/` and `economy/` only), the second being a precondition of the
  first because dungeons allocate *per party*. Android proof and ADR-14 stages 7-8 are listed
  as real but non-gating: they do not change the shape of any flow content sits on. Five more
  items are listed as blocked on something that is not code, so nobody plans work against them.
- **ADR-14's status line said stages 5-8 remain open; stage 5 has shipped.** Dev and staging
  gateways run `ALLOCATOR=agones`, a pod reaches `Allocated`, and `flow.smoke` joins a real
  client to it -- stage 5's own definition. Same staleness the ADR itself warns about two
  sentences earlier.


### Added
- **`dev-up.sh` now gates on the leaderboard the Nakama plugin refuses to boot against,
  and says why the rollout failed when it fails anyway.** `kills_alltime` must be
  `authoritative=true`; the Go plugin fails `InitModule` rather than accept a
  client-writable kill leaderboard. Nothing said so where it was read: Nakama crash-looped,
  `rollout status` timed out 300s later, and CD printed `error: timed out waiting for the
  condition` with no mention of leaderboards -- the cause was only in the pod log. **This
  defect lives in each environment's database, not in the image**, so a green dev deploy
  predicted nothing: dev was fixed by hand on 2026-09-10 and staging failed identically on
  2026-09-12 during the develop -> staging promotion. Production has never been deployed
  and would have met it on its first run. The gate prints the record-preserving `UPDATE`
  verbatim, and skips (rather than fails) when the table does not exist yet, which is the
  first-ever-deploy case. The `rollout status` for Nakama is now wrapped so a failure dumps
  the pod's last 20 log lines into the same output.


### Fixed
- **Nakama's k8s probes do not follow its TLS decision, and the hazard is now recorded where
  someone will hit it.** All three (`startup`, `readiness`, `liveness`) are `httpGet` with no
  `scheme`, which means HTTP. Set `NAKAMA_TLS_CERT/_KEY` and Nakama answers TLS on the same
  port, so every probe fails with `client sent an HTTP request to an HTTPS server` and the
  pod **never becomes Ready** — measured on k3d-rpg-dev 2026-09-12, the rollout timed out
  with the container itself healthy.

  Not fixed here, deliberately: there is no per-environment overlay to vary a probe in, so
  the fix has to be one spec that works both ways. `scheme: HTTPS` is wrong when TLS is off,
  and an exec probe needs a shell and curl in the Nakama image. That is a decision for
  whoever enables TLS, and it is now written at the probes instead of waiting to be
  rediscovered as a timed-out rollout.

### Added
- **The gateway can be given a TLS certificate without editing the Deployment.**
  `k8s/app/40-gateway.yaml` now mounts a `gateway-tls` Secret at `/etc/gateway/tls`, so
  turning ADR-23's TLS on is setting the two paths that were already there rather than
  rewriting the pod spec. The volume is `optional: true`, which is load-bearing: the Secret
  does not exist on an environment that has not opted in, and a required volume would stop
  every gateway pod there with `CreateContainerConfigError` — turning an opt-in feature into
  an outage for everyone who did not opt in.

  **It stays OFF, and the reason is now measured rather than assumed.** On k3d-rpg-dev with
  the paths set, the gateway logged `"tls":true,"encrypted":true,"authenticated":true` and
  three Unity clients played through it — gateway TLS and the sealed gameplay hop live at
  the same time — **but only because they were handed the certificate to pin**
  (`-cuvara-gateway-tls 1 -cuvara-gateway-tls-cert <PEM>`).

  Unlike the sealed gameplay hop, a mismatch here **cannot name itself**. The listener is
  wrapped in TLS, so it has no way to answer a plaintext client in a language that client
  understands: a player build without the flag gets a closed socket, not a stated cause. The
  escalate-on-refusal path that made sealing work by default (netcode v0.36.2) is therefore
  unavailable here. Enabling it needs a certificate the client already trusts, or the pin
  shipped with the client — a deployment decision, not a flag.

### Fixed
- **Two roadmap claims that the last two days made false.** `ROADMAP-SECURITY.md` step 5
  still read "NOT YET IN ANY DEPLOYMENT" after dev and staging were flipped to `require` and
  CD began verifying it on every deploy; step 6 still said the client "needs two things" that
  netcode v0.36.0 shipped. Both now carry what was measured, including the four defects that
  only surfaced when sealing was actually switched on.

### Changed
- **The k8s gameplay hop is sealed: `GAMESERVER_SEALED` moves `off` -> `require` in
  `k8s/app/50-fleet-map.yaml`, and `VERIFY_SEALED` moves `0` -> `1` in
  `k8s/verify/targets/k8s-dev.env` and `k8s-stg.env`.** ADR-22 sealed sessions
  (ChaCha20-Poly1305 over an authenticated X25519 exchange, HKDF-SHA256, the sequence
  doubling as the replay counter) are implemented on all three sides and the game-server
  binary has defaulted to `require` since 2026-09-10; every deployed environment pinned it
  `off`. This flips the k8s fleet.

  **THIS CHANGE HAS A MERGE ORDER, AND IT IS NOT OPTIONAL.**

  1. The Unity client ships first — a netcode release that registers the **protobuf** codec
     and sets `NetworkSettings.RequireSealedSession`, pinned in the client's
     `Packages/manifest.json` **and** `packages-lock.json`, in a **built player**. It is not
     a deployment variable and it cannot be turned on from this repo.
  2. Only then does this change merge and deploy.

  Done in the other order, **every player is refused at the join**. There is no degraded
  mode and no plaintext fallback by design (ADR-22 decision 3, `SealedPolicy.RefusalFor`),
  so the outcome is a closed door, not a slow connection. **What it looks like, so the next
  person recognises it instead of debugging the cluster:**

  ```
  [DOTSNet] FATAL: ... gateway closed the connection during the handshake
  ```

  followed by reconnect attempts that all fail the same way. Server-side the cause is named
  properly, and that is the log to read: a JSON client is refused with
  `encoding_cannot_seal`, a protobuf client that never sends the hello with
  `sealed handshake failed (NoHello)`. **The revert is this one manifest value plus the two
  target files, together** — flipping the manifest back without the targets, or the reverse,
  is a red deploy on a healthy stack.

  **Why the old comment was wrong.** The line said "flip this when the smoketest speaks
  protobuf". The smoketest has spoken protobuf since `-encoding proto` landed
  (`backend/smoketest/smoke/helpers.go`), and both deploy paths derive `SMOKE_SEALED=1` with
  `SMOKE_ENCODING=proto` together (`cd.yml` .env generator, `backend/deploy/stack.sh`). So
  the stated condition was already met while the real blocker — the shipped client — was
  written down nowhere.

  **Measured on the live `k3d-rpg-dev` cluster, 2026-09-11, with `require` in force:**

  | client | result |
  |---|---|
  | Go smoketest `-sealed -encoding proto` | `sealed=true ... SMOKE=PASS` |
  | Go smoketest, JSON, same server | refused, correctly |
  | the real Unity client | **FAILED** — registers the JSON codec, never sets `RequireSealedSession` |

  **Blast radius: dev AND staging.** There is no per-environment overlay — dev and staging
  apply the same `k8s/app/*.yaml` into the same namespaces on different clusters, selected
  by `vars.KUBE_CONTEXT` / `vars.K8S_VERIFY_TARGET`. One literal seals both, which is why
  `k8s-stg.env` is flipped here too. Production is untouched: it is not a `k8s`-mode
  environment (there is no third verify target, and `dev-up.sh` hardcodes the
  `rpg-k8s-*` namespaces, so a second k8s environment would need its own cluster).

  **The compose/host paths need no change in this repo.** `docker-compose.yml`,
  `docker-compose.override.yml` and `scripts/deploy-local.sh` all read
  `${GAMESERVER_SEALED:-off}`, and `cd.yml` normalises the same variable and derives both
  `SMOKE_` values from it. An environment on `DEPLOY_MODE=host` or `containers` opts in by
  setting the `GAMESERVER_SEALED` **GitHub Environment variable** to `require` — one
  reviewable place, no code change — and the same client precondition applies to it.

  **What sealing buys while `binding_verified=false`, stated so it is not overstated.** The
  passing smoke run reported `sealed=true binding_verified=false`. That is the shipped-client
  state, not a defect: the server always signs a binding over a transcript covering both
  ephemeral public keys (`SealedHandshakeServer.RunAsync`), but verifying it needs
  `JOIN_TOKEN_SECRET` — the HS256 key the gateway **mints join tokens with**
  (`gateway/transfer/join_token.go`, `shared/config/config.go:86`). A client holding it could
  forge a join token for any player on any server, a strictly worse break than the one the
  binding defends against, so no shipped client may carry it. **The hop therefore gets
  confidentiality against a passive eavesdropper and nothing against an active one**
  (`shared/sealed/client.go:23-37`). Only the load generator, which mints its own tokens,
  currently proves the man-in-the-middle defence. Do not let "the gameplay hop is encrypted"
  be read as "the game server is authenticated"; the fix is the pinned identity key, which
  is unbuilt (ADR-23).

### Fixed
- **The stale-plugin warning is now a `::warning::` annotation, because the plain one was
  invisible and it cost the entire economy.** `dev-up.sh` has warned about Nakama plugin
  drift for weeks. On 2026-09-10 CD printed exactly that line, the deploy went green, and
  nobody read it:

  ```
  WARNING: rpg-mmo/nakama:3.40.0 was built from 768ca78…, whose backend/nakama backend/shared
    differ(s) from this commit. The plugin in the cluster predates the code being deployed.
  ```

  The consequence was not cosmetic. The image tag is a **Nakama version**, so it never
  moves; the `nakama.so` inside it was built **2026-08-20** and predates the batched
  `reward_kills` RPC (#233/#274). The game server had been calling it ever since, and every
  call came back `NotFound code=5 {"error":"RPC function not found"}`. Measured on live
  `k3d-rpg-dev`: `reward_kill` and `submit_kill` answered 400, `reward_kills` answered
  **404**.

  So the reward path was broken in three layers, each hiding the next: the Fleet never
  passed `NAKAMA_URL` (fixed in #315, and the server simply issued no RPC); then the RPC
  reached Nakama and did not exist; and the rebuilt plugin then refused to start at all.

  The warning stays non-fatal — a deploy that refuses because the plugin is a few commits
  old helps nobody — but it now surfaces on the run summary instead of in scrollback.

### Added
- **The deploy rebuilds the Nakama plugin image when it has drifted, instead of only saying
  so.** `dev-up.sh` used to state that it "cannot rebuild the image". That was a choice, not
  a limit, and the choice is what let a three-week-old plugin sit in the cluster: the image
  tag is a Nakama *version*, so nothing ever moved it, and no job anywhere rebuilt it.

  On drift — or on an image whose revision label cannot be audited, which is now treated the
  same way, because trusting an image that cannot say what is in it is how this survived —
  the deploy rebuilds from the current commit and re-imports.

  It then **restarts the Deployment**, which is the half that is easy to miss: the rebuilt
  image reuses the tag, so `kubectl apply` sees no diff and the old pod keeps running the
  old plugin beside a freshly imported image. That state is indistinguishable from a
  successful deploy, and it is what a rebuild-without-restart would have produced.

  A failed rebuild is loud but not fatal (the cluster keeps the old plugin; refusing the
  whole deploy over a plugin build is a worse failure than the drift). `NAKAMA_AUTO_REBUILD=0`
  opts out, for a plugin someone is deliberately holding.

- **`kills_alltime` was writable by clients on `dev`.** The rebuilt plugin refused to boot:

  ```
  setup leaderboards: leaderboard kills_alltime exists with authoritative=false,
  so clients can write their own scores
  ```

  That refusal is the feature — it is how a leaderboard created before the check became
  visible. Fixed with the documented `UPDATE leaderboard SET authoritative = true`, which
  keeps existing records; Nakama then started and `reward_kills` answered 400 instead of
  404.

  Anything deployed from a Nakama DB older than that check should be audited the same way:
  `SELECT id, authoritative FROM leaderboard;`

### Fixed
- **The k8s Fleet never told the game server where Nakama was, so no reward RPC has ever
  been issued from it.** The C# server reads `NAKAMA_URL`; absent, it logs
  `Nakama: disabled (NAKAMA_URL unset)` and issues nothing. The Fleet passed no `NAKAMA_*`
  variable at all — and carried no comment saying so, unlike `GAMESERVER_SEALED` beside it,
  which pins itself off with a paragraph of reasoning. Compose has always passed
  `NAKAMA_URL` (`docker-compose.yml:432`), so the gap was k8s-only and invisible to
  everything that runs under compose. `dev` runs `DEPLOY_MODE=k8s`. The exactly-once kill
  rewards merged in #274 had therefore never executed on the environment that deploys.

  The Fleet now takes `NAKAMA_URL` from `gameserver-config` and `NAKAMA_HTTP_KEY` from
  `rpg-app-secrets`, **neither `optional`**. That differs from `GAME_DB_URL` next to it on
  purpose: an absent DSN has a defined, handled meaning (in-memory store), while an absent
  Nakama URL means "the rewards you believe are being awarded are not", which has no safe
  reading — so a missing key must stop the pod rather than start one that looks healthy.

  A Secret cannot cross a namespace, so `runtime.http_key` now lives twice — `nakama` in
  `rpg-k8s-data` (what Nakama starts with) and `rpg-app-secrets` in `rpg-k8s-realtime`
  (what the game server presents). `dev-up.sh` asserts they are equal, exactly as it
  already asserts `JWT_SECRET` against the gateway's, because nothing else compares them
  and a mismatch is a 401 on every reward while both workloads report healthy.

  Verified on live `k3d-rpg-dev`, not inferred. Before: the checks refuse
  (`rpg-app-secrets has no nakama-http-key`, `gameserver-config has no nakama-url`). After:
  the recycled pod logs `Nakama: http://nakama.rpg-k8s-data.svc.cluster.local:7350`, and a
  probe pod in the realtime namespace, taking the key from the same Secret the Fleet reads,
  gets **400 `user_id is required`** — authenticated and into the handler — against **401**
  for a wrong key and **401** for Nakama's published default.

### Changed
- **The deploy gates say so when they pass.** `dev-up.sh` printed only on failure, so a log
  could not distinguish "the check ran and passed" from "the check was never there" — which
  is the class of fault these checks exist to catch. The JWT match, the static-key check,
  the http-key match and the Nakama URL each now print one line on success.

### Fixed
- **The ADR-24 Nakama key gate did not cover the environment `dev` actually deploys.** That
  gate writes `deploy/.env` — the **compose** path. `dev` runs `DEPLOY_MODE=k8s`, where the
  keys come from the out-of-band `nakama` Secret in `rpg-k8s-data` instead, so nothing
  checked them. Measured on live `k3d-rpg-dev` *after* the gate shipped and CD went green:

  ```
  GET /v2/rpc/reward_kill?http_key=defaulthttpkey  ->  400 "user_id is required"
  ```

  400, not 401: the published default key had **passed authentication and reached the
  handler**, on the deployed dev environment, gating the server-only `reward_kill` /
  `submit_kill` RPCs. The Secret held `NAKAMA_HTTP_KEY = defaulthttpkey` literally.
  (`NAKAMA_SERVER_KEY` there was already a real value, which is why only one of the two
  showed.)

  `dev-up.sh` now asserts both static keys the same way it already asserts `JWT_SECRET`
  against the gateway's — present, and not at Nakama's published default — and refuses to
  deploy otherwise. The assertion lives where the Secret is read, because that Secret is
  applied out-of-band and nothing else looks at it.

  `k8s/data/secrets.example.yaml` no longer ships `defaultkey` / `defaulthttpkey` as its
  values. A copy that already contains a working default is a copy nobody edits; the
  placeholders now name the command that produces a real one.

  **Nothing consumed the rotated key**, which is worth recording rather than assuming: the
  k8s game server logs `Nakama: disabled (NAKAMA_URL unset)`, so no reward RPC has ever been
  issued from that deployment. Rewards not flowing in k8s `dev` is a separate gap, not
  closed here.

### Security

- **CD now FAILS the deploy when either Nakama static key is unset or left at its published
  default** (ADR-24). This closes a defect, not a hypothetical: `cd.yml` **never wrote
  `NAKAMA_HTTP_KEY` at all**, and `deploy/.env` is regenerated wholesale, so the name was absent
  from the file and compose's `${NAKAMA_HTTP_KEY:-defaulthttpkey}` resolved to the default **in
  every environment CD deploys** — for the Nakama flag and for the game server's client env alike.

  That key gates the **server-only** `reward_kill` / `submit_kill` RPCs. Measured against the live
  stack rather than inferred: no key gives `401 "Auth token or HTTP key required"`, a wrong key
  gives `401 "HTTP key invalid"`, and `defaulthttpkey` gives `400 "user_id is required"` — i.e. it
  passed authentication and reached the handler. `defaultkey` likewise mints accounts and sessions
  (`200` vs `401` for a wrong key). It failed **open and silently**: rewards flowed and nothing
  warned.

  `NAKAMA_SERVER_KEY`'s `:-defaultkey` fallback in the generator is also gone — the gate already
  refuses empty and refuses the default, so a fallback could only reintroduce what it exists to
  prevent.

### Added

- **`NAKAMA_TLS_CERT` / `NAKAMA_TLS_KEY` — Nakama terminates TLS on its own listener**, OFF by
  default and pinned explicitly at `docker-compose.yml`, `docker-compose.override.yml`,
  `k8s/data/nakama.yaml` (literal empty values, not omitted), `cd.yml` (written on both branches)
  and `.env.example`. Exactly one set is a startup **and** deploy error, never a fall back to
  plaintext.

  **Measured scope, because the flag's name is narrower than "Nakama has TLS":** it covers the
  socket listener `:7350` only — **including the `/ws` realtime socket**, TLS-only with plaintext
  refused (`400`) — and does **not** cover the console `:7351` or metrics `:9100`, which in compose
  publish on `0.0.0.0` and stay in the clear. Nakama itself logs
  `WARNING: enabling direct SSL termination is not recommended`; taken anyway because on a
  single-node box a proxy terminates on the same host it protects (ADR-23's argument).

- **`NAKAMA_URL` follows the TLS decision** rather than being configured independently, in compose
  and in CD. The C# game server is a **second consumer of this hop** — `NakamaClient.cs` POSTs
  `/v2/rpc/reward_kills?http_key=…` — so two sources of truth for one hop is exactly how it ends up
  speaking `http://` to an `https://` listener.

### Fixed

- **`stack.sh`: `NAKAMA_TLS_CERT`, `NAKAMA_TLS_KEY` and `NAKAMA_URL` added to `STACK_OVERRIDABLE`.**
  `.env.example` now writes all three names, so without this a derived or CD-generated `.env` would
  clobber an operator's command-line override — the documented silent no-op at `stack.sh:130`, in a
  setting where the failure is "the operator believes the hop is encrypted".

### Notes

- The compose and k8s Nakama entrypoints build the SSL flags with `set --` rather than a string. An
  **empty** `--socket.ssl_certificate` is not the same as an absent one (Nakama reads the empty path
  and exits), and an unquoted string would word-split a certificate path containing a space — the
  same distinction that made `cd.yml` trim these at the ends only. Both entrypoints were executed
  against a stub across five inputs, not read.
- Mounting certs from a `/tmp` WSL path makes Docker Desktop create an empty **directory** at the
  mount point (`is a directory` at startup); `docker cp` resolves `/mnt/e/...` against `E:\`. Use a
  named volume or a Windows path form. Recorded in `.env.example`.

### Fixed
- **CD trimmed the TLS certificate paths with a keyword normaliser.** `tr -d '[:space:]'`
  is right for `GAMESERVER_SEALED` — a keyword, where internal whitespace is meaningless —
  and wrong for a **path**, where it is data. It would have written `/mycerts/c.pem` for an
  environment that set `/my certs/c.pem`, handing the gateway a path nobody configured.

  It failed closed (the gateway exits 1 rather than starting plaintext), so this was
  legibility rather than security. Fixed anyway: **reusing a keyword normaliser on a path
  is a check that looks like it matches its consumer and does not**, which is the shape
  this file has been bitten by twice.

  Now trims the ends only, matching `strings.TrimSpace` in `LoadTLSConfig`. Verified by
  running both against Go's own `strings.TrimSpace` across six inputs — leading/trailing
  spaces, an internal space, an embedded newline, tabs, and empty — and requiring exact
  agreement on all of them.

  **The first attempt at this fix was worse than what it replaced.** A `sed`-based trim is
  line-oriented, so it left an embedded newline in place — and a value pasted into a GitHub
  Environment variable with a stray newline is the case that actually happens, not the edge
  case. Caught by running it rather than reading it. The shipped form uses parameter
  expansion.

### Documentation
- **Three notes recorded for the meta hop** (`ROADMAP-SECURITY.md`): the Nakama server key
  is a static shared secret in every client build and crosses that hop as HTTP Basic; any
  HTTP tap must suppress `Accept-Encoding` before reporting an absence, because the first
  capture missed a gzipped token; and an `SslStream`/IL2CPP measurement must assert that a
  **bad certificate is refused**, since degraded validation is indistinguishable from
  working validation when only the positive case is tested.

### Added

- **`GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY` pinned explicitly at every gateway deploy path**
  (ADR-23), all of them OFF: `docker-compose.yml` (gateway service), `k8s/app/40-gateway.yaml`
  (literal empty values, not omitted — an absent variable is indistinguishable from an
  unconsidered one, and this is a security setting), `.github/workflows/cd.yml` (written on
  both branches so "off" is a fact in the generated `.env` rather than an absence),
  `scripts/deploy-local.sh`, and `.env.example` with a worked `openssl` line.
- **CD refuses a half-configured pair.** Setting exactly one of the two fails the deploy, the
  same shape as the `GAMESERVER_SEALED` normalisation beside it and for the same reason: a
  silent fallback is how the two halves disagreed in the first place, and "TLS quietly disabled
  by a typo" is the wrong direction to fail in. The block was extracted and executed across
  eight inputs — both unset, both set, each half alone, whitespace-only, a trailing space on a
  real path, and the names absent from the environment entirely — rather than read.

### Fixed

- **`stack.sh`: `GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY` added to `STACK_OVERRIDABLE`.** Not a
  precaution — adding them to `.env.example` would otherwise have recreated the documented
  silent no-op at `stack.sh:130`: the file mentions the names, `set -a; . .env` assigns them,
  and the file's empty value would clobber an operator's `GATEWAY_TLS_CERT=... ./stack.sh up`,
  bringing the stack up plaintext with nothing saying so. Verified by running the
  save/source/restore block against a `.env` that mentions both names.

### Fixed
- **`GAMESERVER_SEALED=REQUIRE` produced a sealed server and a JSON verifier.** The game
  server parses the value with `.Trim().ToLowerInvariant()`; the CD generator compared the
  raw string with `= "require"`. Two parsers, one input, different rules — so `REQUIRE`,
  `Require` or `" require "` gave a server that **seals** and a smoke test configured for
  **JSON**, which is a red deploy on a perfectly healthy stack with nothing pointing at the
  capitalisation.

  The generator now normalises once and writes the **normalised** value, so both halves
  agree by construction. An unrecognised value **fails the deploy** rather than falling back
  to `off`: a silent fallback is how the two halves disagreed in the first place, and
  "encryption quietly disabled by a typo" is the wrong direction to fail in.

  **Found by executing the generator rather than reading it** — the block is shell embedded
  in a workflow, so nothing runs it until CD does. Executed across seven inputs:

  ```
  []            -> off      SMOKE_SEALED=0 SMOKE_ENCODING=json
  [off]         -> off      SMOKE_SEALED=0 SMOKE_ENCODING=json
  [require]     -> require  SMOKE_SEALED=1 SMOKE_ENCODING=proto
  [REQUIRE]     -> require  SMOKE_SEALED=1 SMOKE_ENCODING=proto   <- was 0/json
  [ require ]   -> require  SMOKE_SEALED=1 SMOKE_ENCODING=proto   <- was 0/json
  [Require]     -> require  SMOKE_SEALED=1 SMOKE_ENCODING=proto   <- was 0/json
  [preferred]   -> deploy refused
  ```

  Observed and deliberately not changed: `VERIFY_SEALED` on the k8s path is `!= "0"`, so
  `VERIFY_SEALED=false` would read as ON. Surprising, but it has a single parser, so it
  cannot produce the disagreement this entry is about.

### Fixed
- **`GAMESERVER_SEALED=require ./stack.sh …` was a silent no-op on any box with a
  CD-written `.env`.** `set -a; . "$ENV_FILE"` *assigns*, so every name the file mentions
  clobbers whatever the operator put on the command line. Once CD's generator started
  writing `GAMESERVER_SEALED` into `deploy/.env`, the file's `off` beat the caller's
  `require`, `make flow-up-sealed` brought up an **unsealed** stack, and nothing said so.

  Measured on this project's own deploy directory, where `.env:17` reads
  `GAMESERVER_SEALED=off`. With the fix the guard sees `require = require`; without it,
  `off = require`.

  `stack.sh` now preserves caller-set values for `GAMESERVER_SEALED`, `SMOKE_SEALED` and
  `SMOKE_ENCODING` across the sourcing. Only those: ports and secrets must keep coming from
  the file, because they describe the containers that are actually running — verified by
  checking that a caller's `GATEWAY_ADDR` is still correctly overridden by the file.

  **This is the second independent way that target can silently do nothing.** The first is
  the WSL/`WSLENV` boundary, which `stack.sh:93` has documented since before today. They are
  unrelated, so fixing one leaves the other, and both fail by quietly doing the ordinary
  thing.

### Documentation
- **Correction: the `WSLENV` note added to the Makefile was not a new finding.** It was
  already in `stack.sh` — *"WSL only forwards environment variables to a Windows process
  when they are listed in `$WSLENV`"* — in a file read several times that day. The Makefile
  placement is still worth having, because a reader of `flow-up-sealed` would not find a
  note filed under compose project naming, but it was presented as a discovery and was not.

### Documentation
- **`make flow-up-sealed` silently does nothing on WSL with Docker Desktop**, and the
  Makefile now says so at the target. The WSL `docker` is `exec docker.exe "$@"`, and the
  WSL→Windows boundary drops every variable not named in `WSLENV`, so compose interpolates
  the `off` default and reports success. The compose files are correct; the boundary is
  what fails. `WSLENV=GAMESERVER_SEALED make flow-up-sealed` works.

  Recorded with how it was found, because the finding nearly went the other way: the first
  measurement looked like a broken pin, and only a control — a throwaway compose file with
  `${PROBE_VAR:-fallback}` — showed the channel was dropping variables rather than the
  variable being wrong. Prove the channel before concluding anything about the value.

### Fixed
- **The `docker-compose.yml` note still said a sealed stack could not be verified.** It
  can, as of the smoke test's `-encoding` flag, and `stack.sh check` derives both halves.
  Replaced with `send-budget`'s wording from #300, adapted to the derivation that shipped.

### Added

- **`GAMESERVER_SEALED` now drives the deploy verifier too**, so setting it on an
  environment is a working switch instead of a red deploy. It stays the single input; the
  two variables the smoke test needs are derived from it in the two places that reach the
  two invocation sites:
  - **`cd.yml`'s `deploy/.env` generator** writes `SMOKE_SEALED` **and** `SMOKE_ENCODING`
    together, on **both** branches. `SMOKE_ENCODING=json` is already the default and changes
    nothing today; writing it anyway makes the pairing visible at the line, so a future
    reader editing one sees the other beside it.
  - **`checks_flow.sh`** gains `VERIFY_SEALED`, because the k8s path does **not** source
    `deploy/.env` — that file describes the compose stack, which k8s mode did not deploy.
    This was the caveat raised when a single source of truth was first proposed, and it is
    now closed rather than carried.
  - **Both are needed, never one.** A sealed run is necessarily a protobuf run: the JSON
    codec has no sealed frame, so a `require` server refuses a JSON client at the join with
    `encoding_cannot_seal`. Deriving `SMOKE_SEALED` alone reproduces that failure exactly.
- **`flow.smoke` now names the hop mode in its pass, warn and fail lines.** A green line
  that does not say whether it verified a sealed or a plaintext hop cannot tell you what was
  covered — the same reason `db_mode` is already reported there.

### Changed

- **Replaced the comment at the `GAMESERVER_SEALED` line that said `SMOKE_SEALED` must NOT
  be derived.** It was true when the smoke test could not seal in any configuration, and it
  sat exactly where someone would look before adding these lines — a stale warning in the
  one position where it would stop the correct change. Its replacement states the live
  constraint instead: the two variables move together, and turning sealing on for an
  environment is still a separate, deliberate act carrying a client rollout with it.

> **This turns nothing on.** Every deploy path still pins `GAMESERVER_SEALED=off` and both
> verify targets still default `VERIFY_SEALED=0`.

### Documentation

- **`docs/CICD.md` § 6b: "no checks reported" has four causes, not one.** The 2026-08-06
  entry fixed one of them (`ci.yml` not listing `develop` under `pull_request`) and the
  symptom outlived the fix. All four were hit on 2026-09-10, three of them on a single PR,
  and **two of them while fixing another one of them**:
  1. the PR is `CONFLICTING`, so GitHub cannot compute a merge commit and runs nothing;
  2. the base is a feature branch (a stacked PR), matching no `pull_request: branches:` entry;
  3. the base was changed *after* opening — retargeting fires `pull_request: edited`, which
     is not in the default activity types, so **fixing cause 2 does not start CI**;
  4. a `paths:` filter excluded the PR — the original bug's shape.
  Each reads as "nothing is wrong". The section also warns that `CONFLICTING` is a
  **`mergeable`** value and not a `mergeStateStatus` one — `MergeStateStatus` has no such
  value, so checking the wrong field never matches and the reader concludes cause 1 does not
  apply. A conflicted PR reads `mergeStateStatus: DIRTY`; `BLOCKED` is what a *healthy* PR
  shows while checks are pending. The first draft of this very section named the wrong
  field, which is the failure the section is about. The section carries a diagnostic table, the two rules
  that follow from it (never read an empty check list as green; verify the fix *started a
  run* rather than that the cause is gone), and the `gh workflow run --ref` recovery.
- Also recorded there: `gh pr edit` is a silent no-op on this repo (deprecated GraphQL
  `projectCards` field), so a base change needs the REST API.

### Changed
- **`stack.sh check` now derives `SMOKE_SEALED` *and* `SMOKE_ENCODING` together** when the
  stack is sealed, and `make flow-check-sealed` is back. The guard that refused to check a
  sealed stack has been removed rather than worked around: the smoke test gained an
  `-encoding` flag, so the reason it could not is gone.

  The two are derived together because they are one decision — **a sealed run must be a
  protobuf run**, and deriving only `SMOKE_SEALED` reproduces the original
  `encoding_cannot_seal` failure exactly. The one combination that still cannot work
  (`SMOKE_SEALED=1` with a non-protobuf encoding) is refused up front; `SMOKE_SEALED=0`
  still wins, so the refusal can be asserted deliberately.

- **`cd.yml`'s reason for not deriving `SMOKE_SEALED` is corrected in place.** It said the
  smoketest speaks JSON and the check therefore cannot pass. It can now. What remains is
  that both variables must be derived together, and that belongs with whoever first sets an
  environment to `require` — so the comment says that instead of a fact that stopped being
  true.

### Changed

- **Every deploy path pins `GAMESERVER_SEALED=off`, not just compose.** The game server
  binary now defaults to `require`, so a config site that says nothing takes encryption by
  default — and **no deploy path can survive that yet**, because `verify.sh` layer 4 and
  `post-deploy-smoke` both run the JSON smoketest against what was just deployed and a JSON
  client can never seal. Pinning one file would have been worse than pinning none: it reads
  as covered.
  - `backend/deploy/docker-compose.override.yml` — the second map server. Unpinned it would
    have produced the worst version of the mistake: `map_01` unsealed and `map_02` sealed on
    the same stack, so a client transferring between maps works on one and is refused on the
    other.
  - `backend/deploy/agones/fleet-map-dotnet-dev.yaml` and
    `backend/deploy/k8s/app/50-fleet-map.yaml` — **the k8s path, which is what dev actually
    runs** (`DEPLOY_MODE=k8s` in the live `deploy/.env`). Agones-allocated game servers do
    not read the compose file at all, so the compose pin covered none of dev.
  - `scripts/deploy-local.sh` — host mode, exported so the spawned server inherits it.
  - `.github/workflows/cd.yml` — writes `GAMESERVER_SEALED=${GAMESERVER_SEALED:-off}` into
    the generated `deploy/.env`, so an environment has **one reviewable place to opt in**,
    the same shape and reason as `ALLOCATOR=${ALLOCATOR:-none}`. `SMOKE_SEALED` is
    deliberately **not** derived alongside it, with the reason at the line: no value of it
    makes verification pass against a sealed server, so deriving one converts a check that
    cannot pass into a check that always fails. Setting `GAMESERVER_SEALED=require` on an
    environment today therefore produces a red deploy — correctly, and by design.

- **`docker-compose.yml` pins `GAMESERVER_SEALED=off` explicitly**, now that a stock game
  server defaults to `require`. Pinned deliberately, with the reason at the line, so the
  next reader knows it is a decision and not an oversight: six Unity sample scenes
  (`DOTSNetworkBridge`, three `E2ECertification` scenes, `ReconnectPolicyDemo`, `WorldView`)
  construct `NetworkSettings` and dial a live backend without setting
  `RequireSealedSession`, and those scenes are the netcode package's acceptance path rather
  than demos. Inheriting the default would break all six, and the fix lives in the client
  repo on a package release cadence. The pin comes out when the samples set the flag.

### Added

- **`make flow-up-sealed`**, so the sealed path is exercisable locally on purpose rather
  than only in CI. `GAMESERVER_SEALED=require ./stack.sh up` is the same thing without make.
- **`stack.sh check` refuses up front when asked to check a sealed stack**, and warns when
  the stack is sealed and it is about to be refused. **The smoke test cannot check a sealed
  stack and no environment variable fixes that**: it speaks JSON, hand-rolled over
  `encoding/json` with no encoding switch, and a JSON client can never carry a sealed
  frame — so a `require` server refuses it at the join with `encoding_cannot_seal`, before
  any sealing code runs. Its JSON-ness is load-bearing rather than incidental: it makes the
  smoke test an *independent* second implementation of the wire.
  - An earlier draft of this change derived `SMOKE_SEALED=1` from
    `GAMESERVER_SEALED=require` so the two halves could not drift. That would have turned a
    check that cannot pass into a check that runs and always fails. It was measured failing
    on a live stack before it shipped, which is the only reason it is not in this entry as
    a feature.
  - There is deliberately **no `flow-check-sealed`**. To drive a sealed stack, use the load
    generator, which speaks protobuf: `loadtest -sealed -encoding proto`.

### Fixed
- **`stack.sh up` rebuilds `modules/nakama.so` when it is older than any `nakama/` or `shared/`
  Go source (or the plugin Dockerfile), not only when the file is missing.** The old
  "present — skipping plugin build" rule let a mainline checkout run an 11-day-old plugin
  through every `up` while a fresh worktree beside it — where the file did not exist yet — got a
  current one; on 2026-09-07 the live economy probe read the *old* RPC behaviour on a develop
  that had just merged the fix. Nakama is stopped before the rebuild because a running
  container holds the file open on Windows-backed mounts. `--no-build` still skips everything.

### Changed
- **`docker-compose.yml` nakama service sets `LEADERBOARD_MIGRATE=recreate` (dev only).**
  The nakama plugin now creates `kills_alltime` authoritative and refuses to load when an
  existing board is not (`backend/nakama` Unreleased, audit F02). Every existing local
  stack holds the old non-authoritative board, so without this the next `stack.sh up`
  would fail closed for every developer. The variable makes the plugin delete and
  recreate the board on start-up, discarding its records — acceptable for a local stack.
  It is passed as a plain container env var because the plugin falls back from
  `--runtime.env` to the process env, same as `JWT_SECRET` here. `k8s/data/nakama.yaml`
  and `k8s/README.md` carry the opposite instruction: staging/prod must use RUNBOOK
  path A (SQL flip of the `leaderboard.authoritative` row + restart) and must not set
  `recreate`.

## [0.9.0] - 2026-09-05

### Added
- **ADR-15 prerequisite 2: ConfigMap init-gamestate manifests.**
  `k8s/data/configmap-init-gamestate.yaml` documents the ConfigMap shape that
  `apply.sh` generates from `db/init-gamestate.sql`. `k8s/data/job-init-gamestate.yaml`
  is a one-shot Job for applying the schema to an existing postgres-game instance
  that missed the first-boot initdb (adopted PVC, bare-metal restore). The Job
  uses the same `postgres:16.4-alpine` image as the StatefulSet, waits for
  postgres-game readiness, and runs `psql -v ON_ERROR_STOP=1`. The SQL is
  idempotent (`CREATE TABLE IF NOT EXISTS`), so running it against an already-
  initialised database is safe.

- **ADR-15 prerequisite 3: Nakama plugin Dockerfile.**
  `docker/Dockerfile.nakama` — multi-stage build (pluginbuilder -> export ->
  runtime) that bakes the Go plugin into the Nakama server image. Mirrors the
  existing `nakama-plugin.Dockerfile` at the deploy root but follows the
  `docker/Dockerfile.*` naming convention used by gateway and gameserver-dotnet.
  Build context is `backend/`. The plugin and server are ABI-locked and must be
  versioned as one artifact.

- **ADR-15 prerequisite 5: Container registry support.**
  `k8s/registry/push.sh` — tags and pushes all three project images (gateway,
  gameserver-dotnet, nakama) to a configurable registry (`REGISTRY` and `TAG`
  env vars, `--dry-run` flag). `k8s/registry/README.md` documents the full
  workflow: push, create `imagePullSecret`, override image tags at deploy time.
  All workload manifests (gateway, nakama, fleet) now carry `imagePullSecrets:
  [{name: registry-creds}]` — silently ignored when the Secret does not exist
  (k3d import path), used for authenticated pulls when it does.

### Fixed
- **Redis now has a `maxmemory`, so `noeviction` refuses writes instead of ending
  in an OOM kill** ([#202](https://github.com/Cuvara/rpg-mmo-server/issues/202)).
  `maxmemory-policy noeviction` was set explicitly and for good reasons (ADR-4:
  this instance is the system of record for `servers:*`, and evicting a registry
  hash drops a live game server out of matchmaking silently). But no `maxmemory`
  was ever configured — the policy had nothing to enforce — while the pod carries
  `limits.memory: 256Mi`. So the only ceiling in play was the cgroup's, enforced
  by the kernel, and the kernel's enforcement is not a refused write: it is
  `SIGKILL` on the whole process, losing sessions, the registry and the event
  stream in one stroke. The strict policy bought nothing and the failure mode was
  strictly worse than the one it was chosen to avoid.

  **`maxmemory 128mb`** in `k8s/data/redis.conf`, mirrored as `--maxmemory 128mb`
  in `docker-compose.yml` so dev and cluster do not drift. At the ceiling Redis
  stays alive, keeps serving reads, and answers writes with `OOM command not
  allowed when used memory > 'maxmemory'` — loud, survivable, and the registry
  keeps working.

  **Why half the limit and not 200Mi.** `maxmemory` governs the dataset
  (`used_memory`); the cgroup limit governs RSS, and the gap must absorb
  everything in between: `128Mi x 1.3` for jemalloc fragmentation at steady state
  is ~166Mi, plus ~10Mi of process baseline and client/replication buffers is
  ~176Mi, plus roughly 38Mi of copy-on-write during a `BGSAVE` or AOF-rewrite fork
  is ~214Mi — leaving ~42Mi, about 16%, of headroom under 256Mi. The fork term is
  the one that forces the ratio: `appendonly yes` and `save 60 1000` mean Redis
  forks, and a fork's COW cost is not bounded by anything in the config file. 50%
  is the standard figure for a Redis with persistence enabled; the arithmetic
  above is why it is standard, and it is written into `redis.conf` so the next
  person to touch the number sees the reasoning rather than a round figure.

  **The two numbers are a pair.** Raising `limits.memory` alone buys nothing —
  Redis still stops at 128mb. Raising `maxmemory` alone re-arms the kill by
  eating the fork headroom. Both move together at the same ratio, and the config
  comments say so in both files.

  **When the OOM error appears, it is a capacity signal, not a bug**, and not
  something to silence by raising the number. The runbook wording added to
  `k8s/data/README.md` and `docs/DISASTER-RECOVERY.md` says to read `INFO memory`
  (`used_memory`, `mem_fragmentation_ratio`) and `XLEN events:game` first — the
  stream is bounded at ~7MiB by the `MAXLEN ~ 30_000` added in the same change
  (`backend/shared/CHANGELOG.md`), so it is what you rule out, not what you blame;
  growth in sessions or the registry is the realistic cause.

  `verify.sh`'s `check_redis_noeviction` was extended rather than duplicated: it
  now fails when `CONFIG GET maxmemory` returns `0`. A policy check that passes
  on an unlimited instance was verifying the less important half of the pair, and
  this regression is invisible from `kubectl get` — which is how it survived this
  long.

### Changed
- **`NAKAMA_SERVER_KEY` rotated on both k8s clusters**, from `defaultkey` to 32 random hex
  characters, a different value per cluster.

  This is the one secret that is a **client-facing contract**, so it needed its consumers lined up
  first. All but one already were — everything reads it from an env var or flag with `defaultkey`
  merely as a default. The exception was `verify/targets/k8s-*.env`, fixed in a separate change
  landed **before** this one so the file and the cluster never disagreed.

  Verified in every direction on both clusters, with a baseline taken first so a later pass means
  something: before, `defaultkey` authenticated **200** and a wrong key **401**; after, `defaultkey`
  is **401**, each cluster's own key **200**, and each cluster's key against the other **401**.
  Both CD runs were then re-run and returned `VERIFY=PASS` with 0 FAIL — the targets followed the
  cluster without being edited, which is what the earlier change was for.

  Running a client by hand now needs `--nakama-key`. Omitting it does not fail at launch: it
  authenticates 401 and presents as a client that never reaches `IN WORLD`.

- **`NAKAMA_CONSOLE_PASSWORD` rotated on both k8s clusters**, from the published placeholder
  `password` to 48 random hex characters, a different value per cluster. Documented in
  `k8s/data/README.md` §Secrets, including how to read it back — the cluster is the only copy.

  Only `nakama.yaml` consumes it, so the rotation needed nothing but a Nakama restart. Verified
  in both directions on both clusters rather than assumed: the old password now returns **401**,
  the new one **200** with a token, and dev's password returns **401** against staging. A baseline
  login was run *before* the change, so a passing test afterwards means the check can actually
  tell the two states apart.

  `NAKAMA_SERVER_KEY` remains `defaultkey`, deliberately: it is a client-facing contract,
  hardcoded in `verify/targets/*.env` and defaulted in the Unity client, so moving it is a
  coordinated change across both repositories.

- **`data/README.md` §Secrets rewritten to match what the manifests now do.** It still described
  `secrets.example.yaml` as applied "so a laptop bring-up needs no secret-management story" —
  true until that file stopped being a kustomize resource, and the paragraph was left behind by
  that change. It now states the contract the data tier actually has (create the Secrets before
  the first deploy, `dev-up.sh` fails with a named list otherwise), gives the one extra command a
  laptop bring-up needs, and records that **dev's JWT and join-token secrets were rotated off the
  published placeholders on 2026-08-20**.

  The rotation is operational, not code: `nakama`'s `JWT_SECRET` and `rpg-app-secrets`'
  `jwt-secret` were set to the same fresh 32-byte value, `join-token-secret` to a different one,
  and the three consumers restarted together — `nakama`, `gateway`, and a fleet drain, because a
  GameServer reads the secret once at start and a rolling restart would leave it on the old value.
  `NAKAMA_SERVER_KEY` was deliberately **not** rotated: it is a client-facing contract, hardcoded
  in the verify targets and defaulted in the Unity client, so moving it is a coordinated change
  rather than a server-side one.

- **Staging moves from docker compose to k3s/Agones, in its own cluster `k3d-rpg-stg`.**

  A second environment on this path needs a second **cluster**, not a second namespace:
  `dev-up.sh` and the manifests under `k8s/{data,app}` hardcode `rpg-k8s-data` and
  `rpg-k8s-realtime`. Pointing staging at dev's cluster would have made the two environments
  one deployment — whichever CD run finished last would win, and **both would report
  success**. Separate clusters keep every manifest shared and unmodified.

  What differs is the HOST side only, because two k3d clusters cannot publish the same host
  port. The manifests' hostPorts stay 7000/7001 in both:

  | | context | gateway | nakama | agones | verify target |
  |---|---|---|---|---|---|
  | dev | `k3d-rpg-dev` | host 7000 | host 7001 | 7010–7100 | `k8s-dev` |
  | staging | `k3d-rpg-stg` | host 7200 → node 7000 | host 7201 → node 7001 | 7210–7300 | `k8s-stg` |

  The infrastructure ports may be offset — clients dial them from explicit configuration.
  **The Agones range may not**, and is published 1:1 in both: the gameserver registers
  `<advertise-host>:<agones-port>` and the client dials that verbatim, so an offset there
  hands out an address that does not exist.

- **`dev-up.sh`: three more dev-specific literals became variables**, all found by reading the
  script against a second cluster rather than by a failing run.

  - The **k3d node images are imported into** was `k3d-rpg-dev-server-0`, spelled out. On a
    second cluster that is not a failed import, it is an import into the *wrong cluster*:
    staging's images would land on dev's node, the presence check immediately below would find
    them there and report success, and staging's pods would then sit in `ImagePullBackOff` for
    a reason nothing in the log mentions. Dev's node would also quietly accumulate another
    environment's images. Now derived from the context — k3d names the server node
    `<context>-server-0`.
  - **`COMPOSE_DEV_CONTAINERS`** already existed but defaulted to dev's container names. A
    staging run left with the default stops nothing — dev's are already down — and leaves
    *staging's* compose stack running beside the cluster that just replaced it. Two stacks
    serving one environment is the exact state this move exists to end, and the loop only stops
    names that are actually running, so the wrong value fails silently.
  - **`COMPOSE_REDIS_CONTAINER`**, for the step that clears registry entries the compose
    gateway left behind, was `rpg-redis` in four places.

- **`dev-up.sh`: the published gateway/Nakama ports and the postgres-game forward are now
  variables** (`PUBLISHED_GATEWAY_PORT`, `PUBLISHED_NAKAMA_PORT`, `PG_GAME_LOCAL_PORT`),
  defaulting to dev's values so dev is unchanged.

  Not cosmetic. The script's own comment already warns that a bare TCP connect proves nothing
  here, because k3d's serverlb accepts on every mapped port — which is why Nakama's
  `/healthcheck` is what gets asserted. With the port hardcoded, a staging run would have
  curled **dev's** Nakama, received a healthy answer, and passed while saying nothing about
  the cluster it had just deployed. Same trap, one level up.

### Fixed
- **The Nakama image reported Heroic Labs' commit as its own.** `nakama-plugin.Dockerfile`'s
  runtime stage was `FROM heroiclabs/nakama:${NAKAMA_VERSION}` plus a single `COPY` of the plugin,
  so **every** OCI label came from the base image — including
  `org.opencontainers.image.revision`, which read `d4d92f93…`. That is a real commit, in
  *heroiclabs/nakama* ("Prepare 3.40.0 release. (#2527)"), and it said nothing whatsoever about the
  plugin baked in on the line above.

  Worse than an unstamped image. An unstamped one reports `unknown` and any check skips it; this
  reported a plausible 40-character sha that resolves nowhere in this repository — which reads as
  "built from a branch since deleted" and sends you hunting a commit that never existed here. It
  did exactly that earlier the same day.

  The runtime stage now carries the same provenance block `docker/Dockerfile.gateway` already had,
  and `make image` passes `GIT_REVISION` (defaulting to `git rev-parse HEAD`). Rebuilt and
  redeployed to both clusters: the image now stamps `768ca78b`, the provenance check reports
  *"carries the same nakama/shared trees as this commit"* instead of the warning, and `crictl
  inspecti` on each node shows the running pod's `imageID` is the image carrying that label.

- **`verify/targets/k8s-*.env` hardcoded `VERIFY_NAKAMA_SERVER_KEY="defaultkey"`.** It now reads
  the value from the cluster's `nakama` Secret, the same way `VERIFY_GATEWAY_IMAGE` already reads
  the running image.

  A literal is fine only while nothing rotates it. The moment the Secret moves, the target keeps
  asserting the old value and every check that authenticates fails — naming Nakama, not this line.
  Landed **before** the rotation it enables, so there is no window in which the two disagree:
  with `defaultkey` still in the cluster, reading it yields `defaultkey` and the change is a no-op.

- **`dev-up.sh` never imported the Nakama image, so a cluster it built could not start Nakama.**

  It imported `gateway` and `gameserver-dotnet` and stopped there. `rpg-mmo/nakama:<version>` is
  upstream Nakama with this repo's Go plugin baked in, built out-of-band by
  `make -C backend/deploy image`, and k3d does not share the host's docker image store — so the
  pod had nothing to pull. On dev this was invisible: the image had been imported by hand once and
  stayed in the node. Building the staging cluster is what exposed it, as `Init:ErrImagePull` on a
  pod whose image the deploy had never mentioned.

  It is imported in its own block, **not** added to the existing loop. That loop refuses any image
  whose stamped revision is not the commit being deployed, which is right for the two images CD
  builds and wrong for this one: its tag is a Nakama version and its revision is whenever the
  plugin was last built. In the loop it would have refused every deploy.

  The tag is read from `data/nakama.yaml` rather than written out again, so it cannot drift from
  the tag the pods actually request — that drift is the same fault as not importing it, and just
  as quiet.

- **The Nakama image's provenance is now reported.** It cannot be rebuilt from here and a deploy
  that refused because the plugin is a few commits old would help nobody, so this warns, never
  fails. Three outcomes, each named: the plugin's `backend/nakama` / `backend/shared` trees match
  this commit; they differ (with the rebuild command); or the stamped revision is not a commit in
  this repository at all.

  **Correction, same day.** The third case was hit immediately and the guess printed with it —
  "squashed away, or built on a branch since deleted" — was **wrong**. The image had never stamped
  a revision: `nakama-plugin.Dockerfile`'s runtime stage was `FROM heroiclabs/nakama` plus one
  `COPY`, so **every** label was inherited, and the revision reported was Heroic Labs' own release
  commit `d4d92f93` ("Prepare 3.40.0 release. (#2527)") — verified against their repository. It
  described the base image and said nothing about the plugin baked in on the line above. Fixed at
  the source rather than in the message; the message now names this cause.

  `git rev-parse <sha>:<path>` is unusable for this and the code says so: on an unknown sha it
  exits 128 **and prints its own argument to stdout**, so the usual
  `$(git rev-parse … || echo missing)` captures the argument and compares a sha against a sha —
  reporting drift when the truth is "that commit is not here". `git cat-file -e` is asked first.

- **The Agones banner printed a hardcoded `MIN_PORT=7010`** while the logic used
  `$AGONES_MIN_PORT`. On staging it announced 7010 and correctly left 7210 in place: the log said
  one thing and the cluster held another.

- **`apply -k data/` applied `secrets.example.yaml` as real configuration, overwriting whatever
  secrets the namespace already held — on every deploy.**

  It was listed as a kustomize resource with a note to "replace it for anything that is not a
  laptop". The note describes the intent; what the manifest *does* is make kustomize the owner of
  those Secret objects, so an operator-created value is silently reset on the next apply.

  Two consequences, both invisible in the deploy log, which says `applied`:

  - **dev has been running on the literal placeholder `dev-secret-change-me`** since the cluster
    was built. Nothing failed, because the app tier's `rpg-app-secrets` had been filled with the
    same placeholder and the two halves agreed.
  - **staging's first k8s deploy failed verification** with `local jwt verify: invalid signature`
    (`data.nakama_plugin` and `flow.smoke`). Its `rpg-app-secrets` held a generated value — that
    one is applied out-of-band and is never overwritten — while this reset Nakama's to the
    placeholder. 18 of 24 checks passed; the stack was up and healthy and would have rejected
    every client login.

  The app tier already had this right: `30-secret-template.yaml` is not applied, and `dev-up.sh`
  refuses to continue if `rpg-app-secrets` is absent. The data tier now follows the same contract:
  the example is no longer a resource, `dev-up.sh` applies `data/namespace.yaml` first so there is
  somewhere to put the secrets, then **fails with a named list if any of `postgres-meta`,
  `postgres-game`, `nakama` is missing**.

  It also now **asserts `nakama`'s `JWT_SECRET` equals `rpg-app-secrets`' `jwt-secret`**. The two
  are applied from different places, so nothing else compares them, and a mismatch produces a
  deployment that passes every liveness probe and fails every login.

- **The `containers`-mode guard blocked every environment on a box where *any* k8s stack was
  running, while its error message said it was blocking on *this* environment's.**

  It defaulted `KUBE_CONTEXT` to `k3d-rpg-dev` regardless of environment, so it asked "is a
  k8s stack serving here?" not "is one serving this environment?". Measured 2026-08-20:
  staging's CD (run 32321855215) failed at this step because **dev's** gateway was up.
  Staging had no k8s stack at all.

  The consequence was worse than a failed deploy. The step that writes `.env` runs earlier and
  had already rewritten it to a new image tag, while `Build & push container images` is skipped
  on that path — so the tag the config advertised **was never built**, and staging kept serving
  a stack 51 commits old with nothing to indicate it. Production was blocked by the same false
  positive and it had gone unnoticed only because nobody had deployed it.

  The check now runs only when the environment explicitly sets `KUBE_CONTEXT`. An environment
  that names no cluster has no k8s deployment to collide with.

- **CD ran `verify.sh --target k8s-dev` unconditionally in k8s mode.** The target file carries
  the kube context *and* the published ports, so a staging deploy would have verified dev's
  cluster and passed. Now `vars.K8S_VERIFY_TARGET`, defaulting to `k8s-dev`.

### Added
- **`cleanup-branches.yml`: delete remote branches whose content is already on `develop`, weekly.**
  Ported from the client repo and **corrected on the way**: that version tests with
  `git branch -r --merged`, which is wrong on a squash-merge repo — a squash creates a new sha with
  no parent link to the branch, so `--merged`, `git cherry` and subject matching report a fully
  merged branch as unmerged. Not occasionally: for essentially every branch. Measured 2026-08-19,
  this repo had 50 local / 30 remote branches and 32 stale worktrees (3.3 GB) needing a manual
  sweep, while the client's weekly run had been green and had never deleted anything.
  This version tests **content**: merge `develop` with the branch in-memory
  (`git merge-tree --write-tree`) and delete only if the resulting tree is identical to `develop`'s.
  A conflicting merge is not evidence either way — a squashed branch whose CHANGELOG entry was
  reworded conflicts while being fully merged — so those are reported under "NEEDS A HUMAN" and
  never deleted. Branches with an open PR, anything newer than the age cutoff (default 7 days),
  and `develop`/`main`/`master`/`staging`/`release-*` are all skipped. `workflow_dispatch` takes a
  `dry-run` input that defaults to true; the scheduled run passes no inputs and is therefore live.
- **`backend/docs/CLIENT-SERVER-FLOW.drawio` — the client/server flow as it actually runs on k3d +
  Agones.** Two pages: the runtime topology (client, serverlb published range, the two realtime
  workloads, the data tier, agones-system) and the join sequence, which spells out all four
  `FindServer` outcomes and which of them allocate — the part readers most often get wrong, because
  the common path allocates nothing at all: a Ready pod self-registers at startup and the gateway
  resolves it straight from the registry. Drawn against the live cluster and CD run 32212621900
  (`develop` @ c3a381e, `VERIFY=PASS`), and the observed state is stamped on the diagram so a later
  reader can tell what it was true of. `CORE_FLOW.md` — partly stale since the Go game server was
  deleted — now points at it, and says the diagram wins where the two disagree.
- **`ci.yml` now gates `backend/deploy/k8s/verify/probe` at PR time (`test-verify-probe`).** The
  probe was in no CI workflow and never had been. Shipping it in the deployment bundle made
  `build-verify-probe` in `cd.yml` the first place a non-compiling probe could surface — during a
  deploy, on a change that had already been merged. The job runs `go vet` and `go build`, with
  `run_tests: false` because the module has no test files: `go test ./...` would report a green
  `[no test files]`, the same "passed while asserting nothing" signal `test-integration` carries a
  comment to stamp out. The probe links against `backend/shared` via a `replace` directive, so a
  wire-format change can break it here and nowhere else in CI.

### Fixed
- **`ci-dotnet.yml` `Publish AOT` hung on `apt-get` and failed PRs for reasons unrelated to the
  code under test.** The `Install AOT prerequisites` step ran an unconditional
  `sudo apt-get update && sudo apt-get install -y clang zlib1g-dev` on every run. **Neither package
  needed installing:** the `ubuntu-24.04` runner image ships Clang 16/17/18 with an unversioned
  `clang` alternative (`images/ubuntu/scripts/build/install-clang.sh` in `actions/runner-images`
  calls `update-alternatives` for `clang`), and successful job logs read
  `zlib1g-dev is already the newest version (1:1.3.dfsg-3.1ubuntu2.1)` /
  `0 upgraded, 1 newly installed` — the one "new" package being the 20.5 kB `clang` metapackage.
  What the step did buy was a full index refresh against the Ubuntu mirrors on every run: it
  failed or hung four times on 2026-08-19, and in cancelled job 96015524448 `apt-get update` sat
  on `https://archive.ubuntu.com` from 09:06:37 to the 09:31 cancellation after the
  `azure.archive.ubuntu.com` mirror returned `Ign:` for every index. Even the *successful* runs
  paid 17-37 s of mirror latency (`Fetched 11.4 MB in 17s`, then `Fetched 5846 B in 37s (156 B/s)`)
  in a job that otherwise completes in 2-5 minutes. False failures on at least PRs #169, #171, #172.
  The step is now `Verify AOT prerequisites`: it probes with `command -v clang` and
  `dpkg-query -s zlib1g-dev` / `/usr/include/zlib.h`, does **no network I/O** when both are present
  (the expected path), falls back to `apt-get` for only the missing package — 3 attempts with
  backoff — and exits 1 with an explicit `::error::` if a prerequisite is still absent, so a runner
  image that ever drops Clang fails here with a clear message instead of as an obscure link error
  inside `dotnet publish`. It also carries `timeout-minutes: 5`, so a mirror hang costs five
  minutes instead of the job's whole `timeout-minutes: 25` budget. **Every step after it is
  unchanged** — per ADR-11 decision 4 the smoke-run must remain a real join, not a start-and-ping,
  because an un-hinted Arch component publishes cleanly and only throws `NotSupportedException` on
  the first player spawn. Documented in `backend/deploy/docs/CICD.md` § 6.
- **The k8s post-deploy verification needed a Go toolchain the deploy runner does not have, and two
  checks died on `go: command not found`.** `verify.sh` built `probe/` on demand and
  `lib/checks_flow.sh` built `backend/smoketest` on demand; both run in the `deploy` job, which runs on
  the self-hosted runner and — unlike the `_go-module.yml` test jobs — never installs Go. CD run
  32207995779 (develop @ 864f319) therefore reported `data.nakama_plugin` FAIL ("probe build failed"),
  `flow.smoke` FAIL ("go: command not found") and `flow.stack_identity` SKIP, which the suite is
  explicit is not a pass. Both binaries are now built on `ubuntu-latest` from the same commit and
  travel in the deployment bundle: `build-smoketest` already produced `bin/smoketest`, and a new
  `build-verify-probe` job produces `bin/verify-probe`. The verification step exports
  `VERIFY_SMOKETEST_BIN` / `VERIFY_PROBE_BIN` at them and fails the step outright if the bundle is
  missing either, so a pipeline defect cannot be reported as a broken deployment. `actions/setup-go`
  on the deploy job was rejected deliberately: applying prebuilt artifacts to a cluster should not
  require a compiler, and a toolchain installed there would build binaries no CI job had gated.
- **`cluster.restarts` was a time bomb: one host reboot failed every future deploy.** `restartCount`
  is cumulative for the life of a pod and is never reset, and on k3d a restart of the WSL2 host or of
  Docker terminates every container in the cluster with exit 255. Measured 2026-08-19: nine containers
  across `rpg-k8s-data` and `agones-system` all died at `02:18:24Z` and came back at `02:18:44Z`, and a
  bare "restartCount == 0 for every container" assertion would have failed from then until somebody
  deleted every pod — a check describing the box's uptime rather than the deployment. The check is now
  scoped by time: a restart inside `VERIFY_RESTART_WINDOW` seconds (default 1800, set explicitly in
  `targets/k8s-dev.env`) FAILS, as does any container that is not `Running` right now — so an active
  crash loop still fails at any age — and older restarts are a WARN that names every container and
  states out loud that outside the window the check proves nothing. The scope narrowing is printed in
  the verdict rather than hidden in the registration.
- **A containers-mode deploy could start a second stack beside the live k8s one, and nothing stopped it.**
  The per-step `deploy_mode != 'k8s'` conditions protect k8s mode from the compose steps, but nothing
  protected the cluster from `DEPLOY_MODE` being set back to `containers`. Measured 2026-08-18: a deploy
  in that state ran against a cluster already serving dev and left two gateways, two Redis instances and
  two registries up for an hour, with clients split by which port they dialled. CD now refuses a
  containers-mode deploy while `rpg-k8s-realtime`'s gateway has a ready replica, and names
  `rollback-to-compose.sh` as the supported way down. Verified both ways against the live cluster: it
  exits 1 while k8s is serving, and stands down when the namespace is absent.
- **CD-built images carried no provenance, so `dev-up.sh`'s revision check was inert on everything CD
  produced.** The build step did not pass `--build-arg GIT_REVISION`, so the label defaulted to
  `unknown` and the guard that refuses to pin an image stamped with a different commit silently skipped.
  Both images are now stamped with the deploying commit.

### Changed
- **Verification failures now name their subject.** `cluster.restarts` printed only "container(s) have
  restarted"; it now lists, one per line, `ns/pod:container`, the restart count, the previous exit code
  and reason, how long ago it died and whether the container is running now. When every recent restart
  shares one timestamp across more than one namespace it additionally says the cause is the node or the
  container runtime, not a workload — diagnosis, not an exemption, and it still fails. `verify.sh` no
  longer swallows the probe build error into `/dev/null`, and a `VERIFY_PROBE_BIN` /
  `VERIFY_SMOKETEST_BIN` that is set but not executable is now a named configuration failure instead of
  a silent fall-through to a source build.
- **`VERIFY_SMOKETEST_BIN` no longer defaults to a hardcoded scratch path** in `targets/k8s-dev.env`
  and `targets/dev-agones.env` (`/tmp/claude-1000/...`, correct on exactly one machine). Empty is the
  default and means "build from source"; CI supplies the bundle path.
- **`GAMESERVER_CAPACITY` is now set explicitly in both map fleets — 100 is a decision
  instead of a default (#145).** `deploy/k8s/app/50-fleet-map.yaml` and
  `deploy/agones/fleet-map-dotnet-dev.yaml` both left it unset, so `Program.cs` fell back to
  a compiled-in 100. That constant is what stopped a 120-player load run at exactly 100
  joins with 20 clients refused — not CPU, not memory, not the simulation. And it was never
  pod-local: the value is published into the Redis registry and the gateway enforces it
  (`FindServer` skips a server whose `PlayerCount >= Capacity`), so the fleet's admission
  limit was an unset environment variable inheriting a constant nobody had chosen.

  **The value stays 100, and that is the point.** What justifies it: 100 concurrent players
  observed on this fleet with tick p99 at 0.49 ms against a 66.67 ms budget (0.7% of it), 0%
  of ticks over budget at every level tested, 240m of a 1000m CPU limit and 54Mi of a 256Mi
  memory limit. 100 is a level this fleet has actually run and been measured at.

  **Why it was not raised on that headroom.** Headroom at 100 is not evidence about 150. The
  load generator shares the box with the server under test and uses more CPU than it
  (ADR-7) — tick p99 on this host has read 67.4-70.8 ms quiet and 224.7-240.6 ms with a
  deploy sharing it, a 3.3x swing — and on k3d every gameplay packet crosses the `serverlb`
  TCP proxy (#143), the likeliest cause of the 1252.9 ms ack p99 at 80 players while tick p99
  stayed at 0.49 ms. ADR-7 therefore still says the ceiling is UNKNOWN. This repo has already
  had to retract one number invented from apparent headroom (the "150 players per server"
  figure); raising this one on the same evidence would be that again. The rationale, and the
  conditions under which it moves, are written next to the value in both manifests.

- **CPU request 200m -> 250m in both map fleets.** `scheduling: Packed` packs pods by
  *request*, and 200m described the pod at idle (17m-ish) far better than under load
  (measured peak 240m at 100 players), so the scheduler was reserving less than the pod uses
  in exactly the situation where packing matters. Limits are unchanged at 1000m — this
  changes what is reserved, not what may be used. The memory request stays 128Mi on purpose:
  measured peak is 54Mi at 100 players and 82Mi at 200 (the highest figure `BENCHMARK.md`
  has ever recorded), so it already sits above load rather than at idle. Both requests are
  now above measured peak, which is the property that was missing.

### Documentation
- **`K3S.md` and ADR-16 now record that the k3d serverlb sits in the gameplay data path and
  triples snapshot jitter (#143).** The Agones dynamic port range 7000-7100 is published by the
  `k3d-<cluster>-serverlb` container, an nginx TCP proxy, so on k3d every gameplay packet to an
  Agones pod crosses a hop that has no counterpart on a real node. Measured with the same binary
  under the same load at 50 players: snapshot interval p99 **211.9 ms** through the serverlb
  against **72.7 ms** direct to a compose server, while the compose path at 80 players still
  reports tick p99 3.06ms and 0% of ticks over budget — so the simulation is not the constraint
  in either case, the proxy is. This is the same mechanism ADR-16 decision 1 depends on (Docker
  Desktop never publishes Kubernetes `hostPort`, k3d does), so it is a property of the local rig
  rather than a regression, and it is not something to fix. Documented because it runs opposite
  to the distortion people expect — ADR-7's confound depresses numbers through CPU contention,
  this one through the network path — and without it the first person to sweep capacity on k3d
  reports a ceiling roughly 3x too low and blames the game server. **Take capacity numbers on
  the compose path or direct to a node; k3d is for proving allocation and addressing, not a
  measurement surface.** Refs #143, ADR-16, ADR-7.
- **`K3S.md` now warns that the host clock cannot be used for rates, including from inside a
  pod (#153).** `CLOCK_REALTIME` on this box runs fast against `CLOCK_MONOTONIC` by
  **+11.1%, +16.7% and +16.65%** across three sessions, by a drifting amount that cannot be
  corrected for. New section *Measuring on this cluster* carries the twenty-second
  reproduction and the rule: **never derive a rate from a wall clock on this box** — not
  `date`, `$SECONDS`, `time.time()`, `DateTime.UtcNow`, nor a Prometheus `rate()` resting on
  server-assigned scrape timestamps. Called out specifically for k3d because a k3d node is a
  container on this kernel and shares its clock, so `kubectl exec ... date` reproduces the
  artifact rather than providing a second opinion. Points readers at the server's own
  `gameserver_tick_duration_seconds` histogram, which is built from `Stopwatch.GetTimestamp()`,
  instead of timing the loop from a shell. This already cost a filed issue (#147, closed as
  not-a-defect) that reported 54 Hz against an advertised 60 and reached an ADR in an open PR.
  Refs #153, #147.

### Added
- `build-verify-probe` job in `.github/workflows/cd.yml`, building
  `backend/deploy/k8s/verify/probe` via `_go-module.yml` into the deployment bundle as
  `bin/verify-probe`. The bundle staging step now refuses to publish without it.
- `VERIFY_RESTART_WINDOW` (seconds, default 1800) and `VERIFY_PROBE_BIN` target/environment knobs.
- **`verify.sh` check `cluster.autoscaler` — a `FleetAutoscaler` on a single-map fleet is now
  a FAIL, not a paragraph.** It fails when any `FleetAutoscaler` targets a fleet whose pod
  template carries a literal fleet-wide `GAMESERVER_MAP_ID`, and stands down for a fleet that
  does not — so it stops being an error at exactly the moment a per-pod map id lands, rather
  than becoming the next thing to argue past. The hazard it guards is invisible in every other
  signal: the manifest applies, the pod reaches `Ready`, and the fleet reads *healthier* than
  before, while the spare pod self-registers as a second live server for `map_01`. Measured on
  `k3d-rpg-dev` 2026-08-18 — scaling the fleet `1 -> 2` put the new pod into `Ready` after
  **5.38 s** and `servers:map:map_01` held **two** members within a second of that, with no
  allocation involved; `registry.FindServer` then returns the least-loaded of the two, i.e. the
  unallocated spare. Fleet restored to `replicas: 1` immediately. Proven both ways: PASS with
  no autoscaler present, FAIL with one created against this fleet (capped at `maxReplicas: 1`
  so the probe could not spawn the splitting pod), then deleted. Refs #148, #151, ADR-18.
- **The `EnterWorld` cold-start policy is written down** (`deploy/k8s/README.md`). It was
  already implemented and only readable in `gateway/server/server.go`: *allocated but not yet
  registered* is retryable (`server is starting, retry shortly`, after the gateway itself
  waited up to `--allocation-wait-timeout`, 15 s), *map served but full* and *map not served by
  any fleet* are terminal, the latter remembered for 60 s because every retry allocates a pod
  that is never reclaimed. One case was named as **unstated and deliberately unchanged there**
  — when the fleet has no `Ready` GameServer at all the allocation fails outright and the
  client gets the terminal answer even though a pod may be seconds away (#152); it was fixed
  in the gateway by #157 and the table now records the new answer. The distinction is
  load-bearing and is stated in ADR-18 too: `EnterWorld` *does* wait on the branch where the
  allocation succeeds and `awaitRegistration` blocks for the pod's own registry entry; what
  it never does is wait when the fleet has no `Ready` pod to allocate, which is the case
  #148 was about. Conflating the two is how "add a buffer so the first player stops waiting"
  became a plausible sentence. Refs #148.

### Changed
- **The `EnterWorld` refusal table records the fix to its own exception** (#157,
  `deploy/k8s/README.md`). The table had four conditions and three messages, and named row two
  — *fleet has no `Ready` pod* — as the one refusal whose disposition did not match its
  condition, tracked as #152 and left as found because every retry allocates and Agones has no
  un-allocate. #157 split that row: an `UnAllocated` answer from the allocation API
  (`registry.ErrNoCapacity`) now returns the retryable `all servers busy, retry shortly`, while
  every *other* allocation failure keeps the terminal `no server available for map`. The
  narrowing is what keeps the pod leak bounded — `UnAllocated` is a decoded 2xx body stating
  that no GameServer was handed out, whereas a lost response may have allocated one. Five
  conditions, four messages, and every disposition now matches its condition. **Nothing about
  the deployment changes**: no buffer, no autoscaler, no longer wait. `EnterWorld` still
  refuses in milliseconds on that branch and leaves the backoff to the client, so ADR-18 is
  untouched and the measured 5.38 s cold start stays off the player's path.
- **`verify.sh` check `refusal.unknown_map` follows the gateway's new string.** The check
  reads the refusal text, and an empty fleet now answers `all servers busy, retry shortly`
  where it used to answer `no server available for map`. Without this the empty-fleet case
  would have fallen through to the catch-all and reported a **FAIL** for a healthy gateway —
  the check's own inconclusive branch, misfiled as a defect. Both strings now SKIP as
  inconclusive with distinct reasons: the new one means the fleet had nothing to allocate,
  the old one now means the allocation failed for some *other* reason and the gateway logs
  are worth reading. The retryable-refusal FAIL branch is unchanged and still fires on
  `server is starting, retry shortly`, which is the leak it exists to catch.
- **`cluster.fleet` no longer WARNs about `ready=0` on a fleet that pins a fleet-wide map id.**
  On that fleet `ready=0` is the designed steady state — a spare `Ready` pod would be a second
  live server for the map — so the check now passes and says why. A warning that fires on the
  correct state reads as an instruction to break it, which is how the buffer autoscaler came to
  be proposed as the fix. The warning is kept, with its reasoning, for fleets where spare
  capacity is meaningful. The one thing the old WARN carried that is worth keeping — that
  `refusal.unknown_map` cannot reach its branch in this state — is already stated by that
  check's own SKIP.
- **`deploy/docs/K3S.md` "Why there is no autoscaler" is now measured rather than asserted**,
  and records the two premises of #148 that measurement contradicts: the ~9 s cold start is not
  on the player's path (with no `Ready` pod the allocation fails immediately and the client is
  refused in milliseconds, it does not wait), and an autoscaler does nothing for the "a second
  map cannot be served" symptom, which is a consequence of allocation targeting a *fleet*.

### Fixed
- **`verify.sh` layer 5 reported PASS on a client run that never reached the deployment.**
  The check's stated claim is that the real client "completed its live-backend PlayMode
  tests against THIS gateway", but it asserted only `failed=0` and a test count — so a run
  of `total=30 passed=29 failed=0` passed every assertion while its single `LiveBackend`
  case was *Ignored*, having connected to the default `127.0.0.1:8000` rather than the
  deployment. The client was unverified and the suite said otherwise. Layer 5 now requires
  at least one `LiveBackend` case to be present **and** to have Passed, and reports the
  Ignored case's own reason (which names the address it actually dialled) when it has not.
  Categories are inherited from ancestor `<test-suite>` elements, because NUnit records
  `[Category]` on the fixture rather than on each case.
- **The invocation layer 5 prints did not work from WSL.** It used a
  `CUVARA_GATEWAY_HOST=... Unity.exe` prefix, and environment variables do not cross into
  a Windows process that way — only `WSLENV` carries them. Following the printed command
  therefore ran the client against its defaults. It now exports the variables, lists them
  in `WSLENV`, and resolves the editor from `ProjectSettings/ProjectVersion.txt` instead of
  globbing the Hub directory (which picks 2021.3 and starts downgrading the asset database
  of a Unity 6 project).
- **`dev-up.sh` pinned images it had never made available, so roll-forward was broken.**
  The import step warned and continued when a tag was absent from the local docker store,
  and the script then pinned that exact tag onto the gateway Deployment and the Fleet.
  k3d does not share the host docker image store, so the pods went straight to
  `ImagePullBackOff` and `kubectl rollout status` burned its full 180s timeout before
  failing with `timed out waiting for the condition` — a message naming neither the image
  nor the reason. Rollback to compose worked, roll-forward did not, so the cutover was
  provable once and not repeatable. A missing image is now fatal at the point it is
  detected, and the error names the two `docker build` commands that fix it. Three
  independent ways in are all closed: absent from both stores, absent with
  `IMPORT_IMAGES=0` (which skipped the whole loop while the pin still happened — the node
  is now asked directly, whether or not we imported), and present but stamped with a
  different commit.
- **A gateway image could not be tied to a commit.** `Dockerfile.gateway` never declared
  `ARG GIT_REVISION`, so the `--build-arg GIT_REVISION=...` that every build path passes
  was silently discarded and the image carried no provenance label — a stale image was
  indistinguishable from a correct one by inspection, which is what makes a mis-pinned
  tag so hard to see. It now stamps `org.opencontainers.image.revision` like the game
  server does, and `dev-up.sh` refuses to pin an image whose stamp disagrees with the
  commit it is deploying.
- **A hostPort Deployment under RollingUpdate deadlocks on a single node.** Adding
  `hostPort` to the gateway made every deploy *after the first* wedge: the replacement pod
  cannot be scheduled until the outgoing one frees the port, and RollingUpdate will not
  terminate the outgoing one until the replacement is Ready. `kubectl rollout status` sits on
  "1 old replicas are pending termination" while the new pod is Pending with
  "node(s) didn't have free ports for the requested pod ports". Both hostPort workloads now
  declare `strategy: Recreate`. This passes the first time and fails forever after, which is
  why it is written into the manifest rather than left to be rediscovered.
- **`dev-up.sh` drained the fleet on every run, including a no-op one**, taking `map_01` down
  each deploy. It compared the game server image *after* `kubectl apply` had already reset the
  Fleet spec to the manifest's moving `:develop` tag, so the comparison was unequal every
  time. It now reads the running image *before* the apply, and re-pins the spec without a
  drain when nothing changed.
- **`dev-up.sh` now ESTABLISHES the Agones port floor rather than asserting it**, so a fresh
  cluster — and therefore CD — reaches the correct state without a human having run
  `kubectl set env` first.

### Added
- **A real host route for the k8s dev stack — `hostPort` 7000/7001 out of k3d's published
  range, replacing the port-forwards.** k3d's serverlb publishes `7000-7100` and nothing in
  the default NodePort range `30000-32767`, so the gateway's NodePort was allocated and
  unreachable: the gateway answered inside the cluster while no client on the host could dial
  it, and Nakama — which the client must reach *before* the gateway — had no host route at
  all. Every component reported healthy and the deployment was unusable, the same failure
  class as advertising a hostless address. The range is now SPLIT rather than borrowed from:
  the Agones controller runs with `MIN_PORT=7010`, reserving `7000-7009` for infrastructure,
  so the allocator can never hand a GameServer the gateway's port and leave it Pending.
  `dev-up.sh` refuses to run if that pin is missing, because changing one without the other
  reintroduces the collision. On a real cluster this is a LoadBalancer or an Ingress and the
  hostPort disappears.
- **`registry.stack_identity` and `flow.stack_identity` — the suite now proves WHICH stack
  answered.** On a box where the previous stack is still running, `127.0.0.1:8000` and `:7350`
  belong to it, so a suite pointed at the conventional addresses goes green having verified
  the deployment it was meant to replace. Dialing a port is not evidence of whose port it is.
  The first check attributes the registry (the live server is a GameServer of the fleet under
  test); the second attributes the gateway (the server it assigned belongs to that fleet).
  The k8s target also moves off 8000/7350 entirely, so the ambiguity cannot arise.

- **Dev runs entirely on k3s/Agones (`backend/deploy/k8s/dev-up.sh`).** The dev environment
  was a hybrid — game servers under Agones in `rpg-realtime`, but gateway, Nakama, Redis and
  both PostgreSQL instances in docker compose, reached from the pods by `host.k3d.internal`.
  ADR-15 decision 4 calls that the worst place to stop, because the host alias is what makes
  it work on one machine and nowhere else. `dev-up.sh` brings the whole stack up in-cluster
  (`rpg-k8s-data` + `rpg-k8s-realtime`), retires the compose stack and the legacy fleet, and
  is the same script CD runs, so the box and CI cannot drift. Verified end to end:
  `verify.sh --target k8s-dev` reports `VERIFY=PASS`, 18 PASS / 0 FAIL, with the full client
  flow (auth → gateway token → EnterWorld → direct game-server dial → snapshots → the
  `player_states` write and the reload after the hold) running against in-cluster DNS only.
- **`backend/deploy/k8s/rollback-to-compose.sh` — dev back on the pre-cutover stack in
  minutes.** Scales the in-cluster workloads to zero, drains the k8s fleet, restarts the
  compose containers and restores the `rpg-realtime` fleet. Destroys nothing: every PVC,
  every compose volume and every compose container survives, so the rollback is reversible by
  re-running `dev-up.sh`. Exercised, not just written — see the entry under Fixed for the two
  defects the first run found.
- **`DEPLOY_MODE=k8s` in `.github/workflows/cd.yml`.** A third deploy mode alongside `host`
  and `containers`: it runs `dev-up.sh` and then `verify.sh --target k8s-dev` as the
  post-deploy healthcheck, so a push to `develop` reproduces the k8s deployment and fails the
  deploy if the suite does. Staging and production are untouched — they select their mode
  through `vars.DEPLOY_MODE` and never see this path. The compose data-tier, migration and
  stack steps are gated off in this mode; `post-deploy-smoke` is skipped because the same
  smoketest runs, with `--strict-addr --require-db`, as layer 4 of the suite.
- **The availability posture of the k8s dev stack is documented, and recorded as ADR-17.**
  Every workload in `deploy/k8s/` runs a single replica — `gateway`, `nakama`, `redis`,
  `postgres-meta`, `postgres-game` and the `map-servers-dotnet-k8s` Fleet — so Kubernetes is
  providing scheduling and lifecycle here, **not redundancy**, and nothing said so. Worse,
  `strategy: Recreate` on the two `hostPort` workloads (required: RollingUpdate deadlocks on a
  single node, see the entry below) makes **every gateway or Nakama rollout a full outage of
  the join path** — no `MsgAuth`, no `MsgEnterWorld`, no `gateway_token` — which is fine and is
  not a defect, but was discoverable only by reading a manifest comment. `k8s/README.md` gains
  an **Availability posture** section with a per-workload ownership table, the rollout cost,
  and the questions that must be answered before any tier above dev (the gateway's hostPort
  exposure *together with* ADR-16's per-instance single-flight; Redis persistence/replication
  against ADR-4, which rules out treating it as an evictable cache). `docs/DISASTER-RECOVERY.md`
  gains the k8s addendum — same blast radii, plus one that happens on purpose every deploy;
  `docs/K3S.md` gains a banner distinguishing itself from the stack that now runs; and the
  `docs/README.md` inventory row reading "k8s base/overlays — Planned" is corrected, since that
  stack shipped. The rollout window is deliberately **not** given a number: nobody has measured
  it (ADR-7's rule), and how to measure it is written down instead. In-progress gameplay
  survives all of it, verified in code rather than assumed — the game server verifies the join
  token itself and never calls the gateway during a session (ADR-3). No manifest changed.

### Fixed
- **An `Allocated` GameServer survives `kubectl scale fleet --replicas=0`.** Agones treats
  allocated as in use, so scaling alone left the pod running *and* its registry entry live.
  The first cutover run therefore reported the legacy fleet retired while its server was
  still serving map_01, and the game server image pin silently did not take because the old
  pod was never replaced. Both scripts now call `drain_fleet`, which scales to zero and then
  deletes the GameServers explicitly; the delete is a graceful pod termination, so the
  server's SIGTERM path deregisters itself instead of leaving an entry to expire on the 15s
  heartbeat TTL — the window in which the gateway hands a client the address of a server that
  is gone (ADR-2).
- **`docker stop`/`docker start` under the WSL Docker Desktop shim intermittently return
  non-zero after succeeding**, which under `set -e` aborted `dev-up.sh` before it started the
  port-forwards and aborted `rollback-to-compose.sh` before it restored the legacy fleet. In
  both cases the script exited leaving dev unreachable. The status is now tolerated and the
  actual container state asserted afterwards.
- **A port-forward that fails to bind left a live-looking pidfile and a zero exit**, so dev
  came up with an unreachable Nakama and nothing said so. `pf()` now polls until the socket
  accepts a connection and fails with the forward's own log if it never does.
- **The fleet image comparison read the Fleet spec, which `kubectl apply` had just rewritten**
  back to the manifest's `:develop`, so every run compared unequal and drained the fleet —
  taking map_01 down on a no-op re-run. It now compares against the image a GameServer is
  actually running.
- **`redis-cli --no-raw SMEMBERS` on an empty set yielded a member literally named `array)`**
  (from `(empty array)`), which the deregistration loop then dutifully deleted. Both scripts
  use `--raw`, which prints one member per line and nothing at all for an empty set.
- **`VERIFY_SECRETS_ALLOW_EMPTY` silently dropped every exemption but the last** for a secret
  named in more than one entry, because the lookup assigned instead of appending. A key the
  operator had exempted still failed the check
  (`backend/deploy/k8s/verify/lib/checks_cluster.sh`).

### Changed
- **`backend/deploy/k8s/verify/targets/k8s-dev.env` now describes the deployment that
  exists.** It shipped as placeholders (`rpg-realtime`/`rpg-data`, fleet
  `map-servers-dotnet-dev`, secrets `rpg-*-secrets`) that matched no manifest, so every layer-1
  check failed on absent objects. It now names `rpg-k8s-realtime`/`rpg-k8s-data`, fleet
  `map-servers-dotnet-k8s` and the real secrets, and sets `VERIFY_ADDR_ALLOW_LOOPBACK=1` with
  the measurement behind it: on k3d the node address `172.20.0.3` is **not** dialable from
  WSL2 or Windows while `127.0.0.1:<agones port>` is, because the serverlb publishes
  7000-7100 onto the host. That must return to `0` on any cluster where the client is not on
  the node; `registry.addr_dialable` is what keeps it honest, because it opens the address.
- **Images are pinned to an immutable tag.** `dev-up.sh` resolves `rpg-mmo/*:${GIT_SHA}` and
  CD passes `github.sha`, then asserts the running gateway carries it before trusting the
  suite. The moving `:develop` tag is retagged by hand and had silently lagged: at cutover the
  cluster ran `develop-307f1e8` while `develop` was at `b633aff`, so the deployment under test
  was not the commit under test.

- **`backend/deploy/environments.tsv` — reserved stack identity per environment.** One row
  per GitHub Environment declaring the deploy directory, compose project, container prefix
  and every published port it is allowed to own. It is an assertion over the GitHub
  Environment variables, not a source of truth: the variables still drive the deploy, but
  they are invisible to code review and this file is not. Changing a port now means editing
  the variable *and* the row, in the same change.
- **`backend/deploy/preflight-isolation.sh` — pre-deploy collision guard**, wired into
  `cd.yml` as the `Isolation preflight` step of the `deploy` job, immediately after the
  checkout and before the bundle sync (the first step that would otherwise write into the
  deploy directory). It refuses the deploy when the resolved deploy dir, compose project,
  container prefix or any published port is reserved for a different environment, when the
  resolved values contradict this environment's own row, when the target `deploy/.env`
  carries another environment's `DEPLOY_ENVIRONMENT` stamp, when a `<prefix>-<service>`
  container exists under a different compose project, or when a port it is about to publish
  is held by another project or by a non-docker listener. The limits are enumerated at the
  bottom of the script — chiefly that it cannot see a collision that is not live and is not
  declared in the registry.
- **`DEPLOY_ENVIRONMENT` and `COMPOSE_PROJECT_NAME` in the generated `deploy/.env`.** The
  first is the ownership stamp the guard reads back; the second means a human running
  `docker compose ps|logs|down` in a deploy directory targets that stack's project rather
  than the compose file's default `name:` — i.e. somebody else's containers.

### Fixed
- **`staging` had no isolation from `dev` at all.** Its GitHub Environment variables set
  the same `RPG_DEPLOY_DIR` (`/mnt/e/rpg-mmo-deploy`), no `COMPOSE_PROJECT_NAME`, no
  `COMPOSE_NAME_PREFIX` and the same published ports as `dev`, while `production` was
  isolated correctly. A staging deploy would have regenerated dev's `deploy/.env` wholesale
  from staging's variables — dropping `ALLOCATOR=agones`, which staging does not set, back
  to `none` — and `up -d` would have adopted dev's containers into staging's deploy. The
  variable values that resolve this are documented in `docs/CICD.md` ("The three reserved
  port sets") and asserted by `environments.tsv`; the variables themselves are set in the
  GitHub Environment, outside this repo.
- **Container names in `cd.yml` resolved to the `dev` stack for every environment.** The
  `Start / update the stack` step addresses containers as `${COMPOSE_NAME_PREFIX:-rpg}-…`
  for the Agones stop-check and the Redis deregistration, but `COMPOSE_NAME_PREFIX` was
  never in that step's `env:`, so the fallback always won: a production deploy checked, and
  deregistered against, **dev's** containers. `GAMESERVER_MAP_ID` had the same problem in
  the same block, and the `postgres-game` readiness wait was hardcoded to
  `rpg-postgres-game`. All three now take the environment's prefix.
- **The containers-mode healthcheck listed and logged the wrong environment's containers.**
  `docker ps --filter name=rpg-` is a *substring* filter, so it matched `rpg-prod-*` and
  `rpg-stg-*` too, and the failure-path `docker logs` calls named `rpg-gateway` /
  `rpg-gameserver` literally. Both now anchor on the prefix from the sourced `.env`.
- **`scripts/deploy-local.sh` used globally-fixed systemd unit names.** `rpg-gateway.service`
  / `rpg-gameserver.service` are host-global, so in `DEPLOY_MODE=host` a staging deploy
  would have restarted dev's units even with separate deploy directories. Unit names now
  derive from `COMPOSE_NAME_PREFIX`, defaulting to `rpg` so existing single-environment
  hosts are unaffected.
- **CD silently reverted the Agones switch on every deploy.** The dev stack was moved to
  serve `map_01` from the Agones fleet; the next push to `develop` put it straight back on
  the compose game server with `ALLOCATOR=none`, and nothing reported it. Three causes,
  all now closed:
  - CD deploys from a bundle (`$RPG_DEPLOY_DIR/deploy`), not from the working tree, so an
    `.env` edited in the repo never reached the running stack;
  - the bundle never shipped `docker-compose.agones.yml`, so the overlay could not be
    applied even if asked for;
  - the generated `.env` is written wholesale from environment variables and had no
    allocator keys, so `ALLOCATOR` reset to `none` on every run.
  The bundle now carries the overlay, the generated `.env` carries `ALLOCATOR*`,
  `KUBECONFIG_HOST` and `K3D_NETWORK` from environment variables, and the deploy step adds
  `-f docker-compose.agones.yml` when `ALLOCATOR=agones`. It also stops the compose
  `gameserver-dotnet` in that case: the fleet serves `map_01` and two live servers under
  one `map_id` is ADR-2's split world. Compose merges `profiles` by union, so an overlay
  cannot take a service out of a profile — stopping it explicitly is the honest way.


### Documentation
- **ADR-15 — what running the realtime tier on Kubernetes would cost, and the
  dynamic-address problem that blocks it** (`backend/docs/ARCHITECTURE-DECISIONS.md`).
  Status is **proposed, not accepted**: ADR-14 left the move to k8s explicitly undecided and
  this records the price rather than paying it. What it establishes:
  - **The two deploy stories do not meet.** `dev`, `staging` and `production` are all
    `DEPLOY_MODE=containers` and `cd.yml` applies no Kubernetes manifest anywhere. There is
    no k3s — the context is `docker-desktop` v1.34.1 and `deploy/k3s/setup-dev.sh` only
    `kubectl apply`s into whatever context is current — and `deploy/k8s/` does not exist
    despite the root `CLAUDE.md` describing a base/overlays tree.
  - **One thing is decided, because it blocks either answer: the game server cannot learn
    its own address.** With `portPolicy: Dynamic` the real address lives only in GameServer
    status, the fleet supplies no `GAMESERVER_PUBLIC_ADDR`, and `IAgonesSdk` cannot read
    status — so the server advertises `:9000` into Redis and the gateway hands that to
    clients verbatim. **This, not the health loop, is why `ALLOCATED` is 0.** The recommended
    fix is a GameServer-status read on the sidecar; static ports and gateway-side
    registration are considered and rejected (packing loss, and an ADR-1 two-writer
    violation respectively). PR #139 is necessary but not sufficient — it adds the four
    POSTs and no status read.
  - **Six prerequisites outside `deploy/agones/`** are tabulated against what
    `docker-compose.yml` provides today: StatefulSets and PVCs for the three stateful
    services, ConfigMaps for the initdb and monitoring mounts, image-baked or
    initContainer-delivered `nakama.so`, Secrets for the seven values CD writes into a
    mode-0600 `.env`, a registry push per environment, and a ServiceAccount with `create`
    on `gameserverallocations.allocation.agones.dev` — without which `AgonesAllocator`,
    which today rides the developer's kubeconfig, gets a 403 in-cluster.
  - **Sizing:** this outweighs ADR-14's stages 1-8 and precedes them; ADR-14's S/M sizes for
    stages 4-5 are honest only on `docker-desktop`.
  - ADR-3 survives unchanged — allocation sits inside `MsgEnterWorld` and nowhere else, and
    the gateway stays out of the gameplay path. Autoscaling stays off CCU per ADR-7.

  Documentation only. No manifest, workflow or compose file changed, and nothing was applied
  to any cluster.
- **`docs/REALTIME-FLOW.md`** — a new hop-by-hop account of what happens when a player
  enters a map, written for someone who has not read this repo. Three flows: **A**, the
  compose path that actually runs (push → `cd.yml` → bundle → self-hosted runner →
  generated `deploy/.env` → `docker compose up` → smoke test, then the handshake ending
  with the client talking directly to the game server); **B**, the Agones path as it
  stands in the tree; and **C**, what a working Agones path would require, with every
  arrow that does not exist marked as missing. Plus a table of what compose supplies that
  Kubernetes would have to replace, and the four one-command checks for telling which
  flow a given box is in. Linked from `docs/README.md`.

  The document's centre is a break that is **not** where it looks like it is. The gateway's
  `AgonesAllocator` correctly reads `status.address` and the `game` port and builds a
  dialable address (`gateway/registry/agones_allocator.go:242-254`) — but it is never
  called, because the pod self-registers first. Self-registration is gated on `REDIS_ADDR`
  alone (`GameServer/Program.cs:87`, `:313`), the C# fleet sets it and passes no
  `GAMESERVER_PUBLIC_ADDR`, so `publicAddr` falls back to the listen address
  (`Program.cs:101`) and the registry holds a hostless `:9000` — wrong host and, under
  `portPolicy: Dynamic`, wrong port. `FindServer` then finds that entry with capacity and
  returns at `gateway/registry/registry.go:233-235`, so the allocator branch at `:237` is
  never evaluated. Two defects stacked; fixing either alone leaves the flow broken, and
  the address the pod would need cannot be known at manifest-authoring time because
  `IAgonesSdk` has no status-read call (`GameServer/Agones/AgonesSdk.cs:5-19`).

  ADR-15 argues the decision; this document only describes the mechanics. Nothing in it
  was applied to any cluster, and Flow C describes nothing that currently runs.

### Changed
- **Dev serves `map_01` from the Agones fleet, not from the compose game server.**
  The gateway runs with `ALLOCATOR=agones`, attached to both the compose network and
  `k3d-rpg-dev`, reaching the API through `https://k3d-<cluster>-serverlb:6443` with TLS
  verification intact. Verified end to end: smoke test 10/10 in `--strict-addr` mode,
  including `gamestate_player_row` and `gamestate_reload` against a pod whose address
  only Agones could supply. Reversible in three commands — see `docs/K3S.md`.
  This is a **dev** switch. Staging and production remain `DEPLOY_MODE=containers`,
  and ADR-15's six prerequisites for a real cluster are still untouched.

  Three findings from doing it, now in `docs/K3S.md`:
  - `.env` drifts from what CD deployed, so restarting a service from the file can
    change its secrets underneath it. Read them from the container, and not with
    `docker exec printenv` — the image is distroless and that silently yields the
    exec error text.
  - The kubeconfig bind must be cwd-relative; the Docker Desktop shim turns an
    absolute `/mnt/*` bind into a directory, surfacing as `read /kc: is a directory`.
  - A fleet at `replicas: 1` has no spare pod, so the allocation path cannot fire
    once that pod is Allocated.


### Removed
- **Deleted the five Go-image manifests** — `agones/fleet-map.yaml`,
  `fleet-map-dev.yaml`, `fleet-dungeon.yaml`, `fleet-dungeon-dev.yaml` and
  `allocation.yaml`. They ran `rpg-mmo/gameserver:dev` / `ghcr.io/…/rpg-mmo-gameserver:latest`,
  built from `backend/gameserver/`, deleted in `670a803` along with its Dockerfile — software
  that cannot be rebuilt. PR #137 marked them superseded with a banner instead, because the
  cluster was still *running* `map-servers-dev` and `dungeon-servers-dev` from them. Both
  fleets have since been retired, so that reason is gone — and a banner never stopped anything
  anyway: `kubectl apply -f agones/` does not read comments. This is the manifest half of
  ADR-14 stage 8. No `fleet-map-dotnet.yaml` replaces the prod fleets yet, deliberately: a
  production manifest for a fleet that has never run, pointing at a tag that has never been
  published, is the same mistake one generation later.
- **Deleted `agones/autoscaler.yaml` and `agones/autoscaler-dev.yaml`.** Not because the policy
  was wrong — buffer-on-server-count is exactly what ADR-14 decision 5 prescribes, since ADR-7's
  per-server ceiling is unknown — but because **a buffer autoscaler is incoherent for a map
  fleet**. Nothing consumes the buffer: map servers self-register into Redis and the gateway
  finds them through the registry, never through an allocation, so `ALLOCATED` stays 0 and the
  buffer is never drawn down. And if it *were* consumed, the extra replica would come up with
  the same `GAMESERVER_MAP_ID` and register under it, manufacturing the split-world hazard
  ADR-2 forbids without any allocation involved. Buffer autoscaling becomes coherent for the
  **dungeon** fleet (ADR-14 stage 6), whose pods really are spare capacity until allocated;
  stage 7 should be read as belonging to stage 6.
- **Removed `LOG_LEVEL` from the fleet.** `grep -rn LOG_LEVEL backend/gameserver-dotnet/GameServer/`
  returns nothing — the server pins its console logger to Information and reads no level from
  the environment. The variable configured nothing while reading as if it did.

### Added
- **The dotnet fleet persists player state** (ADR-14 stage 4, second half). `GAME_DB_URL` is no
  longer a commented-out block in `agones/fleet-map-dotnet-dev.yaml`: it is a real env entry
  reading `game-db-url` from `rpg-realtime-secrets`, and `k3s/setup-dev.sh` now writes that key.
  Until this, every pod ran the **in-memory** player store, so a world under a Fleet was lost on
  every rollout, eviction or health kill — and the proof harness had to run `--skip-db`.

  The value is not the compose DSN. Compose uses `postgres-game:5432`, a service name that
  resolves only on the compose network; a pod reaches the same database the way any host process
  does, through the **published** port: `host.k3d.internal:5433`. The script composes it from
  `POSTGRES_GAME_*` in `.env` plus the cluster kind, with `POD_GAME_DB_URL` as a wholesale
  override, and **never logs it** — it carries a password, which is also why it is in the Secret
  and not in `gameserver-config`. On `docker-desktop` the value is deliberately **empty**: no
  host string makes the compose postgres addressable from a pod there. The fleet therefore reads
  the key with `optional: true`, matching `advertise-host` and not `redis-addr` — blank is a
  handled state (`using in-memory player store (GAME_DB_URL unset …)`), while a *set but
  unreachable* DSN makes the server log `postgres player store unavailable -- refusing to start`
  and exit 1, i.e. a visible crash loop rather than a silent RAM-only world.

  Measured from a pod in `rpg-realtime`:
  `psql -h host.k3d.internal -p 5433 -U game -d gamestate -c '\dt'` → `player_states`,
  `schema_migrations`. Proven end to end on k3d-rpg-dev with `map_01` served **only** by an
  Agones pod (compose `rpg-gameserver` stopped for the run, so the ADR-2 one-server-per-map
  invariant held), `smoketest --strict-addr --require-db`:

  ```
  PASS  gateway_auth                5ms  transport=tcp map=map_01 server=127.0.0.1:7052 (tcp)
  PASS  gameserver_join          1.113s  snapshots=15 (keyframes=1 deltas=14) final_x=4.83 ack_tick=10
  PASS  gamestate_migrations       18ms  version=1 (001_init) applied=2026-08-05T07:34:08Z
  PASS  gamestate_player_row     13.03s  map=map_01 x=4.8333 y=0.0000 hp=100/100 (14 polls)
  PASS  gamestate_reload        20.113s  respawned at x=4.8333 from persisted x=4.8333
  SMOKE=PASS
  ```

- **`agones/secret-example.yaml`** — template for the `rpg-realtime-secrets` Secret, enumerating
  every secret the fleet needs (`jwt-secret`, `join-token-secret`, `redis-password`,
  `transport-key`, and `game-db-url` for when persistence is turned on) with dev placeholders
  identical to `.env.example`. Its `metadata.name` is deliberately `rpg-realtime-secrets-example`
  so `kubectl apply -f agones/` cannot overwrite a real Secret with published placeholders.
- **`docker-compose.agones.yml`** — opt-in overlay that mounts a read-only kubeconfig into the
  gateway container so the compose-run gateway can allocate **out-of-cluster**. ADR-15
  decision 3 item 6: `resolveRESTConfig` tries in-cluster SA → `ALLOCATOR_KUBECONFIG` →
  `$KUBECONFIG` → `~/.kube/config`, none of which exist in the container, and
  `cmd/gateway/main.go` treats a failed allocator construction as fatal — so `ALLOCATOR=agones`
  without it does not start degraded, it does not start. Kept as an overlay because compose
  creates a *directory* in place of a missing bind source, which would plant an empty
  `kubeconfig.local/` in every no-cluster stack.
- **`ALLOCATOR*` settings on the compose `gateway` service and in `.env.example`**, defaulting
  to `ALLOCATOR=none` so the ordinary stack still needs no cluster. `ALLOCATOR_FLEET_MAP`
  defaults to `map-servers-dotnet-dev` because the gateway's compiled-in `DefaultFleetMap` is
  still `map-servers-dev` — the retired Go fleet.
- **`org.opencontainers.image.revision` on the gameserver image**, from a `GIT_REVISION` build
  arg, plus `validate-manifests.py --check-image/--expect-revision` to assert it. A mutable
  `:dev` tag is a claim about content, not a fact: the `:dev` in the local store on 2026-08-17
  was built **5.4 hours before** the commit that added the real Agones SDK, so a fleet deployed
  from it would have come up green running the no-op SDK. `cd.yml` should pass the arg too; it
  lives outside `deploy/` and is unchanged here.
- **Contract checks in `k3s/validate-manifests.py`** for the invariants no CRD schema can
  express: a port named `game` under `portPolicy: Dynamic`; `POD_NAME` from
  `fieldRef: metadata.name` **and no `GAMESERVER_ID`** (it wins over `POD_NAME`, so it would
  give every pod the same server id and make every join fail the `sid` check); no literal
  values for secret-bearing env vars; no `GAMESERVER_PUBLIC_ADDR`; no `rpg-mmo/gameserver:`
  image; `replicas > 1` with a fixed map id; `Buffer`-only autoscaler policies; and
  autoscaler/allocation targets that name a real fleet. It also `[warn]`s when the gateway's
  `DefaultFleetMap` / `DefaultNamespace` / `gamePortName` do not match the manifests.

### Changed
- **Documented that `Allocated` is a one-way door, and what it blocks** (`docs/K3S.md` →
  "Health, measured"). A `Fleet` will not scale down an `Allocated` GameServer, and this project
  has no `Deallocate` anywhere — the state is left only by shutting the pod down. The C# server
  reports `Allocate` to the sidecar on the first player join (`NotifyAgonesAllocatedOnce`), so a
  single smoke run pins a pod there permanently. Useful as evidence that the Allocate report
  works against a real sidecar; costly as an operational trap, because an `Allocated` pod
  satisfies the replica count and therefore **`kubectl apply` of a changed template creates the
  new GameServerSet but never rolls a pod onto it**. Delete the stale GameServer explicitly.
- **Agones health is ENABLED on `map-servers-dotnet-dev`** — `health.disabled: true` is gone
  from `agones/fleet-map-dotnet-dev.yaml`; the three timings (`initialDelaySeconds: 10`,
  `periodSeconds: 5`, `failureThreshold: 3`) are unchanged, because the Agones v1 `health` block
  treats all four fields independently. This is ADR-14 decision 4's second half, deliberately a
  step of its own: stage 4 deployed *with* the flag so a pod that could not reach Ready read as
  exactly that instead of as a restart loop hiding which of image / secret / sidecar / SDK was
  wrong. That passed, so the flag comes off.

  **No flapping.** Four independent windows on k3d-rpg-dev (image
  `rpg-mmo/gameserver-dotnet:integration`, revision `4d928e7`, whose `gameserver-dotnet/` and
  `shared/` trees are identical to `develop`; both halves then re-proven on
  `rpg-mmo/gameserver-dotnet:develop`, revision `307f1e8`), sampled every 30s: pod `…-q7bdn-qjgl8` held
  **11m18s** at `RESTARTS: 0`, pod `…-q7bdn-5bqwx` held **12m22s** at `RESTARTS: 0`, and pod `…-q7bdn-9vxgc` held **12m26s** at
  `RESTARTS: 0`. A fourth window on `:develop` itself held **13m25s** at `RESTARTS: 0` and was
  still `Allocated` when observation stopped. None produced an `Unhealthy`
  event on the GameServer; the first two were ended by *another operator* scaling the fleet
  1→3→1, not by health.

  **And the ping is really enforced**, which `RESTARTS: 0` alone cannot show. `SIGSTOP` on the
  `./GameServer` process (through the k3d node container — the image is distroless, so
  `kubectl exec` has no shell) simulates a tick loop stalled long enough to starve the health
  loop: `Ready` → `Unhealthy` → `Shutdown` in **~20s**, inside the 25s that
  `initialDelaySeconds + periodSeconds * failureThreshold` predicts, with
  `Warning Unhealthy … Health check failure` and `Deleted gameserver in state Unhealthy` in the
  events, and a replacement Ready ~25s later.

  So enabling this **couples availability to simulation latency**: the health ping shares a
  process with the 60Hz tick loop, and a stall past 15s is now a deleted pod. ADR-13's overload
  path is what should keep a merely-slow server from being killed as a dead one, and the CPU
  limit was already raised 500m → 1000m for the same reason. **That path is not proven**: every
  `backend/loadtest` run returns `INVALID: N/N players failed` with
  `sample_errors: ["join: join: recv: EOF"]` while the server logs the joins and snapshots flow —
  and it reproduces identically against the compose server and through the gateway, so it is a
  pre-existing loadtest↔server mismatch on `develop`, not anything to do with Agones. Sustained
  overload survival is therefore **untested**; see `docs/K3S.md` → "Health, measured".
- **Three cluster facts replaced with measurements** — all three were previously shipped as
  parameterised guesses with a "verify, do not assume" note, and all three now have answers:
  - **k3d pod → compose data tier is `host.k3d.internal`** (`redis-cli -h host.k3d.internal
    -p 6379 ping` → `PONG` from a pod). `host.docker.internal` and `172.17.0.1` also answer
    there and are still not used: the first is a Docker Desktop convention that happens to be
    inherited, so it quietly implies a Docker Desktop that may not be present; the second is an
    unstable bridge IP.
  - **Gateway → k3d API server now joins k3d's Docker network** instead of going through
    `host.docker.internal`. client-go verifies the API certificate, and `host.docker.internal`
    is **not** a SAN on the k3d cert, so that route needs either TLS verification disabled — not
    acceptable in a service holding allocation credentials — or the cluster recreated with an
    extra `--tls-san`. `k3d-<cluster>-serverlb` **is** a SAN, so attaching the gateway to the
    external `k3d-<cluster>` network and dialling `https://k3d-<cluster>-serverlb:6443` verifies
    as itself with no cert change and no recreate. Confirmed in this worktree:
    `kubectl get nodes` through the rewritten kubeconfig returns
    `k3d-rpg-dev-server-0 Ready control-plane,master`, with no `-k` and no
    `insecure-skip-tls-verify`. The network name and serverlb hostname are cluster-name-derived
    (`k3d-<cluster>`), so `K3D_NETWORK` is a parameter, not a constant.
    Two consequences worth stating because both fail quietly: the gateway is attached to **both**
    `default` and the k3d network, since naming `networks:` on a service *replaces* its network
    list rather than adding to it (k3d-only would leave a working allocator on a gateway that
    cannot reach redis); and the k3d network is `external`, which is the second reason this stays
    in the overlay — compose refuses to start when an external network is missing.
  - **The documented verification command must be cwd-relative.** `-v "$PWD/kubeconfig.local:…"`
    fails on this WSL2 box: `docker` is Docker Desktop's shim, absolute `/mnt/*` paths do not
    translate, and the mount silently becomes a **directory** (`read /kc: is a directory`, which
    reads like a kubeconfig bug and is not). Same missing-bind-source trap that keeps the mount
    out of the base compose file.
- **`GAMESERVER_ADVERTISE_HOST` is now live in the fleet** (was staged commented-out pending the
  confirmed name). Read from the `gameserver-config` ConfigMap with `optional: true`, which is
  the right call here and is *not* the `REDIS_ADDR` case: absent-or-blank is a meaningful,
  handled state — advertise `status.address` unmodified — rather than a silent
  misconfiguration. It is **host only**; the composed result is
  `<GAMESERVER_ADVERTISE_HOST or status.address>:<Agones-assigned port>` and the port is never
  configurable, since supplying it is the entire purpose of the sidecar status read.
  `GAMESERVER_PUBLIC_ADDR` stays unset and must not be set alongside it — it is read only when
  Agones is off.
- **Wrote down that this does not scale past one node.** `GAMESERVER_ADVERTISE_HOST` works
  because the cluster is a *single node with a published port range*, so one well-known host
  serves every pod. That is a property of the deployment, not of the code. On a multi-node
  cluster the correct host differs per pod — it depends where the scheduler placed it — and one
  env var on the fleet cannot express a per-pod value; the answers are an ingress or a per-node
  value through the downward API (`spec.nodeName` / `status.hostIP`), and neither exists here.
  Stated in `docs/K3S.md` beside the address table, and repeated at both places that set the
  value, so the k3d result is not mistaken for the address problem being solved in general.
- **Prepared the client-address host override, commented out on purpose** *(superseded by the
  entry above — the name was confirmed as `GAMESERVER_ADVERTISE_HOST` and the block is live)*. The Agones status read
  is not sufficient on either local cluster: `status.address` is the node address, measured as
  `192.168.65.3` on docker-desktop (unreachable from Windows and WSL2 — Docker Desktop publishes
  Docker ports to the host but not Kubernetes `hostPort`, so **no** host string helps) and
  `172.20.0.3` on k3d (the node container's Docker-network address, where the working client
  address is `127.0.0.1:<agones-assigned-port>` via the serverlb). The client address is therefore
  composed from two sources — **port** from the status read, which is the only thing that knows
  the per-pod port, and **host** from configuration — which is why the game server's override is a
  *host* and not `GAMESERVER_PUBLIC_ADDR`. `setup-dev.sh` now writes an `advertise-host` key into
  the `gameserver-config` ConfigMap (`127.0.0.1` on k3d, empty on docker-desktop where no value
  can be right), and the fleet carries the matching env block **commented out**: the game-server
  side is in flight and the variable name is not confirmed, and an env var the binary does not
  read looks configured while doing nothing. Uncommenting is the whole change once the name lands.
  Consequence for the staged plan: **ADR-14 stage 4 is provable on docker-desktop, stage 5 is
  not** — no client can reach an allocated pod there at all. Stage 5 needs k3d.
- **Rewrote `agones/fleet-map-dotnet-dev.yaml`** into a deployable fleet for ADR-14 stage 4:
  secrets via `secretKeyRef` instead of the literals `dev-secret-change-me` /
  `dev-join-secret-change-me` that were committed in the manifest; configuration moved to the
  env block (`AGONES_ENABLED`, `GAMESERVER_MODE/MAP_ID/ADDR`) so there is one channel, not two;
  `REDIS_ADDR` from the `gameserver-config` ConfigMap and **not** `optional`, because an unset
  `REDIS_ADDR` is not an error in the server — it just runs unregistered, so the pod is Ready,
  the logs clean, and the gateway still cannot find it. `replicas: 1` documented as
  load-bearing. CPU limit raised **500m → 1000m**: the benchmark measured 47.3% of one core at
  200 players, i.e. inside a 500m limit only by rounding, and CFS throttling there shows up as
  missed ticks — which, once health is enabled, is a killed pod. Memory left at 128Mi/256Mi
  against a measured ~30 MiB idle / ~82 MiB peak.
- **Rewrote the `health.disabled: true` comment, because the old one is now false.** It stated
  the C# Agones SDK is a no-op; commit `62131f5` landed `HttpAgonesSdk`, which really does POST
  `/ready`, `/health`, `/allocate` and `/shutdown`. The flag stays on for the reason that is
  actually true: none of it has ever run against a real sidecar (the tests stand a local
  `HttpListener` in for one), and ADR-14 stage 4 wants a pod that fails to reach Ready to read
  as exactly that, rather than as a restart loop hiding which of image / secret / sidecar / SDK
  was wrong. Removing the flag remains its own step with its own check.
- **`k3s/setup-dev.sh`**: sources secrets from `../.env` — the same file the compose-run gateway
  reads, which is how the two `JOIN_TOKEN_SECRET`s are kept equal (they differ silently, and
  every join then fails signature verification with nothing logging the cause); detects the
  cluster kind from the kubectl context; verifies the image's git revision and imports it on
  k3d; picks the pod→host redis address per cluster kind with a `POD_REDIS_ADDR` override.
  Dropped `--with-dungeon`, `--with-autoscaler` and `--prod-fleets` with the manifests behind
  them; added `--skip-image-check`.
- **Documented what `docker-desktop` cannot do.** Measured: a probe GameServer's dynamic
  `hostPort` answered on the node IP from inside the cluster and was unreachable from both
  Windows and WSL2, while a compose-published port on the same host answered fine — Docker
  Desktop publishes Docker ports to the host but not Kubernetes `hostPort`. Since the client
  dials the game server directly (ADR-3), **stage 4 is provable there and stage 5 is not**.
  `host.docker.internal` and image-store sharing are likewise Docker-Desktop behaviours; both
  are now parameterised per cluster kind rather than assumed, with k3d's `host.k3d.internal`
  marked unverified.
- **`docs/K3S.md`** rewritten around the one fleet: the secret sync procedure, the
  rebuild→verify→import→apply sequence, why there is no autoscaler, why
  `GAMESERVER_PUBLIC_ADDR` is absent, the `ALLOCATOR_FLEET_MAP` override the gateway needs,
  the out-of-cluster kubeconfig wiring (including the k3d API-server URL rewrite and the TLS
  SAN it requires), and the server-side dry-run output. `docs/README.md` and `docs/CICD.md`
  updated for the deleted manifests; `docs/README.md`'s gameserver build command was also
  wrong twice — it tagged `rpg-mmo/gameserver:dev` (the deleted Go server) with context
  `../gameserver-dotnet` instead of `..`.
- **Corrected a false comment in `docker-compose.yml`** claiming the C# arg parser only matches
  space-separated flags. `GameServer/Program.cs GetArg` handles `--addr=:9000` too.

### Changed (earlier in this Unreleased cycle)
- **`agones/fleet-map-dotnet-dev.yaml` now sets `health.disabled: true`** (ADR-14 decision 4).
  The flag stays, but **the reason recorded here has been superseded** — it said the C# Agones
  SDK is `NoopAgonesSdk`, which stopped being true when `62131f5` landed `HttpAgonesSdk`. See
  the health entry above for the reason that is currently true. Left in place rather than
  edited away, because "the changelog said the SDK is a no-op" is what sends someone looking
  for a no-op that is not there. `initialDelaySeconds`/`periodSeconds`/`failureThreshold` are
  kept: the Agones v1 Fleet `health` block accepts all four fields independently (verified
  against CRD `fleets.agones.dev`), so the timings stay in the file and are inert while
  `disabled` is set.
  Removing the flag is ADR-14 stage 4 — after `HttpAgonesSdk` lands and the pod is shown to
  stay Ready over a sustained run, and not before.
- **The four Go-image fleet manifests are marked ⚠️ SUPERSEDED rather than deleted**:
  `fleet-map.yaml`, `fleet-map-dev.yaml`, `fleet-dungeon.yaml`, `fleet-dungeon-dev.yaml`. Their
  images come from `backend/gameserver/`, deleted in `670a803`, and `docker/Dockerfile.gameserver`
  went with it, so `rpg-mmo/gameserver:dev` cannot even be rebuilt. They are kept because the
  `docker-desktop` cluster is *still running* `map-servers-dev` and `dungeon-servers-dev` from
  those files; deleting the manifests would leave live fleets with no source describing them.
  Deletion belongs to ADR-14 stage 8, together with retiring the running fleets.
  `autoscaler.yaml`, `autoscaler-dev.yaml` and `allocation-dev.yaml` gained notes recording that
  they still select those superseded fleets, not the C# one.
- **`docs/K3S.md`** gained a "Which fleet is real" section: what the fleets are for, why the
  dotnet fleet's health is disabled, and the order in which Agones becomes real (SDK →
  deploy the dotnet fleet → prove no restart loop → `ALLOCATOR=agones` → `ALLOCATED` off 0).
  The manifest table now lists `fleet-map-dotnet-dev.yaml` and flags the superseded files.

  **Follow-up, needs a human and is not part of this change:**
  `kubectl -n rpg-realtime delete fleet map-servers-dev dungeon-servers-dev`. Both are Ready,
  13 days old, `ALLOCATED 0`, running deleted source. Nothing here was applied to any cluster.

### Fixed
- **`docs/K3S.md` "Images" told you to build with a Dockerfile that no longer exists.** The
  build command and the k3d/k3s import rows referenced `docker/Dockerfile.gameserver` and
  `rpg-mmo/gameserver:dev`; both now use `Dockerfile.gameserver-dotnet` /
  `rpg-mmo/gameserver-dotnet:dev`. The "Reality-pass applied to the fleets" bullets about
  SDK-driven health are labelled as describing the Go fleets, since they are false for the C#
  one.
- **The post-deploy smoke test dialed default ports, not the environment's published
  ones.** Production is the first environment to move off the default port numbers. Its
  deploy succeeded and the stack was healthy, yet `Post-deploy smoke test` failed on its
  very first step. Two addresses were wrong, both in the same way:
  - `NAKAMA_URL` was never written into the generated `deploy/.env`, so the smoke test fell
    back to its own `DefaultNakamaURL` of `http://localhost:7350` while production
    publishes Nakama on `NAKAMA_HTTP_PORT=7360`. Nothing listens on 7350 there.
  - `GATEWAY_ADDR` in `deploy/.env` is the address the gateway listens on *inside* its
    container (`:8000`). The published port is `GATEWAY_CONTAINER_PORT`, which production
    sets to `8010`, so the gateway hop would have failed next.

  Both are now exported in the `post-deploy-smoke` step *after* it sources `deploy/.env`,
  derived from `NAKAMA_HTTP_PORT` and `GATEWAY_CONTAINER_PORT`. Overriding in the step
  rather than in the generated file matters twice over: `GATEWAY_ADDR` also feeds the
  derivation of `GATEWAY_CONTAINER_PORT` and must keep naming the port the container's
  hardcoded `--addr=:8000` binds, and a host-mode game server inherits `deploy/.env`,
  where `NAKAMA_URL` being unset is precisely what disables its Nakama S2S integration.

  Why this survived two environments: dev and staging pass only because their ports happen
  to equal the smoke test's own defaults, so the whole class of bug is invisible until an
  environment moves off them. The deploy job's healthcheck could not catch it either — it
  probes the *metrics* ports, which were already forwarded per-environment, so it reports
  green while the client-facing path is unreachable. The game-server hop needed no fix: the
  smoke test follows `EnterWorldResponse.ServerAddr`, i.e. `GAMESERVER_PUBLIC_ADDR`, which
  the "Write environment file" step already validates.

### Fixed
- **A brand-new environment could never complete its first deploy.** Schema migrations ran
  in `db-migrate`, which is ahead of `deploy` in the job graph. On an environment that has
  never been deployed the database does not exist yet, so `--migrate-only` failed on
  connect, `deploy` was gated on that migration, and `deploy` is the only job that would
  have created the database it was waiting for. The first production deploy failed exactly
  that way — `Failed to connect to 127.0.0.1:5443` — after having already pushed its images
  to GHCR.

  The ordering that put migrations first was protecting something real: the schema must be
  migrated before any new binary serves traffic. That is kept. `deploy` now brings up the
  **data tier alone** (postgres, redis, nakama — no `realtime` profile), runs the
  migrations against it, and only then starts the gateway and game server.

  Two details in the data-tier step are deliberate. It omits `--remove-orphans` and the
  `realtime` profile, so it cannot disturb a running gateway or game server while the
  schema changes. And it waits on `pg_isready` rather than on compose reporting the
  container started — on a first deploy postgres still has an empty data directory to
  initialise, and "container running" is not "accepting connections".

  `db-migrate` is now backup-only and its display name says so. Its job id is unchanged
  because `deploy` depends on it, and the pre-deploy dump is still what gates the deploy.

- **Two environments on one runner could not coexist, and the failure was silent.**
  `docker-compose.yml` already parameterises every container name
  (`COMPOSE_NAME_PREFIX`) and every published port for exactly this case — its header
  documents running "a SECOND, isolated stack beside a live one" — but `cd.yml` never
  forwarded those variables into the `.env` it generates. The consequences, all of which
  applied to `dev`, `staging` and `production` simultaneously because the sole runner
  carries all three labels:
  - Container names were always `rpg-*`, so a deploy **replaced the other environment's
    containers** rather than standing beside them. Setting a different `RPG_DEPLOY_DIR`
    did not help: the directory changed, the container names did not.
  - `postgres`, `postgres-game`, `redis` and `nakama` published on fixed ports
    underneath, so even distinct container names would have collided on binding.
  - The compose **project** was fixed, so two environments shared one network and one set
    of named volumes — meaning shared postgres and redis *data*. Worse than the name
    collision, because nothing reports it until the data is wrong.
  - `backup.sh` / `redis-backup.sh` resolve containers from `META_CONTAINER`,
    `GAME_CONTAINER` and `REDIS_CONTAINER`, which CD also never set. A prefixed
    environment would have dumped **another environment's** databases and reported
    success — and the migration that dump exists to protect would then run with no
    usable checkpoint. Wrong target, green result.

  `cd.yml` now forwards `COMPOSE_NAME_PREFIX`, `COMPOSE_PROJECT_NAME`, the postgres,
  redis and nakama ports, and the three backup container names. **Every default
  reproduces the value in use today**, so an environment that sets none of them behaves
  exactly as before — importantly including `COMPOSE_PROJECT_NAME`, whose default is the
  compose file's own `name:`; renaming a live project would orphan its containers and the
  volumes holding their data.
- **GHCR registry path changed from `ghcr.io/dycuong03/` to `ghcr.io/cuvara/`** in
  `cd.yml` and all deploy docs. The personal account registry returned `permission_denied`
  on production deploys; the org registry matches the repo ownership.
- **Production environment variables provisioned.** Added `GAMESERVER_PUBLIC_ADDR`,
  `GAMESERVER_CONTAINER_PORT`, `GATEWAY_CONTAINER_PORT`, and `REDIS_PASSWORD` to both
  staging and production GitHub environments. `GAMESERVER_PUBLIC_ADDR` is a placeholder
  (`<VPS_PUBLIC_IP>:9200`) — replace when VPS is provisioned.

### Added
- **`workflow_dispatch` trigger on `publish-shared-gamelogic.yml`** — allows manual
  re-run of the Shared.GameLogic publish pipeline without a code change.

### Added
- **`stack.sh` — one command that brings the whole backend up locally.**
  Everything needed to bring up a stack a client can actually connect to
  existed, but it was six manual steps spread across two docs (copy `.env`,
  build the Nakama plugin, build two images, `up`, `up --profile realtime`, find
  the secrets), and nothing told you whether the game server had registered
  itself — the one condition that decides whether `MsgEnterWorld` can be
  answered at all.

  ```bash
  cd backend/deploy
  ./stack.sh up      # build every image + start everything + wait for the registry
  ./stack.sh check   # drive the full client flow through it (smoketest)
  ./stack.sh down    # stop (--wipe to drop the data volumes too)
  ```

  Also `health` (probes every health endpoint **and** reads
  `servers:map:<map_id>` out of Redis, so "the game server is invisible to the
  gateway" is a distinct, named failure rather than a mystery), `ps` and `logs`.
  `--no-build` skips the image builds.

  It is a shell script, not a Makefile target, because **`make` is not installed
  on this project's dev box**; the `flow-*` Make targets are thin wrappers so
  both spellings work, and nothing in the documented path requires `make`.

- **`stack.sh up --scratch`** — a second, fully isolated stack (own compose
  project, own container names `rpgs-*`, own volumes, every published port
  offset). Without it there is no way to test a compose change on a machine that
  already has a stack up, and the failure mode of trying is bad: compose
  **adopts and recreates** the running containers with your `.env`, printing a
  normal successful recreate while silently replacing someone else's
  environment. That happened once while building this, to the live dev stack;
  it was restored by re-running CD's compose file, and the isolation flag exists
  so it cannot happen again.

### Changed
- `docker-compose.yml`: `container_name` is now `${COMPOSE_NAME_PREFIX:-rpg}-*`
  and Nakama's four published ports are env-driven
  (`NAKAMA_{GRPC,HTTP,CONSOLE,METRICS}_PORT`). Defaults are unchanged, so every
  existing command, script and CD path behaves exactly as before; this only
  makes an isolated second stack expressible.

### Fixed
- **CD generated a hostless `GAMESERVER_PUBLIC_ADDR`, silently reintroducing the
  bug it was supposed to deploy the fix for.** `cd.yml`'s env-file generator
  defaulted the value to `:${GAMESERVER_CONTAINER_PORT}` whenever
  `vars.GAMESERVER_PUBLIC_ADDR` was unset, on the same false premise corrected
  elsewhere — that clients normalize a listen-style address to loopback. Only
  some do: the Go smoketest rewrites it, a C# `TcpClient` throws on it. The
  value reaches clients verbatim, so a hostless one fails two steps later, in
  the client, where nobody looks.
  This was not theoretical. A manual fix to the deployed artefact was overwritten
  by the next CD run, which put `:9200` back into the live registry; the only
  reason clients kept connecting was the defensive normalization on the client
  side, which was never meant to be load-bearing.
  The generator is now environment-aware and refuses to emit an undialable value:
  - **dev** — defaults to `127.0.0.1:<port>` with a `::notice::`. The dev box is
    the client's host, so loopback is correct there and nothing better can be
    inferred without knowing the operator's network. The notice names the case
    where it is wrong (a phone on the LAN) and how to override it.
  - **staging / production** — no default. An unset value is a hard `::error::`
    and the deploy fails, because loopback would tell every client to dial
    itself and would do so silently.
  - **any environment** — an explicitly set but hostless value is also rejected.
    The host list (`""`, `0.0.0.0`, `::`, `[::]`) matches `NormalizeDialAddr` in
    `backend/smoketest/smoke/helpers.go` so both ends agree on what counts as
    listen-style. Bracketed IPv6 (`[2001:db8::1]:9200`) passes through unchanged.
  Logic exercised across 11 input/environment combinations before landing.
  The compose default is deliberately left hostless: `127.0.0.1` would be wrong
  for a VPS, and the generator is the right place to make the decision because it
  is the only layer that knows which environment it is deploying to.
- **`GAMESERVER_PUBLIC_ADDR`'s comment documented the opposite of the actual
  contract.** It claimed a bare `":9200"` "is normalized by the client to
  127.0.0.1:9200, which is right for a local stack". That is not the contract:
  `GameServer/Program.cs` states the advertised address is handed to clients
  verbatim and so must be **dialable by the client**, and the repo's own
  integration test configures a host-qualified value and asserts it comes back
  unchanged (`backend/integration_test/selfreg_flow_test.go`). Only the Go
  smoketest rewrites listen-style addresses, and it does so defensively for
  arbitrary deploys — it is not a guarantee the protocol makes. Taking the old
  comment at face value cost real debugging time: a C# `TcpClient` throws on a
  hostless address where Go's `net.Dial` resolves it, so a Unity client failed
  the second hop against a stack that looked correct. The comment now states the
  real requirement (host-qualified whenever ports are published, bare `":port"`
  only for host mode) and flags that the default value below it is hostless.

### Fixed
- **Scratch/second-stack configuration passed through exported environment
  variables was silently ignored.** On this project's dev box `docker` is a
  shell shim to the Windows `docker.exe` (`docs/CICD.md` §4a), and WSL only
  forwards an environment variable to a Windows process when it is listed in
  `$WSLENV`. So `export COMPOSE_PROJECT_NAME=… ; docker compose up` reaches
  compose with the variable **unset** and operates on the default project —
  with no warning, and with output that looks like success. Compounding it, the
  compose file's top-level `name:` beats `COMPOSE_PROJECT_NAME` anyway.
  `stack.sh` therefore passes configuration with `--env-file` and `-p`, never
  through the environment. Documented in the runbook alongside the existing
  `$PWD` bind-mount trap, since it is the same class of WSL-interop bug.

- **`JOIN_TOKEN_SECRET` was never wired into any deployment path**, so both
  realtime containers crash-looped on startup: `rpg-gateway` and `rpg-gameserver`
  each logged `JOIN_TOKEN_SECRET is required but not set -- refusing to start`.
  The split secret landed in the binaries (#22) but no deploy config supplied it.
  Now plumbed through every path that already carried `JWT_SECRET`:
  - `docker-compose.yml` — added to the `gateway` and `gameserver-dotnet`
    services, both reading the same `${JOIN_TOKEN_SECRET}`.
  - `.env` / `.env.example` — new `JOIN_TOKEN_SECRET` entry with a dev default.
  - `k3s/setup-dev.sh` — new `join-token-secret` key in `rpg-realtime-secrets`.
  - `agones/fleet-{map,dungeon}.yaml` — `secretKeyRef` to that key, **not**
    `optional`, so a missing secret fails container creation instead of
    crash-looping. `fleet-map-dev.yaml`, `fleet-map-dotnet-dev.yaml` and
    `fleet-dungeon-dev.yaml` get the literal dev value.
  - `scripts/deploy-local.sh` — exported for host mode (the C# arg parser only
    matches space-separated flags, so `--jwt-secret=X` was always inert there).
  - `.github/workflows/cd.yml` and `scripts/setup-github-env.sh` — new required
    secret, rejected when it equals `JWT_SECRET`.
- **`ci-dotnet.yml` could hang for six hours and say nothing.** Since 2026-08-08
  three runs (two on `develop`, one on a PR) have had their `Test` step stop
  emitting output partway through and run until the 6-hour default job timeout
  cancelled them. The suite normally finishes in ~3 minutes.
  - Both jobs now carry `timeout-minutes` (20 test, 25 publish), so a hang costs
    minutes of runner time instead of hours.
  - `dotnet test` runs under `--blame-hang --blame-hang-timeout 8m`, which turns
    a hang into a **failure that names the hung test** and writes a
    `Sequence_*.xml` beside the results. Today a hang produces no `.trx` at all,
    so the artifact step reports "no files found" and the run tells you nothing
    about which test never returned.
  - The artifact upload now collects `Sequence_*.xml` too, and declares
    `if-no-files-found: warn` rather than relying on the default.
  - **It worked**: the next run failed in 9 minutes with a hang dump attached
    instead of going silent for six hours, and the dump named a live-locked
    `Connection.Dispose()` spinning on a `Connection.Close()` on its own stack.
    Root cause and fix are in the gameserver module's changelog. The test
    `--blame-hang` named was a bystander, as its own warning says it may be.

### Changed
- **G11 re-confirmed against `e3909d3`** — the one drill result that could not be
  trusted after #22 rewrote the auth path (rate limiting, split
  `JOIN_TOKEN_SECRET`, KCP encryption). Re-measured on the deployed stack:
  behaviour is unchanged. With Redis down the gateway still answers `MsgAuth`
  with **nothing at all** — the client burns its full 10.009s deadline, and the
  gateway emits **zero application-level log lines** for the entire outage.
  `DISASTER-RECOVERY.md` gains a dated re-confirmation section.
  - The gateway was verified to be on `--backend=redis` **before** the drill
    rather than after. G10 means an unset `REDIS_ADDR` silently selects the
    in-memory backend, which would have made the whole drill measure nothing
    while reporting cleanly.
  - New observation: the go-redis failure changes shape mid-outage, from
    `connect: connection refused` to `lookup redis: i/o timeout` — stopping the
    container removes its Docker DNS record. **G5 is worse than it reads**: the
    unbounded stall budget includes resolver timeouts, not just the 5s dial
    default.
  - The recovery timing from this run is recorded as an **upper bound of 18s, not
    a heal time** — Redis was back 18s before the first probe, so the entry was
    already present when first observed. The measured ~4s self-heal from the
    post-G1 re-run stands as the real figure; this run is not a better one.
- **Retracted the 150-player ceiling from the deploy module's docs.**
  `deploy/CLAUDE.md` and `docs/README.md` still stated the per-game-server
  ceiling "IS measured: 150 players, bottleneck = snapshot JSON serialization".
  Both halves are now false — the figure predates Protobuf, the entity-type enum
  and id interning, which removed 81% of the wire and with it the constraint that
  produced 150. The root `CLAUDE.md` and ADR-7 had already been corrected; this
  module had not, and `deploy/CLAUDE.md` is loaded into agent context, so it was
  actively re-seeding a retracted number.
  - Both files now lead with the figure worth planning on — **45.9 KB/s per
    client at 200 players**, inside ADR-7's mobile threshold, reproduced to 0.3%
    — and state plainly that **the player ceiling is unknown and not measurable
    on the current hardware**, with ADR-7 item 6 named as the ⛔ blocker.
  - The "Game servers @ 150" column is **removed, not updated**. Every value in
    it was tier CCU divided by the retracted figure: arithmetic on a number that
    no longer exists, wearing the confidence of a measurement.
  - `GAMESERVER_CAPACITY=100` is re-described as a **policy limit rather than
    headroom against a measured ceiling** — there is no measured ceiling for it
    to have headroom against.

### Added
- `.env.example` now sets `GAME_DB_URL` instead of only mentioning it in a comment.
  Host-side tools read it — `bin/smoketest` (whose new `gamestate_*` persistence
  checks SKIP without it) and `gameserver-dotnet --migrate-only`. The gameserver
  *container* is unaffected: `docker-compose.yml:238` builds its own DSN from the
  `POSTGRES_GAME_*` values and points at `postgres-game:5432`, and nothing in
  compose substitutes `${GAME_DB_URL}`, so the new value cannot leak into it.

### Removed
- **The `GAMESERVER_METRICS_ADDR=gameserver-dotnet:9101` workaround — deleted.**
  The C# metrics endpoint was pinned to the compose service name because
  `METRICS_ADDR=:9101` produced `http://+:9101/`, which OpenTelemetry's
  `PrometheusHttpListener` pushed through `UriBuilder` — and `UriBuilder` rejects
  the HttpListener wildcards `+`/`*`, so the endpoint never started on any
  platform. `MetricsEndpoint.cs` now rewrites the listener prefix in
  `ConfigureHttpListener` (runs before `Start`), so the wildcard binds for real
  and the deploy-side workaround is dead weight. Reverted to `:9101` in
  `docker-compose.yml`, `.env.example`, `cd.yml` and `scripts/setup-github-env.sh`.
  - Visible effect: the host-mode `gameserver` scrape target
    (`host.docker.internal:9101`) has been **DOWN with a 404 since it was added**
    — it is now **UP**. Both game server targets read UP together for the first
    time.
  - `curl http://127.0.0.1:9101/metrics` from the host now returns `gameserver_*`
    series with **no `Host:` header**. The header requirement was the symptom;
    its disappearance is the proof.
  - CD's post-deploy `probe gameserver` no longer passes a Host header. If that
    probe ever 404s again the wildcard bind has regressed — fix
    `MetricsEndpoint.cs`, do **not** re-pin `GAMESERVER_METRICS_ADDR` to a name.
  - Docs de-workarounded: `MONITORING.md` (section rewritten, bug kept as a
    historical note), `CICD.md` (stale limitation dropped), `VPS-SETUP.md`,
    `RUNBOOK-local-dev.md`, `monitoring/prometheus.yaml`.
- **`scripts/register-gameserver.sh` — deleted.** Its own header said "Delete this
  script the day the C# server registers itself"; that day is here. The C# game
  server now writes, refreshes and removes its own registry entry
  (`gameserver-dotnet/GameServer/Registry/`). The script wrote the entry **once** at
  deploy time with `REGISTRY_TTL=3600` and nothing refreshed it, which is why a Redis
  wipe left every map unjoinable until a human re-ran it (G1), and why a crashed
  server kept black-holing joins for up to an hour (G2). Both gaps are closed.
  - `scripts/deploy-local.sh` no longer calls it, and now exports `REDIS_ADDR`,
    `REDIS_PASSWORD` and `GAMESERVER_PUBLIC_ADDR` so the server it starts can
    self-register.
  - `.github/workflows/cd.yml` no longer bundles, installs or invokes it; the
    "Register the game server in Redis" step is gone from containers mode.

### Changed
- `docker-compose.yml`: `REDIS_ADDR` for the gameserver is no longer a
  set-for-the-future no-op — the server reads it and self-registers. Added
  **`GAMESERVER_PUBLIC_ADDR`**, defaulting to `:${GAMESERVER_CONTAINER_PORT:-9200}`:
  the container listens on `:9000` but is published on 9200, and the gateway hands
  this value to clients verbatim, so it must be the PUBLISHED address. On a VPS set
  it to `<public-host>:<port>`.
- Docs updated to match: `DISASTER-RECOVERY.md` (G1 and G2 marked FIXED, the
  "step people forget" after a Redis restore is gone, replica advice reframed),
  `CICD.md` §2b, `RUNBOOK-local-dev.md`, `DATABASE.md`, `VPS-SETUP.md`,
  `docs/README.md`, plus `backend/docs/ARCHITECTURE-DECISIONS.md` (registry no
  longer has a shell-script writer) and `backend/docs/CORE_FLOW.md`.

### Added
- **`docs/CICD.md` §4a — the `dev` runner's `docker` shim is now documented.**
  It was undocumented tribal knowledge that would baffle anyone debugging a
  failed dev deploy, because it is invisible from every workflow file. Docker
  Desktop's WSL integration is disabled for this distro, so `/usr/bin/docker`
  points at a dead `/var/run/docker.sock` (`curl --unix-socket` → `curl: (56)`),
  and `/usr/local/bin/docker` is a two-line `exec docker.exe "$@"` shim that
  wins because the runner's frozen `~/actions-runner/.path` lists
  `/usr/local/bin` before `/usr/bin`. A CD deploy failed on exactly this after
  a reboot, before the shim existed.
  Documented with it: the path-translation rule the shim forces, which turns out
  to be **narrower and more dangerous than "keep paths cwd-relative"**.
  `docker.exe` does not reject Linux absolute paths, it resolves them against
  the current drive — loudly for `-f`
  (`open E:\mnt\e\…: The system cannot find the path specified`) but **silently
  for bind mounts**: `-v /mnt/e/…:/x` exits 0 with `/x` mounted **empty**,
  because Docker Desktop creates the nonexistent `E:\mnt\e\…` and mounts that.
  **`$PWD` is absolute and therefore affected** — `-v "$PWD:/x"` silently mounts
  nothing while `-v ".:/x"` works. Audited: nothing in the repo trips this
  today (compose bind mounts are relative, the four `db/` scripts use named
  volumes and `docker exec` stdio, `build-all.sh` and the `db/` scripts carry a
  `detect_docker()` fallback). Verified live rather than by reading — the
  prometheus/dashboard/`nakama.so` mounts are all non-empty inside the running
  containers.
- **`docs/CICD.md` §4b — recommendation on enabling WSL integration: not now**,
  with the evidence and a rollback. The only real benefit is removing the silent
  empty-mount landmine, which is latent, not live. Speed is not an argument
  (`docker.exe` measured at ~85 ms/invocation vs ~25 ms native — seconds per CD
  run), and bind-mount throughput is unchanged because the repo and
  `$RPG_DEPLOY_DIR` both sit on `/mnt/e`. Most importantly the toggle **alone
  changes nothing**: `/usr/local/bin` precedes `/usr/bin` in the runner's frozen
  `.path`, so the shim keeps shadowing the native CLI — switching is a two-step
  change (flip the toggle *and* remove the shim), and doing only the first looks
  like the toggle "did not work". Documented switch procedure verifies the
  socket *before* the shim is retired, since removing it with the toggle off
  leaves the runner with no working `docker` at all. The shim stays as the
  rollback.
- `docs/RUNBOOK-local-dev.md`: cross-reference to §4a and the `.` vs `$PWD`
  bind-mount rule.

### Fixed
- **`docs/DISASTER-RECOVERY.md` provenance note was wrong.** The drill writeup
  claimed there is no `$RPG_DEPLOY_DIR/COMMIT` on this host. There is — at
  `/mnt/e/rpg-mmo-deploy/COMMIT`, because `vars.RPG_DEPLOY_DIR` is
  `/mnt/e/rpg-mmo-deploy` and only the `/opt/rpg-mmo` default was checked. Both
  sources agree on `4c4c58a` for the drill window (`COMMIT` was rewritten to
  `184a779` at 10:19 UTC, after the drill ended at 10:11), so **no measured
  value changes** — only the note. Corrected in place, with the correction
  called out rather than quietly rewritten.
- **PRs into `develop` ran no CI at all.** `ci.yml` listed only
  `[main, master]` under `pull_request`, but every feature branch PRs into
  `develop`, so `gh pr checks <n>` answered "no checks reported" — which reads
  like a passing PR. Go changes have been merging into `develop` with zero
  automated validation for the life of the project. Added `develop` and
  `staging` to the `push` and `pull_request` branch lists of both `ci.yml` and
  `ci-dotnet.yml`.
- Removed the `paths:` filter from the `pull_request` trigger of both CI
  workflows. A filtered-out workflow does not run, and GitHub then reports the
  PR as having no checks — the same silent-pass failure mode, in a
  harder-to-spot form, plus a permanent block if a required status check is
  ever added to branch protection. Every PR into a protected branch now runs
  the full suite; the `push` triggers keep their filters. Documented in
  `docs/CICD.md` §6b along with the honest limit that a green `ci-dotnet.yml`
  on a Go-side wire change proves only that C# still builds — real wire-compat
  coverage needs the `backend/integration_test` E2E suite, which runs today
  only in `cd.yml` on push, i.e. after merge.
- **`db/redis-restore.sh --mode live` restored nothing and exited 0** — found by
  running the Redis failure drill, which is the first time either Redis script
  had been executed against a live stack. Feeding it a freshly-taken, freshly-
  rehearsed 5-key RDB wiped `rpg-redis` and brought it back with `DBSIZE 0`,
  printing `restored dataset: 0 keys` followed by `done`.
  Root cause: deleting `appendonlydir` before injecting the RDB is necessary but
  **not sufficient**. With `--appendonly yes` and no AOF manifest on disk, Redis
  7 does not fall back to `dump.rdb` — it initialises an empty dataset and
  writes a fresh AOF base from it (`Server initialized` → `Creating AOF base
  file`, with no `Done loading RDB` line). Not a permissions or path problem;
  Redis simply never opens the RDB. Same reason the Redis manual says to enable
  AOF via a runtime `CONFIG SET`, not by restarting into it.
  The scratch-mode rehearsal could never have caught this: it starts its
  throwaway container with `--appendonly no`, so it exercised a different Redis
  startup path than production. A green rehearsal was evidence about the file,
  never about the restore.
  Fix: `--mode live` now runs a short-lived **seed** container over the live
  volume with `--appendonly no` (which does load the RDB), issues `CONFIG SET
  appendonly yes` so Redis rewrites `appendonlydir` from the loaded dataset,
  waits for `aof_rewrite_in_progress:0` + `aof_last_bgrewrite_status:ok`, shuts
  it down, and only then starts the real container. A hard verification gate
  compares the live key count against the seed's and fails the script on
  mismatch — the old failure was silent, and the silence is what made it
  dangerous. Verified by using the fixed script to recover the stack from a
  deliberately emptied registry: 5 keys back, `SMOKE=PASS`, 8.5s.

### Changed
- **`docs/DISASTER-RECOVERY.md` — the Redis failure drill was executed** (2026-08-06,
  10:03–10:11 UTC, deployed commit `4c4c58a`, recorded from the image tag shared
  by `rpg-gateway` and `rpg-gameserver` since this is a compose host with no
  `$RPG_DEPLOY_DIR/COMMIT`). "Measured results" replaces the placeholder with
  timings, pasted evidence, and an explicit split between what was observed from
  a **natural** event (a container stop; a registration TTL expiring on its own)
  and what required a **forced `DEL`**. The estimate table is left unedited so
  the estimate-vs-reality delta stays visible.
  Headline numbers, all measured: clean Redis restart → verified joinable in
  **2.3s**, RPO 0 (AOF replayed, TTLs preserved absolutely, consumer groups
  intact, no `NOGROUP` loop). In-progress gameplay is untouched — a client held
  **286 snapshots across a 58s Redis outage**. Registry deleted → world
  unjoinable, polled for 70s with no self-recovery: **G1 is now measured, not
  inferred**. Deliberately a pre-G1 baseline; the doc says so and says which row
  should change when self-registration lands.
  Two new gaps filed from the drill: **G11** — with Redis down the gateway sends
  *no* `MsgAuth` response at all (the estimate said it would reject with
  `MsgAuthResp{OK:false}`); clients hang to their own timeout and the gateway
  logs nothing but go-redis pool chatter. **G12** — `servers:map:*` index sets
  carry no TTL while `servers:id:*` hashes do, leaving orphan members; bounded,
  since the gateway `SREM`s them on lookup, but it leaks for maps nobody queries.
  Drill cadence updated: a monthly scratch rehearsal is explicitly *not*
  sufficient, because that is exactly how a completely broken `--mode live`
  survived review.

### Added
- **`db/redis-backup.sh` / `db/redis-restore.sh`** — Redis now has the same
  backup story PostgreSQL has. Redis is a system of record here (server
  registry + event stream, ADR-4), so losing it is not a cache miss.
  `redis-backup.sh` issues `BGSAVE`, waits for `LASTSAVE` to advance, asserts
  `rdb_last_bgsave_status=ok`, streams `/data/dump.rdb` out through
  `docker exec cat` (no `docker cp`: docker.exe rejects absolute `/mnt/*`
  paths), verifies the `REDIS` magic with the same sync+retry the PG backup
  needs on WSL drvfs, then prunes to `--keep`. `redis-restore.sh` defaults to
  a **scratch container** rehearsal on a disposable volume and only touches the
  live instance with `--mode live --yes`. Both modes delete
  `appendonlydir`/`appendonly.aof` before injecting the RDB — with
  `--appendonly yes` Redis prefers the AOF at startup, so the obvious
  "drop dump.rdb in place" restore silently restores nothing.
- **`docs/DISASTER-RECOVERY.md`** — per-dependency blast radius (Redis, meta PG,
  game PG, Nakama, gateway, game server, lgtm): what in-progress players
  experience vs what new logins experience, recovery commands, RTO/RPO, the
  Redis durability config with the commands to verify it is actually in effect,
  a repeatable Redis failure-drill procedure, ten filed code gaps with
  `file:line` evidence, and the replica → Sentinel upgrade path per tier.
  Headline finding: **nothing in the running code ever registers a game
  server** — `scripts/register-gameserver.sh` writes the entry once at deploy
  time with a 3600s TTL and nothing heartbeats it, so any Redis data loss makes
  every map permanently unjoinable until a human re-runs that script.
  The failure drill itself is **not yet measured** (Docker Desktop was paused
  for the whole window); the expectations table is marked estimated-from-code
  and the doc reserves a section for the measured numbers.
  *(Superseded within this same Unreleased block: the drill was executed on
  2026-08-06 — see "Changed" above. Two of the estimated rows turned out wrong.)*

### Changed
- `cd.yml`: the `db-migrate` job now also takes a Redis checkpoint
  (`redis-backup.sh --skip-missing`) alongside the two `pg_dump`s, and the
  bundle ships `deploy/db/redis-backup.sh` + `deploy/db/redis-restore.sh` so
  the scripts exist on the deploy target. The Redis step is **non-fatal**
  (`|| echo "::warning::…"`) while the PostgreSQL dumps stay fatal: the PG dump
  gates a schema migration and deploying past a failed one risks unrecoverable
  data, whereas Redis holds only transient or reconstructible state (ADR-4), so
  a missing Redis checkpoint must never block a deploy.
- `docs/DATABASE.md`, `docs/README.md`: cross-reference the new Redis
  backup/restore pair and the disaster-recovery runbook.

### Fixed
- backup.sh verification flaked on WSL drvfs (/mnt/*) — a dump read
  immediately after write could appear truncated. Verification now syncs and
  retries up to 3 times before declaring the archive unreadable.

### Added
- **`docs/VPS-SETUP.md`** — the canonical, zero-prior-context runbook for
  bringing a new machine online as a deploy target: prerequisites and where to
  get a runner registration token, the one bootstrap command with its full flag
  reference, the **complete** secret + variable catalogue per environment
  (verified to match `cd.yml` exactly — every `secrets.*` and `vars.*` the
  workflow reads is documented, and nothing documented is stale), first deploy
  job-by-job with the resulting `$RPG_DEPLOY_DIR` layout, a verification
  checklist, how to move an environment between machines, and troubleshooting
  for the traps actually hit (runner post-job cleanup vs `RUNNER_TRACKING_ID`,
  concurrency cancellation, GHCR packages private by default, ufw vs Docker's
  `DOCKER-USER` chain, the named-prefix metrics 404).
- **`scripts/setup-github-env.sh`** — creates a GitHub Environment and populates
  every secret and variable `cd.yml` reads. Secrets come from flags, the
  environment, an interactive hidden prompt, or `--generate`, and are passed to
  `gh` on stdin so they never appear in argv. `production` (or `--strict`)
  enforces >= 32 characters and rejects placeholder values (`dev-secret`,
  `localdev`, `password`, `changeme`, `defaultkey`, ...). `--dry-run` prints
  every `gh` command without executing it.

### Changed
- `docs/CICD.md` no longer duplicates setup instructions that now live in
  `VPS-SETUP.md`: §2c (bootstrap), §4 (runner setup) and §8 (moving to a VPS)
  became pointers, and §5 keeps only how the pipeline *treats* secrets
  (required-checks, `umask 077` handling, environment-vs-repo scoping) instead
  of a second copy of the catalogue that would drift. §4 retains the host-mode
  systemd units, which are pipeline behaviour rather than machine setup.
- Root `README.md` gained a **Deploy** section linking `VPS-SETUP.md` as the
  entry point, with the two-command summary.

### Fixed
- Redis now starts with an explicit `--maxmemory-policy noeviction`. This Redis is
  a system of record for the server registry and the event stream, not a cache:
  evicting a registry hash silently drops a live game server out of matchmaking,
  and trimming a stream drops unacked cross-server events. `noeviction` was already
  the Redis default, so behaviour is unchanged — the point is that adding a
  `--maxmemory` limit later can no longer silently turn this into an LRU cache.
  See `backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-4.

### Changed
- Tier cost/CCU tables in `CLAUDE.md` and `docs/README.md` marked as unbenchmarked
  estimates (ADR-7)

### Added
- **Numbered database migrations** for the game-state DB.
  `db/migrations/gamestate/001_init.sql` holds the current schema; every future
  change is a new numbered file. The gameserver applies them transactionally,
  in order, exactly once, with checksum verification of anything already applied
  (see `backend/gameserver-dotnet` CHANGELOG for the runner). The Nakama meta DB
  is untouched — it migrates itself.
- **`db/backup.sh`** — `pg_dump -Fc` of both instances through `docker exec`,
  timestamped into `$BACKUP_DIR` (default `/var/backups/rpg-mmo`) with
  per-database retention (`--keep`, default 7). Every dump is verified with
  `pg_restore --list` and only then renamed off `.partial`, so a corrupt or
  interrupted run never leaves a file that looks like a usable backup.
  `--skip-missing` makes absent containers a warning instead of a failure.
- **`db/restore.sh`** — restores an archive into the live database or, with
  `--target`, into a scratch database so restores can be rehearsed without
  risking live data. Refuses to run without `--yes`, verifies the archive first,
  and prints per-table row counts afterwards.
- **`db-migrate` CD job** between `bundle` and `deploy`: backs up both databases,
  then runs `gameserver-dotnet --migrate-only` against `GAME_DB_URL`. `deploy`
  now depends on it, so a failed migration stops the rollout with the previous
  version still serving. New environment settings: `BACKUP_DIR`, `BACKUP_KEEP`.
- **`docs/DATABASE.md`** — migration workflow (how to add `002_*.sql`, the
  backward-compatibility rule that CD's migrate-before-deploy ordering implies),
  backup/restore usage, and a disaster-recovery runbook covering game-state loss,
  meta loss, a migration that fails mid-deploy, and checksum drift.

### Changed
- `db/init-gamestate.sql` is now documented as a **first-boot seed only** — schema
  changes go into numbered migrations. Its content is unchanged; the header was
  rewritten (and mirrored into the orphaned `shared/storage/pgstore/schema.sql`,
  which a Go test byte-compares against it).
- Bundle validation now also requires `db/migrations/gamestate/001_init.sql`,
  `db/backup.sh` and `db/restore.sh`.

- **Full-docker deploy mode (`vars.DEPLOY_MODE=containers`)** — the `deploy` job
  can now run the realtime services as containers instead of host binaries.
  Same secrets, same ports, same smoke test; the switch is one environment
  variable and is reversible.
  - New steps, all gated on the mode: stop host-mode services (so they release
    the ports), build `rpg-mmo/{gateway,gameserver-dotnet}:<sha>` **on the
    runner** from `docker/Dockerfile.{gateway,gameserver-dotnet}`, bring up the
    compose `realtime` profile alongside `monitoring`, register the game server,
    then probe `/healthz` on both metrics ports plus TCP on both game ports.
    Host mode keeps `deploy-local.sh restart` + `health` untouched.
  - Images are built on the target, not pulled: dev/staging have no registry
    credentials. `build-images` (GHCR) remains the production/k8s path.
  - `deploy` now checks out the repo (needed for the image build) and outputs
    `deploy_mode`; the pipeline summary reports it.
  - New environment variables: `DEPLOY_MODE`, `GATEWAY_CONTAINER_PORT`,
    `GAMESERVER_CONTAINER_PORT`, `GATEWAY_METRICS_PORT`,
    `GAMESERVER_METRICS_PORT`, `GAMESERVER_METRICS_ADDR`,
    `GAMESERVER_PUBLIC_ADDR`. The container ports default to the ports
    `GATEWAY_ADDR` / `GAMESERVER_ADDR` already name, so `:8000` / `:9200` hold
    in either mode.
- **`scripts/bootstrap-vps.sh`** — idempotent one-command VPS preparation for
  Ubuntu 22.04/24.04: Docker CE + compose plugin from the official apt repo, a
  deploy user and directory, a GitHub Actions runner registered and installed as
  a systemd service, and a ufw policy (SSH + game ports tcp/udp open, Grafana
  denied with an `--admin-ip` allowlist option and a matching `DOCKER-USER`
  rule, because Docker's iptables rules bypass ufw). `--dry-run` prints every
  action without executing it.
- **`scripts/register-gameserver.sh`** — writes the game server's Redis registry
  entry (`servers:id:*` / `servers:map:*`), extracted from `deploy-local.sh` so
  both deploy modes share one implementation. `GAMESERVER_PUBLIC_ADDR` is the
  address handed to clients — the single value that must change on a VPS.
- `docs/CICD.md`: §2b (register-gameserver.sh), §2c (bootstrap-vps.sh), §3b
  (deploy modes) and §8 "Moving to a VPS — what actually changes", a single
  table whose punchline is that no code changes.

### Changed
- `docker-compose.yml`: the `realtime` profile now holds the gateway **and** the
  C# game server (`container_name: rpg-gameserver`, published on
  `GAMESERVER_CONTAINER_PORT`, default 9200, plus its metrics port). Both are
  parameterized so CD can hand them the canonical ports.
- `Dockerfile.gameserver-dotnet` documents the metrics port with `EXPOSE 9101`.
- `deploy-local.sh` delegates registry writes to `register-gameserver.sh`.
- `bundle` ships `register-gameserver.sh` and asserts both scripts are present.

### Fixed
- The C# game server's env var names in compose were wrong (`MAP_ID` /
  `SERVER_ID`); the code reads `GAMESERVER_MAP_ID` / `GAMESERVER_ID`, so those
  settings were silently ignored. The `command:` array was also using
  `--flag=value`, which that server's arg parser does not match — configuration
  now goes through the environment, which works either way.
- Removed the dead `gameserver` compose service, which still referenced the
  deleted Go module's `rpg-mmo/gameserver:dev` image.

- CD deployed monitoring config changes without applying them: Prometheus and
  Grafana read their bind-mounted files only at container start, and
  `docker compose up -d` does not recreate a container just because a mounted
  file changed. The deploy job now hashes `deploy/monitoring/` before and after
  the sync and restarts `lgtm` when it differs.
- Game server metrics were reaching Prometheus under **dotted** OpenTelemetry
  names (`gameserver.players.online`), because Prometheus 3 negotiates UTF-8
  metric names and the C# exporter then serves the raw instrument names. Every
  "RPG Gameplay" panel queried the underscore form and returned *No data* while
  the scrape target read UP. `monitoring/prometheus.yaml` now pins
  `metric_name_escaping_scheme: underscores` on both game server jobs.

### Known issues (not fixed here — owned by `agent-gameserver-dotnet`)
- The C# metrics endpoint **cannot bind a wildcard**: `METRICS_ADDR=:9101`
  produces `http://+:9101/`, which OpenTelemetry's `PrometheusHttpListener`
  rejects (`UriFormatException: Invalid URI: The hostname could not be
  parsed`), so `/metrics` and `/healthz` never start. This is why the host-mode
  `gameserver` scrape target has been DOWN. Containers mode works around it with
  a resolvable prefix (`GAMESERVER_METRICS_ADDR=gameserver-dotnet:9101`);
  documented in `docs/MONITORING.md`.

### Added
- **Monitoring now deploys through CD (VPS-ready)** — `cd.yml` brings the
  `monitoring` profile up on every environment; no hand-run `make monitoring-up`.
  - `bundle` stages `backend/deploy/monitoring/` **and** `backend/deploy/db/`
    into the artifact and asserts each mounted file exists. Previously only
    `docker-compose.yml` + `Makefile` + `.env.example` shipped, so a fresh host
    got empty *directories* where `prometheus.yaml` / `init-gamestate.sql` were
    expected — silently wrong config instead of a hard failure.
  - `deploy` installs those trees into `$RPG_DEPLOY_DIR/deploy/`, replacing the
    previous copies wholesale so deletions in git propagate.
  - Compose step runs `docker compose --profile monitoring up -d
    --remove-orphans`, gated on `vars.MONITORING_ENABLED != 'false'` (default
    ON). Disabling it removes the running `rpg-lgtm` rather than orphaning it.
  - Env-file step writes `MONITORING_ENABLED`, `OTEL_LGTM_VERSION`,
    `GRAFANA_USER/ADMIN_PASSWORD/PORT/BIND`, `PROMETHEUS_PORT/BIND`,
    `OTLP_GRPC_PORT/HTTP_PORT/BIND`. New **required** environment secret
    `GRAFANA_ADMIN_PASSWORD` (fails the deploy with `::error` when monitoring is
    enabled and it is unset).
- `scripts/deploy-local.sh health` curls Grafana `/api/health` on
  `GRAFANA_PORT`. Warn-only by design and skipped when `MONITORING_ENABLED=false`
  — observability is off the gameplay critical path, so a dead Grafana must not
  fail a deploy that put a healthy game stack on the box.
- `docs/MONITORING.md` §"Deploying to a VPS": per-environment secret/variable
  table, how staging/production get monitoring (set one secret), and firewall
  guidance — SSH tunnel, Caddy reverse proxy + TLS, ufw allowlist, plus the
  `DOCKER-USER` chain caveat (Docker's iptables rules bypass ufw `INPUT`).
  Guidance only; no proxy is implemented. Also documents the two Grafana gotchas
  found while verifying the deploy: the anonymous-admin default (above) and the
  fact that `GF_SECURITY_ADMIN_PASSWORD` is applied **only when Grafana creates
  the admin user** — rotating the secret against an existing `lgtm-data` volume
  silently keeps the old password, so the doc gives the drop-the-DB procedure
  (`grafana cli admin reset-admin-password` reports success but produces a hash
  that does not authenticate against this image).

### Fixed
- **Grafana was reachable as an anonymous org Admin.** `grafana/otel-lgtm`'s
  `run-grafana.sh` exports `GF_AUTH_ANONYMOUS_ENABLED=true` +
  `GF_AUTH_ANONYMOUS_ORG_ROLE=Admin` whenever the variable is *unset*, so the
  login page was decoration — verified live: `GET /api/org` returned 200 with no
  credentials. The `lgtm` service now always sets
  `GF_AUTH_ANONYMOUS_ENABLED: ${GRAFANA_ANONYMOUS:-false}`. Would have shipped
  an open admin console the moment Grafana was published on a VPS.

### Changed
- `lgtm` service port bindings are parameterised for VPS exposure control:
  Grafana `${GRAFANA_BIND:-0.0.0.0}`, while OTLP and the bundled Prometheus now
  default to `127.0.0.1` — both are completely unauthenticated and nothing
  off-box talks to them yet.
- Grafana admin password env renamed `GRAFANA_PASSWORD` → `GRAFANA_ADMIN_PASSWORD`
  (matches the CD secret name), default `admin` → `localdev` (matches the other
  dev defaults in `.env.example`). Updated in `docker-compose.yml`,
  `.env.example`, `Makefile` (`monitoring-up` banner) and `docs/MONITORING.md`.
  **Action:** update the key in any existing local `backend/deploy/.env`.
- `docs/CICD.md`: `GRAFANA_ADMIN_PASSWORD` added to the required-secrets table,
  new monitoring-variables table, deploy-dir layout lists `deploy/monitoring/`
  and `deploy/db/`.
- `monitoring` compose profile: one `grafana/otel-lgtm` container (Grafana +
  Prometheus + Loki + Tempo + Pyroscope + OTel Collector) on `${GRAFANA_PORT:-3000}`,
  `${PROMETHEUS_PORT:-9090}`, OTLP `${OTLP_GRPC_PORT:-4317}` / `${OTLP_HTTP_PORT:-4318}`,
  persisted in the `lgtm-data` volume. Replaces the hand-rolled Prometheus+Grafana
  pair — fewer moving parts and OTLP ingest is ready for traces/logs.
- `monitoring/prometheus.yaml` mounted over the image's own (its documented
  override point) with scrape jobs for nakama (`nakama:9100`), host-run gateway
  (`host.docker.internal:9102`) and C# gameserver (`host.docker.internal:9101`),
  plus the containerised `realtime` variants.
- Provisioned "RPG Gameplay" Grafana dashboard (`monitoring/dashboards/`): tick
  p99, players online, gateway connections, auth/enter-world failure ratio, save
  and allocation errors, scrape-target health.
- `make monitoring-up|monitoring-down|monitoring-logs|monitoring-targets`;
  `.env.example` gained `OTEL_LGTM_VERSION`, `GRAFANA_PORT`, `GRAFANA_USER`,
  `GRAFANA_PASSWORD`, `PROMETHEUS_PORT`, `OTLP_*_PORT`, `GATEWAY_METRICS_PORT`.
- `docs/MONITORING.md` — rationale, usage, dashboard guide, import-by-ID infra
  dashboards (1860 / 763 / 9628), Grafana Cloud (Alloy) and k3s
  (kube-prometheus-stack) graduation paths.

### Changed
- Containerised gateway (`--profile realtime`) exports metrics on `:9102`
  (`METRICS_ADDR`), published as `${GATEWAY_METRICS_PORT:-9102}`.

### Changed
- Removed `docker/Dockerfile.gameserver` (Go). Added
  `docker/Dockerfile.gameserver-dotnet` (C# .NET 10 NativeAOT multi-stage build:
  `dotnet/sdk:10.0` builder → `distroless/static-debian12:nonroot` runtime).
- `cd.yml` updated to build the C# gameserver image instead of the Go one.
- Added `ci-dotnet.yml` workflow for C# gameserver build + test.

### Changed
- Fleet manifests (`agones/fleet-map.yaml`, `fleet-dungeon.yaml`,
  `fleet-map-dev.yaml`, `fleet-dungeon-dev.yaml`) inject `POD_NAME` via the
  downward API (`fieldRef: metadata.name`). The gameserver uses it as its
  `--server-id`, so the id it registers equals the `gameServerName` the gateway
  receives from a `GameServerAllocation` and signs into the join token.

### Fixed
- k3s bootstrap hardening from the first live run on Docker Desktop Kubernetes:
  kubectl resolution now prefers the binary that actually has a kube context
  (WSL: Linux kubectl often has an empty kubeconfig while kubectl.exe holds
  docker-desktop); agones-system namespace is created before applying the
  pinned install.yaml; agones-sdk ServiceAccount + rolebinding are created in
  the GameServer namespace (Agones only pre-creates them in `default`).

### Added
- `k3s/setup-dev.sh` — idempotent dev-cluster bootstrap: resolves kubectl
  (Linux `kubectl` → `kubectl.exe` → Docker Desktop's bundled path), preflights
  the cluster, installs Agones **1.59.0** (pinned to `agones.dev/agones` in
  `gameserver/go.mod`) with `apply --server-side --force-conflicts` (the CRDs
  exceed the 262 kB client-side apply annotation), waits for `agones-system`
  Available *and* for the `agones.dev/v1` webhook to actually serve Fleets,
  applies namespaces + dev Secret/ConfigMap + fleets, then blocks until a
  `GameServer` reaches `Ready`. Flags: `--with-dungeon`, `--with-autoscaler`,
  `--prod-fleets`, `--skip-agones`.
- `k3s/teardown-dev.sh` — reverse order (autoscalers → fleets → stray
  GameServers → config → namespaces, `--all` also uninstalls Agones);
  `--fleets-only` keeps the namespaces.
- `k3s/lib.sh` — shared helpers covering the WSL2 quirks: kubectl resolution,
  `kube_apply_file`/`kube_delete_file` that always pipe local manifests through
  stdin (kubectl.exe cannot read Linux paths), fail-fast `require_cluster` that
  checks `current-context` before touching the network (an empty kubeconfig
  otherwise makes kubectl burn ~25 s retrying `localhost:8080`), `retry`/`wait_for`.
- `k3s/namespaces.yaml` — `rpg-realtime` / `rpg-meta` / `rpg-data`.
- `k3s/validate-manifests.py` — offline manifest validation. `kubectl apply
  --dry-run=client` cannot check a `Fleet` without a live API server, so this
  extracts each CRD's `openAPIV3Schema` from the pinned Agones `install.yaml`
  (cached under `~/.cache/rpg-mmo/`) and validates with `jsonschema`, translating
  OpenAPI-3.0-isms (`x-kubernetes-*`, `nullable`, boolean `exclusiveMinimum`).
- `agones/fleet-map-dev.yaml`, `agones/fleet-dungeon-dev.yaml` — dev variants
  using the local `rpg-mmo/gameserver:dev` image with
  `imagePullPolicy: IfNotPresent` (the ghcr.io image is not published yet),
  literal env, and **no external dependencies** (in-memory registry + player
  store) so they reach `Ready` on a bare laptop cluster.
- `agones/autoscaler-dev.yaml` (buffer 1, max 2) and `agones/allocation-dev.yaml`.
- `docs/K3S.md` — cluster-option comparison and why Docker Desktop Kubernetes
  was chosen over k3d/native k3s on this box, bootstrap/teardown usage, image
  import per cluster type, `host.docker.internal` wiring, offline validation and
  its limits, graduation path to a real k3s VPS (kubeconfig secret + CD job
  sketch), and a WSL2 troubleshooting table.
### Changed
- **CI/CD topology — two fat jobs split into single-purpose jobs.** `cd.yml`'s
  `build-test` (vet + test + build + plugin + images + bundle) and `deploy`
  (sync + env + compose + restart + smoke + summary) were monoliths where one
  slow or flaky step blocked everything and a failure told you nothing about
  *what* broke. New graph:
  `resolve` ∥ `test-shared` → {`test-gateway`, `test-gameserver`, `test-nakama`,
  `test-smoketest`} → `test-integration`; `build-{gateway,gameserver,smoketest}`
  and `build-plugin` each hang off their own module test; `build-images`
  (GHCR, production / `build_images=true` only) off the binary builds; `bundle`
  assembles the artifacts; `deploy` → `post-deploy-smoke` → `summary`
  (`if: always()`). Deploy step contents are unchanged; the smoke test and the
  summary are now their own jobs, so "deploy failed" and "the flow failed" are
  distinguishable. Job graph documented in `docs/CICD.md` §3.

### Added
- `.github/workflows/_go-module.yml` — reusable `workflow_call` workflow that
  runs checkout + `setup-go` (cache keyed on the module's own `go.sum` via
  `cache-dependency-path`) + `go vet` + `go test` + an optional build and
  artifact upload for **one** Go module. Inputs: `module_dir`, `go_version`,
  `cache_dependency_path`, `run_tests`, `test_flags`, `needs_docker`,
  `run_build`, `artifact_name`, `artifact_path`, `artifact_retention_days`.
  Both `ci.yml` and `cd.yml` call it, so the per-module recipe exists once and
  adding a module is one additive `uses:` block.
- `ci.yml` now covers `backend/nakama` and `backend/smoketest` (previously
  untested in CI), gained `workflow_dispatch`, a `ci-<ref>` concurrency group,
  `.github/workflows/**` in its path filter, and per-binary build jobs.
- CD artifact flow is now per-binary: `bin-{gateway,gameserver,smoketest}-<sha>`
  and `nakama-plugin-<sha>` are merged by the `bundle` job into
  `deploy-bundle-<sha>` (still `include-hidden-files: true` for `.env.example`).
- CD `deploy` now passes `GAME_DB_URL` (from the environment variable
  `vars.GAME_DB_URL`, default empty) into the generated `deploy/.env`, wiring
  the PostgreSQL game-state persistence into deployed gameservers. Empty keeps
  the in-memory player store. Because the gameserver opens the DSN at boot and
  exits 1 when it cannot connect, the compose step now waits for the
  `rpg-postgres-game` container healthcheck before restarting the realtime
  services.
- `docker/Dockerfile.gateway` and `docker/Dockerfile.gameserver` — real
  container images for the realtime services (previously the Agones fleets
  referenced images that were never built). Multi-stage:
  `golang:1.26-alpine` builder (`CGO_ENABLED=0`, `-trimpath`,
  `-ldflags "-s -w"`, `go mod download` layer-cached) →
  `gcr.io/distroless/static-debian12:nonroot` runtime (no shell, non-root
  uid 65532). Build context must be `backend/` (`replace ... => ../shared`).
  Measured sizes: gateway 16.1 MB, gameserver 37.4 MB. `EXPOSE` 8000 / 9000,
  the latter matching `containerPort` in `agones/fleet-{map,dungeon}.yaml`.
- `scripts/build-all.sh --images` — builds both images via the existing
  docker/docker.exe auto-detection, cwd-relative from `backend/deploy/`.
  Tag overridable with `IMAGE_PREFIX` / `IMAGE_TAG` (default `rpg-mmo/*:dev`).
- `docker-compose.yml`: profile-gated `gateway` + `gameserver` services
  (`profiles: ["realtime"]`) wired to `redis:6379` and
  `postgres-game:5432`, published on host ports 8100 / 9300. Off by default —
  `docker compose up` behaviour is unchanged; they exist for container-parity
  testing while normal local dev keeps both processes on the host.
- `.github/workflows/cd.yml`: `build_images` boolean `workflow_dispatch` input
  plus GHCR build & push steps (`docker/login-action@v3`,
  `docker/build-push-action@v6`, gha layer cache, `packages: write` on the
  `build-test` job). Gated to run only when the resolved environment is
  `production` **or** `build_images=true`. Tags
  `ghcr.io/dycuong03/rpg-mmo-{gateway,gameserver}:<short-sha>` and `:latest`,
  matching the Agones fleet manifests.
- `postgres-game` service in `docker-compose.yml`: second PostgreSQL instance
  (`postgres:16.4-alpine`) for game state, separate from the Nakama meta DB —
  DB/user `gamestate`/`game`, host port `${POSTGRES_GAME_PORT:-5433}`, own
  `postgres-game-data` volume, `pg_isready` healthcheck, and
  `db/init-gamestate.sql` mounted into `/docker-entrypoint-initdb.d/`.
- `db/init-gamestate.sql` — `player_states` schema for first boot of an empty
  volume. Byte-identical to `backend/shared/storage/pgstore/schema.sql` (a Go
  test enforces this); the gameserver applies the same idempotent DDL at boot.
- `make psql-game` — psql shell on the game state DB.
- `.env.example`: `POSTGRES_GAME_DB`, `POSTGRES_GAME_USER`,
  `POSTGRES_GAME_PASSWORD`, `POSTGRES_GAME_PORT`.

### Changed
- `agones/fleet-map.yaml`, `agones/fleet-dungeon.yaml` — reality-pass against
  `gameserver/cmd/gameserver/main.go` and `gameserver/agones/sdk.go`:
  `portPolicy: Dynamic` made explicit (Agones assigns the host port; the
  container always binds `:9000`), `initialDelaySeconds` 5 → 10 to cover the
  Postgres migration on start, `--redis` added so gateway and gameservers share
  one registry/event stream, and `JWT_SECRET` / `REDIS_ADDR` / `GAME_DB_URL`
  wired to Secret `rpg-realtime-secrets` + ConfigMap `gameserver-config` with
  `optional: true` so the fleets still start before those objects exist. Added
  `app.kubernetes.io/part-of` / `rpg-mmo/role` labels.
- `agones/allocation.yaml` — documented that `GameServerAllocation` is a
  create-only aggregated-API resource (`kubectl create`, never `apply`).
- `docs/RUNBOOK-local-dev.md`: documents the two-PostgreSQL layout, port 5433,
  game-state verification/reset steps, and the host gameserver wiring
  `GAME_DB_URL=postgres://game:localdev@localhost:5433/gamestate?sslmode=disable`.

### Added
- CD post-deploy smoke phase: `bin/smoketest` (new `backend/smoketest` module)
  is staged into the deployment bundle, installed to `$RPG_DEPLOY_DIR/bin`, and
  run after the healthcheck with env sourced from `$RPG_DEPLOY_DIR/deploy/.env`.
  It exercises the full flow (Nakama health → device auth → `gateway_token` RPC
  → gateway auth/enter-world → game server join → input/snapshot loop → clean
  disconnect) and fails the deploy on any broken step (`SMOKE=FAIL`).

### Fixed
- Nakama refuses to start when `session.encryption_key` equals
  `session.refresh_encryption_key` — compose now derives the refresh key as
  `${JWT_SECRET}-refresh` (found by running the stack for real).
- `scripts/build-all.sh --plugin` failed under WSL with `docker.exe`: Windows
  docker CLI cannot resolve absolute `/mnt/*` context paths. Build now runs
  from `backend/deploy` with cwd-relative Dockerfile/context/output paths.

### Added
- Initial deploy module structure
- CLAUDE.md agent instructions for DevOps Engineer role
- `docker-compose.yml` — local dev meta stack: `postgres` (postgres:16.4-alpine,
  pg_isready healthcheck, named volume) + `nakama` (heroiclabs/nakama:3.40.0,
  waits for postgres healthy, runs `migrate up` then serves, mounts `./modules`
  for the Go plugin, exposes 7349/7350/7351/9100). All image tags pinned.
- `nakama-plugin.Dockerfile` — multi-stage build on
  heroiclabs/nakama-pluginbuilder:3.40.0 producing `nakama.so` from
  `backend/nakama` (+ `backend/shared` for the replace directive); `export`
  target writes the .so to the host, `runtime` target bakes it into a
  nakama image.
- `docker-compose.yml` — `redis` service (redis:7.4-alpine, `redis-cli ping`
  healthcheck, named volume `redis-data`, AOF `everysec` + RDB save rule,
  port 6379 via `REDIS_PORT`, `--requirepass` applied only when
  `REDIS_PASSWORD` is non-empty). Backs the upcoming shared
  RedisSessionStore / RedisServerRegistry / RedisEventStream (go-redis v9).
- `Makefile` — `plugin`, `image`, `up`, `down`, `reset`, `logs`, `logs-nakama`,
  `ps`, `psql`, `redis-cli`, `health`, `console` targets. `health` checks both
  the Nakama HTTP healthcheck and a Redis PING.
- `.env.example` — pinned NAKAMA_VERSION, postgres credentials, `REDIS_PORT` /
  `REDIS_PASSWORD` (empty default = no auth, matches shared/config), `JWT_SECRET`
  (shared HS256 secret with gateway/gameserver), console credentials, server key.
- `.gitignore` (ignores `.env`, `modules/*.so`) and `modules/.gitkeep`.
- `docs/RUNBOOK-local-dev.md` — build/start/stop/verify/debug/reset procedures,
  port table, plugin ABI version-pinning rule, failure-mode table, Redis
  verification (PING, XINFO STREAM/GROUPS, FLUSHALL) and `REDIS_ADDR` /
  `REDIS_PASSWORD` wiring for host-run gateway + gameserver.

- `scripts/build-all.sh` (repo root) — single build entrypoint used by devs and
  CI: `go vet` + `go test` + `go build` across shared / gateway / gameserver /
  nakama / integration_test, binaries to `bin/`. Flags `--skip-tests`, `--race`
  (off by default — WSL boxes usually lack gcc), `--plugin` (builds
  `backend/deploy/modules/nakama.so` via docker). Detects `go` from PATH →
  `$HOME/go/bin` → `/usr/local/go/bin`, and docker from `docker` → `docker.exe`
  (Docker Desktop under WSL), validating each with `docker info`. Fail-fast with
  per-step output.
- `scripts/deploy-local.sh` (repo root) — `start|stop|restart|status|health` for
  gateway + gameserver on the target machine. Uses systemd units
  (`rpg-gateway` / `rpg-gameserver`) when present, otherwise nohup + pidfile with
  SIGTERM→SIGKILL stop. Loads env from `/etc/rpg-mmo/env` or
  `$RPG_DEPLOY_DIR/.env` without echoing values; post-start healthcheck via
  `nc -z` (bash `/dev/tcp` fallback) plus best-effort Nakama `/healthcheck` curl.
- `.github/workflows/cd.yml` — CD pipeline. Triggers: push to `develop`,
  `staging`, `release-*`, plus `workflow_dispatch` (environment choice +
  `skip_tests`). Jobs: `resolve` (ref → environment + runner labels),
  `build-test` (ubuntu-latest, runs `build-all.sh --plugin --race`, uploads
  `deploy-bundle-<sha>`), `deploy` (self-hosted runner labeled `dev` / `staging`
  / `production`; installs binaries keeping `.prev` copies, writes `.env` from
  Environment secrets at mode 0600, `docker compose up -d`, then
  `deploy-local.sh restart` + healthcheck). Per-environment concurrency group
  with `cancel-in-progress`. `ci.yml` untouched.
- `docs/CICD.md` — build script reference, CD job matrix, self-hosted runner
  registration + labels, systemd unit + sudoers samples, required Environment
  secrets (`JWT_SECRET`, `POSTGRES_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`) and
  optional vars, branch strategy, rollback procedures, known limits.

### Changed
- `docs/README.md` — documents current state (Agones manifests + local dev meta
  stack), local stack usage, plugin build commands, and secrets handling; adds a
  build/deploy automation section and the `CICD.md` index entry.

### Fixed
- `docker-compose.yml` — Nakama refuses to start when `session.encryption_key`
  and `session.refresh_encryption_key` are identical (runtime-fatal). The
  refresh key is now `$${JWT_SECRET}-refresh` while the session key keeps the
  raw `JWT_SECRET` that gateway/gameserver verify against. Documented in
  `docs/README.md` and `docs/CICD.md`.
- `docs/RUNBOOK-local-dev.md` — replaced the "nothing has been executed yet"
  caveat with the verified end-to-end path (plugin build → `restart nakama` →
  `gateway_token` RPC → gateway `MsgAuth`). Records the actual module-load log
  lines, the real `gateway_token` smoke test (needs a *user* session, not
  `http_key`; body is a JSON-encoded string), the profile-hook storage check,
  measured latencies (device auth ~22 ms, RPC ~1-4 ms), and the `docker.exe`
  WSL fallback (run compose from `backend/deploy/`; `-f <abs WSL path>` breaks on
  path translation). Confirmed `nakama-pluginbuilder:3.40.0` ships `go1.26.5`,
  matching `backend/nakama/go.mod`, so no toolchain override is needed —
  `GOTOOLCHAIN=auto` is explicitly called out as the wrong fix (it reintroduces
  the plugin ABI mismatch).
