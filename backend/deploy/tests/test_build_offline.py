"""Offline contracts for the offline game server build, runnable by pytest and unittest.

No Docker is needed. The Dockerfile is checked as text. The script runs under bash with
--dry-run (a docker shim on PATH records any call) and --print-sgl-id. Cases skip when
bash or git is missing.
"""

import importlib.util
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest

DEPLOY = Path(__file__).resolve().parent.parent
DOCKERFILE = DEPLOY / "docker" / "Dockerfile.gameserver-dotnet.offline"
SCRIPT = DEPLOY / "docker" / "build-offline.sh"
IN_TREE_SGL = DEPLOY.parent / "gameserver-dotnet" / "Shared.GameLogic"


SGL_TOOL = DEPLOY.parent.parent / "tools" / "sgl-identity" / "sgl-identity.py"


def load_sgl_tool():
    """Import tools/sgl-identity/sgl-identity.py by path (the name has a hyphen)."""
    if not SGL_TOOL.exists():
        return None
    spec = importlib.util.spec_from_file_location("sgl_identity_tool", SGL_TOOL)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SGL_ID_TOOL = load_sgl_tool()


def write_sgl_tree(sgl, fresh=True, extra_noise=True):
    """Write a small SGL tree: a CRLF file, a nested dir, bin/obj noise, package.json.

    With fresh=True the root SglIdentity.cs is rendered with the real tool, so the id in it
    matches the tree. Returns the computed id.
    """
    (sgl / "Systems" / "Deep").mkdir(parents=True)
    (sgl / "A.cs").write_bytes(b"class A { const int X = 1; }\r\nclass A2 {}\r\n")
    (sgl / "Systems" / "B.cs").write_bytes(b"class B {}\n")
    (sgl / "Systems" / "Deep" / "C.cs").write_bytes("class C { string s = \"é\"; }\n".encode("utf-8"))
    (sgl / "package.json").write_text('{"name": "x", "version": "1.2.3"}\n', encoding="utf-8")
    if extra_noise:
        (sgl / "bin").mkdir()
        (sgl / "bin" / "Junk.cs").write_text("class Junk {}\n", encoding="utf-8")
        (sgl / "Systems" / "obj").mkdir()
        (sgl / "Systems" / "obj" / "Gen.cs").write_text("class Gen {}\n", encoding="utf-8")
        (sgl / "Systems" / "B.cs.meta").write_text("guid: 1\n", encoding="utf-8")
    sgl_id = SGL_ID_TOOL.compute_id(str(sgl))
    if fresh:
        (sgl / "SglIdentity.cs").write_text(SGL_ID_TOOL.render(sgl_id, "1.2.3"),
                                            encoding="utf-8", newline="\n")
    return sgl_id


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


CHECK_RE = re.compile(r"^RUN python3 - <<'SGLCHECK'\n(.*?)\nSGLCHECK\n", re.M | re.S)


class SglIdentityDockerfileTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.text = DOCKERFILE.read_text(encoding="utf-8")
        cls.stages = stage_blocks(cls.text)

    def test_python3_only_in_prefetch(self):
        self.assertRegex(self.stages["prefetch"], r"apk add --no-cache [^\n]*\bpython3\b")
        runtime = self.stages["runtime"]
        self.assertNotIn("python3", runtime)
        self.assertNotIn("apk add", runtime)

    def test_check_runs_after_strip_and_before_publish(self):
        compile_stage = self.stages["compile"]
        strip = compile_stage.index("RUN find Shared.GameLogic -type l -delete")
        check = compile_stage.index("<<'SGLCHECK'")
        publish = compile_stage.index("RUN --network=none")
        self.assertLess(strip, check)
        self.assertLess(check, publish)
        # The strip's last command (the platform obj copy) comes before the check too.
        self.assertLess(compile_stage.index("cp -a /platform/gameserver-obj"), check)
        self.assertIn("ARG SGL_ID", compile_stage)
        self.assertLess(compile_stage.index("ARG SGL_ID"), check)

    def test_check_never_writes_sgl_identity(self):
        match = CHECK_RE.search(self.text)
        self.assertIsNotNone(match, "no SGLCHECK heredoc RUN")
        body = match.group(1)
        self.assertNotRegex(body, r"open\([^)]*[\"']w")
        for token in ("SGL_ID_MISSING", "SGL_ID_STALE", "SGL_ID_ARG_MISMATCH", "SGL_ID_OK",
                      "--write"):
            self.assertIn(token, body)

    def test_runtime_label_and_env(self):
        runtime = self.stages["runtime"]
        self.assertIn("ARG SGL_ID", runtime)
        self.assertRegex(runtime, r'io\.cuvara\.sgl\.id="\$\{SGL_ID\}"')
        self.assertRegex(runtime, r"GAMESERVER_SGL_TREE_ID=\$\{SGL_TREE_ID\}")
        self.assertRegex(runtime, r"GAMESERVER_SGL_TREE_ID_KIND=\$\{SGL_TREE_ID_KIND\}")
        self.assertRegex(runtime, r"GAMESERVER_BUILD_ID=\$\{BUILD_ID\}")
        # ENV and labels sit after the copies to keep the AOT layers cached.
        self.assertLess(runtime.index("COPY ${CONTENT_DIR}/"), runtime.index("ENV GAMESERVER_SGL_TREE_ID"))
        self.assertLess(runtime.index("COPY --from=compile"), runtime.index("io.cuvara.sgl.id"))

    def test_runtime_sets_no_admission_knobs(self):
        runtime = self.stages["runtime"]
        self.assertNotIn("GAMESERVER_REQUIRE_SGL_ID", runtime)
        self.assertNotIn("GAMESERVER_SGL_MISMATCH", runtime)


