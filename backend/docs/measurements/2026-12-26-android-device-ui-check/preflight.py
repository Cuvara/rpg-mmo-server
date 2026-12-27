"""Offline artifact/contract checks. Never writes the complete build log or APK."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
from datetime import datetime, timezone
import zipfile

OUT = Path(__file__).parent
ROOT = OUT.parents[3]
CLIENT = "2a7932826b103febab3d854a16f32552dd806316"
SERVER = "f5b05e609e0db3f84978e1eaee01bcc908e58f99"


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def redact(text):
    text = text.replace("Màn hình tích hợp", "<built-in display>")
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", text)
    text = re.sub(r"\b[\w.-]+\.sslip\.io\b", "<content-host>", text)
    text = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<user-or-character-id>", text)
    text = re.sub(r"(?i)(username=|user_id=|device=|as |id=)([^\s,)]+)", r"\1<identity>", text)
    text = re.sub(r"(\[DOTSNet\] character: )[^\r\n]+", r"\1<character identity>", text)
    text = re.sub(r"(\[DOTSNet\] character picker: (?:created|picked|selected) )[^\r\n]+", r"\1<character identity>", text)
    for value in (os.environ.get("FRAMETIME_ADB_SERIAL"), os.environ.get("USERNAME")):
        if value:
            text = text.replace(value, "<redacted>")
    text = re.sub(r"(?i)(?:[A-Z]:[/\\])[^\r\n]*?[/\\]Users[/\\][^/\\\s]+", "<local-user-path>", text)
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
    assert hashlib.file_digest(apk.open("rb"), "sha256").hexdigest() == "2018e4759643e495b210a21e999952fd0fb10afcce25b761e0a8adb8a1958a70"
    build = json.loads(run(["gh", "run", "view", "51968822133", "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "conclusion,status,headSha,headBranch,createdAt,updatedAt,attempt,url"]))
    assert build["conclusion"] == "success" and build["headSha"] == CLIENT and build["attempt"] == 2
    aapt = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/build-tools/36.0.0/aapt.exe"
    badging = run([str(aapt), "dump", "badging", str(apk)])
    selected = [x for x in badging.splitlines() if x.startswith(("package:", "native-code:", "sdkVersion:", "targetSdkVersion:", "application-label:"))]
    native = next(x for x in selected if x.startswith("native-code:"))
    assert "armeabi-v7a" in native and "arm64-v8a" in native
    with zipfile.ZipFile(apk) as z:
        libs = {abi: [n for n in z.namelist() if n.startswith(f"lib/{abi}/") and n.endswith(".so")] for abi in ("armeabi-v7a", "arm64-v8a")}
    assert all(libs.values())
    log = run(["gh", "run", "view", "51968822133", "--repo", "Cuvara/IndieRPGMMOAdventure", "--attempt", "2", "--log"], timeout=240)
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
    cd = json.loads(run(["gh", "run", "view", "51964962519", "--repo", "Cuvara/rpg-mmo-server", "--json", "conclusion,headSha,status,updatedAt"]))
    assert cd["conclusion"] == "success" and cd["headSha"] == SERVER
    active = json.loads(run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--branch", "develop", "--limit", "8", "--json", "databaseId,status,conclusion,headSha,createdAt"]))
    ram = json.loads(run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory,TotalVisibleMemorySize | ConvertTo-Json -Compress"]))
    assert ram["FreePhysicalMemory"] >= 4 * 1024 * 1024
    data = dict(utc=utc(), build=build, apk_sha256=hashlib.file_digest(apk.open("rb"), "sha256").hexdigest(), badging=selected, libraries=libs, client_sha=CLIENT, netcode_pin=pin, netcode_lock=resolved, protocol_path=protocol_path, client_protocol=current, server_sha=SERVER, server_min_protocol=minimum, server_max_protocol=maximum, deployed_cd=cd, recent_cd=active, host_ram_kib=ram, device_touched=False, local_unity_player_started=False)
    (OUT / "preflight.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(data, indent=2))


if __name__ == "__main__":
    main()
