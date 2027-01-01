"""Public path, local control and restart tests. The fixture never contacts a real host."""
from datetime import datetime, timedelta, timezone
from hashlib import sha256
import json
from pathlib import Path
import tempfile
import os
import unittest
from unittest.mock import Mock, patch

import gateway
import public_probe
from host import MARK, ROLES


class Contract(unittest.TestCase):
    def setUp(self):
        hosts = [dict(host=name + ".fixture.test", role=role) for name, role in ROLES.items()]
        hosts[2]["variant"], hosts[3]["variant"] = "v1", "v0"
        files, routes = {}, []
        for host in hosts:
            for path in ("/", "/article", "/.well-known/c4c.json", "/capabilities.json", "/llms.txt", "/sitemap.xml"):
                name = host["host"] + path
                files[name] = sha256(name.encode()).hexdigest()
                routes.append(dict(host=host["host"], path=path, file=name))
        self.plan = public_probe.plan(dict(manifestHash="test", hosts=hosts, pairs=[dict(path="/article")],
                                           routes=routes, files=files), 8443)

    def request(self, host, path, context, external, mcp):
        self.assertTrue(external)
        if path == "/mcp":
            self.assertTrue(mcp)
        probe = next(p for p in self.plan["routes"] if p["host"] == host and p["path"] == path)
        if mcp:
            return probe["expected"], b'{"id":1,"result":{"resultType":"complete"}}'
        return probe["expected"], (host + path).encode()

    def test_public_path_never_uses_internal_bypass(self):
        report = public_probe.check(self.plan, self.request)
        self.assertEqual(public_probe.outcome(self.plan, report), ("ok", ""))
        self.assertEqual(sum(r["status"] == 200 for r in report["routes"]), 13)
        self.assertEqual(sum(r["status"] == 404 for r in report["routes"]), 11)
        self.assertEqual(sum(r["mcp"] for r in self.plan["routes"]), 2)
        for bad in [404, 503, None]:
            report["routes"][0]["status"] = bad
            self.assertEqual(public_probe.outcome(self.plan, report)[0], "unknown" if bad is None else "failed")
        report = public_probe.check(self.plan, lambda *a, **kw: (200, b"substitute"))
        self.assertEqual(public_probe.outcome(self.plan, report)[0], "failed")
        report["plan"] = "another"
        with self.assertRaises(ValueError):
            public_probe.outcome(self.plan, report)


class Schedule(unittest.TestCase):
    def test_diagnostics_from_window_and_probe(self):
        import sqlite3
        with tempfile.TemporaryDirectory() as folder, sqlite3.connect(":memory:") as db:
            root = Path(folder)
            db.executescript("""
                CREATE TABLE twins_windows(id,state,ends_at);
                CREATE TABLE twins_probes(window_id,side,checked_at,state,reason,consecutive);
                INSERT INTO twins_windows VALUES('active','OBSERVING','2099-01-01T00:00:00Z');
                INSERT INTO twins_probes VALUES('active','host','2020-01-01T00:00:00Z','ok','',0);
            """)
            stack = Mock(root=root, gate=root / "public")
            with patch.object(gateway, "boot_id", return_value="fixture"), patch.object(gateway, "boot_time", gateway.now):
                status = gateway.diagnostics(stack, db)
            self.assertEqual(status["host"]["state"], "stale")
            self.assertEqual(status["external"]["state"], "unknown")

    def test_overdue_backup_restart(self):
        import sqlite3
        from deploy import Install
        with tempfile.TemporaryDirectory() as folder:
            private = Path(folder)
            with sqlite3.connect(private / "observation.db") as db:
                db.execute("CREATE TABLE audit_events(action,outcome,occurred_at)")
                now = datetime(2027, 1, 1, tzinfo=timezone.utc)
                db.execute("INSERT INTO audit_events VALUES('backup_verified','success',?)",
                           ((now - timedelta(hours=23)).isoformat(),))
            root = Mock(private=private)
            with patch("deploy.command") as run, patch.object(gateway, "now", return_value=now):
                self.assertFalse(Install.catch_up(None, root))
                run.assert_not_called()
                with sqlite3.connect(private / "observation.db") as db:
                    db.execute("UPDATE audit_events SET occurred_at=?", ((now - timedelta(hours=25)).isoformat(),))
                self.assertTrue(Install.catch_up(None, root))
                run.assert_called_once_with(["systemctl", "start", "--no-block", "hashcrab-stage05-daily.service"])

    def test_calendar_and_public_timer(self):
        from stack import Stack
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            (root / "compose.env").write_text("READER_PLAN=/fixture/plan\\n")
            stack = Stack(root, {}, True)
            def save(path, body, *args):
                (root / path.name).write_text(body)
            with patch("stack.atomic", side_effect=save), patch("stack.command"), patch.object(stack, "check_legacy_jobs"):
                stack.install_jobs(root)
            daily = (root / "hashcrab-stage05-daily.timer").read_text().splitlines()
            self.assertIn("Persistent=true", daily)
            self.assertIn("OnCalendar=*-*-* 00:00:00 UTC", daily)
            self.assertIn("OnUnitActiveSec=60s", (root / "hashcrab-stage05-public.timer").read_text().splitlines())


