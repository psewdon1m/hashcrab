"""Bounded observer operations with redacted diagnostics."""

import json
import os
import subprocess
import time

from checkpoint import canonical, utc


def diagnostic(stderr):
    if isinstance(stderr, bytes):
        stderr = stderr.decode("utf-8", errors="replace")
    value = (stderr or "").lower()
    for markers, name, retry in (
        (("database is locked", "database table is locked", "sqlite_busy", "sqlite_locked"), "sqlite_busy", True),
        (("temporarily unavailable", "resource temporarily unavailable"), "temporary_unavailable", True),
        (("no space left on device", "database or disk is full", "sqlite_full"), "storage_full", False),
        (("permission denied", "read-only file system"), "permission_or_readonly", False),
        (("database disk image is malformed", "sqlite_corrupt"), "sqlite_corrupt", False),
        (("no such file", "not found"), "missing_input", False),
        (("invalid configuration", "unknown flag", "usage:"), "invalid_configuration", False),
    ):
        if any(marker in value for marker in markers):
            return name, retry
    return ("unclassified_stderr" if value else "empty_stderr"), False


class OperationError(RuntimeError):
    def __init__(self, entry):
        super().__init__(f"{entry['operation']} failed: {entry['diagnosis']}")
        self.entry = entry


def diagnostics_sink(path):
    def write(entry):
        with path.open("ab") as stream:
            stream.write(canonical(entry) + b"\n")
            stream.flush()
            os.fsync(stream.fileno())
    return write


def run_operation(operation, execute, save, *, clock=utc, wait=time.sleep):
    for attempt in range(1, 4):
        start = clock()
        try:
            result = execute(operation)
        except subprocess.TimeoutExpired:
            # A timed-out CLI may have left its worker running.
            entry = {"operation": operation, "at": start, "attempt": attempt, "exitCode": None,
                     "diagnosis": "timeout_worker_unconfirmed", "retryable": False}
        except OSError:
            entry = {"operation": operation, "at": start, "attempt": attempt, "exitCode": None,
                     "diagnosis": "could_not_start", "retryable": False}
        else:
            if result.returncode == 0:
                try:
                    return json.loads(result.stdout)
                except (ValueError, TypeError):
                    diagnosis, retry = "invalid_json_response", False
            else:
                diagnosis, retry = diagnostic(result.stderr)
            entry = {"operation": operation, "at": start, "attempt": attempt, "exitCode": result.returncode,
                     "diagnosis": diagnosis, "retryable": retry}
        save(entry)
        if not entry["retryable"] or attempt == 3:
            raise OperationError(entry)
        wait(2 ** (attempt - 1))


def ingest_and_classify(execute, save, *, clock=utc, wait=time.sleep):
    # Retry the failed operation in place. SQLite ingestion checkpoints and
    # classification keys are the idempotency boundary of the fixture.
    for operation in ("ingest", "classify"):
        run_operation(operation, execute, save, clock=clock, wait=wait)
