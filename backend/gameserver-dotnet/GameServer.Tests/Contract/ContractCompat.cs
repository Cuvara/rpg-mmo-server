using System.Text;

namespace GameServer.Tests.Contract;

/// <summary>
/// Compares a contract baseline (signature lines the engine depends on) with the
/// current surface of Shared.GameLogic. A baseline line missing from the current
/// surface means the member was removed or its signature changed; members present
/// only in the current surface are additions and never fail the check.
/// </summary>
internal static class ContractCompat
{
    /// <summary>
    /// Baseline lines that are not in <paramref name="current"/>, in baseline order,
    /// without duplicates. Additions in <paramref name="current"/> are ignored.
    /// </summary>
    public static IReadOnlyList<string> Compare(IEnumerable<string> baseline, ISet<string> current)
    {
        if (baseline == null) throw new ArgumentNullException(nameof(baseline));
        if (current == null) throw new ArgumentNullException(nameof(current));

        var seen = new HashSet<string>(StringComparer.Ordinal);
        var missing = new List<string>();
        foreach (string line in baseline)
        {
            if (!current.Contains(line) && seen.Add(line))
                missing.Add(line);
        }

        return missing;
    }

    /// <summary>
    /// Signature lines of a baseline file's text. Blank lines and lines whose first
    /// non-blank character is <c>#</c> are comments. Line endings (LF or CRLF) and
    /// trailing whitespace do not matter.
    /// </summary>
    public static List<string> ParseBaseline(string text)
    {
        if (text == null) throw new ArgumentNullException(nameof(text));

        var lines = new List<string>();
        foreach (string raw in text.Split('\n'))
        {
            string line = raw.TrimEnd('\r', ' ', '\t');
            string trimmed = line.TrimStart();
            if (trimmed.Length == 0 || trimmed[0] == '#') continue;
            lines.Add(line);
        }

        return lines;
    }

    /// <summary>
    /// The member key of a signature line: its qualified name without kind,
    /// parameters or type (<c>method Ns.T.Move(in Ns.P) : public void</c> ->
    /// <c>Ns.T.Move</c>). Used only to point at the current signature of a changed
    /// member in the failure message.
    /// </summary>
    public static string MemberKey(string line)
    {
        int start = line.IndexOf(' ') + 1;
        if (line.StartsWith("type ", StringComparison.Ordinal))
            start = line.IndexOf(' ', start) + 1;

        int end = line.IndexOf(" : ", start, StringComparison.Ordinal);
        if (end < 0) end = line.Length;
        int paren = line.IndexOf('(', start);
        if (paren >= 0 && paren < end) end = paren;
        string key = line.Substring(start, end - start);
        // A constructor's name is its type's name; keep the two keys apart.
        return line.StartsWith("ctor ", StringComparison.Ordinal) ? key + "..ctor" : key;
    }

    /// <summary>
    /// The assertion message for a failed check: every missing baseline member on
    /// its own line, the current signature of any member that still exists under the
    /// same name (a changed signature rather than a removal), and how to update the
    /// baseline when the change is intentional.
    /// </summary>
    public static string FailureMessage(IReadOnlyList<string> missing, ISet<string> current, string baselinePath)
    {
        var byKey = new Dictionary<string, List<string>>(StringComparer.Ordinal);
        foreach (string line in current)
        {
            string key = MemberKey(line);
            if (!byKey.TryGetValue(key, out List<string>? list))
                byKey[key] = list = new List<string>();
            list.Add(line);
        }

        var sb = new StringBuilder();
        sb.Append("SGL engine contract broken: ").Append(missing.Count)
          .Append(" baseline member(s) were removed from Shared.GameLogic or changed signature.\n");
        foreach (string line in missing)
        {
            sb.Append("  MISSING ").Append(line).Append('\n');
            if (byKey.TryGetValue(MemberKey(line), out List<string>? now))
            {
                foreach (string candidate in now)
                    sb.Append("      now ").Append(candidate).Append('\n');
            }
        }

        sb.Append('\n')
          .Append("If the change is NOT intended, restore the member in Shared.GameLogic: the game server engine depends on it.\n")
          .Append("If the change IS intended (an engine contract change):\n")
          .Append("  1. From backend/gameserver-dotnet run: ").Append(ContractGenerator.RegenCommand).Append('\n')
          .Append("     (edit Shared.GameLogic.Contract/classification.tsv first if a member's class changes).\n")
          .Append("     It regenerates ").Append(baselinePath).Append(" and the doc section; review the baseline diff.\n")
          .Append("  2. Record the contract change in backend/gameserver-dotnet/CHANGELOG.md and docs/SGL-ENGINE-CONTRACT.md.\n")
          .Append("  3. A contract change is a breaking SGL change for the engine: follow the SGL versioning rules (ADR-10).");
        return sb.ToString();
    }
}
