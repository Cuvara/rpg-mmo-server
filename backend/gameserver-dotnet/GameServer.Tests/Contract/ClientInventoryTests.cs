using Xunit.Abstractions;

namespace GameServer.Tests.Contract;

public sealed class ClientInventoryTests
{
    private readonly ITestOutputHelper output;
    private static readonly object RegenLock = new();
    private static bool regenerated;
    public ClientInventoryTests(ITestOutputHelper output) => this.output = output;
    private static string Dir => ClientReferenceInventory.OutputDir;
    private static bool Regen => Environment.GetEnvironmentVariable(ClientReferenceInventory.RegenEnvVar) == "1";

    // All file-reading tests see the regenerated files regardless of xUnit ordering.
    private static List<string[]> Read(string name)
    {
        if (Regen)
        {
            lock (RegenLock)
            {
                if (!regenerated) { ClientReferenceInventory.GenerateFiles(); regenerated = true; }
            }
        }
        string path = Path.Combine(Dir, name);
        Assert.True(File.Exists(path), "Missing " + path + "; regenerate with SGL_CLIENT_INVENTORY_REGEN=1.");
        string[] lines = File.ReadAllLines(path);
        Assert.Contains(lines, line => line.StartsWith("# GENERATED - do not edit", StringComparison.Ordinal));
        return lines.Where(line => !line.StartsWith('#') && !string.IsNullOrWhiteSpace(line))
            .Select(line => line.Split('\t')).ToList();
    }

    [SkippableFact]
    public void Regenerate()
    {
        Skip.IfNot(Regen, "Set " + ClientReferenceInventory.RegenEnvVar + "=1 to regenerate client inventory files.");
        Read("inventory.tsv"); Read("files.tsv"); Read("unresolved.tsv");
    }

    [Fact]
    public void Inventory_files_exist_and_are_well_formed()
    {
        var inventory = Read("inventory.tsv");
        Assert.NotEmpty(inventory);
        foreach (var row in inventory)
        {
            Assert.Equal(4, row.Length);
            Assert.NotEmpty(row[0]);
            Assert.Contains(row[1], new[] { "frozen", "not-frozen" });
            Assert.Contains(row[2], new[] { "plain", "unity" });
            string[] sets = row[3].Split(',');
            Assert.NotEmpty(sets);
            Assert.All(sets, set => Assert.Contains(set, ClientReferenceInventory.Sets));
            Assert.Equal(ClientReferenceInventory.Sets.Where(sets.Contains).ToArray(), sets);
        }
        var signatures = inventory.Select(row => row[0]).ToArray();
        Assert.Equal(signatures.OrderBy(x => x, StringComparer.Ordinal).Distinct(StringComparer.Ordinal).ToArray(), signatures);
        var files = Read("files.tsv");
        Assert.NotEmpty(files);
        foreach (var row in files)
        {
            Assert.Equal(5, row.Length);
            Assert.Contains(row[0], ClientReferenceInventory.Sets);
            Assert.NotEmpty(row[1]);
            Assert.EndsWith(".cs", row[1]);
            Assert.DoesNotContain("\\", row[1]);
            Assert.Contains(row[2], new[] { "plain", "unity" });
            Assert.NotEmpty(row[3]);
            if (row[2] == "plain") Assert.Equal("-", row[3]);
            else Assert.NotEqual("-", row[3]);
            Assert.True(int.TryParse(row[4], out int count) && count >= 0);
        }
        var keys = files.Select(row => row[0] + ":" + row[1]).ToArray();
        Assert.Equal(keys.OrderBy(x => x, StringComparer.Ordinal).Distinct(StringComparer.Ordinal).ToArray(), keys);
        foreach (var row in Read("unresolved.tsv"))
        {
            Assert.Equal(3, row.Length);
            Assert.Contains(row[0], keys);
            Assert.StartsWith("CS", row[1]);
            Assert.NotEmpty(row[2]);
        }
    }

    [Fact]
    public void Every_inventory_line_is_in_the_baseline_or_flagged_not_frozen()
    {
        var baseline = ContractCompat.ParseBaseline(File.ReadAllText(ContractPaths.BaselinePath)).ToHashSet(StringComparer.Ordinal);
        var rows = Read("inventory.tsv");
        var missing = rows.Where(row => row[1] == "frozen" && !baseline.Contains(row[0])).Select(row => row[0]).ToList();
        Assert.True(missing.Count == 0, "Frozen lines missing from baseline:\n" + string.Join("\n", missing));
        var classification = ContractClassification.Load();
        var surface = SglSurface.ReadSgl();
        var pending = rows.Where(row => row[1] == "not-frozen").Select(row => row[0]).ToList();
        foreach (var group in pending.GroupBy(signature => classification.Match(signature)?.Class.ToString() ?? "unclassified")
                     .OrderBy(group => group.Key, StringComparer.Ordinal))
            output.WriteLine("not-frozen class " + group.Key + ": " + group.Count());
        foreach (string signature in pending.Where(baseline.Contains))
            output.WriteLine("Stale not-frozen flag (fixed at next regen): " + signature);
        foreach (string signature in pending.Where(signature => !surface.Contains(signature)))
            output.WriteLine("Client compatibility risk, missing from current SGL: " + signature);
    }

