using System.Globalization;
using System.Text;
using System.Text.RegularExpressions;
using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;
using Microsoft.CodeAnalysis.CSharp.Syntax;
using static Microsoft.CodeAnalysis.CSharp.SyntaxFactory;

namespace GameServer.Tests.Contract;

/// <summary>The outcome of one stub proof run: the report text, the headline numbers and the error lines.</summary>
internal sealed class StubProofResult
{
    public StubProofResult(
        string report,
        IReadOnlyList<string> stubErrorLines,
        IReadOnlyList<string> engineErrorLines,
        IReadOnlyList<string> absentReferenceLines,
        int totalReferences)
    {
        Report = report;
        StubErrorLines = stubErrorLines;
        EngineErrorLines = engineErrorLines;
        AbsentReferenceLines = absentReferenceLines;
        TotalReferences = totalReferences;
    }

    /// <summary>The full text of <c>stub-proof.txt</c> (LF line endings).</summary>
    public string Report { get; }

    /// <summary>
    /// Every error of compiling the stubbed Shared.GameLogic on its own, one line each
    /// (<c>file(line): id: message</c>, path relative to <c>Shared.GameLogic/</c>), sorted.
    /// </summary>
    public IReadOnlyList<string> StubErrorLines { get; }

    /// <summary>
    /// Every error of compiling the GameServer sources against the stub, one line each
    /// (<c>file(line): id: message</c>, path relative to <c>GameServer/</c>), sorted.
    /// </summary>
    public IReadOnlyList<string> EngineErrorLines { get; }

    /// <summary>
    /// The signature line of every engine-referenced SGL type or member that the stub does
    /// not contain, prefixed with its class from <c>classification.tsv</c>, sorted.
    /// </summary>
    public IReadOnlyList<string> AbsentReferenceLines { get; }

    /// <summary>Error count of compiling the stubbed Shared.GameLogic on its own.</summary>
    public int StubErrors => StubErrorLines.Count;

    /// <summary>Error count of compiling the GameServer sources against the stub.</summary>
    public int EngineErrors => EngineErrorLines.Count;

    /// <summary>Engine-referenced SGL members that the stub does not contain.</summary>
    public int AbsentReferences => AbsentReferenceLines.Count;

    /// <summary>Engine-referenced SGL types and members in total.</summary>
    public int TotalReferences { get; }

    /// <summary>
    /// True when the stub, and the engine against it, compiled with zero errors. This is
    /// what <see cref="StubProofGateTests"/> asserts on every test run.
    /// </summary>
    public bool Feasible => StubErrors == 0 && EngineErrors == 0;
}

/// <summary>
/// The stub proof: does the game server engine still compile against a
/// Shared.GameLogic (SGL) that keeps only the class (a) members of the contract
/// baseline, with every kept body replaced by <c>throw null</c>?
///
/// <para><b>Why.</b> The contract baseline says which SGL members the engine depends
/// on. If that list is the whole story, an SGL reduced to exactly those members
/// (signatures intact, behaviour gone) must still build the engine. Members the engine
/// references that are not in the baseline (class (b) rule implementations and
/// class (c) unclear ones) are the places where the engine reaches into SGL rules
/// directly; they are what blocks a class-(a)-only SGL, and the report names them.</para>
///
/// <para><b>How.</b> Everything happens in memory; nothing under <c>Shared.GameLogic/</c>
/// or <c>GameServer/</c> is written.</para>
/// <list type="number">
/// <item>The real <c>Shared.GameLogic/**/*.cs</c> sources are parsed (C# 9, as the
/// project pins) and compiled once so their declarations bind to symbols; a declaration
/// is kept when its <see cref="SglSignature"/> line is in the baseline.</item>
/// <item>What C# needs around the kept members is added: the containing types, every SGL
/// type that a kept signature or base list names (an empty shell: only its baseline
/// members remain and its base list is dropped), the members a kept type needs to
/// implement its interfaces and abstract overrides, and every field of a kept enum.</item>
/// <item>A syntax rewrite drops everything else and gives every kept method, constructor,
/// operator, accessor and event accessor the body <c>{ throw null; }</c>. Constants keep
/// their value (as a literal), other field and property initializers go, and parameter
/// defaults become literals.</item>
/// <item>The stub is compiled, then the engine compilation of <see cref="EngineReferenceInventory"/>
/// (same sources, generators, usings and references) is compiled again with its
/// Shared.GameLogic reference swapped for the stub.</item>
/// </list>
/// </summary>
internal static class StubProof
{
    /// <summary>
    /// Environment variable that makes <see cref="StubProofTests"/> rewrite the report. The
    /// proof itself runs on every test run (<see cref="StubProofGateTests"/>); only the
    /// report file is opt-in.
    /// </summary>
    public const string EnvVar = "SGL_STUB_PROOF";

    /// <summary>Repository-relative path of the report.</summary>
    public const string ReportDisplayPath =
        "backend/gameserver-dotnet/" + ContractPaths.ContractFolderName + "/" + ReportFileName;

    public const string ReportFileName = "stub-proof.txt";

    /// <summary>Absolute path of the report.</summary>
    public static string ReportPath => Path.Combine(ContractPaths.ModuleRoot, ContractPaths.ContractFolderName, ReportFileName);

    /// <summary>The command that regenerates the report.</summary>
    public const string RunCommand =
        EnvVar + "=1 dotnet test --filter \"FullyQualifiedName~GameServer.Tests.Contract.StubProofTests\"";

    private const int MaxGroups = 80;
    private const int MaxSamples = 3;

