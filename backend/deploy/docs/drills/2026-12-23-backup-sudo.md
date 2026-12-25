# Drill 2026-12-23: release backup as the deploy account, through a root-owned sudo wrapper

Task `s13-platform-gaps/srv-backup-sudo`. This record covers why the release backup of a platform tenant failed on
the cloud test VM, the design that fixes it, the commits and tests, and the live proof on the VM. It contains no IP
address, host name, instance id, bucket name, key path or credential value: the VM is `<vm-host>` and the offsite
bucket is `<bucket>`. All times are UTC on 2026-12-23.

## Symptom

The platform transport runs `bash tenant/backup-tenants.sh --apply --tenant <id>` as the deploy account `hp-deploy`
(not root, member of `docker`) before a release. Every such backup failed, for two reasons that hold at the same time:

- The backup root `/var/backups/rpg-mmo-tenants` is `root:root` mode `0700`. It is owned by the root backup timer, so
  `hp-deploy` cannot create a dump directory in it.
- The offsite settings (`TENANT_OFFSITE_S3_BASE` and the related keys) existed only in root's systemd unit
  environment. A process of `hp-deploy` never saw them, so even a writable backup root would have skipped the offsite
  copy.

## Diagnosis (read-only)

Read-only inspection of the VM between 17:31:07Z and 17:31:38Z, through a temporary SSH access rule (no changes made
on the host).

- The platform tenant tree (`/srv/hosting-tenants/backend/deploy`) is owned by the deploy account. A sudoers rule that
  let `hp-deploy` run `backup-tenants.sh` from that tree as root would be a root escalation: the account could edit
  the script, or any script it sources, and then run it as root. The rule must point at a path that only root can
  write.
- `/etc/rpg-mmo/tenant-backup.env` already existed as `root:root` mode `0600`, with the offsite keys. No new secret
  location is needed.
- The platform tenant registry is empty (header only). The root timer reads the operator tree (the registry of the
  operator account), not the platform tree.

## Design

Decision of the run lead: a sudoers drop-in lets the deploy account run exactly one command as root. The backup root
stays `root:root` `0700`, and the offsite settings never leave root's reach.

1. **Root-owned wrapper and root-owned code copy.** `/usr/local/sbin/rpg-tenant-backup` (`root:root` `0755`) runs the
   backup from a root-owned copy of the scripts in `/usr/local/lib/rpg-tenant-backup`, not from any tree the deploy
   account can write. The copy holds only the closure the backup needs: `tenant/backup-tenants.sh`, `tenant/lib.sh`,
   `tenant/secrets.sh`, `db/backup.sh`, `db/redis-backup.sh`, `db/offsite-backup.sh`, `monitoring/notify.sh` and
   `.env.example`, plus a `COMMIT` record when the bootstrap phase is given a commit. The wrapper takes exactly
   `--apply --tenant <id>` (id rule of `backup-tenants.sh`), refuses unless it runs as root, refuses any closure file
   or parent directory (up to `/`) that is a symlink, has the wrong type, belongs to another user than root, or is
   writable by group or other, and then runs the copy with `env -i` and a fixed environment. It reads no value from
   the caller's environment.
2. **Regular-expression sudoers rule.** One line, validated with `visudo -c -f` before install and `visudo -c` after:
   `hp-deploy ALL=(root) NOPASSWD: /usr/local/sbin/rpg-tenant-backup ^--apply --tenant [a-z0-9][a-z0-9-]*$`. The
   argument pattern is a sudo 1.9.10+ regular expression that has to match the whole argument string, so there is no
   wildcard to escape through, and on an older sudo the rule fails closed. Installed as `root:root` `0440` by the new
   bootstrap phase `tenant-backup` of `backend/deploy/aws/bootstrap/bootstrap.sh`, which touches only the code copy,
   the wrapper and `/etc/sudoers.d/rpg-tenant-backup`. The wrapper checks the id again, because sudo also lets one
   joined argument and a double hyphen through (`--apply --tenant a--b`).
