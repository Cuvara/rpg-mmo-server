# Draft comment for #579 (verdict: KEEP OPEN)

Evidence update from the alert coverage drill on the cloud test VM, 2026-12-22 UTC.
Record: `backend/deploy/docs/drills/2026-12-23-alert-coverage.md`; the follow-up for gaps 1-3 is appended to `backend/deploy/docs/drills/2026-12-15-alert-webhook-coverage.md` (host down, gap 1 of "Gaps and follow-up items" in that file, is the part this drill touches; issue #579 item 4 is the audit as a whole).

**What is now proven**
- The three rules of this issue were drilled under load in #601 (merged `e37a046`). This drill adds nothing for them.
- Host-down path (audit gap 1): one `[host-down]` message, HTTP 200, id `1584958255560531974` (15:38:15 UTC), and one `[host-recovered]` message, HTTP 200, id `1584958528374710384` (15:39:20 UTC), through the real `host_probe.py` delivery path, labelled as a drill. Repository secrets `HOST_PROBE_TARGET` and `HOST_PROBE_WEBHOOK_URL` are set (names and update times only recorded).
- Tenant watch runs on the VM (gap 2); no additional tenant host exists (gap 3).

**Why this stays open.** The last comment on this issue says the owner visual check of the Discord messages remains (ClickUp R5). That check is owner-only and nothing here replaces it: HTTP 200 and message ids prove Discord accepted the posts, not that a person saw them. Remaining: owner display check, and the post-merge `host-down-probe.yml` dispatch (`-f drill=true`) and first scheduled run.
