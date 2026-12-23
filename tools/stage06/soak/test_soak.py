"""Deterministic acceptance fixtures. No real HTTP, Docker, or wall-clock sleeps."""

from collections import Counter
from contextlib import redirect_stdout
from datetime import datetime, timedelta, timezone
from io import StringIO
import copy
import json
from pathlib import Path
import sqlite3
from subprocess import CompletedProcess, TimeoutExpired
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from backend import Backend
from checkpoint import Journal, atomic_json, digest, storage_anchor
from finalization import assess, daily_growth, finalize
from fixture import compose_config, nginx_configuration
from operations import OperationError, ingest_and_classify, run_operation
from plan import LOGGED, MIX, ROLES, plan_summary, read_plan, schedule
from runner import Batches, MAX_PENDING, run
from soak import approved, main, resource_guard

HERE = Path(__file__).resolve().parent
PLAN, ORDINARY = read_plan(HERE / "plan.json")
IDENTITY = {"project": "synthetic", "tool": "tool-a", "bundle": "bundle-a", "plan": "plan-a",
            "manifest": "manifest-a", "ports": [31443, 31444]}


def setUpModule():
    for name in ("subprocess.Popen", "socket.socket", "time.sleep"):
        guard = patch(name, side_effect=AssertionError(f"real operation in simulation: {name}"))
        guard.start()
        unittest.addModuleCleanup(guard.stop)


class Clock:
    def __init__(self):
        self.now = 0

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds

    def utc(self):
        return (datetime(2026, 12, 23, tzinfo=timezone.utc) + timedelta(seconds=self.now)).isoformat()


class Future:
    def __init__(self, value, pending, on_wait):
        self.value, self.pending, self.on_wait = value, pending, on_wait

    def done(self):
        return not self.pending

    def result(self):
        if self.pending:
            self.on_wait()
            self.pending = False
        return self.value


class Executor:
    def __init__(self, delay=lambda *_: False):
        self.delay = delay
        self.futures = []
        self.waited = 0
        self.maximum = 0
        self.pending = 0

    def submit(self, job, *args):
        pending = self.delay(*args)
        # The fake records the submitted request now and withholds the
        # result until the scheduler drains an outstanding future.
        future = Future(job(*args), pending, self.wait)
        self.futures.append(future)
        if pending:
            self.pending += 1
            self.maximum = max(self.maximum, self.pending)
        return future

    def wait(self):
        self.waited += 1
        self.pending -= 1


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name).resolve()
        self.clock = Clock()

    def journal(self, *, create=True, plan=None, identity=None):
        return Journal(self.work, plan or PLAN, ORDINARY, identity or IDENTITY,
                       create=create, clock=self.clock.utc)

    def fixture_files(self):
        for folder, files in {
            "edge": ("edge.ndjson", "twins-operations.ndjson"), "private": ("observation.db",),
        }.items():
            directory = self.work / "stack" / folder
            directory.mkdir(parents=True)
            for name in files:
                (directory / name).touch()

    def sealed(self, seconds=2):
        plan = dict(PLAN, durationSeconds=seconds)
        journal = self.journal(plan=plan)
        run(journal, Executor(), Executor(), lambda *_: (200, 10), lambda: None,
            lambda **_: None, lambda: {"databaseBytes": 0}, lambda: False, self.clock)
        journal.append("closed", {"anchor": {"closed": True}})
        return journal


