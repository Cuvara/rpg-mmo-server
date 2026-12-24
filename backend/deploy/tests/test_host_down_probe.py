"""Offline tests of the external host-down probe (gap 1 of the 2026-12-15 alert audit).

Covers backend/deploy/monitoring/host-probe/host_probe.py and
.github/workflows/host-down-probe.yml. No network beyond loopback, no real secret,
no GitHub runner. Python 3 standard library; PyYAML for the parsed workflow checks
(that class is skipped with a reason when PyYAML is missing):

    python -m pytest backend/deploy/tests/test_host_down_probe.py -q
    python -m unittest backend/deploy/tests/test_host_down_probe.py

The real script runs as a subprocess against a local fake TCP listener (up), a
closed local port (down), a local fake Discord webhook that records every post, and,
when an openssl binary is available, a local self-signed TLS listener.
"""

import http.server
import json
import os
import pathlib
import re
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import unittest

try:
    import yaml
except ImportError:  # pragma: no cover - depends on the environment
    yaml = None

HERE = pathlib.Path(__file__).resolve().parent
DEPLOY = HERE.parent
REPO = DEPLOY.parent.parent
SCRIPT = DEPLOY / "monitoring" / "host-probe" / "host_probe.py"
WORKFLOW = REPO / ".github" / "workflows" / "host-down-probe.yml"

WEBHOOK_ID = "918273645546372819"
WEBHOOK_TOKEN = "HPTOKEN-zq9Xk2LmNvB7wQe4Rt6Yu8Io0Pa"
SECRET_HOST = "rpg-probe-secret-host-q7z.invalid"

FAST = {
    "HOST_PROBE_ATTEMPTS": "3",
    "HOST_PROBE_RETRY_DELAY": "0.05",
    "HOST_PROBE_TIMEOUT": "0.5",
}


# --- local fakes -------------------------------------------------------------------


class FakeWebhook:
    """Local HTTP server that records every POST and answers with a set status."""

    def __init__(self, status=204):
        self.status = status
        self.posts = []
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_POST(self):  # noqa: N802 - http.server API
                length = int(self.headers.get("Content-Length") or 0)
                body = self.rfile.read(length)
                outer.posts.append({
                    "path": self.path,
                    "headers": {k.lower(): v for k, v in self.headers.items()},
                    "json": json.loads(body.decode("utf-8")),
                })
                self.send_response(outer.status)
                self.send_header("Content-Length", "0")
                self.end_headers()

            def log_message(self, *args):
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self.server.server_address[1]
        self.url = "http://127.0.0.1:%d/api/webhooks/%s/%s" % (self.port, WEBHOOK_ID, WEBHOOK_TOKEN)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def contents(self):
        return [post["json"]["content"] for post in self.posts]

    def close(self):
        self.server.shutdown()
        self.server.server_close()


class FakeListener:
    """Local TCP listener that accepts and closes connections, optionally over TLS."""

    def __init__(self, tls_context=None):
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.sock.bind(("127.0.0.1", 0))
        self.sock.listen(16)
        self.port = self.sock.getsockname()[1]
        self.tls_context = tls_context
        self.accepted = 0
        self.stopping = False
        self.thread = threading.Thread(target=self._serve, daemon=True)
        self.thread.start()

    def _serve(self):
        while not self.stopping:
            try:
                conn, _ = self.sock.accept()
            except OSError:
                return
            self.accepted += 1
            try:
                if self.tls_context is not None:
                    conn.settimeout(5)
                    with self.tls_context.wrap_socket(conn, server_side=True):
                        pass
                else:
                    conn.close()
            except (OSError, ssl.SSLError):
                conn.close()

    def close(self):
        self.stopping = True
        self.sock.close()


def closed_port():
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    return port


def find_openssl():
    found = shutil.which("openssl")
    if found:
        return found
    if os.name == "nt":
        for cand in (r"C:\Program Files\Git\usr\bin\openssl.exe",
                     r"C:\Program Files\Git\mingw64\bin\openssl.exe"):
            if os.path.exists(cand):
                return cand
    return None


