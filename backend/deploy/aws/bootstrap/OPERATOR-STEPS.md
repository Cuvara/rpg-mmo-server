# AWS VM bootstrap operator steps

`bootstrap.sh` is a dry run unless `--apply` is supplied. Run it as root on a
fresh Ubuntu 24.04 VM in a maintenance window, then complete the steps below.
Values in this list are deliberately entered at run time and never committed.

`deploy-footprint.sh` supplies `bootstrap/user-data.yaml` as the template's
`CloudInitSeed` parameter and `TestInstance.UserData`. Before running bootstrap,
wait for `sudo cloud-init status --wait` to finish on the new VM. It installs
base packages, swap and sysctl settings; bootstrap completes the host setup.

The script may be run from an unpacked public repository archive. Its installed
checkout is `/home/ubuntu/rpg-mmo-server`; the offsite units deliberately retain
that captured path. `--phase` can be repeated. Run env rendering **before** the
`files` phase when using custom burn-in or disk-hygiene settings, because the
existing installers otherwise seed absent env examples. Repeating an explicit
env render requires `--force`; file/user/sudoers phases are safe to rerun.

```bash
bash backend/deploy/aws/bootstrap/bootstrap.sh --dry-run
# In a private root shell, export runtime values from the owner's secret store.
# Do not put values directly into shell history, command arguments or source files.
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase packages --phase docker --phase sysctl --phase users
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase checkout
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase files --phase tenant-backup --phase sudoers --phase systemd --phase tls --phase platform
# Run the runner phase only after the group restrictions and rootless setup below.
bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase runner
```

The script enables timers and runner units without starting jobs on an empty
stack. After data restore and the health checks, start the timers and the two
enabled runner units deliberately. `rpg-notify-failure@.service` is a static
template invoked by `OnFailure`, so it has no independent enable operation.
The retired-prune, tenant-backup and notify-failure units receive a deploy-dir
drop-in. Local dump retention is built into the backup scripts; offsite expiry
is the S3 lifecycle policy, and retired tenant state uses its daily prune timer.

The `hp-deploy-tenant-tls` sudoers rule deliberately reproduces the captured
VM's unrestricted `chown 65532:65532 *` permission. `hp-deploy` already belongs
to the root-equivalent docker group; review both permissions together when
hardening the host instead of treating this chown rule as a tenant boundary.

## Tenant backup wrapper (`tenant-backup` phase)

The hosting platform takes a backup before each tenant release. Its transport
runs as `hp-deploy`, but the tenant backup root `/var/backups/rpg-mmo-tenants`
is `root:root 0700` and the offsite settings live in the root-only
`/etc/rpg-mmo/tenant-backup.env` (`root:root 0600`). Neither changes: the
directory is never made group-writable and the offsite settings are never
copied to `hp-deploy`. Instead the platform calls exactly:

```bash
sudo -n /usr/local/sbin/rpg-tenant-backup --apply --tenant <id>
```

The `tenant-backup` phase installs three things and touches no other path:

| Path | Owner and mode | Source |
|------|----------------|--------|
| `/usr/local/lib/rpg-tenant-backup/` | dirs `root:root 0755`, files `root:root 0644` | `backend/deploy/{tenant/backup-tenants.sh,tenant/lib.sh,tenant/secrets.sh,db/backup.sh,db/redis-backup.sh,db/offsite-backup.sh,monitoring/notify.sh,.env.example}`, same layout; plus `COMMIT` when `RPG_TENANT_BACKUP_COMMIT` is set (see below) |
| `/usr/local/sbin/rpg-tenant-backup` | `root:root 0755` | `host/rpg-tenant-backup` |
| `/etc/sudoers.d/rpg-tenant-backup` | `root:root 0440` | `templates/sudoers-tenant-backup`, checked with `visudo -c -f` before install and `visudo -c` after |

The sudoers rule is the single line

```
hp-deploy ALL=(root) NOPASSWD: /usr/local/sbin/rpg-tenant-backup ^--apply --tenant [a-z0-9][a-z0-9-]*$
```

The argument part is a sudo 1.9.10+ regular expression that must match the
whole argument string, so `hp-deploy` can run nothing else as root, as nobody
else, and with no other arguments. The wrapper checks again: exactly
`--apply --tenant <id>` with the tenant id rule of `backup-tenants.sh`, run as
root, and every file of the code copy and every directory from it up to `/`
owned by root, not group- or other-writable and not a symlink. It then runs
`/usr/local/lib/rpg-tenant-backup/tenant/backup-tenants.sh` under `env -i` with
a fixed `PATH`, `HOME`, `LANG`, `TENANT_BACKUP_ENV_FILE`, `TENANT_STATE_DIR`
(the platform's tenant state) and `TENANT_SECRETS_IDENTITY` (the `hp-deploy`
tenant secrets identity). The caller sets no variable.