    private static readonly Lazy<StubProofResult> Cached = new(Compute, LazyThreadSafetyMode.ExecutionAndPublication);

    /// <summary>
    /// The stub proof result. Computed once per test run (the stub and the engine against
    /// it are each compiled once) and shared by the gate and the report test.
    /// </summary>
    public static StubProofResult Run() => Cached.Value;

    private static StubProofResult Compute()
    {
        EngineReferenceInventory inventory = EngineReferenceInventory.Current;
        if (inventory.CompilationErrors.Count != 0)
            throw new InvalidOperationException(
                "The GameServer compilation has " + inventory.CompilationErrors.Count
                + " error(s); the stub proof needs a compiling engine as its control.");

        HashSet<string> baseline = ContractCompat.ParseBaseline(File.ReadAllText(ContractPaths.BaselinePath))
            .ToHashSet(StringComparer.Ordinal);

        // References for SGL itself: everything the engine compilation references except SGL.
        List<MetadataReference> sglRefs = inventory.Compilation.References.Where(r => !IsSglReference(r)).ToList();

        var parseOptions = new CSharpParseOptions(LanguageVersion.CSharp9, DocumentationMode.None, SourceCodeKind.Regular,
            new[] { "TRACE", "NET", "NETCOREAPP", "NET10_0" });
        string sglDir = Path.Combine(ContractPaths.ModuleRoot, "Shared.GameLogic");
        var realTrees = new List<SyntaxTree>();
        foreach (string path in SglSourceFiles(sglDir))
            realTrees.Add(CSharpSyntaxTree.ParseText(File.ReadAllText(path), parseOptions, path));

        var options = new CSharpCompilationOptions(
            OutputKind.DynamicallyLinkedLibrary,
            nullableContextOptions: NullableContextOptions.Enable,
            allowUnsafe: false,
            deterministic: true);

        CSharpCompilation real = CSharpCompilation.Create(EngineReferenceInventory.SglAssemblyName, realTrees, sglRefs, options);
        List<string> realErrors = ErrorLines(real.GetDiagnostics(), sglDir);

        // 1. Which declarations does the baseline keep (plus the class (g) generated identity)?
        ContractClassification classification = ContractClassification.Load();
        var plan = new StubPlan(real, baseline, classification);

        // 2. Rewrite and compile the stub.
        var stubTrees = new List<SyntaxTree>();
        foreach (SyntaxTree tree in realTrees)
        {
            var stubber = new Stubber(real.GetSemanticModel(tree), plan);
            var root = (CompilationUnitSyntax)tree.GetRoot();
            stubTrees.Add(CSharpSyntaxTree.Create(stubber.Rewrite(root), parseOptions, tree.FilePath));
        }

        CSharpCompilation stub = CSharpCompilation.Create(EngineReferenceInventory.SglAssemblyName, stubTrees, sglRefs, options);
        List<Diagnostic> stubDiagnostics = stub.GetDiagnostics().Where(d => d.Severity == DiagnosticSeverity.Error).ToList();

        // 3. Compile the engine against the stub instead of the real SGL.
        MetadataReference realRef = inventory.Compilation.References.First(IsSglReference);
        CSharpCompilation engine = inventory.Compilation
            .RemoveReferences(realRef)
            .AddReferences(stub.ToMetadataReference());
        List<Diagnostic> engineDiagnostics = engine.GetDiagnostics().Where(d => d.Severity == DiagnosticSeverity.Error).ToList();

        string report = BuildReport(inventory, plan, realTrees.Count, realErrors, stubDiagnostics, engineDiagnostics, sglDir);
        List<string> absent = inventory.References.Keys
            .Where(s => !plan.PresentSignatures.Contains(s))
            .OrderBy(s => s, StringComparer.Ordinal)
            .Select(s => "[" + (classification.Match(s)?.Class.ToString() ?? "?") + "] " + s)
            .ToList();
        return new StubProofResult(
            report,
            ErrorLines(stubDiagnostics, sglDir),
            ErrorLines(engineDiagnostics, EngineReferenceInventory.GameServerSourceDir),
            absent,
            inventory.References.Count);
    }

    /// <summary>
    /// Stubs one in-memory source file the way <see cref="Run"/> stubs Shared.GameLogic, with
    /// every externally visible declaration of that source as the baseline (so non-visible
    /// members are the ones the stub keeps only as placeholders), and compiles the stub.
    /// For tests of the rewrite itself; returns the stub text and its compile error lines.
    /// </summary>
    internal static (string StubText, IReadOnlyList<string> Errors) StubSource(string source)
    {
        List<MetadataReference> sglRefs = EngineReferenceInventory.Current.Compilation.References
            .Where(r => !IsSglReference(r)).ToList();
        var parseOptions = new CSharpParseOptions(LanguageVersion.CSharp9, DocumentationMode.None, SourceCodeKind.Regular);
        var options = new CSharpCompilationOptions(
            OutputKind.DynamicallyLinkedLibrary, nullableContextOptions: NullableContextOptions.Enable, deterministic: true);

        SyntaxTree tree = CSharpSyntaxTree.ParseText(source, parseOptions, "Sample.cs");
        CSharpCompilation real = CSharpCompilation.Create("StubSourceSample", new[] { tree }, sglRefs, options);
        SemanticModel model = real.GetSemanticModel(tree);
        var baseline = new HashSet<string>(StringComparer.Ordinal);
        foreach (SyntaxNode node in tree.GetRoot().DescendantNodes())
        {
            ISymbol? symbol = StubPlan.DeclaredSymbol(model, node);
            string? signature = symbol == null ? null : SglSignature.Format(symbol);
            if (signature != null) baseline.Add(signature);
        }

        var plan = new StubPlan(real, baseline, ContractClassification.Load());
        SyntaxNode stubRoot = new Stubber(model, plan).Rewrite((CompilationUnitSyntax)tree.GetRoot());
        SyntaxTree stubTree = CSharpSyntaxTree.Create((CSharpSyntaxNode)stubRoot, parseOptions, "Sample.cs");
        CSharpCompilation stub = CSharpCompilation.Create("StubSourceSample", new[] { stubTree }, sglRefs, options);
        List<string> errors = stub.GetDiagnostics()
            .Where(d => d.Severity == DiagnosticSeverity.Error)
            .Select(d => d.Id + ": " + d.GetMessage(CultureInfo.InvariantCulture))
            .ToList();
        return (stubTree.GetRoot().ToFullString(), errors);
    }

