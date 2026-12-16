"""Offline contract tests; no Kuma client installation or external service needed."""
import copy
import importlib.util
import ipaddress
from pathlib import Path
import re
import types
import tempfile
import unittest
from unittest.mock import patch

DEPLOY = Path(__file__).resolve().parents[1]
STATUS = DEPLOY / "status"
spec = importlib.util.spec_from_file_location("status_provisioner", STATUS / "provision.py")
provision = importlib.util.module_from_spec(spec)
spec.loader.exec_module(provision)


class FakeClient:
    def __init__(self):
        self.monitors = []
        self.pages = {}
        self.tags = []
        self.writes = []

    def get_monitors(self):
        return copy.deepcopy(self.monitors)

    def get_status_pages(self):
        return list(copy.deepcopy(self.pages).values())

    def get_status_page(self, slug):
        return copy.deepcopy(self.pages[slug])

    def get_tags(self):
        return copy.deepcopy(self.tags)

    def add_tag(self, **kwargs):
        self.writes.append("tag")
        tag = {"id": len(self.tags) + 1, **kwargs}
        self.tags.append(tag)
        return tag

    def add_monitor(self, **kwargs):
        self.writes.append("create monitor")
        monitor_id = max([m["id"] for m in self.monitors], default=0) + 1
        self.monitors.append({"id": monitor_id, "tags": [], "active": True, **copy.deepcopy(kwargs)})
        return {"monitorID": monitor_id}

    def add_monitor_tag(self, tag_id, monitor_id, value):
        self.writes.append("monitor tag")
        tag = next(t for t in self.tags if t["id"] == tag_id)
        next(m for m in self.monitors if m["id"] == monitor_id)["tags"].append({**tag, "value": value})

    def edit_monitor(self, monitor_id, **kwargs):
        self.writes.append("update monitor")
        next(m for m in self.monitors if m["id"] == monitor_id).update(copy.deepcopy(kwargs))

    def pause_monitor(self, monitor_id):
        self.writes.append(("pause", monitor_id))
        next(m for m in self.monitors if m["id"] == monitor_id)["active"] = False

    def resume_monitor(self, monitor_id):
        self.writes.append(("resume", monitor_id))
        next(m for m in self.monitors if m["id"] == monitor_id)["active"] = True

    def post_incident(self, slug, **kwargs):
        self.writes.append(("post incident", slug, kwargs))

    def unpin_incident(self, slug):
        self.writes.append(("clear incident", slug))

    def add_status_page(self, slug, title):
        self.writes.append("create page")
        self.pages[slug] = {"id": 1, "slug": slug, "title": title}

    def save_status_page(self, slug, **kwargs):
        self.writes.append("save page")
        self.pages[slug].update(copy.deepcopy(kwargs))

    def delete_monitor(self, monitor_id):
        self.writes.append("delete monitor")
        self.monitors = [m for m in self.monitors if m["id"] != monitor_id]


