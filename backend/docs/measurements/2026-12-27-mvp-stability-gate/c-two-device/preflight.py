"""Offline build verification; no phone, player or cloud-stack access."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import zipfile

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate

SHA = "17be89d9bfec4520188d168662e7832398ce69b9"
# Windows: cloud run 52128208767 (attempts on 52119327529 failed with a stale
# Library cache, recorded by the task lead).
RUNS = dict(android=52119321551, windows=52128208767)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("private", type=Path)
    p.add_argument("--platform", choices=("android", "windows", "both"), default="both")
    a = p.parse_args()
    private = a.private.resolve()
    assert private.is_dir() and not private.is_relative_to(gate.ROOT)
    gate.PRIVATE = private
    previous = gate.BASE / "preflight.json"
    summary = json.loads(previous.read_text()) if previous.exists() else dict(client_sha=SHA, phone_commands=0, cloud_stack_requests=0, players_launched=0)
    summary["utc"] = gate.utc()
    for platform, run_id in RUNS.items():
        if a.platform != "both" and platform != a.platform:
            continue
        build = json.loads(gate.run(["gh", "run", "view", str(run_id), "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "conclusion,status,headSha,headBranch,attempt,createdAt,updatedAt"]))
        assert build["status"] == "completed" and build["conclusion"] == "success", platform+" build not successful"
        assert build["headSha"] == SHA and build["headBranch"] == "develop"
        artifacts = json.loads(gate.run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/runs/{run_id}/artifacts"]))["artifacts"]
        selected = [x for x in artifacts if x["name"].endswith("_development_android_apk" if platform == "android" else "_development_windows")]
        assert len(selected) == 1
        artifact = selected[0]
        archive = private / (platform+"-artifact.zip")
        if not archive.exists():
            with archive.open("wb") as stream:
                proc = subprocess.run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/artifacts/{artifact['id']}/zip"], stdout=stream, stderr=subprocess.PIPE, timeout=600)
            assert proc.returncode == 0, gate.redact(proc.stderr.decode("utf-8", "replace"))
        digest = hashlib.file_digest(archive.open("rb"), "sha256").hexdigest()
        assert artifact.get("digest") == "sha256:"+digest, "Artifact transport digest mismatch"
        folder = private / platform
        folder.mkdir(exist_ok=True)
        with zipfile.ZipFile(archive) as z:
            assert all(not Path(item).is_absolute() and ".." not in Path(item).parts for item in z.namelist())
            z.extractall(folder)
        log = gate.run(["gh", "run", "view", str(run_id), "--repo", "Cuvara/IndieRPGMMOAdventure", "--log"], timeout=300)
        excerpts = [gate.redact(x) for x in log.splitlines() if any(k in x for k in ("[BuildEnv]", "[BackendProfileBaker]", "[BackendProfileBuildHook]", "[SglIdentityBuildCheck]"))]
        assert any("server key supplied: True" in x and "TLS pin supplied: True" in x for x in excerpts)
        assert any("Baked backend profile cloud-test" in x for x in excerpts)
        (gate.BASE / (platform+"-build-excerpts.txt")).write_text("\n".join(excerpts)+"\n", encoding="utf-8")
        data = dict(run_id=run_id, build=build, artifact_id=artifact["id"], artifact_name=artifact["name"], artifact_sha256=digest,
                    artifact_api_digest=artifact["digest"], artifact_digest_matches=True, size_bytes=archive.stat().st_size,
                    server_key_supplied=True, tls_pin_supplied=True, profile="cloud-test")
        if platform == "android":
            apks = list(folder.rglob("*.apk"))
            assert len(apks) == 1
            apk = apks[0]
            data["apk_sha256"] = hashlib.file_digest(apk.open("rb"), "sha256").hexdigest()
            aapt = gate.SDK / "build-tools/36.0.0/aapt.exe"
            badging = gate.run([str(aapt), "dump", "badging", str(apk)])
            data["badging"] = [x for x in badging.splitlines() if x.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:", "application-label:"))]
            assert "name='"+gate.PKG+"'" in data["badging"][0]
            with zipfile.ZipFile(apk) as z:
                data["native_library_counts"] = {abi: sum(x.startswith("lib/"+abi+"/") and x.endswith(".so") for x in z.namelist()) for abi in ("armeabi-v7a", "arm64-v8a")}
            assert all(data["native_library_counts"].values())
        else:
            files = [x for x in folder.rglob("*") if x.is_file() and (x.suffix in (".exe", ".dll") or x.name == "resources.assets")]
            data["selected_file_sha256"] = {str(x.relative_to(folder)).replace("\\", "/"): hashlib.file_digest(x.open("rb"), "sha256").hexdigest() for x in files if x.suffix == ".exe" or x.name in ("UnityPlayer.dll", "Assembly-CSharp.dll", "resources.assets")}
        summary[platform] = data
        gate.save("preflight.json", summary)
        print(json.dumps(dict(platform=platform, conclusion=build["conclusion"], sha=build["headSha"], artifact_sha256=digest)))
    memory = json.loads(gate.run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory | ConvertTo-Json -Compress"]))
    summary["free_ram_kib"] = memory["FreePhysicalMemory"]
    assert summary["free_ram_kib"] >= 4*1024*1024
    gate.save("preflight.json", summary)
    print(json.dumps(dict(preflight="PASS", free_ram_gib=summary["free_ram_kib"]/1024/1024,
                         builds_verified=sum(key in summary for key in RUNS))))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps(dict(error=type(exc).__name__, message=gate.redact(str(exc)))))
        sys.exit(1)
