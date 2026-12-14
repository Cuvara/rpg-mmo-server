"""Offline contracts for the opt-in manual-stack CD job and installed wrapper.

No network or real git/docker/VM calls: the shell harness provides all host
fixtures. Run with the other backend/deploy/tests in the verification session.
"""

import os
import pathlib
import re
import subprocess
import tempfile
import unittest

import yaml

from test_cd_deploy import BASH, CD, DEPLOY, posix


def workflow():
    return yaml.safe_load(CD.read_text(encoding="utf-8"))


def enabled(condition, overrides=None):
    """Evaluate the comparison chain; reject a clause we do not understand."""
    values = {
        "needs.resolve.outputs.environment": "test-cloud",
        "needs.resolve.outputs.deploy_enabled": "true",
        "github.ref": "refs/heads/develop",
        "vars.META_DEPLOY_ENABLED": "true",
        "needs.deploy-hold.outputs.held": "false",
        "needs.deploy.result": "success",
        "needs.post-deploy-smoke.result": "success",
    }
    values.update(overrides or {})
    outcomes = []
    for clause in condition.split("&&"):
        match = re.fullmatch(r"([\w.-]+)\s*(==|!=)\s*'([^']*)'", clause.strip())
        if not match or match[1] not in values:
            raise AssertionError(f"unmodelled job gate: {clause!r}")
        equal = values[match[1]] == match[3]
        outcomes.append(equal if match[2] == "==" else not equal)
    return all(outcomes)


class MetaJobContracts(unittest.TestCase):
    def setUp(self):
        self.jobs = workflow()["jobs"]
        self.job = self.jobs["deploy-meta"]

    def test_workflow_cannot_cancel_a_meta_enabled_develop_run(self):
        # Workflow cancellation happens outside the job graph. Both a new push
        # and a manual develop dispatch must let the active meta deploy finish.
        expression = workflow()["concurrency"]["cancel-in-progress"]
        match = re.fullmatch(r"\$\{\{\s*!\((.*?)\)\s*\}\}", expression)
        self.assertIsNotNone(match, expression)
        self.assertEqual(match[1], "vars.META_DEPLOY_ENABLED == 'true' && "
                         "github.ref == 'refs/heads/develop'")
        for event in ("push", "workflow_dispatch"):
            for meta, ref, expected_cancel in (
                ("true", "refs/heads/develop", False),
                ("false", "refs/heads/develop", True),
                ("", "refs/heads/develop", True),
                ("true", "refs/heads/staging", True),
                ("true", "refs/heads/release-1", True),
            ):
                with self.subTest(event=event, meta=meta, ref=ref):
                    self.assertEqual(not enabled(match[1], {
                        "vars.META_DEPLOY_ENABLED": meta,
                        "github.ref": ref,
                        "github.event_name": event,
                    }), expected_cancel)

    def test_requires_green_test_cloud_deploy_and_smoke_in_this_run(self):
        self.assertEqual(set(self.job["needs"]),
                         {"resolve", "deploy-hold", "deploy", "post-deploy-smoke"})
        self.assertTrue(enabled(self.job["if"]))
        for result in ("failure", "cancelled", "skipped", ""):
            for dependency in ("deploy", "post-deploy-smoke"):
                with self.subTest(dependency=dependency, result=result):
                    self.assertFalse(enabled(self.job["if"], {f"needs.{dependency}.result": result}))

    def test_repository_gate_is_off_unless_exactly_true(self):
        for value in ("", "false", "TRUE", "1"):
            with self.subTest(value=value):
                self.assertFalse(enabled(self.job["if"], {"vars.META_DEPLOY_ENABLED": value}))

    def test_only_enabled_test_cloud_from_develop_can_run(self):
        for key, value in (
            ("needs.resolve.outputs.environment", "dev"),
            ("needs.resolve.outputs.environment", "staging"),
            ("needs.resolve.outputs.environment", "production"),
            ("needs.resolve.outputs.deploy_enabled", "false"),
            ("github.ref", "refs/heads/staging"),
            ("github.ref", "refs/tags/develop"),
            ("needs.deploy-hold.outputs.held", "true"),
        ):
            with self.subTest(key=key, value=value):
                self.assertFalse(enabled(self.job["if"], {key: value}))

    def test_uses_the_same_single_test_cloud_runner_and_environment(self):
        self.assertEqual(self.job["runs-on"], "${{ fromJSON(needs.resolve.outputs.runner_labels) }}")
        self.assertEqual(self.job["environment"], "test-cloud")
        # Needs imposes ordering even if the owner later adds another runner.
        self.assertIn("deploy", self.jobs["post-deploy-smoke"]["needs"])
        self.assertIn("post-deploy-smoke", self.job["needs"])

    def test_sparse_checkout_stays_out_of_the_shared_workspace_root(self):
        checkout = self.job["steps"][0]
        self.assertEqual(checkout["uses"], "actions/checkout@v4")
        self.assertEqual(checkout["with"]["path"], "meta-deploy-src")
        self.assertEqual(checkout["with"]["sparse-checkout"], "backend/deploy/deploy-hold.sh")
        self.assertFalse(checkout["with"]["sparse-checkout-cone-mode"])

    def test_hold_is_rechecked_after_environment_approval_before_wrapper(self):
        hold, deploy = self.job["steps"][1:]
        self.assertEqual(hold["id"], "hold")
        self.assertEqual(hold["env"]["DEPLOY_HOLD_FILE"], "${{ vars.DEPLOY_HOLD_FILE }}")
        self.assertEqual(hold["run"], "bash meta-deploy-src/backend/deploy/deploy-hold.sh")
        self.assertEqual(deploy["if"], "steps.hold.outputs.held == 'false'")
        self.assertIn("steps.deploy.outputs.held", self.job["outputs"]["held"])
        self.assertIn("steps.hold.outputs.held", self.job["outputs"]["held"])

    def test_wrapper_gets_exact_built_sha_and_expected_directory_and_hold(self):
        deploy = self.job["steps"][2]
        self.assertEqual(deploy["env"]["META_COMMIT"], "${{ github.sha }}")
        self.assertEqual(deploy["env"]["META_DEPLOY_DIR"],
                         "${{ vars.META_DEPLOY_DIR || '/home/ubuntu/rpg-mmo-server' }}")
        self.assertEqual(deploy["env"]["DEPLOY_HOLD_FILE"], "${{ vars.DEPLOY_HOLD_FILE }}")
        self.assertIn("sudo -n -H -u ubuntu /usr/local/sbin/rpg-meta-deploy", deploy["run"])
        self.assertIn('"$META_COMMIT" "$META_DEPLOY_DIR" "${DEPLOY_HOLD_FILE:-$HOME/deploy-hold}"', deploy["run"])
        self.assertIn("75)", deploy["run"])
        self.assertIn("held=true", deploy["run"])
        self.assertIn('exit "$rc"', deploy["run"])
        self.assertNotIn("actions/download-artifact", yaml.safe_dump(self.job))
        self.assertNotIn("rm -rf", yaml.safe_dump(self.job))

    def test_summary_and_alert_wait_for_and_report_meta_result(self):
        for name in ("summary", "alert"):
            with self.subTest(job=name):
                self.assertIn("deploy-meta", self.jobs[name]["needs"])
                self.assertIn("always()", self.jobs[name]["if"])
        summary = self.jobs["summary"]["steps"][0]
        self.assertIn("needs.deploy-meta.result", summary["run"])
        self.assertEqual(summary["env"]["META_HELD"], "${{ needs.deploy-meta.outputs.held }}")
        alert = self.jobs["alert"]["steps"][-1]
        self.assertEqual(alert["env"]["META_RESULT"], "${{ needs.deploy-meta.result }}")
        self.assertEqual(alert["env"]["META_HELD"], "${{ needs.deploy-meta.outputs.held }}")

    def test_bundle_and_generated_env_include_internal_port_policy(self):
        bundle = next(s["run"] for s in self.jobs["bundle"]["steps"] if s.get("name") == "Stage deployment bundle")
        self.assertIn("cp backend/deploy/internal-ports.sh dist/deploy/", bundle)
        self.assertIn("deploy/internal-ports.sh \\", bundle)
        steps = self.jobs["deploy"]["steps"]
        self.assertTrue(any("install -m 0644 dist/deploy/internal-ports.sh" in s.get("run", "") for s in steps))
        writer = next(s for s in steps if s.get("name") == "Write environment file")
        self.assertEqual(writer["env"]["BIND_INTERNAL"], "${{ vars.BIND_INTERNAL || '127.0.0.1' }}")
        self.assertEqual(writer["env"]["INTERNAL_BIND_ALLOW"], "${{ vars.INTERNAL_BIND_ALLOW }}")
        self.assertEqual(writer["env"]["GAMESERVER_CONTENT_BIND"], "${{ vars.GAMESERVER_CONTENT_BIND || '' }}")
        self.assertIn('echo "BIND_INTERNAL=${BIND_INTERNAL}"', writer["run"])
        self.assertIn('echo "INTERNAL_BIND_ALLOW=${INTERNAL_BIND_ALLOW}"', writer["run"])
        self.assertIn('echo "GAMESERVER_CONTENT_BIND=${GAMESERVER_CONTENT_BIND}"', writer["run"])
        self.assertEqual(writer["env"]["GRAFANA_BIND"],
                         "${{ vars.GRAFANA_BIND || vars.BIND_INTERNAL || '127.0.0.1' }}")


