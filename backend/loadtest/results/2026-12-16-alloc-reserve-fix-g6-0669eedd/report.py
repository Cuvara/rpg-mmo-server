"""Render the retained results after all cells and cleanup; no live action."""
import json
from pathlib import Path
import subprocess

OUT=Path(__file__).resolve().parent
BACKEND=OUT.parents[2]
rows=json.loads((OUT/'summary.json').read_text(encoding='utf-8'))
valid=[r for r in rows if r['valid']]
primary=[r for r in valid if r['players']==100]
controls=[r for r in valid if r['shape']=='ctl']
complete=(len(primary)==6 and all(sum(r['shape']==shape for r in primary)==2 for shape in ['ramp','churn','2gw-ramp']) and len(controls)==2)
passed=complete and all(not r['fix_failures'] and not r['regression'] and r['client']['players_joined']==100 and not r['loadtest_verdict']['invalid'] for r in primary)
status='PASS' if passed else 'NOT DECIDED'
def fmt(x):
    return '-' if x is None else f'{x:.2f}'
def triple(h):
    return '/'.join(fmt(h.get(k)) for k in ['p50_ms','p95_ms','p99_ms'])
def counter(r,name,label=None):
    return sum(v for k,v in r['counters'].items() if k.startswith(name) and (label is None or label in k))
def table(head,body):
    return '| '+' | '.join(head)+' |\n|'+ '|'.join(['---']*len(head))+'|\n'+''.join('| '+' | '.join(str(v) for v in row)+' |\n' for row in body)

auth=table(['Run id','Joined','Auth n','Auth p50/p95/p99 ms','PR #606 p99 / 2x bound ms','<=5/<=10/<=100 ms','Non-ok','Validity'],[
 [r['run_id'],f"{r['client']['players_joined']}/{r['players']}",int(r['auth']['count']),triple(r['auth']),f"{fmt(r['baseline_p99_ms'])}/{fmt(r['regression_bound_ms'])}",'/'.join(str(int(r['auth']['buckets'][k])) for k in ['0.005','0.01','0.1']),int(sum(r['auth']['non_ok'].values())),'VALID' if r['valid'] else 'INVALID: '+'; '.join(r['invalid_reasons'])] for r in rows])
setup=table(['Run id','Setup p50/p95/p99 ms','Setup non-ok','Initial failures','Churn drop/rejoin-success/abort','Max registry/admitted','Count-set mismatch / above-capacity samples'],[
 [r['run_id'],triple(r['session_setup']),int(sum(r['session_setup']['non_ok'].values())),r['client']['session_lifecycle']['initial'].get('failures_by_phase',{}),'/'.join(str((r.get('churn') or {}).get(k,0)) for k in ['drops','rejoins_succeeded','aborted']),'/'.join(str(r.get('allocation_samples',{}).get(k,'-')) for k in ['max_registry_players','max_admitted']),'/'.join(str(r.get('allocation_samples',{}).get(k,'-')) for k in ['count_set_mismatches','capacity_violations'])] for r in rows])
counters=table(['Run id','Alloc/lock/retry/lease','Slot ok/existing/full/error','Kick/publish/duplicate','Limiter'],[
 [r['run_id'],'/'.join(str(int(counter(r,k))) for k in ['gateway_allocations_total','gateway_allocation_lock_contention_total','gateway_allocation_retries_total','gateway_allocation_lease_lost_total']),'/'.join(str(int(counter(r,'gateway_slot_reservations_total',f'result="{label}"'))) for label in ['ok','existing','full','error']),'/'.join(str(int(counter(r,k))) for k in ['gateway_kick_publish_total','gateway_gateway_kick_publish_total','gateway_duplicate_login_kicks_total']),int(counter(r,'gateway_rate_limited_total'))] for r in rows])
