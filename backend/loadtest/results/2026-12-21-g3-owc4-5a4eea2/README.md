# G3 option C attempt 4 (owner workstation, stack on the cloud test VM), 2026-12-21: raw evidence

Record: [`docs/measurements/2026-12-20-g3-owner-ws-soak.md`](../../../docs/measurements/2026-12-20-g3-owner-ws-soak.md)
section 9.8 (pre-registration 9.8.0, results 9.8.1 onward). Result: **BLOCKED at step 1 (preflight)**.
P1-P5 and P7 PASS and **P6 FAILED** on a harness defect (rpg-factory #181: the `docker inspect` format of
`stack_uptime` fails for a container without a healthcheck, so two running containers read as missing).
Section 3 and 9.8.0 stop the order on a P6 FAIL, so step 2 (S01), step 3 (S04), step 4 (S09) and step 5b
did not run. **No run id exists for this attempt**: no scenario started, so there is no `runs/` directory
and no `results.json`.

Attempt 1 and attempt 2 (both BLOCKED at preflight P3) are in
[`../2026-12-20-g3-owc-4cddd50/`](../2026-12-20-g3-owc-4cddd50/README.md); attempt 3 (BLOCKED at S04) is in
[`../2026-12-21-g3-owc3-89d83ad/`](../2026-12-21-g3-owc3-89d83ad/README.md).

Server: `rpg-mmo-server` develop `5a4eea26` (fresh clone on the VM, scratch stack, `REDIS_PORT 7399`), game
server image `sha256:ef7f9e79affa...`, revision label `5a4eea26`. Testlab: rpg-factory `main` at `4f42c023`
(git checkout on the workstation; contains PR #180). The CUVARA_TESTLAB player build was not started.
Window: held 17:48:41Z-18:05:25Z, all UTC, 2026-12-21 (announced window `17:45Z 150min`).

## Run ids

| Run id | Command | Result |
|---|---|---|
| none | `T preflight-soak --window-announced "17:45Z 150min" --allow-agent <task worktree> --out preflight/preflight.json` (17:59:59Z-18:02:52Z) | exit 2: P6 FAIL; P1-P5 and P7 PASS. A preflight has no run id; its file is `preflight/preflight.json` |
| none | S01, S01 traced, S04 x3, S09, `analyze --delivery` | NOT RUN (the order stopped at step 1) |

## Paths

| Path | Contents |
|---|---|
| `preflight/preflight.json` | `preflight-soak` result, checked 17:59:59Z, 24 samples over 120 s: `ok` false, `failed` `["P6"]`. The P3 row keeps only the non-SETTLED agent (the allowed task-lead worktree); the 2 097 SETTLED rows are omitted (`settled_rows_omitted`) |
| `logs/preflight.log` | preflight console output, per-row result lines and exit code (2) |
| `logs/stack-up.log`, `logs/stack-down.log` | `stack up --build-server` (17:49:14Z-17:49:54Z) and `stack down` (18:04:48Z-18:04:55Z) output and exit codes (0, 0) |
| `logs/testlab.config.json` | the testlab configuration (`stack_mode external`, `stack_forward gateway,nakama`, `REDIS_PORT 7399`, scrubbed paths) |
| `logs/rpg-factory-issue-181.md` | the text of rpg-factory #181 (P6 docker template defect), filed 18:07Z |
| `logs/vm-sampler.sh`, `logs/ws-sampler.ps1`, `logs/lan-ping.ps1` | the three sampler scripts |
| `hold/hold-set.txt`, `hold/hold-clear.txt` | deploy hold set and read back (17:48:41Z, `expires=2026-12-21T20:45:00Z`; no earlier hold, legacy path absent, 0 runner workers, last `cd.yml` runs 10:02:29Z and 09:23:56Z completed, 1-min load 1.45) and cleared (18:05:08Z, both paths absent) |
| `hold/udp-rule-add.txt`, `hold/udp-rule-revoke.txt` | temporary UDP 9300 rule (`temp-g3-owner-ws`) added 17:49:09Z and revoked 18:05:25Z (0 left) |
| `host/cpu.csv`, `host/net.txt` | workstation sampler: total CPU every 5 s, `MsMpEng` and `python` CPU (no player process ran); UDP (`netstat -s -p udp`) and adapter counters every 60 s |
| `host/lan-ping.txt` | LAN-gateway ping, 1 s, 17:50:09Z-18:05:24Z (gateway address not written) |
| `vm/vm-foreign-load.csv` | VM foreign load, 18 rows 17:49:02Z-18:03:54Z, about one per 52 s (base record 4.2). The first row is a baseline row (its `d_*` columns sum to 1). Column `steal_pct` is empty (same sampler bug as attempts 1 and 3); compute steal from `d_steal` over the sum of the `d_*` columns |
| `vm/docker-stats.txt` | the `docker stats --no-stream` output behind each row |
| `vm/udp-vm.txt`, `vm/nic-vm.txt`, `vm/meta.txt` | `/proc/net/snmp` `Udp:` lines, `ip -s link` of the default-route interface, and its name |
| `vm/stack-containers.txt` | scratch containers 17:50:07Z (six, up 31-38 s) and the game server image id and revision label |
| `vm/p6-diagnosis.txt` | the read-only P6 diagnosis on the VM, 18:04:01Z: Docker server version, the harness format failing with the template error, the same fields with `{{with}}`, and the Docker install date |

There is **no `runs/` directory** in this attempt (no scenario ran), no `shots/` and no `hold/ssh-rule-*.txt`
(the temporary TCP 22 rule `temp-g3a4-owner-ws-ssh` was added and is revoked by the run lead; record 9.8.8).

## Not committed, and what changed

- No file is above 500 KB (largest: `host/cpu.csv`, 51 KB), so nothing was gzipped.
- The Orca worker inventory behind P3 is not committed; `preflight.json` keeps the non-SETTLED row and the
  SETTLED counts by status.
- The VM clone, its sampler output directory and the scratch containers were removed at teardown; only the
  copies listed above remain.

## Scrub

Scrubbed: every non-loopback IPv4 address to `<ip>`, MAC addresses to `<mac>`, the Windows user name to
`<user>`, the stack host's address to `<stack host>` (and `<stack public host>` in the game server's public
address setting), secrets to `<lab secret>`. No account id, key path or secret is in these files.

