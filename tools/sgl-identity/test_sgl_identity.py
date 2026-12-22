"""Unit tests for sgl-identity.py. Fixtures are built in a temp dir at runtime."""

import contextlib
import importlib.util
import io
import os
import shutil
import sys
import tempfile
import unittest
from unittest import mock

_HERE = os.path.dirname(os.path.abspath(__file__))
# Loading the script by path would otherwise write tools/sgl-identity/__pycache__/ for it.
sys.dont_write_bytecode = True
_spec = importlib.util.spec_from_file_location("sgl_identity", os.path.join(_HERE, "sgl-identity.py"))
sgl = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(sgl)

# Pins the record format. Change it only together with the "sgl1" prefix.
KNOWN_FIXTURE_ID = "sgl1-sha256:b3966d18e4d5099e78e8bfd1fdd81596dc1a9ca6fa039568b9eb463423f8c486"


def put(root, rel, data):
    path = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(path), exist_ok=True)
    if isinstance(data, str):
        data = data.encode("utf-8")
    with open(path, "wb") as handle:
        handle.write(data)


class SglIdentityTests(unittest.TestCase):
    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="sgl-identity-")
        self.addCleanup(shutil.rmtree, self.root, True)
        put(self.root, "package.json", '{"version": "1.2.3"}')
        put(self.root, "A.cs", "class A {}\nint x;\n")
        put(self.root, "Sub/B.cs", "class B {}\n")
        self.contract = os.path.join(self.root, "engine-contract-version")
        put(self.root, "engine-contract-version", "0.2\n")

    def id(self):
        return sgl.compute_id(self.root)

    def run_main(self, *args):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = sgl.main(
                ["--sgl-dir", self.root, "--engine-contract-file", self.contract] + list(args)
            )
        return code, out.getvalue(), err.getvalue()

    def test_known_vector(self):
        root = tempfile.mkdtemp(prefix="sgl-identity-vec-")
        self.addCleanup(shutil.rmtree, root, True)
        put(root, "A.cs", "class A {}\n")
        put(root, "Sub/B.cs", "class B {}\n")
        self.assertEqual(KNOWN_FIXTURE_ID, sgl.compute_id(root))

    def test_id_has_prefix(self):
        self.assertTrue(self.id().startswith("sgl1-sha256:"))
        self.assertEqual(len("sgl1-sha256:") + 64, len(self.id()))

    def test_crlf_and_lf_give_one_id(self):
        lf = self.id()
        put(self.root, "A.cs", "class A {}\r\nint x;\r\n")
        put(self.root, "Sub/B.cs", "class B {}\r\n")
        self.assertEqual(lf, self.id())

    def test_lone_cr_is_content(self):
        before = self.id()
        put(self.root, "Sub/B.cs", "class B {}\r")
        self.assertNotEqual(before, self.id())

    def test_add_file_changes_id(self):
        before = self.id()
        put(self.root, "C.cs", "class C {}\n")
        self.assertNotEqual(before, self.id())

    def test_rename_file_changes_id(self):
        before = self.id()
        os.rename(os.path.join(self.root, "A.cs"), os.path.join(self.root, "Renamed.cs"))
        self.assertNotEqual(before, self.id())

    def test_edit_file_changes_id(self):
        before = self.id()
        put(self.root, "A.cs", "class A {}\nint y;\n")
        self.assertNotEqual(before, self.id())

    def test_ignored_files_do_not_change_id(self):
        before = self.id()
        put(self.root, "A.cs.meta", "guid: 1\n")
        put(self.root, "data.json", "{}")
        put(self.root, "notes.txt", "x")
        put(self.root, "bin/Debug/Gen.cs", "class Gen {}\n")
        put(self.root, "obj/Gen.cs", "class Gen {}\n")
        put(self.root, "Sub/obj/Gen.cs", "class Gen {}\n")
        put(self.root, "SglIdentity.cs", "// anything\n")
        self.assertEqual(before, self.id())
        put(self.root, "A.cs.meta", "guid: 2\n")
        put(self.root, "data.json", '{"a": 1}')
        put(self.root, "SglIdentity.cs", "// something else\n")
        self.assertEqual(before, self.id())

    def test_path_is_relative_to_package_root(self):
        other = tempfile.mkdtemp(prefix="sgl-identity-copy-")
        self.addCleanup(shutil.rmtree, other, True)
        copy = os.path.join(other, "Packages", "com.rpgmmo.shared-gamelogic")
        shutil.copytree(self.root, copy)
        self.assertEqual(self.id(), sgl.compute_id(copy))

    def test_check_fails_when_missing_then_passes_after_write(self):
        code, _, err = self.run_main("--check")
        self.assertEqual(1, code)
        # The hint names the script as reachable from the cwd, so only its tail is fixed.
        self.assertRegex(err, r"Fix: python3 \S*sgl-identity\.py --write")
        self.assertEqual(0, self.run_main("--write")[0])
        self.assertEqual(0, self.run_main("--check")[0])

    def test_check_fails_when_stale(self):
        self.run_main("--write")
        put(self.root, "A.cs", "class A {}\nint z;\n")
        self.assertEqual(1, self.run_main("--check")[0])
        self.run_main("--write")
        self.assertEqual(0, self.run_main("--check")[0])

    def test_check_fails_when_version_is_stale(self):
        self.run_main("--write")
        put(self.root, "package.json", '{"version": "1.2.4"}')
        self.assertEqual(1, self.run_main("--check")[0])

    def test_engine_contract_bare_format(self):
        put(self.root, "engine-contract-version", "\n# engine version\n\n0.2\n")
        self.assertEqual(0, self.run_main("--write")[0])
        with open(os.path.join(self.root, "SglIdentity.cs"), encoding="utf-8") as handle:
            self.assertIn('public const string EngineContract = "0.2";', handle.read())

    def test_engine_contract_key_value_format(self):
        put(self.root, "engine-contract-version", "# customer metadata\nengine_commit=abc\ncontract=0.2\n")
        self.assertEqual(0, self.run_main("--write")[0])
        with open(os.path.join(self.root, "SglIdentity.cs"), encoding="utf-8") as handle:
            self.assertIn('public const string EngineContract = "0.2";', handle.read())

    def test_engine_contract_invalid_value_exits_two(self):
        for value in ("0", "0.2.1", "contract=", "contract=0.2.1", "-1.2", "0.x", "０.２", "", "# comment\n"):
            with self.subTest(value=value):
                put(self.root, "engine-contract-version", value + "\n")
                code, _, err = self.run_main("--write")
                self.assertEqual(2, code)
                self.assertIn(self.contract, err)
                self.assertFalse(os.path.exists(os.path.join(self.root, "SglIdentity.cs")))

    def test_engine_contract_missing_file_exits_two(self):
        missing = os.path.join(self.root, "missing-contract")
        code, _, err = self.run_main("--write", "--engine-contract-file", missing)
        self.assertEqual(2, code)
        self.assertIn(missing, err)
        self.assertIn("--engine-contract-file", err)

    def test_print_does_not_require_engine_contract_file(self):
        os.remove(self.contract)
        code, out, err = self.run_main("--print")
        self.assertEqual(0, code)
        self.assertEqual(self.id() + "\n", out)
        self.assertEqual("", err)

    def test_check_fails_when_engine_contract_is_stale(self):
        self.assertEqual(0, self.run_main("--write")[0])
        put(self.root, "engine-contract-version", "0.3\n")
        code, _, err = self.run_main("--check")
        self.assertEqual(1, code)
        self.assertRegex(err, r"Fix: python3 \S*sgl-identity\.py --write")
        put(self.root, "engine-contract-version", "0.2\n")
        self.assertEqual(0, self.run_main("--check")[0])

    def test_engine_contract_line_does_not_change_id(self):
        before = self.id()
        self.assertEqual(0, self.run_main("--write")[0])
        self.assertEqual(before, self.id())
        put(self.root, "engine-contract-version", "1.3\n")
        self.assertEqual(0, self.run_main("--write")[0])
        self.assertEqual(before, self.id())

    def test_default_engine_contract_resolution_order(self):
        script_repo = os.path.join(self.root, "engine")
        cwd = os.path.join(self.root, "customer")
        script = os.path.join(script_repo, "tools", "sgl-identity", "sgl-identity.py")
        repo_contract = os.path.join(script_repo, *sgl.DEFAULT_ENGINE_CONTRACT_REL.split("/"))
        cwd_contract = os.path.join(cwd, *sgl.DEFAULT_ENGINE_CONTRACT_REL.split("/"))
        sibling_contract = os.path.join(os.path.dirname(script), "engine-contract.txt")
        put(script_repo, sgl.DEFAULT_ENGINE_CONTRACT_REL, "0.2\n")
        put(cwd, sgl.DEFAULT_ENGINE_CONTRACT_REL, "0.3\n")
        put(os.path.dirname(script), "engine-contract.txt", "contract=0.4\n")
        with mock.patch.object(sgl, "__file__", script), mock.patch.object(sgl.os, "getcwd", return_value=cwd):
            self.assertEqual(repo_contract, sgl._default_engine_contract_file())
            os.remove(repo_contract)
            self.assertEqual(cwd_contract, sgl._default_engine_contract_file())
            os.remove(cwd_contract)
            self.assertEqual(sibling_contract, sgl._default_engine_contract_file())
            os.remove(sibling_contract)
            self.assertIsNone(sgl._default_engine_contract_file())

    def test_missing_default_engine_contract_exits_two(self):
        out, err = io.StringIO(), io.StringIO()
        with mock.patch.object(sgl, "_default_engine_contract_file", return_value=None):
            with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
                code = sgl.main(["--sgl-dir", self.root, "--write"])
        self.assertEqual(2, code)
        self.assertIn("--engine-contract-file", err.getvalue())

    def test_check_tolerates_crlf_checkout_of_generated_file(self):
        self.run_main("--write")
        path = os.path.join(self.root, "SglIdentity.cs")
        with open(path, "rb") as handle:
            data = handle.read()
        put(self.root, "SglIdentity.cs", data.replace(b"\n", b"\r\n"))
        self.assertEqual(0, self.run_main("--check")[0])

    def test_written_file_shape(self):
        self.run_main("--write")
        with open(os.path.join(self.root, "SglIdentity.cs"), "rb") as handle:
            data = handle.read()
        self.assertNotIn(b"\r", data)
        text = data.decode("utf-8")
        self.assertIn("generated by tools/sgl-identity, do not edit", text)
        self.assertIn('public const string Id = "' + self.id() + '";', text)
        self.assertIn('public const string Version = "1.2.3";', text)
        self.assertIn('public const string EngineContract = "0.2";', text)

    def _symlink(self, target, rel, directory=False):
        """Create a symlink under the fixture root, or skip where symlinks cannot be made."""
        link = os.path.join(self.root, *rel.split("/"))
        os.makedirs(os.path.dirname(link), exist_ok=True)
        try:
            os.symlink(target, link, target_is_directory=directory)
        except (OSError, NotImplementedError, AttributeError) as exc:
            self.skipTest("symlinks cannot be created here: %s" % exc)
        return link

    def test_symlinked_cs_file_is_skipped(self):
        # The offline build deletes every symlink before it compiles, so the id ignores them.
        before = self.id()
        outside = tempfile.mkdtemp(prefix="sgl-identity-out-")
        self.addCleanup(shutil.rmtree, outside, True)
        put(outside, "Evil.cs", "class Evil {}\n")
        self._symlink(os.path.join(outside, "Evil.cs"), "Link.cs")
        self._symlink(os.path.join(self.root, "A.cs"), "Sub/AliasOfA.cs")
        self.assertEqual(before, self.id())

    def test_broken_symlinked_cs_file_is_skipped(self):
        before = self.id()
        self._symlink(os.path.join(self.root, "does-not-exist.cs"), "Broken.cs")
        self.assertEqual(before, self.id())

    def test_symlinked_directory_is_not_followed(self):
        before = self.id()
        outside = tempfile.mkdtemp(prefix="sgl-identity-dir-")
        self.addCleanup(shutil.rmtree, outside, True)
        put(outside, "Inner.cs", "class Inner {}\n")
        self._symlink(outside, "LinkedDir", directory=True)
        self._symlink(os.path.join(self.root, "Sub"), "SubAlias", directory=True)
        self.assertEqual(before, self.id())

    def test_symlinks_leave_check_and_write_consistent(self):
        self._symlink(os.path.join(self.root, "A.cs"), "Link.cs")
        self.assertEqual(0, self.run_main("--write")[0])
        self.assertEqual(0, self.run_main("--check")[0])
        self.assertEqual(self.id(), sgl.compute_id(self.root))

    def test_print(self):
        code, out, _ = self.run_main("--print")
        self.assertEqual(0, code)
        self.assertEqual(self.id() + "\n", out)


if __name__ == "__main__":
    unittest.main()