    [Fact]
    public void Generator_self_test()
    {
        var sources = new[]
        {
            new ClientSource("netcode:Plain.cs", "using Shared.GameLogic.Components; class Plain { Vec2 V; const float Limit = GameConstants.MaxInputMagnitude; }", "netcode"),
            new ClientSource("client:Unity.cs", "using UnityEngine; using Shared.GameLogic.Components; class UnityOnly : MonoBehaviour { Vec2 V; Cysharp.Threading.Tasks.UniTask<Vec2> T; }", "client"),
            new ClientSource("dots:Drift.cs", "class Drift { float F = Shared.GameLogic.Components.Vec2.NoSuchMember; }", "dots"),
            new ClientSource("client:Depends.cs", "class Depends { UnityOnly V; }", "client"),
            // The whole file is gated by an asmdef versionDefine: empty without defines.
            new ClientSource("client:Gated.cs", "#if CUVARA_SHARED_GAMELOGIC\nusing Shared.GameLogic.Components;\nclass Gated { Vec2 V; }\n#endif\n", "client"),
            // Only a member is gated; the SGL reference exists only under the define.
            new ClientSource("dots:GatedMember.cs", "using Shared.GameLogic.Components;\nclass GatedMember {\n#if CUVARA_DOTS\n Vec2 V;\n#endif\n}\n", "dots"),
            // Gated code without an SGL reference in a file that declares a type anyway: stays plain.
            new ClientSource("netcode:EditorOnly.cs", "using Shared.GameLogic.Components;\nclass EditorOnly { Vec2 V;\n#if UNITY_EDITOR\n int E;\n#endif\n}\n", "netcode"),
            // A missing member in an object initializer: the receiver is the created SGL type.
            new ClientSource("dots:InitDrift.cs", "using Shared.GameLogic.Components;\nclass InitDrift { Vec2 V = new Vec2 { NoSuchField = 1 }; }", "dots"),
        };
        var result = ClientReferenceInventory.Analyze(sources, ClientReferenceInventory.DefaultDefines());
        const string vec2Prefix = "type struct Shared.GameLogic.Components.Vec2";
        Assert.Contains(result.References.Single(pair => pair.Key.StartsWith(vec2Prefix, StringComparison.Ordinal)).Value, key => key == "client:Gated.cs");
        Assert.Contains(result.Files, file => file.Key == "client:Gated.cs" && !file.Plain && file.Reason == "define:CUVARA_SHARED_GAMELOGIC" && file.SignatureCount > 0);
        Assert.Contains(result.References.Single(pair => pair.Key.StartsWith(vec2Prefix, StringComparison.Ordinal)).Value, key => key == "dots:GatedMember.cs");
        Assert.Contains(result.Files, file => file.Key == "dots:GatedMember.cs" && !file.Plain && file.Reason == "define:CUVARA_DOTS");
        Assert.Contains(result.Files, file => file.Key == "netcode:EditorOnly.cs" && file.Plain && file.Reason == "-");
        Assert.Contains(result.Unresolved, line => line.StartsWith("dots:InitDrift.cs\tCS0117\t", StringComparison.Ordinal));
        // Without the define the gated file stays plain and the reference is invisible.
        var withoutDefines = ClientReferenceInventory.Analyze(sources, Array.Empty<string>());
        Assert.Contains(withoutDefines.Files, file => file.Key == "client:Gated.cs" && file.Plain && file.SignatureCount == 0);
        Assert.Contains(result.References.Keys, signature => signature.StartsWith("type struct Shared.GameLogic.Components.Vec2", StringComparison.Ordinal));
        Assert.Contains(result.References.Keys, signature => signature.StartsWith("const Shared.GameLogic.Components.GameConstants.MaxInputMagnitude", StringComparison.Ordinal));
        Assert.Contains(result.Files, file => file.Key == "netcode:Plain.cs" && file.Plain && file.Reason == "-");
        Assert.Contains(result.Files, file => file.Key == "client:Unity.cs" && !file.Plain && file.Reason.Contains("UnityEngine", StringComparison.Ordinal));
        Assert.Contains(result.Files, file => file.Key == "client:Depends.cs" && !file.Plain && file.Reason == "depends-on-unity-file");
        Assert.Contains(result.Files, file => file.Key == "dots:Drift.cs" && !file.Plain && file.Reason == "error:CS0117");
        Assert.Contains(result.Unresolved, line => line.StartsWith("dots:Drift.cs\tCS0117\t", StringComparison.Ordinal));
        Assert.DoesNotContain(result.Unresolved, line => line.StartsWith("client:Unity.cs\t", StringComparison.Ordinal));
        Assert.Contains(result.References.Single(pair => pair.Key.StartsWith("type struct Shared.GameLogic.Components.Vec2", StringComparison.Ordinal)).Value, key => key == "client:Unity.cs");
    }

    [Fact]
    public void Inventory_has_expected_sets_and_split()
    {
        var files = Read("files.tsv");
        var inventory = Read("inventory.tsv");
        foreach (string set in new[] { "netcode", "dots", "client" })
        {
            Assert.Contains(files, row => row[0] == set);
            Assert.Contains(inventory, row => row[3].Split(',').Contains(set));
        }
        Assert.Contains(files, row => row[2] == "plain");
        Assert.Contains(files, row => row[2] == "unity");
    }
}
