# Churn gate re-run after the #546 fix (2026-12-14)

Raw results of the I4 churn cells C0-C3 re-run on the AWS test stack with a separate-host generator.
The record (expected values written before the runs, how the matrix ran, results, verdicts, clean-up) is
[`backend/docs/measurements/2026-12-14-churn-546.md`](../../../docs/measurements/2026-12-14-churn-546.md).
Append-only evidence: never edit or delete a run directory; add a new one.

- Generator: `loadtest` at `40077d4d00b53985353f0a6ba25ed7d45857f501`, sha256
  `f9049b73e351d370b6a4a239c37dd1aae811ad50ee341b42b0e61c67e3fa7d24`, on its own VM in the server's VPC.
- Server: branch image `rpg-mmo/gameserver-dotnet:churn546-4c3e66f` (develop `7f3ded9` plus the
  `hold_state` log line), deployed for the cells and replaced by the develop image afterwards.
- Cells: 25 sealed Go bots, `-join direct -movement cluster -tick-rate 15 -duration 600s`, enemy AI on;
  churn cells `-churn-interval 3s -churn-hold 30s` with `-churn-mode` and `-churn-offline` per cell.

## Runs and verdicts

| Run id | Cell | Loadtest verdict | churnjudge (`a144d80`) | Counted |
|---|---|---|---|---|
| `churn546-c0-ctrl-20261214T065434Z` | C0 control, no churn | valid | n/a | PASS (control) |
| `churn546-c1-abrupt-20261214T070730Z` | C1 abrupt, 5 s offline | valid | PASS: 200 drops, clean 169/169, damaged 31 restored 31 | PASS |
| `churn546-c2-graceful-20261214T072102Z` | C2 graceful, 5 s | **INVALID** (16/25 players failed: `rpg-gameserver-map02` restarted itself inside the cell) | FAIL (INVALID) | excluded, rerun |
| `churn546-c2-graceful-r2-20261214T075502Z` | C2 rerun | valid | PASS: 200 drops, clean 167/167, damaged 33 restored 33; 18 graceful releases, 182 holds (#544) | PASS (graceful path on 18 of 200, below the 20 needed) |
| `churn546-c3-abrupt-long-20261214T073446Z` | C3 abrupt, 25 s | **INVALID** (2/25 players failed: generator `systemd-networkd` restart, `network is unreachable`) | FAIL (INVALID) | excluded, rerun |
| `churn546-c3-abrupt-long-r2-20261214T080846Z` | C3 rerun | valid | PASS: 200 drops, clean 165/165, damaged 35 restored 35; 6 removal-save failures at teardown (#545) | PASS |
| `churn546-smoke3-20261214T065111Z` | pre-check, 10 bots, 120 s | valid | PASS: 40/40 clean | not a cell |

The first runs of C2 and C3 are kept as raw evidence only. G5 verdict from the record: hold claim PASS on
the Go-bot churn matrix; the graceful path, the Unity client and downlink stay open.

## What each run directory holds

`result.json` (loadtest result, including every churn sample), `loadtest-stdout.txt`, `loadtest.err`,
`loadtest-exit.txt`, `command-loadtest.txt`, `generator-sha256.txt`, `generator-{start,end}-utc.txt`,
`restart-utc.txt`, `gameserver.log` (server log since the restart), `log-counts.txt`, `status-1hz.ndjson`,
`status-{before,after}.json`, `metrics-{before,after}.txt`, `settle.log` (90 s after the run, every 10 s),
`server-vmstat.log`, `loadgen-vmstat.log`, `docker-stats.log`, `cpu-stat.log`, `cotenants-{before,after}.txt`,
`container-{before,after}.txt`, `docker-ps-{before,after}.txt`, `preflight-health.txt`, `server-checkout.txt`,
and `churnjudge-40077d4.{json,txt}` and `churnjudge-a144d80.{json,txt}` (the judge at two versions; they
agree on every verdict). The C0 directory has no churnjudge output because it has no churn.

Driver scripts: `driver.sh` (operator workstation), `server-arm.sh` (server VM), `gen-arm.sh` (generator
VM). They hold no address or secret; the hosts are passed in the environment.

## Re-reading and re-judging

Print one JSON line per run (loadtest verdict, client and server readings, churn block, churnjudge summary,
server log counts); needs `jq`:

```bash
cd backend/loadtest/results/2026-12-14-fix-loadtest-churn-gate-546-churn-546-40077d4-churn-546
bash summarize.sh                      # every run
bash summarize.sh churn546-c1-abrupt-20261214T070730Z
```

Re-judge a run against the server's `hold_state` log lines (from `backend/loadtest`; the judge refuses an
INVALID or verdict-less result):

```bash
cd backend/loadtest
D=results/2026-12-14-fix-loadtest-churn-gate-546-churn-546-40077d4-churn-546/churn546-c1-abrupt-20261214T070730Z
go run ./cmd/churnjudge -result $D/result.json -log $D/gameserver.log
```