class ProvisionerTests(unittest.TestCase):
    def setUp(self):
        self.rows = provision.parse_inventory(STATUS / "hosts.example.tsv")
        self.environments = provision.parse_environments(DEPLOY / "environments.tsv")
        self.desired = provision.build_desired(self.rows, self.environments)

    def inventory(self, text):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "inventory.tsv"
            path.write_text(text, encoding="utf-8")
            return provision.parse_inventory(path)

    def apply(self, client, **kwargs):
        return provision.reconcile(client, self.desired, output=lambda _: None, **kwargs)

    def test_example_inventory_and_comments(self):
        self.assertEqual(len(self.rows), 4)
        rows = self.inventory("# local inventory\ngroup\tname\ttype\ttarget\tport\n"
                              "Hosts\tGateway\tport\t203.0.113.10\t8000\n")
        self.assertEqual(rows[0]["type"], "port")

    def test_inventory_validation(self):
        header = "group\tname\ttype\ttarget\tport\tkeyword\tenvironment\n"
        invalid = [
            "Other\tBad\tport\thost.example.com\t8000\t\t\n",
            "Hosts\tBad\tport\thost.example.com\t0\t\t\n",
            "Hosts\tBad\tport\thost.example.com\t65536\t\t\n",
            "Hosts\tBad\tping\thost.example.com\t\t\t\n",
            "Hosts\tBad\tport\thttps://host.example.com\t8000\t\t\n",
            "Portal\tBad\thttp\tftp://studio.example.com\t\t\t\n",
            "Portal\tBad\thttp\thttps://user:secret@studio.example.com\t\t\t\n",
            "Portal\tBad\thttp\thttps://studio.example.com/?token=secret\t\t\t\n",
            "Portal\tBad\thttp\thttps://studio.example.com/\t443\t\t\n",
            "Portal\tBad\tkeyword\thttps://studio.example.com/\t\t\t\n",
            "Hosts\tBad\tport\thost.example.com\t8000\t\tdev\n",
            "Hosts\t\tport\thost.example.com\t8000\t\t\n",
        ]
        for row in invalid:
            with self.subTest(row=row), self.assertRaises(ValueError):
                self.inventory(header + row)

    def test_duplicate_and_malformed_inventory(self):
        for text in ["name\nMissing columns\n", "group\tname\ttype\ttarget\tport\n",
                     "group\tname\ttype\ttarget\tport\nHosts\tshort\n",
                     "group\tname\ttype\ttarget\tport\nHosts\tx\tport\thost.example.com\t8000\n"
                     "Hosts\tx\tport\thost.example.com\t8010\n"]:
            with self.subTest(text=text), self.assertRaises(ValueError):
                self.inventory(text)

    def test_environment_derivation(self):
        monitors = self.desired["monitors"]
        self.assertEqual(monitors["Cloud test gateway"]["port"], 8030)
        self.assertEqual(monitors["Cloud test Nakama"]["url"], "http://203.0.113.10:7380/healthcheck")
        self.assertEqual(monitors["Dedicated test gateway"]["port"], 8000)
        self.assertEqual(monitors["Dedicated test Nakama"]["url"], "http://198.51.100.10:7350/healthcheck")

    def test_environment_validation(self):
        for rows in ["dev\t8000,7350\n", "dev\t0,1,2,3,4,5,6,7,8\n",
                     "dev\t8000,1,2,3,4,5,6,7,7350\ndev\t8001,1,2,3,4,5,6,7,7351\n"]:
            with tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / "environments.tsv"
                path.write_text("environment\tports\n" + rows, encoding="utf-8")
                with self.subTest(rows=rows), self.assertRaises(ValueError):
                    provision.parse_environments(path)

    def test_optional_inventory_columns_defaults_and_validation(self):
        header = "group\tname\ttype\ttarget\tport"
        row = "Hosts\tGateway\tport\thost.example.com\t8000"
        basic = self.inventory(header + "\n" + row + "\n")[0]
        self.assertFalse(basic["ignore_tls"])
        self.assertTrue(basic["active"])
        extra = "\tignore_tls\tactive\tdescription\n"
        parsed = self.inventory(header + extra + row + "\tyes\tno\tPlanned host\n")[0]
        self.assertTrue(parsed["ignore_tls"])
        self.assertFalse(parsed["active"])
        self.assertEqual(parsed["description"], "Planned host")
        for values in ("true\tyes\t", "no\t0\t", "maybe\tyes\t"):
            with self.subTest(values=values), self.assertRaises(ValueError):
                self.inventory(header + extra + row + "\t" + values + "\n")

    def test_optional_fields_in_desired_and_diff(self):
        rows = copy.deepcopy(self.rows)
        rows[1].update(ignore_tls=True, active=False, description="Liveness only")
        rows[-1].update(ignore_tls=True, active=False, description="Planned host")
        desired = provision.build_desired(rows, self.environments)
        self.assertTrue(desired["monitors"]["StudioHub HTTPS"]["ignoreTls"])
        for name in ("Dedicated test gateway", "Dedicated test Nakama"):
            self.assertFalse(desired["monitors"][name]["active"])
            self.assertEqual(desired["monitors"][name]["description"], "Planned host")
        client = FakeClient()
        provision.reconcile(client, desired, output=lambda _: None)
        for key, value in (("ignoreTls", False), ("active", True), ("description", "Changed")):
            state = provision.read_current(client, "rpg-status")
            next(m for m in state["monitors"] if m["name"] == "StudioHub HTTPS")[key] = value
            plan = provision.diff(desired, state)
            self.assertEqual(next(m for m in plan["monitors"] if m["name"] == "StudioHub HTTPS")["action"], "update")

    def test_paused_monitors_idempotent_pause_and_resume(self):
        client = FakeClient()
        self.apply(client)
        control = next(m for m in client.monitors if m["name"] == "Control plane health")
        self.assertFalse(control["active"])
        self.assertIn(("pause", control["id"]), client.writes)
        client.writes.clear()
        self.apply(client)
        self.assertEqual(client.writes, [])
        self.desired["monitors"][control["name"]]["active"] = True
        self.apply(client)
        self.assertIn(("resume", control["id"]), client.writes)
        self.assertTrue(control["active"])
        client.writes.clear()
        self.apply(client)
        self.assertEqual(client.writes, [])
        self.desired["monitors"][control["name"]]["active"] = False
        self.apply(client)
        self.assertIn(("pause", control["id"]), client.writes)

    def test_incident_plan_validation(self):
        for kwargs in ({}, {"post": True, "clear": True}, {"post": True},
                       {"post": True, "title": "T", "content": " "},
                       {"clear": True, "style": "bad"}, {"clear": True, "title": "T"}):
            with self.subTest(kwargs=kwargs), self.assertRaises(ValueError):
                provision.plan_incident("rpg-status", **kwargs)

    def test_incident_dry_run_no_writes(self):
        client = FakeClient()
        lines = []
        for kwargs in ({"post": True, "title": "Title", "content": "Content", "style": "danger"},
                       {"clear": True}):
            plan = provision.plan_incident("rpg-status", **kwargs)
            provision.reconcile_incident(client, plan, dry_run=True, output=lines.append)
        self.assertEqual(client.writes, [])
        self.assertTrue(any("Content" in line for line in lines))

    def test_incident_post_and_clear_expected_arguments(self):
        client = FakeClient()
        plan = provision.plan_incident("custom-page", post=True, title="Title", content="Content", style="warning")
        provision.reconcile_incident(client, plan)
        provision.reconcile_incident(client, provision.plan_incident("custom-page", clear=True))
        self.assertEqual(client.writes, [
            ("post incident", "custom-page", {"title": "Title", "content": "Content", "style": "warning"}),
            ("clear incident", "custom-page")])

    def test_incident_cli_without_inventory_and_default_url(self):
        from unittest.mock import MagicMock
        client = MagicMock()
        factory = MagicMock()
        factory.return_value.__enter__.return_value = client
        module = types.SimpleNamespace(UptimeKumaApi=factory)
        with patch.dict("sys.modules", {"uptime_kuma_api": module}), patch.dict(
                "os.environ", {"KUMA_USERNAME": "admin", "KUMA_PASSWORD": "test"}, clear=True), patch("builtins.print"):
            self.assertEqual(provision.main(["--incident-post", "--incident-title", "Title",
                                             "--incident-content", "Content", "--dry-run"]), 0)
            factory.assert_called_with("http://127.0.0.1:3005")
            client.post_incident.assert_not_called()
            self.assertEqual(provision.main(["--incident-clear"]), 0)
            client.unpin_incident.assert_called_once_with("rpg-status")
            factory.reset_mock()
            self.assertEqual(provision.main(["--incident-post", "--incident-title", "T",
                                             "--incident-content", "C", "--offline", "--dry-run"]), 0)
            factory.assert_not_called()

    def test_unknown_environment_and_derived_collision(self):
        rows = copy.deepcopy(self.rows)
        rows[-1]["environment"] = "unknown"
        with self.assertRaises(ValueError):
            provision.build_desired(rows, self.environments)
        rows = copy.deepcopy(self.rows)
        rows[0]["name"] = "Cloud test gateway"
        with self.assertRaises(ValueError):
            provision.build_desired(rows, self.environments)

    def test_groups_note_and_slug(self):
        self.assertEqual(tuple(self.desired["page"]["groups"]), provision.GROUPS)
        self.assertEqual(self.desired["page"]["description"], provision.NOTE)
        self.assertTrue(self.desired["page"]["published"])
        with self.assertRaises(ValueError):
            provision.build_desired(self.rows, self.environments, slug="../bad")
        with self.assertRaises(ValueError):
            provision.build_desired(self.rows[:2], self.environments)

    def test_keyword_and_ipv6(self):
        rows = copy.deepcopy(self.rows)
        rows[0].update(type="keyword", keyword="healthy")
        rows[-1]["target"] = "2001:db8::1"
        desired = provision.build_desired(rows, self.environments)
        self.assertEqual(desired["monitors"]["Control plane health"]["keyword"], "healthy")
        self.assertEqual(desired["monitors"]["Dedicated test Nakama"]["url"],
                         "http://[2001:db8::1]:7350/healthcheck")

    def test_diff_create_update_unchanged_prune(self):
        plan = provision.diff(self.desired, {})
        self.assertEqual([m["action"] for m in plan["monitors"]], ["create"] * 6)
        client = FakeClient()
        self.apply(client)
        client.monitors[0]["interval"] = 90
        client.monitors.append({"id": 100, "name": "Obsolete", "tags": [
            {"name": provision.TAG_NAME, "value": provision.TAG_VALUE}]})
        client.monitors.append({"id": 101, "name": "Operator monitor", "tags": []})
        state = provision.read_current(client, "rpg-status")
        default = provision.diff(self.desired, state)
        self.assertEqual(default["monitors"][0]["action"], "update")
        self.assertEqual(default["monitors"][1]["action"], "unchanged")
        self.assertNotIn("prune", [m["action"] for m in default["monitors"]])
        pruned = provision.diff(self.desired, state, prune=True)
        self.assertEqual([m["name"] for m in pruned["monitors"] if m["action"] == "prune"], ["Obsolete"])
        self.apply(client, prune=True)
        self.assertIn("Operator monitor", [m["name"] for m in client.monitors])
        self.assertNotIn("Obsolete", [m["name"] for m in client.monitors])

    def test_unmanaged_collision_and_duplicate_refuse_before_writes(self):
        for monitors in [[{"id": 1, "name": "Control plane health", "tags": []}],
                         [{"id": 1, "name": "same", "tags": []},
                          {"id": 2, "name": "same", "tags": []}]]:
            client = FakeClient()
            client.monitors = monitors
            with self.subTest(monitors=monitors), self.assertRaises(ValueError):
                self.apply(client)
            self.assertEqual(client.writes, [])

    def test_connected_dry_run_never_writes(self):
        client = FakeClient()
        self.apply(client, dry_run=True, prune=True)
        self.assertEqual(client.writes, [])
        self.apply(client)
        client.writes.clear()
        client.monitors[0]["interval"] = 120
        plan = self.apply(client, dry_run=True)
        self.assertEqual(plan["monitors"][0]["action"], "update")
        self.assertEqual(client.writes, [])

    def test_offline_never_reads_client(self):
        class NoCalls:
            def __getattr__(self, key):
                raise AssertionError("Offline mode touched client")
        self.apply(NoCalls(), dry_run=True, offline=True)
        with self.assertRaises(ValueError):
            self.apply(NoCalls(), offline=True)

    def test_second_run_is_noop_and_preserves_operator_state(self):
        client = FakeClient()
        self.apply(client)
        client.pages["rpg-status"]["incident"] = {"title": "Operator incident"}
        client.monitors[0]["notificationIDList"] = [7]
        client.writes.clear()
        plan = self.apply(client)
        self.assertEqual([m["action"] for m in plan["monitors"]], ["unchanged"] * 6)
        self.assertEqual(plan["page"], "unchanged")
        self.assertEqual(client.writes, [])
        self.assertEqual(client.pages["rpg-status"]["incident"]["title"], "Operator incident")
        self.assertEqual(client.monitors[0]["notificationIDList"], [7])

    def test_page_changes_and_url_privacy(self):
        client = FakeClient()
        self.apply(client)
        page = client.pages["rpg-status"]
        page["publicGroupList"][0]["monitorList"][0]["sendUrl"] = True
        plan = self.apply(client)
        self.assertEqual(plan["page"], "update")
        self.assertFalse(page["publicGroupList"][0]["monitorList"][0]["sendUrl"])

    def test_cli_offline_and_missing_credentials(self):
        args = ["--inventory", str(STATUS / "hosts.example.tsv")]
        with patch.dict("os.environ", {}, clear=True), patch("builtins.print"):
            self.assertEqual(provision.main(args + ["--offline", "--dry-run"]), 0)
            self.assertEqual(provision.main(args + ["--offline"]), 2)
            self.assertEqual(provision.main(args), 2)

    def test_committed_files_only_contain_documentation_ipv4(self):
        networks = [ipaddress.ip_network(network) for network in
                    ("127.0.0.0/8", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24")]
        files = [p for p in STATUS.iterdir() if p.is_file()]
        files += [Path(__file__), DEPLOY / "tests/status_provisioner_test.sh"]
        for path in files:
            for literal in re.findall(r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])",
                                      path.read_text(encoding="utf-8")):
                address = ipaddress.ip_address(literal)
                self.assertTrue(any(address in network for network in networks),
                                f"Non-documentation IPv4 in {path.name}")


if __name__ == "__main__":
    unittest.main()
