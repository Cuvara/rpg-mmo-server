# G3 option C attempt 6 (owner workstation, stack on the cloud test VM), 2026-12-22: raw evidence

Record: [`docs/measurements/2026-12-20-g3-owner-ws-soak.md`](../../../docs/measurements/2026-12-20-g3-owner-ws-soak.md)
section 9.10 (pre-registration 9.10.0, results 9.10.1 onward). Run notes of the task lead:
[`docs/plans/g3-ws-soak/run-notes-a6.md`](../../../../docs/plans/g3-ws-soak/run-notes-a6.md).

Result: **the one-hour S09 ran to completion and is a PASS** (exit 0: 15 pass, 0 fail, 0 inconclusive, 2 info).
`cross_client_convergence`, which had no reading in attempt 5, is graded PASS (103 605 439 pairs, p95 0.0037, max
0.8877 against p95 0.35 and max 1.0) because the player build `4e5465cd` has hook C4. Pass rule D4 is **met**: harness
PASS, no snapshot gap above 250 ms (largest 221.1 ms), no host-guard event. `analyze --delivery` is COMPLETE with 0 gaps
in every class. Every gate before S09 PASSED: C4 smoke, preflight P1-P7 (P3 measured), S01 untraced, S01 traced, S04 x3.
The record does not close #473 or G3; that stays the owner's decision, and this run is the owner workstation in an
announced window, not a separate clean host (#506).

Earlier attempts: attempt 1 and attempt 2 (both BLOCKED at preflight P3) are in
[`../2026-12-20-g3-owc-4cddd50/`](../2026-12-20-g3-owc-4cddd50/README.md); attempt 3 (BLOCKED at S04) in
[`../2026-12-21-g3-owc3-89d83ad/`](../2026-12-21-g3-owc3-89d83ad/README.md); attempt 4 (BLOCKED at preflight P6) in
[`../2026-12-21-g3-owc4-5a4eea2/`](../2026-12-21-g3-owc4-5a4eea2/README.md); attempt 5 (S09 INCONCLUSIVE, no hook C4) in
[`../2026-12-21-g3-owc5-5a4eea2/`](../2026-12-21-g3-owc5-5a4eea2/README.md).

Server: `rpg-mmo-server` develop `2daf9cc7` (fresh clone on the VM, scratch stack, `REDIS_PORT 7399`), game server
image `sha256:1565857b2052...`, revision label `2daf9cc7`. Testlab: rpg-factory `main` at `c706d263` (git checkout on
the workstation, clean). Player: CUVARA_TESTLAB Windows build of client develop `4e5465cd` (hook C4, `client_dirty:
true`, as record section 4 states; Netcode `v0.53.0` from the manifest pin). Window: held 03:32:29Z-06:20:22Z, all UTC,
2026-12-22 (announced window `03:40Z 210min`).

## Run ids

| Run id | Command | Result |
|---|---|---|
| `20261222T033429Z-S01-axsr` | `T run S01 --keep-stack` (03:34:29Z-03:36:30Z; the C4 smoke, **not counted** as step 2a) | PASS (13 pass, 0 fail, 0 inconclusive, 2 info); `render_tick` non-null in 295 of 295 samples per client, `render_clock` `binder`, `render_clock_unavailable` null. The smoke ran with 3 AnyDesk resident processes at 0.0-0.078 % CPU (record 9.10.8 item 7) |
| none | `T preflight-soak --window-announced "03:40Z 210min" --allow-agent <task worktree> --out <ev>/preflight/preflight.json` (03:45:20Z-03:48:14Z) | exit 0: P1-P7 PASS, P3 measured. File: `preflight/preflight.json`. A preflight has no run id |
| `20261222T034820Z-S01-6l5s` | `T run S01 --keep-stack` | PASS (13 pass, 0 fail, 0 inconclusive, 2 info) |
| `20261222T035016Z-S01-0ok1` | `T run S01 --snapshot-trace --keep-stack` | PASS (13/0/0/2); `provenance` PASS, three trace files fetched from tmpfs, rows 909 / 909 / 60 written, 0 dropped |
| `20261222T035257Z-S04-0z0z` | `T run S04 --keep-stack` | PASS (14 pass, 0 fail, 0 inconclusive, 2 info); `combat_effect` 76 enemies killed by casters |
| `20261222T035513Z-S04-iw3a` | `T run S04 --keep-stack` | PASS (14/0/0/2); `combat_effect` 77 (one above the expected 73-76) |
| `20261222T035735Z-S04-g86d` | `T run S04 --keep-stack` | PASS (14/0/0/2); `combat_effect` 75; max snapshot gap 151.4 / 152.6 / 154.3 ms, 9 gaps of 130-154 ms per client at 03:58:53.7Z-03:58:55.7Z that coincide with LAN-gateway ping replies of 11, 15 and 25 ms |
| `20261222T040831Z-S09-hnio` | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <task worktree> --expect-player-sha 4e5465c --expect-server-sha 2daf9cc7714dc182ada9cfe764ecb1851525632a` | **PASS** (exit 0: 15 pass, 0 fail, 0 inconclusive, 2 info). Clean-host preflight 04:08:38Z-04:11:31Z P1-P6 PASS; scenario clock 04:14:09.845Z, one hour; clients exit 0 at 05:14:11Z; harness result 06:19:23Z |
| `20261222T040831Z-S09-hnio` (`delivery.md`, `delivery.json`) | `T analyze <S09 run dir> --delivery` (06:20:41Z-06:21:31Z, exit 0, after teardown) | `delivery COMPLETE`: 0 gaps in RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN and in ALL-CLIENTS, SINGLE-CLIENT, UNKNOWN |

`T` stands for `python testlab/testlab.py --config <testlab.config.json>`, run from the rpg-factory checkout.
The harness stamps in `runs/*/orchestrator.log` and in the `logs/*.log` console outputs are the workstation's
local time, UTC+7 (for example `[11:11:31]` is 04:11:31Z); every other stamp in this directory is UTC.

## Paths

| Path | Contents |
|---|---|
| `preflight/preflight.json` | the counted `preflight-soak` result, checked 03:45:20.8Z, 24 samples over 120 s: `ok` true, `failed` `[]`, P1-P7 PASS. The P3 row keeps only the non-SETTLED agent (the allowed task-lead worktree); the 2 104 SETTLED rows are omitted (`settled_rows_omitted`) |
| `logs/preflight.log` | console output, per-row result lines and exit code of the preflight |
| `logs/stack-up.log`, `logs/stack-down.log` | `stack up --build-server` (03:33:36Z-03:34:19Z, `stack.sh` 19.0 s) and `stack down` (06:19:56Z) output and exit codes (0, 0) |
| `logs/c4-smoke-s01.log`, `logs/s01-untraced.log`, `logs/s01-traced.log` | console output and exit code of `axsr`, `6l5s` and `0ok1` |
| `logs/s04-1.log`, `logs/s04-2.log`, `logs/s04-3.log` | console output and exit code of `0z0z`, `iw3a` and `g86d` |
| `logs/s09-start.txt`, `logs/s09.log` | S09 start and end stamps (04:08:31Z and 06:19:23Z) and the console output and exit code (0) of `hnio` |
| `logs/s09-analyze-delivery.log` | console output of `analyze --delivery` on `hnio` |
| `logs/testlab.config.json` | the testlab configuration (`stack_mode external`, `stack_forward gateway,nakama`, `REDIS_PORT 7399`, scrubbed paths) |
| `logs/testlab-build.json` | the player build record: `client_head` `4e5465cd72d5dced3372fdb1336026ab6cdaf806`, `client_dirty` true, Netcode `v0.53.0` from `Packages/packages-lock.json (manifest pin)`, `embedded` false |
| `logs/build-client-20261222T032717Z-validate.log`, `logs/build-client-20261222T033026Z-player.log.gz`, `logs/build-client.out`, `logs/build-player.out`, `logs/build_player.py` | the player build: the validate step (`[TestLabScene] VALIDATE PASS`, then Unity hung on exit and was killed, so `build-client.out` says "validate failed (exit 1)"), the player step run by `build_player.py` (`Build Finished, Result: Success`, exit 0) |
| `logs/vm-sampler.sh`, `logs/ws-sampler.ps1`, `logs/lan-ping.ps1` | the three sampler scripts |
| `logs/collect6.py` | the copy-and-scrub script that produced this directory. The literal Windows user name, host name, key file name and VM login user that the real script matched are replaced in this copy by placeholders, so this copy does not run as is |
| `logs/excluded-originals.sha256` | sha256, size and path of the nine S09 client files that are not committed (below) |
| `hold/hold-set.txt`, `hold/hold-clear.txt` | deploy hold set and read back (03:32:29Z, `expires=2026-12-22T07:40:00Z`, mode 0640; no earlier hold, legacy path absent, 0 runner workers, last `cd.yml` runs 2026-12-21T22:24:12Z and 10:02:29Z completed, 1-min load 1.15) and cleared (06:20:18Z) |
| `hold/udp-rule-add.txt`, `hold/udp-rule-revoke.txt` | temporary UDP 9300 rule (`temp-g3-owner-ws`) added 03:33:31Z and revoked 06:20:21Z (0 left) |
| `host/cpu.csv.gz`, `host/net.txt` | workstation sampler, 03:34:25Z-06:20:21Z: total CPU every 5 s (1 976 samples) with `IndieRPGMMOAdventure`, `MsMpEng` and `python` CPU; UDP (`netstat -s -p udp`) and adapter counters every 60 s (165 snapshots; the `Wi-Fi` adapter carries the traffic, `Ethernet` reads 0 packets) |
| `host/lan-ping.txt` | LAN-gateway ping, 1 s, 03:34:25Z-06:20:22Z, 9 859 replies (gateway address not written) |
| `vm/vm-foreign-load.csv` | VM foreign load, 191 rows 03:32:58Z-06:18:53Z, one per 51-53 s (base record 4.2). The first row is a baseline row. Column `steal_pct` is empty in every row (same sampler bug as attempts 1, 3, 4 and 5); compute steal from `d_steal` over the sum of the `d_*` columns |
| `vm/docker-stats.txt` | the `docker stats --no-stream` output behind each row |
| `vm/udp-vm.txt`, `vm/nic-vm.txt`, `vm/meta.txt` | `/proc/net/snmp` `Udp:` lines, `ip -s link` of the default-route interface, and its name |
| `vm/stack-containers.txt` | scratch containers at teardown (`rpgs-gameserver` up 2 hours, the others up 3 hours) |
| `runs/<run id>/` | the harness run directory of each run id above: `results.json`, `report.md`, `run.json`, `scenario.json`, `control.json`, `redis.json`, `orchestrator.log`, `stack-up.log`, `host/` (`guard.ndjson`, `guard-summary.json`, `anydesk-events.ndjson`), `server/` (`status.ndjson`, `container.ndjson`, `entities.ndjson` or `.gz`, `metrics-start.txt`, `metrics-end.txt`, `metrics-after.txt`) and `client-0` to `client-2`. The S01 and S04 `client-N/` directories hold `delivery.csv`, `events.ndjson`, `frames.csv.gz`, `inputs.ndjson`, `plan.json`, `player.log`, `render.csv.gz`, `samples.ndjson.gz` (with `render_tick` and `render_clock`), `snapshots.ndjson`, `status.json`, `summary.json` |
| `runs/20261222T035016Z-S01-0ok1/server/snapshot-trace.csv*` | the three trace files of the traced S01 (`snapshot-trace.csv`, `.delivery.csv`, `.kcp.csv`; 94 652, 86 895 and 5 904 bytes) |
| `runs/20261222T040831Z-S09-hnio/` | additionally: `delivery.md`, `delivery.json` (step 5b), `host/preflight.json.gz` (the clean-host preflight, 04:08:38Z), `host/procs.ndjson.gz` and `host/procs-summary.json` (1 Hz top-process sampler), and `server/snapshot-trace.csv.gz`, `server/snapshot-trace.csv.delivery.csv.gz`, `server/snapshot-trace.csv.kcp.csv.gz` (the bind-store trace, 162 236 / 162 236 / 10 814 rows). The S09 `client-N/` directories hold `delivery.csv.gz`, `events.ndjson.gz`, `inputs.ndjson.gz`, `snapshots.ndjson.gz`, `plan.json`, `player.log`, `status.json`, `summary.json` |

## Not committed, and what changed

- **Nine S09 client files, 4.19 GB, are not committed: size.** For each of `client-0`, `client-1`, `client-2`
  of `runs/20261222T040831Z-S09-hnio/`: `frames.csv` (about 115 MB), `render.csv` (about 105 MB) and
  `samples.ndjson` (about 1.2 GB). Their sha256 and exact sizes are in `logs/excluded-originals.sha256`
  (the unscrubbed originals, as the harness wrote them). The S09 numbers that come from them (frame time,
  `host_stalls`, `render_jumps`, `prediction_snaps`, `entity_lifecycle`, `cross_client_convergence`) are
  therefore **harness-graded readings in `results.json` and `report.md` that cannot be recomputed from this
  directory**, and the `render_tick` of the S09 clients cannot be counted here; the S01 and S04 runs keep their
  `frames.csv.gz`, `render.csv.gz` and `samples.ndjson.gz`, which show `render_tick` non-null in every row.
- Files above 500 KB were gzipped after scrubbing (`*.gz`; text inside is scrubbed the same way, gzip header
  time 0).
- `shots/*.png` (player screenshots) and each run's AnyDesk `ad-trace-excerpt.txt` (third-party log content) are not
  committed. The derived `host/guard-summary.json` and `host/anydesk-events.ndjson` are.
- The Orca worker inventory behind P3 is not committed. `preflight/preflight.json` and
  `runs/20261222T040831Z-S09-hnio/host/preflight.json.gz` keep the non-SETTLED row and `settled_rows_omitted` (2 104
  and 2 101). The `<run>/host/preflight.json.gz` reduction was applied by the task lead before copying (original
  sha256 prefix `25c2f797addfbfdb`); every other key is kept.
- The VM clone, its sampler output directory, the bind trace directory and the scratch containers were removed
  at teardown; only the copies listed above remain.
- The temporary TCP 22 rule of the run lead is not recorded in any file here; no address is written anywhere.

## Scrub

Scrubbed by `logs/collect6.py`: every non-loopback IPv4 address to `<ip>`, MAC addresses to `<mac>`, the
workstation host name to `<host>`, the Windows user name to `<user>` and a key file name to `<key>` (the last two
do not occur in the committed files). The placeholders `<lab secret>`, `<stack host>`, `<stack public host>` and
`<deploy dir>` are written by the harness itself in its own output (`results.json`, `run.json`, `report.md`); they
are not rules of `collect6.py`. No account id, key path or secret is in these files.

Absolute machine paths are replaced by placeholders, in plain, forward-slash and JSON-escaped forms; the
separators after a placeholder are written as `/`.

| Placeholder | Replaces |
|---|---|
| `${RPG_FACTORY_WORKSPACE}` | the workspace root on the workstation (drive letter, `Workspaces`, `UnityIndie`); `${RPG_FACTORY_WORKSPACE}/.testlab-runs/...` is the testlab runs root, `${RPG_FACTORY_WORKSPACE}/rpg-factory` the testlab checkout and `${RPG_FACTORY_WORKSPACE}/.g3c6/server-ref` the local shallow clone named by `server_repo` |
| `<unity editor>` | the Unity Hub install directory of the editor (`<unity editor>/Unity.exe`) |
| `<user home>` | the Windows user profile (`<user home>\AppData\Roaming\AnyDesk\ad.trace` and `connection_trace.txt`, `<user home>\.local\state\...` in the P3 agent prompt) |
| `<vm home>` | the home directory of the VM login user (`<vm home>/g3c6-server` is the VM clone) |
| `<deploy dir>` | written by the harness: the deploy directory on the stack host (`<deploy dir>/.testlab-trace` is the bind trace store in `results.json` and `run.json`) |

Checked by the sub-session that wrote this README on the committed copies, **including the decompressed content
of every `*.gz` file** (78 files; 386 files in all before this README and `SHA256SUMS`), with a script that matches: every
IPv4 address found is `127.0.0.1` or `0.0.0.0` (in `logs/lan-ping.ps1`, `logs/collect6.py`, the build and player logs and
the `player.log` and `run.json` files of the runs, as loopback or the default-route prefix, not a host address); no MAC
address; no Windows user name, no host name of the workstation, no VM login user (`/home/<name>` other than the `<vm home>`
placeholder, `ubuntu@`, `ec2-user`), no key file name, no `.ssh`, `.pem`, `.ppk`, `id_rsa` or `id_ed25519` text, no `arn:aws`,
no `amazonaws` or `compute` domain; no 12-digit account id (the only 12-digit numbers that stand alone are the NIC byte and
packet counters in `vm/nic-vm.txt` and a Unity package-cache hash, `org.nuget.system.text.json@<12 digits>`, in the validate
log and the player log; digits inside longer numeric fields of the harness CSV and NDJSON files, such as microsecond stamps and
fractional parts of coordinates, match a naive 12-digit pattern too and are not identifiers). The security group rule id in
`hold/udp-rule-add.txt` is a rule id, not an account id. The package-version text `name@1.2.3` of the Unity logs and the
`spawn@1` of the server status match a naive `user@host` pattern and are not logins. The earlier copy of `logs/collect6.py`
contained the Windows user name, the host name, the key file name and the VM login user as regex literals; they are replaced as
stated in the path table. No carriage return remains in any non-gzip file (see Integrity).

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
fresh checkout. The bytes inside the `*.gz` files were not touched (the decompressed content of
`logs/build-client-20261222T033026Z-player.log.gz` still carries the Unity log's own carriage returns).