    private static bool IsSglReference(MetadataReference reference) =>
        reference is PortableExecutableReference pe
        && string.Equals(Path.GetFileNameWithoutExtension(pe.FilePath), EngineReferenceInventory.SglAssemblyName,
            StringComparison.OrdinalIgnoreCase);

    /// <summary><c>Shared.GameLogic/**/*.cs</c> minus bin and obj: the SDK's default compile items.</summary>
    private static IEnumerable<string> SglSourceFiles(string sglDir) =>
        EngineReferenceInventory.SourceFiles(sglDir);

    // ── Plan: which symbols the stub keeps ───────────────────────────────────

    /// <summary>
    /// The kept declarations: baseline members and types, the class (g) tool-generated
    /// declarations, plus the closure C# needs around them. Pure function of the SGL
    /// compilation, the baseline and the classification.
    /// </summary>
    private sealed class StubPlan
    {
        private readonly CSharpCompilation _real;

        public StubPlan(CSharpCompilation real, HashSet<string> baseline, ContractClassification classification)
        {
            _real = real;
            Baseline = baseline;

            foreach (SyntaxTree tree in real.SyntaxTrees)
            {
                SemanticModel model = real.GetSemanticModel(tree);
                foreach (SyntaxNode node in tree.GetRoot().DescendantNodes())
                {
                    ISymbol? symbol = DeclaredSymbol(model, node);
                    if (symbol == null) continue;
                    string? signature = SglSignature.Format(symbol);
                    if (signature == null) continue;
                    if (!baseline.Contains(signature))
                    {
                        // Class (g): tool-generated build identity (SglIdentity). Every SGL has
                        // it (tools/sgl-identity writes it), its values change with every source
                        // edit, so it is kept verbatim rather than listed in the baseline. An SGL
                        // without it has no such declaration, and the engine fails to compile.
                        if (classification.Match(signature)?.Class != 'g') continue;
                        Generated.Add(signature);
                    }
                    else
                    {
                        MatchedBaseline.Add(signature);
                    }

                    if (symbol is INamedTypeSymbol type) BaselineTypes.Add(type.OriginalDefinition);
                    else Members.Add(symbol.OriginalDefinition);
                }
            }

            AddObligations();
            AddClosure();

            // A struct has an implicit public parameterless constructor in metadata but no
            // declaration in source; the stub struct has it too, so it is present.
            foreach (string line in baseline.Except(MatchedBaseline, StringComparer.Ordinal))
            {
                if (line.StartsWith("ctor ", StringComparison.Ordinal) && line.EndsWith("() : public", StringComparison.Ordinal))
                {
                    ImplicitDefaultConstructors.Add(line);
                    PresentSignatures.Add(line);
                }
            }

            foreach (ISymbol member in Members)
            {
                string? s = SglSignature.Format(member);
                if (s != null) PresentSignatures.Add(s);
            }

            foreach (INamedTypeSymbol type in Types)
            {
                string? s = SglSignature.Format(type);
                if (s != null) PresentSignatures.Add(s);
            }
        }

        public HashSet<string> Baseline { get; }

        /// <summary>
        /// Signature lines of the kept class (g) tool-generated declarations (SglIdentity):
        /// kept whole, const values included, never in the baseline.
        /// </summary>
        public SortedSet<string> Generated { get; } = new(StringComparer.Ordinal);

        /// <summary>Baseline lines that matched a declaration in the SGL sources.</summary>
        public SortedSet<string> MatchedBaseline { get; } = new(StringComparer.Ordinal);

        /// <summary>Types whose own signature line is in the baseline.</summary>
        public HashSet<INamedTypeSymbol> BaselineTypes { get; } = new(SymbolEqualityComparer.Default);

        /// <summary>Kept non-type members: baseline members plus interface and abstract-override obligations.</summary>
        public HashSet<ISymbol> Members { get; } = new(SymbolEqualityComparer.Default);

        /// <summary>Every kept type: baseline types plus shells.</summary>
        public HashSet<INamedTypeSymbol> Types { get; } = new(SymbolEqualityComparer.Default);

        /// <summary>Signature lines of every kept symbol (baseline and closure).</summary>
        public HashSet<string> PresentSignatures { get; } = new(StringComparer.Ordinal);

        /// <summary>Baseline constructor lines with no source declaration: implicit struct default constructors.</summary>
        public SortedSet<string> ImplicitDefaultConstructors { get; } = new(StringComparer.Ordinal);

        /// <summary>Members kept only because a kept type implements an interface or overrides an abstract member.</summary>
        public int ObligationMembers { get; private set; }

