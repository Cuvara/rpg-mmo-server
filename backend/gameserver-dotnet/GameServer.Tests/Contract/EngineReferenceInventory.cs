using Assembly = System.Reflection.Assembly;
using System.Reflection.Metadata;
using System.Reflection.PortableExecutable;
using System.Xml.Linq;
using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;
using Microsoft.CodeAnalysis.CSharp.Syntax;
using Microsoft.CodeAnalysis.Diagnostics;

namespace GameServer.Tests.Contract;

/// <summary>
/// One Shared.GameLogic type or member the game server engine references, keyed by
/// its <see cref="SglSignature"/> line.
/// </summary>
internal sealed class EngineReference
{
    public EngineReference(string signature, string ns, ISymbol symbol)
    {
        Signature = signature;
        Namespace = ns;
        Symbol = symbol;
    }

    /// <summary>The <see cref="SglSignature.Format"/> line of the declaring type or member.</summary>
    public string Signature { get; }

    /// <summary>The SGL namespace that declares it (<c>Shared.GameLogic.Components</c>).</summary>
    public string Namespace { get; }

    /// <summary>The declaring symbol (original definition, never a constructed or reduced form).</summary>
    public ISymbol Symbol { get; }

    /// <summary>GameServer source files that reference it, relative to <c>GameServer/</c>, '/'-separated.</summary>
    public SortedSet<string> Files { get; } = new(StringComparer.Ordinal);
}

/// <summary>
/// The reproducible inventory of every Shared.GameLogic (SGL) type and member the
/// game server engine (the <c>GameServer</c> project, not its tests) references.
///
/// <para><b>How.</b> Every <c>GameServer/**/*.cs</c> file (bin/ and obj/ excluded) is
/// compiled with Roslyn into an in-memory <see cref="CSharpCompilation"/> that mirrors
/// the real build: the same implicit and csproj <c>&lt;Using&gt;</c> global usings,
/// nullable on, unsafe allowed, references resolved from the assemblies the compiled
/// <c>GameServer.dll</c> itself references (transitively, from the test host's
/// trusted platform assemblies), and the System.Text.Json and LibraryImport source
/// generators from the targeting pack, so the ~29 <c>[JsonSerializable]</c> contexts and
/// the P/Invoke stubs exist. The compilation must have zero errors: an inventory over
/// code that does not bind is not evidence, so <see cref="CompilationErrors"/> is
/// asserted empty by the tests.</para>
///
/// <para>Then every syntax node of every source file is bound and each symbol whose
/// containing assembly is <c>Shared.GameLogic</c> is recorded under the signature of its
/// declaring type or member: names in declarations, generic arguments, member access,
/// object creation (including target-typed <c>new()</c>), attributes, user-defined
/// operators and conversions, <c>foreach</c> enumerators, deconstruction, named
/// arguments, the types of <c>var</c> and of every expression, and constants, which the
/// compiled IL would inline and lose. Syntax is read rather than IL for exactly that
/// reason. XML doc comments (<c>cref</c>) are not references.</para>
/// </summary>
internal sealed class EngineReferenceInventory
{
    /// <summary>Assembly name of the shared simulation library.</summary>
    public const string SglAssemblyName = "Shared.GameLogic";

    private static readonly Lazy<EngineReferenceInventory> Cached = new(Build, LazyThreadSafetyMode.ExecutionAndPublication);

    private EngineReferenceInventory(
        CSharpCompilation compilation,
        IReadOnlyList<string> errors,
        SortedDictionary<string, EngineReference> references,
        int sourceFileCount)
    {
        Compilation = compilation;
        CompilationErrors = errors;
        References = references;
        SourceFileCount = sourceFileCount;
    }

    /// <summary>The inventory of the current tree, computed once per test run.</summary>
    public static EngineReferenceInventory Current => Cached.Value;

    /// <summary>The GameServer compilation, after the source generators ran.</summary>
    public CSharpCompilation Compilation { get; }

    /// <summary>Every error diagnostic of the compilation and of the generators, formatted.</summary>
    public IReadOnlyList<string> CompilationErrors { get; }

    /// <summary>Referenced SGL types and members, keyed by signature line (ordinal order).</summary>
    public SortedDictionary<string, EngineReference> References { get; }

    /// <summary>Number of GameServer source files compiled.</summary>
    public int SourceFileCount { get; }

    /// <summary>The <c>GameServer/</c> source directory.</summary>
    public static string GameServerSourceDir => Path.Combine(ContractPaths.ModuleRoot, "GameServer");

    // ── Build ────────────────────────────────────────────────────────────────

