"""Offline contracts for stack identity, Source URLs and optional map discovery."""

import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

import yaml

DEPLOY = Path(__file__).resolve().parent.parent
ROOT = DEPLOY.parent.parent
SCRIPT = DEPLOY / "monitoring/run-prometheus.sh"


def load(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


class MonitoringConfigTests(unittest.TestCase):
    def test_external_label_and_compose_startup_contract(self):
        config = load(DEPLOY / "monitoring/prometheus.yaml")
        self.assertEqual(config["global"]["external_labels"]["env"], "${PROMETHEUS_ENV}")
        service = load(DEPLOY / "docker-compose.yml")["services"]["lgtm"]
        self.assertIn("./monitoring/run-prometheus.sh:/otel-lgtm/run-prometheus.sh:ro",
                      service["volumes"])
        self.assertEqual(service["environment"]["PROMETHEUS_ENV"],
                         "${PROMETHEUS_ENV:-${COMPOSE_PROJECT_NAME:-dev}}")
        self.assertEqual(service["environment"]["PROMETHEUS_EXTERNAL_URL"],
                         "${PROMETHEUS_EXTERNAL_URL:-}")
        override = load(DEPLOY / "docker-compose.override.yml")
        self.assertIn("gameserver-data", service["networks"])
        self.assertIn("gameserver-data",
                      override["services"]["gameserver-dotnet-map02"]["networks"])

    def test_lgtm_healthcheck_requires_grafana_and_prometheus(self):
        check = load(DEPLOY / "docker-compose.yml")["services"]["lgtm"]["healthcheck"]
        self.assertEqual(check["interval"], "10s")
        self.assertEqual(check["timeout"], "5s")
        self.assertEqual(check["retries"], 12)
        self.assertEqual(check["start_period"], "30s")
        test = check["test"]
        self.assertEqual(test[0], "CMD-SHELL")
        self.assertEqual(len(test), 2)
        command = test[1]
        grafana = "curl -fsS http://localhost:3000/api/health"
        prometheus = "curl -fsS http://localhost:9090/-/ready"
        self.assertIn(grafana, command)
        self.assertIn(prometheus, command)
        self.assertNotIn("wget", command)
        # Probes are joined with && so either failure fails the check.
        self.assertRegex(command, r"3000/api/health[^&|;]*&&\s*curl[^|;]*9090/-/ready")
        self.assertNotIn(";", command)

    def test_lgtm_healthcheck_exit_status_follows_each_probe(self):
        sh = shutil.which("sh")
        if os.name == "nt":
            sh = next((str(p) for p in (
                Path(r"C:\Program Files\Git\usr\bin\sh.exe"),
                Path(r"C:\Program Files\Git\bin\sh.exe"),
            ) if p.is_file()), None)
        if not sh:
            self.skipTest("POSIX sh unavailable")
        command = load(DEPLOY / "docker-compose.yml")["services"]["lgtm"]["healthcheck"]["test"][1]
        cases = (("none", 0), ("3000", 1), ("9090", 1), ("both", 1))
        with tempfile.TemporaryDirectory() as directory:
            shim = Path(directory)
            # The fake curl exits 22 when the URL contains the chosen port marker.
            (shim / "curl").write_text(
                '#!/bin/sh\n'
                'for a in "$@"; do\n'
                '  case "$a" in\n'
                '    *:3000/*) case ",$FAIL," in *,3000,*|*,both,*) exit 22;; esac;;\n'
                '    *:9090/*) case ",$FAIL," in *,9090,*|*,both,*) exit 22;; esac;;\n'
                '  esac\n'
                'done\n'
                'exit 0\n', encoding="utf-8", newline="\n")
            (shim / "curl").chmod(0o755)
            for fail, expected in cases:
                with self.subTest(fail=fail):
                    env = dict(os.environ, FAIL=fail,
                               PATH=str(shim) + os.pathsep + os.environ.get("PATH", ""))
                    result = subprocess.run([sh, "-c", command], env=env,
                                            capture_output=True, text=True, timeout=15)
                    self.assertEqual(result.returncode != 0, bool(expected),
                                     result.stdout + result.stderr)

    def test_map02_is_discovered_without_a_static_target(self):
        config = load(DEPLOY / "monitoring/prometheus.yaml")
        job = next(j for j in config["scrape_configs"] if j["job_name"] == "gameserver-map02")
        self.assertNotIn("static_configs", job)
        self.assertEqual(job["dns_sd_configs"], [{
            "names": ["gameserver-dotnet-map02"], "type": "A", "port": 9101,
            "refresh_interval": "30s",
        }])
        self.assertEqual(job["metric_name_escaping_scheme"], "underscores")
        self.assertTrue(job["honor_labels"])
        self.assertIn({"target_label": "service", "replacement": "gameserver"},
                      job["relabel_configs"])

    def test_container_target_warning_keeps_all_down_and_map_metric_rules(self):
        rules = {r["alert"]: r for g in load(DEPLOY / "monitoring/alerts.yaml")["groups"]
                 for r in g["rules"]}
        rule = rules["GameServerMapTargetDown"]
        self.assertEqual(rule["expr"],
                         'up{service="gameserver", tenant="", job=~"gameserver-container|gameserver-map02"} == 0')
        self.assertEqual(rule["for"], "2m")
        self.assertEqual(rule["labels"]["severity"], "warning")
        self.assertIn("$labels.instance", rule["annotations"]["summary"])
        self.assertEqual(rules["GameServerTargetDown"]["expr"],
                         'max(up{service="gameserver", tenant=""}) == 0')
        for name in ("GameServerTickOverrun", "NakamaRewardsNotLanding", "NakamaRewardPathSilent"):
            self.assertIn("sum by (game, map_id)", rules[name]["expr"])
            self.assertNotIn("job=", rules[name]["expr"])

    def test_cd_generates_identity_and_url_from_environment_variables(self):
        workflow = load(ROOT / ".github/workflows/cd.yml")
        steps = [step for job in workflow["jobs"].values() for step in job.get("steps", [])]
        step = next(s for s in steps if 'echo "PROMETHEUS_PORT=' in s.get("run", ""))
        self.assertEqual(step["env"]["PROMETHEUS_ENV"],
                         "${{ vars.PROMETHEUS_ENV || vars.COMPOSE_PROJECT_NAME || 'rpg-mmo-meta' }}")
        self.assertEqual(step["env"]["PROMETHEUS_EXTERNAL_URL"], "${{ vars.PROMETHEUS_EXTERNAL_URL }}")
        script = step["run"]
        for key, variable in (("PROMETHEUS_ENV", "prometheus_env"),
                              ("PROMETHEUS_EXTERNAL_URL", "prometheus_external_url")):
            self.assertIn(f'echo "{key}=${{{variable}}}"', script)
            self.assertIn(f'{variable}=$(trim_ends "${{{key}:-}}")', script)
        self.assertIn("must be single-line values", script)
        self.assertIn("*$'\\n'*", script)
        self.assertIn("*$'\\r'*", script)

    def test_cd_restores_startup_execute_permission_after_bundle_copy(self):
        workflow = load(ROOT / ".github/workflows/cd.yml")
        steps = workflow["jobs"]["deploy"]["steps"]
        script = next(s["run"] for s in steps
                      if s.get("name") == "Sync bundle into the deploy directory")
        copy = 'cp -r "dist/deploy/$d" "$RPG_DEPLOY_DIR/deploy/$d"'
        readable = 'chmod -R a+rX "$RPG_DEPLOY_DIR/deploy/$d"'
        executable = 'chmod 0755 "$RPG_DEPLOY_DIR/deploy/monitoring/run-prometheus.sh"'
        self.assertIn(copy, script)
        self.assertIn(readable, script)
        self.assertIn(executable, script)
        self.assertLess(script.index(copy), script.index(readable))
        self.assertLess(script.index(readable), script.index(executable))

    def test_startup_preserves_stock_flags_and_only_adds_url_when_set(self):
        bash = shutil.which("bash")
        if os.name == "nt":
            # WindowsApps bash is a WSL launcher, not a local POSIX shell.
            bash = next((str(p) for p in (
                Path(r"C:\Program Files\Git\bin\bash.exe"),
                Path(r"C:\Program Files\Git\usr\bin\bash.exe"),
            ) if p.is_file()), None)
        if not bash:
            self.skipTest("bash unavailable")
        # Use an argument-capturing stub in logging.sh, so neither Prometheus nor
        # executable permission tricks are needed to inspect the actual argv.
        with tempfile.TemporaryDirectory() as directory:
            temp = Path(directory)
            shutil.copyfile(SCRIPT, temp / "run-prometheus.sh")
            (temp / "logging.sh").write_text(
                'run_with_logging() { shift 2; printf "%s\\0" "$@" > argv; }\n',
                encoding="utf-8")
            stock = ["./prometheus/prometheus", "--web.enable-remote-write-receiver",
                     "--web.enable-otlp-receiver", "--enable-feature=exemplar-storage",
                     "--enable-feature=native-histograms", "--storage.tsdb.path=/data/prometheus",
                     "--storage.tsdb.retention.time=15d", "--storage.tsdb.retention.size=20GB",
                     "--config.file=./prometheus.yaml"]
            for url in (None, "", "https://monitor.example/prometheus?a=one two&b=three"):
                with self.subTest(url=url):
                    env = dict(os.environ, PROMETHEUS_VERSION="test")
                    env.pop("PROMETHEUS_EXTERNAL_URL", None)
                    env.pop("PROMETHEUS_RETENTION_TIME", None)
                    env.pop("PROMETHEUS_RETENTION_SIZE", None)
                    if url is not None:
                        env["PROMETHEUS_EXTERNAL_URL"] = url
                    result = subprocess.run([bash, "run-prometheus.sh"], cwd=temp,
                                            env=env, capture_output=True, text=True, timeout=15)
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    args = (temp / "argv").read_bytes().decode().split("\0")[:-1]
                    expected = stock + ([f"--web.external-url={url}", "--web.route-prefix=/"] if url else [])
                    self.assertEqual(args, expected)

            # Retention overrides reach argv, replacing only their own flag.
            with self.subTest(retention="override"):
                env = dict(os.environ, PROMETHEUS_VERSION="test",
                           PROMETHEUS_RETENTION_TIME="30d", PROMETHEUS_RETENTION_SIZE="50GB")
                env.pop("PROMETHEUS_EXTERNAL_URL", None)
                result = subprocess.run([bash, "run-prometheus.sh"], cwd=temp,
                                        env=env, capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                args = (temp / "argv").read_bytes().decode().split("\0")[:-1]
                expected = [a.replace("retention.time=15d", "retention.time=30d")
                             .replace("retention.size=20GB", "retention.size=50GB") for a in stock]
                self.assertEqual(args, expected)

    def test_tenant_watch_survives_transient_errors(self):
        # A failed automatic restart is never retried by dockerd, so the script
        # must not exit in loop mode: every exit belongs to the ONCE path.
        compose = load(DEPLOY / "docker-compose.yml")
        self.assertIn(compose["services"]["tenant-watch"]["restart"], ("unless-stopped", "always"))
        lines = (DEPLOY / "monitoring/tenant-watch.sh").read_text(encoding="utf-8").splitlines()
        exits = [l for l in lines if re.search(r"\bexit\b", l) and not l.lstrip().startswith("#")]
        self.assertTrue(exits)
        for line in exits:
            self.assertIn("TENANT_WATCH_ONCE", line, line)

    def test_tenant_watch_mounts_both_trees_read_only(self):
        # The operator tree (/watch) and the control plane runner tree
        # (/watch-platform): the runner writes <id>.targets and <id>.json into
        # its own tenant/watch, which a mount of the operator tree alone misses.
        services = load(DEPLOY / "docker-compose.yml")["services"]
        for name in ("tenant-watch", "tenant-scrape"):
            volumes = [str(v) for v in services[name]["volumes"]]
            self.assertIn("${TENANT_WATCH_DIR:-./tenant/watch}:/watch:ro", volumes, name)
            # The relative default keeps a host without the variable on its own tree.
            self.assertIn("${TENANT_PLATFORM_DIR:-.}/tenant/watch:/watch-platform:ro", volumes, name)
            self.assertEqual([v for v in volumes if "/watch-platform" in v and not v.endswith(":ro")], [], name)

    def test_tenant_scrape_file_sd_lists_both_trees(self):
        config = load(DEPLOY / "monitoring/prometheus-tenant.yaml")
        job = next(j for j in config["scrape_configs"] if j["job_name"] == "tenant")
        files = [f for sd in job["file_sd_configs"] for f in sd["files"]]
        self.assertEqual(files, ["/watch/*.json", "/watch-platform/*.json"])

    def test_tenant_platform_dir_documented(self):
        env = (DEPLOY / ".env.example").read_text(encoding="utf-8")
        self.assertRegex(env, r"(?m)^# TENANT_PLATFORM_DIR=$")


if __name__ == "__main__":
    unittest.main()
