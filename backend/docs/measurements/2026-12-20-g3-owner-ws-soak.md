# G3 rendered-client soak from the owner workstation against the shared cloud test VM: pre-registration amendment (2026-12-20, option C)

**Status: PRE-REGISTERED, not run.** Written before any data of this topology exists. The run
needs the run lead's go (section 8). Results are added in section 9 after the run, without editing
sections 1-8.

This record amends
[`2026-12-20-g3-win-soak.md`](2026-12-20-g3-win-soak.md) (the "base record"). Option A of the base
record, a temporary Windows AWS client host, ended BLOCKED (base record section 9): the host
without a GPU was client-host-bound under WARP, and host guard G5 invalidated every run on a host
without an AnyDesk trace file. The owner chose option C: the **owner workstation** (Windows, with
a GPU) runs the harness and the three rendered players, and the server stack stays on the shared
cloud test VM in the testlab's external-stack mode, as in option A.

Everything in the base record sections 4 to 7 applies unless this record changes it. The pass
rules (base record 6.2, from 2026-12-17 section 3.3) and the attribution table and decision rule
(base record 6.4, from 2026-12-17 section 3.4) are **not changed**.

## 1. Claim under test

Unchanged from the base record section 1: does a valid one-hour rendered-client S09 v5 pass, and
does #473 (snapshot delivery gaps up to 1.2 s) reproduce, with the per-hop trace to attribute any
gap.

## 2. What changes against the base record

| # | Base record (option A) | This record (option C) |
|---|---|---|
| a | Client host: temporary AWS `m7i-flex.large`, 2 vCPU, no GPU, WARP | Client host: the owner workstation, Windows, hardware GPU. Soak #11 (`20261028T201636Z-S09-nwdv`) passed on this workstation, then with a native loopback server |
| b | Client to VM path: inside one AWS region | **Public internet, Vietnam to Sydney.** I3-WAN measured about 141 ms RTT on this path, a bot snapshot interval max of 196.6 ms, and LAN-gateway ping spikes of 33-67 ms correlated with 4 of 5 ACK-side stalls (`2026-12-14-soak-wan-i3.md`) |
| c | P2: AnyDesk not installed; G5 fired on every poll (no trace file) | AnyDesk is **installed and stopped** on the workstation, and its `ad.trace` file exists. G5 should then read a log identity. This is confirmed in the preflight and the first S01 (section 3), and **not worked around** if it is wrong |
| d | P3: no Orca on the instance, NOT_APPLICABLE attested | **Orca is present**, so P3 is **measured**. The only allowed agent is the task-lead worktree that drives the run (`--allow-agent`); every other agent on the workstation must be idle (section 3) |
| e | Harness shipped as a `git archive` (provenance INCONCLUSIVE) | Harness run from the rpg-factory **git checkout** at `f74fab1d` or later; `provenance.factory.sha` must resolve |
| f | Temporary VM security-group rule with the instance's security group as source | A temporary inbound **UDP 9300** rule on the VM security group for the owner's current public IPv4 /32, description `temp-g3-owner-ws`, revoked after the run. KCP cannot go through an SSH forward. The gateway and Nakama hops go through the SSH local forwards (`stack_forward gateway,nakama`) |
| g | Budget: instance-hours | 0 USD. No instance. The cost is the owner's time: a quiet window of about 2.5 h |

### 2.1 Expected values that change

Base record 6.3 applies, with these changes for path (b):

| Quantity | Expected | Note |
|---|---|---|
| Snapshot max gap per client | **about 200 ms**; a value at or below 196.6 ms (the I3-WAN bot maximum on the same path) is the expected reading. A gap above 250 ms fails `snapshots` and is attributed before any conclusion | The 84 ms loopback values of `nwdv` do not apply to a WAN path. The gate value stays 250 ms; this record does not move it |
| Server `srtt_ms` level | about 140 ms; last 15 min within +10 ms of the first 15 min | I3-WAN read 138.8 ms first and 144.1 ms last 15 min, with two connections stepping +30 to +50 ms. A step on one connection with flat others points at the path |
| Client frame time | p95 well below 33.4 ms (hardware GPU) | Not graded in S09. A frame of 250 ms or more in two or more processes is a host stall (row `host_stalls`) |
| Client-host-bound rule (base record 5.4) | not expected to trigger | Still applies as written |
| Server tick, KCP drops, memory, rate | as base record 6.3 | Unchanged |

