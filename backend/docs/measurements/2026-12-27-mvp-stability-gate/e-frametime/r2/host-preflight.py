"""Refresh host memory and CI deployment state without accessing the stack or phone."""
import json
from pathlib import Path
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from preflight import BASE, run, utc

ram = json.loads(run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory,TotalVisibleMemorySize | ConvertTo-Json -Compress"]))
assert ram["FreePhysicalMemory"] >= 4194304, "Less than 4 GiB free RAM"
cd = json.loads(run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--branch", "develop", "--limit", "5", "--json", "databaseId,status,conclusion,headSha,updatedAt"]))
data = dict(utc=utc(), ram_kib=ram, free_ram_ge_4_gib=True, recent_cd=cd,
            phone_commands=0, cloud_stack_requests=0, windows_player_started=False)
(BASE / "host-preflight.json").write_text(json.dumps(data, indent=2) + "\n")
print(json.dumps(data))
