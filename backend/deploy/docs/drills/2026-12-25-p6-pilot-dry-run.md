# Pilot onboarding dry run, 2026-12-25 (P6): SKELETON, NOT RUN

Procedure under test: [`../PILOT-ONBOARDING.md`](../PILOT-ONBOARDING.md). Previous attempt:
[`2026-12-15-pilot-onboarding.md`](2026-12-15-pilot-onboarding.md) (NOT RUN, no SSH). Control plane path
reference: [`2026-12-23-tenant-preflight.md`](2026-12-23-tenant-preflight.md). Task
`s22-admin-console-pilot/p6-dry-run`.

Placeholders only: no IP, no host name, no secret, no password, no token, no certificate pin, no server key,
no cloud resource id. The VM is `<vm-host>`. Times are UTC.

**Status of this file: skeleton.** Every result below is `NOT_RUN`. The expected observations are written
before any run and must not be edited after it; observed values go into the Results table and the Findings
section.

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

All rows `NOT_RUN`. No row is PASS until the run records the observed value.

| Step | Path | Result | Observed / reason |
|---|---|---|---|
| 1.1 Host capacity | OP | NOT_RUN | TBD |
| 1.2 Deploy hold | OP | NOT_RUN | TBD |
| 1.3 Backups green | OP | NOT_RUN | TBD |
| 1.4 Alerts quiet | OP | NOT_RUN | TBD |
| 2.1 Hub has the feature | HUB / OP | NOT_RUN | TBD |
| 2.2 Provision the org | CP (`createTenant`) | NOT_RUN | TBD |
| 2.3 Hand over the first password | HUB / DOC | NOT_RUN | TBD |
| 3.1 Prerequisites on the host | OP | NOT_RUN | TBD |
| 3.2 Dry run, then provision | CP (`createStack`, `provision --apply`) | NOT_RUN | TBD |
| 3.3 Know what you got | CP (`getStack`) and OP (`list --json`, `status`) | NOT_RUN | TBD |
| 3.4 Sealed transport and public endpoint | OP (env check); `endpoint` not run by CP | NOT_RUN | TBD |
| 3.5 Start | CP (`start --apply`) | NOT_RUN | TBD |
| 3.6 Public endpoint and firewall | OP | NOT_RUN | TBD |
| 3.7 Deploy a pinned image and smoke | OP, or CP if `deploy` is wired | NOT_RUN | TBD |
| 3.8 Tenant watch | OP | NOT_RUN | TBD |
| 3.9 Release the hold | OP | NOT_RUN | TBD |
| 4.1 What the customer gets | DOC / OP | NOT_RUN | TBD |
| 4.2 The pin | OP | NOT_RUN | TBD |
| 4.3 Server key reveal | CP (`revealStackCredentials`) or OP (`grep`) | NOT_RUN | TBD |
| 4.4 Client flags | DOC | NOT_RUN | TBD |
| 4.5 Confirm with the customer | DOC | NOT_RUN | TBD |
| 5.1 Host schedule | OP | NOT_RUN | TBD |
| 5.2 First backup set | OP | NOT_RUN | TBD |
| 6 Contract checklist | DOC | NOT_RUN | TBD |
| 7.1 Final backup and export | OP, CP (`export`) | NOT_RUN | TBD |
| 7.2 Stop and deprovision | CP (`stopStack`, `deleteStack`) | NOT_RUN | TBD |
| 7.3 Backup retention and purge | OP / DOC | NOT_RUN | TBD |

Counts: 0 PASS, 0 FAIL, 27 NOT_RUN rows (to be updated after the run).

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

## Windows

| What | Start | End | Purpose |
|---|---|---|---|
| VM window (parent-granted) | TBD | TBD | Requested duration: TBD |
| Deploy hold | TBD | TBD | Drill |
| Temporary SSH ingress rule | TBD | TBD | If used |
| Host budget change | TBD | TBD | If used |

| Token (public id prefix) | Kind | Issued | Revoked |
|---|---|---|---|
| TBD | | | |

## Findings and runbook changes

TBD after the run. Items already worth checking, from the preparation read (not findings yet):

- Runbook steps that say `tenant.sh` but are performed by the control plane (3.2, 3.5, 7.2) need a path note.
- `tenant.sh endpoint` (3.4) is not on the runner allow-list; a CP-created stack may keep a hostless
  `GAMESERVER_PUBLIC_ADDR`.
- Runbook 4.3 says no credential reveal verb; the platform API has `revealStackCredentials`.
- Runbook 2 describes the StudioHub org, the control plane creates a platform tenant; the two are different
  records.
- Runbook step 7 has no control plane equivalent for org removal.

## Reference

Format of a control plane acceptance record: hosting-platform `docs/acceptance/2026-12-15-control-plane-vm/`.
