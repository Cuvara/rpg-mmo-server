# Monitoring — dev observability stack

One container gives the whole backend a metrics UI:

```bash
cd backend/deploy
make monitoring-up          # docker compose --profile monitoring up -d
```

| URL | What |
|-----|------|
| http://localhost:3000 | Grafana (`admin` / `localdev`, override with `GRAFANA_USER` / `GRAFANA_ADMIN_PASSWORD`) |
| http://localhost:9090/targets | Bundled Prometheus — scrape health |
| http://127.0.0.1:9093 | Alertmanager (`ALERTMANAGER_PORT`), loopback only, no authentication. Delivers warning/critical alerts to Discord — see "Alerting" below |
| `localhost:4317` / `localhost:4318` | OTLP gRPC / HTTP ingest (traces, logs, metrics — for later) |
| `127.0.0.1:3100` | Bundled Loki query API (`LOKI_PORT`), loopback only, no authentication. Container logs (compose) and pod logs (k8s) are shipped here by Alloy — see "Logs" below |

`make monitoring-down` stops LGTM, Alertmanager and the exporters, `make monitoring-logs` tails LGTM, `make monitoring-targets` prints target health from the CLI.

> **Port already in use?** Grafana's 3000 is a popular port (Cocos Creator, Node dev
> servers…). Set `GRAFANA_PORT=3001` in `backend/deploy/.env` and re-run
> `make monitoring-up`. Docker Desktop silently drops a host binding it cannot
> take, so a missing mapping in `docker ps` is the symptom.

---

## Why `grafana/otel-lgtm` and not a hand-rolled stack

The obvious build is `prometheus` + `grafana` services with our own provisioning
files, and that was the first attempt. It was dropped in favour of the official
`grafana/otel-lgtm` image because:

- **One container instead of two-plus.** Grafana, Prometheus, Loki, Tempo,
  Pyroscope and an OpenTelemetry Collector, already wired to each other
  (datasources provisioned, exemplars linked Prometheus→Tempo→Loki).
- **Nothing to maintain.** Datasource UIDs, versions and cross-links are the
  image's problem. We own a handful of small files (see below).
- **OTLP is already listening.** The moment the C# game server or the gateway
  emits traces or structured logs, `:4317`/`:4318` accept them — no second
  round of infrastructure work. A hand-rolled Prometheus would have needed
  Loki + Tempo + a collector bolted on later.
- **It is Grafana's own dev-stack image**, so the graduation path to Grafana
  Cloud (below) is the documented one.

Trade-off: it is a *dev* stack. Single binary set, single node, no HA. Loki's
retention is 7 days (see "Logs"); Prometheus retention is 15 days / 20 GB.
Tempo and Pyroscope keep the image's defaults. Production goes to Grafana Cloud or
kube-prometheus-stack — see the graduation paths at the bottom.

## What we own

### Tenant metrics

`tenant_watch_register` writes one `/watch/<tenant>.json` Prometheus file_sd registry per
started tenant. `tenant-scrape` is a pinned `quay.io/prometheus/prometheus:v3.5.0`
agent (the repository has no local image or bundled version metadata to verify a
different tag). It uses host networking because tenant metrics bind only to
`127.0.0.1`; its web listener is `127.0.0.1:19190`, and it publishes no Docker
port. The agent reads the registry, keeps the bounded allowlist in
`monitoring/prometheus-tenant.yaml`, and remote-writes to the loopback-published
bundled Prometheus. Start the human-gated path with:

```bash
docker compose --profile monitoring --profile tenant-watch up -d tenant-scrape
curl -s 127.0.0.1:19190/api/v1/targets
curl -s "127.0.0.1:${PROMETHEUS_PORT:-9090}/api/v1/query" --get --data-urlencode 'query=up{job="tenant"}'
curl -s "127.0.0.1:${PROMETHEUS_PORT:-9090}/api/v1/query" --get --data-urlencode 'query=count by (tenant,service)({job="tenant"})'
ss -ltnp | grep -E ':(19190|9090)\b'
```

**Why the tenant job is not in `prometheus.yaml`.** The bundled Prometheus runs inside
`lgtm` on the compose bridge network. Tenant metric ports are bound to `127.0.0.1` on the
host, which that container cannot reach, and publishing them would widen the exposure. The
tenant `scrape_configs` therefore live in `monitoring/prometheus-tenant.yaml`, which only the
host-network `tenant-scrape` agent reads; `prometheus.yaml` carries a pointer comment. The
one new host socket is the agent's own web listener, `127.0.0.1:19190` (loopback, not a
Docker-published port, and no tenant port is published or re-bound).

**Remote-write bind requirement.** The agent writes to `http://127.0.0.1:${PROMETHEUS_PORT}`,
so `PROMETHEUS_BIND` must be `127.0.0.1` (the default) or `0.0.0.0` while `tenant-scrape`
runs. A specific non-loopback address makes the receiver unreachable on loopback and every
tenant sample is dropped once the 128 MiB WAL fills. The URL is not rendered from
`PROMETHEUS_BIND` by design.

**Tenant series and platform alerts.** Every tenant series carries a `tenant` label and reuses
platform `service` values and metric names (`gateway`, `gameserver`, `gameserver_tick_*`,
`gameserver_players_online`). The platform rules in `monitoring/alerts.yaml` that could match
them (`GatewayTargetDown`, `GameServerTargetDown`, `GameServerMapTargetDown`,
`GameServerTickOverrun`, `NakamaRewardsNotLanding`, `NakamaRewardPathSilent`,
`GatewayRedisUnreachable`) select `tenant=""`, so tenant series are excluded: a healthy tenant
cannot mask a dead platform gateway and tenant overruns cannot fire or dilute the platform
alert. Tenant paging on the remote-written series is a follow-up; today tenants are paged by the
`tenant-watch` probe rules (see "Tenant watch"). Cases are in `monitoring/alerts_test.yaml`
(rule-test semantics are NOT_AVAILABLE locally: `promtool` is not installed; run the command
under "Offline validation" where Docker is available).

The scrape `sample_limit` is 250 samples per target. A target that exceeds it
fails as a whole (`up=0` and a sample-limit error); partial samples are not
stored. The host planning cap is 100 tenants, matching the tenant allocation
slots. Count histogram buckets and label combinations as separate series.

Budget 64 allowlisted series per target (including histogram buckets and bounded
reason/result combinations), plus 10 synthetic `up`/`scrape_*` series. Thus
`targets x (64 + 10)` is 222 series for starter (3 targets), 296 for standard
(4 targets), and at most 29,600 at the 100-tenant allocation cap. These are
planning estimates, not measurements or an enforced series quota. The hard
per-scrape bound is `targets x (250 + 10)`: 780 / 1,040 per tenant, or 104,000
for 100 standard tenants. Label churn can create more historical series; the
sample limit is not a TSDB series quota. Investigate excess using the count
query above and reduce tenant admission or label dimensions before raising
limits. `label_limit: 40` rejects a scrape with too many retained labels.
The label allowlist retains tenant, stack, service, map_id and bounded operational
dimensions; player/entity/session/connection identities and unknown labels drop.
Do not add identity labels to existing families: dropping them can create
duplicate labelsets, which also fail the target scrape.

Game server names come from `gameserver-dotnet/docs/METRICS.md`; gateway names
come from `gateway/metrics/metrics.go`. Nakama names are based on upstream
[`v3.40.0/server/metrics.go`](https://github.com/heroiclabs/nakama/blob/v3.40.0/server/metrics.go):
`GaugeSessions` emits `sessions`, and `Api`/`ApiRpc` increment
`overall_request_errors`. The allowlist accepts the `nakama_` prefix and optional
counter `_total` suffix. Exact live exposition remains unverified; compare
`curl -fsS http://127.0.0.1:<NAKAMA_METRICS_PORT>/metrics` on the VM before
grading these counters. Do not assume the older `nakama_api_count` example
below matches the pinned server. Synthetic scrape series are generated by
Prometheus and are unaffected by metric relabeling.

Prometheus v3.5.0 is a pinned 3.x LTS choice supporting agent mode and underscore
escaping; equality with the version inside LGTM 0.11.15 is an **assumption**, not
verified locally (Docker daemon unavailable, no image pull performed). The
agent renders the receiver port into a tmpfs config because Prometheus does
not expand environment variables in remote_write URLs. Its 128 MiB WAL tmpfs
is bounded and lost on restart; a receiver outage can exhaust it and cause
sample loss. This collector is not durable buffering. Port 19190 is outside
the tenant allocation range 20000-29919 and all Compose defaults; run one agent
per host. The registry is mounted read-only, with no tenant secrets.

Live scrape on the cloud test VM is **HUMAN_REQUIRED**. Run the commands above
from the host deploy directory only after the external gate is approved and
LGTM is running. Expect three targets for starter and four for standard, all
UP, with tenant/stack/service labels (both maps use service=gameserver).
Inspect target errors and agent logs, check the Nakama exposition, and verify
all tenant metric ports with `ss -ltnp`: every one must show 127.0.0.1, as must
19190 and the receiver port. The receiver has no tenant scrape targets itself;
query its remote-written series. After deprovision, the tenant JSON must be
absent and the agent target list must drop that tenant after discovery refresh.
Old historical samples remain until retention expires.

The bundled Prometheus defaults to 15 days and 20 GB TSDB retention, overridable
with `PROMETHEUS_RETENTION_TIME` and `PROMETHEUS_RETENTION_SIZE` in Compose; the flags
`--storage.tsdb.retention.time` and `--storage.tsdb.retention.size` are always passed by
`monitoring/run-prometheus.sh`.
The first limit reached wins. Fifteen days preserves two weeks of comparisons;
20 GB bounds blocks on a small VM while leaving space for Loki and the WAL.
The size limit is not a filesystem quota: allow additional free space for WAL,
head chunks and compaction. This policy covers all bundled Prometheus series.

Files under `backend/deploy/monitoring/`. Six are mounted into the `lgtm` image,
one into the `alertmanager` container and one into the `alloy` container; two more
are the check and its helper:

| File | Mounted at | Purpose |
|------|-----------|---------|
| `prometheus.yaml` | `/otel-lgtm/prometheus.yaml` | Scrape config (the documented override point of the image), `rule_files:` and the `alerting:` block that points at Alertmanager |
| `run-prometheus.sh` | `/otel-lgtm/run-prometheus.sh` | Copied startup script, adds the explicit TSDB retention flags and the optional external URL; must be executable (git mode 100755) |
| `prometheus-tenant.yaml` | `/etc/prometheus/tenant.yaml` (in `tenant-scrape`, not `lgtm`) | Tenant scrape job, allowlist and remote_write for the host-network agent (see "Tenant metrics") |
| `alerts.yaml` | `/otel-lgtm/alerts.yaml` | Prometheus alerting rules (see "Alerting") |
| `alertmanager.yml` | `/etc/alertmanager/alertmanager.yml` (in `alertmanager`) | Alert routing: info is dropped, warning/critical go to Discord |
| `grafana-dashboards.yaml` | `/otel-lgtm/grafana/conf/provisioning/dashboards/rpg-dashboards.yaml` | Extra dashboard provider, added *alongside* the image's own |
| `dashboards/rpg-gameplay.json` | `/otel-lgtm/dashboards-rpg/` | The "RPG Gameplay" dashboard |
| `loki-config.yaml` | `/otel-lgtm/loki-config.yaml` | Replaces the image's Loki config to turn on 7-day retention (see "Logs") |
| `alloy/config.alloy` | `/etc/alloy/config.alloy` (in `alloy`) | Log collector: discovery, labels, push to Loki (see "Logs") |
| `check-log-shipping.sh` | not mounted | Live check of log shipping against a running stack |

The `alertmanager`, `redis-exporter`, `postgres-exporter-meta`,
`postgres-exporter-game` and `node-exporter` services (see "Alerting"), and the `alloy` and
`docker-socket-proxy` services in `docker-compose.yml`
(profile `monitoring`) are ours too, and `tests/test_log_shipping.py` holds the
offline tests for all of the above. The k8s collector is a second Alloy under
`k8s/logging/` (see "Logs on k8s"); its `level` stage is the block of
`alloy/config.alloy` between the `shared level pipeline` markers, so editing that
block means regenerating `k8s/logging/40-alloy-config.yaml`.

Plus the `lgtm-data` volume on `/data` — every bundled component persists there,
so restarts keep the TSDB, Grafana state and Loki chunks.

### How extra scrape targets work

We mount `/otel-lgtm/prometheus.yaml` for pull-based scraping of processes that
already speak Prometheus. The pinned 0.11.15 image's `run-prometheus.sh` has no
extra-arguments hook, so we also mount our copy of that script read-only.
It preserves the stock flags and adds the optional external URL flags.
Prometheus 3.x expands environment variables in `external_labels` automatically.
On every `OTEL_LGTM_VERSION` bump, inspect `/otel-lgtm/run-prometheus.sh` in the
new image and re-copy its flags before applying our additions. The bind-mounted
host script must be executable because the image launches it directly; preserve
git mode 100755 on Linux checkouts. CD restores mode 0755 after copying the
downloaded bundle because GitHub artifact uploads do not preserve execute bits.

`PROMETHEUS_ENV` supplies the external `env` label on alerts, defaulting to the
Compose project name (including `docker compose -p ...`), then `dev` if absent.
Set it explicitly to distinguish stacks sharing a Discord channel.
`PROMETHEUS_EXTERNAL_URL` sets the browser-facing Prometheus URL used in Discord's
Source link. For an SSH tunnel forwarding local port 9090 to the VM's Prometheus,
use `PROMETHEUS_EXTERNAL_URL=http://localhost:9090`; each reader must open that
tunnel. Use a reachable authenticated proxy URL for a shared link. Empty preserves
the image's default container-hostname URL. `--web.route-prefix=/` keeps internal
API/readiness paths at `/` even if the external URL includes a path; the proxy must
strip that prefix. Alertmanager's default Discord template uses `.GeneratorURL`,
so it needs no `--web.external-url` override. CD writes both variables from the
GitHub Environment variables; `PROMETHEUS_ENV` falls back to its Compose project.

The mount **replaces** the image's file, so `monitoring/prometheus.yaml` starts
with a verbatim copy of the image's `otlp:` and `storage:` blocks (OTLP push
keeps working) and only adds `scrape_configs`. When bumping
`OTEL_LGTM_VERSION`, re-copy those two blocks:

```bash
docker run --rm --entrypoint sh grafana/otel-lgtm:<tag> -c 'cat /otel-lgtm/prometheus.yaml'
```

Targets:

| Job | Target | Notes |
|-----|--------|-------|
| `nakama` | `nakama:9100` | compose service, `--metrics.prometheus_port 9100` |
| `redis` | `redis-exporter:9121` | compose service (`monitoring` profile), `service="redis"` |
| `postgres-meta` | `postgres-exporter-meta:9187` | compose service (`monitoring` profile), `service="postgres"` |
| `postgres-game` | `postgres-exporter-game:9187` | compose service (`monitoring` profile), `service="postgres"` |
| `node` | `node-exporter:9100` | compose service (`monitoring` profile), `service="host"`. Host filesystem and memory; feeds the `Host*` alerts |
| `gateway` | `host.docker.internal:9102` | host-run `go run ./cmd/gateway/` |
| `gameserver` | `host.docker.internal:9101` | host-run C# `dotnet run` |
| `gateway-container` | `gateway:9102` | up with `--profile realtime` (i.e. `DEPLOY_MODE=containers`) |
| `gameserver-container` | `gameserver-dotnet:9101` | same profile |
| `gameserver-map02` | DNS A records for `gameserver-dotnet-map02`, port 9101 | Optional override service; refreshes every 30 s, zero targets when absent |

