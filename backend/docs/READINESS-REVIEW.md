# Readiness review K1 — go / no-go for the rental sprint (concierge pilot)

**Status: SIGNED, 2026-12-14 (owner: conditional go, see section 7).** ClickUp K1
(86ez0e6by, "Readiness review (go / no-go)"; acceptance: "review doc with go/no-go signed
by the owner"). Section 7 is the owner's signature block and is blank on purpose. This
document recommends. It decides nothing, changes no gate value or gate status, and runs
nothing. Every claim cites a file and section, a run id or an issue number. Where no
evidence exists the row says so (OPEN, "no evidence found at ...") instead of guessing.

> The K3 review (2026-12-22) for the public self-service launch is in [Part K3](#part-k3-readiness-review-for-the-public-self-service-launch) at the end of this file. This K1 text is unchanged.

**Rules of this review.**

1. **ADR-7: no unmeasured number, and no player-count ceiling.** A "last passing level" below
   bounds one container shape under synthetic bots (`READINESS-GATES.md` G1 "Status",
   `TIER-SIZING.md` header). It is never a capacity. A number without a run id or document
   beside it is not in this file.
2. **Documentary review only.** Nothing was run on a VM, in a cluster or in a bucket.
   Statements such as "the timer runs daily" are the state the cited document recorded on
   its date. They are not re-checked today.
3. **Verdict words.** PASS: the evidence meets the gate or item as written, for the scope named.
   CONDITIONAL: met for a narrower scope, or met with a named residual risk. FAIL: the sources
   show the item is not met or is broken. OPEN: no evidence, or the source says "not done".
4. **Owners.** A person is named only where a source names one. Otherwise the owner is a ClickUp
   or GitHub id, or "Project owner" for a decision. "Unassigned" means no source names an
   assignee. A task or issue that a source defines for the item is linked in the row; "unassigned"
   next to a link means that task or issue has no assignee, and "unassigned" with no link means
   no task or issue was found for the item.

## Scope: what is being reviewed

The rental sprint is Sprint 4, "Platform v1 + Hub rental", starting 2027-01-19
(`../hosting-platform/docs/rental-mvp-backlog.md`, header). The backlog's proposed MVP line
is a **concierge pilot**: pilot customers are onboarded by the owner, paid by hand-made
invoice or payment link, on the **full stack as `tenant.sh provision` creates it with the
engine's default game server image** (backlog sections 0 finding 6, 4 and 5 decision 4).
The question K1 answers: can that start, and on what conditions.

## Sources and refs read

| Source | Ref read |
|---|---|
| `rpg-mmo-server` (this worktree) | branch `docs/review/readiness-k1-k1-review`, base `develop` @ `520bd1cf` (a later local commit `a7fffaa2` only adds the link to this file and the changelog entry) |
| `../hosting-platform` | working copy `main` @ `034ad34`. The repository has no `develop` branch and no `origin/develop`; `docs/rental-mvp-backlog.md` is present in this ref and was read from the working copy |
| `../StudioHub` | working copy `main` @ `e31c48a` |
| GitHub issues | `gh issue list --state open --limit 100` in `Cuvara/rpg-mmo-server`, `Cuvara/hosting-platform`, `Cuvara/StudioHub`; `gh issue view` for #473, #544, #545, #546, #557, #560-#567, #455, #427, #445 and hosting-platform#6, StudioHub#15; read-only |
| ClickUp | K1 task 86ez0e6by (name, description, acceptance) only |
| CI state | `gh run list` for `cd.yml`, `nightly-remote-smoke.yml`, `restore-drill.yml`; read-only |

Full list of files, run ids and issues: Appendix B.

---

## 1. Summary verdict table

Gates use the ids of `READINESS-GATES.md` (G1-G7). The other rows use the K1 checklist items
(ClickUp K1 description: gates, security, alerting, backups and DR, isolation, Hub deploy,
integration-hosting) split as the K1 brief asks. Scope of every gate verdict: **the two
tiers the owner committed, Starter (1 map-server container, 25 players) and Plus (1
container, 50 players), with 300 enemies, on the one container shape measured**.

| # | Item | Verdict | Evidence | Residual risk | Owner of the open item |
|---|---|---|---|---|---|
| G1 | Server tick | CONDITIONAL (updated 2026-12-17, G1 A/B record) | Both thresholds pass 3/3 at 25 and 50 players: p99 0.99 ms (0.99-1.48) and 2.42 ms (2.40-2.44), 0 overruns (`i1-20261210-p025-r1..r3`, `p050-r1..r3`; I1 §8). **A/B and dedicated host, 2026-12-16:** on a server host with nothing else on it (`i-06c39713c4bc8202d`, idle host busy 2.0% against I1's 16.0-17.5%), 33 of 33 timed runs pass both thresholds and read 0 overruns in the window at 25, 50 and 100 players; current develop reads p99 0.93 / 2.22 / 4.59 ms (`g1ab-20261216-b-p025-r1..r3`, `b-p050-r1..r3`, `b-p100-r1..r3`). The pre-hooks image (`ffc164c8`), the hooks merge (`eea53a7b`) and current develop (`7723aa3f`), interleaved, three runs per level in one session, show **no difference beyond the noise band** at any level (`g1ab-20261216-a-p025-r1..r3`, `c-p025-r1..r3`, `a-p100-r1..r3`, `c-p100-r1..r3` and the rest of the matrix; `docs/measurements/2026-12-16-g1-ab.md` §7.1) | One container shape (1 vCPU / 256 MiB; one no-limit cell at 100 players reads p99 +27%, `g1ab-20261216-b-nocap-p100-r1..r3`), bots never attack; 8.33 ms threshold is an ASSUMPTION; two loaded containers on one host: first run on 2026-12-21: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading (`map_01` 3 overruns in one window, `q2co-20261221-s4-B-r1`; every other rule passed, no co-hosting effect counted, control formally not valid; `docs/measurements/2026-12-21-q2-cohost-load.md` section 10), so no passing cell. The 100-player drift vs D1 is **not the engine-hooks change**; by the record's rule it is credited to the I1 host's co-tenants, with its size and the other four bundled differences (host family, store and event path, generator host, day) unseparated, and D1 on the same shared host read 4.72 ms (record §7.4). Images built on a shared VM, B from cache; one time-localised excursion in five runs (record §4.2, §7.2) | Project owner (threshold decision); unassigned (multi-container run, other CPU shapes) |
| G2 | Downstream bandwidth | PASS at the committed mix only | 28.4 KiB/s = 29.0 KB/s at 25 players, 38.5 KiB/s = 39.4 KB/s at 50, 300 enemies, `< 50 KB/s` (`i1-20261210-p025`, `p050`, `r1..r3`). Owner decision 2026-12-14 commits only these mixes | 100 players and above fail on the same mix (58.3 KB/s at 100, `i1-20261210-p100`); accepted limit; no lever turned on | Project owner (accepted); ClickUp 86ez0ffwp (position quantization, not scheduled) |
| G3 | Snapshot delivery gap | OPEN | No server-side gap above 250 ms: bot interval max 85.4 ms (`soak-i3-cloudsoak-20261209T042551Z`), 196.6 ms over the internet (`soak-wan-i3-20261214T095017Z`). Rendered-client S09: `20261023T071851Z-S09-i9fl` FAILED (shared lab host), and `20261222T040831Z-S09-hnio` PASSED on the owner workstation in an announced window (attempt 6, below). Clean-host attempt 2026-12-17 BLOCKED, no run (`docs/measurements/2026-12-17-g3-clean-host.md`). Windows AWS client host 2026-12-20 BLOCKED: client-host-bound under WARP and every run INVALID by guard G5 on a host without AnyDesk (S01 `20261220T113919Z-S01-5mwi`, `-8fgj`, `-4fos`; `docs/measurements/2026-12-20-g3-win-soak.md` §9). Owner workstation 2026-12-20 BLOCKED at preflight P3 twice: a testlab guard defect (Orca worker-list rows have no `runId`), then, with the fix, ten retained abandoned Orca dispatches; no run (`docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9). Owner workstation 2026-12-21 attempt 3 (option C) BLOCKED at S04, no S09 run id: preflight P1-P7 all PASS with P3 measured; S01 `20261221T081852Z-S01-kmom` PASS; traced S01 `20261221T082108Z-S01-b98m` INCONCLUSIVE (harness, rpg-factory #178); S04 `20261221T082457Z-S04-agxo` PASS, `20261221T082714Z-S04-xivm` and `20261221T082929Z-S04-11st` FAIL on `combat` (1 and 2 enemies damaged against a threshold of 3; check sampling not proven, rpg-factory #177). The registered order stops at S04, so the one-hour S09 did not run (`docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.7; `READINESS-GATES.md` G3). Attempt 4 (2026-12-21) BLOCKED at preflight P6 by a harness defect (rpg-factory #181, fixed by PR #182), no run id (§9.8). **Attempt 6 (2026-12-22, rpg-factory `c706d263`, server `2daf9cc7`, player `4e5465cd` with hook C4, latest): every gate before S09 PASSED (C4 smoke `20261222T033429Z-S01-axsr`; S01 `20261222T034820Z-S01-6l5s`, traced `20261222T035016Z-S01-0ok1`; S04 `20261222T035257Z-S04-0z0z`, `20261222T035513Z-S04-iw3a`, `20261222T035735Z-S04-g86d`) and the one-hour S09 `20261222T040831Z-S09-hnio` PASSED (15 pass, 0 fail, 0 inconclusive), 0 gaps above 250 ms in any class, largest gap 221.1 ms, `cross_client_convergence` PASS, rule D4 met** (§9.10; `READINESS-GATES.md` G3). **The verdict stays OPEN: this is evidence for closing G3 and #473, and closing is an owner decision.** **Previous result, attempt 5 (2026-12-21, rpg-factory `c706d263`): every gate before S09 PASSED (S01 `20261221T185035Z-S01-48u6`, traced `20261221T185256Z-S01-xqbc`; S04 `20261221T185541Z-S04-pakw`, `20261221T185758Z-S04-3pyn`, `20261221T190019Z-S04-50jz`) and the one-hour S09 `20261221T191118Z-S09-see7` ran: INCONCLUSIVE (14 pass, 0 fail, 1 inconclusive), 0 gaps above 250 ms in any class, largest gap 220.1 ms, rule D4 not met** because `cross_client_convergence` has no reading (player without hook C4) (§9.9; `READINESS-GATES.md` G3) | #473 did not reproduce in the attempt 5 hour and is not closed; Go bots on a shared workstation are not the rendered-client gate. Clean-host S09 not run: the testlab needs Windows + WSL, the dedicated instance is Linux, 2 vCPU / 4 GiB, no GPU, and was not started. A GPU-less Windows instance cannot render 2-3 players (CPU 100 %, frames 0.4-2.3 s). Attempt 3 used the owner workstation in an announced window, not the separate clean host that #506 asks for; no snapshot gap above 102.8 ms appeared in its five short runs (context only, not an S09 reading), so #473 is neither reproduced nor shown not to reproduce at attempt 3. Attempt 5 used the same owner workstation, not the #506 clean host, and is one run: it shows no server-side delay (server stamps on time, 10 events of 100 ms or more arising after the server wrote), and four of its five largest events line up with the workstation's LAN-gateway ping spikes and the fifth, the 220.1 ms gap on client 0, is not explained by the ping (consistent with the path or local network, not an attribution). Attempt 6 is that repeat (hook C4 player build, new pre-registration, owner window). Attempt 6 used the same owner workstation in an announced `03:40Z 210min` window, **not the #506 clean host**, and is one hour and one run: #473 did not reproduce in it (largest gap 221.1 ms, server on time in all 8 events of 100 ms or more, four of the five events of 150 ms or more aligned with LAN-gateway ping spikes of 29-47 ms and the 221.1 ms gap on client 2 a single lost datagram with a 2 ms ping; consistent with the path or local network, not an attribution); the game server was recreated about 47 s before the scenario clock; three clients state no capacity (ADR-7). Closing G3 and #473 stays an owner decision | #473 (open, no assignee); #506 (provision a clean-host VPS, "Not started", needs owner cost authorization, no assignee); #507 (clean-host preflight and S01/S04, blocked on #506, no assignee); rpg-factory #177 (S04 `combat` check), #178 (trace fetch from the game server's tmpfs), #179 (16 MiB trace store fills in about 32 min); #177-#179 fixed by PR #180 and #181 by PR #182, all exercised in attempts 5 and 6 |
| G4 | Client frame time | OPEN | No evidence found at `READINESS-GATES.md` G4 beyond "synthetic device benchmark; connected-client mode is instrument-only" | No product frame target, no named reference device; client gate, not server | Project owner (device tier names); A4 OE-02 |
| G5 | Reconnect inside the hold | CONDITIONAL | Hold claim PASS on the Go-bot matrix: 169/169, 167/167, 165/165 clean rejoins, 200/200 each (`churn546-c1-abrupt-20261214T070730Z`, `churn546-c2-graceful-r2-20261214T075502Z`, `churn546-c3-abrupt-long-r2-20261214T080846Z`); graceful path 200/200 released (`churn544-c2-graceful-20261214T105959Z`); #545 fix PASS on 6 of 6 cells, 25-player simultaneous release, 150/150 burst players persisted exactly, 0 retries, 0 failed saves, 0 `53300`, peak 5 `gamestate` connections against the limit of 20 (`churn545-c0-r1-20261215T180049Z`, `churn545-c1-r1-20261215T181419Z`, `churn545-c2-r1-20261215T182805Z`, `churn545-c0-r2-20261215T184226Z`, `churn545-c1-r2-20261215T185555Z`, `churn545-c2-r2-20261215T190944Z`; `docs/measurements/2026-12-15-churn545-fix.md` §5, §7); same record: 1 of 200 held entity frozen at hp 0 came back respawned (`churn545-c2-r1-20261215T182805Z`, §6.2); DC1 extra cells 2026-12-22: 0 hp differences in 800 DC1 samples in these cells (1000 DC1 samples after 2026-12-14 with the 2026-12-21 run; and 0 in 200 DC0 in this session), 0 damage during hold in all five cells, DAMAGE events 11423-12289 per cell (`g5-dc1-cells-dc0-20261222T181023Z` control, `g5-dc1-cells-dc1a-20261222T182408Z`, `g5-dc1-cells-dc1b-20261222T183754Z`, `g5-dc1-cells-dc1c-20261222T185146Z`, `g5-dc1-cells-dc1d-20261222T190548Z`; `docs/measurements/2026-12-22-g5-dc1-cells.md` section 6): the 2026-12-14 miss was not reproduced in 5 of 5 DC1 runs after 2026-12-14 (1000 samples), rule-of-three bound 0.30 % against the 2026-12-14 point rate 0.50 %, and `00020` stays unattributed. Earlier, DC1 hp-miss re-run 2026-12-21: 0 hp differences in 400 samples, 0 damage during hold, 11543/11845 DAMAGE events observed (`g5-dc1-rerun-dc0-20261221T035158Z`, `g5-dc1-rerun-dc1-20261221T040552Z`; `docs/measurements/2026-12-21-g5-dc1-rerun.md`); the 2026-12-14 miss was not reproduced in one run per cell (0 hp differences in 400 samples, 2026-12-21 re-run) and remains unattributed; the leading hypothesis is (a) post-resume combat from timing and code (docs/plans/g5-hp-miss/attribution.md), with no restore defect shown. Run lead decision (2026-12-21, history): leave it as NOT REPRODUCED and open, and schedule 3-5 extra DC1 cells in a later VM window (the 2026-12-14 miss rate was about 1 in 200 samples); do not run them now. Done 2026-12-22: 4 extra DC1 cells plus a DC0 control ran, 0 hp differences. | Unity rendered-client churn run pre-registered, not run (`docs/measurements/2026-12-21-g5-unity-churn-prereg.md`, owner-PC window with the G3 soak); WAN, dungeon holds, map transfer not covered; #545 retry path not exercised (no save failed), bursts above 25 and more than two map servers not measured | Unassigned (Unity-client and downlink cells; no task found) |
| G6 | Session lifecycle latency | PASS (auth gate, on the AWS test stack) at the PR #606 baseline; NOT DECIDED after E4 (#612 open) | Post-E4 re-reading `docs/measurements/2026-12-16-alloc-g6.md`, develop `69675c00`: eight valid 25/50-player cells pass, server auth p99 0.99-4.92 ms, 660 of 660 `ok` observations at or under 5 ms; every 100-player attempt admitted 50 of 100, so those cells are INVALID ([#612](https://github.com/Cuvara/rpg-mmo-server/issues/612)); run ids `ag6-{ramp,churn}-p{25,50,100}-r{1,2}-*`. Baseline: `docs/measurements/2026-12-16-g6-gateway-leg.md`, 2026-12-15, develop `882c8a51`, TLS on, pre-signed tokens: gateway auth p99 3.67-4.91 ms in all twelve valid cells (login ramp and churn at 25, 50, 100 players, two repeats), 1 539 of 1 539 `ok` observations at or under 10 ms, 0 non-`ok`; run ids `g6-ramp-p{25,50,100}-r{1,2}-*`, `g6-churn-p{25,50,100}-r{1,2}-*` | Not covered: Nakama login (`-auth nakama`), limiter-on path with many source addresses (the default limiter refused 15 of 25 logins from one address), WAN path, Unity client login, more than 100 players; enter-world and join have no target | None for the auth gate. Open readings are listed in `READINESS-GATES.md` G6 |
| G7 | Memory per pod | PASS for `map_01` | Working set 76 MiB at 25 players, 84 at 50, 162 at 200, against 256 MiB, never OOM-killed (`i1-20261210-p025`..`p200`, TIER-SIZING §1.4) | Second map server idles at 178-182 MiB of 256 MiB (#557), unexplained; gateway, Nakama, Postgres, Redis never measured under load | #557 |
| S1 | Secure defaults | CONDITIONAL | Provisioner generates fresh random secrets and refuses template defaults (`tenant/provision-tenant.sh` secret list and default check); runtime hardening in compose (`SECURITY.md`) | Compose default `GAMESERVER_SEALED=off`; `.env.example` ships `NAKAMA_CONSOLE_PASSWORD=password`; hardening measured on Docker Desktop, not a Linux VPS | #564 (TLS); unassigned (sealed default) |
| S2 | Sealed gameplay transport | CONDITIONAL | Sealed `require` verified on the test stack: A5, A6 reruns (`20261210T075635Z-A5-tls`), nightly smoke, load and churn runs; L12 tenant ran `require` with `sealed=true` | Off by default; a tenant is sealed only if the operator sets it in its env file | Unassigned (make `require` the tenant default; no task found) |
| S3 | TLS | FAIL for tenant stacks, PASS on the cloud test stack | Tenant stacks cannot run gateway or Nakama TLS (#564; `tenant/lib.sh` never adds `docker-compose.tls.yml`). Test stack: TLS and pinning proven (`RUNBOOK-CLOUD-VM.md` §13, A5 reruns) | A pilot tenant's gateway hop is plain TCP and Nakama plain HTTP; the sealed session protects the gameplay hop only. ADR-22 decision 8: the sealed model "does not ship until the gateway hop is also confidential"; ADR-25 §3: a server key delivered over a plaintext gateway hop cannot authenticate the server, so `server_identity_verified=false`. **Launch blocker (condition 2)** | #564 |
| S4 | Secrets handling | CONDITIONAL | Env file holds every secret in plain text, mode 600; no vault, rotation or encryption at rest (`TENANTS.md` Limitations; ADR 0001 §4). No secret value found in the I1, #544 or DR records | Host compromise reads every tenant's secrets; age identity single-copy (O3) | Project owner (ADR 0001 decision) |
| S5 | Exposed ports (#560) | FAIL | `docker-compose.yml` publishes Postgres, Redis, Nakama console and metrics on all interfaces; only the provider security group keeps them private; `ufw` does not protect published Docker ports (#560; `RUNBOOK-CLOUD-VM.md` §5) | Every tenant publishes 11 ports on the host (`TENANTS.md` Limitations); no preflight check for non-loopback internal ports | #560 |
| S6 | Tenant isolation | Condition 9 CLOSED for harness path (r4, 2026-12-15); density bracketed on one host shape (2026-12-16 UTC), the tenants-per-host number stays OPEN (D3) | run `iso-r4-20261215-r1` (`drills/2026-12-15-isolation-r4.md`): all 24 persistent in-container B latency checks PASS in six phases (Postgres inner p95 max 0.177 ms, Redis 0.133 ms), the 10 exec-probe FAILs remain and the exec-only controls rise with them; 16 cross-tenant probes PASS. Density, Starter stacks on one dedicated `c7i-flex.large` (2 vCPU / 3 812 MiB): **6 loaded last pass / 7 first fail (tick)** and **9 idle last pass / 10 first fail (Docker address pool at tenant start)**, runs `dens-20261217-n01-p025-r1..r3` ... `n07-p025-r1` and `n01-idle` ... `n09-idle` (`measurements/2026-12-17-tenant-density.md` §14); a bracket on one shape, not a capacity (ADR-7), no isolation verdict | r4 note: the stated closing rule is met, so condition 9 can be CLOSED for the harness path (see 6.1); the inner bounds are floor-dominated, B was idle, the CPU-limit arm was not run and the tenant scripts expose no I/O limit. The earlier r3 state (OPEN, live drill FAIL) is in 3.6. | ClickUp J1 (unassigned); owner (D3) |
| S7 | Least privilege for customer code (L11) | CONDITIONAL | Container controls set and checked: user 65532, read-only root, `cap_drop ALL`, `no-new-privileges`, pids 256 (`SECURITY.md`); static scan `builder/sgl-scan` (ADR 0002 §3 step 3) | Not a sandbox (ADR 0002 §7); internet egress not blocked; DB login not split (Follow-up 13); CI `sgl-scan` skipped for a missing secret (L12 drill §2 step 1). Not exercised by a default-image pilot | Unassigned (ADR 0002 Follow-ups 13, 14) |
| O1 | Alerting fires, once per rule | CONDITIONAL (updated 2026-12-14, alerting drill) | All 13 rules fired or covered once on the cloud test VM manual stack (`rpg-mmo-meta`), each with trigger, fire, Discord and resolve times (`deploy/docs/drills/2026-12-14-alerting.md` §2.1). 7 fired at the production threshold, 4 with a lowered threshold (drill override), and 2 (reward path) only as synthetic alerts. Discord accepted 28 of 28 notifications (13 firing, 15 resolved; `alertmanager_notifications_total{integration="discord"}` 52 to 80, 0 failed). `info` routed to `null`, no Discord request | Display in the channel not yet confirmed by the owner (drill §2.3). Reward-path rules and the 5% tick-overrun threshold unproven until a drill under load (#579). `GatewayRedisUnreachable` pages falsely on compose and kept paging for 4 days (#578). `map02` not scraped (#580). CD stack runs no monitoring; tenant stacks run no Prometheus (#567; v0 watch added 2026-12-15, see the note under section 6.1 condition 5) | Project owner (Discord display check); #578; #579; #580; #567; #455 (open, stale text) |
| O2 | Off-host encrypted backups | CONDITIONAL | Daily timer wrote complete sets since 2026-12-08T16:34Z on the test VM (`DISASTER-RECOVERY.md` "Off-host backups") | Scripts do not know about tenants (`TENANTS.md` Limitations); one age recipient, one identity copy; one bucket, no second copy | ClickUp E10 10.5 (backlog); Project owner (key custody) |
| O3 | DR drill (RTO / RPO) | PASS for the test-VM stack, not for a tenant | RTO 8 min 08 s vs target 4 h, RPO 14 min 47 s vs target 26 h, counts and md5 equal (`drills/2026-12-09-dr-drill.md` §2.3, §2.4) | About 85 KB of data; restored a stack, not a tenant backup (ADR 0001 §5 wants a tenant backup restored on another host); identity on one machine | ClickUp E10 10.6 (backlog) |
| O4 | Release and rollback drills | CONDITIONAL | Server image release 224 s, rollback 4.5 s, roll-forward 4.3 s, each followed by a passing sealed smoke (`drills/2026-12-10-release-rollback.md` §2). Tenant deploy rollback worked in L12 (4.68 s deliberate). Migration release drill 2026-12-16 (UTC 2026-12-15): additive drill-only migration 005 released (game-state schema 4 to 5), previous image rolled back against schema 5, then rolled forward; each followed by a passing sealed smoke (10 passed, 0 failed, 0 skipped, four smokes 40/0/0), the previous image saved and reloaded a player row, VM restored and hold cleared (`drills/2026-12-16-migration-release.md` §2, §3). Client revert dry run: the latest SGL pin bump reverted cleanly in an isolated clone and all three package-pin checks passed (`drills/2026-12-16-client-revert-rollback.md`) | Migration drill used a throwaway additive migration on locally built images, not a registry-pinned image or the CD stack; no existing migration is backward incompatible, but 003 needs an XP reconciliation after an old image writes `character_state.xp`; the previous image logs no warning for an unknown newer schema row (`NullLogger`). Client revert: Unity compile, EditMode tests and CI are NOT_RUN, and a revert of Netcode/DOTS API adoption is not drilled; release stopped Nakama for about 3.7 min (2026-12-10) | Project owner (client revert Unity compile/CI step, `drills/2026-12-16-client-revert-rollback.md` "CI and Unity: NOT_RUN") |
| O5 | Automatic CD with the measurement hold | CONDITIONAL | `cd.yml` deploys `develop` to the test VM; `deploy-hold` job and `deploy-hold.sh` exist (`CICD.md` "test-cloud"; `measurements/README.md`). Latest run `49283697280` success | No required reviewer on `test-cloud` since 2026-12-14, so the hold is the only guard; three failed runs the same day (`49280483854`, `49278384596`, `49273591079`); CD never deploys a tenant | Project owner (reviewer decision, recorded) |
| O6 | Nightly remote smoke | PASS | Scheduled runs succeeded on 2026-12-11, -12, -13, -14 (`48774350918`, `48970867124`, `49094005619`, `49260087180`) | `--skip-db`, test stack only, no tenant; scheduled runs start about 11-14 h after the 22:17 UTC cron time (unexplained) | n/a |
| O7 | Seven-day burn-in of the manual stack (R8) | **FAIL over 168 h on R2** (addendum 2026-12-24); the shortened 97 h window passed and that PASS stands for its 97 h only | `burnin-20261217`, record `docs/measurements/2026-12-17-burn-in.md` section 9.10, START `2026-12-17T02:02:40Z`, END `2026-12-24T02:02:40Z`. Analyzer over 168 h, exit 1: R1 PASS 7 of 7 scheduled smoke runs (`49959041819`, `50201514212`, `50424155032`, `50562177559`, `50706366730`, `50962115054`, `51227004721`), 0 bad; **R2 FAIL: 5 unplanned of 110 in-scope events** (105 planned, each with a succeeded `Deploy manual rpg-mmo-meta` job): two `rpg-gameserver` restarts by measurement lanes (2026-12-21T04:05:21Z, 12-22T19:05:16Z), `rpg-tenant-scrape` appeared (12-23T04:42:26Z), `rpg-tenant-watch` crashed in the disk-full incident (12-23T17:00:39Z) and `rpg-lgtm` was restarted to recover Prometheus (12-24T00:01:33Z); R3 PASS 168 of 169 slots (99.41%); R4 PASS 7 completions, longest interval 24.04 h; R5 PASS (spot-check of phase 2, 11 of 11). The shortened window (`--cut`, 97 h) was PASS for R1 to R5 with 22 planned events | The seven-day claim is **not met** (R2). The stack itself held (Postgres, Redis, exporters did not restart; no OOM, no reboot); the unplanned events are other lanes' work on the shared VM and the disk-full incident (root disk 0 B free at about 2026-12-23T17:02Z, Prometheus down about 7 h, alert data lost). The first addendum run printed a false R2 PASS because GitHub had stretched `updatedAt` of 89 old CD runs; the analyzer was fixed and the verdict is FAIL. `rpg-tenant-watch` is still down. One shared VM, no tenant. No availability percentage and no RTO follow from it (see 4.7) | Run lead (uninstall of the collector, not done; decide a rerun on a host without other lanes or with declared windows) |
| P1 | Sell Starter (1x25) | CONDITIONAL | `TIER-SIZING.md` §4.2 "fully covered" for G1, G2, G7 | Rides on every CONDITIONAL and FAIL above; G3 open | Project owner |
| P2 | Sell Plus (1x50) | CONDITIONAL | Owner decision 2026-12-14; G1 and G2 pass at 50 (`i1-20261210-p050-r1..r3`) | G1 margin to the last pass is a factor of 2, not 4 (TIER-SIZING §4.1 item 5); the 8.33 ms gate is an ASSUMPTION | Project owner |
| P3 | Sell Standard (2x25) | FAIL | Provisionable since #566 (TIER-SIZING §4.2.1; issue #566 still open); #557 cause measured and fixed, issue closed 2026-12-15; **two loaded containers on one host: run 2026-12-21 FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading** (`map_01` 3 tick overruns in one 60 s window, `q2co-20261221-s4-B-r1`; other rules passed on both containers in `q2co-20261221-s4-B-r1..r3`; no co-hosting effect counted; control formally not valid; TIER-SIZING §3.2 run 2, record section 10) | Owner decision 2026-12-14 accepts the risk but says Standard waits for the run (TIER-SIZING §4.3). The run has not passed; the host read about 71% busy with no player (`q2co-20261221-s4-c0-r1`), not separated from the samplers | #566 |
| P4 | Self-service sign-up and billing | FAIL (not built, out of the MVP line) | Backlog §4 "below the line": E6 6.3-6.7, E7 all | Concierge only | Project owner (backlog decision 7) |
| P5 | Hub deploy of customer logic | FAIL | No server implements builds, releases or rollback (hosting-platform#6); the VM Hub has no hosting integration (StudioHub#15); L12 acceptance NOT MET (`drills/2026-12-14-sgl-e2e-l12.md`) | The L12b re-run (2026-12-17, `deploy/docs/drills/2026-12-17-sgl-e2e-l12b.md`) confirmed the block: the Hub leg is BLOCKED at the gate (no handler or executor path for `createBuild`, `createRelease`, `rollbackRelease` at hosting-platform `7dfd9ea`, `index.ts:460`, `executor.ts:157`). It did not unblock this (Appendix A item 1); P5 stays FAIL. The L12 probe-attribution and phase-timing caveats are closed by L12b | hosting-platform#6, StudioHub#15 |
| P6 | Integration-hosting | FAIL | "Verified against the module's fake hosting platform only" (`StudioHub/docs/guides/hosting-game-logic.md`) | No real platform to point it at | hosting-platform#6, StudioHub#15 |

---

## 2. Gate sections

### G1. Server tick — CONDITIONAL

**Gate:** base-tick p99 `<` budget fraction of `1 / SIM_CRITICAL_HZ` (16.67 ms at 60 Hz) and
zero sustained overruns (`READINESS-GATES.md` G1). The 8.33 ms half-budget threshold is the A4
OE-01 proposal and an ASSUMPTION (G1 "Source").

**Evidence, committed cells** (load run I1, `develop@7f3ded9`, generator on its own host,
sealed, Protobuf, `cluster` movement, 300 enemies, 1 vCPU / 256 MiB container, three runs per
level, 60 s window; `docs/measurements/2026-12-10-load-i1.md` §8):

| Tier cell | Run ids | Base-tick p99, median (range) | Overruns in the window | 8.33 ms | 16.67 ms |
|---|---|---|---|---|---|
| Starter, 25 players | `i1-20261210-p025-r1..r3` | 0.99 ms (0.99-1.48) | 0, 0, 0 | PASS 3/3 | PASS 3/3 |
| Plus, 50 players | `i1-20261210-p050-r1..r3` | 2.42 ms (2.40-2.44) | 0, 0, 0 | PASS 3/3 | PASS 3/3 |

Container CPU median 7.6% of quota at 25 and 14.6% at 50; no throttling at 25 (TIER-SIZING
§1.4, §4.1 item 2). The overrun counter is proven live (non-zero from the 100-player level up),
so the zeros are results (I1 §3.5, §8). Controls `i1-20261210-c0-idle-r1` and `-r2` read every
tick in the first bucket (`<= 0.5 ms`) at 60.00 Hz. The generator was not the bottleneck
(median CPU at most 53% of 2 vCPU, steal at most 1%; I1 §4, §7.1). The drift check failed on
`load1` only (+0.60 against a bound of +-0.3) and the record attributes it to the lag of that
average (I1 §5.1). Earlier D1 (one run per level) agrees at the same levels (`d1-20261209-r2-p025`
0.95 ms, `d1-20261209-r2-p050` 2.19 ms; `READINESS-GATES.md` G1).

**Update 2026-12-17: A/B of the images and a dedicated server host**
(`docs/measurements/2026-12-16-g1-ab.md`, results `backend/loadtest/results/2026-12-16-g1-ab-0bce2f3/`;
condition 13 in 6.1). Pre-registered before the first run. Server on `i-06c39713c4bc8202d`
(`c7i-flex.large`, nothing else running; instance running 15:52:37Z to 17:25:47Z, then stopped),
generator on the shared test VM, one container (1 vCPU / 256 MiB), sealed, `cluster` mix, 300 enemies,
in-memory store, three images built from the same Dockerfile: A `ffc164c8` (before the engine hooks),
C `eea53a7b` (the hooks merge), B `7723aa3f` (develop). Median (min-max) of three valid runs; every run
passes both thresholds with 0 overruns in the window:

| Level | Run ids (prefix `g1ab-20261216-`) | A p99 (ms) | C p99 (ms) | B p99 (ms) | I1 p99 (ms) |
|---|---|---|---|---|---|
| 25 players | `a-p025`, `c-p025`, `b-p025`, `r1..r3` | 0.93 (0.92-0.94) | 0.95 (0.93-0.96) | 0.93 (0.93-0.94) | 0.99 (0.99-1.48) |
| 50 players | `a-p050`, `c-p050`, `b-p050`, `r1..r3` | 2.22 (2.20-2.27) | 2.24 (2.16-2.25) | 2.22 (2.19-2.27) | 2.42 (2.40-2.44) |
| 100 players | `a-p100`, `c-p100`, `b-p100`, `r1..r3` | 4.95 (4.73-5.54) | 4.75 (4.53-4.83) | 4.59 (4.45-4.60) | 7.36 (6.57-7.90) |

- **A/B:** none of 45 comparisons (p99, tick mean, container CPU, downstream, working set; A to C,
  C to B, A to B; three levels) counts under the record's rule (ranges disjoint and a difference above the
  band). The 100-player difference A to B (-7.2% p99, -6.6% mean) is below its bands and is partly an
  order artefact (record §7.2).
- **Dedicated host:** idle control host busy 2.0% (`g1ab-20261216-c0-idle-r1`, `-r2`; I1: 16.0-17.5%).
  At 25 and 50 players the readings equal I1's within the bands; at 100 players p99 is 2.8 ms (38%)
  lower than I1 and the whole I1 range sits above C and B.
- **Attribution of the 100-player change** (record §7.4, rule 5): not the engine-hooks change and not
  the later develop changes; the rule credits the co-tenants of the I1 host. Five things differ between
  I1 and this record at once, D1 ran on the same shared host and read 4.72 ms, so the share of the
  co-tenants is **not** measured.
- **No CPU limit** (100 players, `g1ab-20261216-b-nocap-p100-r1..r3` against `b-p100-r4..r6`): p99 +27% and
  container CPU +6.8 points, the opposite of the pre-registered expectation; the capped container was
  throttled in 1 of 1 724 periods.

**Why CONDITIONAL and not PASS:**

- The cells bound **one container shape** (1 vCPU / 256 MiB; the one no-limit cell is one level of one
  shape) under bots that never attack (I1 §9; TIER-SIZING §5.4; record §8). They are not a capacity (ADR-7),
  and the dedicated host reached no failing level, so it has no bracket of its own.
- The 8.33 ms threshold is an ASSUMPTION. At 50 players the margin to the last passing level
  is a factor of 2 (TIER-SIZING §4.1 item 5, §4.2 Plus). The highest p99 of the 33 dedicated-host
  runs is 6.33 ms (`g1ab-20261216-b-nocap-p100-r3`).
- The 100-player p99 moved from 4.72 ms (`d1-20261209-r2-p100`) to 7.36 ms
  (`i1-20261210-p100-r1..r3`). The A/B removes the code as the cause; the co-tenant share and the
  other bundled differences remain unseparated (TIER-SIZING §5.1; record §7.4). The tail at the upper
  cells is still not stable across hosts and days.
- Two loaded map-server containers **inside one stack** (the Standard shape): one run, **FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading**
  on 2026-12-21 (`map_01` 3 tick overruns in one 60 s window, `q2co-20261221-s4-B-r1`; every other
  rule passed in `q2co-20261221-s4-B-r1..r3`; no co-hosting effect counted; control formally not
  valid; host about 71% busy with no player, `q2co-20261221-s4-c0-r1`; record
  `2026-12-21-q2-cohost-load.md` section 10), so no passing cell exists (TIER-SIZING §3.2). Tenants per host is **measured for one shape only**: Starter stacks on
  one dedicated `c7i-flex.large` (2 vCPU / 3 812 MiB) bracket at **6 loaded last pass / 7 first
  fail (tick)** and **9 idle last pass / 10 first fail (Docker address pool at tenant start)**
  (`dens-20261217-n01-p025-r1..r3` ... `n06-p025-r1..r3`, stop run `dens-20261217-n07-p025-r1`,
  `n01-idle` ... `n09-idle`; density record §14; TIER-SIZING §3.3). Limits: received-snapshot
  ratio unavailable, N=0 CPU control contaminated, no drift run (`c0post` NOT RUN), 60 s
  synthetic windows, bots that never attack. It is not a capacity (ADR-7). No other VM size or
  CPU quota was run; the 4/8/16/32 GiB figures in TIER-SIZING §3.3 are linear ESTIMATES, not
  measured.

**To close:** a multi-container sweep (TIER-SIZING §3.2 runs 2-4), other container CPU shapes, real
combat load, and a decision on the 8.33 ms threshold (`READINESS-GATES.md` §3, G1 row). The A/B of the
two images and the dedicated host without co-tenants are done (condition 13, CLOSED).

### G2. Per-client downstream bandwidth — PASS at the committed mix only

**Gate:** `< 50 KB/s` per client at the declared entity mix. Owner decisions of 2026-12-14
(`READINESS-GATES.md` G2 "Owner decision", "Owner decision (tiers)"): the commitment is 25
players + 300 enemies, widened to 50 players + 300 enemies per map server.

| Cell | Run ids | Median per client (range) | KB/s | Verdict |
|---|---|---|---|---|
| 25 players + 300 enemies | `i1-20261210-p025-r1..r3` | 28.4 KiB/s (28.3-29.2) | 29.0 | PASS |
| 50 players + 300 enemies | `i1-20261210-p050-r1..r3` | 38.5 KiB/s (36.4-39.2) | 39.4 | PASS |

Shed was 0.87-3.55% of gathered updates at every level (I1 §5.2), so the pass is not a shed
artefact. The D1 readings agree within 5% (`d1-20261209-r2-p025` 29.7 KiB/s, `d1-20261209-r2-p050`
36.8). Units: loadtest prints KiB/s, the gate is written KB/s (1 KiB/s = 1.024 KB/s).

**Not committed, accepted limit:** 100 players and above on the same mix fail, 58.3 KB/s at 100
and 91.3 at 200 (`i1-20261210-p100`, `p200`; D1 `d1-20261209-r2-p100` 57.6 KiB/s,
`d1-20261209-r2-p200` 93.5 KiB/s). Levers were priced in I2 (`docs/measurements/2026-12-09-bandwidth-i2.md`,
`bwi2-<arm>-<movement>-02`); the owner turned none on and chose position quantization as the
long-term lever (ClickUp 86ez0ffwp, not scheduled). A variant that passes only by shedding
(`cap3300`, 48.7 KiB/s with 45.6-61.7% of mentions shed) is not accepted (I2).

### G3. Snapshot delivery gap — OPEN

**Gate:** no gap above the testlab thresholds (250 ms cadence, 200 ms update gap; policy,
unvalidated; `READINESS-GATES.md` G3).

**Evidence:**

| Reading | Run id | Result | Path |
|---|---|---|---|
| I3 server-side soak, 3600 s, 10 sealed Go bots, trace on | `soak-i3-cloudsoak-20261209T042551Z`, control `soak-i3-cloudctrl-20261209T041457Z` | Bot interval max 85.4 ms; server handed interval p99 67.8 ms; 0 retransmits | In-VPC, not a WAN path (I3 §3.4, §7) |
| I3-WAN, 3600 s, same bots, public internet, RTT about 141 ms | `soak-wan-i3-20261214T095017Z` | Bot interval p99 70.4 ms, max 196.6 ms; 5 shared ACK-side stalls of 102-195 ms; retransmits 0.087% of segments | One workstation in Vietnam to the Sydney server (`measurements/2026-12-14-soak-wan-i3.md` §5, §6.3) |
| Rendered-client S09, 3600 s, shared host | `20261023T071851Z-S09-i9fl` | FAILED four assertions from one 4695 ms freeze attributed to AnyDesk startup | Lab host (`READINESS-GATES.md` G3) |
| Rendered-client S09 attempt 5, 3600 s, 3 clients, owner workstation (2026-12-21) | `20261221T191118Z-S09-see7` | INCONCLUSIVE (14 pass, 0 fail, 1 inconclusive, 2 info); 0 gaps above 250 ms, largest 220.1 ms; `cross_client_convergence` has no `render_tick` (player without hook C4), so rule D4 not met | `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.9; raw `loadtest/results/2026-12-21-g3-owc5-5a4eea2/` |
| Rendered-client S09 attempt 6, 3600 s, 3 clients, owner workstation (2026-12-22, hook C4 player) | `20261222T040831Z-S09-hnio` | **PASS** (15 pass, 0 fail, 0 inconclusive, 2 info, exit 0); rule D4 met; 0 gaps above 250 ms in every class and scope, largest 221.1 ms (client 2); `cross_client_convergence` PASS (103 605 439 pairs, p95 0.0037 against 0.35, max 0.8877 against 1.0); #473 did not reproduce in this hour | `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.10.1, §9.10.5, §9.10.6; raw `loadtest/results/2026-12-22-g3-owc6-2daf9cc/` |

**Verdict reasoning:** neither server-side soak reproduced #473 (gaps up to 1.2 s) and neither
saw a gap above the 250 ms gate value. Neither is the gate: G3 asks for a one-hour rendered-client
S09. The WAN record states "G3 is not closed" (§7). The server's hand-over and send stamps were on
time throughout both soaks. Attempt 6 is the rendered-client S09 that G3 asks for: run
`20261222T040831Z-S09-hnio` PASSED (15 pass, 0 fail, 0 inconclusive, 2 info), pass rule D4 is
met (harness PASS, 0 gaps above 250 ms, 0 host-guard events, `cross_client_convergence` PASS with
p95 0.0037 and max 0.8877; the attempt 5 INCONCLUSIVE of `20261221T191118Z-S09-see7` was the missing
hook C4 and is resolved), and #473 did not reproduce in that hour (record §9.10.1, §9.10.5,
§9.10.6). The record names this PASS as evidence for closing G3 and #473; it does not close
either. **Closing stays the owner's decision, and the G3 heading stays OPEN until the owner decides.**
The host was the owner workstation in an announced `03:40Z 210min` window, **not the separate clean
host that #506 tracks**: the "clean quiet host" wording of the gate is met on this path only, and
the PASS is one hour and one run, not a replication, with three clients and no capacity claim
(ADR-7). The 8 events of 100 ms or more (largest 221.1 ms) all had the server writing the bounding
snapshots on time; the delay arose after the server wrote, and is consistent with the path or local
network, not an attribution (§9.10.6).

**Residual risk for a pilot:** a customer's player on a consumer ISP could see ACK-side stalls
whose location is not established (one 221.1 ms lost-datagram gap in attempt 6, ACK-side events
of 150 ms or more aligned with LAN-gateway ping spikes). **Owner of the closing decision:** the
project owner (G3 and #473; #473 is open, no assignee). Whether a separate clean host is still
needed before closing is part of that decision; it is tracked by #506 (provision a dedicated VPS; "Not started", needs the owner's cost
authorization) and #507 (verify clean-host readiness and the soak preflight gates on that VPS;
blocked on #506). Both are open and have no assignee.

**Clean-host attempt (2026-12-17): BLOCKED, no run.** The testlab runs only on a Windows host
with WSL (rendered players are Windows processes; P1-P7 are Windows checks). The dedicated EC2
instance is Linux, 2 vCPU / 4 GiB, no GPU, and was not started. No preflight, S01, S04 or S09
ran and no run id exists. The record `docs/measurements/2026-12-17-g3-clean-host.md` holds the
costed options and the soak plan pre-registered before any run. The verdict stays OPEN.

**Windows AWS client-host attempt (2026-12-20, option A): BLOCKED, no S09.** One temporary
`m7i-flex.large` Windows instance (2 vCPU, no GPU, WARP rendering) ran the players against the
scratch stack on the cloud test VM in the testlab's external-stack mode. Preflight 2 passed (P3
NOT_APPLICABLE attested; P5 flagged shared-host). S01 `20261220T113919Z-S01-5mwi` (3 clients),
`20261220T114322Z-S01-8fgj` (2) and `20261220T114647Z-S01-4fos` (1, diagnostic) are INVALID. Two
blockers: the host is client-host-bound (CPU 100 % in world, frame p50 0.4-2.3 s, all gaps above
250 ms inside host stalls, server tick and KCP checks passed), and host guard G5 fires on every
poll of a host without an AnyDesk trace file, so no run there can be valid until rpg-factory adds
an attested no-AnyDesk mode. 0.8 instance-hours, about 0.17 USD, terminated and verified. Record:
`docs/measurements/2026-12-20-g3-win-soak.md` §9. The verdict stays OPEN; the owner then chose the
owner workstation (GPU) with the stack on the VM as the next host (attempts below).

**Owner-workstation attempt (2026-12-20, option C): BLOCKED at preflight P3, no run.** The owner
workstation ran the testlab against a scratch stack of develop `4cddd50b` on the cloud test VM.
Preflight at 18:30Z: P1, P2, P4-P7 PASS (host CPU 2.84 %, AnyDesk trace file present), P3 FAIL
because the testlab's Orca worker inventory requires a `runId` in every `worker-list` row and Orca
1.4.315 does not return one, so P3 fails closed on any run that ever had a worker. The only active
agent was the allowed task-lead worktree. The guard was not worked around: no S01, S04 or S09 ran,
no run id exists, and the stack, UDP rule and deploy hold were released at 18:33Z. 0 USD. Record:
`docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9. A second attempt with the fix (rpg-factory
`4844d012`, PR #175, not merged) also failed P3: ten abandoned Orca dispatches of other runs stay
retained with liveness unverifiable, and the guard fails closed on them (§9.6); torn down at
18:59Z. The verdict stays OPEN; a repeat needs both fixes and an owner window.

**Owner-workstation attempt 3 (2026-12-21, option C): BLOCKED at S04, no S09 run id.** Same host
and stack shape as above (scratch stack of develop `89d83ad6` on the cloud test VM, rpg-factory
`f96b28fe`), in an announced 150 min window; **the host was the owner workstation, not a separate
clean host as #506 asks for.** Preflight P1-P7 all PASS with P3 measured
(`loadtest/results/2026-12-21-g3-owc3-89d83ad/preflight/preflight.json`); S01 `20261221T081852Z-S01-kmom`
PASS; traced S01 `20261221T082108Z-S01-b98m` INCONCLUSIVE (harness: trace fetch cannot read the
game server's tmpfs, rpg-factory #178); S04 `20261221T082457Z-S04-agxo` PASS, `20261221T082714Z-S04-xivm`
and `20261221T082929Z-S04-11st` FAIL on `combat` (1 and 2 enemies damaged against a threshold of 3).
The registered order stops at S04, so the one-hour S09 did not run. No snapshot gap above 102.8 ms
appeared in the five short runs (context only, not an S09 reading). Whether the `combat` FAILs are the
check's 5 Hz sampling or a server effect is not proven (rpg-factory #177); #179 (16 MiB trace store
fills in about 32 min) also affects a traced hour. #473 is neither reproduced nor shown not to
reproduce. Hold, UDP and TCP 22 rules and stack released and verified; 0 USD. Record:
`docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.7. **The verdict stays OPEN: evidence
for closing does not exist yet; closing G3 and #473 stays an owner decision.** A repeat needs #177,
#178 and #179 resolved (or an amendment written before the run) and an owner window.

**Owner-workstation attempt 4 (2026-12-21, option C): BLOCKED at preflight P6, no S01, S04 or S09 run id.** Scratch stack of develop `5a4eea26` on the cloud test VM, rpg-factory `4f42c023`. P1-P5 and P7 PASS (P3 measured); P6 FAILED on a harness defect, not a stack reading: the `docker inspect` template of `stack_uptime` errors for a container without a healthcheck, the error was discarded, and both running containers read as missing (rpg-factory #181, fixed by PR #182 at `c706d263`). The order stops at a preflight FAIL, so no scenario ran. Hold and UDP rule released, stack down, 0 USD. Record: `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.8, raw evidence `loadtest/results/2026-12-21-g3-owc4-5a4eea2/`.

**Owner-workstation attempt 6 (2026-12-22, option C, latest): the one-hour S09 PASSED, run `20261222T040831Z-S09-hnio`; evidence for closing G3 and #473, owner decision pending.** Server develop `2daf9cc7`, rpg-factory `c706d263`, player `4e5465cd` (hook C4), pre-registered in §9.10.0 before any data, announced window `03:40Z 210min`; **the host was the owner workstation, not a separate clean host as #506 asks for.** C4 smoke `20261222T033429Z-S01-axsr` PASS (`render_tick` non-null in 295 of 295 rows per client; not counted); preflight P1-P7 PASS with P3 measured (`loadtest/results/2026-12-22-g3-owc6-2daf9cc/preflight/preflight.json`); S01 `20261222T034820Z-S01-6l5s` PASS; traced S01 `20261222T035016Z-S01-0ok1` PASS (`provenance` PASS, 0 rows dropped); S04 `20261222T035257Z-S04-0z0z`, `20261222T035513Z-S04-iw3a` and `20261222T035735Z-S04-g86d` PASS (`combat_effect` 76, 77, 75; 77 is one above the approximate 73-76, reported not failed). S09 `hnio`: 15 pass, 0 fail, 0 inconclusive, 2 info, exit 0. Snapshot max gap 182.2 / 185.5 / 221.1 ms, **0 gaps above 250 ms in every delivery class and scope** (`delivery.md`, `analyze --delivery` COMPLETE), 15.0 Hz, `srtt_ms` drift -0.37 / 0.00 / -0.70 ms (limit +10), min tick 59.84 Hz (check limit 58.8; 4 one-second samples under the 59.9 expected value), KCP dropped, closed and rejected 0, memory growth 0.283 MiB/min, no host stall and no host-guard event, host CPU never 90 %. **`cross_client_convergence` PASS** (103 605 439 pairs, p95 0.0037 against 0.35, max 0.8877 against 1.0), so the attempt 5 INCONCLUSIVE is resolved and pass rule D4 is met. #473 (gaps up to 1.2 s) **not reproduced in this hour on this path** by the base record 6.4 rule (no gap above 250 ms, srtt flat, valid PASS); not fixed, not closed. The server wrote on time in all 8 events of 100 ms or more; the delay arose after the server wrote, and four of the five events of 150 ms or more line up with LAN-gateway ping spikes (29, 40, 47, 39 ms); the 221.1 ms gap on client 2 is one lost datagram held back by KCP (ping 2 ms); consistent with the path or local network, not an attribution. Qualifications: one hour and one run, not a replication; the game server was recreated about 47 s before the scenario clock (bind trace store, after the clean-host P6); the shared VM reached the load flag on 7 of 69 rows in the hour; the owner workstation reaches the VM over Wi-Fi; three clients, no per-server capacity claim. Hold released, UDP rule revoked (0 left), stack down, 0 USD; the temporary TCP 22 rule was revoked by the run lead. Record: `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.10, raw evidence `loadtest/results/2026-12-22-g3-owc6-2daf9cc/`. **The verdict stays OPEN until the owner decides: the record does not close G3 or #473.**

**Previous result, owner-workstation attempt 5 (2026-12-21, option C): the one-hour S09 ran and is INCONCLUSIVE, run `20261221T191118Z-S09-see7`.** Same stack shape (develop `5a4eea26`), rpg-factory `c706d263`, player `f3cf87fc`, announced window `18:35Z 150min`; **the host was the owner workstation, not a separate clean host as #506 asks for.** Preflight P1-P7 PASS with P3 measured; S01 `20261221T185035Z-S01-48u6` PASS; traced S01 `20261221T185256Z-S01-xqbc` PASS (`provenance` PASS, 0 rows dropped); S04 `20261221T185541Z-S04-pakw`, `20261221T185758Z-S04-3pyn` and `20261221T190019Z-S04-50jz` PASS (`combat_effect` 74, 75, 76 enemies killed by the casters). S09 `see7`: 14 pass, 0 fail, 1 inconclusive, 2 info. Snapshot max gap 220.1 / 183.7 / 166.9 ms, **0 gaps above 250 ms in every delivery class** (`delivery.md`), 15.0 Hz, `srtt_ms` drift within 1.3 ms, KCP dropped, closed and rejected 0, memory growth 0.275 MiB/min, no host stall and no host-guard event. The one INCONCLUSIVE is `cross_client_convergence` (no `render_tick`: the player has no hook C4), so pass rule D4 is not met and the run is not a valid PASS. #473 (gaps up to 1.2 s) **did not reproduce in this hour**; this is not "not reproduced" by the base record 6.4 rule, which needs a valid PASS. The server wrote on time in all 10 events of 100 ms or more, and four of the five largest line up with the workstation's LAN-gateway ping spikes; the fifth, the 220.1 ms gap on client 0, is not explained by the ping (consistent with the path or local network, not an attribution). Qualifications: one run; the game server was recreated about 45 s before the clients entered (bind trace store); the shared VM reached the load flag on 8 of 69 rows in the hour. Hold released, UDP rule revoked, stack down, 0 USD; the temporary TCP 22 rule is the run lead's to revoke. Record: `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.9, raw evidence `loadtest/results/2026-12-21-g3-owc5-5a4eea2/`. **The verdict stays OPEN: the evidence points toward closing #473 (no gap above 250 ms, server on time) but is not the valid PASS the gate asks for; closing G3 and #473 stays an owner decision.** Attempt 6 is that repeat (below).

### G4. Client frame time — OPEN

No evidence found at `READINESS-GATES.md` G4: the gate (p95 `<= 16.7 ms`, p99 `<= 33.3 ms` on the
approved device tier) is an A4 OE-02 ASSUMPTION; `DEVICE-BENCHMARK.md` is synthetic and the
connected-client mode is instrument-only. The reference Android, WebGL and Windows names remain
open (`READINESS-GATES.md` §2, "Minimum device tier", approved as provisional floor only). This
is a client gate. It does not depend on the server container (TIER-SIZING §2.1 note). For a
concierge pilot whose customers ship their own client it limits what may be promised, not what
may be hosted.

### G5. Reconnect inside the hold — CONDITIONAL

**Gate:** a dropped client that rejoins inside the hold resumes the same entity, position and hp,
100% of attempts in the matrix (`READINESS-GATES.md` G5; "100% in the matrix" is an
ASSUMPTION).

| Cell | Run id | Result |
|---|---|---|
| C1 abrupt, 5 s offline | `churn546-c1-abrupt-20261214T070730Z` | 200/200 rejoins, clean 169/169, 31/31 damaged samples restored |
| C2 graceful, r2 | `churn546-c2-graceful-r2-20261214T075502Z` | 200/200, clean 167/167, 33/33; graceful path on only 18 of 200 drops (#544) |
| C3 abrupt, 25 s offline, r2 | `churn546-c3-abrupt-long-r2-20261214T080846Z` | 200/200, clean 165/165, 35/35 |
| C2 graceful after the #544 harness fix | `churn544-c2-graceful-20261214T105959Z` | 200 of 200 released (`hold_state kind=release` 200), rejoins 200/200, clean 195/195, 5/5 restored, settle 0.74 s |
| Control | `churn546-c0-ctrl-20261214T065434Z` | PASS (control) |

The earlier I4 matrix (`docs/measurements/2026-12-09-churn-i4.md`): 999/999 rejoins resumed the
same entity across C1-C3, LC1, LC2 with 0 leaks; uplink loss 1% and 5%, 50 +- 20 ms jitter and
5% reorder produced 0 disconnects (L1-L4); malformed input 21/21 rejected cleanly, idle (M1) and
beside 25 players (M2). The I4 hp continuity FAIL was the harness, confirmed by the 2026-12-14
re-run (#546 closed).

**Open:**

- **#545 (save-on-removal under a burst):** closed on GitHub 2026-12-14T09:39Z with PR #565.
  The #544 cell's image predates the fix, and 6 (C3 r2) and 7 (#544 cell) teardown saves failed.
  No run measures the fix. The deploy knobs were added to compose and fleets (`backend/deploy/CHANGELOG.md`
  Fixed, #545).
- **DC1 hp miss (2026-12-22 update):** four extra DC1 cells and a same-session DC0 control found 0 hp differences in 800 DC1 samples in these cells (200 each; 1000 DC1 samples after 2026-12-14 with the 2026-12-21 run; DC0 200 in this session, 600 pooled, 0 differences) with 0 damage during the hold; the miss was not reproduced in 5 of 5 DC1 runs after 2026-12-14, and the rule-of-three 95 % bound on unexplained differences under this cell shape is 0.30 % against the 2026-12-14 point rate 0.50 % (`g5-dc1-cells-dc1a-20261222T182408Z` to `g5-dc1-cells-dc1d-20261222T190548Z`, control `g5-dc1-cells-dc0-20261222T181023Z`; `docs/measurements/2026-12-22-g5-dc1-cells.md`). No new difference occurred, so hypothesis (a) was not confirmed, no restore defect was shown, and sample `00020` stays unattributed. G5 stays open for the Unity rendered-client churn run. History follows.
- **DC1 hp miss (2026-12-21):** the 2026-12-14 miss (hold-start hp 17, first observation 16) was not reproduced in one run per cell (0 hp differences in 400 samples, 2026-12-21 re-run) and remains unattributed; the leading hypothesis is (a) post-resume combat from timing and code (docs/plans/g5-hp-miss/attribution.md), with no restore defect shown. Closing or accepting this open G5 item remains a run-lead/owner decision (`docs/measurements/2026-12-21-g5-dc1-rerun.md`).
- **Remaining item:** the Unity rendered-client churn run, pre-registered and not run
  (`docs/measurements/2026-12-21-g5-unity-churn-prereg.md`, owner-PC window with the G3 soak).
- Not covered: a WAN path, dungeon holds (60 s), map transfer, graceful churn under faults
  (`READINESS-GATES.md` G5 "Gap"; graceful-544 §8). Downlink loss or delay is covered on Go bots by
  `docs/measurements/2026-12-14-downlink-g5.md`.
- One valid run per cell, Go bots, shared 2-vCPU host; no spread is claimed.

### G6. Session lifecycle latency — PASS (auth gate, PR #606 baseline); NOT DECIDED after E4

**Gate:** gateway auth p99 `< 100 ms` (ADR-7 acceptance table), `gateway_auth_duration_seconds{result="ok"}`.
Enter-world and join latency have no target and are reported, not judged.

**Post-E4 re-reading (2026-12-16, `docs/measurements/2026-12-16-alloc-g6.md`):** develop `69675c00`
(PR #608, #609, #611), same method as the baseline below. The baseline PASS stays; this reading sits
next to it. Eight valid 25/50-player cells pass both bounds (p99 below 100 ms and within 2x of the
PR #606 same-cell baseline): auth p99 0.99-4.92 ms, 660 of 660 `ok` observations at or under 5 ms, 0
non-`ok`. Every 100-player attempt admitted only 50 of 100 (50 `no_assignment`, slot reservation full
+50), so the six 100-player cells are INVALID and the level is not read. **Open blocker:
[#612](https://github.com/Cuvara/rpg-mmo-server/issues/612).** Allocation requests, lock contention,
lease lost and retries +0 in every cell. The two-gateway cell `ag6-2gw-ramp-p100-r1-20261216T083713Z`
is INVALID (50 of 100 initial joins, CI runner work on the host); server auth p99 4.75 ms at each
gateway. E4 integration tests in CI: run `49719594940`, job `153160875782`, 10 of 10 PASS, 0 SKIP
(<https://github.com/Cuvara/rpg-mmo-server/actions/runs/49719594940/job/153160875782>).

**Baseline reading (PR #606):**

**Reading (2026-12-15, `docs/measurements/2026-12-16-g6-gateway-leg.md`):** the first run through the
gateway. Develop `882c8a51`, TLS on the gateway hop, Go bots with pre-signed JWTs, generator on its own
host in the same VPC, gateway connection limiter disabled for the cells (declared deviation), 2-vCPU
host shared with other stacks. Server-side auth p99 by bucket delta, ms (r1 / r2):

| Cell | p99 (ms) | Run ids |
|---|---|---|
| Login ramp, 25 / 50 / 100 players | 4.50 / 4.50, 4.50 / 4.00, 3.67 / 4.56 | `g6-ramp-p25-r1-20261215T214045Z` ... `g6-ramp-p100-r2-20261215T222940Z` |
| Login churn, 25 / 50 / 100 players | 4.90 / 4.90, 4.75 / 4.82, 4.83 / 4.91 | `g6-churn-p25-r1-20261215T214456Z` ... `g6-churn-p100-r2-20261215T223405Z` |

All twelve valid cells PASS: 1 539 of 1 539 `ok` observations at or under 10 ms, 0 non-`ok`; the
p95 and p99 are interpolations inside the 1-5 ms bucket. Client side, initial logins: gateway dial
p50 2.6-2.9 ms, auth 0.7-0.8, enter-world 0.9, KCP join 5.3-5.8, join token to in-world 20.3-47.2,
login total 27.1-52.2; the 839 churn rejoins all succeeded (in-world p50 57.6-58.5 ms, cause not
determined). The shared-service footprint under the same load is in TIER-SIZING §1.4. No issue was
filed.

**Not covered:** Nakama login under load (`-auth nakama`), the limiter-on path with many source
addresses (the default limiter of 10 connections per minute per address refused 15 of 25 logins from
the one generator address, `g6-lim-p25-r1-20261215T213323Z`), a WAN path, the Unity client's login,
more than 100 players (registry `capacity` 100). One valid run pair per cell, one source address.
This is a latency reading on this stack, not a capacity.

### G7. Memory per pod — PASS for `map_01`

**Gate:** `< 256Mi` per pod (the container limit). Working set by loadtest scrape and
`docker stats` maximum, `i1-20261210-p<level>-r1..r3` (TIER-SIZING §1.4):

| Players | Working set | `docker stats` max |
|---|---|---|
| 25 | 76 MiB | 53 MiB |
| 50 | 84 MiB | 60 MiB |
| 200 | 162 MiB | 140 MiB |

Idle control 17.2-27.8 MiB (`i1-20261210-c0-idle-r1`). Never OOM-killed (I1 §4). A one-hour soak
at 10 bots read RSS 64.7 MiB at 10 min and +7.3 MiB by 60 min (`soak-i3-cloudsoak-20261209T042551Z`).

**Open:** the second map server `rpg-gameserver-map02` idles at 177.8-182.3 MiB of 256 MiB while
`map_01` idles at 17.2-27.8 MiB in the same logs (#557; TIER-SIZING §1.4). An earlier idle
reading of the same stack on 2026-12-10 (`RUNBOOK-CLOUD-VM.md` §0 "Monitoring baseline", A7,
`eea53a7`) shows `map_01` at 109-115 MiB and `map_02` at 131 MiB idle. The two sets of readings
differ for `map_01` by 4-5 times, are different builds and dates, and no source reconciles them.
Gateway, Nakama and both Postgres are measured idle only. Starter and Plus use `map_01` only;
Standard needs this closed (TIER-SIZING §4.3).

---

## 3. Security checklist

Scope: the concierge pilot, tenants created by `backend/deploy/tenant/tenant.sh` on one host.

### 3.1 Secure defaults — CONDITIONAL

- **Good:** `provision-tenant.sh` generates random values for every secret key
  (`POSTGRES_PASSWORD`, `POSTGRES_GAME_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`,
  `NAKAMA_CONSOLE_PASSWORD`, `NAKAMA_SERVER_KEY`, `NAKAMA_HTTP_KEY`, `TRANSPORT_KEY` and others) and
  forbids reusing any template default for any key (the script records all template defaults first).
  The isolation check compares secrets by hash across tenants (`TENANT-ISOLATION.md`).
- **Not secure by default:** `GAMESERVER_SEALED` defaults to `off` in compose
  (`docker-compose.yml:675`, `${GAMESERVER_SEALED:-off}`). `GATEWAY_TLS_CERT`, `NAKAMA_TLS_CERT`,
  `TLS_DIR` and `TRANSPORT_KEY` are empty in `.env.example`, and `NAKAMA_CONSOLE_PASSWORD=password`
  is the template value (overridden per tenant by the provisioner, not on a manual stack).
- **Container hardening** is set in `docker-compose.yml` and inherited by tenants
  (`SECURITY.md`; `TENANTS.md` "Security"): user 65532, read-only root, `/tmp` tmpfs, `cap_drop ALL`,
  `no-new-privileges`, default seccomp, pids 256. `SECURITY.md` says it was measured on Docker
  Desktop on 2026-12-08, "nothing here was measured on a Linux VPS". The preflight check for it
  "was not tested against a tenant stack" (`TENANTS.md`).

### 3.2 Sealed gameplay transport — CONDITIONAL

Sealed sessions (ChaCha20-Poly1305 over an authenticated X25519 exchange, ADR-22/25) are proven
on the cloud test stack with `GAMESERVER_SEALED=require`: the rendered-client internet smoke
(`measurements/internet-smoke-a5a6.md` §8, `20261210T075635Z-A5-tls`: "sealed session established
and the server's identity VERIFIED"), the nightly smoke (`sealed=true` in the J3 smoke runs), and
the load and churn runs. The L12 tenant `l12test` ran `GAMESERVER_SEALED=require` and the sealed
KCP join was verified (`drills/2026-12-14-sgl-e2e-l12.md` §2 step 3). It is set by hand in the
tenant env file. **Condition:** the pilot procedure sets `require` on every tenant. A tenant
provisioned with defaults runs unsealed. Sealing alone does not meet ADR-22 decision 8: it needs
the confidential gateway hop of section 3.3 beside it.

### 3.3 TLS — FAIL for tenant stacks, PASS on the cloud test stack

A tenant stack has no gateway TLS and no Nakama TLS option (#564): `tenant/lib.sh` builds the
compose command from `docker-compose.yml` only, and the provisioned env file has empty
`GATEWAY_TLS_CERT` and `GATEWAY_TLS_KEY`. The L12 drill ran the gateway hop over plain TCP and
Nakama over plain HTTP (drill §2 step 3 "TLS leg FAIL, not exercised"). The `deploy` smoketest
passes no TLS pins (`TENANTS.md` Limitations). The gateway hop carries the JWT, which is why
ADR-23 gives it TLS. On the cloud test stack TLS and pinning are proven (`RUNBOOK-CLOUD-VM.md`
§13; A5 reruns). Production TLS needs a domain and trusted certificate (#456, open).

**This is a launch blocker, not an owner-waivable risk.** ADR-22 decision 8
(`ARCHITECTURE-DECISIONS.md`) says the sealed-transport model "does not ship until the gateway hop
is also confidential", and ADR-25 §3 says a game-server key delivered over a plaintext gateway hop
is "exactly as trustworthy as that hop": an attacker on the client's path substitutes the key in
`enter_world_resp` and the forged signature verifies, so a plaintext gateway hop reports
`identity_checked=true key_hop_authenticated=false server_identity_verified=false`. A tenant
launched without #564 therefore has no server-identity protection on the gameplay hop, and its
sealed session is bounded by the plaintext hop that delivers the key and the JWT. This review
does not offer a plaintext launch as a signable option. If the owner wants one anyway, it
requires first a recorded amendment of ADR-22 decision 8 and ADR-25 §3, and then a written
disclosure to the pilot customer that the gateway hop, the Nakama hop and the game server's
identity are not authenticated. Neither exists today.

### 3.4 Secrets handling — CONDITIONAL

- Every secret is plain text in a mode-600 env file on the host; no vault, rotation or encryption
  at rest (`TENANTS.md` Limitations "Secrets at rest on the host"; ADR 0001 §4).
- Clean-up evidence in the I1, #544 and I4 records shows secrets passed by pipe, `shred`ed
  afterwards, and not present in result files (I1 §10; graceful-544 §8 item 1 notes one results
  directory carries a private VPC address, reported and not edited).
- DR: the set holds no secrets; a restore needs fresh or stored secrets, invalidates every
  session token and needs the new `NAKAMA_SERVER_KEY`, `TRANSPORT_KEY` and certificate on
  clients (`drills/2026-12-09-dr-drill.md` §3 gap 7).
- Studio Hub keeps `STUDIO_SECRET_KEY` and the staff password in 0600 files on the VM
  (`StudioHub/docs/operations/studiohub-aws-vm.md`); MFA "is not yet enrolled" as of 2026-12-09.

### 3.5 Exposed ports (#560) — FAIL

#560 is open and unchanged since it was filed (2026-12-14): compose publishes Postgres, Redis,
Nakama console and metrics on all interfaces, and "the security group is the only thing that
keeps them private". `RUNBOOK-CLOUD-VM.md` §5 says the same and warns that `ufw` does not
protect published Docker ports. The 9101 `/status` port was closed on the test VM and replaced
by the TLS content site (#550, `measurements/internet-smoke-a5a6.md` §8: rule `sgr-0d08fa5fb2a5d0048`
revoked). Each tenant publishes 11 ports (`TENANTS.md` Limitations), 18 reserved. The proposed
fix (bind to 127.0.0.1, or `DOCKER-USER` deny rules, plus a preflight check in `stack.sh` and
the provisioner) is not implemented. `TENANTS.md` also says "Public address ... firewall rules ...
are not handled".

### 3.6 Tenant isolation — density bracketed on one host shape, harness closing rule met (r4, 2026-12-15)

The first live noisy-neighbour run is recorded below, with verdict FAIL. The static check
of two tenants' configuration and offline-tested harness (`tests/isolation/`) do not by
themselves prove isolation under load. Known gaps stay open by design of compose-per-tenant: shared kernel,
disk I/O, NIC and conntrack, Docker daemon, host-global read-only binds, memory overcommit, CPU
quotas that are not reservations. ADR 0001 §2 trigger 5 accepts "pilot-grade isolation" under
contract. Any follow-up run of `bash tests/isolation/noisy-neighbour.sh --apply --scratch-host-ack`
is scratch-host only, human-gated (TIER-SIZING §3.2 run 1). Tenants per host was UNKNOWN until the
density run of 2026-12-16 UTC (see the density paragraph below); the 100 slots remain a
port-scheme limit, not a capacity (`TENANTS.md`).

**Status 2026-12-15 (live run done, verdict FAIL).** Evidence: `backend/deploy/docs/drills/2026-12-15-isolation-live.md`
(run `iso-live-20261215-r3`; raw output in `drills/2026-12-15-isolation-live/`). Dedicated VM
`m7i-flex.large` (2 vCPU, 8 GiB, Ubuntu 24.04, `ap-southeast-2`), two throwaway tenants at the
default limits, sealed, 30 s per phase, 20 probes, tolerance 20% and floor 10 ms fixed before the
run. Baseline B: tick 59.984 Hz, tick p50/p99 0.500/0.500 ms, Postgres 63.047/86.706 ms,
Redis 60.831/72.580 ms, gateway RTT 2.839/3.078 ms. Totals: 80 metric PASS, 10 metric FAIL,
16 probe PASS, 0 NOT_MEASURED. FAIL phases: `cpu` (Postgres median+p95 89.374/143.164 ms,
Redis median 79.434 ms), `pgbench` (Postgres 96.215/104.463, Redis 94.903/135.749) and `redis`
(Postgres median 81.767, Redis 85.768/128.308). Tick rate (about 60 Hz), tick p50/p99,
gateway RTT, failed probes, restarts and OOM kills passed in all six phases, and every
cross-tenant probe (six names, ten IPs) was refused.

**Attribution:** the evidence points mostly to probe-path overhead (`docker exec` and client
process startup on a contended host). Baseline probes already take about 60 ms for trivial
`select 1`/`PING` operations; this run did not time those operations inside the services.
B game-Postgres CPU samples were 0.02%, 0.00% and 0.00% in `cpu`, `pgbench` and `redis`,
suggesting an idle service but not excluding short stalls or I/O waits. Both database probe
medians rose together even under stress on only A's Redis or only A's Postgres, consistent
with common exec-path overhead rather than proof of service-specific contention. Gateway
RTT median also rose from 2.839 ms to 3.777 ms (`cpu`, +0.938 ms) and 4.236 ms (`pgbench`,
+1.397 ms); pgbench p95 was 7.983 ms against baseline 3.078 ms. That path saw changes consistent
with host contention, within the bounds; it measures loopback connection setup and process
overhead, not player latency. Tick rate, tick p50/p99 and RTT passed in every phase.

**r3 state, superseded by the r4 note below (2026-12-15): Verdict remains FAIL and condition 9 remains OPEN.** No in-container service-latency or
exec-only control was collected, so the 10 FAILs cannot be fully attributed and some part
may be real latency B's services would see. The 20% / 10 ms bound remains uncalibrated
(one idle-B run, one host); the run proves no tenant density or tenants-per-host number.
The next harness run should use persistent timed loops inside B's database containers
(for example a `psql` session with `\timing`, or `redis-cli --latency`), plus timed
`docker exec <B-container> true` controls at baseline and in every phase. Optionally repeat
with explicit CPU/I/O limits on A; set all thresholds before measurement. The harness path
is not closed by the recorded FAIL. An explicit owner decision D3 fixing the tenant count
and accepting ADR 0001 trigger 5 remains the alternative; no such decision is inferred here.
Overall verdict unchanged.

**Status 2026-12-15, r4 (closing rule PASS).** Evidence:
`backend/deploy/docs/drills/2026-12-15-isolation-r4.md` (run `iso-r4-20261215-r1`; raw output in
`drills/2026-12-15-isolation-r4/`). New dedicated `m7i-flex.large` VM (terminated afterwards, with
its security group and key pair; zero tagged instances and volumes), two sealed throwaway tenants
at the default limits, same six phases, 30 s, 20 samples, tolerance 20% and floor 10 ms fixed
before the run, judged against r4's own A-idle baseline. Closing rule stated before measurement:
every persistent in-container B latency median and p95 PASS in every phase. Result: all 24
inner checks PASS with zero failed inner probes and zero NOT_MEASURED. Postgres inner medians
0.030-0.086 ms and p95 0.067-0.177 ms; Redis inner medians 0.020-0.063 ms and p95
0.028-0.133 ms; bounds about 10.05 / 10.08 ms (Postgres) and 10.04 / 10.08 ms (Redis). The old
exec probes still FAIL in 10 checks (116 PASS, 10 FAIL, 96 INFO, 0 NOT_MEASURED; exit 1) and
the exec-only control for Postgres rose from a 58.918 ms median at baseline to 83.801 / 90.043
/ 76.740 ms in `cpu` / `pgbench` / `redis`, so the shared exec/process-start path explains the
r3 FAILs in this run. Tick, gateway RTT, restarts, OOM and B game-server-up passed in every
phase and all 16 cross-tenant probes were refused. Limits, stated plainly: the in-container
bounds are dominated by the 10 ms floor (baselines about 0.05 ms), so they rule out 10 ms
stalls only within the sampled windows, not relative rises (for example `pgbench` Postgres inner p95 0.079 to 0.124 ms). Each inner batch is 20 back-to-back queries of about 0.05 ms, about 1-3 ms of wall time in a 30 s phase; stalls outside those windows are not measured. This is a limit of the evidence, and CLOSED still follows from the stated rule;
B was idle and each burst was 20 samples; the optional CPU-limit arm was not run; the tenant
scripts expose no I/O-limit setting (finding, scripts unchanged). Shared kernel, disk I/O, NIC,
Docker daemon and memory overcommit gaps remain open. The run sets no tenants-per-host number
and the thresholds are still uncalibrated.

**Status 2026-12-17, density (record `measurements/2026-12-17-tenant-density.md`).** The first
session (`2026-12-17-density-9ba863a/`) was BLOCKED at an image precondition and measured nothing.
The second session (`2026-12-17-density-c854df9/`, session commit `c854df93`, run ids
`dens-20261217-*`, 2026-12-16 UTC) provisioned Starter stacks (six services, one map-server
container, sealed, TLS) with the real tenant scripts on one dedicated `c7i-flex.large` (2 vCPU,
3 812 MiB, no swap) and loaded each with 25 sealed bots from the shared test VM. Loaded: cells
N=1..6 pass with three valid runs each (`n01-p025-r1..r3` ... `n06-p025-r1..r3`); the first N=7
run (`n07-p025-r1`) fires the tick rule (per-tenant base-tick p99 up to 35.71 ms against 8.33 ms),
so **6 last pass / 7 first fail, tick-bound**; minimum memory headroom 49.4% at N=6 and 43.1% at N=7.
Idle: N=1..9 pass (`n01-idle-r1,r2,r4` ... `n09-idle-r1..r3`; minimum headroom 34.4% at N=9);
`tenant-up dens-10` failed on Docker's address pools ("all predefined address pools have been
fully subnetted"), so **9 last pass / 10 first fail, tenant-start-bound, not memory**. Memory per
added tenant measured 214.8 MiB idle and 221.4 MiB loaded (host MemAvailable slope). Limits: this
is one host shape, one 60 s synthetic mix with bots that never attack; the received-snapshot ratio
was unavailable, the N=0 CPU control was contaminated, and `c0post` drift runs did not run; it
tests no isolation under neighbour stress and is not a capacity (ADR-7). The two-tenants-per-host
assumption of the hosting plan is not contradicted (two loaded tenants passed three times,
`n02-p025-r1..r3`), but this run sets no tenants-per-host number: that stays the owner's decision D3.
Larger host sizes are linear ESTIMATES only (TIER-SIZING §3.3).

### 3.7 Least privilege for customer code (L11) — CONDITIONAL

No document in the three repositories uses the label "L11". The controls it concerns are ADR 0002
§7 "Runtime security of customer code" and `SECURITY.md`. Reading those:

| Control (ADR 0002 §7) | State today |
|---|---|
| Own tenant stack | Yes, compose project per tenant; one kernel shared (ADR 0001 trigger 5) |
| Runtime DB role separate from migrations | **No.** The game server uses the `gamestate` login that owns its database (Follow-up 13 open; `SECURITY.md` Gaps) |
| Network egress allowlist | Partly. Service-to-service allowlist enforced by Docker networks; **internet and host egress not blocked**; host firewall rule documented, untested (`SECURITY.md`) |
| Read-only root, no capabilities, non-root, pids | Set and measured on Docker Desktop (`SECURITY.md`) |
| Build-time scan | `builder/sgl-scan` exists; CI scan skipped in L12 for a missing `SGL_SCAN_TOKEN` (drill §2 step 1) |

ADR 0002 §7's "Today" column still says the read-only root, `cap_drop` and `no-new-privileges`
are not set. `SECURITY.md` says they are. The ADR column is stale (Appendix A item 3).
With the **default engine image** no customer code runs in the pilot, so the exposure is not
exercised. For R1 (customer `Shared.GameLogic`) it is a blocker: the platform "runs untrusted
code twice ... neither is a sandbox on a shared kernel" (ADR 0002 Consequences).

---

## 4. Operations checklist

### 4.1 Alerting — CONDITIONAL (updated 2026-12-14)

**Update, alerting drill 2026-12-14** (`backend/deploy/docs/drills/2026-12-14-alerting.md`):
all 13 rules were fired or covered once on the cloud test VM manual stack. Per rule, the
record has the trigger, the Prometheus fire time, the time Discord accepted the notification
and the resolve. In total Discord accepted 28 of 28 notifications, and the failed counter stayed
at 0. Seven rules fired at their production threshold. `GameServerTickOverrun` (real overruns),
`HostRootFilesystemUsageCritical`, `HostMemoryAvailableLow` and `RedisMemoryNearMax` fired
through drill-only threshold overrides. The two reward-path rules were tested only as synthetic
alerts (warning to Discord, info to `null`), because their series need players (#579). The Discord webhook **is**
set on the manual stack (the bullet below about it being unset is superseded). Still open:
the owner's check that the messages were displayed in the channel (drill §2.3),
`GatewayRedisUnreachable` paging falsely on compose (#578, it paged for four days before
the drill), `map02` not scraped (#580), the CD stack's monitoring off, and tenants (#567). The
bullets below are the review's original findings.


- **What exists:** 13 rules in `backend/deploy/monitoring/alerts.yaml` (`NakamaRewardsNotLanding`,
  `NakamaRewardPathSilent`, `GatewayTargetDown`, `GameServerTargetDown`, `GameServerTickOverrun`,
  the two host-disk rules, `HostMemoryAvailableLow`, `HostMetricsDown`, `PostgresDown`, `RedisDown`,
  `GatewayRedisUnreachable`, `RedisMemoryNearMax`), Alertmanager routing `warning` and `critical`
  to Discord, `info` to nowhere (`MONITORING.md` "Routing and the Discord webhook", "Rules"). A
  per-rule test-fire table and a synthetic-alert route exist (`MONITORING.md` "How to test-fire
  each rule"; "Every step below needs a running stack and is a human step").
- **No evidence found** that any rule was fired and its notification received: no alerting drill
  record under `backend/docs/` or `backend/deploy/docs/drills/`.
- On the cloud test VM the Discord webhook is unset, "alerts stay local" (`RUNBOOK-CLOUD-VM.md` §0,
  A7). Whether the CD stack's `ALERTMANAGER_DISCORD_WEBHOOK_URL` Environment secret is set is not
  recorded in these sources.
- The only recorded firing is a false one: `GatewayRedisUnreachable` fires two minutes after a
  gateway start with Redis healthy on the compose stack (CHANGELOG, observed 2026-12-10; the
  workaround is `curl localhost:9102/readyz`). The gauge then also cannot show a later Redis
  outage until something probes `/readyz` (`RUNBOOK-CLOUD-VM.md` §0).
- Per-tenant stacks run no Prometheus or Alertmanager (`TENANTS.md` Limitations; #567). A pilot
  tenant has no alerting at all today. *Update 2026-12-15:* a v0 watch exists: a host probe pages on
  tenant game server down and gateway down (`TENANTS.md` "Decision: how a tenant is watched"). The
  tenant stack itself still runs no Prometheus.
- #455 ("Alerting notifies nobody") is still open with its October text ("The stack has no
  Alertmanager"); its "A test firing that reaches the receiver" box is the item this review
  asks for.

### 4.2 Off-host encrypted backups — CONDITIONAL

- `rpg-offsite-backup.timer` wrote complete sets daily since 2026-12-08T16:34Z to the bucket
  (variant B, `ap-southeast-2`; versioning on, lifecycle expiry; `DISASTER-RECOVERY.md` "Off-host
  backups" status block). Sets are age-encrypted to public keys; the VM holds no identity.
- **Open risk, owner action:** one age recipient and the identity on one machine (the owner PC);
  "if the PC is lost, every off-host set is unreadable" (`drills/2026-12-09-dr-drill.md` §3 gap 8;
  `DISASTER-RECOVERY.md` requires two recipients and two copies).
- **Tenants are not backed up.** The `db/` scripts and DR doc "do not know about tenants"
  (`TENANTS.md`; ADR 0001 §5). ADR 0001 §5 decides: "A tenant is not sold as 'backed up' until
  ClickUp G6 and ClickUp J2 are done", where J2 is "a restore of a tenant backup on a different
  host into a running stack". The J2 drill restored the test VM's manual stack, not a tenant
  (below). The backlog puts tenant-aware backup and the restore drill inside the MVP line
  (E10 10.5, 10.6, 10.7; backlog §4).
- One bucket is one copy: "Bucket or provider account lost together with the host: not covered"
  (`DISASTER-RECOVERY.md` targets table).
- No evidence found of the timer's state today.
- Studio Hub has its own backups on the VM: a restore into a scratch file database passed
  (`studiohub-aws-vm.md` "Backups").

### 4.3 DR drill, RTO and RPO — PASS for the test-VM stack, not for a tenant

Drill J2, 2026-12-09, `drills/2026-12-09-dr-drill.md`: fresh VM `i-05ac25453e012bf91`, set
`20261209T032133Z`, develop `f576b72`.

| Measure | Target (`DISASTER-RECOVERY.md`) | Pre-registered | Measured |
|---|---|---|---|
| RTO, VM launch to smoke PASS | `<= 4 h` | 45-60 min | **8 min 08 s** |
| RPO, oldest dump stamp to drill start | `<= 26 h` | about 0.5 h | **14 min 47 s** (luck of timing; worst case about 24 h plus the upload window) |

Counts and md5 matched (`nakama.users` 10/10, `gamestate.player_states` 408/408; §2.4). Caveats the
record itself states: about 85 KB of plaintext, "do not extrapolate"; RTO excludes noticing and
finding the identity (budgeted 15 min) and DNS or client reconfiguration; `redis-restore.sh --mode
live` printed a false failure on a password-protected Redis; the three DB-leg smoke runs failed on
two pre-existing smoke-test issues (stale migration default, `y == 0` assertion). Not exercised:
restore by a get/list-only principal, fetching secrets from a store, recovery with two identity
copies (`DISASTER-RECOVERY.md` "What is still UNMEASURED"). A weekly PostgreSQL and Redis restore
rehearsal runs in CI (`restore-drill.yml`, latest runs success), on throwaway containers, not on
bucket data.

### 4.4 Release and rollback drills — CONDITIONAL

Drill J3 (`drills/2026-12-10-release-rollback.md`, `drills/2026-12-10-release-verification.md`;
`RELEASE-RUNBOOK.md` status "DRILLED 2026-12-10 (partly)"):

| Step | Result | Time |
|---|---|---|
| Release `eea53a7` to `7f3ded9` (`git pull --ff-only`, `stack.sh up`) | PASS | 224 s to `health` OK |
| Rollback to previous images (no build) | PASS | 4.5 s |
| Roll-forward | PASS | 4.3 s |
| Smoke after each step | success | runs `48554995576`, `48555239267`, `48555453307` |

Findings that stay conditions: the previous image no longer existed and had to be rebuilt (the
containerd store deletes an untagged image), so the first step of a release is to tag the running
image (`prev-<sha>`); the release stopped Nakama for about 3.7 min; `GATEWAY_IMAGE=... stack.sh
up --no-build` silently does nothing; no release carried a migration, so "previous image against
a newer schema" is untested (additive-only rule documented in `DATABASE.md` §1).
**Client pins:** re-pinning the previous tags is not a rollback. The PR CI on the rolled-back pins
failed with compile errors and a DOTS Sample mismatch; the rollback is a `git revert` of the pin
and adoption commits (verification drill §4), and no revert was drilled.
**Tenants:** `tenant.sh deploy` swaps one image, rolls back on a failed health or smoke, and
`history` records releases (`TENANTS.md`). L12 measured an automatic rollback of 6.9 s (#561) and a
deliberate rollback of 4.68 s. A swap disconnects players (`TENANTS.md` Limitations). #561 (the
smoketest gets no tenant secrets, so every deploy rolls back unless the operator exports them)
and #562 (no Nakama plugin on a fresh checkout) are open and hit the first tenant deploy.

### 4.5 Automatic CD with the measurement hold — CONDITIONAL

- A push to `develop` deploys the test VM automatically (`CICD.md` "test-cloud"; repository
  variable `DEVELOP_TARGET`, default `test-cloud`). Since 2026-12-14 the `test-cloud` Environment
  has **no required reviewer** (owner decision recorded in `backend/deploy/CHANGELOG.md`), so
  "the deploy hold is the only guard for measurements".
- The hold is a file on the runner host with `owner=`, `task=`, `expires=`; the `deploy-hold` job
  makes `db-migrate` and `deploy` skip with a summary (`CICD.md` job table;
  `docs/measurements/README.md`). Never set a hold without `expires`.
- CD state on 2026-12-14: `49283697280` success (develop `520bd1c`); `49280483854`,
  `49278384596` and `49273591079` failed earlier that day (the sparse-checkout fixes in PRs up to
  #573); four others were cancelled because the concurrency group `cd-test-cloud` keeps only the
  newest run. #445 ("CD on develop is red", last updated 2026-10-30) is still open although the
  newest run succeeded; no source reconciles that.
- **CD does not deploy tenants.** "Nothing in `cd.yml` provisions, deploys or removes a tenant"
  (`TENANTS.md` Limitations). A pilot tenant is deployed by an operator running `tenant.sh`.
  Production has "never been deployed anywhere but this box" (#425, open).

### 4.6 Nightly remote smoke — PASS

`nightly-remote-smoke.yml` runs `backend/smoketest --skip-db --strict-addr` against the cloud
test stack (TLS, sealed) (`REMOTE-SMOKE.md`). Scheduled runs: `48774350918` (2026-12-11),
`48970867124` (-12), `49094005619` (-13), `49260087180` (-14), all success; five manual runs on
2026-12-09 and -10 also passed. Limits: DB legs skipped by design; the target is the test stack,
not a tenant; the cron is `17 22 * * *` (22:17 UTC) while the scheduled runs were created between
09:41Z and 11:51Z, a delay no source explains; the 2026-12-14 run joined `map_01` once at 09:59:53Z
in the middle of the I3-WAN soak (WAN §7).

### 4.7 Seven-day burn-in (R8) — FAIL over 168 h on R2 (the shortened 97 h window passed)

Record `docs/measurements/2026-12-17-burn-in.md` (pre-registered 2026-12-17; results in section 9;
evidence in `docs/measurements/2026-12-17-burn-in/`; analyzer `deploy/host/burn-in-analyze.py`). The
question was whether the manual stack `rpg-mmo-meta` on the cloud test VM runs seven days with no
unplanned restart, a passing nightly smoke every night, an off-host backup at least every 26 h, and a
working restore of the newest set on day 3-5.

**Verdict, shortened.** The owner decided on 2026-12-21 to run phase 2 early. The cut is
`2026-12-21T03:02:40Z` = START + 97 h: **97 h of 168 h (57.7%)**. Over that window the analyzer
printed **PASS**, exit 0, for all five rules:

| Rule | Verdict | Evidence |
|---|---|---|
| R1 Nightly smoke | PASS | 5 scheduled runs, 4 required (`floor(97 / 24)`), none bad or in progress |
| R2 Zero unplanned restarts | PASS | 22 in-scope events, all PLANNED by 5 CD deploys; 0 unplanned. No in-scope `restart_policy`, `oom`, `disappeared` or `host_reboot` event; Postgres and Redis never restarted |
| R3 Hourly coverage | PASS | 97 of 98 slots (98.98%), no gap over 2 h |
| R4 Backup interval | PASS | 4 successful completions, longest interval 24.04 h against 26 h |
| R5 Restore spot-check | PASS | run `20261220T061115Z-231151-30599`, set `20261220T032133Z`, 11 of 11 checks, 26 s total (information, not an RTO) |

The same data without `--cut` reads **INCOMPLETE** (R1, R3 and R4 open because the window is open). An
earlier version of the analyzer printed a false R4 FAIL in that case; it was fixed in phase 2 (record
9.7).

**Verdict, seven days (addendum, run 2026-12-24).** The addendum (record 9.9 and 9.10) ran the
pre-registered window of 168 h with the pre-registered rules. The analyzer printed **FAIL**, exit 1:

| Rule | Verdict | Evidence |
|---|---|---|
| R1 Nightly smoke | PASS | 7 scheduled runs, 7 required, none bad or in progress (the run created 2026-12-24T02:38:18Z is after END) |
| R2 Zero unplanned restarts | **FAIL** | 110 in-scope events, 105 PLANNED, **5 UNPLANNED**: `manual_start` `rpg-gameserver` at 2026-12-21T04:05:21Z (G5 DC1 re-run; the covering CD run's deploy job was skipped) and at 12-22T19:05:16Z (`i4b-dc1-cells` run); `appeared` `rpg-tenant-scrape` 12-23T04:42:26Z (cause not attributed); `restart_policy` `rpg-tenant-watch` 12-23T17:00:39Z (disk-full incident); `manual_start` `rpg-lgtm` 12-24T00:01:33Z (Prometheus recovery). The analyzer alone counts 3; two were reclassified by the reviewer rule of record section 4 item 1 |
| R3 Hourly coverage | PASS | 168 of 169 slots (99.408%), no gap over 2 h |
| R4 Backup interval | PASS | 7 successful completions, longest interval 24.04 h against 26 h |
| R5 Restore spot-check | PASS | unchanged, run `20261220T061115Z-231151-30599` |

The shortened PASS of 97 h is **not revised for its 97 h**: all five unplanned events lie after the cut
and none lies in the 55 minutes before it. It is **not confirmed for seven days**. Quote the result as
"FAIL on R2 over 168 h; PASS for the first 97 h".

The disk reached 0 B free at about 2026-12-23T17:02Z during image builds of other lanes. Prometheus inside
`rpg-lgtm` stopped and stayed down to 2026-12-24T00:01Z (the container health check does not cover it):
14 collector errors in seven snapshots, alert data and time series for about 7 h lost. The hourly sampler
never read 100% (87% at 17:07:52Z, after the prune): it missed the peak. The effect on R2 is two of the five
events.

An analyzer defect found in the addendum: the first run printed a **false R2 PASS** (110 planned, 0
unplanned) because GitHub had moved `updatedAt` of 89 old `cd.yml` runs to 2026-12-21 to 2026-12-24, which
made planned windows of about 100 days. The analyzer now rejects a run longer than 6 h
(`--max-deploy-run-hours`); record 9.10.7.

**Limits of this verdict.**

- **The 97 h PASS is not the seven-day result.** It covers 97 of 168 hours (the last 55 minutes before the
  cut have no snapshot) and it is quoted only as "PASS for 97 h". The seven-day result is FAIL on R2.
- **The collector is still running on the VM.** The addendum changed nothing there; uninstall (record
  section 10 step 8) is the run lead's step.
- **One stack on one shared VM.** No tenant stack is covered: no tenant restart, backup, alerting or
  smoke (record 1.1; 4.2 and condition A still apply). The R2 FAIL comes from that sharing: other lanes'
  load and a disk-full incident, not from a restart of Postgres or Redis.
- **Planned is not "no downtime".** CD recreated the gateway and both game servers in 5 intervals (6
  deploys) up to the cut and in 17 intervals (18 deploys) after it. R2 classifies those as planned.
- **Open finding: `rpg-tenant-watch` is down** (exited, code 1, since 2026-12-23T17:00:39Z; the exit cause
  was not read).
- **Wrong expectations are marked in record 9.6.** The nightly run is created 00:57Z to 02:24Z, not
  09:41Z to 16:02Z as 4.6 and the pre-registration state. The disk alerts did not fire the whole
  window: the root disk reached 100% on 2026-12-17 at 04:07Z before the owner grew the volume from 30
  GB to 50 GB, CD run `49968014786` failed with `No space left on device`, and the alerts fired again on
  2026-12-20 at 82% to 86% when other lanes filled the disk. `GatewayRedisUnreachable` never appeared
  (#578).
- **Two Prometheus targets (`gateway`, `gameserver`) were down for the whole window**, and the game
  servers export no `process_start_time_seconds` row, so their restart evidence is the collector only.
  The cause of the down targets was not investigated.
- **Backups.** R4 shows the timer's service exited successfully about every 24 h. It is a schedule, not
  the age of data at a loss, and only one set was restored.

**What it gives the SLO draft (backlog 10.7, `hosting-platform` `docs/slo.md`).** Evidence for the "Backup
RPO, host-level set" row (interval 24 h 2 min 12 s against the 26 h target, now over 168 h with 7
completions) and for the host-level part of "Backup frequency". The R2 FAIL does not touch these rows. It does **not** measure alert delivery, RTO, retention, support or the status page,
and it supports **no availability percentage** (`slo.md` section 4). Record 9.11 lists the cells the
`hosting-platform` owner may update.

---

## 5. Product readiness for the concierge pilot

Statements of the K1 brief were checked against the sources. Corrections are in bold.

| Statement | Sources say | Verdict |
|---|---|---|
| Starter 1x25 can be sold | TIER-SIZING §4.2: "fully covered" for G1, G2 at the declared mix, G7; G3 open, G5 partly met. ADR 0001 §6 says a plan is sold as resources and features, never as players, until the measurements exist (quoted by backlog "How to read") | **Yes, as one map-server container.** Do not print "25 players" in an offer: it is a tested cell, not a limit (ADR-7) |
| Plus 1x50 can be sold | Owner decision 2026-12-14 (TIER-SIZING §4.3 item 2). G1 and G2 pass at 50 | **Yes, with the smaller G1 margin signed** (decision D4 below) |
| Standard needs #566 and the co-hosted run | Provisioning is merged (TIER-SIZING §4.2.1) but issue #566 is open; #557 is measured, fixed and closed; TIER-SIZING §4.3 item 1: before the first Standard customer, close the two-container loaded run. **The run was attempted 2026-12-21 with result FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading** (`q2co-20261221-s4-B-r1`, `map_01`, 3 overruns; other rules passed; no co-hosting effect counted; control formally not valid), so it is still open. **The owner also decided on 2026-12-14 to offer Standard "with the per-container numbers only" until then** | Not for sale at pilot start. The co-hosted run has not passed |
| Self-service sign-up cannot be sold | Backlog §4: E6 6.3-6.7 below the line; StudioHub has no public sign-up, no email-sending code, no password reset (backlog §0 finding 2) | Confirmed |
| Billing cannot be sold | Backlog §4: E7 all below the line; payment provider, legal entity and prices are open owner decisions (backlog §5 items 1-3). Lemon Squeezy shuts down 2027-03-31 (backlog §0 finding 8). **Automated billing only:** a pilot first charge by hand-made invoice still needs a named selling entity (backlog §5 decision 3, blocks E7 and E9) and the E9 9.1-9.3 documents (condition 8) | Confirmed |
| Hub deploy of customer logic cannot be sold until L12b | **Not correct as stated.** L12b (ClickUp 86ez0fh61) is a re-run to fix probe attribution and phase timestamps, not an unblock. The blockers are hosting-platform#6 (no server implements builds, releases, rollback) and StudioHub#15 (VM Hub has no hosting integration). L12 acceptance is NOT MET | Not for sale; needs those two issues, then L12 repeated through the Hub. L12b ran on 2026-12-17 and stayed BLOCKED at the Hub gate (`deploy/docs/drills/2026-12-17-sgl-e2e-l12b.md`); only an operator-fallback recapture ran (damage 8 to 16 to 8, both SGL refusals, deploy 7.1 s, rollback 7.6 s) |

**What can be sold, exactly:** one or two operator-provisioned tenant stacks per customer
(`tenant.sh provision`) on the engine's default game server image, one map-server container each
(Starter or Plus), with the operator doing every deploy, rollback and backup by hand, under a
pilot contract that accepts pilot-grade isolation (ADR 0001 §2 trigger 5; backlog §4).

**What is not sold, and why:** Standard (#566 open, the co-hosted run FAILED P2 on 2026-12-21 and has no passing cell); R1 customer
`Shared.GameLogic` and M1 meta-only (no builder, backlog §0 finding 6; M1 has no meta-only
profile); self-service and billing (below the MVP line); Hub deploy and integration-hosting
(no platform server; "verified against the module's fake hosting platform only",
`StudioHub/docs/guides/hosting-game-logic.md`); any capacity, CCU or price statement (ADR-7;
ADR 0001 §6); a "backed up" claim for a tenant until O2/O3 are met for tenants (ADR 0001 §5).

**Hub (K1 "Hub deploy").** StudioHub runs on the AWS VM at `https://16-178-84-194.sslip.io`
(deployed 2026-12-09, ClickUp H2). The public site is not deployed; MFA was not yet enrolled; it
shares the VM with the game stack (`studiohub-aws-vm.md`). For the concierge pilot the Hub is an
operator tool. Customer accounts are an E6 task (6.1, 6.2, 6.9) that the backlog places above
the line; "StudioHub reachable by customers" is a listed human step, "not estimated"
(backlog §4).

**Pilot data conditions.** Export is operator-run; no purge exists; the backlog's condition is
"no pilot tenant is deprovisioned in the MVP window" (backlog §4 below-the-line table, E9). A
tenant's `deprovision` keeps volumes and `down --volumes` deletes data with no backup step
(`TENANTS.md`).

---

## 6. Recommendation

### Verdict: **CONDITIONAL GO** for the concierge pilot, Starter and Plus on the default engine image. **NO-GO** for everything else in section 5.

**Why not a plain go.** Three items the K1 checklist names are FAIL or OPEN today with no
mitigation in the code: TLS on tenant stacks (S3, #564), exposed ports (S5, #560) and tenant
isolation (S6, density bracketed on one host shape but the tenants-per-host number is still open: owner decision D3 sets it; condition 9 is closed for the harness path by r4, run `iso-r4-20261215-r1`). Alerting delivery (O1) is now drilled on the test stack (every rule
once, 28 of 28 notifications accepted by Discord, 2026-12-14), but a tenant has no alerting at
all (#567). ADR 0001 §5 forbids selling a tenant as backed up before a
tenant restore is drilled (O2, O3). **Why not a no-go.** The measured cells for Starter and Plus
pass their gates with controls (G1, G2, G7); the hold claim passes on the Go-bot matrix (G5); the
release, rollback, DR and nightly-smoke drills passed with numbers; and the pilot is by design
small, operator-run and contracted. The open items have named issues and the backlog already
schedules most of them inside the MVP line.

### 6.1 Conditions

**A. Before the first pilot tenant carries a customer (blocking).**

1. **Exposed ports (#560).** Bind Postgres, Redis, Nakama console, metrics and gRPC to loopback
   or add `DOCKER-USER` deny rules, and add the preflight check, **or** record, per pilot host,
   a provider-firewall review that lists the open inbound ports (only the gateway, Nakama API,
   the game UDP ports and the TLS endpoints). Evidence: the preflight output or the firewall
   listing, in a drill or deploy record.
2. **TLS on the tenant path (#564).** Implement tenant gateway and Nakama TLS with matching
   smoketest pins, and prove it on a tenant stack. There is no waiver in this review: ADR-22
   decision 8 forbids shipping the sealed model on a plaintext gateway hop and ADR-25 §3 says
   server identity cannot be authenticated over one (section 3.3). A launch without #564 needs
   a recorded amendment of those two ADRs first and a written disclosure to the customer of the
   missing server-identity protection; this review does not recommend it. Also,
   `GAMESERVER_SEALED=require` is set on every tenant (S2) and the pilot procedure says so.
   *Status 2026-12-15:* the pilot procedure (`deploy/docs/PILOT-ONBOARDING.md` step 3) now
   provisions every tenant with TLS on by default and `GAMESERVER_SEALED=require`, and step 4 hands
   the customer the certificate pins. The live dry run on the cloud test VM did not happen (SSH
   unreachable, `deploy/docs/drills/2026-12-15-pilot-onboarding.md`): only the local `provision` dry
   run passed, so the procedure is unproven on a tenant stack and this condition stays open.
3. **Tenant backups and a tenant restore drill (ADR 0001 §5).** Tenant-aware off-host encrypted
   backups running (backlog E10 10.5) and a tenant restore on a second host timed (10.6), with
   the DR numbers recorded at realistic data size and the SLO document (10.7). The backlog keeps
   E10 10.5 to 10.7 above the MVP line (backlog §4), and ADR 0001 §5 forbids selling a tenant as
   "backed up" before that drill. Backlog §5 decision 10 is not a waiver for this: it covers a
   customer declining a data export. Selling the pilot without tenant backups would be a
   **proposed change to the MVP cut line** that needs the owner's explicit approval; this review
   does not make that proposal. If the owner approves it, the offer says "not backed up" in
   writing.
4. **Key custody.** A second age recipient and a second identity copy held by a different
   person (`DISASTER-RECOVERY.md` "Encryption"; drill §3 gap 8).
5. **Alert delivery.** Set the Discord webhook on every environment that carries a pilot or its
   tooling, fire each of the 13 rules once (or the synthetic route plus the per-rule table) and
   record the result; fix or document the `GatewayRedisUnreachable` false positive on compose;
   decide how a tenant is watched without Prometheus (#567) before the first tenant, in writing,
   even if the answer is a manual check list.
   *Status 2026-12-14:* the 13 rules were fired once on the test stack, and Discord accepted
   every notification (`deploy/docs/drills/2026-12-14-alerting.md`). The false positive is
   filed as #578. The owner's display check passed on 2026-12-14. Still to do: the webhook on every other
   environment, the drill under load (#579) and tenants (#567).
   *Note 2026-12-15 (tenants, #567):* the decision is written (`deploy/docs/TENANTS.md`, "Decision:
   how a tenant is watched": a host-network `/status` probe feeding the platform Prometheus, rules
   `TenantGameServerDown`, `TenantGatewayDown` and `TenantWatchStale`, routed to the existing Discord
   receiver). The live drill record is `deploy/docs/drills/2026-12-15-tenant-watch.md`. The capacity
   columns half of #567 is owned by the Sprint 4 Fleet manager epic.
6. **Tenant deploy path.** Fix #561 (smoketest secrets) and #562 (Nakama plugin check) or put
   the workarounds in the operator runbook (`TENANTS.md` or `RUNBOOK.md`), and run one tenant
   deploy and rollback end to end after the fix.
7. **No player-count promise.** The pilot contract and offer name resources (one map-server
   container, memory, CPU) and no CCU or players-per-server figure (ADR-7; ADR 0001 §6).
   *Status 2026-12-15:* `deploy/docs/PILOT-ONBOARDING.md` step 6 is a contract checklist that lists
   resources only and forbids a CCU, player-count or availability figure. It was reviewed against
   ADR 0001 and this condition in the drill record, not executed; the contract itself is not written
   and condition 8 is still open.
8. **Selling entity and pilot legal documents.** The owner names the entity that sells and signs
   the pilot contract (backlog §5 decision 3, which blocks E7 and E9), and the terms of service,
   privacy policy and data processing agreement template exist (backlog E9 9.1-9.3, inside the
   MVP line; "exist before the first charge", backlog §E9 Goal). Lawyer work; this review does
   not decide it. Only the automated billing (E7, below the MVP line) and the payment provider
   (decision 2) are deferred; a hand-made invoice or payment link still has a seller.

**B. Before the second pilot tenant on the same host (blocking for density).**

9. **Isolation.** Run the live noisy-neighbour harness on a scratch host (ClickUp J1) and record
   it, or the owner fixes the number of pilot tenants per host in writing and accepts ADR 0001
   trigger 5 (decision D3). No tenants-per-host number is set in any source; the 2026-12-16 UTC
   density run measured a bracket for one host shape (see the density status below), which is
   evidence for D3, not the number.
   *Status 2026-12-15:* the live run was done and recorded in
   `backend/deploy/docs/drills/2026-12-15-isolation-live.md` (run `iso-live-20261215-r3`),
   verdict **FAIL**: 80 metric PASS, 10 FAIL (B's Postgres and Redis probe latency past the
   provisional 20% / 10 ms bound in the `cpu`, `pgbench` and `redis` phases), 16 probe PASS,
   0 NOT_MEASURED. Tick, gateway RTT and cross-tenant refusal passed. **Condition 9 stays OPEN:**
   evidence points mostly to docker-exec/client-start overhead on a contended host (about
   60 ms baseline probes, B game-Postgres CPU samples 0.00-0.02%, both database probes rising
   together even when A stresses only one database), but no in-container latency was measured.
   Some of the FAIL may be real latency B's services would see; attribution is incomplete and
   the harness path is not closed. Next run: persistent in-container service probes and
   per-phase timed `docker exec <B-container> true` controls, optionally with explicit A CPU/I/O
   limits and thresholds fixed beforehand. Owner decision D3 (tenant count in writing and
   acceptance of trigger 5) remains the alternative; this run sets no tenants-per-host number
   (see 3.6).
   *Status 2026-12-15, r4:* run `iso-r4-20261215-r1`, record
   `backend/deploy/docs/drills/2026-12-15-isolation-r4.md`. The closing rule fixed before the
   run (every persistent in-container B latency median and p95 PASS in every phase) is met: 24
   of 24 inner checks PASS, zero failed inner probes, zero NOT_MEASURED; Postgres inner p95
   peaks at 0.177 ms and Redis at 0.133 ms. **Condition 9 is CLOSED for the harness path.** The
   10 exec-probe FAILs remain in the record, and the exec-only controls rose with them. The
   in-container bounds are dominated by the 10 ms floor (baselines about 0.05 ms), so they rule
   out 10 ms stalls only within the sampled windows, not relative rises (for example `pgbench`
   Postgres inner p95 0.079 to 0.124 ms). Each inner batch is 20 back-to-back queries of about
   0.05 ms, about 1-3 ms of wall time in a 30 s phase; stalls outside those windows are not
   measured. This is a limit of the evidence, and CLOSED still follows from the stated rule; B was idle, bursts were 20 samples, the optional CPU-limit arm was not
   run, and the tenant scripts expose no I/O limit (finding). Owner decision D3 is unchanged:
   no tenants-per-host number is set by this run.
   *Status 2026-12-17, density:* the density run (`dens-20261217-*`, record
   `backend/docs/measurements/2026-12-17-tenant-density.md` §14, summary in 3.6) bracketed Starter
   stacks on one dedicated `c7i-flex.large` (2 vCPU / 3 812 MiB): **6 loaded last pass / 7 first fail
   (tick), 9 idle last pass / 10 first fail (Docker address pool)**. It is a bracket for one shape
   and mix, not a capacity (ADR-7) and not an isolation verdict; it does not change the status of
   condition 9. The owner's tenants-per-host number (D3) is still not set. The hosting plan's
   two-tenants-per-host assumption is not contradicted by it (`n02-p025-r1..r3` passed).
10. **Disclose or close G3 and G5 gaps.** Either close them with evidence or the pilot contract
    names them as unmeasured (decision D5).
    *Status 2026-12-22, G3:* the rendered-client S09 now exists. Attempt 6, run
    `20261222T040831Z-S09-hnio` (owner workstation, announced window, hook C4 player), PASSED:
    15 pass, 0 fail, 0 inconclusive, 2 info, pass rule D4 met, `cross_client_convergence` PASS
    (p95 0.0037, max 0.8877), largest gap 221.1 ms, #473 did not reproduce in that hour (record
    `docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.10.1, §9.10.5, §9.10.6). The record
    calls it evidence for closing G3 and #473; **closing stays the owner's decision and G3 stays
    OPEN until then.** The host was not the #506 clean host; one hour, one run, three clients, no
    capacity claim. Attempt 5 (`20261221T191118Z-S09-see7`) was INCONCLUSIVE (no hook C4). The G5
    Unity-client reconnect cell is unchanged and still open; this status does not touch G5.
11. **Close #557 and run the co-hosted load** before any second map-server container per tenant
    is promised (Standard; #566).
    *Status 2026-12-21: OPEN, not done.* #557 is measured, fixed and closed (TIER-SIZING §4.3,
    2026-12-15). The co-hosted load ran once on a throwaway Standard tenant (25 + 25 sealed bots,
    shared `m7i-flex.large`) with result **FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading**: `map_01` counted 3 tick overruns in one 60 s window
    (`q2co-20261221-s4-B-r1`, P2 allows 2). Every other rule passed on both containers in the three
    valid B runs (`q2co-20261221-s4-B-r1..r3`, tick p99 2.55-4.13 ms against 8.33 ms), and the control
    rule counts no co-hosting effect, so the failure is not attributed to co-hosting. The control is
    formally not valid (drift check failed by 0.5 points of host busy, `q2co-20261221-s4-c0-r2` against
    `q2co-20261221-s4-c0-r1`) and the host read 71.0% busy with no player, mostly `dockerd` serving the
    samplers, not separated. The final wording is **FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading.** Record `backend/docs/measurements/2026-12-21-q2-cohost-load.md` sections 8-10.
    *Status 2026-12-22: still OPEN, not done.* The repeat with the redesigned cgroup-file samplers ran as
    session 5 (`q2co-20261222-s5-*`; four earlier attempts stopped on helper or SSH defects before any timed run)
    with result **INCONCLUSIVE under its 11.3 rules**: three valid B runs (`q2co-20261222-s5-B-r2..r4`) passed
    P1-P10 on both containers with 0 overruns (tick p99 2.30-4.13 ms against 8.33 ms), but the fixed drift check
    and the sampler-share bound failed on a host about 99% busy before the tenant existed, so the control is
    invalid and there is no passing cell. Record `backend/docs/measurements/2026-12-21-q2-cohost-load.md`
    sections 11-13; #566 stays open. Next: a repeat on a host without a co-resident CI job, with a share
    statistic that is stable under a bursty host. No capacity, CCU or price follows (ADR-7).

**C. During the pilot (tracked, not blocking).**

12. ~~G6: one loadtest leg through the gateway (login, enter-world, join) with `docker stats` on
    every container.~~ **Done 2026-12-15, PASS** (auth p99 3.67-4.91 ms against `< 100 ms` in twelve
    of twelve valid cells at 25, 50 and 100 players, ramp and churn, two repeats each;
    `g6-ramp-p25-r1-20261215T214045Z` ... `g6-churn-p100-r2-20261215T223405Z`;
    `docs/measurements/2026-12-16-g6-gateway-leg.md` §7). The shared-service footprint under load is in
    TIER-SIZING §1.4. Still open: Nakama login under load, the limiter-on path with many source
    addresses, a WAN path, the Unity client's login.
13. ~~G1: A/B of the pre- and post-engine-hooks images, and a run on a dedicated host
    (`READINESS-GATES.md` §3).~~ **Done 2026-12-16, CLOSED under the stated rule** (record
    `docs/measurements/2026-12-16-g1-ab.md` 3.9 and §8: three valid runs each of A and B at 25, 50 and 100
    players in one session, interleaved, image id and revision label verified in 33 of 33 runs; both idle
    controls valid and the drift check holds; only `g1ab-gs` ran on the server host; the attribution
    statement is written). 33 of 33 runs pass both thresholds, no counted A/B difference at any level, p99
    4.59 ms (4.45-4.60) at 100 players for current develop on the dedicated host against 7.36 ms
    (6.57-7.90) in I1 (`g1ab-20261216-b-p100-r1..r3`, `i1-20261210-p100-r1..r3`); dedicated instance
    `i-06c39713c4bc8202d` ran 15:52:37Z to 17:25:47Z and is stopped; this session paused no runner. The
    shared VM's runner `cuvara-vm-1` was nevertheless found stopped from 16:34Z (during `a-p025-r3`) and
    restarted at about 17:25:41Z, both by an actor the record does not identify, with an orphaned job shell
    left running (record §4.3), and the session cleared the shared VM's apt caches (498 MiB, 15:41:20Z,
    a departure from rule 2.2; record §4.2 deviation 4, §9). **G1 stays
    CONDITIONAL:** other CPU shapes, the multi-container sweep, real combat and the 8.33 ms decision stay open,
    and no failing level was reached, so there is no bracket on the dedicated host. **Caveats of the
    reading** (record §4.2, §4.3, §4.5, §7.2, §7.4, §9): images were built on the shared VM, B came from
    build cache and the shared VM's apt caches were cleared first (498 MiB; command and approval not
    recorded; its root volume ends at 95% used, 1.6 GiB free); the runner stop above sits on the generator VM and is confounded with level (all 100-player
    runs ran with it stopped); the driver scripts changed after the pre-registration and `analyze.py` was
    last written mid-session, none shown to alter a result (§4.5); five runs sit in one time-localised
    excursion (+13-16% tick mean, all images alike at 50 players); the co-tenant attribution is by
    elimination across five simultaneous differences.
14. ~~Measure the #545 fix (graceful and abrupt churn with a 25-player simultaneous release).~~
    **Done 2026-12-15, PASS on all six cells** (control, graceful and abrupt, two repeats each):
    150 of 150 burst players persisted exactly, 0 retries, 0 failed saves, 0 `53300`, peak 5
    `gamestate` connections against the limit of 20 (`churn545-c0-r1-20261215T180049Z` ...
    `churn545-c2-r2-20261215T190944Z`; `docs/measurements/2026-12-15-churn545-fix.md` §7). Not
    measured there: the Unity client, the retry path, bursts above 25, dungeon holds.
15. ~~Migration release drill (previous image against a newer schema) and a revert-based client
    rollback (`RELEASE-RUNBOOK.md` "Not drilled").~~ **Done 2026-12-16** for the migration drill:
    the previous image ran against schema 5 with a passing sealed smoke and a persisted player
    row, VM restored and hold cleared (`drills/2026-12-16-migration-release.md`). Client revert
    dry run done for the isolated revert and package-pin checks
    (`drills/2026-12-16-client-revert-rollback.md`). **Remaining:** (a) normal boot calls
    `MigrateAsync` with `NullLogger`, so the "database has migration N ... which this binary does not
    contain" warning is never logged when an older image runs on a newer schema (open follow-up for
    server-realtime/server-services, not fixed); (b) the client revert covered only an SGL-only pin
    bump (`9aa26c2`), so a DOTS-sample and newer-API revert is untested, and Unity compile and client
    CI are NOT_RUN (owner step in the client record).
16. Record whether the CD stack's alert webhook is set, and decide whether `test-cloud` keeps no
    required reviewer once a pilot shares the VM (decision D6).

### 6.2 Decisions the owner must sign

| # | Decision | Recommended default | Basis |
|---|---|---|---|
| D1 | Accept CONDITIONAL GO for the concierge pilot, with conditions 1-8 blocking | Yes | This section |
| D2 | Tiers that launch first: Starter and Plus; Standard not | Starter and Plus | Backlog §5 item 5; TIER-SIZING §4.3; #566 |
| D3 | Pilot isolation: accept, per contract, a shared kernel on one VM (pilot-grade isolation); set the tenants-per-host number. Tenant TLS (#564) is not part of this decision: it is a launch blocker (condition 2) | Accept per contract; the host count is the owner's number. Evidence now exists for one host shape (Starter stacks, dedicated `c7i-flex.large` 2 vCPU / 3 812 MiB: 6 loaded last pass / 7 first fail on tick, 9 idle last pass / 10 first fail on Docker address pool; `dens-20261217-*`, density record §14), not a capacity (ADR-7) | ADR 0001 trigger 5; backlog §5 item 8; S6 |
| D4 | The 8.33 ms tick threshold (ASSUMPTION) and the smaller G1 margin of Plus | Keep 8.33 ms as the working gate; sign the margin | `READINESS-GATES.md` §3 G1; TIER-SIZING §4.1 |
| D5 | Residual G3 and G5 risk disclosed to pilot customers | Disclose in the contract | G3, G5 |
| D6 | `test-cloud` without a required reviewer while pilots share the VM | Keep the hold procedure; revisit when a pilot is live | O5 |
| D7 | Launch offering: full stack, default engine image (not R1, not M1) | Default image | Backlog §5 item 4 |
| D8 | Second VM and hosting region (needed for the tenant restore drill) | The owner creates the VM on day 1 of the sprint | Backlog §4, §5 item 9 |
| D9 | Backup interval, retention, key custody, and the wording of the data-export waiver (backlog §5 decision 10 covers a customer declining an export, not a missing backup) | See conditions 3-4 | Backlog §5 item 10 |
| D10 | Support hours and on-call for the pilot | A manual notice by email, no status page | Backlog §5 item 11, §4 below the line |
| D11 | Selling entity for the pilot contract and invoices, and the lawyer-reviewed pilot terms, privacy policy and DPA (condition 8) | The owner names the entity before the first charge; lawyer work starts on day 1 | Backlog §5 item 3, E9 9.1-9.3 |

Pricing (backlog §5 item 1), the payment provider (item 2) and automated billing (E7) are not
needed for the concierge pilot's first tenant and remain open. The selling entity (item 3) and
the pilot legal documents are needed before the first charge (condition 8, D11).

---

## 7. Owner sign-off

This block is blank. It is filled by the owner, not by the review.

| Field | Entry |
|---|---|
| Name | Project owner |
| Date | 2026-12-14 |
| Decision (go / conditional go / no-go) | Conditional go for the concierge pilot (section 6) |
| Conditions accepted (list the numbers from section 6.1) | 1-16, as written |
| Decisions signed (list D1-D11, with any change to the default) | D1-D11, all at the recommended default |
| Exceptions or added conditions | None. Pricing, the payment provider and the selling entity stay open (backlog §5 items 1-3); the run lead proposes options to the owner |
| Signature | Owner approval given in the owner's chat with the run lead on 2026-12-14 ("I agree to all"), recorded here by the run lead |

**Condition status at signing (2026-12-14).** Condition 1 (#560): loopback binds merged in
PR #582, the CD rollout fix in PR #583. Condition 2 (#564): tenant TLS merged in PR #575.
Condition 5: the owner's display check is done (`deploy/docs/drills/2026-12-14-alerting.md`
§2.3); the webhook on other environments, #579 and #567 stay open. Conditions 3, 4, 6 and 8 are
open.

---

## Appendix A. Where the sources disagree with each other or with the brief

1. **Hub deploy and L12b.** The brief says Hub deploy of customer logic cannot be sold "until
   L12b". The L12 record lists L12b as a probe and timing re-run (`drills/2026-12-14-sgl-e2e-l12.md`
   §9). The blockers are hosting-platform#6 and StudioHub#15 (L12 stays open "until then").
   L12b ran on 2026-12-17 (`drills/2026-12-17-sgl-e2e-l12b.md` §9): the Hub leg is BLOCKED at the gate
   (hosting-platform `7dfd9ea`: `http/index.ts:460` answers 501, `runner/tenant/executor.ts:157`
   refuses build, release and rollback). The operator-fallback recapture passed on the rule change,
   the rollback and both SGL refusals; target attribution in the probe is still open.
2. **`TIER-SIZING.md` §5.5 is stale.** It lists #544, #545 and #546 as open issues. All three
   are closed on GitHub (2026-12-14T11:43Z, 09:39Z, 09:19Z) and `READINESS-GATES.md` G5 already
   reflects the re-runs. `TIER-SIZING.md` §2.1 G5 row also still reads "hp/position continuity ... FAIL, harness issue".
3. **ADR 0002 §7 "Today" column** says no read-only root, no `cap_drop`, no `security_opt`, no
   pids limit. `SECURITY.md` and `docker-compose.yml` set them. The ADR is behind the code.
4. **ADR 0001 §5** says the off-host scripts are "not merged" on `feat/deploy/hosting-w3`, and
   **ADR 0001 §6** says READINESS-GATES G1 "No valid reading exists". Both are old: the scripts run on the test VM and
   I1 gives a bracket (for one container shape).
5. **Idle memory of `map_01`:** 109-115 MiB (`RUNBOOK-CLOUD-VM.md` §0 A7, `eea53a7`) against
   17.2-27.8 MiB (I1 idle controls, `7f3ded9`). No source reconciles them (G7, #557).
6. **Backlog owner decision 5** ("which tiers launch first") is open in the backlog while
   `TIER-SIZING.md` §4.3 records the owner decision of 2026-12-14 that Standard is offered and
   Plus exists. This review treats the tier launch order as decision D2 for the signature.
7. **#455 and #445** are open with text that no longer matches the repository (Alertmanager
   exists; the newest CD run succeeded). They are not closed by this review.
8. **No "L11" document.** The brief names "least privilege for customer code (L11)"; no file in
   the three repositories carries that id. Section 3.7 maps it to ADR 0002 §7 and `SECURITY.md`.
9. **Nightly smoke schedule:** the cron says 22:17 UTC; scheduled runs were created at 09:41Z-11:51Z.
10. **`hosting-platform` has no `origin/develop`:** the backlog was read from `main`; the backlog
    itself cites `rpg-mmo-server` `origin/develop` c65c1820 for its capacity statements.

## Appendix B. Sources, run ids and issues read

**Files, `rpg-mmo-server`:** `backend/docs/READINESS-GATES.md`; `TIER-SIZING.md`;
`RELEASE-RUNBOOK.md`; `ARCHITECTURE-DECISIONS.md` (ADR-7, ADR-22/23/25 headings, ADR-35 heading);
`docs/measurements/README.md`, `2026-12-09-load-d1.md`, `2026-12-10-load-i1.md`, `2026-12-09-bandwidth-i2.md`
(through `READINESS-GATES.md` G2), `2026-12-09-soak-i3.md` (through G3), `2026-12-09-churn-i4.md`
(through G5), `2026-12-14-churn-546.md`, `2026-12-14-graceful-544.md`, `2026-12-14-soak-wan-i3.md`, `2026-12-20-g3-owner-ws-soak.md` (§9.7, §9.8, §9.9, §9.10, G3 attempts 3 to 6),
`2026-12-16-g1-ab.md` (G1 A/B and dedicated host), `2026-12-17-burn-in.md` and its evidence directory
`2026-12-17-burn-in/` (R8, section 4.7), `internet-smoke-a5a6.md`; `backend/deploy/docs/TENANTS.md`, `TENANT-ISOLATION.md`,
`DISASTER-RECOVERY.md`, `SECURITY.md`, `MONITORING.md` (Alerting), `RUNBOOK-CLOUD-VM.md` (§0, §5,
§12, §13 headings), `CICD.md` (test-cloud), `REMOTE-SMOKE.md`, `drills/2026-12-09-dr-drill.md`,
`drills/2026-12-10-release-rollback.md`, `drills/2026-12-10-release-verification.md`,
`drills/2026-12-14-sgl-e2e-l12.md`; `backend/deploy/CHANGELOG.md`, `monitoring/alerts.yaml`,
`.github/workflows/{cd,nightly-remote-smoke,restore-drill}.yml`, `tenant/provision-tenant.sh`,
`docker-compose.yml:675`, `.env.example`.

**Files, other repositories:** `hosting-platform/docs/rental-mvp-backlog.md`,
`docs/decisions/0001-hosting-service-model.md` (§2, §5, §6), `docs/decisions/0002-customer-game-logic-deploy.md`
(§7, Consequences); `StudioHub/docs/operations/studiohub-aws-vm.md`,
`docs/guides/hosting-game-logic.md`, `docs/guides/backup-restore.md`, `docs/guides/security-review.md` (header).

**Run ids cited:** `i1-20261210-p025`, `p050`, `p100`, `p125`, `p150`, `p200` (`-r1..r3`),
`i1-20261210-c0-idle-r1`, `-r2`; `g1ab-20261216-{a,c,b}-p{025,050,100}-r1..r3`, `g1ab-20261216-b-p100-r4..r6`,
`g1ab-20261216-b-nocap-p100-r1..r3`, `g1ab-20261216-c0-idle-r1`, `-r2`; `d1-20261209-r2-p025`, `-p050`, `-p100`, `-p200`; `bwi2-<arm>-<movement>-02`;
`soak-i3-cloudsoak-20261209T042551Z`, `soak-i3-cloudctrl-20261209T041457Z`; `soak-wan-i3-20261214T095017Z`;
`20261220T113919Z-S01-5mwi`, `20261220T114322Z-S01-8fgj`, `20261220T114647Z-S01-4fos`,
`20261221T081852Z-S01-kmom`, `20261221T082108Z-S01-b98m`, `20261221T082457Z-S04-agxo`,
`20261221T082714Z-S04-xivm`, `20261221T082929Z-S04-11st`;
`churn-i4-*` (via G5); `churn546-c0-ctrl-20261214T065434Z`, `churn546-c1-abrupt-20261214T070730Z`,
`churn546-c2-graceful-r2-20261214T075502Z`, `churn546-c3-abrupt-long-r2-20261214T080846Z`;
`churn544-c2-graceful-20261214T105959Z`; `20261023T071851Z-S09-i9fl`; `20261210T075635Z-A5-tls`;
burn-in `burnin-20261217` (spot-check run `20261220T061115Z-231151-30599`, set `20261220T032133Z`).
GitHub Actions runs: `48554995576`, `48555239267`, `48555453307`, `48774350918`, `48970867124`,
`49094005619`, `49260087180`, `49283697280`, `49280483854`, `49278384596`, `49273591079`; burn-in
nightly smoke `49959041819`, `50201514212`, `50424155032`, `50562177559`, `50706366730`, `50962115054`, `51227004721`; burn-in CD
`49959774909`, `49968014786`, `49979784401`, `49985332207`, `50612156167`, `50617817074`,
`50638312526`, `50646523098`, `50670660278` (addendum CD runs: `2026-12-17-burn-in.md` section 9.10.4).

**Issues:** rpg-mmo-server #205, #425, #427, #445, #455, #456, #473, #506, #507, #544, #545, #546, #550, #557,
#560, #561, #562, #563, #564, #566, #567, PR #565; hosting-platform#6; StudioHub#15.

---

# Part K3. Readiness review for the public self-service launch

**Status: SIGNED CONDITIONAL GO, 2026-12-22. The owner signed section K3.7 with a condition: the public self-service launch happens only when every hard criterion is PASS (C3, C4, C5, C7, C8/H9, H10, H11). The signature does not turn any OPEN criterion PASS. Owner decisions of that day are in section K3.6.5.** ClickUp R9 (86ez0fkhh, "K3 readiness review"), Sprint 8 list 901821927058. K3 re-grades the K1 conditions (K1 section 6.1) and the public-launch items of the rental backlog with the evidence that exists on 2026-12-22. The review itself recommends. It decides nothing, changes no gate row or gate value, and runs nothing; the decisions in K3.6.5 and K3.7 are the owner's. K1 above is unchanged except one pointer line near its top.

> Re-grade note of 2026-12-23 for C3, C5, C7 and C11: section [K3.8](#k38-re-grade-note-2026-12-23-c3-c5-c7-c11). No verdict changed.

**Rules of this review (K3).**

1. **ADR-7: no unmeasured number, no capacity.** A run id or document sits beside every number. No row states a player-count ceiling, a CCU figure or an availability percentage. The tenants-per-host figure is an owner decision, not a measurement. **No price and no amount of money appears in this part**: prices stay in ClickUp and in the payment provider (owner decision 2026-12-20, ClickUp R10 86ez0fkhj).
2. **Documentary review only.** Nothing was run on a VM, in a cluster, in a bucket or at a payment provider. A statement such as "the drill passed" is the state the cited record gave on its date.
3. **Verdict words in K3 rows: PASS, FAIL or OPEN only.** CONDITIONAL is not used. PASS means the evidence meets the item as written for the scope named in the row; a narrower scope is stated in the row and the rest is listed as residual risk. FAIL means the sources show the item is not met. OPEN means no evidence, or the source says "not done" or "NOT_RUN". A criterion with no evidence found is OPEN, never PASS.
4. **Owners.** A person is named only where a source names one; otherwise the owner is a ClickUp or GitHub id, or "Project owner" for a decision.
5. **Hard and soft.** **Hard criteria** (all must be PASS for GO): the eight K1 section 6.1 A (blocking) conditions, numbered C1-C8 below; the legal documents of backlog E9 9.1-9.3 (H9); the payment provider production account, backlog 7.8 (H10); and the domain and DNS setup, backlog 6.8 and H-S4-2 (H11). Everything else is **soft**: it is graded and its residual risk is stated, but it does not decide GO by itself.

## K3 scope

The question K3 answers: can the hosting service open to the public for **self-service sign-up and paid plans** (Starter and Plus on the default engine image; Standard is graded separately), and on which conditions. K1 answered the narrower question of a concierge pilot (owner conditional go, 2026-12-14, K1 section 7). The backlog's MVP cut line is still the **concierge pilot** (`../hosting-platform/docs/rental-mvp-backlog.md` section 4); the items it put below the line (sign-up, billing, status page, export and purge automation) were built in Sprint 5 to 8 and are graded here.

## K3 sources and refs read

| Source | Ref read |
|---|---|
| `rpg-mmo-server` (this worktree) | branch `docs/review/readiness-k3-k3-review`, base `develop` @ `bfc87af0` (merge of PR #641) |
| `../hosting-platform` | `origin/main` @ `8548311` (PR #33 merge), read with `git show origin/main:<path>` because the local working copy is stale; no `develop` branch |
| `../StudioHub` | `origin/main` @ `2667721` (PR #43 merge), read with `git show origin/main:<path>`; the local working copy is stale |
| GitHub | `gh issue list --state open` in `Cuvara/rpg-mmo-server`, `Cuvara/hosting-platform`, `Cuvara/StudioHub` (hosting-platform and StudioHub: no open issue); `gh pr view` for the PRs cited; `gh issue view` for #473, #557, #560, #561, #562, #564, #567, #578, #579, #580, #612, #455, #445. Read-only |
| ClickUp | Sprint 8 list 901821927058 (tasks R1-R10, S1, O2) and OWNER ACTIONS 86ez0g1wq (updated 2026-12-22); read-only |

**Sprint 8 tasks (all complete in ClickUp before this review).**

| Task | Result | Record |
|---|---|---|
| R1 G3 clean-host S09 (86ez0fkh9) | PASS, attempt 6, PR #641 | `docs/measurements/2026-12-20-g3-owner-ws-soak.md` section 9.10 |
| R2 G6 gateway leg (86ez0fkha) | PASS at the PR #606 baseline; re-read after E4, PASS | `docs/measurements/2026-12-16-g6-gateway-leg.md`, `2026-12-16-alloc-reserve-fix-g6.md` (PR #614) |
| R3 G1 A/B (86ez0fkhb) | no counted A/B difference, 33 of 33 runs pass | `docs/measurements/2026-12-16-g1-ab.md`, PR #615 |
| R4 #545 fix (86ez0fkhc) | PASS on 6 of 6 cells | `docs/measurements/2026-12-15-churn545-fix.md`, PR #603 |
| R5 alert drill under load (86ez0fkhd) | three rules fired, one after a fix | `backend/deploy/docs/drills/2026-12-15-alert-drill-load.md`, PR #601 |
| R6 migration drill and client revert (86ez0fkhe) | server drill PASS; Unity compile and client CI NOT_RUN | `drills/2026-12-16-migration-release.md`, `drills/2026-12-16-client-revert-rollback.md`, PR #604 |
| R7 tenant density (86ez0fkhf) | bracket for one host shape | `docs/measurements/2026-12-17-tenant-density.md` section 14, PR #619 |
| R8 seven-day burn-in (86ez0fkhg) | **FAIL over 168 h on R2** (5 unplanned in-scope events); PASS for the shortened 97 h window | `docs/measurements/2026-12-17-burn-in.md` sections 9 and 9.10, PRs #625, #635, #636 |
| R10 pricing re-check (86ez0fkhj) | owner decision 2026-12-20 (ClickUp comment); no price in any repository | ClickUp only |
| S1 secret store (86ez0fknh) | tenant secrets encrypted at rest, rotation drilled | `drills/2026-12-20-tenant-secrets.md`, `drills/2026-12-20-tenant-secrets-files.md`, PR #631 |
| O2 per-tenant logs v0 (86ez0fknj) | implemented; live tenant-host read NOT_RUN | rpg-mmo-server PR #632, hosting-platform PR #33, StudioHub PR #43 |

Drill paths in this part are under `backend/deploy/docs/drills/` and measurement paths under `backend/docs/measurements/` unless a repository is named.

---

## K3.1 Summary verdict table

Gate scope (as in K1): **the two tiers the owner committed, Starter and Plus, with 300 enemies, on the one container shape measured**.

| # | Criterion | Verdict | Evidence | Residual risk | Owner of open item | Hard / soft |
|---|---|---|---|---|---|---|
| G1 | Server tick | PASS (committed tiers, one container shape) | 33 of 33 timed runs pass both thresholds at 25, 50 and 100 players on a dedicated server host; no counted A/B difference (`g1ab-20261216-{a,b,c}-p{025,050,100}-r1..r3`; `2026-12-16-g1-ab.md` section 7.1; PR #615) | One 1-vCPU / 256 MiB shape; bots never attack; 8.33 ms threshold is an ASSUMPTION; two loaded containers on one host did not pass (C11) | Project owner (threshold) | soft |
| G2 | Downstream bandwidth | PASS (committed mix only) | `< 50 KB/s` at 25 and 50 players, 300 enemies (`i1-20261210-p025`, `p050`, `-r1..r3`); owner decision 2026-12-14 (`READINESS-GATES.md` G2) | 100 players and above fail on the same mix (`i1-20261210-p100`); accepted limit | Project owner (accepted) | soft |
| G3 | Snapshot delivery gap | PASS (see K3.2) | Run `20261222T040831Z-S09-hnio`, PR #641 (attempt 6): 15 pass, 0 fail, 0 inconclusive, largest gap 221.1 ms, `cross_client_convergence` PASS; record `2026-12-20-g3-owner-ws-soak.md` section 9.10; #473 closed 2026-12-22 | Owner workstation, not the #506 clean host; one hour, one run, three clients | Project owner (decided 2026-12-22: #506 and #507 closed as not planned, K3.6.5 D9) | soft |
| G4 | Client frame time | OPEN | No evidence found beyond `READINESS-GATES.md` G4 ("synthetic device benchmark; connected-client mode is instrument-only"); J5 real devices on a tenant stack (86ez0e6bx) unticked in OWNER ACTIONS | No product frame target, no named reference device | Project owner (device tier names); ClickUp 86ez0e6bx | soft |
| G5a | Reconnect inside the hold, Go-bot matrix | PASS (Go bots only) | 6 of 6 cells for #545 (`churn545-c0-r1-20261215T180049Z` ... `churn545-c2-r2-20261215T190944Z`, record section 7); DC1 re-run 0 hp differences in 400 samples (`g5-dc1-rerun-dc0-20261221T035158Z`, `g5-dc1-rerun-dc1-20261221T040552Z`; PR #637) | The 2026-12-14 hp miss is not reproduced and stays unattributed | none beyond G5b | soft |
| G5b | Reconnect, Unity rendered client | OPEN | Pre-registered, not run; 2026-12-25 readiness check NOT READY (R1-R3 absent, `2026-12-21-g5-unity-churn-prereg.md` section 14) | WAN, dungeon holds, map transfer, Unity downlink not covered | Unassigned | soft |
| G6 | Session lifecycle latency | PASS (auth gate, AWS test stack) | PR #606 baseline: auth p99 3.67-4.91 ms, 12 of 12 valid cells (`g6-ramp-p{25,50,100}-r{1,2}-*`, `g6-churn-p{25,50,100}-r{1,2}-*`). After E4: 100/100 admitted in the valid cells `ag6f-2gw-ramp-p100-r1/r2`, `ag6f-churn-p100-r1/r2`, auth p99 4.50-4.90 ms, 0 non-ok (`2026-12-16-alloc-reserve-fix-g6.md` section 6; PR #614; #612 closed 2026-12-16) | Nakama login read 2026-12-23 at 25 and 50, INCONCLUSIVE at 100 (`2026-12-23-g6-nakama-login.md`): gateway auth with Nakama tokens PASS in 5 of 5 valid cells (`g6n-nak-*-20261223T*`), Nakama server time per first login about 5-6 ms, client median difference +4.65 / -3.86 ms against the pre-signed control (`g6n-pre-ramp-p25-r1-20261223T101159Z`, `g6n-pre-ramp-p50-r1-20261223T102524Z`). Not covered: Nakama login at 100, returning-user login, limiter-on path with many addresses, WAN, Unity client login | none | soft |
| G7 | Memory per pod | PASS (`map_01`) | Working set 76 MiB at 25 players, 84 at 50, never OOM-killed (`i1-20261210-p025`, `p050`); `map_02` idle memory measured and fixed, #557 closed (`2026-12-15-map02-memory-557.md`) | Gateway, Nakama, Postgres, Redis never measured under load | none | soft |
| S1 | Secure defaults (tenant stacks) | PASS | Provisioner generates fresh secrets, sets `GAMESERVER_SEALED=require` unless `--no-sealed` (`tenant/provision-tenant.sh:209-211`); live tenant drills ran sealed (`2026-12-15-tenant-endpoint.md`) | Operator can opt out with `--no-sealed`; hardening measured on Docker hosts only | none | soft |
| S2 | Sealed gameplay transport | PASS (tenant stacks) | `sealed=true`, `identity_checked=true`, `server_identity_verified=true` in the tenant smoke (`2026-12-15-tenant-endpoint.md`; smoke output in `2026-12-15-tenant-restore.md`) | `binding_verified=false`; no stronger binding claim | none | soft |
| S3 | Tenant TLS (#564) | PASS | #564 closed 2026-12-14 by PR #575; pinned TLS gateway auth and pinned Nakama HTTPS PASS on a live tenant (`2026-12-15-tenant-endpoint.md`) | Pins, not a trusted certificate (see S3b) | none | hard (C2) |
| S3b | Trusted public certificate | OPEN | #456 open ("Production TLS needs a domain and a trusted certificate", ADR-23/24) | Self-signed pinned certificates are handed to the customer; a trusted certificate needs the domain (H11) | Project owner (domain) | soft |
| S4 | Secrets handling | PASS | Tenant secrets encrypted at rest with age, decrypted at deploy, delivered through tmpfs files; 0 files held a tenant secret across 11 audits, 7 rotation classes drilled (`2026-12-20-tenant-secrets-files.md`; PR #631); the nakama-class consumer gap is closed (`tenant/rotate-tenant.sh:46`, `TENANTS.md` rotation table) | Not a vault; the backup age identity has one copy (C4) | Project owner (C4) | soft |
| S5 | Exposed ports (#560) | PASS | #560 closed 2026-12-14 (PRs #582, #583); outside probe: 15 of 15 non-public ports unreachable on TCP and UDP, three public rules only (`2026-12-15-tenant-endpoint.md`) | One throwaway tenant on the test VM; two later commits in that drill were not live-tested | none | hard (C1) |
| S6 | Tenant isolation | PASS (harness path, one host shape) | `iso-r4-20261215-r1` (`2026-12-15-isolation-r4.md`): 24 of 24 inner checks PASS; density bracket 6 loaded last pass / 7 first fail, 9 idle / 10 first fail on one `c7i-flex.large` (`dens-20261217-*`, `2026-12-17-tenant-density.md` section 14); owner decision 2026-12-20 (ClickUp R10): operating density at most 4 Starter or 2 Plus tenants per host | A bracket on one shape, not a capacity (ADR-7); shared kernel, shared Docker daemon | Project owner (D3 recorded in ClickUp only) | soft |
| S7 | Least privilege for customer code | OPEN | Container controls set (`SECURITY.md`); build, release and rollback through the Hub passed live (`../hosting-platform/docs/acceptance/2026-12-20-build-release-hub.md`, drill-r4). ADR 0002 section 7: not a sandbox; internet egress not blocked | Whether customer `Shared.GameLogic` is part of the public offering is backlog decision 4; no record read decides it | Project owner (backlog decision 4); ADR 0002 / 0003 sign-off unticked | soft |
| O1 | Alerting | OPEN (rules fire on the test VM; delivery on every environment not shown, see C5) | 13 rules fired once (`2026-12-14-alerting.md`); 3 more under load (`2026-12-15-alert-drill-load.md`, PR #601); webhook coverage audit (`2026-12-15-alert-webhook-coverage.md`), whose "Gaps and follow-up items" 1-3 name host down with no source, the tenant watch not deployed on the test VM, and no alert path for tenant hosts other than that VM | #579 and #455 ("Alerting notifies nobody") still open on GitHub; owner display check of the load-drill messages open (ClickUp R5) | Project owner; run lead (audit gaps 1-3) | hard (C5) |
| O2 | Off-host encrypted backups, tenant | OPEN | Mechanism drilled (`2026-12-14-tenant-backups.md`, `2026-12-15-tenant-restore.md`) but the tenant backup timer was removed after the drill and no record shows it enabled on a host | See C3 | Run lead / operator; ClickUp E10 10.5 | hard (C3) |
| O3 | DR drill, tenant restore | PASS (scope: 12.5 MB, one second VM) | `2026-12-15-tenant-restore.md` section 2.4: RPO 10.8 s, RTO 1 min 17.0 s, `SMOKE=PASS` sealed 10/10; PRs #593, #595 | Small data; the SLO document is a draft (hosting-platform PR #21) | Project owner (SLO approval) | soft |
| O4 | Release and rollback drills | PASS (server scope) | Server image release and rollback (`2026-12-10-release-rollback.md`); migration drill with previous image against schema 5 (`2026-12-16-migration-release.md`; PR #604; #605 closed by PR #607); tenant deploy and rollback (`2026-12-15-tenant-deploy.md`); build, release, rollback through the Hub (L13 drill-r4) | Client revert: Unity compile and client CI NOT_RUN (`2026-12-16-client-revert-rollback.md`); gateway or Nakama rollout is a join outage (ADR-17, #453) | Project owner (client step) | soft |
| O5 | Automatic CD with the measurement hold | PASS (decision recorded) | `deploy-hold` in `cd.yml` (`CICD.md`); owner decision D6 signed 2026-12-14 (K1 section 7); meta CD enabled (`2026-12-15-meta-cd-enable.md`) | Revisit when customers share the VM; CD stack runs no Alertmanager (coverage audit) | Project owner | soft |
| O6 | Nightly remote smoke | PASS | 7 of 7 scheduled runs, 0 bad in the 168 h burn-in window (`49959041819`, `50201514212`, `50424155032`, `50562177559`, `50706366730`, `50962115054`, `51227004721`; `2026-12-17-burn-in.md` sections 9.3 and 9.10.3) | Test stack only; `--skip-db` | none | soft |
| O7 | Seven-day burn-in (R8) | **FAIL over 168 h (R2)**; PASS for the shortened 97 h window | `burnin-20261217`, analyzer over 168 h exit 1: R1 PASS 7 of 7 runs, **R2 FAIL 5 unplanned of 110 in-scope events**, R3 PASS 168 of 169 slots, R4 PASS longest backup interval 24.04 h, R5 PASS (record section 9.10). The 97 h window with `--cut` was PASS (22 planned, 0 unplanned) | The seven-day claim is not met on this shared VM: other lanes' game server restarts, a new service and the disk-full incident of 2026-12-23. The stack's data services did not restart. One shared VM, no tenant | Run lead (collector uninstall; rerun decision) | soft |
| O8 | Public status page v0 | PASS (v0, test VM) | PR #620; `deploy/docs/STATUS-PAGE.md`; `docs/plans/status-page/evidence.md` (repository root of `rpg-mmo-server`, not under `backend/`): stopped-host monitors read down, one incident banner posted | Game UDP is not probed (a green page is not proof of play); the public DNS name waits for H11 | Project owner (H11) | soft |
| O9 | Host-down alert and on-call | OPEN | Host health detection and alerts merged (hosting-platform PR #22; `docs/operations/host-down-alerts.md`); the owner is the only on-call person (`ONCALL.md`) | No record read shows the host-down webhook set or a delivered host-down alert; the coverage audit of 2026-12-15 listed it as missing before PR #22 | Project owner (on-call, decision 11) | soft |
| O10 | SLO, support channel, incident runbook | OPEN | SLO document is a draft (hosting-platform `docs/slo.md`, PR #21); incident runbook "has not been reviewed by the owner" and its tabletop was a desk exercise (`docs/operations/incident-runbook.md`, `tabletop-2026-12-14.md`); support address is an `OWNER-DECISION H-S4-2` placeholder (`docs/operations/support.md`) | A paying customer has no support address and no approved SLO | Project owner (decision 11; H11) | soft |
| O11 | Hosting portability and funding runway | OPEN | AWS account move runbook written (`deploy/docs/AWS-ACCOUNT-MOVE.md`, PR #630) but its timings are estimates and the first run should be a rehearsal (the runbook's own wording); OWNER ACTIONS: AWS credits last to about 2027-01-20 | No rehearsal record; the test VM is the only host | Project owner (AWS credits watch; GitHub billing decided 2026-12-22, K3.6.5 D8) | soft |
| P1 | Sign-up and verification flow (code) | PASS (fake transport) | StudioHub PRs #24, #26; Journey S passed, run `f2470423a1f64c0bbf83097924537245` (`docs/plans/selfservice-journey/e2e-report.md`) | Email goes to a fake or dev outbox transport only (see P2) | none | soft |
| P2 | Email delivery in production | OPEN | `docs/architecture.md` (email): "No production provider adapter, credentials or DNS setup"; ClickUp 6.8 and H-S4-2 to do | Verification and reset mails cannot be delivered; sign-up is unusable in production | Project owner (H11) | hard (H11) |
| P3 | Password reset (code) | PASS | StudioHub PR #26 (single-use token, sessions revoked, no account enumeration tests) | Same transport limit as P2 | none | soft |
| P4 | Billing in the sandbox | OPEN | Plan catalogue and webhook core (PR #25), Paddle adapter (PR #27), state machine (PR #30), invoices (PR #34), dunning (PR #35), grace 14 days (PR #37); Journeys S and T pass against a fake provider; Paddle sandbox run 50612042405 success, Journey U 1 passed (PR #42, `docs/acceptance/2026-12-20-paddle-sandbox-run.md`) | **Not covered in the sandbox:** completed payment, renewal, payment failure and dunning, cancellation webhooks (record "Not covered (7.7)") | Run lead (sandbox webhook destination) | soft |
| P5 | Billing in production | OPEN | 7.8 Paddle production account (86ez0fh48) to do; `modules/billing/config/plans.json` carries `-unset` provider price ids | No production keys, no production webhook | Project owner | hard (H10) |
| P6 | Customer portal | PASS (scope: control plane journeys, one live Hub drill) | StudioHub PRs #19, #21, #22, #23, #29, #34, #36; portal journey 1 passed (`docs/operations/portal-real-journey.md`, loopback fake SSH host); L13 Hub drill PASS on the VM (`../hosting-platform/docs/acceptance/2026-12-20-build-release-hub.md`) | Public reachability is P7 | none | soft |
| P7 | Portal reachable by customers | OPEN | `docs/operations/studiohub-aws-vm.md`: URL on an `sslip.io` name, "Public site: not deployed", MFA not yet enrolled (record dated 2026-12-09); no later record read | No domain, no public site | Project owner (H11) | hard (H11) |
| P8 | Tenant deploy through the control plane | PASS | Control plane acceptance on the VM (hosting-platform PR #26, `docs/acceptance/2026-12-15-control-plane-vm.md`); multi-host live pass (PR #28, `docs/acceptance/2026-12-16-multi-host.md`); build, release, rollback through the Hub (PR #31, drill-r4) | The control plane does not manage firewall rules (operator fallback in the record); the Hub cannot unlink an organization from a tenant | none | soft |
| P9 | Per-tenant logs | PASS (implementation, offline tests) | rpg-mmo-server PR #632, hosting-platform PR #33, StudioHub PR #43; CI green and tests per the platform and Hub reports (`docs/plans/s4-a-tenant-logs/report.md` at the repository root of each of the three repositories, not under `backend/`) | **Live host check of `docker logs` NOT_RUN** (rpg-mmo-server report "NOT_RUN"); redaction is pattern based | none | soft |
| P10 | Account deletion, export, purge, retention | PASS (scope: drills on a throwaway tenant) | Export (PR #598, `2026-12-15-tenant-export.md` PASS; hosting-platform PR #32), purge (PR #602, `2026-12-15-tenant-purge.md` PASS), account deletion with pseudonymized audit (StudioHub PR #31), retention schedule (PRs #33, #38; `docs/retention.md`) | The lawyer reviews the retention periods with the privacy policy (H9); no download URL for exports | Project owner (H9) | soft |

### Hard criteria scoreboard

| Id | Hard criterion | Verdict | Where |
|---|---|---|---|
| C1 | K1 condition 1, exposed ports | PASS | K3.6.1 |
| C2 | K1 condition 2, tenant TLS | PASS | K3.6.1 |
| C3 | K1 condition 3, tenant backups and restore | OPEN | K3.6.1 |
| C4 | K1 condition 4, second age recipient | OPEN | K3.6.1 |
| C5 | K1 condition 5, alert delivery | OPEN | K3.6.1 |
| C6 | K1 condition 6, tenant deploy path | PASS | K3.6.1 |
| C7 | K1 condition 7, no player-count promise | OPEN | K3.6.1 |
| C8 | K1 condition 8, selling entity and pilot legal documents | OPEN | K3.6.1 |
| H9 | Legal documents, backlog E9 9.1-9.3 (terms, privacy, DPA) | OPEN | K3.6.3 |
| H10 | Payment provider production account, backlog 7.8 | OPEN | K3.6.3 |
| H11 | Domain and DNS, backlog 6.8 and H-S4-2 | OPEN | K3.6.3 |

**3 of 11 hard criteria are PASS (C1, C2, C6); 8 are OPEN.** GO needs 11 of 11.

---

## K3.2 Gate sections

Only what changed since K1 is written out. The K1 gate sections (section 2 of this file) keep their text and their dates.

### G3. Snapshot delivery gap, PASS

**Evidence.** Attempt 6 (2026-12-22, option C, owner workstation, announced `03:40Z 210min` window), PR #641, merge `bfc87af0`. Server `2daf9cc7`, testlab rpg-factory `c706d263`, player build `4e5465cd` with hook C4. Every gate before S09 passed: C4 smoke `20261222T033429Z-S01-axsr`; S01 `20261222T034820Z-S01-6l5s` and traced `20261222T035016Z-S01-0ok1`; S04 `20261222T035257Z-S04-0z0z`, `20261222T035513Z-S04-iw3a`, `20261222T035735Z-S04-g86d`. The one-hour S09 **`20261222T040831Z-S09-hnio`**: 15 pass, 0 fail, 0 inconclusive, 2 info, 0 gaps above 250 ms in any class, largest gap 221.1 ms, `cross_client_convergence` PASS (p95 0.0037, max 0.8877), pass rule D4 met. Record: `docs/measurements/2026-12-20-g3-owner-ws-soak.md` section 9.10 (9.10.1, 9.10.5, 9.10.6), summarised in `READINESS-GATES.md` G3 "Status".

**Closure.** #473 was closed on 2026-12-22T08:01Z as not reproduced; the closing comment cites attempt 6 and says "Owner approved the pending gate decisions on 2026-12-22 (relayed by the parent run lead)". The ClickUp R1 comment records "Closed with the owner's blanket approval of the pending gates (2026-12-22)". K1 graded G3 OPEN because the record called attempt 6 "evidence for closing G3 and #473" and closing is an owner decision (K1 section 6.1 condition 10); with that decision given, K3 grades G3 PASS.

**Scope of the PASS (stated, not hidden).**

- The host was the owner workstation, **not the clean host that #506 asks for**. On 2026-12-22 the owner accepted attempt 6 on the owner workstation as G3 evidence and skipped the paid clean-host VPS (K3.6.5 D9). #506 (provision a clean-host VPS) and #507 (clean-host preflight) are closed as not planned. The clean-host wording of the gate is therefore met on this path only, by owner decision.
- One hour, one run, three rendered clients. #473 did not reproduce in that hour; it is not shown never to reproduce. No capacity claim follows (ADR-7).
- The 221.1 ms gap on client 2 was a single lost datagram with a 2 ms ping; four of the five events of 150 ms or more aligned with LAN-gateway ping spikes (record section 9.10). This is consistent with the path or local network, not an attribution.
- The game server was recreated about 47 s before the scenario clock (record section 9.10).
- `READINESS-GATES.md` G3 "Status" now records the owner closure of 2026-12-22 (K3.6.5 D9).

### Other gates

G1, G2, G6 and G7 are re-graded in K3.1 with the Sprint 8 records. G6 is no longer "not decided after E4": PR #614 fixed the reservation double count (#612, closed 2026-12-16) and the 100-player cells pass (K3.1 G6). G5 is split: the Go-bot hold claim passes, the Unity rendered-client cell is still not run (G5b, OPEN). G4 has no new evidence and stays OPEN.

---

## K3.3 Security checklist

| Item | Verdict | Basis (details in K3.1 rows S1-S7) |
|---|---|---|
| Internal ports bound to loopback or firewalled (#560) | PASS | S5 |
| Tenant TLS with pins (#564), sealed transport default | PASS | S2, S3 |
| Trusted public certificate (#456) | OPEN | S3b; waits for the domain |
| Secrets encrypted at rest, rotation drilled | PASS | S4; PR #631 |
| Tenant isolation for the harness path | PASS | S6; one host shape |
| Customer code least privilege | OPEN | S7; not a sandbox, offering decision open |
| Account security (sign-up rate limits, no enumeration, reset revokes sessions) | PASS (code, fake transport) | StudioHub PRs #24, #26; P1, P3 |
| Webhook signature and replay safety for billing | PASS (code) | StudioHub PR #25 (webhook core); no live provider webhook delivery is recorded (P4) |
| Tenant-scoped tokens, cross-tenant read refused | PASS | StudioHub PRs #19, #21; portal journey `404` on another org's stack (`portal-real-journey.md`) |
| Customer log redaction | PASS (pattern based; live read NOT_RUN) | P9; `docs/guides/customer-stack-logs.md` states redaction can miss secrets |
| MFA on the Hub | OPEN | `studiohub-aws-vm.md` (2026-12-09): "MFA is not yet enrolled"; a later MFA login for the L13 drill is in OWNER ACTIONS (2026-12-20) but no record states enrolment for production use |

---

## K3.4 Operations checklist

| Item | Verdict | Basis |
|---|---|---|
| Alert rules fire and reach Discord on the test VM | PASS (that VM only) | O1; `2026-12-14-alerting.md`, `2026-12-15-alert-drill-load.md` |
| Alert delivery on every environment that carries a customer tenant or its tooling (K1 condition 5) | OPEN | O1 / C5; coverage audit gaps 1-3, #455, #579 |
| Tenant backup mechanism and restore on a second host | PASS (drilled) | O3 |
| Tenant backups enabled on a host | OPEN | O2 / C3 |
| Release, rollback, migration drills | PASS (server scope) | O4 |
| Burn-in | FAIL over 168 h (R2); PASS for the shortened 97 h window | O7 |
| Status page | PASS (v0), DNS name OPEN | O8 |
| Host-down alert, on-call, support channel | OPEN | O9, O10 |
| SLO | OPEN (draft) | O10 |
| Key custody (second age recipient) | OPEN | C4 |
| Hosting portability, funding runway | OPEN | O11 |
| Disk hygiene on the shared VM | PASS | PR #623 (scheduled Docker build-cache and runner work-dir cleanup); the root disk reached 100% once during the burn-in (record section 9) |

---

## K3.5 Product readiness for public self-service

K1 section 5 said sign-up and billing "cannot be sold". The code now exists. What is graded here is whether a stranger can sign up, pay and get a stack, with evidence per step.

| Step | Verdict | Evidence | What is missing |
|---|---|---|---|
| Sign-up | PASS (code, fake transport) | StudioHub PR #24; Journey S run `f2470423a1f64c0bbf83097924537245` (sign-up, verify, console checkout, wizard, provisioning, running, scheduled cancellation, period-end stop; no DELETE requests, stack retained) | Public site not deployed (P7) |
| Email verification | OPEN in production | Code and outbox PASS (PR #24); transport is `fake`, `dev-outbox` or `unconfigured`; no production provider | Domain, sender records, provider account (6.8, H-S4-2) |
| Password reset | PASS (code) / OPEN in production | PR #26 | Same as email verification |
| Billing, checkout | OPEN | Sandbox checkout creation and list APIs passed (run 50612042405) | Completed payment, renewal, failure, cancellation not run in the sandbox; production account (7.8) |
| Billing, state machine, dunning, invoices | PASS (fake provider) | PRs #30, #34, #35, #37; Journey T 4 reconciliation records, 0 mismatches clean, 4 seeded mismatch rows shown | Real provider webhooks |
| Portal | PASS (scope in P6) | PRs #19, #21-#23, #29, #34, #36 | Public reachability |
| Tenant deploy | PASS | P8 | Standard tier gate (C11) |
| Logs | PASS (offline) | P9 | Live read NOT_RUN |
| Secrets | PASS | S4 | none |
| Account deletion and data export | PASS (drills) | P10 | Lawyer review (H9) |
| Plans and offer wording | OPEN | `modules/billing/config/plans.json` stores a players-per-container entitlement for every plan; the catalogue shows it only when `STUDIO_BILLING_SHOW_PLAYERS_PER_CONTAINER` is `true` (`modules/billing/src/catalogue.ts`). The three plans, including Standard, are listed with `-unset` provider price ids; no record read shows Standard withheld from checkout | A reviewed offer text (C7); Standard gate (C11) |

**What can be sold today, exactly:** nothing publicly. The platform can create, run, back up and delete tenant stacks for customers an operator onboards, and the self-service code path passes against a fake provider and a partial sandbox. A paid public launch is blocked by the hard items in K3.6.

---

## K3.6 Recommendation

### K3.6.0 Verdict: **CONDITIONAL GO** for the public self-service launch, signed by the owner on 2026-12-22. The launch itself happens only when every hard criterion is PASS.

**Why.** The review's own grading is unchanged: eight of the eleven hard criteria are OPEN (K3.1 scoreboard), so nothing is launchable today. The owner signed a conditional GO (K3.7): the direction is approved and the launch is held until the hard criteria below are PASS. Five of them need the owner or a lawyer, not engineering: the domain and email setup, the three legal documents, the payment provider production account and the second age recipient. The engineering side moved a long way since K1: ports, tenant TLS, tenant deploy, tenant restore, secrets at rest, logs, sign-up, billing code, portal and the G3 gate all have evidence. **The rule:** an unconditional GO needs every hard criterion PASS. That is not the case, so the sign-off is conditional on it (K3.7).

### K3.6.1 K1 section 6.1 conditions 1-16, re-graded

| # | K1 condition (short) | K1 status | K3 verdict | Evidence now | Owner of open item | Hard / soft |
|---|---|---|---|---|---|---|
| C1 | Exposed ports (#560) | closed in code at signing (PR #582) | PASS | #560 closed 2026-12-14; PRs #582, #583; outside probe 15 of 15 non-public ports unreachable on TCP and UDP (`2026-12-15-tenant-endpoint.md`) | none | hard |
| C2 | TLS on the tenant path (#564) | merged (PR #575), procedure unproven live | PASS | #564 closed 2026-12-14; live tenant drill: pinned gateway TLS auth and pinned Nakama HTTPS PASS, sealed join with `server_identity_verified=true` (`2026-12-15-tenant-endpoint.md`); tenant stacks default to TLS and `GAMESERVER_SEALED=require` (`provision-tenant.sh:209`). The end-to-end onboarding dry run on the VM was NOT RUN (`2026-12-15-pilot-onboarding.md`); its pieces were drilled separately | none | hard |
| C3 | Tenant backups and restore drill | open | OPEN | Backup mechanism: timer-triggered per-tenant set with manifest and age-encrypted objects, forced failure raised `TenantBackupFailed` (`2026-12-14-tenant-backups.md`). Restore on a second VM: RPO 10.8 s, RTO 1 min 17.0 s, 12.5 MB, `SMOKE=PASS` sealed (`2026-12-15-tenant-restore.md`; PRs #593, #595). SLO document drafted (hosting-platform PR #21). **Not met as written:** the tenant timer was removed after the 2026-12-14 drill and no record shows it enabled on any host ("running"); data size is 12.5 MB, not a realistic size; the SLO is not owner-approved | Run lead / operator (enable on the launch host); Project owner (SLO, backup interval, decision 10) | hard |
| C4 | Key custody: second age recipient | open | OPEN | OWNER ACTIONS H-S4-4 (86ez0fkh2) to do: "The only private key copy today is on the owner PC" | Project owner | hard |
| C5 | Alert delivery | partly done | OPEN | **Met on one host:** 13 rules fired and 28 of 28 notifications accepted (`2026-12-14-alerting.md`), owner display check passed 2026-12-14 (K1); three rules fired under load, Discord 91 to 99, failed counter 0 (`2026-12-15-alert-drill-load.md`; PR #601); tenant watch rules drilled (`2026-12-15-tenant-watch.md`, #567 closed); #578 and #580 closed. **Not met as written:** K1 condition 5 asks for the webhook on every environment that carries a pilot or its tooling. The coverage audit (`2026-12-15-alert-webhook-coverage.md`, "Gaps and follow-up items" 1-3) records that host down has no source, the tenant watch is not deployed on the test VM, and tenant hosts other than that VM have no alert path. Host health alerts were merged later (hosting-platform PR #22) and multi-host placement passes (E3, PR #28), but no record read shows a delivered host-down alert or the tenant watch running on a second host (O9) | Project owner (display check of the load-drill messages, ClickUp R5); run lead (audit gaps 1-3, multi-host alert path); #455 ("Alerting notifies nobody") and #579 open | hard |
| C6 | Tenant deploy path (#561, #562) | open | PASS | #561 and #562 closed 2026-12-14; tenant deploy, operator rollback and secrets-free output (`2026-12-15-tenant-deploy.md`); build, release, rollback through the Hub (L13 drill-r4) | none | hard |
| C7 | No player-count promise in the offer | checklist written, contract not | OPEN | `deploy/docs/PILOT-ONBOARDING.md` step 6 lists resources only; no executed contract or offer text; the plan catalogue stores players per container and hides it by default (K3.5) | Project owner with the lawyer (C8, H9) | hard |
| C8 | Selling entity and legal documents | open | OPEN | The StudioHub `/terms` page reads "Draft terms ... a draft placeholder and are not the final agreement" (`apps/site/src/app/terms/page.tsx`); no privacy page or DPA found; drafts 9.1-9.3 "ready for review" (OWNER ACTIONS); lawyer brief H-S4-3 (86ez0fkh1) to do; selling entity: Cuvara (owner decision 2026-12-22, K3.6.5), so the entity part is closed and **C8 stays OPEN for the legal documents, tied to H9** | Project owner | hard |
| C9 | Isolation | closed for the harness path | PASS | `iso-r4-20261215-r1`; density bracket `dens-20261217-*`; owner decision 2026-12-20: at most 4 Starter or 2 Plus per host (ClickUp R10) | none | soft |
| C10 | Disclose or close G3 and G5 gaps | G3 evidence, owner decision pending | OPEN | G3 closed with evidence (PR #641, `20261222T040831Z-S09-hnio`, #473 closed). G5 Unity cell not run; no customer-facing disclosure text exists | Project owner (disclosure in the terms) | soft |
| C11 | #557 and the co-hosted run before Standard | open | FAIL | #557 closed; Standard provisioning merged (PR #633) but the co-hosted run (`q2co-20261221-s4-B-r1..r3`) is FAIL on P2 under 3.9 and INCONCLUSIVE under 3.9 (control invalid), not PASS on either reading (`2026-12-21-q2-cohost-load.md` section 10); #566 open. The Standard plan is in the catalogue (K3.5) | Project owner (do not offer Standard); unassigned (new pre-registration) | soft |
| C12 | G6 gateway leg | done 2026-12-15 | PASS | K3.1 G6, including the post-E4 re-read | none | soft |
| C13 | G1 A/B and dedicated host | done 2026-12-16 | PASS | K3.1 G1; `2026-12-16-g1-ab.md`; PR #615 | none | soft |
| C14 | Measure the #545 fix | done 2026-12-15 | PASS (Go bots) | `2026-12-15-churn545-fix.md` section 7; PR #603; Unity client not measured (G5b) | none | soft |
| C15 | Migration drill and client revert | done 2026-12-16 for the server drill | PASS (server scope) | `2026-12-16-migration-release.md`; the `NullLogger` follow-up fixed by PR #607 (#605 closed); client revert dry run passed, Unity compile and client CI NOT_RUN | Project owner (client step) | soft |
| C16 | CD webhook and `test-cloud` reviewer | decision D6 | PASS | D6 signed at the recommended default (K1 section 7); coverage audit: manual stack webhook configured, CD stack has no Alertmanager (`2026-12-15-alert-webhook-coverage.md`) | Project owner (revisit once customers share the VM) | soft |

### K3.6.2 Rental backlog items (`../hosting-platform/docs/rental-mvp-backlog.md`, origin/main, 612 lines, "draft for owner review, 2026-12-14")

| Item | Verdict | Evidence | Open part | Hard / soft |
|---|---|---|---|---|
| E1 Tenancy | PASS (scope: org to tenant token mapping and authorization seen end to end) | StudioHub PR #19 (per-org tenant-scoped tokens, 1.5), PR #21; portal journey answers `404` for another org's stack | Tasks 1.1-1.4 were not read individually | soft |
| E2 Provisioner | PASS | hosting-platform PRs #16, #18, #19, #20, #25, #26; control plane acceptance on the VM (`docs/acceptance/2026-12-15-control-plane-vm.md`) | Control plane does not manage firewall rules | soft |
| E3 Fleet | PASS | PRs #17, #22, #28; multi-host live pass (`docs/acceptance/2026-12-16-multi-host.md`) | Host-down alert delivery not recorded live (O9) | soft |
| E4 Allocation | PASS (gateway side) | rpg-mmo-server PR #614 (reservation fix, #612 closed); G6 re-read | Below the MVP line; one gateway per stack | soft |
| E5 Metering | PASS (code) | hosting-platform PRs #15, #23, #24 | No price exists, by decision; usage page SH PR #22 | soft |
| E6 Accounts | PASS (code) / OPEN (production) | 6.3-6.7: StudioHub PRs #24, #26; org model and operator-created org (6.1, 6.2, 6.9) exercised by the portal journey (`portal-real-journey.md`); 6.8 domain and email setup (86ez0fh3x) to do | Production email (P2) | **hard (H11)** |
| E7 Billing | OPEN | 7.1-7.6 built (PRs #25, #27, #30, #34, #35, #37); 7.7 sandbox partly done (run 50612042405; Journeys S, T pass on the fake provider); **7.8 production account OPEN** | Completed-payment sandbox flow; production keys | **hard (H10)** |
| E8 Portal | PASS (scope in P6) | PRs #19, #21, #22, #23, #29, #34, #36, #43; Journey M 1 passed | Public reachability (P7) | soft |
| E9 Legal and data | OPEN (documents), PASS (engineering) | 9.4 export (hosting-platform PR #32, rpg-mmo-server PR #598), 9.5 purge and deletion (PR #602, StudioHub PR #31), 9.6 retention (PRs #33, #38), 9.7 pseudonymization (PR #31). **9.1 terms (86ez0fh4m), 9.2 privacy (86ez0fh4n), 9.3 DPA (86ez0fh4p): to do** | Lawyer review | **hard (H9)** |
| E10 Operations | OPEN | 10.2 status page PASS (PR #620); 10.3 runbook written, not owner-reviewed; 10.4 on-call: owner only; 10.5 and 10.6 see C3; 10.7 SLO draft; 10.1 support channel placeholder | O9, O10, C3 | soft (C3 hard) |
| MVP cut line (backlog section 4) | OPEN | Many line tasks have a merged PR or record (E1-E5, the E9 engineering tasks 9.4-9.7, 10.2 status page). **Line tasks still not done:** E9 9.1 terms, 9.2 privacy, 9.3 DPA (ClickUp to do; H9); E10 10.5 tenant backups running (C3: timer removed after the drill); 10.1 support channel (placeholder, O10); 10.3 incident runbook (not owner-reviewed); 10.7 SLO (draft); the human step "domain and DNS names of the portal and the support mailbox" (H11). Tasks below the line were also built | The line assumed concierge; K3 grades the public launch, which the line excludes | soft (the undone tasks are graded as H9, H11, C3 and O10 above) |
| Section 5 owner decisions 1-15 | OPEN (mostly) | Decided in the records read: 1 prices (owner decision 2026-12-20, ClickUp R10 86ez0fkhj; no price in any repository by decision), 10 partly (retention periods, owner 2026-12-17, StudioHub PR #38), grace length 14 days (PR #37), tier density cap (ClickUp R10), status page provider (OWNER ACTIONS). **7 concierge pilot or self-service first: no record read decides it; K3 is the review that answers it for self-service; the owner signed a conditional GO on 2026-12-22 (K3.7)**. **3 legal entity: decided 2026-12-22, Cuvara (K3.6.5).** No record read decides: 2 payment provider (Paddle sandbox is in use), 4 launch offering, 5 tiers, 6 email path, 8 isolation contract, 9 hosting region, 11 support and on-call, 12-15 | Owner decisions 4, 5, 6, 7, 11 gate the hard items (3 is decided) | soft, 6 follows H9 and H11 |

### K3.6.3 Open owner items (verdict OPEN, except item 6)

Source: ClickUp OWNER ACTIONS 86ez0g1wq, updated 2026-12-22. Each row is OPEN today except item 6, which the owner resolved on 2026-12-22 (K3.6.5 D8).

| # | Owner item | ClickUp | Verdict | Launch blocker | Reason |
|---|---|---|---|---|---|
| 1 | Domain and DNS for the portal, support mailbox and status page; email setup (6.8) | H-S4-2 86ez0fkh0; 6.8 86ez0fh3x (both to do) | OPEN | **Yes (hard, H11)** | No production email delivery (P2), no public portal (P7), no support address (O10), no trusted certificate (#456), no public status page name |
| 2 | Lawyer documents: terms, privacy policy, DPA (E9 9.1-9.3) | H-S4-3 86ez0fkh1; 9.1 86ez0fh4m; 9.2 86ez0fh4n; 9.3 86ez0fh4p (all to do) | OPEN | **Yes (hard, H9 and C8)** | A paying customer must accept terms before the first charge (backlog E9 goal); the site `/terms` page is a placeholder |
| 3 | Paddle production account (7.8): account review, production keys as secrets, accountant check | 7.8 86ez0fh48 (to do); OWNER ACTIONS item unticked | OPEN | **Yes (hard, H10)** | No production payment path; sandbox covers checkout creation only |
| 4 | Second age recipient and a second identity copy (K1 condition 4) | H-S4-4 86ez0fkh2 (to do) | OPEN | **Yes (hard, C4)** | Every tenant backup is unreadable if the only private key copy is lost; custody is a K1 blocking condition |
| 5 | Pilot contract | H-S4-5 86ez0fkh3 (to do; waiting on K1) | OPEN | **No for a public self-service launch; yes for any concierge pilot customer** | Self-service customers accept the public terms (item 2), not a bespoke contract. It still gates a concierge pilot, which K1 allowed; it overlaps C7 and C8 |
| 6 | GitHub billing (Actions minutes and plan) | no task id; OWNER ACTIONS decision unticked | RESOLVED by owner decision 2026-12-22 (K3.6.5 D8) | **No** | Decided: GitHub stays on the free plan and CI runs on the self-hosted VM runner. No record read ties a customer-facing capability to GitHub-hosted minutes; billing and customer builds run on the VM runner (`billing-sandbox.yml` uses `vars.CI_RUNS_ON`, the AWS test VM) |

Also unticked in OWNER ACTIONS, not hard: ADR 0002 / 0003 sign-off (hosting-platform), J5 real devices on a tenant stack (86ez0e6bx), #588 flaky tests approach, AWS credits watch (credits last to about 2027-01-20; no amount is quoted here).

### K3.6.4 Conditions to reach GO

GO needs every hard criterion PASS. Specifically:

1. **C4.** Add a second age recipient, give a second identity copy to a second person, and record it (H-S4-4).
2. **C5.** Finish the alert work the coverage audit listed: a host-down alert source that delivers to the webhook, the tenant watch deployed on every host that carries a tenant (the test VM and each additional host), and an alert path for tenant hosts other than the test VM (audit gaps 1-3). Record one delivered host-down alert, close #455 and #579, and have the owner confirm the display of the load-drill messages (ClickUp R5).
3. **C3.** Enable the tenant backup timer on the launch host with the drop-ins verified (`PILOT-ONBOARDING.md` step 5), record one scheduled run, and repeat the tenant restore at a realistic data size. The owner approves the SLO document and the backup interval (decision 10).
4. **H9 and C8.** Lawyer-reviewed terms, privacy policy and DPA exist and replace the placeholder, and they name the selling entity. The owner named it on 2026-12-22 (Cuvara, K3.6.5); the documents are still open.
5. **C7.** The offer text and the terms name resources, not players or uptime, and disclose the G3 and G5 residual risk (C10). Hide or gate the Standard plan until C11 is closed.
6. **H10.** Paddle production account approved, production keys set as secrets, accountant check done; the sandbox flows for completed payment, renewal, failure and cancellation are run once with a public sandbox webhook destination (P4).
7. **H11.** Domain and DNS exist; the production email provider adapter is built and verified with a real mailbox (6.8); the portal is reachable, with MFA enrolled for staff.

Soft items to schedule in parallel (do not block GO): G4 and G5b, S7 (decide whether customer game logic is offered), O9 and O10 (host-down delivery proof, owner review of the incident runbook, support address), the live logs check (P9), the AWS move rehearsal (O11). The seven-day burn-in addendum ran on 2026-12-24 and failed R2 (O7): decide whether to rerun it on a host without other lanes or with windows declared before each lane's load.

### K3.6.5 Owner decisions 2026-12-22

The owner decided the items below on 2026-12-22 (blanket approval, relayed by the parent run lead). **D8 and D9 here are decisions of K3. They are not the K1 decisions D8 and D9** (K1 section 6: the second VM and the backup interval). Read the K1 labels in K1 and the K3 labels here; the two numbering schemes are independent.

| Decision | Owner decision | Effect on this review |
|---|---|---|
| Selling entity (backlog section 5 decision 3) | The selling entity is **Cuvara**. | Closes the entity part of C8. **C8 stays OPEN** for the legal documents (terms, privacy policy, DPA), tied to H9. No hard criterion changes verdict. |
| **K3 D8**, GitHub billing | GitHub billing stays on the **free plan**. CI runs on the self-hosted VM runner. | Resolves K3.6.3 item 6 "GitHub billing". It was never a launch blocker. |
| **K3 D9**, clean-host repeat of G3 | The paid clean-host VPS (#506) is **skipped**. #506 and #507 are closed as not planned. The owner-workstation attempt 6 (run `20261222T040831Z-S09-hnio`, PR #641) is accepted as G3 evidence. | G3 stays PASS with the scope stated in K3.2: owner workstation, one hour, one run, three clients. No clean-host record will exist. No capacity claim follows (ADR-7). |

These decisions change no criterion verdict. C3, C4, C5, C7, C8, H9, H10 and H11 stay OPEN; C1, C2 and C6 stay PASS.

---

## K3.7 Owner sign-off

The owner signed this block on 2026-12-22 with a **conditional GO**. The review itself did not sign it. **This sign-off does not turn any OPEN criterion PASS:** 8 of 11 hard criteria are still OPEN (C3, C4, C5, C7, C8, H9, H10, H11). The condition below is what keeps the public self-service launch closed until each of them is PASS.

| Field | Entry |
|---|---|
| Name | owner, blanket approval 2026-12-22, relayed by parent run lead |
| Date | 2026-12-22 |
| Decision (go / conditional go / no-go) | CONDITIONAL GO |
| Hard criteria accepted as PASS (C1-C8, H9-H11) | C1, C2, C6 only |
| Conditions accepted (K3.6.4, 1-7) | The public self-service launch happens only when every hard criterion is PASS: C3, C4, C5, C7, C8/H9, H10, H11 |
| Decisions signed (backlog section 5 items still open) | Selling entity: Cuvara. K3 D8: GitHub free plan, CI on the self-hosted VM runner. K3 D9: paid clean-host VPS skipped, #506 and #507 closed as not planned, G3 attempt 6 accepted (K3.6.5) |
| Exceptions or added conditions | None |
| Signature | owner, blanket approval 2026-12-22, relayed by parent run lead |

**Evidence at the date of this sign-off (2026-12-22).** Hard PASS: C1, C2, C6. Hard OPEN: C3, C4, C5, C7, C8, H9 (lawyer documents), H10 (Paddle production), H11 (domain and DNS). Launch blockers among the six owner items: domain and DNS, lawyer documents, Paddle production account, second age recipient. Not blockers for the public launch: pilot contract, GitHub billing (reasons in K3.6.3).

## K3.8 Re-grade note, 2026-12-23 (C3, C5, C7, C11)

Plan `s8-k3-eng-gaps` closed the engineering work named in K3.6.4 items 2, 3 and 5. This note re-grades the four criteria it touched with the same rules as K3 (PASS only when the item is met as written). It changes no sign-off in K3.7 and no other row. Sources: rpg-mmo-server PR #652 (merged to `develop`, 2026-12-23) and StudioHub PR #46 (merged to `main`, 2026-12-23).

| ID | Criterion | K3 verdict (2026-12-22) | Verdict 2026-12-23 | Evidence | What is still missing | Owner of the rest |
|---|---|---|---|---|---|---|
| C3 | Tenant backups and restore drill | OPEN | OPEN | `rpg-tenant-backup.timer` enabled on the launch host with both `RPG_DEPLOY_DIR` drop-ins verified by `systemctl show` before enabling; first scheduled (timer-triggered) run 2026-12-23 04:52:32Z, exit 0, 6-object set with manifest (`deploy/docs/drills/2026-12-23-tenant-backup-launch-host.md`). Restore repeated on the launch host at 214.7 MB (14,000 synthetic accounts): `SMOKE=PASS` sealed 10/10, 9 of 9 tables equal by count and checksum, RTO 5 min 5 s, RPO 11 min 50 s (`deploy/docs/drills/2026-12-24-tenant-restore-realistic.md`). | The restore set is 17 times the 2026-12-15 set, below the planned 1.25 GB, because the launch host has 4.2 GB free disk and that size needs about 11 GB. The scheduled set itself was not restored. The SLO document and the backup interval are not owner-approved (decision 10). | Project owner (SLO, backup interval, whether 214.7 MB counts as realistic or a larger host is needed) |
| C5 | Alert delivery | OPEN | OPEN | Host-down source outside the VM: `.github/workflows/host-down-probe.yml` (schedule every 15 minutes and `workflow_dispatch` only, target and webhook passed only as env from repository secrets). One `[host-down]` and one `[host-recovered]` drill message delivered to the Discord webhook through the real probe script from outside the VM, HTTP 200 each. Tenant watch running on the test VM, `tenant.sh check` READY; the host registry has one host, so no additional host carries a tenant today. Alert path for additional tenant hosts decided in `deploy/docs/TENANTS.md` and `MONITORING.md` (`deploy/docs/drills/2026-12-23-alert-coverage.md`). #455 and #579 commented, kept open. | The first scheduled and the first GitHub-run drill of the workflow on `develop` are not recorded yet. `ONCALL_WEBHOOK_URL` is unset (no private route from the control plane to the loopback Alertmanager), so the SSH host prober for additional hosts is not wired. node-exporter on the manual stack does not mount the tenant-watch textfile volume, so Prometheus has no tenant-watch series. The owner display check of the load-drill messages (ClickUp R5) is open. | Project owner (R5 display check, control-plane networking decision); operator (`gh workflow run host-down-probe.yml -f drill=true`, node-exporter recreate before the first tenant) |
| C7 | No player-count promise in the offer | OPEN | OPEN | The StudioHub customer offer path names resources only: the players-per-container label and its setting are removed from the plan list API and the console; the task lead's grep of the console customer pages, the site (terms excluded), the billing module and the API found no player, CCU, uptime or SLA claim (StudioHub PR #46 task report; its QA searched the customer pages and checkout routes). hosting-platform has no customer-facing offer text with such claims. | The terms are not written (C8, H9); the disclosure of the G3 and G5 residual risk (C10) is not in any offer text. | Project owner with the lawyer (C8, H9) |
| C11 | #557 and the co-hosted run before Standard | FAIL | FAIL | Standard is not offered by default: absent from the customer plan list and the create-stack wizard and refused by checkout before any provider call; offering it needs `STUDIO_BILLING_OFFER_STANDARD=true`, documented as allowed only after this criterion passes (StudioHub PR #46). | The co-hosted run itself is still FAIL or INCONCLUSIVE (`2026-12-21-q2-cohost-load.md` sections 10 and 13, session 5 INCONCLUSIVE); the gate only stops Standard from being sold while it fails. | Unassigned (new pre-registration of the co-hosted run) |

**Effect.** No hard criterion changes verdict: C3, C4, C5, C7, C8, H9, H10 and H11 stay OPEN, and C11 stays FAIL with Standard gated. The engineering items of K3.6.4 items 2, 3 and 5 are done except the C5 post-merge workflow runs and the two infrastructure items named above; what remains for C3, C5 and C7 is owner decisions, owner checks and the legal documents.
