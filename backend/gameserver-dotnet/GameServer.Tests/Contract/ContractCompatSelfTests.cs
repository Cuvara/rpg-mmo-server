using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;

namespace GameServer.Tests.Contract;

/// <summary>
/// Proves the contract check can fail. Two versions of a tiny fake library are
/// compiled in memory with Roslyn: v2 removes a field, turns an <c>in</c> parameter
/// into a by-value one, changes a const value, and adds members. The check must
/// name exactly the three removed/changed v1 members and accept the additions.
/// Without this, an always-green <see cref="ContractCompatTests"/> (for example a
/// reader that returns every baseline line) would be indistinguishable from a
/// working one.
/// </summary>
public class ContractCompatSelfTests
{
    private const string V1 = @"
namespace Fake.Contract
{
    public struct Pos
    {
        public float X;
        public float Y;
    }

    public static class Rules
    {
        public const int MaxHp = 100;
        public static float Step(in Pos p, float dt) { return p.X * dt; }
    }
}";

    // Removes Pos.Y, Step's 'in' becomes by-value, MaxHp 100 -> 120, adds Pos.Z
    // and Rules.Added().
    private const string V2 = @"
namespace Fake.Contract
{
    public struct Pos
    {
        public float X;
        public float Z;
    }

    public static class Rules
    {
        public const int MaxHp = 120;
        public static float Step(Pos p, float dt) { return p.X * dt; }
        public static int Added() { return 0; }
    }
}";

    // Pure addition: V1 plus new members only.
    private const string V1PlusAdditions = @"
namespace Fake.Contract
{
    public struct Pos
    {
        public float X;
        public float Y;
        public float Z;
        public Pos Scaled(float k) { return new Pos { X = X * k, Y = Y * k, Z = Z * k }; }
    }

    public enum Mode { Idle = 0, Run = 2 }

    public static class Rules
    {
        public const int MaxHp = 100;
        public static float Step(in Pos p, float dt) { return p.X * dt; }
        public static float Step(in Pos p, float dt, float scale) { return p.X * dt * scale; }
        public static int Added() { return 0; }
    }
}";

    private const string FieldY = "field Fake.Contract.Pos.Y : public float";
    private const string StepIn = "method Fake.Contract.Rules.Step(in Fake.Contract.Pos, float) : public static float";
    private const string MaxHp100 = "const Fake.Contract.Rules.MaxHp : public int = 100";

    [Fact]
    public void Removed_field_changed_in_parameter_and_changed_const_each_fail_by_name()
    {
        SortedSet<string> v1 = SurfaceOf("FakeV1", V1);
        SortedSet<string> v2 = SurfaceOf("FakeV2", V2);

        // The v1 surface has the three lines the baseline would hold.
        Assert.Contains(FieldY, v1);
        Assert.Contains(StepIn, v1);
        Assert.Contains(MaxHp100, v1);

        IReadOnlyList<string> missing = ContractCompat.Compare(v1, v2);

        Assert.Equal(new[] { MaxHp100, FieldY, StepIn }.OrderBy(s => s, StringComparer.Ordinal),
            missing.OrderBy(s => s, StringComparer.Ordinal));

        // v2's own changed signatures are present, so the failure is "changed", not
        // a reader that lost the member altogether.
        Assert.Contains("method Fake.Contract.Rules.Step(Fake.Contract.Pos, float) : public static float", v2);
        Assert.Contains("const Fake.Contract.Rules.MaxHp : public int = 120", v2);

        string message = ContractCompat.FailureMessage(missing, v2, "contract-baseline.txt");
        Assert.Contains("  MISSING " + FieldY, message);
        Assert.Contains("  MISSING " + StepIn, message);
        Assert.Contains("  MISSING " + MaxHp100, message);
        // A changed member points at its current signature.
        Assert.Contains("      now const Fake.Contract.Rules.MaxHp : public int = 120", message);
        Assert.Contains("      now method Fake.Contract.Rules.Step(Fake.Contract.Pos, float) : public static float", message);
        // The update path is the regeneration command.
        Assert.Contains(ContractGenerator.RegenCommand, message);
    }

    [Theory]
    [InlineData(FieldY)]
    [InlineData(StepIn)]
    [InlineData(MaxHp100)]
    public void Each_break_alone_fails_with_that_member_named(string baselineLine)
    {
        SortedSet<string> v2 = SurfaceOf("FakeV2", V2);
        var baseline = new[] { "type struct Fake.Contract.Pos : public", baselineLine };

        IReadOnlyList<string> missing = ContractCompat.Compare(baseline, v2);

        Assert.Equal(new[] { baselineLine }, missing);
    }

