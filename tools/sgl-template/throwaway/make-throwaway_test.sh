#!/usr/bin/env bash
# Check for tools/sgl-template/throwaway/make-throwaway.sh. Builds the throwaway customer directory from a local Netcode
# repository and asserts its exact layout, the Quickstart copy, manifest, build settings, info file, local commit, absence
# of secrets and remotes, the refusal cases and (if dotnet exists) the customer SGL tests.
# Needs a Netcode repository with Samples~/Quickstart at SAMPLE_REF and the tag v0.53.0; without one it prints NOT_RUN and exits 0.
# Usage: bash tools/sgl-template/throwaway/make-throwaway_test.sh      (any cwd inside the repo)
# Env:   NETCODE_REPO (default: <repo_root>/../Netcode, then <main worktree>/../Netcode)
#        SAMPLE_REF   (default: feat/sdk/s9-dx-sdk)
#        PYTHON       (optional interpreter for the manifest parse)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"
root="$(git rev-parse --show-toplevel)"
cd "$root"

MAKE="$root/tools/sgl-template/throwaway/make-throwaway.sh"
SAMPLE_REF="${SAMPLE_REF:-feat/sdk/s9-dx-sdk}"
PIN_TAG="v0.53.0"
QS="Samples~/Quickstart"

# --- locate the Netcode repository ---
common="$(git rev-parse --git-common-dir)"
case "$common" in
  /*|[A-Za-z]:*) ;;
  *) common="$root/$common" ;;
esac
main_wt="$(cd "$common/.." && pwd)"
nc=""
for cand in "${NETCODE_REPO:-}" "$root/../Netcode" "$main_wt/../Netcode"; do
  [ -n "$cand" ] && [ -d "$cand" ] || continue
  if git -C "$cand" cat-file -e "$SAMPLE_REF:$QS/Scenes/Quickstart.unity" 2>/dev/null; then nc="$(cd "$cand" && pwd)"; break; fi
done
if [ -z "$nc" ]; then
  echo "NOT_RUN make-throwaway: no Netcode repository with $QS at $SAMPLE_REF (set NETCODE_REPO= and SAMPLE_REF=)"
  echo "make-throwaway_test: 0 passed, 0 failed, NOT_RUN"
  exit 0
fi
if ! git -C "$nc" rev-parse --verify -q "refs/tags/$PIN_TAG^{commit}" >/dev/null; then
  echo "NOT_RUN make-throwaway: $nc has no tag $PIN_TAG"
  echo "make-throwaway_test: 0 passed, 0 failed, NOT_RUN"
  exit 0
fi
echo "netcode repo: $nc, sample ref: $SAMPLE_REF"

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1${2:+: $2}"; fail=$((fail+1)); }
check() { # name, status (0 = ok), detail
  if [ "$2" -eq 0 ]; then ok "$1"; else bad "$1" "${3:-}"; fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
out="$work/throwaway"

# tree_digest <dir>: one hash over every file (names and contents), ignoring .git.
tree_digest() {
  (cd "$1" && find . -type f ! -path './.git/*' | LC_ALL=C sort | while IFS= read -r f; do
    printf '%s %s\n' "$(git hash-object --no-filters "$f")" "$f"
  done | git hash-object --stdin)
}

# info <key>: value from THROWAWAY-INFO.txt of $out.
info() { sed -n "s/^$1=//p" "$out/THROWAWAY-INFO.txt" | tr -d '\r' | head -n1; }

# --- (a) build with the old pinned tag and the sample ref, with a local commit ---
if bash "$MAKE" "$out" --netcode-tag "$PIN_TAG" --netcode-repo "$nc" --sample-ref "$SAMPLE_REF" --git-init >"$work/make.log" 2>&1; then
  ok "make-throwaway-runs"
else
  bad "make-throwaway-runs" "$(tail -n 5 "$work/make.log")"
  echo "make-throwaway_test: $pass passed, $fail failed"
  exit 1
fi
check "prep-only-warning-printed" "$(grep -q 'PREP ONLY' "$work/make.log" && echo 0 || echo 1)"
check "tag-chosen-printed" "$(grep -q "^netcode tag: $PIN_TAG " "$work/make.log" && echo 0 || echo 1)"

top="$(cd "$out" && ls -A | LC_ALL=C sort | tr '\n' ' ')"
want_top="$(printf '%s\n' .git .github .gitignore Assets GameContent Packages ProjectSettings README.md SglTools THROWAWAY-INFO.txt | LC_ALL=C sort | tr '\n' ' ')"
check "top-level-exact" "$([ "$top" = "$want_top" ] && echo 0 || echo 1)" "got: $top"
assets="$(cd "$out/Assets" && ls -A | LC_ALL=C sort | tr '\n' ' ')"
check "assets-only-quickstart" "$([ "$assets" = "Quickstart Quickstart.meta " ] && echo 0 || echo 1)" "got: $assets"
pkgs="$(cd "$out/Packages" && ls -A | LC_ALL=C sort | tr '\n' ' ')"
check "packages-sgl-and-manifest" "$([ "$pkgs" = "com.rpgmmo.shared-gamelogic manifest.json " ] && echo 0 || echo 1)" "got: $pkgs"
ps="$(cd "$out/ProjectSettings" && ls -A | LC_ALL=C sort | tr '\n' ' ')"
check "projectsettings-two-files" "$([ "$ps" = "EditorBuildSettings.asset ProjectVersion.txt " ] && echo 0 || echo 1)" "got: $ps"

# Assets/Quickstart equals the sample ref's tree, file list and every blob.
want_files="$(git -C "$nc" ls-tree -r --name-only "$SAMPLE_REF" -- "$QS" | sed "s|^$QS/||" | LC_ALL=C sort)"
got_files="$(cd "$out/Assets/Quickstart" && find . -type f | sed 's|^\./||' | LC_ALL=C sort)"
check "quickstart-file-list-matches-ref" "$([ -n "$want_files" ] && [ "$want_files" = "$got_files" ] && echo 0 || echo 1)" \
  "want $(printf '%s' "$want_files" | wc -l) files, got $(printf '%s' "$got_files" | wc -l)"
blob_bad=0
while IFS=$'\t' read -r meta path; do
  sha="$(printf '%s' "$meta" | awk '{print $3}')"
  got="$(git hash-object --no-filters "$out/Assets/Quickstart/${path#$QS/}" 2>/dev/null || echo missing)"
  if [ "$got" != "$sha" ]; then blob_bad=$((blob_bad+1)); echo "  blob differs: $path"; fi
done < <(git -C "$nc" ls-tree -r "$SAMPLE_REF" -- "$QS")
check "quickstart-blobs-identical" "$blob_bad" "$blob_bad differing file(s)"
want_meta="$(git -C "$nc" rev-parse "$SAMPLE_REF:$QS.meta")"
got_meta="$(git hash-object --no-filters "$out/Assets/Quickstart.meta")"
check "quickstart-folder-meta-identical" "$([ "$want_meta" = "$got_meta" ] && echo 0 || echo 1)"

# 100% .meta coverage under Assets (every file and folder has its .meta, every .meta its target).
meta_bad=""
while IFS= read -r p; do
  case "$p" in
    *.meta) [ -e "$out/${p%.meta}" ] || meta_bad="$meta_bad orphan:$p" ;;
    *) [ -e "$out/$p.meta" ] || meta_bad="$meta_bad missing-meta:$p" ;;
  esac
done < <(cd "$out" && find Assets -mindepth 1 | LC_ALL=C sort)
check "meta-coverage-complete" "$([ -z "$meta_bad" ] && echo 0 || echo 1)" "$(printf '%s' "$meta_bad" | head -c 300)"

# Manifest: valid JSON, netcode pinned to the tag by git URL, OpenUPM scopes, modules, no embedded SGL, no lock file.
mf="$out/Packages/manifest.json"
py=""
for cand in "${PYTHON:-}" python3 python py; do
  [ -n "$cand" ] || continue
  if "$cand" -c 'import sys; sys.exit(0 if sys.version_info[0] == 3 else 1)' >/dev/null 2>&1; then py="$cand"; break; fi
done
if [ -n "$py" ]; then
  if "$py" -I - "$mf" "$PIN_TAG" >"$work/manifest.log" 2>&1 <<'PY'
import json, sys
path, tag = sys.argv[1], sys.argv[2]
m = json.load(open(path, encoding="utf-8"))
d = m["dependencies"]
assert d["com.cuvara.netcode"] == "https://github.com/Cuvara/Netcode.git#" + tag, d["com.cuvara.netcode"]
assert "com.rpgmmo.shared-gamelogic" not in d
for mod in ("imgui", "jsonserialize", "physics", "unitywebrequest"):
    assert d["com.unity.modules." + mod] == "1.0.0", mod
regs = m["scopedRegistries"]
assert len(regs) == 1 and regs[0]["name"] == "OpenUPM" and regs[0]["url"] == "https://package.openupm.com"
assert "com.cysharp" in regs[0]["scopes"] and "org.nuget" in regs[0]["scopes"]
PY
  then rc=0; else rc=$?; fi
  check "manifest-json-valid-and-pinned" "$rc" "$(head -c 300 "$work/manifest.log")"
else
  echo "NOT_RUN manifest-json parse: no working python; grep checks only"
  grep -q "\"com.cuvara.netcode\": \"https://github.com/Cuvara/Netcode.git#$PIN_TAG\"" "$mf" \
    && grep -q '"url": "https://package.openupm.com"' "$mf" && ! grep -q 'com.rpgmmo.shared-gamelogic' "$mf"
  check "manifest-grep-pinned" "$?"
fi
check "no-packages-lock" "$([ ! -e "$out/Packages/packages-lock.json" ] && echo 0 || echo 1)"

# EditorBuildSettings guid equals the scene meta guid.
scene_guid="$(tr -d '\r' < "$out/Assets/Quickstart/Scenes/Quickstart.unity.meta" | sed -n 's/^guid:[[:space:]]*\([0-9a-f]\{32\}\).*/\1/p' | head -n1)"
ebs="$out/ProjectSettings/EditorBuildSettings.asset"
ebs_guid="$(sed -n 's/^[[:space:]]*guid:[[:space:]]*\([0-9a-f]\{32\}\).*/\1/p' "$ebs" | head -n1)"
check "build-settings-guid-equals-scene-meta" "$([ -n "$scene_guid" ] && [ "$scene_guid" = "$ebs_guid" ] && echo 0 || echo 1)" "scene '$scene_guid' settings '$ebs_guid'"
check "build-settings-scene-path" "$(grep -qx '    path: Assets/Quickstart/Scenes/Quickstart.unity' "$ebs" && grep -qx '  - enabled: 1' "$ebs" && echo 0 || echo 1)"
check "build-settings-unity-yaml-header" "$([ "$(sed -n 1p "$ebs")" = '%YAML 1.1' ] && [ "$(sed -n 3p "$ebs")" = '--- !u!1045 &1' ] && grep -qx 'EditorBuildSettings:' "$ebs" && echo 0 || echo 1)"

