"""Read exact build sources via GitHub because the local checkout lacks the object."""
from preflight import CLIENT, OUT, content, run, redact

paths = [
    "Assets/Scripts/DI/Matchmaking/MatchmakingSceneDriver.cs",
    "Assets/Scripts/DI/SocialSceneDriver.cs",
    "Assets/Scripts/UI/Social/FriendRowView.cs",
    "Assets/Scripts/UI/Social/ChatMessageRowView.cs",
    "Assets/UI/Social/Matchmaking/Resources/Social/Matchmaking.uxml",
    "Assets/UI/Social/Report/Resources/Social/ReportPlayer.uxml",
    "Assets/Scripts/DI/MainSceneInstaller.cs",
    "Assets/Scripts/UI/Hud/HudView.uxml",
    "Assets/Scripts/UI/Hud/HudView.cs",
    "Assets/Scripts/UI/Social/Matchmaking/MatchmakingScreenToggle.cs",
    "docs/UI-ARCHITECTURE.md",
]
parts = []
for path in paths:
    try:
        parts.append(path + "\n" + content("IndieRPGMMOAdventure", path, CLIENT))
    except RuntimeError:
        parts.append(path + ": not found at this path; inspect tree for location")
(OUT / "source-review.txt").write_text(redact("\n\n".join(parts)), encoding="utf-8")
diff = run(["gh", "pr", "diff", "201", "--repo", "Cuvara/IndieRPGMMOAdventure"])
print("PR diff read:", len(diff.splitlines()), "lines")
print("\n".join(parts[:2]))
