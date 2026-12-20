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
