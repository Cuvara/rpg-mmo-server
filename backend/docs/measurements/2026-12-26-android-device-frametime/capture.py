"""Host-only Android sampler; no file is pushed to the device.

Commands require FRAMETIME_ADB_SERIAL in the caller environment.
The sample arm uses monotonic deadlines at 30, 60, ... seconds.
SurfaceFlinger retains at most a short ring of frames, not all 30 seconds.
"""
import argparse
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import time
import urllib.request

from preflight import OUT, ROOT, redact, utc

PKG = "com.cuvara.indierpgmmo"
ADB = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/platform-tools/adb.exe"


def adb(*args, binary=False):
    serial = os.environ["FRAMETIME_ADB_SERIAL"]
    p = subprocess.run([str(ADB), "-s", serial, *args], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=45)
    if p.returncode:
        raise RuntimeError(redact(p.stderr.decode("utf-8", "replace")))
    return p.stdout if binary else redact(p.stdout.decode("utf-8", "replace"))


def shell(*args):
    return adb("shell", shlex.join(args))


def save_json(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


def package_metadata(raw):
    """Keep only version/ABI/install/signature fields from this app's block.

    Even a package-scoped dumpsys response includes global package history.
    Never persist that response or any unrecognized section as a fallback.
    """
    packages = re.search(r"(?m)^Packages:\r?$", raw)
    if not packages:
        raise ValueError("App Packages section missing; package dump discarded")
    block = re.search(r"(?m)^  Package \[" + re.escape(PKG) + r"\][^\r\n]*\r?$", raw[packages.end():])
    if not block:
        raise ValueError("App package block missing; package dump discarded")
    lines = raw[packages.end():][block.end():].splitlines()
    fields = ("versionCode", "versionName", "primaryCpuAbi", "firstInstallTime", "lastUpdateTime")
    kept = {}
    for line in lines:
        if line.strip() and not line.startswith("    "):
            break
        match = re.fullmatch(r"    (" + "|".join(fields) + r")=([^\r\n]+)", line)
        if match:
            kept[match[1]] = match[0].strip()
        elif line.startswith("    signatures="):
            hashes = re.search(r"signatures:\[([0-9a-fA-F, ]+)\]", line)
            if hashes:
                kept["signatures"] = "signatures=[" + hashes[1] + "]"
    if not all(field in kept for field in fields):
        raise ValueError("App package metadata incomplete; package dump discarded")
    return "\n".join(kept.values()) + "\n"


def status(label):
    # Resolve the already documented public TLS endpoint without persisting it.
    runbook = (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8")
    host = re.search(r"host `([\w.-]+\.sslip\.io)`", runbook)[1]
    req = urllib.request.Request("https://" + host + "/status")
    with urllib.request.urlopen(req, timeout=30) as response:
        raw = response.read().decode("utf-8")
        result = dict(utc=utc(), http_status=response.status, endpoint="https://<content-host>/status", body=json.loads(redact(raw)))
    save_json("status-" + label + ".json", result)
    keys = ("tick_rate", "sim_critical_hz", "sim_world_hz", "sim_background_hz", "achieved_tick_hz", "players_online", "entities", "enemies_alive", "uptime_seconds")
    print(json.dumps(dict(utc=result["utc"], http_status=result["http_status"], **{k: result["body"].get(k) for k in keys}), indent=2))


def device(label):
    data = dict(utc=utc())
    commands = {
        "model": ("getprop", "ro.product.model"),
        "android_release": ("getprop", "ro.build.version.release"),
        "abis": ("getprop", "ro.product.cpu.abilist"),
        "device_time": ("date", "+%Y-%m-%dT%H:%M:%S%z"),
        "stay_awake": ("settings", "get", "global", "stay_on_while_plugged_in"),
        "thermalservice": ("dumpsys", "thermalservice"),
        "battery": ("dumpsys", "battery"),
        "display": ("dumpsys", "display"),
        "package": ("dumpsys", "package", PKG),
        "layers": ("dumpsys", "SurfaceFlinger", "--list"),
    }
    for key, cmd in commands.items():
        output = shell(*cmd)
        data[key] = package_metadata(output) if key == "package" else output
    save_json("device-" + label + ".json", data)
    print(json.dumps({k: data[k] for k in ("utc", "model", "android_release", "abis", "device_time", "stay_awake", "layers")}, indent=2))


def logcat(label):
    # Stream to RAM first. Persist only Unity diagnostic lines after redaction.
    raw = adb("logcat", "-d", "-v", "threadtime", "Unity:I", "*:S")
    selected = [line for line in raw.splitlines() if re.search(r"Unity\s*:\s*(?:\[|.*(?:FPS|fps|Exception|Built from|ApplicationInfo|Device Model|Product Name))", line)]
    (OUT / ("logcat-" + label + ".txt")).write_text("\n".join(selected) + "\n", encoding="utf-8")
    important = [x for x in selected if any(t in x for t in ("[DOTSNet]", "[FrameRateCap]", "[Backend]", "[Net]", "FPS", "fps"))]
    print("\n".join(important[-25:]))


def sample(arm, count):
    layers = shell("dumpsys", "SurfaceFlinger", "--list")
    candidates = [x.strip() for x in layers.splitlines() if x.strip().startswith("SurfaceView") and PKG in x]
    if not candidates:
        raise RuntimeError("Unity SurfaceView layer was not found")
    probes = {layer: shell("dumpsys", "SurfaceFlinger", "--latency", layer) for layer in candidates}
    def present_count(raw):
        return sum(1 for line in raw.splitlines() if len(line.split()) == 3 and line.split()[1].isdigit() and 0 < int(line.split()[1]) < 2**63 - 1)
    layer = max(probes, key=lambda name: present_count(probes[name]))
    save_json(arm + "-layer-probe.json", dict(utc=utc(), layers=layers, probes=probes, selected_layer=layer))
    if present_count(probes[layer]) < 2:
        raise RuntimeError("No candidate Unity SurfaceView exposes positive present timestamps")
    meta = dict(arm=arm, start_utc=utc(), cadence_seconds=30, samples_requested=count, layer=layer, frames_source="SurfaceFlinger actual-present timestamps (second column)", note="Ring-buffer point samples; no cross-sample interval is calculated.")
    shell("dumpsys", "gfxinfo", PKG, "reset")
    shell("dumpsys", "SurfaceFlinger", "--latency-clear", layer)
    start = time.monotonic()
    save_json(arm + "-meta.json", meta)
    with (OUT / (arm + "-samples.jsonl")).open("w", encoding="utf-8", buffering=1) as stream:
        for index in range(1, count + 1):
            deadline = start + index * 30
            time.sleep(max(0, deadline - time.monotonic()))
            row = dict(arm=arm, index=index, utc=utc(), monotonic_elapsed_seconds=time.monotonic() - start)
            row["gfxinfo"] = shell("dumpsys", "gfxinfo", PKG, "framestats")
            row["gfxinfo_reset"] = shell("dumpsys", "gfxinfo", PKG, "reset")
            row["meminfo_utc"] = utc()
            row["meminfo"] = shell("dumpsys", "meminfo", PKG)
            row["surface_utc"] = utc()
            row["surface_latency"] = shell("dumpsys", "SurfaceFlinger", "--latency", layer)
            row["surface_clear"] = shell("dumpsys", "SurfaceFlinger", "--latency-clear", layer)
            row["pid"] = shell("pidof", PKG).strip()
            row["finished_utc"] = utc()
            stream.write(json.dumps(row) + "\n")
            print(json.dumps({k: row[k] for k in ("arm", "index", "utc", "monotonic_elapsed_seconds", "pid")}), flush=True)
    meta.update(end_utc=utc(), elapsed_seconds=time.monotonic() - start, samples_completed=count)
    save_json(arm + "-meta.json", meta)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("status", "device", "logcat", "screenshot", "sample"))
    p.add_argument("label")
    p.add_argument("--count", type=int)
    args = p.parse_args()
    if args.action == "status":
        status(args.label)
    elif args.action == "device":
        device(args.label)
    elif args.action == "logcat":
        logcat(args.label)
    elif args.action == "screenshot":
        (OUT / ("screen-" + args.label + ".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))
        print("Screenshot saved: screen-" + args.label + ".png")
    else:
        if not args.count or args.count < 1:
            p.error("sample requires positive --count")
        sample(args.label, args.count)


if __name__ == "__main__":
    main()
