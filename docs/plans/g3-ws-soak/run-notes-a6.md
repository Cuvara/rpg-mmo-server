# g3-ws-soak: attempt 6 run notes (task lead)

Plan `s6-h8-g3-owner-ws-soak-a6`, task `g3-ws-soak`, Orca Run `run_dd4a54eafab3`.
Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md`; pre-registration in section 9.10.0
(commit `1b8cd25c`, 03:32Z, before the C4 smoke and the first preflight; the section text says "about
03:35Z", the commit time is 03:32Z). Testlab: rpg-factory main `c706d263` (clean checkout). Server:
develop `2daf9cc7`. Player: client develop `4e5465cd` (hook C4). Results directory:
`backend/loadtest/results/2026-12-22-g3-owc6-2daf9cc/` (called `R`). All times UTC, 2026-12-22.
Harness stamps in `<run>/orchestrator.log` and `R/logs/*.log` are workstation local time (UTC+7).

## Step log

| Step | UTC | Result |
|---|---|---|
| player: worktree | 03:26Z | `.wt-client-g3win` moved from `f3cf87fc` to `4e5465cd` (detached, `git checkout`, no force). The 5 files of PR #193 do not overlap the Unity-reserialized files (section 4), which stay modified. `Packages/manifest.json` pins `com.cuvara.netcode` `#v0.53.0`, dots `#v0.35.0`, uitoolkit `#v0.10.0`; no embedded `com.cuvara.*` directory under `Packages/` |
| player: validate | 03:27:17Z-03:28:01Z | `T build-client` (config `.g3c6/testlab.config.json`): validate step `[TestLabScene] VALIDATE PASS` (`build-client-20261222T032717Z-validate.log`). Unity then hung on exit (log quiet from 03:28:01Z, as for the kept `f3cf87fc` build); killed by PID 8832 at about 03:30Z. `build-client` returned without the player step (`R/logs/build-client.out`) |
| player: build | 03:30:26Z-03:31:47Z | player step by `R/logs/build_player.py` (the kept `g3win/build_player.py` with the new output directory and validate log name): `Build Finished, Result: Success`, exit 0 (`R/logs/build-player.out`). `R/logs/testlab-build.json`: `client_head` `4e5465cd72d5dced3372fdb1336026ab6cdaf806`, `client_dirty` true, `netcode` `v0.53.0` sha `07b50e31...`, source `Packages/packages-lock.json (manifest pin)`, `embedded: false`. `IndieRPGMMOAdventure.exe` sha256 prefix `9806abde4a406ed6` (the Unity stub, same as `f3cf87fc`); `NDC.TestLab.dll` `af8a336c4bc382d3` (was `f834274c8e0837aa`), contains the `render_clock_unavailable` key |
| pre-registration | 03:32Z | 9.10.0 committed `1b8cd25c` (window `03:40Z 210min`, S09 by 05:05Z, hold expiry 07:40Z) |
| prep: TCP 22 rule | before step 0a | run lead's rule `sgr-032c7276ddbf9790a` (description `temp-g3a6-owner-ws-ssh`); revoked by the run lead after the teardown report (message `msg_142b6ab037cb`) |
| 0a deploy hold | 03:32:29Z | both paths absent before; set as `gha-runner` (umask 0027, mode 0640), read back `expires=2026-12-22T07:40:00Z`; 0 runner workers; last `cd.yml` runs 2026-12-21T22:24:12Z and 10:02:29Z `completed`; 1-min load 1.15 (`R/hold/hold-set.txt`) |
| 0b clone, VM sampler | 03:32:59Z | clone `2daf9cc7`, 0 dirty paths; VM sampler started (`R/vm/`) |
| 0c UDP 9300 rule | 03:33:31Z | added `sgr-0c829bea9ab6fecba` (`temp-g3-owner-ws`, `R/hold/udp-rule-add.txt`) |
| 0d `T stack up --build-server` | 03:33:36Z-03:34:19Z | exit 0, health ok, `stamped_revision` `2daf9cc7714dc182ada9cfe764ecb1851525632a` (`R/logs/stack-up.log`). Workstation samplers (CPU/net 5 s, LAN ping 1 s) started 03:34:24Z |
| C4 smoke | 03:34:29Z-03:36:30Z | `T run S01 --keep-stack`, run `20261222T033429Z-S01-axsr`, harness PASS 13/0/0/2, exit 0 (`R/logs/c4-smoke-s01.log`). Every client: `samples.ndjson` 295 rows, **295 with non-null `render_tick`**, `render_clock` `binder` in all 295; `summary.json` `render_clock_unavailable` null. **C4 smoke PASS** by the 9.10.0 rule. Not counted as step 2a |
| AnyDesk | 03:36Z-03:37Z | status sent to the run lead (`msg_7fc385959bf4`); run lead: "AnyDesk stopped (PID tree ... terminated, 0 AnyDesk processes left)" (`msg_7e5749d93357`); task lead read 0 AnyDesk processes at 03:37:10Z |
| wait for P6 | 03:37Z-03:45:16Z | game server `StartedAt` 03:35:01.985Z (started by the smoke), gateway 03:33:59.356Z; preflight started at 618 s |
| 1 preflight | 03:45:20Z-03:48:14Z, 24 samples over 120 s | `T preflight-soak --window-announced "03:40Z 210min" --allow-agent test-measure-g3-owner-ws-soak-a6-g3-ws-soak --out <ev>/preflight/preflight.json`, **exit 0, P1-P7 PASS**, P3 measured (only this worktree ACTIVE, allowed), `paths.ad_trace` not null (`R/preflight/preflight.json`, `R/logs/preflight.log`) |
| 2a S01 untraced | 03:48:20Z-03:50:15Z | `T run S01 --keep-stack`, exit 0, **PASS** 13/0/0/2, run `20261222T034820Z-S01-6l5s` |
| 2b S01 traced | 03:50:16Z-03:52:52Z | `T run S01 --snapshot-trace --keep-stack`, exit 0, **PASS** 13/0/0/2, run `20261222T035016Z-S01-0ok1`; trace store tmpfs |
| 3 S04 x3 | 03:52:57Z-03:59:56Z | `T run S04 --keep-stack`, each exit 0, **PASS** 14/0/0/2: `20261222T035257Z-S04-0z0z`, `20261222T035513Z-S04-iw3a`, `20261222T035735Z-S04-g86d` |
| wait for P6 | 04:00Z-04:08:23Z | game server `StartedAt` 03:58:06.923Z (restarted by the third S04); S09 started at 624 s |
| 4 S09 | 04:08:31Z start (`R/logs/s09-start.txt`) | `T run S09 --duration 3600 --snapshot-trace --keep-stack --require-clean-host --allow-agent test-measure-g3-owner-ws-soak-a6-g3-ws-soak --expect-player-sha 4e5465c --expect-server-sha 2daf9cc7714dc182ada9cfe764ecb1851525632a`, run **`20261222T040831Z-S09-hnio`**. Clean-host preflight 04:08:38Z-04:11:31Z P1-P6 PASS. Then the harness applied the bind trace store: `stack.sh --scratch up --no-build` exit 0 in 78.3 s (settings changed), `rpgs-gameserver` stopped and started with the override, "fresh world for this scenario" (04:13:43Z): same harness behaviour as attempt 5 deviation 2. 3 clients in world 04:14:06Z after 6.0 s; scenario clock 3 600 s from about 04:14:09Z; host-guard window 04:13:39.845Z-05:14:29.845Z |
| 4 S09 end | 05:14:11Z clients exit 0, 0, 0; 05:14:57Z trace fetch; 06:19:23Z harness exit 0 | **harness PASS: 15 pass, 0 fail, 0 inconclusive, 2 info**, `counts.INVALID` 0, `qualifications` `[]`, exit 0. Bind store, three files copied (18 430 527 / 17 286 666 / 1 137 352 bytes). Post-run analysis 05:14:57Z-06:19:23Z, about 64 min (attempt 5: about 50 min). S09 started 04:08:31Z, before the 05:05Z limit; harness end 06:19:23Z, inside the window (end 07:10Z) |
| 6 teardown | 06:19:37Z-06:20:22Z | VM sampler stopped by PID 06:19:40Z (last row 06:18:53Z), files copied to `R/vm/`; `R/vm/stack-containers.txt` lists the 6 scratch containers before `stack down`; `T stack down` exit 0 at 06:19:56Z (`R/logs/stack-down.log`); then 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers; bind trace dir empty; the VM clone showed 0 dirty paths after `stack down`; VM clone, sampler files and script removed; hold cleared 06:20:18Z, both paths absent (`R/hold/hold-clear.txt`); UDP rule `sgr-0c829bea9ab6fecba` revoked 06:20:21Z, 0 `temp-g3-owner-ws` left (`R/hold/udp-rule-revoke.txt`); workstation samplers stopped by PID 06:20:22Z. Teardown report to the run lead `msg_2ec22ef66ea2`; run lead restarted AnyDesk and revoked TCP 22 after it |
| 5b delivery | 06:20:41Z-06:21:31Z | `T analyze <S09 run dir> --delivery`, exit 0, `delivery COMPLETE`, classes all 0 (RECONNECT, SERVER_LATE, QUEUE, KCP, PATH, CLIENT, UNKNOWN), scopes all 0 (`R/logs/s09-analyze-delivery.log`). Run after teardown (local files only), as 9.10.0 item 4 allows |
| evidence | 06:22Z-06:30Z | scrubbed copy into `R` by `R/logs/collect6.py` (`collect5.py` with the attempt 6 run ids; the smoke run included). S09 client `samples.ndjson`, `frames.csv`, `render.csv` not committed (size); sha256 and sizes in `R/logs/excluded-originals.sha256`. `R/preflight/preflight.json` and the S09 `<run>/host/preflight.json.gz` reduced to their non-SETTLED P3 rows (S09: 1 kept, 2 101 omitted; gz copy before reduction sha256 prefix `25c2f797addfbfdb`). Task-lead scrub grep (user and host names, key name, VM home and login, AWS account id, the VM address, MAC, any non-loopback IPv4; also inside `*.gz`): 0 files with hits over 384 files; the same patterns hit the raw env file (positive control) |

## Headline readings (S09 `hnio`, `results.json`)

- `cross_client_convergence` **PASS**: 103 605 439 pairs, p50 0.0, **p95 0.0037, max 0.8877** (threshold p95 0.35, max 1.0), 94 736 skipped near a server teleport, 0 ticks backwards, 0 client-gap samples.
- `snapshot_cadence` PASS: 15.0 Hz x3, p99 gap 71.1 / 71.0 / 71.1 ms, **max gap 182.2 / 185.5 / 221.1 ms** (clients 0 / 1 / 2; gate 250 ms). Client 2 is above the 196.6 ms expected reading and below the gate.
- `server_tick` PASS: min 59.84 Hz, p99 bucket 1.0 ms. `kcp_health` PASS: 0 dropped, 0 closed, 0 rejected. `memory_growth` PASS: 0.283 MiB/min (22.4 to 65.1 MiB).
- `provenance` PASS: factory `c706d263`, server `2daf9cc7`, image `sha256:1565857b2052...` with revision `2daf9cc7`. `repos.server.dirty` true during the runs again (attempt 5 follow-up 5); the clone read 0 dirty paths at step 0b and after `stack down`.
- `host_guard` INFO `fired` `[]`, 752 samples, 728 in window, AnyDesk CPU mean 0.0 % max 0.0 %. `host_quiet` INFO: 0 stalls, 0 single-process freezes.

## Deviations seen by the task lead

1. Unity hung on exit after the validate step and was killed by PID; the player step ran by the script, as for the kept build.
2. The bind trace store recreated the game server after the clean-host P6 (attempt 5 deviation 2, rpg-factory #179 behaviour; follow-up 2 of 9.9.10 not yet fixed).
3. The post-run analysis took about 64 min; it fit the 210 min window.
4. Step 5b after teardown (allowed by 9.10.0 item 4).
5. 9.10.0 says "written at about 03:35Z"; the commit is 03:32Z. Before any data either way.
