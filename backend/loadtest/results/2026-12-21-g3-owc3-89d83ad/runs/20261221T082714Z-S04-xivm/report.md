# Testlab run 20261221T082714Z-S04-xivm

**Outcome: FAIL** (exit 1) - scenario `S04` v3: Combat: scripted projectile casts through the real cast path damage enemies

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

Analysis of run `20261221T082714Z-S04-xivm` at 20261221T082928Z by factory `f96b28fec4`; provenance **PASS**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `develop` @ `89d83ad610` (dirty) - /home/ubuntu/g3c3-server |
| client | `HEAD` @ `f3cf87fc33` (dirty) - C:\Workspaces\UnityIndie\.wt-client-g3win |
| factory | `` @ `f96b28fec4` - C:\Workspaces\UnityIndie\rpg-factory |
| player | C:\Workspaces\UnityIndie\.testlab-runs\builds\g3win-client-f3cf87f\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in C:\Workspaces\UnityIndie\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | reused healthy scratch stack (settings unchanged) |
| stack | docker restart rpgs-gameserver (fresh world for this scenario) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 79, "entities_failed": 0, "status": 43, "status_failed": 0, "stats": 7}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world`  | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **PASS** | `{"spawns": 5, "judged": 5, "unjudged": 0, "overlapping": 0, "min_nearest": 1.665}` | `{"min_distance": 0.5, "max_overlapping": 0}` | server /debug/entities: first appearance or respawn (dead -> alive, or HP from below half to full) of each player, distance to every other live player in the same sample (65 server samples) |
| 3 | `completed`  | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 4 | `logs_clean`  | **PASS** | 0 | 0 | player.log (whole log) |
| 5 | `combat`  | **FAIL** | `{"casts": 143, "enemies_damaged": 1, "enemies_damaged_then_gone": 1, "status_attack_kills_delta": 5}` | `{"min_damaged": 3}` | client casts (scripted, real projectile cast path) vs server enemy HP in /debug/entities (server 5 Hz) |
| 6 | `render_jumps`  | **PASS** | `{"local_major": 0, "local_minor": 0, "remote_major": 0, "remote_minor": 0, "server_teleport": 13, "host_stall": 0, "per_client_min": {"local_major": 0.0, "local_minor": 0.0, "remote_major": 0.0, "remote_minor": 0.0}, "by_type": {}}` | `{"local_major": 0, "remote_major_per_client_min": 2.0, "local_minor_per_client_min": 30.0, "remote_minor_per_client_min": 30.0, "major_step": 1.0}` | client per-frame rendered step vs max_speed x dt x factor + slack (RenderJumpDetector) (every rendered frame, every replicated entity) |
| 7 | `snapshots`  | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 70.6, "max_gap_ms": 83.0, "ok": true}, "1": {"rate_hz": 15.0, "p99_gap_ms": 70.3, "max_gap_ms": 80.5, "ok": true}, "2": {"rate_hz": 15.0, "p99_gap_ms": 70.2, "max_gap_ms": 81.3, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 8 | `kcp`  | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 9 | `tick`  | **PASS** | `{"min_achieved_hz": 59.97, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 10 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 11 | `prediction_snaps` local prediction hard snaps per client-minute | **PASS** | `{"0": {"snaps": 2, "explained_by_server_teleport": 1, "unexplained": 1, "server_teleports": 1, "seconds": 40.0, "unexplained_per_min": 1.5, "max_correction": 2.34608436}, "1": {"snaps": 2, "explained_by_server_teleport": 1, "unexplained": 1, "server_teleports": 1, "seconds": 40.0, "unexplained_per_m` | `{"max_unexplained_per_client_min": 4.0, "max_unexplained": null, "expected_explained": null, "match_window_ticks": 60}` | client samples.ndjson pred.snaps rises vs server /debug/entities respawns and teleports of the same player, matched by world tick (20 Hz client samples, 5 Hz server samples) |
| 12 | `enemy_budget` live enemies never exceed the server's hard budget | **PASS** | `{"max_enemies_alive": 165, "max_alive_debug_entities": 165, "budget": [300], "budget_reached": false, "samples_over_cap_now": 0}` | `{"max": "budget reported by /status enemy_ai"}` | /status enemies_alive and enemy_ai budget=N; /debug/entities live mobs (1 Hz /status (30 samples), server entity samples) |
| 13 | `entity_lifecycle` removed entities leave the screen; reused ids start at their spawn (C3) | **PASS** | `{"removed": 1745, "lingering": 0, "reused_ids_checked": 1620, "reused_drawn_elsewhere": 0, "samples_with_duplicate_ids": 0}` | `{"despawn_grace_s": 0.2, "reuse_tolerance": 1.1, "reuse_tolerance_by_type": {"projectile": 3.2}}` | client events.ndjson entity_added/entity_removed (C3) vs samples.ndjson rendered entities (rendered samples at 20 Hz) |
| 14 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **PASS** | `{"run_id": "20261221T082714Z-S04-xivm", "factory": "f96b28fec4a71f3350d816c6d970fabba8072ae3", "server": "89d83ad610f83470e29163d1b69cee5ea25cae9c", "server_image": "sha256:a498404c5129fed60f2fd106358ffe6464e3c3db85c0ee8073fd29e4571b5daf", "server_image_revision": "89d83ad610f83470e29163d1b69cee5ea2` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 15 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 10.0, "free_mem_mb": 17546}, "load_end": {"cpu_load_pct": 10.0, "free_mem_mb": 17572}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 16 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INFO** | `{"fired": [], "samples": 22, "samples_in_window": 18, "anydesk_cpu_pct": {"mean": 0.0, "max": 0.0}, "g3": {"threshold_pct": 0.5, "baseline": null, "label": "policy, unvalidated"}, "host_cpu_pct": {"mean": 36.83, "max": 59.03}, "guard_own_cpu_pct": {"mean": 0.0676, "max": 0.2651}, "new_processes_per_` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (18 samples in window) |

