"""Offline workflow disk guards: PyYAML plus bash with stubbed df/docker/sudo.

Run with: python -m unittest discover -s backend/deploy/tests -p test_cd_disk_guard.py
No Docker daemon, root privileges, network, or running services are required.
"""

import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

import yaml


CD = pathlib.Path(__file__).resolve().parents[3] / ".github/workflows/cd.yml"


def find_bash():
    if os.name == "nt":
        for candidate in (r"C:\Program Files\Git\bin\bash.exe",
                          r"C:\Program Files\Git\usr\bin\bash.exe"):
            if os.path.exists(candidate):
                return candidate
        return None
    return shutil.which("bash")


BASH = find_bash()


def jobs():
    return yaml.safe_load(CD.read_text(encoding="utf-8"))["jobs"]


def step(name, job="deploy"):
    return next(s for s in jobs()[job]["steps"] if s.get("name") == name)


class WorkflowOrderTests(unittest.TestCase):
    def test_build_precedes_service_changes(self):
        steps = jobs()["deploy"]["steps"]
        names = [s.get("name") for s in steps]
        build = names.index("Build realtime images on the runner")
        stop = names.index("Stop host-mode realtime services")
        first_service_change = min(
            names.index(name) for name in (
                "Start the data tier (postgres, redis, nakama)",
                "Start / update the stack (docker compose)",
                "Deploy to Kubernetes (k8s mode)",
                "Restart realtime services (systemd, else nohup)",
            )
        )
        self.assertLess(names.index("Refuse containers mode while k8s is serving this environment"), build)
        self.assertLess(build, stop)
        self.assertLess(stop, first_service_change)
        self.assertEqual(steps[build]["if"],
                         "steps.paths.outputs.deploy_mode == 'containers' || steps.paths.outputs.deploy_mode == 'k8s'")
        self.assertEqual(steps[stop]["if"], "steps.paths.outputs.deploy_mode != 'host'")

    def test_prune_then_disk_check_follow_hold_recheck_for_all_modes(self):
        names = [s.get("name") for s in jobs()["deploy"]["steps"]]
        prune = names.index("Prune superseded CD images before the disk check")
        check = names.index("Check free disk space")
        hold = names.index("Re-check measurement hold after approval")
        self.assertEqual(hold, names.index("Assert the checkout is complete") + 1)
        self.assertEqual(prune, hold + 1)
        self.assertEqual(check, prune + 1)
        self.assertEqual(step("Prune superseded CD images before the disk check")["if"],
                         "vars.HOST_MAINT_ENABLED == 'true'")
        run = step("Prune superseded CD images before the disk check")["run"]
        self.assertEqual(run.count("sudo"), 1)
        self.assertIn("sudo -n /usr/local/sbin/rpg-host-maint prune || status=$?", run)
        self.assertLess(check, names.index("Isolation preflight (refuse to deploy onto another environment)"))
        self.assertLess(check, names.index("Sync bundle into the deploy directory"))
        self.assertLess(check, names.index("Stop host-mode realtime services"))
        self.assertNotIn("if", step("Check free disk space"))
        self.assertFalse(step("Check free disk space").get("continue-on-error", False))
        self.assertEqual(step("Check free disk space")["env"]["CD_MIN_FREE_GB"],
                         "${{ vars.CD_MIN_FREE_GB || '6' }}")

    def test_maintenance_is_optional_and_summary_handles_skips(self):
        workflow_jobs = jobs()
        maintenance = workflow_jobs["host-maintenance"]
        self.assertEqual(maintenance["needs"], ["resolve", "deploy"])
        self.assertEqual(maintenance["runs-on"], workflow_jobs["deploy"]["runs-on"])
        self.assertEqual(maintenance["timeout-minutes"], 20)
        self.assertEqual(maintenance["if"],
                         "needs.deploy.result == 'success' && needs.resolve.outputs.deploy_enabled == 'true' "
                         "&& github.ref == 'refs/heads/develop' && vars.HOST_MAINT_ENABLED == 'true'")
        self.assertFalse(any("uses" in s for s in maintenance["steps"]))
        for job in ("post-deploy-smoke", "deploy-meta"):
            self.assertNotIn("host-maintenance", workflow_jobs[job]["needs"])
        self.assertIn("host-maintenance", workflow_jobs["summary"]["needs"])
        self.assertEqual(workflow_jobs["summary"]["if"], "always()")
        self.assertIn("needs.host-maintenance.result", workflow_jobs["summary"]["steps"][0]["run"])


