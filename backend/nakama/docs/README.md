# Nakama Module — Overview

Nakama Go runtime plugin for RPG MMO meta services. The code is compiled as a Go
plugin (`.so`) and loaded by the Nakama server at start-up, which calls
`InitModule` (see `main.go`).

Module path: `github.com/duycuong/rpg-mmo/nakama`
Depends on: `github.com/duycuong/rpg-mmo/shared` (via `replace ../shared`) and
`github.com/heroiclabs/nakama-common`.

## Services

| Service | Status | Where |
|---------|--------|-------|
| Auth — realtime (gateway) token RPC | ✅ | `auth/token.go` |
| Auth — player profile bootstrap on first login | ✅ | `auth/profile.go` |
| Auth — email/password pre-auth validation | ✅ | `auth/validate.go` |
| Auth — multi-game: `GAMES` allow-list hooks on every auth method and refresh, `gid` in `gateway_token` (ADR-33 leg 4) | ✅ | `gamectx/`, `auth/hooks.go`, `auth/token.go` |
| Multi-game data scoping of `character/`, `economy/`, `social/`: roster, wallet key, receipts, party, per-game `<game>.kills_alltime` (ADR-33 leg 4 data) | ✅ | `gamectx.Scoped` call sites; see `API.md` → *Game identity* |
| Auth — social (Google/Apple/Facebook) | Planned | — |
| Economy v1 contract — RPC/collection names, errors, catalog and record types, `NK` subset (ADR-34) | ✅ | `econ/` |
| Economy — catalog: validate, publish rules, `admin_catalog_publish`, `catalog_get` | ✅ | `catalog/` |
| Economy — ledger: `economy_apply` (`ledger.Apply`, receipts, `economy_state`), storage before-hooks | ✅ | `ledger/` |
| Economy — operator RPCs: `admin_wallet_adjust` (+ `admin_audit`), `admin_deliver`, `delivery_list_pending`, `delivery_ack`, `admin_ledger_list`, `admin_purchase_list` | ✅ | `admin/` |
| Economy — purchases: `PurchaseValidator` (fake, Apple, Google, Steam interface), `purchase_validate` | ✅ (Steam client not wired) | `purchase/` |
| Economy — `reward_kills` v2 (kills by mob type through catalog reward tables) | ✅ | `economy/reward_v2.go` |
| Economy — character inventory, vendors, loot execution | Game server (ADR-34) | — |
| Leaderboard — `kills_alltime` (authoritative), server-only score writes | Done | season management planned |
| Social — **party** (create/join/leave/get, max 4, storage-backed) | ✅ | `social/party.go` |
| Social — **friends** (per-game edges, `friend_*` RPCs, direct friend APIs refused, filtered `StatusFollow`) (ADR-37) | ✅ | `friends/` |
| Social — **guild** (`guild_*` RPCs over Nakama groups, direct group APIs refused, storage guard) (ADR-37) | ✅ | `guild/` |
| Social — **chat** (realtime hooks: zone/party/guild rooms, per-game whispers, mute/ban, filter, rate limit; no RPC) (ADR-37) | ✅ (map catalog `nil`, default word list) | `chat/` |
| Moderation — ban, mute, lift, kick, audit, reports, gateway event feed, `report_player` (ADR-37) | ✅ | `moderation/` |
| Matchmaking — matchmaker tickets, processor, match record, `match_get` (ADR-37) | ✅ (needs `MATCHMAKING_CONTENT`) | `matchmaking/` |
| Social — presence beyond the filtered `StatusFollow`, ready-check | Planned | — |
| Notifications — persistent push, read tracking | Planned (non-persistent nudges exist for friends, guild, whispers and matchmaking) | — |

## Layout

```
nakama/
  main.go            # InitModule — registers all hooks and RPCs
  auth/
    config.go        # env-driven config (JWT secret, TTL, password policy)
    errors.go        # client-facing runtime errors + gRPC codes
    token.go         # gateway_token RPC + token issuance (cid, gid)
    profile.go       # after-auth hooks + EnsureProfile storage logic
    profile_game.go  # EnsureGameProfile — per-game profile (ADR-33)
    roster_game.go   # per-game roster ownership check (ADR-33)
    hooks.go         # before-auth hooks (every method) + before refresh: GAMES check
    validate.go      # before-auth email hook + credential validation
  gamectx/
    gamectx.go       # GAMES allow-list, GameFromContext/GameFromVars, Scoped (ADR-33)
  econ/              # economy v1 contract (ADR-34): names, errors, types, NK subset — no RPC logic
  catalog/           # catalog validation, publish rules, admin_catalog_publish, catalog_get, Load
  ledger/            # economy_apply + ledger.Apply (receipts, economy_state), storage before-hooks
  admin/             # admin_wallet_adjust, admin_deliver, delivery_list_pending/ack, ledger + purchase lists
  purchase/          # PurchaseValidator (fake/Apple/Google/Steam), purchase_validate
  internal/nkfake/   # in-memory econ.NK for tests
  economy/
    reward.go        # reward_kill (legacy per-kill)
    reward_batch.go  # reward_kills — batched, exactly-once per batch_id
    reward_v2.go     # reward_kills v2 — kills_by_type through catalog reward tables
    caller.go        # requireServerCaller — delegates to econ.RequireServerCaller
    leaderboard.go   # kills_alltime setup, submit_kill, get_leaderboard
  social/
    party.go         # party_create / party_join / party_leave / party_get
    errors.go        # client-facing runtime errors + gRPC codes
    ratelimit.go     # per-user bucket for the party mutations
  moderation/       # ADR-37: records, audit, event feed, moderation_* RPCs, report_player, Cache, IsProtectedCollection
  friends/           # ADR-37: friend_* RPCs, direct friend API before-hooks, StatusFollow filter
  guild/             # ADR-37: guild_* RPCs over Nakama groups, group API before-hooks, guard predicate
  chat/              # ADR-37: realtime chat hooks, word filter, whisper rooms, send limiter
  matchmaking/       # ADR-37: matchmaker hooks, processor, matched callback, match_get
  docs/              # README / API / DESIGN / RUNBOOK
```

