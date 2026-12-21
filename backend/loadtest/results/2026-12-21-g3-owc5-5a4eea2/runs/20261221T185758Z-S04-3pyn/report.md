# Testlab run 20261221T185758Z-S04-3pyn

**Outcome: PASS** (exit 0) - scenario `S04` v4: Combat: scripted projectile casts through the real cast path damage enemies

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

Analysis of run `20261221T185758Z-S04-3pyn` at 20261221T190018Z by factory `c706d263d7`; provenance **PASS**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `develop` @ `5a4eea260c` (dirty) - <vm home>/g3c5-server |
| client | `HEAD` @ `f3cf87fc33` (dirty) - ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win |
| factory | `` @ `c706d263d7` - ${RPG_FACTORY_WORKSPACE}\rpg-factory |
| player | ${RPG_FACTORY_WORKSPACE}\.testlab-runs\builds\g3win-client-f3cf87f\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in ${RPG_FACTORY_WORKSPACE}\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | reused healthy scratch stack (settings unchanged) |
| stack | docker restart rpgs-gameserver (fresh world for this scenario) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 79, "entities_failed": 0, "status": 44, "status_failed": 0, "stats": 6}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world`  | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **PASS** | `{"spawns": 6, "judged": 6, "unjudged": 0, "overlapping": 0, "min_nearest": 2.113}` | `{"min_distance": 0.5, "max_overlapping": 0}` | server /debug/entities: first appearance or respawn (dead -> alive, or HP from below half to full) of each player, distance to every other live player in the same sample (64 server samples) |
| 3 | `completed`  | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 4 | `logs_clean`  | **PASS** | 0 | 0 | player.log (whole log) |
| 5 | `combat`  | **PASS** | `{"casts": 143, "enemies_damaged": 6, "enemies_damaged_then_gone": 3, "debug_entities_sample_hz": 1.43, "status_attack_kills_delta": 6, "entity_killed_delta": 81, "enemies_killed_by_casters": 75}` | `{"min_damaged": 3}` | /metrics gameserver_events_published_total{type=entity_killed} delta minus /status attack_kills delta (enemy-on-player kills); /debug/entities HP as INFO (2 metrics scrapes; status 1 Hz; debug entities 1.43 Hz) |
| 6 | `render_jumps`  | **PASS** | `{"local_major": 0, "local_minor": 0, "remote_major": 0, "remote_minor": 0, "server_teleport": 16, "host_stall": 0, "per_client_min": {"local_major": 0.0, "local_minor": 0.0, "remote_major": 0.0, "remote_minor": 0.0}, "by_type": {}}` | `{"local_major": 0, "remote_major_per_client_min": 2.0, "local_minor_per_client_min": 30.0, "remote_minor_per_client_min": 30.0, "major_step": 1.0}` | client per-frame rendered step vs max_speed x dt x factor + slack (RenderJumpDetector) (every rendered frame, every replicated entity) |
| 7 | `snapshots`  | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 77.6, "max_gap_ms": 99.3, "ok": true}, "1": {"rate_hz": 15.0, "p99_gap_ms": 84.6, "max_gap_ms": 105.3, "ok": true}, "2": {"rate_hz": 15.0, "p99_gap_ms": 80.1, "max_gap_ms": 105.0, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 8 | `kcp`  | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 9 | `tick`  | **PASS** | `{"min_achieved_hz": 59.98, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 10 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 11 | `prediction_snaps` local prediction hard snaps per client-minute | **PASS** | `{"0": {"snaps": 2, "explained_by_server_teleport": 1, "unexplained": 1, "server_teleports": 1, "seconds": 40.0, "unexplained_per_min": 1.5, "max_correction": 2.34608436}, "1": {"snaps": 2, "explained_by_server_teleport": 1, "unexplained": 1, "server_teleports": 1, "seconds": 40.0, "unexplained_per_m` | `{"max_unexplained_per_client_min": 4.0, "max_unexplained": null, "expected_explained": null, "match_window_ticks": 60}` | client samples.ndjson pred.snaps rises vs server /debug/entities respawns and teleports of the same player, matched by world tick (20 Hz client samples, 5 Hz server samples) |
| 12 | `enemy_budget` live enemies never exceed the server's hard budget | **PASS** | `{"max_enemies_alive": 165, "max_alive_debug_entities": 165, "budget": [300], "budget_reached": false, "samples_over_cap_now": 0}` | `{"max": "budget reported by /status enemy_ai"}` | /status enemies_alive and enemy_ai budget=N; /debug/entities live mobs (1 Hz /status (32 samples), server entity samples) |
| 13 | `entity_lifecycle` removed entities leave the screen; reused ids start at their spawn (C3) | **PASS** | `{"removed": 2018, "lingering": 0, "reused_ids_checked": 1898, "reused_drawn_elsewhere": 0, "samples_with_duplicate_ids": 0}` | `{"despawn_grace_s": 0.2, "reuse_tolerance": 1.1, "reuse_tolerance_by_type": {"projectile": 3.2}}` | client events.ndjson entity_added/entity_removed (C3) vs samples.ndjson rendered entities (rendered samples at 20 Hz) |
| 14 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **PASS** | `{"run_id": "20261221T185758Z-S04-3pyn", "factory": "c706d263d74abc7db6463bdb16f4d7dcf517a9ce", "server": "5a4eea260c12a1cddf5eb7a90ff28a996b3ac8cc", "server_image": "sha256:975faa443ed0fed53f60aa370a3dc091b0f677f9ffa7ca4c980bc9cc3e5e4ea8", "server_image_revision": "5a4eea260c12a1cddf5eb7a90ff28a996b` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 15 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 4.0, "free_mem_mb": 21218}, "load_end": {"cpu_load_pct": 0.0, "free_mem_mb": 21625}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 16 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INFO** | `{"fired": [], "samples": 24, "samples_in_window": 18, "anydesk_cpu_pct": {"mean": 0.0, "max": 0.0}, "g3": {"threshold_pct": 0.5, "baseline": null, "label": "policy, unvalidated"}, "host_cpu_pct": {"mean": 26.24, "max": 49.56}, "guard_own_cpu_pct": {"mean": 0.0224, "max": 0.1403}, "new_processes_per_` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (18 samples in window) |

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
    "2026-12-21T18:58:43.478Z",
    "2026-12-21T19:00:13.478Z"
  ],
  "stats": {
    "samples": 24,
    "samples_in_window": 18,
    "anydesk_cpu_pct": {
      "mean": 0.0,
      "max": 0.0
    },
    "g3": {
      "threshold_pct": 0.5,
      "baseline": null,
      "label": "policy, unvalidated"
    },
    "host_cpu_pct": {
      "mean": 26.24,
      "max": 49.56
    },
    "guard_own_cpu_pct": {
      "mean": 0.0224,
      "max": 0.1403
    },
    "new_processes_per_interval_max": 0
  },
  "guard_not_applicable": [],
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 31,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 59.851,
    "max_window_deviation_pct": 6.87,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 24,
    "events": 131,
    "no_anydesk": null,
    "errors": [],
    "paths": {
      "ad_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\ad.trace",
      "connection_trace": "<user home>\\AppData\\Roaming\\AnyDesk\\connection_trace.txt"
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.0224,
      "max": 0.1403
    },
    "python_threads_cpu_pct_of_host": 0.0039,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": true,
      "lines": 0,
      "since": "2026-12-21T17:58:15.882Z",
      "source": "ad.trace"
    }
  },
  "preflight_failed": null,
  "preflight_not_applicable": null,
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
  }
}
```

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `35cd93cb-c9c4-40a8-8f5d-3f763e5f3c95` | completed | 2.2/3.1/3.8 | 687 | 99.3 | 5 (local 2) | 2 | 6 |
| 1 | `a63381e0-405a-4504-bb40-faab103d7123` | completed | 2.2/3.0/3.8 | 670 | 105.3 | 5 (local 2) | 2 | 6 |
| 2 | `b4f64282-b817-436e-8a7f-6e159be908ff` | completed | 2.2/3.0/3.8 | 651 | 105.0 | 6 (local 2) | 2 | 6 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 187 | 0 | 0 |
| 1 | 0 | - / - / - | 187 | 0 | 0 |
| 2 | 0 | - / - / - | 187 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