## Details

### combat - FAIL

Rationale: casts sent through the production input path must damage enemies on the server

```json
{}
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
    "2026-12-21T08:27:53.076Z",
    "2026-12-21T08:29:23.076Z"
  ],
  "stats": {
    "samples": 22,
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
      "mean": 36.83,
      "max": 59.03
    },
    "guard_own_cpu_pct": {
      "mean": 0.0676,
      "max": 0.2651
    },
    "new_processes_per_interval_max": 0
  },
  "guard_not_applicable": [],
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 29,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 60.051,
    "max_window_deviation_pct": 6.97,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 22,
    "events": 168,
    "no_anydesk": null,
    "errors": [],
    "paths": {
      "ad_trace": "C:\\Users\\<user>\\AppData\\Roaming\\AnyDesk\\ad.trace",
      "connection_trace": "C:\\Users\\<user>\\AppData\\Roaming\\AnyDesk\\connection_trace.txt"
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.0676,
      "max": 0.2651
    },
    "python_threads_cpu_pct_of_host": 0.007,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": true,
      "lines": 27,
      "since": "2026-12-21T07:27:33.267Z",
      "source": "ad.trace"
    }
  },
  "preflight_failed": null,
  "preflight_not_applicable": null,
  "anydesk_outgoing_sessions": {
    "sessions": [],
    "count_events": 19,
    "active_s_in_window": 0.0,
    "active_fraction_of_window": 0.0,
    "source": "host/ad-trace-excerpt.txt + host/anydesk-events.ndjson"
  }
}
```

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `233ea88f-e2f0-4485-91cd-ed4e634bcc68` | completed | 2.4/3.3/4.1 | 688 | 83.0 | 4 (local 2) | 2 | 6 |
| 1 | `48d73712-7227-445a-a274-4ea4528b3fbf` | completed | 2.4/3.3/4.2 | 670 | 80.5 | 4 (local 2) | 2 | 6 |
| 2 | `aa0fc022-c33e-4cf9-ab6d-ccd4f3c665cf` | completed | 2.4/3.3/4.2 | 651 | 81.3 | 5 (local 1) | 1 | 6 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 175 | 0 | 0 |
| 1 | 0 | - / - / - | 174 | 0 | 0 |
| 2 | 0 | - / - / - | 177 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
