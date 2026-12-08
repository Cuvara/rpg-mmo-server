using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;
using Shared.GameLogic.Components;

namespace GameServer.Tests.Contract;

/// <summary>
/// Reads the externally visible surface (every public/protected type and member) of
/// a compiled assembly as a sorted set of <see cref="SglSignature"/> lines.
///
/// <para>The assembly is loaded as <b>metadata</b> into a throwaway
/// <see cref="CSharpCompilation"/>, never executed and never loaded into the test
/// process as code, so this reads exactly what a consumer compiling against the
/// assembly would see. References are the running runtime's own framework
/// assemblies; there is no MSBuild workspace and no project evaluation.</para>
/// </summary>
internal static class SglSurface
{
    /// <summary>
    /// Path of the compiled <c>Shared.GameLogic.dll</c> the test project was built
    /// against (copied next to the test assembly by the project reference).
    /// </summary>
    public static string SglAssemblyPath => typeof(Vec2).Assembly.Location;

    /// <summary>The surface of the real Shared.GameLogic assembly.</summary>
    public static SortedSet<string> ReadSgl() =>
        Read(MetadataReference.CreateFromFile(SglAssemblyPath));

    /// <summary>
    /// Every externally visible type and member of <paramref name="assembly"/>, one
    /// signature line each, ordinal-sorted.
    /// </summary>
    public static SortedSet<string> Read(MetadataReference assembly)
    {
        if (assembly == null) throw new ArgumentNullException(nameof(assembly));

        CSharpCompilation compilation = CSharpCompilation.Create(
            "SglSurfaceReader",
            syntaxTrees: null,
            references: RuntimeReferences().Append(assembly),
            options: new CSharpCompilationOptions(OutputKind.DynamicallyLinkedLibrary));

        if (compilation.GetAssemblyOrModuleSymbol(assembly) is not IAssemblySymbol symbol)
            throw new InvalidOperationException(
                "Could not load assembly metadata from " + (assembly.Display ?? "<in-memory reference>"));

        var surface = new SortedSet<string>(StringComparer.Ordinal);
        Walk(symbol.GlobalNamespace, surface);
        return surface;
    }

    private static void Walk(INamespaceSymbol ns, SortedSet<string> surface)
    {
        foreach (INamespaceSymbol child in ns.GetNamespaceMembers())
            Walk(child, surface);
        foreach (INamedTypeSymbol type in ns.GetTypeMembers())
            WalkType(type, surface);
    }

    private static void WalkType(INamedTypeSymbol type, SortedSet<string> surface)
    {
        string? typeLine = SglSignature.Format(type);
        if (typeLine == null) return; // not visible: nothing inside it is either

        surface.Add(typeLine);
        foreach (ISymbol member in type.GetMembers())
        {
            if (member is INamedTypeSymbol nested)
            {
                WalkType(nested, surface);
                continue;
            }

            string? line = SglSignature.Format(member);
            if (line != null) surface.Add(line);
        }
    }

    /// <summary>
    /// The managed framework assemblies of the runtime the tests run on. Taken from
    /// the trusted-platform-assemblies list and filtered to the runtime directory, so
    /// the test assembly's own dependencies (including Shared.GameLogic itself) never
    /// enter the reader compilation as a duplicate identity.
    /// </summary>
    public static IEnumerable<MetadataReference> RuntimeReferences()
    {
        string runtimeDir = Path.GetDirectoryName(typeof(object).Assembly.Location)
                            ?? throw new InvalidOperationException("Runtime directory not found");
        string tpa = AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string ?? "";

        return tpa.Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries)
            .Where(p => string.Equals(Path.GetDirectoryName(p), runtimeDir, StringComparison.OrdinalIgnoreCase))
            .OrderBy(p => p, StringComparer.Ordinal)
            .Select(p => (MetadataReference)MetadataReference.CreateFromFile(p))
            .ToList();
    }
}
