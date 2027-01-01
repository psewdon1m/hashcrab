#!/usr/bin/env python3
"""Host operator for an authenticated HashCrab deployment package."""
import argparse
import base64
from contextlib import closing, contextmanager
from datetime import datetime, timezone
import fcntl
from getpass import getpass
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import secrets
import sqlite3
import subprocess
import sys
import tempfile
from threading import Thread

import gateway
from host import LABEL, MARK, NGINX, PANEL, SECRETS, atomic, command, dotenv, encode, output, parse, safe_path, tls_set
from release_contract import extract_package, manifest, require, resolved_bundle, semver
from stack import APP, JOBS, MaintenanceFailure, Stack, release_path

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
            cfg["PUBLICATION_UTC"] = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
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

    def path(self, version, edition=None):
        return release_path(self.root, version, edition)

    def journal(self, phase, prev, target, previous_edition=None, edition=None):
        track = {"phase": phase, "previous": prev, "target": target}
        if previous_edition or edition:
            track.update(previousEdition=previous_edition, targetEdition=edition)
        atomic(self.operation, json.dumps(track), 0o600)

    def backup(self, stack, dest):
        now = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        filename = f"hashcrab-{now}-{secrets.token_hex(4)}.zip"
        return {"backup": filename, "verified": stack.backup(dest, filename)}

    def restore_runtime(self, stack, old, failed):
        if old:
            directory = self.path(old["version"], old.get("edition"))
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
        previous, target = track["previous"], track["target"]
        editions = (track.get("previousEdition"), track.get("targetEdition"))
        if (state.get("version"), state.get("edition")) == (target, editions[1]):
            stack.ready()
            self.journal("INSTALLED", previous, target, *editions)
            return
        try:
            self.restore_runtime(stack, state, self.path(target, editions[1]))
        except (OSError, ValueError, subprocess.TimeoutExpired) as error:
            self.journal("ROLLBACK_FAILED", previous, target, *editions)
            raise ValueError("ROLLBACK_FAILED: interrupted switch could not be recovered") from error
        self.journal("ROLLED_BACK", previous, target, *editions)
        raise ValueError("ROLLED_BACK: recovered the interrupted switch, retry the command")

    def switch(self, stack, directory, doc, identities, old, edition=None):
        previous, target = old.get("version"), doc["version"]
        editions = (old.get("edition"), edition)
        publication = json.loads((directory / "published/content/twins-manifest.json").read_text())
        self.journal("SWITCHING", previous, target, *editions)
        try:
            stack.compose(directory, ["up", "-d", "--pull", "never", "--force-recreate"])
            stack.switch_nginx(directory / "nginx.conf")
            stack.ready()
            stack.check_running(directory, identities)
            if edition:
                require(all(p["ok"] for p in stack.edge_checks(directory, external=True)),
                        "external routes did not remain closed")
            stack.install_jobs(directory)
        except (OSError, ValueError, subprocess.TimeoutExpired):
            try:
                self.restore_runtime(stack, old, directory)
            except (OSError, ValueError, subprocess.TimeoutExpired) as err:
                self.journal("ROLLBACK_FAILED", previous, target, *editions)
                raise ValueError("ROLLBACK_FAILED: previous services did not become ready") from err
            self.journal("ROLLED_BACK", previous, target, *editions)
            raise ValueError("ROLLED_BACK: previous runtime restored after candidate failed") from None
        current = {key: doc[key] for key in ("version", "revision", "images")}
        if edition:
            current["edition"] = edition
        prior = (old.get("previous"), old.get("previousEdition")) if previous == target else (previous, old.get("edition"))
        current["previous"] = prior[0]
        if prior[1]:
            current["previousEdition"] = prior[1]
        current["publicationUTC"] = publication["publishedAt"]
        current["snapshotVersion"] = publication["snapshotVersion"]
        atomic(self.active, json.dumps(current), 0o600)
        self.journal("INSTALLED", previous, target, *editions)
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
            with closing(sqlite3.connect(original.as_uri() + "?mode=ro", uri=True)) as live, closing(sqlite3.connect(clone)) as copied:
                live.backup(copied)
                before = copied.execute("SELECT version FROM schema_migrations ORDER BY version").fetchall()
            for part in target.glob("observation.db*"):
                os.chown(part, APP, APP)
            stack.oneoff(dest, ["migrate", "--config", "/configuration/lab.yaml"], private=target)
            with closing(sqlite3.connect(clone)) as copied:
                after = copied.execute("SELECT version FROM schema_migrations ORDER BY version").fetchall()
                allowed = after == before or after == before + [("008_continuity.sql",)]
                require(allowed and copied.execute("PRAGMA integrity_check").fetchone() == ("ok",),
                        "candidate schema is incompatible with offline rollback")

    def window(self, stack, id=None):
        query = """SELECT w.id, w.state, w.manifest_hash, w.registry_version, w.registry_hash, w.starts_at, w.ends_at, w.admission_mode, w.admission_sha256, w.admitted_at, w.opened_at,
                   (SELECT max(retrieved_at) FROM provider_registry_sources s
                    WHERE s.registry_version_id=w.registry_version AND s.schema_version='prefixes-json.v1') AS registryRetrievedAt
                   FROM twins_windows w """
        with sqlite3.connect((stack.private / "observation.db").as_uri() + "?mode=ro", uri=True) as db:
            db.row_factory = sqlite3.Row
            row = db.execute(query + ("WHERE w.id=?" if id else "WHERE w.state='OBSERVING'"), (id,) if id else ()).fetchone()
        return dict(row) if row else None

    def reschedule(self, stack, dest, active, value):
        when = datetime.fromisoformat(value)
        require(when.tzinfo == timezone.utc and when.strftime("%Y-%m-%dT%H:%M:%SZ") == value,
                "supply the new T0 as YYYY-MM-DDTHH:MM:SSZ")
        old = json.loads((dest / "published/content/twins-manifest.json").read_text())
        self.check_window(stack)
        require(not stack.gate.exists(), "rescheduling requires a closed host gate")
        with sqlite3.connect((stack.private / "observation.db").as_uri() + "?mode=ro", uri=True) as db:
            require(not db.execute("""SELECT 1 FROM twins_windows WHERE manifest_hash=?
                AND state='LOCAL_PLANNED' AND admission_mode IS NOT NULL""", (old["manifestHash"],)).fetchone(),
                    "this publication already has an admitted window")
        require(when > datetime.now(timezone.utc), "new T0 must still be in the future")
        if value == old["publishedAt"]:
            stack.ready()
            return {"state": "UNCHANGED", "publicationUTC": value, "manifestHash": old["manifestHash"]}
        doc = manifest(json.loads((dest / "deployment.json").read_text()))
        stack.doctor(active, doc)
        identity = stack.images(doc)
        self.backup(stack, dest)
        edition = when.strftime("publication-%Y%m%dT%H%M%SZ")
        target = self.path(active["version"], edition)
        target.parent.mkdir(exist_ok=True)
        stack.cfg["PUBLICATION_UTC"] = value
        base = parse((self.root / ".env").read_text())["SNAPSHOT"]
        stack.cfg["SNAPSHOT"] = base[:78] + when.strftime("-p%Y%m%dT%H%M%SZ")
        if not target.exists():
            with tempfile.TemporaryDirectory(dir=target.parent, prefix=".stage-") as build:
                candidate = Path(build) / "candidate"
                candidate.mkdir()
                stack.stage(candidate, dest / "kit", doc)
                candidate.rename(target)
        stack.oneoff(target, ["preflight", "--config", "/configuration/lab.yaml"])
        new = json.loads((target / "published/content/twins-manifest.json").read_text())
        require(new["publishedAt"] == value and new["manifestHash"] != old["manifestHash"] and
                new["snapshotVersion"] == stack.cfg["SNAPSHOT"] and
                all(new[name] == old[name] for name in ("experimentId", "sourceManifestHash", "hosts", "pairs", "planSha256")),
                "rescheduling changed the experiment, source or pair plan")
        require(when > datetime.now(timezone.utc), "new T0 passed while checking the candidate")
        stack.bind(target, doc)
        self.switch(stack, target, doc, identity, active, edition)
        return {"state": "RESCHEDULED", "publicationUTC": value, "manifestHash": new["manifestHash"],
                "previousManifestHash": old["manifestHash"], "edition": edition, "snapshotVersion": new["snapshotVersion"]}

    def index_status(self, stack, window=None):
        key = stack.index_key()
        with sqlite3.connect((stack.private / "observation.db").as_uri() + "?mode=ro", uri=True) as db:
            db.row_factory = sqlite3.Row
            rows = db.execute("""SELECT window_id AS window,mode,state,COUNT(*) AS count,MAX(last_status) AS httpStatus,
                    MAX(attempted_at) AS lastAttempt,SUM(attempts) AS attempts,MIN(next_attempt) AS nextAttempt
                FROM twins_index_queue WHERE (? IS NULL OR window_id=?)
                GROUP BY window_id,mode,state ORDER BY window_id,mode,state""", (window, window)).fetchall()
            visits = db.execute("""SELECT w.id,COUNT(*),MAX(f.timestamp_utc) FROM request_facts f
                 JOIN twins_windows w ON w.experiment=f.experiment_id AND w.snapshot=f.content_snapshot_version
                 JOIN classification_events c ON c.request_id=f.request_id AND c.registry_version=w.registry_version AND c.classifier_version=w.classifier_version
                 WHERE f.traffic_origin='external' AND f.route_class='indexnow_key' AND f.status=200 AND f.method='GET' AND f.response_bytes>0
                 AND c.agent_id='microsoft:bingbot' AND c.identity_confidence IN ('VERIFIED_CIDR','VERIFIED_DNS')
                 AND f.timestamp_utc>=w.starts_at AND f.timestamp_utc<w.ends_at AND (? IS NULL OR w.id=?)
                 AND f.timestamp_utc>=(SELECT MIN(attempted_at) FROM twins_index_queue WHERE window_id=w.id AND mode='live' AND last_status=202)
                 GROUP BY w.id""", (window, window)).fetchall()
        return {"state": "PREPARED" if stack.index_public.is_file() else "OFF",
                "keyVisits": [dict(window=w, verifiedVisits=n, lastVisit=at) for w, n, at in visits],
                "awaitingKey": "local queue state, review provider evidence without resending",
                "keySha256": sha256(key.encode()).hexdigest() if key else None,
                "publicGate": stack.gate.exists(), "queue": [dict(row) for row in rows]}

    def operate_index(self, stack, dest, args):
        if args.action == "indexnow-off":
            stack.index_public.unlink(missing_ok=True)
            return self.index_status(stack)
        if args.action == "indexnow-prepare":
            self.check_window(stack)
            require(not stack.gate.exists(), "prepare the key while the host gate is closed")
            original = [(p, p.read_bytes()) for p in (dest / "nginx.conf", dest / "edge-generation")]
            folder = stack.index_directory
            folder.mkdir(mode=0o755, exist_ok=True)
            require(folder.resolve() == folder and folder.stat().st_uid == 0 and folder.stat().st_mode & 0o022 == 0,
                    "unsafe IndexNow directory")
            key = stack.index_key()
            if key is None:
                key = secrets.token_hex(24)
                atomic(folder / "key", key, 0o600)
            fragment = dest / "nginx.conf"
            installed = NGINX.is_file() and NGINX.read_bytes() == MARK + fragment.read_bytes()
            if not stack.index_public.exists() or f"location = /{key}.txt" not in fragment.read_text() or not installed:
                try:
                    atomic(stack.index_public, key)
                    stack.render_nginx(dest)
                    stack.switch_nginx(dest / "nginx.conf")
                    stack.ready()
                except (OSError, ValueError, subprocess.TimeoutExpired):
                    stack.index_public.unlink(missing_ok=True)
                    for file, contents in original:
                        atomic(file, contents)
                    stack.switch_nginx(dest / "nginx.conf")
                    raise
            return self.index_status(stack)
        require(re.fullmatch(LABEL, args.window) and len(args.window) <= 80, "invalid window identifier")
        current = self.window(stack, args.window)
        release = json.loads((dest / "published/content/twins-manifest.json").read_text())
        require(current and current["manifest_hash"] == release["manifestHash"], "window does not match the active publication")
        key = stack.index_key()
        require(key and stack.index_public.is_file() and not stack.index_public.is_symlink()
                and stack.index_public.read_text() == key, "prepare the IndexNow ownership file first")
        key_mount = ["-v", f"{stack.index_public}:/configuration/indexnow-key:ro"]
        cli = ["twins-indexnow", "--config", "/configuration/lab.yaml", "--window", args.window,
               "--key-file", "/configuration/indexnow-key", "--seed"]
        if args.action == "indexnow-test":
            require(not stack.gate.exists(), "test IndexNow on a closed host")
            return self.test_index(stack, dest, cli, key_mount, release, key)
        require(not stack.fixture and args.approved_manifest == release["manifestHash"]
                and current["state"] == "OBSERVING" and current["admission_mode"] == "live"
                and stack.time_synchronized(), "live IndexNow requires a live observing window and its approved manifest")
        gate = json.loads(stack.gate.read_text())
        require(gate["window"] == args.window and gate["manifest"] == args.approved_manifest
                and gate["endsAt"] == current["ends_at"], "IndexNow requires the matching open host gate")
        if not all(p["ok"] for p in stack.edge_checks(dest, external=True, public=True)):
            stack.close_gate()
            stack.oneoff(dest, ["twins-invalidate", "--config", "/configuration/lab.yaml",
                               "--window", args.window, "--reason", "asymmetric-opening"])
            raise ValueError("partial external delivery closed the host gate without submitting to IndexNow")
        return json.loads(stack.oneoff(dest, [*cli, "--mode", "live", "--once",
                          "--approved-manifest", args.approved_manifest], mounts=key_mount, network="bridge"))

    def test_index(self, stack, dest, cli, mounts, release, key):
        v1, = [role["host"] for role in release["hosts"] if role.get("variant") == "v1"]
        paths = sorted("https://" + v1 + page["path"] for page in release["pages"] if page.get("variant") == "v1")
        require(len(paths) == len(set(paths)) == 81, "IndexNow requires 81 distinct V1 URLs")
        expected = {"host": v1, "key": key, "keyLocation": f"https://{v1}/{key}.txt", "urlList": paths}
        accepted = []

        class Receiver(BaseHTTPRequestHandler):
            def setup(self):
                super().setup()
                self.connection.settimeout(3)

            def do_POST(self):
                try:
                    size = int(self.headers["Content-Length"])
                    if self.path != "/indexnow" or not 0 < size <= 65536 or json.loads(self.rfile.read(size)) != expected:
                        raise ValueError("unexpected fixture payload")
                except (KeyError, OSError, TypeError, ValueError):
                    self.send_error(400)
                    return
                accepted.append(True)
                self.send_response(200)
                self.end_headers()

            def log_message(self, _format, *_args):
                pass

        with HTTPServer(("127.0.0.1", 0), Receiver) as receiver:
            thread = Thread(target=receiver.serve_forever)
            thread.start()
            try:
                endpoint = f"http://127.0.0.1:{receiver.server_port}/indexnow"
                result = json.loads(stack.oneoff(dest, [*cli, "--mode", "dry-run", "--receiver", endpoint],
                                                mounts=mounts, network="host"))
            finally:
                receiver.shutdown()
                thread.join()
        require(result["states"] == {"accepted": 81} and result["attempted"] in (0, 81)
                and len(accepted) == int(result["attempted"] == 81), "loopback receiver did not verify the complete V1 batch")
        return {**result, "receiverRequests": len(accepted), "expectedV1URLs": 81}

    def operate_window(self, stack, dest, args):
        cli = ["--config", "/configuration/lab.yaml"]
        fixture = ["--fixture-at", args.fixture_at] if args.fixture_at else []
        require(not fixture or stack.fixture, "a simulated clock requires the reserved-zone fixture")
        if args.action == "close":
            gateway.revoke(stack)
            current = self.window(stack)
            if current:
                stack.oneoff(dest, ["twins-invalidate", *cli, "--window", current["id"], "--reason", "operator-stop", *fixture])
            require(all(p["ok"] for p in stack.edge_checks(dest, external=True)), "external routes did not close")
            return {"state": "CLOSED", "invalidated": current["id"] if current else None}
        require(re.fullmatch(LABEL, args.window) and len(args.window) <= 80, "invalid window identifier")
        cli.extend(["--window", args.window, *fixture])
        if args.action == "freeze":
            current = self.window(stack, args.window)
            require(current and current["state"] in ("OBSERVING", "CLOSED"), "an observing or frozen window is required")
            now = datetime.fromisoformat(args.fixture_at) if fixture else datetime.now(timezone.utc)
            require(datetime.fromisoformat(current["ends_at"]).replace(tzinfo=timezone.utc) <= now, "freeze is outside the closing interval")
            gateway.revoke(stack)
            return json.loads(stack.oneoff(dest, ["twins-freeze", *cli]))
        if args.action == "window-prepare":
            self.check_window(stack)
            require(not args.fixture_registry or stack.fixture and fixture, "a fixture registry requires a reserved-zone clock")
            if args.offline:
                stack.oneoff(dest, ["twins-import", *cli])
            elif args.fixture_registry:
                with tempfile.TemporaryDirectory(prefix=".registry-", dir=self.root) as tmp:
                    original = safe_path(args.fixture_registry)
                    require(original.is_file() and original.stat().st_size <= 4 << 20, "invalid fixture registry file")
                    feed = Path(tmp) / "feed.json"
                    atomic(feed, original.read_bytes(), 0o400, APP)
                    stack.oneoff(dest, ["twins-import", *cli, "--refresh-registry", "--fixture-registry", "/fixture/feed.json"],
                                 mounts=["-v", f"{feed}:/fixture/feed.json:ro"])
            else:
                require(not stack.fixture, "reserved-zone registry preparation needs the local fixture feed")
                stack.oneoff(dest, ["twins-import", *cli, "--refresh-registry"], network="bridge")
            return self.window(stack, args.window)
        release = json.loads((dest / "published/content/twins-manifest.json").read_text())
        current = self.window(stack, args.window)
        require(current and current["state"] == "LOCAL_PLANNED" and current["manifest_hash"] == release["manifestHash"],
                "a planned window bound to the active manifest is required")
        require(not stack.gate.exists() and str(stack.gate) in (dest / "nginx.conf").read_text(), "a closed host gate is required")
        if args.action == "admit":
            source = safe_path(args.evidence)
            require(source.is_file() and source.stat().st_size <= 65536, "invalid admission evidence")
            with tempfile.TemporaryDirectory(prefix=".admission-", dir=self.root) as tmp:
                reviewed = Path(tmp) / "reviewed.json"
                atomic(reviewed, source.read_bytes(), 0o400, APP)
                return json.loads(stack.oneoff(dest, ["twins-admit", *cli, "--evidence", "/fixture/admission.json"],
                                              mounts=["-v", f"{reviewed}:/fixture/admission.json:ro"]))
        require(not (stack.root / "public-disabled").exists(), "public opening is explicitly disabled")
        require(re.fullmatch(r"[0-9a-f]{64}", args.approval), "supply the reviewed admission SHA-256")
        require(stack.fixture or stack.time_synchronized(), "live opening requires a synchronized host clock")
        stack.ready()
        require(all(p["ok"] for p in stack.edge_checks(dest, external=True)), "external routes must be closed before opening")
        stack.oneoff(dest, ["twins-open", *cli, "--approval", args.approval])
        try:
            stack.open_gate({"window": args.window, "manifest": release["manifestHash"], "endsAt": current["ends_at"]})
            require(all(p["ok"] for p in stack.edge_checks(dest, external=True, public=True)), "one or more external routes failed to open")
            gateway.issue(self, stack, dest, self.window(stack, args.window), args.approval)
        except (OSError, ValueError, KeyError, sqlite3.Error, subprocess.TimeoutExpired):
            gateway.revoke(stack)
            stack.oneoff(dest, ["twins-invalidate", *cli, "--reason", "asymmetric-opening"])
            raise
        return {"state": "OBSERVING", "window": args.window, "manifest": release["manifestHash"]}

    def catch_up(self, stack):
        # Persistent timers cover a powered-off host. Also catch a missed start or
        # a missing timer stamp without launching a second copy under this lock.
        with sqlite3.connect((stack.private / "observation.db").as_uri() + "?mode=ro", uri=True) as db:
            stamp = db.execute("SELECT MAX(occurred_at) FROM audit_events WHERE action='backup_verified' AND outcome='success'").fetchone()[0]
        due = not stamp or (gateway.now() - gateway.utc(stamp)).total_seconds() > 86400
        if due:
            command(["systemctl", "start", "--no-block", "hashcrab-stage05-daily.service"])
        return due

    def monitor(self, stack, dest):
        if stack.gate.exists():
            try:
                gate = json.loads(stack.gate.read_text())
                current = self.window(stack, gate["window"])
                keep = current and current["state"] == "OBSERVING" and current["manifest_hash"] == gate["manifest"] and (
                    datetime.fromisoformat(current["ends_at"]).replace(tzinfo=timezone.utc) > datetime.now(timezone.utc))
            except (OSError, ValueError, KeyError, sqlite3.Error):
                keep = False
            if not keep:
                stack.close_gate()
        ca = safe_path(stack.cfg["TLS_CA_FILE"])
        # The container joins host networking only for the strictly loopback TLS monitor.
        result = json.loads(stack.oneoff(dest, ["monitor", "--config", "/configuration/lab.yaml", "--edge-port", stack.cfg["NGINX_PORT"],
                                                 "--edge-ca", "/configuration/edge-ca.pem"], network="host", check=False,
                                          mounts=["-v", f"{ca}:/configuration/edge-ca.pem:ro"]))
        atomic(self.root / "monitor.json", json.dumps({"checkedAt": datetime.now(timezone.utc).isoformat(), **result}))
        require(result["failed"] == 0, f"monitor detected {result['failed']} failed checks")
        return result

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
            self.backup(stack, self.path(old_version, old.get("edition")))
        if not dest.exists():
            with tempfile.TemporaryDirectory(dir=dest.parent, prefix=".stage-") as stage:
                directory = Path(stage) / "candidate"
                directory.mkdir()
                stack.stage(directory, kit, doc)
                directory.rename(dest)
        else:
            require(json.loads((dest / "deployment.json").read_text()) == doc, "staged version contains a different release")
            staged = json.loads((dest / "published/content/twins-manifest.json").read_text())
            require(staged["publishedAt"] == stack.cfg["PUBLICATION_UTC"] and staged["snapshotVersion"] == stack.cfg["SNAPSHOT"],
                    "cached release uses a different publication date or snapshot")
        stack.bind(dest, doc)
        self.journal("MIGRATING", old_version, doc["version"])
        if old:
            self.check_schema(stack, dest)
            stack.oneoff(dest, ["migrate", "--config", "/configuration/lab.yaml"])
        elif stack.fixture:
            stack.oneoff(dest, ["twins-import", "--config", "/configuration/lab.yaml", "--window", "twins-28d"])
        else:
            stack.oneoff(dest, ["migrate", "--config", "/configuration/lab.yaml"])
        if not old:
            self.backup(stack, dest)
        return {"state": "INSTALLED", **self.switch(stack, dest, doc, images, old)}

    def status(self, stack, logs):
        active = self.state()
        if not active:
            return {"state": "NOT_INSTALLED"}
        dest = self.path(active["version"], active.get("edition"))
        result = {**active, "operation": json.loads(self.operation.read_text())}
        if logs:
            journal = command(["journalctl", "--no-pager", "-o", "json", "-n", "60",
                               *(arg for job in JOBS for arg in ("-u", f"hashcrab-stage05-{job}"))], check=False).stdout.splitlines()
            result["maintenance"] = [{k: v for k, v in item.items() if k in ("PRIORITY", "_SYSTEMD_UNIT", "__REALTIME_TIMESTAMP")}
                                     for line in journal if (item := json.loads(line))]
            return result
        store = stack.private / "observation.db"
        now = datetime.now(timezone.utc)

        def age(value):
            if value is None:
                return None
            parsed = datetime.fromisoformat(value)
            return int((now - parsed.replace(tzinfo=parsed.tzinfo or timezone.utc)).total_seconds())

        with sqlite3.connect(store.as_uri() + "?mode=ro", uri=True) as db:
            result["public"] = gateway.diagnostics(stack, db)
            result["windows"] = db.execute("SELECT state,COUNT(*) FROM twins_windows GROUP BY state").fetchall()
            result["queue"] = db.execute("SELECT state,COUNT(*) FROM twins_index_queue GROUP BY state").fetchall()
            result["events"] = db.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0]
            offset = db.execute("SELECT last_committed_offset FROM ingestion_files WHERE path=? ORDER BY id DESC LIMIT 1",
                                ("/edge/edge.ndjson",)).fetchone()
            result["intake"] = {"lastEventAt": db.execute("SELECT MAX(ingested_at) FROM request_facts").fetchone()[0],
                                "pendingBytes": max(0, (stack.edge / "edge.ndjson").stat().st_size - (offset[0] if offset else 0))}
            result["backupVerifiedAt"] = db.execute("SELECT MAX(occurred_at) FROM audit_events WHERE action='backup_verified' AND outcome='success'").fetchone()[0]
            waiting = db.execute("SELECT MIN(next_attempt) FROM twins_index_queue WHERE state IN ('pending','retry')").fetchone()[0]
        result["intake"]["ageSeconds"] = age(result["intake"]["lastEventAt"])
        result["queueOldestDueAt"] = waiting
        verified_age = age(result["backupVerifiedAt"])
        result["backupVerification"] = {"verifiedAt": result["backupVerifiedAt"], "ageSeconds": verified_age,
                                        "stale": verified_age is None or not 0 <= verified_age <= 87300}
        process_rows = [json.loads(row) for row in stack.compose(dest, ["ps", "--all", "--format", "json"]).stdout.decode().splitlines()]
        result["services"] = [row.get("Service") for row in process_rows if row.get("State") == "running"]
        result["serviceStates"] = {row["Service"]: row["State"] for row in process_rows}
        try:
            result["tls"] = tls_set(stack.cfg)
            result["liveTLS"] = stack.live_tls(result["tls"])
            result["tlsHealthy"] = result["liveTLS"] == result["tls"]
            result["edge"] = stack.edge_checks(dest)
            result["edgeHealthy"] = all(check["ok"] for check in result["edge"])
        except (ValueError, KeyError, OSError, subprocess.TimeoutExpired):
            result.setdefault("tlsHealthy", False)
            result["edgeHealthy"] = False
        result["timers"] = stack.timers()
        result["resources"] = stack.resources()
        result["indexNow"] = self.index_status(stack)
        result["gates"] = {"public": stack.gate.exists(), "mcp": stack.cfg["MCP_ENABLED"], "indexNow": result["indexNow"]["state"].lower()}
        monitor = self.root / "monitor.json"
        result["monitor"] = json.loads(monitor.read_text()) if monitor.exists() else None
        result["databaseBytes"] = store.stat().st_size
        result["backups"] = len(list((stack.private / "backups").glob("hashcrab-*.zip")))
        return result

    def configured_stack(self):
        cfg = dotenv(self.root / ".env", self.template, self.args.fixture)
        active = self.state()
        if (published := active.get("publicationUTC")):
            cfg["PUBLICATION_UTC"] = published
        if (snapshot := active.get("snapshotVersion")):
            cfg["SNAPSHOT"] = snapshot
        return Stack(self.root, cfg, self.args.fixture)

    def run(self):
        args = self.args
        require(os.getuid() == 0, "deployment operations require root")
        if args.action == "prepare":
            return self.prepare()
        if args.action == "update" and args.check:
            with tempfile.TemporaryDirectory() as temp:
                doc = resolved_bundle(args.version, Path(temp))
                return {"state": "CHECKED", **{key: doc[key] for key in ("version", "revision", "images")}}
        if args.action == "doctor":
            return self.configured_stack().doctor(self.state(), manifest(json.loads((KIT / "deployment.json").read_text())))
        if args.action in ("status", "logs"):
            return self.status(self.configured_stack(), args.action == "logs")
        with self.lock():
            stack = self.configured_stack()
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
        dest = self.path(old["version"], old.get("edition"))
        if args.action == "public-disable":
            atomic(stack.root / "public-disabled", b"", 0o600)
            gateway.revoke(stack)
            return {"state": "DISABLED"}
        if args.action == "public-enable":
            self.check_window(stack)
            require(not stack.gate.exists(), "public gate must remain closed")
            (stack.root / "public-disabled").unlink(missing_ok=True)
            return {"state": "CLOSED"}
        if args.action == "confirm-key-check":
            require(re.fullmatch(LABEL, args.window) and re.fullmatch(LABEL, args.request), "invalid identifiers")
            signal = gateway.record(stack, dest, args.window, dict(side="key-check", at=gateway.now().isoformat(), reason=args.request))
            return {"state": signal}
        if args.action == "public-plan":
            return gateway.plan(stack, dest)
        if args.action == "public-report":
            current = self.window(stack)
            require(current, "no observing window")
            source = safe_path(args.input)
            require(source.is_file() and source.stat().st_size < 65536, "invalid public probe file")
            report = json.loads(source.read_text())
            state, reason = gateway.public_probe.outcome(gateway.plan(stack, dest), report)
            signal = gateway.record(stack, dest, current["id"], dict(side="external", at=report["at"], state=state, reason=reason))
            return dict(state=state, reason=reason, signal=signal)
        if args.action == "record-gap":
            require(re.fullmatch(LABEL, args.window) and re.fullmatch(LABEL, args.reason), "invalid incident identifiers")
            signal = gateway.record(stack, dest, args.window, dict(side="incident", start=args.start, at=args.detected,
                                                                     end=args.end, reason=args.reason))
            return dict(state=signal, window=args.window)
        if args.action == "window-reschedule":
            return self.reschedule(stack, dest, old, args.t0)
        if args.action in ("window-prepare", "admit", "open", "close", "freeze"):
            return self.operate_window(stack, dest, args)
        if args.action == "indexnow-status":
            return self.index_status(stack, args.window)
        if args.action in ("indexnow-prepare", "indexnow-test", "indexnow-send", "indexnow-off"):
            return self.operate_index(stack, dest, args)
        if args.action in ("metrics", "external-status", "external-import"):
            require(re.fullmatch(LABEL, args.window) and len(args.window) <= 80, "invalid window identifier")
            common = ["--config", "/configuration/lab.yaml", "--window", args.window]
            if args.action == "metrics":
                return json.loads(stack.oneoff(dest, ["twins-metric", *common]))
            if args.action == "external-status":
                return json.loads(stack.oneoff(dest, ["twins-external-status", *common]))
            source = safe_path(args.input)
            require(source.is_file() and not source.is_symlink() and source.stat().st_size <= 16 << 20, "invalid external snapshot file")
            with tempfile.TemporaryDirectory(prefix=".external-", dir=self.root) as tmp:
                document = Path(tmp) / "external.json"
                atomic(document, source.read_bytes(), 0o400, APP)
                return json.loads(stack.oneoff(dest, ["twins-external-import", *common, "--input", "/fixture/external.json"],
                                              mounts=["-v", f"{document}:/fixture/external.json:ro"]))
        if args.action == "set-mcp":
            self.check_window(stack)
            require((dest / "edge-generation").is_file(), "MCP changes require a current host deployment")
            doc = manifest(json.loads((dest / "deployment.json").read_text()))
            former = stack.cfg["MCP_ENABLED"]

            def configure(value):
                stack.cfg["MCP_ENABLED"] = value
                stack.write_config(dest)
                stack.bind(dest, doc)
                stack.compose(dest, ["up", "-d", "--pull", "never", "--force-recreate", "reader"])
                stack.switch_nginx(dest / "nginx.conf")
                stack.ready()

            try:
                configure(args.enabled)
                atomic(self.root / ".env", encode(stack.cfg), 0o600)
            except (OSError, ValueError, subprocess.TimeoutExpired):
                configure(former)
                raise
            return {"state": "CONFIGURED", "mcp": args.enabled == "true"}
        if args.action == "rollback":
            self.check_window(stack)
            require(old.get("previous"), "no previous release to restore")
            previous = self.path(old["previous"], old.get("previousEdition"))
            doc = manifest(json.loads((previous / "deployment.json").read_text()))
            identity = stack.images(doc)
            self.backup(stack, dest)
            self.check_schema(stack, previous)
            return {"state": "ROLLED_BACK", **self.switch(stack, previous, doc, identity, old, old.get("previousEdition"))}
        if args.action == "backup":
            return self.backup(stack, dest)
        if args.action == "set-offload":
            prior = stack.offload_enabled()
            enabled = args.enabled == "true"
            marker = self.root / "offload-enabled"
            if enabled and not prior:
                atomic(marker, b"", 0o600)
            elif not enabled and prior:
                marker.unlink()
            return {"state": "CONFIGURED", "offloadEnabled": enabled, "backupLimit": None if enabled else 7}
        if args.action in ("verify-backup", "restore"):
            require(re.fullmatch(r"[A-Za-z0-9._-]+\.zip", args.archive), "backup basename required")
            if args.action == "verify-backup":
                return {"state": "VERIFIED_BACKUP", "verified": stack.verify_backup(dest, args.archive)}
            require(re.fullmatch(LABEL, args.name), "clean restore name required")
            name = f"restore-{args.name}.db"
            verified = stack.restore_backup(dest, args.archive, name)
            return {"state": "VERIFIED_RESTORE", "target": name, "verified": verified}
        if args.action == "tls-reload":
            current = tls_set(stack.cfg)
            stack.nginx_test()
            command(["systemctl", "reload", "nginx"])
            stack.wait_tls(current)
            return {"state": "RELOADED", "tls": current}
        require(args.action == "_job", "unknown operation")
        if args.job == "public":
            result = gateway.run(self, stack, dest)
            result["resources"] = stack.sample_resources()
            if not stack.fixture:
                result["backupDue"] = self.catch_up(stack)
            return result
        if args.job == "monitor":
            return self.monitor(stack, dest)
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
        stack.prune_backups()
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
    for action in ("doctor", "install", "status", "logs", "rollback", "backup", "tls-reload", "indexnow-off", "indexnow-prepare"):
        sub.add_parser(action)
    sub.add_parser("indexnow-status").add_argument("--window")
    sub.add_parser("window-reschedule").add_argument("--t0", required=True)
    for action in ("indexnow-test", "indexnow-send", "metrics", "external-status", "external-import"):
        operation = sub.add_parser(action)
        operation.add_argument("--window", required=True)
        if action == "indexnow-send":
            operation.add_argument("--approved-manifest", required=True)
            operation.add_argument("--confirm-send", action="store_true", required=True)
        if action == "external-import":
            operation.add_argument("--input", required=True)
    for action in ("window-prepare", "admit", "open", "close", "freeze"):
        window = sub.add_parser(action)
        if action != "close":
            window.add_argument("--window", required=True)
        window.add_argument("--fixture-at", help=argparse.SUPPRESS)
        if action == "window-prepare":
            registry = window.add_mutually_exclusive_group()
            registry.add_argument("--fixture-registry", help=argparse.SUPPRESS)
            registry.add_argument("--offline", action="store_true", help="plan with the local registry and no network access")
        if action == "admit":
            window.add_argument("--evidence", required=True)
        if action == "open":
            window.add_argument("--approval", required=True)
    sub.add_parser("set-mcp").add_argument("--enabled", choices=("true", "false"), required=True)
    sub.add_parser("set-offload").add_argument("--enabled", choices=("true", "false"), required=True)
    upd = sub.add_parser("update")
    upd.add_argument("--check", action="store_true")
    upd.add_argument("--version", default="latest")
    upd.add_argument("--fixture-bundle", type=Path, help=argparse.SUPPRESS)
    restore = sub.add_parser("restore")
    restore.add_argument("--archive", required=True)
    restore.add_argument("--name", required=True)
    sub.add_parser("verify-backup").add_argument("--archive", required=True)
    confirmation = sub.add_parser("confirm-key-check")
    confirmation.add_argument("--window", required=True)
    confirmation.add_argument("--request", required=True)
    sub.add_parser("public-disable")
    sub.add_parser("public-enable")
    sub.add_parser("public-plan")
    sub.add_parser("public-report").add_argument("--input", required=True)
    gap = sub.add_parser("record-gap")
    for name in ("window", "start", "detected", "end", "reason"):
        gap.add_argument("--" + name, required=True)
    sub.add_parser("_job").add_argument("job", choices=JOBS)
    args = parser.parse_args()
    try:
        print(json.dumps(Install(args).run()))
    except MaintenanceFailure as error:
        print(f"hashcrab-deploy: {error}", file=sys.stderr)
        return 1
    except (KeyError, OSError, ValueError, subprocess.TimeoutExpired, sqlite3.Error) as error:
        if type(error) is ValueError:
            print(f"hashcrab-deploy: {error}", file=sys.stderr)
        else:
            print(f"hashcrab-deploy: {type(error).__name__}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
