"""Daily validated ZIP pull. Python 3.11+, native OpenSSH, no elevation."""
import argparse
import contextlib
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import zipfile

NAME = re.compile(r"hashcrab-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}\.zip")
TABLES = ("sites", "pages", "request_facts", "request_private", "classification_events",
          "experiment_exposure_events", "provider_page_observations", "report_snapshots", "audit_events")
GIB = 1 << 30
REMOTE = """python3 -I -B -c 'import sys,socket,shutil
s=socket.socket(socket.AF_UNIX)
s.connect("/run/hashcrab-offload.sock")
s.sendall(sys.stdin.buffer.readline(1048576))
shutil.copyfileobj(s.makefile("rb"),sys.stdout.buffer,1048576)'"""


def check(flag, kind):
    if not flag:
        raise ValueError(kind)


def transport(args):
    check(re.fullmatch("[a-zA-Z0-9][a-zA-Z0-9.-]*", args.host) and
          re.fullmatch("[a-z_][a-z0-9_-]*", args.account), "ssh-profile")
    ssh = Path(os.environ["SystemRoot"]) / "System32/OpenSSH/ssh.exe" if os.name == "nt" else "ssh"
    command = [str(ssh), "-T", "-F", "none", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
               "-o", "UpdateHostKeys=no", "-o", "IdentityAgent=none", "-o", "IdentitiesOnly=yes",
               "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=3",
               "-i", str(args.key), "-l", args.account, args.host, REMOTE]

    def send(request, stream=None):
        data = (json.dumps(request) + "\n").encode()
        check(len(data) < 1048576, "inventory-size")
        reply = subprocess.run(command, input=data, stdout=stream or subprocess.PIPE, stderr=subprocess.DEVNULL,
                               check=True, timeout=2700)
        if stream is None:
            return json.loads(reply.stdout)
    return send


def verify(path, row):
    check(path.is_file() and not path.is_symlink() and path.stat().st_size == row["size"], "size")
    with path.open("rb") as file:
        check(hashlib.file_digest(file, "sha256").hexdigest() == row["sha256"], "sha256")
    with zipfile.ZipFile(path) as z, tempfile.TemporaryDirectory(dir=path.parent) as folder:
        required = ["README.txt", "data/hashcrab.db", "manifest.json"]
        check(sorted(z.namelist()) == required and z.getinfo("manifest.json").file_size <= 1048576
              and z.getinfo("README.txt").file_size <= 1048576, "members")
        size = z.getinfo("data/hashcrab.db").file_size
        check(0 < size <= 20 * GIB and shutil.disk_usage(folder).free >= size + GIB, "restore-space")
        manifest = json.loads(z.read("manifest.json"))
        check(manifest["schemaVersion"] == "hashcrab.backup.v1" and manifest["application"] == "hashcrab"
              and manifest["restoreMode"] == "create-new" and sorted(m["path"] for m in manifest["members"])
              == required[:2] and set(manifest["recordCounts"]) == set(TABLES), "manifest")
        db = Path(folder) / "restored.db"
        for member in manifest["members"]:
            name = member["path"]
            dest = db if name == "data/hashcrab.db" else Path(folder) / "README.txt"
            sha = hashlib.sha256()
            with z.open(name) as source, dest.open("xb") as outfile:
                while block := source.read(1024 * 1024):
                    sha.update(block)
                    outfile.write(block)
            check(dest.stat().st_size == member["size"] and sha.hexdigest() == member["sha256"], "member-hash")
        with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro&immutable=1", uri=True)) as conn:
            conn.execute("PRAGMA trusted_schema=OFF")
            check(conn.execute("PRAGMA integrity_check").fetchall() == [("ok",)], "sqlite-integrity")
            check([r[0] for r in conn.execute("SELECT version FROM schema_migrations ORDER BY version")]
                  == sorted(manifest["databaseSchema"]), "migrations")
            for table in TABLES:
                check(conn.execute("SELECT COUNT(*) FROM " + table).fetchone()[0] ==
                      manifest["recordCounts"][table], "record-count")


def freshness(rows, now):
    latest = max(row["name"] for row in rows)
    stamp = datetime.datetime.strptime(latest[9:25], "%Y%m%dT%H%M%SZ").replace(tzinfo=datetime.timezone.utc)
    age = int((now - stamp).total_seconds())
    return dict(latestVerifiedSource=stamp.isoformat(), latestDelivered=stamp.isoformat(),
                sourceAgeSeconds=age, sourceFresh=0 <= age <= 87300, deliveredFresh=0 <= age <= 87300)


def diagnostic(stage, error):
    result = dict(ok=False, stage=stage, error=type(error).__name__)
    if isinstance(error, subprocess.CalledProcessError):
        result["code"] = error.returncode
    elif isinstance(error, OSError):
        result["code"] = error.errno
    if type(error) is ValueError and re.fullmatch("[a-z0-9-]+", str(error)):
        result["check"] = str(error)
    return result


def pull(root, send, allow_cleanup):
    rows = send({"op": "list"})["files"]
    check(isinstance(rows, list) and rows and len({r["name"] for r in rows}) == len(rows), "inventory")
    received = 0
    for row in rows:
        name = row["name"]
        check(NAME.fullmatch(name) and 0 < row["size"] <= 2 * GIB
              and re.fullmatch("[0-9a-f]{64}", row["sha256"]), "metadata")
        final = root / name
        if final.exists():
            verify(final, row)
            continue
        check(shutil.disk_usage(root).free >= row["size"] + GIB, "download-space")
        with tempfile.TemporaryDirectory(dir=root) as folder:
            temp = Path(folder) / "download.partial"
            with temp.open("xb") as file:
                send({"op": "get", "name": name}, file)
                file.flush()
                os.fsync(file.fileno())
            verify(temp, row)
            os.link(temp, final)
        received += 1
    removed = 0
    if allow_cleanup:
        reply = send({"op": "ack", "files": rows})
        check(reply["accepted"] == len(rows), "ack")
        removed = len(reply["removed"])
    return dict(verified=len(rows), downloaded=received, bytes=sum(r["size"] for r in rows),
                **freshness(rows, datetime.datetime.now(datetime.timezone.utc)),
                removed=removed, cleanup=allow_cleanup)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", required=True)
    parser.add_argument("--account", required=True)
    parser.add_argument("--key", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--ack", action="store_true", help="permit pruning after all checks")
    args = parser.parse_args()
    os.umask(0o077)
    root = args.out.resolve(strict=True)
    try:
        stage = "profile"
        ssh = transport(args)
        stage = "inventory"
        def send(request, stream=None):
            nonlocal stage
            stage = request["op"]
            reply = ssh(request, stream)
            stage = "verification" if stage == "get" else stage
            return reply
        report = dict(ok=True, **pull(root, send, args.ack))
    except Exception as error:
        report = diagnostic(stage, error)
    report["utc"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    line = json.dumps(report)
    with (root / "transfers.jsonl").open("a", encoding="utf-8") as f:
        f.write(line + "\n")
    if sys.stdout:
        print(line)
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
