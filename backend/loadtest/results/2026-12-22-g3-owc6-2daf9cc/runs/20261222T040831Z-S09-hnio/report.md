# Testlab run 20261222T040831Z-S09-hnio

**Outcome: PASS** (exit 0) - scenario `S09` v5: Soak: repeated movement and combat cycles, leak and drift checks

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

Analysis of run `20261222T040831Z-S09-hnio` at 20261222T061909Z by factory `c706d263d7`; provenance **PASS**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `develop` @ `2daf9cc771` (dirty) - <vm home>/g3c6-server |
| client | `HEAD` @ `4e5465cd72` (dirty) - ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win |
| factory | `` @ `c706d263d7` - ${RPG_FACTORY_WORKSPACE}\rpg-factory |
| player | ${RPG_FACTORY_WORKSPACE}\.testlab-runs\builds\g3win-client-4e5465c\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll af8a336c4bc382d3) |
| player built from | `4e5465cd72` + uncommitted changes in ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win at 20261222T033147Z defines ['CUVARA_TESTLAB'] |
| stack | stack.sh --scratch up --no-build exit=0 in 78.3s (settings changed) |
| stack | trace store bind: .testlab-trace mounted at /trace, rpgs-gameserver stopped, trace files removed, started with the override (fresh world for this scenario) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 5125, "entities_failed": 0, "status": 2813, "status_failed": 0, "stats": 367}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world`  | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `completed`  | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 3 | `logs_clean`  | **PASS** | 0 | 0 | player.log (whole log) |
| 4 | `memory`  | **PASS** | `{"server_mib_per_min": 0.283, "server_mib_first": 22.4, "server_mib_last": 65.1, "client_max_used_memory_bytes": {"0": 683952725, "1": 677865975, "2": 674524807}}` | `{"max_server_mib_per_min": 2.0}` | docker stats MemUsage of the scratch game server (5 s), least-squares slope (366 samples) |
| 5 | `entities`  | **PASS** | `{"first_quarter_mean": 263.6, "last_quarter_mean": 261.3, "growth_ratio": -0.0089}` | `{"max_growth_ratio": 0.1}` | /debug/entities count (first vs last quarter of the run) |
| 6 | `tick`  | **PASS** | `{"min_achieved_hz": 59.84, "tick_p99_ms_bucket_upper": 1.0, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 7 | `kcp`  | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 8 | `render_jumps`  | **PASS** | `{"local_major": 0, "local_minor": 0, "remote_major": 1, "remote_minor": 8, "server_teleport": 4492, "host_stall": 0, "local_respawn": 1, "per_client_min": {"local_major": 0.0, "local_minor": 0.0, "remote_major": 0.006, "remote_minor": 0.044}, "by_type": {"mob": 8, "player": 1}}` | `{"local_major": 0, "remote_major_per_client_min": 2.0, "local_minor_per_client_min": 30.0, "remote_minor_per_client_min": 30.0, "major_step": 1.0}` | client per-frame rendered step vs max_speed x dt x factor + slack (RenderJumpDetector) (every rendered frame, every replicated entity) |
| 9 | `snapshots`  | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 71.1, "max_gap_ms": 182.2, "ok": true}, "1": {"rate_hz": 15.0, "p99_gap_ms": 71.0, "max_gap_ms": 185.5, "ok": true}, "2": {"rate_hz": 15.0, "p99_gap_ms": 71.1, "max_gap_ms": 221.1, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 11 | `prediction_snaps` local prediction hard snaps per client-minute | **PASS** | `{"0": {"snaps": 100, "explained_by_server_teleport": 86, "unexplained": 14, "server_teleports": 87, "seconds": 3600.0, "unexplained_per_min": 0.23, "max_correction": 27.81928}, "1": {"snaps": 146, "explained_by_server_teleport": 123, "unexplained": 23, "server_teleports": 121, "seconds": 3600.0, "un` | `{"max_unexplained_per_client_min": 4.0, "max_unexplained": null, "expected_explained": null, "match_window_ticks": 60}` | client samples.ndjson pred.snaps rises vs server /debug/entities respawns and teleports of the same player, matched by world tick (20 Hz client samples, 5 Hz server samples) |
| 12 | `enemy_budget` live enemies never exceed the server's hard budget | **PASS** | `{"max_enemies_alive": 165, "max_alive_debug_entities": 165, "budget": [300], "budget_reached": false, "samples_over_cap_now": 0}` | `{"max": "budget reported by /status enemy_ai"}` | /status enemies_alive and enemy_ai budget=N; /debug/entities live mobs (1 Hz /status (2801 samples), server entity samples) |
| 13 | `entity_lifecycle` removed entities leave the screen; reused ids start at their spawn (C3) | **PASS** | `{"removed": 438210, "lingering": 0, "reused_ids_checked": 437877, "reused_drawn_elsewhere": 0, "samples_with_duplicate_ids": 0}` | `{"despawn_grace_s": 0.2, "reuse_tolerance": 1.1, "reuse_tolerance_by_type": {"projectile": 3.2}}` | client events.ndjson entity_added/entity_removed (C3) vs samples.ndjson rendered entities (rendered samples at 20 Hz) |
| 14 | `cross_client_convergence` clients draw a remote entity in the same place at the same render tick (C4) | **PASS** | `{"pairs": 103605439, "p50": 0.0, "p95": 0.0037, "max": 0.8877, "skipped_near_server_teleport": 94736, "skipped_ticks_backwards": 0, "skipped_client_gap_samples": 0}` | `{"p95": 0.35, "max": 1.0, "teleport_window_s": 0.5}` | samples.ndjson rendered remote positions keyed by render_tick (C4), client pairs (client 20 Hz) |
| 15 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **PASS** | `{"run_id": "20261222T040831Z-S09-hnio", "factory": "c706d263d74abc7db6463bdb16f4d7dcf517a9ce", "server": "2daf9cc7714dc182ada9cfe764ecb1851525632a", "server_image": "sha256:1565857b205276c099f002268f56a715d3c5e81ff2fc84121bcb0456cc27b074", "server_image_revision": "2daf9cc7714dc182ada9cfe764ecb18515` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 16 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 2.0, "free_mem_mb": 18744}, "load_end": {"cpu_load_pct": 6.0, "free_mem_mb": 19012}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 17 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INFO** | `{"fired": [], "samples": 752, "samples_in_window": 728, "anydesk_cpu_pct": {"mean": 0.0, "max": 0.0}, "g3": {"threshold_pct": 0.5, "baseline": {"mean_pct": 0.0, "max_pct": 0.0, "samples": 24, "sample_s": 120.0, "g3_threshold_pct": 0.5, "label": "policy, unvalidated"}, "label": "policy, unvalidated"}` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (728 samples in window) |

