"""Contract for the root tenant backup wrapper, its sudoers rule and bootstrap phase.

The platform transport runs as hp-deploy and calls
`sudo -n /usr/local/sbin/rpg-tenant-backup --apply --tenant <id>`. These tests pin
that hp-deploy can run only that, that the wrapper refuses anything else and any
writable or symlinked code path, that it hands backup-tenants.sh exactly the
contract environment, and that bootstrap installs it all root-owned.
"""

import base64
import io
import os
import pathlib
import re
import shutil
import subprocess
import tarfile
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

BOOTSTRAP_DIR = DEPLOY / "aws" / "bootstrap"
BOOTSTRAP = BOOTSTRAP_DIR / "bootstrap.sh"
WRAPPER = BOOTSTRAP_DIR / "host" / "rpg-tenant-backup"
TEMPLATE = BOOTSTRAP_DIR / "templates" / "sudoers-tenant-backup"
DOCKERFILE = BOOTSTRAP_DIR / "test" / "Dockerfile"
REHEARSAL = BOOTSTRAP_DIR / "test" / "run-dry-run.sh"

WRAPPER_PATH = "/usr/local/sbin/rpg-tenant-backup"
ARG_PATTERN = "^--apply --tenant [a-z0-9][a-z0-9-]*$"
RULE = "hp-deploy ALL=(root) NOPASSWD: " + WRAPPER_PATH + " " + ARG_PATTERN
LIB = "/usr/local/lib/rpg-tenant-backup"
CLOSURE = [
    "tenant/backup-tenants.sh",
    "tenant/lib.sh",
    "tenant/secrets.sh",
    "db/backup.sh",
    "db/redis-backup.sh",
    "db/offsite-backup.sh",
    "monitoring/notify.sh",
    ".env.example",
]
PRODUCTION_CONSTANTS = [
    "readonly LIB=/usr/local/lib/rpg-tenant-backup",
    "readonly ENV_FILE=/etc/rpg-mmo/tenant-backup.env",
    "readonly STATE_DIR=/srv/hosting-tenants/backend/deploy/tenant/state",
    "readonly IDENTITY=/home/hp-deploy/.config/rpg-mmo/tenant-secrets/identity",
    "readonly OWNER_UID=0",
]
CONTRACT_ENV_NAMES = {
    "PATH", "HOME", "LANG", "TENANT_BACKUP_ENV_FILE", "TENANT_STATE_DIR",
    "TENANT_SECRETS_IDENTITY",
}
# Bash exports these itself when it starts the stub; they are not inherited.
BASH_OWN_ENV = {"PWD", "SHLVL", "_", "OLDPWD"}
CONSTANTS_BLOCK = re.compile(
    r"# --- constants \(tests substitute this block\) ---\n(.*?)\n# --- end constants ---",
    re.S)

BAD_IDS = ["A", "-a", "a-", "a--b", "a" * 25, "a;id", "a b", "$(id)", "`id`", "a\nb", ""]
GOOD_IDS = ["alpha", "a", "a-1", "a" * 24]


def rules():
    lines = TEMPLATE.read_text(encoding="utf-8").splitlines()
    return [line for line in lines if line.strip() and not line.lstrip().startswith("#")]


class TemplateTests(unittest.TestCase):
    def test_exactly_one_rule(self):
        self.assertEqual(rules(), [RULE])

    def test_rule_parts(self):
        match = re.fullmatch(r"(\S+) (\S+)=\((\S+)\) (\S+): (\S+) (.*)", rules()[0])
        self.assertIsNotNone(match)
        user, host, runas, tag, command, args = match.groups()
        self.assertEqual(user, "hp-deploy")
        self.assertEqual(host, "ALL")
        self.assertEqual(runas, "root")
        self.assertEqual(tag, "NOPASSWD")
        self.assertTrue(command.startswith("/"))
        self.assertEqual(command, WRAPPER_PATH)
        self.assertEqual(args, ARG_PATTERN)

    def test_no_escapes(self):
        rule = rules()[0]
        self.assertNotIn("!", rule)
        self.assertNotIn(",", rule)
        self.assertNotIn("\\", rule)
        self.assertNotIn("SETENV", rule)
        self.assertNotIn("NOEXEC", rule)
        self.assertNotRegex(rule, r":\s*ALL\b")
        # The only wildcard is the anchored regular expression of the arguments.
        self.assertNotRegex(rule.replace(ARG_PATTERN, ""), r"[*?\[\]^$]")
        self.assertTrue(ARG_PATTERN.startswith("^") and ARG_PATTERN.endswith("$"))

    def test_no_directives_or_aliases(self):
        text = TEMPLATE.read_text(encoding="utf-8")
        for line in text.splitlines():
            stripped = line.strip()
            # "#include" and "#includedir" are sudoers directives, not comments.
            self.assertNotRegex(stripped, r"^[#@]include")
            self.assertNotRegex(stripped, r"^Defaults")
            self.assertNotRegex(stripped, r"^(Cmnd|User|Host|Runas)_Alias")
            self.assertFalse(stripped.endswith("\\"), "line continuation")
        self.assertNotIn("env_keep", text)
        self.assertNotIn("env_check", text)
        self.assertNotIn("SETENV", text)
        self.assertTrue(text.endswith("\n"))

    def test_pattern_matches_whole_argument_string(self):
        # sudo joins the arguments with single spaces and matches the whole string.
        pattern = re.compile(ARG_PATTERN)
        self.assertTrue(pattern.fullmatch("--apply --tenant alpha"))
        self.assertTrue(pattern.fullmatch("--apply --tenant a-1"))
        for args in ("--apply", "--apply --tenant", "--apply --tenant alpha extra",
                     "--tenant alpha --apply", "--apply --tenant a;id", "--apply --tenant A",
                     "--apply --tenant -a", "--apply --tenant $(id)", "x --apply --tenant a"):
            self.assertIsNone(pattern.search(args), args)