`host.docker.internal` resolves inside the container because the service
declares `extra_hosts: host.docker.internal:host-gateway` (needed on a plain
Linux engine; Docker Desktop provides it anyway). Targets for processes that are
not running show as **DOWN** — that is normal in a partial dev stack, not a
misconfiguration. LGTM and map02 share `gameserver-data`. Map02 uses underscore
metric escaping and preserves exporter labels; `GameMetrics.cs` attaches `game`
and `map_id` to every series, so the tick and reward rules grouped by those labels
cover `map_02` automatically (#580).

`GameServerMapTargetDown` warns after 2 minutes for each unreachable container
target, even while another map is healthy. It excludes the host job, which is down
by design with loopback-only container publications. A removed map02 container
eventually disappears from DNS discovery and cannot be detected by this rule;
`GameServerTargetDown` still covers all configured game-server targets being down.
This per-target warning also fires for the static map01 container target in a
host-only dev stack where that container is intentionally absent.

## Public status page

Availability for outside readers (control plane, portal, per-host gateway TCP and
Nakama HTTP) is a separate Uptime Kuma service, not part of the Prometheus stack
and not an alert source. It does not probe game UDP. Guide: [STATUS-PAGE.md](STATUS-PAGE.md).

## Metrics contract

### Gateway (Go, `backend/gateway/metrics`)

`gateway_redis_up` is refreshed by an in-gateway Redis probe every 15 seconds
(#578). Compose stacks no longer need `/readyz` traffic or a manual curl after
gateway restarts to keep `GatewayRedisUnreachable` accurate.

Exposed on a **separate listener** from the realtime port — `--metrics-addr`
(env `METRICS_ADDR`), default `:9102`; `off`/`none`/empty disables it.
`/metrics` is promhttp, `/healthz` returns 200 while the process lives
(liveness probe; use it for k8s `livenessProbe`).

| Metric | Type | Labels | Meaning |
|--------|------|--------|---------|
| `gateway_connections_active` | gauge | — | client sockets currently held |
| `gateway_auth_total` | counter | `game`, `result=ok\|fail` | MsgAuth outcomes |
| `gateway_enter_world_total` | counter | `game`, `result=ok\|fail` | MsgEnterWorld / map assignment outcomes |
| `gateway_allocations_total` | counter | `game`, `result=ok\|fail` | allocator (Agones) requests |
| `gateway_session_checks_total` | counter | `game`, `result=ok\|expired\|store_error` | session validations; `store_error` is Redis failing, not a session ending |
| `gateway_relay_events_total` | counter | — | cross-server events delivered by the relay |

Plus further unlabelled or non-game series (`gateway_rate_limited_total{reason}`,
`gateway_kick_publish_total{result}`, `gateway_redis_up`, `gateway_relay_up`,
`gateway_transport_*`, ...; `backend/gateway/metrics/metrics.go` is the list)
and the standard `go_*` and `process_*` collectors.

**`game` (ADR-33 D3)** is a game id from the gateway's `GAMES` list (`cuvara`
when `GAMES` is unset) taken from a **verified** token claim only. Anything
else, including a failed auth whose claim could not be verified, is counted
under `game="other"`, so a forged `gid` cannot mint series. Every
`(game, result)` pair of a configured game is pre-created at startup so
`rate()` has a zero baseline instead of a series that pops into existence on
the first failure; `other` is not pre-created.

### The C# metrics endpoint binds a wildcard (fixed 2026-08-06)

`METRICS_ADDR=:9101` (also `0.0.0.0:9101` / `*:9101`) binds `http://+:9101/` and
answers on **any** `Host`, so the in-network scrape (`gameserver-dotnet:9101`),
the host-mode scrape (`host.docker.internal:9101`) and a plain host probe
(`127.0.0.1:9101`) all work:

```bash
curl http://127.0.0.1:9101/healthz   # ok — no Host header needed
curl http://127.0.0.1:9101/metrics   # gameserver_* series
```

Historical note, kept because the workaround outlived the bug by weeks: OTel's
`PrometheusHttpListener` used to build its prefix with
`new UriBuilder("http", Host, Port)`, and `UriBuilder` rejects the HttpListener
wildcards `+` / `*` (`UriFormatException: Invalid URI: The hostname could not be
parsed`), so the endpoint never started. The process kept serving the game — only
observability was lost — so the symptom was just a scrape target stuck **DOWN**,
indistinguishable from "the process is not running". Compose worked around it by
setting `GAMESERVER_METRICS_ADDR` to the compose service name, which made probing
from the host require `curl -H 'Host: gameserver-dotnet:9101'`.
`MetricsEndpoint.cs` now rewrites the listener prefix in `ConfigureHttpListener`
(which runs before `Start`), so the workaround is gone. If a wildcard bind ever
regresses, fix it there — do **not** re-pin `GAMESERVER_METRICS_ADDR` to a name.

### C# metric names arrive with dots unless the scrape says otherwise

The C# exporter serves **OpenTelemetry instrument names**, which contain dots
(`gameserver.tick.duration`). Prometheus 3 negotiates UTF-8 metric names by
default, so it accepts and stores them verbatim — and every dashboard panel,
which queries `gameserver_tick_duration_seconds_bucket`, returns *No data*
against a target that reads perfectly **UP**. A green target list is therefore
not proof the dashboard works.

`monitoring/prometheus.yaml` pins `metric_name_escaping_scheme: underscores` on
both game server jobs, which makes the exporter emit the underscore form the
dashboard expects. Verify after any Prometheus or exporter bump:

```bash
curl -s http://127.0.0.1:9090/api/v1/label/__name__/values | grep -o 'gameserver[^"]*' | head
# want gameserver_players_online, NOT gameserver.players.online
```

### Game server (C#, `:9101`)

Owned by the game server module (`GameServer/Observability/GameMetrics.cs`
lists every instrument). The dashboard consumes
`gameserver_tick_duration_seconds` (histogram), `gameserver_players_online`
(gauge) and `gameserver_player_saves_total{status="error"}` (counter); the
alerts consume `gameserver_nakama_reward_outcomes_total{outcome}`,
`gameserver_players_online`, `gameserver_tick_overruns_total` and the
`gameserver_tick_duration_seconds_count` series of the same histogram. Panels
stay empty until that exporter is live.

**Every `gameserver_*` series carries `map_id` and `game`** (ADR-33 D3), from
one base tag set, so no instrument can drop either. `game` is the process's
`GAMESERVER_GAME_ID` (`cuvara` when unset). One process serves one game, so
the label adds no series; it exists because a `map_id` is only unique within a
game (two games may both have a `map_01`).

`gameserver_schema_ahead` (gauge, `map_id` and `game` labels only) is `1` when the
game-state database holds a migration the running binary does not contain, so an
older image is running on a newer schema, and `0` otherwise (also with no
`GAME_DB_URL`). It is set once at boot, with `/status` `schema_ahead`,
`schema_db_version` and `schema_binary_version` (#605). It is `1` during an
intentional rollback and returns to `0` after the newer image is redeployed
(`docs/RELEASE-RUNBOOK.md` §3, "Migration rule: expand, then contract"). **No alert
rule uses it**: a rollback is a deliberate operator action, so firing would page
for a state the operator just chose. Show it on a dashboard if a rollback should be
visible to the rest of the team. A `1` that nobody rolled back means the deployed
image tag is older than the database.

> Until 2026-09-13 this said `gameserver_save_errors_total`, which **has never
> existed** — the instrument is `gameserver.player.saves`, exported as
> `gameserver_player_saves_total` with a `status` label. The save-errors panel
> therefore read "No data" for its whole life, and "no data" on an error panel
> looks exactly like "no errors". Checked against a running pod's `/metrics`:
> every other metric named in this file does exist.

### Nakama (`:9100`)

Built-in Prometheus endpoint; useful series are `nakama_api_count`,
`nakama_socket_count`, `nakama_db_*`.

## Dashboard — "RPG Gameplay"

Provisioned (uid `rpg-gameplay`), deliberately minimal — the five numbers that
tell you whether the game is healthy:

| Panel | Query | Read it as |
|-------|-------|-----------|
| Tick duration p99 | `histogram_quantile(0.99, sum by (le, game, map_id) (rate(gameserver_tick_duration_seconds_bucket[5m])))` | Must stay far below the tick budget (66ms at 15Hz). Crossing it = the sim is late, clients rubber-band. |
| Players online | `sum by (game, map_id) (gameserver_players_online)` | Load per map of each game + total CCU across games. |
| Gateway connections active | `sum by (instance) (gateway_connections_active)` | Should track players online; a growing gap means sockets leak or clients stall before EnterWorld. |
| Auth / EnterWorld failure ratio | `rate(gateway_auth_total{result="fail"}[5m]) / rate(gateway_auth_total[5m])` | Sustained >10% = JWT secret mismatch with Nakama, expired tokens, or (EnterWorld) no server has capacity. |
| Save errors + allocation failures | `rate(gameserver_player_saves_total{status="error"}[5m])`, `rate(gateway_allocations_total{result="fail"}[5m])` | Anything non-zero is player progress at risk / Agones unable to give us pods. |
| Scrape targets up | `max by (job) (up)` | Which exporters are alive. |

**Per-map means per `(game, map_id)`** (ADR-33 D3). A map id is only unique
within a game, so every panel and alert rule that splits by map groups by
`(game, map_id)`, never by `map_id` alone: `by (le, game, map_id)` for the tick
histogram, `by (game, map_id)` elsewhere, `on (game, map_id)` for the join in
`NakamaRewardPathSilent`, and legends and alert annotations print
`<game>/<map_id>`. Grouping by `map_id` alone would sum two games' `map_01`
into one line, and the reward alerts would compare one game's failures with
another game's traffic. With only cuvara deployed every series reads
`cuvara/<map_id>`. The gateway panels are whole-gateway ratios and do not split
by map; split them by `game` ad hoc (`sum by (game) (...)`) when needed.
Follow the same rule for any new panel or rule.

Editing: change it in Grafana, then **Export → Save to file** back into
`monitoring/dashboards/rpg-gameplay.json` (provisioned dashboards are read-only
on disk — UI edits are lost on container recreate).

### Infra dashboards (import by ID, not bundled)

Host/DB/cache dashboards are community-maintained and version-churn a lot, so
they are not vendored. Once the matching exporter exists, import in Grafana via
**Dashboards → New → Import**:

| ID | Dashboard | Requires |
|----|-----------|----------|
| 1860 | Node Exporter Full | `node_exporter` on the VPS |
| 763 | Redis Dashboard for Prometheus Redis Exporter | `redis_exporter` |
| 9628 | PostgreSQL Database | `postgres_exporter` |
| 12740 | Kubernetes / Agones-friendly cluster view | kube-state-metrics (k3s tier) |

## Logs — container stdout to Loki

Tenant stacks are not shipped to this Loki: their logs stay on the host in a bounded `local` Docker log store and are read with `tenant.sh logs`; see [TENANTS.md](TENANTS.md), "Logs and retention".

The `monitoring` profile also ships the container logs of the compose stack to
the Loki bundled in `lgtm`, where Grafana's Loki datasource (provisioned by the
image) reads them. This section says how a line gets there, what was decided and
why, and how to query it. It covers compose; the k8s deployment has its own
subsection, "Logs on k8s", after "The check and the offline tests".

> **Status of verification.** Everything below describes what the files in this
> directory do. The offline tests (`tests/test_log_shipping.py`) check the
> compose file, the Alloy config, `loki-config.yaml`, `environments.tsv` and the
> CD file list without Docker. **The live check
> (`monitoring/check-log-shipping.sh`) has not been run**: no stack was started
> while this was written, so no line has been seen arriving in Loki, the bundled
> Loki (v3.5.7 in `grafana/otel-lgtm` 0.11.15) has not been observed loading our
> `loki-config.yaml`, and Alloy v1.11.3 has not been observed loading
> `config.alloy`. Run the check on a real stack before relying on any of it (see
> "The check and the offline tests").
>
> **First live run: what has to be observed.**
>
> 1. Alloy v1.11.3 loads `config.alloy` and a gateway line reaches Loki with
>    `env`, `service` and `level`.
> 2. The bundled Loki loads `loki-config.yaml` and `GET /config` shows
>    `retention_period` 1w and `retention_enabled: true`.
> 3. The copied blocks of `loki-config.yaml` are identical to
>    `/otel-lgtm/loki-config.yaml` inside the image `grafana/otel-lgtm:0.11.15`
>    (`docker run --rm --entrypoint sh grafana/otel-lgtm:0.11.15 -c 'cat
>    /otel-lgtm/loki-config.yaml'`). Until then they are only compared with the
>    repository file at the tag.
> 4. A game server line carries a real `level`. The game server logs JSON by
>    default; with `GAMESERVER_LOG_FORMAT=text` the check FAILs on purpose.
> 5. The proxy's behaviour on `archive`, `export` and `attach/ws` (the residual
>    risk below) is observed, not assumed.

### How a line flows

```
container stdout/stderr
  -> Docker engine (json-file logs)
  -> docker-socket-proxy   read-only filter on the Docker API (GET only)
  -> alloy                 discovery.docker + loki.source.docker + loki.process
  -> lgtm : Loki :3100     /loki/api/v1/push, inside the compose network
  -> Grafana (Explore, Loki datasource)   or   curl 127.0.0.1:${LOKI_PORT}
```

- **`docker-socket-proxy`** (`tecnativa/docker-socket-proxy`, version in
  `DOCKER_SOCKET_PROXY_VERSION`, default `0.3.0`) is the only container that
  mounts `/var/run/docker.sock`. It publishes no port and sits on the
  `log-collector` network, which is `internal: true` and joined only by the proxy
  and `alloy`.
- **`alloy`** (`grafana/alloy`, version in `ALLOY_VERSION`, default `v1.11.3`)
  mounts **no** Docker socket. It reads `monitoring/alloy/config.alloy`
  (bind-mounted read-only), keeps its read positions in the `alloy-data` volume
  so a restart continues instead of re-shipping, publishes no port (its UI on
  `:12345` stays inside the network), and starts after `lgtm` is healthy.
- **Loki** is the one inside `lgtm`. Alloy pushes to `http://lgtm:3100` on the
  compose network; the host port exists only for queries from the host.

### Decision: a socket proxy, not the log files

Two ways to give a collector the logs were considered. The collector must not
hold a writable Docker socket: anything that can `POST` to the socket can start a
privileged container, which is root on the host.

| | Read the log files | Read-only socket proxy (chosen) |
|---|---|---|
| Mechanism | bind-mount `/var/lib/docker/containers` read-only into Alloy | the proxy mounts the socket; Alloy speaks to the proxy over TCP |
| Consequence | The hosts here run Docker Desktop through WSL. The engine's container directory lives in the engine's VM and cannot be bind-mounted from the deploy directory, so this would work on a plain Linux VPS and not on the dev box. The files also carry no compose labels, so `service`, `game` and `server_id` would have to be guessed from container ids. | Works the same on Docker Desktop/WSL and on a Linux VPS. Discovery returns the compose labels, which is where `service`, `game` and `server_id` come from. |

