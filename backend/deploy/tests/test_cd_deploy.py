"""Offline tests of two deploy-safety properties of .github/workflows/cd.yml.

No Docker, no runner, no network. Python 3.12 + PyYAML; bash for the stubbed runs:

    python -m unittest discover -s backend/deploy/tests -p "test_*.py"

1. Loki port per environment (QA finding M1).
   environments.tsv reserves a Loki port for each environment, and the isolation
   preflight refuses a deploy that resolves another environment's port. A GitHub
   Environment variable that nobody has set yet must not be what decides whether the
   first staging or production deploy passes, so cd.yml carries the per-environment
   default itself (an explicit `vars.LOKI_PORT` still wins). The workflow
   expressions are evaluated here, and the real preflight-isolation.sh is run with
   the result against stubbed `docker` and `ss`.

2. Log shipping is best effort (QA finding M4).
   The two compose steps of the deploy job bring the stack up through
   backend/deploy/compose-stack.sh. A collector (alloy, docker-socket-proxy) that
   cannot be pulled or started warns and does not fail the step; everything else
   stays fatal. compose-stack.sh is run against a stub `docker` that records its
   arguments and fails on request.
"""

import os
import pathlib
import re
import shutil
import subprocess
import tempfile
import unittest

import yaml

HERE = pathlib.Path(__file__).resolve().parent
DEPLOY = HERE.parent
REPO = DEPLOY.parent.parent
CD = REPO / ".github" / "workflows" / "cd.yml"
ENVIRONMENTS = DEPLOY / "environments.tsv"
PREFLIGHT = DEPLOY / "preflight-isolation.sh"
COMPOSE_STACK = DEPLOY / "compose-stack.sh"


def find_bash():
    if os.name == "nt":
        for cand in (r"C:\Program Files\Git\bin\bash.exe", r"C:\Program Files\Git\usr\bin\bash.exe"):
            if os.path.exists(cand):
                return cand
        return None  # the WSL launcher on PATH would run the stubs in another world
    return shutil.which("bash")


BASH = find_bash()


def posix(path):
    return pathlib.Path(path).as_posix()


def registry():
    rows = {}
    for line in ENVIRONMENTS.read_text(encoding="utf-8").splitlines():
        if not line.strip() or line.startswith("#") or line.startswith("environment\t"):
            continue
        env, deploy_dir, project, prefix, ports = line.split("\t")
        rows[env] = {"deploy_dir": deploy_dir, "project": project, "prefix": prefix,
                     "ports": ports.split(",")}
    return rows


def deploy_steps():
    doc = yaml.safe_load(CD.read_text(encoding="utf-8"))
    return doc["jobs"]["deploy"]["steps"]


def step(name_prefix):
    found = [s for s in deploy_steps() if str(s.get("name", "")).startswith(name_prefix)]
    assert len(found) == 1, f"expected exactly one step starting {name_prefix!r}, found {len(found)}"
    return found[0]


# --------------------------------------------------------------------------
# a just-enough evaluator for the one expression shape used for LOKI_PORT:
#   ${{ vars.X || (<ref> == 'a' && 'p') || (<ref> == 'b' && 'q') || 'default' }}
# --------------------------------------------------------------------------

def split_top_level(text, sep):
    parts, depth, cur, i = [], 0, [], 0
    in_quote = False
    while i < len(text):
        c = text[i]
        if c == "'":
            in_quote = not in_quote
        if not in_quote:
            if c == "(":
                depth += 1
            elif c == ")":
                depth -= 1
            elif depth == 0 and text.startswith(sep, i):
                parts.append("".join(cur).strip())
                cur = []
                i += len(sep)
                continue
        cur.append(c)
        i += 1
    parts.append("".join(cur).strip())
    return parts


def evaluate(expression, refs):
    """Evaluate ${{ ... }} with `refs` mapping reference names (vars.X,
    needs.resolve.outputs.environment) to strings; '' is falsy like in Actions."""
    inner = re.fullmatch(r"\$\{\{\s*(.*?)\s*\}\}", expression.strip(), re.S)
    assert inner, f"not a single ${{{{ }}}} expression: {expression!r}"
    return eval_or(inner.group(1), refs)


def eval_or(text, refs):
    value = ""
    for operand in split_top_level(text, "||"):
        value = eval_and(operand, refs)
        if value:
            return value
    return value


def eval_and(text, refs):
    text = text.strip()
    if text.startswith("(") and text.endswith(")") and split_top_level(text, "&&") == [text]:
        return eval_or(text[1:-1], refs)
    parts = split_top_level(text, "&&")
    value = ""
    for part in parts:
        value = eval_atom(part, refs)
        if not value:
            return value
    return value


def eval_atom(text, refs):
    text = text.strip()
    if text.startswith("(") and text.endswith(")"):
        return eval_or(text[1:-1], refs)
    m = re.fullmatch(r"(\S+)\s*==\s*'([^']*)'", text)
    if m:
        return "true" if refs.get(m.group(1), "") == m.group(2) else ""
    m = re.fullmatch(r"'([^']*)'", text)
    if m:
        return m.group(1)
    if re.fullmatch(r"[A-Za-z_][\w.]*", text):
        return refs.get(text, "")
    raise AssertionError(f"expression operand not modelled: {text!r}")


def loki_expressions():
    """Every LOKI_PORT env entry of every step of the deploy job."""
    found = []
    for s in deploy_steps():
        env = s.get("env") or {}
        if "LOKI_PORT" in env:
            found.append((s["name"], env["LOKI_PORT"]))
    return found


