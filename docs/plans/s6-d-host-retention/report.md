PENDING: PR not opened yet, CI not run

# Run report - s6-d-host-retention / server (integration)

Candidate SHA: 8d53c3dd9e9afa8fb5f5620a4ae7056b6ea5c1a3   (`git rev-parse HEAD` in the QA tree: 8d53c3dd9e9afa8fb5f5620a4ae7056b6ea5c1a3 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: host-retention@retired: codex gpt-6.1-sol, host-retention@offsite: codex gpt-6.1-sol, host-retention@docs: claude-sonnet-5-5, lead fixes: claude
Tree: C:/Workspaces/UnityIndie/int-host-retention (shell tests ran in a fresh WSL Ubuntu clone checked out at the candidate SHA)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| host-retention | offsite DB dump retention 35 days configured and documented, with dry run | PASS | `backend/deploy/db/offsite-backup.sh:61` `OFFSITE_RETENTION_DAYS:-35`, `:62` `OFFSITE_PRUNE_MODE:-script`, `:63` `OFFSITE_KEEP_MIN:-7`; dry run is the default (`:58` `APPLY=0`, `--apply` to act). `docs/DISASTER-RECOVERY.md:934` settings table, `:1013-1030` Variant B lifecycle 35 days and 36500 superseded, `:1064` lifecycle JSON `"Days": 35`. `offsite_backup_test.sh` passed 187 failed 0. The VM `/etc/rpg-mmo/offsite.env` is not changed yet: that is a run-lead-authorized real-run step (listed in the lead report). |
| host-retention | retired env files pruned after 30 days by a timer, with dry run and tests | PASS | `backend/deploy/tenant/prune-retired.sh:15-16` (`APPLY=0`, `TENANT_RETIRED_ENV_DAYS:-30`), `systemd/rpg-tenant-retired-prune.timer` (`OnCalendar=*-*-* 05:30:00 UTC`, `Persistent=true`), `.service` runs `prune-retired.sh --apply`. `prune_retired_test.sh: RESULT=PASS (9 cases, 0 failures)`; `tenant_test.sh` has the tombstone/reuse-secrets case; `purge_test.sh: RESULT=PASS (27 cases, 0 failures)`. Docs: `docs/TENANTS.md` "Retired env retention". |
| host-retention | VM dry-run results recorded; no real deletion without run-lead authorization | PASS | Lead state `host-retention/vm-dryrun.txt` (2026-12-17T04:09:59Z): current config `retention would delete: nothing` rc=0; target 35/lifecycle `nothing (lifecycle mode ...)` rc=0; keep-min probe 12 sets, would delete 5, keep newest 7 (dry run); retired pruner `0 eligible, 0 pruned, 0 kept`. All runs are DRY RUN. Real-run commands listed for the run lead. |
| host-retention | #618 updated | PASS | `gh issue view 618 --json comments`: https://github.com/Cuvara/rpg-mmo-server/issues/618#issuecomment-7795190869 (2026-12-17T04:32:02Z) with changes, VM dry-run results (bucket name redacted) and real-run steps. |

## Checks
`run-checks.py --repo server --tier fast` (RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie), evidence `server-20261217T113815-28068-4f37b96e.json`:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.db shell-syntax | PASS | exit 0 |
| fast | server.db migrator-tests | PASS | total=16, passed=4, failed=0, skipped=12, discovered=16 |
| external | server.db cd-backup | HUMAN_REQUIRED | external: cd.yml db-migrate job |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| plan | shell tests: `bash backend/deploy/tests/tenant/tenant_test.sh` (WSL Ubuntu, git clone at 8d53c3dd) | PASS | `RESULT=PASS (178 cases, 0 failures)`, rc=0; sub-suites: deploy_test 73/0, 36 passed 0 failed, backup_test 18/0, prune_retired_test 9/0, offsite_backup_test passed 187 failed 0, restore_test 21/0, export_test 31/0, purge_test 27/0 |
| plan | CI green on the PR | NOT_RUN | no PR yet; the integrator opens it after this verdict and records CI in the run report |

## Regressions
- Suites outside the owned paths that ran: none beyond `tenant_test.sh` (which aggregates deploy, backup, restore, export, purge suites - all PASS, counts above).

Failing at base: none known for these suites (base develop CD run failure is known_failing and unrelated, per lead report)
Fixed: none

## Edge and failure cases
- Shell tests on an extracted `git archive` tarball without git history: deploy_test 24 failures and offsite case "manifest git_sha is a sha or unknown" failed. Cause: the suites need a real git checkout (rev-parse). Re-run on a real git clone at the candidate SHA: 0 failures. Environment artifact, not a defect.
- Keep-min with incomplete sets, empty lifecycle prefix, lifecycle mode never deletes, tombstone refusal on `--reuse-secrets`: covered by offsite_backup_test (187) and tenant_test cases; all pass.
- Unreadable bucket lifecycle (AccessDenied): VM dry run B2 prints the AWS error and says to verify as operator; rc=0, nothing deleted.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not opened yet (step 4 of the integrator).
- cd-backup - external cd.yml job - HUMAN_REQUIRED.

## Findings
- none blocking. Known non-blocking items from the lead report: `state/retired/<id>.tls` dirs have no age pruning (follow-up); StudioHub `docs/retention.md` host table update is in another repo; prune_retired_test cases 02 and 06 fail on Git Bash/NTFS only (Linux CI unaffected).

QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha 8d53c3dd9e --by claude --state PASS`.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s6-d-host-retention.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none
- Commands the gate printed: `git push -u origin chore/deploy/host-retention`; `gh pr create --base origin/develop --head chore/deploy/host-retention --title 'rpg-mmo-server: align host backup and retired env retention with the owner-set periods (#618)' --body-file <report>` (run with `--base develop`, the branch name GitHub expects); `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: align host backup and retired env retention with the owner-set periods (#618)
- Base: develop   Head: chore/deploy/host-retention

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Real-run steps for the run lead (need authorization, human gate db-backup-restore)
Nothing has been deleted and the VM config is unchanged. After merge, with the VM checkout updated:

```bash
cd ~/rpg-mmo-server && git pull
sudo sed -i 's/^OFFSITE_RETENTION_DAYS=.*/OFFSITE_RETENTION_DAYS=35/' /etc/rpg-mmo/offsite.env
echo 'OFFSITE_PRUNE_MODE=lifecycle' | sudo tee -a /etc/rpg-mmo/offsite.env
sudo bash -c 'set -a; . /etc/rpg-mmo/offsite.env; set +a; ~/rpg-mmo-server/backend/deploy/db/offsite-backup.sh'   # dry run: expect mode lifecycle, nothing deleted
# bucket lifecycle rule: an operator with bucket admin applies the aws s3api put-bucket-lifecycle-configuration step in DISASTER-RECOVERY.md Variant B
sudo install -m 644 backend/deploy/systemd/rpg-tenant-retired-prune.{service,timer} /etc/systemd/system/ && sudo systemctl daemon-reload
bash backend/deploy/tenant/tenant.sh prune-retired     # dry run
sudo systemctl enable --now rpg-tenant-retired-prune.timer
```

## Cost
- Sessions: 8 (task lead x2, implementers x3: retired, offsite, docs; verify sessions x2; integrator x1)
- Models: implementers codex gpt-6.1-sol (retired xhigh, offsite medium), claude-sonnet-5-5 medium (docs); lead, verify and integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
