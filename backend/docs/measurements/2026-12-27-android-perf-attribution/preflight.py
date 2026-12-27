"""Offline artifact/contract checks. Never writes the complete build log or APK."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from datetime import datetime, timezone
import zipfile

BASE = Path(__file__).parent
OUT = Path(os.environ.get("FRAMETIME_OUT", str(BASE)))
ROOT = BASE.parents[3]
CLIENT = "e5bbe442d69eeeea3a185e27eee16ab8ac9960ad"
SERVER = "5ee299be4c2496bc8257703fd06ccfe737394555"
BUILD = "52094320270"
CD = "52065007091"


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def redact(text):
    text = re.sub(r"https?://[^\s\"'<>]+", "<endpoint>", text)
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", text)
    text = re.sub(r"\b[\w.-]+\.sslip\.io\b", "<content-host>", text)
    text = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<user-or-character-id>", text)
    text = re.sub(r"(?i)\b(username=|user_id=|device=|as\s+|id=)([^\s,)]+)", r"\1<identity>", text)
    text = re.sub(r"/data/app/[^\s\]]+", "<app-install-path>", text)
    text = text.replace("com." + "google.android.play.core.assetpacks.AssetPackManager", "<optional AssetPackManager class>")
    text = re.sub(r"(\[DOTSNet\] character: )[^\r\n]+", r"\1<character identity>", text)
    text = re.sub(r"(\[DOTSNet\] character picker: (?:created|picked|selected) )[^\r\n]+", r"\1<character identity>", text)
    for value in (os.environ.get("FRAMETIME_ADB_SERIAL"), os.environ.get("USERNAME"), os.environ.get("FRAMETIME_CHARACTER")):
        if value:
            text = text.replace(value, "<redacted>")
    text = re.sub(r"(?i)[A-Z]:[/\\]Users[/\\][^/\\\s]+", "<local-user-path>", text)
    text = re.sub(r"(?i)[A-Z]:[/\\][^\s\"'<>]+", "<local-path>", text)
    return text


def run(args, timeout=120):
    p = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
    if p.returncode:
        raise RuntimeError(redact(p.stderr.decode("utf-8", "replace")))
    return p.stdout.decode("utf-8", "replace")


def content(repo, path, ref):
    obj = json.loads(run(["gh", "api", f"repos/Cuvara/{repo}/contents/{path}?ref={ref}"]))
    return base64.b64decode(obj["content"]).decode("utf-8-sig")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("artifact_dir", type=Path)
    args = parser.parse_args()
    apks = list(args.artifact_dir.rglob("*.apk"))
    assert len(apks) == 1, f"Expected one APK, found {len(apks)}"
    apk = apks[0]
    build = json.loads(run(["gh", "run", "view", BUILD, "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "conclusion,status,headSha,headBranch,createdAt,updatedAt,attempt"]))
    assert build["conclusion"] == "success" and build["headSha"] == CLIENT and build["attempt"] == 1
    aapt = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/build-tools/36.0.0/aapt.exe"
    badging = run([str(aapt), "dump", "badging", str(apk)])
    selected = [x for x in badging.splitlines() if x.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:", "application-label:"))]
    native = next(x for x in selected if x.startswith("native-code:"))
    assert "armeabi-v7a" in native and "arm64-v8a" in native
    manifest_xml = run([str(aapt), "dump", "xmltree", str(apk), "AndroidManifest.xml"])
    manifest_flags = [x.strip() for x in manifest_xml.splitlines() if "android:debuggable" in x or "profileable" in x]
    with zipfile.ZipFile(apk) as z:
        libs = {abi: [n for n in z.namelist() if n.startswith(f"lib/{abi}/") and n.endswith(".so")] for abi in ("armeabi-v7a", "arm64-v8a")}
    assert all(libs.values())
    log = run(["gh", "run", "view", BUILD, "--repo", "Cuvara/IndieRPGMMOAdventure", "--log"], timeout=240)
    excerpts = [redact(x) for x in log.splitlines() if any(t in x for t in ("[BuildEnv]", "[SglIdentityBuildCheck]", "[BackendProfileBaker]", "[BackendProfileBuildHook]"))]
    assert any("server key supplied: True" in x and "transport key supplied: False" in x and "TLS pin supplied: True" in x for x in excerpts)
    assert any("[SglIdentityBuildCheck] match" in x for x in excerpts)
    assert any("Baked backend profile cloud-test" in x for x in excerpts)
    (OUT / "build-log-excerpts.txt").write_text("\n".join(excerpts) + "\n", encoding="utf-8")
    manifest = json.loads(content("IndieRPGMMOAdventure", "Packages/manifest.json", CLIENT))
    lock = json.loads(content("IndieRPGMMOAdventure", "Packages/packages-lock.json", CLIENT))
    pin = manifest["dependencies"]["com.cuvara.netcode"]
    resolved = lock["dependencies"]["com.cuvara.netcode"]
    tree = json.loads(run(["gh", "api", f"repos/Cuvara/Netcode/git/trees/{resolved['hash']}?recursive=1"]))
    protocol_path = next(x["path"] for x in tree["tree"] if x["path"].endswith("/WireProtocolVersion.cs"))
    protocol = content("Netcode", protocol_path, resolved["hash"])
    current = int(re.search(r"\bCurrent\s*=\s*(\d+)", protocol)[1])
    messages = content("rpg-mmo-server", "backend/shared/messages/messages.go", SERVER)
    version = content("rpg-mmo-server", "backend/shared/messages/version.go", SERVER)
    maximum = int(re.search(r"const WireProtocolVersion uint32 = (\d+)", messages)[1])
    minimum = int(re.search(r"const MinSupportedProtocolVersion uint32 = (\d+)", version)[1])
    assert minimum <= current <= maximum
    cd = json.loads(run(["gh", "run", "view", CD, "--repo", "Cuvara/rpg-mmo-server", "--json", "conclusion,headSha,status,updatedAt"]))
    assert cd["conclusion"] == "success" and cd["headSha"] == SERVER
    active = json.loads(run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--branch", "develop", "--limit", "8", "--json", "databaseId,status,conclusion,headSha,createdAt"]))
    assert active[0]["databaseId"] == int(CD) and all(x["status"] == "completed" for x in active), "CD changed or is active; refresh exact-SHA protocol evidence before GO"
    ram = json.loads(run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory,TotalVisibleMemorySize | ConvertTo-Json -Compress"]))
    assert ram["FreePhysicalMemory"] >= 4 * 1024 * 1024
    processes = json.loads(run(["powershell", "-NoProfile", "-Command", "@(Get-Process | Where-Object { $_.ProcessName -match '^(IndieRPGMMOAdventure|UnityPlayer|docker|com[.]docker.*|ssh)$' } | Select-Object ProcessName) | ConvertTo-Json -Compress"]) or "[]")
    assert not processes, "Local player, Docker or SSH process is active"
    locks = [p for p in (ROOT.parent / "IndieRPGMMOAdventure/unity-test.lock", ROOT / "unity-test.lock") if p.exists()]
    assert not locks, "unity-test.lock exists"
    resolved.pop("dependencies", None)
    pin = pin.replace("https://github.com/", "source:")
    resolved = {k: v.replace("https://github.com/", "source:") if isinstance(v, str) else v for k, v in resolved.items()}
    data = dict(utc=utc(), build=build, apk_sha256=hashlib.file_digest(apk.open("rb"), "sha256").hexdigest(), badging=selected, libraries=libs, client_sha=CLIENT, netcode_pin=pin, netcode_lock=resolved, protocol_path=protocol_path, client_protocol=current, server_sha=SERVER, server_min_protocol=minimum, server_max_protocol=maximum, deployed_cd=cd, recent_cd=active, host_ram_kib=ram, device_touched=False, local_unity_player_started=False)
    data.update(local_player_docker_ssh_count=len(processes), unity_test_lock_count=len(locks), cloud_status_reads_before_go=0)
    data.update(manifest_debug_profile_flags=manifest_flags,
                manifest_debuggable=any("0xffffffff" in x.lower() for x in manifest_flags if "android:debuggable" in x))
    project = content("IndieRPGMMOAdventure", "ProjectSettings/ProjectSettings.asset", CLIENT)
    data["orientation_source"] = [line.strip() for line in project.splitlines() if re.search(r"defaultScreenOrientation:|allowedAutorotateTo|useOSAutorotation:", line)]
    (OUT / "preflight.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(data, indent=2))


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        print(json.dumps(dict(error=type(e).__name__, message=redact(str(e)))))
        sys.exit(1)
