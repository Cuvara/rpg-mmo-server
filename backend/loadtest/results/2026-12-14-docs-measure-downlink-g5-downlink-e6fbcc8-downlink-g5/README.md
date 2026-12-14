# Downlink G5 evidence, 2026-12-14

Record and pre-run expectations: [2026-12-14-downlink-g5.md](../../../docs/measurements/2026-12-14-downlink-g5.md), sections 1-3 committed in `e6fbcc8e` before any cell.

Object: 25 sealed direct-join Go bots on a separate EC2 generator, sending cluster movement to map_01 on the AWS test stack. One server image (`develop@520bd1cf`), one generator binary (`e6fbcc8e`, clean build), 60 Hz critical / 15 Hz world. D0 controls D1-D3; DC0 controls DC1. Selected faults affect only generator ingress UDP from the server's private address and source port 9000. They include downlink ACKs and handshake replies as well as snapshots.

Expected survival is 25/25 initial joins, zero unplanned disconnects and live received ratio >=0.95 and <=1.05. G5 expects every attempted churn rejoin to restore hold-start state, with at least 100 clean judged samples, 100% clean continuity and every damaged sample restored. Snapshot gap hypotheses and the independent 250 ms gap reference are in the committed record; neither is a capacity claim.

## Reproduction

`driver.py` resolves addresses through AWS in memory. Set the required `SSH_KEY` environment variable to the authorized SSH private key file before invoking any driver command; no default key path is supplied, and an unset or blank value stops the driver before AWS or SSH runs. It also requires prepared Linux binaries in the operator temporary directory. It pipes only the selected secrets directly between SSH processes into a 0600 generator environment file. It never writes those values or addresses into this directory.

```text
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o <temporary loadtest binary> ./cmd/loadtest
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o <temporary churnjudge binary> ./cmd/churnjudge
python driver.py inspect
python driver.py prepare
python driver.py run d0
python driver.py run d1
python driver.py run d2
python driver.py run d3
python driver.py run dc0
python driver.py run dc1
python analyze.py
python driver.py cleanup
python driver.py fetch
```

The binary builds run in `backend/loadtest` before editing evidence, with `vcs.modified=false`; `build-metadata.txt` and `generator/binary-sha256.txt` identify them. `server-arm.sh` recreates only map_01 for the session, restarts it before each cell, checks stack health and empty/advancing status, settles 20 seconds, and samples status, metrics, docker CPU, cgroup CPU and host vmstat. It retains map02 and cotenant identities. `gen-arm.sh` runs the fixed flags and samples generator vmstat and `/proc/stat`. `driver.py` invokes the committed `scripts/netem-ingress-guard.sh` only on the generator, with watchdogs of 420/720 seconds, and clears it immediately after each run. It uses operator SSH tunnels for status/metrics; gameplay remains direct on the VPC.

## Evidence and windows

- `generator/<run>/result.json` is the unmodified harness result. `loadtest-stdout.txt`, `loadtest.err`, invocation, exit status, netem lifecycle/counters and CPU samples are beside it.
- `server/<run>/` contains health, status boundaries/1 Hz samples, metrics boundaries/2 s samples, CPU, container identities, cotenant identities, settle readings and the cell server log.
- Churn cells additionally contain the exact judge invocation, output, exit status and `churnjudge.json` on the generator side. The judge compares server hold-start state at 0.01 units, separately counting pre-hold damaged samples.
- `summary.json` is derived by `analyze.py`; raw harness verdicts remain unchanged. Timestamped telemetry and large logs may be gzip-compressed after address redaction. Hexadecimal `tc` address matches are redacted as well as dotted-quad addresses.
- The harness owns its exact measurement windows and received-ratio denominators. CPU and server retry attribution deliberately use an interior window from `result.started +60 s` through `result.started + duration +30 s`, excluding the 12 s ramp, 30 s warmup and teardown. The first/last included 2 s metric samples and sample counts are recorded in `summary.json`; these counts do not purport to cover the exact harness window.
- Server whole-run deltas span `metrics-before.txt` (after restart/settle, before ramp) to `metrics-after.txt` (after the run and 90 s post-run settle). They include churn, ramp and teardown. Server sent-segment totals are not exported by this image, so server retry percentages are unavailable; client retries/outgoing segments have an exact exported denominator.
- Docker/cgroup CPU uses 100%=one core (map_01 quota is one core). Generator vmstat busy is 100-idle as percent of its two-vCPU host. `/proc/stat` softirq is a host percentage and excludes double-counted guest time. D0 softirq sampling began during the cell; its smaller sample count is explicit. No software upgrade or network restart was performed.

D0 wrapper deviation: the operator copied a revised wrapper during the running binary. The binary finished with exit status 0, but the wrapper skipped its final marker writes. `wrapper-recovery.txt` records recovery from `time -v` and the result file timestamp; the lingering vmstat process was stopped after verifying its output path. No binary, flags, netem state or measurement data changed during D0.

The harness's generic capacity/ceiling banner is preserved as raw output only. This fixed 25-bot matrix on a shared server host establishes no player ceiling.

Results and final cleanup are documented in the measurement record after all cells complete.
