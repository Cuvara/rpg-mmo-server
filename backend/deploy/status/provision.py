#!/usr/bin/env python3
"""Reconcile Uptime Kuma 1.23.16; planning uses only the Python standard library."""
from __future__ import annotations

import argparse
import csv
import ipaddress
import os
from pathlib import Path
import re
import sys
from urllib.parse import urlsplit

GROUPS = ("Control plane", "Portal", "Hosts")
NOTE = ("Game traffic uses UDP, which this page does not probe; "
        "a host can be up here while gameplay is degraded.")
TAG_NAME = "managed-by"
TAG_VALUE = "status-provisioner"


def read_tsv(path, required):
    with open(path, encoding="utf-8-sig", newline="") as stream:
        reader = csv.DictReader((line for line in stream
                                 if line.strip() and not line.lstrip().startswith("#")),
                                delimiter="\t")
        if not reader.fieldnames or not required <= set(reader.fieldnames):
            raise ValueError("TSV is missing required columns")
        if len(reader.fieldnames) != len(set(reader.fieldnames)):
            raise ValueError("TSV contains duplicate columns")
        rows = []
        for row in reader:
            if None in row or any(value is None for value in row.values()):
                raise ValueError("TSV row has the wrong number of columns")
            rows.append({key: value.strip() for key, value in row.items()})
        return rows


def clean_name(value):
    if not value or len(value) > 200 or any(ord(char) < 32 for char in value):
        raise ValueError("Component name must be nonempty printable text")
    return value


def valid_host(host):
    try:
        ipaddress.ip_address(host)
    except ValueError:
        if len(host) > 253 or not re.fullmatch(
                r"[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?", host):
            raise ValueError("Invalid host address") from None
        if any(not label or len(label) > 63 or label.startswith("-")
               or label.endswith("-") for label in host.split(".")):
            raise ValueError("Invalid hostname label")
    return host


def valid_url(url):
    try:
        parsed = urlsplit(url)
        port = parsed.port
        if (parsed.scheme not in ("http", "https") or not parsed.hostname
                or parsed.username is not None or parsed.password is not None
                or parsed.query or parsed.fragment or (port is not None and port < 1)
                or any(char.isspace() for char in url)):
            raise ValueError
        valid_host(parsed.hostname)
    except ValueError:
        raise ValueError("Expected HTTP(S) URL without credentials, query or fragment") from None
    return url


def valid_port(value):
    try:
        port = int(value)
    except (ValueError, TypeError):
        raise ValueError("Port must be an integer") from None
    if not 1 <= port <= 65535:
        raise ValueError("Port must be between 1 and 65535")
    return port


def valid_yes_no(value, field, default=True):
    value = value.strip().lower() if value is not None else ""
    if not value:
        return default
    if value not in ("yes", "no"):
        raise ValueError(f"{field} must be yes or no")
    return value == "yes"


def parse_inventory(path):
    """Blank type plus environment denotes a local environment-to-host mapping."""
    rows = read_tsv(path, {"group", "name", "type", "target", "port"})
    if not rows:
        raise ValueError("Inventory is empty")
    names, environments = set(), set()
    for row in rows:
        if row["group"] not in GROUPS:
            raise ValueError("Unknown inventory group")
        clean_name(row["name"])
        row["ignore_tls"] = valid_yes_no(row.get("ignore_tls"), "ignore_tls", default=False)
        row["active"] = valid_yes_no(row.get("active"), "active")
        if row.get("description"):
            clean_name(row["description"])
        if row["name"] in names:
            raise ValueError("Duplicate inventory name")
        names.add(row["name"])
        if row.get("environment"):
            if row["group"] != "Hosts" or row["type"] or row["port"]:
                raise ValueError("Environment mappings require Hosts and blank type/port")
            if row["environment"] in environments:
                raise ValueError("Duplicate environment mapping")
            environments.add(row["environment"])
            valid_host(row["target"])
        elif row["type"] == "port":
            valid_host(row["target"])
            valid_port(row["port"])
        elif row["type"] in ("http", "keyword"):
            valid_url(row["target"])
            if row["port"]:
                raise ValueError("HTTP URL carries its port; leave port column blank")
            if row["type"] == "keyword" and not row.get("keyword"):
                raise ValueError("Keyword monitor requires keyword column")
        else:
            raise ValueError("Monitor type must be http, keyword or port")
    return rows


