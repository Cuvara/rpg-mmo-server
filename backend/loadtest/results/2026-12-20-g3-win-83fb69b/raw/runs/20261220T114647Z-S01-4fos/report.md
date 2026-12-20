# Testlab run 20261220T114647Z-S01-4fos

**Outcome: INVALID** (exit 2) - scenario `S01` v2: Bootstrap and readiness: three real clients join one world

> **INVALID: the host was not clean while this run was measured** (guards G5). This is not a verdict on the candidate: no timing result below can be read as PASS, and a FAIL in the table is kept as evidence.

Server runtime: docker (scratch container on the stack host, reached over SSH; its clock is the stack host's, the players' clock is this PC's).

**Qualified by:**

- invalid: guard G5 fired (guard blind: more than 3 consecutive intervals without a sample): AnyDesk log identity unavailable at 2026-12-20T11:46:52.320Z; AnyDesk log identity unavailable at 2026-12-20T11:46:57.367Z; AnyDesk log identity unavailable at 2026-12-20T11:47:02.369Z; AnyDesk log identity unavailable at 2026-12-20T11:47:07.376Z; AnyDesk log identity unavailable at 2026-12-20T11:47

Analysis of run `20261220T114647Z-S01-4fos` at 20261220T114750Z by factory `unknown`; provenance **INCONCLUSIVE**.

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
| probe | `{"entities": 127, "entities_failed": 0, "status": 26, "status_failed": 0, "stats": 5}` |

## Assertions

| # | Assertion | Status | Measured | Threshold | Source / sampling |
|---|---|---|---|---|---|
| 1 | `in_world` every client reached IN WORLD | **PASS** | 1 | 1 | client events.ndjson 'in_world' / net_state InWorld (NetworkClientState.InWorld) (per client) |
| 2 | `spawn_overlap` no player starts on top of another (#469) | **INCONCLUSIVE** | - | - | /debug/entities (n/a) |
| 3 | `identities` three distinct Nakama users | **INCONCLUSIVE** | - | - | client status/summary (n/a) |
| 4 | `one_server` all clients assigned the same game server | **PASS** | `["<stack host>:9300"]` | 1 address | player.log 'assigned to' (GatewayClient) (per client) |
| 5 | `players_online` server reports every client online | **PASS** | 1 | 1 | gameserver /status players_online (1 Hz, 14 samples, max) |
| 6 | `redis` one session per user, one server per map | **PASS** | `{"session_keys": 1, "map_members": 1}` | `{"session_keys": 1, "map_members": 1}` | redis SCAN session:* and SMEMBERS servers:map:<map> (taken while clients were in world) (once, mid-run) |
| 7 | `completed` every client ran the scenario to the end | **PASS** | 1 | 1 | client summary.json outcome (per client) |
| 8 | `logs_clean` no exception in any player log | **PASS** | 0 | 0 | player.log (whole log) |
| 9 | `snapshots` snapshots arrive at the world rate | **PASS** | `{"0": {"rate_hz": 15.0, "p99_gap_ms": 148.7, "max_gap_ms": 207.3, "ok": true}}` | `{"rate_hz": 15.0, "rate_tolerance": 0.2, "max_gap_ms": 250}` | client snapshots.ndjson receive times (NetworkClient.SnapshotReceived, monotonic) (every snapshot) |
| 10 | `kcp` no dropped datagrams or closed sessions | **PASS** | `{"dropped": 0.0, "sessions_closed": 0.0, "sessions_rejected": 0.0}` | `{"dropped": 0, "sessions_closed": 0, "rejected": 0}` | /metrics gameserver_kcp_* counters, delta scenario start -> scenario end (clients still in world) (2 scrapes) |
| 11 | `tick` server holds its tick rate | **PASS** | `{"min_achieved_hz": 59.99, "tick_p99_ms_bucket_upper": 0.5, "overruns_delta": null}` | `{"min_rate": 58.8, "p99_ms": 16.67}` | /status achieved_tick_hz; /metrics gameserver_tick_duration_seconds histogram delta (status 1 Hz; histogram start->end of run) |
| 12 | `snapshot_order` received world ticks never go backwards or repeat within a session | **PASS** | `{"backward": 0, "duplicates": 0}` | `{"max_backward": 0, "max_duplicates": 0}` | client snapshots.ndjson (tick, main-thread t) and C2 delivery.csv (world_tick, applied_us); sessions from events.ndjson net_state InWorld (every received snapshot) |
| 13 | `provenance` run provenance (commits, image, player, scenario, evidence hashes) | **INCONCLUSIVE** | `{"run_id": "20261220T114647Z-S01-4fos", "factory": null, "server": "83fb69bf0935b70b202329b5e403265df13d648d", "server_image": "sha256:1a9a58abb27039318efd833b87157d20175d8a4c1cc1f84f7612af6b008b8328", "server_image_revision": "83fb69bf0935b70b202329b5e403265df13d648d", "client": "f3cf87fc330933625c` | complete and matching the run directory | run.json provenance vs the files in the run directory (whole run) |
| 14 | `host_quiet` host-wide stalls (environment) | **INFO** | `{"host_stalls": 0, "host_stalls_info_30ms": 0, "single_process_freezes_1s": 0, "clients_with_frames": 1, "load_start": {"cpu_load_pct": 6.0, "free_mem_mb": 5069}, "load_end": {"cpu_load_pct": 1.0, "free_mem_mb": 5047}}` | - | client frames.csv, frames >= 250 ms ending within 250 ms in >= 2 processes (graded count); INFO tiers: >= 30 ms within 50 ms in >= 2 processes, single-process >= 1 s (every frame) |
| 15 | `host_guard` host guard (AnyDesk session, foreign load, guard blind, clock-rate step) | **INVALID** | `{"fired": ["G5"]}` | no guard fires inside the window | host/guard.ndjson + host/anydesk-events.ndjson and server/status.ndjson current_tick / _mono (lab/hostguard.py) (11 samples in window) |

## Details

### spawn_overlap - INCONCLUSIVE

Rationale: 

```json
{
  "why": "0 of 2 placements had another live player to compare with (need 2)"
}
```

### identities - INCONCLUSIVE

Rationale: 

```json
{
  "why": "1 client identity(ies): distinctness needs at least two"
}
```

### provenance - INCONCLUSIVE

Rationale: evidence is only evidence for what it was recorded against; an analysis of a run whose provenance is missing or does not match cannot vouch for any commit

```json
{
  "problems": [
    "provenance.factory.sha missing (the harness and checks that produced the evidence)"
  ]
}
```

Artifacts: `C:\g3\runs\runs\20261220T114647Z-S01-4fos\run.json`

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

### host_guard - INVALID

Rationale: a contaminated window cannot show that the game, not the host, caused or avoided a freeze; policy limits in testlab/docs/THRESHOLDS.md

```json
{
  "fired": [
    {
      "id": "G5",
      "rule": "guard blind: more than 3 consecutive intervals without a sample",
      "count": 11,
      "evidence": [
        "AnyDesk log identity unavailable at 2026-12-20T11:46:52.320Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:46:57.367Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:02.369Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:07.376Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:12.414Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:17.416Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:22.443Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:27.457Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:32.466Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:37.467Z",
        "AnyDesk log identity unavailable at 2026-12-20T11:47:42.468Z"
      ]
    }
  ],
  "window_utc": [
    "2026-12-20T11:46:39.728Z",
    "2026-12-20T11:47:44.728Z"
  ],
  "stats": {
    "samples": 12,
    "samples_in_window": 11,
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
      "mean": 48.83,
      "max": 99.21
    },
    "guard_own_cpu_pct": {
      "mean": 0.172,
      "max": 1.1122
    },
    "new_processes_per_interval_max": 0
  },
  "clock_rate": {
    "source": "server/status.ndjson current_tick / harness _mono",
    "valid_intervals": 13,
    "excluded_intervals": 0,
    "median_ticks_per_harness_s": 59.992,
    "max_window_deviation_pct": 0.69,
    "rate_deviation_limit_pct": 5.0,
    "sustained_limit_s": 2.0,
    "achieved_tick_min_ratio": 0.98,
    "stall_exclusion_pad_s": 3.0,
    "stall_deviation_pct": 35.0
  },
  "guard_cost": {
    "schema": "rpg.testlab.hostguard.v1",
    "interval_s": 5.0,
    "samples": 12,
    "events": 12,
    "errors": [],
    "paths": {
      "ad_trace": null,
      "connection_trace": null
    },
    "baseline_pids": [],
    "sampler_cpu_pct_of_host": {
      "mean": 0.172,
      "max": 1.1122
    },
    "python_threads_cpu_pct_of_host": 0.014,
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

Artifacts: `C:\g3\runs\runs\20261220T114647Z-S01-4fos\host\guard.ndjson`

## Clients

| # | user | outcome | frame p50/p95/p99 ms | snapshots | max gap ms | render jumps | predict snaps | screenshots |
|---|---|---|---|---|---|---|---|---|
| 0 | `c203233c-e996-4949-877d-5f8d41077fd6` | completed | 60.6/79.1/106.5 | 279 | 207.3 | 0 (local 0) | 0 | 2 |

## Frame budget

GC allocation per frame and stall frames (>= 250 ms) against gen0 collections, from the appended `frames.csv` columns.

| client | frames | GC alloc p50 / p95 / max (B) | gen0 collections | stall frames | stalls with a GC |
|---|---|---|---|---|---|
| 0 | 0 | - / - / - | 12 | 0 | 0 |

Raw evidence: `client-*/` (status, summary, events, inputs, snapshots, samples, frames.csv, shots/), `server/` (entities, status, container, metrics-start/end), `redis.json`, `run.json`, `orchestrator.log`.
