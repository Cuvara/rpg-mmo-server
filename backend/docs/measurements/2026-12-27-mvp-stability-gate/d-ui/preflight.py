"""Offline checks of approved builds; never contacts the cloud-test stack."""
import hashlib
import json
import os
from pathlib import Path
import zipfile
from common import CLIENT, OUT, RAW, RUN_ID, redact, run, save, utc


def main():
    if RAW.exists():
        assert not any(RAW.iterdir()), "Artifact directory must be empty before download"
    else:
        RAW.mkdir()
    result = dict(utc=utc(), run_id=RUN_ID, client_sha=CLIENT, builds={}, cloud_requests=0,
                  phone_access="none", windows_player_started=False)
    for platform, build_id in (("android", 52119321551),):
        build = json.loads(run(["gh", "run", "view", str(build_id), "-R", "Cuvara/IndieRPGMMOAdventure", "--json", "status,conclusion,headSha,headBranch,attempt,name,createdAt,updatedAt"]))
        assert build["status"] == "completed" and build["conclusion"] == "success", platform + " build not successful"
        assert build["headSha"] == CLIENT and build["headBranch"] == "develop"
        metadata = json.loads(run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/runs/{build_id}/artifacts"]))
        artifacts = [a for a in metadata["artifacts"] if a["name"].endswith("_android_apk")]
        assert len(artifacts) == 1, "Expected one platform artifact"
        artifact = artifacts[0]
        archive = RAW / (platform + ".zip")
        archive.write_bytes(run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/artifacts/{artifact['id']}/zip"], timeout=900, binary=True))
        digest = hashlib.file_digest(archive.open("rb"), "sha256").hexdigest()
        expected = artifact.get("digest")
        assert expected and expected == "sha256:" + digest, "Artifact digest mismatch or unavailable"
        destination = RAW / platform
        destination.mkdir()
        with zipfile.ZipFile(archive) as zipped:
            zipped.extractall(destination)
        log = run(["gh", "run", "view", str(build_id), "-R", "Cuvara/IndieRPGMMOAdventure", "--log"], timeout=300)
        lines = [redact(line) for line in log.splitlines() if any(marker in line for marker in ("[BuildEnv]", "[BackendProfileBaker]", "[BackendProfileBuildHook]", "[SglIdentityBuildCheck]"))]
        assert any("server key supplied: True" in line and "TLS pin supplied: True" in line for line in lines)
        assert any("Baked backend profile cloud-test" in line for line in lines)
        (OUT / (platform + "-build-excerpts.txt")).write_text("\n".join(lines) + "\n", encoding="utf-8")
        result["builds"][platform] = dict(run_id=build_id, run=build, artifact_name=artifact["name"], artifact_sha256=digest, github_digest_verified=True, size_bytes=archive.stat().st_size, server_key_supplied=True, tls_pin_supplied=True, profile="cloud-test")
        save("preflight-progress.json", result)
    apks = list((RAW / "android").rglob("*.apk"))
    assert len(apks) == 1
    apk = apks[0]
    sdk = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK"
    aapt = sdk / "build-tools/36.0.0/aapt.exe"
    badging = run([str(aapt), "dump", "badging", str(apk)])
    selected = [line for line in badging.splitlines() if line.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:"))]
    assert any("name='com.cuvara.indierpgmmo'" in line for line in selected)
    with zipfile.ZipFile(apk) as zipped:
        libraries = {abi: sum(n.startswith("lib/" + abi + "/") and n.endswith(".so") for n in zipped.namelist()) for abi in ("armeabi-v7a", "arm64-v8a")}
    assert libraries["armeabi-v7a"] > 0
    result["android"] = dict(apk_sha256=hashlib.file_digest(apk.open("rb"), "sha256").hexdigest(), badging=selected, native_library_counts=libraries, package_id="com.cuvara.indierpgmmo")
    ram = json.loads(run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory,TotalVisibleMemorySize | ConvertTo-Json -Compress"]))
    assert ram["FreePhysicalMemory"] >= 4 * 1024 * 1024
    result["host_ram_kib"] = ram
    result["peer_secret_files_present"] = {name: (Path.home() / ".cuvara-s38-peer" / name).is_file() for name in ("nakama_server_key", "nakama_url", "tls.crt")}
    assert all(result["peer_secret_files_present"].values())
    result["windows_runtime_profile"] = "PENDING parent leg-c build and Player.log; attempt 1 failed exit 137, parent retries once after Android completion; phone-only leg-d needs Android only"
    save("preflight.json", result)
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
