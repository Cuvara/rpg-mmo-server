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

### 9.7 Attempt 3 (2026-12-21, testlab rpg-factory main f96b28fe)

Written 2026-12-21 after the attempt. Sections 1-8 and 9.1-9.6 are not edited; 9.1 still states the
attempt 1 and attempt 2 verdicts, and this section states the attempt 3 verdict. Raw evidence:
[`loadtest/results/2026-12-21-g3-owc3-89d83ad/`](../../loadtest/results/2026-12-21-g3-owc3-89d83ad/README.md),
called `R` below; `<run>` is a run directory under `R/runs/`. The pre-run statements (revisions,
the replaced step 0a load condition, the temporary TCP 22 rule, the deploy hold expiry) were
committed before step 1 in
[`docs/plans/g3-ws-soak/run-notes.md`](../../../docs/plans/g3-ws-soak/run-notes.md). All times are
UTC, 2026-12-21. A number without a run id comes from the sampler files named next to it.

#### 9.7.1 Verdict

**BLOCKED at step 3: S04 failed its `combat` check in 2 of 3 runs, and the pre-registered order
stops there (section 4: S01 and S04 must PASS before S09 starts).** Step 4 (the one-hour S09) and
step 5b did not run, so **no S09 run id exists** and nothing in this attempt is a one-hour reading.

| Gate | Result | Run id |
|---|---|---|
| Preflight P1-P7 (P3 measured) | **PASS**, all seven rows | `R/preflight/preflight.json` (08:15:20Z) |
| S01 untraced | **PASS** (13 pass, 0 fail, 0 inconclusive, 2 info) | `20261221T081852Z-S01-kmom` |
| S01 traced (`--snapshot-trace`) | **INCONCLUSIVE** (exit 2; 12 pass, 1 inconclusive `provenance`, 2 info). Harness defect, not a server result (9.7.5) | `20261221T082108Z-S01-b98m` |
| S04, run 1 of 3 | **PASS** (14 pass, 2 info) | `20261221T082457Z-S04-agxo` |
| S04, run 2 of 3 | **FAIL** (13 pass, 1 fail `combat`, 2 info) | `20261221T082714Z-S04-xivm` |
| S04, run 3 of 3 | **FAIL** (13 pass, 1 fail `combat`, 2 info) | `20261221T082929Z-S04-11st` |
| S09 v5, one hour | **NOT RUN** (BLOCKED by the S04 stop rule) | none |

This is the first attempt of option C that passed P1-P7 on the owner workstation. #473 is neither
closed nor reproduced by this record. G3 stays open. The run lead chose, before teardown, not to
amend the stop rule after the fact (run notes, "decision"); no threshold, guard or check was edited,
skipped or relaxed.

#### 9.7.2 What ran

Revisions: server `rpg-mmo-server` develop `89d83ad610f83470e29163d1b69cee5ea25cae9c` (fresh clone on
the VM; scratch stack, `REDIS_PORT 7399`), game server image `sha256:a498404c5129...` with revision
label `89d83ad6` (`R/vm/stack-containers.txt`); testlab rpg-factory `main` at
`f96b28fec4a71f3350d816c6d970fabba8072ae3` from its git checkout, `repos.factory.dirty` false in all
five `<run>/run.json` (change e: `provenance.factory.sha` resolves, `provenance` PASS in `kmom`,
`agxo`, `xivm`, `11st`); player CUVARA_TESTLAB Windows build of client
`f3cf87fc330933625cb127ed2461e3b2417186ef`, `client_dirty: true`, NDC.TestLab.dll `f834274c8e0837aa`
(as section 4 states). `repos.server.dirty` is `true` in all five `<run>/run.json`; the cause was not
inspected and the VM clone is gone (9.7.9). `server_repo` in `R/logs/testlab.config.json` names a local
shallow clone of develop at the same `89d83ad6`, as in 9.2. `--expect-player-sha` and
`--expect-server-sha` belong to S09 and were not used (`soak_inputs.expect_*` null in `kmom`).

| Step (section 4) | Time (UTC) | Result |
|---|---|---|
| prep: TCP 22 rule | 08:02:55Z | `temp-g3-owner-ws-ssh` added (deviation 1, 9.7.9); `R/hold/ssh-rule-add.txt` |
| 0a deploy hold | 08:03:33Z | Set, `expires=2026-12-21T13:30:00Z`, read back; no earlier hold, legacy path absent; 0 runner workers; last `cd.yml` runs 05:19:08Z and 04:30:06Z `completed`; 1-min load 0.94 (`R/hold/hold-set.txt`) |
| 0b clone, VM sampler | 08:03Z | Clone `89d83ad6`; first VM sampler row 08:03:57Z (`R/vm/vm-foreign-load.csv`) |
| 0c UDP 9300 rule | 08:03:51Z | `temp-g3-owner-ws` added (`R/hold/udp-rule-add.txt`) |
| 0d `T stack up --build-server` | 08:04:01Z-08:04:41Z | Exit 0 (`stack.sh --scratch up` 18.2 s), health ok, `stamped_revision` `89d83ad6` (`R/logs/stack-up.log`). Workstation samplers started 08:04:54Z-08:05Z |
| GO | 08:08Z | Window `08:09Z 150min`. The run lead stopped AnyDesk by PID with the owner's authorisation at about 08:07Z (deviation 3); other agents idle |
| 1 preflight | 08:15:20Z, 24 samples over 120 s | **P1-P7 PASS**, exit 0 (`R/logs/preflight.log`, `R/preflight/preflight.json`); rows in 9.7.3 |
| 2a `T run S01 --keep-stack` | 08:18:52Z-08:20:51Z | `kmom` **PASS**, exit 0 (`R/logs/s01-a.log`) |
| 2b `T run S01 --snapshot-trace --keep-stack` | 08:21:08Z-08:23:04Z | `b98m` **INCONCLUSIVE**, exit 2 (`R/logs/s01-b.log`) |
| 3 `T run S04 --keep-stack` x3 | 08:24:57Z-08:31:44Z | `agxo` PASS 08:24:57Z-08:27:13Z; `xivm` FAIL 08:27:14Z-08:29:28Z; `11st` FAIL 08:29:29Z-08:31:44Z (`R/logs/s04-1.log` to `s04-3.log`, exit 0, 1, 1). Section 4 stop rule: the order stops |
| 4, 5b | | Not run |
| 6 teardown | 08:32:37Z-08:33:24Z | VM sampler stopped 08:32:37Z and its files copied; `T stack down` 08:32:48Z-08:32:55Z exit 0 (`R/logs/stack-down.log`), 0 `rpgs-*` containers (run notes); VM clone and sampler files removed; hold cleared 08:33:05Z, both paths absent (`R/hold/hold-clear.txt`); UDP rule revoked 08:33:18Z, 0 `temp-g3-owner-ws` left (`R/hold/udp-rule-revoke.txt`); TCP 22 rule revoked 08:33:21Z, 0 `temp-g3-owner-ws-ssh` left (`R/hold/ssh-rule-revoke.txt`); workstation samplers stopped 08:33:24Z |

Scenario starts (`<run>/run.json` `start_wall_utc`): `kmom` 08:20:09Z, `b98m` 08:22:18Z, `agxo` 08:26:07Z,
`xivm` 08:28:23Z, `11st` 08:30:38Z. All three clients were in world after 15.5 s (`kmom`), 7.0 s
(`b98m`), 6.0 s (`agxo`), 6.5 s (`xivm`) and 6.5 s (`11st`) (`all_in_world` timeline event).

#### 9.7.3 Preflight rows (08:15:20Z, `R/preflight/preflight.json`)

| Check | Result | Measured |
|---|---|---|
| P1 no backend session | PASS | 0 residents, 0 backends |
| P2 AnyDesk residents idle | PASS | mean 0.0 %, max 0.0 % of host over 24 samples; `anydesk_pids` empty (limits: mean < 0.5 %, max < 1.0 %) |
| P3 no ACTIVE agent | **PASS, measured** (not NOT_APPLICABLE) | One ACTIVE row: this task-lead worktree, `allowed: true` through `--allow-agent` (working agent, live terminal). 2 067 rows SETTLED (the SETTLED counts in the row sum to 2 067 and equal `settled_rows_omitted`), of which 18 retained-unverifiable rows settled by the terminal inventory (11 terminals, `complete: true`, `checked_at` 08:18:34Z). No ACTIVE-UNVERIFIED row, so neither the 9.1 defect nor the 9.6 stale-dispatch block recurred at `f96b28fe` |
| P4 build tools and Defender | PASS | build tools mean 0.0 %, `MsMpEng` mean 0.0 % |
| P5 host CPU | PASS | mean 12.82 %, `shared_host` false (limit mean <= 50.0 %, shared-host flag above 30.0 %) |
| P6 stack warm (external) | PASS | `rpgs-gameserver` up 852 s, `rpgs-gateway` up 853 s, 0 restarts (limit >= 600 s) |
| P7 window announced | PASS | `08:09Z 150min` |

**G5 guard (change c).** `paths.ad_trace` is not null in `R/preflight/preflight.json` and in
`host/guard-summary.json` of all five runs (the AnyDesk `ad.trace` path, user profile scrubbed to
`<user home>`); `no_anydesk` is null and `errors` is empty in all five. **No G5 event fired**: `host_guard`
`fired` is `[]` in `kmom`, `b98m`, `agxo`, `xivm` and `11st`, and `anydesk_outgoing_sessions` reads
`sessions: []`, `active_s_in_window: 0.0` in each. The 168 events in each `host/anydesk-events.ndjson`
are the trace history read through the file, 2026-12-17T03:49:59Z to 2026-12-21T08:07:19.936Z; the
last two are `capture_stopped` when AnyDesk was stopped (deviation 3), 11 minutes before the first
run. The failure mode of option A (G5 firing on every poll for lack of a trace file) did not occur,
and no AnyDesk log was created, copied or touched.

#### 9.7.4 S01 and S04 readings

Source: `<run>/results.json` assertions `snapshots`, `tick`, `kcp`, `host_quiet`, `host_guard`;
`<run>/server/metrics-end.txt` (`gameserver_kcp_srtt_avg_ms`, `gameserver_kcp_srtt_max_ms`, the latest
1 Hz sample at the end of the run); `<run>/report.md` client table. Gap values are the three clients
0 / 1 / 2.

| Run id | Verdict | Max snapshot gap, ms | p99 gap, ms | Rate | Min tick Hz | srtt_ms at end, avg / max | KCP dropped / closed / rejected | `host_stalls` | Host CPU in guard window, mean / max % |
|---|---|---|---|---|---|---|---|---|---|
| `20261221T081852Z-S01-kmom` | PASS | 102.0 / 102.5 / 102.8 | 71.1 / 70.8 / 70.7 | 15.0 Hz x3 | 59.98 | 136.3 / 137 | 0 / 0 / 0 | 0 | 30.74 / 60.98 |
| `20261221T082108Z-S01-b98m` | INCONCLUSIVE | 74.3 / 71.4 / 77.0 | 69.9 / 70.0 / 70.1 | 15.0 Hz x3 | 59.98 | 135.3 / 137 | 0 / 0 / 0 | 0 | 30.52 / 58.41 |
| `20261221T082457Z-S04-agxo` | PASS | 86.3 / 85.6 / 83.5 | 78.0 / 79.6 / 76.6 | 15.0 Hz x3 | 59.97 | 168.3 / 235 | 0 / 0 / 0 | 0 | 38.02 / 61.85 |
| `20261221T082714Z-S04-xivm` | FAIL | 83.0 / 80.5 / 81.3 | 70.6 / 70.3 / 70.2 | 15.0 Hz x3 | 59.97 | 136.0 / 137 | 0 / 0 / 0 | 0 | 36.83 / 59.03 |
| `20261221T082929Z-S04-11st` | FAIL | 74.6 / 74.6 / 74.3 | 71.0 / 70.3 / 71.9 | 15.0 Hz x3 | 59.98 | 134.7 / 136 | 0 / 0 / 0 | 0 | 36.76 / 59.40 |

All five runs: `tick_p99_ms_bucket_upper` 0.5 (budget 16.67 ms), `snapshot_order` 0 backward and 0
duplicates, `completed` 3 of 3, `logs_clean` 0, `single_process_freezes_1s` 0, `host_guard` `fired`
`[]`. Client frame time (`<run>/report.md`, p50 / p95 / p99): 1.9-2.5 / 2.7-3.4 / 3.5-4.4 ms across
the 15 client rows. The srtt reading in `agxo` is
one connection above the others: end-of-run max 235 ms against 136-137 ms elsewhere. That run's
snapshot max gap is 86.3 ms and it PASSED; one sample cannot say whether the step is the path or
the connection, and this record does not guess.

#### 9.7.5 The two failures and the INCONCLUSIVE

**S04 `combat` (`xivm`, `11st`).** Threshold `min_damaged` 3 (base record 6.1), sampling
"server 5 Hz" (`<run>/results.json` assertion `combat`):

| Run id | Casts | `enemies_damaged` | `enemies_damaged_then_gone` | `status_attack_kills_delta` | Verdict | Final `/status` sample: attacks received / accepted / rejected / unresolved |
|---|---|---|---|---|---|---|
| `20261221T082457Z-S04-agxo` | 143 | 3 | 2 | 5 | PASS (exactly at the threshold) | 701 / 693 / 8 / 0 |
| `20261221T082714Z-S04-xivm` | 143 | 1 | 1 | 5 | **FAIL** | 705 / 699 / 6 / 0 |
| `20261221T082929Z-S04-11st` | 143 | 2 | 1 | 6 | **FAIL** | 704 / 696 / 8 / 0 |

The last column is `<run>/server/status.ndjson`, last of 43 samples; its counters cover the stack
since the run's stack start, not only the 40 s scenario, and `attack_rate_violations` is 0 in all
three. Every other assertion of both failed runs passed, no host-guard event fired and
`host_stalls` is 0. `<run>/failure-summary.json` (derived only, it never changes a verdict) names
`suspected_layer: server`, `layer_rule: L4` (the default layer of the check), `confidence: low`,
`guard_events_within_10s: []`, `in_host_stall_window: false`, `earliest_event: null`.

The run lead's reading, **not proven**: the server killed 5 or 6 enemies in each run (the
`status_attack_kills_delta` column), so casts reach and damage enemies; the check counts enemies it
sees damaged in `/debug/entities`, sampled at 5 Hz, and an enemy killed between two samples is never
seen damaged, so on this path the check may under-count. The evidence does not separate that from a
server-side effect, and this record does not re-grade either run: both stay FAIL. Filed as rpg-factory
#177.

**S01 traced (`b98m`).** `provenance` INCONCLUSIVE, problem "evidence file server/snapshot-trace.csv
is not in the manifest (omitted, or never written)" (`<run>/results.json`); `R/logs/s01-b.log` shows
`snapshot trace: ... 'copied': False ... Could not find the file /tmp/testlab-snapshot-trace.csv in
container rpgs-gameserver`. The harness fetches the trace with `docker cp`, which cannot read the
game server's tmpfs `/tmp`; the files existed (911 lines in the main CSV, read by the run lead with
`docker exec cat`; not in the committed evidence). Every assertion other than `provenance` passed.
Filed as rpg-factory #178. A traced S09 on this stack ends INCONCLUSIVE for the same reason.

#### 9.7.6 S09 judged against the pre-registered values

S09 did not run, so **every S09 row has no reading** and none is judged PASS or FAIL. The right
column quotes what the S01 and S04 runs measured in 15-90 s windows as context only. It is not an S09
reading, it is not graded, and it does not stand in for the first and last 15 min.

| Row | Pre-registered value (source) | S09 reading | Short-run context (not graded) |
|---|---|---|---|
| Snapshot max gap per client | about 200 ms, at or below 196.6 ms expected; above 250 ms fails `snapshots` (2.1) | none | 15 client values in the five runs: 71.4 ms (`b98m`, client 1) to 102.8 ms (`kmom`, client 2) |
| Gaps over 250 ms, any class | 0 (base 6.3) | none; `analyze --delivery` not run (step 5b) | no gap above 102.8 ms in the five runs |
| Snapshot rate | 15.0 Hz (base 6.3) | none | 15.0 Hz on all 15 client rows |
| `srtt_ms` level | about 140 ms; last 15 min within +10 ms of the first 15 min (2.1) | none | one end-of-run sample per run: avg 134.7-136.3 ms in four runs, 168.3 ms (max 235 ms) in `agxo` |
| Server tick | >= 59.9 Hz (base 6.3) | none | min 59.97-59.98 Hz in all five |
| KCP drops and closes | 0 (base 6.3) | none | 0 dropped, 0 closed, 0 rejected in all five |
| Server memory growth | below 2.0 MiB/min (base 6.3) | none | no reading: the `memory` assertion is S09 only |
| Client frame time | p95 well below 33.4 ms, not graded (2.1) | none | p95 2.7-3.4 ms in the five runs |
| `host_stalls`, client-host-bound rule | 250 ms frame in 2 or more processes is a host stall; rule not expected to trigger (2.1, base 5.4) | none | `host_stalls` 0 in all five; workstation total CPU max 64.7 % (5 s sampler), below the 90 % of base record 6.4 |
| Preflight, S01, S04 | PASS (base 6.3) | n/a | preflight PASS; S01 PASS (`kmom`), traced S01 INCONCLUSIVE (`b98m`); **S04 PASS in 1 of 3 (`agxo`), FAIL in 2 of 3**: not met |
| Pass rule D4 (base 6.2) | harness PASS, no unexplained gap above 250 ms, no host-guard event during the hour | **no hour exists** | n/a |

#### 9.7.7 #473 delivery-trace attribution (base record 6.4 plus 2.2)

No attribution was run, because there is nothing to attribute: no run of this attempt shows a
snapshot gap above 102.8 ms, the delivery trace was not collected (9.7.5, `b98m`) and step 5b did not
run. The rows of base record 6.4 are not applied.

Section 2.2 signal, LAN-gateway ping (`R/host/lan-ping.txt`, 08:04:55Z-08:33:21Z): 1 693 replies, max
38 ms, 0 timeouts; 1 367 replies at 1 ms and 17 replies at 10 ms or more. Maximum inside each run's
guard window (`window_utc`): `kmom` 9 ms, `b98m` 27 ms (08:22:17Z, 1.5 s before the scenario start),
`agxo` 31 ms (08:27:03Z, after the 40 s scenario ended at 08:26:47Z), `xivm` 4 ms, `11st` 8 ms. No
snapshot gap in any of those runs exceeds 102.8 ms, so none of these spikes has a gap to explain.
Seven of the 16 intervals between consecutive replies of 10 ms or more are 21.1-22.2 s
(for example 08:13:08.006Z, 08:13:29.152Z, 08:13:50.279Z). This is an observation about the local
network, not a tested cause.

VM, in the 60 s buckets (`R/vm/vm-foreign-load.csv`, 33 rows 08:03:57Z-08:31:53Z, about one per 52 s;
`steal_pct` is empty, so steal is computed from `d_steal` over the sum of the `d_*` columns): 1-min
load 0.98-2.50, steal max 0.019 %, foreign containers 7.15-38.15 % of one vCPU summed, 0 runner
workers. Against the base record 4.2 flags that this attempt used in place of the step 0a condition
(steal >= 2 %, foreign >= 50 %, 1-min load >= 2.0): no row reaches steal or foreign. One row reaches
load, 2.50 at 08:24:02Z (foreign 10.81 %), before `agxo` started at 08:24:57Z and outside every
guard window. The rows inside the five guard windows read load 1.33-1.95 and foreign 7.37-38.15 %.

#### 9.7.8 Which readings count, and the net effect

- **INVALID: none.** `counts.INVALID` is 0 and `qualifications` is empty in all five `results.json`.
  No run is excluded as INVALID, so the INVALID-is-not-FAIL rule (base record 6.2) removes no reading.
- **The two S04 FAILs count as FAIL.** `host_guard` `fired` is `[]`, `guard_events_within_10s` is `[]`
  and `in_host_stall_window` is false for `xivm` and `11st`, so no guard event can turn them into
  INVALID.
- **`b98m` counts as neither PASS nor FAIL.** It is INCONCLUSIVE on a harness defect; the S01 reading
  used is the untraced `kmom` PASS.
- **No S09 reading exists.** The five runs last 15 s (S01) and 40 s (S04). They cannot meet the one
  hour of base record 6.2, and they cannot supply the srtt last-15-min comparison of base record 6.4.
  They show no snapshot gap above 250 ms, but a not-reproduced reading needs a valid S09 PASS with
  that comparison, which does not exist.
- **Net effect: zero.** #473 stays open and is neither reproduced nor shown not to reproduce; G3
  stays open; no pre-registered value, threshold or guard changed. The G3 and #473 write-back
  (`READINESS-GATES.md`, the issue) is the task lead's step and quotes this section.

#### 9.7.9 Deviations

1. **Temporary TCP 22 rule (against section 2f).** The owner's public IPv4 had changed since the last
   SSH rule, so SSH to the VM timed out. The run lead authorised a temporary inbound TCP 22 rule for
   the owner /32, description `temp-g3-owner-ws-ssh`, added 08:02:55Z and revoked 08:33:21Z with 0
   left (`R/hold/ssh-rule-add.txt`, `ssh-rule-revoke.txt`). No address is written anywhere. The UDP
   9300 rule of section 2f was added 08:03:51Z and revoked 08:33:18Z (`udp-rule-add.txt`,
   `udp-rule-revoke.txt`); no other rule was touched.
2. **Step 0a load condition replaced** (as 9.4 item 3 proposed, written before step 1 in the run
   notes): the 1-min load is read and reported (0.94 at 08:03:33Z), it did not hold the start, and VM
   load is judged with the base record 4.2 flags (9.7.7).
3. **AnyDesk was running until about 08:07Z.** Section 5 asks the owner to keep it stopped. The run
   lead stopped it by PID with the owner's authorisation at about 08:07Z, before the GO at 08:08Z;
   `ad.trace` was not touched. The trace's last events are `capture_stopped` at 08:07:19.935Z and 08:07:19.936Z
   (`R/runs/20261221T081852Z-S01-kmom/host/anydesk-events.ndjson`), before preflight sampling began at
   08:15:20Z. P2 read 0.0 % over the 24 samples.
4. **Step 0a, other conditions held:** no earlier hold, 0 runner workers, no CD run in progress
   (`R/hold/hold-set.txt`).
5. **Evidence copy.** Files above 500 KB were gzipped after scrubbing (so the run manifests' hashes no
   longer match those files); player screenshots (`shots/*.png`, 22 MB) and each run's AnyDesk
   `ad-trace-excerpt.txt` are not committed; P3 keeps only non-SETTLED rows. Listed in `R/README.md`.
6. **Dirty trees.** Client `client_dirty: true` (as section 4); server `repos.server.dirty: true` in
   all five `<run>/run.json`, cause not inspected (the VM clone was removed at teardown).
7. **No guard, check or pass rule** was edited, skipped or relaxed (run notes, pre-run statement 5).

#### 9.7.10 Cleanup and budget

