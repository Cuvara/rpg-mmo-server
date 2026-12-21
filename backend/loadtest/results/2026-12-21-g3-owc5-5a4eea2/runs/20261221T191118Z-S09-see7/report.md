# Testlab run 20261221T191118Z-S09-see7

**Outcome: INCONCLUSIVE** (exit 2) - scenario `S09` v5: Soak: repeated movement and combat cycles, leak and drift checks

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

Analysis of run `20261221T191118Z-S09-see7` at 20261221T210737Z by factory `c706d263d7`; provenance **PASS**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `develop` @ `5a4eea260c` (dirty) - <vm home>/g3c5-server |
| client | `HEAD` @ `f3cf87fc33` (dirty) - ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win |
| factory | `` @ `c706d263d7` - ${RPG_FACTORY_WORKSPACE}\rpg-factory |
| player | ${RPG_FACTORY_WORKSPACE}\.testlab-runs\builds\g3win-client-f3cf87f\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | stack.sh --scratch up --no-build exit=0 in 77.4s (settings changed) |
| stack | trace store bind: .testlab-trace mounted at /trace, rpgs-gameserver stopped, trace files removed, started with the override (fresh world for this scenario) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 5289, "entities_failed": 0, "status": 2794, "status_failed": 0, "stats": 367}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world`  | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `completed`  | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 3 | `logs_clean`  | **PASS** | 0 | 0 | player.log (whole log) |
| 4 | `memory`  | **PASS** | `{"server_mib_per_min": 0.275, "server_mib_first": 22.1, "server_mib_last": 63.3, "client_max_used_memory_bytes": {"0": 686840211, "1": 700527006, "2": 690902285}}` | `{"max_server_mib_per_min": 2.0}` | docker stats MemUsage of the scratch game server (5 s), least-squares slope (366 samples) |
| 5 | `entities`  | **PASS** | `{"first_quarter_mean": 263.4, "last_quarter_mean": 263.8, "growth_ratio": 0.0014}` | `{"max_growth_ratio": 0.1}` | /debug/entities count (first vs last quarter of the run) |
| 6 | `tick`  | **PASS** | `{"min_achieved_hz": 59.85, "tick_p99_ms_bucket_upper": 1.0, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 7 | `kcp`  | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 8 | `render_jumps`  | **PASS** | `{"local_major": 0, "local_minor": 2, "remote_major": 0, "remote_minor": 10, "server_teleport": 4698, "host_stall": 0, "per_client_min": {"local_major": 0.0, "local_minor": 0.011, "remote_major": 0.0, "remote_minor": 0.056}, "by_type": {"mob": 9, "player": 3}}` | `{"local_major": 0, "remote_major_per_client_min": 2.0, "local_minor_per_client_min": 30.0, "remote_minor_per_client_min": 30.0, "major_step": 1.0}` | client per-frame rendered step vs max_speed x dt x factor + slack (RenderJumpDetector) (every rendered frame, every replicated entity) |
| 9 | `snapshots`  | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 71.1, "max_gap_ms": 220.1, "ok": true}, "1": {"rate_hz": 15.0, "p99_gap_ms": 71.0, "max_gap_ms": 183.7, "ok": true}, "2": {"rate_hz": 15.0, "p99_gap_ms": 71.0, "max_gap_ms": 166.9, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 11 | `prediction_snaps` local prediction hard snaps per client-minute | **PASS** | `{"0": {"snaps": 112, "explained_by_server_teleport": 99, "unexplained": 13, "server_teleports": 99, "seconds": 3600.0, "unexplained_per_min": 0.22, "max_correction": 27.7342262}, "1": {"snaps": 157, "explained_by_server_teleport": 137, "unexplained": 20, "server_teleports": 134, "seconds": 3600.0, "` | `{"max_unexplained_per_client_min": 4.0, "max_unexplained": null, "expected_explained": null, "match_window_ticks": 60}` | client samples.ndjson pred.snaps rises vs server /debug/entities respawns and teleports of the same player, matched by world tick (20 Hz client samples, 5 Hz server samples) |
| 12 | `enemy_budget` live enemies never exceed the server's hard budget | **PASS** | `{"max_enemies_alive": 165, "max_alive_debug_entities": 165, "budget": [300], "budget_reached": false, "samples_over_cap_now": 0}` | `{"max": "budget reported by /status enemy_ai"}` | /status enemies_alive and enemy_ai budget=N; /debug/entities live mobs (1 Hz /status (2782 samples), server entity samples) |
| 13 | `entity_lifecycle` removed entities leave the screen; reused ids start at their spawn (C3) | **PASS** | `{"removed": 455650, "lingering": 0, "reused_ids_checked": 455365, "reused_drawn_elsewhere": 0, "samples_with_duplicate_ids": 0}` | `{"despawn_grace_s": 0.2, "reuse_tolerance": 1.1, "reuse_tolerance_by_type": {"projectile": 3.2}}` | client events.ndjson entity_added/entity_removed (C3) vs samples.ndjson rendered entities (rendered samples at 20 Hz) |
| 14 | `cross_client_convergence` clients draw a remote entity in the same place at the same render tick (C4) | **INCONCLUSIVE** | - | - | samples.ndjson render_tick (n/a) |
| 15 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **PASS** | `{"run_id": "20261221T191118Z-S09-see7", "factory": "c706d263d74abc7db6463bdb16f4d7dcf517a9ce", "server": "5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc", "server_image": "sha256:975faa443ed0fed53f60aa370a3dc091b0f677f9ffa7ca4c980bc9cc3e5e4ea8", "server_image_revision": "5a4eea260c12a1cddf5eb7a90ff28a996b` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 16 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 1.0, "free_mem_mb": 21459}, "load_end": {"cpu_load_pct": 1.0, "free_mem_mb": 21639}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 17 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INFO** | `{"fired": [], "samples": 752, "samples_in_window": 728, "anydesk_cpu_pct": {"mean": 0.0, "max": 0.0}, "g3": {"threshold_pct": 0.5, "baseline": {"mean_pct": 0.0, "max_pct": 0.0, "samples": 24, "sample_s": 120.0, "g3_threshold_pct": 0.5, "label": "policy, unvalidated"}, "label": "policy, unvalidated"}` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (728 samples in window) |

