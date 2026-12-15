# Migration release and rollback drill, 2026-12-16

Target: cloud test VM `<vm>`, manual compose project `rpg-mmo-meta` only,
`~/rpg-mmo-server/backend/deploy`. All measurements use UTC. The filename uses
the operator's local date (UTC+7). All measured times below fall on **2026-12-15
UTC**. **VM migration drill: PASS; VM restored and hold cleared.**

## 1. Expected values (written before the first VM change)

Prepared before taking the hold or creating any VM file. Read-only discovery
will supply exact baseline identities; every mutation must retain that baseline.

| Step | Expected time / bound | Expected game-state schema | Expected Nakama schema | Expected image IDs / revisions |
|---|---|---|---|---|
| Hold | Wait for existing CD and other owners; expires now + 2 h | Unchanged (anticipated 4) | Unchanged; read actual migration table | Original running containers; capture IDs and revision labels before tagging |
| Baseline and backup | 1-3 min | Versions 1-4, max 4; abort/reassess if different | Capture full version rows | Tag running image IDs `prev-<sha>`; never tag `:dev` as a substitute |
| Build additive migration 005 | 2-8 min; no serving outage during build | Still 4 until image boots | Unchanged | New drill-only gateway/game-server tags with checkout revision label; distinct game-server ID containing embedded 005 |
| Release | 5-60 s plus approximately 35-45 s smoke | Max 5; `005_drill_additive`; nullable column plus new table | Unchanged | Both drill tags, captured immutable IDs and revision labels |
| Rollback | 5-60 s plus approximately 35-45 s smoke | Remains 5; exact unknown-newer-version warning expected | Unchanged | Original captured image IDs via `prev-<sha>`; sealed smoke 10 passed, 0 failed, 0 skipped, including player save/reload |
| Roll forward | 5-60 s plus approximately 35-45 s smoke | Remains 5 | Unchanged | Drill image IDs again; sealed smoke 10 passed, 0 failed, 0 skipped |
| Restore | 1-3 min | Original max (anticipated 4), 005 objects and history row removed together | Original rows unchanged | Original `.env` byte hash and original image IDs; health 5/5; CD/studio container IDs and start times unchanged |
| Clear hold | After all restoration checks | Original versions | Original versions | No drill branch/images/temp files; `prev-` tags retained |

Each timed step records runner busy state, active/parked jobs and `uptime` /
`free -m`. No suite is run in this implementation session; live sealed smoke is
part of the explicitly assigned drill. Addresses, secrets, webhook values and
`.env` content must never enter this record or its evidence.

## 2. Result summary

| Step | Result | UTC start–end | Smoke run ID |
|---|---|---|---|
| Hold and baseline | PASS; CD completed, hold confirmed, baseline recorded, backup complete | 20:13:58–20:14:34 | - |
| Baseline smoke | PASS, 10 passed / 0 failed / 0 skipped, schema 4 | 20:14:56–20:15:31 | `mig-baseline-smoke-20261215T201530Z` |
| Drill image build | PASS; gateway 1.928 s, NativeAOT gameserver 165.863 s | 20:15:54–20:18:43 | - |
| Release migration 005 | PASS; stack health 5/5, schema 4→5 | 20:19:07–20:19:14 | - |
| Release smoke | PASS, 10 / 0 / 0, schema 5 | 20:19:39–20:20:14 | `mig-release-smoke-20261215T202013Z` |
| Rollback to previous images | PASS; stack health 5/5, schema stayed 5 | 20:20:44–20:20:51 | - |
| Rollback smoke / persistence | PASS, 10 / 0 / 0; player row saved and reloaded | 20:21:16–20:21:51 | `mig-rollback-smoke-20261215T202150Z` |
| Roll forward | PASS; stack health 5/5, schema stayed 5 | 20:23:36–20:23:43 | - |
| Roll-forward smoke | PASS, 10 / 0 / 0, schema 5 | 20:24:07–20:24:42 | `mig-rollforward-smoke-20261215T202441Z` |
| Restore and cleanup | PASS; original state and objects restored | 20:25:54–20:26:01 | - |
| Hold clear | PASS; health 5/5 and both paths absent | 20:26:31–20:26:32 | - |

Each smoke used sealed Protobuf/KCP with `--require-db`, and each had ten legs:
Nakama health, device auth, gateway token RPC, gateway auth, game join, Nakama
account, Nakama profile, game-state migrations, player row and reload. No smoke
leg was skipped. The rollback player row was written by the previous image and
reloaded at the persisted position (`x=5.6137`).

## 3. Measured values and evidence

### 3.1 Hold, runners and host load

