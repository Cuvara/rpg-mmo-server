# Testlab run 20261221T082108Z-S01-b98m

**Outcome: INCONCLUSIVE** (exit 2) - scenario `S01` v2: Bootstrap and readiness: three real clients join one world

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

Analysis of run `20261221T082108Z-S01-b98m` at 20261221T082304Z by factory `f96b28fec4`; provenance **INCONCLUSIVE**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `develop` @ `89d83ad610` (dirty) - /home/ubuntu/g3c3-server |
| client | `HEAD` @ `f3cf87fc33` (dirty) - C:\Workspaces\UnityIndie\.wt-client-g3win |
| factory | `` @ `f96b28fec4` - C:\Workspaces\UnityIndie\rpg-factory |
| player | C:\Workspaces\UnityIndie\.testlab-runs\builds\g3win-client-f3cf87f\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in C:\Workspaces\UnityIndie\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | stack.sh --scratch up --no-build exit=0 in 6.5s (settings changed) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 26, "entities_failed": 0, "status": 25, "status_failed": 0, "stats": 4}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world` every client reached IN WORLD | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **PASS** | `{"spawns": 3, "judged": 3, "unjudged": 0, "overlapping": 0, "min_nearest": 2.113}` | `{"min_distance": 0.5, "max_overlapping": 0}` | server /debug/entities: first appearance or respawn (dead -> alive, or HP from below half to full) of each player, distance to every other live player in the same sample (18 server samples) |
| 3 | `identities` three distinct Nakama users | **PASS** | 3 | 3 | client summary.json user_id (Nakama) (per client) |
| 4 | `one_server` all clients assigned the same game server | **PASS** | `["<stack host>:9300"]` | 1 address | player.log 'assigned to' (GatewayClient) (per client) |
| 5 | `players_online` server reports every client online | **PASS** | 3 | 3 | gameserver /status players_online (1 Hz, 12 samples, max) |
| 6 | `redis` one session per user, one server per map | **PASS** | `{"session_keys": 3, "map_members": 1}` | `{"session_keys": 3, "map_members": 1}` | redis SCAN session:* and SMEMBERS servers:map:<map> (taken while clients were in world) (once, mid-run) |
| 7 | `completed` every client ran the scenario to the end | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 8 | `logs_clean` no exception in any player log | **PASS** | 0 | 0 | player.log (whole log) |
| 9 | `snapshots` snapshots arrive at the world rate | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 69.9, "max_gap_ms": 74.3, "ok": true}, "1": {"rate_hz": 15.0, "p99_gap_ms": 70.0, "max_gap_ms": 71.4, "ok": true}, "2": {"rate_hz": 15.0, "p99_gap_ms": 70.1, "max_gap_ms": 77.0, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `kcp` no dropped datagrams or closed sessions | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 11 | `tick` server holds its tick rate | **PASS** | `{"min_achieved_hz": 59.98, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 12 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 13 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **INCONCLUSIVE** | `{"run_id": "20261221T082108Z-S01-b98m", "factory": "f96b28fec4a71f3350d816c6d970fabba8072ae3", "server": "89d83ad610f83470e29163d1b69cee5ea25cae9c", "server_image": "sha256:a498404c5129fed60f2fd106358ffe6464e3c3db85c0ee8073fd29e4571b5daf", "server_image_revision": "89d83ad610f83470e29163d1b69cee5ea2` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 14 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 7.0, "free_mem_mb": 17549}, "load_end": {"cpu_load_pct": 9.0, "free_mem_mb": 17595}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 15 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INFO** | `{"fired": [], "samples": 18, "samples_in_window": 13, "anydesk_cpu_pct": {"mean": 0.0, "max": 0.0}, "g3": {"threshold_pct": 0.5, "baseline": null, "label": "policy, unvalidated"}, "host_cpu_pct": {"mean": 30.52, "max": 58.41}, "guard_own_cpu_pct": {"mean": 0.0597, "max": 0.2018}, "new_processes_per_` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (13 samples in window) |

## Details

### provenance - INCONCLUSIVE

Rationale: evidence is only evidence for what it was recorded against; an analysis of a run whose provenance is missing or does not match cannot vouch for any commit

```json
{
  "problems": [
    "evidence file server/snapshot-trace.csv is not in the manifest (omitted, or never written)"
  ]
}
```

Artifacts: `C:\Workspaces\UnityIndie\.testlab-runs\runs\20261221T082108Z-S01-b98m\run.json`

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
    "2026-12-21T08:21:48.588Z",
    "2026-12-21T08:22:53.588Z"
  ],
  "stats": {
    "samples": 18,
    "samples_in_window": 13,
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
      "mean": 30.52,
      "max": 58.41
    },
    "guard_own_cpu_pct": {
      "mean": 0.0597,
      "max": 0.2018
    },
    "new_processes_per_interval_max": 0
  },
  "guard_not_applicable": [],
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 11,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 60.204,
    "max_window_deviation_pct": 7.79,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 18,
    "events": 168,
    "no_anydesk": null,
    "errors": [],
    "paths": {
      "ad_trace": "C:\\Users\\<user>\\AppData\\Roaming\\AnyDesk\\ad.trace",
      "connection_trace": "C:\\Users\\<user>\\AppData\\Roaming\\AnyDesk\\connection_trace.txt"
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.0597,
      "max": 0.2018
    },
    "python_threads_cpu_pct_of_host": 0.0069,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": true,
      "lines": 27,
      "since": "2026-12-21T07:21:27.555Z",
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
| 0 | `c4bdeb1b-ea32-4a8a-87c4-656bd784bd35` | completed | 2.2/3.0/3.8 | 310 | 74.3 | 1 (local 0) | 0 | 3 |
| 1 | `87a8f1a0-0319-4830-b9cb-3588462759ce` | completed | 2.2/3.0/3.7 | 295 | 71.4 | 1 (local 1) | 1 | 3 |
| 2 | `47131ae8-6ac5-4e07-b032-351639d6385c` | completed | 2.2/3.0/3.8 | 275 | 77.0 | 1 (local 0) | 0 | 3 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 62 | 0 | 0 |
| 1 | 0 | - / - / - | 62 | 0 | 0 |
| 2 | 0 | - / - / - | 62 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
