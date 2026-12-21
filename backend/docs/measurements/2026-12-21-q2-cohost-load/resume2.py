#!/usr/bin/env python3
"""Resume preparation after applying the coordinator's generator handover change.

The original controller was stopped by its verified PID while awaiting SSH,
before tenant setup. Reconstruct only this session's owned hold and SG rules.
"""
import json
import sys

import session2 as s


def read(rel):
    return json.loads((s.RESULTS / rel).read_text())


def main():
    s.p.RESULTS = s.RESULTS / "resume"
    session = s.Session()
    status, reason = "PREPARED", None
    try:
        session.discover()
        session.facts = read("session/vm-preflight-1.json")
        original = read("session/instances.json")
        if original["generator_state"] != "stopped" or session.generator["State"]["Name"] != "running":
            raise RuntimeError("resume: generator ownership cannot be established")
        session.started_generator = True
        session.hold_owned = True
        for path in sorted((s.RESULTS / "session/events").glob("*-rule-added.json")):
            for rule_id in json.loads(path.read_text())["rule_ids"]:
                rows = s.p.aws("ec2", "describe-security-group-rules", "--security-group-rule-ids", rule_id)["SecurityGroupRules"]
                if len(rows) != 1:
                    raise RuntimeError("resume: owned rule cannot be identified")
                session.rules.append((rows[0]["GroupId"], rule_id))
        session.hold("renew", "resume")
        session.event("controller-resumed", reason="apply coordinator generator handover instruction",
            instruction_message="msg_387cf35255c6", original_controller_stopped_utc="2026-12-21T03:34:59.7684907Z",
            original_controller_pid=29920, tenant_setup_started=False)
        session.access(session.generator, "generator")
        session.check_clock(session.generator, "generator-setup")
        blob = session.build()
        session.ssh(session.generator, "mkdir -m 700 " + s.shlex.quote(s.BASE))
        session.generator_dir_created = True
        session.put(session.generator, "loadtest", blob)
        session.event("generator-ready", state="running", binary_sha256=s.hashlib.sha256(blob).hexdigest())
        setup = session.server_setup()
        session.hold("renew", "before-provision")
        for port in (setup["ports"][2], setup["ports"][18]):
            session.add_rule(session.server, "udp", port, session.generator["PrivateIpAddress"] + "/32", "game-udp")
        session.tenant_attempted = True
        result = session.remote("provision", check=False)
        s.write("session/provision-output.json", {"at": s.now(), "exit": result.returncode,
            "stdout": result.stdout.decode(errors="replace"), "stderr": result.stderr.decode(errors="replace")})
        s.require(result.returncode == 0, "provision/purge precondition failed: " + result.stderr.decode(errors="replace")[-2200:])
        session.event("preparation-complete", conditions="provision and purge feasibility passed")
    except Exception as error:
        status, reason = "BLOCKED", s.safe_error(error)
        session.event("blocked", reason=reason)
    finally:
        session.cleanup()
    s.write("session/execution-result.json", {"at": s.now(), "status": status, "reason": reason,
        "cleanup_errors": session.cleanup_errors})
    print(status, reason or "", flush=True)


if __name__ == "__main__":
    if "--leave-generator-running" not in sys.argv:
        raise RuntimeError("resume requires the coordinator-authorised generator handover")
    main()