class Recovery(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dest = Path(tmp.name)
        self.stack = Mock(root=self.dest, fixture=True, gate=self.dest / "public", cfg={"MCP_ENABLED": "true"})
        self.stack.open_gate.side_effect = lambda content: self.stack.gate.write_text(json.dumps(content))
        self.stack.close_gate.side_effect = lambda: self.stack.gate.unlink(missing_ok=True)
        self.stack.edge_checks.return_value = [{"ok": True}]
        self.install = Mock()
        self.doc = dict(version="v0.0.9", revision="x", images={})
        self.install.state.return_value = self.doc
        (self.dest / "deployment.json").write_text(json.dumps(self.doc))
        (self.dest / "nginx.conf").write_bytes(b"edge")
        nginx = self.dest / "live"
        nginx.write_bytes(MARK + b"edge")
        self.now = datetime(2027, 1, 1, tzinfo=timezone.utc)
        stamp = self.now.isoformat()
        self.window = dict(id="sample", state="OBSERVING", starts_at=stamp, opened_at=stamp, admitted_at=stamp,
                           admission_sha256="a"*64, admission_mode="local", registry_hash="test", manifest_hash="hash",
                           ends_at=(self.now + timedelta(days=28)).isoformat())
        self.gate = dict(window="sample", manifest="hash", endsAt=self.window["ends_at"])
        for name, value in (("NGINX", nginx), ("now", lambda: self.now), ("manifest", lambda doc: doc),
                            ("plan", lambda *a: {"manifest": "hash"}), ("record", Mock()), ("boot_time", lambda: self.now)):
            change = patch.object(gateway, name, value)
            change.start()
            self.addCleanup(change.stop)
        self.stack.open_gate(self.gate)
        with patch.object(gateway, "boot_id", return_value="old"), patch.object(gateway, "atomic",
                side_effect=lambda p, s, mode: (p.write_text(s), p.chmod(mode))):
            gateway.issue(self.install, self.stack, self.dest, self.window, "a"*64)
        self.stack.close_gate()
        self.stack.open_gate.reset_mock()

    def run_transition(self, boot):
        with patch.object(gateway, "boot_id", return_value=boot), patch.object(gateway, "atomic",
                side_effect=lambda p, s, mode: (p.write_text(s), p.chmod(mode))):
            return gateway.reconcile(self.install, self.stack, self.dest, self.window)

    def test_restart_and_manual_close(self):
        if not hasattr(os, "getuid") or os.getuid() != 0:
            self.skipTest("root ownership check")
        with self.assertRaisesRegex(ValueError, "closed_on_current_boot"):
            self.run_transition("old")
        self.assertEqual(self.run_transition("next"), "recovered")
        self.assertEqual(self.run_transition("next"), "open")
        self.stack.open_gate.assert_called_once()
        self.stack.verify_isolation.assert_called_once()
        gateway.revoke(self.stack)
        with self.assertRaisesRegex(ValueError, "no_approved_open"):
            self.run_transition("later")

    def test_wrong_approval_expiry_and_isolation(self):
        if not hasattr(os, "getuid") or os.getuid() != 0:
            self.skipTest("root ownership check")
        self.window["admission_sha256"] = "b"*64
        with self.assertRaisesRegex(ValueError, "approval_mismatch"):
            self.run_transition("next")
        self.window["admission_sha256"] = "a"*64
        self.now += timedelta(days=28)
        with self.assertRaisesRegex(ValueError, "outside_window"):
            self.run_transition("next")
        self.now -= timedelta(days=28)
        self.stack.verify_isolation.side_effect = ValueError("isolation")
        with self.assertRaisesRegex(ValueError, "isolation"):
            self.run_transition("next")
        self.stack.open_gate.assert_not_called()
