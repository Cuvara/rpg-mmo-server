# G3 option C attempt 3 (owner workstation, stack on the cloud test VM), 2026-12-21: raw evidence

Record: [`docs/measurements/2026-12-20-g3-owner-ws-soak.md`](../../../docs/measurements/2026-12-20-g3-owner-ws-soak.md)
section 9.7. Result: **BLOCKED at step 3**. Preflight P1-P7 all PASS and S01 PASS, but S04 failed
its `combat` check in 2 of 3 runs, and the pre-registered order stops there. Step 4 (S09, one hour)
and step 5b did not run, so **no S09 run id exists**.

Attempt 1 and attempt 2 (both BLOCKED at preflight P3) are in
[`../2026-12-20-g3-owc-4cddd50/`](../2026-12-20-g3-owc-4cddd50/README.md).

Server: `rpg-mmo-server` develop `89d83ad6` (fresh clone on the VM, scratch stack, `REDIS_PORT 7399`),
game server image `sha256:a498404c...`, revision label `89d83ad6`. Testlab: rpg-factory `main` at
`f96b28fe` (git checkout on the workstation, clean; contains PR #175 and PR #176). Player:
CUVARA_TESTLAB Windows build of client `f3cf87fc` (`client_dirty: true`, as record section 4 states).
Window 08:02:55Z-08:33:24Z, all UTC, 2026-12-21.

## Run ids

| Run id | Command | Result |
|---|---|---|
| `20261221T081852Z-S01-kmom` | `T run S01 --keep-stack` | PASS (13 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261221T082108Z-S01-b98m` | `T run S01 --snapshot-trace --keep-stack` | INCONCLUSIVE (exit 2; 12 pass, 1 inconclusive `provenance`, 2 info) |
| `20261221T082457Z-S04-agxo` | `T run S04 --keep-stack` | PASS (14 pass, 0 fail, 2 info) |
| `20261221T082714Z-S04-xivm` | `T run S04 --keep-stack` | FAIL (13 pass, 1 fail `combat`, 2 info) |
| `20261221T082929Z-S04-11st` | `T run S04 --keep-stack` | FAIL (13 pass, 1 fail `combat`, 2 info) |

## Paths

| Path | Contents |
|---|---|
| `preflight/preflight.json` | `preflight-soak` result, 08:15:20Z, 24 samples over 120 s: P1-P7 all PASS. The P3 row keeps only the non-SETTLED agent (the allowed task-lead worktree); the 2 067 SETTLED rows are omitted (`settled_rows_omitted`) |
| `logs/preflight.log` | preflight console output and exit code |
| `logs/stack-up.log`, `logs/stack-down.log` | `stack up --build-server` (08:04:01Z-08:04:41Z) and `stack down` (08:32:48Z-08:32:55Z) output and exit codes |
| `logs/s01-a.log`, `logs/s01-b.log` | console output and exit code of `kmom` and `b98m` |
| `logs/s04-1.log`, `logs/s04-2.log`, `logs/s04-3.log` | console output and exit code of `agxo`, `xivm` and `11st` |
| `logs/testlab.config.json` | the testlab configuration (`stack_mode external`, `stack_forward gateway,nakama`, `REDIS_PORT 7399`, scrubbed paths) |
| `logs/vm-sampler.sh`, `logs/ws-sampler.ps1`, `logs/lan-ping.ps1` | the three sampler scripts |
| `hold/hold-set.txt`, `hold/hold-clear.txt` | deploy hold set and read back (08:03:33Z, `expires=2026-12-21T13:30:00Z`; no earlier hold, legacy path absent, 0 runner workers, last `cd.yml` run 05:19Z completed) and cleared (08:33:05Z, both paths absent) |
| `hold/udp-rule-add.txt`, `hold/udp-rule-revoke.txt` | temporary UDP 9300 rule (`temp-g3-owner-ws`) added 08:03:51Z and revoked 08:33:18Z (0 left) |
| `hold/ssh-rule-add.txt`, `hold/ssh-rule-revoke.txt` | temporary TCP 22 rule (`temp-g3-owner-ws-ssh`, a deviation from record section 2f) added 08:02:55Z and revoked 08:33:21Z (0 left) |
| `host/cpu.csv`, `host/net.txt` | workstation sampler: total CPU every 5 s, players/python/MsMpEng CPU; UDP (`netstat -s -p udp`) and adapter counters every 60 s |
| `host/lan-ping.txt` | LAN-gateway ping, 1 s, 08:04:55Z-08:33:21Z (gateway address not written) |
| `vm/vm-foreign-load.csv` | VM foreign load, 33 rows, about one per 52 s (base record 4.2). Column `steal_pct` is empty (same sampler bug as attempt 1); compute steal from `d_steal` over the sum of the `d_*` columns |
| `vm/docker-stats.txt` | the `docker stats --no-stream` output behind each row |
| `vm/udp-vm.txt`, `vm/nic-vm.txt`, `vm/meta.txt` | `/proc/net/snmp` `Udp:` lines, `ip -s link` of the default-route interface, and its name |
| `vm/stack-containers.txt` | scratch containers after `stack up` and the game server image id and revision label |
| `runs/<run id>/` | the harness run directory of each run id above: `results.json`, `report.md`, `run.json`, `scenario.json`, `control.json`, `redis.json`, `orchestrator.log`, `stack-up.log` (`b98m` and `agxo` only), `failure-summary.json` (non-PASS runs only), `host/` (`guard.ndjson`, `guard-summary.json`, `anydesk-events.ndjson`), `server/` (`status.ndjson`, `container.ndjson`, `entities.ndjson` or `.gz`, `metrics-start.txt`, `metrics-end.txt`, `metrics-after.txt`) and `client-0` to `client-2` (`delivery.csv`, `events.ndjson`, `frames.csv.gz`, `inputs.ndjson`, `plan.json`, `player.log`, `render.csv` or `.gz`, `samples.ndjson.gz`, `snapshots.ndjson`, `status.json`, `summary.json`) |

`runs/20261221T082108Z-S01-b98m/` has no `server/snapshot-trace.csv`: the harness fetches the trace with
`docker cp`, which cannot read the game server's tmpfs `/tmp` (rpg-factory #178), and that is the
`provenance` INCONCLUSIVE. No trace file is in this directory.

## Not committed, and what changed

- Files above 500 KB were gzipped after scrubbing (`*.gz`; text inside them is scrubbed the same way,
  gzip header time 0).
- `shots/*.png` (22 MB of player screenshots) are not committed: size.
- The AnyDesk `ad-trace-excerpt.txt` of each run is not committed: third-party log content. The
  derived `host/guard-summary.json` and `host/anydesk-events.ndjson` are.
- The Orca worker inventory behind P3 is not committed; `preflight.json` keeps the non-SETTLED
  rows and the SETTLED counts by status.

## Scrub

Scrubbed: every non-loopback IPv4 address to `<ip>`, MAC addresses to `<mac>`, the Windows user name
to `<user>`, the stack host's address to `<stack host>`, secrets to `<lab secret>`. No account id,
key path or secret is in these files.

Absolute machine paths are replaced by placeholders, in plain, forward-slash and JSON-escaped forms
(also inside the `*.gz` files, decompressed, scrubbed and recompressed). The separators after a
placeholder are written as `/`, and the lower-case spelling of the workspace root that the Orca
worktree registry reports is covered as well.

| Placeholder | Replaces |
|---|---|
| `${RPG_FACTORY_WORKSPACE}` | the workspace root on the workstation (drive letter, `Workspaces`, `UnityIndie`); `${RPG_FACTORY_WORKSPACE}/.testlab-runs/...` is the testlab runs root and `${RPG_FACTORY_WORKSPACE}/rpg-factory` is the testlab checkout |
| `<unity editor>` | the Unity Hub install directory of the editor (`<unity editor>/Unity.exe`) |
| `<user home>` | the Windows user profile (`<user home>/AppData/Roaming/AnyDesk/ad.trace` and `connection_trace.txt`) |
| `<vm home>` | the home directory of the VM login user (`<vm home>/g3c3-server` is the VM clone) |

## Integrity: the run manifests are not verifiable from this repository

The harness manifests (`runs/*/results.json` `provenance`, `runs/*/run.json` `evidence_files`) record
SHA-256 hashes of the files **as the harness wrote them**: before the IP, MAC, user name, secret and
path scrub, and before the gzip step. Those original files are not committed, and the harness hashes
were left as written (not recomputed). So the hashes in those manifests do **not** match the committed
copies and cannot be checked from this repository.

[`SHA256SUMS`](SHA256SUMS) is the integrity record of the committed copies: one `sha256sum` line for
every file in this directory except `SHA256SUMS` itself, relative paths, sorted by path, generated
after the last scrub. Check it from this directory with `sha256sum -c SHA256SUMS`. It proves the copies
have not changed since the scrub; it does not prove they equal the harness originals. Text files are stored
with LF line endings (the workstation wrote CRLF and git normalizes it on commit), and `SHA256SUMS` hashes
that LF form, so it verifies on a fresh checkout.