**What the proxy allows.** `POST=0`, so no write verb passes whatever the path.
Of the read sections only `CONTAINERS`, `NETWORKS`, `PING` and `VERSION` are on:
container list, inspect and logs (what `discovery.docker` and
`loki.source.docker` call), the network list (discovery resolves addresses
through it), and the ping and version calls the Docker client makes to negotiate
an API version. `EVENTS` is off because Alloy polls (`refresh_interval =
"10s"`). Every other section (`INFO`, `AUTH`, `BUILD`, `COMMIT`, `CONFIGS`,
`DISTRIBUTION`, `EXEC`, `GRPC`, `IMAGES`, `PLUGINS`, `SECRETS`, `SERVICES`,
`SESSION`, `SWARM`, `SYSTEM`, `TASKS`, `VOLUMES`, `ALLOW_START`, `ALLOW_STOP`,
`ALLOW_RESTARTS`) is set to `0` explicitly, so a default that changes in a later
image tag cannot widen the surface silently. The `:ro` on the socket mount is
**not** the protection (a read-only mount of a socket can still be written to);
the proxy's method and path filter is. The offline tests assert these settings,
that the proxy publishes no port, and that its network is internal.

**Residual risk, stated plainly.**

- **Container inspect exposes each container's environment to the collector,
  secrets included** (database passwords, the JWT and join-token secrets, the
  Grafana admin password). Alloy's config does not use them and drops the
  discovery meta labels, but a compromised Alloy could read them.
- The proxy filters by method and path section, so with `CONTAINERS=1` every
  `GET` under `/containers/` passes, not only list, inspect and logs. By the
  proxy's design that includes endpoints that read a container's filesystem
  (`archive`, `export`) and `GET /containers/{id}/attach/ws`, the websocket
  attach, which can carry stdin. Both are properties of the image that were not
  tested here (the attach endpoint stays untested); treat the collector as able
  to read everything about the stack's containers.
- What limits it: the proxy has no published port and sits on an internal network
  that only it and Alloy join, and Alloy has no published port, so nothing outside
  the compose project can reach the proxy. Anything that can run a container on
  that network already has the Docker daemon.
- What the proxy buys: a compromised Alloy cannot start, stop or create
  containers, and cannot talk to the socket directly.

### Which containers are collected

Only the containers of **this compose project**. Several stacks (dev, staging,
production, scratch) can share one Docker daemon, so discovery is filtered on
`com.docker.compose.project=$COMPOSE_PROJECT_NAME`, and a relabel `keep` on the
same label backs it up. `COMPOSE_PROJECT_NAME` (default `rpg-mmo-meta`) and
`DEPLOY_ENVIRONMENT` (default `local`) are passed into the Alloy container from
`deploy/.env`: CD writes both, and `./stack.sh up --scratch` writes the scratch
values (`COMPOSE_PROJECT_NAME=<scratch project>`, `DEPLOY_ENVIRONMENT=scratch`,
`LOKI_PORT=4100`). The project name has to be written into the env file because
the project is set with `-p`, which a container cannot see. Every container of
the project is shipped, including Alloy's own and the proxy's.

### Label contract

This is the contract with the Studio hub's log view. The stream labels **Alloy
sends** are exactly these, enforced by a final `stage.label_keep`. (Observed live:
Loki itself adds one more index label on ingest, `service_name`, always equal to
`service` here, because its default `limits_config.discover_service_name` derives
it from `service`. It is not built from anything else, so it adds no streams;
filter on `service`. `detected_level` is structured metadata, not a label, and
does not appear in `/labels`.)

| Label | On | Source |
|---|---|---|
| `env` | every stream | `DEPLOY_ENVIRONMENT`, the identity in `environments.tsv` (`local` on a bare local stack) |
| `service` | every stream | one of the canonical values below. On compose it is the compose service name (`com.docker.compose.service`), except that every game server service (`gameserver-dotnet`, `gameserver-dotnet-map02`) is relabelled to `gameserver` |
| `level` | every stream | parsed from the line, see below |
| `game` | game server streams only | compose label `cuvara.log.game` = `${GAMESERVER_GAME_ID:-cuvara}`: the default game is `cuvara`, also when the variable is set but empty |
| `server_id` | game server streams only | compose label `cuvara.log.server_id` = the service's own server id (`${GAMESERVER_ID:-gs-dotnet-${GAMESERVER_MAP_ID:-map_01}}`; the override's second server is the literal `gs-dotnet-map_02`) |

#### Canonical `service` values

`service` is what the Studio hub filters by, so a role has **one** value whichever
collector shipped the line. This table is the contract: both collectors produce
exactly these values, and offline tests on both sides parse this table and fail
when a collector, a compose service or a k8s container disagrees with it
(`backend/deploy/tests/test_service_labels.py` for compose,
`backend/deploy/k8s/logging/tests/test_collector_manifests.py` for k8s). Compose
service names and container names are **not** renamed; the collector relabels
where the two differ.

| Role | `service` | Compose service(s) | k8s container (StatefulSet) |
|---|---|---|---|
| Game server | `gameserver` | `gameserver-dotnet`, `gameserver-dotnet-map02` | `gameserver` |
| Gateway | `gateway` | `gateway` | `gateway` |
| Nakama | `nakama` | `nakama` | `nakama` |
| Redis | `redis` | `redis` | `redis` |
| Postgres, meta database | `postgres` | `postgres` | `postgres` (`postgres-meta`) |
| Postgres, game database | `postgres-game` | `postgres-game` | `postgres` (`postgres-game`) |
| Monitoring: Grafana, Prometheus, Loki | `lgtm` | `lgtm` | none (runs on the host, under compose) |
| Monitoring: Alertmanager | `alertmanager` | `alertmanager` | none |
| Monitoring: Redis exporter | `redis-exporter` | `redis-exporter` | none |
| Monitoring: Postgres meta exporter | `postgres-exporter-meta` | `postgres-exporter-meta` | none |
| Monitoring: Postgres game exporter | `postgres-exporter-game` | `postgres-exporter-game` | none |
| Monitoring: Node exporter | `node-exporter` | `node-exporter` | none |
| Monitoring: tenant watch probe (opt-in `tenant-watch` profile) | `tenant-watch` | `tenant-watch` | none |
| Monitoring: tenant scrape agent (opt-in `tenant-watch` profile) | `tenant-scrape` | `tenant-scrape` | none |
| Monitoring: Docker socket proxy | `docker-socket-proxy` | `docker-socket-proxy` | none |
| Monitoring: the collector | `alloy` | `alloy` | `alloy` |
| Public status page (Uptime Kuma, opt-in `status` profile, `docs/STATUS-PAGE.md`) | `status-page` | `status-page` | none |
| MinIO object storage (asset bucket, docs/OBJECT-STORAGE.md) | `minio` | `minio` | `minio` |
| MinIO bucket bootstrap (one-off, compose only) | `minio-buckets` | `minio-buckets` | none |
| MinIO bucket bootstrap Job `minio-buckets` (k8s only) | `mc` | none | `mc` |
| Game database role provisioning (one-off, compose only) | `postgres-game-roles` | `postgres-game-roles` | none |
| Nakama migration (init container, k8s only) | `migrate` | none | `migrate` |
| Agones SDK sidecar (added by Agones to every game server pod, k8s only) | `agones-gameserver-sidecar` | none | `agones-gameserver-sidecar` |
| Default game role Job (k8s only) | `provision` | none | `provision` |
| Game database init Job (k8s only) | `psql` | none | `psql` |

- Several game server instances share the value `gameserver`. They are told apart
  by `server_id` (compose: `gs-dotnet-map_01`, `gs-dotnet-map_02`; k8s: the pod
  name) and by `game`, never by `service`.
- A new workload adds a row here, in the same change as its compose service or
  container; the tests fail until it does. A role that exists on only one platform
  says so in its name column.
- The relabel rules live in `monitoring/alloy/config.alloy` (the game server
  services) and `k8s/logging/config-k8s.alloy` (the game database); every other
  value is the compose service name or the container name unchanged.

Rules:

- **A stream without `game` is stack-wide** (gateway, Nakama, Redis, Postgres,
  lgtm, Alloy). Only game servers carry `game` and `server_id`. Every game server
  service in `docker-compose.yml` and `docker-compose.override.yml` must carry
  both compose labels; the offline tests fail when one is missing or disagrees
  with the service's `GAMESERVER_GAME_ID` / `GAMESERVER_ID`.
- **Never a high-cardinality label.** Every distinct label set is a Loki stream.
  Nothing is built from a container id or name, a user id, a connection id or a
  player. Discovery's `__meta_docker_*` labels are dropped and `label_keep`
  removes anything else (`container`, `filename`, …). Put per-request detail in
  the line and filter it with LogQL (`|= "..."`, `| json`), not in a label.
- **`level`** is read only from a line that looks like a JSON object (first
  non-space character `{`), from its `level` field, and normalised to one
  spelling per level: `trace` (trace, trc), `debug` (debug, dbg), `info` (info,
  inf), `warn` (warn, wrn), `error` (error, err), `fatal` (fatal, critical, crit,
  panic, dpanic). `information` and `warning` are also accepted, as harmless
  aliases: no service here prints them. What the services really write:

  | Service | Format | `level` spellings written |
  |---|---|---|
  | `gateway` | Go slog, JSON | `INFO` `WARN` `ERROR` `DEBUG` |
  | `nakama` | zap, JSON | `info` `warn` `error` `debug` `dpanic` `panic` `fatal` |
  | `gameserver-dotnet*` | one JSON object per line: `ts`, `level`, `category`, `msg`, optional `exception`, `game`, `map_id`, `server_id` | `TRACE` `DEBUG` `INFO` `WARN` `ERROR` `CRITICAL` (`NONE` exists but is never a logged level) |

  **Anything else is `unknown`**: a plain line, a line that does not parse, a
  missing field, a number, a custom word. The closed set is deliberate: an open
  one would mint a stream per distinct value. This change does not alter what the
  services print.
