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
