# Shared Module

Foundation module for RPG MMO backend. Contains all shared definitions, types, and utilities used by nakama, gateway, and gameserver-dotnet modules.

## Contents

| Package | Purpose |
|---------|---------|
| `proto/` | Protobuf definitions and generated Go code (planned) |
| `config/` | Shared configuration and env loading |
| `models/` | Database models (PostgreSQL) (planned) |
| `messages/` | Wire protocol — Envelope, message types, length-prefixed codec |
| `transport/` | Listen/dial per hop: gateway hop TCP (optionally TLS), gameplay hop **KCP/UDP only** (`Gameplay`, `ValidateGameplay`, `DialGameplay` — no TCP fallback); KCP profile + optional `TRANSPORT_KEY` datagram crypto |
| `storage/` | Storage interfaces (player, session, registry, events, allocation coordinator) + in-memory impls |
| `storage/redisstore/` | Redis impls: session store, server registry (heartbeat TTL), event stream (Redis Streams + consumer group ACK), fenced allocation coordinator |
| `jwt/` | JWT sign/verify with shared secret (HS256 only, header-validated) |
| `logger/` | slog setup |
| `errors/` | Error codes shared across services |
| `constants/` | Tick rates, TTLs, Redis key patterns, `DefaultGameID` (`"cuvara"`) + `GameOrDefault` (ADR-33) |
| `gameid/` | ADR-33 identity formats: game id, map id, game-qualified server id validators |
| `testdata/multigame/` | `identity.json`, the single fixture both the Go and the C# identity tests read |

See `API.md` for exact signatures and `DESIGN.md` for the rationale behind the Redis key
layout and the streams-with-ACK model.

## Proto Generation

```bash
# Install protoc and Go plugins
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest

# Generate
protoc --go_out=proto/gen --go_opt=paths=source_relative proto/*.proto
```

## Usage

```go
import "github.com/duycuong/rpg-mmo/shared/config"
import "github.com/duycuong/rpg-mmo/shared/redis"
import "github.com/duycuong/rpg-mmo/shared/models"
```

## Dependencies

No dependency on other backend modules — this is the dependency root.

External: `github.com/redis/go-redis/v9` (only linked by `storage/redisstore`) and
`github.com/alicebob/miniredis/v2` (tests only). A module that imports
`storage/redisstore` must run `go mod tidy` to pick up the go-redis `go.sum` entries;
modules that stay on the in-memory implementations are unaffected.
