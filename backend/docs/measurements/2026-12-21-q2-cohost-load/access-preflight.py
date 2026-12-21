#!/usr/bin/env python3
"""Retry the read-only preflight with the plan's optional temporary SSH /32.

The one ingress rule, if needed, is revoked in finally and verified by rule id.
No instance start, tenant operation or deploy-hold write occurs here.
"""
import ast
import argparse
import datetime as dt
import ipaddress
import json
import os
import subprocess as sp
import sys
import urllib.request

import preflight as p


def stamp():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def main(attempt):
    p.ATTEMPT = "ssh-access-" + attempt
    old = ast.parse((p.HERE.parent / "2026-12-17-tenant-density/control.py").read_text(encoding="utf-8"))
    instance_id = next(ast.literal_eval(n.value) for n in old.body if isinstance(n, ast.Assign)
                       and any(isinstance(t, ast.Name) and t.id == "GENERATOR" for t in n.targets))
    server = p.aws("ec2", "describe-instances", "--instance-ids", instance_id)["Reservations"][0]["Instances"][0]
    # Supply the operator's trusted HTTPS IPv4 discovery endpoint in the environment;
    # neither that endpoint nor the returned address belongs in committed evidence.
    endpoint = os.environ["Q2CO_ADDRESS_DISCOVERY_URL"]
    if not endpoint.startswith("https://"):
        raise RuntimeError("address discovery requires an HTTPS endpoint")
    with urllib.request.urlopen(endpoint, timeout=20) as response:
        address = str(ipaddress.IPv4Address(response.read().decode().strip()))
    p.KNOWN.update((address, server.get("PublicIpAddress", ""), server.get("PrivateIpAddress", "")))
    groups = [row["GroupId"] for row in server["SecurityGroups"]]
    rules = p.aws("ec2", "describe-security-group-rules", "--filters", "Name=group-id,Values=" + ",".join(groups))
    cidr = address + "/32"
    existing = [r for r in rules["SecurityGroupRules"] if not r["IsEgress"]
                and r.get("CidrIpv4") == cidr and (r["IpProtocol"] == "-1" or
                (r["IpProtocol"] == "tcp" and r.get("FromPort", 65536) <= 22 <= r.get("ToPort", -1)))]
    created = []
    cleanup = {"started_at": stamp(), "rules_created": [], "rules_revoked": [], "remaining": []}
    try:
        if not existing:
            permission = [{"IpProtocol": "tcp", "FromPort": 22, "ToPort": 22,
                           "IpRanges": [{"CidrIp": cidr, "Description": "temp q2co 2026-12-21"}]}]
            reply = p.aws("ec2", "authorize-security-group-ingress", "--group-id", groups[0],
                          "--ip-permissions", json.dumps(permission))
            created = [r["SecurityGroupRuleId"] for r in reply["SecurityGroupRules"]]
            cleanup["rules_created"] = created
            p.write("session/ssh-rule-created.json", {"at": stamp(), "rule_ids": created,
                     "protocol": "tcp", "port": 22, "source": "workstation current IPv4 /32"})
        else:
            p.write("session/ssh-rule-existing.json", {"at": stamp(), "matching_rules": len(existing),
                                                      "rules_added": 0})
        result = sp.run([sys.executable, str(p.HERE / "preflight.py"), "--attempt", attempt], cwd=p.REPO)
        cleanup["preflight_exit"] = result.returncode
    finally:
        for rule in created:
            p.aws("ec2", "revoke-security-group-ingress", "--group-id", groups[0],
                  "--security-group-rule-ids", rule)
            cleanup["rules_revoked"].append(rule)
        if created:
            after = p.aws("ec2", "describe-security-group-rules", "--filters",
                          "Name=group-id,Values=" + ",".join(groups))
            cleanup["remaining"] = [r["SecurityGroupRuleId"] for r in after["SecurityGroupRules"]
                                    if r["SecurityGroupRuleId"] in created]
        cleanup["finished_at"] = stamp()
        p.write("cleanup/ssh-access-" + attempt + ".json", cleanup)
        print(json.dumps(cleanup, indent=2))
        if cleanup["remaining"]:
            raise RuntimeError("temporary SSH rule remains")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--attempt", required=True)
    options = parser.parse_args()
    if not p.re.fullmatch(r"[a-z0-9-]+", options.attempt):
        parser.error("attempt must be a simple directory name")
    main(options.attempt)
