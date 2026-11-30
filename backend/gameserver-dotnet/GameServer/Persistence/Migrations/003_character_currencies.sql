-- 003_character_currencies - character-held balances and experience backfill (ADR-34).
--
-- CANONICAL COPY. Embedded into the gameserver binary and applied by Migrator.ApplyAsync.
-- Ops copy that must stay byte-identical:
--   backend/deploy/db/migrations/gamestate/003_character_currencies.sql
-- MigratorTests.EmbeddedMigrations_MatchDeployCopies checks the normalised copies.
-- init-gamestate.sql still describes 001 only.
--
-- Expand only (CD migrates before the new binary starts): add one table and copy
-- positive XP, keeping character_state.xp for old binaries. New saves dual-write
-- xp and the experience balance; dropping xp is a later contract migration.
-- Per-game scope remains one game-state database per game (ADR-33 D5).
--
-- Locks: CREATE TABLE takes ACCESS EXCLUSIVE on its new table; the foreign key
-- takes SHARE ROW EXCLUSIVE on character_state until this transaction commits.
-- The backfill reads character_state and inserts into the new table, so budget
-- the migration window for the character count and blocked character saves.

CREATE TABLE IF NOT EXISTS character_currencies (
    character_id text        NOT NULL REFERENCES character_state (character_id) ON DELETE CASCADE,
    currency_id  text        NOT NULL,
    amount       bigint      NOT NULL CHECK (amount >= 0),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (character_id, currency_id)
);

-- Reapplying the SQL never overwrites an existing balance. Zero and negative
-- legacy XP do not create rows; the old column remains the load fallback.
INSERT INTO character_currencies (character_id, currency_id, amount)
SELECT character_id, 'experience', xp FROM character_state WHERE xp > 0
ON CONFLICT (character_id, currency_id) DO NOTHING;
