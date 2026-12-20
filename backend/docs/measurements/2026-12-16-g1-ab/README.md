# G1 A/B session scripts (2026-12-16)

Plan and rules: [`../2026-12-16-g1-ab.md`](../2026-12-16-g1-ab.md) sections 2-3. These scripts only
execute that record; they were written before any run and are changed afterwards only to fix a bug
found while running (each such change is listed in section 4 of the record).

| File | Runs on | What |
|---|---|---|
| `control.py` | operator workstation | session controller: instance start/stop, security-group rule, deploy hold, image builds, runs, repeat of an INVALID run, stop rules, cleanup, audit |
| `server-arm.sh` | dedicated server host | `setup`, `facts`, per-run `start` / `stop` (container, samplers), `cleanup` |
| `build.sh` | shared test VM | builds the three images under the task hold, one after the other with one Dockerfile and the same pulled bases |
| `gen-arm.sh` | shared test VM | per-run generator side: loadtest, vmstat, runner CPU, container list, chrony |
| `analyze.py` | workstation | per-run validity (record 3.5), cell tables, A/C/B comparison (3.8), I1 comparison, controls, gate for 100 players |
| `run-session.py` | workstation | after builds, starts the dedicated host, transfers images, runs the registered sequence, always cleans up |
| `verify-image-configs.py` | workstation | verifies actual linux/amd64 config digests across hosts, separately from Docker 29 index ids |
| `report-session.py` | workstation | after cleanup, writes the results README, analysis tables, summary JSON and cache-retention inventory |

The coordinator changed the build host after the first setup found insufficient dedicated-host
disk space (`msg_92652c311fb2`). No volume resize is authorised. The recorded session builds on
the shared VM with task-only tags, then transfers the runtime images to the dedicated host.
This deviation does not change the preregistered measurement cells or their order.

Current order (the hold is acquired before shared-host builds):

```
python control.py preflight
python control.py hold_take
python control.py build_images   # shared VM, about 3 GiB free; hold renewed while building
python run-session.py            # transfer, config check, smoke, controls, cells, mandatory cleanup
python report-session.py         # local evidence index and analysis, after cleanup
```

`run-session.py` enforces the 100-player gate. The dedicated host must have at least 1.5 GiB
free after image load. Cleanup removes only task-owned shared-host image tags; shared builder
cache is retained with an inventory when exclusive ownership cannot be proved. No runner is
paused by this workflow. The first setup/start/stop attempt is preserved under `setup-attempt1/`.

`G1AB_RESULTS` overrides the results directory; by default it is
`backend/loadtest/results/2026-12-16-g1-ab-<shortsha of the commit that added the record>/`.
`G1AB_SSH_KEY` overrides the SSH key (default `~/.ssh/oracle_a1`). Python 3.10+ and `aws`, `gh`, `ssh`,
`git`, `go` on the workstation.
