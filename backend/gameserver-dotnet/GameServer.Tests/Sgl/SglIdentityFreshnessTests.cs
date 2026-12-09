using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Shared.GameLogic;

namespace GameServer.Tests.Identity;

/// <summary>
/// Fails when a Shared.GameLogic source file changed without regenerating
/// <c>SglIdentity.cs</c>. Recomputes the content id exactly as
/// <c>tools/sgl-identity/sgl-identity.py</c> does (record format in DESIGN.md,
/// "SGL content identity"), in-process and without spawning Python.
/// </summary>
public class SglIdentityFreshnessTests
{
    private const string Prefix = "sgl1-sha256:";
    private const string GeneratedName = "SglIdentity.cs";
    private const string RegenerateCommand = "python3 tools/sgl-identity/sgl-identity.py --write";

    [Fact]
    public void IdMatchesSharedGameLogicSources()
    {
        string expected = ComputeId(FindSglDirectory());

        Assert.True(
            expected == SglIdentity.Id,
            "SglIdentity.cs is stale: Shared.GameLogic sources hash to " + expected
            + " but SglIdentity.Id is " + SglIdentity.Id
            + ". Regenerate it from the repository root: " + RegenerateCommand);
    }

    [Fact]
    public void VersionMatchesPackageJson()
    {
        string packageJson = Path.Combine(FindSglDirectory(), "package.json");
        using var document = JsonDocument.Parse(File.ReadAllText(packageJson));
        string? version = document.RootElement.GetProperty("version").GetString();

        Assert.True(
            version == SglIdentity.Version,
            "SglIdentity.Version is " + SglIdentity.Version + " but Shared.GameLogic/package.json says "
            + version + ". Regenerate it from the repository root: " + RegenerateCommand);
    }

    private static string ComputeId(string sglDirectory)
    {
        var records = new List<(byte[] Path, string Digest)>();
        Collect(sglDirectory, sglDirectory, records);
        records.Sort((a, b) => CompareBytes(a.Path, b.Path));

        using var outer = SHA256.Create();
        foreach (var (path, digest) in records)
        {
            var record = new List<byte>(path.Length + digest.Length + 2);
            record.AddRange(path);
            record.Add(0);
            record.AddRange(Encoding.ASCII.GetBytes(digest));
            record.Add((byte)'\n');
            byte[] bytes = record.ToArray();
            outer.TransformBlock(bytes, 0, bytes.Length, null, 0);
        }
        outer.TransformFinalBlock(Array.Empty<byte>(), 0, 0);
        return Prefix + Convert.ToHexString(outer.Hash!).ToLowerInvariant();
    }

    private static void Collect(string root, string directory, List<(byte[] Path, string Digest)> records)
    {
        foreach (string file in Directory.GetFiles(directory, "*.cs"))
        {
            string relative = Path.GetRelativePath(root, file).Replace(Path.DirectorySeparatorChar, '/');
            if (relative == GeneratedName) continue;
            records.Add((Encoding.UTF8.GetBytes(relative), HashWithLf(File.ReadAllBytes(file))));
        }
        foreach (string child in Directory.GetDirectories(directory))
        {
            string name = Path.GetFileName(child);
            if (name == "bin" || name == "obj") continue;
            Collect(root, child, records);
        }
    }

    // CRLF -> LF so a Windows autocrlf checkout hashes the same as Linux.
    private static string HashWithLf(byte[] data)
    {
        var normalized = new List<byte>(data.Length);
        for (int i = 0; i < data.Length; i++)
        {
            if (data[i] == (byte)'\r' && i + 1 < data.Length && data[i + 1] == (byte)'\n') continue;
            normalized.Add(data[i]);
        }
        return Convert.ToHexString(SHA256.HashData(normalized.ToArray())).ToLowerInvariant();
    }

    private static int CompareBytes(byte[] a, byte[] b)
    {
        int length = Math.Min(a.Length, b.Length);
        for (int i = 0; i < length; i++)
        {
            if (a[i] != b[i]) return a[i] < b[i] ? -1 : 1;
        }
        return a.Length.CompareTo(b.Length);
    }

    private static string FindSglDirectory()
    {
        var directory = new DirectoryInfo(AppContext.BaseDirectory);
        while (directory != null)
        {
            string candidate = Path.Combine(directory.FullName, "Shared.GameLogic");
            if (File.Exists(Path.Combine(candidate, "package.json"))) return candidate;
            directory = directory.Parent;
        }
        throw new DirectoryNotFoundException("Shared.GameLogic/package.json not found above " + AppContext.BaseDirectory);
    }
}
