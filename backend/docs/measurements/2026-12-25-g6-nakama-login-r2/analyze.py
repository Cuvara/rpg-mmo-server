#!/usr/bin/env python3
"""g6-nakama-login (2026-12-25, round 2) analysis. Record: backend/docs/measurements/2026-12-25-g6-nakama-login-r2.md
sections 2.4, 3.2, 3.5 and 3.6. Every figure is computed from the raw files in the results directory.

Usage: analyze.py <results dir>        per-cell table, pairs (Nakama share), writes summary.json
       analyze.py --self-test          offline checks of the parsers and the arithmetic
"""
import json
import re
import statistics as st
import sys
from pathlib import Path

PHASES = ('gateway_dial', 'auth', 'enter_world', 'join', 'in_world')
RID = re.compile(r'^g6n2-(idle|pre-ramp|nak-ramp|nak-churn)-p(\d+)-r(\d+)-(\d{8}T\d{6}Z)$')
BUCKET = re.compile(r'^(gateway_(?:auth|session_setup)_duration_seconds)_bucket\{(.*)\}\s+([0-9.eE+-]+)$')


def parse_buckets(text):
    """{(metric, result): {le: count}} from a Prometheus text scrape."""
    out = {}
    for line in text.splitlines():
        m = BUCKET.match(line.strip())
        if not m:
            continue
        labels = dict(re.findall(r'(\w+)="([^"]*)"', m[2]))
        le = float('inf') if labels.get('le') == '+Inf' else float(labels['le'])
        out.setdefault((m[1], labels.get('result', '')), {})[le] = float(m[3])
    return out


def counter(text, name, **labels):
    total = 0.0
    for line in text.splitlines():
        if not line.startswith(name) or line.startswith('#'):
            continue
        head, _, val = line.rpartition(' ')
        lab = dict(re.findall(r'(\w+)="([^"]*)"', head))
        if head.split('{')[0] != name or any(lab.get(k) != v for k, v in labels.items()):
            continue
        total += float(val)
    return total


def quantile(q, buckets):
    """histogram_quantile semantics over cumulative {le: count}; ms."""
    les = sorted(buckets)
    total = buckets[les[-1]] if les else 0
    if total <= 0:
        return None
    rank = q * total
    prev_le, prev_c = 0.0, 0.0
    for le in les:
        c = buckets[le]
        if c >= rank:
            if le == float('inf'):
                return prev_le * 1000
            return (prev_le + (le - prev_le) * (rank - prev_c) / max(c - prev_c, 1e-12)) * 1000
        prev_le, prev_c = le, c
    return None


def delta(before, after):
    out = {}
    for key, b in after.items():
        a0 = before.get(key, {})
        out[key] = {le: c - a0.get(le, 0.0) for le, c in b.items()}
    return out


def read(p):
    try:
        return p.read_text(encoding='utf-8')
    except OSError:
        pass
    try:
        import gzip
        return gzip.decompress(Path(str(p) + '.gz').read_bytes()).decode('utf-8')
    except OSError:
        return ''


def vmstat_busy(text):
    vals, steal = [], []
    for line in text.splitlines():
        f = line.split()
        if len(f) >= 17 and f[0].isdigit():
            vals.append(int(f[12]) + int(f[13]))
            steal.append(int(f[16]))
    return (st.median(vals) if vals else None, max(vals) if vals else None, st.median(steal) if steal else None)


def residual(arm):
    """mean(login_total) - sum of mean phases (record 3.2 b); None unless every phase has the same count."""
    lt = arm.get('login_total') or {}
    n = lt.get('count') or 0
    if n == 0 or any((arm.get(p) or {}).get('count') != n for p in PHASES) or arm.get('failures_by_phase'):
        return None
    return lt['mean_ms'] - sum(arm[p]['mean_ms'] for p in PHASES)


