# GameServer Metrics

Prometheus-compatible metrics via OpenTelemetry .NET (`System.Diagnostics.Metrics`
Meter `rpg.gameserver` + `OpenTelemetry.Exporter.Prometheus.HttpListener`).

## Endpoint

- Address: `--metrics-addr <addr>` or env `METRICS_ADDR`. Default `:9101`.
  Explicitly empty (`METRICS_ADDR=`) disables the endpoint.
- Paths: `/metrics` (Prometheus exposition), `/healthz` (200 `ok`).
- Runs on background threads; never touches the tick thread.
- Windows dev note: binding the `+` wildcard needs an admin URL ACL, so the
  endpoint automatically falls back to `http://localhost:<port>/`. Linux (the
  production target) binds all interfaces directly.
- Wildcard binding (`:9101`, `0.0.0.0:9101`, `*:9101`) resolves to the HttpListener
  prefix `http://+:<port>/`, which answers **any** `Host` header — scraping by IP
  works. A named address (`gameserver-dotnet:9101`) registers a prefix for that name
  only and answers nothing else, so Prometheus must then scrape it under exactly
  that name.
  <br>
  Wildcards were broken until 2026-08-06: OpenTelemetry builds its listener prefix
  through `UriBuilder`, which rejects `+`/`*` with
  `UriFormatException: Invalid URI: The hostname could not be parsed` — thrown in the
  `PrometheusHttpListener` constructor, so the whole endpoint failed to start on
  Linux with the default `METRICS_ADDR=:9101` (Windows hid it by falling back to
  `localhost`). The exporter is now handed a `UriBuilder`-safe placeholder host and
  the real wildcard prefix is set on the listener via `ConfigureHttpListener`, which
  runs before `Start()`. Covered by `MetricsEndpointTests`.

## `/status` — the JSON snapshot an operator and the sample client read

`GET /status` on the same listener returns a small JSON object aggregating live
server state. It is not Prometheus exposition and is not scraped; it exists for
human inspection and for the Unity DOTS sample, which polls it.

```json
{
  "ok": true,
  "tick_rate": 60,
  "achieved_tick_hz": 59.97,
  "sim_critical_hz": 60,
  "sim_world_hz": 15,
  "sim_background_hz": 5,
  "current_tick": 726335,
  "players_online": 12,
  "connections": 12,
  "capacity": 100,
  "entities": 34,
  "enemies_alive": 22,
  "enemy_ai": "chase=on max=30+45/player wave=2+6/player every 1.5s spawn@13 min=8 contact=1 hp=16 atk=5 def=2 speed=2.5 budget=300 separation=0.8",
  "enemy_ai_max_now": 570,
  "bots": "off",
  "bots_alive": 0,
  "player_saves_ok": 27,
  "player_saves_error": 239,
  "player_saves_failed": 0,
  "db_max_pool_size": 8,
  "save_concurrency": 4,
  "player_save_error_ratio": 0.8985,
  "attacks_received": 4210,
  "attacks_unresolved": 12,
  "attacks_rejected": 3980,
  "attacks_accepted": 218,
  "attack_kills": 61,
  "last_attack_rejection": "target out of range",
  "redis": "connected",
  "event_stream": "redis",
  "event_stream_health": "ok",
  "event_stream_consecutive_failures": 0,
  "events_dropped": 0,
  "event_publish_failures": 0,
  "kick_consumer": "redis",
  "players_kicked": 0,
  "handshakes_pending": 0,
  "handshakes_rejected": 0,
  "inputs_dropped": 0,
  "transfers_rejected": 0,
  "commands_received": 0,
  "commands_accepted": 0,
  "commands_rejected": 0,
  "postgres": "connected",
  "uptime_seconds": 12105
}
```

### `redis`, `event_stream` and `kick_consumer` are CONFIGURATION, not health