class EvaluatorTests(unittest.TestCase):
    """The evaluator carries the M1 tests: pin it on shapes it must get right."""

    def test_or_and_precedence_and_empty_strings(self):
        refs = {"vars.X": "", "e": "b"}
        self.assertEqual(evaluate("${{ vars.X || (e == 'a' && '1') || (e == 'b' && '2') || '3' }}", refs), "2")
        self.assertEqual(evaluate("${{ vars.X || (e == 'a' && '1') || (e == 'b' && '2') || '3' }}", dict(refs, e="c")), "3")
        self.assertEqual(evaluate("${{ vars.X || (e == 'a' && '1') || '3' }}", dict(refs, **{"vars.X": "9"})), "9")
        self.assertEqual(evaluate("${{ vars.X || '' }}", refs), "")

    def test_evaluator_refuses_what_it_does_not_model(self):
        with self.assertRaises(AssertionError):
            evaluate("${{ format('{0}', vars.X) }}", {})


class LokiPortDefaultTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.rows = registry()
        cls.expressions = loki_expressions()

    def resolve(self, expression, environment, var=""):
        return evaluate(expression, {"vars.LOKI_PORT": var,
                                     "needs.resolve.outputs.environment": environment})

    def loki_port_of_row(self, environment):
        ports = [p for p in self.rows[environment]["ports"] if 3100 <= int(p) <= 3199]
        self.assertEqual(len(ports), 1)
        return ports[0]

    def test_the_isolation_preflight_and_the_env_file_step_both_set_it(self):
        names = [n for n, _ in self.expressions]
        self.assertEqual(len(names), 2, names)
        self.assertTrue(any(n.startswith("Isolation preflight") for n in names))
        self.assertTrue(any(n.startswith("Write environment file") for n in names))

    def test_with_no_variable_each_environment_resolves_its_registry_row(self):
        for name, expression in self.expressions:
            for environment in ("dev", "staging", "production"):
                with self.subTest(step=name, environment=environment):
                    self.assertEqual(self.resolve(expression, environment),
                                     self.loki_port_of_row(environment))

    def test_an_explicit_variable_still_overrides(self):
        for name, expression in self.expressions:
            for environment in ("dev", "staging", "production"):
                with self.subTest(step=name, environment=environment):
                    self.assertEqual(self.resolve(expression, environment, var="4999"), "4999")

    def test_an_unknown_environment_falls_back_to_the_dev_port_like_the_other_ports(self):
        for name, expression in self.expressions:
            with self.subTest(step=name):
                self.assertEqual(self.resolve(expression, "scratch"), self.loki_port_of_row("dev"))

    def test_test_cloud_resolves_its_registry_row_with_no_variable_set(self):
        for name, expression in self.expressions:
            with self.subTest(step=name):
                self.assertEqual(self.resolve(expression, "test-cloud"), "3130")
                self.assertEqual(self.resolve(expression, "test-cloud"), self.loki_port_of_row("test-cloud"))
                self.assertEqual(self.resolve(expression, "test-cloud", var="4999"), "4999")

    def test_the_two_expressions_are_identical(self):
        self.assertEqual(len({e for _, e in self.expressions}), 1, self.expressions)

    def test_the_old_default_is_what_broke_staging_and_production(self):
        old = "${{ vars.LOKI_PORT || '3100' }}"
        for environment in ("staging", "production"):
            self.assertNotEqual(self.resolve(old, environment), self.loki_port_of_row(environment))