# ProjectVersion.txt (default editor version carries its revision) and LF endings.
pv="$out/ProjectSettings/ProjectVersion.txt"
check "project-version-lines" "$([ "$(sed -n 1p "$pv")" = 'm_EditorVersion: 6000.6.7f1' ] && [ "$(sed -n 2p "$pv")" = 'm_EditorVersionWithRevision: 6000.6.7f1 (b22767f04f04)' ] && [ "$(wc -l < "$pv" | tr -d ' ')" = 2 ] && echo 0 || echo 1)" "$(tr '\n' '|' < "$pv")"
crlf=""
for f in "$pv" "$ebs" "$mf" "$out/.gitignore" "$out/README.md" "$out/THROWAWAY-INFO.txt"; do
  grep -q "$(printf '\r')" "$f" && crlf="$crlf $f"
done
check "generated-files-lf-only" "$([ -z "$crlf" ] && echo 0 || echo 1)" "$crlf"

# Root .gitignore keeps SglTools csproj files and ignores root ones.
(cd "$out" && : > Foo.csproj && mkdir -p Library && : > Library/x)
ign="$(cd "$out" && git check-ignore Foo.csproj Library/x SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj 2>/dev/null | tr '\n' ' ' || true)"
check "gitignore-root-anchored" "$([ "$ign" = "Foo.csproj Library/x " ] && echo 0 || echo 1)" "ignored: $ign"
rm -rf "$out/Foo.csproj" "$out/Library"

