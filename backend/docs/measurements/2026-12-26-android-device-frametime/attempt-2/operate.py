"""Audited phone operations; use only after GO and never during sample quiet gaps."""
import argparse
import hashlib
import json
from pathlib import Path

from capture import PKG, OUT, adb, shell, save_json, rotation, status, device
from preflight import utc


def start():
    original = {key: shell("settings", "get", namespace, key).strip() for namespace, key in
                (("global", "stay_on_while_plugged_in"), ("system", "accelerometer_rotation"), ("system", "user_rotation"))}
    save_json("original-settings.json", dict(utc=utc(), values=original))
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    shell("svc", "power", "stayon", "usb")
    shell("settings", "put", "system", "accelerometer_rotation", "0")
    shell("settings", "put", "system", "user_rotation", "0")
    rotation("locked")
    status("start")
    device("start")


def launch(folder):
    apk = next(Path(folder).rglob("*.apk"))
    expected = json.loads((OUT / "preflight.json").read_text())["apk_sha256"]
    assert hashlib.file_digest(apk.open("rb"), "sha256").hexdigest() == expected
    try:
        print(adb("install", "-r", str(apk), label="adb install -r <verified APK outside repository>"))
    except RuntimeError as e:
        if "INSTALL_FAILED_UPDATE_INCOMPATIBLE" not in str(e):
            raise
        print(adb("uninstall", PKG))
        print(adb("install", "-r", str(apk), label="adb install -r <verified APK outside repository>"))
    adb("logcat", "-c")
    print(shell("monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1"))


def stop():
    shell("am", "force-stop", PKG, cleanup=True)
    original = json.loads((OUT / "original-settings.json").read_text())["values"]
    restored = {}
    for namespace, key in (("global", "stay_on_while_plugged_in"), ("system", "accelerometer_rotation"), ("system", "user_rotation")):
        value = original[key]
        if value == "null":
            shell("settings", "delete", namespace, key, cleanup=True)
        else:
            assert value.isdigit()
            shell("settings", "put", namespace, key, value, cleanup=True)
        restored[key] = shell("settings", "get", namespace, key, cleanup=True).strip()
    pid = shell("pidof", PKG, allow_empty=True, cleanup=True).strip()
    result = dict(utc=utc(), app_stopped=not pid, restored=restored, originals=original, exact_restoration=restored == original)
    save_json("end.json", result)
    print(json.dumps(result), flush=True)


def lock(label="relocked"):
    # Unity startup may reset OS autorotation; verify again after launch/join.
    shell("settings", "put", "system", "accelerometer_rotation", "0")
    shell("settings", "put", "system", "user_rotation", "0")
    data = rotation(label)
    assert data["accelerometer_rotation"] == data["user_rotation"] == "0"


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("start", "launch", "lock", "tap", "key", "stop"))
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    if a.action == "start":
        start()
    elif a.action == "launch":
        launch(a.values[0])
    elif a.action == "stop":
        stop()
    elif a.action == "lock":
        lock(a.values[0] if a.values else "relocked")
    else:
        assert a.values and all(x.isdigit() or x.startswith("KEYCODE_") for x in a.values)
        label = "input keyevent <character-entry keys>" if a.action == "key" and len(a.values) > 1 else None
        print(shell("input", "tap" if a.action == "tap" else "keyevent", *a.values, label=label))


if __name__ == "__main__":
    main()
