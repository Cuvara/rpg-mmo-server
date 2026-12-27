"""Leg-f device controls and 60-second sampler, gated by an explicit freeze GO.

Raw screenshots, Player.log, peer output and private process state stay outside
repositories. No command prints request URLs, phone serials or account names.
"""
import argparse
import ctypes
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import shlex
import ssl
import subprocess
import time
import urllib.parse
import urllib.request

OUT = Path(__file__).resolve().parent
ROOT = OUT.parents[4]
RAW = Path(os.environ["SOAK_RAW"])
PEER = Path.home() / ".cuvara-s38-peer"
PKG = "com.cuvara.indierpgmmo"
ADB = Path(os.environ["ProgramFiles"]) / "Unity/Hub/Editor/6000.3.9f1/Editor/Data/PlaybackEngines/AndroidPlayer/SDK/platform-tools/adb.exe"
STATE = RAW / "state.json"
EVENTS = {
    "disconnect": r"(?i)(?:\[DOTSNet\].*\bEnded\b|\bdisconnected\b|\bconnection (?:lost|closed)\b|\bdisconnect(?:ed)? (?:from|reason))",
    "reconnect": r"(?i)\breconnect(?:ing|ed|ion)?\b",
    "in_world": r"\bIN WORLD\b",
    "exception": r"\b[A-Za-z][A-Za-z0-9]*(?:Exception|Error):",
}


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def save(name, value):
    (OUT / name).write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


def state():
    return json.loads(STATE.read_text()) if STATE.exists() else {}


def store(value):
    STATE.write_text(json.dumps(value), encoding="utf-8")


def gate(cleanup=False):
    assert os.environ.get("SOAK_GO") == "1", "explicit freeze GO required"
    w = json.loads((OUT / "window.json").read_text())
    now = datetime.now(timezone.utc)
    assert now >= datetime.fromisoformat(w["start_utc"]), "before START UTC"
    if not cleanup:
        assert now < datetime.fromisoformat(w["hard_stop_utc"]), "hard stop reached; cleanup only"


def run(args, timeout=60, binary=False, cleanup=False, optional=False):
    gate(cleanup)
    p = subprocess.run([str(x) for x in args], capture_output=True, timeout=timeout,
                       creationflags=subprocess.CREATE_NO_WINDOW)
    if p.returncode and not optional:
        raise RuntimeError("command failed: " + Path(args[0]).name)
    return p.stdout if binary else p.stdout.decode("utf-8", "replace")


def adb(*args, **kwargs):
    return run([ADB, "-s", state()["serial"], *args], **kwargs)


def shell(*args, **kwargs):
    return adb("shell", shlex.join(args), **kwargs)


def note(action, **values):
    row = dict(utc=utc(), monotonic=time.monotonic(), action=action, **values)
    with (OUT / "operations.jsonl").open("a", encoding="utf-8") as f:
        f.write(json.dumps(row) + "\n")
    print(json.dumps(row), flush=True)


