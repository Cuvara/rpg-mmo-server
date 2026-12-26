"""Audited adb operations confined to the app under test and awake setting."""
import argparse
import json
from pathlib import Path

from capture import PKG, adb, shell, save_json
from preflight import OUT, redact, utc


def record(command, result):
    line = {"utc": utc(), "command": command, "result": redact(result)}
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as f:
        f.write(json.dumps(line) + "\n")
    print(json.dumps(line), flush=True)


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("launch", "login", "play", "tap", "stop"))
    p.add_argument("values", nargs="*")
    args = p.parse_args()
    if args.action == "launch":
        apk = next(Path(args.values[0]).rglob("*.apk"))
        try:
            record("adb install -r <verified APK outside repository>", adb("install", "-r", str(apk)))
        except RuntimeError as e:
            record("adb install -r <verified APK outside repository>", str(e))
            if "INSTALL_FAILED_UPDATE_INCOMPATIBLE" not in str(e):
                raise
            record("adb uninstall " + PKG, adb("uninstall", PKG))
            record("adb install -r <verified APK outside repository>", adb("install", "-r", str(apk)))
        record("svc power stayon usb", shell("svc", "power", "stayon", "usb"))
        record("input keyevent KEYCODE_WAKEUP", shell("input", "keyevent", "KEYCODE_WAKEUP"))
        record("logcat -c", adb("logcat", "-c"))
        record("monkey -p " + PKG + " -c android.intent.category.LAUNCHER 1", shell("monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1"))
    elif args.action in ("login", "play", "tap"):
        coords = ("360", "760") if args.action == "login" else ("360", "844") if args.action == "play" else tuple(args.values)
        assert len(coords) == 2 and all(x.isdigit() for x in coords)
        record("input tap " + " ".join(coords), shell("input", "tap", *coords))
    else:
        record("am force-stop " + PKG, shell("am", "force-stop", PKG))
        start = json.loads((OUT / "device-start.json").read_text(encoding="utf-8"))
        original = start["stay_awake"].strip()
        assert original.isdigit()
        record("settings put global stay_on_while_plugged_in " + original, shell("settings", "put", "global", "stay_on_while_plugged_in", original))
        pid = adb("shell", "pidof " + PKG + " || true").strip()
        record("pidof " + PKG, pid)
        save_json("end.json", dict(utc=utc(), app_stopped=not pid, restored_stay_awake=shell("settings", "get", "global", "stay_on_while_plugged_in").strip()))


if __name__ == "__main__":
    main()