        /// <summary>Types that already got their one parameterless placeholder for a non-visible parameterized constructor.</summary>
        public HashSet<INamedTypeSymbol> PlaceholderTypes { get; } = new(SymbolEqualityComparer.Default);

        public bool IsShell(INamedTypeSymbol type) => !BaselineTypes.Contains(type);

        public static ISymbol? DeclaredSymbol(SemanticModel model, SyntaxNode node) => node switch
        {
            BaseTypeDeclarationSyntax or DelegateDeclarationSyntax or MethodDeclarationSyntax
                or ConstructorDeclarationSyntax or OperatorDeclarationSyntax or ConversionOperatorDeclarationSyntax
                or PropertyDeclarationSyntax or IndexerDeclarationSyntax or EventDeclarationSyntax
                or EnumMemberDeclarationSyntax => model.GetDeclaredSymbol(node),
            VariableDeclaratorSyntax v when v.Parent?.Parent is FieldDeclarationSyntax or EventFieldDeclarationSyntax
                => model.GetDeclaredSymbol(v),
            _ => null,
        };

        public bool IsSglSource(ISymbol? symbol) =>
            symbol != null
            && SymbolEqualityComparer.Default.Equals(symbol.ContainingAssembly, _real.Assembly)
            && symbol.DeclaringSyntaxReferences.Length > 0;

        /// <summary>
        /// A kept type must still satisfy the interfaces it lists and the abstract
        /// members of its base class, or the stub would not compile for a reason that has
        /// nothing to do with the engine: keep those implementing members too.
        /// </summary>
        private void AddObligations()
        {
            foreach (INamedTypeSymbol type in BaselineTypes.ToList())
            {
                foreach (INamedTypeSymbol iface in type.AllInterfaces)
                foreach (ISymbol interfaceMember in iface.GetMembers())
                {
                    if (interfaceMember is IMethodSymbol { AssociatedSymbol: not null }) continue; // folded into its property or event
                    ISymbol? impl = type.FindImplementationForInterfaceMember(interfaceMember);
                    if (impl == null || impl is IMethodSymbol { AssociatedSymbol: not null }) continue;
                    if (!SymbolEqualityComparer.Default.Equals(impl.ContainingType, type)) continue;
                    if (!IsSglSource(impl)) continue;
                    if (Members.Add(impl.OriginalDefinition)) ObligationMembers++;
                }

                foreach (ISymbol member in type.GetMembers())
                {
                    ISymbol? overridden = member switch
                    {
                        IMethodSymbol m => m.OverriddenMethod,
                        IPropertySymbol p => p.OverriddenProperty,
                        IEventSymbol e => e.OverriddenEvent,
                        _ => null,
                    };
                    if (overridden is { IsAbstract: true } && IsSglSource(member) && member is not IMethodSymbol { AssociatedSymbol: not null })
                    {
                        if (Members.Add(member.OriginalDefinition)) ObligationMembers++;
                    }
                }
            }
        }

        /// <summary>
        /// The types a kept declaration names: its containing types and every SGL type in
        /// its signature, base list, constraints and (for a delegate) its Invoke signature.
        /// </summary>
        private void AddClosure()
        {
            var queue = new Queue<ISymbol>();
            foreach (INamedTypeSymbol t in BaselineTypes) AddType(t, queue);
            foreach (ISymbol m in Members.ToList())
            {
                AddType(m.ContainingType, queue);
                queue.Enqueue(m);
            }

            while (queue.Count > 0)
            {
                switch (queue.Dequeue())
                {
                    case IFieldSymbol f:
                        AddType(f.Type, queue);
                        break;
                    case IPropertySymbol p:
                        AddType(p.Type, queue);
                        foreach (IParameterSymbol parameter in p.Parameters) AddType(parameter.Type, queue);
                        break;
                    case IMethodSymbol m:
                        AddType(m.ReturnType, queue);
                        foreach (IParameterSymbol parameter in m.Parameters) AddType(parameter.Type, queue);
                        AddConstraints(m.TypeParameters, queue);
                        break;
                    case IEventSymbol e:
                        AddType(e.Type, queue);
                        break;
                    case INamedTypeSymbol t:
                        if (BaselineTypes.Contains(t) || t.TypeKind == TypeKind.Delegate)
                        {
                            AddType(t.BaseType, queue);
                            foreach (INamedTypeSymbol i in t.Interfaces) AddType(i, queue);
                            AddConstraints(t.TypeParameters, queue);
                        }

                        if (t.DelegateInvokeMethod is { } invoke) queue.Enqueue(invoke);
                        break;
                }
            }
        }

        private void AddConstraints(IEnumerable<ITypeParameterSymbol> parameters, Queue<ISymbol> queue)
        {
            foreach (ITypeParameterSymbol tp in parameters)
            foreach (ITypeSymbol constraint in tp.ConstraintTypes)
                AddType(constraint, queue);
        }

        private void AddType(ITypeSymbol? type, Queue<ISymbol> queue)
        {
            switch (type)
            {
                case null:
                    return;
                case IArrayTypeSymbol array:
                    AddType(array.ElementType, queue);
                    return;
                case IPointerTypeSymbol pointer:
                    AddType(pointer.PointedAtType, queue);
                    return;
                case INamedTypeSymbol named:
                    foreach (ITypeSymbol argument in named.TypeArguments) AddType(argument, queue);
                    INamedTypeSymbol definition = named.OriginalDefinition;
                    if (!IsSglSource(definition)) return;
                    for (INamedTypeSymbol? t = definition; t != null; t = t.ContainingType)
                    {
                        if (Types.Add(t)) queue.Enqueue(t);
                    }

                    return;
            }
        }
    }

