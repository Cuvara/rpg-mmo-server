# Tenant density session: BLOCKED before timed runs

Record: [2026-12-17-tenant-density.md](../../../docs/measurements/2026-12-17-tenant-density.md),
sections 4 onward. Pre-registration and session HEAD:
`9ba863a90909f0fe0b692f7b147db8de0c80d237`. Session date is Asia/Bangkok; evidence timestamps are UTC.

The registered driver aborted at 2026-12-16T20:30:03Z during the image precondition check.
`server-arm.sh images-check` attempted to read `.Config.Labels` from `postgres:16.4-alpine`;
Docker reported that the field was absent, and the script printed `MISSING` and exited 4.
No image was substituted and no measurement gate was bypassed.

There are **0 timed runs, 0 smoke runs, 0 measured cells and 0 provisioned tenants**.
All controls and all N=1..20 idle/loaded cells are NOT_RUN because setup failed.
Idle maximum, loaded maximum, binding resource, fixed per-tenant footprint and latency are
**NOT_MEASURED**. The two-tenants-per-host assumption is **UNTESTED**; other host sizes are
**NOT_ESTIMATED** because no baseline or slope was measured.

The registered analyzer still ran on the empty evidence set. Its `max_n: 0` values in
[summary.json](summary.json) and the zero maxima printed in [analysis.md](analysis.md) are
initial accumulator values, **not measured density or a failed N=1**. Keep these outputs as raw
evidence; use the measurement record's interpretation.

| Evidence | Contents |
|---|---|
| `session/preflight-*` | Record commit and HEAD; instance states; absent holds; CD and runner snapshots |
| `session/artifacts.json`, `session/image-transfers.json` | Shared-stack image/plugin identity and matched transferred layers |
| `session/generator-build.txt` | Generator build identity and SHA-256; no generator was executed |
| `session/server-setup.txt` | Compose/dependency setup; Ubuntu Compose 2.40.3 retained |
| `session/abort-traceback.txt`, `session/timed-driver-state.json`, `session/driver-stdout.txt` | Setup failure, aborted outcome and full registered-driver output |
| `session/run-log.ndjson`, `session/instance-times.json` | Completed phases and both initial and cleanup-recovery lifecycle timestamps |
| `teardown/verify.txt`, `teardown/exit.txt` | Zero test containers, volumes, networks and registry rows; teardown exit 0 |
| `cleanup/cleanup.txt`, `cleanup/verify.json` | Original cleanup report: host housekeeping failed; other cleanup steps and first instance stop completed |
| `cleanup/recovery/`, `cleanup/recovery-stdout.txt` | First cleanup-only attempt: preserved the inventory and stopped on the changed-baseline-tag guard |
| `cleanup/recovery-r2/`, `cleanup/recovery-r2-stdout.txt` | Completed cleanup-only recovery: all five images present, two original tags restored, two imported IDs removed, baseline image inventory restored, apt services active and session directory absent |
| `cleanup/final-verify.json`, `cleanup/final-shared-vm.txt` | Fresh checks: dedicated instance stopped, shared VM running, 0 session SG rules, both holds absent, session directory/artifacts absent; no session-paused runner |
| `session/audit.txt` | Controller audit of public IPv4 and secret-like assignments; rerun after evidence is complete |

No registered driver was edited. The added `cleanup-recovery.py` is disclosed in record section 8
and runs housekeeping only after a cleanup-only restart, then stops the instance in `finally`.
The original failed cleanup report and empty analyzer output are retained.

Final cleanup completed at 2026-12-16T20:39:34Z with the dedicated instance verified **stopped**.
No tenant was provisioned; teardown verified all four test-resource lists empty. No session SG
rule was added, both holds are absent, and no runner was paused or needed restart. The offline
`cuvara-vm-2` predates this session. The five-image presence check confirms that Postgres and Redis
exist but have no `Config.Labels` field.
