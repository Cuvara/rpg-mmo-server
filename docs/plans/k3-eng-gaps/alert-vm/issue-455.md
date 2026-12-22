# Draft comment for #455 (verdict: KEEP OPEN)

Evidence update from the alert coverage drill on the cloud test VM, 2026-12-22 UTC.
Record: `backend/deploy/docs/drills/2026-12-23-alert-coverage.md` (evidence files in the directory of the same name).

**What is now proven**
- A notification reaches the receiver without anyone watching a dashboard. The external host-down probe script (`monitoring/host-probe/host_probe.py`), run from the owner PC outside the VM against a target that was down by construction (a closed drill port), delivered one `[host-down]` message to Discord: HTTP 200, message id `1584958255560531974`, accepted 15:38:15 UTC. Recovery delivered one `[host-recovered]` message: HTTP 200, id `1584958528374710384`, 15:39:20 UTC. Both were labelled as a drill; no duplicates.
- The Alertmanager `discord` receiver was already proven for the Prometheus rules on 2026-12-14 (`docs/drills/2026-12-14-alerting.md`).
- Tenant watch is running on the test VM; the host registry holds one host and no additional tenant host.

**Why this stays open.** The "Done when" (a deliberately broken service produces a notification within minutes) is met for the host-down path. The Work list is not complete when checked against `backend/deploy/monitoring/alerts.yaml` and `MONITORING.md`:
- No rule for **certificate expiry** (`MONITORING.md` and `ONCALL.md` say it is still unwired).
- No rule for **join failure rate**, and none for **KCP `dead_link` closes / `RcvbufErrors`** (the #449 signature): `alerts.yaml` has no match for join, `dead_link` or `Rcvbuf`.
- Not covered by this drill: a deliberately stopped game service on the manual stack (the burn-in stack was not touched by design).
- The GitHub-run workflow drill and first scheduled run of `host-down-probe.yml` are pending until the PR merges to `develop`.
- `ONCALL_WEBHOOK_URL` is unset (no private route from the control plane to Alertmanager) and the SSH host prober is unconfigured.
- Prometheus does not yet collect the tenant-watch textfile (node-exporter lacks the mount).
- A person seeing the Discord messages (ClickUp R5) is owner-only and unverified: HTTP 200 proves Discord accepted the post, not that anyone read it.

Remaining items to close #455: the three missing rules with runbook entries, the post-merge scheduled run, and the owner display check.