The shared hold was taken at `/var/lib/rpg-deploy-control/deploy-hold` as
`owner=s4-d-migration-drill`, `task=migration-drill`, expiry 22:13:58Z;
`/home/gha-runner/deploy-hold` was absent. It was cleared at 20:26:32Z and both
paths were absent. Every CD snapshot from hold through clear showed no unfinished
CD job; **0 jobs parked** by this hold. From release through clear, organization
runner reads showed `cuvara-vm-1` and `cuvara-vm-2` online/busy and
`oracle-a1-test-cloud` online/not busy. Read-only process-environment allowlists
identified StudioHub run `49633332414` job `e2e` and run `49633351064` job `test`.
No runner process was changed. Earlier phases queried the repository runner
endpoint, which returned an empty list because these are inherited organization
runners: busy/job detail for hold, baseline, baseline smoke and build is
**NOT_MEASURED**. This was corrected to the organization endpoint before release;
do not infer idle runners from those early empty lists.

| Phase | Host load average before → after (1 / 5 / 15 min) |
|---|---|
| Hold | 8.19/7.41/6.15 → 8.42/7.47/6.17 |
| Baseline | 8.76/7.66/6.27 → 8.62/7.65/6.28 |
| Baseline smoke | 5.96/7.10/6.13 → 3.70/6.39/5.93 |
| Build | 2.65/5.98/5.80 → 2.26/4.65/5.34 |
| Release | 1.49/4.28/5.20 → 2.49/4.44/5.24 |
| Release smoke | 1.71/4.10/5.11 → 2.22/3.99/5.03 |
| Rollback | 1.41/3.62/4.88 → 1.30/3.56/4.85 |
| Rollback smoke | 0.87/3.23/4.70 → 0.77/2.95/4.55 |
| Roll forward | 0.21/2.09/4.07 → 0.19/2.05/4.04 |
| Roll-forward smoke | 0.83/2.06/3.99 → 0.46/1.83/3.85 |
| Restore | 0.14/1.45/3.56 → 0.28/1.43/3.53 |
| Clear hold | 0.17/1.29/3.42 → 0.17/1.29/3.42 |

`free -m` reports 7,776 MiB total throughout. Available memory before→after:
hold 2,923→2,866; baseline 4,562→5,234; baseline smoke 5,489→5,495; build
5,511→5,407; release 5,501→5,480; release smoke 5,537→5,499; rollback
5,518→5,494; rollback smoke 5,536→5,506; roll forward 5,501→5,466;
roll-forward smoke 5,515→5,487; restore 5,510→5,474; clear 5,514→5,490 MiB.
Full memory/swap values and `uptime` are retained before and after every phase.

Sanitized command evidence is in [the evidence directory](2026-12-16-migration-release/).
The first preflight query was corrected after discovering Nakama's
`migration_info` columns are `id, applied_at`, not `version`; the corrected
preflight is `preflight-20261215T201003.json`. The failed query caused no
mutation and is retained as `preflight-20261215T200931.json`.

### 3.2 Image identities and schema versions

Before release, running gateway and gameserver image IDs were
`sha256:b0c13c4dad6af9e49a741d800653d3b7ef4f92eec18b16553a5321c5f34e1e73`
and `sha256:891ada46da542580ab765726e17d987355c6e176e6aea9a0e4a28350030543bc`,
both revision `a2e9bcd2…`; they were tagged
`rpg-mmo/gateway:prev-a2e9bcd2` and
`rpg-mmo/gameserver-dotnet:prev-a2e9bcd2`. The original running container IDs
were gateway `b4ddc14f…`, gameserver `22c7f7ee…` and map02 `6a5ad905…`.
The full checkout SHA and revision label on every previous and drill application
image was `a2e9bcd2d28841047f2748a7509ffbf7a2f652a0`. Drill labels distinguish
the uncommitted migration addition from that base SHA; the revision label alone
does not identify the modified build. The VM branch was
`drill/migration-1216-a2e9bcd2`, with no commit or push. The source and ops copies
of 005 were byte-identical and existed only on the VM.

`db/backup.sh --dir ~/backups` ran 20:14:29.624–20:14:32.467Z (2.843 s):
`meta/meta-20261215T201429Z.dump` (84K as reported) and
`gamestate/gamestate-20261215T201431Z.dump` (176K). Three dumps were retained per
database under the existing limit of seven. No old backup was pruned.

The drill-only images were built with `GIT_REVISION=a2e9bcd2…`:

| Image | ID | Revision | Label |
|---|---|---|---|
| `rpg-mmo/gateway:drill-mig-a2e9bcd2` | `sha256:37d68c6b05dc1ee2e1d794482f77862d20de10fe200b2858d1a34beaf1e7ca32` | `a2e9bcd2…` | `005_drill_additive` |
| `rpg-mmo/gameserver-dotnet:drill-mig-a2e9bcd2` | `sha256:5da904a1e86ddf6bedb5538c0012f273fad8eeb44833bf74bcbe8f6c4e88cd4c` | `a2e9bcd2…` | `005_drill_additive` |

