#!/usr/bin/env python3
"""SGL content id and engine contract constants for Shared.GameLogic.

id = "sgl1-sha256:" + hex sha256 over one record per *.cs file under the SGL
package folder. A record is

    <path relative to the package root, forward slashes> NUL <hex sha256 of the
    file bytes with CRLF replaced by LF> LF

Records are sorted ordinally by the UTF-8 bytes of that relative path. Excluded:
any bin/ or obj/ directory, and the generated SglIdentity.cs at the package root.
.meta, .json and every other extension are not hashed. Only regular files count:
a symlink (to a file or a directory) and any other non-regular entry is skipped,
exactly as the offline game server build strips them before it compiles, so the id
is the id of what the build sees. Symlinks are skipped, not refused, on purpose:
the build deletes them silently too.

Paths are relative to the package root, not the repository root, so the server
tree and a customer copy at Packages/com.rpgmmo.shared-gamelogic give one id.
This is a content id, not a git tree id: it ignores line endings, .meta files and
build output, which a git tree hash would not.

Modes (stdlib only, Python 3, same result on Windows and Linux):
  --write   regenerate <sgl-dir>/SglIdentity.cs
  --check   exit 1 with the fix command when the checked-in file is stale
  --print   print the id

``SglIdentity.EngineContract`` is read from ``--engine-contract-file`` or the
engine-contract-version file in the repository/template.  Customer copies use
the ``engine-contract.txt`` next to this script.  It is a compatibility version
in ``MAJOR.MINOR`` form and does not participate in the content-id records.
"""

import argparse
import hashlib
import json
import os
import re
import sys

PREFIX = "sgl1-sha256:"
GENERATED_NAME = "SglIdentity.cs"
SKIP_DIRS = ("bin", "obj")
DEFAULT_SGL_REL = "backend/gameserver-dotnet/Shared.GameLogic"
DEFAULT_ENGINE_CONTRACT_REL = "tools/sgl-template/engine-contract-version"
CUSTOMER_ENGINE_CONTRACT_NAME = "engine-contract.txt"
NAMESPACE = "Shared.GameLogic"
FIX_COMMAND = "python3 tools/sgl-identity/sgl-identity.py --write"
ENGINE_CONTRACT_RE = re.compile(r"^[0-9]+\.[0-9]+$")


def _is_regular_file(path):
    """True for a regular file that is not a symlink (the offline build strip keeps only those)."""
    return not os.path.islink(path) and os.path.isfile(path)


def _records(sgl_dir):
    """Return sorted (relative path bytes, hex digest) pairs for the hashed files."""
    found = []
    for dirpath, dirnames, filenames in os.walk(sgl_dir):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        for name in filenames:
            if not name.endswith(".cs"):
                continue
            full = os.path.join(dirpath, name)
            if not _is_regular_file(full):
                continue
            rel = os.path.relpath(full, sgl_dir).replace(os.sep, "/")
            if rel == GENERATED_NAME:
                continue
            with open(full, "rb") as handle:
                data = handle.read().replace(b"\r\n", b"\n")
            found.append((rel.encode("utf-8"), hashlib.sha256(data).hexdigest()))
    found.sort(key=lambda pair: pair[0])
    return found


def compute_id(sgl_dir):
    outer = hashlib.sha256()
    for rel, digest in _records(sgl_dir):
        outer.update(rel + b"\0" + digest.encode("ascii") + b"\n")
    return PREFIX + outer.hexdigest()


def read_version(sgl_dir):
    with open(os.path.join(sgl_dir, "package.json"), "r", encoding="utf-8") as handle:
        return json.load(handle)["version"]


def _script_repo_root():
    return os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


def _default_engine_contract_file():
    """Return the first existing engine contract file for this script."""
    script_dir = os.path.dirname(os.path.abspath(__file__))
    candidates = (
        os.path.join(_script_repo_root(), *DEFAULT_ENGINE_CONTRACT_REL.split("/")),
        os.path.join(os.getcwd(), *DEFAULT_ENGINE_CONTRACT_REL.split("/")),
        os.path.join(script_dir, CUSTOMER_ENGINE_CONTRACT_NAME),
    )
    for candidate in candidates:
        if os.path.isfile(candidate):
            return candidate
    return None


