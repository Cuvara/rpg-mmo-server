#!/usr/bin/env python3
"""Tenant density (2026-12-17): the registered session in order, with mandatory cleanup.

Run after `python control.py preflight` (read only) has been read by the operator:

  python run-session.py

Order (record 3.8): hold, artifacts from the shared VM (read only), generator setup, release the hold;
start the dedicated host, setup, images, then hold again for the timed phase: SG rule, controls c0,
tenants N=1.. with idle and loaded cells until the stop rules, teardown of every test tenant, a quiet
gap, post controls c0post. Whatever happens after the host starts, `control.cleanup` runs: teardown if
needed, session files removed on both hosts, SG rules revoked, hold cleared, runners this session
paused resumed, dedicated host stopped, verify, audit. The analysis runs last, on the workstation.
"""
import json
import sys
import traceback
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import control as c  # noqa: E402


def phase(name, fn):
    c.log(f"== {name} ({c.stamp()})")
    fn(None)
    c.append_log({"step": "phase", "phase": name, "done": c.stamp()})


def main():
    state = {"started": c.stamp(), "phases": []}
    # Phase 0: shared VM only, read only, under the hold; released before the host starts.
    phase("hold_take", c.cmd_hold_take)
    try:
        phase("fetch_artifacts", c.cmd_fetch_artifacts)
        phase("gen_setup", c.cmd_gen_setup)
    finally:
        phase("hold_clear", c.cmd_hold_clear)
    outcome, code = "completed", 0
    try:
        phase("start_server", c.cmd_start_server)
        phase("server_setup", c.cmd_server_setup)
        phase("hold_take", c.cmd_hold_take)
        phase("net_open", c.cmd_net_open)
        try:
            phase("cells", c.cmd_cells)
        except c.StopSession as e:
            outcome, code = f"stopped by rule: {e}", 0
            c.log(f"STOP RULE: {e}")
        phase("teardown", c.cmd_teardown)
        phase("post_controls", lambda _: c.post_controls())
    except Exception as e:  # recorded; cleanup still runs
        outcome, code = f"aborted: {type(e).__name__}: {c.mask(str(e))[:800]}", 1
        c.write("session/abort-traceback.txt", traceback.format_exc())
    finally:
        state.update(outcome=outcome, cells_ended=c.stamp())
        c.write("session/timed-driver-state.json", json.dumps(state, indent=1) + "\n")
        try:
            phase("cleanup", c.cmd_cleanup)
        except Exception as e:
            c.log(f"CLEANUP INCOMPLETE: {e}; read cleanup/cleanup.txt and finish by hand")
            code = 2
    try:
        phase("analyze", c.cmd_analyze)
    except Exception as e:
        c.log(f"analysis failed: {e}")
    c.log(f"session outcome: {outcome}")
    return code


if __name__ == "__main__":
    sys.exit(main())
