using Microsoft.Extensions.Logging;
using Shared.GameLogic.Gameplay;

namespace GameServer.Commands;

/// <summary>
/// The boot-time table of customer commands (ADR-36 decision 2): for each customer request
/// opcode a registered flag and a rate class, for each rate class a limit. Built once, read
/// with an array lookup; customer code never runs on the read loop.
/// </summary>
internal sealed class CustomerCommandTable
{
    private const int OpcodeCount = (int)(GameplayOpcodes.LastCustomerRequest - GameplayOpcodes.FirstCustomerRequest + 1);

    private readonly bool[] _registered = new bool[OpcodeCount];
    private readonly byte[] _rateClass = new byte[OpcodeCount];

    private CustomerCommandTable(ICustomerCommandHooks hooks)
    {
        Hooks = hooks;
        Burst = new int[CommandLimits.RateClasses];
        RefillPerMinute = new int[CommandLimits.RateClasses];
    }

    /// <summary>The hooks this table was built from; read together with the table.</summary>
    public ICustomerCommandHooks Hooks { get; }

    /// <summary>How many customer opcodes are registered.</summary>
    public int RegisteredCount { get; private set; }

    /// <summary>Burst of each rate class (clamped). Unused classes hold the engine ceiling.</summary>
    public int[] Burst { get; }

    /// <summary>Refill per minute of each rate class (clamped). Unused classes hold the engine ceiling.</summary>
    public int[] RefillPerMinute { get; }

    /// <summary>True when <paramref name="opcode"/> is a registered customer request; gives its rate class.</summary>
    public bool TryGetRateClass(uint opcode, out int rateClass)
    {
        if (opcode >= GameplayOpcodes.FirstCustomerRequest && opcode <= GameplayOpcodes.LastCustomerRequest)
        {
            int index = (int)(opcode - GameplayOpcodes.FirstCustomerRequest);
            if (_registered[index])
            {
                rateClass = _rateClass[index];
                return true;
            }
        }

        rateClass = 0;
        return false;
    }

    /// <summary>
    /// Builds the table. Throws <see cref="InvalidOperationException"/>, naming the opcode or
    /// class and the value, when a hook throws, a rate class is outside 0-7 or a limit is below 1.
    /// A limit above the engine ceiling is clamped and logged at Warning.
    /// </summary>
    public static CustomerCommandTable Build(ICustomerCommandHooks hooks, ILogger logger)
    {
        var table = new CustomerCommandTable(hooks);
        bool[] classUsed = new bool[CommandLimits.RateClasses];

        for (int i = 0; i < OpcodeCount; i++)
        {
            uint opcode = GameplayOpcodes.FirstCustomerRequest + (uint)i;
            bool registered;
            try
            {
                registered = hooks.IsRegistered(opcode);
            }
            catch (Exception ex)
            {
                throw new InvalidOperationException(
                    $"CommandHooks.IsRegistered({opcode}) threw {ex.GetType().Name}: {ex.Message}", ex);
            }

            if (!registered) continue;

            int rateClass;
            try
            {
                rateClass = hooks.RateClass(opcode);
            }
            catch (Exception ex)
            {
                throw new InvalidOperationException(
                    $"CommandHooks.RateClass({opcode}) threw {ex.GetType().Name}: {ex.Message}", ex);
            }

            if (rateClass < 0 || rateClass >= CommandLimits.RateClasses)
            {
                throw new InvalidOperationException(
                    $"CommandHooks.RateClass({opcode}) returned {rateClass}; it must be 0-{CommandLimits.RateClasses - 1}");
            }

            table._registered[i] = true;
            table._rateClass[i] = (byte)rateClass;
            classUsed[rateClass] = true;
            table.RegisteredCount++;
        }

        for (int c = 0; c < CommandLimits.RateClasses; c++)
        {
            if (!classUsed[c])
            {
                table.Burst[c] = CommandLimits.BurstCapacity;
                table.RefillPerMinute[c] = CommandLimits.ClassRefillCeilingPerMinute;
                continue;
            }

            int burst;
            int refill;
            try
            {
                hooks.RateLimit(c, out burst, out refill);
            }
            catch (Exception ex)
            {
                throw new InvalidOperationException(
                    $"CommandHooks.RateLimit({c}) threw {ex.GetType().Name}: {ex.Message}", ex);
            }

            if (burst < 1 || refill < 1)
            {
                throw new InvalidOperationException(
                    $"CommandHooks.RateLimit({c}) returned burst {burst} and refillPerMinute {refill}; both must be at least 1");
            }

            if (burst > CommandLimits.BurstCapacity)
            {
                logger.LogWarning("CommandHooks.RateLimit({RateClass}) burst {Burst} is above the engine ceiling; clamped to {Ceiling}",
                    c, burst, CommandLimits.BurstCapacity);
                burst = CommandLimits.BurstCapacity;
            }

            if (refill > CommandLimits.ClassRefillCeilingPerMinute)
            {
                logger.LogWarning("CommandHooks.RateLimit({RateClass}) refillPerMinute {Refill} is above the engine ceiling; clamped to {Ceiling}",
                    c, refill, CommandLimits.ClassRefillCeilingPerMinute);
                refill = CommandLimits.ClassRefillCeilingPerMinute;
            }

            table.Burst[c] = burst;
            table.RefillPerMinute[c] = refill;
        }

        logger.LogInformation("Customer commands: {Count} opcode(s) registered in {First}-{Last}",
            table.RegisteredCount, GameplayOpcodes.FirstCustomerRequest, GameplayOpcodes.LastCustomerRequest);
        return table;
    }
}
