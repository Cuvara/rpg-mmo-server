## G3 option C, attempts 4 and 5 (2026-12-21): the one-hour soak ran, INCONCLUSIVE on one check, no gap above 250 ms, #473 stays open

Attempts 4 and 5 of the rendered-client soak for this issue ran on the owner workstation (hardware GPU) against a scratch stack of develop `5a4eea26` on the cloud test VM, in announced 150 min windows. **The host was the owner workstation, not a separate clean host as #506 asks for.** Attempt 4 used testlab rpg-factory `4f42c023`; attempt 5 used `c706d263`. Player build `f3cf87fc`.

### Attempt 4: BLOCKED at preflight P6, no run id

P1-P5 and P7 PASSED. P6 (stack warm) FAILED on a testlab defect, not on the stack: the `docker inspect` template of `stack_uptime` errors for a container without a healthcheck, the error was discarded, and both running scratch containers read as missing (rpg-factory #181). The order stops at a preflight FAIL, so no S01, S04 or S09 ran and no run id exists. Fixed by rpg-factory PR #182 (`c706d263`). Nothing in attempt 4 is a scenario reading.

### Attempt 5: every gate before S09 PASSED, the one-hour S09 is INCONCLUSIVE

| Gate | Result | Run id |
|---|---|---|
| Preflight P1-P7 (P3 measured), counted | PASS, all seven rows | `loadtest/results/2026-12-21-g3-owc5-5a4eea2/preflight/preflight.json` |
| S01 untraced | PASS (13 pass, 0 fail) | `20261221T185035Z-S01-48u6` |
| S01 traced | PASS; `provenance` PASS, 0 trace rows dropped | `20261221T185256Z-S01-xqbc` |
| S04, run 1 of 3 | PASS (`combat_effect`: 74 enemies killed by the casters) | `20261221T185541Z-S04-pakw` |
| S04, run 2 of 3 | PASS (75) | `20261221T185758Z-S04-3pyn` |
| S04, run 3 of 3 | PASS (76) | `20261221T190019Z-S04-50jz` |
| S09 clean-host preflight P1-P6 | PASS | `20261221T191118Z-S09-see7` |
| **S09, one hour, 3 rendered clients** | **INCONCLUSIVE** (14 pass, 0 fail, 1 inconclusive, 2 info) | `20261221T191118Z-S09-see7` |

The one INCONCLUSIVE is `cross_client_convergence`: the player build `f3cf87fc` has no hook C4, so there are no `render_tick` samples. Pass rule D4 needs a harness PASS, so **D4 is not met** and the run is not upgraded.

Readings of `see7` against the pre-registered values:

- Snapshot max gap per client 220.1 / 183.7 / 166.9 ms. The gate is 250 ms; client 0 is above the 196.6 ms expected value and below the gate.
- **0 gaps above 250 ms in every delivery class and scope** (`delivery.md`, `delivery.json`, `analyze --delivery` COMPLETE).
- Snapshot rate 15.0 Hz on all three clients.
- Per-connection `srtt_ms`, last 15 min against first 15 min: -0.73, +0.90 and -1.24 ms (limit +10 ms); level 133-138 ms.
- Minimum tick 59.85 Hz (check limit 58.8 Hz); 4 of 2 794 one-second samples read below the 59.9 Hz expected value, by 0.004-0.048 Hz.
- KCP dropped, closed and rejected 0; server memory growth 0.275 MiB/min (limit 2.0); entity count flat.
- `host_stalls` 0; host guard fired 0 times; the AnyDesk guard path read a log identity and did not fire.
- `provenance` PASS: 335 290 trace rows written, 0 dropped.

### What this says about #473

#473 did not reproduce in this hour: the largest gap is 220.1 ms against the 1.2 s reported here, and the server wrote on time in every event. The base record 6.4 rule for "not reproduced" needs a valid PASS, so the record says "did not reproduce in this hour", not "not reproduced".

The delivery trace found 10 events with gaps of 100 ms or more, five of them 150 ms or more. In all ten the server wrote the two bounding snapshots 64.8-67.6 ms apart (no SERVER_LATE, queue depth 0, nothing dropped). The extra delay arose after the server wrote: the snapshot that ended each gap was acknowledged 171-291 ms after its first send, against 135-140 ms in quiet seconds, with 1 to 12 timeout retransmits on the connection. Four of the five events of 150 ms or more were seen by all three clients, and the workstation's LAN-gateway ping read 26, 71, 55 and 105 ms within one second of those four (median 1 ms). That is **consistent with** the path or the local network. It is not an attribution. The 220.1 ms gap (client 0 only) is one lost datagram held back by KCP until its timeout retransmit, and the cause of that loss is not established.

Qualifications: one run, not a replication. The harness recreated the game server about 45 s before the clients entered (the bind trace store of rpg-factory #179, working as designed), after the clean-host P6 had passed. The shared VM reached the 1-min load flag on 8 of 69 sampler rows inside the hour. The post-run analysis took about 50 min. No capacity or one-way-latency claim is made.

### State and next step

The deploy hold is released, the temporary UDP 9300 rule is revoked, and the scratch stack is down. Cost: 0 USD. No threshold, guard, check or pass rule was edited, skipped or relaxed.

**Evidence for closing does not yet meet the gate:** no gap above 250 ms occurred, but there is no valid PASS. This issue stays open. The next step is a repeat with a player build that writes `render_tick` (hook C4), with a new pre-registration committed before its preflight and an owner window. Follow-ups for rpg-factory are listed in the record (apply the bind trace store before the clean-host P6, budget the post-run analysis time, `repos.server.dirty` true in every run). Closing #473 and G3 is an owner decision.

Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` sections 9.8 and 9.9. Gate status: `backend/docs/READINESS-GATES.md` G3.
