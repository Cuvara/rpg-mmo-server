"""Timestamp the first observation of player log lines without device input.

The 100 ms interval bounds observation delay while the host can schedule this
process. It is an upper-bound join watcher, not a game-engine timestamp.
"""
from datetime import datetime, timezone
import json
from pathlib import Path
import sys
import time

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate

gate.PRIVATE = Path(sys.argv[1]).resolve()
window = json.loads((gate.BASE / "window.json").read_text())
deadline = datetime.fromisoformat(window["hard_stop_utc"])
log = Path(sys.argv[2])
label = sys.argv[3]
offset = 0
with (gate.BASE / ("windows-log-watcher-"+label+".jsonl")).open("a", encoding="utf-8") as output:
    while datetime.now(timezone.utc) < deadline and not (gate.PRIVATE / "watcher-stop").exists():
        if log.exists():
            with log.open("r", encoding="utf-8", errors="replace") as source:
                source.seek(offset)
                lines = source.readlines()
                offset = source.tell()
            for line in lines:
                if line.startswith("[") or "Exception" in line:
                    output.write(json.dumps(dict(observed_utc=gate.utc(), monotonic=time.monotonic(),
                                      line=gate.redact(line.rstrip())))+"\n")
            output.flush()
        time.sleep(0.1)
