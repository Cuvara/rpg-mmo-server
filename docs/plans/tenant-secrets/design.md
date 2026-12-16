# Tenant secrets at rest: implementation contract

Task `tenant-secrets` of plan `s4-e-tenant-secrets` (Sprint 6 S1). This file is the
contract every subtask session implements against. Paths are relative to
`backend/deploy/`. Read it fully before editing; do not change the interfaces below
without the task lead.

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

## Decryption at deploy (secrets never touch disk)

Secret values are decrypted into a bash associative array in memory and handed to
compose **as process environment of a subshell** (`export` inside `( ... )`), never on
a command line (no `env KEY=v`, which shows in `ps`). Compose's shell environment
beats `--env-file`, so the plain env file supplies config and the subshell supplies
secrets. With TLS, the subshell also exports `TLS_DIR=<runtime tls dir>`.

Only commands that create or recreate containers, or need a value, decrypt:
start, deploy (including rollback), rotate, restore (writer restart), backup
(`REDIS_PASSWORD`), smoke (`JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY`), and
provision `--reuse-secrets`. `status`, `stop`, `list`, `history`, `export`,
`endpoint`, `deprovision`, `purge` never decrypt (export/backup redaction uses the
values only if already loaded; export does not need them).

Guard: `tenant_compose_run` refuses `up`, `create`, `run` and `restart` when the
secrets are not loaded (compose would otherwise fall back to the `:-localdev` defaults).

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
tenant_secrets_export                   # export every TENANT_SECRETS key (call only inside a subshell)
tenant_env_plain_secrets FILE           # print secret keys that still have a non-empty active value
tenant_tls_key_encrypt PLAIN OUT        # encrypt a key file (reads via sudo -n cat when not readable)
tenant_runtime_tls_prepare              # decrypt state tls.key.age into the runtime dir; sets TENANT_RUNTIME_TLS_DIR
tenant_runtime_tls_remove               # remove the runtime dir of this tenant (idempotent)
tenant_compose_run ACTION...            # tenant_compose_args + subshell with secrets/TLS_DIR exported, cd DEPLOY_DIR
```

Every temp file/dir the library creates is registered for `tenant_cleanup` (the
existing EXIT trap), so failure paths remove it. Plaintext never goes to a temp file
on disk; the only plaintext file is the runtime TLS key in tmpfs.

## Secret classes and rotation (`tenant.sh rotate <id> <class> [--apply] [--client-release]`)

| Class | Keys | Apply step | Recreated services |
|---|---|---|---|
| `database` | `POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD GAME_DB_URL` | `ALTER ROLE ... PASSWORD` via `docker exec` local socket in `<prefix>-postgres` / `<prefix>-postgres-game` (no password on any argv: pass via `-e` env + `psql` variable / stdin) | nakama, postgres-game-roles, gameserver-dotnet |
| `redis` | `REDIS_PASSWORD` | none | redis, gateway, gameserver-dotnet |
| `token` | `JWT_SECRET JOIN_TOKEN_SECRET` | none (sessions/join tokens issued before are invalid) | nakama, gateway, gameserver-dotnet |
| `nakama` | `NAKAMA_CONSOLE_PASSWORD NAKAMA_HTTP_KEY` | none | nakama |
| `client` | `NAKAMA_SERVER_KEY TRANSPORT_KEY` | requires `--client-release` (clients must ship the new values) | nakama, gameserver-dotnet |
| `unused` | `GRAFANA_ADMIN_PASSWORD` + `MINIO_*` | store only, no restart | none |
| `tls` | `tls.crt` + `tls.key.age` (same SANs as the current cert) | requires `--client-release` (pin changes); new pair via `tls/make-self-signed.sh` | nakama, gateway, gameserver-dotnet |

Flow (apply): lock; refuse legacy plaintext; load secrets; generate new values
(`openssl rand -hex 32`, same validation as provision); for `database` ALTER ROLE
first; write the new store (old store kept as in-memory copy); recreate services via
`tenant_compose_run up -d --no-deps <services>` (`--force-recreate` where config is
unchanged by compose's view, e.g. TLS file content); wait for health (same checks as
deploy: container running, registry heartbeat, `/status`); run the smoketest with the
new values; append `rotated` to the rotation log. Any failure: restore the old store
(and ALTER ROLE back), recreate again, health, append `rolled-back`; exit 1. Dry run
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
- start: refuse legacy; load secrets; `tenant_runtime_tls_prepare`; `tenant_compose_run up -d`;
  on failure remove the runtime TLS dir. stop: `down` then `tenant_runtime_tls_remove`.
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
secret value appears in any file under the state dir, the deploy fixture tree or the
runtime dir after the operation (except the runtime TLS key while "running"), with a
positive control that the same grep finds a planted value.
