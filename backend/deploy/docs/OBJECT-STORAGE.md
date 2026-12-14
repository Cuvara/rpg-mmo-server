# Object storage (MinIO) — runbook

> **Status: authored, never applied.** The compose services, the k8s manifests and
> every command below were written and checked offline only. Nothing here has been
> started on a laptop, a VPS or a cluster, so no output in this document was
> observed. The first person to run it should record what actually happened.

## Purpose

[ADR-34](../../docs/ARCHITECTURE-DECISIONS.md) decision 11: **assets live outside the
economy catalog, which references them.**

- 2D assets (icons, offer images) are uploaded from the Studio hub to S3-compatible
  object storage, stored immutably under their content hash, and referenced by the
  catalog as `{url, sha256, width, height}`. The client downloads them on first use
  into a hash-keyed cache. No Unity build is involved.
- 3D assets ship as remote Addressables content builds. Client CI uploads the
  bundles, the remote catalog and the addressable-key manifest under a content
  version; the hub validates visual keys against that manifest.

This document is the ops leg of that decision: one MinIO per environment, one bucket,
anonymous reads under two prefixes only, a least-privilege writer identity, and the
path to a CDN or a hosted store later.

## What is deployed where

| Stack | Server | Bucket bootstrap | Persistent storage |
|---|---|---|---|
| Compose (`docker-compose.yml`) | service `minio`, `minio/minio:RELEASE.2025-04-22T22-12-26Z`, profile `storage` (not started by a plain `up`; see the known gap below) | one-shot service `minio-buckets`, `minio/mc:RELEASE.2025-04-16T18-13-26Z`, runs after `minio` is healthy | named volume `minio-data` |
| k8s data tier (`k8s/data/`, namespace `rpg-k8s-data`) | `minio.yaml`: StatefulSet `minio` (1 replica, container `minio`) + headless Service `minio` | `job-minio-buckets.yaml`: Job `minio-buckets` (container `mc`) + ConfigMap `minio-bucket-policy` | `volumeClaimTemplates` `data`, 10Gi `ReadWriteOnce` |

