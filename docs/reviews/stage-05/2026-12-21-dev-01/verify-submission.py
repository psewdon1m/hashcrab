#!/usr/bin/env python3
"""Check the completeness and integrity of an exported D01-D18 decision."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import sys

IDS = {f"D{i:02d}" for i in range(1, 19)}


def ensure(valid, message):
    if not valid:
        raise ValueError(message)


def sha256(path):
    with path.open("rb") as inp:
        return hashlib.file_digest(inp, "sha256").hexdigest()


def artifact(root, name):
    path = PurePosixPath(name)
    ensure(not path.is_absolute() and path.parts and ".." not in path.parts and path.as_posix() == name,
           "untrusted evidence path")
    file = root.joinpath(*path.parts)
    ensure(file.resolve().is_relative_to(root) and file.is_file() and not file.is_symlink(),
           f"missing regular evidence {name}")
    return file


def verify(root):
    document = json.loads((root / "checks.json").read_text())
    ensure(document["schema"] == "hashcrab-stage05-acceptance.v1" and
           re.fullmatch(r"[0-9a-f]{40}", document["revision"]), "invalid evidence schema or revision")
    items = document["criteria"]
    ensure(len(items) == 18 and {row["id"] for row in items} == IDS, "criteria must contain all 18 unique IDs")
    results = {}
    for row in items:
        status = row["status"]
        ensure(status in {"PASS", "FAIL", "BLOCKED"} and row["reason"].strip(), "missing criterion status or reason")
        files = row["artifacts"]
        ensure(files or status != "PASS", f"{row['id']} has no proof")
        for entry in files:
            target = artifact(root, entry["path"])
            ensure(sha256(target) == entry["sha256"], f"proof checksum differs: {entry['path']}")
        results[row["id"]] = status
    inventory = {}
    for line in (root / "SHA256SUMS").read_text().splitlines():
        digest, separator, name = line.partition("  ")
        ensure(separator and re.fullmatch(r"[0-9a-f]{64}", digest) and name not in inventory
               and name != "SHA256SUMS", "invalid checksum inventory")
        ensure(sha256(artifact(root, name)) == digest, f"checksum differs: {name}")
        inventory[name] = digest
    expected = {path.relative_to(root).as_posix() for path in root.rglob("*") if path.is_file() and path.name != "SHA256SUMS"}
    ensure(set(inventory) == expected, "checksum inventory differs from the submitted evidence")
    return results


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("folder", type=Path, nargs="?", default=Path(__file__).parent)
    args = parser.parse_args()
    try:
        results = verify(args.folder.resolve(strict=True))
    except (OSError, ValueError, KeyError) as error:
        print(error, file=sys.stderr)
        return 1
    print(json.dumps(results, sort_keys=True))
    return int(any(status != "PASS" for status in results.values()))


if __name__ == "__main__":
    sys.exit(main())