@unittest.skipUnless(BASH, "bash is not available")
class PreflightWithResolvedPortTests(unittest.TestCase):
    """The real preflight-isolation.sh, offline: stubbed docker and ss see an empty host."""

    @classmethod
    def setUpClass(cls):
        cls.rows = registry()
        cls.tmp = tempfile.TemporaryDirectory()
        cls.bindir = pathlib.Path(cls.tmp.name) / "bin"
        cls.bindir.mkdir()
        for name in ("docker", "ss"):
            path = cls.bindir / name
            # docker: nothing runs, nothing is published. ss: nothing listens.
            path.write_text("#!/usr/bin/env bash\nexit 0\n", encoding="utf-8", newline="\n")
            path.chmod(0o755)
        cls.expressions = loki_expressions()
        # The script reads environments.tsv next to itself. Run copies with LF line
        # endings: a Windows checkout with autocrlf has CRLF in the tsv, and the
        # trailing CR would hide the last (Loki) port of each row from the check.
        cls.scripts = pathlib.Path(cls.tmp.name) / "scripts"
        cls.scripts.mkdir()
        for src in (PREFLIGHT, ENVIRONMENTS):
            text = src.read_text(encoding="utf-8").replace("\r\n", "\n")
            (cls.scripts / src.name).write_text(text, encoding="utf-8", newline="\n")

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def run_preflight(self, environment, loki_port, ports_of=None):
        """`ports_of` names the registry row whose ports are claimed (default: the
        environment's own), so a test can deploy one environment with another's ports."""
        row = self.rows[environment]
        ports = [p for p in self.rows[ports_of or environment]["ports"]
                 if not 3100 <= int(p) <= 3199] + [str(loki_port)]
        labels = [f"port{i}:{p}" for i, p in enumerate(ports[:-1])] + [f"loki:{ports[-1]}"]
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GITHUB_", "ISOLATION_"))}
        env["PATH"] = posix(self.bindir) + os.pathsep + env.get("PATH", "")
        env.update({
            "DEPLOY_ENVIRONMENT": environment,
            "RPG_DEPLOY_DIR": row["deploy_dir"],
            "COMPOSE_PROJECT_NAME": row["project"],
            "COMPOSE_NAME_PREFIX": row["prefix"],
            "ISOLATION_PORTS": " ".join(labels),
        })
        script = self.scripts / PREFLIGHT.name
        return subprocess.run([BASH, posix(script)], capture_output=True, text=True, env=env)

    def resolved(self, expression, environment):
        return evaluate(expression, {"vars.LOKI_PORT": "",
                                     "needs.resolve.outputs.environment": environment})

    def test_preflight_passes_for_each_environment_with_no_variable_set(self):
        for name, expression in self.expressions:
            for environment in ("dev", "staging", "production"):
                with self.subTest(step=name, environment=environment):
                    proc = self.run_preflight(environment, self.resolved(expression, environment))
                    self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                    self.assertIn("isolation preflight OK", proc.stdout)

    def test_the_old_default_fails_preflight_for_staging_and_production(self):
        for environment in ("staging", "production"):
            with self.subTest(environment=environment):
                proc = self.run_preflight(environment, 3100)
                self.assertNotEqual(proc.returncode, 0)
                self.assertIn("reserved for environment 'dev'", proc.stdout)

    # ---- test-cloud (the cloud test VM) ----

    def test_test_cloud_passes_preflight_with_its_row_and_no_variable_set(self):
        row = self.rows["test-cloud"]
        self.assertEqual(row["deploy_dir"], "/opt/rpg-mmo-test-cloud")
        self.assertEqual(row["project"], "rpg-mmo-test-cloud")
        self.assertEqual(row["prefix"], "rpg-tc")
        for name, expression in self.expressions:
            with self.subTest(step=name):
                loki = self.resolved(expression, "test-cloud")
                self.assertEqual(loki, "3130")
                proc = self.run_preflight("test-cloud", loki)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                self.assertIn("isolation preflight OK", proc.stdout)

    def test_test_cloud_with_dev_default_ports_fails_preflight(self):
        proc = self.run_preflight("test-cloud", 3130, ports_of="dev")
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("reserved for environment 'dev'", proc.stdout)

    def test_test_cloud_with_dev_default_loki_port_fails_preflight(self):
        # What the expression resolved before the test-cloud arm existed.
        proc = self.run_preflight("test-cloud", 3100)
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("reserved for environment 'dev'", proc.stdout)


class RegistryDisjointTests(unittest.TestCase):
    """Rows must be pairwise disjoint. The preflight compares every row regardless of
    host, so test-cloud (a separate VM) is held to the same rule as the shared box."""

    @classmethod
    def setUpClass(cls):
        cls.rows = registry()

    def test_the_four_environments_are_registered(self):
        self.assertEqual(set(self.rows), {"dev", "staging", "production", "test-cloud"})

    def test_every_row_has_the_same_number_of_ports_in_the_same_order(self):
        counts = {env: len(row["ports"]) for env, row in self.rows.items()}
        self.assertEqual(len(set(counts.values())), 1, counts)
        self.assertEqual(counts["test-cloud"], 18)

    def test_no_row_repeats_a_port(self):
        for env, row in self.rows.items():
            with self.subTest(environment=env):
                self.assertEqual(len(row["ports"]), len(set(row["ports"])))

    def test_deploy_dir_project_prefix_and_ports_are_pairwise_disjoint(self):
        envs = sorted(self.rows)
        for i, a in enumerate(envs):
            for b in envs[i + 1:]:
                with self.subTest(a=a, b=b):
                    for key in ("deploy_dir", "project", "prefix"):
                        self.assertNotEqual(self.rows[a][key], self.rows[b][key], key)
                    shared = set(self.rows[a]["ports"]) & set(self.rows[b]["ports"])
                    self.assertEqual(shared, set())

    def test_test_cloud_is_offset_by_thirty_from_dev(self):
        dev, tc = self.rows["dev"]["ports"], self.rows["test-cloud"]["ports"]
        # Column order is the dev row's. Grafana moves by 3 (3001 -> 3004, the
        # existing +1/+2 pattern continued), Prometheus by 3 (9090 -> 9093); every
        # other column moves by exactly +30.
        by_three = {11, 12}
        for index, (d, t) in enumerate(zip(dev, tc)):
            with self.subTest(column=index):
                self.assertEqual(int(t) - int(d), 3 if index in by_three else 30)


# --------------------------------------------------------------------------
# resolve: environment mapping and the test-cloud guard
# --------------------------------------------------------------------------

def workflow():
    return yaml.safe_load(CD.read_text(encoding="utf-8"))


def workflow_triggers(doc):
    # PyYAML (YAML 1.1) reads the bare key `on` as boolean True.
    return doc["on"] if "on" in doc else doc[True]


def resolve_map_script():
    steps = [s for s in workflow()["jobs"]["resolve"]["steps"] if s.get("id") == "map"]
    assert len(steps) == 1
    return steps[0]["run"]