**Why a root-owned copy.** The platform tree `/srv/hosting-tenants` belongs to
`hp-deploy`. A rule that pointed at a script in that tree would let `hp-deploy`
edit the script and then run any code as root. sudo therefore only ever runs
code that root owns; the tenant state the copy reads stays data.

The copy does not follow the platform tree or the operator checkout by itself.
**Refresh it after every merge that changes a file of the closure** (or the
wrapper or the sudoers template), from a clean archive of the merged commit,
under a short deploy hold:

```bash
git archive --format=tar --prefix=rpg-mmo-server/ <commit> > /tmp/rpg-tenant-backup.tar
# On the VM, as root, in an empty private directory:
tar -xf rpg-tenant-backup.tar
bash rpg-mmo-server/backend/deploy/aws/bootstrap/bootstrap.sh --dry-run --phase tenant-backup
bash rpg-mmo-server/backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase tenant-backup
sudo -l -U hp-deploy   # lists the wrapper rule; nothing else is new
```

`.env.example` is the public template (keys only, no values) that
`tenant/secrets.sh` reads to learn which `MINIO_*` secret keys a tenant store may
hold; without it in the copy the wrapper run would refuse such a store.

Set `RPG_TENANT_BACKUP_COMMIT=<40-hex commit id>` for the `--apply` run to record
the source in `/usr/local/lib/rpg-tenant-backup/COMMIT` (`root:root 0644`). Without
it no `COMMIT` file is written and a stale one from an earlier run is removed. The
record is informational: the offsite manifest still reports its git sha as
`unknown`, because the copy is not a git checkout.

The rerun overwrites the copy, the wrapper and the rule. It does not touch the
env file, the backup root, the systemd units or the timer: the root timer
`rpg-tenant-backup.service` keeps running the operator checkout with its
`EnvironmentFile=`. Render the env file with
`--render-env tenant-backup.env.example=/etc/rpg-mmo/tenant-backup.env`; the
renderer writes it `root:root 0600`, unlike the other `/etc/rpg-mmo` files
(`root:ubuntu 0640`).

**Upgrade an existing host first.** Bootstraps before the root-only loader
rendered `/etc/rpg-mmo/tenant-backup.env` as `root:ubuntu 0640`, and
`backup-tenants.sh` running as root now refuses any mode but `0600` or `0400` and
any owner but root. Before you update the timer checkout `/opt/rpg-mmo/deploy` (or
run this phase) on such a host, fix the file, or the next nightly backup fails
before any work:

```bash
sudo chown root:root /etc/rpg-mmo/tenant-backup.env && sudo chmod 0600 /etc/rpg-mmo/tenant-backup.env
sudo stat -c '%U:%G %a' /etc/rpg-mmo/tenant-backup.env   # root:root 600
```

**The identity stays the deploy account's.** The wrapper passes the `hp-deploy`
identity path to root, which reads it in place. `tenant/secrets.sh` accepts an
identity owned by another uid only as root, and only as a regular file that is not
a symlink and has no group or other bits. Keep it `hp-deploy` 0600; never make a
root-owned copy of the key.

## Before `--apply`

1. Deploy the AWS footprint with the CloudFormation template and record the new
   instance's public host name, security-group id, region, bucket name and
   instance profile. Reapply the self-hairpin helper after every stop/start when
   no Elastic IP is attached. Keep SSH, HTTPS, gateway, Nakama and game ingress
   restricted according to the inventory; the provider security group is the
   firewall.
2. Generate or import the **EC2 SSH** public key in the new AWS account; its
   private key stays on the operator workstation. Separately generate or recover
   the **GitHub deploy key** and set `RPG_DEPLOY_KEY_FILE` to its private local
   path for bootstrap. Register that public half as a read-only deploy key on
   `Cuvara/rpg-mmo-server` in GitHub. The script installs it only in ubuntu's
   private SSH directory and never prints it. Verify GitHub's host key against
   GitHub's published fingerprints before the first connection (the clone uses
   `StrictHostKeyChecking=accept-new`). An existing checkout is retained without
   fetching, resetting, switching branches or overwriting operator changes.
3. Set `RPG_HOST_NAME` to the new DNS name (or the deliberately chosen test host
   name) before the `tls` phase. If a public name changes, update the client
   endpoint, pinned `tls.crt`, game advertise host, Nakama URL, StudioHub public
   URL and allowed origins, hosting-platform baseline, monitoring/status hosts,
   and all GitHub/Paddle callback or webhook settings owned outside this repo.
