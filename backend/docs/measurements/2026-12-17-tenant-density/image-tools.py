#!/usr/bin/env python3
"""Density image checks and session-scoped imports/cleanup; no image prune or force removal.

Run on the dedicated host through server-arm.sh/control.py. --self-test is offline.
Docker's image Id is the SHA256 digest of its image configuration, even without labels.
"""
import json
import subprocess
import sys
from pathlib import Path

REVISION = "org.opencontainers.image.revision"
FIRST_PARTY = {"rpg-mmo/gateway:dev", "rpg-mmo/gameserver-dotnet:dev"}
IMAGES = ["postgres:16.4-alpine", "redis:7.4-alpine", "heroiclabs/nakama:3.40.0", *sorted(FIRST_PARTY)]


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True)


def inventory():
    return docker("image", "ls", "--no-trunc", "--format", "{{.Repository}}:{{.Tag}} {{.ID}}")


def parse_inventory(text):
    rows = [line.split() for line in text.splitlines() if line.strip()]
    return ({tag: ident for tag, ident in rows if "<none>" not in tag}, {ident for _, ident in rows})


def check_images(inspect=None, images=IMAGES, required=FIRST_PARTY):
    inspect = inspect or (lambda tag: json.loads(docker("image", "inspect", tag))[0])
    for tag in images:
        try:
            fact = inspect(tag)
        except subprocess.CalledProcessError as exc:
            raise RuntimeError(f"MISSING {tag}") from exc
        ident = fact.get("Id", "")
        if not ident.startswith("sha256:") or len(ident) != 71:
            raise RuntimeError(f"invalid image config digest: {tag}")
        revision = ((fact.get("Config") or {}).get("Labels") or {}).get(REVISION)
        print(json.dumps({"image": tag, "id": ident, "config_digest": ident,
                          "revision": revision, "size": fact.get("Size")}))
        if tag in required and not revision:
            raise RuntimeError(f"MISSING revision metadata on repo-built image {tag}")


def track_import(base, command):
    """Journal only changes made by this import command, including on a failed import.

    This dedicated host must remain exclusive for the session. Save after each load,
    pull and tag so a later setup failure still leaves a usable ownership ledger.
    """
    before_tags, before_ids = parse_inventory(inventory())
    ledger_path = base / "image-imports.json"
    ledger = json.loads(ledger_path.read_text()) if ledger_path.exists() else {"ids": [], "tags": {}}
    try:
        subprocess.run(command, check=True)
    finally:
        after_tags, after_ids = parse_inventory(inventory())
        ledger["ids"] = sorted(set(ledger["ids"]) | (after_ids - before_ids))
        ledger["tags"].update({tag: ident for tag, ident in after_tags.items() if before_tags.get(tag) != ident})
        temp = ledger_path.with_suffix(".tmp")
        temp.write_text(json.dumps(ledger, indent=1) + "\n")
        temp.replace(ledger_path)


def cleanup_images(baseline, ledger, current, run=docker):
    """Restore saved identities; remove only journaled additions, never baseline IDs."""
    baseline_tags, baseline_ids = parse_inventory(baseline)
    current_tags, current_ids = parse_inventory(current)
    owned_ids = set(ledger["ids"]) - baseline_ids
    # Resolve every saved ID before making any mutation.
    for ident in sorted(baseline_ids):
        run("image", "inspect", ident)
    for tag, ident in sorted(baseline_tags.items()):
        if current_tags.get(tag) != ident:
            run("tag", ident, tag)
            print(f"restored {tag} {ident}")
    for tag, ident in sorted(ledger["tags"].items()):
        if tag not in baseline_tags and current_tags.get(tag) == ident:
            run("image", "rm", tag)
            print(f"removed session tag {tag} {ident}")
    for ident in sorted(owned_ids & current_ids):
        # Removing a last tag can already delete its ID. Recheck, and never force.
        _, remaining = parse_inventory(run("image", "ls", "--no-trunc", "--format", "{{.Repository}}:{{.Tag}} {{.ID}}"))
        if ident in remaining:
            run("image", "rm", ident)
            print(f"removed session id {ident}")


