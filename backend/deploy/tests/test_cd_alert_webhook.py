"""Offline tests of the Alertmanager Discord webhook wiring in .github/workflows/cd.yml.

No Docker, no runner, no network. Python 3 + PyYAML; bash for the executed runs:

    python -m pytest backend/deploy/tests/test_cd_alert_webhook.py -q

The "Write environment file" step carries `ALERTMANAGER_DISCORD_WEBHOOK_URL` from a
GitHub Environment secret into the generated deploy/.env, from where the
alertmanager container entrypoint copies it to a tmpfs file read through
`webhook_url_file`. What is pinned here:

1. The step env maps the secret and the run script writes the key to the env file.
2. No line prints the value: no echo/printf/cat/tee of the variable other than the
   one line inside the block that is redirected into the env file, no `set -x`, no
   `cat` of the env file.
3. An empty secret warns (one `::warning::` naming the secret, no value) and never
   errors or exits, so the first deploy is not blocked.
4. The step's own run script is executed with bash in a temp dir, with and without
   a value, and a sentinel value never shows up on stdout or stderr.
"""

import os
import pathlib
import re
import shutil
import stat
import subprocess
import tempfile
import unittest

import yaml

HERE = pathlib.Path(__file__).resolve().parent
DEPLOY = HERE.parent
REPO = DEPLOY.parent.parent
CD = REPO / ".github" / "workflows" / "cd.yml"

SECRET = "ALERTMANAGER_DISCORD_WEBHOOK_URL"
LOCAL = "alertmanager_webhook"
SENTINEL = "https://discord.example/api/webhooks/SENTINEL-1234567890/TOPSECRETTOKEN"


def find_bash():
    if os.name == "nt":
        for cand in (r"C:\Program Files\Git\bin\bash.exe", r"C:\Program Files\Git\usr\bin\bash.exe"):
            if os.path.exists(cand):
                return cand
        return None  # the WSL launcher on PATH would run the script in another world
    return shutil.which("bash")


BASH = find_bash()


def posix(path):
    return pathlib.Path(path).as_posix()


def env_step():
    doc = yaml.safe_load(CD.read_text(encoding="utf-8"))
    found = [s for s in doc["jobs"]["deploy"]["steps"]
             if str(s.get("name", "")).startswith("Write environment file")]
    assert len(found) == 1, f"expected exactly one 'Write environment file' step, found {len(found)}"
    return found[0]


def run_lines():
    return env_step()["run"].splitlines()


def mentions_value(line):
    """True when the line expands the secret or the local that holds it."""
    return bool(re.search(r"\$\{?(%s|%s)\b" % (SECRET, LOCAL), line))


def is_printing(line):
    return bool(re.match(r"\s*(echo|printf|cat|tee)\b", line))


class StepWiringTests(unittest.TestCase):
    def test_the_step_env_maps_the_environment_secret(self):
        env = env_step()["env"]
        self.assertEqual(env.get(SECRET), "${{ secrets.%s }}" % SECRET)

    def test_it_is_a_secret_not_a_variable_and_not_the_repo_level_discord_one(self):
        raw = CD.read_text(encoding="utf-8")
        self.assertNotIn("vars.%s" % SECRET, raw)
        self.assertEqual(env_step()["env"].get(SECRET).count("DISCORD_WEBHOOK_URL"), 1)
        self.assertNotIn("secrets.DISCORD_WEBHOOK_URL }}", env_step()["env"][SECRET])

    def test_the_run_script_writes_the_key_into_the_env_file_block(self):
        lines = run_lines()
        writes = [i for i, l in enumerate(lines) if re.match(r'\s*echo "%s=\$\{%s\}"\s*$' % (SECRET, LOCAL), l)]
        self.assertEqual(len(writes), 1, "expected exactly one write of the key")
        i = writes[0]
        closing = next(j for j in range(i, len(lines)) if lines[j].strip().startswith("}"))
        self.assertRegex(lines[closing], r'^\s*\} > "\$envfile"\s*$')
        opening = max(j for j in range(i) if lines[j].strip() == "{")
        self.assertLess(opening, i)
        self.assertLess(i, closing)

    def test_umask_and_chmod_cover_the_env_file(self):
        script = env_step()["run"]
        self.assertIn("umask 077", script)
        self.assertIn('chmod 600 "$envfile"', script)
        self.assertLess(script.index("umask 077"), script.index('echo "%s=' % SECRET))


class NoLeakTests(unittest.TestCase):
    def test_only_the_env_file_line_prints_the_value(self):
        offenders = []
        for n, line in enumerate(run_lines(), 1):
            if is_printing(line) and mentions_value(line):
                if re.match(r'\s*echo "%s=\$\{%s\}"\s*$' % (SECRET, LOCAL), line):
                    continue
                offenders.append((n, line.strip()))
        self.assertEqual(offenders, [])

    def test_no_xtrace_and_no_cat_of_the_env_file(self):
        script = env_step()["run"]
        self.assertNotRegex(script, r"(?m)^\s*set\s+-[a-z]*x")
        self.assertNotRegex(script, r"xtrace")
        self.assertNotRegex(script, r"(?m)^\s*(cat|tee|head|tail|grep|sed|awk)\b[^\n]*\$envfile")
        self.assertNotRegex(script, r"(?m)^\s*(cat|tee|head|tail|grep|sed|awk)\b[^\n]*\.env\b")

    def test_the_value_never_reaches_a_workflow_command(self):
        for line in run_lines():
            if "::" in line and mentions_value(line):
                self.fail("a workflow command expands the webhook: " + line.strip())

    def test_the_warning_names_the_secret_without_expanding_anything_secret(self):
        warns = [l for l in run_lines() if "::warning::" in l and SECRET in l]
        self.assertEqual(len(warns), 1)
        self.assertNotIn("$", warns[0])
        self.assertNotIn("::error::", warns[0])

    def test_an_empty_secret_does_not_fail_the_step(self):
        lines = run_lines()
        w = next(i for i, l in enumerate(lines) if "::warning::" in l and SECRET in l)
        cond = lines[w - 1]
        self.assertIn('MONITORING_ENABLED', cond)
        self.assertIn("-z", cond)
        self.assertEqual(lines[w + 1].strip(), "fi")
        self.assertNotIn("exit", lines[w])
        self.assertNotIn("exit", cond)