4. Prepare private values for the files under `templates/*.example`. Render
   each destination explicitly with `--render-env TEMPLATE=DEST`, or pass an
   operator-created file with `--env-file DEST=PRIVATE_FILE`. The script refuses
   to overwrite an existing destination unless `--force`; use mode 0600/0640
   inputs and destroy temporary copies after use. Required sources are:
   `offsite.env` (S3 URI, region, age recipient file and retention policy),
   `burn-in.env`, `rpg-meta-deploy.conf`, `studiohub.env`, hosting-platform
   Postgres/control-plane env files, and any manual stack `.env`.
   The default `env` phase renders only the four core host templates (offsite,
   burn-in, disk-hygiene and meta-deploy). Other templates are opt-in. Examples
   below contain paths only; exported values come from the owner's private store:

   ```bash
   bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env \
     --env-file /etc/rpg-mmo/offsite-recipients.txt=/run/private/offsite-recipients.txt
   bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env \
     --env-file /home/ubuntu/rpg-mmo-server/backend/deploy/.env=/run/private/manual-stack.env
   bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env \
     --render-env studiohub.env.example=/home/ubuntu/studio-hub/.env
   bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env \
     --render-env hosting-platform-postgres.env.example=/etc/hosting-platform/postgres.env \
     --render-env hosting-platform-control-plane.env.example=/etc/hosting-platform/control-plane.env
   ```

   Recover or create the manual `.env` from `backend/deploy/.env.example` using
   RUNBOOK-CLOUD-VM sections 4 and 13: all database/app credentials, distinct JWT
   and join-token secrets, TLS paths, sealed-mode policy, content/status bridge
   binds, advertise host and monitoring external URL. Set a non-dev environment
   and run `stack.sh check-secrets` before starting. PostgreSQL passwords must
   agree with restored database roles. The CD `.env` is created by the workflow,
   never copied from the manual stack. Additional control-plane build/GitHub App
   keys depend on the chosen image; use a complete private `--env-file` when the
   baseline template does not contain that image's requirements.
   The renderer treats `/etc/rpg-mmo` and meta config as Bash/systemd files,
   and application `.env`/hosting-platform files as Compose dotenv files so
   literal dollar signs remain literal. Multiline values and dotenv values
   ending in a backslash require an operator-authored private `--env-file`.
5. Put the age recipient public key in `/etc/rpg-mmo/offsite-recipients.txt`.
   The corresponding age private identity stays off-host. The EC2 instance role
   grants only list/get/put under the backup prefix; do not add a long-lived AWS
   access key to an env file.

## Runner registration and owner-only material

6. Ask a GitHub administrator for a short-lived registration token at the
   approved maintenance window. Export it as `GITHUB_RUNNER_TOKEN` only for the
   `runner` phase. It is passed directly to `config.sh`, never logged, and must
   be revoked/expired after registration. Verify names `oracle-a1-test-cloud`,
   `cuvara-vm-1`, and `cuvara-vm-2`, groups `test-cloud`/`Default`, labels and
   online state in GitHub without displaying runner configuration. Leave the
   second `ghrunner` unit disabled until it is intentionally needed. Supply
   `GITHUB_RUNNER_VERSION` and `GITHUB_RUNNER_SHA256` from the same approved
   `actions/runner` release/asset digest; the script verifies the download.
   The capture omitted the general CI runner labels: the defaults are the
   standard `self-hosted,Linux,X64`; set `GITHUB_CI_RUNNER_LABELS` from the live
   org runner list if additional labels are needed. The deployment runner uses
   exactly `self-hosted,test-cloud` and `--no-default-labels`, per the runbook.
   Before registration, the org administrator creates/restricts group
   `test-cloud` to this repository and only
   `Cuvara/rpg-mmo-server/.github/workflows/cd.yml@refs/heads/develop`, with
   public-repository access allowed; the `Default` group must exclude this
   public repository's untrusted jobs. Bootstrap does not modify GitHub policy.
7. Confirm the `ghrunner` rootless Docker socket and runner hook scripts work
   before allowing jobs. The hooks wait on `/var/lib/rpg-deploy-control/deploy-hold`
   and prune only the runner's build/image cache. Never add `ghrunner` to the
   root Docker group. Provision rootless Docker as that user with the official
   `dockerd-rootless-setuptool.sh install`, enable user lingering with
   `loginctl enable-linger ghrunner`, and enable/start its user `docker.service`
   in a real login/user-session bus. Verify subordinate uid/gid ranges in
   `/etc/subuid` and `/etc/subgid`. Its socket is
   `/run/user/$(id -u ghrunner)/docker.sock`; bootstrap derives this numeric UID
   in both runner `.env` files rather than assuming a fixed uid. The initial
   image/build cache is disposable and is not migrated.
