# Tenant purge live drill, 2026-12-15

Status: **PASS**. All times UTC. Revision under test:
`82352800fc5a89a985b6fb70a30b2b1547115b54` (committed snapshot).

## Plan

Use an isolated `git archive HEAD backend` snapshot at `~/purge-drill/rpg-mmo-server`
on the existing test VM, accessed as `ubuntu@<vm>` with `<key>`. Preserve the VM's
checkout, manual stack, CD stack and other tenants. Reuse existing images.
Provision only throwaway tenant `tpurge1215`; inspect service mounts and the
anonymous-volume ledger; stop and restart once; export; stop; deprovision;
prove purge refuses an active tenant; dry-run and apply purge with the verified
export manifest. Capture host-wide and tenant-scoped volume inventories before
and after, active/retired env state, registry rows and local backup state.

Check both deploy-hold paths and CD activity before mutation, take a bounded
shared hold, and release only this drill's hold. Never prune globally. Clean up
the snapshot, export, throwaway resources and local helper/archive artifacts.
Stop and report a defect without changing implementation code.

## Preflight

- Initial attempt stopped before mutation: another task held the shared VM.
- Resumed at 16:05:08: both hold paths absent; latest five CD runs completed
  successfully. Existing SSH key works. `/usr/bin/python3` and `/usr/bin/flock`
  are available.
- Snapshot copied at 16:08:05. No tenant has been provisioned yet.
- The committed snapshot did not contain `modules/nakama.so`; the documented
  `start --build-plugin --apply` path built it on the VM. This was a setup step,
  not a code change.

## Results

The completed run used `tpurge1215b` (the first `tpurge1215` run was also
cleaned up). The second run's complete evidence is in the adjacent evidence
directory.

| UTC | Step | Result |
|---|---|---|
| 16:19:28 | Baseline | 37 Docker volumes; zero tenant volumes; baseline container inventory saved. |
| 16:19:28–16:19:41 | Provision/start | Exit 0. Six long-lived services started. The exited `postgres-game-roles` service mounted anonymous volume `5a439c...f4db` at `/var/lib/postgresql/data`; the ledger recorded it. |
| 16:19:44 | `stop --apply` | Exit 0. Host volume count 41 to 40; the anonymous volume was removed and the ledger disappeared. |
| 16:19:55 | Start again | Exit 0. Host count returned to 41; a new anonymous volume was ledgered. |
| 16:19:55 | Export | Exit 0. Manifest and five checksums verified `OK`; export files were written under the drill scratch root. |
| 16:19:55 | Running purge refusal | Exit 1: `Tenant is still registered; deprovision first`. |
| 16:20:01 | Stop/deprovision | Exit 0. Host count 41 to 40; registry row removed; env and TLS moved to retired state. |
| 16:21:26 | Purge dry run | Exit 0, JSON `state=planned`; three named volumes, retired env/TLS and backup subtree still listed as planned for removal. |
| 16:21:27 | Purge apply | Exit 0, JSON `state=purged`; all three named volumes removed, retired env/TLS removed, and the local backup copy removed. |
| 16:21:28 | Post-check | 37 volumes, exact baseline and final container inventories, tenant volumes/containers/env/registry/backup absent; main stack health 5/5 OK. |

The first attempt used the default `/var/backups/rpg-mmo-tenants`, which is not
writable by `ubuntu`; the successful run set `TENANT_BACKUP_ROOT` to the
drill-local backup root. This preserves the host's configured backup tree and
demonstrates local-copy deletion. Off-host sets were not queried or deleted.

## Commands and evidence

The VM commands followed the plan above and used only `<vm>` and `<key>`
placeholders in this record. The snapshot was copied with `git archive HEAD
backend`; no VM checkout was changed. Evidence files record volume inventories,
container inventories, anonymous ledgers, the purge record, and command output.
[`run.log`](2026-12-15-tenant-purge/run.log) ends at deprovision: a helper's
attempt to hash the retired TLS key failed because it is owned by UID 65532.
The helper was corrected by dropping that unnecessary hash check; no tenant
code changed. The final results below were captured by the subsequent command.
No IPs, secrets, keys or account identifiers are present here.