    // ── Rewrite ──────────────────────────────────────────────────────────────

    private sealed class Stubber
    {
        private readonly SemanticModel _model;
        private readonly StubPlan _plan;

        public Stubber(SemanticModel model, StubPlan plan)
        {
            _model = model;
            _plan = plan;
        }

        public CompilationUnitSyntax Rewrite(CompilationUnitSyntax root) =>
            root.WithMembers(List(TransformMembers(root.Members)));

        private IEnumerable<MemberDeclarationSyntax> TransformMembers(SyntaxList<MemberDeclarationSyntax> members)
        {
            foreach (MemberDeclarationSyntax member in members)
            {
                MemberDeclarationSyntax? transformed = Transform(member);
                if (transformed != null) yield return transformed;
            }
        }

        private bool Kept(SyntaxNode node)
        {
            ISymbol? symbol = _model.GetDeclaredSymbol(node);
            return symbol != null && _plan.Members.Contains(symbol.OriginalDefinition);
        }

        private MemberDeclarationSyntax? Transform(MemberDeclarationSyntax member)
        {
            switch (member)
            {
                case NamespaceDeclarationSyntax ns:
                    return ns.WithMembers(List(TransformMembers(ns.Members)));

                case DelegateDeclarationSyntax d:
                    return _model.GetDeclaredSymbol(d) is INamedTypeSymbol dt && _plan.Types.Contains(dt.OriginalDefinition)
                        ? d.WithParameterList(FixParameters(d.ParameterList))
                        : null;

                case EnumDeclarationSyntax e:
                    return _model.GetDeclaredSymbol(e) is INamedTypeSymbol et && _plan.Types.Contains(et.OriginalDefinition) ? e : null;

                case TypeDeclarationSyntax t:
                {
                    if (_model.GetDeclaredSymbol(t) is not INamedTypeSymbol symbol || !_plan.Types.Contains(symbol.OriginalDefinition))
                        return null;
                    TypeDeclarationSyntax result = t.WithMembers(List(TransformMembers(t.Members)));
                    // A shell keeps only the baseline members it is named for; a base list would
                    // demand members it no longer has.
                    if (_plan.IsShell(symbol.OriginalDefinition)) result = result.WithBaseList(null);
                    return result;
                }

                case FieldDeclarationSyntax f:
                {
                    var variables = new List<VariableDeclaratorSyntax>();
                    foreach (VariableDeclaratorSyntax v in f.Declaration.Variables)
                    {
                        if (_model.GetDeclaredSymbol(v) is not IFieldSymbol field || !_plan.Members.Contains(field.OriginalDefinition)) continue;
                        variables.Add(field.IsConst ? v.WithInitializer(ConstInitializer(field, v)) : v.WithInitializer(null));
                    }

                    return variables.Count == 0
                        ? null
                        : f.WithDeclaration(f.Declaration.WithVariables(SeparatedList(variables)));
                }

                case EventFieldDeclarationSyntax ef:
                {
                    var variables = new List<VariableDeclaratorSyntax>();
                    foreach (VariableDeclaratorSyntax v in ef.Declaration.Variables)
                    {
                        if (_model.GetDeclaredSymbol(v) is IEventSymbol ev && _plan.Members.Contains(ev.OriginalDefinition))
                            variables.Add(v.WithInitializer(null));
                    }

                    return variables.Count == 0
                        ? null
                        : ef.WithDeclaration(ef.Declaration.WithVariables(SeparatedList(variables)));
                }

                case MethodDeclarationSyntax m:
                {
                    if (!Kept(m)) return null;
                    MethodDeclarationSyntax result = m.WithParameterList(FixParameters(m.ParameterList));
                    if (m.Body == null && m.ExpressionBody == null) return result;
                    return result
                        .WithModifiers(WithoutAsync(m.Modifiers))
                        .WithExpressionBody(null)
                        .WithBody(ThrowBlock())
                        .WithSemicolonToken(default);
                }

                case ConstructorDeclarationSyntax c:
                {
                    ISymbol? symbol = _model.GetDeclaredSymbol(c);
                    if (symbol is not IMethodSymbol ctor) return null;
                    bool baselineCtor = _plan.Members.Contains(ctor.OriginalDefinition);
                    // A non-visible constructor is not contract, but dropping it would
                    // hand the type a public default constructor.
                    bool placeholder = !baselineCtor && !ctor.IsStatic && !SglSignature.IsExternallyVisible(ctor)
                                       && _plan.BaselineTypes.Contains(ctor.ContainingType.OriginalDefinition);
                    if (!baselineCtor && !placeholder) return null;
                    if (placeholder && ctor.Parameters.Length > 0)
                    {
                        // Its parameter types may not be in the stub, so keep it as a
                        // parameterless placeholder with the same accessibility. One per type,
                        // and none when the type already has a parameterless constructor
                        // (that one is kept as it is).
                        // A struct always has its implicit default constructor and C# 9 forbids a
                        // non-public parameterless one, so a struct gets no placeholder.
                        INamedTypeSymbol owner = ctor.ContainingType.OriginalDefinition;
                        if (owner.TypeKind == TypeKind.Struct || HasParameterlessConstructor(owner) || !_plan.PlaceholderTypes.Add(owner)) return null;
                        return c.WithAttributeLists(default)
                            .WithParameterList(ParameterList())
                            .WithInitializer(null)
                            .WithExpressionBody(null)
                            .WithBody(ThrowBlock())
                            .WithSemicolonToken(default);
                    }

                    ConstructorDeclarationSyntax result = c.WithParameterList(FixParameters(c.ParameterList));
                    if (c.Body == null && c.ExpressionBody == null) return result;
                    return result
                        .WithInitializer(null)
                        .WithExpressionBody(null)
                        .WithBody(ThrowBlock())
                        .WithSemicolonToken(default);
                }

                case OperatorDeclarationSyntax o:
                    return Kept(o)
                        ? o.WithParameterList(FixParameters(o.ParameterList))
                            .WithExpressionBody(null).WithBody(ThrowBlock()).WithSemicolonToken(default)
                        : null;

                case ConversionOperatorDeclarationSyntax co:
                    return Kept(co)
                        ? co.WithParameterList(FixParameters(co.ParameterList))
                            .WithExpressionBody(null).WithBody(ThrowBlock()).WithSemicolonToken(default)
                        : null;

                case PropertyDeclarationSyntax p:
                {
                    if (!Kept(p)) return null;
                    AccessorListSyntax? accessors = StubAccessors(p.ExpressionBody, p.AccessorList);
                    return p.WithExpressionBody(null)
                        .WithInitializer(null)
                        .WithAccessorList(accessors)
                        .WithSemicolonToken(default);
                }

                case IndexerDeclarationSyntax ix:
                {
                    if (!Kept(ix)) return null;
                    AccessorListSyntax? accessors = StubAccessors(ix.ExpressionBody, ix.AccessorList);
                    return ix.WithParameterList(ix.ParameterList.WithParameters(FixParameters(ix.ParameterList.Parameters)))
                        .WithExpressionBody(null)
                        .WithAccessorList(accessors)
                        .WithSemicolonToken(default);
                }

                case EventDeclarationSyntax ev:
                {
                    if (!Kept(ev)) return null;
                    AccessorListSyntax? accessors = ev.AccessorList == null
                        ? null
                        : ev.AccessorList.WithAccessors(List(ev.AccessorList.Accessors.Select(a =>
                            a.WithBody(ThrowBlock()).WithExpressionBody(null).WithSemicolonToken(default))));
                    return ev.WithAccessorList(accessors);
                }

                default:
                    // Destructors, static constructors, anything else: not contract.
                    return null;
            }
        }

