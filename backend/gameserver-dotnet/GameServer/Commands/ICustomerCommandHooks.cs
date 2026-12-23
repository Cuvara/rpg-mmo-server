using Shared.GameLogic.EngineHooks;
using Shared.GameLogic.Gameplay;

namespace GameServer.Commands;

/// <summary>
/// The engine's view of <see cref="CommandHooks"/> (ADR-36 decision 2). The parameter shapes
/// are those of the static hooks. Production uses <see cref="StaticCommandHooks"/>; tests
/// install a fake through <see cref="CommandRouter.UseCustomerHooks"/>.
/// </summary>
internal interface ICustomerCommandHooks
{
    /// <summary>Whether customer request <paramref name="opcode"/> is handled. Boot only.</summary>
    bool IsRegistered(uint opcode);

    /// <summary>Rate class 0-7 of a registered opcode. Boot only.</summary>
    int RateClass(uint opcode);

    /// <summary>The limit of one rate class. Boot only.</summary>
    void RateLimit(int rateClass, out int burst, out int refillPerMinute);

    /// <summary>Runs one admitted customer request on the connection's worker.</summary>
    CommandOutcome Handle(uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply);
}

/// <summary>
/// Production <see cref="ICustomerCommandHooks"/>: forwards to the static
/// <see cref="CommandHooks"/> members. This is the only engine reference to
/// <see cref="CommandHooks"/>.
/// </summary>
internal sealed class StaticCommandHooks : ICustomerCommandHooks
{
    /// <summary>The one instance.</summary>
    public static readonly StaticCommandHooks Instance = new();

    private StaticCommandHooks()
    {
    }

    /// <inheritdoc />
    public bool IsRegistered(uint opcode) => CommandHooks.IsRegistered(opcode);

    /// <inheritdoc />
    public int RateClass(uint opcode) => CommandHooks.RateClass(opcode);

    /// <inheritdoc />
    public void RateLimit(int rateClass, out int burst, out int refillPerMinute) =>
        CommandHooks.RateLimit(rateClass, out burst, out refillPerMinute);

    /// <inheritdoc />
    public CommandOutcome Handle(uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply) =>
        CommandHooks.Handle(opcode, payload, in context, ref reply);
}