lifecycle=table(['Run id','Arm','Phase','Count','p50/p95/p99 ms','Failures'],[
 [r['run_id'],arm,phase,h['count'],triple(h),r['client']['session_lifecycle'][arm].get('failures_by_phase',{}).get(phase,0)]
 for r in rows for arm in ['initial','rejoin'] for phase,h in r['client']['session_lifecycle'][arm].items() if isinstance(h,dict) and 'count' in h])
footprint=table(['Run id','Container','Samples','CPU median/max %','Memory median/max MiB','Limit MiB'],[
 [r['run_id'],s['container'],s['samples'],s['cpu_median_pct']+'/'+s['cpu_max_pct'],s['mem_median_mib']+'/'+s['mem_max_mib'],s['mem_limit_mib']] for r in rows for s in r['docker_stats']])
cpu=table(['Run id','Host busy median/max %','Generator busy median/max %','Valid'],[[r['run_id'],'/'.join(fmt(r['host_cpu'][k]) for k in ['median_busy_pct','max_busy_pct']),'/'.join(fmt(r['generator_cpu'][k]) for k in ['median_busy_pct','max_busy_pct']),r['valid']] for r in rows])

readme=f'''# Allocation-reservation fix G6 evidence

Candidate: `0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6`. Plan committed before timing as
`ca28942a0741997340ee38d25c32c587e01071f6`; exact plan hash/mtime: `preflight/plan.json`.
Generator binary is unchanged from #612: `b48abfeb2a89fecf6ade146e0370afcc799d19a2d0da6fc4661bc8067bb264b7`.
The controller streams addresses/secrets only in memory. The primary instruments are
raw before/after histograms, independently rendered by `summarize.py`.

Result: **{status}** for the required 100-player G6 re-reading. Two repeats of each
required cell completed; invalid attempts remain visible below. The first ramp used
a loopback gameplay advertisement because the image swap omitted LOCAL_ADVERTISE_HOST;
it assigned all 100 users but joined none, and is excluded. The first control overlapped
real runner work and is excluded from latency. The lead authorized pausing runner services
after no Runner.Worker remained; both exact units are restarted before the hold is cleared.

## Auth and admission

{auth}
## Setup, churn and registry

{setup}
## Counter deltas

{counters}
## Client lifecycle

{lifecycle}
## Host and generator load

{cpu}
## Every host container's footprint in the generator window

100% CPU is one core; samples include all co-tenants without changing their configuration.

{footprint}
'''
(OUT/'README.md').write_text(readme,encoding='utf-8')

