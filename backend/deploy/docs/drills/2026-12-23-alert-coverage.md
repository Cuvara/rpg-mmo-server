# Alert coverage drill — 2026-12-23

## Plan written before execution

The filename follows the scheduled plan date; the live execution window is 2026-12-22 UTC. This drill covers gaps 1–3 from the 2026-12-15 alert webhook audit on the cloud test VM under the deploy hold. The existing manual stack and R8 burn-in remain in place; the only intended new workload is the manual stack's `tenant-watch` service, and the control-plane service may be recreated once to load `ONCALL_WEBHOOK_URL`.

Expected observations before the run:

- The last five `develop` CD runs are finished.
- The deploy hold is absent at the active `DEPLOY_HOLD_FILE` and at the legacy path, then is created exclusively for this task as `gha-runner:ubuntu`, mode `0640`.
- The baseline inventory records every container's id, state, start time, restart count and image. After cleanup, only a new `tenant-watch` container and the control-plane container's intentional recreate may differ.
- The manual stack compose plan for `--profile monitoring --profile tenant-watch` touches only `tenant-watch` when started with `--no-deps`; no other service is created, recreated or restarted.
- `tenant-watch` is running with the expected watch directory content. The expected current tenant count is zero unless the read-only registry and `tenant.sh list` find a live tenant.
- Prometheus sees the tenant-watch textfile series named by the monitoring documentation; the control-plane health endpoint remains healthy.
- The hosting-platform registry is queried read-only for registry host ids and state only. `tenant.sh list` is run from the branch HEAD archive against each host's real registry/state. Every host carrying a tenant is recorded by registry id; each additional such host is either recorded with its tenant-watch result or recorded as having no additional tenant host to cover today.
- `ONCALL_WEBHOOK_URL`, if absent, is set to the private Alertmanager `/api/v2/alerts` endpoint only after reachability from the control-plane network namespace is proven. Alertmanager is never exposed publicly. The startup line is recorded without the URL; the expected prober-not-configured line remains because `TENANT_SSH_HOST` is unset.
- The repository secrets are set from stdin without printing values. The secret listing records names and updated times only.
- The external probe has a down-by-construction TCP target and then the real public gateway target. The expected Discord messages are exactly one `[host-down]` and one `[host-recovered]`, both labelled as a drill. The wrapper records only Discord HTTP status codes and message ids; the webhook, token and address are absent from saved output.
- The scheduled workflow dispatch is written as pending until this PR is merged to `develop`.

Expected messages:

- Down run: one `[host-down]` message identifying the cloud test VM and the drill label.
- Recovery run: one `[host-recovered]` message identifying the cloud test VM and the drill label.
- No duplicate transition messages and no webhook or target value in evidence.

## Run record

Execution date: 2026-12-22 UTC  
Status: executed; external down/recovery delivery proven; two live coverage blockers recorded  
Task/dispatch: `alert-vm` / `ctx_0b46d1640741`

The detailed evidence files are in `2026-12-23-alert-coverage/`.

## Execution results

The plan above was first written at **2026-12-22 14:21:45.439 UTC**, before live mutation.
The live change hold ran **14:52:44.784743–15:45:10.068505 UTC** on December 22.
Source: branch HEAD `a99a7be700bfaac91eec7ae941cf6eaa0f3392f9`.
The VM checkout was only read and used to run Compose; its revision after the preceding CD was
`0ea3ddfa03ed09a55b69524fb26c521f7c2d013e`. Its environment file was not opened or displayed; Compose used the existing environment.

