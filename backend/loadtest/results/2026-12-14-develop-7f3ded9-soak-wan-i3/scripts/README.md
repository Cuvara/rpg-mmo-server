# Soak I3-WAN scripts

Scripts of the run recorded in `backend/docs/measurements/2026-12-14-soak-wan-i3.md`. They were
written before the run; the run's raw results go next to this directory, under
`<run id>/{generator,server}/`.

| File | Runs on | What it does |
|---|---|---|
| `soak-trace.override.yml` | server VM | Compose override that bind-mounts `${SOAK_TRACE_DIR}` at `/trace` (the compose `/tmp` tmpfs is 16 MiB). Copy of the I3 file. |
| `server-arm.sh` | server VM, from `/home/ubuntu/soak-wan-i3/` | `start <run_id>`: records co-tenants, chrony and UDP counters, recreates the game server with the trace override (the stack's `:dev` image, not rebuilt), waits until it is ready, requires `stack.sh health`, checks the image revision is `7f3ded9`, then starts the samplers (`/status` 1 Hz, `/metrics` every 60 s, `docker stats` and cgroup `cpu.stat` every 5 s, `vmstat -t 1`). `stop <run_id>`: final readings, samplers stopped, container log, co-tenant diff, sha256 of the trace files, gzip copy of `kcp.csv`. `restore`: recreates the game server without the override and with the trace off, checks the trace is off and `stack.sh health` passes. |
| `gen-arm.sh` | Windows workstation, Git Bash | `gen-arm.sh <run_id> <duration_s> <out_dir> <env_file>`: sources the secrets file, samples workstation and `loadtest` CPU (`typeperf` 1 Hz), TCP connect time to the server's :443 (~1 Hz), the LAN gateway ping (~1 Hz, address not logged), agent-session process counts (300 s), UDP counters and clock offset before and after, runs `loadtest.exe`, writes the exit code, start and end UTC and `DONE`. |

## Order the lead ran them in

1. Copy `soak-trace.override.yml` and `server-arm.sh` to `/home/ubuntu/soak-wan-i3/` on the server
   VM. Open the temporary SSH rule for the workstation /32 (never the game ports).
2. Write the secrets file outside the repository from the server's `.env` (never printed).
3. `server-arm.sh start <run_id>`; it must end with the ready line and `stack.sh health` passing.
4. Open the SSH local forward `127.0.0.1:19101 -> 127.0.0.1:9101`.
5. `gen-arm.sh <run_id> 3600 <out_dir>/generator <env_file>`; wait for `DONE`.
6. `server-arm.sh stop <run_id>`, copy the server directory back.
7. `server-arm.sh restore`, delete the secrets file, revoke the SSH rule.

The trace is analysed with `backend/docs/measurements/2026-12-09-soak-i3/analyze.py`.
