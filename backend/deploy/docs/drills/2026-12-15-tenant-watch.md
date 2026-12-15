# Tenant watch live drill, 2026-12-15

## Expected observations (written before execution)

The authorized drill runs only a throwaway tenant `twd1215` and monitoring project
`tw-mon-1215` on EC2 `i-0e0b34428ab071e3c` (`16.178.84.194`, ap-southeast-2).
The source is a branch HEAD `git archive` in `/home/ubuntu/tw-drill`, separate
from the existing checkout. Both monitoring profiles are enabled; only lgtm,
Alertmanager, node-exporter and tenant-watch start. No Discord webhook is supplied.

The assertions in [run.py](2026-12-15-tenant-watch/run.py) expect:

- Provision and start publish exactly two target lines, game server `/status` and gateway `/metrics`.
- Both `rpg_tenant_probe_up` series equal 1 with the tenant label; no tenant alert exists.
- Stopping only the tenant game server produces pending then firing `TenantGameServerDown`, also received by the isolated Alertmanager. The gateway stays healthy.
- Restarting that container resolves the alert in both APIs and restores both probes.
- Intentional tenant stop removes the target and series; no alert appears during an 80-second observation window.
- Cleanup removes both throwaway projects, their volumes, the drill image and directory, the deploy hold, and the temporary SSH rule.
- All baseline container IDs, states, start times, restart counts and images remain identical, covering studio-hub, rpg-mmo-meta and rpg-mmo-test-cloud.

The shared deploy hold is set as gha-runner with umask 0027 at
`/var/lib/rpg-deploy-control/deploy-hold`; the legacy runner-home path is never
created. Monitoring host ports 33000–33005 bind loopback. No public service port
or tenant secret is added to monitoring configuration. Phase logs redact tenant
secret values and abort on a raw output match. UTC timestamps and latencies will
be recorded below after execution.

## First run: label conflict found and isolated resources purged

The first archived HEAD was `84631a1be9c6fc78e456bdf6084b8aeda5b1819f`.
All times in this record are UTC on **2026-12-14**; the filename uses the
operator's UTC+7 date. The shared hold began at 19:27:11.308338, with expiry
21:27:11Z and mode 0640. The last five develop CD runs were completed before
the baseline; latest was successful run `49363037744`, created 18:40:21Z.

Provision succeeded at 19:28:54.519 but did not create a target file. The original
prewritten assertion raised `FileNotFoundError`. The implementation explicitly
prints “tenant is watched once started”; the runner was adjusted to assert an
unwatched provision and an exact two-line target after start. No tenant lifecycle
code was changed by this worker. This detail is a deviation from the brief's
wording “provision/start registers” and prevents paging for a never-started tenant.

Start with `--build-plugin` completed at 19:29:40.568 in 11.715 seconds. The
0644 target file contained exactly:

```text
gameserver 20003 /status
gateway 20001 /metrics
```

Both textfile probes were 1, but the healthy API assertion could not pass:
the node scrape's `service=host` overwrote the metric's `service` label,
moving gameserver/gateway into `exported_service`. Neither tenant alert selector
could match. The evidence includes the [probe API response](2026-12-15-tenant-watch/failed-first-run/probe-label-conflict.json),
[textfile output](2026-12-15-tenant-watch/failed-first-run/probe-textfile.log),
[loaded rules](2026-12-15-tenant-watch/failed-first-run/rules.json) and
[assessment](2026-12-15-tenant-watch/failed-first-run/assessment.json).
The lead accepted this defect and arranged the `honor_labels: true` fix.
The outage step was not run on that HEAD because it could not produce a matching alert.

The first tenant was stopped at 19:31:44.028–19:31:46.807; isolated monitoring
was removed with its volumes at 19:31:46.808–19:31:57.273; deprovision finished
19:31:57.400. All three tenant volumes and the throwaway image were removed.
The waiting healthy process was explicitly cancelled at 19:32:13.632978
after diagnosis. At 19:32:24.339767 the scoped finalizer removed the remote
directory and evidence archive, checking **28/28 baseline containers unchanged**.
The hold and temporary SSH rule were retained for the immediate fixed-HEAD rerun.

## Reproduction and safety

Local transport is [control.py](2026-12-15-tenant-watch/control.py). It uses
`ssh`/`scp -i C:/Users/duycu/.ssh/oracle_a1` as ubuntu. `archive` transfers
`git archive HEAD` and the assertion runner into a new directory. Each VM command
has redacted output, UTC boundaries, monotonic duration, exit and secret-match
names in `phases.jsonl`. The runner parses only the throwaway tenant env as data;
it never sources or prints it. No existing stack env or Discord credential is read.

