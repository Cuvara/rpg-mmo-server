"""Record CI metadata and selected failure lines without exposing build logs."""
import json
from pathlib import Path
import re
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import gate

rows = []
for platform, number in (("android", 52119321551), ("windows", 52119327529)):
    data = json.loads(gate.run(["gh", "run", "view", str(number), "--repo", "Cuvara/IndieRPGMMOAdventure", "--json", "status,conclusion,headSha,headBranch,attempt,createdAt,updatedAt,jobs"]))
    row = dict(platform=platform, run_id=number, observed_utc=gate.utc(), **{k: data[k] for k in ("status", "conclusion", "headSha", "headBranch", "attempt", "createdAt", "updatedAt")})
    row["failed_jobs"] = [dict(name=j["name"], job_id=j["databaseId"], started_utc=j["startedAt"], completed_utc=j["completedAt"],
                               failed_steps=[{k: s[k] for k in ("name", "number", "startedAt", "completedAt")} for s in j["steps"] if s["conclusion"] == "failure"])
                          for j in data["jobs"] if j["conclusion"] == "failure"]
    if data["status"] == "completed" and data["conclusion"] == "failure":
        log = gate.run(["gh", "run", "view", str(number), "--attempt", str(data["attempt"]), "--repo", "Cuvara/IndieRPGMMOAdventure", "--log-failed"], timeout=240)
        row["failure_excerpts"] = [gate.redact(x) for x in log.splitlines() if re.search(r"Build failed with exit code|error CS\d+|Out of memory|OutOfMemory|Killed|##\[error\]", x)]
    artifacts = json.loads(gate.run(["gh", "api", f"repos/Cuvara/IndieRPGMMOAdventure/actions/runs/{number}/artifacts"]))["artifacts"]
    row["artifacts"] = [{k: x.get(k) for k in ("id", "name", "size_in_bytes", "digest")} for x in artifacts]
    path = gate.BASE / (platform+"-build-attempt-"+str(data["attempt"])+".json")
    gate.save(path.name, row)
    rows.append(dict(platform=platform, attempt=data["attempt"], status=data["status"], conclusion=data["conclusion"],
                     failed_jobs=row["failed_jobs"], excerpts=row.get("failure_excerpts", [])))
print(json.dumps(rows, indent=2))
