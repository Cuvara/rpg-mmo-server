namespace Shared.GameLogic.Gameplay
{
    /// <summary>
    /// The result of a customer command handler (ADR-36): success, or a failure with a
    /// machine-readable error code. The engine treats every value it reads back as untrusted
    /// input and checks it before it acts.
    /// </summary>
    public readonly struct CommandOutcome
    {
        private readonly string? _error;

        private CommandOutcome(string error)
        {
            _error = error;
        }

        /// <summary>A successful outcome. <see cref="Error"/> is empty.</summary>
        public static CommandOutcome Ok => default;

        /// <summary>
        /// A failed outcome with error code <paramref name="error"/>. The engine accepts only a
        /// code that matches <c>^[a-z][a-z0-9_]{0,31}$</c>. A null code becomes the empty string,
        /// which the engine refuses.
        /// </summary>
        public static CommandOutcome Fail(string error) => new CommandOutcome(error ?? string.Empty);

        /// <summary>True when the handler succeeded.</summary>
        public bool IsOk => _error == null;

        /// <summary>The error code of a failed outcome; empty when <see cref="IsOk"/>.</summary>
        public string Error => _error ?? string.Empty;
    }
}
