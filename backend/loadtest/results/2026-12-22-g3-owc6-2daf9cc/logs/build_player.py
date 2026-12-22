"""Run only the testlab build-client 'player' step (validate already PASSED in
build-client-20261222T032717Z-validate.log; that Unity process hung on exit in the MCP plugin
dispose and was killed), then write testlab-build.json exactly as cmd_build_client does."""
import subprocess, sys
from pathlib import Path
sys.path.insert(0, r"${RPG_FACTORY_WORKSPACE}/rpg-factory/testlab")
import testlab as T
from lab import util
unity = r"<unity editor>/Unity.exe"
project = Path(r"${RPG_FACTORY_WORKSPACE}/.wt-client-g3win")
out_root = Path(r"${RPG_FACTORY_WORKSPACE}/.testlab-runs/builds/g3win-client-4e5465c")
log = Path(r"${RPG_FACTORY_WORKSPACE}/.testlab-runs/logs") / f"build-client-{util.utc_stamp()}-player.log"
cmd = [unity, "-batchmode", "-nographics", "-projectPath", str(project), "-logFile", str(log),
       "-quit", "-buildTarget", "Win64", "-executeMethod", "PlayerBuilder.Build", "-buildOutput", str(out_root),
       "-bootScene", "Assets/Scenes/Tests/MultiplayerCombatTest.unity", "-extraDefines", "CUVARA_TESTLAB"]
print("player step log", log, flush=True)
code = subprocess.run(cmd, timeout=3600).returncode
print("player exit", code, flush=True)
if code != 0:
    sys.exit(3)
head = subprocess.run(["git", "-C", str(project), "rev-parse", "HEAD"], capture_output=True, text=True).stdout.strip()
dirty = bool(subprocess.run(["git", "-C", str(project), "status", "--porcelain"], capture_output=True, text=True).stdout.strip())
util.write_json(out_root / "testlab-build.json", {"client_head": head, "client_dirty": dirty, "project": str(project),
    "built_utc": util.utc_stamp(), "defines": ["CUVARA_TESTLAB"], "embedded_packages": T._embedded_packages(project),
    "netcode": T.netcode_provenance(project),
    "note": "validate step PASS in build-client-20261222T032717Z-validate.log (process hung on exit, killed); player step run by g3win/build_player.py"})
print("OK", out_root)