def load_run(root, rid):
    m = RID.match(rid)
    if not m:
        raise ValueError(f'bad run id {rid}')
    s, g = Path(root) / 'server' / rid, Path(root) / 'generator' / rid
    r = {'run': rid, 'arm': m[1], 'players': int(m[2]), 'round': int(m[3]), 'reasons': []}
    before, after = read(s / 'gateway-metrics-before.txt'), read(s / 'gateway-metrics-after.txt')
    d = delta(parse_buckets(before), parse_buckets(after))
    auth = d.get(('gateway_auth_duration_seconds', 'ok'), {})
    tot = auth.get(float('inf'), 0)
    r['auth_ok'] = tot
    r['auth_le100'] = auth.get(0.1, 0)
    r['auth_le5'] = auth.get(0.005, 0)
    r['auth_q'] = [quantile(q, auth) for q in (0.5, 0.95, 0.99)] if tot else None
    r['auth_non_ok'] = sum(b.get(float('inf'), 0) for (mname, res), b in d.items()
                           if mname == 'gateway_auth_duration_seconds' and res != 'ok')
    setup = d.get(('gateway_session_setup_duration_seconds', 'ok'), {})
    r['setup_q'] = [quantile(q, setup) for q in (0.5, 0.95, 0.99)] if setup.get(float('inf')) else None
    r['rate_limited_conn'] = counter(after, 'gateway_rate_limited_total', reason='connection') - counter(before, 'gateway_rate_limited_total', reason='connection')
    nb, na = read(s / 'nakama-metrics-before.txt'), read(s / 'nakama-metrics-after.txt')
    r['nakama_metrics'] = 'unavailable' not in na[:20]
    # Nakama summaries: count and sum are cumulative, so the cell's mean is a delta; the exported
    # `_latency_ms` values are read as seconds (see the record, section 5), reported in ms here.
    for key, name, lab in (('nk_device', 'nakama_AuthenticateDevice_latency_ms', {}),
                           ('nk_token_rpc', 'nakama_Rpc_latency_ms', {'rpc_id': 'gateway_token'})):
        dc = counter(na, name + '_count', **lab) - counter(nb, name + '_count', **lab)
        ds = counter(na, name + '_sum', **lab) - counter(nb, name + '_sum', **lab)
        q = {}
        for line in na.splitlines():
            if line.startswith(name + '{') and all(f'{k}="{v}"' in line for k, v in lab.items()):
                mq = re.search(r'quantile="([0-9.]+)"', line)
                if mq:
                    q[mq[1]] = round(float(line.rpartition(' ')[2]) * 1000, 2)
        r[key] = {'count': dc, 'mean_ms': round(ds / dc * 1000, 2) if dc else None, 'window_quantiles_ms_after': q}
    r['nk_errors'] = counter(na, 'nakama_Rpc_errors', rpc_id='gateway_token') - counter(nb, 'nakama_Rpc_errors', rpc_id='gateway_token')
    r['nakama_rate_limited_lines'] = read(s / 'nakama-rate-limited-lines.txt').strip()
    r['accounts'] = (read(s / 'accounts-before.txt').strip(), read(s / 'accounts-after.txt').strip())
    r['host_busy_med'], r['host_busy_max'], r['host_steal_med'] = vmstat_busy(read(s / 'server-vmstat.log'))
    r['gen_busy_med'] = vmstat_busy(read(g / 'loadgen-vmstat.log'))[0]
    r['prerun'] = read(s / 'prerun-gate.txt').strip()
    r['containers_diff'] = read(s / 'containers-diff.txt').strip()
    # Runner state per cell (driver.py cell_hold_set / cell_hold_clear): marker set or not, Worker count, restored.
    try:
        rj = json.loads(read(Path(root) / 'runner' / (rid + '.json')) or '{}').get('runner') or {}
    except json.JSONDecodeError:
        rj = {}
    r['runner'] = {'hold_set': rj.get('hold_set'), 'note': rj.get('note'), 'restored_ok': rj.get('restored_ok'),
                   'workers_before': (re.search(r'runner_worker_processes=(\d+)', rj.get('before') or '') or [None, None])[1],
                   'workers_while_held': rj.get('workers_while_held')}
    ready = read(s / 'ready.txt')
    if r['arm'] != 'idle':
        res = {}
        try:
            res = json.loads(read(g / 'result.json') or '{}')
        except json.JSONDecodeError:
            r['reasons'].append('result.json unreadable')
        c = res.get('client', {})
        r['joined'] = (c.get('players_joined'), c.get('players_requested'))
        r['failures'] = c.get('failures_by_phase') or {}
        lc = c.get('session_lifecycle', {})
        r['initial'], r['rejoin'] = lc.get('initial', {}), lc.get('rejoin', {})
        r['residual'] = residual(r['initial'])
        ch = res.get('churn') or {}
        r['churn'] = {k: ch.get(k) for k in ('drops', 'rejoins_attempted', 'rejoins_succeeded', 'aborted')} if ch else None
        r['lt_invalid'] = (res.get('verdict') or {}).get('invalid')
        if not res:
            r['reasons'].append('no result.json')
        if r['lt_invalid']:
            r['reasons'].append('loadtest verdict invalid')
        if r['gen_busy_med'] is not None and r['gen_busy_med'] >= 70:
            r['reasons'].append('generator >= 70% CPU')
        if read(g / 'generator-journal.txt').count('\n') > 1 and 'No entries' not in read(g / 'generator-journal.txt'):
            r['reasons'].append('generator journal has entries (check)')
    if 'players_online/connections: 0\t0' not in ready:
        r['reasons'].append('server not at 0 players/connections at start')
    if r['containers_diff'] != 'same':
        r['reasons'].append('tenant container changed')
    if r['rate_limited_conn']:
        r['reasons'].append('limiter moved')
    if r['host_busy_med'] is not None and r['host_busy_med'] >= 90:
        r['reasons'].append('host saturated (us+sy median >= 90)')
    if r['host_steal_med'] is not None and r['host_steal_med'] >= 10:
        r['reasons'].append('steal median >= 10')
    if read(s / 'INVALID.txt'):
        r['reasons'].append('INVALID.txt: ' + read(s / 'INVALID.txt').strip())
    r['valid'] = not [x for x in r['reasons'] if not x.endswith('(check)')]
    return r


