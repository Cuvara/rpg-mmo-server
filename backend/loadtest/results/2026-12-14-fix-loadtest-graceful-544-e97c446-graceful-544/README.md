# Graceful churn re-run after the #544 fix (2026-12-14)

Raw results of the graceful churn cell C2 re-run on the AWS test stack with a separate-host generator,
after the load harness learned to wait for the `MsgDisconnect` acknowledgement before it closes the KCP
session (#544). The record (expected values written before the run, how it ran, deviations, results,
verdict, limitations) is
[`backend/docs/measurements/2026-12-14-graceful-544.md`](../../../docs/measurements/2026-12-14-graceful-544.md).
Append-only evidence: never edit or delete a run directory; add a new one.

- Generator: `loadtest` at `e97c446a` (`vcs.modified=false`), sha256
  `545aac8cfb0fce4fa62ba1b258709197f20fc2554b1d3fb9cd3f9a6e099286ec`, on its own VM in the server's VPC.
- Server: branch image `rpg-mmo/gameserver-dotnet:churn546-4c3e66f`, **rebuilt on the VM** from
  `4c3e66fa377618e6066e9b61baeaf8e9af954391` (image id `sha256:035c72a089604090cad58e911d6c79de807d9296fd488f4333bb35cab1526907`;
  the churn-546 cells ran an image with the same revision label and another id). Only the `map_01` game
  server container was swapped to it for the run and restored to the deployed develop image afterwards.
  The #545 save-burst fix is not in this image.
- Cell: 25 sealed Go bots, `-join direct -movement cluster -tick-rate 15 -duration 600s`, enemy AI on,
  `-churn-interval 3s -churn-hold 30s -churn-mode graceful -churn-offline 5s`.

## Runs and verdicts

| Run id | Cell | Loadtest verdict | churnjudge (`e97c446`) | Counted |
|---|---|---|---|---|
| `churn544-smoke-20261214T105456Z` | pre-check, 10 bots, 120 s, graceful | valid | PASS: 40 drops, clean 40/40, `kind=release` 40, held 0, ACK timeouts 0 | not a cell |
| `churn544-c2-graceful-20261214T105959Z` | C2 graceful, 5 s offline, 25 bots, 600 s | valid | PASS: 200 drops, 200 evaluated, clean 195/195, damaged 5 (restored 5, not restored 0), `kind=release` 200, graceful drops held 0, ACK timeouts 0, ACK unknown 0 | **PASS** (200 of 200 drops released; before: 18 of 200) |

The counted cell had 225 graceful leaves in the whole run (200 churn drops and 25 teardown leaves), 225
`hold_state kind=release` lines, 0 `kind=hold` lines, `gameserver_kcp_sessions_closed_total{reason="dead_link"}`
0 over the cell, and 7 removal-save failures in the 25-player teardown burst (#545, not in this image).

## What each run directory holds

`result.json` (loadtest result, including every churn sample), `loadtest-stdout.txt`, `loadtest.err`,
`loadtest-exit.txt`, `command-loadtest.txt` (server address masked), `generator-sha256.txt`,
`generator-{start,end}-utc.txt`, `restart-utc.txt`, `gameserver.log` (server log since the restart),
`log-counts.txt`, `status-1hz.ndjson`, `status-{before,after}.json`, `metrics-{before,after}.txt`,
`settle.log` (90 s after the run, every 10 s), `server-vmstat.log`, `loadgen-vmstat.log`,
`docker-stats.log`, `cpu-stat.log`, `cotenants-{before,after}.txt`, `container-{before,after}.txt`,
`docker-ps-{before,after}.txt` (taken before the restart, so `docker-ps-before` shows the pre-restart
container), `preflight-health.txt`, `ready.txt`, `server-checkout.txt`, and
`churnjudge-e97c446.{json,txt}` (the judge at `e97c446a`, run on the stored `result.json` and `gameserver.log`).

Driver scripts: `driver.sh` (operator workstation), `server-arm.sh` (server VM), `gen-arm.sh` (generator
VM), copied from the churn-546 scripts with the work directory renamed `churn546` to `churn544`. They hold no
address or secret; the hosts are passed in the environment.

`log-counts.txt` line `hold_expired_lines` counts the server log message `Entity hold expired ...`, which
the server also writes when a graceful release removes the entity (hold TTL 0). It is **not** a count of
holds: read `hold_state_hold` and `disconnected_holding` for that (both 0 in the counted cell).

## Re-reading and re-judging

Re-judge a run against the server's `hold_state` log lines (from `backend/loadtest`; the judge refuses an
INVALID or verdict-less result). Without `-out` it writes `churnjudge.json` next to `result.json`; pass `-out`
to a scratch path so the run directory stays as stored (the stored verdicts are `churnjudge-e97c446.*`):

```bash
cd backend/loadtest
D=results/2026-12-14-fix-loadtest-graceful-544-e97c446-graceful-544/churn544-c2-graceful-20261214T105959Z
go run ./cmd/churnjudge -result $D/result.json -log $D/gameserver.log -out "$TMPDIR/rejudge.json"
```

Print the headline counters of a cell (needs `jq`):

```bash
jq '{verdict, churn: {drops: .churn.drops, rejoins_succeeded: .churn.rejoins_succeeded, settle_sec: .churn.settle_sec},
     leaves: {graceful: .client.graceful_leaves, ack_timeouts: .client.disconnect_ack_timeouts,
              send_failures: .client.disconnect_send_failures, ack_unknown: .client.disconnect_ack_unknown}}' $D/result.json
cat $D/log-counts.txt
```

Check the metrics deltas the record quotes (`gameserver_kcp_sessions_created_total`,
`gameserver_kcp_sessions_closed_total{reason=...}`):

```bash
grep -E '^gameserver_kcp_sessions_(created|closed)_total' $D/metrics-before.txt $D/metrics-after.txt
```