Hold released (08:33:05Z, both paths absent), UDP 9300 rule revoked (08:33:18Z, 0 left), temporary TCP
22 rule revoked (08:33:21Z, 0 left), scratch stack torn down (`stack down` exit 0, 0 `rpgs-*`
containers per the run notes), VM clone and sampler files removed, samplers stopped (VM 08:32:37Z,
workstation 08:33:24Z). Evidence for each step is in `R/hold/` and `R/logs/`. **Budget: 0 USD.**
Workstation and VM held 08:02:55Z-08:33:24Z (30 min 29 s, against the 150 min window).

Readings while held (attribution context only): workstation total CPU mean 20.4 %, max 64.7 % (338
samples 08:04:54Z-08:33:18Z, `R/host/cpu.csv`, includes the player runs); LAN-gateway ping 1 693
replies, max 38 ms, 0 timeouts; VM 33 rows, 1-min load 0.98-2.50, steal max 0.019 %, foreign
containers 7.15-38.15 % of one vCPU summed, 0 runner workers.

#### 9.7.11 Follow-ups

1. **rpg-factory #177, `combat` check sampling.** The check samples `/debug/entities` at 5 Hz and may
   under-count enemies that die between samples (the reading in 9.7.5, not proven). A repeat of S04
   needs a decision on the check before the run, written down before the run; the stop rule is not
   amended after the fact.
2. **rpg-factory #178, trace fetch from tmpfs.** `docker cp` cannot read the game server's tmpfs
   `/tmp`, so every traced run on this stack is INCONCLUSIVE on `provenance`. Step 4 as registered
   carries `--snapshot-trace`; it cannot end PASS until this is fixed.
3. **rpg-factory #179, 16 MiB trace store.** From the task lead's reading of the trace on `b98m`
   (run notes, finding 2; not in the committed evidence, the file died with the container): 94 711 + 86 937 + 5 909 bytes
   for the three clients over world ticks 1993-3269, which is 1 276 ticks, 21.3 s at 60 Hz, so about
   4.45 + 4.09 + 0.28 = 8.8 KB/s. One hour is about 32 MB against a 16 MiB tmpfs, which fills after
   about 32 minutes; `CsvTraceWriter` then drops rows and the server keeps running. A one-hour traced
   S09 on this stack would lose its second half.
4. **A repeat of option C** needs #177 (or a pre-registered amendment of the combat check), #178 and
   #179 resolved, or an amendment of step 4 written before the run. The run lead had chosen to run
   S09 without `--snapshot-trace` under a pre-S09 amendment; it was never written, because S04 stopped
   the order first, so it is not part of this record. P3 is no longer an obstacle at `f96b28fe`
   (9.4 items 1 and 5).
5. **VM-side:** the 1-min load on the VM stayed 0.98-2.50 with no runner worker, so the step 0a
   condition (below 1.5 for 5 min) stays unreachable on this VM; the 4.2 bucket flags are the
   attribution rule for a repeat.

### 9.8 Attempt 4 (2026-12-21, testlab rpg-factory main 4f42c023)

#### 9.8.0 Pre-registration (written and committed before the first preflight)

Written 2026-12-21 at about 17:55Z, before any data of attempt 4 exists. Sections 1-8 and 9.1-9.7
are not edited. Results follow in 9.8.1 onward after the run. Pass rules (base record 6.2), expected
values (base record 6.3 and section 2.1), the attribution table (base record 6.4 plus section 2.2)
and the preflight rows P1-P7 (section 3) are **not changed**. Plan `s6-h6-g3-owner-ws-soak-a4`,
task `g3-ws-soak`, Orca Run `run_d6db976087a1`.