| Requirement | Observed result | Evidence |
|---|---|---|
| External host-down delivery | One down transition, HTTP **200**, Discord message **1584958255560531974** | [down run](2026-12-23-alert-coverage/down-run.log) |
| External recovery delivery | One recovery transition, HTTP **200**, Discord message **1584958528374710384** | [recovery run](2026-12-23-alert-coverage/recovery-run.log) |
| Tenant watch running | `rpg-tenant-watch`, id `def6a67438c9`, running since **14:54:23.098158328 UTC**, restart count 0 | [inventory comparison](2026-12-23-alert-coverage/container-diff.json) |
| Readiness text and JSON | Both exit **0**; `registered_tenants=0`, `tenant_watch_running=true` | [exact check output](2026-12-23-alert-coverage/tenant-check.log) |
| Every tenant host inventoried | Registry: **1** host, `l13-test-vm`, `active`; **0** live placed stacks, **0** live unplaced stacks; VM `tenant.sh list --json` returned `{"tenants":[]}`, exit 0 | [registry ids/state](2026-12-23-alert-coverage/host-registry.log), [final read-only counts](2026-12-23-alert-coverage/final-readonly.log) |
| Additional tenant hosts | No additional registered host or tenant-bearing host to cover today | Same registry and real local tenant registry observations |
| Prometheus tenant-watch collection | **BLOCKED**: watch writes its textfile and heartbeat, but existing node-exporter has no `/textfile` mount | [mounts](2026-12-23-alert-coverage/mounts-network-burn.log), [heartbeat query](2026-12-23-alert-coverage/final-readonly.log) |
| Control-plane on-call endpoint | **BLOCKED**: every tested private route fails; variable remains unset; control plane was not recreated | [namespace reachability and startup warning](2026-12-23-alert-coverage/private-route-before-burn.log) |
| Two repository secrets | Both set from stdin; only names and update timestamps saved | [secret listing](2026-12-23-alert-coverage/secret-list.json) |
| Existing containers preserved | **31/31 unchanged**, after total **32**, one added tenant-watch; control plane unchanged | [before](2026-12-23-alert-coverage/before.json), [after](2026-12-23-alert-coverage/after.json) |
| Burn-in continuity | Expected hourly sample present during the hold; no expected sample missed | [timer/samples before](2026-12-23-alert-coverage/private-route-before-burn.log), [after](2026-12-23-alert-coverage/health-burn-after.log) |
| Hold and VM drill files | Both hold paths absent; drill directory removed | [cleanup](2026-12-23-alert-coverage/cleanup-hold-clear.log) |

### Hold and CD preconditions

The first CD query found run `51078013702` still in progress; this worker waited.
It completed successfully at **14:34:54 UTC**, before the hold.
The other four queried runs were already completed successfully:
`51042992329`, `51035818452`, `51018784022`, `50913834123`.

`gh variable list --repo Cuvara/rpg-mmo-server` confirmed the active
`DEPLOY_HOLD_FILE=/var/lib/rpg-deploy-control/deploy-hold`.
The [hold helper](2026-12-23-alert-coverage/hold.py) follows the December 20 pattern:
exclusive create, refuse either existing hold, `gha-runner:ubuntu`, mode `0640`,
and clear only matching owner/task/note. Its recorded lines are:

```text
SET 2026-12-22T14:52:44.784743Z owner=alert-vm-drill task=alert-vm/alert-vm
expires=2026-12-22T16:52:44Z mode=0640 readback_equal=true
note=ctx_0b46d1640741
CLEAR 2026-12-22T15:45:10.068505Z owner=alert-vm-drill task=alert-vm/alert-vm absent=true
HOLDS_CLEAR
```

No renewal was needed. No CD workflow was dispatched, cancelled or rerun.

### Tenant watch and host coverage

The Compose service listing and dry-run were run from the existing deploy checkout with its existing
Compose project/environment. The dry-run showed only creation of `rpg-tenant-watch` and its dedicated
`rpg-mmo-meta_tenant-watch-textfile` volume. The actual command was:

```sh
docker compose --profile monitoring --profile tenant-watch up -d --no-deps tenant-watch
```

It started only that service. The watch directory contains `.gitignore` and **0** `*.targets` files.
Its `tenant_watch.prom` reports `rpg_tenant_watch_targets 0` and a changing
`rpg_tenant_watch_last_run_timestamp_seconds`. There are no tenants to create probe series for.

For readiness, only `tenant.sh`, `lib.sh` and its transitive source `secrets.sh` were transferred
using `git archive HEAD`, extracted under the drill directory, and run read-only against the real
`TENANT_STATE_DIR`, `TENANT_WATCH_DIR` and `TENANT_ENVIRONMENTS_TSV`.
The exact accepted result was:

```text
Host: READY (no registered tenants; tenant watch not required)
CHECK_RC=0
{"ready":true,"registered_tenants":0,"tenant_watch_running":true,"reason":"no registered tenants; tenant watch not required"}
CHECK_JSON_RC=0
```

The host inventory query selects registry ids/state and tenant placement only, using
`docker exec hp-control-plane-db-1 psql -U hp -d hosting_platform`.
Table names/relationships came from hosting-platform migrations
`0030_host_registry.sql` and the stack store. The final count query used `BEGIN READ ONLY`.
The successful query returned one host id and no tenant placement row. The real VM tenant registry
also returned no tenant. No second host required SSH or a watch deployment in this run.

