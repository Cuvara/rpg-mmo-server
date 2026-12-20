# Tenant secrets at rest: implementation contract

Task `tenant-secrets` of plan `s4-e-tenant-secrets` (Sprint 6 S1). This file is the
contract every subtask session implements against. Paths are relative to
`backend/deploy/`. Read it fully before editing; do not change the interfaces below
without the task lead.

Delivery revision, 2026-12-20: tenant values must also stay out of Docker's persisted
container `Env` and `Args`; the file delivery below replaces the original Compose
environment approach. The shared Compose files and non-tenant stacks stay unchanged.

## Today (base `dc79eee8`)

- `tenant/state/env/<id>.env` (0600) holds non-secret config **and** every secret:
  `POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD
  JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
  GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY`, the `MINIO_*` credentials discovered from
  `.env.example`, and `GAME_DB_URL` (embeds the app password; host-side tools only:
  compose builds the container's own URL at `docker-compose.yml:900`).
- `tenant/state/tls/<id>/tls.key` (0400, owner 65532) is a plaintext private key,
  bind-mounted (directory) into nakama and gateway by `docker-compose.tls.yml`.
- Retired copies: `state/retired/<id>.env`, `state/retired/<id>.tls/`.
- Compose is always run as `docker compose -p rpg-t-<id> -f docker-compose.yml
  [-f docker-compose.tls.yml] --env-file <rel env> --profile realtime ...`.
- The tenant stack runs postgres, postgres-game, postgres-game-roles, nakama, redis,
  gateway, gameserver-dotnet. No grafana, no minio (their secrets are generated but unused).

## Target layout

| Path | Content | Mode |
|---|---|---|
| `state/env/<id>.env` | non-secret config only; each secret key line replaced by `# <KEY>: encrypted in state/secrets/<id>.env.age` | 0600 |
| `state/secrets/<id>.env.age` | age ciphertext of `KEY=value` lines, one per secret key (sorted), including `GAME_DB_URL` | 0600 |
| `state/tls/<id>/tls.crt` | public certificate, unchanged | 0644 |
| `state/tls/<id>/tls.key.age` | age ciphertext of the private key; **no** plaintext `tls.key` | 0600 |
| `state/retired/<id>.secrets.age` | retired store (deprovision moves it) | 0600 |
| `state/retired/<id>.tls/` | retired TLS dir (now with `tls.key.age`) | as is |
| `state/history/<id>.secrets.tsv` | rotation log: `time class keys result reason` (key NAMES only, never values) | 0600 |
| runtime `$TENANT_RUNTIME_DIR/<id>/tls/` | decrypted `tls.key` (0400, owner 65532 via `sudo -n chown` as today) + copy of `tls.crt`; exists only while the tenant runs | dir 0755 under a 0700 root |
| runtime `$TENANT_RUNTIME_DIR/<id>/secrets/` | one file per secret, plus a derived JSON password file for the shell-less Redis exporter; the runtime game DSN targets `postgres-game:5432` | operator-owned dir 0700; files 0400, owner 65532 |

`TENANT_RUNTIME_DIR` default `/dev/shm/rpg-mmo-tenants`. The root must be owned by
the effective user with mode 0700 (create it so; refuse otherwise: squatting guard)
and must be tmpfs/ramfs (`stat -f -c %T`); `TENANT_RUNTIME_FS_CHECK=skip` is for
offline tests only (same style as `TENANT_PREFLIGHT=skip`).

## Key placement

- `TENANT_SECRETS_IDENTITY`: age identity (private key) file. Default
  `$HOME/.config/rpg-mmo/tenant-secrets/identity`. Must be a regular file owned by the
  effective user, no group/other permission bits, and **outside** `DEPLOY_DIR` and
  `STATE_DIR` (refuse otherwise: backups, exports and archives of the deploy tree must
  never carry it). Created by the operator with `age-keygen -o <path>` (docs).
- Recipients: the identity's public key (`$TENANT_AGE_KEYGEN_CMD -y <identity>`) plus every
  line of `TENANT_SECRETS_RECIPIENTS_FILE` when set (offline break-glass/recovery public
  keys; the backup carries ciphertext that the recovery key can open after host loss).
- Commands: `TENANT_AGE_CMD` (default `age`), `TENANT_AGE_KEYGEN_CMD` (default `age-keygen`),
  word-split like `OFFSITE_AGE_CMD`. Encrypt: `age -R <recipients file>` reading **stdin**,
  writing **stdout** (redirected to a temp file in the target dir). Decrypt:
  `age -d -i <identity>` stdin -> stdout. Never pass `/dev/stdin` or `-o` (Windows age.exe).

## File delivery at deploy (no plaintext on persistent storage)

Secret values are decrypted into a Bash associative array in memory, then written
to protected files under `$TENANT_RUNTIME_DIR/<id>/secrets` on tmpfs. Runtime files
are published by rename, so existing container file mounts keep their previous
inodes until recreation. Do not put this root on persistent storage; use encrypted
swap or no swap and keep core dumps and memory captures off persistent storage.

Every tenant Compose call loads `tenant/compose.runtime-secrets.yml`, after the
shared base and optional TLS overlays. The tenant overlay uses `!reset` to remove
secret environment entries and `!override` to replace secret-bearing startup
commands. It requires Compose >= 2.24.4. It mounts only each service's required
files, read-only, with long-syntax binds and `create_host_path: false`; no container
can traverse the host's private secrets directory. The existing TLS overlay uses
the same missing-source guard. A reboot loses the tmpfs files, and `start --apply`
prepares them again before starting containers.

Compose receives non-secret settings and file paths only. `tenant_compose_environment`
removes inherited secret exports and helper aliases before invoking Compose or
configuration checks; it never exports the decrypted array. `TLS_DIR` selects the
prepared tmpfs TLS directory, and `TENANT_RUNTIME_SECRETS_DIR` selects the secret
files. `ps` and `down` resolve paths without decrypting, creating directories or
reading secret files. A printed start plan includes the non-secret path export;
a printed stop plan needs no such setup line.

| Service | File delivery |
|---|---|
| PostgreSQL meta/game | Native `POSTGRES_PASSWORD_FILE` |
| Gateway | Native `JWT_SECRET_FILE`, `JOIN_TOKEN_SECRET_FILE`, `REDIS_PASSWORD_FILE`; the distroless binary reads these at startup |
| Nakama | POSIX wrapper reads the database, JWT, console, server and HTTP keys, exports the plugin JWT in memory, and execs Nakama with the original arguments |
| Redis | Wrapper reads the password and execs Redis; health and heartbeat probes read it into `REDISCLI_AUTH` |
| Game server and role provisioner | Wrapper reads their mounted keys into the process environment after container creation and execs the original binary or script |
| Optional exporters | Native PostgreSQL password-file variables and the Redis exporter's JSON password file |
| Optional MinIO/LGTM | Native MinIO root credential files; bootstrap wrapper keeps `mc` configuration on container tmpfs; LGTM wrapper reads the Grafana admin password |

Docker records only the initial wrapper/path configuration, closing the old
`config.v2.json` residual. On upgrade, run `tenant.sh start <id> --apply` once to
recreate every legacy container; a game-server-only deploy cannot clean another
service's old metadata. Old snapshots and freed blocks can still hold prior values.

Nakama and Redis still receive secrets in process argv after the wrapper execs
them. Other host users can see those values through `ps` or `/proc/<pid>/cmdline`
without process-visibility restrictions such as `hidepid=2`; they are not written
to disk by the tenant delivery path. Root and the Docker socket can read runtime
files or process memory. The wrapper duplicates the Nakama/Redis startup commands
in the shared Compose file: keep flags and values in sync. The
`Nakama and Redis runtime startup flags match shared Compose (with drift controls)`
case in `secrets_test.sh` rejects changed flag lists; values still need review.

Only commands that create or recreate containers, or need a value, decrypt:
start, deploy (including rollback), rotate, restore (writer restart), backup
(`REDIS_PASSWORD`), smoke (`JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY`), and
provision `--reuse-secrets`. `status`, `stop`, `list`, `history`, `export`,
`endpoint`, `deprovision`, `purge` never decrypt (export/backup redaction uses the
values only if already loaded; export does not need them).

Guard: `tenant_compose_run` refuses `up`, `create`, `run` and `restart` when a
complete, non-empty store is not loaded. `start` runs isolation preflight before
decryption or runtime directory creation.

Legacy (unmigrated) tenant: an env file with an active secret key line with a
non-empty value. start/deploy/rotate refuse with
`tenant: plaintext secrets in <env file>; run: tenant.sh secrets-migrate <id> --apply`.
Read-only verbs keep working.

## Library API (`tenant/secrets.sh`, sourced by `lib.sh`; sourcing runs no commands)

```
TENANT_SECRET_CLASSES=(database redis token nakama client unused tls)
tenant_secret_class_keys CLASS          # prints keys, one per line; tls prints nothing (file class)
tenant_secret_keys                      # every secret key: fixed list + MINIO_* from $EXAMPLE + GAME_DB_URL
tenant_secrets_config                   # resolve + validate identity, recipients file (temp, cleaned), commands
tenant_secrets_path [id]                # state/secrets/<id>.env.age
tenant_secrets_retired_path [id]        # state/retired/<id>.secrets.age
tenant_secrets_load [file]              # decrypt into global assoc TENANT_SECRETS; sets TENANT_SECRETS_LOADED=1
tenant_secret_get KEY                   # print value from TENANT_SECRETS; return 1 if absent
tenant_secrets_write FILE               # encrypt TENANT_SECRETS atomically (temp in same dir, 0600, mv),
                                        # then decrypt again and compare (round trip) before mv
tenant_compose_environment              # remove inherited secret exports/aliases before Compose (inside a subshell)
tenant_env_plain_secrets FILE           # print secret keys that still have a non-empty active value
tenant_tls_key_encrypt PLAIN OUT        # encrypt a key file (reads via sudo -n cat when not readable)
tenant_runtime_tls_prepare              # decrypt state tls.key.age into the runtime dir; sets TENANT_RUNTIME_TLS_DIR
tenant_runtime_secrets_prepare          # atomically publish protected tmpfs files; sets TENANT_RUNTIME_SECRETS_DIR/READY
tenant_runtime_secrets_remove           # remove this tenant's runtime secret files (idempotent)
tenant_runtime_tls_remove               # remove the tenant runtime subtree, including secrets and TLS (idempotent)
tenant_compose_run ACTION...            # tenant_compose_args + secret-free subshell with runtime paths, cd DEPLOY_DIR
```

Every temp file/dir the library creates is registered for `tenant_cleanup` (the
existing EXIT trap), so failure paths remove it. Plaintext files live only on
tmpfs; published secret files are 0400 and the secret directory is 0700. Existing
runtime directories retain their inodes and are preserved when they may be mounted;
cleanup also preserves files if a partially started stack still mounts them or
Docker cannot prove their absence. Stop, deprovision and purge remove the runtime
subtree. TLS preparation publishes the key before the certificate, so an interrupted
refresh cannot make the certificate-only reuse check accept a new cert with an old key.

## Secret classes and rotation (`tenant.sh rotate <id> <class> [--apply] [--client-release]`)

| Class | Keys | Apply step | Recreated services |
|---|---|---|---|
| `database` | `POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD GAME_DB_URL` | `ALTER ROLE ... PASSWORD` via `docker exec` local socket in `<prefix>-postgres` / `<prefix>-postgres-game` (no password on any argv: pass via `-e` env + `psql` variable / stdin) | nakama, postgres-game-roles, gameserver-dotnet |
| `redis` | `REDIS_PASSWORD` | none | redis, gateway, gameserver-dotnet |
| `token` | `JWT_SECRET JOIN_TOKEN_SECRET` | none (sessions/join tokens issued before are invalid) | nakama, gateway, gameserver-dotnet |
| `nakama` | `NAKAMA_CONSOLE_PASSWORD NAKAMA_HTTP_KEY` | none | nakama, gameserver-dotnet |
| `client` | `NAKAMA_SERVER_KEY TRANSPORT_KEY` | requires `--client-release` (clients must ship the new values) | nakama, gameserver-dotnet |
| `unused` | `GRAFANA_ADMIN_PASSWORD` + `MINIO_*` | store only, no restart | none |
| `tls` | `tls.crt` + `tls.key.age` (same SANs as the current cert) | requires `--client-release` (pin changes); new pair via `tls/make-self-signed.sh` | nakama, gateway, gameserver-dotnet |

Flow (apply): lock; refuse legacy plaintext; load secrets; generate new values
(`openssl rand -hex 32`, same validation as provision); for `database` ALTER ROLE
first; write the new store (retain the old ciphertext for rollback); rewrite the
runtime secret files and prepare TLS; recreate services via
`tenant_compose_run up -d --no-deps --force-recreate <services>` (file contents do
not change Compose's configuration hash); wait for health (same checks as
deploy: container running, registry heartbeat, `/status`); run the smoketest with the
new values; append `rotated` to the rotation log. Any failure: restore the old store
(and ALTER ROLE back), restore runtime files, recreate again only if the forward
path reached Compose up, health, append `rolled-back`; exit 1. If rollback runtime
preparation fails, keep the mounted directory and skip recreation. The `unused`
class refreshes an existing runtime secret directory but has no active consumers
to recreate. Dry run
prints the plan, decrypts nothing, writes nothing.

## Migration (`tenant.sh secrets-migrate (<id> | --all) [--apply]`)

For each live and retired tenant env file: collect active secret values; if a store
already exists, decrypt it and require equal values for overlapping keys (else refuse
that tenant: manual repair). Write the store, verify round trip, then rewrite the env
file without the secret lines (comment marker as above), then encrypt `tls.key` to
`tls.key.age` and remove the plaintext (`shred -u` when available, else `rm`; via
`sudo -n` when not owned by the operator). Idempotent: a migrated tenant prints
`already migrated` and changes nothing. Dry run (default) prints per tenant which keys
and files would move, never values. Takes the state lock.

## Other verbs

- provision: generate secrets into `TENANT_SECRETS`, write the store, write the env file
  without them; TLS pair generated then key encrypted (`tls.key.age`) and the plaintext
  removed before publishing. `--reuse-secrets` reads the live or retired store.
  Requires a valid key config only with `--apply`; dry run unchanged.
- start: refuse legacy; run isolation preflight; load secrets; prepare runtime
  secrets and TLS; `tenant_compose_run up -d`; cleanup removes new unmounted files
  on failure and retains mounted files. stop: `down` then remove the runtime subtree,
  without decrypting or preparing files.
- deploy: load secrets once; all compose calls through `tenant_compose_run`; smoke gets
  values from `TENANT_SECRETS`, never from the env file.
- deprovision: retire the store to `state/retired/<id>.secrets.age`; remove runtime dir.
- backup: read `REDIS_PASSWORD` from the store; copy the store ciphertext (and
  `tls.key.age`) into the backup set directory `$ROOT/<id>/secrets/` and upload them
  next to the offsite set (ciphertext only, never re-encrypted plaintext).
- export: unchanged contents (`secrets` stays excluded); must keep working on a
  migrated tenant (connection keys are non-secret).
- restore: writer restart through `tenant_compose_run` with the store loaded.
- purge: removes `state/retired/<id>.secrets.age`, the rotation log is retained like
  release history (names only), the retired TLS dir with `tls.key.age`, and any runtime dir.

## Tests (`backend/deploy/tests/tenant/`)

Use real `age`/`age-keygen` when on PATH, else `tests/tenant/fake-age.sh` (stdin/stdout
fake, base64 body, `age-encryption.org/v1` header). Every suite asserts that no
secret value appears in any persistent state or deployment fixture file after the
operation, with a positive control that the same grep
finds a planted value. Runtime plaintext is expected only under the test tmpfs
root; offline fixtures use the explicit filesystem-check override. Render the
merged configuration with real Docker Compose when available and assert that no
secret appears in service environment, command, entrypoint or healthcheck fields;
otherwise label the case `NOT_AVAILABLE` and check overlay arguments and a
secret-free Compose environment. Cover secret directory/file permissions and
ownership requests, replacement preserving mounted old inodes, cleanup, unsafe
paths, rotation, stop/deprovision/purge, and a preflight failure with no transient
runtime directory or file creation. The startup-command flag comparison has
deliberate drift controls for both Nakama and Redis.
