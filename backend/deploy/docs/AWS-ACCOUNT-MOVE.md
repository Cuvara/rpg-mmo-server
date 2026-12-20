# Moving to a new AWS account: data migration runbook

This runbook moves the single cloud test VM (`rpg-test`) and its data from one AWS
account to another. The infrastructure side is code: the footprint is recreated by
[`../aws/cloudformation/footprint.yaml`](../aws/cloudformation/footprint.yaml) and the host by
[`../aws/bootstrap/bootstrap.sh`](../aws/bootstrap/bootstrap.sh). This document covers
what those two cannot: **moving the data**, **repointing everything that holds the old
public address**, the **downtime**, and the **rollback**.

The short step list with time budgets is
[`../../docs/operations/move-to-new-aws-account.md`](../../docs/operations/move-to-new-aws-account.md).
Use this runbook for the reasoning and the exact commands behind each step.

No address, secret, account id or price is written in this repository. Every such value
below is a placeholder in angle brackets and is entered at run time.

## Principles

1. **The old account keeps running until the move is verified.** The old VM, its bucket
   and its stack are not touched except for a final backup and a write stop. Rollback is
   "point everything back" (see [Rollback](#rollback)).
2. **Nothing is decrypted on the way.** Backup sets are age ciphertext plus `manifest.txt`.
   They travel as ciphertext from the old bucket to the new bucket. The age identity stays
   on the owner PC and reaches the new VM only for the restore, on tmpfs, then is shredded
   ([DISASTER-RECOVERY.md](DISASTER-RECOVERY.md#restore-walkthrough)).
3. **The new VM is built first, empty, while the old one keeps serving.** Only the cutover
   window costs user-visible downtime.
4. **Existing restore tooling is reused.** No new restore code: `db/offsite-backup.sh`,
   `db/offsite-restore.sh`, `db/restore.sh`, `db/redis-restore.sh`,
   `host/burn-in-restore-spotcheck.sh`.

## Data in scope

| Data | Where it lives on the old VM | How it moves |
|---|---|---|
| Meta database (Nakama), game-state database, Redis RDB of the manual stack `rpg-mmo-meta` | containers `rpg-postgres`, `rpg-postgres-game`, `rpg-redis` | Final offsite set, bucket to bucket, `db/offsite-restore.sh` ([step 3-6](#step-3-final-backup-in-the-old-account)) |
| Per-tenant backup sets, if any tenant exists | `<offsite bucket>/rpg-mmo/test-cloud/tenants/` | Same bucket copy (same prefix tree), then `tenant/restore-tenant.sh` per tenant ([TENANTS.md](TENANTS.md#restore-a-tenant)) |
| StudioHub database (libSQL, **not** PostgreSQL) | compose project `studio-hub`, volume holding the database, plus `studio-backups` | The hub's own `db:backup` / `db:restore`, encrypted with age in transit ([step 7](#step-7-studiohub-database)) |
| Hosting-platform control-plane database (PostgreSQL 17) | compose project `hp-control-plane`, volume `hp-data` | `pg_dump` / `pg_restore`, encrypted with age in transit ([step 8](#step-8-hosting-platform-control-plane-database)) |
| CD stack `rpg-mmo-test-cloud` (`rpg-tc-*`) | `/opt/rpg-mmo-test-cloud` | **Not migrated by default.** It is rebuilt by the next deploy. Its database holds test data only and no offsite job covers it. If the owner wants it, run `db/backup.sh` with `COMPOSE_NAME_PREFIX=rpg-tc` and the `rpg-tc-postgres*` container names, and add the dump to the final set |
| Uptime Kuma status data, burn-in history, Docker image caches, runner workspaces | VM disk | Not durable state. Recreate (monitors come from `/root/status-hosts.tsv`) |
| Secrets (`.env` files, TLS key, GitHub App key, deploy keys) | VM, owner secret store, GitHub | **Never in a backup set.** Recover from the owner's store or regenerate ([RUNBOOK-CLOUD-VM.md §14](RUNBOOK-CLOUD-VM.md#14-restore-onto-a-fresh-vm-host-lost)) |

The StudioHub libSQL database is a SQLite-family file, so `pg_dump` does not apply to it.
Only the control-plane database is PostgreSQL besides the two game databases.

## Prerequisites

- Owner PC: AWS CLI v2 with a profile for the old account (`<old-profile>`) and one for the
  new account (`<new-profile>`); `age` 1.3 or newer; the age **identity file**; the EC2 SSH
  private key; `gh` authenticated as an org admin; enough free disk for the staging
  directory (the size is printed by the `s3-copy.sh` dry run).
- Region allowed by the destination organization. The old organization denied every region
  except `ap-southeast-2`; confirm the new one before deploying
  ([INVENTORY.md](../aws/INVENTORY.md#portability-mapping)).
- `m7i-flex.large` Free-plan eligible in the destination account:
  `aws ec2 describe-instance-types --filters Name=free-tier-eligible,Values=true`.
- The new footprint deployed and the new VM bootstrapped, with the **empty stack up**
  (steps 1-2 below). Both are done before the window.

## Steps

Placeholders: `<old-bucket>`, `<new-bucket>`, `<region>`, `<new-host>` (public DNS name of
the new VM, or its `sslip.io` name), `<old-host>` (the old name or address), `<set-id>`
(UTC stamp such as `YYYYMMDDTHHMMSSZ`).

### Step 1: deploy the footprint in the new account

```bash
export AWS_PROFILE=<new-profile> AWS_DEFAULT_REGION=<region>
export ADMIN_CIDR=<admin-cidr> BUDGET_EMAIL=<email>
export BUDGET_LIMIT_AMOUNT=<monthly-limit-usd>
export BUDGET_ACTUAL_THRESHOLD1=<percentage1> BUDGET_ACTUAL_THRESHOLD2=<percentage2>
bash backend/deploy/aws/scripts/validate.sh
bash backend/deploy/aws/scripts/deploy-footprint.sh --enable-eip --public-key-file <ssh-public-key-file>          # validation only
bash backend/deploy/aws/scripts/deploy-footprint.sh --enable-eip --public-key-file <ssh-public-key-file> --apply  # creates the stack
```

Record the stack outputs (`InstanceId`, `PublicDnsName`, `BucketName`, `RoleName`). Use
`--enable-eip` so the public address survives stop/start; without it every stop/start changes
the address and repeats the whole [checklist](#ip-and-url-dependent-items). The script is a
dry run (validate-template only) until `--apply`, and never prints the admin CIDR, the budget
email, budget limit/thresholds or the public key. `BudgetLimitAmount` has no default:
supply it privately at runtime; all three notifications use PERCENTAGE thresholds
of that monthly USD limit, matching the old budget.

On first create the script resolves Canonical's Ubuntu 24.04 AMI from SSM and
passes its image ID as the plain `Ami` parameter. On update it reads the current
stack's test instance `ImageId` and pins that value, including when updating
`ADMIN_CIDR`, EIP or loadgen options; it never refreshes SSM on update. A direct
AMI change replaces the VM: take backups and review the change set before any
deliberate replacement. Both instances have `UpdateReplacePolicy: Retain` and
`DeletionPolicy: Retain`; retained VMs/disks need operator cleanup
only after verified recovery. Other replacement-triggering property changes also
require that review.

The script passes `aws/bootstrap/user-data.yaml` as `CloudInitSeed`, which becomes
`TestInstance.UserData`. Wait for `sudo cloud-init status --wait` before bootstrap.
Changing UserData on an EBS-backed VM can restart it; cloud-init's first-boot
steps do not rerun on updates. Use bootstrap phases for an existing host instead.
The template creates a dedicated SSM-trusted `DhmcRole` under `/service-role/`
and points the account's DHMC setting at it; confirm this account-level change
with its owner if DHMC already exists. Allow up to 30 minutes for management to
become available and verify SSM reports the new instance Online.

Optional flags, each also an environment variable:

| Flag | Variable | Stack parameter |
|---|---|---|
| `--enable-eip` | `ENABLE_ELASTIC_IP=true` | `EnableElasticIp` |
| `--enable-loadgen` | `LOADGEN_ENABLED=true` | `LoadgenEnabled` |
| `--public-key-file PATH` | `PUBLIC_KEY_FILE` | `PublicKeyMaterial` (one OpenSSH **public** key line; a private key is refused) |
| `--bucket-suffix SUFFIX` | `BUCKET_SUFFIX` | `BucketSuffix` |
| `--key-pair-name NAME` | `KEY_PAIR_NAME` | `KeyPairName` |
| `--instance-type TYPE` | `INSTANCE_TYPE` | `InstanceType` |

After launch:

```bash
bash backend/deploy/aws/scripts/add-self-hairpin.sh --region <region> --instance-id <instance-id> --group-id <test-sg-id>
```

### Step 2: bootstrap the host and bring up an empty stack

Follow [`../aws/bootstrap/OPERATOR-STEPS.md`](../aws/bootstrap/OPERATOR-STEPS.md) in
its order (packages, docker, sysctl, users, checkout, env, files, sudoers, systemd, tls,
platform; runner last). Set `RPG_HOST_NAME=<new-host>` before the `tls` phase. Then bring up
the empty manual stack, as RUNBOOK-CLOUD-VM section 14 step 5 does:

```bash
cd ~/rpg-mmo-server/backend/deploy
export STACK_ADVERTISE_HOST=<new-host-or-ip>
./stack.sh check-secrets && ./stack.sh up
```

Image build dominates (4 min 36 s on 2 vCPU / 8 GiB in the 2026-12-09 drill). Leave the
runners and the timers **stopped** until the data is restored.

### Step 3: final backup in the old account

Starts the downtime window. On the **old** VM, as `ubuntu`:

```bash
# 1. Block deploys and CI (RUNBOOK-CLOUD-VM.md, "Measurement deploy hold"), then record the UTC time.
# 2. Stop the writers so the dump is consistent:
docker stop rpg-nakama rpg-gateway rpg-gameserver rpg-gameserver-map02
# 3. Dump, then encrypt and upload (the same units the daily timer runs):
cd ~/rpg-mmo-server/backend/deploy
set -a; . /etc/rpg-mmo/offsite.env; set +a
db/backup.sh && db/redis-backup.sh
db/offsite-backup.sh                 # dry run: read the plan
db/offsite-backup.sh --apply         # encrypt, upload, verify sizes, write manifest.txt last
db/offsite-restore.sh --list         # the newest set must be complete; note its <set-id>
```

Optional: take row counts now for the later comparison (counts only):

```bash
docker exec rpg-postgres psql -U nakama -d nakama -Atc 'select count(*) from users'
docker exec rpg-postgres-game psql -U game -d gamestate -Atc 'select count(*) from player_states'
```

### Step 4: copy the S3 objects to the new bucket

Two routes. Both copy ciphertext only. Pick one.

**Route A (default): through the operator PC.** The credentials of each account never meet.

```bash
bash backend/deploy/aws/migrate/s3-copy.sh --src-bucket <old-bucket> --dst-bucket <new-bucket> \
  --src-region <old-region> --dst-region <region> \
  --src-profile <old-profile> --dst-profile <new-profile> --dir <staging-dir>          # dry run
bash backend/deploy/aws/migrate/s3-copy.sh --src-bucket <old-bucket> --dst-bucket <new-bucket> \
  --src-region <old-region> --dst-region <region> \
  --src-profile <old-profile> --dst-profile <new-profile> --dir <staging-dir> --apply  # copy + verify
```

The script lists the source, downloads to a private (umask 077) directory, compares every key
and size with the source listing, uploads, lists the destination and compares again. It stops
at the first difference. It never reads the identity. Use `--cleanup` to remove the staging
directory after the verified upload. The default prefix is `rpg-mmo/test-cloud/`, which also
holds the tenant sets.

Without the script, the equivalent commands are:

```bash
aws s3 sync s3://<old-bucket>/rpg-mmo/test-cloud/ <staging-dir>/ --profile <old-profile> --region <old-region>
aws s3 sync <staging-dir>/ s3://<new-bucket>/rpg-mmo/test-cloud/ --profile <new-profile> --region <region>
aws s3 ls s3://<new-bucket>/rpg-mmo/test-cloud/ --recursive --summarize --profile <new-profile> --region <region> | tail -2
```

**Route B: cross-account with a temporary bucket policy.** Faster for large data (the copy
runs inside AWS) but it needs write access to the old bucket policy and may be blocked by an
organization policy. The old bucket has no policy today, so the policy below is added and
**removed again**.

```bash
# Old account: allow one named principal of the new account to list and read the prefix.
cat > /tmp/move-policy.json <<'EOF'
{"Version":"2012-10-17","Statement":[
 {"Sid":"MoveList","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::<new-account-id>:user/<operator>"},
  "Action":"s3:ListBucket","Resource":"arn:aws:s3:::<old-bucket>",
  "Condition":{"StringLike":{"s3:prefix":["rpg-mmo/test-cloud/*","rpg-mmo/test-cloud/"]}}},
 {"Sid":"MoveRead","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::<new-account-id>:user/<operator>"},
  "Action":"s3:GetObject","Resource":"arn:aws:s3:::<old-bucket>/rpg-mmo/test-cloud/*"}]}
EOF
aws s3api put-bucket-policy --bucket <old-bucket> --policy file:///tmp/move-policy.json --profile <old-profile> --region <old-region>

# New account: server-side copy of the current versions.
aws s3 sync s3://<old-bucket>/rpg-mmo/test-cloud/ s3://<new-bucket>/rpg-mmo/test-cloud/ \
  --source-region <old-region> --region <region> --profile <new-profile>

# Verify both listings, then REMOVE the policy:
aws s3 ls s3://<old-bucket>/rpg-mmo/test-cloud/ --recursive --summarize --profile <old-profile> --region <old-region> | tail -2
aws s3 ls s3://<new-bucket>/rpg-mmo/test-cloud/ --recursive --summarize --profile <new-profile> --region <region> | tail -2
aws s3api delete-bucket-policy --bucket <old-bucket> --profile <old-profile> --region <old-region>
rm /tmp/move-policy.json
```

The principal is a user or role of the new account, never `*`; the bucket's Block Public Access
stays on. The temporary policy is the only change to the old account.

Both routes: copied objects get new timestamps, so the 35-day lifecycle clock restarts for
every copied set, and only **current** versions move (noncurrent versions are irrelevant for
restore). The new bucket's own lifecycle rule, versioning and encryption come from the
CloudFormation template. Offsite retention on the new VM stays `OFFSITE_PRUNE_MODE=lifecycle`
(the variant the old VM used: the instance role has no delete permission).

### Step 5: confirm the new VM can see the set

On the **new** VM (instance role, no key in files):

```bash
cd ~/rpg-mmo-server/backend/deploy
set -a; . /etc/rpg-mmo/offsite.env; set +a
db/offsite-restore.sh --list          # the <set-id> from step 3 must be the newest and complete
```

### Step 6: restore the game data

Follow [DISASTER-RECOVERY.md, Host lost: restore onto a fresh VM](DISASTER-RECOVERY.md#host-lost-restore-onto-a-fresh-vm).
The stack is already up and empty (step 2).

```bash
# Identity to tmpfs only (copy it from the owner PC with scp, mode 0600).
mkdir -m 0700 /dev/shm/move
db/offsite-restore.sh --set <set-id> --identity /dev/shm/move/identity.txt --dir /dev/shm/move/set   # no --yes: fetch, verify sha256, decrypt
docker stop rpg-nakama rpg-gateway rpg-gameserver rpg-gameserver-map02
set -a; . ./.env; set +a
db/restore.sh --file /dev/shm/move/set/meta-<stamp>.dump --db meta --yes
db/restore.sh --file /dev/shm/move/set/gamestate-<stamp>.dump --db gamestate --yes
db/redis-restore.sh --file /dev/shm/move/set/redis-<stamp>.rdb --mode live --yes
./stack.sh up --no-build               # re-runs postgres-game-roles, starts the writers
./stack.sh health                      # all five lines OK
shred -u /dev/shm/move/identity.txt; rm -rf /dev/shm/move
```

Expect the known false failure of `redis-restore.sh --mode live` on a password-protected
Redis and verify by hand as described in DISASTER-RECOVERY.md. Compare the counts from
step 3 with the new stack. Per-tenant sets: `tenant/restore-tenant.sh <id> --latest --identity <file> --apply`
([TENANTS.md](TENANTS.md#restore-a-tenant)).

### Step 7: StudioHub database

The hub database is libSQL; use the hub's scripts
(the StudioHub repository, `docs/guides/backup-restore.md`, "Restore into a remote libSQL server"),
and encrypt the file for the transfer, because a hub backup is **plaintext** data.

```bash
# Old VM, in ~/studio-hub (C is the compose shorthand from the hub deployment record).
C="docker compose -p studio-hub -f compose.yaml -f compose.vm.yaml"
$C stop api                                              # no writes during the backup
$C run --rm --no-deps api npm run db:backup
mkdir -p backups && chmod 700 backups
$C cp api:/app/data/backups/. ./backups/
age -R /etc/rpg-mmo/offsite-recipients.txt -o backups/<file>.db.age backups/<file>.db
# Operator PC: relay the ciphertext, nothing else.
scp -i <ssh-key> ubuntu@<old-host>:studio-hub/backups/<file>.db.age <local-dir>/
scp -i <ssh-key> <local-dir>/<file>.db.age ubuntu@<new-host>:studio-hub/backups/
# New VM: identity on tmpfs, decrypt, restore into the empty database, migrate, start.
age -d -i /dev/shm/move/identity.txt -o backups/<file>.db backups/<file>.db.age
$C up -d --no-build --pull never db
$C run --rm --no-deps -v "$PWD/backups:/restore:ro" api npm run db:restore -- /restore/<file>.db
$C up -d --no-build --pull never --wait
```

If `db:restore` lists migrations the backup predates, run `npm run db:migrate` as that guide
says. Never run `$C down -v` on either VM. Images come from the owner workstation
(`docker save | ssh | docker load`, see the hub record); they are not in any backup.
`STUDIO_SECRET_KEY` and `STUDIO_EXTENSION_HMAC_KEY` must be the **same values** as on the old
host if sessions, signed extension data or encrypted fields must survive; otherwise rotate
them knowingly. Then enrol MFA again if the seed state was restored.

### Step 8: hosting-platform control-plane database

PostgreSQL 17, user `hp`, database `hosting_platform`, volume `hp-data`:

```bash
# Old VM
cd /opt/hosting-platform/control-plane
docker compose -f compose.yaml exec -T db pg_dump -U hp -d hosting_platform -Fc > /dev/shm/cp.dump
age -R /etc/rpg-mmo/offsite-recipients.txt -o cp.dump.age /dev/shm/cp.dump && shred -u /dev/shm/cp.dump
# Relay cp.dump.age through the operator PC with scp, as in step 7.
# New VM: start the database service only, restore, then start the control plane.
docker compose -f compose.yaml up -d db
age -d -i /dev/shm/move/identity.txt cp.dump.age | docker compose -f compose.yaml exec -T db \
  pg_restore -U hp -d hosting_platform --clean --if-exists --no-owner
docker compose -f compose.yaml up -d
```

Keep `API_TOKEN_HASH_KEY` and the GitHub App private key identical, or existing API tokens and
repository connections stop working. Details and the owner-only material:
[OPERATOR-STEPS.md, item 9](../aws/bootstrap/OPERATOR-STEPS.md). Register the new host in the
control plane's host registry after it is healthy.

### Step 9: repoint everything

Work the [checklist](#ip-and-url-dependent-items) top to bottom. First find what still names the
old host, on each VM:

```bash
ssh -i <ssh-key> ubuntu@<new-host> 'sudo bash -s -- --needle <old-host> --apply' < backend/deploy/aws/migrate/find-host-refs.sh
```

The script prints paths, line numbers and key names, never the host or any value. Repeat until
it reports `references found: 0`. Run it also with `--needle <old-ip>` if the old public IPv4 is
known; an IPv4 needle also matches its dashed `sslip.io` form.

### Step 10: verify and clear the hold

1. **Restore spot-check (R8).** On the new VM, with the run lead's explicit go for
   `db-backup-restore`, restore the newest set from the **new bucket** into three isolated
   scratch containers and compare counts only
   ([`host/burn-in-restore-spotcheck.sh`](../host/burn-in-restore-spotcheck.sh)):

   ```bash
   cd ~/rpg-mmo-server/backend/deploy
   set -a; . /etc/rpg-mmo/offsite.env; set +a
   bash host/burn-in-restore-spotcheck.sh --identity <identity-file> --set <set-id> --dry-run
   bash host/burn-in-restore-spotcheck.sh --identity <identity-file> --set <set-id>
   ```

   The output is `spotcheck-<runid>.json` under `/var/lib/rpg-burn-in`, with table, row and key
   counts and no values. The counts must equal those taken in step 3.
2. `./stack.sh health` (5/5), `./stack.sh check`, a smoke test from the operator PC
   (`8000/tcp`, `7350/tcp`, `9000/udp`; sealed, `-expect-migration-version` per DISASTER-RECOVERY.md).
3. HTTPS content, status and StudioHub URLs answer with a valid certificate.
4. One approved offsite backup from the **new** VM lands in the new bucket
   (`db/offsite-backup.sh --apply`), then start the timers and runners
   ([OPERATOR-STEPS.md, items 10-12](../aws/bootstrap/OPERATOR-STEPS.md)).
5. Clear the deploy hold only after 1-4 pass. Re-enable `TEST_CLOUD_ENABLED` and
   `META_DEPLOY_ENABLED` last.

## IP and URL dependent items

The new VM has a new public address and therefore a new `sslip.io` name (the address with its
dots turned into dashes) unless the stack is created with an Elastic IP. Every row below must be
checked. "Where" names the file or setting; "Update" is the command or UI path.

| # | Item | Where it lives | Update |
|---|---|---|---|
| 1 | Public DNS name or `sslip.io` host of the VM | CloudFormation output `PublicDnsName`; derived `sslip.io` name | Record it as `<new-host>`; it feeds every row below |
| 2 | Security group self-hairpin rule, UDP 9230 from the VM's own public address | Test security group | `bash aws/scripts/add-self-hairpin.sh --region <region> --instance-id <id> --group-id <sg>` after launch and after every address change; it revokes stale `Purpose=self-hairpin` rules in that group before adding the current `/32`. Inspect and remove any legacy untagged self-hairpin rule separately |
| 3 | Administrator SSH CIDR | Stack parameter `AdminCidr` | Re-run `deploy-footprint.sh --apply` with the new `ADMIN_CIDR`; the CIDR is never written to disk |
| 4 | Manual stack addresses: `GAMESERVER_PUBLIC_ADDR`, `GAMESERVER_ADVERTISE_HOST`, `NAKAMA_URL` | `~/rpg-mmo-server/backend/deploy/.env` | `set_env KEY VALUE` (RUNBOOK-CLOUD-VM.md §4), `export STACK_ADVERTISE_HOST=<new-host>`, `./stack.sh up` |
| 5 | CD stack addresses: `GAMESERVER_PUBLIC_ADDR`, `NAKAMA_URL`, `PROMETHEUS_EXTERNAL_URL` | GitHub Environment `test-cloud` variables; `deploy/.env` is rewritten by every deploy | `gh variable set GAMESERVER_PUBLIC_ADDR --env test-cloud --repo Cuvara/rpg-mmo-server --body <new-host>:9230` (same for the others), then dispatch one deploy |
| 6 | Meta-deploy host config: `META_STACK_ADVERTISE_HOST` | `/etc/rpg-meta-deploy.conf` | Edit as root (keys `META_DEPLOY_DIR`, `META_BACKUP_DIR`, `META_STACK_ADVERTISE_HOST`, `DEPLOY_HOLD_FILE`) or re-render with `bootstrap.sh --phase env --render-env rpg-meta-deploy.conf.example=/etc/rpg-meta-deploy.conf --force` |
| 7 | TLS certificate, subject alternative names | `backend/deploy/tls/certs/tls.crt` and `tls.key`, made by `tls/make-self-signed.sh` | `sudo TLS_FORCE=1 tls/make-self-signed.sh <new-host>`, then recreate the four services (RUNBOOK-CLOUD-VM.md §13 step 6) |
| 8 | Client and smoke TLS pins | Clients pin the exact `tls.crt` byte for byte: launch flags `-cuvara-nakama-tls-cert`, `-cuvara-gateway-tls-cert`, env `CUVARA_NAKAMA_TLS_CERT`, `CUVARA_GATEWAY_TLS_CERT`, Android `backend.env` plus pushed PEM; smoke jobs and drills that pass a certificate path | Copy the new **public** `tls.crt` (never the key) to every client and smoke host; old pins are refused by design |
| 9 | Client build configurations that name the host | `IndieRPGMMOAdventure/BuildConfig/*.json` (notably `cloud-test.json`), `backend.env`, CI variables of the Unity repository | `grep -ril <old-host> BuildConfig` in the client repository; edit, rebuild the cloud-test build |
| 10 | Caddy sites and certificates for content and status | `tls/caddy/content.Caddyfile`, `tls/caddy/status.Caddyfile` (public certificates are issued by Caddy for the new name) | Update the site address, reload Caddy; ports 80/443 must be open for ACME HTTP-01 |
| 11 | StudioHub public URL and allowed origins | `~/studio-hub/.env` (`STUDIO_PUBLIC_URL`, `STUDIO_ALLOWED_ORIGINS`), `~/studio-hub/Caddyfile` (three host names without a scheme) | Edit, then `$C up -d --no-build --pull never --wait`; Caddy requests a new certificate |
| 12 | StudioHub Paddle notification destination | Paddle dashboard, Developer tools, Notifications: endpoint `https://<new-host>/api/webhooks/billing/paddle`; the signing secret is `STUDIO_BILLING_PADDLE_WEBHOOK_SECRET` | Edit the destination URL in the Paddle UI; if the endpoint is recreated, copy the new signing secret into the hub environment and restart `api`. Until fixed, the hub answers `503` without a secret and Paddle retries |
| 13 | GitHub App webhook URL, callback URL and setup URL | GitHub organization, Settings, Developer settings, GitHub Apps, the control-plane app, General (webhook URL, callback URL, setup URL) | Replace the old host with `<new-host>` in every field; send a redelivery from "Advanced" to check. The control-plane app private key does not change |
| 14 | Hosting-platform baseline and host registry | `/opt/hosting-platform/control-plane/baseline.json` (holds the host name), `/etc/hosting-platform/control-plane.env`, control-plane host registry | Edit `baseline.json`, restart the control plane, update the registered host address through the control-plane CLI |
| 15 | Status page monitors and `status-hosts.tsv` | `/root/status-hosts.tsv`, `/root/status-dedicated-ip`, Uptime Kuma monitors (includes the StudioHub URL) | Edit the TSV, `bash status/run.sh /root/status-hosts.tsv --url http://localhost:<kuma-port> --dry-run` then without `--dry-run` ([STATUS-PAGE.md](STATUS-PAGE.md)) |
| 16 | Monitoring and burn-in URLs | `/etc/rpg-mmo/burn-in.env` (`BURN_IN_NAKAMA_URL`, `BURN_IN_PROM_URL`), manual `.env` (`PROMETHEUS_EXTERNAL_URL`) | Edit; they are local URLs unless the old host was used |
| 17 | GitHub repository and Environment variables | Repository: `TEST_CLOUD_ENABLED`, `DEVELOP_TARGET`, `DEPLOY_HOLD_FILE`, `TEST_CLOUD_AUTO_DEPLOY`, `META_DEPLOY_ENABLED`, `META_DEPLOY_DIR`; Environment `test-cloud`: see the [list](#github-secrets-and-variables-names-only) | `gh variable set NAME --repo Cuvara/rpg-mmo-server --body <value>`; keep the gates (`TEST_CLOUD_ENABLED`, `META_DEPLOY_ENABLED`) off until step 10 |
| 18 | Self-hosted runner registrations | Organization runner list: `oracle-a1-test-cloud` (group `test-cloud`), `cuvara-vm-1` (Default), `cuvara-vm-2` (disabled) | Stop the old runner services; remove the old registrations (`gh api -X DELETE orgs/Cuvara/actions/runners/<runner-id>`); register on the new VM with a fresh short-lived token (`bootstrap.sh --phase runner`, OPERATOR-STEPS.md item 6). Group `test-cloud` stays restricted to `cd.yml@refs/heads/develop` |
| 19 | GitHub deploy key of the VM checkout | Repository deploy keys | Add the new VM's public key as read-only; delete the old key after the soak |
| 20 | Offsite configuration | `/etc/rpg-mmo/offsite.env` (`OFFSITE_S3_URI`, region), `/etc/rpg-mmo/offsite-recipients.txt` | Point `OFFSITE_S3_URI` at `s3://<new-bucket>/rpg-mmo/test-cloud`; same age recipients so old and new sets stay readable with the same identity |
| 21 | Tenant records that hold the host | `tenant/state/` registry rows and env files, tenant public endpoints and customer handover data | Re-run `tenant/endpoint-tenant.sh` per tenant and send the customers the new endpoint and certificate pin ([PILOT-ONBOARDING.md](PILOT-ONBOARDING.md)) |
| 22 | Anything outside this repository that was handed the host (owner notes, customer documents, test accounts) | Owner records | `find-host-refs.sh` cannot see these; search the owner's notes for the old host |

Row 7 and 8 carry the largest manual cost: every pinned client is refused until it has the
new certificate. Reaching a new address is not enough.

## GitHub secrets and variables (names only)

GitHub holds these; the move does not copy them because GitHub is not in the AWS account. List
them (names only) with:

```bash
gh secret list   --repo Cuvara/rpg-mmo-server --env test-cloud
gh variable list --repo Cuvara/rpg-mmo-server --env test-cloud
gh variable list --repo Cuvara/rpg-mmo-server
```

| Scope | Names | Host dependent |
|---|---|---|
| Environment `test-cloud` secrets | `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `POSTGRES_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`, `REDIS_PASSWORD`, `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `TRANSPORT_KEY`, `GRAFANA_ADMIN_PASSWORD`, `ALERTMANAGER_DISCORD_WEBHOOK_URL` | No |
| Environment `test-cloud` variables | `RPG_DEPLOY_DIR`, `COMPOSE_PROJECT_NAME`, `COMPOSE_NAME_PREFIX`, `DEPLOY_MODE`, `GATEWAY_CONTAINER_PORT`, `GATEWAY_METRICS_PORT`, `GAMESERVER_CONTAINER_PORT`, `GAMESERVER_METRICS_PORT`, `POSTGRES_PORT`, `POSTGRES_GAME_PORT`, `REDIS_PORT`, `NAKAMA_GRPC_PORT`, `NAKAMA_HTTP_PORT`, `NAKAMA_CONSOLE_PORT`, `NAKAMA_METRICS_PORT`, `GRAFANA_PORT`, `PROMETHEUS_PORT`, `OTLP_GRPC_PORT`, `OTLP_HTTP_PORT`, `GAME_DB_URL`, `MONITORING_ENABLED`, optional `BIND_INTERNAL`, `INTERNAL_BIND_ALLOW`, `GAMESERVER_CONTENT_BIND`, `GRAFANA_BIND`, `LOKI_PORT`, `NAKAMA_TLS_CERT`, `NAKAMA_TLS_KEY` | `GAMESERVER_PUBLIC_ADDR`, `PROMETHEUS_EXTERNAL_URL` (and `NAKAMA_URL` where set) |
| Repository variables | `TEST_CLOUD_ENABLED`, `DEVELOP_TARGET`, `DEPLOY_HOLD_FILE`, `TEST_CLOUD_AUTO_DEPLOY`, `META_DEPLOY_ENABLED`, `META_DEPLOY_DIR` | `META_DEPLOY_DIR` and `DEPLOY_HOLD_FILE` only if the new VM uses other paths |

No AWS access key is stored in GitHub: the VM reaches S3 through its instance role. The
ports in the table are the values in `environments.tsv`; keep both in step
([CICD.md](CICD.md)). The runner registration token is created on demand and is never stored.

## Downtime estimate

**The expected user-visible downtime is 45 to 75 minutes. Plan a 90-minute window.** This is an
estimate from existing drills and from the step sizes; it has **not been measured** for this
move (UNMEASURED).

| Block | Estimate | Reasoning |
|---|---|---|
| Hold, stop writers, final dump, offsite upload (step 3) | 5-10 min | Dump of two databases and Redis of small size; the 2026-12-09 drill restored about 85 KB, the tenant drill 12.5 MB. Upload size is the ciphertext of those |
| Bucket copy (step 4) | 3-10 min | About 64 objects of small ciphertext today; Route A is bound by the operator PC uplink, Route B by AWS. Re-measure with the dry-run size |
| Restore and stack restart (steps 5-6) | 5-8 min | Tenant restore took 1 min 17 s to smoke PASS; the fresh-VM drill spent 8 min 8 s including VM launch and a 4 min 36 s image build, both done before the window here |
| StudioHub and control-plane databases (steps 7-8) | 8-12 min | Backup, relay through the PC, restore, migrate, start |
| Repointing, new certificate, client pins (step 9) | 15-25 min | Manual and the largest block: rows 4-16 of the checklist, recreate four services, copy the certificate to every client. Let's Encrypt issuance for Caddy sites is usually seconds but depends on port 80 reachability |
| Verification, spot-check, smoke (step 10) | 8-12 min | R8 spot-check restores into scratch containers; smoke is about 40 s on a small stack |

The blocks run in sequence, so the sum is 44-77 minutes. Two things can lengthen it: a large
StudioHub or control-plane dump (transfer time) and a pinned client population that cannot be
updated quickly. Everything in steps 1-2 happens **before** the window, with the old stack serving.

The data is **not lost** by the window: writes are blocked by the hold and the stopped
writers; the loss window is zero for changes made before step 3 and the old VM keeps the same
data for rollback. Anything a player does after the writers stop is the downtime.

## Rollback

The old account stays complete until the credits end. The old stack is **stopped, not deleted**.

- **Before the cutover is declared done (steps 3-10):** restart the old writers
  (`docker start rpg-nakama rpg-gateway rpg-gameserver rpg-gameserver-map02`), clear the deploy
  hold on the old VM, and leave every client, callback and webhook on the old host (they were
  not changed, or revert rows 4-16 using the old values). Data loss is zero because the old
  databases were only read.
- **After clients moved:** data written on the new VM since the cutover exists only there.
  Take a new offsite set on the new VM, copy it back with `s3-copy.sh` (swap the source and
  destination arguments), restore it on the old VM with the same sequence as step 6, and repoint
  the checklist to the old host. This is slower than the first move; decide before further writes.
- **The old VM has no Elastic IP, so stopping it changes its address.** If the old VM is
  stopped (to save compute) and later restarted, its public address and `sslip.io` name
  change and rollback needs the whole checklist again, plus a new certificate. Keep the
  old VM **running with writers stopped** for the soak period: at least one full day, so the new
  VM's daily 03:17 UTC offsite backup is seen to land in the new bucket, and until the owner
  accepts the move. Stop it only after that, and expect a new address if it must come back.
- **Old bucket:** do not empty or delete it before the owner confirms the soak. Its lifecycle
  rule keeps expiring old sets (35 days) on its own.
- **After acceptance:** delete the old account's resources only when the credits are gone and
  the owner approves. The old account's stack, if created by CloudFormation, is removed with
  `aws cloudformation delete-stack`; the old footprint was created by hand, so remove its
  resources one by one from [INVENTORY.md](../aws/INVENTORY.md).

## What was not validated

This runbook was written from the inventory, the bootstrap, the existing DR and CD documents and
the StudioHub and hosting-platform records. The data copy, the restore into a new account, the
GitHub App and Paddle edits and the downtime figures have **not been exercised** end to end. The
first real run should be a rehearsal into a scratch stack, with the same steps and a timer, and
the estimate above corrected from it.
