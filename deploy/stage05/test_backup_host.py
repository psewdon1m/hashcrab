import json
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from deploy import Install
from stack import APP, GIB, BACKUP_HEADROOM, MaintenanceFailure, Stack


class HostBackupTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.stack = Stack(self.root, {}, True)
        self.stack.private.mkdir()
        self.archives = self.stack.private / "backups"
        self.archives.mkdir()

    def test_delayed_delivery_is_distinct_from_retained_bytes(self):
        with patch.object(self.stack, "offload_enabled", return_value=True):
            archive = self.archives / "hashcrab-20261201T012345Z-01234567.zip"
            archive.write_bytes(b"confirmed")
            self.assertIsNone(self.stack.delivery([archive])["pendingBytes"])
            info = archive.stat()
            marker = self.archives / ".delivered.json"
            marker.write_text(json.dumps(dict(at=1, files={archive.name: [info.st_size, info.st_mtime_ns, info.st_ino]})))
            marker.chmod(0o600)
            with patch("stack.APP", info.st_uid):
                for n in range(2, 5):
                    (self.archives / f"hashcrab-2026120{n}T012345Z-01234567.zip").write_bytes(b"waiting")
                report = self.stack.delivery(list(self.archives.glob("*.zip")))
                self.assertEqual((report["confirmedBytes"], report["pendingCount"], report["pendingBytes"]), (9, 3, 21))
                archive.write_bytes(b"different size")
                self.assertEqual(self.stack.delivery([archive])["confirmedBytes"], 0)

    def test_space_floor_uses_larger_limit_and_accepts_boundary(self):
        for total, reserve in ((19 * GIB, 4 * GIB), (25 * GIB + 1, 5 * GIB + 1)):
            work = 900 << 20
            with self.subTest(total=total), patch("stack.shutil.disk_usage") as usage:
                usage.return_value = shutil._ntuple_diskusage(total, 0, reserve + work)
                self.stack.transfer_space("backup", work)
                usage.return_value = shutil._ntuple_diskusage(total, 0, reserve + work - 1)
                with self.assertRaisesRegex(MaintenanceFailure, f"category=space.*reserveBytes={reserve}"):
                    self.stack.transfer_space("backup", work)

    def test_budget_accounts_for_wal_zip_and_restore_before_mounting(self):
        with patch.object(self.stack, "backup_directory", return_value=self.archives), \
             patch.object(self.stack, "transfer_file", side_effect=(100 << 20, 4 << 20, 32 << 10)), \
             patch.object(self.stack, "transfer_space", side_effect=MaintenanceFailure("backup", "space", 1)) as preflight, \
             patch.object(self.stack, "transfer") as launch:
            with self.assertRaises(MaintenanceFailure):
                self.stack.backup(self.root, "new.zip")
            budget = 104 << 20
            preflight.assert_called_once_with("backup", 3 * budget + budget // 100 + BACKUP_HEADROOM)
            launch.assert_not_called()

    def test_restore_rejects_existing_target_or_sidecar(self):
        (self.stack.private / "restore-x.db-wal").touch()
        with patch.object(self.stack, "verify_backup") as verify:
            with self.assertRaisesRegex(ValueError, "restore target or sidecar"):
                self.stack.restore_backup(self.root, "x.zip", "restore-x.db")
            verify.assert_not_called()

    def test_storage_validation_rejects_links_and_excess_permissions(self):
        unsafe = self.root / "link"
        unsafe.symlink_to(self.archives)
        with self.assertRaisesRegex(MaintenanceFailure, "unsafe-storage"):
            self.stack.transfer_directory(unsafe, APP, "backup")
        bad_file = self.root / "unsafe-file"
        bad_file.touch(mode=0o666)
        bad_file.chmod(0o666)
        with self.assertRaisesRegex(MaintenanceFailure, "unsafe-storage"):
            self.stack.transfer_file(bad_file, "backup")

    def test_staging_is_cleaned_on_failed_backup_and_keeps_previous_zip(self):
        existing = self.archives / "old.zip"
        existing.write_bytes(b"previous")
        with patch.object(self.stack, "transfer_directory", return_value=self.archives.stat().st_dev), \
             patch("stack.os.chown"), patch.object(self.stack, "oneoff") as command:
            def fail(_dest, _args, *, mounts, transfer):
                self.assertTrue(transfer)
                source = Path(next(x for x in mounts if x.startswith("type=bind")).split(",")[1][4:])
                (source / "partial.tmp").write_bytes(b"unverified")
                raise MaintenanceFailure("backup", "space", 1)
            command.side_effect = fail
            with self.assertRaises(MaintenanceFailure):
                self.stack.transfer(self.root, "backup", self.archives / "new.zip", [])
            self.assertEqual(list((self.root / "backup-work").iterdir()), [])
        self.assertEqual(existing.read_bytes(), b"previous")
        self.assertFalse((self.archives / "new.zip").exists())

    def test_timeout_keeps_uncertain_attempt_private(self):
        with patch.object(self.stack, "transfer_directory", return_value=self.archives.stat().st_dev), \
             patch("stack.os.chown"), patch.object(self.stack, "oneoff", side_effect=MaintenanceFailure("backup", "timeout", 124)), \
             patch("stack.docker", return_value=SimpleNamespace(returncode=1)):
            with self.assertRaises(MaintenanceFailure):
                self.stack.transfer(self.root, "backup", self.archives / "new.zip", [])
        (attempt,) = (self.root / "backup-work").iterdir()
        self.assertEqual(stat.S_IMODE(attempt.stat().st_mode), 0o700)
        self.assertFalse((self.archives / "new.zip").exists())

    def test_offload_skips_zip_pruning_and_default_keeps_seven(self):
        for i in range(9):
            (self.archives / f"hashcrab-20261223T01010{i}Z-12345678.zip").touch()
        with patch.object(self.stack, "backup_directory", return_value=self.archives), \
             patch.object(self.stack, "offload_enabled", side_effect=(True, False)):
            self.stack.prune_backups()
            self.assertEqual(len(list(self.archives.iterdir())), 9)
            self.stack.prune_backups()
            self.assertEqual(len(list(self.archives.iterdir())), 7)
            self.assertEqual(min(p.name for p in self.archives.iterdir()), "hashcrab-20261223T010102Z-12345678.zip")

    def test_unsafe_offload_marker_blocks_zip_removal(self):
        marker = self.root / "offload-enabled"
        marker.symlink_to("absent")
        with patch.object(self.stack, "backup_directory") as directory:
            with self.assertRaisesRegex(ValueError, "ZIP pruning is suspended"):
                self.stack.prune_backups()
        directory.assert_not_called()

    def test_daily_stops_on_operation_failure_without_pruning(self):
        install = Install(SimpleNamespace(root=str(self.root)))
        stack = Mock()
        args = SimpleNamespace(action="_job", job="daily")
        stack.oneoff.side_effect = MaintenanceFailure("retention", "busy", 1)
        with patch.object(install, "state", return_value={"version": "v0.0.7"}), \
             patch.object(install, "backup", return_value={"backup": "verified.zip"}) as backup:
            with self.assertRaisesRegex(MaintenanceFailure, "operation=retention category=busy code=1"):
                install.perform(stack, args)
        backup.assert_called_once()
        stack.rotate.assert_not_called()
        stack.prune_backups.assert_not_called()

    def test_host_restore_returns_the_verified_manifest(self):
        install = Install(SimpleNamespace(root=str(self.root)))
        stack = Mock()
        args = SimpleNamespace(action="restore", archive="verified.zip", name="separate")
        stack.restore_backup.return_value = {"appVersion": "v0.0.7"}
        with patch.object(install, "state", return_value={"version": "v0.0.7"}):
            result = install.perform(stack, args)
        stack.restore_backup.assert_called_once_with(self.root / "releases/v0.0.7", "verified.zip", "restore-separate.db")
        self.assertEqual(result, {"state": "VERIFIED_RESTORE", "target": "restore-separate.db",
                                  "verified": {"appVersion": "v0.0.7"}})

    def test_upgrade_backs_up_current_release_before_staging_candidate(self):
        install = Install(SimpleNamespace(root=str(self.root)))
        old = {"version": "v0.0.7", "edition": "publication-20261223T012000Z"}
        stack = Mock()
        stack.backup.side_effect = MaintenanceFailure("backup", "space", 1)
        # The host journal sets root ownership. This unit test checks ordering
        # without requiring the CI runner to chown its temporary directory.
        with patch.object(install, "state", return_value=old), patch.object(install, "check_window"), \
             patch.object(install, "journal") as journal:
            with self.assertRaisesRegex(MaintenanceFailure, "category=space"):
                install.activate(stack, self.root / "kit", {"version": "v0.0.8"})
        journal.assert_called_once_with("DOWNLOADING", old["version"], "v0.0.8")
        path, name = stack.backup.call_args.args
        self.assertEqual(path, install.path(old["version"], old["edition"]))
        self.assertRegex(name, r"^hashcrab-[0-9TZ]+-[0-9a-f]{8}\.zip$")
        stack.stage.assert_not_called()
        self.assertFalse(install.path("v0.0.8").exists())

    def test_oneoff_reports_categories_without_raw_stderr(self):
        doc = self.root / "deployment.json"
        doc.write_text(json.dumps({"images": {"app": "fixture"}}))
        for expected, error in (("space", b"database or disk is full"),
                                ("busy", b"database is locked"), ("archive-limit", b"exceeds configured limit"),
                                ("permissions", b"permission denied"), ("command", b"unexpected")):
            with self.subTest(expected=expected), patch("stack.manifest", side_effect=lambda value: value), \
                 patch("stack.docker", return_value=subprocess.CompletedProcess([], 1, b"{}", b"private-line " + error)):
                with self.assertRaisesRegex(MaintenanceFailure, f"operation=backup category={expected} code=1") as fault:
                    self.stack.oneoff(self.root, ["backup"])
                self.assertNotIn("private-line", str(fault.exception))
                self.assertEqual(self.stack.oneoff(self.root, ["backup"], check=False), "{}")


if __name__ == "__main__":
    unittest.main()
