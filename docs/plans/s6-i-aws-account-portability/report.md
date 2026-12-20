PENDING: PR not opened yet, CI not run

# Run report - s6-i-aws-account-portability / server (integration)

Candidate SHA: 42d4959c1320e57fea1f4d22ee89cc99708c6247   (`git rev-parse HEAD` in the QA tree: 42d4959c1320e57fea1f4d22ee89cc99708c6247 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: aws-portability: codex gpt-6.1-sol (cfn medium, bootstrap xhigh, fix round high), claude claude-sonnet-5-5 high (runbook, fix1, fix2)
Tree: C:/Workspaces/UnityIndie/int-aws-account-portability (integration checkout, branch feat/deploy/aws-account-portability)

Diff under test: `git diff b53e2b53..42d4959c` (base = origin/develop), 38 files, 2841 insertions, 0 deletions.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| aws-portability | inventory doc complete, no IPs/secrets/prices | PASS | `backend/deploy/aws/INVENTORY.md` covers compute, networking, storage, identity, budget, DHMC, an "absent" list and a 14-row old-to-new mapping table. Scan of all 2841 added lines: 0 IPv4 literals other than `0.0.0.0/0` and the template's own `10.42.x` VPC ranges, 0 twelve-digit account IDs, 0 `$<digits>`/USD amounts, 0 access-key, private-key or age-secret patterns. The old account ID is redacted (`rpg-mmo-offsite-<old-account-id>`). The budget limit and thresholds are parameters only |
| aws-portability | IaC recreates every inventoried resource with parameters | PASS | Every mapping row resolves to a resource in `backend/deploy/aws/cloudformation/footprint.yaml`: Vpc, Subnet, Igw, AttachIgw, RouteTable, DefaultRoute, RouteAssoc, TestSg, LoadgenSg, ImportedKey, Bucket, Role (inline `offsite-upload-only`), Profile, TestInstance, LoadgenInstance, Eip, Budget, DhmcRole, Dhmc. The UDP 9230 self-hairpin is documented as an operator post-step (`scripts/add-self-hairpin.sh`) because the address is assigned at launch. Account-specific values (AdminCidr, BucketSuffix, KeyPairName, PublicKeyMaterial, instance types, EIP/loadgen toggles, budget email/limit/thresholds, Ami, CloudInitSeed) are parameters; `AWS::SSM::ServiceSetting` confirmed LIVE in the CloudFormation registry (`aws cloudformation describe-type`, required properties SettingId and SettingValue present) |
| aws-portability | bootstrap script covers every manual VM change or lists it as an operator step | PASS | `bootstrap/bootstrap.sh` phases: packages docker sysctl users sudoers files checkout env systemd tls runner platform. `bootstrap/OPERATOR-STEPS.md` lists what only a person can do (before apply, runner registration and owner-only material, after apply, remaining host settings, with an explicit "nothing else to recreate" statement for Docker daemon config, limits, logrotate, journald and cron). Container rehearsal ran all 23 phase invocations (see Checks) |
| aws-portability | migration runbook with URL/IP-dependent items checklist and downtime estimate | PASS | `backend/deploy/docs/AWS-ACCOUNT-MOVE.md`: 10 steps, "IP and URL dependent items" table with 22 rows (line 354), GitHub secrets and variables by name only, "Downtime estimate" 45-75 min (plan a 90-minute window) with per-block reasoning, explicitly marked UNMEASURED, plus Rollback and "What was not validated". Short step list in `backend/docs/operations/move-to-new-aws-account.md` |
| aws-portability | CHANGELOG entry | PASS | `backend/deploy/CHANGELOG.md` Unreleased: one "Added" entry (AWS account portability) and one "Fixed" entry (review fixes), Keep a Changelog format |

## Checks
`run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-aws-account-portability --paths <38 changed files> --tier fast --dry-run` output: "Checks: none registered for these paths - nothing to verify." The plan's own checks were therefore run directly:

| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | aws cloudformation validate-template | PASS | `bash backend/deploy/aws/scripts/validate.sh` exit 0: `Validation summary: CloudFormation=PASS cfn-lint=NOT_INSTALLED IP-literal-guard=PASS` (aws-cli 2.43.3) |
| fast | cfn-lint (part of validate.sh when installed) | PASS | cfn-lint 1.64.0 installed for QA into the user Python site; `cfn-lint backend/deploy/aws/cloudformation/footprint.yaml` exit 0, 0 findings |
| fast | deploy-footprint dry run | PASS | `deploy-footprint.sh --enable-eip --enable-loadgen --region ap-southeast-2` with placeholder env (documentation CIDR, `example.invalid` email): exit 0, `Dry run complete: validate-template only; no resources changed.`, printed command shows `AdminCidr=<redacted> BudgetEmail=<redacted> BudgetLimitAmount=<redacted>` |
| fast | shellcheck clean on new scripts | PASS | ShellCheck 0.9.0 (WSL) on 11 scripts (`scripts/{add-self-hairpin,deploy-footprint,inventory,validate}.sh`, `migrate/{find-host-refs,s3-copy}.sh`, `bootstrap/bootstrap.sh`, `bootstrap/test/run-dry-run.sh`, `bootstrap/host/{ci-runner-fence,ci-runner-gate,rpg-hold-check}`): exit 0, 0 findings |
| fast | bootstrap script dry run in a local container/WSL | PASS | `docker build --no-cache -f backend/deploy/aws/bootstrap/test/Dockerfile -t rpg-bootstrap-qa:42d4959c .` on the WSL Docker engine 29.7.1 (Docker Desktop not running): build exit 0, 23 `bootstrap: phase` lines, a full dry run, a real apply of packages/users/sudoers/files, a rerun of users/sudoers/files, visudo `parsed OK` for 3 sudoers drop-ins, final `PASS: dry run plus real package/user/sudoers/file installation and rerun` and the declared `SKIP` line for systemd activation, Docker Engine, swap/sysctl, runner registration. The 20 log lines matching error/fail are apt package names (`liberror-perl`) and systemd tmpfiles `Failed to resolve user 'systemd-network'` noise inside the container, not bootstrap failures |
| external | CI green on the PR | NOT_RUN | No PR exists yet; checked by the integrator in the deliver step (`gh pr checks <pr> --watch`) |

## Regressions
- `backend/deploy/tests` (pytest, Windows Python 3.14): 428 passed, 15 failed, 34 skipped, 766 subtests passed in 419.40 s.
- The 15 failures are all in `tests/test_disk_hygiene.py` (7) and `tests/test_burn_in_collect_install.py` (8). None of the scripts those tests exercise is changed by this diff.
- Control arm at base b53e2b53 (exported with `git archive` into a scratch directory, same Windows Python): the same two files give 15 failed, 70 passed, 3 skipped.
- On Linux (WSL python3) at the candidate the same two files give 88 passed, 5 subtests passed. The failures are Windows host behaviour, not caused by this change.

Failing at base: `tests/test_disk_hygiene.py` and `tests/test_burn_in_collect_install.py` on Windows (FAIL_AT_BASE) - 15 tests depend on Linux host behaviour; they pass on Linux
Fixed: none

## Edge and failure cases
- `validate.sh` IP-literal guard - template copy with `10.42.1.0/24` replaced by `203.0.113.0/24` - exit 1, `Validation summary: FAIL (IP literal guard)`
- `deploy-footprint.sh --bogus` - unknown option - exit 2 with usage
- `deploy-footprint.sh` with no `ADMIN_CIDR`, stdin `/dev/null` - exit 1, no message (the interactive `read` prompt fails silently in a non-interactive shell; see Findings)
- `migrate/s3-copy.sh`, `migrate/find-host-refs.sh`, `scripts/add-self-hairpin.sh`, `scripts/inventory.sh` with no arguments - each exit 2 with usage or `region, instance-id and group-id required`
- Bootstrap idempotency - rerun of users/sudoers/files phases in the rehearsal - succeeds with the host contract preserved

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - external, after push in the deliver step
- Real deployment into a second AWS account, S3 copy and restore - `deploy-footprint.sh --apply`, `s3-copy.sh --apply` - outside QA scope and stated as not exercised in `aws/README.md` "Limits" and AWS-ACCOUNT-MOVE.md "What was not validated"

## Findings
- backend/deploy/aws/scripts/deploy-footprint.sh:58 nit: with `ADMIN_CIDR` unset in a non-interactive shell, `read -p` fails and `set -e` exits 1 with no message. Expected fix: fail with `set ADMIN_CIDR` when stdin is not a terminal.
- backend/deploy/aws/INVENTORY.md:33-36 nit: the mapping table keeps old EC2 instance and security group IDs. They are not IPs, secrets or prices, so the criterion holds, but they are old-account identifiers like the redacted account ID. Expected fix: optional redaction in a follow-up.

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate C:\Users\duycu\.claude\plans\s6-i-aws-account-portability.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none. Notes: subtasks fix1, fix2 and runbook were SAME_MODEL (single verify).
- Commands the gate printed: `git push -u origin feat/deploy/aws-account-portability`; `gh pr create --base origin/develop --head feat/deploy/aws-account-portability --title 'AWS account portability: rebuild the whole AWS footprint in a new account quickly (IaC + migration runbook)' --body-file <report.md>`; `gh pr checks <pr> --watch`. The integrator runs them in the integration checkout, with `--base develop` (the branch name GitHub expects).

## PR
- URL: not opened yet at report commit time; see the first line of the sent report
- Title: AWS account portability: rebuild the whole AWS footprint in a new account quickly (IaC + migration runbook)
- Base: develop   Head: feat/deploy/aws-account-portability

## CI
Command: `gh pr checks <pr> --watch`
Final state: not run at report commit time; see the first line of the sent report and the PR checks

## Cost
- Sessions: 13 (task lead; 6 implementer sessions: cfn, bootstrap, runbook, codex fix round, fix1, fix2; 3 review sessions; 2 task QA sessions; integrator with integration QA)
- Models: implementers codex gpt-6.1-sol (medium, xhigh, high) and claude-sonnet-5-5 high; lead claude-opus-5-5 medium; review claude-opus-5-5 high; task QA claude-sonnet-5-5 high; integrator and integration QA claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
