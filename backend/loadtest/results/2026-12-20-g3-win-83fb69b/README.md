# G3 option A: temporary Windows AWS client host, 2026-12-20 (BLOCKED)

Evidence for section 9 of
[`backend/docs/measurements/2026-12-20-g3-win-soak.md`](../../../docs/measurements/2026-12-20-g3-win-soak.md).
No S09 soak ran. The host was found client-host-bound in S01 and every run is INVALID by host
guard G5, so the run order stopped after S01 and the instance was terminated.

## Revisions

| Item | Value |
|---|---|
| Server (stack on the shared cloud test VM, scratch stack, separate clone) | `rpg-mmo-server` develop `83fb69bf0935b70b202329b5e403265df13d648d`; game server image `sha256:1a9a58abb27039318efd833b87157d20175d8a4c1cc1f84f7612af6b008b8328`; `repos.server.dirty` is `true` in `results.json` (not attributed) |
| Testlab (harness) | `rpg-factory` `f74fab1d100b9ef0790eca8b937511200bc1e03c` (merge of PR #174, external-stack mode), shipped to the instance as a `git archive` zip; the commit id is the zip comment. The harness read no git checkout, so `provenance` is INCONCLUSIVE (`provenance.factory.sha missing`) |
| Client player | `IndieRPGMMOAdventure` `f3cf87fc330933625cb127ed2461e3b2417186ef` (CUVARA_TESTLAB build, StandaloneWindows64) |
| Client host | AWS `m7i-flex.large`, 2 vCPU, 8 GiB, no GPU (WARP), Windows Server 2025, ap-southeast-2 |
| Stack mode | testlab `stack_mode external`, `stack_forward gateway,nakama`, `REDIS_PORT 7399`; KCP/UDP 9300 direct from the instance to the VM through a temporary security-group rule (source = the instance's security group), revoked at teardown |

## Layout

| Path | Content |
|---|---|
| `raw/preflight1.json`, `raw/logs/preflight1.*` | preflight 1: P4 FAIL (MsMpEng mean 8.665 % of host right after setup) |
| `raw/preflight2.json`, `raw/logs/preflight2.*` | preflight 2: OK; P1 P2 P4 P5 P6 P7 PASS, P3 NOT_APPLICABLE (attested unmanaged host); P5 mean 48.42 % with `shared_host: true` |
| `raw/runs/20261220T113919Z-S01-5mwi/` | S01 v2, 3 clients, 800x600: INVALID (G5) |
| `raw/runs/20261220T114322Z-S01-8fgj/` | S01 v2, 2 clients, 800x600: INVALID (G5) |
| `raw/runs/20261220T114647Z-S01-4fos/` | S01 v2, 1 client, 320x240 (diagnostic only): INVALID (G5) |
| `raw/host-samples/cpu.csv` | client host total CPU and per-process CPU (players, python, MsMpEng) every ~5 s |
| `raw/host-samples/net.txt` | `netstat -s -p udp` and `Get-NetAdapterStatistics` every ~60 s |
| `raw/logs/probe.*`, `raw/logs/sshcheck.*` | console-session probe on the instance; SSH reachability of the VM stack |
| `vm/vm-load.txt` | VM loadavg, `/proc/stat` cpu line and GitHub runner worker count every ~60 s |
| `vm/vm-docker-stats.txt`, `vm/vm-net.txt` | VM `docker stats` of all containers; VM `netstat -su` / `ip -s link` |

## Scrubbing

The VM private IPv4 address and its hostname were replaced with `<vm-private-ip>` and
`<vm-hostname>`, and interface MAC addresses in `vm/vm-net.txt` with `<mac>`. The harness had
already redacted the stack host (`<stack host>`) and secrets (`<lab secret>`). No operator address,
key path, account id or instance id is in this directory. `harness-error.txt` was not produced and
is not committed.