def redact(text):
    for name in ("nakama_server_key", "nakama_url", "tls.crt"):
        value = (PEER / name).read_text().strip()
        if value:
            text = text.replace(value, "<redacted>")
    for value in (state().get("serial"), os.environ.get("USERNAME")):
        if value:
            text = text.replace(value, "<redacted>")
    text = re.sub(r"https?://[^\s\"'<>]+", "<endpoint>", text)
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<address>", text)
    text = re.sub(r"\b[\w.-]+[.]sslip[.]io\b", "<host>", text)
    text = re.sub(r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b", "<identity>", text)
    text = re.sub(r"\b[0-9a-fA-F]{24,}\b", "<identity>", text)  # device ids and digests of identities
    text = re.sub(r"(?i)(?:[A-Z]:[/\\]|/data/)[^\s\"'<>]+", "<local-path>", text)
    text = re.sub(r"(?i)(\b(?:as|user_id=|username=|device=)\s*)[^\s,)]+", r"\1<identity>", text)
    text = re.sub(r"(\[DOTSNet\] character[^\r\n]*)", "[DOTSNet] <character selection redacted>", text)
    return text


def lock(label):
    for key in ("accelerometer_rotation", "user_rotation"):
        shell("settings", "put", "system", key, "0")
    values = {key: shell("settings", "get", "system", key).strip() for key in ("accelerometer_rotation", "user_rotation")}
    note("portrait lock " + label, values=values)
    assert all(v == "0" for v in values.values())


def status(label):
    gate()
    book = (ROOT / "backend/deploy/docs/RUNBOOK-CLOUD-VM.md").read_text(encoding="utf-8")
    host = re.search(r"host `([\w.-]+\.sslip\.io)`", book)[1]
    start = time.monotonic()
    with urllib.request.urlopen("https://" + host + "/status", timeout=15) as response:
        body = json.loads(response.read())
        allowed = ("ok", "tick_rate", "sim_critical_hz", "sim_world_hz", "sim_background_hz", "achieved_tick_hz", "players_online", "entities", "enemies_alive", "player_respawns", "uptime_seconds", "sealed_required", "transport_posture")
        safe = {k: body[k] for k in allowed if k in body}
        counters = {k: v for k, v in body.items() if re.search("error|fail", k, re.I) and isinstance(v, (int, float))}
        result = dict(utc=utc(), start_monotonic=start, end_monotonic=time.monotonic(), http_status=response.status, body=safe, error_failure_counters=counters)
    save("status-" + label + ".json", result)
    return result


def initialize():
    gate()
    lines = run([ADB, "devices"]).splitlines()[1:]
    serials = [line.split()[0] for line in lines if len(line.split()) == 2 and line.split()[1] == "device"]
    assert len(serials) == 1, "expected exactly one adb device"
    s = dict(serial=serials[0])
    store(s)
    keys = (("system", "accelerometer_rotation"), ("system", "user_rotation"), ("global", "stay_on_while_plugged_in"))
    original = {key: shell("settings", "get", ns, key).strip() for ns, key in keys}
    s["original"] = original
    store(s)
    save("original-settings.json", dict(utc=utc(), values=original))
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    shell("svc", "power", "stayon", "usb")
    lock("before launch")
    idle = status("idle-baseline")
    note("initialize", idle_players=idle["body"].get("players_online"), owner_clicks=0)


def launch_phone():
    apk, = (RAW / "android").rglob("*.apk")
    shell("am", "force-stop", PKG)
    result = adb("install", "-r", str(apk), timeout=180, optional=True)
    if "Success" not in result:
        if "INSTALL_FAILED_UPDATE_INCOMPATIBLE" not in result:
            raise RuntimeError("APK install failed")
        adb("uninstall", PKG)
        result = adb("install", "-r", str(apk), timeout=180)
    assert "Success" in result
    adb("logcat", "-c")
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    shell("monkey", "-p", PKG, "-c", "android.intent.category.LAUNCHER", "1")
    lock("after launch")
    note("phone installed and launched", install_success=True)


def launch_windows(auto_login=False):
    gate()
    exe, = (RAW / "windows").rglob("StandaloneWindows64.exe")
    startup = subprocess.STARTUPINFO()
    startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
    startup.wShowWindow = 4  # SW_SHOWNOACTIVATE: required flags, no shared pointer.
    p = subprocess.Popen([str(exe), "-screen-fullscreen", "0", "-screen-width", "1280", "-screen-height", "720", "-logFile", str(RAW / "Player.log")] + (["-autoLogin"] if auto_login else []), cwd=exe.parent, startupinfo=startup)
    s = state()
    s["windows_pid"] = p.pid
    store(s)
    note("Windows player launched", windowed=True, auto_login_flag=auto_login, requested_size=[1280, 720], owner_clicks=0)


def click_windows(x, y):
    gate()
    target = state()["windows_pid"]
    user = ctypes.windll.user32
    handles = []
    callback_type = ctypes.WINFUNCTYPE(ctypes.c_bool, ctypes.c_void_p, ctypes.c_void_p)
    def visit(hwnd, _):
        pid = ctypes.c_ulong()
        user.GetWindowThreadProcessId(ctypes.c_void_p(hwnd), ctypes.byref(pid))
        if pid.value == target and user.IsWindowVisible(ctypes.c_void_p(hwnd)):
            handles.append(hwnd)
        return True
    callback = callback_type(visit)
    user.EnumWindows(callback, 0)
    assert len(handles) == 1, "expected one visible window owned by the player PID"
    packed = (y << 16) | x
    for message, button in ((0x200, 0), (0x201, 1), (0x202, 0)):
        assert user.PostMessageW(ctypes.c_void_p(handles[0]), message, button, packed)
    note("Windows window messages posted", x=x, y=y, delivery="unverified until screenshot or log transition")


def phone_log():
    pid = shell("pidof", PKG, optional=True).strip()
    assert pid.isdigit(), "phone app absent"
    return pid, adb("logcat", "--pid=" + pid, "-d", "-v", "threadtime", "Unity:V", "*:S")


def snapshot(label):
    gate()
    (RAW / (label + ".png")).write_bytes(adb("exec-out", "screencap", "-p", binary=True))
    pid, text = phone_log()
    (RAW / (label + "-logcat.txt")).write_text(text, encoding="utf-8")
    safe = [redact(line) for line in text.splitlines() if "[" in line or re.search("Exception|Error", line)]
    (OUT / ("logcat-" + label + ".txt")).write_text("\n".join(safe) + "\n", encoding="utf-8")
    note("phone snapshot", label=label, process_present=bool(pid))


def alive(pid):
    kernel = ctypes.windll.kernel32
    kernel.OpenProcess.restype = ctypes.c_void_p
    h = kernel.OpenProcess(0x1000, False, pid)
    if not h:
        return False
    code = ctypes.c_ulong()
    ok = kernel.GetExitCodeProcess(ctypes.c_void_p(h), ctypes.byref(code))
    kernel.CloseHandle(ctypes.c_void_p(h))
    return bool(ok and code.value == 259)


def sample():
    gate()
    assert not (OUT / "samples.jsonl").exists(), "never overwrite an attempt"
    s = state()
    pid, phone = phone_log()
    win = (RAW / "Player.log").read_text(encoding="utf-8", errors="replace")
    assert "IN WORLD" in phone and "IN WORLD" in win, "both rendered clients must be in world"
    lock("after world entry")
    assert alive(s["windows_pid"])
    base = (PEER / "nakama_url").read_text().strip()
    parsed = urllib.parse.urlsplit(base)
    assert parsed.scheme == "https"
    cert = PEER / "tls.crt"
    # Parse and validate the provided trust file locally before creating peers.
    ssl.create_default_context(cafile=cert)
    env = os.environ.copy()
    env.update(NAKAMA_URL=base, NAKAMA_SERVER_KEY=(PEER / "nakama_server_key").read_text().strip(),
               GATEWAY_ADDR=parsed.hostname + ":8000", SOAK_CA_FILE=str(cert), SOAK_GO="1",
               # Required by loadtest config validation; unused with -auth nakama -join gateway
               # (the patched copy seals as a shipped client and never verifies with it).
               JWT_SECRET="unused-in-nakama-gateway-mode", JOIN_TOKEN_SECRET="")
    args = [str(RAW / "soak-peers.exe"), "-players", "2", "-duration", "1950s", "-warmup", "5s", "-auth", "nakama", "-join", "gateway", "-encoding", "proto", "-map-id", "map_01", "-movement", "still", "-attack", "off", "-sealed", "-gateway-tls", "-gateway-ca", str(cert), "-gameserver-metrics=", "-gateway-metrics=", "-run-id", "gate-f-20261227", "-json", str(RAW / "peer-result.json")]
    with (RAW / "peer-output.txt").open("wb") as peerlog:
        peers = subprocess.Popen(args, stdin=subprocess.PIPE, stdout=peerlog, stderr=subprocess.STDOUT, env=env, creationflags=subprocess.CREATE_NO_WINDOW)
        s["peer_pid"] = peers.pid
        store(s)
        try:
            for _ in range(30):
                pre = status("pre-soak")
                if pre["body"].get("players_online") == 4:
                    break
                assert peers.poll() is None, "scripted peers exited before the soak"
                time.sleep(2)
            else:
                raise RuntimeError("four-player join failed")
            config = pre["body"]["sim_critical_hz"]
            save("tick-band.json", dict(utc=utc(), configured_field="sim_critical_hz", observed_field="achieved_tick_hz", configured_hz=config, lower_hz=config * .95, upper_hz=config * 1.05, recorded_before_soak=True))
            win_offset = (RAW / "Player.log").stat().st_size
            # Retain setup evidence before clearing the device buffer. The stream
            # then contains only this measurement, without setup Ended messages.
            (RAW / "phone-setup.txt").write_text(phone, encoding="utf-8")
            (OUT / "phone-setup-redacted.txt").write_text(redact(phone), encoding="utf-8")
            (OUT / "windows-setup-redacted.txt").write_text(redact(win), encoding="utf-8")
            adb("logcat", "-c")
            with (RAW / "phone-stream.txt").open("wb") as logstream:
                logcat = subprocess.Popen([str(ADB), "-s", s["serial"], "logcat", "--pid=" + pid, "-v", "threadtime", "Unity:V", "*:S"], stdout=logstream, stderr=subprocess.DEVNULL, creationflags=subprocess.CREATE_NO_WINDOW)
                s["logcat_pid"] = logcat.pid
                store(s)
                start, started = time.monotonic(), utc()
                assert (datetime.fromisoformat(json.loads((OUT / "window.json").read_text())["hard_stop_utc"]) - datetime.now(timezone.utc)).total_seconds() > 2100, "insufficient authorized window remains"
                save("soak-span.json", dict(start_utc=started, start_monotonic=start, requested_seconds=1800, requested_samples=31, sample_interval_seconds=60))
                phone_cursor, win_cursor = 0, win_offset
                event_totals = {client: {name: 0 for name in EVENTS} for client in ("phone", "windows")}
                try:
                    for index in range(31):
                        deadline = start + index * 60
                        while time.monotonic() < deadline:
                            gate()
                            time.sleep(min(1, deadline - time.monotonic()))
                        row = dict(index=index, utc=utc(), monotonic=time.monotonic(), elapsed_seconds=time.monotonic() - start)
                        try:
                            row["status"] = status(f"sample-{index:02}")
                        except Exception as exc:
                            row["status_error_type"] = type(exc).__name__
                        current_pid = shell("pidof", PKG, optional=True).strip()
                        row.update(phone_same_process=current_pid == pid, windows_process_alive=alive(s["windows_pid"]), peers_process_alive=peers.poll() is None, phone_log_stream_alive=logcat.poll() is None)
                        phone_bytes = (RAW / "phone-stream.txt").read_bytes()
                        windows_bytes = (RAW / "Player.log").read_bytes()
                        segments = {"phone": phone_bytes[phone_cursor:].decode("utf-8", "replace"), "windows": windows_bytes[win_cursor:].decode("utf-8", "replace")}
                        phone_cursor, win_cursor = len(phone_bytes), len(windows_bytes)
                        row["client_log_event_deltas"] = {}
                        for client, text in segments.items():
                            delta = {name: len(re.findall(pattern, text)) for name, pattern in EVENTS.items()}
                            row["client_log_event_deltas"][client] = delta
                            for name, count in delta.items():
                                event_totals[client][name] += count
                        row["client_log_event_totals"] = json.loads(json.dumps(event_totals))
                        row["peer_phase_counters"] = "unavailable until loadtest final result; peer process sampled here"
                        with (OUT / "samples.jsonl").open("a", encoding="utf-8") as stream:
                            stream.write(json.dumps(row) + "\n")
                        note("sample", index=index, players=row.get("status", {}).get("body", {}).get("players_online"), elapsed_seconds=row["elapsed_seconds"])
                    end, ended = time.monotonic(), utc()
                finally:
                    logcat.terminate()
                    logcat.wait(timeout=15)
            phone_segment = (RAW / "phone-stream.txt").read_text(encoding="utf-8", errors="replace")
            win_segment = (RAW / "Player.log").read_bytes()[win_offset:].decode("utf-8", "replace")
            (RAW / "phone-segment-private.txt").write_text(phone_segment, encoding="utf-8")
            (RAW / "windows-segment-private.txt").write_text(win_segment, encoding="utf-8")
            save("soak-span.json", dict(start_utc=started, end_utc=ended, start_monotonic=start, end_monotonic=end, elapsed_seconds=end-start, requested_seconds=1800, requested_samples=31, sample_interval_seconds=60))
            save("client-events.json", dict(utc=utc(), patterns=EVENTS, totals=event_totals, full_segment_counts={client: {name: len(re.findall(pattern, text)) for name, pattern in EVENTS.items()} for client, text in (("phone", phone_segment), ("windows", win_segment))}))
            peers.wait(timeout=300)
            assert peers.returncode == 0 and (RAW / "peer-result.json").exists(), "peer result unavailable"
            results = json.loads((RAW / "peer-result.json").read_text())
            save("peer-result-redacted.json", json.loads(redact(json.dumps(results))))
            note("soak measurement ended", elapsed_seconds=end-start)
        finally:
            if peers.poll() is None:
                peers.stdin.write(b"stop\n")
                peers.stdin.flush()
                try:
                    peers.wait(timeout=20)
                except subprocess.TimeoutExpired:
                    peers.terminate()
                    peers.wait(timeout=15)


def cleanup():
    gate(cleanup=True)
    s = state()
    shell("am", "force-stop", PKG, cleanup=True)
    restored = {}
    for ns, key in (("system", "accelerometer_rotation"), ("system", "user_rotation"), ("global", "stay_on_while_plugged_in")):
        original = s["original"][key]
        if original == "null":
            shell("settings", "delete", ns, key, cleanup=True)
        else:
            assert original.isdigit()
            shell("settings", "put", ns, key, original, cleanup=True)
        restored[key] = shell("settings", "get", ns, key, cleanup=True).strip()
    # Stop only exact child PIDs whose ownership was recorded at launch.
    for key in ("peer_pid", "logcat_pid", "windows_pid"):
        if key in s and alive(s[key]):
            run(["powershell", "-NoProfile", "-Command", f"Stop-Process -Id {int(s[key])} -ErrorAction Stop"], cleanup=True)
    result = dict(utc=utc(), phone_stopped=not shell("pidof", PKG, cleanup=True, optional=True).strip(), exact_settings_restored=restored == s["original"], original=s["original"], restored=restored, owned_processes_stopped=all(not alive(s[k]) for k in ("peer_pid", "logcat_pid", "windows_pid") if k in s))
    save("cleanup.json", result)
    print(json.dumps(result))


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("init", "launch-phone", "launch-windows", "tap", "text", "wclick", "key", "lock", "snap", "status", "sample", "cleanup"))
    p.add_argument("values", nargs="*")
    a = p.parse_args()
    if a.action == "init": initialize()
    elif a.action == "launch-phone": launch_phone()
    elif a.action == "launch-windows": launch_windows(a.values == ["auto"])
    elif a.action == "tap":
        assert len(a.values) == 2 and all(v.isdigit() for v in a.values)
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        shell("input", "tap", *a.values)
        note("phone tap", x=int(a.values[0]), y=int(a.values[1]))
    elif a.action == "text":
        assert len(a.values) == 1 and re.fullmatch(r"[A-Za-z0-9]{3,16}", a.values[0])
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        shell("input", "text", a.values[0])
        note("phone text input", length=len(a.values[0]))
    elif a.action == "wclick": click_windows(*map(int, a.values))
    elif a.action == "key":
        assert all(v.isdigit() or v.startswith("KEYCODE_") for v in a.values)
        shell("input", "keyevent", "KEYCODE_WAKEUP")
        shell("input", "keyevent", *a.values)
        note("phone key input", keys=len(a.values))
    elif a.action == "lock": lock(a.values[0])
    elif a.action == "snap": snapshot(a.values[0])
    elif a.action == "status": print(json.dumps(status(a.values[0])))
    elif a.action == "sample": sample()
    elif a.action == "cleanup": cleanup()


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps(dict(utc=utc(), error_type=type(exc).__name__)))
        raise SystemExit(1) from None
