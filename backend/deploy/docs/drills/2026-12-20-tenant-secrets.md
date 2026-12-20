# Tenant secrets live drill

The requested live sequence completed on **2026-12-20 UTC**: migration, start,
deploy, all seven rotation classes, smoke after each class, two plaintext scans,
stop, deprovision and purge. The 15 smoke runs reported **105 passed, 0 failed,
45 skipped**. Both accepted plaintext scans found zero matching files in the
five requested locations. Docker's configuration files held secrets, as the
documented residual predicts; that is recorded separately below.

**Follow-up for the task lead:** code inspection found that rotating the
`nakama` class leaves the game server holding its previous `NAKAMA_HTTP_KEY`
until its next recreate. The successful smoke does not cover that consumer.
See [Consumer restart gap](#consumer-restart-gap) before treating this drill as
complete verification of rotation behavior.

The record and evidence directory are dated December 20 to match the live
execution timestamps (UTC). They were renamed from the dispatch's December 16
path during review fixes; evidence path labels were updated, and the original
artifact hashes still describe the bytes captured before that rename.

## Scope and source

Target: AWS EC2 test instance `i-0e0b34428ab071e3c`, `16.178.84.194`,
`ap-southeast-2`. Throwaway tenant `tsec1220`, compose project `rpg-t-tsec1220`,
container prefix `rpgt-tsec1220`, slot 0, ports 20000-20017. The dispatch
explicitly authorized this drill. No command changed `studio-hub`,
`rpg-mmo-meta`, `rpg-mmo-test-cloud`, their image tags, or the existing checkout.

| Input | Version or location |
|---|---|
| Candidate scripts and server image source | `6abffe4ce803da219f4b69964366b5a21f813c90` |
| Legacy plaintext provisioning scripts | `9aa748ede4a0281167a50104e9774380b9df1e71`, before the implementation |
| Isolated archive directory | `/home/ubuntu/tsec-drill-20261220` |
| Candidate checkout and shared tenant state | `candidate/`, `candidate/backend/deploy/tenant/state/` below that directory |
| Legacy scripts | `legacy/backend/deploy/` below that directory, pointed at the same tenant state |
| Tenant age identity | `/dev/shm/tsec1220-identity`, mode 0600, outside checkout and state |
| Runtime root | `/dev/shm/tsec1220-runtime`, mode 0700, tmpfs |
| Backup root for purge's local lock | `/home/ubuntu/tsec-drill-20261220/backups` |

The archives were created with `git archive`, transferred with scp, and checked
against SHA-256 before extraction:

| Archive | SHA-256 |
|---|---|
| Candidate | `0fe29cfd2fb81bc4eccba6e294e3fa2b6d123b2fe7c9e8ee2894d4d2260deebe` |
| Legacy deploy tree | `2a057d88bc4537c8ee1ca63efb2be58a976fa65cb074f9736021eb7c350cc561` |

The candidate's game server was built twice with labels
`drill.tenant-secrets=base|new`, producing distinct image IDs for an actual
deployment swap. Its gateway was built with a drill tag too. All three image
revision labels equal the candidate SHA; [images.json](2026-12-20-tenant-secrets/images.json)
records the full IDs. The two game server images have the same source and
different drill labels; this is a deployment-mechanics check, not a gameplay
upgrade. The tags were `rpg-mmo/gameserver-dotnet:tsec1220-base`,
`rpg-mmo/gameserver-dotnet:tsec1220-new` and `rpg-mmo/gateway:tsec1220`.

The VM had no Go on PATH. A smoketest was built locally from the candidate's
unchanged tracked `backend/smoketest` and `backend/shared` sources, using
Go 1.27.0, `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, `-mod=readonly -trimpath`.
Its SHA-256 is `a3887d4d16ea6c9aab015c5a0e931efce560458ca58aabf8659462477e453bf2`.
[Build information](2026-12-20-tenant-secrets/smoketest-build-info.txt) records
the revision and `vcs.modified=true` because the untracked drill artifacts were
present. `git diff --exit-code -- backend/shared backend/smoketest` exited 0.
Go 1.26 parity was not checked in this worker. No Go installation was added to
the VM.

## Access and measurement hold

The initial SSH attempt timed out before remote execution; its exact output
is in [ssh-access.log](2026-12-20-tenant-secrets/ssh-access.log).
Read-only AWS discovery showed the instance running, but no SSH source rule
matching `<operator-ip>`. The run lead restored access through the shared rule
`temp-run-lead-2026-12-15` (`sgr-0e975474b7bb3f7f8`). This worker added, changed
and revoked **zero** security group rules. The earlier proposal was withdrawn,
and the operator address was removed from the assigned files. No SSM session
or SSM remote command was started.

Before any tenant action, the repository variable `DEPLOY_HOLD_FILE` resolved
to `/var/lib/rpg-deploy-control/deploy-hold`. Both that and the legacy path
`/home/gha-runner/deploy-hold` were absent. The hold was created exclusively,
owned by `gha-runner`, group `ubuntu`, mode 0640, and read back successfully:

```text
owner=tenant-secrets-drill
task=s4-e-tenant-secrets/tenant-secrets
expires=2026-12-20T08:12:20Z
note=ctx_4bf17b205c2f
```

Set: **06:12:20.035 UTC**. Clear: **06:30:32.240 UTC**, after purge; absence
confirmed. [hold-set.json](2026-12-20-tenant-secrets/hold-set.json),
[hold-readback.json](2026-12-20-tenant-secrets/hold-readback.json) and
[hold-clear.json](2026-12-20-tenant-secrets/hold-clear.json) record these steps.
No renewal was needed: the hold never approached the 20-minute renewal margin.
The five recent CD runs were all complete when checked after hold acquisition;
the latest was successful run `49985332207` at `b53e2b534aa43db96c437ce0e9fbc42228eae48f`.

The host had a 48 GB root filesystem, approximately 21 GB free before builds,
and `/dev/shm` was tmpfs. Disk remained above 20 GB free during the first build.
[host.log](2026-12-20-tenant-secrets/host.log) records the setup observations;
the task lead's earlier December 16 disk figures were not used as current data.

## Results and timings

The executed commands, timestamps, durations, return codes and output-match
counts are in [phases.jsonl](2026-12-20-tenant-secrets/phases.jsonl), with a log
for every recorded command. There are **31 command records, 0 unexpected
command exits and 0 raw-output secret matches**. The separate failed audit
helper attempt is preserved and explained below; it is not hidden in that
command count.

| Operation | Result | Seconds |
|---|---|---:|
| Candidate game server build, base label | Exit 0 | 235.435 |
| Candidate game server build, new label | Exit 0 | 0.870 |
| Candidate gateway build | Exit 0 | 99.695 |
| Legacy provision | Exit 0; 16 plaintext secret assignments and plaintext TLS key, no containers started | 4.000 |
| Migration dry run | Exit 0; every state file hash unchanged | 0.100 |
| Migration apply | Exit 0; encrypted store and TLS key ciphertext, plaintext key removed | 0.295 |
| Migration second apply | Exit 0; `already migrated`, every state file hash unchanged | 0.097 |
| Start with `--build-plugin` | Exit 0 | 81.677 |
| Initial smoke | 7 passed, 0 failed, 3 skipped | 1.315 |
| Deploy base tag to new tag | Exit 0; health and smoke passed | 7.945 |
| Stop | Exit 0; runtime tenant directory removed, 3 volumes retained | 3.379 |
| Deprovision | Exit 0; encrypted store and TLS pair retired | 0.205 |
| Purge | Exit 0; retired ciphertext and retained tenant volumes removed | 0.775 |

[migration.json](2026-12-20-tenant-secrets/migration.json) confirms the two
ciphertext files were mode 0600 and that no active secret assignment remained
in the config file. Non-secret image settings in the throwaway env file were
pointed at the drill's base and gateway tags before migration.

Every requested class was rotated exactly once. The helper compared the
decrypted before/after stores in memory and found only the expected key names
changed; TLS changed its certificate pin and retained the env-store values.

| Class | Changed values | Rotation seconds | Command's smoke | Additional smoke after class |
|---|---:|---:|---|---|
| database | 4, including the DSN | 8.865 | 7/0/3 passed/failed/skipped | 7/0/3 |
| redis | 1 | 24.787 | 7/0/3 | 7/0/3 |
| token | 2 | 7.603 | 7/0/3 | 7/0/3 |
| nakama | 2 | 5.558 | 7/0/3 | 7/0/3 |
| client, `--client-release` | 2 | 7.031 | 7/0/3 | 7/0/3 |
| unused | 5 | 0.238 | None by design; no service restart | 7/0/3 |
| tls, `--client-release` | New certificate and encrypted private key | 7.642 | 7/0/3 | 7/0/3 |

[rotations.json](2026-12-20-tenant-secrets/rotations.json) lists changed key
names and pin-change booleans. The retained
[rotation history](2026-12-20-tenant-secrets/tsec1220.secrets.tsv) contains seven
`rotated / verified` rows, 06:28:46 through 06:29:46 UTC, and no secret values.

The 15 smokes comprise initial smoke, deploy's smoke, the six verifying
rotations, and seven additional post-class smokes. Each reported 7/0/3, totaling
**105/0/45**. The seven passes were Nakama health, device auth, gateway-token
RPC, gateway auth, sealed game-server join, account and profile. The three
skips in each run were game-state migrations, player row and reload because
`GAME_DB_URL` was deliberately absent from the smoke environment. Database
persistence was not verified. TLS pins were supplied for Nakama and gateway,
with sealed Protobuf/KCP. The join output reports `binding_verified=false`;
this drill makes no stronger binding claim than the recorded smoke output.

## Plaintext checks and Docker residual

The helper captured all 16 secret values and the non-header PEM payload lines
in memory, retaining historical values through the rotations. Its audit
history was encrypted with age on disk; the pattern file existed only under
`/dev/shm`, mode 0600. Neither values nor matching content lines were saved in
evidence. The identity stayed outside the checkout and state throughout.

At each accepted audit a real secret was planted in a disposable control file.
The same fixed-string grep found that file (exit 0, one match), then `shred -u`
removed it before the full scan. Recursive, binary-capable `sudo grep -r -a -F
-l --devices=skip -f <tmpfs-pattern-file>` scanned these five locations:

1. The tenant state directory.
2. The complete candidate checkout.
3. `/tmp`.
4. `/var/tmp`.
5. `/home/ubuntu`, which also contains the legacy checkout and drill root.

| Accepted audit | Patterns | Scope scans | Matching files | Positive control |
|---|---:|---:|---:|---|
| After deploy, before rotations | 41 | 5, all exit 1 with empty stderr | 0 | Exit 0, 1 file |
| After the last rotation and smoke | 82, including historical values | 5, all exit 1 with empty stderr | 0 | Exit 0, 1 file |

Evidence: [audit-after-deploy.json](2026-12-20-tenant-secrets/audit-after-deploy.json)
and [audit-after-rotations.json](2026-12-20-tenant-secrets/audit-after-rotations.json).
The overlapping scopes are deliberate. These are file-content checks, not
proofs about freed blocks, snapshots, swap or every filesystem on the host.

**Documented residual, observed separately:** all **7 tenant container
`/var/lib/docker/containers/<full-id>/config.v2.json` files** matched at least
one tenant secret in each accepted audit. The JSON evidence records full
container IDs, paths and booleans, not values. This residual remains outside
the five plaintext-scan locations, as TENANTS.md documents. Consequently this
drill does not establish whole-host disk-theft protection.

The runtime key was `/dev/shm/tsec1220-runtime/tsec1220/tls/tls.key`, **0400,
uid 65532, tmpfs**, at both audits. It intentionally existed while the tenant
ran and was removed by stop. Pattern files and planted controls were removed
on both success and the failed-helper path.

## Failed helper attempt and correction

At **06:24:45.938 UTC**, after successful deploy and before any rotation, the
original audit helper exited 1 with an empty `AssertionError` message. It had
used the abbreviated IDs from `docker ps -aq` to construct Docker data-root
paths. Filesystem paths require the full IDs; grep returned 2. For example,
the diagnostic captured this exact error without any secret value:

```text
grep: /var/lib/docker/containers/7c78e45d0b27/config.v2.json: No such file or directory
```

The original [run-failed.py](2026-12-20-tenant-secrets/run-failed.py),
[status-lifecycle.json](2026-12-20-tenant-secrets/status-lifecycle.json),
[assertion-diagnostic.json](2026-12-20-tenant-secrets/assertion-diagnostic.json)
and [proposed correction](2026-12-20-tenant-secrets/harness-correction.patch)
are retained. The diagnostic verified the real full-ID files contained the
documented residual, while reproducing the short-ID lookup errors. Its
additional control ran entirely in tmpfs and was removed.

The worker stopped and asked the coordinator. In message `msg_44e8a5f2b374`,
the coordinator approved adding **`--no-trunc` to the drill helper only** and
clarified that the stop rule applies to product `tenant/*.sh` failures. No
product script failed or was changed. The corrected [run.py](2026-12-20-tenant-secrets/run.py)
resumed at `finish_after_deploy`, reloading the encrypted audit history. It
repeated the post-deploy audit and then completed the rotations and cleanup;
successful provisioning, migration, start and deploy were not repeated.
[status-resume.json](2026-12-20-tenant-secrets/status-resume.json) records the
completed resume.

## Cleanup and isolation

Stop removed the runtime tenant directory and retained three data volumes.
Deprovision retired the encrypted store and TLS directory; purge used the
explicit disposable-data waiver `disposable-tenant-secrets-drill-20261220`.
The [purge record](2026-12-20-tenant-secrets/tsec1220.json) and
[cleanup.json](2026-12-20-tenant-secrets/cleanup.json) record their removal.
There were zero remaining tenant containers, volumes and networks. The three
drill image tags were removed. BuildKit cache was retained; no daemon-wide
prune was run.

The identity and encrypted audit history were deleted after purge. The runtime
root was removed. All 29 pre-existing containers matched the
[before](2026-12-20-tenant-secrets/before.json) and
[after](2026-12-20-tenant-secrets/after.json) snapshots exactly on ID, name,
image ID, state, start time and restart count.

After hold clearance, sanitized evidence was archived and copied locally.
Both sides agreed on archive SHA-256
`d83a5fa1b8785560e3d27d63ead888f4dcd7e09c7620092511ec3cc4f3d7db9a`.
The scoped [finalizer](2026-12-20-tenant-secrets/finalize.py), run through sudo,
rechecked the zero tenant resource counts, absence of tmpfs artifacts and the
29-container baseline before deleting only this drill's resolved directory
and evidence archive. At **06:31:15.691 UTC**,
[final-cleanup.json](2026-12-20-tenant-secrets/final-cleanup.json) confirmed both
paths absent and all 29 baseline containers unchanged. No tenant secret value
or private age identity was copied into the evidence directory.

## Consumer restart gap

**Static finding for the task lead; no product patch in this subtask.**
`tenant/rotate-tenant.sh:45` recreates only `nakama` for class `nakama`, although
that class changes `NAKAMA_HTTP_KEY`. `docker-compose.yml:894` also gives that
key to `gameserver-dotnet`. `GameServer/Program.cs:156` reads it at startup,
and `GameServer/Nakama/NakamaClient.cs` retains it in readonly `_httpKey` for
authenticated catalog and reward RPCs. That game-server consumer keeps the
previous key after an isolated Nakama-class rotation until it is recreated.

The smoke passes for class `nakama` do not exercise server-to-server catalog
or reward authentication. This drill's following `client` rotation recreated
the game server, so the requested sequence also does not test a prolonged
isolated Nakama rotation. The task lead should address the consumer restart
set and verify that authenticated path. No reward RPC or new gameplay was
invoked by this worker; the finding is based on source inspection, not a
claimed observed reward failure.

## Artifact checks and remaining verification

With `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`, `python -m py_compile`
checked **5 Python files, 0 syntax errors**: `hold.py`, `run.py`,
`run-failed.py`, `diagnose.py`, `finalize.py`. Generated bytecode was removed.
JSON parsing checked **20 JSON documents and 31 JSONL records, 0 parse
errors**. Recorded command exits all matched expectations; the one original
audit-helper assertion remains explicitly recorded. No secret-output match
was recorded in the 31 command records.

All **63 delivered files** were checked for the operator address and private
age identity markers: **0 matching files**. Local temporary source archives,
the compiled smoke executable and the transferred evidence tarball were
removed after extraction and verification.

**NOT_RUN:** `bash backend/deploy/tests/tenant/tenant_test.sh` and its component
suites (`deploy_test.sh`, `secrets_test.sh`, `rotate_test.sh`, `backup_test.sh`,
`restore_test.sh`, `export_test.sh`, `purge_test.sh`). The dispatch assigns test
suites to the verification session and permits this worker's syntax/artifact
checks and requested live drill only. Backup/export correctness, recovery
recipients, failure-injection cleanup, rotation rollback and persistence
recovery are not established by this live run.

Changed paths are this report and its `2026-12-20-tenant-secrets/` evidence
directory only. No branch switch, stage, stash, commit, merge or push was
performed. The task lead owns the changelog, product follow-up, verification
and commits. The stale rpg-factory install advisory was present; this worker
did not update the plugin or restart the session.

## Follow-up: nakama class after fix

The follow-up completed on **2026-12-20 UTC** at fix commit
`a390a6a4961024ed086d4cc52d0f880d3a42b20b`. Its new throwaway tenant was
`tsecn1220`, compose project `rpg-t-tsecn1220`, using the isolated directory
`/home/ubuntu/tsec-nakama-drill-20261220`. The tenant was provisioned with the
branch's encrypted-secret implementation from the outset.

**Result: the running game server received the rotated Nakama HTTP key.**
After `tenant.sh rotate tsecn1220 nakama --apply`, the store and the running
`gameserver-dotnet` container had equal SHA-256 hashes of `NAKAMA_HTTP_KEY`.
Both differed from their pre-rotation hashes, and the running container ID
changed. This verifies the consumer restart fix raised in the first drill.

The evidence is separate in [follow-up-nakama/](2026-12-20-tenant-secrets/follow-up-nakama/).
The first run's 62 evidence files remain byte-for-byte unchanged; the original
17,391 bytes of this report are preserved, with this section appended.
[original-files-check.json](2026-12-20-tenant-secrets/follow-up-nakama/original-files-check.json)
records the comparison against a hash manifest captured before this follow-up.

### Wait and deploy hold

The read-only wait began at **06:39:13 UTC**. At the next scheduled check,
**06:44:22 UTC**, both shared and legacy hold paths were absent. The wait was
**309 seconds**; [wait.json](2026-12-20-tenant-secrets/follow-up-nakama/wait.json)
records times only. No tenant action or VM drill file creation occurred during
the wait, and no existing hold was overwritten or removed.

The configured `DEPLOY_HOLD_FILE` remained
`/var/lib/rpg-deploy-control/deploy-hold`. A new 60-minute hold was acquired
exclusively at **06:44:48.556 UTC**, owner `tenant-secrets-drill`, task
`s4-e-tenant-secrets/tenant-secrets`, expiry **07:44:48 UTC**, mode 0640,
dispatch note `ctx_0b894f97307a`. It was cleared after purge at
**06:46:35.733 UTC**, with absence confirmed. See
[hold-set.json](2026-12-20-tenant-secrets/follow-up-nakama/hold-set.json),
[hold-readback.json](2026-12-20-tenant-secrets/follow-up-nakama/hold-readback.json)
and [hold-clear.json](2026-12-20-tenant-secrets/follow-up-nakama/hold-clear.json).
SSH used the run lead's existing access; this worker made zero security-group
changes. The operator address is absent from the follow-up files.

### Source and executed sequence

The candidate was transferred as a `git archive` with SHA-256
`6b7179de390f75974772cff20b71b43c00793c2cbfd17118a0c2de17b7ba3cbe`, verified
before extraction. The smoke binary was built locally from this HEAD using
Go 1.27.0, `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, `-mod=readonly -trimpath`;
its SHA-256 was `2537cd45a679a3e2443e6715f090e533af0a271c0fb205f8f4b89e62197bf046`.
[source.json](2026-12-20-tenant-secrets/follow-up-nakama/source.json) and
[smoketest-build-info.txt](2026-12-20-tenant-secrets/follow-up-nakama/smoketest-build-info.txt)
record provenance. No Go toolchain was installed on the VM.

Three dedicated image tags were built from the fix commit:
`rpg-mmo/gameserver-dotnet:tsecn1220-base`,
`rpg-mmo/gameserver-dotnet:tsecn1220-new`, `rpg-mmo/gateway:tsecn1220`.
The two game-server images differ by drill label, forcing a real deploy swap.
All revision labels equal the fix SHA; IDs are in
[images.json](2026-12-20-tenant-secrets/follow-up-nakama/images.json).

| Tenant command / check | Result | Seconds |
|---|---|---:|
| `provision tsecn1220 --apply` | Encrypted store created; no active secret assignments or plaintext state TLS key | 4.063 |
| `start tsecn1220 --build-plugin --apply` | Exit 0 | 12.347 |
| `deploy tsecn1220 --image rpg-mmo/gameserver-dotnet:tsecn1220-new --apply` | Health and inner smoke passed | 7.239 |
| Explicit smoke before rotation | 7 passed, 0 failed, 3 skipped | 1.144 |
| `rotate tsecn1220 nakama --apply` | Recreated Nakama and game server; health and inner smoke passed | 6.947 |
| Explicit smoke after rotation | 7 passed, 0 failed, 3 skipped | 1.170 |
| `stop tsecn1220 --apply` | Exit 0; runtime tenant directory removed | 3.346 |
| `deprovision tsecn1220 --apply` | Exit 0 | 0.178 |
| `purge tsecn1220 --waiver nakama-fix-throwaway-20261220 --apply --json` | Exit 0 | 0.516 |

The 15 timestamped records in
[phases.jsonl](2026-12-20-tenant-secrets/follow-up-nakama/phases.jsonl) include
host discovery, three builds, identity creation, these tenant commands, two
explicit smokes and image removal. All **15 commands exited 0**, with **0
raw-output secret matches**. The four smoke summaries (deploy, explicit
pre-rotation, rotate, explicit post-rotation) total **28 passed, 0 failed,
12 skipped**. Each used pinned Nakama/gateway TLS and sealed Protobuf/KCP.
The three skipped checks per smoke were the database persistence checks,
because the smoke did not receive `GAME_DB_URL`.

### Store-to-container hash proof

The runner decrypted the store into memory and read the running game-server
container's `Config.Env` through a captured `docker inspect` subprocess.
It selected the only `NAKAMA_HTTP_KEY` entry and hashed the UTF-8 value with
SHA-256, without a trailing newline. Only hashes, container IDs, timestamps
and comparison booleans were written; no raw key value was printed or saved.

| Snapshot | Store SHA-256 | Running container SHA-256 |
|---|---|---|
| Before, 06:45:54.171 UTC | `1a916b90c42b18b29b7880cb9dd0ff502eb3ce9f4189ae404af35ea2fc151d06` | `1a916b90c42b18b29b7880cb9dd0ff502eb3ce9f4189ae404af35ea2fc151d06` |
| After, 06:46:02.388 UTC | `8928582a244e19faa6855a800f3d0d7de6214bc36fc229737e1c32afbc05612c` | `8928582a244e19faa6855a800f3d0d7de6214bc36fc229737e1c32afbc05612c` |

The game-server container changed from ID prefix `a615e12e37a5` to
`d04d51de1169`; full IDs and all four hash comparisons are in
[http-key-comparison.json](2026-12-20-tenant-secrets/follow-up-nakama/http-key-comparison.json).
Both snapshots selected a running container via the exact tenant project and
`gameserver-dotnet` service labels. This proves the requested environment-key
propagation; no reward transaction or catalog-authentication RPC was invoked
as an additional test.

### Follow-up cleanup and artifact checks

Purge removed the tenant's retained volumes and retired ciphertext. The three
drill image tags, mode-0600 age identity (`/dev/shm/tsecn1220-identity`) and
tmpfs runtime root (`/dev/shm/tsecn1220-runtime`) were removed. There were **0
tenant containers, 0 volumes and 0 networks** left. All **31 pre-existing
containers** in this follow-up's baseline matched exactly on ID, name, image,
state, start time and restart count. The baseline differs from the earlier
run's count because it was captured afresh after waiting; none was changed by
this worker. BuildKit cache was retained, with no daemon-wide prune.

Sanitized evidence was copied locally with matching archive SHA-256
`f7547ca76722e03d5388d3b2e3e7f566d1df130aa830237af499571928a1db22`.
At **06:47:07.402 UTC**, the scoped finalizer rechecked the baseline and zero
tenant counts, then removed only this follow-up's VM directory and evidence
archive. [cleanup.json](2026-12-20-tenant-secrets/follow-up-nakama/cleanup.json),
[final-cleanup.json](2026-12-20-tenant-secrets/follow-up-nakama/final-cleanup.json)
and the retained purge record provide the cleanup evidence.

With `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`, Python syntax checks
passed for **3 follow-up helpers, 0 errors**. JSON parsing checked **17
follow-up JSON documents and 15 JSONL records, 0 errors**. The original
evidence hashes and the report's original prefix also matched. Generated
bytecode and local temporary archives/binary were removed. No operator IP or
private age identity marker was found in the follow-up files.

**NOT_RUN:** tenant test suites, including
`bash backend/deploy/tests/tenant/tenant_test.sh`; the verification session
owns suites. No product file, branch, index, stash or commit was changed by
this worker. This follow-up added only its evidence subdirectory and this
report section.