3. **Env-file loader.** When `backup-tenants.sh` runs as root, it loads the offsite settings from
   `/etc/rpg-mmo/tenant-backup.env`, the same file the root timer uses. The loader fails closed: a missing file, a
   symlink, a non-regular file, an owner other than root, or a mode other than `0600`/`0400` refuses the run before
   any work; the inode is re-checked on the opened descriptor. Only an allowlist of keys is accepted; duplicate keys
   and malformed lines are refused; a variable already set in the environment wins. Messages name keys or line
   numbers, never values. The success line prints only a key count. Offsite uses the instance role, so the file holds
   no credential.
4. **Root-only identity rule** (blocking finding of verify 1, below). The wrapper points the root backup at the age
   identity of `hp-deploy`, a private key that stays owned by `hp-deploy` mode `0600` and is never copied.
   `tenant_secrets_config` required the identity to be owned by the effective user, which root is not.
   `tenant/secrets.sh` now accepts a foreign-owned identity only when the effective uid is 0 (read from a function
   seam, not from an environment variable) and the file is a regular, non-symlink, readable file with no group or
   other bits. The rule for any other user is unchanged.

## Fix

| Commit | Change |
|---|---|
| `fd3904b5` | `backup-tenants.sh` loads the root-only env file and fails closed (mode, owner, symlink, missing file, allowlist, duplicate keys, quoting, values never printed); tests in `backup_test.sh`. |
| `7767c453` | Wrapper `host/rpg-tenant-backup`, template `templates/sudoers-tenant-backup`, bootstrap phase `tenant-backup`, root `0600` rendering of the env file, rehearsal and `test_sudoers_backup.py`. |
| `618d3636` | `DISASTER-RECOVERY.md`: release tenant backup through the sudo wrapper. |
| `9863cf10` | `.env.example` joins the code copy (the MinIO secret keys are derived from it), the bootstrap phase records the commit in `COMMIT` (and removes a stale record), docker probe timeout and sudoers test repairs. |
| `3c425a82` | Verify 1 fixes: the root-only identity rule in `tenant/secrets.sh`; `backup-tenants.sh` refuses a symlinked or non-regular secrets ciphertext or TLS key ciphertext (step `env`) and copies with `cp -P` plus a re-check; the upgrade step for an old `root:hp-deploy` `0640` env file in `DISASTER-RECOVERY.md` and `OPERATOR-STEPS.md`; an end-to-end container test that runs the real installed closure through `sudo -n`. |

Verify 1 (review at `9863cf10`) returned FAIL with one blocking finding, which the stub-based tests had hidden: the
wrapper runs as root but the identity belongs to `hp-deploy`, so every real run would have stopped at step `env`
with `Tenant secrets identity must be owned by the effective user`. It also raised a medium (an existing host whose
env file is `root:ubuntu 0640` would fail every nightly backup after a checkout update: documented upgrade step and
tested refusal) and a low (symlinked ciphertext sources: refused). Verify 2 (review and QA at `3c425a82`) returned
PASS with no blocking finding.

## Tests

Run in WSL against `3c425a82` (QA of verify 2) with `RPG_FACTORY_WORKSPACE` set.

| Suite | Result |
|---|---|
| `tests/tenant/backup_test.sh` | PASS, 37 cases, 0 failures |
| `tests/tenant/secrets_test.sh` | PASS, 65 cases, 0 failures (5 new: foreign-owned identity as root) |
| `tests/tenant/rotate_test.sh` | PASS, 28 cases, 0 failures |
| `tests/tenant/deploy_test.sh` | PASS, 80 cases, 0 failures |
| `tests/tenant/logs_test.sh` | PASS, 22 cases |
| `tests/tenant/restore_test.sh` | PASS, 21 cases, 0 failures |
| `tests/test_sudoers_backup.py` (pytest, Docker) | 41 passed, 0 skipped (the container classes ran: template, 14 sudo refusals, `sudo -l` shows only the wrapper rule, `visudo -c`, end to end through the real installed closure) |
| `aws/bootstrap/test/run-dry-run.sh` (bootstrap rehearsal, run in the image build) | PASS: `PASS: dry run plus real package/user/sudoers/file/tenant-backup installation and rerun`. The build client was later killed by the session's memory-pressure guard before the layer commit; the step itself had completed and its container exited 0. |
| `tests/tenant/tenant_test.sh` | NOT_RUN: long suite, skipped for the memory window of the host |

