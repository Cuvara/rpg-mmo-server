# Drill 2026-12-24: `rpg-node-exporter` recreated so the textfile collector works

Task `s13-platform-gaps/srv-node-exporter-textfile`. This record covers why the metric `rpg_tenant_probe_up` never
reached Prometheus on the cloud test VM, the read-only diagnosis, the recreate of the container `rpg-node-exporter`
from the current compose file, and the check that Prometheus now scrapes the series. It contains no IP address, host
name, instance id, security group id, URL or key path: the VM is `<vm-host>`. All times are UTC, on 2026-12-24.

## Symptom

The drill [2026-12-24-tenant-watch-restart.md](2026-12-24-tenant-watch-restart.md) restarted `rpg-tenant-watch` and
found that its textfile output did not reach Prometheus: `rpg_tenant_probe_up` and
`rpg_tenant_watch_last_run_timestamp_seconds` returned an empty result, while `up{job="node"}` was 1. That record left
the recreate of `rpg-node-exporter` as a follow-up. This task does it.

## Diagnosis (read-only)

Read-only inspection 1 at 13:12:32Z (`docker inspect`, a Prometheus query, both deploy hold files, `df`).

- `rpg-node-exporter` was created on 2026-12-10 at 04:14:56Z and started on 2026-12-14 at 14:48:04Z. It was running,
  `RestartCount=0`, image `quay.io/prometheus/node-exporter:v1.10.2`.
- Its args had no `--collector.textfile.directory`.
- Its mounts were three read-only binds: `/` to `/rootfs`, `/proc` to `/host/proc`, `/sys` to `/host/sys`. There was no
  `/textfile` mount. `docker exec rpg-node-exporter ls /textfile` returned `ls: /textfile: No such file or directory`.
- The compose labels show project `rpg-mmo-meta`, the working dir `backend/deploy` of the VM checkout, and the files
  `docker-compose.yml`, `docker-compose.override.yml`, `docker-compose.tls.yml`, `docker-compose.override.tls.yml`
  (compose 5.8.1). The config hash prefix was `b5c92874`.
- `rpg-tenant-watch` was running with `RestartCount=0` since 07:20:13Z. The volume `rpg-mmo-meta_tenant-watch-textfile`
  exists.
- Prometheus: `rpg_tenant_probe_up` returned an empty result. `up{job="node"}` was 1 (the node-exporter target).
- Free disk: 13G of 48G (75% used).

Cause: the container was started on 2026-12-14, before the compose file added the `tenant-watch-textfile:/textfile:ro`
mount and `--collector.textfile.directory` (2026-12-15). The meta deploy (`stack.sh up`, `--profile realtime`) never
recreates containers of the `monitoring` profile, so the compose change never reached this container.

## Compose check (read-only, no repo change)

Read-only inspection 2 at 13:15:34Z.

- The VM checkout was at `c4919b92` (develop) and `docker-compose.yml` had no local change. It has
  `--collector.textfile.directory=/textfile`.
- `docker compose ... --profile monitoring config node-exporter` shows the textfile arg and the volume
  `tenant-watch-textfile` mounted at `/textfile`. Its config hash prefix is `d04f1a03`, different from the running
  `b5c92874`.
- The compose file of this branch has the same service definition. **The compose is correct: no repository fix and no
  new test is needed.** Only the running container was out of date.
- `up --dry-run -d --no-deps --force-recreate node-exporter` listed only `Container rpg-node-exporter
  Recreate/Recreated/Starting/Started`, nothing else.
- Prometheus rules API before the recreate: group `tenant-watch` with `TenantGameServerDown`, `TenantGatewayDown` and
  `TenantWatchStale`, health `ok`, state `inactive`, no error. With no series these rules could never fire.

## Recreate

Run under the deploy hold, in `backend/deploy` of the VM checkout, with the same project and file set as the container
labels (the `stack.sh` default-stack TLS file list):

```sh
docker compose -p rpg-mmo-meta \
  -f docker-compose.yml -f docker-compose.override.yml \
  -f docker-compose.tls.yml -f docker-compose.override.tls.yml \
  --env-file .env --profile monitoring \
  up -d --no-deps --force-recreate node-exporter
```

Start 13:16:59.262Z, end 13:17:00.056Z, exit code 0. Output: Recreate, Recreated, Starting, Started, for
`node-exporter` only.

