"""Leg C controls. Device, player and cloud operations require a bounded GO file.

Raw artifacts, identities and screenshots stay in the supplied private directory.
No backend override or peer credential is supplied to either rendered client.
"""
import argparse
import ctypes
from ctypes import wintypes
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess
import sys
import time
import urllib.request

BASE = Path(__file__).resolve().parent
ROOT = BASE.parents[4]
SDK = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK"
ADB = SDK / "platform-tools/adb.exe"
PKG = "com.cuvara.indierpgmmo"
PRIVATE = None

# Per-monitor DPI awareness v2: window sizes and the capture are physical
# pixels, the same space as the player's client coordinates.
try:
    ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4))
except (AttributeError, OSError):
    pass


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def identity():
    path = PRIVATE / "identity.json"
    return json.loads(path.read_text()) if path.exists() else {}


def redact(value):
    value = str(value)
    for item in identity().values() if PRIVATE else []:
        if isinstance(item, str) and len(item) > 3:
            value = value.replace(item, "<identity>")
    value = re.sub(r"https?://[^\s\"'<>]+", "<endpoint>", value)
    value = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", value)
    value = re.sub(r"\b[\w.-]+\.sslip\.io\b", "<content-host>", value)
    value = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<user-or-character-id>", value)
    value = re.sub(r"(?i)\b(username=|user_id=|device=|authenticated as\s+|id=)([^\s,)]+)", r"\1<identity>", value)
    value = re.sub(r"(\[DOTSNet\] character(?: picker)?: )[^\r\n]+", r"\1<character identity>", value)
    value = re.sub(r"(\[DOTSNet\] character roster: [^'\r\n]*')[^']+(')", r"\1<character name>\2", value)
    value = re.sub(r"(?i)[A-Z]:[/\\][^\s\"'<>]+", "<local-path>", value)
    value = re.sub(r"/data/(?:app|user)/[^\s\]]+", "<app-path>", value)
    name = os.environ.get("USERNAME", "")
    if name:
        value = value.replace(name, "<local-user>")
    return value


def save(name, value):
    (BASE / name).write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


def record(command, **values):
    data = dict(utc=utc(), monotonic=time.monotonic(), command=command, **values)
    with (BASE / "operations.jsonl").open("a", encoding="utf-8") as stream:
        stream.write(redact(json.dumps(data)) + "\n")
    return data


def run(args, timeout=120):
    p = subprocess.run(args, capture_output=True, timeout=timeout)
    if p.returncode:
        raise RuntimeError(redact(p.stderr.decode("utf-8", "replace") or p.stdout.decode("utf-8", "replace")))
    return p.stdout.decode("utf-8", "replace")


def gate(cleanup=False):
    data = json.loads((BASE / "window.json").read_text())
    now = datetime.now(timezone.utc)
    assert datetime.fromisoformat(data["start_utc"]) <= now
    if not cleanup:
        assert now < datetime.fromisoformat(data["hard_stop_utc"]), "Hard stop reached; cleanup only"


def adb(*args, binary=False, label=None, cleanup=False, empty=False):
    gate(cleanup)
    serial = identity()["serial"]
    begin, started = time.monotonic(), utc()
    p = subprocess.run([str(ADB), "-s", serial, *args], capture_output=True, timeout=120)
    result = "<private binary>" if binary else redact(p.stdout.decode("utf-8", "replace"))
    record(label or " ".join(args), start_utc=started, duration_seconds=time.monotonic()-begin,
           returncode=p.returncode, result="<app log retained separately>" if args[0] == "logcat" and "-d" in args else result,
           error=redact(p.stderr.decode("utf-8", "replace")))
    assert p.returncode == 0 or (empty and p.returncode == 1 and not p.stdout.strip()), redact(p.stderr.decode("utf-8", "replace") or result)
    return p.stdout if binary else result


def shell(*args, **kwargs):
    return adb("shell", shlex.join(args), **kwargs)


def lock(label):
    for key in ("accelerometer_rotation", "user_rotation"):
        shell("settings", "put", "system", key, "0")
    values = {key: shell("settings", "get", "system", key).strip() for key in ("accelerometer_rotation", "user_rotation")}
    save("rotation-" + label + ".json", dict(utc=utc(), **values))
    assert all(x == "0" for x in values.values())