# THROWAWAY-INFO.txt: keys, values, no timestamps.
info_keys="$(sed 's/=.*//' "$out/THROWAWAY-INFO.txt" | tr '\n' ' ')"
check "info-keys" "$([ "$info_keys" = "server_ref server_commit netcode_tag netcode_tag_commit sample_ref sample_commit unity_version pushable " ] && echo 0 || echo 1)" "$info_keys"
check "info-pushable-false-for-other-sample-ref" "$([ "$(info pushable)" = false ] && echo 0 || echo 1)" "pushable=$(info pushable)"
check "info-netcode-tag" "$([ "$(info netcode_tag)" = "$PIN_TAG" ] && echo 0 || echo 1)"
check "info-tag-commit" "$([ "$(info netcode_tag_commit)" = "$(git -C "$nc" rev-parse "$PIN_TAG^{commit}")" ] && echo 0 || echo 1)"
check "info-sample-commit" "$([ "$(info sample_commit)" = "$(git -C "$nc" rev-parse "$SAMPLE_REF^{commit}")" ] && echo 0 || echo 1)"
check "info-server-commit" "$([ "$(info server_commit)" = "$(git rev-parse HEAD)" ] && echo 0 || echo 1)"
check "info-unity-version" "$([ "$(info unity_version)" = 6000.6.7f1 ] && echo 0 || echo 1)"