@unittest.skipUnless(BASH, "bash is not available")
class BashStepTests(unittest.TestCase):
    def run_step(self, script, overrides=None):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            summary = root / "summary"
            calls = root / "calls"
            # Shell functions override only these commands; no real Docker or
            # sudo can run. Paths are passed as arguments for Git Bash on Windows.
            stubs = r'''set -euo pipefail
export GITHUB_STEP_SUMMARY="$1" CALLS="$2"
df() {
  printf 'df %s\n' "$*" >> "$CALLS"
  [ "$1" = -P ] && [ "$2" = -B1 ] && [ "$3" = -- ] || return 99
  [ "${DF_STATUS:-0}" = 0 ] || return "$DF_STATUS"
  free="$FREE_BYTES"
  if [ "$4" = / ]; then free="${DOCKER_FREE_BYTES:-$FREE_BYTES}"; fi
  printf 'Filesystem 1-blocks Used Available Capacity Mounted\n'
  printf 'redacted 99999999999 0 %s 0%% /\n' "$free"
}
docker() {
  printf 'docker %s\n' "$*" >> "$CALLS"
  [ "$*" = "info --format {{.DockerRootDir}}" ] || return 99
  printf '%s\n' "$DOCKER_ROOT"
  return "${DOCKER_STATUS:-0}"
}
sudo() {
  printf 'sudo %s\n' "$*" >> "$CALLS"
  return "$SUDO_STATUS"
}
'''
            script_path = root / "step.sh"
            script_path.write_text(stubs + script, encoding="utf-8", newline="\n")
            env = dict(os.environ)
            env.update({"RPG_DEPLOY_DIR": root.as_posix(), "DEPLOY_MODE": "host",
                        "CD_MIN_FREE_GB": "6", "FREE_BYTES": str(8 * 1024**3),
                        "DOCKER_ROOT": "/", "DOCKER_STATUS": "0", "DF_STATUS": "0",
                        "SUDO_STATUS": "0", "GITHUB_SHA": "a" * 40})
            env.update(overrides or {})
            result = subprocess.run(
                [BASH, script_path.as_posix(), summary.as_posix(), calls.as_posix()],
                env=env, capture_output=True, text=True,
            )
            return (result, summary.read_text() if summary.exists() else "",
                    calls.read_text() if calls.exists() else "")

    def disk(self, **overrides):
        return self.run_step(step("Check free disk space")["run"], overrides)

    def test_above_and_exact_threshold_pass_in_each_mode(self):
        for mode in ("host", "containers", "k8s"):
            for gib in (6, 8):
                with self.subTest(mode=mode, gib=gib):
                    result, _, calls = self.disk(DEPLOY_MODE=mode, FREE_BYTES=str(gib * 1024**3))
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertEqual(calls.count("df -P -B1"), 1 if mode == "host" else 2)

    def test_low_space_fails_without_disclosing_paths(self):
        result, _, _ = self.disk(FREE_BYTES=str(5 * 1024**3))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("::error::", result.stdout)
        self.assertIn("5.00 GiB free, 6 GiB required", result.stdout)
        self.assertNotIn("/", result.stdout + result.stderr)

    def test_low_docker_filesystem_fails(self):
        result, _, calls = self.disk(DEPLOY_MODE="containers", DOCKER_FREE_BYTES="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("::error::", result.stdout)
        self.assertEqual(calls.count("df -P -B1"), 2)

    def test_zero_disables_all_reads(self):
        for zero in ("0", "000"):
            with self.subTest(zero=zero):
                result, _, calls = self.disk(CD_MIN_FREE_GB=zero, DEPLOY_MODE="containers", DOCKER_STATUS="1")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, "")

    def test_invalid_thresholds_fail_before_reads(self):
        for value in ("-1", "1.5", "abc", "1; echo leaked", " 6"):
            with self.subTest(value=value):
                result, _, calls = self.disk(CD_MIN_FREE_GB=value)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("::error::", result.stdout)
                self.assertEqual(calls, "")

    def test_unset_threshold_defaults_to_six(self):
        result, _, _ = self.disk(CD_MIN_FREE_GB="", FREE_BYTES=str(5 * 1024**3))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("6 GiB required", result.stdout)

    def test_docker_root_read_failures_are_fatal(self):
        for overrides in ({"DOCKER_STATUS": "1"}, {"DOCKER_ROOT": ""}, {"DOCKER_ROOT": "relative"}):
            with self.subTest(overrides=overrides):
                result, _, _ = self.disk(DEPLOY_MODE="containers", **overrides)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("::error::Could not read Docker root directory", result.stdout)

    def test_df_failures_and_malformed_free_space_are_fatal(self):
        for overrides in ({"DF_STATUS": "1"}, {"FREE_BYTES": "bad"}):
            with self.subTest(overrides=overrides):
                result, _, _ = self.disk(**overrides)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("::error::", result.stdout)

    def test_new_deploy_directory_is_checked_without_creating_it(self):
        result, _, calls = self.disk(RPG_DEPLOY_DIR="/missing-cd-disk-guard/child")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("df -P -B1 -- /\n", calls)

    def test_precheck_prune_never_fails_and_uses_the_fixed_wrapper(self):
        name = "Prune superseded CD images before the disk check"
        expected_output = {
            0: None,
            4: "::notice::",
            75: "::warning::",
            1: "::warning::pre-check prune failed (exit 1); continuing to the disk check",
            2: "::warning::pre-check prune failed (exit 2); continuing to the disk check",
        }
        for status, annotation in expected_output.items():
            with self.subTest(status=status):
                result, summary, calls = self.run_step(
                    step(name)["run"], {"SUDO_STATUS": str(status)})
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(calls, "sudo -n /usr/local/sbin/rpg-host-maint prune\n")
                self.assertEqual(summary, "")
                if annotation is None:
                    self.assertEqual(result.stdout, "")
                else:
                    self.assertIn(annotation, result.stdout)
                if status in (4, 75):
                    self.assertIn("continuing to the disk check" if status == 75 else "the disk check decides",
                                  result.stdout)
                self.assertNotIn("/", result.stdout + result.stderr)

    def test_disk_gate_decides_after_every_prune_outcome(self):
        script = (step("Prune superseded CD images before the disk check")["run"]
                  + "\n" + step("Check free disk space")["run"])
        for status in (0, 4, 75, 1, 2):
            for gib in (5, 6):
                with self.subTest(prune_status=status, free_gib=gib):
                    result, _, calls = self.run_step(script, {
                        "SUDO_STATUS": str(status), "FREE_BYTES": str(gib * 1024**3),
                    })
                    self.assertEqual(result.returncode, 0 if gib == 6 else 1,
                                     result.stdout + result.stderr)
                    self.assertEqual(calls.splitlines()[0],
                                     "sudo -n /usr/local/sbin/rpg-host-maint prune")
                    self.assertEqual(calls.count("df -P -B1"), 1)
                    if gib == 5:
                        self.assertIn("::error::Insufficient disk space", result.stdout)

    def test_maintenance_exit_codes_and_arguments(self):
        for name, operation in (
            ("Install host scripts from the deployed commit", "install"),
            ("Prune build cache and superseded CD images", "prune"),
        ):
            for status in (0, 4, 75, 1, 2, 127):
                with self.subTest(operation=operation, status=status):
                    result, summary, calls = self.run_step(
                        step(name, "host-maintenance")["run"], {"SUDO_STATUS": str(status)})
                    expected = f"sudo -n /usr/local/sbin/rpg-host-maint {operation}"
                    if operation == "install":
                        expected += " " + "a" * 40
                    self.assertEqual(calls, expected + "\n")
                    allowed = status in (0, 75) or (operation == "prune" and status == 4)
                    self.assertEqual(result.returncode, 0 if allowed else 1, result.stderr)
                    if status != 0:
                        self.assertIn("::warning::" if allowed else "::error::", result.stdout)
                    self.assertEqual(bool(summary), operation == "prune" and status == 4)
                    if summary:
                        self.assertIn("disk space is still low", summary)


if __name__ == "__main__":
    unittest.main()
