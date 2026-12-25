using System.Text.Json;
using Shared.GameLogic.Components;
using Shared.GameLogic.Systems;
using Shared.GameLogic.World;

namespace Shared.GameLogic.Tests;

/// <summary>
/// Plumbing for the golden vectors shipped in the SGL package's <c>GoldenVectors/</c>
/// (ADR-10): the fixture schema, the IEEE-754 hex encoding and the fixture directory.
///
/// <para>
/// The replay tests read these vectors; they never write them. Seven files (vec2,
/// movement, combat, validation, motor3d, projectile, hitbox_rewind) can be regenerated
/// from the current rules by <c>Generator/GoldenVectorRegenerator</c> (test
/// <c>Regenerate</c>), which is skipped unless <c>SGL_GOLDEN_REGEN=1</c> and writes to
/// <c>SGL_GOLDEN_OUT</c> when set, else to the package <c>GoldenVectors/</c>. Run it
/// through <c>SglTools/sgl-golden.sh</c>. <c>aoi.json</c>, <c>snapshot_merger.json</c>,
/// <c>command_opcodes.json</c> and <c>custom_fields.json</c> have no generator and stay
/// replay-only. A change to game logic that a vector covers
/// makes the replay fail here, which is the point: client prediction and the
/// authoritative simulation must keep producing the same bits. Regenerate the vectors,
/// review the diff, and commit them with the rule change.
/// </para>
/// </summary>
internal static class GoldenVectors
{
    /// <summary>
    /// The SGL package's <c>GoldenVectors</c> folder. The platform project file bakes the
    /// path into the assembly (metadata <c>SglGoldenVectors</c>, from <c>SglPath</c> in
    /// <c>platform/Directory.Build.props</c>), so the tests read the same package the
    /// build compiled.
    /// </summary>
    public static string Directory
    {
        get
        {
            string? dir = typeof(GoldenVectors).Assembly
                .GetCustomAttributes(typeof(System.Reflection.AssemblyMetadataAttribute), false)
                .Cast<System.Reflection.AssemblyMetadataAttribute>()
                .Where(a => a.Key == "SglGoldenVectors")
                .Select(a => a.Value)
                .FirstOrDefault();

            if (string.IsNullOrEmpty(dir))
                throw new InvalidOperationException("assembly metadata SglGoldenVectors is missing (build with the platform project file)");
            if (!System.IO.Directory.Exists(dir))
                throw new DirectoryNotFoundException("golden vectors not found: " + dir + " (check SglPath)");
            return dir;
        }
    }

    public static string PathTo(string file) => Path.Combine(Directory, file);

    // Floats are stored as their exact bit pattern, never as decimal text: decimal text
    // does not round-trip identically through two serializers, and a tolerance would not
    // test the property these vectors protect (ADR-10 decision 4).

    public static string Hex(float value) =>
        "0x" + unchecked((uint)BitConverter.SingleToInt32Bits(value)).ToString("X8");

    public static float Float(string hex)
    {
        if (hex == null) throw new ArgumentNullException(nameof(hex));
        string digits = hex.StartsWith("0x", StringComparison.OrdinalIgnoreCase) ? hex.Substring(2) : hex;
        return BitConverter.Int32BitsToSingle(unchecked((int)Convert.ToUInt32(digits, 16)));
    }

    /// <summary>
    /// Bit-exact float comparison. <c>==</c> would call NaN != NaN and 0f == -0f, both of
    /// which are divergences worth failing on.
    /// </summary>
    public static void AssertBitEqual(string expectedHex, float actual, string because)
    {
        int expectedBits = unchecked((int)Convert.ToUInt32(expectedHex.Substring(2), 16));
        int actualBits = BitConverter.SingleToInt32Bits(actual);
        if (expectedBits != actualBits)
        {
            throw new Xunit.Sdk.XunitException(
                $"{because}: expected {expectedHex} ({Float(expectedHex)}), got {Hex(actual)} ({actual})");
        }
    }

    private static readonly JsonSerializerOptions ReadOptions = new()
    {
        IncludeFields = true,
        ReadCommentHandling = JsonCommentHandling.Disallow,
    };

