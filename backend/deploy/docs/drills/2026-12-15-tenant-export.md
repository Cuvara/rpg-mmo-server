# Tenant customer export drill, 2026-12-15: export a throwaway tenant and restore it with plain pg_restore

Plan `s4-a-tenant-export`, task `tenant-export` (hosting-platform backlog E9 9.4-9.6). Procedure under
test: [TENANTS.md, Customer data export](../TENANTS.md#customer-data-export) through `tenant/tenant.sh export`
(`tenant/export-tenant.sh`). The owner approved AWS work for this sprint (H-S4-1); the task
dispatch names this live check. This drill uses only the existing test VM and a throwaway tenant.
All times are UTC.

Status: **PASS**. Section 1 was written before the first live step; sections 2 to 5 record the run.

## 1. Plan (written before the first live step)

### 1.1 State and target

- Repository `rpg-mmo-server`, branch `feat/deploy/tenant-export-tenant-export`, input revision
  `fa2b6849` (the export verb, its documentation and its offline tests). The scripts go to the VM as a
  `git archive` snapshot of `backend/` under `~/exp-drill/`. The VM's `develop` checkout and its
  `~/rpg-mmo-server` directory are not changed. Nothing is pushed.
- Host: the cloud test VM `rpg-test` (`i-0e0b34428ab071e3c`, m7i-flex.large, `ap-southeast-2`). It also
  runs the manual stack, the CD stack (`rpg-tc-*`) and `studio-hub-*`. This drill does not touch them.
  The tenant reuses the images that already exist there (`rpg-mmo/gateway:dev`,
  `rpg-mmo/gameserver-dotnet:dev`), so no image is rebuilt or retagged.
- Tenant: throwaway id `exp1215`, default TLS. Ports and compose project come from the snapshot's own
  registry, which starts empty.
- Scratch restore target: one container from `postgres:16.4-alpine` (the tenant's image), on the VM, no
  published port, removed after the check.
- SSH: the existing operator key and rules. No SSH rule is added or revoked. The operator address is
  never written to a file, log or commit.

### 1.2 Data

| Store | Load | Why |
|---|---|---|
| `nakama` (meta) | one real account created through the Nakama HTTPS API (`/v2/account/authenticate/device`) | proves the export holds data written by the product |
| `nakama.users` | 1,000 synthetic users | row counts above trivial |
| `nakama.storage` | 3,000 objects (3 per synthetic user) | same |
| `gamestate.player_states` | 5,000 rows | same |
| marker | one `storage` object whose value is the string `EXPORT-DRILL-MARKER-<random>` | positive control for the secret grep: the same grep finds the marker |

Redis is not exported (the manifest lists `redis` under `excluded`), so nothing is loaded into it.

### 1.3 Expected values (written before running)

| Step | Expected |
|---|---|
| Preflight | Both deploy-hold paths absent; 25 running containers, 28 in total; no `rpg-t-*` container |
| Dry run `export exp1215 --dir <root>` | Exit 0; prints the plan and `PLAN_COMPLETE`; the export root does not exist afterwards (0 files, 0 directories written) |
| `export exp1215 --dir <root> --apply --json` | Exit 0 in under 30 s; stderr carries `EXPORT_COMPLETE`; stdout is one JSON object with `state":"exported"`, six files named in the summary schema (`meta.dump`, `meta.sql`, `gamestate.dump`, `gamestate.sql`, plus `manifest.json` and `SHA256SUMS` on disk) |
| Permissions | Export root, tenant directory and stamp directory mode 700; every file mode 600 |
| `sha256sum -c SHA256SUMS` | 5 lines `OK` (four data files and `manifest.json`), exit 0 |
| Manifest | `schema=rpg-mmo.tenant-export/1`, `tenant_id=exp1215`, `created_at` within the run, versions of the two Postgres servers `16.4`, per-file sha256 equal to `sha256sum`, `excluded` lists `redis`, `secrets`, `tls`, `object-storage` |
| Plain `pg_restore` of `meta.dump` and `gamestate.dump` into a scratch `postgres:16.4-alpine` with `--no-owner` | Exit 0, no error lines, two databases |
| Row counts | For every user table of both databases, `count(*)` in the scratch database equals the source; `player_states` 5,000, `storage` at least 3,001, `users` at least 1,002 (system user, real account, 1,000 synthetic) |
| Secrets | 0 hits across the six files for each secret value of the tenant env file (`JWT_SECRET`, `JOIN_TOKEN_SECRET`, `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `TRANSPORT_KEY`, the Postgres and Redis passwords, the console password); the positive control (the marker) hits in `meta.dump` and `meta.sql` |
| Other tenants | The export names only `exp1215`; no other tenant id, prefix or database name appears; no other tenant exists on the snapshot registry |
| Cleanup | Export root, scratch container, tenant containers, volumes, networks, retired env file and snapshot removed; the container inventory hash and `stack.sh health` of the existing stacks equal their baseline |

Pass criteria: the criteria of the two acceptance rows of the task that this drill can show: the export
restores with standard `pg_restore` and every row count matches; no secret value appears in any exported
file.

### 1.4 Safety

- Read both deploy-hold paths first. Take the hold at `/var/lib/rpg-deploy-control/deploy-hold` as
  `owner=s4-a-tenant-export`, `task=tenant-export` with a short `expires`, while changing or timing
  anything on the VM; clear it after. Wait if another task holds it or a CD run is in progress.
- Kill nothing by image name. Remove only containers, volumes and networks that carry the drill's
  compose project `rpg-t-exp1215` or the drill's scratch container name.
- No secrets, account ids, bucket names or addresses in this record.

## 2. Results

All times are UTC on 2026-12-15, on the VM's clock.

| Time | Step | Result |
|---|---|---|
| 06:15:18 | Preflight | Both deploy-hold paths absent; 25 running and 28 total containers (name, id and image hash `d000b2bfe85f44ca`); `stack.sh health` 5/5 OK on the existing checkout; no `rpg-t-*` container |
| 06:16:26 | Hold | `owner=s4-a-tenant-export`, `task=tenant-export`, expires 06:16:26 plus 90 min |
| 06:16:27-06:16:33 | `tenant.sh provision exp1215 --apply` | Exit 0; ports 20000-20017 free; env file mode 600 |
| 06:16:34-06:16:45 | `tenant.sh start exp1215 --build-plugin --apply` | Exit 0 in 11.5 s; six services running, one-shot roles job exited 0; data containers healthy |
| 06:17:18 | Data load | Real Nakama device account (`authenticate/device` returned HTTP 200), 1,000 synthetic users, 3,000 storage objects plus 1 marker, 5,000 `player_states` rows |
| 06:17:30.153 | Dry run | Exit 0, `PLAN_COMPLETE`, JSON `"state":"planned"`; export root absent afterwards |
| 06:17:30.187 | `export exp1215 --apply --json` | Exit 0 in **1.40 s**; `EXPORT_COMPLETE`; JSON `"state":"exported"` |
| 06:17:31-06:18:10 | Verification | Sections 2.1 to 2.4 |
| 06:18:10-06:18:41 | Cleanup | Section 4 |

### 2.1 Files

| File | Bytes | Mode |
|---|---:|---|
| `meta.dump` (custom format) | 301,553 | 600 |
| `meta.sql` (plain) | 1,237,538 | 600 |
| `gamestate.dump` (custom format) | 185,104 | 600 |
| `gamestate.sql` (plain) | 446,949 | 600 |
| `manifest.json` | one line, schema `rpg-mmo.tenant-export/1` | 600 |
| `SHA256SUMS` | five lines | 600 |

The export root, the tenant directory and the stamp directory (`<root>/exp1215/20261215T061730Z`) were
mode 700. `sha256sum -c SHA256SUMS`: five lines `OK`, exit 0. The manifest parsed as JSON, named
`exp1215`, listed server version `16.4` for both databases, `pg_dump (PostgreSQL) 16.4`, the Nakama,
game server and gateway image tags, and `excluded` `["redis","secrets","tls","object-storage"]`. Its
per-file sha256 values equal the ones in the stdout summary.

### 2.2 Restore with standard tools

A scratch container (`postgres:16.4-alpine`, no published port, random password) took
`pg_restore --no-owner --exit-on-error -d <db>` of each custom-format dump into a new empty database.
`pg_restore (PostgreSQL) 16.4`. Both restores exited 0; together with the container start they took
**4.4 s**.

| Database | User tables | Source equals restored (exact `count(*)` per table) |
|---|---:|---|
| `meta` (Nakama) | 20 | yes, all 20 (`users` 1,002, `storage` 3,002, `user_device` 1, `leaderboard` 1, `setting` 1, `migration_info` 19, the other 13 tables 0) |
| `gamestate` | 8 | yes, all 8 (`player_states` 5,000, `schema_migrations` 4, the other six 0) |

The row-content md5 (`md5(string_agg(t::text, E'\n' ORDER BY ...))`) also matched for `storage`
(`113c9301e7e817d674e48f02df349ac4`), `users` (`2deaaa7d3c3d6dc4a447e6f01a8f267a`) and `player_states`
(`76fdb7af13c9e487b7dad15d45c2c346`). The plain `.sql` files contain 0 `OWNER TO` lines.

### 2.3 Secrets and other tenants

| Check | Result |
|---|---|
| Each secret-like value of the tenant env file (21 keys with a value of 8 or more characters: JWT, join token, Nakama server, HTTP and console keys, transport key, Postgres, game, app and Redis passwords, MinIO and Grafana credentials, TLS paths) searched with `grep -F` in all six files and in the decompressed text of both custom dumps | **0 hits** |
| PEM private-key header in any file or decompressed dump | none |
| Positive control: the random `EXPORT-DRILL-MARKER-...` value stored in `storage` | 1 hit in `meta.sql`, 1 in the decompressed `meta.dump`, 0 in `gamestate.sql` (as expected) |
| Other stacks' names (`rpg-tc`, `rpg-mmo-meta`, `studio-hub`) and tenant prefixes (`rpgt-`, `rpg-t-`) in the SQL and decompressed dumps | 0 hits each |
| Tenants in the snapshot registry | 1 (`exp1215`); the export names only that tenant |

The decompressed text was searched because a custom-format dump compresses its table data, so a raw
`grep` over the `.dump` file alone would miss a value.

### 2.4 Failure paths (live)

| Case | Expected | Observed |
|---|---|---|
| Unknown tenant id with `--apply` | Non-zero exit, nothing written | exit 1, export root not created |
| Tenant game-state database container stopped, `--apply` | Non-zero exit, no partial export left | exit 1, `tenant: Data containers must be running and healthy`, `tenant: Export failed; incomplete export removed`; export root not created. The container was started again before cleanup |

### 2.5 Commands

Placeholders: `<vm>` the test VM's public address, `<key>` the operator key file. The snapshot lives at
`~/exp-drill/rpg-mmo-server`; commands run from `backend/deploy`. The helpers `envget`, `prefix`,
`meta_sql` and `game_sql` are the ones of the [2026-12-15 restore drill](2026-12-15-tenant-restore.md),
section 2.7, with `ID=exp1215`.

```bash
# Operator PC: snapshot of the committed branch, copied to the VM
git archive --format=tar.gz --prefix=rpg-mmo-server/ -o snap.tgz HEAD backend
scp -i <key> snap.tgz ubuntu@<vm>:/tmp/ && ssh -i <key> ubuntu@<vm> 'mkdir -p ~/exp-drill && tar -xzf /tmp/snap.tgz -C ~/exp-drill'

# VM: hold, tenant
sudo -u gha-runner sh -c 'umask 0027; cat > "$1"' sh /var/lib/rpg-deploy-control/deploy-hold <<< $'owner=s4-a-tenant-export\ntask=tenant-export\nexpires=<now+90min>'
bash tenant/tenant.sh provision exp1215 --apply
bash tenant/tenant.sh start exp1215 --build-plugin --apply

# Data: one real account through the product API, the rest by SQL (generate_series)
curl -ksS -u "$(envget NAKAMA_SERVER_KEY):" -H 'Content-Type: application/json' \
  -d '{"id":"exp-drill-device-0001"}' 'https://127.0.0.1:20008/v2/account/authenticate/device?create=true&username=expdrilluser'

# Export
bash tenant/tenant.sh export exp1215 --dir ~/exp-drill/exports                       # dry run
bash tenant/tenant.sh export exp1215 --dir ~/exp-drill/exports --apply --json         # apply
(cd ~/exp-drill/exports/exp1215/<stamp> && sha256sum -c SHA256SUMS)

# Restore check, plain tools only
docker run -d --name exp1215-scratch-pg -e POSTGRES_PASSWORD=<random> postgres:16.4-alpine
docker exec -u postgres exp1215-scratch-pg createdb meta
docker exec -i -u postgres exp1215-scratch-pg pg_restore --no-owner --exit-on-error -U postgres -d meta < meta.dump
# the same for gamestate; then compare count(*) of every table in pg_tables with the source databases

# Cleanup
docker rm -f exp1215-scratch-pg
bash tenant/tenant.sh stop exp1215 --apply
docker compose -p rpg-t-exp1215 -f docker-compose.yml -f docker-compose.tls.yml \
  --env-file tenant/state/env/exp1215.env --profile realtime down --volumes
bash tenant/tenant.sh deprovision exp1215 --apply
rm -rf ~/exp-drill
sudo -u gha-runner rm -f -- /var/lib/rpg-deploy-control/deploy-hold
```

## 3. Findings

1. **Plain restore works without the product.** The two custom-format dumps restored with the stock
   `pg_restore` of `postgres:16.4-alpine`, with `--no-owner`, in a server that had none of the tenant's
   roles. This is the evidence for the acceptance row on restore.
2. **Redis is not in the export, by design.** The manifest says so in `excluded`. The Nakama and game
   state data a customer owns live in the two databases.
3. **The export is fast and small at this size** (1.4 s, 2.2 MB in total for 9,000 data rows plus Nakama's
   own tables). Do not extrapolate the time to a large tenant.
4. **`start` needed no image build.** The existing `rpg-mmo/gateway:dev` and
   `rpg-mmo/gameserver-dotnet:dev` images on the VM were reused, so the fresh-host gap of the restore
   drill did not apply.
5. **Hold-file reading.** `ubuntu` cannot read `/home/gha-runner/deploy-hold`; the check ran through
   `sudo -n -u gha-runner test -e`. Absent.
6. **A health run from a snapshot checkout is not a baseline.** `stack.sh health` run inside the snapshot
   created a `.env` from `.env.example` there and checked default ports, so Nakama read FAIL. The baseline
   above uses the VM's real checkout; the stray `.env` lived only in the snapshot and was removed.

## 4. Cleanup

| Item | State |
|---|---|
| Scratch container `exp1215-scratch-pg` | Removed |
| Tenant `exp1215` | `stop --apply`, `down --volumes` (all tenant volumes and networks removed), `deprovision --apply`; 0 containers, volumes and networks with `exp1215` afterwards; `/opt/rpg-mmo-tenants` was never created |
| Export directory and decompressed scan files | Removed with `~/exp-drill` (plain `rm`; the files held only synthetic data) |
| Snapshot, helper scripts and archive on the VM and on the operator PC | Removed |
| Deploy hold | Cleared 06:18:41; both hold paths absent |
| Existing stacks | Container inventory (28 containers: name, id, image) identical to the baseline hash `d000b2bfe85f44ca`; 25 running; `stack.sh health` 5/5 OK |
| Other tenants | None in the snapshot registry; no `rpg-t-*` or `rpgt-*` container before or after |
| SSH rules | None added or revoked |

## 5. Verdict

| Criterion (section 1.3) | Result |
|---|---|
| Dry run writes nothing | Met: exit 0, export root absent |
| `--apply --json` produces files, manifest and checksums | Met: 1.40 s, six files, `sha256sum -c` 5/5 OK, modes 700 and 600 |
| Custom-format dumps restore with standard `pg_restore` and every row count matches | **Met**: 20 meta tables and 8 game-state tables equal; row md5 equal for three tables |
| No secret, env value or key in any exported file | **Met**: 0 hits for 21 values in the files and the decompressed dumps; the positive control hit |
| No other tenant's or stack's data | Met: 0 hits, one tenant in the registry |
| Failure exits non-zero and leaves no partial export | Met: unknown id and stopped database both exit 1 with nothing written |
| Cleanup, existing stacks unchanged | Met (section 4) |
