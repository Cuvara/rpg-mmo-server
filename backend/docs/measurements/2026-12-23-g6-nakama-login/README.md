# G6 Nakama login session scripts (2026-12-23)

Plan and rules: [`../2026-12-23-g6-nakama-login.md`](../2026-12-23-g6-nakama-login.md) sections 2-3
(pre-registered in `26c49338`). These scripts only execute that record; they were written after the
pre-registration commit and before any run. A change after data is listed in the record's results
section with its reason.

| File | Runs on | What |
|---|---|---|
| `driver.py` | operator workstation | inspect, SSH access, build, prepare (hold, throwaway tenant, generator start, temporary rule), cells in the registered order, fetch with redaction, cleanup, generator stop, verify-cleanup, audit |
| `server-arm.sh` | shared test VM | `setup` (tenant `g6nl-01` by `tenant.sh` with a session-local `TENANT_STATE_DIR` and age identity in `/dev/shm`), `start` / `stop` per cell (readiness, pre-run host check, metric scrapes, samplers, container facts, Nakama log counts), `teardown` (stop, deprovision, purge, verify), `cleanup` |
| `gen-arm.sh` | generator | one `loadtest` per cell, `-join gateway` through TLS, `-auth nakama` or `presigned` |
| `analyze.py` | workstation | per-cell validity and figures, Nakama share per pair (record 3.2), gateway auth gate on the Nakama cells; `--self-test` runs offline |

Order:

```
python driver.py inspect
python driver.py authorize-ssh server; python driver.py authorize-ssh generator   # only if not covered
python driver.py build
python driver.py prepare        # only inside the slot 09:45Z-11:15Z
python driver.py cells          # idle, then two rounds of pre-ramp / nak-ramp / nak-churn at 25, 50, 100
python driver.py cleanup; python driver.py finish-cloud; python driver.py verify-cleanup
python driver.py analyze; python driver.py audit
```

Offline checks: `python -B -m py_compile driver.py analyze.py`, `python -B analyze.py --self-test`,
`bash -n server-arm.sh gen-arm.sh`.
