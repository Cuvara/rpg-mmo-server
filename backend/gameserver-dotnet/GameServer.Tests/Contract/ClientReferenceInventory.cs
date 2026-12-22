using System.Diagnostics;
using System.Globalization;
using System.Text;
using System.Text.Json;
using static GameServer.Tests.Contract.EngineReferenceInventory;
using Microsoft.CodeAnalysis;
using Microsoft.CodeAnalysis.CSharp;
using Microsoft.CodeAnalysis.CSharp.Syntax;
using Shared.GameLogic.Components;

namespace GameServer.Tests.Contract;

internal sealed record ClientSource(string Key, string Text, string Set);
internal sealed record ClientFileResult(string Key, string Set, bool Plain, string Reason, int SignatureCount);
internal sealed class ClientInventoryResult
{
    public SortedDictionary<string, HashSet<string>> References { get; } = new(StringComparer.Ordinal);
    public List<ClientFileResult> Files { get; } = new();
    public List<string> Unresolved { get; } = new();
}

internal static class ClientReferenceInventory
{
    public const string RegenEnvVar = "SGL_CLIENT_INVENTORY_REGEN";
    private static readonly string[] UnitySymbols = { "UNITY_EDITOR", "UNITY_5_3_OR_NEWER", "UNITY_2019_1_OR_NEWER", "UNITY_2020_1_OR_NEWER", "UNITY_2021_1_OR_NEWER", "UNITY_2022_1_OR_NEWER", "UNITY_2023_1_OR_NEWER", "UNITY_6000_0_OR_NEWER" };
    public static string OutputDir => Path.Combine(ContractPaths.ModuleRoot, "Shared.GameLogic.Contract", "client-inventory");
    public static readonly string[] Sets = { "netcode", "dots", "client", "client-tests" };

