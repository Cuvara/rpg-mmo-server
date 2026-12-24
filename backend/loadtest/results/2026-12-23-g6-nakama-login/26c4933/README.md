# G6 Nakama login under load, 2026-12-23 (raw evidence)

Record: `backend/docs/measurements/2026-12-23-g6-nakama-login.md` (pre-registered `26c49338`, hence the
`26c4933` directory). Helpers: `backend/docs/measurements/2026-12-23-g6-nakama-login/`.

- `server/<run id>/`: shared test VM side of each cell (tenant `g6nl-01`): gateway, game server and Nakama
  `/metrics` before and after, `/status`, container facts, `vmstat`, `docker stats`, Nakama account counts and
  log counts. `server/session/`: tenant provisioning, images, ports, teardown.
- `generator/<run id>/`: loadtest `result.json` (gzipped when over 500 kB), stdout/stderr, command with the
  address masked, generator `vmstat`, journal.
- `ci/`: `cd.yml` and nightly smoke state before and after each cell. `cleanup/`: hold, rules, generator stop,
  tenant purge (`manual-purge.txt`), verification. `session-state.json`: run list, NOT_RUN cells, window.
- `summary.json`: every figure of the record's section 5, recomputed by `python driver.py analyze`.

Every file passed the driver's redaction (IPv4 addresses, instance and network ids, host names, secrets) before
it was written; `python driver.py audit` scans this directory, the helpers and the record.