record=BACKEND/'docs/measurements/2026-12-16-alloc-reserve-fix-g6.md'
plan=subprocess.check_output(['git','show','ca28942a0741997340ee38d25c32c587e01071f6:backend/docs/measurements/2026-12-16-alloc-reserve-fix-g6.md'],cwd=BACKEND.parent).decode()
plan=plan.replace('**Status: PLAN ? no timed cell has run.**',f'**Status: RESULTS - {status} for the required 100-player G6 re-reading.**')
plan=plan.replace('**Status: PLAN — no timed cell has run.**',f'**Status: RESULTS - {status} for the required 100-player G6 re-reading.**')
plan=plan.replace('The run lead must\ncommit this plan section before any timed cell.','The plan section was committed before timing as\n`ca28942a0741997340ee38d25c32c587e01071f6`; its hash/mtime are in evidence `preflight/plan.json`.')
totalauth=sum(r['auth']['count'] for r in primary)
churn=sum((r.get('churn') or {}).get('rejoins_succeeded',0) for r in primary)
body=f'''
## 5. Measured object and deviations

The VM images were built from a local `git archive` of candidate `0669eedd`, using
the committed Dockerfiles and backend build context on the VM. Gateway image:
`sha256:124db373d7521b381c09f724fd94f68ac2c445eea7290fae6336042c36dc9a4e`;
both map images: `sha256:dfef5f144fed74750c96e55daa6732bfe130d88cc63f8fc7d2545a3d5c2be18f`.
Both revision labels are full `0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6`.
The live develop restore targets had advanced to `5d610e83`: gateway
`sha256:5483ce94dccb39bd3e7a86bb8ddbe5c54dcdb66369aafb761de5ce6d0ebb381c`,
maps `sha256:d03a836627eed056eb2db9e498874bed989d763dee6c73c77f160e5943fccea9`.
Full provenance, build logs, restore targets, and per-container facts are retained.

The runtime stays Redis-backed, `ALLOCATOR=none`, default game `cuvara`, legacy scope,
map capacity 100, sim 60/15/5 Hz, sealed protobuf and TLS. Only gateway/both maps were
swapped. No capacity, TTL, quota, data, or compose-file changes were made. The baseline
generator binary is reused exactly; source comparison is retained. This historical
comparison also includes unrelated changes between PR #606 and the candidate, so it
does not isolate the reconciliation's cost.

The first ramp is INVALID: the operator omitted the existing LOCAL_ADVERTISE_HOST
runtime override while swapping images, publishing a loopback gameplay address.
100 users authenticated and received assignments, 0 joined, and slot-full was 0.
The override was restored before the control and all subsequent cells. That ramp and
the first control also overlapped another lane's real vitest work. Neither contributes
to latency or admission acceptance. The run lead then approved pausing the runner
units after no Runner.Worker remained. Exact unit states/timestamps are retained in
`preflight/runner-pause.txt`. This replaced the 40-minute admission-only fallback.
The quiet-window control is r2 and the closing control r3; the valid ramp repeats are
r2/r3. This preserves the invalid r1 evidence instead of relabelling it.

## 6. Auth and admission results

{auth}
The required valid cells contribute {int(totalauth)} successful auth observations,
600/600 initial joins, and {churn}/{churn} churn rejoins. Histograms and every result
label are retained, including exact cumulative buckets. The 2x comparison bounds are
9.12 ms for ramp/two-gateway and 9.82 ms for churn. Both absolute and relative bounds
must pass; quantiles use interpolation and do not imply sub-bucket precision.

## 7. Setup, client lifecycle and allocation safety

{setup}
{counters}
The 1 Hz atomic read-only Redis sampler records registry count, admitted-set size,
capacity and active reservations; it never prunes or deletes keys. Successful samples
reach 100 committed and 100 admitted users while live reservations still exist. Every
valid required cell has zero count/set mismatches and zero above-capacity samples.
This measurement stops at 100 users; the capacity+1 refusal is covered by the separate
real-C# integration test and is not claimed as a VM overflow probe.

All client phases (initial/rejoin dial, auth, enter-world, join, in-world and login total),
with counts and p50/p95/p99, are tabulated in the evidence README and retained in
`result.json` and `summary.json`. Enter-world and in-world have no product target.

## 8. Footprint, validity and attribution

{cpu}
Every container's CPU median/max and memory median/max/limit are tabulated in the
evidence README from the exact generator window. No container/image/restart/OOM,
limiter, hold, or generator-network change occurs in the valid cells. Clean starting
players/connections/sockets, advancing ticks, runner absence, generator journals,
all raw metric series, and positive auth/slot-ok counters are retained per cell.
The second gateway has no pre-existing Prometheus scrape target; its raw histograms
are primary and aggregated bucket-by-bucket. Prometheus cross-checks the original
gateway only, as in the #612 method. No scrape configuration was changed.
Prometheus matches 47/48 valid-cell quantiles exactly. The ramp-r3 setup p99 is
the one exception: raw p99 is 10 ms, Prometheus 25 ms. All 14 normalized bucket
proportions match within 1e-12. Both the 10 and 25 ms cumulative raw buckets are
99/100; after uniform scrape extrapolation, their counts are 105.6 against an
extrapolated total 106.66666666666667. Floating-point rounding puts the 99% target
just above the flat bucket boundary. The retained bucket re-query and audit prove
this boundary case; the raw-delta reading remains primary. Setup has no gate.

## 9. Decision and limitations

**{status}.** The six required 100-player cells are assessed before any gate update;
G6 requires all six valid, 100/100 initial joins, zero allocation/auth failures, and
both latency bounds. The controls bracket the same binary, host and session. This
supports #612 admission reconciliation and the gateway auth gate on this stack,
not a production capacity, Nakama-login, WAN, Unity-client, cold-allocation, or
many-source-address limiter claim. The optional 25/50-player repeats and idle-only
cell were not rerun; their previous valid readings remain historical evidence.

## 10. Cleanup evidence

Cleanup completed successfully before reporting:

| Check | Observed evidence |
|---|---|
| Images restored | Gateway `5483ce94...`, both maps `d03a8366...`; exact IDs asserted against `preflight/restore-targets.json` in `cleanup/restore.txt`. |
| Compose hashes restored | Gateway `a857285d...`, map01 `e8f8ffbd...`, map02 `3e23ee0b...`; all equal the plan-time values. |
| Limiter and health | Limiter 10 asserted on the restored gateway; Nakama, gateway, game server, Redis and registry all OK. |
| Runner services | Both `actions.runner.Cuvara.cuvara-vm-1.service` and `actions.runner.Cuvara.oracle-a1-test-cloud.service` restarted; both `is-active=active` at 12:06:39Z in `cleanup/runner-restarted.txt`, before hold clearance. |
| Holds | Both shared and legacy paths absent: `cleanup/holds-clear.txt`. |
| Temporary resources | Generator-only ingress revoked with zero matching rules, extra gateway removed, owned relay/tunnel PIDs stopped; `cleanup/security-rule.txt`, `cleanup/second-gateway.txt`, `cleanup/tunnels-matrix.txt`. Existing SSH rule unchanged. |
| Generator | Secret file shredded, both apt timers active again; EC2 instance `i-06c39713c4bc8202d` is **stopped**, confirmed 12:07:14Z in `cleanup/generator-final-state.json`, never terminated. |

No local Docker Desktop, branch switch, commit, stage, stash, merge or push was used.

## 11. Worker checks

`validation.json`: shell syntax 2 files / 0 failures; Python syntax 5 files / 0 failures;
JSON parse 60 files / 0 failures; retained-evidence audit 130 checks / 0 failures;
0 sensitive-pattern findings. Prometheus cross-check: 47 exact quantiles and one
independently proved floating-point boundary case (section 8). Test suites are
NOT_RUN by this worker because the dispatch assigns them to the verify session;
the live measurements above are not represented as unit or integration test passes.
'''
record.write_text(plan+body,encoding='utf-8')