8. Supply the owner-managed StudioHub and hosting-platform source or archive via
   `STUDIOHUB_SOURCE` and `HOSTING_PLATFORM_SOURCE` as Git archives (or clean
   directories without `.env`). Bootstrap stages these under
   `/opt/studiohub-l13-source` and `/opt/hosting-platform/control-plane/source`,
   refuses a nonempty unmarked destination, and keeps previously loaded source.
   It copies StudioHub's base compose into the plain deployment directory, and
   installs parameterized VM overlay/Caddy and control-plane compose examples
   only when absent. It does not invent credentials or build/load images.
   Load `studio-os/api` and `studio-os/console` images from
   the owner workstation with the documented `docker save`/`docker load` path;
   use `--pull never --no-build` on the VM. Select/pin the transferred image tags
   in an owner-reviewed override, and preload/pull the pinned public libSQL and
   Caddy images before the first `--pull never` start. Choose `STUDIO_NETWORK_CIDR`,
   `STUDIO_PROXY_ADDRESS` and `STUDIO_HOST_GATEWAY` together after checking
   Docker/VPC/rootless networks; set the three public host names without a
   scheme, with `STUDIO_PUBLIC_URL`/allowed origins using HTTPS. Restore the
   StudioHub libSQL database, `studio-backups`, Caddy data/config volumes,
   staff seed files and integration configuration from the owner backup. Keep
   secrets mode 0600 and the public site profile disabled. Enrol owner MFA.
9. Load the hosting-platform control-plane compose, pinned image/source,
   `postgres.env`, `control-plane.env`, GitHub App key and restricted SSH key
   under `/etc/hosting-platform`. Register the VM host and tenant transport in
   the control-plane only after the host checkout and deploy directory are
   healthy. Any image or key that exists only on the owner PC remains an
   operator transfer step.
   Use the matching `hosting-platform` README/server CLI instructions and
   `docs/acceptance/2026-12-15-control-plane-vm.md` archive procedure; that record
   is a disposable drill, so select the current owner-approved source/image,
   not its throwaway database or tenant. The sibling checkout lacks a reusable
   persistent control-plane deploy guide; `vmscripts.out` is the source of its
   compose shape. Complete `/opt/hosting-platform/control-plane/{Dockerfile,
   baseline.json,engine-sha,source-sha}`, `/srv/rpg-mmo-engine` read-only Git
   checkout, `/srv/hosting-builder` and `/srv/hosting-tenants` source trees from
   the owner archives and register their deploy keys where required. The
   `drill-l13`, `hub-l13` and toolchain scratch directories are recreated empty;
   owner decides which evidence/toolchain needs preservation. Set
   `HP_CONTROL_PLANE_IMAGE` to the transferred approved tag/digest and
   `HP_CONTROL_PLANE_BIND` to loopback for Compose at run time. Restore the
   `hp-data` PostgreSQL volume and run the image's migration/CLI steps privately;
   recover `API_TOKEN_HASH_KEY` so existing token hashes remain usable. Recover
   or rotate app keys, API/billing/StudioHub integration tokens through their
   respective owner stores. Create/attach the external `hp-hub-internal` network
   and StudioHub integration overlay as required by the chosen source, keeping
   the control plane private. Supply the restricted public transport key using
   `HP_DEPLOY_AUTHORIZED_KEY_FILE`; the private key and verified known_hosts
   belong in `/etc/hosting-platform/ssh` (owner root, mode 0600).

## After `--apply`

10. Check `visudo -c`, `systemctl list-timers`, runner service state, the setgid
    mode `2750` on `/var/lib/rpg-deploy-control`, and the ownership/mode of every
    rendered env file. Run the stack health check and a read-only backup dry run;
    then run one approved offsite backup and verify a complete encrypted set in
    the new bucket. Do not print dumps, age identities, AWS credentials, or
    application secrets in logs.
    Start the offsite, retired-prune, hygiene, burn-in and fence/gate timers once
    the stacks are healthy; the burn-in registration/window must be approved
    before its first snapshot. The default env render leaves `BURN_IN_ID`,
    `BURN_IN_START` and `BURN_IN_END` empty so a window need not be chosen during
    bootstrap. After approval, export those values privately and run
    `bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase env --force --render-env burn-in.env.example=/etc/rpg-mmo/burn-in.env`
    before starting the burn-in timer. `rpg-tenant-backup.timer` was absent on the old VM
    and remains opt-in: render `tenant-backup.env.example` (the source is the
    new tenant backup bucket/prefix plus public recipients), enable it, then
    start it only after tenant registry/state restore. Recreate the manual
    monitoring/status profiles and Uptime Kuma administrator over an SSH tunnel
    before exposing its restricted public status routes. Restore/rebuild the
    private `/root/status-hosts.tsv`, `status-dedicated-ip` and admin password
    from the owner's store; update their host names. Old runner workspaces,
    Docker caches, backup scratch directories, ad-hoc drills and transient
    browser-test containers are not durable state; owner may restore evidence
    archives separately. Install the required Playwright browser versions as
    `ghrunner` from the relevant source lockfiles after the provided native libs.