The first SSH attempt timed out; AWS credentials were available. The operator's
public IP `/32` was added as ingress rule `sgr-068d59b60fe6ab717` on
`sg-028ae3cac9bf9e296`, only for TCP 22. Addition is recorded in
[ssh-rule-added.json](2026-12-15-tenant-watch/ssh-rule-added.json). No other rule
was changed. The shared hold path was verified against repository variables;
`META_DEPLOY_ENABLED=true`. The first legacy-hold check encountered permission
denied before writing a hold; rerunning that check as gha-runner succeeded.
The existing checkout `/home/ubuntu/rpg-mmo-server` was never mutated.

Final directory deletion uses [finalize.py](2026-12-15-tenant-watch/finalize.py)
under sudo to handle Docker-created files. It validates the exact resolved
directory, refuses symlinks, checks that no throwaway containers, networks or
volumes remain, and compares every baseline container before deleting it.
It clears only a hold bearing this task ID, as gha-runner. No daemon-wide prune
is performed; build cache remains.

## Acceptance run: fixed HEAD

The second run uses a fresh archive of `1bba978c` (full source revision and
archive SHA-256 in [source.json](2026-12-15-tenant-watch/source.json)), including
`honor_labels: true` on the node job. The exact two-line target registered after
start. At **19:37:59.831**, both Prometheus probe values were **1**, with
`service=gameserver|gateway` and `tenant=twd1215`; neither API had a tenant alert.

All following timestamps are observed UTC times on December 14. Polls are two
seconds apart, so these measure detection at the API, rather than claiming the
exact instant of an internal transition. Prometheus reported pending `activeAt`
**19:38:41.647248523Z**. Alertmanager reported `startsAt`
**19:39:41.647Z** and `updatedAt` **19:39:41.650Z**.

| Event | Timestamp UTC |
|---|---|
| Stop request for tenant game-server container `347810ceb9c5` | 19:38:09.637 |
| Docker stop completed | 19:38:11.907 |
| `TenantGameServerDown` pending observed | 19:38:41.947 |
| `TenantGameServerDown` firing observed | 19:39:41.993 |
| Alertmanager active alert observed | 19:39:41.996 |
| Start request for the same container | 19:40:04.495 |
| Docker start completed | 19:40:04.768 |
| Prometheus tenant alert absent (resolved) | 19:40:26.817 |
| Alertmanager tenant alert absent (resolved) | 19:40:26.819 |
| Intentional tenant stop began | 19:40:46.838 |
| Intentional stop completed; target absent | 19:40:49.652 |
| Tenant series absent in Prometheus | 19:40:59.678 |

The alert carried `tenant=twd1215`, `service=gameserver`, `severity=critical` in
both APIs. Alertmanager selected the existing `discord` receiver. Its fingerprint
was `8d40fd4ab868851f`. No webhook was passed and no Discord delivery is claimed;
the acceptance check is Alertmanager receipt. No `TenantGatewayDown` alert
appeared during the game-server outage. After resolution, the runner asserted
that both probes were again 1. Raw alert labels, values and timestamps are in
[events.jsonl](2026-12-15-tenant-watch/events.jsonl).

Monitoring ran only `lgtm`, `alertmanager`, `node-exporter`, `tenant-watch` under
`tw-mon-1215`, with both `--profile monitoring --profile tenant-watch` and
`--no-deps`. Its `COMPOSE_NAME_PREFIX=tw-mon-1215`; `TENANT_WATCH_DIR` pointed to
the archive's own `tenant/watch`. Host ports were 33000 Grafana, 33001 Prometheus,
33002/33003 OTLP, 33004 Loki and 33005 Alertmanager, all on 127.0.0.1.

## Fire and resolve latencies

These are exact differences between the recorded observed timestamps; poll
resolution limits the inference about actual transition time. They use wall
timestamps from one VM clock. The rule's one-minute pending interval is unchanged.

| Boundary | Seconds |
|---|---:|
| Stop request → pending observed | 32.310 |
| Stop completed → pending observed | 30.040 |
| Stop request → firing observed | 92.356 |
| Stop completed → firing observed | 90.086 |
| Stop request → Alertmanager active alert observed | 92.359 |
| Start request → Prometheus resolved observed | 22.322 |
| Start completed → Prometheus resolved observed | 22.049 |
| Start request → Alertmanager resolved observed | 22.324 |
| Start completed → Alertmanager resolved observed | 22.051 |

