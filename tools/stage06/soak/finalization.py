"""Offline, repeatable finalization and acceptance of a sealed traffic result."""

import hashlib
import json
import math

from checkpoint import LOAD_ROLES, PROBE_ROLES, atomic_json, canonical, digest, utc
from operations import OperationError
from plan import DAY, LOGGED, require


def percentile(values, q):
    total = sum(values.values())
    if total:
        target = math.ceil(total * q)
        for bound, count in sorted((int(key), count) for key, count in values.items()):
            target -= count
            if target <= 0:
                return bound
    return None


def daily_growth(size, active_seconds):
    require(type(active_seconds) is int and active_seconds > 0, "no active exposure for disk projection")
    require(type(size) is int and size >= 0, "invalid measured disk growth")
    return (size * DAY + active_seconds - 1) // active_seconds


def assess(load, plan, observation, restored):
    failures = []
    if (load["activeSeconds"] != plan["durationSeconds"] or
            load["submitted"] != load["completed"] or load["completed"] != load["plannedRequests"] or
            load["completed"] <= 0 or sum(load["requestsByRole"].values()) != load["plannedRequests"]):
        failures.append("incomplete_load")
    latency = {}
    streams = (
        ("", LOAD_ROLES, load["requestsByRole"], load["http"], load["latencyMs"]),
        ("probe:", PROBE_ROLES, dict.fromkeys(PROBE_ROLES, math.ceil(load["activeSeconds"] / 60)),
         load["probes"], load["probeLatencyMs"]),
    )
    for prefix, roles, counts, statuses, timings in streams:
        if set(roles) != set(statuses) or set(roles) != set(timings) or set(roles) != set(counts):
            failures.append(prefix + "unexpected_roles")
        for role in roles:
            label = prefix + role
            expected = counts.get(role, 0)
            hist = timings.get(role, {})
            if expected <= 0 or statuses.get(role) != {"200": expected}:
                failures.append(label + ":http_incomplete_or_failed")
            valid = all(isinstance(key, str) and key.isdecimal() and int(key) > 0 and type(count) is int and count > 0
                        for key, count in hist.items())
            if not valid or expected <= 0 or sum(hist.values()) != expected:
                failures.append(label + ":latency_incomplete_or_invalid")
            p99 = percentile(hist, .99) if valid else None
            limit = plan["maximumApiP99Ms"] if role == "api" else plan["maximumEdgeP99Ms"]
            if p99 is None or p99 > limit:
                failures.append(label + ":latency_limit")
            latency[label] = {"p50": percentile(hist, .5) if valid else None,
                              "p95": percentile(hist, .95) if valid else None, "p99": p99}
    expected_facts = sum(load["requestsByRole"].get(role, 0) for role in LOGGED)
    if (expected_facts <= 0 or
            any(observation.get(key) != expected_facts for key in ("facts", "internal", "classified")) or
            any(observation.get(key) != 0 for key in ("backlogBytes", "duplicates", "rejected", "collisions", "queue"))):
        failures.append("unprocessed_or_inconsistent_observation")
    for name, limit in (("ingestionP95Seconds", "maximumIngestionLagP95Seconds"),
                        ("catchupSeconds", "maximumCatchupSeconds")):
        measurement = observation.get(name)
        if type(measurement) not in (int, float) or not 0 <= measurement <= plan[limit]:
            failures.append(name)
    if (restored.get("integrity") is not True or restored.get("identicalRecords") is not True or
            restored.get("facts") != expected_facts or restored.get("classified") != expected_facts or
            restored.get("queue") != 0):
        failures.append("restore_not_verified")
    return {"testPassed": not failures, "failures": failures, "p50P95P99ms": latency}


def finalize(journal, backend, *, clock=utc, write=atomic_json):
    """Backend exposes offline operations only. No client or stack startup here."""
    work = journal.work
    require(journal.state.phase == "CLOSED" and backend.anchor() == journal.state.anchor,
            "finalization requires the same closed fixture and unchanged edge logs")
    load = journal.load_result()
    load_hash = hashlib.sha256(canonical(load)).hexdigest()
    progress_path = work / "finalization.json"
    report_path = work / "report.json"
    if progress_path.exists():
        old = json.loads(progress_path.read_text(encoding="utf-8"))
        require(old["loadSha256"] == load_hash, "finalization belongs to a different load result")
        if old["state"] == "COMPLETE":
            require(digest(report_path) == old["reportSha256"], "final report has changed")
            return json.loads(report_path.read_text(encoding="utf-8"))
    stage = "drain"
    try:
        write(progress_path, {"state": "PENDING", "stage": stage, "loadSha256": load_hash, "at": clock()})
        backend.drain()
        stage = "observation"
        observation = backend.observation(load)
        stage = "backup"
        archive = backend.backup(load_hash)
        stage = "restore"
        restored = backend.restore(archive, load_hash)
        stage = "report"
        require(backend.anchor() == journal.state.anchor, "closed fixture changed during finalization")
        growth = {key: daily_growth(observation[key], load["activeSeconds"])
                  for key in ("databaseGrowthBytes", "journalGrowthBytes")}
        report = {
            "loadSha256": load_hash, "activeSeconds": load["activeSeconds"], "completed": load["completed"],
            "observation": observation, "archive": archive, "restored": restored, "bytesPerDay": growth,
            **assess(load, journal.state.plan, observation, restored),
        }
        write(report_path, report)
        write(progress_path, {"state": "COMPLETE", "at": clock(), "loadSha256": load_hash,
                              "reportSha256": digest(report_path)})
    except Exception as error:
        details = error.entry if isinstance(error, OperationError) else {"diagnosis": type(error).__name__}
        write(progress_path, {"state": "INCOMPLETE", "stage": stage, "loadSha256": load_hash,
                              "at": clock(), "failure": details})
        raise
    return report