@unittest.skipUnless(SGL_ID_TOOL, "tools/sgl-identity/sgl-identity.py not available")
class SglIdentityCheckHeredocTests(unittest.TestCase):
    """Run the compile stage's check script (extracted from the Dockerfile) on temp trees."""

    @classmethod
    def setUpClass(cls):
        match = CHECK_RE.search(DOCKERFILE.read_text(encoding="utf-8"))
        assert match, "no SGLCHECK heredoc RUN"
        cls.body = match.group(1)

    def run_check(self, root, sgl_id_arg=None):
        script = Path(root) / "check.py"
        script.write_text(self.body + "\n", encoding="utf-8", newline="\n")
        env = dict(os.environ)
        env.pop("SGL_ID", None)
        if sgl_id_arg is not None:
            env["SGL_ID"] = sgl_id_arg
        return subprocess.run([sys.executable, "-I", str(script)], cwd=str(Path(root) / "work"),
                              capture_output=True, text=True, encoding="utf-8", env=env,
                              timeout=60)

    def make_tree(self, root, **kwargs):
        (Path(root) / "work").mkdir()
        sgl = Path(root) / "work" / "Shared.GameLogic"
        sgl.mkdir()
        return sgl, write_sgl_tree(sgl, **kwargs)

    def test_fresh_id_passes_and_equals_the_tool(self):
        with tempfile.TemporaryDirectory() as root:
            sgl, sgl_id = self.make_tree(root)
            result = self.run_check(root)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.strip(), "SGL_ID_OK " + sgl_id)
            self.assertEqual(sgl_id, SGL_ID_TOOL.compute_id(str(sgl)))
            # Never rewritten.
            self.assertIn(sgl_id, (sgl / "SglIdentity.cs").read_text(encoding="utf-8"))

    def test_stale_id_fails_with_both_ids_and_the_write_command(self):
        with tempfile.TemporaryDirectory() as root:
            sgl, sgl_id = self.make_tree(root)
            before = (sgl / "SglIdentity.cs").read_bytes()
            (sgl / "Systems" / "B.cs").write_bytes(b"class B { int changed; }\n")
            computed = SGL_ID_TOOL.compute_id(str(sgl))
            self.assertNotEqual(computed, sgl_id)
            result = self.run_check(root)
            self.assertEqual(result.returncode, 1)
            self.assertTrue(result.stderr.startswith("SGL_ID_STALE:"), result.stderr)
            self.assertIn(sgl_id, result.stderr)
            self.assertIn(computed, result.stderr)
            self.assertIn("python3 SglTools/sgl-identity.py --sgl-dir <package dir> --write",
                          result.stderr)
            self.assertIn("python3 tools/sgl-identity/sgl-identity.py --write", result.stderr)
            self.assertEqual((sgl / "SglIdentity.cs").read_bytes(), before)

    def test_missing_file_fails(self):
        with tempfile.TemporaryDirectory() as root:
            sgl, sgl_id = self.make_tree(root, fresh=False)
            result = self.run_check(root)
            self.assertEqual(result.returncode, 1)
            self.assertTrue(result.stderr.startswith("SGL_ID_MISSING:"), result.stderr)
            self.assertIn(sgl_id, result.stderr)
            self.assertIn("--write", result.stderr)
            self.assertFalse((sgl / "SglIdentity.cs").exists(), "the check wrote the file")

    def test_file_without_id_fails_as_missing(self):
        with tempfile.TemporaryDirectory() as root:
            sgl, _ = self.make_tree(root, fresh=False)
            (sgl / "SglIdentity.cs").write_text("namespace X { }\n", encoding="utf-8")
            result = self.run_check(root)
            self.assertEqual(result.returncode, 1)
            self.assertTrue(result.stderr.startswith("SGL_ID_MISSING:"), result.stderr)

    def test_arg_mismatch_fails_and_matching_or_unknown_passes(self):
        with tempfile.TemporaryDirectory() as root:
            _, sgl_id = self.make_tree(root)
            bad = self.run_check(root, sgl_id_arg="sgl1-sha256:" + "0" * 64)
            self.assertEqual(bad.returncode, 1)
            self.assertTrue(bad.stderr.startswith("SGL_ID_ARG_MISMATCH:"), bad.stderr)
            for value in (sgl_id, "unknown", ""):
                ok = self.run_check(root, sgl_id_arg=value)
                self.assertEqual(ok.returncode, 0, ok.stderr)
                self.assertIn("SGL_ID_OK " + sgl_id, ok.stdout)

    def test_stripped_tree_gives_the_same_id_as_the_full_tree(self):
        # The compile stage hashes after the strip: non-.cs files and bin/obj are gone.
        with tempfile.TemporaryDirectory() as root:
            sgl, sgl_id = self.make_tree(root)
            shutil.rmtree(sgl / "bin")
            shutil.rmtree(sgl / "Systems" / "obj")
            (sgl / "package.json").unlink()
            (sgl / "Systems" / "B.cs.meta").unlink()
            result = self.run_check(root)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("SGL_ID_OK " + sgl_id, result.stdout)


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

    def run_with_tree(self, mutate=None, drop_identity=False):
        """Dry-run the script on a temp SGL tree. Returns (result, sgl_id, marker, sgl dir)."""
        if SGL_ID_TOOL is None:
            self.skipTest("tools/sgl-identity/sgl-identity.py not available")
        root = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, root, True)
        shim_dir, marker = self.make_shim(root)
        sgl = Path(root) / "sgl"
        sgl.mkdir()
        sgl_id = write_sgl_tree(sgl)
        if mutate:
            mutate(sgl)
        if drop_identity:
            (sgl / "SglIdentity.cs").unlink()
        env = {"PATH": shim_dir.as_posix() + os.pathsep + os.environ["PATH"],
               "PYTHON": sys.executable}
        result = run_script("--dry-run", "--sgl", sgl.as_posix(), "--build-id", "t", env=env)
        return result, sgl_id, marker, sgl

    def test_fresh_sgl_identity_passes_and_is_passed_as_build_arg(self):
        result, sgl_id, marker, sgl = self.run_with_tree()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("# SGL id:      " + sgl_id, result.stdout)
        builds = [l for l in result.stdout.splitlines()
                  if l.startswith("+ ") and "docker build" in l]
        self.assertEqual(len(builds), 2)
        self.assertNotIn("SGL_ID=", builds[0])
        self.assertIn("--build-arg SGL_ID=" + sgl_id, builds[1])
        self.assertFalse(marker.exists())

    def test_stale_sgl_identity_fails_before_any_docker_call(self):
        def edit(sgl):
            (sgl / "Systems" / "B.cs").write_bytes(b"class B { int changed; }\n")
        result, sgl_id, marker, sgl = self.run_with_tree(mutate=edit)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("SglIdentity.cs is stale", result.stderr)
        self.assertIn(sgl_id, result.stderr)
        self.assertIn(SGL_ID_TOOL.compute_id(str(sgl)), result.stderr)
        self.assertIn("python3 SglTools/sgl-identity.py --sgl-dir <package dir> --write",
                      result.stderr)
        self.assertIn("python3 tools/sgl-identity/sgl-identity.py --write", result.stderr)
        self.assertNotIn("+ ", result.stdout, "a docker command was printed before the check")
        self.assertFalse(marker.exists())
        # The script never rewrites the customer's file.
        self.assertIn(sgl_id, (sgl / "SglIdentity.cs").read_text(encoding="utf-8"))

    def test_missing_sgl_identity_fails(self):
        result, _, marker, sgl = self.run_with_tree(drop_identity=True)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("SglIdentity.cs is missing", result.stderr)
        self.assertIn("--write", result.stderr)
        self.assertNotIn("+ ", result.stdout)
        self.assertFalse(marker.exists())
        self.assertFalse((sgl / "SglIdentity.cs").exists(), "the script created the file")

    def test_sgl_identity_without_id_fails(self):
        def edit(sgl):
            (sgl / "SglIdentity.cs").write_text("namespace X { }\n", encoding="utf-8")
        result, _, _, _ = self.run_with_tree(mutate=edit)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("carries no Id", result.stderr)

    def test_host_check_ignores_non_cs_files(self):
        # A file the strip would delete (a .props, a .meta) must not change the id.
        def edit(sgl):
            (sgl / "Directory.Build.props").write_text("<Project/>", encoding="utf-8")
            (sgl / "Extra.cs.meta").write_text("guid: 2\n", encoding="utf-8")
        result, _, _, _ = self.run_with_tree(mutate=edit)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_print_sgl_id_needs_no_identity_file(self):
        with tempfile.TemporaryDirectory() as root:
            sgl = Path(root) / "sgl"
            sgl.mkdir()
            (sgl / "a.cs").write_text("class A {}\n", encoding="utf-8", newline="\n")
            result = run_script("--print-sgl-id", "--sgl", sgl.as_posix())
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(len(result.stdout.split()), 2)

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