## Final cleanup and isolation

Intentional stop removed the target and series. From 19:40:59.678 through
19:42:19.819, **40 observations over 80 seconds** asserted zero tenant series
and zero tenant alerts in both APIs, longer than the alert's one-minute hold.

| Cleanup phase | Start → end UTC | Seconds |
|---|---|---:|
| Isolated monitoring down, including volumes | 19:42:35.952 → 19:42:46.449 | 10.497 |
| Tenant deprovision | 19:42:46.449 → 19:42:46.529 | 0.080 |
| Purge three tenant volumes | 19:42:46.544 → 19:42:46.597 | 0.053 |
| Remove drill game-server image | 19:42:46.597 → 19:42:46.630 | 0.032 |
| Final resource checks and container snapshot | completed 19:42:47.350 | — |
| Remote directory/archive removal and hold cleared | completed 19:42:57.885759 | — |
| SSH rule revoke and AWS absence verification | 19:43:13.223555 → 19:43:17.273697 | 4.050142 |

All six final filtered listings were empty: containers, volumes and networks for
each throwaway project. The three retained tenant volumes were explicitly purged;
the monitoring `down --volumes` removed its three volumes. Finalizer confirmed
the remote directory and temporary evidence archive absent and the hold cleared.
It removed the hold only after checking this task ID, as gha-runner.
See [final-cleanup.json](2026-12-15-tenant-watch/final-cleanup.json).

The same SSH rule ID, **`sgr-068d59b60fe6ab717`**, appears in the add and revoke
responses. [ssh-rule-revoked.json](2026-12-15-tenant-watch/ssh-rule-revoked.json)
records successful revocation and an independent AWS rule listing confirming
absence. An initial local revoke attempt failed reading PowerShell's UTF-16
addition evidence, before invoking AWS; normalizing the evidence to UTF-8 fixed
the reader and the revoke then succeeded. No rule remains from this drill.

The original first-run baseline, acceptance baseline and final snapshot are
identical: **28/28 containers unchanged**, including IDs, images, states,
start times and restart counts. They cover `studio-hub`, `rpg-mmo-meta` and
`rpg-mmo-test-cloud`: respectively **5, 16 and 7 containers**. Compare [before.json](2026-12-15-tenant-watch/before.json),
[after.json](2026-12-15-tenant-watch/after.json) and the preserved first-run baseline.

## Validation and limitations

- Python syntax: `python -m py_compile` on `run.py`, `control.py`, `finalize.py`, with `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`; **3 files, 0 syntax errors**. Generated bytecode was removed.
- JSON evidence parse: **16 JSON documents and 66 JSONL records**, including both runs; **35 recorded subprocess phases**, **0 unexpected command exits**, **0 raw-output secret matches**. The first run's failed assertions and cancellation are explicitly recorded separately; successful subprocess exits do not imply that first run passed.
- `git diff --check`: **0 whitespace errors**. Only the assigned drill Markdown and evidence directory were changed by this worker; no stage, stash, commit, merge or push.
- **NOT_RUN:** `python -m unittest discover -s backend/deploy/tests -p 'test_*.py'`; the dispatch reserves suites for the verification session.
- **NOT_RUN by this worker:** `promtool check rules backend/deploy/monitoring/alerts.yaml`; the task lead's verification owns rule validation. This drill loads and exercises the real alert rule without changing its duration.
- Discord delivery is out of scope: no webhook was passed. Alertmanager receipt and subsequent absence are proven; no notification-delivery claim is made.
- A forced gateway outage was not requested in this subtask and was **NOT_RUN**. Both gateway healthy probes and absence of a gateway alert during the game-server failure are verified. Missing watcher, malformed target and negative registration cases belong to offline verification.
- The provision-to-start unwatched interval is documented above. Initial provision does not itself publish a target on either archived HEAD; start does. No alert is claimed for an intentionally stopped tenant.
- This is an availability drill, not a capacity, game-load, gameplay or persistence-recovery test. Partial isolated monitoring has unrelated missing-service targets; assertions select only tenant alerts. Docker build cache remains; no daemon-wide prune was authorized.
- The factory plugin reported installed 1.9.2 versus source 1.10.1; no plugin update or session restart occurred. The complete dispatch spec governed this work. The lead owns final verification, review and PR wording for #567 and the Fleet manager ownership half.
