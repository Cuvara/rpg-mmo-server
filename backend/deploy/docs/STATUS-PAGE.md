# Status page (Uptime Kuma)

Operator guide for the public availability page: control plane, portal and
every game host, each shown as up or down. It is built from the committed code:
`status-page` service in `docker-compose.yml`, `tls/caddy/status.Caddyfile` and
the provisioner in `status/` (`status/README.md` is its reference).

**Live evidence:** [`docs/plans/status-page/evidence.md`](../../../docs/plans/status-page/evidence.md)
records the deployment on the cloud test VM, the stopped-host check and the one
incident banner trial. This guide describes the design; it does not claim a live
result.

## What the page shows, and what it does not

| Group | Components | Probe |
|-------|------------|-------|
| Control plane | Control plane health | HTTP GET of the health URL, 2xx |
| Portal | StudioHub HTTPS | HTTPS GET, certificate verified |
| Hosts | per host: `<name> gateway`, `<name> Nakama` | TCP connect to the gateway port; HTTP GET `/healthcheck` on the Nakama API port |

Every probe runs each 60 s, with one retry before a component turns down.

**Game UDP is not probed.** Gameplay runs over KCP/UDP only (ADR-32) and Kuma
cannot tell a healthy game server from a dead one by a UDP connect. The page
carries this note as its description: a host can be up here while gameplay is
degraded. Do not read a green page as proof that players can play.

## Architecture

- Uptime Kuma 1.23.16, image pinned by digest, compose service `status-page`
  under the opt-in profile `status`. It is independent of the `monitoring`
  profile.
- State lives in the named volume `status-page-data` (`/app/data`). The root
  filesystem is read only; the container has `no-new-privileges` and CPU/memory
  limits (`STATUS_PAGE_CPU_LIMIT`, `STATUS_PAGE_MEM_LIMIT`, provisional).
- The container's port 3001 is published as `${BIND_INTERNAL}:${STATUS_PAGE_PORT}`
  (default `127.0.0.1:3005`). Admin access is a loopback SSH tunnel only.
