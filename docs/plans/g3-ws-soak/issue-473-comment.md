## G3 option C, attempt 6 (2026-12-22): the one-hour rendered-client S09 PASSED, #473 did not reproduce in this hour

Attempt 6 of the rendered-client soak for this issue ran on the owner workstation (hardware GPU) against a scratch stack of develop `2daf9cc7` on the cloud test VM, in an announced `03:40Z 210min` window, with testlab rpg-factory `c706d263` and player build `4e5465cd` (hook C4, client PR #193). It was pre-registered before any data existed. **The host was the owner workstation, not a separate clean host as #506 asks for.**

### Every gate before S09 PASSED, then S09 PASSED

| Gate | Result | Run id |
|---|---|---|
| C4 smoke (not counted) | PASS; `render_tick` non-null in 295 of 295 rows per client | `20261222T033429Z-S01-axsr` |
| Preflight P1-P7 (P3 measured), counted | PASS, all seven rows | `loadtest/results/2026-12-22-g3-owc6-2daf9cc/preflight/preflight.json` |
| S01 untraced | PASS (13 pass, 0 fail) | `20261222T034820Z-S01-6l5s` |
| S01 traced | PASS; `provenance` PASS, 0 trace rows dropped | `20261222T035016Z-S01-0ok1` |
| S04, run 1 of 3 | PASS (`combat_effect`: 76 enemies killed by the casters) | `20261222T035257Z-S04-0z0z` |
| S04, run 2 of 3 | PASS (77, one above the approximate 73-76; reported, not a failure) | `20261222T035513Z-S04-iw3a` |
| S04, run 3 of 3 | PASS (75) | `20261222T035735Z-S04-g86d` |
| S09 clean-host preflight P1-P6 | PASS | `20261222T040831Z-S09-hnio` |
| **S09, one hour, 3 rendered clients** | **PASS** (15 pass, 0 fail, 0 inconclusive, 2 info) | `20261222T040831Z-S09-hnio` |

Pass rule D4 (harness PASS, no unexplained gap above 250 ms, no host-guard event) is **met**.

Readings of `hnio`:

- Snapshot max gap per client 182.2 / 185.5 / 221.1 ms. The gate is 250 ms; client 2 is above the 196.6 ms expected value and below the gate.
- **0 gaps above 250 ms in every delivery class and scope** (`delivery.md`, `delivery.json`, `analyze --delivery` COMPLETE).
- Snapshot rate 15.0 Hz on all three clients.
- Per-connection `srtt_ms`, last 15 min against first 15 min: -0.37, 0.00 and -0.70 ms (limit +10 ms); level 133-137 ms.
- Minimum tick 59.84 Hz (check limit 58.8 Hz); 4 of 2 813 one-second samples read below the 59.9 Hz expected value, by 0.036-0.061 Hz.
- KCP dropped, closed and rejected 0; server memory growth 0.283 MiB/min (limit 2.0); entity count flat.
- `host_stalls` 0; host guard fired 0 times; host CPU mean 41.9 %, max 62.9 %; the AnyDesk guard path read a log identity and did not fire.
- `provenance` PASS: 335 286 trace rows written, 0 dropped.
- **`cross_client_convergence` PASS**: 103 605 439 pairs, p95 0.0037 against the limit 0.35, max 0.8877 against 1.0. The attempt 5 INCONCLUSIVE on this check is resolved by hook C4. The max is the thinnest margin of the hour (88.8 % of its limit).

### What this says about #473

#473 **did not reproduce in this hour on this path**. The largest gap is 221.1 ms against the 1.2 s reported here, and no gap exceeds 250 ms. The base record 6.4 rule for "not reproduced" needs three things, and all three hold: no gap above 250 ms, `srtt_ms` within +10 ms on every connection, and a valid PASS.

The delivery trace found 8 events with gaps of 100 ms or more, five of them 150 ms or more. In all eight the server wrote the bounding snapshots 64.7-68.8 ms apart (no SERVER_LATE, nothing dropped). The extra delay arose after the server wrote: the snapshot that ended each gap was acknowledged 170-292 ms after its first send, against a median of about 135-139 ms. Four of the five events of 150 ms or more were seen by all three clients, and the workstation's LAN-gateway ping read 29, 40, 47 and 39 ms within one second of them (median 1 ms). That is **consistent with** the path or the local network. It is not an attribution. The 221.1 ms gap (client 2 only) is one lost datagram held back by KCP until its timeout retransmit; the ping read 2 ms, and the cause of that loss is not established. The spacing of the 150 ms events repeats the one seen in attempt 5, which points at a periodic source outside the game stack.

### Qualifications

- One hour and one run, not a replication.
- The owner workstation in an announced window, reaching the VM over Wi-Fi. This is **not** the separate clean host that #506 tracks (and #507, blocked on #506).
- The harness recreated the game server (bind trace store of rpg-factory #179) about 47 s before the scenario clock, after the clean-host P6 had passed, so the measured process was not the one P6 read.
- The shared VM reached the 1-min load flag on 7 of 69 sampler rows inside the hour; the server stamps were on time in every event.
- Three clients are not a population. No per-server player capacity and no one-way-latency claim follows (ADR-7).
- Pass rule D4 is a rule about this hour, not about #473 in production traffic.

### State and next step

The deploy hold is released, the temporary UDP 9300 rule is revoked (0 left), the scratch stack is down, and the temporary TCP 22 rule was revoked by the run lead. Cost: 0 USD. No threshold, guard, check or pass rule was edited, skipped or relaxed.

**This is evidence for closing, not a closure.** The record does not close #473 or G3. Closing both is an owner decision, taking into account that the host was the owner workstation and not the #506 clean host. Until the owner decides, this issue stays open. Follow-ups for rpg-factory are listed in the record (apply the bind trace store before the clean-host P6, budget about 64 min of post-run analysis in the window, `repos.server.dirty` true in every run); the record does not file them.

Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` section 9.10. Raw evidence: `backend/loadtest/results/2026-12-22-g3-owc6-2daf9cc/`. Gate status: `backend/docs/READINESS-GATES.md` G3.
