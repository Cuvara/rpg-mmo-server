"""Complete read-only source/CD review; no phone or cloud service access."""
import json
import re
from preflight import CLIENT, SERVER, OUT, content, run, redact, status_summary, utc

data = json.loads((OUT / "preflight.json").read_text())
messages = content("rpg-mmo-server", "backend/shared/messages/messages.go", SERVER)
version = content("rpg-mmo-server", "backend/shared/messages/version.go", SERVER)
maximum = int(re.search(r"const WireProtocolVersion uint32 = (\d+)", messages)[1])
minimum = int(re.search(r"const MinSupportedProtocolVersion uint32 = (\d+)", version)[1])
assert minimum <= data["client_protocol"] <= maximum
cd = json.loads(run(["gh", "run", "view", "51964962519", "--repo", "Cuvara/rpg-mmo-server", "--json", "conclusion,headSha,status,updatedAt"]))
assert cd["conclusion"] == "success" and cd["headSha"] == SERVER
latest = json.loads(run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml", "--branch", "develop", "--limit", "1", "--json", "databaseId,status,conclusion,headSha"]))
assert latest[0]["databaseId"] == 51964962519
data.update(server_sha_from_cd=SERVER, server_min_protocol=minimum, server_max_protocol=maximum, deployed_cd=cd, latest_cd=latest, compatible=True, protocol_evidence="Public status exposes neither protocol range nor deployed SHA; CD evidence plus exact-SHA source, authorized by task lead", review_utc=utc())
# Package dependency names are unnecessary to protocol identity evidence.
data["netcode_lock"].pop("dependencies", None)
(OUT / "preflight.json").write_text(json.dumps(data, indent=2) + "\n")
status = json.loads((OUT / "status-preflight.json").read_text())
status["body"] = status_summary(status["body"])
(OUT / "status-preflight.json").write_text(json.dumps(status, indent=2) + "\n")
paths = [
    "Assets/Scripts/Session/BackendCommandLine.cs",
    "Assets/Scripts/Session/LoginPolicy.cs",
    "Assets/Scripts/UI/Settings/SettingsEntryPoint.cs",
    "Assets/Scripts/UI/Settings/SettingsView.cs",
    "Assets/Scripts/UI/Settings/SettingsViewModel.cs",
    "Assets/UI/Settings/Resources/Settings/SettingsEntry.uss",
    "Assets/Scripts/DI/SocialSceneDriver.cs",
    "Assets/Scripts/DI/Matchmaking/MatchmakingSceneDriver.cs",
    "Assets/Scripts/UI/Social/FriendRowView.cs",
    "Assets/Scripts/UI/Social/ChatMessageRowView.cs",
    "Assets/Scripts/UI/Social/Report/ReportPlayerView.cs",
    "Assets/Scripts/Nakama/Moderation/ReportPlayerRpc.cs",
    "Assets/Scripts/DI/Matchmaking/ConfiguredMatchmakingContentCatalog.cs",
    "Assets/Scripts/UI/Social/Matchmaking/MatchmakingViewModel.cs",
]
tokens = ("GetCommandLineArgs", "cuvara-auto-login", "AutoLogin", "HasSession", "DocumentSafeArea", "SettingsEntry", "bottom:", "left:", "master-volume", "graphics-quality", '"language"', "logout", "Logout", "Keyboard.current", "Key.wasPressedThisFrame", "keyboard.mKey", "Cannot open", "IsConnected", "reportButton", "ReportPlayer", "confirmingLogout", "entry pressed", "NoContentText", "No matchmaking", "cuvara-matchmaking-content", "AndroidUnityArguments", "unityIntentExtra", "getStringExtra", "target_user_id", "reason", "note", "channel_id", "message_id", "RpcId", "English")
parts = ["Read-only git show at client " + CLIENT + "; no checkout or edits."]
for path in paths:
    source = run(["git", "-C", "C:/Workspaces/UnityIndie/IndieRPGMMOAdventure", "show", CLIENT + ":" + path])
    excerpt = [f"{n}: {line}" for n, line in enumerate(source.splitlines(), 1) if any(token in line for token in tokens)]
    parts.append(path + "\n" + "\n".join(excerpt))
parts.append("Auto-login resolves Environment.GetCommandLineArgs. Try Android Unity intent extra '-cuvara-auto-login 0'; observe behavior, no source-only assertion it reaches managed arguments. If auto-login persists, use Settings logout and record the observed Login route.")
(OUT / "source-review.txt").write_text(redact("\n\n".join(parts)) + "\n", encoding="utf-8")
print(json.dumps({key: data[key] for key in ("client_protocol", "server_min_protocol", "server_max_protocol", "compatible", "server_sha_from_cd")}, indent=2))

