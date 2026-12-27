"""Offline build verification and shared redaction; never contacts the game stack."""
import argparse
import base64
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import zipfile

BASE = Path(__file__).resolve().parent
ROOT = BASE.parents[5]
OUT = BASE
CLIENT = "f06da41fc5bbc7f0219acb9f0ebd7debcccbfa93"
BUILDS = {"android": "52134758963"}


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def redact(text):
    text = re.sub(r"https?://[^\s\"'<>]+", "<endpoint>", text)
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", text)
    text = re.sub(r"\b[\w.-]+[.](?:sslip|nip)[.]io\b", "<deployment-host>", text)
    text = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<identity>", text)
    text = re.sub(r"(?i)\b(username=|user_id=|device=|as\s+|id=)([^\s,)]+)", r"\1<identity>", text)
    text = re.sub(r"/data/app/[^\s\]]+", "<app-install-path>", text)
    text = re.sub(r"(\[DOTSNet\] character(?: picker)?: )[^\r\n]+", r"\1<character identity>", text)
    text = text.replace("com." + "google.android.play.core.assetpacks.AssetPackManager", "<optional AssetPackManager class>")
    for value in (os.environ.get("FRAMETIME_ADB_SERIAL"), os.environ.get("USERNAME"), os.environ.get("FRAMETIME_CHARACTER")):
        if value:
            text = text.replace(value, "<redacted>")
    text = re.sub(r"(?i)[A-Z]:[/\\]Users[/\\][^/\\\s]+", "<local-user-path>", text)
    return re.sub(r"(?i)[A-Z]:[/\\][^\s\"'<>]+", "<local-path>", text)


def run(args, timeout=120):
    p = subprocess.run(args, capture_output=True, timeout=timeout)
    if p.returncode:
        raise RuntimeError(redact(p.stderr.decode("utf-8", "replace")))
    return p.stdout.decode("utf-8", "replace")


