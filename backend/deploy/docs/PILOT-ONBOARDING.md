# Pilot onboarding: one concierge customer, start to finish

The operator procedure for taking **one** concierge pilot customer from signed contract to a running,
handed-over tenant, and back out again. It is written against the K1 readiness review
([`READINESS-REVIEW.md`](../../docs/READINESS-REVIEW.md), conditional go, signed 2026-12-14) and uses only
verbs and flags that exist in `backend/deploy/tenant/` on this branch. Where a step depends on work that is
not on this branch, the step says **PENDING** and names what is missing. Nothing here is a capacity,
availability or price statement.

**Status: first version, written from the sources and the scripts. The dry run on the cloud test VM is
recorded separately in `drills/` (see [Dry run](#dry-run-and-what-it-changed)); until a record there shows a
step as PASS, treat the step as unproven.**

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
| Public endpoint of a tenant (backlog 2.6) | `tenant.sh endpoint` writes `GAMESERVER_PUBLIC_ADDR=<public-host>:<game-udp-port>` and plans (or with `--firewall aws-sg` applies) the three ingress rules | Step 3.4 runs it; step 3.6 checks binds and the rules |
| Tenant watch (#567, PR #591) | Implemented: `start --apply` registers the tenant; the platform stack's opt-in `tenant-watch` service probes it. `tenant.sh check` reports a host with registered tenants and no running watch as NOT READY, and `provision`/`start --apply` warn loudly (drilled on the cloud test VM: `drills/2026-12-23-alert-coverage.md`, watch running, `tenant.sh check` READY with 0 registered tenants; the NOT READY path is covered by tests only) | Step 3.8 **requires** starting the profile and records `tenant.sh check` plus registration, probe series and rules |
| Tenant restore (backlog 10.6) | Implemented (`restore-tenant.sh`) and drilled: 2026-12-15 at 12.5 MB onto a second host, then 2026-12-23 at 214.7 MB on the launch host itself (`drills/2026-12-24-tenant-restore-realistic.md`, SMOKE=PASS, 9/9 tables equal, RTO 5 min 5 s, RPO 11 min 50 s) | The launch host's free disk cannot restore a much larger tenant on the same host; a full-size restore needs a host with more disk |
| StudioHub org provisioning (backlog 6.9) | Implemented in StudioHub PR #17 (`studio.org.provision`, forced password change), present on `origin/main`. The local `main` checkout read during the dry run was stale; the Hub on the cloud VM was built from an older commit (`studiohub-aws-vm.md`) | Step 2 needs a Hub that contains PR #17. Verify first (step 2.1). The customer-accounts decision (ADR 0002) is still "Proposed, owner review pending" |
| Exposed ports (#560, PR #582) | Merged: internal ports bind loopback by default | Step 3.6 verifies it per tenant and adds the provider firewall review |
| Credential reveal verb | **None** (`revealStackCredentials` is a gap in [`TENANTS.md`](TENANTS.md#openapi-mapping)) | Step 4.3 is a manual, recorded reveal |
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
| 5 Alert delivery and how a tenant is watched | Steps 1.4, 3.8 | Test stack drilled; tenant watch v0 merged (PR #591). Host-down probe (`host-down-probe.yml`) drilled from outside the VM on 2026-12-22 (`drills/2026-12-23-alert-coverage.md`: one `[host-down]` and one `[host-recovered]` message delivered); the first GitHub-run drill and scheduled run are pending until the workflow is on `develop`. `ONCALL_WEBHOOK_URL` and the node-exporter tenant-watch mount are still open (same record). Step 3.8 verifies the platform probe and tenant-labelled alerts; this onboarding drill has not exercised them on the VM |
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
./tenant/tenant.sh list                                  # tenants already on this host
docker stats --no-stream                                 # current use, all stacks on the host
```

Add up the memory limits (`*_MEM_LIMIT` in the dry run `Limits:` line of step 3.2, and the limits of every
registered tenant and of the manual stack) and confirm the sum, plus the manual stack and StudioHub, stays
**below** host RAM. Memory overcommit is an open isolation gap; the kernel OOM killer picks a victim from any
tenant. Confirm free disk for the tenant volumes, the local dump root (`/var/backups/rpg-mmo-tenants` by
default) and the Docker image layers.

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
positive on compose (#578): note it, do not silence it blindly. If the monitoring profile is down, nothing
pages: start it before onboarding.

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

### 2.1 Check the Hub has the feature

```bash
# operator machine, from a StudioHub checkout that contains PR #17
git log --oneline --grep 'org provisioning' -3
```

and on the Hub host confirm the running image was built from a commit that contains it
(`studiohub-aws-vm.md` records the build commit of the VM's images). If it was not, update the Hub first
(`studiohub-aws-vm.md`, "Update images"). **NOT VERIFIED on this branch:** the Hub on the cloud test VM
predates this feature.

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

## Step 3. Provision the tenant, deploy, smoke, watch

**Who:** operator.

### 3.1 Prerequisites on the host

```bash
test -s modules/nakama.so && echo plugin-present || echo plugin-MISSING   # built once per checkout
sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe >/dev/null && echo chown-sudo-ok   # provision's own probe; needs sudo -n chown 65532 for the key (skip as root)
command -v openssl curl                                                   # deploy needs curl; go unless TENANT_SMOKETEST_BIN is set
```

The sudo line is the exact probe `tenant/provision-tenant.sh` runs: it asks the sudo policy whether that one
`chown` is allowed, without running it. If it fails, `provision --apply` refuses with `Cannot set tenant runtime
secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published`. A policy where
`sudo -n true` passes but this chown is not allowed still fails, so do not use `sudo -n true` as the check.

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

**Evidence:** tenant id, slot and port block, `TLS: on`, certificate fingerprint, the `Limits:` line, exit 0.
**Rollback:** before anything is started: `./tenant/tenant.sh deprovision <tenant> --apply` (no containers
exist, so it passes the container check). It retires the env file and certificate to `state/retired/` and
removes the registry row; nothing is deleted. A re-provision of the same id needs `--reuse-secrets`, which
keeps the same certificate, so the pin does not change.

### 3.3 Know what you got

```bash
./tenant/tenant.sh list --json     # endpoints: gateway_tcp, game_udp, nakama_http (host ports)
./tenant/tenant.sh status <tenant> # TLS: on, fingerprint, services (empty until started)
```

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
docker logs <prefix>-nakama 2>&1 | grep 'nakama: TLS ON'
docker logs <prefix>-gameserver 2>&1 | grep 'NakamaTLS:'                    # names the pinned certificate
```

Optional negative test (must fail): run the smoketest directly against this tenant, with its credentials
and certificate, from `backend/deploy`. Keep shell tracing off; the subshell reads literal env values
through `tenant_env_get` without sourcing the env file:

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

**Evidence:** `APPLIED: gameserver-dotnet live on <release-image>`, the history line (`live`), the four log
lines, the smoketest summary (the 2026-12-15 tenant deploy drill read `7 passed, 0 failed, 3 skipped`; read the
skipped steps, do not assume them), UTC times.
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

On the platform stack on this tenant host, enable both profiles, then check the tenant registration:

```bash
docker compose --profile monitoring --profile tenant-watch up -d
./tenant/tenant.sh check                            # require: Host: READY (tenant watch running, N registered tenant(s)), exit 0
docker ps --filter name=tenant-watch                # require the tenant-watch container Up
./tenant/tenant.sh status <tenant>                  # require Watch: on
```

`tenant.sh check` exits 1 and prints `Host: NOT READY: tenant watch is not running ...` on stderr when the
host has registered tenants and the watch is not running. `provision --apply` and `start --apply` print the
same finding as a loud `WARNING` block (their exit status is unchanged). Treat either as a failed step: start
the profile with the command above and run `check` again. Every additional tenant host does this too, with its
own Alertmanager ([`TENANTS.md`, Additional tenant hosts](TENANTS.md#additional-tenant-hosts)).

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

There is no reveal verb. The reveal is one recorded manual act:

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

Only if it is not already installed (check with `systemctl list-timers rpg-tenant-backup.timer`; the timer was
**not** installed on the cloud test VM after the 2026-12-14 drill):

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
   or Plus, D2). The numbers are the resolved `Limits:` line of the tenant, copied from the record.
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

There is no purge verb and no export verb. v1 export is operator-run, and the backlog's pilot condition is
that no pilot tenant is deprovisioned in the MVP window: treat offboarding as a decision, not a routine.

### 7.1 Final backup and export

```bash
sudo systemctl start rpg-tenant-backup.service       # uses step 5.1 configuration; backs up ALL registered tenants
systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus
sudo ls /var/backups/rpg-mmo-tenants/<tenant>/meta /var/backups/rpg-mmo-tenants/<tenant>/gamestate
```

Require `Result=success`, `ExecMainStatus=0`, and a new `result=success` manifest row for this tenant with
an off-host set verified as in step 5.2. If any check fails, stop before export or deprovisioning.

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

### 7.3 Backup retention and purge

Off-host sets stay until the retention the owner set (`OFFSITE_RETENTION_DAYS`, or the bucket lifecycle on a
no-delete role; the test bucket expires current objects on its lifecycle). The retention period and the
deletion-on-request rule are owner decisions (D9) and belong in the DPA. When the owner decides to purge:
the printed `down --volumes` command, then `state/retired/<tenant>.env` and `state/retired/<tenant>.tls`
removed by hand, and a note in the record of what was deleted and when. This procedure does not run it.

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
| Credential reveal | OpenAPI `revealStackCredentials` | No verb | No verb: manual recorded reveal |
| Nakama server key secrecy | `RUNBOOK-CLOUD-VM.md` §4: "cannot be secret" (typed into every client) | Generated per tenant, mode 600 file | Handled as a secret anyway: it is tenant-scoped |
| ADR 0002 customer accounts | Status "Proposed, owner review pending" | Org provisioning is implemented | Use it; the owner still owes the ADR review |

## Dry run and what it changed

The dry run on the cloud test VM, with a throwaway org and tenant, is recorded in
[`drills/2026-12-15-pilot-onboarding.md`](drills/2026-12-15-pilot-onboarding.md). **It did not reach the VM:**
SSH to the host timed out and the dispatch forbids adding a firewall rule, so every step that needs the VM or
a StudioHub admin session is NOT_RUN there, with the exact reason and the command the owner runs. Only the
local `provision` dry run executed (step 3.2 text matched; one note added there). Treat steps 2 to 7 as
**unproven** until a record shows them PASS. Fixes the dry run forced on this document are listed in that
record and applied above.