class WrapperStaticTests(unittest.TestCase):
    def test_production_constants(self):
        match = CONSTANTS_BLOCK.search(WRAPPER.read_text(encoding="utf-8"))
        self.assertIsNotNone(match)
        self.assertEqual(match.group(1).splitlines(), PRODUCTION_CONSTANTS)

    def test_closure_matches_bootstrap_and_dockerfile(self):
        wrapper = WRAPPER.read_text(encoding="utf-8")
        listed = re.search(r"readonly CLOSURE=\((.*?)\)", wrapper, re.S).group(1).split()
        self.assertEqual(listed, CLOSURE)
        bootstrap = BOOTSTRAP.read_text(encoding="utf-8")
        listed = re.search(r"TENANT_BACKUP_CLOSURE=\((.*?)\)", bootstrap, re.S).group(1).split()
        self.assertEqual(listed, CLOSURE)
        self.assertIn("TENANT_BACKUP_LIB=" + LIB + "\n", bootstrap)
        dockerfile = DOCKERFILE.read_text(encoding="utf-8")
        copies = [line for line in dockerfile.splitlines() if line.startswith("COPY ")]
        copied = " ".join(copies)
        for relative in CLOSURE:
            self.assertIn("backend/deploy/" + relative, copied)
        # Tenant state and env files never reach the rehearsal image: no COPY of a
        # bare .env, of tenant/state or of a whole tenant/ or db/ directory.
        for line in copies:
            sources = line.split()[1:-1]
            for source in sources:
                self.assertNotRegex(source, r"(^|/)\.env$", line)
                self.assertNotRegex(source, r"tenant/state", line)
                self.assertNotRegex(source, r"^backend/deploy/(tenant|db|monitoring)/?$", line)
                self.assertNotRegex(source, r"^backend/deploy/?$", line)
                self.assertNotRegex(source, r"^\.$", line)

    def test_exec_line(self):
        text = WRAPPER.read_text(encoding="utf-8")
        self.assertIn("exec /usr/bin/env -i \\\n"
                      "  PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \\\n"
                      "  HOME=/root \\\n"
                      "  LANG=C.UTF-8 \\\n"
                      '  TENANT_BACKUP_ENV_FILE="$ENV_FILE" \\\n'
                      '  TENANT_STATE_DIR="$STATE_DIR" \\\n'
                      '  TENANT_SECRETS_IDENTITY="$IDENTITY" \\\n'
                      '  /bin/bash "$LIB/tenant/backup-tenants.sh" --apply --tenant "$tenant"\n',
                      text)
        self.assertTrue(text.startswith("#!/bin/bash\n"))
        self.assertNotIn("eval", text)
        self.assertNotIn("source ", text)

    @unittest.skipUnless(BASH, "bash is not available")
    def test_secret_keys_from_closure_copy_match_repo_tree(self):
        # tenant/secrets.sh learns the MINIO_* secret keys from .env.example next to
        # tenant/. A closure-only copy must list the same keys as the repository tree.
        def keys(root):
            env = {k: v for k, v in os.environ.items() if k not in ("EXAMPLE", "DEPLOY_DIR")}
            result = subprocess.run(
                [BASH, "-c", 'source "$1/tenant/secrets.sh"; tenant_secret_keys', "_", posix(root)],
                capture_output=True, text=True, timeout=30, env=env)
            self.assertEqual(result.returncode, 0, result.stderr)
            return result.stdout.splitlines()

        repo_keys = keys(DEPLOY)
        self.assertTrue([k for k in repo_keys if k.startswith("MINIO_")], repo_keys)
        with tempfile.TemporaryDirectory() as tmp:
            for relative in CLOSURE:
                target = pathlib.Path(tmp) / relative
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(DEPLOY / relative, target)
            self.assertEqual(keys(tmp), repo_keys)
            # Without the template the MINIO_* keys vanish: the closure bug this pins.
            (pathlib.Path(tmp) / ".env.example").unlink()
            self.assertFalse([k for k in keys(tmp) if k.startswith("MINIO_")])

    def test_rehearsal_runs_the_phase_twice(self):
        text = REHEARSAL.read_text(encoding="utf-8")
        apply_runs = [line for line in text.splitlines() if "--apply --container --phase users" in line
                      or "--apply --container --phase packages" in line]
        self.assertEqual(len(apply_runs), 2)
        for line in apply_runs:
            self.assertIn("--phase tenant-backup", line)