The rehearsal and the container tests use a stub for the tools that need a real tenant stack (`age`, `docker`,
`aws`), so the container end-to-end run stops at step `postgres` by design. Full success is proven only by the live
backup below.

## Live window: 21:02:57Z-21:04:41Z

Temporary SSH access rule 21:02:57Z-21:04:41Z. Both hold files were read first (none held). Deploy hold taken
21:03:44.9Z with a 25-minute expiry and cleared 21:04:38.2Z; both hold files absent afterwards. The apply ran at
21:03:47Z, with a dead-man rollback timer (15 minutes) armed at 21:03:47Z and disarmed at 21:04:06Z after the checks
passed (`rollback timers left: 0`).

State before: wrapper, code copy and sudoers file absent; backup root `root:root` `700`; env file `root:root` `600`;
free disk 6.8G of 48G (86% used). A `--dry-run` of the phase printed the plan, including `visudo -c`, and installed
nothing.

Apply: `bootstrap.sh --phase tenant-backup` over an archive of `3c425a82` exited 0 (`visudo -c`: OK, all files
parsed). Result: wrapper `root:root` `755`, code copy `root:root` `755` with eight files `root:root` `644` and a
`COMMIT` record (`3c425a82…`), sudoers file `root:root` `440`. The operator account's own sudo still worked.

Rule installed (the same line as the template):

```
hp-deploy ALL=(root) NOPASSWD: /usr/local/sbin/rpg-tenant-backup ^--apply --tenant [a-z0-9][a-z0-9-]*$
```

Every sudo case, run as `hp-deploy` with `sudo -n`:

| Case | Expected | Observed |
|---|---|---|
| `sudo -n -l` | the existing chown rule plus only the wrapper rule | exit 0; `(root) NOPASSWD: /usr/bin/chown 65532\:65532 *` and `(root) NOPASSWD: /usr/local/sbin/rpg-tenant-backup ^--apply --tenant [a-z0-9][a-z0-9-]*$` |
| positive: `--apply --tenant s13-probe` (tenant not registered) | sudo allows; the wrapper runs as root, loads the env file, stops at the registry | exit 1; `tenant-backup: loaded env file /etc/rpg-mmo/tenant-backup.env (6 keys)` then `Tenant s13-probe is not registered` |
| no arguments | refused by sudo | exit 1; `sudo: a password is required` |
| `--apply` only | refused by sudo | exit 1; `sudo: a password is required` |
| one extra argument | refused by sudo | exit 1; `sudo: a password is required` |
| wrong order (`--tenant <id> --apply`) | refused by sudo | exit 1; `sudo: a password is required` |
| id with `;` | refused by sudo | exit 1; `sudo: a password is required` |
| id with a subshell `$(...)` | refused by sudo | exit 1; `sudo: a password is required` |
| id with a backtick | refused by sudo | exit 1; `sudo: a password is required` |
| id with a space | refused by sudo | exit 1; `sudo: a password is required` |
| upper-case id | refused by sudo | exit 1; `sudo: a password is required` |
| id with a double hyphen (`a--b`, sudo allows) | refused by the wrapper | exit 2; `usage: rpg-tenant-backup --apply --tenant <id>` |
| one joined argument `--apply --tenant <id>` (sudo allows) | refused by the wrapper | exit 2; `usage: rpg-tenant-backup --apply --tenant <id>` |
| environment injection (`TENANT_STATE_DIR=...`) | refused by sudo | exit 1; `sudo: sorry, you are not allowed to set the following environment variables: TENANT_STATE_DIR` |
| other command | refused by sudo | exit 1; `sudo: a password is required` |
| script path in the deploy tree | refused by sudo | exit 1; `sudo: a password is required` |
| run as the operator account (`-u`) | refused by sudo | exit 1; `sudo: a password is required` |
| `sudoedit` | refused by sudo | exit 1; `sudo: a password is required` |
| existing chown rule still present | exit 0 | exit 0; `/usr/bin/chown 65532:65532 -- /nonexistent-probe` |