    // The core deliberately accepts in-memory sources: ordinary CI needs no sibling clones.
    public static ClientInventoryResult Analyze(IReadOnlyList<ClientSource> sources)
    {
        var result = new ClientInventoryResult();
        var plain = new HashSet<string>(StringComparer.Ordinal);
        var reasons = new Dictionary<string, string>(StringComparer.Ordinal);
        var firstErrors = new Dictionary<string, List<Diagnostic>>(StringComparer.Ordinal);
        var references = References().ToList();
        foreach (string stage in new[] { "netcode", "dots", "client" })
        {
            var candidates = sources.Where(s => s.Set == stage || (stage == "client" && s.Set == "client-tests"))
                .Select(s => s.Key).ToHashSet(StringComparer.Ordinal);
            bool first = true;
            while (candidates.Count > 0)
            {
                var trees = sources.Where(s => candidates.Contains(s.Key) || plain.Contains(s.Key))
                    .Select(s => CSharpSyntaxTree.ParseText(s.Text, Parse(false), path: s.Key)).ToList();
                var compilation = Compilation(trees, references);
                var drops = new List<string>();
                foreach (var tree in trees.Where(t => candidates.Contains(t.FilePath)))
                {
                    var errors = compilation.GetSemanticModel(tree).GetDiagnostics()
                        .Where(d => d.Severity == DiagnosticSeverity.Error).ToList();
                    if (first) firstErrors[tree.FilePath] = errors;
                    if (errors.Count == 0) continue;
                    drops.Add(tree.FilePath);
                    reasons[tree.FilePath] = first ? MissingReason(errors) : "depends-on-unity-file";
                }
                first = false;
                if (drops.Count == 0) break;
                foreach (var key in drops) candidates.Remove(key);
            }
            plain.UnionWith(candidates);
        }

        // Unity dependencies are unavailable. Binding errors are tolerated; candidates
        // are walked too. The union with the no-defines pass preserves headless branches.
        var perFile = sources.ToDictionary(s => s.Key, _ => new HashSet<string>(StringComparer.Ordinal), StringComparer.Ordinal);
        foreach (bool unity in new[] { true, false })
        {
            var trees = sources.Select(s => CSharpSyntaxTree.ParseText(s.Text, Parse(unity), path: s.Key)).ToList();
            var compilation = Compilation(trees, references);
            foreach (var tree in trees)
            {
                var found = new SortedDictionary<string, EngineReference>(StringComparer.Ordinal);
                new ReferenceWalker(compilation.GetSemanticModel(tree), tree.FilePath, found).Walk(tree.GetRoot());
                perFile[tree.FilePath].UnionWith(found.Keys);
            }
            foreach (var d in compilation.GetDiagnostics().Where(d => d.Severity == DiagnosticSeverity.Error))
            {
                string message = d.GetMessage(CultureInfo.InvariantCulture);
                // Only a missing SGL name counts: the message names an SGL namespace
                // (CS0234 "does not exist in the namespace 'Shared.GameLogic...'"), or the
                // missing member's receiver is an SGL type ('Vec2' has no member 'Foo').
                // A missing third-party type with an SGL type argument (UniTask<Sgl.T>)
                // is not SGL drift and is not catalogued.
                if (!message.Contains("namespace 'Shared.GameLogic", StringComparison.Ordinal)
                    && !HasSglReceiver(compilation, d)) continue;
                result.Unresolved.Add((d.Location.SourceTree?.FilePath ?? "<compilation>") + "\t" + d.Id + "\t" + Clean(message));
            }
        }
        foreach (var source in sources.OrderBy(s => s.Key, StringComparer.Ordinal))
        {
            var signatures = perFile[source.Key];
            foreach (string signature in signatures)
            {
                if (!result.References.TryGetValue(signature, out var keys))
                    result.References[signature] = keys = new HashSet<string>(StringComparer.Ordinal);
                keys.Add(source.Key);
            }
            result.Files.Add(new ClientFileResult(source.Key, source.Set, plain.Contains(source.Key),
                plain.Contains(source.Key) ? "-" : reasons[source.Key], signatures.Count));
        }
        var unresolved = result.Unresolved.Distinct(StringComparer.Ordinal).OrderBy(x => x, StringComparer.Ordinal).ToList();
        result.Unresolved.Clear(); result.Unresolved.AddRange(unresolved);
        return result;
    }
    /// <summary>
    /// True when <paramref name="d"/> is a missing-member error on a member access or
    /// qualified name whose left side binds to a Shared.GameLogic type or namespace.
    /// </summary>
    private static bool HasSglReceiver(CSharpCompilation compilation, Diagnostic d)
    {
        if (d.Id is not ("CS0117" or "CS1061" or "CS0426")) return false;
        SyntaxTree? tree = d.Location.SourceTree;
        if (tree == null) return false;
        SyntaxNode? node = tree.GetRoot().FindNode(d.Location.SourceSpan, getInnermostNodeForTie: true);
        ExpressionSyntax? receiver = null;
        for (SyntaxNode? n = node; n != null && receiver == null; n = n.Parent)
        {
            receiver = n switch
            {
                MemberAccessExpressionSyntax m => m.Expression,
                QualifiedNameSyntax q => q.Left,
                _ => null,
            };
        }

        if (receiver == null) return false;
        SemanticModel model = compilation.GetSemanticModel(tree);
        ISymbol? symbol = model.GetSymbolInfo(receiver).Symbol;
        ITypeSymbol? type = model.GetTypeInfo(receiver).Type;
        return IsSgl(type) || IsSgl(symbol)
               || (symbol is INamespaceSymbol ns && ns.ToDisplayString().StartsWith("Shared.GameLogic", StringComparison.Ordinal));
    }

    private static CSharpParseOptions Parse(bool unity) => new(LanguageVersion.Latest, DocumentationMode.None, SourceCodeKind.Regular, unity ? UnitySymbols : Array.Empty<string>());
    private static CSharpCompilation Compilation(IEnumerable<SyntaxTree> trees, IEnumerable<MetadataReference> references) =>
        CSharpCompilation.Create("ClientInventory", trees, references,
            new CSharpCompilationOptions(OutputKind.DynamicallyLinkedLibrary, allowUnsafe: true));