def main(argv):
    if argv == ["--self-test"]:
        import unittest
        from unittest.mock import patch
        import tempfile

        class Cases(unittest.TestCase):
            def test_unlabelled_third_party_and_labelled_repo_images(self):
                for labels in ({}, {"Labels": None}, {"Labels": {}}):
                    check_images(lambda tag: {"Id": "sha256:" + "a" * 64, "Config":
                                 {"Labels": {REVISION: "abc"}} if tag in FIRST_PARTY else labels})

            def test_missing_image(self):
                def missing(tag):
                    raise subprocess.CalledProcessError(1, "docker")
                with self.assertRaisesRegex(RuntimeError, "MISSING postgres"):
                    check_images(missing)

            def test_required_revision(self):
                for tag in FIRST_PARTY | {"repo/nakama-plugin:test"}:
                    with self.assertRaisesRegex(RuntimeError, "revision metadata"):
                        check_images(lambda _: {"Id": "sha256:" + "a" * 64, "Config": {}}, [tag], {tag})

            def test_empty_cleanup(self):
                calls = []
                cleanup_images("base:tag old\n", {"ids": [], "tags": {}}, "base:tag old\n",
                               lambda *args: calls.append(args))
                self.assertEqual(calls, [("image", "inspect", "old")])

            def test_restore_and_remove_only_imports(self):
                calls = []
                def run(*args):
                    calls.append(args)
                    return "base:tag old\n<none>:<none> new\nunrelated:tag other\n"
                cleanup_images("base:tag old\n<none>:<none> dangling\n",
                               {"ids": ["new", "old"], "tags": {"base:tag": "new", "added:tag": "new"}},
                               "base:tag new\nadded:tag new\nunrelated:tag other\n<none>:<none> dangling\n", run)
                self.assertIn(("tag", "old", "base:tag"), calls)
                self.assertIn(("image", "rm", "added:tag"), calls)
                self.assertIn(("image", "rm", "new"), calls)
                self.assertEqual([args for args in calls if args[:2] == ("image", "rm")],
                                 [("image", "rm", "added:tag"), ("image", "rm", "new")])

            def test_failed_import_is_journaled(self):
                with tempfile.TemporaryDirectory() as tmp:
                    with patch(__name__ + ".inventory", side_effect=["base:tag old\n", "base:tag new\n"]), \
                            patch.object(subprocess, "run", side_effect=subprocess.CalledProcessError(1, "docker")):
                        with self.assertRaises(subprocess.CalledProcessError):
                            track_import(Path(tmp), ["docker", "load"])
                    self.assertEqual(json.loads((Path(tmp) / "image-imports.json").read_text()),
                                     {"ids": ["new"], "tags": {"base:tag": "new"}})

        result = unittest.TextTestRunner().run(unittest.defaultTestLoader.loadTestsFromTestCase(Cases))
        return 0 if result.wasSuccessful() else 1
    if argv[0] == "check":
        check_images()
    elif argv[0] == "import":
        track_import(Path(argv[1]), argv[2:])
    elif argv[0] == "cleanup":
        base = Path(argv[1])
        baseline = (base / "images-before-session.txt").read_text()
        current = inventory()
        (base / "images-at-cleanup.txt").write_text(current)
        ledger_path = base / "image-imports.json"
        ledger = json.loads(ledger_path.read_text()) if ledger_path.exists() else {"ids": [], "tags": {}}
        cleanup_images(baseline, ledger, current)
        after = inventory()
        (base / "images-after-cleanup.txt").write_text(after)
        if sorted(after.splitlines()) != sorted(baseline.splitlines()):
            raise RuntimeError("image inventory differs from baseline; preserved for investigation")
        print("image inventory matches baseline")
    else:
        raise ValueError("expected check, import <base> <command...>, cleanup <base>, or --self-test")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
