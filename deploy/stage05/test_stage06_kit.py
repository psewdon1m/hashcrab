"""Check the actual installer archive without deploying or starting the fixture."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest

from package import BASE, FILES, package
from release_contract import digest_file, extract_package


class RecoveryKitTests(unittest.TestCase):
    def test_install_kit_includes_complete_disabled_tools(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "hashcrab"
            binary.write_bytes(b"offline fixture")
            out = root / "assets"
            kit = root / "kit"
            package(SimpleNamespace(version="v0.0.8", revision="1" * 40, ci_run="1", toolchain="fixture",
                                    app="a" * 64, reader="b" * 64, epoch=1798030000,
                                    out=out, evidence=[], binary=binary))
            metadata = json.loads((out / "deployment.json").read_text())
            for name, asset in metadata["assets"].items():
                self.assertEqual(digest_file(out / name), asset["sha256"])
            extract_package(out / "hashcrab-install.tar.gz", kit)
            self.assertEqual({file.relative_to(kit).as_posix() for file in kit.rglob("*") if file.is_file()},
                             set(FILES) | {"hashcrab"})
            for name, source in FILES.items():
                self.assertEqual((kit / name).read_bytes(), (BASE / source).read_bytes())
            for name in ("pull.py", "export.py", "Install-Pull.ps1", "README.md"):
                self.assertTrue((kit / "offload" / name).is_file())
            self.assertIs(json.loads((kit / "soak/plan.json").read_bytes())["approved"], False)
            self.assertIn(b"max_backup_bytes: 2147483648", (kit / "inputs/lab.yaml").read_bytes())
            result = subprocess.run([sys.executable, "-B", kit / "soak/soak.py"], cwd=root,
                                    check=True, timeout=20, capture_output=True)
            self.assertEqual(json.loads(result.stdout)["plannedRequests"], 216000)
            self.assertEqual({p.name for p in root.iterdir()}, {"hashcrab", "kit", "assets"})
