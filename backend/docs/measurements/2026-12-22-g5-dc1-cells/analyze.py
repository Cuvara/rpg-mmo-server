"""Summarize preserved evidence without changing any raw result or harness verdict.

Adapted from the 2026-12-21 analyzer. The helper lives beside the record; the evidence
(`result.json`, server logs, samples) lives under the results root.
"""
import datetime as dt
import gzip
import json
import math
from pathlib import Path
import re
import statistics

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]/'backend/loadtest/results/2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells'
PREFIX = 'g5-dc1-cells-'

def read(path):
    if path.exists():
        return path.read_text(encoding='utf-8')
    return gzip.open(str(path)+'.gz', 'rt', encoding='utf-8').read()

def stamp(s):
    return dt.datetime.fromisoformat(s.replace('Z','+00:00')).timestamp()

def percentiles(values):
    values = sorted(values)
    if not values:
        return {'n':0}
    return {'n':len(values), 'p50':statistics.median(values),
            'p99':values[math.ceil(len(values)*.99)-1], 'max':max(values)}

def metrics(text):
    out = {}
    for line in text.splitlines():
        if not line or line.startswith('#') or line=='Terminated':
            continue
        parts=line.rsplit(maxsplit=1)
        if len(parts)!=2:
            raise ValueError('bad metric line: '+repr(line))
        key,val=parts
        out[key] = float(val)
    return out

def metric_sum(sample, prefix):
    keys = [k for k in sample if k == prefix or k.startswith(prefix+'{')]
    return sum(sample[k] for k in keys) if keys else None

def counter_delta(before, after, prefix):
    b,a = metric_sum(before,prefix),metric_sum(after,prefix)
    return a-b if a is not None and b is not None else None

def vmstat(path, lo, hi):
    busy=[]; soft=[]; steal=[]
    for line in read(path).splitlines():
        cols=line.split()
        if len(cols) < 19 or not cols[0].isdigit() or not re.match(r'\d{4}-\d\d-\d\d', cols[-2]):
            continue
        ts=stamp(cols[-2]+'T'+cols[-1]+'Z')
        if lo<=ts<=hi:
            # procps vmstat: r b swpd free buff cache si so bi bo in cs us sy id wa st [gu] timestamp
            busy.append(100-float(cols[14])); steal.append(float(cols[16]))
    return {'busy_host_pct':percentiles(busy),'steal_pct':percentiles(steal)}

def softirq(path, lo, hi):
    if not path.exists(): return {'n':0}
    samples=[]; ts=None
    for line in read(path).splitlines():
        if re.match(r'\d{4}-',line): ts=stamp(line)
        elif line.startswith('cpu ') and ts is not None:
            vals=list(map(int,line.split()[1:]))
            # guest and guest_nice are already included in user/nice.
            samples.append((ts, sum(vals[:8]), vals[6]))
    out=[]
    for (ta,total_a,si_a),(tb,total_b,si_b) in zip(samples,samples[1:]):
        if lo<=ta<tb<=hi and total_b>total_a:
            out.append((si_b-si_a)/(total_b-total_a)*100)
    return percentiles(out)