## Details

### cross_client_convergence - INCONCLUSIVE

Rationale: 

```json
{
  "why": "no samples with render_tick for client(s) [0, 1, 2] (player without hook C4)"
}
```

### host_quiet - INFO

Rationale: a stall shared by separate processes is the host, not the game; checks it explains are INCONCLUSIVE, and the run should be repeated on a quiet host

```json
{
  "stalls": [],
  "info_stalls_30ms": {
    "rule": ">= 30 ms frames ending within 50 ms in >= 2 client processes; INFO",
    "largest": []
  },
  "single_process_freezes": {
    "rule": "one client frame >= 1000 ms outside a graded host-wide stall; INFO, never PRODUCT",
    "events": []
  }
}
```

### host_guard - INFO

Rationale: a contaminated window cannot show that the game, not the host, caused or avoided a freeze; policy limits in testlab/docs/THRESHOLDS.md

```json
{
  "fired": [],
  "window_utc": [
    "2026-12-21T19:16:31.620Z",
    "2026-12-21T20:17:21.620Z"
  ],
  "stats": {
    "samples": 752,
    "samples_in_window": 728,
    "anydesk_cpu_pct": {
      "mean": 0.0,
      "max": 0.0
    },
    "g3": {
      "threshold_pct": 0.5,
      "baseline": {
        "mean_pct": 0.0,
        "max_pct": 0.0,
        "samples": 24,
        "sample_s": 120.0,
        "g3_threshold_pct": 0.5,
        "label": "policy, unvalidated"
      },
      "label": "policy, unvalidated"
    },
    "host_cpu_pct": {
      "mean": 41.87,
      "max": 54.52
    },
    "guard_own_cpu_pct": {
      "mean": 0.0235,
      "max": 0.1091
    },
    "new_processes_per_interval_max": 8
  },
  "guard_not_applicable": [],
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 2781,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 59.998,
    "max_window_deviation_pct": 8.5,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 752,
    "events": 131,
    "no_anydesk": null,
    "errors": [],
    "paths": {
      "ad_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\ad.trace",
      "connection_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\connection_trace.txt"
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.0235,
      "max": 0.1091
    },
    "python_threads_cpu_pct_of_host": 0.0012,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": true,
      "lines": 0,
      "since": "2026-12-21T18:14:35.168Z",
      "source": "ad.trace"
    }
  },
  "preflight_failed": [],
  "preflight_not_applicable": [],
  "anydesk_outgoing_sessions": {
    "sessions": [
      {
        "start": "2026-12-21T14:49:12.220Z",
        "start_epoch": 1797864552.22,
        "pid": 18360,
        "end_reason": "session_count",
        "end": "2026-12-21T15:04:12.628Z",
        "end_epoch": 1797865452.628,
        "duration_s": 900.4,
        "overlap_with_window_s": 0.0
      },
      {
        "start": "2026-12-21T15:04:15.673Z",
        "start_epoch": 1797865455.673,
        "pid": 18360,
        "end_reason": "session_count",
        "end": "2026-12-21T15:19:16.054Z",
        "end_epoch": 1797866356.054,
        "duration_s": 900.4,
        "overlap_with_window_s": 0.0
      },
      {
        "start": "2026-12-21T15:19:20.142Z",
        "start_epoch": 1797866360.142,
        "pid": 18360,
        "end_reason": "session_count",
        "end": "2026-12-21T15:34:20.437Z",
        "end_epoch": 1797867260.437,
        "duration_s": 900.3,
        "overlap_with_window_s": 0.0
      },
      {
        "start": "2026-12-21T15:34:45.093Z",
        "start_epoch": 1797867285.093,
        "pid": 18360,
        "end_reason": "session_count",
        "end": "2026-12-21T15:39:26.549Z",
        "end_epoch": 1797867566.549,
        "duration_s": 281.5,
        "overlap_with_window_s": 0.0
      }
    ],
    "count_events": 9,
    "active_s_in_window": 0.0,
    "active_fraction_of_window": 0.0,
    "source": "host/ad-trace-excerpt.txt + host/anydesk-events.ndjson"
  },
  "proc_sampler": {
    "samples": 3727,
    "processes": [
      {
        "name": "IndieRPGMMOAdventure",
        "samples_in_top": 10716,
        "mean_pct": 11.733,
        "max_pct": 21.31,
        "seconds_above_5_pct": 10709
      },
      {
        "name": "JONSBO PC Monitor",
        "samples_in_top": 3682,
        "mean_pct": 1.164,
        "max_pct": 4.86,
        "seconds_above_5_pct": 0
      },
      {
        "name": "Orca",
        "samples_in_top": 1804,
        "mean_pct": 0.413,
        "max_pct": 3.33,
        "seconds_above_5_pct": 0
      },
      {
        "name": "sihost",
        "samples_in_top": 14,
        "mean_pct": 0.536,
        "max_pct": 2.09,
        "seconds_above_5_pct": 0
      },
      {
        "name": "powershell",
        "samples_in_top": 4527,
        "mean_pct": 0.118,
        "max_pct": 1.22,
        "seconds_above_5_pct": 0
      },
      {
        "name": "orca-sidecar",
        "samples_in_top": 278,
        "mean_pct": 0.327,
        "max_pct": 1.16,
        "seconds_above_5_pct": 0
      },
      {
        "name": "claude",
        "samples_in_top": 477,
        "mean_pct": 0.147,
        "max_pct": 0.92,
        "seconds_above_5_pct": 0
      },
      {
        "name": "LEDKeeper2",
        "samples_in_top": 685,
        "mean_pct": 0.176,
        "max_pct": 0.85,
        "seconds_above_5_pct": 0
      }
    ],
    "hottest_seconds": [
      {
        "epoch": 1797883265.86,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 21.31
      },
      {
        "epoch": 1797884009.904,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 19.51
      },
      {
        "epoch": 1797882709.964,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 19.36
      },
      {
        "epoch": 1797883363.888,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 19.31
      },
      {
        "epoch": 1797882456.216,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.87
      },
      {
        "epoch": 1797882442.054,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.68
      },
      {
        "epoch": 1797882686.719,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.62
      },
      {
        "epoch": 1797882965.695,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.54
      }
    ],
    "cost": {
      "schema": "rpg.testlab.hostguard.v1",
      "interval_s": 1.0,
      "top_n": 10,
      "samples": 3727,
      "errors": [],
      "sampler_cpu_pct_of_host": {
        "mean": 0.1
```

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `bcf307d6-41d8-4cb8-b3e2-bd79f7010320` | completed | 2.5/3.5/4.5 | 54088 | 220.1 | 754 (local 112) | 112 | 6 |
| 1 | `4a2e36f1-056f-4286-831a-a9b2f3c4a5db` | completed | 2.5/3.5/4.4 | 54069 | 183.7 | 1810 (local 157) | 157 | 6 |
| 2 | `77dcad32-2007-4d27-95e1-7ee61cd5b1d1` | completed | 2.6/3.5/4.5 | 54050 | 166.9 | 2146 (local 198) | 198 | 6 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 18913 | 0 | 0 |
| 1 | 0 | - / - / - | 18871 | 0 | 0 |
| 2 | 0 | - / - / - | 18900 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
