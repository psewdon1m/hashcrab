"""Durable dispatch journal, resume boundary and standalone load result."""

from collections import Counter, deque
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import tempfile

from plan import MIX, plan_summary, require, schedule

PROBE_ROLES = ("climate-a", "climate-b")
LOAD_ROLES = tuple(dict.fromkeys(MIX))


def utc():
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False).encode("utf-8")


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def sync_directory(path):
    if os.name == "posix":
        fd = os.open(path, os.O_DIRECTORY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)


def atomic_json(path, value):
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
            temporary = Path(stream.name)
            stream.write(canonical(value) + b"\n")
            stream.flush()
            os.fsync(stream.fileno())
        temporary.replace(path)
        sync_directory(path.parent)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def storage_anchor(work):
    """Anchor closed edge streams and the original synthetic database inode."""
    root = work / "stack"
    paths = [root / "edge" / name for name in ("edge.ndjson", "twins-operations.ndjson")]
    database = root / "private/observation.db"
    for path in (*paths, database):
        require(path.is_file() and path.resolve() == path, "unsafe or missing synthetic storage")
    info = database.stat()
    return {
        "database": [info.st_dev, info.st_ino],
        "journals": {path.name: [path.stat().st_size, digest(path)] for path in paths},
    }


def validate_outcome(answer):
    require(isinstance(answer, list) and len(answer) == 2, "missing client outcome")
    code, latency = answer
    require(type(code) is int and (code == 0 or 100 <= code <= 599), "invalid or missing HTTP status")
    require(type(latency) is int and latency > 0, "invalid or missing latency")


def counts(value):
    return {str(key): number for key, number in sorted(value.items())}


class State:
    def __init__(self, plan, ordinary):
        self.plan = plan
        self.ordinary = ordinary
        self.phase = "NEW"
        self.next_second = self.completed_seconds = self.submitted = self.completed = 0
        self.pending = deque()
        self.codes = {name: Counter() for name in LOAD_ROLES}
        self.latencies = {name: Counter() for name in LOAD_ROLES}
        self.probes = {name: Counter() for name in PROBE_ROLES}
        self.probe_latencies = {name: Counter() for name in PROBE_ROLES}
        self.segments = []
        self.pauses = []
        self.samples = []
        self.hours = []
        self.minute_probes = []
        self.ended_at = None
        self.anchor = None
        self.fixture = None

    def allocation(self, second):
        amount = schedule(self.plan, self.ordinary, second)
        return [MIX[index % len(MIX)] for index in range(self.submitted, self.submitted + amount)]

    def apply(self, event):
        kind, stamp, data = event["kind"], event["at"], event["data"]
        if kind == "identity":
            require(self.phase == "NEW" and isinstance(data, dict), "duplicate run identity")
            self.phase = "PREPARING"
        elif kind == "fixture":
            require(self.phase == "PREPARING" and self.fixture is None, "fixture is already fixed")
            self.fixture = data
        elif kind == "segment":
            require(self.phase in ("PREPARING", "PAUSED") and not self.pending, "segment is not restartable")
            self.segments.append({"startedAt": stamp, "activeSecond": self.next_second})
            self.phase = "RUNNING"
        elif kind == "dispatch":
            second = data["second"]
            require(self.phase == "RUNNING" and type(second) is int and
                    second == self.next_second < self.plan["durationSeconds"], "dispatch is out of order")
            roles = self.allocation(second)
            probes = list(PROBE_ROLES) if second % 60 == 0 else []
            require(data["roles"] == roles and data["probes"] == probes, "dispatch differs from the plan")
            self.pending.append((second, roles, probes))
            self.next_second += 1
            self.submitted += len(roles)
        elif kind == "complete":
            require(self.phase == "RUNNING" and self.pending, "completion has no reservation")
            second, roles, probes = self.pending[0]
            require(data["second"] == second and len(data["requests"]) == len(roles)
                    and len(data["probes"]) == len(probes), "interval has missing or unexpected results")
            for result in (*data["requests"], *data["probes"]):
                validate_outcome(result)
            for role, (code, latency) in zip(roles, data["requests"]):
                self.codes[role][code] += 1
                self.latencies[role][latency] += 1
            for role, (code, latency) in zip(probes, data["probes"]):
                self.probes[role][code] += 1
                self.probe_latencies[role][latency] += 1
            if probes:
                self.minute_probes.append({"second": second, "at": stamp,
                                           "outcomes": dict(zip(probes, data["probes"]))})
            self.pending.popleft()
            self.completed_seconds += 1
            self.completed += len(roles)
            if self.completed_seconds % 3600 == 0:
                self.hours.append({"at": stamp, "activeSeconds": self.completed_seconds,
                                   "completed": self.completed})
        elif kind == "sample":
            require(self.phase == "RUNNING", "sample outside a segment")
            self.samples.append(dict(data, at=stamp))
        elif kind == "delay":
            require(self.phase == "RUNNING", "delay outside a segment")
            self.pauses.append(dict(data, at=stamp))
        elif kind == "checkpoint":
            require(self.phase == "RUNNING" and not self.pending, "checkpoint has an uncertain interval")
            self.pauses.append({"reason": data["reason"], "at": stamp,
                                "activeSecond": self.completed_seconds})
            self.anchor = data["anchor"]
            self.phase = "PAUSED"
        elif kind == "load_complete":
            require(self.phase == "RUNNING" and not self.pending and
                    self.completed_seconds == self.plan["durationSeconds"], "traffic is incomplete")
            self.ended_at = stamp
            self.phase = "LOAD_COMPLETE"
        elif kind == "closed":
            require(self.phase == "LOAD_COMPLETE", "traffic must be complete before finalization")
            self.anchor = data["anchor"]
            self.phase = "CLOSED"
        else:
            raise ValueError("unknown journal record")

    def result(self):
        require(self.phase in ("LOAD_COMPLETE", "CLOSED"), "traffic has not finished")
        return {
            **plan_summary(self.plan, self.ordinary),
            "activeSeconds": self.completed_seconds, "submitted": self.submitted, "completed": self.completed,
            "startedAt": self.segments[0]["startedAt"], "endedAt": self.ended_at,
            "segments": self.segments, "pauses": self.pauses, "hourly": self.hours, "samples": self.samples,
            "minuteProbes": self.minute_probes,
            "http": {role: counts(hist) for role, hist in self.codes.items()},
            "latencyMs": {role: counts(hist) for role, hist in self.latencies.items()},
            "probes": {role: counts(hist) for role, hist in self.probes.items()},
            "probeLatencyMs": {role: counts(hist) for role, hist in self.probe_latencies.items()},
        }


