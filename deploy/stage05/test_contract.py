import copy
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

from host import parse, encode, safe_path
from release_contract import API, SOURCE, BoundedRedirects, asset_digest, checked_https, extract_package, manifest, response, semver


def example():
    tag = "v0.0.2"
    files = ["hashcrab-install.tar.gz", f"hashcrab-{tag}-linux-amd64.zip", "bootstrap.sh", "SHA256SUMS"]
    return dict(schema="hashcrab-deployment.v1", product="hashcrab", platform="linux/amd64", source=SOURCE,
                version=tag, revision="1" * 40, installer=1, database="twins-sqlite.v1", config="baseline-config.v1",
                ci=f"{SOURCE}/actions/runs/42",
                images={"app": "ghcr.io/psewdon1m/hashcrab@sha256:" + "a" * 64,
                        "reader": "ghcr.io/psewdon1m/hashcrab-reader@sha256:" + "b" * 64},
                assets={name: {"url": f"{SOURCE}/releases/download/{tag}/{name}", "sha256": "c" * 64, "size": 100}
                        for name in files})


class DeploymentContracts(unittest.TestCase):
    def test_manifest_rejects_changed_identity(self):
        source = example()
        self.assertEqual(manifest(source, "v0.0.2", "1" * 40), source)
        edits = [("source", "https://github.com/other/name"), ("database", "unknown"), ("installer", 2),
                 ("version", "v0.0.2-rc.1"), ("revision", "abc"), ("platform", "linux/arm64"),
                 ("images", {"app": source["images"]["app"]})]
        for key, value in edits:
            with self.subTest(key=key):
                changed = copy.deepcopy(source)
                changed[key] = value
                with self.assertRaises(ValueError):
                    manifest(changed)
        with self.assertRaises(ValueError):
            manifest(source, sha="2" * 40)
        changed = copy.deepcopy(source)
        changed["images"]["reader"] = changed["images"]["app"]
        with self.assertRaises(ValueError):
            manifest(changed)
        self.assertGreater(semver("v0.0.10"), semver("v0.0.2"))

    def test_github_redirect_and_asset_guard(self):
        checked_https(SOURCE)
        self.assertEqual(asset_digest(dict(digest="sha256:" + "a" * 64, size=1)), "a" * 64)
        for url in ["http://github.com/", "https://github.com.example/", "https://github.com@other.test/"]:
            with self.assertRaises(ValueError):
                checked_https(url)
        for bad in [dict(size=1), dict(digest="sha256:" + "a" * 64, size=0)]:
            with self.assertRaises(ValueError):
                asset_digest(bad)

    def test_archives_reject_links_and_traversal(self):
        for name, kind in [("../escaped", tarfile.REGTYPE), ("/escaped", tarfile.REGTYPE), ("link", tarfile.SYMTYPE)]:
            with self.subTest(name=name), tempfile.TemporaryDirectory() as directory:
                folder = Path(directory)
                package = folder / "test.tar.gz"
                with tarfile.open(package, "w:gz") as writer:
                    info = tarfile.TarInfo(name)
                    info.type = kind
                    info.linkname = ".."
                    writer.addfile(info, io.BytesIO())
                with self.assertRaises(ValueError):
                    extract_package(package, folder / "kit")
        with tempfile.TemporaryDirectory() as directory:
            folder = Path(directory)
            package = folder / "test.tar.gz"
            with tarfile.open(package, "w:gz") as writer:
                info = tarfile.TarInfo("deploy.sh")
                info.mode = 0o6755
                info.size = 4
                writer.addfile(info, io.BytesIO(b"test"))
            extract_package(package, folder / "kit")
            file = folder / "kit/deploy.sh"
            self.assertEqual(file.read_bytes(), b"test")
            self.assertEqual(file.stat().st_mode & 0o7777, 0o755)

    def test_metadata_token_is_never_sent_to_assets_or_redirects(self):
        cdn = "https://release-assets.githubusercontent.com/test"
        token = "unit_test.header-payload.signature"
        with patch.dict("os.environ", {"HASHCRAB_GITHUB_API_TOKEN": token}), patch("release_contract.build_opener") as opener:
            response(API + "/releases/latest")
            api = opener.return_value.open.call_args.args[0]
            self.assertEqual(api.get_header("Authorization"), "Bearer " + token)
            redirected = BoundedRedirects().redirect_request(api, None, 302, "", {}, cdn)
            self.assertIsNone(redirected.get_header("Authorization"))
            for url in (SOURCE + "/releases/download/v0.0.2/bootstrap.sh", cdn, "https://api.github.com/repos/other/repo"):
                response(url)
                self.assertIsNone(opener.return_value.open.call_args.args[0].get_header("Authorization"))
        with patch.dict("os.environ", {"HASHCRAB_GITHUB_API_TOKEN": "test\r\nextra: header"}):
            with self.assertRaisesRegex(ValueError, "invalid characters"):
                response(API + "/releases/latest")

    def test_dotenv_has_no_shell_expansion(self):
        value = {"PASSWORD_HASH": "$2a$10$literal", "OPTION": "$(false)"}
        self.assertEqual(parse(encode(value)), value)
        with self.assertRaises(ValueError):
            parse("OPT=x\nOPT=y")
        for path in ["relative", "/path with space", "/out/../root", "/x;false"]:
            with self.assertRaises(ValueError):
                safe_path(path)


if __name__ == "__main__":
    unittest.main()
