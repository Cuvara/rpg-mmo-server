using System.Globalization;
using System.Text;
using Microsoft.CodeAnalysis;

namespace GameServer.Tests.Contract;

/// <summary>
/// Turns one externally visible type or member of a compiled assembly into one
/// stable, single-line signature string. The strings are the unit of the SGL engine
/// contract baseline (<c>Shared.GameLogic.Contract/contract-baseline.txt</c>): a
/// baseline line that no longer appears in the current surface is a removed or
/// changed contract member.
///
/// <para><b>Shape.</b> <c>{kind} {qualified name}[(params)] : {modifiers and type}</c>,
/// where kind is one of <c>type struct|class|interface|enum|delegate</c>,
/// <c>field</c>, <c>const</c>, <c>enumvalue</c>, <c>method</c>, <c>operator</c>,
/// <c>ctor</c>, <c>property</c>, <c>event</c>. Examples:</para>
/// <code>
/// type struct Shared.GameLogic.Components.Vec2 : public readonly implements System.IEquatable&lt;Shared.GameLogic.Components.Vec2&gt;
/// field Shared.GameLogic.Components.Vec2.X : public readonly float
/// const Some.Rules.MaxHp : public int = 100
/// method Some.Rules.Step(in Some.Pos, float) : public static float
/// </code>
///
/// <para><b>What is part of a signature, and what is not.</b> Included: accessibility,
/// static/abstract/virtual/override/sealed/readonly, parameter ref kinds
/// (<c>in</c>/<c>ref</c>/<c>out</c>), <c>params</c>, <c>this</c>, default values, return
/// and field types, ref returns, generic arity, variance and constraints, const and
/// enum values, base type and interfaces of a type. Excluded on purpose: parameter
/// names (renaming one does not break a positional call), attributes, and
/// nullable-reference annotations (<c>string?</c> vs <c>string</c> is not a binary or
/// shape change). Nullable value types (<c>int?</c>) are real type changes and are
/// kept.</para>
///
/// <para><b>Determinism.</b> Types print with fully qualified names (no
/// <c>global::</c>), primitives as C# keywords, numbers in the invariant culture and
/// floats in round-trip form, and string/char constants escaped so no signature can
/// contain a line break. Nothing depends on the machine, the OS line ending or the
/// order metadata happens to list members in.</para>
/// </summary>
internal static class SglSignature
{
    /// <summary>Type references inside a signature: <c>Ns.Outer.Inner&lt;int&gt;</c>.</summary>
    private static readonly SymbolDisplayFormat TypeRef = new(
        globalNamespaceStyle: SymbolDisplayGlobalNamespaceStyle.Omitted,
        typeQualificationStyle: SymbolDisplayTypeQualificationStyle.NameAndContainingTypesAndNamespaces,
        genericsOptions: SymbolDisplayGenericsOptions.IncludeTypeParameters,
        miscellaneousOptions: SymbolDisplayMiscellaneousOptions.UseSpecialTypes
                              | SymbolDisplayMiscellaneousOptions.EscapeKeywordIdentifiers);

    /// <summary>The declared name of a type, with variance on its type parameters.</summary>
    private static readonly SymbolDisplayFormat TypeDecl = new(
        globalNamespaceStyle: SymbolDisplayGlobalNamespaceStyle.Omitted,
        typeQualificationStyle: SymbolDisplayTypeQualificationStyle.NameAndContainingTypesAndNamespaces,
        genericsOptions: SymbolDisplayGenericsOptions.IncludeTypeParameters
                         | SymbolDisplayGenericsOptions.IncludeVariance,
        miscellaneousOptions: SymbolDisplayMiscellaneousOptions.UseSpecialTypes
                              | SymbolDisplayMiscellaneousOptions.EscapeKeywordIdentifiers);

    /// <summary>
    /// True when <paramref name="symbol"/> can be seen from another assembly:
    /// public, protected or protected internal, and every containing type is too.
    /// </summary>
    public static bool IsExternallyVisible(ISymbol symbol)
    {
        for (ISymbol? s = symbol; s != null && s.Kind != SymbolKind.Namespace; s = s.ContainingSymbol)
        {
            switch (s.DeclaredAccessibility)
            {
                case Accessibility.Public:
                case Accessibility.Protected:
                case Accessibility.ProtectedOrInternal:
                    continue;
                default:
                    return false;
            }
        }

        return true;
    }

