# Status page deployment evidence

All timestamps UTC. VM address and operator IP are redacted; public status hostname uses sslip.io.

## Deployment

- 2026-12-16 22:53Z: Both deploy-hold files were absent after repeated read-only checks. Took `/var/lib/rpg-deploy-control/deploy-hold` as `status-page-worker`, task `status-page`, expiry `2026-12-16T23:55:00Z`.
- Checked manual `.env`: `BIND_INTERNAL_NONWILDCARD`.
- Disk before pull: 1.5 GB free; after pinned Uptime Kuma image pull: 306 MB free (later 498 MB). No prune or removal of other-stack data.
- Ran `docker compose --env-file .env -p rpg-mmo-meta --profile status up -d --no-deps status-page`; container `rpg-status-page` is running on loopback port 3005 with persistent `rpg-mmo-meta_status-page-data`.
- Initialized Kuma admin over the VM loopback Socket.IO setup flow. Password remains in root-only `/root/kuma-admin-password` and is not recorded here.
- Added and reloaded the Caddy site `status.16-178-84-194.sslip.io`; `caddy validate` returned `Valid configuration`.

## Provisioning checks

Commands (run on VM):

```text
sudo env KUMA_USERNAME=admin KUMA_PASSWORD_FILE=/root/kuma-admin-password bash status/run.sh /root/status-hosts.tsv --url http://127.0.0.1:3005 --dry-run
```

First connected dry run created 8 monitors and one page. A second dry run was idempotent:

```text
unchanged monitor: Control plane health
unchanged monitor: StudioHub HTTPS
unchanged monitor: Test cloud gateway
unchanged monitor: Test cloud Nakama
unchanged monitor: Manual gateway
unchanged monitor: Manual Nakama
unchanged monitor: Dedicated stopped gateway
unchanged monitor: Dedicated stopped Nakama
unchanged page: rpg-status
```

## Public API evidence

`GET https://status.16-178-84-194.sslip.io/api/status-page/rpg-status` returned groups Control plane, Portal and Hosts. Heartbeat summary from `/api/status-page/heartbeat/rpg-status`:

```text
Control plane / Control plane health: status 2 (down)
Portal / StudioHub HTTPS: status 1 (up)
Hosts / Test cloud gateway: status 1 (up)
Hosts / Test cloud Nakama: status 1 (up)
Hosts / Manual gateway: status 1 (up)
Hosts / Manual Nakama: status 2 (down)
Hosts / Dedicated stopped gateway: status 2 (down)
Hosts / Dedicated stopped Nakama: status 2 (down)
```

Admin paths were checked publicly: `/dashboard` and `/api/setup` both returned HTTP 404. TLS was served by Caddy with a public ACME certificate (verified by Caddy certificate logs and browser curl without `-k`).

Incident banner attempt: `curl -s -o /tmp/incident.out -w '%{http_code}' -X POST https://status.16-178-84-194.sslip.io/api/status-page/incident ...` returned HTTP 404 because write APIs are intentionally not public. No banner was created; it was therefore not possible to unpin one through the public endpoint. Operator procedure remains tunnel-only admin.

## Fixes needed in repo

The committed `backend/deploy/status/run.sh` used `--tmpfs /tmp:rw,nosuid,nodev,size=256m`. On this VM Docker's tmpfs is `noexec` by default, so `/tmp/venv/bin/pip` failed with `Permission denied`. VM-only diff applied:

```diff
- --tmpfs /tmp:rw,nosuid,nodev,size=256m \\
+ --tmpfs /tmp:rw,exec,nosuid,nodev,size=256m \\
```

Dispatch the minimal repository fix; no repository file was edited by this worker.

## Rollback

Stop only the status service with `docker compose --env-file .env -p rpg-mmo-meta --profile status stop status-page`; remove the Caddy status block and reload from `/home/ubuntu/studio-hub/Caddyfile.status-backup`; retain or remove the status volume only after owner approval. The hold must be cleared after verification.

Incident exercise completed through the tunnel-only Socket.IO API (VM commands): `postIncident("rpg-status", {title:"Status page verification", content:"Temporary verification banner.", style:"info"})` returned `ok:true`, incident id 1, pin true; `unpinIncident("rpg-status")` returned `ok:true`. Public API then reported no pinned incident.

TLS verification from the owner PC reported issuer `Let's Encrypt (YE1)`. The manual Nakama monitor is down because its endpoint presents the stack's self-signed certificate; this is recorded as a limitation rather than disabling TLS verification. The control-plane health target is down because the configured health path is not exposed at the selected listener.

The status container was healthy at final check. The status-page deploy hold was cleared after verification; both hold paths were confirmed absent.