class ProfileTests(Base):
    def test_default_is_calculation_and_exact_schedule(self):
        with patch("soak.execute", side_effect=AssertionError("attempted execution")), redirect_stdout(StringIO()) as out:
            self.assertEqual(main([]), 0)
        report = json.loads(out.getvalue())
        self.assertEqual((report["seconds"], report["plannedRequests"], report["plannedMeanRps"]), (43200, 216000, 5))
        self.assertEqual(report["requestsByRole"]["climate-a"], 43200)
        self.assertEqual(report["requestsByRole"]["climate-b"], 43200)
        peaks = [index for index in range(43200) if schedule(PLAN, ORDINARY, index) == 12]
        self.assertEqual(peaks, [hour * 3600 + second for hour in range(12) for second in range(120)])

    def test_manual_approval_and_hashes(self):
        planfile, kit = self.work / "plan.json", self.work / "kit"
        kit.mkdir()
        (kit / "deployment.json").write_text("{}")
        atomic_json(planfile, PLAN)
        args = SimpleNamespace(plan=planfile, kit=kit, work=self.work / "fixture",
                               manifest_sha256=digest(kit / "deployment.json"), plan_sha256=digest(planfile),
                               tls_port=31443, control_port=31444)
        with self.assertRaisesRegex(ValueError, "approved plan"):
            approved(args, PLAN)
        data = dict(PLAN, approved=True)
        atomic_json(planfile, data)
        with self.assertRaisesRegex(ValueError, "plan checksum"):
            approved(args, data)
        args.plan_sha256 = digest(planfile)
        args.manifest_sha256 = "wrong"
        with self.assertRaisesRegex(ValueError, "manifest checksum"):
            approved(args, data)
        args.manifest_sha256 = digest(kit / "deployment.json")
        approved(args, data)
        args.control_port = args.tls_port
        with self.assertRaisesRegex(ValueError, "ports"):
            approved(args, data)

    def test_space_memory_and_queue_limit(self):
        with patch("soak.gate_guard"), patch("soak.shutil.disk_usage", return_value=SimpleNamespace(
                total=20 * 1024**3, free=3 * 1024**3)):
            self.assertEqual(resource_guard(self.work, PLAN, check_memory=True), "disk_below_reserve")
        with patch("soak.gate_guard"), patch("soak.shutil.disk_usage", return_value=SimpleNamespace(
                total=20 * 1024**3, free=10 * 1024**3)), patch("soak.Path.read_text", return_value="MemAvailable: 200 kB"):
            self.assertEqual(resource_guard(self.work, PLAN, check_memory=True), "memory_below_reserve")
        small = dict(PLAN, durationSeconds=20)
        journal = self.journal(plan=small)
        pool = Executor(lambda *_: True)
        run(journal, pool, Executor(), lambda *_: (200, 1), lambda: None,
            lambda **_: None, lambda: {}, lambda: False, self.clock)
        self.assertLessEqual(pool.maximum, MAX_PENDING)
        self.assertEqual(journal.state.completed, 240)
        self.assertEqual(pool.pending, 0)

    def test_offline_container_contract_and_mount_rejection(self):
        allowed = self.work / "isolated"
        allowed.mkdir()
        fake = SimpleNamespace(private=allowed, docker_paths=lambda *args: ["-v", f"{allowed}:/private"])
        backend = Backend(fake, self.work, allowed, allowed, "image@sha256:fixture", "fixture-project", PLAN,
                          lambda _: None, lambda: None)
        for operation in ("ingest", "classify", "backup", "restore"):
            argv = backend.argv(operation, scratch=allowed if operation == "backup" else None)
            self.assertEqual(argv[argv.index("--network") + 1], "none")
            self.assertIn("--read-only", argv)
            self.assertIn("hashcrab.soak.project=fixture-project", argv)
            self.assertIn("never", argv)
        self.assertIn(f"{allowed}:/tmp:rw", backend.argv("backup", scratch=allowed))
        self.assertNotIn("--tmpfs", backend.argv("backup", scratch=allowed))
        fake.docker_paths = lambda *args: ["-v", f"{self.work.parent}:/private"]
        with self.assertRaisesRegex(ValueError, "outside"):
            backend.argv("restore")

    def test_nginx_fragment_requires_seven_loopback_listeners(self):
        dest = self.work / "release"
        dest.mkdir()
        source = dest / "nginx.conf"
        lines = "".join(f"server {{\n    listen 31443 ssl;\n    server_name {role}.fixture.test;\n}}\n"
                        for role in ROLES)
        source.write_text(lines)
        effective = nginx_configuration(self.work, dest, 31443).read_text()
        self.assertEqual(effective.count("listen 127.0.0.1:31443 ssl;"), 7)
        self.assertEqual(source.read_text(), lines)
        for invalid in (lines.replace("31443", "0.0.0.0:31443", 1),
                        lines + "server { listen 31443 ssl; }\n", lines + "include extra.conf;\n"):
            with self.subTest(tail=invalid[-35:]), self.assertRaises(ValueError):
                source.write_text(invalid)
                nginx_configuration(self.work, dest, 31443)

    def test_compose_rejects_external_binding_or_reader_network(self):
        images = {"app": "app-fixture", "reader": "reader-fixture"}
        config = {"services": {name: {"image": image, "read_only": True, "restart": "no"}
                              for name, image in images.items()}}
        config["services"]["app"]["ports"] = [{"host_ip": "127.0.0.1", "published": 31444}]
        config["services"]["reader"]["network_mode"] = "none"
        args = (self.work, self.work / "release", "fixture", {"images": images}, 31444)
        with patch("fixture.command", return_value=json.dumps(config)) as resolved:
            self.assertEqual(compose_config(*args)[:4], ("docker", "compose", "-p", "fixture"))
            resolved.assert_called_once()
        for service, key, value in (
            ("app", "ports", [{"host_ip": "0.0.0.0", "published": 31444}]),
            ("app", "volumes", [{"type": "bind", "source": str(self.work.parent)}]),
            ("reader", "network_mode", "bridge"),
        ):
            invalid = copy.deepcopy(config)
            invalid["services"][service][key] = value
            with self.subTest(service=service, setting=key), patch("fixture.command", return_value=json.dumps(invalid)):
                with self.assertRaises(ValueError):
                    compose_config(*args)


