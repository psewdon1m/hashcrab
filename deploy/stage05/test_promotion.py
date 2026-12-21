"""Exercise promotion's transactional result on a local registry/GitHub stand-in."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from release_contract import ROLES
from test_contract import example

BIN = """#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
file = Path(os.environ["FAKE_REGISTRY_STATE"])
state = json.loads(file.read_text())
args = sys.argv[1:]
if Path(sys.argv[0]).name == "docker":
    if args[:3] == ["buildx", "imagetools", "inspect"]:
        address = args[3]
        if address not in state["tags"]:
            print("manifest unknown", file=sys.stderr)
            raise SystemExit(1)
        print(json.dumps({"digest":state["tags"][address]}))
    elif args[:4] == ["buildx", "imagetools", "create", "--tag"]:
        ref, digest = args[4], args[5].split("@")[1]
        if state["fail"] == ref and digest == state["candidate"]:
            raise SystemExit(9)
        state["tags"][ref] = digest
    else:
        raise SystemExit(2)
elif args[:2] == ["api","repos/psewdon1m/hashcrab/releases/latest"]:
    print(state["stable"])
elif args[:2] == ["release","view"]:
    print("{}")
elif args[:2] == ["release","edit"]:
    version = args[2]
    if "--draft=true" in args:
        state["draft"] = version
    if "--latest=true" in args:
        state["stable"] = version
else:
    raise SystemExit(3)
file.write_text(json.dumps(state))
"""


class PromotionStandIn(unittest.TestCase):
    def test_second_latest_failure_restores_both_aliases_and_release(self):
        manifest = example()
        before = {name + ":latest": "sha256:" + digit * 64 for name, digit in zip(ROLES.values(), "12")}
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            binfolder = root / "bin"
            binfolder.mkdir()
            for binary in ("docker", "gh"):
                tool = binfolder / binary
                tool.write_text(BIN)
                tool.chmod(0o755)
            state = root / "mock.json"
            state.write_text(json.dumps(dict(tags=before, stable="v0.0.1", draft="v0.0.2",
                                             fail=ROLES["reader"]+":latest",
                                             candidate=manifest["images"]["reader"].split("@")[1])))
            env = os.environ.copy()
            env["FAKE_REGISTRY_STATE"] = str(state)
            env["PATH"] = str(binfolder) + os.pathsep + env["PATH"]
            source = root / "deployment.json"
            source.write_text(json.dumps(manifest))
            previous = root / "previous.json"
            script = Path(__file__).parent / "promotion.sh"
            subprocess.run(["bash", script, "capture", source, previous], env=env, check=True, capture_output=True)
            result = subprocess.run(["bash", script, "promote", source, previous], env=env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            saved = json.loads(state.read_text())
            self.assertEqual({k:saved["tags"][k] for k in before}, before)
            self.assertEqual(saved["stable"], "v0.0.1")
            self.assertEqual(saved["draft"], "v0.0.2")
            saved["fail"] = ""
            state.write_text(json.dumps(saved))
            subprocess.run(["bash", script, "promote", source, previous], env=env, check=True, capture_output=True)
            promoted = json.loads(state.read_text())
            self.assertEqual(promoted["stable"], "v0.0.2")
            self.assertNotEqual(subprocess.run(["bash", script, "capture", source, previous], env=env,
                                               capture_output=True).returncode, 0)


if __name__ == "__main__":
    unittest.main()