| | Before | After |
|---|---|---|
| Args | `--path.procfs`, `--path.sysfs`, `--path.rootfs`, `--collector.filesystem.mount-points-exclude=...` | same, plus `--collector.textfile.directory=/textfile` |
| Mounts | binds `/` to `/rootfs`, `/proc` to `/host/proc`, `/sys` to `/host/sys` (read-only) | same three binds, plus volume `rpg-mmo-meta_tenant-watch-textfile` to `/textfile` (`rw=false`) |
| Config hash prefix | `b5c92874` | `d04f1a03` (matches the compose config) |
| Created | 2026-12-10 04:14:56Z | 2026-12-24 13:16:59.559Z |
| Started | 2026-12-14 14:48:04Z | 2026-12-24 13:16:59.875Z |
| State | running, `RestartCount=0` | running, `RestartCount=0` |
| Image | `quay.io/prometheus/node-exporter:v1.10.2` | unchanged |

`ls -l /textfile` in the new container shows `tenant_watch.prom`, 624 bytes, mtime 13:16. `rpg-tenant-watch` was not
touched (still running, `RestartCount=0`). No volume was removed and no other service was touched.

## Prometheus check

Checked at 13:19:25Z.

Expected first: 3 series of `rpg_tenant_probe_up` (tenant `bklaunch`, services `gameserver`, `gateway`, `nakama`), each
with value 1, as `tenant-watch` wrote them at 07:22Z.

- `rpg_tenant_probe_up`: 3 series, job `node`: `{tenant="bklaunch", service="gameserver"}` 1, `{service="gateway"}` 1,
  `{service="nakama"}` 1. This matches the expectation.
- `rpg_tenant_watch_targets`: 3.
- `time() - rpg_tenant_watch_last_run_timestamp_seconds`: 12.2 s (fresh).
- `node_textfile_scrape_error`: 0. `up{job="node"}`: 1.
- Rule group `tenant-watch`: `TenantGameServerDown`, `TenantGatewayDown` and `TenantWatchStale`, all health `ok`, state
  `inactive`, last evaluation 13:19:11Z, no `lastError`. The query `time() - rpg_tenant_watch_last_run_timestamp_seconds >
  120` returns 0 series (not stale). The rules now evaluate over real series. `inactive` is correct because every probe
  is 1.

## Windows

SSM Run Command returned `AccessDenied` at 13:05Z (nothing ran), so access was SSH with a temporary /32 ingress rule and
an EC2 Instance Connect key push. The pushed key was deleted after the window.

| What | Start | End |
|---|---|---|
| Temporary SSH ingress rule `temp-s13-srv-node-exporter-textfile-20261224T131038Z` (/32) | 13:10:55Z | 13:21:53Z |
| Read-only inspection 1 (`docker inspect`, Prometheus query, hold files, `df`) | 13:12:32Z | about 13:12:40Z |
| Read-only inspection 2 (checkout, compose config, `up --dry-run`, rules API) | 13:15:34Z | about 13:15:45Z |
| Deploy hold, both files (shared and legacy; expiry 13:26:59Z, owner `s13-lead`) | 13:16:59.255Z | 13:19:25.293Z |

- The rule was revoked at the end time above. A describe call afterwards shows 0 rules with that description.
- Both hold files were absent before the hold and after clearing it.
- No `Runner.Worker` process at 13:12Z and 13:15Z: no CI job was running.
- No `rpg-t-*` container before or after: no tenant was created or removed.
- Free disk: 13G of 48G (75% used) before and after.

## Limitations / follow-up

- **Monitoring-profile changes need a manual recreate.** The meta deploy (`stack.sh up`, `--profile realtime`) never
  recreates `monitoring`-profile containers, so a compose change to a monitoring service reaches the VM only by a manual
  recreate like this one. This is the same class of incident.
- **No alert for a missing series.** The tenant-watch rules are silent when the series is absent: from 2026-12-15 to this
  recreate the missing mount raised no alert. A rule such as `absent(rpg_tenant_watch_last_run_timestamp_seconds)` on
  hosts with the tenant-watch profile would catch it. Not done in this task.
- **SSM Run Command is `AccessDenied` on this instance.** Access needs the temporary security group rule.