11. Recreate any external integrations that embed the old host: GitHub Actions
    environment variables and secrets, app webhooks/callbacks, Paddle
    notification destination, client build configuration, smoke-test endpoints,
    TLS pins, uptime monitors, and status-page hosts. DNS or `sslip.io` names
    follow the current public address; they are not stable without an Elastic IP.
    Also update the repository's `test-cloud` Environment and gate variables:
    the host-dependent advertise/public addresses, `META_DEPLOY_DIR`,
    `META_STACK_ADVERTISE_HOST` (host config), `DEPLOY_HOLD_FILE`, and any client
    endpoint URLs. Keep `TEST_CLOUD_ENABLED`/`META_DEPLOY_ENABLED` gated until
    restore, hold readability and smoke checks succeed; do not dispatch a deploy
    from bootstrap. Keep GitHub Environment secrets in GitHub. The shared hold
    path is `/var/lib/rpg-deploy-control/deploy-hold`; migrate any legacy
    `/home/gha-runner/deploy-hold` only under its owner's measurement window,
    following RUNBOOK-CLOUD-VM section 12. Bootstrap never clears a hold.
12. During the migration window, set the deploy hold, stop writes, take the
    database/Redis and StudioHub backups, and record the exact UTC cutover time.
    Repoint clients and callbacks, verify HTTPS, gateway/Nakama/game ports,
    runner gate and offsite restore listing, then clear the hold only after
    smoke tests pass. The old VM remains available for rollback until the
    operator confirms the new host and backups.

## Rehearsal and remaining host settings

The repository's verification session owns the full rehearsal. From PowerShell
at the repository root, use the existing native WSL daemon (never start Docker
Desktop). WSL inherits the current repository directory, so no workstation path
is embedded in these commands:

```powershell
wsl.exe -e bash -c 'docker build -f backend/deploy/aws/bootstrap/test/Dockerfile -t rpg-aws-bootstrap-rehearsal .'
wsl.exe -e bash -c 'shellcheck backend/deploy/aws/bootstrap/bootstrap.sh backend/deploy/aws/bootstrap/test/run-dry-run.sh backend/deploy/aws/bootstrap/host/*'
```

The Dockerfile runs a complete dry run and real container-safe package, user,
sudoers, file and tenant-backup installation, followed by a rerun and a check
of the wrapper, code copy and sudoers rule ownership, modes and listing. It prints explicit `SKIP`
lines for engine/daemon, systemd activation, swap/sysctl and runners. It cannot
prove EC2 IAM, S3, GitHub registration, rootless Docker, TLS/ACME reachability,
data restore or a cutover. The bootstrap script makes no AWS API calls.

On a fresh Canonical AMI retain `Etc/UTC`, the AWS kernel, default EC2 Instance
Connect/SSM setup, inactive UFW and unattended upgrades from the source posture;
verify these after package setup. Do not copy old cloud-init cache, machine/boot
ids, instance metadata or AWS CLI cache into the new account. If migrating an
existing host with `/etc/apt/sources.list.d/docker.list`, consolidate it with the
new `docker.sources` before the Docker phase (the script refuses duplicates).
Go is installed on the 1.26 line with its published release SHA-256; age defaults
to the captured v1.4.0 release (not the older apt package), and AWS CLI v2 is
installed only when missing. The capture had no custom limits, logrotate or extra
cron jobs to recreate. The `files` phase does install the disk-hygiene log caps:
`/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf` (`SystemMaxUse=200M`, 0644;
`systemd-journald` is restarted when it changed) and the json-file caps in
`/etc/docker/daemon.json` (`max-size` 50m, `max-file` 3, 0644). The installer merges the caps
into the host's existing `daemon.json` (it is staged first, never replaced), and
`dockerd --validate` checks the result before it is copied. The `files` phase restarts Docker
only when no container runs (a fresh VM); otherwise it prints a note and the caps apply to
containers created after the next planned Docker restart.