    /// <summary>
    /// The signature line for <paramref name="symbol"/>, or <c>null</c> when the
    /// symbol is not a contract member on its own: not externally visible,
    /// compiler-synthesized, an accessor (folded into its property or event), a static
    /// constructor, a member of a delegate type (folded into the type line) or an
    /// enum's <c>value__</c> field.
    /// </summary>
    public static string? Format(ISymbol symbol)
    {
        if (symbol == null) throw new ArgumentNullException(nameof(symbol));
        if (!IsExternallyVisible(symbol) || symbol.IsImplicitlyDeclared) return null;
        if (symbol.Name.IndexOf('<') >= 0 || symbol.Name.IndexOf('$') >= 0) return null; // unspeakable, compiler-generated
        if (symbol is not INamedTypeSymbol && symbol.ContainingType?.TypeKind == TypeKind.Delegate) return null;

        string? line = symbol switch
        {
            INamedTypeSymbol t => FormatType(t),
            IFieldSymbol f => FormatField(f),
            IMethodSymbol m => FormatMethod(m),
            IPropertySymbol p => FormatProperty(p),
            IEventSymbol e => FormatEvent(e),
            _ => null,
        };

        if (line != null && (line.IndexOf('\n') >= 0 || line.IndexOf('\r') >= 0))
            throw new InvalidOperationException("Signature is not single-line: " + line);
        return line;
    }

    // ── Types ────────────────────────────────────────────────────────────────

    private static string FormatType(INamedTypeSymbol t)
    {
        var sb = new StringBuilder();
        sb.Append("type ").Append(TypeKindWord(t)).Append(' ').Append(t.ToDisplayString(TypeDecl));
        sb.Append(" : ").Append(AccessWord(t.DeclaredAccessibility));

        switch (t.TypeKind)
        {
            case TypeKind.Class:
                if (t.IsStatic) sb.Append(" static");
                else
                {
                    if (t.IsAbstract) sb.Append(" abstract");
                    if (t.IsSealed) sb.Append(" sealed");
                }
                break;
            case TypeKind.Struct:
                if (t.IsReadOnly) sb.Append(" readonly");
                if (t.IsRefLikeType) sb.Append(" ref");
                break;
        }

        if (t.TypeKind == TypeKind.Enum && t.EnumUnderlyingType != null)
            sb.Append(" underlying ").Append(t.EnumUnderlyingType.ToDisplayString(TypeRef));

        if (t.TypeKind == TypeKind.Class && t.BaseType != null
            && t.BaseType.SpecialType != SpecialType.System_Object)
            sb.Append(" base ").Append(t.BaseType.ToDisplayString(TypeRef));

        if ((t.TypeKind is TypeKind.Class or TypeKind.Struct or TypeKind.Interface) && t.Interfaces.Length > 0)
        {
            var interfaces = t.Interfaces.Select(i => i.ToDisplayString(TypeRef)).ToList();
            interfaces.Sort(StringComparer.Ordinal);
            sb.Append(" implements ").Append(string.Join(", ", interfaces));
        }

        AppendConstraints(sb, t.TypeParameters);

        if (t.TypeKind == TypeKind.Delegate && t.DelegateInvokeMethod is { } invoke)
        {
            sb.Append(" invoke ").Append(ReturnPart(invoke))
              .Append('(').Append(Parameters(invoke.Parameters)).Append(')');
        }

        return sb.ToString();
    }

    private static string TypeKindWord(INamedTypeSymbol t) => t.TypeKind switch
    {
        TypeKind.Struct => "struct",
        TypeKind.Class => "class",
        TypeKind.Interface => "interface",
        TypeKind.Enum => "enum",
        TypeKind.Delegate => "delegate",
        _ => t.TypeKind.ToString().ToLowerInvariant(),
    };

    // ── Fields, consts, enum values ──────────────────────────────────────────

    private static string? FormatField(IFieldSymbol f)
    {
        string name = MemberName(f);
        INamedTypeSymbol container = f.ContainingType;

        if (container.TypeKind == TypeKind.Enum)
        {
            // value__ (the storage field) is not a contract member; only the values are.
            if (!f.IsConst) return null;
            string underlying = container.EnumUnderlyingType?.ToDisplayString(TypeRef) ?? "int";
            return "enumvalue " + name + " : " + underlying + " = " + Constant(f.ConstantValue);
        }

        if (f.IsConst)
        {
            return "const " + name + " : " + AccessWord(f.DeclaredAccessibility) + " "
                   + f.Type.ToDisplayString(TypeRef) + " = " + Constant(f.ConstantValue);
        }

        var sb = new StringBuilder("field ").Append(name).Append(" : ").Append(AccessWord(f.DeclaredAccessibility));
        if (f.IsStatic) sb.Append(" static");
        if (f.IsReadOnly) sb.Append(" readonly");
        if (f.IsVolatile) sb.Append(" volatile");
        sb.Append(' ').Append(f.Type.ToDisplayString(TypeRef));
        return sb.ToString();
    }

