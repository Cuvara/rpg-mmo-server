# Brief for the `record` subtask (burn-in phase 2, written by the task lead)

All facts below were collected by the task lead on 2026-12-21 between 03:01Z and 03:10Z. They are
the only facts the record may state beyond what the committed files show. Times are UTC.

## Window and deviation

- START `2026-12-17T02:02:40Z` (unchanged, section 1). Pre-registered END `2026-12-24T02:02:40Z`.
- **Owner decision, 2026-12-21:** run phase 2 now instead of after END + 30 min. Cut
  `2026-12-21T03:02:40Z` = START + 97 h. Hours covered: **97 h of 168 h (57.7%)**.
- The collector log was copied at `2026-12-21T03:03:14Z` (after the cut). The VM file had 98 lines;
  the copy has 98 lines; sha256 `75fd91c08d0ea3ae5a33fd3863c0600a1fe51b9b00477c2ab014d8736a76b1f5`
  on both sides. Last line `ts` `2026-12-21T02:07:31Z`. No line lies after the cut.
- The collector timer `rpg-burn-in-collect.timer` keeps running until END. It was not stopped
  (section 10 step 8 is postponed to the addendum).
- No deploy hold was present at 03:01Z (both paths absent).
- Access: the operator's SSH source address was not in the VM's security group, so the task lead
  added a temporary `/32` SSH rule (description `temp-burn-in-phase2-2026-12-21`) at about 03:00Z
  and revoked it at about 03:06Z, verified. Nothing on the VM was changed: only `cat`, `wc`,
  `sha256sum`, `ls`, `systemctl show/list-timers`, `journalctl`, `uptime` and read-only Prometheus
  queries ran. Do not write the address.

## Verdict tables

See "Verdict tables (final)" at the end.

## R2 classification (in-scope project `rpg-mmo-meta`)

22 in-scope events, all PLANNED by the analyzer, in 5 snapshot intervals. Each interval contains
the `Deploy manual rpg-mmo-meta` job of a CD run that **succeeded inside the interval** (file
`cd-runs-in-window.tsv`). So no PLANNED event rests on a cancelled, held or failed run.

| Interval (prev snapshot, snapshot] | Events | Covering CD run, `Deploy manual rpg-mmo-meta` job |
|---|---|---|
| (2026-12-17T02:07:36Z, 03:08:02Z] | recreate rpg-gateway, rpg-gameserver, rpg-gameserver-map02; manual_start rpg-mmo-meta-postgres-game-roles-1 | `49959774909` (head `1156784a`), job 02:41:28Z-02:41:55Z success |
| (2026-12-17T05:07:35Z, 06:07:41Z] | same 4 | `49979784401` (`d1ca5571`), job 05:16:42Z-05:22:54Z success; and `49985332207` (`b53e2b53`), job 05:50:13Z-05:50:38Z success |
| (2026-12-20T10:08:00Z, 11:07:59Z] | same 4 | `50612156167` (`83fb69bf`), job 10:24:58Z-10:28:06Z success |
| (2026-12-20T15:08:01Z, 16:07:56Z] | same 4 + manual_start rpg-nakama | `50646523098` (`4cddd50b`), job 16:03:51Z-16:06:44Z success |
| (2026-12-20T19:07:31Z, 20:07:32Z] | same 4 + manual_start rpg-nakama | `50670660278` (`385edcf5`), job 19:47:08Z-19:47:35Z success |

`rpg-mmo-meta-postgres-game-roles-1` is a one-shot container that `compose up` starts again; a
`manual_start` there is the CD run, not a crash. No in-scope container had a `restart_policy`
event, an `oom` event or a `disappeared` event. The long-running in-scope containers
(Postgres x2, Redis, exporters, alerting and log containers) did not restart at all.

Other CD runs inside the window:

- `49968014786` (`6a4f8a4f`), 03:29:16Z-03:52:38Z on 2026-12-17: **failure**. Its
  `Deploy manual rpg-mmo-meta` job failed at 03:52:22Z with `No space left on device` (runner
  diagnostic log). The snapshot interval (03:08:02Z, 04:07:16Z] holds **no** in-scope event: the
  failed deploy changed no `rpg-mmo-meta` container. `disk_root_pct` was 100 at 04:07:16Z; it was
  53 at 05:07:35Z after the owner grew the root volume from 30 to 50 GB on 2026-12-17.
- `50617817074` (`a183ad54`) 2026-12-20 11:13:49Z-11:21:32Z and `50638312526` (`5c79951e`)
  14:35:57Z-14:43:26Z: success, but both deploy jobs **skipped**. In both runs the job
  `Check measurement deploy hold` set its `held` output, so the deploy was held by a measurement
  deploy hold of another lane on 2026-12-20 (the 09:07:08Z and 11:07:59Z snapshots show a hold file
  present; the hold at 14:36Z fell between two snapshots). They cover no in-scope event. Their windows
  overlap out-of-scope events only (scratch `rpgs-*` removal, `hp-control-plane` recreate); that
  "PLANNED" label on out-of-scope events is not an explanation and does not matter for R2.
