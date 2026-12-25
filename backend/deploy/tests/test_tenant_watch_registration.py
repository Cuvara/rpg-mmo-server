"""Offline lifecycle tests using the real tenant scripts and a Docker shim."""
import json
import os
import shlex
import shutil
import subprocess
import unittest
from pathlib import Path


BASH = shutil.which("bash")
DEPLOY = Path(__file__).resolve().parents[1]


@unittest.skipUnless(BASH, "bash is required")
class TenantWatchRegistrationTests(unittest.TestCase):
    def bash(self, script):
        # Send LF bytes on stdin: Windows text pipes add CRLF and bash.exe -c
        # wrappers can consume quotes/expand variables before bash receives them.
        result = subprocess.run(
            [BASH, "-s"], input=script.replace("\r\n", "\n").encode(),
            capture_output=True,
        )
        self.assertEqual(result.returncode, 0, (result.stdout + result.stderr).decode())
        return result.stdout.decode()

    def bash_result(self, script):
        # Like bash, but returns (returncode, output) without asserting success.
        result = subprocess.run(
            [BASH, "-s"], input=script.replace("\r\n", "\n").encode(),
            capture_output=True,
        )
        return result.returncode, (result.stdout + result.stderr).decode()

    def setUp(self):
        # Let bash allocate its own paths, including when Windows uses WSL bash.
        self.work = self.bash("mktemp -d\n").strip()
        self.assertTrue(self.work, "bash did not return a fixture directory")
        self.addCleanup(self.bash, "rm -rf -- " + shlex.quote(self.work) + "\n")
        deploy = DEPLOY.as_posix()
        if os.name == "nt":
            deploy = self.bash(
                "set -eu\n"
                + "native=" + shlex.quote(deploy) + "\n"
                + 'if command -v cygpath >/dev/null 2>&1; then cygpath -u "$native"\n'
                + 'elif command -v wslpath >/dev/null 2>&1; then wslpath -u "$native"\n'
                + 'else cd -- "$native" && pwd -P; fi\n'
            ).strip()
        self.deploy = deploy
        # Tenant secrets are age-encrypted at rest, so every tenant.sh call needs
        # an identity. Create ONE throwaway identity and age command pair here
        # (real age when installed, else the offline shim) and export it to every
        # later shell call, exactly as the shell suites do. The identity checks
        # in tenant/secrets.sh stay fully active.
        age_setup = self.bash(
            "set -eu\n"
            + "source " + shlex.quote(deploy + "/tests/tenant/fake-age.sh") + "\n"
            + "tenant_test_secrets_setup " + shlex.quote(self.work) + "\n"
            + 'printf "TENANT_AGE_CMD=%s\\n" "$TENANT_AGE_CMD"\n'
            + 'printf "TENANT_AGE_KEYGEN_CMD=%s\\n" "$TENANT_AGE_KEYGEN_CMD"\n'
        )
        age = dict(line.split("=", 1) for line in age_setup.splitlines() if line.startswith("TENANT_AGE_"))
        self.assertEqual(set(age), {"TENANT_AGE_CMD", "TENANT_AGE_KEYGEN_CMD"}, age_setup)
        variables = dict(
            TENANT_SECRETS_IDENTITY=self.work + "/identity",
            TENANT_RUNTIME_DIR=self.work + "/runtime",
            TENANT_RUNTIME_FS_CHECK="skip",
            TENANT_AGE_CMD=age["TENANT_AGE_CMD"],
            TENANT_AGE_KEYGEN_CMD=age["TENANT_AGE_KEYGEN_CMD"],
            TENANT_STATE_DIR=self.work + "/state",
            TENANT_WATCH_DIR=self.work + "/watch",
            TENANT_DEPLOY_ROOT=self.work + "/deploy",
            TENANT_ENVIRONMENTS_TSV=self.work + "/environments.tsv",
            TENANT_ENV_EXAMPLE=self.work + "/env.example",
            # The tree's deploy .env: absent by default so a real one never leaks in.
            TENANT_DEPLOY_ENV_FILE=self.work + "/deploy.env",
            TENANT_PREFLIGHT="skip", TENANT_PLUGIN_CHECK="skip",
            TENANT_WATCH_TEST_WORK=self.work,
        )
        self.exports = " ".join(f"export {key}={shlex.quote(value)};" for key, value in variables.items())
        self.shell('mkdir -p ' + shlex.quote(self.work + '/bin') + '; '
                   + "cp " + shlex.quote(deploy + "/.env.example") + ' ' + shlex.quote(self.work + '/env.example') + '; '
                   + "cp " + shlex.quote(deploy + "/environments.tsv") + ' ' + shlex.quote(self.work + '/environments.tsv'))
        self.shell(r'''cat > "$TENANT_WATCH_TEST_WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
w=$TENANT_WATCH_TEST_WORK
printf '%s\n' "$*" >> "$w/docker.log"
case "${1:-}" in
    volume|ps) exit 0 ;;
    inspect)
        if [[ ${2:-} == -f && ${3:-} == *.Mounts* ]]; then
            # tenant.sh check: the tenant-watch mounts as "source<TAB>destination"
            # lines, set per test by watch_mounts (no file: no mounts).
            cat "$w/mounts" 2>/dev/null || true
            exit 0
        fi
        if [[ ${2:-} == -f ]]; then
            # tenant.sh check: the tenant-watch container state, set per test.
            case "$(cat "$w/watch-mode" 2>/dev/null || echo missing)" in
                running) echo true ;;
                stopped) echo false ;;
                fail) echo 'Cannot connect to the Docker daemon' >&2; exit 125 ;;
                *) echo 'Error: No such object' >&2; exit 1 ;;
            esac
            exit 0
        fi
        echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]' ;;
    compose)
        case " $* " in
            *" config --environment "*) echo BIND_INTERNAL=127.0.0.1 ;;
            *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
            *" ps --all --quiet "*) echo fixture-container ;;
            *" ps "*) printf 'gateway\trunning\thealthy\n' ;;
            *" down "*)
                if [[ -e $TENANT_WATCH_DIR/acme.targets || -e $TENANT_WATCH_DIR/acme.json ]]; then echo present; else echo absent; fi >> "$w/down-watch.log" ;;
            *" up "*) exit 0 ;;
            *) exit 99 ;;
        esac ;;
    *) exit 99 ;;
esac
SHIM
chmod +x "$TENANT_WATCH_TEST_WORK/bin/docker"
# Runtime secret files are chowned to 65532 at start. A non-root operator needs
# `sudo -n` for that, and the offline fixture must not depend on the host's sudo
# policy: record nothing, change no owner, and let sudo run its command as is
# (same approach as tests/tenant/tenant_test.sh).
cat > "$TENANT_WATCH_TEST_WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
exit 0
SHIM
# `sudo -n -l <command>` is provision's permission probe for the chown it
# runs at start; it lists, never runs, the command. The listing is allowed
# unless the marker file sudo-list-refused exists (a refused listing, exit 1).
cat > "$TENANT_WATCH_TEST_WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == -n ]] || exit 1
shift
if [[ ${1:-} == -l ]]; then
    [[ ! -e $TENANT_WATCH_TEST_WORK/sudo-list-refused ]]
    exit
fi
exec "$@"
SHIM
chmod +x "$TENANT_WATCH_TEST_WORK/bin/chown" "$TENANT_WATCH_TEST_WORK/bin/sudo"
''')

    def shell(self, script):
        return self.bash(
            "set -euo pipefail; " + self.exports
            + ' export PATH="$TENANT_WATCH_TEST_WORK/bin:$PATH"; ' + script + "\n"
        )

    def tenant(self, *args):
        return self.shell("bash " + shlex.quote(self.deploy + "/tenant/tenant.sh")
                          + " " + shlex.join(args))

    def run_script(self, script):
        """Like bash() but never asserts: returns the CompletedProcess."""
        result = subprocess.run(
            [BASH, "-s"], input=script.replace("\r\n", "\n").encode(),
            capture_output=True,
        )
        return subprocess.CompletedProcess(
            result.args, result.returncode,
            result.stdout.decode().replace("\r\n", "\n"),
            result.stderr.decode().replace("\r\n", "\n"),
        )

    def tenant_run(self, *args, env=""):
        """Run tenant.sh with any exit status; returns the CompletedProcess."""
        return self.run_script(
            "set -euo pipefail; " + self.exports
            + ' export PATH="$TENANT_WATCH_TEST_WORK/bin:$PATH"; unset COMPOSE_NAME_PREFIX TENANT_PLATFORM_DIR; ' + env + " "
            + "bash " + shlex.quote(self.deploy + "/tenant/tenant.sh")
            + " " + shlex.join(args) + "\n"
        )

    def watch_mode(self, mode):
        """What the docker shim answers for the tenant-watch container."""
        self.shell('printf %s ' + shlex.quote(mode) + ' > "$TENANT_WATCH_TEST_WORK/watch-mode"')

    def watch_mounts(self, *pairs):
        """The (source, destination) mounts the docker shim reports for the watch."""
        text = "".join(f"{src}\t{dst}\n" for src, dst in pairs)
        self.shell('printf %s ' + shlex.quote(text) + ' > "$TENANT_WATCH_TEST_WORK/mounts"')

    def platform_tree(self, *tenants, registry_as_directory=False):
        """A second (runner) tree under work/platform; returns its path.

        Its registry lists the given tenant ids; the registry path is made a
        directory when registry_as_directory is set (unreadable as a file)."""
        root = self.work + "/platform"
        state = root + "/tenant/state"
        rows = "".join(f"tenant-{t}\\t/x\\trpg-t-{t}\\trpgt-{t}\\t1\\n" for t in tenants)
        if registry_as_directory:
            self.shell("mkdir -p " + shlex.quote(state + "/tenants.tsv"))
        else:
            self.shell("mkdir -p " + shlex.quote(state) + "; printf 'environment\\tdeploy_dir\\tcompose_project\\tname_prefix\\tports\\n"
                       + rows + "' > " + shlex.quote(state + "/tenants.tsv"))
        return root

    def provision(self, tier=None):
        args = ("--tier", tier) if tier else ()
        self.tenant("provision", "acme", "--no-tls", "--apply", *args)

    def test_standard_watches_map01_once(self):
        self.provision("standard")
        self.tenant("start", "acme", "--apply")
        self.shell(r'''
ports=$(awk -F '\t' '$1 == "tenant-acme" {print $5}' "$TENANT_STATE_DIR/tenants.tsv")
IFS=, read -r -a row_ports <<< "$ports"
test "${#row_ports[@]}" = 20
test "$(wc -l < "$TENANT_WATCH_DIR/acme.targets")" = 4
test "$(grep -c '^gameserver ' "$TENANT_WATCH_DIR/acme.targets")" = 1
test "$(grep -c '^gameserver-map02 ' "$TENANT_WATCH_DIR/acme.targets")" = 1
grep -Fxq 'gameserver 20003 /status' "$TENANT_WATCH_DIR/acme.targets"
grep -Fxq "gameserver-map02 ${row_ports[19]} /status" "$TENANT_WATCH_DIR/acme.targets"
grep -Fxq "nakama ${row_ports[10]} /metrics" "$TENANT_WATCH_DIR/acme.targets"
test -f "$TENANT_WATCH_DIR/acme.json"
test "$(stat -c %a "$TENANT_WATCH_DIR/acme.json")" = 644
test "$(grep -c '"service":"gameserver"' "$TENANT_WATCH_DIR/acme.json")" = 2
grep -q '"stack":"rpg-t-acme"' "$TENANT_WATCH_DIR/acme.json"
grep -q "127.0.0.1:${row_ports[19]}" "$TENANT_WATCH_DIR/acme.json"
grep -q 'compose.map02.yml' "$TENANT_WATCH_TEST_WORK/docker.log"
''')

    def test_provision_refused_when_sudo_listing_refused(self):
        # The `sudo -n -l` precheck only runs for a non-root operator.
        if self.bash("id -u\n").strip() == "0":
            self.skipTest("sudo precheck runs only for a non-root operator")
        self.shell('touch "$TENANT_WATCH_TEST_WORK/sudo-list-refused"')
        code, output = self.bash_result(
            "set -euo pipefail; " + self.exports
            + ' export PATH="$TENANT_WATCH_TEST_WORK/bin:$PATH"; bash '
            + shlex.quote(self.deploy + "/tenant/tenant.sh")
            + " provision acme --no-tls --apply 2>&1\n"
        )
        self.assertNotEqual(code, 0, output)
        self.assertIn("sudo -n chown 65532:65532 is not permitted", output)
        self.shell('! grep -q "^tenant-acme" "$TENANT_STATE_DIR/tenants.tsv" 2>/dev/null; test ! -e "$TENANT_WATCH_DIR"')

    def test_provision_does_not_register(self):
        self.provision()
        self.shell('test ! -e "$TENANT_WATCH_DIR/acme.targets"; test ! -e "$TENANT_WATCH_DIR/acme.json"')

    def test_start_registers_exact_registry_ports_and_permissions(self):
        self.provision()
        self.tenant("start", "acme", "--apply")
        self.shell(r'''
ports=$(awk -F '\t' '$1 == "tenant-acme" {print $5}' "$TENANT_STATE_DIR/tenants.tsv")
IFS=, read -r -a row_ports <<< "$ports"
printf 'gameserver %s /status\ngateway %s /metrics\nnakama %s /metrics\n' "${row_ports[3]}" "${row_ports[1]}" "${row_ports[10]}" > "$TENANT_WATCH_TEST_WORK/expected"
cmp "$TENANT_WATCH_TEST_WORK/expected" "$TENANT_WATCH_DIR/acme.targets"
test "$(stat -c %a "$TENANT_WATCH_DIR/acme.targets")" = 644
test "$(stat -c %a "$TENANT_WATCH_DIR/acme.json")" = 644
test "$(stat -c %a "$TENANT_WATCH_DIR")" = 755
test "$(find "$TENANT_WATCH_DIR" -type f | wc -l)" = 2
test "$(grep -c '"tenant":"acme"' "$TENANT_WATCH_DIR/acme.json")" = 3
''')

    def test_start_dry_run_writes_nothing(self):
        self.provision()
        self.shell('cp "$TENANT_STATE_DIR/tenants.tsv" "$TENANT_WATCH_TEST_WORK/before"; : > "$TENANT_WATCH_TEST_WORK/docker.log"')
        output = self.tenant("start", "acme")
        self.assertIn(self.work + "/watch/acme.targets", output)
        self.assertIn(self.work + "/watch/acme.json", output)
        self.shell('test ! -e "$TENANT_WATCH_DIR"; test ! -s "$TENANT_WATCH_TEST_WORK/docker.log"; cmp "$TENANT_WATCH_TEST_WORK/before" "$TENANT_STATE_DIR/tenants.tsv"')

    def test_stop_unregisters_before_compose_down(self):
        self.provision()
        self.tenant("start", "acme", "--apply")
        self.tenant("stop", "acme", "--apply")
        self.shell('test ! -e "$TENANT_WATCH_DIR/acme.targets"; test ! -e "$TENANT_WATCH_DIR/acme.json"; test "$(cat "$TENANT_WATCH_TEST_WORK/down-watch.log")" = absent')

    def test_deprovision_unregisters(self):
        self.provision()
        self.tenant("start", "acme", "--apply")
        self.tenant("deprovision", "acme", "--apply")
        self.shell('test ! -e "$TENANT_WATCH_DIR/acme.targets"; test ! -e "$TENANT_WATCH_DIR/acme.json"; ! grep -q "^tenant-acme" "$TENANT_STATE_DIR/tenants.tsv"')

    def test_status_reports_watched_true_then_false(self):
        self.provision()
        self.tenant("start", "acme", "--apply")
        self.assertIs(json.loads(self.tenant("status", "acme", "--json"))["watched"], True)
        self.tenant("stop", "acme", "--apply")
        self.assertIs(json.loads(self.tenant("status", "acme", "--json"))["watched"], False)

    # ---- tenant.sh check: host readiness of the tenant watch (gap 2) ----

    START_COMMAND = "docker compose --profile monitoring --profile tenant-watch up -d"
    NOT_READY_LINE = (
        "Host: NOT READY: tenant watch is not running on a host with {n} registered tenant(s). "
        "Start it: " + START_COMMAND + " (PILOT-ONBOARDING.md step 3.8)\n"
    )

    def test_check_no_tenants_is_ready(self):
        # No registry at all, and Docker not answering: still ready, nothing to watch.
        self.watch_mode("fail")
        result = self.tenant_run("check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "Host: READY (no registered tenants; tenant watch not required)\n")
        self.assertEqual(result.stderr, "")

    def test_check_tenant_without_watch_is_not_ready(self):
        self.provision()
        for mode in ("missing", "stopped"):
            with self.subTest(mode=mode):
                self.watch_mode(mode)
                result = self.tenant_run("check")
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertEqual(result.stdout, "")
                self.assertEqual(result.stderr, self.NOT_READY_LINE.format(n=1))

    def test_check_tenant_with_running_watch_is_ready(self):
        self.provision()
        self.watch_mode("running")
        result = self.tenant_run("check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "Host: READY (tenant watch running, 1 registered tenant(s))\n")
        self.assertEqual(result.stderr, "")

    def test_check_counts_every_registered_tenant(self):
        self.provision()
        self.tenant("provision", "beta", "--no-tls", "--apply")
        self.watch_mode("missing")
        result = self.tenant_run("check")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr, self.NOT_READY_LINE.format(n=2))

    def test_check_docker_failing_is_not_ready(self):
        self.provision()
        self.watch_mode("fail")
        result = self.tenant_run("check")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertTrue(result.stderr.startswith(self.NOT_READY_LINE.format(n=1)), result.stderr)
        self.assertIn("Docker is unavailable", result.stderr)

    def test_check_json_shape(self):
        keys = ["ready", "registered_tenants", "tenant_watch_running", "reason", "platform_tenants"]
        # No tenants.
        self.watch_mode("missing")
        result = self.tenant_run("check", "--json")
        self.assertEqual(result.returncode, 0, result.stderr)
        document = json.loads(result.stdout)
        self.assertEqual(list(document), keys)
        self.assertEqual(document, {
            "ready": True, "registered_tenants": 0, "tenant_watch_running": False,
            "reason": "no registered tenants; tenant watch not required",
            "platform_tenants": 0,
        })
        self.provision()
        # Tenant, watch missing: JSON on stdout, exit 1, nothing on stderr.
        result = self.tenant_run("check", "--json")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr, "")
        document = json.loads(result.stdout)
        self.assertEqual(list(document), keys)
        self.assertIs(document["ready"], False)
        self.assertEqual(document["registered_tenants"], 1)
        self.assertIs(document["tenant_watch_running"], False)
        self.assertIn("tenant watch is not running", document["reason"])
        # Tenant, watch running.
        self.watch_mode("running")
        result = self.tenant_run("check", "--json")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), {
            "ready": True, "registered_tenants": 1, "tenant_watch_running": True,
            "reason": "tenant watch running, 1 registered tenant(s)",
            "platform_tenants": 0,
        })

    # ---- tenant.sh check: platform (runner) tree registry and watch mount ----

    def test_check_platform_unset_ignores_a_platform_tree_and_inspects_once(self):
        # A platform registry on disk is not looked at while TENANT_PLATFORM_DIR is unset.
        self.platform_tree("runner")
        self.provision()
        self.watch_mode("running")
        self.shell(': > "$TENANT_WATCH_TEST_WORK/docker.log"')
        result = self.tenant_run("check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "Host: READY (tenant watch running, 1 registered tenant(s))\n")
        self.assertEqual(self.shell('cat "$TENANT_WATCH_TEST_WORK/docker.log"').splitlines(),
                         ["inspect -f {{.State.Running}} rpg-tenant-watch"])

    def test_check_platform_tenants_with_the_mount_is_ready(self):
        root = self.platform_tree("runner1", "runner2")
        self.watch_mode("running")
        self.watch_mounts((self.work + "/other", "/watch"), (root + "/tenant/watch", "/watch-platform"))
        result = self.tenant_run("check", env="export TENANT_PLATFORM_DIR=" + shlex.quote(root) + ";")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(result.stdout, "Host: READY (tenant watch running, 0 registered tenant(s), 2 platform tenant(s) watched)\n")
        self.assertEqual(result.stderr, "")

    def test_check_platform_dir_from_deploy_env_file(self):
        # No environment variable: the deploy .env supplies it (quoted value, last line wins).
        root = self.platform_tree("runner")
        self.shell("printf 'TENANT_PLATFORM_DIR=/nowhere\\nTENANT_PLATFORM_DIR=\"%s\"\\n' " + shlex.quote(root)
                   + ' > "$TENANT_DEPLOY_ENV_FILE"')
        self.watch_mode("running")
        self.watch_mounts((root + "/tenant/watch", "/watch-platform"))
        result = self.tenant_run("check", "--json")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        document = json.loads(result.stdout)
        self.assertEqual(document["platform_tenants"], 1)
        self.assertIs(document["ready"], True)
        # Without the mount the same .env makes the host NOT READY.
        self.watch_mounts()
        self.assertEqual(self.tenant_run("check").returncode, 1)

    def test_check_platform_tenants_without_the_mount_is_not_ready(self):
        root = self.platform_tree("runner")
        self.watch_mode("running")
        env = "export TENANT_PLATFORM_DIR=" + shlex.quote(root) + ";"
        wrong = (
            [],  # no mounts at all
            [(root + "/tenant/watch", "/watch")],  # right source, wrong destination
            [(self.work + "/elsewhere", "/watch-platform")],  # right destination, wrong source
        )
        for mounts in wrong:
            with self.subTest(mounts=mounts):
                self.watch_mounts(*mounts)
                result = self.tenant_run("check", env=env)
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertEqual(result.stdout, "")
                self.assertTrue(result.stderr.startswith("Host: NOT READY: tenant watch is running but does not mount "), result.stderr)
                self.assertIn(root + "/tenant/watch at /watch-platform", result.stderr)
                self.assertIn("set TENANT_PLATFORM_DIR=" + root + " in the deploy .env", result.stderr)
                self.assertIn(self.START_COMMAND, result.stderr)
        result = self.tenant_run("check", "--json", env=env)
        self.assertEqual(result.returncode, 1)
        document = json.loads(result.stdout)
        self.assertEqual((document["ready"], document["tenant_watch_running"], document["platform_tenants"]), (False, True, 1))
        self.assertIn("/watch-platform", document["reason"])

    def test_check_platform_tenants_with_watch_not_running_is_not_ready(self):
        # Platform tenants alone make the host need a watch, even with an empty own registry.
        root = self.platform_tree("runner")
        env = "export TENANT_PLATFORM_DIR=" + shlex.quote(root) + ";"
        for mode in ("missing", "stopped"):
            with self.subTest(mode=mode):
                self.watch_mode(mode)
                result = self.tenant_run("check", env=env)
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertEqual(result.stderr, self.NOT_READY_LINE.format(n=1))

    def test_check_platform_registry_unreadable_is_not_ready_never_zero(self):
        root = self.platform_tree(registry_as_directory=True)
        self.watch_mode("running")
        env = "export TENANT_PLATFORM_DIR=" + shlex.quote(root) + ";"
        result = self.tenant_run("check", env=env)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertIn("Host: NOT READY: platform tenant registry " + root + "/tenant/state/tenants.tsv exists but cannot be read", result.stderr)
        result = self.tenant_run("check", "--json", env=env)
        self.assertEqual(result.returncode, 1)
        document = json.loads(result.stdout)
        self.assertIs(document["ready"], False)
        self.assertEqual(document["platform_tenants"], 0)
        self.assertIn("cannot be read", document["reason"])

    def test_check_platform_dir_without_registry_changes_nothing(self):
        # Set, but no registry there: the operator tree alone decides, as today.
        self.watch_mode("running")
        env = "export TENANT_PLATFORM_DIR=" + shlex.quote(self.work + "/no-such-tree") + ";"
        result = self.tenant_run("check", env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "Host: READY (no registered tenants; tenant watch not required)\n")

    def test_check_platform_own_registry_is_not_counted_twice(self):
        # TENANT_PLATFORM_DIR points at the tree's own registry: one tree, counted once.
        root = self.work + "/platform"
        env = ("export TENANT_STATE_DIR=" + shlex.quote(root + "/tenant/state")
               + " TENANT_PLATFORM_DIR=" + shlex.quote(root) + ";")
        self.shell(env + " bash " + shlex.quote(self.deploy + "/tenant/tenant.sh") + " provision acme --no-tls --apply")
        self.watch_mode("running")
        result = self.tenant_run("check", "--json", env=env)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        document = json.loads(result.stdout)
        self.assertEqual(document["registered_tenants"], 1)
        self.assertEqual(document["platform_tenants"], 0)

    def test_check_inspects_the_prefixed_container_and_is_read_only(self):
        self.provision()
        self.watch_mode("running")
        self.shell('cp "$TENANT_STATE_DIR/tenants.tsv" "$TENANT_WATCH_TEST_WORK/before"; : > "$TENANT_WATCH_TEST_WORK/docker.log"')
        self.assertEqual(self.tenant_run("check").returncode, 0)
        self.assertEqual(self.tenant_run("check", env="export COMPOSE_NAME_PREFIX=pilot;").returncode, 0)
        log = self.shell('cat "$TENANT_WATCH_TEST_WORK/docker.log"').splitlines()
        self.assertEqual(log, [
            "inspect -f {{.State.Running}} rpg-tenant-watch",
            "inspect -f {{.State.Running}} pilot-tenant-watch",
        ])
        self.shell('cmp "$TENANT_WATCH_TEST_WORK/before" "$TENANT_STATE_DIR/tenants.tsv"; test ! -e "$TENANT_WATCH_DIR"')

    def test_check_rejects_apply_and_tenant_id(self):
        for args in (("check", "--apply"), ("check", "acme"), ("check", "--bogus")):
            with self.subTest(args=args):
                self.assertEqual(self.tenant_run(*args).returncode, 2)

    def assertWarned(self, stderr, n=1):
        self.assertIn("WARNING: HOST NOT READY: tenant watch is not running on a host with %d registered tenant(s)." % n, stderr)
        self.assertIn("WARNING: Start it: " + self.START_COMMAND + " (PILOT-ONBOARDING.md step 3.8)", stderr)

    def test_provision_apply_warns_when_watch_not_running_and_keeps_exit_0(self):
        self.watch_mode("missing")
        result = self.tenant_run("provision", "acme", "--no-tls", "--apply")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("APPLIED: tenant state written; containers unchanged", result.stdout)
        self.assertWarned(result.stderr)

    def test_provision_apply_is_quiet_when_watch_running(self):
        self.watch_mode("running")
        result = self.tenant_run("provision", "acme", "--no-tls", "--apply")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("HOST NOT READY", result.stderr)

    def test_provision_failure_keeps_exit_status_and_skips_the_check(self):
        self.provision()
        self.watch_mode("missing")
        self.shell(': > "$TENANT_WATCH_TEST_WORK/docker.log"')
        result = self.tenant_run("provision", "acme", "--no-tls", "--apply")  # already registered
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertNotIn("HOST NOT READY", result.stderr)
        self.assertNotIn("inspect -f", self.shell('cat "$TENANT_WATCH_TEST_WORK/docker.log"'))

    def test_start_apply_warns_when_watch_not_running_and_keeps_exit_0(self):
        self.provision()
        self.watch_mode("stopped")
        result = self.tenant_run("start", "acme", "--apply")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("APPLIED: started rpg-t-acme", result.stdout)
        self.assertWarned(result.stderr)

    def test_start_apply_is_quiet_when_watch_running(self):
        self.provision()
        self.watch_mode("running")
        result = self.tenant_run("start", "acme", "--apply")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("HOST NOT READY", result.stderr)

    def test_start_dry_run_does_not_check(self):
        self.provision()
        self.watch_mode("missing")
        self.shell(': > "$TENANT_WATCH_TEST_WORK/docker.log"')
        result = self.tenant_run("start", "acme")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("HOST NOT READY", result.stderr)
        self.shell('test ! -s "$TENANT_WATCH_TEST_WORK/docker.log"')

    def test_stop_apply_does_not_warn(self):
        self.provision()
        self.tenant("start", "acme", "--apply")
        self.watch_mode("missing")
        result = self.tenant_run("stop", "acme", "--apply")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("HOST NOT READY", result.stderr)


if __name__ == "__main__":
    unittest.main()