def clean_env():
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("HOST_PROBE_", "GITHUB_", "RUNNER_"))}
    env["PYTHONIOENCODING"] = "utf-8"
    return env


class ProbeCase(unittest.TestCase):
    def setUp(self):
        self.tmp = pathlib.Path(tempfile.mkdtemp(prefix="host-probe-test-"))
        self.state = self.tmp / "state.json"
        self.summary = self.tmp / "summary.md"
        self.webhook = FakeWebhook()
        self.listeners = []

    def tearDown(self):
        self.webhook.close()
        for listener in self.listeners:
            listener.close()
        shutil.rmtree(self.tmp, ignore_errors=True)

    def listener(self, tls_context=None):
        listener = FakeListener(tls_context)
        self.listeners.append(listener)
        return listener

    def up_target(self):
        return "127.0.0.1:%d" % self.listener().port

    def run_probe(self, target, webhook=None, **extra):
        env = clean_env()
        env.update(FAST)
        env["HOST_PROBE_STATE_FILE"] = str(self.state)
        env["GITHUB_STEP_SUMMARY"] = str(self.summary)
        if target is not None:
            env["HOST_PROBE_TARGET"] = target
        hook = self.webhook.url if webhook is None else webhook
        if hook:
            env["HOST_PROBE_WEBHOOK_URL"] = hook
        env.update({k: str(v) for k, v in extra.items()})
        return subprocess.run(
            [sys.executable, str(SCRIPT)], env=env, cwd=str(self.tmp),
            capture_output=True, text=True, encoding="utf-8", timeout=120)

    def state_data(self):
        return json.loads(self.state.read_text(encoding="utf-8"))

    def assertExit(self, proc, code):
        self.assertEqual(proc.returncode, code,
                         "exit %d, stdout:\n%s\nstderr:\n%s" % (proc.returncode, proc.stdout, proc.stderr))


# --- behaviour ---------------------------------------------------------------------


