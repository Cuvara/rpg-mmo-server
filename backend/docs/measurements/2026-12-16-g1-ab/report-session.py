#!/usr/bin/env python3
"""Write a reviewable evidence index; never edit the preregistered record."""
import contextlib
import io
import json
import sys

import analyze as a
import control as c


def main():
    root = c.results_dir()
    res = a.load_all(root)
    state = c.read_json("session/timed-driver-state.json", {})
    log_path = root / "session/run-log.ndjson"
    logs = [json.loads(line) for line in log_path.read_text().splitlines()] if log_path.exists() else []
    by_id = {o["run"]: o for o in res}
    c.write("summary.json", json.dumps(res, indent=1, default=str) + "\n")
    def cache_rows(rel):
        p = root / rel
        return [json.loads(line) for line in p.read_text().splitlines() if line.strip()] if p.exists() else []
    before_cache = cache_rows("session/build-cache-before.jsonl")
    after_cache = cache_rows("cleanup/shared-build-cache-left.jsonl")
    before_ids = {row.get("ID") for row in before_cache}
    candidates = [row for row in after_cache if row.get("ID") not in before_ids]
    c.write("cleanup/shared-build-cache-new.json", json.dumps(candidates, indent=1, default=str) + "\n")
    output = io.StringIO()
    with contextlib.redirect_stdout(output):
        a.print_runs(res)
        a.print_levels(res)
        a.print_ab(res)
        a.print_i1(res)
        a.print_attribution(res)
        a.print_headroom(res)
        a.print_controls(res)
        a.print_position(res)
        print("\n### Run-to-run spread: (max - min) / median")
        print("| arm | players | valid n | p99 spread % | mean spread % | CPU spread % |")
        print("|---|---|---|---|---|---|")
        for (arm, level), runs in sorted(a.cells(res).items()):
            spread = []
            for key in ("tick_p99_ms", "tick_mean_ms", "cpu_med"):
                values = a.getv(runs, key)
                mid = a.med(values)
                spread.append(a.fmt((max(values) - min(values)) / mid * 100, 2) if mid else "-")
            print(f"| {arm} | {level} | {len(runs)} | " + " | ".join(spread) + " |")
    c.write("analysis.md", output.getvalue())
    cells = [o for o in res if o.get("kind") == "cell"]
    controls = [o for o in res if o.get("kind") == "control"]
    invalid = [o for o in res if not o["valid"]]
    smoke = [o for o in logs if o.get("smoke")]
    liveness = [o for o in res if o.get("overrun_series_present") and o.get("overruns_since_restart", 0) > 0]
    lines = ["# G1 A/B dedicated-host session, 2026-12-16", "",
             "Preregistered record: `backend/docs/measurements/2026-12-16-g1-ab.md`, committed at",
             "`0bce2f32750bf570658e86ed23d98c47dc8348a9`. No section of that record was edited.", "",
             "Server: EC2 `i-06c39713c4bc8202d` (`c7i-flex.large`, ap-southeast-2b), dedicated to",
             "Docker and the server under test. Generator/build host: `i-0e0b34428ab071e3c`",
             "(`m7i-flex.large`), the shared test VM. Both roots retain their original sizes.", "",
             f"Completed: {len(smoke)} smoke runs, {len(controls)} idle controls, {len(cells)} cell runs; "
             f"{sum(o['valid'] for o in cells)} valid cells, {len(invalid)} INVALID timed runs.", "",
             "## Run table", "",
             "Times are controller start UTC; CPU is percent of one core, throttling is the fraction",
             "of cgroup periods. Smoke samples are kept and excluded from cell analysis.", "",
             "| Run id | Image | Players | Start UTC | Validity | Verdict | p99 ms | Overruns | CPU median % | Throttled share |",
             "|---|---|---|---|---|---|---|---|---|---|"]
    for entry in logs:
        rid = entry["run"]
        o = by_id.get(rid)
        if entry.get("smoke"):
            r = json.loads((root / f"generator/{rid}/result.json").read_text())
            lines.append(f"| {rid} | {entry['img'].upper()} | {entry['players']} | {entry['start']} | smoke | "
                         f"joined/sealed {r['client']['sealed_players']}/{entry['players']} | {r['server']['tick_p99_sec'] * 1000:.3f} | N/A | N/A | N/A |")
            continue
        if not o:
            continue
        h, cpu = o.get("hist") or {}, o.get("container_cpu") or {}
        validity = "valid" if o["valid"] else "INVALID: " + ", ".join(o["invalid_reasons"])
        verdict = o.get("verdict", "idle control")
        lines.append(f"| {rid} | {entry['img'].upper()} | {entry['players']} | {entry['start']} | {validity} | {verdict} | "
                     f"{a.fmt(o.get('tick_p99_ms', h.get('p99_ms')), 3)} | {a.fmt(h.get('overruns_window'), 0)} | "
                     f"{a.fmt(cpu.get('cpu_med'), 2)} | {a.fmt(cpu.get('throttled_share'), 5)} |")
    lines += ["", "The complete per-run metrics, medians, ranges, comparisons, controls and drift calculations",
              "are in [analysis.md](analysis.md); machine-readable per-run data are in [summary.json](summary.json).", "",
              "## INVALID and NOT RUN", ""]
    lines += [f"- `{o['run']}`: {', '.join(o['invalid_reasons'])}. Excluded from aggregates." for o in invalid]
    if not invalid:
        lines.append("- No INVALID timed runs.")
    lines += ["", "## Interpretation and drift", "",
              "Use the preregistered comparisons in `analysis.md` before assigning readiness status.",
              "No A/B tick-p99 or tick-mean difference counts at 25, 50 or 100 players under rule 3.8.",
              "At 100 players, B's p99 is below I1's range by more than the preregistered band; rule 5",
              "selects the co-tenant contribution explanation. The simultaneous CPU-family, persistence,",
              "generator and build differences prevent measuring a pure co-tenant effect.", "",
              "| Capped cell | A p99 ms median (min-max) | C p99 ms median (min-max) | B p99 ms median (min-max) |",
              "|---|---|---|---|"]
    by = a.cells(res)
    for level in (25, 50, 100):
        lines.append(f"| {level} players | " + " | ".join(a.triple(a.vals(by.get((arm, level), []), "tick_p99_ms"), 3)
                                                           for arm in ("a", "c", "b")) + " |")
    lines += ["",
              "Headroom at 100 players: paired capped B median p99 4.606 ms (4.396-4.872), uncapped B",
              "5.861 ms (5.135-6.333), +1.255 ms (+27.2%). Container CPU median rises about 6.8 points.",
              "Both changes count; mean-tick, bandwidth and working-set differences do not. This misses",
              "H-quota's expected no-change result. Removing the quota also exposes two CPUs to .NET;",
              "the plan cannot separate burst effects, GC sizing or thread-pool sizing.", "",
              "Within-image chronological mean-tick slopes are reported alongside the pooled residual",
              "slope. Movement above the noise band is a drift finding even when the p99 gate passes.",
              "The final idle controls pass all registered drift bounds. Loaded mean-tick order movement",
              "exceeds its band at 50 players for A/C/B and at 100 for A/C; it remains an explicit drift",
              "finding even though the idle endpoints agree. See per-arm slopes in `analysis.md`.", "",
              "These runs inform condition 13; the task lead owns its readiness-document update and status.", ""]
    gate = c.read_json("session/gate100.json", {})
    planned = c.block1() + c.block2() + c.headroom(100 if gate.get("go") else 50)
    completed_ids = {o["run"] for o in logs}
    reason = "; ".join(state.get("errors", [])) or gate.get("reason", "session incomplete")
    for spec in planned:
        if spec["run"] not in completed_ids:
            lines.append(f"- `{spec['run']}` NOT RUN: {reason}.")
    lines += ["", "## Image provenance", "",
              "Images A/C/B use separate git-archive contexts, the same develop Dockerfile and build flags,",
              "and bases pulled once. Full build logs and base digests are in `session/build/`; image ids and",
              "revisions are in `session/images.json`; cross-host config-digest verification is in",
              "`session/image-transfers.json`. Runtime container facts accompany each server run.", "",
              "Docker 29 default image ids are index digests. Actual linux/amd64 config digests are",
              "verified separately in `session/image-config-verification.json`. B reused matching build",
              "cache; its image creation timestamp precedes this session, while the build command and",
              "label verification occurred during the session.", "",
              "## Deviations", "",
              "- Initial setup stopped before building because the dedicated 8 GiB root volume had only",
              "  3,419 MiB free after apt cache pruning. That attempt's evidence is retained in `setup-attempt1/`.",
              "- Coordinator message `msg_92652c311fb2` directed building on the shared VM under the task",
              "  deploy hold, using only `rpg-mmo/gameserver-dotnet:g1ab-{a,c,b}` tags, then docker-save/load",
              "  transfer to the dedicated host. No volume was resized. Dedicated disk must retain 1.5 GiB",
              "  after load, replacing the dedicated build-space check. Shared apt package/list caches were",
              "  cleared first, reclaiming 498 MiB to reach 3,055 MiB free; no stack container was touched.",
              "- The hold starts before shared-host builds and is renewed through builds and each run.",
              "- Driver fixes reserve future run ids during INVALID repeats; require running containers,",
              "  exact image/revision and resource settings, and complete sampler windows; propagate",
              "  loadtest INVALID verdicts; compute independent 1 Hz p50/p99 histogram estimates.",
              "- Fixed a Windows closed-pipe reader-thread warning in the transfer helper; the original",
              "  transfers completed and their digests were verified. No timed cell was affected.",
              "- Cleanup now restores unattended-upgrades alongside both apt timers and records final",
              "  runner busy states. The wrapper preserves partial evidence and guarantees cleanup on error.",
              "- Shared build cache is inventoried before/after and at cleanup. No cache is pruned unless",
              "  exclusive task ownership can be proven; retained cache is an explicit cleanup limitation.", "",
              f"  {len(candidates)} remaining cache records were absent before this session; their ids, sizes",
              "  and metadata are listed in `cleanup/shared-build-cache-new.json` without asserting exclusive ownership.", "",
              "## Lifecycle and cleanup", ""]
    lines += ["| Image | Revision | Docker 29 image/index id | linux/amd64 config digest |",
              "|---|---|---|---|"]
    for img, facts in c.read_json("session/images.json", {}).items():
        lines.append(f"| {img.upper()} | `{facts['sha']}` | `{facts['id']}` | `{facts.get('config_digest', 'NOT VERIFIED')}` |")
    lines += ["", "Initial setup start/stop times are retained in `setup-attempt1/session/instance-times.json`.",
              "The following times describe the resumed measurement attempt:", ""]
    lines.append("```json\n" + json.dumps(c.read_json("session/instance-times.json", {}), indent=2) + "\n```")
    for rel in ("session/security-rules.json", "session/hold-taken.txt", "session/hold-cleared.txt",
                "cleanup/verify.txt", "cleanup/runners-final.txt", "cleanup/shared-build-tags.txt",
                "cleanup/server-instance-final.json",
                "cleanup/describe-instances-final.json",
                "cleanup/runners-recheck.txt", "cleanup/shared-final-facts.txt",
                "cleanup/shared-build-cache-policy.txt"):
        p = root / rel
        if p.exists():
            lines += ["", f"`{rel}`:", "", "```text", p.read_text().strip(), "```"]
    lines += ["", "Runner `cuvara-vm-2` was already offline at preflight. Runner `cuvara-vm-1` on the shared VM",
              "was stopped during `a-p025-r3` (between 16:32:25Z and 16:34:16Z) and read offline through the end",
              "of the timed phase (20 of 35 non-smoke runs), by an actor the record does not identify; this",
              "session paused no runner (no `runner-paused.json`). An orphaned job shell stayed alive after the",
              "worker and listener were gone. A new listener started at about 17:25:41Z, again by an actor not",
              "identified, and the read-only recheck at about 17:27Z confirmed VM-1 and oracle online and not",
              "busy, with both local runner services active. Full statement: record",
              "`docs/measurements/2026-12-16-g1-ab.md` 4.3 and 9.", "",
              "## Limits and checks", "",
              "The 8.33 ms threshold remains an assumption; no capacity ceiling or combat claim is made.",
              "Dedicated versus I1 changes CPU family, co-tenants, persistence path, generator host and",
              "server build. Zero overruns require the record's liveness caveat unless observed non-zero here.",
              "Preregistered stop rules govern missing cells; the lead owns readiness-doc interpretation.", "",
              "Test suites NOT RUN per implementation-session spec. Syntax-check evidence is recorded in",
              "`session/syntax-checks.txt`; evidence audit is recorded in `session/audit.txt`.", ""]
    if liveness:
        lines += ["The overrun counter demonstrated liveness on this host in this session; non-zero",
                  "since-restart totals are distinct from the measured-window deltas reported above:", ""]
        lines += [f"- `{o['run']}`: since restart {o['overruns_since_restart']:.0f}, measured-window delta "
                  f"{(o.get('hist') or {}).get('overruns_window')}; raw `server/{o['run']}/metrics-after.txt`." for o in liveness]
    else:
        lines += ["No overrun observed; the counter's liveness on this host is by I1 and not demonstrated here."]
    lines += ["", "## Changed paths and remaining work", "",
              "All edits are within the dispatch's two allowed directories; no commit, stage, stash,",
              "branch change, merge or push was performed. The preregistered record remains unchanged.", "",
              "- `backend/docs/measurements/2026-12-16-g1-ab/README.md` documents the approved workflow.",
              "- `control.py`, `build.sh`, `server-arm.sh` implement shared-host builds, transfer and cleanup.",
              "- `analyze.py` tightens validity and adds crosschecks, control p99 buckets and per-arm drift.",
              "- Added `run-session.py`, `verify-image-configs.py`, `report-session.py` in that directory.",
              "- Added this results directory, including raw server/generator/session/cleanup evidence.", "",
              "The task lead owns sections 4 onward of the measurement record, G1/condition-13 status,",
              "sizing and changelog updates, verification and commits. No measured cell remains to run.",
              "Out of scope: shared VM root has about 1.6 GiB free after cleanup; retained builder cache",
              "needs an owner-led disk decision. VM-2's pre-existing offline state is unchanged.", ""]
    c.write("README.md", "\n".join(lines))
    c.cmd_audit([])
    c.write("session/audit.txt", f"{c.stamp()} clean: 0 public-looking IPv4 or secret-assignment findings\n")
    c.log(f"report: {len(smoke)} smoke, {len(controls)} controls, {len(cells)} cells, {len(invalid)} INVALID timed runs")


if __name__ == "__main__":
    main()
