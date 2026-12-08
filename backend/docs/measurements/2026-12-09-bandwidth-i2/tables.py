import glob, re, sys, collections
rows = {}  # (arm_tag, movement, players) -> dict
for f in glob.glob('logs/bwi2-*-02.log'):
    for line in open(f, encoding='utf-8', errors='replace'):
        line = line.strip()
        if not line.startswith('BWRESULT|'): continue
        p = line.split('|')
        tag = re.match(r'bwi2-(.+)-(cluster|engaged-tight|engaged)-02', p[1]).group(1)
        rows[(tag, p[3], int(p[4]))] = dict(sealed=float(p[5]), payload=float(p[6]), snaps=float(p[7]), aoi=float(p[8]),
            shedps=float(p[9]), shedpct=float(p[10]), age=int(p[11]), kf=float(p[12]), p99=float(p[13]), mx=float(p[14]), srv=float(p[16]), att=int(p[17]))
levels = [25, 50, 100, 200]
arms = ['kf60','kf150','aoi40','aoi35','w20','w20bt','w15bt','cap3300']
D1 = {25:29.7, 50:36.8, 100:57.6, 200:93.5}
def ctrl(mov, n):
    a = rows[('ctrl-a', mov, n)]['sealed']; b = rows[('ctrl-b', mov, n)]['sealed'] if ('ctrl-b', mov, n) in rows else a
    return (a+b)/2, abs(a-b)/((a+b)/2)*100
print('### Controls (sealed-estimate KiB/s per client)')
print('| movement | players | ctrl-a | ctrl-b | mean | spread % | D1 | vs D1 |')
print('|---|---|---|---|---|---|---|---|')
for mov in ['cluster','engaged','engaged-tight']:
    for n in levels:
        if ('ctrl-a', mov, n) not in rows: continue
        a = rows[('ctrl-a', mov, n)]['sealed']; b = rows.get(('ctrl-b', mov, n), {}).get('sealed')
        m, s = ctrl(mov, n)
        print(f"| {mov} | {n} | {a:.1f} | {b if b is None else format(b,'.1f')} | {m:.1f} | {s:.1f} | {D1[n]} | {100*(m/D1[n]-1):+.0f}% |")
for mov in ['cluster','engaged']:
    print(f'\n### Levers, {mov}: sealed KiB/s per client (percent vs control mean)')
    print('| arm | ' + ' | '.join(str(n) for n in levels) + ' |')
    print('|---|' + '---|'*len(levels))
    print('| control | ' + ' | '.join(f"{ctrl(mov,n)[0]:.1f} (±{ctrl(mov,n)[1]/2:.1f}%)" for n in levels) + ' |')
    for a in arms:
        cells = []
        for n in levels:
            r = rows[(a, mov, n)]; c = ctrl(mov, n)[0]
            cells.append(f"{r['sealed']:.1f} ({100*(r['sealed']/c-1):+.1f}%)")
        print(f'| {a} | ' + ' | '.join(cells) + ' |')
    print(f'\n### Detail, {mov}: shed % of gathered / max shed age (snapshots) / gap p99 ms / gap max ms / server MaxUpdateGap ms')
    print('| arm | ' + ' | '.join(str(n) for n in levels) + ' |')
    print('|---|' + '---|'*len(levels))
    for a in ['ctrl-a','ctrl-b'] + arms:
        cells = []
        for n in levels:
            r = rows.get((a, mov, n))
            if not r: cells.append('-'); continue
            cells.append(f"{r['shedpct']:.2f}% / {r['age']} / {r['p99']:.1f} / {r['mx']:.1f} / {r['srv']:.1f}")
        print(f'| {a} | ' + ' | '.join(cells) + ' |')
    print(f'\n### AOI mean / snapshots per client per s / keyframe share % of payload, {mov}')
    print('| arm | ' + ' | '.join(str(n) for n in levels) + ' |')
    print('|---|' + '---|'*len(levels))
    for a in ['ctrl-a'] + arms:
        print(f'| {a} | ' + ' | '.join(f"{rows[(a,mov,n)]['aoi']:.0f} / {rows[(a,mov,n)]['snaps']:.2f} / {rows[(a,mov,n)]['kf']:.1f}" for n in levels) + ' |')
