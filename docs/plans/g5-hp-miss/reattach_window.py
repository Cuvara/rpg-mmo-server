import json,sys,re
from datetime import datetime
for cell in sys.argv[1:]:
    d=json.load(open(f'generator/{cell}/churnjudge.json'))
    log=[json.loads(l) for l in open(f'server/{cell}/gameserver.log') if l.startswith('{')]
    # tick-rate anchors from hold lines
    def ts(s): return datetime.fromisoformat(s.replace('Z','+00:00')).timestamp()
    rows=[]
    for j in d['judged']:
        if j['class'] in ('unevaluable',): continue
        ref=j['reference']; aft=j['after']; hl=j['hold_line']
        uid=j['user_id']
        # find hold line ts and subsequent reconnect + sealed lines
        hold=log[hl-1] if hl-1 < len(log) else None
        t0=None;tr=None;tsl=None
        for i,e in enumerate(log):
            m=e['msg']
            if uid in m and 'hold_state' in m and f"tick={ref['tick']}" in m: t0=ts(e['ts']); idx=i
        if t0 is None: continue
        for e in log[idx+1:]:
            m=e['msg']
            if uid not in m: continue
            if tr is None and 'hold cancelled' in m: tr=ts(e['ts'])
            elif tr is not None and 'Sealed session' in m: tsl=ts(e['ts']); break
        reat=ref['tick']+(tr-t0)*60 if tr else None
        rows.append((uid[-5:],j['class'],ref['hp'],aft.get('hp'),aft.get('tick'),round(aft['tick']-reat,1) if tr else None, round((tsl-tr)*1000) if tsl and tr else None))
    import statistics
    gaps=[r[5] for r in rows if r[5] is not None]; hs=[r[6] for r in rows if r[6] is not None]
    print(cell,len(rows),'obs-after-reattach ticks min/med/max',min(gaps),statistics.median(gaps),max(gaps),'reattach->sealed ms med/max',statistics.median(hs),max(hs), 'n>=100ms',sum(h>=100 for h in hs))
    for r in rows:
        if r[2]!=r[3] or (r[6] or 0)>=100: print('  ',r)