@unittest.skipUnless(BASH, "bash is not available")
class ExecutedStepTests(unittest.TestCase):
    """Run the step's real script against a temp RPG_DEPLOY_DIR."""

    def run_step(self, webhook, monitoring="true"):
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="cdwebhook-"))
        self.addCleanup(shutil.rmtree, tmp, ignore_errors=True)
        deploy = tmp / "deploy-dir"
        (deploy / "deploy").mkdir(parents=True)
        script = tmp / "step.sh"
        script.write_text(env_step()["run"], encoding="utf-8", newline="\n")

        env = dict(os.environ)
        # Every name the step maps gets a harmless placeholder so `set -u` passes,
        # then the values the script actually inspects are set explicitly.
        for key in env_step()["env"]:
            env[key] = "placeholder"
        env.update({
            "RPG_DEPLOY_DIR": posix(deploy),
            "JWT_SECRET": "jwt-secret-value",
            "JOIN_TOKEN_SECRET": "join-secret-value",
            "POSTGRES_PASSWORD": "pg-pass",
            "NAKAMA_CONSOLE_PASSWORD": "console-pass",
            "NAKAMA_SERVER_KEY": "server-key-value",
            "NAKAMA_HTTP_KEY": "http-key-value",
            "NAKAMA_TLS_CERT": "",
            "NAKAMA_TLS_KEY": "",
            "GATEWAY_ADDR": ":8000",
            "GAMESERVER_ADDR": ":9000",
            "GATEWAY_CONTAINER_PORT": "",
            "GAMESERVER_CONTAINER_PORT": "",
            "GAMESERVER_PUBLIC_ADDR": "game.example.test:9000",
            "DEPLOY_ENVIRONMENT": "dev",
            "MONITORING_ENABLED": monitoring,
            "GRAFANA_ADMIN_PASSWORD": "grafana-pass",
            "ALLOY_VERSION": "",
            SECRET: webhook,
            "GITHUB_RUN_ID": "1",
            "GITHUB_SHA": "0" * 40,
        })
        for unset in ("GAMESERVER_SEALED", "GATEWAY_TLS_CERT", "GATEWAY_TLS_KEY"):
            env.pop(unset, None)
        proc = subprocess.run([BASH, posix(script)], capture_output=True, text=True, env=env)
        envfile = deploy / "deploy" / ".env"
        return proc, envfile

    def lines_of(self, envfile):
        return envfile.read_text(encoding="utf-8").splitlines()

    def test_a_value_is_written_to_the_env_file_and_never_printed(self):
        proc, envfile = self.run_step(SENTINEL)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("%s=%s" % (SECRET, SENTINEL), self.lines_of(envfile))
        self.assertNotIn("SENTINEL", proc.stdout)
        self.assertNotIn("SENTINEL", proc.stderr)
        self.assertNotIn("TOPSECRETTOKEN", proc.stdout + proc.stderr)
        self.assertNotIn("::warning::environment secret " + SECRET, proc.stdout)

    def test_surrounding_whitespace_and_a_trailing_newline_are_trimmed(self):
        proc, envfile = self.run_step("  %s\n" % SENTINEL)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("%s=%s" % (SECRET, SENTINEL), self.lines_of(envfile))

    def test_an_empty_secret_warns_once_writes_an_empty_value_and_succeeds(self):
        proc, envfile = self.run_step("")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        out = proc.stdout + proc.stderr
        warnings = [l for l in out.splitlines() if l.startswith("::warning::") and SECRET in l]
        self.assertEqual(len(warnings), 1, out)
        self.assertNotIn("::error::", out)
        self.assertIn("%s=" % SECRET, self.lines_of(envfile))

    def test_monitoring_off_with_an_empty_secret_does_not_warn(self):
        proc, _ = self.run_step("", monitoring="false")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertNotIn(SECRET, proc.stdout + proc.stderr)

    def test_a_whitespace_only_secret_counts_as_empty(self):
        proc, envfile = self.run_step("  \n")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("::warning::", proc.stdout)
        self.assertIn("%s=" % SECRET, self.lines_of(envfile))

    @unittest.skipIf(os.name == "nt", "POSIX file modes are not meaningful on Windows")
    def test_the_env_file_is_mode_600(self):
        _, envfile = self.run_step(SENTINEL)
        self.assertEqual(stat.S_IMODE(envfile.stat().st_mode), 0o600)


if __name__ == "__main__":
    unittest.main()
