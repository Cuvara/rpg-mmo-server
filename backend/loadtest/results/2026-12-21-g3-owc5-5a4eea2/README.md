# G3 option C attempt 5 (owner workstation, stack on the cloud test VM), 2026-12-21: raw evidence

Record: [`docs/measurements/2026-12-20-g3-owner-ws-soak.md`](../../../docs/measurements/2026-12-20-g3-owner-ws-soak.md)
section 9.9 (pre-registration 9.9.0, results 9.9.1 onward). Run notes of the task lead:
[`docs/plans/g3-ws-soak/run-notes-a5.md`](../../../../docs/plans/g3-ws-soak/run-notes-a5.md).

Result: **the one-hour S09 ran to completion and is INCONCLUSIVE** (exit 2: 14 pass, 0 fail, 1 inconclusive,
2 info). The one INCONCLUSIVE is `cross_client_convergence`: the pre-registered player build `f3cf87fc` has no
hook C4, so the check has no `render_tick` samples. Base record 6.2 requires a harness PASS, so pass rule D4 is
**not met**. Every gate before S09 PASSED: preflight P1-P7 (P3 measured), S01 untraced, S01 traced, S04 x3.
No snapshot gap above 250 ms (largest 220.1 ms); `analyze --delivery` is COMPLETE with 0 gaps in every class.

Attempt 1 and attempt 2 (both BLOCKED at preflight P3) are in
[`../2026-12-20-g3-owc-4cddd50/`](../2026-12-20-g3-owc-4cddd50/README.md); attempt 3 (BLOCKED at S04) is in
[`../2026-12-21-g3-owc3-89d83ad/`](../2026-12-21-g3-owc3-89d83ad/README.md); attempt 4 (BLOCKED at preflight P6)
is in [`../2026-12-21-g3-owc4-5a4eea2/`](../2026-12-21-g3-owc4-5a4eea2/README.md).

