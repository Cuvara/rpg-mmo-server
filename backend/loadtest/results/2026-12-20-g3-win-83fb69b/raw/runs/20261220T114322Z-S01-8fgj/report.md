# Testlab run 20261220T114322Z-S01-8fgj

**Outcome: INVALID** (exit 2) - scenario `S01` v2: Bootstrap and readiness: three real clients join one world

> **INVALID: the host was not clean while this run was measured** (guards G5). This is not a verdict on the candidate: no timing result below can be read as PASS, and a FAIL in the table is kept as evidence.

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

**Qualified by:**

- invalid: guard G5 fired (guard blind: more than 3 consecutive intervals without a sample): AnyDesk log identity unavailable at 2026-12-20T11:43:56.657Z; AnyDesk log identity unavailable at 2026-12-20T11:44:01.676Z; AnyDesk log identity unavailable at 2026-12-20T11:44:06.734Z; AnyDesk log identity unavailable at 2026-12-20T11:44:11.788Z; AnyDesk log identity unavailable at 2026-12-20T11:44
- host: 55 host-wide stall(s) (frames >= 250 ms in two or more player processes at once): timing checks they explain are INCONCLUSIVE; rerun on a quiet host for representative timing

Analysis of run `20261220T114322Z-S01-8fgj` at 20261220T114505Z by factory `unknown`; provenance **INCONCLUSIVE**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `HEAD` @ `83fb69bf09` (dirty) - /home/ubuntu/g3-win-soak/rpg-mmo-server |
| client | `` @ `` - C:\g3\ws\IndieRPGMMOAdventure |
| factory | `` @ `` - C:\g3\ws\rpg-factory |
| player | C:\g3\player\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in C:\Workspaces\UnityIndie\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | reused healthy scratch stack (settings unchanged) |
| stack | docker restart rpgs-gameserver (fresh world for this scenario) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 204, "entities_failed": 0, "status": 63, "status_failed": 0, "stats": 9}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world` every client reached IN WORLD | **PASS** | 2 | 2 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **PASS** | `{"spawns": 4, "judged": 4, "unjudged": 0, "overlapping": 0, "min_nearest": 2.115}` | `{"min_distance": 0.5, "max_overlapping": 0}` | server /debug/entities: first appearance or respawn (dead -> alive, or HP from below half to full) of each player, distance to every other live player in the same sample (60 server samples) |
| 3 | `identities` three distinct Nakama users | **PASS** | 2 | 2 | client summary.json user_id (Nakama) (per client) |
| 4 | `one_server` all clients assigned the same game server | **PASS** | `["<stack host>:9300"]` | 1 address | player.log 'assigned to' (GatewayClient) (per client) |
| 5 | `players_online` server reports every client online | **PASS** | 2 | 2 | gameserver /status players_online (1 Hz, 12 samples, max) |
| 6 | `redis` one session per user, one server per map | **PASS** | `{"session_keys": 2, "map_members": 1}` | `{"session_keys": 2, "map_members": 1}` | redis SCAN session:* and SMEMBERS servers:map:<map> (taken while clients were in world) (once, mid-run) |
| 7 | `completed` every client ran the scenario to the end | **PASS** | 2 | 2 | client summary.json outcome (per client) |
| 8 | `logs_clean` no exception in any player log | **PASS** | 0 | 0 | player.log (whole log) |
| 9 | `snapshots` snapshots arrive at the world rate | **INCONCLUSIVE** | `{"0": {"rate_hz": 15.6, "max_gap_ms": 1277.2, "ok": "host stall", "gaps_in_host_stall": 25}, "1": {"rate_hz": 14.87, "max_gap_ms": 1037.2, "ok": "host stall", "gaps_in_host_stall": 32}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `kcp` no dropped datagrams or closed sessions | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 11 | `tick` server holds its tick rate | **PASS** | `{"min_achieved_hz": 59.98, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 12 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 13 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **INCONCLUSIVE** | `{"run_id": "20261220T114322Z-S01-8fgj", "factory": null, "server": "83fb69bf0935b70b202329b5e403265df13d648d", "server_image": "sha256:1a9a58abb27039318efd833b87157d20175d8a4c1cc1f84f7612af6b008b8328", "server_image_revision": "83fb69bf0935b70b202329b5e403265df13d648d", "client": "f3cf87fc330933625c` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 14 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 55, "host_stalls_info_30ms": 5, "single_process_freezes_1s": 0, "clients_with_frames": 2, "load_start": {"cpu_load_pct": 1.0, "free_mem_mb": 5061}, "load_end": {"cpu_load_pct": 1.0, "free_mem_mb": 5046}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 15 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INVALID** | `{"fired": ["G5"]}` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (13 samples in window) |

## Details

### snapshots - INCONCLUSIVE

Rationale: snapshots ship at SIM_WORLD_HZ; a long gap is a visible freeze followed by a catch-up jump

```json
{}
```

Artifacts: `C:\g3\runs\runs\20261220T114322Z-S01-8fgj\client-0\snapshots.ndjson`, `C:\g3\runs\runs\20261220T114322Z-S01-8fgj\client-1\snapshots.ndjson`

### provenance - INCONCLUSIVE

Rationale: evidence is only evidence for what it was recorded against; an analysis of a run whose provenance is missing or does not match cannot vouch for any commit

```json
{
  "problems": [
    "provenance.factory.sha missing (the harness and checks that produced the evidence)"
  ]
}
```

Artifacts: `C:\g3\runs\runs\20261220T114322Z-S01-8fgj\run.json`

### host_quiet - INFO

Rationale: a stall shared by separate processes is the host, not the game; checks it explains are INCONCLUSIVE, and the run should be repeated on a quiet host

```json
{
  "stalls": [
    [
      -0.02,
      0.41,
      [
        0,
        1
      ]
    ],
    [
      0.09,
      0.55,
      [
        0,
        1
      ]
    ],
    [
      0.39,
      0.78,
      [
        0,
        1
      ]
    ],
    [
      0.55,
      1.03,
      [
        0,
        1
      ]
    ],
    [
      0.78,
      1.15,
      [
        0,
        1
      ]
    ],
    [
      1.15,
      1.56,
      [
        0,
        1
      ]
    ],
    [
      1.14,
      1.65,
      [
        0,
        1
      ]
    ],
    [
      1.56,
      1.94,
      [
        0,
        1
      ]
    ],
    [
      1.54,
      2.1,
      [
        0,
        1
      ]
    ],
    [
      1.94,
      2.27,
      [
        0,
        1
      ]
    ],
    [
      2.27,
      3.09,
      [
        0,
        1
      ]
    ],
    [
      2.09,
      3.15,
      [
        0,
        1
      ]
    ],
    [
      3.56,
      3.96,
      [
        0,
        1
      ]
    ],
    [
      3.17,
      4.16,
      [
        0,
        1
      ]
    ],
    [
      3.96,
      4.38,
      [
        0,
        1
      ]
    ],
    [
      4.19,
      4.71,
      [
        0,
        1
      ]
    ],
    [
      4.38,
      4.79,
      [
        0,
        1
      ]
    ],
    [
      4.71,
      5.18,
      [
        0,
        1
      ]
    ],
    [
      4.79,
      5.25,
      [
        0,
        1
      ]
    ],
    [
      5.18,
      5.69,
      [
        0,
        1
      ]
    ]
  ],
  "info_stalls_30ms": {
    "rule": ">= 30 ms frames ending within 50 ms in >= 2 client processes; INFO",
    "largest": [
      {
        "start_st": 13.54,
        "end_st": 14.854,
        "clients": [
          0,
          1
        ],
        "frames": 3,
        "max_ms": 1277.8
      },
      {
        "start_st": 2.095,
        "end_st": 3.152,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 1057.8
      },
      {
        "start_st": 7.278,
        "end_st": 7.818,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 526.4
      },
      {
        "start_st": 9.84,
        "end_st": 10.364,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 524.0
      },
      {
        "start_st": 5.177,
        "end_st": 5.708,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 510.6
      }
    ]
  },
  "single_process_freezes": {
    "rule": "one client frame >= 1000 ms outside a graded host-wide stall; INFO, never PRODUCT",
    "events": []
  },
  "long_single_frames": [
    {
      "client": 0,
      "st": 3.15,
      "dt_ms": 1057.8,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 14.37,
      "dt_ms": 1037.3,
      "nearest_guard_event": null
    },
    {
      "client": 0,
      "st": 14.82,
      "dt_ms": 1277.8,
      "nearest_guard_event": null
    }
  ]
}
```

### host_guard - INVALID

Rationale: a contaminated window cannot show that the game, not the host, caused or avoided a freeze; policy limits in testlab/docs/THRESHOLDS.md

```json
{
  "fired": [
    {
      "id": "G5",
      "rule": "guard blind: more than 3 consecutive intervals without a sample",
      "count": 13,
      "evidence": [
        "AnyDesk log identity unavailable at 2026-12-20T11:43:56.657Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:01.676Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:06.734Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:11.788Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:16.796Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:21.826Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:26.869Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:31.937Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:36.961Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:41.970Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:46.973Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:44:51.974Z"
      ]
    }
  ],
  "window_utc": [
    "2026-12-20T11:43:56.592Z",
    "2026-12-20T11:45:01.592Z"
  ],
  "stats": {
    "samples": 20,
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
      "mean": 80.58,
      "max": 100.0
    },
    "guard_own_cpu_pct": {
      "mean": 0.2875,
      "max": 1.8726
    },
    "new_processes_per_interval_max": 0
  },
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 11,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 61.801,
    "max_window_deviation_pct": 5.28,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 20,
    "events": 20,
    "errors": [],
    "paths": {
      "ad_trace": null,
      "connection_trace": null
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.2875,
      "max": 1.8726
    },
    "python_threads_cpu_pct_of_host": 0.0081,
    "note": "the sampler's CPU is its own process; the WMI provider that answers the AnyDesk command-line query runs in a system process and is not included",
    "ad_trace_excerpt": {
      "written": false,
      "why": "no ad.trace found"
    }
  },
  "preflight_failed": null,
  "preflight_not_applicable": null,
  "anydesk_outgoing_sessions": {
    "sessions": [],
    "count_events": 0,
    "active_s_in_window": 0.0,
    "active_fraction_of_window": 0.0,
    "source": "host/anydesk-events.ndjson",
    "note": "no `Session count` line found: viewer session ends are unknown"
  }
}
```

Artifacts: `C:\g3\runs\runs\20261220T114322Z-S01-8fgj\host\guard.ndjson`

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `09671c4c-a792-4dd6-b04a-a6795654c01c` | completed | 520.5/1277.8/1277.8 | 285 | 1277.2 | 22 (local 0) | 1 | 3 |
| 1 | `cea2a2de-1385-4524-9621-dd17c706d99c` | completed | 416.7/824.7/1037.3 | 519 | 1037.2 | 0 (local 0) | 1 | 2 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 3 | 20 | 5 |
| 1 | 0 | - / - / - | 3 | 20 | 4 |

| client | scenario s | frame ms | main thread ms | GC alloc B | gen0 collections (frame + previous) |
|---|---|---|---|---|---|
| 0 | 0.11 | 433.3 | 433.267 | - | 0 |
| 0 | 0.55 | 461.9 | 461.833 | - | 1 |
| 0 | 1.03 | 482.5 | 482.483 | - | 1 |
| 0 | 1.65 | 509.1 | 509.163 | - | 0 |
| 0 | 2.1 | 551.4 | 551.366 | - | 0 |
| 0 | 3.15 | 1057.8 | 1057.761 | - | 0 |
| 0 | 4.16 | 984.7 | 984.726 | - | 1 |
| 0 | 4.71 | 524.6 | 524.623 | - | 0 |
| 0 | 5.18 | 469.3 | 469.284 | - | 0 |
| 0 | 5.69 | 510.6 | 510.618 | - | 0 |
| 0 | 6.25 | 565.5 | 565.423 | - | 0 |
| 0 | 6.74 | 489.1 | 489.128 | - | 0 |
| 0 | 7.27 | 526.8 | 526.789 | - | 0 |
| 0 | 7.8 | 526.4 | 534.57 | - | 0 |
| 0 | 8.34 | 542.2 | 534.008 | - | 0 |
| 0 | 8.86 | 520.5 | 520.548 | - | 1 |
| 0 | 9.35 | 496.0 | 495.94 | - | 1 |
| 0 | 9.84 | 485.7 | 485.65 | - | 0 |
| 0 | 10.36 | 524.0 | 524.01 | - | 0 |
| 0 | 10.9 | 535.0 | 535.01 | - | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
