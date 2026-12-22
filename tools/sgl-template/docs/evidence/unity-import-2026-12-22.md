# SGL template archive: Unity import check (D3)

Date: 2026-12-22

## Result

**PASS**

Last line of `unity_import_test.sh`, verbatim:

```
unity_import_test: PASS Unity project created and SGL package imported
```

Exit code: 0

## Environment

| Item | Value |
|------|-------|
| Editor path | `C:/Program Files/Unity/Hub/Editor/6000.3.9f1/Editor/Unity.exe` |
| Editor version | `6000.3.9f1 (7a9955a4f2fa) revision 8034645` (from `import.log` line 2) |
| Host | Windows 11 Pro |
| Mode | batchmode, one run |

## Archive

| Item | Value |
|------|-------|
| File | `sgl-template-0.10.0-contract0.2.tar.gz` |
| sha256 | `c059a194c3a65de79c6631a1471e045f119c014c4c915adea6b52a7f8d9b3947` |
| `sha256sum -c` | `sgl-template-0.10.0-contract0.2.tar.gz: OK` |
| Contract version | 0.2 |
| Package version | 0.10.0 (`Shared.GameLogic/package.json`) |

Source commits (built from a merge, never a rebase):

| Role | SHA |
|------|-----|
| Topic `feat/sgl/sgl-kit` | `35db54327ad1407eb21985c589aa8e2542e2d257` |
| `feat/sgl/sgl-kit-d10-guides` | `6adc9b71994b291032bf608f0f58d9f6acfc5586` |
| Scratch merge (`git merge --no-ff`) | `fd3aaebcbd0bf0bbc8a58755a8d8127cac970ad7` |

The scratch merge SHA is not reproducible: it exists only in a scratch clone outside the repository. The tag `sgl-v0.10.0` was created locally in that scratch clone only. Nothing was pushed, tagged or branched in the task worktree.

Note: the scratch clone already carried an existing `sgl-v0.10.0` tag pointing at `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92`. A first archive built from that tag was discarded. The tag was deleted and recreated at the merge head in the scratch clone only, and the archive was rebuilt. The recorded archive and sha256 are from the rebuild (`commit=fd3aaebc...` in `release-asset.sh` output).

## Evidence

- `grep -c 'error CS' import.log`: **0**
- Embedded package, `project/Packages/packages-lock.json`:

```json
"com.rpgmmo.shared-gamelogic": {
  "version": "file:com.rpgmmo.shared-gamelogic",
  "depth": 0,
  "source": "embedded",
  "dependencies": {}
},
```

## Commands to rerun

From the task worktree, in Git Bash:

```bash
tmp=$(mktemp -d)
git clone -q --shared <worktree> "$tmp/repo" && cd "$tmp/repo"
git checkout -q -b verify origin/feat/sgl/sgl-kit
git merge --no-ff --no-edit origin/feat/sgl/sgl-kit-d10-guides
git tag -d sgl-v0.10.0 2>/dev/null; git tag sgl-v0.10.0 HEAD   # scratch clone only
bash tools/sgl-template/release-asset.sh sgl-v0.10.0 "$tmp/out"
sha256sum -c "$tmp/out"/*.sha256
cd <worktree>
KEEP_WORK=1 bash tools/sgl-template/tests/unity_import_test.sh \
  "$tmp/out/sgl-template-0.10.0-contract0.2.tar.gz" \
  --unity "C:/Program Files/Unity/Hub/Editor/6000.3.9f1/Editor/Unity.exe"
```

## Limits

- One run, one editor version (6000.3.9f1).
- Batchmode only: project create and package import. No Play Mode, no EditMode tests.
- The D5 client golden replay is not part of this record.
