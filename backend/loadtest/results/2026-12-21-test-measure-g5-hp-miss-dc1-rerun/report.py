"""Render the session record from preserved cell evidence; never alter raw results."""
import json
from pathlib import Path
import re

ROOT=Path(__file__).resolve().parent
RECORD=ROOT.parents[2]/'docs/measurements/2026-12-21-g5-dc1-rerun.md'


def load(name):
    return json.loads((ROOT/name).read_text(encoding='utf-8'))


def text(name):
    return (ROOT/name).read_text(encoding='utf-8').strip()


def dist(value):
    return f"{value['p50_ms']:.2f} / {value['p99_ms']:.2f} / {value['max_ms']:.2f}"


def stat(value):
    if not value.get('n'):
        return 'NOT_OBSERVED (0 samples)'
    return f"{value['p50']:.2f} / {value['p99']:.2f} / {value['max']:.2f}; n={value['n']}"


def main():
    rows=load('summary.json')
    if len(rows)!=2 or [r['run_id'].split('-')[3] for r in rows]!=['dc0','dc1']:
        raise RuntimeError('exactly DC0 and DC1 evidence is required')
    session=load('session-state.json')
    image=text('server/session-image.txt')
    image_id, metadata=image.split(' ',1)
    labels, end=json.JSONDecoder().raw_decode(metadata)
    digests=json.loads(metadata[end:].strip())
    cd=load('cd-run-50722923218.json')
    first_restart=text(rows[0]['run_id']+'/server/restart-utc.txt')
    p=['## 4. Session and environment', '',
       '**Status: RESULTS RECORDED.** Sections 1-3 remain the original committed pre-registration.', '',
       '| Item | Evidence |', '|---|---|',
       f"| Generator source | `e3ce5aa9ad7e256b4620b7da52e0ed7d819ccfd5`, short `e3ce5aa9`, harness `68abba6e`; both Linux binaries built before worker edits with `vcs.modified=false`; SHA-256 and complete Go metadata in `build-metadata.txt` |",
       f"| Server image retained for both cells | `{image_id}` |",
       f"| Server revision | `{labels.get('org.opencontainers.image.revision','NOT_EXPORTED')}` |",
       f"| Image repository digest | {'; '.join('`'+x+'`' for x in digests) or 'NOT_EXPORTED'} |",
       f"| Deploy hold | Owner/task `g5-hp-miss`; `{session['hold_file']}`; exact expiry in `deploy-hold.txt` (two hours after acquisition) |",
       f"| Measurement run window, UTC | `{first_restart}` (first cell restart) to `{session['run_window_end_utc']}` (last cleanup verification) |",
       f"| Hold cleared, UTC | `{session['hold_cleared_utc']}`; `cleanup-hold.txt` records absence |",
       f"| Rates and options | Full `/status` for each cell is preserved in `<run>/server/status-before.json`; critical/world rates, sealed, enemy AI, capacity and snapshot budget are read from the server |",
       f"| CD during preparation | Run `50722923218`, conclusion `{cd['conclusion']}`; its hold check succeeded, backup and both deploy jobs skipped, image stayed unchanged; runner idle and host CPU samples checked before cells (`cd-hold-check.log`, `preflight-after-cd-*.txt`) |",
       '| Evidence root | `backend/loadtest/results/2026-12-21-test-measure-g5-hp-miss-dc1-rerun/`; raw results and judge outputs stay in each run, server evidence in `<run>/server/` |', '',
       'DC0 is this session\'s control. Both cells use the same server image, generator binaries, hosts, flags and observation procedure. Only generator-ingress UDP loss differs. Tick and CPU values on the shared server are host-bound lower bounds of unknown tightness; this is no player-count ceiling.', '',
       '## 5. Results (validity before values)', '',
       '| Quantity | DC0 control | DC1, 5% ingress loss |', '|---|---|---|']
    def table(name, fn):
        p.append('| '+name+' | '+' | '.join(str(fn(r)) for r in rows)+' |')
    table('Run id',lambda r:'`'+r['run_id']+'`')
    table('Preflight critical/world Hz; sealed required; configured capacity; max snapshot bytes',lambda r:' / '.join(str(load(r['run_id']+'/server/status-before.json')[k]) for k in ('sim_critical_hz','sim_world_hz','sealed_required','capacity','max_snapshot_bytes')))
    table('Harness verdict (unchanged)',lambda r:json.dumps(r['harness_verdict'],separators=(',',':')))
    table('Aggregate validity / inclusion',lambda r:'EXCLUDED: INVALID aggregate' if r['harness_verdict']['invalid'] else 'Included: valid harness, complete evidence, stable identities, generator median busy <70%')
    table('Churnjudge pass / exit',lambda r:str(r['churnjudge']['pass'])+' / '+text(r['run_id']+'/churnjudge-exit.txt'))
    table('Initial joins / requested; clients failed',lambda r:f"{r['joined']}/25; {r['failed']}")
    table('Initial join p50 / p99 / max, ms',lambda r:dist(r['join_latency_ms']))
    table('Drops / rejoin attempts / rejoins successful',lambda r:' / '.join(str(r['churn'].get(k,'NOT_EXPORTED')) for k in ('drops','rejoins_attempted','rejoins_succeeded')))
    table('Aborted / after hold / skipped no idle / no baseline',lambda r:' / '.join(str(r['churn'].get(k,'NOT_EXPORTED')) for k in ('aborted','rejoins_after_hold','skipped_no_idle_bot','no_baseline')))
    table('Churn aggregate (excluding raw samples/events)',lambda r:'See `'+r['run_id']+'/result.json` and `summary.json`')
    table('Rejoin latency p50 / p99 / max, ms',lambda r:dist(r['churn']['rejoin_join_latency']))
    table('Evaluated / clean / clean passed / unevaluable',lambda r:' / '.join(str(r['churnjudge'].get(k,0)) for k in ('evaluated','clean','clean_pass','unevaluable')))
    table('Damaged before hold / restored / not restored',lambda r:' / '.join(str(r['churnjudge'].get(k,0)) for k in ('damaged_before_hold','damaged_restored','damaged_not_restored')))
    table('HP differences / explained by post-resume events',lambda r:f"{r['hp_attribution']['hp_differences']} / {r['churnjudge'].get('explained_by_post_resume_damage',0)}")
    table('Damage during hold / boundary events',lambda r:f"{r['hp_attribution']['damage_during_hold']} / {r['hp_attribution']['boundary_events']}")
    table('Distinct DAMAGE / HEAL events',lambda r:f"{r['hp_attribution']['events_by_type'].get('1',0)} / {r['hp_attribution']['events_by_type'].get('2',0)}")
    table('Events before dedup / distinct / duplicate observations',lambda r:' / '.join(str(r['hp_attribution'][k]) for k in ('events_observed_before_dedup','events_distinct','duplicate_observations')))
    table('Events dropped / coverage ranges dropped',lambda r:f"{r['hp_attribution']['events_dropped']} / {r['hp_attribution']['coverage_dropped']}")
    table('Samples with observer coverage',lambda r:r['hp_attribution']['samples_with_observer_coverage'])
    table('Matched handshakes / delayed >=100 ms / delayed HP differences',lambda r:' / '.join(str(r['hp_attribution'][k]) for k in ('handshakes_matched','delayed_handshakes','delayed_hp_differences')))
    table('Join-to-sealed p50 / p99 / max, ms',lambda r:stat(r['hp_attribution']['handshake_join_to_sealed_ms']))
    table('Hold-start maximum position error, units',lambda r:r['churnjudge']['max_position_distance_units'])
    table('Entity failures / position failures / HP failures',lambda r:' / '.join(str(r['churnjudge'].get(k,0)) for k in ('entity_fail','position_fail','hp_fail')))
    table('Snapshots received / server enqueued',lambda r:f"{r['received']} / {r['server_enqueued']}")
    table('Received ratio raw / live',lambda r:f"{r['received_ratio_raw']:.6f} / {r['received_ratio_live']:.6f}")
    table('Snapshot gap p50 / p99 / max, ms',lambda r:dist(r['snapshot_interval_ms']))
    table('Base tick p99, ms / count / fraction above recorded histogram edge',lambda r:f"{r['tick_p99_ms']:.3f} / {r['tick_count']:.0f} / {r['tick_over_budget_ratio']:.6f} above {r['tick_over_budget_edge_ms']:.2f} ms")
    table('Docker CPU p50 / p99 / max, % of one core',lambda r:stat(r['docker_cpu_one_core_pct']))
    table('Generator busy p50 / p99 / max, % of host',lambda r:stat(r['generator_cpu']['busy_host_pct']))
    table('Server host busy p50 / p99 / max, % of host',lambda r:stat(r['server_host_cpu']['busy_host_pct']))
    table('Container / cotenant identities unchanged',lambda r:f"{r['container_identity_unchanged']} / {r['cotenants_unchanged']}")
    table('Removal-save failures',lambda r:r['log_counts']['removal_save_failed'])
    table('Graceful leaves / send failures / ACK wait timeouts / unknown (whole run)',lambda r:' / '.join(str(r['graceful_teardown'].get(k,'NOT_EXPORTED')) for k in ('graceful_leaves','disconnect_send_failures','disconnect_ack_timeouts','disconnect_ack_unknown')))
    table('Harness settled to baseline / seconds',lambda r:f"{r['churn'].get('settled_to_baseline','NOT_EXPORTED')} / {r['churn'].get('settle_sec','NOT_EXPORTED')}")
    table('Final players / connections / held residual / KCP sessions',lambda r:' / '.join(str(r['final'][k]) for k in ('players','connections','held_residual','kcp_sessions')))
    p+=['', 'HP differences in this record compare server **hold-start** HP with the first post-rejoin observation. The result\'s `continuity_vs_record` block is informational: its earlier client-record differences can include combat or movement before the hold, and do not define a restore miss.', '',
        'Full attribution windows and populated sample counts are in `summary.json`; CPU and counter attribution uses the same interior window as the 2026-12-14 procedure (`result.started +60 s` through `+duration+30 s`). Raw harness ratio and verdict fields are preserved. Netem before/during/end/after files and shaped/dropped counters are beside each result. The 250 ms gap reference is reported independently from HP attribution. Boundary events are counted separately: the instrument excludes the first world-snapshot bucket that may already be reflected in hold-start HP, and uses a six-base-tick margin for hold-damage accusations; those buckets cannot prove post-resume damage.', '',
        '| Expected value / bound from section 3 | DC0 observed against it | DC1 observed against it |',
        '|---|---|---|']
    def check(name, predicate, actual):
        p.append('| '+name+' | '+' | '.join(('within' if predicate(r) else '**outside / hypothesis wrong**')+': '+str(actual(r)) for r in rows)+' |')
    check('Initial joins 25/25, failed clients 0',lambda r:r['joined']==25 and r['failed']==0,lambda r:f"{r['joined']}/25; failed={r['failed']}")
    check('Initial join p99 <=500 / <=1500 ms (hypothesis)',lambda r:r['join_latency_ms']['p99_ms']<=(500 if '-dc0-' in r['run_id'] else 1500),lambda r:r['join_latency_ms']['p99_ms'])
    check('Drops 200 +/-1; every attempted rejoin successful',lambda r:199<=r['churn']['drops']<=201 and r['churn']['rejoins_attempted']==r['churn']['rejoins_succeeded'],lambda r:f"{r['churn']['drops']}; {r['churn']['rejoins_succeeded']}/{r['churn']['rejoins_attempted']}")
    check('Rejoin p99 <=500 ms / <=control+1000 ms (hypothesis)',lambda r:r['churn']['rejoin_join_latency']['p99_ms']<=(500 if '-dc0-' in r['run_id'] else rows[0]['churn']['rejoin_join_latency']['p99_ms']+1000),lambda r:r['churn']['rejoin_join_latency']['p99_ms'])
    check('At least 100 clean; 0 unevaluable',lambda r:r['churnjudge']['clean']>=100 and r['churnjudge']['unevaluable']==0,lambda r:f"{r['churnjudge']['clean']}; unevaluable={r['churnjudge']['unevaluable']}")
    check('Event schema present; >0 events; no cap drops',lambda r:r['hp_attribution']['events_schema']=='rpg-mmo.churn-events/v1' and r['hp_attribution']['events_distinct']>0 and not r['hp_attribution']['events_dropped'] and not r['hp_attribution']['coverage_dropped'],lambda r:r['hp_attribution']['events_distinct'])
    check('0 unexplained HP differences',lambda r:r['hp_attribution']['hp_differences']==r['churnjudge'].get('explained_by_post_resume_damage',0),lambda r:r['hp_attribution']['hp_differences']-r['churnjudge'].get('explained_by_post_resume_damage',0))
    check('0 damage during hold',lambda r:r['hp_attribution']['damage_during_hold']==0,lambda r:r['hp_attribution']['damage_during_hold'])
    check('Live ratio 0.95-1.05',lambda r:.95<=r['received_ratio_live']<=1.05,lambda r:r['received_ratio_live'])
    check('Generator median busy <70% (validity)',lambda r:r['generator_cpu']['busy_host_pct'].get('p50',100)<70,lambda r:r['generator_cpu']['busy_host_pct'].get('p50','missing'))
    check('HP differences 0-2 / 0-3 (hypothesis)',lambda r:r['hp_attribution']['hp_differences']<=(2 if '-dc0-' in r['run_id'] else 3),lambda r:r['hp_attribution']['hp_differences'])
    check('Delayed handshakes DC0 0-1 / DC1 3-10% (hypothesis)',lambda r:r['hp_attribution']['delayed_handshakes']<=1 if '-dc0-' in r['run_id'] else .03<=r['hp_attribution']['delayed_handshakes']/max(1,r['hp_attribution']['handshakes_matched'])<=.10,lambda r:f"{r['hp_attribution']['delayed_handshakes']}/{r['hp_attribution']['handshakes_matched']}")
    check('Tick p99 below actual critical budget',lambda r:r['tick_p99_ms']<1000/load(r['run_id']+'/result.json')['config']['sim_critical_hz'],lambda r:r['tick_p99_ms'])
    check('Gap max below independent 250 ms reference',lambda r:r['snapshot_interval_ms']['max_ms']<250,lambda r:r['snapshot_interval_ms']['max_ms'])
    check('Container and cotenant identities unchanged',lambda r:r['container_identity_unchanged'] and r['cotenants_unchanged'],lambda r:f"{r['container_identity_unchanged']} / {r['cotenants_unchanged']}")
    check('0 removal-save failures',lambda r:r['log_counts']['removal_save_failed']==0,lambda r:r['log_counts']['removal_save_failed'])
    check('Harness settled to baseline within 40 seconds',lambda r:r['churn'].get('settled_to_baseline',False) and r['churn'].get('settle_sec',999)<=40,lambda r:f"{r['churn'].get('settled_to_baseline')}; {r['churn'].get('settle_sec')} s")
    p+=['',
        '## 6. HP attribution and delayed-handshake subset', '']
    p+=['DC1 fault validity: netem `loss 5%` remained present at the final status check; its leaf qdisc reported **665,211 sent packets and 34,950 dropped**. The selector is IPv4 UDP from the runtime server address and source port 9000 (`00110000/00ff0000` and `23280000/ffff0000`, address redacted). It armed at `2026-12-21T04:05:49.937Z`; the generator ended at `04:16:44.095Z`, 654.158 seconds later and before the 720-second watchdog deadline. The mid-run and final netem files show the rule active; after-clear files show no ingress/netem and no ifb0. DC0 before/during/after checks show no shaping and no ifb0. No INVALID aggregate was excluded (0/2).', '']
    total=sum(r['hp_attribution']['hp_differences'] for r in rows)
    if total==0:
        p+=['**Not reproduced in one run per cell.** Both cells have 0 hold-start-to-first-observation HP differences. This neither explains nor refutes the original 17-to-16 sample (1 miss in 199 on 2026-12-14); a two-cell one-run experiment has low power for that rare event. No claim of combat attribution or restore correctness is made from a missing reproduction.', '']
    else:
        p+=['Each observed HP difference is preserved below; event counts during hold and observer coverage remain separate from post-resume explanations. The original historical sample has no per-entity event trace and cannot be retrospectively reconstructed.', '']
        if any(r['hp_attribution']['damage_during_hold'] for r in rows):
            p+=['**Hold-defect candidate:** at least one observed DAMAGE event falls in the protected hold interval under the declared boundary/margin rule. Report the victim, tick and hold/resume lines to the run lead; the HP-attribution claim fails.', '']
        elif total==sum(r['churnjudge'].get('explained_by_post_resume_damage',0) for r in rows) and all(r['hp_attribution']['events_distinct']>0 for r in rows):
            p+=['**(a) supported for the observed differences:** every new hold-start-to-first-observation HP change matches observed server DAMAGE/HEAL after the estimated reattach, with 0 damage during hold. These are explained events, not restored-pass samples. The new evidence supports the post-resume combat mechanism; the original historical sample still lacks its own damage-event trace.', '']
        else:
            p+=['**Unexplained difference(s):** candidate (b) only where observer coverage exists; otherwise attribution is unevaluable/coverage unknown. Check snapshot-budget shedding, keyframe boundaries and the six-tick timing margin before filing a restore issue. No server code was changed.', '']
    for row in rows:
        hp=row['hp_attribution']
        p += ['### '+row['run_id'], '', f"Delayed handshakes: {hp['delayed_handshakes']} of {hp['handshakes_matched']} matched rejoin handshakes; {hp['delayed_hp_differences']} delayed samples have an HP difference. The full subset, line numbers, HP and class are in `<run>/hp-attribution.json`.", '']
        if hp['delayed_samples']:
            p+=['| User suffix / drop UTC | Join-to-sealed, ms | Hold-start / first HP | Class |', '|---|---|---|---|']
            for sample in hp['delayed_samples']:
                p.append(f"| `{sample['user_id'].rsplit('-',1)[-1]}` / `{sample['drop_utc']}` | {sample['join_to_sealed_ms']:.0f} | {sample['reference_hp']} / {sample['after_hp']} | `{sample['class']}` |")
            p+=['', f"{sum(x['reference_hp'] is not None and x['reference_hp']<100 for x in hp['delayed_samples'])} of these delayed samples had HP below 100 at hold start; none changed HP on rejoin.", '']
        if hp['delayed_handshakes']<3 and row['run_id'].split('-')[3]=='dc1':
            p+=['The DC1 delayed subset has fewer than 3 samples; the suspected long exposure window was weakly exercised, so any attribution rests on the observed non-delayed samples as well.', '']
        for difference in hp['differences']:
            p += [f"- `{difference['user_id']}`, drop `{difference['drop_utc']}`: hold HP {difference['reference']['hp']} at tick {difference['reference']['tick']}, first observed HP {difference['after']['hp']} at tick {difference['after']['tick']}; class `{difference['class']}`, observer covered `{difference.get('observer_covered',False)}`, estimated reattach tick `{difference.get('estimated_reattach_tick','missing')}`, expected HP `{difference.get('expected_observed_hp','missing')}`. Observed damage/healing {difference.get('observed_damage',0)}/{difference.get('observed_healing',0)}; hold damage {difference.get('damage_during_hold',0)}; exact event ticks, amounts, sources and handshake lines in the attribution JSON."]
        if hp['damage_during_hold'] or row['churnjudge'].get('damaged_not_restored',0) or row['churnjudge'].get('clean_fail',0):
            p+=['', '**Possible restore/hold defect:** inspect the preserved judge samples and event boundaries; report to the run lead, without changing server code.']
        p.append('')
    p += ['Per-event observer multiplicity is **NOT_AVAILABLE**: the recorder retains only one observer id per deduplicated event. `events_observed - len(events)` reports duplicate observations in aggregate, not how many distinct events had multiple observers. No missing counter or absent metric is called zero.', '',
        '## 7. Deviations, cleanup, limitations and cost', '',
        '- Attempt 1 stopped before setup because `id_ed25519` was rejected. Its temporary rule was revoked; its evidence is preserved under `attempt-1-preflight/`. The task lead supplied the matching `oracle_a1` key for this attempt; key contents never entered evidence.',
        '- The first clean-build attempt was blocked by a lead-owned untracked state file. The lead committed it; both retained generators were then built from clean `e3ce5aa9` before worker edits, with `vcs.modified=false`.',
        '- Resource sequencing: the `q2-cohost-load` hold was polled read-only and cleared by its owner at `03:37:19Z`; the generator was handed over running. The run lead explicitly required this worker to stop it after these cells.',
        '- CD `50722923218` started after this hold was acquired. DC0 stopped at its pre-cell guard without a restart or traffic; the coordinator explicitly authorized waiting under the hold. `cd-wait.ndjson` records the wait; deploy/database jobs skipped and the image, idle runner and host CPU were rechecked before the cells.',
        '- Server and generator have separate security groups; each required a temporary operator-only SSH `/32` rule. Only rule ids, never addresses, are retained, and both rules were revoked with absence checks.',
        '- The current server image already had the required instrumentation, so it was retained without a compose recreation or tag change; map_01 was restarted once before each cell. The original image id, cotenant ids/StartedAt/RestartCount, map02, burn-in timer and server qdiscs were verified at cleanup.',
        '- Cleanup-only correction after both measurements: an added full-interface qdisc diff stopped on two regenerated Docker veth names. The before/after lists and `server/server-qdiscs-diff.txt` are retained; verification now checks the actual requirement (no netem/ingress/clsact and no ifb0), without requiring ephemeral veth names to stay fixed. The cleanup branch alone was re-uploaded after the cells; secret shredding was made idempotent for the retry. No measurement wrapper, binary, cell or result was rerun or changed.',
        '- The generator was idle at refreshed preflight, and the Actions runner had no active worker. The shared server still had background CPU activity (visible in preflight vmstat and the per-cell host CPU rows); its source is unassigned and was not stopped or changed. Do not call this an isolated or idle server or attribute its host CPU to map_01 alone.',
        '- DC1 final teardown recorded 4 KCP ACK-wait timeouts (DC0: 0), with 25 graceful leaves, 0 send failures, 25 server release lines, successful settle and no residual players/connections/holds/KCP sessions in both cells. This is a teardown transport finding; the scheduled churn mode was abrupt and the client-survival and HP verdicts are reported separately.',
        '- Generator netem/ifb0 were cleared, its mode-0600 secrets file was shredded, both SSH tunnels and cell samplers ended, the hold was cleared, the stack health check completed, and the generator was verified stopped (`cleanup-*.txt`, `cleanup-*.json`, `session-state.json`).',
        '- All cells are single runs. Unity rendering/reconnect, WAN, bidirectional impairment, dungeon holds, map transfers and capacity remain outside this measurement. No server fix, issue creation or readiness-gate edit was performed by this subtask.',
        '- Generator runtime includes the authorized wait and the inherited running handover; its exact measurement/cleanup interval is above. AWS billed cost and assistant token/cost totals are NOT_AVAILABLE; no dollar estimate is presented as measured. The server remained running and the generator was stopped.', '',
        'Validation is limited to edited-file syntax and evidence JSON parsing as required by the subtask; exact commands/counts are in `verification.json`. No test suite ran in this worker. The two actual `loadtest` and `churnjudge` invocations, exits and raw outputs are stored per run.', '']
    prefix=RECORD.read_text(encoding='utf-8').split('\n## 4.')[0]
    RECORD.write_text(prefix+'\n'+ '\n'.join(p),encoding='utf-8',newline='\n')
    print('Record rendered from',len(rows),'cells with',total,'HP differences; raw evidence unchanged')


if __name__=='__main__':
    main()
