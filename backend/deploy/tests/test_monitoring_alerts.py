"""Offline contracts for the alert rules, the Prometheus scrape jobs and node-exporter.

Static reads of monitoring/alerts.yaml, monitoring/prometheus.yaml,
docker-compose.yml and .env.example. Nothing is started. `promtool check rules`
runs only when promtool is installed; otherwise that one test is skipped.
Runnable by pytest and unittest discovery.
"""

from pathlib import Path
import re
import shutil
import subprocess
import unittest

import yaml

DEPLOY = Path(__file__).resolve().parent.parent
ALERTS = DEPLOY / "monitoring" / "alerts.yaml"
PROMETHEUS = DEPLOY / "monitoring" / "prometheus.yaml"
COMPOSE = DEPLOY / "docker-compose.yml"
ENV_EXAMPLE = DEPLOY / ".env.example"

SEVERITIES = {"info", "warning", "critical"}


def load(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def rules():
    found = {}
    for group in load(ALERTS)["groups"]:
        for rule in group["rules"]:
            found[rule["alert"]] = rule
    return found


def threshold(expr):
    """The number a rule's top-level comparison uses, e.g. `> 0.8` -> 0.8."""
    matches = re.findall(r"[<>]\s*([0-9]+(?:\.[0-9]+)?)\s*$", expr.strip())
    return float(matches[-1]) if matches else None


def duration_seconds(value):
    match = re.fullmatch(r"([0-9]+)([smh])", value)
    return int(match[1]) * {"s": 1, "m": 60, "h": 3600}[match[2]]


class AlertRuleFileTests(unittest.TestCase):
    def test_every_rule_has_expr_severity_and_annotations(self):
        groups = load(ALERTS)["groups"]
        self.assertTrue(groups)
        names = []
        for group in groups:
            for rule in group["rules"]:
                with self.subTest(alert=rule.get("alert")):
                    self.assertTrue(rule.get("alert"))
                    self.assertTrue(str(rule.get("expr", "")).strip())
                    self.assertIn(rule["labels"]["severity"], SEVERITIES)
                    for key in ("summary", "description"):
                        self.assertTrue(str(rule["annotations"].get(key, "")).strip(), key)
                    names.append(rule["alert"])
        self.assertEqual(len(names), len(set(names)), "duplicate alert names")

    def test_promtool_accepts_the_rules(self):
        promtool = shutil.which("promtool")
        if not promtool:
            self.skipTest("promtool unavailable")
        result = subprocess.run([promtool, "check", "rules", str(ALERTS)],
                                capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)


class HostRuleTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rules = rules()

    def test_disk_warning_is_80_percent_for_10m(self):
        rule = self.rules["HostRootFilesystemUsageHigh"]
        self.assertEqual(rule["labels"]["severity"], "warning")
        self.assertEqual(threshold(rule["expr"]), 0.8)
        self.assertEqual(duration_seconds(rule["for"]), 600)

    def test_disk_critical_is_90_percent_with_a_short_for(self):
        rule = self.rules["HostRootFilesystemUsageCritical"]
        self.assertEqual(rule["labels"]["severity"], "critical")
        self.assertEqual(threshold(rule["expr"]), 0.9)
        self.assertLessEqual(duration_seconds(rule["for"]), 300)

    def test_disk_rules_select_the_root_mount_and_exclude_pseudo_filesystems(self):
        for name in ("HostRootFilesystemUsageHigh", "HostRootFilesystemUsageCritical"):
            expr = self.rules[name]["expr"]
            with self.subTest(alert=name):
                self.assertIn('job="node"', expr)
                self.assertIn('mountpoint="/"', expr)
                self.assertIn("node_filesystem_avail_bytes", expr)
                self.assertIn("node_filesystem_size_bytes", expr)
                self.assertRegex(expr, r'fstype!~"[^"]*tmpfs[^"]*"')
                self.assertRegex(expr, r'fstype!~"[^"]*overlay[^"]*"')

    def test_memory_available_is_under_10_percent_for_10m(self):
        rule = self.rules["HostMemoryAvailableLow"]
        self.assertIn(rule["labels"]["severity"], {"warning", "critical"})
        self.assertIn("node_memory_MemAvailable_bytes", rule["expr"])
        self.assertIn("node_memory_MemTotal_bytes", rule["expr"])
        self.assertEqual(threshold(rule["expr"]), 0.1)
        self.assertEqual(duration_seconds(rule["for"]), 600)

    def test_node_target_down_rule_exists(self):
        rule = self.rules["HostMetricsDown"]
        self.assertIn('up{job="node"}', rule["expr"])
        self.assertEqual(rule["labels"]["severity"], "warning")


class PrometheusScrapeTests(unittest.TestCase):
    def test_prometheus_parses_and_loads_the_rule_file(self):
        config = load(PROMETHEUS)
        self.assertIn("/otel-lgtm/alerts.yaml", config["rule_files"])

    def test_node_job_targets_node_exporter(self):
        jobs = {job["job_name"]: job for job in load(PROMETHEUS)["scrape_configs"]}
        self.assertIn("node", jobs)
        targets = [t for sc in jobs["node"]["static_configs"] for t in sc["targets"]]
        self.assertEqual(targets, ["node-exporter:9100"])

    def test_job_label_matches_what_the_rules_select(self):
        # The rules select job="node"; renaming the job would silence them.
        names = [job["job_name"] for job in load(PROMETHEUS)["scrape_configs"]]
        self.assertEqual(names.count("node"), 1)


class NodeExporterComposeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.service = load(COMPOSE)["services"]["node-exporter"]
        cls.env = dict(re.findall(r"^([A-Z_]+)=([^\n]*)$",
                                  ENV_EXAMPLE.read_text(encoding="utf-8"), re.M))

    def test_is_in_the_monitoring_profile_only(self):
        self.assertEqual(self.service["profiles"], ["monitoring"])

    def test_publishes_no_port_and_uses_the_default_network(self):
        self.assertNotIn("ports", self.service)
        self.assertNotIn("network_mode", self.service)
        self.assertNotIn("pid", self.service)
        self.assertNotIn("networks", self.service)
        self.assertNotIn("privileged", self.service)

    def test_image_is_pinned_by_a_versioned_default(self):
        match = re.fullmatch(r"quay\.io/prometheus/node-exporter:\$\{NODE_EXPORTER_VERSION:-(v[0-9]+\.[0-9]+\.[0-9]+)\}",
                             self.service["image"])
        self.assertIsNotNone(match, self.service["image"])
        self.assertEqual(self.env["NODE_EXPORTER_VERSION"], match[1])

    def test_has_cpu_and_memory_limits_with_env_example_defaults(self):
        limits = self.service["deploy"]["resources"]["limits"]
        for field, key in (("cpus", "NODE_EXPORTER_CPU_LIMIT"), ("memory", "NODE_EXPORTER_MEM_LIMIT")):
            with self.subTest(field=field):
                match = re.fullmatch(r"\$\{" + key + r":-([^}]+)\}", limits[field])
                self.assertIsNotNone(match, limits[field])
                self.assertEqual(self.env[key], match[1])

    def test_every_host_mount_is_read_only(self):
        volumes = self.service["volumes"]
        self.assertEqual({v.split(":")[0] for v in volumes},
                         {"/proc", "/sys", "/", "tenant-watch-textfile"})
        for volume in volumes:
            with self.subTest(volume=volume):
                self.assertIn("ro", volume.split(":")[2].split(","))

    def test_reads_the_host_through_the_mounted_paths(self):
        command = self.service["command"]
        for flag in ("--path.procfs=/host/proc", "--path.sysfs=/host/sys", "--path.rootfs=/rootfs"):
            self.assertIn(flag, command)
        self.assertTrue(any(c.startswith("--collector.filesystem.mount-points-exclude=") for c in command))


if __name__ == "__main__":
    unittest.main()
