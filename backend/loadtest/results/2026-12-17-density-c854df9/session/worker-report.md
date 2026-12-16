# Session 2 worker report

## Changed paths

- `backend/docs/measurements/2026-12-17-tenant-density.md`: appended sections 12-16 with session facts, validity limitations, density brackets, footprint, estimates, cleanup recovery and run index. Sections 1-11 are preserved byte-for-byte at the section prefix.
- `backend/loadtest/results/2026-12-17-density-c854df9/`: new append-only session evidence, run artifacts, analysis tables, and cleanup receipts.
- No committed driver under `backend/docs/measurements/2026-12-17-tenant-density/` was edited. The session HEAD comparison is 8/8 identical.

## Evidence counts

- 51 server runs discovered; 49 valid analyzer runs and 2 excluded runs (smoke short-window/instrument and N=1 idle generator-bound attempt).
- 27 valid idle cell repeats for N=1..9; N=10 tenant-start failure before a timed run.
- 18 valid loaded cell repeats for N=1..6; one valid N=7 run with six tick stop reasons.
- 3 valid c0 controls; c0post controls NOT_RUN after the registered tenant-start stop.
- 217 JSON captures validated (tenant status traces parsed by their final JSON object), 310 NDJSON files and 28,993 NDJSON rows parsed.
- Audit: 0 secret/public-address findings.
- Syntax checks: 3 Python helper files and 1 shell recovery file, 0 errors. Test suites: NOT_RUN per implementation dispatch; verify session owns them.

## Measured outcome

- Idle: max 9 / first fail 10, tenant-start due exhausted Docker predefined address pools.
- Loaded: max 6 / first fail 7, tick S2; N=7 worst p99 35.71 ms against 8.33 ms.
- Loaded memory slope 221.4 MiB per tenant; idle slope 214.8 MiB; disk drop 94 MiB per tenant-up.
- 2-tenant idle and loaded cells passed the registered analyzer checks (three valid repeats each), but loaded received-snapshot ratio is unavailable with `-gameserver-metrics ''` and is disclosed.

## Cleanup

- Original teardown purge failed on backup-root permission; this is retained as a failed operation.
- Cleanup-only recovery reran the official purge for dens-10 through dens-01 with a writable session backup root: 10 purge exits 0, 27 named volumes removed, all test inventories empty, image inventory identical to baseline.
- Instance stopped; SG rules revoked and verified absent; density hold cleared; apt services active; session directories and artifacts removed; no runner paused or restarted.

## Limitations / out of scope

- N=0 Docker stats loop has no sleep and contaminates CPU baseline; c0post unavailable.
- Loaded received-snapshot ratio is absent; loaded validity does not prove that criterion.
- Latency probe includes per-connection TLS context construction.
- N=10 did not run due Docker address-pool exhaustion; no claim about N=10 service memory.
- No product capacity ceiling, price, long-term disk growth, real combat, alternate-host measurement or isolation verdict.