    private static EngineReferenceInventory Build()
    {
        string sourceDir = GameServerSourceDir;
        var parseOptions = new CSharpParseOptions(
            LanguageVersion.Preview,
            DocumentationMode.None,
            SourceCodeKind.Regular,
            PreprocessorSymbols());

        var sourceTrees = new List<SyntaxTree>();
        foreach (string path in SourceFiles(sourceDir))
        {
            string text = File.ReadAllText(path);
            sourceTrees.Add(CSharpSyntaxTree.ParseText(text, parseOptions, path));
        }

        SyntaxTree globalUsings = CSharpSyntaxTree.ParseText(
            GlobalUsingsSource(Path.Combine(sourceDir, "GameServer.csproj")), parseOptions,
            Path.Combine(sourceDir, "obj", "GameServer.GlobalUsings.contract.g.cs"));

        CSharpCompilation compilation = CSharpCompilation.Create(
            "GameServer",
            sourceTrees.Append(globalUsings),
            CompileReferences(),
            new CSharpCompilationOptions(
                OutputKind.ConsoleApplication,
                nullableContextOptions: NullableContextOptions.Enable,
                allowUnsafe: true,
                concurrentBuild: true,
                deterministic: true));

        var errors = new List<string>();
        List<ISourceGenerator> generators = LoadGenerators(errors);
        GeneratorDriver driver = CSharpGeneratorDriver.Create(generators, parseOptions: parseOptions);
        driver.RunGeneratorsAndUpdateCompilation(compilation, out Compilation generated, out var generatorDiagnostics);
        var output = (CSharpCompilation)generated;

        foreach (Diagnostic d in generatorDiagnostics.Concat(output.GetDiagnostics()))
        {
            if (d.Severity == DiagnosticSeverity.Error)
                errors.Add(FormatDiagnostic(d, sourceDir));
        }

        errors.Sort(StringComparer.Ordinal);

        var references = new SortedDictionary<string, EngineReference>(StringComparer.Ordinal);
        if (errors.Count == 0)
        {
            foreach (SyntaxTree tree in sourceTrees)
            {
                string relative = Relative(sourceDir, tree.FilePath);
                var walker = new ReferenceWalker(output.GetSemanticModel(tree), relative, references);
                walker.Walk(tree.GetRoot());
            }
        }

        return new EngineReferenceInventory(output, errors, references, sourceTrees.Count);
    }

    /// <summary>
    /// <c>GameServer/**/*.cs</c>, without anything under a <c>bin</c> or <c>obj</c>
    /// directory, in ordinal order of the relative path.
    /// </summary>
    public static IEnumerable<string> SourceFiles(string sourceDir)
    {
        return Directory.EnumerateFiles(sourceDir, "*.cs", SearchOption.AllDirectories)
            .Where(p =>
            {
                string[] parts = Relative(sourceDir, p).Split('/');
                return !parts.Take(parts.Length - 1).Any(d =>
                    d.Equals("bin", StringComparison.OrdinalIgnoreCase)
                    || d.Equals("obj", StringComparison.OrdinalIgnoreCase));
            })
            .OrderBy(p => Relative(sourceDir, p), StringComparer.Ordinal)
            .ToList();
    }

    private static string Relative(string root, string path) =>
        Path.GetRelativePath(root, path).Replace('\\', '/');

    /// <summary>
    /// The symbols the SDK defines for a net10.0 build that are not configuration
    /// specific (DEBUG/RELEASE are left out: the inventory must not depend on the
    /// configuration the tests were built in; GameServer has no such #if today).
    /// </summary>
    private static IEnumerable<string> PreprocessorSymbols()
    {
        var symbols = new List<string> { "TRACE", "NET", "NETCOREAPP", "NET10_0" };
        for (int v = 5; v <= 10; v++) symbols.Add("NET" + v + "_0_OR_GREATER");
        symbols.Add("NETCOREAPP3_1_OR_GREATER");
        symbols.Add("NETCOREAPP3_0_OR_GREATER");
        symbols.Add("NETCOREAPP2_0_OR_GREATER");
        symbols.Add("NETCOREAPP1_0_OR_GREATER");
        return symbols;
    }