def content(path):
    obj = json.loads(run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/contents/{path}?ref={CLIENT}"]))
    return base64.b64decode(obj["content"]).decode("utf-8-sig")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("private", type=Path)
    a = p.parse_args()
    data = {"utc": utc(), "client_sha": CLIENT, "phone_commands": 0, "cloud_stack_requests": 0, "builds": {}}
    # The task lead confirmed on this dispatch that leg e needs only Android;
    # the failed Windows job is rerun and verified by the two-device leg.
    for platform, build_id in [("android", BUILDS["android"])]:
        build = json.loads(run(["gh", "run", "view", build_id, "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "conclusion,status,headSha,headBranch,attempt,createdAt,updatedAt"]))
        assert build["status"] == "completed" and build["conclusion"] == "success" and build["headSha"] == CLIENT
        artifacts = json.loads(run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/runs/{build_id}/artifacts"]))["artifacts"]
        folder = a.private / platform
        folder.mkdir(exist_ok=True)
        # A resume uses an already downloaded artifact; never mixes runs.
        verified_archives = []
        for artifact in artifacts:
            if not artifact["name"].endswith("_android_apk"):
                continue
            archive_path = a.private / (str(artifact["id"]) + ".zip")
            if not archive_path.exists():
                with archive_path.open("wb") as stream:
                    result = subprocess.run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/artifacts/{artifact['id']}/zip"], stdout=stream, stderr=subprocess.PIPE, timeout=600)
                assert result.returncode == 0, "Artifact download failed; raw error withheld"
            digest = hashlib.file_digest(archive_path.open("rb"), "sha256").hexdigest()
            assert artifact["digest"] == "sha256:" + digest and not artifact["expired"]
            verified_archives.append(dict(id=artifact["id"], sha256=digest, github_digest_matches=True))
            target = folder / artifact["name"]
            if not target.exists():
                with zipfile.ZipFile(archive_path) as archive:
                    archive.extractall(target)
        assert verified_archives, "No build artifact found"
        files = sorted(x for x in folder.rglob("*") if x.is_file())
        manifest = [{"file": x.relative_to(folder).as_posix(), "bytes": x.stat().st_size,
                     "sha256": hashlib.file_digest(x.open("rb"), "sha256").hexdigest()} for x in files]
        log = run(["gh", "run", "view", build_id, "--repo", "Cuvara/IndieRPGMMOAdventure", "--log"], timeout=240)
        excerpts = [redact(x) for x in log.splitlines() if any(t in x for t in ("[BuildEnv]", "[SglIdentityBuildCheck]", "[BackendProfileBaker]", "[BackendProfileBuildHook]"))]
        assert any("server key supplied: True" in x and "TLS pin supplied: True" in x for x in excerpts)
        assert any("Baked backend profile cloud-test" in x for x in excerpts)
        (BASE / (platform + "-build-excerpts.txt")).write_text("\n".join(excerpts) + "\n", encoding="utf-8")
        data["builds"][platform] = dict(run_id=build_id, run=build, verified_archives=verified_archives,
            artifacts=[{k: x.get(k) for k in ("id", "name", "size_in_bytes", "digest", "expired")} for x in artifacts], files=manifest)
    apks = list((a.private / "android").rglob("*.apk"))
    assert len(apks) == 1
    apk = apks[0]
    aapt = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/build-tools/36.0.0/aapt.exe"
    badging = run([str(aapt), "dump", "badging", str(apk)])
    selected = [x for x in badging.splitlines() if x.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:"))]
    assert "name='com.cuvara.indierpgmmo'" in next(x for x in selected if x.startswith("package:"))
    with zipfile.ZipFile(apk) as archive:
        libs = {abi: [x for x in archive.namelist() if x.startswith(f"lib/{abi}/") and x.endswith(".so")] for abi in ("armeabi-v7a", "arm64-v8a")}
    assert all(libs.values())
    data.update(apk_sha256=hashlib.file_digest(apk.open("rb"), "sha256").hexdigest(), badging=selected, libraries=libs)
    manifest = run([str(aapt), "dump", "xmltree", str(apk), "AndroidManifest.xml"])
    data["manifest_profile_flags"] = [x.strip() for x in manifest.splitlines() if "android:debuggable" in x or "profileable" in x]
    source = {path: content(path) for path in ("Assets/Scripts/FrameRateCap.cs", "Assets/Scripts/UI/Settings/SettingsRuntime.cs", "ProjectSettings/QualitySettings.asset", "ProjectSettings/ProjectSettings.asset")}
    frame_source = source["Assets/Scripts/FrameRateCap.cs"]
    quality_source = source["ProjectSettings/QualitySettings.asset"]
    player_source = source["ProjectSettings/ProjectSettings.asset"]
    quality_names = re.findall(r"(?m)^\s+name:\s*(\w+)\s*$", quality_source)
    android_index = int(re.search(r"(?m)^\s+Android:\s*(\d+)\s*$", quality_source)[1])
    data["source_configuration"] = dict(android_target_fps_const=(m[1] if (m := re.search(r"AndroidTargetFps\s*=\s*(-?\d+)", frame_source)) else None), default_target_fps_const=(m[1] if (m := re.search(r"DefaultTargetFps\s*=\s*(-?\d+)", frame_source)) else None),
        swappy=int(re.search(r"androidUseSwappy:\s*(\d+)", player_source)[1]),
        quality_names=quality_names, android_default_index=android_index,
        android_default_name=quality_names[android_index],
        settings_runtime_contains_log_call=bool(re.search(r"Debug[.]Log|logger[.]", source["Assets/Scripts/UI/Settings/SettingsRuntime.cs"])))
    # PR #211: Swappy off and no Android-specific frame cap; recorded, not asserted.
    assert data["source_configuration"]["android_default_name"] == "Low"
    needles = r"Android|DefaultTargetFps|targetFrameRate|vSyncCount|androidUseSwappy|m_PerPlatformDefaultQuality|quality.*(?:Debug|Log)|Debug.*quality|ApplyQuality|QualitySettings.GetQualityLevel|name:\s"
    lines = []
    for path, text in source.items():
        lines.append(path)
        lines += [f"{i}: {line.strip()}" for i, line in enumerate(text.splitlines(), 1) if re.search(needles, line, re.I)]
    (BASE / "source-review.txt").write_text("\n".join(lines) + "\n", encoding="utf-8")
    (BASE / "preflight.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(data, indent=2))


if __name__ == "__main__":
    main()
