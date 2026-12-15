# Client revert rollback dry run - 2026-12-16

Result: **PASS for the isolated revert and non-Unity consistency checks; Unity
compile and CI NOT_RUN.** This is the client portion of the migration release
drill. It does not establish a successful client build or server/schema rollback.

## Isolation and revision selection

Run identity: Orca task `task_61dbed411086`, dispatch `ctx_dca31252d68f`.
Executed on 2026-12-16 Asia/Bangkok (the revert commit time was
`2026-12-16 03:06:50 +0700`). Read the 2026-12-10 release-verification record
section 4 and RELEASE-RUNBOOK section 3 before the rehearsal.

Cloned `https://github.com/Cuvara/IndieRPGMMOAdventure.git` into a new temporary
directory outside the workspace, with `GIT_LFS_SKIP_SMUDGE=1` and
`git clone --filter=blob:none --no-checkout`. Sparse checkout selected the two
package files, then the package-check workflow and sample stamp; no submodule
was initialized. The user's `C:/Workspaces/UnityIndie/IndieRPGMMOAdventure`
checkout was never accessed or changed.

Starting `origin/develop`: `f3cf87fc330933625cb127ed2461e3b2417186ef`
(merge PR #189). `git log origin/develop -- Packages/manifest.json` identified
the latest pin-bump commit:

- SHA: `9aa26c2fbb6ea1a6fb04ac46b56c6119998d494c`.
- Subject: `chore(deps): pin com.rpgmmo.shared-gamelogic to sgl-v0.10.0`.
- Date: `2026-12-09 18:25:01 +0700`.
- Original change: SGL `sgl-v0.9.0` -> `sgl-v0.10.0`, lock hash
  `f576b723801d45ec0e05bcf1a9a12af954d47a3b` ->
  `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92`.
- It was integrated by merge `33d144171667998db94aa05f58ca7eb4543c69c3`
  (PR #188). The selected commit itself has one parent, so `-m` was unnecessary.

Commands in the disposable clone:

```text
git switch -c drill/client-revert-rollback origin/develop
git revert --no-edit 9aa26c2fbb6ea1a6fb04ac46b56c6119998d494c
```

Revert commit: `54d532db15f536b8ed1abf5defb4d4d0246c4c65`. No conflict;
`CHANGELOG.md` auto-merged. Exactly 3 files changed, 3 insertions and 4 deletions:

```text
M CHANGELOG.md
M Packages/manifest.json
M Packages/packages-lock.json
```

The revert moved SGL back to `sgl-v0.9.0`. Netcode, UnityDots and UIToolkit
remained at `v0.53.0`, `v0.35.0` and `v0.10.0`, respectively.

## Consistency results

Executed the three embedded Python checks from the reverted tree's
`.github/workflows/02-package-pins.yml`, extracted without modifying their
bodies into a temporary runner. Interpreter:
`C:/Users/duycu/AppData/Local/Python/pythoncore-3.14-64/python.exe`.
Environment: `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`.
These are package consistency checks, not a Unity or other test suite.
Exit code 0; exact output:

```text
CHECK 1/3: 02-package-pins.yml embedded Python
OK: 6 git-URL dependencies pinned identically in manifest.json and packages-lock.json
CHECK 2/3: 02-package-pins.yml embedded Python
OK: 6 pinned ref(s) exist on their remotes
CHECK 3/3: 02-package-pins.yml embedded Python
OK: DOTS Sample is com.cuvara.netcode v0.53.0 (07b50e31), matching the lock
```

Both JSON files parsed successfully (2/2). The three `com.cuvara.*` packages
and SGL agreed between manifest and lock (4/4), and each lock hash equaled the
remote tag commit (4/4):

| Package | Tag after revert | Lock hash = remote commit |
| --- | --- | --- |
| Netcode | `v0.53.0` | `07b50e313b7b9f5855176bfa7f2b0e73ba014e74` |
| UnityDots | `v0.35.0` | `1807fae6746dae131d3ec075378f224e1f494024` |
| UIToolkit | `v0.10.0` | `687a36b8756bdc9a396cf624f6a1bfc2864e9901` |
| Shared.GameLogic | `sgl-v0.9.0` | `f576b723801d45ec0e05bcf1a9a12af954d47a3b` |

Commands and exact remote output:

```text
git ls-remote https://github.com/Cuvara/Netcode.git 'refs/tags/v0.53.0^{}'
07b50e313b7b9f5855176bfa7f2b0e73ba014e74 refs/tags/v0.53.0^{}
git ls-remote https://github.com/Cuvara/UnityDots.git 'refs/tags/v0.35.0^{}'
1807fae6746dae131d3ec075378f224e1f494024 refs/tags/v0.35.0^{}
git ls-remote https://github.com/Cuvara/rpg-mmo-server.git 'refs/tags/sgl-v0.9.0^{}'
f576b723801d45ec0e05bcf1a9a12af954d47a3b refs/tags/sgl-v0.9.0^{}
git ls-remote https://github.com/Cuvara/UIToolkit.git 'refs/tags/v0.10.0^{}'
(no output: lightweight tag)
git ls-remote https://github.com/Cuvara/UIToolkit.git refs/tags/v0.10.0
687a36b8756bdc9a396cf624f6a1bfc2864e9901 refs/tags/v0.10.0
```

The DOTS Sample copy under `Assets/Samples/` and its `.sample-source` stamp
were **unchanged**, not restored to an earlier Netcode tag: the selected bump
only changed SGL. The stamp before and after remains:

```text
package=com.cuvara.netcode
version=v0.53.0
commit=07b50e313b7b9f5855176bfa7f2b0e73ba014e74
```

No client source file is reverted. The selected bump added no client API
adoption; its commit message says SGL 0.10.0 adds EngineHooks and changes
nothing the client calls. The existing client API consumers and samples are
retained. This narrow rehearsal therefore does not prove rollback of the
Netcode/DOTS API adoption that failed compilation on 2026-12-10. It also leaves
the later PR #189 cloud-test SGL identity configuration in place; runtime
compatibility with an older server was not exercised.

## CI and Unity: NOT_RUN

Read `.github/workflows/01-ci.yml` at the drill revision. Push triggers allow
only `develop`, `staging`, and `release-*`; pull-request targets are the same.
There is no `workflow_dispatch`. Therefore a push of
`drill/client-revert-rollback` would not run Unity CI. No push or PR was made;
CI run ID: **NOT_RUN**. The package workflow also limits pushes to `develop`
and `main`; its checks were executed locally as recorded above.

Owner step to obtain CI evidence without merging: recreate the isolated
revert, push a disposable branch matching `release-*`, and observe
`CI / Validate & Test` (`01-ci.yml`); record its run ID, resolved configuration,
compile result and nonzero test counters, then delete that remote branch and
verify absence with `git ls-remote`. The owner must choose the branch and
environment because branch-based configuration may differ. No PR to develop
or merge is required for that push trigger.

Local Unity compile/EditMode evidence: **NOT_RUN** (0 Unity runs); this worker
was instructed not to run test suites. Alternatively, on the isolated clone
with the repository's supported licensed Unity editor, the owner can run:

```text
Unity.exe -batchmode -nographics -projectPath <isolated-clone> -runTests -testPlatform EditMode -testCategory "!LiveBackend" -testResults <outside-clone>/revert-editmode.xml -logFile <outside-clone>/revert-unity.log
```

Read the compile log, process exit and XML test counters; a clean pin check
alone is not build evidence. No player build was run (0 builds).

## Conclusion for RELEASE-RUNBOOK section 3, Client pins

Reverting the latest pin-bump commit cleanly restores the earlier SGL pin and
lock hash, with all local package gates passing. Keep the rule to revert the
complete pin/API-adoption change: when Netcode or DOTS changes, that includes
the imported samples and client API callers. A pin-only revert cannot be
assumed to restore them when they were introduced in other commits. Identify
and revert those commits together and require Unity compilation before
shipping. This drill establishes the SGL-only revert and consistency path;
Unity compilation and a coordinated older-server/client run remain owner steps.

## State left behind

- Local disposable branch deleted after detaching at `origin/develop`:
  `Deleted branch drill/client-revert-rollback (was 54d532d).`
- Remote branch never pushed; final
  `git ls-remote https://github.com/Cuvara/IndieRPGMMOAdventure.git refs/heads/drill/client-revert-rollback`
  returned no output (0 refs).
- Temporary clone and its check runner deleted; final filesystem check:
  `clone_exists=False`. Read-only Git objects required clearing their file
  attributes before removal; cleanup completed.
- User checkout untouched; no PR, merge, tag, release or deployment created.
- Shared server worktree was not staged, committed, stashed, switched or
  pushed. Only this drill record was edited by this worker.
- Server VM and migration hold are outside this client subtask; their state
  must be recorded by the server drill owner.