def parse_environments(path):
    result = {}
    for row in read_tsv(path, {"environment", "ports"}):
        name = row["environment"]
        if not name or name in result:
            raise ValueError("Empty or duplicate environment")
        ports = [valid_port(value) for value in row["ports"].split(",")]
        if len(ports) < 9:
            raise ValueError("Environment needs gateway and Nakama API port slots")
        # environments.tsv ordering: gateway, metrics/services, Nakama gRPC, API.
        result[name] = {"gateway": ports[0], "nakama": ports[8]}
    return result


def build_desired(rows, environments, slug="rpg-status", title="RPG service status"):
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", slug):
        raise ValueError("Status page slug must be lowercase letters, digits and hyphens")
    clean_name(title)
    expanded = []
    for row in rows:
        if row.get("environment"):
            if row["environment"] not in environments:
                raise ValueError("Inventory refers to an unknown environment")
            ports = environments[row["environment"]]
            host = row["target"]
            url_host = f"[{host}]" if ":" in host else host
            expanded.extend([
                {"group": "Hosts", "name": row["name"] + " gateway", "type": "port",
                 "target": host, "port": ports["gateway"], "ignore_tls": row["ignore_tls"],
                 "active": row["active"], "description": row.get("description", "")},
                {"group": "Hosts", "name": row["name"] + " Nakama", "type": "http",
                 "target": f"http://{url_host}:{ports['nakama']}/healthcheck",
                 "ignore_tls": row["ignore_tls"], "active": row["active"],
                 "description": row.get("description", "")},
            ])
        else:
            expanded.append(row)
    monitors, groups = {}, {group: [] for group in GROUPS}
    for row in expanded:
        name = clean_name(row["name"])
        if name in monitors:
            raise ValueError("Derived monitor name collides with another component")
        monitor = {"name": name, "type": row["type"], "interval": 60,
                   "retryInterval": 60, "maxretries": 1, "upsideDown": False,
                   "active": row["active"]}
        if row["type"] == "port":
            monitor.update(hostname=row["target"], port=valid_port(row["port"]))
        else:
            monitor.update(url=row["target"], method="GET", ignoreTls=row["ignore_tls"],
                           accepted_statuscodes=["200-299"])
            if row["type"] == "keyword":
                monitor["keyword"] = row["keyword"]
                monitor["invertKeyword"] = False
        if row.get("description"):
            monitor["description"] = row["description"]
        monitors[name] = monitor
        groups[row["group"]].append(name)
    if any(not names for names in groups.values()):
        raise ValueError("Inventory must populate Control plane, Portal and Hosts")
    return {"monitors": monitors, "page": {"slug": slug, "title": title,
            "description": NOTE, "published": True, "groups": groups}}


def is_managed(monitor):
    return any(tag.get("name") == TAG_NAME and tag.get("value") == TAG_VALUE
               for tag in monitor.get("tags", []))


def normalized_page(page, monitors):
    by_id = {str(monitor["id"]): monitor["name"] for monitor in monitors}
    groups = []
    for group in page.get("publicGroupList", []):
        groups.append({"name": group["name"], "weight": group.get("weight"),
                       "monitors": [by_id.get(str(item["id"]), "<missing>")
                                    for item in group.get("monitorList", [])],
                       "private_urls": all(not item.get("sendUrl", False)
                                           for item in group.get("monitorList", []))})
    return {**{key: page.get(key) for key in ("slug", "title", "description", "published")},
            "groups": groups}


