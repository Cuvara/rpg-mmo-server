# Standard tier for tenant stacks (#566) - design contract

Plan `s7-q2-standard-tier`, task `standard-tier`. This file is the shared contract
for every subtask session. Each session reads it before it edits anything. A
session that must deviate from it says so in its report, with the reason.

## Tiers

| Tier | Map servers | Compose services | Port block |
|------|-------------|------------------|------------|
| `starter` (default) | `map_01` | `gameserver-dotnet` | 18 ports, `base+0..17` (unchanged) |
| `standard` | `map_01`, `map_02` | `gameserver-dotnet`, `gameserver-dotnet-map02` | 20 ports, `base+0..19` |

- A tenant with no tier anywhere is `starter`. Existing tenants do not change:
  same row, same 18 ports, same env file, same compose files, same output.
- Indices 0..17 keep their meaning in both tiers. Standard appends two ports:
  - index 18 `GAMESERVER_MAP02_CONTAINER_PORT`, label `gameserver-map02`, the
    public KCP/UDP port of `map_02` (`base+18`);
  - index 19 `GAMESERVER_MAP02_METRICS_PORT`, label `gameserver-map02-metrics`,
    TCP on `BIND_INTERNAL` (`base+19`).
- Slots are 100 ports wide (`20000 + 100*n`), so `base+18` and `base+19` are
  inside the tenant's own slot. They are still checked against every reserved
  port before use (environments.tsv rows, other registry rows, the fixed
  reserved list).

### Where the tier is recorded

1. **Registry row** (`state/tenants.tsv`, same 5 columns as `environments.tsv`):
   the tier is the length of the `ports` column, 18 = starter, 20 = standard.
   Any other length is a malformed row. No new column: every reader of the
   5-column format (preflight-isolation.sh, status/provision.py, cd.yml,
   tests) keeps working, and the extra ports are reserved by every reader
   that reserves the `ports` list.
2. **Env file**: `TENANT_TIER=starter|standard`. Provision writes it for both
   tiers. A legacy env file without it means `starter`. When the env file and
   the row disagree, every verb fails with `Tenant tier mismatch: ...`.
3. **environments.tsv**: same rule (an environment row with 20 ports would be a
   standard stack). All current rows stay 18 ports. The header comment documents
   the rule. No column is added (see 1).

## lib.sh contract (subtask `core`)

- `tenant_tier_apply <tier>` sets, for `starter` or `standard`:
  `TENANT_TIER`, `PORT_KEYS`, `PORT_LABELS` (18 or 20 entries),
  `TENANT_GAMESERVER_SERVICES` (`gameserver-dotnet` [+ `gameserver-dotnet-map02`]),
  `TENANT_MAP_IDS` (`map_01` [+ `map_02`]), and the endpoint arrays
  (`TENANT_ENDPOINT_INDICES/PROTOCOLS/LABELS`: standard adds index 18, `udp`,
  label `game_udp_map02`). Any other value fails with `Unknown tenant tier: X`.
- `tenant_setup` applies `starter`. `load_row` derives the tier from the port
  count, applies it, and cross-checks `TENANT_TIER` in the env file when the
  env file exists.
- `tenant_fixed_reserved_ports` prints the fixed reserved list now inline in
  provision-tenant.sh (`6432 6433 ... {7000..7100}`), so provision and the tier
  verb share one copy.