    // ── Methods, operators, constructors ─────────────────────────────────────

    private static string? FormatMethod(IMethodSymbol m)
    {
        switch (m.MethodKind)
        {
            case MethodKind.Ordinary:
            case MethodKind.UserDefinedOperator:
            case MethodKind.Conversion:
            case MethodKind.Constructor:
            case MethodKind.Destructor:
                break;
            default:
                // Accessors are folded into their property/event; static
                // constructors cannot be called; explicit interface
                // implementations are private and never reach here.
                return null;
        }

        string parameters = "(" + Parameters(m.Parameters) + ")";

        if (m.MethodKind == MethodKind.Constructor)
        {
            return "ctor " + m.ContainingType.ToDisplayString(TypeRef) + parameters
                   + " : " + AccessWord(m.DeclaredAccessibility);
        }

        string kind = m.MethodKind is MethodKind.UserDefinedOperator or MethodKind.Conversion ? "operator" : "method";
        var sb = new StringBuilder(kind).Append(' ').Append(MemberName(m));
        if (m.TypeParameters.Length > 0)
            sb.Append('<').Append(string.Join(", ", m.TypeParameters.Select(tp => tp.Name))).Append('>');
        sb.Append(parameters).Append(" : ").Append(AccessWord(m.DeclaredAccessibility));
        AppendMemberModifiers(sb, m);
        if (m.IsReadOnly) sb.Append(" readonly");
        sb.Append(' ').Append(ReturnPart(m));
        AppendConstraints(sb, m.TypeParameters);
        return sb.ToString();
    }

    private static string ReturnPart(IMethodSymbol m)
    {
        string prefix = m.RefKind switch
        {
            RefKind.Ref => "ref ",
            RefKind.RefReadOnly => "ref readonly ",
            _ => "",
        };
        return prefix + m.ReturnType.ToDisplayString(TypeRef);
    }

    // ── Properties and events ────────────────────────────────────────────────

    private static string FormatProperty(IPropertySymbol p)
    {
        var sb = new StringBuilder("property ");
        if (p.IsIndexer)
        {
            sb.Append(p.ContainingType.ToDisplayString(TypeRef)).Append(".this[")
              .Append(Parameters(p.Parameters)).Append(']');
        }
        else
        {
            sb.Append(MemberName(p));
        }

        sb.Append(" : ").Append(AccessWord(p.DeclaredAccessibility));
        AppendMemberModifiers(sb, p);
        if (p.RefKind == RefKind.Ref) sb.Append(" ref");
        else if (p.RefKind == RefKind.RefReadOnly) sb.Append(" ref readonly");
        sb.Append(' ').Append(p.Type.ToDisplayString(TypeRef)).Append(" {");
        AppendAccessor(sb, p, p.GetMethod, "get");
        if (p.SetMethod != null)
            AppendAccessor(sb, p, p.SetMethod, p.SetMethod.IsInitOnly ? "init" : "set");
        sb.Append(" }");
        return sb.ToString();
    }

    private static void AppendAccessor(StringBuilder sb, IPropertySymbol p, IMethodSymbol? accessor, string word)
    {
        if (accessor == null || !IsExternallyVisible(accessor)) return;
        sb.Append(' ');
        if (accessor.DeclaredAccessibility != p.DeclaredAccessibility)
            sb.Append(AccessWord(accessor.DeclaredAccessibility)).Append(' ');
        if (accessor.IsReadOnly && !p.ContainingType.IsReadOnly && word == "get") sb.Append("readonly ");
        sb.Append(word).Append(';');
    }

    private static string FormatEvent(IEventSymbol e)
    {
        var sb = new StringBuilder("event ").Append(MemberName(e)).Append(" : ").Append(AccessWord(e.DeclaredAccessibility));
        AppendMemberModifiers(sb, e);
        sb.Append(' ').Append(e.Type.ToDisplayString(TypeRef));
        return sb.ToString();
    }