Root copy, run as root: the loader and a dry run against the operator registry printed
`tenant-backup: loaded env file /etc/rpg-mmo/tenant-backup.env (6 keys)` and a `DRY RUN` line for the operator tenant
(containers, dump directory, offsite target with the bucket masked), exit 0.

Real backup of the operator tenant through the root copy, 21:04:09Z to 21:04:26.8Z: exit 0,
`tenant bklaunch: success (offsite)`; the run manifest lists step `offsite`, result `success`, offsite set id
`20261223T210414Z`. No value of the env file appeared in any output.

State after, and again after the hold was cleared (21:04:38.5Z): backup root `root:root` `700`, env file `root:root`
`600`, sudoers file `root:root` `440`. Free disk 6.8G before, 6.7G during, 7.2G of 48G at the end (86% used).

## Windows

| What | Start | End | Purpose |
|---|---|---|---|
| Temporary SSH access rule | 17:31:07Z | 17:31:38Z | read-only diagnosis |
| Temporary SSH access rule | 21:02:57Z | 21:04:41Z | live apply and checks |
| Deploy hold | 21:03:44.9Z | 21:04:38.2Z | live apply (25-minute expiry set) |
| Dead-man rollback timer | 21:03:47Z | 21:04:06Z | armed before the apply, disarmed after the checks |

Each access rule was revoked at the end time above. The window was short and no other change was made to the VM.

## Limits and follow-ups

- **Full success through sudo for a platform tenant is not proven.** The platform registry is empty, so the sudo
  positive case reached `Tenant s13-probe is not registered` as root, after the wrapper loaded the env file. The
  successful real backup ran for the operator tenant through the same root copy, run as root, not through the sudo
  rule. The release re-run of task `hp-first-release-backup` proves the complete path (sudo, wrapper, platform
  tenant, offsite). The platform transport change (`sudo -n` on this exact path) belongs to that task.
- **Existing `chown` rule.** The bootstrap rule `hp-deploy ... /usr/bin/chown 65532\:65532 *` (from the cloud
  bootstrap, not this task) lets the deploy account chown any path to 65532, including the files of the root code
  copy. The effect is a denial of service only: the wrapper then refuses to run. Follow-up: restrict the path
  argument of that rule.
- **The root copy goes stale.** It is a copy, not a link to the tree. Rerun `bootstrap.sh --phase tenant-backup` (with
  the new commit in `RPG_TENANT_BACKUP_COMMIT`) after each merge that touches the closure files.
- **Check-then-read.** Root reads the age identity and the secrets store by path in directories that `hp-deploy`
  controls, so a swap between the check and the read stays possible. The result is at most a failed decrypt or an
  age parse error, with no content printed; it gives no more than the `docker` group already gives `hp-deploy`.
- **Offsite manifest git sha.** The copy has no Git metadata, so `db/offsite-backup.sh` records the git sha as
  `unknown` in the offsite manifest. The `COMMIT` file of the copy holds the commit.
- **Optional hygiene.** The wrapper keeps the caller's working directory (`cd /` before the `exec` would remove that);
  no script on the backup path reads a relative file today.
- **Existing hosts.** A host whose env file is `root:ubuntu 0640` must run the upgrade step (`chown root:root`, then
  `chmod 0600`, on `/etc/rpg-mmo/tenant-backup.env`) before the timer checkout moves to this commit. The test VM file
  was already `root:root` `0600`.
