"""Copied from s36 attempt 2: SurfaceFlinger first; phone work after clear.

Requires a coordinated window.json and FRAMETIME_GO=1. No device file is pushed.
Every adb command has host monotonic start/end timestamps. Run no other phone
client during sampling; screenshots, rotation checks and logs are integrated.
"""
import argparse
from datetime import datetime, timezone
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
COMMANDS = None
LAST_NON_SURFACE_END = None


def save_json(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")


def gate(cleanup=False):
    assert os.environ.get("FRAMETIME_GO") == "1", "Explicit GO required"
    window = json.loads((OUT / "window.json").read_text())
    now = datetime.now(timezone.utc)
    assert now >= datetime.fromisoformat(window["start_utc"]), "Before START"
    if not cleanup:
        assert now < datetime.fromisoformat(window["hard_stop_utc"]), "Hard stop reached; cleanup only"


def adb(*args, binary=False, label=None, surface=False, cleanup=False, allow_empty=False, stdin=None, timeout=120, private_text=False):
    global LAST_NON_SURFACE_END
    gate(cleanup=cleanup)
    begin, started = time.monotonic(), utc()
    p = subprocess.run([str(ADB), "-s", os.environ["FRAMETIME_ADB_SERIAL"], *args], input=stdin, capture_output=True, timeout=timeout)
    end = time.monotonic()
    result = redact(p.stdout.decode("utf-8", "replace")) if not binary else "<binary evidence outside repository>"
    error = redact(p.stderr.decode("utf-8", "replace"))
    row = dict(command=label or " ".join(args), start_utc=started, end_utc=utc(), start_monotonic=begin,
               end_monotonic=end, duration_seconds=end-begin, surfaceflinger=surface, returncode=p.returncode,
               result="<diagnostic headlines retained separately>" if args and args[0] == "logcat" and "-d" in args else result, error=error)
    if not surface:
        LAST_NON_SURFACE_END = end
    if COMMANDS is not None:
        COMMANDS.append({k: v for k, v in row.items() if k not in ("result", "error")})
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as f:
        f.write(json.dumps(row) + "\n")
    if p.returncode and not (allow_empty and p.returncode == 1 and not p.stdout.strip()):
        raise RuntimeError(error or result)
    return p.stdout if binary else p.stdout.decode("utf-8", "replace") if private_text else result


def shell(*args, **kwargs):
    return adb("shell", shlex.join(args), **kwargs)


def rotation(label):
    # Device-side filter: never transfer unrelated windows or application data.
    command = "dumpsys window displays | grep -E 'mRotation=|mCurrentRotation=|mLastOrientation=|mStableDisplaySize='"
    data = dict(utc=utc(), accelerometer_rotation=shell("settings", "get", "system", "accelerometer_rotation").strip(),
                user_rotation=shell("settings", "get", "system", "user_rotation").strip(),
                window=adb("shell", command, label="filtered dumpsys window rotation/geometry"))
    save_json("rotation-" + label + ".json", data)
    return data


def screenshot(label):
    raw = Path(os.environ["FRAMETIME_RAW"])
    raw.mkdir(parents=True, exist_ok=True)
    (raw / ("screen-" + label + ".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))


def logcat(label):
    pid = shell("pidof", PKG).strip()
    assert pid.isdigit(), "Measured process is absent"
    raw = adb("logcat", "--pid=" + pid, "-d", "-v", "threadtime", "Unity:V", "*:S")
    # Diagnostic headlines only; identities/endpoints are redacted before saving.
    lines = [line for line in raw.splitlines() if re.search(r"Unity\s*:\s*(?:\[|.*(?:Exception|Built from|Device Model|FPS|fps))", line)]
    (OUT / ("logcat-" + label + ".txt")).write_text("\n".join(lines) + "\n", encoding="utf-8")
    return lines


def status(label):
    global LAST_NON_SURFACE_END
    gate()
    book = (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8")
    host = re.search(r"host `([\w.-]+\.sslip\.io)`", book)[1]
    started, begin = utc(), time.monotonic()
    with urllib.request.urlopen("https://" + host + "/status", timeout=30) as response:
        body = json.loads(response.read())
        keys = ("ok", "tick_rate", "sim_critical_hz", "sim_world_hz", "sim_background_hz", "achieved_tick_hz",
                "players_online", "entities", "enemies_alive", "player_respawns", "uptime_seconds")
        data = dict(utc=utc(), start_utc=started, start_monotonic=begin, end_monotonic=time.monotonic(), http_status=response.status,
                    body={key: body[key] for key in keys if key in body})
    LAST_NON_SURFACE_END = data["end_monotonic"]
    operation = dict(command="HTTPS public status (allowlisted numeric fields only)",
        start_utc=started, end_utc=data["utc"], start_monotonic=begin,
        end_monotonic=data["end_monotonic"], surfaceflinger=False, returncode=0)
    if COMMANDS is not None:
        COMMANDS.append(operation)
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as stream:
        stream.write(json.dumps(operation) + "\n")
    save_json("status-" + label + ".json", data)
    print(json.dumps(dict(status=label, **data)), flush=True)
    return data


def device(label):
    commands = dict(model=("getprop", "ro.product.model"), android_release=("getprop", "ro.build.version.release"),
                    abis=("getprop", "ro.product.cpu.abilist"), device_time=("date", "+%Y-%m-%dT%H:%M:%S%z"),
                    size=("wm", "size"), density=("wm", "density"), thermalservice=("dumpsys", "thermalservice"), battery=("dumpsys", "battery"))
    data = dict(utc=utc(), **{key: shell(*cmd) for key, cmd in commands.items()})
    data["display_refresh"] = adb("shell", "dumpsys display | grep -oE 'fps=[0-9.]+|refreshRate=[0-9.]+' | sort -u", label="filtered display refresh values")
    if label == "end":
        cmd = "dumpsys package " + PKG + " | sed -n '/^Packages:/,/^Queries:/p' | grep -E '^    (versionCode|versionName|primaryCpuAbi|firstInstallTime|lastUpdateTime)='"
        data["package"] = adb("shell", cmd, label="tested-app version/ABI/install metadata (device-side filter)")
    save_json("device-" + label + ".json", data)
    print(json.dumps(data), flush=True)


def presentation(raw):
    values = []
    for line in raw.splitlines():
        parts = line.split()
        if len(parts) == 3 and all(x.isdigit() for x in parts) and 0 < int(parts[1]) < 2**63 - 1:
            values.append(int(parts[1]))
    return sorted(set(values))


def sample(arm, count):
    global COMMANDS
    assert (arm, count) in (("control", 6), ("world", 20))
    assert not (OUT / (arm + "-samples.jsonl")).exists(), "Never overwrite a collected arm"
    COMMANDS = []
    layers = adb("shell", "dumpsys SurfaceFlinger --list | grep -F " + PKG,
                 label="SurfaceFlinger layers filtered to tested app on device", surface=True)
    candidates = [x.strip() for x in layers.splitlines() if x.strip().startswith("SurfaceView") and PKG in x]
    probes = {layer: shell("dumpsys", "SurfaceFlinger", "--latency", layer, surface=True) for layer in candidates}
    assert probes, "No Unity SurfaceView layer"
    layer = max(probes, key=lambda x: len(presentation(probes[x])))
    assert len(presentation(probes[layer])) > 1, "Frame source empty"
    save_json(arm + "-layer-probe.json", dict(utc=utc(), layers=layers, probes=probes, selected_layer=layer, commands=COMMANDS))
    COMMANDS = []
    shell("dumpsys", "SurfaceFlinger", "--latency-clear", layer, surface=True)
    initial_clear_end = COMMANDS[-1]["end_monotonic"]
    start, started = time.monotonic(), utc()
    shell("dumpsys", "gfxinfo", PKG, "reset")
    rotation(arm + "-start")
    screenshot("picker-start" if arm == "control" else "world-start")
    logcat(arm + "-start")
    if arm == "world":
        status("world-start")
    meta = dict(arm=arm, start_utc=started, start_monotonic=start, cadence_seconds=30, samples_requested=count,
                initial_clear_end_monotonic=initial_clear_end, initial_commands=COMMANDS,
                frames_source="SurfaceFlinger actual-present timestamps, second column; retained ring point samples")
    save_json(arm + "-meta.json", meta)
    previous_clear_end = initial_clear_end
    with (OUT / (arm + "-samples.jsonl")).open("w", encoding="utf-8", buffering=1) as stream:
        for index in range(1, count + 1):
            deadline = start + 30 * index
            while time.monotonic() < deadline:
                time.sleep(min(1, max(0, deadline - time.monotonic())))
            prior_non_surface_end = LAST_NON_SURFACE_END
            COMMANDS = []
            row = dict(arm=arm, index=index, utc=utc(), deadline_monotonic=deadline,
                       monotonic_elapsed_seconds=time.monotonic()-start, previous_clear_end_monotonic=previous_clear_end,
                       previous_last_non_surface_end_monotonic=prior_non_surface_end)
            row["surface_latency"] = shell("dumpsys", "SurfaceFlinger", "--latency", layer, surface=True)
            read_start = COMMANDS[0]["start_monotonic"]
            row["surface_clear"] = shell("dumpsys", "SurfaceFlinger", "--latency-clear", layer, surface=True)
            previous_clear_end = COMMANDS[-1]["end_monotonic"]
            # All sampler interference follows the latency read and ring clear.
            row["gfxinfo"] = shell("dumpsys", "gfxinfo", PKG, "framestats")
            row["gfxinfo_reset"] = shell("dumpsys", "gfxinfo", PKG, "reset")
            row["meminfo_utc"] = utc()
            row["meminfo"] = shell("dumpsys", "meminfo", PKG)
            row["pid"] = shell("pidof", PKG).strip()
            if index in (count // 2, count):
                label = arm + ("-mid" if index == count // 2 else "-end")
                row["rotation"] = rotation(label)
                if arm == "world" or index == count:
                    screenshot(("picker-end" if arm == "control" else "world-mid" if index == count // 2 else "world-end"))
                row["log_headlines"] = len(logcat(label))
                if arm == "world":
                    row["status"] = status("world-mid" if index == count // 2 else "world-end")
            frames = presentation(row["surface_latency"])
            span = (frames[-1] - frames[0]) / 1e9 if len(frames) > 1 else None
            quiet = read_start - prior_non_surface_end if prior_non_surface_end is not None else None
            row["non_overlap"] = dict(quiet_gap_seconds=quiet, retained_span_seconds=span, margin_seconds=1,
                                      passes=bool(span is not None and quiet is not None and quiet > span + 1))
            row["commands"] = COMMANDS
            row["finished_utc"] = utc()
            stream.write(json.dumps(row) + "\n")
            print(json.dumps({k: row[k] for k in ("arm", "index", "utc", "monotonic_elapsed_seconds", "pid", "non_overlap")}), flush=True)
    COMMANDS = None
    meta.update(end_utc=utc(), elapsed_seconds=time.monotonic()-start, samples_completed=count)
    save_json(arm + "-meta.json", meta)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("device", "status", "rotation", "screenshot", "logcat", "sample"))
    p.add_argument("label")
    p.add_argument("--count", type=int)
    a = p.parse_args()
    if a.action == "sample":
        sample(a.label, a.count)
    else:
        globals()[a.action](a.label)


if __name__ == "__main__":
    main()
