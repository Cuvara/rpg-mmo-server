"""Run with sudo on the VM only after evidence has been copied locally."""
import datetime as dt
import json
from pathlib import Path
import shutil
import subprocess
import sys

root=Path('/home/ubuntu/tw-drill')
archive=Path('/home/ubuntu/tw-evidence.tar.gz')
assert root.resolve()==root and root.is_dir() and not root.is_symlink()
assert not archive.is_symlink()
before=json.loads((root/'evidence/before.json').read_text())
rows=[]
for cid in subprocess.check_output(['docker','ps','-aq'],text=True).split():
    d=json.loads(subprocess.check_output(['docker','inspect',cid],text=True))[0]
    rows.append(dict(id=d['Id'],name=d['Name'].lstrip('/'),project=d['Config'].get('Labels',{}).get('com.docker.compose.project'),image=d['Image'],status=d['State']['Status'],started=d['State']['StartedAt'],restarts=d['RestartCount']))
rows.sort(key=lambda row:row['id'])
assert rows==before, 'Baseline changed or throwaway containers remain'
for project in ('rpg-t-twd1215','tw-mon-1215'):
    for args in (['ps','-aq'],['volume','ls','-q'],['network','ls','-q']):
        assert not subprocess.check_output(['docker',*args,'--filter','label=com.docker.compose.project='+project],text=True).strip()
shutil.rmtree(root)
archive.unlink(missing_ok=True)
hold=Path('/var/lib/rpg-deploy-control/deploy-hold')
assert 'task=task_4db872db6562\n' in hold.read_text()
kept='--keep-hold' in sys.argv
if not kept:
    subprocess.run(['sudo','-u','gha-runner','rm','--',str(hold)],check=True)
    assert not hold.exists()
print(json.dumps(dict(time=dt.datetime.now(dt.timezone.utc).isoformat(),unchanged_containers=len(before),directory_removed=not root.exists(),archive_removed=not archive.exists(),hold_kept=kept,hold_cleared=not hold.exists())))
