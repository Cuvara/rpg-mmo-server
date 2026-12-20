# Move to a new AWS account

The step list for the run lead. Each step has one command or link and a time budget.
Reasoning, exact commands, the full checklist and the rollback are in
[`deploy/docs/AWS-ACCOUNT-MOVE.md`](../../deploy/docs/AWS-ACCOUNT-MOVE.md) (the "runbook").
Placeholders in angle brackets are entered at run time; no address, secret, account id or price
is stored in this repository.

**Budget: about 110 minutes in total**, of which about 58 are user-visible downtime. The budgets
are targets built from the estimates in the runbook ("Downtime estimate"); none is measured for
this move. If every step ran at the top of its estimate the total would be about 2 h 15 min.

`HUMAN` marks a gate where a person must act or approve; do not continue past it by yourself.

## Before the window (old stack keeps serving): about 50 minutes

| # | Step | Command or link | Budget |
|---|---|---|---|
| 1 | **HUMAN: owner confirms** the new account, the allowed region, Free-plan eligibility of `m7i-flex.large`, the budget email, the monthly budget limit (`BUDGET_LIMIT_AMOUNT`) and the two budget thresholds, the admin CIDR, and where the age identity and the EC2 key live | [Prerequisites](../../deploy/docs/AWS-ACCOUNT-MOVE.md#prerequisites) | 5 min |
| 2 | Deploy the footprint (VPC, security groups, instance, role, bucket, budget). Use `--enable-eip` unless the owner declines | `bash backend/deploy/aws/scripts/validate.sh`, then `bash backend/deploy/aws/scripts/deploy-footprint.sh --enable-eip --public-key-file <pub-key-file> --apply` ([step 1](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-1-deploy-the-footprint-in-the-new-account)) | 8 min |
| 3 | Add the UDP 9230 self-hairpin rule | `bash backend/deploy/aws/scripts/add-self-hairpin.sh --region <region> --instance-id <id> --group-id <sg>` | 2 min |
| 4 | Bootstrap the host: packages, Docker, users, checkout, files, sudoers, systemd units. **HUMAN: GitHub admin** supplies the short-lived runner registration token only for the runner phase, which is run **after** step 12 | [`OPERATOR-STEPS.md`](../../deploy/aws/bootstrap/OPERATOR-STEPS.md), `bash backend/deploy/aws/bootstrap/bootstrap.sh --apply --phase ...` | 20 min |
| 5 | Render the private env files and the TLS certificate for `<new-host>` | OPERATOR-STEPS.md items 3-5; `RPG_HOST_NAME=<new-host>` before the `tls` phase | 7 min |
| 6 | Bring up the **empty** stack, timers and runners stopped | `cd ~/rpg-mmo-server/backend/deploy && ./stack.sh check-secrets && ./stack.sh up` ([step 2](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-2-bootstrap-the-host-and-bring-up-an-empty-stack)) | 8 min |

## Cutover window: about 58 minutes of downtime

| # | Step | Command or link | Budget |
|---|---|---|---|
| 7 | **HUMAN: owner approves the window.** Set the deploy hold, stop the old writers, record the UTC time, take the final dump and offsite set, note the `<set-id>` and the row counts | [step 3](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-3-final-backup-in-the-old-account): `docker stop rpg-nakama rpg-gateway rpg-gameserver rpg-gameserver-map02`, `db/offsite-backup.sh --apply` | 8 min |
| 8 | Copy the ciphertext to the new bucket and verify key and size. Nothing is decrypted | `bash backend/deploy/aws/migrate/s3-copy.sh ... --apply` ([step 4](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-4-copy-the-s3-objects-to-the-new-bucket); dry run first) | 5 min |
| 9 | Restore on the new VM with the existing scripts. **HUMAN: owner** puts the age identity on tmpfs and removes it afterwards | `db/offsite-restore.sh --list`, `--set <set-id>`, then `db/restore.sh` and `db/redis-restore.sh` ([steps 5-6](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-5-confirm-the-new-vm-can-see-the-set)) | 8 min |
| 10 | Move the StudioHub libSQL database and the control-plane PostgreSQL database, encrypted with age in transit | [steps 7-8](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-7-studiohub-database) | 8 min |
| 11 | Find every remaining reference to the old host on each VM until it reports zero | `ssh <host> 'sudo bash -s -- --needle <old-host> --apply' < backend/deploy/aws/migrate/find-host-refs.sh` | 3 min |
| 12 | Repoint the host-bound items: manual and CD stack addresses, meta-deploy config, TLS certificate and pins, Caddy sites, StudioHub URL, status monitors. Register the runners now (**HUMAN: GitHub admin** token) | [checklist rows 1-20](../../deploy/docs/AWS-ACCOUNT-MOVE.md#ip-and-url-dependent-items) | 12 min |
| 13 | **HUMAN: owner** edits the external settings only the owner can reach: Paddle notification destination (row 12), GitHub App webhook, callback and setup URLs (row 13), client builds and certificate pins (rows 8-9) | checklist rows 8, 9, 12, 13, 22 | included in step 12's window; see the note below |
| 14 | Verify: `./stack.sh health` (5/5), smoke test from the operator PC, HTTPS URLs, then the R8 restore spot-check. **HUMAN: run lead's explicit go for `db-backup-restore`** before the spot-check | [step 10](../../deploy/docs/AWS-ACCOUNT-MOVE.md#step-10-verify-and-clear-the-hold): `bash host/burn-in-restore-spotcheck.sh --identity <file> --set <set-id>` | 10 min |
| 15 | One approved offsite backup from the new VM, start the timers and the runners, clear the hold, then set the gates `TEST_CLOUD_ENABLED` and `META_DEPLOY_ENABLED` last | OPERATOR-STEPS.md items 10-12 | 4 min |

Step 13 runs in parallel with steps 11-12 (it is browser work by the owner), so it adds no time if the
owner starts when the window opens. If the owner is not available, steps 7-12 can still finish; the
affected callbacks (Paddle, GitHub App) fail until step 13 is done, and Paddle retries delivery.

## After the window

| # | Step | Command or link | Budget |
|---|---|---|---|
| 16 | Soak: keep the **old VM running with its writers stopped** (it has no Elastic IP, so stopping it changes its address and makes rollback as expensive as the move). Confirm the new VM's 03:17 UTC offsite backup lands in the new bucket the next day | [Rollback](../../deploy/docs/AWS-ACCOUNT-MOVE.md#rollback) | 5 min of checking, over 1 day |
| 17 | **HUMAN: owner accepts** the move. The old account stays until the credits end; nothing in it is deleted by this list | AWS-ACCOUNT-MOVE.md, Rollback | outside the budget |

## If something fails

- Before step 14 passes: restart the old writers, clear the old hold, leave every callback on the
  old host. No data is lost, the old databases were only read ([Rollback](../../deploy/docs/AWS-ACCOUNT-MOVE.md#rollback)).
- A checksum or size mismatch in step 8 or step 9 stops that step; do not decrypt or restore.
  Rerun the copy, or take a new set (step 7).
- Restore, health or spot-check counts differ from step 7: stop and report; do not clear the hold.

## Report back

Record: the UTC times of steps 7, 12 and 15 (this gives the first **measured** downtime), the
`<set-id>`, each check with its count, the checklist rows changed, and any step that ran past its
budget. Update the "Downtime estimate" in the runbook from those numbers.