Server: `rpg-mmo-server` develop `5a4eea26` (fresh clone on the VM, scratch stack, `REDIS_PORT 7399`), game
server image `sha256:975faa443ed0...`, revision label `5a4eea26`. Testlab: rpg-factory `main` at `c706d263`
(git checkout on the workstation, clean; contains PR #180 and PR #182). Player: CUVARA_TESTLAB Windows build of
client `f3cf87fc` (`client_dirty: true`, as record section 4 states). Window: held 18:36:24Z-21:08:56Z, all UTC,
2026-12-21 (announced window `18:35Z 150min`).

## Run ids

| Run id | Command | Result |
|---|---|---|
| none | `T preflight-soak --window-announced "18:35Z 150min" --allow-agent <task worktree> --out <ev>/preflight/preflight-early-1838.json` (18:38:09Z-18:41:03Z, started before the 600 s wait of step 0d had ended) | exit 2: P6 FAIL (game server up 222 s, gateway 224 s); P1-P5 and P7 PASS. **Not counted** (record 9.9.8 item 1). A preflight has no run id; its file is `preflight/preflight-early-1838.json` |
| none | `T preflight-soak --window-announced "18:35Z 150min" --allow-agent <task worktree> --out <ev>/preflight/preflight.json` (18:47:35Z-18:50:28Z) | exit 0: P1-P7 PASS, P3 measured. File: `preflight/preflight.json` |
| `20261221T185035Z-S01-48u6` | `T run S01 --keep-stack` | PASS (13 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261221T185256Z-S01-xqbc` | `T run S01 --snapshot-trace --keep-stack` | PASS (13 pass, 0 fail, 0 inconclusive, 2 info); `provenance` PASS, three trace files fetched from tmpfs, rows 901 / 901 / 60 written, 0 dropped |
| `20261221T185541Z-S04-pakw` | `T run S04 --keep-stack` | PASS (14 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261221T185758Z-S04-3pyn` | `T run S04 --keep-stack` | PASS (14 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261221T190019Z-S04-50jz` | `T run S04 --keep-stack` | PASS (14 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261221T191118Z-S09-see7` | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <task worktree> --expect-player-sha f3cf87f --expect-server-sha 5a4eea26...` | **INCONCLUSIVE** (exit 2: 14 pass, 0 fail, 1 inconclusive `cross_client_convergence`, 2 info). Clean-host preflight 19:11:25Z-19:14:24Z P1-P6 PASS; scenario clock 19:17:01.620Z, one hour; clients exit 0 at 20:17:02Z; harness result 21:07:45Z |
| `20261221T191118Z-S09-see7` (`delivery.md`, `delivery.json`) | `T analyze <S09 run dir> --delivery` (21:09:24Z-21:09:49Z, exit 0, after teardown) | `delivery COMPLETE`: 0 gaps in RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN and in ALL-CLIENTS, SINGLE-CLIENT, UNKNOWN |

`T` stands for `python testlab/testlab.py --config <testlab.config.json>`, run from the rpg-factory checkout.
The harness stamps in `runs/*/orchestrator.log` and in the `logs/*.log` console outputs are the workstation's
local time, UTC+7 (for example `[02:11:25]` is 19:11:25Z); every other stamp in this directory is UTC.

## Paths

| Path | Contents |
|---|---|
| `preflight/preflight.json` | the counted `preflight-soak` result, checked 18:47:35Z, 24 samples over 120 s: `ok` true, `failed` `[]`, P1-P7 PASS. The P3 row keeps only the non-SETTLED agent (the allowed task-lead worktree); the 2 098 SETTLED rows are omitted (`settled_rows_omitted`) |
| `preflight/preflight-early-1838.json` | the early, not counted preflight, checked 18:38:10Z: `ok` false, `failed` `["P6"]`. Same P3 reduction |
| `logs/preflight.log`, `logs/preflight-early-1838.log` | console output, per-row result lines and exit code of the two preflights (0 and 2) |
| `logs/stack-up.log`, `logs/stack-down.log` | `stack up --build-server` (18:36:58Z-18:37:39Z, 17.7 s) and `stack down` (21:08:17Z-21:08:24Z) output and exit codes (0, 0) |
| `logs/s01-untraced.log`, `logs/s01-traced.log` | console output and exit code of `48u6` and `xqbc` |
| `logs/s04-1.log`, `logs/s04-2.log`, `logs/s04-3.log` | console output and exit code of `pakw`, `3pyn` and `50jz` |
| `logs/s09-start.txt`, `logs/s09.log` | S09 start stamp (19:11:17Z) and the console output and exit code (2) of `see7` |
| `logs/s09-analyze-delivery.log` | console output of `analyze --delivery` on `see7` |
| `logs/testlab.config.json` | the testlab configuration (`stack_mode external`, `stack_forward gateway,nakama`, `REDIS_PORT 7399`, scrubbed paths) |
| `logs/vm-sampler.sh`, `logs/ws-sampler.ps1`, `logs/lan-ping.ps1` | the three sampler scripts |
| `logs/collect5.py` | the copy-and-scrub script that produced this directory. The literal Windows user name, host name, key file name and VM login user that the real script matched are replaced in this copy by placeholders in angle brackets, so this copy does not run as is |
| `logs/excluded-originals.sha256` | sha256, size and path of the nine S09 client files that are not committed (below) |
| `hold/hold-set.txt`, `hold/hold-clear.txt` | deploy hold set and read back (18:36:24Z, `expires=2026-12-21T21:35:00Z`, mode 0640; no earlier hold, legacy path absent, 0 runner workers, last `cd.yml` runs 10:02:29Z and 09:23:56Z completed, 1-min load 0.91; the first plain write was denied and the hold was then set as the runner account) and cleared (21:08:51Z) |
| `hold/udp-rule-add.txt`, `hold/udp-rule-revoke.txt` | temporary UDP 9300 rule (`temp-g3-owner-ws`) added 18:36:54Z and revoked 21:08:55Z (0 left) |
| `host/cpu.csv.gz`, `host/net.txt` | workstation sampler, 18:37:47Z-21:08:51Z: total CPU every 5 s (1 800 samples) with `IndieRPGMMOAdventure`, `MsMpEng` and `python` CPU; UDP (`netstat -s -p udp`) and adapter counters every 60 s (150 snapshots) |
| `host/lan-ping.txt` | LAN-gateway ping, 1 s, 18:37:48Z-21:08:55Z, 8 980 replies (gateway address not written) |
| `vm/vm-foreign-load.csv` | VM foreign load, 174 rows 18:36:47Z-21:07:53Z, one per 51-55 s (base record 4.2). The first row is a baseline row. Column `steal_pct` is empty in every row (same sampler bug as attempts 1, 3 and 4); compute steal from `d_steal` over the sum of the `d_*` columns |
| `vm/docker-stats.txt` | the `docker stats --no-stream` output behind each row |
| `vm/udp-vm.txt`, `vm/nic-vm.txt`, `vm/meta.txt` | `/proc/net/snmp` `Udp:` lines, `ip -s link` of the default-route interface, and its name |
| `vm/stack-containers.txt` | scratch containers at teardown (`rpgs-gameserver` up 2 hours, the others up 3 hours) |
| `runs/<run id>/` | the harness run directory of each run id above: `results.json`, `report.md`, `run.json`, `scenario.json`, `control.json`, `redis.json`, `orchestrator.log`, `stack-up.log` (S01 and S04 runs), `host/` (`guard.ndjson`, `guard-summary.json`, `anydesk-events.ndjson`), `server/` (`status.ndjson`, `container.ndjson`, `entities.ndjson` or `.gz`, `metrics-start.txt`, `metrics-end.txt`, `metrics-after.txt`) and `client-0` to `client-2` |
| `runs/20261221T185256Z-S01-xqbc/server/snapshot-trace.csv*` | the three trace files of the traced S01 (`snapshot-trace.csv`, `.delivery.csv`, `.kcp.csv`; 93 818, 86 118 and 5 904 bytes) |
| `runs/20261221T191118Z-S09-see7/` | additionally: `delivery.md`, `delivery.json` (step 5b), `failure-summary.json` (derived from the INCONCLUSIVE check; it never changes a verdict), `host/preflight.json.gz` (the clean-host preflight, 19:11:25Z), `host/procs.ndjson.gz` and `host/procs-summary.json` (1 Hz top-process sampler), and `server/snapshot-trace.csv.gz`, `server/snapshot-trace.csv.delivery.csv.gz`, `server/snapshot-trace.csv.kcp.csv.gz` (the bind-store trace, 162 238 / 162 238 / 10 814 rows). The S09 `client-N/` directories hold `delivery.csv.gz`, `events.ndjson.gz`, `inputs.ndjson.gz`, `snapshots.ndjson.gz`, `plan.json`, `player.log`, `status.json`, `summary.json` |

## Not committed, and what changed

- **Nine S09 client files, 4.1 GB, are not committed: size.** For each of `client-0`, `client-1`, `client-2`
  of `runs/20261221T191118Z-S09-see7/`: `frames.csv` (about 110 MB), `render.csv` (about 63 MB) and
  `samples.ndjson` (about 1.2 GB). Their sha256 and exact sizes are in `logs/excluded-originals.sha256`
  (the unscrubbed originals, as the harness wrote them). The S09 numbers that come from them (frame time,
  `host_stalls`, `render_jumps`, `prediction_snaps`, `entity_lifecycle`, `cross_client_convergence`) are
  therefore **harness-graded readings in `results.json` and `report.md` that cannot be recomputed from this
  directory**. The S01 and S04 runs keep their `frames.csv.gz`, `render.csv` or `.gz` and `samples.ndjson.gz`.
- Files above 500 KB were gzipped after scrubbing (`*.gz`; text inside is scrubbed the same way, gzip header
  time 0).
- `shots/*.png` (player screenshots: 6 per client in `see7`, named in `results.json` `clients[].screenshots`)
  and each run's AnyDesk `ad-trace-excerpt.txt` (third-party log content) are not committed. The derived
  `host/guard-summary.json` and `host/anydesk-events.ndjson` are.
- The Orca worker inventory behind P3 is not committed. `preflight/preflight.json`,
  `preflight/preflight-early-1838.json` and `runs/20261221T191118Z-S09-see7/host/preflight.json.gz` keep the
  non-SETTLED row and `settled_rows_omitted` 2 098. The last file was delivered with the full inventory
  (102 496 bytes, sha256 `2a7b8df15b54bc8ae1b7ef77afdc7ac0efea2d6a3538718971e13ea59662731e`); the sub-session
  that wrote this README applied the same reduction as the other two (now 4 363 bytes) and kept every other
  key. The original stays in the task lead's run directory, not here.
- The VM clone, its sampler output directory, the bind trace directory and the scratch containers were removed
  at teardown; only the copies listed above remain.

## Scrub

Scrubbed by `logs/collect5.py`: every non-loopback IPv4 address to `<ip>`, MAC addresses to `<mac>`, the
workstation host name to `<host>`, the Windows user name to `<user>` and a key file name to `<key>` (the last two
do not occur in the committed files). The placeholders `<lab secret>`, `<stack host>`, `<stack public host>` and
`<deploy dir>` are written by the harness itself in its own output (`results.json`, `run.json`, `report.md`); they
are not rules of `collect5.py`. No account id, key path or secret is in these files.

Absolute machine paths are replaced by placeholders, in plain, forward-slash and JSON-escaped forms; the
separators after a placeholder are written as `/`.

| Placeholder | Replaces |
|---|---|
| `${RPG_FACTORY_WORKSPACE}` | the workspace root on the workstation (drive letter, `Workspaces`, `UnityIndie`); `${RPG_FACTORY_WORKSPACE}/.testlab-runs/...` is the testlab runs root, `${RPG_FACTORY_WORKSPACE}/rpg-factory` the testlab checkout and `${RPG_FACTORY_WORKSPACE}/.g3c5/server-ref` the local shallow clone named by `server_repo` |
| `<unity editor>` | the Unity Hub install directory of the editor (`<unity editor>/Unity.exe`) |
| `<user home>` | the Windows user profile (`<user home>\AppData\Roaming\AnyDesk\ad.trace` and `connection_trace.txt`, `<user home>\.local\state\...` in the P3 agent prompt) |
| `<vm home>` | the home directory of the VM login user (`<vm home>/g3c5-server` is the VM clone) |
| `<deploy dir>` | written by the harness: the deploy directory on the stack host (`<deploy dir>/.testlab-trace` is the bind trace store in `results.json` and `run.json`) |

Checked by the sub-session that wrote this README on the committed copies, **including the decompressed content
of every `*.gz` file** (62 files): every IPv4 address found is `127.0.0.1` or `0.0.0.0` (the default-route
prefix in `logs/lan-ping.ps1`, not a host address); no MAC address; no Windows user name, no VM login user, no
host name or domain, no key file name, no `.ssh`, `.pem` or `arn:aws` text; no 12-digit account id (the only
12-digit numbers that stand alone are the NIC byte and packet counters in `vm/nic-vm.txt`, an Orca run id in the
three preflight files, and fragments of sha256 hex strings in the `run.json` manifests; digits inside longer
numeric fields of the harness CSV and NDJSON files, such as microsecond stamps and fractional parts of
coordinates, match a naive 12-digit pattern too and are not identifiers). The security group rule id in
`hold/udp-rule-add.txt` is a rule id, not an account id. The earlier copy of `logs/collect5.py` contained the Windows user name, the host
name, the key file name and the VM login user as regex literals; they are replaced as stated in the path table.
No carriage return remains in any non-gzip file (see Integrity).

## Integrity

[`SHA256SUMS`](SHA256SUMS) holds one `sha256sum` line for every file in this directory except `SHA256SUMS`
itself, relative paths, sorted by path, generated after the last edit. Check it from this directory with
`sha256sum -c SHA256SUMS`.

The harness manifests (`runs/*/results.json` `provenance`, `runs/*/run.json` `evidence_files`) record SHA-256
hashes of the files **as the harness wrote them**, before the scrub, the gzip step, the line-ending change and
(for `host/preflight.json.gz`) the P3 reduction. The hashes in those manifests therefore do **not** match the
committed copies and are not verifiable from this repository; they were left as written. `SHA256SUMS` proves
that the committed copies have not changed since this README was written; it does not prove they equal the
harness originals.

Text files were written by the workstation with CRLF line endings. They were converted to LF in place (git stores
LF with `core.autocrlf input`), and `SHA256SUMS` hashes that LF form, so it verifies on the working tree and on a
fresh checkout. The bytes inside the `*.gz` files were not touched, except for `host/preflight.json.gz`, which was
rewritten as stated above.
