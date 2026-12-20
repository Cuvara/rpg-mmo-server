#!/usr/bin/env python3
"""Keep tenant startup flag lists aligned with the shared Compose commands."""
import collections
import pathlib
import re
import sys


def block(text, pattern):
    match = re.search(pattern, text, re.MULTILINE | re.DOTALL)
    if match is None:
        raise AssertionError("startup command block missing")
    return "\n".join(line for line in match[1].splitlines() if not line.lstrip().startswith("#"))


def flags(text):
    return collections.Counter(re.findall(r"(?<![\w-])--[a-zA-Z][\w.-]*", text))


def main():
    compose = pathlib.Path(sys.argv[1]).read_text(encoding="utf-8")
    wrapper = pathlib.Path(sys.argv[2]).read_text(encoding="utf-8")
    for service, field in (("nakama", "entrypoint"), ("redis", "command")):
        compose_service = block(compose, rf"^  {service}:\n(.*?)(?=^  [\w-]+:|\Z)")
        original = flags(block(compose_service, rf"^    {field}:\n(.*?)(?=^    [\w-]+:|\Z)"))
        runtime = flags(block(wrapper, rf"^{service}\)\n(.*?)(?=^[a-z][\w-]*\)\n|\Z)"))
        assert original and original == runtime, f"{service} startup flags drifted: shared={original}, runtime={runtime}"
    print("Nakama and Redis startup flags match the shared Compose commands")


if __name__ == "__main__":
    main()
