"""Offline contracts for the offline game server build, runnable by pytest and unittest.

No Docker is needed. The Dockerfile is checked as text. The script runs under bash with
--dry-run (a docker shim on PATH records any call) and --print-sgl-id. Cases skip when
bash or git is missing.
"""

import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import unittest

DEPLOY = Path(__file__).resolve().parent.parent
DOCKERFILE = DEPLOY / "docker" / "Dockerfile.gameserver-dotnet.offline"
SCRIPT = DEPLOY / "docker" / "build-offline.sh"
IN_TREE_SGL = DEPLOY.parent / "gameserver-dotnet" / "Shared.GameLogic"


def find_bash():
    if os.name == "nt":
        candidate = Path("C:/Program Files/Git/bin/bash.exe")
        return str(candidate) if candidate.exists() else None
    return shutil.which("bash")


BASH = find_bash()
GIT = shutil.which("git")


def run_script(*args, env=None):
    full_env = dict(os.environ)
    full_env.update(env or {})
    return subprocess.run(
        [BASH, SCRIPT.as_posix(), *args],
        capture_output=True, text=True, encoding="utf-8", env=full_env, timeout=120,
    )


def git_out(cwd, *args):
    return subprocess.run(
        [GIT, "-C", str(cwd), *args], capture_output=True, text=True, encoding="utf-8",
    )


def stage_blocks(text):
    """Map stage name to its text, split on FROM lines."""
    parts = re.split(r"^(FROM .*)$", text, flags=re.M)
    stages = {}
    for header, body in zip(parts[1::2], parts[2::2]):
        match = re.search(r"\bAS\s+(\w+)\s*$", header)
        if match:
            stages[match.group(1)] = header + body
    return stages


class DockerfileTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.text = DOCKERFILE.read_text(encoding="utf-8")
        cls.stages = stage_blocks(cls.text)

    def test_has_the_four_stages(self):
        for name in ("sgl", "prefetch", "compile", "runtime"):
            self.assertIn(name, self.stages)

    def test_publish_runs_offline_without_restore(self):
        match = re.search(r"^RUN --network=none\b.*?(?=^\S)", self.stages["compile"],
                          re.M | re.S)
        self.assertIsNotNone(match, "no RUN --network=none in compile stage")
        block = match.group(0)
        self.assertIn("dotnet publish", block)
        self.assertIn("--no-restore", block)
        self.assertIn("OFFLINE_OK", block)
        self.assertIn("NETWORK_AVAILABLE", block)

    def test_no_other_publish_or_restore_in_compile(self):
        compile_stage = self.stages["compile"]
        self.assertEqual(compile_stage.count("dotnet publish"), 1)
        self.assertNotIn("dotnet restore", compile_stage)

    def test_restore_uses_clean_nuget_org_only_config(self):
        prefetch = self.stages["prefetch"]
        self.assertIn("<clear />", prefetch.replace("<clear/>", "<clear />"))
        sources = re.findall(r'<add key="([^"]+)" value="([^"]+)"', prefetch)
        self.assertEqual(sources, [("nuget.org", "https://api.nuget.org/v3/index.json")])
        restore = re.search(r"RUN dotnet restore.*?(?=^\S)", prefetch, re.M | re.S)
        self.assertIsNotNone(restore)
        self.assertIn("--configfile /platform-nuget.config", restore.group(0))
        self.assertIn("--packages /nuget", restore.group(0))

    def strip_block(self):
        match = re.search(r"^RUN find Shared\.GameLogic -type l -delete.*?(?=^\S)",
                          self.stages["compile"], re.M | re.S)
        self.assertIsNotNone(match, "no symlink-delete + strip RUN in compile stage")
        return match.group(0)

    def run_commands(self):
        """The strip RUN split into its && separated commands."""
        block = self.strip_block()
        block = block[len("RUN "):].replace("\\" + chr(10), " ")
        return [c.strip() for c in block.split("&&")]

    def test_customer_files_deleted_then_platform_csproj_restored(self):
        compile_stage = self.stages["compile"]
        copy_sgl = compile_stage.index("COPY --from=sgl")
        delete = compile_stage.index("! -name '*.cs' -delete")
        restore_csproj = compile_stage.index("cp /platform/Shared.GameLogic.csproj")
        self.assertLess(copy_sgl, delete)
        self.assertLess(delete, restore_csproj)

    def test_strip_is_an_allowlist_of_dot_cs(self):
        commands = self.run_commands()
        deletes = [c for c in commands if c.startswith("find") and "-delete" in c]
        self.assertIn("find Shared.GameLogic -type f ! -name '*.cs' -delete", deletes)
        # Allowlist, not a name denylist: no build-file name is matched in the strip.
        block = self.strip_block()
        for name in ("*.csproj", "*.props", "*.targets", "*.resx", "*.user",
                     "nuget.config", "global.json", "*.globalconfig", ".editorconfig",
                     "*.rsp", "Directory.Build"):
            self.assertNotIn(name, block)

    def test_strip_removes_resx_and_csproj_user_in_a_real_find(self):
        # Run the strip's own find commands on a scratch tree: .cs survives, everything
        # else (a resx, a csproj.user, a props, a case-variant .CS) goes.
        if shutil.which("find") is None or BASH is None:
            self.skipTest("find or bash not available")
        deletes = [c for c in self.run_commands()
                   if c.startswith("find") and "-delete" in c]
        with tempfile.TemporaryDirectory() as root:
            tree = Path(root) / "Shared.GameLogic"
            (tree / "sub").mkdir(parents=True)
            keep = ["A.cs", "sub/B.cs"]
            drop = ["Leak.resx", "Shared.GameLogic.csproj.user", "Directory.Build.props",
                    "Evil.targets", "NuGet.config", "global.json", "x.globalconfig",
                    ".editorconfig", "r.rsp", "sub/Upper.CS", "sub/notes.json"]
            for rel in keep + drop:
                (tree / rel).write_text("x", encoding="utf-8")
            for command in deletes:
                result = subprocess.run([BASH, "-c", command], cwd=root,
                                        capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
            for rel in keep:
                self.assertTrue((tree / rel).exists(), rel + " was deleted")
            for rel in drop:
                self.assertFalse((tree / rel).exists(), rel + " survived the strip")

    def test_strip_removes_fifo_in_a_real_find(self):
        # A FIFO named Directory.Build.props is not a regular file; the strip must delete
        # it, or MSBuild blocks on reading it and the build hangs.
        if not hasattr(os, "mkfifo") or shutil.which("find") is None or BASH is None:
            self.skipTest("mkfifo, find or bash not available")
        self.assertIn("find Shared.GameLogic ! -type f ! -type d -delete", self.run_commands())
        deletes = [c for c in self.run_commands()
                   if c.startswith("find") and "-delete" in c]
        with tempfile.TemporaryDirectory() as root:
            tree = Path(root) / "Shared.GameLogic"
            (tree / "sub").mkdir(parents=True)
            (tree / "A.cs").write_text("x", encoding="utf-8")
            os.mkfifo(tree / "Directory.Build.props")
            os.mkfifo(tree / "sub" / "Pipe.cs")
            for command in deletes:
                result = subprocess.run([BASH, "-c", command], cwd=root,
                                        capture_output=True, text=True, timeout=30)
                self.assertEqual(result.returncode, 0, result.stderr)
            self.assertTrue((tree / "A.cs").exists())
            self.assertFalse(os.path.lexists(tree / "Directory.Build.props"))
            self.assertFalse(os.path.lexists(tree / "sub" / "Pipe.cs"))

    def test_strip_deletes_symlinks_first_and_has_no_name_delete(self):
        block = self.strip_block()
        links = block.index("-type l -delete")
        allow = block.index("! -name '*.cs' -delete")
        restore = block.index("cp /platform/Shared.GameLogic.csproj")
        self.assertLess(links, allow)
        self.assertLess(allow, restore)
        self.assertNotIn("-iname", block)

    def test_doc_lists_denylist_names_as_examples_of_the_allowlist(self):
        doc = (DEPLOY / "docs" / "BUILD-OFFLINE.md").read_text(encoding="utf-8")
        self.assertIn("! -name '*.cs'", doc)
        for name in ("resx", "csproj.user", "props", "targets", "NuGet.config",
                     "global.json", "globalconfig", "editorconfig", "rsp"):
            self.assertIn(name, doc)

    def test_offline_proof_checks_interfaces_and_fetch(self):
        match = re.search(r"^RUN --network=none\b.*?(?=^\S)", self.stages["compile"],
                          re.M | re.S)
        block = match.group(0)
        self.assertIn("/sys/class/net", block)
        self.assertRegex(block, r'\[ "\$ifaces" != "lo" \]')
        self.assertIn("wget", block)
        self.assertLess(block.index("/sys/class/net"), block.index("OFFLINE_OK"))
        self.assertLess(block.index("wget"), block.index("OFFLINE_OK"))

    def test_platform_restore_output_replaces_customer_obj(self):
        compile_stage = self.stages["compile"]
        self.assertIn("rm -rf GameServer/bin GameServer/obj", compile_stage)
        self.assertIn("cp -a /platform/sgl-obj Shared.GameLogic/obj", compile_stage)

    def test_default_sgl_context_is_in_tree(self):
        self.assertIn("COPY gameserver-dotnet/Shared.GameLogic/ /", self.stages["sgl"])

    def test_labels_present(self):
        runtime = self.stages["runtime"]
        for label in ("org.opencontainers.image.revision",
                      "io.cuvara.sgl.tree-id",
                      "io.cuvara.sgl.tree-id-kind",
                      "io.cuvara.sgl.version",
                      "io.cuvara.build.id"):
            self.assertRegex(runtime, re.escape(label) + r'="\$\{[A-Z_]+\}"')


class ScriptStaticTests(unittest.TestCase):
    def test_never_pushes(self):
        executable = []
        for line in SCRIPT.read_text(encoding="utf-8").splitlines():
            stripped = line.strip()
            if stripped.startswith("#") or re.match(r"echo\b", stripped):
                continue
            executable.append(stripped)
        text = "\n".join(executable)
        self.assertNotIn("docker push", text)
        self.assertNotIn("--push", text)

    @unittest.skipUnless(BASH, "bash not available")
    def test_bash_syntax(self):
        result = subprocess.run([BASH, "-n", SCRIPT.as_posix()],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)


@unittest.skipUnless(BASH and GIT, "bash or git not available")
class ScriptRunTests(unittest.TestCase):
    def make_shim(self, root):
        """A docker shim that records every call; a dry run must not touch it."""
        shim_dir = Path(root) / "shim"
        shim_dir.mkdir()
        marker = Path(root) / "docker-called"
        shim = shim_dir / "docker"
        shim.write_text('#!/bin/sh\necho "$@" >> "%s"\nexit 1\n' % marker.as_posix(),
                        encoding="utf-8", newline="\n")
        shim.chmod(shim.stat().st_mode | stat.S_IEXEC)
        return shim_dir, marker

    def test_dry_run_prints_prefetch_before_full_build_and_runs_nothing(self):
        with tempfile.TemporaryDirectory() as root:
            shim_dir, marker = self.make_shim(root)
            env = {"PATH": shim_dir.as_posix() + os.pathsep + os.environ["PATH"]}
            result = run_script("--dry-run", "--build-id", "test-id", "--revision", "abc123",
                                env=env)
            self.assertEqual(result.returncode, 0, result.stderr)
            lines = [l for l in result.stdout.splitlines() if " docker build " in l + " "
                     and l.startswith("+ ")]
            self.assertEqual(len(lines), 2, result.stdout)
            self.assertIn("--target prefetch", lines[0])
            self.assertNotIn("--build-context", lines[0])
            self.assertIn("--build-context sgl=", lines[1])
            self.assertNotIn("--target", lines[1])
            self.assertIn("GIT_REVISION=abc123", lines[1])
            self.assertIn("BUILD_ID=test-id", lines[1])
            self.assertFalse(marker.exists(), "docker ran during --dry-run")
            for line in result.stdout.splitlines():
                if line.startswith("+ "):
                    self.assertNotIn("docker push", line)
                    self.assertNotIn("--push", line)

    def build_lines(self, *args, env=None):
        result = run_script("--dry-run", *args, env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        return [l for l in result.stdout.splitlines()
                if l.startswith("+ ") and "docker build" in l]

    def test_docker_builds_are_time_bounded_by_default(self):
        if shutil.which("timeout") is None and BASH is not None:
            probe = subprocess.run([BASH, "-c", "command -v timeout"], capture_output=True)
            if probe.returncode != 0:
                self.skipTest("no timeout command")
        lines = self.build_lines()
        self.assertEqual(len(lines), 2)
        for line in lines:
            self.assertTrue(line.startswith("+ timeout --kill-after=30 3600 docker build"), line)

    def test_timeout_option_and_zero_disables(self):
        lines = self.build_lines("--timeout", "0")
        self.assertEqual(len(lines), 2)
        for line in lines:
            self.assertTrue(line.startswith("+ docker build"), line)
        result = run_script("--dry-run", "--timeout", "abc")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("--timeout must be a whole number", result.stderr)

    def sgl_id(self, directory):
        result = run_script("--print-sgl-id", "--sgl", Path(directory).as_posix())
        self.assertEqual(result.returncode, 0, result.stderr)
        parts = result.stdout.split()
        self.assertEqual(len(parts), 2, result.stdout)
        return parts[0], parts[1]

    def test_print_sgl_id_outside_git_is_sha256_files_and_content_sensitive(self):
        with tempfile.TemporaryDirectory() as root:
            top = git_out(root, "rev-parse", "--show-toplevel")
            if top.returncode == 0:
                self.skipTest("temp directory is inside a git work tree")
            sgl = Path(root) / "sgl"
            (sgl / "sub").mkdir(parents=True)
            (sgl / "a.cs").write_text("class A { const int X = 1; }\n", encoding="utf-8",
                                      newline="\n")
            (sgl / "sub" / "b.cs").write_text("class B {}\n", encoding="utf-8", newline="\n")
            kind1, id1 = self.sgl_id(sgl)
            kind2, id2 = self.sgl_id(sgl)
            self.assertEqual(kind1, "sha256-files")
            self.assertRegex(id1, r"^[0-9a-f]{64}$")
            self.assertEqual((kind1, id1), (kind2, id2), "id is not stable across runs")
            (sgl / "a.cs").write_text("class A { const int X = 2; }\n", encoding="utf-8",
                                      newline="\n")
            kind3, id3 = self.sgl_id(sgl)
            self.assertEqual(kind3, "sha256-files")
            self.assertNotEqual(id1, id3, "id did not change with file content")

    def test_print_sgl_id_ignores_bin_and_obj(self):
        with tempfile.TemporaryDirectory() as root:
            if git_out(root, "rev-parse", "--show-toplevel").returncode == 0:
                self.skipTest("temp directory is inside a git work tree")
            sgl = Path(root) / "sgl"
            sgl.mkdir()
            (sgl / "a.cs").write_text("class A {}\n", encoding="utf-8", newline="\n")
            _, before = self.sgl_id(sgl)
            (sgl / "obj").mkdir()
            (sgl / "obj" / "junk.txt").write_text("x", encoding="utf-8")
            _, after = self.sgl_id(sgl)
            self.assertEqual(before, after)

    def make_repo(self, root):
        repo = Path(root) / "repo"
        sgl = repo / "sgl"
        sgl.mkdir(parents=True)
        (sgl / "a.cs").write_text("class A {}\n", encoding="utf-8", newline="\n")
        (repo / ".gitignore").write_text("*.secret\n", encoding="utf-8", newline="\n")
        git = ["-c", "user.name=t", "-c", "user.email=t@example.com",
               "-c", "commit.gpgsign=false"]
        for args in (["init", "-q"], ["add", "-A"], [*git, "commit", "-q", "-m", "init"]):
            self.assertEqual(git_out(repo, *args).returncode, 0, args)
        return repo, sgl

    def test_git_tree_only_when_nothing_shows_in_status(self):
        with tempfile.TemporaryDirectory() as root:
            repo, sgl = self.make_repo(root)
            kind, tree_id = self.sgl_id(sgl)
            self.assertEqual(kind, "git-tree")
            self.assertEqual(tree_id, git_out(repo, "rev-parse", "HEAD:sgl").stdout.strip())
            # bin/ and obj/ are discarded by the compile stage: they do not dirty the id.
            (sgl / "obj").mkdir()
            (sgl / "obj" / "junk.cs").write_text("x", encoding="utf-8")
            self.assertEqual(self.sgl_id(sgl), (kind, tree_id))

    def test_git_ignored_file_forces_sha256_files(self):
        with tempfile.TemporaryDirectory() as root:
            _, sgl = self.make_repo(root)
            (sgl / "Hidden.secret").write_text("class H {}\n", encoding="utf-8", newline="\n")
            kind, tree_id = self.sgl_id(sgl)
            self.assertEqual(kind, "sha256-files")
            self.assertRegex(tree_id, r"^[0-9a-f]{64}$")

    def test_staged_rename_out_of_bin_forces_sha256_files(self):
        with tempfile.TemporaryDirectory() as root:
            repo, sgl = self.make_repo(root)
            (sgl / "bin").mkdir()
            (sgl / "bin" / "Old.cs").write_text("class O {}\n", encoding="utf-8",
                                                  newline="\n")
            git = ["-c", "user.name=t", "-c", "user.email=t@example.com",
                   "-c", "commit.gpgsign=false"]
            for args in (["add", "-f", "-A"], [*git, "commit", "-q", "-m", "bin"],
                         ["mv", "sgl/bin/Old.cs", "sgl/Evil.cs"]):
                self.assertEqual(git_out(repo, *args).returncode, 0, args)
            kind, _ = self.sgl_id(sgl)
            self.assertEqual(kind, "sha256-files",
                             "a rename out of bin/ must not hide the built file")

    def test_hidden_untracked_file_forces_sha256_files(self):
        with tempfile.TemporaryDirectory() as root:
            repo, sgl = self.make_repo(root)
            self.assertEqual(
                git_out(repo, "config", "status.showUntrackedFiles", "no").returncode, 0)
            (sgl / "New.cs").write_text("class N {}\n", encoding="utf-8", newline="\n")
            kind, _ = self.sgl_id(sgl)
            self.assertEqual(kind, "sha256-files")

    def test_print_sgl_id_in_tree_is_git_tree_when_clean(self):
        if git_out(IN_TREE_SGL, "rev-parse", "--show-toplevel").returncode != 0:
            self.skipTest("in-tree SGL is not in a git work tree")
        # The script's exact status command, with its bin/ and obj/ filter.
        status = git_out(IN_TREE_SGL, "status", "--porcelain", "--no-renames", "--ignored",
                         "--untracked-files=all", "--", ".")
        if status.returncode != 0:
            self.skipTest("git status failed in the in-tree SGL")
        shown = [line for line in status.stdout.splitlines()
                 if line.strip() and not re.match(r"^.. (.*/)?(bin|obj)(/|$)", line)]
        if shown:
            self.skipTest("in-tree SGL has uncommitted, untracked or ignored files")
        prefix = git_out(IN_TREE_SGL, "rev-parse", "--show-prefix").stdout.strip().rstrip("/")
        expected = git_out(IN_TREE_SGL, "rev-parse", "HEAD:" + prefix)
        if expected.returncode != 0:
            self.skipTest("in-tree SGL is not committed")
        kind, tree_id = self.sgl_id(IN_TREE_SGL)
        self.assertEqual(kind, "git-tree")
        self.assertEqual(tree_id, expected.stdout.strip())


if __name__ == "__main__":
    unittest.main()