class CheckpointTests(Base):
    def test_boundary_1801_drains_five_and_restores_exactly(self):
        self.fixture_files()
        journal = self.journal()
        actual_requests, actual_probes = [], []

        def request(role, ordinal, probe):
            outcome = (503 if not probe and ordinal % 47 == 0 else 200, 10 + ordinal % 17)
            (actual_probes if probe else actual_requests).append((role, ordinal, outcome))
            return outcome

        before_drain = []

        def stop():
            if journal.state.next_second == 1801:
                before_drain.append(journal.state.completed)
                return True
            return False

        pool = Executor(lambda role, ordinal, probe: not probe and ordinal >= 9434)
        reason = run(journal, pool, Executor(), request, lambda: None, lambda **_: None,
                     lambda: {"diskFree": 123}, stop, self.clock)
        self.assertEqual(reason, "operator_stop")
        self.assertEqual((before_drain, pool.waited), ([9434], 5))
        self.assertEqual((journal.state.completed_seconds, journal.state.submitted, journal.state.completed),
                         (1801, 9439, 9439))
        anchor = storage_anchor(self.work)
        journal.pause(reason, anchor)
        self.clock.sleep(2141)
        resumed = self.journal(create=False)
        resumed.validate_resume(anchor)
        for key in ("codes", "latencies", "probes", "probe_latencies", "minute_probes", "samples", "segments", "pauses"):
            self.assertEqual(getattr(resumed.state, key), getattr(journal.state, key), key)
        first_pause = resumed.state.pauses[0]
        self.assertEqual(first_pause["activeSecond"], 1801)
        self.assertEqual(len(resumed.state.minute_probes), 31)
        for role in dict.fromkeys(MIX):
            self.assertEqual(resumed.state.codes[role], Counter(code for name, _, (code, _) in actual_requests if name == role))
            self.assertEqual(resumed.state.latencies[role], Counter(ms for name, _, (_, ms) in actual_requests if name == role))
        self.assertEqual([ordinal for _, ordinal, _ in actual_requests], list(range(9439)))
        run(resumed, Executor(), Executor(), request, lambda: None, lambda **_: None,
            lambda: {"diskFree": 122}, lambda: resumed.state.next_second == 1861, self.clock)
        resumed.pause("operator_stop", anchor)
        replay = self.journal(create=False)
        replay.validate_resume(anchor)
        self.assertEqual(replay.state.minute_probes[-1]["second"], 1860)
        self.assertEqual(len(replay.state.segments), 2)
        self.assertEqual(replay.state.segments[1]["activeSecond"], 1801)
        self.assertGreater(replay.state.segments[1]["startedAt"], first_pause["at"])
        self.assertEqual([ordinal for _, ordinal, _ in actual_requests], list(range(replay.state.completed)))
        self.assertEqual(len(actual_probes), 64)
        self.assertEqual(sum(sum(v.values()) for v in replay.state.latencies.values()), replay.state.completed)

    def test_reservation_survives_failure_before_first_submission(self):
        journal = self.journal()
        journal.append("segment")

        class BrokenExecutor:
            def submit(self, *_):
                with self_outer.assertRaisesRegex(ValueError, "no clean"):
                    self_outer.journal(create=False).validate_resume({})
                raise RuntimeError("executor stopped")

        self_outer = self
        with self.assertRaisesRegex(RuntimeError, "executor stopped"):
            Batches(journal, BrokenExecutor(), lambda *_: self.fail("real send")).submit(0)
        recovered = self.journal(create=False)
        self.assertEqual((recovered.state.submitted, recovered.state.completed), (12, 0))
        with self.assertRaisesRegex(ValueError, "uncertain"):
            recovered.pause("operator_stop", {})
        with self.assertRaisesRegex(ValueError, "has not finished"):
            recovered.load_result()

    def test_second_partial_failure_cannot_reuse_old_checkpoint(self):
        journal = self.journal()
        journal.append("segment")
        batches = Batches(journal, Executor(), lambda *_: (200, 1))
        batches.submit(0)
        batches.collect(wait=True)
        journal.pause("operator_stop", {})
        resumed = self.journal(create=False)
        resumed.validate_resume({})
        resumed.append("segment")
        sent = []

        def uncertain(role, ordinal, probe):
            sent.append(ordinal)
            if len(sent) == 2:
                raise RuntimeError("after partial dispatch")
            return (200, 1)

        with self.assertRaisesRegex(RuntimeError, "partial dispatch"):
            Batches(resumed, Executor(), uncertain).submit(1)
        self.assertEqual(sent, [12, 13])
        with self.assertRaisesRegex(ValueError, "no clean"):
            self.journal(create=False).validate_resume({})
        with self.assertRaisesRegex(ValueError, "traffic is incomplete"):
            resumed.complete_traffic()

    def test_stale_checkpoint_and_unregistered_edge_tail(self):
        self.fixture_files()
        journal = self.journal()
        journal.append("segment")
        initial = storage_anchor(self.work)
        journal.pause("operator_stop", initial)
        saved = (self.work / "checkpoint.json").read_bytes()
        journal.append("segment")
        journal.pause("operator_stop", initial)
        fresh = (self.work / "checkpoint.json").read_bytes()
        (self.work / "checkpoint.json").write_bytes(saved)
        with self.assertRaisesRegex(ValueError, "stale"):
            self.journal(create=False).validate_resume(initial)
        (self.work / "checkpoint.json").write_bytes(fresh)
        (self.work / "stack/edge/edge.ndjson").write_bytes(b"unregistered synthetic tail\n")
        with self.assertRaisesRegex(ValueError, "unregistered"):
            self.journal(create=False).validate_resume(storage_anchor(self.work))

    def test_corruption_torn_record_and_changed_identity(self):
        journal = self.journal()
        journal.append("segment")
        journal.pause("operator_stop", {})
        for key in ("plan", "tool", "bundle", "manifest"):
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, "different"):
                self.journal(create=False, identity=dict(IDENTITY, **{key: "changed"}))
        original = journal.path.read_bytes()
        journal.path.write_bytes(original + b'{"seq":')
        with self.assertRaisesRegex(ValueError, "torn"):
            self.journal(create=False)
        journal.path.write_bytes(original.replace(b"operator_stop", b"operator_skip"))
        with self.assertRaisesRegex(ValueError, "hash"):
            self.journal(create=False)