def summarize(run):
    gen=ROOT/run; srv=ROOT/run/'server'
    result=json.loads(read(gen/'result.json'))
    c,s=result['client'],result['server']
    # Deliberately interior attribution window, distinct from the exact harness window.
    # Ramp=12 s, warmup=30 s, plus initial status/tunnel scrapes; 60 s excludes them.
    lo=stamp(result['started'])+60
    hi=stamp(result['started'])+result['config']['duration_sec']+30
    statuses=[]
    for line in read(srv/'status-1hz.ndjson').splitlines():
        try: row=json.loads(line)
        except ValueError: continue
        if 'sample_utc' in row and lo<=stamp(row['sample_utc'])<=hi:
            statuses.append(row)
    samples=[]
    for block in re.split(r'(?m)^# (?=\d{4}-)',read(srv/'metrics-2s.txt')):
        lines=block.splitlines()
        if not lines or not re.match(r'\d{4}-',lines[0]): continue
        t=stamp(lines[0]); m=metrics('\n'.join(lines[1:]))
        if lo<=t<=hi and m: samples.append((t,m))
    if len(samples)<2 or not statuses:
        raise RuntimeError(run+': missing active samples')
    first,last=samples[0],samples[-1]
    before=metrics(read(srv/'metrics-before.txt')); after=metrics(read(srv/'metrics-after.txt'))
    counters=['gameserver_kcp_segments_retransmitted_total','gameserver_kcp_segments_sent_total',
              'gameserver_kcp_retransmits_total','gameserver_tick_overruns_total',
              'gameserver_snapshots_entities_shed_total','gameserver_snapshots_coalesced_total',
              'gameserver_snapshots_frames_written_total','gameserver_snapshots_sent_total']
    active={k:counter_delta(first[1],last[1],k) for k in counters}
    whole={k:counter_delta(before,after,k) for k in counters}
    cpu=[]; ts=None
    for line in read(srv/'docker-stats.log').splitlines():
        if line.startswith('# '): ts=stamp(line[2:])
        elif ts is not None and lo<=ts<=hi and line.startswith('rpg-gameserver '):
            cpu.append(float(line.split()[1].rstrip('%')))
    cgroup=[]
    for line in read(srv/'cpu-stat.log').splitlines():
        cols=line.split()
        if len(cols)>2:
            try: cgroup.append((stamp(cols[0]),float(cols[cols.index('usage_usec')+1])))
            except (ValueError,IndexError): pass
    cgroup_pct=[]
    for (ta,a),(tb,b) in zip(cgroup,cgroup[1:]):
        if lo<=ta<tb<=hi: cgroup_pct.append((b-a)/1e6/(tb-ta)*100)
    log=read(srv/'gameserver.log')
    closes={}
    for match in re.finditer(r'closed: ([^"\\\n]+)',log):
        closes[match[1]]=closes.get(match[1],0)+1
    keys=['snapshot_send_queue_depth_max','snapshot_send_dropped_oldest','kcp_wait_snd_max',
          'kcp_rto_max_ms','kcp_snd_queue_max','kcp_unacked_max','snapshot_entities_shed',
          'snapshot_frames_evicted','snapshot_staged_replaced','snapshot_max_shed_age',
          'kcp_rmt_wnd_min','kcp_sample_age_ms','players_online','connections','current_tick']
    status_ranges={k:{'min':min(r[k] for r in statuses if isinstance(r.get(k),(int,float))),
                       'max':max(r[k] for r in statuses if isinstance(r.get(k),(int,float)))}
                   for k in keys if any(isinstance(r.get(k),(int,float)) for r in statuses)}
    counts={key:len(re.findall(pattern,log)) for key,pattern in {
        'hold':r'hold_state kind=hold', 'release':r'hold_state kind=release',
        'supersede':r'teardown skipped hold: superseded',
        'removal_save_failed':r'Failed to save player', 'hold_cancelled':r'reconnected, hold cancelled',
        'slow_consumer':r'closed: slow.consumer', 'dead_link':r'closed: dead link'}.items()}
    out={'run_id':run,'harness_verdict':result['verdict'],'joined':c['players_joined'],
         'failed':c['players_failed'],'failures_by_phase':c.get('failures_by_phase',{}),
         'snapshot_interval_ms':c['snapshot_interval'],'ack_latency_ms':c['ack_latency'],
         'join_latency_ms':c['join_latency'],'received':c['snapshots_total'],
         'server_enqueued':s['snapshots_sent_window'],
         'received_ratio_raw':c.get('snapshots_received_ratio_raw'),
         'received_ratio_live':c.get('snapshots_received_ratio'),
         'session_snapshots':c.get('session_snapshots'), 'client_kcp':c['kcp'],
         'tick_p99_ms':s['tick_p99_sec']*1000,'tick_count':s['tick_count'],
         'tick_over_budget_ratio':s['tick_over_budget_ratio'],
         'tick_over_budget_edge_ms':s['tick_over_budget_edge_sec']*1000,
         'cpu_cores_harness':s['cpu_cores'],
         'attribution_window':{'start_utc':dt.datetime.fromtimestamp(lo,dt.timezone.utc).isoformat(),
             'end_utc':dt.datetime.fromtimestamp(hi,dt.timezone.utc).isoformat(),
             'metrics_start_utc':dt.datetime.fromtimestamp(first[0],dt.timezone.utc).isoformat(),
             'metrics_end_utc':dt.datetime.fromtimestamp(last[0],dt.timezone.utc).isoformat(),
             'metrics_samples':len(samples),'status_samples':len(statuses)},
         'server_active_counters':active,'server_whole_counters':whole,
         'docker_cpu_one_core_pct':percentiles(cpu),'cgroup_cpu_one_core_pct':percentiles(cgroup_pct),
         'generator_cpu':vmstat(gen/'loadgen-vmstat.log',lo,hi),
         'generator_softirq_host_pct':softirq(gen/'proc-stat.log',lo,hi),
         'server_host_cpu':vmstat(srv/'server-vmstat.log',lo,hi),
         'status_ranges':status_ranges,'log_counts':counts,'close_reasons':closes,
         'container_identity_unchanged':read(srv/'container-before.txt')==read(srv/'container-after.txt'),
         'cotenants_unchanged':read(srv/'cotenants-before.txt')==read(srv/'cotenants-after.txt'),
         'churn':{k:v for k,v in result.get('churn',{}).items() if k not in ('samples','events','observer_coverage')},
         'graceful_teardown':{k:c.get(k) for k in ('graceful_leaves','disconnect_send_failures',
                                                 'disconnect_ack_timeouts','disconnect_ack_unknown')}}
    final=json.loads(read(srv/'status-after.json'))
    out['final']={'players':final['players_online'],'connections':final['connections'],
        'held_residual':final['entities']-final['enemies_alive']-final['players_online'],
        'kcp_sessions':metric_sum(after,'gameserver_kcp_sessions'),
        'kcp_sessions_created':metric_sum(after,'gameserver_kcp_sessions_created_total'),
        'player_saves_ok':final['player_saves_ok'],
        'player_saves_error':final['player_saves_error'],
        'player_saves_failed':final['player_saves_failed']}
    out['final']['closed_by_reason']={k: v for k,v in after.items() if k.startswith('gameserver_kcp_sessions_closed_total')}
    judge=gen/'churnjudge.json'
    if judge.exists():
        judgement=json.loads(read(judge))
        out['churnjudge']={k:v for k,v in judgement.items() if k!='judged'}
        out['hp_attribution']=hp_attribution(result, judgement, log)
    return out