@unittest.skipUnless(BASH, "bash is not available")
class MetaHostTests(unittest.TestCase):
    def test_host_wrapper_against_fake_git_and_docker(self):
        proc = subprocess.run([BASH, posix(DEPLOY / "tests" / "meta_deploy_test.sh")],
                              capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("RESULT=PASS (25 cases)", proc.stdout)

    def test_alert_classifies_failure_and_preserves_issue_on_hold_or_cancel(self):
        code = workflow()["jobs"]["alert"]["steps"][-1]["run"]
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            scripts = root / ".github" / "scripts"
            scripts.mkdir(parents=True)
            (scripts / "cd-red-alert.sh").write_text(
                'printf "ALERT_DEPLOY=%s\\n" "$DEPLOY_RESULT"\n', encoding="utf-8", newline="\n")
            for result, held, expected in (
                ("success", "false", "success"),
                ("skipped", "", "success"),
                ("failure", "", "failure"),
                ("success", "true", None),
                ("cancelled", "", None),
            ):
                with self.subTest(result=result, held=held):
                    env = dict(os.environ, DEPLOY_RESULT="success", SMOKE_RESULT="success",
                               META_RESULT=result, META_HELD=held)
                    proc = subprocess.run([BASH, "-c", code], cwd=root, env=env,
                                          capture_output=True, text=True)
                    self.assertEqual(proc.returncode, 0, proc.stderr)
                    if expected is None:
                        self.assertNotIn("ALERT_DEPLOY=", proc.stdout)
                    else:
                        self.assertIn(f"ALERT_DEPLOY={expected}", proc.stdout)


if __name__ == "__main__":
    unittest.main()