class OperationTests(unittest.TestCase):
    def test_transient_then_success_without_duplicate_rows(self):
        attempts, waited = [], []
        seen = Counter()
        with sqlite3.connect(":memory:") as db:
            db.execute("create table facts (id integer primary key)")
            db.execute("create table classified (id integer primary key)")

            def execute(operation):
                seen[operation] += 1
                table = "facts" if operation == "ingest" else "classified"
                db.execute(f"insert or ignore into {table} values (1)")
                if seen[operation] == 1:
                    return CompletedProcess([], 1, b"", b"SQLITE_BUSY database is locked; secret-token=never-log")
                db.execute(f"insert or ignore into {table} values (2)")
                return CompletedProcess([], 0, b"{}", b"")

            ingest_and_classify(execute, attempts.append, clock=lambda: "2026-12-23T00:00:00Z", wait=waited.append)
            self.assertEqual(db.execute("select count(*) from facts").fetchone(), (2,))
            self.assertEqual(db.execute("select count(*) from classified").fetchone(), (2,))
        self.assertEqual([info["operation"] for info in attempts], ["ingest", "classify"])
        self.assertEqual([info["attempt"] for info in attempts], [1, 1])
        self.assertTrue(all(info["exitCode"] == 1 and info["diagnosis"] == "sqlite_busy"
                            and info["at"] == "2026-12-23T00:00:00Z" for info in attempts))
        self.assertNotIn("secret-token", str(attempts))
        self.assertEqual(waited, [1, 1])

    def test_permanent_unknown_timeout_and_bounded_transient(self):
        for result, label, size in (
            (CompletedProcess([], 1, b"", b"no space left on device"), "storage_full", 1),
            (CompletedProcess([], 1, b"", b"private path and credentials"), "unclassified_stderr", 1),
            (CompletedProcess([], 1, b"", b"database is locked"), "sqlite_busy", 3),
            (CompletedProcess([], 0, b"", b""), "invalid_json_response", 1),
        ):
            with self.subTest(label=label):
                entries, waited = [], []
                with self.assertRaises(OperationError):
                    run_operation("classify", lambda _: result, entries.append, wait=waited.append)
                self.assertEqual([x["attempt"] for x in entries], list(range(1, size + 1)))
                self.assertTrue(all(x["diagnosis"] == label for x in entries))
                self.assertEqual(waited, [1, 2] if size == 3 else [])
                self.assertNotIn("credentials", str(entries))
        entries = []

        def timeout(_):
            raise TimeoutExpired(["private", "command"], 1)

        with self.assertRaises(OperationError):
            run_operation("ingest", timeout, entries.append, wait=lambda _: self.fail("unsafe retry"))
        self.assertEqual(entries[0]["diagnosis"], "timeout_worker_unconfirmed")
        self.assertFalse(entries[0]["retryable"])


