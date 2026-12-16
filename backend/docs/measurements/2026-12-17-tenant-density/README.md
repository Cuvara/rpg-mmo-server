# Tenant density session scripts (2026-12-17)

Plan and rules: [`../2026-12-17-tenant-density.md`](../2026-12-17-tenant-density.md) sections 2-3. These
scripts only execute that record. They were written before any run; a change after the
pre-registration commit is listed in the record's results section with its reason.

| File | Runs on | What |
|---|---|---|
| `control.py` | operator workstation | session controller: preflight, hold, artifacts from the shared VM (read only), instance start/stop, setup, SG rules, tenants, runs, stop rules, teardown, cleanup, audit |
| `run-session.py` | operator workstation | the registered order with mandatory cleanup in `finally`, then the analysis |
| `server-arm.sh` | dedicated host | `setup`, `facts`, `images-check`, `tenant-up` (real tenant scripts, dry run first), `ports`, `secrets`, `run-start` / `run-stop` (samplers, facts), `teardown` (stop, deprovision, purge, verify), `cleanup` |
| `host-sampler.py` | dedicated host | 1 Hz: `/proc/meminfo`, `/proc/vmstat` (`oom_kill`, swap), load, and per tenant `/status` and the tick histogram from `127.0.0.1:<metrics port>` |
| `gen-arm.sh` | shared test VM | per run: one `loadtest` per tenant (25 players, `-join direct`, sealed) or idle sampling; vmstat, runner CPU, container list, chrony |
| `latency-probe.py` | shared test VM | gateway TCP+TLS handshake (8 per tenant per run) and Nakama `GET /healthcheck` over TLS (20 per tenant per run) |
| `analyze.py` | workstation | per-run validity and stop rules, cells, density, per-tenant footprint, labelled linear estimates; `--self-test` runs offline |
| `image-tools.py` | dedicated host | inspect image config digests/revisions, journal imports, restore baseline tags and remove only session imports; `--self-test` runs offline |
| `dry-run-local.txt` | evidence | the tenant scripts' dry runs on the workstation (record 2.5), no AWS call, no Docker daemon |

Order:

```
python control.py plan          # local: run ids parse, order printed
python control.py preflight     # read only: git, instances, holds, cd.yml, runners, shared stack images
python run-session.py           # everything else; cleanup always runs once the host has started
```

`DENSITY_RESULTS` overrides the results directory (default
`backend/loadtest/results/2026-12-17-density-<shortsha of the commit that added the record>/`),
`DENSITY_SSH_KEY` the SSH key (default `~/.ssh/oracle_a1`), `DENSITY_ARTIFACTS` the workstation
directory for the saved images (default under the system temp directory; removed at cleanup).
Python 3.12+ and `aws`, `gh`, `ssh`, `git`, `go` on the workstation.

Offline checks (no host, no network):

```
python -m py_compile control.py analyze.py run-session.py host-sampler.py latency-probe.py
bash -n server-arm.sh && bash -n gen-arm.sh
python analyze.py --self-test
python image-tools.py --self-test
```

The second-session driver uploads `image-tools.py` before setup and journals every image load,
pull and retag. Cleanup restores the saved full image IDs, preserves all baseline IDs (including
dangling images), removes only journaled tags/IDs, and verifies the complete inventory. It never
prunes images. An empty import ledger is valid; unexpected inventory differences fail cleanup
and retain the host session directory for investigation, while apt services still resume.
The current Nakama plugin is a mounted `nakama.so`, identified by SHA256, not a repo-built image;
any future plugin image must be added to the helper's required-revision image set.
