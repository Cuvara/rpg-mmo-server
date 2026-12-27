"""Authorized local Windows build in an exact-commit scratch copy.

No phone or cloud-stack access. Parent credential files are read into the Unity
child environment only. Raw logs and players remain outside repositories.
"""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate

SHA = "17be89d9bfec4520188d168662e7832398ce69b9"
VERSION = "6000.6.7f1"
SOURCE = gate.ROOT.parent / "IndieRPGMMOAdventure"
UNITY = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor" / VERSION / "Editor/Unity.exe"


def hash_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def prepare(private):
    scratch = private / "local-windows-source"
    assert not scratch.exists(), "Never overwrite a scratch attempt"
    archive = private / "client-source.tar"
    with archive.open("wb") as stream:
        p = subprocess.run(["git", "-C", str(SOURCE), "archive", "--format=tar", SHA], stdout=stream, stderr=subprocess.PIPE, timeout=180)
    assert p.returncode == 0, gate.redact(p.stderr.decode("utf-8", "replace"))
    scratch.mkdir()
    with tarfile.open(archive) as tar:
        entries = tar.getmembers()
        assert all(Path(x.name).name != ".env" for x in entries), "Do not access an env file"
        assert not any(re.search(r"^Packages/com[.]gdk[.]", x.name) for x in entries)
        tar.extractall(scratch, filter="data")
    assert not (scratch / ".git").exists(), "Scratch is a copy outside all repositories"
    version = (scratch / "ProjectSettings/ProjectVersion.txt").read_text()
    assert "m_EditorVersion: "+VERSION in version and UNITY.exists()
    state = gate.run(["git", "-C", str(SOURCE), "status", "--porcelain"])
    (private / "client-main-status-before.txt").write_text(state)
    gate.save("local-build-preparation.json", dict(utc=gate.utc(), label="local build, cloud Windows build failing",
        source_sha=SHA, unity_version=VERSION, source_copy="git archive of exact commit; no main-checkout files copied",
        source_archive_sha256=hash_file(archive), archive_entries=len(entries),
        scratch_is_git_repository=False, env_files_accessed=0, gdk_package_paths_accessed=0,
        build_log_relative_to_scratch="Logs/windows-build.log", player_output_relative_to_scratch="Builds/CloudTest/StandaloneWindows64",
        cloud_windows_run=52119327529, cloud_failed_attempts=[1, 2],
        backend_profile="BuildConfig/cloud-test.json", scenes=["Assets/Scenes/MainScene.unity"],
        method="PlayerBuilder.Build", options="BuildOptions.None, as the existing default GameCI builder; no extra defines or testlab mode",
        backend_profile_scope="The existing project builder bakes backend metadata from base + cloud-test; project player settings are retained, as on the GameCI lane",
        main_checkout_status_before_sha256=hashlib.sha256(state.encode()).hexdigest()))
    print(json.dumps(dict(prepared=True, source_sha=SHA, unity_version=VERSION, archive_entries=len(entries))))