        /// <summary>True when the type declares an instance constructor with no parameters (kept by the stub as it is).</summary>
        private static bool HasParameterlessConstructor(INamedTypeSymbol type) =>
            type.InstanceConstructors.Any(k => k.Parameters.Length == 0 && !k.IsImplicitlyDeclared);

        private static AccessorListSyntax? StubAccessors(ArrowExpressionClauseSyntax? expression, AccessorListSyntax? list)
        {
            if (expression != null)
            {
                return AccessorList(SingletonList(
                    AccessorDeclaration(SyntaxKind.GetAccessorDeclaration).WithBody(ThrowBlock())));
            }

            if (list == null) return null;
            bool anyBody = list.Accessors.Any(a => a.Body != null || a.ExpressionBody != null);
            if (!anyBody) return list; // auto-property, abstract or interface member: nothing to replace

            return list.WithAccessors(List(list.Accessors.Select(a =>
                a.WithBody(ThrowBlock()).WithExpressionBody(null).WithSemicolonToken(default))));
        }

        private static BlockSyntax ThrowBlock() =>
            Block(ThrowStatement(LiteralExpression(SyntaxKind.NullLiteralExpression)));

        private static SyntaxTokenList WithoutAsync(SyntaxTokenList modifiers) =>
            TokenList(modifiers.Where(t => !t.IsKind(SyntaxKind.AsyncKeyword)));

        private EqualsValueClauseSyntax? ConstInitializer(IFieldSymbol field, VariableDeclaratorSyntax original)
        {
            // A const's value is part of the contract; write it as a literal so it does not
            // depend on the (dropped) constants it was computed from.
            ExpressionSyntax? literal = LiteralFor(field.Type, field.ConstantValue);
            return literal != null ? EqualsValueClause(literal) : original.Initializer;
        }

        private ParameterListSyntax FixParameters(ParameterListSyntax list) =>
            list.WithParameters(FixParameters(list.Parameters));

        private SeparatedSyntaxList<ParameterSyntax> FixParameters(SeparatedSyntaxList<ParameterSyntax> parameters) =>
            SeparatedList(parameters.Select(FixParameter));

        private ParameterSyntax FixParameter(ParameterSyntax parameter)
        {
            if (parameter.Default == null) return parameter;
            if (_model.GetDeclaredSymbol(parameter) is not IParameterSymbol symbol || !symbol.HasExplicitDefaultValue)
                return parameter;
            ExpressionSyntax? literal = LiteralFor(symbol.Type, symbol.ExplicitDefaultValue);
            return literal == null ? parameter : parameter.WithDefault(EqualsValueClause(literal));
        }

        /// <summary>A literal (or enum cast) for a compile-time constant; null when none can be written.</summary>
        private static ExpressionSyntax? LiteralFor(ITypeSymbol type, object? value)
        {
            if (value == null) return LiteralExpression(SyntaxKind.DefaultLiteralExpression);

            ITypeSymbol target = type;
            if (target is INamedTypeSymbol { OriginalDefinition.SpecialType: SpecialType.System_Nullable_T } nullable)
                target = nullable.TypeArguments[0];

            string text = value switch
            {
                bool b => b ? "true" : "false",
                string or char or sbyte or byte or short or ushort or int or uint or long or ulong or float or double or decimal
                    => SymbolDisplay.FormatPrimitive(value, quoteStrings: true, useHexadecimalNumbers: false),
                _ => "",
            };
            if (text.Length == 0) return null;

            ExpressionSyntax literal = ParseExpression(text);
            if (target.TypeKind == TypeKind.Enum)
            {
                return CastExpression(
                    ParseTypeName(target.ToDisplayString(SymbolDisplayFormat.FullyQualifiedFormat)),
                    ParenthesizedExpression(literal)).WithoutTrivia();
            }

            return literal;
        }
    }

