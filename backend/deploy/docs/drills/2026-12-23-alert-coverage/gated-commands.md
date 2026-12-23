# Gated command ledger

Owner blanket approval for `secrets` and `shared-infra` was relayed in the dispatch. Each live phase was announced before execution. The SSH identity/target are represented only as `<key>` and `ubuntu@<vm>`; addresses and secret values are intentionally omitted. Exact accepted output is retained in the linked phase files.

| Phase | Commands executed / scope | Outcome |
|---|---|---|
| Access and baseline | `ssh -i <key> -o BatchMode=yes ubuntu@<vm> echo ok`; repeated read-only `docker ps -aq` / `docker inspect --format ...` selecting only id/name/state/start/restarts/image | Access worked; early PowerShell quoting attempts failed; accepted inventory has 31 entries |
| Hold set | Transfer task-specific `hold.py` under `/tmp/alert-vm-drill`; `sudo python3 .../hold.py set /var/lib/rpg-deploy-control/deploy-hold` | Exclusive create and read-back at 14:52:44 UTC |
| Compose preview | From existing deploy directory: `docker compose --profile monitoring --profile tenant-watch config --services`; `docker compose --profile monitoring --profile tenant-watch up --dry-run --no-deps tenant-watch` | Only tenant-watch container and its dedicated volume planned |
| Tenant-watch start | `docker compose --profile monitoring --profile tenant-watch up -d --no-deps tenant-watch` | Started at 14:54:23 UTC |
| Readiness transfer | `scp -i <key> tenant-check-head.tar ubuntu@<vm>:/tmp/alert-vm-drill/`; extract archive only below the exact drill directory | No checkout change; archive expanded to include all three sourced shell files |
| Readiness evaluation | Branch `tenant.sh check` and `check --json`, with real state/watch/environment-registry paths | Accepted exits 0/0, zero tenants, watch running |
| Local tenant list | Branch `tenant.sh list --json` against the same real paths | Empty tenant list, exit 0 |
| Registry discovery | Read-only `docker exec hp-control-plane-db-1 psql`; initial default role failed, compose-declared `hp` / `hosting_platform` succeeded; SELECT only ids/state/tenant placement | One registry host, no placed or unplaced live stack |
| Compose DB identity | `grep` on `/opt/hosting-platform/control-plane/compose.yaml` for declared database user/name | No env file read |
| Watch/collector observation | Selective `docker ps`, `docker inspect` mounts, `find` on watch directory, `docker exec rpg-tenant-watch cat /textfile/*.prom`, limited watch logs | Watch runs and writes heartbeat, zero targets |
| Prometheus queries | `docker exec rpg-lgtm curl` against container loopback query API for tenant series and node textfile error series; initial `wget` unavailable | Queries succeeded with curl; missing heartbeat collection documented |
| Control-plane presence check | Selective Docker env-key presence booleans for `ONCALL_WEBHOOK_URL` and `TENANT_SSH_HOST` | Both unset; values never printed |
| Private route tests | `docker exec hp-control-plane-control-plane-1 node` GET `/-/healthy` through container loopback, host gateway, private Alertmanager container and DNS name | No reachable route; no POST or networking change |
| Startup and health | Filtered `docker logs` for two exact startup messages; namespace GET of `/healthz`, `/health`, `/readyz` | Existing webhook-disabled warning; healthz/readyz 200; health path 404 |
| Burn-in observation | `systemctl show rpg-burn-in-collect.timer`; read JSON sample timestamp/count fields using sudo; read-only newest-file search in earlier record location | Real sample log confirmed under collector path; 135 samples, expected hourly sample present |
| Gateway/closed-port observation | `docker port rpg-gateway`; `sudo ss -H -lnt sport = :<drill-port> \| wc -l` | Documented gateway 8000 public publication; no drill-port listener |
| Repository target secret | SSH `printf` of runtime target piped directly to `gh secret set HOST_PROBE_TARGET --repo Cuvara/rpg-mmo-server` | Set, listed at 15:27:38 UTC |
| Repository webhook secret | SSH `docker exec rpg-alertmanager cat /run/alertmanager-secrets/discord-webhook-url` piped directly to `gh secret set HOST_PROBE_WEBHOOK_URL --repo Cuvara/rpg-mmo-server` | Set, listed at 15:27:44 UTC; no value stored or printed |
| External down drill | Owner-PC `probe_wrapper.py <vm>:<closed-port>`; internal SSH reads webhook in memory; unchanged host-probe sends transition | First setup attempt omitted SSH user and stopped before a probe; accepted run exit 0, one Discord HTTP 200 |
| External recovery drill | Owner-PC `probe_wrapper.py <vm>:8000`, same state file | Exit 0, one Discord HTTP 200 |
| After inventory | Same read-only container fields as baseline | 31 baseline entries unchanged; tenant-watch is the single addition |
| Hold clear | `sudo python3 .../hold.py clear /var/lib/rpg-deploy-control/deploy-hold` | Owner/task/note verified; absent at 15:45:10 UTC |
| Remote cleanup | Python validates exact resolved `/tmp/alert-vm-drill`, refuses symlink, removes only that tree; sudo absence checks of both holds | Drill directory absent; both holds clear |
| Final read-only verification | Checkout revision, DB count-only transaction, real watch textfile and Prometheus heartbeat query | Confirms collection gap and zero additional tenant host |

No control-plane env edit/recreate, Alertmanager POST, networking mutation, security-group mutation, tenant lifecycle mutation, service stop/restart, or workflow dispatch was run. The read-only local AWS security-group request failed with `AuthFailure`; it changed nothing.