Absolute machine paths are replaced by placeholders, in plain, forward-slash and JSON-escaped forms; the
separators after a placeholder are written as `/`.

| Placeholder | Replaces |
|---|---|
| `${RPG_FACTORY_WORKSPACE}` | the workspace root on the workstation (drive letter, `Workspaces`, `UnityIndie`); `${RPG_FACTORY_WORKSPACE}/.g3c4/server-ref` is the local shallow clone named by `server_repo` |
| `<unity editor>` | the Unity Hub install directory of the editor (`<unity editor>/Unity.exe`) |
| `<user home>` | the Windows user profile (`<user home>/AppData/Roaming/AnyDesk/ad.trace` and `connection_trace.txt`, `<user home>/.local/state/...` in the P3 agent prompt) |
| `<vm home>` | the home directory of the VM login user (`<vm home>/g3c4-server` is the VM clone) |

Checked on the committed copies (no `*.gz` file exists): `grep -rEo '\b([0-9]{1,3}\.){3}[0-9]{1,3}\b'` finds
only `0.0.0.0` (the default-route prefix in `logs/lan-ping.ps1`, not a host address); no MAC address, no
Windows or VM user name (the only `ubuntu` is the OS tag of the Docker package version in
`vm/p6-diagnosis.txt`), no host name or domain, no `.ssh`, key file or `arn:aws` text, no 12-digit account id (the only 12-digit numbers are NIC byte
and packet counters in `vm/nic-vm.txt` and `host/net.txt` and the Orca run id in `preflight.json`), no
carriage return and no non-ASCII character. The security group rule ids in `hold/udp-rule-add.txt` are
rule ids, not account ids.

## Integrity

[`SHA256SUMS`](SHA256SUMS) holds one `sha256sum` line for every file in this directory except `SHA256SUMS`
itself, relative paths, sorted by path, generated after the last edit. Check it from this directory with
`sha256sum -c SHA256SUMS`. There are no harness run manifests in this attempt, so there are no harness hashes
that the scrub could have invalidated. Text files are stored with LF line endings.
