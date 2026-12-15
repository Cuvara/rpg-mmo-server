# Save-on-removal under a 25-player simultaneous release after the #545 fix (2026-12-15)

Raw results of the #545 fix measurement on the AWS test stack (manual stack, compose project
`rpg-mmo-meta`), with a separate-host generator. The record (claim, expected values written before
the run, how it ran, deviations, results, verdict, follow-ups, clean-up) is
[`backend/docs/measurements/2026-12-15-churn545-fix.md`](../../../docs/measurements/2026-12-15-churn545-fix.md).
Append-only evidence: never edit or delete a run directory; add a new one.

- Server: develop as deployed, both map servers on `rpg-mmo/gameserver-dotnet:dev`, image id
  `sha256:ae798d7cdb370c68cd6443340443b14c6902ed73c99d6251dfde5eaae021868d`, revision `2f24ae0a`
  (after the #565 merge `66ba602b`). `GAMESERVER_DB_MAX_POOL_SIZE=8`, `GAMESERVER_SAVE_CONCURRENCY=4`.
  Role and database `gamestate` connection limit 20. Not changed by this task.
- Generator: `loadtest` at `2fb2ce80` (`vcs.modified=false`), sha256
  `93f38870594510c3ddc167ef4ecf7d2a78c73047e6ffda8fd4acf5e07f97391a`, on its own VM in the server's VPC.
- Common flags: 25 sealed Go bots, `-join direct -movement cluster -tick-rate 15 -warmup 30s
  -duration 600s -baseline-entities 300`, enemy AI on. Churn cells add `-churn-interval 3s
  -churn-hold 30s -churn-offline 5s`. The exact command is in each `command-loadtest.txt`.

## Runs and verdicts

| Run id | Cell | Final burst | persistcheck | Retries / final failures / raw `53300` | Peak `gamestate` conns | Rejoins | Verdict |
|---|---|---|---|---|---|---|---|
| `churn545-smoke-20261215T175611Z` | pre-check, 5 bots, 60 s | 5 `kind=hold` | 5 match | 0 / 0 / 0 | 5 | n/a | not a cell |
| `churn545-c0-r1-20261215T180049Z` | C0 control, `-teardown abrupt` | 25 `kind=hold` | 25 match | 0 / 0 / 0 | 5 (map01 4) | n/a | **PASS** |
| `churn545-c1-r1-20261215T181419Z` | C1 graceful churn, `-teardown graceful` | 25 `kind=release` | 25 match | 0 / 0 / 0 | 5 (map01 4) | 200/200 | **PASS** |
| `churn545-c2-r1-20261215T182805Z` | C2 abrupt churn, `-teardown abrupt` | 25 `kind=hold` | 25 match | 0 / 0 / 0 | 5 (map01 4) | 200/200 | **PASS** |
| `churn545-c0-r2-20261215T184226Z` | C0 control | 25 `kind=hold` | 25 match | 0 / 0 / 0 | 5 (map01 4) | n/a | **PASS** |
| `churn545-c1-r2-20261215T185555Z` | C1 graceful churn | 25 `kind=release` | 25 match | 0 / 0 / 0 | 5 (map01 4) | 200/200 | **PASS** |
| `churn545-c2-r2-20261215T190944Z` | C2 abrupt churn | 25 `kind=hold` | 25 match | 0 / 0 / 0 | 5 (map01 4) | 200/200 | **PASS** |

`churnjudge-2fb2ce8.*` in the four churn runs is a G5 continuity read, not part of the #545 verdict:
C2 r1 has one `damaged_not_restored` sample (an entity frozen at hp 0 came back respawned), record
section 6.2. Runner `Runner.Worker` start bursts inside C1 r1, C1 r2 and C2 r2 are record deviation D2.

## What each run directory holds

From the generator: `result.json` (with the `teardown` block), `loadtest-stdout.txt`, `loadtest.err`,
`loadtest-exit.txt`, `command-loadtest.txt`, `generator-sha256.txt`, `generator-{start,end}-utc.txt`,
`loadgen-vmstat.log`, `generator-apt-timers.txt`, `generator-journal.txt` (systemd-networkd and apt
units over the cell window).

From the server VM: `gameserver.log` (map01 JSONL since the restart), `log-counts.txt`,
`player-states.csv` (this run's `player_states` rows, dumped after the 90 s settle),
`player-states-dump-utc.txt`, `pg-gamestate-200ms.csv` (`pg_stat_activity` for role `gamestate`
every 200 ms: total, active, idle, map01, map02, other, non-superuser connections to the database,
role limit), `pg-sampler.err`, `pg-sampler-stop.txt`, `status-1hz.ndjson`, `status-{before,after}.json`,
`metrics-{before,after}.txt` (map01), `metrics-map02-{before,after}.txt`, `settle.log`,
`settle-end-utc.txt`, `restart-utc.txt`, `ready.txt`, `preflight-health.txt`, `server-checkout.txt`,
`container-{before,after}.txt` and `containers-pre-restart.txt` (map01, map02, game-state Postgres),
`cotenants-{before,after}.txt`, `docker-ps-{before,after}.txt`, `deploy-hold-{before,after}.txt`,
`server-vmstat.log`, `docker-stats.log`, `cpu-stat.log`, `ci-runner-cpu.log`, `ci-procs-{before,after}.txt`.

From the workstation: `runners-{before,after}.txt`, `rpg-mmo-server-runs-after.txt`,
`driver-stdout.txt` (not in the smoke), `persistcheck.json`, `persistcheck-{stdout,stderr,exit}.txt`,
`pg-peak.txt`, `summary.txt`, and in churn runs `churnjudge-2fb2ce8.{json,txt}`.

Addresses: the generator's and the server's addresses in `gameserver.log` and `loadtest.err` were
replaced by `<generator-private-addr>`, `<server-private-addr>` and `<server-public-addr>` after the
copy and after persistcheck ran (record D4). No secret is in any file.

## Scripts

`driver.sh` (operator workstation; hosts and `SSH_KEY` in the environment), `server-arm.sh` (server
VM), `gen-arm.sh` (generator VM), `matrix.sh` (the six cells in order), `post.sh` (persistcheck and
the connection peaks of one run), `validity.sh` (INVALID-rule facts of one run), `summarize.sh` (the
per-run numbers the record quotes, from the stored files).

## Re-reading

```bash
cd backend/loadtest/results/2026-12-15-churn545-fix-2fb2ce8
bash summarize.sh
bash validity.sh churn545-c2-r1-20261215T182805Z
```

Re-run persistcheck on a stored run (from `backend/loadtest`; `-out` to a scratch path keeps the run
directory as stored):

```bash
D=results/2026-12-15-churn545-fix-2fb2ce8/churn545-c0-r1-20261215T180049Z
go run ./cmd/persistcheck -log $D/gameserver.log -states $D/player-states.csv -result $D/result.json \
  -since "$(jq -r .teardown.start_utc $D/result.json)" -until "$(cat $D/settle-end-utc.txt)" \
  -out "$TMPDIR/persistcheck.json"
```

persistcheck's `sql_53300` and `too_many_connections` counters read only the log `msg` field; in this
JSONL the SQLSTATE is in `exception`, so read `raw_53300_lines` in `log-counts.txt` for that count.
