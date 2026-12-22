using System.Globalization;
using System.Reflection;
using System.Text;
using Shared.GameLogic.Tests;

namespace Shared.GameLogic.Tests.Generator;

/// <summary>
/// The hand-written fixture writer used by the engine generators. Keeping the writer
/// here avoids depending on a serializer whose formatting or field ordering can drift.
/// </summary>
internal static class GoldenVectorWriter
{
    private static readonly string[] MotorFieldOrder =
    {
        "name", "minX", "minY", "maxX", "maxY", "boxes", "hfOriginX", "hfOriginY", "hfCell",
        "hfCols", "hfRows", "hfHeights", "gravity", "jumpSpeed", "stepHeight", "maxSlopeRise",
        "capsuleRadius", "capsuleHeight", "posX", "posY", "posZ", "velZ", "grounded", "moveX",
        "moveY", "speed", "dt", "ticks", "jumpTicks", "expectedResult", "expectedX", "expectedY",
        "expectedZ", "expectedVelZ", "expectedGrounded",
    };

    private static readonly string[] ProjectileFieldOrder =
    {
        "name", "kind", "minX", "minY", "maxX", "maxY", "boxes", "hfOriginX", "hfOriginY", "hfCell",
        "hfCols", "hfRows", "hfHeights", "ax", "ay", "az", "bx", "by", "bz", "cx", "cy", "cz",
        "speed", "radius", "range", "dt", "capsuleRadius", "capsuleHeight", "ticks", "expectedOk",
        "expectedHitWorld", "expectedTicks", "expectedX", "expectedY", "expectedZ", "expectedVx",
        "expectedVy", "expectedVz", "expectedRemaining", "expectedT",
    };

    public static string Serialize<T>(IEnumerable<T> cases)
    {
        var sb = new StringBuilder();
        sb.Append("{\n  \"cases\": [\n");
        // MotorCase and ProjectileCase put geometry fields in a shared base class,
        // whereas the engine classes declare those fields inline after name/kind.
        // Keep an explicit engine order for those two types and fail loudly if the
        // template schema changes; the other case types use typeof(T).GetFields().
        FieldInfo[] fields = FieldsFor<T>();
        bool firstCase = true;
        foreach (T c in cases)
        {
            if (!firstCase) sb.Append(",\n");
            firstCase = false;
            sb.Append("    {");
            bool firstField = true;
            foreach (var f in fields)
            {
                if (!firstField) sb.Append(',');
                firstField = false;
                sb.Append("\n      \"").Append(f.Name).Append("\": ");
                object? value = f.GetValue(c);
                switch (value)
                {
                    case null:
                        sb.Append("\"\"");
                        break;
                    case string s:
                        sb.Append('"').Append(s.Replace("\\", "\\\\").Replace("\"", "\\\"")).Append('"');
                        break;
                    case bool b:
                        sb.Append(b ? "true" : "false");
                        break;
                    default:
                        sb.Append(Convert.ToString(value, CultureInfo.InvariantCulture));
                        break;
                }
            }

            sb.Append("\n    }");
        }

        sb.Append("\n  ]\n}\n");
        return sb.ToString();
    }

    private static FieldInfo[] FieldsFor<T>()
    {
        Type type = typeof(T);
        string[]? expected = type == typeof(MotorCase)
            ? MotorFieldOrder
            : type == typeof(ProjectileCase) ? ProjectileFieldOrder : null;
        if (expected == null)
            return type.GetFields();

        FieldInfo[] actual = type.GetFields(BindingFlags.Public | BindingFlags.Instance);
        var byName = actual.ToDictionary(f => f.Name, StringComparer.Ordinal);
        if (actual.Length != expected.Length || expected.Distinct(StringComparer.Ordinal).Count() != expected.Length ||
            expected.Any(name => !byName.ContainsKey(name)))
        {
            throw new InvalidDataException(
                $"{type.Name} fields differ from the engine schema; update the generator order only after reviewing the case class.");
        }

        return expected.Select(name => byName[name]).ToArray();
    }
}