def build(private):
    scratch = private / "local-windows-source"
    assert scratch.is_dir() and scratch.is_relative_to(private)
    assert not (scratch / "Logs/windows-build.log").exists(), "One local build attempt only"
    assert UNITY.exists()
    ram = json.loads(gate.run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory | ConvertTo-Json -Compress"]))
    assert ram["FreePhysicalMemory"] >= 4*1024*1024, "At least 4 GiB free RAM required"
    check_process = "@(Get-Process -Name Unity -ErrorAction SilentlyContinue).Count"
    assert gate.run(["powershell", "-NoProfile", "-Command", check_process]).strip() == "0", "Another Unity editor is active"
    lock_path = gate.ROOT.parent / "unity-test.lock"
    assert not (SOURCE / "unity-test.lock").exists() and not (gate.ROOT / "unity-test.lock").exists()
    lock_data = dict(owner="gate-c-local-windows", pid=os.getpid(), start_utc=gate.utc(), source_sha=SHA)
    descriptor = os.open(lock_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(descriptor, "w") as stream:
            json.dump(lock_data, stream)
        assert gate.run(["powershell", "-NoProfile", "-Command", check_process]).strip() == "0"
        peer = Path(os.environ["USERPROFILE"]) / ".cuvara-s38-peer"
        env = os.environ.copy()
        assert not any(x.startswith("CUVARA_") for x in env), "Unexpected inherited backend override"
        key = (peer / "nakama_server_key").read_text().strip()
        pem = (peer / "tls.crt").read_bytes()
        assert key and b"BEGIN CERTIFICATE" in pem and b"PRIVATE KEY" not in pem
        variables = {}
        for name in ("CLOUD_TEST_GATEWAY_HOST", "CLOUD_TEST_NAKAMA_HOST", "CLOUD_TEST_CONTENT_HOST"):
            variables[name] = json.loads(gate.run(["gh", "api", "repos/Cuvara/IndieRPGMMOAdventure/actions/variables/"+name]))["value"].strip()
            assert variables[name] and "_" not in variables[name]
        env.update(RPG_FACTORY_WORKSPACE=str(gate.ROOT.parent), BUILD_BACKEND_PROFILE="cloud-test",
            CUVARA_GATEWAY_HOST=variables["CLOUD_TEST_GATEWAY_HOST"],
            CUVARA_NAKAMA_HOST=variables["CLOUD_TEST_NAKAMA_HOST"],
            CUVARA_STATUS_URL="https://"+variables["CLOUD_TEST_CONTENT_HOST"]+"/status",
            CUVARA_BUILD_NAKAMA_KEY=key, CUVARA_BUILD_TLS_PIN_PEM_B64=base64.b64encode(pem).decode("ascii"))
        logs = scratch / "Logs"
        logs.mkdir()
        args = [str(UNITY), "-batchmode", "-nographics", "-quit", "-projectPath", str(scratch),
                "-buildTarget", "Win64", "-executeMethod", "PlayerBuilder.Build", "-backendProfile", "cloud-test",
                "-buildOutput", str(scratch / "Builds/CloudTest"), "-job-worker-count", "4",
                "-logFile", str(logs / "windows-build.log")]
        startup = subprocess.STARTUPINFO()
        startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
        startup.wShowWindow = 0
        with (logs / "launcher-output.log").open("wb") as output:
            child = subprocess.Popen(args, cwd=scratch, env=env, startupinfo=startup,
                creationflags=subprocess.CREATE_NO_WINDOW, stdout=output, stderr=subprocess.STDOUT)
            (private / "local-build-process.json").write_text(json.dumps(dict(pid=child.pid, executable=str(UNITY), scratch=str(scratch))))
            data = dict(start_utc=gate.utc(), source_sha=SHA, unity_version=VERSION, pid=child.pid,
                free_ram_kib_before=ram["FreePhysicalMemory"], unity_lock_acquired=True,
                build_log_relative_to_scratch="Logs/windows-build.log", options="batchmode nographics Win64; job-worker-count 4",
                server_key_supplied=True, tls_pin_supplied=True, backend_hosts_supplied=3,
                credentials_printed=False, local_build=True, cloud_windows_build_failing=True)
            gate.save("local-build.json", data)
            print(json.dumps(dict(started=True, pid=child.pid, free_ram_gib=ram["FreePhysicalMemory"]/1024/1024)), flush=True)
            code = child.wait()
        data.update(end_utc=gate.utc(), returncode=code)
        gate.save("local-build.json", data)
        inspect(private)
    finally:
        if lock_path.exists() and json.loads(lock_path.read_text()) == lock_data:
            lock_path.unlink()
        path = gate.BASE / "local-build.json"
        if path.exists():
            data = json.loads(path.read_text())
            data.update(lock_released_utc=gate.utc(), unity_lock_exists_after=lock_path.exists())
            gate.save(path.name, data)


def inspect(private):
    scratch = private / "local-windows-source"
    logfile = scratch / "Logs/windows-build.log"
    raw = logfile.read_text(encoding="utf-8", errors="replace") if logfile.exists() else ""
    excerpts = [gate.redact(line) for line in raw.splitlines() if re.search(r"\[BackendProfile|\[PlayerBuilder\]|\[SglIdentityBuildCheck\]|error CS\d+|Build completed with a result|Aborting batchmode|Crash!!!|Fatal error|Out of memory|OutOfMemory|Exiting batchmode|License.*[Ee]rror", line)]
    (gate.BASE / "local-build-excerpts.txt").write_text("\n".join(excerpts)+"\n", encoding="utf-8")
    state = json.loads((gate.BASE / "local-build.json").read_text())
    artifacts = scratch / "Builds/CloudTest/StandaloneWindows64"
    files = [p for p in artifacts.rglob("*") if p.is_file()] if artifacts.exists() else []
    executables = [p for p in files if p.suffix.lower() == ".exe" and "crash" not in p.name.lower()]
    success = state.get("returncode") == 0 and len(executables) == 1 and any("[PlayerBuilder] Build succeeded:" in line for line in excerpts)
    baked = any("server key supplied: True" in line and "TLS pin supplied: True" in line for line in excerpts)
    selected = {str(p.relative_to(artifacts)).replace("\\", "/"): hash_file(p) for p in files
                if p in executables or p.name in ("UnityPlayer.dll", "Assembly-CSharp.dll", "resources.assets")}
    before = (private / "client-main-status-before.txt").read_text()
    after = gate.run(["git", "-C", str(SOURCE), "status", "--porcelain"])
    result = dict(utc=gate.utc(), source_sha=SHA, unity_version=VERSION,
        label="local build, cloud Windows build failing", local_build_succeeded=success,
        baked_profile_verified=baked, build_returncode=state.get("returncode"),
        build_log_relative_to_scratch="Logs/windows-build.log", output_relative_to_scratch="Builds/CloudTest/StandaloneWindows64",
        player_count=len(executables), output_file_count=len(files), output_bytes=sum(p.stat().st_size for p in files),
        selected_file_sha256=selected, main_checkout_status_unchanged=before == after,
        generated_baked_profile_absent=not (scratch / "Assets/BuildScripts/BakedProfile").exists(),
        decisive_lines=excerpts[-12:])
    gate.save("local-build-verification.json", result)
    print(json.dumps(result, indent=2), flush=True)
    assert success and baked, "Local build failed or required baked-profile evidence missing; stop and report"


def main():
    p = argparse.ArgumentParser()
    p.add_argument("private", type=Path)
    p.add_argument("action", choices=("prepare", "build", "inspect"))
    a = p.parse_args()
    private = a.private.resolve()
    assert private.is_dir() and not private.is_relative_to(gate.ROOT)
    gate.PRIVATE = private
    {"prepare": prepare, "build": build, "inspect": inspect}[a.action](private)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps(dict(error=type(exc).__name__, message=gate.redact(str(exc)))))
        sys.exit(1)
