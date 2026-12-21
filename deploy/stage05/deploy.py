#!/usr/bin/env python3
"""Host operator for an authenticated HashCrab deployment package."""
import argparse
import base64
from contextlib import contextmanager
from datetime import datetime, timezone
import fcntl
from getpass import getpass
import json
import os
from pathlib import Path
import re
import secrets
import sqlite3
import subprocess
import sys
import tempfile

from host import LABEL, PANEL, SECRETS, atomic, command, dotenv, encode, output, parse, safe_path, tls_set
from release_contract import extract_package, manifest, require, resolved_bundle, semver
from stack import APP, Stack

KIT = Path(__file__).resolve().parent


def password_hash(role, fd):
    if fd is None:
        password = getpass(role + " password: ")
        require(password == getpass("Confirm " + role + " password: "), "passwords differ")
    else:
        with os.fdopen(os.dup(fd), encoding="utf-8") as stream:
            password = stream.readline(75).rstrip("\n")
    raw = password.encode()
    require(14 <= len(raw) <= 72 and len(set(password)) >= 8 and password.strip(), "password length or diversity is too low")
    return output([KIT / "hashcrab", "hash-password"], data=raw).strip()


class Install:
    def __init__(self, args):
        self.args = args
        self.root = safe_path(args.root)
        require(self.root != Path("/") and self.root.resolve() == self.root, "use a dedicated nonsymlink installation root")
        self.active = self.root / "active.json"
        self.operation = self.root / "operation.json"
        self.template = parse((KIT / ".env.example").read_text())

    @contextmanager
    def lock(self, shared=False):
        with (self.root / ".lock").open("a") as lock:
            try:
                fcntl.flock(lock, (fcntl.LOCK_SH if shared else fcntl.LOCK_EX) | fcntl.LOCK_NB)
            except BlockingIOError as error:
                raise ValueError("deployment or maintenance is already in progress") from error
            yield

    def prepare(self):
        self.root.mkdir(mode=0o755, parents=True, exist_ok=True)
        path = self.root / ".env"
        with self.lock():
            if path.exists():
                dotenv(path, self.template, self.args.fixture, validate=False)
                return {"state": "PREPARED", "configuration": str(path)}
            cfg = dict(self.template)
            for name in (*SECRETS[:2], PANEL[0]):
                cfg[name] = base64.b64encode(secrets.token_bytes(32)).decode()
            cfg[PANEL[1]] = password_hash("Owner", self.args.owner_fd)
            cfg[PANEL[2]] = password_hash("ReadOnly", self.args.readonly_fd)
            cfg["HASHCRAB_INTERNAL_TOKEN"] = secrets.token_hex(32)
            cfg["KEY_EPOCH"] = datetime.now(timezone.utc).strftime("%Y-%m")
            for key, flag in (("ZONE", "zone"), ("PUBLICATION_UTC", "published"), ("SNAPSHOT", "snapshot"),
                              ("TLS_ROOT", "tls_root"), ("TLS_CA_FILE", "tls_ca"), ("NGINX_PORT", "nginx_port"),
                              ("CONTROL_PORT", "control_port")):
                val = getattr(self.args, flag)
                if val is not None:
                    require(not any(ord(char) < 32 for char in val), "invalid preparation value")
                    cfg[key] = val
            atomic(path, encode(cfg), 0o600)
        return {"state": "PREPARED", "configuration": str(path)}

    def state(self):
        return json.loads(self.active.read_text()) if self.active.exists() else {}

    def path(self, version):
        semver(version)
        return self.root / "releases" / version

    def journal(self, phase, prev, target):
        atomic(self.operation, json.dumps({"phase": phase, "previous": prev, "target": target}), 0o600)

    def backup(self, stack, dest):
        now = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        filename = f"hashcrab-{now}-{secrets.token_hex(4)}.zip"
        stock = stack.oneoff(dest, ["backup", "--config", "/configuration/lab.yaml", "--out", f"/private/backups/{filename}"])
        return {"backup": filename, "verified": json.loads(stock)}

    def restore_runtime(self, stack, old, failed):
        if old:
            directory = self.path(old["version"])
            stack.compose(directory, ["up", "-d", "--pull", "never", "--force-recreate"])
            stack.switch_nginx(directory / "nginx.conf")
            stack.ready()
            stack.install_jobs(directory)
            return
        stack.compose(failed, ["down", "--timeout", "10"])
        stack.switch_nginx(None)

    def recover(self, stack):
        if not self.operation.exists():
            return
        track = json.loads(self.operation.read_text())
        if track["phase"] == "ROLLBACK_FAILED":
            raise ValueError("ROLLBACK_FAILED: inspect operation.json before recovering this installation")
        if track["phase"] != "SWITCHING":
            return
        state = self.state()
        if state.get("version") == track["target"]:
            stack.ready()
            self.journal("INSTALLED", track["previous"], track["target"])
            return
        try:
            self.restore_runtime(stack, state, self.path(track["target"]))
        except (OSError, ValueError, subprocess.TimeoutExpired) as error:
            self.journal("ROLLBACK_FAILED", track["previous"], track["target"])
            raise ValueError("ROLLBACK_FAILED: interrupted switch could not be recovered") from error
        self.journal("ROLLED_BACK", track["previous"], track["target"])
        raise ValueError("ROLLED_BACK: recovered the interrupted switch, retry the command")

    def switch(self, stack, directory, doc, identities, old):
        self.journal("SWITCHING", old.get("version"), doc["version"])
        try:
            stack.compose(directory, ["up", "-d", "--pull", "never", "--force-recreate"])
            stack.switch_nginx(directory / "nginx.conf")
            stack.ready()
            stack.check_running(directory, identities)
            stack.install_jobs(directory)
        except (OSError, ValueError, subprocess.TimeoutExpired):
            try:
                self.restore_runtime(stack, old, directory)
            except (OSError, ValueError, subprocess.TimeoutExpired) as err:
                self.journal("ROLLBACK_FAILED", old.get("version"), doc["version"])
                raise ValueError("ROLLBACK_FAILED: previous services did not become ready") from err
            self.journal("ROLLED_BACK", old.get("version"), doc["version"])
            raise ValueError("ROLLED_BACK: previous runtime restored after candidate failed") from None
        current = {key: doc[key] for key in ("version", "revision", "images")}
        current["previous"] = old.get("version")
        atomic(self.active, json.dumps(current), 0o600)
        self.journal("INSTALLED", current["previous"], current["version"])
        return current

    def check_window(self, stack):
        source = stack.private / "observation.db"
        if source.exists():
            with sqlite3.connect(source.as_uri() + "?mode=ro", uri=True) as db:
                check = db.execute("SELECT 1 FROM sqlite_master WHERE name='twins_windows'").fetchone()
                if check:
                    require(not db.execute("SELECT 1 FROM twins_windows WHERE state='OBSERVING'").fetchone(),
                            "active observation blocks changes to the release")

    def check_schema(self, stack, dest):
        with tempfile.TemporaryDirectory(dir=self.root, prefix=".schema-") as temp:
            target = Path(temp)
            os.chown(target, APP, APP)
            original = stack.private / "observation.db"
            clone = target / original.name
            with sqlite3.connect(original.as_uri() + "?mode=ro", uri=True) as live, sqlite3.connect(clone) as copied:
                live.backup(copied)
                before = copied.execute("SELECT version FROM schema_migrations ORDER BY version").fetchall()
            os.chown(clone, APP, APP)
            stack.oneoff(dest, ["migrate", "--config", "/configuration/lab.yaml"], private=target)
            with sqlite3.connect(clone) as copied:
                after = copied.execute("SELECT version FROM schema_migrations ORDER BY version").fetchall()
                require(before == after and copied.execute("PRAGMA integrity_check").fetchone() == ("ok",),
                        "candidate schema is incompatible with offline rollback")

    def activate(self, stack, kit, doc):
        old = self.state()
        old_version = old.get("version")
        require(not old or semver(doc["version"]) >= semver(old_version), "older versions require rollback")
        if old_version == doc["version"]:
            require(old["revision"] == doc["revision"] and old["images"] == doc["images"], "stable release identity changed")
            stack.check_ports(old)
            stack.ready()
            return {"state": "UNCHANGED", **old}
        self.check_window(stack)
        stack.doctor(old)
        stack.setup_volumes()
        dest = self.path(doc["version"])
        dest.parent.mkdir(exist_ok=True)
        self.journal("DOWNLOADING", old_version, doc["version"])
        images = stack.images(doc, pull=True)
        if old:
            self.backup(stack, self.path(old_version))
        if not dest.exists():
            with tempfile.TemporaryDirectory(dir=dest.parent, prefix=".stage-") as stage:
                directory = Path(stage) / "candidate"
                directory.mkdir()
                stack.stage(directory, kit, doc)
                directory.rename(dest)
        else:
            require(json.loads((dest / "deployment.json").read_text()) == doc, "staged version contains a different release")
        stack.bind(dest, doc)
        self.journal("MIGRATING", old_version, doc["version"])
        if old:
            self.check_schema(stack, dest)
        else:
            stack.oneoff(dest, ["twins-import", "--config", "/configuration/lab.yaml", "--window", "twins-28d"])
        return {"state": "INSTALLED", **self.switch(stack, dest, doc, images, old)}

    def status(self, stack, logs):
        active = self.state()
        if not active:
            return {"state": "NOT_INSTALLED"}
        dest = self.path(active["version"])
        result = {**active, "operation": json.loads(self.operation.read_text())}
        if logs:
            journal = command(["journalctl", "--no-pager", "-o", "json", "-n", "60", "-u", "hashcrab-stage05-intake",
                               "-u", "hashcrab-stage05-daily"], check=False).stdout.splitlines()
            result["maintenance"] = [{k: v for k, v in item.items() if k in ("PRIORITY", "_SYSTEMD_UNIT", "__REALTIME_TIMESTAMP")}
                                     for line in journal if (item := json.loads(line))]
            return result
        store = stack.private / "observation.db"
        with sqlite3.connect(store.as_uri() + "?mode=ro", uri=True) as db:
            result["windows"] = db.execute("SELECT state,COUNT(*) FROM twins_windows GROUP BY state").fetchall()
            result["queue"] = db.execute("SELECT state,COUNT(*) FROM twins_index_queue GROUP BY state").fetchall()
            result["events"] = db.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0]
        result["services"] = [
            json.loads(row).get("Service") for row in stack.compose(dest, ["ps", "--format", "json"]).stdout.decode().splitlines()]
        result["tls"] = tls_set(stack.cfg)
        result["databaseBytes"] = store.stat().st_size
        result["backups"] = len(list((stack.private / "backups").glob("hashcrab-*.zip")))
        return result

    def run(self):
        args = self.args
        require(os.getuid() == 0, "deployment operations require root")
        if args.action == "prepare":
            return self.prepare()
        if args.action == "update" and args.check:
            with tempfile.TemporaryDirectory() as temp:
                doc = resolved_bundle(args.version, Path(temp))
                return {"state": "CHECKED", **{key: doc[key] for key in ("version", "revision", "images")}}
        cfg = dotenv(self.root / ".env", self.template, args.fixture)
        stack = Stack(self.root, cfg, args.fixture)
        if args.action == "doctor":
            return stack.doctor(self.state(), manifest(json.loads((KIT / "deployment.json").read_text())))
        if args.action in ("status", "logs"):
            return self.status(stack, args.action == "logs")
        with self.lock():
            if args.action != "_job":
                self.recover(stack)
            return self.perform(stack, args)

    def perform(self, stack, args):
        if args.action == "install":
            return self.activate(stack, KIT, manifest(json.loads((KIT / "deployment.json").read_text())))
        if args.action == "update":
            if args.fixture_bundle:
                require(args.fixture, "a local update bundle is accepted only in the reserved-zone fixture")
                kit = args.fixture_bundle.resolve(strict=True)
                doc = manifest(json.loads((kit / "deployment.json").read_text()))
                return self.activate(stack, kit, doc)
            with tempfile.TemporaryDirectory() as temp:
                folder = Path(temp)
                doc = resolved_bundle(args.version, folder)
                kit = folder / "kit"
                extract_package(folder / "hashcrab-install.tar.gz", kit)
                return self.activate(stack, kit, doc)
        old = self.state()
        require(old, "no active installation")
        dest = self.path(old["version"])
        if args.action == "rollback":
            self.check_window(stack)
            require(old.get("previous"), "no previous release to restore")
            previous = self.path(old["previous"])
            doc = manifest(json.loads((previous / "deployment.json").read_text()))
            identity = stack.images(doc)
            self.backup(stack, dest)
            self.check_schema(stack, previous)
            return {"state": "ROLLED_BACK", **self.switch(stack, previous, doc, identity, old)}
        if args.action == "backup":
            return self.backup(stack, dest)
        if args.action == "restore":
            require(re.fullmatch(r"[A-Za-z0-9._-]+\.zip", args.archive) and re.fullmatch(LABEL, args.name),
                    "backup basename and clean restore name required")
            backup = stack.private / "backups" / args.archive
            require(backup.is_file() and not backup.is_symlink(), "backup does not exist")
            name = f"restore-{args.name}.db"
            verified = stack.oneoff(dest, ["restore", "--path", f"/private/backups/{args.archive}",
                                          "--target", f"/private/{name}"])
            return {"state": "VERIFIED_RESTORE", "target": name, "verified": json.loads(verified)}
        if args.action == "tls-reload":
            current = tls_set(stack.cfg)
            stack.nginx_test()
            command(["systemctl", "reload", "nginx"])
            stack.wait_tls(current)
            return {"state": "RELOADED", "tls": current}
        require(args.action == "_job", "unknown operation")
        common = ["--config", "/configuration/lab.yaml"]
        if args.job == "intake":
            lines = json.loads(stack.oneoff(dest, ["ingest", *common, "--all-files"], kind="observer"))
            stack.oneoff(dest, ["classify", *common], kind="observer", network="bridge")
            return {"files": len(lines)}
        archive = self.backup(stack, dest)
        stack.oneoff(dest, ["retention", *common, "--archive-dir", "/private/archives", "--prune-edge=false"])
        stack.oneoff(dest, ["ingest", *common, "--all-files"], kind="observer")
        stack.rotate()
        stack.oneoff(dest, ["ingest", *common, "--all-files"], kind="observer")
        stack.prune()
        old_files = sorted((stack.private / "backups").glob("hashcrab-*.zip"), reverse=True)[7:]
        for path in old_files:
            require(path.is_file() and not path.is_symlink(), "unsafe backup retention file")
            path.unlink()
        return archive


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="/srv/hashcrab-stage05")
    parser.add_argument("--fixture", action="store_true", help="reserved DNS zones on a disposable host")
    sub = parser.add_subparsers(dest="action", required=True)
    prep = sub.add_parser("prepare")
    for flag in ("zone", "published", "snapshot", "tls-root", "tls-ca", "nginx-port", "control-port"):
        prep.add_argument("--" + flag)
    prep.add_argument("--owner-fd", type=int)
    prep.add_argument("--readonly-fd", type=int)
    for action in ("doctor", "install", "status", "logs", "rollback", "backup", "tls-reload"):
        sub.add_parser(action)
    upd = sub.add_parser("update")
    upd.add_argument("--check", action="store_true")
    upd.add_argument("--version", default="latest")
    upd.add_argument("--fixture-bundle", type=Path, help=argparse.SUPPRESS)
    restore = sub.add_parser("restore")
    restore.add_argument("--archive", required=True)
    restore.add_argument("--name", required=True)
    sub.add_parser("_job").add_argument("job", choices=("intake", "daily"))
    args = parser.parse_args()
    try:
        print(json.dumps(Install(args).run()))
    except (KeyError, OSError, ValueError, subprocess.TimeoutExpired, sqlite3.Error) as error:
        if type(error) is ValueError:
            print(f"hashcrab-deploy: {error}", file=sys.stderr)
        else:
            print(f"hashcrab-deploy: {type(error).__name__}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