# Local commit: one commit, clean tree, no remote.
commits="$(git -C "$out" rev-list --count HEAD)"
check "git-one-commit" "$([ "$commits" = 1 ] && echo 0 || echo 1)" "commits $commits"
check "git-branch-main" "$([ "$(git -C "$out" rev-parse --abbrev-ref HEAD)" = main ] && echo 0 || echo 1)"
check "git-no-remote" "$([ -z "$(git -C "$out" remote)" ] && echo 0 || echo 1)" "$(git -C "$out" remote)"
check "git-tree-clean" "$([ -z "$(git -C "$out" status --porcelain)" ] && echo 0 || echo 1)"
check "git-commit-message" "$([ "$(git -C "$out" log -1 --format=%s)" = 'chore: throwaway customer CI proof' ] && echo 0 || echo 1)"
check "git-config-has-no-global-identity-leak" "$([ "$(git -C "$out" log -1 --format=%ae)" = 'sgl-throwaway@invalid' ] && echo 0 || echo 1)"

# --- (b) no secret in the output, no publishing or secret reads in the script ---
leaks="$(grep -rIlE 'BEGIN [A-Z ]*PRIVATE KEY|password[[:space:]]*[:=][[:space:]]*[^[:space:]$]|serial[[:space:]]*[:=]|ghp_|github_pat_' "$out" --exclude-dir=.git || true)"
check "no-secret-in-output" "$([ -z "$leaks" ] && echo 0 || echo 1)" "$leaks"
forbidden="$(grep -nE 'gh repo create|git push|remote add|UNITY_LICENSE|UNITY_EMAIL|UNITY_PASSWORD|\.env' "$MAKE" || true)"
check "script-no-publish-or-secret-read" "$([ -z "$forbidden" ] && echo 0 || echo 1)" "$forbidden"
gh_calls="$(grep -nE '(^|[[:space:];&|(])gh[[:space:]]' "$MAKE" | grep -v '^[0-9]*:[[:space:]]*#' || true)"
check "script-no-gh-cli" "$([ -z "$gh_calls" ] && echo 0 || echo 1)" "$gh_calls"

