# Alert drill under load, 2026-12-15: the three rules the idle drill could not fire

Issue [#579](https://github.com/Cuvara/rpg-mmo-server/issues/579), items 1-3 and 5. The
[2026-12-14 alerting drill](2026-12-14-alerting.md) fired 11 of the 14 rule paths on an
idle stack. Three could not fire as written without players:
`NakamaRewardsNotLanding`, `NakamaRewardPathSilent` and `GameServerTickOverrun` at its
production 5% threshold. This drill runs them under load, with Go bots that attack
enemies (`backend/loadtest -attack nearest`, commit `3b3aa18f`). Item 4 (webhook coverage
per environment) is recorded separately in
[2026-12-15-alert-webhook-coverage.md](2026-12-15-alert-webhook-coverage.md).

Target: the **manual stack** on the cloud test VM (AWS EC2 m7i-flex.large, 2 vCPU,
`ap-southeast-2`), compose project `rpg-mmo-meta`, container prefix `rpg`, the only
stack on the VM with the `monitoring` profile on. The CD stack (`rpg-tc-*`) and
`studio-hub-*` are out of scope: no command in this drill names one of their containers.
The VM is `<vm>` in this record. No IP address, webhook URL or secret is written here.

All times are UTC on 2026-12-15.

## 1. Plan (written BEFORE the drill)

### 1.1 Safety

- **Deploy hold** in the configured path `/var/lib/rpg-deploy-control/deploy-hold`
  (repository variable `DEPLOY_HOLD_FILE`), owner "alert-drill-load worker", task
  `alert-drill-load`, a short `expires=` (the planned run plus a margin), set only after
  both hold files are read and no other task holds them. A CD run in progress at that
  time is waited for, not cancelled. Timing starts only when
  `gh api orgs/Cuvara/actions/runners` shows `cuvara-vm-1` and `cuvara-vm-2` with
  `busy=false`. The hold is cleared at the end, also on failure.
- **SSH:** the existing `/32` rule `temp-run-lead-2026-12-15` is reused. No rule is added
  or revoked.
- **Processes:** no kill by name. Every process this drill starts on the VM writes its PID
  to a file, and only those PIDs are stopped.
- **Webhook:** never read or printed. Delivery is proven by Alertmanager's counters.
- **Secrets for the generator** (`JWT_SECRET`, `JOIN_TOKEN_SECRET`, `TRANSPORT_KEY`) are
  read from the stack's `.env` on the VM into a mode-0600 file under `~/adl-drill`, never
  printed, and removed at the end.

### 1.2 Mechanics

- **Generator:** `backend/loadtest` at `3b3aa18f`, built on the operator PC with
  `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath` (`vcs.modified=false`), copied
  to the VM and run there, beside the server (the stack is not a capacity target, and this
  drill quotes no capacity, ADR-7). Join path `-join direct -sealed -encoding proto` to the
  game server's published UDP port on the VM's loopback, with `-server-id` set to the target
  server. Combat with `-attack nearest`. Bots authenticate with presigned tokens
  (`-auth presigned`), so the reward RPC is made for user ids Nakama has never seen; the
  smoke run (1.3, step S) shows which outcome a healthy path gives for such a user before
  any drill is timed.
- **Changing `NAKAMA_URL`:** the environment of a container is fixed at creation, so the
  target game server is recreated with
  `docker compose -p rpg-mmo-meta --project-directory ~/rpg-mmo-server/backend/deploy`
  and the four compose files `stack.sh` uses (TLS on), plus one drill file outside the
  checkout that overrides only `NAKAMA_URL` and `NAKAMA_TLS_PIN` for that one service
  (`up -d --no-deps --force-recreate <service>`). `NAKAMA_TLS_PIN` must be cleared with a
  plaintext URL: the server refuses to start with a pin on a non-https URL
  (`Program.cs`). This is what the real ADR-24 §8.1 pod had: no pin, plaintext URL, an
  HTTPS Nakama. The image is the tag the stack runs (`rpg-mmo/gameserver-dotnet:dev`),
  and the hold keeps it from moving.
- **Restore** of a recreated server: the same compose command **without** the drill file,
  which recreates it from the stack's own `.env`. The container's environment list is
  hashed before the drill and after the restore and must match; the image id must match.
- **CPU limit:** `docker update --cpus <n> rpg-gameserver` (the container was created with
  `--cpus 1`, `NanoCpus` 1000000000). Restored with `docker update --cpus 1`, and in any
  case by the restore recreate.
- **Rule fixes:** a rule that cannot fire as written is fixed in this branch's
  `monitoring/alerts.yaml`, checked with `promtool check rules` and `promtool test rules`,
  and the fixed file is written into the VM's bind-mounted `alerts.yaml` **in place**
  (`cat >`, same inode), followed by `SIGHUP` to Prometheus in `rpg-lgtm`. The original is
  saved first and written back the same way at the end; the VM checkout must then be clean
  and the file's hash equal `git rev-parse HEAD:backend/deploy/monitoring/alerts.yaml`.
- **Logger:** a script on the VM samples every 5 s: UTC time, Alertmanager's
  `alertmanager_notifications_total` and the sum of `alertmanager_notifications_failed_total`
  for `integration="discord"`, Prometheus `ALERTS`, Alertmanager's alert groups with their
  receiver, and per target map the reward outcome counters, `gameserver_tick_overruns_total`,
  `gameserver_tick_duration_seconds_count` and `gameserver_players_online` as Prometheus
  stores them.

### 1.3 Drills and expected times

Rule timings: Prometheus scrapes and evaluates every 15 s. A rule goes `pending` at the first
evaluation where its expression returns a series, `firing` after its `for:`, and Alertmanager
sends to Discord after `group_wait` 30 s. `group_by` is
`[alertname, job, game, map_id, tenant]`, so each rule below is its own group and its own
counter step.

| Step | Rule | Target | Trigger | Expected | Expected Discord |
|---|---|---|---|---|---|
| S | (smoke, no rule) | `map_01`, unchanged | 10 attacking bots for about 3 min | `/status` `attack_kills` rises; `gameserver_nakama_reward_outcomes_total` appears for `map_01`. Its `outcome` label for presigned users decides how step 1 is read | none |
| 1 | `NakamaRewardsNotLanding` | `map_02` (`rpg-gameserver-map02`) recreated with `NAKAMA_URL=http://nakama:7350`, pin cleared | 10 attacking bots, 25 min | first failed outcome within seconds of the first kill (3 s batch flush); Nakama answers `400` to plaintext on its HTTPS port, so the outcome is `not_granted`, a transport failure would be `unknown`, and both are in the numerator. Ratio 1.0, so `pending` at the first evaluation after the first scrape that carries it (≤ 30 s), `firing` 10 m later | **+1 step about 10m30s-11m after the first failed outcome** and no failed-counter step |
| 2 | `NakamaRewardPathSilent` | `map_01` (`rpg-gameserver`) recreated with `NAKAMA_URL` empty, pin cleared (`Nakama: disabled`) | 1 bot connected for at least 45 m (attacking) | **Predicted not to fire as written.** With no `NAKAMA_URL` the server makes no RPC, so `gameserver_nakama_reward_outcomes_total` never exists for `map_01` (an OpenTelemetry counter is exported only after its first `Add`), and `sum(rate(...)) == 0` returns nothing. If the expression returns no series for 5 m with a bot online, it is fixed (1.4), the fixed file is loaded, and the fixed rule must go `pending` within 30 s and `firing` 30 m later | **none**. It routes to `null`. The check: Alertmanager lists it under receiver `null`, and no Discord step falls within 60 s after its firing sample that another group does not explain |
| 3 | `GameServerTickOverrun` | `map_01`, still with `NAKAMA_URL` empty | Attacking bots plus `docker update --cpus <n>`. `<n>` and the bot count are chosen in a short calibration: start at 50 bots and `--cpus 0.25`, read `rate(overruns)/rate(ticks)` over 60 s, lower `<n>` in steps until the ratio is above 10% (a margin over 5%) | ratio above 0.05 within the first 5 m window, `firing` 10 m after the first evaluation above 0.05, so about 12-15 m after the limit | **+1 step 30 s after its firing sample** |

Steps 1 and 2 run at the same time on different servers. Step 3 starts after step 1 has fired
and been delivered, so that steps 1 and 3 cannot share a counter step. Step 2's firing and step
3's firing are planned at least 2 m apart.

### 1.4 If a rule cannot fire as written

Evidence first: the logger's samples showing the condition the rule is meant to catch held, and
the expression returned nothing (or a value below the threshold). Then fix the expression or
threshold in `monitoring/alerts.yaml`, add a `promtool test rules` file next to it that fails on
the old expression and passes on the new one, load the fixed file on the VM (1.2) and fire it.

### 1.5 Restore (the end state that must be reached)

| Item | Restored to |
|---|---|
| `rpg-gameserver`, `rpg-gameserver-map02` | Recreated from the stack's `.env`; environment hash and image id as before the drill; `NanoCpus` 1000000000 |
| `alerts.yaml` on the VM | Original written back in place, `SIGHUP`; `git status` clean apart from the two old `.env.bak-*` files; hash equals `HEAD` |
| Generator processes | Stopped by PID; none left |
| `~/adl-drill` | Results copied off, then removed with the secrets file |
| Stack | `./stack.sh health` all OK; every Prometheus target `up`; no drill alert active in Prometheus or Alertmanager |
| Deploy hold | Cleared; file gone |
| SSH rule `temp-run-lead-2026-12-15` | Left as found |

## 2. Results

> **All three rules fired at their production thresholds under load, one of them after a
> fix.** `NakamaRewardsNotLanding` fired on `map_02` with every reward answer `unknown` and
> reached Discord. `GameServerTickOverrun` fired at 5% on `map_01` with 50 attacking bots and
> `--cpus 0.25` (16-17% of base ticks overran) and reached Discord.
> `NakamaRewardPathSilent` **could not fire as written** with `NAKAMA_URL` unset. Its old
> expression returned no series in 378 of 378 samples over 31 minutes while a bot was online.
> It was rewritten (`alerts.yaml`, regression test `alerts_test.yaml`). The fixed rule fired
> on `map_01` 30 m after it went `pending`, landed under receiver `null`, and Discord's
> counter did not move. Alertmanager's Discord counter went from **91 to 99** during the
> drill, and `alertmanager_notifications_failed_total{integration="discord"}` stayed **0**.
> Every step is attributed below. Two triggers in the plan did not work as written (2.3).
> Every changed setting is restored (2.5).

Evidence: [`2026-12-15-alert-drill-load/`](2026-12-15-alert-drill-load/). `timeline.tsv` holds
one row per 5 s logger sample (1,040 rows, 14:24:24-15:50:59). The folder also holds
`events.log` (the operator's timestamps), `runners.log`, the generator command and output of
every run, the container fingerprints before and after, and the scripts used. Run ids:
`adl1215-smoke`, `adl1215-smoke-nk`, `adl1215-d1`, `adl1215-d2`, `adl1215-d3`.

### 2.1 Before the drill

| Item | Value |
|---|---|
| Holds | Neither `/home/gha-runner/deploy-hold` nor `/var/lib/rpg-deploy-control/deploy-hold` existed at 14:19:29 |
| CD | Run 49557320353 (develop `2f24ae0a`, #600) was deploying. Its `deploy-meta` job recreated `rpg-gameserver`, `rpg-gameserver-map02` and `rpg-gateway` at 14:22:46 and finished green at 14:23:12. The drill waited for it |
| Hold taken | 14:23:33Z in `/var/lib/rpg-deploy-control/deploy-hold` (= `DEPLOY_HOLD_FILE`), `owner=alert-drill-load worker (Orca task_51897469968f)`, `task=alert-drill-load`, `expires=2026-12-15T16:45:00Z` |
| Runners | `cuvara-vm-1` and `cuvara-vm-2` `busy=true` from 14:19Z. See 2.4 for why the drill started while they read busy |
| Game servers | Both on image `sha256:ae798d7c…` (`rpg-mmo/gameserver-dotnet:dev`, develop `2f24ae0a`), `NanoCpus` 1000000000, memory 256 MiB, `NAKAMA_URL=https://nakama:7350` with the pin set; environment hashes `5978059821c36200` (`map_01`) and `01bdd87fa37ddd45` (`map_02`) (`baseline-containers.txt`) |
| `alerts.yaml` on the VM | `git hash-object` `45983f0e` = `HEAD` (`2f24ae0a`), inode 1052234 |
| **`rpg-lgtm` config** | **Stale.** The container still read the bind-mounted `prometheus.yaml` and `alerts.yaml` it was created with on 2026-12-14 17:52Z, because later `git pull`s replaced the files under the mount. Content hashes differed from the checkout, 13 rules were live instead of 17, and there was no `gameserver-map02` scrape job. The three rules under test had the same text as `HEAD`. Recreated from the clean checkout at 14:26:55Z (2.3, deviation 1) |
| Targets after that recreate | 10, of which 8 `up`. The host-mode jobs `gameserver` and `gateway` (`host.docker.internal:9101/9102`) were `down` with `connection refused`. That is by design since internal publications bind loopback (`prometheus.yaml` comment), and they stayed so before and after |
| Alerts already firing | `HostRootFilesystemUsageHigh` since 14:19:06 (root filesystem 85%, 4.3 GB free). Out of scope. It stayed firing throughout and is not attributed to any drill step |
| Discord counters | `alertmanager_notifications_total{integration="discord"}` 91, failed 0 (14:24:24) |
| Generator | `backend/loadtest` at `3b3aa18f`, `vcs.modified=false`, sha256 `e9117ef2…c367864`, run on the VM against loopback, `-join direct -sealed -encoding proto -attack nearest -tick-rate 15` |

### 2.2 Per step

Times are UTC from the 5 s logger. "Discord" is the sample in which the Discord counter
stepped with no failed-counter step.

| Step | Rule (target) | Trigger | Pending | Firing | Discord (fire) | Restore | Left `ALERTS` | Discord (resolved) |
|---|---|---|---|---|---|---|---|---|
| S1 | (smoke) `map_01` | 10 presigned attacking bots, 14:30:31-14:33:11 | - | - | - | - | - | - |
| S2 | (smoke) `map_02` | 5 Nakama-authenticated attacking bots, 14:33:18-14:34:55 | - | - | - | - | - | - |
| U | `NakamaRewardsNotLanding` (`map_01`), **unplanned** | Side effect of S1 (2.3, deviation 3) | 14:31:04 | 14:41:04 | 14:41:34 (94) | `map_01` recreated 15:02:43 | 15:07:19 | 15:11:34 (95) |
| 1 | `NakamaRewardsNotLanding` (`map_02`) | tcp/7350 refused in `rpg-gameserver-map02`'s network namespace 15:04:28, 10 Nakama-authenticated attacking bots from 15:04:37 | 15:05:04 | 15:15:04 | **15:15:34 (96)** | bots stopped 15:16:10, container recreated 15:16:13 | 15:21:04 | 15:25:34 (98) |
| 3 | `GameServerTickOverrun` (`map_01`) | 50 presigned attacking bots from 15:06:49; `--cpus 0.5` 15:08:36, `--cpus 0.25` 15:09:48 | 15:10:24 | 15:20:24 (Alertmanager `startsAt` 15:20:20) | **15:20:54 (97)** | bots stopped and `--cpus 1` 15:21:35 | 15:25:09 | 15:25:54 (99) |
| 2 | `NakamaRewardPathSilent` (`map_01`), fixed rule | `NAKAMA_URL` empty from 15:02:43 (`Nakama: disabled (NAKAMA_URL unset)`), 1 presigned attacking bot from 15:04:28; fixed `alerts.yaml` loaded 15:06:33 | 15:17:19 | 15:47:19 (Alertmanager `startsAt` 15:47:19, receiver **`null`**) | **none**: counter 99 from 15:25:54 to the last sample at 15:50:59 | bot stopped 15:48:51, container recreated 15:48:54, original `alerts.yaml` back 15:48:56 | by 15:49:07 | none (receiver `null`) |

**Counter attribution, 91 to 99:**

| Step | Time | Cause |
|---|---|---|
| 91→92 | 14:29:39 | `HostRootFilesystemUsageHigh` notified again as a new alert (`startsAt` 14:27:51) carrying the label set of the recreated Prometheus (`env` now from `PROMETHEUS_ENV`) |
| 92→93 | 14:34:39 | The same rule's old label set resolved |
| 93→94 | 14:41:34 | Unplanned `NakamaRewardsNotLanding` `map_01` fired (U) |
| 94→95 | 15:11:34 | U resolved |
| 95→96 | 15:15:34 | Step 1 fired |
| 96→97 | 15:20:54 | Step 3 fired |
| 97→98 | 15:25:34 | Step 1 resolved |
| 98→99 | 15:25:54 | Step 3 resolved |

The first two steps are side effects of recreating `rpg-lgtm`. Alertmanager's alert groups in
the logger name the group behind each step. No step falls within 3 m 40 s of step 2's
firing.

**Counts:**

- **S1 (presigned, healthy URL):** 1,031 kills, 1,876 attack inputs sent, and reward outcomes
  `not_granted` only (510 at 14:33:11). The cause is Nakama's
  `InternalServerError code=13` for user ids it does not know (`lt-adl1215-smoke-*`).
- **S2 (Nakama-authenticated):** 317 kills, 563 attack inputs sent, and outcomes `granted`
  only (155). This proved that the healthy path pays these bots before step 1.
- **Step 1:** 4,536 kills. Outcomes were `unknown` only: the first 4 at 15:04:49, 1,085 at
  pending + 6 m, and 2,264 at 15:16:10. The REJECT rule matched 2,538 packets. The batcher
  logged `reward_kills response unavailable ... HttpRequestException` 2,264 times, and the
  catalog poll logged `Catalog poll failed` 23 times. `players_online` stayed 10, so the
  game kept playing while no reward landed, which is the ADR-24 §8.1 symptom. The
  `NotLanding` ratio was 1.0 in every sample from pending to restore.
- **Step 3:** overrun ratio over 30 s from `/metrics`:

  | Setting | Overrun ratio (30 s) |
  |---|---|
  | `--cpus 1`, 50 bots | 0.107, then 0.070 |
  | `--cpus 0.5` | 0.074, 0.081 |
  | `--cpus 0.25` | 0.170, 0.164 |

  Prometheus' 5 m ratio was 0.0625 at pending, 0.172 at 15:15:04 and 0.1615 at firing.
  Between 15:06:44 and 15:21:34, `gameserver_tick_overruns_total` reached 6,512 against
  45,299 base ticks. `gameserver_tick_backlog_dropped_total` reached 7,618, and
  `achieved_tick_hz` fell to 41.98 (60 configured). 51 players stayed online. `map_01` counted 19,172 kills between its 15:02:43 restart and
  15:21:35 (steps 2 and 3 together).
- **Step 2:** from 15:17:20 to 15:48:51 (378 samples), `HEAD`'s expression
  `sum(rate(outcomes[15m])) == 0 and players > 0` returned **0 series in every sample**.
  The fixed expression returned `map_01` in every sample. `map_01` had no
  `gameserver_nakama_reward_outcomes_total` series at all (count 0 on `/metrics` at
  15:48:51), while one bot was online. The old expression returned `map_01` in exactly two
  samples, 15:17:09 and 15:17:14. Those are the 5 s in which the previous process's series
  (S1's `not_granted`) had a 15 m rate of 0 and had not yet left the window. That is the
  only shape the old rule could match: a server that was paid and then went silent. The
  fixed rule went `pending` 10 s later, when that old series left the window. Section 1.3
  expected `pending` within 30 s of loading the fix. It came 10 m 46 s later, because S1 had
  left a paid-then-silent series on `map_01`.

### 2.3 Deviations from the plan

1. **`rpg-lgtm` recreated before the drill.** The plan assumed the live Prometheus read the
   checkout's `alerts.yaml`. It did not (2.1), so an in-place write would not have reached
   it. `map02` was not scraped at all. The container was recreated from the clean checkout
   with the stack's compose files and `.env` (the TSDB is on volume `rpg-mmo-meta_lgtm-data`
   and was kept). That makes the live config `HEAD` (`PROMETHEUS_ENV` and
   `PROMETHEUS_EXTERNAL_URL` from #584, the `gameserver-map02` job from #580, 17 rules). It
   was **not** returned to the stale state afterwards.
2. **Step 1's planned trigger does not reach play any more.** `map_02` recreated with
   `NAKAMA_URL=http://nakama:7350` and no pin restart-looped: 10 restarts in 54 s, each
   ending `catalog_get returned HTTP 400; check Nakama configuration and NAKAMA_HTTP_KEY.`
   The server now reads its item catalog from Nakama at boot and refuses to start without
   it, so a wrong scheme at creation is loud, not quiet. `GameServerMapTargetDown` went
   `pending` (15:03:24) during the loop; it was restored before 2 m, so whether that rule
   fires for a restart-looping map is **not** tested. The case ADR-24 §8.1 records is a pod
   that **outlived** a change on the Nakama side. It was reproduced after start instead:
   `iptables -I OUTPUT -p tcp --dport 7350 -j REJECT --reject-with tcp-reset` inside that
   one container's network namespace (`nsenter -t <pid> -n`), with nothing else on the host
   affected. The outcome is therefore `unknown` (no answer), not `not_granted`. Both are in
   the numerator. The task lead's note expected `unknown` for the wrong scheme; the code
   comment in `GameMetrics.cs` expects `not_granted` (HTTP 400). Neither was observed during
   play, for the reason above.
3. **Smoke S1 fired `NakamaRewardsNotLanding` on `map_01`** (U, Discord 94). Presigned users
   are paid `not_granted`. The batcher retries a failed batch with backoff, so after 2.5 m of
   kills, `not_granted` kept rising (510 → 619) until the process was replaced 30 m later.
   This was a real firing at the production threshold, but caused by the harness, not a
   fault. Consequence for operators: a load test with presigned bots on a stack whose game
   server has `NAKAMA_URL` set pages Discord with this warning.
4. **Step 3 started before step 1 fired** (15:06:49, step 1 fired 15:15:04), to shorten
   the hold, which was blocking other repositories' CI (2.4). The two Discord steps are
   5 m 20 s apart, with distinct alert names and groups, so attribution holds.
5. **Calibration.** 50 bots at `--cpus 1` already gave 7-11% overruns, because the generator
   shares the 2 vCPU host. That is too close to 5% to rely on, so the limit went to 0.5, then
   0.25. `GAMESERVER_BOTS` (server-side bots) was not used.
6. **Generators d1 and d3 were stopped early** by `SIGINT` to their own PIDs once their rule
   had fired, so they wrote no `result.json`. The server-side counters above are the
   evidence. d2 was stopped the same way after step 2 fired.

### 2.4 Runners busy, blocked by this hold

`cuvara-vm-1` and `cuvara-vm-2` are org runners on this VM (StudioHub and hosting-platform CI).
They read `busy=true` from 14:19Z. On the VM, both `Runner.Worker` processes were waiting in
`/home/ghrunner/hooks/job-started.sh`, which waits while a deploy hold exists. Both jobs had
started after the hold was taken, so the hold itself kept them busy and the runners could not
become free until it was cleared. The task lead ruled (15:02Z) that jobs paused in the hook meet
the intent of the busy=false rule (no CI load during timing). The drill started on that basis.
`runners.log` records each leg start and every 5 m:

| Sample | Load average (1/5/15 m) | Workers (pid → hook pid) | ghrunner CPU % |
|---|---|---|---|
| 15:02:32 | 0.17 0.25 0.90 | 1763756 → 1763849, 1777778 → 1777862 | 1.0 |
| 15:04:28 (steps 1, 2 start) | 0.16 0.21 0.81 | same | 0.9 |
| 15:06:49 (step 3 start) | 0.47 0.37 0.79 | 1763756 → 1763849, **1853188 → 1853328** | 2.7 |
| 15:15:32 | 2.15 4.22 2.79 | same | 1.2 |
| 15:21:24 (step 3 end) | 9.58 4.83 3.21 | same | 1.0 |
| 15:22:40 - 15:46:09 (6 samples) | 5.58 falling to 0.38 | same | 0.5-1.0 |
| 15:50:24 (after clear) | 4.30 1.52 1.24 | 1763756 → none; hosting-platform `vitest` running | 41.4 |

Between 15:04:28 and 15:06:49, one runner changed jobs. GitHub shows StudioHub run
49557216563's job "Build console image" **cancelled** at 15:04:43 after waiting in the hook
since 14:29:43; that run had already failed in two other jobs. A hosting-platform job then
took the runner and entered the hook. No sample shows runner CPU above 2.7% during a timed
leg, so the tick-overrun leg was not re-run. The samples are 5 m apart, not continuous. The
high load average around step 3 is the drill's own load: the throttled game server and 51
bots on the same host. After the clear, `cuvara-vm-1` went `busy=false` and the
hosting-platform job on `cuvara-vm-2` left the hook and ran its tests.

### 2.5 Restore

| Item | Result |
|---|---|
| `rpg-gameserver` (`map_01`) | Recreated 15:48:54 without the drill file: environment hash `5978059821c36200`, image `ae798d7c…`, `NanoCpus` 1000000000, memory 256 MiB, all equal to before; boot log `Nakama: https://nakama:7350` |
| `rpg-gameserver-map02` | Recreated 15:16:13 without the drill file (this also discards its network namespace with the REJECT rule): environment hash `01bdd87fa37ddd45`, image, CPU and memory equal to before, 0 restarts |
| `alerts.yaml` on the VM | Original written back into inode 1052234 at 15:48:56 and `SIGHUP`. `git hash-object` = `HEAD:backend/deploy/monitoring/alerts.yaml` = `45983f0e`; `rpg-lgtm` reads the same content; `git status` shows only the two old `.env.bak-*` files; 17 rules loaded |
| `rpg-lgtm` | Left on the `HEAD` config it was recreated with at 14:26:55 (deviation 1) |
| Stack health (15:49) | `./stack.sh health`: nakama `OK (https)`, gateway OK, game server OK, redis OK, registry `OK (gs-dotnet-map_01 serves map map_01)` |
| Prometheus targets | 10: the 8 container and exporter targets `up`; `gameserver` and `gateway` host-mode jobs `down` as before the drill (2.1) |
| Alerts | Only `HostRootFilesystemUsageHigh` (pre-existing) in Prometheus and Alertmanager at 15:49:07 and at the last sample 15:50:59 |
| Generators and logger | Every process stopped by its own PID; none left (15:52) |
| Deploy hold | Cleared 15:49:16Z, file gone; legacy path absent |
| `~/adl-drill` | Removed 15:52:05Z; the generator secrets file was `shred`ded |
| Untouched stacks | `rpg-tc-*` (6) and `studio-hub-*` (4) running; no command named them |
| SSH rule `temp-run-lead-2026-12-15` | Used, not changed or revoked |
| Left behind on purpose | 15 Nakama device accounts made by the Nakama-authenticated bots (S2 and step 1), and `player_states` rows for the `lt-adl1215-*` and Nakama bot ids, in the manual stack's databases |
| Webhook | Never read or printed |

### 2.6 Discord display (owner check)

Discord accepted every notification. Alertmanager counts one only after the webhook answers
2xx, and no failure was counted. Whether each message was **displayed** is an owner check.
In the channel behind the manual stack's webhook, expect:

- `NakamaRewardsNotLanding` `map_02` firing at about 15:15:34 and resolved at 15:25:34.
- `GameServerTickOverrun` `map_01` firing at 15:20:54 and resolved at 15:25:54.
- The unplanned `NakamaRewardsNotLanding` `map_01` at 14:41:34 and its resolve at 15:11:34.
- Two `HostRootFilesystemUsageHigh` messages at 14:29:39 and 14:34:39.
- **No** `NakamaRewardPathSilent` message.

### 2.7 Findings

1. **`NakamaRewardPathSilent` could not fire for `NAKAMA_URL` unset**, the case its own
   description names. Fixed in this change. The promtool test fails on the old expression.
2. **A wrong-scheme `NAKAMA_URL` at creation no longer plays unpaid; it restart-loops at boot**
   (`catalog_get returned HTTP 400`). That is the safer failure. Whether any rule catches a
   restart-looping map server within minutes is not tested (`GameServerMapTargetDown` was
   only `pending`).
3. **Load tests with presigned bots page Discord** with `NakamaRewardsNotLanding`, wherever
   `NAKAMA_URL` is set and bots kill enemies, and keep it firing until the game server
   restarts (the batcher retries `not_granted` batches). Use `-auth nakama` for anything
   that should look healthy, or expect the page.
4. **The manual stack's monitoring is not updated by CD.** `stack.sh up` (and the
   `deploy-meta` job that runs it) starts only the `realtime` profile, and `git pull`
   replaces bind-mounted config files under a running `rpg-lgtm`. On 2026-12-15 the live
   Prometheus ran a day-old config: no `gameserver-map02` scrape (#580 merged but not live)
   and none of the tenant-watch rules. `MONITORING.md` now says to compare hashes before an
   in-place edit. A durable fix (CD recreating `lgtm` when its config changes) is not part of
   this change.
5. **A deploy hold stalls CI of other repositories** on the `cuvara-vm` runners: their jobs
   wait in `job-started.sh` for the whole hold (here 85 m), and one StudioHub job was
   cancelled while waiting. A measurement should take the shortest hold it can.
6. **`map_01` at 60 Hz on this host is near the 5% line with 50 attacking bots and the
   generator on the same host** (7-11% at `--cpus 1`). That is a statement about this shared
   2 vCPU host, not a capacity figure (ADR-7).
7. Not tested: the `partial` outcome, a `not_granted` caused by a real Nakama-side error on
   a healthy URL, repeat notifications, and `NakamaRewardPathSilent` together with
   `NakamaRewardsNotLanding` on the same map.
