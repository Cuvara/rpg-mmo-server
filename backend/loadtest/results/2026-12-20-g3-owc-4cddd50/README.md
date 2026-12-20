# G3 option C (owner workstation, stack on the cloud test VM), 2026-12-20: raw evidence

Record: [`docs/measurements/2026-12-20-g3-owner-ws-soak.md`](../../../docs/measurements/2026-12-20-g3-owner-ws-soak.md)
section 9. Result: **BLOCKED at preflight P3 in two attempts**, no S01, S04 or S09 ran, no run id exists.
The top-level directories hold attempt 1 (testlab `f74fab1d`, 18:07Z-18:33Z); `attempt2/` holds
attempt 2 (testlab `4844d012`, 18:38Z-18:59Z) with the same layout, two preflights
(`preflight.json` 18:50Z, `preflight2.json` 18:55Z) whose P3 rows keep only the non-SETTLED agents
(`settled_rows_omitted` gives the count).

Server: `rpg-mmo-server` develop `4cddd50b` (fresh clone on the VM, scratch stack, `REDIS_PORT 7399`),
game server image `sha256:e01599aa...`, revision label `4cddd50b`. Testlab: rpg-factory `f74fab1d`
(git checkout on the workstation). Player: CUVARA_TESTLAB Windows build of client `f3cf87fc`
(not launched).

| Path | Contents |
|---|---|
| `preflight/preflight1.json` | `preflight-soak` result, 18:30:09Z, 24 samples over 120 s: P1 P2 P4 P5 P6 P7 PASS, P3 FAIL |
| `preflight/orca-worker-list-run_f5c5e1e42c24.json` | the `orca orchestration worker-list --run run_f5c5e1e42c24 --json` response that made P3 fail closed: four released workers, no `runId` field in any row |
| `preflight/orca-version.txt` | Orca CLI version (1.4.315) |
| `host/cpu.csv`, `host/net.txt` | workstation sampler: total CPU every 5 s, players/python/MsMpEng CPU; UDP (`netstat -s -p udp`) and adapter counters every 60 s |
| `host/lan-ping.txt` | LAN-gateway ping, 1 s (gateway address not written) |
| `vm/vm-foreign-load.csv` | VM foreign load, one row per about 52 s (record base 4.2). Column `steal_pct` is empty because of a sampler bug; compute steal from `d_steal` over the sum of the `d_*` columns |
| `vm/docker-stats.txt` | the `docker stats --no-stream` output behind each row |
| `vm/udp-vm.txt`, `vm/nic-vm.txt` | `/proc/net/snmp` `Udp:` lines (used instead of `netstat -su`, which is not installed; no package was installed on the VM) and `ip -s link` of the default-route interface |
| `hold/` | deploy hold set and read-back (18:07:39Z), CD check, step 0a note, UDP rule add (18:09Z) and revoke (18:33Z), hold clear (18:33:39Z) |
| `logs/` | `stack up` / `stack down` output, preflight console output, the testlab configuration and the three sampler scripts |

Scrubbed: every non-loopback IPv4 address to `<ip>`, MAC addresses to `<mac>`, the Windows user name
to `<user>`. No account id, key path or secret is in these files.