@unittest.skipUnless(BASH, "bash is not available")
class ResolveStepTests(unittest.TestCase):
    """The real `map` script of the resolve job, run with bash against temp output files."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.script = pathlib.Path(cls.tmp.name) / "map.sh"
        cls.script.write_text(resolve_map_script().replace("\r\n", "\n"), encoding="utf-8", newline="\n")

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def run_map(self, dispatch_env, ref_name, enabled=None, develop_target=None):
        """enabled=None leaves TEST_CLOUD_ENABLED unset (the variable was never created)."""
        root = pathlib.Path(self.tmp.name)
        out, summary = root / "output.txt", root / "summary.md"
        out.write_text("", encoding="utf-8")
        summary.write_text("", encoding="utf-8")
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("GITHUB_", "TEST_CLOUD_", "DISPATCH_", "REF_NAME", "DEVELOP_TARGET"))}
        env.update({"DISPATCH_ENV": dispatch_env, "REF_NAME": ref_name,
                    "GITHUB_OUTPUT": posix(out), "GITHUB_STEP_SUMMARY": posix(summary)})
        if enabled is not None:
            env["TEST_CLOUD_ENABLED"] = enabled
        if develop_target is not None:
            env["DEVELOP_TARGET"] = develop_target
        proc = subprocess.run([BASH, posix(self.script)], capture_output=True, text=True, env=env)
        outputs = dict(line.split("=", 1) for line in out.read_text(encoding="utf-8").splitlines() if "=" in line)
        return proc, outputs, summary.read_text(encoding="utf-8")

    LABELS = {"dev": '["self-hosted","dev"]',
              "staging": '["self-hosted","staging"]',
              "production": '["self-hosted","production"]'}
    # Staging, release and explicit dispatch mappings are unchanged.
    EXISTING = [
        ("", "staging", "staging"),
        ("", "release-1.2", "production"),
        ("dev", "feature/x", "dev"),
        ("staging", "feature/x", "staging"),
        ("production", "feature/x", "production"),
    ]

    def test_existing_environments_map_as_before_whether_or_not_the_variable_exists(self):
        for enabled in (None, "", "true", "false"):
            for dispatch, ref, expected in self.EXISTING:
                with self.subTest(enabled=enabled, dispatch=dispatch, ref=ref):
                    proc, out, _ = self.run_map(dispatch, ref, enabled)
                    self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                    self.assertEqual(out["environment"], expected)
                    self.assertEqual(out["runner_labels"], self.LABELS[expected])
                    self.assertEqual(out["deploy_enabled"], "true")
                    self.assertNotIn("::notice", proc.stdout)
                    self.assertNotIn("::error", proc.stdout)

    def test_existing_environments_keep_the_deploying_summary_line(self):
        _, _, summary = self.run_map("dev", "develop", None)
        self.assertEqual(summary.strip(),
                         "Deploying ref 'develop' to 'dev' on runner " + self.LABELS["dev"])

    def test_test_cloud_is_skipped_with_a_notice_until_the_variable_is_exactly_true(self):
        for enabled in (None, "", "false", "TRUE", "True", "1", "yes", " true"):
            with self.subTest(enabled=enabled):
                proc, out, summary = self.run_map("test-cloud", "develop", enabled)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                self.assertEqual(out["environment"], "test-cloud")
                self.assertEqual(out["runner_labels"], '["self-hosted","test-cloud"]')
                self.assertEqual(out["deploy_enabled"], "false")
                self.assertIn("::notice::test-cloud deploy skipped", proc.stdout)
                self.assertIn("TEST_CLOUD_ENABLED", proc.stdout)
                self.assertNotIn("::error", proc.stdout)
                self.assertNotIn("::error", proc.stderr)
                self.assertIn("Skipped", summary)

    def test_test_cloud_deploys_when_the_variable_is_true(self):
        proc, out, summary = self.run_map("test-cloud", "develop", "true")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertEqual(out["environment"], "test-cloud")
        self.assertEqual(out["runner_labels"], '["self-hosted","test-cloud"]')
        self.assertEqual(out["deploy_enabled"], "true")
        self.assertNotIn("::notice", proc.stdout)
        self.assertIn("Deploying ref 'develop' to 'test-cloud'", summary)

    def test_develop_defaults_to_test_cloud_and_can_explicitly_target_dev(self):
        for target, expected in ((None, "test-cloud"), ("", "test-cloud"),
                                 ("test-cloud", "test-cloud"), ("dev", "dev")):
            with self.subTest(target=target):
                proc, out, _ = self.run_map("", "develop", "true", target)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                self.assertEqual(out["environment"], expected)
                self.assertEqual(out["runner_labels"], f'["self-hosted","{expected}"]')
                self.assertEqual(out["deploy_enabled"], "true")

    def test_develop_without_enable_variable_skips_with_summary(self):
        proc, out, summary = self.run_map("", "develop")
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(out["environment"], "test-cloud")
        self.assertEqual(out["deploy_enabled"], "false")
        self.assertIn("TEST_CLOUD_ENABLED", summary)
        self.assertIn("::notice::", proc.stdout)

    def test_invalid_develop_target_fails_but_dispatch_still_wins(self):
        for target in ("staging", "production", "DEV", "garbage"):
            with self.subTest(target=target):
                proc, _, _ = self.run_map("", "develop", "true", target)
                self.assertEqual(proc.returncode, 1)
                self.assertIn("::error::invalid DEVELOP_TARGET", proc.stdout)
                proc, out, _ = self.run_map("dev", "develop", "true", target)
                self.assertEqual(proc.returncode, 0, proc.stderr)
                self.assertEqual(out["environment"], "dev")

    def test_unknown_environment_and_unknown_ref_still_fail(self):
        proc, _, _ = self.run_map("scratch", "develop", "true")
        self.assertEqual(proc.returncode, 1)
        self.assertIn("::error::unknown environment 'scratch'", proc.stdout)
        proc, _, _ = self.run_map("", "feature/x", "true")
        self.assertEqual(proc.returncode, 1)
        self.assertIn("::error::no environment mapping for ref 'feature/x'", proc.stdout)


class DeployGuardWiringTests(unittest.TestCase):
    """How the workflow connects the resolve output to the jobs that deploy."""

    GUARD = "needs.resolve.outputs.deploy_enabled == 'true'"
    HOLD_GUARD = GUARD + " && needs.deploy-hold.outputs.held != 'true'"

    @classmethod
    def setUpClass(cls):
        cls.doc = workflow()
        cls.jobs = cls.doc["jobs"]

    def test_resolve_exposes_deploy_enabled_and_reads_the_repository_variable(self):
        self.assertEqual(self.jobs["resolve"]["outputs"]["deploy_enabled"],
                         "${{ steps.map.outputs.deploy_enabled }}")
        env = [s for s in self.jobs["resolve"]["steps"] if s.get("id") == "map"][0]["env"]
        self.assertEqual(env["TEST_CLOUD_ENABLED"], "${{ vars.TEST_CLOUD_ENABLED }}")
        self.assertEqual(env["DEVELOP_TARGET"], "${{ vars.DEVELOP_TARGET }}")
        # The guard decides in resolve, which is bound to no Environment.
        self.assertNotIn("environment", self.jobs["resolve"])

    def test_db_migrate_and_deploy_carry_exactly_the_guard(self):
        for job in ("db-migrate", "deploy"):
            with self.subTest(job=job):
                self.assertEqual(str(self.jobs[job]["if"]).strip(), self.HOLD_GUARD)
                self.assertIn("deploy-hold", self.jobs[job]["needs"])

    def test_db_migrate_and_deploy_recheck_the_hold_after_approval(self):
        for job in ("db-migrate", "deploy"):
            with self.subTest(job=job):
                steps = self.jobs[job]["steps"]
                names = [st.get("name") for st in steps]
                recheck = names.index("Re-check measurement hold after approval")
                self.assertEqual(names[recheck - 1], "Assert the checkout is complete")
                self.assertEqual(names[recheck - 2], "Checkout")
                step = steps[recheck]
                self.assertEqual(step["env"]["DEPLOY_HOLD_FILE"], "${{ vars.DEPLOY_HOLD_FILE }}")
                self.assertIn("bash backend/deploy/deploy-hold.sh", step["run"])
                self.assertIn("exit 1", step["run"])

    def test_hold_runs_before_environment_approval_on_the_target_runner(self):
        job = self.jobs["deploy-hold"]
        self.assertEqual(job["needs"], ["resolve"])
        self.assertEqual(job["if"], self.GUARD)
        self.assertNotIn("environment", job)
        self.assertEqual(job["timeout-minutes"], 5)
        self.assertEqual(job["runs-on"], "${{ fromJSON(needs.resolve.outputs.runner_labels) }}")
        self.assertEqual(job["outputs"], {"held": "${{ steps.hold.outputs.held }}",
                                          "hold_reason": "${{ steps.hold.outputs.hold_reason }}"})
        checkout, check = job["steps"]
        self.assertEqual(checkout["with"]["sparse-checkout"], "backend/deploy/deploy-hold.sh")
        self.assertFalse(checkout["with"]["sparse-checkout-cone-mode"])
        # The sparse checkout must not land in the workspace root shared with
        # db-migrate and deploy (run 49273591079 lost backup.sh that way).
        self.assertEqual(checkout["with"]["path"], "deploy-hold-src")
        self.assertEqual(check["env"]["DEPLOY_HOLD_FILE"], "${{ vars.DEPLOY_HOLD_FILE }}")
        self.assertEqual(check["run"], "bash deploy-hold-src/backend/deploy/deploy-hold.sh")

    def test_host_jobs_reset_a_leftover_sparse_checkout_before_checkout(self):
        for name in ("db-migrate", "deploy"):
            with self.subTest(job=name):
                steps = self.jobs[name]["steps"]
                names = [s.get("name") for s in steps]
                reset = names.index("Reset sparse checkout in the workspace")
                self.assertEqual(names[reset + 1], "Checkout")
                self.assertIn('rm -rf', steps[reset]["run"])
                self.assertEqual(names[reset + 2], "Assert the checkout is complete")

    def test_alert_suppresses_disabled_and_held_runs_but_reports_hold_check_failure(self):
        job = self.jobs["alert"]
        self.assertIn("deploy-hold", job["needs"])
        self.assertIn("always()", job["if"])
        # != 'false', not == 'true': a failed resolve leaves deploy_enabled empty and
        # must still open the cd-red issue.
        self.assertIn("needs.resolve.outputs.deploy_enabled != 'false' && needs.deploy-hold.outputs.held != 'true'", job["if"])
        # No success() gate: a failed hold check leaves held empty and deploy skipped,
        # which the red-alert script treats as a failed deployment.
        self.assertNotIn("success()", job["if"])

    def test_the_guard_is_true_for_every_existing_environment(self):
        for environment in ("dev", "staging", "production"):
            with self.subTest(environment=environment):
                refs = {"needs.resolve.outputs.deploy_enabled": "true",
                        "needs.resolve.outputs.environment": environment}
                self.assertTrue(evaluate("${{ " + self.GUARD + " }}", refs))

    def test_the_guard_is_false_when_disabled(self):
        refs = {"needs.resolve.outputs.deploy_enabled": "false"}
        self.assertFalse(evaluate("${{ " + self.GUARD + " }}", refs))

    def test_post_deploy_smoke_keeps_its_own_condition_and_depends_on_deploy(self):
        job = self.jobs["post-deploy-smoke"]
        self.assertEqual(str(job["if"]).strip(), "needs.deploy.outputs.deploy_mode != 'k8s'")
        self.assertIn("deploy", job["needs"])

    def test_the_jobs_that_deploy_still_run_on_the_resolved_runner_and_environment(self):
        for job in ("db-migrate", "deploy", "post-deploy-smoke"):
            with self.subTest(job=job):
                self.assertEqual(self.jobs[job]["runs-on"],
                                 "${{ fromJSON(needs.resolve.outputs.runner_labels) }}")
        for job in ("db-migrate", "deploy"):
            self.assertEqual(self.jobs[job]["environment"], "${{ needs.resolve.outputs.environment }}")

    def test_only_resolve_and_the_trigger_job_read_the_enable_variables(self):
        for name, job in self.jobs.items():
            text = yaml.safe_dump(job)
            if name in ("resolve", "trigger-test-cloud"):
                continue
            with self.subTest(job=name):
                self.assertNotIn("TEST_CLOUD_ENABLED", text)
                self.assertNotIn("TEST_CLOUD_AUTO_DEPLOY", text)

    def test_summary_reports_whether_the_deploy_was_enabled(self):
        job = self.jobs["summary"]
        run = job["steps"][0]["run"]
        self.assertIn("needs.resolve.outputs.deploy_enabled", run)
        self.assertIn("deploy-hold", job["needs"])
        self.assertIn("| deploy hold |", run)
        self.assertIn("| hold reason |", run)
        self.assertEqual(job["steps"][0]["env"]["HOLD_REASON"],
                         "${{ needs.deploy-hold.outputs.hold_reason }}")


class TriggersTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.doc = workflow()
        cls.on = workflow_triggers(cls.doc)

    def test_dispatch_offers_the_four_environments_with_dev_as_default(self):
        env = self.on["workflow_dispatch"]["inputs"]["environment"]
        self.assertEqual(env["options"], ["dev", "staging", "production", "test-cloud"])
        self.assertEqual(env["default"], "dev")
        self.assertEqual(env["type"], "choice")

    def test_push_branches_are_unchanged_and_there_is_no_pull_request_trigger(self):
        self.assertEqual(self.on["push"]["branches"], ["develop", "staging", "release-*"])
        self.assertNotIn("pull_request", self.on)
        self.assertNotIn("pull_request_target", self.on)

    def test_the_bundle_is_built_on_a_pinned_ubuntu_not_latest(self):
        # The NativeAOT game server in the bundle links against the build host's
        # glibc and runs on the deploy hosts (`--migrate-only`, host mode). The
        # first test-cloud run (2026-12-10) failed on the Ubuntu 24.04 VM with
        # "version `GLIBC_2.43' not found" after ubuntu-latest moved to 26.04.
        self.assertEqual(self.doc["jobs"]["bundle"]["runs-on"], "ubuntu-24.04")

    def test_the_concurrency_group_gives_test_cloud_its_own(self):
        group = self.doc["concurrency"]["group"]
        self.assertEqual(group, "cd-${{ github.event.inputs.environment || "
                         "(github.ref_name == 'develop' && (vars.DEVELOP_TARGET || 'test-cloud')) || "
                         "(github.ref_name == 'staging' && 'staging') || 'production' }}")
        self.assertEqual(self.doc["concurrency"]["cancel-in-progress"],
                         "${{ !(vars.META_DEPLOY_ENABLED == 'true' && "
                         "github.ref == 'refs/heads/develop') }}")


class TriggerTestCloudJobTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.job = workflow()["jobs"]["trigger-test-cloud"]
        cls.condition = " ".join(str(cls.job["if"]).split())

    def evaluate(self, **refs):
        values = {"event": "push", "ref": "develop", "deploy": "success", "smoke": "skipped",
                  "enabled": "true", "auto": "true", "environment": "dev"}
        values.update(refs)
        c = self.condition
        # The condition is a plain && chain of comparisons; evaluate it clause by clause.
        table = {
            "always()": True,
            "github.event_name == 'push'": values["event"] == "push",
            "github.ref_name == 'develop'": values["ref"] == "develop",
            "needs.resolve.outputs.environment == 'dev'": values["environment"] == "dev",
            "needs.deploy.result == 'success'": values["deploy"] == "success",
            "needs.post-deploy-smoke.result != 'failure'": values["smoke"] != "failure",
            "needs.post-deploy-smoke.result != 'cancelled'": values["smoke"] != "cancelled",
            "vars.TEST_CLOUD_ENABLED == 'true'": values["enabled"] == "true",
            "vars.TEST_CLOUD_AUTO_DEPLOY == 'true'": values["auto"] == "true",
        }
        clauses = [x.strip() for x in c.split("&&")]
        self.assertEqual(sorted(clauses), sorted(table), clauses)
        return all(table[x] for x in clauses)

    def test_runs_after_a_green_develop_deploy_when_both_variables_are_true(self):
        self.assertTrue(self.evaluate())
        # dev runs DEPLOY_MODE=k8s, so the smoke job is skipped there: still fine.
        self.assertTrue(self.evaluate(smoke="skipped"))
        self.assertTrue(self.evaluate(smoke="success"))

    def test_does_not_run_otherwise(self):
        for override in ({"event": "workflow_dispatch"}, {"ref": "staging"}, {"deploy": "failure"},
                         {"deploy": "skipped"}, {"smoke": "failure"}, {"smoke": "cancelled"},
                         {"enabled": ""}, {"auto": ""}, {"auto": "false"},
                         {"environment": "test-cloud"}):
            with self.subTest(override=override):
                self.assertFalse(self.evaluate(**override))

    def test_needs_the_jobs_whose_results_it_reads(self):
        self.assertEqual(set(self.job["needs"]), {"resolve", "deploy", "post-deploy-smoke"})

    def test_dispatches_the_workflow_for_test_cloud_from_develop(self):
        runs = [s["run"] for s in self.job["steps"] if "run" in s]
        self.assertEqual(len(runs), 1)
        self.assertRegex(runs[0], r"gh workflow run cd\.yml\b")
        self.assertIn("--ref develop", runs[0])
        self.assertIn("-f environment=test-cloud", runs[0])
        env = [s for s in self.job["steps"] if "run" in s][0]["env"]
        self.assertEqual(env["GH_TOKEN"], "${{ github.token }}")

    def test_permissions_are_the_least_that_can_dispatch(self):
        self.assertEqual(self.job["permissions"], {"contents": "read", "actions": "write"})
        self.assertEqual(self.job["runs-on"], "ubuntu-latest")
        self.assertNotIn("environment", self.job)


# --------------------------------------------------------------------------
# M4: the collector is best effort
# --------------------------------------------------------------------------

STUB_DOCKER = r"""#!/usr/bin/env bash
# Records every call. `config --services` lists a fixed set of services.
# STUB_FAIL_UP: space-separated service names; an `up` naming any of them fails.
# STUB_FAIL_CONFIG: non-empty makes `config --services` fail.
echo "$*" >> "$STUB_LOG"
args=" $* "
case "$args" in
  *" config --environment"*)
    printf '%s\n' BIND_INTERNAL=127.0.0.1 DEPLOY_ENVIRONMENT=test-cloud INTERNAL_BIND_ALLOW=
    exit 0 ;;
  *" config --format json"*)
    printf '%s\n' '{"services":{"postgres":{"ports":[{"target":5432,"protocol":"tcp","host_ip":"127.0.0.1","published":"5462"}]}}}'
    exit 0 ;;
  *" ps --all --quiet"*)
    printf '%s\n' stub-postgres
    exit 0 ;;
  *" inspect stub-postgres "*)
    printf '%s\n' '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{"5432/tcp":[{"HostIp":"127.0.0.1","HostPort":"5462"}]}},"NetworkSettings":{"Ports":{"5432/tcp":[{"HostIp":"127.0.0.1","HostPort":"5462"}]}}}]'
    exit 0 ;;
  *" config --services"*)
    [ -z "${STUB_FAIL_CONFIG:-}" ] || { echo "config failed" >&2; exit 1; }
    printf '%s\n' postgres postgres-game postgres-game-roles nakama redis lgtm docker-socket-proxy alloy gateway
    exit 0 ;;
  *" up "*)
    for s in ${STUB_FAIL_UP:-}; do
      case "$args" in
        *" $s "*) echo "Error response from daemon: pull access denied for $s" >&2; exit 18 ;;
      esac
    done
    exit 0 ;;