Release used those IDs. Rollback used the `prev-a2e9bcd2` IDs and revision;
rollback container IDs were gateway `429de36c…`, gameserver `5fdc9c56…` and
map02 `838e9c95…`. Roll forward used the drill IDs again. At release and roll
forward, game-state history was versions 1–4 plus
`5|005_drill_additive`, checksum
`sha256:46f18f3b319c13734d3b3da82b88333d6d03e2de9ff2f4856513fd2204033eaf`.
Nakama stayed at the same 19 migration IDs before, during and after.
Nakama's maximum `migration_info.id` was
`20260319134532-add-display-name-index.sql`, applied
`2026-12-08 04:14:25.246021+00`. Both the `id` and `applied_at` rows are recorded
in every schema read. These are Nakama's own migrations, run by the compose
Nakama entrypoint's `nakama migrate up`; they are separate from the game server's
embedded, advisory-locked `schema_migrations` runner.

| Step | Game-state before→after | Nakama before→after | Images before→after |
|---|---|---|---|
| Hold, backup, baseline smoke | 4→4 | 19 rows, maximum above → same | Original→original |
| Build | 4→4 | Same→same | Serving original→original; drill tags built separately |
| Release and smoke | 4→5 | Same→same | Original→drill |
| Rollback and smoke | 5→5 | Same→same | Drill→previous original IDs |
| Roll forward and smoke | 5→5 | Same→same | Previous→drill |
| Restore | 5→4 | Same→same | Drill→original `.env` references and original IDs |
| Clear hold | 4→4 | Same→same | Original→original |

Local `RepoDigests` equalled each image's local ID. They are **not registry
pullable digests**. Release `up --no-build` took 5.028 s plus health 0.236 s;
rollback 5.041 + 0.227 s; roll forward 4.874 + 0.251 s. These do not include smoke
or evidence reads. No Nakama stop/build occurred: the plugin was reused and
images were built before swapping. Both game server `/status` endpoints read
`ok=true`, `tick_rate=60`, SGL `0.10.0`, and `postgres=connected` after each swap.

Migration 005 was additive only:

```sql
ALTER TABLE player_states ADD COLUMN drill_migration_note text NULL;
CREATE TABLE drill_migration_release_005 (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    note text NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
```

Restore ran one transaction that dropped the throwaway table, dropped the
nullable column and deleted only version 5's history row. The final game-state
history exactly matched the four-row baseline; Nakama's rows exactly matched the
baseline. The throwaway files and branch were removed, drill image tags were
removed, and the `prev-a2e9bcd2` tags were retained.

### 3.3 Compatibility and log finding

The SQL audit found no migration that is backward incompatible with the image
before it:

| Migration | Compatibility | Reason |
|---|---|---|
| `001_init` | Compatible | Creates `player_states` and its index; no prior schema to break |
| `002_characters` | Compatible | Adds new character/item/grant tables; keeps `player_states` unchanged |
| `003_character_currencies` | Compatible | Adds a table and backfills positive XP; retains legacy `xp` for old binaries |
| `004_economy_ops` | Compatible | Adds receipt/outbox tables and indexes; changes no existing table |
| `005_drill_additive` | Compatible | Adds a nullable column and a new table; changes no existing constraint or meaning |

The previous image ran against schema 5 and passed the sealed DB smoke. Its exact
startup evidence includes `using postgres player store (...)`; no migration
warning line was emitted because normal boot calls `MigrateAsync` without a
logger and `PostgresPlayerStore` supplies `NullLogger.Instance`. The source
warning text is `database has migration {Version} ({Name}) which this binary does
not contain -- running an older build against a newer schema`. This is a logging
gap, not a rollback failure: successful boot, schema read and player persistence
are proven by the smoke.

Exact sanitized previous-image boot line at 20:20:48.830Z:

```json
{"ts":"2026-12-15T20:20:48.830Z","level":"INFO","category":"Program","msg":"using postgres player store (postgres://<redacted>@postgres-game:5432/gamestate?sslmode=disable)","game":"cuvara","map_id":"map_01","server_id":"gs-dotnet-map_01"}
```

The rollback smoke read version 5, applied at 20:19:12Z, and saved user
`c4105dbb-3437-4cd7-b668-7795a45286e6` at 20:21:17Z, with x=5.6137, y=0,
hp=97/100. Reload after 33 seconds spawned at x=5.6137, y=0. Four smokes total:
**40 passed, 0 failed, 0 skipped**. `binding_verified=false` is retained as
reported; each run separately reported `sealed=true`, `identity_checked=true`,
`key_hop_authenticated=true` and `server_identity_verified=true`.

