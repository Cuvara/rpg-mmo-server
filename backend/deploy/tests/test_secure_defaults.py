"""Run the offline Bash secure-defaults regressions against temporary stack copies."""

import os
import pathlib
import re
import shutil
import subprocess
import unittest


def find_bash():
    if os.name == "nt":
        for candidate in (
            r"C:\Program Files\Git\bin\bash.exe",
            r"C:\Program Files\Git\usr\bin\bash.exe",
        ):
            if os.path.exists(candidate):
                return candidate
        return None  # Avoid the WSL launcher: it cannot use Windows fixture paths.
    return shutil.which("bash")


BASH = find_bash()
HERE = pathlib.Path(__file__).resolve().parent


@unittest.skipUnless(BASH, "bash is required for offline stack regressions")
class SecureDefaultsTests(unittest.TestCase):
    def test_offline_secure_defaults(self):
        result = subprocess.run(
            [BASH, (HERE / "secure_defaults_test.sh").as_posix()],
            cwd=HERE,
            capture_output=True,
            text=True,
            encoding="utf-8",
            timeout=120,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        counts = re.search(r"passed: (\d+)/(\d+) failed: (\d+)", result.stdout)
        self.assertIsNotNone(counts, result.stdout)
        passed, total, failed = map(int, counts.groups())
        self.assertGreater(total, 0, "zero executed regressions cannot pass")
        self.assertEqual(passed, total, result.stdout)
        self.assertEqual(failed, 0, result.stdout)


if __name__ == "__main__":
    unittest.main()