### 2.2 Added attribution signal

**LAN-gateway ping**, 1 s cadence, from the workstation to its default gateway for the whole timed
window, written to `host/lan-ping.txt`. I3-WAN showed it is the signal most correlated with
shared stalls on this path. A gap above 250 ms whose 1 s bucket holds a LAN-gateway ping spike,
with on-time server stamps (`handed_us`, `first_sent_us`) and a flat `srtt_ms` elsewhere, is read
as **path (local network)**, not server. This adds a row to base record 6.4 and changes no other
row.

The client-host CPU sampler of the base record 5.2 (5 s) and the UDP/NIC counters of 4.5
(Windows `netstat -s -p udp` and `Get-NetAdapterStatistics`, 60 s) also run on the workstation.
The VM samplers of 4.2 and 4.5 run on the VM.

## 3. Preflight P1-P7 on the workstation

Rows quoted from rpg-factory `testlab/lab/thresholds.py` at `f74fab1d` (base record 6.1 quotes the
same rows at `e367f27`). **No check is edited, skipped or relaxed to pass** (#507).

| Check | Rule | How it applies here |
|---|---|---|
| P1 no backend session | no `--backend` process and no session event in the last 120 s | The owner closes interactive agent sessions before the window |
| P2 AnyDesk residents idle | mean CPU < 0.5 % and max < 1.0 % of host over 120 s | AnyDesk stopped: an empty resident set is expected |
| P3 no ACTIVE agent | a `working` agent with a live terminal blocks; unavailable worker list fails closed; `--allow-agent` matches one worktree | **Measured.** `--allow-agent` names only this task's worktree (it drives the run and sleeps in a wait between steps). The run lead and every other session must not be `working`. A P3 FAIL stops the run |
| P4 build tools and Defender | build tools mean <= 2.0 %, `MsMpEng` mean < 5.0 % | No Unity, `dotnet`, `go` or compiler activity on the workstation during the window. Option A failed P4 once right after setup; a FAIL here is re-run once after 5 min, and a second FAIL stops the run |
| P5 host CPU | mean <= 50.0 %; above 30.0 % flags shared-host | Expected well below 30 % |
| P6 stack warm (external) | the remote scratch stack's game server and gateway containers running, healthy and up >= 600 s | The stack is brought up at least 10 min before the preflight |
| P7 window announced | the owner names the window (`--window-announced "HH:MMZ 150min"`) | The owner announces a window of at least 150 min |

**G5 check (change c).** The preflight and the first S01 must show `host/guard-summary.json`
`paths.ad_trace` not null and no G5 event. If G5 fires, the run stops BLOCKED, the evidence is
kept, and the rpg-factory follow-up (base record 9.5, item 1) is the fix. No AnyDesk log is created,
copied or touched to make G5 pass.

**Preflight acceptance:** P1-P7 all PASS (P3 measured, not NOT_APPLICABLE).

## 4. Run order and exact commands

The harness runs from the rpg-factory checkout on the workstation in Git Bash. The configuration
file is the option A one, `stack_mode external`, `stack_forward gateway,nakama`,
`stack_ports {"REDIS_PORT": 7399}`, with the workstation's player and Unity paths. Environment:
`TESTLAB_STACK_SSH=<user>@<vm>`, `TESTLAB_STACK_SSH_KEY=<key>`,
`TESTLAB_STACK_REMOTE_DIR=<fresh clone on the VM>`, `MSYS2_ENV_CONV_EXCL=TESTLAB_STACK_REMOTE_DIR`.
Values are not written to this record. `T` below stands for
`python testlab/testlab.py --config <testlab.config.json>`.

| Step | Command or action | Time |
|---|---|---|
| 0a | Take the VM deploy hold (base record 4.1). Wait until the VM's GitHub runner has no `Runner.Worker` and the 1-min load average stays below 1.5 for 5 min | 5-20 min |
| 0b | Fresh clone of `rpg-mmo-server` develop on the VM in its own directory; record its SHA as `<server-sha>`. Start the VM samplers (4.2, 4.5) | 3 min |
| 0c | Add the temporary UDP 9300 rule for the owner /32: `aws ec2 authorize-security-group-ingress --group-id <vm-sg> --ip-permissions 'IpProtocol=udp,FromPort=9300,ToPort=9300,IpRanges=[{CidrIp=<owner-ip>/32,Description=temp-g3-owner-ws}]'`, the address read from `https://checkip.amazonaws.com` into a shell variable and never printed. `g3-win-instance.sh vm-udp-rule` is not used: it takes the client **instance's** address and matches only its own description | 1 min |
| 0d | `T stack up --build-server` (the scratch stack on the VM), then wait at least 600 s for P6. Start the workstation samplers (CPU 5 s, UDP/NIC 60 s, LAN-gateway ping 1 s) | 15 min |
| 1 | `T preflight-soak --window-announced "<HH:MMZ> 150min" --allow-agent <this worktree> --out <results>/preflight/preflight.json` | 2 min |
| 2 | `T run S01 --keep-stack` (untraced), then `T run S01 --snapshot-trace --keep-stack` | 6 min |
| 3 | `T run S04 --keep-stack` three times | 8 min |
| 4 | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <this worktree> --expect-player-sha f3cf87f --expect-server-sha <server-sha>` | 65 min |
| 5b | Copy the three `GAMESERVER_SNAPSHOT_TRACE` files from the VM game server container (base record 4.3), then `T analyze <S09 run dir> --delivery` | 10 min |
| 6 | `T stack down`; revoke the UDP rule (`aws ec2 revoke-security-group-ingress --group-id <vm-sg> --security-group-rule-ids <id>`, the id found by its description `temp-g3-owner-ws`; no other rule is touched); stop the samplers; remove the VM clone; clear the deploy hold | 5 min |

Every run carries `--keep-stack`. Without it the harness stops the scratch stack after each run
(`testlab.py` `_with_stack_teardown`), the next run starts it again, and the S09 clean-host
preflight would then fail P6 (up < 600 s). The stack is stopped once, in step 6.

**Duration:** about 2 h of timed work plus 5-20 min waiting for the VM runner, so a **150 min
window**. S01 and S04 must PASS before S09 starts; a FAIL or INVALID there stops the order and is
reported with its run id.

The player is the CUVARA_TESTLAB Windows build of client `f3cf87fc` already on the workstation.
Its `testlab-build.json` records `client_dirty: true` (Unity reserialized assets in the build
worktree; no source edit). The report shows it as "+ uncommitted changes". This record accepts it
and states it; the build worktree is kept until the run ends.

## 5. Owner preconditions and do-not list for the window

Before the window:

- Announce the window start (UTC) and length (at least 150 min).
- Keep AnyDesk stopped; do not delete or move its `ad.trace` file.
- Close other Claude, Codex and Orca agent sessions, or leave them idle (P3). The run lead stays
  idle except for messages.
- Plug in power; disable sleep and screen lock for the window; no Windows Update restart pending.

During the window, do **not**:

- start AnyDesk, RDP or any remote-desktop tool, or a screen share;
- build anything (Unity, `dotnet`, `go`), run a game, a video call, a browser with video, or a
  large download or upload (path (b) shares the home uplink);
- touch, move, minimise or resize the three player windows, or lock the screen;
- restart the router or change networks (the UDP rule is bound to the current public IP).

## 6. Evidence and results path

As base record section 7: `backend/loadtest/results/<date>-g3-<runid>/`, with `preflight/`,
`trace/`, `host/` (adding `lan-ping.txt`), `hold/` and the harness run directories. Scrubbed
before commit: every non-loopback IPv4 address (the VM address, the owner's public address, the
LAN gateway), hostnames, MAC addresses, key paths and user names. No account id or secret.

## 7. What changes for #473 and G3

- A valid PASS (base record 6.2) with no unexplained gap above 250 ms and flat `srtt_ms` is the
  rendered-client S09 that G3 asks for, on a host that passed P1-P7. It is evidence that #473 does
  not reproduce on this path; closing #473 and G3 stays an owner decision (base record section 10).
- It is not a "separate clean host" in the sense of #506: it is the owner workstation in an
  announced window. The G3 status text says so.
- A gap above 250 ms is attributed with base record 6.4 plus section 2.2 here before anything is
  written about the server.

## 8. Go conditions

The run does not start until all of these hold: the run lead gives the go for the window; the owner
has announced the window and confirmed section 5; the VM deploy hold can be taken; the UDP 9300
/32 rule is authorised as a temporary shared-infrastructure change. If one is missing, the run is
not started and this record stays PRE-REGISTERED.

## 9. Results

Written 2026-12-20 after the attempt. Sections 1-8 are not edited. The status line at the top of
this record still reads PRE-REGISTERED; this section supersedes it. Raw evidence:
[`loadtest/results/2026-12-20-g3-owc-4cddd50/`](../../loadtest/results/2026-12-20-g3-owc-4cddd50/README.md).

### 9.1 Verdict

**BLOCKED at preflight P3 in two attempts. No S01, S04 or S09 ran; no run id exists.** Attempt 1
(testlab `f74fab1d`, 18:30Z) failed P3 on a guard defect; attempt 2 (testlab `4844d012`, the fix
of that defect, 18:50Z and 18:55Z) failed P3 on ten stale, retained Orca dispatch records of other
runs whose liveness Orca cannot prove (section 9.6). In attempt 1, preflight P3 failed
closed on a defect of the guard, not on the host: the testlab's Orca worker inventory
(rpg-factory `testlab/lab/hostguard.py` `_orca_workers`, at `f74fab1d`) requires every row of
`orca orchestration worker-list --run <id> --json` to carry `runId == <id>`, and the Orca CLI on
the workstation (1.4.315) returns worker rows without a `runId` field. The first run with any
worker (`run_f5c5e1e42c24`, four workers, all `succeeded`/`exited`/`released`) therefore raised
"worker-list returned a worker outside requested run", and P3 reports "Orca worker-list
unavailable; complete per-run inventory cannot rule out live supervised workers". Section 3 says a
P3 FAIL stops the run, and the session note says no guard is worked around, so the run stopped
and the host was released at 18:33Z.

#473 is neither closed nor reproduced by this record. G3 stays open.

### 9.2 What ran

Revisions: server `rpg-mmo-server` develop `4cddd50b` (fresh clone on the VM; scratch stack,
`REDIS_PORT 7399`), game server image `sha256:e01599aa...` with revision label `4cddd50b`; testlab
rpg-factory `f74fab1d` from its git checkout (change e); player CUVARA_TESTLAB Windows build of
client `f3cf87fc` (not launched). `server_repo` in the testlab configuration names a local shallow
clone of develop at the same `4cddd50b`, so that the S09 `--expect-server-sha` check would read the
commit the VM built (testlab `soakinputs.check` reads the local checkout's HEAD).

| Step (section 4) | Time (UTC) | Result |
|---|---|---|
| 0a deploy hold | 18:07:39Z | Set at `/var/lib/rpg-deploy-control/deploy-hold` (the `DEPLOY_HOLD_FILE` value), `expires=2026-12-20T21:30:00Z`, read back; the legacy path was absent; no CD run in progress (last `cd.yml` run 15:52Z, completed). No runner worker at any sample. **Deviation:** the 1-min load average never stayed below 1.5 for 5 min (1.20-2.45 from 18:08Z to 18:29Z; the VM's `dockerd` uses 27 % of one core over its lifetime). The run went on at 18:30Z without that condition; a VM-loaded bucket would have been flagged per base record 4.2 |
| 0b clone, VM samplers | 18:08Z | Clone `4cddd50b`. `netstat` is not installed on the VM; the UDP counters were read from `/proc/net/snmp` instead, and no package was installed |
| 0c UDP 9300 rule | 18:08:49Z | `sgr-017453966889f0cf6`, owner /32, description `temp-g3-owner-ws`. No other UDP 9300 rule existed |
| 0d `T stack up --build-server` | 18:09Z-18:10:18Z | Exit 0, health ok. Workstation samplers (CPU 5 s, UDP/NIC 60 s, LAN-gateway ping 1 s) started 18:09:58Z |
| 1 `T preflight-soak --window-announced "18:30Z 150min" --allow-agent <this worktree>` | 18:30:09Z, 24 samples over 120 s | **FAILED P3**. P1 PASS (0 backends), P2 PASS (AnyDesk mean 0.0 %, max 0.0 %), P4 PASS (build tools 0.0 %, MsMpEng 0.0 %), P5 PASS (host mean 2.84 %, not shared-host), P6 PASS (scratch game server up 1344 s), P7 PASS. P3: the only ACTIVE agent was this task-lead worktree, matched by `--allow-agent` (`allowed: true`); the FAIL came from the worker inventory alone |
| 2-5b | | Not run |
| 6 teardown | 18:33:16Z-18:33:39Z | `T stack down` exit 0, 0 `rpgs-*` containers left; rule `sgr-017453966889f0cf6` revoked (`Return: True`, 0 rules with description `temp-g3-owner-ws` left); samplers stopped; VM clone removed; deploy hold cleared, both paths confirmed absent |

**G5 precondition (change c).** `preflight1.json` `paths.ad_trace` names the AnyDesk trace file on
the workstation (not null), so the G5 failure mode of option A is not expected here. G5 itself is
evaluated during a run, and no run took place, so this record does not show that G5 stays quiet.

### 9.3 Readings while the host was held (attribution context only)

| Host | Reading |
|---|---|
| Workstation | total CPU mean 5.7 %, max 19.5 % (281 samples, 18:09Z-18:33Z); LAN-gateway ping 1406 replies, max 55 ms, 0 timeouts |
| VM | 29 rows 18:08Z-18:32Z: 1-min load 1.20-2.41, steal 0.01 % of CPU time, foreign containers 6.80-35.12 % of one vCPU summed, 0 runner workers |

### 9.4 Follow-ups

1. **rpg-factory testlab, P3 worker inventory (fixed by `4844d012`, PR #175, not yet merged).** `hostguard._orca_workers` must accept the
   worker-list rows that Orca 1.4.x returns (no `runId` in a row; the page's
   `scope.run`/`scope.source == "flag"` already identifies the run), with a test that uses a
   recorded 1.4.315 response (`preflight/orca-worker-list-run_f5c5e1e42c24.json`). Until it is
   fixed, P3 cannot pass on any host where Orca has ever run a worker, so no clean-host soak can
   start on the owner workstation. The run lead files it in rpg-factory.
2. Base record 9.5 item 1 (G5 attested no-AnyDesk mode) is unchanged; it does not block option C.
3. The step 0a load condition (below 1.5 for 5 min) is not reachable on the VM as it is loaded
   today; a repeat should replace it with the base record 4.2 bucket flags, written before the run.
4. A repeat of option C needs the P3 fix of item 1 and item 5: the preparation above took 23 min,
   and the rest of section 4 is unchanged.
5. **rpg-factory testlab or Orca, retained abandoned dispatches (attempt 2).** P3 must not stay
   blocked by abandoned workers whose terminals no longer exist: either P3 treats an abandoned
   worker as exited when its `agentTerminalHandle` is absent from the live terminal inventory
   (with tests), or Orca gets a purge for retained rows. The guard is right to fail closed today;
   it is not loosened without review. The run lead files it in rpg-factory.

### 9.5 Budget used

0 USD. No instance. Workstation and VM held 18:07Z-18:33Z (attempt 1, 26 min) and
18:38Z-18:59Z (attempt 2, 21 min).

### 9.6 Attempt 2 (testlab `4844d012`)

The run lead supplied the P3 fix of item 1, rpg-factory `4844d012` on
`fix/testlab/p3-worker-list-full` (PR #175, pushed, not merged; it adds `--full` to the
`worker-list` call), and asked for a retry with a hard stop at 21:45Z (S09 skipped if it could not
end by 21:30Z). The testlab ran from that checkout; `testlab/lab/hostguard.py` line 1228 carries
`--full`. Before the retry this lead stopped its own verify worker (`ctx_e6e5fd8440cf`), which
would have been an active agent under P3. Evidence: `attempt2/` in the results directory.

| Step | Time (UTC) | Result |
|---|---|---|
| 0a deploy hold | 18:38:13Z | Re-set (`expires=2026-12-20T22:15:00Z`), read back; no hold was present; no CD run in progress; 0 runner workers; 1-min load 1.86 (the 0a load condition was again not met; same deviation as 9.2) |
| 0b clone | 18:38Z | Fresh clone, again `4cddd50b` |
| 0c UDP rule | 18:39Z | `sgr-05d605c97a988a24c`, description `temp-g3-owner-ws` |
| 0d `T stack up --build-server` | 18:38Z-18:39:27Z | Exit 0, health ok; revision label `4cddd50b` |
| 1 preflight (window `"18:30Z 195min"`, the run lead's hard stop) | 18:50:07Z | **FAILED P3.** P1, P2 (AnyDesk 0.0 %), P4, P5 (2.36 %), P6 (up 851 s), P7 PASS. The inventory now reads all runs (2 011 agent rows). Blocking rows: one ACTIVE `ready/dispatched` worker of `run_07a8fbbc6e78`, one ACTIVE `stop_unknown/dispatched` worker of `run_50e2259307e5`, nine ACTIVE-UNVERIFIED `abandoned/failed/retained` workers of other runs, all with liveness `unverifiable`. None belongs to this task; the lead did not touch them and asked the run lead |
| (run lead) | about 18:58Z | The run lead stopped `ctx_6ab23fb5c218` and settled the other ten as abandoned, releasing them where Orca allowed it |
| 1 preflight, repeat | 18:55:01Z | **FAILED P3.** P1, P2, P4, P5 (2.94 %), P6 (up 1145 s), P7 PASS. 2 001 rows SETTLED; the allowed task-lead worktree ACTIVE and allowed; **10 rows ACTIVE-UNVERIFIED**, each `abandoned/failed/retained` with liveness `unverifiable` ("missing, malformed, or unsafe liveness verdict; fail closed"): `ctx_6c999116c8f9`, `ctx_ca5ee1046662`, `ctx_7aa327ee88e4`, `ctx_fee2d4c85e9b`, `ctx_b29b7d7cfc81`, `ctx_ebd4f46f1456`, `ctx_44d0d53da531`, `ctx_4bb9d8f87b6f`, `ctx_86de82929911`, `ctx_2ec02566aaf4`. Orca keeps them retained (`user_takeover`, identity unproven); their terminals are gone, but Orca cannot prove it |
| 2-5b | | Not run. The run lead ordered the stop and teardown (no loop on P3) |
| 6 teardown | 18:59:28Z-18:59:42Z | `T stack down` exit 0, 0 `rpgs-*` containers; rule `sgr-05d605c97a988a24c` revoked (0 `temp-g3-owner-ws` rules left); samplers stopped; VM clone removed; hold cleared, both paths absent |

Readings while held (attribution context only): workstation total CPU mean 3.6 %, max 18.5 %
(241 samples); LAN-gateway ping 1 202 replies, max 109 ms, 0 timeouts; VM 24 rows, 1-min load
1.12-2.37, steal 0.01 %, foreign containers 7.87-38.14 % of one vCPU summed, 0 runner workers.
`paths.ad_trace` was not null in both preflights.

The preflight JSON files in `attempt2/preflight/` keep every non-SETTLED P3 row and omit the
SETTLED ones (the count is in `settled_rows_omitted`); the full files were about 3 MB each.
