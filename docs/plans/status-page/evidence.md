# Status page deployment evidence

All timestamps UTC. VM address and operator IP are redacted; public status hostname uses sslip.io.

## Deployment

- 2026-12-16 22:53Z: Both deploy-hold files were absent after repeated read-only checks. Took `/var/lib/rpg-deploy-control/deploy-hold` as `status-page-worker`, task `status-page`, expiry `2026-12-16T23:55:00Z`.
- Checked manual `.env`: `BIND_INTERNAL_NONWILDCARD`.
- Disk before pull: 1.5 GB free; after pinned Uptime Kuma image pull: 306 MB free (later 498 MB). No prune or removal of other-stack data.
- Ran `docker compose --env-file .env -p rpg-mmo-meta --profile status up -d --no-deps status-page`; container `rpg-status-page` is running on loopback port 3005 with persistent `rpg-mmo-meta_status-page-data`.
- Initialized Kuma admin over the VM loopback Socket.IO setup flow. Password remains in root-only `/root/kuma-admin-password` and is not recorded here.
- Added and reloaded the Caddy site `<status-host>`; `caddy validate` returned `Valid configuration`.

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

`GET https://<status-host>/api/status-page/rpg-status` returned groups Control plane, Portal and Hosts. Heartbeat summary from `/api/status-page/heartbeat/rpg-status`:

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

Incident banner attempt: `curl -s -o /tmp/incident.out -w '%{http_code}' -X POST https://<status-host>/api/status-page/incident ...` returned HTTP 404 because write APIs are intentionally not public. No banner was created; it was therefore not possible to unpin one through the public endpoint. Operator procedure remains tunnel-only admin.

## Rollback

Stop only the status service with `docker compose --env-file .env -p rpg-mmo-meta --profile status stop status-page`; remove the Caddy status block and reload from `/home/ubuntu/studio-hub/Caddyfile.status-backup`; retain or remove the status volume only after owner approval. The hold must be cleared after verification.

Incident exercise completed through the tunnel-only Socket.IO API (VM commands): `postIncident("rpg-status", {title:"Status page verification", content:"Temporary verification banner.", style:"info"})` returned `ok:true`, incident id 1, pin true; `unpinIncident("rpg-status")` returned `ok:true`. Public API then reported no pinned incident.

TLS verification from the owner PC reported issuer `Let's Encrypt (YE1)`. The manual Nakama monitor is down because its endpoint presents the stack's self-signed certificate; this is recorded as a limitation rather than disabling TLS verification. The control-plane health target is down because the configured health path is not exposed at the selected listener.

The status container was healthy at final check. The status-page deploy hold was cleared after verification; both hold paths were confirmed absent.


## Second run (2026-12-16)

All commands below redact the VM address as `<vm>` and status hostname as `<status-host>`.
The first run above is preserved as its historical record; Kuma status codes are
0 = DOWN, 1 = UP, 2 = PENDING. The first run mislabeled code 2 as down.

### Hold, deployment and provisioning

- Both hold paths were read and absent before work. Acquired the shared hold at
  `2026-12-16T23:23:26Z`, owner `status-page-worker`, task `status-page`, expiry
  `2026-12-17T00:08:26Z`. Its final format was owner/task/expires key-value lines,
  owned by gha-runner:ubuntu, mode 0640. Five latest develop CD runs were completed
  successfully; none was in progress.
- Disk had 58 MB free. The pinned Python launcher image was absent, so no images
  were pulled and no existing data/images were deleted. Updated the VM's
  `/home/ubuntu/rpg-mmo-server/backend/deploy/status/` from HEAD `b21d9be6` using
  scp/install (run.sh, provision.py, requirements.txt, README.md, hosts.example.tsv).
  This replaces the first run's VM-only launcher edit with the committed fix.
- `/root/status-hosts.tsv`: Manual Nakama `ignore_tls=yes`; Control plane health
  `active=no`, description `Not deployed yet`. No inventory targets or credentials
  were printed. Read-only monitor DB verification returned:
  `Control plane health: active=0, ignore_tls=0, description=Not deployed yet`;
  `Manual Nakama: active=1, ignore_tls=1`.
- As the VM also lacked ensurepip, temporary Python dependencies were installed in
  `/dev/shm/status-page-verification/deps`, using requirements.txt, with no pip
  cache. This directory and compilation caches were removed afterward. The
  Docker launcher was syntax checked but was not executed because its image was
  absent and the disk was tight. Direct provisioner invocation used system
  Python with `PYTHONPATH` pointing at the temporary dependency directory.

Commands (VM; credentials loaded internally from the root-only file, never echoed):

```bash
bash -n /home/ubuntu/rpg-mmo-server/backend/deploy/status/run.sh
PYTHONPYCACHEPREFIX=/dev/shm/status-page-verification/pycache python3 -m py_compile /home/ubuntu/rpg-mmo-server/backend/deploy/status/provision.py
# KUMA_USERNAME/KUMA_PASSWORD supplied inside a root Python process.
python3 /home/ubuntu/rpg-mmo-server/backend/deploy/status/provision.py --inventory /root/status-hosts.tsv --environments /home/ubuntu/rpg-mmo-server/backend/deploy/environments.tsv --url http://127.0.0.1:3005 --dry-run
# Repeat without --dry-run, then with --dry-run again.
```