def read_engine_contract(path):
    """Read a bare or ``contract=`` MAJOR.MINOR value from *path*."""
    try:
        with open(path, "r", encoding="utf-8") as handle:
            lines = handle.read().splitlines()
    except FileNotFoundError:
        raise ValueError("engine contract file not found: " + path)
    except OSError as exc:
        raise ValueError("cannot read engine contract file " + path + ": " + str(exc))

    for raw in lines:
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("contract="):
            value = line[len("contract="):]
            if ENGINE_CONTRACT_RE.fullmatch(value):
                return value
            raise ValueError(
                "invalid engine contract value in " + path + ": " + value + " (want MAJOR.MINOR)"
            )
        if ENGINE_CONTRACT_RE.fullmatch(line):
            return line
        if "=" in line:
            # engine-contract.txt carries engine_commit and may gain other metadata.
            continue
        raise ValueError(
            "invalid engine contract value in " + path + ": " + line + " (want MAJOR.MINOR)"
        )
    raise ValueError("engine contract value missing in " + path + " (want MAJOR.MINOR or contract=MAJOR.MINOR)")


def render(sgl_id, version, engine_contract=None):
    """Render SglIdentity.cs. engine_contract=None omits the EngineContract line: the
    two-argument form callers outside this tool use (backend/deploy/tests) keeps working."""
    lines = [
        "// <auto-generated> generated by tools/sgl-identity, do not edit.",
        "// Regenerate: " + FIX_COMMAND,
        "// </auto-generated>",
        "",
        "namespace " + NAMESPACE,
        "{",
        "    /// <summary>",
        "    /// Content id of the Shared.GameLogic sources (record format: tools/sgl-identity).",
        "    /// </summary>",
        "    public static class SglIdentity",
        "    {",
        '        public const string Id = "' + sgl_id + '";',
        '        public const string Version = "' + version + '";',
        "    }",
        "}",
        "",
    ]
    if engine_contract is not None:
        lines.insert(-3, '        public const string EngineContract = "' + engine_contract + '";')
    return "\n".join(lines)


def default_sgl_dir():
    script_root = _script_repo_root()
    for base in (script_root, os.getcwd()):
        candidate = os.path.join(base, *DEFAULT_SGL_REL.split("/"))
        if os.path.isdir(candidate):
            return candidate
    return os.path.join(script_root, *DEFAULT_SGL_REL.split("/"))


def main(argv=None):
    parser = argparse.ArgumentParser(description="Compute or verify the SGL content id.")
    parser.add_argument("--sgl-dir", default=None, help="SGL package folder (default: %s)" % DEFAULT_SGL_REL)
    parser.add_argument(
        "--engine-contract-file",
        default=None,
        help="engine contract version file (default: repository template or engine-contract.txt next to this script)",
    )
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--write", action="store_true", help="regenerate SglIdentity.cs")
    mode.add_argument("--check", action="store_true", help="exit 1 when SglIdentity.cs is stale")
    mode.add_argument("--print", dest="print_id", action="store_true", help="print the id")
    args = parser.parse_args(argv)

    sgl_dir = os.path.abspath(args.sgl_dir) if args.sgl_dir else default_sgl_dir()
    if not os.path.isdir(sgl_dir):
        print("error: SGL folder not found: " + sgl_dir, file=sys.stderr)
        return 2

    sgl_id = compute_id(sgl_dir)
    target = os.path.join(sgl_dir, GENERATED_NAME)

    if args.print_id:
        print(sgl_id)
        return 0

    contract_path = os.path.abspath(args.engine_contract_file) if args.engine_contract_file else _default_engine_contract_file()
    if contract_path is None:
        print(
            "error: engine contract file not found; pass --engine-contract-file PATH",
            file=sys.stderr,
        )
        return 2
    try:
        engine_contract = read_engine_contract(contract_path)
    except ValueError as exc:
        print("error: " + str(exc), file=sys.stderr)
        if args.engine_contract_file and not os.path.exists(contract_path):
            print("hint: provide an existing file with --engine-contract-file PATH", file=sys.stderr)
        return 2

    expected = render(sgl_id, read_version(sgl_dir), engine_contract)
    if args.write:
        with open(target, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(expected)
        print("wrote " + target + " (" + sgl_id + ")")
        return 0

    try:
        with open(target, "r", encoding="utf-8", newline="") as handle:
            current = handle.read().replace("\r\n", "\n")
    except FileNotFoundError:
        current = None
    if current == expected:
        print("ok: " + sgl_id)
        return 0
    state = "missing" if current is None else "stale"
    print("error: " + GENERATED_NAME + " is " + state + " (expected " + sgl_id + ").", file=sys.stderr)
    # Name the script as the caller can run it (the engine path or a customer SglTools/ copy).
    script = os.path.abspath(__file__)
    try:
        script = os.path.relpath(script)
    except ValueError:  # Windows: the script and the cwd are on different drives
        pass
    script = script.replace(os.sep, "/")
    print("Fix: python3 " + script + " --write" + (" --sgl-dir " + args.sgl_dir if args.sgl_dir else ""), file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
