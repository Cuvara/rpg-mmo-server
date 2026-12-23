# Drill 2026-12-23: customer stack create refused by the isolation preflight

Task `s13-platform-gaps/srv-tenant-preflight`. This record covers why a customer stack create on the cloud test VM
failed with `urn:hosting-platform:problem:preflight-failed`, what was fixed, and the live proof of the customer path
after the fix. It contains no IP address, host name, token, key path or cloud resource id: the VM is `<vm-host>`.
All times are UTC on 2026-12-23.

## Symptom

At 08:44Z (s12 owner demo, round 2) `integration-hosting.customer.stack.create` for the demo org (tenant `s12-demo`)
failed. The control plane recorded operation `provision`, status `failed`, attempts 1, error type
`urn:hosting-platform:problem:preflight-failed`. hosting-platform maps that type from the tenant script line
`tenant: Isolation preflight failed; nothing written or started` (`server/src/runner/tenant/executor.ts`), raised by
`tenant_preflight` in `tenant/lib.sh` when `preflight-isolation.sh` exits non-zero.

## Diagnosis (read-only)

How the runner reaches the host: the control plane runs the tenant scripts over SSH as the non-sudo user
`hp-deploy` (member of `docker`) in the platform tenant tree `/srv/hosting-tenants/backend/deploy`. That tree was a
plain copy (no Git metadata) from 2026-12-17, older than `develop` (no `tenant/secrets.sh`).

Reproduction, between 09:25Z and 09:38Z, as `hp-deploy` in that tree, with the TLS host the control plane passes:
`tenant.sh provision s12-demo --tls-host <vm-host>` (dry run: writes nothing). Exit 1. The preflight ran with the
runner's own identity (`DEPLOY_ENVIRONMENT=tenant-s12-demo`, `RPG_DEPLOY_DIR=/opt/rpg-mmo-tenants/s12-demo`,
`COMPOSE_PROJECT_NAME=rpg-t-s12-demo`, `COMPOSE_NAME_PREFIX=rpgt-s12-demo`, `ISOLATION_PORTS` = the 18 ports of
slot 0, 20000-20017). Output, abridged:

```
isolation preflight: environment='tenant-s12-demo'
::warning::environment 'tenant-s12-demo' has no row in .../environments.tsv — only the live checks apply to it
    static registry: consistent
    deploy dir: no existing /opt/rpg-mmo-tenants/s12-demo/deploy/.env — first deploy into this directory
::error::port 20000 (gateway) is published by container 'rpgt-bklaunch-gateway' (compose project 'rpg-t-bklaunch'), not by 'rpg-t-s12-demo'. ...
  (the same error for 20001-20010: gateway-metrics, gameserver, gameserver-metrics, postgres, postgres-game,
   redis, nakama-grpc, nakama-http, nakama-console, nakama-metrics)
    port 20011 (grafana): free
    ... 20012-20017 free
    game server gameserver-dotnet: hardened (...)
    game server gameserver-dotnet-map02: hardened (...)
::error::isolation preflight FAILED — refusing to deploy 'tenant-s12-demo'.
tenant: Isolation preflight failed; nothing written or started
```

**Failing check:** check 3, published-port ownership. Checks 0 (static registry), 1 (deploy directory), 2
(container names) and 5 (game server hardening) passed.

**Why the ports were taken:** the VM has two tenant trees, each with its own registry
(`tenant/state/tenants.tsv`):

| Tree | Registry | Tenants |
|---|---|---|
| Operator tree (`~/rpg-mmo-server/backend/deploy` of the operator account) | its own `tenant/state` | `tenant-bklaunch` at slot 0 (ports 20000-20017), the s8 lane's tenant, running since 2026-12-22 17:19Z and kept until 2026-12-24T02:33Z by that lane's plan |
| Platform tree (`/srv/hosting-tenants/backend/deploy`) | its own `tenant/state` | none (header only) |

`provision-tenant.sh` chose the first port block that was free **in its own registry** (`environments.tsv`, its
`tenants.tsv` and the fixed reserved ports). It never asked the Docker daemon or the kernel, so the platform tree
picked slot 0 again. The preflight then saw `rpgt-bklaunch-*` publishing 20000-20010 and refused. **The preflight was
right:** starting `s12-demo` there would have failed half-deployed with bind errors, or worse. The check was not
changed.

The same cause explains the s8 report's note of a "second empty registry" at `/srv/hosting-tenants`. The two
registries were **not merged**: `tenant-bklaunch` is owned by the operator tree and the s8 lane, and copying its row
into the platform registry would make the platform's tenant commands believe they own it. Each tree keeps its own
tenants; the allocator now avoids every port that is live on the host, whichever tree holds it, and the preflight
still refuses any clash of container name or port.