def substituted_wrapper(directory, lib, owner_uid, env_file="/run/test/tenant-backup.env",
                        state_dir="/run/test/state", identity="/run/test/identity"):
    text = WRAPPER.read_text(encoding="utf-8")
    block = "\n".join([
        "readonly LIB=" + lib,
        "readonly ENV_FILE=" + env_file,
        "readonly STATE_DIR=" + state_dir,
        "readonly IDENTITY=" + identity,
        "readonly OWNER_UID=" + str(owner_uid),
    ])
    replaced, count = CONSTANTS_BLOCK.subn(
        lambda m: m.group(0).replace(m.group(1), block), text)
    assert count == 1
    path = pathlib.Path(directory) / "rpg-tenant-backup"
    path.write_text(replaced, encoding="utf-8", newline="\n")
    return path


STUB = """#!/bin/bash
printf 'STUB uid=%s\\n' "$(id -u)"
for arg in "$@"; do printf 'ARG %s\\n' "$arg"; done
while IFS= read -r -d '' entry; do printf 'ENV %s\\n' "$entry"; done < /proc/self/environ
"""


@unittest.skipUnless(BASH, "bash is not available")
class WrapperArgumentTests(unittest.TestCase):
    """Usage errors happen before any uid or path check, so these run on Git Bash too."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        uid = os.getuid() if hasattr(os, "getuid") else 0
        self.wrapper = substituted_wrapper(self.tmp.name, "/nonexistent/rpg-tenant-backup", uid)

    def run_wrapper(self, *args):
        return subprocess.run([BASH, posix(self.wrapper), *args], capture_output=True,
                              text=True, timeout=30)

    def assert_usage(self, *args):
        result = self.run_wrapper(*args)
        self.assertEqual(result.returncode, 2, (args, result.stderr))
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "usage: rpg-tenant-backup --apply --tenant <id>\n")

    def test_argument_count(self):
        self.assert_usage()
        self.assert_usage("--apply")
        self.assert_usage("--apply", "--tenant")
        self.assert_usage("--apply", "--tenant", "alpha", "extra")

    def test_argument_order(self):
        self.assert_usage("--tenant", "alpha", "--apply")
        self.assert_usage("--tenant", "--apply", "alpha")
        self.assert_usage("--apply", "alpha", "--tenant")
        self.assert_usage("--dry-run", "--tenant", "alpha")

    def test_single_joined_argument(self):
        # sudo's regex sees "--apply --tenant alpha" for this call too; the wrapper refuses it.
        self.assert_usage("--apply --tenant alpha")

    def test_bad_ids_are_refused_without_echo(self):
        for tenant in BAD_IDS:
            with self.subTest(tenant=tenant):
                self.assert_usage("--apply", "--tenant", tenant)


def trusted_ancestors(path, uid):
    current = pathlib.Path(path)
    for directory in [current, *current.parents]:
        info = os.lstat(directory)
        if directory.is_symlink() or info.st_uid not in (uid, 0) or info.st_mode & 0o022:
            return False
    return True


@unittest.skipUnless(BASH and os.name == "posix" and os.path.exists("/proc/self/environ")
                     and os.path.exists("/usr/bin/env") and os.path.exists("/bin/bash"),
                     "wrapper execution needs Linux; run with Linux/WSL Python and Bash")
class WrapperExecutionTests(unittest.TestCase):
    def setUp(self):
        self.uid = os.getuid()
        # /tmp is world-writable, so the tree goes under the home directory, whose
        # ancestors are normally owned by the user or root and not shared-writable.
        base = pathlib.Path(tempfile.mkdtemp(dir=pathlib.Path.home())).resolve()
        self.addCleanup(shutil.rmtree, base, True)
        os.chmod(base, 0o755)
        if not trusted_ancestors(base, self.uid):
            self.skipTest("home directory ancestors are shared-writable or foreign-owned")
        self.lib = base / "lib" / "rpg-tenant-backup"
        for relative in CLOSURE:
            path = self.lib / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(STUB if relative == "tenant/backup-tenants.sh" else "#!/bin/bash\n",
                            encoding="utf-8", newline="\n")
            os.chmod(path, 0o644)
        for directory in [self.lib, *[p for p in self.lib.rglob("*") if p.is_dir()], self.lib.parent]:
            os.chmod(directory, 0o755)
        bindir = base / "bin"
        bindir.mkdir()
        self.wrapper = substituted_wrapper(bindir, str(self.lib), self.uid,
                                           env_file="/run/test/tenant-backup.env",
                                           state_dir="/run/test/state",
                                           identity="/run/test/identity")

    def run_wrapper(self, *args, extra_env=None):
        env = dict(os.environ)
        env.update(extra_env or {})
        return subprocess.run([BASH, str(self.wrapper), *args], capture_output=True, text=True,
                              env=env, timeout=30)

    def assert_refused(self, path, reason):
        result = self.run_wrapper("--apply", "--tenant", "alpha")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "rpg-tenant-backup: refusing: %s %s\n" % (path, reason))

    def test_accepts_and_passes_exact_contract_env(self):
        caller = {
            "TENANT_STATE_DIR": "/tmp", "TENANT_BACKUP_ENV_FILE": "/tmp/evil.env",
            "TENANT_SECRETS_IDENTITY": "/tmp/identity", "TENANT_OFFSITE_S3_BASE": "s3://x/y",
            "TENANT_BACKUP_ROOT": "/tmp/root", "AWS_ACCESS_KEY_ID": "caller-value",
            "TENANT_BACKUP_NOTIFY_CMD": "/bin/false", "LANG": "en_US.UTF-8",
        }
        for tenant in GOOD_IDS:
            with self.subTest(tenant=tenant):
                result = self.run_wrapper("--apply", "--tenant", tenant, extra_env=caller)
                self.assertEqual(result.returncode, 0, result.stderr)
                lines = result.stdout.splitlines()
                self.assertEqual(lines[0], "STUB uid=%d" % self.uid)
                self.assertEqual([l[4:] for l in lines if l.startswith("ARG ")],
                                 ["--apply", "--tenant", tenant])
                env = dict(l[4:].split("=", 1) for l in lines if l.startswith("ENV "))
                self.assertEqual(set(env) - BASH_OWN_ENV, CONTRACT_ENV_NAMES)
                self.assertEqual(env["PATH"], "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
                self.assertEqual(env["HOME"], "/root")
                self.assertEqual(env["LANG"], "C.UTF-8")
                self.assertEqual(env["TENANT_BACKUP_ENV_FILE"], "/run/test/tenant-backup.env")
                self.assertEqual(env["TENANT_STATE_DIR"], "/run/test/state")
                self.assertEqual(env["TENANT_SECRETS_IDENTITY"], "/run/test/identity")
                self.assertNotIn("caller-value", result.stdout + result.stderr)

    def test_bad_ids_never_reach_the_stub(self):
        for tenant in BAD_IDS:
            with self.subTest(tenant=tenant):
                result = self.run_wrapper("--apply", "--tenant", tenant)
                self.assertEqual(result.returncode, 2)
                self.assertNotIn("STUB", result.stdout)

    def test_other_uid_is_refused(self):
        other = self.uid + 4242
        self.wrapper = substituted_wrapper(self.wrapper.parent, str(self.lib), other)
        result = self.run_wrapper("--apply", "--tenant", "alpha")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr, "rpg-tenant-backup: refusing: uid %d is not the owner uid\n" % self.uid)

    def test_group_writable_file_is_refused(self):
        path = self.lib / "tenant" / "lib.sh"
        os.chmod(path, 0o664)
        self.assert_refused(path, "is group- or other-writable")

    def test_other_writable_file_is_refused(self):
        path = self.lib / "monitoring" / "notify.sh"
        os.chmod(path, 0o646)
        self.assert_refused(path, "is group- or other-writable")

    def test_writable_directory_is_refused(self):
        path = self.lib / "db"
        os.chmod(path, 0o775)
        self.assert_refused(path, "is group- or other-writable")

    def test_writable_ancestor_is_refused(self):
        path = self.lib.parent
        os.chmod(path, 0o777)
        self.assert_refused(path, "is group- or other-writable")

    def test_symlinked_file_is_refused(self):
        path = self.lib / "db" / "backup.sh"
        target = self.lib.parent / "elsewhere.sh"
        target.write_text("#!/bin/bash\n", encoding="utf-8")
        os.chmod(target, 0o644)
        path.unlink()
        path.symlink_to(target)
        self.assert_refused(path, "is a symlink")

    def test_symlinked_entry_script_is_refused(self):
        path = self.lib / "tenant" / "backup-tenants.sh"
        target = self.lib.parent / "entry.sh"
        target.write_text(STUB, encoding="utf-8")
        os.chmod(target, 0o644)
        path.unlink()
        path.symlink_to(target)
        self.assert_refused(path, "is a symlink")

    def test_symlinked_lib_directory_is_refused(self):
        real = self.lib.parent / "real"
        self.lib.rename(real)
        self.lib.symlink_to(real, target_is_directory=True)
        self.assert_refused(self.lib, "is a symlink")

    def test_missing_file_is_refused(self):
        path = self.lib / "db" / "offsite-backup.sh"
        path.unlink()
        self.assert_refused(path, "is not a regular file")


@unittest.skipUnless(BASH, "bash is not available")
class BootstrapPlanTests(unittest.TestCase):
    def dry_run(self, *args):
        return subprocess.run([BASH, posix(BOOTSTRAP), "--dry-run", *args], capture_output=True,
                              text=True, timeout=60)

    def test_phase_is_listed(self):
        text = BOOTSTRAP.read_text(encoding="utf-8")
        self.assertIn("Phases: packages docker sysctl users sudoers files tenant-backup ", text)
        self.assertIn("|files|tenant-backup|", text)
        self.assertRegex(text, r"phase_selected files && phase_files\n"
                               r"phase_selected tenant-backup && phase_tenant_backup\n")

    def test_dry_run_plan_touches_only_its_paths(self):
        result = self.dry_run("--phase", "tenant-backup")
        self.assertEqual(result.returncode, 0, result.stderr)
        destinations = {}
        for line in result.stdout.splitlines():
            match = re.fullmatch(r"\[dry-run\] install -D -m (\d+) -o (\S+) -g (\S+) (\S+) (\S+)", line)
            if match:
                mode, owner, group, _source, dest = match.groups()
                destinations[dest] = (mode, owner, group)
                continue
            match = re.fullmatch(r"\[dry-run\] install -d -m (\d+) -o (\S+) -g (\S+) (\S+)", line)
            if match:
                mode, owner, group, dest = match.groups()
                destinations[dest] = (mode, owner, group)
        expected = {LIB + "/" + relative: ("0644", "root", "root") for relative in CLOSURE}
        expected[WRAPPER_PATH] = ("0755", "root", "root")
        for directory in ("", "/tenant", "/db", "/monitoring"):
            expected[LIB + directory] = ("0755", "root", "root")
        self.assertEqual(destinations, expected)
        self.assertIn("validate rpg-tenant-backup with visudo -c -f before install root:root 0440 "
                      "/etc/sudoers.d/rpg-tenant-backup", result.stdout)
        self.assertIn("[dry-run] visudo -c", result.stdout)

    def test_commit_record_is_written_only_when_given(self):
        sha = "0123456789abcdef0123456789abcdef01234567"
        env = dict(os.environ, RPG_TENANT_BACKUP_COMMIT=sha)
        result = subprocess.run([BASH, posix(BOOTSTRAP), "--dry-run", "--phase", "tenant-backup"],
                                capture_output=True, text=True, timeout=60, env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("[dry-run] write %s/COMMIT (mode 0644, owner root:root)" % LIB, result.stdout)
        self.assertNotIn(sha, result.stdout)
        self.assertNotIn("COMMIT", self.dry_run("--phase", "tenant-backup").stdout)

    def test_bad_commit_is_refused(self):
        for value in ("abc", "0123456789ABCDEF0123456789ABCDEF01234567", "g" * 40, "a" * 41):
            with self.subTest(value=value):
                env = dict(os.environ, RPG_TENANT_BACKUP_COMMIT=value)
                result = subprocess.run([BASH, posix(BOOTSTRAP), "--dry-run", "--phase", "tenant-backup"],
                                        capture_output=True, text=True, timeout=60, env=env)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("RPG_TENANT_BACKUP_COMMIT must be", result.stderr)

    def test_env_file_renders_root_only(self):
        result = self.dry_run("--phase", "env",
                              "--render-env", "tenant-backup.env.example=/etc/rpg-mmo/tenant-backup.env",
                              "--render-env", "offsite.env.example=/etc/rpg-mmo/offsite.env")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertRegex(result.stdout, r"-> /etc/rpg-mmo/tenant-backup.env \(0600 root:root;")
        self.assertRegex(result.stdout, r"-> /etc/rpg-mmo/offsite.env \(0640 root:ubuntu;")


# A reachable daemon can need 20-30 s to answer `docker info` (seen on WSL with a
# cold start while other containers run), so a 30 s probe timeout wrongly skipped
# the container tests. Allow 120 s and record why a probe failed.
DOCKER_PROBE_TIMEOUT = 120
DOCKER_PROBE_FAILURE = ""


def docker_ready():
    global DOCKER_PROBE_FAILURE
    docker = shutil.which("docker")
    if not docker:
        DOCKER_PROBE_FAILURE = "no docker CLI on PATH"
        return None
    try:
        probe = subprocess.run([docker, "info", "--format", "{{.ServerVersion}}"],
                               capture_output=True, text=True, timeout=DOCKER_PROBE_TIMEOUT)
    except OSError as error:
        DOCKER_PROBE_FAILURE = "cannot run the docker CLI: %s" % error
        return None
    except subprocess.TimeoutExpired:
        DOCKER_PROBE_FAILURE = "docker info gave no answer in %d s" % DOCKER_PROBE_TIMEOUT
        return None
    if probe.returncode != 0:
        DOCKER_PROBE_FAILURE = "docker info exited %d: %s" % (
            probe.returncode, probe.stderr.strip().splitlines()[-1:] or "no message")
        return None
    return docker


DOCKER = docker_ready()

# Runs as root in a throwaway ubuntu:24.04 container: real sudo, real visudo, the
# real wrapper and a root-owned stub closure. Exit 99 means sudo could not be installed.
CONTAINER_SCRIPT = r"""
set -u
apt-get update -qq >/dev/null 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq sudo >/dev/null 2>&1 || exit 99
echo "$TEMPLATE_B64" | base64 -d > /tmp/rule
echo "$WRAPPER_B64" | base64 -d > /usr/local/sbin/rpg-tenant-backup
chown root:root /usr/local/sbin/rpg-tenant-backup; chmod 0755 /usr/local/sbin/rpg-tenant-backup
chmod 0440 /tmp/rule
visudo -c -f /tmp/rule >/dev/null; echo "CASE visudo-file rc=$?"
install -m 0440 -o root -g root /tmp/rule /etc/sudoers.d/rpg-tenant-backup
visudo -c >/dev/null; echo "CASE visudo-all rc=$?"
groupadd hp-deploy; useradd --create-home --gid hp-deploy hp-deploy
lib=/usr/local/lib/rpg-tenant-backup
for f in tenant/backup-tenants.sh tenant/lib.sh tenant/secrets.sh db/backup.sh db/redis-backup.sh db/offsite-backup.sh monitoring/notify.sh .env.example; do
  install -d -m 0755 -o root -g root "$(dirname "$lib/$f")"
  printf '#!/bin/bash\n' > "$lib/$f"
