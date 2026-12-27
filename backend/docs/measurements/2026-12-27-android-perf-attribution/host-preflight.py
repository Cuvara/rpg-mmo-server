"""Refresh host/CD evidence without a phone command or cloud-status request."""
import json
from pathlib import Path
import sys
sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from preflight import BASE, CD, SERVER, run, utc


def main(name):
    cd = json.loads(run(["gh","run","list","--repo","Cuvara/rpg-mmo-server","--workflow","cd.yml","--branch","develop","--limit","5","--json","databaseId,status,conclusion,headSha"]))
    ram = json.loads(run(["powershell","-NoProfile","-Command","Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory,TotalVisibleMemorySize | ConvertTo-Json -Compress"]))
    count = int(run(["powershell","-NoProfile","-Command","@(Get-Process | Where-Object { $_.ProcessName -match '^(IndieRPGMMOAdventure|UnityPlayer|docker|com[.]docker.*|ssh)$' }).Count"]).strip())
    data=dict(utc=utc(),recent_cd=cd,free_ram_kib=ram["FreePhysicalMemory"],local_player_docker_ssh_count=count,phone_commands=0,status_reads=0)
    assert cd[0]["databaseId"]==int(CD) and cd[0]["headSha"]==SERVER and all(r["status"]=="completed" for r in cd)
    assert ram["FreePhysicalMemory"]>=4194304 and count==0
    (BASE/name/"host-preflight.json").write_text(json.dumps(data,indent=2)+"\n")
    print(json.dumps(data))


if __name__=="__main__":
    main(sys.argv[1])
