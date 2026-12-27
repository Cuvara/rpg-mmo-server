"""Audited phone operations; use only after GO and never during sample quiet gaps."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets

from capture import PKG, OUT, adb, shell, save_json, rotation, status, device
from preflight import utc, BASE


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
    expected = json.loads((BASE / "preflight.json").read_text())["apk_sha256"]
    assert hashlib.file_digest(apk.open("rb"), "sha256").hexdigest() == expected
    installed = shell("pm", "path", PKG, allow_empty=True).strip()
    # The rerun session note requires uninstall first and a fresh install,
    # so saved preferences cannot mask the default quality.
    if installed:
        print(adb("uninstall", PKG))
    print(adb("install", str(apk), label="adb install <verified APK outside repository>"))
    paths = [line.removeprefix("package:").strip() for line in shell("pm", "path", PKG, private_text=True).splitlines() if line.startswith("package:")]
    assert len(paths) == 1, "Unexpected split APK installation"
    installed_hash = shell("sha256sum", paths[0], label="sha256sum <tested installed APK path>").split()[0]
    assert installed_hash == expected, "Installed APK differs from approved build"
    save_json("installation.json", dict(utc=utc(), already_installed=bool(installed),
        apk_sha256=expected, installed_apk_sha256=installed_hash,
        installed_by_this_leg=True, prior_package_uninstalled=bool(installed),
        fresh_install_no_saved_quality=True, authorization="Rerun gate-e-20261227-r2 session note: fresh install (uninstall first), quality left at default Low untouched"))
    resume()


def resume():
    # Reuse the gate APK and preferences from prior device legs.
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    shell("am", "force-stop", PKG)
    adb("logcat", "-c")
    print(shell("am", "start", "-n", PKG + "/com.unity3d.player.UnityPlayerGameActivity",
                "--es", "unity", "-cuvara-auto-login 0"))
    lock("after-launch")


def character():
    # Reinstall can reset the guest. Keep its fresh character name private.
    private = Path(os.environ["FRAMETIME_RAW"])/"private.json"
    identity = json.loads(private.read_text())
    name = "perf"+secrets.token_hex(3)
    identity["character"] = name
    private.write_text(json.dumps(identity))
    os.environ["FRAMETIME_CHARACTER"] = name
    codes = [str(ord(c)-ord("a")+29) if c.isalpha() else str(int(c)+7) for c in name]
    print(shell("input","keyevent",*codes,label="input keyevent <new measurement character name>"))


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
    p.add_argument("action", choices=("start", "launch", "resume", "character", "lock", "tap", "key", "stop"))
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    if a.action == "start":
        start()
    elif a.action == "launch":
        launch(a.values[0])
    elif a.action == "resume":
        resume()
    elif a.action == "character":
        character()
    elif a.action == "stop":
        stop()
    elif a.action == "lock":
        lock(a.values[0] if a.values else "relocked")
    else:
        assert a.values and all(x.isdigit() or x.startswith("KEYCODE_") for x in a.values)
        label = "input keyevent <character-entry keys>" if a.action == "key" and len(a.values) > 1 else None
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        print(shell("input", "tap" if a.action == "tap" else "keyevent", *a.values, label=label))


if __name__ == "__main__":
    main()
