# Pilot onboarding dry run, 2026-12-25 (P6): RUN RECORD

Procedure under test: [`../PILOT-ONBOARDING.md`](../PILOT-ONBOARDING.md). Previous attempt:
[`2026-12-15-pilot-onboarding.md`](2026-12-15-pilot-onboarding.md) (NOT RUN, no SSH). Control plane path
reference: [`2026-12-23-tenant-preflight.md`](2026-12-23-tenant-preflight.md). Task
`s22-admin-console-pilot/p6-dry-run`.

Placeholders only: no IP, no host name, no secret, no password, no token, no certificate pin, no server key,
no cloud resource id. The VM is `<vm-host>`. Times are UTC.

**Status of this file: run record.** The drill ran on 2026-12-25 from 10:16Z to about 10:26Z (see Windows). The
sections Scope, Safety list and Expected observations were written before the run and are unchanged; observed
values are in Results, Cleanup record, Findings and s8 VM items.

## Scope and target

| Item | Value |
|---|---|
| Goal | Onboard one throwaway test org end to end through the hosting-platform control plane, then clean up |
| Target | The cloud test VM `<vm-host>` (parent-granted window only; duration stated in the request to the run lead) |
| Tenant id and org slug | `p6dry1225` (one string for both, per the procedure's naming rule) |
| Customer org and stack | Created through the control plane: customer org via `createTenant`, customer stack via `createStack` |
| Stack runner | The control plane runs `tenant.sh` over SSH as the runner user with an allow-list of verbs; it does not run the runbook's shell commands |
| Sealed transport | `GAMESERVER_SEALED=require` (the `provision` default; the runner never passes `--no-sealed`) |
| TLS | Per-tenant self-signed pair; SANs from `--tls-host`, which the runner takes from `TENANT_TLS_HOSTS` |
| Out of scope | A paying customer, price, CCU or any capacity statement, a rendered Unity client session |

### Which path performs which step

The runbook is written for an operator at a shell on the tenant host. In this drill the control plane
performs some of those steps. Source of this table: hosting-platform `origin/main` at `fedf3f8`, read only.

| Operation | Control plane call | Runner `tenant.sh` verb | Notes |
|---|---|---|---|
| Create org | `createTenant` `POST /v0/tenants` (operator scope, `Idempotency-Key` header) | none | Platform tenant record. This is not the StudioHub org of runbook step 2 |
| Create stack | `createStack` `POST /tenants/{t}/stacks` (admin scope) | `provision --apply` (then `start --apply`) | Returns an operation (`GET /operations/{id}`), kind `provision` |
| Start / stop | `startStack`, `stopStack` | `start --apply`, `stop --apply` | Stop keeps volumes |
| Read state | `getStack`, `getStackHealth`, `listStackEvents` | `status`, `list` | Read only |
| Credentials | `revealStackCredentials` exists in the platform API | none | Runbook 4.3 says no reveal verb; the API route is what to try (see 4.3) |
| Delete stack | `deleteStack` `DELETE .../stacks/{id}` returns 202, operation kind `deprovision` | `deprovision --apply` | Retains volumes |
| Delete org | **none** | none | No tenant delete and no purge route in the platform API (to re-confirm at the start of the window) |

Runner allow-list: `provision`, `deprovision`, `start`, `stop`, `status`, `list`, `deploy`, `history`,
`export`; `--apply` only for `provision`, `deprovision`, `start`, `stop`, `export`. The runner never calls
`endpoint`, never passes `--no-sealed`, and passes `--tls-host` from `TENANT_TLS_HOSTS`.

Path column used in the Results table: **CP** = performed by the control plane runner, **OP** = performed by
the operator at a shell on `<vm-host>` or on the operator machine, **HUB** = StudioHub console or CLI,
**DOC** = owner or document step, no command.

## Safety list

1. No VM or live API action before the run lead grants the window with a stated duration. Ask first.
2. No secret, token, IP, host name, key path or cloud resource id in this record, in a message or in a log.
3. Operator and tenant tokens are short-lived, kept in a 0700 tmpfs directory on the VM or the operator
   machine, revoked at the end (each revoke confirmed by a 401 probe), and recorded by public token id prefix
   only.
4. Deploy hold taken before the first change and cleared only by its owner (this drill) at the end. Never
   clear someone else's hold; a foreign hold ends the window.
5. Existing stacks are not touched: snapshot containers before and after (`studio-hub`, `rpg-mmo-meta`,
   `rpg-mmo-test-cloud`, any `rpgt-*`, including the operator tree's tenants). Abort if available host memory
   falls below 1 GiB.
6. No `down --volumes`, no `--no-sealed`, no `--no-tls`, no `docker compose` command against a project that
   is not `rpg-t-p6dry1225`.
7. Host budget changes (if the stack create answers `409 no-host-capacity`) only as approved by the run lead,
   and restored in the same window.
8. Temporary firewall rules (SSH ingress) only as granted, removed at the window end, listed in Windows.
9. Test org only: no real customer data, no real email address, no price, no CCU figure.
10. Stop and report on the first unexpected error; do not work around a refusal by widening sudoers,
    permissions or the allow-list.

## Expected observations, written before running

| Step | Expected |
|---|---|
| 1.1 Host capacity | Numbers recorded (CPU count, RAM, free disk, sum of memory limits, tenant count). The platform's per-stack reservation (5250 mCPU / 2816 MiB, from the 2026-12-23 record) still has to fit the host budget; if not, `409 no-host-capacity` at 3.2 |
| 1.2 Deploy hold | No foreign hold; own hold taken for the window |
| 1.3 Backups green | Tenant timer present with the 2026-12-23 drop-ins; newest manifest rows `result=success` |
| 1.4 Alerts quiet | `[]` or only the known `GatewayRedisUnreachable` (#578) |
| 2.1 Hub feature | Not exercised by the control plane path. If the Hub is used for step 2, `studio.org.provision` is expected present only if the Hub was updated since the 2026-12-15 record; otherwise FAIL as then |
| 2.2 Org | `createTenant` answers 201 once; a repeat with the same `Idempotency-Key` replays the same result; a new key with the same slug answers a conflict. Org is a platform tenant record with no owner password |
| 2.3 First password | Not applicable on the control plane path (no temporary password). HUB path only if the Hub provisions an owner: NOT_RUN unless the Hub has PR #17 |
| 3.1 Prerequisites | Plugin present in the platform tenant tree; the `sudo -n -l /usr/bin/chown 65532:65532 -- ...` probe exits 0 for the runner user; `openssl`, `curl` present. Runbook text still names the right probe (fixed after 2026-12-23) |
| 3.2 Provision | `createStack` accepted (202), operation `provision` reaches `succeeded`; a slot is chosen that skips live ports; `TLS: on`, fingerprint printed in the operation output or readable with `status`; `Limits:` line present. Preflight prints the `environments.tsv` warning (expected) |
| 3.3 Know what you got | `list --json` and `status` show the tenant, 18-port block, TLS on, fingerprint |
| 3.4 Sealed and public endpoint | Env file mode 600; `GAMESERVER_SEALED=require`. The runner never calls `endpoint`, so `GAMESERVER_PUBLIC_ADDR` is expected to stay hostless (`:<game-udp-port>`) unless the control plane sets it another way. **If hostless, that is a finding**: the runbook's step 3.4 needs a CP-path note or an OP `endpoint` run |
| 3.5 Start | Stack status `running`, health `ok`; services gameserver, gateway, nakama, postgres, postgres-game, redis present (one-shot `postgres-game-roles` may show `partial`) |
| 3.6 Firewall | Only the three public ports wildcard-bound; others `127.0.0.1`. Provider rules: not added unless the run lead grants it. Outside-in probes NOT_RUN if no rule |
| 3.7 Deploy and smoke | `deploy` is on the runner allow-list but the stack create path pins the default image; a pinned-image deploy and smoke are OP unless the control plane deploys. Four log lines present: `"tls":true,"encrypted":true`, `Sealed session: REQUIRED`, `nakama: TLS ON`, `NakamaTLS:` |
| 3.8 Tenant watch | `start --apply` registers the tenant; watch profile state on the host decides `Watch: on`; probe series and rules checked only if the profile is running |
| 3.9 Release hold | Own hold cleared, file gone |
| 4.1-4.2 Handover data, pin | `tls.crt` and fingerprint readable by the operator; `tls.key` and env file never exported |
| 4.3 Key reveal | Compare `revealStackCredentials` against the runbook's "no reveal verb": expected a mismatch to record. Value never recorded |
| 4.4 Client flags | Flags copied from the runbook with the tenant ports; no client is run |
| 4.5 Customer confirmation | NOT_RUN: no customer and no client in a dry run. A sealed smoketest is the stand-in if 3.7 ran |
| 5.1 Backup schedule | Already installed on the host; drop-ins verified, not changed |
| 5.2 First backup set | The tenant is in the registry the backup unit reads only if the platform tree registry is the one the unit uses. **Expected finding**: the unit reads the operator tree, so the platform tree's tenant may not be backed up. Verify, do not assume |
| 6 Contract checklist | DOC: reviewed against the text, no price, CCU or availability figure |
| 7.1 Final backup and export | Depends on 5.2. `export` is on the runner allow-list; `pg_restore --list` on both dumps if dumps exist |
| 7.2 Stop and deprovision | `stopStack`, then `deleteStack` answers 202, operation `deprovision` `succeeded`; no containers of `rpg-t-p6dry1225`; registry row gone; volumes retained |
| 7.3 Retention and purge | No purge route: volumes and retired env stay until removed by hand (OP, named volumes only, after the run lead approves). Org record stays |

## Results

Run window 2026-12-25T10:16Z to 10:26Z (live work), on the cloud test VM `<vm-host>`. Path: **CP** =
control plane, **OP** = operator shell on the VM, **HUB** = StudioHub, **DOC** = paper. Rows 3.4, 3.6 and 3.7
are split because one step produced both a pass and a failure; each part counts once. Evidence files:
[`2026-12-25-p6-pilot-dry-run/`](2026-12-25-p6-pilot-dry-run/) (`api-timeline.md`, `smoke-summary.txt`,
`container-inventory.md`).

| Step | Path | Result | Observed / reason |
|---|---|---|---|
| 1.1 Host capacity | OP | FAIL | 2 vCPU, 7776 MiB RAM (5145 MiB available at 10:17Z), root disk 48 GiB with 8.6 GiB free (83% used), 0 tenants in the runner registry and 1 (`bklaunch`) in the operator registry. Sum of the memory limits of all running containers before the test tenant: 13376 MiB, already above host RAM; the test tenant adds 2688 MiB (gameserver 256, gateway 128, nakama 1024, two postgres 512 each, redis 256). The runbook rule ("if the sum does not fit, stop: another host") is not met; the drill ran on the run lead's approval. Platform budget: cpu 6 / 3072 MiB, configured usage 10.5 / 5632 MiB, so `createStack` was refused (see 3.2). Current use was low (about 2.6 GiB used) |
| 1.2 Deploy hold | OP | PASS | At 10:18:05Z a hold file existed at the `DEPLOY_HOLD_FILE` path, mode 640, owner `gha-runner`, with `owner=p6-dry-run task lead`, `task=s22-admin-console-pilot/p6-dry-run`, `expires=2026-12-25T12:50:00Z`; set by the task lead at 10:15:52Z, no foreign hold, no legacy file at the runner home. Still present at 10:25:39Z; the task lead clears it. The runbook command `gh variable list` was not run on the VM (no `gh` use); the path came from the task lead |
| 1.3 Backups green | OP | PASS | `rpg-tenant-backup.timer` last 04:49:29Z, next 2026-12-26 04:52:49Z; `rpg-offsite-backup.timer` last 03:19:45Z, next 2026-12-26 03:18:49Z. Newest manifest `20261225T044929Z-bVZ91U.tsv`: 1 row, tenant `bklaunch`, step `offsite`, result `success` |
| 1.4 Alerts quiet | OP | FAIL | 1 active alert: `HostRootFilesystemUsageHigh` (warning, root filesystem over 80%). Not `[]` and not the known `GatewayRedisUnreachable`. Cause is disk use, not this drill (82% before and after). The host-down probe secrets and the `[DRILL]` webhook run were not checked (no `gh`, not dispatched): NOT_RUN for that part |
| 2.1 Hub has the feature | HUB / OP | PASS | Read only. Running Hub API image `studio-os/api:s12-a3c75a8f4d57` (created 2026-12-23T05:37Z); inside it `modules/studio/src/orgs.ts:387` registers `studio.org.provision`. The runbook text "the Hub on the cloud test VM predates this feature" is out of date (F9) |
| 2.2 Provision the org | CP (`createTenant`) | PASS | 201 at 10:18:14Z for id `p6dry1225` (display name "P6 dry run 2026-12-25"), Location `/v0/tenants/p6dry1225`; replay with the same key and body 201 with the same body; new key and same id 409 `tenant-exists`; same key and different body 422 `idempotency-key-reused`. A platform tenant record, no owner password. The HUB org (`studio.org.provision`) was not created: no staff session without new credentials |
| 2.3 Hand over the first password | HUB / DOC | NOT_RUN | No Hub org was provisioned (no staff session), and the control plane path has no temporary password |
| 3.1 Prerequisites on the host | OP | PASS | In the runner tree: `modules/nakama.so` present; `sudo -n -l /usr/bin/chown 65532:65532 -- ...` exits 0 as the runner user (`chown-sudo-ok`); `openssl` present. `command -v openssl curl` printed only the first name under `sh` (dash checks one name); `curl` worked in the deploy health check, so it is present (F11) |
| 3.2 Dry run, then provision | CP (`createStack`) | PASS | Attempt 1 at 10:18:20Z: 409 `no-host-capacity` (budget headroom 0). After the approved budget change (cpu 15.75, 8448 MiB at 10:20:28Z) `createStack` answered 202 and operation `provision` reached `succeeded` at 10:20:54Z (26 s). Slot 20100-20117, `TLS: on`, fingerprint readable with `status` (not recorded here). The dry run of `provision` and the preflight `environments.tsv` warning were not seen: the control plane applies directly and its operation record has no output field, so no `Limits:` line (F7). Limits read from `docker inspect` instead (gameserver 1 CPU / 256 MiB, gateway 0.5 / 128, nakama 1 / 1024, each postgres 1 / 512, redis 0.5 / 256) |
| 3.3 Know what you got | CP (`getStack`) and OP (`list --json`, `status`) | PASS | Runner `list --json`: tier starter, project `rpg-t-p6dry1225`, 18-port block, gateway TCP 20100, game UDP 20102, Nakama HTTP 20108. `status`: `TLS: on`, fingerprint, `Watch: on`. `getStack`: status `running`, health `ok`, endpoints with a public host name. `./tenant/tenant.sh list` run as the plain operator user on the operator tree printed a header only, exit 0, because the registry there is root-only (F10) |
| 3.4a Sealed transport | OP (env check) | PASS | Env file mode 600, owner the runner user; `GAMESERVER_SEALED=require`; `TLS_DIR` points at the tenant TLS directory |
| 3.4b Public endpoint | OP; `endpoint` not run by CP | FAIL | `GAMESERVER_PUBLIC_ADDR=:20102` (hostless) and `status` shows `Public host:` empty. The smoketest join log shows `server=:20102 (kcp)`: the gateway hands out a hostless `ServerAddr`, which a client cannot dial. The control plane never ran `endpoint` (F2) |
| 3.5 Start | CP (`createStack` runs provision then start) | PASS | Stack `running`, health `ok` at 10:20:54Z. Services gameserver-dotnet, gateway, nakama, postgres, postgres-game, redis up; `postgres-game-roles` exited (0) as expected. `getStackHealth` answered `healthy` with all three services `unknown` (F8). Available memory after start 5022 MiB |
| 3.6a Binds | OP | PASS | `ss -ltnup`: wildcard binds only on TCP 20100, TCP 20108 and UDP 20102; loopback (`127.0.0.1`) for 20101, 20103, 20104, 20105, 20106, 20107, 20109, 20110; 20111-20117 not bound |
| 3.6b Provider rules and outside-in probes | OP | NOT_RUN | The window allows the SSH rule only; no provider firewall rule for tenant ports, so no outside-in `curl`/`openssl s_client` probe |
| 3.7a Deploy a pinned image and smoke | OP (runner user, `tenant.sh deploy`) | PASS | Image already on the host, pinned CD SHA `85c28ed...`; dry run read first, then `--apply` 10:21:41Z to 10:21:50Z: `APPLIED: gameserver-dotnet live on <pinned image>`, history line `live` ("healthy and smoke passed"), `SMOKE=PASS`, 7 passed, 0 failed, 3 skipped (`gamestate_*`, `GAME_DB_URL` unset), sealed join `sealed=true`, `server_identity_verified=true`. The gateway container stays on `rpg-mmo/gateway:dev` (deploy swaps the game server only). Redacted summary: `2026-12-25-p6-pilot-dry-run/smoke-summary.txt` |
| 3.7b Four log lines | OP | FAIL | 3 of 4: gateway `"tls":true,"encrypted":true` present; `Sealed session: REQUIRED` present; `NakamaTLS:` present. `nakama: TLS ON` **absent** (count 0): the tenant overlay replaces the compose entrypoint, the Nakama log carries `SSL mode enabled` instead (F4) |
| 3.7c Negative sealed test | OP | NOT_RUN | The runbook script reads `JWT_SECRET`, `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` from the env file, which holds only comments (the values are age-encrypted in `state/secrets/`). The script exits 1 silently (F5). Not worked around |
| 3.8 Tenant watch | OP | FAIL | `status` says `Watch: on` and the targets file exists in the runner tree `tenant/watch`, but the running `rpg-tenant-watch` container mounts the **operator** tree `tenant/watch`, which has only `bklaunch`. `rpg_tenant_probe_up{tenant="p6dry1225"}` returned 0 series at 10:23:03Z and 10:23:37Z while `bklaunch` has them. Rules `TenantGameServerDown`, `TenantGatewayDown`, `TenantWatchStale` are loaded and inactive. `tenant.sh check` on the operator tree: `Host: READY (tenant watch running, 1 registered tenant(s))`; on the runner tree the `check` verb does not exist (usage, exit 2). A CP-created tenant is therefore unwatched while `Watch: on` (F3) |
| 3.9 Release the hold | OP | NOT_RUN | The hold is the task lead's; this session never clears it. Present at 10:25:39Z, to be cleared by the task lead |
| 4.1 What the customer gets | DOC / OP | PASS | `getStack` endpoints: gateway TCP 20100, game UDP 20102, Nakama HTTPS 20108, all with a public DNS name; `tls.key` and the env file not exported. Caveat: the advertised game address is hostless (3.4b) |
| 4.2 The pin | OP | PASS | `status` prints the SHA-256 fingerprint (recorded nowhere here); TLS directory present for the tenant; `tls.crt` not copied out |
| 4.3 Server key reveal | CP (`revealStackCredentials`) | FAIL | First call with an empty JSON body 422 validation (the contract says no body); with no body: 500 `credentials-unavailable`, `Cache-Control: no-store`, no value released; the replay also 500 (not 409 already-revealed), so the one-time entitlement seems unused. Runbook's manual `grep NAKAMA_SERVER_KEY=` finds nothing: the env file has only the comment `NAKAMA_SERVER_KEY: encrypted in state/secrets/<tenant>.env.age` (F5, F6). Value never read or recorded |
| 4.4 Client flags | DOC | PASS | Paper check with this tenant's ports (gateway 20100, Nakama 20108, UDP 20102); no client run; blocked on the hostless address (3.4b) and on content URLs (known open item) |
| 4.5 Confirm with the customer | DOC | NOT_RUN | No customer, no client in a dry run. The sealed smoketest of 3.7a is the stand-in |
| 5.1 Host schedule | OP | PASS | Timer enabled and unchanged (see 1.3). Service drop-in sets `RPG_DEPLOY_DIR` to the **operator** checkout, `EnvironmentFile=/etc/rpg-mmo/tenant-backup.env` loads (6 keys). The runbook text "the timer was not installed on the cloud test VM" is out of date (F9) |
| 5.2 First backup set | OP | FAIL | `bash tenant/backup-tenants.sh --tenant p6dry1225` on the operator tree (the one the unit reads): `Tenant p6dry1225 is not registered`, exit 1. On the runner tree (not read by the unit) the dry run lists containers `rpgt-p6dry1225-{postgres,postgres-game,redis}`, dumps `/var/backups/rpg-mmo-tenants/p6dry1225` and an incomplete off-host path. A CP-created tenant is not in any backup run (F1). The service was not started, as instructed |
| 6 Contract checklist | DOC | PASS | Paper review of the 12 items against the runbook text: no price, CCU, uptime or latency figure appears in the checklist; item 2 needs the resolved `Limits:` line, which the CP path does not print (F7). Owner sign-off: NOT_RUN (no owner signature in a dry run) |
| 7.1 Final backup and export | OP, CP (`export`) | NOT_RUN | Depends on 5.2 (tenant not in the backup registry) and the backup service was not started; `export` exists in the runner verb list but was not run on a throwaway tenant. The runbook says "no export verb": out of date (F9) |
| 7.2 Stop and deprovision | CP (`stopStack`, `deleteStack`) | PASS | `stopStack` 202 at 10:24:02Z, operation `succeeded` 10:24:10Z, `status` stopped, `Watch: off`, no containers left. `deleteStack` 202 at 10:24:20Z, operation kind `deprovision` `succeeded` 10:24:24Z; `listStacks` empty, `getStack` 404; registry row gone (header only, 1 line); 3 named volumes retained; retired `env`, `secrets.age` and `tls` of the tenant present |
| 7.3a Purge verb | OP (runner user) | FAIL | The runbook says there is no purge verb: `tenant.sh purge <id> (--export-manifest <path> \| --waiver <id>) [--apply]` exists. Dry run with a waiver: `tenant: [Errno 13] Permission denied: '/var/backups/rpg-mmo-tenants/p6dry1225'` / `Purge verification failed; nothing removed`, because the backup root is root-only and the runner user cannot read it (F12). Nothing was removed by it |
| 7.3b Manual cleanup | OP | PASS | Removed by exact name: 3 named volumes, retired env, secrets file and TLS directory of this tenant only (see Cleanup record). Counts verified |

Counts: 18 PASS, 8 FAIL, 6 NOT_RUN (32 rows). FAIL: 1.1, 1.4, 3.4b, 3.7b, 3.8, 4.3, 5.2, 7.3a. NOT_RUN: 2.3, 3.6b,
3.7c, 3.9, 4.5, 7.1. A FAIL names a runbook or platform error or a gate that was not met; none of them stopped the
drill, and the test org was onboarded end to end on the control plane path (create org, create stack, TLS and
sealed `require`, pinned image deploy, sealed smoke PASS, stop, delete) with the failing steps named above.

## Cleanup plan

1. `stopStack`, then `deleteStack` for the stack of `p6dry1225` (deprovision keeps volumes). Confirm
   operation `succeeded` and no containers of project `rpg-t-p6dry1225`.
2. Org: **no tenant delete and no purge route exists** in the platform API (re-confirm against the live API
   at the start of the window; if one now exists, use it and record it). If still absent, the org stays as a
   record with no stack, as `s13-demo2` did. Record that explicitly. Do not touch the database directly.
3. Volumes and retired env: named volumes of the throwaway tenant removed by hand only with the run lead's
   approval, by exact name; `state/retired/p6dry1225.*` removed by hand with the same approval or left and
   listed.
4. Hub org, if one was created in step 2: disable its owner user (`studio.user.disable`); the Hub has no org
   delete.
5. Revoke every token issued, confirm each with a 401 probe. Shred the tmpfs directory. Clear the own deploy
   hold. Restore any host budget change. Remove any temporary firewall or SSH rule.
6. Container snapshot after the run equals the snapshot before, except the volumes retained by step 1.

## Cleanup record

| Item | Result |
|---|---|
| Stack `p6dry1225` | `stopStack` and `deleteStack` through the API; operation kind `deprovision` `succeeded` at 10:24:24Z. No container of project `rpg-t-p6dry1225` remains (0), network 0 |
| Volumes | After deprovision 3 named volumes remained (`rpg-t-p6dry1225_postgres-data`, `_postgres-game-data`, `_redis-data`). Removed at 10:25:00Z with `docker volume rm` by those three exact names; `docker volume ls --filter name=rpg-t-p6dry1225` now lists 0. No prune, no other project touched |
| Retired state | `state/retired/p6dry1225.env`, `.secrets.age`, `.tls/` of this tenant removed by exact name (the `s13-demo2.*` entries beside them were left). `state/history/p6dry1225.tsv` (deploy history, names an image only) stays, as `purge` would keep it. The `purge` verb itself failed on permissions (7.3a) |
| Registry | Runner tree `tenant/state/tenants.tsv`: header only (1 line) after deprovision. Operator tree registry: header plus `bklaunch` (2 lines), untouched. `tenant/watch` of the runner tree empty |
| Org (platform tenant `p6dry1225`) | **Remains.** No tenant delete and no purge route: re-confirmed at 10:25Z in hosting-platform `origin/main` (`fedf3f8`) `api/openapi.yaml`: `/tenants/{tenant_id}` has `get` only, no `deleteTenant` operation; the only `delete` operations are `revokeApiToken`, repository connection, `deleteStack` and analytics sink. The record stays with no stack, as `s13-demo2` did. Id prefix `p6dry` |
| Principal | The bootstrap CLI created service principal `p6dry1225-operator` with grants on `l13bootstrap` and (by `createTenant`) on `p6dry1225`. The principal and grants remain; no API removes them. Token revoked |
| Token | `hpt_tok_105367dea...` revoked at 10:25:29Z (`revokeApiToken` 204); the next two calls with it answered 401 (`listTenants`, `listStacks`) |
| tmpfs | The 0700 tmpfs directory on the VM (token file, helper, response files including the failed reveal response) shredded and removed; leftover temporary files of the negative test shredded |
| Host budget | Restored at 10:24:33Z to cpu 6 / 3072 MiB; read back `{cpu: 6, memory_mib: 3072}`, state `active`. Configured usage still 10.5 / 5632 (the two failed stacks, see Findings) |
| Deploy hold | Not touched; the task lead clears it |
| Hub org | None created, nothing to disable |
| Container inventory | Before and after identical for all other projects: [`container-inventory.md`](2026-12-25-p6-pilot-dry-run/container-inventory.md) |

## Windows

| What | Start | End | Purpose |
|---|---|---|---|
| VM window (parent-granted) | 2026-12-25T10:14:40Z | 2026-12-25T12:44:40Z (hard stop for live work 12:25Z) | Drill. Live work used 10:16:35Z to about 10:26Z |
| Deploy hold (task lead's) | 10:15:52Z | expires 12:50:00Z, cleared by the task lead | Drill |
| Temporary SSH ingress rule (task lead's) | 10:14:40Z | revoked by the task lead | Operator access; no other rule touched or created |
| Host budget change | 10:20:28Z (6 / 3072 to 15.75 / 8448) | 10:24:33Z (restored, read back) | Admit one Starter stack, approved by the run lead |

| Token (public id prefix) | Kind | Issued | Revoked |
|---|---|---|---|
| `hpt_tok_105367dea` | operator, scopes read, operate, admin, operator, one disposable principal | 10:17:37Z | 10:25:29Z, 401 confirmed |

## Findings and runbook changes

Each item names the exact step and what is wrong. Fixes to `PILOT-ONBOARDING.md` are for the later subtask;
nothing was edited there.

**Runbook errors and gaps**

| # | Step | What is wrong | Suggested change |
|---|---|---|---|
| F1 | 5.1, 5.2, 7.1 | The backup unit reads the **operator** checkout (`RPG_DEPLOY_DIR` drop-in), but a control plane stack is registered in the **runner** tree. The tenant is "not registered" for the backup run, so a CP-created tenant is never backed up | Say which registry the unit reads; make the runner tree and the unit share one registry or add a second timer, before any pilot is created through the control plane |
| F2 | 3.4 | The control plane runner never calls `endpoint`: `GAMESERVER_PUBLIC_ADDR` stays `:<game-udp-port>` and the gateway returns it verbatim (`server=:20102`). The API's `endpoints` show a host, the env file and the gateway do not | Add a CP-path note and an OP `endpoint --apply` run, or have the runner pass the host (`TENANT_TLS_HOSTS`) to `endpoint` |
| F3 | 3.8 | `Watch: on` is printed for a CP stack but the running `tenant-watch` mounts the operator tree `tenant/watch`; the runner tree targets file is never read. `rpg_tenant_probe_up` has no series for the tenant. `tenant.sh check` does not exist in the runner tree (older checkout) | Require the series check (already there) as the pass criterion and note the two trees; point both at one watch directory |
| F4 | 3.7 | `docker logs <prefix>-nakama \| grep 'nakama: TLS ON'` matches nothing on a tenant: the tenant secret entrypoint replaces the compose entrypoint. The real line is `SSL mode enabled` | Change the expected line, or add the echo to `tenant-secret-entrypoint.sh` |
| F5 | 3.7 (negative test), 4.3 | Secrets are age-encrypted at rest. The env file has only `# NAKAMA_SERVER_KEY: encrypted in state/secrets/<tenant>.env.age`; `tenant_env_get` of `JWT_SECRET`, `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` fails, the script exits 1 with no message, and the `grep '^NAKAMA_SERVER_KEY='` of 4.3 finds nothing | Rewrite 3.7 negative test and 4.3 for the encrypted store, or name the verb that decrypts one key |
| F6 | 4.3, pending table, "disagree" table | "There is no reveal verb" is out of date: `revealStackCredentials` exists, but on this host it answers 500 `credentials-unavailable` (no value released, replay also 500, entitlement apparently unused). Call takes no body (a `{}` body gave 422) | Record the route and its present failure; the cause was not diagnosed (likely the runner reading the env file, unverified) |
| F7 | 3.2, 6 item 2 | The CP path shows no `Limits:` line or dry run output (operation has no output field), yet item 2 of the checklist copies "the resolved `Limits:` line from the record" | Say to read limits from `docker inspect` or `status --json`, or expose them in the API |
| F8 | 3.5 | `getStackHealth` answers `healthy` with gateway, `nakama_http`, `game_udp` all `unknown`; `getStack` health `ok` comes from the runner `status` only | Note it; do not read `healthy` as a probe result |
| F9 | Intro table, 2.1, 5.1, 7.1, 7.3, "What is real" | Stale statements: "Hub on the cloud VM predates PR #17" (the running image has `studio.org.provision`); "timer not installed on the cloud test VM" (installed, drop-ins present); "no export verb" and "no purge verb" (both exist in `tenant.sh`) | Update the text; keep the purge caveat of F12 |
| F10 | 1.1, 3.3 | `./tenant/tenant.sh list` run as the plain operator user prints a header and exits 0 when the registry is root-only (operator tree state is mode 0700 root): it looks like "no tenants" | Run with `sudo`, or have the verb fail when the registry cannot be read |
| F11 | 3.1 | `command -v openssl curl` reports only the first name under dash. The sudo probe line is correct (exit 0 for the runner user) | Use two `command -v` calls |
| F12 | 7.3 | `tenant.sh purge <id> --waiver <id>` as the runner user fails: `Permission denied: '/var/backups/rpg-mmo-tenants/p6dry1225'` (backup root root-only). The runbook's manual `down --volumes` is not what ran; cleanup used exact volume names | Run purge with the rights it needs or give the runner the one directory; record that on a CP host purge is manual until then |
| F13 | 1.1 | "If the sum of limits does not fit, stop" cannot be met on this host (13376 MiB of limits on 7776 MiB RAM before any tenant) | State the accepted overcommit for the test VM, or drop the sum rule for it |
| F14 | 2.2, "Who does what" | The org step differs per path: CP `createTenant` makes a platform tenant (no owner, no password), HUB `studio.org.provision` makes the customer owner. The runbook describes the HUB one only. Org removal: neither path has a delete | Describe both and the remains-forever rule for test orgs |
| F15 | 3.2 | Capacity is not a shell check on the CP path: `createStack` returns 409 `no-host-capacity` from the configured budget. The configured numbers (cpu 6, 3072 MiB) were already used by 2 failed stacks | Add the `no-host-capacity` outcome and the budget change gate (owner approval, restore in the window) |

**Findings outside this drill's scope (owner decision pending, not touched)**

- Host `<cp-host-id>` configured usage 10.5 cpu / 5632 MiB comes from two stacks in status `failed` that were
  never deprovisioned: tenants `s12-demo` and `s13-demo`. Every new stack is refused until they are deleted or
  the budget is raised.
- 8 other stack rows sit in status `deprovisioning` with `deleted_at` set: `l13hubtest` to `l13hubtest5`,
  `s13-demo2`, `s13-hprp1`, `s13-vmw1` (the last since 2026-12-25 02:58Z). They may be stuck deprovision
  operations. Not touched.
- The runner tree is an older checkout than the operator tree (`COMMIT` `ddddf59` against develop `85c28ed`):
  it lacks `tenant.sh check` and other newer verbs.
- Warning alert `HostRootFilesystemUsageHigh` was firing at 82% to 83% root usage before and after the run.
- Operator token bootstrap needs an existing tenant; the CLI issued the token on `l13bootstrap`. No operator
  token existed to reuse, so one disposable token and principal were created (principal remains).

## s8 VM items

**(a) Second empty registry under `/srv/hosting-tenants`.** The runner tree registry
`/srv/hosting-tenants/backend/deploy/tenant/state/tenants.tsv` is the control plane's own (header only, 1 line,
before the test; one row while the tenant existed; header only again, 1 line, after deprovision). The operator
tree registry `~/rpg-mmo-server/backend/deploy/tenant/state/tenants.tsv` has 2 lines (header and `bklaunch`) and
is root-only. No other registry file exists under `/srv/hosting-tenants` or the operator tree: the only other
`tenants.tsv` files are archived copies (about 100 files) under `backend/loadtest/results/2026-12-17-density-c854df9/`
(0 to 9 lines each, evidence, not registries). Nothing removed: the runner registry is the control plane's
live file, and the archives are evidence. Result: no orphaned second registry found; recorded and left.

**(b) Stale `while pgrep -f "stack.sh up"` loop.** Found with `ps -eo pid,ppid,etimes,args`: PID 3759832,
parent 1, user `ubuntu`, age 1286175 s (about 14.9 days),
`bash -c while pgrep -f "stack.sh up" >/dev/null; do sleep 10; done; tail -3 /tmp/drill-release-up.log`.
No other `stack.sh` process existed. The loop's own command line contains `stack.sh up`, so `pgrep -f` matches
the loop itself and it can never end (the waited-for run finished long ago). Killed by number at 2026-12-25T10:25Z
with `kill 3759832`; confirmed gone. No other process touched.

## Reference

Format of a control plane acceptance record: hosting-platform `docs/acceptance/2026-12-15-control-plane-vm/`.
Evidence files: [`2026-12-25-p6-pilot-dry-run/`](2026-12-25-p6-pilot-dry-run/).