    /// <summary>Loads the <c>cases</c> array of a flat fixture file.</summary>
    public static T[] Load<T>(string file)
    {
        string json = File.ReadAllText(PathTo(file));
        var doc = JsonSerializer.Deserialize<CaseFile<T>>(json, ReadOptions)
                  ?? throw new InvalidDataException(file + " deserialized to null");
        if (doc.cases == null || doc.cases.Length == 0)
            throw new InvalidDataException(file + " has no cases");
        return doc.cases;
    }

    private sealed class CaseFile<T>
    {
        // Assigned by the deserializer only.
        public T[]? cases = null;
    }
}

// ── Fixture schema ───────────────────────────────────────────────────────────
// Public fields, flat, no properties: the subset Unity's JsonUtility binds.

/// <summary>One <c>MovementSystem.TryMove</c> vector.</summary>
public sealed class MovementCase
{
    public string name = "";
    public string posX = "";
    public string posY = "";
    public string moveX = "";
    public string moveY = "";
    public string speed = "";
    public string dt = "";
    public string minX = "";
    public string minY = "";
    public string maxX = "";
    public string maxY = "";
    public bool dead;
    public string expectedResult = "";
    public string expectedX = "";
    public string expectedY = "";
}

/// <summary>
/// One combat vector. <c>kind</c> selects the operation: <c>damage</c>
/// (CalculateDamage), <c>death</c> (HandleDeath), <c>validate_attack</c>
/// (ValidateAttack) or <c>simultaneous_kill</c>. Fields a kind does not use are zero.
/// </summary>
public sealed class CombatCase
{
    public string name = "";
    public string kind = "";

    // damage
    public int attackerAttack;
    public int defenderDefense;
    public int expectedDamage;

    // death
    public int hp;
    public bool alreadyDead;
    public bool expectedDied;
    public int expectedHp;
    public bool expectedDead;

    // validate_attack
    public string attackerX = "";
    public string attackerY = "";
    public string targetX = "";
    public string targetY = "";
    public bool targetDead;
    public long currentTick;
    public long cooldownUntilTick;
    public bool expectedValid;

    /// <summary>
    /// Empty when the operation is valid. Otherwise the leading, float-free part of the
    /// error message (the range error embeds a formatted distance).
    /// </summary>
    public string expectedErrorPrefix = "";

    // simultaneous_kill
    public int attackerHp;
    public int targetHp;
    public int targetAttack;
    public int attackerDefense;
    public int expectedAttackerHp;
    public int expectedTargetHp;
    public bool expectedAttackerDead;
    public bool expectedTargetDead;
}

/// <summary>One <c>Vec2</c> vector, aimed at the <c>MathF.Sqrt</c> call sites.</summary>
public sealed class Vec2Case
{
    public string name = "";
    public string ax = "";
    public string ay = "";
    public string bx = "";
    public string by = "";
    public string expectedSqrMagnitudeA = "";
    public string expectedMagnitudeA = "";
    public string expectedNormalizedX = "";
    public string expectedNormalizedY = "";
    public string expectedDistanceSq = "";
    public string expectedDistance = "";
}

/// <summary>One <c>ValidationLogic.ValidateInput</c> vector.</summary>
public sealed class ValidationCase
{
    public string name = "";
    public bool dead;
    public string moveX = "";
    public string moveY = "";
    public string attackTargetId = "";
    public bool targetPresent;
    public string attackerX = "";
    public string attackerY = "";
    public string targetX = "";
    public string targetY = "";
    public bool targetDead;
    public long currentTick;
    public long cooldownUntilTick;
    public bool expectedValid;
    public string expectedErrorPrefix = "";
}

/// <summary>
/// Geometry fields every 3D case carries. Boxes are
/// <c>"minX,minY,minZ,maxX,maxY,maxZ;..."</c> and heightfield samples <c>"h0,h1,..."</c>,
/// every number a hex float, so a case rebuilds its own world.
/// </summary>
public class GeometryFields
{
    public string minX = "", minY = "", maxX = "", maxY = "";
    public string boxes = "";
    public string hfOriginX = "", hfOriginY = "", hfCell = "";
    public int hfCols, hfRows;
    public string hfHeights = "";
}