    /// <summary>
    /// The global usings the SDK writes for GameServer: the Microsoft.NET.Sdk implicit
    /// set (ImplicitUsings=enable) plus every <c>&lt;Using Include&gt;</c> item of the
    /// csproj, with its alias when it has one.
    /// </summary>
    private static string GlobalUsingsSource(string csprojPath)
    {
        var lines = new List<string>
        {
            "global using global::System;",
            "global using global::System.Collections.Generic;",
            "global using global::System.IO;",
            "global using global::System.Linq;",
            "global using global::System.Net.Http;",
            "global using global::System.Threading;",
            "global using global::System.Threading.Tasks;",
        };

        XDocument project = XDocument.Load(csprojPath);
        foreach (XElement use in project.Descendants().Where(e => e.Name.LocalName == "Using"))
        {
            string? include = (string?)use.Attribute("Include");
            if (string.IsNullOrWhiteSpace(include)) continue;
            string? alias = (string?)use.Attribute("Alias");
            bool isStatic = string.Equals((string?)use.Attribute("Static"), "true", StringComparison.OrdinalIgnoreCase);
            if (!string.IsNullOrWhiteSpace(alias))
                lines.Add("global using " + alias + " = global::" + include + ";");
            else
                lines.Add("global using " + (isStatic ? "static " : "") + "global::" + include + ";");
        }

        return string.Join("\n", lines) + "\n";
    }

    // ── References and generators ────────────────────────────────────────────

    /// <summary>
    /// The compile references: the transitive closure of the assemblies the compiled
    /// <c>GameServer.dll</c> references, each resolved by simple name through the test
    /// host's trusted platform assemblies (framework plus NuGet packages, already
    /// de-duplicated by the host). GameServer itself is excluded: it is the thing
    /// being compiled.
    /// </summary>
    private static List<MetadataReference> CompileReferences()
    {
        string tpa = AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string ?? "";
        var byName = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (string path in tpa.Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries))
            byName.TryAdd(Path.GetFileNameWithoutExtension(path), path);

        string gameServerDll = Path.Combine(AppContext.BaseDirectory, "GameServer.dll");
        if (!File.Exists(gameServerDll))
            throw new FileNotFoundException("GameServer.dll not found next to the test assembly", gameServerDll);

        var resolved = new SortedDictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        var queue = new Queue<string>(AssemblyReferenceNames(gameServerDll));
        while (queue.Count > 0)
        {
            string name = queue.Dequeue();
            if (name.Equals("GameServer", StringComparison.OrdinalIgnoreCase) || resolved.ContainsKey(name)) continue;
            if (!byName.TryGetValue(name, out string? path)) continue; // unresolved: surfaces as a compile error if it matters
            resolved[name] = path;
            foreach (string next in AssemblyReferenceNames(path))
                queue.Enqueue(next);
        }

