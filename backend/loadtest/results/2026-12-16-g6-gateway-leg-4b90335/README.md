# G6 gateway leg — raw results (2026-12-15/16 UTC)

Record: [`backend/docs/measurements/2026-12-16-g6-gateway-leg.md`](../../../docs/measurements/2026-12-16-g6-gateway-leg.md).
Plan (sections 1-3 of the record) committed `4b90335a` at 21:24:58Z on 2026-12-15, before any cell.

- **Stack:** AWS test stack VM, manual stack `rpg-mmo-meta`, VM checkout `882c8a51` (clean). Gateway image
  `sha256:0946174e...`, both map servers `sha256:c0b10503...` (full ids in every `containers-*.txt`). TLS on the
  gateway hop, `GAMESERVER_SEALED=require`, enemy AI on (budget 300), registry `capacity` 100.
- **Generator:** EC2 VM `rpg-mmo-loadgen-i1` (same VPC and AZ). `loadtest` built at `4b90335a`
  (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath ./cmd/loadtest`, `vcs.modified=false`),
  sha256 `7c4903cc58588ca5f4566e1c05f5350715959ccccbbc559f4d5716528c4d0efe` (`generator-sha256.txt` in every run).
- **Path:** `-join gateway` over TCP + TLS (verified against the stack's `tls.crt`) to the server's public address,
  KCP to the `ServerAddr` the gateway returned (the public address). `/metrics` through SSH forwards via the
  operator workstation.
- **Gateway limiter:** default (10/min, burst 10) for `g6-idle-*` and `g6-lim-*`; recreated with
  `GATEWAY_CONN_RATE_PER_MIN=0` at 21:36:21Z for every `g6-ctl-*`, `g6-ramp-*` and `g6-churn-*` run; restored to
  the default at 22:43:58Z (same image, compose config hash back to `a857285d...`). Evidence:
  `gateway-limiter-change/` (`*-off.txt`, `*-default.txt`). Every other container unchanged by both recreations.
- **Addresses** are replaced by `<addr>` in every stored file (this also masks the loopback address in commands
  and URLs). No secret, key path or address is stored.

## Files per run

| File | Content |
|---|---|
| `result.json`, `loadtest-stdout.txt`, `loadtest.err`, `loadtest-exit.txt` | loadtest output (`client.session_lifecycle`, `server.gateway_lifecycle` bucket-delta quantiles, churn block) |
| `command-loadtest.txt` | exact command, address masked |
| `gateway-metrics-{before,after}.txt` | gateway `/metrics` from the VM before the generator start and 10 s after its end |
| `prometheus-quantiles.txt` | Prometheus cross-check evaluated in the cell (window opened at the generator start; see the record, deviation D4) |
| `prometheus-quantiles-requery.txt` | the same queries re-evaluated after the session over [start - 30 s, end + 30 s] (`prom-requery.sh`) |
| `docker-stats.log` | `docker stats --no-stream` of every running container, 3 s pause, from 20 s before the generator start to the end |
| `docker-stats-summary.tsv` / `docker-stats-summary-window.tsv` | per container: samples, CPU % median and max (100 % = one core), memory MiB median and max, limit; whole sampling span / generator window only (`stats-summary.sh`) |
| `status-1hz.ndjson`, `status-{before,after}.json`, `metrics-map0{1,2}-{before,after}.txt` | map servers |
| `containers-{before,after}.txt`, `gateway-conf-{before,after}.txt`, `cotenants-*`, `docker-ps-*` | validity: ids, images, `StartedAt`, restarts, limiter env, compose hash |
| `deploy-hold-{before,after}.txt`, `runners-{before,after}.txt`, `ci-runner-cpu.log`, `ci-procs-*`, `rpg-mmo-server-runs-after.txt` | hold, runner state and CI activity |
| `server-vmstat.log`, `loadgen-vmstat.log`, `generator-journal.txt`, `generator-apt-timers.txt` | host load, generator network/apt activity |
| `gateway.log` | gateway log since the cell start (masked) |
| `driver.log` | driver output (matrix cells and `g6-ctl-p5-r1`) |

`summarize.sh` prints every run's gate counts, server and client quantiles, churn and verdict lines
(`summary.txt` is its output). `cleanup-server.txt` is the stack state after the hold was cleared.

## Runs

| Run id | Players | Shape | Valid |
|---|---|---|---|
| `g6-idle-p0-r1-20261215T213023Z` | 0 | idle, 120 s, `docker stats` only | yes |
| `g6-lim-p25-r1-20261215T213323Z` | 25 | limiter control at the default; 10 admitted, 15 refused | limiter evidence only (joins failed on a harness secret, D2) |
| `g6-ctl-p5-r1-20261215T213629Z` | 5 | control, ramp 10/s, 30 s warmup + 120 s | yes |
| `g6-ramp-p25-r1-20261215T214045Z` | 25 | ramp 10/s, 30 s + 120 s | yes |
| `g6-churn-p25-r1-20261215T214456Z` | 25 | graceful churn every 3 s, 30 s + 180 s | yes |
| `g6-ramp-p50-r1-20261215T215019Z` | 50 | ramp | yes |
| `g6-churn-p50-r1-20261215T215442Z` | 50 | churn every 1.5 s | yes |
| `g6-ramp-p100-r1-20261215T220005Z` | 100 | ramp | yes |
| `g6-churn-p100-r1-20261215T220431Z` | 100 | churn every 0.75 s | yes (parked-job start at the cell start, D5) |
| `g6-ramp-p25-r2-20261215T221007Z` | 25 | ramp | yes |
| `g6-churn-p25-r2-20261215T221419Z` | 25 | churn | yes (parked-job start mid-cell, D5) |
| `g6-ramp-p50-r2-20261215T221943Z` | 50 | ramp | yes |
| `g6-churn-p50-r2-20261215T222417Z` | 50 | churn | yes |
| `g6-ramp-p100-r2-20261215T222940Z` | 100 | ramp | yes |
| `g6-churn-p100-r2-20261215T223405Z` | 100 | churn | yes |
| `g6-ctl-p5-r2-20261215T223935Z` | 5 | control | yes |

## `docker stats` summary (generator window; idle = the 120 s window)

Each cell: CPU % median / max (100 % = one core), memory MiB median / max. Limits: gateway 0.5 CPU / 128 MiB,
Redis 0.5 / 256, Postgres game and meta 1.0 / 512 each, Nakama 1.0 / 1024, each map server 1.0 / 256.
"Monitoring" sums the eight monitoring containers (`rpg-lgtm`, `rpg-alloy`, `rpg-alertmanager`,
`rpg-node-exporter`, `rpg-redis-exporter`, `rpg-postgres-exporter-meta`, `rpg-postgres-exporter-game`,
`rpg-docker-proxy`; limits 2.8 CPU / 2752 MiB summed): sum of the medians / sum of the maxima (the maxima are
not simultaneous), memory sum of medians / sum of maxima. Per-container rows, including the co-tenants
`rpg-tc-*` and `studio-hub-*` (listed, not judged), are in each run's `docker-stats-summary-window.tsv`.

| Run | Samples | `rpg-gateway` | `rpg-redis` | `rpg-postgres-game` | `rpg-postgres` (meta) | `rpg-nakama` | `rpg-gameserver` (map_01) | `rpg-gameserver-map02` | Monitoring |
|---|---|---|---|---|---|---|---|---|---|
| g6-idle-p0-r1 | 23 | 0.1/0.2 9.6/10.1 | 0.5/0.8 10.5/10.7 | 0.0/2.8 21.2/21.2 | 0.0/3.2 17.7/17.8 | 0.0/4.7 19.2/19.2 | 0.8/1.3 30.9/36.0 | 0.8/0.9 28.2/28.7 | 1.9/13.0 491/498 |
| g6-lim-p25-r1 | 7 | 0.1/0.2 9.6/9.6 | 0.5/0.6 10.5/10.8 | 0.0/0.8 21.7/21.7 | 0.0/4.0 17.7/17.7 | 0.0/5.1 19.2/19.2 | 0.9/1.7 36.2/36.2 | 0.8/0.9 29.6/30.0 | 1.8/9.2 474/497 |
| g6-ctl-p5-r1 | 29 | 0.1/0.4 8.8/9.3 | 0.5/4.5 10.5/10.8 | 0.0/5.0 21.7/22.1 | 0.0/7.9 17.7/22.1 | 0.0/4.9 19.5/20.0 | 3.0/4.8 43.7/44.0 | 0.7/0.9 31.8/34.3 | 1.9/16.0 502/506 |
| g6-ramp-p25-r1 | 30 | 0.1/0.4 11.1/11.4 | 0.5/4.5 10.5/11.0 | 0.0/7.2 26.2/28.1 | 0.0/5.3 17.7/18.0 | 0.0/5.0 20.8/24.0 | 7.8/19.4 56.6/60.5 | 0.7/0.9 34.1/34.4 | 1.8/15.1 479/484 |
| g6-churn-p25-r1 | 42 | 0.1/0.7 13.5/14.4 | 0.6/4.2 10.6/10.9 | 0.1/4.5 22.5/29.1 | 0.0/7.2 17.7/17.7 | 0.1/4.9 21.6/24.5 | 7.5/14.5 65.3/69.4 | 0.7/1.1 34.3/34.5 | 2.1/16.2 508/517 |
| g6-ramp-p50-r1 | 30 | 0.2/1.7 14.3/14.6 | 0.6/5.2 10.6/10.9 | 0.0/4.3 26.9/30.7 | 0.0/7.6 17.7/18.1 | 0.0/5.8 21.1/23.4 | 13.5/34.0 68.2/68.2 | 0.7/0.9 34.3/34.5 | 1.9/17.8 488/506 |
| g6-churn-p50-r1 | 43 | 0.4/2.8 15.3/16.3 | 0.6/4.5 10.7/11.1 | 0.1/4.4 23.3/29.7 | 0.0/4.1 17.7/21.8 | 0.1/5.3 22.9/23.2 | 13.5/26.3 89.3/94.3 | 0.8/0.9 34.4/34.6 | 2.2/17.9 486/494 |
| g6-ramp-p100-r1 | 31 | 0.4/3.1 17.2/17.8 | 0.6/4.6 10.7/10.9 | 0.1/6.9 24.5/30.6 | 0.0/4.4 17.7/18.2 | 0.0/5.1 23.1/23.3 | 40.9/69.1 118.2/122.5 | 0.7/0.9 34.5/34.7 | 1.9/17.4 491/496 |
| g6-churn-p100-r1 | 44 | 0.6/3.5 18.0/18.6 | 0.7/4.5 10.7/11.0 | 0.3/9.3 27.0/31.2 | 0.0/4.7 17.7/21.6 | 0.1/5.4 23.6/24.1 | 27.3/64.1 119.8/136.0 | 0.7/0.9 34.6/34.9 | 2.3/19.3 493/504 |
| g6-ramp-p25-r2 | 30 | 0.1/0.5 14.9/16.0 | 0.6/4.3 10.7/14.3 | 0.0/4.9 24.8/31.1 | 0.0/4.8 17.7/21.8 | 0.0/5.5 22.8/22.8 | 7.0/15.9 94.8/95.1 | 0.7/0.8 34.8/35.2 | 2.0/15.1 493/498 |
| g6-churn-p25-r2 | 42 | 0.2/1.1 15.2/16.3 | 0.6/4.1 10.7/14.6 | 0.1/6.7 28.0/34.0 | 0.0/4.7 17.7/17.9 | 0.1/6.3 21.8/25.9 | 6.7/16.8 74.5/98.2 | 0.8/1.0 34.9/35.2 | 2.0/17.4 512/520 |
| g6-ramp-p50-r2 | 30 | 0.2/1.6 16.0/16.2 | 0.6/4.4 10.7/10.9 | 0.0/9.8 29.2/31.1 | 0.0/7.7 17.7/18.6 | 0.0/5.2 22.0/22.8 | 14.5/26.8 87.6/89.6 | 0.7/1.0 34.9/35.2 | 1.8/17.5 489/500 |
| g6-churn-p50-r2 | 43 | 0.4/2.9 15.5/16.6 | 0.6/5.1 10.7/13.6 | 0.2/8.5 29.3/34.1 | 0.0/8.2 17.7/17.9 | 0.1/6.0 24.0/24.3 | 12.1/34.6 83.0/93.4 | 0.7/0.9 34.9/35.2 | 2.3/18.6 492/505 |
| g6-ramp-p100-r2 | 31 | 0.4/3.1 15.4/16.1 | 0.6/6.6 10.7/14.3 | 0.0/7.9 29.4/31.4 | 0.0/7.4 17.7/17.9 | 0.0/5.8 22.9/24.4 | 31.2/64.8 95.3/95.7 | 0.8/0.9 34.9/35.2 | 1.9/20.1 517/520 |
| g6-churn-p100-r2 | 44 | 0.6/3.1 17.7/19.2 | 0.7/4.6 10.7/11.0 | 0.3/7.6 30.2/31.9 | 0.0/4.8 17.7/18.0 | 0.1/5.5 23.9/24.6 | 29.1/64.6 124.2/129.1 | 0.8/1.0 34.9/35.2 | 2.3/21.4 498/524 |
| g6-ctl-p5-r2 | 29 | 0.1/0.3 17.2/17.5 | 0.6/5.4 10.7/12.3 | 0.0/5.5 31.4/31.5 | 0.0/4.2 17.7/21.5 | 0.0/4.8 22.6/25.2 | 3.3/4.6 105.6/106.0 | 0.8/0.9 34.9/35.2 | 1.9/14.8 498/522 |

Monitoring members at idle (CPU median / max, memory median / max): `rpg-lgtm` 1.73/5.64 %, 353.6/357.4 MiB;
`rpg-alloy` 0.15/1.26 %, 71.1/71.4 MiB; `rpg-alertmanager` 17.0 MiB; `rpg-node-exporter` 12.8 MiB;
`rpg-redis-exporter` 12.4 MiB; `rpg-postgres-exporter-meta` 11.2 MiB; `rpg-postgres-exporter-game` 10.0 MiB;
`rpg-docker-proxy` 3.3 MiB. In `g6-churn-p100-r2`: `rpg-lgtm` 1.85/9.28 %, 356.9/379.5 MiB; `rpg-alloy`
0.38/3.14 %, 74.6/75.0 MiB.

No container restarted, reached its memory limit or was OOM-killed in any run (`containers-{before,after}.txt`).

## Scripts

`server-arm.sh` (VM), `gen-arm.sh` (generator), `driver.sh` and `matrix.sh` (workstation), `gw-limiter.sh`
(VM; recreates only the gateway with the limiter off or at the default), `stats-summary.sh`, `summarize.sh`,
`prom-requery.sh` (VM).
