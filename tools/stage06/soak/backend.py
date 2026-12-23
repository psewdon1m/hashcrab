"""Offline operations against the synthetic fixture using the release Stack mounts."""

from collections import Counter
from contextlib import closing
from datetime import datetime
from itertools import zip_longest
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import tempfile

from checkpoint import digest, storage_anchor
from finalization import percentile
from operations import ingest_and_classify, run_operation
from plan import require


def read_db(path):
    require(path.is_file() and path.resolve() == path, "invalid synthetic database path")
    return closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=7))


def size(path):
    return path.stat().st_size if path.is_file() else 0


def sqlite_counts(database):
    counts = {}
    for key, table in (("facts", "request_facts"), ("classified", "classification_events"),
                       ("queue", "twins_index_queue")):
        counts[key] = database.execute(f"SELECT count(*) FROM {table}").fetchone()[0]
    return counts


def compare_tables(source, restored):
    for table in ("request_facts", "classification_events", "twins_index_queue"):
        metadata = source.execute(f"PRAGMA table_info({table})").fetchall()
        require(metadata and metadata == restored.execute(f"PRAGMA table_info({table})").fetchall(),
                "restored table schema differs")
        keys = sorted((column[5], column[0] + 1) for column in metadata if column[5])
        order = ", ".join(str(index) for _, index in keys) or "rowid"
        selection = f"SELECT * FROM {table} ORDER BY {order}"
        if not all(a == b for a, b in zip_longest(source.execute(selection), restored.execute(selection))):
            return False
    return True