class MockBackend:
    def __init__(self, case, journal):
        self.case, self.journal = case, journal
        self.calls = []
        self.fail = None
        self.anchor_data = {"closed": True}
        amount = sum(journal.state.result()["requestsByRole"][role] for role in LOGGED)
        self.data = {"facts": amount, "internal": amount, "classified": amount, "queue": 0, "duplicates": 0,
                     "rejected": 0, "collisions": 0, "backlogBytes": 0, "ingestionP95Seconds": 12,
                     "catchupSeconds": 2, "databaseGrowthBytes": 4, "journalGrowthBytes": 5}
        self.restored = {"integrity": True, "identicalRecords": True, "facts": amount,
                         "classified": amount, "queue": 0}

    def anchor(self):
        return self.anchor_data

    def enter(self, operation):
        self.case.assertTrue((self.journal.work / "load-result.json").is_file())
        self.calls.append(operation)
        if self.fail == operation:
            raise OSError("private path")

    def drain(self):
        self.enter("drain")

    def observation(self, _):
        self.enter("observation")
        return self.data

    def backup(self, key):
        self.enter("backup")
        return {"key": key}

    def restore(self, archive, key):
        self.enter("restore")
        self.case.assertEqual(archive, {"key": key})
        return self.restored


class FinalizationTests(Base):
    def test_finalization_retries_same_load_without_network(self):
        journal = self.sealed()
        baseline = (self.work / "load-result.json").read_bytes()
        remote = MockBackend(self, journal)
        with patch("socket.create_connection", side_effect=AssertionError("network during finalization")):
            for stage in ("drain", "backup", "restore"):
                remote.fail = stage
                with self.assertRaises(OSError):
                    finalize(journal, remote)
                state = json.loads((self.work / "finalization.json").read_text())
                self.assertEqual((state["state"], state["stage"]), ("INCOMPLETE", stage))
                self.assertNotIn("private path", str(state))
                self.assertEqual((self.work / "load-result.json").read_bytes(), baseline)
            remote.fail = None

            def failing_write(path, value):
                if path.name == "report.json":
                    raise OSError("write interrupted")
                atomic_json(path, value)

            with self.assertRaises(OSError):
                finalize(journal, remote, write=failing_write)
            state = json.loads((self.work / "finalization.json").read_text())
            self.assertEqual((state["state"], state["stage"]), ("INCOMPLETE", "report"))
            self.assertEqual((self.work / "load-result.json").read_bytes(), baseline)
            report = finalize(journal, remote)
            self.assertTrue(report["testPassed"])
            saved_calls = remote.calls.copy()
            self.assertEqual(finalize(journal, remote), report)
            self.assertEqual(remote.calls, saved_calls)
        remote.anchor_data = {"closed": False}
        with self.assertRaisesRegex(ValueError, "same closed"):
            finalize(journal, remote)
        remote.anchor_data = {"closed": True}
        (self.work / "load-result.json").write_bytes(b"{}\n")
        with self.assertRaisesRegex(ValueError, "differs from journal"):
            finalize(journal, remote)

    def test_completed_traffic_result_survives_missing_result_file(self):
        journal = self.sealed()
        before = (self.work / "load-result.json").read_bytes()
        (self.work / "load-result.json").unlink()
        restored = self.journal(create=False, plan=journal.state.plan)
        restored.load_result()
        self.assertEqual((self.work / "load-result.json").read_bytes(), before)

    def test_bad_measurements_cannot_pass_and_scaling_uses_exposure(self):
        journal = self.sealed()
        plan, baseline = journal.state.plan, journal.state.result()
        remote = MockBackend(self, journal)
        self.assertTrue(assess(baseline, plan, remote.data, remote.restored)["testPassed"])
        for key, role, value in (
            ("http", "web", {}), ("http", "api", {"200": 1}), ("http", "api", {"200": 3, "500": 1}),
            ("latencyMs", "web", {}), ("latencyMs", "web", {"0": 2}), ("latencyMs", "web", {"1001": 2}),
            ("latencyMs", "api", {"1501": 4}), ("probes", "climate-a", {}), ("probeLatencyMs", "climate-b", {"1001": 1}),
        ):
            with self.subTest(key=key, role=role, value=value):
                load = copy.deepcopy(baseline)
                load[key][role] = value
                self.assertFalse(assess(load, plan, remote.data, remote.restored)["testPassed"])
        for bucket, key, value in (
            ("data", "facts", 0), ("data", "classified", 1), ("data", "backlogBytes", 1),
            ("data", "catchupSeconds", 121), ("data", "ingestionP95Seconds", None), ("data", "duplicates", 1),
            ("restored", "integrity", False), ("restored", "identicalRecords", False), ("restored", "facts", 1),
        ):
            with self.subTest(bucket=bucket, key=key):
                status = remote.data | ({key: value} if bucket == "data" else {})
                restore = remote.restored | ({key: value} if bucket == "restored" else {})
                self.assertFalse(assess(baseline, plan, status, restore)["testPassed"])
        self.assertFalse(assess(dict(baseline, activeSeconds=0, completed=0), plan,
                                remote.data, remote.restored)["testPassed"])
        self.assertEqual(daily_growth(123, 43200), 246)
        self.assertEqual(daily_growth(123, 3600), 2952)
        with self.assertRaises(ValueError):
            daily_growth(123, 0)