def fmt(v, nd=1):
    return '-' if v is None else (f'{v:.{nd}f}' if isinstance(v, (int, float)) else str(v))


def q3(dist):
    return '/'.join(fmt((dist or {}).get(k)) for k in ('p50_ms', 'p95_ms', 'p99_ms'))


def print_run(r):
    auth = '/'.join(fmt(x, 2) for x in r['auth_q']) if r.get('auth_q') else '-'
    print(f"{r['run']} valid={r['valid']} {';'.join(r['reasons'])} | auth ok={fmt(r['auth_ok'], 0)} le100={fmt(r['auth_le100'], 0)} "
          f"p50/95/99={auth} non_ok={fmt(r['auth_non_ok'], 0)} | host us+sy med={fmt(r['host_busy_med'])} | "
          f"joined={r.get('joined')} login_total={q3((r.get('initial') or {}).get('login_total'))} residual(diagnostic)={fmt(r.get('residual'), 2)} "
          f"runner={r.get('runner')} nk_dev={(r.get('nk_device') or {}).get('count')}/{(r.get('nk_device') or {}).get('mean_ms')} nk_rpc={(r.get('nk_token_rpc') or {}).get('count')}/{(r.get('nk_token_rpc') or {}).get('mean_ms')}",
          flush=True)


