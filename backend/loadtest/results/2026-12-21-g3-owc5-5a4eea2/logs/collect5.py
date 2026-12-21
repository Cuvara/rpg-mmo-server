"""Copy attempt-5 evidence into the results dir, scrubbed. Usage: collect.py <dest>

Record copy: the literal Windows user name, host name, key file name and VM login user that the
real script matched are replaced below by placeholders in angle brackets, so this copy does not run
as is and is not itself an identifier leak. The patterns and placeholders are otherwise unchanged.
"""
import gzip, json, re, shutil, sys
from pathlib import Path

ROOT = Path("<workspace root>")
EV = ROOT / ".g3c5" / "ev"
RUNS = ROOT / ".testlab-runs" / "runs"
RUN_IDS = ["20261221T185035Z-S01-48u6","20261221T185256Z-S01-xqbc","20261221T185541Z-S04-pakw","20261221T185758Z-S04-3pyn","20261221T190019Z-S04-50jz","20261221T191118Z-S09-see7"]
SKIP_BIG = {"samples.ndjson","frames.csv","render.csv"}
import hashlib
excluded = []
dest = Path(sys.argv[1])

IP = re.compile(r"(?<![\d.])(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?![\d.])")
MAC = re.compile(r"\b[0-9a-fA-F]{2}([:-])(?:[0-9a-fA-F]{2}\1){4}[0-9a-fA-F]{2}\b")
KEEP_IP = {"127.0.0.1", "0.0.0.0"}


def ip_sub(m):
    s = m.group(0)
    if s in KEEP_IP or any(int(g) > 255 for g in m.groups()):
        return s
    return "<ip>"



def _paths(text):
    text = re.sub(r"[A-Za-z]:[/\\]+Program Files[/\\]+Unity[/\\]+Hub[/\\]+Editor[/\\]+[\w.]+[/\\]+Editor", "<unity editor>", text, flags=re.I)
    text = re.sub(r"[A-Za-z]:(?:/|\\\\|\\)+Workspaces(?:/|\\\\|\\)+UnityIndie", "${RPG_FACTORY_WORKSPACE}", text, flags=re.I)
    text = re.sub(r"/c/Workspaces/UnityIndie", "${RPG_FACTORY_WORKSPACE}", text, flags=re.I)
    text = re.sub(r"[A-Za-z]:(?:/|\\\\|\\)+Users(?:/|\\\\|\\)+<windows user>", "<user home>", text, flags=re.I)
    text = re.sub(r"/c/Users/<windows user>", "<user home>", text, flags=re.I)
    text = text.replace("/home/<vm login user>", "<vm home>").replace("<vm login user>@", "<vm user>@")
    return text

def scrub(text: str) -> str:
    text = _paths(text)
    text = IP.sub(ip_sub, text)
    text = MAC.sub("<mac>", text)
    text = re.sub(r"<workstation host name>", "<host>", text, flags=re.I)
    text = re.sub(r"<windows user>(?:<suffix>)?", "<user>", text, flags=re.I)
    text = re.sub(r"[\w/\\:.~-]*<key file name>", "<key>", text)
    return text


def put(src: Path, out: Path):
    out.parent.mkdir(parents=True, exist_ok=True)
    if src.suffix.lower() in (".png", ".jpg", ".gz"):
        shutil.copy2(src, out)
        return
    data = scrub(src.read_text(encoding="utf-8", errors="replace"))
    if len(data.encode()) > 500_000:
        with gzip.open(str(out) + ".gz", "wt", encoding="utf-8") as fh:
            fh.write(data)
    else:
        out.write_text(data, encoding="utf-8")


for rid in RUN_IDS:
    for f in (RUNS / rid).rglob("*"):
        if not f.is_file() or f.name == "ad-trace-excerpt.txt" or f.suffix.lower() == ".png":
            continue
        rel = f.relative_to(RUNS / rid)
        if "S09" in rid and f.name in SKIP_BIG:
            h = hashlib.sha256()
            with open(f, "rb") as fh:
                for b in iter(lambda: fh.read(1 << 20), b""):
                    h.update(b)
            excluded.append(f"{h.hexdigest()}  {f.stat().st_size}  runs/{rid}/{rel.as_posix()}")
            continue
        put(f, dest / "runs" / rid / rel)

for sub in ("hold", "host", "logs", "vm"):
    for f in (EV / sub).rglob("*"):
        if f.is_file():
            put(f, dest / sub / f.relative_to(EV / sub))

(dest / "logs").mkdir(parents=True, exist_ok=True)
(dest / "logs" / "excluded-originals.sha256").write_text("# sha256  bytes  path (original, unscrubbed, not committed: size)\n" + "\n".join(excluded) + "\n", encoding="utf-8")
for name in ("preflight.json", "preflight-early-1838.json"):
  pf = json.loads((EV / "preflight" / name).read_text(encoding="utf-8"))
  for row in pf["rows"]:
    if row["id"] == "P3":
        m = row["measured"]
        keep = [a for a in m["agents"] if a.get("activity") != "SETTLED"]
        m["settled_rows_omitted"] = len(m["agents"]) - len(keep)
        m["agents"] = keep
  put_text = scrub(json.dumps(pf, indent=1))
  (dest / "preflight").mkdir(parents=True, exist_ok=True)
  (dest / "preflight" / name).write_text(put_text, encoding="utf-8")
print("ok")