```bash
# Operator: committed input, copied to an isolated directory
git archive --format=tar.gz --prefix=rpg-mmo-server/ -o snap-purge.tgz 82352800 backend
scp -i <key> snap-purge.tgz ubuntu@<vm>:/tmp/
# VM, after hold checks and acquisition, from snapshot backend/deploy:
export TENANT_BACKUP_ROOT="$HOME/purge-drill/backups"
ID=tpurge1215b
bash tenant/tenant.sh provision "$ID" --apply
bash tenant/tenant.sh start "$ID" --apply
docker ps -aq --filter label=com.docker.compose.project=rpg-t-$ID
# Inspect ALL containers, including the exited roles job, not only docker ps.
docker inspect --format '{{.Name}} {{range .Mounts}}{{.Type}}={{.Name}}:{{.Destination}} {{end}}' <tenant-container>
cat tenant/state/volumes/$ID.anonymous
bash tenant/tenant.sh stop "$ID" --apply
bash tenant/tenant.sh start "$ID" --apply
bash tenant/tenant.sh export "$ID" --dir "$HOME/purge-drill/exports" --apply --json
manifest="$HOME/purge-drill/exports/$ID/20261215T161955Z/manifest.json"
(cd "$(dirname "$manifest")" && sha256sum -c SHA256SUMS)
mkdir -p "$TENANT_BACKUP_ROOT/$ID/drill-copy"
cp "$(dirname "$manifest")/meta.dump" "$TENANT_BACKUP_ROOT/$ID/drill-copy/meta.dump"
bash tenant/tenant.sh purge "$ID" --export-manifest "$manifest" --apply # exit 1
bash tenant/tenant.sh stop "$ID" --apply
bash tenant/tenant.sh deprovision "$ID" --apply
bash tenant/tenant.sh purge "$ID" --export-manifest "$manifest" --json
bash tenant/tenant.sh purge "$ID" --export-manifest "$manifest" --apply --json
# At every checkpoint: docker volume ls -q | sort > <checkpoint>.volumes
cmp baseline.volumes purged.volumes
cmp baseline.containers final.containers
```

| Checkpoint | Host volumes | Tenant named | Tenant anonymous |
|---|---:|---:|---:|
| Baseline | 37 | 0 | 0 |
| First start | 41 | 3 | 1 |
| First stop | 40 | 3 | 0 |
| Restart | 41 | 3 | 1 |
| Second stop / deprovision / dry run | 40 | 3 | 0 |
| Purged | 37 | 0 | 0 |

The first stop's exact volume diff is the sole name in `first.anonymous`;
the second stop's diff is the sole name in `restart.anonymous`. The purge diff
is exactly the three names `rpg-t-tpurge1215b_postgres-data`,
`rpg-t-tpurge1215b_postgres-game-data`, `rpg-t-tpurge1215b_redis-data`.
Both `cmp` commands exited 0: all 37 pre-existing volumes and all 28
pre-existing containers (25 running, three exited) were preserved.
Main-stack health before and after: Nakama, gateway, game server, Redis and
registry all OK (5/5). The export checksum check passed 5/5. One copied
`meta.dump` existed below the local backup subtree before purge; the subtree
was absent afterwards. The [purge record](2026-12-15-tenant-purge/purge-record.json)
marks the three named volumes, retired env/TLS and backup subtree `removed`.

Cleanup completed at 16:22:10Z: both deploy-hold paths absent, the snapshot,
exports, backup root, evidence and tenant state removed from the VM; no tenant
containers or volumes remained.

## Verdict

PASS: the tenant's anonymous and named volumes, env/TLS state, registry row and
local backup copy were removed; all pre-existing host volumes and containers
stayed intact. No other registered customer tenant was present, so preservation
of a second live customer tenant was not exercised. Deprovision and purge saw
zero anonymous volumes because stop had already removed them; direct anonymous
removal by those two verbs is covered by the separate offline verification.
No test suite was run in this documentation worker. No off-host sets were
created; the record contains the 35-day current / seven-day noncurrent policy,
but expiry of an actual remote set was not exercised.