**Revisions.** Server `rpg-mmo-server` develop `5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc` (fresh clone
on the VM in its own directory; scratch stack, `REDIS_PORT 7399`); the local `server_repo` for
`--expect-server-sha` is a shallow clone of develop at the same commit. Testlab: rpg-factory `main`
at `4f42c023` (PR #180, which closes rpg-factory #177, #178 and #179), run from its git checkout.
Player: CUVARA_TESTLAB Windows build of client `f3cf87fc` (`client_dirty: true`, as section 4
states).

**What changed in the harness since attempt 3, and how this attempt uses it.**

1. **S04 `combat` (rpg-factory #177).** S04 is version 4. The check `combat_effect` now grades the
   enemies killed by the scripted casters: delta of `/metrics`
   `gameserver_events_published_total{type="entity_killed"}` minus delta of `/status`
   `attack_kills`, over `/status` rows that bracket the metrics scrapes. `min_damaged` stays 3. The
   `/debug/entities` reading stays INFO. Expected value: well above 3; the same counters in attempt 3
   gave `entity_killed` deltas of 81, 78 and 81 against `attack_kills` deltas of 5, 5 and 6
   (`agxo`, `xivm`, `11st`, rpg-factory PR #180 changelog), so about 73-76 per run.
2. **Trace fetch (rpg-factory #178).** The harness reads the three trace files with `docker exec <ID>
   cat` (tmpfs) or from the bind directory on the stack host, not `docker cp`. The traced S01 of step
   2 is expected to PASS `provenance`.
3. **Trace store (rpg-factory #179).** A traced run whose estimate exceeds the 8 MiB tmpfs budget
   gets a bind-mounted trace directory on the stack host, and provenance records `rows_dropped` per
   writer. The one-hour traced S09 is estimated at about 65 MB, so it uses the bind store; the VM
   had 13 GB free at 17:50Z (the harness requires twice the estimate). Any dropped or missing trace
   row makes the run INCONCLUSIVE on `provenance`.

**Changes to the run order of section 4, fixed now.**

1. **Step 0a load condition** is replaced as in attempt 3 (9.7.9 item 2): the 1-min load is read and
   reported but does not hold the start; VM load is judged with the base record 4.2 bucket flags.
2. **Stop rule, extended.** S01 untraced, S01 traced and each of the three S04 runs must PASS before
   S09 starts. A FAIL, INVALID **or INCONCLUSIVE** in any of them stops the order (attempt 3
   continued past an INCONCLUSIVE traced S01; this attempt does not, because the traced S01 is the
   check that the trace path of step 4 works). No check is amended after the fact.
3. **Wait for P6 before S09.** Every S01 and S04 run starts the game server fresh (`fresh_server`
   true in each scenario), so right after the third S04 the game server has been up for about two
   minutes, and the S09 clean-host preflight (P6: game server and gateway up at least 600 s) would
   fail. After S04 the task lead waits until the scratch game server's container `StartedAt` is at
   least 610 s old (read with `docker inspect` on the VM) and then starts step 4. P6 is not edited
   or skipped; this is waiting for it.
4. **Step 5b.** The harness fetches the three trace files itself at the end of S09 into
   `<run>/server/` (item 2 above); step 5b is then `T analyze <S09 run dir> --delivery` only. The
   manual `docker cp` of section 4 step 5b is not used.
5. **Window and timing.** Window `17:45Z 150min` (the run lead's GO at 17:45Z, owner pre-authorised,
   PC untouched; P7 reads this string). S09 must start by 19:00Z so that the hour, step 5b and
   teardown fit in the window; if it cannot, the order stops BLOCKED with the reason and no S09
   runs. The deploy hold uses `expires=2026-12-21T20:45:00Z` (window end plus 30 min) and is
   rewritten if the run slips (base record 4.1 step 3).
6. **Temporary TCP 22 rule (deviation from section 2f, as in attempt 3).** The run lead added a
   temporary inbound TCP 22 rule for the owner /32 (description `temp-g3a4-owner-ws-ssh`) before
   this attempt; the run lead revokes it after the task lead's teardown report. The UDP 9300 rule of
   section 2f (`temp-g3-owner-ws`) is added and revoked by the task lead. No address is written
   anywhere.
7. **AnyDesk** was not running at 17:43Z (run lead's check); `ad.trace` is not touched.
8. **Agents (P3).** `--allow-agent` names only this task worktree
   (`test-measure-g3-owner-ws-soak-a4-g3-ws-soak`). The run lead is idle. Sub-sessions that write the
   results are dispatched only after step 6 (teardown), so none is `working` during the timed steps.

**Judgement of S09, fixed now.** The rows of 9.7.6 apply unchanged (section 2.1 and base record
6.2/6.3). A one-hour S09 with every assertion PASS and `provenance` INCONCLUSIVE only because of the
trace (dropped or missing rows) is reported INCONCLUSIVE, not PASS; its other readings are quoted as
context. A gap above 250 ms is attributed with base record 6.4 plus section 2.2 before anything is
written about the server.

#### 9.8.1 Verdict

Written 2026-12-22 after the attempt. Sections 1-8, 9.1-9.7 and 9.8.0 are not edited. Raw evidence:
[`loadtest/results/2026-12-21-g3-owc4-5a4eea2/`](../../loadtest/results/2026-12-21-g3-owc4-5a4eea2/README.md),
called `R` below. The step log of the task lead is
[`docs/plans/g3-ws-soak/run-notes-a4.md`](../../../docs/plans/g3-ws-soak/run-notes-a4.md). All times are
UTC, 2026-12-21. A number without a run id comes from the sampler or preflight file named next to it.

**BLOCKED at step 1 (preflight): P6 FAILED, P1-P5 and P7 PASSED.** The P6 failure is a defect of the
harness, not a reading of the stack (9.8.3). Section 3 and 9.8.0 say that a P6 FAIL stops the run and
that no guard is worked around, so the order stopped before any scenario started. **No S01, S04 or S09
run exists and no run id exists** for them: nothing in this attempt is a scenario reading, and nothing is a
one-hour reading.

| Gate | Result | Run id and evidence |
|---|---|---|
| Preflight P1 no backend session | **PASS** | none (preflight has no run id); `R/preflight/preflight.json`, checked 17:59:59Z |
| Preflight P2 AnyDesk idle | **PASS** | same file |
| Preflight P3 no ACTIVE agent | **PASS, measured** (not NOT_APPLICABLE) | same file |
| Preflight P4 build tools and Defender | **PASS** | same file |
| Preflight P5 host CPU | **PASS** | same file |
| Preflight P6 stack warm (external) | **FAIL** (harness defect, rpg-factory #181) | same file; `R/logs/preflight.log`; `R/vm/p6-diagnosis.txt` |
| Preflight P7 window announced | **PASS** | same file |
| S01 untraced | **NOT RUN** (stop rule) | none |
| S01 traced (`--snapshot-trace`) | **NOT RUN** (stop rule) | none |
| S04, runs 1 to 3 | **NOT RUN** (stop rule) | none |
| S09 v5, one hour | **NOT RUN** (BLOCKED at step 1) | none |
| Step 5b `analyze --delivery` | **NOT RUN** (no S09 run) | none |

This is the fourth attempt of option C. Attempts 1 and 2 stopped at P3 (9.1, 9.6), attempt 3 (9.7)
passed P1-P7 and stopped at S04, and this attempt passed P1-P5 and P7 and stopped on P6. #473 is neither closed nor reproduced by this record. G3 stays open. No threshold,
guard, check or pass rule was edited, skipped or relaxed.

#### 9.8.2 What ran

Revisions: server `rpg-mmo-server` develop `5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc` (fresh clone on the
VM in its own directory; scratch stack, `REDIS_PORT 7399`), `stamped_revision` `5a4eea26...` and game
server image `sha256:ef7f9e79affa...` (`R/logs/stack-up.log`, `R/vm/stack-containers.txt`); testlab
rpg-factory `main` at `4f42c023` (PR #180) from its git checkout, with the P6 defect of 9.8.3 in it.
`server_repo` in `R/logs/testlab.config.json` names a local shallow clone of develop (the `server-ref`
directory). The CUVARA_TESTLAB player build named in 9.8.0 (client `f3cf87fc`) was never started: no player
process appears in `R/host/cpu.csv` (only `MsMpEng` and `python` rows), and no `run.json` exists, so no
`repos.*.dirty` flag was written for this attempt.

| Step (9.8.0, section 4) | Time (UTC) | Result |
|---|---|---|
| Pre-registration | 17:48:31Z (commit `89da6442`) | Section 9.8.0 committed before the hold and before any data (deviation 2) |
| prep: TCP 22 rule | before 17:45Z | `temp-g3a4-owner-ws-ssh` added by the run lead (deviation 1); no file in `R/` |
| 0a deploy hold | 17:48:41Z | Set and read back, `expires=2026-12-21T20:45:00Z`; no earlier hold, legacy path absent; 0 runner workers; last `cd.yml` runs 10:02:29Z and 09:23:56Z `completed`; 1-min load 1.45 (`R/hold/hold-set.txt`) |
| 0b clone, VM sampler | 17:49:02Z | Clone `5a4eea26`; first VM sampler row 17:49:02Z (a baseline row without an interval, 9.8.3) |
| 0c UDP 9300 rule | 17:49:09Z | `temp-g3-owner-ws` added (`R/hold/udp-rule-add.txt`) |
| 0d `T stack up --build-server` | 17:49:14Z-17:49:54Z | Exit 0, `stack.sh --scratch up` 15.9 s, health ok (`nakama` 200, gateway port open); six scratch containers up at 17:50:07Z (`R/logs/stack-up.log`, `R/vm/stack-containers.txt`). Game server `StartedAt` 17:49:36.27Z, gateway 17:49:34.73Z (`R/vm/p6-diagnosis.txt`). Workstation samplers started 17:50:07Z (LAN ping first reply 17:50:09Z) |
| GO | 17:45Z (run lead, owner pre-authorised) | Window `17:45Z 150min`; AnyDesk not running at 17:43Z (run lead's check; `ad.trace` not touched) |
| 1 preflight | 17:59:59Z-18:02:52Z, 24 samples over 120 s | `T preflight-soak --window-announced "17:45Z 150min" --allow-agent <this worktree> --out R/preflight/preflight.json`; **exit 2: P6 FAIL**, P1-P5 and P7 PASS (`R/logs/preflight.log`); rows in 9.8.3 |
| P6 diagnosis | 18:02Z-18:04:01Z | Read-only, on the VM (9.8.3). Decision at 18:04Z: BLOCKED at step 1 (section 3, 9.8.0) |
| 2, 3, 4, 5b | | Not run; no run id |
| 6 teardown | 18:04:48Z-18:05:25Z | `T stack down` 18:04:48Z-18:04:55Z exit 0 (`R/logs/stack-down.log`); hold cleared 18:05:08Z, both paths absent (`R/hold/hold-clear.txt`); UDP 9300 rule revoked 18:05:25Z, 0 `temp-g3-owner-ws` left (`R/hold/udp-rule-revoke.txt`); workstation samplers stopped by PID 18:05:25Z. Details in 9.8.9 |
| Filing | 18:07Z | rpg-factory #181 (P6 docker template), text in `R/logs/rpg-factory-issue-181.md` |

The preflight started 623 s after the game server container started (9.8.3), so the 600 s of P6 had
elapsed before its first sample.

#### 9.8.3 Preflight rows and the P6 diagnosis

Source: `R/preflight/preflight.json` (`schema rpg.testlab.hostguard.v1`, `ok` false, `failed` `["P6"]`,
`not_applicable` `[]`, `stack_mode` external, `checked_epoch` 17:59:59.65Z, 24 samples over 120 s) and
`R/logs/preflight.log`, exit 2.

| Check | Result | Measured |
|---|---|---|
| P1 no backend session | PASS | 0 residents, 0 backends |
| P2 AnyDesk residents idle | PASS | mean 0.0 %, max 0.0 % of host over 24 samples; `anydesk_pids` empty (limits: mean < 0.5 %, max < 1.0 %) |
| P3 no ACTIVE agent | **PASS, measured** (not NOT_APPLICABLE) | One ACTIVE row: this task-lead worktree (agent `claude`, state `working`, 1 live terminal), `allowed: true` through `--allow-agent`. 2 097 rows SETTLED: the SETTLED counts in the log row sum to 2 097 and equal `settled_rows_omitted` and `supervised_worker_count`; 18 retained-unverifiable rows settled by the terminal inventory (12 terminals, `complete: true`, `error` null, `checked_at` 18:02:46.828Z). `run_coverage` for this plan's Run `run_d6db976087a1` counts 0 rows. No ACTIVE-UNVERIFIED row, so neither the 9.1 defect nor the 9.6 stale-dispatch block recurred at `4f42c023` |
| P4 build tools and Defender | PASS | build tools mean 0.0 %, `MsMpEng` mean 0.0 % (limits <= 2.0 % and < 5.0 %) |
| P5 host CPU | PASS | mean 3.15 %, `shared_host` false (limit mean <= 50.0 %, shared-host flag above 30.0 %) |
| P6 stack warm (external) | **FAIL** | `remote scratch stack not up: rpgs-gameserver missing; rpgs-gateway missing`; measured `found: false`, `status`, `health`, `restart_count` and `uptime_s` null for both containers |
| P7 window announced | PASS | `17:45Z 150min` |

**P6 diagnosis** (`R/vm/p6-diagnosis.txt`, 18:04:01Z, read-only commands on the VM; nothing was changed).
Both scratch containers were running. `stack_uptime` in the testlab checkout at `4f42c023`
(`testlab/lab/runner.py`, as quoted in `R/logs/rpg-factory-issue-181.md`) runs `docker inspect --format
'{{.Id}}|{{.Name}}|{{.State.Status}}|{{.State.StartedAt}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}|{{.RestartCount}}'
<ids> 2>/dev/null; true`. On the VM's Docker server 29.10.1 (API 1.57; `dpkg` shows it installed 2026-12-08)
that command exits 1 for a container without a healthcheck, which both scratch containers are, with
`template parsing error: template: :1:68: executing "" at <.State.Health>: map has no entry for key "Health"`.
The harness discards stderr and ends the command with `true`, so no row is parsed and both containers
read as missing. The same fields with `{{with .State.Health}}` read `rpgs-gameserver` `running`,
`StartedAt` 17:49:36.274Z, health `none`, 0 restarts and `rpgs-gateway` `running`, 17:49:34.730Z, `none`, 0
restarts. From those `StartedAt` values the containers were 623 s (game server) and 625 s (gateway) old at
17:59:59.65Z and 865 s and 866 s old at the diagnosis, so both were above the 600 s limit of P6 from the
first sample. The format string is the same in `f96b28fe`, whose P6 PASSED in attempt 3 with
`health: none` (9.7.3) on the same Docker server version. **Why the template fails now and did not at
08:15Z is not established**; this record does not guess. Filed as rpg-factory #181 (9.8.10).

Readings while held (attribution context only; the stack was up and idle, no scenario ran):

- Workstation, `R/host/cpu.csv`: 182 total-CPU samples 17:50:07.911Z-18:05:20.804Z, mean 3.77 %, max 23.1 %
  at 18:02:59.855Z (after the preflight samples ended); `MsMpEng` mean 0.0 %, max 0.0 %; `python` mean 0.0
  %, max 0.1 %; no player process. `R/host/net.txt` (16 snapshots): `netstat -s -p udp` Receive Errors 0 at
  the first and the last snapshot; adapter discarded and error counters 0 on every adapter at the first
  and the last snapshot.
- LAN-gateway ping, `R/host/lan-ping.txt`, 17:50:09.156Z-18:05:24.728Z (gateway address not written): 908
  replies, 0 timeouts, 0 errors, max 51 ms at 17:53:47.204Z; 657 replies at 1 ms and 10 replies at 10 ms or
  more. Inside the preflight window 17:59:59Z-18:02:52Z: 172 replies, max 10 ms.
- VM, `R/vm/vm-foreign-load.csv`, 18 rows 17:49:02Z-18:03:54Z, about one per 52 s. The first row is a
  baseline row (its `d_*` columns sum to 1 tick), so steal is computed on the other 17. `steal_pct` is empty
  (same sampler bug as attempts 1 and 3); steal is computed from `d_steal` over the sum of the `d_*` columns:
  max 0.019 %. 1-min load 0.83-2.14 over the 18 rows; foreign containers 7.05-27.05 % of one vCPU summed on
  the 17 rows (41.58 % on the baseline row); 0 runner workers on all 18 rows. Against the base record 4.2
  flags: steal (>= 2 %) and foreign (>= 50 %) never reach their limit; one row reaches load (>= 2.0): 2.14
  at 17:52:32Z (foreign 7.05 %), seven minutes before the first preflight sample. The three rows inside the
  preflight window read load 0.88-1.06 and foreign 7.22-27.05 %. `R/vm/udp-vm.txt`: `InDatagrams` 25 060 466
  to 25 060 695 (+229), `InErrors` 5 to 5, `RcvbufErrors` 5 to 5; `R/vm/nic-vm.txt`: 0 errors and 0 dropped
  on `enp39s0` in the first and the last of 18 snapshots.

#### 9.8.4 S01 and S04 readings, and why there are none

Step 1 stopped the order (section 3: a P6 FAIL stops the run), so `T run` was never invoked for S01, S04 or
S09. `R/` has no `runs/` directory, no `logs/s01-*.log`, `logs/s04-*.log` or S09 log, and no `results.json`.
The table of 9.7.4 therefore has no readings to fill.

| Run slot | Verdict | Run id | Max snapshot gap, ms | Rate | Min tick Hz | srtt_ms avg / max | KCP dropped / closed / rejected | `host_stalls` |
|---|---|---|---|---|---|---|---|---|
| S01 untraced | not run | none | none | none | none | none | none | none |
| S01 traced | not run | none | none | none | none | none | none | none |
| S04 run 1 of 3 | not run | none | none | none | none | none | none | none |
| S04 run 2 of 3 | not run | none | none | none | none | none | none | none |
| S04 run 3 of 3 | not run | none | none | none | none | none | none | none |

S04 `combat_effect` (the check that PR #180 changed, rpg-factory #177), expected in 9.8.0 as `entity_killed`
delta minus `attack_kills` delta well above `min_damaged` 3, about 73-76 per run from the attempt 3
counters:

| Run slot | `entity_killed` delta | `attack_kills` delta | `enemies_killed_by_casters` | Verdict |
|---|---|---|---|---|
| S04 runs 1 to 3 | none | none | none | not run |

The PR #180 fixes for #177 (`combat_effect`), #178 (trace fetch with `docker exec`) and #179 (bind trace
store, `rows_dropped` in `provenance`) were **not exercised** in this attempt. This record neither confirms
nor refutes them, and it does not carry the attempt 3 readings (9.7.4, 9.7.5) over as readings of attempt 4.

#### 9.8.5 S09 judged against the pre-registered values

S09 did not run, so **every S09 row has no reading** and none is judged PASS or FAIL. There is no
short-run context column this time, because no scenario of any length ran.

| Row | Pre-registered value (source) | S09 reading |
|---|---|---|
| Snapshot max gap per client | about 200 ms, at or below 196.6 ms expected; above 250 ms fails `snapshots` (2.1) | none |
| Gaps over 250 ms, any class | 0 (base 6.3) | none; `analyze --delivery` (step 5b) not run |
| Snapshot rate | 15.0 Hz (base 6.3) | none |
| `srtt_ms` level and drift | about 140 ms; last 15 min within +10 ms of the first 15 min (2.1) | none; no first or last 15 min exists |
| Server tick | >= 59.9 Hz (base 6.3) | none |
| KCP drops and closes | 0 (base 6.3) | none |
| Server memory growth | below 2.0 MiB/min (base 6.3) | none |
| Client frame time | p95 well below 33.4 ms, not graded (2.1) | none; no player started |
| `host_stalls`, client-host-bound rule | 250 ms frame in 2 or more processes is a host stall; rule not expected to trigger (2.1, base 5.4) | none |
| `provenance`, trace `rows_dropped` | 0 dropped rows and no missing trace file; otherwise INCONCLUSIVE, not PASS (9.8.0, items 2 and 3 of the harness changes) | none; no run, so no trace was written or fetched |
| Preflight, S01, S04 | PASS (base 6.3) | preflight **not met** (P6 FAIL, 9.8.3); S01 and S04 not run |
| Pass rule D4 (base 6.2) | harness PASS, no unexplained gap above 250 ms, no host-guard event during the hour | **no hour exists** |
| S09 start by 19:00Z (9.8.0 item 5) | S09 started by 19:00Z or the order stops BLOCKED | not reached; the order stopped at 18:04Z, step 1 |

#### 9.8.6 #473 delivery-trace attribution (base record 6.4 plus 2.2) and the G5 guard

No attribution was run, because there is nothing to attribute: no scenario ran, no snapshot gap exists, and
no delivery trace was collected. The rows of base record 6.4 are not applied. The section 2.2 signals
read while the stack was idle are in 9.8.3 and are context only: the LAN-gateway ping, the VM flags of base
record 4.2 and the workstation CPU are not tied to any gap.

**G5 guard.** No `host_guard` row exists, because no scenario ran. What this attempt can state is limited
to the preflight file: `paths.ad_trace` is the AnyDesk `ad.trace` path (user profile scrubbed to `<user
home>`) and `paths.connection_trace` is set; `anydesk_pids` is empty; the AnyDesk baseline is mean 0.0 %,
max 0.0 % over 24 samples against the `g3_threshold_pct` 0.5 (label `policy, unvalidated`). The G5 guard
itself was not run, so it neither fired nor stayed silent in this attempt. No AnyDesk log was created,
copied or touched.

#### 9.8.7 Which readings count, and the net effect

- **INVALID: none, and none can exist.** No `results.json` was written, so there is no `counts.INVALID`
  and no run is excluded. The INVALID-is-not-FAIL rule (base record 6.2) removes no reading.
- **P6 FAIL counts as a harness defect, not as a server reading.** P6 failed closed on a template error
  that hides a running container (9.8.3). The measured P6 row says `found: false`, and that is wrong for
  both containers by the `docker inspect` read at 18:04:01Z; it is not read as "the stack was cold".
- **P1-P5 and P7 PASS count as measured preflight readings** for the sampling window 17:59:59Z-18:02:52Z
  only. They do not stand in for the clean-host preflight that S09 would run before its hour.
- **No S01, S04 or S09 reading exists.** The attempt 3 readings stay what 9.7 says they are and are not
  re-graded here. A not-reproduced reading of #473 needs a valid S09 PASS with the srtt last-15-min
  comparison, which does not exist.
- **Net effect: zero.** #473 stays open and is neither reproduced nor shown not to reproduce; G3 stays
  open; no pre-registered value, threshold or guard changed. Nothing can move because no scenario produced
  a value: `R/` holds no `runs/` directory and no result file, section 9.8.0 and the sections before it are
  unchanged by this record (it only appends 9.8.1 onward), and the attempt 3 verdicts of 9.7.1 stand as
  written. The G3 and #473 write-back (`READINESS-GATES.md`, the issue) is the task lead's step and quotes
  this section.

#### 9.8.8 Deviations

1. **Temporary TCP 22 rule (against section 2f, as 9.8.0 item 6 stated).** The run lead added a temporary
   inbound TCP 22 rule for the owner /32 (`temp-g3a4-owner-ws-ssh`) before the attempt, and revokes it after
   the task lead's teardown report. No file in `R/` records its add or revoke and no address is written
   anywhere, so this record cannot state the revoke; it belongs to the run lead. The UDP 9300 rule of
   section 2f (`temp-g3-owner-ws`) was added at 17:49:09Z and revoked at 18:05:25Z, 0 left; no other rule
   was touched by the task lead.
2. **Pre-registration timing.** 9.8.0 says "about 17:55Z"; the commit `89da6442` is dated
   2026-12-22T00:48:31+07:00, which is 17:48:31Z, before the hold (17:48:41Z), the clone and the preflight.
   The commit time is the record.
3. **Step 0a load condition replaced** as 9.8.0 item 1 states: the 1-min load was read and reported (1.45
   at 17:48:41Z) and did not hold the start. VM load is judged with the base record 4.2 flags (9.8.3).
4. **No work-around of P6.** The diagnosis ran read-only commands on the VM (the harness's `docker inspect`
   format, the same fields with `{{with}}`, the Docker version and install date). The preflight was run
   once; no guard, check, format string or setting of the harness was edited, skipped or retried, and the
   run stopped at the first FAIL as section 3 and 9.8.0 say.
5. **Evidence copy.** Text files were scrubbed (non-loopback IPv4, MAC, user name, key and absolute
   machine paths); no file is above 500 KB, so nothing was gzipped. The Orca worker inventory behind P3 is
   not committed (`preflight.json` keeps the non-SETTLED row and the SETTLED counts). Listed in `R/README.md`.
6. **Time sources.** The run notes give some steps approximately (for example "17:49:3x" for the start of
   `stack up`); this record uses the stamps the log and sampler files carry (`R/logs/stack-up.log` 17:49:14Z).
7. **Agents (P3).** `--allow-agent` named only this task worktree; the sub-session that wrote this section
   was dispatched after teardown (9.8.0 item 8), so it was not a working agent during any timed step.

#### 9.8.9 Cleanup and budget

Deploy hold released (18:05:08Z, both paths absent, `R/hold/hold-clear.txt`), UDP 9300 rule revoked
(18:05:25Z, 0 left, `R/hold/udp-rule-revoke.txt`), scratch stack torn down (`stack down` exit 0 at
18:04:55Z, `R/logs/stack-down.log`; 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers per the run notes), the
VM clone and the VM sampler files removed, and the VM sampler (last row 18:03:54Z, files copied before the
stack went down) and the workstation samplers (18:05:25Z, by PID, 0 left) stopped. The temporary TCP 22 rule
is the run lead's to revoke (deviation 1). **Budget: 0 USD.** Workstation and VM held 17:48:41Z-18:05:25Z (16
min 44 s, against the 150 min window of `17:45Z 150min`).

#### 9.8.10 Follow-ups

1. **rpg-factory #181, P6 `stack_uptime` template.** Use `{{with .State.Health}}...{{else}}none{{end}}` (or
   another form that does not index a missing `Health` key), and report a template or `docker inspect`
   error as an error instead of reading the container as missing. The cause of the failure at 17:59Z and
   the pass at 08:15Z on the same Docker server version and format is not established by this record's
   evidence (9.8.3). After teardown the run lead reported, without a file in `R`, that on this stack host a
   freshly started container without a healthcheck lacks the `Health` key while older long-running
   containers still carry it; that would explain the difference, and it is quoted here as the run lead's
   reading, not as a measurement of this record. The fix is rpg-factory branch `fix/testlab/p6-health-key`
   (`stack_uptime` reads `{{json .}}` and parses it in Python). Until it is
   fixed, every external-stack `preflight-soak` and every `--require-clean-host` run on this stack host
   fails P6 and S09 cannot start.
2. **PR #180 is untested on the stack.** #177 (`combat_effect`), #178 (`docker exec` trace fetch) and #179
   (bind trace store and `rows_dropped`) have no reading. A repeat is their first test, and its
   expected values need their own pre-registration in a new section, committed before its preflight (the
   9.8.0 values may be reused, but they are not in force for another attempt by this record).
3. **A repeat of option C** needs #181 resolved at a testlab revision recorded before the run (or a P6
   amendment written before the run, not after it), a fresh GO and window, and a new pre-registration. P3 is
   measured and passes at `4f42c023`, and P1-P5 and P7 passed again on this workstation (9.8.3), so those are
   not the obstacle.
4. **VM-side:** the 1-min load stayed 0.83-2.14 with no runner worker (9.8.3), so the step 0a condition
   stays replaced by the base record 4.2 bucket flags.
5. **G3 and #473** stay open. The write-back is the task lead's step and quotes 9.8.1 (BLOCKED at P6, no
   scenario reading).

### 9.9 Attempt 5 (2026-12-21, testlab rpg-factory main c706d263)

#### 9.9.0 Pre-registration (written and committed before the first preflight)

Written 2026-12-21 at about 18:35Z, before any data of attempt 5 exists. Sections 1-8, 9.1-9.7 and
9.8 are not edited. Results follow in 9.9.1 onward after the run. No data of attempt 4 is reused.
Pass rules (base record 6.2), expected values (base record 6.3 and section 2.1), the attribution
table (base record 6.4 plus section 2.2) and the preflight rows P1-P7 (section 3) are **not
changed**. Plan `s6-h6-g3-owner-ws-soak-a4`, task `g3-ws-soak`, Orca Run `run_4bfba95f1726`.

**Revisions.** Server `rpg-mmo-server` develop `5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc` (develop
has not moved since attempt 4; a new fresh clone on the VM in its own directory; scratch stack,
`REDIS_PORT 7399`); the local `server_repo` for `--expect-server-sha` is a shallow clone of develop
at the same commit. Testlab: rpg-factory `main` at **`c706d263`** (PR #182, which closes rpg-factory
#181, the P6 docker template defect that blocked attempt 4 in 9.8.3), run from its git checkout.
Against `4f42c023` it changes only P6's container read (`testlab/lab/runner.py`: container state
from `docker inspect` JSON) and its tests; no threshold row changes. Player: CUVARA_TESTLAB Windows
build of client `f3cf87fc` (`client_dirty: true`, as section 4 states).

**Restated unchanged from 9.8.0.** The three harness items of 9.8.0 (S04 v4 `combat_effect`
grading with the expected value of about 73-76 enemies killed by casters per run, the trace fetch
by `docker exec cat` or bind directory, the bind trace store with `rows_dropped` per writer) apply
as written there; this attempt is the first to exercise them. The run-order changes of 9.8.0 apply
as written there, with these values for this attempt:

1. Step 0a: the 1-min load is read and reported but does not hold the start (9.7.9 item 2).
2. **Stop rule.** S01 untraced, S01 traced and each of the three S04 runs must PASS before S09
   starts. A FAIL, INVALID or INCONCLUSIVE in any of them stops the order. A P6 or any other
   preflight FAIL stops the run; no guard is edited, skipped or worked around. No check is amended
   after the fact.
3. **Wait for P6 before S09.** After the third S04 the task lead waits until the scratch game
   server's container `StartedAt` is at least 610 s old and then starts step 4.
4. **Step 5b** is `T analyze <S09 run dir> --delivery` on the trace files the harness fetched.
5. **Window and timing.** Window `18:35Z 150min` (the run lead's GO for attempt 5, owner
   pre-authorised and asleep, PC untouched; P7 reads this string). S09 must start by 19:55Z so that
   the hour, step 5b and teardown fit in the window; if it cannot, the order stops BLOCKED with the
   reason and no S09 runs. The deploy hold uses `expires=2026-12-21T21:35:00Z` (window end plus
   30 min) and is rewritten if the run slips.
6. **Temporary TCP 22 rule.** The rule the run lead added for attempt 4 (`temp-g3a4-owner-ws-ssh`)
   stays for this attempt; the run lead revokes it after the task lead's teardown report. The UDP
   9300 rule (`temp-g3-owner-ws`) is added and revoked by the task lead. No address is written.
7. **AnyDesk** is not running (run lead's statement for the GO); `ad.trace` is not touched.
8. **Agents (P3).** `--allow-agent` names only this task worktree
   (`test-measure-g3-owner-ws-soak-a4-g3-ws-soak`). The run lead is idle during the timed steps.
   Sub-sessions that write the results are dispatched only after step 6 (teardown).

**Judgement of S09, unchanged from 9.8.0.** The rows of 9.7.6 apply (section 2.1 and base record
6.2/6.3). A one-hour S09 with every assertion PASS and `provenance` INCONCLUSIVE only because of the
trace (dropped or missing rows) is reported INCONCLUSIVE, not PASS. A gap above 250 ms is
attributed with base record 6.4 plus section 2.2 before anything is written about the server.

#### 9.9.1 Verdict

Written 2026-12-22 after the attempt. Sections 1-8, 9.1-9.8 and 9.9.0 are not edited. Raw evidence:
[`loadtest/results/2026-12-21-g3-owc5-5a4eea2/`](../../loadtest/results/2026-12-21-g3-owc5-5a4eea2/README.md),
called `R` below; `<run>` is a run directory under `R/runs/`. The step log of the task lead is
[`docs/plans/g3-ws-soak/run-notes-a5.md`](../../../docs/plans/g3-ws-soak/run-notes-a5.md). All times are UTC,
2026-12-21. A number without a run id comes from the sampler, preflight or log file named next to it. A number
marked **(derived)** is not printed by the harness: the sub-session that wrote this section computed it from the
committed files named next to it (client `snapshots.ndjson.gz`, the three server trace files, `R/host/lan-ping.txt`,
`R/vm/vm-foreign-load.csv`, `R/host/cpu.csv.gz`). Client times are mapped to UTC with the `scenario_start` event of
each client and the harness `start_wall_utc` 19:17:01.620Z, so a derived UTC stamp is good to tens of
milliseconds, not better.

**S09 ran the full hour and is INCONCLUSIVE: 14 pass, 0 fail, 1 inconclusive, 2 info, exit 2 (run
`20261221T191118Z-S09-see7`, called `see7`).** The one INCONCLUSIVE is `cross_client_convergence`: no
`render_tick` samples exist for any of the three clients, because the pre-registered player `f3cf87fc` has no
hook C4. Base record 6.2 (via 9.9.0) requires a harness PASS for pass rule D4, so **D4 is not met** and the
INCONCLUSIVE is not upgraded. Every gate before S09 PASSED on the counted run of each step. No snapshot gap above
250 ms exists in any class (largest 220.1 ms); `analyze --delivery` is COMPLETE with 0 gaps to attribute.

| Gate | Result | Run id and evidence |
|---|---|---|
| Preflight P1-P7 (P3 measured), counted, 18:47:35Z | **PASS**, all seven rows, exit 0 | none (a preflight has no run id); `R/preflight/preflight.json` |
| Early preflight, 18:38:10Z (not counted, deviation 1) | **P6 FAIL** (game server up 222 s, gateway 224 s), P1-P5 and P7 PASS, exit 2 | none; `R/preflight/preflight-early-1838.json` |
| S01 untraced | **PASS** (13 pass, 0 fail, 0 inconclusive, 2 info) | `20261221T185035Z-S01-48u6` |
| S01 traced (`--snapshot-trace`) | **PASS** (13/0/0/2); `provenance` PASS, three trace files fetched, 0 rows dropped | `20261221T185256Z-S01-xqbc` |
| S04, run 1 of 3 | **PASS** (14 pass, 0 fail, 0 inconclusive, 2 info) | `20261221T185541Z-S04-pakw` |
| S04, run 2 of 3 | **PASS** (14/0/0/2) | `20261221T185758Z-S04-3pyn` |
| S04, run 3 of 3 | **PASS** (14/0/0/2) | `20261221T190019Z-S04-50jz` |
| S09 clean-host preflight (`--require-clean-host`), 19:11:25Z | **PASS** P1-P6 | `see7`, `<run>/host/preflight.json.gz` |
| S09 v5, one hour | **INCONCLUSIVE** (14 pass, 0 fail, 1 inconclusive, 2 info), exit 2 | `20261221T191118Z-S09-see7` |
| Step 5b `analyze --delivery` | **COMPLETE**, 0 gaps in all 7 classes and 3 scopes; run after teardown (deviation 4) | `see7`: `<run>/delivery.md`, `delivery.json`; `R/logs/s09-analyze-delivery.log` |
| Pass rule D4 (base 6.2) | **NOT MET** (harness verdict is not PASS); the other two parts hold: 0 gaps above 250 ms, 0 host-guard events | `see7` |

This is the fifth attempt of option C and the first that reached S09. It is also the first to exercise the
rpg-factory changes of 9.8.0: S04 v4 `combat_effect` (#177), the `docker exec` trace fetch (#178), the bind trace
store with `rows_dropped` (#179) and the P6 container read (#181, PR #182). All four worked as designed (9.9.4,
9.9.5). #473 did not reproduce in this hour (9.9.6). It is **not closed and not formally "not reproduced"** by
this record: base record 6.4 needs a valid PASS, and there is none. G3 stays open; closing it is the owner's
decision (base record section 10). No threshold, guard, check or pass rule was edited, skipped or relaxed.

#### 9.9.2 What ran

Revisions: server `rpg-mmo-server` develop `5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc` (fresh clone on the VM in
its own directory; scratch stack, `REDIS_PORT 7399`), `stamped_revision` `5a4eea26...` (`R/logs/stack-up.log`) and
game server image `sha256:975faa443ed0...` with revision label `5a4eea26...` (`<run>/run.json` `provenance.server`,
the same in all six runs); testlab rpg-factory `main` at `c706d263d74abc7db6463bdb16f4d7dcf517a9ce` from its git
checkout, `repos.factory.dirty` false in all six `<run>/run.json`; player CUVARA_TESTLAB Windows build of client
`f3cf87fc330933625cb127ed2461e3b2417186ef`, `client_dirty: true` (as section 4 states), `IndieRPGMMOAdventure.exe`
sha256 prefix `9806abde4a406ed6`, NDC.TestLab.dll `f834274c8e0837aa`, Netcode `v0.53.0` at
`07b50e313b7b9f5855176bfa7f2b0e73ba014e74`. `provenance` PASS in all six runs (`problems` `[]`). S09
`soak_inputs`: `expect_player_sha` `f3cf87f` and `expect_server_sha` `5a4eea26...` both matched (`see7` `run.json`).
Scenario versions: S01 v2, S04 v4, S09 v5 (`S09` `scenario.json` sha256 `49bf4344d67f7430...`). `repos.server.dirty` is
`true` in all six `<run>/run.json`; the step 0b clone had 0 dirty paths before `stack up` (run notes), the cause was
not inspected and the VM clone is gone (deviation 8). `server_repo` in `R/logs/testlab.config.json` names a local
shallow clone of develop at the same `5a4eea26`.

| Step (9.9.0, section 4) | Time (UTC) | Result |
|---|---|---|
| Pre-registration | 18:34:39Z | 9.9.0 committed (`0ac1a333`) before the hold, the clone and any preflight (run notes) |
| prep: TCP 22 rule | before 18:34Z | the attempt 4 rule kept by the run lead (9.9.0 item 6); no file in `R/`, no address written |
| 0a deploy hold | 18:36:24Z | Set and read back, `expires=2026-12-21T21:35:00Z`, mode 0640; no earlier hold, legacy path absent; 0 runner workers; last `cd.yml` runs 10:02:29Z and 09:23:56Z `completed`; 1-min load 0.91. The first plain write was denied (`Permission denied` in the file) and the hold was then set as the runner account (`R/hold/hold-set.txt`, run notes) |
| 0b clone, VM sampler | 18:36:47Z | Clone `5a4eea26`; first VM sampler row 18:36:47Z (`R/vm/vm-foreign-load.csv`, 174 rows to 21:07:53Z) |
| 0c UDP 9300 rule | 18:36:54Z | `temp-g3-owner-ws` added (`R/hold/udp-rule-add.txt`) |
| 0d `T stack up --build-server` | 18:36:58Z-18:37:39Z | Exit 0, `stack.sh --scratch up` 17.7 s, health ok (`R/logs/stack-up.log`). Workstation samplers started 18:37:47Z |
| Early preflight (deviation 1) | 18:38:09Z-18:41:03Z | exit 2, **P6 FAIL**; not counted (9.9.3) |
| 1 preflight | 18:47:35Z-18:50:28Z, 24 samples over 120 s | `T preflight-soak --window-announced "18:35Z 150min" --allow-agent <this worktree> --out R/preflight/preflight.json`, **exit 0, P1-P7 PASS** (9.9.3) |
| 2a S01 untraced | 18:50:34Z-18:52:51Z | `48u6` **PASS**, exit 0. Scenario clock 18:52:00.326Z; all clients in world after 14.5 s |
| 2b S01 traced | 18:52:55Z-18:55:32Z | `xqbc` **PASS**, exit 0. `stack.sh --scratch up --no-build` 6.4 s ("settings changed"); trace store tmpfs; scenario clock 18:54:10.093Z; in world after 6.0 s |
| 3 S04 x3 | 18:55:41Z-19:02:40Z | `pakw` (scenario clock 18:56:54.336Z), `3pyn` (18:59:13.478Z), `50jz` (19:01:35.044Z), each **PASS**, exit 0, in world after 6.0 s. Each run restarts the game server (`fresh world`) |
| Wait for P6 (9.9.0 item 3) | 19:02:49Z-19:11:13Z | Game server `StartedAt` 19:00:51Z (restarted by the third S04). S09 started 622 s later by the run notes (626 s by `R/logs/s09-start.txt`, 19:11:17Z) |
| 4 S09 start | 19:11:13Z | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <this worktree> --expect-player-sha f3cf87f --expect-server-sha 5a4eea26...`, run `see7`. Clean-host preflight 19:11:25Z-19:14:24Z, P1-P6 PASS (game server up 813 s, gateway 2 225 s) |
| 4 bind trace store (deviation 2) | 19:14:39Z-19:16:35Z | The harness applied the bind trace store (`.testlab-trace` at `/trace`): `stack.sh --scratch up --no-build` exit 0 in 77.4 s ("settings changed"), `rpgs-gameserver` stopped, trace files removed, **recreated** with the override (only that container: `<run>/stack-up.log`), "fresh world for this scenario". The game server's `/status` `uptime_seconds` is 35 at the first sample (19:16:49Z), so it started about 19:16:14Z (derived) |
| 4 S09 hour | 19:16:49Z-20:17:02Z | Clients launched 19:16:49Z-19:16:51Z; all 3 in world 19:16:58Z after 6.0 s; scenario clock 19:17:01.620Z for 3 600 s; host-guard window 19:16:31.620Z-20:17:21.620Z; client exit codes 0, 0, 0 at 20:17:02Z |
| 4 trace fetch | 20:17:50Z | bind store, 3 files copied, tail check consistent (9.9.5) |
| 4 S09 end | 21:07:45Z | harness result INCONCLUSIVE, exit 2. The post-run analysis took about 50 min (20:17:50Z-21:07:45Z), 2 min 45 s past the window end 21:05Z (deviation 3); the hold expiry 21:35Z was not reached |
| 6 teardown | 21:08:03Z-21:08:56Z | VM sampler stopped by PID 21:08:03Z (last row 21:07:53Z) and its files copied; `T stack down` 21:08:17Z-21:08:24Z exit 0 (`R/logs/stack-down.log`); VM clone and sampler files removed; hold cleared 21:08:51Z (`R/hold/hold-clear.txt`); UDP rule revoked 21:08:55Z, 0 `temp-g3-owner-ws` left (`R/hold/udp-rule-revoke.txt`); workstation samplers stopped by PID 21:08:56Z |
| 5b `analyze --delivery` | 21:09:24Z-21:09:49Z | exit 0, `delivery COMPLETE` (deviation 4) |

The harness stamps in `<run>/orchestrator.log` and `R/logs/*.log` are the workstation's local time, UTC+7; this
section converts them. `R/logs/s09-start.txt` carries 19:11:17Z, the run id carries 19:11:18Z, the run notes say
19:11:13Z; the 4-5 s difference is the time between the command and the harness's own start and changes nothing.

#### 9.9.3 Preflight rows

Source: `R/preflight/preflight.json` (`schema rpg.testlab.hostguard.v1`, `ok` true, `failed` `[]`,
`not_applicable` `[]`, `stack_mode` external, 24 samples over 120 s, `checked_epoch` 18:47:35.7Z) and
`R/logs/preflight.log` (exit 0). The early file `R/preflight/preflight-early-1838.json` (`ok` false, `failed`
`["P6"]`, checked 18:38:10.0Z) differs in P5 and P6 only.

| Check | Counted preflight, 18:47Z | Early preflight, 18:38Z (not counted) |
|---|---|---|
| P1 no backend session | PASS: 0 residents, 0 backends | PASS: same |
| P2 AnyDesk residents idle | PASS: mean 0.0 %, max 0.0 % over 24 samples; `anydesk_pids` empty (limits mean < 0.5 %, max < 1.0 %) | PASS: same |
| P3 no ACTIVE agent | **PASS, measured** (not NOT_APPLICABLE). One ACTIVE row: this task-lead worktree, `working`, 1 live terminal, `allowed: true` through `--allow-agent`. 2 098 rows SETTLED (omitted, `settled_rows_omitted`); terminal inventory 12 terminals, `complete: true`, `error` null, checked 18:50:23Z. No ACTIVE-UNVERIFIED row | PASS: same rows; inventory checked 18:40:57Z |
| P4 build tools and Defender | PASS: build tools mean 0.0 %, `MsMpEng` mean 0.0 % (limits <= 2.0 % and < 5.0 %) | PASS: same |
| P5 host CPU | PASS: mean 2.63 %, `shared_host` false (limit mean <= 50.0 %, flag above 30.0 %) | PASS: mean 4.19 %, `shared_host` false |
| P6 stack warm (external) | **PASS**: `rpgs-gameserver` up 787 s, `rpgs-gateway` up 789 s, `running`, health `none`, 0 restarts (limit >= 600 s). This is the first attempt where P6 reads the containers (#181 fixed by PR #182) | **FAIL**: `rpgs-gameserver up 222 s, want >= 600 s; rpgs-gateway up 224 s, want >= 600 s` (both `found: true`, `running`, 0 restarts) |
| P7 window announced | PASS: `18:35Z 150min` | PASS: same |

The early preflight was a task-lead error: it started 222 s after `stack up`, before the 600 s wait of step 0d
(deviation 1). The P6 FAIL is a correct reading, not a defect, and it shows that the #181 fix reads the container
uptime instead of failing closed on a template error (9.8.3). The counted preflight is the one that step 1 of
section 4 orders after the wait.

The clean-host preflight that S09 ran itself (`see7`, `<run>/host/preflight.json.gz`, 19:11:25Z, 24 samples over
120 s, P1-P6; the harness reads P7 from the announced window) also PASSED: P2 mean 0.0 % max 0.0 %, P4 0.0 % and 0.0
%, P5 mean 3.68 %, P6 game server up 813 s (started 19:00:51Z by the third S04) and gateway up 2 225 s, 0 restarts;
P3 the same one ACTIVE allowed row and 2 098 SETTLED rows, whose counts by status are in `<run>/orchestrator.log`
(they sum to 2 098).

**G5 guard (change c).** `paths.ad_trace` is the AnyDesk `ad.trace` path (user profile scrubbed to `<user home>`)
and is not null in `R/preflight/preflight.json`, `<run>/host/preflight.json.gz` and `host/guard-summary.json` of all
six runs; `no_anydesk` is null and `errors` is empty in all six. The failure mode of option A (G5 firing on every
poll for lack of a trace file) did not occur, and no AnyDesk log was created, copied or touched. Results in 9.9.5.

#### 9.9.4 S01 and S04 readings

Source: `<run>/results.json` assertions `snapshots`, `tick`, `kcp`, `host_quiet`, `host_guard`;
`<run>/server/metrics-end.txt` (`gameserver_kcp_srtt_avg_ms`, `gameserver_kcp_srtt_max_ms`, the latest 1 Hz sample at
the end of the run); `<run>/report.md` client tables. Gap values are the three clients 0 / 1 / 2.

| Run id | Verdict | Max snapshot gap, ms | p99 gap, ms | Rate | Min tick Hz | srtt_ms at end, avg / max | KCP dropped / closed / rejected | `host_stalls` | Host CPU in guard window, mean / max % |
|---|---|---|---|---|---|---|---|---|---|
| `20261221T185035Z-S01-48u6` | PASS | 83.4 / 82.7 / 84.9 | 70.8 / 70.3 / 71.1 | 15.0 Hz x3 | 59.98 | 136.7 / 137 | 0 / 0 / 0 | 0 | 19.42 / 51.46 |
| `20261221T185256Z-S01-xqbc` | PASS | 73.4 / 72.5 / 73.7 | 70.4 / 70.5 / 70.7 | 15.0 Hz x3 | 59.97 | 134.0 / 136 | 0 / 0 / 0 | 0 | 18.91 / 50.25 |
| `20261221T185541Z-S04-pakw` | PASS | 74.0 / 73.6 / 73.6 | 71.0 / 70.9 / 70.6 | 15.0 Hz x3 | 59.98 | 135.0 / 136 | 0 / 0 / 0 | 0 | 27.17 / 50.01 |
| `20261221T185758Z-S04-3pyn` | PASS | 99.3 / 105.3 / 105.0 | 77.6 / 84.6 / 80.1 | 15.0 Hz x3 | 59.98 | 136.3 / 138 | 0 / 0 / 0 | 0 | 26.24 / 49.56 |
| `20261221T190019Z-S04-50jz` | PASS | 83.4 / 71.4 / 77.4 | 70.7 / 70.2 / 71.2 | 15.0 Hz x3 | 59.99 | 133.3 / 134 | 0 / 0 / 0 | 0 | 25.38 / 49.80 |

All five runs: `tick_p99_ms_bucket_upper` 0.5 (budget 16.67 ms), `snapshot_order` 0 backward and 0 duplicates,
`completed` 3 of 3, `logs_clean` 0, `single_process_freezes_1s` 0, `host_guard` `fired` `[]`, AnyDesk CPU mean 0.0
% and max 0.0 %. Client frame time (p50 / p95 / p99): S01 1.8-1.9 / 2.6 / 3.2-3.3 ms, S04 2.2 / 3.0-3.1 / 3.7-3.8 ms
across the 15 client rows. The largest gaps of the attempt before S09 are in `3pyn` (99.3-105.3 ms, p99 up to 84.6 ms):
the LAN-gateway ping inside that run's 40 s scenario window has a maximum of 42 ms with 2 replies at 10 ms or more
(derived from `R/host/lan-ping.txt`; the other four runs: 3-6 ms, none at 10 ms), the same kind of coincidence as in
9.9.6. No gap in any of the five runs is near 250 ms.

**S04 `combat_effect` (rpg-factory #177, S04 v4).** Expected in 9.8.0 and restated in 9.9.0: enemies killed by the
scripted casters, `entity_killed` delta minus `attack_kills` delta, well above `min_damaged` 3 and about 73-76 per
run. Source: `<run>/results.json` assertion `combat` (`measured`).

| Run id | Casts | `entity_killed` delta | `attack_kills` delta | `enemies_killed_by_casters` | `/debug/entities` (INFO): enemies damaged / damaged then gone | Verdict |
|---|---|---|---|---|---|---|
| `20261221T185541Z-S04-pakw` | 143 | 80 | 6 | **74** | 2 / 2 | PASS |
| `20261221T185758Z-S04-3pyn` | 143 | 81 | 6 | **75** | 6 / 3 | PASS |
| `20261221T190019Z-S04-50jz` | 143 | 81 | 5 | **76** | 3 / 0 | PASS |

All three readings are inside the pre-registered 73-76 and far above `min_damaged` 3. They match the attempt 3
counters (`entity_killed` 81, 78, 81 against `attack_kills` 5, 5, 6; 9.7.5). The `/debug/entities` reading is INFO now
and is sampled at 1.4 Hz (`debug_entities_sample_hz` 1.40-1.43), not the 5 Hz that 9.7.5 states: `pakw` shows 2
damaged enemies against `min_damaged` 3, which the attempt 3 rule would have read as a FAIL, and the grading rule of
S04 v4 reads 74 kills. In `pakw` the check's `detail` records `attacks_received_delta` 698 and
`enemy_attacks_decided_delta` 698.

**S01 traced (`xqbc`, #178).** `provenance` PASS (`problems` `[]`). `<run>/orchestrator.log` and `<run>/run.json` `snapshot_trace`:
`store: tmpfs`, path `/tmp/testlab-snapshot-trace.csv`, three files copied by `docker exec` (93 818, 86 118 and 5 904
bytes), `final_status` rows written 901 / 901 / 60 for the snapshot, delivery and KCP writers, rows dropped 0 / 0 / 0,
`tail_check` consistent for all three, `rows_moved_during_copy` 0, `fetch_attempts` 1. The attempt 3 INCONCLUSIVE
(`b98m`, `docker cp` cannot read tmpfs) did not recur.

#### 9.9.5 S09 judged against the pre-registered values

Run `see7`. Sources are `<run>/results.json`, `<run>/report.md`, `<run>/server/*`, `<run>/host/*` and the other
files named. A row is **met**, **not met**, **above expected** (a stated expected value is exceeded but no gate), or
**no reading**. The rows follow 9.7.6; the base-record values are 6.2 and 6.3 (`2026-12-20-g3-win-soak.md`) and 2.1.

| Row | Pre-registered value (source) | S09 reading (run `see7`) | Judgement |
|---|---|---|---|
| Harness verdict | all assertions PASS (base 6.2, 9.9.0) | 14 pass, 0 fail, **1 inconclusive** (`cross_client_convergence`), 2 info (`host_quiet`, `host_guard`), `counts.INVALID` 0, `qualifications` `[]`, exit 2 | **not met** |
| Snapshot max gap per client | about 200 ms; at or below 196.6 ms is the expected reading; above 250 ms fails `snapshots` (2.1) | **220.1 / 183.7 / 166.9 ms** (clients 0 / 1 / 2; `snapshots` assertion) | clients 1 and 2 **met**; client 0 **above expected** (23.5 ms over 196.6 ms) and below the 250 ms gate; `snapshots` PASS. Read in 9.9.6 |
| Gaps over 250 ms, any class | 0 (base 6.3) | **0** in RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN and in ALL-CLIENTS, SINGLE-CLIENT, UNKNOWN (`delivery.md`, `delivery.json`, `COMPLETE`). From the client receive times (derived): gaps above 100 ms 50 / 45 / 46, above 150 ms 10 / 12 / 10, above 200 ms 1 / 0 / 0, above 250 ms 0 / 0 / 0 | **met** |
| Snapshot rate | 15.0 Hz (base 6.3) | 15.0 Hz x3; p99 gap 71.1 / 71.0 / 71.0 ms; 54 088 / 54 069 / 54 050 snapshots, 1 745 keyframes each (`results.json` `clients[].net`) | **met** |
| `srtt_ms` level and drift | about 140 ms; last 15 min within +10 ms of the first 15 min on every connection (2.1, base 6.4) | Per connection, mean of the 900 1 Hz samples of the first and the last 15 min, source `<run>/server/snapshot-trace.csv.kcp.csv.gz` column `srtt_ms` (derived): **138.33 / 137.61 ms** (-0.73), **134.04 / 134.94 ms** (+0.90), **134.42 / 133.18 ms** (-1.24) for clients 0 / 1 / 2. Highest value in the hour per connection 174 / 172 / 169 ms. Cross-check from `<run>/server/status.ndjson.gz` `kcp_srtt_max_ms` (highest connection, about 0.8 samples per second, derived): 138.36 ms first 15 min, 137.64 ms last 15 min. Client `rtt_ms` at the end 145 / 138 / 138 | **met** (all three drifts within +-1.3 ms). Level 133-138 ms against about 140 expected |
| Server tick | at or above 59.9 Hz (base 6.3) | `min_achieved_hz` **59.85**, `tick_p99_ms_bucket_upper` 1.0 ms (budget 16.67 ms), `tick` PASS (limit 58.8 Hz). From `<run>/server/status.ndjson.gz` (derived): 2 794 samples, mean 60.000 Hz, **4 below 59.9 Hz**: 59.896 Hz at 19:58:55Z and 19:58:56Z, 59.852 Hz at 20:08:42Z and 20:08:43Z | `tick` **met** by the check; the 59.9 Hz expected value is **missed by 0.004-0.048 Hz in 4 one-second samples**. Read with 4.2 first (base 6.3): the VM rows holding those seconds read 1-min load 1.21 and 1.50, foreign 19.85 % and 20.29 %, steal 0.019 % and 0.010 % (derived), no flag. No further attribution is made |
| KCP drops and closes | 0 (base 6.3) | `kcp` assertion: dropped 0, sessions closed 0, rejected 0. The server resent 304 segments by timeout (`gameserver_kcp_retransmits_total{kind="timeout"}` 0 to 304, fast 0, `metrics-end.txt`; last `kcp.csv` rows 118 / 91 / 95 per connection). 54 096 / 54 077 / 54 058 trace rows `acked`, 2 / 3 / 2 `closed` (derived) | **met**. The retransmits are the mechanism in 9.9.6 |
| Server memory growth | below 2.0 MiB/min (base 6.3) | `memory`: **0.275 MiB/min** (366 samples), 22.1 MiB first, 63.3 MiB last (container 63.33 MiB of 256 MiB at the last sample, `container.ndjson`). Client max used memory 686 840 211 / 700 527 006 / 690 902 285 bytes | **met** |
| Entity stability | growth ratio at most 0.1 (S09 v5) | `entities`: first quarter mean 263.4, last quarter mean 263.8, growth ratio 0.0014. `enemy_budget` max 165 live enemies against budget 300 | **met** |
| Client frame time | p95 well below 33.4 ms, not graded (2.1) | p50 2.5 / 2.5 / 2.6, p95 3.5 / 3.5 / 3.5, p99 4.5 / 4.4 / 4.5 ms; max 14.6 / 14.9 / 14.9 ms; `long_frames` 0 | **met** (not graded) |
| `render_jumps`, `prediction_snaps` | `render_jumps` 0 local major, 2.0 remote major per client-min; `prediction_snaps` 4.0 unexplained per client-min (S09 v5, base 6.1) | `render_jumps`: local major 0, remote major 0, local minor 2, remote minor 10 (0.011 and 0.056 per client-min against 30). `prediction_snaps`: unexplained 13 / 20 / 52 = **0.22 / 0.33 / 0.87** per client-min; `entity_lifecycle`: 455 650 removed, 0 lingering, 0 reused ids drawn elsewhere | **met** |
| `host_stalls`, client-host-bound rule | a 250 ms frame in 2 or more processes is a host stall; rule (base 5.4): 12 consecutive 5 s samples at 90 % host CPU or a P5 / CPU qualification; not expected to trigger (2.1) | `host_quiet`: `host_stalls` 0, 0 stalls of 30 ms in 2 or more processes, 0 single-process freezes of 1 s. Host CPU in the guard window mean **41.87 %**, max **54.52 %** (728 samples; `host_guard`). Workstation sampler (derived, `host/cpu.csv.gz`, 714 samples at 5 s): mean 42.31 %, max 63.40 %; **0 samples at or above 90 %**, so no run of 12. P5 PASS (mean 3.68 %, `shared_host` false), `qualifications` `[]`. Top process: the three players, 11.7 % mean and 21.3 % max per process; the next, a hardware monitor, 1.2 % mean (`<run>/host/procs-summary.json`, `host_guard` `proc_sampler`) | **met**. Rule **not triggered**; the 42 % mean is the three rendered players, not a competing load |
| `cross_client_convergence` | p95 0.35, max 1.0; a harness PASS is required by base 6.2 | **INCONCLUSIVE**: `no samples with render_tick for client(s) [0, 1, 2] (player without hook C4)` (`results.json`, `report.md` details, `failure-summary.json`: `suspected_layer netcode`, `layer_rule L4`, `confidence low`, no guard event within 10 s, `in_host_stall_window` false) | **no reading** |
| `provenance`, trace `rows_dropped` per writer | 0 dropped rows and no missing trace file, otherwise INCONCLUSIVE, not PASS (9.8.0 items 2 and 3, 9.9.0) | `provenance` **PASS** (`problems` `[]`, `evidence_files` 69). `snapshot_trace` store **bind** (`estimate_bytes` 65 214 000, free 12 669 677 568). Three files copied at 20:17:50Z in 1 attempt: `snapshot-trace.csv` 18 442 114 bytes, `.delivery.csv` 17 308 883, `.kcp.csv` 1 137 974 (36 888 971 bytes in all, derived). Rows written / dropped: snapshot **162 238 / 0**, delivery **162 238 / 0**, KCP **10 814 / 0**; `tail_check` consistent and `complete_last_line` true for all three; `rows_moved_during_copy` 0 / 0 / 0; `stable` and `quiet` true. The committed gz copies hold the same counts (derived): 162 238, 162 238 and 10 814 rows, which equal the sums of the per-connection rows 54 098 + 54 080 + 54 060 and 3 606 + 3 605 + 3 603 | **met**. #178 and #179 worked. The hour wrote 36.9 MB, more than twice the 16 MiB tmpfs (#179 was needed) |
| `host_guard` and G5 | no guard fires inside the window (S09 v5); G5 reads a log identity and does not fire (change c, 3) | `fired` `[]`; 752 samples, 728 in the window 19:16:31.620Z-20:17:21.620Z; AnyDesk CPU mean 0.0 % max 0.0 %, baseline 0.0 % / 0.0 % over 24 samples (limit `g3_threshold_pct` 0.5, `policy, unvalidated`). `paths.ad_trace` **not null**, `no_anydesk` null, `errors` `[]`; `ad_trace_excerpt` written, 0 lines since 18:14:35.168Z. `host/anydesk-events.ndjson`: 131 events (trace history) from 2026-12-17T07:12:56.967Z to **2026-12-21T15:39:26.549Z**, none in the window and none in the 3 h 8 min before the preflight; `anydesk_outgoing_sessions` lists 4 earlier sessions (14:49:12Z-15:39:26Z) with `overlap_with_window_s` 0.0 and `active_s_in_window` 0.0. `clock_rate`: median 59.998 ticks per harness second over 2 781 valid intervals, `max_window_deviation_pct` 8.5 against `rate_deviation_limit_pct` 5.0 with `sustained_limit_s` 2.0; no event fired, and what the 8.5 reads was not inspected | **met**. The G5 path read a log identity and did not fire |
| Preflight, S01, S04 | PASS (base 6.3) | preflight P1-P7 PASS, S01 PASS x2, S04 PASS x3 (9.9.1) | **met** |
| S09 start by 19:55Z (9.9.0 item 5) | S09 started by 19:55Z | harness start 19:11:17Z, 43 min before the limit; scenario clock 19:17:01.620Z | **met** |
| Pass rule D4 (base 6.2) | harness PASS, no unexplained gap above 250 ms, no host-guard event during the hour | harness **INCONCLUSIVE**, 0 gaps above 250 ms, 0 guard events | **not met**, on the harness part only |

**What the hour shows.** Three rendered clients ran one hour on the owner workstation against the shared VM over
the public path (srtt about 135 ms), all `completed`. No snapshot gap above 250 ms occurred; the largest was
220.1 ms and the delivery analysis found nothing to attribute. The rate stayed 15.0 Hz, per-connection srtt moved by
at most 1.3 ms between the first and the last 15 min, the server held 60 Hz (4 one-second samples 0.004-0.048 Hz
under 59.9), nothing was dropped or closed, memory and entity counts were flat, no host stall and no guard event
occurred, the host CPU never reached 90 %, and the snapshot trace is complete (0 rows dropped in the 335 290
rows written, 162 238 + 162 238 + 10 814).

**What the hour does not show.** It does not show cross-client convergence: `cross_client_convergence` has no reading,
because the player has no hook C4, and base record 6.2 makes the harness PASS a part of D4. It is therefore not the
valid PASS that base record 6.4 needs for "not reproduced", and this record does not upgrade it. It is one hour on one
game server process that the harness had recreated about 45 s before the clients entered (deviation 2), not a long-running
warm server. It is the owner workstation in an announced window, not a "separate clean host" in the sense of #506
(section 7). The VM was shared: 8 of the 69 sampler rows that overlap the hour read a 1-min load of 2.04-3.13 at
2 vCPUs (9.9.6). And it is one run: a second hour is not a replication.

#### 9.9.6 #473 delivery-trace attribution (base record 6.4 plus 2.2)

**Result: 0 gaps above 250 ms in every class, so there is nothing to attribute by the table of base record 6.4, and
#473 (delivery gaps up to 1.2 s) did not reproduce in this hour.** The largest gap of the hour is 220.1 ms.

`<run>/delivery.md` and `delivery.json` (schema `rpg.testlab.delivery.v1`, `COMPLETE`, gap limit 250.0 ms, buckets
of 300 s, 13 per client, explain fraction 0.5): classes all 0, scopes all 0; per client 54 088 / 54 069 / 54 050
snapshots against 54 098 / 54 080 / 54 060 server rows. Clock fit server write to client receive: 361 of 361 10 s
windows accepted for each client, maximum empirical p95 fit error 2.42 / 2.33 / 4.91 ms; absolute one-way delay is
unavailable, so only relative excess is read. In all 39 buckets: queue depth maximum 0, dropped 0, queue delay p99
1.5-2.4 ms, server send gap p99 68.4-68.8 ms and maximum 68.5-77.4 ms (against the 66.7 ms tick of a 15 Hz stream),
client `wait_snd` maximum 12-15. The relative excess maximum per client is 153.3 ms (client 0, bucket 3, the bucket of
the 220.1 ms gap), 126.0 ms (client 1, bucket 8) and 129.9 ms (client 2, bucket 8), against a fit bound of 1.9, 1.9 and
2.9 ms in those buckets: the extra delay of the largest gaps arises after the server wrote the snapshot, not before.

**The largest gaps, derived from the client receive times and the server trace.** The gaps at or above 100 ms (141 in
all) fall into **10 events** (gaps within 1.5 s of each other merged). Five reach 150 ms. The LAN-gateway ping
(section 2.2) is the maximum of the 1 s replies from 1 s before to 1 s after the event; the VM flags are the base
record 4.2 flags on the sampler row whose interval (the previous row to this row, 51-55 s) holds the event.

| Event (UTC, derived) | Clients: max client gap, ms | Server write-to-write gap of that pair, ms | `acked_us` minus `first_sent_us` of the snapshot that ended the gap, ms | Server timeout retransmits per connection in the 1 Hz samples from 2.5 s before to 3 s after | LAN ping max, ms | VM 4.2 row (load / foreign % / steal %), flag |
|---|---|---|---|---|---|---|
| 19:19:40.733-19:19:41.256 (4 gaps) | 0: 111.1, 1: 109.0, 2: 107.9 | 66.8-67.4 | 176.4-184.7 | +3 to +10 | 7 | 2.44 / 30.93 / 0.010, **load** (row 19:20:30Z) |
| **19:22:34.998-19:22:37.495 (34 gaps)** | 0: 158.4, 1: 157.6, 2: 155.8 | 67.4-67.5 | 234.0-234.5 | +3 to +12 | **26** | 1.28 / 18.40 / 0.010, none (row 19:23:07Z) |
| **19:27:37.664-19:27:40.466 (31 gaps)** | 0: 156.2, 1: 161.6, 2: 161.1 | 66.6-67.0 | 228.9-229.5 | +4 to +5 | **71** | 0.97 / 23.68 / 0.010, none (row 19:28:21Z) |
| 19:30:40.462-19:30:40.580 (2 gaps) | 0: 106.3, 2: 110.3 | 66.5 | 179.8-180.0 | +3 to +4 | 2 | 1.42 / 34.52 / 0.010, none (row 19:30:59Z) |
| **19:36:35.137-19:36:35.357 (1 gap)** | 0 only: **220.1** | 67.4 | 291.4 | +1 | **1** | 1.58 / 22.66 / 0.010, none (row 19:37:05Z) |
| 19:40:43.328-19:40:43.437 (1 gap) | 1 only: 108.8 | 67.3 | 179.5 | +4 | 14 | 1.41 / 14.91 / 0.010, none (row 19:41:27Z) |
| **19:57:40.719-19:57:42.952 (32 gaps)** | 0: 161.4, 1: 163.6, 2: 166.9 | 64.8-66.6 | 234.6-237.4 | +5 to +12 | **55** | 1.52 / 7.35 / 0.010, none (row 19:58:01Z) |
| 20:01:42.917-20:01:43.028 (3 gaps) | 0: 101.3, 1: 100.9, 2: 103.6 | 67.4-67.6 | 171.4-171.9 | +6 to +11 | 29 | 1.48 / 16.36 / 0.010, none (row 20:02:24Z) |
| **20:02:42.984-20:02:45.717 (30 gaps)** | 0: 179.0, 1: 183.7, 2: 157.4 | 66.4-66.5 | 226.4-253.8 | +4 to +5 | **105** | 1.65 / 20.53 / 0.010, none (row 20:03:16Z) |
| 20:12:47.650-20:12:47.816 (3 gaps) | 0: 103.7, 1: 102.7, 2: 101.4 | 66.4-67.5 | 172.2-174.5 | +3 to +5 | 28 | 1.38 / 31.44 / 0.010, none (row 20:12:52Z) |

The bold rows are the five events that reach 150 ms. The sampler row stamp is taken as the end of its interval
(`R/logs/vm-sampler.sh` reads `/proc/stat` and then stamps the row).

What the table and the files behind it say, in the order of base record 6.4 and section 2.2:

- **Server stamps on time (no SERVER_LATE).** In all 10 events the server wrote the two snapshots that bound the
  gap 64.8-67.6 ms apart (the 15 Hz period is 66.7 ms) while the client received them 101-220 ms apart. Over the
  whole hour the largest server write-to-write interval is 77.4 ms (the connections of clients 0 and 1, tick
  171177) and the largest first-send-to-first-send 77.4 ms. `queue_depth` is 0 and `dropped_oldest_total` is 0 in
  every trace row, and `kcp_wait_snd` never exceeds 15 (all derived from `<run>/server/snapshot-trace.csv.gz`).
- **The delay sits between the first send and the client's acknowledgement.** The snapshot that ended each gap was
  acknowledged 171-291 ms after its first send, against 135-140 ms in quiet seconds (for example 138.6-139.9 ms for
  ticks 73245-73253 on client 0), and the server's timeout-retransmit counter of the connection rose by 1 to 12
  during the 5.5 s around each event. This is the KCP loss-recovery signature, and it is a reading about the path
  between the VM and the client process; it does not separate the VM's outbound path, the public network, the home
  network and the client's NIC.
- **Four of the five events at 150 ms or more were seen by all three clients, three of them at the same server ticks**
  (22877-22881, 41061-41065 and 149189-149193 on all three; at 167333-167337 clients 0 and 1 show it and client 2 shows its
  own gap 1.6 s later, at 167433-167437). The three processes share one workstation and one uplink, and **the LAN-gateway
  ping read 26, 71, 55 and 105 ms** within 1 s of those four, against a median of 1 ms (section 2.2 signal). Seven of the 10 events have a reply of 10 ms or more within 1 s; the three that
  do not are 19:19:40 (7 ms), 19:30:40 (2 ms) and 19:36:35 (1 ms). Replies of 10 ms or more are 34 of 3 565 (0.95 %) in
  the hour and replies of 20 ms or more are 16 (`R/host/lan-ping.txt`, derived); 10 of those 16 lie within 1.5 s of an
  event and 6 (19:29:00, 19:30:24, 19:40:05, 19:48:53, 19:50:45 and 20:01:55) have no gap of 100 ms around them. A ping
  spike is therefore not sufficient for a gap, and a 1 Hz ping can miss a shorter event, but the coincidence is far above
  chance. Two of the pairs are 303 s apart (19:22:35 and 19:27:38; 19:57:40 and 20:02:43); that is an observation, not a
  tested cause.
- **The workstation shows no competing load at those seconds.** Within 2.5 s of each of the six events at 19:19:40,
  19:22:35, 19:27:38, 19:36:35, 19:57:40 and 20:02:43, the 5 s host samples read 39.4-46.7 % CPU with `newproc` 0, and the
  1 Hz process sampler (`<run>/host/procs.ndjson.gz`) shows only the three players, 7.98-19.31 % each, and no other process
  above 2.5 % (derived). The host CPU does not explain them, which fits the base record 6.4 row "client CPU".
- **VM load (4.2).** 69 sampler rows overlap the hour. Steal is at most 0.019 % in all of them, the foreign containers
  6.84-41.41 % of one vCPU (never 50 %), the scratch stack itself 1.51-18.06 %, runner workers 0. **Eight rows reach
  the load flag** (1-min load at 2 vCPUs of 2.04-3.13, at 19:17:53Z, 19:19:37Z, 19:20:30Z, 19:21:22Z, 19:22:14Z,
  19:36:13Z, 19:55:24Z and 19:57:09Z; derived). One of the 10 events lies inside a flagged row (19:19:40, the 111 ms
  event). Three of the larger events lie in the row **after** a flagged one (19:22:35 after the 19:22:14Z row, 21 s
  earlier; 19:36:35 after 19:36:13Z, 22 s; 19:57:40 after 19:57:09Z, 32 s), and their own rows read load 1.28, 1.58 and
  1.52. The 1-min load average is smoothed over 60 s, so this adjacency cannot be read as cause or as no cause. The
  server stamps were on time while the load flag was set, so the VM load did not delay the server's writes; whether
  it delayed the VM's receipt of acknowledgements is not measured.
- **The 220.1 ms gap (client 0, 19:36:35.357Z) is the one that the ping does not explain.** It is single-client: clients
  1 and 2 show no gap above 100 ms within 1 s, and their acknowledgements of the same ticks come 135.9-137.0 ms after
  the first send. On client 0, ticks 73257, 73261 and 73265 reached the client within 190 microseconds of each other
  (`recv_us` 1 185 015 590, 1 185 015 702 and 1 185 015 780, after tick 73253 at 1 184 795 447), they were acknowledged
  291.4, 224.6 and 158.4 ms after their first sends, and the connection's `retrans_timeout_total` went from 43 to 44 in
  the next 1 Hz sample (`<run>/client-0/delivery.csv.gz`, `<run>/server/snapshot-trace.csv.delivery.csv.gz` and
  `.kcp.csv.gz`; derived). That is one lost datagram held back by KCP until its timeout retransmit (RTO 148 ms), and
  three snapshots delivered together afterwards. The cause of that loss is not established: the LAN ping at 1 s cadence
  reads 1 ms, the host CPU 41-47 %, no process competes and the VM row is not flagged. A gap above 250 ms with these
  readings would have been class KCP or PATH by the table of base record 6.4, never SERVER_LATE.
- **Rule status.** No gap exceeds 250 ms, so `analyze --delivery` assigned no class and the rows of base record 6.4
  are not applied; section 2.2 (a gap above 250 ms with a LAN ping spike and on-time server stamps reads as path, local
  network) is applied here by analogy to the 150-184 ms events and is stated as "consistent with", not as an
  attribution.

**Did #473 reproduce?** Not in this hour: the largest gap is 220.1 ms against the 1.2 s of #473 and the 250 ms gate, with
the server on time in every event. The base-record decision rule for "not reproduced" needs no gap above 250 ms,
`srtt_ms` within +10 ms on every connection (met: -1.24 to +0.90 ms) **and a valid PASS**, and the harness verdict is
INCONCLUSIVE; so this record states "did not reproduce in this hour" and does not state "not reproduced". The closing
decision stays with the owner.

#### 9.9.7 Which readings count, and the net effect

- **INVALID: none.** `counts.INVALID` is 0 and `qualifications` is empty in all six `results.json`; `host_guard` `fired`
  is `[]` in all six. No run is excluded as INVALID, so the INVALID-is-not-FAIL rule (base record 6.2) removes no reading.
- **Preflight (counted), S01 untraced, S01 traced and S04 x3 count as PASS.** Together with the S09 clean-host
  preflight they meet the order of 9.9.0 item 2, so S09 was entitled to start. The early 18:38Z preflight does not
  count as step 1 and does not count against the attempt either (deviation 1).
- **The S09 run `see7` counts as INCONCLUSIVE:** not PASS, not FAIL, not INVALID. 14 of 15 assertions PASS, the
  trace is complete (`provenance` PASS), and D4 fails only on the harness part. Its readings in 9.9.5 are quoted as
  readings of a valid one-hour run on the pre-registered path; none of them is graded PASS or FAIL on its own beyond the
  harness assertions.
- **Net effect on the gates:** G3 stays open. A valid S09 PASS (rule D4) still does not exist. #473 did not reproduce
  in this hour (9.9.6), which is evidence in the direction of "not reproduced" and is not the closing reading. No
  pre-registered value, threshold or guard changed. The G3 and #473 write-back (`READINESS-GATES.md`, the issue) is the
  task lead's step and quotes 9.9.1 and 9.9.6.
- **What would turn the INCONCLUSIVE into a PASS:** the same run with a player build that writes `render_tick` (hook C4),
  so that `cross_client_convergence` has a reading, on a stack that meets the same preflight. Nothing else in `see7`
  needs to change. The player build is a pre-registered input (section 4), so a repeat needs a new pre-registration (9.9.10).

#### 9.9.8 Deviations

1. **Early preflight (task-lead error, not counted).** `preflight-soak` was started at 18:38:09Z, 222 s after `stack up`,
   before the 600 s wait of step 0d had ended. It returned exit 2, **P6 FAIL**, with P1-P5 and P7 PASS and `paths.ad_trace`
   not null (`R/preflight/preflight-early-1838.json`, `R/logs/preflight-early-1838.log`). The guard did its job. It is kept
   as evidence, **not counted as step 1**, and the counted preflight ran at 18:47:35Z after the wait. No guard was edited,
   skipped or relaxed, and there was no retry loop: one failed preflight, one counted preflight.
2. **The bind trace store recreated the game server after the clean-host P6 had passed.** P6 read the game server up 813 s
   at 19:14:24Z. At 19:14:39Z-19:16:35Z the harness applied the bind trace store for the traced one-hour run
   (`stack.sh --scratch up --no-build` 77.4 s, `rpgs-gameserver` stopped and recreated, "fresh world for this scenario"; the
   other five containers kept running), so the soak ran on a game server that was about 44 s old when the clients entered
   (19:16:58Z) and 47 s old at the scenario clock, not one that P6 had measured. Its `/status` `uptime_seconds` is 35 at
   the first sample (19:16:49Z), so it started about 19:16:14Z (derived; the run notes say about 19:16:35Z, the stamp of the
   harness message). This is the harness behaviour of rpg-factory #179 working as designed; it is
   not a guard bypass and the wait of 9.9.0 item 3 was kept to the letter, but the intent of P6 (a warm stack) does not hold
   for the process that was measured. What this changes is bounded: the 22.1 MiB first memory sample is a young process, the
   `memory` slope of 0.275 MiB/min is measured over the whole hour, and neither the srtt of the first 15 min (9.9.5) nor any of
   the 4 tick samples below 59.9 Hz (at 19:58 and 20:08) lies in the young-process minutes. Follow-up 2.
3. **The post-run analysis took about 50 min.** The clients exited at 20:17:02Z, the trace was fetched at 20:17:50Z and the
   harness wrote its result at 21:07:45Z (`run.json` `ended_utc` 20:17:50Z, `results.json` `analyzed_utc` 21:07:37Z), 2 min 45 s
   past the window end 21:05Z of `18:35Z 150min`. The hold expiry (21:35Z) was not reached. The cause was not inspected; the
   committed raw files hold 1 385 890, 1 426 762 and 1 369 780 frames and 455 650 entity removals to read, and the unscrubbed
   S09 client files are 4.1 GB (`R/logs/excluded-originals.sha256`). Follow-up 3.
4. **Step 5b ran after teardown, not before it as section 4 orders.** The window had ended and the analysis reads local
   files only, so the task lead tore the stack down first (21:08:03Z-21:08:56Z) and ran `analyze --delivery` at
   21:09:24Z-21:09:49Z. The trace files had already been fetched by the harness at 20:17:50Z, so nothing depended on the
   stack.
5. **Temporary TCP 22 rule (against section 2f, as 9.9.0 item 6 stated).** The run lead kept the attempt 4 rule
   (`temp-g3a4-owner-ws-ssh`) for the whole attempt and revokes it after the task lead's teardown report. No file in `R/`
   records its add or revoke and no address is written anywhere, so this record cannot state the revoke; it belongs to
   the run lead. The UDP 9300 rule of section 2f (`temp-g3-owner-ws`) was added 18:36:54Z and revoked 21:08:55Z, 0 left.
6. **Step 0a load condition replaced** as 9.9.0 item 1 states: the 1-min load (0.91 at 18:36:24Z) was read and did not hold
   the start. VM load is judged with the base record 4.2 flags (9.9.6).
7. **The first plain write of the deploy hold was denied**; the hold was then set as the runner account and read back
   (`R/hold/hold-set.txt`). This is the step 0a mechanics of base record 4.1 and changes no reading.
8. **Dirty trees.** Client `client_dirty: true` (as section 4); server `repos.server.dirty: true` in all six `<run>/run.json`
   although the clone had 0 dirty paths at step 0b (run notes). The cause was not inspected and the VM clone was removed at
   teardown, so this record cannot say what the harness saw. The `--expect-server-sha` check on the commit passed.
9. **Evidence copy.** The nine S09 client files `frames.csv`, `render.csv` and `samples.ndjson` (4.1 GB) are not
   committed; their sha256 and sizes are in `R/logs/excluded-originals.sha256`. The S09 readings that come from them are
   harness-graded and cannot be recomputed from the committed files (`R/README.md`). Files above 500 KB were gzipped after
   scrubbing, screenshots and `ad-trace-excerpt.txt` are not committed, and the Orca worker inventory behind P3 is not
   committed; the S09 `host/preflight.json.gz` was reduced to its non-SETTLED row by the sub-session that wrote this section
   (102 496 to 4 363 bytes, original sha256 `2a7b8df1...`), as the other two preflight files were. The regex literals of
   `logs/collect5.py` that named the Windows user, the host, a key file and the VM login user were replaced by placeholders.
   The run manifests' hashes do not match the committed copies; `R/SHA256SUMS` is the integrity record of the committed
   copies. Text files were converted from CRLF to LF.
10. **Time sources.** `<run>/orchestrator.log` and `R/logs/*.log` stamp the workstation's local time (UTC+7); this section
    uses the converted times and the stamps of the sampler, preflight and result files. `R/logs/s09-start.txt` (19:11:17Z),
    the run notes (19:11:13Z) and the run id (19:11:18Z) differ by 5 s.
11. **Agents (P3).** `--allow-agent` named only this task worktree; the sub-sessions that wrote this section were dispatched
    after teardown (9.9.0 item 8), so none was a working agent during a timed step.
12. **No guard, check or pass rule** was edited, skipped or relaxed.

#### 9.9.9 Cleanup and budget

Deploy hold released (21:08:51Z, `R/hold/hold-clear.txt`; both paths absent per the run notes), UDP 9300 rule revoked
(21:08:55Z, 0 `temp-g3-owner-ws` left, `R/hold/udp-rule-revoke.txt`), scratch stack torn down (`stack down` exit 0 at
21:08:24Z, `R/logs/stack-down.log`; 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers and an empty bind trace directory per the
run notes, which are not committed files), the VM clone, its sampler output directory and the bind trace directory removed,
and the VM sampler (stopped 21:08:03Z, last row 21:07:53Z, files copied before the stack went down) and the workstation
samplers (21:08:56Z, by PID) stopped. `R/vm/stack-containers.txt` shows the six scratch containers at the end (game server
up 2 hours, the others 3 hours). The temporary TCP 22 rule is the run lead's to revoke (deviation 5). **Budget: 0 USD.**
Workstation and VM held 18:36:24Z-21:08:56Z (2 h 32 min 32 s, against the 150 min window of `18:35Z 150min`).

Readings while held (attribution context only; the hour itself is in 9.9.5):

- Workstation, `R/host/cpu.csv.gz`: 1 800 total-CPU samples 18:37:47Z-21:08:51Z, mean 21.14 %, max 63.40 %; inside the
  hour 714 samples, mean 42.31 %, max 63.40 %. `MsMpEng` mean 0.0 %, max 0.0 %; the player processes 11.7 % mean and 15.9 %
  max per process in the 5 s sampler (derived). `R/host/net.txt` (150 snapshots): `netstat -s -p udp` Receive Errors 0 in
  every snapshot (Datagrams Received 310 488 to 694 347); `ReceivedDiscardedPackets`, `ReceivedPacketErrors`,
  `OutboundDiscardedPackets` and `OutboundPacketErrors` 0 on every adapter in every snapshot (derived).
- LAN-gateway ping, `R/host/lan-ping.txt`, 18:37:48Z-21:08:55Z (gateway address not written): 8 980 replies, 0 timeouts, 0
  errors, max 105 ms at 20:02:43.688Z, 96 replies at 10 ms or more. Inside the hour: 3 565 replies, 0 timeouts, median 1 ms,
  mean 1.69 ms, max 105 ms, 34 at 10 ms or more, 16 at 20 ms or more, 7 at 30 ms or more (derived).
- VM, `R/vm/vm-foreign-load.csv`, 174 rows 18:36:47Z-21:07:53Z, one per 51-55 s. `steal_pct` is empty in every row (same
  sampler bug as attempts 1, 3 and 4); steal is computed from `d_steal` over the sum of the `d_*` columns: max 0.019 %. 1-min
  load 0.77-3.13 over the 174 rows; foreign containers up to 41.41 % of one vCPU summed; the scratch stack 1.51-18.06 % inside
  the hour; 0 runner workers in every row. Against the base record 4.2 flags: steal never reaches 2 %, foreign never 50 %,
  and 17 rows reach the load flag (8 of them inside the hour, 9.9.6). `R/vm/udp-vm.txt`: `InDatagrams` 25 061 217 to 25 063
  271 (+2 054, far below the snapshot count of the hour, so this host counter does not see the game port), `InErrors` 5 to 5
  and `RcvbufErrors` 5 to 5; `R/vm/nic-vm.txt`: 0 errors and 0 dropped on `enp39s0` in all 174 snapshots.

#### 9.9.10 Follow-ups

1. **A player build with hook C4 for the next S09.** `cross_client_convergence` is the only assertion that did not pass.
   The repeat needs a client build that writes `render_tick` to `samples.ndjson` (a newer client than `f3cf87fc`), built by
   the engineering side and recorded in `testlab-build.json`. The player sha is a pre-registered input (section 4, 9.9.0), so
   the repeat needs a new pre-registration committed before its preflight; the 9.9.0 expected values may be reused but are
   not in force for another attempt by this record. The other gates are met and need no change.
2. **rpg-factory: apply the bind trace store before the clean-host P6, or re-read P6 after it.** The harness recreated the
   game server after a clean-host P6 had passed, so the measured process was not the one P6 read (deviation 2). Either apply
   the store when the stack is brought up (so P6 reads the final process) or record the recreation in the clean-host result.
   File it with #179's follow-ups; this record does not file it.
3. **rpg-factory: the post-run analysis duration.** About 50 min for one hour with three clients (deviation 3). The window
   of a repeat needs this budgeted (a 150 min window was only just enough), or the analysis needs a profile. The cause is not
   inspected here.
4. **Local network on this path.** Four of the five largest delivery events line up with the LAN-gateway ping spikes (9.9.6) and
   with timeout retransmits on all three connections at once; the fifth, the 220.1 ms gap on client 0 (19:36:35.357Z), is
   not explained by the ping. A wired connection or another uplink for a repeat is an
   owner choice; it is not a change to any pre-registered value.
5. **`repos.server.dirty: true`.** Find out what the harness sees as dirty in the VM clone after `stack up` (for example a file
   the stack writes) so that provenance can show a clean server tree; today it shows `dirty` in every run.
6. **VM sampler.** `steal_pct` is still empty (attempts 1, 3, 4 and 5); the 1-min load flag of the base record 4.2 is reached
   on 17 of 174 rows with no runner worker, so the flag says little about this VM. The step 0a load condition stays replaced
   by the 4.2 bucket flags.
7. **S04 `/debug/entities` sampling** is 1.4 Hz now and INFO only; the S04 v4 grading reads `/metrics` and `/status`.
   `combat_effect` read 74, 75 and 76 kills per run, inside the 73-76 of 9.8.0.
8. **G3 and #473.** The write-back is the task lead's step and quotes 9.9.1 and 9.9.6: S09 INCONCLUSIVE on one
   check, no gap above 250 ms, #473 not reproduced in this hour, G3 open until a valid PASS and the owner's decision.

### 9.10 Attempt 6 (2026-12-22, player client 4e5465cd with hook C4)

#### 9.10.0 Pre-registration (written and committed before the first preflight)

Written 2026-12-22 at about 03:35Z, before any data of attempt 6 exists: no C4 smoke, preflight,
S01, S04 or S09 of this attempt has run. Sections 1-8 and 9.1-9.9 are not edited. Results follow in
9.10.1 onward after the run. No data of attempt 5 is reused. Pass rules (base record 6.2), expected
values (base record 6.3 and section 2.1), the attribution table (base record 6.4 plus section 2.2) and
the preflight rows P1-P7 (section 3) are **not changed**. Plan `s6-h8-g3-owner-ws-soak-a6`, task
`g3-ws-soak`, Orca Run `run_dd4a54eafab3`.

**Revisions.**

- **Server:** `rpg-mmo-server` develop `2daf9cc7` (only docs changed since `5a4eea26`, the server of
  attempts 4 and 5), a new fresh clone on the VM in its own directory; scratch stack, `REDIS_PORT 7399`.
  The local `server_repo` for `--expect-server-sha` is a shallow clone of develop at the same commit.
- **Testlab:** rpg-factory `main` at `c706d263`, run from its git checkout (the same revision as attempt
  5).
- **Player (the one input that changes):** a fresh CUVARA_TESTLAB Windows build of client develop
  **`4e5465cd`** (IndieRPGMMOAdventure PR #193: `BinderProbe` resolves `DotsWorldBridge` through
  `typeof`, so samples carry `render_tick`; `summary.json` gains `render_clock_unavailable`). Built with
  the procedure of the kept build: the `.wt-client-g3win` worktree moved to `4e5465cd`, `testlab
  build-client` (validate step, then the player step with `-extraDefines CUVARA_TESTLAB`), packages from
  the manifest pins (Netcode `v0.53.0` from `packages-lock.json`, no embedded `com.cuvara.*` clone). The
  worktree keeps the Unity-reserialized assets of section 4 (no source edit), so `testlab-build.json`
  records `client_dirty: true`, as for `f3cf87fc`; this record accepts it and states it.
  `testlab-build.json` must show `client_head` `4e5465cd...` and `netcode.source` the manifest pin; if
  it does not, the attempt stops BLOCKED before step 0a. S09 runs with `--expect-player-sha 4e5465c`.

**C4 smoke (new, before the preflight; not counted).** After step 0d and before step 1, one S01
(`T run S01 --keep-stack`) is run against the scratch stack to prove hook C4. It passes only if every
client's `samples.ndjson` has rows with a non-null `render_tick` and `render_clock` `binder`, and
`summary.json` `render_clock_unavailable` is null or absent. If not, the attempt stops **BLOCKED**
before any preflight and no S09 runs. The smoke's harness verdict is reported but does not count as
step 2a, and its readings are not used for any gate. The game server it starts is older than 600 s
before step 1 runs (the wait of step 0d is measured from the end of the smoke).

**Restated unchanged from 9.9.0 (and 9.8.0).** The three harness items of 9.8.0 (S04 v4
`combat_effect` with the expected value of about 73-76 enemies killed by casters per run, the trace
fetch by `docker exec cat` or bind directory, the bind trace store with `rows_dropped` per writer)
apply as written there. The run-order changes apply as written in 9.9.0, with these values:

1. Step 0a: the 1-min load is read and reported but does not hold the start (9.7.9 item 2).
2. **Stop rule.** S01 untraced, S01 traced and each of the three S04 runs must PASS before S09
   starts. A FAIL, INVALID or INCONCLUSIVE in any of them stops the order. A P6 or any other
   preflight FAIL stops the run; no guard is edited, skipped or worked around. No check is amended
   after the fact. The C4 smoke rule above stops the attempt before the preflight.
3. **Wait for P6.** The preflight of step 1 runs only after the scratch game server's and gateway's
   containers are at least 610 s old (`docker inspect` `StartedAt` on the VM). After the third S04
   the task lead waits until the game server's `StartedAt` is at least 610 s old and then starts
   step 4.
4. **Step 5b** is `T analyze <S09 run dir> --delivery` on the trace files the harness fetched; it may
   run after teardown, since it reads local files only (9.9.8 item 4).
5. **Window and timing.** Window `03:40Z 210min` (the run lead's GO for attempt 6, owner authorised on
   2026-12-22 and away from the PC; P7 reads this string). The window is 210 min, longer than the
   150 min of section 3's minimum, because the post-run analysis of attempt 5 took about 50 min
   (9.9.8 item 3). S09 must start by 05:05Z so that the hour, the analysis, step 5b and teardown fit
   in the window; if it cannot, the order stops BLOCKED with the reason and no S09 runs. The deploy
   hold uses `expires=2026-12-22T07:40:00Z` (window end 07:10Z plus 30 min) and is rewritten if the run slips.
6. **Temporary TCP 22 rule.** The run lead added the rule `sgr-032c7276ddbf9790a` for this attempt
   and revokes it after the task lead's teardown report. The UDP 9300 rule (`temp-g3-owner-ws`) is
   added and revoked by the task lead. No address is written.
7. **AnyDesk.** The run lead stops AnyDesk by PID before step 1 and restarts it only after the task
   lead's teardown report; the task lead does not start step 1 before the run lead confirms it.
   `ad.trace` is not touched. G5 must read a log identity (`paths.ad_trace` not null) and not fire.
8. **Agents (P3).** `--allow-agent` names only this task worktree
   (`test-measure-g3-owner-ws-soak-a6-g3-ws-soak`). The run lead is idle during the timed steps.
   Sub-sessions that write the results are dispatched only after step 6 (teardown).
9. **G5 Unity churn cells are not run** in this attempt.

**Judgement of S09, unchanged from 9.9.0 (9.8.0).** The rows of 9.7.6 apply (section 2.1 and base
record 6.2/6.3). A one-hour S09 with every assertion PASS and `provenance` INCONCLUSIVE only because of
the trace (dropped or missing rows) is reported INCONCLUSIVE, not PASS. A gap above 250 ms is
attributed with base record 6.4 plus section 2.2 before anything is written about the server.
`cross_client_convergence` is graded by the harness against the base record values (p95 0.35, max 1.0);
with hook C4 present it is expected to read PASS or FAIL, and an INCONCLUSIVE on it is reported as
INCONCLUSIVE, with its reason, and is not upgraded. Pass rule D4 needs the harness PASS, no
unexplained gap above 250 ms and no host-guard event during the hour.

#### 9.10.1 Verdict

Written 2026-12-22 after the attempt. Sections 1-8, 9.1-9.9 and 9.10.0 are not edited. Raw evidence:
[`loadtest/results/2026-12-22-g3-owc6-2daf9cc/`](../../loadtest/results/2026-12-22-g3-owc6-2daf9cc/README.md),
called `R` below; `<run>` is a run directory under `R/runs/`. The step log of the task lead is
[`docs/plans/g3-ws-soak/run-notes-a6.md`](../../../docs/plans/g3-ws-soak/run-notes-a6.md). All times are UTC,
2026-12-22. A number without a run id comes from the sampler, preflight or log file named next to it. A number
marked **(derived)** is not printed by the harness: the sub-session that wrote this section computed it from the
committed files named next to it (client `snapshots.ndjson.gz` and `delivery.csv.gz`, the three server trace files,
`R/host/lan-ping.txt`, `R/vm/vm-foreign-load.csv`, `R/host/cpu.csv.gz`, `R/host/net.txt`, `<run>/host/procs.ndjson.gz`).
Client times are mapped to UTC with the `scenario_start` event of each client and the harness `start_wall_utc`
04:14:09.845Z, so a derived UTC stamp is good to tens of milliseconds, not better.

**S09 ran the full hour and is a PASS: 15 pass, 0 fail, 0 inconclusive, 2 info, exit 0 (run
`20261222T040831Z-S09-hnio`, called `hnio`).** `counts.INVALID` is 0 and `qualifications` is `[]`. The assertion
that had no reading in attempt 5, `cross_client_convergence`, is graded **PASS** (103 605 439 pairs, p95 0.0037,
max 0.8877 against p95 0.35 and max 1.0). Every gate before S09 PASSED on the counted run of each step. No snapshot
gap above 250 ms exists (largest 221.1 ms, client 2); `analyze --delivery` is COMPLETE with 0 gaps in every class and
scope; the host guard fired nothing. **Pass rule D4 (base record 6.2) is MET.**

| Gate | Result | Run id and evidence |
|---|---|---|
| C4 smoke (hook C4 check of 9.10.0, 03:34:29Z, not counted as step 2a) | **PASS** by the 9.10.0 rule: harness PASS (13 pass, 0 fail, 0 inconclusive, 2 info), exit 0; every client's `samples.ndjson` has `render_tick` non-null in 295 of 295 rows and `render_clock` `binder` in 295 of 295; `summary.json` `render_clock_unavailable` null | `20261222T033429Z-S01-axsr` |
| Preflight P1-P7 (P3 measured), counted, 03:45:20Z | **PASS**, all seven rows, exit 0; `paths.ad_trace` not null | none (a preflight has no run id); `R/preflight/preflight.json` |
| S01 untraced | **PASS** (13 pass, 0 fail, 0 inconclusive, 2 info) | `20261222T034820Z-S01-6l5s` |
| S01 traced (`--snapshot-trace`) | **PASS** (13/0/0/2); `provenance` PASS, three trace files fetched from tmpfs, rows 909 / 909 / 60 written, 0 dropped | `20261222T035016Z-S01-0ok1` |
| S04, run 1 of 3 | **PASS** (14 pass, 0 fail, 0 inconclusive, 2 info) | `20261222T035257Z-S04-0z0z` |
| S04, run 2 of 3 | **PASS** (14/0/0/2) | `20261222T035513Z-S04-iw3a` |
| S04, run 3 of 3 | **PASS** (14/0/0/2) | `20261222T035735Z-S04-g86d` |
| S09 clean-host preflight (`--require-clean-host`), 04:08:38Z | **PASS** P1-P6 | `hnio`, `<run>/host/preflight.json.gz` |
| S09 v5, one hour | **PASS** (15 pass, 0 fail, 0 inconclusive, 2 info), exit 0 | `20261222T040831Z-S09-hnio` |
| Step 5b `analyze --delivery` | **COMPLETE**, 0 gaps in all 7 classes and 3 scopes; run after teardown (deviation 4) | `hnio`: `<run>/delivery.md`, `delivery.json`; `R/logs/s09-analyze-delivery.log` |
| Pass rule D4 (base 6.2) | **MET**: harness PASS, 0 gaps above 250 ms, 0 host-guard events | `hnio` |
| #473 (gaps up to 1.2 s) | **Did not reproduce in this hour** (largest gap 221.1 ms). The decision rule of base record 6.4 for "not reproduced" is satisfied for this hour on this path: no gap above 250 ms, `srtt_ms` last 15 min within +10 ms of the first 15 min on every connection (-0.70, -0.37 and 0.00 ms) and a valid PASS | `hnio` (9.10.6) |

This is the sixth attempt of option C and the second that reached S09. It is the first S09 with a player build that
has hook C4, and the first S09 PASS. The rpg-factory changes of 9.8.0 (S04 v4 `combat_effect`, the `docker exec`
trace fetch, the bind trace store with `rows_dropped`, the P6 container read) worked as in attempt 5 (9.10.4,
9.10.5). **This record does not close #473 and does not close G3.** Section 7 names a valid PASS with no
unexplained gap above 250 ms and a flat `srtt_ms` as the rendered-client S09 that G3 asks for and as evidence that
#473 does not reproduce on this path; it also says that closing both stays the owner's decision (base record
section 10) and that this run is **the owner workstation in an announced window, not a "separate clean host" in the
sense of #506**. What the hour does not show is in 9.10.5. No threshold, guard, check or pass rule was edited,
skipped or relaxed.

#### 9.10.2 What ran

Revisions: server `rpg-mmo-server` develop `2daf9cc7714dc182ada9cfe764ecb1851525632a` (fresh clone on the VM in its
own directory; scratch stack, `REDIS_PORT 7399`), `stamped_revision` `2daf9cc7...` (`R/logs/stack-up.log`) and game
server image `sha256:1565857b2052...` with revision label `2daf9cc7...` (`<run>/run.json` `provenance.server`, the same
in all seven runs); testlab rpg-factory `main` at `c706d263d74abc7db6463bdb16f4d7dcf517a9ce` from its git checkout,
`repos.factory.dirty` false in all seven `<run>/run.json`; player CUVARA_TESTLAB Windows build of client develop
**`4e5465cd72d5dced3372fdb1336026ab6cdaf806`** (hook C4, IndieRPGMMOAdventure PR #193), built 03:31:47Z.
`R/logs/testlab-build.json` shows `client_head` `4e5465cd72d5dced3372fdb1336026ab6cdaf806` and `netcode`
`v0.53.0` at `07b50e313b7b9f5855176bfa7f2b0e73ba014e74` with `source` `Packages/packages-lock.json (manifest pin)` and
`embedded` false, so the stop condition of 9.10.0 (a different head, or a netcode source that is not the manifest
pin) did not occur. `client_dirty` is true, as 9.10.0 states (Unity-reserialized assets of section 4, no source
edit). `IndieRPGMMOAdventure.exe` sha256 prefix `9806abde4a406ed6` (the Unity stub, the same as for `f3cf87fc`);
`NDC.TestLab.dll` `af8a336c4bc382d3` (attempt 5: `f834274c8e0837aa`), which carries the `render_clock_unavailable` key.
`provenance` PASS in all seven runs (`problems` `[]`). S09 `soak_inputs`: `expect_player_sha` `4e5465c` and
`expect_server_sha` `2daf9cc7...` both matched (`hnio` `run.json`). Scenario versions: S01 v2, S04 v4, S09 v5 (S09
`scenario.json` sha256 `49bf4344d67f7430...`, the same value as in attempt 5). `repos.server.dirty` is `true` in all
seven `<run>/run.json`; the step 0b clone had 0 dirty paths and so did the VM clone after `stack down` (run notes), and
the cause of the harness reading was not inspected (follow-up 5). `server_repo` in `R/logs/testlab.config.json` names a
local shallow clone of develop at the same commit.

| Step (9.10.0, section 4) | Time (UTC) | Result |
|---|---|---|
| Player: worktree, validate, build | 03:26Z-03:31:47Z | `.wt-client-g3win` moved to `4e5465cd` (detached, no force). Validate step `[TestLabScene] VALIDATE PASS` (`R/logs/build-client-20261222T032717Z-validate.log`, 03:27:17Z-03:28:01Z); Unity then hung on exit and was killed by PID at about 03:30Z, so `build-client` returned "validate failed (exit 1)" without the player step (`R/logs/build-client.out`, deviation 1). The player step ran by `R/logs/build_player.py`: `Build Finished, Result: Success`, exit 0 (`R/logs/build-player.out`, `R/logs/build-client-20261222T033026Z-player.log.gz`) |
| Pre-registration | 03:32Z | 9.10.0 committed `1b8cd25c` before the C4 smoke and any preflight. The text says "about 03:35Z" (deviation 5) |
| prep: TCP 22 rule | before step 0a | the run lead's rule (description `temp-g3a6-owner-ws-ssh`); no file in `R/`, no address written (deviation 6) |
| 0a deploy hold | 03:32:29Z | Both paths absent before; set as the runner account (mode 0640), read back `expires=2026-12-22T07:40:00Z`; 0 runner workers; last `cd.yml` runs 2026-12-21T22:24:12Z and 10:02:29Z `completed`; 1-min load 1.15 (`R/hold/hold-set.txt`) |
| 0b clone, VM sampler | 03:32:59Z | Clone `2daf9cc7`, 0 dirty paths; first VM sampler row 03:32:58Z (`R/vm/vm-foreign-load.csv`, 191 rows to 06:18:53Z) |
| 0c UDP 9300 rule | 03:33:31Z | `temp-g3-owner-ws` added (`R/hold/udp-rule-add.txt`) |
| 0d `T stack up --build-server` | 03:33:36Z-03:34:19Z | Exit 0, `stack.sh --scratch up` 19.0 s, health ok (`R/logs/stack-up.log`). Workstation samplers (CPU 5 s, network 60 s, LAN ping 1 s) started 03:34:24Z |
| C4 smoke | 03:34:29Z-03:36:30Z | `T run S01 --keep-stack`, `20261222T033429Z-S01-axsr`, PASS 13/0/0/2, exit 0, all 3 clients in world after 12.5 s (9.10.3) |
| AnyDesk | 03:36Z-03:37Z | Stopped by the run lead by PID after the smoke; 0 AnyDesk processes read at 03:37:10Z (the smoke ran with 3 AnyDesk resident processes at 0.0-0.078 % CPU, `axsr` `host/guard.ndjson`, deviation 7) |
| Wait for P6 | 03:37Z-03:45:16Z | Game server `StartedAt` 03:35:01.985Z (the smoke's restart), gateway 03:33:59.356Z |
| 1 preflight | 03:45:20Z-03:48:14Z, 24 samples over 120 s | `T preflight-soak --window-announced "03:40Z 210min" --allow-agent <this worktree> --out R/preflight/preflight.json`, **exit 0, P1-P7 PASS** (9.10.3) |
| 2a S01 untraced | 03:48:20Z-03:50:15Z | `6l5s` **PASS**, exit 0. Scenario clock 03:49:36.271Z; in world after 6.0 s |
| 2b S01 traced | 03:50:16Z-03:52:52Z | `0ok1` **PASS**, exit 0. `stack.sh --scratch up --no-build` 6.6 s ("settings changed"); trace store tmpfs; scenario clock 03:51:30.227Z |
| 3 S04 x3 | 03:52:57Z-03:59:56Z | `0z0z` (scenario clock 03:54:09.834Z), `iw3a` (03:56:29.244Z), `g86d` (03:58:50.591Z), each **PASS**, exit 0, in world after 6.0 s. Each run restarts the game server (`fresh world`) |
| Wait for P6 (9.10.0 item 3) | 04:00Z-04:08:23Z | Game server `StartedAt` 03:58:06.923Z (restarted by the third S04). S09 started 624 s later (`R/logs/s09-start.txt`: 04:08:31Z) |
| 4 S09 start | 04:08:31Z | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <this worktree> --expect-player-sha 4e5465c --expect-server-sha 2daf9cc7714dc182ada9cfe764ecb1851525632a`, run `hnio`. Clean-host preflight 04:08:38Z-04:11:31Z, P1-P6 PASS (game server up 805 s, gateway 2 252 s) |
| 4 bind trace store (deviation 2) | 04:11:46Z-04:13:43Z | `stack.sh --scratch up --no-build` exit 0 in 78.3 s ("settings changed"); `rpgs-gameserver` stopped, trace files removed, **recreated** with the override ("fresh world for this scenario"). The first `/status` sample (04:13:57.8Z, derived from `_mono`) reads `uptime_seconds` 35, so the process started about 04:13:23Z (derived) |
| 4 S09 hour | 04:14:06Z-05:14:09.8Z | Clients launched 04:13:57Z-04:13:59Z; all 3 in world 04:14:06Z after 6.0 s; scenario clock 04:14:09.845Z for 3 600 s; host-guard window 04:13:39.845Z-05:14:29.845Z; client exit codes 0, 0, 0 at 05:14:11Z |
| 4 trace fetch | 05:14:57Z | Bind store, 3 files copied (18 430 527, 17 286 666 and 1 137 352 bytes), tail check consistent (9.10.5) |
| 4 S09 end | 06:19:23Z | Harness result **PASS**, exit 0. The post-run analysis took about 64 min (05:14:57Z-06:19:23Z; `results.json` `analyzed_utc` 06:19:09Z), 50 min 37 s inside the window end 07:10Z (deviation 3). S09 started 56 min 29 s before the 05:05Z limit |
| 6 teardown | 06:19:37Z-06:20:22Z | VM sampler stopped by PID 06:19:40Z (last row 06:18:53Z) and its files copied; `R/vm/stack-containers.txt` lists the six scratch containers before `stack down`; `T stack down` exit 0 at 06:19:56Z (`R/logs/stack-down.log`); then 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers and an empty bind trace directory (run notes); VM clone, sampler files and script removed; hold cleared 06:20:18Z, both paths absent (`R/hold/hold-clear.txt`); UDP rule revoked 06:20:21Z, 0 `temp-g3-owner-ws` left (`R/hold/udp-rule-revoke.txt`); workstation samplers stopped by PID 06:20:22Z. The run lead then restarted AnyDesk and revoked the TCP 22 rule (run lead's report, not a file in `R/`) |
| 5b `analyze --delivery` | 06:20:41Z-06:21:31Z | exit 0, `delivery COMPLETE` (deviation 4) |

The harness stamps in `<run>/orchestrator.log` and `R/logs/*.log` are the workstation's local time, UTC+7; this
section converts them. `R/logs/s09-start.txt` carries 04:08:31Z, the run id 04:08:31Z, `run.json` `started_utc` 04:08:38Z
(the clean-host preflight start).

#### 9.10.3 C4 smoke reading and preflight rows

**C4 smoke (9.10.0 rule).** Source: `<run>/client-N/samples.ndjson.gz` and `summary.json` of `20261222T033429Z-S01-axsr`.
Each of the three clients wrote 295 rows; `render_tick` is non-null in 295 of 295 and `render_clock` is `binder` in 295
of 295; `summary.json` `render_clock_unavailable` is null. The first row of client 0 reads `render_tick` 3018.75 at
`world_tick` 3025. The same count holds in every other
committed run with a samples file: S01 `6l5s` 295 / 295 / 295 rows, `0ok1` 294 / 294 / 295, S04 `0z0z` 784 / 783 / 784,
`iw3a` 783 x3, `g86d` 783 x3, each with `render_tick` non-null in every row and `render_clock` `binder` in every row. The
S09 client `samples.ndjson` files are not committed (size, deviation 9), so the S09 rows cannot be counted from `R`; the
S09 `summary.json` of all three clients carries `render_clock_unavailable` null, and the harness graded
`cross_client_convergence` on 103 605 439 pairs, which it could not do without `render_tick`. The smoke's harness
verdict is not counted as step 2a, and no reading of it is used for a gate.

**Preflight rows.** Source: `R/preflight/preflight.json` (`schema rpg.testlab.hostguard.v1`, `ok` true, `failed` `[]`,
`not_applicable` `[]`, `stack_mode` external, 24 samples over 120 s, checked 03:45:20.8Z) and `R/logs/preflight.log`
(exit 0). The S09 column is `<run>/host/preflight.json.gz` (checked 04:08:38.8Z, 24 samples over 120 s, P1-P6; the
harness reads P7 from the announced window).

| Check | Counted preflight, 03:45Z | S09 clean-host preflight, 04:08Z |
|---|---|---|
| P1 no backend session | PASS: 0 residents, 0 backends | PASS: same |
| P2 AnyDesk residents idle | PASS: mean 0.0 %, max 0.0 % over 24 samples; `anydesk_pids` empty (limits mean < 0.5 %, max < 1.0 %) | PASS: same |
| P3 no ACTIVE agent | **PASS, measured** (not NOT_APPLICABLE). One ACTIVE row: this task-lead worktree, `working`, 1 live terminal, `allowed: true` through `--allow-agent`. 2 104 rows SETTLED (omitted, `settled_rows_omitted`); terminal inventory 12 terminals, checked 03:48:09Z. No ACTIVE-UNVERIFIED row | PASS: same one allowed row; 2 101 SETTLED rows omitted; inventory checked 04:11:25Z |
| P4 build tools and Defender | PASS: build tools mean 0.0 %, `MsMpEng` mean 0.0 % (limits <= 2.0 % and < 5.0 %) | PASS: same |
| P5 host CPU | PASS: mean 3.21 %, `shared_host` false (limit mean <= 50.0 %, flag above 30.0 %) | PASS: mean 3.23 %, `shared_host` false |
| P6 stack warm (external) | **PASS**: `rpgs-gameserver` up 794 s, `rpgs-gateway` up 856 s, `running`, health `none`, 0 restarts (limit >= 600 s) | PASS: game server up 805 s (started 03:58:06.923Z by the third S04), gateway up 2 252 s, 0 restarts |
| P7 window announced | PASS: `03:40Z 210min` | read from the announced window |

**G5 guard (change c).** `paths.ad_trace` is the AnyDesk `ad.trace` path (user profile scrubbed to `<user home>`) and is
not null in `R/preflight/preflight.json`, `<run>/host/preflight.json.gz` and `host/guard-summary.json` of the runs;
`no_anydesk` is null and `errors` is empty. The failure mode of option A (G5 firing on every poll for lack of a trace file)
did not occur, and no AnyDesk log was created, copied or touched. Results in 9.10.5.

#### 9.10.4 S01 and S04 readings

Source: `<run>/results.json` assertions `snapshots`, `tick`, `kcp`, `host_quiet`, `host_guard`;
`<run>/server/metrics-end.txt` (`gameserver_kcp_srtt_avg_ms`, `gameserver_kcp_srtt_max_ms`, the latest 1 Hz sample at the
end of the run); `<run>/report.md` client tables. Gap values are the three clients 0 / 1 / 2. The first row is the C4
smoke (not counted; it ran with AnyDesk residents present, 9.10.2).

| Run id | Verdict | Max snapshot gap, ms | p99 gap, ms | Rate | Min tick Hz | srtt_ms at end, avg / max | KCP dropped / closed / rejected | `host_stalls` | Host CPU in guard window, mean / max % |
|---|---|---|---|---|---|---|---|---|---|
| `20261222T033429Z-S01-axsr` (smoke) | PASS | 71.6 / 71.4 / 73.3 | 71.0 / 70.8 / 71.6 | 15.0 Hz x3 | 59.95 | 137.3 / 138 | 0 / 0 / 0 | 0 | 18.25 / 49.00 |
| `20261222T034820Z-S01-6l5s` | PASS | 70.3 / 74.1 / 73.4 | 69.8 / 69.9 / 70.2 | 15.0 Hz x3 | 59.96 | 134.0 / 134 | 0 / 0 / 0 | 0 | 18.96 / 49.34 |
| `20261222T035016Z-S01-0ok1` | PASS | 75.2 / 71.7 / 70.0 | 69.5 / 69.6 / 69.3 | 15.0 Hz x3 | 59.96 | 134.7 / 136 | 0 / 0 / 0 | 0 | 19.22 / 48.59 |
| `20261222T035257Z-S04-0z0z` | PASS | 80.7 / 79.6 / 79.1 | 70.5 / 71.5 / 70.7 | 15.0 Hz x3 | 59.96 | 135.0 / 136 | 0 / 0 / 0 | 0 | 25.86 / 48.08 |
| `20261222T035513Z-S04-iw3a` | PASS | 74.2 / 76.4 / 74.1 | 70.6 / 70.5 / 70.1 | 15.0 Hz x3 | 59.98 | 135.7 / 137 | 0 / 0 / 0 | 0 | 25.68 / 47.77 |
| `20261222T035735Z-S04-g86d` | PASS | **151.4 / 152.6 / 154.3** | **133.7 / 134.0 / 135.9** | 15.0 Hz x3 | 59.98 | 134.7 / 136 | 0 / 0 / 0 | 0 | 25.84 / 47.60 |

All six runs: `tick_p99_ms_bucket_upper` 0.5 (budget 16.67 ms) except `g86d` 1.0, `snapshot_order` 0 backward and 0
duplicates, `completed` 3 of 3, `logs_clean` 0, `single_process_freezes_1s` 0, `host_guard` `fired` `[]`, AnyDesk CPU mean
0.0 % and max 0.0 % in the five counted runs (smoke: mean 0.024 %, max 0.078 %). Client frame time (p50 / p95 / p99): S01
1.9-2.0 / 2.6-2.7 / 3.3-3.4 ms, S04 2.2 / 3.0 / 3.8 ms across the 15 counted client rows. S04 `render_jumps` 0 local and 0 remote
jumps and 0 `host_stall` (13, 13 and 16 server teleports classed); `prediction_snaps` unexplained 0.0 per client-min in `0z0z` and `g86d`, and 1.5 for clients 0
and 1 of `iw3a` (one snap each in 40 s, limit 4.0); `enemy_budget` max 165 of 300; `entity_lifecycle` 0 lingering and 0
reused ids drawn elsewhere.

**The `g86d` gap is the largest before S09 and is flagged, not explained by the server.** All three clients show 9
gaps of 130-154 ms (8 above 120 ms) in the same 2.0 s window, 3.1 s to 5.1 s after the scenario clock start (derived:
client `t` 14.41-16.44, 13.38-15.41 and 12.38-14.41 minus each client's `scenario_start`), that is 03:58:53.7Z-03:58:55.7Z.
Every snapshot in the window carries the next 4-tick step (no skipped tick). The LAN-gateway ping reads 11, 15 and 25 ms at
03:58:53.7Z, 03:58:54.7Z and 03:58:55.7Z against 1-2 ms around them (`R/host/lan-ping.txt`), and the game server's timeout
retransmit counter ends the run at 26 against 12 and 2 in the other two S04 runs (`metrics-end.txt`). The other five runs'
ping maxima inside their scenario windows are 2, 3, 2, 7 and 19 ms (`iw3a`: 1 reply at 10 ms or more, no gap above
76.4 ms). `g86d` is untraced, so the server stamps (`handed_us`, `first_sent_us`) cannot be read for it; the reading is
"consistent with" section 2.2 (a LAN ping spike aligned with the gap), not an attribution. No gap in the six runs is
near 250 ms and `snapshots` PASS in all six.

**S04 `combat_effect` (rpg-factory #177, S04 v4).** Expected in 9.8.0 and restated in 9.9.0 and 9.10.0: enemies killed
by the scripted casters, `entity_killed` delta minus `attack_kills` delta, well above `min_damaged` 3 and about 73-76 per
run. Source: `<run>/results.json` assertion `combat` (`measured`).

| Run id | Casts | `entity_killed` delta | `attack_kills` delta | `enemies_killed_by_casters` | `/debug/entities` (INFO): enemies damaged / damaged then gone, sample rate | Against 73-76 |
|---|---|---|---|---|---|---|
| `20261222T035257Z-S04-0z0z` | 143 | 81 | 5 | **76** | 1 / 0, 1.43 Hz | inside |
| `20261222T035513Z-S04-iw3a` | 143 | 82 | 5 | **77** | 2 / 2, 1.55 Hz | **above by 1** |
| `20261222T035735Z-S04-g86d` | 143 | 81 | 6 | **75** | 5 / 2, 1.45 Hz | inside |

The `combat` check reads kills, not the `/debug/entities` HP, and PASSes in all three (grading rule of S04 v4). `iw3a`
reads 77, one above the upper figure of "about 73-76"; this record reports it as above expected, not as a failure: the
expected value is approximate, the check passes and no gate depends on it (follow-up 9). The attempt 5 readings were 74,
75 and 76 (9.9.4). In each run `attacks_received_delta` equals `enemy_attacks_decided_delta` (687, 692 and 705).

**S01 traced (`0ok1`, #178).** `provenance` PASS (`problems` `[]`). `<run>/run.json` `snapshot_trace`: `store: tmpfs`,
path `/tmp/testlab-snapshot-trace.csv`, three files copied by `docker exec` (94 652, 86 895 and 5 904 bytes),
`final_status` rows written 909 / 909 / 60 for the snapshot, delivery and KCP writers, rows dropped 0 / 0 / 0,
`tail_check` consistent for all three.

#### 9.10.5 S09 judged against the pre-registered values

Run `hnio`. Sources are `<run>/results.json`, `<run>/report.md`, `<run>/server/*`, `<run>/host/*` and the other files named.
A row is **met**, **not met**, **above expected** (a stated expected value is exceeded but no gate), or **no reading**. The
rows follow 9.9.5; the base-record values are 6.2 and 6.3 (`2026-12-20-g3-win-soak.md`), 2.1 and 9.10.0.

| Row | Pre-registered value (source) | S09 reading (run `hnio`) | Judgement |
|---|---|---|---|
| Harness verdict | all assertions PASS (base 6.2, 9.10.0) | **15 pass, 0 fail, 0 inconclusive**, 2 info (`host_quiet`, `host_guard`), `counts.INVALID` 0, `qualifications` `[]`, exit 0 | **met** |
| Snapshot max gap per client | about 200 ms; at or below 196.6 ms is the expected reading; above 250 ms fails `snapshots` (2.1) | **182.2 / 185.5 / 221.1 ms** (clients 0 / 1 / 2; `snapshots` assertion) | clients 0 and 1 **met**; client 2 **above expected** (24.5 ms over 196.6 ms) and below the 250 ms gate; `snapshots` PASS. Read in 9.10.6 |
| Gaps over 250 ms, any class | 0 (base 6.3) | **0** in RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN and in ALL-CLIENTS, SINGLE-CLIENT, UNKNOWN (`delivery.md`, `delivery.json`, `COMPLETE`). From the client receive times (derived): gaps above 100 ms 40 / 42 / 43, above 150 ms 9 / 8 / 10, above 200 ms 0 / 0 / 1, above 250 ms 0 / 0 / 0 | **met** |
| Snapshot rate | 15.0 Hz (base 6.3) | 15.0 Hz x3; p99 gap 71.1 / 71.0 / 71.1 ms; 54 085 / 54 071 / 54 050 snapshots, 1 745 / 1 745 / 1 744 keyframes (`results.json` `clients[].net`) | **met** |
| `srtt_ms` level and drift | about 140 ms; last 15 min within +10 ms of the first 15 min on every connection (2.1, base 6.4) | Per connection, mean of the 1 Hz samples of the first and the last 15 min, source `<run>/server/snapshot-trace.csv.kcp.csv.gz` column `srtt_ms` (derived): **137.26 / 136.89 ms** (-0.37), **133.22 / 133.22 ms** (0.00), **136.21 / 135.52 ms** (-0.70) for clients 0 / 1 / 2. Highest value in the hour per connection 183 / 164 / 189 ms. Cross-check from `<run>/server/status.ndjson.gz` `kcp_srtt_max_ms` (highest connection, about 0.78 samples per second, derived): 137.30 ms first 15 min, 136.84 ms last 15 min. Client `rtt_ms` at the end 142 / 139 / 143. `metrics-end.txt` reads avg 160.7 and max 164 ms: that is the last 1 Hz sample, taken inside the final event (event 8 of 9.10.6, srtt 156-164 ms on all three connections in the last two samples), not the level of the hour | **met** (all three drifts within +-0.7 ms). Level 133-137 ms against about 140 expected |
| Server tick | at or above 59.9 Hz (base 6.3) | `min_achieved_hz` **59.84**, `tick_p99_ms_bucket_upper` 1.0 ms (budget 16.67 ms), `tick` PASS (limit 58.8 Hz). From `<run>/server/status.ndjson.gz` (derived): 2 813 samples, mean 60.000 Hz, **4 below 59.9 Hz**: 59.839 Hz at about 04:36:49Z and 04:36:51Z, 59.864 Hz at about 05:12:42Z and 05:12:43Z | `tick` **met** by the check; the 59.9 Hz expected value is **missed by 0.036-0.061 Hz in 4 one-second samples**. Read with 4.2 first (base 6.3): the VM rows holding those seconds (04:37:35Z, 05:13:22Z) read 1-min load 1.67 and 1.19, foreign 23.98 % and 26.76 %, steal 0.010 % and 0.010 % (derived), no flag. No further attribution is made |
| KCP drops and closes | 0 (base 6.3) | `kcp` assertion: dropped 0, sessions closed 0, rejected 0. The server resent 299 segments by timeout (`gameserver_kcp_retransmits_total{kind="timeout"}` 299, fast 0, `metrics-end.txt`; last `kcp.csv` rows 114 / 90 / 98 per connection, 302 in all, read a moment later). 54 093 / 54 078 / 54 057 trace rows `acked`, 2 / 3 / 3 `closed` (derived) | **met**. The retransmits are the mechanism in 9.10.6 |
| Server memory growth | below 2.0 MiB/min (base 6.3) | `memory`: **0.283 MiB/min** (367 samples), 22.4 MiB first, 65.1 MiB last (container 65.11 MiB of 256 MiB at the last sample, `container.ndjson`). Client max used memory 683 952 725 / 677 865 975 / 674 524 807 bytes | **met** |
| Entity stability | growth ratio at most 0.1 (S09 v5) | `entities`: first quarter mean 263.6, last quarter mean 261.3, growth ratio -0.0089. `enemy_budget` max 165 live enemies against budget 300 | **met** |
| Client frame time | p95 well below 33.4 ms, not graded (2.1) | p50 2.5 / 2.5 / 2.5, p95 3.5 / 3.5 / 3.5, p99 4.4 / 4.4 / 4.4 ms; max 14.1 / 12.9 / 10.7 ms; `long_frames` 0; 1 392 308 / 1 464 688 / 1 379 853 frames | **met** (not graded) |
| `render_jumps`, `prediction_snaps` | `render_jumps` 0 local major, 2.0 remote major per client-min; `prediction_snaps` 4.0 unexplained per client-min (S09 v5, base 6.1) | `render_jumps`: local major 0, remote major 1, local minor 0, remote minor 8 (0.006 and 0.044 per client-min against limits 2.0 and 30); 4 492 server teleports and 1 local respawn classed. `prediction_snaps`: unexplained 14 / 23 / 57 = **0.23 / 0.38 / 0.95** per client-min; `entity_lifecycle`: 438 210 removed, 0 lingering, 437 877 reused ids checked, 0 drawn elsewhere | **met** |
| `host_stalls`, client-host-bound rule | a 250 ms frame in 2 or more processes is a host stall; rule (base 5.4): 12 consecutive 5 s samples at 90 % host CPU or a P5 / CPU qualification; not expected to trigger (2.1) | `host_quiet`: `host_stalls` 0, 0 stalls of 30 ms in 2 or more processes, 0 single-process freezes of 1 s. Host CPU in the guard window mean **41.87 %**, max **62.89 %** (728 samples; `host_guard`). Workstation sampler (derived, `host/cpu.csv.gz`, 714 samples at 5 s inside the hour): mean 42.31 %, max 68.0 %; **0 samples at or above 90 %**, so no run of 12. P5 PASS (mean 3.21 % and 3.23 %, `shared_host` false), `qualifications` `[]`. Top processes (`<run>/host/procs-summary.json`): the three players 11.65 % mean and 19.11 % max per process, then `cleanmgr` 2.22 % mean and 4.52 % max over its 49 one-second samples in the top list, then a hardware monitor 1.2 % mean | **met**. Rule **not triggered**; the 42 % mean is the three rendered players. `cleanmgr` (Windows disk cleanup) ran 05:01:42Z-05:02:34Z (derived), 3 min 26 s before the nearest event (05:06:08Z) and with no stall; reported, follow-up 7 |
| `cross_client_convergence` | p95 0.35, max 1.0; a harness PASS is required by base 6.2; with hook C4 present expected PASS or FAIL (9.10.0) | **PASS**: 103 605 439 pairs, p50 0.0, **p95 0.0037, max 0.8877**; 94 736 pairs skipped near a server teleport (window 0.5 s), 0 ticks backwards, 0 client-gap samples; `worst` `[]` (`results.json`; sampling `samples.ndjson` rendered remote positions keyed by `render_tick`, client pairs at the client's 20 Hz) | **met**. The p95 is 1.1 % of its limit; the max is 88.8 % of its limit and is the thinnest margin of the hour. The values are the harness's: the S09 `samples.ndjson` files are not committed, so the pair statistics cannot be recomputed from `R` |
| `provenance`, trace `rows_dropped` per writer | 0 dropped rows and no missing trace file, otherwise INCONCLUSIVE, not PASS (9.8.0 items 2 and 3, 9.10.0) | `provenance` **PASS** (`problems` `[]`, `evidence_files` 69). `snapshot_trace` store **bind** (`estimate_bytes` 65 214 000, free 12 031 795 200). Three files copied at 05:14:57Z in 1 attempt: `snapshot-trace.csv` 18 430 527 bytes, `.delivery.csv` 17 286 666, `.kcp.csv` 1 137 352 (36 854 545 bytes in all, derived). Rows written / dropped: snapshot **162 236 / 0**, delivery **162 236 / 0**, KCP **10 814 / 0**; `tail_check` consistent and `complete_last_line` true for all three; `rows_moved_during_copy` 0 / 0 / 0; `stable` and `quiet` true. The committed gz copies hold the same counts (derived), which equal the sums of the per-connection rows 54 095 + 54 081 + 54 060 and 3 606 + 3 605 + 3 603. `queue_depth` is 0 in every trace row except 7 rows of client 2's connection (depth 1); `dropped_oldest_total` 0 | **met**. #178 and #179 worked. The hour wrote 36.9 MB, more than twice the 16 MiB tmpfs |
| `host_guard` and G5 | no guard fires inside the window (S09 v5); G5 reads a log identity and does not fire (change c, 3) | `fired` `[]`; 752 samples, 728 in the window 04:13:39.845Z-05:14:29.845Z; AnyDesk CPU mean 0.0 % max 0.0 %, baseline 0.0 % / 0.0 % over 24 samples (limit `g3_threshold_pct` 0.5, `policy, unvalidated`). `paths.ad_trace` **not null**, `no_anydesk` null, `errors` `[]`; `ad_trace_excerpt` written, 0 lines since 03:11:42.276Z. `host/anydesk-events.ndjson`: 132 events (trace history) from 2026-12-17T07:12:56.967Z to **2026-12-22T02:39:29.733Z** (a `session_count` of 0, 0), none in the window and none in the 1 h 29 min before the clean-host preflight; `anydesk_outgoing_sessions` lists none, `active_s_in_window` 0.0. `clock_rate`: median 59.992 ticks per harness second over 2 800 valid intervals, `max_window_deviation_pct` 7.44 against `rate_deviation_limit_pct` 5.0 with `sustained_limit_s` 2.0; no event fired, and what the 7.44 reads was not inspected (follow-up 10) | **met**. The G5 path read a log identity and did not fire |
| Preflight, S01, S04 | PASS (base 6.3) | preflight P1-P7 PASS, S01 PASS x2, S04 PASS x3 (9.10.1) | **met** |
| S09 start by 05:05Z (9.10.0 item 5) | S09 started by 05:05Z | harness start 04:08:31Z, 56 min 29 s before the limit; scenario clock 04:14:09.845Z | **met** |
| C4 smoke (9.10.0) | non-null `render_tick` and `render_clock` `binder` in every client, `render_clock_unavailable` null or absent | 295 of 295 rows per client (9.10.3) | **met** |
| Pass rule D4 (base 6.2) | harness PASS, no unexplained gap above 250 ms, no host-guard event during the hour | harness **PASS**, 0 gaps above 250 ms, 0 guard events | **met** |

**What the hour shows.** Three rendered clients ran one hour on the owner workstation against the shared VM over the public
path (srtt about 135 ms), all `completed`. No snapshot gap above 250 ms occurred; the largest was 221.1 ms and the delivery
analysis found nothing to attribute. The rate stayed 15.0 Hz, per-connection srtt moved by at most 0.7 ms between the first
and the last 15 min, the server held 60 Hz (4 one-second samples 0.036-0.061 Hz under 59.9), nothing was dropped or closed,
memory and entity counts were flat, no host stall and no guard event occurred, the host CPU never reached 90 %, the clients
agreed on where every remote entity was at the same render tick (`cross_client_convergence` PASS), and the snapshot trace is
complete (0 rows dropped in the 335 286 rows written, 162 236 + 162 236 + 10 814).

**What the hour does not show.** It is one hour and one run: a second hour is not a replication. It is one game server process
that the harness had recreated about 47 s before the scenario clock (deviation 2), not a long-running warm server. It is the
owner workstation in an announced window, not a "separate clean host" in the sense of #506 (section 7), and it reaches the VM
over Wi-Fi (9.10.6). The VM was shared (7 of the 69 sampler rows that overlap the hour reach the load flag, 9.10.6). Three
clients are not a population: it states no per-server player capacity, and the ceiling stays unknown under ADR-7. Pass rule D4
is a rule about this hour, not about #473 in production traffic.

#### 9.10.6 #473 delivery-trace attribution (base record 6.4 plus 2.2)

**Result: 0 gaps above 250 ms in every class, so there is nothing to attribute by the table of base record 6.4, and
#473 (delivery gaps up to 1.2 s) did not reproduce in this hour.** The largest gap of the hour is 221.1 ms (client 2).

`<run>/delivery.md` and `delivery.json` (schema `rpg.testlab.delivery.v1`, `COMPLETE`, gap limit 250.0 ms, buckets of 300 s,
13 per client, explain fraction 0.5): classes all 0, scopes all 0; per client 54 085 / 54 071 / 54 050 snapshots against
54 095 / 54 081 / 54 060 server rows. Clock fit server write to client receive: 361 of 361 10 s windows accepted for each
client, maximum empirical p95 fit error 4.08 / 3.54 / 5.11 ms; absolute one-way delay is unavailable, so only relative excess
is read. In all 39 buckets: queue depth maximum 0 for clients 0 and 1 and 1 for client 2, dropped 0, queue delay p99 1.73-2.49
ms, server send gap p99 68.1-69.0 ms and maximum 68.1-77.9 ms (against the 66.7 ms tick of a 15 Hz stream), client `wait_snd`
maximum 14, timeout retransmits per client 114 / 90 / 98 over the hour (sum of `kcp_retrans_delta`; derived from
`delivery.json`). The relative excess maximum per client is 128.4 ms (client 0, bucket 4), 124.9 ms (client 1, bucket 12) and
154.8 ms (client 2, bucket 4, the bucket of the 221.1 ms gap), against fit bounds of 2.9, 0.9 and 2.0 ms in those buckets:
the extra delay of the largest gaps arises after the server wrote the snapshot, not before.

**The largest gaps, derived from the client receive times and the server trace.** The gaps at or above 100 ms (125 in all,
40 / 42 / 43 per client) fall into **8 events** (gaps within 1.5 s of each other merged). Five reach 150 ms (events 2, 4, 5,
7, 8). The LAN-gateway ping (section 2.2) is the maximum of the 1 s replies from 1 s before to 1 s after the event; the VM
flags are the base record 4.2 flags on the sampler row whose interval (the previous row to this row, 51-53 s) holds the
event.

| # | Event (UTC, derived) | Clients: max client gap, ms | Server write-to-write gap of that pair, ms | `acked_us` minus `first_sent_us` of the snapshots that ended the gaps, ms | Server timeout retransmits per connection (clients 0 / 1 / 2) in the 1 Hz samples from about 2.5 s before to 3 s after | LAN ping max, ms | VM 4.2 row (load / foreign % / steal %), flag |
|---|---|---|---|---|---|---|---|
| 1 | 04:24:03.629-04:24:03.638 (2 gaps) | 0: 101.4, 2: 101.7 | 67.3 | 172.0-172.3 | +10 / +1 / +4 | 24 | 2.06 / 14.43 / 0.010, **load** (row 04:24:30Z) |
| **2** | **04:33:59.311-04:34:01.772 (36 gaps)** | 0: 182.2, 1: 185.5, 2: 183.5 | 65.4-68.8 | 175.2-254.2 | +4 / +13 / +4 | **29** | 1.41 / 31.23 / 0.010, none (row 04:34:06Z) |
| 3 | 04:35:03.291 (2 gaps) | 1: 103.5, 2: 100.1 | 67.2-67.3 | 170.6-170.7 | +4 / +3 / +3 | 36 | 1.26 / 11.80 / 0.010, none (row 04:35:50Z) |
| **4** | **04:37:43.344 (1 gap)** | 2 only: **221.1** | 67.7 | 291.5 | 0 / 0 / +1 | **2** | 1.85 / 16.93 / 0.010, none (row 04:38:27Z) |
| **5** | **04:39:02.152-04:39:04.057 (24 gaps)** | 0: 164.1, 1: 169.4, 2: 164.7 | 65.4-67.8 | 182.2-266.5 | +13 / +4 / +4 | **40** | 1.47 / 19.61 / 0.010, none (row 04:39:20Z) |
| 6 | 05:06:08.217-05:06:08.225 (3 gaps) | 0: 100.0, 1: 104.4, 2: 102.8 | 65.9-66.6 | 173.9-174.1 | +3 / +3 / +3 | 1 | 1.45 / 16.60 / 0.010, none (row 05:06:22Z) |
| **7** | **05:09:04.858-05:09:07.226 (29 gaps)** | 0: 157.3, 1: 156.9, 2: 158.1 | 65.8-67.9 | 172.2-242.4 | +6 / +7 / +13 | **47** | 1.29 / 15.60 / 0.010, none (row 05:09:52Z) |
| **8** | **05:14:07.506-05:14:09.639 (28 gaps)** | 0: 154.7, 1: 156.5, 2: 157.5 | 64.7-68.1 | 172.9-258.8 | +5 / +4 / +3 | **39** | 1.46 / 15.79 / 0.010, none (row 05:14:14Z) |

The bold rows are the five events that reach 150 ms. The sampler row stamp is taken as the end of its interval
(`R/logs/vm-sampler.sh` reads `/proc/stat` and then stamps the row). The retransmit column counts the rise of
`retrans_timeout_total` between the first and the last `kcp.csv` sample of that window, matched to the event by the server
write time of its first snapshot.

What the table and the files behind it say, in the order of base record 6.4 and section 2.2:

- **Server stamps on time (no SERVER_LATE).** In all 8 events the server wrote the snapshots that bound the gaps 64.7-68.8 ms
  apart (the 15 Hz period is 66.7 ms) while the client received them 100-221 ms apart. Over the whole hour the largest server
  write-to-write interval is 77.9 / 77.7 / 76.3 ms (clients 0 / 1 / 2) and the largest first-send-to-first-send 78.8 / 77.8 /
  76.3 ms. `dropped_oldest_total` is 0 in every trace row, the queue depth reaches 1 in 7 rows of client 2's connection and `kcp_wait_snd` never
  exceeds 14 (all derived from `<run>/server/snapshot-trace.csv.gz` and `.delivery.csv.gz`).
- **The delay sits between the first send and the client's acknowledgement.** The snapshots that ended each gap were
  acknowledged 170-292 ms after their first send, against a median of 139.0 / 135.2 / 137.9 ms over the hour (p99 143.0 /
  139.1 / 142.1 ms), and the server's timeout-retransmit counter of the connection rose by 1 to 13 during the 5.5 s around
  each event (event 4: one connection by 1, the other two by 0). This is the KCP loss-recovery signature, and it is a reading
  about the path between the VM and the client process; it does not separate the VM's outbound path, the public network, the
  home network and the client's NIC. In all, 12 acknowledgements of the hour are above 250 ms (4 / 3 / 5 per connection, the
  largest 291.5 ms) and none of them is a receive gap above 250 ms.
- **Four of the five events at 150 ms or more were seen by all three clients, and the LAN-gateway ping read 29, 40, 47 and 39
  ms** within 1 s of them, against a median of 1 ms (section 2.2 signal). The three processes share one workstation and one
  uplink. Six of the 8 events have a reply of 10 ms or more within 1 s; the two that do not are 04:37:43 (2 ms, the 221.1 ms
  gap) and 05:06:08 (1 ms, three gaps of 100-104 ms). Replies of 10 ms or more are 30 of 3 566 (0.84 %) in the hour and replies of
  20 ms or more are 15 (`R/host/lan-ping.txt`, derived); 9 of the 30 lie within 1.5 s of an event, and 8 of the 15 at 20 ms or
  more, and 7 replies of 20 ms or more (04:34:36, 04:46:05, 04:47:59, 04:50:16, 05:02:25, 05:05:03 and 05:07:20) have no gap
  of 100 ms within 1.5 s. A ping spike is therefore not sufficient for a gap, and a 1 Hz ping can miss a shorter event, but the
  coincidence is far above chance.
- **The spacing repeats attempt 5.** Events 2 and 5 are 302.8 s apart, 5 and 7 are 1 802.7 s apart, 7 and 8 are 302.7 s apart
  (first-gap stamps). In attempt 5 the four 150 ms events at 19:22:35, 19:27:38, 19:57:40 and 20:02:43 were 302.7, 1 803.1 and
  302.3 s apart (9.9.6), within 0.6 s of these spacings, at a different time of day and a different offset into the scenario
  (the hour starts at 04:14:09.8Z here and 19:17:01.6Z there; the first of the four is 1 189 s and 333 s into it). The
  events 1 and 3 (04:24:03 and 04:35:03, 659.7 s apart) match the 659.7 s between the 19:19:40 and 19:30:40 events of 9.9.6 as
  well. That is an observation, not a tested cause: it points at a periodic source outside the game stack, and the harness
  has no sampler that would separate the workstation's link, the router and the ISP. The workstation's adapter counters show the
  **Wi-Fi adapter carried the traffic** (`R/host/net.txt`, derived: 500 201 unicast packets received and 478 513 sent
  between 03:34Z and 06:19Z, against 0 and 0 on the Ethernet adapter and 796 and 790 on the WSL virtual adapter; the same
  pattern in attempt 5, 491 789 and 472 979 against 0 and 0). Follow-up 4.
- **The workstation shows no competing load at those seconds.** Within 3 s of each event the 1 Hz process sampler
  (`<run>/host/procs.ndjson.gz`) shows only the three players, 29-42 % summed, and no other process above 2.7 % (the hardware
  monitor, up to 2.64 %; `Orca` up to 1.71 % in events 5 and 6) (derived). The host CPU does not explain them, which fits the
  base record 6.4 row "client CPU".
- **VM load (4.2).** 69 sampler rows overlap the hour. Steal is at most 0.019 % in all of them, the foreign containers
  8.26-34.18 % of one vCPU (never 50 %), the scratch stack itself 1.50-14.34 %, runner workers 0. **Seven rows reach the load
  flag** (1-min load at 2 vCPUs of 2.04-2.42, at 04:24:30Z, 04:28:52Z, 04:29:44Z, 04:30:37Z, 04:53:17Z, 04:58:31Z and
  04:59:23Z; derived). One of the 8 events lies inside a flagged row (event 1, 04:24:03Z, the 101 ms event). No other event lies in
  or next to a flagged row: the nearest flagged rows are 3 min 22 s (04:30:37Z before event 2) and 6 min 45 s (04:59:23Z before
  event 6) away. The server stamps were on time in every event, so the VM load did not delay the server's writes; whether it
  delayed the VM's receipt of acknowledgements is not measured.
- **The 221.1 ms gap (client 2, 04:37:43.344Z, event 4) is the one that the ping does not explain**, and it has the same shape as
  the 220.1 ms gap of 9.9.6. It is single-client: clients 0 and 1 show no gap above 100 ms within 1 s, and their
  acknowledgements of the same ticks come 135.1-139.3 ms after the first send. On client 2, ticks 87653, 87657 and 87661 reached
  the client 221 061, 146 and 66 microseconds apart (`recv_us` differences, after tick 87649), they were acknowledged 291.5,
  225.1 and 158.6 ms after their first sends, and the connection's `retrans_timeout_total` went from 32 to 33 in the next 1 Hz
  sample while `srtt_ms` stayed at 135 and `rto_ms` at 145 (`<run>/client-2/delivery.csv.gz`,
  `<run>/server/snapshot-trace.csv.delivery.csv.gz` and `.kcp.csv.gz`; derived). That is one lost datagram held back by KCP until
  its timeout retransmit (RTO 145 ms), and three snapshots delivered together afterwards. The cause of that loss is not
  established: the LAN ping at 1 s cadence reads 2 ms, the players sum 29.5-42.0 % and no other process competes. The
  acknowledgement delays of the three snapshots (291.5, 225.1, 158.6 ms) are within 1 ms of those of 9.9.6 (291.4, 224.6, 158.4
  ms). A gap above 250 ms with these readings would have been class KCP or PATH by the table of base record 6.4, never
  SERVER_LATE.
- **Rule status.** No gap exceeds 250 ms, so `analyze --delivery` assigned no class and the rows of base record 6.4 are not
  applied; section 2.2 (a gap above 250 ms with a LAN ping spike and on-time server stamps reads as path, local network) is
  applied here by analogy to the 150-185 ms events and is stated as "consistent with", not as an attribution.

**Did #473 reproduce?** No: the largest gap is 221.1 ms against the 1.2 s of #473 and the 250 ms gate, with the server on time in
every event. The base-record decision rule for "not reproduced" (6.4) needs no gap above 250 ms (met), `srtt_ms` within +10 ms on
every connection (met: -0.70, -0.37 and 0.00 ms) and a valid PASS (met: harness PASS, `provenance` PASS, no INVALID, no
guard event, trace complete). All three hold, so this record states **"not reproduced" for this hour on this path**. It does
not state that #473 is fixed or closed: the closing decision stays with the owner (section 7, base record section 10), and
section 7 requires the G3 status text to say that this is the owner workstation in an announced window and not a "separate clean
host" in the sense of #506.

#### 9.10.7 Which readings count, and the net effect

- **INVALID: none.** `counts.INVALID` is 0 and `qualifications` is empty in all seven `results.json`; `host_guard` `fired` is `[]`
  in all seven. No run is excluded as INVALID, so the INVALID-is-not-FAIL rule (base record 6.2) removes no reading.
- **Preflight (counted), S01 untraced, S01 traced and S04 x3 count as PASS.** Together with the S09 clean-host preflight they meet
  the order of 9.10.0 item 2, so S09 was entitled to start. The C4 smoke counts only as the hook C4 check of 9.10.0; it is not
  step 2a and none of its readings is used for a gate.
- **The S09 run `hnio` counts as PASS:** 15 of 15 assertions PASS, the trace is complete (`provenance` PASS), and D4 holds on all
  three parts. Its readings in 9.10.5 are quoted as readings of a valid one-hour run on the pre-registered path. Where a stated
  expected value is not met (client 2's 221.1 ms against 196.6 ms, the 59.9 Hz tick samples) the row says so and no verdict
  is changed by it: both are inside the gates of the check.
- **Net effect on the gates:** S09 PASS is the rendered-client S09 that G3 asks for (section 7), pass rule D4 is met, and #473 did
  not reproduce (9.10.6, "not reproduced" for this hour on this path). This record does not close G3 or #473: closing is the
  owner's decision, the G3 status must carry the limits of 9.10.5 ("What the hour does not show"), and no per-server player
  capacity follows from it. No pre-registered value, threshold or guard changed. The G3 and #473 write-back
  (`READINESS-GATES.md`, the issue) is the task lead's step and quotes 9.10.1 and 9.10.6.

#### 9.10.8 Deviations

1. **Unity hung on exit after the validate step and was killed by PID.** `T build-client` printed "step validate failed (exit
   1)" and returned without the player step (`R/logs/build-client.out`); the validate log itself ends `[TestLabScene] VALIDATE
   PASS`. The player step ran by `R/logs/build_player.py` (the kept build script with the new output directory) and returned
   `Build Finished, Result: Success`. The same hang occurred for the kept `f3cf87fc` build. The build is recorded in
   `R/logs/testlab-build.json` with a `note` that says so.
2. **The bind trace store recreated the game server after the clean-host P6 had passed** (the attempt 5 deviation 2 again,
   rpg-factory #179 behaviour, follow-up 2 of 9.9.10 not yet fixed). P6 read the game server up 805 s at 04:11:31Z; at
   04:11:46Z-04:13:43Z the harness applied the bind trace store (`stack.sh --scratch up --no-build` 78.3 s, `rpgs-gameserver`
   stopped and recreated, "fresh world for this scenario"; the other five containers kept running), so the soak ran on a game
   server that was about 47 s old at the scenario clock, not one that P6 had measured. It is not a guard bypass and the wait of
   9.10.0 item 3 was kept to the letter, but the intent of P6 (a warm stack) does not hold for the process that was measured. What
   this changes is bounded: the 22.4 MiB first memory sample is a young process, the `memory` slope of 0.283 MiB/min is measured
   over the whole hour, and neither the srtt of the first 15 min nor any of the four tick samples below 59.9 Hz (at 04:36 and
   05:12) lies in the young-process minutes. Follow-up 2.
3. **The post-run analysis took about 64 min** (05:14:57Z-06:19:23Z), against about 50 min in attempt 5, for 54 085 / 54 071 /
   54 050 snapshots and about 1.4 million frames per client. It fit the 210 min window (harness result 50 min 37 s before the end
   07:10Z); the hold expiry 07:40Z was not reached. The cause was not inspected. Follow-up 3.
4. **Step 5b ran after teardown, not before it as section 4 orders.** 9.10.0 item 4 allows it: the analysis reads local files
   only. The trace files had been fetched by the harness at 05:14:57Z, `T stack down` ran at 06:19:56Z and `analyze --delivery`
   at 06:20:41Z-06:21:31Z.
5. **The pre-registration time.** 9.10.0 says "written at about 03:35Z"; the commit `1b8cd25c` is 03:32Z. Both are before the C4
   smoke (03:34:29Z) and before any data of attempt 6; nothing in the record depends on the difference.
6. **Temporary TCP 22 rule (against section 2f, as 9.10.0 item 6 stated).** The run lead added the rule (description
   `temp-g3a6-owner-ws-ssh`) for this attempt and revoked it after the teardown report. No file in `R/` records its add or revoke
   and no address is written anywhere, so this record cannot state the revoke; it rests on the run lead's report. The UDP 9300
   rule of section 2f (`temp-g3-owner-ws`) was added 03:33:31Z and revoked 06:20:21Z, 0 left.
7. **AnyDesk residents were present during the C4 smoke.** The smoke ran 03:34:29Z-03:36:30Z with 3 AnyDesk resident processes
   at 0.0-0.078 % CPU (`axsr` `host/guard.ndjson`, `host_guard` mean 0.024 %, max 0.078 %, below the 0.5 % G3 threshold, nothing
   fired). The run lead stopped AnyDesk by PID after the smoke (9.10.0 item 7 requires it before step 1) and the task lead read
   0 AnyDesk processes at 03:37:10Z. In the six counted runs the guard saw no AnyDesk process (`"ad"` empty in every `guard.ndjson`
   row). The run lead restarted AnyDesk after the teardown report. `ad.trace` was not touched.
8. **Step 0a load condition replaced** as 9.10.0 item 1 states: the 1-min load (1.15 at 03:32:29Z) was read and did not hold the
   start. VM load is judged with the base record 4.2 flags (9.10.6).
9. **Dirty trees and evidence copy.** Client `client_dirty: true` (as 9.10.0 and section 4 state); server `repos.server.dirty:
   true` in all seven `<run>/run.json` although the clone had 0 dirty paths at step 0b and after `stack down`. The nine S09 client
   files `frames.csv`, `render.csv` and `samples.ndjson` (4.19 GB) are not committed; their sha256 and sizes are in
   `R/logs/excluded-originals.sha256`. The S09 readings that come from them are harness-graded and cannot be recomputed from `R`
   (`R/README.md`). Files above 500 KB were gzipped after scrubbing, screenshots and `ad-trace-excerpt.txt` are not committed, the
   Orca worker inventory behind P3 is not committed, and `R/preflight/preflight.json` and the S09 `host/preflight.json.gz` were
   reduced to their non-SETTLED P3 row (2 104 and 2 101 rows omitted). The regex literals of `logs/collect6.py` that named the
   Windows user, the host, a key file and the VM login user are placeholders in the committed copy. The run manifests' hashes do
   not match the committed copies; `R/SHA256SUMS` is the integrity record of the committed copies. Text files were converted from
   CRLF to LF.
10. **Time sources.** `<run>/orchestrator.log` and `R/logs/*.log` stamp the workstation's local time (UTC+7); this section uses the
    converted times and the stamps of the sampler, preflight and result files.
11. **Agents (P3).** `--allow-agent` named only this task worktree; the sub-sessions that wrote this section were dispatched after
    teardown (9.10.0 item 8), so none was a working agent during a timed step.
12. **No guard, check or pass rule** was edited, skipped or relaxed.

#### 9.10.9 Cleanup and budget

Deploy hold released (06:20:18Z, `R/hold/hold-clear.txt`; both paths absent), UDP 9300 rule revoked (06:20:21Z, 0
`temp-g3-owner-ws` left, `R/hold/udp-rule-revoke.txt`), scratch stack torn down (`stack down` exit 0 at 06:19:56Z,
`R/logs/stack-down.log`; 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers and an empty bind trace directory per the run notes, which
are not committed files), the VM clone, its sampler output directory and the bind trace directory removed, and the VM sampler
(stopped 06:19:40Z, last row 06:18:53Z, files copied before the stack went down) and the workstation samplers (06:20:22Z, by PID)
stopped. `R/vm/stack-containers.txt` shows the six scratch containers at the end (game server up 2 hours, the others 3 hours).
The temporary TCP 22 rule was the run lead's to revoke (deviation 6). **Budget: 0 USD.** Workstation and VM held 03:32:29Z-06:20:22Z
(2 h 47 min 53 s, against the 210 min window of `03:40Z 210min`).

Readings while held (attribution context only; the hour itself is in 9.10.5):

- Workstation, `R/host/cpu.csv.gz`: 1 976 total-CPU samples 03:34:25Z-06:20:21Z, mean 20.19 %, max 68.5 %; inside the hour 714
  samples, mean 42.31 %, max 68.0 %. `MsMpEng` mean 0.0 %, max 0.0 % in the hour; the player processes 11.66 % mean and 16.5 % max
  per process in the 5 s sampler (derived). `R/host/net.txt` (165 snapshots): `netstat -s -p udp` Receive Errors 0 in every snapshot
  (Datagrams Received 715 706 to 1 102 230); `ReceivedDiscardedPackets`, `ReceivedPacketErrors`, `OutboundDiscardedPackets` and
  `OutboundPacketErrors` 0 on every adapter in every snapshot (495 adapter blocks; derived).
- LAN-gateway ping, `R/host/lan-ping.txt`, 03:34:25Z-06:20:22Z (gateway address not written): 9 859 replies, 0 timeouts, 0 errors,
  median 1 ms, mean 1.67 ms, max 86 ms at 05:46:25Z (after the hour, during the post-run analysis), 110 replies at 10 ms or more, 60 at 20
  ms or more, 37 at 30 ms or more. Inside the hour: 3 566 replies, 0 timeouts, median 1 ms, mean 1.64 ms, max 47 ms (05:09:04Z), 30
  at 10 ms or more, 15 at 20 ms or more, 7 at 30 ms or more (derived).
- VM, `R/vm/vm-foreign-load.csv`, 191 rows 03:32:58Z-06:18:53Z, one per 51-53 s. `steal_pct` is empty in every row (same sampler bug
  as attempts 1, 3, 4 and 5); steal is computed from `d_steal` over the sum of the `d_*` columns: max 0.019 %. 1-min load 0.75-3.21 over
  the 191 rows; foreign containers up to 49.19 % of one vCPU summed; the scratch stack 1.5-14.3 % inside the hour; 0 runner workers
  in every row. Against the base record 4.2 flags: steal never reaches 2 %, foreign never 50 %, and 25 rows reach the load flag (7 of
  them inside the hour, 9.10.6). `R/vm/udp-vm.txt`: `InDatagrams` 25 069 296 to 25 071 517 (+2 221, far below the snapshot count of the
  hour, so this host counter does not see the game port), `InErrors` 5 to 5 and `RcvbufErrors` 5 to 5; `R/vm/nic-vm.txt`: 0 errors and 0
  dropped, receive and transmit, on `enp39s0` in all 191 snapshots.

#### 9.10.10 Follow-ups

1. **G3 and #473.** The write-back is the task lead's step and quotes 9.10.1 and 9.10.6: S09 PASS, D4 met, 0 gaps above 250 ms,
   #473 not reproduced in this hour on this path, with the limits of 9.10.5. Closing #473 and G3 is the owner's decision and is not
   made by this record.
2. **rpg-factory: apply the bind trace store before the clean-host P6, or re-read P6 after it** (deviation 2; the same defect as
   follow-up 2 of 9.9.10, now seen in two attempts). The recreated game server is not the process P6 measured. File it with #179's
   follow-ups; this record does not file it.
3. **rpg-factory: the post-run analysis duration.** About 64 min for one hour with three clients (deviation 3), up from about 50 min.
   The window of a repeat needs it budgeted (210 min fit with 50 min to spare), or the analysis needs a profile.
4. **Local network on this path.** Four of the five events at 150 ms or more line up with LAN-gateway ping spikes of 29-47 ms and with
   timeout retransmits on all three connections at once; the fifth, the 221.1 ms gap on client 2, is not explained by the ping (9.10.6).
   The event spacing of 303 s and 1 803 s repeats attempt 5, and the Wi-Fi adapter is the only one that carried traffic in both
   attempts. A wired connection or another uplink for a repeat, or a sampler that records the Wi-Fi link (signal, scan and roam
   events) next to the ping, is an owner choice; it is not a change to any pre-registered value, and it would show whether the periodic
   events are a property of the link.
5. **`repos.server.dirty: true`.** Find out what the harness sees as dirty in the VM clone after `stack up` so that provenance can show a
   clean server tree; today it shows `dirty` in every run although the clone has 0 dirty paths before and after.
6. **VM sampler.** `steal_pct` is still empty (attempts 1, 3, 4, 5 and 6); the 1-min load flag of the base record 4.2 is reached on 25 of
   191 rows with no runner worker, so the flag says little about this VM. The step 0a load condition stays replaced by the 4.2 bucket flags.
7. **Quiet-host list.** `cleanmgr` (Windows disk cleanup) ran for 52 s inside the hour (05:01:42Z-05:02:34Z, up to 4.52 % of host CPU); it
   caused no stall and no event, but it is not on the section 5 do-not list. Disabling the scheduled disk cleanup or Storage Sense for the
   window is an owner choice. AnyDesk residents were present during the smoke only (deviation 7); the run lead's stop before step 1 worked.
8. **Player build.** The Unity hang on exit after a passing validate (deviation 1) needs the engineering side's fix so that
   `testlab build-client` runs the player step without a manual script; `client_dirty` stays true until the reserialized assets are
   committed or reverted.
9. **S04 `combat_effect` range.** Six readings now exist (74, 75, 76 in attempt 5; 76, 77, 75 here). A future pre-registration may state
   74-77 or "about 75"; this record does not change 9.8.0.
10. **G5 `clock_rate`.** `max_window_deviation_pct` read 7.44 (attempt 5: 8.5) against the limit 5.0 with no event fired. What the window
    reads was not inspected in either attempt; one look at `host/guard-summary.json` `clock_rate` and the 1 Hz `status.ndjson` would say
    whether it is a sampling artefact.
11. **A second hour.** One PASS is one hour. A replication on the same build, ideally on a wired link and a server process that P6 actually
    measured (follow-up 2), is what would move the statement from "not reproduced in this hour" towards a rate. It needs its own
    pre-registration.