Both images are pinned by release tag, never `latest`. See
[the image risk](#risk-the-community-images-are-frozen) before relying on them in
production.

## Endpoints

### Compose

| What | Inside the compose network | From the host |
|---|---|---|
| S3 API | `http://minio:9000` | `http://127.0.0.1:${MINIO_PORT:-9400}` — defaults to **loopback** through `BIND_INTERNAL` |
| Admin console | `http://minio:9001` | `http://127.0.0.1:${MINIO_CONSOLE_PORT:-9401}` — defaults to **loopback** through `BIND_INTERNAL`; use an SSH forward to reach it on a VPS |

Anonymous bucket reads do not make the host API public. Remote clients need a
public HTTPS reverse proxy or CDN in front of this internal API. Containers on
the compose network use `minio:9000`; the local development bind opt-out is
described in `.env.example` and must not be used to expose a cloud MinIO API.

The host port is 9400, not 9000 or 9300: 9000 is the canonical game server port (a
host-run game server and `docker-compose.override.yml`), and 9300/9301 are already
used by `stack.sh --scratch` (its game server) and `loadtest/scripts/encoding-sweep.sh`.

Per-environment host ports are reserved in [`../environments.tsv`](../environments.tsv)
(`preflight-isolation.sh` refuses an environment that resolves to a port another row
reserves):

| Environment | `MINIO_PORT` (S3 API) | `MINIO_CONSOLE_PORT` (console) |
|---|---|---|
| dev | 9400 | 9401 |
| production | 9410 | 9411 |
| staging | 9420 | 9421 |

### k8s

| What | Address |
|---|---|
| S3 API | `http://minio:9000` inside `rpg-k8s-data`; `http://minio.rpg-k8s-data.svc.cluster.local:9000` from another namespace |
| Admin console | `minio:9001` (Service port `console`) |

Nothing exposes MinIO outside the cluster: there is no Ingress, NodePort or k3d port
mapping for it. Until one exists, a k8s environment has **no public base URL** of its
own and clients cannot fetch assets from it. Reach it from an operator box with
`kubectl port-forward` (see [Verify](#verify)).

### GitHub Environment variables

Per-environment values are GitHub Environment configuration, not columns of
`environments.tsv` (which only reserves the ports):

| Name | Kind | dev | staging | production |
|---|---|---|---|---|
| `MINIO_PORT` | variable | `9400` | `9420` | `9410` |
| `MINIO_CONSOLE_PORT` | variable | `9401` | `9421` | `9411` |
| `ASSET_PUBLIC_BASE_URL` | variable | `http://localhost:9400/rpg-assets` for host-local clients only; HTTPS/CDN URL for remote clients | HTTPS/CDN URL including `/rpg-assets` once provisioned | HTTPS/CDN URL including `/rpg-assets` once provisioned |
| `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD` | secret | generated per environment | generated | generated |
| `MINIO_UPLOAD_ACCESS_KEY`, `MINIO_UPLOAD_SECRET_KEY` | secret | generated per environment | generated | generated |

`ASSET_PUBLIC_BASE_URL` (compose default `http://localhost:${MINIO_PORT:-9400}/rpg-assets`)
is the prefix a client or the hub puts in front of an object key to build a public
URL: `<ASSET_PUBLIC_BASE_URL>/<key>`. It includes the bucket, so swapping to a CDN or
another provider changes this one value and no key. No service consumes it yet; the
hub and client legs of ADR-34 will. The localhost default works only for clients
on the host; no public asset URL exists until a TLS/CDN front is configured.

> **Known gap (not fixed here): CD does not carry MinIO yet.**
> `.github/workflows/cd.yml` does not write any `MINIO_*` value into `deploy/.env` and
> does not claim the MinIO ports in `ISOLATION_PORTS`. That is why `minio` and
> `minio-buckets` sit behind the compose profile `storage`: a CD deploy (which never
> enables that profile) cannot start MinIO on dev's ports with the published dev
> placeholder credentials. Local dev starts it explicitly:
>
> ```bash
> cd backend/deploy && docker compose --profile storage up -d minio minio-buckets
> ```
>
> Before an environment runs MinIO from CD, `cd.yml` must pass `MINIO_PORT`,
> `MINIO_CONSOLE_PORT` and `ASSET_PUBLIC_BASE_URL` the way it passes `LOKI_PORT`, set
> the four secrets, claim the ports in `ISOLATION_PORTS`, and add `storage` to the
> profiles that environment enables. `stack.sh --scratch` does not offset `MINIO_PORT`
> either, so enabling `storage` on a scratch stack next to the default one collides on
> 9400/9401.

## Bucket and key layout

One bucket, `rpg-assets` (compose `MINIO_BUCKET`, default `rpg-assets`; the k8s Job and
its policy ConfigMap name it literally, so a different name must be changed in both).

| Prefix | Holds | Written by | Mutability |
|---|---|---|---|
| `assets/<game>/<sha256>.<ext>` | 2D assets (icons, offer images), keyed by the SHA-256 of the file | Studio hub upload | Immutable: the key is the content |
| `content/<game>/<content version>/` | One Addressables content build: the bundles, the remote catalog and the addressable-key manifest | client CI | Immutable per version: a fix is a new version, never an overwrite |
| anything else | nothing today | — | **private** |

`<game>` is the ADR-33 game id (`cuvara` for the default game), so a second game gets
its own sub-tree in the same bucket. Example keys:

```text
assets/cuvara/9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08.png
content/cuvara/<content version>/<remote catalog, bundles, key manifest>
```

File names inside a content version are the client leg's contract, not this one's.

## Bucket policy

### Anonymous (the only public access)

Applied with `mc anonymous set-json`. **Never** `mc anonymous set download`: that makes
the whole bucket publicly readable, including anything outside the two prefixes.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "PublicReadAssetPrefixes",
      "Effect": "Allow",
      "Principal": {"AWS": ["*"]},
      "Action": ["s3:GetObject"],
      "Resource": [
        "arn:aws:s3:::rpg-assets/assets/*",
        "arn:aws:s3:::rpg-assets/content/*"
      ]
    }
  ]
}
```

Anonymous callers can GET an object whose key they already know, under `assets/` or
`content/`, and nothing else: no `s3:ListBucket`, no write, no delete, no access to
any other key.

**Why listing is not public.** A client never needs to list: every URL it fetches
comes from the catalog (2D assets) or from the content build's manifest (3D). A
public listing would add nothing for clients and would let anyone enumerate every
key, including assets uploaded for items not yet published and content versions not
yet live, and would make scraping the whole bucket a single request. Hash keys are
unguessable without the catalog, which is exactly the property a listing would throw
away.

### The uploader identity

The bootstrap creates a MinIO user (access key `MINIO_UPLOAD_ACCESS_KEY`, default
`rpg-assets-uploader`) and attaches the policy `rpg-assets-upload`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": ["arn:aws:s3:::rpg-assets/assets/*", "arn:aws:s3:::rpg-assets/content/*"]
    },
    {
      "Effect": "Allow",
      "Action": ["s3:ListBucket"],
      "Resource": ["arn:aws:s3:::rpg-assets"]
    }
  ]
}
```