    private static IEnumerable<MetadataReference> References()
    {
        // Only BCL, SGL and (when available) protobuf, never the host's other packages.
        var references = SglSurface.RuntimeReferences().ToList();
        references.Add(MetadataReference.CreateFromFile(typeof(Vec2).Assembly.Location));
        string? protobuf = (AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string ?? "")
            .Split(Path.PathSeparator, StringSplitOptions.RemoveEmptyEntries)
            .FirstOrDefault(p => Path.GetFileName(p).Equals("Google.Protobuf.dll", StringComparison.OrdinalIgnoreCase));
        protobuf ??= File.Exists(Path.Combine(AppContext.BaseDirectory, "Google.Protobuf.dll"))
            ? Path.Combine(AppContext.BaseDirectory, "Google.Protobuf.dll") : null;
        if (protobuf != null) references.Add(MetadataReference.CreateFromFile(protobuf));
        return references;
    }
    private static string MissingReason(List<Diagnostic> errors)
    {
        var roots = new SortedSet<string>(StringComparer.Ordinal);
        foreach(var d in errors.Where(x=>x.Id is "CS0246" or "CS0234" or "CS0400")) { var m=d.GetMessage(); var i=m.IndexOf("'",StringComparison.Ordinal); if(i>=0){var j=m.IndexOf("'",i+1); if(j>i) roots.Add(m[(i+1)..j]);} }
        return roots.Count>0?string.Join(",",roots):"error:"+errors[0].Id;
    }
    // Copied from EngineReferenceInventory: its walker is private; keep semantics aligned.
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

    public static IReadOnlyList<ClientSource> LoadSources(string repo, string reference, string set)
    {
        return Git(repo, "ls-tree", "-r", "--name-only", reference)
            .Split('\n', StringSplitOptions.RemoveEmptyEntries)
            .Where(p => p.EndsWith(".cs", StringComparison.Ordinal)
                && !p.Split('/').Any(segment => segment.EndsWith("~", StringComparison.Ordinal))
                && (set == "client" ? p.StartsWith("Assets/", StringComparison.Ordinal)
                    || p.StartsWith("Packages/", StringComparison.Ordinal)
                    : !p.StartsWith("Tests/", StringComparison.Ordinal)))
            .OrderBy(p => p, StringComparer.Ordinal)
            .Select(p =>
            {
                string sourceSet = set == "client" && p.StartsWith("Assets/Tests/", StringComparison.Ordinal) ? "client-tests" : set;
                return new ClientSource(sourceSet + ":" + p, Git(repo, "show", reference + ":" + p), sourceSet);
            }).ToList();
    }

    private static string Git(string repo, params string[] args)
    {
        var start = new ProcessStartInfo("git")
        {
            RedirectStandardOutput = true, RedirectStandardError = true,
            StandardOutputEncoding = Encoding.UTF8, UseShellExecute = false, CreateNoWindow = true
        };
        start.ArgumentList.Add("-C"); start.ArgumentList.Add(repo);
        foreach (string arg in args) start.ArgumentList.Add(arg);
        using var process = Process.Start(start) ?? throw new InvalidOperationException("Could not start git");
        var error = process.StandardError.ReadToEndAsync();
        string text = process.StandardOutput.ReadToEnd(); process.WaitForExit();
        if (process.ExitCode != 0) throw new InvalidOperationException("git " + string.Join(" ", args) + ": " + error.GetAwaiter().GetResult());
        return text;
    }