Migration 003 retains schema compatibility but has a data reconciliation caveat:
an old image can update only `character_state.xp` while existing `experience`
rows remain. Reconcile those writes before rolling forward. The SQL is additive;
the drill's protocol/player-state smoke did not exercise character economy.

## 4. Runbook corrections captured

The live run confirms the safe rollback rule: **expand, then contract**. Apply an
additive migration before restarting the new image; retain old columns and data
while both image versions may run; only drop or tighten in a later release after
no old image remains. A schema rollback is not a down migration. The manual stack
also requires image IDs from the running containers tagged before release,
`.env` image-line edits, `STACK_ADVERTISE_HOST`, and `stack.sh up --no-build`.

## 5. Client revert-based rollback (dry run)

Summary of the [client revert rollback dry-run
record](./2026-12-16-client-revert-rollback.md): in an isolated clone,
`git revert` of the latest client pin-bump commit (SGL `sgl-v0.10.0` back to
`sgl-v0.9.0`) applied with no conflict and changed exactly three files
(`CHANGELOG.md`, `Packages/manifest.json`, `Packages/packages-lock.json`). The
three embedded `02-package-pins.yml` checks passed on the reverted tree. Unity
compile, EditMode tests and CI are NOT_RUN; the record lists the owner steps.
This VM drill makes no client build or client rollback claim.

## 6. VM restoration and limitations

VM restoration is PASS: original `.env` restored byte-for-byte by SHA-256 prefix
`f3ac917460306f45`, original running image IDs restored, game-state max returned
to 4, Nakama rows unchanged, health was 5/5, and all 12 `rpg-tc-*` /
`studio-hub-*` containers had unchanged IDs, start times, status and restart
counts. The hold was cleared.
Seven CD-project and five studio containers were compared in full inventory;
the two completed one-shot containers are included. The manual Nakama, Postgres
and Redis container IDs/start times were also unchanged. The temporary private
env copy, state and copied smoketest executable under `~/migration-drill-1216`
were removed before clearing the hold. The two pre-existing untracked
`.env.bak-*` files were preserved, and the VM checkout returned to `develop` at
the original SHA. No security-group rule was added or revoked.

Not drilled: a registry-pinned image or CD-stack migration; Nakama migration
changes; a cold-cache rebuild; a client build or real merge-commit revert; and
normal-boot migration warning emission (the code path uses `NullLogger`). No test
suites were run in this implementation session. The smoke executable was copied
read-only from the existing CD bundle into the drill directory (SHA-256
`4c85d3ab9abc9dcdcf4bf72d8eea0553b387488cf4623b20aaf07a1eae1001ee`), because
the host had no Go toolchain. The CD stack itself was untouched.

Additional measurement limits: early inherited runner busy/job detail was not
captured (section 3.1); preflight incorrectly queried a nonexistent Nakama
`version` column once; the baseline live-state probe initially used gateway
port 9102 for `/status` (HTTP 404), corrected to game server port 9101 before
release. Full baseline smoke still passed. Each deploy's subsequent sealed smoke
proved a fresh authenticated server identity rather than relying on a possibly
stale Redis health entry.

No files outside the assigned record/evidence paths were edited by this worker;
no local branch switch, stage, stash, commit, merge or push occurred. The run
lead owns the release-runbook/readiness edits, client record, verification and
review. Factory plugin 1.9.2 was reported stale relative to source 1.11.0; this
fully specified drill did not update plugins or restart the session.

## 7. Local artifact checks

With `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`, the installed Python 3.14
interpreter ran `-m py_compile` on `run.py` and `remote.py`: **2 files, 0 syntax
errors**. Generated bytecode was removed. JSON parsing succeeded for **15 outer
evidence documents and all 15 nested remote results**, with 14 successful
phases and the one corrected, read-only preflight query failure retained.
The four smoke results total **40 passed, 0 failed, 0 skipped**.

The address/private-key/webhook pattern scan covered the record, 15 JSON files
and two Python sources: **18 files, 0 matches**. Credential values from the VM's
env file were removed before saving subprocess output; database credentials were
also masked in DSNs. No live credential value was transferred to the local
machine. The evidence contains no env file or VM/operator address.

**NOT_RUN:** `dotnet test` from `backend/gameserver-dotnet`, Go test suites, and
deployment shell suites, because the implementation dispatch reserves test
suites for its verification session. Live smoke was explicitly required by the
drill and is the only functional execution reported here. No additional
deployment or schema change was made for the local checks.