def open_window(start, stop):
    begin, end = datetime.fromisoformat(start), datetime.fromisoformat(stop)
    assert begin.tzinfo and end.tzinfo and begin <= datetime.now(timezone.utc) < end
    assert 0 < (end-begin).total_seconds() <= 1800
    assert not (BASE / "window.json").exists(), "Preserve each attempt"
    save("window.json", dict(start_utc=start, hard_stop_utc=stop, run_id="gate-c-20261227", parent_freeze=True))
    rows = run([str(ADB), "devices"]).splitlines()[1:]
    serials = [row.split()[0] for row in rows if row.strip().endswith("\tdevice")]
    assert len(serials) == 1, "Exactly one authorized device required"
    (PRIVATE / "identity.json").write_text(json.dumps(dict(serial=serials[0], character="gatec"+secrets.token_hex(3))))
    assert shell("getprop", "ro.product.model").strip() == "SM-A025F"
    print(json.dumps(dict(opened=True, connected_devices=1)))


def start_phone():
    originals = {key: shell("settings", "get", ns, key).strip() for ns, key in
                 (("system", "accelerometer_rotation"), ("system", "user_rotation"), ("global", "stay_on_while_plugged_in"))}
    save("original-settings.json", dict(utc=utc(), values=originals))
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    shell("svc", "power", "stayon", "usb")
    lock("before-install")
    apk = next((PRIVATE / "android").rglob("*.apk"))
    meta = json.loads((BASE / "preflight.json").read_text())
    assert hashlib.file_digest(apk.open("rb"), "sha256").hexdigest() == meta["android"]["apk_sha256"]
    # Leg d ran just before this leg on the same phone and changed quality
    # Low <-> Mobile while testing persistence, so a saved quality choice can
    # remain in the app data. Leg e needs the default, so a present package is
    # uninstalled (app data goes with it) before the fresh install.
    installed = bool(shell("pm", "path", PKG, empty=True).strip())
    if installed:
        adb("uninstall", PKG, label="uninstall tested package: saved quality choice from leg d would remain")
    save("fresh-install.json", dict(utc=utc(), prior_package_present=installed, uninstalled=installed,
         reason="Leg d changed quality and tested its persistence; a saved choice would remain" if installed else "Package absent"))
    adb("install", str(apk), label="install verified fresh APK from outside repositories")
    adb("logcat", "-c")
    shell("monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1")
    lock("after-launch")


def clock(label):
    before = time.time()
    device = shell("date", "+%s.%N").strip()
    after = time.time()
    value = dict(utc=utc(), host_before=before, host_after=after, device=device)
    try:
        value["offset_seconds_device_minus_host"] = float(device) - (before + after) / 2
    except ValueError:
        value["offset_seconds_device_minus_host"] = None
    save("clock-"+label+".json", value)
    print(json.dumps(value))


def phone_log(label):
    pid = shell("pidof", PKG).strip()
    assert pid.isdigit()
    # binary=True keeps the private copy unredacted (ids are needed for the
    # /status membership check); the repository copy below is redacted.
    raw = adb("logcat", "--pid="+pid, "-d", "-v", "threadtime", "Unity:V", "*:S", binary=True).decode("utf-8", "replace")
    (PRIVATE / ("android-"+label+".txt")).write_text(raw, encoding="utf-8")
    # Keep diagnostic headlines and lifecycle lines; omit engine stack paths.
    lines = [x for x in raw.splitlines() if re.search(r"Unity\s*:\s*(?:\[|.*(?:Exception|IN WORLD|Built from|Device Model))", x)]
    (BASE / ("android-"+label+".log")).write_text(redact("\n".join(lines))+"\n", encoding="utf-8")
    print(redact("\n".join(x for x in lines if re.search(r"Auth OK|character|IN WORLD|assigned|sealed|Exception|quality|fps|FPS", x))))