class ProbeBehaviourTest(ProbeCase):
    def test_up_sends_no_message(self):
        proc = self.run_probe(self.up_target())
        self.assertExit(proc, 0)
        self.assertEqual(self.webhook.posts, [])
        state = self.state_data()
        self.assertEqual(state["schema"], "rpg-host-probe-state/1")
        self.assertEqual(state["state"], "up")
        self.assertIsNone(state["last_notified"])
        self.assertIn("Result: UP", proc.stdout)
        self.assertIn("Message sent: no", self.summary.read_text(encoding="utf-8"))

    def test_down_after_all_retries_sends_one_down(self):
        proc = self.run_probe("127.0.0.1:%d" % closed_port())
        self.assertExit(proc, 0)
        failed = re.findall(r"^Attempt (\d)/3 failed", proc.stdout, re.M)
        self.assertEqual(failed, ["1", "2", "3"], proc.stdout)
        self.assertEqual(len(self.webhook.posts), 1)
        post = self.webhook.posts[0]
        self.assertTrue(post["json"]["content"].startswith("[host-down]"), post)
        self.assertIn("control-plane host (cloud test VM)", post["json"]["content"])
        self.assertIn("3/3", post["json"]["content"])
        self.assertEqual(post["json"]["allowed_mentions"], {"parse": []})
        self.assertEqual(post["headers"]["user-agent"], "rpg-host-probe")
        self.assertEqual(post["path"], "/api/webhooks/%s/%s" % (WEBHOOK_ID, WEBHOOK_TOKEN))
        state = self.state_data()
        self.assertEqual((state["state"], state["last_notified"]), ("down", "down"))
        self.assertIn("Result: DOWN", proc.stdout)

    def test_single_attempt_up(self):
        proc = self.run_probe(self.up_target(), HOST_PROBE_ATTEMPTS="1")
        self.assertExit(proc, 0)
        self.assertIn("Attempt 1/1: reachable", proc.stdout)

    def test_second_down_run_is_deduplicated(self):
        target = "127.0.0.1:%d" % closed_port()
        self.assertExit(self.run_probe(target), 0)
        since = self.state_data()["since"]
        self.assertExit(self.run_probe(target), 0)
        self.assertEqual(len(self.webhook.posts), 1, self.webhook.contents())
        self.assertEqual(self.state_data()["since"], since)

    def test_recovery_sends_one_recovered(self):
        down = "127.0.0.1:%d" % closed_port()
        self.assertExit(self.run_probe(down), 0)
        up = self.up_target()
        self.assertExit(self.run_probe(up), 0)
        self.assertExit(self.run_probe(up), 0)
        contents = self.webhook.contents()
        self.assertEqual(len(contents), 2, contents)
        self.assertTrue(contents[1].startswith("[host-recovered]"), contents[1])
        self.assertIn("outage of", contents[1])
        state = self.state_data()
        self.assertEqual((state["state"], state["last_notified"]), ("up", "up"))

    def test_one_outage_is_one_down_and_one_recovered(self):
        down = "127.0.0.1:%d" % closed_port()
        up = self.up_target()
        for target in (up, down, down, down, up, up):
            self.assertExit(self.run_probe(target), 0)
        prefixes = [c.split(" ", 1)[0] for c in self.webhook.contents()]
        self.assertEqual(prefixes, ["[host-down]", "[host-recovered]"])

    def test_corrupt_state_counts_as_unknown(self):
        self.state.write_text("{not json", encoding="utf-8")
        self.assertExit(self.run_probe("127.0.0.1:%d" % closed_port()), 0)
        self.assertEqual(len(self.webhook.posts), 1)
        self.assertEqual(self.state_data()["state"], "down")

    def test_drill_sends_one_labelled_message_and_leaves_state(self):
        up = self.up_target()
        self.assertExit(self.run_probe(up), 0)
        before = self.state.read_bytes()
        proc = self.run_probe(up, HOST_PROBE_DRILL="true")
        self.assertExit(proc, 0)
        contents = self.webhook.contents()
        self.assertEqual(len(contents), 1, contents)
        self.assertTrue(contents[0].startswith("[DRILL]"), contents[0])
        self.assertIn("no action is needed", contents[0])
        self.assertEqual(self.state.read_bytes(), before)

    def test_drill_without_state_creates_none(self):
        self.assertExit(self.run_probe(self.up_target(), HOST_PROBE_DRILL="true"), 0)
        self.assertEqual(len(self.webhook.posts), 1)
        self.assertFalse(self.state.exists())

    def test_drill_does_not_suppress_a_real_transition(self):
        self.assertExit(self.run_probe(self.up_target()), 0)
        proc = self.run_probe("127.0.0.1:%d" % closed_port(), HOST_PROBE_DRILL="true")
        self.assertExit(proc, 0)
        prefixes = [c.split(" ", 1)[0] for c in self.webhook.contents()]
        self.assertEqual(prefixes, ["[host-down]", "[DRILL]"])
        self.assertEqual(self.state_data()["state"], "down")

    def test_drill_false_is_a_normal_run(self):
        self.assertExit(self.run_probe(self.up_target(), HOST_PROBE_DRILL="false"), 0)
        self.assertEqual(self.webhook.posts, [])

    def test_webhook_error_exits_1_and_keeps_state(self):
        up = self.up_target()
        self.assertExit(self.run_probe(up), 0)
        before = self.state.read_bytes()
        self.webhook.status = 500
        down = "127.0.0.1:%d" % closed_port()
        proc = self.run_probe(down)
        self.assertExit(proc, 1)
        self.assertIn("::error::", proc.stderr)
        self.assertEqual(self.state.read_bytes(), before)
        self.webhook.status = 204
        self.assertExit(self.run_probe(down), 0)
        prefixes = [c.split(" ", 1)[0] for c in self.webhook.contents()]
        self.assertEqual(prefixes, ["[host-down]", "[host-down]"])  # retried, then delivered
        self.assertEqual(self.state_data()["state"], "down")

    def test_webhook_error_without_state_creates_none(self):
        self.webhook.status = 500
        self.assertExit(self.run_probe("127.0.0.1:%d" % closed_port()), 1)
        self.assertFalse(self.state.exists())

    def test_missing_target_exits_2_naming_the_secret(self):
        proc = self.run_probe(None)
        self.assertExit(proc, 2)
        self.assertIn("::error::", proc.stderr)
        self.assertIn("HOST_PROBE_TARGET", proc.stderr)
        self.assertEqual(self.webhook.posts, [])
        self.assertFalse(self.state.exists())

    def test_missing_webhook_exits_2_naming_the_secret(self):
        proc = self.run_probe(self.up_target(), webhook="")
        self.assertExit(proc, 2)
        self.assertIn("HOST_PROBE_WEBHOOK_URL", proc.stderr)

    def test_malformed_values_exit_2_without_the_value(self):
        sentinel = "rpgmalformedsentinelzz9"
        for target, hook, name in (
            (sentinel, None, "HOST_PROBE_TARGET"),
            ("%s:99999" % sentinel, None, "HOST_PROBE_TARGET"),
            (self.up_target(), "https://%s" % sentinel, "HOST_PROBE_WEBHOOK_URL"),
            (self.up_target(), "http://%s.example/api/webhooks/1/x" % sentinel,
             "HOST_PROBE_WEBHOOK_URL"),
        ):
            with self.subTest(target=target, hook=hook):
                proc = self.run_probe(target, webhook=hook)
                self.assertExit(proc, 2)
                self.assertIn(name, proc.stderr)
                self.assertNotIn(sentinel, proc.stdout + proc.stderr)

    def test_bad_mode_exits_2(self):
        proc = self.run_probe(self.up_target(), HOST_PROBE_MODE="icmp")
        self.assertExit(proc, 2)
        self.assertIn("HOST_PROBE_MODE", proc.stderr)

    def test_tls_mode_fails_against_a_plain_tcp_listener(self):
        # The listener accepts and closes: a TCP probe is up, a TLS probe must be down.
        target = self.up_target()
        self.assertExit(self.run_probe(target, HOST_PROBE_MODE="tls"), 0)
        self.assertEqual(len(self.webhook.posts), 1)
        self.assertTrue(self.webhook.contents()[0].startswith("[host-down]"))

    def test_tls_mode_handshake_with_self_signed_listener(self):
        openssl = find_openssl()
        if not openssl:
            self.skipTest("no openssl binary to make a self-signed certificate")
        key = self.tmp / "key.pem"
        cert = self.tmp / "cert.pem"
        gen = subprocess.run(
            [openssl, "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
             "-subj", "/CN=host-probe-test", "-keyout", str(key), "-out", str(cert)],
            capture_output=True, text=True, timeout=60,
            env=dict(os.environ, MSYS_NO_PATHCONV="1"))
        if gen.returncode != 0:
            self.skipTest("openssl could not make a certificate: %s" % gen.stderr.strip()[-200:])
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(str(cert), str(key))
        listener = self.listener(context)
        proc = self.run_probe("127.0.0.1:%d" % listener.port, HOST_PROBE_MODE="tls")
        self.assertExit(proc, 0)
        self.assertIn("reachable (tls)", proc.stdout)
        self.assertEqual(self.webhook.posts, [])
        self.assertEqual(self.state_data()["state"], "up")