def pairs(runs):
    out = []
    by = {(r['arm'], r['players'], r['round']): r for r in runs if r['valid'] or (r['arm'], r['players'], r['round']) not in
          {(x['arm'], x['players'], x['round']) for x in runs if x['valid']}}
    for (arm, n, k), nak in sorted(by.items()):
        if arm != 'nak-ramp':
            continue
        pre = by.get(('pre-ramp', n, k))
        row = {'players': n, 'round': k, 'nak': nak['run'], 'pre': pre['run'] if pre else None}
        if pre and nak['valid'] and pre['valid']:
            a, b = nak['initial'].get('login_total', {}), pre['initial'].get('login_total', {})
            row['diff_ms'] = {q: round(a[q] - b[q], 2) for q in ('p50_ms', 'p95_ms', 'p99_ms') if q in a and q in b}
            # Record 3.2 (b), revised after the first record: exact mean difference of login_total over initial attempts
            # (valid only when no initial attempt failed), the Nakama server-side mean (device auth + gateway_token,
            # Nakama's own summaries) and the remainder outside Nakama's handler time. The phase-sum residual is a
            # diagnostic only: join and in_world overlap, so it is not a gap (first record, section 7 row 1).
            if not nak.get('failures') and not pre.get('failures') and a.get('mean_ms') is not None and b.get('mean_ms') is not None:
                row['mean_diff_ms'] = round(a['mean_ms'] - b['mean_ms'], 2)
                nd, nt = (nak.get('nk_device') or {}).get('mean_ms'), (nak.get('nk_token_rpc') or {}).get('mean_ms')
                if nd is not None and nt is not None:
                    row['nakama_server_ms'] = round(nd + nt, 2)
                    row['remainder_ms'] = round(row['mean_diff_ms'] - row['nakama_server_ms'], 2)
            if nak.get('auth_q') and pre.get('auth_q') and pre['auth_q'][2]:
                row['auth_p99_ratio'] = round(nak['auth_q'][2] / pre['auth_q'][2], 2)
            if nak['host_busy_med'] is not None and pre['host_busy_med'] is not None:
                row['host_unpaired'] = abs(nak['host_busy_med'] - pre['host_busy_med']) > 25
        else:
            row['excluded'] = 'pair missing or invalid'
        out.append(row)
    return out


def main(argv):
    if argv and argv[0] == '--self-test':
        return self_test()
    root = Path(argv[0])
    rids = sorted({p.name for part in ('server', 'generator') for p in (root / part).glob('g6n2-*') if p.is_dir()},
                  key=lambda x: RID.match(x)[4] if RID.match(x) else x)
    runs = []
    for rid in rids:
        if RID.match(rid):
            r = load_run(root, rid)
            runs.append(r)
            print_run(r)
    P = pairs(runs)
    for row in P:
        print('pair', json.dumps(row), flush=True)
    gate = [r for r in runs if r['arm'].startswith('nak') and r['valid']]
    verdict = {'nak_cells_valid': len(gate),
               'gate_pass': all(r['auth_ok'] and r['auth_le100'] / r['auth_ok'] >= 0.99 and not r['auth_non_ok'] for r in gate) if gate else None}
    print('gateway auth gate on nak cells:', json.dumps(verdict), flush=True)
    (root / 'summary.json').write_text(json.dumps({'runs': runs, 'pairs': P, 'gate': verdict}, indent=2, default=str) + '\n',
                                       encoding='utf-8', newline='\n')
    return 0


def self_test():
    text = '\n'.join([
        'gateway_auth_duration_seconds_bucket{result="ok",le="0.001"} 6',
        'gateway_auth_duration_seconds_bucket{result="ok",le="0.005"} 9',
        'gateway_auth_duration_seconds_bucket{result="ok",le="0.1"} 10',
        'gateway_auth_duration_seconds_bucket{result="ok",le="+Inf"} 10',
        'gateway_rate_limited_total{reason="connection"} 3'])
    b = parse_buckets(text)[('gateway_auth_duration_seconds', 'ok')]
    assert b[float('inf')] == 10 and abs(quantile(0.5, b) - 0.8333) < 1e-3, quantile(0.5, b)
    assert counter(text, 'gateway_rate_limited_total', reason='connection') == 3
    d = delta({('m', 'ok'): {1.0: 2}}, {('m', 'ok'): {1.0: 5}})
    assert d[('m', 'ok')][1.0] == 3
    arm = {p: {'count': 2, 'mean_ms': 1.0} for p in PHASES}
    arm['login_total'] = {'count': 2, 'mean_ms': 25.0}
    assert residual(arm) == 20.0
    arm['failures_by_phase'] = {'auth': 1}
    assert residual(arm) is None
    assert vmstat_busy(' 1 0 0 1 1 1 0 0 0 0 1 1 30 10 60 0 2\n')[0] == 40
    assert RID.match('g6n2-nak-ramp-p25-r1-20261225T095000Z')
    print('self-test OK')
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
