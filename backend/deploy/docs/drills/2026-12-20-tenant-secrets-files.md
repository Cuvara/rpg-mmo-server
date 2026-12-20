# Tenant secrets file-delivery re-drill

Live re-drill of the tmpfs file-delivery implementation on the cloud test VM, **2026-12-20 UTC**,
at branch SHA `803659a5c2a040cf615af38d1b2badcb384a2a0e`
(`feat/deploy/tenant-secrets-tenant-secrets`). It supersedes the earlier
[tenant secrets drill](2026-12-20-tenant-secrets.md) for every claim about where secrets live at
runtime: that run covered the pre-file-delivery implementation, where secrets reached containers
through the environment and all 7 `config.v2.json` files held tenant secrets.

**Result: PASS.** Across 11 audits, **0 files** held a tenant secret in any scanned scope,
including all 7 container `config.v2.json` and 7 `hostconfig.json` files and the `docker inspect`
output of all 7 containers, after deploy, after each of the seven rotations, after stop and start,
and after the simulated reboot recovery. The 17 smoke runs reported **119 passed, 0 failed,
51 skipped**. The skips are the three game-state persistence checks (the smoke had no
`GAME_DB_URL`); database persistence was not verified.

## Scope and source

| Item | Value |
|---|---|
| Candidate | `git archive` of `803659a5c2a040cf615af38d1b2badcb384a2a0e` (`backend/`), SHA-256 `6ab6e24afbaae13995a5916a006100b6596f6b86f00d7325f5129b30756b3be1`, verified before extraction |
| Host | the cloud test VM (shared; other stacks untouched) |
| Throwaway tenant | `tsecf1220`, compose project `rpg-t-tsecf1220`, six running services plus the exited `postgres-game-roles` job (7 containers) |
| Images | `rpg-mmo/gameserver-dotnet:tsecf1220-base` and `-new` (different drill labels, so deploy swaps a real image), `rpg-mmo/gateway:tsecf1220`; all three carry the candidate SHA as revision label ([images.json](2026-12-20-tenant-secrets-files/evidence/images.json)) |
| Smoketest | built locally from the archive (Go 1.27.0, `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, `-mod=readonly -trimpath`), SHA-256 `86742d2e2436d9fe2e16f838dfedab08599a28d47c971b15bfeab153159f82f4`; [build info](2026-12-20-tenant-secrets-files/evidence/smoketest-build-info.txt). No Go on the VM |
| Age identity | `/dev/shm`, mode 0600, outside the checkout and state; deleted at the end |
| Runtime root | tmpfs `TENANT_RUNTIME_DIR` under `/dev/shm`, mode 0700 |
| Harness | [run.py](2026-12-20-tenant-secrets-files/run.py), [hold.py](2026-12-20-tenant-secrets-files/hold.py), [finalize.py](2026-12-20-tenant-secrets-files/finalize.py), [local-prepare.sh](2026-12-20-tenant-secrets-files/local-prepare.sh) |
| Evidence | [evidence/](2026-12-20-tenant-secrets-files/evidence/) (64 files, command log in `phases.jsonl`) |

The tenant was provisioned directly by the file-delivery code (no legacy plaintext step; migration
was covered by the first drill). No product script was changed. SSH used the owner's existing
access; this run changed no security group.

## Deploy hold

`/var/lib/rpg-deploy-control/deploy-hold` and the legacy path were absent before the run (the
earlier owner's hold had been released). The drill took a 60-minute hold, owner
`tenant-secrets-drill`, note `ctx_cd5dd4f37252`, mode 0640, read back equal: set **09:32:18 UTC**,
cleared **09:50:56 UTC** after the tenant was purged, absence confirmed. No other task's hold was
touched.

## Steps and results

Every command exited as expected: **33 command records, 0 unexpected exits, 0 raw-output secret
matches** ([phases.jsonl](2026-12-20-tenant-secrets-files/evidence/phases.jsonl)).

| Step | Result | Seconds |
|---|---|---:|
| Build base, new, gateway images on the VM | Exit 0 | 513.5, 2.3, 226.5 |
| `provision --apply` | Encrypted store and TLS key ciphertext; no secret key in the env file, no plaintext TLS key | 5.1 |
| `start --build-plugin --apply` | Exit 0 | 75.9 |
| Initial external smoke | 7 passed, 0 failed, 3 skipped | 1.5 |
| `deploy --image ...-new --apply` | Health and inner smoke passed (7/0/3) | 15.5 |
| Audit after deploy | 0 matches (table below) | - |
| `rotate` x7 with external smoke and a metadata audit after each | See rotation table | - |
| Full audit after the rotations | 0 matches | - |
| `stop --apply` | Exit 0; tenant runtime directory removed | 3.4 |
| `start --apply` (start after stop) | Exit 0; smoke 7/0/3; full audit 0 matches | 12.9 |
| Simulated reboot | See below | - |
| `start --apply` (recovery) | Exit 0; smoke 7/0/3; full audit 0 matches | 11.4 |
| `stop`, `deprovision`, `purge --waiver ... --apply` | Exit 0 each; three volumes retained by stop, removed by purge | 3.9, 0.2, 0.6 |

### Rotation, one per class

Each class was rotated once. The harness compared the decrypted stores in memory and checked that
exactly the expected key names changed ([rotations.json](2026-12-20-tenant-secrets-files/evidence/rotations.json));
TLS changed the certificate pin and no store key. `client` and `tls` used `--client-release`. The
history log has seven `rotated / verified` rows with key names only
([secrets.tsv](2026-12-20-tenant-secrets-files/evidence/tsecf1220.secrets.tsv)).

| Class | Changed values | Seconds | Rotate's own smoke | External smoke after | Metadata audit after (patterns; matches) |
|---|---:|---:|---|---|---|
| database | 4 | 11.3 | 7/0/3 | 7/0/3 | 45; 0 |
| redis | 1 | 28.3 | 7/0/3 | 7/0/3 | 46; 0 |
| token | 2 | 9.8 | 7/0/3 | 7/0/3 | 48; 0 |
| nakama | 2 | 9.1 | 7/0/3 | 7/0/3 | 50; 0 |
| client | 2 | 8.9 | 7/0/3 | 7/0/3 | 52; 0 |
| unused | 5 | 1.0 | none (no restart) | 7/0/3 | 57; 0 |
| tls | new certificate and key ciphertext | 9.9 | 7/0/3 | 7/0/3 | 82; 0 |

(Smoke cells are passed/failed/skipped.) The 17 smokes are: initial, deploy, six rotations that
restart services, seven external post-class runs, start after stop and recovery.

### Plaintext scan

The harness decrypts the store and the TLS key in memory, keeps every value seen so far (rotated
values stay in the pattern set; the history is age-encrypted on disk), writes a pattern file under
tmpfs (0600), and counts matching files with `sudo grep -a -F -l -f <patterns>`. **Only counts
are recorded; no value or matching line is printed or saved.** Before each audit two positive
controls run through the same grep path: a planted value in a temp file and a planted value in a
`config.v2.json`-shaped JSON file; both were found (exit 0, one match each) and then shredded. Any
match in a scope stops the run and records the matching key names (never values); none occurred.

| Scope | Targets scanned | Matching files, every full audit |
|---|---:|---:|
| `/var/lib/docker/containers/<id>/config.v2.json`, tenant containers | 7 | 0 |
| `/var/lib/docker/containers/<id>/hostconfig.json`, tenant containers | 7 | 0 |
| `docker inspect` output (searched in memory), tenant containers | 7 | 0 |
| Tenant `state/` directory (recursive) | 1 | 0 |
| Deploy directory of the candidate (recursive) | 1 | 0 |
| Compose project files (`docker-compose*.yml`, `tenant/compose.*.yml`) | 7 | 0 |
| Tenant deploy root | 0 (directory not created by this tenant) | 0 |
| `/tmp`, `/var/tmp`, `/home/ubuntu` (recursive; `/home/ubuntu` holds the drill root) | 1 each | 0 |

Full audits: after deploy (41 patterns), after the rotations (82), after start-after-stop (82), after
recovery (82). The seven per-rotation audits cover the first three rows only. Details:
[audits.json](2026-12-20-tenant-secrets-files/evidence/audits.json) and the `audit-*.json` files.

Where the secrets are while the tenant runs: the tmpfs runtime directory held **17 secret files, all
mode 0400, owner uid 65532, on tmpfs** (verified at each full audit, e.g.
[audit-after-start.json](2026-12-20-tenant-secrets-files/evidence/audit-after-start.json)). That is
the intended runtime copy and is not a scan failure; stop, deprovision and purge removed it.

### Simulated reboot

Per the run lead's rule, the shared Docker daemon and the VM were not restarted. Instead the
harness stopped only the six running tenant containers, removed the tenant's tmpfs runtime
directory (what a reboot does), and ran a plain `docker start` on each container:
**all 6 failed closed**, none ran, and Docker did not recreate the runtime directory
([simulated-reboot.json](2026-12-20-tenant-secrets-files/evidence/simulated-reboot.json)). First error
line, identical in shape for each container (secret or TLS path varies):

```text
Error response from daemon: invalid mount config for type "bind": bind source path does not exist: /dev/shm/tsecf1220-runtime/tsecf1220/secrets/REDIS_PASSWORD
```

`tenant.sh start <id> --apply` then recreated the runtime files and containers (11.4 s), health
passed, external smoke was 7/0/3 and the full audit again found 0 matches. This is a **simulated**
reboot; a real host reboot and a Docker daemon restart were not performed.

### Cleanup

Purge left **0 tenant containers, 0 volumes, 0 networks**; the tenant runtime directory, runtime
root, age identity and audit history were removed, and the three drill image tags were deleted
(BuildKit cache kept, no daemon-wide prune). All **31 pre-existing containers** matched the
before/after snapshots on ID, name, image, state, start time and restart count
([cleanup.json](2026-12-20-tenant-secrets-files/evidence/cleanup.json)). The drill directory and the
evidence archive on the VM were removed by the scoped finalizer; the local copy matched the VM
archive (SHA-256 `05c0511288e6d194a7e3eca6b515917b95e6380aebe97aed6849ff0b5e677791`). No operator
IP, key path or age identity marker is in the delivered files (grep: 0 files).

## Harness stop and resume

The first `lifecycle` run stopped at **09:46:37 UTC**, after a successful deploy and before any
audit result, with `[Errno 13] Permission denied` on a Docker `config.v2.json`: the harness called
`Path.exists()` on the root-only Docker data directory as `ubuntu`. This was a harness bug, not a
product failure; no product script failed. The check order was fixed (Docker paths are not stat-ed
by the harness; `sudo grep` reads them), a `resume` phase was added that reloads the age-encrypted
value history and continues at the post-deploy audit, and the run resumed at 09:49. The resumed run
repeated the post-deploy audit and then ran everything else once. The stop record is kept as
[status-lifecycle-harness-stop.json](2026-12-20-tenant-secrets-files/evidence/status-lifecycle-harness-stop.json);
`run.py` here is the corrected version. Provision, start and deploy were not repeated.

## Limits

- **Simulated, not real, reboot** (above). A daemon restart and a VM reboot are NOT_RUN by instruction.
- File-content scans only: they say nothing about freed blocks, swap, snapshots, memory, process
  argument lists or tmpfs while the tenant runs. The runtime files on tmpfs hold the secrets by design.
- The harness ignores secret values shorter than 8 bytes and did not record per-key pattern
  coverage, only totals (41 to 82 patterns); a short value would not have been searched.
- `docker inspect` is searched as JSON text; values stored with different escaping than the stored
  form would not match. The recorded environment has no secret keys, which the 0 counts support.
- External smoke skips three game-state checks (no `GAME_DB_URL`); database persistence and
  server-to-server Nakama authentication after rotation are not exercised by smoke.
- `status` reports `partial` for this tenant because the one-shot `postgres-game-roles` job has exited;
  all six long-running services were running and healthy where a healthcheck exists
  ([status-final.log](2026-12-20-tenant-secrets-files/evidence/status-final.log)).
- Tenant test suites were not run by this worker (the verification session owns them).