def diff(desired, current, prune=False):
    """Pure plan; same-name unmanaged monitors cause a pre-write conflict."""
    existing = {}
    for monitor in current.get("monitors", []):
        if monitor["name"] in existing:
            raise ValueError("Duplicate monitor names in Kuma; resolve before provisioning")
        existing[monitor["name"]] = monitor
    actions = []
    for name, monitor in desired["monitors"].items():
        old = existing.get(name)
        if old is None:
            action = "create"
        elif not is_managed(old):
            raise ValueError("Inventory name collides with unmanaged monitor")
        else:
            action = "unchanged" if all(old.get(k) == v for k, v in monitor.items()) else "update"
        actions.append({"action": action, "name": name, "id": old["id"] if old else None})
    if prune:
        for name, old in existing.items():
            if name not in desired["monitors"] and is_managed(old):
                actions.append({"action": "prune", "name": name, "id": old["id"]})
    page = desired["page"]
    expected = {**{k: page[k] for k in ("slug", "title", "description", "published")},
                "groups": [{"name": group, "weight": index + 1, "monitors": names,
                            "private_urls": True}
                           for index, (group, names) in enumerate(page["groups"].items())]}
    old_page = current.get("page")
    page_action = "create" if old_page is None else (
        "unchanged" if normalized_page(old_page, current.get("monitors", [])) == expected
        else "update")
    return {"monitors": actions, "page": page_action}


def read_current(client, slug):
    monitors = client.get_monitors()
    pages = client.get_status_pages()
    return {"monitors": monitors, "page": client.get_status_page(slug)
            if any(page["slug"] == slug for page in pages) else None}


def reconcile(client, desired, *, dry_run=False, offline=False, prune=False, output=print):
    if offline and not dry_run:
        raise ValueError("--offline requires --dry-run")
    current = {"monitors": [], "page": None} if offline else read_current(client, desired["page"]["slug"])
    plan = diff(desired, current, prune)
    for item in plan["monitors"]:
        output(f"{item['action']} monitor: {item['name']}")
    output(f"{plan['page']} page: {desired['page']['slug']}")
    for group, names in desired["page"]["groups"].items():
        output(f"group {group}: {', '.join(names)}")
    output(NOTE)
    if dry_run:
        return plan
    writes = [item for item in plan["monitors"] if item["action"] in ("create", "update")]
    tag_id = None
    if writes:
        tags = [tag for tag in client.get_tags() if tag["name"] == TAG_NAME]
        if len(tags) > 1:
            raise ValueError("Duplicate managed-by tags; resolve before provisioning")
        tag_id = tags[0]["id"] if tags else client.add_tag(name=TAG_NAME, color="#2563eb")["id"]
    ids = {monitor["name"]: monitor["id"] for monitor in current["monitors"]}
    for item in writes:
        monitor = desired["monitors"][item["name"]]
        # Kuma's add/edit handlers do not reconcile running state; use pause/resume.
        fields = {key: value for key, value in monitor.items() if key != "active"}
        if item["action"] == "create":
            monitor_id = client.add_monitor(**fields)["monitorID"]
            # Tag immediately: interrupted creation must be reviewed before rerun.
            client.add_monitor_tag(tag_id, monitor_id, TAG_VALUE)
            ids[item["name"]] = monitor_id
        else:
            monitor_id = item["id"]
            client.edit_monitor(monitor_id, **fields)
        previous = next((m for m in current["monitors"] if m["id"] == monitor_id), None)
        if previous is None:
            if not monitor["active"]:
                client.pause_monitor(monitor_id)
        elif bool(previous.get("active", True)) != monitor["active"]:
            if monitor["active"]:
                client.resume_monitor(monitor_id)
            else:
                client.pause_monitor(monitor_id)
    page = desired["page"]
    if plan["page"] == "create":
        client.add_status_page(page["slug"], page["title"])
    if plan["page"] != "unchanged":
        groups = [{"name": group, "weight": index + 1,
                   "monitorList": [{"id": ids[name], "sendUrl": False} for name in names]}
                  for index, (group, names) in enumerate(page["groups"].items())]
        client.save_status_page(page["slug"], title=page["title"],
                                description=page["description"], published=True,
                                publicGroupList=groups)
    # Remove obsolete page references before pruning monitors.
    for item in plan["monitors"]:
        if item["action"] == "prune":
            client.delete_monitor(item["id"])
    return plan


