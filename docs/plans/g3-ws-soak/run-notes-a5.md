# g3-ws-soak: attempt 5 run notes (task lead)

Plan `s6-h6-g3-owner-ws-soak-a4`, task `g3-ws-soak`, Orca Run `run_4bfba95f1726`.
Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md`; pre-registration in section 9.9.0
(commit `0ac1a333`, before the first preflight). Testlab: rpg-factory main `c706d263` (PR #182,
closes #181). Results directory: `backend/loadtest/results/2026-12-21-g3-owc5-5a4eea2/`.
All times UTC, 2026-12-21.

## Step log

| Step | UTC | Result |
|---|---|---|
| pre-registration | 18:34:39Z | 9.9.0 committed (amended once before any data to correct its own "about" time; final `0ac1a333`) |
| prep: TCP 22 rule | before 18:34Z | the attempt 4 rule (`temp-g3a4-owner-ws-ssh`, `sgr-0c20ed09957ac9723`) kept by the run lead; revoked by the run lead after teardown |
| 0a deploy hold | 18:36:24Z | set as `gha-runner` (umask 0027, mode 0640) and read back, `expires=2026-12-21T21:35:00Z`; no earlier hold; legacy path absent; 0 runner workers; last `cd.yml` runs 10:02:29Z and 09:23:56Z completed; 1-min load 0.91 |
| 0b clone, VM sampler | 18:36:47Z | clone `5a4eea26`, 0 dirty paths; VM sampler started (first row 18:36:47Z) |
| 0c UDP 9300 rule | 18:36:54Z | added (`temp-g3-owner-ws`, `sgr-0e33eb56c9bc18d49`) |
| 0d `T stack up --build-server` | 18:36:58Z-18:37:39Z | exit 0, health ok, `stamped_revision` `5a4eea26`; workstation samplers (CPU/net, LAN ping) started 18:37:47Z |
| deviation: early preflight | 18:38:09Z-18:41:03Z | task lead error: `preflight-soak` started before the 600 s wait of step 0d had ended (game server up 222 s). exit 2, **P6 FAIL** `rpgs-gameserver up 222 s, want >= 600 s; rpgs-gateway up 224 s, want >= 600 s`; P1-P5 and P7 PASS; `paths.ad_trace` not null. The guard worked as designed (and shows the #181 fix reads container uptime). Kept as `preflight/preflight-early-1838.json`. Not counted as step 1: step 1 of section 4 runs after the wait of step 0d, so the preflight is run again at that point. No guard edited, skipped or relaxed |
| 1 preflight | 18:47:35Z-18:50:28Z, 24 samples over 120 s | `T preflight-soak --window-announced "18:35Z 150min" --allow-agent <this worktree> --out <ev>/preflight/preflight.json`, **exit 0, P1-P7 PASS**, P3 measured (only this worktree ACTIVE, allowed), P6 `running, not restarting, not unhealthy, each up >= 600 s`, `ad_trace` not null, `ok: true`, `failed: []`, `not_applicable: []` |
| 2a S01 untraced | 18:50:34Z-18:52:51Z | `T run S01 --keep-stack`, exit 0, **PASS** 13 pass, 0 fail, 0 inconclusive, 2 info, run `20261221T185035Z-S01-48u6` |
| 2b S01 traced | 18:52:55Z-18:55:32Z | `T run S01 --snapshot-trace --keep-stack`, exit 0, **PASS** 13/0/0/2, run `20261221T185256Z-S01-xqbc`; trace store tmpfs, 3 files fetched, rows 901/901/60 written, 0 dropped, tail check consistent |
| 3 S04 x3 | 18:55:41Z-19:02:40Z | `T run S04 --keep-stack`, each exit 0, **PASS** 14/0/0/2: `20261221T185541Z-S04-pakw`, `20261221T185758Z-S04-3pyn`, `20261221T190019Z-S04-50jz` |
| wait for P6 | 19:02:49Z-19:11:13Z | game server `StartedAt` 19:00:51Z (restarted by the third S04); S09 started at 622 s |
| 4 S09 | 19:11:13Z start | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent <this worktree> --expect-player-sha f3cf87f --expect-server-sha 5a4eea26...`, run `20261221T191118Z-S09-see7`. Clean-host preflight 19:11:25Z-19:14:24Z P1-P6 PASS. Then the harness applied the bind trace store (`.testlab-trace` mounted at `/trace`): `stack.sh --scratch up --no-build` exit 0 in 77.4 s (settings changed) and the game server restarted with the override, so the soak ran on a game server started about 19:16:35Z, not on the one P6 measured (harness behaviour of rpg-factory #179; noted, not a guard bypass). 3 clients in world 19:16:58Z after 6.0 s; scenario clock 3600 s from about 19:17:01Z |
| 4 S09 end | 20:17:02Z clients exit 0; 21:07:45Z harness exit 2 | **harness INCONCLUSIVE**: 14 pass, 0 fail, 1 inconclusive, 2 info. The one INCONCLUSIVE is `cross_client_convergence` (C4): `no samples with render_tick for client(s) [0, 1, 2] (player without hook C4)`; the pre-registered player `f3cf87fc` has no C4 hook, so this check cannot read and the base record's `cross_client_convergence` p95 0.35 / max 1.0 has no reading. Every other assertion PASS, including `snapshots` (max gap 220.1 / 183.7 / 166.9 ms, rate 15.0 Hz each, p99 71.0-71.1 ms), `tick` (min 59.85 Hz, p99 bucket 1.0 ms), `kcp` (0 dropped/closed/rejected), `memory` (0.275 MiB/min), `provenance` PASS (bind store, 3 trace files copied, tail checks consistent). `host_quiet` INFO host_stalls 0; `host_guard` INFO fired [] over 752 samples. Trace fetch at 20:17:50Z; the analysis then took about 50 min (20:17:50Z-21:07:45Z), which pushed the end 2 min 45 s past the window end 21:05Z (hold expiry 21:35Z not reached) |
| 6 teardown | 21:08:03Z-21:08:56Z | VM sampler stopped by PID 21:08:03Z (last row 21:07:53Z), files copied; `T stack down` 21:08:17Z-21:08:24Z exit 0, 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers; the bind trace dir on the VM was already empty (local copies present, sizes checked); VM clone and sampler files removed; hold cleared 21:08:51Z, both paths absent; UDP 9300 rule `sgr-0e33eb56c9bc18d49` revoked 21:08:55Z (0 `temp-g3-owner-ws` left); workstation samplers stopped by PID 21:08:56Z. TCP 22 rule left to the run lead (message `msg_16b4780b7ffb`) |
| 5b delivery | 21:09:24Z-21:09:49Z | `T analyze <S09 run dir> --delivery`, exit 0, `delivery COMPLETE`, classes all 0 (RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN), scopes all 0: no gap above the attribution threshold. Run after teardown (local files only), not before it as section 4 orders, because the window had ended |
| evidence | 21:10Z-21:13Z | scrubbed copy into the results dir by `collect5.py` (attempt 4 `collect4.py` plus run ids, PNG skip, S09 client `samples.ndjson`, `frames.csv`, `render.csv` not committed: 4.2 GB; their sha256 and sizes in `logs/excluded-originals.sha256`). Task-lead scrub grep (IPv4 except loopback, user/host names, key name, VM home, MAC; also inside `*.gz`): 0 hits |

## Findings

1. **All gates before S09 PASS** on the first attempt to exercise rpg-factory PR #180 and #182: preflight P1-P7 (P3 measured), S01 untraced, S01 traced (`provenance` PASS, the #178 fetch works), S04 x3 (the #177 grading).
2. **S09 one hour ran to completion and is INCONCLUSIVE on one check only**, `cross_client_convergence`, because the pre-registered player build lacks hook C4. Pre-registered rule: harness PASS is required for D4, so this is not a PASS. No gap above 250 ms; the delivery analysis has 0 gaps to attribute. Client 0's max gap 220.1 ms is above the 196.6 ms expected reading and below the 250 ms gate.
3. **Deviations:** early preflight (18:38Z, P6 FAIL, not counted); the bind trace store restarted the stack after the clean-host P6 had passed; analysis length pushed the end 2 min 45 s past the window; step 5b after teardown.
