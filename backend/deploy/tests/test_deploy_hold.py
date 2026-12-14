"""Offline measurement-hold contract: run the real script against temporary files."""

import datetime
import os
import pathlib
import subprocess
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix


@unittest.skipUnless(BASH, "bash is not available")
class DeployHoldTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.hold = self.root / "deploy-hold"
        self.output = self.root / "output"
        self.summary = self.root / "summary"

    def run_hold(self, content=None, *, override=False, github_output=True):
        hold = self.root / "custom hold" if override else self.hold
        if content is not None:
            hold.write_text(content, encoding="utf-8", newline="\n")
        env = {k: v for k, v in os.environ.items()
               if not k.startswith("GITHUB_") and k != "DEPLOY_HOLD_FILE"}
        env.update(HOME=posix(self.root), GITHUB_STEP_SUMMARY=posix(self.summary))
        if override:
            env["DEPLOY_HOLD_FILE"] = posix(hold)
        else:
            env["DEPLOY_HOLD_FILE"] = ""  # GitHub passes an unset repository variable as empty.
        if github_output:
            env["GITHUB_OUTPUT"] = posix(self.output)
        proc = subprocess.run([BASH, posix(DEPLOY / "deploy-hold.sh")],
                              cwd=self.root, env=env, capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        text = self.output.read_text(encoding="utf-8") if github_output else proc.stdout
        outputs = dict(line.split("=", 1) for line in text.splitlines()
                       if line.startswith(("held=", "hold_reason=")))
        return proc, outputs, self.summary.read_text(encoding="utf-8")

    @staticmethod
    def future():
        return (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=1)
                ).strftime("%Y-%m-%dT%H:%M:%SZ")

    def test_no_file_allows_deploy(self):
        _, outputs, summary = self.run_hold()
        self.assertEqual(outputs, {"held": "false", "hold_reason": "no deploy hold"})
        self.assertEqual(summary, "no deploy hold\n")

    def test_future_hold_skips_deploy_and_names_owner_task_and_expiry(self):
        expires = self.future()
        proc, outputs, summary = self.run_hold(
            f"owner=measure-team\ntask=latency-42\nexpires={expires}\nnote=running\n")
        self.assertEqual(outputs["held"], "true")
        self.assertIn("::notice::", proc.stdout)
        self.assertIn(f"Deploy HELD by measure-team for latency-42 until {expires}", summary)
        self.assertIn("deploy skipped; remove", summary)
        self.assertIn("or wait for expiry", summary)
        self.assertEqual(summary.strip(), outputs["hold_reason"])

    def test_expired_hold_allows_deploy_and_leaves_file(self):
        proc, outputs, summary = self.run_hold("expires=2000-01-01T00:00:00Z\n")
        self.assertEqual(outputs["held"], "false")
        self.assertIn("::warning::expired deploy hold ignored", proc.stdout)
        self.assertIn("expired deploy hold ignored", summary)
        self.assertTrue(self.hold.exists())

    def test_missing_expiry_holds_deploy(self):
        proc, outputs, summary = self.run_hold("owner=measure-team\ntask=latency-42\n")
        self.assertEqual(outputs["held"], "true")
        self.assertIn("::warning::", proc.stdout)
        self.assertIn("deploy hold has no valid expires=; honoured until the file is removed", summary)

    def test_garbage_expiry_holds_deploy(self):
        proc, outputs, _ = self.run_hold("expires=not-a-date\n")
        self.assertEqual(outputs["held"], "true")
        self.assertIn("::warning::", proc.stdout)

    def test_hostile_content_is_never_executed(self):
        proc, outputs, summary = self.run_hold(
            f"owner=$(touch owner-executed)\ntask=`touch task-executed`\n"
            f"expires={self.future()}\n$(touch line-executed)\nnote=$(touch note-executed)\n")
        self.assertEqual(outputs["held"], "true")
        self.assertIn("$(touch owner-executed)", summary)
        self.assertIn("`touch task-executed`", proc.stdout)
        for name in ("owner", "task", "line", "note"):
            self.assertFalse((self.root / f"{name}-executed").exists())

    def test_hostile_expiry_is_not_executed(self):
        _, outputs, _ = self.run_hold("expires=$(touch expiry-executed)\n")
        self.assertEqual(outputs["held"], "true")
        self.assertFalse((self.root / "expiry-executed").exists())

    def test_override_path_wins_over_default(self):
        self.hold.write_text("expires=2000-01-01T00:00:00Z\n", encoding="utf-8")
        _, outputs, summary = self.run_hold(f"expires={self.future()}\n", override=True)
        self.assertEqual(outputs["held"], "true")
        self.assertIn("custom hold", summary)

    def test_outputs_use_stdout_without_github_output(self):
        _, outputs, _ = self.run_hold(github_output=False)
        self.assertEqual(outputs, {"held": "false", "hold_reason": "no deploy hold"})


if __name__ == "__main__":
    unittest.main()