Those three are null checks on objects constructed at startup. Once the handle exists they
answer the same thing for the life of the process, whatever happens to the dependency
afterwards. This endpoint was observed reporting `"redis": "connected"` while the Redis
container was `Exited (0)`, with `events_dropped` past 22,000 and climbing — the endpoint
contradicting itself, because the two numbers that measure the thing disagreed with the field
that names it (#407).

They are kept, because "which backend is wired" is a legitimate question. They were only
dangerous while they were the fields an operator would read as health.

**Read `event_stream_health` for health.** It is `ok`, `failing`, `idle` (configured, nothing
published yet) or `disabled`, derived from the publisher's consecutive-failure count — which
resets on success, so it describes the present rather than the process's whole history.
`event_stream_consecutive_failures` is that count; `event_publish_failures` is cumulative and
cannot fall, so a stream that failed a thousand times last week and works today reports the
same large number as one failing this second.

**No I/O is performed to answer a status request.** A health endpoint that probes its
dependencies on every scrape becomes a way to hammer them.


**Every rate field names its group.** The server runs three simulation groups at
three frequencies (ADR-13), so an unqualified "tick rate" is a question with three
answers rather than a fact, and whichever one is printed alone, some reader is
wrong by a factor. That is not hypothetical: until #144 this endpoint published the
legacy `--tick-rate` / `GAMESERVER_TICK_RATE` scalar, which **no deployment sets**,
so it reported the compiled-in default of 15 on servers whose prediction rate was
60 — a value that looked like a fact and was a stale default.

| Field | Meaning |
|-------|---------|
| `tick_rate` | The rate movement is integrated at and the tick counter advances at — the **critical** group. **Defined to be the same number as the wire field `join_token_resp.tick_rate`** (normative definition in `API.md`); both read `SimulationRates.MovementHz`, and `ServerStatusRatesTests` fails if either grows its own source. Kept under this name because clients already read it under this name from both surfaces |
| `achieved_tick_hz` | The rate the base timeline is **actually** advancing at, measured by the server over a 2s sliding window on the monotonic clock. Compare against `sim_critical_hz`: a healthy server has them equal to within rounding. **`0` means "not measured yet"** — no window has completed, i.e. the process is younger than ~2s; it does not mean the loop has stopped, and `current_tick` distinguishes those |
| `sim_critical_hz` | Critical-group Hz — input, movement, combat. Equal to `tick_rate`; published separately so a reader after "the critical rate" need not know that `tick_rate` happens to be it. `current_tick` counts these |
| `sim_world_hz` | World-group Hz — AI, spawning, **and the snapshot broadcast cadence**. This, not `tick_rate`, is what a client's interpolation buffer is sized against and what governs bandwidth per client |
| `sim_background_hz` | Background-group Hz |
| `capacity` | The admission limit (`GAMESERVER_CAPACITY`) this server enforces and publishes into the registry |
| `player_saves_failed` | Removal/on-demand saves abandoned after the retry budget (5 attempts). Same value as `gameserver_player_saves_failed_total`; `player_saves_error` counts every failed attempt, including ones that later retry successfully |
| `db_max_pool_size` / `save_concurrency` | Effective `GAMESERVER_DB_MAX_POOL_SIZE` and `GAMESERVER_SAVE_CONCURRENCY`. The first caps the shared Npgsql data source; the second bounds removal-save workers and cannot exceed the first |
| `player_saves_ok` / `player_saves_error` / `player_save_error_ratio` | Outcome of every player-state save attempt since process start, and the failed share of them in `[0,1]`. Same values as `gameserver_player_saves_total`, published here because **a ratio nobody can see is not a signal**: this endpoint is what people open on a dev box, and a sweep failing 9 attempts in 10 sat undetected for 7.8 hours behind a Prometheus counter nothing was scraping (#402). The save sweep is the only thing that persists position and HP, so a non-zero ratio means ADR-6's "≤30s of loss on a crash" is no longer true — the real window is *since the last success*, which is unbounded. **Read the pair, not the ratio alone.** The counters are cumulative over process lifetime, so a store that is down *right now* drives the ratio towards 1 without bound while `player_saves_ok` stays frozen at whatever it reached before the outage; a high lifetime ratio cannot by itself distinguish "failing steadily" from "was fine, then the database went away". The example above is the #402 reading, which was the second of those |
| `schema_ahead` / `schema_db_version` / `schema_binary_version` | Whether the game-state database holds a migration this binary does not contain, and the two versions. `schema_db_version` is the highest version in `schema_migrations`, `schema_binary_version` the highest migration embedded in this binary; `schema_ahead` is `true` when the database has at least one migration the binary lacks. **Expected `true` only during a rollback window**: the previous image running against the newer schema the expand-then-contract rule allows (`docs/RELEASE-RUNBOOK.md` §3). It must return to `false` once the newer image is redeployed; on a normal deploy it means the image is older than the database, so check the deployed tag. `false`, `0` and `0` with no `GAME_DB_URL` (memory store). Same value as `gameserver_schema_ahead` (#605) |
| `attacks_received` / `attacks_unresolved` / `attacks_rejected` / `attacks_accepted` / `attack_kills` | Attack-path counters since process start. Every input carrying an attack target lands in exactly one of *unresolved* (target id no longer resolves — despawned or bogus), *rejected* (refused by `CombatLogic.ValidateAttack`: range, cooldown, dead attacker or target), or *accepted* (dealt damage); `attack_kills` counts accepted attacks that killed. These exist because a rejected attack is dropped with a Debug-level log on servers running at Information — without the counters, a client attacking out of range is indistinguishable from a client not attacking at all, which is precisely the ambiguity that stalled a live zero-kills investigation |
| `last_attack_rejection` | Verbatim reason of the most recent rejection (e.g. `target out of range` — an interned constant since #249; the measured distance moved to the Debug-guarded rejection log), `null` until something is rejected. One string, most-recent-wins — a breadcrumb naming *why* attacks are being refused, not a log |
| `event_stream` | Which `IEventStream` backs cross-server events: `redis` (publishing into `events:game`, the stream the gateway relay consumes — ADR-5) or `noop` (`REDIS_ADDR` unset, or the connection could not be built at startup — events are discarded) |
| `events_dropped` / `event_publish_failures` | Loss counters of the Redis event stream, since process start — the same values as `gameserver_events_dropped_total` / `gameserver_events_publish_failures_total` above. Always `0` under `"event_stream": "noop"` |
| `kick_consumer` | State of the duplicate-login kick consumer on `events:kick` (ADR-20): `redis` (consuming as group `gs:{server_id}`) or `disabled` (`REDIS_ADDR` unset, or the consumer failed to start — supersede events for this server are then never acted on, so a re-logging-in user keeps their old connection here) |
| `analytics` | Object describing the analytics export to `events:analytics` (ADR 0004; hosting-platform plan). Always present, so a missing block means an old build, not a disabled emitter. Fields: `enabled` (bool, true when `ANALYTICS_PLAYER_KEY` is set **and** a Redis stream is wired; false otherwise, and then every event is counted `no_sink`); `stream` (always `"events:analytics"`); `stream_maxlen` (int, the approximate `MAXLEN` in force from `ANALYTICS_STREAM_MAXLEN`, default 20000); `published` (int, events handed to the stream since process start, the same value as `gameserver_analytics_events_published_total`); `dropped` (object, one int per reason `rate_session`, `rate_process`, `not_allowed`, `too_large`, `no_sink`, `queue_full`, `publish_failed`, the same values as `gameserver_analytics_events_dropped_total{reason}`). The values come from the emitter's own counters, which are the same ones that feed the Prometheus counters, so the two views cannot disagree. The pseudonym key is never published. |
| `players_kicked` | Duplicate-login kicks executed since process start — connections force-closed because a `session_superseded` event named their join-token jti. Same value as `gameserver_players_kicked_total`. Always `0` under `"kick_consumer": "disabled"` |
| `connections` | Connections registered on this server: **the set the snapshot broadcast iterates**, and therefore what snapshot bandwidth is paid per. Same value as `gameserver_connections`. **Read it next to `players_online` and treat a disagreement as a defect** — see "`connections` vs `players_online`" below. Bots hold no connection and appear in neither; sockets still inside the handshake are `handshakes_pending`, also neither |
| `handshakes_pending` | Accepted sockets currently inside the join handshake — **not** in `players_online` and **not** under `capacity`; bounded by `GAMESERVER_MAX_PENDING_HANDSHAKES` instead. Same value as `gameserver_handshakes_pending`. A number that sits at the bound is a pre-join flood (or a client fleet that connects and never joins) |
| `handshakes_rejected` | Handshakes refused **before authentication** since process start, every reason summed: pool full at accept, no complete join frame by `GAMESERVER_HANDSHAKE_TIMEOUT_MS`, a first frame that was not a well-formed `MsgJoinToken`, a protocol version this build cannot serve, or an SGL id refused with `sgl_version_mismatch`. Same value as `sum(gameserver_handshakes_rejected_total)`. A capacity refusal is not one of these — that is an authenticated join, logged at Warning |
| `aoi_radius` | Effective area-of-interest radius in world units (`GAMESERVER_AOI_RADIUS`, default 50). **Published because nothing else reveals it.** Two servers with identical rates, capacity and snapshot budget report completely different `snapshot_bytes` at the same population if their radii differ, and the radius is not on the wire — so before this field the only way to learn a pod's radius was to read the manifest that was supposed to have produced it, which an **already-allocated** GameServer does not necessarily reflect: its environment is fixed at pod creation and a fleet update reaches only new pods. |
| `aoi_covers_whole_map` | True when `aoi_radius` reaches the map's diagonal, so interest management filters nothing and every entity appears in every snapshot for every client. Also logged at Warning once at startup. Legitimate in a small dungeon instance; on an open map it is the explanation for a bandwidth figure that looks inexplicable. |
| `map_id` | The map this server simulates (`--map-id` / `GAMESERVER_MAP_ID`) |
| `map_bounds` | `{min_x, min_y, max_x, max_y, source}`: the play-area rectangle in force. Player movement is clamped to it and enemies and bots are placed inside it. `source` is `map_file` when `content/maps/<map_id>.json` exists, else `configured_size`: `GAMESERVER_MAP_WIDTH` x `_HEIGHT` centred on the origin. map_01 has no map file, so this is the only place its bounds can be read |
| `sgl` | `{id, version, engine_contract, tree_id, tree_id_kind, build_id, require_sgl_id, sgl_mismatch}`: the `Shared.GameLogic` identity this server runs and what it does with a join built against another one. `id` is `SglIdentity.Id` (the value a join's `sgl_id` is compared with) and `version` is `SglIdentity.Version`. `engine_contract` is `EngineContract.Version` (`MAJOR.MINOR`), the engine contract this server implements. `tree_id`, `tree_id_kind` and `build_id` come from `GAMESERVER_SGL_TREE_ID`, `GAMESERVER_SGL_TREE_ID_KIND` and `GAMESERVER_BUILD_ID`, read once at startup: **provenance only, never compared**, empty strings when unset. `require_sgl_id` is `GAMESERVER_REQUIRE_SGL_ID` in force (bool) and `sgl_mismatch` is `GAMESERVER_SGL_MISMATCH` in force (`refuse` or `warn`). The same values are logged once at startup. The registry hash carries `sgl_id`, `sgl_version` and `engine_contract` too (`docs/API.md`, registry entry) |
| `importance_profile` | Replication-importance profile in force (`GAMESERVER_IMPORTANCE`): `legacy`, `balanced`, or **`custom`** whenever any weight was overridden. Published for the same reason as `aoi_radius`: deployment-set, not on the wire, and two servers running different profiles are indistinguishable from any client. The label never claims a profile it is not running — a server reporting `balanced` with a replaced weight would be worse than one reporting nothing, because it invites a reader to look up what balanced means. |
| `importance_weights` | The four weights with a data source, as they are actually running. `balanced` is a label; a custom profile is only readable as its numbers. |
| `enemy_ai` | The enemy AI tuning in force (the `GAMESERVER_ENEMY_*` family), rendered as one line, or `off` when `GAMESERVER_ENEMIES=false`. Published for the same reason as `aoi_radius` and `importance_profile`: deployment-set, not on the wire, and two servers running different enemy tuning are indistinguishable from any client and from every other field here — `enemies_alive` answers "how many are there **now**", which is the same number on a server capped at 30 that has filled and one capped at 300 that has not. |
| `enemy_ai_max_now` | Enemy population cap in force **at this instant**: `min(GAMESERVER_ENEMY_MAX + GAMESERVER_ENEMY_MAX_PER_PLAYER × players_online, GAMESERVER_ENEMY_BUDGET)`. When it equals the `budget=N` in `enemy_ai`, the budget is what binds (#468). Rendered as well as configured, because the configuration is "30 + 45 per player" and the behaviour is a number, and an operator comparing it against `enemies_alive` needs the one that applies right now. **Counted from the world's player entities, not from `players_online`.** Those are different numbers and the difference is not academic: synthetic players (`bots`) are entities the cap scales on and are not connections, so a probe server with 24 bots and nobody logged in published a cap of 30 while actually running 1110 when this field was derived from the connection count. It still counts a dead player awaiting respawn, which the spawner does not, so it can read one allowance high during a wipe. |
| `enemy_attacks_decided` | Enemy attacks decided and emitted as input since start; 0 with `GAMESERVER_ENEMY_ATTACKS=off` or with nothing in range. Counts **decisions, not landed hits**: an enemy decides on a world tick and the attack is validated on the next critical tick, so the gap between this and `attacks_accepted` is targets that another enemy killed in between. A small, non-zero gap during a wipe is expected; a large one means something is refusing attacks that the decision thought were legal. |
| `enemy_attacks_throttled` | Enemy attacks **not** emitted because the target had already taken `GAMESERVER_ENEMY_ATTACKERS_PER_TARGET` hits in the current window. **The field that says whether the survivability cap is doing anything**, and the only one that does: "enemies are attacking and the cap is holding" and "enemies are not attacking at all" are indistinguishable from a player's HP bar, from `enemies_alive` and from every other field here, and they differ in exactly this counter. A crowd standing on a player with this at zero means the cap is not what is limiting the fight. |
| `player_respawns` | Players returned to the map after their HP reached 0 (`GAMESERVER_PLAYER_RESPAWN`). **Includes synthetic players**, and a demo whose crowd is bots will show this climbing while `bots_alive` stays flat — which is the intended reading rather than a discrepancy: without the respawn rule a dead bot never acts again for the life of the process, so the population drains while the count does not move. |
| `bots` | Synthetic-player configuration in force (`GAMESERVER_BOTS` and the `GAMESERVER_BOT_*` family), or `off`, which is the default. Published because bots are **indistinguishable from players in every other field here and on the wire** — that is the point of them and also the trap: a reader seeing a busy map and `players_online: 3` will conclude the count is broken. It is also the only signal that a server holds entities that will never be persisted. |
| `bots_alive` | Synthetic players currently in the world. **Not** included in `players_online`, which counts connections — a bot holds none. It **is** included in the player count `enemy_ai_max_now` scales on, because the spawner counts entities. |
| `replication_schedule` | Per-importance send intervals in force, **already converted to world ticks** at this server's `SIM_WORLD_HZ`. Rendered rather than named because the configured value is milliseconds and the behaviour is ticks: the same `266ms` is 4 ticks at 15Hz and 8 at 30Hz, and an operator comparing two pods needs the number that actually applies. |
| `snapshot_deferred_by_interval` | Entity updates withheld because the entity's importance tier was not due. Distinct from `snapshot_entities_shed`, which is the byte budget biting: this is policy, that is pressure, and a deployment with the schedule off reports zero here for ever. |
| `snapshot_entities_gathered` | Entities found in viewers' areas of interest, summed across every viewer every world tick — what the server **considered** in-interest, before the byte budget or the replication schedule withheld anything. Its pair is the client's own entity count: the two differing localises a loss to encode/decode, the two agreeing means the interest genuinely held that many. Read them together or neither is conclusive — before both existed, "the wire is delivering N" was an inference on both sides at once (Cuvara/Netcode#161). |
| `snapshot_max_gather` | Largest single-viewer gather seen on this server. Kept beside the total because an **average hides the case that matters** — one client with an empty view among many full ones, which is the shape an anchor or interest bug makes. |
| `snapshot_anchor_missing` | Viewer gathers **skipped** because the connection's own entity could not be resolved, so there was no position to centre its area of interest on. Brief non-zero around join and despawn is normal; sustained growth means a connection has outlived its entity and is being sent nothing. Read it as a *correctness* counter rather than a load one: before #385 this case was silent and anchored the AOI at `(0,0)` — the single most populated point on the map, where the mobs spawn — so the client received a busy, plausible view of somewhere it was not, with every other counter clean. |
| `snapshot_max_update_gap_ms` | Longest wait, in **milliseconds**, between an entity's last send and the send that delivered an update it was owed — **whatever withheld it**: the replication schedule, the byte budget, or both in turn. This is the server's share of the client's 150ms interpolation cover, so read it against `150 − 45` (ADR-27 decisions 11–12). The single-source gauges, `snapshot_max_state_age` and `snapshot_max_shed_age`, each see one source only, in different units, and neither — nor their sum — bounds it: measured at 20Hz `tiered` under byte pressure they summed to 300ms against a 356ms worst gap (BENCHMARK.md Part XX). High-water mark over each live connection's life, so join-time keyframe truncation is in it too — counted **from the join**, not from server start: before #471 an entity shed from a late joiner's first keyframe was charged the server's whole uptime (17 016 ms beside a one-tick `snapshot_max_shed_age`). |
| `snapshot_send_queue_depth_max` | Deepest per-connection data lane right now: snapshot markers and heartbeats waiting for the connection's write task. Capacity 64; snapshots themselves are coalesced into one staged job, so a deep lane means the write task is not keeping up, not that snapshots are piling up (#473) |
| `snapshot_send_dropped_oldest` | Items the drop-oldest data lanes discarded, summed over **live** connections. A dropped snapshot marker loses nothing (the job stays staged); a dropped heartbeat is a lost ping reply (#473) |
| `kcp_wait_snd_max` | Largest KCP `WaitSnd` (segments queued or sent and not yet acknowledged) over live sessions, now. The writer is held at 256 and the session closes as a slow consumer past 1024. Rising on every session at once means acknowledgements stopped arriving: path loss or delay, not the process (#473) |
| `kcp_rto_max_ms` | Largest current KCP retransmission timeout over live sessions, in ms. Follows the smoothed RTT the server measures from ACKs (minimum 30 ms with `nodelay`) (#473) |
| `kcp_rmt_wnd_min` | Smallest receive window, in segments, any client last advertised. `0` means that client stopped reading and the server stopped sending to it until a window probe or update. `-1` with no live KCP session (#473) |
| `kcp_segments_retransmitted` | KCP segments sent more than once since start, every session including closed ones: fast, early and timeout retransmissions together. Same value as `gameserver_kcp_segments_retransmitted_total` (#473) |
| `snapshot_trace_rows_written` / `snapshot_trace_rows_dropped` | Rows the snapshot delivery trace (`GAMESERVER_SNAPSHOT_TRACE`) wrote and dropped; both `-1` when the trace is off. A non-zero drop count means the trace has holes: a missing row is then not evidence of a missing snapshot. See "Snapshot delivery trace" below |
| `kcp_snd_queue_max` | Largest KCP `snd_queue` (segments accepted but outside the send window, never sent) over live sessions at the latest **1 Hz sample**. Above 0 means a send-window stall on that session (#473) |
| `kcp_unacked_max` | Largest count of sent segments waiting for an ACK over live sessions at the latest 1 Hz sample (#473) |
| `kcp_srtt_max_ms` | Largest smoothed RTT the server measures from ACKs, in ms, at the latest 1 Hz sample (#473) |
| `kcp_sample_age_ms` | Age of the 1 Hz sample that `kcp_snd_queue_max`, `kcp_unacked_max`, `kcp_srtt_max_ms` and `kcp_connections` come from, in ms; `-1` before the first sample. Normally 0-1000; well above 1000 means the sampler thread is not running (#473) |
| `kcp_connections` | Array, one object per live KCP connection at the latest 1 Hz sample: `conn_id`, `user_id`, `wait_snd`, `snd_queue`, `snd_buf`, `unacked`, `snd_wnd`, `rmt_wnd`, `rto_ms`, `srtt_ms`, `retrans_fast_total`, `retrans_timeout_total`, `bytes_queued`, `bytes_first_sent`, `bytes_acked` (meanings as the `.kcp.csv` columns below). Per-connection values live here and in the CSV only, never as metric labels (#473) |
| `snapshot_delivery_rows_written` / `snapshot_delivery_rows_dropped` | Rows `<trace>.delivery.csv` wrote and dropped; both `-1` when the trace is off (#473) |
| `kcp_sample_rows_written` / `kcp_sample_rows_dropped` | Rows `<trace>.kcp.csv` wrote and dropped; both `-1` when the trace is off (#473) |
| `snapshot_max_state_age` | Longest gap, in **base ticks** (the base rate, `SIM_CRITICAL_HZ`, 60 by default — **not** world ticks; the encoder is handed the base tick), between an entity's state going stale for a client and being re-sent — the cost side of the schedule. **Not the same number as `snapshot_max_shed_age`**: a not-due entity is not a shed entity, so the budget's bookkeeping is blind to schedule deferrals, and reading one for the other reports a healthy zero while entities go seconds without an update. |
| `inputs_dropped` | Client inputs discarded at ingest since process start (per-connection budget or world-wide queue cap, summed). Same value as `sum(gameserver_inputs_dropped_total)`. Movement coalesced in place is **not** a drop and not counted here |
| `transfers_rejected` | `MsgTransferMap` requests refused because a transfer was already running on that connection. Same value as `gameserver_transfers_rejected_total` |
| `commands_received` / `commands_accepted` / `commands_rejected` | Gameplay commands (MsgType 32, ADR-30; `docs/API.md` "Command channel") received, answered `ok = true`, and answered `ok = false`, since start. `received = accepted + rejected` once in-flight commands finish — every command gets exactly one result. The per-reason split of `commands_rejected` is on `gameserver_commands_rejected_total{reason}` |
| `uptime_seconds` | Seconds since process start on a **monotonic** clock (`Stopwatch`), not wall time — see below |

### Snapshot delivery trace (`GAMESERVER_SNAPSHOT_TRACE`)

Opt-in, dev/test only (#473). When the variable names a file, the server truncates it at
startup and writes **one CSV line per (connection, sent snapshot)**. It exists to split a
client-observed arrival gap into the server's share (gather, queue, encode, KCP send) and the
path's share. The column set is a contract with the rpg-factory testlab analyzer (C1): change it
only together with that analyzer.

```
conn_id,user_id,world_tick,gather_us,enqueue_us,write_start_us,write_end_us,bytes,queue_depth,dropped_oldest_total,kcp_wait_snd,kcp_snd_wnd,kcp_rmt_wnd,kcp_retrans_total,kcp_rto_ms
```

| Column | Meaning |
|--------|---------|
| `conn_id` | Process-unique connection number in creation order. A user id is not unique over a run: a reconnect reuses it |
| `user_id` | The connection's user id (CSV-quoted only if it contains `,`, `"` or a newline) |
| `world_tick` | The tick the client sees in this snapshot (`SnapshotMessage.tick`, a base tick) |
| `gather_us` | When the tick thread began gathering this connection's view |
| `enqueue_us` | When the gathered view was published and its marker enqueued on the data lane |
| `write_start_us` | When the write task, having encoded the snapshot, started the transport write |
| `write_end_us` | When the transport write returned (KCP `Send` + immediate flush to the UDP socket) |
| `bytes` | Frame bytes, length prefix and envelope included |
| `queue_depth` | Items already in the data lane when this snapshot's marker was enqueued |
| `dropped_oldest_total` | Cumulative items this connection's drop-oldest lane discarded |
| `kcp_wait_snd` | Segments queued or unacknowledged, read at write end |
| `kcp_snd_wnd` | Local send window in segments (128) |
| `kcp_rmt_wnd` | Receive window the client last advertised, in segments |
| `kcp_retrans_total` | Cumulative segments this session sent more than once |
| `kcp_rto_ms` | Current retransmission timeout, ms |

All `*_us` values are microseconds on the **monotonic** clock (`Stopwatch`) since the process's
first statement (`ProcessClock`), so they are comparable across connections in one file and
never with another process's clock. `-1` means "not recorded": a job staged before the trace
was attached carries no gather or enqueue stamp, and a transport that is not KCP (test doubles
only) has no `kcp_*` values. No field is ever estimated.

Rows are recorded by each connection's write task into a fixed ring (65 536 rows) and written by
a background thread every 250 ms; the tick thread only stamps two timestamps per gather. A full
ring drops the new row and counts it in `snapshot_trace_rows_dropped`. Off (unset or empty), the
cost is one null check per gather and per write and no allocation
(`SnapshotTraceTests.TheGatherPath_AllocatesNothing_TraceOnOrOff`). Wire bytes do not change.

How to read it: `enqueue_us - gather_us` is the gather, `write_start_us - enqueue_us` is the
wait for the write task plus the encode, `write_end_us - write_start_us` is the KCP send under
the session lock. A client gap with these flat and `kcp_retrans_total` / `kcp_wait_snd` stepping
up on every connection at once is on the path; with them flat and `kcp_wait_snd` low (ACKs
arriving on time) it is above the client's KCP layer.

#### The two KCP files next to the trace

The same variable, with no knob of its own, also makes the server truncate and write two more
files next to `<path>` (#473). Both use the same monotonic `*_us` clock as the trace, the same
`conn_id`, the same bounded ring (65 536 rows; a full ring drops the new row and counts it) and
the same 250 ms background flush. Neither changes a wire byte.

**`<path>.delivery.csv`**: one line per tracked snapshot frame per connection, written when the
frame leaves its KCP session's delivery ring (128 records per session):

```
conn_id,user_id,world_tick,handed_us,first_sent_us,acked_us,stream_end_offset,bytes,retrans_fast_at_hand,retrans_timeout_at_hand,retrans_fast_at_ack,retrans_timeout_at_ack,outcome
```

| Column | Meaning |
|--------|---------|
| `conn_id`, `user_id` | As in the trace |
| `world_tick` | The snapshot's tick: the key the client's arrival log is joined on, and the trace's `world_tick` |
| `handed_us` | When the write task handed the frame to KCP, stamped inside the stream write mutex right after the write and flush. **Equals the trace's `write_end_us`** for the same frame |
| `first_sent_us` | When KCP first put the frame's last byte in a datagram. Normally a few microseconds **before** `handed_us`, because the write flushes inline. `first_sent_us - handed_us > 0` is time the frame waited in `snd_queue` for the send window |
| `acked_us` | When the client's cumulative ACK (`una`) covered the frame's last byte; `-1` for `evicted` and `closed`. A loopback-fast ACK processed between the write and the hand-over stamp can put it a few microseconds before `handed_us`. It is never before `first_sent_us` |
| `stream_end_offset` | KCP stream byte offset just past the frame |
| `bytes` | Stream bytes since the previous tracked frame's end (the frame plus any heartbeat between); `-1` on a connection's first row |
| `retrans_fast_at_hand` / `retrans_timeout_at_hand` | The session's cumulative fast and timeout retransmissions when the frame was handed over |
| `retrans_fast_at_ack` / `retrans_timeout_at_ack` | The same counters when the record left the ring. A difference from `*_at_hand` means a segment of this frame, or of one before it, was resent while it was pending |
| `outcome` | `acked`; `evicted` (the session ring was full when a newer frame was tracked: 128 frames unacknowledged); or `closed` (the session closed with the frame pending) |

**`<path>.kcp.csv`**: one line per live KCP connection per 1 Hz sample, written by the
always-on sampler below when the trace is on:

```
sample_us,conn_id,user_id,wait_snd,snd_queue,snd_buf,unacked,snd_wnd,rmt_wnd,rto_ms,srtt_ms,retrans_fast_total,retrans_timeout_total,bytes_queued,bytes_first_sent,bytes_acked
```

| Column | Meaning |
|--------|---------|
| `sample_us` | The sample's time; every row of one sample has the same value |
| `conn_id`, `user_id` | As in the trace |
| `wait_snd` | `snd_queue + snd_buf`: segments queued or in flight, not yet acknowledged |
| `snd_queue` | Segments accepted but outside the send window, never sent |
| `snd_buf` | Segments inside the send window, not yet removed by `una` |
| `unacked` | Segments in `snd_buf` the client has not acknowledged |
| `snd_wnd` / `rmt_wnd` | Local send window (128) and the receive window the client last advertised, in segments |
| `rto_ms` / `srtt_ms` | Current retransmission timeout and server-measured smoothed RTT, in ms (`srtt_ms` is 0 before the first ACK) |
| `retrans_fast_total` / `retrans_timeout_total` | Cumulative fast (duplicate-ACK) and timeout (RTO expiry) retransmissions on this session |
| `bytes_queued` / `bytes_first_sent` / `bytes_acked` | Cumulative stream offsets: accepted for sending, sent at least once, acknowledged in order. `bytes_queued - bytes_first_sent` is bytes held behind the window; `bytes_first_sent - bytes_acked` is bytes in flight |

#### The 1 Hz KCP sampler (always on)

`KcpCounterSampler` (`GameServer/Diagnostics/`) runs on its own background thread, never the
tick thread, from the moment the listener binds. Once a second it reads each live connection's
KCP counters (one session lock each, in turn), folds them, and publishes the result as a
swapped view. `/status`'s `kcp_snd_queue_max`, `kcp_unacked_max`, `kcp_srtt_max_ms`,
`kcp_sample_age_ms` and `kcp_connections`, and the `gameserver_kcp_*_max`, `_avg` and `_min`
gauges, read only that view: a scrape never takes a KCP session lock for them. A steady-state
sample allocates nothing (`KcpCounterSamplerTests.ASteadyStateSample_AllocatesNothing`), and
the delivery sink the KCP session calls under its lock allocates nothing either
(`SnapshotDeliveryTraceTests.TheSinkRecordPath_AllocatesNothing`). The older `kcp_wait_snd_max`,
`kcp_rto_max_ms` and `kcp_rmt_wnd_min` fields still read every session at scrape time, as before.

### Do not compute a rate — read `achieved_tick_hz`

With a configured rate, a tick counter and an uptime on one object and no measured
rate, the obvious move is:

```
achieved Hz  =  current_tick / uptime_seconds        # DON'T
```

That division used to mix two clocks: `current_tick` is advanced by a
`Stopwatch`-paced loop (`CLOCK_MONOTONIC`) and `uptime_seconds` came from
`DateTime.UtcNow` (`CLOCK_REALTIME`). On a host whose realtime clock runs 10-17%
fast — this one does, see #153 — the quotient reports a **healthy 60 Hz loop as
~54 Hz**. That is issue #147 in full: a defect filed against a server that did not
have one, propagated into an ADR and blamed for a client prediction defect, then
closed as not-a-defect. The loop was never wrong; the instrument was.

Two changes close that off, and both are needed:

1. **`uptime_seconds` is now monotonic** (`Stopwatch`, not `DateTime.UtcNow`), so
   the quotient no longer straddles two clocks. This *changes the meaning of a
   documented field*: it is elapsed process time, not a wall-clock difference, so
   it no longer tracks a clock step (NTP correction, suspend/resume) and can
   disagree with `date`-derived arithmetic on a drifting host. That disagreement is
   the point — an interval should never have come from a wall clock.
2. **`achieved_tick_hz` is published**, so nobody has to do the arithmetic at all.
   An observer that must supply a clock will eventually supply a bad one, and the
   result looks exactly like a server defect.

`achieved_tick_hz` is measured over a **2 second sliding window**, entirely from
`Stopwatch.GetTimestamp()`, sampled once per base tick inside the loop itself
(`AchievedRateMeter`). It is O(1) and allocation-free per tick, so it does not
perturb the budget it measures.

**Base timeline only, deliberately.** The world and background groups are exact
integer divisors of the base rate, so publishing three measured rates would be
publishing one measurement and two pieces of arithmetic — three things that can
drift instead of one. For a per-group measured rate use
`rate(gameserver_sim_group_runs_total[...])` on `/metrics`, which is measured
against Prometheus' own timestamps.

The same value is exported as the Prometheus gauge `gameserver_achieved_tick_hz`.

## Labels on every series: `map_id` and `game` (ADR-33 D3)

**Every measurement on the `rpg.gameserver` meter carries both labels**, including the
series not listed in the reference table below (`gameserver_inputs_rejected_total`,
`gameserver_input_anomaly_alerts_total`, `gameserver_combat_attack_rate_violations_total`
and the rest). The `Labels` column below lists them on every row; any other label is added
on top of these two.

| Label | Value |
|---|---|
| `map_id` | The map this server simulates (`--map-id` / `GAMESERVER_MAP_ID`) |
| `game` | The game this server serves (`--game-id` / `GAMESERVER_GAME_ID`, `ServerOptions.GameId`). Unset or empty is the default game, `cuvara`. It is the server's own game, fixed at startup, never a value taken from a token or a client |

Both come from one base tag set `{map_id, game}` that `GameMetrics` builds once in its
constructor. Every other tag set (the per-reason, per-outcome and per-group lists, the GC
generation pair, the transport pair, the KCP reasons, the lazily built command-reject lists,
and the event-type set that `RecordEventPublished` builds per call as an inline `TagList`)
is that base set plus its own labels, so an instrument cannot drop either base label by
re-listing literals.

**One process serves one game, so `game` adds no series**: the series count per process is
the same as before ADR-33. No metric was added, renamed or removed.

**Five series carried no `map_id` before ADR-33 and now carry both labels:**

| Series | Before | Now |
|---|---|---|
| `gameserver_player_saves_total` | `status` | `map_id`, `game`, `status` |
| `gameserver_events_published_total` | `type` | `map_id`, `game`, `type` |
| `gameserver_events_dropped_total` | none | `map_id`, `game` |
| `gameserver_events_publish_failures_total` | none | `map_id`, `game` |
| `gameserver_entities` | none | `map_id`, `game` |

A selector or a `sum(...)` over them reads as before. Check anything that matched them by
an exact label set: a `sum by (map_id)` over them used to give one group and now gives one
per map, and a join (`on(...)`, `ignoring(...)`) or recording rule written against the
old label set no longer lines up.

`gameserver_transport_encrypted` and `gameserver_transport_authenticated` carry the base
set even before `GameMetrics.SetTransportPosture` adds `transport` and `cipher`; before
ADR-33 they carried no label at all until then. `Program.cs` sets the posture before the
endpoint starts, so a live scrape sees all four labels.

**Enforced by a meter-wide test**, `GameServer.Tests/Observability/GameMetricsGameLabelTests.cs`.
A `MeterListener` enables every instrument published under the test's meter name (no
allow-list of instrument names) for every numeric measurement type, drives every
`GameMetrics` record path and observable callback, and fails on any measurement that does
not carry exactly one `game` and one `map_id` with the expected values, and on any
instrument that recorded nothing (the `AllowedSilent` list is empty). It runs for no game
id, an empty one (both `cuvara`) and `testgame2`. A new instrument that omits `game`, or one
nobody drives, fails it. `Audit_ReportsAnInstrumentThatOmitsGame` is the negative control:
a counter and a gauge recorded with `map_id` only must be reported.

## Metric reference (scraped names)

Removal-save retries use `gameserver.player.save.retries`, exported as
`gameserver_player_save_retries_total`. It counts each additional attempt started
after a failure. `gameserver.player.saves.failed`, exported as
`gameserver_player_saves_failed_total`, counts saves abandoned after exhausting the
five-attempt budget. Both counters carry `map_id` and `game`, and are primed to zero
after the exporter starts. A give-up logs at Error with player id, attempt count
and final exception and appears on `/status` as `player_saves_failed`.

`gameserver_player_saves_total{status="error"}` includes every failed removal-save
attempt as well as the existing sweep failures. A transient error followed by a
successful retry increases the error count without increasing the give-up count.

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `gameserver_tick_duration_seconds` | histogram | `map_id`, `game` | Wall time of one **base** tick. Explicit buckets 0.5 ms → 1 s, so they still bracket the 16.7 ms @60 Hz base budget as well as the 66 ms @15 Hz one |
| `gameserver_tick_processed_inputs_total` | counter | `map_id`, `game` | Inputs applied by the tick loop |
| `gameserver_sim_group_duration_seconds` | histogram | `map_id`, `game`, `group` | Wall time of one run of a simulation group — `group=critical\|world\|background` |
| `gameserver_sim_group_runs_total` | counter | `map_id`, `game`, `group` | Times a simulation group has run. The ratio between groups **is** the configured rate ratio |
| `gameserver_nakama_reward_outcomes_total` | counter | `map_id`, `game`, `outcome` | Answers to Nakama's `reward_kills`, one per attempt including retries — `outcome=granted\|partial\|not_granted\|too_large\|unknown`. See below |
| `gameserver_tick_overruns_total` | counter | `map_id`, `game` | Base ticks whose work exceeded the base period — see below |
| `gameserver_tick_timer_fallbacks_total` | counter | `map_id`, `game` | Tick loops where the Windows high-resolution timer failed and pacing fell back to `WaitOne` + `SpinOnce` (at most once per loop) |
| `gameserver_tick_backlog_dropped_total` | counter | `map_id`, `game` | Base ticks discarded because the loop fell too far behind the wall clock — see below |
| `gameserver_achieved_tick_hz` | gauge | `map_id`, `game` | **Measured** base-tick rate over a 2s window, from the monotonic clock. Compare with the configured `SIM_CRITICAL_HZ` — a healthy server has them equal. Never derived from wall time: a wall-clock rate on a host with a fast `CLOCK_REALTIME` reports a healthy loop as slow (#147/#153). `0` = not measured yet |
| `gameserver_players_online` | gauge | `map_id`, `game` | Connected players |
| `gameserver_schema_ahead` | gauge | `map_id`, `game` | `1` when the game-state database holds a migration this binary does not contain (an older image running on a newer schema, i.e. a rollback), `0` otherwise and with no `GAME_DB_URL`. Set once at boot from the migrator result, so it does not change while the process runs. Expected `1` only during a rollback and `0` again after the newer image is redeployed. No alert rule: a rollback is intentional. Also `/status` `schema_ahead`, `schema_db_version`, `schema_binary_version` (#605) |
| `gameserver_connections` | gauge | `map_id`, `game` | Connections registered on this server — the set the snapshot broadcast iterates. Deliberately **not** derived from `players_online`, which is an independently balanced counter: the two disagreeing is the signal that one of them is lying (#401). This is the right denominator for `gameserver_snapshots_bytes_total` when they disagree |
| `gameserver_entities` | gauge | `map_id`, `game` | Entities in the world |
| `gameserver_snapshots_sent_total` | counter | `map_id`, `game` | Snapshot messages sent |
| `gameserver_snapshots_bytes_total` | counter | `map_id`, `game` | Bytes of snapshot frames written to client sockets, envelope and 4-byte length prefix included. Divide by `gameserver_players_online` and by the scrape interval for the per-client downlink rate — the figure ADR-7's `< 50 KB/s` mobile threshold is about, and the one measured at 45.9 KB/s at 200 players |
| `gameserver_snapshots_entities_shed_total` | counter | `map_id`, `game` | Entity updates **deferred** by the per-connection downlink budget (`GAMESERVER_MAX_SNAPSHOT_BYTES`). Deferred, not dropped: the entity stays dirty and is re-offered on the next snapshot. Read it with `max_shed_age` — a high rate with a low age is the cap doing its job on a crowd; a high age means a client is falling behind. Flat zero is the expected reading at any load the server is known to handle |
| `gameserver_snapshots_removals_deferred_total` | counter | `map_id`, `game` | Despawn notifications deferred by the budget. Worse than a deferred update — the client renders an entity that no longer exists — so despawns outrank every non-self update and this should stay flat at zero. It moves only when the budget is too small for the despawn list on its own, which means the budget is set below one AOI's worth of churn |
| `gameserver_transport_encrypted` | gauge | `map_id`, `game`, `transport`, `cipher` | 1 when packets leave this server as ciphertext, 0 when they are cleartext. **0 is the default** — `TRANSPORT_KEY` defaults to empty and KCP without a key is cleartext — so alert on this being 0 rather than assuming it is 1. A **gauge** on purpose: a never-incremented counter is absent from `/metrics`, and "is this server encrypted" must never answer by being missing |
| `gameserver_transport_authenticated` | gauge | `map_id`, `game`, `transport`, `cipher` | 1 when tampering with a packet in flight is detectable. **Currently 0 on every supported configuration**: the KCP path is AES-CFB with a CRC32, and a CRC32 is linear, not a MAC. Separate from `transport_encrypted` so encryption cannot be read as integrity; published while 0 so that its becoming 1 is a visible event |
| `gameserver_kcp_sessions` | gauge | `map_id`, `game` | KCP sessions in the listener's table, pre-authentication included. Bounded by `GAMESERVER_KCP_MAX_SESSIONS` (default 4096). Compare with `handshakes_pending + connections`: a table much larger than both is sessions that never handed off — normal only for the idle-timeout window |
| `gameserver_kcp_sessions_created_total` | counter | `map_id`, `game` | KCP sessions opened (a `PUSH sn=0` from a new endpoint, or a new conversation from a known one) |
| `gameserver_kcp_sessions_rejected_total` | counter | `map_id`, `game`, `reason` | New sessions refused before any state was created — `reason=global_cap\|per_ip_cap\|rate\|backlog`. A refused opener is retransmitted by the peer, so one blocked client can count several times. Any sustained rate is a flood or a limit set below real load; see RUNBOOK, "KCP listener limits" |
| `gameserver_kcp_sessions_closed_total` | counter | `map_id`, `game`, `reason` | Sessions the transport itself closed — `reason=idle` (no datagram for 60 s), `dead_link` (a segment hit 20 unacknowledged transmissions), `slow_consumer` (send queue past its hard limit). Application closes (kick, refused join, `disconnect`) are not counted here |
| `gameserver_kcp_datagrams_dropped_total` | counter | `map_id`, `game`, `reason` | Inbound UDP datagrams dropped by the listener — `reason=oversize` (> 1500 B, never parsed), `undersize`, `rate` (per-session token bucket; KCP retransmits them), `bad_crypto` (wrong or missing `TRANSPORT_KEY`), `fec`, `no_session` (not a session opener from an unknown endpoint), `conv_mismatch`, `malformed`. `bad_crypto` climbing is the signature of a client built with a different key |
| `gameserver_kcp_writes_rejected_total` | counter | `map_id`, `game` | Application frames larger than one maximum wire frame; each one closes its session. Zero forever on a healthy server |
| `gameserver_kcp_datagrams_received_total` | counter | `map_id`, `game` | Datagrams the single KCP receive thread took off the socket (handled or dropped) |
| `gameserver_kcp_segments_retransmitted_total` | counter | `map_id`, `game` | KCP segments sent more than once (fast, early and timeout retransmissions), every session, closed ones included. Rising while `gameserver_kcp_datagrams_dropped_total` stays flat means loss or ACK delay on the **path**, not in the process (#473) |
| `gameserver_kcp_retransmits_total` | counter | `map_id`, `game`, `kind` | KCP retransmissions split by `kind=fast` (fast and early retransmits: duplicate-ACK evidence of reordering or isolated loss) or `kind=timeout` (RTO expiry: burst loss or an ACK delay past the RTO, each costing at least one RTO of latency). Every session, closed ones included; the two sum to `gameserver_kcp_segments_retransmitted_total` (#473) |
| `gameserver_kcp_snd_queue_max` | gauge | `map_id`, `game` | Largest `snd_queue` (segments outside the send window, never sent) over live sessions at the latest 1 Hz sample. Above 0 means a send-window stall (#473) |
| `gameserver_kcp_snd_buf_max` | gauge | `map_id`, `game` | Largest `snd_buf` (segments inside the window, not yet removed by `una`) at the latest 1 Hz sample (#473) |
| `gameserver_kcp_unacked_max` | gauge | `map_id`, `game` | Largest count of sent segments waiting for an ACK at the latest 1 Hz sample (#473) |
| `gameserver_kcp_rto_max_ms` | gauge | `map_id`, `game` | Largest retransmission timeout, in ms, at the latest 1 Hz sample (#473) |
| `gameserver_kcp_srtt_max_ms` | gauge | `map_id`, `game` | Largest server-measured smoothed RTT, in ms, at the latest 1 Hz sample (#473) |
| `gameserver_kcp_srtt_avg_ms` | gauge | `map_id`, `game` | Mean server-measured smoothed RTT, in ms, over live sessions that have measured one, at the latest 1 Hz sample; 0 when none has (#473) |
| `gameserver_kcp_rmt_wnd_min` | gauge | `map_id`, `game` | Smallest receive window, in segments, a client advertises at the latest 1 Hz sample; `-1` with no session. 0 means a client stopped reading (#473) |
| `gameserver_kcp_receive_busy_seconds_total` | counter | `map_id`, `game` | Time that receive thread spent handling datagrams. **Its rate is the thread's utilisation**: every session shares it, and near 1.0 the kernel drops datagrams for every player at once (`/proc/net/snmp` `Udp: RcvbufErrors`), seen as mass `dead_link` closes. Measured ~0.4-0.55 at 95 players with AI enemies on the WSL dev box |
| `gameserver_gc_collections_total` | counter | `map_id`, `game`, `generation=0\|1\|2` | Garbage collections since process start. A gen-2 rate during a load run is the first thing to read when tick p99 jumps |
| `gameserver_gc_allocated_bytes_total` | counter | `map_id`, `game` | Managed bytes allocated since start; its rate over a run is the allocation pressure the hot paths are meant to keep near zero |
| `gameserver_gc_pause_seconds_total` | counter | `map_id`, `game` | Total GC pause time since start. Every second here is a second the tick thread could not run, so it separates "a collector pause missed the budget" from "the tick did too much work" |
| `gameserver_gc_heap_bytes` | gauge | `map_id`, `game` | Managed heap size after the last collection |
| `gameserver_process_cpu_seconds_total` | counter | `map_id`, `game` | Process CPU time (user + system, all threads) since start; its rate is cores used |
| `gameserver_process_working_set_bytes` | gauge | `map_id`, `game` | Resident memory of the process |
| `gameserver_snapshots_max_shed_age` | gauge | `map_id`, `game` | Longest deferral, in snapshots, any entity on any live connection has reached. **High-water mark** — it does not fall while a connection lives, so read the rate of climb, not the level. The scheduler is strictly oldest-first, so it is bounded by the number of dirty entities in one observer's AOI and not by session length; a value that keeps climbing means the budget is too small for the crowd |
| `gameserver_player_saves_total` | counter | `map_id`, `game`, `status=ok\|error` | Persistence results from the async saver, **one increment per player per attempt** — not per sweep. A single stuck player therefore contributes an increment every sweep for as long as it is online, so read this against `players_online` before reading a large `error` total as a large number of distinct victims. Mirrored onto `/status` as `player_saves_ok` / `player_saves_error` / `player_save_error_ratio`, and crossing a per-sweep failure ratio of 50% also raises one `Error` log line (`Player save sweep DEGRADED`), because on a dev box this counter is not scraped by anything (#402) |
| `gameserver_events_published_total` | counter | `map_id`, `game`, `type` | Cross-server events handed to the event stream by `EventPublisher`. With the Redis backend this counts hand-offs into the publish queue, not confirmed `XADD`s — subtract the two counters below for what actually reached the stream |
| `gameserver_events_dropped_total` | counter | `map_id`, `game` | Events dropped **oldest-first** because the Redis event stream's bounded publish queue (4096) was full — i.e. Redis was unreachable long enough to fill it — or the event was offered after shutdown. Zero forever on a healthy server; any non-zero rate means the gateway relay is missing events |
| `gameserver_events_publish_failures_total` | counter | `map_id`, `game` | Events dropped after exhausting the `XADD` retry budget (3 attempts with short backoff). Distinct from `dropped`: these reached the head of the queue and still could not be written. Sustained increments alongside a flat `dropped` means Redis is up but refusing writes (e.g. OOM under `noeviction`) |
| `gameserver_analytics_events_published_total` | counter | `map_id`, `game` | Analytics events (ADR 0004) the `events:analytics` stream wrote with a successful `XADD`: `session_end`, `level` and custom events together. An event still waiting in the bounded queue is not counted yet; one whose `XADD` failed after its retries is counted as `publish_failed` in the dropped counter instead. Primed to zero after the exporter starts. Same value as `analytics.published` on `/status` |
| `gameserver_analytics_events_dropped_total` | counter | `map_id`, `game`, `reason` | Analytics events that did not reach `events:analytics`, by reason. Nothing is dropped silently: every drop adds one to exactly one reason. All seven reason series are primed to zero. Same values as `analytics.dropped` on `/status`. Reasons: `rate_session` (the player's token bucket, 1 event per second with a burst of 10, was empty), `rate_process` (the per-process limit of 100 events per second across all players was exceeded), `not_allowed` (the event type or a field is not on the declared allowlist, a value rule failed, or the entity id is not a connected player), `too_large` (a size limit of the envelope or of its `data` object was exceeded), `no_sink` (the emitter is disabled because `ANALYTICS_PLAYER_KEY` is unset or empty, or no Redis is configured; custom events count here as well, because the engine sink is installed even when the emitter is disabled. If the declared allowlists fail validation at startup, no sink is installed, custom events return `NoSink` to the caller uncounted, and the startup log names each error), `queue_full` (the bounded in-process queue, 4096 entries, was full and the oldest entry was dropped, or the queue was already closed), `publish_failed` (the `XADD` still failed after its retry budget) |
| `gameserver_resyncs_total` | counter | `map_id`, `game` | Keyframes **requested by a client** — see below |
| `gameserver_players_kicked_total` | counter | `map_id`, `game` | Duplicate-login kicks (ADR-20): connections force-closed because a `session_superseded` event on `events:kick` named their join-token jti. Entity released immediately, no reconnect hold. Pair with the gateway's `gateway_kick_publish_total`: publishes without matching kicks means events are being lost or mis-addressed |
| `gameserver_handshakes_pending` | gauge | `map_id`, `game` | Accepted sockets inside the join handshake right now. Outside `players_online` and outside `capacity`; bounded by `GAMESERVER_MAX_PENDING_HANDSHAKES` |
| `gameserver_handshakes_rejected_total` | counter | `map_id`, `game`, `reason` | Handshakes refused before authentication: `pool_full` (closed at accept, pending pool at its bound), `timeout` (no complete join frame within `GAMESERVER_HANDSHAKE_TIMEOUT_MS` — idle socket, partial prefix or partial body), `malformed` (first frame was not a well-formed `MsgJoinToken`), `protocol_version` (refused with `protocol_version_mismatch`), `sgl_version` (refused with `sgl_version_mismatch`: the client's `sgl_id` names other Shared.GameLogic sources under `GAMESERVER_SGL_MISMATCH=refuse`, or it sent none while `GAMESERVER_REQUIRE_SGL_ID=1`). Not a capacity refusal |
| `gameserver_handshakes_sgl_unidentified_total` | counter | `map_id`, `game` | Clients admitted without an `sgl_id` on `join_token` (builds from before the field). A **migration instrument**, like `gameserver_handshakes_unversioned_total`: flat at zero across a deploy window is the evidence that `GAMESERVER_REQUIRE_SGL_ID=1` will not lock out real players. Not on `/status` |
| `gameserver_handshakes_sgl_mismatch_warned_total` | counter | `map_id`, `game` | Clients admitted although their `sgl_id` names other Shared.GameLogic sources, because `GAMESERVER_SGL_MISMATCH=warn`; each is also logged at Warning with both ids. Always zero under the default `refuse`, where the same client is `gameserver_handshakes_rejected_total{reason="sgl_version"}`. Any non-zero value is a client predicting with logic this server does not run. Not on `/status` |
| `gameserver_messages_rejected_total` | counter | `map_id`, `game`, `reason` | Post-authentication messages ignored because the server does not support their type. Currently `unknown_type`; the connection remains open for forward compatibility. Separate from tick-validated inputs and pre-authentication handshake rejections |
| `gameserver_inputs_dropped_total` | counter | `map_id`, `game`, `reason` | Inputs discarded at ingest: `connection_budget` (one connection exceeded `GAMESERVER_MAX_INPUTS_PER_TICK` between two drains) or `queue_full` (the world-wide queue hit `GAMESERVER_MAX_PENDING_INPUTS`). A rising `connection_budget` from one map with flat `processed_inputs` is one client flooding; a rising `queue_full` is the population as a whole |
| `gameserver_inputs_coalesced_total` | counter | `map_id`, `game` | Movement-only inputs that replaced the sender's previous queued movement in place. **Not a loss** — the tick integrates one direction per player per tick regardless — but the rate says how far above the tick rate clients are sending |
| `gameserver_transfers_rejected_total` | counter | `map_id`, `game` | `MsgTransferMap` refused because one was already in flight on that connection |
| `gameserver_commands_received_total` | counter | `map_id`, `game` | `CommandRequest`s received (MsgType 32), every opcode and outcome, customer-range opcodes included (ADR-36; their own series follow below) |
| `gameserver_commands_accepted_total` | counter | `map_id`, `game` | Commands answered `ok = true` |
| `gameserver_commands_rejected_total` | counter | `map_id`, `game`, `reason` | Commands answered `ok = false`. `reason` is the `CommandResult.error` code (`unknown_opcode`, `invalid_payload`, `rate_limited`, `not_found`, `out_of_range`, `slot_mismatch`, `not_owner`, `unavailable`, and since ADR-34 `insufficient_balance`, `cap_exceeded`, `not_for_sale`, `level_too_low`, `inventory_full` and the other economy refusal reasons passed through by pick-up, use, buy and sell — `docs/API.md`, "Economy refusals"), or `protocol_version` for a command from a peer below protocol 3 (answered `unknown_opcode`). A climbing `rate_limited` from one map is one client over `CommandLimits` (10 burst, 5/s); a climbing `unavailable` is the character store or Nakama failing. A customer command whose handler fails with a code outside the other four customer reasons (ADR-36) is counted in the customer counter as `customer_error`; the client still receives the handler's own code |
| `gameserver_commands_customer_received_total` | counter | `map_id`, `game` | Customer-range `CommandRequest`s (ADR-36, opcodes 1000-1999) that reached the dispatch, registered or not. Counted before the shared bucket, so a request the shared bucket refuses is in `received` and in `rejected{reason="rate_limited"}`. A subset of `gameserver_commands_received_total` |
| `gameserver_commands_customer_accepted_total` | counter | `map_id`, `game` | Customer commands answered `ok = true`. A subset of `gameserver_commands_accepted_total` |
| `gameserver_commands_customer_rejected_total` | counter | `map_id`, `game`, `reason` | Customer commands answered `ok = false`. `reason` is one of exactly `unknown_opcode` (no handler registered for the opcode), `invalid_payload` (request payload above `CommandLimits.MaxRequestPayload`), `rate_limited` (shared bucket, rate-class bucket or full worker queue), `unavailable` (the engine's check of the handler's output failed, or the handler threw) and `customer_error` (the handler failed with a code outside the other four reasons). The handler's own code is never a label value; the client still receives it in `CommandResult.error`. Any other reason is counted as `customer_error`, so the label set stays at five values. A subset of `gameserver_commands_rejected_total` |
| `gameserver_commands_customer_duration_milliseconds` | histogram | `map_id`, `game` | Wall-clock duration of one customer `CommandHooks.Handle` call, in milliseconds (default OpenTelemetry buckets; the instrument has unit `ms`, so the Prometheus name carries `_milliseconds`). Not recorded for requests refused before the handler runs |
| `economy_outbox_pending` | gauge | `map_id`, `game` | `economy_ops` rows in state `pending` or `debited`, set after each reconciler pass (boot, then every 30 s); 0 before the first pass. Staying above 0 for several passes is a stuck operation — RUNBOOK, "Economy outbox and reconciler" |
| `economy_reconciler_retries_total` | counter | `map_id`, `game` | Outbox rows claimed and re-driven by the reconciler, one per row per pass |
| `economy_compensations_total` | counter | `map_id`, `game` | Confirmed refunds (`<op>:comp`) after the second store refused a two-store changeset |
| `economy_refusals_total` | counter | `map_id`, `game`, `reason` | Economy refusals, primed at zero for `insufficient_balance`, `cap_exceeded`, `inventory_full`, `unknown_resource`, `wrong_holder`, `not_for_sale`, `level_too_low`, `out_of_range`, `operation_id_reused`, `store_unavailable`, `invalid_field`, `too_many_entries`, `duplicate_resource`, `zero_delta`, `delta_out_of_range`, `invalid_payload`, `catalog_version_conflict`. Any other reason is counted as `store_unavailable`, so the label set stays bounded. Counted by the economy core and the delivery puller (`wrong_holder` for a delivery with an account entry); command-level checks such as vendor range are counted in `gameserver_commands_rejected_total` |
| `economy_changesets_total` | counter | `map_id`, `game`, `side`, `result` | One per store answer: `side=account\|character`, `result=applied\|replayed\|refused\|unknown`. `unknown` on `account` is Nakama not answering; on `character`, the game-state database |
| `economy_deliveries_applied_total` | counter | `map_id`, `game` | Nakama deliveries newly applied to a character; replays after a lost acknowledgement are not counted |

> **A counter that has never incremented is not in `/metrics` at all.** The OpenTelemetry
> Prometheus exporter emits an instrument only once it has recorded a value, so on a
> healthy server `gameserver_snapshots_entities_shed_total`,
> `gameserver_snapshots_removals_deferred_total` and `gameserver_resyncs_total` are simply
> **missing** rather than zero. Verified on a live server 2026-09-09: with
> `GAMESERVER_MAX_SNAPSHOT_BYTES=0` the two shedding counters do not appear, while
> `gameserver_snapshots_bytes_total` and the `..._max_shed_age` gauge do (a gauge's
> callback always runs).
>
> This matters because those are the *alarm* counters: the ones that vanish are exactly
> the ones whose absence means "everything is fine", and in a dashboard that reads
> identically to "the scrape is broken" or "this build does not have the feature". When
> you need to distinguish the two, read **`/status`**, which always publishes
> `snapshot_entities_shed`, `snapshot_removals_deferred`, `snapshot_max_shed_age`,
> `snapshot_bytes` and the `max_snapshot_bytes` that produced them — as plain zeros when
> nothing has happened. Alert on the `/status` field or on `absent()`-tolerant PromQL, not
> on a bare counter rate.

### The rule that follows from it

> **Push-recorded counters must be primed after the MeterProvider exists. Pull-based
> observable gauges need not be.**

Both halves are live in this codebase and they look contradictory until the rule is
stated, so it is stated here rather than left to be re-derived:

| | Mechanism | Ordering requirement |
|---|---|---|
| `gameserver_inputs_rejected_total{reason}`, `gameserver_input_anomaly_alerts_total` | `Counter.Add()` — a measurement **pushed** once | **Must** be primed *after* `MetricsEndpoint.TryStart` builds the provider. `GameMetrics.PrimeCounters()` |
| `gameserver_transport_encrypted`, `gameserver_transport_authenticated` | `CreateObservableGauge` — a callback **pulled** at scrape time | None. `GameMetrics.SetTransportPosture` may be called before `TryStart`, and is |
| `gameserver_kcp_*` | `CreateObservableGauge` / `CreateObservableCounter` — pulled from the listener's `KcpListenerStats` at scrape time | None. They report 0 until `GameServerHost.RunAsync` binds the listener and registers it with `SetKcpStatsProvider` |
| `gameserver_kcp_*_max`, `gameserver_kcp_srtt_avg_ms`, `gameserver_kcp_rmt_wnd_min` | `CreateObservableGauge` — pulled from `KcpCounterSampler`'s latest published 1 Hz sample | None. `SetKcpSampler` runs in the `GameServerHost` constructor; until the first sample (about 1 s after the listener binds) they report 0, and -1 for the window minimum |

A push with nothing subscribed to the meter is silently dropped; a pull runs whenever the
scrape happens, so when its backing state was set is irrelevant. That is why
`PrimeCounters()` is deliberately *not* in the `GameMetrics` constructor while
`SetTransportPosture()` deliberately *is* called before the endpoint starts.

**Both arrangements are correct. Do not "fix" either one to match the other.** The counter
priming was in the constructor first, passed every unit test — they read the mirrored
`long` fields, not a scrape — and produced no series at all on a live server;
`AlarmCountersAreVisibleAtZeroOnlyAfterPriming` now reproduces production's construction
order so that regression fails loudly.


## Input rejection and the anomaly score (roadmap A1/A2)

**What this is for.** Server authority already stops the cheats that matter — movement is
integrated from the server's own speed stat, "never on how many input packets a client
sends". The gap was that **nothing observed**: `ValidationLogic` refused an input and the
server dropped it, so a client probing the rules left no trace. These counters are that
trace. They change no enforcement.

### The counters

`gameserver_inputs_rejected_total{reason}` — inputs that reached the tick and were refused.
Distinct from `gameserver_inputs_dropped_total`, which is ingest backpressure.

`gameserver_messages_rejected_total{reason="unknown_type"}` counts well-formed messages whose
type has no server handler. It is a dispatch-level protocol signal: unknown messages are ignored,
and the authenticated session stays open. The reason set is bounded; message type values are not
used as metric labels. This separate counter preserves the input counter's tick-validation meaning.
With Debug logging enabled, the server also records the unknown numeric type id; an
`IsEnabled(LogLevel.Debug)` guard avoids formatting or allocating that diagnostic when disabled.

| `reason` | Meaning | Honest cause? |
|---|---|---|
| `entity_gone` | Entity destroyed between ingest and tick | **Yes** — a benign race |
| `dead_entity` | Input from a dead player | **Yes** — one round trip of it after every death |
| `stale_tick` | `input.Tick <= LastInputTick` | **Ambiguous** — reordered UDP, or a reconnecting client whose tick counter restarts against a held entity |
| `invalid_direction` | Vector NaN/inf/oversized | **No** — the shipped client normalises before sending |
| `attack_target_unresolved` | Target id did not resolve | **Yes** — target despawned in flight |
| `attack_target_dead` | Target already dead | **Yes** — someone else's blow landed first |
| `attack_out_of_range` | Target outside attack range | **Yes** — target moved in flight; rises with RTT |
| `attack_on_cooldown` | Cooldown had not expired | **Mostly** — client cooldown prediction drift |
| `attack_other` | Validator reason this build does not classify | **N/A** — means the classifier is stale, i.e. a bug in `InputRejection` |
| `attack_target_untargetable` | Target resolved but cannot be attacked: an item, a projectile, or a player held for reconnect | **Yes** — the target's connection dropped in flight |
| `attack_cannot_act` | Attacker under crowd control that forbids acting (stun) | **Yes** — a stunned client keeps sending until the status reaches it |
| `ability_unknown` | Ability id not in the content set | **Yes** — stale hotbar, or client and server content disagree |
| `ability_on_cooldown` | Global ability cooldown had not expired | **Mostly** — client cooldown prediction drift |
| `ability_out_of_range` | Target or aim point outside the ability's range | **Yes** — target moved in flight |
| `ability_target_unresolved` | Entity-targeted ability with no target that resolves to a live entity | **Yes** — target despawned in flight |
| `ability_target_dead` | Target already dead | **Yes** — someone else's blow landed first |
| `ability_caster_dead` | Caster dead (`AbilityLogic.ValidateCast`) | **Yes** — in practice `dead_entity` catches a dead caster's input first, so this stays near zero |
| `ability_cannot_cast` | Caster under crowd control that forbids casting (stun or silence) | **Yes** — as `attack_cannot_act` |
| `ability_missing_aim` | Area or projectile ability without a usable aim point (none, or one with no direction from the caster) | **Unknown** — whether the shipped client can produce it is not established; weighted benign until it is |
| `ability_other` | Validator reason this build does not classify | **N/A** — a bug in `InputRejection`, as `attack_other` |

**Combat authority at a glance** (the test lab's view): rejected casts and attacks by reason are
the `attack_*` and `ability_*` series above; a dead caster's or attacker's input is `dead_entity`.
For example `sum by (reason) (rate(gameserver_inputs_rejected_total{reason=~"attack_.*|ability_.*"}[1m]))`.
`attack_target_untargetable`, `attack_cannot_act`, `ability_cannot_cast` and
`ability_missing_aim` were counted under `attack_other` / `ability_other` before they had series
of their own; a non-zero `*_other` now again means only "the classifier is stale".

**Every series in the table is primed to zero at startup**, so "no rejections" reads as `0` rather
than as an absent series. That is deliberate and it is why the reasons are a bounded enum
rather than the validator's free-form strings — which additionally embed
attacker-controlled values (the rejected vector, the target id) and would be unbounded
cardinality a client could mint on demand.

`gameserver_input_anomaly_alerts_total` — times an account's decaying score first crossed
the alert threshold. **Observation only; no player is ever acted on.**

`gameserver_combat_attack_rate_violations_total` — times an ACCOUNT landed more **accepted**
attacks inside the audit window than one entity's cooldown permits. **Observation only; no
player is ever acted on.**

Read it differently from the rejection counters, because it is their complement rather than
more of the same. Every attack counted here **passed validation** — the per-attack cooldown
check is exact for one entity and blind to anything that hands an account a different one,
and nothing persists a cooldown across entities. So an account exceeding the rate through
such a route produces **no rejections at all**: `inputs_rejected` and the anomaly score
stay flat, and this is the only series that moves.

A non-zero value is not evidence of a known exploit — today a reconnect reattaches the same
entity, cooldown intact, and the routes that do yield a fresh one cost more time than the
500 ms cooldown they reset. Treat a rise as "a path that should not exist now does",
whether that path is a cheat or a bug of ours.

### `/status`

`inputs_rejected`, `inputs_rejected_by_reason` (every reason, always, including zeros),
`anomaly_accounts_tracked`, `anomaly_accounts_over_threshold`, `anomaly_alerts`,
`anomaly_accounts_dropped`, and `anomaly_top_accounts` — the per-account breakdown, which
cannot be a metric label without unbounded cardinality.

`attack_rate_violations` — the same count as the metric above.

`anomaly_top_accounts` is ordered **by score, not by rejection count**. The account with
the most rejections is usually the one with the worst connection, and putting that player
at the top of a list an operator reads as "most suspicious" is how a latency problem gets
mistaken for cheating.

### How to read it — and the limit on how far

> **⚠️ There is no measured baseline for an honest player's rejection rate.** Every
> figure this repository has is from loopback, where the latency that produces most
> rejections does not exist. Until that baseline is measured against real players on real
> networks, **no threshold here is tuned**, and the default alert score is a placeholder
> chosen to flag sustained forged input and nothing else.

That limit is why the score deliberately counts **only `invalid_direction`**. An earlier
version gave the latency-explicable reasons a weight of 0.1; its own test disproved it, and
the measured reason is worth stating exactly, because the obvious explanation is the wrong
one. At that weight a player producing an out-of-range attack on every one of 200 inputs
lands *within a rounding artefact* of the default threshold of 20 — but not the way you
would guess: a plain sum of `0.1` two hundred times is `20.000000000000014`, which
**overshoots**. What put the real score under the line is that the decay runs before every
addition, shaving the running total continuously so it never quite reaches `200 x weight`.
Measured: `19.999998878470578`, short by `1.1e-06`.

**That shortfall scales with how fast the machine ran the loop** — slower hardware decays
more between records and falls further short, faster hardware converges on the plain sum,
which is over the line. So whether a maximally laggy player was flagged depended on host
speed. That is a coin flip, not a threshold. A weight small enough to be safe and large
enough to matter cannot be chosen without the baseline, so the score answers the one
question it can answer honestly: *how much input is this account sending that the shipped
client cannot produce?* The other reasons are still counted and still published per
account — they are just not treated as evidence.

**Reading the breakdown matters more than the total.** An account whose rejections are all
attack-path is lagging. One producing `invalid_direction` is sending packets the shipped
client cannot produce — and note even that is a client that *tried*, not one that
achieved: the server already ignores the value.


### Live acceptance, 2026-09-09

Measured against a real server (`--metrics-addr=:9401`, `GAMESERVER_ENEMIES=false`) driven
by `loadtest -join direct -movement still`. Counters differenced across each run.

**Priming works — but only because it happens after the MeterProvider exists.** On a server
that has never refused an input:

```
gameserver_input_anomaly_alerts_total{map_id="map_01"} 0
gameserver_inputs_rejected_total{map_id="map_01",reason="attack_on_cooldown"} 0
... all nine reasons, all 0 ...
```

(Recorded before ADR-33 D3. The same scrape today also carries `game="cuvara"` on every line.)

> **This did not work at first, and the failure was invisible to every test.** Priming was
> originally done in the `GameMetrics` constructor, which runs one line *before*
> `MetricsEndpoint.TryStart` builds the provider — so the measurements had nothing
> subscribed to the meter and were dropped. Unit tests passed (they read the mirrored
> `long` fields, not the scrape) and a live `/metrics` showed **no series at all**. It is
> now `GameMetrics.PrimeCounters()`, called after `TryStart`, and
> `AlarmCountersAreVisibleAtZeroOnlyAfterPriming` guards the ordering.

**Each abuse mode moves exactly its own reason, and nothing else:**

| Run | Counter movement |
|---|---|
| `-abuse direction -abuse-players 2` (of 10) | `invalid_direction` **+446** (2 x 223), all other reasons **0** |
| `-abuse stale -abuse-players 2` (of 4) | `stale_tick` **+296**, all others **0** |
| `-abuse attack -abuse-players 2` (of 4) | `attack_target_unresolved` **+298**, all others **0** |
| **8 honest players, no abuse** | **no rejections of any reason** |

**The honest arm scores zero in the same measurement.** In the mixed 10-player run the 8
honest players produced no rejections at all, and only the 2 abusers were tracked:

```
inputs_rejected         : 446
accounts_tracked        : 2      accounts_over_threshold : 2      anomaly_alerts : 2
lt-...-00000  score=187.61  rejections=223  alerts=1  {invalid_direction: 223}
lt-...-00001  score=187.61  rejections=223  alerts=1  {invalid_direction: 223}
```

**And the weighting does what it claims.** After all three runs, six accounts are tracked
and only two have a non-zero score:

```
lt-e0f80fbe-00000   score= 92.39   rejections=223     <- invalid_direction
lt-e0f80fbe-00001   score= 92.39   rejections=223     <- invalid_direction
lt-815d8b30-00001   score=  0.00   rejections=149     <- stale_tick / attack_target_unresolved
lt-815d8b30-00000   score=  0.00   rejections=149
```

The bottom two rows are the design working: **149 refused inputs each, and a score of
zero.** Counted, published, visible to an operator — and not treated as evidence, because
nothing about them is something an honest client could not also produce. The drop from
187.61 to 92.39 on the top rows is the 60-second half-life decaying between runs.

### Exercising it

`loadtest` can generate each pattern deliberately, so the counters are testable rather
than only observable in production:

```bash
# 2 of 50 players send an oversized movement vector; the rest behave.
go run ./cmd/loadtest -players 50 -abuse direction -abuse-players 2 -movement still ...
```

`-abuse` takes `none` (default), `direction` → `invalid_direction`, `stale` →
`stale_tick`, `attack` → `attack_target_unresolved`. Abusive players are chosen by index,
so a run is reproducible. Use **`-movement still`** for anything measured against a
stationary population — `cluster` marches players out of the AOI within ~25s.



## Frame arrival order (`frame_order_*`) — the ADR-22 measurement

`/status` publishes five fields recording whether a frame can reach the per-connection
decode step out of order. They exist to answer ADR-22's open question — whether the
nonce-as-sequence replay rule needs a sliding window — **by measurement rather than
assumption**, and to keep answering it.

| Field | Meaning |
|---|---|
| `frame_order_observed` | Input frames whose arrival order was inspected |
| `frame_order_inversions` | Frames with a tick **strictly below** the highest seen on that connection — genuine reordering or replay |
| `frame_order_duplicates` | Frames repeating the highest tick seen |
| `frame_order_largest_backward_jump` | How far back the worst inversion reached — the minimum width a sliding window would need |
| `frame_order_forward_gaps` | Frames arriving more than one tick above the previous highest — a lost or unsent frame |

**Expected value for `inversions` and `duplicates`: exactly zero, always.** Measured at
zero across 22,374 frames on both transports under injected reordering, loss and
duplication — `backend/docs/BENCHMARK.md` Part XII. A non-zero reading means the transport
stopped delivering in order, which is a **security-relevant** change and not merely a
performance one: it is the condition under which a strict monotonic replay counter would
start refusing legitimate frames.

`forward_gaps` is different and is **not** an alarm: a strict monotonic rule must accept
gaps, because a genuinely lost frame leaves a hole in the counter and refusing to move past
it would turn packet loss into a disconnect.

> **This is not the same thing as `stale_tick`.** That counter lives in the tick loop, two
> queues downstream — the per-connection ingest coalescer and the world-wide pending list —
> and the coalescer silently absorbs an out-of-order movement input before it is ever
> reached. `stale_tick` reports post-queue order; these fields report arrival order. Reading
> one for the other answers neither question. The reconnect measurement in Part XII shows
> them diverging completely: `stale_tick` at 596 while `frame_order_inversions` stayed at 0.


Useful queries:

```promql
histogram_quantile(0.99, rate(gameserver_tick_duration_seconds_bucket[5m]))  # tick p99
rate(gameserver_player_saves_total{status="error"}[5m])                      # save error rate
increase(gameserver_player_saves_failed_total[5m]) > 0                     # removal saves gave up
sum(rate(gameserver_player_saves_total{status="error"}[5m]))
  / sum(rate(gameserver_player_saves_total[5m]))                             # save FAILURE RATIO - alert >0.1
sum(gameserver_players_online)                                               # CCU
sum by (game) (gameserver_players_online)                                    # CCU per game
sum by (game, map_id) (gameserver_entities)                                  # entities per map
rate(gameserver_resyncs_total[5m])                                           # interning health
rate(gameserver_tick_overruns_total[5m])                                     # base rate sustainable?
rate(gameserver_tick_backlog_dropped_total[5m])                              # sim time vs real time
sum by (group) (rate(gameserver_sim_group_runs_total[5m]))                    # observed group Hz
```

### The multi-rate group metrics

The simulation runs three groups — `critical`, `world`, `background` — at
independently configured frequencies (`SIM_CRITICAL_HZ` / `SIM_WORLD_HZ` /
`SIM_BACKGROUND_HZ`, defaults 60/15/5; see `docs/README.md` and the scheduler
section of `docs/DESIGN.md`). Both group instruments carry a `group` label rather
than being three separately-named metrics: the groups are configuration, so a name
that encoded the group would have to change whenever a group did, and a dashboard
cannot sum across differently-named series.

**`gameserver_sim_group_runs_total` is the scheduler's self-check.** The groups run
on one integer tick timeline, so where two groups both have systems their run counts
are in exactly the configured rate ratio (at 60/15/5 that would be 12 : 3 : 1) over
any window long enough to smooth the edges. Drift in that ratio is a *scheduler*
defect, not a load symptom — load makes every group slower together, because they
run inside the same tick.

**Which series actually appear today.** The counter is incremented per group by
`SimulationSchedule.RunDue`, which skips a group with no registered systems
entirely. Every `IEcsSystem` in the current build declares
`SimulationGroup.World` (the three enemy-AI systems), so **`group="world"` is the
only series a stock server emits.** The critical group's work — input processing and
held-direction movement — runs directly in the tick-loop body rather than as a
declared system, so it is counted in `gameserver_tick_duration_seconds` and not
here; the background group ships empty by design. A `group="critical"` or
`group="background"` series appearing means systems were registered in those
groups, not that something broke.

**`gameserver_sim_group_duration_seconds` attributes tick cost.** It is what turns
a rising `gameserver_tick_duration_seconds` into an answer. A tick that overruns
while `group="world"` accounts for most of its duration is a world-simulation
problem, and lowering `SIM_WORLD_HZ` is a real remedy — it spreads that cost over
more base ticks without touching prediction latency. An overrun where the group
durations account for very little of the tick is the opposite finding: the cost is
in the loop body (input drain, held movement, snapshot gather), and the only lever
there is `SIM_CRITICAL_HZ` itself, because that work runs on every base tick by
construction.

> **Bucket caveat.** Only `gameserver_tick_duration_seconds` has an explicit-bucket
> view (`MetricsEndpoint.TickDurationBuckets`). The group histogram uses the SDK's
> default boundaries, which are sized for *milliseconds* while these values are
> recorded in *seconds* — so nearly every observation lands in the lowest bucket and
> `histogram_quantile` over it is not informative. Use `_sum` / `_count` for a mean
> per group until a view is added.

### `gameserver_tick_overruns_total` — the configured critical rate is too fast

Incremented once for every base tick whose work took longer than the base period
(`1 / SIM_CRITICAL_HZ` — 16.7 ms at the default 60 Hz). It is logged as a WARNING
only past twice the budget, so the counter sees overruns the log does not.

**Expected value: approximately zero.** A non-zero sustained rate means one thing:
**`SIM_CRITICAL_HZ` is not sustainable on this host at this load.** It is not a
transient, and it is not something more players will fix. The responses, in order
of directness:

1. **Lower `SIM_CRITICAL_HZ`** to the next divisor that still divides
   `SIM_WORLD_HZ` and `SIM_BACKGROUND_HZ` cleanly (30 works with 15/5; 45 does
   not — the server refuses to start rather than round). This is the honest fix
   when the host simply cannot do 60 Hz.
2. **Move work off the base tick.** Compare
   `gameserver_sim_group_duration_seconds{group="world"}` against the tick duration:
   if the world group accounts for the overrun, it is landing on those base ticks
   and a lower `SIM_WORLD_HZ` spreads it out without touching prediction latency.
3. **Suspect the host, not the server.** Tick timing on a box shared with a load
   generator or a deploy moves by more than 3× (`backend/docs/BENCHMARK.md`,
   ADR-7). An overrun rate measured on a contended host is a fact about the host.

A rising overrun rate with `gameserver_tick_backlog_dropped_total` still at zero is
the survivable state: individual ticks are late, the loop absorbs them by not
sleeping, and simulation time is still tracking real time.

### `gameserver_tick_backlog_dropped_total` — simulation time is behind real time

Incremented **by the number of base ticks dropped**, not by one, each time the loop
finds itself `MaxLagTicks` (8) or more base ticks behind the wall clock, gives up on
the backlog and resynchronises its deadline to now. Always accompanied by a WARNING.

**This is the serious one.** It means the server stopped simulating some interval of
time altogether. Every consequence is visible to players and none of them is
recoverable after the fact:

- **The world ran slower than the clock.** Cooldowns, spawn timers and every other
  tick-based timer (`docs/DESIGN.md`, "Tick-based timers") advanced less than the
  elapsed wall time. Two servers that dropped different amounts are no longer in
  the same time base.
- **Inputs in the dropped window were never applied.** Clients predicted them and
  will be reconciled backwards, which reads as rubber-banding.
- **The snapshot stream skipped.** Snapshots are gated to the world rate, so a
  dropped backlog removes whole world intervals from the delta stream.

The counter is deliberately a *drop* rather than a catch-up: running the missed
ticks back to back costs more than the budget it reclaims, so a server that falls
behind falls further behind and never recovers (the comment on `MaxLagTicks` in
`TickLoop.cs` states this as the reason). The design chooses a bounded, measurable
loss over an unbounded spiral — which is exactly why this counter must be alerted
on. Any value above zero deserves investigation; a sustained rate means the server
is not keeping up and needs either a lower `SIM_CRITICAL_HZ` or fewer players.

**Capacity figures measured while this is non-zero are invalid**, in the same way
and for the same reason as figures measured under a high resync rate: the server
was not doing the work the numbers claim to describe.

### `connections` vs `players_online` — disagreement is a DEFECT

Unlike the pair below, these two must be **equal** at all times. They are two
measurements of the same quantity by different means: `players_online` is a counter
balanced by hand on join and on leave, `connections` is the live size of the
registry the snapshot broadcast iterates. Neither is derived from the other, on
purpose — that is the only reason a gap between them is observable at all.

| Reading | Meaning |
|---|---|
| `connections == players_online` | healthy |
| `connections > players_online` (e.g. `connections: 1`, `players_online: 0`) | connections are outliving their players. The server pays a full AOI scan, delta encode and socket write **per phantom viewer per world tick** for sockets nobody owns, while reporting a pod an operator would read as idle |
| `connections < players_online` | the join/leave balance has drifted. `players_online` is what feeds capacity and allocation decisions, so this is the more dangerous direction |

Bots (`GAMESERVER_BOTS`) are player entities holding no connection: they appear in
neither number. Sockets still inside the join handshake appear in neither either —
those are `handshakes_pending`.

**Why the field exists.** #401 reported `snapshot_bytes` climbing at ~16.4 KB/s on a
server reporting `players_online: 0`. With no connection count published, deciding
between "a connection is leaking" and "`players_online` is lying" took three 30 s
samples, a read of the broadcast source and a socket table out of the container. One
request answers it now.

### `snapshot_*` counters on an empty server — they must stand still

With no connection registered, every `snapshot_*` counter must be **flat**: no
viewer means no gather, no encode and no write. A steady climb with
`connections: 0` is the #401 defect — the per-tick deltas were reset inside the
"are there any viewers" branch while the recording calls ran unconditionally, so a
world tick with no viewers recorded the **last connected client's tick, again**, at
the world rate, for the life of the process.

Two properties of that reading are worth keeping, because they are what identified
it and would identify a recurrence:

- **The climb was bit-exact.** `snapshot_bytes` rose by exactly 1140 and
  `snapshot_entities_gathered` by exactly 279 every world tick. Real traffic varies
  per tick because the delta varies; a perfectly constant per-tick increment is a
  replayed value, not work.
- **`snapshots_sent` stayed still while the others climbed.** It is the one counter
  whose delta is reset at the top of the tick rather than inside the branch. Two
  counters recorded three lines apart disagreeing is what located the bug.

A second map on the same build, same bots and same enemies, that had never carried a
client read 0 for all of them — the control arm that ruled out the bots.

### `gameserver_entities` vs `gameserver_players_online` — disagreement is CORRECT

**These two gauges are expected to differ, and a difference is not a leak.** They
count different things: `players_online` counts live *connections*,
`gameserver_entities` counts *entities in the world*. On disconnect the
connection goes immediately but the entity is held for the reconnect grace
period, so `entities` stays above `players_online` for the length of that hold
and then converges.

Measured on the live local stack, 2026-08-12, sampling both gauges every 2 s
across two disconnects:

```
07:28:17  player_count=2  players_online=2  entities=2   both clients connected — all agree
07:28:42  player_count=1  players_online=1  entities=2   one disconnects; its entity is held
07:29:11  player_count=1  players_online=1  entities=1   hold expires 29 s later
07:30:47  player_count=0  players_online=0  entities=1   second disconnects
07:31:19  player_count=0  players_online=0  entities=0   hold expires 32 s later
```

Two things to take from it. While both clients were steadily connected the
gauges agreed *exactly*, in every sample — so a disagreement **while everyone is
connected** is a real signal, not this effect. And the divergence closed after
~29 s and ~32 s, matching the 30 s map-server hold, so the lag is bounded by a
known constant rather than open-ended.

What WOULD be a defect: `entities` staying above `players_online` well past the
hold (60 s+ on a map server) with no one connected, or the two disagreeing while
connection count is stable. Seeing `entities > 0` with `players_online = 0` for a
few tens of seconds after everyone leaves is the hold doing its job.

The registry's `player_count` field (Redis hash `servers:id:<id>`) tracks
`players_online`, not `entities` — it agreed with it in all 450 samples above.

### `gameserver_resyncs_total` — what a rising rate means

**Expected value: approximately zero.** A healthy fleet does not resync.

A client sends `MsgResync` only when it cannot reconstruct world state from the
delta stream. Since entity-id interning shipped, the overwhelmingly likely cause
is that a snapshot referenced an entity handle the client had no binding for —
**the server and that client disagree about the interning table.**

If this rate is non-zero and sustained, look here first:

1. **Interning is misbehaving.** Handles are per connection and reset at every
   keyframe; a client that keeps failing to resolve them is either losing
   snapshots or disagreeing about where the interval boundary is. See
   `shared/docs/DESIGN.md`.
2. **What it costs you.** Every resync forces a full keyframe, which is the most
   expensive snapshot the server sends. A fleet resyncing constantly is doing
   keyframe work at delta frequency — bandwidth and tick cost both rise, and the
   delta encoding is buying nothing.
3. **What it hides.** A high resync rate means clients are reconstructing far
   less state than the snapshot count suggests. Any capacity or bandwidth figure
   measured while this is elevated is describing a stream nobody successfully
   consumed. Treat such a measurement as invalid, not merely as worse.

**This counter deliberately excludes the periodic keyframe** (every N snapshots,
by design). Counting routine keyframes here would bury the signal under a
constant background rate, and the signal is the entire reason the counter exists.

The client-side counterpart is `resyncs` in `backend/loadtest`'s JSON result,
which counts the same event from the other end. The two should agree; if the
loadtest sees resyncs and the server does not, the requests are not arriving.

**There is deliberately no gateway-side equivalent.** The gateway handles only
`MsgAuth`, `MsgEnterWorld` and `MsgDisconnect` — `MsgResync` travels client to
game server directly, because the gateway is a redirector and not in the gameplay
data path ([ADR-3](../../docs/ARCHITECTURE-DECISIONS.md#adr-3--gateway-is-a-redirector-not-a-router)).
A gateway counter here would always read zero, which is worse than absent: a
permanently-zero series looks like a healthy signal rather than a missing one.

### `gameserver_nakama_reward_outcomes_total` — the only thing watching the meta hop from the consumer's side

The reward path fails **quietly by construction**: `NakamaClient` logs a warning
and the batcher re-queues, so a hop that is broken for every player looks
identical to a healthy one from inside the game. ADR-24 §8.1 recorded that
nothing in the deployment noticed, and that the first notice in practice was a
human reading pod logs. This counter is what replaced that.

It is on the **consumer's** side on purpose. Nakama's own k8s probes answer for
the metrics listener `:9100`, which the meta hop's TLS never covers — so they
cannot see the client API on `:7350` be unreachable, untrusted or wedged. This
counter can, because it is a record of what actually happened when this process
tried to use it.

Every failure mode that has genuinely occurred lands on a label:

| What happened | Outcome |
|---|---|
| A stale `Allocated` GameServer left on a plaintext `NAKAMA_URL` after the hop moved to TLS. Nakama's TLS listener answers `400 Client sent an HTTP request to an HTTPS server`. **Measured on k3d-rpg-dev, 2026-09-13** — one pod, every reward RPC failing, the game itself playing perfectly | `not_granted` |
| A self-signed Nakama with no `NAKAMA_TLS_PIN`: .NET refuses the certificate, `HttpRequestException` before any answer | `unknown` |
| The client-API mux wedged while `:9100` still answers — the gap ADR-24 §8.1 names | `unknown` (timeout) |
| Gold committed, leaderboard write failed | `partial` |
| Batch over Nakama's per-batch cap — **the batcher splitting as designed, not a failure** | `too_large` |

**`granted` is counted too, and that is not padding.** The alert reads a ratio,
and a failure counter with no denominator cannot tell "the hop is broken" from
"nobody killed anything" — the second being the normal state of an idle map.
`too_large` is excluded from the failure side for the mirror-image reason: a
routine background rate is somewhere for a real signal to hide.

**Counted in the batcher, not in `NakamaClient`.** The batcher is the one place
that sees every answer exactly once, retries included, so a hop that fails and is
retried forever shows a rising non-granted rate rather than one lost kill.

`deploy/monitoring/alerts.yaml` turns it into the repository's **first alert
rule** — `NakamaRewardsNotLanding` fires when more than half of the answers on a
map have not landed for ten minutes. Read that file before changing the labels
here; the expression names them.

## Testing

`GameServer.Tests/Observability/GameMetricsTests.cs` collects points through the
OpenTelemetry SDK's in-memory reader — no HTTP server involved.

`GameServer.Tests/Observability/GameMetricsGameLabelTests.cs` is the meter-wide label
audit: a raw `MeterListener` over every instrument on the meter, which sees each
measurement with the tags it was recorded with, before any aggregation. It fails when any
measurement lacks `game` or `map_id`, or when an instrument records nothing. See "Labels on
every series" above. A new instrument has to be fed in its `DriveEverything`.