    public static void GenerateFiles()
    {
        string Repo(string suffix, string folder)
        {
            string variable = "SGL_CLIENT_INVENTORY_" + suffix + "_REPO";
            string path = Environment.GetEnvironmentVariable(variable) ?? Path.Combine(FindWorkspace(), folder);
            if (!Directory.Exists(path) || (!Directory.Exists(Path.Combine(path, ".git")) && !File.Exists(Path.Combine(path, ".git"))))
                throw new DirectoryNotFoundException("Missing " + folder + " repository; set " + variable + " to its local clone.");
            return path;
        }
        string client = Repo("CLIENT", "IndieRPGMMOAdventure");
        string netcode = Repo("NETCODE", "Netcode");
        string dots = Repo("DOTS", "UnityDots");
        string clientRef = Environment.GetEnvironmentVariable("SGL_CLIENT_INVENTORY_CLIENT_REF") ?? "origin/develop";
        string clientSha = Git(client, "rev-parse", "--verify", clientRef + "^{commit}").Trim();
        using var manifest = JsonDocument.Parse(Git(client, "show", clientSha + ":Packages/manifest.json"));
        string Pin(string package) => manifest.RootElement.GetProperty("dependencies").GetProperty(package).GetString()
            ?? throw new InvalidOperationException("Missing package pin " + package);
        string Ref(string pin)
        {
            int hash = pin.LastIndexOf('#');
            if (hash < 0 || hash == pin.Length - 1) throw new InvalidOperationException("Package is not pinned: " + pin);
            return pin[(hash + 1)..];
        }
        string netRef = Ref(Pin("com.cuvara.netcode"));
        string dotsRef = Ref(Pin("com.cuvara.dots"));
        string sglPin = Pin("com.rpgmmo.shared-gamelogic");
        string netSha = Git(netcode, "rev-parse", "--verify", netRef + "^{commit}").Trim();
        string dotsSha = Git(dots, "rev-parse", "--verify", dotsRef + "^{commit}").Trim();
        var sources = LoadSources(netcode, netSha, "netcode").Concat(LoadSources(dots, dotsSha, "dots"))
            .Concat(LoadSources(client, clientSha, "client")).ToList();
        var result = Analyze(sources);
        var baseline = ContractCompat.ParseBaseline(File.ReadAllText(ContractPaths.BaselinePath)).ToHashSet(StringComparer.Ordinal);
        var byKey = result.Files.ToDictionary(f => f.Key, StringComparer.Ordinal);
        string header = "# GENERATED - do not edit.\n"
            + "# client " + clientRef + " " + clientSha + "\n"
            + "# netcode " + netRef + " " + netSha + "\n"
            + "# dots " + dotsRef + " " + dotsSha + "\n"
            + "# sgl pin " + sglPin + "\n"
            + "# Signatures resolve against this tree's compiled Shared.GameLogic.\n"
            + "# Unity binding is best effort: third-party Unity assemblies are unavailable.\n"
            + "# Defines: " + string.Join(",", UnitySymbols) + "; union with no Unity defines.\n"
            + "# Regenerate from backend/gameserver-dotnet: SGL_CLIENT_INVENTORY_REGEN=1 dotnet test --filter \"FullyQualifiedName~GameServer.Tests.Contract.ClientInventoryTests\"\n";
        Directory.CreateDirectory(OutputDir);
        void Write(string name, string columns, IEnumerable<string> lines) =>
            File.WriteAllText(Path.Combine(OutputDir, name), header + "# " + columns + "\n" + string.Join("\n", lines)
                + (lines.Any() ? "\n" : ""), new UTF8Encoding(false));
        Write("inventory.tsv", "signature\tfrozen|not-frozen\tplain|unity\tsets",
            result.References.Select(pair => pair.Key + "\t" + (baseline.Contains(pair.Key) ? "frozen" : "not-frozen")
                + "\t" + (pair.Value.Any(key => byKey[key].Plain) ? "plain" : "unity") + "\t"
                + string.Join(",", Sets.Where(set => pair.Value.Any(key => byKey[key].Set == set)))));
        Write("files.tsv", "set\tpath\tplain|unity\treason\tsignatures",
            result.Files.Select(f => f.Set + "\t" + f.Key[(f.Key.IndexOf(':') + 1)..] + "\t"
                + (f.Plain ? "plain" : "unity") + "\t" + f.Reason + "\t" + f.SignatureCount));
        Write("unresolved.tsv", "file-key\tdiagnostic\tmessage", result.Unresolved);
    }

    private static string Clean(string value) => value.Replace("\r", " ").Replace("\n", " ").Replace("\t", " ");
    private static string FindWorkspace()
    {
        for (var dir = new DirectoryInfo(ContractPaths.ModuleRoot); dir != null; dir = dir.Parent)
            if (Directory.Exists(Path.Combine(dir.FullName, "IndieRPGMMOAdventure", ".git"))
                || File.Exists(Path.Combine(dir.FullName, "IndieRPGMMOAdventure", ".git"))) return dir.FullName;
        // A configured repository override can work even when no default clone exists.
        return Environment.GetEnvironmentVariable("RPG_FACTORY_WORKSPACE") ?? ContractPaths.ModuleRoot;
    }
}
