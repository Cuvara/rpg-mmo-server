# Readiness gates — provisional engineering gates for the gameplay-development phase

**Status: PROVISIONAL.** Written 2026-10-24 from audit finding A4 OE-01 / OE-02 / OE-05
(baseline `cc7884f`). Every number below is either quoted from a named source or labelled
as an assumption. Nothing here is a validated target and **nothing here is a capacity
ceiling**.

**This file never states a players-per-server figure.** ADR-7 and `CORE-BASELINE-V1.md` §2/§4
record that the per-server tick ceiling is unknown (#205): the load generator shares the
host with the server under test, and tick p99 swung 3.3x with host load. The old 150 and
~93 figures are stale. A capacity number appears in this project only after an
independent-host bracketed sweep, with the run id beside it.

Since 2026-12-14 a separate-host bracketed sweep exists for **one container shape** (load run
I1, G1 below: 1-vCPU quota, 256 MiB, on a host shared with other stacks, synthetic bots). It
gives tick p99 per level and a pass/fail bracket against the G1 thresholds. It is **not** a
players-per-server figure (ADR-7): the bracket bounds that container, not the server code.

How to read the tables:

- **Source** — where the value comes from, or `ASSUMPTION` when nobody has measured it.
- **Instrument** — the thing that produces the reading. A gate with no instrument is a wish.
- **HUMAN DECISION** rows are open on purpose. Each carries a proposed default and why. The
  default is a starting point for the decision, not the decision.
- Read the instrument's **summary counters**, not its exit code (`MEASUREMENT.md` §1): a run
  that sampled nothing exits 0.
- A gate result is only valid with its **qualifications**: host load, whether the load
  generator was co-located, and the run id. A shared-host run can support "no defect seen at
  this scale", never "capacity".

---

## 1. Gates

### G1. Server tick

| | |
|---|---|
| Gate | Base-tick p99 `<` proposed profile budget fraction of `1 / SIM_CRITICAL_HZ`, **and** zero sustained overruns at steady state |
| Budget | `1 / SIM_CRITICAL_HZ`. At the 60 Hz default that is **16.67 ms**. The 66.67 ms figure is the *world* interval (15 Hz) and governs snapshot cadence, not the base tick. `BENCHMARK.md` Part XIII (item 30) records the harness grading a 60 Hz server against 66.67 ms. |
| Source | ADR-7 acceptance table, `ARCHITECTURE-DECISIONS.md:766-770`: p99 `<` half the budget "for GC and spikes", overruns zero at steady state. Base-tick vs world-interval budget: `BENCHMARK.md:2495-2515` (Part XIII item 30). The "half the budget" fraction is ADR-7's; applying it to the 60 Hz base tick (8.33 ms) is the A4 OE-01 proposal and is **ASSUMPTION**. |
| Instrument | `gameserver_tick_duration_seconds` (histogram) and `gameserver.tick.overruns` (counter) on the game server metrics endpoint; `/status` `tick_rate`. Testlab `server_tick` check (`p99_budget_ratio` 1.0 = the whole `1 / SIM_CRITICAL_HZ`, `min_rate_ratio` 0.98). `backend/loadtest` for the sweep. |
| Valid only when | Load generator on a **separate host** from the server. A co-located run is a lower bound of unknown tightness. |
| Why the shared-host readings are not valid | Generator co-located: tick p99 67.4-70.8 ms quiet vs 224.7-240.6 ms with a deploy sharing the host, a 3.3x swing (`ARCHITECTURE-DECISIONS.md:581-583`, `:640`; `CORE-BASELINE-V1.md` §4). |
| Separate-host reading (2026-12-09) | Load run D1, generator on its own EC2 host in the server's subnet, server `develop@6b52a5b` in a 1-vCPU container, sealed, enemy AI on, one run per level: `d1-20261209-r2-p025` p99 0.95 ms PASS, `d1-20261209-r2-p050` 2.19 ms PASS (1 overrun since restart, not placed in the window), `d1-20261209-r2-p100` 4.72 ms PASS, `d1-20261209-r2-p200` 21.64 ms FAIL (64 overruns; container CFS-throttled in 347 of 865 periods, so quota-bound). Control `d1-20261209-c0-idle`. Not reproducible (one run per level) and not a ceiling. Write-up: `docs/measurements/2026-12-09-load-d1.md`. |
| Separate-host reading (2026-12-14, I1) | Load run I1: three runs per level and a bracket, generator on its own EC2 host (`i-06c39713c4bc8202d`, c7i-flex.large, same VPC and AZ as the server, stopped afterwards), server `develop@7f3ded9` (image `sha256:b3c15686…953`) in the stack's 1-vCPU / 256 MiB container, sealed, Protobuf, `-movement cluster` with 300 enemies, `-join direct`, `GAMESERVER_CAPACITY=450` for the session only. Per level: median base-tick p99 (min-max of three), overruns in the 60 s window, verdict at 8.33 ms (proposed, ASSUMPTION) / 16.67 ms (full budget). **25** `i1-20261210-p025-r1..r3`: 0.99 (0.99-1.48) ms, 0 overruns, PASS / PASS. **50** `i1-20261210-p050-r1..r3`: 2.42 (2.40-2.44) ms, 0, PASS / PASS. **100** `i1-20261210-p100-r1..r3`: 7.36 (6.57-7.90) ms, 0-2 (isolated), PASS / PASS. **125** `i1-20261210-p125-r1..r3`: 9.37 (8.88-9.54) ms, 2-6, FAIL / PASS. **150** `i1-20261210-p150-r1..r3`: 18.38 (16.94-19.13) ms, 14-21 (sustained), FAIL / FAIL. **200** `i1-20261210-p200-r1..r3`: 24.05 (23.98-24.41) ms, 71-83 (sustained), FAIL / FAIL, container CFS-throttled in 48.3% of periods (46.1-51.5%), so quota-bound. No level was mixed (all three runs of each level agreed). **Bracket:** at 8.33 ms last passing level 100, first failing 125; at 16.67 ms last passing 125, first failing 150. Controls `i1-20261210-c0-idle-r1` and `i1-20261210-c0-idle-r2` (same build, generator idle, start and end of the session): every tick in the first bucket (`<= 0.5 ms`), 60.00 Hz, container CPU 0.90 / 0.95%. The drift check failed on `load1` only (+0.60, bound ±0.3), attributed to the lag of that 1-minute average and not to host drift (host busy +1.5 points, steal 0, same tick bucket). Generator not the bottleneck: its median CPU was at most 53% of 2 vCPU (52.5% at 200 players) with steal at most 1%, below the record's 70% limit. The overrun counter is proven live (non-zero from 100 players up), so the zeros at 25 and 50 are results. Not run: 175 (the 3.7 rule selected only 125 after 150 failed both gates), 300 and 400 (not selected, 200 failed). **Not attributed:** the 100-player p99 is above D1's single 4.72 ms (`d1-20261209-r2-p100`) in all three runs; the engine-hooks build change, host contention and D1 being one run cannot be separated without an A/B of the two images. Control host busy was 16.0 / 17.5%, higher than expected. Write-up: `docs/measurements/2026-12-10-load-i1.md` (§8 gate readings, §9 limits); raw evidence `backend/loadtest/results/2026-12-10-develop-7f3ded9-load-i1/`. |
| Status | **A bracketed separate-host reading now exists for one container shape (I1, 2026-12-14); it is not a capacity.** What is valid: tick p99 and overruns per level on a 1-vCPU / 256 MiB container, three runs each, with controls, on a generator host that was not the bottleneck; the bracket 100 / 125 (8.33 ms) and 125 / 150 (16.67 ms); the finding that 200 players is CFS-quota-bound on this container. What is **still not**: a players-per-server figure (the bracket bounds this container shape, not the code; above about 45% container CPU the histogram includes GC pauses, throttling and host scheduling delay, and no arm separates them); a dedicated server host (the VM also ran the rpg-tc stack, studio-hub and the monitoring stack); more than one container shape or CPU quota; real gameplay (bots never attack, no death, respawn, projectiles or loot); the 100-player change against D1 (not attributed); the 8.33 ms threshold (still ASSUMPTION). Earlier D1 (2026-12-09) was one run per level. Earlier lab runs are shared-host smoke points, not capacity: X12 `20261023T133245Z-S07-h82e` (25 bots, host load 6->51%) and `20261023T133425Z-S07P-3vnr` (25 bots, 10->23%), both PASS at server `cc7884f1`, client `d70e854` (`reports/completion/X12-LAB-FINAL.md` rows S07/S07P; reports live outside this repo). T62 25-bot sweeps ran at 55-71% host load (`reports/T62-LAB-GATE.md`). |

### G2. Per-client downstream bandwidth

| | |
|---|---|
| Gate | `< 50 KB/s` per client at the declared entity mix |
| Source | ADR-7 acceptance table (mobile-network assumption). |
| Instrument | `snapshot_bytes` on `/status`; `backend/loadtest` per-client downlink. Predictive model from `CORE-BASELINE-V1.md` §2: `KB/s = AOI population x 24.9 B x SIM_WORLD_HZ / 1000`. |
| Evidence | BENCHMARK.md Part XIII items 24-25: 61.7 KB/s/client at 200 and 45.9 at 150 on the `2026-09-07-develop-c05f715` run, so the 200-player reading exceeds this threshold. Part IV's 45.9 at 200 on `develop@cb31656` (2026-08-07) is superseded (`BENCHMARK.md:42-43`, table row `:1360`, Part XIII `:1841-1853`). Bandwidth reproduces to 0.3% across six quiet runs at fixed 200 (`BENCHMARK.md:1158-1180`, `:1292`); this is BENCHMARK.md evidence. The readings are shared-host and synthetic-profile measurements. Item 41's later ~8% comparison is against the Part XIII control (cluster 75.0→80.9; spread 36.3→39.4), not Part IV (`BENCHMARK.md:2723-2728`). |
| Separate-host reading (2026-12-09) | Load run D1 (sealed, Protobuf, `cluster`, 300 enemies alive at every level, one run per level): `d1-20261209-r2-p025` 29.7 KiB/s PASS (this is the declared 25-player + 300-enemy mix), `d1-20261209-r2-p050` 36.8 PASS, `d1-20261209-r2-p100` 57.6 FAIL, `d1-20261209-r2-p200` 93.5 FAIL. Shed 0.95-4.9% of gathered updates, max shed age 2 snapshots. Write-up: `docs/measurements/2026-12-09-load-d1.md`. |
| Separate-host reading (2026-12-14, I1) | Load run I1, same mix and path as D1, three runs per level (`i1-20261210-p025-r1..r3` and so on), median downstream per client with the range: **25** players 28.4 (28.3-29.2) KiB/s = 29.0 KB/s PASS (the declared mix); **50** 38.5 (36.4-39.2) = 39.4 KB/s PASS; **100** 56.9 (56.5-57.3) = 58.3 KB/s FAIL; **125** 66.8 = 68.4 KB/s FAIL; **150** 75.3 = 77.1 KB/s FAIL; **200** 89.2 (88.9-89.2) = 91.3 KB/s FAIL (`i1-20261210-p200-r1..r3`; 4.6% below D1 because the receive ratio was 94.3% while the container was throttled, not because the server sent less per snapshot). Shed 0.87-3.55% of gathered updates at every level. Reproduces D1 within 5% at the shared levels. Write-up: `docs/measurements/2026-12-10-load-i1.md` §5.2, §7.2, §8. |
| Levers priced (2026-12-09, in process) | Task `i2-snapshot-bandwidth`, write-up `docs/measurements/2026-12-09-bandwidth-i2.md`. **Source:** simulated-tick bytes of the real `TickLoop`, `Connection.DeltaState.Encode` and `SnapshotFrameWriter` at develop `f8289fa`. Nothing is sent. **Instrument:** `SnapshotBandwidthBench` (`BENCH_TICK=1`), Debug build, one run per arm and level, 25/50/100/200 players, 60 s measured. **Qualifications:** not a load run, no network, KCP or seal (sealed figure is framed bytes + 26 B per frame), no tick-CPU cost, single seed. Run ids are `BENCH_BW_RUN_ID` = `bwi2-<arm>-<movement>-02`. Sealed KiB/s per client at 100 / 200 players, change against the same-session control. **`engaged` mix** (300 enemies stay in the AOI, the model of D1): control `bwi2-ctrl-a-engaged-02` / `bwi2-ctrl-b-engaged-02` 85.7 / 114.2; `kf60` 84.8 / 113.7 (-1.1 / -0.5%); `kf150` 83.7 / 113.6 (-2.3 / -0.6%); `aoi40` 85.4 / 114.0 (-0.4 / -0.2%); `aoi35` 84.9 / 114.0 (-0.9 / -0.2%); `w20` 113.2 / 148.7 (+32.1 / +30.2%); `w20bt` 71.2 / 92.3 (-16.9 / -19.2%); `w15bt` 85.5 / 114.2 (-0.2 / 0.0%); `cap3300` 48.7 / 48.7 (-43.2 / -57.4%) with 45.6 / 61.7% of mentions shed and update-gap p99 333 / 400 ms. `w20bt` gap p99 150 / 150 ms, max 150 / 200 ms. **`cluster` mix** (enemy wave leaves the AOI; reads 40-48% under D1): control 30.2 / 48.2; `w20bt` 24.0 / 37.7 (-20.7 / -21.8%); `aoi40` 26.9 / 44.5; `cap3300` 25.2 / 38.8 with 17 / 21% shed. `w20bt` = `SIM_WORLD_HZ=20` + `GAMESERVER_IMPORTANCE_PROFILE=balanced` + `GAMESERVER_REPLICATION_SCHEDULE=tiered`, a bundle by necessity. Field-level delta already omits unchanged fields; a partial mention is handle + wrapper + changed_fields + x [+ y], about 90% of the payload, so only the number of mentions can move. `w15bt` (the same policy at 15 Hz) defers nothing. |
| Decision (2026-12-09, task `i2-snapshot-bandwidth`) | **No product default and no product code change in this task. G2 at 100 and 200 players on the D1 mix is a documented accepted limit for now.** D1 read 57.6 and 93.5 KiB/s there (`d1-20261209-r2-p100`, `d1-20261209-r2-p200`). The only no-wire-change lever that cuts bytes with the 150 ms client cover intact is `w20bt`: -14% to -19% on the `engaged` mix, 71.2 / 92.3 KiB/s at 100 / 200 players, still above 50. Its tick-CPU cost is unmeasured, and D1 at 200 players was already CPU-quota-bound (G1). AOI radius does nothing on the `engaged` mix. Keyframe interval gives -0.6% to -4.0% there. `cap3300` reaches 48.7 KiB/s only by shedding 27-62% of mentions with update-gap p99 of 200-400 ms, past the cover: a pass for the wrong reason, not accepted. The record states no G2 verdict and no player ceiling. **Follow-ups, none started:** (a) a human decision on world rate + importance + tiered schedule (ADR-27 decision 8 keeps it off), which needs a tick-CPU measurement on the cloud VM first; (b) the declared entity mix itself: the 25-player level, which is the declared mix, passes at 29.7 KiB/s (`d1-20261209-r2-p025`), while 100 and 200 players with 300 engaged enemies are beyond the declared mix; (c) a wire change (position quantization, for example fixed-point varint coordinates relative to the observer or to the previous value), which is a wire-contract task and not this one. |
| Owner decision (2026-12-14) | **Accepted limit.** G2 is committed only at the declared entity mix: 25 players + 300 enemies per map server, 29.7 KiB/s (`d1-20261209-r2-p025`, PASS). 100 and 200 players with 300 engaged enemies (57.6 / 93.5 KiB/s, `d1-20261209-r2-p100`, `d1-20261209-r2-p200`) stay a documented accepted limit; `w20bt` and `cap3300` are not turned on. Tier sizing (I5) and the readiness review (K1) quote G2 at the declared mix only. Follow-up (c), position quantization on the wire, is the chosen long-term lever and is in the hosting backlog (ClickUp 86ez0ffwp), not scheduled in Sprint 3. |
| Owner decision (2026-12-14, tiers) | The committed mix is widened to **50 players + 300 enemies** per map server: G2 is committed at 25 and 50 players (`i1-20261210-p025-r1..r3` 28.4 KiB/s, `i1-20261210-p050-r1..r3` 38.5 KiB/s, both PASS). 100 and 200 players stay the accepted limit above. See `TIER-SIZING.md` section 4.3. |
| Watch | `GAMESERVER_MAX_SNAPSHOT_BYTES` (8192) sheds entities silently; read `snapshot_entities_shed` beside the bandwidth figure. A low bandwidth reading with a high shed count is a pass for the wrong reason. |

### G3. Snapshot delivery gap

| | |
|---|---|
| Gate | No gap above the testlab thresholds: `snapshot_cadence` `max_gap_ms` 250; `snapshot_update_gap` `max_gap_ms` 200 (S02); delivery analysis `gap_ms` 250 |
| Source | rpg-factory `testlab/docs/THRESHOLDS.md` at `308c94e` (generated by `testlab.py thresholds --write`): `snapshot_cadence` `max_gap_ms` row line 13 (250), `delivery (analyze --delivery)` row line 45 (250), S02 `replication_gap` / `snapshot_update_gap` row line 57 (200). The doc marks all three **policy, unvalidated**. The client absorbs 150 ms (`TargetDelay` 100 + `MaxExtrapolation` 50), so a 200-250 ms gap is already past the render cover (`CORE-BASELINE-V1.md:145-154`; constant in the Netcode package, `ReplicationSchedule.ClientInterpolationBudgetMs`). |
| Instrument | Testlab checks `snapshot_cadence`, `snapshot_update_gap`, `snapshot_order`; `analyze --delivery`; server gauge `snapshot_max_update_gap_ms`; trace file `GAMESERVER_SNAPSHOT_TRACE` (dev/test only). |
| Status | #473 (delivery gap) stays open until a clean quiet-host 1 h soak (S09) passes. Soak `20261023T071851Z-S09-i9fl` (T62, 3600 s, shared host) FAILED four assertions (kcp, snapshots, entity_lifecycle, cross_client_convergence) from one 4695 ms freeze of client 1 at ~07:24:39Z, attributed to AnyDesk startup by the sampler (`reports/T62-LAB-GATE.md:13-15`, `:68`, §5.2). X12 did not start a soak: the host failed the quiet check (`reports/completion/X12-LAB-FINAL.md:51`). That attribution does not convert the run to a pass. Server-side soak I3 (2026-12-09, AWS test stack, separate-host Go bots, not the rendered S09): `soak-i3-cloudsoak-20261209T042551Z` (3600 s, 10 sealed bots, `GAMESERVER_SNAPSHOT_TRACE` on) with trace-off control `soak-i3-cloudctrl-20261209T041457Z` (600 s). Bot snapshot interval max 85.4 ms (no gap above 250 ms); server handed interval p99 67.8 ms; KCP hold 0; ACK delay p99 1.2 ms; srtt flat (0.37 ms first and last 15 min); 0 retransmits and 0 evicted frames during the run. #473 was **not reproduced**: the trace rules out server queueing, a KCP window stall and path delay on that path, and leaves the Unity client side, the testlab players' local Windows-to-WSL path and host-wide stalls as the candidates (`docs/measurements/2026-12-09-soak-i3.md` §6). G3 stays open: it still needs the rendered-client S09 on a quiet host. |

### G4. Client frame time

| | |
|---|---|
| Gate | Frame time p95 `<=` 16.7 ms and p99 `<=` 33.3 ms **at the target connected workload on the approved minimum device tier** |
| Source | A4 OE-02 proposal. **ASSUMPTION**: no product frame or GPU target exists today. |
| Instrument | Client `docs/DEVICE-BENCHMARK.md` (250/500/1000 synthetic entities; GC median target 0). Testlab `render_jumps`, `render_freshness`, `host_stalls` for smoothness. |
| Status | The device benchmark is synthetic; connected-client mode is instrument-only. It does not yet establish shipped-gameplay performance on a device. GPU time must be measured on the device, not inferred from CPU frame time. |

### G5. Reconnect within the hold

| | |
|---|---|
| Gate | A dropped client that rejoins inside the hold window resumes the same entity, position and hp, 100% of attempts in the scenario matrix |
| Source | Hold windows: `backend/shared/constants/ttl.go:7` `EntityHoldTTL` 30 s (map), `:8` `DungeonHoldTTL` 60 s (dungeon). Continuity demonstration: `CORE-BASELINE-V1.md:77` (develop CD smoke, walked to `x=5.9167`, rejoined at `x=5.9167`, `hp=100/100`; baseline commit `3e427ce`). "100% of attempts in the matrix" is an **ASSUMPTION**: no matrix exists. |
| Instrument | Testlab S08 (reconnect), S08G (graceful leave), S11 (server restart/resync), S10 (regression replay); `PlayerTag.Linkdead` handling. Latest runs, all PASS on a shared host at server `cc7884f1` / client `d70e854`: S08 `20261023T132221Z-S08-ayhi`, S08G `20261023T132322Z-S08G-7sf0`, S10 `20261023T132421Z-S10-64sk`, S11 `20261023T132524Z-S11-6usn` (`reports/completion/X12-LAB-FINAL.md:22-25`). **Churn/fault matrix I4** (`docs/measurements/2026-12-09-churn-i4.md`, results `backend/loadtest/results/2026-12-09-docs-measure-churn-i4-i4-churn-4d63f18-churn-i4/`): `backend/loadtest` churn mode (25 Go bots, a drop every 3 s for 600 s), `loadtest/scripts/netem-guard.sh` (uplink loss, jitter, reorder on the generator's namespace only) and `loadtest/cmd/faultprobe` (21 malformed-input cases), against the AWS test stack (develop `eea53a7`, TLS, `GAMESERVER_SEALED=require`, enemy AI on). Run ids: churn C0 `churn-i4-c0-ctrl-20261209T123944Z` (control), C1 `churn-i4-c1-abrupt-20261209T125233Z`, C2 `churn-i4-c2-graceful-20261209T130605Z`, C3 `churn-i4-c3-abrupt-long-20261209T131939Z`; loss L0 `churn-i4-l0-ctrl-20261209T133334Z` (control), L1 `churn-i4-l1-loss1-20261209T134123Z`, L2 `churn-i4-l2-loss5-20261209T134912Z`, L3 `churn-i4-l3-jitter-20261209T135702Z`, L4 `churn-i4-l4-reorder-20261209T140452Z`; churn over a bad link LC1 `churn-i4-lc1-loss5-abrupt-20261209T141241Z`, LC2 `churn-i4-lc2-jitter-abrupt-20261209T142616Z`; malformed input M1 `churn-i4-m1-probe-20261209T123421Z`, M2 `churn-i4-m2-probe-load-20261209T143951Z`. |
| Status | **Partly met, 2026-12-09 (I4).** Rejoin and entity resume: 999/999 rejoins succeeded and resumed the same entity across C1-C3, LC1 and LC2, 0 after the hold, 0 leaked entities, players, KCP sessions, gateway connections or Redis sessions; rejoin p99 7.4 ms on the bridge, 203 ms at 5 % uplink loss. Both server paths ran: held-entity restore 795 times, supersede 200 times (LC2). hp/position continuity read 147-166 of 199-200 per cell (FAIL), attributed to enemy combat before the server detects the drop, not to the hold (positions restored exactly; failure rate falls from 26 % at 5 s offline to 11 % at 25 s): harness issue #546. Loss/jitter: 0 disconnects at 1 % and 5 % uplink loss, 50 +- 20 ms jitter and 5 % reorder (L1-L4 PASS). Malformed input: 21/21 PASS idle (M1) and beside 25 players (M2), no crash, no tick above 10 ms, no bystander affected. One run per cell, Go bots, shared 2-vCPU host. |
| Gap | hp continuity across the hold is not proven while the harness compares with the bot's last pre-drop observation on an enemy-AI stack (#546). The graceful-leave churn path is not exercised: the loadtest's `MsgDisconnect` is lost on close (#544). Save-on-removal can fail under a burst of hold expiries (#545). Downlink loss/delay, the Unity client's reconnect policy, a WAN path, dungeon holds (60 s) and map transfer are not covered. Success is per selected failure mode, not across the matrix. |

### G6. Session lifecycle latency

| | |
|---|---|
| Gate | Gateway auth p99 `< 100 ms`. Enter-world and join-token-to-in-world latency: **no target exists** (outside this operating profile). |
| Source | Auth p99 `< 100ms`: `ARCHITECTURE-DECISIONS.md:773` (ADR-7 acceptance table). Enter-world/join: **unmeasured**. |
| Instrument | `backend/loadtest` login -> enter-world -> join loop with latency histograms (ADR-7 benchmark plan item 5, `ARCHITECTURE-DECISIONS.md:754`); testlab S01 bootstrap/connect timings. The gateway exports `gateway_auth_duration_seconds{result}` (`MsgAuth` received to `MsgAuthResp` sent); the auth p99 `< 100 ms` gate reads as `histogram_quantile(0.99, ...)` over its `result="ok"` buckets. It also exports `gateway_session_setup_duration_seconds{result}` (`MsgAuth` received to the first `MsgEnterWorldResp`, including client think time and the registry/allocation wait). |
| Status | The metrics exist; no value has been measured. No auth-latency reading at the current baseline is recorded in this repo's docs, and none is claimed here: the reading is still unmeasured. |

### G7. Memory (carried from ADR-7)

`< 256Mi` per pod at target capacity: the Agones game server container memory limit is 256Mi and its request is 128Mi (`backend/deploy/k8s/app/50-fleet-map.yaml:812`/`:815`, `backend/deploy/agones/fleet-map-dotnet-dev.yaml:895`/`:898`; the dungeon fleet requests 96Mi and has the same 256Mi limit, `backend/deploy/k8s/app/60-fleet-dungeon.yaml:866`/`:869`). Instrument: pod RSS; the older Part IV-era run on `cb31656` measured ~82 MiB at 200 (`BENCHMARK.md:176`, `:253-256`), while the later Part XIII item 24 run measured 48 MiB at 200 (`BENCHMARK.md:1842`); ~30 MiB idle is from the `CLAUDE.md` capacity table (same older source). Separate-host reading (I1, 2026-12-14, sealed, enemy AI on, 256 MiB container, never OOM-killed): working set by loadtest scrape 76 MiB at 25 players (`i1-20261210-p025-r1..r3`), 105 at 100, 162 at 200 (`i1-20261210-p200-r1..r3`); `docker stats` maximum 140 MiB at 200; idle control 17.2-27.8 MiB (`i1-20261210-c0-idle-r1`). Listed so the set is complete; it is not one of the six
requested gates and has no open decision.

---

## 2. HUMAN DECISIONS — provisional defaults approved; reference device names remain open

The project owner approved these defaults as provisional on 2026-10-25. They are not
validated capacity claims; the Android, WebGL, and Windows reference device names remain
open under the minimum-device-tier decision.

| Decision | Recommended provisional default | Reasoning | Decision | Decision-maker | Date |
|---|---|---|---|---|---|
| CCU per map | 25 players/map as the first validation target only; no production ceiling is proposed. | S07/S07P and the F17 batch exercised 25 bots. That makes 25 a useful first bracket, not a demonstrated limit: those runs used a shared host and bots rather than real gameplay.  | Approved as provisional | Project owner | 2026-10-25 |
| Entity mix per map | 25 players, up to 300 enemies, with projectile and loot counts explicitly undecided until representative gameplay instrumentation exists. | The enemy budget is 300, while #468 reports replication degradation from about 13 players with AI. A proposed 25-player mix is therefore a validation target that may fail, not an inference that the current server supports it. No cited run establishes projectile or loot load.  | Approved as provisional | Project owner | 2026-10-25 |
| Minimum device tier | Mid-range Android as the floor; reference Android, WebGL, and Windows configuration names remain open. | Mobile is the limiting product class, but DEVICE-BENCHMARK.md uses synthetic entities and does not establish connected gameplay performance. A named device and workload make the decision measurable.  | Approved as provisional (floor only) | Project owner | 2026-10-25 |
| Gameplay RTT budget | p95 ≤ 100 ms and p99 ≤ 150 ms end-to-end RTT, as a starting point. | CORE-BASELINE-V1.md records 150 ms interpolation cover and a transport-only run with 179 ms RTT p95 under injected delay/jitter. The proposed p99 matches the cover, while 100 ms p95 leaves room for render/tick delay; the run does not validate gameplay responsiveness.  | Approved as provisional | Project owner | 2026-10-25 |

Keep every profile value provisional until validation evidence supports promotion.

---

## 3. What would make each gate valid

| Gate | Needed | Tracked as |
|---|---|---|
| G1 | Independent-host server + load generator; bracketed sweep (find the first failing point, then the last passing one); host telemetry kept. **Partly done (I1, 2026-12-14):** separate generator host, bracketed, three runs per level, host telemetry kept, for one container shape. **Still needed:** a server host with no other stack on it, other container CPU shapes, an A/B of the pre- and post-engine-hooks images to attribute the 100-player change, and a decision on the 8.33 ms threshold | #205, A4 OE-01/OE-03, `docs/measurements/2026-12-10-load-i1.md` |
| G2 | A cloud re-measure after any lever is chosen (it must read tick CPU beside bytes and shed beside both); the wire-contract follow-up (position quantization). Re-run if wire encoding or AOI changes | `BENCHMARK.md`, `docs/measurements/2026-12-09-bandwidth-i2.md`, `docs/measurements/2026-12-09-load-d1.md` |
| G3 | Clean quiet-host 1 h S09 with the sampler on; bracketed server clock exchange before any one-way-latency claim | #473, A4 OE-03 |
| G4 | Minimum device tier decided; connected workload run on the reference device | A4 OE-02 |
| G5 | Churn matrix run (I4, `docs/measurements/2026-12-09-churn-i4.md`); still needed: hp continuity measured against the server's state at hold start (#546), graceful churn once the harness leave is fixed (#544), the save-on-removal burst fixed (#545), a downlink loss/delay cell and the Unity client | A4 OE-04, #544, #545, #546 |
| G6 | Gameplay RTT budget decided; loadtest run at the current baseline | A4 OE-02 |

Scenarios named in A4 OE-04 (packet loss/jitter injection, malformed-input survival, churn)
now have instruments and a first run (I4, 2026-12-09, `docs/measurements/2026-12-09-churn-i4.md`): churn through the `backend/loadtest`
churn mode (cited under G5), uplink loss/jitter/reorder through `loadtest/scripts/netem-guard.sh`
(L1-L4 PASS: no disconnect at 1 % and 5 % loss, 50 +- 20 ms jitter, 5 % reorder) and malformed input
through `loadtest/cmd/faultprobe` (M1 and M2: 21/21 cases rejected cleanly, no crash, no tick above
10 ms). Loss/jitter and malformed-input survival are **not separate gates yet**: whether to promote them,
with these readings as the first evidence, is open. Downlink loss/delay is still missing.

## 4. Keeping this file honest

1. A gate row changes only when a **named run** changed it. Cite the run id.
2. Never promote an `ASSUMPTION` to a source because it was repeated. Edit the cell when it
   is measured or decided.
3. Do not copy a number from here into another document as a ceiling. These are pass/fail
   limits for a run, not statements about what the server can carry.
4. When the testlab `THRESHOLDS.md` changes a value quoted in G3, update G3 in the same
   change.

Related: `ARCHITECTURE-DECISIONS.md` ADR-7, `CORE-BASELINE-V1.md`, `BENCHMARK.md`,
`MEASUREMENT.md`, `RELEASE-RUNBOOK.md`.

## 5. Proposed operating profile

This profile is for review and measurement planning. **No CCU ceiling is proven.** The provisional targets below are kept separate from validated capacity; they must not be read as claims that the current server can sustain them.

| Profile entry | Provisional target | Source evidence and limitations | Status | Measurement that would validate the target |
|---|---|---|---|---|
| CCU per map | 25 players/map as an initial validation target only; approved as provisional by the project owner on 2026-10-25. | F17 lab report (`C:\Workspaces\UnityIndie\.orca-lead\reports\remediation\F17-LAB-FINAL.md:40-53`, outside this repo): runs `20261024T133353Z-S07-3cyz` / `20261024T133533Z-S07P-ypxc` used 25 bots. X12 lab report (`C:\Workspaces\UnityIndie\.orca-lead\reports\completion\X12-LAB-FINAL.md:32-39`, outside this repo): runs `20261023T133245Z-S07-h82e` / `20261023T133425Z-S07P-3vnr` also used 25 bots. These were shared-host bot runs, did not establish full real-gameplay load, and cannot prove a ceiling. | provisional | Dedicated server host, separate generator, bracketed CCU sweep with the proposed entity mix and host telemetry. |
| Entity mix per map | Approved as provisional by the project owner on 2026-10-25: 25 players and up to 300 enemies; projectile and loot populations remain TBD. | X12 S07 `20261023T133245Z-S07-h82e` exercised 25 bots with AI and the 300/300 enemy budget; S07P `20261023T133425Z-S07P-3vnr` was players-only (external lab report `C:\Workspaces\UnityIndie\.orca-lead\reports\completion\X12-LAB-FINAL.md:32-39`). F17 runs `20261024T133353Z-S07-3cyz` / `20261024T133533Z-S07P-ypxc` repeated the 25-bot observations (external lab report `C:\Workspaces\UnityIndie\.orca-lead\reports\remediation\F17-LAB-FINAL.md:40-53`). #468's sweep `20261022T022957Z-S07` used the pre-clamp enemy cap of 30 + 45/player (165..4530); the 300-budget clamp came later, so its ~13-player degradation and 25-bot 533 ms gap are not comparable to the later capped S07 pass. It is a diagnostic issue report, not an independent-host capacity run at the proposed mix. The 300 enemy budget is configured, not a measured safe population (external PR-body report `C:\Workspaces\UnityIndie\.orca-lead\reports\T67-SRV-PRBODY.md:66`; this file is outside the repo). #449/#452 95-player AI-on runs show KCP receive collapse before the fix and recovery after it (`loadtest/results/2026-10-14-kcp-449/README.md`); they used a co-located generator/server and synthetic movement, so they are diagnostic, not capacity. | provisional | Repeatable workload matrix that varies players, enemies, projectiles, and loot independently; record replication, snapshot shedding, tick, bandwidth, and memory during the capacity sweep. |
| Minimum device tier (Android / WebGL / Windows) | Mid-range Android floor; use named Android, WebGL, and Windows reference configurations, with provisional connected-client frame targets p95 ≤ 16.7 ms and p99 ≤ 33.3 ms. Floor approved as provisional by the project owner on 2026-10-25; reference configuration names remain open. | DEVICE-BENCHMARK.md:1-20 describes the synthetic workload; its connected-client mode is instrument-only and does not establish shipped gameplay performance. CORE-BASELINE-V1.md:74 has three Windows clients and ~300 entities, not a minimum-tier comparison. No cited evidence sets a WebGL tier. | provisional | Run the connected workload on named reference devices/configurations and capture CPU/GPU frame-time percentiles and GC; include the approved entity mix. |
| Gameplay RTT budget (p95/p99) | p95 ≤ 100 ms; p99 ≤ 150 ms. Approved as provisional by the project owner on 2026-10-25. | CORE-BASELINE-V1.md:141 records 110 ms median / 179 ms p95 under 40 ms one-way delay with ±60 ms jitter, without resyncs/drops; this is transport evidence, not end-to-end gameplay/render latency. CORE-BASELINE-V1.md:145-154 documents 150 ms interpolation cover. | provisional | Clock-calibrated network RTT plus client input-to-render measurements under clean and impaired links, on the approved device tier and workload; report p95/p99 and resync/drop counts. |
| Per-client downstream bandwidth | < 50 KB/s per client at the declared entity mix. | The current cited measurement is BENCHMARK.md Part XIII items 24-25: 61.7 KB/s/client at 200 and 45.9 KB/s/client at 150 on the `2026-09-07-develop-c05f715` run; thus the 200-player point is over the threshold. Earlier Part IV (`develop@cb31656`, 2026-08-07) measured 45.9 KB/s at 200 and ~82 MiB RSS (`BENCHMARK.md:42-43`, `:1360`, `:176`, `:253-256`) but that reading is superseded by the later measurement. The later run also reports 48 MiB RSS at 200 (Part XIII item 24). Bandwidth is reproducible to 0.3% across six quiet fixed-200 runs (`BENCHMARK.md:43`, `:1158-1180`, `:1292`); this attribution is BENCHMARK.md, not ADR-7. Item 41's ~8% increase compares cluster 75.0→80.9 KB/s and spread 36.3→39.4 KB/s against the Part XIII control, not against Part IV. The generator shared the host and the profile did not exercise real gameplay. ADR-7's threshold remains a mobile-network assumption. | provisional | Measure per-client snapshot bytes and shed counts during the declared real-gameplay profile on the current head; repeat across the sweep and include p95/p99 rates. |
| Server tick budget | 60 Hz base-tick period 16.67 ms; proposed p99 budget ≤ 8.33 ms (half-period) with zero sustained overruns. | ADR-7 acceptance rule (ARCHITECTURE-DECISIONS.md:766-770) documents p99 <33 ms at 15 Hz (half of its 66.67 ms world interval). The stricter 8.33 ms target is the A4 OE-01 proposal/ASSUMPTION applying half-budget to the 60 Hz base tick, not an ADR-7 requirement. CORE-BASELINE-V1.md §2/§4 records that capacity is unknown. X12 S07 `20261023T133245Z-S07-h82e` and F17 S07 `20261024T133353Z-S07-3cyz` measured tick p99 buckets on a shared host; those bot runs are smoke evidence, not dedicated-host gameplay capacity. #468's AI replication degradation and #449/#452's 95-player KCP tests are diagnostic, not a validated tick budget. | provisional | On a dedicated server host with a separate generator, collect monotonic tick histograms and overrun counters at each bracket; compare p99 against the base-tick period, not the 15 Hz world interval. |

### Validated capacity

Customer tier sizing derived only from the measured cells (draft, no prices, unmeasured cells UNKNOWN): [TIER-SIZING.md](TIER-SIZING.md).

| Capacity measure | Validated result |
|---|---|
| CCU ceiling | **None proven.** No current evidence establishes a maximum CCU per map or server. |

Capacity validation requires exactly: (1) a dedicated server host, (2) a separate load-generator host, and (3) a bracketed sweep that finds and records passing and failing load points. Until all three are complete with attributable run evidence, keep CCU and capacity claims provisional. As of I1 (2026-12-14) items (2) and (3) are met for one container shape; item (1) is not, because the server VM also hosts other stacks.
