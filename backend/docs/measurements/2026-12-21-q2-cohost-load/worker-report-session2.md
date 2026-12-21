# cohost-load session 2 worker report

Status **BLOCKED**, F2 `provision-plan` not established; verdict **INCONCLUSIVE**.
The amended F4 passed. The setup helper used an unprivileged read of the protected
live tenant registry and stopped with `PermissionError` before any tenant command.
This is incomplete instrumentation/access, not evidence of an occupied tenant id
or unhealthy service. All arms remain NOT RUN; no performance claim follows.

Changed paths, all inside the assigned subtask paths:

- `backend/docs/measurements/2026-12-21-q2-cohost-load.md`: appended section 6 only; sections 1-5 preserved.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/session2.py`: preparation controller, deploy hold, generator build/start, tracked SG rules and cleanup.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/remote.py`: session-local archive/registry/tooling/tenant preparation and teardown helper; stopped during registry inspection.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/resume2.py`: applied task lead instruction to leave the generator running for lane E, resuming only this session's hold/rules.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/finalize2.py`: evidence summary, append-only section 6 and audit.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/worker-report-session2.md`: this report.
- `backend/loadtest/results/2026-12-21-q2co-1de99ba/`: **50** scrubbed evidence files, including **48** JSON files, summary and audit.

Checks ran with `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`. Python commands
use `C:/Users/duycu/AppData/Local/Python/pythoncore-3.14-64/python.exe` and a cache
prefix outside the repository.

| Check / exact command or evidence | Result |
|---|---|
| `python.exe -m py_compile backend/docs/measurements/2026-12-21-q2-cohost-load/session2.py backend/docs/measurements/2026-12-21-q2-cohost-load/remote.py backend/docs/measurements/2026-12-21-q2-cohost-load/resume2.py backend/docs/measurements/2026-12-21-q2-cohost-load/finalize2.py` | **4/4** syntax compilations PASS, 0 errors |
| `python.exe backend/docs/measurements/2026-12-21-q2-cohost-load/finalize2.py audit-write`, then `... audit` | **48/48** JSON files parsed, 0 errors; **50** result files, **4** Python sources, **1** report and **1** appended record region scanned; **7** identifier/secret patterns, **0** findings |
| `rg --pcre2 -n` with the seven audit patterns against `backend/loadtest/results/2026-12-21-q2co-1de99ba/` | exit **1**, **0** matches, expected no-match exit; initial invocation without PCRE2 rejected the lookarounds and was corrected |
| Prefix comparison against `git show 1de99ba5:backend/docs/measurements/2026-12-21-q2-cohost-load.md` (in audit) | **1/1** sections-1-5 prefix preserved after CRLF/LF normalisation |
| `git diff --check` | exit **0**, **0** findings |
| `git rev-parse <8ead4b86 or 1de99ba5>:<path>` for `backend/deploy`, `backend/loadtest/load`, `backend/loadtest/cmd`, `backend/shared` | **4/4** source-tree pairs equal; no source change between registration and amendment |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o <temporary>/loadtest ./cmd/loadtest` in the archived source | **2/2** builds succeeded, identical SHA256 `961274fe1f1fd8fab7b78401fe9d912571431a18818943d4ef590c15da0d033c`; binary copied to generator, no load process started |
| AWS generator `start-instances --dry-run` / `stop-instances --dry-run` | **2/2** permissions granted; real start from stopped recorded |
| `gh run list --repo Cuvara/rpg-mmo-server --workflow cd.yml --limit 100 --json databaseId,status,conclusion,createdAt,updatedAt` | **2** snapshots of **100** rows each, **0** active in either; repeated rows are not claimed as distinct runs |
| Amended F4 baseline / final meta comparison | **17/17** containers passed baseline check; **17/17** identities/images/state/StartedAt/restart/OOM/health unchanged |
| Temporary SG cleanup by rule id | **3** SSH /32 rules created across probe/execution, **3** revoked, **0** remaining; **0** UDP rules created |
| Tenant Docker cleanup checks by label and prefix | **0** containers, **0** volumes, **0** networks; **6/6** commands succeeded |
| Session directory cleanup | **2/2** exact directories removed and verified absent; no tenant env/secret/backup created |
| Hold cleanup | **2/2** paths absent at **2026-12-21T03:37:19.835208Z**, task lead notified before record writing via reply receipt `msg_c4ff6f16ba6c` |
| Generator final state | **1/1 running**, intentionally handed to **lane E** under instruction `msg_387cf35255c6`; lane E owns stopping it; not claimed stopped |
| Registered measurement arms | **0/8** mandatory, **0/1** optional, **0/2** smokes; **0** valid A, **0** valid B, **0** invalid runs |
| `tenant/tenant.sh provision q2co --tier standard` (dry/apply), `tenant/tenant.sh start q2co` (dry/apply) | **NOT_RUN**, protected registry inspection stopped setup before any tenant command |
| `tenant/tenant.sh stop q2co --apply`, `deprovision q2co --apply`, `purge q2co --waiver q2-cohost-load-test-tenant --apply` | **NOT_RUN**, no tenant created; no purge claimed |
| Registered `loadtest -join direct -sealed -encoding proto -movement cluster -baseline-entities 300 -duration 60s -warmup 5s -ramp 20 -players 25 ...` and paced docker-stats samplers | **NOT_RUN**, setup stopped before tenant start or timed harness construction |
| `bash -n` | **NOT_RUN**, no shell file edited |
| `go test`, `dotnet test`, deployment test suites | **NOT_RUN**, task explicitly reserves suites for the verify session |

Limitations: no per-container tick, CPU/memory, downstream, snapshot, host-busy,
database, P1-P10, S1-S4, A/B comparison, drift or attribution result exists. Global
live tenant state remains unverified; the empty local session registry is not a
claim about the protected live registry. The helper's unprivileged read is an
instrumentation limitation that a future setup must address explicitly, without
changing live-state permissions. The snapshots do not establish a full hour of
event coverage or the seven-day burn-in.

Other setup findings: a separate read-only probe found `age` and `age-keygen` but
no default operator tenant-secrets identity, which the current archived scripts
require at provision apply. No identity was read or generated. Source inspection
shows F13's purge after a dry deprovision plan leaves a registered tenant that
purge refuses; this was not executed. Pre-existing swap occupancy was **770.60
MiB** and the root filesystem about **47.4 GiB**, differing from the approximate
pre-registration environment; no host setting changed.

The original controller was stopped by its verified, session-owned PID while
waiting for SSH, before tenant setup, to apply the new generator handover
instruction. The resumed controller renewed the same hold, reconstructed only
our recorded rules and performed cleanup with **0 errors**. Burn-in tenant
interference window **NONE**: provision/start/purge timestamps are all null,
meta containers unchanged, timer left active. The generator started at
**2026-12-21T03:29:39.074318Z** and was handed over running at
**2026-12-21T03:37:27.063241Z**; it sent no game load.

The task lead must resolve setup access, the missing tenant identity, and the
unexecuted F13 sequence before another run. TIER-SIZING, READINESS documents,
changelogs and issue #566 are outside this worker's paths and remain unchanged;
no gate may close from this result. No stage, commit, stash, merge or push was made.
