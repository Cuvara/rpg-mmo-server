"""Render sections 4-7 of the 2026-12-22 record from preserved cell evidence; never alter raw results.

Adapted from the 2026-12-21 report helper. Differences: five cells (dc0 control, dc1a-dc1d),
the helper lives beside the record while the evidence lives under the results root, and
section 6 carries the pre-registered combined count (record section 3.5) with the
2026-12-14 and 2026-12-21 counts as constants.

Run once after analyze.py. Hand-written deviations go below the DEVIATIONS_MARKER line of
the record; a re-render keeps everything below that marker.
"""
import json
import math
from pathlib import Path
import re

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[3]
ROOT = REPO/'backend/loadtest/results/2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells'
RECORD = HERE.parent/'2026-12-22-g5-dc1-cells.md'
PREFIX = 'g5-dc1-cells-'
CELLS = ('dc0', 'dc1a', 'dc1b', 'dc1c', 'dc1d')
DEVIATIONS_MARKER = '<!-- HAND-WRITTEN DEVIATIONS BELOW (kept on re-render) -->'
EXPLAINED = 'explained_by_post_resume_damage'

# Counts of earlier runs, fixed constants taken from their records (not recomputed):
# (pool, date, run id, N evaluated, D hp differences, E explained (a), U unexplained, C coverage-unknown)
HISTORICAL = (
    ('DC1', '2026-12-14', 'downlink-g5-dc1-20261214T133806Z', 199, 1, 0, 1, 0),   # sample 00020; no event field: unattributed
    ('DC1', '2026-12-21', 'g5-dc1-rerun-dc1-20261221T040552Z', 200, 0, 0, 0, 0),
    ('DC0', '2026-12-14', 'downlink-g5-dc0-20261214T132358Z', 200, 0, 0, 0, 0),
    ('DC0', '2026-12-21', 'g5-dc1-rerun-dc0-20261221T035158Z', 200, 0, 0, 0, 0),
)
HISTORICAL_NOTE = {
    'downlink-g5-dc1-20261214T133806Z': 'one difference (`00020`, hp 17 to 16), no event field: unattributed, counted as U',
}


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


def cell_of(run_id):
    return run_id[len(PREFIX):].split('-')[0]


def is_control(run_id):
    return cell_of(run_id) == 'dc0'


def counts(row):
    """N evaluated, D hp differences, E explained (a), U unexplained with coverage, C coverage unknown, H hold damage."""
    diffs = row['hp_attribution']['differences']
    explained = sum(1 for d in diffs if d.get('class') == EXPLAINED)
    unexplained = sum(1 for d in diffs if d.get('class') != EXPLAINED and d.get('observer_covered'))
    unknown = sum(1 for d in diffs if d.get('class') != EXPLAINED and not d.get('observer_covered'))
    return {'N': row['churnjudge']['evaluated'], 'D': len(diffs), 'E': explained, 'U': unexplained,
            'C': unknown, 'H': row['hp_attribution']['damage_during_hold']}


def netem_check(run_id):
    """Netem lifecycle evidence per cell: absent for dc0; present, shaping and cleared for dc1x."""
    base = ROOT/run_id
    def read(name):
        path = base/name
        return path.read_text(encoding='utf-8') if path.exists() else None
    end, after, during, counters = read('netem-end.txt'), read('netem-after.txt'), read('netem-during.txt'), read('netem-counters-end.txt')
    if end is None or after is None or during is None:
        return False, 'netem before/during/end/after evidence missing'
    if 'qdisc netem' in after or 'qdisc ingress' in after or 'ifb0: absent' not in after:
        return False, 'shaping still present after clear'
    if is_control(run_id):
        shaped = any('qdisc netem' in t or 'qdisc ingress' in t for t in (end, during))
        return (not shaped), 'no ingress qdisc, no netem, no ifb0' if not shaped else 'shaping present in the control'
    if 'qdisc netem' not in end or 'loss 5%' not in end or 'qdisc ingress' not in end:
        return False, 'netem 5 % ingress rule not present at the end of the cell'
    match = re.search(r'qdisc netem [^\n]*loss 5%[^\n]*\n Sent (\d+) bytes (\d+) pkt \(dropped (\d+)', counters or '')
    if not match or int(match[2]) == 0 or int(match[3]) == 0:
        return False, 'netem counters missing or zero shaped/dropped packets'
    return True, f"netem loss 5%: {int(match[2]):,} shaped packets, {int(match[3]):,} dropped; absent after clear"


