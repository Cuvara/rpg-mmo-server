# Pilot onboarding dry run, 2026-12-15: NOT RUN on the cloud test VM

Procedure under test: [`../PILOT-ONBOARDING.md`](../PILOT-ONBOARDING.md). Planned target: the AWS cloud
test VM used by [`2026-12-15-tenant-deploy.md`](2026-12-15-tenant-deploy.md) and
[`2026-12-14-tenant-backups.md`](2026-12-14-tenant-backups.md), with a throwaway tenant id `pob1215` and a
throwaway StudioHub org of the same slug.

Placeholders only: no IP, no host name, no secret, no password, no certificate pin, no server key.
Times are UTC.

## Outcome

**The live dry run did not happen.** The VM was not reachable and the dispatch does not allow widening
access. Of the 7 procedure steps, **0 are PASS on the VM**, 1 sub-step (3.2 dry run) is PASS locally, and the
rest are NOT_RUN. The procedure is therefore **unproven**: it was written from the sources and scripts, and
checked only against the local `provision` dry run and the StudioHub source tree.

## Access findings

| Probe | Result |
|---|---|
| SSH to the VM with the key the earlier drills used (`BatchMode`, 15 s connect timeout) | `Connection timed out` on port 22 |
| Read-only `aws ec2 describe-security-group-rules`, port 22 rules of the VM's group | 2 rules remain: `sgr-0ffd803087253cfe7` ("owner SSH 2026-12-08 (A4 cleanup)") and `sgr-07950d58ac2b509ce` (no description). The temporary rule `sgr-0924fcac3bf4957f6` seen in the tenant-deploy drill is gone. The operator machine's current address is not covered by either rule (inference from the timeout; the CIDRs were not read or recorded) |
| StudioHub checkout (`StudioHub`, branch `main`, HEAD `e31c48a`) searched for `org.provision` and `org_provisioned` | No match in that stale local checkout. StudioHub `origin/main` contains PR #17 (org provisioning and forced password change); the local result does not describe `origin/main`. The Hub on the VM is still an older build and needs updating before step 2 |

No firewall rule, key or credential was added or changed. Nothing was run on the VM, so no existing stack
was touched.

## Expected observations, written before running

