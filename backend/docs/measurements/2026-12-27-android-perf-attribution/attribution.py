"""Post-arm Perfetto capture; raw trace is private and must never be exported."""
import hashlib
import json
import os
from pathlib import Path
import time
from capture import OUT, PKG, adb, shell, save_json, gate
from preflight import BASE, utc

CONFIG = '''buffers { size_kb: 32768 fill_policy: RING_BUFFER }
duration_ms: 20000
data_sources { config { name: "linux.ftrace" ftrace_config {
  ftrace_events: "sched/sched_switch"
  ftrace_events: "sched/sched_wakeup"
  ftrace_events: "sched/sched_waking"
  ftrace_events: "power/cpu_frequency"
  ftrace_events: "power/cpu_idle"
  ftrace_events: "power/gpu_frequency"
  ftrace_events: "dma_fence/dma_fence_wait_start"
  ftrace_events: "dma_fence/dma_fence_wait_end"
  ftrace_events: "sync/sync_wait"
  atrace_categories: "gfx"
  atrace_categories: "view"
  atrace_categories: "input"
  atrace_categories: "sched"
  atrace_categories: "freq"
  atrace_categories: "hal"
  atrace_apps: "com.cuvara.indierpgmmo"
} } }
data_sources { config { name: "linux.process_stats" process_stats_config {
  scan_all_processes_on_start: true
  proc_stats_poll_ms: 1000
} } }
data_sources { config { name: "android.surfaceflinger.frametimeline" } }
'''


def record():
    gate()
    window = json.loads((OUT/"window.json").read_text())
    from datetime import datetime, timezone
    assert (datetime.fromisoformat(window["hard_stop_utc"])-datetime.now(timezone.utc)).total_seconds() > 120
    assert json.loads((OUT/"world-meta.json").read_text())["samples_completed"] == 20
    private = Path(os.environ["FRAMETIME_RAW"])
    assert not (private/"world.pftrace").exists(), "Never overwrite a raw trace"
    pid = shell("pidof", PKG).strip()
    assert pid.isdigit()
    # Probe only available trace event names; no app list is transferred.
    available = adb("shell", "cat /sys/kernel/tracing/available_events 2>/dev/null | grep -E 'sched_switch|sched_wakeup|cpu_frequency|cpu_idle|gpu_frequency|fence|sync_wait'", allow_empty=True,
                    label="trace event availability filtered to scheduler, frequency and fences")
    path = "/data/misc/perfetto-traces/cuvara-" + window["quality"] + ".pftrace"
    began, mono = utc(), time.monotonic()
    result = adb("shell", "perfetto", "--txt", "-c", "-", "-o", path, stdin=CONFIG.encode(), timeout=60,
                 label="20-second Perfetto trace; text config through stdin")
    layer = json.loads((OUT/"world-layer-probe.json").read_text())["selected_layer"]
    surface = shell("dumpsys", "SurfaceFlinger", "--latency", layer, surface=True)
    trace = adb("exec-out", "cat", path, binary=True, label="read private raw Perfetto trace outside repository", timeout=60)
    (private/"world.pftrace").write_bytes(trace)
    shell("rm", "--", path, label="remove this measurement trace from device")
    data = dict(start_utc=began, end_utc=utc(), elapsed_seconds=time.monotonic()-mono, pid=pid,
                quality=window["quality"], after_world_arm=True, requested_duration_seconds=20,
                trace_bytes=len(trace), trace_sha256=hashlib.sha256(trace).hexdigest(),
                capture_result=result, available_events=available, surface_latency_after_trace=surface,
                raw_trace="Outside repository; not exported")
    save_json("perfetto-capture.json", data)
    (BASE/"perfetto-config.txt").write_text(CONFIG)
    print(json.dumps(data), flush=True)
