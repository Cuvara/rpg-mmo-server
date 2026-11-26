-- 004_economy_ops - character changeset receipts and cross-store outbox (ADR-34).
--
-- CANONICAL COPY. Embedded into the gameserver binary and applied by Migrator.ApplyAsync.
-- Ops copy that must stay byte-identical:
--   backend/deploy/db/migrations/gamestate/004_economy_ops.sql
-- MigratorTests.EmbeddedMigrations_MatchDeployCopies checks both copies.
-- init-gamestate.sql still describes 001 only.
--
-- Expand only: two new tables, no alteration of existing tables or data.
-- No foreign keys: receipts must survive deletion of a character or item, and
-- the reconciler needs its outbox even when a character is no longer present.
-- Locks: CREATE TABLE / CREATE INDEX only lock their own newly created tables.
-- Per-game scope remains one game-state database per game (ADR-33 D5).

CREATE TABLE IF NOT EXISTS character_changesets (
    operation_id    text PRIMARY KEY,
    character_id    text NOT NULL,
    reason          text NOT NULL,
    catalog_version bigint NOT NULL,
    entries         jsonb NOT NULL,
    result          jsonb NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS character_changesets_character_id_idx ON character_changesets (character_id);

CREATE TABLE IF NOT EXISTS economy_ops (
    operation_id    text PRIMARY KEY,
    character_id    text NOT NULL,
    user_id         text NOT NULL,
    reason          text NOT NULL,
    catalog_version bigint NOT NULL,
    changeset       jsonb NOT NULL,
    state           text NOT NULL CHECK (state IN ('pending', 'debited', 'done', 'failed')),
    first_side      text NOT NULL CHECK (first_side IN ('account', 'character')),
    attempts        integer NOT NULL DEFAULT 0,
    last_error      text,
    compensated     boolean NOT NULL DEFAULT false,
    lease_until     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS economy_ops_due_idx ON economy_ops (state, updated_at)
    WHERE state IN ('pending', 'debited');