def validity(row):
    """Reasons a cell is excluded (section 2.4); empty list = valid and included."""
    reasons = []
    if row['harness_verdict']['invalid']:
        reasons.append('harness verdict INVALID')
    hp = row['hp_attribution']
    if hp['events_schema'] != 'rpg-mmo.churn-events/v1' or hp['events_distinct'] <= 0:
        reasons.append('event field absent or zero events (instrument not live)')
    if hp['events_dropped'] or hp['coverage_dropped']:
        reasons.append('event or coverage ranges dropped')
    if not (row['container_identity_unchanged'] and row['cotenants_unchanged']):
        reasons.append('container or cotenant identity changed')
    if row['generator_cpu']['busy_host_pct'].get('p50', 100) >= 70:
        reasons.append('generator median busy at or above 70 %')
    if not .95 <= row['received_ratio_live'] <= 1.05:
        reasons.append('live snapshot ratio outside 0.95-1.05')
    ok, detail = netem_check(row['run_id'])
    if not ok:
        reasons.append('netem evidence: '+detail)
    return reasons


def pct(value):
    return f'{value*100:.2f} %'


def main():
    summary = load('summary.json')
    rows_all = sorted(summary, key=lambda r: (CELLS.index(cell_of(r['run_id'])), r['run_id']))
    excluded_files = sorted(p.parent.name for p in ROOT.glob(PREFIX+'*/INVALID.txt'))
    invalid = {r['run_id']: validity(r) for r in rows_all}
    rows = rows_all
    included = [r for r in rows if not invalid[r['run_id']]]
    session = load('session-state.json')
    metadata = text('build-metadata.txt')
    image = text('server/session-image.txt')
    image_id, rest = image.split(' ', 1)
    labels, end = json.JSONDecoder().raw_decode(rest)
    digests = json.loads(rest[end:].strip())
    first_restart = min(q.read_text(encoding='utf-8').strip() for q in ROOT.glob(PREFIX+'*/server/restart-utc.txt'))
    commit = re.search(r'generator_commit=(\S+)', metadata)
    p = ['## 4. Session and environment', '',
         '**Status: RESULTS RECORDED.** Sections 1-3 remain the original committed pre-registration.', '',
         '| Item | Evidence |', '|---|---|',
         f"| Generator source | `{commit[1] if commit else 'NOT_EXPORTED'}`; both Linux binaries built with `vcs.modified=false`; SHA-256 and complete Go metadata in `build-metadata.txt` |",
         f"| Server image retained for all cells | `{image_id}` |",
         f"| Server revision | `{labels.get('org.opencontainers.image.revision', 'NOT_EXPORTED')}` |",
         f"| Image repository digest | {'; '.join('`'+x+'`' for x in digests) or 'NOT_EXPORTED'} |",
         f"| Deploy hold | Owner/task `i4b-dc1-cells`; `{session['hold_file']}`; exact expiry in `deploy-hold.txt`; renewals {session.get('hold_renewals', 0)} (`hold-renewal.txt` when present) |",
         f"| Measurement run window, UTC | `{first_restart}` (first cell restart) to `{session.get('run_window_end_utc', 'NOT_RECORDED')}` (last cleanup verification) |",
         f"| Hold cleared, UTC | `{session.get('hold_cleared_utc', 'NOT_RECORDED')}`; `cleanup-hold.txt` records absence |",
         f"| Series state | {'STOPPED: '+session['series_stopped'] if session.get('series_stopped') else 'not stopped by a stop rule'}; cells run in order: {', '.join(session.get('cells_done', [])) or 'none'} |",
         '| Evidence root | `backend/loadtest/results/2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells/`; raw results and judge outputs stay in each run, server evidence in `<run>/server/` |', '',
         'DC0 is this session\'s control. All cells use the same server image, generator binaries, hosts, flags and observation procedure. Only generator-ingress UDP loss differs. Tick and CPU values on the shared server are host-bound lower bounds of unknown tightness; this is no player-count ceiling.', '',
         '## 5. Results (validity before values)', '']
    head = '| Quantity | '+' | '.join(cell_of(r['run_id']).upper()+(' control' if is_control(r['run_id']) else ', 5% ingress loss') for r in rows)+' |'
    p += [head, '|---|'+'---|'*len(rows)]

    def table(name, fn):
        p.append('| '+name+' | '+' | '.join(str(fn(r)) for r in rows)+' |')

    table('Run id', lambda r: '`'+r['run_id']+'`')
    table('Preflight critical/world Hz; sealed required; configured capacity; max snapshot bytes', lambda r: ' / '.join(str(load(r['run_id']+'/server/status-before.json')[k]) for k in ('sim_critical_hz', 'sim_world_hz', 'sealed_required', 'capacity', 'max_snapshot_bytes')))
    table('Harness verdict (unchanged)', lambda r: json.dumps(r['harness_verdict'], separators=(',', ':')))
    table('Aggregate validity / inclusion', lambda r: 'EXCLUDED: '+'; '.join(invalid[r['run_id']]) if invalid[r['run_id']] else 'Included: valid harness, complete evidence, stable identities, generator median busy <70%, netem evidence as registered')
    table('Churnjudge pass / exit', lambda r: str(r['churnjudge']['pass'])+' / '+text(r['run_id']+'/churnjudge-exit.txt'))
    table('Initial joins / requested; clients failed', lambda r: f"{r['joined']}/25; {r['failed']}")
    table('Initial join p50 / p99 / max, ms', lambda r: dist(r['join_latency_ms']))
    table('Drops / rejoin attempts / rejoins successful', lambda r: ' / '.join(str(r['churn'].get(k, 'NOT_EXPORTED')) for k in ('drops', 'rejoins_attempted', 'rejoins_succeeded')))
    table('Aborted / after hold / skipped no idle / no baseline', lambda r: ' / '.join(str(r['churn'].get(k, 'NOT_EXPORTED')) for k in ('aborted', 'rejoins_after_hold', 'skipped_no_idle_bot', 'no_baseline')))
    table('Churn aggregate (excluding raw samples/events)', lambda r: 'See `'+r['run_id']+'/result.json` and `summary.json`')
    table('Rejoin latency p50 / p99 / max, ms', lambda r: dist(r['churn']['rejoin_join_latency']))
    table('Evaluated / clean / clean passed / unevaluable', lambda r: ' / '.join(str(r['churnjudge'].get(k, 0)) for k in ('evaluated', 'clean', 'clean_pass', 'unevaluable')))
    table('Damaged before hold / restored / not restored', lambda r: ' / '.join(str(r['churnjudge'].get(k, 0)) for k in ('damaged_before_hold', 'damaged_restored', 'damaged_not_restored')))
    table('HP differences D / explained E / unexplained U / coverage-unknown C', lambda r: ' / '.join(str(counts(r)[k]) for k in ('D', 'E', 'U', 'C')))
    table('Damage during hold / boundary events', lambda r: f"{r['hp_attribution']['damage_during_hold']} / {r['hp_attribution']['boundary_events']}")
    table('Distinct DAMAGE / HEAL events', lambda r: f"{r['hp_attribution']['events_by_type'].get('1', 0)} / {r['hp_attribution']['events_by_type'].get('2', 0)}")
    table('Events before dedup / distinct / duplicate observations', lambda r: ' / '.join(str(r['hp_attribution'][k]) for k in ('events_observed_before_dedup', 'events_distinct', 'duplicate_observations')))
    table('Events dropped / coverage ranges dropped', lambda r: f"{r['hp_attribution']['events_dropped']} / {r['hp_attribution']['coverage_dropped']}")
    table('Samples with observer coverage', lambda r: r['hp_attribution']['samples_with_observer_coverage'])
    table('Matched handshakes / delayed >=100 ms / delayed HP differences', lambda r: ' / '.join(str(r['hp_attribution'][k]) for k in ('handshakes_matched', 'delayed_handshakes', 'delayed_hp_differences')))
    table('Join-to-sealed p50 / p99 / max, ms', lambda r: stat(r['hp_attribution']['handshake_join_to_sealed_ms']))
    table('Hold-start maximum position error, units', lambda r: r['churnjudge']['max_position_distance_units'])
    table('Entity failures / position failures / HP failures', lambda r: ' / '.join(str(r['churnjudge'].get(k, 0)) for k in ('entity_fail', 'position_fail', 'hp_fail')))
    table('Snapshots received / server enqueued', lambda r: f"{r['received']} / {r['server_enqueued']}")
    table('Received ratio raw / live', lambda r: f"{r['received_ratio_raw']:.6f} / {r['received_ratio_live']:.6f}")
    table('Snapshot gap p50 / p99 / max, ms', lambda r: dist(r['snapshot_interval_ms']))
    table('Base tick p99, ms / count / fraction above recorded histogram edge', lambda r: f"{r['tick_p99_ms']:.3f} / {r['tick_count']:.0f} / {r['tick_over_budget_ratio']:.6f} above {r['tick_over_budget_edge_ms']:.2f} ms")
    table('Docker CPU p50 / p99 / max, % of one core', lambda r: stat(r['docker_cpu_one_core_pct']))
    table('Generator busy p50 / p99 / max, % of host', lambda r: stat(r['generator_cpu']['busy_host_pct']))
    table('Server host busy p50 / p99 / max, % of host', lambda r: stat(r['server_host_cpu']['busy_host_pct']))
    table('Netem evidence', lambda r: netem_check(r['run_id'])[1])
    table('Container / cotenant identities unchanged', lambda r: f"{r['container_identity_unchanged']} / {r['cotenants_unchanged']}")
    table('Removal-save failures', lambda r: r['log_counts']['removal_save_failed'])
    table('Graceful leaves / send failures / ACK wait timeouts / unknown (whole run)', lambda r: ' / '.join(str(r['graceful_teardown'].get(k, 'NOT_EXPORTED')) for k in ('graceful_leaves', 'disconnect_send_failures', 'disconnect_ack_timeouts', 'disconnect_ack_unknown')))
    table('Harness settled to baseline / seconds', lambda r: f"{r['churn'].get('settled_to_baseline', 'NOT_EXPORTED')} / {r['churn'].get('settle_sec', 'NOT_EXPORTED')}")
    table('Final players / connections / held residual / KCP sessions', lambda r: ' / '.join(str(r['final'][k]) for k in ('players', 'connections', 'held_residual', 'kcp_sessions')))
    p += ['', 'HP differences in this record compare server **hold-start** HP with the first post-rejoin observation. The result\'s `continuity_vs_record` block is informational: its earlier client-record differences can include combat or movement before the hold, and do not define a restore miss.', '',
          'Full attribution windows and populated sample counts are in `summary.json`; CPU and counter attribution uses the same interior window as the 2026-12-14 procedure (`result.started +60 s` through `+duration+30 s`). Raw harness ratio and verdict fields are preserved. Netem before/during/end/after files and shaped/dropped counters are beside each result. The 250 ms gap reference is reported independently from HP attribution. Boundary events are counted separately: the instrument excludes the first world-snapshot bucket that may already be reflected in hold-start HP, and uses an Hz-scaled margin of round(0.1 x critical Hz) ticks for hold-damage accusations; those buckets cannot prove post-resume damage.', '']
    if excluded_files:
        p += ['Excluded runs (INVALID.txt present, so analyze.py left them out of `summary.json`): '+', '.join('`'+x+'` ('+text(x+'/INVALID.txt')+')' for x in excluded_files)+'.', '']

    control = next((r for r in included if is_control(r['run_id'])), None)
    p += ['| Expected value / bound from section 3 | '+' | '.join(cell_of(r['run_id']).upper() for r in rows)+' |', '|---|'+'---|'*len(rows)]

    def check(name, predicate, actual):
        cols = []
        for r in rows:
            verdict = predicate(r)
            label = 'NOT_EVALUABLE' if verdict is None else ('within' if verdict else '**outside / hypothesis wrong**')
            cols.append(label+': '+str(actual(r)))
        p.append('| '+name+' | '+' | '.join(cols)+' |')

    check('Initial joins 25/25, failed clients 0', lambda r: r['joined'] == 25 and r['failed'] == 0, lambda r: f"{r['joined']}/25; failed={r['failed']}")
    check('Initial join p99 <=500 / <=1500 ms (hypothesis)', lambda r: r['join_latency_ms']['p99_ms'] <= (500 if is_control(r['run_id']) else 1500), lambda r: r['join_latency_ms']['p99_ms'])
    check('Drops 200 +/-1; every attempted rejoin successful', lambda r: 199 <= r['churn']['drops'] <= 201 and r['churn']['rejoins_attempted'] == r['churn']['rejoins_succeeded'], lambda r: f"{r['churn']['drops']}; {r['churn']['rejoins_succeeded']}/{r['churn']['rejoins_attempted']}")
    check('Rejoin p99 <=500 ms / <=control+1000 ms (hypothesis)', lambda r: r['churn']['rejoin_join_latency']['p99_ms'] <= 500 if is_control(r['run_id']) else (None if control is None else r['churn']['rejoin_join_latency']['p99_ms'] <= control['churn']['rejoin_join_latency']['p99_ms']+1000), lambda r: r['churn']['rejoin_join_latency']['p99_ms'])
    check('At least 100 clean; 0 unevaluable', lambda r: r['churnjudge']['clean'] >= 100 and r['churnjudge']['unevaluable'] == 0, lambda r: f"{r['churnjudge']['clean']}; unevaluable={r['churnjudge']['unevaluable']}")
    check('Event schema present; >0 events; no cap drops', lambda r: r['hp_attribution']['events_schema'] == 'rpg-mmo.churn-events/v1' and r['hp_attribution']['events_distinct'] > 0 and not r['hp_attribution']['events_dropped'] and not r['hp_attribution']['coverage_dropped'], lambda r: r['hp_attribution']['events_distinct'])
    check('0 unexplained HP differences (U = 0, C = 0)', lambda r: counts(r)['U'] == 0 and counts(r)['C'] == 0, lambda r: f"U={counts(r)['U']}, C={counts(r)['C']}")
    check('0 damage during hold', lambda r: r['hp_attribution']['damage_during_hold'] == 0, lambda r: r['hp_attribution']['damage_during_hold'])
    check('Live ratio 0.95-1.05', lambda r: .95 <= r['received_ratio_live'] <= 1.05, lambda r: r['received_ratio_live'])
    check('Generator median busy <70% (validity)', lambda r: r['generator_cpu']['busy_host_pct'].get('p50', 100) < 70, lambda r: r['generator_cpu']['busy_host_pct'].get('p50', 'missing'))
    check('HP differences 0-2 / 0-3 (hypothesis)', lambda r: counts(r)['D'] <= (2 if is_control(r['run_id']) else 3), lambda r: counts(r)['D'])
    check('Every HP difference explained (E = D)', lambda r: counts(r)['E'] == counts(r)['D'], lambda r: f"E={counts(r)['E']}, D={counts(r)['D']}")
    check('Observer coverage at least 95% of evaluated (hypothesis)', lambda r: r['hp_attribution']['samples_with_observer_coverage'] >= .95*r['churnjudge']['evaluated'], lambda r: f"{r['hp_attribution']['samples_with_observer_coverage']}/{r['churnjudge']['evaluated']}")
    check('Delayed handshakes DC0 0-1 / DC1x 3-10% (hypothesis)', lambda r: r['hp_attribution']['delayed_handshakes'] <= 1 if is_control(r['run_id']) else .03 <= r['hp_attribution']['delayed_handshakes']/max(1, r['hp_attribution']['handshakes_matched']) <= .10, lambda r: f"{r['hp_attribution']['delayed_handshakes']}/{r['hp_attribution']['handshakes_matched']}")
    check('Tick p99 below actual critical budget', lambda r: r['tick_p99_ms'] < 1000/load(r['run_id']+'/result.json')['config']['sim_critical_hz'], lambda r: r['tick_p99_ms'])
    check('Gap max below independent 250 ms reference', lambda r: r['snapshot_interval_ms']['max_ms'] < 250, lambda r: r['snapshot_interval_ms']['max_ms'])
    check('Container and cotenant identities unchanged', lambda r: r['container_identity_unchanged'] and r['cotenants_unchanged'], lambda r: f"{r['container_identity_unchanged']} / {r['cotenants_unchanged']}")
    check('0 removal-save failures', lambda r: r['log_counts']['removal_save_failed'] == 0, lambda r: r['log_counts']['removal_save_failed'])
    check('Harness settled to baseline within 40 seconds', lambda r: r['churn'].get('settled_to_baseline', False) and r['churn'].get('settle_sec', 999) <= 40, lambda r: f"{r['churn'].get('settled_to_baseline')}; {r['churn'].get('settle_sec')} s")
    if control is None:
        p += ['', '**No valid DC0 control in this session.** Per stop rule 4 the DC1 cells are reportable only against the absolute bounds of section 3.3; control-relative rows above are NOT_EVALUABLE.']

    # ---- Section 6: combined count (record section 3.5) and per-cell attribution ----
    p += ['', '## 6. HP attribution, delayed-handshake subset and combined count', '']
    new = [(r['run_id'], cell_of(r['run_id']), counts(r)) for r in included]
    new_dc1 = [x for x in new if x[1] != 'dc0']
    new_dc0 = [x for x in new if x[1] == 'dc0']
    hist_dc1_after = [h for h in HISTORICAL if h[0] == 'DC1' and h[1] != '2026-12-14']
    hist_dc1_before = [h for h in HISTORICAL if h[0] == 'DC1' and h[1] == '2026-12-14']
    p += ['Combined count (rule of record section 3.5): only valid, included cells and their evaluated samples; DC1 and DC0 pooled separately. N = evaluated samples, D = hp differences, E = explained by post-resume events (outcome a), U = unexplained with observer coverage (outcome b candidates), C = unevaluable-coverage differences.', '',
          '| Pool | Run | Date | N | D | E | U | C | Note |', '|---|---|---|---|---|---|---|---|---|']
    for pool, date, run_id, n, d, e, u, c in HISTORICAL:
        p.append(f"| {pool} | `{run_id}` | {date} | {n} | {d} | {e} | {u} | {c} | {HISTORICAL_NOTE.get(run_id, 'constant from its record')} |")
    for run_id, cell, c in new:
        p.append(f"| {'DC0' if cell == 'dc0' else 'DC1'} | `{run_id}` | 2026-12-22 | {c['N']} | {c['D']} | {c['E']} | {c['U']} | {c['C']} | new cell, hold damage {c['H']} |")
    for run_id, reasons in ((r['run_id'], invalid[r['run_id']]) for r in rows if invalid[r['run_id']]):
        p.append(f"| excluded | `{run_id}` | 2026-12-22 | - | - | - | - | - | not counted: {'; '.join(reasons)} |")

    def total(parts):
        return {k: sum(x[k] for x in parts) for k in ('N', 'D', 'E', 'U', 'C')}

    def hist(h):
        return {'N': h[3], 'D': h[4], 'E': h[5], 'U': h[6], 'C': h[7]}

    dc1_before = total([hist(h) for h in hist_dc1_before])
    dc1_after = total([hist(h) for h in hist_dc1_after]+[x[2] for x in new_dc1])
    dc1_all = total([dc1_before, dc1_after])
    dc0_all = total([hist(h) for h in HISTORICAL if h[0] == 'DC0']+[x[2] for x in new_dc0])
    p += ['', '| Pool | N | D | E | U | C |', '|---|---|---|---|---|---|']
    for name, t in (('DC1 on 2026-12-14', dc1_before), ('DC1 after 2026-12-14 (2026-12-21 plus new cells)', dc1_after), ('DC1 all', dc1_all), ('DC0 all (control, never pooled with DC1)', dc0_all)):
        p.append(f"| {name} | {t['N']} | {t['D']} | {t['E']} | {t['U']} | {t['C']} |")
    after_runs = [(h[2], hist(h)) for h in hist_dc1_after]+[(x[0], x[2]) for x in new_dc1]
    m_runs = len(after_runs)
    k_runs = sum(1 for _, c in after_runs if c['D'] == 0)
    n_new = dc1_after['N']
    p += ['', f"Not-reproduced count: **K = {k_runs} of M = {m_runs}** valid DC1 runs after 2026-12-14 have D = 0 ({n_new} evaluated samples).", '']
    bound_ok = dc1_after['U'] + dc1_after['C'] == 0 and n_new > 0
    if bound_ok:
        bound = 3/n_new
        p += [f"Rule of three, 95 % upper bound on the per-sample rate of unexplained or coverage-unknown differences in the DC1 runs after 2026-12-14 (U + C = 0 observed): 3 / {n_new} = **{pct(bound)}**, next to the 2026-12-14 point rate 1/199 = {pct(1/199)} ({'below' if bound < 1/199 else 'not below'} it). "
              f"Explained differences, if any, are a separate count (E = {dc1_after['E']}). The bound is for this cell shape; it does not attribute the 2026-12-14 miss, and an explained difference in a new cell supports mechanism (a) without retroactively explaining `00020`."]
        if dc1_after['D'] == 0:
            p += [f"If the true rate were 1/199, the chance of 0 differences in {n_new} samples would be (198/199)^{n_new} = {(198/199)**n_new*100:.2f} %."]
        p.append('')
    else:
        p += ['No rule-of-three bound is stated: U + C is not 0 over the DC1 runs after 2026-12-14, or there are no such samples.', '']
    stop_text = session.get('series_stopped')
    if stop_text or any(counts(r)['H'] for r in included) or dc1_after['U']:
        reading = '**Outcome (b) candidate or hold defect: the series stopped or must stop.** The evidence for the issue draft is under `docs/plans/g5-hp-miss/`; no "not reproduced" statement is made. ' + (stop_text or '')
    elif dc1_after['C']:
        reading = '**Unevaluable-coverage differences present (C > 0).** Neither (a) nor (b) is shown for them; no combined not-reproduced statement and no bound are made.'
    elif dc1_after['E'] > 0 and len(new_dc1) >= 1:
        reading = f"**(a) supported by the new cells:** {dc1_after['E']} hp difference(s) in the new DC1 cells each match an observed post-resume DAMAGE/HEAL event, with 0 damage during hold. The 2026-12-14 miss `00020` stays unattributed: it has no per-entity event trace."
    elif len(new_dc1) >= 3:
        reading = f"**Not reproduced in {k_runs} of {m_runs} DC1 runs after 2026-12-14 ({n_new} samples).** The 2026-12-14 miss stays unattributed: this reading neither explains nor refutes it."
    else:
        reading = f"**Fewer than 3 valid new DC1 cells ({len(new_dc1)}): no combined reading is stated.** Counts above are reported as they are. The 2026-12-14 miss stays unattributed."
    p += [reading, '']
    for r in rows:
        hp = r['hp_attribution']
        p += ['### '+r['run_id'], '', f"Delayed handshakes: {hp['delayed_handshakes']} of {hp['handshakes_matched']} matched rejoin handshakes; {hp['delayed_hp_differences']} delayed samples have an HP difference. The full subset, line numbers, HP and class are in `<run>/hp-attribution.json`.", '']
        if hp['delayed_samples']:
            p += ['| User suffix / drop UTC | Join-to-sealed, ms | Hold-start / first HP | Class |', '|---|---|---|---|']
            for sample in hp['delayed_samples']:
                p.append(f"| `{sample['user_id'].rsplit('-', 1)[-1]}` / `{sample['drop_utc']}` | {sample['join_to_sealed_ms']:.0f} | {sample['reference_hp']} / {sample['after_hp']} | `{sample['class']}` |")
            below = sum(x['reference_hp'] is not None and x['reference_hp'] < 100 for x in hp['delayed_samples'])
            changed = sum(x['reference_hp'] is not None and x['reference_hp'] != x['after_hp'] for x in hp['delayed_samples'])
            p += ['', f"{below} of these delayed samples had HP below 100 at hold start; {changed} changed HP on rejoin.", '']
        if hp['delayed_handshakes'] < 3 and not is_control(r['run_id']):
            p += ['This DC1 cell has fewer than 3 delayed samples; the suspected long exposure window was weakly exercised, so any attribution rests on the observed non-delayed samples as well.', '']
        for difference in hp['differences']:
            p += [f"- `{difference['user_id']}`, drop `{difference['drop_utc']}`: hold HP {difference['reference']['hp']} at tick {difference['reference']['tick']}, first observed HP {difference['after']['hp']} at tick {difference['after']['tick']}; class `{difference['class']}`, observer covered `{difference.get('observer_covered', False)}`, estimated reattach tick `{difference.get('estimated_reattach_tick', 'missing')}`, expected HP `{difference.get('expected_observed_hp', 'missing')}`. Observed damage/healing {difference.get('observed_damage', 0)}/{difference.get('observed_healing', 0)}; hold damage {difference.get('damage_during_hold', 0)}; matching events {len(difference.get('matching_events', []))}; exact event ticks, amounts, sources and handshake lines in the attribution JSON."]
        if hp['damage_during_hold'] or r['churnjudge'].get('damaged_not_restored', 0) or r['churnjudge'].get('clean_fail', 0):
            p += ['', '**Possible restore/hold defect:** inspect the preserved judge samples and event boundaries; report to the run lead, without changing server code.']
        p.append('')
    p += ['Per-event observer multiplicity is **NOT_AVAILABLE**: the recorder retains only one observer id per deduplicated event. `events_observed - len(events)` reports duplicate observations in aggregate, not how many distinct events had multiple observers. No missing counter or absent metric is called zero.', '',
          '## 7. Deviations, cleanup, limitations and cost', '',
          f"- Cells run: {', '.join(r['run_id'] for r in rows_all) or 'none'}. Excluded: {', '.join(excluded_files) or 'none'}. Series stop: {stop_text or 'none'}.",
          '- Hold renewals: '+str(session.get('hold_renewals', 0))+' (limit 1). The generator was started for the session and stopped afterwards, never terminated; its final state is in `generator-stop.json` and `cleanup-state.json`.',
          '- All cells are single runs. Unity rendering/reconnect, WAN, bidirectional impairment, dungeon holds, map transfers and capacity remain outside this measurement. Server host CPU is shared with cotenants and is not attributable to map_01 alone.',
          '- AWS billed cost and assistant token/cost totals are NOT_AVAILABLE; no dollar estimate is presented as measured.', '',
          DEVIATIONS_MARKER, '']
    old = RECORD.read_text(encoding='utf-8')
    prefix = old.split('\n## 4.')[0]
    kept = old.split(DEVIATIONS_MARKER, 1)[1].lstrip('\n') if DEVIATIONS_MARKER in old else ''
    RECORD.write_text(prefix+'\n'+'\n'.join(p)+('\n'+kept if kept else ''), encoding='utf-8', newline='\n')
    print('Record rendered from', len(rows), 'cells,', len(included), 'included; K/M =', f'{k_runs}/{m_runs}', '; raw evidence unchanged')


if __name__ == '__main__':
    main()
