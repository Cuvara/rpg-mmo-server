# AWS footprint: rebuild in any account

This directory rebuilds the rpg-mmo cloud test footprint (one VM, its network, the offsite
backup bucket, the uploader role and the budget) in a new AWS account, and moves the data
into it. Start with [`../docs/AWS-ACCOUNT-MOVE.md`](../docs/AWS-ACCOUNT-MOVE.md); the short step
list is [`../../docs/operations/move-to-new-aws-account.md`](../../docs/operations/move-to-new-aws-account.md).

## Index

| Path | What it is |
|---|---|
| [`INVENTORY.md`](INVENTORY.md) | What the old account contained, and how each resource maps to the template. No addresses, secrets or prices |
| [`cloudformation/footprint.yaml`](cloudformation/footprint.yaml) | CloudFormation template for every inventoried resource. All account-specific values are parameters |
| [`scripts/validate.sh`](scripts/validate.sh) | `validate-template`, `cfn-lint` when installed, and a guard that rejects IP literals in the template |
| [`scripts/deploy-footprint.sh`](scripts/deploy-footprint.sh) | Validates, or with `--apply` creates or updates the stack. Reads the admin CIDR and budget values from the environment; optional flags `--enable-eip`, `--enable-loadgen`, `--public-key-file`, `--bucket-suffix`, `--key-pair-name`, `--instance-type`; never prints the CIDR, email or public key |
| [`scripts/add-self-hairpin.sh`](scripts/add-self-hairpin.sh) | Adds the UDP 9230 rule from the VM's own current public address (needed after launch and after every address change) |
| [`scripts/inventory.sh`](scripts/inventory.sh) | Read-only capture of an account's footprint (`inventory.sh <region>`), to compare old and new |
| [`bootstrap/`](bootstrap/) | Host bootstrap for a fresh Ubuntu 24.04 VM: `bootstrap.sh` (dry run by default), cloud-init, host scripts, env templates, [`OPERATOR-STEPS.md`](bootstrap/OPERATOR-STEPS.md) for what only a person can do, and a container rehearsal |
| [`migrate/s3-copy.sh`](migrate/s3-copy.sh) | Copies the encrypted offsite objects from the old bucket to the new one through a local directory, and verifies key and size. Nothing is decrypted |
| [`migrate/find-host-refs.sh`](migrate/find-host-refs.sh) | Finds files on a host that still name the old public host or address, printing only paths, line numbers and key names |

## Principles

1. **Parameters at deploy time.** The administrator CIDR, budget email and thresholds, optional
   public key, bucket suffix, instance types and the Elastic IP choice are stack parameters or
   environment variables read when the command runs. None is written to a file in this repository.
2. **No state file.** CloudFormation keeps the stack state in the account. There is no Terraform
   state, no local lock and nothing to carry between accounts. The old account was created by hand
   and has no stack.
3. **Free plan.** The default instance types are the Free-plan eligible ones observed in the old
   account. Eligibility is an account condition, not a template guarantee; check it before
   applying (`aws ec2 describe-instance-types --filters Name=free-tier-eligible,Values=true`).
   There is no NAT gateway; the Elastic IP is optional.
4. **No secrets.** No access key, private key, password, age identity or token is stored here or
   in the stack. The VM reaches S3 through an instance role that can list, get and put under one
   prefix and cannot delete. Secrets come from the owner's store or GitHub at run time.
5. **Dry run first.** The scripts that change state or read host files (`deploy-footprint.sh`,
   `bootstrap.sh`, `migrate/s3-copy.sh`, `migrate/find-host-refs.sh`) are a dry run unless
   `--apply` is given. `validate.sh` and `inventory.sh` are read-only. `add-self-hairpin.sh`
   adds one security group rule when run.
6. **Old account stays.** Nothing here deletes anything in the old account. The only change
   to it is an optional, temporary bucket policy (AWS-ACCOUNT-MOVE.md, step 4, Route B).
7. **No addresses, account ids or prices in the repository.** `scripts/validate.sh` rejects IP
   literals in the template; the other documents use placeholders.

## Quick start

```bash
export ADMIN_CIDR=<admin-cidr> BUDGET_EMAIL=<email> BUDGET_ACTUAL_THRESHOLD1=<n1> BUDGET_ACTUAL_THRESHOLD2=<n2>
bash backend/deploy/aws/scripts/validate.sh
bash backend/deploy/aws/scripts/deploy-footprint.sh --enable-eip            # validation only
bash backend/deploy/aws/scripts/deploy-footprint.sh --enable-eip --apply
bash backend/deploy/aws/bootstrap/bootstrap.sh --dry-run
```

## Checks

```bash
wsl.exe -e shellcheck backend/deploy/aws/migrate/*.sh backend/deploy/aws/scripts/*.sh
bash backend/deploy/aws/scripts/validate.sh
```

## Limits

Nothing in this directory has been exercised end to end in a second account: the template was
validated and linted, the bootstrap was dry-run and checked statically, and the migration
scripts were syntax-checked. The first real move is the rehearsal, and the downtime in
AWS-ACCOUNT-MOVE.md is an estimate until then.