done
echo "$STUB_B64" | base64 -d > "$lib/tenant/backup-tenants.sh"
chown -R root:root "$lib"; find "$lib" -type f -exec chmod 0644 {} +
case_run() {
  name=$1; shift
  out=$(runuser -u hp-deploy -- env TENANT_STATE_DIR=/tmp FOO=bar "$@" </dev/null 2>&1)
  rc=$?
  printf 'CASE %s rc=%s\n' "$name" "$rc"
  printf '%s\n' "$out" | sed 's/^/OUT /'
}
w=/usr/local/sbin/rpg-tenant-backup
case_run allowed sudo -n "$w" --apply --tenant alpha
case_run allowed-dash sudo -n "$w" --apply --tenant a-1
case_run sudo-ok-wrapper-refuses sudo -n "$w" --apply --tenant a--b
case_run one-arg sudo -n "$w" --apply
case_run no-arg sudo -n "$w"
case_run extra sudo -n "$w" --apply --tenant alpha extra
case_run order sudo -n "$w" --tenant alpha --apply
case_run semicolon sudo -n "$w" --apply --tenant 'a;id'
case_run space sudo -n "$w" --apply --tenant 'a b'
case_run subst sudo -n "$w" --apply --tenant '$(id)'
case_run upper sudo -n "$w" --apply --tenant Alpha
case_run newline sudo -n "$w" --apply --tenant "$(printf 'a\nb')"
case_run setenv sudo -n TENANT_STATE_DIR=/tmp "$w" --apply --tenant alpha
case_run true sudo -n /bin/true
case_run shell sudo -n /bin/bash -c id
case_run as-self sudo -n -u hp-deploy "$w" --apply --tenant alpha
case_run edit sudo -n -e /etc/sudoers.d/rpg-tenant-backup
case_run list sudo -n -l
"""


@unittest.skipUnless(DOCKER, "docker is unavailable (%s); run on a host with a Docker daemon "
                             "to exercise real sudo" % DOCKER_PROBE_FAILURE)
class ContainerSudoTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        env = dict(os.environ)
        env["TEMPLATE_B64"] = base64.b64encode(TEMPLATE.read_bytes()).decode()
        env["WRAPPER_B64"] = base64.b64encode(WRAPPER.read_bytes()).decode()
        env["STUB_B64"] = base64.b64encode(STUB.encode()).decode()
        result = subprocess.run(
            [DOCKER, "run", "--rm", "-i", "-e", "TEMPLATE_B64", "-e", "WRAPPER_B64", "-e", "STUB_B64",
             "ubuntu:24.04", "bash", "-s"],
            input=CONTAINER_SCRIPT.encode(), capture_output=True, env=env, timeout=600)
        if result.returncode == 99:
            raise unittest.SkipTest("could not install sudo in ubuntu:24.04 (no package network?)")
        cls.raw = result.stdout.decode(errors="replace")
        cls.cases = {}
        name = None
        for line in cls.raw.splitlines():
            match = re.fullmatch(r"CASE (\S+) rc=(\d+)", line)
            if match:
                name = match.group(1)
                cls.cases[name] = (int(match.group(2)), [])
            elif line.startswith("OUT ") and name:
                cls.cases[name][1].append(line[4:])
            elif line == "OUT" and name:
                cls.cases[name][1].append("")

    def case(self, name):
        self.assertIn(name, self.cases, self.raw)
        return self.cases[name]

    def test_visudo_accepts_template(self):
        self.assertEqual(self.case("visudo-file")[0], 0)
        self.assertEqual(self.case("visudo-all")[0], 0)

    def test_allowed_call_runs_wrapper_as_root_with_contract_env(self):
        for name, tenant in (("allowed", "alpha"), ("allowed-dash", "a-1")):
            rc, out = self.case(name)
            self.assertEqual(rc, 0, out)
            self.assertIn("STUB uid=0", out)
            self.assertEqual([l[4:] for l in out if l.startswith("ARG ")], ["--apply", "--tenant", tenant])
            names = {l[4:].split("=", 1)[0] for l in out if l.startswith("ENV ")}
            self.assertEqual(names - BASH_OWN_ENV, CONTRACT_ENV_NAMES)
            self.assertIn("ENV TENANT_STATE_DIR=/srv/hosting-tenants/backend/deploy/tenant/state", out)
            self.assertNotIn("ENV FOO=bar", out)

    def test_wrapper_refuses_what_sudo_lets_through(self):
        rc, out = self.case("sudo-ok-wrapper-refuses")
        self.assertEqual(rc, 2, out)
        self.assertFalse(any("STUB" in line for line in out))

    def test_sudo_refuses_everything_else(self):
        for name in ("one-arg", "no-arg", "extra", "order", "semicolon", "space", "subst", "upper",
                     "newline", "setenv", "true", "shell", "as-self", "edit"):
            with self.subTest(case=name):
                rc, out = self.case(name)
                self.assertEqual(rc, 1, out)
                self.assertFalse(any("STUB" in line for line in out), out)

    def test_list_shows_only_the_wrapper_rule(self):
        rc, out = self.case("list")
        self.assertEqual(rc, 0, out)
        start = next(i for i, line in enumerate(out) if "may run the following commands" in line)
        commands = [line.strip() for line in out[start + 1:] if line.strip()]
        self.assertEqual(commands, ["(root) NOPASSWD: " + WRAPPER_PATH + " " + ARG_PATTERN])


# End to end with the REAL closure: bootstrap.sh --apply --phase tenant-backup
# installs the wrapper, the code copy and the sudoers rule in a throwaway
# ubuntu:24.04, and hp-deploy then runs the release backup through sudo against
# a registered fixture tenant whose identity is hp-deploy-owned 0600. No stub
# replaces backup-tenants.sh, so a root-only rule anywhere on the path (as the
# identity owner rule was) shows up here. Only age, docker and aws are fakes, on
# the wrapper's fixed PATH. The fake docker answers `docker info` and fails
# everything else, so a run that passes step env stops at step postgres.
# Exit 98: the input tree could not be unpacked; 99: sudo could not be installed.
E2E_SCRIPT = r"""
set -u
mkdir -p /repo && tar -xf - -C /repo || exit 98
apt-get update -qq >/dev/null 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq sudo >/dev/null 2>&1 || exit 99
groupadd hp-deploy; useradd --create-home --gid hp-deploy hp-deploy
bash /repo/backend/deploy/aws/bootstrap/bootstrap.sh --apply --container --phase tenant-backup >/tmp/bootstrap.log 2>&1
echo "CASE bootstrap rc=$?"; tail -n 20 /tmp/bootstrap.log | sed 's/^/OUT /'
install -d -m 0755 -o root -g root /opt/fake
install -m 0644 -o root -g root /repo/fake/fake-age.sh /opt/fake/fake-age.sh
# Nothing from the checkout stays: the wrapper must run only the installed copy.
rm -rf /repo
printf '#!/bin/bash\nexec /bin/bash /opt/fake/fake-age.sh "$@"\n' > /usr/local/bin/age
printf '#!/bin/bash\nexec /bin/bash /opt/fake/fake-age.sh keygen "$@"\n' > /usr/local/bin/age-keygen
printf '#!/bin/bash\nprintf "%%s\\n" "$*" >> /var/log/fake-docker.log\n[[ ${1:-} == info ]]\n' > /usr/local/bin/docker
printf '#!/bin/bash\nprintf "%%s\\n" "$*" >> /var/log/fake-aws.log\nexit 1\n' > /usr/local/bin/aws
chown root:root /usr/local/bin/age /usr/local/bin/age-keygen /usr/local/bin/docker /usr/local/bin/aws
chmod 0755 /usr/local/bin/age /usr/local/bin/age-keygen /usr/local/bin/docker /usr/local/bin/aws
state=/srv/hosting-tenants/backend/deploy/tenant/state
identity=/home/hp-deploy/.config/rpg-mmo/tenant-secrets/identity
mkdir -p "$state" && chown -R hp-deploy:hp-deploy /srv/hosting-tenants
runuser -u hp-deploy -- bash -c '
  set -e
  umask 077
  mkdir -p "$(dirname "$1")" "$2/env" "$2/secrets" "$2/tls/alpha"
  printf "AGE-SECRET-KEY-E2E-FIXTURE-ONLY\n" > "$1"; chmod 0600 "$1"
  printf "environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n" > "$2/tenants.tsv"
  printf "tenant-alpha\t/srv/hosting-tenants/alpha\trpg-t-alpha\tcustom-alpha\t21000\n" >> "$2/tenants.tsv"
  printf "%s\n" POSTGRES_USER=pg-user POSTGRES_DB=pg-db POSTGRES_GAME_USER=pg-user POSTGRES_GAME_DB=pg-db > "$2/env/alpha.env"
  printf "%s\n" REDIS_PASSWORD=redis-secret-marker POSTGRES_PASSWORD=pg-secret-marker |
    /usr/local/bin/age -R /dev/null > "$2/secrets/alpha.env.age"
  printf "TLS-PRIVATE-marker\n" | /usr/local/bin/age -R /dev/null > "$2/tls/alpha/tls.key.age"
