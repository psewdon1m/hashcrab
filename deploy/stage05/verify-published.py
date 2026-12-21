#!/usr/bin/env python3
"""Read-only verification of the selected GitHub Release and both GHCR packages."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile

from release_contract import API, assets, digest_file, download, fetch_json, manifest, release, require, resolved_bundle


def output(*args, env=None):
    return subprocess.check_output(args, text=True, env=env, timeout=300)


def verify(version, root):
    root.mkdir(mode=0o750)
    doc = resolved_bundle(version, root)
    value = release(doc["version"])
    tag = value["tag_name"]
    require(version != "latest" or release("latest")["tag_name"] == tag, "latest changed during verification")
    inventory = assets(value)
    for name, item in doc["assets"].items():
        path = root / name
        if not path.exists():
            download(inventory[name], path)
        require(path.stat().st_size == item["size"] and digest_file(path) == item["sha256"], "downloaded asset does not match manifest")
    ci_id = doc["ci"].rsplit("/", 1)[1]
    ci = fetch_json(f"{API}/actions/runs/{ci_id}")
    require(ci["head_sha"] == doc["revision"] and ci["event"] == "push" and ci["head_branch"] == "main"
            and ci["conclusion"] == "success" and ci["path"] == ".github/workflows/ci.yml",
            "published release lacks successful exact main CI")
    runs = fetch_json(f"{API}/actions/workflows/release.yml/runs?head_sha={doc['revision']}&event=push")
    successful = next((r for r in runs["workflow_runs"] if r["conclusion"] == "success" and r["head_branch"] == tag), None)
    require(successful, "published release workflow has not succeeded")
    checked = {}
    with tempfile.TemporaryDirectory() as config:
        prefix = ("docker", "--config", config)
        for role, pinned in doc["images"].items():
            name, want = pinned.rsplit("@", 1)
            tags = ["latest", tag, "sha-"+doc["revision"]] if version == "latest" else [tag, "sha-"+doc["revision"]]
            for alias in tags:
                ref = name+":"+alias
                details = output(*prefix, "buildx", "imagetools", "inspect", ref, "--format", "{{json .Manifest}}")
                require(json.loads(details)["digest"] == want, f"registry tag {ref} points at a different manifest")
                output(*prefix, "pull", "--platform", "linux/amd64", ref)
            output(*prefix, "pull", "--platform", "linux/amd64", pinned)
            image = json.loads(output(*prefix, "image", "inspect", pinned))[0]
            require(image["Architecture"] == "amd64" and image["Os"] == "linux" and pinned in image["RepoDigests"],
                    "pulled image does not match the locked linux/amd64 digest")
            checked[role] = {"digest": pinned, "tags": tags, "config": image["Id"], "anonymous": True}
    return {"version": tag, "revision": doc["revision"], "release": value["html_url"], "ci": doc["ci"],
            "releaseRun": successful["html_url"], "images": checked, "files": len(doc["assets"])}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", default="latest")
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    result = verify(args.version, args.out)
    print(json.dumps(result, indent=2))