# --- redaction ---------------------------------------------------------------------


class RedactionTest(ProbeCase):
    """No secret fragment in stdout, stderr, the step summary, the state file or a message."""

    GITHUB = {
        "GITHUB_ACTIONS": "true",
        "GITHUB_SERVER_URL": "https://github.com",
        "GITHUB_REPOSITORY": "example-owner/example-repo",
        "GITHUB_RUN_ID": "1",
    }

    def fragments(self, target):
        host, _, port = target.rpartition(":")
        return {
            "target": target,
            "host": host,
            "webhook": self.webhook.url,
            "token": WEBHOOK_TOKEN,
            "webhook id": WEBHOOK_ID,
            "webhook path": "/api/webhooks/%s/%s" % (WEBHOOK_ID, WEBHOOK_TOKEN),
            "webhook port": ":%d" % self.webhook.port,
            "target port": ":%s" % port,
        }, port

    def outputs(self, proc):
        texts = {"stdout": proc.stdout, "stderr": proc.stderr}
        if self.summary.exists():
            texts["summary"] = self.summary.read_text(encoding="utf-8")
        if self.state.exists():
            texts["state"] = self.state.read_text(encoding="utf-8")
        for i, content in enumerate(self.webhook.contents()):
            texts["message %d" % i] = content
        return texts

    def assertNoSecret(self, proc, target, masked=False):
        fragments, port = self.fragments(target)
        port_re = re.compile(r"(?<!\d)%s(?!\d)" % re.escape(port))
        for where, text in self.outputs(proc).items():
            lines = text.splitlines()
            if masked and where == "stdout":
                mask_lines = [line for line in lines if line.startswith("::add-mask::")]
                self.assertTrue(mask_lines, "no ::add-mask:: line under GITHUB_ACTIONS=true")
                first = lines[:len(mask_lines)]
                self.assertEqual(first, mask_lines, "::add-mask:: lines must come first")
                lines = [line for line in lines if not line.startswith("::add-mask::")]
            body = "\n".join(lines)
            for name, value in fragments.items():
                self.assertNotIn(value, body, "%s leaked into %s:\n%s" % (name, where, body))
            if where in ("stdout", "stderr"):
                self.assertIsNone(port_re.search(body), "target port leaked into %s:\n%s" % (where, body))

    def test_up_and_down_runs_leak_nothing(self):
        down = "127.0.0.1:%d" % closed_port()
        proc = self.run_probe(down)
        self.assertExit(proc, 0)
        self.assertNoSecret(proc, down)
        up = self.up_target()
        proc = self.run_probe(up)
        self.assertExit(proc, 0)
        self.assertNoSecret(proc, up)

    def test_unresolvable_host_name_is_redacted(self):
        target = "%s:47123" % SECRET_HOST
        proc = self.run_probe(target, HOST_PROBE_ATTEMPTS="1")
        self.assertExit(proc, 0)
        self.assertIn("Attempt 1/1 failed", proc.stdout)
        self.assertNoSecret(proc, target)
        self.assertNotIn("q7z", proc.stdout + proc.stderr)

    def test_github_actions_masks_first_and_only_there(self):
        target = "%s:47123" % SECRET_HOST
        proc = self.run_probe(target, HOST_PROBE_ATTEMPTS="1", HOST_PROBE_DRILL="true", **self.GITHUB)
        self.assertExit(proc, 0)
        masks = [line[len("::add-mask::"):] for line in proc.stdout.splitlines()
                 if line.startswith("::add-mask::")]
        for value in (target, SECRET_HOST, self.webhook.url, WEBHOOK_TOKEN):
            self.assertIn(value, masks)
        self.assertNoSecret(proc, target, masked=True)
        self.assertNotIn("::add-mask::", proc.stderr)
        self.assertTrue(any("https://github.com/example-owner/example-repo/actions/runs/1" in c
                            for c in self.webhook.contents()), self.webhook.contents())

    def test_github_actions_masks_before_a_config_error(self):
        target = "%s:99999" % SECRET_HOST
        proc = self.run_probe(target, **self.GITHUB)
        self.assertExit(proc, 2)
        self.assertTrue(proc.stdout.startswith("::add-mask::"), proc.stdout)
        self.assertNotIn(SECRET_HOST, proc.stderr)

    def test_delivery_error_text_is_redacted(self):
        dead = closed_port()
        hook = "http://127.0.0.1:%d/api/webhooks/%s/%s" % (dead, WEBHOOK_ID, WEBHOOK_TOKEN)
        target = "127.0.0.1:%d" % closed_port()
        proc = self.run_probe(target, webhook=hook, HOST_PROBE_ATTEMPTS="1")
        self.assertExit(proc, 1)
        self.assertRegex(proc.stderr, r"::error::could not deliver the down message: \w+(Error)?")
        body = proc.stdout + proc.stderr
        for value in (hook, WEBHOOK_TOKEN, WEBHOOK_ID, str(dead), "/api/webhooks"):
            self.assertNotIn(value, body)
        self.assertFalse(self.state.exists())

    def test_http_error_text_is_redacted(self):
        self.webhook.status = 500
        target = "127.0.0.1:%d" % closed_port()
        proc = self.run_probe(target, HOST_PROBE_ATTEMPTS="1", **self.GITHUB)
        self.assertExit(proc, 1)
        self.assertIn("HTTPError", proc.stderr)
        self.assertNoSecret(proc, target, masked=True)


