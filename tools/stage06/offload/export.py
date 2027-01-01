"""Optional systemd socket for authenticated local SSH users. No TCP listener."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time

ROOT = Path("/srv/hashcrab-stage05")
APP = 61123
NAME = re.compile(r"hashcrab-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}\.zip")
HEADER = "# Managed by HashCrab offload v1\n"
MAX_BYTES = 2 << 30


def check(condition):
    if not condition:
        raise ValueError("export precondition failed")


def archive(directory, name, uid):
    check(NAME.fullmatch(name))
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
    try:
        info = os.fstat(fd)
        check(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == uid
              and info.st_gid == uid and info.st_mode & 0o077 == 0 and 0 < info.st_size <= MAX_BYTES)
        return os.fdopen(fd, "rb")
    except BaseException:
        os.close(fd)
        raise


def snapshot(directory, uid):
    rows = []
    for name in sorted(n for n in os.listdir(directory) if NAME.fullmatch(n)):
        with archive(directory, name, uid) as file:
            info = os.fstat(file.fileno())
            rows.append(dict(name=name, size=info.st_size, sha256=hashlib.file_digest(file, "sha256").hexdigest()))
    return rows


def respond(directory, request, stdout, uid, since):
    import fcntl
    fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
    if request.get("op") == "get":
        with archive(directory, request["name"], uid) as file:
            shutil.copyfileobj(file, stdout, length=1024 * 1024)
        return
    rows = snapshot(directory, uid)
    if request == {"op": "list"}:
        answer = {"files": rows}
    else:
        # Require the whole current inventory including the newest two copies.
        check(rows and request == {"op": "ack", "files": rows})
        removed = []
        for row in rows[:-2]:
            name = row["name"]
            with archive(directory, name, uid) as file:
                info = os.fstat(file.fileno())
                if not since <= info.st_mtime <= time.time() - 86400:
                    continue
                check(hashlib.file_digest(file, "sha256").hexdigest() == row["sha256"])
                check(os.path.samestat(info, os.stat(name, dir_fd=directory, follow_symlinks=False)))
                os.unlink(name, dir_fd=directory)
                removed.append(name)
        os.fsync(directory)
        kept = {}
        for row in rows:
            if row["name"] not in removed:
                info = os.stat(row["name"], dir_fd=directory, follow_symlinks=False)
                kept[row["name"]] = [info.st_size, info.st_mtime_ns, info.st_ino]
        # Write only after the complete inventory has been acknowledged.
        tmp = ".delivered-" + os.urandom(8).hex()
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=directory)
        with os.fdopen(fd, "w") as stream:
            json.dump({"at": time.time(), "files": kept}, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(tmp, ".delivered.json", src_dir_fd=directory, dst_dir_fd=directory)
        os.fsync(directory)
        answer = {"accepted": len(rows), "removed": removed}
    stdout.write((json.dumps(answer) + "\n").encode())


def serve():
    check(os.geteuid() == APP and os.getegid() == APP)
    marker = (ROOT / "offload-enabled").lstat()
    check(stat.S_ISREG(marker.st_mode) and marker.st_uid == 0 and not marker.st_mode & 0o022)
    line = sys.stdin.buffer.readline(1024 * 1024)
    check(line.endswith(b"\n"))
    path = ROOT / "private/backups"
    check(path.resolve(strict=True) == path)
    directory = os.open(path, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        info = os.fstat(directory)
        check(info.st_uid == APP and stat.S_IMODE(info.st_mode) == 0o700)
        respond(directory, json.loads(line), sys.stdout.buffer, APP, marker.st_mtime)
    finally:
        os.close(directory)


def configure(account):
    import pwd
    check(os.geteuid() == 0 and re.fullmatch("[a-z_][a-z0-9_-]{0,30}", account))
    check(pwd.getpwnam(account).pw_uid not in (0, APP, 61124))
    deployed = json.loads((ROOT / "active.json").read_text())
    script = Path(__file__).resolve()
    check(script == ROOT / "releases" / deployed["version"] / "kit/offload/export.py")
    for path in (script, *script.parents):
        check(path.stat().st_uid == 0 and not path.stat().st_mode & 0o022)
    check((ROOT / "offload-enabled").is_file())
    units = system_units(script, account)
    base = Path("/etc/systemd/system")
    for name in units:
        target = base / name
        check(not target.is_symlink() and (not target.exists() or target.read_text().startswith(HEADER)))
    for name, value in units.items():
        with tempfile.NamedTemporaryFile(mode="w", dir=base, delete=False) as f:
            f.write(HEADER + value)
            os.fchmod(f.fileno(), 0o644)
        os.replace(f.name, base / name)
    for action in (["daemon-reload"], ["enable", "hashcrab-offload.socket"], ["restart", "hashcrab-offload.socket"]):
        subprocess.run(["systemctl", *action], check=True)


def system_units(script, account):
    return {
        "hashcrab-offload@.service": f"""[Unit]
Description=HashCrab verified archive transfer
ConditionPathExists={ROOT}/offload-enabled
[Service]
ExecStart=/usr/bin/setpriv --reuid={APP} --regid={APP} --clear-groups --no-new-privs /usr/bin/python3 -I -B {script} serve
StandardInput=socket
StandardOutput=socket
StandardError=journal
NoNewPrivileges=yes
PrivateNetwork=yes
PrivateDevices=yes
PrivateTmp=yes
ProtectHome=yes
ProtectSystem=strict
ReadWritePaths={ROOT}/private/backups
InaccessiblePaths=-{ROOT}/private/observation.db -{ROOT}/private/observation.db-wal -{ROOT}/private/observation.db-shm
CapabilityBoundingSet=CAP_SETUID CAP_SETGID
MemoryMax=128M
RuntimeMaxSec=45min
""",
        "hashcrab-offload.socket": f"""[Unit]
Description=HashCrab local archive channel
[Socket]
ListenStream=/run/hashcrab-offload.sock
SocketUser={account}
SocketMode=0600
RemoveOnStop=yes
Accept=yes
MaxConnections=2
TriggerLimitIntervalSec=60s
TriggerLimitBurst=256
[Install]
WantedBy=sockets.target
""",
    }


if __name__ == "__main__":
    if sys.argv[1:] == ["serve"]:
        serve()
    elif len(sys.argv) == 3 and sys.argv[1] == "enable":
        configure(sys.argv[2])
    else:
        sys.exit("usage: export.py enable ACCOUNT")