    // ── Report ───────────────────────────────────────────────────────────────

    private static string BuildReport(
        EngineReferenceInventory inventory,
        StubPlan plan,
        int sglFileCount,
        List<string> realErrors,
        List<Diagnostic> stubDiagnostics,
        List<Diagnostic> engineDiagnostics,
        string sglDir)
    {
        string engineDir = EngineReferenceInventory.GameServerSourceDir;
        ContractClassification classification = ContractClassification.Load();

        var sb = new StringBuilder();
        void Line(string text = "") => sb.Append(text).Append('\n');

        bool feasible = stubDiagnostics.Count == 0 && engineDiagnostics.Count == 0;
        List<EngineReference> absent = inventory.References.Values
            .Where(r => !plan.PresentSignatures.Contains(r.Signature))
            .ToList();

        Line("# SGL stub proof. GENERATED - do not edit by hand.");
        Line("#");
        Line("# Question: does the game server engine (GameServer/) still compile against a");
        Line("# Shared.GameLogic that keeps only the class (a) baseline members, every kept body");
        Line("# replaced by 'throw null'? The members the engine references that the stub lacks are");
        Line("# the ones that block a class-(a)-only SGL. Method: GameServer.Tests/Contract/StubProof.cs");
        Line("# (in memory; nothing under Shared.GameLogic/ or GameServer/ is written).");
        Line("# This is a gate: GameServer.Tests/Contract/StubProofGateTests.cs runs the same proof on");
        Line("# every test run and fails on any error. This file is only its report; regenerate it");
        Line("# from backend/gameserver-dotnet with:");
        Line("#   " + RunCommand);
        Line();
        Line("RESULT: " + (feasible
            ? "FEASIBLE. The engine compiles against the class-(a)-only stub with 0 errors."
            : "FAILED: the stub gate fails. The engine has " + engineDiagnostics.Count
              + " compile error(s) against the class-(a)-only stub and the stub has " + stubDiagnostics.Count + "; "
              + absent.Count + " of the " + inventory.References.Count
              + " SGL types and members it references are not in the stub."));
        Line();

        Line("## Stub");
        Line("SGL source files read:                       " + sglFileCount);
        Line("SGL source compile errors (control, must be 0): " + realErrors.Count);
        foreach (string e in realErrors.Take(10)) Line("  " + e);
        Line("baseline lines:                              " + plan.Baseline.Count);
        Line("baseline lines found in the SGL sources:     " + plan.MatchedBaseline.Count);
        Line("  of the unmatched, implicit struct default constructors (no source declaration; the stub has them too): "
             + plan.ImplicitDefaultConstructors.Count);
        foreach (string missing in plan.Baseline.Except(plan.MatchedBaseline, StringComparer.Ordinal)
                     .Except(plan.ImplicitDefaultConstructors, StringComparer.Ordinal)
                     .OrderBy(s => s, StringComparer.Ordinal).Take(20))
            Line("  not found in source: " + missing);
        Line("kept types (baseline):                       " + plan.BaselineTypes.Count);
        Line("shell types (named by a kept signature, no other members): "
             + plan.Types.Count(t => plan.IsShell(t)));
        foreach (string shell in plan.Types.Where(t => plan.IsShell(t))
                     .Select(t => t.ToDisplayString(SymbolDisplayFormat.CSharpErrorMessageFormat))
                     .OrderBy(s => s, StringComparer.Ordinal))
            Line("  " + shell);
        Line("kept members (baseline + obligations):       " + plan.Members.Count);
        Line("  of which kept only to satisfy an interface or abstract base: " + plan.ObligationMembers);
        Line();

        Line("## Kept: tool-generated (class g): " + plan.Generated.Count);
        Line("Build identity written by tools/sgl-identity into every SGL (the customer template's");
        Line("SglTools/sgl-identity.py too). Kept verbatim in the stub (const values included; shown here as");
        Line("<generated>) and never in the baseline: the values change with every SGL source edit and release.");
        Line("An SGL without it fails the gate.");
        if (plan.Generated.Count == 0) Line("  (none)");
        foreach (string line in plan.Generated) Line("  " + classification.Display(line));
        Line();

        Line("## Stub compile errors: " + stubDiagnostics.Count);
        Line("The stubbed SGL compiled on its own. Errors here mean a kept declaration still names");
        Line("something the rewrite dropped.");
        WriteGroups(sb, Group(stubDiagnostics, sglDir, NormalizeMessage));
        Line();

        Line("## Engine references absent from the stub: " + absent.Count + " of " + inventory.References.Count);
        Line("The engine reaches these SGL members directly, so they are what blocks a class-(a)-only SGL;");
        Line("route each through an engine hook (Shared.GameLogic.EngineHooks, ADR-35).");
        Line("Class is from Shared.GameLogic.Contract/classification.tsv; 'files' is the number of GameServer");
        Line("source files that reference the member.");
        foreach (IGrouping<string, EngineReference> group in absent.GroupBy(r => r.Namespace).OrderBy(g => g.Key, StringComparer.Ordinal))
        {
            Line();
            Line("### " + group.Key + " (" + group.Count() + ")");
            foreach (EngineReference reference in group.OrderBy(r => r.Signature, StringComparer.Ordinal))
            {
                ClassificationRule? rule = classification.Match(reference.Signature);
                Line("  [" + (rule?.Class.ToString() ?? "?") + "] files=" + reference.Files.Count.ToString(CultureInfo.InvariantCulture)
                     + "  " + reference.Signature);
            }
        }

        Line();
        Line("## Engine compile errors against the stub: " + engineDiagnostics.Count);
        Line("Grouped by what is missing (count, then the first " + MaxSamples + " places). A cascade from one");
        Line("missing type shows up as several groups; the section above is the root-cause list.");
        WriteGroups(sb, Group(engineDiagnostics, engineDir, MissingMember));

        return sb.ToString();
    }

