import contextlib
import hashlib
import io
import json
import os
from pathlib import Path
import sqlite3
import tempfile
import time
import unittest
import zipfile
from unittest.mock import patch

import export
import pull


def fixture(path, wrong_count=False):
    db = path.parent / "fixture.db"
    with contextlib.closing(sqlite3.connect(db)) as conn:
        for table in pull.TABLES:
            conn.execute(f"CREATE TABLE {table} (id INT)")
        conn.execute("CREATE TABLE schema_migrations (version TEXT)")
        conn.execute("INSERT INTO schema_migrations VALUES('v1')")
        conn.commit()
    manifest = dict(schemaVersion="hashcrab.backup.v1", application="hashcrab", restoreMode="create-new",
                    databaseSchema=["v1"], recordCounts=dict.fromkeys(pull.TABLES, int(wrong_count)), members=[])
    with zipfile.ZipFile(path, "x", zipfile.ZIP_DEFLATED) as z:
        for name, data in [("README.txt", b"restore"), ("data/hashcrab.db", db.read_bytes())]:
            z.writestr(name, data)
            manifest["members"].append(dict(path=name, size=len(data), sha256=hashlib.sha256(data).hexdigest()))
        z.writestr("manifest.json", json.dumps(manifest))
    db.unlink()
    path.chmod(0o600)


@unittest.skipUnless(os.name == "posix", "Linux server fixture")
class Transfer(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.pc = self.root / "pc"
        self.pc.mkdir()
        self.paths = [self.root / f"hashcrab-202612{i:02d}T142000Z-bbcdecda.zip" for i in range(1, 6)]
        for path in self.paths:
            fixture(path)
        self.since = time.time() - 180000
        for i, path in enumerate(self.paths):
            if i != 2:
                when = self.since + (100 if i else -100)
                os.utime(path, (when, when))
        self.calls = []

    def send(self, request, stream=None):
        self.calls.append(request["op"])
        directory = os.open(self.root, os.O_DIRECTORY)
        try:
            data = stream or io.BytesIO()
            export.respond(directory, request, data, os.getuid(), self.since)
            if not stream:
                return json.loads(data.getvalue())
        finally:
            os.close(directory)

    def test_delivery_freshness_and_retry(self):
        import datetime
        import subprocess
        newest = self.root / "hashcrab-20261206T142000Z-bbcdecda.zip"
        fixture(newest)
        def interrupted(request, stream=None):
            if request["op"] == "get":
                stream.write(b"partial")
                raise subprocess.CalledProcessError(255, ["ssh", "private"])
            return self.send(request, stream)
        with self.assertRaises(subprocess.CalledProcessError) as caught:
            pull.pull(self.pc, interrupted, True)
        self.assertEqual(pull.diagnostic("get", caught.exception),
                         dict(ok=False, stage="get", error="CalledProcessError", code=255))
        self.assertEqual(list(self.pc.iterdir()), [])
        self.assertNotIn("ack", self.calls)
        self.assertTrue(newest.exists())
        self.assertEqual(pull.pull(self.pc, self.send, False)["downloaded"], 6)
        report = pull.pull(self.pc, self.send, False)
        self.assertEqual((report["verified"], report["downloaded"]), (6, 0))
        rows = self.send({"op": "list"})["files"]
        now = datetime.datetime(2026, 12, 6, 15, tzinfo=datetime.timezone.utc)
        self.assertTrue(pull.freshness(rows, now)["sourceFresh"])
        self.assertFalse(pull.freshness(rows, now + datetime.timedelta(days=2))["deliveredFresh"])

    def test_only_confirmed_old_files_with_two_generations_retained(self):
        self.assertEqual(pull.pull(self.pc, self.send, False)["downloaded"], 5)
        self.assertTrue(all(p.exists() for p in self.paths))
        result = pull.pull(self.pc, self.send, True)
        self.assertEqual((result["downloaded"], result["removed"]), (0, 1))
        self.assertEqual([p.exists() for p in self.paths], [True, False, True, True, True])
        self.assertEqual(pull.pull(self.pc, self.send, True)["removed"], 0)
        self.assertEqual(len(list(self.pc.glob("*.zip"))), 5)

    def test_changed_inventory_rejected(self):
        rows = self.send({"op": "list"})["files"]
        for invalid in (rows[:-1], [dict(rows[0], sha256="0"*64), *rows[1:]]):
            with self.assertRaises(ValueError):
                self.send({"op": "ack", "files": invalid})
        self.assertTrue(all(p.exists() for p in self.paths))

    def test_disconnect_and_truncated_output(self):
        for fail in (True, False):
            def broken(request, stream=None):
                if stream is None:
                    return self.send(request)
                stream.write(b"interrupted")
                if fail:
                    raise ConnectionError()
            with self.assertRaises((ConnectionError, ValueError)):
                pull.pull(self.pc, broken, True)
            self.assertFalse(list(self.pc.iterdir()))
            self.assertNotIn("ack", self.calls)

    def test_no_space(self):
        with patch.object(pull.shutil, "disk_usage") as disk:
            disk.return_value.free = 50
            with self.assertRaisesRegex(ValueError, "download-space"):
                pull.pull(self.pc, self.send, True)
        self.assertEqual(self.calls, ["list"])

    def test_bad_counts_and_existing_damage(self):
        self.paths[0].unlink()
        fixture(self.paths[0], wrong_count=True)
        with self.assertRaisesRegex(ValueError, "record-count"):
            pull.pull(self.pc, self.send, True)
        conflict = self.pc / self.paths[0].name
        conflict.write_bytes(b"damaged")
        with self.assertRaisesRegex(ValueError, "size"):
            pull.pull(self.pc, self.send, True)
        self.assertEqual(conflict.read_bytes(), b"damaged")
        self.assertNotIn("ack", self.calls)

    def test_reject_symlink_and_arbitrary_path(self):
        for name in ("../observation.db", "file.zip", self.paths[0].name + "\n"):
            with self.assertRaises(ValueError):
                self.send({"op": "get", "name": name}, io.BytesIO())
        self.paths[-1].unlink()
        self.paths[-1].symlink_to(self.paths[0])
        with self.assertRaises(OSError):
            pull.pull(self.pc, self.send, True)
        self.assertNotIn("ack", self.calls)


if __name__ == "__main__":
    unittest.main()