**Collection gap:** the running node-exporter has only the root, proc and sys mounts. The new
tenant-watch volume is not mounted in that existing container. Prometheus successfully returns
`node_textfile_scrape_error=0` for the node scrape, but returns an empty vector for both
`rpg_tenant_probe_up` and `rpg_tenant_watch_last_run_timestamp_seconds`.
The local textfile heartbeat is nonzero, proving that an absent Prometheus heartbeat is a collection
gap rather than merely the expected absence of per-tenant series with zero tenants.
No node-exporter recreate was allowed by the container-preservation constraint, so this remains
a required operator follow-up before a tenant goes live.

### Control-plane route finding

At **15:26:19 UTC**, presence-only inspection showed both `ONCALL_WEBHOOK_URL` and
`TENANT_SSH_HOST` unset. The control-plane container belongs to
`hp-control-plane_default` and `hp-hub-internal`; Alertmanager belongs to
the manual stack network. Alertmanager remains loopback-only.

A GET of `/-/healthy` from the actual control-plane namespace produced:

| Route tested | Result |
|---|---|
| Control-plane container loopback | `TypeError` |
| Host-gateway alias | `TypeError` |
| Alertmanager private container address | `TimeoutError` |
| Alertmanager container DNS name | `TypeError` |

Every probe completed its reporting command with exit 0; **none produced an HTTP response**.
No alert was POSTed during these reachability checks. No network was joined, port published,
forwarder installed, env file edited, or control-plane container recreated.
A persistent route would change another project's networking, so it was not introduced here.
There is no env backup or recreate window.

The existing startup log contains exactly:

```text
On-call webhook not configured; host alerts disabled
```

The expected `Host prober not configured; host health stays unknown` line was **not found** in
the deployed container's retained log. Presence-only inspection nevertheless confirms that
`TENANT_SSH_HOST` is unset. No prober was configured. At **15:43:35 UTC**,
the existing service answered `/healthz` and `/readyz` with HTTP **200**.

### External down/recovery drill and secrets

`HOST_PROBE_TARGET` was set to the VM's documented public gateway TCP endpoint (port **8000**);
the VM's `docker port` output confirms that publication. `HOST_PROBE_WEBHOOK_URL` was read
from `/run/alertmanager-secrets/discord-webhook-url` inside `rpg-alertmanager`.
Each value flowed from SSH stdout directly to `gh secret set ... --repo Cuvara/rpg-mmo-server`
stdin. Neither value was written to a file or printed.
Secret update times were **15:27:38 UTC** and **15:27:44 UTC**, respectively.

The [wrapper](2026-12-23-alert-coverage/probe_wrapper.py) ran on the owner PC, outside the VM,
importing the unchanged branch `host_probe.py`. It instruments that script's original HTTP POST
with `wait=true` to read the Discord acknowledgement id. It retains only status/id, captures
stdout/stderr in memory, and checks the webhook, token, full target and address are absent
before emitting output. The delivery script itself was not edited.

At **15:37:06 UTC**, `ss` showed **0** listeners on the chosen high drill TCP port.
One external TCP attempt then timed out; no service or security-group rule was stopped/changed.
Recovery used the real gateway publication and succeeded on its first TCP attempt.
Both messages include `DRILL alert-vm` and identify the cloud test VM.
`HOST_PROBE_DRILL=false` was deliberate: this tests real down/recovery transitions with a drill
label, without sending an extra standalone `[DRILL]` message.

| Event | Probe UTC | Discord acceptance UTC | HTTP | Discord message id | Script exit |
|---|---|---|---:|---|---:|
| `[host-down]` | Not retained separately | 15:38:15.226 | 200 | `1584958255560531974` | 0 |
| `[host-recovered]` | 15:39:18 | 15:39:20.270 | 200 | `1584958528374710384` | 0 |

Discord acceptance timestamps are decoded from its returned message ids.
Exactly **2** messages were delivered: **1** down and **1** recovery.
The same state file was used; its final state is `up`, `last_notified=up`.
Both captured runs report **4/4** redaction assertions true.
The active local state file was deleted after copying a sanitized evidence snapshot.
Deviation: that temporary local state file was under the evidence directory rather than an OS temp
directory; it held no target or secret, was never supplied to the workflow, and has been removed.

The read-only AWS security-group discovery attempt returned `AuthFailure`.
Consequently this record does not claim a fresh security-group inventory or prove absence of an
ingress rule on the drill port. The down-by-construction evidence is the absent VM listener and
the observed external timeout. This worker created, edited and revoked **0** security-group rules.

### Burn-in and cleanup