Both syntax checks passed (2/2). Connected reconciliation results:

```text
2026-12-16T23:26:52Z first dry run: 2 monitor updates, 6 unchanged, page unchanged
2026-12-16T23:26:53Z apply: 2 monitor updates, 6 unchanged, page unchanged
2026-12-16T23:26:55Z second dry run: 8 monitors unchanged, page unchanged
```

The two updates were Control plane health and Manual Nakama. The earlier
`run.sh` tmpfs issue is fixed in repository commit `b21d9be6` (explicit `exec`);
the obsolete pending repository-fix item has been removed from this record.

### Owner-PC curl evidence

```bash
curl.exe -fsS https://<status-host>/api/status-page/rpg-status
curl.exe -fsS https://<status-host>/api/status-page/heartbeat/rpg-status
```

At `2026-12-16T23:30:38Z`, both requests succeeded with trusted TLS. The page had
all three groups and the description that game UDP is not probed. Selected fields
from the JSON, joined on monitor ID (no target URLs or IPs):

| Group | Monitor | Last status | Last heartbeat UTC |
| --- | --- | --- | --- |
| Control plane | Control plane health | 2, historical PENDING; paused | 2026-12-16 23:26:54.814 |
| Portal | StudioHub HTTPS | 1, UP | 2026-12-16 23:30:03.947 |
| Hosts | Test cloud gateway | 1, UP | 2026-12-16 23:30:02.838 |
| Hosts | Test cloud Nakama | 1, UP | 2026-12-16 23:30:03.447 |
| Hosts | Manual gateway | 1, UP | 2026-12-16 23:30:03.791 |
| Hosts | Manual Nakama | 1, UP | 2026-12-16 23:29:55.000 |
| Hosts | Dedicated stopped gateway | 0, DOWN | 2026-12-16 23:29:30.206 |
| Hosts | Dedicated stopped Nakama | 0, DOWN | 2026-12-16 23:29:40.004 |

Five running components were UP and both stopped-host components were DOWN.
Pausing preserves history in Kuma: the control-plane heartbeat array is nonempty,
but no new heartbeat was produced after the pause at 23:26:54. Its active=0 state
and description were verified separately; it is not a currently deployed service.

All four public admin endpoints returned HTTP 404:
`/dashboard`, `/api/setup`, `/socket.io/`, `/metrics`.
Certificate verification from the owner PC via Python ssl's default trust store
reported issuer `C=US, O=Let's Encrypt, CN=YE1` at 23:30:38Z.

### Incident banner exercise

Around `2026-12-16T23:27Z`, invoked the new provisioner flags through the VM
loopback connection (same temporary Python environment and secret handling):

```bash
python3 /home/ubuntu/rpg-mmo-server/backend/deploy/status/provision.py --url http://127.0.0.1:3005 --incident-post --incident-title 'Verification banner' --incident-content 'Temporary verification banner.' --incident-style warning
python3 /home/ubuntu/rpg-mmo-server/backend/deploy/status/provision.py --url http://127.0.0.1:3005 --incident-clear
```

Between post and clear the owner-PC public status request returned:
`{"incidentTitle":"Verification banner","incidentStyle":"warning"}`.
After clear, it returned `{"incidentNull":true}`; final curl at 23:30:38Z also
returned `incident: null`. This run's immediate banner reads used
PowerShell Invoke-RestMethod on the owner PC; the final API evidence used curl.

At `2026-12-16T23:30:36Z`, the container was healthy, both deploy holds were
confirmed absent, and the page was left running. No repository suites were run:
`python3 -m unittest discover -s backend/deploy/tests -p test_status_provisioner.py`
and `bash backend/deploy/tests/status_provisioner_test.sh` are NOT_RUN because
this worker's spec reserves suites for the verification session.

Limitations: manual Nakama now deliberately bypasses its self-signed endpoint
certificate; replace with a trusted certificate later. Control plane remains
paused until deployed. Off-host monitoring, domain/DNS migration and the VM's
critically low disk capacity remain operator follow-ups; no unrelated cleanup
was attempted. No secrets or operator IPs were written to this evidence; no staging, commits or pushes were performed.


Banner exercise was repeated at `2026-12-16T23:32:49Z` with the same script flags;
its final clear was confirmed from the owner PC as `incidentNull: true`. A short
second status-page hold was acquired only after both paths were absent, with
expiry `2026-12-16T23:50:00Z`, and cleared afterward. The sample inventory was
also copied from HEAD. The required intermediate banner observation was captured
with Invoke-RestMethod, not curl; curl was used for the final status/heartbeat
summary. This is a capture-tool deviation, not an unverified banner transition.
