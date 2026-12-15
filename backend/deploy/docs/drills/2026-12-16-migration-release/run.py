"""Execute one explicitly selected drill phase and save sanitized evidence.

The address is read from the existing access record, never copied into evidence.
Remote commands and credentials are kept inside SSH. No phase runs test suites.
"""
import datetime as dt
import json
import pathlib
import re
import subprocess
import sys
import time

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[4]


def sanitize(value):
    text = json.dumps(value) if not isinstance(value, str) else value
    text = re.sub(r"(?<![\w])(?:\d{1,3}[.-]){3}\d{1,3}(?![\w])", "<vm>", text)
    text = re.sub(r"https://(?:discord(?:app)?\.com)/api/webhooks/[^\s\"']+", "<webhook>", text)
    return text


def gh_snapshot():
    def get(args):
        p = subprocess.run(["gh", *args], cwd=REPO, capture_output=True, text=True, encoding="utf-8")
        if p.returncode:
            raise RuntimeError(sanitize(p.stderr))
        return json.loads(p.stdout)
    runs = get(["run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--limit", "3", "--json", "databaseId,status,conclusion,headSha,createdAt"])
    runners = get(["api", "orgs/Cuvara/actions/runners"])
    jobs = []
    for r in runs:
        if r["status"] != "completed":
            detail = get(["run", "view", str(r["databaseId"]), "--repo", "Cuvara/rpg-mmo-server", "--json", "jobs"])
            jobs.extend({"run_id": r["databaseId"], "name": j["name"], "status": j["status"], "conclusion": j["conclusion"]} for j in detail["jobs"] if j["status"] != "completed")
    return {"utc": dt.datetime.now(dt.timezone.utc).isoformat(), "runs": runs, "runners": [{k: r[k] for k in ("name", "status", "busy")} for r in runners["runners"]], "unfinished_jobs": jobs}


def main():
    phase = sys.argv[1]
    snap = gh_snapshot()
    if phase == "hold" and any(r["status"] != "completed" for r in snap["runs"]):
        print(sanitize(snap))
        raise SystemExit("CD is unfinished; no hold or VM mutation attempted")
    access = (HERE.parent / "2026-12-15-tenant-deploy.md").read_text(encoding="utf-8")
    host = re.search(r"ubuntu@(\d+\.\d+\.\d+\.\d+)", access).group(1)
    source = "import sys\nsys.argv = ['remote.py', " + repr(phase) + "]\n" + (HERE / "remote.py").read_text(encoding="utf-8")
    started = dt.datetime.now(dt.timezone.utc).isoformat()
    tic = time.monotonic()
    p = subprocess.run(["ssh", "-i", "C:/Users/duycu/.ssh/oracle_a1", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "ubuntu@" + host, "python3 -"], input=source, text=True, encoding="utf-8", capture_output=True)
    result = {"phase": phase, "start": started, "end": dt.datetime.now(dt.timezone.utc).isoformat(), "seconds": round(time.monotonic()-tic, 3), "ssh_exit": p.returncode, "github": snap, "stdout": p.stdout, "stderr": p.stderr}
    safe = sanitize(result)
    path = HERE / (phase + "-" + started[:19].replace(":", "").replace("-", "") + ".json")
    path.write_text(safe + "\n", encoding="utf-8")
    try:
        remote = json.loads(p.stdout)
        summary = {k: remote[k] for k in ('phase', 'start', 'end', 'ok', 'error') if k in remote}
        summary['commands'] = [{k: c[k] for k in ('argv','start','end','seconds','exit')} for c in remote.get('commands', []) if c['argv'][0] == 'bash' or c['argv'][:2] == ['docker','build']]
        if remote.get('result'):
            summary['result'] = {k: v for k,v in remote['result'].items() if k in ('run_id','exit','output','passed','failed','skipped','images','health','protected_unchanged','protected_changes','env_sha256_prefix','cleared','holds_after','temporary_directory_absent')}
        print(sanitize(json.dumps(summary, indent=2)))
    except (ValueError, KeyError):
        print(sanitize(p.stdout))
    print("evidence=" + path.name + " ssh_exit=" + str(p.returncode))
    if p.stderr:
        print(sanitize(p.stderr))
    raise SystemExit(p.returncode)


if __name__ == "__main__":
    main()