def hp_attribution(result, judgement, log):
    churn=result['churn']
    messages=[]
    for number,line in enumerate(log.splitlines(),1):
        try: row=json.loads(line)
        except ValueError: continue
        if 'ts' in row and 'msg' in row:
            messages.append((stamp(row['ts']),row['msg'],number))
    handshakes=[]
    differences=[]
    judged=judgement['judged']
    for sample, item in zip(churn.get('samples',[]),judged):
        if sample['user_id'] != item['user_id'] or sample['drop_utc'] != item['drop_utc']:
            raise RuntimeError('judge/sample order differs')
        user=sample['user_id']; drop=stamp(sample['drop_utc']); joined=stamp(sample['join_ok_utc'])
        starts=[(t,n) for t,m,n in messages if m.startswith('Player '+user+' joined (') and drop<=t<=joined+1]
        if starts:
            start_t,start_line=starts[-1]
            sealed=[(t,n) for t,m,n in messages if m.startswith('Sealed session established for '+user+' ') and start_t<=t<=joined+2]
            if sealed:
                sealed_t,sealed_line=sealed[0]
                handshakes.append({'user_id':user,'drop_utc':sample['drop_utc'],
                    'join_line':start_line,'sealed_line':sealed_line,
                    'join_to_sealed_ms':round((sealed_t-start_t)*1000,3),
                    'delayed_100ms':sealed_t-start_t>=.099999,
                    'reference_hp':(item.get('reference') or {}).get('hp'),
                    'after_hp':item['after']['hp'],'class':item['class']})
        ref=item.get('reference')
        if ref and item['after']['ok'] and ref['hp']!=item['after']['hp']:
            difference=dict(item)
            difference['matching_events']=[e for e in churn.get('events',[]) if
                e['target_id']==user and ref['tick']<e['tick']<=item['after']['tick']]
            difference['handshake']=handshakes[-1] if handshakes and handshakes[-1]['drop_utc']==sample['drop_utc'] else None
            differences.append(difference)
    events=churn.get('events',[])
    by_type={}
    for event in events:
        key=str(event['type'])
        by_type[key]=by_type.get(key,0)+1
    delayed=[x for x in handshakes if x['delayed_100ms']]
    out={'events_schema':churn.get('events_schema'), 'events_distinct':len(events),
        'events_by_type':by_type,'events_observed_before_dedup':churn.get('events_observed'),
        'duplicate_observations':churn.get('events_observed',0)-len(events),
        'events_seen_by_multiple_observers':'NOT_AVAILABLE: recorder retains one observer per deduplicated event',
        'events_dropped':churn.get('events_dropped',0),'coverage_dropped':churn.get('coverage_dropped',0),
        'samples_with_observer_coverage':sum(bool(x.get('observer_covered')) for x in judged),
        'hp_differences':len(differences),'differences':differences,
        'damage_during_hold':judgement.get('damage_during_hold',0),
        'boundary_events':judgement.get('boundary_events',0),
        'handshakes_matched':len(handshakes),'handshake_join_to_sealed_ms':percentiles([x['join_to_sealed_ms'] for x in handshakes]),
        'delayed_handshakes':len(delayed),'delayed_samples':delayed,
        'delayed_hp_differences':sum(x['reference_hp'] is not None and x['reference_hp']!=x['after_hp'] for x in delayed)}
    (ROOT/result['run_id']/'hp-attribution.json').write_text(json.dumps(out,indent=2)+'\n',encoding='utf-8')
    return out