## Details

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
    "2026-12-22T04:13:39.845Z",
    "2026-12-22T05:14:29.845Z"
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
      "max": 62.89
    },
    "guard_own_cpu_pct": {
      "mean": 0.0245,
      "max": 0.1089
    },
    "new_processes_per_interval_max": 18
  },
  "guard_not_applicable": [],
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 2800,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 59.992,
    "max_window_deviation_pct": 7.44,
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
    "events": 132,
    "no_anydesk": null,
    "errors": [],
    "paths": {
      "ad_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\ad.trace",
      "connection_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\connection_trace.txt"
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.0245,
      "max": 0.1089
    },
    "python_threads_cpu_pct_of_host": 0.001,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": true,
      "lines": 0,
      "since": "2026-12-22T03:11:42.276Z",
      "source": "ad.trace"
    }
  },
  "preflight_failed": [],
  "preflight_not_applicable": [],
  "anydesk_outgoing_sessions": {
    "sessions": [],
    "count_events": 1,
    "active_s_in_window": 0.0,
    "active_fraction_of_window": 0.0,
    "source": "host/ad-trace-excerpt.txt + host/anydesk-events.ndjson"
  },
  "proc_sampler": {
    "samples": 3727,
    "processes": [
      {
        "name": "IndieRPGMMOAdventure",
        "samples_in_top": 10719,
        "mean_pct": 11.65,
        "max_pct": 19.11,
        "seconds_above_5_pct": 10710
      },
      {
        "name": "cleanmgr",
        "samples_in_top": 49,
        "mean_pct": 2.223,
        "max_pct": 4.52,
        "seconds_above_5_pct": 0
      },
      {
        "name": "JONSBO PC Monitor",
        "samples_in_top": 3686,
        "mean_pct": 1.2,
        "max_pct": 4.04,
        "seconds_above_5_pct": 0
      },
      {
        "name": "Orca",
        "samples_in_top": 1843,
        "mean_pct": 0.404,
        "max_pct": 3.96,
        "seconds_above_5_pct": 0
      },
      {
        "name": "claude",
        "samples_in_top": 432,
        "mean_pct": 0.159,
        "max_pct": 2.48,
        "seconds_above_5_pct": 0
      },
      {
        "name": "python",
        "samples_in_top": 795,
        "mean_pct": 0.095,
        "max_pct": 2.1,
        "seconds_above_5_pct": 0
      },
      {
        "name": "sihost",
        "samples_in_top": 11,
        "mean_pct": 0.585,
        "max_pct": 2.01,
        "seconds_above_5_pct": 0
      },
      {
        "name": "orca-sidecar",
        "samples_in_top": 270,
        "mean_pct": 0.303,
        "max_pct": 1.62,
        "seconds_above_5_pct": 0
      }
    ],
    "hottest_seconds": [
      {
        "epoch": 1797913869.118,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 19.11
      },
      {
        "epoch": 1797913816.56,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.96
      },
      {
        "epoch": 1797915063.138,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.61
      },
      {
        "epoch": 1797913514.387,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.52
      },
      {
        "epoch": 1797915137.947,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.46
      },
      {
        "epoch": 1797913463.851,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.26
      },
      {
        "epoch": 1797914743.675,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.25
      },
      {
        "epoch": 1797914909.466,
        "name": "IndieRPGMMOAdventure",
        "cpu_pct": 18.23
      }
    ],
    "cost": {
      "schema": "rpg.testlab.hostguard.v1",
      "interval_s": 1.0,
      "top_n": 10,
      "samples": 3727,
      "errors": [],
      "sampler_cpu_pct_of_host": {
        "mean": 0.1136,
        "max": 0.4977
      },
      "sweep_ms": {
        "mean": 23.0,
        "max": 121.1
      },
      "note": "evidence only (INFO); cost is the sampler process, not the WMI provider or the Python reader"
    }
  }
}
```

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `f8f74c01-ef48-4af6-ace8-e1050fb9824f` | completed | 2.5/3.5/4.4 | 54085 | 182.2 | 701 (local 100) | 100 | 6 |
| 1 | `95e1fab1-47ed-40e7-b94d-4be5e851a2dd` | completed | 2.5/3.5/4.4 | 54071 | 185.5 | 1701 (local 146) | 146 | 6 |
| 2 | `640d6d21-0cec-413e-81b5-f2c2faf387a5` | completed | 2.5/3.5/4.4 | 54050 | 221.1 | 2099 (local 198) | 198 | 6 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 19150 | 0 | 0 |
| 1 | 0 | - / - / - | 18625 | 0 | 0 |
| 2 | 0 | - / - / - | 18861 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