# --- workflow structure ------------------------------------------------------------


def workflow_text():
    return WORKFLOW.read_text(encoding="utf-8")


def code_lines(text):
    """Lines that are not comments (the header comment may name forbidden triggers)."""
    return [line for line in text.splitlines() if not line.lstrip().startswith("#")]


class WorkflowTextTest(unittest.TestCase):
    """Raw-text assertions; need no YAML parser."""

    def test_files_exist(self):
        self.assertTrue(WORKFLOW.is_file(), WORKFLOW)
        self.assertTrue(SCRIPT.is_file(), SCRIPT)

    def test_no_forbidden_trigger(self):
        code = "\n".join(code_lines(workflow_text()))
        for trigger in ("push", "pull_request", "pull_request_target", "workflow_run",
                        "workflow_call", "repository_dispatch", "issue_comment"):
            self.assertIsNone(re.search(r"(?m)^\s*%s\s*:" % trigger, code), trigger)
            self.assertIsNone(re.search(r"\[[^\]]*\b%s\b" % trigger, code), trigger)

    def test_secrets_only_as_env_values(self):
        lines = workflow_text().splitlines()
        secret_lines = [line for line in lines if "secrets." in line and not line.lstrip().startswith("#")]
        self.assertEqual(len(secret_lines), 2, secret_lines)
        for line in secret_lines:
            self.assertRegex(line, r"^\s+HOST_PROBE_[A-Z_]+: \$\{\{ secrets\.HOST_PROBE_[A-Z_]+ \}\}\s*$")
        names = sorted(re.findall(r"secrets\.([A-Z_]+)", "\n".join(secret_lines)))
        self.assertEqual(names, ["HOST_PROBE_TARGET", "HOST_PROBE_WEBHOOK_URL"])

    def test_no_literal_host_ip_or_url(self):
        text = workflow_text()
        self.assertNotIn("://", text)
        self.assertIsNone(re.search(r"(?<![\d.])\d{1,3}(\.\d{1,3}){3}(?![\d.])", text))
        for line in code_lines(text):
            match = re.match(r"^\s*(?:-\s*)?uses:\s*(\S+)", line)
            if match:
                self.assertRegex(match.group(1), r"^actions/(checkout|cache/restore|cache/save)@v\d+$")

    def test_header_comment_documents_limits(self):
        header = "\n".join(line for line in workflow_text().splitlines()[:40] if line.startswith("#"))
        for phrase in ("Alertmanager", "delay", "60 days", "HOST_PROBE_TARGET",
                       "HOST_PROBE_WEBHOOK_URL", "drill=true"):
            self.assertIn(phrase, header)


