# Changelog — Backend

Cross-module backend documentation and contracts. Module changes are logged in the module's own `CHANGELOG.md`.
Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed
- `docs/RELEASE-RUNBOOK.md`: status moved from "PROPOSED, NOT DRILLED" to DRILLED 2026-12-10 after the J3 release drill, with links to `deploy/docs/drills/2026-12-10-release-rollback.md` and `2026-12-10-release-verification.md`, and an explicit list of what stays undrilled (fresh tag push, `npm publish`, GitHub Release cut, client pin-bump PR, Unity batch resolution and client build, a release that carries a migration). Steps the drill proved wrong were corrected: the client-pin rollback is a `git revert` including the DOTS Sample copy, not a two-file re-pin (draft PR #191, run 48552833634); the server image rollback on the manual VM stack pins image IDs and `prev-<sha>` tags because local builds have no registry digest and lose their image when `:dev` moves, and it edits `.env` because a command-line `GATEWAY_IMAGE` is overridden; `./stack.sh health` can read a stale registry entry; a release stops Nakama during the image build. The §4 compatibility matrix is refreshed to the current pins (`sgl-v0.10.0`, Netcode `v0.53.0`, UnityDots `v0.35.0`, UIToolkit `v0.10.0`, client `33d1441`). Open items recorded: `sgl-v0.10.0` has no `## [0.10.0]` CHANGELOG heading and `verify-sgl-tag.yml` does not check it; the tag is not on `origin/main`; Netcode `origin/main` is stale at `88278a6`.