| Step | Expected |
|---|---|
| 1.1-1.4 | Host numbers, no hold, newest tenant manifest `result=success` or no tenant timer yet (the tenant timer was not installed after the 2026-12-14 drill), no active alerts (`GatewayRedisUnreachable` tolerated, #578) |
| 2.1-2.3 | Hub on the VM lacks `studio.org.provision`: **expected FAIL at 2.1** until the Hub is updated; with an updated Hub, org created once, temporary password shown once, `conflict` on a repeat |
| 3.1-3.2 | Plugin absent on a fresh checkout; `provision` dry run prints slot 0, 18 ports, `TLS: on`, `Secrets: generated`, `Limits:` line, writes nothing; `--apply` prints a fingerprint |
| 3.4 | Env file stays mode 600; two `grep` lines show `require` and the public address |
| 3.5-3.7 | `start --build-plugin --apply` then `APPLIED`; `deploy` smoke `7 passed, 0 failed, 3 skipped`; four log lines present |
| 3.6 | Only three ports with a wildcard bind. Provider rules: **not added** in this dry run |
| 4 | Pin file and fingerprint from `tenant/state/tls/<tenant>/`; reveal by `grep` of the env file |
| 5 | Verify the backup and notifier `RPG_DEPLOY_DIR` drop-ins and backup environment-file path before enabling the timer; `sudo systemctl start rpg-tenant-backup.service` backs up every registered tenant and writes this tenant's `result=success` row and off-host set |
| 7 | `stop` then `deprovision --apply` keeps volumes; throwaway volumes removed by name |

## Results

| Step | Result | Reason and, for NOT_RUN, the command the owner runs |
|---|---|---|
| 1.1 Host capacity | NOT_RUN | No SSH. Owner: `nproc; free -m; df -h / /var/lib/docker /var/backups; ./tenant/tenant.sh list; docker stats --no-stream` on the VM |
| 1.2 Deploy hold | NOT_RUN | No SSH. Owner: the step 1.2 block, then set an own hold with the RUNBOOK-CLOUD-VM §12 command |
| 1.3 Backups green | NOT_RUN | No SSH. Owner: `systemctl list-timers rpg-tenant-backup.timer rpg-offsite-backup.timer --no-pager; sudo ls -1t /var/backups/rpg-mmo-tenants/runs/ \| head -3` |
| 1.4 Alerts quiet | NOT_RUN | No SSH. Owner: `curl -fsS 'http://127.0.0.1:9093/api/v2/alerts?active=true&silenced=false&inhibited=false'` on the VM |
| 2.1 Hub has the feature | **FAIL (stale local source check only)** | The local StudioHub `main` checkout at `e31c48a` lacked org provisioning; `origin/main` contains PR #17. The VM Hub remains an older build; its running feature check is NOT_RUN without SSH. Step 2.1 tells the operator to verify and update the Hub first |
| 2.2-2.3 Org, first password | NOT_RUN | Needs a Hub with PR #17 and a staff session. Owner: update the Hub (`studiohub-aws-vm.md`, "Update images"), then `studio orgs provision --help` and the console dialog, with slug and tenant id `pob1215` |
| 3.1 Prerequisites | NOT_RUN | No SSH |
| 3.2 `provision` dry run | **PASS (local checkout, not the VM)** | Exit 0. Output matched the text of step 3.2: slot 0, 18 ports `20000`-`20017`, `TLS: on (per-tenant self-signed ...)`, `Secrets: generated` (15 keys, all `<random>`), a sorted `Limits:` line, isolation preflight with every printed port `free`. Nothing was written (`tenant/state` did not exist afterwards). Runbook fix: the preflight prints an `environments.tsv` warning for a tenant; step 3.2 now says it is expected |
| 3.2 `provision --apply` and fingerprint | NOT_RUN | Not run locally on purpose: `--apply` writes a certificate and secrets into the checkout. Owner: step 3.2 on the VM |
| 3.3-3.5 Know, edit env, start | NOT_RUN | No SSH |
| 3.6 Public endpoint and firewall | NOT_RUN | No SSH, and the dispatch forbids adding provider rules. Owner: step 3.6 items 1-3 with the three rule ids recorded |
| 3.7 Deploy and smoke | NOT_RUN | No SSH. The deploy mechanism itself is PASS in [`2026-12-15-tenant-deploy.md`](2026-12-15-tenant-deploy.md); `GAMESERVER_SEALED=require` and the four log lines of this procedure were not exercised there with the 3.4 edit sequence |
| 3.8 Tenant watch registration and probe | NOT_RUN | No SSH. Owner: after `./tenant/tenant.sh start <tenant> --apply`, check registration warnings; on the platform stack run `docker compose --profile monitoring --profile tenant-watch up -d` with the same `TENANT_WATCH_DIR`, require `Watch: on` in `./tenant/tenant.sh status <tenant>`, both `rpg_tenant_probe_up` series at 1, and the three rules of step 3.8 |
| 3.9 Release hold | NOT_RUN | No hold was taken |
| 4.1-4.5 Handover data, pins, key reveal, client flags | NOT_RUN | No tenant exists. The flags were copied from RUNBOOK-CLOUD-VM §13 step 5 and not run against a client |
| 5.1-5.2 Backup enrolment and first set | NOT_RUN | No SSH; the tenant timer was not installed on the VM after the 2026-12-14 drill, so step 5.1 is expected to be needed. Owner: set and verify both checkout-path drop-ins and the environment-file path using step 5.1, then `sudo systemctl start rpg-tenant-backup.service` and verify the unit result and this tenant's manifest row and off-host set using step 5.2 |
| 6 Contract checklist | NOT_RUN | An owner-and-document step, not executable in a drill. Reviewed against ADR 0001, K1 conditions 7 and 8: no price, CCU or availability figure appears in the text |
| 7.1-7.3 Offboarding | NOT_RUN | No tenant exists |

Counts: 1 PASS (local), 1 FAIL (stale local source check), 18 NOT_RUN rows.

## Cleanup and existing stacks

Nothing was created on the VM or in StudioHub, so there is nothing to remove: no tenant, no volume, no
image, no org, no provider rule. Locally, the `provision` dry run created no files. The before and after
container snapshot of `studio-hub`, `rpg-mmo-meta` and `rpg-mmo-test-cloud` (`rpg-tc-*`) is **NOT_RUN**:
without SSH there is no baseline, and no command touched those stacks.

## Runbook changes this dry run caused

1. Step 3.2: documented the expected `environments.tsv` preflight warning.
2. "Dry run and what it changed": now states that the VM dry run did not happen and that steps 2 to 7 are
   unproven.

No step was found wrong by a live run, because none ran.

## Review corrections (not a live run)

The first verification review found two backup procedure errors. Steps 5.2 and 7.1 now start the configured
systemd service so the root-only backup environment file is loaded; that service backs up every registered
tenant. Step 5.1 now sets and verifies `RPG_DEPLOY_DIR` drop-ins for the backup service and its failure
notifier before enabling the timer, rather than assuming their shipped default matches the checkout.
The corrected installation, first set and final set remain **NOT_RUN** on the VM; the results above are
unchanged.

1. Corrected the StudioHub finding: PR #17 is on `origin/main`; only the local checkout read during the drill was stale, while the VM Hub still needs updating.
2. Replaced manual tenant watching with automatic start registration, the shared `TENANT_WATCH_DIR`, platform `tenant-watch` profile, probe/rule checks and stop/deprovision removal; live verification remains NOT_RUN without SSH.
3. Made the negative sealed test a direct tenant-scoped smoketest with both TLS pins and an expected `encoding_cannot_seal` refusal, without deployment or automatic rollback; live verification remains NOT_RUN without SSH.
4. Corrected export validation to open both root-only meta and gamestate dumps under sudo and require successful `pg_restore --list` results; live verification remains NOT_RUN without SSH.

## What the owner needs to do to finish this drill

1. Re-open SSH to the VM for the operator's address with the owner's own rule (the dispatch forbids this
   session from adding one), or hand the drill to a session that has it.
2. Update the Hub on the VM to a build that contains the org provisioning (PR #17), then create the
   throwaway org `pob1215`.
3. Run the procedure literally, recording each result in a copy of this file. Remove the tenant volumes by
   name after `deprovision`, disable the test owner user in the Hub (the Hub has no org delete), and show the
   three existing stacks unchanged.