    [Fact]
    public void Pure_additions_pass()
    {
        SortedSet<string> v1 = SurfaceOf("FakeV1", V1);
        SortedSet<string> added = SurfaceOf("FakeV1Plus", V1PlusAdditions);

        Assert.True(added.Count > v1.Count, "the addition must actually add surface");
        Assert.Empty(ContractCompat.Compare(v1, added));
    }

    [Fact]
    public void Signatures_are_deterministic_and_single_line()
    {
        // Two independent compilations and reads of the same source yield the same
        // lines, and no line can carry a break that would split a baseline entry.
        const string tricky = @"
namespace Fake.Det
{
    public interface IShape<out T> where T : class { T Get(); }
    public delegate int Fold(ref int acc, in float x);
    public enum Flags : byte { None = 0, A = 1, B = 4 }
    public abstract class Base<T> where T : struct
    {
        public const string Text = ""line1\nline2\t\""q\"""";
        public const float Ratio = 0.1f;
        public const double Wide = 1.0 / 3.0;
        public static readonly int Shared = 1;
        public int this[int i] => i;
        public int Prop { get; protected set; }
        public event System.Action? Changed;
        protected abstract T Make(out int n, params int[] rest);
        public virtual U Map<U>(T x, int k = 7, string? s = null) where U : new() { return new U(); }
        public static Base<T>? operator +(Base<T> a, Base<T> b) => a;
        protected void Raise() { Changed?.Invoke(); }
    }
    public readonly struct RO { public readonly int V; public RO(int v) { V = v; } public int Twice() => V * 2; }
}";
        SortedSet<string> a = SurfaceOf("DetA", tricky);
        SortedSet<string> b = SurfaceOf("DetB", tricky);

        Assert.Equal(a, b);
        Assert.All(a, line =>
        {
            Assert.DoesNotContain('\n', line);
            Assert.DoesNotContain('\r', line);
        });

        Assert.Contains("const Fake.Det.Base<T>.Text : public string = \"line1\\nline2\\t\\\"q\\\"\"", a);
        Assert.Contains("const Fake.Det.Base<T>.Ratio : public float = 0.1f", a);
        Assert.Contains("enumvalue Fake.Det.Flags.B : byte = 4", a);
        Assert.Contains("type delegate Fake.Det.Fold : public invoke int(ref int, in float)", a);
        Assert.Contains("method Fake.Det.Base<T>.Make(out int, params int[]) : protected abstract T", a);
        Assert.Contains("method Fake.Det.Base<T>.Map<U>(T, int = 7, string = null) : public virtual U where U : new()", a);
        Assert.Contains("property Fake.Det.Base<T>.Prop : public int { get; protected set; }", a);
        Assert.Contains("ctor Fake.Det.RO(int) : public", a);
        // Protected members of a public type are contract surface.
        Assert.Contains("method Fake.Det.Base<T>.Raise() : protected void", a);
    }

    [Fact]
    public void Baseline_parser_ignores_comments_blank_lines_and_line_endings()
    {
        string text = "# header\r\n\r\n  # indented comment\nfield A.B.C : public int\r\nmethod A.B.M() : public void  \n";

        Assert.Equal(new[] { "field A.B.C : public int", "method A.B.M() : public void" },
            ContractCompat.ParseBaseline(text));
        Assert.Empty(ContractCompat.ParseBaseline(ContractPaths.BaselineHeader));
    }

    [Fact]
    public void Real_Shared_GameLogic_surface_is_read()
    {
        SortedSet<string> surface = SglSurface.ReadSgl();

        Assert.NotEmpty(surface);
        Assert.Contains("field Shared.GameLogic.Components.Vec2.X : public readonly float", surface);
        Assert.Contains(surface, l => l.StartsWith("type struct Shared.GameLogic.Components.Vec2 : public readonly", StringComparison.Ordinal));
        // Internal types never leak into the surface.
        Assert.DoesNotContain(surface, l => l.Contains(" : internal", StringComparison.Ordinal)
                                         || l.Contains(" : private", StringComparison.Ordinal));
    }

    /// <summary>Compile <paramref name="source"/> in memory and read its surface.</summary>
    private static SortedSet<string> SurfaceOf(string assemblyName, string source)
    {
        CSharpCompilation compilation = CSharpCompilation.Create(
            assemblyName,
            new[] { CSharpSyntaxTree.ParseText(source, new CSharpParseOptions(LanguageVersion.CSharp9)) },
            SglSurface.RuntimeReferences(),
            new CSharpCompilationOptions(OutputKind.DynamicallyLinkedLibrary,
                nullableContextOptions: NullableContextOptions.Enable));

        using var image = new MemoryStream();
        var result = compilation.Emit(image);
        Assert.True(result.Success, assemblyName + " failed to compile:\n"
            + string.Join("\n", result.Diagnostics.Where(d => d.Severity == DiagnosticSeverity.Error)));

        return SglSurface.Read(MetadataReference.CreateFromImage(image.ToArray()));
    }
}
