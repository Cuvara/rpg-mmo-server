# Pilot onboarding: one concierge customer, start to finish

The operator procedure for taking **one** concierge pilot customer from signed contract to a running,
handed-over tenant, and back out again. It is written against the K1 readiness review
([`READINESS-REVIEW.md`](../../docs/READINESS-REVIEW.md), conditional go, signed 2026-12-14) and uses only
verbs and flags that exist in `backend/deploy/tenant/` on this branch. Where a step depends on work that is
not on this branch, the step says **PENDING** and names what is missing. Nothing here is a capacity,
availability or price statement.

**Status: corrected after the 2026-12-25 dry run on the cloud test VM
([`drills/2026-12-25-p6-pilot-dry-run.md`](drills/2026-12-25-p6-pilot-dry-run.md): 32 rows, 18 PASS, 8 FAIL,
6 NOT_RUN). A throwaway org and stack went through the control plane end to end, with the failing steps named.
Steps marked PASS there are proven on that path only; a step that says "Limitation" below is a known gap in code
(`tenant.sh`, the control plane runner or the backup unit) that this document does not fix. Steps the record
shows as FAIL or NOT_RUN stay unproven. See [Dry run](#dry-run-and-what-it-changed).**

**Two paths.** The procedure is written for an operator at a shell on the tenant host (the **shell path**). The
hosting-platform control plane can create an org and a stack itself (the **control plane path**: `createTenant`,
`createStack`, `deleteStack`; it runs an allow-listed set of `tenant.sh` verbs over SSH as the runner user, in
the **runner tree**, while the operator works in the **operator tree**). Where the two differ, the step says
**Control plane path**. The two trees keep separate registries and watch directories: that split causes
findings F1, F2 and F3 below.

## Who does what

| Role | Who | Does |
|---|---|---|
| **Owner** | The project owner | Signs the contract and the owner decisions (D1-D11), names the selling entity, sets the response times, decides on purge, approves any exception |
| **Operator** | The person with SSH and sudo on the tenant host and a StudioHub staff account (today the owner or the run lead) | Runs every command below. Hands over credentials. Records the evidence |
| **Customer** | The pilot customer's owner account holder | Changes the first password, pins the certificate, configures clients |

Today the owner is also the only on-call person ([`ONCALL.md`](ONCALL.md)). Where a step says "owner" and
"operator" and the same human holds both roles, the step still has two sign-offs in the record: do not skip
the one that is "yours".

## Conventions

- Run every command from `backend/deploy` on the tenant host, unless the step says "operator machine".
- Placeholders: `<tenant>` (tenant id, also the StudioHub org slug), `<org-name>`, `<public-host>` (the DNS
  name or address the customer dials), `<gateway-port>` (block port 0), `<game-udp-port>` (block port 2),
  `<nakama-port>` (block port 8), `<prefix>` (`rpgt-<tenant>`), `<release-image>` (a pinned image reference,
  never `:dev`), `<set-id>` (an off-host backup set id, `YYYYMMDDTHHMMSSZ`). The ports of a tenant are in
  `tenant.sh list --json` (`endpoints`); the full block is in [`TENANTS.md`](TENANTS.md#port-block-scheme).
- **No secret, no IP address, no real host name and no price goes into the repository or into a record
  committed to it.** Records keep ids, UTC times, exit codes, counts, fingerprints (public) and the channel
  used for a handover. Never a value.
- The tenant id must match `^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$` with no `--`, and must not be one of `dev`,
  `staging`, `production`, `local`, `scratch`. StudioHub applies the same rule to the org slug and the tenant
  id, so choose one string for both before step 2.
- Every `tenant.sh` verb that changes state is a dry run until `--apply`. Read the dry run first.

## What is real today, and what is pending

| Item | State on this branch | Effect on the procedure |
|---|---|---|
| Tenant TLS by default (#564, PR #575) | Implemented: per-tenant self-signed pair, pinned by clients | Step 3 relies on it. Certificate rotation is manual, no expiry alert |
| `GAMESERVER_SEALED=require` on a tenant | **Written by `provision` by default** (`--no-sealed` writes `off`, local tests only) | Step 3.4 checks it in the env file |
| Public endpoint of a tenant (backlog 2.6) | `tenant.sh endpoint` writes `GAMESERVER_PUBLIC_ADDR=<public-host>:<game-udp-port>` and plans (or with `--firewall aws-sg` applies) the three ingress rules. **The control plane runner never calls `endpoint`**: a stack it creates keeps the hostless `:<game-udp-port>` and the gateway hands out `server=:<game-udp-port>`, which a client cannot dial (2026-12-25, F2) | Step 3.4 runs it by hand on the control plane path; step 3.6 checks binds and the rules |
| Tenant watch (#567, PR #591) | Implemented: `start --apply` registers the tenant; the platform stack's opt-in `tenant-watch` service probes it. `tenant.sh check` reports a host with registered tenants and no running watch as NOT READY, and `provision`/`start --apply` warn loudly (drilled on the cloud test VM: `drills/2026-12-23-alert-coverage.md`, watch running, `tenant.sh check` READY with 0 registered tenants; the NOT READY path is covered by tests only). **Finding (2026-12-25, F3; fixed in code, host step pending):** a control plane stack is registered in the runner tree `tenant/watch`, but the running `tenant-watch` container mounted only the operator tree `tenant/watch`; `status` printed `Watch: on` and `rpg_tenant_probe_up{tenant=...}` had no series, so that tenant was unwatched. The watch now also mounts the runner tree when `TENANT_PLATFORM_DIR` is set in the operator `.env` | Step 3.8 **requires** starting the profile (recreate it after setting `TENANT_PLATFORM_DIR`) and records `tenant.sh check` plus registration, probe series and rules. The probe series is the pass criterion, never `Watch: on` |
| Tenant restore (backlog 10.6) | Implemented (`restore-tenant.sh`) and drilled: 2026-12-15 at 12.5 MB onto a second host, then 2026-12-23 at 214.7 MB on the launch host itself (`drills/2026-12-24-tenant-restore-realistic.md`, SMOKE=PASS, 9/9 tables equal, RTO 5 min 5 s, RPO 11 min 50 s) | The launch host's free disk cannot restore a much larger tenant on the same host; a full-size restore needs a host with more disk |
| StudioHub org provisioning (backlog 6.9) | Implemented in StudioHub PR #17 (`studio.org.provision`, forced password change), present on `origin/main`. On 2026-12-25 the Hub API image running on the cloud test VM (built 2026-12-23) registered `studio.org.provision` (read only). The 2026-12-15 statement that the VM Hub predates the feature is out of date. No Hub org was created in the dry run (no staff session), so the provision call and the forced password change are still unexercised | Step 2 needs a Hub that contains PR #17. Verify first (step 2.1). The customer-accounts decision (ADR 0002) is still "Proposed, owner review pending" |
| Control plane org and stack (hosting-platform) | `createTenant` (platform tenant record, no owner and no password), `createStack` (runs `provision` then `start`), `stopStack`, `deleteStack` (runs `deprovision`, keeps volumes). Drilled 2026-12-25: stack `running` in 26 s after the budget allowed it. **No tenant delete and no purge route** | Steps 2 to 3 and 7 have a **Control plane path** note. A test org stays after the drill |
| Control plane capacity | `createStack` answers `409 no-host-capacity` from the host's configured budget, not from a shell check. On 2026-12-25 two stacks left in `failed` held the whole budget (F15) | Step 3.2 lists the outcome and the budget gate |
| Exposed ports (#560, PR #582) | Merged: internal ports bind loopback by default. Drilled 2026-12-25: only TCP gateway, TCP Nakama and UDP game were wildcard-bound | Step 3.6 verifies it per tenant and adds the provider firewall review |
| Credential reveal | No `tenant.sh` verb. The control plane has `revealStackCredentials` (no request body); on 2026-12-25 it answered `500 credentials-unavailable` (no value released, the replay also 500, cause undiagnosed). Secrets are age-encrypted at rest, so the env file holds only a comment for each key (F5, F6) | Step 4.3 is a manual, recorded reveal; **Limitation**: the manual `grep` of the env file finds nothing on a current tenant |
| Tenant export and purge | `tenant.sh export` and `tenant.sh purge <id> (--export-manifest <path> \| --waiver <id>) [--apply]` exist (2026-12-25). `purge` as the runner user failed `Permission denied` on the root-only backup root (F12); `export` was not run | Step 7 mentions both. **Limitation**: on a control plane host cleanup was manual, by exact volume name |
| Backups of a control plane stack | The backup unit reads the **operator** tree registry. A stack created by the control plane is in the **runner** tree registry, so `backup-tenants.sh --tenant <id>` on the operator tree answered `Tenant ... is not registered` (F1) | Fixed in code: the unit reads the runner registry when `TENANT_PLATFORM_DIR` is set in `/etc/rpg-mmo/tenant-backup.env` (step 5.2, an operator step). **A control plane tenant counts as backed up only after a real set** with a `success` manifest row |
| Content and status URLs for a tenant | **No procedure.** `/content` and `/status` are on the game server's loopback metrics port; the stock player refuses plain-http content (#550). The TLS content site of [`RUNBOOK-CLOUD-VM.md` §13](RUNBOOK-CLOUD-VM.md#8-tls-content-and-status-site-550) is documented for the manual stack only | Open. Step 4.4 lists it as a blocker for a rendered-client customer; the owner decides how a tenant serves content before the first handover |

## Go / no-go gate (owner, before step 1)

Do not start step 1 for a paying customer until the owner has recorded the state of each blocking K1
condition ([`READINESS-REVIEW.md` §6.1 and §7](../../docs/READINESS-REVIEW.md)). The review does not say
"done" for most of them; this procedure does not close them.

| K1 condition | Needed here for | Record |
|---|---|---|
| 1 Exposed ports | Step 3.6 | Merged (PR #582). Per tenant: the firewall listing of step 3.6 |
| 2 TLS on the tenant path, sealed on every tenant | Steps 3.3, 3.4, 3.7, 4 | Merged (PR #575) for TLS. This procedure sets `require`; the evidence is the step 3.7 log line and the sealed smoke. The readiness review status line is updated by the task lead from the dry run record |
| 3 Tenant backups and a tenant restore drill | Step 5 | Launch host (cloud test VM): `rpg-tenant-backup.timer` enabled with verified drop-ins, first scheduled run 2026-12-23 04:52Z exit 0 (`drills/2026-12-23-tenant-backup-launch-host.md`). Restore drill repeated at 214.7 MB (`drills/2026-12-24-tenant-restore-realistic.md`), below the planned 1.25 GB because of host disk. Every other tenant host still needs step 5. The 2026-12-15 restore ran on a second host, the 214.7 MB one on the same host; whether the offer may say "backed up" is an owner decision (ADR 0001 §5) |
| 4 Key custody (second age recipient and identity copy) | Step 5 | Open at signing. Confirm before the first set matters |
| 5 Alert delivery and how a tenant is watched | Steps 1.4, 3.8 | Test stack drilled; tenant watch v0 merged (PR #591). Host-down probe (`host-down-probe.yml`) drilled from outside the VM on 2026-12-22 (`drills/2026-12-23-alert-coverage.md`: one `[host-down]` and one `[host-recovered]` message delivered); the first GitHub-run drill and scheduled run are pending until the workflow is on `develop`. `ONCALL_WEBHOOK_URL` and the node-exporter tenant-watch mount are still open (same record). Step 3.8 verifies the platform probe and tenant-labelled alerts; the 2026-12-25 onboarding drill checked the probe series on the VM and found none for a control plane tenant (step 3.8, F3), and did not check the host-probe secrets or run the `[DRILL]` webhook |
| 6 Tenant deploy path (#561, #562) | Step 3.7 | Fixed in code and drilled on a throwaway tenant (`drills/2026-12-15-tenant-deploy.md`) |
| 7 No player-count promise | Step 6 | Enforced by the contract checklist |
| 8 Selling entity and pilot legal documents | Steps 2, 6 | The terms and DPA **versions** are entered in StudioHub at step 2, so the documents exist first |

## Step 1. Pre-checks

**Who:** operator. The owner reads the result and says go or no-go.

### 1.1 Host capacity

No tenants-per-host number is set (the owner's decision D3). One density bracket exists for Starter stacks on a dedicated `c7i-flex.large` (2 vCPU / 3 812 MiB): 6 loaded last pass / 7 first fail on tick, 9 idle last pass / 10 first fail on the Docker address pool, runs `dens-20261217-*`, `docs/TIER-SIZING.md` 3.3; it is not a capacity, and the limits are provisional ([`TENANTS.md`](TENANTS.md#resource-limits),
[`TENANT-ISOLATION.md`](TENANT-ISOLATION.md#known-gaps)). The scripts do not check the sum of limits against
the host. You do:

```bash
nproc; free -m; df -h / /var/lib/docker /var/backups   # CPU, memory, disk the tenant will share
sudo ./tenant/tenant.sh list                             # tenants already on this host (see the note below)
docker stats --no-stream                                 # current use, all stacks on the host
```

Run `list` with `sudo`. Where the tenant state directory is root-only (mode 0700, as on the cloud test VM
operator tree), `list` run as a plain user prints only the header and exits 0, which looks like "no tenants"
(F10; limitation: the verb does not fail when it cannot read the registry). A host can have two registries, the
operator tree and the control plane runner tree: read both.

Add up the memory limits (`*_MEM_LIMIT` in the dry run `Limits:` line of step 3.2, and the limits of every
registered tenant and of the manual stack) and confirm the sum, plus the manual stack and StudioHub, stays
**below** host RAM. Memory overcommit is an open isolation gap; the kernel OOM killer picks a victim from any
tenant. Confirm free disk for the tenant volumes, the local dump root (`/var/backups/rpg-mmo-tenants` by
default) and the Docker image layers.

**The cloud test VM does not meet this rule.** On 2026-12-25 (2 vCPU, 7776 MiB RAM) the limits of the containers
already running summed to 13376 MiB before the test tenant, and the test tenant added 2688 MiB (F13). Current use
was low, and the run lead approved the drill on that overcommit. Row 1.1 of the drill record is FAIL for
that reason. For a customer host the rule stands: record the sum, and if it exceeds RAM the owner accepts the
overcommit in writing or the answer is another host. The test VM is not a model for a customer host.

**Control plane path:** the shell check is not what refuses a stack. `createStack` answers `409 no-host-capacity`
when the stack's reservation does not fit the host's configured budget (see step 3.2). Read the budget and its
configured usage before you create the org.

The tenants-per-host number is the owner's (decision D3) and applies to the second tenant on a host, not
the first.

**Evidence:** the command output summarised as numbers (CPU count, RAM, free disk, sum of memory limits,
tenant count), UTC time.
**Rollback:** none. If the numbers do not fit, stop: the answer is another host, not a smaller limit.

### 1.2 Deploy hold

Tenant verbs do not go through CD, but a CD run recreates containers on the same host and a measurement run
is ruined by anything else on the box. Check the hold at the active path
([`RUNBOOK-CLOUD-VM.md` §12, Measurement deploy hold](RUNBOOK-CLOUD-VM.md#measurement-deploy-hold)):

```bash
hold_file=$(gh variable list --repo Cuvara/rpg-mmo-server --json name,value \
  --jq '.[] | select(.name == "DEPLOY_HOLD_FILE") | .value') || exit 1
runner_home=$(getent passwd gha-runner | cut -d: -f6)
hold_file=${hold_file:-$runner_home/deploy-hold}
sudo -u gha-runner cat "$hold_file" 2>/dev/null || echo "no hold at $hold_file"
sudo -u gha-runner cat "$runner_home/deploy-hold" 2>/dev/null || echo "no legacy hold"
date -u +%Y-%m-%dT%H:%M:%SZ
```

A hold owned by someone else (a load, soak or churn run) means stop and wait: do not clear it. If the host
is free, take your own hold for the onboarding window with the set command of the same section
(`owner=`, `task=`, `expires=` no later than the planned window plus a margin) and clear it in step 3.9.

**Evidence:** hold state before, your hold (owner, task, expiry) if set, UTC time.
**Rollback:** clear your own hold with the clear command of that section; never a hold you did not set.

### 1.3 Backups green

```bash
systemctl list-timers rpg-tenant-backup.timer rpg-offsite-backup.timer --no-pager
sudo ls -1t /var/backups/rpg-mmo-tenants/runs/ | head -3     # newest tenant run manifests
```

The newest run manifest, if tenants exist, must show `result=success` on every row (columns `tenant, step,
result, offsite_set_id, local_dumps, log_file`, see
[`DISASTER-RECOVERY.md`](DISASTER-RECOVERY.md#per-tenant-backups)). The host-level offsite timer must be
active. On a host that has never run a tenant the tenant timer may not be installed yet: that is step 5.1.

**Evidence:** timer state, newest manifest name and its result column.
**Rollback:** none. A failed manifest on an existing tenant is fixed before a new tenant is added.

### 1.4 Alerts quiet

Alertmanager runs only on the manual stack and has no authentication; it is on loopback
([`ONCALL.md`](ONCALL.md#limits)):

```bash
curl -fsS 'http://127.0.0.1:9093/api/v2/alerts?active=true&silenced=false&inhibited=false'
```

Expect `[]`. Anything firing is read and explained or fixed first. `GatewayRedisUnreachable` is a known false
positive on compose (#578): note it, do not silence it blindly. On 2026-12-25 the cloud test VM returned one
different alert, `HostRootFilesystemUsageHigh` (root disk over 80%, before and after the drill): an alert that is
firing is read and explained before the step passes, so row 1.4 of that record is FAIL. If the monitoring
profile is down, nothing pages: start it before onboarding.

Alertmanager dies with its host, so a host that is down pages nobody through it. The external
`host-down-probe.yml` workflow covers the host that runs the control plane
([`MONITORING.md`, Host-down probe](MONITORING.md#host-down-probe)). Check that the repository secrets
`HOST_PROBE_TARGET` and `HOST_PROBE_WEBHOOK_URL` exist (`gh secret list --repo Cuvara/rpg-mmo-server` shows
names, never values) and that the latest `Host-down probe` run is recent and green. Then run the drill, which
posts one `[DRILL]` message through the real webhook without taking the host down. Dispatching it is a human
gate (`workflow-dispatch`): the owner or operator runs
`gh workflow run host-down-probe.yml --repo Cuvara/rpg-mmo-server -f drill=true` and reads the channel.
Setup: [`ONCALL.md`](ONCALL.md#host-down-probe-setup). Until that drill is recorded, the host-down page is
**not proven**: do not tell the customer that an outage of the host is paged. An additional tenant host is
covered by the control plane SSH prober instead ([`MONITORING.md`](MONITORING.md#host-down-coverage-split)).

**Evidence:** the alert names returned (or `[]`), UTC time; the names of the two host-probe secrets; the
`[DRILL]` message time in the channel and the drill run URL.
**Rollback:** none.

## Step 2. Create the org and the owner account in StudioHub

**Who:** operator, with the owner's approval of the contract versions. The **customer** performs the first
login.

The Hub is an operator tool for the pilot ([`READINESS-REVIEW.md` §5](../../docs/READINESS-REVIEW.md)). There
is no self sign-up. `studio.org.provision` is staff-only and creates, in one transaction, the org, its owner
user with a generated temporary password, the single org-to-tenant link, and the terms and DPA versions you
enter. The owner must then change that password before anything else works. Sources: StudioHub
`docs/architecture.md` (customer accounts), `docs/decisions/0002-customer-accounts.md`,
`docs/operations/studiohub-aws-vm.md`.

**Two different "orgs" exist (F14).** The Hub org above (`studio.org.provision`) is the customer's org with an
owner account and a temporary password. The control plane `createTenant` creates a **platform tenant record**
that owns stacks: it has no owner user and no password. A customer needs the Hub org for the owner account and
the platform tenant (or, on the shell path, the tenant id) for the stack; the two are linked by using one string
for the slug and the tenant id. **Neither path has an org delete** (see the Rollback below).

**Control plane path (2026-12-25, PASS).** `createTenant` (`POST /v0/tenants`, operator scope, with an
`Idempotency-Key` header) answered 201 for a new id; the same key and body replayed the same 201 body; a new key
with the same id answered 409 `tenant-exists`; the same key with a different body answered 422
`idempotency-key-reused`. This step does not create a Hub org: 2.2 and 2.3 are separate and were not exercised.
Operator tokens are short-lived, kept in a 0700 tmpfs directory and revoked at the end (confirm each with a 401
probe). Creating the first token needs an existing tenant; the CLI issued one on a bootstrap tenant and created a
service principal that no API removes.

### 2.1 Check the Hub has the feature

```bash
# operator machine, from a StudioHub checkout that contains PR #17
git log --oneline --grep 'org provisioning' -3
```

and on the Hub host confirm the running image was built from a commit that contains it
(`studiohub-aws-vm.md` records the build commit of the VM's images). If it was not, update the Hub first
(`studiohub-aws-vm.md`, "Update images"). **Verified 2026-12-25 (read only, F9):** the Hub API image on the
cloud test VM registers `studio.org.provision` (`modules/studio/src/orgs.ts`). The earlier statement that the
VM's Hub predates the feature is out of date. The call itself and the forced password change were not run (no
staff session), so 2.2 and 2.3 stay unproven.

### 2.2 Provision the org

In the Hub console open **Organizations** (`/studio/orgs`, permission `manage_users`) and use the create
dialog. The same capability is available as `studio orgs provision` (the CLI builds its flags from the
server's capability list at run time: read them with `studio orgs provision --help`, do not guess them).
The inputs are:

| Field | Value |
|---|---|
| slug | `<tenant>` |
| name | `<org-name>` |
| tenant id | `<tenant>` (the same string: a different tenant id breaks the link you rely on at step 3) |
| owner username, display name, email | The customer owner account holder's details |
| terms version, DPA version | The version labels of the signed pilot terms and DPA (step 6 item 1) |

A second org with the same slug, tenant id, owner username or owner email answers `conflict` and writes
nothing.

### 2.3 Hand over the first password

The response carries `temporaryPassword` **once**: the console shows it once in a dialog, and the server
keeps only an argon2id hash. It is never logged, audited or returned again.

1. Read it from the dialog; do not copy it into a ticket, chat log, shell history, the repository or this
   document's record.
2. Send it to the customer by a channel **different from the one that carries the username and the Hub
   address**, preferably voice, or a one-time-view link from a password manager. Do not email both together.
3. Tell the customer that the first sign-in forces a password change and shows nothing else until it is done.
4. Close the dialog. If you lose the password before handing it over, an operator resets it
   (`studio.user.password.reset`, staff) and hands over the new one; the old one is gone.

MFA is not enforced for the customer owner (`mfa_required` is created `0`) and the staff account MFA was
not enrolled at the last record: both are open items for the owner, not for this step.

**Evidence:** org id, slug, tenant id, owner username (not the password), terms and DPA version labels, UTC
time, the audit event `org_provisioned`, the handover channel (type only, for example "voice call"), and the
customer's confirmation that the password change succeeded.
**Rollback:** the Hub has no org delete capability and no tenant-link removal among the org capabilities read
for this document (create, list, get, member list/add/remove, tenant link set/get, provision). To undo before
handover: disable the owner user (`studio.user.disable`) so nobody can sign in, keep the org row as the
record, and use a **new** slug and tenant id for a retry (the old ones stay taken). A test org used for a
dry run therefore cannot be fully removed through the Hub: record it as disabled, not deleted.

**A test org remains.** The control plane has no tenant delete and no purge route either (re-confirmed
2026-12-25: `/tenants/{tenant_id}` has `get` only; the only `delete` operations are for API tokens, repository
connections, stacks and analytics sinks). `deleteStack` removes the stack, not the platform tenant. After a dry
run the platform tenant `p6dry1225` stayed, with no stack, as `s13-demo2` did, and so did the disposable service
principal and its grants. Never edit the control plane database to remove them. List every test org in the drill
record as "remains".

## Step 3. Provision the tenant, deploy, smoke, watch

**Who:** operator.

### 3.1 Prerequisites on the host

```bash
test -s modules/nakama.so && echo plugin-present || echo plugin-MISSING   # built once per checkout
sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe >/dev/null && echo chown-sudo-ok   # provision's own probe; needs sudo -n chown 65532 for the key (skip as root)
command -v openssl                                                        # one name per call: under dash `command -v a b` reports only the first
command -v curl                                                           # deploy needs curl; go unless TENANT_SMOKETEST_BIN is set
```

The sudo line is the exact probe `tenant/provision-tenant.sh` runs: it asks the sudo policy whether that one
`chown` is allowed, without running it. If it fails, `provision --apply` refuses with `Cannot set tenant runtime
secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published`. A policy where
`sudo -n true` passes but this chown is not allowed still fails, so do not use `sudo -n true` as the check.

On the control plane path run these checks as the runner user in the runner tree (2026-12-25: plugin present, the
chown probe exited 0).

`start --apply` refuses without `modules/nakama.so` (#562). Build it once with
`./tenant/tenant.sh start <tenant> --build-plugin --apply` at step 3.5, or the printed Docker command
([`TENANTS.md`, Nakama plugin](TENANTS.md#nakama-plugin)).

### 3.2 Dry run, then provision

The certificate carries only `localhost`, `nakama`, `gateway` and `127.0.0.1` plus what you pass with
`--tls-host`. **The SANs cannot be changed afterwards.** Pass the exact name or address the customer will dial:

```bash
./tenant/tenant.sh provision <tenant> --tls-host <public-host>          # dry run: read ports, limits, TLS line
./tenant/tenant.sh provision <tenant> --tls-host <public-host> --apply  # writes env file, certificate, registry row
```

Read the dry run: slot and 18 ports, `TLS: on (per-tenant self-signed ...)`, `Secrets: generated`, the sorted
`Limits:` line. The isolation preflight at the end of the dry run prints `::warning::environment 'tenant-<tenant>' has no row
in .../environments.tsv — only the live checks apply to it`. That is expected for a tenant (it is not a CD
environment); read the port lines under it and stop only on a port that is not `free`.
`--apply` prints the certificate path and its **SHA-256 fingerprint**; record the fingerprint
(public). It starts nothing. Do not use `--no-tls`: it is for local tests, and a plaintext tenant is not
launchable (K1 condition 2).

**Control plane path.** `createStack` (`POST /tenants/{t}/stacks`, admin scope) runs `provision --apply` and then
`start --apply` in the runner tree and passes `--tls-host` from `TENANT_TLS_HOSTS`. Differences from the shell
path, as drilled on 2026-12-25:

- **No dry run and no output.** The operation (`GET /operations/{id}`, kind `provision`) has no output field, so
  the dry run lines, the `environments.tsv` warning and the `Limits:` line are not visible (F7). Limitation: read
  the limits afterwards from `docker inspect` of the containers or `tenant.sh status <tenant> --json`, and copy
  those into the contract item 2 record. Read the fingerprint with `status`.
- **Capacity is a budget gate (F15).** `409 no-host-capacity` means the stack's reservation does not fit the
  host's configured budget. The budget counts stacks stuck in `failed`: on 2026-12-25 the two failed stacks held
  the whole budget (configured usage equalled exactly their two reservations, while 8 `deprovisioning` rows
  existed, so those were evidently not counted), and the first attempt was refused with zero headroom. Do not
  retry in a loop. Raising the budget is an owner or run lead decision, recorded with its start and end time, and
  **restored in the same window**; read the value back after restoring. A budget figure is a configured limit,
  not a measured capacity.
- Outcome of the 2026-12-25 run: 202, operation `succeeded` after 26 s, stack `running`, health `ok`. The slot
  skipped live ports.

**Evidence:** tenant id, slot and port block, `TLS: on`, certificate fingerprint, the `Limits:` line (or, on the
control plane path, the limits read from `docker inspect`), exit 0 (or the operation id and `succeeded`).
**Rollback:** before anything is started: `./tenant/tenant.sh deprovision <tenant> --apply` (no containers
exist, so it passes the container check). It retires the env file and certificate to `state/retired/` and
removes the registry row; nothing is deleted. A re-provision of the same id needs `--reuse-secrets`, which
keeps the same certificate, so the pin does not change. On the control plane path the rollback is `stopStack`
and `deleteStack` (step 7.2).

### 3.3 Know what you got

```bash
./tenant/tenant.sh list --json     # endpoints: gateway_tcp, game_udp, nakama_http (host ports)
./tenant/tenant.sh status <tenant> # TLS: on, fingerprint, services (empty until started)
```

On the control plane path read the same data with `getStack` and run these two verbs in the **runner tree** (the
operator tree does not hold the tenant). `getStack` health `ok` comes from the runner `status` only (see 3.5).

### 3.4 Check sealed transport and set the public endpoint

`provision` writes `GAMESERVER_SEALED=require` by default (`--no-sealed` is for local tests only; never use it
for a customer) and a hostless `GAMESERVER_PUBLIC_ADDR=:<game-udp-port>`. The `endpoint` verb writes the
reachable address and plans the cloud firewall change for exactly the gateway TCP, game UDP and Nakama HTTP(S)
ports of the block ([`TENANTS.md`, "Public endpoint and firewall"](TENANTS.md)). The env file is mode 600 and
holds every secret of the tenant: do not print it, do not copy it.

```bash
env_file=tenant/state/env/<tenant>.env
./tenant/tenant.sh endpoint <tenant> --host <public-host>                 # dry run: prints the env lines and the firewall plan
./tenant/tenant.sh endpoint <tenant> --host <public-host> --apply         # writes TENANT_PUBLIC_HOST and GAMESERVER_PUBLIC_ADDR
# No --firewall here: step 3.6 opens the ports once, with the customer's source range.
ls -l "$env_file"                                        # still -rw-------
grep -E '^(GAMESERVER_SEALED|GAMESERVER_PUBLIC_ADDR|TLS_DIR)=' "$env_file"   # no secret keys in this grep
```

Why each:

- `GAMESERVER_SEALED=require`: compose defaults it to `off`, so `provision` writes it into every new tenant env
  file ([`READINESS-REVIEW.md` §3.2](../../docs/READINESS-REVIEW.md)). Sealed sessions need the TLS gateway hop
  beside them (ADR-22 decision 8, ADR-25 §3), which step 3.2 provides. The `grep` must show `require`.
- `GAMESERVER_PUBLIC_ADDR`: the gateway returns it verbatim as `ServerAddr` and a client cannot dial a hostless
  `:<port>` (comment in `docker-compose.yml`, `.env.example`). `tenant.sh endpoint` sets it to
  `<public-host>:<game-udp-port>` (backlog 2.6).

**Control plane path (F2). Limitation: the runner never calls `endpoint`.** On 2026-12-25 the stack had
`GAMESERVER_SEALED=require` and mode 600 (PASS), but `GAMESERVER_PUBLIC_ADDR=:<game-udp-port>` stayed hostless,
`status` showed an empty `Public host:`, and the smoketest join log read `server=:<game-udp-port> (kcp)`. The API
`endpoints` show a host; the env file and the gateway do not. Until the runner passes the host to `endpoint`,
run the two `endpoint` commands above by hand against the runner tree (as the runner user, with the runner's
`tenant.sh`; **not drilled**, the dry run did not run it), then `start <tenant> --apply` again so the gateway
reads the new value, and check the join log line. A customer must not receive the stack before this is done.

**Evidence:** the `grep` line (not the whole file), mode 600 confirmed, the printed firewall plan or the
`--firewall aws-sg` output.
**Rollback:** `./tenant/tenant.sh endpoint <tenant> --close --apply` (add `--firewall aws-sg` if the rules were
opened), then `start --apply` again. Do not go back to unsealed for a customer.

### 3.5 Start

```bash
./tenant/tenant.sh start <tenant> --build-plugin --apply   # first start on a checkout without modules/nakama.so
# or, when the plugin exists:
./tenant/tenant.sh start <tenant> --apply
./tenant/tenant.sh status <tenant> --json
```

`start --apply` runs the isolation preflight with the registered ports and refuses on a failure. Expect
`APPLIED: started rpg-t-<tenant>`. The one-shot `postgres-game-roles` service exits after its job, so a healthy
stack can report `partial`: read the `services` list.

**Control plane path:** `createStack` already ran `start`. `getStack` reported `running` with health `ok`, which
comes from the runner `status` only. `getStackHealth` answered `healthy` with the gateway, `nakama_http` and
`game_udp` probes all `unknown` (F8): do not read `healthy` there as a probe result. Read the services list in
`status` instead.

**Evidence:** `APPLIED` line, `status --json` services and health, UTC time.
**Rollback:** `./tenant/tenant.sh stop <tenant> --apply` (keeps volumes, never `--volumes`).

### 3.6 Public endpoint and firewall (K1 condition 1)

A tenant publishes 11 ports; the three clients need are `<gateway-port>` (TCP), `<nakama-port>` (TCP) and
`<game-udp-port>` (**UDP**, KCP only, ADR-32: a TCP rule leaves every join timing out). Everything else stays
closed, including the 9101-style metrics port of the tenant (`GAMESERVER_METRICS_PORT`) and Postgres, Redis,
Nakama console, gRPC and metrics. After #560 the internal ones bind `127.0.0.1`; the provider firewall is the
second layer and `ufw` does not protect published Docker ports
([`RUNBOOK-CLOUD-VM.md` §5](RUNBOOK-CLOUD-VM.md#5-ports-and-firewall)).

1. **Verify binds on the host:** `ss -ltnup | grep -E ':(<block-first>|...)'` using the 18 ports of the block
   from `tenant.sh list --json`. Only the three public ports may show a wildcard bind; the rest must show
   `127.0.0.1`.
2. **Provider firewall:** the step 3.4 `endpoint` run printed the plan for exactly those three ports, one
   single-port rule each. Choose the source range first: the customer's range when known, else the narrowest
   range the owner accepts. On AWS, open the rules once with that range:
   `TENANT_FIREWALL_SG_ID=<security-group-id> TENANT_FIREWALL_CIDR=<source-range> ./tenant/tenant.sh endpoint <tenant> --host <public-host> --apply --firewall aws-sg`.
   The tenant env file records the applied range and group. To change either later, close the recorded rules
   first (`./tenant/tenant.sh endpoint <tenant> --close --apply --firewall aws-sg`), then open them again with
   the new value: AWS rules are additive, and `endpoint` refuses a different range or group while a record
   exists. On other providers add the printed rules by hand. SSH stays the operator's `/32` only.
   List the resulting inbound rules (ids and ports, no addresses of operators) and attach the listing to the
   record. This listing, or the `stack.sh preflight`-style output, is the evidence K1 condition 1 asks for.
3. **From outside the host** (operator machine, with a copy of the public `tls.crt`):

```bash
curl -fsS --cacert tls.crt https://<public-host>:<nakama-port>/healthcheck
openssl s_client -connect <public-host>:<gateway-port> -CAfile tls.crt -verify_return_error </dev/null
```

   Both must verify against the pinned certificate. The UDP port cannot be probed this way: the sealed join
   in the customer's first client run (step 4.5) or a remote smoketest is its proof (the 2.6 drill
   [`drills/2026-12-15-tenant-endpoint.md`](drills/2026-12-15-tenant-endpoint.md) shows both).

Drilled 2026-12-25 (binds only): wildcard binds on exactly the gateway TCP, Nakama TCP and game UDP ports;
loopback for the other bound ports. The provider rules and both outside-in probes were NOT_RUN (the window allowed
only the operator's SSH rule), so item 2 and 3 remain unproven.

**Evidence:** the bind check (port, bind address, no process arguments), the provider rule ids and ports, both
outside-in results, UTC time.
**Rollback:** delete the three provider rules (the tenant is then unreachable from outside, nothing else
changes). Stop the tenant (`stop --apply`) if it must not be reachable at all.

### 3.7 Deploy a pinned image and smoke

Do not leave the tenant on the compose default `rpg-mmo/gameserver-dotnet:dev`. Deploy the release image the
owner approved; `deploy` also runs the health check and the smoketest, with the tenant's own secrets and both
TLS pins, and, for a sealed tenant, `SMOKE_SEALED=1` and `SMOKE_ENCODING=proto` derived from the env file:

```bash
./tenant/tenant.sh deploy <tenant> --image <release-image>            # dry run: plan, nothing executed
./tenant/tenant.sh deploy <tenant> --image <release-image> --apply    # image, health, smoketest, history
./tenant/tenant.sh history <tenant>
```

`deploy` stops the game server before swapping, so connected players drop: do it before the customer has
players. If the target image id already equals the running one it prints `NO CHANGE` and runs **no**
smoketest: then run the smoketest by hand with the `deploy` dry run's command, or deploy a different pinned
image. Verify the two protections on the live containers:

```bash
docker logs <prefix>-gateway 2>&1 | grep '"msg":"gateway listening"'        # expect "tls":true,"encrypted":true
docker logs <prefix>-gameserver 2>&1 | grep 'Sealed session: REQUIRED'      # chacha20-poly1305 over authenticated X25519
docker logs <prefix>-nakama 2>&1 | grep 'nakama: TLS ON'                   # printed by the tenant entrypoint (F4, fixed)
docker logs <prefix>-nakama 2>&1 | grep 'SSL mode enabled'                  # Nakama's own line; it stays
docker logs <prefix>-gameserver 2>&1 | grep 'NakamaTLS:'                    # names the pinned certificate
```

The tenant entrypoint prints `nakama: TLS ON for :7350 (...)` again, the same line as the compose stack, and
Nakama's own `SSL mode enabled` line stays. Expect both. A tenant container started before this fix prints only
`SSL mode enabled` until its next start (the entrypoint is read at container start): `stop` and `start` the tenant
as a human-gated operator step, then grep again. On such a container `SSL mode enabled` alone is still proof that
TLS is on; the missing `nakama: TLS ON` line is not a failure of step 3.7b by itself.

Optional negative test (must fail): run the smoketest directly against this tenant, with its credentials
and certificate, from `backend/deploy`. Keep shell tracing off; the subshell reads literal env values
through `tenant_env_get` without sourcing the env file.

**Limitation (F5): the script below does not work on a current tenant.** Tenant secrets are age-encrypted at
rest in `state/secrets/<tenant>.env.age`. The env file holds only a comment per key, so `tenant_env_get` of
`JWT_SECRET`, `NAKAMA_SERVER_KEY` and `TRANSPORT_KEY` fails and the script exits 1 with no message: that exit is
**not** a sealed refusal. On 2026-12-25 the negative test was NOT_RUN for this reason, and was not worked around.
The shell snippets in `TENANTS.md` that load secrets from the encrypted store (`tenant_secrets_load` /
`tenant_secret_get`, which need the tenant-secrets identity of step 5.1) are the starting point for a rewrite;
that rewrite is not drilled. Until then, the sealed proof of this step is the `Sealed session: REQUIRED` log line
plus the `sealed=true` and `server_identity_verified=true` of the deploy smoketest.

```bash
(
  set +x
  source ./tenant/lib.sh
  env_file=tenant/state/env/<tenant>.env
  JWT_SECRET=$(tenant_env_get "$env_file" JWT_SECRET)
  NAKAMA_SERVER_KEY=$(tenant_env_get "$env_file" NAKAMA_SERVER_KEY)
  TRANSPORT_KEY=$(tenant_env_get "$env_file" TRANSPORT_KEY)
  map_id=$(tenant_env_get "$env_file" GAMESERVER_MAP_ID || printf map_01)
  cert_file=$(realpath tenant/state/tls/<tenant>/tls.crt)
  export JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY
  export SMOKE_SEALED=0 SMOKE_ENCODING=json
  cd ../smoketest
  go run ./cmd/smoketest -nakama-url https://localhost:<nakama-port> \
    -gateway-addr localhost:<gateway-port> -map-id "$map_id" \
    -nakama-tls-cert "$cert_file" -gateway-tls-cert "$cert_file" -skip-db
)
echo "exit=$?"    # expect non-zero
docker logs --since 2m <prefix>-gameserver 2>&1 | grep encoding_cannot_seal
```

Require both a non-zero exit and `encoding_cannot_seal` in this tenant's game server log: a connection or
authentication failure does not prove refusal. A zero exit means the tenant is not sealed. This direct
smoketest does not invoke `deploy --apply`, so the expected refusal cannot trigger a deployment rollback.

`deploy` swaps the game server only: the gateway container keeps its current image (on 2026-12-25 it stayed on
the compose default `rpg-mmo/gateway:dev`). Image pinning of the other services is not covered by this verb.

**Control plane path:** `createStack` pins the default image; `deploy` is on the runner allow-list, but the
2026-12-25 deploy was run by the operator as the runner user. It passed: dry run read first, then `--apply`,
`APPLIED`, history `live`, `SMOKE=PASS`, 7 passed, 0 failed, 3 skipped (the `gamestate_*` steps, because
`GAME_DB_URL` was unset), sealed join `sealed=true` and `server_identity_verified=true`.

**Evidence:** `APPLIED: gameserver-dotnet live on <release-image>`, the history line (`live`), the four log
lines, the smoketest summary (the 2026-12-15 and 2026-12-25 runs both read `7 passed, 0 failed, 3 skipped`; read
the skipped steps, do not assume them), UTC times.
**Rollback:** automatic on a failed health or smoke (`rolled-back` in history, exit 1). Manual:
`./tenant/tenant.sh deploy <tenant> --image <previous-image> --apply`. On `failed-rollback` read
[`TENANTS.md`, Automatic rollback](TENANTS.md#automatic-rollback).

### 3.8 Tenant watch (required)

**Starting the tenant watch is a required step, not an option.** A host with a registered tenant and no
running `tenant-watch` profile pages nobody when that tenant dies, because `TenantWatchStale` cannot fire for a
probe that never started. Do not report the tenant ready, and do not go on to step 4, until the evidence line
below is recorded.

The platform stack watches tenants with a host-network probe; tenants run no Prometheus of their own.
The decision and limits are in [`TENANTS.md`, how a tenant is watched](TENANTS.md#decision-how-a-tenant-is-watched)
and [`MONITORING.md`, Tenant watch](MONITORING.md#tenant-watch).

`./tenant/tenant.sh start <tenant> --apply` in step 3.5 writes `tenant/watch/<tenant>.targets` after compose
starts successfully. Check for `WARNING: tenant watch registration failed:`: registration failure does
not undo the start. Fix the directory or permissions and re-run `start <tenant> --apply` if it occurs.
`TENANT_WATCH_DIR` must be the **same directory** for `tenant.sh` and the platform compose service; both
default to `<deploy>/tenant/watch`. If overriding it, export the same absolute path for both commands.

**Two trees, one watch (F3, fixed).** A host can hold two checkouts that register tenants: the **operator** tree
(this `backend/deploy`) and the **runner** tree `<runner-tree>/backend/deploy` that the control plane provisions
into (`/srv/hosting-tenants` by default). Each writes its own `tenant/watch/<tenant>.targets`. The platform
`tenant-watch` and `tenant-scrape` services mount the operator tree's `tenant/watch` at `/watch` and the
runner tree's `tenant/watch` at `/watch-platform`; the probe reads both. One host variable names the runner tree:
`TENANT_PLATFORM_DIR`, the absolute path of its `backend/deploy` directory. Unset, the second mount is this
checkout's own `tenant/watch` again and nothing changes for operator-provisioned tenants. If a tenant id is in
both trees, the operator tree's file wins and the probe logs `duplicate tenant id` once per run.

**Operator step (human-gated, not run by a session).** On a host with a runner tree, set `TENANT_PLATFORM_DIR` in
the operator deploy `.env` (never commit that file), then recreate the watch profile so the new mount is applied:

```bash
# in the operator deploy .env:  TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy
docker compose --profile monitoring --profile tenant-watch up -d     # recreates tenant-watch and tenant-scrape
```

On the platform stack on this tenant host, enable both profiles, then check the tenant registration:

```bash
docker compose --profile monitoring --profile tenant-watch up -d
./tenant/tenant.sh check                            # require: Host: READY (tenant watch running, N registered tenant(s)), exit 0
docker ps --filter name=tenant-watch                # require the tenant-watch container Up
./tenant/tenant.sh status <tenant>                  # require Watch: on
```

`tenant.sh check` reads `TENANT_PLATFORM_DIR` from the environment, else from the deploy `.env`, and counts the
tenants of both registries. With platform tenants it also inspects the running watch container: it must mount
`<runner-tree>/backend/deploy/tenant/watch` at `/watch-platform`. A watch started before `TENANT_PLATFORM_DIR`
was set does not, and `check` then exits 1 with `Host: NOT READY: tenant watch is running but does not mount ... at
/watch-platform ...`; recreate the profile with the command above. A platform registry that exists but cannot be
read is also NOT READY, never zero tenants. `check --json` adds `platform_tenants`.

`tenant.sh check` exits 1 and prints `Host: NOT READY: tenant watch is not running ...` on stderr when the
host has registered tenants and the watch is not running. `provision --apply` and `start --apply` print the
same finding as a loud `WARNING` block (their exit status is unchanged). Treat either as a failed step: start
the profile with the command above and run `check` again. Every additional tenant host does this too, with its
own Alertmanager ([`TENANTS.md`, Additional tenant hosts](TENANTS.md#additional-tenant-hosts)).

**Control plane path (F3, fixed in code; the host needs the operator step above).** A stack created by the control
plane writes its targets file into the runner tree `tenant/watch`. On 2026-12-25 the `tenant-watch` container
mounted only the operator tree, so `Watch: on` was printed while `rpg_tenant_probe_up{tenant="<tenant>"}` had 0
series (10:23Z) and the tenant was unwatched. Row 3.8 of that drill record is FAIL and stays as recorded. With
`TENANT_PLATFORM_DIR` set and the profile recreated, the probe reads both trees. The runner tree may still be an
older checkout without `tenant.sh check`: run `check` from the operator tree, which reads the runner registry. The
pass criterion does not change: `Watch: on` proves only that the targets file exists. Step 3.8 passes for a
control plane tenant when `check` is READY and the `rpg_tenant_probe_up` series below exist and are 1. Until the
operator step is done on the host, do not report the control plane tenant ready.

In the platform Prometheus graph, query `rpg_tenant_probe_up{tenant="<tenant>"}`: require two series,
`service="gameserver"` and `service="gateway"`, both 1. `Watch: on` proves the targets file exists, not that
the probe is running. Verify the loaded rules `TenantGameServerDown` and `TenantGatewayDown` (critical,
`for: 1m`) and `TenantWatchStale` (warning, `for: 1m` when the last run is over 120 s old). The two down
rules carry the tenant label; Alertmanager groups by tenant and routes critical and warning to Discord.
Confirm the delivery route as in step 1.4 before relying on it.

Gateway liveness checks its metrics listener, not the client TCP listener; the deploy smoke proves joins.
A stopped monitoring profile watches nothing. `TenantWatchStale` covers a probe that stopped, not one
that never ran, so absent series are a failed check. Keep the operator review cadence agreed in step 6.

**Evidence:** the `tenant.sh check` output line `Host: READY (tenant watch running, N registered
tenant(s))` and the `docker ps` line showing the `tenant-watch` container, no registration warning,
`Watch: on`, both probe series at 1, the three loaded rules and delivery-route check, UTC time, and the
written operator review cadence in the contract.
**Rollback:** `./tenant/tenant.sh stop <tenant> --apply` removes its targets file before stopping the tenant;
`deprovision <tenant> --apply` also removes it. Do not stop the shared platform watch for a single tenant.

### 3.9 Release the hold

Clear your own hold from step 1.2 and confirm the file is gone (`sudo -u gha-runner test ! -e "$hold_file"`).
If develop moved while you held, dispatch CD as that section says.

## Step 4. Hand the customer the connection data

**Who:** operator hands over; **customer** receives and configures.

Contract signing (step 6) comes before this step.

### 4.1 What the customer gets

| Item | Value | Public? |
|---|---|---|
| Gateway | `<public-host>:<gateway-port>` (TCP, TLS) | Yes |
| Nakama | `https://<public-host>:<nakama-port>` | Yes |
| Game server | advertised by the gateway as `<public-host>:<game-udp-port>` (UDP, sealed) | Yes |
| Certificate pin | the file `tenant/state/tls/<tenant>/tls.crt` and its SHA-256 fingerprint | Yes (public certificate) |
| Nakama server key | `NAKAMA_SERVER_KEY` | A client credential: tenant-scoped, handled as a secret |
| Transport key | `TRANSPORT_KEY` (64 hex characters) | Secret |
| Hub address and username | Step 2 | Username and address by one channel, the password by another |

**Never hand out `tls.key`**, the env file, or any other secret from it.

On a control plane stack the game server row holds only after the `endpoint` run of step 3.4: the 2026-12-25
stack advertised a hostless `:<game-udp-port>` until then (F2). The key rows depend on step 4.3, which has no
working procedure today.

### 4.2 The pin

Send `tls.crt` and the fingerprint through two different channels (file by email or the Hub, fingerprint by
voice or the signed pilot document), so a swapped file is detected:

```bash
cat tenant/state/tls/<tenant>/tls.crt          # public file
./tenant/tenant.sh status <tenant>             # prints "Certificate SHA-256 fingerprint: ..."
```

The client pins the file byte for byte. The certificate expires after `TLS_DAYS` (365 by default); there is
no rotation verb and no expiry alert, so put the expiry date in the operator calendar. Replacing it breaks
every pinned client until each gets the new file.

### 4.3 The one-time Nakama server key reveal

There is no `tenant.sh` reveal verb, and (F5, F6) the manual command below no longer works on a current tenant:
secrets are age-encrypted at rest, and the env file has only the comment
`# NAKAMA_SERVER_KEY: encrypted in state/secrets/<tenant>.env.age`, so a `grep '^NAKAMA_SERVER_KEY='` finds
nothing.

**Limitation: no working reveal procedure.** The control plane has `revealStackCredentials` (takes no request
body: `{}` answers 422). On 2026-12-25 it answered `500 credentials-unavailable` with `Cache-Control: no-store`
and no value released; the replay also answered 500 (not 409 already-revealed), so the one-time entitlement
appeared unused. The cause was not diagnosed (the runner reading the env file is a guess, unverified). The value
was never read or recorded. Until a reveal works, decrypting a single key from the store needs the
tenant-secrets identity ([`TENANTS.md`](TENANTS.md#secrets-at-rest)); this is an owner-approved, recorded manual
act and is not drilled. The text below is the old plaintext-env procedure and applies only to a legacy tenant
whose env file still holds the values:

```bash
# on the host, once, as the operator; the value goes to the customer, not into history or a file
grep -m1 '^NAKAMA_SERVER_KEY=' tenant/state/env/<tenant>.env | cut -d= -f2-
```

Deliver it through a channel separate from the one that carried the pin file (a password manager one-time
share, or read aloud). The same applies to `TRANSPORT_KEY` (`grep -m1 '^TRANSPORT_KEY='`): a client whose
transport key differs or is missing logs in and then times out at the join, and nothing names the cause
([`RUNBOOK-CLOUD-VM.md` §7](RUNBOOK-CLOUD-VM.md#7-launch-a-unity-client-against-the-stack)). Nothing enforces
"one-time": the control is the record. A second reveal is a recorded exception approved by the owner, and
after any suspected leak the keys cannot be rotated in place (a re-provision with new secrets does not work
against existing volumes, see the Re-provisioning rule in `TENANTS.md`): escalate to the owner.

**Evidence:** who revealed, UTC time, the channel type, the customer's acknowledgement. Never the value.
**Rollback:** none for a revealed secret. If a value was exposed to the wrong party, the owner decides:
there is no rotation verb.

### 4.4 Client flags (RUNBOOK-CLOUD-VM §7 and §13)

The customer's client needs the tenant's own ports and both pins and the sealed flag. The flags are the ones
of [`RUNBOOK-CLOUD-VM.md` §13 step 5](RUNBOOK-CLOUD-VM.md#5-clients), with the tenant values:

```text
<player executable> \
  -cuvara-gateway-host <public-host> -cuvara-gateway-port <gateway-port> \
  -cuvara-nakama-host <public-host> -cuvara-nakama-port <nakama-port> \
  -cuvara-nakama-key <NAKAMA_SERVER_KEY> -cuvara-transport-key <TRANSPORT_KEY> \
  -cuvara-nakama-scheme https -cuvara-nakama-tls-cert <path>/tls.crt \
  -cuvara-gateway-tls 1 -cuvara-gateway-tls-cert <path>/tls.crt \
  -cuvara-sealed 1
```

Environment equivalents: `CUVARA_GATEWAY_HOST`, `CUVARA_GATEWAY_PORT`, `CUVARA_NAKAMA_HOST`,
`CUVARA_NAKAMA_PORT`, `CUVARA_NAKAMA_SERVER_KEY`, `CUVARA_TRANSPORT_KEY`, `CUVARA_NAKAMA_SCHEME`,
`CUVARA_NAKAMA_TLS_CERT`, `CUVARA_GATEWAY_TLS`, `CUVARA_GATEWAY_TLS_CERT`, `CUVARA_SEALED`. On Android the
same names go into `backend.env` next to the pushed `tls.crt`. A client without these flags is refused by
design, with no plaintext fallback. The default protobuf encoding is required for `-cuvara-sealed 1`: do not
pass `-cuvara-encoding json`.

**Open (see the pending table):** the stock player also needs https content and status URLs
(`-cuvara-content-url`, `-cuvara-status-url`) and refuses plain http. No procedure serves them for a tenant.
Resolve with the owner before promising a rendered-client session; the smoketest path in 3.7 is unaffected.

### 4.5 Confirm with the customer

The customer runs the client with the flags above and reports the `[transport-security]` log lines for each
hop (TLS on gateway and Nakama, sealed session established, server identity verified). On the host, watch
`<prefix>-gameserver` for the join and `<prefix>-gateway` for the auth. This is also the first proof of the
UDP rule from step 3.6.

**Evidence:** the customer's three hop results and the host's join log line, UTC time.
**Rollback:** stop the tenant (`stop --apply`), remove the provider rules, and tell the customer in writing.

## Step 5. Backup enrolment and the first backup set

**Who:** operator. The **owner** holds the age identity and decides retention (D9).

Enrolment is automatic once the tenant is in `tenants.tsv`: `backup-tenants.sh` reads the registry. What the
host needs is the schedule and the configuration.

### 5.1 Host schedule (once per host)

Only if it is not already installed (check with `systemctl list-timers rpg-tenant-backup.timer`; the timer is
installed and enabled on the cloud test VM since 2026-12-23, with the `RPG_DEPLOY_DIR` drop-in and
`/etc/rpg-mmo/tenant-backup.env` loaded, checked again 2026-12-25; it was not installed after the 2026-12-14
drill):

**Which registries the unit reads (F1, fixed in code).** The `RPG_DEPLOY_DIR` drop-in points at one checkout: on
the cloud test VM it is the **operator** tree, and the unit always reads that tree's registry
(`tenant/state/tenants.tsv`). A stack created through the control plane is registered in the **runner** tree. The
unit reads that registry too when `/etc/rpg-mmo/tenant-backup.env` sets `TENANT_PLATFORM_DIR`, the absolute path of
the runner tree's `backend/deploy` (the same variable the operator `.env` uses in step 3.8). Each platform tenant
is backed up with the runner tree's state dir and its age identity, read in place and never copied. The identity
is the file under the home of the uid that owns `<runner-tree>/backend/deploy/tenant/state`
(`.config/rpg-mmo/tenant-secrets/identity`); set `TENANT_PLATFORM_SECRETS_IDENTITY` in the same env file to name
another path. Without `TENANT_PLATFORM_DIR` the unit reads only the operator registry, as before. Read the
drop-in and the env file before you promise a backup.

```bash
sudo install -m 0644 systemd/rpg-notify-failure@.service systemd/rpg-tenant-backup.service \
  systemd/rpg-tenant-backup.timer /etc/systemd/system/
[ -d /etc/rpg-mmo ] || sudo install -d -m 0750 /etc/rpg-mmo   # never re-mode an existing directory
sudo install -m 0600 systemd/tenant-backup.env.example /etc/rpg-mmo/tenant-backup.env   # then fill in
sudoedit /etc/rpg-mmo/tenant-backup.env
```

`/etc/rpg-mmo/tenant-backup.env` needs `TENANT_OFFSITE_S3_BASE` and `OFFSITE_AGE_RECIPIENTS` (**public**
recipients only). The private age identity must never be on the host. K1 condition 4 asks for a second
recipient and a second identity copy held by a different person: confirm it, or record that it is open.

Leave an existing `/etc/rpg-mmo` at its current mode: on the cloud test VM it is `0755` and the
`ubuntu`-run `rpg-offsite-backup.service` reads `offsite.env` there, so `install -d -m 0750` on the existing
directory would break the offsite dump. The guarded line above creates it only on a fresh host.

A fresh host also needs the **tenant-secrets** identity before the first provision or backup of an encrypted
tenant: `TENANT_SECRETS_IDENTITY` (operator-owned private key file, outside the deploy and state trees; default
`$HOME/.config/rpg-mmo/tenant-secrets/identity`) and, for the recovery recipient, `TENANT_SECRETS_RECIPIENTS_FILE`.
This is a different key from the offsite backup identity above, which stays off the host. Set them up as in
[TENANTS.md "Key placement and recovery recipients"](TENANTS.md#secrets-at-rest) and record the file paths
(never the contents).

Before enabling a new timer, and when checking an existing installation, set the checkout path for both
the backup service and its failure notifier. Both units ship with a fixed default that may differ from
this host's checkout. From the actual `backend/deploy` directory:

```bash
pwd -P                                      # copy this absolute deploy directory into each drop-in below
sudo systemctl edit rpg-tenant-backup.service
sudo systemctl edit rpg-notify-failure@.service
```

In each editor, add the following (replace `<absolute-deploy-directory>` with the `pwd -P` output;
preserve any other existing overrides):

```ini
[Service]
Environment="RPG_DEPLOY_DIR=<absolute-deploy-directory>"
```

Keep `RPG_DEPLOY_DIR` out of `/etc/rpg-mmo/tenant-backup.env`: an environment-file value would override the
drop-in. Reload and inspect the effective configuration **before** enabling the timer:

```bash
sudo systemctl daemon-reload
systemctl show rpg-tenant-backup.service -p Environment -p EnvironmentFiles -p DropInPaths
systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p Environment -p DropInPaths
```

Confirm both units show the actual deploy directory and their drop-in paths, and that the backup service
loads `/etc/rpg-mmo/tenant-backup.env`. Do not continue if either path is wrong. If you also install
`rpg-tenant-retired-prune.timer` on this host, `rpg-tenant-retired-prune.service` has the same default and
needs the same drop-in (`sudo systemctl edit rpg-tenant-retired-prune.service`), checked with
`systemctl show rpg-tenant-retired-prune.service -p Environment -p DropInPaths`; see
[TENANTS.md](TENANTS.md#retired-env-retention). Then:

```bash
sudo systemctl enable --now rpg-tenant-backup.timer
systemctl list-timers rpg-tenant-backup.timer --no-pager
```

**Evidence:** the verified deploy directory and drop-in paths, environment-file path (no contents), timer
state and next run, UTC time.
**Rollback:** disable a newly installed timer with `sudo systemctl disable --now rpg-tenant-backup.timer`;
restore the prior drop-ins and run `sudo systemctl daemon-reload`. Preserve an existing host's schedule
and configuration when undoing a change.

### 5.2 First backup set, on demand

```bash
bash tenant/backup-tenants.sh --tenant <tenant>            # dry run: prints containers, dump and off-host paths
sudo systemctl start rpg-tenant-backup.service
systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus
```

The unit loads `/etc/rpg-mmo/tenant-backup.env` and runs from the deploy directory verified in step 5.1.
It backs up **every registered tenant**, including this customer; it does not accept a tenant filter.
The standalone dry run above does not load the environment file, so its off-host path is incomplete
unless the variables are already set. Do not use a bare `sudo bash ... --apply` for the real set: it does
not load the required backup configuration. Expect `Result=success` and `ExecMainStatus=0`; a failure in
another tenant also fails the unit, so inspect the run manifest for every tenant before proceeding.

Expect `[tenant-backup] tenant <tenant>: success (offsite)` and a run manifest path. Confirm the manifest row
and the off-host set (the unit's script output is in the journal):

```bash
sudo journalctl -u rpg-tenant-backup.service -n 100 --no-pager
sudo cat /var/backups/rpg-mmo-tenants/runs/<newest>.tsv          # every tenant row: result=success, offsite_set_id=<set-id>
aws s3 ls "<TENANT_OFFSITE_S3_BASE>/<tenant>/<set-id>/"            # 3 age ciphertexts + manifest.txt + secrets/ (2 tenant-secret ciphertexts)
```

**Control plane tenant (F1, fixed in code; the host needs the operator step below).** On 2026-12-25, `bash
tenant/backup-tenants.sh --tenant <tenant>` on the operator tree answered `Tenant <tenant> is not registered` and
exit 1, because the unit did not read the runner tree. The service was not started, so no set was taken (row 5.2 of
the drill record is FAIL and stays as recorded). The script now reads the runner registry when
`TENANT_PLATFORM_DIR` is set.

**Operator step (human-gated, not run by a session).** Add the key to `/etc/rpg-mmo/tenant-backup.env` (it is on
the loader allowlist, with `TENANT_PLATFORM_SECRETS_IDENTITY`), then verify with a dry run that names the runner
tenant, with the same variable in the shell. The dry run writes nothing:

```bash
sudoedit /etc/rpg-mmo/tenant-backup.env        # TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy
TENANT_PLATFORM_DIR=<runner-tree>/backend/deploy bash tenant/backup-tenants.sh --tenant <runner-tenant-id>
```

Require a `DRY RUN: tenant <runner-tenant-id> containers ...; tree platform` line. The pass criterion for a
control plane tenant is the real set: after `sudo systemctl start rpg-tenant-backup.service` (human-gated, same
as above), the manifest row has `result=success` and the off-host set exists. A tenant id registered in both trees
is refused for that id only (`registry` step, `failed`, a `TenantBackupFailed` alert); the other tenants still run.
If the platform identity cannot be resolved, platform tenants fail and the operator tenants are unaffected. On
the shell path, with no runner tree, nothing changes. Do not write "backed up" for a control plane tenant before
that manifest row exists.

**What the set is not:** the three stores are dumped separately (no cross-store consistency), and
a tenant restore has been rehearsed twice: on a second host at 12.5 MB
([`drills/2026-12-15-tenant-restore.md`](drills/2026-12-15-tenant-restore.md)) and on the same host at
214.7 MB ([`drills/2026-12-24-tenant-restore-realistic.md`](drills/2026-12-24-tenant-restore-realistic.md)).
A restore at the planned 1.25 GB has not run (host disk). Whether the offer may now say "backed up" is an
owner decision (ADR 0001 §5); until the owner records it, use "encrypted dumps are copied off the host daily;
a tenant restore has been rehearsed".

**Evidence:** run manifest row (tenant, step, result, set id), the off-host object count and manifest sizes,
UTC time. No object keys that carry account ids.
**Rollback:** removing a tenant from the backup run means deprovisioning it (the registry is the list). A
set already uploaded stays until retention or the bucket lifecycle expires it: the host role is
no-delete on the test VM, so do not promise deletion.

## Step 6. Contract checklist

**Who:** **owner** decides and signs; the operator checks the pilot document against this list **before step 2**
(the terms and DPA versions are entered at step 2) and again before step 4. Sources: K1 conditions 7 and 8,
decisions D3, D5, D9, D10, D11, ADR 0001 §§2, 5, 6.

1. **Documents and entity.** The selling entity is named; terms, privacy policy and DPA exist and carry the
   version labels entered in StudioHub (D11, condition 8). This document does not draft them.
2. **Resources only.** The offer names what is provided: one operator-provisioned tenant stack, one
   map-server container on the default engine image, CPU limit, memory limit, disk, and the tier name (Starter
   or Plus, D2). The numbers are the resolved `Limits:` line of the tenant, copied from the record. On the
   control plane path there is no `Limits:` line (the operation has no output): copy the limits from
   `docker inspect` or `status --json` instead (F7).
3. **No CCU, no player count.** The contract and every offer text contain no concurrent-user figure and no
   players-per-server figure (condition 7; ADR-7; ADR 0001 §6). A tested cell is not a limit.
4. **No availability percentage and no performance guarantee.** One host, one replica, deploys disconnect
   players, nothing is measured for availability. No uptime figure, no latency figure, no tick figure.
5. **Pilot-isolation disclosure (ADR 0001 §2, trigger 5; D3).** Written, in plain words: the tenant shares a
   kernel, disk, network and Docker daemon with other stacks on one operator-run VM; isolation is by names,
   ports and per-container limits, not by hardware; another tenant or the operator's own stacks can affect
   performance; the live isolation run has not been done.
6. **Residual risk disclosure (D5).** Snapshot-delivery and reconnect behaviour (G3, G5) are named as
   not fully measured.
7. **Backups and exit (ADR 0001 §5; D9).** The truthful backup wording of step 5.2, the backup interval and
   retention the owner set, who holds the age identity, the export on request or termination (step 7), and
   no purge without a verified export or a written waiver.
8. **Support (D10).** The support channel (a manual notice by email today, no status page), the support
   hours, the response time the owner commits to, who is on call (the owner alone, no rota), and the watch
   cadence of step 3.8. The response time is the owner's number: this document does not supply one.
9. **Customer responsibilities.** Keep the Nakama key and the transport key out of public places (a key
   compiled into a build that players download is public), keep the pin file intact, report a suspected leak
   at once.
10. **Price.** Pricing **option A** is referenced here by name only. No amount, currency or discount appears
    in this document, in a drill record or in the repository (pricing is an open owner decision; K1
    §6.2 note).
11. **Data.** The customer owns player and game data; the operator processes it under the DPA; no use for
    another tenant or the operator's games (ADR 0001 §5).
12. **Out of scope, in writing.** Customer game logic (R1), meta-only (M1), self-service, billing, Standard
    tier, hub deploy.

**Evidence:** the signed document reference (not the document), its version labels, the owner's sign-off
and UTC time.
**Rollback:** if an item cannot be agreed, do not start step 2. After step 2, rollback is the step 2 rollback.

## Step 7. Offboarding

**Who:** **owner** decides; **operator** runs; the **customer** receives the export.

`tenant.sh` has an `export` verb and a `purge` verb (both present on 2026-12-25; the earlier "no export verb" and
"no purge verb" were out of date, F9). Neither is proven here: `export` was not run, and `purge` failed on
permissions (see 7.3). The manual export below stays the drilled path. The backlog's pilot condition is that no
pilot tenant is deprovisioned in the MVP window: treat offboarding as a decision, not a routine.

### 7.1 Final backup and export

```bash
sudo systemctl start rpg-tenant-backup.service       # uses step 5.1 configuration; backs up ALL registered tenants
systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus
sudo ls /var/backups/rpg-mmo-tenants/<tenant>/meta /var/backups/rpg-mmo-tenants/<tenant>/gamestate
```

Require `Result=success`, `ExecMainStatus=0`, and a new `result=success` manifest row for this tenant with
an off-host set verified as in step 5.2. If any check fails, stop before export or deprovisioning. On a control
plane tenant this step passes only after the operator step of step 5.2 (`TENANT_PLATFORM_DIR` in
`/etc/rpg-mmo/tenant-backup.env`, F1): without it the tenant is not in the backup registry and there is no row
for it. The 2026-12-25 drill did not run 7.1 (row NOT_RUN).

The export is the newest `meta-<stamp>.dump` and `gamestate-<stamp>.dump` (`pg_dump -Fc`, standard
`pg_restore` reads them), plus the written configuration of the tenant the customer needs (image reference
and history from `tenant.sh history <tenant>`). Check each dump before sending:

```bash
sudo sh -c 'docker exec -i "$1" pg_restore --list < "$2"' sh \
  <prefix>-postgres /var/backups/rpg-mmo-tenants/<tenant>/meta/meta-<stamp>.dump
sudo sh -c 'docker exec -i "$1" pg_restore --list < "$2"' sh \
  <prefix>-postgres-game /var/backups/rpg-mmo-tenants/<tenant>/gamestate/gamestate-<stamp>.dump
```

The dumps are root-only (`umask 0077`); sudo must cover opening each file, including the input redirection.
Require exit 0 and an archive listing from **both** commands before delivery.

Deliver encrypted, by a channel agreed with the customer, never by the Hub or a public link. Record that the
export was sent and received; the customer confirms in writing, or signs the waiver (backlog decision 10
covers a customer declining an export; it does not cover a missing backup).

### 7.2 Stop and deprovision, volumes kept

```bash
./tenant/tenant.sh stop <tenant> --apply              # removes tenant/watch/<tenant>.targets
./tenant/tenant.sh status <tenant>                    # expect stopped, Watch: off
./tenant/tenant.sh deprovision <tenant>               # dry run: prints the commands, including down --volumes
./tenant/tenant.sh deprovision <tenant> --apply       # removes registry row and targets file, retires env file and certificate
```

**Do not run the printed `down --volumes` command.** It deletes the tenant databases with no backup step.
Until the owner records the **purge decision** (verified export or written waiver, and the retention
period), the volumes stay, `state/retired/<tenant>.env` and `state/retired/<tenant>.tls` stay on the host
(they hold the secrets and the pin, and let `provision --reuse-secrets` restore the tenant), and the id
counts as existing state. Remove the provider firewall rules for the tenant's three ports. Disable the
customer owner in StudioHub (`studio.user.disable`), keeping the org as the record.

After `deprovision --apply` the tenant is no longer in the registry, so `backup-tenants.sh` stops backing it
up: the last set from 7.1 is the final one.

**Control plane path (2026-12-25, PASS).** `stopStack` answered 202 and the operation `succeeded` in 8 s
(`status` stopped, `Watch: off`, no containers). `deleteStack` answered 202, operation kind `deprovision`
`succeeded` in 4 s: `listStacks` empty, `getStack` 404, registry row gone, the three named volumes retained, and
the retired env, secrets and TLS directory of the tenant present. Then revoke every token (401 on the next
call), shred the tmpfs directory, restore any budget change and clear your own hold. **The org (platform
tenant) remains**: there is no tenant delete route (step 2 Rollback).

### 7.3 Backup retention and purge

Off-host sets stay until the retention the owner set (`OFFSITE_RETENTION_DAYS`, or the bucket lifecycle on a
no-delete role; the test bucket expires current objects on its lifecycle). The retention period and the
deletion-on-request rule are owner decisions (D9) and belong in the DPA. When the owner decides to purge:
the printed `down --volumes` command, then `state/retired/<tenant>.env` and `state/retired/<tenant>.tls`
removed by hand, and a note in the record of what was deleted and when. This procedure does not run it.

**Limitation (F12): `tenant.sh purge` did not work for the runner user.** `purge <id> (--export-manifest <path> |
--waiver <id>) [--apply]` exists. A dry run with a waiver as the runner user failed with `Permission denied` on
`/var/backups/rpg-mmo-tenants/<tenant>` (the backup root is root-only) and `Purge verification failed; nothing
removed`. On a control plane host, cleanup of a throwaway tenant was manual, with the run lead's approval, by
exact name: the three named volumes (`rpg-t-<tenant>_postgres-data`, `_postgres-game-data`, `_redis-data`), then
`state/retired/<tenant>.env`, `.secrets.age` and `.tls/`. No prune, no wildcard, no other project. The deploy
history file `state/history/<tenant>.tsv` (names an image only) stays. Until `purge` runs with the rights it
needs, a customer purge on a control plane host is an owner decision and a manual act.

**Evidence:** final set id, export delivery record, the `status` showing `stopped`, `deprovision` `APPLIED`
line, firewall rules removed, owner's purge decision and its date.
**Rollback:** until the purge: `./tenant/tenant.sh provision <tenant> --apply --reuse-secrets` restores the
same ports where free, the same secrets and the same certificate, then `start --apply`. After the purge there
is no rollback: restore from the off-host set is untested.

## Record to keep per customer

One record per customer, **outside the repository** (it holds names), with these headings, filled as you
go: contract references and version labels; go/no-go decision; step 1 numbers; org id and audit event;
password handover channel; tenant id, slot and fingerprint; step 3.4 grep lines; image and history line; four
log lines; firewall rule ids; three client hop results; key reveal entries (who, when, channel); first backup
set id and manifest result; watch cadence; owner sign-offs. A throwaway-tenant drill record in `drills/`
uses the same headings with placeholders and is committed.

## Where a source and a script disagree

| Topic | Source says | Script does | This procedure follows |
|---|---|---|---|
| Sealed transport on a tenant | K1 condition 2: "the pilot procedure sets `require`" | `provision-tenant.sh` writes `GAMESERVER_SEALED=require` by default; compose default is `off` | Script: step 3.4 checks it and 3.7 proves it |
| Public address | `TENANTS.md`, "Public endpoint and firewall" | `provision` writes a hostless `:<game-udp-port>`; `tenant.sh endpoint` writes `<public-host>:<game-udp-port>` | Script: step 3.4 runs `endpoint` |
| Tenant TLS | K1 §3.3 "FAIL for tenant stacks" | TLS is on by default since PR #575 | Script. The readiness review §3.3 text predates PR #575 |
| Credential reveal | OpenAPI `revealStackCredentials` | No `tenant.sh` verb; the API route answered `500 credentials-unavailable` on 2026-12-25; secrets are age-encrypted, so the env-file `grep` finds nothing | Neither works today: step 4.3 marks the limitation, a recorded manual act with the tenant-secrets identity |
| Public address on a control plane stack | `TENANTS.md`: `endpoint` sets the host; the API `endpoints` show a host | The runner never calls `endpoint`: env and gateway stay hostless (`server=:<game-udp-port>`) | Script: step 3.4 runs `endpoint` by hand on the runner tree |
| Backup scope | Procedure: enrolment is automatic once the tenant is in `tenants.tsv` | The unit reads the operator tree registry; a control plane stack is in the runner tree registry | Script: since the fix the unit also reads the runner registry when `TENANT_PLATFORM_DIR` is set in `/etc/rpg-mmo/tenant-backup.env` (step 5.2, an operator step) |
| Tenant watch | `status` prints `Watch: on` when the targets file exists | Since the fix `tenant-watch` also mounts the runner tree's `tenant/watch` at `/watch-platform` when `TENANT_PLATFORM_DIR` is set in the operator `.env`; before it, only the operator tree was read | Probe series (`rpg_tenant_probe_up`), not `Watch: on` (step 3.8) |
| Nakama TLS log line | Step 3.7 used `nakama: TLS ON` | The tenant entrypoint prints `nakama: TLS ON` again (fix); a container started before it prints only Nakama's own `SSL mode enabled` until its next start | Script: step 3.7 greps both lines |
| Export and purge verbs | Earlier text: "no export verb", "no purge verb" | Both exist; `purge` as the runner user fails on the root-only backup root | Script: step 7 names both and the limitation |
| Org removal | Cleanup plans assume an org delete | No org delete in the Hub or in the control plane API | No delete: a test org remains, recorded (step 2 Rollback) |
| Nakama server key secrecy | `RUNBOOK-CLOUD-VM.md` §4: "cannot be secret" (typed into every client) | Generated per tenant, mode 600 file | Handled as a secret anyway: it is tenant-scoped |
| ADR 0002 customer accounts | Status "Proposed, owner review pending" | Org provisioning is implemented | Use it; the owner still owes the ADR review |

## Dry run and what it changed

**2026-12-25 (P6), the live run.** [`drills/2026-12-25-p6-pilot-dry-run.md`](drills/2026-12-25-p6-pilot-dry-run.md)
records a dry run on the cloud test VM with a throwaway org and stack `p6dry1225`. The stack was created,
sealed-smoked, stopped and deleted through the control plane; the org remains (no org delete API):
**32 rows, 18 PASS, 8 FAIL, 6 NOT_RUN**.

- **PASS:** org create with idempotency, stack create (after the budget gate), TLS and `GAMESERVER_SEALED=require`
  in the env file, bind check, pinned-image deploy and sealed smoke (7 passed, 0 failed, 3 skipped), stop and
  delete, cleanup by exact name, deploy hold and backup timers read.
- **FAIL:** 1.1 (limits exceed host RAM), 1.4 (one firing alert), 3.4b (hostless public address), 3.7b (Nakama
  log line), 3.8 (control plane tenant unwatched), 4.3 (reveal), 5.2 (not in the backup registry), 7.3a (`purge`
  permissions).
- **NOT_RUN:** 2.3 (no Hub org), 3.6b (no provider rules), 3.7c (negative sealed test), 3.9 (the hold is the task
  lead's), 4.5 (no customer), 7.1 (final export).
- **What this changed here:** the findings F1 to F15 of that record are applied above: the control plane path,
  the stale statements (Hub, backup timer, export and purge verbs), the Nakama log line and `command -v`
  fixes, and a **Limitation** marker on each gap that needs a code change in `tenant.sh`, the control plane
  runner or the backup unit (F1, F2, F3, F5, F6, F7, F10, F12). Those are not fixed by this document. Afterwards F1 (backup), F3 (watch) and F4 (Nakama log line) were fixed in
  code (plan `s23-p6-server-fixes`, task `tenant-tree-unify`); steps 3.7, 3.8 and 5.2 describe the new behaviour and
  the human-gated host steps. The drill rows above stay as recorded. The test
  org remains: no org delete exists.
- **Not proven by it:** the Hub org provision and forced password change, provider firewall rules and
  outside-in probes, a rendered client session, the backup and restore of a control plane tenant, and every
  capacity or availability question. The drill used the run lead's approved overcommit and a temporary budget
  increase; neither is a capacity figure.

**2026-12-15, the first attempt.** [`drills/2026-12-15-pilot-onboarding.md`](drills/2026-12-15-pilot-onboarding.md)
**did not reach the VM:** SSH to the host timed out and the dispatch forbade adding a firewall rule, so every
step that needs the VM or a StudioHub admin session is NOT_RUN there. Only the local `provision` dry run executed
(step 3.2 text matched; one note added there).

Treat a step as proven only where the 2026-12-25 record shows PASS, and only on the path it names (control plane
or shell). Steps marked FAIL or NOT_RUN there, and every shell-path step the control plane run did not use,
stay unproven.
