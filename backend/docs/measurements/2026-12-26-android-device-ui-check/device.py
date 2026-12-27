"""Audited UI-check operations. Invoke only inside the coordinated device window."""
import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import urllib.request
import re
from preflight import OUT, ROOT, redact, utc

PKG = "com.cuvara.indierpgmmo"
ADB = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/platform-tools/adb.exe"
RAW = Path(os.environ["UI_CHECK_RAW"])

def adb(*args, binary=False):
    p = subprocess.run([str(ADB), "-s", os.environ["FRAMETIME_ADB_SERIAL"], *args], capture_output=True, timeout=120)
    if p.returncode:
        raise RuntimeError(redact(p.stderr.decode("utf-8", "replace")))
    return p.stdout if binary else redact(p.stdout.decode("utf-8", "replace"))

def shell(*args):
    return adb("shell", shlex.join(args))

def save(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")

def record(command, result):
    row = dict(utc=utc(), command=command, result=redact(result))
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as f:
        f.write(json.dumps(row) + "\n")
    print(json.dumps(row))

def snap(label):
    RAW.mkdir(exist_ok=True)
    (RAW / (label + ".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))
    pid = shell("pidof", PKG).strip()
    lines = adb("logcat", "--pid=" + pid, "-d", "-v", "threadtime", "Unity:V", "*:S")
    (OUT / ("logcat-" + label + ".txt")).write_text(lines, encoding="utf-8")
    print("Captured " + label)

def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=["start", "launch", "tap", "key", "swipe", "snap", "inspect", "stop"])
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    if a.action == "start":
        host = re.search(r"host `([\w.-]+\.sslip\.io)`", (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8"))[1]
        with urllib.request.urlopen("https://" + host + "/status", timeout=30) as response:
            save("status-start.json", dict(utc=utc(), http_status=response.status, body=json.loads(redact(response.read().decode()))))
        commands = {"model": ("getprop", "ro.product.model"), "android": ("getprop", "ro.build.version.release"), "abis": ("getprop", "ro.product.cpu.abilist"), "size": ("wm", "size"), "density": ("wm", "density"), "clock": ("date", "+%Y-%m-%dT%H:%M:%S%z"), "stay_awake": ("settings", "get", "global", "stay_on_while_plugged_in"), "display": ("dumpsys", "display"), "window": ("dumpsys", "window")}
        data = {k: shell(*v) for k, v in commands.items()}
        data["utc"] = utc()
        save("device-start.json", data)
        record("input keyevent KEYCODE_WAKEUP", shell("input", "keyevent", "KEYCODE_WAKEUP"))
        record("svc power stayon usb", shell("svc", "power", "stayon", "usb"))
        print(json.dumps({k: data[k] for k in ("size", "density", "clock", "stay_awake")}))
    elif a.action == "launch":
        apk = next(Path(a.values[0]).rglob("*.apk"))
        record("adb install -r <verified APK>", adb("install", "-r", str(apk)))
        record("monkey launch", shell("monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1"))
    elif a.action in ("tap", "key", "swipe"):
        op = "keyevent" if a.action == "key" else a.action
        record("input " + op + " " + " ".join(a.values), shell("input", op, *a.values))
    elif a.action == "snap":
        snap(a.values[0])
    elif a.action == "inspect":
        save("device-in-world.json", dict(utc=utc(), window=shell("dumpsys", "window"), display=shell("dumpsys", "display")))
    else:
        record("am force-stop " + PKG, shell("am", "force-stop", PKG))
        original = json.loads((OUT / "device-start.json").read_text())["stay_awake"].strip()
        assert original.isdigit()
        record("restore stay awake " + original, shell("settings", "put", "global", "stay_on_while_plugged_in", original))
        save("end.json", dict(utc=utc(), restored=shell("settings", "get", "global", "stay_on_while_plugged_in").strip(), app_pid=adb("shell", "pidof " + PKG + " || true").strip()))

if __name__ == "__main__":
    main()