    private sealed class ErrorGroup
    {
        public string Key = "";
        public int Count;
        public List<string> Samples = new();
        public SortedSet<string> Files = new(StringComparer.Ordinal);
    }

    private static List<ErrorGroup> Group(IEnumerable<Diagnostic> diagnostics, string root, Func<Diagnostic, string> keyOf)
    {
        var groups = new Dictionary<string, ErrorGroup>(StringComparer.Ordinal);
        foreach (Diagnostic d in diagnostics)
        {
            string key = d.Id + ": " + keyOf(d);
            if (!groups.TryGetValue(key, out ErrorGroup? group))
                groups[key] = group = new ErrorGroup { Key = key };
            string where = Where(d, root);
            group.Count++;
            group.Files.Add(where.Split('(')[0]);
            // The compiler reports in a thread-dependent order: keep the MaxSamples smallest places.
            group.Samples.Add(where);
            group.Samples.Sort(StringComparer.Ordinal);
            if (group.Samples.Count > MaxSamples) group.Samples.RemoveAt(MaxSamples);
        }

        return groups.Values.OrderByDescending(g => g.Count).ThenBy(g => g.Key, StringComparer.Ordinal).ToList();
    }

    private static void WriteGroups(StringBuilder sb, List<ErrorGroup> groups)
    {
        if (groups.Count == 0)
        {
            sb.Append("  (none)\n");
            return;
        }

        foreach (ErrorGroup g in groups.Take(MaxGroups))
        {
            sb.Append("  ").Append(g.Count.ToString(CultureInfo.InvariantCulture)).Append("x  ").Append(g.Key)
              .Append("  [").Append(g.Files.Count.ToString(CultureInfo.InvariantCulture)).Append(" file(s): ")
              .Append(string.Join(", ", g.Samples)).Append("]\n");
        }

        if (groups.Count > MaxGroups)
        {
            sb.Append("  ... and ").Append((groups.Count - MaxGroups).ToString(CultureInfo.InvariantCulture))
              .Append(" more group(s), ").Append(groups.Skip(MaxGroups).Sum(g => g.Count).ToString(CultureInfo.InvariantCulture))
              .Append(" error(s)\n");
        }
    }

    private static readonly Regex NoDefinition = new(@"^'(?<t>[^']+)' does not contain a definition for '(?<m>[^']+)'", RegexOptions.Compiled);
    private static readonly Regex NoConstructor = new(@"^'(?<t>[^']+)' does not contain a constructor", RegexOptions.Compiled);
    private static readonly Regex MissingName = new(@"^The (?:type or namespace )?name '(?<n>[^']+)' (?:could not be found|does not exist in the current context)", RegexOptions.Compiled);
    private static readonly Regex MissingInNamespace = new(@"^The type or namespace name '(?<n>[^']+)' does not exist in the namespace '(?<ns>[^']+)'", RegexOptions.Compiled);

    /// <summary>The thing an engine error says is missing: <c>Type.member</c>, a type or a name.</summary>
    private static string MissingMember(Diagnostic d)
    {
        string message = d.GetMessage(CultureInfo.InvariantCulture);
        Match m = NoDefinition.Match(message);
        if (m.Success) return m.Groups["t"].Value + "." + m.Groups["m"].Value;
        m = NoConstructor.Match(message);
        if (m.Success) return m.Groups["t"].Value + "..ctor";
        m = MissingInNamespace.Match(message);
        if (m.Success) return m.Groups["ns"].Value + "." + m.Groups["n"].Value;
        m = MissingName.Match(message);
        if (m.Success) return m.Groups["n"].Value;
        return NormalizeMessage(d);
    }

    private static string NormalizeMessage(Diagnostic d)
    {
        string message = d.GetMessage(CultureInfo.InvariantCulture).Replace('\r', ' ').Replace('\n', ' ');
        return message.Length > 160 ? message.Substring(0, 160) + "..." : message;
    }

    private static string Where(Diagnostic d, string root)
    {
        FileLinePositionSpan span = d.Location.GetLineSpan();
        if (string.IsNullOrEmpty(span.Path)) return "<no location>";
        string path = Path.IsPathRooted(span.Path)
            ? Path.GetRelativePath(root, span.Path).Replace('\\', '/')
            : "<generated>/" + Path.GetFileName(span.Path);
        return path + "(" + (span.StartLinePosition.Line + 1).ToString(CultureInfo.InvariantCulture) + ")";
    }

    private static List<string> ErrorLines(IEnumerable<Diagnostic> diagnostics, string root) =>
        diagnostics.Where(d => d.Severity == DiagnosticSeverity.Error)
            .Select(d => Where(d, root) + ": " + d.Id + ": " + NormalizeMessage(d))
            .OrderBy(s => s, StringComparer.Ordinal)
            .ToList();
}