esac
exit 0
"""

COLLECTOR = {"alloy", "docker-socket-proxy"}


@unittest.skipUnless(BASH, "bash is not available")
class CollectorIsBestEffortTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        root = pathlib.Path(self.tmp.name)
        self.bindir = root / "bin"
        self.bindir.mkdir()
        path = self.bindir / "docker"
        path.write_text(STUB_DOCKER, encoding="utf-8", newline="\n")
        path.chmod(0o755)
        self.log = root / "calls.log"
        self.summary = root / "summary.md"

    def run_stack(self, *up_flags, fail_up="", fail_config=False, monitoring="true", files=False):
        env = {k: v for k, v in os.environ.items() if not k.startswith("GITHUB_")}
        env["PATH"] = posix(self.bindir) + os.pathsep + env.get("PATH", "")
        env.update({
            "STUB_LOG": posix(self.log),
            "STUB_FAIL_UP": fail_up,
            "STUB_FAIL_CONFIG": "1" if fail_config else "",
            "MONITORING_ENABLED": monitoring,
            "GITHUB_STEP_SUMMARY": posix(self.summary),
            "RPG_DEPLOY_DIR": "/opt/rpg-mmo-test",
        })
        profile = "(--profile monitoring --profile realtime)" if monitoring != "false" else "()"
        file_args = "(-f docker-compose.yml -f docker-compose.agones.yml)" if files else "()"
        # The shape of the CD steps: set -euo pipefail, the arrays, the source, the call.
        script = (f"set -euo pipefail; file_args={file_args}; profile_args={profile}; "
                  f"source '{posix(COMPOSE_STACK)}'; compose_up_stack {' '.join(up_flags)}; "
                  "echo REACHED_END")
        return subprocess.run([BASH, "-c", script], capture_output=True, text=True, env=env)

    def calls(self):
        return self.log.read_text(encoding="utf-8").splitlines() if self.log.exists() else []

    def ups(self):
        return [c for c in self.calls() if " up " in f" {c} "]

    def test_everything_up_runs_the_stack_first_and_the_collector_second(self):
        proc = self.run_stack("--remove-orphans")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        ups = self.ups()
        self.assertEqual(len(ups), 2, ups)
        first, second = ups
        self.assertIn("--remove-orphans", first)
        for svc in COLLECTOR:
            self.assertNotIn(f" {svc}", f" {first.split(' up ')[1]}")
        for svc in ("postgres", "postgres-game", "nakama", "redis", "lgtm", "gateway"):
            self.assertRegex(first, rf"(^| ){svc}( |$)")
        self.assertTrue(second.endswith("up -d alloy docker-socket-proxy"), second)
        self.assertIn("REACHED_END", proc.stdout)
        self.assertNotIn("::warning", proc.stdout)

    def test_a_collector_that_cannot_be_pulled_warns_and_the_step_succeeds(self):
        for failing in ("alloy", "docker-socket-proxy"):
            with self.subTest(failing=failing):
                self.log.unlink(missing_ok=True)
                self.summary.unlink(missing_ok=True)
                proc = self.run_stack("--remove-orphans", fail_up=failing)
                self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
                self.assertIn("REACHED_END", proc.stdout)
                self.assertIn("::warning title=Log collector not started::", proc.stdout)
                self.assertIn("Retry: cd /opt/rpg-mmo-test/deploy && docker compose --profile monitoring up -d "
                              "alloy docker-socket-proxy", proc.stdout)
                self.assertIn("pull access denied", proc.stderr)
                self.assertEqual(len(self.ups()), 2)
                text = self.summary.read_text(encoding="utf-8")
                self.assertIn("log collector", text)
                self.assertIn("up -d alloy docker-socket-proxy", text)

    def test_a_failure_of_the_game_or_data_services_or_lgtm_still_fails_the_step(self):
        for failing in ("lgtm", "gateway", "postgres-game", "nakama"):
            with self.subTest(failing=failing):
                self.log.unlink(missing_ok=True)
                proc = self.run_stack("--remove-orphans", fail_up=failing)
                self.assertNotEqual(proc.returncode, 0, proc.stdout)
                self.assertNotIn("REACHED_END", proc.stdout)
                self.assertEqual(len(self.ups()), 1, "the collector must not be tried after a fatal failure")

    def test_a_failing_config_listing_fails_the_step(self):
        proc = self.run_stack(fail_config=True)
        self.assertNotEqual(proc.returncode, 0)
        self.assertEqual(self.ups(), [])

    def test_with_monitoring_off_the_collector_is_not_started_at_all(self):
        proc = self.run_stack("--remove-orphans", monitoring="false")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        ups = self.ups()
        self.assertEqual(len(ups), 1)
        self.assertNotIn("alloy", ups[0])
        self.assertNotIn("--profile monitoring", ups[0])

    def test_compose_file_arguments_are_passed_to_both_commands(self):
        proc = self.run_stack("--remove-orphans", files=True)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        for call in self.ups():
            self.assertTrue(call.startswith("compose -f docker-compose.yml -f docker-compose.agones.yml"), call)

    def test_the_script_is_valid_bash(self):
        proc = subprocess.run([BASH, "-n", posix(COMPOSE_STACK)], capture_output=True, text=True)
        self.assertEqual(proc.returncode, 0, proc.stderr)


class CdStepsUseTheHelperTests(unittest.TestCase):
    """The workflow must call the helper; a bare `up -d` would undo the point of it."""

    STEPS = ("Start the data tier", "Start / update the stack")

    def test_both_compose_steps_source_the_helper_and_call_it(self):
        for name in self.STEPS:
            with self.subTest(step=name):
                run = step(name)["run"]
                self.assertIn("backend/deploy/compose-stack.sh", run)
                self.assertRegex(run, r"(?m)^\s*compose_up_stack\b")

    def test_neither_step_runs_a_bare_compose_up(self):
        for name in self.STEPS:
            with self.subTest(step=name):
                code = "\n".join(l for l in step(name)["run"].splitlines() if not l.lstrip().startswith("#"))
                self.assertNotRegex(code, r"docker compose[^\n]*\bup\b",
                                    "a direct `docker compose up` bypasses the best-effort collector")

    def test_the_stack_step_keeps_remove_orphans_and_the_data_tier_does_not_gain_it(self):
        self.assertRegex(step("Start / update the stack")["run"], r"compose_up_stack --remove-orphans")
        lines = step("Start the data tier")["run"].splitlines()
        code = "\n".join(l for l in lines if not l.lstrip().startswith("#"))
        self.assertNotIn("--remove-orphans", code)

    def test_the_deploy_step_for_k8s_receives_the_environment(self):
        env = step("Deploy to Kubernetes")["env"]
        self.assertEqual(env.get("DEPLOY_ENVIRONMENT"), "${{ needs.resolve.outputs.environment }}")

    def test_every_step_that_runs_dev_up_receives_it(self):
        ran = 0
        for s in deploy_steps():
            if re.search(r"(?m)^\s*\./dev-up\.sh\b", str(s.get("run", ""))):
                ran += 1
                with self.subTest(step=s.get("name")):
                    self.assertEqual((s.get("env") or {}).get("DEPLOY_ENVIRONMENT"),
                                     "${{ needs.resolve.outputs.environment }}")
        self.assertGreaterEqual(ran, 1)


if __name__ == "__main__":
    unittest.main()
