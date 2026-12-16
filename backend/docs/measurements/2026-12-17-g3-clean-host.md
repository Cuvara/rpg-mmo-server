# G3 clean-host rendered-client soak and the #473 attribution plan (2026-12-17)

**Status: BLOCKED 2026-12-17: feasibility failed before any run; the soak plan below is
pre-registered for the run that the chosen option makes possible.** The dedicated instance was
never started by this task and is stopped. No preflight, no S01, no S04 and no S09 ran. **No run
id exists**, and this record contains no measured value of its own. Sections 3 and 4 are written
before any run; the commit that adds them is the proof of order. Results, when a run happens,
are added in later sections and do not edit sections 1-4.

## 1. Claim under test

Gate G3 (`READINESS-GATES.md`, "G3. Snapshot delivery gap"; table row at line 134: "Clean quiet-host
1 h S09 with the sampler on; bracketed server clock exchange before any one-way-latency claim")
stays open until a rendered-client one-hour S09 soak passes on a clean, quiet host. Issue #473
(delivery gaps up to 1.2 s and client RTT creep of +10 to +27 ms in the last 15 minutes of a soak,
with tick time, CPU, GC and KCP datagram drops flat) stays open for the same reason. The G3 status
cell records the history: T62 `20261023T071851Z-S09-i9fl` failed on a shared host; server-side soak
I3 and the WAN soak I3-WAN did not reproduce #473 with Go bots
(`2026-12-09-soak-i3.md`, `2026-12-14-soak-wan-i3.md`).

Two questions for the run this record plans:

1. **G3.** Does the rendered-client S09 (3 clients, 3600 s, `--snapshot-trace`) pass on a clean
   host, with `analyze --delivery` finding no unexplained gap above 250 ms and no host-guard event?
2. **#473 attribution.** If the late-soak gap or RTT creep reproduces on a clean host, which hop
   is late. If it does not reproduce, is that evidence enough to call the original observation host
   noise (section 3.4)?

This is **not** a capacity figure (ADR-7).

## 2. Feasibility on the dedicated instance

**Finding: the rendered-client testlab cannot run on the dedicated instance. BLOCKED.** The task
was to prove feasibility with one short S01 first. The finding below makes the S01 impossible
without a harness port, so none was started.

### 2.1 The instance

Facts from `aws ec2 describe-instances` and `describe-instance-types`, ap-southeast-2, 2026-12-17:

| | |
|---|---|
| Instance | `i-06c39713c4bc8202d`, Name `rpg-mmo-loadgen-i1` |
| Type | `c7i-flex.large`: 2 vCPU (1 core x 2 threads), 4096 MiB, no GPU |
| OS | Linux/UNIX (Ubuntu AMI) |
| State at the start of the task | `stopped`. This task never started it. It is stopped now. |
| Listed features | `nested-virtualization`. FreeTierEligible: True |
| Shared test VM, for contrast | `i-0e0b34428ab071e3c` (`rpg-test`), `m7i-flex.large`, 2 vCPU, 8192 MiB, running. Hosts the live meta stack, `rpg-tc`, `studio-hub`, monitoring and two GitHub runners, so it is not a clean host by definition. |

### 2.2 Why the testlab does not run there

Sources: rpg-factory at `e367f27fc61022e03c093195e02aa9b80d9ca436`, path `testlab/`.

| Finding | Citation |
|---|---|
| `run`, `suite`, `sweep` and `stack` work only on "Windows Git Bash (or PowerShell, cmd) with Windows Python". Under Linux the answer is "no: the players are Windows processes and process control uses `tasklist`/`taskkill`". | `testlab/README.md`, "Where each command works" |
| Prerequisites are a Windows host (the players are Windows processes) and WSL Ubuntu with a native `dockerd`. The scratch stack is driven through `wsl.exe`. | `testlab/README.md`, "Prerequisites" |
| Windows-only process and stack control: `wsl()` runs `wsl.exe -d <distro> --exec bash -c`; `tasklist`; `powershell`; `taskkill`; the WSL keep-alive; the runner's PowerShell call. | `testlab/lab/util.py:272-287`, `:295`, `:312`, `:322`; `testlab/lab/stack.py:507-531`; `testlab/lab/runner.py:33` |
| Host preflight P1-P7 and host guard G1-G6 are Windows checks: AnyDesk is read through PowerShell `Get-CimInstance Win32_Process`; `hostguard.ps1` and `hostprocs.ps1` run the guard. P2 = AnyDesk residents idle, P4 = build tools and `MsMpEng`, P6 = WSL uptime at or above the threshold, P3 = no active Orca agent (fails closed when the Orca worker list is unavailable), P7 = window announced (a runbook step). | `testlab/lab/hostguard.py:131-135`, `:682`, `:897`; `testlab/lab/thresholds.py`, rows "preflight P1" to "P7" |
| The player is a Windows Unity build (`build-client` calls `PlayerBuilder.Build`, target `StandaloneWindows64`). No Linux testlab player build exists in the harness flow. | testlab `build-client` flow |

Consequences:

- Clients on the Linux instance cannot run: no Windows, no player build, no `wsl.exe`, and the
  preflight and guard would not execute.
- "Clients on the dedicated instance, server on the test VM" does not help. The clients still need
  Windows, and the test VM is the shared host that the gate is trying to avoid.
- Even with a ported harness, 3 rendered Unity players (software rendering, no GPU) plus the full
  scratch stack (Nakama, Postgres, Redis, gateway, game server) on 2 vCPU and 4 GiB would load the
  host that is meant to prove quiet. P5 (host CPU) and the guard's foreign-load checks exist
  to refuse exactly that. Player CPU and RAM on a GPU-less host are **unmeasured**; no number is
  claimed here.

No run id exists for this section. No evidence directory was created under
`backend/loadtest/results/`.

## 3. Pre-registered soak plan (written before any run)

This plan applies to the run that one of the options in section 4 makes possible. It is fixed now
so that a result cannot move the rule.

### 3.1 Run order

Every step uses the same server build, recorded with its image or binary revision. A failed step
stops the order: no S09 starts on a host that failed a preflight or an S01/S04.

| Step | What | Output |
|---|---|---|
| 1 | Preflight-soak P1-P7 (`testlab/lab/thresholds.py` rows "preflight P1" to "P7"), announced window (P7) | PASS or the failing check, with its run id |
| 2 | S01 untraced (15 s, v2) | harness verdict, run id |
| 3 | S01 traced (`--snapshot-trace`) | harness verdict, run id; the trace files exist and carry rows |
| 4 | S04 x3 (40 s, v3, combat `min_damaged` 3) | three harness verdicts, three run ids |
| 5 | S09 `--duration 3600 --snapshot-trace` (v5, `requires_clean_host`: 3 clients, `map_01`, seed 9, cycle 300 s repeated) | harness verdict, run id, trace files, host-guard log |
| 5b | Trace collection, right after S09 ends and before any other scenario or the teardown (see below) | three non-empty trace files under `<results dir>/trace/`, row counts, server drop counters, a record that the stack is down |
| 6 | `analyze --delivery` on the S09 run | gap classes, largest receive gap |

**Step 5b, trace collection (fixed now).** The testlab at `e367f27` copies only the snapshot
trace itself (`fetch_snapshot_trace` in `testlab/lab/stack.py`: `docker cp` of
`SNAPSHOT_TRACE_PATH`, `/tmp/testlab-snapshot-trace.csv`, to `server/snapshot-trace.csv` in the
run directory; the native variant in `testlab/lab/native.py` copies the one file the same way).
It does not copy `<trace>.delivery.csv` or `<trace>.kcp.csv`. The default teardown
(`_with_stack_teardown` in `testlab/testlab.py`, which calls `stack.down`) removes the scratch
stack when the command ends, and a later scenario that restarts the game server truncates all
three files at startup (`SNAPSHOT-DELIVERY-TRACE.md` section 1). Without a step, the two
siblings that the attribution in 3.4 reads would be lost. So:

1. Run step 5 with `--keep-stack`, so the game server and its files survive the command.
2. After S09 ends, and before any other scenario, restart or teardown, copy all three files
   out of the game server container (`docker cp <container>:<path> <dest>`, as in
   `SNAPSHOT-DELIVERY-TRACE.md` section 1) into
   `backend/loadtest/results/<date>-g3-<runid>/trace/`:
   `testlab-snapshot-trace.csv`, `testlab-snapshot-trace.csv.delivery.csv` and
   `testlab-snapshot-trace.csv.kcp.csv` (the path of the snapshot trace plus the
   `.delivery.csv` and `.kcp.csv` siblings; the siblings are named from the trace path by
   `SNAPSHOT-DELIVERY-TRACE.md` section 1). If the server runs native, copy the same three
   files from the directory of `snapshot-trace.csv` under the testlab native root.
3. Verify each of the three files is non-empty. Record its byte size and its row count (data
   rows, header excluded) in the results directory.
4. Read the drop counters `snapshot_trace_rows_dropped`, `snapshot_delivery_rows_dropped` and
   `kcp_sample_rows_dropped` from the server `/status` (port `METRICS_ADDR`, default `:9101`;
   `SNAPSHOT-DELIVERY-TRACE.md` section 1 and `METRICS.md`), and record all three values
   before teardown. `SNAPSHOT-DELIVERY-TRACE.md` section 2 names `/metrics` series for the KCP
   retransmit counters (`gameserver_kcp_retransmits_total`), so record those from `/metrics` in
   the same read; the three trace drop counters are on `/status`, not `/metrics`. A non-zero drop
   count means the trace has holes: a missing row is then not evidence of a missing snapshot.
5. Only then tear the stack down (`testlab.py` stack down, or the stack's own `down`), and
   record in the results directory that it is down (the command and its output).

A missing or empty `trace.csv.delivery.csv` or `trace.csv.kcp.csv` makes the #473 attribution
**INCONCLUSIVE** for the hop it serves, not a PASS: the delivery file serves the hops from
`handed_us` through `acked_us`, and the kcp file serves the `srtt_ms`, retransmit and window
evidence. A missing or empty main trace does the same for the tick, gather and enqueue hops.
A gap-free soak without these files is a harness PASS only; it does not count as "not
reproduced on a clean host" in 3.4.

Results path pattern: `backend/loadtest/results/<date>-g3-<runid>/`, one directory per run id
(`<date>` is the day the run starts). Raw trace files, guard logs and the sampler output of step 5
go there. Each directory records the server revision, the testlab revision and the host, so a later
reader does not need this record to know what ran.

### 3.2 Expected values (written before the run)

| Quantity | Expected | Why |
|---|---|---|
| Snapshot max gap, per client | about 84 ms (83.8 to 84.0 ms) | `20261025T000549Z-S09-3ng5` max gap 84.0 / 83.8 / 82.7 ms; `20261028T201636Z-S09-nwdv` (soak #11) max gap 83.8 ms. 15 Hz is a 66.7 ms period, so a 83.8 ms maximum is one period plus jitter. |
| Gaps over 250 ms | 0, in any class | 3ng5: 0 classified gaps above 250 ms; nwdv: 0 gaps above 250 ms in any class, largest receive gap 129.9 ms |
| Snapshot rate | 15.0 Hz | nwdv: 15.0 Hz |
| KCP drops and closes | 0 | nwdv: KCP 0 drops and 0 closes |
| Server tick rate | at or above 59.9 Hz | nwdv: tick at or above 59.97 Hz; the 59.9 Hz floor sits just below that reading |
| Server memory growth | below 2.0 MiB/min | S09 v5 `memory_growth` max 2.0 MiB/min (server) |
| Server srtt, last 15 min against first 15 min | within +10 ms | I3 read 0.37 ms flat in both windows (`2026-12-09-soak-i3.md`); I3-WAN read 138.8 ms and 144.1 ms (`2026-12-14-soak-wan-i3.md`). #473's reported creep was +10 to +27 ms, so +10 ms is the lower end of the symptom. |
| Preflight, S01, S04 | PASS | The rules in 3.3. A failed preflight on a clean host is a finding about the host or the guard, not a soak result. |

Where an expectation turns out wrong, a later section marks it. It is not edited here.

### 3.3 Pass rules

From the scenario thresholds (testlab scenarios at `e367f27`) and the soak plan D4 rule recorded
in #473's comments:

- **S01 v2** (15 s, `max_gap` 250, `spawn_overlap` 0.5, other assertions as in the scenario) and
  **S04 v3** (40 s, combat `min_damaged` 3, other assertions as in the scenario): harness verdict PASS.
- **S09 v5** assertions, all must pass: `in_world`, `completed`, `logs_clean`, `memory_growth`
  (max 2.0 MiB/min, server), `entity_stability` (skip 60 s, max growth 0.1), `server_tick`,
  `kcp_health`, `render_jumps` (max_local 0, max_remote 2.0 per client-minute),
  `snapshot_cadence` (max_gap_ms 250), `snapshot_order`, `prediction_bound`, `enemy_budget`,
  `entity_lifecycle`, `cross_client_convergence`.
- **Soak pass rule (D4):** harness verdict PASS **and** `analyze --delivery` finds no unexplained
  gap above 250 ms **and** no host-guard event during the hour.
- A run that the host guard marks dirty is invalid for G3, not failed. It does not count for or
  against #473 (T62 `i9fl` is the example: one 4695 ms freeze from AnyDesk startup, which the
  sampler attributed to the host and which "does not convert the run to a pass",
  `READINESS-GATES.md` G3 status).

### 3.4 Attribution table for #473

The question for a gap or a creeping RTT is which hop is late. The evidence below separates the
host from the delivery path. Server stamps come from `GAMESERVER_SNAPSHOT_TRACE`
(`trace.csv`, `trace.csv.delivery.csv`, `trace.csv.kcp.csv`); the join key is `user_id` plus
`world_tick`; intervals are compared, never absolute times
(`gameserver-dotnet/docs/SNAPSHOT-DELIVERY-TRACE.md` section 3).

| Evidence | Source | Reading |
|---|---|---|
| Server handed and send stamps (`handed_us`, `first_sent_us`) against the tick that produced the snapshot | `GAMESERVER_SNAPSHOT_TRACE` | Late `handed_us`: the delay is inside the server before KCP (gather, data lane, write task). On time: the server side is cleared for that gap. |
| Server ACK stamp (`acked_us`) minus `first_sent_us` | `trace.csv.delivery.csv` | Large with `first_sent_us` close to `handed_us`: loss or delay after the server's socket, or a slow ACK at the client. On every connection at once, suspect the shared host or the WSL or Docker UDP path rather than one client. |
| Client receive stamps | testlab `DeliveryRecorder`, classes from `analyze --delivery` | Client interval minus server interval is the gap to explain. Where the two match, the server delivered at the pace the client saw. A large client gap with on-time server stamps, prompt `acked_us`, flat `srtt_ms` and no retransmits points at the client layer above KCP (read, decode, log, render freeze). |
| KCP `srtt_ms`, retransmits, hold, `snd_queue`, `rmt_wnd` | `trace.csv.kcp.csv` (1 Hz per connection), `/metrics` retransmit counters | Mean of the first 15 min against the last 15 min per connection. Rising `srtt_ms` or `rto_ms`, or retransmits with `first_sent_us` on time, point at path or host UDP delay. `snd_queue` above 0 or `rmt_wnd` 0 points at a KCP window stall. |
| UDP socket buffer errors on the server host and the client host | server host: `netstat -su` (Linux side); client host: `netstat -s -p udp` (Windows). Sampled at the start and at the end of step 5. | A rise in receive-buffer or packet-receive errors over the hour on either host points at the host socket path, not at the network. I3-WAN could not read the server side (`netstat` missing on the VM); this run must install it first. |
| CPU steal and foreign load | `/proc/stat` steal column on the Linux side; host guard load samples | Steal or foreign load aligned in time with a gap points at the host. A gap with a quiet guard and a quiet steal column does not. |
| Network-interface drops, errors and queue pressure on both hosts | Linux or WSL side, per interface: `ip -s link` (RX and TX dropped, errors, overrun) and `tc -s qdisc` (backlog, drops), plus `ethtool -S` where the driver exposes it (ENA on EC2 exposes counters such as `bw_in_allowance_exceeded` and `pps_allowance_exceeded`). Windows side: `Get-NetAdapterStatistics` (`ReceivedDiscardedPackets`, `ReceivedPacketErrors`, `OutboundDiscardedPackets`, `OutboundPacketErrors`) for the physical adapter and for the WSL virtual switch adapter. Sampled at the start and at the end of step 5 and every 60 s during it. Artifacts in `backend/loadtest/results/<date>-g3-<runid>/host/`: `nic-linux.txt`, `nic-windows.csv`. | A counter rise in the 60 s bucket of a gap points at that interface and host, for example an ENA allowance counter on the instance or a discard counter on the WSL virtual switch. No rise does not clear the host: these counters do not see kernel socket-queue delay. The 60 s interval is a choice, not a requirement of the tools; a counter delta is localised only to its 60 s bucket, so a gap shorter than the bucket is matched by bucket, not by instant. |

**Decision rule, fixed in advance:**

- **Not reproduced on a clean host (host noise).** No gap above 250 ms **and** the server
  `srtt_ms` mean of the last 15 min within +10 ms of the first 15 min on every connection.
  Together with a valid (guard-clean) PASS, this is the evidence on which a closing proposal for
  #473 rests. The closing decision stays with the owner (see section 5).
- **Reproduced.** Any gap above 250 ms, or an `srtt_ms` rise of more than +10 ms on any
  connection. Name the **first hop whose stamp is late** in the order: tick, gather, enqueue,
  `handed_us`, `first_sent_us`, `acked_us`, client receive stamp. File that hop on #473 with the
  run id and the evidence rows. If no stamp separates the hops, file the narrowed location (for
  example "after `first_sent_us`, before the client receive stamp: host UDP path") and name the
  instrument that is missing. A rise of a network-interface counter (drops, errors, overrun,
  queue backlog, ENA allowance) in the 60 s bucket of a gap points at that interface and host;
  record it with the gap. No counter rise does not clear the host, because the counters miss
  kernel socket-queue delay.
- **Invalid.** A guard event, a failed preflight or a freeze with a host-process cause makes the
  run invalid for both questions, as in 3.3.

Limits that stay: `first_sent_us` is when KCP wrote the last byte, not when the kernel or the NIC
sent it, so a delay inside the host's UDP stack looks like path delay; `acked_us` is when the
client's KCP layer acknowledged, not when the application read the frame; and a 1 s `kcp.csv`
sample can miss a stall shorter than a second (`gameserver-dotnet/docs/SNAPSHOT-DELIVERY-TRACE.md` section 4). No
one-way-latency claim is made without a bracketed server clock exchange (`READINESS-GATES.md` G3 row).

## 4. Options to unblock

Prices are on-demand, AWS Price List API, ap-southeast-2, shared tenancy, 2026-12-17. A session is
setup, build transfer, preflight, S01 (traced and untraced), S04 x3, the 3600 s S09 and analysis,
estimated at 3-4 h of instance time. EBS (gp3, about 60 GiB for a Windows image) costs cents for
the session.

| Type | OS | USD/h |
|---|---|---|
| c7i-flex.large | Windows | 0.198 |
| c7i-flex.2xlarge | Linux | 0.443 |
| c7i-flex.2xlarge | Windows | 0.792 |
| g4dn.xlarge | Linux | 0.684 |
| g4dn.xlarge | Windows | 0.868 |

| Option | What | Cost | Needs | Risks |
|---|---|---|---|---|
| **A. Windows EC2 with WSL2 under nested virtualization** (no harness change) | c7i-flex.2xlarge Windows (8 vCPU, 16 GiB). The testlab runs unchanged: Windows players, WSL2 `dockerd`, P1-P7 as designed. | about 0.79 USD/h, about 2.40-3.20 USD per session | Owner authorization of the cost and of a new instance (#506, shared-infra gate); a Windows player build artifact transfer | WSL2 under EC2 nested virtualization is listed as an instance feature but is **not proven** with this harness: a short S01 first. No GPU: players render through WARP (Microsoft Basic Render Driver), player CPU unmeasured. RDP is itself a remote-desktop session: control through SSM or SSH and keep RDP closed during the window. P3 needs Orca on the host or a documented, owner-approved substitute (#507: "P3 is not edited to pass"). |
| A', variant | g4dn.xlarge Windows (4 vCPU, 16 GiB, T4 GPU) | 0.868 USD/h, about 2.60-3.50 USD per session | as A | Nested virtualization is not listed for g4dn, so the stack would need `--server-mode native` plus a remote Nakama, Redis and gateway: a harness change. Not recommended. |
| **B. Port the testlab to Linux** | Linux process control, a Linux host guard (no AnyDesk; CPU steal, foreign load), local docker instead of `wsl.exe`, and a Linux testlab player build (Unity Linux Build Support, `-extraDefines CUVARA_TESTLAB`, Xvfb + Mesa llvmpipe). Instance c7i-flex.2xlarge Linux. | about 0.44 USD/h, about 1.30-1.80 USD per session, plus the engineering effort | An rpg-factory harness change (outside this task's owned paths) and a client build (unity-batch gate) | The new guard needs its own validation before its verdict counts. Largest effort; not free. |
| **C. Owner workstation in an announced quiet window** (free) | The harness's designed environment. Soak #11 passed there: run `20261028T201636Z-S09-nwdv`, server `a69af59`, native loopback, guard clean, max gap 83.8 ms. Later attempts were invalidated by owner AnyDesk sessions (#506). | 0 USD | The owner keeps AnyDesk and agents off for about 90 min and announces the window (P7) | It is the environment that #506 moved away from; one more owner-workstation hour does not by itself test a clean separate host. |

**Recommendation:** Option A with one short S01 feasibility probe first (about 0.5 h, about
0.40 USD) before paying for the hour; Option C if the owner can guarantee a quiet window.

## 5. What this record does not claim

- It does **not** close #473. No run happened. The prior evidence stands as filed on the issue and
  in the G3 status cell: I3 and I3-WAN did not reproduce #473 with Go bots, and nwdv passed once on
  a native loopback hour on a single host, with closing "left as the owner's call".
- It does **not** change the G3 verdict. G3 stays open. Its status cell needs a note that the clean
  separate-host attempt was BLOCKED on 2026-12-17 and why, nothing more.
- It does **not** claim that a Linux host or a GPU-less host would pass or fail the rendered
  clients. Player CPU and RAM on such a host are unmeasured.
- It does **not** state a capacity figure, and no number in section 3.2 is one. Per-server player
  capacity stays unknown under ADR-7.
- It does **not** change any testlab threshold. The thresholds quoted are policy values at
  `e367f27`; `READINESS-GATES.md` G3 notes that the testlab marks the 250 ms values as policy,
  unvalidated.
- The instance `i-06c39713c4bc8202d` was never started by this task and is stopped, so this task
  incurred no instance cost.