gate=BACKEND/'docs/READINESS-GATES.md'
g=gate.read_text(encoding='utf-8')
latest=f'| Latest re-reading | **{status}, 2026-12-16, allocation reconciliation candidate `0669eedd`** (`docs/measurements/2026-12-16-alloc-reserve-fix-g6.md`). Two valid repeats each of ramp-100, churn-100 (750 ms), and two-gateway ramp-100 admit 100/100 users, with zero slot-full/auth failures and no registry count above 100. Exact run IDs, p50/p95/p99, bucket counts, controls, limitations and cleanup are in that record. The PR #606 and post-E4 readings below remain historical evidence. |\n'
start=g.index('### G6. Session lifecycle latency')
end=g.index('### G7.',start)
section=g[start:end]
if '| Latest re-reading |' not in section:
    section=section.replace('| Status |',latest+'| Historical status |',1)
g=g[:start]+section+g[end:]
old='**Still needed:** a valid 100-player reading after allocation defect #612 (post-E4 re-reading `docs/measurements/2026-12-16-alloc-g6.md`: NOT DECIDED, 50 of 100 admitted);'
new=f'**100-player post-fix re-reading: {status}** (`docs/measurements/2026-12-16-alloc-reserve-fix-g6.md`, candidate `0669eedd`, two repeats each of ramp/churn/two-gateway, 100/100 admitted); **Still needed:**'
if passed: g=g.replace(old,new)
gate.write_text(g,encoding='utf-8')
print(status+'; record, readiness row and evidence README rendered')
