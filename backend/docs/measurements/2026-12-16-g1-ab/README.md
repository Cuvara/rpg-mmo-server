# G1 A/B session scripts (2026-12-16)

Plan and rules: [`../2026-12-16-g1-ab.md`](../2026-12-16-g1-ab.md) sections 2-3. These scripts only
execute that record; they were written before any run and are changed afterwards only to fix a bug
found while running (each such change is listed in section 4 of the record).

| File | Runs on | What |
|---|---|---|
| `control.py` | operator workstation | session controller: instance start/stop, security-group rule, deploy hold, image builds, runs, repeat of an INVALID run, stop rules, cleanup, audit |
| `server-arm.sh` | dedicated server host | `setup`, `facts`, per-run `start` / `stop` (container, samplers), `cleanup` |
| `build.sh` | dedicated server host | builds the three images one after the other with one Dockerfile and the same pulled bases |
| `gen-arm.sh` | shared test VM | per-run generator side: loadtest, vmstat, runner CPU, container list, chrony |
| `analyze.py` | workstation | per-run validity (record 3.5), cell tables, A/C/B comparison (3.8), I1 comparison, controls, gate for 100 players |

Order of a session (each line is one `python control.py <command>`):

```
plan                      # local check of the order
preflight                 # git, instances, hold, cd.yml, runners (read only)
start_server              # dedicated host up, times recorded
server_setup  gen_setup  setup_env  net_open
build_images              # no hold needed: only the dedicated host is touched
hold_take                 # waits while another task holds it; renewed at every run
smoke  control1  block1   # block1 ends with the gate decision for 100 players
block2                    # only when the gate says GO
headroom  control2
analyze  audit
cleanup                   # container, env files, SG rules, hold, runners, stop the dedicated host
```

`G1AB_RESULTS` overrides the results directory; by default it is
`backend/loadtest/results/2026-12-16-g1-ab-<shortsha of the commit that added the record>/`.
`G1AB_SSH_KEY` overrides the SSH key (default `~/.ssh/oracle_a1`). Python 3.10+ and `aws`, `gh`, `ssh`,
`git`, `go` on the workstation.