- `STATUS_PAGE_PROXY_BIND` adds a second publication for a containerized Caddy
  (StudioHub's), set to the verified host bridge gateway as in
  [RUNBOOK-CLOUD-VM.md](RUNBOOK-CLOUD-VM.md) section 5. Never a wildcard or
  public address. Add the same address to `INTERNAL_BIND_ALLOW` on shared deployments.
- Caddy (`tls/caddy/status.Caddyfile`) serves a public certificate and proxies
  only GET/HEAD on `/status/*`, `/api/status-page/*`, `/api/badge/*`, `/assets/*`,
  `/upload/*`, the icon and favicon. Every other path, including the dashboard,
  Socket.IO and metrics, returns 404. Port 3005 stays closed in the security group.
- Provisioning is the `status/` script. It talks to Kuma on loopback, on the VM,
  from a pinned Python container.

## First-time setup

1. Set `STATUS_PAGE_PORT` (and `STATUS_PAGE_PROXY_BIND` if needed) in the VM's
   `.env`. See `.env.example`.
2. Start the service: `docker compose --env-file .env --profile status up -d status-page`.
3. Open a tunnel from the operator machine:
   `ssh -L 3005:127.0.0.1:<STATUS_PAGE_PORT> <ssh-target>`, then browse
   `http://127.0.0.1:3005`.
4. Create the Kuma administrator in the setup screen. Store the password in a
   root-owned file with mode 0600 on the VM (for example `/root/kuma-admin-password`).
   It never goes into Git, `.env`, command arguments or shell history.
5. Create the root-controlled inventory outside Git (see Provisioning).
6. Run the provisioner (dry run first).
7. Add the Caddy site: copy `tls/caddy/status.Caddyfile` into the Caddyfile,
   replace `<status-host>`, `<host-gateway-ip>` and `<port>`, then validate and
   reload exactly as in RUNBOOK-CLOUD-VM.md section 13 step 8 (back up the
   Caddyfile, `caddy validate`, `caddy reload`). Open 80/tcp and 443/tcp only.
8. Check from outside the VM (replace the placeholders):

```bash
curl -fsS https://<status-host>/api/status-page/rpg-status | head -c 400
curl -sS -o /dev/null -w '%{http_code}\n' https://<status-host>/        # 404
curl -sS -o /dev/null -w '%{http_code}\n' https://<status-host>/dashboard   # 404
```

## Provisioning

The inventory is a TSV with the header `group name type port environment keyword target`
(see `status/hosts.example.tsv`). It lists the control plane and portal URLs and
one row per host. It holds real addresses, so it lives outside Git, for example
`/root/status-hosts.tsv`. Do not commit it.

A host row has `group=Hosts`, a display name, a nonempty `environment` and the
host address in `target`, with blank type and port. The provisioner reads the
gateway port and the Nakama API port of that environment from `../environments.tsv`.
Only environments named in the inventory become components.

```bash
# 1. Offline plan, no connection (also what the tests run):
python3 backend/deploy/status/provision.py --inventory backend/deploy/status/hosts.example.tsv --dry-run --offline

# 2. Dry run against Kuma: logs in, reads state, writes nothing.
bash backend/deploy/status/run.sh /root/status-hosts.tsv --url http://localhost:<kuma-loopback-port> --dry-run

# 3. Apply:
export KUMA_USERNAME=admin
export KUMA_PASSWORD_FILE=/root/kuma-admin-password
bash backend/deploy/status/run.sh /root/status-hosts.tsv --url http://localhost:<kuma-loopback-port>
```

`--url` defaults to `http://127.0.0.1:3005`, matching `STATUS_PAGE_PORT`; override it when needed. `run.sh` uses host networking.
Exit codes: 0 success, 2 invalid configuration, 1 live failure.

**Idempotence.** Rerun it after any inventory change. Monitors are matched by
unique name. A monitor tagged `managed-by=status-provisioner` is unchanged or
updated; a missing one is created and tagged. A second run on an unchanged
inventory prints only `unchanged`. A same-name monitor without the tag stops the
run before any write: rename it or tag it deliberately.

**Prune.** A monitor removed from the inventory stays in Kuma. Add `--prune` to
delete tagged monitors that are no longer wanted. Run the dry run first and read
the `prune monitor:` lines. Only tagged monitors are ever pruned.

The provisioner owns the page title, description, published flag and groups. It
does not touch the incident banner or maintenance windows. Changing `--slug`
creates a second page and leaves the old one.

## Adding a host

1. Make sure the environment exists in `backend/deploy/environments.tsv`.
   Its first port is the gateway, its ninth the Nakama API.
2. On the VM, add one `Hosts` row to the inventory file with a display name,
   the environment and the host address.
3. Run the dry run. Expect two `create monitor:` lines (`<name> gateway`,
   `<name> Nakama`) and an `update page:`.
4. Run the apply. Check the page.
5. Open the host's gateway TCP and Nakama HTTP ports to the VM in that host's
   firewall if the probe reports down for a host that is healthy. The probe
   comes from the VM's public address.

A bespoke port is an explicit row (`type` `port`, `target`, `port`) in group `Hosts`.

The optional inventory columns `ignore_tls`, `active`, and `description` accept
`yes`/`no` for the first two (defaults `no` and `yes`). `ignore_tls=yes` is for a
liveness-only probe of a known self-signed endpoint, such as manual-stack Nakama.
`active=no` pauses a monitor while retaining it on the public page; the hosting
platform control plane is not deployed yet, so its monitor is paused until that
service exists. `description` is shown on the monitor when supported by Kuma.

## Incident banner

The primary procedure is the provisioner. It talks to the tunnel-only
administrator API (public write endpoints intentionally return 404), so run it on
the VM. `status/run.sh` needs no inventory for an incident operation. It reads
the administrator credentials like any other run (`KUMA_USERNAME` and
`KUMA_PASSWORD_FILE`, or a prompt). The page is `rpg-status` unless you pass
`--slug`; `--url` defaults to `http://127.0.0.1:3005`.

1. Dry run first. It authenticates and prints what it would do, with no write:

   ```bash
   bash backend/deploy/status/run.sh --incident-post --dry-run \
     --incident-title "API maintenance" \
     --incident-content "Updates at 15:00 UTC." --incident-style warning
   ```

   Add `--offline` to the dry run to plan without any connection or credentials.
2. Post it: run the same command without `--dry-run`. The banner shows on the
   public page at once.
3. Clear it (unpins the banner): `bash backend/deploy/status/run.sh --incident-clear`
   (add `--dry-run` to preview).
4. Check from outside: `curl -fsS https://<status-host>/api/status-page/rpg-status`
   lists the banner under `incident` while it is posted and `null` after it is cleared.

Rules the script enforces (exit code 2 on a violation): choose exactly one of
`--incident-post` and `--incident-clear`; `--incident-post` needs both
`--incident-title` and `--incident-content`, and they are rejected with
`--incident-clear`; `--incident-style` is one of `info` (default), `warning`,
`danger`, `primary`, `light`, `dark`; `--prune` cannot be combined with an
incident operation. A live failure prints a generic message and exits 1.

Alternative: use the UI through the tunnel (setup step 3), signed in as the
administrator:

1. Browse `http://127.0.0.1:3005/manage-status-page`, choose the page `rpg-status`
   and click **Edit Status Page**.
2. Click **Create Incident**. Enter a title and the message, pick a style
   (`info`, `warning`, `danger`), click **Post**. It shows on the public page at once.
3. Click **Save** to leave edit mode. The banner stays until it is unpinned.
4. To clear it: open the same edit view, click **Unpin** on the banner, then **Save**.
5. Check from outside: `curl -fsS https://<status-host>/api/status-page/rpg-status`
   lists the banner under `incident` while it is posted and `null` after it is cleared.

Write the message for players: what is affected, since when, next update time.
Do not put IP addresses, hostnames of private hosts or secrets in it; the page is public.
The procedure tried once on the cloud test VM is in `docs/plans/status-page/evidence.md`.

## Maintenance windows

Create a window in the Kuma UI (tunnel, **Maintenance**, **Schedule Maintenance**):
choose the affected monitors, a strategy (manual or a time window with its time
zone), and activate it. While it runs, those components show as under
maintenance instead of down. The provisioner does not touch maintenance. Attach
the window to the managed monitors by name. A monitor deleted and recreated by
`--prune` loses its attachment.

## Backup, upgrade, rollback

**Backup.** The volume holds the administrator, monitors, history and page.
Stop the service for a consistent copy, archive the volume, start it again:

```bash
docker compose --env-file .env --profile status stop status-page
docker run --rm -v <project>_status-page-data:/data -v "$PWD":/out busybox tar czf /out/status-page-data.tgz -C /data .
docker compose --env-file .env --profile status start status-page
```

Keep the archive off the VM with the other backups. It contains the admin password
hash, so treat it as a secret. The inventory file is not in the volume; back it up too.
The page is also reproducible: a fresh Kuma plus the provisioner rebuilds monitors
and page, losing only history, the admin account and incidents.

**Upgrade by digest.** The image is `louislam/uptime-kuma:<tag>@sha256:<digest>`.
To move to a new release: back up the volume, resolve the new multi-arch index
digest (`docker buildx imagetools inspect louislam/uptime-kuma:<tag>`), edit
`image:` and its comment in `docker-compose.yml`, run
`docker compose --env-file .env --profile status up -d status-page`, then run the
provisioner dry run. The provisioner is written against 1.23.16 and
`uptime-kuma-api==1.2.1`: a new major version needs a check of both first.

**Rollback.** Restore the previous `image:` line, stop the service, restore the
volume archive taken before the upgrade, start the service. Kuma does not migrate
its database down, so an image-only rollback after a major upgrade is not safe.
To remove the page: `docker compose --profile status rm -sf status-page`, remove
the Caddy site block, validate and reload. The volume stays until
`docker volume rm <project>_status-page-data`.

## Limitation: the page shares the VM

The VM had about 1.5 GB free before pulling Kuma; the pinned Kuma and Python images left about 300 MB. Check `df -h` before pulling images.

The page runs on the same VM as the stack it watches. A full VM outage, a Docker
daemon failure or a lost public IP takes the page down with the components. Then
the page does not show red; it does not answer. A host that stopped is shown down,
because the VM still runs. Treat an unreachable status site as an incident too.

Follow-ups, none done and no account created:

- An external probe of the status URL itself, for example the UptimeRobot free
  tier, with alerts to the owner.
- A static page on a public repository (Upptime on GitHub Pages) that checks the
  same endpoints from GitHub's runners and stays up when the VM is down.
- A second Kuma on a different provider that watches the first.

## DNS switch once the owner's domain exists

Until then the Caddy site uses a `sslip.io` name for the VM, as for the content site.
When the domain exists:

1. Create a DNS A record for the status name (for example `status.<domain>`) to the VM.
2. In the Caddyfile replace `<status-host>` of the status site block with the new
   name, validate and reload. Caddy gets the new certificate over ACME; 80/tcp
   must be open.
3. If the provisioner or the inventory carry the public page URL, update it.
   The page slug does not change with the host name, so no reprovisioning is needed
   for the page itself. Re-run the dry run to confirm `unchanged`.
4. Update the links given to testers, then remove the old `sslip.io` block.
5. Keep the old name working for one overlap period if testers hold the old link.

The control plane and portal monitor URLs in the inventory change the same way
when their own names move.

## Troubleshooting

| Symptom | Check |
|---------|-------|
| Provisioner exits 1 | Kuma is up, `--url` is the loopback port, user and password file are right. The message never prints the cause by design; run the dry run and read `docker logs <prefix>-status-page`. |
| Provisioner exits 2 | The inventory is invalid: header, group names, duplicate names, unknown environment. |
| Refusal about an unmanaged monitor | A monitor of that name exists without the `managed-by` tag. Rename or tag it. |
| Public URL returns 404 for `/status/<slug>` | The slug differs, the page is unpublished, or the Caddy block does not list the path. |
| Host shows down but is healthy | The host firewall blocks the VM's address, or the environment's ports differ from `environments.tsv`. |
