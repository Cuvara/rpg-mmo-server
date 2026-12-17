# Burn-in review fixes, round 1

Fixed all five findings in `burn-in-start__review__2c97b9e1d45d.md` before installation.
No files were staged or committed; the branch remains `test/measure/burn-in-burn-in-start`.

Changes:

- `backend/deploy/host/burn-in-analyze.py`: Docker-error rows preserve the previous container map and last-seen state and skip container events and OOM checks, while host reboot checks continue; missing-container rows are counted as information. R2 is INCOMPLETE without any valid container snapshot. Persistent OOM flags generate one transition event; pre-existing flags in the first valid snapshot are information. A changed finish time while OOM remains true generates a new event.
- `backend/deploy/host/burn-in-collect.sh`: re-list containers and retry inspect once after failed or invalid inspect output, including partial JSON from removal races. Persistent failure remains a `docker_inspect` error. Systemd timestamp collection sets `TZ=UTC` and `LC_ALL=C`.
- `backend/deploy/tests/test_burn_in_analyze.py`: nine new tests cover missing/partial collection data, preserved state and intervals, real restarts and OOM after gaps, host reboots during collection errors, entirely unavailable container data, pre-existing and persistent OOM, changed finish times, and timer-phase coverage. The Docker-error test includes four subcases.
- `backend/deploy/tests/test_burn_in_collect.py`: three new tests cover partial inspect followed by successful retry, bounded persistent inspect failure, and UTC service timestamps with an inherited Asia/Bangkok timezone.
- `backend/docs/measurements/2026-12-17-burn-in.md`: pre-register the corrected R2 rules, describe UTC service timestamp collection, document seven missing hourly slots of practical R3 tolerance, and use `sudo tail` for the root-owned evidence directory. Docker-error rows continue to count toward R3 host/probe coverage.
- `backend/deploy/docs/RUNBOOK-CLOUD-VM.md`: document collection retry and analysis semantics and fix the privileged evidence-read command.
- `backend/deploy/CHANGELOG.md`: record the corrections and regression coverage.
- `docs/plans/burn-in/fix-1-report.md`: this handoff evidence.

Validation:

```powershell
wsl.exe -e bash -lc 'cd /mnt/c/Workspaces/UnityIndie/test-measure-burn-in-burn-in-start && RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie python3 -m unittest discover -s backend/deploy/tests -p "test_burn_in_*.py" -v'
```

WSL Python 3.12.3: **85 tests run, 85 passed, 0 failures, 0 errors, 0 skipped** (5.379 s).
Module totals: analyzer 41, collector 15, installer/unit 17, restore spot-check 12.
This includes 12 new test methods over the existing 73; subcases are not counted as separate methods.
The dispatch explicitly requested the WSL test run, overriding the older spec's syntax-only instruction.

```powershell
wsl.exe -e bash -lc 'cd /mnt/c/Workspaces/UnityIndie/test-measure-burn-in-burn-in-start && bash -n backend/deploy/host/burn-in-collect.sh && RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie python3 -m py_compile backend/deploy/host/burn-in-analyze.py backend/deploy/tests/test_burn_in_analyze.py backend/deploy/tests/test_burn_in_collect.py'
git diff --check
```

Syntax: **1 Bash file and 3 Python files passed**; whitespace check: **0 findings**.
The collector's embedded Python was also executed by all 15 collector tests.

Limitations and remaining work:

- These are offline tests using fakes: no VM installation, collector start, backup or restore, live Docker/systemd test, or workflow invocation was performed in this fix round.
- START and END remain unset in the pre-registration; the run lead must commit the reviewed fixes before installation and record START and END after starting the collector. An exact burn-in end time does not yet exist.
- The restore spot-check remains subject to the existing explicit `db-backup-restore` authorization; this fix round did not execute it.
- No new out-of-scope findings.
