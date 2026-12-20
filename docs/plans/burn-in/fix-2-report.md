# Burn-in review fixes, round 2

Addressed all six findings in `review-2-findings.md` against candidate `73c3332c`, before the burn-in START.
The branch remains `test/measure/burn-in-burn-in-start`; no files were staged, committed or stashed.

Changed paths and findings:

- `backend/deploy/host/burn-in-analyze.py`: a changed `started_at` on the same container id produces `manual_start` when the restart count has not increased, including a Docker reset from 3 to 0. Operator-declared windows longer than 2 h are ignored and reported in `information.rejected_planned_windows`; exactly 2 h remains allowed. Scheduled runs with empty, null or missing conclusions are reported in `in_progress_run_ids` and leave R1 INCOMPLETE, including after END; a completed bad run still makes R1 FAIL. Invalid individual container entries are excluded and counted in `information.invalid_container_entries` without discarding valid containers, host, timer or probe evidence from that snapshot.
- `backend/deploy/host/burn-in-collect.sh`: rejected container names become stable `redacted-<12-hex-id>` placeholders, with the short error code `container_name_redacted`. Their counts and timestamps remain available, other entries remain intact, and rejected names are never logged.
- `backend/deploy/tests/test_burn_in_analyze.py`: seven new test methods cover the 3-to-0 restart-count reset, the inclusive 2 h limit and rejection above it, pending smoke runs after END and after seven successes, completed failures alongside pending runs, and preservation of snapshots with invalid individual entries. The invalid-entry test has seven subcases.
- `backend/deploy/tests/test_burn_in_collect.py`: one new test method checks stable redacted names across snapshots. The existing redaction test now also checks preserved counts, timestamps and a healthy neighboring container.
- `backend/docs/measurements/2026-12-17-burn-in.md`: R1/R2 text now matches the analyzer. START must be strictly before 08:00 UTC or strictly after 18:00 UTC, with installation margin, so seven daily runs are expected given the observed 09:41Z-16:02Z creation span. Phase 2 waits at least 30 min after END and refreshes unfinished workflow evidence. R4 cites the VM's observed `systemctl list-timers rpg-offsite-backup.timer` values (last `2026-12-16 03:19:07 UTC`, next `2026-12-17 03:17:28 UTC`) and identifies the difference from the documented 04:15 timer plus 300 s random delay. The DR document and VM timer were not changed.
- `backend/deploy/docs/RUNBOOK-CLOUD-VM.md`: documents redaction, invalid-entry handling, restart-count resets, the installation time restriction and the phase-2 wait.
- `backend/deploy/CHANGELOG.md`: records the round-2 fixes.
- `docs/plans/burn-in/fix-2-report.md`: this handoff evidence.

Validation:

```powershell
wsl.exe -e bash -lc 'cd /mnt/c/Workspaces/UnityIndie/test-measure-burn-in-burn-in-start/backend/deploy/tests && RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie python3 -m unittest test_burn_in_collect test_burn_in_collect_install test_burn_in_analyze test_burn_in_spotcheck'
```

**93 tests run, 93 passed, 0 failures, 0 errors, 0 skipped**, in 5.634 s (exit 0).
Module counts: collector 16, installer/unit 17, analyzer 48, restore spot-check 12.
Eight new test methods bring the previous 85 to 93; subcases are not counted as separate methods.
The latest review findings explicitly requested this WSL run, overriding the older syntax-only instruction in the implementation spec.

```powershell
wsl.exe -e bash -lc 'cd /mnt/c/Workspaces/UnityIndie/test-measure-burn-in-burn-in-start && bash -n backend/deploy/host/burn-in-collect.sh && RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie python3 -m py_compile backend/deploy/host/burn-in-analyze.py backend/deploy/tests/test_burn_in_analyze.py backend/deploy/tests/test_burn_in_collect.py'

git diff --check
```

Syntax checks: **1 Bash file passed, 3 Python files passed** (exit 0).
The collector's embedded Python also executed in its 16 passing tests.
Whitespace check: **0 findings** (exit 0).

Limitations and remaining work:

- These are offline tests with fakes. VM installation/start (`sudo bash backend/deploy/host/install-burn-in-collect.sh`) is **NOT_RUN** in this fix round: the lead must review and commit the pre-registration and fixes first; this worker is prohibited from committing. No live workflow was invoked or VM timer changed.
- START and END remain unset. At installation, record START from the first snapshot, require it to be strictly outside 08:00-18:00 UTC, and calculate END = START + 168 h. An exact end timestamp does not exist yet. Schedule phase 2 no earlier than END + 30 min.
- The restore spot-check command remains documented in the record's section 6 for day 3-5 and is **NOT_RUN**. The existing explicit `db-backup-restore` authorization remains the run lead's responsibility.
- The backup-timer observation is the source supplied by the latest review; this worker did not refresh it on the VM.
- No new out-of-scope findings.