Also seen, not touched: a stale `while pgrep -f "stack.sh up"` shell loop on the VM, reported by the s8 lane. It is
unrelated to the preflight and the fix does not need it; it was left running as instructed and is tracked in
ClickUp `86ez0h21m`.

## Fix

| Commit | Change |
|---|---|
| `fea2abc7` | `tenant/lib.sh` `tenant_live_ports`: host ports published by running containers of other compose projects plus TCP/UDP listeners from `ss -ltun`. `provision-tenant.sh`: a fresh allocation (and a stored `--reuse-secrets` block) skips a block with any live port and prints `Live port check: skipped slot N (port P held on this host)`. Ports of the tenant's own project never count. With `--apply`, a failing `docker ps` refuses (`Cannot check live host ports: ...`); a dry run warns. `TENANT_PORT_CHECK=skip` bypasses it. A registered row keeps its block. `preflight-isolation.sh` is unchanged and stays the authority. |
| `1043dd5c` | `host/sync-tenant-tree.sh`: refreshes the platform tenant tree from a `git archive` (overlay of tracked files; `tenant/state`, `modules/*.so` and `.env` untouched), refuses under a held tenant lock or a valid deploy hold (`--hold-ok` for the operator's own hold), records `COMMIT`, reports the host prerequisites of the current scripts and can create the owner's age identity (`--create-identity`). Runbook: `RUNBOOK-CLOUD-VM.md` section 15. |
| `46294cf6` | Review fixes: other docker-shim suites skip the live port check; `sync-tenant-tree.sh` reports a failed identity creation, re-packs without group/other write, no `eval` home lookup. |
| `ddddf597` | Second root cause (found in live window 1, below). `provision-tenant.sh` prechecks the one sudo right `start` needs, `sudo -n -l /usr/bin/chown 65532:65532 -- <probe>`, instead of `sudo -n true`, and fails closed with `Cannot set tenant runtime secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published`. `secrets.sh`: both chown sites use the `--` form; runtime secret and TLS files are removed with a plain unlink only after `tenant_runtime_unlink_check` proves the runtime directory is the caller's own, mode 0700, without the sticky bit and without symlinks, and fails closed otherwise. `secrets-migrate.sh`: clear failures where only an operator sudo works. The host sudoers rule was not widened. |

Regression tests (WSL, copy of the tree under `/tmp`; the base and first-candidate `tenant_test.sh` runs passed
the case that wraps `tier_provision_test.sh`, the `ddddf597` run did not, on the two real-Compose cases that fail
in the standalone `tier_provision_test.sh` run at base; why the wrapped case passed in the earlier runs was not
isolated):

| Suite | Base `fe029dd4` | Candidate |
|---|---|---|
| `tests/tenant/tenant_test.sh` | PASS, 185 cases, 0 failures | PASS, 190 cases, 0 failures (5 new live-port cases: foreign container moves slot 0 to 1; own project never foreign; docker failure refuses `--apply`; `TENANT_PORT_CHECK=skip`; `ss` listeners) |
| `tests/tenant/sync_tree_test.sh` | absent | 72 passed, 0 failed |
| `tests/tenant/labels_test.sh` | - | PASS, 6 cases |
| `tests/tenant/tier_provision_test.sh` | 17 passed, 2 failed | 17 passed, 2 failed (same two real-Compose cases: failing at base in this environment) |
| `tests/isolation/isolation_test.sh` | 70 cases, 32 passed, 38 failed | identical failure set (failing at base in this environment) |
| `tests/tenant/secrets_test.sh` (after `ddddf597`) | - | 60 passed, 0 failed (10 new chown-only runner cases) |
| `tests/tenant/rotate_test.sh` (after `ddddf597`) | - | 28 passed, 0 failed |
| `tests/tenant/deploy_test.sh` (after `ddddf597`) | - | 80 passed, 0 failed |
| `tests/tenant/tenant_test.sh` (after `ddddf597`) | - | 192 cases, 191 passed; the one failure is the case that wraps `tier_provision_test.sh`, failing on the same two real-Compose cases that fail at base in this environment (2 new cases: a TLS tenant provisioned, started, stopped, restarted and deprovisioned by a uid-1000 runner whose sudo allows only the chown forms) |

The two real-Compose cases fail because the WSL test environment has no `docker compose` plugin
(`unknown shorthand flag: 'p' in -p`); the same cases fail at `fe029dd4`. The isolation suite failures are the same
set at base and candidate.

## Live window 1: 13:30Z-13:54Z

Taken under a deploy hold (13:30:37Z-13:53:52Z), after reading both hold files (none held).

1. **Tree refresh.** `host/sync-tenant-tree.sh --commit 46294cf6... --create-identity --hold-ok --apply` refreshed
   the platform tree. Prerequisite report: all `ok` (owner in the docker group, docker, age, age-keygen, age
   identity, runtime directory, python3, openssl, curl, smoketest). One manual step: an empty `/dev/shm/rpg-mmo-tenants`
   owned by the operator account (left by an earlier lane) blocked `hp-deploy`; it was removed at 13:31:47Z after
   checking it was empty. The default runtime directory being shared by all users of a host is recorded as a
   follow-up below.
2. **Preflight through the runner's own path.** A dry run from inside the control plane container, over its SSH
   transport as `hp-deploy`, for `s12-demo` and for a fresh tenant, printed
   `Live port check: skipped slot 0 (port 20000 held on this host)`, `Slot: 1` and `isolation preflight OK`. The
   preflight was not changed; the allocator now chooses a block it accepts.
3. **Customer path setup.** Tenant `s13-demo` was created at 13:32:52Z with a short-lived operator token. Two
   platform answers on the way, neither a tenant-script defect: `createStack` needs the tenant token to carry the
   `admin` scope (403 with `read,operate`), and the first `createStack` answered `409 no-host-capacity`: each
   stack reserves 5250 mCPU / 2816 MiB and the host budget (6 CPU / 3072 MiB) was already taken by the failed
   `s12-demo` stack. The budget was raised to 12 CPU / 6144 MiB at 13:40:01Z, as approved, and restored at
   13:53:52Z.
4. **Second root cause.** `createStack` was accepted, then the provision operation failed at 13:51:00Z with
   `script-refused`. `provision-tenant.sh --apply` prechecked `sudo -n true`, but the platform runner's sudoers
   rule allows only `/usr/bin/chown 65532\:65532 *` (installed by the cloud bootstrap, the one right `start` needs to
   hand runtime secrets to the game server user). The precheck asked for more than the scripts use and refused
   before writing anything. Fixed in `ddddf597` (above) without widening sudoers. Stack `s13-demo` stayed `failed`;
   nothing was written on the host.
5. **Repository connection.** `connectRepository` for the approved L13 drill repository answered
   `422 repository-inaccessible`: the repository no longer exists and its App installation is not among the
   organization's installations. Build, release and rollback therefore have no source: **BLOCKED** (below).

## Live window 2: 15:03Z-15:18Z

Deploy hold 15:04:11Z-15:18:01Z (both hold files read first: none held). Tree refreshed to `ddddf597` with
`sync-tenant-tree.sh --commit ddddf597... --hold-ok --apply`; prerequisite report all `ok`.

| Step | Expected | Observed |
|---|---|---|
| `sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe` as `hp-deploy` | exit 0 | exit 0 (`sudo -n true` as `hp-deploy`: refused, password required, as before) |
| Dry-run provision of `s13-demo2` as `hp-deploy` in the platform tree | slot 1 (ports 20100-20117 free), `isolation preflight OK` | as expected, exit 0, nothing written |
| Create tenant `s13-demo2` | 201 | created 15:06:09.8Z |
| Budget raise to 18 CPU / 9216 MiB | 200 | applied 15:06:10.7Z; headroom 7.5 CPU / 3584 MiB with the two failed stacks still reserving 10.5 CPU / 5632 MiB |
| `createStack` (tenant token `read,operate,admin`) | 202, provision `succeeded` | operation queued 15:08:51.0Z, `succeeded` 15:09:24.6Z |
| Stack status | `running`, health `ok` | `running`, health `ok`; gateway endpoint on port 20100, game UDP range from 20102 (slot 1) |
| Containers | six `rpgt-s13-demo2-*` | gameserver, gateway, nakama (healthy), postgres, postgres-game, redis (healthy) |
| Logs (`service=gameserver&max_lines=20`) | 200 with game server lines | 200; game server startup lines (sealed session required, per-pod server identity) |
| Metrics | 200 | 200, `range` 1h, step 60 s; CCU and tick series empty (no client connected) |
| Stack events | provision lifecycle | `operation.queued`, `operation.running`, `operation.succeeded` |
| Teardown (`DELETE` stack) | deprovision `succeeded`, no containers left | queued 15:17:27.8Z, `succeeded` 15:17:37.9Z; 0 containers of project `rpg-t-s13-demo2`; platform registry back to header only |
| Budget restore to 6 CPU / 3072 MiB | 200 | restored 15:18:01.3Z |

Host available memory stayed between 4.8 and 5.1 GiB during the window (abort threshold 1 GiB).

Two driver mistakes in this window, both on the drill side, not in the scripts: the first logs call used a query
key the API does not accept (`limit`, answered 422; the accepted keys are `hours`, `until`, `service`,
`max_lines`, `max_bytes`) and was repeated with `max_lines`; a second `POST /tenants` for the already created tenant,
sent with the same idempotency key under a new operator token, answered 404, and that operator token was revoked
28 s later than planned because the driver stopped before its revoke step.

The stack health endpoint answered `status: unknown`, `checked_at: null` for all services in the 8 minutes the
stack ran, while the stack record said health `ok`. That is a hosting-platform health-prober observation, not a
tenant-script defect, and is reported to the run lead.

## Release and rollback: BLOCKED

Build, release and rollback need a connected repository with the shared game logic package and content
(`Packages/com.rpgmmo.shared-gamelogic/`, `GameContent/`) and a GitHub App installation that can read it. The L13
drill repository is gone (`422 repository-inaccessible`). Creating a new private drill repository and installing the
App on it is an owner step; the build, release and rollback proof is a follow-up once it exists.

## Failed stacks left in place

| Tenant | Stack state | Why | Recovery |
|---|---|---|---|
| `s12-demo` | `failed` (provision, `preflight-failed`, 08:44Z) | root cause 1 | recoverable by task `hp-failed-stack-retry` after its deploy; not deprovisioned, as instructed |
| `s13-demo` | `failed` (provision, `script-refused`, 13:51:00Z) | root cause 2 | recoverable by task `hp-failed-stack-retry` after its deploy; the tenant record is kept |

A tenant has one stack identity: while a stack row exists, `createStack` answers 409, and a failed stack allows
only deprovision. The two failed stacks also keep reserving 10.5 CPU / 5632 MiB of the host budget, which is why
each live window needed a temporary budget raise. Tenant `s13-demo2` is kept, with no stack.

## Windows

| What | Start | End | Purpose |
|---|---|---|---|
| Temporary SSH ingress rule | 09:25:19Z | 09:38:27Z | read-only diagnosis |
| Temporary SSH ingress rule | 11:28:06Z | 11:28:34Z | read-only database check |
| Temporary SSH ingress rule | 13:30:27Z | 13:54:15Z | live window 1 |
| Temporary SSH ingress rule | 15:03:58Z | 15:18:31Z | live window 2 |
| Deploy hold | 13:30:37Z | 13:53:52Z | live window 1 |
| Deploy hold | 15:04:11Z | 15:18:01Z | live window 2 |
| Host budget 12 CPU / 6144 MiB | 13:40:01Z | 13:53:52Z | stack create, window 1 |
| Host budget 18 CPU / 9216 MiB | 15:06:10Z | 15:18:01Z | stack create, window 2 |

Short-lived tokens, by the first characters of their public token id (never the bearer secret); issued, revoked,
each revoke confirmed by a 401 probe:

| Token | Kind | Issued | Revoked |
|---|---|---|---|
| `tok_5cb3...` | operator | 13:32:51.9Z | 13:33:49.8Z (self-revoke answered 400 for an empty JSON body; revoked by the next operator token) |
| `tok_a431...` | operator | 13:32:52.9Z | 13:35:11.5Z |
| `tok_cc90...` | tenant | 13:35:11.5Z | 13:35:58.7Z |
| `tok_1f00...` | operator | 13:35:58.5Z | 13:35:58.7Z |
| `tok_6a6e...` | tenant | 13:35:58.7Z | 13:53:52.1Z |
| `tok_670c...` | operator | 13:40:00.98Z | 13:40:01.02Z |
| `tok_ece1...` | operator | 13:53:51.98Z | 13:53:52.02Z |
| `tok_1c64...` | operator | 15:06:09Z | 15:06:09.9Z |
| `tok_08cc...` | operator | 15:06:10Z | 15:06:10.7Z |
| `tok_dc6f...` | operator | 15:06:59.6Z | 15:07:27.4Z |
| `tok_9406...` | operator | 15:07:28.5Z | 15:08:28.3Z |
| `tok_f1cb...` | tenant | 15:08:28.2Z | 15:18:01.6Z |
| `tok_bc9d...` | operator | 15:18:01.3Z | 15:18:01.4Z |

The drill's secrets lived only in a 0700 tmpfs directory on the VM and were shredded at the end of each window.
The stale `pgrep` loop was left running.

## Out of scope, reported

- `docs/PILOT-ONBOARDING.md` still names `sudo -n true` as the runner prerequisite.
- The default runtime directory `/dev/shm/rpg-mmo-tenants` is shared by every user of a host; a directory left by
  one account blocks another (seen in window 1).
- The runner's sudoers rule is installed by the cloud bootstrap, which this task does not own; it was not changed.
- hosting-platform: failed stacks block a new stack and keep their capacity reservation (task
  `hp-failed-stack-retry`); the stack health endpoint stayed `unknown` while the stack record said `ok`.
