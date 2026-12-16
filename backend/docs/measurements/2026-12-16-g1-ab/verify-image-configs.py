#!/usr/bin/env python3
"""Verify config digests separately from Docker 29's index/manifest image ids."""
import json
import re

import control as c


def config(which, tag):
    p = c.ssh(which, f"bash -o pipefail -c 'docker save --platform linux/amd64 {tag} | tar -xOf - manifest.json'")
    manifest = json.loads(p.stdout)
    if len(manifest) != 1:
        raise RuntimeError(f"{tag}: expected one linux/amd64 archive manifest")
    path = manifest[0]["Config"]
    digest = re.fullmatch(r"(?:blobs/sha256/)?([0-9a-f]{64})(?:\.json)?", path)
    if not digest:
        raise RuntimeError(f"unrecognised config blob path: {path}")
    return "sha256:" + digest.group(1), manifest[0]


def main():
    images = c.read_json("session/images.json", {})
    evidence = {}
    for img in c.SHAS:
        source, source_manifest = config(c.GENERATOR, f"rpg-mmo/gameserver-dotnet:g1ab-{img}")
        target, target_manifest = config(c.SERVER, f"g1ab/gameserver:{img}")
        if source != target:
            raise RuntimeError(f"image {img}: config digest differs across hosts")
        evidence[img] = dict(checked=c.stamp(), config_digest=source, source_instance=c.GENERATOR,
                             target_instance=c.SERVER, source_manifest=source_manifest, target_manifest=target_manifest)
        images[img]["config_digest"] = source
        c.write("session/image-config-verification.json", json.dumps(evidence, indent=1) + "\n")
        c.write("session/images.json", json.dumps(images, indent=1) + "\n")
        c.log(f"image {img}: linux/amd64 config digest identical on both hosts: {source}")


if __name__ == "__main__":
    main()