@unittest.skipIf(yaml is None, "PyYAML is not installed; parsed workflow checks skipped")
class WorkflowStructureTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.doc = yaml.safe_load(workflow_text())

    def triggers(self):
        # YAML 1.1 parses the bare key `on` as the boolean True.
        return self.doc.get(True, self.doc.get("on"))

    def test_triggers_are_schedule_and_dispatch_only(self):
        self.assertEqual(set(self.triggers()), {"schedule", "workflow_dispatch"})

    def test_cron_every_15_minutes(self):
        crons = [entry["cron"] for entry in self.triggers()["schedule"]]
        self.assertEqual(crons, ["7,22,37,52 * * * *"])

    def test_drill_input(self):
        drill = self.triggers()["workflow_dispatch"]["inputs"]["drill"]
        self.assertEqual(drill["type"], "boolean")
        self.assertIs(drill["default"], False)
        self.assertEqual(set(self.triggers()["workflow_dispatch"]["inputs"]), {"drill"})

    def test_permissions_read_only(self):
        self.assertEqual(self.doc["permissions"], {"contents": "read"})
        for name, job in self.doc["jobs"].items():
            perms = job.get("permissions")
            if perms is None:
                continue
            self.assertIsInstance(perms, dict, name)
            self.assertNotIn("write", perms.values(), name)

    def test_concurrency_and_job_shape(self):
        self.assertEqual(self.doc["concurrency"], {"group": "host-down-probe", "cancel-in-progress": False})
        self.assertEqual(self.doc["name"], "Host-down probe")
        self.assertEqual(len(self.doc["jobs"]), 1)
        job = next(iter(self.doc["jobs"].values()))
        self.assertEqual(job["runs-on"], "ubuntu-latest")
        self.assertEqual(job["timeout-minutes"], 10)

    def steps(self):
        return next(iter(self.doc["jobs"].values()))["steps"]

    def test_no_expression_inside_run(self):
        runs = [step["run"] for step in self.steps() if "run" in step]
        self.assertEqual(runs, ["python3 backend/deploy/monitoring/host-probe/host_probe.py"])
        for run in runs:
            self.assertNotIn("${{", run)
            self.assertNotIn("secrets", run)

    def test_every_secret_reference_is_an_env_value(self):
        found = []

        def walk(node, path):
            if isinstance(node, dict):
                for key, value in node.items():
                    walk(value, path + [key])
            elif isinstance(node, list):
                for i, value in enumerate(node):
                    walk(value, path + [i])
            elif isinstance(node, str) and "secrets." in node:
                found.append(path)
                self.assertGreaterEqual(len(path), 2, path)
                self.assertEqual(path[-2], "env", "secret outside an env mapping at %s" % path)

        walk(self.doc, [])
        self.assertEqual(len(found), 2, found)

    def test_probe_step_env(self):
        probe = [step for step in self.steps() if "run" in step][0]
        env = probe["env"]
        self.assertEqual(env["HOST_PROBE_TARGET"], "${{ secrets.HOST_PROBE_TARGET }}")
        self.assertEqual(env["HOST_PROBE_WEBHOOK_URL"], "${{ secrets.HOST_PROBE_WEBHOOK_URL }}")
        self.assertEqual(env["HOST_PROBE_MODE"], "${{ vars.HOST_PROBE_MODE }}")
        self.assertEqual(env["HOST_PROBE_DRILL"], "${{ inputs.drill }}")
        self.assertEqual(env["HOST_PROBE_STATE_FILE"], "host-probe-state.json")

    def test_cache_restore_and_save(self):
        steps = self.steps()
        uses = [step.get("uses") for step in steps]
        self.assertEqual(uses[0], "actions/checkout@v4")
        self.assertEqual(steps[0]["with"]["sparse-checkout"], "backend/deploy/monitoring/host-probe")
        self.assertIs(steps[0]["with"]["persist-credentials"], False)
        restore = steps[uses.index("actions/cache/restore@v4")]
        save = steps[uses.index("actions/cache/save@v4")]
        self.assertLess(uses.index("actions/cache/restore@v4"), [i for i, s in enumerate(steps) if "run" in s][0])
        self.assertEqual(restore["with"]["path"], "host-probe-state.json")
        self.assertEqual(restore["with"]["restore-keys"], "host-probe-state-")
        self.assertTrue(restore["with"]["key"].startswith("host-probe-state-${{ github.run_id }}"))
        self.assertEqual(save["with"]["path"], "host-probe-state.json")
        self.assertEqual(save["with"]["key"], restore["with"]["key"])
        self.assertIn("always()", save["if"])
        self.assertIn("hashFiles('host-probe-state.json')", save["if"])
        self.assertEqual(uses.index("actions/cache/save@v4"), len(steps) - 1)


if __name__ == "__main__":
    unittest.main()
