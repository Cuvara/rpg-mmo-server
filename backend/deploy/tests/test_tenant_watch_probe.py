import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml

DEPLOY = Path(__file__).resolve().parent.parent
SCRIPT = DEPLOY / "monitoring" / "tenant-watch.sh"
COMPOSE = DEPLOY / "docker-compose.yml"


def find_shell():
    if os.name == "nt":
        candidate = Path("C:/Program Files/Git/bin/bash.exe")
        return str(candidate) if candidate.exists() else None
    return shutil.which("sh") or shutil.which("bash")


class TenantWatchStaticTests(unittest.TestCase):
    def test_node_scrape_preserves_tenant_service_labels(self):
        config = yaml.safe_load((DEPLOY / "monitoring/prometheus.yaml").read_text(encoding="utf-8"))
        node = next(job for job in config["scrape_configs"] if job["job_name"] == "node")
        self.assertIs(node.get("honor_labels"), True,
                      "tenant probe service labels must survive the node scrape for down alerts")
        self.assertEqual(node["static_configs"][0]["labels"]["service"], "host")

    def test_only_tenant_hosts_opt_in(self):
        service = yaml.safe_load(COMPOSE.read_text())["services"]["tenant-watch"]
        self.assertEqual(service["profiles"], ["tenant-watch"])

    def test_script_and_hardened_compose_contract(self):
        self.assertTrue(SCRIPT.exists())
        service = yaml.safe_load((DEPLOY / "docker-compose.yml").read_text())["services"]["tenant-watch"]
        self.assertEqual(service["network_mode"], "host")
        self.assertNotIn("ports", service)
        self.assertEqual(service["cap_drop"], ["ALL"])
        self.assertTrue(service["read_only"])
        self.assertIn("./monitoring/tenant-watch.sh:/tenant-watch.sh:ro", service["volumes"])
        self.assertTrue(any(str(v).endswith(":/watch:ro") for v in service["volumes"]))

    def test_alert_rules_and_tenant_grouping(self):
        config = yaml.safe_load((DEPLOY / "monitoring/alerts.yaml").read_text())
        group = next(g for g in config["groups"] if g["name"] == "tenant-watch")
        rules = {r["alert"]: r for r in group["rules"]}
        for name, service in (("TenantGameServerDown", "gameserver"), ("TenantGatewayDown", "gateway")):
            self.assertEqual(rules[name]["expr"], f'rpg_tenant_probe_up{{service="{service}"}} == 0')
            self.assertEqual(rules[name]["for"], "1m")
            self.assertEqual(rules[name]["labels"]["severity"], "critical")
        stale = rules["TenantWatchStale"]
        self.assertEqual(stale["expr"], "time() - rpg_tenant_watch_last_run_timestamp_seconds > 120")
        self.assertEqual(stale["for"], "1m")
        self.assertEqual(stale["labels"]["severity"], "warning")
        self.assertNotIn("$labels.tenant", str(stale["annotations"]))
        route = yaml.safe_load((DEPLOY / "monitoring/alertmanager.yml").read_text())["route"]
        self.assertIn("tenant", route["group_by"])


@unittest.skipUnless(find_shell(), "POSIX sh unavailable")
class TenantWatchProbeTests(unittest.TestCase):
    def run_probe(self, content):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); watch = root / "watch"; out = root / "out"
            watch.mkdir(); out.mkdir(); (watch / "tenant1.targets").write_text(content, newline="\n")
            bin_dir = root / "bin"; bin_dir.mkdir()
            wget = bin_dir / "wget"
            wget.write_text('#!/bin/sh\nfor arg do\n case "$arg" in *status) exit 0 ;; esac\ndone\nexit 1\n', newline="\n")
            wget.chmod(0o755)
            shutil.copyfile(SCRIPT, root / "tenant-watch.sh")
            env = dict(os.environ, TENANT_WATCH_IN="watch", TENANT_WATCH_OUT="out", TENANT_WATCH_ONCE="1")
            result = subprocess.run([find_shell(), "-c", 'export PATH="$PWD/bin:$PATH"; sh tenant-watch.sh'],
                                    cwd=root, env=env, capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertTrue((out / "tenant_watch.prom").exists(), result.stdout + result.stderr)
            return result, (out / "tenant_watch.prom").read_text()

    def test_zero_targets_writes_metrics(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = dict(os.environ, TENANT_WATCH_IN=str(Path(tmp) / "missing"), TENANT_WATCH_OUT=tmp, TENANT_WATCH_ONCE="1")
            result = subprocess.run([find_shell(), SCRIPT.as_posix()], env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0)
            self.assertIn("rpg_tenant_watch_targets 0", (Path(tmp) / "tenant_watch.prom").read_text())

    def test_live_and_dead_targets(self):
        # Stub wget makes success/failure independent of host ports or installed wget.
        result, metrics = self.run_probe("gameserver 20003 /status\ngateway 20001 /metrics\nbad 0 metrics\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('rpg_tenant_probe_up{tenant="tenant1",service="gameserver"} 1', metrics)
        self.assertIn('rpg_tenant_probe_up{tenant="tenant1",service="gateway"} 0', metrics)
        self.assertIn("rpg_tenant_watch_targets 2", metrics)
        self.assertRegex(metrics, r"rpg_tenant_watch_last_run_timestamp_seconds [0-9]+")
        self.assertIn("malformed", result.stderr)


if __name__ == "__main__":
    unittest.main()