    // ── Shared pieces ────────────────────────────────────────────────────────

    private static string MemberName(ISymbol member) =>
        member.ContainingType.ToDisplayString(TypeRef) + "." + member.Name;

    private static void AppendMemberModifiers(StringBuilder sb, ISymbol member)
    {
        if (member.IsStatic) sb.Append(" static");
        if (member.IsAbstract) sb.Append(" abstract");
        if (member.IsVirtual) sb.Append(" virtual");
        if (member.IsOverride) sb.Append(" override");
        if (member.IsSealed) sb.Append(" sealed");
    }

    private static string Parameters(System.Collections.Immutable.ImmutableArray<IParameterSymbol> parameters) =>
        string.Join(", ", parameters.Select(Parameter));

    private static string Parameter(IParameterSymbol p)
    {
        var sb = new StringBuilder();
        if (p.IsThis) sb.Append("this ");
        if (p.IsParams) sb.Append("params ");
        switch (p.RefKind)
        {
            case RefKind.In: sb.Append("in "); break;
            case RefKind.Ref: sb.Append("ref "); break;
            case RefKind.Out: sb.Append("out "); break;
        }

        sb.Append(p.Type.ToDisplayString(TypeRef));
        if (p.HasExplicitDefaultValue)
            sb.Append(" = ").Append(Constant(p.ExplicitDefaultValue, defaultIfNullValueType: p.Type.IsValueType));
        return sb.ToString();
    }

    private static void AppendConstraints(StringBuilder sb, System.Collections.Immutable.ImmutableArray<ITypeParameterSymbol> typeParameters)
    {
        foreach (ITypeParameterSymbol tp in typeParameters)
        {
            var parts = new List<string>();
            if (tp.HasReferenceTypeConstraint) parts.Add("class");
            if (tp.HasUnmanagedTypeConstraint) parts.Add("unmanaged");
            else if (tp.HasValueTypeConstraint) parts.Add("struct");
            if (tp.HasNotNullConstraint) parts.Add("notnull");
            parts.AddRange(tp.ConstraintTypes.Select(c => c.ToDisplayString(TypeRef)));
            if (tp.HasConstructorConstraint) parts.Add("new()");
            if (parts.Count > 0)
                sb.Append(" where ").Append(tp.Name).Append(" : ").Append(string.Join(", ", parts));
        }
    }

    private static string AccessWord(Accessibility accessibility) => accessibility switch
    {
        Accessibility.Public => "public",
        Accessibility.Protected => "protected",
        Accessibility.ProtectedOrInternal => "protected internal",
        Accessibility.Internal => "internal",
        Accessibility.ProtectedAndInternal => "private protected",
        Accessibility.Private => "private",
        _ => accessibility.ToString().ToLowerInvariant(),
    };

    /// <summary>
    /// Culture-invariant, single-line rendering of a compile-time constant. Floats
    /// use the round-trip form so two values that differ in the last bit never
    /// print the same.
    /// </summary>
    internal static string Constant(object? value, bool defaultIfNullValueType = false) => value switch
    {
        null => defaultIfNullValueType ? "default" : "null",
        bool b => b ? "true" : "false",
        string s => "\"" + Escape(s) + "\"",
        char c => "'" + Escape(c.ToString()) + "'",
        float f => f.ToString("R", CultureInfo.InvariantCulture) + "f",
        double d => d.ToString("R", CultureInfo.InvariantCulture) + "d",
        decimal m => m.ToString(CultureInfo.InvariantCulture) + "m",
        IFormattable n => n.ToString(null, CultureInfo.InvariantCulture),
        _ => value.ToString() ?? "",
    };

    private static string Escape(string s)
    {
        var sb = new StringBuilder(s.Length);
        foreach (char c in s)
        {
            switch (c)
            {
                case '\\': sb.Append("\\\\"); break;
                case '"': sb.Append("\\\""); break;
                case '\'': sb.Append("\\'"); break;
                case '\n': sb.Append("\\n"); break;
                case '\r': sb.Append("\\r"); break;
                case '\t': sb.Append("\\t"); break;
                case '\0': sb.Append("\\0"); break;
                default:
                    if (char.IsControl(c) || char.IsSurrogate(c) || c > '~')
                        sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                    else
                        sb.Append(c);
                    break;
            }
        }

        return sb.ToString();
    }
}