def status(label):
    gate()
    book = (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8")
    host = re.search(r"host `([\w.-]+\.sslip\.io)`", book)[1]
    started = utc()
    with urllib.request.urlopen("https://"+host+"/status", timeout=30) as response:
        body = json.loads(response.read())
        (PRIVATE / ("status-"+label+".json")).write_text(json.dumps(body))
        # Stable aliases preserve connection membership across snapshots.
        aliases_path = PRIVATE / "aliases.json"
        aliases = json.loads(aliases_path.read_text()) if aliases_path.exists() else {}
        text = json.dumps(body)
        for item in re.findall(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", text):
            aliases.setdefault(item, "<player-"+str(len(aliases)+1)+">")
        aliases_path.write_text(json.dumps(aliases))
        for item, alias in aliases.items():
            text = text.replace(item, alias)
        members = {}
        for client, pattern in (("phone", "android-*.txt"), ("windows", "Player-*.log")):
            ids = set()
            for f in PRIVATE.glob(pattern):
                ids.update(re.findall(r"Auth OK, user_id=([0-9a-fA-F-]{36})", f.read_text(encoding="utf-8", errors="replace")))
            members[client] = dict(logged_user_ids=len(ids), in_status=any(i in json.dumps(body) for i in ids),
                                   alias=[aliases[i] for i in ids if i in aliases])
        data = dict(start_utc=started, utc=utc(), http_status=response.status, members=members, body=json.loads(redact(text)))
        save("status-"+label+".json", data)
        print(json.dumps(data))


ALLOWED_PLAYER_FLAGS = {"-autoLogin"}


def windows_launch(label, *extra):
    gate()
    # Only the login-flow switch is allowed; it changes no backend endpoint,
    # key or pin (BackendCommandLine.AutoLoginOf). Every -cuvara-* backend
    # flag stays forbidden.
    assert set(extra) <= ALLOWED_PLAYER_FLAGS, "Only -autoLogin may be added"
    assert re.fullmatch(r"[a-z0-9-]+", label)
    old = PRIVATE / "windows-process.json"
    if old.exists():
        prior = json.loads(old.read_text())
        alive = run(["powershell", "-NoProfile", "-Command", "@(Get-Process -Id "+str(prior["pid"])+" -ErrorAction SilentlyContinue).Count"]).strip()
        assert alive == "0", "Stop the previous player first"
    ram = json.loads(run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory | ConvertTo-Json -Compress"]))
    assert ram["FreePhysicalMemory"] >= 4*1024*1024
    assert not any(key.startswith("CUVARA_") for key in os.environ), "Unexpected backend environment override"
    persistent = Path(os.environ["USERPROFILE"]) / "AppData/LocalLow/Cuvara/IndieRPGMMOAdventure"
    assert not (persistent / "backend.env").exists(), "Unexpected persistent backend override"
    executables = [p for p in (PRIVATE / "windows").rglob("*.exe") if "crash" not in p.name.lower()]
    assert len(executables) == 1
    exe = executables[0]
    assert not (exe.parent / "backend.env").exists()
    # STARTF_USESHOWWINDOW/SW_SHOWNOACTIVATE avoids taking the shared pointer.
    startup = subprocess.STARTUPINFO()
    startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
    startup.wShowWindow = 4
    log = PRIVATE / ("Player-"+label+".log")
    assert not log.exists(), "Use a new label per launch"
    subprocess.Popen([sys.executable, "-I", str(BASE / "watch-player.py"), str(PRIVATE), str(log), label],
                     creationflags=subprocess.CREATE_NO_WINDOW,
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    args = [str(exe), "-screen-fullscreen", "0", "-screen-width", "1280", "-screen-height", "720", "-logFile", str(log), *extra]
    begin = time.monotonic()
    p = subprocess.Popen(args, cwd=exe.parent, startupinfo=startup)
    state = dict(pid=p.pid, executable=str(exe), start_utc=utc(), log=str(log), label=label)
    old.write_text(json.dumps(state))
    save("windows-launch-"+label+".json", dict(utc=state["start_utc"], monotonic=begin, windowed=True, width=1280, height=720,
         extra_flags=list(extra), backend_overrides=0, free_ram_kib=ram["FreePhysicalMemory"], pid=p.pid))
    record("windows player launched "+label, extra_flags=list(extra))
    print(json.dumps(dict(started=True, pid=p.pid)))


def window_handle():
    pid = json.loads((PRIVATE / "windows-process.json").read_text())["pid"]
    user = ctypes.windll.user32
    handles = []
    callback_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
    def callback(hwnd, param):
        process = wintypes.DWORD()
        user.GetWindowThreadProcessId(hwnd, ctypes.byref(process))
        if process.value == pid and user.IsWindowVisible(hwnd):
            handles.append(hwnd)
        return True
    user.EnumWindows(callback_type(callback), 0)
    assert handles, "Player has no visible window"
    return handles[0]


def post_activation(hwnd):
    """Post activation and focus messages to the player's own window only.

    The Input System default background behaviour disables mouse and keyboard
    while the player believes it is unfocused; these messages ask the player
    to treat itself as active without changing the real foreground window.
    """
    user = ctypes.windll.user32
    user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
    # WM_ACTIVATEAPP(TRUE), WM_NCACTIVATE(TRUE), WM_ACTIVATE(WA_ACTIVE), WM_SETFOCUS
    return [user.PostMessageW(hwnd, m, w, 0) for m, w in ((0x1C, 1), (0x86, 1), (0x06, 1), (0x07, 0))]


def post_click(x, y, label, activate=False):
    gate()
    hwnd = window_handle()
    user = ctypes.windll.user32
    user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
    activation = post_activation(hwnd) if activate else []
    if activate:
        time.sleep(0.2)
    position = (y << 16) | x
    # Posted messages address only this process; no global pointer or focus.
    values = [user.PostMessageW(hwnd, 0x200, 0, position),
              user.PostMessageW(hwnd, 0x201, 1, position)]
    # Let Unity observe a pressed frame before the release frame.
    time.sleep(0.12)
    values.append(user.PostMessageW(hwnd, 0x202, 0, position))
    print(json.dumps(record("posted player-window click "+label, x=x, y=y, activation_returns=activation,
          message_returns=values, delivery="background window messages", verification="requires subsequent log or screenshot")))


def post_key(vk, label, activate=False):
    gate()
    hwnd = window_handle()
    user = ctypes.windll.user32
    user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
    activation = post_activation(hwnd) if activate else []
    scan = user.MapVirtualKeyW(vk, 0)
    values = [user.PostMessageW(hwnd, 0x100, vk, 1 | (scan << 16))]
    time.sleep(0.12)
    values.append(user.PostMessageW(hwnd, 0x101, vk, 1 | (scan << 16) | (3 << 30)))
    print(json.dumps(record("posted player-window key "+label, vk=vk, activation_returns=activation,
          message_returns=values, delivery="background window messages", verification="requires subsequent log or screenshot")))


def windows_snap(name):
    """PrintWindow capture of the player's own window; works while covered."""
    gate()
    from PIL import Image
    hwnd = window_handle()
    user, gdi = ctypes.windll.user32, ctypes.windll.gdi32
    rect = wintypes.RECT()
    user.GetClientRect(hwnd, ctypes.byref(rect))
    w, h = rect.right, rect.bottom
    hdc = user.GetDC(hwnd)
    mem = gdi.CreateCompatibleDC(hdc)
    bmp = gdi.CreateCompatibleBitmap(hdc, w, h)
    gdi.SelectObject(mem, bmp)
    ok = user.PrintWindow(hwnd, mem, 3)  # PW_CLIENTONLY | PW_RENDERFULLCONTENT
    class BITMAPINFOHEADER(ctypes.Structure):
        _fields_ = [("biSize", wintypes.DWORD), ("biWidth", ctypes.c_long), ("biHeight", ctypes.c_long),
                    ("biPlanes", wintypes.WORD), ("biBitCount", wintypes.WORD), ("biCompression", wintypes.DWORD),
                    ("biSizeImage", wintypes.DWORD), ("biXPelsPerMeter", ctypes.c_long), ("biYPelsPerMeter", ctypes.c_long),
                    ("biClrUsed", wintypes.DWORD), ("biClrImportant", wintypes.DWORD)]
    header = BITMAPINFOHEADER(ctypes.sizeof(BITMAPINFOHEADER), w, -h, 1, 32, 0, 0, 0, 0, 0, 0)
    buffer = ctypes.create_string_buffer(w * h * 4)
    gdi.GetDIBits(mem, bmp, 0, h, buffer, ctypes.byref(header), 0)
    gdi.DeleteObject(bmp); gdi.DeleteDC(mem); user.ReleaseDC(hwnd, hdc)
    image = Image.frombuffer("RGBA", (w, h), buffer, "raw", "BGRA", 0, 1).convert("RGB")
    image.save(PRIVATE / (name+".png"))
    extrema = image.getextrema()
    print(json.dumps(record("windows screenshot "+name, printwindow_ok=ok, size=[w, h],
          blank=all(lo == hi for lo, hi in extrema))))


def windows_log(label):
    current = json.loads((PRIVATE / "windows-process.json").read_text())
    raw = Path(current["log"]).read_text(encoding="utf-8", errors="replace")
    lines = [x for x in raw.splitlines() if x.startswith("[") or re.search(r"Exception|IN WORLD|sealed session|over KCP", x)]
    (BASE / ("windows-"+label+".log")).write_text(redact("\n".join(lines))+"\n", encoding="utf-8")
    print(redact("\n".join(lines[-60:])))


def stop_windows():
    process_file = PRIVATE / "windows-process.json"
    if not process_file.exists():
        return None
    data = json.loads(process_file.read_text())
    # Check executable path before any stop; never kill by image name.
    command = "$p = Get-Process -Id "+str(data["pid"])+" -ErrorAction SilentlyContinue; if ($p) { $p.Path }"
    actual = run(["powershell", "-NoProfile", "-Command", command]).strip()
    if actual:
        assert Path(actual) == Path(data["executable"]), "PID was reused; refusing stop"
        run(["powershell", "-NoProfile", "-Command", "$p = Get-Process -Id "+str(data["pid"])+"; $null = $p.CloseMainWindow(); if (-not $p.WaitForExit(10000)) { Stop-Process -Id "+str(data["pid"])+" -Force }"])
    remaining = run(["powershell", "-NoProfile", "-Command", "@(Get-Process -Id "+str(data["pid"])+" -ErrorAction SilentlyContinue).Count"]).strip()
    record("windows player stopped by own PID "+data.get("label", ""), stopped=remaining == "0")
    return remaining == "0"


def cleanup():
    gate(cleanup=True)
    result = dict(utc=utc())
    if (BASE / "original-settings.json").exists():
        shell("am", "force-stop", PKG, cleanup=True)
        originals = json.loads((BASE / "original-settings.json").read_text())["values"]
        restored = {}
        for ns, key in (("system", "accelerometer_rotation"), ("system", "user_rotation"), ("global", "stay_on_while_plugged_in")):
            value = originals[key]
            if value == "null":
                shell("settings", "delete", ns, key, cleanup=True)
            else:
                assert value.isdigit()
                shell("settings", "put", ns, key, value, cleanup=True)
            restored[key] = shell("settings", "get", ns, key, cleanup=True).strip()
        result.update(phone_stopped=not shell("pidof", PKG, cleanup=True, empty=True).strip(),
                      originals=originals, restored=restored, exact_restoration=originals == restored)
    stopped = stop_windows()
    if stopped is not None:
        result["windows_stopped"] = stopped
    result["end_utc"] = utc()
    (PRIVATE / "watcher-stop").write_text("stop")
    save("cleanup.json", result)
    print(json.dumps(result))


def main():
    global PRIVATE
    p = argparse.ArgumentParser()
    p.add_argument("--private", required=True, type=Path)
    p.add_argument("action", choices=("open", "start-phone", "tap", "key", "character", "lock", "snap", "phone-log", "status", "windows-launch", "windows-click", "windows-activate-click", "windows-key", "windows-snap", "windows-log", "windows-stop", "clock", "note", "cleanup"))
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    PRIVATE = a.private.resolve()
    assert PRIVATE.is_dir() and not PRIVATE.is_relative_to(ROOT)
    if a.action == "open": open_window(*a.values)
    elif a.action == "start-phone": start_phone()
    elif a.action in ("tap", "key"):
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        shell("input", "tap" if a.action == "tap" else "keyevent", *a.values)
    elif a.action == "character":
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        name = identity()["character"]
        keys = [str(ord(c)-ord("a")+29) if c.isalpha() else str(int(c)+7) for c in name]
        shell("input", "keyevent", *keys, label="input keyevent <private measurement character>")
    elif a.action == "lock": lock(a.values[0])
    elif a.action == "snap":
        gate()
        (PRIVATE / (a.values[0]+".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))
        print(json.dumps(record("phone screenshot "+a.values[0])))
    elif a.action == "phone-log": phone_log(a.values[0])
    elif a.action == "status": status(a.values[0])
    elif a.action == "windows-launch": windows_launch(*a.values)
    elif a.action == "windows-click": post_click(int(a.values[0]), int(a.values[1]), a.values[2])
    elif a.action == "windows-activate-click": post_click(int(a.values[0]), int(a.values[1]), a.values[2], activate=True)
    elif a.action == "windows-key": post_key(int(a.values[0]), a.values[1], activate=True)
    elif a.action == "windows-snap": windows_snap(a.values[0])
    elif a.action == "windows-stop": gate(cleanup=True); print(json.dumps(dict(stopped=stop_windows())))
    elif a.action == "clock": clock(a.values[0])
    elif a.action == "note": gate(cleanup=True); print(json.dumps(record("note: "+" ".join(a.values))))
    elif a.action == "windows-log": windows_log(a.values[0])
    else: cleanup()


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps(dict(error=type(exc).__name__, message=redact(str(exc)))))
        sys.exit(1)
