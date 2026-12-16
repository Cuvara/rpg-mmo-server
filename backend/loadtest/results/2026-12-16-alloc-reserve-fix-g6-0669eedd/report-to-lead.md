# vm-g6 worker report

Dispatch `ctx_58a32fcb1c4f`, task `task_9fcd3644c519`.

Completed the full quiet-window path, with two valid repeats of every required
100-player cell and a valid 5-player control bracket. Candidate images were built
on the VM from `git archive 0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6`; plan commit
`ca28942a0741997340ee38d25c32c587e01071f6` preceded the first timed attempt.

| Valid run | Initial joined | Auth p50/p95/p99 ms | Auth n | Slot full |
|---|---|---|---|---|
| ag6f-ramp-p100-r2-20261216T113128Z | 100/100 | 0.56/3.18/4.64 | 100 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | 100/100 | 0.54/2.50/4.50 | 100 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | 100/100 | 0.71/4.36/4.90 | 339 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | 100/100 | 0.64/4.08/4.82 | 340 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 100/100 | 0.56/3.18/4.64 | 100 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 100/100 | 0.54/2.50/4.50 | 100 | 0 |

All six cells pass p99 <100 ms and the PR #606 2x bounds (ramp/two-gateway
9.12 ms, churn 9.82 ms). Total 1,079 successful auth observations, 600/600 initial
joins, 479/479 successful churn rejoins, 0 auth/setup/slot-full failures, 0 kicks,
0 allocation requests/contention/retries/lease-loss deltas, and 0 limiter moves.
The two-gateway cells each have exactly 50 TLS connections per gateway, no relay
errors, and no active relay connections after teardown. Registry count reaches
100, never exceeds 100, and always matches the admitted-user set in the retained
atomic 1 Hz samples. G6 latest row and section now report PASS for this reading.

The first ramp attempt is retained as INVALID: my initial image-swap command
omitted LOCAL_ADVERTISE_HOST, so maps published loopback gameplay addresses;
100 users received assignments but 0 joined. I corrected the runtime override
before the subsequent cells. That attempt and the first control also overlapped
real vitest runner work. Under run-lead authorization, I waited until no
Runner.Worker remained and paused the two exact actions.runner units, then ran
the full quiet-window matrix rather than the admission-only fallback.

Cleanup complete: original develop images (revision `5d610e83`, newer than the
original #612 images) restored with all three plan-time compose hashes; gateway
limiter 10; Nakama/gateway/game server/Redis/registry healthy; **both runner
services restarted and is-active=active at 12:06:39Z before hold clearance**;
both holds absent; extra gateway/relay/tunnels gone; temporary generator-only
ingress revoked; pre-existing SSH rule unchanged; generator secrets shredded,
apt timers restored, and generator confirmed **stopped** at 12:07:14Z.

Changed paths:

- `backend/docs/measurements/2026-12-16-alloc-reserve-fix-g6.md`
- `backend/docs/READINESS-GATES.md`
- `backend/loadtest/CHANGELOG.md`
- `backend/loadtest/results/2026-12-16-alloc-reserve-fix-g6-0669eedd/` (raw evidence,
  adapted arms/controller, tables, validation and cleanup evidence)

Checks:

- `python -m py_compile <five evidence *.py paths>`: 5 files, 0 failures.
- `bash -n <each evidence *.sh path>`: 2 files, 0 failures.
- `audit.py`: JSON parse 60 files, 0 failures; 130 retained-evidence checks,
  0 failures; sensitive-pattern scan 0 findings.
- Prometheus comparison: 47/48 quantiles identical; the remaining setup p99 is
  a proved floating-point boundary (raw 10 ms versus Prometheus 25 ms), with all
  14 normalized bucket proportions matching within 1e-12. Primary raw deltas
  remain authoritative; evidence and explanation are retained.
- `git diff --check`: exit 0.
- Suites NOT_RUN: `go test ./...`; `dotnet test`;
  `go test -tags integration -v -race -timeout 900s`; dispatch assigns them to
  the verify session and permits this worker syntax checks only.

Limitations: optional 25/50-player and idle-only cells not repeated; VM overflow
user 101 not probed (separate real-C# integration test covers capacity+1); no
scrape target exists for the disposable gateway, so its raw histogram deltas are
the primary evidence. No capacity ceiling, Nakama-login, WAN, Unity-client,
cold-allocation, or many-source-address limiter claim. No code was edited outside
the owned paths, and I did not commit, stage, stash, merge, push or switch branches.
The lead owns final verification/commit/PR and may use `Closes #612` in the PR body.