## Development

Go 1.26. There is no root `go.work`; `cd` into this module first.

```bash
cd backend/nakama
go build ./...     # plain build (package main produces no artifact here)
go vet ./...
go test ./...      # unit tests, no Nakama server required
```

`auth/refresh_localstack_test.go` carries the `localstack` build tag and needs a
real Nakama; `go test ./...` skips it. How to run it: `RUNBOOK.md` →
*Session refresh keeps the game (local stack)*.

`main()` in `main.go` is an empty stub so that `go build ./...` / `go vet ./...`
succeed for a `package main` that is only ever loaded as a plugin.

> Do **not** build with `-buildmode=plugin` on a normal dev machine: Go plugins
> require cgo and the plugin **must** be built with the exact same Go toolchain,
> build flags, and dependency versions as the Nakama server binary. Use the
> official plugin builder image instead (below).

## Building the plugin `.so`

Use `heroiclabs/nakama-pluginbuilder` matching your Nakama server version:

```bash
# from repo root — shared/ must be inside the build context
docker run --rm -w "/builder" \
  -v "$PWD/backend:/builder" \
  heroiclabs/nakama-pluginbuilder:3.22.0 \
  build -C nakama -buildmode=plugin -trimpath -o ./build/rpgmmo.so ./...
```

The resulting `backend/nakama/build/rpgmmo.so` is mounted into the Nakama
container's module path (default `/nakama/data/modules`).

## Running

```yaml
# docker-compose fragment
nakama:
  image: heroiclabs/nakama:3.22.0
  volumes:
    - ./backend/nakama/build:/nakama/data/modules
  environment:
    - JWT_SECRET=<same secret the Gateway uses>
```

## Configuration

| Env var | Default | Purpose |
|---------|---------|---------|
| `JWT_SECRET` | `dev-secret-change-me` (from `shared/config`) | HS256 secret for realtime tokens. MUST match the Gateway and gameserver-dotnet, otherwise every realtime token is rejected. |
| `ECONOMY_FAKE_PURCHASES` | absent (off) | `true` enables the `fake` store of `purchase_validate` (any client can then grant itself a bundle that lists a `fake` product). **Dev and tests only — never on staging or production.** Runtime env only. |
| `GAMES` | absent = `cuvara` only | ADR-33 allow-list of games this Nakama serves, comma-separated (`cuvara,foo`). When set it is **exactly** the listed games — `cuvara` is not implied, so list it to keep serving the existing game. Each entry must match `^[a-z][a-z0-9]{1,23}$`; an invalid entry makes `InitModule` fail at start-up (`configure allowed games: …`). The start-up log prints `allowed games: [...]`. |
| `MATCHMAKING_CONTENT` | absent (no content) | ADR-37 queueable content per game, JSON `{"<game>":{"<content>":{"min_players":N,"max_players":M}}}` (`2 <= min_players <= max_players <= 64`). With none, every matchmaker ticket is refused as `unknown content` and start-up logs a warning. A bad value makes `InitModule` fail (`matchmaking: load config`). Runtime env only. |
| `MATCHMAKING_TICKET_TTL` | `5m` | Go duration after which an unmatched ticket record expires and the processor skips it. Runtime env only. |

The plugin reads env vars from the Nakama runtime environment
(`runtime.RUNTIME_CTX_ENV`) first and falls back to the process environment via
`shared/config`. Token TTL comes from `shared/constants.SessionTTL` (1h).
`GAMES` follows the same rule: the process env is read only when the runtime env
has no `GAMES` key. Set it as a runtime env var:

```bash
nakama --runtime.env "GAMES=cuvara,foo" …
```

or in the Nakama YAML config:

```yaml
runtime:
  env:
    - "GAMES=cuvara,foo"
```

### Client contract: the game is a session variable

A client of a game other than `cuvara` sends its game id in the `vars` of
**every** authenticate call (device, email, custom, social):

```json
{ "id": "<device id>", "vars": { "game": "foo" } }
```

No `vars.game` means `cuvara`, so existing clients need no change. Nakama keeps
the vars in the session and across a refresh when the `vars` field is omitted
or empty. A non-empty `vars` object is validated as a replacement. The plugin reads the game
from the session on every call, and `gateway_token` mints it as
the `gid` claim. A client never changes game mid-session: a payload `game_id`
that differs from the session game is refused (code 7). See `API.md` →
*Game identity*.

See `API.md` for the RPC/hook reference and `DESIGN.md` for the rationale.

## Dependencies

- `github.com/duycuong/rpg-mmo/shared`
- `github.com/heroiclabs/nakama-common` (Nakama Go runtime SDK)