/// <summary>
/// One <c>CharacterMotor.Step</c> scenario: the same input applied for <c>ticks</c>
/// steps, jump held for the first <c>jumpTicks</c>.
/// </summary>
public sealed class MotorCase : GeometryFields
{
    public string name = "";
    // params
    public string gravity = "", jumpSpeed = "", stepHeight = "", maxSlopeRise = "", capsuleRadius = "", capsuleHeight = "";
    // initial state
    public string posX = "", posY = "", posZ = "", velZ = "";
    public bool grounded;
    // input
    public string moveX = "", moveY = "", speed = "", dt = "";
    public int ticks;
    public int jumpTicks;
    // expected (after the last tick)
    public string expectedResult = "";
    public string expectedX = "", expectedY = "", expectedZ = "", expectedVelZ = "";
    public bool expectedGrounded;
}

/// <summary>
/// One projectile vector. <c>kind</c> selects the operation: <c>spawn</c>, <c>step</c>,
/// <c>segment_capsule</c> or <c>sweep</c>. Fields a kind does not use are empty / zero.
/// </summary>
public sealed class ProjectileCase : GeometryFields
{
    public string name = "";
    public string kind = "";
    // operands
    public string ax = "", ay = "", az = "";
    public string bx = "", by = "", bz = "";
    public string cx = "", cy = "", cz = "";
    public string speed = "", radius = "", range = "", dt = "";
    public string capsuleRadius = "", capsuleHeight = "";
    public int ticks;
    // expected
    public bool expectedOk;
    public bool expectedHitWorld;
    public int expectedTicks;
    public string expectedX = "", expectedY = "", expectedZ = "";
    public string expectedVx = "", expectedVy = "", expectedVz = "";
    public string expectedRemaining = "";
    public string expectedT = "";
}

/// <summary>One lag-compensation vector: <c>kind</c> is <c>clamp</c> or <c>interp</c>.</summary>
public sealed class HitboxCase
{
    public string name = "";
    public string kind = "";
    public long currentTick;
    public long renderTick;
    public string renderAlpha = "";
    public int tickRate;
    public int maxRewindMs;
    public string ax = "", ay = "", az = "";
    public string bx = "", by = "", bz = "";
    public bool hasNext;
    public long expectedTick;
    public string expectedAlpha = "";
    public bool expectedFound;
    public string expectedX = "", expectedY = "", expectedZ = "";
}

/// <summary>Shared replay drivers for the 3D vectors (map rebuild, motor loop, projectile loop).</summary>
internal static class World3DDrivers
{
    private static StaticBox[] DecodeBoxes(string s)
    {
        if (string.IsNullOrEmpty(s)) return Array.Empty<StaticBox>();
        string[] parts = s.Split(';');
        var boxes = new StaticBox[parts.Length];
        for (int i = 0; i < parts.Length; i++)
        {
            string[] v = parts[i].Split(',');
            if (v.Length != 6) throw new InvalidDataException("box needs 6 values: " + parts[i]);
            boxes[i] = new StaticBox(
                GoldenVectors.Float(v[0]), GoldenVectors.Float(v[1]), GoldenVectors.Float(v[2]),
                GoldenVectors.Float(v[3]), GoldenVectors.Float(v[4]), GoldenVectors.Float(v[5]));
        }

        return boxes;
    }

    private static float[] DecodeFloats(string s) =>
        string.IsNullOrEmpty(s) ? Array.Empty<float>() : s.Split(',').Select(GoldenVectors.Float).ToArray();

    /// <summary>Rebuild the map a case describes.</summary>
    public static MapGeometry Geometry(GeometryFields c)
    {
        var bounds = new MapBounds(
            GoldenVectors.Float(c.minX), GoldenVectors.Float(c.minY),
            GoldenVectors.Float(c.maxX), GoldenVectors.Float(c.maxY));

        HeightField? hf = null;
        if (!string.IsNullOrEmpty(c.hfHeights))
        {
            hf = new HeightField(
                GoldenVectors.Float(c.hfOriginX), GoldenVectors.Float(c.hfOriginY), GoldenVectors.Float(c.hfCell),
                c.hfCols, c.hfRows, DecodeFloats(c.hfHeights));
        }

        return new MapGeometry(bounds, hf, DecodeBoxes(c.boxes), null, null);
    }