- Out-of-scope events (information only, never counted): 39 events: `rpg-tc-*` and
  `rpg-mmo-test-cloud-*` recreates by the same CD runs (test-cloud deploy); the scratch stack
  `rpgs-*` / `rpg-mmo-scratch-*` appeared 2026-12-20 10:08-11:07Z and disappeared 11:07-12:07Z
  (the G3 Windows AWS lane); `studio-hub-*` recreate 06:07-07:07Z and `hp-control-plane-*`
  appear/recreate on 2026-12-20 (other lanes' deploys, UNPLANNED for their own stacks, out of scope).

Timers (from the snapshots' `timers[]`):

- `rpg-offsite-backup.service` successful completions in the window: 2026-12-17T03:18:14Z,
  2026-12-18T03:19:30Z, 2026-12-19T03:21:42Z, 2026-12-20T03:21:42Z (exit 0 each). The 2026-12-21
  run (about 03:17-03:22Z) falls after the cut. No in-scope event near any of them.
- `rpg-disk-hygiene.service` completions: 2026-12-17T20:30:40Z, 2026-12-18T20:38:05Z,
  2026-12-19T20:35:09Z, 2026-12-20T20:30:47Z (success). No in-scope event in the intervals that
  hold them.
- `rpg-tenant-backup.service`: no completion (no tenant timer runs on the VM).

Host and Docker daemon (file `vm-docker-daemon.txt` and the snapshots):

- One `boot_id` in all 98 snapshots; `uptime_s` 770597 at START to 1116487 at the last line; host up
  since 2026-12-08 03:59:23Z. No `host_reboot` event.
- `docker.service` and `docker.socket` active since 2026-12-08 04:07:39Z, `NRestarts=0`, one
  `dockerd` PID through the window, no `docker.socket` journal entry in the window.
- **The 2026-12-20 `docker.socket` restart happened on the owner's PC (Docker Desktop / WSL), not on
  the VM.** The VM evidence above shows no daemon or socket restart. It is not an event of this
  burn-in.

## Prometheus cross-check (section 7.2, file `prometheus-crosscheck.tsv`)

- `up` at 03:03Z: 11 jobs, 9 up (1) and 2 down (0): `gateway` and `gameserver`. The collector saw
  `targets_up 8`, `targets_down 2` in every snapshot of the window, so the two down targets are a
  steady state for the whole window, not an event. (Cause not investigated here; out-of-scope
  finding.)
- `ALERTS{alertstate="firing"}` at 03:03Z: no rows.
- `changes(process_start_time_seconds[7d])`: rows for 7 jobs: gateway-container 45, nakama 6,
  gateway 3, node 1, postgres-game 1, postgres-meta 0, redis 0. No row for gameserver,
  gameserver-container, gameserver-map02, otelcol-contrib (they do not export the metric or are
  down). The 7 d range starts 2026-12-14, before START, so it includes pre-window restarts.
- `changes(process_start_time_seconds[4d])` (from about 2026-12-17T03:03Z): gateway-container 5,
  nakama 2, node 0, postgres-game 0, postgres-meta 0, redis 0. Nakama 2 = the two `manual_start
  rpg-nakama` events (CD 50646523098, 50670660278). Postgres and Redis 0 = no restart, as the
  collector shows. `gateway-container` 5 = the gateway recreates (the collector sees 4 in-scope
  gateway recreates after 03:03Z on 2026-12-17, the 5th is the `rpg-tc-gateway` series or the
  02:07-03:08Z interval edge; the job may scrape both gateways; not resolved, record it as a
  difference that changes no rule).

## Information block (analyzer, cut window)

- `max_disk_root_pct` 100 (2026-12-17T04:07:16Z), then 53-86 after the volume grow;
  `min_mem_avail_pct` 37 (2026-12-20T10:08:00Z, during the scratch stack of another lane).
- Firing alerts: `HostRootFilesystemUsageCritical` first 2026-12-17T02:02:40Z, last 04:07:16Z;
  `HostRootFilesystemUsageHigh` first 2026-12-17T02:02:40Z, last 2026-12-20T20:07:32Z (it was not
  firing from 2026-12-17T05:07Z to 2026-12-20T07:07Z, and it fired again 2026-12-20 08:07Z-20:07Z
  when other lanes' images filled the disk to 82-86%). `GatewayRedisUnreachable` never seen.
- `nakama_health` fail count 0; collector errors 0; malformed lines 0; invalid container
  entries 0; rows without container data 0; containers per snapshot 29-38.
- Deploy hold present at 2026-12-17T02:02:40Z (the install hold), 2026-12-20T09:07:08Z and
  11:07:59Z (another lane).

## Nightly smoke runs (R1)

Scheduled runs with `createdAt` inside [START, cut], all `success` with `Build smoketest`,
`Run smoketest` and `Upload smoketest output` success:
`49959041819` 2026-12-17T02:24:42Z, `50201514212` 2026-12-18T01:29:18Z, `50424155032`
2026-12-19T01:17:06Z, `50562177559` 2026-12-20T00:57:32Z, `50706366730` 2026-12-21T01:16:28Z.
Five runs, one per UTC day 17-21, none bad, none in progress. Expected-vs-observed: section 5 said
runs are created 09:41Z-16:02Z; observed 00:57Z-02:24Z, so the creation time moved by about 9-15 h.
For the full window this matters: a run created before END (02:02:40Z on 2026-12-24) is counted, one
created after it is not, so the full-window count could be 7 or 8.

## Restore spot-check (R5)

`spotcheck.json`: run `20261220T061115Z-231151-30599`, set `20261220T032133Z`, started
2026-12-20T06:11:15Z (START + 76.1 h, inside day 3-5), finished 06:11:41Z, result PASS, 11 checks
PASS: fetch/verify/decrypt, meta restore (20 tables, 58 users rows), game restore (8 tables,
5431 `player_states` rows, 4 `schema_migrations` rows), redis restore (dbsize 6), cleanup.
Durations fetch 19 s, restore 6 s, total 26 s: information only, not an RTO.

## Analyzer defect found in phase 2

Analysed with the pre-registered END before END, R4 printed **FAIL** (`max_interval_hours` 94.68)
because it closed the last interval at the future END. That is a false FAIL. Fixed in the
`analyzer-cut` subtask: before the analysis end the open tail ends at the last snapshot and R4 is
INCOMPLETE unless an observed interval already exceeds 26 h. `--cut` was added for the shortened
window (R1 requires floor(hours / 24) runs: 4 for 97 h; the pre-registered 7 = floor(168 / 24)).
Both are recorded as deviations: the rules' thresholds for the full window are unchanged.

## Addendum (run lead, after 2026-12-24T02:33Z)

Fetch the evidence again into a results directory outside the checkout, per section 10 steps 2 and
4 (placeholders, never an address), then run this one command from the repository root:

```bash
python3 backend/deploy/host/burn-in-analyze.py --log <results-dir>/snapshots.jsonl --start 2026-12-17T02:02:40Z --end 2026-12-24T02:02:40Z --smoke-runs <results-dir>/smoke-runs.json --deploy-runs <results-dir>/deploy-runs.json --spotcheck backend/docs/measurements/2026-12-17-burn-in/spotcheck.json --projects rpg-mmo-meta > <results-dir>/verdict-full.md; echo "exit=$?"
```

It analyses the full pre-registered window with the pre-registered rules (no `--cut`). Exit 0 confirms
the shortened PASS for 168 h; exit 1 revises it to FAIL (list the rule); exit 3 means a rule is still
open (for example a nightly run in progress). The run lead writes the result as an addendum to
section 9, classifies any new in-scope event against `cd-runs-in-window.tsv`-style job evidence, and
then uninstalls the collector per section 10 step 8. Earliest date: 2026-12-24T02:33Z.

## Verdict tables (final)

Shortened window (`--cut 2026-12-21T03:02:40Z`, run over the committed data, exit 0):

```text
Window: 2026-12-17T02:02:40Z .. 2026-12-21T03:02:40Z (97.0 h of 168.0 h pre-registered)
SHORTENED by --cut (owner decision): this is not the pre-registered 7-day result.

| Rule | Verdict | Evidence |
| --- | --- | --- |
| R1 Nightly smoke | PASS | {"failed_or_unexecuted_run_ids": [], "in_progress_run_ids": [], "required": 4, "scheduled_runs": 5, "window_end": "2026-12-21T03:02:40Z"} |
| R2 Zero unplanned restarts | PASS | {"planned_events": 22, "unplanned_events": 0} |
| R3 Hourly coverage | PASS | {"coverage_pct": 98.98, "expected": 98, "found": 98, "gaps_over_2h": [], "hourly_slots": 97, "malformed_lines": 0} |
| R4 Backup interval <= 26 h | PASS | {"failure_times": [], "max_interval_hours": 24.036666666666665, "successful_completions": 4} |
| R5 Restore spot-check on day 3-5 | PASS | {"finished_at": "2026-12-20T06:11:41Z", "result": "PASS", "started_at": "2026-12-20T06:11:15Z"} |

Overall: PASS
```

Pre-registered window as of the cut (no `--cut`, now 2026-12-21T03:03Z, exit 3). Note: the open-window R4 is INCOMPLETE only with the fixed analyzer; the analyzer at 385edcf5 printed R4 FAIL (max_interval_hours 94.68):

```text
Window: 2026-12-17T02:02:40Z .. 2026-12-24T02:02:40Z (168.0 h of 168.0 h pre-registered)

| Rule | Verdict | Evidence |
| --- | --- | --- |
| R1 Nightly smoke | INCOMPLETE | {"failed_or_unexecuted_run_ids": [], "in_progress_run_ids": [], "required": 7, "scheduled_runs": 5, "window_end": "2026-12-24T02:02:40Z"} |
| R2 Zero unplanned restarts | PASS | {"planned_events": 22, "unplanned_events": 0} |
| R3 Hourly coverage | INCOMPLETE | {"coverage_pct": 57.396, "expected": 169, "found": 98, "gaps_over_2h": [], "hourly_slots": 97, "malformed_lines": 0} |
| R4 Backup interval <= 26 h | INCOMPLETE | {"failure_times": [], "max_interval_hours": 24.036666666666665, "observed_until": "2026-12-21T02:07:31Z", "successful_completions": 4, "window_open": true} |
| R5 Restore spot-check on day 3-5 | PASS | {"finished_at": "2026-12-20T06:11:41Z", "result": "PASS", "started_at": "2026-12-20T06:11:15Z"} |

Overall: INCOMPLETE
```
Reproduce command for the README: the first command above (with `--cut`), from the repository root.