- **The game server's `level` needs JSON logs, which is its default.** The C#
  game server logs one JSON object per line unless `GAMESERVER_LOG_FORMAT=text`
  is set (the .NET simple console format: a header line such as
  `info: Category[0]` followed by indented message lines). With `text`, **every
  game server line ships with `level="unknown"`** (`env`, `service`, `game` and
  `server_id` are unaffected, they come from compose labels). There is no regex
  for the plain header on purpose: it would split one event over two streams, the
  header and its indented message lines. Compose forwards both knobs to every game
  server service, with the server's own defaults
  (`GAMESERVER_LOG_LEVEL=Information`, `GAMESERVER_LOG_FORMAT=json`, documented in
  `.env.example`), and so do the k8s ConfigMaps and the Agones dev fleet (see "Log
  level and format knobs on k8s").
- **Lines are shipped as written.** Non-JSON lines are not rewritten, dropped or
  wrapped, and JSON lines are only read, never changed.

### Retention: 7 days, enforced

The image starts Loki as `./loki/loki --config.file=./loki-config.yaml` from
`/otel-lgtm` and has no extra-args hook for Loki (Prometheus and the collector
have one), so no flag or variable sets retention. The only way to get a retention
period out of the bundled Loki is to own its config file: `lgtm` mounts our
`monitoring/loki-config.yaml` read-only over `/otel-lgtm/loki-config.yaml`, the
same pattern as `prometheus.yaml`.

- **Copied verbatim** from `grafana/docker-otel-lgtm` v0.11.15
  (`docker/loki-config.yaml`), the tag that matches `OTEL_LGTM_VERSION`:
  `auth_enabled`, `server`, `common`, `schema_config`, `ruler`,
  `pattern_ingester`, `ingester`, `frontend`, `query_scheduler`. The copy was
  compared with the repository file at that tag (fetched from
  `raw.githubusercontent.com` on 2026-11-16, and the copied blocks match it;
  upstream has no `compactor` and no `limits_config` block, so nothing of
  upstream is replaced by ours). It was **not** compared with the file inside the
  image `grafana/otel-lgtm:0.11.15`; that comparison is on the first-live-run
  list below.
- **Ours**, marked `OURS` in the file: `compactor` (`retention_enabled: true`,
  `delete_request_store: filesystem`, working directory under `/data/loki`, i.e.
  the `lgtm-data` volume) and `limits_config.retention_period: 168h`. Loki deletes
  through the compactor, so both are needed; `retention_period` alone is accepted
  and silently never applied.
- **On an `OTEL_LGTM_VERSION` bump, re-copy the copied blocks**, like
  `prometheus.yaml`, then re-apply the two `OURS` blocks. Otherwise Loki runs a
  config written for an older image:

  ```bash
  docker run --rm --entrypoint sh grafana/otel-lgtm:<tag> -c 'cat /otel-lgtm/loki-config.yaml'
  ```

- Deletion lags the cut-off by `retention_delete_delay` (Loki's default is 2h)
  plus one compaction pass, so expect data slightly older than 7 days.

**How to check it on a running stack.** Loki prints its effective configuration:

```bash
curl -s http://127.0.0.1:${LOKI_PORT:-3100}/config | grep -A3 -E '^(compactor|limits_config):'
# want  limits_config -> retention_period: 1w   (Loki may print 168h as 1w)
#       compactor     -> retention_enabled: true
```

`check-log-shipping.sh` does the same and accepts `168h`, `1w` or `7d`. The
offline tests only prove that the file says 168h and enables the compactor; they
do not prove that the running Loki loaded it, and that has not been observed yet
(see the status note above).

### Loki is loopback only, without authentication

Loki has no authentication in this stack and none is added, so nothing may
listen beyond loopback. The `lgtm` port mapping is `127.0.0.1:${LOKI_PORT}:3100`
with a **literal** `127.0.0.1`: there is deliberately no `LOKI_BIND` variable, so
no setting can widen it, and the override file keeps it that way. The offline
tests assert the literal in the base file and with the override; the live check
asserts it with `docker port`.

The k8s collector does not change the loopback bind: it reaches the same Loki over
the cluster's Docker network and publishes no port (see "Decision: how the
DaemonSet reaches Loki"). The price is that the whole `lgtm` container, not only
Loki, becomes reachable from every pod of that cluster; the residual risk recorded
there says what that includes.

`LOKI_PORT` differs per environment so that stacks sharing a host do not
collide, and `environments.tsv` reserves it like the other ports (the isolation
preflight checks it). `cd.yml` carries the same per-environment default, so no
GitHub Environment variable has to be set:

| Environment | `LOKI_PORT` |
|---|---|
| dev | 3100 |
| production | 3110 |
| staging | 3120 |
| scratch stack (`stack.sh up --scratch`) | 4100 |

### How to query

In Grafana: **Explore**, choose the Loki datasource, pick labels or paste LogQL.
From the host, against the loopback port:

```bash
LOKI=http://127.0.0.1:${LOKI_PORT:-3100}
logql() { curl -s -G "$LOKI/loki/api/v1/query_range" --data-urlencode "query=$1" --data-urlencode limit=20; }

logql '{env="local", service="gateway"}'                       # one service
logql '{env="local", level="error"}'                           # errors anywhere in the stack
logql '{env="local", service="nakama", level=~"warn|error"}'   # a severity range
logql '{game="cuvara"}'                                        # every game server of a game
logql '{game="cuvara", server_id="gs-dotnet-map_02"}'          # one game server
logql '{env="local", game=""}'                                 # stack-wide streams only (no game label)
logql '{env="local", service="gateway"} |= "timeout"'          # text filter inside the lines
logql '{service="gameserver", level="warn"}'                   # game server warnings: filter on the level label
logql '{service="gameserver"} | json | msg=~"(?i).*disconnect.*"'   # a field inside the JSON body
```

The `level` label is the way to filter by severity, for every service. The last
example needs the game server to log JSON (its default, see the note above) and
uses the `msg` field of its JSON line; the pattern is only an example. On a game
server set to `GAMESERVER_LOG_FORMAT=text`, `| json` finds nothing and `level` is `unknown`;
use a text filter (`|= "..."`) there.

`env` is the value of `DEPLOY_ENVIRONMENT` (`dev`, `staging`, `production`,
`local`, `scratch`). Without `start`/`end`, `query_range` looks at the last hour.
Label names: `curl -s $LOKI/loki/api/v1/labels`.

### The check and the offline tests

- **`monitoring/check-log-shipping.sh`** travels to hosts with `monitoring/` and
  needs bash, curl and docker only. Against a **running** `monitoring` profile it
  checks that Loki's host port is bound to `127.0.0.1` only; that Loki reports
  retention of 168h and the compactor enabled; that a marker line written by a
  short-lived container (started from the host's Docker CLI with the compose
  project and a service label set by hand, so no stack container needs a socket)
  reaches Loki with `env`, `service` and `level` and no id-like label, once as a
  JSON line (`{"level":"WARN",...}`, expected `level="warn"`, body unchanged) and
  once as a plain line (`level="unknown"`); and, when the `realtime` profile is
  up, that a gateway stream and a game server stream exist with `env`,
  `service`, `level` and, for the game server, `game` and `server_id` matching
  its compose labels (SKIP when that profile is down). The game server stream
  must carry a **real** level, one other than `unknown`: the check FAILs for a
  game server that logs plain text, and says that the game server must log JSON
  (`GAMESERVER_LOG_FORMAT=json`, the default). Output is `PASS:`/`FAIL:`/`SKIP:` lines and the exit
  status is 1 on any FAIL. Inputs: `COMPOSE_PROJECT_NAME`, `DEPLOY_ENVIRONMENT`,
  `LOKI_PORT`, `CHECK_TIMEOUT`. **NOT_RUN**: starting the stack needs the owner's
  go-ahead.

  ```bash
  cd backend/deploy
  docker compose --profile monitoring --profile realtime up -d
  bash monitoring/check-log-shipping.sh
  ```

- **`tests/test_log_shipping.py`** (Python unittest with PyYAML; no Docker, no
  Alloy binary; CI runs it in the `test-deploy-offline` job):
  `python -m unittest discover -s backend/deploy/tests -p "test_*.py"`. It covers
  pinned images, no Docker socket on `alloy`, a read-only proxy with writes off,
  an internal proxy network and no published port, the Loki port on a literal
  `127.0.0.1` with and without the override, every monitoring bind mount existing
  and listed in `cd.yml`'s required files, the Alloy config's structure and label
  rules, the game server compose labels, the 168h retention and compactor, and one
  distinct Loki port per row of `environments.tsv`. Alloy's syntax is checked only
  structurally (balanced braces and quotes, resolvable component references);
  Alloy itself is not run.

### Logs on k8s (`DEPLOY_MODE=k8s`)

When the realtime tier runs in a k3d cluster, the pod logs of the cluster go to
the **same Loki**, through a second collector: an Alloy **DaemonSet** in its own
namespace `rpg-k8s-logging` (`k8s/logging/`). The compose collector above only
sees containers of its own compose project, and in k8s mode the gateway, Nakama,
the data tier and the game servers are pods, not compose containers.

> **Status of verification.** Everything in this section describes what the files
> in `backend/deploy/k8s/logging/` do. **Nothing was applied to a cluster and no
> line was seen arriving in Loki**, so every run-time behaviour below is **not yet
> observed**. The offline tests (`k8s/logging/tests/`, `k3s/tests/`,
> `k8s/verify/tests/log_collector_test.sh`, `k8s/verify/tests/dev_up_logging_test.sh`)
> read the manifests and run `connect-loki.sh` and the collector block of
> `dev-up.sh` against fakes. "First live run on k8s" at the end of this
> section lists what has to be observed.

#### How a line flows on k8s

```
container stdout/stderr
  -> kubelet / container runtime          keeps the log of each container
  -> kube-apiserver  GET .../pods/<pod>/log     (pods/log)
  -> alloy DaemonSet (rpg-k8s-logging)    discovery.kubernetes + loki.source.kubernetes + loki.process
  -> Service loki (rpg-k8s-logging)       selector-less, port 3100
  -> EndpointSlice loki-lgtm              the address of the lgtm container on the Docker network k3d-<cluster>
  -> lgtm : Loki :3100                    /loki/api/v1/push, the same Loki as compose
  -> Grafana (Explore, Loki datasource)   or   curl 127.0.0.1:${LOKI_PORT}
```

- Alloy reads logs through the Kubernetes API. It mounts **no hostPath** and
  cannot read any file of the node.
- It runs once per node and ships only the pods of its own node (`NODE_NAME` from
  the downward API, a server-side field selector plus a second `keep` rule).
- The image is `grafana/alloy:v1.11.3`, the same version as the compose default
  `ALLOY_VERSION`; a test asserts the two are equal. Its read positions live in an
  `emptyDir`, so what happens to the lines around a pod restart is not yet
  observed.
- `k8s/logging/` holds `00-namespace.yaml`, `10-serviceaccount.yaml` (account
  `rpg-log-collector`), `20-rbac.yaml`, `30-alloy-env.yaml` (ConfigMap
  `alloy-env`), `40-alloy-config.yaml` (generated ConfigMap `alloy-config`),
  `50-daemonset.yaml`, `60-loki-service.yaml` (Service `loki`) and
  `connect-loki.sh`, which writes the EndpointSlice. The namespace is labelled
  Pod Security `restricted` in `warn` and `audit` mode (not `enforce`), so a
  violation is reported at apply time and a Kubernetes upgrade cannot be what
  stops logging.
- The `level` stage is **the compose one**, not a copy kept by hand.
  `k8s/logging/generate-config.py` copies the block between the markers
  `// BEGIN shared level pipeline` and `// END shared level pipeline` of
  `monitoring/alloy/config.alloy` into the k8s half
  (`k8s/logging/config-k8s.alloy`) and writes the result into
  `40-alloy-config.yaml`. That file is generated: do not edit it. After changing
  either source, run `python3 backend/deploy/k8s/logging/generate-config.py`;
  `generate-config.py --check` exits 1 on drift, and CI runs it.

#### Decision: how the DaemonSet reaches Loki (option A)

In k8s mode the monitoring stack still runs under compose on the host. Loki is
the one inside the `lgtm` container, published only on a literal `127.0.0.1`. A
pod cannot reach the host's loopback, and widening that bind is exactly what must
not happen (see "Loki is loopback only, without authentication"). Three ways were
considered:

| Option | What it does | Verdict |
|---|---|---|
| **A. Attach `lgtm` to the cluster's Docker network** | `connect-loki.sh` runs `docker network connect k3d-<cluster> <prefix>-lgtm` when it is not connected yet, reads the container's address on that network, and writes it into an EndpointSlice of the selector-less Service `loki`. Alloy pushes to `http://loki.rpg-k8s-logging.svc.cluster.local:3100/loki/api/v1/push`. The **whole container** joins the network, so every listener in it (Grafana, Prometheus, OTLP as well as Loki) is reachable from every pod. | **Chosen** by the run lead. |
| A + NetworkPolicy | A, plus an egress policy in every `rpg-k8s-*` namespace that blocks the Loki address for everything except the collector. | Considered, **not done**: it would put the egress of every app pod under policy for the first time, on a path (Agones, hostPort, KCP/UDP) that nobody could test live, and the address in the policy changes whenever `lgtm` is recreated. |
| B. Authenticated push-only proxy | A small reverse proxy in compose in front of Loki that accepts only `POST /loki/api/v1/push` with a bearer token and joins the k3d network instead of `lgtm`. Pods reach only that proxy: push only, nothing else of `lgtm`. | **Recorded follow-up**, not built: it needs a new image and service in `docker-compose.yml`, a new secret on both sides and `cd.yml` changes. |

Why A: **no port is published anywhere.** There is no new host port, the
loopback bind of `lgtm` is unchanged, and a Docker bridge network is not routable
from outside the host. Production runs compose, so this concerns dev and staging
k3d only. The attach widens two things. The callers: from host processes to
**every pod of the cluster**. And the listeners: a pod reaches every port `lgtm`
listens on inside the container, which includes any that are not published to the
host (the table below says which were checked and which were not).

**What the attach exposes, in plain words.** `docker network connect` attaches the
whole `lgtm` container to the cluster's network, not only Loki. Docker has no
per-port filter on a network, so every container on `k3d-<cluster>`, and with it
every pod of that cluster, can open every port that `lgtm` listens on, on the
address `connect-loki.sh` wrote. Before the attach a pod could reach only what
`lgtm` publishes on a non-loopback host address (Grafana, when `GRAFANA_BIND` is
left at its default), never Loki.

| Listener in `lgtm` | Binds all interfaces? | How we know | What a pod can do with it |
|---|---|---|---|
| Loki `:3100` | **Yes** | `monitoring/loki-config.yaml` sets only `http_listen_port` (no `http_listen_address`, whose default is all interfaces), and Alloy already reaches it from another container as `lgtm:3100` | Read and write every log line of the stack, no authentication |
| Grafana `:3000` | **Yes** | published to the host, which Docker serves through the container's bridge address, so it cannot be bound to the container's loopback only | The login page. Anonymous access is off (`GRAFANA_ANONYMOUS`, default `false`); the admin password is `GRAFANA_ADMIN_PASSWORD`, and where that is unset the compose default `localdev` applies |
| Prometheus `:9090` | **Yes** | published, same reasoning | The query API and UI, no authentication: every metric of the stack |
| OTLP gRPC `:4317` and HTTP `:4318` | **Yes** | published, same reasoning | Send traces, metrics and logs into the stack, no authentication (write only) |
| Tempo, Pyroscope (`:4040`), the OTel Collector's internal endpoints, anything else in the image | **Not observed** | the image was not started; nothing in our files pins their bind address | Assume reachable |

"Yes" for the four published listeners is an inference from how Docker publishes a
port (it connects to the container's bridge address, so a listener bound to the
container's `127.0.0.1` could not be published at all), and for Loki also from our
own config. It was not observed on a running container; the first live run below
has to check it (`docker exec <prefix>-lgtm ss -ltn`, or the equivalent).

**Residual risk, stated plainly.**

- **Loki stays unauthenticated, and so do Prometheus and OTLP.** After the attach,
  every pod of that cluster can read and write that environment's logs, read its
  metrics and write telemetry into it, and can try the Grafana login.
- So **a compromised pod of one game could read another game's logs** on that
  cluster, and the gateway's, Nakama's and the databases' logs too. The logs are
  as exposed as the least trusted pod of the cluster. (Not just the logs: its
  metrics are as well.)
- Nothing is published beyond the host, and the loopback bind is unchanged. The
  attach is per cluster: it joins the `lgtm` of one environment to the network of
  one cluster.
- **A recreated `lgtm` loses the attachment** and gets a new address until
  `connect-loki.sh` or `dev-up.sh` runs again. While the Service `loki` has no
  address, or a stale one, Alloy's pushes fail and retry, and its buffer is
  eventually dropped. `cluster.log_collector` WARNs when the address is missing.
- The durable form of the attachment is an external network in
  `docker-compose.yml`, which this change does not own.
- **Option B is the recorded follow-up.** It would change the exposure from
  "everything `lgtm` listens on" to "one push endpoint": the container attached to
  the cluster network would be a small proxy that accepts only
  `POST /loki/api/v1/push` with a bearer token, and `lgtm` would no longer join the
  cluster's network at all. A pod could then push log lines (with the collector's
  token) and could not read logs, query Prometheus, send OTLP or reach Grafana.
  What it costs is listed in the table above. A NetworkPolicy was considered and
  not done (table above).

What `connect-loki.sh` does, so that its power can be judged:

- It runs `docker network connect` and one `docker inspect` whose `--format` reads
  only `.NetworkSettings.Networks` and prints one IPv4 address. There is no plain
  `docker inspect` in the file, so no container Config or Env is read or printed.
  It publishes no port, starts and stops nothing, and refuses names with
  characters outside `[A-Za-z0-9_.-]`.
- It is idempotent. It resolves the network from the kube context (`k3d-rpg-dev`
  gives network `k3d-rpg-dev` and environment `dev`; `k3d-rpg-stg` gives
  `k3d-rpg-stg` and `staging`) and the container as `<name_prefix>-lgtm` from the
  `environments.tsv` row (`rpg-lgtm`, `rpg-stg-lgtm`). `KUBE_CONTEXT`,
  `DEPLOY_ENVIRONMENT`, `LOKI_CONTAINER` and `LOKI_NETWORK` override that, and
  `--dry-run` prints the plan and changes nothing.
- When docker answered and `lgtm` is not listed as running, or has no address after
  the attach, it prints a WARN, **deletes** the EndpointSlice so that no stale
  address is left, and exits 0: logs are not in the client path, so this never
  fails a deploy. When docker **could not be asked** (not installed, or `docker ps`
  printed nothing and exited non-zero) the state of `lgtm` is unknown, not
  "stopped": it prints a WARN, leaves the existing EndpointSlice as it is and exits
  0. A non-empty `docker ps` listing counts as an answer whatever the exit status
  (the WSL shim can print the list and still exit non-zero). It exits 1 only when
  the cluster API refuses the EndpointSlice.
- `dev-up.sh` does not stop on a collector that does not become Ready within
  `LOG_ROLLOUT_TIMEOUT`: it prints a `::warning::` line and a WARN with the tail of
  the collector's log and the commands to look at it. `cluster.log_collector`
  FAILs on a collector that is not Ready and CD runs verify after `dev-up.sh`, so
  the deploy still fails there, after the rest of the stack is up and verified.

#### What the collector's RBAC allows

There is **no ClusterRole and no ClusterRoleBinding**, and **no hostPath volume**
(also no `hostNetwork`, `hostPID`, `hostPort` or privileged container). The
ServiceAccount `rpg-log-collector` of `rpg-k8s-logging` is bound by a namespaced
**Role** `rpg-log-collector` plus a RoleBinding of the same name in **each
collected namespace**: `rpg-k8s-realtime`, `rpg-k8s-data` and `rpg-k8s-logging`
(`k8s/logging/20-rbac.yaml`), and `rpg-k8s-realtime-<game>` for every non-default
game (rendered by `k8s/games/render.py`, never copied by hand). Every Role has
exactly two rules:

| Rule | Why |
|---|---|
| `pods`: `get`, `list`, `watch` | `discovery.kubernetes` lists and watches the pods of each collected namespace, to learn which containers exist and to build the label set. |
| `pods/log`: `get` | `loki.source.kubernetes` tails each container through `GET .../pods/<pod>/log`, which is the container's stdout and stderr as `kubectl logs` shows it. |

What a pod object reveals, and what it does not. The collector can read the pod
**object** (spec and status). That shows **literal environment values**
(`env: value:`). For a value that comes from a Secret it shows only the
`secretKeyRef` **name and key**, never the **value**: the value is not in the pod
object, and there is no `secrets` rule to read the Secret itself. It cannot read a
ConfigMap either. It cannot create, patch or delete a pod, and it has no
`pods/exec` or `pods/attach`.

Not granted, on purpose: secrets, configmaps, nodes, events, namespaces, any
resource outside the core `pods` group, any verb beyond those above, any
cluster-scoped kind. A namespace without such a Role cannot be collected, so
collecting a new namespace is a reviewed change. The DaemonSet runs as non-root
(uid 473, the `alloy` user of the image) with a read-only root filesystem, all
capabilities dropped, no privilege escalation and the `RuntimeDefault` seccomp
profile. Its only writable path is the `emptyDir` for read positions. The API
token of the ServiceAccount is mounted, and no Secret is referenced anywhere in
`k8s/logging/`.

Alloy's HTTP port `12345` (UI and `/-/ready`) listens on `0.0.0.0` so that the
kubelet can probe it on the pod IP. No Service exposes it, but any pod of the
cluster that knows the pod IP can open the Alloy UI (component graph and config);
it serves nothing that writes.

`k3s/logging_contract.py` enforces these rules offline: no ClusterRole, a Role of
exactly the two rules, a hardened DaemonSet, a selector-less Service `loki`, and
the per-game Role and binding. `k3s/validate-manifests.py` runs it as part of its
no-argument run.

#### Labels on k8s

The stream labels are the contract of "Label contract" above, enforced by the same
final `stage.label_keep`: exactly `env`, `service`, `level`, plus `game` and
`server_id` on game server pods.

| Label | On | Source on k8s |
|---|---|---|
| `env` | every stream | `deploy-environment` in ConfigMap `alloy-env`. `dev-up.sh` sets it to `DEPLOY_ENVIRONMENT`, or `dev` for context `k3d-rpg-dev` and `staging` for `k3d-rpg-stg`; any other context must set `DEPLOY_ENVIRONMENT`, or `dev-up.sh` stops before it applies anything. The bare default in the repository file is `local`. |
| `service` | every stream | the **container name**, which is the canonical value (table under "Label contract"), with one relabel: the container `postgres` of the StatefulSet `postgres-game` is `postgres-game`, so the two databases are told apart. Values: `gateway`, `gameserver` (every fleet, every game), `agones-gameserver-sidecar` (the SDK sidecar that Agones adds to every game server pod), `nakama`, `migrate` (init container of Nakama), `postgres` (meta), `postgres-game`, `redis`, `provision` and `psql` (the one-off Jobs), `alloy`. |
| `level` | every stream | the shared pipeline: read from JSON lines only, see "Label contract" above. |
| `game` | game server pods only (Agones label `agones.dev/role=gameserver`, both containers) | the **namespace**: `rpg-k8s-realtime` gives `cuvara` (the default game), `rpg-k8s-realtime-<game>` gives `<game>`. |
| `server_id` | game server pods only | the **pod name**. The fleets set `POD_NAME` from `metadata.name` and the server resolves its id from `POD_NAME` (a fleet has no `GAMESERVER_ID`), so the pod name is the id the Redis registry uses. |

- **The gateway has no `game`.** It shares the default game's namespace
  `rpg-k8s-realtime`, but only pods with the Agones role label get `game`, and a
  stream without `game` is stack-wide. The **data namespace** (`rpg-k8s-data`:
  Nakama, Postgres, Redis) and the collector's own namespace carry neither `game`
  nor `server_id`.
- **`server_id` values turn over.** Dungeon pods come and go, so a new `server_id`
  value appears for each new game server pod and old ones stop receiving lines.
  The number of values is bounded by the number of game server pods that exist
  over the retention window, and no other label is built from a pod name, a UID or
  an IP.
- Pods outside `rpg-k8s-*` are never shipped, whatever `log-namespaces` lists: a
  `keep` rule on the namespace backs the list.
- `service` is the same value on both collectors for the same role (table under
  "Label contract"): a query on `service="gameserver"` covers the compose game
  servers and the k8s ones, and `server_id` tells the instances apart. (Before
  this table the compose value was `gameserver-dotnet`; a saved query on that
  value finds nothing from the next deploy on.)

The collected namespaces are the fixed three plus every game namespace.
`dev-up.sh` builds the list (`log-namespaces` in `alloy-env`) from the games the
gateway serves, with the same mapping that its game TLS repair uses. A game
namespace in the list without the collector's Role is not collected: Alloy's pod
list for it is refused (a `403` in Alloy's own log). `dev-up.sh` warns about that,
carries on, and prints the `render.py` command that applies the game.

#### Log level and format knobs on k8s

| ConfigMap | Key | Env of the container | Default | Values |
|---|---|---|---|---|
| `gateway-config` | `log-level` | `LOG_LEVEL` (gateway) | `info` | `debug`, `info`, `warn`, `error` |
| `gameserver-config` | `log-level` | `GAMESERVER_LOG_LEVEL` | `Information` | `Trace`, `Debug`, `Information`, `Warning`, `Error`, `Critical` |
| `gameserver-config` | `log-format` | `GAMESERVER_LOG_FORMAT` | `json` | `json`, `text` |

All three env entries are `optional: true`, so a cluster whose ConfigMap predates a
key keeps starting. A non-default game's `gameserver-config` is rendered from the
same source and carries the same two keys and defaults, and `render.py` refuses a
source that lost them. The game server logs JSON by default; `log-format: text`
gives plain lines, which ship with `level="unknown"` (see the note under "Label
contract"). The gateway reads `LOG_LEVEL` and logs JSON. A pod reads its ConfigMap at start, so
changing a value needs a restart of the workload (the runbook has the commands).

#### Querying on k8s

The queries are those of "How to query"; only `env` and `service` differ. `env`
is `dev` or `staging` here, and the Loki port is `LOKI_PORT` of that environment
(dev 3100, staging 3120):

```bash
LOKI=http://127.0.0.1:${LOKI_PORT:-3100}
logql() { curl -s -G "$LOKI/loki/api/v1/query_range" --data-urlencode "query=$1" --data-urlencode limit=20; }

logql '{env="dev", service="gateway"}'                          # the gateway pod
logql '{env="dev", service="nakama", level=~"warn|error"}'      # Nakama warnings and errors
logql '{env="dev", game="cuvara"}'                              # every game server pod of the default game
logql '{env="dev", game="ember"}'                               # every game server pod of the game "ember"
logql '{env="dev", service="gameserver", server_id="<pod name>"}'   # one game server; server_id is the pod name
logql '{env="dev", service="agones-gameserver-sidecar"}'        # the Agones SDK sidecar of the game servers
logql '{env="dev", game=""}'                                    # stack-wide streams: gateway, Nakama, data tier, collector
logql '{env="dev", service="alloy"}'                            # the collector's own log
```

List the real `server_id` values with
`curl -s $LOKI/loki/api/v1/label/server_id/values`, or the pod names with
`kubectl --context k3d-rpg-dev get pods -n rpg-k8s-realtime`.

#### Known gap (not fixed here): CD does not run `lgtm` in `DEPLOY_MODE=k8s`

In `DEPLOY_MODE=k8s`, `cd.yml` neither starts nor updates `lgtm` nor the compose
collector. `dev-up.sh` does not stop `lgtm` (it is not in its list of compose dev
containers), so one that is already running stays up, but nothing guarantees that
one runs. On a k8s environment this decides whether logs arrive at all: with no
`lgtm`, `connect-loki.sh` warns and `cluster.log_collector` WARNs. `cd.yml` and
`docker-compose.yml` were outside the files this change could edit, so this is
recorded for a follow-up, together with the external network and option B above.

#### First live run on k8s: what has to be observed

Nothing below has been observed. The first run on a dev cluster (it needs the
owner's go-ahead) has to show, and record, that:

1. `kubectl apply` accepts the manifests, the `rpg-k8s-logging` namespace raises no
   Pod Security warning, and `daemonset/alloy` becomes Ready on the node.
2. Alloy v1.11.3 loads the generated `config.alloy`: its own log shows no config
   error and no `403` for any collected namespace.
3. **A pod reaches a sibling container's address on the k3d network**, here `lgtm`
   at the address `connect-loki.sh` wrote, on port 3100. This is the main
   unverified assumption of option A.
   Also list what `lgtm` listens on (`docker exec <prefix>-lgtm ss -ltn`) and
   check it against the exposure table above: which listeners bind all
   interfaces, and what Tempo, Pyroscope and the OTel Collector add.
4. A gateway line reaches Loki with `env`, `service="gateway"` and `level`.
5. A game server line carries `game="cuvara"` and a `server_id` equal to its pod
   name, which is the id in the Redis registry, and a pod of a rendered
   non-default game carries its own `game`.
6. Nothing from `rpg-k8s-data` or the gateway carries `game`, and no label other
   than the five of the contract appears.
7. `docker network connect` and `docker inspect` behave as the script assumes under
   WSL (the script asserts on state, not on exit status, because the Docker shim
   there can exit non-zero after succeeding).
8. After `lgtm` is recreated, `cluster.log_collector` WARNs, and
   `connect-loki.sh` restores the flow.
9. Changing a log level in a ConfigMap and restarting the workload changes what is
   logged (for the game server only with a build that includes the JSON-logs
   change).
10. `cluster.log_collector` PASSes on a healthy cluster and FAILs with the collector
    deleted. Offline it is shown against fixtures only.

## Alerting

Rules live in `monitoring/alerts.yaml` and are evaluated by the bundled
Prometheus (`rule_files:` in `prometheus.yaml`). Prometheus forwards firing alerts
to Alertmanager (`alerting:` block, target `alertmanager:9093`), which routes them
by the `severity` label. Before this existed, rules were visible only on
Prometheus' Alerts page and in Grafana; nobody was notified.

### Services and ports

All five are in the `monitoring` profile of `docker-compose.yml`, so
`make monitoring-up` starts them. `make monitoring-down` stops and removes them
along with `lgtm`, preserving their data volumes.

| Service | Port | Exposure | Purpose |
|---------|------|----------|---------|
| `alertmanager` | `127.0.0.1:${ALERTMANAGER_PORT:-9093}` (`ALERTMANAGER_BIND`) | Loopback. **No authentication**: the UI and API can silence or inject alerts. Never set `ALERTMANAGER_BIND` to a public address without an authenticated reverse proxy in front | Routing and Discord delivery |
| `redis-exporter` | `9121`, in-network only | Not published | `redis_up`, `redis_memory_used_bytes`, `redis_memory_max_bytes` |
| `postgres-exporter-meta` | `9187`, in-network only | Not published | `pg_up` for the meta DB (`postgres`) |
| `postgres-exporter-game` | `9187`, in-network only | Not published | `pg_up` for the game state DB (`postgres-game`) |
| `node-exporter` | `9100`, in-network only | Not published | `node_filesystem_*` (root filesystem, `mountpoint="/"`) and `node_memory_*` for the host alerts |

Image tags are `ALERTMANAGER_VERSION`, `REDIS_EXPORTER_VERSION`,
`POSTGRES_EXPORTER_VERSION` and `NODE_EXPORTER_VERSION` in `.env.example`.
Every service has `*_CPU_LIMIT` / `*_MEM_LIMIT` keys there; `node-exporter` uses
`NODE_EXPORTER_CPU_LIMIT` (0.25) and `NODE_EXPORTER_MEM_LIMIT` (64M), both
PROVISIONAL (unmeasured) like the other exporters. `tenant-watch` reuses the
`NODE_EXPORTER_*` keys; `tenant-scrape` has its own `TENANT_SCRAPE_CPU_LIMIT` (0.5) and
`TENANT_SCRAPE_MEM_LIMIT` (256M), also PROVISIONAL (unmeasured).

#### Tenant watch

Tenant stacks run no Prometheus ([TENANTS.md, decision](TENANTS.md#decision-how-a-tenant-is-watched)).
The platform stack watches them with one extra service, `tenant-watch`, in its **own**
compose profile `tenant-watch`. It is opt-in per tenant host
(`docker compose --profile monitoring --profile tenant-watch up -d`), and it is not in
`monitoring`, because the CD stack has no tenants and its bundle does not stage `tenant/watch`.

- **What it is.** `monitoring/tenant-watch.sh` run by the pinned `node-exporter` image
  (`network_mode: host`, read-only root filesystem, all capabilities dropped, `no-new-privileges`,
  `NODE_EXPORTER_*` limits). Every 15 s (`TENANT_WATCH_INTERVAL`) it reads
  `${TENANT_WATCH_DIR:-./tenant/watch}/<tenant>.targets` (and the runner tree's `<tenant>.targets` mounted at
  `/watch-platform`, see below) and sends one `wget` to each target on
  `127.0.0.1` with a 5 s timeout. It publishes no port and holds no secret.
- **Two trees.** Tenants the control plane provisions are registered in the runner tree, not the operator tree. The
  host variable `TENANT_PLATFORM_DIR` (operator deploy `.env`, absolute path of the runner tree's `backend/deploy`)
  makes compose mount `<runner-tree>/backend/deploy/tenant/watch` at `/watch-platform` in `tenant-watch` and
  `tenant-scrape`. The probe reads `/watch` then `/watch-platform` (`TENANT_WATCH_IN`, space-separated, a missing
  directory is skipped) and probes each tenant id once: the first directory wins, a differing duplicate logs
  `tenant-watch: duplicate tenant id ... ignored`. `prometheus-tenant.yaml` lists both globs for its `file_sd`.
  Unset, `/watch-platform` is the operator `tenant/watch` again and nothing changes. Setting it and recreating the
  profile (`docker compose --profile monitoring --profile tenant-watch up -d`) is a human-gated operator step.
- **What Prometheus sees.** The probe writes `tenant_watch.prom` into the `tenant-watch-textfile`
  volume, which `node-exporter` reads through `--collector.textfile.directory=/textfile`. The
  existing `node` scrape (job `node`) carries it, so Prometheus needs no new job and no tenant
  config. Series: `rpg_tenant_probe_up{tenant,service}` (1 answered, 0 did not),
  `rpg_tenant_watch_targets` and `rpg_tenant_watch_last_run_timestamp_seconds`.
- **Rules** (group `tenant-watch` in `monitoring/alerts.yaml`): `TenantGameServerDown` and
  `TenantGatewayDown`, critical, `for: 1m`; `TenantWatchStale`, warning, `for: 1m` when the last run is
  older than 120 s. The two tenant rules carry the `tenant` label from the series and name it in the
  summary. The Alertmanager `group_by` gains `tenant`, so two tenants down at once produce two
  notifications and not one merged message. Routing is unchanged: critical and warning go to Discord.
- **Check it.** `node-exporter` is in-network only, so query Prometheus instead of `curl`:
  `rpg_tenant_probe_up` in http://localhost:9090/graph (one series per tenant and service, 1 when
  healthy), and `rpg_tenant_watch_targets` for the number of targets read. A tenant that is stopped
  or deprovisioned has no series, so its alert resolves. `tenant.sh status <id>` prints
  `Watch: on` or `Watch: off` for the target file.
- **Readiness check.** `TenantWatchStale` cannot fire for a probe that never started, so the host
  checks it directly. `./tenant/tenant.sh check [--json]` is read-only and needs no `--apply`. It counts
  the tenants registered on this host and asks Docker whether the `${COMPOSE_NAME_PREFIX:-rpg}-tenant-watch`
  container is running:
  - 0 registered tenants: `Host: READY (no registered tenants; tenant watch not required)`, exit 0.
  - 1 or more tenants and the watch running: `Host: READY (tenant watch running, N registered tenant(s))`, exit 0.
  - 1 or more tenants and the watch not running, or Docker unavailable: `Host: NOT READY: tenant watch is not
    running on a host with N registered tenant(s). Start it: docker compose --profile monitoring --profile
    tenant-watch up -d (PILOT-ONBOARDING.md step 3.8)` on stderr, exit 1.

  With `TENANT_PLATFORM_DIR` set, `check` also counts the runner registry and requires the running watch to mount
  its `tenant/watch` at `/watch-platform`; otherwise `Host: NOT READY: tenant watch is running but does not mount
  ...` (exit 1, recreate the profile). An unreadable runner registry is NOT READY, not zero tenants.

  `--json` prints `{"ready", "registered_tenants", "tenant_watch_running", "reason", "platform_tenants"}`. After a successful
  `provision --apply` and `start --apply`, `tenant.sh` runs the same check and prints a loud `WARNING`
  block on stderr when the host is not ready. The warning does not change the exit status of the verb,
  because the mutating action already succeeded. A host is not ready for a customer until `check` exits 0
  ([PILOT-ONBOARDING.md](PILOT-ONBOARDING.md) step 3.8).
- **Limits.** Gateway liveness is its metrics listener, not the client TCP listener. The probe watches
  the tenants of the host it runs on, so every tenant host needs its own platform `monitoring` and
  `tenant-watch` profiles and its own Alertmanager (see
  [Host-down coverage](#host-down-coverage-split)). A host whose `monitoring` profile is down watches
  nothing. `TenantWatchStale` covers a probe that stopped, not one that never started; `tenant.sh check`
  covers the one that never started, but only when someone runs it or a provision or start verb runs it.
  Nothing pages for a host that nobody checks.

#### Host-down probe

**Status: written and tested offline; not deployed or drilled live.** The repository secrets are not set
and the workflow has not run against the test VM. The live set-up and drill belong to a later task
(`alert-vm`). Do not read this section as a working page until that drill record exists.

Alertmanager runs on the host it watches, so a host that is down also takes Alertmanager down: no rule
fires and nothing is sent. `host-down-probe.yml` runs outside the host, on GitHub-hosted runners, and
posts straight to the on-call Discord webhook without going through Alertmanager.

- **What it covers.** One host: the one that runs the hosting-platform control plane (the cloud test VM).
  It opens a TCP connection (or completes a TLS handshake, `HOST_PROBE_MODE=tls`, without verifying the
  certificate name) to the public gateway port of that host. A port that is already public is the only
  thing it touches. It proves the host and the gateway port accept connections from the internet. It does
  not prove logins, joins, game servers, UDP gameplay or any tenant.
- **Schedule and latency.** The cron is `7,22,37,52 * * * *`, every 15 minutes. GitHub may delay or drop
  scheduled runs under load, so detection latency is 15 minutes at best and can be much longer. It is
  best effort, not an SLA. GitHub also disables scheduled workflows after 60 days without repository
  activity. After a down attempt the script retries (`HOST_PROBE_ATTEMPTS`, default 3, `HOST_PROBE_RETRY_DELAY`,
  default 20 s) before it declares the host down, so one lost connection does not page.
- **Secrets, by name only.** Repository secrets (not Environment secrets) `HOST_PROBE_TARGET`
  (`<host>:<port>` of the gateway TCP endpoint) and `HOST_PROBE_WEBHOOK_URL` (a Discord webhook for the
  same on-call channel Alertmanager uses; the value of `ALERTMANAGER_DISCORD_WEBHOOK_URL` may be reused).
  Optional repository variable `HOST_PROBE_MODE` (`tcp`, the default, or `tls`). The target is never a
  variable or a literal in the repository, because the repository and its logs are public. Both secrets
  reach the script only through the step's `env:`. The script masks them with `::add-mask::` first,
  prints no target, host, port or webhook, and redacts every error text. Setup commands:
  [ONCALL.md](ONCALL.md#host-down-probe-setup).
- **State and deduplication.** The script keeps `host-probe-state.json` (`rpg-host-probe-state/1`:
  `state`, `since`, `last_check`, `last_notified`; no secret) in the Actions cache, restored at the start
  of a run and saved at the end. One outage sends exactly one `[host-down]` message and, when the host
  answers again, one `[host-recovered]` message with the outage duration. A down host that stays down
  sends nothing more, and neither does an up host that stays up. A missing or corrupt state counts as
  unknown. If the message cannot be delivered (non-2xx or a network error) the run fails with a redacted
  `::error::` and the state does not advance, so the next run tries the message again. Cache eviction (GitHub
  removes caches not used for 7 days) resets the state to unknown: a host that is down at that moment sends
  one more `[host-down]`.
- **Drill.** `workflow_dispatch` with `drill=true` runs the probe for the report and posts one message that
  starts with `[DRILL]` through the real webhook, without needing the host to be down. A drill never changes
  the saved state and never suppresses a real message. Dispatching it is a human gate (`workflow-dispatch`):
  `gh workflow run host-down-probe.yml -f drill=true`.
- **Message.** It names a label (`HOST_PROBE_LABEL`, default `control-plane host (cloud test VM)`), the UTC
  time, the attempts and the run URL. It never contains the target.
- **Limits.** A GitHub outage, a revoked or rotated webhook, a changed gateway port or an unreachable runner
  region all look like silence or a false down. A delivery failure is visible only in the run, which nobody
  reads unless they look at Actions. The probe tells that the port answers, not that the service is healthy.

#### Host-down coverage split

Decision (gap 3 of the [alert webhook coverage drill](drills/2026-12-15-alert-webhook-coverage.md)):

| Host | Host down is detected by | Delivered through |
|------|--------------------------|-------------------|
| The host that runs the hosting-platform control plane (the cloud test VM) | The external [host-down probe](#host-down-probe) on GitHub-hosted runners | Straight to the Discord webhook (`HOST_PROBE_WEBHOOK_URL`) |
| Each additional tenant host | The control plane's SSH prober (hosting-platform `docs/operations/host-down-alerts.md` and `adding-a-host.md`), with `ONCALL_WEBHOOK_URL` set to the Alertmanager on the test VM (loopback, because the control plane runs there) | The test VM's Alertmanager, then Discord |

Each additional tenant host also runs the platform `monitoring` and `tenant-watch` profiles
(`docker compose --profile monitoring --profile tenant-watch up -d`) with its **own** Alertmanager, whose
webhook is the same Discord webhook secret (`ALERTMANAGER_DISCORD_WEBHOOK_URL`). That Alertmanager pages
the tenant alerts of its host. It cannot page its own host going down.

Limit: if the test VM is down, the SSH prober is down with it, so the additional hosts have no host-down page
until the VM is back. The external GitHub probe is what pages then, for the VM only. Two hosts down together
produce one page, the VM's. This split is a decision in writing; no additional tenant host exists or has been
drilled yet.

#### node-exporter

`node-exporter` runs on the compose bridge network with its own PID namespace,
not `network_mode: host` or `pid: host`: the host alerts need only `/proc`,
`/sys` and the root filesystem, which it reads through three **read-only** bind
mounts (`/proc` to `/host/proc`, `/sys` to `/host/sys`, `/` to `/rootfs` with
`rslave`) selected by `--path.procfs`, `--path.sysfs` and `--path.rootfs`. With
`--path.rootfs` the host's root filesystem is reported as `mountpoint="/"`, which
is what the disk rules select on. A `--collector.filesystem.mount-points-exclude`
pattern drops `/dev`, `/proc`, `/sys`, `/run` and the container-runtime storage
mounts, and the rules additionally exclude `tmpfs|overlay|squashfs|ramfs`.
Limitation: network-interface collectors describe the container's namespace, not
the host's; no rule reads them. The "Node Exporter Full" dashboard (ID 1860)
works for filesystem and memory panels, and its network panels are not the
host's.

Prometheus scrapes it as job `node` (`node-exporter:9100`, `service="host"`). To
check it: `docker compose --profile monitoring ps node-exporter`, and
http://localhost:9090/targets should list `node` as UP.

### Routing and the Discord webhook

| `severity` | Receiver | Result |
|------------|----------|--------|
| `info` | `null` | Visible in Alertmanager and on Prometheus' Alerts page; nothing is sent |
| `warning`, `critical` | `discord` | Sent to the Discord channel, with resolved notices (`send_resolved: true`) |

Alerts are grouped by `alertname, job, game, map_id`, first notification after
30s, a changed group after 5m, a repeat every 4h while still firing.

Who is paged, escalation, the alert sources (rules, failed backup, failed operation,
host down, written but not yet deployed live; certificate expiry still unwired) and the limits are in
[ONCALL.md](ONCALL.md). Scripts and systemd jobs raise an alert through
`monitoring/notify.sh`, which posts to this Alertmanager and never needs the webhook;
systemd units opt in with `OnFailure=rpg-notify-failure@%n.service`.

The webhook URL is a secret. CD writes it from the GitHub **Environment** secret
`ALERTMANAGER_DISCORD_WEBHOOK_URL` into the `deploy/.env` it regenerates on every
deploy (mode 600, never echoed). It is a separate secret from the repo-level
`DISCORD_WEBHOOK_URL`, which the CD-red `alert` job uses for pipeline failures:
one is a per-environment alert channel, the other a repo-wide CI channel, and
they need not be the same channel. Compose passes the value to the
`alertmanager` container, whose entrypoint writes it to a tmpfs file
(`/run/alertmanager-secrets/discord-webhook-url`, mode 0600) that `alertmanager.yml`
reads through `webhook_url_file`. Alertmanager does not expand environment
variables in its config, which is why the file indirection exists.

An empty secret does not block the deploy. CD logs a `::warning::` in the deploy
log and continues; Alertmanager then starts with an empty webhook, alerts show in
the UI, and each Discord delivery fails and is logged
(`docker compose --profile monitoring logs alertmanager`).

A value edited by hand in `deploy/.env` on the host is **overwritten by the next
deploy**: change the Environment secret, not the file. For a local stack that CD
does not manage, set the value in `backend/deploy/.env` (never in git;
`.env.example` ships it empty).

When the monitoring directory hash changes, CD restarts both `lgtm` and
`alertmanager` to load the updated bind-mounted configuration.

### Rules

All durations are the rule's `for:`. First check is where to look before anything
else; each rule's `description` annotation has the longer list.

| Alert | Severity | Expression (summary) | For | What it means | First check |
|-------|----------|----------------------|-----|---------------|-------------|
| `NakamaRewardsNotLanding` | warning | per `(game, map_id)`: failed reward outcomes (`partial\|not_granted\|unknown`) over all outcomes of `gameserver_nakama_reward_outcomes_total`, 5m rates, > 0.5 | 10m | Players kill things and are not paid while the game looks healthy (ADR-24 §8.1) | `NAKAMA_URL` scheme on the game server matches what Nakama serves; `NAKAMA_TLS_PIN`; Nakama `:7350` answers |
| `NakamaRewardPathSilent` | info | `gameserver_players_online` > 0 and no `reward_kills` answers in 15m, including a server that never made a reward call (the outcome series does not exist until the first answer; fixed 2026-12-15) | 30m | Either nothing is dying or the reward path is not reached (`Nakama: disabled` at boot). Not an incident on its own, so it never reaches Discord | Read together with `NakamaRewardsNotLanding`; check the game server boot log for `Nakama: disabled` |
| `GatewayTargetDown` | critical | `max(up{service="gateway"}) == 0` | 2m | No gateway scrape target is up. The `gateway` (host) and `gateway-container` jobs share `service="gateway"`, so one live target keeps it quiet | Is the gateway running; does `:9102` answer from the Prometheus container; see "Behaviour per deploy mode" |
| `GameServerTargetDown` | critical | `max(up{service="gameserver"}) == 0` | 2m | No game server scrape target is up (host, map01 container and discovered map02 targets). Does not prove the KCP/UDP listener is down | Is the game server running; does `:9101` answer; see "Behaviour per deploy mode" |
| `GameServerMapTargetDown` | warning | `up == 0` for `gameserver-container` and `gameserver-map02` | 2m | A container target is unreachable while other maps may remain healthy; a map02 target removed from DNS disappears rather than paging | Check the named instance, process and `gameserver-data` network |
| `GameServerTickOverrun` | warning | per `(game, map_id)`: `rate(gameserver_tick_overruns_total[5m]) / rate(gameserver_tick_duration_seconds_count[5m]) > 0.05` | 10m | More than 5% of base ticks missed their budget: sustained, not a single GC pause | CPU saturation and throttling, GC pauses, simulation-group durations; `SIM_CRITICAL_HZ` against the CPU budget |
| `PostgresDown` | critical | `pg_up == 0 or up == 0` for `job=~"postgres-meta\|postgres-game"` | 2m | The exporter cannot reach that Postgres, or Prometheus cannot scrape the exporter. Meta and game are separate series | `docker compose ps`, then the database and exporter logs and credentials |
| `RedisDown` | critical | `redis_up{job="redis"} == 0 or up{job="redis"} == 0` | 2m | Redis, or its exporter, is unreachable. Sessions, registry and event streams depend on it (ADR-4) | `docker compose ps redis redis-exporter`, Redis auth and logs |
| `GatewayRedisUnreachable` | critical | `gateway_redis_up == 0` | 2m | The gateway's own Redis readiness probe fails, even if the exporter still reaches Redis. Login and map assignment break | Gateway `REDIS_ADDR` and credentials, network path from the gateway, then Redis logs |
| `HostRootFilesystemUsageHigh` | warning | root filesystem used `1 - node_filesystem_avail_bytes / node_filesystem_size_bytes` > 0.8 (80%), `job="node"`, `mountpoint="/"`, tmpfs/overlay/squashfs/ramfs excluded | 10m | Host root disk is filling. Postgres, Redis AOF/RDB and Loki all write there | `docker system df`, Postgres and Loki volumes, logs; prune or extend the disk |
| `HostRootFilesystemUsageCritical` | critical | same expression, > 0.9 (90%) | 5m | Writers are about to fail with ENOSPC. Both host disk rules fire above 90%; the warning is the early notice | Free space now: images, volumes, logs, backup and dump directories |
| `HostMemoryAvailableLow` | warning | `node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.1` (10%), `job="node"` | 10m | Real memory pressure (MemAvailable already counts reclaimable cache); the OOM killer is next. Warning rather than critical because the container limits are still unmeasured | `docker stats`, compare with each `*_MEM_LIMIT`, look for `OOMKilled` |
| `HostMetricsDown` | warning | `up{job="node"} == 0` | 2m | Prometheus cannot scrape `node-exporter`, so the three host rules above cannot fire | `docker compose ps node-exporter`, its logs |
| `RedisMemoryNearMax` | warning | `redis_memory_used_bytes / redis_memory_max_bytes > 0.8`, only when `redis_memory_max_bytes > 0` | 5m | Redis is near the 128mb `maxmemory` set in compose. With `noeviction` (ADR-4) it refuses writes at the limit | Memory growth, stream lengths, session TTLs, registry cleanup. Do not switch to an evicting policy |
| `TenantGameServerDown` | critical | `rpg_tenant_probe_up{service="gameserver"} == 0`, one series per `tenant` | 1m | The tenant's game server `/status` did not answer the host probe. See [Tenant watch](#tenant-watch) | `tenant.sh status <tenant>`, then `curl` the tenant's loopback game server metrics port |
| `TenantGatewayDown` | critical | `rpg_tenant_probe_up{service="gateway"} == 0`, one series per `tenant` | 1m | The tenant's gateway metrics listener did not answer the host probe. It does not prove the client TCP listener is up | `tenant.sh status <tenant>`, then `curl` the tenant's loopback gateway metrics port |
| `TenantWatchStale` | warning | `time() - rpg_tenant_watch_last_run_timestamp_seconds > 120` | 1m | The probe has not written its textfile for two minutes, so the two tenant rules above are blind. Not a tenant incident | `docker compose logs --tail=100 tenant-watch`; is the container running |

**Host disk alert: what to do first.** On the cloud test VM, run the daily cleanup by hand
before pruning anything yourself: `sudo rpg-disk-hygiene` for a dry run, then
`sudo systemctl start rpg-disk-hygiene.service` and
`journalctl -u rpg-disk-hygiene.service -n 5 -o cat` for the summary line. It skips while a
deploy hold is held and never touches volumes or images that a container uses. How it works,
its config and the install step: [RUNBOOK-CLOUD-VM.md](RUNBOOK-CLOUD-VM.md), "Disk hygiene
(timer)". The warning at 80% leaves room for this; the critical rule at 90% means the timer
did not keep up.

**Host disk and memory** rules read `node-exporter` (job `node`). The disk rules
watch the root filesystem only (`mountpoint="/"`); a separate data volume mounted
elsewhere has no rule yet. Memory is the host total, not per container: for one
container use `docker stats` and its `*_MEM_LIMIT`.

Follow-up: a gateway auth latency rule on `gateway_auth_duration_seconds` /
`gateway_session_setup_duration_seconds` (histograms added by task g5, not yet merged) is not
part of this change.

### Behaviour per deploy mode

The rules do not know the deploy mode. They read whatever this compose stack
scrapes, so on a host whose realtime tier is not scraped they fire permanently.
Read from `prometheus.yaml`, `docker-compose.yml`, `cd.yml` and `CICD.md`
§3b; not observed on a live host.

| `DEPLOY_MODE` | What is scraped | Target-down rules |
|---------------|-----------------|-------------------|
| `host` | Host processes through `host.docker.internal:9102` / `:9101` (`gateway`, `gameserver`). The `*-container` jobs read DOWN, harmless | `GatewayTargetDown` and `GameServerTargetDown` are correct: they fire when the process is stopped. `GameServerMapTargetDown` fires permanently for the static `gameserver-container` target, which is down by design in this mode (no CD environment runs `host` with monitoring today) |
| `containers` | Service-name jobs reach `gateway:9102`, `gameserver-dotnet:9101` and optional map02; host jobs can be down with loopback-only publications | `max(up)` stays 1 while any target for that service is up; `GameServerMapTargetDown` also warns for each failed container scrape |
| `k8s` | CD skips the compose steps, so it starts no `lgtm`, `alertmanager` or exporter (`node-exporter` included, so there are no host disk or memory alerts either). A compose stack started by hand cannot reach the pods' metrics ports: k3d publishes only the 7000–7100 range (`k8s/dev-up.sh`), and the compose data tier is not running | On such a hand-started stack `GatewayTargetDown` and `GameServerTargetDown` fire permanently, and so do `RedisDown` and `PostgresDown`. `GatewayRedisUnreachable` has no series and stays silent |

On a CD-deployed `k8s` environment nothing is evaluated or delivered today, so
there is no false page, and also no alerting at all. **Open limitation:** the k8s
tier has no scrape path into this Prometheus and no alerting of its own. Fixing it
needs either a scrape route into the cluster (and rules gated per mode) or
`kube-prometheus-stack` (see "Graduation paths"). Do not read a quiet Discord
channel on a `k8s` environment as health.

In a partial dev stack (`make monitoring-up` with nothing else running) the same
rules also fire after 2 minutes. That is expected.

### How to test-fire each rule

Every step below **needs a running stack and is a human step**; none run in CI or
offline. Start with `make monitoring-up` plus whatever the row needs, run from
`backend/deploy`. Container names assume `COMPOSE_NAME_PREFIX=rpg`. Watch the
result at http://localhost:9090/alerts (`PROMETHEUS_PORT`) and
http://127.0.0.1:9093 (`ALERTMANAGER_PORT`). Rules with `for: 2m` need about 2
minutes plus one evaluation (15s); Discord lags by the 30s `group_wait`.

**Test Discord delivery first, without breaking anything.** A synthetic alert
exercises routing and the webhook and touches no rule. Either:

```bash
# amtool ships in the alertmanager image
docker compose --profile monitoring exec alertmanager amtool \
  --alertmanager.url=http://localhost:9093 alert add \
  alertname=SyntheticTest severity=warning \
  --annotation=summary="synthetic test alert" --end="$(date -u -d '+5 minutes' +%Y-%m-%dT%H:%M:%SZ)"

# or the HTTP API (the loopback port is published)
curl -fsS -X POST http://127.0.0.1:9093/api/v2/alerts \
  -H 'Content-Type: application/json' \
  -d '[{"labels":{"alertname":"SyntheticTest","severity":"warning"},"annotations":{"summary":"synthetic test alert"}}]'
```

With `severity=info` nothing must reach Discord (routing check). A synthetic alert
resolves by itself at its end time (the `amtool` form sets 5 minutes; for the
`curl` form add `"endsAt"`, an RFC 3339 time, or Alertmanager resolves it after its
own default timeout of 5 minutes).

| Alert | How to fire it | Restore |
|-------|----------------|---------|
| `GatewayTargetDown` | Host mode: stop the `go run ./cmd/gateway/` process. Containers mode: `docker compose --profile realtime stop gateway` | Start it again |
| `GameServerTargetDown` | Host mode: stop the `dotnet run` process. Containers mode: `docker compose --profile realtime stop gameserver-dotnet` | Start it again |
| `GameServerTickOverrun` | Needs real players or attacking bots; a CPU limit alone on an idle server gives no overruns (`--cpus 0.02` gave 0 in 60 s in the [2026-12-14 drill](drills/2026-12-14-alerting.md), because an overrun is counted only when one `TickOnce` runs past the budget, `TickLoop.cs`). Trigger that worked on the cloud test VM ([2026-12-15 drill](drills/2026-12-15-alert-drill-load.md)): 50 attacking bots from `backend/loadtest` (`-join direct -sealed -encoding proto -attack nearest -players 50 -tick-rate 15`, run on the same 2-vCPU host) against `map_01`, then `docker update --cpus 0.25 rpg-gameserver`. Overruns were 16-17% of base ticks (7-8% already at `--cpus 1` and `0.5` with the generator sharing the host, too close to 5% to rely on), the rule went `pending` 3m35s after the bots started (the 5 m rate window had to fill with overruns) and `firing` 10 m later. Read the ratio before waiting: two `:9101/metrics` reads 30 s apart, `delta(gameserver_tick_overruns_total) / delta(gameserver_tick_duration_seconds_count)`; aim above 0.10. `docker update` cannot move a container created with `--cpus` to a long CFS period (`Conflicting options: CPU Period cannot be updated as NanoCPUs has already been set`). `GAMESERVER_BOTS` (server-side bots) was not tried | Stop the bots, `docker update --cpus 1 rpg-gameserver` (the value compose sets) |
| `PostgresDown` | `docker compose stop postgres-game` fires the `postgres-game` series; `docker compose stop postgres` fires `postgres-meta` (this also stops Nakama's DB) | `docker compose up -d postgres-game postgres` |
| `RedisDown` | `docker compose stop redis` | `docker compose up -d redis` |
| `GatewayRedisUnreachable` | Needs the gateway running. Stop Redis as in `RedisDown`; the gateway probe flips `gateway_redis_up` to 0 and this alert fires with `RedisDown`. Seeing it alone needs a gateway pointed at a wrong `REDIS_ADDR` | Restore Redis and the gateway's address |
| `RedisMemoryNearMax` | Lower the ceiling instead of filling 100mb: read `used_memory` with `docker compose exec redis sh -c 'redis-cli ${REDIS_PASSWORD:+-a "$REDIS_PASSWORD"} --no-auth-warning INFO memory'`, then run the same command with `CONFIG SET maxmemory <used_memory * 1.1>` (bytes). Ratio is about 0.9 for 5m. Redis refuses writes above that ceiling, so use a dev stack only | The same command with `CONFIG SET maxmemory 128mb` |
| `HostRootFilesystemUsageHigh` / `HostRootFilesystemUsageCritical` | Do not fill a real disk. Test the expression instead: open http://localhost:9090/graph and run `1 - node_filesystem_avail_bytes{job="node",mountpoint="/"} / node_filesystem_size_bytes{job="node",mountpoint="/"}`; it must return one series close to `df /` on the host. To see the alert fire, temporarily lower the threshold (`> 0.8` to `> 0.01`) and the `for:` in `monitoring/alerts.yaml`, then `docker compose --profile monitoring restart lgtm`. Or use the amtool route with `alertname=HostRootFilesystemUsageHigh severity=warning` to test only the Discord side | Revert the edit to `alerts.yaml` and restart `lgtm` |
| `HostMemoryAvailableLow` | Same approach: run `node_memory_MemAvailable_bytes{job="node"} / node_memory_MemTotal_bytes{job="node"}` in the Prometheus UI and compare with `free -m` on the host, then lower the threshold from `< 0.1` to `< 0.99` temporarily. Do not exhaust real memory on a shared host | Revert the edit and restart `lgtm` |
| `HostMetricsDown` | `docker compose --profile monitoring stop node-exporter`; fires after about 2 minutes | `docker compose --profile monitoring up -d node-exporter` |
| `TenantGameServerDown` / `TenantGatewayDown` | Start a throwaway tenant (`tenant.sh start <id> --apply`) with `--profile tenant-watch` up, see `rpg_tenant_probe_up{tenant="<id>"}` at 1, then stop that tenant's `gameserver-dotnet` (or `gateway`) container. Fires after about 1 minute plus one evaluation. Never stop a real tenant | Start the container again; the alert resolves after the next probe |
| `TenantWatchStale` | `docker compose --profile tenant-watch stop tenant-watch`; fires after about 3 minutes | `docker compose --profile tenant-watch up -d tenant-watch` |
| `NakamaRewardsNotLanding` | Needs bots killing enemies **as Nakama users**: `loadtest -join direct -sealed -encoding proto -auth nakama -nakama-url https://localhost:7350 -attack nearest -players 10` (with a self-signed Nakama certificate, run it with `SSL_CERT_FILE=<TLS_DIR>/tls.crt`; the certificate names `localhost`). Presigned bots (`-auth presigned`) are paid `not_granted` even on a healthy path, because Nakama does not know their user ids, so they fire this rule without any fault. **A wrong-scheme `NAKAMA_URL` no longer reaches play**: the server reads the catalog from Nakama at boot, gets `HTTP 400` and exits (`catalog_get returned HTTP 400`), so the container restart-loops instead of playing unpaid. Break the hop **after** start instead, which is the real ADR-24 §8.1 case (the pod predates the Nakama change): `sudo nsenter -t $(docker inspect -f '{{.State.Pid}}' rpg-gameserver-map02) -n iptables -I OUTPUT -p tcp --dport 7350 -j REJECT --reject-with tcp-reset` (only that container's network namespace). Reward answers become `unknown`, the catalog poll only logs a warning, play continues. `pending` at the first evaluation, `firing` 10 m later | Recreate the container (`up -d --no-deps --force-recreate gameserver-dotnet-map02`), which also drops the rule |
| `NakamaRewardPathSilent` | Players online with no reward answers, for 30m: a game server with `NAKAMA_URL` **empty** and one connected bot. Setting it empty needs a compose override file (`environment: {NAKAMA_URL: "", NAKAMA_TLS_PIN: ""}` for that service), because compose fills an unset `NAKAMA_URL` with `http://nakama:7350`. The boot log must say `Nakama: disabled (NAKAMA_URL unset)`. If the server was paid in the last 15 m, the alert goes `pending` only once that old series leaves the 15 m window. Info only: it shows in the UIs and Alertmanager under receiver `null`, never in Discord | Recreate the container without the override file |

**Recorded drill.** Every rule was fired or covered once on the cloud test VM manual
stack on 2026-12-14: [drills/2026-12-14-alerting.md](drills/2026-12-14-alerting.md). It holds the
per-rule trigger, fire, Discord and resolve times and the two limits found:
`GatewayRedisUnreachable` paged falsely on compose (fixed by the periodic probe in #578), and the reward-path rules and the 5%
tick-overrun threshold need a drill under load (#579). Two mechanics the drill found:

- A temporary threshold override for a drill can go into the running Prometheus without a
  restart. Append a rule group to the bind-mounted `alerts.yaml` **in place**
  (`cat >>`, so the inode stays the same) and send `SIGHUP` to the Prometheus process in
  `lgtm` (`POST /-/reload` returns 403, the lifecycle API is off). Restore by writing the
  saved original back with `cat original > alerts.yaml` and sending `SIGHUP` again.
- When a reload removes a firing rule, Prometheus sends no resolve for it. Alertmanager
  resolves it at its `endsAt` timeout, about 4 minutes later, and Discord gets the resolved
  notice on the next group tick.

**Drill under load, 2026-12-15** ([drills/2026-12-15-alert-drill-load.md](drills/2026-12-15-alert-drill-load.md)):
`NakamaRewardsNotLanding` and `GameServerTickOverrun` fired at their production thresholds
with attacking bots and reached Discord; `NakamaRewardPathSilent` could not fire as written
when `NAKAMA_URL` is unset and was rewritten (regression test `monitoring/alerts_test.yaml`,
run with `promtool test rules`, command in its header). Two more mechanics:

- **Check that `lgtm` sees the checkout's files before an in-place edit.** `git pull`
  replaces `alerts.yaml` and `prometheus.yaml` with new files, and the running `lgtm`
  container keeps the old ones through its bind mounts. `stack.sh up` (and the `deploy-meta`
  CD job that calls it) starts only the `realtime` profile, so it never recreates `lgtm`.
  On 2026-12-15 the manual stack's Prometheus had run a day-old config (13 rules, no
  `gameserver-map02` job). Compare
  `docker exec rpg-lgtm sha256sum /otel-lgtm/alerts.yaml` with `sha256sum monitoring/alerts.yaml`;
  if they differ, recreate `lgtm` from the checkout first
  (`docker compose ... --profile monitoring up -d --no-deps --force-recreate lgtm`, TSDB is
  on the `lgtm-data` volume), and only then edit in place.
- **`kill` is not a binary in the `lgtm` image.** Send the reload through its shell:
  `docker exec rpg-lgtm sh -c 'kill -HUP <pid>'`, with the pid of `./prometheus/prometheus`
  read from `/proc/*/cmdline` inside the container.

To see that a rule is loaded and healthy without firing it, open
http://localhost:9090/rules, or run
`curl -s http://localhost:9090/api/v1/rules | head`.

### Offline validation

No running stack needed, only Docker. Run from `backend/deploy`:

```bash
# Rule syntax and expressions (promtool ships in the prom/prometheus image)
docker run --rm -v "$PWD/monitoring:/m:ro" --entrypoint promtool \
  prom/prometheus check rules /m/alerts.yaml

# Rule unit tests (reward-path and tick-overrun rules, monitoring/alerts_test.yaml)
docker run --rm -v "$PWD/monitoring:/m:ro" -w /m --entrypoint promtool \
  prom/prometheus test rules alerts_test.yaml

# Alertmanager config (amtool ships in the alertmanager image). On v0.35.1,
# check-config succeeds without the webhook file that the service creates at startup.
docker run --rm -v ./monitoring:/m:ro --entrypoint amtool \
  quay.io/prometheus/alertmanager:v0.35.1 check-config /m/alertmanager.yml

# Compose still resolves (includes node-exporter)
docker compose --env-file .env.example --profile monitoring config -q
```

Do not run `promtool check config` on `prometheus.yaml`: it resolves
`rule_files:` at `/otel-lgtm/alerts.yaml`, a path that exists only inside the
`lgtm` container. Check the rules file directly as above.

## Deploying to a VPS

The monitoring stack is **not** a localhost-only convenience — `cd.yml` deploys
it to every environment, exactly like the meta stack. There is nothing to run by
hand on the box.

### How it ships

1. **bundle** stages `backend/deploy/monitoring/` (and `db/`) into the artifact
   alongside `docker-compose.yml`. Every bind-mount source travels with the
   compose file; a missing one would make Docker create an empty *directory*
   where a config file was expected, and Grafana/Prometheus would start with
   defaults instead of failing loudly.
2. **deploy** installs them into `$RPG_DEPLOY_DIR/deploy/` (replacing the
   previous copies wholesale, so a file deleted in git disappears on the host).
3. The env-file step writes the `GRAFANA_*` / `PROMETHEUS_*` / `OTLP_*` /
   `LOKI_PORT` values (and `ALLOY_VERSION` when set) into
   `$RPG_DEPLOY_DIR/deploy/.env` (mode 0600). It also writes
   `ALERTMANAGER_DISCORD_WEBHOOK_URL` from the Environment secret of the same
   name, without echoing it; an empty secret logs a `::warning::` and the deploy
   continues (see "Routing and the Discord webhook").
4. The data-tier step and the compose step bring the stack up through
   `backend/deploy/compose-stack.sh`, in **two commands**: every service of the
   active profiles except the log collector as one fatal `up -d` (`lgtm`, the data
   tier and, in `containers` mode, the game stack: a failure fails the step as it
   always did), then `up -d alloy docker-socket-proxy`. The collector is **best
   effort**: if its images cannot be pulled (registry outage, a tag that does not
   exist) or it cannot start, the step prints `::warning title=Log collector not
   started::` with the command to retry, adds a line to the job summary and
   carries on, so the game stack is deployed and its checks run; logs are simply
   not shipped until the retry works. With `MONITORING_ENABLED=false` the collector
   is not attempted.

What a deploy does with the collector, per `DEPLOY_MODE`:

| Mode | Collector | Image pull or start fails |
|---|---|---|
| `host` | `alloy` and `docker-socket-proxy` come up with the `monitoring` profile; the gateway and game server are host processes, so their logs are not collected | warning and job summary line, deploy continues |
| `containers` | same, and the gateway and game server containers are collected | warning and job summary line, deploy continues |
| `k8s` | the compose steps are skipped, so the compose collector is neither started nor updated; the cluster collector is applied by `dev-up.sh` | `dev-up.sh` warns (`::warning::`) and carries on, then `verify`'s `cluster.log_collector` FAILs on a collector that is not Ready, after the game stack is up and verified (unchanged: this branch did not soften it) |

`lgtm` is not best effort in any mode: it was fatal before log shipping and
still is. Not run live: a failing pull was shown only against a stub `docker`
(`tests/test_cd_deploy.py`), never against a registry.

Getting monitoring on **staging or production is therefore just setting the
environment secret** — no new workflow, no manual `make monitoring-up`.

### The manual compose stack on the cloud test VM

The "nothing to run by hand" statement above is for CD environments. The
single-host manual stack of `RUNBOOK-CLOUD-VM.md` is not CD-managed: `stack.sh up`
names only the `realtime` profile, so the monitoring containers are started by hand
with `docker compose ... --profile monitoring up -d --no-recreate <services>`.
Measured on that VM on 2026-12-10 (commit `eea53a7`, 2 vCPU, 7.7 GiB): the profile
costs about 0.47 GiB of RAM (idle and under a probe load alike) and about 3.4 GB of
disk for the images. The table, the enable and disable commands and the keep decision
are in `RUNBOOK-CLOUD-VM.md` section 0, "Monitoring baseline".

The stale `gateway_redis_up` gauge found in that baseline is fixed by #578:
the gateway samples Redis every 15 seconds independently of `/readyz` traffic.
Manual compose stacks need no curl after startup or restart to refresh it.

### Secrets & variables per environment

| Kind | Name | Default | Notes |
|------|------|---------|-------|
| var | `PROMETHEUS_ENV` | Compose project name | External alert `env` label; CD defaults to `vars.COMPOSE_PROJECT_NAME`, then `rpg-mmo-meta`. |
| var | `PROMETHEUS_EXTERNAL_URL` | empty | Browser-facing Source URL, e.g. `http://localhost:9090` with an SSH tunnel; empty keeps the container hostname. CD rejects CR/LF for both Prometheus variables. |
| **secret** | `GRAFANA_ADMIN_PASSWORD` | *(none — required)* | `GF_SECURITY_ADMIN_PASSWORD`. The deploy **fails** with `::error` if unset while monitoring is enabled. |
| secret | `ALERTMANAGER_DISCORD_WEBHOOK_URL` | *(empty)* | GitHub **Environment** secret, separate from the repo-level `DISCORD_WEBHOOK_URL` (the CD-red `alert` job). CD writes it into the regenerated `deploy/.env` (mode 600, never echoed). Empty: a `::warning::` in the deploy log, the deploy continues, Discord delivery fails and is logged. A hand edit of `deploy/.env` is overwritten by the next deploy. See "Alerting". |
| var | `ALERTMANAGER_PORT` / `ALERTMANAGER_BIND` | `9093` / `127.0.0.1` | Loopback-only: Alertmanager has no auth. Also not passed by CD yet, so the compose defaults apply. |
| var | `MONITORING_ENABLED` | `true` | Set to exactly `false` to deploy the plain meta stack; `--remove-orphans` then tears the running lgtm container down. |
| var | `GRAFANA_USER` | `admin` | |
| var | `GRAFANA_ANONYMOUS` | `false` | See "Anonymous access" below — leave off unless the stack is unreachable from outside the host. |
| var | `GRAFANA_PORT` | `3000` | dev uses `3001` — `3000` is a popular port. |
| var | `GRAFANA_BIND` | `0.0.0.0` | Host interface for the published Grafana port. See firewall guidance below. |
| var | `PROMETHEUS_PORT` / `PROMETHEUS_BIND` | `9090` / `127.0.0.1` | Loopback-only: the bundled Prometheus has no auth at all. |
| var | `OTLP_GRPC_PORT` / `OTLP_HTTP_PORT` / `OTLP_BIND` | `4317` / `4318` / `127.0.0.1` | Loopback-only — nothing off-box pushes OTLP yet. Widen `OTLP_BIND` only when a remote collector needs it, and put TLS + auth in front first. |
| var | `LOKI_PORT` | per environment: dev `3100`, staging `3120`, production `3110` | Host port of Loki, always on `127.0.0.1` (no `LOKI_BIND` exists). Optional: when unset, `cd.yml` resolves the value from the environment (the rows of `environments.tsv`), so nothing has to be set before a first deploy. The isolation preflight compares the resolved value with `environments.tsv`. |
| var | `OTEL_LGTM_VERSION` | `0.11.15` | Re-copy the `otlp:`/`storage:` blocks into `prometheus.yaml` and the copied blocks of `loki-config.yaml` when bumping. |
| var | `ALLOY_VERSION` | *(empty: compose's default, `v1.11.3`)* | Image tag of `grafana/alloy`. Empty keeps the variable out of `deploy/.env`, so the default in `docker-compose.yml` is the single source. |

CD also writes `DEPLOY_ENVIRONMENT` and `COMPOSE_PROJECT_NAME` into
`deploy/.env`; Alloy reads them to scope and label what it ships. The socket
proxy's tag (`DOCKER_SOCKET_PROXY_VERSION`, default `0.3.0`) is not passed through
by CD, so a deploy always uses the compose default.

The healthcheck in `scripts/deploy-local.sh` curls Grafana's `/api/health` and
is **warn-only by design**: observability is not on the gameplay critical path,
so a dead Grafana must never fail a deploy that otherwise put a healthy game
stack on the box. Gateway/gameserver stay hard failures.

### Two Grafana gotchas this stack pins down

Both were found by actually deploying the stack and probing it — neither is
obvious from the compose file.

**1. The image ships anonymous *Admin* access.** `otel-lgtm`'s
`run-grafana.sh` does:

```sh
if [ -z "${GF_AUTH_ANONYMOUS_ENABLED:-}" ]; then
    export GF_AUTH_ANONYMOUS_ENABLED=true
    export GF_AUTH_ANONYMOUS_ORG_ROLE=Admin
fi
```

So an unset variable means *anyone who can reach the port is an org admin* —
the login page is decoration. Convenient on a laptop, an open admin console on a
VPS. `docker-compose.yml` therefore always sets
`GF_AUTH_ANONYMOUS_ENABLED: ${GRAFANA_ANONYMOUS:-false}`. Verify after any image
bump:

```bash
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:${GRAFANA_PORT}/api/org   # want 401
```

**2. `GF_SECURITY_ADMIN_PASSWORD` only applies on first boot.** Grafana reads it
when it *creates* the admin user in an empty `grafana.db`. The `lgtm-data`
volume persists that DB, so **changing the secret and redeploying does not
change the password** — the old one keeps working and the deploy looks fine.

To rotate on an existing environment, change it *in Grafana* (Profile →
Change password) and update the `GRAFANA_ADMIN_PASSWORD` secret to match, or —
if the current password is lost — drop the Grafana DB and let the next deploy
recreate it from the secret:

```bash
cd "$RPG_DEPLOY_DIR/deploy"
docker compose --profile monitoring stop lgtm
docker compose --profile monitoring run --rm --entrypoint sh lgtm -c 'rm -f /data/grafana/data/grafana.db'
docker compose --profile monitoring up -d lgtm
```

Only Grafana's own state (users, ad-hoc dashboards, preferences) is lost — the
provisioned "RPG Gameplay" dashboard and datasources come back from files, and
the Prometheus/Loki/Tempo data under `/data` is untouched. `grafana cli admin
reset-admin-password` is **not** a working alternative here: it reports success
against this image's DB but the resulting hash does not authenticate.

### Firewall / exposure

`GRAFANA_BIND=0.0.0.0` publishes Grafana on every interface, which on a public
VPS means the whole internet sees a login page. Pick one of these before the
first non-dev deploy — in rough order of preference:

1. **SSH tunnel, nothing published.** Set `GRAFANA_BIND=127.0.0.1` and reach it
   with `ssh -L 3000:127.0.0.1:3000 user@vps`. Zero attack surface, no TLS to
   manage. Best default for a single-operator project.
2. **Reverse proxy + TLS.** Keep `GRAFANA_BIND=127.0.0.1` and terminate TLS in
   front (Caddy gives automatic Let's Encrypt with a two-line Caddyfile:
   `grafana.example.com { reverse_proxy 127.0.0.1:3000 }`). Required if
   non-admins need dashboards. Add Grafana OAuth once there is more than one
   viewer. *(Not implemented here — this is guidance, not a shipped component.)*
3. **Firewall allowlist.** If the port must be published directly, restrict it
   to the admin IP:

   ```bash
   sudo ufw default deny incoming
   sudo ufw allow OpenSSH
   sudo ufw allow from <ADMIN_IP> to any port 3000 proto tcp   # Grafana
   sudo ufw enable
   ```

   Note that Docker's `iptables` rules normally **bypass** ufw's `INPUT` chain —
   a published port stays reachable despite a `deny` rule. Either bind to
   loopback (options 1/2, which sidesteps the problem entirely) or add the rule
   in `DOCKER-USER`:

   ```bash
   sudo iptables -I DOCKER-USER -p tcp --dport 3000 ! -s <ADMIN_IP> -j DROP
   ```

Whatever the exposure, `GRAFANA_ADMIN_PASSWORD` must be a real generated secret
per environment — never the `localdev` compose default. Prometheus (`:9090`),
Alertmanager (`:9093`), OTLP (`:4317`/`:4318`) and Loki (`:3100`) have **no authentication whatsoever**;
leave them on loopback. Loki cannot be widened by a setting: its bind address is
a literal in the compose file.

## Graduation paths

**Grafana Cloud free tier (VPS / soft-launch).** Keep the exact same exporters;
replace the local stack with **Grafana Alloy** on the host: Alloy scrapes
`:9100/:9101/:9102`, remote-writes to Grafana Cloud Prometheus, ships logs to
Loki. The compose stack already runs an Alloy for logs only ("Logs" above), and
the k8s deployment an Alloy DaemonSet ("Logs on k8s"); the
move would point its `loki.write` at Grafana Cloud's Loki endpoint (with
credentials) and keep the label contract unchanged. The dashboard JSON imports unchanged (datasource is a `prometheus` uid).
Free tier covers ~10k series / 50GB logs — enough through soft launch.

**k3s + Agones (growth).** Install `kube-prometheus-stack` (Prometheus Operator
+ Grafana + Alertmanager) and add a `PodMonitor` per workload:

- gateway pods → port `9102`
- game server pods → port `9101` (Agones fleets, one namespace per non-default
  game: `rpg-k8s-realtime-<game>`; keep `game`/`map_id`/`server_id` as labels)
- Agones ships its own controller metrics + a published Grafana dashboard set

The compose rules ("Alerting") do not carry over by themselves: move them to
`PrometheusRule` objects. Add what the compose stack lacks: tick p99 over budget,
allocation failure rate, save errors > 0, gateway auth failure spike, host disk.

### Internal host bindings (#560)

`BIND_INTERNAL=127.0.0.1` covers Prometheus, OTLP, Loki, Alertmanager and application
metrics host publications. Grafana keeps `GRAFANA_BIND`. Container scrapes keep
using `nakama:9100`, `gateway:9102`, `gameserver-dotnet:9101` and exporter service
names; they do not depend on published host ports. The `host.docker.internal`
jobs target host-run development processes and can stay DOWN in containers mode
after this change; the `*-container` jobs remain authoritative. Host-run processes
must listen on an address reachable from Docker for those dev jobs to work.
Use localhost or an SSH tunnel for host queries; do not widen a shared stack.

Existing `OTLP_BIND`, `PROMETHEUS_BIND` and `ALERTMANAGER_BIND` overrides inherit
`BIND_INTERNAL` when empty. An explicit `INTERNAL_BIND_ALLOW` lists permitted
non-loopback addresses; shared stacks always refuse wildcard publications.
