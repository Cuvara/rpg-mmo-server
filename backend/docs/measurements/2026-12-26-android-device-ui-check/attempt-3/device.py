"""Audited UI-check operations. Invoke only inside the coordinated device window."""
import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import urllib.request
import re
from preflight import OUT, ROOT, redact, utc, status_summary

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


def geometry(command):
    # Do not retain focus, package lists or unrelated window/device information.
    return [redact(line.strip()) for line in shell("dumpsys", command).splitlines()
            if any(token in line for token in ("mStableDisplaySize=", "initCutout=", "baseCutout=", "mDisplayCutout=", "InsetsSource type=ITYPE_STATUS_BAR", "InsetsSource type=ITYPE_NAVIGATION_BAR"))]

def save(name, data):
    (OUT / name).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")

def record(command, result):
    row = dict(utc=utc(), command=command, result=redact(result))
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as f:
        f.write(json.dumps(row) + "\n")
    print(json.dumps(row))

def snap(label):
    lock_orientation()
    RAW.mkdir(exist_ok=True)
    (RAW / (label + ".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))
    pid = shell("pidof", PKG).strip()
    lines = adb("logcat", "--pid=" + pid, "-d", "-v", "threadtime", "Unity:V", "*:S")
    (RAW / ("logcat-" + label + ".txt")).write_text(lines, encoding="utf-8")
    record("snapshot " + label, shell("date", "+%m-%d %H:%M:%S"))
    print("Captured " + label)


def lock_orientation():
    shell("settings", "put", "system", "accelerometer_rotation", "0")
    shell("settings", "put", "system", "user_rotation", "0")
    values = {name: shell("settings", "get", "system", name).strip() for name in ("accelerometer_rotation", "user_rotation")}
    record("verify portrait orientation lock", json.dumps(values))
    assert all(value == "0" for value in values.values())

def main():
    assert os.environ.get("UI_CHECK_GO") == "1", "Phone access requires explicit GO"
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=["start", "launch", "open", "tap", "key", "swipe", "text", "snap", "inspect", "identity", "lock", "stop"])
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    if a.action == "start":
        host = re.search(r"host `([\w.-]+\.sslip\.io)`", (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8"))[1]
        with urllib.request.urlopen("https://" + host + "/status", timeout=30) as response:
            save("status-start.json", dict(utc=utc(), http_status=response.status, body=status_summary(json.loads(redact(response.read().decode())))))
        commands = {"model": ("getprop", "ro.product.model"), "android": ("getprop", "ro.build.version.release"), "abis": ("getprop", "ro.product.cpu.abilist"), "size": ("wm", "size"), "density": ("wm", "density"), "clock": ("date", "+%Y-%m-%dT%H:%M:%S%z"), "stay_awake": ("settings", "get", "global", "stay_on_while_plugged_in")}
        data = {k: shell(*v) for k, v in commands.items()}
        data["rotation"] = {name: shell("settings", "get", "system", name).strip() for name in ("accelerometer_rotation", "user_rotation")}
        data.update(display=geometry("display"), window=geometry("window"))
        data["utc"] = utc()
        save("device-start.json", data)
        record("input keyevent KEYCODE_WAKEUP", shell("input", "keyevent", "KEYCODE_WAKEUP"))
        record("svc power stayon usb", shell("svc", "power", "stayon", "usb"))
        lock_orientation()
        print(json.dumps({k: data[k] for k in ("size", "density", "clock", "stay_awake")}))
    elif a.action == "launch":
        apk = next(Path(a.values[0]).rglob("*.apk"))
        try:
            result = adb("install", "-r", str(apk))
        except RuntimeError as exc:
            if "INSTALL_FAILED_UPDATE_INCOMPATIBLE" not in str(exc):
                raise
            record("uninstall tested package after signature mismatch", adb("uninstall", PKG))
            result = adb("install", "-r", str(apk))
        record("adb install -r <verified APK>", result)
        record("launch with Unity auto-login override", shell("am", "start", "-n", PKG + "/com.unity3d.player.UnityPlayerGameActivity", "--es", "unity", "-cuvara-auto-login 0"))
        lock_orientation()
    elif a.action == "open":
        record("force-stop for catalog arm", shell("am", "force-stop", PKG))
        extra = "-cuvara-auto-login 0" + (" -cuvara-matchmaking-content dungeon_01" if a.values == ["content"] else "")
        record("launch catalog arm " + ("content" if a.values else "empty"), shell("am", "start", "-n", PKG + "/com.unity3d.player.UnityPlayerGameActivity", "--es", "unity", extra))
        lock_orientation()
    elif a.action == "lock":
        lock_orientation()
    elif a.action == "identity":
        # Parse in memory before redaction; full id is written only to the runtime bridge.
        pid = shell("pidof", PKG).strip()
        result = subprocess.run([str(ADB), "-s", os.environ["FRAMETIME_ADB_SERIAL"], "logcat", "--pid=" + pid, "-d", "Unity:V", "*:S"], capture_output=True, check=True)
        matches = re.findall(rb"\[Nakama\] Authenticated as ([0-9a-f-]{36})", result.stdout)
        assert matches, "No phone account identity in current process log"
        Path(os.environ["CUVARA_PHONE_ID_FILE"]).write_text(matches[-1].decode())
        record("read phone account reference from authentication log", "phone-1; full id outside repository only")
    elif a.action in ("tap", "key", "swipe", "text"):
        op = "keyevent" if a.action == "key" else a.action
        label = "<character-entry keys>" if a.action == "key" and len(a.values) > 1 else " ".join(a.values)
        if a.action == "text" and a.values == ["PHONE_TEST_NAME"]:
            a.values = [os.environ["UI_CHECK_CHARACTER"]]
            label = "<character-name>"
        record("input " + op + " " + label, shell("input", op, *a.values))
    elif a.action == "snap":
        snap(a.values[0])
    elif a.action == "inspect":
        save("device-in-world.json", dict(utc=utc(), window=geometry("window"), display=geometry("display")))
    else:
        record("am force-stop " + PKG, shell("am", "force-stop", PKG))
        original = json.loads((OUT / "device-start.json").read_text())["stay_awake"].strip()
        assert original.isdigit()
        record("restore stay awake " + original, shell("settings", "put", "global", "stay_on_while_plugged_in", original))
        rotation = json.loads((OUT / "device-start.json").read_text())["rotation"]
        for name, value in rotation.items():
            assert value.isdigit()
            record("restore rotation " + name + " " + value, shell("settings", "put", "system", name, value))
        save("end.json", dict(utc=utc(), restored=shell("settings", "get", "global", "stay_on_while_plugged_in").strip(), rotation={name: shell("settings", "get", "system", name).strip() for name in rotation}, app_pid=adb("shell", "pidof " + PKG + " || true").strip()))

if __name__ == "__main__":
    main()
