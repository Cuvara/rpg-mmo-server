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

    def test_customer_build_files_deleted_then_platform_csproj_restored(self):
        compile_stage = self.stages["compile"]
        copy_sgl = compile_stage.index("COPY --from=sgl")
        delete = compile_stage.index("-delete")
        restore_csproj = compile_stage.index("cp /platform/Shared.GameLogic.csproj")
        self.assertLess(copy_sgl, delete)
        self.assertLess(delete, restore_csproj)
        for pattern in ("*.csproj", "*.props", "*.targets", "nuget.config", "global.json"):
            self.assertIn(pattern, compile_stage)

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
            lines = [l for l in result.stdout.splitlines() if l.startswith("+ docker build")]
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

    def test_print_sgl_id_in_tree_is_git_tree_when_clean(self):
        if git_out(IN_TREE_SGL, "rev-parse", "--show-toplevel").returncode != 0:
            self.skipTest("in-tree SGL is not in a git work tree")
        status = git_out(IN_TREE_SGL, "status", "--porcelain", "--", ".")
        if status.stdout.strip():
            self.skipTest("in-tree SGL has uncommitted changes")
        prefix = git_out(IN_TREE_SGL, "rev-parse", "--show-prefix").stdout.strip().rstrip("/")
        expected = git_out(IN_TREE_SGL, "rev-parse", "HEAD:" + prefix)
        if expected.returncode != 0:
            self.skipTest("in-tree SGL is not committed")
        kind, tree_id = self.sgl_id(IN_TREE_SGL)
        self.assertEqual(kind, "git-tree")
        self.assertEqual(tree_id, expected.stdout.strip())


if __name__ == "__main__":
    unittest.main()