Every writer (the hub's 2D upload, client CI's content upload) uses this identity.

**Why root is bootstrap-only.** The root credentials can create users, change any
policy (including making the whole bucket public), and read or delete every object.
A writer key is stored in more places (the hub's configuration, a CI secret), so it
is the one more likely to leak; with the uploader identity a leak costs writes and
deletes under the two prefixes, not the server. Only the bootstrap holds root:
compose passes it to `minio-buckets`, k8s mounts Secret `minio` into the Job; the
k8s server container itself reads only the root user and password.

Residual risk, accepted for v1: the uploader can delete under both prefixes (needed
to clean up a failed upload), and the hub and client CI share one identity. A
per-writer identity, per-game prefixes in the policy, and bucket versioning are
follow-ups if that matters.

## Credentials

Only placeholders are committed.

| Meaning | Compose (`${VAR:-default}`) | k8s Secret `minio` key (`k8s/data/secrets.example.yaml`) |
|---|---|---|
| root user | `MINIO_ROOT_USER`, default `minio-localdev` | `MINIO_ROOT_USER: minio-localdev` |
| root password | `MINIO_ROOT_PASSWORD`, default `localdev-minio` | `MINIO_ROOT_PASSWORD: REPLACE_ME_run_openssl_rand_hex_32` |
| uploader access key | `MINIO_UPLOAD_ACCESS_KEY`, default `rpg-assets-uploader` | `MINIO_UPLOAD_ACCESS_KEY: rpg-assets-uploader` |
| uploader secret key | `MINIO_UPLOAD_SECRET_KEY`, default `localdev-uploader` | `MINIO_UPLOAD_SECRET_KEY: REPLACE_ME_run_openssl_rand_hex_32` |

The compose defaults are published dev placeholders, the same class as `localdev`
for Postgres: fine on a laptop, never on a reachable host. The k8s manifests reference
Secret `minio` by name and key only.

## Setup

None of these steps has been run yet. Each one changes a host or a cluster, so each
is a human step.

### Compose (laptop)

```bash
cd backend/deploy
docker compose up -d minio minio-buckets      # minio-buckets waits for minio to be healthy
docker compose ps -a minio minio-buckets      # expect minio healthy, minio-buckets Exited (0)
docker compose logs minio-buckets             # the mc steps, no error
```

`minio-buckets` is idempotent: every step tolerates a re-run (`mc mb --ignore-existing`,
`set-json` replaces the policy, `policy create` and `user add` overwrite). Re-run it
with `docker compose up minio-buckets` after changing a credential or the policy.

### Compose (VPS)

Set the four `MINIO_*` secrets and the two ports for the environment first (see
[the known gap](#github-environment-variables): `cd.yml` does not pass them yet).
Generate each password with `openssl rand -hex 32`. Then the same two commands as on a
laptop. The S3 API is then reachable from the internet on `MINIO_PORT`; that is
intended (anonymous reads), which is why the root password must be a generated value.

### k8s

1. Create Secret `minio` in `rpg-k8s-data` **before** the first apply. Neither
   `apply.sh` nor `dev-up.sh` checks for it yet; without it the StatefulSet and the Job
   fail with `CreateContainerConfigError`. Keep values off the command line:

   ```bash
   umask 077
   {
     echo "MINIO_ROOT_USER=minio-root"
     echo "MINIO_ROOT_PASSWORD=$(openssl rand -hex 32)"
     echo "MINIO_UPLOAD_ACCESS_KEY=rpg-assets-uploader"
     echo "MINIO_UPLOAD_SECRET_KEY=$(openssl rand -hex 32)"
   } > minio.env
   kubectl --context k3d-rpg-dev -n rpg-k8s-data create secret generic minio --from-env-file=minio.env
   rm minio.env        # keep the uploader pair where the writers' secrets live first
   ```

2. Apply the data tier as usual (`k8s/data/apply.sh`, or `k8s/dev-up.sh`). Both apply
   the kustomization, which now lists `minio.yaml` and `job-minio-buckets.yaml`.
   `apply.sh` does not wait for MinIO; wait explicitly:

   ```bash
   K="kubectl --context k3d-rpg-dev -n rpg-k8s-data"
   $K rollout status statefulset/minio --timeout=180s
   $K wait --for=condition=complete job/minio-buckets --timeout=300s
   $K logs job/minio-buckets -c mc
   ```

3. The Job is deleted `ttlSecondsAfterFinished` (3600s) after it finishes, and the
   next apply recreates it. To re-run it sooner (after a credential change):
   `$K delete job minio-buckets` and apply again.

## Verify

Expected results, not observed ones. Probe objects are written with root from inside
the server container (which already holds the root credentials), so no secret goes on
a command line.

### Compose

```bash
cd backend/deploy
docker compose exec minio sh -ec '
  mc alias set root http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
  mc anonymous get-json root/rpg-assets              # must equal the anonymous policy above
  mc admin policy info root rpg-assets-upload        # must equal the uploader policy above
  mc admin user info root rpg-assets-uploader        # PolicyName: rpg-assets-upload
  echo probe   | mc pipe root/rpg-assets/assets/cuvara/probe.txt
  echo private | mc pipe root/rpg-assets/private/probe.txt'

B="http://localhost:${MINIO_PORT:-9400}/rpg-assets"
code() { curl -s -o /dev/null -w '%{http_code}\n' "$@"; }
code "$B/assets/cuvara/probe.txt"                     # 200: anonymous GET under assets/
code "$B/private/probe.txt"                           # 403: outside the prefixes
code "$B/"                                            # 403: no anonymous listing
code "$B/?list-type=2&prefix=assets/"                 # 403: not even under a public prefix
code -X PUT --data x "$B/assets/cuvara/anon.txt"      # 403: no anonymous write

docker compose exec minio sh -ec '
  mc alias set root http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
  mc rm root/rpg-assets/assets/cuvara/probe.txt root/rpg-assets/private/probe.txt'
```

A GET of a **missing** key under a public prefix may answer 403 rather than 404: S3
semantics hide existence from a caller without `s3:ListBucket`. Clients must treat
both as "not there" and show the placeholder.

### k8s

Same probes, through the pod and a port-forward. The server runs as uid 1000, so `mc`
needs a writable config directory:

```bash
K="kubectl --context k3d-rpg-dev -n rpg-k8s-data"
$K exec minio-0 -c minio -- env MC_CONFIG_DIR=/tmp/mc sh -ec '
  mc alias set root http://localhost:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
  mc anonymous get-json root/rpg-assets
  echo probe   | mc pipe root/rpg-assets/assets/cuvara/probe.txt
  echo private | mc pipe root/rpg-assets/private/probe.txt'
$K port-forward pod/minio-0 19000:9000 &
B=http://127.0.0.1:19000/rpg-assets      # then the same five curl checks as compose
```

Remove the probes and stop the port-forward afterwards.

## Credential rotation

The bootstrap re-runs on every `docker compose --profile storage up` and every k8s apply and **re-creates
whatever the configured credentials name**. Always change the stored value (GitHub
Environment secret / `deploy/.env`, k8s Secret `minio`) in the same step as the live
change, or the next deploy undoes the rotation.

### Uploader key (no write outage)

1. Add a second identity next to the old one and give it the same policy:
   `mc admin user add root <new-access-key> <new-secret-key>` (enter it from a file or
   an interactive shell, not shell history), then
   `mc admin policy attach root rpg-assets-upload --user <new-access-key>`.
2. Update the stored `MINIO_UPLOAD_ACCESS_KEY` / `MINIO_UPLOAD_SECRET_KEY` to the new
   pair, then switch every writer (hub configuration, client CI secret). Confirm one
   upload from each.
3. Disable, then remove, the old identity: `mc admin user disable root <old-access-key>`,
   watch for failed writes, then `mc admin user remove root <old-access-key>`.

### Root credentials

1. Change `MINIO_ROOT_PASSWORD` (and the user, if rotating it) in the stored
   configuration.
2. Restart the server so it reads them: compose `docker compose up -d minio` (the
   changed environment recreates the container); k8s
   `kubectl rollout restart statefulset/minio` (a StatefulSet does not restart on a
   Secret change).
3. Re-run the bootstrap (compose `docker compose up minio-buckets`; k8s delete the Job
   and apply) and run the [Verify](#verify) checks, including that
   `mc admin user info root rpg-assets-uploader` still shows the policy.

Rehearse a root rotation on dev before doing it on production: whether this pinned
release needs anything beyond a restart to keep its IAM data readable under new root
credentials has not been tested here.

## A CDN in front, later

Not done; the follow-up ADR-34 names.

- Point the CDN origin at the environment's public S3 endpoint
  (`http://<host>:<MINIO_PORT>/rpg-assets`) and set `ASSET_PUBLIC_BASE_URL` to the CDN
  URL. Keys do not change.
- **Cache everything under both prefixes forever.** `assets/` keys are content hashes
  and `content/<game>/<content version>/` is immutable per version, so nothing there is
  ever invalidated. Writers should set
  `Cache-Control: public, max-age=31536000, immutable` on upload so the CDN and the
  client cache agree.
- Anything mutable (a "latest version" pointer, say) must not go under these prefixes.
  Today none exists: the catalog names the version.
- The CDN is also where **TLS** comes from. MinIO serves plain HTTP here, and mobile
  platforms refuse cleartext by default (iOS App Transport Security, Android cleartext
  traffic), so production needs an HTTPS `ASSET_PUBLIC_BASE_URL`: a CDN, or a reverse
  proxy with a certificate, before real players fetch assets.
- With a CDN in place the origin can be restricted to the CDN's addresses.

## Cloudflare R2 or AWS S3 instead

Writers speak plain S3 and clients only see `ASSET_PUBLIC_BASE_URL`, so moving off
MinIO is an endpoint and credential swap with the **same bucket layout**:

- Copy the objects (`mc mirror`) and switch the writers' endpoint and keys, then
  `ASSET_PUBLIC_BASE_URL`.
- **AWS S3**: bucket names are global, so `rpg-assets` will be taken; choose a unique
  name and put it in the policy ARNs. Apply the same anonymous policy; S3 Block Public
  Access must allow public bucket policies for this bucket (keep ACLs blocked). The
  uploader becomes an IAM user or role with the same `rpg-assets-upload` statements.
- **Cloudflare R2** does not evaluate S3 bucket policies; public access (custom domain
  or `r2.dev`) applies to the **whole bucket**. Keep the bucket holding only the two
  public prefixes (true today), and put anything private in a different bucket. The
  uploader is an R2 API token scoped to that bucket with object read and write.
- Either way, TLS and a CDN come with the provider.

## Risk: the community images are frozen

MinIO has stopped publishing community builds as Docker images; the pinned
`minio/minio:RELEASE.2025-04-22T22-12-26Z` and `minio/mc:RELEASE.2025-04-16T18-13-26Z`
are among the last. That release is also the last before the community console lost
most of its administration features. Consequences:

- Security fixes released after the pin are not in these images. Check MinIO's
  security advisories before exposing the S3 API on a production host, and keep the
  console on loopback.
- Upgrading means building MinIO from source, moving to R2/S3 (above), or another
  S3-compatible server. The S3 API is the contract, so none of those changes a key,
  the policy shape or a writer.

## Not covered yet

- Backups: `minio-data` and the `data` PVC are not backed up, and
  [`DISASTER-RECOVERY.md`](DISASTER-RECOVERY.md) does not cover them.
  `docker compose down -v` deletes every asset. Hub uploads can be repeated and content
  builds can be re-uploaded from CI, so the loss is recoverable but not free.
- Monitoring: no scrape or alert for MinIO.
- The `cd.yml`, `stack.sh --scratch` and `dev-up.sh` gaps listed above.
