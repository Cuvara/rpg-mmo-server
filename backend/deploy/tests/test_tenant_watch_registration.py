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


if __name__ == "__main__":
    unittest.main()