# --- (c) non-empty out-dir refused and unchanged ---
before="$(tree_digest "$out")"
if bash "$MAKE" "$out" --netcode-tag "$PIN_TAG" --netcode-repo "$nc" --sample-ref "$SAMPLE_REF" >"$work/refuse.log" 2>&1; then rc=0; else rc=$?; fi
after="$(tree_digest "$out")"
check "refuse-non-empty-dir" "$([ "$rc" -ne 0 ] && grep -q 'not empty' "$work/refuse.log" && echo 0 || echo 1)" "exit $rc: $(head -c 200 "$work/refuse.log")"
check "refuse-leaves-dir-unchanged" "$([ "$before" = "$after" ] && [ -z "$(git -C "$out" status --porcelain)" ] && echo 0 || echo 1)"

# --- (d) a ref without Quickstart fails with the "not tagged yet" message and writes nothing ---
if bash "$MAKE" "$work/noqs" --netcode-tag "$PIN_TAG" --netcode-repo "$nc" --sample-ref "$PIN_TAG" >"$work/noqs.log" 2>&1; then rc=0; else rc=$?; fi
check "no-quickstart-ref-fails-not-tagged-yet" "$([ "$rc" -eq 1 ] && grep -q 'not tagged yet' "$work/noqs.log" && [ ! -e "$work/noqs" ] && echo 0 || echo 1)" "exit $rc: $(head -c 200 "$work/noqs.log")"

# Default tag is the newest release tag of the repository; the choice is printed.
newest="$(git -C "$nc" tag --list 'v[0-9]*.[0-9]*.[0-9]*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n1)"
if bash "$MAKE" "$work/deftag" --netcode-repo "$nc" --sample-ref "$SAMPLE_REF" >"$work/deftag.log" 2>&1; then rc=0; else rc=$?; fi
check "default-tag-is-newest" "$([ "$rc" -eq 0 ] && grep -q "^netcode tag: $newest " "$work/deftag.log" && grep -q "#$newest\"" "$work/deftag/Packages/manifest.json" && echo 0 || echo 1)" \
  "exit $rc newest $newest: $(head -c 200 "$work/deftag.log")"
rm -rf "$work/deftag"

# --- (e) customer SGL tests inside the produced directory ---
dotnet_note=""
if command -v dotnet >/dev/null 2>&1; then
  if (cd "$out" && dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj --nologo) >"$work/dotnet.log" 2>&1; then drc=0; else drc=$?; fi
  line="$(grep -E '(Passed!|Failed!)' "$work/dotnet.log" | tail -n1 || true)"
  p="$(printf '%s' "$line" | sed -n 's/.*Passed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
  f="$(printf '%s' "$line" | sed -n 's/.*Failed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
  p="${p:-0}"; f="${f:-0}"
  echo "dotnet-test counts: Passed=$p Failed=$f (exit $drc)"
  if [ "$drc" -eq 0 ] && [ "$f" -eq 0 ] && [ "$p" -gt 0 ]; then
    ok "dotnet-test"
  else
    bad "dotnet-test" "exit $drc passed=$p failed=$f"
    tail -n 20 "$work/dotnet.log"
  fi
else
  echo "NOT_RUN dotnet-test: dotnet not on PATH"
  dotnet_note=", dotnet-test NOT_RUN"
fi

echo "make-throwaway_test: $pass passed, $fail failed$dotnet_note"
[ "$fail" -eq 0 ]