        return resolved.Values.Select(p => (MetadataReference)MetadataReference.CreateFromFile(p)).ToList();
    }

    private static IEnumerable<string> AssemblyReferenceNames(string assemblyPath)
    {
        using var stream = File.OpenRead(assemblyPath);
        using var pe = new PEReader(stream);
        if (!pe.HasMetadata) return Array.Empty<string>();
        MetadataReader reader = pe.GetMetadataReader();
        return reader.AssemblyReferences
            .Select(h => reader.GetString(reader.GetAssemblyReference(h).Name))
            .ToList();
    }

    /// <summary>
    /// The source generators GameServer's build runs and its code depends on:
    /// System.Text.Json (<c>[JsonSerializable]</c> contexts) and LibraryImport
    /// (<c>TickSleeper</c>), loaded from the targeting pack
    /// (<c>packs/Microsoft.NETCore.App.Ref/&lt;runtime major&gt;.*/analyzers/dotnet/cs</c>)
    /// of the dotnet installation running the tests, highest matching version.
    /// </summary>
    private static List<ISourceGenerator> LoadGenerators(List<string> errors)
    {
        var generators = new List<ISourceGenerator>();
        string? analyzers = TargetingPackAnalyzerDir();
        if (analyzers == null)
        {
            errors.Add("generator: Microsoft.NETCore.App.Ref targeting pack for .NET "
                       + Environment.Version.Major + " not found under the dotnet root");
            return generators;
        }

        var loader = new DirectoryLoader();
        foreach (string file in new[]
                 {
                     "System.Text.Json.SourceGeneration.dll",
                     "Microsoft.Interop.SourceGeneration.dll",
                     "Microsoft.Interop.LibraryImportGenerator.dll",
                 })
        {
            string path = Path.Combine(analyzers, file);
            if (!File.Exists(path))
            {
                errors.Add("generator: " + path + " not found");
                continue;
            }

            loader.AddDependencyLocation(path);
        }

        foreach (string file in new[] { "System.Text.Json.SourceGeneration.dll", "Microsoft.Interop.LibraryImportGenerator.dll" })
        {
            string path = Path.Combine(analyzers, file);
            if (!File.Exists(path)) continue;
            var reference = new AnalyzerFileReference(path, loader);
            reference.AnalyzerLoadFailed += (_, e) =>
                errors.Add("generator: " + file + " failed to load: " + e.Message);
            generators.AddRange(reference.GetGenerators(LanguageNames.CSharp));
        }

        return generators;
    }

    private static string? TargetingPackAnalyzerDir()
    {
        // runtime dir = <dotnet root>/shared/Microsoft.NETCore.App/<version>
        string runtimeDir = Path.GetDirectoryName(typeof(object).Assembly.Location) ?? "";
        DirectoryInfo? root = new DirectoryInfo(runtimeDir).Parent?.Parent?.Parent;
        if (root == null) return null;
        string packs = Path.Combine(root.FullName, "packs", "Microsoft.NETCore.App.Ref");
        if (!Directory.Exists(packs)) return null;

        int major = Environment.Version.Major;
        return Directory.EnumerateDirectories(packs)
            .Select(d => (dir: d, ok: Version.TryParse(Path.GetFileName(d).Split('-')[0], out Version? v), v))
            .Where(x => x.ok && x.v!.Major == major)
            .OrderByDescending(x => x.v)
            .Select(x => Path.Combine(x.dir, "analyzers", "dotnet", "cs"))
            .FirstOrDefault(Directory.Exists);
    }

    /// <summary>Loads analyzer assemblies from disk into the default load context.</summary>
    private sealed class DirectoryLoader : IAnalyzerAssemblyLoader
    {
        private readonly Dictionary<string, string> _byName = new(StringComparer.OrdinalIgnoreCase);

        public DirectoryLoader()
        {
            System.Runtime.Loader.AssemblyLoadContext.Default.Resolving += (_, name) =>
                name.Name != null && _byName.TryGetValue(name.Name, out string? path) ? Assembly.LoadFrom(path) : null;
        }

        public void AddDependencyLocation(string fullPath) =>
            _byName[Path.GetFileNameWithoutExtension(fullPath)] = fullPath;

        public Assembly LoadFromPath(string fullPath)
        {
            AddDependencyLocation(fullPath);
            return Assembly.LoadFrom(fullPath);
        }
    }

    private static string FormatDiagnostic(Diagnostic d, string sourceDir)
    {
        FileLinePositionSpan span = d.Location.GetLineSpan();
        string where = string.IsNullOrEmpty(span.Path)
            ? "<no location>"
            : Relative(sourceDir, span.Path) + "(" + (span.StartLinePosition.Line + 1) + ")";
        return where + ": " + d.Id + ": " + d.GetMessage(System.Globalization.CultureInfo.InvariantCulture);
    }

    // ── Symbol walk ──────────────────────────────────────────────────────────

    /// <summary>True when <paramref name="symbol"/> is declared in Shared.GameLogic.</summary>
    public static bool IsSgl(ISymbol? symbol) =>
        symbol?.ContainingAssembly?.Name == SglAssemblyName;

    private sealed class ReferenceWalker
    {
        private readonly SemanticModel _model;
        private readonly string _file;
        private readonly SortedDictionary<string, EngineReference> _references;

        public ReferenceWalker(SemanticModel model, string file, SortedDictionary<string, EngineReference> references)
        {
            _model = model;
            _file = file;
            _references = references;
        }

        public void Walk(SyntaxNode root)
        {
            // DescendantNodes does not enter trivia, so XML doc crefs are skipped.
            foreach (SyntaxNode node in root.DescendantNodesAndSelf())
            {
                SymbolInfo info = _model.GetSymbolInfo(node);
                AddSymbol(info.Symbol);
                foreach (ISymbol candidate in info.CandidateSymbols) AddSymbol(candidate);

                if (node is ExpressionSyntax expression)
                {
                    TypeInfo type = _model.GetTypeInfo(expression);
                    AddType(type.Type);
                    AddType(type.ConvertedType);
                    Conversion conversion = _model.GetConversion(expression);
                    if (conversion.IsUserDefined) AddSymbol(conversion.MethodSymbol);
                }

                switch (node)
                {
                    case CommonForEachStatementSyntax forEach:
                        ForEachStatementInfo fe = _model.GetForEachStatementInfo(forEach);
                        AddSymbol(fe.GetEnumeratorMethod);
                        AddSymbol(fe.MoveNextMethod);
                        AddSymbol(fe.CurrentProperty);
                        AddSymbol(fe.DisposeMethod);
                        AddType(fe.ElementType);
                        if (forEach is ForEachVariableStatementSyntax forEachVariable)
                            AddDeconstruction(_model.GetDeconstructionInfo(forEachVariable));
                        break;
                    case AssignmentExpressionSyntax assignment
                        when assignment.Left is TupleExpressionSyntax or DeclarationExpressionSyntax:
                        AddDeconstruction(_model.GetDeconstructionInfo(assignment));
                        break;
                }

                ISymbol? declared = _model.GetDeclaredSymbol(node);
                if (declared != null) AddDeclared(declared);
            }
        }

        private void AddDeconstruction(DeconstructionInfo info)
        {
            AddSymbol(info.Method);
            foreach (DeconstructionInfo nested in info.Nested) AddDeconstruction(nested);
        }

        /// <summary>
        /// Types that a declaration carries without naming them in syntax the walker
        /// binds on its own (overridden or implemented SGL members are the case that
        /// matters: an override names no SGL symbol in its own syntax).
        /// </summary>
        private void AddDeclared(ISymbol declared)
        {
            switch (declared)
            {
                case IMethodSymbol m:
                    AddSymbol(m.OverriddenMethod);
                    foreach (IMethodSymbol i in m.ExplicitInterfaceImplementations) AddSymbol(i);
                    break;
                case IPropertySymbol p:
                    AddSymbol(p.OverriddenProperty);
                    foreach (IPropertySymbol i in p.ExplicitInterfaceImplementations) AddSymbol(i);
                    break;
                case INamedTypeSymbol t:
                    AddType(t.BaseType);
                    foreach (INamedTypeSymbol i in t.Interfaces) AddType(i);
                    if (IsSglInterfaceImplementer(t))
                    {
                        foreach (INamedTypeSymbol i in t.AllInterfaces.Where(IsSgl))
                        foreach (ISymbol member in i.GetMembers())
                        {
                            if (t.FindImplementationForInterfaceMember(member) != null) AddSymbol(member);
                        }
                    }

                    break;
            }
        }

        private static bool IsSglInterfaceImplementer(INamedTypeSymbol t) => t.AllInterfaces.Any(IsSgl);

        private void AddType(ITypeSymbol? type)
        {
            switch (type)
            {
                case null:
                    return;
                case IArrayTypeSymbol array:
                    AddType(array.ElementType);
                    return;
                case IPointerTypeSymbol pointer:
                    AddType(pointer.PointedAtType);
                    return;
                case INamedTypeSymbol named:
                    foreach (ITypeSymbol argument in named.TypeArguments) AddType(argument);
                    if (IsSgl(named)) AddSymbol(named);
                    return;
            }
        }

        private void AddSymbol(ISymbol? symbol)
        {
            switch (symbol)
            {
                case null:
                    return;
                case ITypeSymbol type when symbol is not INamedTypeSymbol:
                    AddType(type);
                    return;
                case IParameterSymbol parameter:
                    // A named argument binds to a parameter: the dependency is the method.
                    AddSymbol(parameter.ContainingSymbol);
                    return;
                case IMethodSymbol method:
                    foreach (ITypeSymbol argument in method.TypeArguments) AddType(argument);
                    method = method.ReducedFrom ?? method;
                    method = method.OriginalDefinition;
                    if (method.AssociatedSymbol is IPropertySymbol or IEventSymbol)
                    {
                        AddSymbol(method.AssociatedSymbol);
                        return;
                    }

                    symbol = method;
                    break;
            }

            symbol = symbol.OriginalDefinition;
            if (!IsSgl(symbol)) return;

            // The containing types are part of the dependency (Ns.Outer.Inner.Member).
            for (INamedTypeSymbol? t = symbol.ContainingType; t != null; t = t.ContainingType)
                Record(t.OriginalDefinition);

            Record(symbol);
        }

        private void Record(ISymbol symbol)
        {
            string? signature = SglSignature.Format(symbol);
            if (signature == null)
            {
                // Not a contract member on its own (implicit default constructor,
                // accessor, delegate Invoke): its containing type was recorded.
                return;
            }

            if (!_references.TryGetValue(signature, out EngineReference? reference))
            {
                string ns = NamespaceOf(symbol);
                reference = new EngineReference(signature, ns, symbol);
                _references[signature] = reference;
            }

            reference.Files.Add(_file);
        }
    }

    /// <summary>The namespace that declares <paramref name="symbol"/> (or its outermost containing type).</summary>
    public static string NamespaceOf(ISymbol symbol)
    {
        INamespaceSymbol? ns = symbol as INamespaceSymbol ?? symbol.ContainingNamespace;
        return ns == null || ns.IsGlobalNamespace ? "<global>" : ns.ToDisplayString();
    }
}