The collector remained installed and enabled. The four newest captured sample timestamps were
**12:07:31**, **13:07:31**, **14:07:07**, **15:07:31 UTC**, all on December 22.
There were **135** samples; the largest of the four most recent inter-sample gaps was **3624 s**,
consistent with the hourly timer's jitter. The pre-hold sample at 14:07:07 and the in-hold
15:07:31 sample are both present. At 15:43:35, `LastTriggerUSec` was 15:07:30 and the next
trigger was 16:07:43, still in the future. No hourly run was missed during the hold.
This continuity observation is not a new verdict for the full R8 burn-in.

The inventory comparison covers id, state, start time, restart count and image for **31**
baseline containers, all unchanged, including the pre-existing exited containers.
The only addition is tenant-watch. No control-plane recreate occurred.

Removed: the VM drill archive, extracted shell files, hold helper and drill directory; active local
probe state; local archive and bytecode scratch. Kept: tenant-watch and its textfile volume, the two
repository secrets and the evidence snapshot. The task lead's temporary SSH ingress rule (TCP 22,
operator /32) was added at 13:59:36 UTC and revoked at 16:16:50 UTC on 2026-12-22 (CloudTrail
`AuthorizeSecurityGroupIngress` / `RevokeSecurityGroupIngress`); a describe afterwards returned 0
matching rules. One read-only VM inspection ran at 15:47:34 UTC after the hold was cleared (no mutation).
No env backup exists because no env edit was made.

The [gated-command ledger](2026-12-23-alert-coverage/gated-commands.md) lists every live command phase, including failed observations.

### Attempts and verification limits

Early read-only attempts failed on Windows/native-shell quoting before valid baseline/status output.
The minimal readiness archive initially lacked the sourced `secrets.sh`; the next attempt needed
`TENANT_ENVIRONMENTS_TSV` pointed at the real checkout. Both were corrected before the accepted checks.
The first DB query used an absent default role; the successful query uses the compose-declared
`hp` role and `hosting_platform` database. The LGTM image lacks `wget`, so the accepted Prometheus
queries use its existing `curl`. One heartbeat capture used a hyphenated filename; the final read
uses the actual `tenant_watch.prom` and succeeds. These failed observations did not mutate services.

The first wrapper secret fetch omitted the SSH user and exited before making a probe or Discord
request. Its log was replaced with the successful, redaction-checked run; the wrapper now suppresses
raw setup exception details. No failed attempt delivered a message.

Only artifact syntax checks were run in this implementation sub-session: **2 Python files** and
**7 JSON files**, **0 syntax/parse errors**. The accepted final command/output is in
[syntax-check.log](2026-12-23-alert-coverage/syntax-check.log).

**NOT_RUN:** `python -m pytest backend/deploy/tests/test_host_down_probe.py -q`.
The final dispatch instruction assigns test suites to the verify session and permits only syntax
checks here. The verify session must use the provided Python interpreter with
`RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`. No zero-test result is presented as a passing suite.

### Pending post-merge check and issue follow-up

**PENDING — after the PR merges to `develop`**, the default branch from which scheduled/dispatched
workflows run, the owner runs the workflow-dispatch human gate:

```sh
gh workflow run host-down-probe.yml --repo Cuvara/rpg-mmo-server -f drill=true
```

Record the run id, revision, UTC start/end, conclusion, probe summary, delivered standalone
`[DRILL]` message id/status, and the first subsequent scheduled run id/state-cache behavior.
This local drill has **no GitHub probe run id**. No workflow dispatch was attempted here.

Evidence for the task lead's comments on **#455** and **#579**: the two real-path Discord messages,
secret timestamps, zero-tenant host inventory, readiness output, watch startup, unchanged containers
and cleared hold are recorded above. This sub-session does not post issue comments or close issues;
the task lead owns those actions and the changelog/audit append outside these assigned paths.
Owner display confirmation of ClickUp R5 remains **owner-only and unverified**; if an issue depends on
that item it must remain open. HTTP 200/message ids prove Discord accepted the posts, not that a person
saw them.

Residual risks: scheduled execution remains pending post-merge; node-exporter does not yet collect
tenant-watch's textfile; the control-plane Alertmanager route remains unavailable and
`ONCALL_WEBHOOK_URL` is unset; the SSH host prober is unset; there is a single Discord channel with no
independent fallback; a gateway TCP success is not a gameplay/UDP health check; the host registry does
not discover unregistered hosts. Existing manual-stack `rpg-nakama` was already exited in the baseline
and was left unchanged, so this drill makes no claim that the whole game stack was healthy.