- Connection budget (#565). Constants:
  `TENANT_GAMESTATE_CONNECTION_LIMIT=20` (the `gamestate` role limit set by
  `db/provision-default-role.sh` in a tenant stack) and
  `TENANT_GAMESTATE_RESERVED_CONNECTIONS=4` (operator psql, backup, restore and
  migration headroom). `tenant_db_budget_check <servers> <pool> <concurrency>`
  fails unless `servers * pool + reserved <= limit`, `pool >= 1` and
  `1 <= concurrency <= pool`. Defaults come from the env template
  (`GAMESERVER_DB_MAX_POOL_SIZE=8`, `GAMESERVER_SAVE_CONCURRENCY=4`):
  starter `1 x 8 + 4 = 12 <= 20`, standard `2 x 8 + 4 = 20 <= 20`.
  The session that implements this verifies which role the backup, restore and
  migration paths use, and adjusts the reserved figure in this file if needed.
- `tenant_compose_args`: for standard, append `-f tenant/compose.map02.yml`
  after `compose.runtime-secrets.yml`, and with TLS also
  `-f tenant/compose.map02-tls.yml`. Starter output is byte-identical to today.
- Watch targets stay `map_01` only. `monitoring/tenant-watch.sh` (not owned by
  this task) accepts one line per service and emits one series per
  `(tenant, service)`; a second `gameserver` line would duplicate a series.
  Recorded as an out-of-scope follow-up.

## Compose overlays (subtask `core`)

`tenant/compose.map02.yml` defines `gameserver-dotnet-map02` with
`extends: {file: docker-compose.yml, service: gameserver-dotnet}` (path is
relative to the project directory `backend/deploy`; checked with
`docker compose config`). `extends` copies only the base file's service, so the
overlay itself carries what the tenant overlays add to `gameserver-dotnet`:

- the runtime-secret wrapper (environment resets, `TENANT_SECRET_WRAPPER:
  gameserver-dotnet`, entrypoint, command, the six bind mounts) as in
  `compose.runtime-secrets.yml`;
- the tenant labels and `local` logging as in `compose.logs.yml`, with
  `cuvara.tenant.service: gameserver-map02` and
  `cuvara.log.server_id: gs-dotnet-map_02`;
- `container_name: ${COMPOSE_NAME_PREFIX}-gameserver-map02`,
  `GAMESERVER_MAP_ID: map_02`, `GAMESERVER_ID: gs-dotnet-map_02`,
  `GAMESERVER_PUBLIC_ADDR: ${GAMESERVER_MAP02_PUBLIC_ADDR:?...}`,
  `GAMESERVER_BOTS: ${GAMESERVER_BOTS_MAP02:-${GAMESERVER_BOTS:-}}`;
- `ports: !override` with `${GAMESERVER_MAP02_CONTAINER_PORT:?}:9000/udp` and
  the metrics port `${BIND_INTERNAL:-127.0.0.1}:${GAMESERVER_MAP02_METRICS_PORT:?}:9101`.

`tenant/compose.map02-tls.yml` adds the `tls.crt` bind for map02 as
`compose.runtime-tls.yml` does for map_01.

Gateway and registry: each game server registers itself in Redis with its map
id and `GAMESERVER_PUBLIC_ADDR`; the gateway assigns `MsgEnterWorld{map_02}`
from that registry. No gateway setting changes. The test proves the rendered
map02 service has the map id, server id, public address and ports above.

## Provision (subtask `core`)

`provision-tenant.sh <id> [--tier starter|standard] ...`, default `starter`.

- Allocates 18 or 20 ports; prints `Tier: <tier>` and the connection budget
  line `DB connection budget: <servers> x <pool> + <reserved> reserved = <n> <= <limit> (gamestate role)`.
- Writes `TENANT_TIER`, `GAMESERVER_DB_MAX_POOL_SIZE`, `GAMESERVER_SAVE_CONCURRENCY`
  and, for standard, `GAMESERVER_MAP02_CONTAINER_PORT`,
  `GAMESERVER_MAP02_METRICS_PORT`, `GAMESERVER_MAP02_PUBLIC_ADDR=:<base+18>`
  (or `<TENANT_PUBLIC_HOST>:<base+18>` when reused).
- `--reuse-secrets` keeps the stored tier. A `--tier` that differs from the
  stored tier is refused: `Tier change: use tenant.sh tier <id> --to <tier>`.
- Budget failure refuses before any state is written.

Other verbs (subtask `core`): `endpoint` sets/unsets `GAMESERVER_MAP02_PUBLIC_ADDR`
too and its firewall plan includes the `map_02` UDP port; `deploy`, `restore`
and `rotate` use `TENANT_GAMESERVER_SERVICES` after `load_row`; `smoke` probes
map02 `/status` for standard; `status`/`list` show `tier` and use the last port
of the block as the block end.

## Tier change verb (subtask `tier-change`)

`tenant.sh tier <id> --to standard|starter [--apply]`, in `tenant/tier-tenant.sh`.
Dry run by default; `--apply` takes the state lock.

Upgrade starter -> standard:
1. Requires a starter row and env file. Already standard: `Already standard`, exit 0.
2. Checks `base+18` and `base+19` against every reserved port (as provision).
3. Runs the budget check for 2 servers with the env file's pool and concurrency.
4. Prints the plan: new row, env keys to set, the firewall rule for the new UDP
   port (`authorize-security-group-ingress ... --protocol udp --port <base+18>`),
   and the compose command that starts only the new service
   (`up -d --no-deps gameserver-dotnet-map02`).
5. `--apply`: writes env keys and the registry row atomically (temp + mv, under
   the lock), never starts containers, then prints `APPLIED: tier standard written; containers unchanged`.

Downgrade standard -> starter, refused unless both are proven empty:
- players: if `gameserver-dotnet-map02` is running, `/status` on
  `127.0.0.1:<GAMESERVER_MAP02_METRICS_PORT>` must answer with
  `players_online` 0; running and unreachable is a refusal;
- state: `postgres-game` must be running, and `player_states` and `characters`
  must have 0 rows with `map_id = 'map_02'` (psql through `docker compose exec -T`);
  cannot query is a refusal.
- Refusal message starts with `Downgrade refused:` and names the reason; exit 1;
  nothing written. On success with `--apply`: stop and remove the map02
  container, rewrite env (TENANT_TIER=starter, unset the three MAP02 keys) and
  the row (18 ports), print the firewall revoke command for the old UDP port.

## Tests

- `tests/tenant/tier_provision_test.sh` (core): both tiers provision; starter
  output and env equal today's; standard has 20 ports, no overlap between two
  tenants of mixed tiers; budget lines and refusal on a template pool of 9;
  rendered compose for standard contains map02 with the right env and ports
  (docker compose config, NOT_AVAILABLE skip only when docker is absent).
- `tests/tenant/tier_upgrade_test.sh` (tier-change): upgrade dry run writes
  nothing and prints the plan; apply writes row + env; idempotent second run;
  downgrade refused with players, with state, with postgres down; downgrade
  allowed when empty.
- Both suites run from `tests/tenant/tenant_test.sh` through `run_case`.