def write_tables(data):
    lines=['# Derived tables','', 'Source: `summary.json`, generated by `analyze.py`.','',
        '| Cell / run | Joins; failed | Gap p50 / p99 / max (ms) | Max <250 ms | ACK p50 / p99 (ms) | Raw / live ratio | Harness |',
        '|---|---|---|---|---|---|---|']
    for r in data:
        gap=r['snapshot_interval_ms']; ack=r['ack_latency_ms']; v=r['harness_verdict']
        verdict='INVALID' if v['invalid'] else 'DEGRADED' if v['degraded'] else 'ok'
        lines.append(f"| `{r['run_id']}` | {r['joined']}/25; {r['failed']} | "
            f"{gap['p50_ms']:.2f} / {gap['p99_ms']:.2f} / {gap['max_ms']:.2f} | "
            f"{'yes' if gap['max_ms']<250 else 'NO'} | {ack['p50_ms']:.2f} / {ack['p99_ms']:.2f} | "
            f"{r['received_ratio_raw']:.4f} / {r['received_ratio_live']:.4f} | {verdict} |")
    lines += ['', '| Cell | Tick p99 (ms) / count / over-10ms ratio | Docker CPU p50 / p99 (%) | Cgroup CPU p50 / p99 (%) | Generator busy p50 / p99 (%) / n | Softirq p50 / p99 (%) / n | Server retransmits active / whole | Client retries / sent (%) |',
        '|---|---|---|---|---|---|---|---|']
    for r in data:
        cell=r['run_id'].split('-')[3].upper(); d=r['docker_cpu_one_core_pct']; cg=r['cgroup_cpu_one_core_pct']
        g=r['generator_cpu']['busy_host_pct']; si=r['generator_softirq_host_pct']; k=r['client_kcp']
        a=r['server_active_counters']['gameserver_kcp_segments_retransmitted_total']
        w=r['server_whole_counters']['gameserver_kcp_segments_retransmitted_total']
        lines.append(f"| {cell} | {r['tick_p99_ms']:.3f} / {r['tick_count']:.0f} / {r['tick_over_budget_ratio']:.6f} | "
            f"{d['p50']:.2f} / {d['p99']:.2f} | {cg['p50']:.2f} / {cg['p99']:.2f} | "
            f"{g['p50']:.1f} / {g['p99']:.1f} / {g['n']} | {si.get('p50',0):.3f} / {si.get('p99',0):.3f} / {si['n']} | "
            f"{a:.0f} / {w:.0f} | {k['retrans_segs']} / {k['out_segs']} ({k['retrans_ratio']*100:.3f}%) |")
    lines += ['', '| Cell | First join p99 / max (ms) | Final players / connections / held residual / KCP sessions | Session creates | Holds / releases / supersedes | Removal saves failed | Leaves / send failures / ACK timeouts / unknown |',
        '|---|---|---|---|---|---|---|']
    for r in data:
        cell=r['run_id'].split('-')[3].upper(); j=r['join_latency_ms']; f=r['final']; l=r['log_counts']; t=r['graceful_teardown']
        lines.append(f"| {cell} | {j['p99_ms']:.2f} / {j['max_ms']:.2f} | "
            f"{f['players']} / {f['connections']} / {f['held_residual']} / {f['kcp_sessions']:.0f} | {f['kcp_sessions_created']:.0f} | "
            f"{l['hold']} / {l['release']} / {l['supersede']} | {l['removal_save_failed']} | "
            f"{t['graceful_leaves']} / {t['disconnect_send_failures']} / {t['disconnect_ack_timeouts']} / {t['disconnect_ack_unknown']} |")
    (ROOT/'tables.md').write_text('\n'.join(lines)+'\n',encoding='utf-8')

if __name__=='__main__':
    runs=sorted(p.parent.name for p in ROOT.glob(PREFIX+'*/result.json')
                if not (p.parent/'INVALID.txt').exists())
    data=[summarize(run) for run in runs]
    (ROOT/'summary.json').write_text(json.dumps(data,indent=2)+'\n',encoding='utf-8')
    write_tables(data)
    for r in data:
        print(r['run_id'], 'joins',r['joined'],'failed',r['failed'],
              'gap',r['snapshot_interval_ms'],'ratio',r['received_ratio_live'],
              'tick',r['tick_p99_ms'],'gen',r['generator_cpu'])
