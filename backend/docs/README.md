# Backend docs index

Index of `backend/docs/`. Module-level docs live in each module's own `docs/`.

## Start here

- [ARCHITECTURE-DECISIONS.md](ARCHITECTURE-DECISIONS.md) — ADRs. **Authoritative**; older docs may be stale.
- [CORE_FLOW.md](CORE_FLOW.md) — end-to-end tech stack flow. **Partly stale**: predates the C# migration.
- [NETWORKING.md](NETWORKING.md) — transports, ports and how a client reaches a game server (ADR-32).
- [GAMEPLAY-CONTRACT.md](GAMEPLAY-CONTRACT.md) — what a developer must follow before adding core gameplay features.

## Packages and releases

- [PACKAGE-COMPATIBILITY.md](PACKAGE-COMPATIBILITY.md) — canonical package compatibility matrix: engine contract x SGL, netcode, dots, uitoolkit; support window.
- [PACKAGE-1.0-RC-PLAN.md](PACKAGE-1.0-RC-PLAN.md) — 1.0 RC plan, status Proposed.
- [RELEASE-RUNBOOK.md](RELEASE-RUNBOOK.md) — cross-repo release order, verification and rollback.

## Core status and readiness

- [CORE-COMPLETION.md](CORE-COMPLETION.md) — the gate before gameplay content.
- [CORE-BASELINE-V1.md](CORE-BASELINE-V1.md) — what gameplay may build on.
- [READINESS-GATES.md](READINESS-GATES.md) — provisional engineering gates for the gameplay-development phase.
- [READINESS-REVIEW.md](READINESS-REVIEW.md) — K1 go / no-go review for the rental sprint.
- [CURRENT-SERVER-FLOW-AUDIT.md](CURRENT-SERVER-FLOW-AUDIT.md) — read-only audit of the implemented architecture and runtime flow.
- [MULTI-GAME-CROSS-REVIEW.md](MULTI-GAME-CROSS-REVIEW.md) — ADR-33 multi-game cross-review.
- [CLIENT-SERVER-FLOW.drawio](CLIENT-SERVER-FLOW.drawio) — client/server flow diagram (draw.io source).

## Measurement and sizing

- [MEASUREMENT.md](MEASUREMENT.md) — how to measure things on this project.
- [BENCHMARK.md](BENCHMARK.md) — measured game-server capacity.
- [TIER-SIZING.md](TIER-SIZING.md) — draft customer tiers from measured cells only.
- [measurements/](measurements/) — raw records and logs of measurement runs.

## Security and transport crypto

- [ROADMAP-SECURITY.md](ROADMAP-SECURITY.md) — anti-cheat and transport confidentiality plan.
- [SEALED-FRAMING.md](SEALED-FRAMING.md) — normative wire format for realtime confidentiality.
- [TRANSPORT-CRYPTO-LIBRARY-SURVEY.md](TRANSPORT-CRYPTO-LIBRARY-SURVEY.md) — which pure-C# crypto library, surveyed and verified.
- [crypto-probe/](crypto-probe/) — IL2CPP crypto probe source.
- [tls-probe/](tls-probe/README.md) — IL2CPP TLS probe source and build harness.

## Operations

- [operations/](operations/) — operational procedures (e.g. [move-to-new-aws-account.md](operations/move-to-new-aws-account.md)).
