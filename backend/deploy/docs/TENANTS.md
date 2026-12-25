# Tenants: one customer = one isolated stack on one host

**Status: spike.** This documents `backend/deploy/tenant/`. It prepares separate
compose identities, port blocks and secrets for customer stacks on a host that
already runs `dev`, `staging` and `production`. Live stack isolation has not been
verified by the offline tests. It is not
wired into CD and has not been load tested. See [Limitations](#limitations).

**Provisioner v0.** `tenant/tenant.sh` is the single entry point and its verbs
match the hosting-platform API operations (see
[OpenAPI mapping](#openapi-mapping)). Docker use is limited and explicit:

- `provision` and `deprovision` never start or stop containers. `provision`
  makes one read-only `docker volume ls` query and `deprovision --apply` one
  read-only `docker ps -a` query. `deprovision --apply` also removes the tenant's
  recorded anonymous volumes (and only those); it removes no named volume.
- `status` runs one read-only `docker compose ... ps --all`.
- `start --apply` and `stop --apply` run `docker compose up -d` and
  `docker compose down`. Without `--apply` they only print the command. `stop`
  never passes `--volumes`. Before `down` it records the tenant's anonymous volumes
  (see [Anonymous volumes](#anonymous-volumes)) and after `down` it removes them.
- `purge` is the only verb that deletes a tenant's data volumes. Without `--apply` it
  is a read-only plan. See [Purge a tenant](#purge-a-tenant).
- `secrets-migrate` runs no Docker. `rotate --apply` recreates the containers of one secret class and, for
  `database`, runs `psql` in the two PostgreSQL containers; without `--apply` it prints its plan only. See
  [Secrets at rest](#secrets-at-rest).
- `deploy --apply` also stops and starts containers: it
  swaps the game server image of one tenant and touches no other service. Without
  `--apply` it only prints its plan and makes no Docker, curl or Go call.
  `history` reads one file and never calls Docker.
- `start --apply` and `provision` run `preflight-isolation.sh` unless
  `TENANT_PREFLIGHT=skip`; that preflight makes read-only `docker ps`,
  `docker inspect` and `docker port` queries when Docker is on PATH.

Backups and restores are standalone commands. `tenant/restore-tenant.sh` plans by
default; `--apply` restores the three stores, temporarily stops the tenant's writers,
reapplies the game-state role and starts the writers again. See [Restore a tenant](#restore-a-tenant).

## Files

| Path | Role |
|------|------|
| `tenant/tenant.sh <verb> ...` | Verb facade: `provision`, `deprovision`, `list`, `status`, `start`, `stop`, `deploy`, `history`, `export`, `purge`, `prune-retired`, `secrets-migrate`, `rotate`, `logs`, `read-analytics-events` |
| `tenant/secrets.sh` | Library sourced by `lib.sh`: age encryption of the secret store and the TLS key, the in-memory secret array, the tmpfs runtime TLS directory and `tenant_compose_run`; sourcing runs nothing. See [Secrets at rest](#secrets-at-rest) |
| `tenant/secrets-migrate.sh (<id> \| --all) [--apply]` | Encrypts the secrets of existing live and retired plaintext tenants; idempotent, dry run by default |
| `tenant/rotate-tenant.sh <id> <class> [--apply] [--client-release]` | Transactional rotation of one secret class with restart, health check, smoketest and rollback; dry run by default |
| `tenant/export-tenant.sh <id> [--dir <export-root>] [--apply] [--json]` | Plain customer data export (both Postgres databases as custom-format and plain dumps, manifest, checksums); see [Customer data export](#customer-data-export) |
| `tenant/provision-tenant.sh <id> [--apply] [--reuse-secrets] [--tls-host <host>]... [--no-tls] [--no-sealed]` | Allocate ports, build the env file, require sealed transport, create the tenant certificate (TLS is the default), add the registry row, print the up command |
| `tenant/deprovision-tenant.sh <id> [--apply [--force]] [--firewall aws-sg]` | Print the down and volume-removal commands; with `--apply`, refuse while containers exist, else remove the row, retire the env file and the certificate directory and remove the tenant's recorded anonymous volumes (named volumes stay); `--firewall aws-sg` also revokes the three public ingress rules |
| `tenant/purge-tenant.sh <id> (--export-manifest <path> \| --waiver <id>) [--apply] [--json]` | Permanent cleanup of a deprovisioned tenant after a verified export or a waiver; see [Purge a tenant](#purge-a-tenant) |
| `tenant/purge-state.py` | Helper of `purge-tenant.sh` (Python 3, stdlib only): verifies the export manifest, builds the plan, writes the purge record, removes the local files; never calls the network |
| `tenant/logs-tenant.sh <id> --since <time> [...]` | Read-only host adapter behind `tenant.sh logs`: validates the id, requires a registered tenant, then runs `logs-redact.py`; takes no lock and writes nothing; when it can, it decrypts the tenant's age secret store into a pipe for redaction (see [Redaction](#redaction)); see [Logs and retention](#logs-and-retention) |
| `tenant/analytics-tenant.sh <id> <after> <count>` | Read-only host adapter behind `tenant.sh read-analytics-events`: validates exactly three arguments, requires a registered tenant, reads `events:analytics` in the stack's Redis container and prints the `cuvara-analytics-read/1` page; no lock, no state write; see [Analytics events export](#analytics-events-export-adr-0004) |
| `tenant/logs-redact.py` | Helper of `logs-tenant.sh` (Python 3, stdlib only): selects the tenant's containers by label, reads `docker logs`, redacts, applies the caps and prints the result |
| `tenant/compose.logs.yml` | Compose overlay added to every tenant command after the base and TLS files: the three `cuvara.tenant.*` labels and the bounded `local` log driver on each service |
| `tenant/deploy-tenant.sh <id> --image <ref> [--apply]` | Swap the tenant's game server image with health check, smoketest, automatic rollback and release history |
| `tenant/backup-tenants.sh [--apply] [--tenant <id>]...` | Back up every registered tenant: meta DB, game-state DB and Redis dumped, age-encrypted and copied off host under a per-tenant prefix, with a failure alert; see [DISASTER-RECOVERY.md, Per-tenant backups](DISASTER-RECOVERY.md#per-tenant-backups) |
| `tenant/restore-tenant.sh <id> (--set <set-id> \| --latest) --identity <file> [--dir <dir>] [--apply] [--force]` | Restore one tenant's offsite set into its registered containers; dry run by default, refuse existing data without `--force` |
| `systemd/rpg-tenant-backup.service`, `rpg-tenant-backup.timer`, `rpg-notify-failure@.service`, `tenant-backup.env.example` | Daily schedule for `backup-tenants.sh` and the failure notifier; installed by the operator |
| `tenant/prune-retired.sh [--apply] [--days N]` | Delete retired env files, encrypted secret stores and TLS directories older than 30 days; leaves an env tombstone; dry run by default; see [Retired env retention](#retired-env-retention) |
| `systemd/rpg-tenant-retired-prune.service`, `rpg-tenant-retired-prune.timer` | Daily `prune-retired.sh --apply` at 05:30 UTC (randomized 10 min); installed by the operator, not enabled by any session |
| `tenant/lib.sh` | Shared helpers (id validation, paths, lock, registry lookup, compose command), sourced by all scripts |
| `tenant/state/history/<id>.tsv` | Release history of the tenant, mode 600, kept after deprovision (gitignored) |
| `tenant/state/tenants.tsv` | Tenant registry (gitignored) |
| `tenant/state/env/<id>.env` | Per-tenant env file, mode 600, **non-secret configuration only** after migration: each secret key is a `# KEY: encrypted in state/secrets/<id>.env.age` comment (gitignored) |
| `tenant/state/secrets/<id>.env.age` | age ciphertext of every tenant secret as `KEY=value` lines, mode 600 (gitignored); see [Secrets at rest](#secrets-at-rest) |
| `tenant/state/retired/<id>.env` | Env file of a deprovisioned tenant, mode 600 (gitignored). Pruned 30 days after deprovision, see [Retired env retention](#retired-env-retention) |
| `tenant/state/retired/<id>.env.pruned` | Tombstone left when the retired env file was pruned, mode 600, no secrets (gitignored): `schema`, `tenant_id`, `retired_at`, `pruned_at`, `days` |
| `tenant/state/retired/<id>.secrets.age` | Secret store of a deprovisioned tenant, mode 600 (gitignored) |
| `tenant/state/history/<id>.secrets.tsv` | Rotation log, mode 600: `time class keys result reason`, key names only, never values; kept after purge |
| `tenant/state/tls/<id>/tls.crt`, `tls.key.age` | Tenant certificate (0644) and age ciphertext of its private key (0600); no plaintext `tls.key` on disk, see [TLS](#tls) (gitignored) |
| `$TENANT_RUNTIME_DIR/<id>/tls/` | Runtime TLS directory in tmpfs (default root per account, `/dev/shm/rpg-mmo-tenants-<uid>`; see [Operator commands](#operator-commands)): `tls.crt` and the decrypted `tls.key` (0400, owner 65532) while the tenant runs; mounted into nakama and gateway as `TLS_DIR` |
| `$TENANT_RUNTIME_DIR/<id>/secrets/` | Operator-owned 0700 tmpfs directory; one 0400 file per secret, owned by uid 65532. Each service receives only its required files through read-only binds with `create_host_path: false` |
| `tenant/compose.runtime-secrets.yml`, `tenant/tenant-secret-entrypoint.sh` | Tenant-only file mounts and startup loaders; Compose >= 2.24.4 is required for `!reset` and `!override` |
| `tenant/state/retired/<id>.tls/` | Certificate directory of a deprovisioned tenant (`tls.crt`, `tls.key.age`), kept so `--reuse-secrets` restores the same pin (gitignored) |
| `tenant/state/volumes/<id>.anonymous` | Ledger of the tenant's anonymous Docker volumes (one 64-hex name per line, mode 600, gitignored); see [Anonymous volumes](#anonymous-volumes) |
| `tenant/state/purged/<id>.json` | Latest purge record of a tenant (mode 600 file in a 0700 directory, gitignored, no secrets); a later lifecycle archives it as `<id>.<UTC>.json`; see [Purge a tenant](#purge-a-tenant) |
| `tenant/watch/<id>.targets` | Watch target file of a started tenant: one `<service> <port> <path>` line per service, mode 0644, no secret (gitignored). The host tenant-watch probe reads this file. See [Decision](#decision-how-a-tenant-is-watched) |
| `tenant/watch/<id>.json` | Prometheus file_sd target groups generated from the same registry, mode 0644; the host-network `tenant-scrape` agent (`monitoring/prometheus-tenant.yaml`) reads this file. Written by `start --apply`, removed by `stop`, `deprovision --apply` and `purge --apply`. |
| `monitoring/tenant-watch.sh` | The host probe that reads the target files; runs as the `tenant-watch` compose service |
| `tenant/state/.lock/` | Lock directory held during `--apply` operations; contains `pid` (informational) |
| `tls/make-self-signed.sh` | Generates the tenant certificate and key; provision calls it |
| `tests/tenant/tenant_test.sh` | Bash tests |
| `tests/tenant/backup_test.sh` | Offline contract tests for `backup-tenants.sh` (fake docker, age and aws) |
| `tests/tenant/restore_test.sh` | Offline restore contracts using the existing offsite, PostgreSQL and Redis helpers with fake docker, age and aws |
| `tests/tenant/deploy_test.sh` | Bash tests for `deploy` and `history`; `tenant_test.sh` runs it as one case |
| `tests/tenant/export_test.sh` | Offline export contracts (fake docker): dry run writes nothing, `--apply` manifest and checksums, no secrets or other tenants, failure exits non-zero; `tenant_test.sh` runs it as one case |
| `tests/tenant/secrets_test.sh` | Offline contracts for encrypted tenants: migration (dry run, idempotence, conflicts), deploy-time decryption and cleanup, runtime directory rules (including the unlink checks before 65532-owned runtime files are removed: caller-owned, no sticky bit, 0700 secrets directory), and that no secret value remains in state, the deploy tree or the runtime directory; `tenant_test.sh` runs it as one case |
| `tests/tenant/rotate_test.sh` | Offline contracts for `rotate`: every class, dry run, `--client-release`, rollback and the rotation log; `tenant_test.sh` runs it as one case |
| `tests/tenant/fake-age.sh` | Stdin/stdout stand-in for `age` and `age-keygen` used by the tenant suites when real `age` is not on PATH |
| `tests/tenant/purge_test.sh` | Offline purge contracts (fake docker): 18 refusal modes, export and waiver happy paths, dry run, failed-removal retry, backup-lock refusal, tenant id `tenant`, reused ids and per-volume statuses, each checking that another tenant and the main stack stay untouched; `tenant_test.sh` runs it as one case |
| `tests/tenant/labels_test.sh` | Offline checks of the overlay: service set, labels, per-service caps, the 24 h retention inequality and the 2888 MiB total, compose argument order; `tenant_test.sh` runs it as one case |
| `tests/tenant/analytics_test.sh` | Offline contracts of `tenant.sh read-analytics-events` with a Docker shim: argument rules, output format, empty stream, trimmed range, 1 MiB cap, fail-closed replies, container selection, no state writes; `tenant_test.sh` runs it as one case |
| `tests/tenant/logs_test.sh` | Offline contracts of `tenant.sh logs` with a Docker shim: arguments, tenant isolation, line and byte caps, redaction, JSON shape; `tenant_test.sh` runs it as one case |

`tenant/state/` is listed in `backend/deploy/.gitignore`. Nothing under it is committed.
`provision-tenant.sh`, `deprovision-tenant.sh` and `deploy-tenant.sh` can still be run directly;
`tenant.sh provision`, `tenant.sh deprovision` and `tenant.sh deploy` `exec` them with the same
arguments. `history` is implemented in `tenant.sh` itself.

## Verbs

Run from `backend/deploy`. Every script exits `0` ok, `1` refused or failed, `2` usage
or invalid id. The tenant id rules are in [Identity derivation](#identity-derivation).

| Verb | Flags | Writes state | Runs Docker | Takes lock | Exit `1` when |
|------|-------|--------------|-------------|------------|---------------|
| `provision <id>` | `--tier starter\|standard` (default `starter`), `--apply`, `--reuse-secrets`, `--tls-host <host>` (repeatable), `--no-tls`, `--no-sealed` | Only with `--apply`: env file, registry row, certificate directory | `docker volume ls`; for the [live port check](#live-host-ports) `docker ps --format {{.Names}}`, `docker port` and `docker inspect` of each container, and `ss -ltun` (all read only) | With `--apply` | Existing state without `--reuse-secrets`; nothing to reuse; stored secret missing; no stored env file; stored certificate or key missing, empty or unreadable on reuse; non-root caller without the `sudo -n chown 65532:65532` right, TLS or not (`sudo -n chown 65532:65532 is not permitted; nothing published`, see [Non-root runner permissions](#non-root-runner-permissions)); no free port block (registry or live); preflight failed; template limits missing or empty; volume check failed under `--apply`; live port check failed under `--apply` (`Cannot check live host ports: docker ps failed or Docker is unavailable`); lock timeout |
| `deprovision <id>` | `--apply`, `--force`, `--firewall aws-sg` | Only with `--apply`: removes row, retires env file and certificate directory, removes the tenant's recorded anonymous volumes and their ledger | `docker ps -a` (read only) with `--apply` unless `--force`; `docker volume inspect` and `docker volume rm` of recorded anonymous volumes only | With `--apply` | Tenant not registered; containers still exist or `docker ps` failed (without `--force`); `state/retired/<id>.tls` already exists; firewall revoke failure with `--firewall aws-sg`; lock timeout |
| `endpoint <id>` | `--host <public-dns-or-ip>` or `--close`, `--apply`, `--firewall aws-sg` | Only with `--apply`: `TENANT_PUBLIC_HOST` and `GAMESERVER_PUBLIC_ADDR` in the env file | No (`aws ec2 *-security-group-ingress` only with `--apply --firewall aws-sg`) | With `--apply` | Tenant not registered; invalid host, group id, CIDR or region; `--firewall aws-sg --apply` without `TENANT_FIREWALL_SG_ID` or without the AWS CLI; an AWS error other than duplicate/not-found (env changes stay); lock timeout |
| `list` | `--json` | No | No | No | Malformed registry row |
| `check` | `--json` | No | `docker inspect` of the platform `tenant-watch` container (read only) | No | The host has one or more registered tenants and the tenant watch is not running (or Docker is unavailable): `Host: NOT READY`. See [Tenant watch readiness](#tenant-watch-readiness) |
| `status <id>` | `--json` | No | `docker compose ps --all` (read only) | No | Tenant not registered; env file unreadable; compose failed or printed malformed output; certificate of a TLS tenant unreadable |
| `start <id>` | `--apply`, `--build-plugin` | No (`--build-plugin --apply` writes `modules/nakama.so`) | `docker compose up -d` only with `--apply`; `docker build` only with `--build-plugin --apply` | With `--apply` | Tenant not registered; env file unreadable; `modules/nakama.so` missing or empty (see [Nakama plugin](#nakama-plugin)); plugin build failed; preflight failed; compose failed; lock timeout |
| `stop <id>` | `--apply` | Only with `--apply`: anonymous volume ledger | With `--apply`: `docker ps -a`, `docker inspect` and `docker volume inspect` (record), `docker compose down`, then `docker volume rm` of the recorded anonymous volumes | With `--apply` | Tenant not registered; env file unreadable; the anonymous volumes could not be recorded (containers retained); compose failed; lock timeout |
| `purge <id>` | `--export-manifest <path>` or `--waiver <id>` (exactly one), `--apply`, `--json` | Only with `--apply`: purge record, then removal of volumes, retired env file and certificate directory, ledger, local backup copies and watch file | `docker ps -a`, `docker volume ls` and `docker volume inspect` (read only); with `--apply` also `docker volume rm` | With `--apply` (and the backup run lock) | See [Purge a tenant](#purge-a-tenant) |
| `prune-retired` | `--apply`, `--days N` | Only with `--apply`: tombstone `state/retired/<id>.env.pruned`, then removes expired `state/retired/<id>.env` files and `<id>.tls` directories | No | With `--apply` | Cannot stat, write the tombstone or remove a retired entry; lock timeout. Exit `2`: bad `--days` or flag |
| `deploy <id> --image <ref>` | `--apply` | Only with `--apply`: `GAMESERVER_IMAGE` in the env file, history file | With `--apply`: image inspect/pull, compose stop/up/ps/exec, container inspect, image rm | With `--apply` | Tenant not registered; env file unreadable; image missing and pull failed; graceful stop failed; TLS configured but `TLS_DIR/tls.crt` missing, `JWT_SECRET` missing or empty in the decrypted secret store, plaintext secrets still in the env file (`secrets-migrate` first), no usable age identity, `TENANT_SMOKETEST_BIN` not an executable file, or `curl` (and `go` without `TENANT_SMOKETEST_BIN`) not on PATH (all aborted before anything stops); health or smoketest failed (rolled back, or rollback failed); lock timeout |
| `history <id>` | `--json` | No | No | No | Never for a valid id (no file prints the header only) |
| `tier <id> --to standard\|starter` | `--apply` | Only with `--apply`: `TENANT_TIER` and the `GAMESERVER_MAP02_*` keys in the env file, and the registry row. It never starts a container on an upgrade | Downgrade only: read-only `/status` probe and `psql` through `docker compose exec -T`; with `--apply` it also stops and removes the `map_02` container | With `--apply` | Tenant not registered; tier mismatch between row and env file; a port of the new block is reserved; the connection budget fails; downgrade refused (see [Standard tier](#standard-tier-two-map-servers)); lock timeout |
| `secrets-migrate <id>` or `--all` | `--apply` | Only with `--apply`: `state/secrets/<id>.env.age` (or the retired store), the env file without secret values, `tls.key.age`; plaintext `tls.key` removed | No | Always (also for the dry run) | No tenant env file; conflicting duplicate or encrypted-versus-plaintext values; no valid age identity or recipient with `--apply`; round trip failed; lock timeout. See [Operator commands](#operator-commands) |
| `rotate <id> <class>` | `--apply`, `--client-release` | Only with `--apply`: the secret store (or `tls.crt` and `tls.key.age`), rotation log | With `--apply`: `docker exec` of `psql` (class `database`), compose `up -d --no-deps --force-recreate` of the class's services, health and smoketest calls | Always | Class not one of the seven, plaintext secrets still present, store missing or incomplete, preflight failed; any step failed (rolled back, or rollback failed); lock timeout. Exit `2` for `client` and `tls` without `--client-release`. See [Rotate a secret class](#rotate-a-secret-class) |
| `export <id>` | `--dir <export-root>`, `--apply`, `--json` | Only with `--apply`: the export directory (0700, files 0600) under the export root | With `--apply`: `docker inspect` and read-only `docker exec` calls to `pg_dump`, `pg_restore --list`, `pg_restore --no-owner --no-privileges -f -` and `psql` (`SHOW server_version`) in the tenant's two Postgres containers | With `--apply` | Tenant not registered; export directory exists; a Postgres container not running or not healthy; a dump failed or is unreadable; lock timeout |
| `logs <id>` | `--since <time>` (required), `--until <time>`, `--service <name>`, `--max-lines N`, `--max-bytes N`, `--json` | No | `docker ps -a`, `docker inspect`, `docker logs` (read only) | No | Tenant not registered or env file unreadable; Docker read failed; a container with a mismatched project, tenant id or service label; Python 3 missing. Invalid arguments exit `2` |
| `read-analytics-events <id> <after> <count>` | None: exactly these three arguments, no flag | No | `docker ps`, `docker inspect` and one `docker exec` of `redis-cli` (read only) in the tenant's Redis container | No | Tenant not registered; no or more than one running Redis container of the tenant; a malformed reply or payload; a timeout; the output would pass 1 MiB with not one entry. Invalid arguments exit `2` |

`--json` is accepted only by `list`, `check`, `status`, `history`, `export`, `purge` and `logs` (`read-analytics-events` takes no flag at all); `--apply` only by `start`, `stop`
(and `provision`/`deprovision`/`deploy`/`endpoint`/`export`/`purge`/`secrets-migrate`/`rotate` through their scripts); `--dir` only by `export`; `--export-manifest` and `--waiver` only by `purge`; `--firewall` only by `endpoint` and `deprovision`; `--build-plugin` only by `start`; `--since`, `--until`, `--service`, `--max-lines` and `--max-bytes` only by `logs`. Any other combination, an unknown
verb or a missing id exits `2` with usage on stderr.

Provision requires sealed gameplay transport by default (`GAMESERVER_SEALED=require`), independently
of TLS. `--no-sealed` writes `off` for local tests only; `--no-tls` does not disable sealing.
Both dry run and apply print `Sealed: require` or `Sealed: off (--no-sealed)` beside the TLS line.
Provision also prints `tenant.sh endpoint <id> --host <public-dns-or-ip> --apply`: run it before starting
the tenant to replace the hostless `GAMESERVER_PUBLIC_ADDR=:<game-udp-port>` with a reachable address.

```bash
# Dry run (default): prints everything, writes nothing
./tenant/tenant.sh provision acme

# Write the env file, certificate and registry row, then start the stack
# (TLS is on by default; add --tls-host <public-ip-or-dns> for a remote client)
./tenant/tenant.sh provision acme --apply
./tenant/tenant.sh start acme            # prints the command only
# On a fresh checkout modules/nakama.so does not exist: build it first (below), or:
./tenant/tenant.sh start acme --build-plugin --apply   # build plugin, preflight, docker compose up -d
./tenant/tenant.sh start acme --apply    # preflight, then docker compose up -d

# Inspect
./tenant/tenant.sh list
./tenant/tenant.sh list --json
./tenant/tenant.sh status acme --json
./tenant/tenant.sh check                 # is the tenant watch running on this host? exit 1 if not

# Teardown: stop first, then deprovision
./tenant/tenant.sh stop acme --apply
./tenant/tenant.sh deprovision acme
./tenant/tenant.sh deprovision acme --apply
./tenant/tenant.sh deprovision acme --apply --force   # skip the container check
TENANT_FIREWALL_SG_ID=<security-group-id> \
  ./tenant/tenant.sh deprovision acme --apply --firewall aws-sg   # also revokes the three rules

# Publish the tenant: plan only (default), then persist the host, then open the three rules
./tenant/tenant.sh endpoint acme --host <public-dns-or-ip>
./tenant/tenant.sh endpoint acme --host <public-dns-or-ip> --apply
TENANT_FIREWALL_SG_ID=<security-group-id> \
  ./tenant/tenant.sh endpoint acme --host <public-dns-or-ip> --apply --firewall aws-sg
./tenant/tenant.sh endpoint acme --close --apply --firewall aws-sg   # unpublish and revoke

# Provision a deprovisioned id again, reusing its stored secrets and certificate
./tenant/tenant.sh provision acme --apply --reuse-secrets

# Local tests only: plaintext stack, no certificate or sealed-session requirement
./tenant/tenant.sh provision acme --apply --no-tls --no-sealed
```

`start` and `stop` print `Run from backend/deploy:` and the exact command, in the same
format as the provisioning output. Without `--apply` they end with
`DRY RUN: nothing executed (re-run with --apply)` and never call Docker. With `--apply`
they take the lock, `start` checks the [Nakama plugin](#nakama-plugin) and runs the isolation preflight with the registered ports (each
aborts with exit `1` on failure; `TENANT_PREFLIGHT=skip` omits the preflight), then the command
runs from `backend/deploy`. Success prints `APPLIED: started <project>` or
`APPLIED: stopped <project>`.

`status` prints `+ <exact command>` on **stderr** before it runs, so `--json` stdout
stays one pure JSON document.

### Nakama plugin

Nakama loads its Go plugin from `backend/deploy/modules/nakama.so`, which compose bind-mounts into
the tenant's Nakama container. The file is a build artifact and is not in git, so a fresh checkout has
none. Without it Nakama starts but registers no RPCs: `gateway_token` answers 404 and no client or
smoketest can log in (#562). Treat the build as an explicit provisioning step, done once per checkout
and again after the Nakama sources change:

```bash
cd backend/deploy
# No make required. Same build as `make plugin`; the Nakama version comes from deploy/Makefile
# (override with NAKAMA_VERSION=<version>).
DOCKER_BUILDKIT=1 docker build -f <dockerfile> --build-arg NAKAMA_VERSION=<version> \
    --target export --output type=local,dest=modules <context>
```

Do not type the placeholders: the plugin check prints the exact command with the `Makefile` defaults filled in
(`CONTEXT`, `DOCKERFILE`, `NAKAMA_VERSION`; read as literal assignments, the Makefile is never evaluated), and so does
`start <id> --build-plugin` without `--apply`.

- `start <id> --apply` **refuses** (exit `1`, `Nakama plugin required; no containers started`) when
  `modules/nakama.so` is missing or empty. It prints the build command and the `--build-plugin` alternative on
  stderr and starts nothing.
- `start <id> --build-plugin --apply` runs that build first, then the check and `up -d`. Without `--apply` it only
  prints the build command. A failed build exits `1` and starts nothing.
- `provision <id> --apply` never builds and never starts containers; it prints a `WARNING` with the same command
  when the plugin is missing, so the operator can build before `start`.
- `TENANT_PLUGIN_CHECK=skip` disables the check. It exists for offline test harnesses that stub Docker; do not
  set it on a live host, where the check protects against a tenant that starts without its RPCs.

### Re-provisioning rule

A tenant id has **existing state** when any of these holds:

- a registry row for `tenant-<id>` in `tenants.tsv`;
- the env file `state/env/<id>.env`;
- a retired env file `state/retired/<id>.env`;
- a certificate directory `state/tls/<id>` or a retired one `state/retired/<id>.tls`;
- Docker volumes labelled `com.docker.compose.project=rpg-t-<id>`;
- an anonymous volume ledger `state/volumes/<id>.anonymous` (see [Anonymous volumes](#anonymous-volumes)).

A completed [purge](#purge-a-tenant) removes all of these, and writes the purge record `state/purged/<id>.json`.

`provision` of an id with existing state **refuses with exit 1** and names what exists and
the flag. Reason: a new provision would generate new secrets, but the old Postgres and
Nakama volumes still hold the old passwords, so the stack could not log in. Secrets are
never regenerated silently.

`--reuse-secrets` is the explicit opt-in:

- Stored secrets come from the encrypted store `state/secrets/<id>.env.age`, else
  `state/retired/<id>.secrets.age`; the env file (live, else retired) supplies the non-secret configuration.
  Every key in the secret list (see [Env file and secrets](#env-file-and-secrets)) is copied verbatim into a
  new store, so `--apply` needs a valid age identity. A tenant whose stored env file still has plaintext
  secrets is refused: run `secrets-migrate` first.
- With the flag but no existing state, it refuses ("nothing to reuse").
- With the flag but only volumes and no stored env file, it refuses; restore the env file
  or [purge](#purge-a-tenant) the tenant. It never generates.
- If a secret key is missing or empty in the stored file, it refuses.
- Port block: if the registry row still exists, its ports are kept and no second row is
  appended (only the env file is rewritten). Without a row, the ports in the stored file
  are kept when all 18 form a free block against `environments.tsv`, the registry and
  the reserved list, and no port of it is [held on this host](#live-host-ports) by anything
  other than the tenant's own compose project; otherwise the lowest free block is allocated
  (the plan says `Live port check: stored block <base> not reused (port <p> held on this host)`
  when the live check moved it).
- `GAME_DB_URL` and `GAMESERVER_PUBLIC_ADDR` are recomputed from the chosen ports and the
  reused password. If `TENANT_PUBLIC_HOST` is present in the live or retired env file, it is
  kept and the game address becomes `<stored-host>:<chosen-base+2>`, even if the block moves.
  Without a stored host, the game address remains `:<chosen-base+2>`.
- `TENANT_FIREWALL_APPLIED`, `TENANT_FIREWALL_APPLIED_CIDR`, `TENANT_FIREWALL_APPLIED_SG_ID`
  and `TENANT_FIREWALL_APPLIED_REGION` are copied when present, from the same live or retired
  file. Provision does not call AWS. Its plan shows the reused host and game address and
  prints `<reused>` for the firewall record, without its values. Limits and other template
  lines are regenerated from the template.
- `GAMESERVER_SEALED` keeps its stored value (live or retired); if absent it defaults to `require`.
  An explicit `--no-sealed` overrides the stored value with `off` for local tests only.
- Output says `Secrets: reused from <relative path>` (otherwise `Secrets: generated`). Secret
  values are never printed; both modes print `<reused>` or `<random>`.
- With TLS on, the stored `tls.crt` and `tls.key.age` (live directory, else the retired one) are reused byte for byte; see [TLS](#tls). A plaintext `tls.key` there is refused (`secrets-migrate` first).
- Under `--apply`, a retired env file and a retired secret store are removed once the live ones are written.

All checks run inside the lock under `--apply`. The volume check needs Docker: in a dry
run a missing Docker or a failed `docker volume ls` prints a `WARNING` and continues;
under `--apply` it refuses with exit `1`, because old volumes cannot be ruled out. Set
`TENANT_VOLUME_CHECK=skip` to bypass the check explicitly (the tests do).

### Retired env files

`deprovision --apply` removes the registry row and **moves** the env file to
`state/retired/<id>.env` (mode 600, directory created with umask 077, an older retired file
is replaced). A TLS tenant's `state/tls/<id>` directory moves to `state/retired/<id>.tls` in the same step
(refused when that target already exists). Named volumes and (with `--force`) containers are
unchanged; the tenant's recorded anonymous volumes are removed (see below). It prints
`APPLIED: removed tenant registry row; env file retired to state/retired/<id>.env; containers and named volumes retained; recorded anonymous volume cleanup attempted`.
A dry run prints that the env file would be retired and lists the recorded anonymous volumes it
would remove (from the ledger only, no Docker call).

The retired file keeps the tenant's secrets on the host so the named volumes stay usable with
`provision --reuse-secrets`. To remove a tenant for good, use [`purge`](#purge-a-tenant).
Do not run the printed `down --volumes` command and delete files by hand.

The env file and certificate directory mtime are their retirement times: `deprovision --apply` runs
`touch` on each retired entry after the move (a move keeps the old mtime), so the 30-day window below
starts at deprovision.
`provision --reuse-secrets` removes an env file from `state/retired/` once its secrets live in the
active env file, and a fresh `provision --apply` of the same id removes a stale tombstone.

### Retired env retention

A deprovisioned tenant's env file, encrypted secret store and TLS certificate directory are retained for
30 days (StudioHub `docs/retention.md`, class `retired_env_files`); after that, the env file, its
`state/retired/<id>.secrets.age` ciphertext, and its retired certificate directory are deleted.
`tenant.sh prune-retired` does this:

```bash
tenant/tenant.sh prune-retired                  # dry run (default): lists, changes nothing, takes no lock
tenant/tenant.sh prune-retired --apply          # tombstone env files, then delete expired env files, stores and TLS dirs
tenant/tenant.sh prune-retired --days 45        # other window (also env TENANT_RETIRED_ENV_DAYS); integer >= 1
```

- **Scope.** Regular files `state/retired/<id>.env`, `state/retired/<id>.secrets.age` and real
  directories `state/retired/<id>.tls/` with a valid tenant id. An env file and its encrypted store
  are one retention unit. Symlinks, other file types and invalid ids are skipped and reported, never
  followed. Volumes, local backups, the registry and off-host sets are never touched.
- **Age.** An env and its store use the env file's `now - max(mtime, ctime)` age; deprovision touches
  that env file at retirement. A store with no env uses its own `now - max(mtime, ctime)` age. ctime
  only moves forward, so an old entry without the deprovision `touch` is never pruned earlier than 30
  days after its retirement.
- **Pruned only when** the age is greater than the window, the id has no row in `state/tenants.tsv`,
  and no active env file exists; TLS directories also require no active `state/tls/<id>` directory.
  Otherwise the entry is skipped with a reason: `registered`, `active env`, `active tenant` or
  `too young: restorable until <UTC date>`.
- **Output.** One line per entry, `would prune|pruned|skip (<reason>): state/retired/<id>.env|<id>.secrets.age|<id>.tls
  (retired <UTC>, age <d>d)`. A paired store is listed with its env file. The output is followed by
  `retired encrypted secret stores: ...`, `retired env files: ...` and `retired TLS directories: ...`
  summary lines. File contents and key material are never printed. Exit `0`
  also when nothing is to be pruned or `state/retired` does not exist; `1` failure; `2` usage.
- **Tombstone.** Before deleting, `--apply` writes `state/retired/<id>.env.pruned` (mode 600,
  temp file plus move) with `schema=rpg-mmo.retired-env-pruned/1`, `tenant_id`, `retired_at`,
  `pruned_at`, `days` and `secrets_store_pruned=1|0`, and no secret. If the tombstone cannot be
  written, the env file and its encrypted store stay.
- **Lock.** `--apply` takes the tenant state lock, like `deprovision` and `purge`, so it never
  races them or `provision`.
- **After pruning.** `provision --reuse-secrets` for that id refuses and names the env tombstone: the
  secrets that opened the retained named volumes are gone. The encrypted store is pruned with the env
  file, so TLS and env entries are evaluated
  independently, so if the certificate directory is pruned while its env file remains, secret reuse
  cannot restore the original pin; `provision --reuse-secrets` refuses the incomplete TLS pair.
  Purge proof still comes from the env tombstone after the env file is pruned. Deprovision keeps those volumes, so a
  plain `provision` also refuses ("Docker volumes for rpg-t-<id>") until `purge` removes them;
  after `purge`, a plain `provision` creates new secrets and removes the tombstone. A tenant retired
  less than 30 days ago keeps its env file and restores as before.

Install the daily timer on the host (operator step; no session enables it):

```bash
cd backend/deploy
sudo install -m 644 systemd/rpg-tenant-retired-prune.{service,timer} /etc/systemd/system/
pwd -P # run from backend/deploy; copy this absolute path for the drop-in
sudo systemctl edit rpg-tenant-retired-prune.service
```

In the editor, add this drop-in (replace the placeholder with the `pwd -P` output;
preserve any existing overrides):

```ini
[Service]
Environment="RPG_DEPLOY_DIR=<absolute deploy dir from pwd -P>"
```

Keep `RPG_DEPLOY_DIR` out of `/etc/rpg-mmo/tenant-backup.env`. Reload and inspect the effective
configuration before enabling the timer:

```bash
sudo systemctl daemon-reload
systemctl show rpg-tenant-retired-prune.service -p Environment -p DropInPaths
sudo systemctl enable --now rpg-tenant-retired-prune.timer
systemctl list-timers rpg-tenant-retired-prune.timer
```

Run these commands from the actual `backend/deploy` checkout and set the drop-in value to the
`pwd -P` output. Confirm `systemctl show` reports the intended `RPG_DEPLOY_DIR` and a drop-in path
before enabling the timer. Keep `RPG_DEPLOY_DIR` out of `/etc/rpg-mmo/tenant-backup.env`, where an
environment-file value could override the drop-in. The service reads that file when present (for
`TENANT_STATE_DIR`), runs from `RPG_DEPLOY_DIR` (default `/opt/rpg-mmo/deploy`) and notifies through
`rpg-notify-failure@%n.service` on failure. Run the dry run by hand first.

### Anonymous volumes

Some images declare a `VOLUME` that the compose file does not name. Docker then creates an
anonymous volume (a 64-hex-digit name, label `com.docker.volume.anonymous`, no Compose
project label). `compose down` without `--volumes` leaves it behind, and no label ties it to
the tenant (#594). `stop`, `start` and `deprovision` therefore keep a ledger:

- **Record.** `stop --apply` (before `down`), `start --apply` (after `up`) and
  `deprovision --apply --force` (while containers still exist) inspect the containers of that
  compose project `rpg-t-<id>` and append the anonymous volumes they mount to
  `state/volumes/<id>.anonymous` (mode 600, directory umask 077). A volume is recorded only
  when it is mounted by a container of that project, its name is 64 hex digits and its
  labels show it anonymous with no Compose project. Ownership is never inferred from a global
  volume listing. If recording fails, `stop` aborts before `down` with `Cannot record tenant
  anonymous volumes; containers retained`.
- **Remove.** `stop --apply` (after `down`), `deprovision --apply` and `purge --apply` remove
  the ledger's volumes with `docker volume rm`. Before each removal the labels are checked
  again; a volume that is no longer anonymous-only is left untouched. A volume Docker reports as
  absent is dropped from the ledger; a volume that cannot be removed (for example, still in
  use) keeps its ledger entry and prints a `WARNING`, so a later `deprovision` or `purge` retries it.
- **Scope.** Only names in that tenant's ledger are removed. Another tenant's volumes, the main
  stack's volumes and named volumes are never touched.
- Dry runs of `stop` and `deprovision` print `Remove recorded anonymous volume: <name>` per
  ledger entry and change nothing.

Tenants stopped or deprovisioned before this change have no ledger; their old anonymous volumes
cannot be identified and stay. Find them by hand (`docker volume ls --filter dangling=true`)
and review each before removing.

### Purge a tenant

`tenant.sh purge` permanently removes everything a deprovisioned tenant left on this host,
after the customer data has been exported or the owner has waived the export. It implements
hosting-platform ADR 0001 section 5 (rental backlog 9.7). **It deletes the tenant databases and
cannot be undone.**

```bash
tenant/tenant.sh purge <id> --export-manifest <export-dir>/manifest.json   # dry run (default)
tenant/tenant.sh purge <id> --export-manifest <export-dir>/manifest.json --apply
tenant/tenant.sh purge <id> --waiver <waiver-id> --apply
tenant/tenant.sh purge <id> --waiver <waiver-id> --json   # one JSON object on stdout
```

**Proof (exactly one is required).**

- `--export-manifest <path>`: the `manifest.json` of an export of **this** tenant (see
  [Customer data export](#customer-data-export)). Purge verifies, with no network access: schema
  `rpg-mmo.tenant-export/1`; `tenant_id` equals the purged id; exactly the four files `meta.dump`,
  `meta.sql`, `gamestate.dump`, `gamestate.sql`; `SHA256SUMS` in the same directory lists them and
  `manifest.json` with no duplicate or extra entry; each file exists, is not a symlink, has the
  recorded size and its sha256 equals both the manifest and `SHA256SUMS`; the manifest's own sha256
  equals its `SHA256SUMS` line. The export is not deleted by purge; delete it by the
  [export procedure](#operator-procedure).
- `--waiver <id>`: an opaque reference to the owner's decision to waive the export (a ticket or
  decision id; 1-128 characters from `A-Za-z0-9._:-`, first character alphanumeric). Purge records
  it verbatim and does not check it; the operator is responsible that it exists.

**Preconditions (all refuse with exit 1 and change nothing).**

- The tenant is deprovisioned: no registry row, no `state/env/<id>.env`, no `state/tls/<id>`.
- Retired state proves the tenant existed (a retired env file or its tombstone `<id>.env.pruned`, a certificate directory, an
  anonymous ledger or an earlier incomplete purge record). An unknown id is refused.
- No container of project `rpg-t-<id>` exists, running **or stopped**; Docker must answer.
- Every named volume labelled `com.docker.compose.project=rpg-t-<id>` really belongs to that
  project, and every ledger entry is still anonymous-only (or already gone).
- The proof verifies, and the tenant has not already been purged in this lifecycle.
- With `--apply`: `flock` is available and no `backup-tenants.sh` run holds the backup lock.
  The plan is rebuilt after the lock is taken.

**What `--apply` removes (this host only).**

| Item | Detail |
|------|--------|
| Named volumes | Every volume labelled with project `rpg-t-<id>` (`docker volume rm`) |
| Anonymous volumes | The ledger's volumes, and the ledger `state/volumes/<id>.anonymous` |
| Retired state | `state/retired/<id>.env`, its tombstone `state/retired/<id>.env.pruned`, `state/retired/<id>.secrets.age` and `state/retired/<id>.tls/` (with `tls.key.age`) |
| Runtime directory | `$TENANT_RUNTIME_DIR/<id>` (the tmpfs TLS key and secret files), if present; with `TENANT_RUNTIME_DIR` unset also the legacy `/dev/shm/rpg-mmo-tenants/<id>` when that shared root is owned by the caller |
| Registry row | Already removed by `deprovision`; the plan reports it as `absent` and purge refuses if it reappears |
| Local backup copies | `<TENANT_BACKUP_ROOT>/<id>/` (default `/var/backups/rpg-mmo-tenants`) and this tenant's rows in the shared run manifests `<root>/runs/*.tsv`; the header and other tenants' rows stay, including when the tenant id is `tenant` |
| Watch files | `tenant/watch/<id>.targets` and `tenant/watch/<id>.json` (`TENANT_WATCH_DIR`), if present |

**What it keeps.** Release history `state/history/<id>.tsv`: it holds image references and never env contents, so it carries no secret and is retained as the tenant's deploy trail. The rotation log `state/history/<id>.secrets.tsv` is retained for the same reason: key names and results only, no values. Off-host sets also carry the encrypted secret store (`secrets/<id>.env.age`, `secrets/tls.key.age`); like the dumps they stay until the bucket lifecycle expires them, and the recovery key still opens them until then.
**Off-host backup sets are not deleted**: the backup role has no delete permission (see
[DISASTER-RECOVERY.md, Variant B](DISASTER-RECOVERY.md#variant-b-no-delete-role-retention-by-bucket-lifecycle-aws-s3)).
They expire by the bucket lifecycle (current versions after 35 days, noncurrent versions 7 days
later). The purge record lists each set id found in this tenant's local run manifests with an
**estimate** of when it becomes eligible (set timestamp plus 36 days to the next UTC midnight, then 7
more days). The estimate is not evidence of deletion: S3 runs lifecycle asynchronously, objects may be
newer than the set id, and remote inventory is not queried. Tell the customer that encrypted copies
remain until then, and check the bucket if a proof of deletion is required. Sets that no local
manifest names are not listed.

**Purge record.** Before the first volume is removed, `--apply` writes
`state/purged/<id>.json` with state `incomplete`; it becomes `purged` when the local cleanup is
done. The file (mode 600, no secrets, env values or paths of secrets) holds schema
`rpg-mmo.tenant-purge/1`, tenant id, UTC time, the proof (export manifest path and sha256, or the waiver
id), volume names and local paths with their status, the backup run manifests edited, the off-host
sets with their expiry estimates, the off-host policy and the retained release history. The record is the
only trace that remains; keep the waiver or export reference resolvable in your ticket. Each volume
is recorded as `removed` after successful deletion or `absent` when inspect confirms it was already
gone; results are persisted after each volume so interrupted cleanup retains its evidence.

**Failure and retry.** If a step fails after the record is written, purge exits 1 and says it is
incomplete; the record stays `incomplete` and the retired state stays in place. Fix the cause
(for example, a volume still in use) and run the same command again: the inventory of the
interrupted attempt is kept. A tenant whose record is `purged` is refused unless a later
provision/deprovision cycle has created new retired state for the same id. In that case, the new
purge archives the completed record as `state/purged/<id>.<UTC>.json` before writing its new
incomplete record; dry runs leave the previous record untouched. The new record inventories only
the new lifecycle's backups, without inheriting the archived lifecycle's off-host sets.

`--json` prints the record as the last stdout line; the dry run prints the plan with
`state: planned`. Without `--json` the first line is `APPLIED` or `DRY RUN: nothing changed
(re-run with --apply)`, followed by the same JSON, indented. `purge` requires `python3` on the host (every run) and `flock` (`--apply` only), and refuses while a `backup-tenants.sh` run holds the backup-root lock.
Tests: `tests/tenant/purge_test.sh`; the live drill is
[`docs/drills/2026-12-15-tenant-purge.md`](drills/2026-12-15-tenant-purge.md).

### Concurrency and the lock

`--apply` operations (provision, deprovision, start, stop, deploy) serialize on the
`tenant/state/.lock` directory. Registry read, port-block allocation and publish all
happen while it is held, so two concurrent `provision --apply` runs get distinct port
blocks. A waiting run retries every 0.2 s for up to `TENANT_LOCK_TIMEOUT` seconds (default
`30`, integer `>= 0`; `0` fails at once), then exits `1` with
`State is locked by another operation`. The holder writes its PID to `.lock/pid`
(informational only). A crash can leave a stale `.lock`; inspect it, then remove it by
hand. Dry runs and read-only verbs (`list`, `status`, `history`) take no lock.

### Teardown order

If the tenant's data matters, back it up **first**, using the configured service from
[PILOT-ONBOARDING.md step 5](PILOT-ONBOARDING.md#52-first-backup-set-on-demand):

```bash
sudo systemctl start rpg-tenant-backup.service
systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus
```

The configured unit loads `/etc/rpg-mmo/tenant-backup.env` and backs up **every registered tenant**;
it does not accept a tenant filter. Verify its checkout-path drop-ins as in step 5.1 first.
The unit reads the registry of its own checkout. It also reads the runner tree's registry (tenants the control plane
provisions) when `TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy` is set in `/etc/rpg-mmo/tenant-backup.env`, an
operator step; each such tenant is backed up with the runner tree's state dir and age identity
(`TENANT_PLATFORM_SECRETS_IDENTITY` overrides the default). Verify with the dry run
`TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy bash tenant/backup-tenants.sh --tenant <id>`, which prints `tree platform`.
Expect `Result=success` and `ExecMainStatus=0`, then inspect the journal and run manifest to confirm
the tenant reports `success` and an off-host set id. A bare `bash tenant/backup-tenants.sh --apply`
does not load the root-only environment file. Neither `stop`, the printed `down --volumes` command, `deprovision` nor `purge` takes a backup. `purge` requires a verified export or a waiver, but once
the volumes are removed the data is gone.

Run `tenant.sh stop <id> --apply` (or the printed `down` command; do not use `down --volumes`, `purge` removes volumes with proof and a record),
**before** `deprovision-tenant.sh --apply`. If the tenant was published with `--firewall aws-sg`,
pass the same flag to `deprovision --apply` (it uses the recorded firewall configuration), or run
`endpoint <id> --close --apply --firewall aws-sg` first: it closes the three rules before the
tenant state is retired. Those commands read the env file, and
`--apply` retires it from `state/env/`. After that the printed
commands no longer find it at the path they use. To address the containers of a
retired tenant, run compose by hand with `--env-file tenant/state/retired/<id>.env`.

`--apply` therefore checks first. It runs one read-only
`docker ps -a --filter label=com.docker.compose.project=rpg-t-<id>`. If any
container exists, or `docker` fails, it exits 1 and changes nothing. `--force` skips
that refusal and prints a warning; use it only when the containers are already
handled or Docker is unavailable. A dry run does not call Docker.

## Public endpoint and firewall

`tenant.sh endpoint <id>` gives a tenant a public address and plans the matching cloud
firewall change. It is the data-plane side of K2 2.6.

Of the 18 ports in a block, exactly three are public:

| Block index | Service | Protocol | Status field |
|-------------|---------|----------|--------------|
| 0 | gateway | TCP | `gateway_tcp` |
| 2 | game server | UDP (KCP) | `game_udp` |
| 8 | Nakama HTTP(S) | TCP | `nakama_http` |

The other 15 ports (databases, Redis, Nakama gRPC and console, every metrics port and the
unused monitoring and storage ports) are never opened. The rules are one port each, never a
range, because a range such as the whole block would expose Postgres, Redis and the Nakama
console. The three indices are fixed in `lib.sh` (`TENANT_ENDPOINT_INDICES`); the ports
are read from the tenant's registry row, so the rule set follows the block for any slot.

**The host is never committed.** It is an operator input (`--host <public-dns-or-ip>`, a DNS
name or an IPv4 address) and lives only in the tenant env file under `state/`, which is not
tracked. No script, test or doc holds an address or a security group id.

### Behaviour

- **Default: plan only.** Without `--apply` the command prints the lines it would write
  (`TENANT_PUBLIC_HOST=<host>`, `GAMESERVER_PUBLIC_ADDR=<host>:<udp-port>`), the three
  rules and the exact `aws ec2 authorize-security-group-ingress` commands, then
  `DRY RUN: nothing written (re-run with --apply)`. It writes nothing and calls no cloud API.
- **`--apply`** takes the lock and writes `TENANT_PUBLIC_HOST` and `GAMESERVER_PUBLIC_ADDR` in the
  env file. The cloud is still untouched.
- **`--apply --firewall aws-sg`** also runs the three AWS commands. This is the only way the
  cloud changes. It needs the AWS CLI on `PATH` (`TENANT_AWS_BIN` overrides) and
  `TENANT_FIREWALL_SG_ID`; both are checked before any write.
- **Configuration** (operator environment, never committed): `TENANT_FIREWALL_SG_ID` (the security group id),
  `TENANT_FIREWALL_CIDR` (source range, default `0.0.0.0/0`; narrow it for a private pilot) and
  `TENANT_FIREWALL_REGION` (passed as `--region` when set; only lowercase letters, digits
  and hyphens, matching `^[a-z0-9-]+$`). A malformed region exits `2`; a malformed group
  id or CIDR exits `1`, before any write or AWS call.
- **Recorded firewall state:** an authorize apply saves `TENANT_FIREWALL_APPLIED=aws-sg`,
  `TENANT_FIREWALL_APPLIED_CIDR`, `TENANT_FIREWALL_APPLIED_SG_ID` and, when set,
  `TENANT_FIREWALL_APPLIED_REGION` in the host-local, gitignored tenant env file. The
  configuration is saved before AWS runs so partial authorization can also be recovered.
  Reapplying with a different `TENANT_FIREWALL_CIDR`, `TENANT_FIREWALL_SG_ID` or
  `TENANT_FIREWALL_REGION` exits `1` before any env write or AWS call. The error names
  the differing variables without their values. Run
  `tenant.sh endpoint <id> --close --apply --firewall aws-sg` first, then apply the
  new configuration. Reapplying the same configuration remains idempotent and may
  change `--host`. Applying without `--firewall` preserves the recorded keys.
  Close and deprovision revoke using that record, including the default region when no
  region was recorded. A differing environment value produces a note naming the key
  without its value; the record wins. Plans replace recorded group ids and CIDRs with
  `<recorded-security-group-id>` and `<recorded-source-cidr>`; execution uses the stored values.
  Without a record, the operator environment supplies the configuration. A successful
  `endpoint --close --apply --firewall aws-sg` removes all recorded keys. Successful
  `deprovision --apply --firewall aws-sg` also clears them before retiring the env file,
  so a later `provision --reuse-secrets` cannot restore an already revoked record.
- **Idempotent.** AWS `InvalidPermission.Duplicate` (authorize) and `InvalidPermission.NotFound`
  (revoke) count as already done. Any other AWS error exits `1` with the env changes kept;
  re-run the same command.
- **Restart needed.** The running game server keeps its old `GAMESERVER_PUBLIC_ADDR`. Run
  `tenant.sh stop <id> --apply` and `start <id> --apply`, or `deploy`, to advertise the new one.
- **Close:** `endpoint <id> --close [--apply] [--firewall aws-sg]` unsets `TENANT_PUBLIC_HOST`,
  sets `GAMESERVER_PUBLIC_ADDR` back to `:<udp-port>` and revokes the same three rules.
- **Deprovision** with `--apply --firewall aws-sg` revokes the same three rules before it
  removes any local state. A revoke failure exits `1` and keeps the tenant state, so the
  command can be re-run. Without `--firewall` the rules stay: `deprovision` prints the revoke
  plan, but never touches the cloud on its own. If applied rules are recorded,
  `deprovision --apply` without `--firewall` also warns on stderr that the three rules
  stay open and prints the close command. After retirement, use the three printed
  AWS revoke commands directly, replacing the placeholders with the private recorded
  values from the retired env file; the endpoint verb needs the active registry row. The
  retired env keeps the applied record when firewall revocation was omitted, and
  `provision --reuse-secrets` restores it for later teardown.

`status <id>` shows the result (see [`status`](#status)).

## Restore a tenant

Use this on the same host or a replacement host. On a new host, install the stack
per [RUNBOOK-CLOUD-VM.md](RUNBOOK-CLOUD-VM.md), including Docker Compose, the built
Nakama plugin, `age` 1.3+, AWS CLI v2 and `sha256sum`. Configure get/list access to
the backup bucket through an instance role, AWS profile or child environment.
Provision **the same tenant id** as the source: the id selects its offsite prefix;
the receiving registry's `name_prefix` selects its three containers. Ports and
compose project names may differ between hosts. To restore into a different tenant
id, see [Restore into a different tenant id](#restore-into-a-different-tenant-id).

The tenant compose files have no `build:` section. On a fresh host `tenant.sh start`
fails with `pull access denied for rpg-mmo/gateway` until the gateway and game server
images exist locally. Build them first from `backend/` with the two `docker build`
commands that `deploy/stack.sh` runs (`docker build -f deploy/docker/Dockerfile.gateway
-t rpg-mmo/gateway:dev .` and `docker build -f deploy/docker/Dockerfile.gameserver-dotnet
-t rpg-mmo/gameserver-dotnet:dev .`), using the same tags the tenant env file names.

If the smoke test below runs sealed, the tenant env file needs `GAMESERVER_SEALED=require`
**before** `tenant.sh start`. `provision` writes it by default (unless `--no-sealed`), and
`--reuse-secrets` keeps the value of the reused env file. Compose defaults it to `off`, so
check the line in `tenant/state/env/<id>.env` and restart the tenant if you change it while
it runs.

The reuse step below also keeps `TENANT_PUBLIC_HOST` and the applied-firewall record from
the live env file, else the retired file, and rebuilds `GAMESERVER_PUBLIC_ADDR` with that
host and the allocated game port. It does not authorize ingress. A successful earlier
deprovision with `--firewall aws-sg` has cleared the record; publish the endpoint again
with `endpoint --apply --firewall aws-sg` when ingress is needed after that restore.

```bash
cd backend/deploy
id=acme
# Reuse only when a live or retired tenant env file actually exists here.
# Use the matching paths under TENANT_STATE_DIR when overriding that directory.
if [[ -f tenant/state/env/$id.env || -f tenant/state/retired/$id.env ]]; then
    bash tenant/tenant.sh provision "$id" --reuse-secrets --apply
else
    bash tenant/tenant.sh provision "$id" --apply
fi
bash tenant/tenant.sh start "$id" --apply
bash tenant/tenant.sh status "$id"       # wait for healthy data services

export TENANT_OFFSITE_S3_BASE='s3://<bucket>/<tenant-backup-prefix>'
# Bring the offline age identity to a private tmpfs directory, mode 0600.
identity=/dev/shm/tenant-recovery/identity.txt
restore_dir=/dev/shm/tenant-recovery/set
set_id='<YYYYMMDDTHHMMSSZ>'               # or replace --set "$set_id" with --latest
bash tenant/restore-tenant.sh "$id" --set "$set_id" --identity "$identity" --dir "$restore_dir"
bash tenant/restore-tenant.sh "$id" --set "$set_id" --identity "$identity" --dir "$restore_dir" --apply
bash tenant/tenant.sh status "$id"
```

The default dry run validates the id, registry/env file, set-id format, S3 base and
identity path, then prints the plan. It makes **no Docker, S3 or age calls and writes
nothing**, including no download or decryption. Apply takes the tenant state lock,
requires `<name_prefix>-postgres`, `<name_prefix>-postgres-game` and
`<name_prefix>-redis` running and healthy, and checks existing data **before** making
a work directory, downloading or stopping writers. It exits `1` if any check fails
or it finds player rows in `public.player_states`, Nakama users other than the system
user, or non-bootstrap Redis keys. Bad usage/set-id format exits `2`.

Nakama's [initial migration at v3.40.0](https://github.com/heroiclabs/nakama/blob/v3.40.0/migrate/sql/20180103142001_initial_schema.sql)
inserts the system user with id `00000000-0000-0000-0000-000000000000`; that row is
excluded, so a freshly migrated meta database passes. Fresh running Redis contains
`servers:id:*` hashes with TTLs, `servers:map:*` set indexes, and empty `events:*`
streams created by subscriptions. The guard allows these registry structures and
virgin event streams (length zero, last-generated-id `0-0`); every other key is
protected as data. Counts print the total Redis `DBSIZE` as well as protected keys.
This guard detects these stores' player/user/key data; it is not a full database
emptiness or application-consistency proof. To deliberately replace an existing
tenant, back it up first, review the selected set, then add **`--force --apply`**.
Force does not bypass health, checksum or complete-set checks.

Apply calls `db/offsite-restore.sh` **without `--yes`** to download, verify every
ciphertext and decrypt, then requires all three plaintext stores before stopping
`gateway`, `gameserver-dotnet` and `nakama`. It checks data again after their final
saves, runs `db/restore.sh` for meta then gamestate, and `db/redis-restore.sh --mode
live --yes` for Redis. These are the existing dump, crypto and S3 implementations.
The wrapper passes users and passwords through child environments; its Docker shim
retains the non-secret database argument (`-d`) required by `pg_restore` and authenticates
the live Redis verification without sending its password to the passwordless seed container.
Logs mask secret values and retain non-secret database names such as `game` and
`gamestate`. The wrapper prints exact player/user/key counts, reruns
`postgres-game-roles` with this host's app password, and restarts the writers.

If the second data check refuses because stopping writers flushed new data, no
store is restored and the wrapper restarts the writers before exiting nonzero.
If that restart fails, it prints the exact tenant start command to retry.

If a helper fails after the writers stop, they **remain stopped** and the command
exits nonzero; it does not report completion or automatically resume a partial
restore. If a partial restart fails it attempts to stop writers again, reporting
when that stop also fails. Repair or retry with `--force` as appropriate. After manual recovery,
reapply `postgres-game-roles` and restart the writers using the tenant compose
command and env file. The lock is released on success or failure; it serializes
tenant lifecycle operations, while backup runs and external writers remain an
operator responsibility. Pause the tenant backup timer/manual runs and external
database clients for the recovery window.

After Redis restore, allow roughly 5 seconds for game servers to re-register;
verify each live `servers:id:*` key has TTL 1..15 seconds (map indexes have no TTL),
as in [DISASTER-RECOVERY.md, After any Redis restore](DISASTER-RECOVERY.md#after-any-redis-restore--the-step-people-forget).
Clients re-authenticate. Then run the smoke test with this tenant's secrets,
allocated ports, TLS pins and loopback database connection; the following uses the
generated URI-safe app password and current schema version 4. The four secrets
(`JWT_SECRET`, `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY`, `POSTGRES_GAME_APP_PASSWORD`)
come from the age-encrypted store through `tenant_secrets_load` and
`tenant_secret_get`; `tenant_env_get` reads only non-secret keys from the env file.
`tenant_secrets_load` decrypts with the deploy account's age identity
(`$TENANT_SECRETS_IDENTITY`, default `~/.config/rpg-mmo/tenant-secrets/identity`):
it must be a regular file (not a symlink) owned by the caller, with no group or
other permissions (for example mode 0600), outside `DEPLOY_DIR` and the tenant state
directory, with `age` and `age-keygen` on `PATH`. `tenant_setup` installs the EXIT
trap that removes the temporary recipient file. Run the snippet as the
account that provisioned the tenant. Do not add `set -x` and do not pass a secret in
argv:

```bash
(
    set +x
    source tenant/lib.sh
    tenant_setup "$id"
    require_row
    # Secrets live only in the age-encrypted store, not in the env file.
    tenant_secrets_load
    for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY; do
        value=$(tenant_secret_get "$key") || value=''
        export "$key=$value"
    done
    export GAME_DB_URL="postgres://$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_APP_USER):$(tenant_secret_get POSTGRES_GAME_APP_PASSWORD)@127.0.0.1:${ROW_PORTS[5]}/$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_DB)?sslmode=disable"
    scheme=http; pins=()
    tls_dir=$(tenant_env_get "$ENV_FILE" TLS_DIR) || tls_dir=''
    if [[ -n $tls_dir ]]; then
        [[ $tls_dir == /* ]] || tls_dir=$DEPLOY_DIR/$tls_dir
        scheme=https
        pins=(-nakama-tls-cert "$tls_dir/tls.crt" -gateway-tls-cert "$tls_dir/tls.crt")
    fi
    map_id=$(tenant_env_get "$ENV_FILE" GAMESERVER_MAP_ID) || map_id=map_01
    cd "$DEPLOY_DIR/../smoketest"
    go run ./cmd/smoketest -nakama-url "$scheme://127.0.0.1:${ROW_PORTS[8]}" \
        -gateway-addr "127.0.0.1:${ROW_PORTS[0]}" -map-id "$map_id" \
        --require-db -expect-migration-version 4 -sealed -encoding proto "${pins[@]}"
)
```

Require `SMOKE=PASS`; compare the restored counts/checksums with the source before
running smoke, since smoke creates a user and a player. `RESTORE_COMPLETE tenant=...
set=... elapsed_seconds=...` times the wrapper, **not** smoke: drill RTO starts
before `--apply` and ends at smoke PASS. `-sealed` needs `-encoding proto` (`-sealed`
alone is rejected) and a tenant started with `GAMESERVER_SEALED=require`. The live
cross-host drill measured RPO 10.8 s and RTO 1 min 17.0 s for 12,483,311 B of
plaintext: see [drills/2026-12-15-tenant-restore.md](drills/2026-12-15-tenant-restore.md).
That is one run on one data size, not a guarantee.

Without `--dir`, apply uses a new private `mktemp` directory and removes it on both
success and failure. An explicit directory must be new or empty and is made mode
0700; its plaintext dumps and ciphertexts remain on success or failure. Prefer tmpfs
with room for both copies; remove any explicit directory and temporary age identity
after verification.
On a replacement host, new secrets invalidate old sessions. **Its TLS certificate
is new, so client pins change**, unless the previous certificate/key directory is
recovered with the env file (a retired pair belongs at
`tenant/state/retired/<id>.tls/` before `provision --reuse-secrets`). An env file
alone is insufficient for reuse when it references a missing TLS pair. Distribute
the new public pin and endpoint to clients when retaining the old pair is impossible.

### Restore into a different tenant id

**Not drilled.** The procedure below follows the code paths of `restore-tenant.sh`,
`db/offsite-restore.sh` and `tenant/backup-tenants.sh`; no run has exercised it.

`restore-tenant.sh` derives `OFFSITE_S3_URI=${TENANT_OFFSITE_S3_BASE%/}/<target id>`,
so it reads the target id's prefix, not the source's. A backup set holds
`manifest.txt` and `*.age` objects and no tenant id, so a set can be restored under
another id once it sits under the target id's prefix. Never copy it into the
target's live backup prefix: it would mix with the target's own sets and with
`--latest`. Use a separate staging base instead:

1. Provision the target id **fresh**: `tenant.sh provision <target> --apply`, not
   `--reuse-secrets` of the source. Start it and wait for healthy data services, as
   above.
2. Copy the chosen complete set to a staging base, excluding the source's encrypted
   secrets, which must not be reused for another tenant. The operator needs write
   access to the staging prefix (the backup role may have none):

   ```bash
   src='s3://<bucket>/<tenant-backup-prefix>/<source-id>/<set>/'
   stage='s3://<bucket>/<staging-prefix>/<target-id>/<set>/'
   aws s3 cp --recursive --exclude 'secrets/*' "$src" "$stage"
   ```

3. Point the restore at the staging base and run it with the target id:

   ```bash
   export TENANT_OFFSITE_S3_BASE='s3://<bucket>/<staging-prefix>'
   bash tenant/restore-tenant.sh <target> --set "$set_id" --identity "$identity" --dir "$restore_dir"
   bash tenant/restore-tenant.sh <target> --set "$set_id" --identity "$identity" --dir "$restore_dir" --apply
   ```

4. After the smoke test passes, delete the staging copy:
   `aws s3 rm --recursive "$stage"`.

Consequences:

- The target keeps its own secrets. Source sessions do not carry over, and clients
  need the target's endpoint, TLS pin and Nakama server key.
- The wrapper reapplies `postgres-game-roles` with the **target's** app password.
- The same guards apply: the target must be empty unless `--force` is given.

## Customer data export

`tenant.sh export` writes a plain (not encrypted) copy of one tenant's game data so the
customer can take it away. It is the stable control-plane interface for data export
(hosting-platform ADR 0001 section 5 and Follow-up 3). It is not a backup: see
[DISASTER-RECOVERY.md, Customer export versus backups](DISASTER-RECOVERY.md#customer-export-versus-backups).
The verb does not yet cover customer-supplied content in object storage (R1), an explicit
`Shared.GameLogic` revision beyond the gameserver image reference, or Nakama-side configuration;
the asynchronous, idempotent operation belongs to the control plane (ADR 0001 Follow-up 3).

```bash
tenant/tenant.sh export <id> [--dir <export-root>] [--apply] [--json]
```

| Item | Behaviour |
|------|-----------|
| Dry run (default) | Makes no Docker call and creates no file or directory. Prints the plan (the two Postgres containers, the target directory, the file list) and ends with `[tenant-export] PLAN_COMPLETE tenant=<id>; pass --apply to act.` |
| `--apply` | Takes the tenant lock, dumps both databases, verifies each `.dump` with `pg_restore --list`, writes `manifest.json` and `SHA256SUMS`. Ends with `[tenant-export] EXPORT_COMPLETE tenant=<id> dir=<export-dir>` |
| `--dir <export-root>` | Export root. Default `$TENANT_EXPORT_ROOT`, else `/var/lib/rpg-mmo-tenant-exports` |
| `--json` | One JSON object as the last stdout line; progress goes to stderr |
| Export directory | `<export-root>/<id>/<YYYYMMDDTHHMMSSZ>` (UTC). New directories are 0700, every file 0600. Existing root and tenant directories are accepted only when real directories (no symlink), owned by the effective user, with no group/other permission bits (the tenant directory must be 0700); otherwise the export refuses without changing their modes. The root's parent must already exist. An existing export directory is refused with exit `1`, including a second run in the same second |
| Exit codes | `0` plan printed or export complete; `1` refused or failed (the partial export directory is removed and `tenant: <reason>` goes to stderr); `2` usage |

Unknown tenant ids exit `1`. The tenant's `<prefix>-postgres` and `<prefix>-postgres-game`
containers must be running and healthy. Connections use only `POSTGRES_USER`, `POSTGRES_DB`,
`POSTGRES_GAME_USER` and `POSTGRES_GAME_DB` from the tenant env file. On a database command
failure, password/key/secret/token values are read only to redact diagnostics, never exported
or passed to Docker. At most the last five diagnostic lines reach stderr; the private temporary
diagnostic file is removed on success or failure.

**Included** (all inside the export directory):

| File | Content |
|------|---------|
| `meta.dump` | `pg_dump -Fc --no-owner --no-privileges --exclude-table-data=public.console_user --exclude-table-data=public.console_audit_log` of the Nakama (meta) database; console schemas remain |
| `meta.sql` | Plain SQL rendered from the verified `meta.dump` archive with `pg_restore --no-owner --no-privileges -f -`; the same snapshot |
| `gamestate.dump` | `pg_dump -Fc --no-owner --no-privileges` of the game-state database |
| `gamestate.sql` | Plain SQL rendered from the verified `gamestate.dump` archive with the same `pg_restore` flags; the same snapshot |
| `manifest.json` | Schema `rpg-mmo.tenant-export/1`, tenant id, creation time, versions (both Postgres servers, `pg_dump`, Nakama, game server and gateway images), name, size, format and sha256 per file, and the `excluded` list |
| `SHA256SUMS` | `sha256sum` format, covering the four dump files and `manifest.json` |

**Not included:** env-file values (passwords, JWT, join, transport and Nakama keys), TLS keys and
certificates, age identities, Redis (sessions and a registry that rebuilds itself), object
storage, and any other tenant's data. Database names, user names and the env file path are not
written to the manifest. Only the tenant's two named Postgres containers are touched.

Nakama console-user data (`public.console_user`, including password hashes, MFA secrets and
recovery codes) and console audit records (`public.console_audit_log`) belong to the operator,
so their rows are excluded from `meta.dump` and its rendered `meta.sql`. The table schemas
remain for restoration. The manifest records this exclusion as `nakama-console-users`.

JSON summary (stable; the control plane may rely on these keys):

```json
{"tenant_id":"acme","state":"planned","export_dir":"<path>","files":["meta.dump","meta.sql","gamestate.dump","gamestate.sql","manifest.json","SHA256SUMS"]}
{"tenant_id":"acme","state":"exported","export_dir":"<path>","created_at":"2026-12-15T10:00:00Z","manifest":"manifest.json","files":[{"name":"meta.dump","bytes":123,"sha256":"<hex>"}]}
```

The first line is the dry run (`planned`), the second `--apply` (`exported`). On failure the exit
code is `1` and stdout needs no JSON object.

### Operator procedure

An export is plaintext customer data. Keep the export root at mode 0700 and never inside a path
that a backup or sync job reads.

1. Dry run: `tenant/tenant.sh export <id>`. Check the plan and the target directory.
2. Export: `tenant/tenant.sh export <id> --apply`. Note the `dir=` value.
3. Verify: `cd <export-dir> && sha256sum -c SHA256SUMS` must report `OK` for all five files.
4. Hand off over an authenticated channel the customer controls: a short-lived presigned
   object-storage link, or customer-provided SFTP. Never send it as an email attachment and never
   use a public link.
5. Record the hand-off in the ticket: ticket id, sha256 of `manifest.json`, and the date.
6. Keep the export on the host at most 7 days after hand-off. The owner may change this period
   (rental backlog 9.6).
7. Delete it: `rm -rf <export-dir>`. Record the deletion (date) in the same ticket. Remove an
   empty `<export-root>/<id>` directory too.

The customer restores a dump with standard tooling, for example
`pg_restore --no-owner -d <scratch-database> meta.dump`.

## Logs and retention

Tenant logs v0 gives every tenant container a tenant label and a bounded local log store, and gives
the control plane one read-only verb to fetch a time window of one tenant's logs. Logs stay on the
host. Tenant stacks are not shipped to the platform Loki (see [MONITORING.md](MONITORING.md), "Logs").

### Labels and log driver

`tenant/compose.logs.yml` is added to every tenant compose command after `docker-compose.yml` and
the optional `docker-compose.tls.yml` and its runtime TLS overlay, and before the runtime secrets
overlay (`tenant_compose_args` in `tenant/lib.sh`; the overlays are passed by absolute path). It covers the
default services and the `realtime` profile: `postgres`, `postgres-game`, `postgres-game-roles`,
`nakama`, `redis`, `gateway` and `gameserver-dotnet`. Every one of them carries:

| Label | Value |
|-------|-------|
| `cuvara.tenant.id` | The tenant id (`TENANT_ID`) |
| `cuvara.tenant.stack` | The compose project (`COMPOSE_PROJECT_NAME`, `rpg-t-<id>`) |
| `cuvara.tenant.service` | The service name, except `gameserver` for `gameserver-dotnet` |

The overlay merges with the base file, so the game server keeps its `cuvara.log.game` and
`cuvara.log.server_id` labels. A missing `TENANT_ID` or `COMPOSE_PROJECT_NAME` makes compose fail
instead of creating an unlabelled container. `TENANT_ID` is a plain, non-secret env file key written
by `provision` and kept by `secrets-migrate`; every script exports it from the tenant id, and the
commands that `provision`, `start`, `stop` and `deprovision` print for you to run by hand start with
`export TENANT_ID=<id>`, so an env file written before tenant logs (which has no `TENANT_ID`) still works.

Every service uses the Docker `local` log driver with `compress: "true"`. It supports `docker logs`,
rotates by size and file count and compresses rotated files. Delivery stays blocking (no
`mode: non-blocking`), so a record is not dropped before it reaches the files.

| Service | `max-size` | `max-file` | Nominal cap |
|---------|-----------:|-----------:|------------:|
| `gameserver` (`gameserver-dotnet`) | 64m | 8 | 512 MiB |
| `gateway` | 64m | 8 | 512 MiB |
| `nakama` | 128m | 12 | 1536 MiB |
| `postgres` | 16m | 8 | 128 MiB |
| `postgres-game` | 16m | 8 | 128 MiB |
| `redis` | 8m | 8 | 64 MiB |
| `postgres-game-roles` | 4m | 2 | 8 MiB |

### Sizing for 24 hours

Source of the rates and the full table: `docs/plans/logs-host/rotation-math.md`. A busy stack here
means one game server at about 200 connected players, the top of the measured I1 bracket. That is a
planning shape, not a proven capacity, and no load test was run for this change.

Planning rates: game server 5 lines/s at 512 bytes, gateway 5 at 512, Nakama 20 at 512 (the compose
command sets `--logger.level DEBUG`), each Postgres 1 at 512, Redis 1 at 256, and the one-shot
`postgres-game-roles` 0.01 at 512.

```text
daily bytes = lines/s * bytes/line * 86400
Nakama: 20 * 512 * 86400 = 843.75 MiB raw; +50% margin = 1265.6 MiB
Nakama retained: (max-file - 1) * max-size = 11 * 128 MiB = 1408 MiB   (more than 1.5 * 843.75)
Game server: 5 * 512 * 86400 = 210.9 MiB raw; +50% = 316.4 MiB; retained 7 * 64 = 448 MiB
```

The 50% margin covers record framing, timestamps and bursts. No compression credit is taken. The
retained figure uses `max-file - 1` because the active file can be empty right after a rotation. Every
service retains more than 1.5 times its 24-hour volume.

The worst-case configured payload per tenant is `512 + 512 + 1536 + 128 + 128 + 64 + 8 = 2888 MiB`
(2.82 GiB). Reserve at least **3.5 GiB per tenant for logs alone**, separate from databases, images and
backups. The sum is not a filesystem quota: overshoot of the last record, filesystem metadata and
`docker logs` reads of compressed files can need temporary extra space. Rotation limits apply per
container, so logs of removed or replaced containers that Docker has not deleted are extra.

### Existing tenants

The labels and the driver are properties of a container, so editing the overlay changes nothing for a
container that already exists. A tenant gets them the next time its containers are recreated:
`tenant.sh start <id> --apply` or `tenant.sh deploy <id> --image <ref> --apply` (a deploy recreates
only the game server). Until then those containers have neither the tenant labels nor the new caps,
and `tenant.sh logs` does not see them because it selects containers by label. Check with
`docker inspect --format '{{ index .Config.Labels "cuvara.tenant.id" }}' <container>`.

### Fetching logs: `tenant.sh logs`

```bash
cd backend/deploy
tenant/tenant.sh logs <id> --since 2026-12-20T08:00:00Z --until 2026-12-20T09:00:00Z --json
tenant/tenant.sh logs <id> --since $(( $(date +%s) - 3600 )) --service gateway --max-lines 200
```

| Flag | Meaning |
|------|---------|
| `--since <time>` | Required. RFC 3339 with `Z` or an offset, or Unix seconds |
| `--until <time>` | Optional, default now |
| `--service <name>` | One of `gameserver`, `gateway`, `nakama`, `redis`, `postgres`, `postgres-game`, `postgres-game-roles`; default all that exist |
| `--max-lines N` | Default 1000, hard maximum 5000 |
| `--max-bytes N` | Default 1048576, hard maximum 4194304 |
| `--json` | One JSON object on stdout instead of text lines |

The verb is read only: it takes no lock and writes no file, compose or state. It runs `docker ps -a`,
`docker inspect` and `docker logs` only. It selects containers by both the compose project
`rpg-t-<id>` and `cuvara.tenant.id=<id>`, then checks the labels of each container again and refuses
to read from one that does not match. The control plane calls it through its host adapter, not by
reading Docker itself.

Caps and limits:

- The window must be positive and at most 24 hours; a larger window is refused.
- Docker is read without `--tail`: Docker applies `--tail` before `--since`/`--until`, so a tail
  would empty any window that ends in the past. Every record of the window is streamed through the
  helper (memory stays bounded by the caps), and after redaction the newest whole records
  are kept until both caps hold; a record is never cut by the line or byte cap. `byte_count` is the
  UTF-8 size of the kept records as `<time> <service> <line>\n`, without JSON framing.
- A single record over 16384 UTF-8 bytes is cut after redaction to a valid UTF-8 prefix plus
  ` [TRUNCATED]`.
- A cap that is not a positive integer within its hard maximum, an unknown service or a bad timestamp
  is refused. The message never echoes the rejected value.

Exit codes: `0` ok; `1` tenant not registered, env file unreadable, or a Docker read, ownership or
parsing failure (the message is generic and never includes raw log or Docker output); `2` usage or
invalid arguments (including a bad id, a window over 24 hours and out-of-range caps).

With `--json` the result is:

```json
{"tenant": "alpha", "since": "...", "until": "...", "services": ["gateway"],
 "lines": [{"time": "...", "service": "gateway", "stream": "stdout", "line": "..."}],
 "line_count": 1, "byte_count": 123, "truncated": false,
 "redacted_count": 0, "lines_truncated": 0, "secret_store": "applied"}
```

`lines` is sorted by time. `truncated` is `true` when a line or byte cap dropped a record or a record
was shortened. `redacted_count` counts replacements in every record read, including records the caps
dropped; `lines_truncated` counts shortened records the same way. `secret_store` says how the tenant's
secret values were masked: `applied`, `unavailable` or `none` (see [Redaction](#redaction)). Without `--json`, stdout holds
`<time> <service> <line>` lines and the same summary, without `lines`, goes to stderr.

### Redaction

Every record is redacted before it is capped or printed. Matched text becomes `[REDACTED]`:

- Literal values from the tenant env file: a value of at least 4 characters whose key contains
  `pass`, `secret`, `key`, `token`, `private`, `credential` or `dsn` (case-insensitive), a value of at
  least 4 characters that is a URL with credentials (`://user:pass@`), and any other value of at
  least 16 characters. Short non-secret values (log levels, service names such as `nakama`, ports,
  booleans) stay readable; a secret-named value shorter than 4 characters is not masked literally.
  Env values are read as text and never evaluated.
- Literal values of the tenant's encrypted secret store (`state/secrets/<id>.env.age`, see
  [Secrets at rest](#secrets-at-rest)). Since that store was introduced the env file holds no secret
  values (only `# KEY: encrypted in ...` markers), so the env file rule above no longer covers
  passwords, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `TRANSPORT_KEY`, Nakama keys or `GAME_DB_URL`. When
  the store can be read, every value of at least 4 characters is masked wherever it appears, and so is
  the password inside a connection URL value. How the store is read:
  `tenant/logs-tenant.sh` runs `age -d` with the operator identity (`TENANT_SECRETS_IDENTITY`, default
  `~/.config/rpg-mmo/tenant-secrets/identity`; `TENANT_AGE_CMD`) and sends the plaintext straight into a
  pipe that `logs-redact.py` reads. The plaintext never touches disk, argv or the environment (only the
  descriptor number is passed), is not printed and is not logged; it stays in the helper's memory until
  the process ends. The identity is used only if it is a regular file owned by the caller, with no
  group or other permissions, and `age` is on `PATH`; the verb never creates, changes or asks for it.
- `Authorization` header values, `Bearer <token>`, three-part JWTs starting with `eyJ`, and
  credentials in `postgres://` and `postgresql://` URLs.
- `password`, `secret`, `token`, `key` and `join_token` assignments (`name=value`, `name: value`,
  JSON `"name": "value"`) and `join token <value>`.

`secret_store` reports what happened:

| Value | Meaning |
|-------|---------|
| `applied` | The encrypted store was read and its values were masked, in addition to the env file and pattern rules |
| `unavailable` | The tenant has an encrypted store but it could not be read (identity missing, unreadable, not owned by the caller or readable by group or other, `age` missing, or decryption failed). Only env file and pattern redaction ran, so a secret value that has no recognizable shape is **not** masked. The verb still succeeds, and a generic line `tenant logs: encrypted secret store not applied; ...` goes to stderr |
| `none` | The tenant has no encrypted store (a plaintext tenant not yet migrated with `secrets-migrate`); its secrets are in the env file and are masked by the env file rule |

The control plane account that calls `tenant.sh logs` must be able to read the operator identity for
`applied`. Giving a service account that identity gives it the key to every tenant's secrets, which
is a decision for the operator, not something this verb does; without it, treat `unavailable` as
pattern-only redaction. The verb does not read the TLS private key store, so a PEM key printed to a
log is not masked literally.

Redaction is pattern based and is not a guarantee. A secret that is not in the env file or the store and has no
recognizable shape (a token printed on its own, a value split across lines, a transformed or encoded
copy) passes through unchanged, and a short or common env value may be masked in unrelated text.
Treat the output as sensitive and do not forward it to an untrusted party.

### Retention and limits

- Logs are **host-local**. There is no off-host copy: the host backup covers databases and Redis, not
  container logs, and no tenant log shipper exists.
- **Size, not time, bounds retention.** Rotation deletes the oldest file when `max-file` is reached, so
  a quiet service keeps logs for longer than 24 hours and a stack above the planning shape (more
  than about 200 players, more verbose levels, longer lines, error loops, attacks) can rotate sooner.
  Only the sizing above is documented, not a measured retention.
- Removing a container deletes its logs. `stop --apply` (compose down), a recreate and a purge end
  local retention for that container immediately. This is diagnostic retention, not an archive or an
  audit trail.
- The window is capped at 24 hours per call and the caps above apply; a caller needing more makes
  several calls.
- Existing containers keep the old driver and have no tenant labels until recreated (see above).

## Analytics events export (ADR 0004)

The game server and Nakama emit analytics events into the Redis stream `events:analytics` of the
tenant's own stack. The host reads that stream with one closed verb; the control plane polls it.
Player ids in the stream are pseudonyms derived with a per-tenant key.

### `ANALYTICS_PLAYER_KEY`

- **Value.** 32 random bytes as 64 lowercase hex (`openssl rand -hex 32`), distinct per tenant and from
  every other value in the store. A stored value that is not `^[0-9a-f]{64}$`, an empty one included, is
  refused at `start`, `deploy`, `rotate` and `secrets-migrate` with exit `1`, and the message names the key
  only.
- **Provisioning.** `provision --apply` generates it into the age-encrypted store
  `state/secrets/<id>.env.age`, next to the other secrets, and it has its own secret class `analytics`.
  A dry run prints `ANALYTICS_PLAYER_KEY=<random>` (or `<reused>`). No script prints the value; the logs
  redactors mask it and a plaintext copy in an env file is flagged.
- **Delivery.** Every start prepares the file `$TENANT_RUNTIME_DIR/<id>/secrets/ANALYTICS_PLAYER_KEY` (0400,
  owner 65532, tmpfs) and mounts it read-only at `/run/tenant-secrets/ANALYTICS_PLAYER_KEY` into `nakama`,
  `gameserver-dotnet` and `gameserver-dotnet-map02`. The secret entrypoint exports it only when the file is
  not empty.
- **Runtime env.** Nakama reads these names from its runtime env, which the entrypoint forwards as
  `--runtime.env` flags: `REDIS_ADDR` (`redis:6379`), `REDIS_PASSWORD`, `ANALYTICS_PLAYER_KEY`,
  `ANALYTICS_STREAM_MAXLEN`. The game server services take `ANALYTICS_PLAYER_KEY` and
  `ANALYTICS_STREAM_MAXLEN`.
  An empty `ANALYTICS_STREAM_MAXLEN` means the default 20000; otherwise it is an integer
  1000..1000000. In tenant stacks the key never appears in Compose environment or in the env file.
- **Legacy tenants.** A store without the key is valid: the runtime file is empty and analytics is
  disabled. Only an absent key means disabled. `provision --reuse-secrets` does not add the key to such a
  store.
- **Existing tenants.** Run `tenant.sh secrets-migrate <id> --apply` (or `--all --apply`) for live and
  retired stores. It adds the key, never changes a store that already has one (a second run prints
  `already migrated`) and refuses a malformed one. The dry run now decrypts an existing store in memory,
  so it needs the age identity. The services read the key on the next `start` or `deploy`.
- **No rotation in v0.** `rotate <id> analytics` exits `2`. A new key would make every new pseudonym
  differ from the old ones and break the join between past and future events, and the key is also the
  proof for erasure, so there is no class for it.
- **Erasure.** `purge` deletes the key with the retired secret store
  (`state/retired/<id>.secrets.age`); the tmpfs runtime directory is removed once no tenant container mounts it (stop, deprovision). Without the key no pseudonym can be
  linked back to a player.
- **Other changes.** The `redis` rotation class now also recreates `nakama`, which holds the Redis password.

### Read verb: `tenant.sh read-analytics-events`

```bash
tenant/tenant.sh read-analytics-events <id> <after> <count>
```

| Argument | Rule |
|----------|------|
| `id` | A registered tenant (same validation as every verb) |
| `after` | A stream id `^[0-9]{1,20}-[0-9]{1,20}$`, each part at most 2^64-1; `0-0` for the first read. The read returns entries with an id strictly greater than `after` |
| `count` | `1..200`, `^[1-9][0-9]{0,2}$`; `01` is refused |

There is no other argument and no option, not even `--help`. An empty argument, an argument that starts
with `-`, a missing or extra argument and any value outside the rules print the usage line to stderr and
exit `2` with empty stdout, before any Docker call. An unregistered tenant exits `1`.

Output on stdout (every line ends with LF):

```
cuvara-analytics-read/1
first_id <stream id or ->
last_id <stream id or ->
entry <stream id> <payload>
...
end
```

`first_id` and `last_id` are the oldest and the newest id in the stream, `-` when the stream is empty or
missing. `<payload>` is the `payload` field of the entry, one compact JSON object on one line, written
verbatim. The output is at most 1 MiB (1048576 bytes, `end` included): when the next entry would pass the cap
the page stops before it and `end` follows, and the caller continues from the last printed id. If not even
the first entry fits, the read fails. **Exit `0` only after the `end` line was written**; anything else is
"no data" with exit `1`, empty stdout and one fixed reason line on stderr (never a payload or a secret).

Fail-closed rules: the verb needs exactly one running Redis container whose labels
(`com.docker.compose.project`, `cuvara.tenant.id`, `cuvara.tenant.service=redis`) are checked twice (`docker ps`,
then `docker inspect`). A malformed or non-UTF-8 reply, an error reply, a page id that is not ascending or not
above `after`, a stream that changed during the read, a page entry without exactly one `payload` field and a
payload that is not a single-line JSON object each fail the whole read. A malformed entry therefore blocks that
cursor until `MAXLEN` trims it, and the control plane sees "no data".

How it reads: one `docker exec` (no TTY) of `redis-cli`, with the password read inside the container from
`/run/tenant-secrets/REDIS_PASSWORD` into `REDISCLI_AUTH`, so no secret is in any argv. It runs `XRANGE` for the
first id, `XRANGE (<after> + COUNT <count>` for the page and `XREVRANGE + - COUNT 1` for the last id. It is
read-only: no consumer group and no command that changes the stream, so any number of readers share the
stream. `TENANT_ANALYTICS_TIMEOUT` (integer 1..60 seconds, default 10) is one deadline for the three Docker
calls; a timeout is a failure.

Offline tests: `bash backend/deploy/tests/tenant/analytics_test.sh` (26 cases: arguments, output format, empty
stream, trimmed range, cap, malformed replies and payloads, container selection, no state writes). A pass prints
`RESULT=PASS cases=26`.

## Deploy, rollback and history

```bash
# Dry run (default): validates the id and the image reference, prints every command
./tenant/tenant.sh deploy acme --image registry.example/rpg-mmo/gameserver-dotnet:1.4.2
# Act
./tenant/tenant.sh deploy acme --image registry.example/rpg-mmo/gameserver-dotnet:1.4.2 --apply
# Release history
./tenant/tenant.sh history acme
./tenant/tenant.sh history acme --json
```

`--image` is required. The reference must match `^[A-Za-z0-9][A-Za-z0-9._/:@-]*$` and be at
most 255 characters, otherwise exit `2`. The tenant's game server image is the
`GAMESERVER_IMAGE` key of `tenant/state/env/<id>.env` (compose default
`rpg-mmo/gameserver-dotnet:dev`). A `GAMESERVER_IMAGE` exported in the operator's shell would
override the env file in compose interpolation, so `deploy` unsets it first and prints a
`NOTE` on stderr; the env file always decides. The game server service of a tenant is
`gameserver-dotnet`; `deploy` never touches another service.

A dry run needs a registered tenant with a readable env file. It prints the plan and ends with
`DRY RUN: nothing executed (re-run with --apply)`. It makes no Docker, curl or Go call and
writes neither the env file nor a history line.

### Sequence under `--apply`

Every command is printed with a `+ ` prefix before it runs. The lock is taken first.

1. **Image.** `docker image inspect --format '{{.Id}}' <ref>`; when absent, `docker pull <ref>`
   and inspect again. If it still is not there, nothing changed: result `aborted`, reason
   `image not found and pull failed`, exit `1`.
2. **Current image.** The container of `gameserver-dotnet` gives the running image ref and id
   (`docker compose ... ps -q`, then `docker inspect`). Without a container, the ref is the
   env file's `GAMESERVER_IMAGE` (or the default). If the running image id already equals the
   target id, it prints `NO CHANGE: <ref> already live`, exits `0` and writes no history line.
3. **Rollback target.** The previous ref, unless that ref now points at another image (a moved
   tag); then the previous image id is used, so a rollback never lands on the new image.
4. **Save players.** `docker compose ... stop gameserver-dotnet` with no `-t`: compose applies
   the service's stop grace period, SIGTERM first, so the game server does its final save
   (ADR-6). If the stop fails, it tries `up -d --no-deps` to restore the service and
   records `aborted` (`graceful stop failed`).
5. **Swap.** `GAMESERVER_IMAGE=<ref>` is written to the env file atomically (temp file, mode 600,
   `mv`; other lines unchanged), then `docker compose ... up -d --no-deps gameserver-dotnet`.
6. **Health.** Within `TENANT_DEPLOY_TIMEOUT` seconds, polling every `TENANT_DEPLOY_POLL`
   seconds, all three must pass for each game server service:
   - the container is `running` on the target image id;
   - the registry heartbeat exists: `redis-cli hget servers:id:<GAMESERVER_ID> addr` in the
     tenant's Redis prints a value (`GAMESERVER_ID` from the env file, default
     `gs-dotnet-<GAMESERVER_MAP_ID>`, map default `map_01`; the Redis password stays in the
     container);
   - `curl -fsS --max-time 5 http://127.0.0.1:<GAMESERVER_METRICS_PORT>/status` succeeds.

   Each poll prints one progress line. The failure reason names which of the three did not pass.
7. **Smoketest.** From `backend/smoketest` (see [Smoketest credentials](#smoketest-credentials)): `go run ./cmd/smoketest -nakama-url
   <scheme>://localhost:<NAKAMA_HTTP_PORT> -gateway-addr :<GATEWAY_CONTAINER_PORT> -map-id <map>`
   plus the words of `TENANT_SMOKE_FLAGS`. For a TLS tenant the scheme is `https` and `deploy` adds
   `-nakama-tls-cert` and `-gateway-tls-cert`, both pointing at the host `TLS_DIR/tls.crt` (see
   [TLS](#tls)); a plaintext tenant uses `http` and no pin. This is the command `stack.sh check` runs, with the
   tenant's ports. It is bounded by `TENANT_SMOKE_TIMEOUT` through `timeout` when that exists.
   With `TENANT_SMOKETEST_BIN` set, that executable replaces `go run ./cmd/smoketest`. Otherwise a missing `go` is a smoke
   failure (`smoketest: go not found`), caught earlier by the `--apply` preflight.
8. **Live.** Result `live`, history line, image pruning (below), then
   `APPLIED: gameserver-dotnet live on <ref>`, exit `0`.

### Smoketest credentials

The smoketest signs and validates tokens with the tenant's own secrets, so `deploy` decrypts them
from the tenant's secret store (`tenant/state/secrets/<id>.env.age`, see [Secrets at rest](#secrets-at-rest))
into memory and passes `JWT_SECRET`, `NAKAMA_SERVER_KEY` and `TRANSPORT_KEY` to the smoketest
process only (through the smoketest's own environment, never on its command line and never exported in the
deploy shell). The operator does **not** export them. Before
#561 the smoketest got none, failed to authenticate and every deploy rolled back.

- **Precedence:** the store always wins. A `JWT_SECRET`, `NAKAMA_SERVER_KEY` or `TRANSPORT_KEY` exported in the
  operator's shell is ignored, because the running tenant uses the store. A key absent from the store reaches the
  smoketest as an empty value, not as the operator's value. `deploy` never reads these three from the env file.
- **Required:** `JWT_SECRET`. A dry run decrypts nothing and does not check it. If it is missing or empty in the store,
  `--apply` exits `1` with result `aborted` before any container stops. `NAKAMA_SERVER_KEY` and `TRANSPORT_KEY` are
  optional for this check.
- **Redaction:** the `+ ` command echo prints each of the three as `NAME=<redacted>`, in the dry-run plan and under
  `--apply`. Values never reach stdout, stderr or the history file.
- **`TENANT_SMOKETEST_BIN`:** path to a prebuilt smoketest executable (relative paths resolve against the directory
  `deploy` is run from). When set, `go` is not needed on the host and not checked; the file must exist and be
  executable, else the same pre-stop abort. When unset, `go run ./cmd/smoketest` runs from `backend/smoketest`, so `go`
  and those sources are still required. `curl` is required either way.

### Automatic rollback

A failure in steps 5 to 7 (compose up, health, smoketest) restores the previous image by
itself: stop the service, restore the env file (previous `GAMESERVER_IMAGE` value, or remove
the key when it was absent, or the previous image id when the ref moved), `up -d --no-deps`,
then the same health checks against the previous image id. The smoketest is not re-run.

| Outcome | History result | Exit | Output |
|---------|----------------|------|--------|
| Deployed and verified | `live` | `0` | `APPLIED: ...` |
| Failed, previous image healthy again | `rolled-back` | `1` | `ROLLED BACK: ... serves <previous> again; deploy failed: <reason>` on stderr |
| Failed, previous image not healthy | `failed-rollback` | `1` | `ROLLBACK FAILED: tenant <id> is not healthy; wanted <ref>, previous image ...` on stderr |
| Image missing or graceful stop failed | `aborted` | `1` | reason on stderr |

On `failed-rollback` the tenant has no healthy game server: inspect it by hand
(`tenant.sh status <id>`, `docker compose ... logs gameserver-dotnet`).

### Release history

Every `--apply` attempt except `NO CHANGE` appends one line, under the lock, to
`tenant/state/history/<id>.tsv` (directory umask 077, file mode 600). Dry runs write
nothing. The file survives `deprovision`, so `history` needs no registry row.

```
time	tenant	from_image	to_image	result	reason
2026-12-09T01:20:11Z	acme	rpg-mmo/gameserver-dotnet:1.4.1	rpg-mmo/gameserver-dotnet:1.4.2	live	healthy and smoke passed
2026-12-09T02:03:40Z	acme	rpg-mmo/gameserver-dotnet:1.4.2	rpg-mmo/gameserver-dotnet:1.5.0	rolled-back	health: gameserver-dotnet not healthy after 60 check(s) / 120s (container=ok heartbeat=FAIL status=FAIL)
```

Tab-separated, UTC time, tabs and newlines in a field replaced by spaces. `from_image` is the
ref that was running (empty when unknown). `history <id>` prints the file as is, or the header
alone when there is no file. `history <id> --json` prints one document:

```json
{"tenant_id":"acme","deploys":[{"time":"2026-12-09T01:20:11Z","tenant":"acme",
  "from_image":"rpg-mmo/gameserver-dotnet:1.4.1","to_image":"rpg-mmo/gameserver-dotnet:1.4.2",
  "result":"live","reason":"healthy and smoke passed"}]}
```

### Image retention

After a `live` deploy the tenant keeps its last `TENANT_IMAGE_KEEP` distinct `live` images
(default `3`). Every other image named in the tenant's history is a prune candidate and is
removed with `docker image rm <ref>` (printed) only when no tenant uses it. It is never
removed when it is the new image, the previous image or the rollback target, the current
`GAMESERVER_IMAGE` of any registered tenant, in another tenant's kept list, or used by any
container (`docker ps -a --filter ancestor=<ref> -q` is not empty). It is also never removed
when it is the compose default `rpg-mmo/gameserver-dotnet:dev` (the image the `dev`, `staging`
and `production` stacks run), or the `GAMESERVER_IMAGE` of a readable
`<deploy_dir>/backend/deploy/.env` for an `environments.tsv` row (parsed, never sourced or
printed). A failed `image rm` prints a
warning and does not change the deploy result. Pruning runs only after a `live` result.

### Locking and signals

`deploy --apply` holds the state lock for the whole run (health wait and smoketest included, up
to the timeouts below), so a second `deploy` or any other `--apply` verb waits up to
`TENANT_LOCK_TIMEOUT` and then exits `1` with `State is locked by another operation`.

## Machine-readable output

`list --json` and `status <id> --json` print exactly one JSON document on stdout. Strings
are escaped (backslash, quote and control characters as `\u00XX`). No `jq` or Python is
needed to produce them.

### `list`

Reads `tenants.tsv`; takes the rows whose environment is `tenant-<id>`, in registry order.
It never calls Docker and takes no lock. A missing or empty registry prints
`{"tenants":[]}` and exits `0`.

Text form: a tab-separated header `TENANT PROJECT PORT_BLOCK GATEWAY GAME_UDP NAKAMA_HTTP`
and one line per tenant, `PORT_BLOCK` as `first-last`.

JSON schema (the `ports` object holds all 18 labels from the
[port table](#port-block-scheme)):

```json
{"tenants":[{
  "tenant_id":"acme",
  "environment":"tenant-acme",
  "compose_project":"rpg-t-acme",
  "name_prefix":"rpgt-acme",
  "deploy_dir":"/opt/rpg-mmo-tenants/acme",
  "env_file":"tenant/state/env/acme.env",
  "env_file_present":true,
  "port_block":{"start":20000,"end":20017},
  "ports":{"gateway":20000,"gateway-metrics":20001,"gameserver":20002,"gameserver-metrics":20003,
           "postgres":20004,"postgres-game":20005,"redis":20006,"nakama-grpc":20007,
           "nakama-http":20008,"nakama-console":20009,"nakama-metrics":20010,"grafana":20011,
           "prometheus":20012,"otlp-grpc":20013,"otlp-http":20014,"loki":20015,"minio":20016,
           "minio-console":20017},
  "endpoints":{"gateway_tcp":20000,"game_udp":20002,"nakama_http":20008}
}]}
```

`env_file` is relative to `backend/deploy`. `env_file_present` is `false` when the
registry row exists but the file is gone. `endpoints` are host ports, not public
addresses. No secret value appears.

### `status`

Requires a registry row (otherwise exit `1`, `Tenant is not registered`) and a readable
env file. It runs, from `backend/deploy`:

```bash
docker compose -p rpg-t-<id> -f docker-compose.yml [-f docker-compose.tls.yml] \
  --env-file tenant/state/env/<id>.env --profile realtime \
  ps --all --format '{{.Service}}\t{{.State}}\t{{.Health}}'
```

The TLS overlay is present when the env file sets `TLS_DIR`. A Docker failure exits `1`. Text form:
`TENANT <id> PROJECT <project>`, `TLS: on|off`, for a TLS tenant `Certificate SHA-256 fingerprint: <hex>`,
`Public host: <host>` (empty when unpublished), one `gateway_tcp`, `game_udp` and `nakama_http` line
(`<protocol> <host>:<port>`, the last with its scheme), then one `service<TAB>state<TAB>health` line per container.

```json
{"tenant_id":"acme","compose_project":"rpg-t-acme","state":"partial",
 "tls":"on","tls_fingerprint":"AB:CD:...","public_host":"<public-dns-or-ip>",
 "endpoints":{"gateway_tcp":{"protocol":"tcp","host":"<public-dns-or-ip>","port":20000},
              "game_udp":{"protocol":"udp","host":"<public-dns-or-ip>","port":20002},
              "nakama_http":{"protocol":"tcp","host":"<public-dns-or-ip>","port":20008,"scheme":"https"}},
 "services":[{"service":"gateway","state":"running","health":"healthy"},
             {"service":"postgres-game-roles","state":"exited","health":""}]}
```

Top-level `state`: `stopped` when there are no services or none is `running`, `running`
when every service is `running`, otherwise `partial`. `health` is an empty string when
the container has no health check. `tls` is `on` or `off`; `tls_fingerprint` is the SHA-256 of the public
certificate, an empty string when `tls` is `off`. The key is never read. `public_host` is `TENANT_PUBLIC_HOST`
from the env file, an empty string until `endpoint --apply` ran. `endpoints` always lists the three public ports
(block indices 0, 2 and 8); `scheme` is `https` for a TLS tenant, else `http`. The one-shot `postgres-game-roles` service exits after
its job, so a healthy stack can report `partial`; read `services` for the detail.

## OpenAPI mapping

Source: hosting-platform `api/openapi.yaml` and `docs/mapping-rpg-mmo.md` (gap numbers
refer to that file). The provisioner is a CLI; the platform adapter calls these verbs.
Rows with no verb are gaps, not features. `deploy` and `history` have no `operationId` in
the mapping: none of the listed operations is an image rollout, so they are CLI-only until the
API grows one.

| operationId | Verb behind it |
|-------------|----------------|
| `listTenants` | `tenant.sh list --json` |
| `getTenant` | `tenant.sh list --json`, filter by `tenant_id` |
| `listStacks` | `tenant.sh list --json` |
| `getStack` | `tenant.sh list --json`, filter by `tenant_id` |
| `createStack` | `tenant.sh provision <id>` (dry run), `provision <id> --apply`, then `start <id> --apply` |
| `startStack` | `tenant.sh start <id> --apply` |
| `stopStack` | `tenant.sh stop <id> --apply` |
| `deleteStack` | `tenant.sh stop <id> --apply`, `tenant.sh status <id>` shows `stopped`, then `tenant.sh deprovision <id> --apply` (named volumes stay), then `tenant.sh purge <id> (--export-manifest <path> or --waiver <id>) --apply` after an export or a waiver (see [Purge a tenant](#purge-a-tenant)) |
| `getStackHealth` | `tenant.sh status <id> --json` (container state and health only; partial backing) |
| `listStackEvents` | No verb (gap) |
| `revealStackCredentials` | No verb (gap); secrets are only in the host env file |
| `listAuditEvents` | No verb (gap) |
| `getOperation` | No verb (gap); every verb is synchronous |

Error mapping: exit `1` because the tenant already has state (including a deprovisioned
id whose volumes remain, mapping gap 12) maps to a `409` lifecycle conflict. Re-creating
such a stack is refused by default; the adapter may pass `--reuse-secrets` to reuse the
retired secrets. Exit `2` is a usage or invalid-id error, not a conflict.

## Identity derivation

Everything derives from the tenant id.

| Item | Value |
|------|-------|
| Environment | `tenant-<id>` |
| Compose project | `rpg-t-<id>` |
| Name prefix | `rpgt-<id>` |
| Deploy dir | `$TENANT_DEPLOY_ROOT/<id>` (default `/opt/rpg-mmo-tenants/<id>`) |

The id must match `^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$`: 1 to 24 characters,
lowercase letters, digits and `-`, no leading or trailing `-`, no `--`. The names
`dev`, `staging`, `production`, `local` and `scratch` are rejected. So is any id whose
derived environment, project, prefix or deploy dir equals a value already in
`environments.tsv`.

## Port block scheme

Each tenant owns a block of consecutive host ports: 18 for the `starter` tier, 20 for the `standard`
tier (see [Standard tier](#standard-tier-two-map-servers)). Slot `n` (0 to 99) has base
`20000 + 100*n`, and port `i` is `base + i`. The whole range stays below 32768, the
usual Linux ephemeral-range start; a host with a customized ephemeral range needs
a separate check.

Fixed order, same as the `environments.tsv` `ports` column:

| i | Port | Env var | i | Port | Env var |
|---|------|---------|---|------|---------|
| 0 | gateway | `GATEWAY_CONTAINER_PORT` | 9 | nakama-console | `NAKAMA_CONSOLE_PORT` |
| 1 | gateway-metrics | `GATEWAY_METRICS_PORT` | 10 | nakama-metrics | `NAKAMA_METRICS_PORT` |
| 2 | gameserver (UDP) | `GAMESERVER_CONTAINER_PORT` | 11 | grafana | `GRAFANA_PORT` |
| 3 | gameserver-metrics | `GAMESERVER_METRICS_PORT` | 12 | prometheus | `PROMETHEUS_PORT` |
| 4 | postgres | `POSTGRES_PORT` | 13 | otlp-grpc | `OTLP_GRPC_PORT` |
| 5 | postgres-game | `POSTGRES_GAME_PORT` | 14 | otlp-http | `OTLP_HTTP_PORT` |
| 6 | redis | `REDIS_PORT` | 15 | loki | `LOKI_PORT` |
| 7 | nakama-grpc | `NAKAMA_GRPC_PORT` | 16 | minio | `MINIO_PORT` |
| 8 | nakama-http | `NAKAMA_HTTP_PORT` | 17 | minio-console | `MINIO_CONSOLE_PORT` |

A `standard` block appends two more ports. Indices 0 to 17 keep their meaning in both tiers.

| i | Port | Env var |
|---|------|---------|
| 18 | gameserver-map02 (UDP) | `GAMESERVER_MAP02_CONTAINER_PORT` |
| 19 | gameserver-map02-metrics | `GAMESERVER_MAP02_METRICS_PORT` |

Only indices 0 (gateway, TCP), 2 (gameserver, UDP) and 8 (nakama-http, TCP) are public, plus index 18
(`map_02` game UDP) in a `standard` tenant; see
[Public endpoint and firewall](#public-endpoint-and-firewall). Every other port of the block is
internal and must stay closed in the cloud firewall.

The allocator picks the **lowest** slot whose ports (18 or 20) are all outside the reserved
set. A slot is 100 ports wide, so `base+18` and `base+19` lie inside the tenant's own slot.
The extra ports are still checked against the reserved set before use. It is first-fit, so a deprovisioned slot is reused. If no slot is free it exits 1.

Reserved set:

- every port of every `environments.tsv` row
- every port of every `tenants.tsv` row
- the `stack.sh --scratch` ports: 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100
- the `docker-compose.override.yml` host ports: 8000 9000 9002 9101 9103
- the k3d range 7000 to 7100
- for a fresh block only: every port [held on this host right now](#live-host-ports)

### Live host ports

The registry only knows the tenants of its own tree (`tenant/state/tenants.tsv`). Two tenant
trees with separate registries can run on one Docker host, and then each allocator would see
the other's block as free. That is what failed in the s12 drill: a fresh provision picked slot 0
while another tree's tenant containers published 20000 to 20010, and the
[preflight](#preflight) refused it (`port 20000 (gateway) is published by container ...`).

So a fresh allocation also skips every slot with a port that is taken on this host now:

- host ports published by running containers (`docker ps --format {{.Names}}`, then
  `docker port <name>`, the host port after the last colon, as the preflight parses it);
- TCP and UDP listeners from `ss -ltun` (column 5, the port after the last colon or dot), when
  `ss` exists.

Only running containers are read. A stopped tenant of another tree keeps its port bindings
but publishes nothing, so the allocator can give its block to a new tenant here; that other
tree's preflight then refuses its next `start` (port published by another project). Before
provisioning on a host shared by two trees, check `docker ps -a` for stopped tenant containers.

Ports published by containers whose `com.docker.compose.project` label is the tenant's own project
(`rpg-t-<id>`) never count, and neither do their `docker-proxy` listeners in the `ss` list.
A container without that label counts as foreign. The check applies to the fresh first-fit loop
and to the stored block of `--reuse-secrets`; a tenant that still has a registry row keeps its
block unchanged (its own containers hold it). Each skipped slot prints one line, port numbers only:

```text
Live port check: skipped slot 0 (port 20000 held on this host)
```

Failure is closed: when Docker is missing or `docker ps` fails, a dry run prints
`WARNING: Cannot check live host ports: docker ps failed or Docker is unavailable.` on stderr and
allocates from the registries alone; `--apply` refuses with exit `1` and writes nothing.
`TENANT_PORT_CHECK=skip` bypasses the check explicitly and prints
`Live port check: skipped (TENANT_PORT_CHECK=skip)` (offline harnesses with a Docker stub do this).

The live check only steers the allocator. `preflight-isolation.sh` stays the authority on ports and
names, and still runs before anything is written. Two tenant trees on one host also need distinct
tenant ids: the container names `rpgt-<id>-*` would collide, and the preflight checks them.

## Standard tier: two map servers

Issue #566. A tenant has one of two tiers. This section says how to provision and change a tier. It
claims no capacity: how many players or stacks a host carries is not measured for this shape (see
[TIER-SIZING.md](../../docs/TIER-SIZING.md), sections 3.2 and 4).

| Tier | Map servers | Compose services | Port block |
|------|-------------|------------------|------------|
| `starter` (default) | `map_01` | `gameserver-dotnet` | 18 ports, `base+0..17` |
| `standard` | `map_01`, `map_02` | `gameserver-dotnet`, `gameserver-dotnet-map02` | 20 ports, `base+0..19` |

A tenant with no tier anywhere is `starter`. Existing tenants do not change: same row, same 18 ports,
same env file, same compose files.

### Provision a Standard tenant

```bash
cd backend/deploy
tenant/tenant.sh provision acme --tier standard                # dry run: prints Tier, ports and the budget line
tenant/tenant.sh provision acme --tier standard --apply
tenant/tenant.sh endpoint acme --host <public-dns-or-ip> --apply   # sets both public addresses
tenant/tenant.sh start acme --apply
```

Provision prints `Tier: standard` and the connection budget line. It writes `TENANT_TIER=standard`,
`GAMESERVER_DB_MAX_POOL_SIZE`, `GAMESERVER_SAVE_CONCURRENCY`, `GAMESERVER_MAP02_CONTAINER_PORT`,
`GAMESERVER_MAP02_METRICS_PORT` and `GAMESERVER_MAP02_PUBLIC_ADDR` (`:<base+18>`, or
`<host>:<base+18>` when a stored public host is reused). `endpoint` sets and unsets
`GAMESERVER_MAP02_PUBLIC_ADDR` together with `GAMESERVER_PUBLIC_ADDR`, and its firewall plan includes the
`map_02` UDP port (index 18).

The tier is recorded in two places that must agree. The registry row (`state/tenants.tsv`, same five columns)
carries it as the length of the `ports` column: 18 is `starter`, 20 is `standard`, any other length is a
malformed row. The env file carries `TENANT_TIER=starter|standard`; a legacy env file without the key means
`starter`. When they disagree every verb fails with `Tenant tier mismatch: ...`. `environments.tsv` follows the
same rule; all its rows stay at 18 ports.

`provision --reuse-secrets` keeps the stored tier. A `--tier` that differs from it is refused with
`Tier change: use tenant.sh tier <id> --to <tier>`.

`list` and `status` show the tier (`--json` has `"tier"`); `list` prints the last port of the block as the block end.

### Gateway and registry

Each game server registers itself in Redis with its map id and `GAMESERVER_PUBLIC_ADDR`. The `map_02` service
(`tenant/compose.map02.yml`, plus `compose.map02-tls.yml` with TLS) sets `GAMESERVER_MAP_ID=map_02`,
`GAMESERVER_ID=gs-dotnet-map_02` and `GAMESERVER_PUBLIC_ADDR=${GAMESERVER_MAP02_PUBLIC_ADDR}`, so the gateway
assigns `map_02` from that registry. No gateway setting changes. `smoke` and `deploy` cover both services of
the tenant's tier.

### Connection budget (gamestate role, #565)

The `gamestate` role of a tenant stack has `CONNECTION LIMIT 20` (`db/provision-default-role.sh`). Each map
server holds a pool of up to `GAMESERVER_DB_MAX_POOL_SIZE` connections. The rule, checked by provision and by
`tenant.sh tier`:

```text
servers x pool + reserved <= 20      (reserved = 4: operator psql, backup, restore, migration)
pool >= 1 and 1 <= GAMESERVER_SAVE_CONCURRENCY <= pool
```

With the template defaults (pool 8, save concurrency 4): `starter` is `1 x 8 + 4 = 12 <= 20`, `standard` is
`2 x 8 + 4 = 20 <= 20`. A standard tenant therefore has no spare connection: a pool of 9 fails
(`2 x 9 + 4 = 22`). A failed budget refuses before any state is written. The reserved figure is a conservative
allowance, not a measurement.

### Change the tier: `tenant.sh tier`

```bash
tenant/tenant.sh tier acme --to standard            # dry run (default): plan only, writes nothing
tenant/tenant.sh tier acme --to standard --apply
tenant/tenant.sh tier acme --to starter             # dry run: checks the refusal rules
```

Upgrade, `starter` to `standard`:

1. It needs a `starter` row and env file. A tenant that is already `standard` prints `Already standard` and exits 0.
2. It checks `base+18` and `base+19` against every reserved port, as provision does.
3. It runs the connection budget for two servers with the pool and concurrency of the env file.
4. The dry run prints the plan: the new row, the env keys to set, the firewall rule for the new UDP port
   (`authorize-security-group-ingress ... --protocol udp --port <base+18>`) and the command that starts only the
   new service (`up -d --no-deps gameserver-dotnet-map02`).
5. `--apply` takes the state lock and writes the env keys and the registry row atomically (temp file and `mv`).
   It never starts a container: it prints `APPLIED: tier standard written; containers unchanged`. The operator
   opens the firewall port, runs `endpoint` if the public host is set, then starts the new service.

Downgrade, `standard` to `starter`, is refused unless both checks prove `map_02` empty:

- **Players.** If `gameserver-dotnet-map02` is running, `/status` on `127.0.0.1:<GAMESERVER_MAP02_METRICS_PORT>`
  must answer with `players_online` 0. Running and unreachable is a refusal.
- **State.** `postgres-game` must be running, and `player_states` and `characters` must have 0 rows with
  `map_id = 'map_02'` (`psql` through `docker compose exec -T`). A failed query is a refusal.

A refusal starts with `Downgrade refused:`, names the reason, exits 1 and writes nothing. When both checks pass,
`--apply` stops and removes the `map_02` container, rewrites the env file (`TENANT_TIER=starter`, the three
`GAMESERVER_MAP02_*` keys unset) and the row (18 ports), and prints the firewall command that revokes the old
UDP port. The dry run does the same checks and writes nothing.

### Watch and other limits of the Standard tier

- **Watch covers both maps for Standard.** `start --apply` writes `gameserver-map02` for the second map;
  tenant-watch probes it and file_sd maps it to the `gameserver` service label.
- **Capacity is not measured.** Two map servers loaded at once on one host is still open (TIER-SIZING.md, 3.2
  closing run 2). Do not quote a player ceiling or a tier CCU for a Standard tenant.

## Registry: `tenants.tsv`

`tenants.tsv` uses the same tab-separated columns as `environments.tsv`
(`environment deploy_dir compose_project name_prefix ports`), one row per tenant.

It is a separate file on purpose:

- The three tracked rows in `environments.tsv` are the reviewed reserved-identity
  registry (see [CICD.md, reserved-identity registry](CICD.md#the-reserved-identity-registry-and-the-preflight-guard)).
  A customer id is runtime data and must not need a PR to that file.
- `environments.tsv` is read only here. The scripts never write it and its format is unchanged.
- `tenants.tsv` is gitignored, so tenant names and ports do not leak into the repo.

`preflight-isolation.sh` reads `environments.tsv` for its static check, not
`tenants.tsv`. See [Limitations](#limitations).

## Env file and secrets

`tenant/state/env/<id>.env` starts from `.env.example`. For each managed key the
script replaces the existing `KEY=` line in place, uncomments a `# KEY=` line, or
appends the key when absent.

- **Identity:** `COMPOSE_PROJECT_NAME`, `COMPOSE_NAME_PREFIX`, `DEPLOY_ENVIRONMENT`,
  all 18 port variables, `GAMESERVER_PUBLIC_ADDR=:<gameserver port>`, and `GAME_DB_URL`
  rebuilt with the tenant's game-DB app password and postgres-game port.
- **Sealed transport (default required):** `GAMESERVER_SEALED=require`, even when the template says
  `off` or omits the key. `--no-sealed` writes `off` for local tests only. `--reuse-secrets` preserves
  an existing value unless `--no-sealed` is given; a missing stored key defaults to `require`.
  Compose passes this value to the game server. Deploy derives `SMOKE_SEALED=1` and
  `SMOKE_ENCODING=proto` for `require`, while honouring explicit smoke overrides.
- **Secrets:** each gets its own `openssl rand -hex 32` value, distinct per key and
  per tenant: `POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `POSTGRES_GAME_APP_PASSWORD`,
  `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `NAKAMA_CONSOLE_PASSWORD`,
  `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `GRAFANA_ADMIN_PASSWORD`, `TRANSPORT_KEY`,
  `ANALYTICS_PLAYER_KEY` (see [Analytics events export](#analytics-events-export-adr-0004)),
  and every MinIO credential key that `.env.example` names, commented or not.
  The values are written to the age-encrypted store `state/secrets/<id>.env.age` together with
  `GAME_DB_URL`; the env file keeps only a `# KEY: encrypted in state/secrets/<id>.env.age` comment per key.
  `provision --apply` therefore needs a valid age identity; a dry run does not. See
  [Secrets at rest](#secrets-at-rest).

- **TLS (default on):** `TLS_DIR` (absolute path of the tenant certificate directory),
  `GATEWAY_TLS_CERT`, `GATEWAY_TLS_KEY`, `NAKAMA_TLS_CERT`, `NAKAMA_TLS_KEY`, `NAKAMA_URL=https://nakama:7350` and
  `NAKAMA_TLS_PIN`. The `*_TLS_*` and `NAKAMA_TLS_PIN` values are the fixed in-container paths from
  `docker-compose.tls.yml`. None is a secret; the key is never in the env file: it is
  `TLS_DIR/tls.key.age` on disk and a decrypted `tls.key` only in the tmpfs runtime directory, which compose
  receives as `TLS_DIR` at `start`, `deploy` and `rotate`.
  With `--no-tls` these keys keep their template values (empty).

After generation the script checks that no secret key still holds a value found in
`.env.example`. It aborts if one does. The file is created with mode 600. Secret
values are never printed: a dry run shows the key names with `<random>`, or
`<reused>` with `--reuse-secrets` (see [Re-provisioning rule](#re-provisioning-rule),
which copies the stored values instead of generating).

## Secrets at rest

Every tenant secret is encrypted at rest with [age](https://age-encryption.org). The
plaintext exists only in process memory and in protected tmpfs files
while the tenant runs. This section is the design note and the operator procedure. The
implementation is `tenant/secrets.sh`; the implementation contract is
`docs/plans/tenant-secrets/design.md` at the repository root, including file delivery.

### Design note

**What was wrong.** `tenant/state/env/<id>.env` (mode 600) held the configuration and every
secret in plain text, and `tenant/state/tls/<id>/tls.key` was a plaintext private key. Anything
that copied the state directory (a disk image, a snapshot, a tarball of the deploy tree) copied
every credential of the tenant.

**What is encrypted, what stays plain.**

| Item | Form on disk now |
|------|------------------|
| `POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `POSTGRES_GAME_APP_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `NAKAMA_CONSOLE_PASSWORD`, `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `GRAFANA_ADMIN_PASSWORD`, `TRANSPORT_KEY`, the `MINIO_*` credentials named by `.env.example`, and `GAME_DB_URL` (it embeds the game app password) | One age ciphertext, `state/secrets/<id>.env.age`, `KEY=value` lines. The env file keeps a `# KEY: encrypted in state/secrets/<id>.env.age` comment in place of each line |
| TLS private key | `state/tls/<id>/tls.key.age`; decrypted only into the tmpfs runtime directory |
| Ports, compose project and name prefix, `GAMESERVER_SEALED`, `GAMESERVER_PUBLIC_ADDR`, `TENANT_PUBLIC_HOST`, image references, `TLS_DIR` and the in-container TLS paths, database and user names, `tls.crt` (the public pin), the release history and the rotation log | Plain. None is a credential. The rotation log holds key names, never values |

**Threat model.** Three threats, and which key placement covers which.

| Threat | What the attacker has | Covered by | Not covered |
|--------|-----------------------|------------|-------------|
| Disk theft (stolen or discarded drive, cloud snapshot, image of the volume) | The disk contents while the tenant is down or after the fact | The state directory holds ciphertext and non-secret config only; the runtime TLS key lives in tmpfs and is gone at power-off. **The age identity must not be on the stolen disk**: put it on separate storage, or load it into tmpfs at boot (`TENANT_SECRETS_IDENTITY=/dev/shm/...`) | An identity at the default `$HOME/.config/rpg-mmo/tenant-secrets/identity` on the same disk opens the ciphertext of anyone who steals the whole disk. Identity placement is what decides this threat |
| Backup or archive leak (offsite bucket, local backup root, tarball of `backend/deploy`, customer export) | A copy of files the tools write elsewhere | `backup-tenants.sh` copies **ciphertext only** into the set (`secrets/<id>.env.age`, `secrets/tls.key.age`); the identity must lie outside `DEPLOY_DIR` and `STATE_DIR`, so an archive of either never carries it; `export` never includes secrets; the rotation log has names only | A backup or archive taken **before** migration still holds plaintext. A recovery recipient's private key opens every backup that was encrypted to it |
| Other users on the host (an unprivileged login, a compromised unrelated service) | Read access as another non-root uid | Ciphertext and identity permissions are checked; the runtime root and secrets directory are operator-owned 0700, and secret files are 0400. Each container sees only the files it needs. Compose receives paths and non-secret configuration | Root, the Docker socket, and process memory or argv exposed through an unrestricted host `/proc` |

**Residuals.** These are limits of the design, not defects to be fixed by the operator.

- **Old container metadata requires recreation.** The tenant overlay closes the
  `config.v2.json` residual: it removes secret environment entries, commands and entrypoints from
  the merged configuration. Docker records file paths and wrapper names only. Run
  `tenant.sh start <id> --apply` once on upgrade to recreate every service with this overlay;
  `deploy` alone recreates only the game server and cannot remove other legacy containers' metadata.
  Previously recorded values can remain in old disk snapshots or freed blocks; rotate them after upgrading.
- **The `docker` group is root.** A user who can talk to the Docker socket can read any container's
  environment, mount the host filesystem and read the runtime key. Do not add tenants' operators or
  other services to that group.
- **Nakama and Redis still receive secrets as process argv.** Their wrappers read files after
  container creation and exec the original binary with its required arguments. Other host users
  can read those values with `ps` or `/proc/<pid>/cmdline` unless host process visibility is restricted.
  The tenant delivery path does not write these later argv values to disk or Docker's container configuration.
  The game server and role provisioner receive their values in the process environment after startup.
  Host `/proc` can expose those values too. Mount `/proc` with
  `hidepid=2` on a shared host. Redis health and heartbeat probes use `REDISCLI_AUTH` read from a file.
- **Freed blocks after migration.** `secrets-migrate` destroys the plaintext env file and
  `tls.key` with `shred -f -u` (or `rm -f` when `shred` is not installed). On a journaling,
  copy-on-write or SSD filesystem, or under a snapshot, the old bytes can survive in freed blocks, in the
  journal or in the snapshot. Older backups of the state directory keep them as well. If that matters,
  treat the pre-migration values as exposed and rotate every class after migrating (the `client` and `tls`
  classes need a client release).
- **Identity on the same disk** does not stop theft of the whole disk (see the table). It stops a copy of
  the state directory or of a backup only.
- **Runtime files are plaintext in tmpfs.** While the tenant runs, root and each consuming container
  can read its mounted 0400 files. tmpfs pages can be swapped out: use encrypted swap, or no swap,
  on a tenant host, and keep core dumps and process-memory captures off persistent storage.
- **Database rotation and statement logging.** `rotate <id> database` sets the new password with
  `ALTER ROLE ... PASSWORD`. The password reaches `psql` through its environment (`\getenv`), so it
  is on no command line, but `ALTER ROLE` is a DDL statement: if PostgreSQL `log_statement` is `ddl` or
  `all`, the server log records the password. The tenant compose stacks do not enable statement logging by
  default. Do not enable it during a rotation.
- **Database rotation preserves existing data containers.** `ALTER ROLE` changes the login;
  PostgreSQL receives only `POSTGRES_PASSWORD_FILE` in Docker's configuration. Its initial file bind
  can retain the previous tmpfs inode until recreation; this does not reset passwords in an existing DB.
- **Export withholds diagnostics for encrypted tenants.** `export` never decrypts the store, so it cannot
  redact container diagnostics by value. For a tenant with `state/secrets/<id>.env.age` it replaces every
  diagnostic line of a failing `pg_dump` or `pg_restore` with `[tenant-export] database diagnostic withheld (encrypted tenant)`
  (`redact_log` in `export-tenant.sh`). To debug a failed export, run the Postgres tools by hand.

**Key placement and recovery recipients.**

- `TENANT_SECRETS_IDENTITY` is the age private key file. Default
  `$HOME/.config/rpg-mmo/tenant-secrets/identity`. It must be a regular file (not a symlink) owned by the
  effective user, readable, with no group or other permission bits, and **outside** `DEPLOY_DIR`
  and `STATE_DIR`. Otherwise every command that needs it exits `1`.
- Every write encrypts to the identity's own public key (`age-keygen -y`) **plus** each line of
  `TENANT_SECRETS_RECIPIENTS_FILE` when set. Put the public key of an offline recovery identity there: the
  backup carries the ciphertext and the recovery private key opens it after the host is lost (see
  [DISASTER-RECOVERY.md](DISASTER-RECOVERY.md#tenant-secrets-in-backups)). The public key of the
  offsite backup identity can serve as that recipient, so one offline key opens both.
- A recipient added later reaches only ciphertext written afterwards. `rotate <id> unused --apply`
  rewrites the whole store with the current recipients and restarts nothing; `tls.key.age` is re-encrypted
  only by `rotate <id> tls`.
- The identity that opens the tenant secrets is **a different key from the offsite backup identity**.
  The offsite private key never touches the host; the tenant-secrets identity must be readable by the
  user that runs `tenant.sh`, and by the backup timer, because both decrypt.

**Where secrets are decrypted.** Only commands that create or recreate containers, or need a value:
`start`, `deploy` (including its rollback), `rotate`, `restore-tenant.sh` (the writer restart),
`backup-tenants.sh` (`REDIS_PASSWORD`), the smoketest (`JWT_SECRET`, `NAKAMA_SERVER_KEY`,
`TRANSPORT_KEY`) and `provision --reuse-secrets --apply`. `status`, `stop`, `list`, `history`, `export`,
`endpoint`, `deprovision` and `purge` never decrypt, so they work without the identity. Decrypted values
go into a shell array, then into `$TENANT_RUNTIME_DIR/<id>/secrets` before creation. Every tenant
Compose call loads `compose.runtime-secrets.yml` and removes inherited secret exports from its
environment; `ps` and `down` do not decrypt or prepare files. Creation requires a loaded, complete store.
No decrypted value is sent to Compose interpolation, including for configuration and port checks.

| Service | How it receives secrets after Docker has recorded its configuration |
|---------|-------------------------------------------------------------------|
| PostgreSQL meta and game | Native `POSTGRES_PASSWORD_FILE` points to the appropriate mounted file |
| Nakama | POSIX startup wrapper reads database, session, console, server and HTTP keys, exports the plugin's JWT value in memory, and execs Nakama with the original arguments |
| Redis | Wrapper reads its password and execs Redis; probes read the same file using `REDISCLI_AUTH` |
| Gateway | Native `JWT_SECRET_FILE`, `JOIN_TOKEN_SECRET_FILE`, `REDIS_PASSWORD_FILE`; its distroless binary reads them at startup |
| Game server | Wrapper loads `GAME_DB_URL`, Redis, HTTP, transport and join secrets into process memory; the runtime DSN targets `postgres-game:5432` |
| Role provisioner | Wrapper loads `PGPASSWORD` and `GAMESTATE_ROLE_PASSWORD`, then executes the existing provisioning script |
| Optional exporters | PostgreSQL exporters use `DATA_SOURCE_PASS_FILE`; the shell-less Redis exporter uses its native JSON password file |
| Optional storage/monitoring | MinIO uses native root credential files; its bootstrap wrapper keeps `mc` credentials under a container tmpfs; LGTM's wrapper reads the Grafana admin password |

Only each service's required files are mounted, rather than the whole secret directory. Runtime files
are published by rename, so rotation rewrites them without invalidating existing file mounts, then
force-recreates the affected services. A failure before forward recreation never triggers rollback
recreation; a failed rollback preparation never removes mounted runtime files or recreates against them.

`tenant/tenant-secret-entrypoint.sh` duplicates the Nakama and Redis startup commands from
`docker-compose.yml`; keep their flags **and values** in sync whenever either command changes.
The `secrets_test.sh` case `Nakama and Redis runtime startup flags match shared Compose (with drift controls)`
compares both flag lists using `assert_secret_wrapper_commands.py` and proves that a changed flag in
either shared command is rejected. Flag values still need review when updating these commands.

`start --apply` runs isolation preflight before decrypting or creating either runtime mount directory.
A start plan prints the non-secret `TENANT_RUNTIME_SECRETS_DIR` export needed by its Compose command;
a stop plan prints only the down command and performs no secret preparation.

**Legacy tenants.** A tenant whose env file still has an active secret value, or whose
`state/tls/<id>/tls.key` still exists, is refused by `start`, `deploy` and `rotate` with
`tenant: plaintext secrets in <env file>; run: tenant.sh secrets-migrate <id> --apply`. Read-only verbs keep
working.

`backup-tenants.sh` also refuses a legacy tenant, records its failure at step `env`, and logs
`tenant.sh secrets-migrate <id> --apply`; other tenants still back up. On an upgrade, **migrate every
tenant before the next backup timer run** so the upgrade does not interrupt scheduled backups.

### Operator commands

Variables (all optional; `TENANT_AGE_CMD` and `TENANT_AGE_KEYGEN_CMD` are split on whitespace like
`OFFSITE_AGE_CMD`):

| Variable | Default |
|----------|---------|
| `TENANT_SECRETS_IDENTITY` | `$HOME/.config/rpg-mmo/tenant-secrets/identity` |
| `TENANT_SECRETS_RECIPIENTS_FILE` | unset; file of extra public recipients (recovery keys), `#` comments allowed |
| `TENANT_AGE_CMD`, `TENANT_AGE_KEYGEN_CMD` | `age`, `age-keygen` |
| `TENANT_RUNTIME_DIR` | unset: per account, `/dev/shm/rpg-mmo-tenants-<uid>`, where `<uid>` is the effective uid (`id -u`), so two accounts on one host never share a root. Set, it is used exactly as given. Either way the root must be tmpfs or ramfs, owned by the effective user, mode 0700 (created that way when absent); a root owned by another account refuses |
| `TENANT_RUNTIME_DEFAULT_PREFIX` | `/dev/shm/rpg-mmo-tenants`; prefix of the per-account default and the legacy shared root. For offline tests only; leave it unset on a host |
| `TENANT_RUNTIME_FS_CHECK` | `auto`; `skip` disables the tmpfs check, for offline tests only |

**1. Create the key (once per host).**

```bash
install -d -m 700 "$HOME/.config/rpg-mmo/tenant-secrets"
age-keygen -o "$HOME/.config/rpg-mmo/tenant-secrets/identity"     # prints the public key
chmod 600 "$HOME/.config/rpg-mmo/tenant-secrets/identity"

# Recovery recipient: generate the key pair OFFLINE, copy only the public line to the host.
age-keygen -o recovery-identity.txt                                # on the offline machine
printf '%s\n' 'age1...public-key-of-the-recovery-identity' > /etc/rpg-mmo/tenant-secrets-recipients
export TENANT_SECRETS_RECIPIENTS_FILE=/etc/rpg-mmo/tenant-secrets-recipients
```

For the disk-theft threat, keep the identity off the tenant disk: a separate mounted volume, or copy it
into tmpfs at boot and point `TENANT_SECRETS_IDENTITY` at the copy (still outside the deploy tree). Set
the same variables in `/etc/rpg-mmo/tenant-backup.env` for the backup timer.

**2. Migrate existing tenants.** Idempotent; a dry run by default that prints, per tenant, the key
names and files that would move and never a value.

Run this upgrade step before the next backup timer run. Backups require the encrypted store and
refuse unmigrated tenants with the migration command in that tenant's log.

```bash
cd backend/deploy
tenant/tenant.sh secrets-migrate acme               # dry run
tenant/tenant.sh secrets-migrate acme --apply
tenant/tenant.sh secrets-migrate --all --apply      # every live and retired tenant
tenant/tenant.sh start acme --apply                 # running TLS tenant: move it to the tmpfs key
```

It takes the state lock (a dry run too). Under `--apply`, for each live and retired env file it writes the encrypted store,
decrypts it again and compares, only then rewrites the env file without the secret values, then encrypts
`tls.key` to `tls.key.age` and removes the plaintext. A tenant that is already migrated prints
`already migrated` and nothing changes. When a store already exists it must agree with the plaintext on
every key both hold, else that tenant is refused for manual repair; so are duplicate keys with different
values. The complete secret-free env file is renamed into place before the old plaintext inode is
destroyed through a temporary hard link. An interruption leaves either the original or the new env
file at its original path, with the non-secret configuration intact. A retry is safe.
Migration does not touch containers: a running TLS tenant
keeps its old bind mount of the state TLS directory, which no longer holds `tls.key`, so a restart of nakama
or gateway fails until you run `tenant.sh start <id> --apply`, which recreates them on the tmpfs key.

**3. Rotate a secret class.** See [Rotate a secret class](#rotate-a-secret-class).

**4. After a reboot, run `tenant.sh start <id> --apply` again.** The runtime directory is in tmpfs and
is empty after a reboot. The tenant-owned `tenant/compose.runtime-tls.yml` overlay replaces the TLS
binds by container target with long syntax and `bind.create_host_path: false`. Docker's automatic
restart cannot start Nakama, gateway or the game server while their bind sources are missing; the
operator sees stopped containers and a `bind source path does not exist` error when trying to start
them directly. Docker does not create the missing root or tenant directories.

Load the identity first if it lives in tmpfs, then run from `backend/deploy`:

```bash
tenant/tenant.sh start acme --apply
```

This recreates the tmpfs secrets and TLS pair and starts the containers. Existing containers must have been recreated
with the new overlay before reboot (run `tenant.sh start <id> --apply` once when upgrading).
Tenants provisioned with `--no-tls` still need the runtime secret files.

**Recovery from older Docker-created paths.** Older short binds may already have created a
root-owned runtime root, tenant subtree, or directory named `tls.crt`. `start`, `stop` and
`deprovision --apply` refuse such ownership before locking or changing containers, watch files,
firewall rules, encrypted stores or registry state. The error prints these exact remediation commands
with the tenant's project and configured runtime path substituted (example for `acme`):

```bash
docker ps -aq --filter label=com.docker.compose.project=rpg-t-acme | xargs -r docker stop
sudo rm -rf -- /dev/shm/rpg-mmo-tenants-<uid>/acme
# Only if the root is empty of other tenants; rmdir refuses a nonempty root:
sudo rmdir -- /dev/shm/rpg-mmo-tenants-<uid>
tenant/tenant.sh start acme --apply
```

The error also says which uid owns the path and which uid the command runs as. With `TENANT_RUNTIME_DIR`
set it adds that unsetting it selects the per-account default; with the default it says that only
this account should ever create that root, so find out what created it before removing it.

Stop only that tenant's containers before removing its subtree. If a root owned by another user still
contains other tenants, leave it and their files intact: coordinate their stop and recovery before
removing the now-empty root, then start each tenant as the designated operator. Never recursively
remove a runtime root to repair one tenant. For retirement, retry `stop` or `deprovision`
after the ownership problem is repaired.

**Runtime directory lifetime.** `start`, `deploy` and `rotate` create `$TENANT_RUNTIME_DIR/<id>/tls/`
(`tls.crt` mode 0644, `tls.key` mode 0400 owned by 65532, via `sudo -n chown` unless run as root). It is
removed by an exit trap when an initial `start` fails, and by `stop`, `deprovision` and `purge`.
An existing valid runtime pair is reused without replacing its directory inode. Deploy prepares it
only after image verification, immediately before its first compose call, and preserves it on any
later failure, including failed rollback, because containers may still mount it. Successful commands
leave it in place while the tenant runs.

**Upgrading from the shared default (2026-12-25).** Before this change the default root was
`/dev/shm/rpg-mmo-tenants`, shared by every account on the host. The first account to create it
owned it, and every other account was then refused with `TENANT_RUNTIME_DIR contains a path not
owned by the effective user`, although its isolation preflight passed (seen on the test VM; the
drills worked around it with an explicit `TENANT_RUNTIME_DIR`). The default is now
`/dev/shm/rpg-mmo-tenants-<uid>`. A tenant started before the change still bind-mounts the legacy
`/dev/shm/rpg-mmo-tenants/<id>/`; with `TENANT_RUNTIME_DIR` unset the scripts handle that copy only
when the legacy root is owned by the caller (the old scripts refused any other owner, so nothing
this account wrote can be in another account's root):

| Verb | Legacy subtree `/dev/shm/rpg-mmo-tenants/<id>` |
|------|---------------------------------------------|
| `start` | Prepares the files at the per-account root; `up -d` recreates every container whose mount moved; then removes the legacy subtree (and the legacy root once empty). If a container still mounts it, it is kept with a `WARNING` |
| `deploy`, `rotate`, `restore` | They recreate only some services, which would split the tenant across two roots: they refuse while a container mounts the legacy subtree and name the move. An unmounted leftover is removed |
| `stop`, `deprovision` | Remove the legacy subtree after the per-account one; `deprovision` does it before retiring anything and refuses while a container still mounts it (`--force` warns and continues) |
| `purge` | Removes `<id>` from both roots and records both paths |

To move a running tenant: run `tenant/tenant.sh start <id> --apply` once per tenant (a short restart
of the recreated containers), check that the output says `Removed legacy runtime directory`, and
remove the empty legacy root if another account's process does not still use it
(`rmdir -- /dev/shm/rpg-mmo-tenants`; `rmdir` refuses a nonempty root). To keep the old layout for
one command instead, set `TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants`; an explicit root has no
legacy handling. A legacy root owned by another account is never touched; remove it as that
account, or with `sudo` once no tenant of that account runs.

The 2026-12-20 live drill ([the tenant secrets drill](drills/2026-12-20-tenant-secrets.md)) covered
migration and all seven rotation classes on the pre-file-delivery implementation, where secrets
reached containers through the environment (all seven `config.v2.json` files held secrets). The
re-drill of the file-delivery implementation at `803659a5` is
[drills/2026-12-20-tenant-secrets-files.md](drills/2026-12-20-tenant-secrets-files.md): 11 audits found
0 files holding a tenant secret in Docker `config.v2.json` and `hostconfig.json`, `docker inspect`
output, the state and deploy directories, the Compose files and the host temp directories, after
deploy, after each of the seven rotations, after stop/start and after a simulated reboot; every
rotation class passed its smoke (17 smokes, 119 passed, 0 failed, 51 skipped for the missing
`GAME_DB_URL`); a plain `docker start` after the runtime directory vanished failed closed and
`start --apply` recovered. The reboot was simulated (the shared Docker daemon and the VM were not
restarted), so a real reboot is not drilled.

### Rotate a secret class

```bash
tenant/tenant.sh rotate <id> <class>                           # dry run: plan only, nothing decrypted or written
tenant/tenant.sh rotate <id> <class> --apply
tenant/tenant.sh rotate <id> client --client-release --apply   # client and tls need the flag
```

| Class | Keys | Impact |
|-------|------|--------|
| `database` | `POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `POSTGRES_GAME_APP_PASSWORD`, `GAME_DB_URL` | `ALTER ROLE` in `<prefix>-postgres` and `<prefix>-postgres-game` first; recreates `nakama`, `postgres-game-roles`, `gameserver-dotnet`. Connected players drop and reconnect |
| `redis` | `REDIS_PASSWORD` | Recreates `redis`, `nakama`, `gateway`, `gameserver-dotnet` (Nakama now holds the Redis password for the analytics emitter). Redis data stays (AOF); connected players drop |
| `token` | `JWT_SECRET`, `JOIN_TOKEN_SECRET` | Recreates `nakama`, `gateway`, `gameserver-dotnet`. Every session and join token issued before is invalid; players log in again |
| `nakama` | `NAKAMA_CONSOLE_PASSWORD`, `NAKAMA_HTTP_KEY` | Recreates `nakama` and `gameserver-dotnet` (the game server calls Nakama with `NAKAMA_HTTP_KEY`; connected players drop and reconnect). Anyone who uses the console or the HTTP key must take the new value from the store |
| `client` | `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` | Recreates `nakama`, `gameserver-dotnet`. **Needs `--client-release`**: these values ship inside the client, so every installed client fails to connect until it is updated |
| `unused` | `GRAFANA_ADMIN_PASSWORD`, `MINIO_*` | Store only; no restart, no verification. The tenant stack runs neither Grafana nor MinIO. Also the way to re-encrypt the store to new recipients |
| `tls` | `tls.crt`, `tls.key.age` | New self-signed pair with the **same SANs** as the current certificate; recreates `nakama`, `gateway`, `gameserver-dotnet`. **Needs `--client-release`**: every client pins the certificate bytes, so each client must ship the new `tls.crt` |

`analytics` is not a rotation class: `rotate <id> analytics` exits `2` and changes nothing (see [Analytics events export](#analytics-events-export-adr-0004)).
`client` and `tls` without `--client-release` exit `2` and change nothing. Values are
`openssl rand -hex 32`, distinct from every value already in the store and from the defaults in
`.env.example`. A dry run exits before it decrypts anything.

Flow under `--apply`: take the lock; refuse a legacy tenant; load the store and require every secret to
be non-empty (for every class except `unused`) and the smoketest prerequisites (`curl`, `go` or
`TENANT_SMOKETEST_BIN`); generate the new values; for `database` run `ALTER ROLE` for the three roles; write
the new store (encrypt, decrypt, compare, atomic move); prepare the runtime TLS directory; recreate the
class's services with `up -d --no-deps --force-recreate`; wait for health (container running, registry
heartbeat, `/status`, the same checks as `deploy`); run the smoketest with the new values; append
`rotated` to `state/history/<id>.secrets.tsv`.

**Failure.** Any failing step restores the previous store (or the previous `tls.crt` and `tls.key.age`) and
alters the database roles back, recreates the services, repeats the health and smoketest checks and logs
`rolled-back` with the reason; the command exits `1`. If the recovery itself fails it logs `failed-rollback` and
keeps the ciphertext recovery copies (`state/secrets/.rotation.*`, or `state/tls/<id>/.rotation.*`) for manual
repair. `INT` and `TERM` take the same path. Check the log with
`cat tenant/state/history/<id>.secrets.tsv` (columns `time class keys result reason`).

**Verify a rotation.** The command's own smoketest is the verification; a result of `APPLIED: rotated <class>`
means health and smoketest passed with the new values. Run `tenant.sh status <id>` afterwards. For `client` and `tls`,
hand the clients the new values before they connect (see [Handing the pin to a client](#handing-the-pin-to-a-client)).

## TLS

New tenants run the gateway TCP hop and Nakama HTTPS over TLS by default. `provision --no-tls` is the
explicit opt-out and is for local tests only. KCP gameplay requires sealed sessions by default through
`GAMESERVER_SEALED=require` and `TRANSPORT_KEY`, independently of TLS; only `--no-sealed` opts out.

### Why a per-tenant self-signed certificate

Each tenant gets its own self-signed certificate and key, and clients pin the certificate byte for byte.
Reasons:

- It is the pin model the main stack (`docker-compose.tls.yml`, `tls/make-self-signed.sh`) and the
  cloud-test client profile already use, so clients, the smoketest and the runbooks need no new mechanism.
- There is no shared front proxy. A tenant never shares a key or a failure domain with another tenant, and
  the isolation check fails when two tenants share certificate material.
- The gateway hop stays end to end. A TCP front proxy would terminate TLS outside the tenant, and the proxy
  would hold every tenant's key.

Trade-off: replacing a self-signed pin breaks every client that pins the old bytes. `tenant.sh rotate <id> tls
--client-release --apply` makes the replacement a single transactional step (see
[Rotate a secret class](#rotate-a-secret-class)), but it still needs a coordinated client update.

### Provisioning

`provision` generates the pair with `tls/make-self-signed.sh` on the state filesystem and publishes it only
together with the env file and registry row, so a failed provision leaves no certificate behind. The
certificate always carries `DNS:localhost`, `DNS:nakama`, `DNS:gateway` and `IP:127.0.0.1`. Add the names
or addresses remote clients use with `--tls-host <ip-or-dns>` (repeatable; it needs TLS and is refused with
`--no-tls`), because the SANs are fixed at creation.

| Path | Mode | Notes |
|------|------|-------|
| `tenant/state/tls/<id>/tls.crt` | 0644 | public certificate; this is the pin |
| `tenant/state/tls/<id>/tls.key.age` | 0600 | age ciphertext of the private key; the only form of the key on the state disk |
| `$TENANT_RUNTIME_DIR/<id>/tls/tls.key` | 0400, owner `65532:65532` | decrypted key in tmpfs while the tenant runs; the gateway and Nakama run as 65532 and must read it. Removed by `stop`, `deprovision`, `purge` and by any failing `start`, `deploy` or `rotate` |

The runtime key is root-or-`65532` readable only. A non-root operator needs `sudo -n chown 65532:65532`, and
nothing else, see [Non-root runner permissions](#non-root-runner-permissions); without it `provision` refuses
before it creates any state, with or without `--no-tls` (the runtime secret files need the same owner). Nothing
under `state/` is committed, and the scripts never print or log key bytes. `provision` generates the pair in a
temporary directory under the runtime root, encrypts the key and removes the plaintext before it publishes the
certificate directory, so a plaintext `tls.key` never lands in `state/`.

`provision --apply` prints the certificate path and its SHA-256 fingerprint once (public data); `status`
shows the fingerprint again. The env file records `TLS_DIR` and the fixed in-container paths, see
[Env file and secrets](#env-file-and-secrets). `docker-compose.tls.yml` is added to every printed and
executed compose command for the tenant, see [Printed commands](#printed-commands).

### Non-root runner permissions

A non-root runner (the control plane's SSH user on a host, for example) needs exactly one sudo right
for the whole customer lifecycle (`provision`, `start`, `stop`, `deploy`, `rotate`, `deprovision`,
`status`, `logs`):

```
<runner> ALL=(root) NOPASSWD: /usr/bin/chown 65532\:65532 *
```

Do not grant more, and in particular not `ALL`, `true`, `rm`, `shred` or `cat`. What each step does:

| Step | Privileged? | How |
|------|-------------|-----|
| `provision --apply` precheck | probe only | `sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe` asks the policy whether that one command is allowed, without running it or touching the path. Refusal: `Cannot set tenant runtime secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published`, before any state is written. Root skips the probe |
| `start`, `deploy`, `rotate`: publish runtime secret files and the runtime TLS key | yes | `sudo -n chown 65532:65532 -- <temporary file>`, then a rename inside the caller's directory |
| `provision`, `rotate`: generate and encrypt the TLS pair | no | the pair is generated owned by the caller in a temporary directory under the runtime root; the plaintext key is shredded as its owner |
| `stop`, `deprovision`, a failed `start`: remove runtime files | no | plain unlink. Unlinking a file needs write access to its directory, not ownership of the file, so 65532-owned 0400 files go without sudo. Before removing anything the scripts prove that the runtime root and every directory under the tenant's subtree is owned by the caller, has no sticky bit and is not writable by group or others, and that the runtime root and `secrets/` are exactly 0700; otherwise they refuse with `tenant: Refusing to remove tenant runtime files: <path>: <problem>` and remove nothing. `shred` is not used there: it cannot overwrite a file owned by another uid and adds nothing on tmpfs |
| `secrets-migrate` (operator verb, legacy plaintext only) | yes, for a legacy key owned by another uid | `sudo -n cat` and `sudo -n shred`/`rm` of the legacy plaintext; without them it fails naming the missing right (`... is not permitted; run secrets-migrate as root`). Run it as root once; the normal lifecycle never reaches it |

`status` and `logs` need no sudo. `tests/tenant/tenant_test.sh` proves the rule with a sudo shim that
allows only `-n -l /usr/bin/chown 65532:65532 -- <path>` and `-n chown 65532:65532 -- <path>`: a
non-root TLS tenant provisions, starts, stops, starts again and deprovisions with no other sudo call,
and a policy without the chown right (even one where `sudo -n true` passes) refuses provision with
the message above.

### Reuse and deprovision

- `deprovision --apply` moves `state/tls/<id>` to `state/retired/<id>.tls` and the secret store to
  `state/retired/<id>.secrets.age`, beside the retired env file, and removes the runtime directory.
  Nothing else is deleted; both stay ciphertext.
- `provision --reuse-secrets` restores that directory and the retired store, and keeps the certificate and
  key bytes (`tls.crt`, `tls.key.age`), so pinned clients keep working. It refuses a legacy plaintext
  tenant: run `secrets-migrate` first. It never rotates and never regenerates a missing or empty pair: it refuses and asks
  for the original pair, or for `--no-tls` in a local test.
- A certificate directory alone, live or retired, counts as existing state.
- Reusing the secrets of a tenant that had no TLS refuses, because no stored pair exists; use `--no-tls` for
  it, or provision a new id.

### Deploy and the smoketest

`deploy` reads `NAKAMA_TLS_CERT`, `GATEWAY_TLS_CERT` and `TLS_DIR` from the env file. For a TLS tenant it runs
the smoketest against `https://localhost:<NAKAMA_HTTP_PORT>` and adds `-nakama-tls-cert` and
`-gateway-tls-cert`, both with the host path `tls.crt` of the runtime TLS directory (not the in-container path;
the runtime directory is absolute, and a relative `TLS_DIR` is resolved against `backend/deploy`). If TLS is configured but the certificate file is missing,
the dry run warns and `--apply` exits `1` with result `aborted` before any container stops.

### Handing the pin to a client

Give the operator or customer `tenant/state/tls/<id>/tls.crt`, the public file only, and its fingerprint.
Never hand out `tls.key`. The client pins that file as it does for the main stack (see
[NETWORKING.md](../../docs/NETWORKING.md) and `RUNBOOK-CLOUD-VM.md`). The certificate must contain the host the
client dials; recreate the tenant with `--tls-host` if it does not.

## Resource limits

The tenant `up` command enables only `--profile realtime` in
`docker-compose.yml`. It starts these services, including the services without a
profile and the one-shot database-role provisioner:

| Service | CPU variable | Memory variable |
|---------|--------------|-----------------|
| `postgres` | `POSTGRES_META_CPU_LIMIT` | `POSTGRES_META_MEM_LIMIT` |
| `postgres-game` | `POSTGRES_GAME_CPU_LIMIT` | `POSTGRES_GAME_MEM_LIMIT` |
| `postgres-game-roles` | `POSTGRES_GAME_ROLES_CPU_LIMIT` | `POSTGRES_GAME_ROLES_MEM_LIMIT` |
| `nakama` | `NAKAMA_CPU_LIMIT` | `NAKAMA_MEM_LIMIT` |
| `redis` | `REDIS_CPU_LIMIT` | `REDIS_MEM_LIMIT` |
| `gateway` | `GATEWAY_CPU_LIMIT` | `GATEWAY_MEM_LIMIT` |
| `gameserver-dotnet` | `GAMESERVER_CPU_LIMIT` | `GAMESERVER_MEM_LIMIT` |

Each tenant env file carries every `*_CPU_LIMIT` and `*_MEM_LIMIT` default from
`.env.example`, including those for inactive monitoring and storage services.
Commented assignments are included, the last assignment wins, and each limit
appears once, uncommented. Provisioning refuses a template with no limit keys or
an empty final limit value before writing anything. Both dry run and `--apply`
print one sorted `Limits:` line with the resolved defaults.

To override a tenant's limits, edit the corresponding `KEY=value` in
`tenant/state/env/<id>.env`, then re-run its printed `up -d` command. Compose
recreates the affected container with the new limits. Do this before the first
start or repeat it for an existing tenant; provisioning an existing id is refused
unless `--reuse-secrets` is given (which regenerates limits from the template).

Defaults are partly sourced from k8s manifest resource limits and partly
**PROVISIONAL and unmeasured**; `.env.example` records the source for each value.
Manifest limits are sizing choices, not idle measurements. Setting a memory
limit too low OOM-kills a service. These are per-service limits; the combined
stacks still need to fit the host's resources.

## Printed commands

Run from `backend/deploy`. `provision`, `deprovision` and the `start`/`stop` dry runs print
these; `start --apply` and `stop --apply` run the `up -d` and `down` forms. The
`down --volumes` form is only ever printed.

```bash
# File paths only; start prepares these files. Prefer tenant.sh for lifecycle actions.
export TENANT_RUNTIME_SECRETS_DIR=/dev/shm/rpg-mmo-tenants-\<uid\>/\<id\>/secrets

# up
docker compose -p rpg-t-<id> -f docker-compose.yml -f docker-compose.tls.yml \
  -f tenant/compose.runtime-tls.yml -f tenant/compose.runtime-secrets.yml \
  --env-file tenant/state/env/<id>.env --profile realtime up -d

# down (keeps volumes)
docker compose -p rpg-t-<id> -f docker-compose.yml -f docker-compose.tls.yml \
  -f tenant/compose.runtime-tls.yml -f tenant/compose.runtime-secrets.yml \
  --env-file tenant/state/env/<id>.env --profile realtime down

# down and delete volumes (DELETES THE TENANT DATABASES)
docker compose -p rpg-t-<id> -f docker-compose.yml -f docker-compose.tls.yml \
  -f tenant/compose.runtime-tls.yml -f tenant/compose.runtime-secrets.yml \
  --env-file tenant/state/env/<id>.env --profile realtime down --volumes
```

The TLS overlays are present for a TLS tenant and absent for a `--no-tls` tenant.
The runtime secrets overlay is always present. `TLS_DIR` must name the prepared tmpfs TLS directory
when creating containers; the facade sets it automatically. The env file
decides for every verb (`TLS_DIR` set means TLS); only a provision dry run uses its own planned choice
because no env file exists yet.

Two choices to keep:

- **The shared base plus tenant runtime overlays only.** `docker compose` merges `docker-compose.override.yml`
  automatically, but only when no `-f` is given. Passing `-f docker-compose.yml`
  excludes it. The override publishes the default stack's fixed ports (8000, 9000,
  9002, 9101, 9103), which would collide with `dev` and with other tenants.
- **Relative `--env-file`.** On the dev host Docker Desktop's WSL shim cannot translate
  an absolute Linux path. This is the path-translation rule in
  [CICD.md](CICD.md). A relative path from `backend/deploy` works.

Volumes and containers are namespaced by the project name `rpg-t-<id>`, so two
tenants cannot share state.

## Preflight

Unless `TENANT_PREFLIGHT=skip`, provisioning and `start --apply` run `../preflight-isolation.sh`
([source](../preflight-isolation.sh)) with `DEPLOY_ENVIRONMENT=tenant-<id>`,
`RPG_DEPLOY_DIR`, `COMPOSE_PROJECT_NAME`, `COMPOSE_NAME_PREFIX` and
`ISOLATION_PORTS="label:port ..."` for the 18 ports. The script is read only
(`docker ps/inspect/port`, `ss`). A failure fails provisioning with exit 1 before
anything is written. A failure of `start --apply` aborts with exit 1 before Docker runs.

## Security

A tenant runs `docker-compose.yml`, so its game server inherits the runtime hardening
in [SECURITY.md](SECURITY.md): user 65532, read-only root filesystem with a `/tmp`
tmpfs, `cap_drop` ALL, `no-new-privileges`, default seccomp, a `pids` limit of 256, and
the `gameserver-data` (internal) plus `gameserver-edge` networks. Networks are scoped
to the compose project, so each tenant gets its own copies. The preflight script run by
`tenant.sh` contains the check for these settings; it renders base plus override from
its own deploy directory, and was not tested against a tenant stack.

Not inherited, because `docker-compose.override.yml` is excluded: `gameserver-dotnet-map02`.

Not enforced: internet and host egress. The network allowlist has no firewall and the
DOCKER-USER host rule is documented only. Follow-up 13 (database login split) and
Agones fleets are open. SECURITY.md has the exact list.

## Environment overrides

| Variable | Default |
|----------|---------|
| `TENANT_STATE_DIR` | `<deploy>/tenant/state` |
| `TENANT_ENVIRONMENTS_TSV` | `<deploy>/environments.tsv` (read only) |
| `TENANT_ENV_EXAMPLE` | `<deploy>/.env.example` (read only) |
| `TENANT_DEPLOY_ROOT` | `/opt/rpg-mmo-tenants` |
| `TENANT_PREFLIGHT` | `auto` (run preflight); `skip` to omit |
| `TENANT_LOCK_TIMEOUT` | `30` seconds to wait for the state lock; integer `>= 0`, `0` fails at once |
| `TENANT_VOLUME_CHECK` | `auto` (query `docker volume ls`); `skip` bypasses the existing-volume check |
| `TENANT_PORT_CHECK` | `auto` (a fresh or reused-without-row port block skips ports held on this host, see [Live host ports](#live-host-ports)); `skip` allocates from the registries alone. Any other value exits `1` |
| `TENANT_DEPLOY_TIMEOUT` | `120` seconds to wait for health per game server service (`deploy`); integer `>= 1` |
| `TENANT_DEPLOY_POLL` | `2` seconds between health polls; integer `>= 0`, `0` checks once without waiting |
| `TENANT_SMOKE_TIMEOUT` | `120` seconds for the smoketest (`deploy`); integer `>= 1` |
| `TENANT_SMOKE_FLAGS` | empty; extra smoketest flags, split on whitespace, appended after the flags `deploy` builds itself (the TLS pins are added automatically; this is no longer needed for them) |
| `TENANT_SMOKETEST_BIN` | unset; path to a prebuilt smoketest executable used instead of `go run ./cmd/smoketest`, which removes the `go` requirement (`deploy`) |
| `TENANT_PLUGIN_CHECK` | `auto` (`start --apply` refuses without `modules/nakama.so`); `skip` is for offline test harnesses only |
| `TENANT_FIREWALL_SG_ID` | unset; AWS security group id for `endpoint` and `deprovision` with `--firewall aws-sg`; required for apply, `<security-group-id>` in plans |
| `TENANT_FIREWALL_CIDR` | `0.0.0.0/0`; IPv4 source range of the three rules |
| `TENANT_FIREWALL_REGION` | unset; AWS region passed as `--region`; when set must match `^[a-z0-9-]+$`, otherwise exits `2` before env writes or AWS calls |
| `TENANT_AWS_BIN` | `aws`; AWS CLI executable (tests point it at a stub) |
| `TENANT_WATCH_DIR` | `<deploy>/tenant/watch`; directory of `<id>.targets` and `<id>.json`. `tenant.sh` writes it; the platform tenant-watch probe and tenant Prometheus scraper must use the same path |
| `TENANT_PLATFORM_DIR` | unset; absolute path of the runner tree's `backend/deploy`. Operator `.env`: mounts its `tenant/watch` at `/watch-platform` and is read by `tenant.sh check`. `/etc/rpg-mmo/tenant-backup.env`: the nightly backup also reads its registry (optional `TENANT_PLATFORM_SECRETS_IDENTITY`) |
| `TENANT_IMAGE_KEEP` | `3` live images kept per tenant (`deploy`); integer `>= 1` |
| `TENANT_OFFSITE_S3_BASE` | required for backup/restore; `s3://bucket/prefix`; restore appends `/<id>` and replaces ambient `OFFSITE_S3_URI` |
| `TENANT_SECRETS_IDENTITY`, `TENANT_SECRETS_RECIPIENTS_FILE`, `TENANT_AGE_CMD`, `TENANT_AGE_KEYGEN_CMD`, `TENANT_RUNTIME_DIR`, `TENANT_RUNTIME_DEFAULT_PREFIX`, `TENANT_RUNTIME_FS_CHECK` | age identity and recovery recipients, age commands and the tmpfs runtime root (per account by default); defaults and rules in [Operator commands](#operator-commands) |

The tests set these to run in a temp dir. An invalid value of a `deploy` variable exits `1` before any Docker call.

## Tests

```bash
bash backend/deploy/tests/tenant/tenant_test.sh
bash backend/deploy/tests/tenant/deploy_test.sh   # deploy and history only
bash backend/deploy/tests/tenant/endpoint_test.sh # endpoint, firewall plan/apply, deprovision revoke
bash backend/deploy/tests/tenant/restore_test.sh  # offline restore, real helpers with fake tools
bash backend/deploy/tests/tenant/export_test.sh   # offline customer data export, fake docker
bash backend/deploy/tests/tenant/purge_test.sh    # offline purge: proofs, refusals, isolation, record
bash backend/deploy/tests/tenant/labels_test.sh   # tenant labels, log caps, 24 h retention inequality
bash backend/deploy/tests/tenant/logs_test.sh     # offline `logs` verb: isolation, caps, redaction, JSON
bash backend/deploy/tests/tenant/analytics_test.sh # offline `read-analytics-events` verb and its output format
```

`tenant_test.sh` also runs `deploy_test.sh`, `backup_test.sh`, `restore_test.sh` and
`export_test.sh` and `purge_test.sh` as aggregate cases, and also `labels_test.sh`, `logs_test.sh` and `analytics_test.sh`, so the CI tenant command includes all of these suites. The restore
suite covers refusal when writer shutdown flushes data, automatic writer restart,
and the recovery command when that restart fails.

The file prints numbered cases, then `RESULT=PASS` or `RESULT=FAIL` and a case count.
It exits 0 only when every case passes and the count is above 0. It covers id
validation, dry runs, port allocation across 3 tenants with no overlap or
reserved-port hit, fresh distinct secrets, identity keys, duplicate refusal,
resource defaults (including commented and repeated assignments), missing or empty
limit refusal, deprovision cleanup, the deprovision `--apply` refusal while
containers exist (and its `--force` override) and slot reuse. For provisioner v0 it
also covers the re-provision refusal and the `--reuse-secrets` path, `list` and `status`
JSON shape, `start`/`stop` dry run versus `--apply`, and distinct port blocks under two
concurrent provisions. The TLS cases cover: the default dry run (overlay printed, nothing written), `--no-tls`
(no overlay, `TLS: off`), the env keys, file modes and the `65532` owner request, repeatable `--tls-host`,
`--reuse-secrets` keeping the exact certificate and key bytes (live and retired), refusal for a missing, empty
or unreadable stored pair, a certificate directory alone counting as existing state, non-root runs with and
without `sudo -n chown` (including a strict shim that allows only the chown rule through provision, start,
stop and deprovision, and a policy where `sudo -n true` passes but chown does not), no key bytes in output, and the generator refusing to publish a pair without the
required owner. `deploy_test.sh` (also run by `tenant_test.sh` as one case) uses fake
`docker`, `curl` and `go` programs on `PATH` and covers: a good image going live (env key and
history), a broken image rolled back by itself on a failed health check and on a failed
smoketest (env key restored, previous image serving, history `rolled-back`), a failed
rollback (`failed-rollback`), a pull failure (`aborted`, env untouched), a dry run that makes
no call and writes nothing, a concurrent deploy blocked by the lock, retention that keeps the
last N images and spares an image another tenant uses, `history` text and `--json`, and usage
errors. The TLS cases check that `deploy` passes `https` and both pins (the host `tls.crt`, a relative
`TLS_DIR` resolved against the deploy directory), passes none for a plaintext tenant, and aborts before any
stop when the certificate is missing. The isolation tests (`tests/isolation`) add a `tls` check that fails when
two tenants share a certificate directory or certificate bytes. Fixtures and state stay in a `mktemp` directory. A Docker shim
stands in for `docker` and records its calls. `endpoint_test.sh` (36 cases, an AWS stub records every call) checks that
`--apply --firewall aws-sg` opens exactly block indices 0, 2 and 8 for three different blocks and nothing else of the 18
ports, that `deprovision --apply --firewall aws-sg` and `endpoint --close` revoke exactly those three, that
`GAMESERVER_PUBLIC_ADDR` and `TENANT_PUBLIC_HOST` land in the env file, that `status --json` shows the three endpoints
(HTTPS for a TLS tenant), that the dry run and an apply without `--firewall` never call AWS, that bad hosts, group ids and
CIDRs fail before any write, malformed regions exit `2` before writes or AWS calls, changed firewall configuration refuses reapplication without AWS calls or env writes,
same-configuration reapplication permits host changes and preserves the record, applying without `--firewall` preserves
the record, live and retired reuse keep the host and applied record, teardown after reuse revokes the recorded
source range and group, successful revoke clears the record before retirement, close permits a new CIDR and region,
deprovision with a missing env file produces no stderr noise,
duplicate and not-found AWS errors are idempotent, other AWS errors fail, the region and CIDR
reach the commands, and that no script holds an address or group id literal. The tests need no Docker and no network
(`TENANT_PREFLIGHT=skip`, `TENANT_VOLUME_CHECK=skip` where the shim is not used).

## Decision: how a tenant is watched

Issue #567, readiness review section 6.1 condition 5. A tenant stack runs
no Prometheus or Alertmanager (the `realtime` profile only), so a tenant game server or
gateway that dies pages nobody. Decided 2026-12-15, in writing, as the review asked.

Options:

- **(a) The platform Prometheus scrapes each tenant's metrics** through file-based or DNS service
  discovery with a `tenant` label.
- **(b) A `/status` probe per tenant**, run by the platform monitoring stack.
- **(c) An operator checklist**: a person looks at `tenant.sh status` on a schedule.

**Chosen: host-network monitoring combining file_sd scraping with a host-network probe.**

- Tenant metrics ports bind `127.0.0.1` (#560). Host networking lets the scraper and probe reach those
  ports without widening binds or joining tenant networks (#560, `TENANT-ISOLATION.md`).
- The host Prometheus scraper uses generated `<id>.json` file_sd files. It runs with host networking, so
  loopback-only tenant metrics remain private and no tenant port is published. The `.targets` file remains
  the input to the pinned `node-exporter` tenant-watch probe.
- It needs no secret and opens no port: `/status` and `/metrics` are unauthenticated loopback
  endpoints, and the probe publishes nothing.
- An operator checklist alone is rejected because it does not page.

Lifecycle:

| Verb | Effect on `tenant/watch/<id>.targets` and `<id>.json` |
|------|---------------------------------------|
| `provision` | None. A provisioned tenant that never started is not watched (it would page as down) |
| `start --apply` | Written, after compose `up -d` succeeds. A failure to write prints a warning and does not undo the start |
| `stop --apply` | Removed, before compose `down`, so a deliberate stop does not page |
| `deprovision` | Removed with `--apply`, together with the registry row |

A tier upgrade does not rewrite the watch files, and a tenant started before the Nakama and file_sd
change has no `<id>.json`: the `gameserver-map02` target of an upgraded tenant, and every target of an
older tenant, appear only at the next `start --apply`. Until then that tenant is not scraped by
`tenant-scrape`. Stop and purge remove both files; any path that leaves them behind at purge time is
cleaned by `purge --apply`, so a reallocated port block cannot inherit another tenant's labels.

`tenant.sh status` prints `Watch: on|off` and `--json` has `"watched"`. The dry run of `start`, `stop` and
`deprovision` prints both file paths that would be written or removed.

Target file format, one line per service, fields separated by one space:

```text
gameserver 20003 /status
gateway 20001 /metrics
nakama 20010 /metrics
```

Standard tier (20-port row) appends `gameserver-map02 20019 /status`; Starter uses the three lines above.
The ports are the tenant's allocated metrics ports (`GAMESERVER_METRICS_PORT`, `GATEWAY_METRICS_PORT`,
`NAKAMA_METRICS_PORT`, and standard `GAMESERVER_MAP02_METRICS_PORT`). `tenant_watch_register` writes
`<id>.targets` and `<id>.json` with a separate atomic rename for each; JSON groups carry `tenant`, `stack` (`rpg-t-<id>`) and `service`
labels. `gameserver-map02` maps to service `gameserver` in file_sd. Malformed lines and ids are logged and
skipped by the probe. `.targets` remains space-separated `service port path`, without comments.
The file_sd JSON array is generated from those same lines, with one group per target, for example:

```json
[{"targets":["127.0.0.1:20003"],"labels":{"tenant":"example","stack":"rpg-t-example","service":"gameserver","__metrics_path__":"/metrics"}}]
```

All JSON scrape paths are `/metrics`; `/status` is only the game server liveness probe path. Game server
metrics already carry `map_id` to distinguish maps. The generator rejects unknown services, invalid ports,
tenant ids outside `^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$`, and projects other than `rpg-t-<id>`.
Both files are published by temp-file rename with mode 0644, removed on stop/deprovision, and their paths
are printed without writes in dry runs. The tenant scraper reads `*.json`; tenant-watch reads `*.targets`.

The probe runs as the `tenant-watch` service in its **own** compose profile, opt-in per tenant host
(`docker compose --profile monitoring --profile tenant-watch up -d`). It is not in `monitoring`: the CD stack
has no tenants and its bundle does not stage `tenant/watch`. Rules, series and how to check them:
[MONITORING.md, Tenant watch](MONITORING.md#tenant-watch).

**`TENANT_WATCH_DIR` must agree.** `tenant.sh` writes the files to `TENANT_WATCH_DIR` and the
`tenant-watch` service mounts the same variable. Both default to `<deploy>/tenant/watch`; if you set it for
one, set it for the other, or the probe reads an empty directory and watches nothing (no alert fires for that).

**Two registry trees (runner tree).** Tenants the hosting-platform control plane provisions are registered in the
**runner** tree (`<runner-tree>/backend/deploy`, `/srv/hosting-tenants` by default), not in the operator tree.
One host variable, `TENANT_PLATFORM_DIR` (absolute path of that `backend/deploy`), joins the two:

| Where it is set | Read by |
|---|---|
| Operator deploy `.env` (or the environment) | compose: `tenant-watch` and `tenant-scrape` mount `${TENANT_PLATFORM_DIR:-.}/tenant/watch` at `/watch-platform`; `tenant.sh check` |
| `/etc/rpg-mmo/tenant-backup.env` | the nightly `backup-tenants.sh` (see [DISASTER-RECOVERY.md](DISASTER-RECOVERY.md)) |

Unset, the second mount is the operator tree's own `tenant/watch`, so operator-provisioned tenants behave as
before. The probe and Prometheus read `/watch` and `/watch-platform`; the same tenant id in both is probed once
(the operator file wins, a differing duplicate is logged). Setting it is a human-gated operator step followed by
`docker compose --profile monitoring --profile tenant-watch up -d`, which recreates both services. Never commit the
`.env`.

### Tenant watch readiness

`TenantWatchStale` cannot fire for a probe that never started. A host with registered tenants and no
running `tenant-watch` therefore pages nobody (gap 2 of the
[alert webhook coverage drill](drills/2026-12-15-alert-webhook-coverage.md)). `tenant.sh check [--json]`
closes it. It is read-only and needs no `--apply`. It counts the tenants in the registry on this host (the
rows `list` reads, in any state other than retired, purged or deprovisioned) and asks Docker whether
`${COMPOSE_NAME_PREFIX:-rpg}-tenant-watch` is running:

| Registered tenants | Watch | Result | Exit |
|---|---|---|---|
| 0 | any | `Host: READY (no registered tenants; tenant watch not required)` | 0 |
| 1 or more | running | `Host: READY (tenant watch running, N registered tenant(s))` | 0 |
| 1 or more | not running, or Docker unavailable | `Host: NOT READY: tenant watch is not running on a host with N registered tenant(s). Start it: docker compose --profile monitoring --profile tenant-watch up -d (PILOT-ONBOARDING.md step 3.8)` on stderr | 1 |

With `TENANT_PLATFORM_DIR` set (environment, else the deploy `.env`) and its `tenant/state/tenants.tsv` present,
the check also counts the runner tree's tenants (the N above is the sum for the "not running" message) and, when the
watch runs, requires that it mounts `<runner-tree>/backend/deploy/tenant/watch` at `/watch-platform`. Otherwise it
prints `Host: NOT READY: tenant watch is running but does not mount ... at /watch-platform ...` and exits 1:
recreate the profile. A runner registry that exists but is unreadable is NOT READY too, never zero tenants. The
same registry as the operator's is counted once.

`--json` prints `{"ready":bool,"registered_tenants":N,"tenant_watch_running":bool,"reason":"...","platform_tenants":M}`
(`registered_tenants` counts the operator registry only). After a
successful `provision --apply` and `start --apply`, `tenant.sh` runs the same check and prints a loud
`WARNING` block on stderr when the host is not ready. It does not change the exit status of those verbs,
because the mutating action already succeeded. [PILOT-ONBOARDING.md](PILOT-ONBOARDING.md) step 3.8 makes a
passing `check` the evidence that the watch is running. The check proves the container runs; it does not
prove that the probe reads the right directory (`TENANT_WATCH_DIR` must still agree) or that alerts reach
Discord. Query `rpg_tenant_probe_up` as step 3.8 says.

### Additional tenant hosts

Decision, task `alert-coverage` of plan `k3-eng-gaps` (gap 3 of the same drill; this replaces the open
question of how a second tenant host is alerted). A tenant host is any host that runs `tenant.sh`. The
tenant watch is per host: each host's probe reads that host's `tenant/watch` directory and reports to that
host's Prometheus. So:

- **Every tenant host runs the platform `monitoring` and `tenant-watch` profiles**
  (`docker compose --profile monitoring --profile tenant-watch up -d`) with **its own Alertmanager**, whose
  Discord webhook is the same secret as the test VM's (`ALERTMANAGER_DISCORD_WEBHOOK_URL`). Tenant alerts of
  that host (`TenantGameServerDown`, `TenantGatewayDown`, `TenantWatchStale`, the host disk and memory rules)
  page the one on-call channel. `tenant.sh check` is the readiness test on each host.
- **Host down of an additional host is detected by the hosting-platform control plane SSH prober**
  (hosting-platform `docs/operations/host-down-alerts.md`, `adding-a-host.md`), with `ONCALL_WEBHOOK_URL`
  set to the Alertmanager on the test VM. That is loopback, because the control plane runs on the test VM.
  The alert goes through the test VM's Alertmanager to Discord.
- **The external GitHub probe covers the host that runs the control plane itself** (the test VM), through
  `.github/workflows/host-down-probe.yml` ([MONITORING.md, Host-down probe](MONITORING.md#host-down-probe)).
- **Limit:** if the test VM is down, the SSH prober is down with it. The GitHub probe is then the only page,
  and it names the VM only. Additional hosts have no host-down page until the VM is back.

Nothing of this is live: no additional tenant host exists, and neither the SSH prober wiring nor the GitHub
probe has been run against a real host (live work is task `alert-vm`). The coverage table is in
[MONITORING.md](MONITORING.md#host-down-coverage-split).

Limits of v0:

- **Gateway liveness is its metrics listener** (`/metrics`), not the client TCP listener. A gateway
  whose metrics server runs but whose game-facing listener is broken looks up.
- **The probe watches its own host.** It and the tenant files live on the host that runs `tenant.sh`;
  other tenant hosts follow [Additional tenant hosts](#additional-tenant-hosts).
- **A stack whose `monitoring` profile is down watches nothing**, because Prometheus and Alertmanager are not running.
- **`TenantWatchStale` covers a probe that stopped, not one that never ran.** If the `tenant-watch`
  profile was never started, the metric does not exist and no rule fires; `tenant.sh check` reports this
  state, but only when it runs.
- The probe checks that the loopback port answers; it does not check players can join. The deploy smoketest does that.

Capacity columns: the other half of #567, adding capacity columns to `environments.tsv`, is **not done here**.
It belongs to the Sprint 4 Fleet manager epic (placement: how many tenants a host carries and which host a
tenant lands on). Per-tenant metering data stays with the Metering epic. `environments.tsv` is unchanged.

## Limitations

This is a spike. Do not read it as a hosting product.

- **Plain HTTP `/status` probe.** `deploy` health-checks `http://127.0.0.1:<GAMESERVER_METRICS_PORT>/status`.
  The metrics port is not covered by tenant TLS.
- **Certificate rotation needs a client release.** `rotate <id> tls --client-release` replaces the pair
  transactionally, but there is no expiry reminder. The generated certificate expires after `TLS_DAYS` (365 by
  default); replacing it breaks every pinned client until each gets the new file.
- **SANs are fixed at creation.** A client that dials a name or address not given with `--tls-host` fails
  the pin check; the certificate cannot be extended in place.
- **Existing tenants stay plaintext.** A tenant provisioned before TLS became the default has no `TLS_DIR` and
  keeps running without TLS until it is re-provisioned.
- **A signal during the swap does not roll back.** `INT` or `TERM` while `deploy --apply` runs
  releases the lock and never leaves the env file half written (atomic `mv`), but the tenant
  can be left stopped or on the new image. Run `status`, then `deploy` again with the previous
  image.
- **One image for every map.** `deploy` swaps the game server services of the tenant's tier: `gameserver-dotnet`
  for `starter`, plus `gameserver-dotnet-map02` for `standard`. There is no per-map image.
- **Players are disconnected.** The swap stops the game server before starting the new one, so
  connected players drop during the swap and reconnect. There is no rolling or blue-green swap.
- **Smoketest runs on the host.** By default it needs `go` and the `backend/smoketest` sources on the
  machine that runs `deploy`; without them `deploy --apply` aborts in preflight before anything stops. Set
  `TENANT_SMOKETEST_BIN` to a prebuilt smoketest to drop the `go` requirement; `curl` is always required.
- **No CD integration.** Nothing in `cd.yml` provisions, deploys or removes a tenant.
  An operator, or later the platform adapter, runs `tenant.sh` by hand.
- **Purge is local only.** `purge` removes this host's volumes, retired state and local backup
  copies. Off-host backup sets stay until the bucket lifecycle expires them (35 days, then 7 days
  noncurrent); the purge record gives an estimate, not a deletion proof. Anonymous volumes of tenants
  stopped before the ledger existed are not identified and must be reviewed by hand.
- **Single host.** All tenants share one machine, one Docker daemon and one kernel.
  Per-service CPU and memory limits constrain each container, but there is no
  aggregate tenant budget or host admission check; disk and network remain shared.
- **Preflight static check is blind to tenants.** It reads `environments.tsv`, not
  `tenants.tsv`. Only its live checks (containers, ports in use) see a tenant. Tenant
  uniqueness is enforced by these scripts alone.
- **Agones and k3d ports.** The allocator avoids the k3d range 7000 to 7100 and the
  fixed ports listed above. Agones fleets and other cluster ports are not modelled.
  A host running them may need more reserved ports.
- **Per-tenant stack and unused ports.** The printed command enables only
  `--profile realtime`. Per `docker-compose.yml`, a tenant therefore starts
  `postgres`, `postgres-game`, `postgres-game-roles`, `nakama`, `redis`, `gateway`
  and `gameserver-dotnet` (a `standard` tenant adds `gameserver-dotnet-map02`). Grafana (`lgtm`), Prometheus, Loki, Alertmanager, the
  exporters and Alloy sit in the `monitoring` profile, and MinIO in the `storage`
  profile; none runs inside the tenant stack. Every `starter` tenant reserves 18 ports (a `standard` tenant 20, two more of them published), of which 11 are published:
  postgres (1), postgres-game (1), nakama (4), redis (1), gateway (2) and
  gameserver-dotnet (2). The 7 unused ports are still allocated and written to
  the env file as `GRAFANA_PORT`, `PROMETHEUS_PORT`, `OTLP_GRPC_PORT`,
  `OTLP_HTTP_PORT`, `LOKI_PORT`, `MINIO_PORT` and `MINIO_CONSOLE_PORT`.
  Enabling a monitoring or storage profile per tenant was not tried. A tenant
  stack still runs no Prometheus of its own, but the host's platform stack now probes
  it and alerts when it is down; see [the decision](#decision-how-a-tenant-is-watched).
  The probe is liveness only: there are no per-tenant dashboards, metrics history or
  logs.
- **Secrets at rest on the host.** The state directory holds age ciphertext, but the secrets are still
  plaintext in protected tmpfs files and in service process memory or argv. Tenant Docker configuration
  contains file paths and wrapper names only after every legacy container is recreated; an identity kept on the same disk does not
  stop theft of the whole disk. There is no vault and no scheduled rotation. The full list is in
  [Secrets at rest](#secrets-at-rest). Tenants that were not yet migrated are refused by `start`, `deploy` and `rotate`.
- **Backups exist, restore is not drilled.** `tenant/backup-tenants.sh` backs up each
  registered tenant's meta DB, game-state DB and Redis, encrypted, off host, with a manifest
  and a failure alert ([DISASTER-RECOVERY.md](DISASTER-RECOVERY.md#per-tenant-backups)).
  It ran once on the cloud test VM for a throwaway tenant
  ([drill](drills/2026-12-14-tenant-backups.md)); the shipped systemd timer is
  installed by the operator and is not running on that VM now. **Restoring a tenant from its
  set is UNTESTED** (task 10.6). The volume removal command and `deprovision` still run no
  backup: run `backup-tenants.sh` first (see [Teardown order](#teardown-order)). The tenant
  list comes from `tenants.tsv` until the control plane store (E1 1.1) exists, and no tenant
  lock is taken during a run.
- **Tenant capacity per host is measured for one host shape only.** The 100-slot limit is a
  port-scheme limit, not a capacity claim. Starter stacks on a dedicated `c7i-flex.large`
  (2 vCPU / 3 812 MiB, no swap) bracketed at 6 loaded (25 sealed bots each) last pass / 7 first
  fail on tick, and 9 idle last pass / 10 first fail because Docker Compose ran out of
  predefined address pools (`all predefined address pools have been fully subnetted`) under
  these scripts (runs `dens-20261217-*`, `docs/measurements/2026-12-17-tenant-density.md` §14,
  `docs/TIER-SIZING.md` 3.3). That is a bracket for one shape and mix, not a capacity, and no
  other host shape was run. See the per-server capacity warning in the module `CLAUDE.md`.
- **Firewall: AWS security groups only.** `--firewall aws-sg` is the only apply mode. For any other cloud
  `endpoint` prints the plan (port and protocol per rule) and the operator applies it by hand.
- **Host firewall not managed.** The cloud rules are the only layer `endpoint` changes. The host's
  `DOCKER-USER` / iptables rules are not managed, and Docker publication binds are governed by `BIND_INTERNAL`.
- **Public address.** `provision` still writes `GAMESERVER_PUBLIC_ADDR=:<port>`; the public host
  comes from `endpoint --host` and needs a game server restart. The tool does not create DNS records or check that the
  host resolves to the machine.