' _ "$identity" "$state" || { echo 'CASE fixture rc=1'; exit 0; }
install -d -m 0755 -o root -g root /etc/rpg-mmo
printf 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants\n' > /etc/rpg-mmo/tenant-backup.env
root=/var/backups/rpg-mmo-tenants
run_backup() {
  name=$1
  rm -rf "$root/runs"
  out=$(runuser -u hp-deploy -- sudo -n /usr/local/sbin/rpg-tenant-backup --apply --tenant alpha </dev/null 2>&1)
  rc=$?
  printf 'CASE %s rc=%s\n' "$name" "$rc"
  printf '%s\n' "$out" | sed 's/^/OUT /'
  manifest=$(find "$root/runs" -name '*.tsv' -type f 2>/dev/null | head -n 1)
  [[ -z $manifest ]] && return
  sed 's/^/MANIFEST /' "$manifest"
  log=$(awk -F '\t' '$1 == "alpha" {print $6}' "$manifest")
  [[ -n $log && -f $root/$log ]] && sed 's/^/LOG /' "$root/$log"
}
# Upgrade case: the mode older bootstraps rendered is refused before any work.
chown root:hp-deploy /etc/rpg-mmo/tenant-backup.env; chmod 0640 /etc/rpg-mmo/tenant-backup.env
run_backup env-0640
chown root:root /etc/rpg-mmo/tenant-backup.env; chmod 0600 /etc/rpg-mmo/tenant-backup.env
# Root still refuses a foreign identity with group bits.
chmod 0640 "$identity"
run_backup identity-0640
chmod 0600 "$identity"
run_backup identity-0600
printf 'CASE root-mode rc=0\nOUT %s\n' "$(stat -c '%U:%G %a' "$root")"
printf 'CASE identity-mode rc=0\nOUT %s\n' "$(stat -c '%U:%G %a' "$identity")"
printf 'CASE docker-calls rc=0\n'; sed 's/^/OUT /' /var/log/fake-docker.log 2>/dev/null
printf 'CASE identity-copies rc=0\n'
grep -rlF AGE-SECRET-KEY-E2E-FIXTURE-ONLY / --exclude-dir=proc --exclude-dir=sys --exclude-dir=dev 2>/dev/null | sed 's/^/OUT /'
"""


def e2e_input_tar():
    """The public inputs only: the bootstrap tree, the closure and the fake age."""
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w") as archive:
        def add(source, name):
            info = archive.gettarinfo(str(source), arcname=name)
            info.uid = info.gid = 0
            info.uname = info.gname = "root"
            info.mode = 0o755 if info.isdir() else 0o644
            with open(source, "rb") as handle:
                archive.addfile(info, handle)

        for path in sorted(BOOTSTRAP_DIR.rglob("*")):
            relative = path.relative_to(DEPLOY).as_posix()
            if path.is_file() and "__pycache__" not in relative and not re.search(r"(^|/)\.env$", relative):
                add(path, "backend/deploy/" + relative)
        for relative in CLOSURE:
            add(DEPLOY / relative, "backend/deploy/" + relative)
        add(DEPLOY / "tests" / "tenant" / "fake-age.sh", "fake/fake-age.sh")
    return buffer.getvalue()


@unittest.skipUnless(DOCKER, "docker is unavailable (%s); run on a host with a Docker daemon "
                             "to exercise the real closure" % DOCKER_PROBE_FAILURE)
class ContainerEndToEndTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        result = subprocess.run([DOCKER, "run", "--rm", "-i", "ubuntu:24.04", "bash", "-c", E2E_SCRIPT],
                                input=e2e_input_tar(), capture_output=True, timeout=900)
        if result.returncode == 99:
            raise unittest.SkipTest("could not install sudo in ubuntu:24.04 (no package network?)")
        cls.raw = result.stdout.decode(errors="replace") + result.stderr.decode(errors="replace")
        if result.returncode != 0:
            raise AssertionError("container exited %d: %s" % (result.returncode, cls.raw))
        cls.cases = {}
        name = None
        for line in result.stdout.decode(errors="replace").splitlines():
            match = re.fullmatch(r"CASE (\S+) rc=(\d+)", line)
            if match:
                name = match.group(1)
                cls.cases[name] = {"rc": int(match.group(2)), "OUT": [], "MANIFEST": [], "LOG": []}
                continue
            for prefix in ("OUT", "MANIFEST", "LOG"):
                if name and (line == prefix or line.startswith(prefix + " ")):
                    cls.cases[name][prefix].append(line[len(prefix) + 1:])
                    break

    def case(self, name):
        self.assertIn(name, self.cases, self.raw)
        return self.cases[name]

    def manifest_row(self, name):
        rows = [line.split("\t") for line in self.case(name)["MANIFEST"] if line.startswith("alpha\t")]
        self.assertEqual(len(rows), 1, self.case(name))
        return rows[0]

    def test_bootstrap_installs_the_real_closure(self):
        self.assertNotIn("fixture", self.cases, self.raw)
        self.assertEqual(self.case("bootstrap")["rc"], 0, self.case("bootstrap")["OUT"])

    def test_sudo_backup_with_foreign_identity_gets_past_env(self):
        case = self.case("identity-0600")
        row = self.manifest_row("identity-0600")
        # Step env (identity, store decrypt, plaintext check) and step config passed;
        # the fake docker stops the run at step postgres, as designed.
        self.assertEqual(row[1:3], ["postgres", "failed"], case)
        self.assertEqual(case["rc"], 1, case)
        self.assertFalse(any("identity" in line for line in case["LOG"]), case["LOG"])
        self.assertTrue(any(line.split()[:1] == ["info"] for line in self.case("docker-calls")["OUT"]),
                        self.case("docker-calls"))

    def test_root_still_refuses_a_group_readable_identity(self):
        case = self.case("identity-0640")
        self.assertEqual(case["rc"], 1, case)
        self.assertEqual(self.manifest_row("identity-0640")[1:3], ["env", "failed"])
        self.assertTrue(any("must have no group or other permissions" in line for line in case["LOG"]),
                        case["LOG"])

    def test_old_env_file_mode_is_refused_before_any_work(self):
        case = self.case("env-0640")
        self.assertEqual(case["rc"], 1, case)
        self.assertEqual(case["MANIFEST"], [], case)
        self.assertTrue(any("mode 640, expected 0600 or 0400" in line for line in case["OUT"]), case["OUT"])

    def test_modes_and_no_key_copy(self):
        self.assertEqual(self.case("root-mode")["OUT"], ["root:root 700"])
        self.assertEqual(self.case("identity-mode")["OUT"], ["hp-deploy:hp-deploy 600"])
        self.assertEqual(self.case("identity-copies")["OUT"],
                         ["/home/hp-deploy/.config/rpg-mmo/tenant-secrets/identity"])

    def test_no_secret_in_output_or_logs(self):
        for marker in ("redis-secret-marker", "pg-secret-marker", "TLS-PRIVATE-marker"):
            self.assertNotIn(marker, self.raw)


if __name__ == "__main__":
    unittest.main()
