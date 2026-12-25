# G6 Nakama login, round 2: session scripts (2026-12-25 record)

Plan and rules: [`../2026-12-25-g6-nakama-login-r2.md`](../2026-12-25-g6-nakama-login-r2.md) sections 1-3.
Adapted from [`../2026-12-23-g6-nakama-login/`](../2026-12-23-g6-nakama-login/) (never edited). These
scripts only execute the pre-registered plan; a change after data is listed as a deviation in the
record's results section.

| File | Runs on | What |
|---|---|---|
| `driver.py` | operator workstation | inspect, SSH access, binary reuse check (`build`, no compile), prepare (throwaway tenant, generator start, temporary rule; **no** window-long deploy hold), cells in the registered order with a per-cell deploy hold and runner state, immediate re-run of an INVALID 100-player cell, fetch with redaction, cleanup, generator stop, verify-cleanup, audit |
| `server-arm.sh` | shared test VM | `setup` (tenant `g6nl-02`), `start` / `stop` per cell, `teardown` (stop, deprovision, purge, then the documented manual volume removal after a no-user check if purge fails), `cleanup` |
| `gen-arm.sh` | generator | one `loadtest` per cell, `-join gateway` through TLS, `-auth nakama` or `presigned` |
| `analyze.py` | workstation | per-cell validity and figures (run ids `g6n2-*`), runner state per cell, Nakama share per pair, gateway auth gate on the Nakama cells; `--self-test` runs offline |

Slot times are arguments (`YYYY-MM-DDTHH:MMZ`), stored by `prepare` in `session-state.json`:

```
python driver.py inspect
python driver.py authorize-ssh server; python driver.py authorize-ssh generator   # only if not covered
python driver.py build          # reuses the 2026-12-23 binary after the sha256 and source-identity check
python driver.py prepare --slot-start 2026-12-24T18:50Z --slot-end 2026-12-24T20:35Z --last-cell 2026-12-24T20:05Z
python driver.py cells          # idle, then two rounds; per round 100, 50, 25 x (pre-ramp, nak-ramp, nak-churn)
python driver.py cleanup; python driver.py finish-cloud; python driver.py verify-cleanup
python driver.py analyze; python driver.py audit
```

`G6NL_MAX_CELLS=<n>` limits the cells of one `cells` call (the first record's D4: the workstation's
memory reaper killed a background driver; run `cells` in the foreground and resume with the same command).

Offline checks: `python -B -m py_compile driver.py analyze.py`, `python -B analyze.py --self-test`,
`bash -n server-arm.sh gen-arm.sh`.