class Backend:
    def __init__(self, stack, work, dest, kit, image, project, plan, save, gate_guard):
        self.stack = stack
        self.work = work
        self.dest = dest
        self.kit = kit
        self.image = image
        self.project = project
        self.plan = plan
        self.save = save
        self.gate_guard = gate_guard
        self.database = stack.private / "observation.db"

    def anchor(self):
        self.gate_guard()
        return storage_anchor(self.work)

    def argv(self, operation, args=(), scratch=None):
        kind = "observer" if operation in ("ingest", "classify") else None
        mounts = self.stack.docker_paths(self.dest, operation, kind, True, None)
        for index, flag in enumerate(mounts):
            if flag == "-v":
                source = Path(mounts[index + 1].split(":", 1)[0])
                require(source.resolve() == source and source.is_relative_to(self.work),
                        "observer mount is outside the synthetic workspace")
        temporary = ["--tmpfs", "/tmp:size=16m"]
        if scratch is not None:
            require(operation in ("backup", "restore") and scratch.resolve() == scratch
                    and scratch.is_relative_to(self.work), "invalid backup scratch")
            temporary = ["-v", f"{scratch}:/tmp:rw"]
        return [
            "docker", "run", "--rm", "--pull", "never", "--network", "none", "--read-only",
            "--label", "hashcrab.soak.project=" + self.project,
            "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "384m",
            "--pids-limit", "80", *temporary, *mounts, self.image, operation, *args,
        ]

    def execute(self, operation, args=(), scratch=None):
        self.gate_guard()
        return subprocess.run(self.argv(operation, args, scratch), capture_output=True, timeout=300)

    def drain(self):
        def execute(operation):
            config = ["--config", "/configuration/lab.yaml"]
            return self.execute(operation, [*config, "--all-files"] if operation == "ingest" else config)
        ingest_and_classify(execute, self.save)

    def sample(self):
        disk = shutil.disk_usage(self.work)
        mem = {line.split(":")[0]: int(line.split()[1]) for line in Path("/proc/meminfo").read_text().splitlines()
               if line.startswith(("MemAvailable:", "MemTotal:"))}
        ticks = [int(n) for n in Path("/proc/stat").read_text().splitlines()[0].split()[1:9]]
        with read_db(self.database) as db:
            offset, ingested = db.execute("""
                SELECT COALESCE(MAX(last_committed_offset),0), COALESCE(SUM(events_inserted),0)
                FROM ingestion_files WHERE path='/edge/edge.ndjson'
            """).fetchone()
        raw = size(self.stack.edge / "edge.ndjson")
        return {"diskFree": disk.free, "diskTotal": disk.total, "memoryAvailableKiB": mem["MemAvailable"],
                "memoryUsedKiB": mem["MemTotal"] - mem["MemAvailable"], "cpuTicks": ticks,
                "databaseBytes": size(self.database), "walBytes": size(self.database.with_name("observation.db-wal")),
                "rawBytes": raw, "opsBytes": size(self.stack.edge / "twins-operations.ndjson"),
                "ingested": ingested, "backlogBytes": max(0, raw - offset)}

    def observation(self, load):
        with read_db(self.database) as db:
            values = sqlite_counts(db)
            values["internal"] = db.execute(
                "SELECT count(*) FROM request_facts WHERE traffic_origin='internal' AND status=200"
            ).fetchone()[0]
            offset, duplicates, rejected, collisions = db.execute("""
                SELECT COALESCE(MAX(last_committed_offset),0), COALESCE(SUM(duplicates_seen),0),
                       COALESCE(SUM(dead_lettered),0), COALESCE(SUM(collisions_seen),0)
                FROM ingestion_files WHERE path='/edge/edge.ndjson'
            """).fetchone()
            lag = Counter(dict(db.execute("""
                SELECT CAST(ROUND((julianday(ingested_at)-julianday(timestamp))*86400.0) AS INTEGER), count(*)
                FROM request_facts GROUP BY 1
            """).fetchall()))
            last = [db.execute(query).fetchone()[0] for query in (
                "SELECT MAX(ingested_at) FROM request_facts", "SELECT MAX(classified_at) FROM classification_events")]
        lag_p95 = percentile(lag, .95) if None not in lag and min(lag, default=0) >= 0 else None
        final = self.sample()
        start = load["samples"][0]
        ended = datetime.fromisoformat(load["endedAt"])
        return dict(values, ingestionP95Seconds=lag_p95, duplicates=duplicates, rejected=rejected,
                    collisions=collisions, backlogBytes=max(0, final["rawBytes"] - offset),
                    catchupSeconds=max(0, max((datetime.fromisoformat(t) - ended).total_seconds() for t in last))
                    if all(last) else None,
                    databaseGrowthBytes=max(0, final["databaseBytes"] + final["walBytes"] -
                                            start["databaseBytes"] - start["walBytes"]),
                    journalGrowthBytes=max(0, final["rawBytes"] + final["opsBytes"] -
                                           start["rawBytes"] - start["opsBytes"]), finalSample=final)

    def verify_archive(self, path):
        require(path.is_file() and path.resolve() == path, "unsafe or missing synthetic backup")
        self.gate_guard()
        return run_operation("verify-backup", lambda _: subprocess.run(
            [str(self.kit / "hashcrab"), "verify-backup", "--path", str(path)],
            capture_output=True, timeout=300,
        ), self.save)

    def room_for_copy(self):
        disk = shutil.disk_usage(self.work)
        reserve = max(self.plan["minimumFreeGiB"] * 1024**3,
                      disk.total * self.plan["minimumFreePercent"] / 100)
        estimate = 3 * (size(self.database) + size(self.database.with_name("observation.db-wal")))
        require(disk.free > reserve + estimate, "not enough space for isolated backup and restore")

    def backup(self, load_hash):
        name = f"final-{load_hash[:24]}.zip"
        archive = self.stack.private / "backups" / name
        if not archive.exists():
            self.room_for_copy()
            with tempfile.TemporaryDirectory(dir=self.work, prefix="backup-") as name_on_disk:
                scratch = Path(name_on_disk)
                owner = self.stack.private.stat()
                os.chown(scratch, owner.st_uid, owner.st_gid)
                run_operation("backup", lambda op: self.execute(op, [
                    "--config", "/configuration/lab.yaml", "--out", f"/private/backups/{name}",
                ], scratch), self.save)
        self.verify_archive(archive)
        return {"name": name, "bytes": archive.stat().st_size, "sha256": digest(archive)}

    def restore(self, archive, load_hash):
        require(archive["name"] == f"final-{load_hash[:24]}.zip", "backup belongs to different load")
        require(digest(self.stack.private / "backups" / archive["name"]) == archive["sha256"], "backup changed")
        name = f"restored-{load_hash[:24]}.db"
        destination = self.stack.private / name
        if not destination.exists():
            self.room_for_copy()
            run_operation("restore", lambda op: self.execute(op, [
                "--path", f"/private/backups/{archive['name']}", "--target", f"/private/{name}",
            ]), self.save)
        with read_db(self.database) as source, read_db(destination) as restored:
            return dict(sqlite_counts(restored), integrity=restored.execute("PRAGMA integrity_check").fetchone() == ("ok",),
                        identicalRecords=compare_tables(source, restored))