class Journal:
    def __init__(self, work, plan, ordinary, identity, *, create=False, clock=utc):
        self.work = work
        self.path = work / "dispatch.jsonl"
        self.state = State(plan, ordinary)
        self.identity = identity
        self.clock = clock
        self.sequence = 0
        self.head = "0" * 64
        self.last_at = None
        if create:
            with self.path.open("xb") as stream:
                os.fsync(stream.fileno())
            sync_directory(self.work)
            self.append("identity", identity)
        else:
            require(self.path.resolve() == self.path, "journal is a symbolic link")
            try:
                with self.path.open("rb") as stream:
                    for line in stream:
                        require(line.endswith(b"\n"), "torn journal record")
                        self._accept(json.loads(line))
                require(self.sequence > 0, "empty journal")
            except (KeyError, TypeError, UnicodeError) as error:
                raise ValueError("malformed journal record") from error

    def _accept(self, row):
        checksum = row.pop("sha256")
        require(set(row) == {"seq", "prev", "kind", "at", "data"} and
                row["seq"] == self.sequence and row["prev"] == self.head and
                hashlib.sha256(canonical(row)).hexdigest() == checksum, "journal hash or sequence mismatch")
        moment = datetime.fromisoformat(row["at"])
        require(moment.utcoffset() is not None and (self.last_at is None or moment >= self.last_at),
                "journal time moved backwards")
        if self.sequence == 0:
            require(row["kind"] == "identity" and row["data"] == self.identity,
                    "different plan, tool build, release or fixture")
        self.state.apply(row)
        self.sequence += 1
        self.head = checksum
        self.last_at = moment

    def append(self, kind, data=None):
        row = {"seq": self.sequence, "prev": self.head, "kind": kind,
               "at": self.clock(), "data": {} if data is None else data}
        row["sha256"] = hashlib.sha256(canonical(row)).hexdigest()
        line = canonical(row) + b"\n"
        self._accept(row)
        with self.path.open("ab") as stream:
            stream.write(line)
            stream.flush()
            os.fsync(stream.fileno())

    def _boundary(self):
        return {"journalRecords": self.sequence, "journalHead": self.head,
                "activeSecond": self.state.completed_seconds, "completed": self.state.completed}

    def pause(self, reason, anchor):
        self.append("checkpoint", {"reason": reason, "anchor": anchor})
        atomic_json(self.work / "checkpoint.json", self._boundary())
        self.publish_status()

    def validate_resume(self, anchor):
        require(self.state.phase == "PAUSED" and not self.state.pending, "no clean paused interval; replay forbidden")
        checkpoint = json.loads((self.work / "checkpoint.json").read_text(encoding="utf-8"))
        require(checkpoint == self._boundary() and anchor == self.state.anchor,
                "stale checkpoint or unregistered journal tail; replay forbidden")

    def complete_traffic(self):
        self.append("load_complete")
        return self.load_result()

    def load_result(self):
        output = self.work / "load-result.json"
        result = self.state.result()
        if output.exists():
            require(json.loads(output.read_text(encoding="utf-8")) == result, "load result differs from journal")
        else:
            atomic_json(output, result)
        return result

    def publish_status(self):
        atomic_json(self.work / "status.json", {
            **self._boundary(), "phase": self.state.phase, "submitted": self.state.submitted,
            "pendingIntervals": len(self.state.pending), "at": self.clock(), "hours": self.state.hours,
        })
