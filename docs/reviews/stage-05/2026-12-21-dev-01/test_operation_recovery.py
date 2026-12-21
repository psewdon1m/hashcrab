"""Local failure injection. No Docker socket, listeners, or working data."""
from pathlib import Path
import json
import sqlite3
import sys
import tempfile
import unittest

sys.path.insert(0,str(Path(__file__).resolve().parents[4]/"deploy/stage05"))

from deploy import Install


class FailReady:
    def __init__(self, previous, fail_restore=False):
        self.previous = previous
        self.fail_restore = fail_restore
        self.activated = None
        self.calls = []

    def compose(self, path, args):
        self.calls.append((path.name, args))
        if path == self.previous and self.fail_restore:
            raise ValueError("simulated offline restore failure")
        self.activated = path

    def switch_nginx(self, fragment):
        self.calls.append(("nginx", fragment))

    def ready(self):
        if self.activated != self.previous:
            raise ValueError("simulated readiness failure")

    def install_jobs(self, directory):
        assert directory == self.previous


class Recovery(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.install = Install.__new__(Install)
        self.install.root = Path(self.temp.name)
        self.install.operation = self.install.root/"operation.json"
        self.install.active = self.install.root/"active.json"
        self.old = {"version":"v0.0.1","revision":"a"*40}
        self.install.active.write_text(json.dumps(self.old))
        self.previous = self.install.path("v0.0.1")
        self.target = self.install.path("v0.0.2")
        self.doc = {"version":"v0.0.2","revision":"b"*40}

    def test_readiness_failure_restores_without_registry(self):
        stack = FailReady(self.previous)
        with self.assertRaisesRegex(ValueError,"^ROLLED_BACK"):
            self.install.switch(stack,self.target,self.doc,{},self.old)
        self.assertEqual(self.install.state(),self.old)
        self.assertEqual(json.loads(self.install.operation.read_text())["phase"],"ROLLED_BACK")
        self.assertIn(("v0.0.1",["up","-d","--pull","never","--force-recreate"]),stack.calls)

    def test_failed_rollback_is_a_distinct_persisted_outcome(self):
        stack = FailReady(self.previous,fail_restore=True)
        with self.assertRaisesRegex(ValueError,"^ROLLBACK_FAILED"):
            self.install.switch(stack,self.target,self.doc,{},self.old)
        self.assertEqual(self.install.state(),self.old)
        self.assertEqual(json.loads(self.install.operation.read_text())["phase"],"ROLLBACK_FAILED")
        with self.assertRaisesRegex(ValueError,"^ROLLBACK_FAILED"):
            self.install.recover(stack)

    def test_restarts_reconcile_an_interrupted_switch(self):
        self.install.journal("SWITCHING","v0.0.1","v0.0.2")
        stack = FailReady(self.previous)
        with self.assertRaisesRegex(ValueError,"^ROLLED_BACK"):
            self.install.recover(stack)
        self.assertEqual(stack.activated,self.previous)
        self.assertEqual(self.install.state(),self.old)

    def test_parallel_operation_stops_before_mutation(self):
        with self.install.lock():
            with self.assertRaisesRegex(ValueError,"already in progress"):
                with self.install.lock():
                    raise AssertionError("unexpected lock acquisition")
        self.assertEqual(self.install.state(),self.old)

    def test_schema_failure_isolated_on_sqlite_copy(self):
        private = self.install.root/"private"
        private.mkdir()
        live = private/"observation.db"
        with sqlite3.connect(live) as db:
            db.execute("CREATE TABLE schema_migrations(version TEXT)")
            db.execute("INSERT INTO schema_migrations VALUES('original')")

        class Migration:
            @staticmethod
            def oneoff(dest,args,private):
                self.assertNotEqual(live.parent,private)
                with sqlite3.connect(private/"observation.db") as db:
                    db.execute("INSERT INTO schema_migrations VALUES('unknown')")

        obj = Migration()
        obj.private = private
        with self.assertRaisesRegex(ValueError,"schema is incompatible"):
            self.install.check_schema(obj,self.target)
        with sqlite3.connect(live) as db:
            self.assertEqual(db.execute("SELECT version FROM schema_migrations").fetchall(),[("original",)])


if __name__=="__main__":
    unittest.main()
