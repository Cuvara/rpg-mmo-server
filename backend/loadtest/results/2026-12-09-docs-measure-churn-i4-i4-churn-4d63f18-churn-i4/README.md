# 2026-12-09 I4 churn, loss/jitter and malformed-input matrix (readiness gate G5)

The record, expected values, results, verdicts and issues are in
[`backend/docs/measurements/2026-12-09-churn-i4.md`](../../../docs/measurements/2026-12-09-churn-i4.md).
Read it before you quote any number from this directory.

- Target: the AWS test stack (`backend/deploy/docs/RUNBOOK-CLOUD-VM.md` section 13), develop `eea53a7`,
  TLS on gateway and Nakama, `GAMESERVER_SEALED=require`, enemy AI on, SGL 0.10.0.
- Generator: `loadtest` and `faultprobe` built at `4d63f18` (`generator-sha256.txt`), run on the same VM
  in one short-lived container per cell on the stack's docker networks. No second VM.
- One run per cell. Go bots, not the Unity client. Tick figures are host-bound lower bounds (ADR-7);
  nothing here is a capacity figure.

| Cell | Run id | Verdict |
|---|---|---|
| smoke | `churn-i4-smoke-20261209T123307Z` | pipeline check only (2 bots, 20 s; INVALID by design of the baseline, section 4.1 D1) |
| C0 | `churn-i4-c0-ctrl-20261209T123944Z` | PASS (control) |
| C1 | `churn-i4-c1-abrupt-20261209T125233Z` | FAIL, #546 |
| C2 | `churn-i4-c2-graceful-20261209T130605Z` | FAIL, #546, #544 |
| C3 | `churn-i4-c3-abrupt-long-20261209T131939Z` | FAIL, #546 |
| L0 | `churn-i4-l0-ctrl-20261209T133334Z` | PASS (control) |
| L1 | `churn-i4-l1-loss1-20261209T134123Z` | PASS |
| L2 | `churn-i4-l2-loss5-20261209T134912Z` | PASS |
| L3 | `churn-i4-l3-jitter-20261209T135702Z` | PASS |
| L4 | `churn-i4-l4-reorder-20261209T140452Z` | PASS |
| LC1 | `churn-i4-lc1-loss5-abrupt-20261209T141241Z` | FAIL, #546 |
| LC2 | `churn-i4-lc2-jitter-abrupt-20261209T142616Z` | FAIL, #546 |
| M1 | `churn-i4-m1-probe-20261209T123421Z` | PASS (21/21) |
| M2 | `churn-i4-m2-probe-load-20261209T143951Z` | PASS (21/21) |

Layout, per run id: `driver.log`; `command-loadtest.txt` / `command-faultprobe.txt` (no secrets);
`result.json` (schema `rpg-mmo.loadtest/v1`), `loadtest-stdout.txt`, `loadtest-stderr.txt`;
`faultprobe.json`, `faultprobe-stdout.txt`; `status-{before,after}.json`,
`gs-metrics-{before,after}.txt`, `gw-metrics-{before,after}.txt` (and `*-probe-{before,after}*` around
the probe); `redis-sessions-*.txt` (count of `session:*` keys); `gs-inspect-*.txt` (container id,
RestartCount, StartedAt); `docker-ps-*.txt`; `vmstat.log`, `docker-stats.log`, `gs-cpu-stat.log`;
`settle.log` (`/status` every 10 s after the generator stopped); `gs-log.jsonl` and `gw-log.jsonl`
(server and gateway logs for the cell window); `netem-{apply,status-start,status-end,status-after-clear}.txt`
for netem cells.

Top level: `cell.sh` and `matrix.sh` (the drivers), `analyze.py` (summary of every run dir:
`python -I analyze.py .`), `matrix.ids` and `matrix.out` (driver log), `host-qdisc-start.txt` (the host's
`tc qdisc show` before the first cell) and `cleanup-20261209T145855Z.txt` (end state: no generator
container, no netem rule, `./stack.sh health` OK, env file shredded).
