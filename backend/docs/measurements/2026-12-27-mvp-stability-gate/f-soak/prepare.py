"""Offline build provenance and artifact checks; no phone or cloud-stack access."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from datetime import datetime, timezone
import zipfile

OUT = Path(__file__).resolve().parent
ROOT = OUT.parents[4]
CLIENT = "17be89d9bfec4520188d168662e7832398ce69b9"
RUNS = {"android": 52119321551, "windows": 52128208767}


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def run(args, timeout=300):
    p = subprocess.run(args, capture_output=True, timeout=timeout)
    if p.returncode:
        raise RuntimeError("offline command failed: " + Path(args[0]).name)
    return p.stdout.decode("utf-8", "replace")


def save(name, value):
    (OUT / name).write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def main():
    raw = Path(os.environ["SOAK_RAW"])
    assert raw.is_dir()
    prior = OUT / "build-provenance.json"
    builds = json.loads(prior.read_text())["builds"] if prior.exists() else {}
    wanted = sys.argv[1:] or list(RUNS)
    for platform, ident in RUNS.items():
        if platform not in wanted:
            continue
        meta = json.loads(run(["gh", "run", "view", str(ident), "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "databaseId,status,conclusion,headSha,attempt,updatedAt"]))
        assert meta["status"] == "completed" and meta["conclusion"] == "success", platform + " build not successful yet"
        assert meta["headSha"] == CLIENT
        folder = raw / platform
        assert not folder.exists() or not any(folder.iterdir()), "download into an empty directory only"
        folder.mkdir(exist_ok=True)
        artifacts = json.loads(run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/runs/{ident}/artifacts"]))
        suffix = "_development_android_apk" if platform == "android" else "_development_windows"
        candidates = [a for a in artifacts["artifacts"] if a["name"].endswith(suffix) and not a["expired"]]
        assert len(candidates) == 1
        artifact = candidates[0]
        archive = raw / (platform + ".zip")
        with archive.open("wb") as stream:
            p = subprocess.run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/artifacts/{artifact['id']}/zip"], stdout=stream, stderr=subprocess.PIPE, timeout=600)
        assert p.returncode == 0
        sha = digest(archive)
        advertised = artifact.get("digest")
        assert advertised and advertised == "sha256:" + sha
        with zipfile.ZipFile(archive) as z:
            assert all(not Path(n).is_absolute() and ".." not in Path(n).parts for n in z.namelist())
            z.extractall(folder)
        log = run(["gh", "run", "view", str(ident), "--repo", "Cuvara/IndieRPGMMOAdventure", "--log"])
        baker = [line for line in log.splitlines() if "[BackendProfileBaker]" in line or "[BackendProfileBuildHook] Baked" in line]
        assert any("server key supplied: True" in line and "TLS pin supplied: True" in line for line in baker)
        assert any("Baked backend profile cloud-test" in line for line in baker)
        supplied = re.findall(r"server key supplied: (?:True|False); transport key supplied: (?:True|False); TLS pin supplied: (?:True|False)", "\n".join(baker))
        assert supplied
        builds[platform] = dict(run=meta, artifact_id=artifact["id"], artifact_name=artifact["name"], artifact_zip_sha256=sha, advertised_digest_matches=True,
                                server_key_supplied=True, tls_pin_supplied=True, profile="cloud-test", baker_field_excerpts=supplied)
        if platform == "android":
            apk, = folder.rglob("*.apk")
            sdk = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK"
            badging = run([str(sdk / "build-tools/36.0.0/aapt.exe"), "dump", "badging", str(apk)])
            selected = [line for line in badging.splitlines() if line.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:"))]
            assert any("com.cuvara.indierpgmmo" in line for line in selected)
            with zipfile.ZipFile(apk) as z:
                libraries = {abi: len([n for n in z.namelist() if n.startswith("lib/" + abi + "/") and n.endswith(".so")]) for abi in ("armeabi-v7a", "arm64-v8a")}
            assert libraries["armeabi-v7a"] > 0
            builds[platform].update(apk_sha256=digest(apk), badging=selected, native_libraries=libraries)
        else:
            exe, = folder.rglob("StandaloneWindows64.exe")
            builds[platform]["executable_sha256"] = digest(exe)
    save("build-provenance.json", dict(utc=utc(), client_sha=CLIENT, builds=builds, phone_commands=0, cloud_stack_requests=0))
    print(str(len(builds)) + "/2 successful exact-SHA builds verified; artifact ZIP digests match")


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(type(exc).__name__ + ": " + str(exc) if isinstance(exc, AssertionError) else type(exc).__name__)
        sys.exit(1)
