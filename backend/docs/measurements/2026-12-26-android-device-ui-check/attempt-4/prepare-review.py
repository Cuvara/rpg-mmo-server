"""Read-only exact-SHA Settings, persistence and protocol review; no phone I/O."""
import json
import re
from preflight import CLIENT, SERVER, OUT, content, run, redact, utc

data = json.loads((OUT / "preflight.json").read_text())
messages = content("rpg-mmo-server", "backend/shared/messages/messages.go", SERVER)
version = content("rpg-mmo-server", "backend/shared/messages/version.go", SERVER)
maximum = int(re.search(r"const WireProtocolVersion uint32 = (\d+)", messages)[1])
minimum = int(re.search(r"const MinSupportedProtocolVersion uint32 = (\d+)", version)[1])
assert minimum <= data["client_protocol"] <= maximum
cd = json.loads(run(["gh", "run", "view", "51964962519", "--repo", "Cuvara/rpg-mmo-server", "--json", "conclusion,headSha,status,updatedAt"]))
latest = json.loads(run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--branch", "develop", "--limit", "1", "--json", "databaseId,status,conclusion,headSha"]))
assert cd["conclusion"] == "success" and cd["headSha"] == SERVER
assert latest[0]["databaseId"] == 51964962519
processes = json.loads(run(["powershell", "-NoProfile", "-Command", "@(Get-Process Unity*,docker*,ssh* -ErrorAction SilentlyContinue | Select-Object -ExpandProperty ProcessName) | ConvertTo-Json -Compress"]) or "[]")
assert not processes, "A prohibited local process is running"
locks = run(["powershell", "-NoProfile", "-Command", "@(Get-ChildItem -LiteralPath 'C:/Workspaces/UnityIndie' -Filter unity-test.lock -Recurse -File -ErrorAction SilentlyContinue).Count"], timeout=240).strip()
assert locks == "0"
data.update(server_sha_from_cd=SERVER, server_min_protocol=minimum, server_max_protocol=maximum,
            deployed_cd=cd, latest_cd=latest, compatible=True, review_utc=utc(),
            prohibited_process_count=0, unity_test_lock_count=0,
            protocol_evidence="Public status lacks range and SHA; latest successful develop CD and exact-SHA server sources establish range")
(OUT / "preflight.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
paths = [
    "Assets/Scripts/Session/BackendCommandLine.cs", "Assets/Scripts/Session/LoginPolicy.cs",
    "Assets/Scripts/UI/Settings/SettingsEntryPoint.cs", "Assets/Scripts/UI/Settings/SettingsEntryView.cs",
    "Assets/Scripts/UI/Settings/SettingsScreenOpener.cs", "Assets/Scripts/UI/Settings/SettingsTapDiagnostic.cs",
    "Assets/Scripts/UI/Settings/SettingsView.cs", "Assets/Scripts/UI/Settings/SettingsViewModel.cs",
    "Assets/Scripts/UI/Settings/SettingsRuntime.cs", "Assets/Scripts/UI/Account/AccountEntryView.cs",
    "Assets/Scripts/UI/Hud/EntryDocument.cs",
    "Assets/UI/Settings/Resources/Settings/Settings.uxml",
    "Assets/UI/Settings/Resources/Settings/SettingsEntry.uss",
    "Assets/UI/Account/SecureAccount.uxml",
]
parts = ["Read-only git show at client " + CLIENT + "; no checkout or source edits."]
for path in paths:
    source = run(["git", "-C", "C:/Workspaces/UnityIndie/IndieRPGMMOAdventure", "show", CLIENT + ":" + path])
    parts.append(path + "\n" + "\n".join(f"{n}: {line}".rstrip() for n, line in enumerate(source.splitlines(), 1)))
lock = json.loads(content("IndieRPGMMOAdventure", "Packages/packages-lock.json", CLIENT))
toolkit = lock["dependencies"]["com.cuvara.uitoolkit"]["hash"]
model = content("UIToolkit", "Runtime/Flow/SettingsModel.cs", toolkit)
model = "\n".join(line for line in model.splitlines() if "// AudioListener requires" not in line)
parts.append("SettingsModel at locked UIToolkit " + toolkit + "\n" + model)
(OUT / "source-review.txt").write_text(redact("\n\n".join(parts)) + "\n", encoding="utf-8")
print(json.dumps({key: data[key] for key in ("client_protocol", "server_min_protocol", "server_max_protocol", "compatible", "prohibited_process_count", "unity_test_lock_count")}))