def plan_incident(slug, *, post=False, clear=False, title=None, content=None, style="info"):
    """Validate and describe one incident operation without importing the client."""
    if post == clear:
        raise ValueError("Choose exactly one incident operation")
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", slug):
        raise ValueError("Invalid status page slug")
    if style not in ("info", "warning", "danger", "primary", "light", "dark"):
        raise ValueError("Invalid incident style")
    if post and (not title or not title.strip() or not content or not content.strip()):
        raise ValueError("--incident-post requires --incident-title and --incident-content")
    if clear and (title is not None or content is not None):
        raise ValueError("Incident title/content require --incident-post")
    return {"action": "post" if post else "clear", "slug": slug,
            **({"title": title, "content": content, "style": style} if post else {})}


def reconcile_incident(client, plan, *, dry_run=False, output=print):
    if dry_run:
        output(f"would {plan['action']} incident on {plan['slug']}")
        if plan["action"] == "post":
            output(f"title: {plan['title']}\ncontent: {plan['content']}\nstyle: {plan['style']}")
        return plan
    if plan["action"] == "post":
        client.post_incident(plan["slug"], title=plan["title"], content=plan["content"], style=plan["style"])
    else:
        client.unpin_incident(plan["slug"])
    return plan


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--inventory", type=Path)
    parser.add_argument("--environments", type=Path, default=Path(__file__).resolve().parents[1] / "environments.tsv")
    parser.add_argument("--url", default="http://127.0.0.1:3005")
    parser.add_argument("--slug", default="rpg-status")
    parser.add_argument("--title", default="RPG service status")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--offline", action="store_true")
    parser.add_argument("--prune", action="store_true")
    incident_group = parser.add_mutually_exclusive_group()
    incident_group.add_argument("--incident-post", action="store_true")
    incident_group.add_argument("--incident-clear", action="store_true")
    parser.add_argument("--incident-title")
    parser.add_argument("--incident-content")
    parser.add_argument("--incident-style", choices=("info", "warning", "danger", "primary", "light", "dark"), default="info")
    args = parser.parse_args(argv)
    try:
        incident = args.incident_post or args.incident_clear
        if incident:
            incident_plan = plan_incident(args.slug, post=args.incident_post, clear=args.incident_clear,
                                          title=args.incident_title, content=args.incident_content,
                                          style=args.incident_style)
            if args.prune:
                raise ValueError("--prune cannot be used with incident operations")
        elif args.incident_title is not None or args.incident_content is not None:
            raise ValueError("Incident title/content require --incident-post")
        elif args.inventory is None:
            raise ValueError("--inventory is required")
        if args.offline and not args.dry_run:
            raise ValueError("--offline requires --dry-run")
        desired = None if incident else build_desired(parse_inventory(args.inventory), parse_environments(args.environments),
                                                      args.slug, args.title)
        if args.offline and incident:
            reconcile_incident(None, incident_plan, dry_run=True)
            return 0
        if args.offline and desired is not None:
            reconcile(None, desired, dry_run=True, offline=True, prune=args.prune)
            return 0
        username, password = os.environ.get("KUMA_USERNAME"), os.environ.get("KUMA_PASSWORD")
        if not username or not password:
            raise ValueError("Live connection requires KUMA_USERNAME and KUMA_PASSWORD")
        valid_url(args.url)
    except (ValueError, OSError) as error:
        # Validation messages contain no inventory values or credentials.
        print(f"Invalid configuration: {error if isinstance(error, ValueError) else 'cannot read input file'}", file=sys.stderr)
        return 2
    try:
        from uptime_kuma_api import UptimeKumaApi
        with UptimeKumaApi(args.url) as client:
            client.login(username, password)
            if incident:
                reconcile_incident(client, incident_plan, dry_run=args.dry_run)
            else:
                reconcile(client, desired, dry_run=args.dry_run, prune=args.prune)
    except Exception:
        # Third-party exceptions can contain request payloads, URLs or passwords.
        print("Kuma provisioning failed; check connectivity, credentials, version and name/tag conflicts.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
