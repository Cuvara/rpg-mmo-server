# Testlab run 20261220T113919Z-S01-5mwi

**Outcome: INVALID** (exit 2) - scenario `S01` v2: Bootstrap and readiness: three real clients join one world

> **INVALID: the host was not clean while this run was measured** (guards G5). This is not a verdict on the candidate: no timing result below can be read as PASS, and a FAIL in the table is kept as evidence.

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

**Qualified by:**

- invalid: guard G5 fired (guard blind: more than 3 consecutive intervals without a sample): AnyDesk log identity unavailable at 2026-12-20T11:40:40.376Z; AnyDesk log identity unavailable at 2026-12-20T11:40:45.438Z; AnyDesk log identity unavailable at 2026-12-20T11:40:50.522Z; AnyDesk log identity unavailable at 2026-12-20T11:40:55.921Z; AnyDesk log identity unavailable at 2026-12-20T11:41
- host: 37 host-wide stall(s) (frames >= 250 ms in two or more player processes at once): timing checks they explain are INCONCLUSIVE; rerun on a quiet host for representative timing

Analysis of run `20261220T113919Z-S01-5mwi` at 20261220T114150Z by factory `unknown`; provenance **INCONCLUSIVE**.

## Build and environment

| Item | Value |
|---|---|
| server runtime | docker |
| server | `HEAD` @ `83fb69bf09` (dirty) - /home/ubuntu/g3-win-soak/rpg-mmo-server |
| client | `` @ `` - C:\g3\ws\IndieRPGMMOAdventure |
| factory | `` @ `` - C:\g3\ws\rpg-factory |
| player | C:\g3\player\StandaloneWindows64\IndieRPGMMOAdventure.exe (NDC.TestLab.dll f834274c8e0837aa) |
| player built from | `f3cf87fc33` + uncommitted changes in C:\Workspaces\UnityIndie\.wt-client-g3win at 20261220T082200Z defines ['CUVARA_TESTLAB'] |
| stack | stack.sh --scratch up --no-build exit=0 in 5.2s (settings changed) |
| stack host | external: the server stack ran on the stack host over SSH; the players, the host guard and the host load are this PC's (run.json `attribution`) |
| probe | `{"entities": 282, "entities_failed": 0, "status": 97, "status_failed": 0, "stats": 13}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world` every client reached IN WORLD | **PASS** | 3 | 3 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **PASS** | `{"spawns": 6, "judged": 6, "unjudged": 0, "overlapping": 0, "min_nearest": 1.899}` | `{"min_distance": 0.5, "max_overlapping": 0}` | server /debug/entities: first appearance or respawn (dead -> alive, or HP from below half to full) of each player, distance to every other live player in the same sample (40 server samples) |
| 3 | `identities` three distinct Nakama users | **PASS** | 3 | 3 | client summary.json user_id (Nakama) (per client) |
| 4 | `one_server` all clients assigned the same game server | **PASS** | `["<stack host>:9300"]` | 1 address | player.log 'assigned to' (GatewayClient) (per client) |
| 5 | `players_online` server reports every client online | **PASS** | 3 | 3 | gameserver /status players_online (1 Hz, 12 samples, max) |
| 6 | `redis` one session per user, one server per map | **PASS** | `{"session_keys": 3, "map_members": 1}` | `{"session_keys": 3, "map_members": 1}` | redis SCAN session:* and SMEMBERS servers:map:<map> (taken while clients were in world) (once, mid-run) |
| 7 | `completed` every client ran the scenario to the end | **PASS** | 3 | 3 | client summary.json outcome (per client) |
| 8 | `logs_clean` no exception in any player log | **PASS** | 0 | 0 | player.log (whole log) |
| 9 | `snapshots` snapshots arrive at the world rate | **INCONCLUSIVE** | `{"0": {"rate_hz": 15.33, "max_gap_ms": 1211.7, "ok": "host stall", "gaps_in_host_stall": 21}, "1": {"rate_hz": 14.53, "max_gap_ms": 2266.4, "ok": "host stall", "gaps_in_host_stall": 11}, "2": {"rate_hz": 14.33, "max_gap_ms": 2297.7, "ok": "host stall", "gaps_in_host_stall": 11}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `kcp` no dropped datagrams or closed sessions | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 11 | `tick` server holds its tick rate | **PASS** | `{"min_achieved_hz": 59.99, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 12 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 13 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **INCONCLUSIVE** | `{"run_id": "20261220T113919Z-S01-5mwi", "factory": null, "server": "83fb69bf0935b70b202329b5e403265df13d648d", "server_image": "sha256:1a9a58abb27039318efd833b87157d20175d8a4c1cc1f84f7612af6b008b8328", "server_image_revision": "83fb69bf0935b70b202329b5e403265df13d648d", "client": "f3cf87fc330933625c` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 14 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 37, "host_stalls_info_30ms": 5, "single_process_freezes_1s": 0, "clients_with_frames": 3, "load_start": {"cpu_load_pct": 5.0, "free_mem_mb": 5025}, "load_end": {"cpu_load_pct": 7.0, "free_mem_mb": 5009}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 15 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INVALID** | `{"fired": ["G5"]}` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (13 samples in window) |

## Details

### snapshots - INCONCLUSIVE

Rationale: snapshots ship at SIM_WORLD_HZ; a long gap is a visible freeze followed by a catch-up jump

```json
{}
```

Artifacts: `C:\g3\runs\runs\20261220T113919Z-S01-5mwi\client-0\snapshots.ndjson`, `C:\g3\runs\runs\20261220T113919Z-S01-5mwi\client-1\snapshots.ndjson`, `C:\g3\runs\runs\20261220T113919Z-S01-5mwi\client-2\snapshots.ndjson`

### provenance - INCONCLUSIVE

Rationale: evidence is only evidence for what it was recorded against; an analysis of a run whose provenance is missing or does not match cannot vouch for any commit

```json
{
  "problems": [
    "provenance.factory.sha missing (the harness and checks that produced the evidence)"
  ]
}
```

Artifacts: `C:\g3\runs\runs\20261220T113919Z-S01-5mwi\run.json`

### host_quiet - INFO

Rationale: a stall shared by separate processes is the host, not the game; checks it explains are INCONCLUSIVE, and the run should be repeated on a quiet host

```json
{
  "stalls": [
    [
      -0.95,
      0.12,
      [
        1,
        2
      ]
    ],
    [
      -0.8,
      0.15,
      [
        1,
        2
      ]
    ],
    [
      0.43,
      0.99,
      [
        0,
        1,
        2
      ]
    ],
    [
      0.13,
      1.16,
      [
        0,
        1,
        2
      ]
    ],
    [
      0.1,
      1.2,
      [
        0,
        1,
        2
      ]
    ],
    [
      1.52,
      2.13,
      [
        0,
        1,
        2
      ]
    ],
    [
      1.15,
      2.16,
      [
        0,
        1,
        2
      ]
    ],
    [
      1.2,
      2.26,
      [
        0,
        1,
        2
      ]
    ],
    [
      3.41,
      4.51,
      [
        0,
        2
      ]
    ],
    [
      2.26,
      4.56,
      [
        0,
        2
      ]
    ],
    [
      4.2,
      6.46,
      [
        0,
        1
      ]
    ],
    [
      5.81,
      6.51,
      [
        0,
        1
      ]
    ],
    [
      6.51,
      7.09,
      [
        0,
        2
      ]
    ],
    [
      6.18,
      7.22,
      [
        0,
        2
      ]
    ],
    [
      6.56,
      7.58,
      [
        0,
        1
      ]
    ],
    [
      7.09,
      7.72,
      [
        0,
        1
      ]
    ],
    [
      7.32,
      8.15,
      [
        0,
        2
      ]
    ],
    [
      7.72,
      8.3,
      [
        0,
        2
      ]
    ],
    [
      7.58,
      8.76,
      [
        0,
        1
      ]
    ],
    [
      8.3,
      8.88,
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
        "start_st": 2.261,
        "end_st": 4.572,
        "clients": [
          0,
          2
        ],
        "frames": 3,
        "max_ms": 2299.8
      },
      {
        "start_st": 4.203,
        "end_st": 6.507,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 2255.6
      },
      {
        "start_st": 0.105,
        "end_st": 1.205,
        "clients": [
          1,
          2
        ],
        "frames": 2,
        "max_ms": 1099.8
      },
      {
        "start_st": -0.953,
        "end_st": 0.154,
        "clients": [
          1,
          2
        ],
        "frames": 2,
        "max_ms": 1073.9
      },
      {
        "start_st": 1.153,
        "end_st": 2.162,
        "clients": [
          0,
          1
        ],
        "frames": 2,
        "max_ms": 1009.4
      }
    ]
  },
  "single_process_freezes": {
    "rule": "one client frame >= 1000 ms outside a graded host-wide stall; INFO, never PRODUCT",
    "events": []
  },
  "long_single_frames": [
    {
      "client": 2,
      "st": 0.12,
      "dt_ms": 1073.9,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 1.16,
      "dt_ms": 1035.2,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 1.2,
      "dt_ms": 1099.8,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 2.16,
      "dt_ms": 1009.4,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 2.26,
      "dt_ms": 1057.6,
      "nearest_guard_event": null
    },
    {
      "client": 0,
      "st": 3.35,
      "dt_ms": 1212.2,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 4.11,
      "dt_ms": 1948.3,
      "nearest_guard_event": null
    },
    {
      "client": 0,
      "st": 4.51,
      "dt_ms": 1101.9,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 4.56,
      "dt_ms": 2299.8,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 6.17,
      "dt_ms": 1379.8,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 6.46,
      "dt_ms": 2255.6,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 7.22,
      "dt_ms": 1045.1,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 7.58,
      "dt_ms": 1020.0,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 8.76,
      "dt_ms": 1173.2,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 9.15,
      "dt_ms": 1101.1,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 10.28,
      "dt_ms": 1135.6,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 10.79,
      "dt_ms": 1100.9,
      "nearest_guard_event": null
    },
    {
      "client": 1,
      "st": 11.9,
      "dt_ms": 1098.7,
      "nearest_guard_event": null
    },
    {
      "client": 2,
      "st": 12.48,
      "dt_ms": 1204.2,
      "nearest_guard_event": null
    },
    {
      "client": 0,
      "st": 14.71,
      "dt_ms": 1158.4,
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
        "AnyDesk log identity unavailable at 2026-12-20T11:40:40.376Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:40:45.438Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:40:50.522Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:40:55.921Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:00.964Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:06.010Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:11.096Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:16.139Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:21.213Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:26.220Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:31.222Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:41:36.230Z"
      ]
    }
  ],
  "window_utc": [
    "2026-12-20T11:40:37.055Z",
    "2026-12-20T11:41:42.055Z"
  ],
  "stats": {
    "samples": 29,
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
      "mean": 78.54,
      "max": 100.0
    },
    "guard_own_cpu_pct": {
      "mean": 0.2322,
      "max": 1.9948
    },
    "new_processes_per_interval_max": 0
  },
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 11,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 60.149,
    "max_window_deviation_pct": 5.95,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 29,
    "events": 29,
    "errors": [],
    "paths": {
      "ad_trace": null,
      "connection_trace": null
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.2322,
      "max": 1.9948
    },
    "python_threads_cpu_pct_of_host": 0.022,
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

Artifacts: `C:\g3\runs\runs\20261220T113919Z-S01-5mwi\host\guard.ndjson`

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `4e0af6ef-767a-4911-98c5-53fc99309021` | completed | 590.2/1212.2/1212.2 | 937 | 1211.7 | 1 (local 0) | 3 | 3 |
| 1 | `654d0dc5-f637-45e6-ace5-0340f4976062` | completed | 2255.6/2255.6/2255.6 | 359 | 2266.4 | 1 (local 0) | 1 | 3 |
| 2 | `34ec4bda-6741-4334-8090-42ccf2884527` | completed | 2299.8/2299.8/2299.8 | 274 | 2297.7 | 0 (local 0) | 0 | 2 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 3 | 20 | 6 |
| 1 | 0 | - / - / - | 3 | 12 | 5 |
| 2 | 0 | - / - / - | 3 | 12 | 6 |

| client | scenario s | frame ms | main thread ms | GC alloc B | gen0 collections (frame + previous) |
|---|---|---|---|---|---|
| 0 | 0.46 | 501.8 | 501.824 | - | 1 |
| 0 | 0.99 | 559.3 | 559.349 | - | 1 |
| 0 | 1.51 | 522.9 | 522.889 | - | 0 |
| 0 | 2.13 | 617.5 | 617.478 | - | 0 |
| 0 | 3.35 | 1212.2 | 1212.181 | - | 0 |
| 0 | 4.51 | 1101.9 | 1101.844 | - | 0 |
| 0 | 5.18 | 607.4 | 607.357 | - | 1 |
| 0 | 5.81 | 627.5 | 627.542 | - | 1 |
| 0 | 6.51 | 700.0 | 699.932 | - | 0 |
| 0 | 7.09 | 583.1 | 583.071 | - | 0 |
| 0 | 7.72 | 628.4 | 628.371 | - | 0 |
| 0 | 8.3 | 580.0 | 580.002 | - | 0 |
| 0 | 8.88 | 581.4 | 581.384 | - | 0 |
| 0 | 9.52 | 644.8 | 644.874 | - | 0 |
| 0 | 10.12 | 590.2 | 590.198 | - | 0 |
| 0 | 10.71 | 593.9 | 593.882 | - | 0 |
| 0 | 11.23 | 518.6 | 518.618 | - | 0 |
| 0 | 11.75 | 526.6 | 526.641 | - | 1 |
| 0 | 12.32 | 565.4 | 565.348 | - | 1 |
| 0 | 12.95 | 630.0 | 630.033 | - | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