    public static MotorParams Params(MotorCase c) => new MotorParams
    {
        Gravity = GoldenVectors.Float(c.gravity),
        JumpSpeed = GoldenVectors.Float(c.jumpSpeed),
        StepHeight = GoldenVectors.Float(c.stepHeight),
        MaxSlopeRise = GoldenVectors.Float(c.maxSlopeRise),
        CapsuleRadius = GoldenVectors.Float(c.capsuleRadius),
        CapsuleHeight = GoldenVectors.Float(c.capsuleHeight),
    };

    /// <summary>The same input for <c>ticks</c> steps, jump held for the first <c>jumpTicks</c>.</summary>
    public static MoveResult RunMotor(MotorCase c, out MotorState state)
    {
        MapGeometry geo = Geometry(c);
        MotorParams p = Params(c);
        state = new MotorState(
            new Vec3(GoldenVectors.Float(c.posX), GoldenVectors.Float(c.posY), GoldenVectors.Float(c.posZ)),
            GoldenVectors.Float(c.velZ), c.grounded);
        float mx = GoldenVectors.Float(c.moveX);
        float my = GoldenVectors.Float(c.moveY);
        float speed = GoldenVectors.Float(c.speed);
        float dt = GoldenVectors.Float(c.dt);

        MoveResult result = MoveResult.None;
        for (int i = 0; i < c.ticks; i++)
        {
            result = CharacterMotor.Step(state, mx, my, i < c.jumpTicks, speed, dt, geo, p, out MotorState next);
            state = next;
        }

        return result;
    }

    /// <summary>Steps a projectile until it dies or <c>ticks</c> run out; returns ticks executed.</summary>
    public static int RunProjectile(ProjectileCase c, out ProjectileState state, out bool alive, out bool hitWorld)
    {
        MapGeometry geo = Geometry(c);
        state = new ProjectileState(
            new Vec3(GoldenVectors.Float(c.ax), GoldenVectors.Float(c.ay), GoldenVectors.Float(c.az)),
            new Vec3(GoldenVectors.Float(c.bx), GoldenVectors.Float(c.by), GoldenVectors.Float(c.bz)),
            GoldenVectors.Float(c.radius), GoldenVectors.Float(c.range));
        float dt = GoldenVectors.Float(c.dt);
        alive = true;
        hitWorld = false;
        int executed = 0;
        while (alive && executed < c.ticks)
        {
            alive = ProjectileLogic.Step(state, dt, geo, out ProjectileState next, out hitWorld);
            state = next;
            executed++;
        }

        return executed;
    }

    /// <summary>Record a (and b when <c>hasNext</c>) in a fresh history, then sample it.</summary>
    public static bool RunInterp(HitboxCase c, out Vec3 pos)
    {
        var history = new HitboxHistory(c.tickRate, 4, c.maxRewindMs);
        ulong t = (ulong)c.renderTick;
        history.Record(t, 7, new Vec3(GoldenVectors.Float(c.ax), GoldenVectors.Float(c.ay), GoldenVectors.Float(c.az)));
        if (c.hasNext)
            history.Record(t + 1, 7, new Vec3(GoldenVectors.Float(c.bx), GoldenVectors.Float(c.by), GoldenVectors.Float(c.bz)));
        return history.TryGetAt(7, t, GoldenVectors.Float(c.renderAlpha), out pos);
    }
}

/// <summary>
/// One customer-opcode vector (ADR-36). <c>kind</c> selects the operation:
/// <c>range</c> (the four <c>GameplayOpcodes</c> predicates over <c>opcode</c>) or
/// <c>push</c> (<c>CommandReply.TryAddPush</c> after <c>priorPushes</c> accepted pushes).
/// Fields the kind does not use are zero. Push payload byte <c>i</c> is <c>(byte)(i * 7 + 1)</c>.
/// </summary>
public sealed class CommandOpcodeCase
{
    public string name = "";
    public string kind = "";

    // range
    public long opcode;
    public bool expectedIsCustomerRequest;
    public bool expectedIsCustomerPush;
    public bool expectedIsKnownRequest;
    public bool expectedIsKnownPush;

    // push
    public int pushBufferLength;
    public int maxPushes;
    public int priorPushes;
    public int priorPayloadLength;
    public long pushOpcode;
    public int payloadLength;
    public bool expectedAccepted;
    public int expectedPushCount;
}
