#!/usr/bin/env python3
"""Manual entry point. The default mode only calculates the approved schedule."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import ssl
import subprocess
import sys
import tempfile
import threading
import time

from backend import Backend
from checkpoint import Journal, atomic_json, canonical, digest, storage_anchor, utc
from finalization import finalize
from fixture import account_login, certificates, command, compose_config, nginx_configuration, request, routes
from operations import OperationError, diagnostics_sink
from plan import MIX, ROLES, ZONE, ValidationError, plan_summary, read_plan, require
from runner import run

HERE = Path(__file__).resolve().parent
GATE = Path("/run/hashcrab-stage05/public")
RUNTIME = ("soak.py", "plan.py", "checkpoint.py", "runner.py", "operations.py",
           "finalization.py", "fixture.py", "backend.py")
KIT = ("deployment.json", "host.py", "stack.py", "release_contract.py", "deploy.py", "deploy.sh", "hashcrab",
       ".env.example", "compose.yaml", "inputs/lab.yaml", "inputs/twin-plan.json")
MONITOR = {"User-Agent": "HashCrabMonitor/1.0"}


def identity_digest(directory, names):
    return hashlib.sha256(canonical({name: digest(directory / name) for name in names})).hexdigest()


def gate_guard():
    require(not GATE.exists() and not GATE.is_symlink(), "production gate is open")


def approved(args, plan):
    require(args.plan_sha256 and args.manifest_sha256 and args.kit and args.work,
            "manual mode requires work, kit, plan checksum and manifest checksum")
    require(plan.get("approved") is True and digest(args.plan) == args.plan_sha256,
            "approved plan and exact plan checksum required")
    require(digest(args.kit / "deployment.json") == args.manifest_sha256, "approved manifest checksum required")
    require(all(port is not None and 1024 < port <= 65535 for port in (args.tls_port, args.control_port))
            and args.tls_port != args.control_port, "two distinct loopback service ports required")


@contextmanager
def run_lock():
    import fcntl
    fd = os.open("/run/lock/hashcrab-stage06-soak.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    try:
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValidationError("another soak operation owns the lock") from None
        yield
    finally:
        os.close(fd)


class Fixture:
    def __init__(self, args, work, project, kit):
        sys.path.insert(0, str(kit))
        from host import atomic, dotenv, encode, parse, tls_set
        from release_contract import manifest
        from stack import Stack

        self.atomic, self.dotenv, self.encode, self.tls_set = atomic, dotenv, encode, tls_set
        self.Stack = Stack
        self.root, self.work, self.kit = work / "stack", work, kit
        self.template = parse((kit / ".env.example").read_text())
        self.doc = manifest(json.loads((kit / "deployment.json").read_text()))
        self.dest = self.root / "releases" / self.doc["version"]
        self.project, self.https, self.control = project, args.tls_port, args.control_port
        self.gate = work / "test-public-gate-absent"

    def assert_closed(self):
        gate_guard()
        require(not self.gate.exists() and not self.gate.is_symlink(), "synthetic public gate exists")
        for label in ("com.docker.compose.project", "hashcrab.soak.project"):
            require(not command("docker", "ps", "-aq", "--filter", f"label={label}={self.project}").strip(),
                    "fixture containers are still present")
        for port in (self.https, self.control):
            require(not command("ss", "-H", "-ltn", f"sport = :{port}").strip(), "fixture port is occupied")

    def open_storage(self):
        require(self.root.resolve(strict=True) == self.root, "unsafe fixture root")
        config = self.dotenv(self.root / ".env", self.template, True)
        require(config["ZONE"] == ZONE and config["INDEXNOW_MODE"] == "off" and config["MCP_ENABLED"] == "true" and
                config["CONTROL_PORT"] == str(self.control) and config["NGINX_PORT"] == str(self.https),
                "fixture role settings differ from the approved run")
        for key in ("TLS_ROOT", "TLS_CA_FILE"):
            path = Path(config[key])
            require(path.resolve() == path and path.is_relative_to(self.work), "fixture TLS escapes its workspace")
        self.config = config
        self.stack = self.Stack(self.root, config, True)
        self.stack.gate = self.gate
        self.stack.serving_directory = self.dest

    def prepare(self, password):
        certificate_root, ca = certificates(self.work)
        with tempfile.TemporaryFile() as owner_input, tempfile.TemporaryFile() as readonly_input:
            for stream, value in ((owner_input, secrets.token_urlsafe(24)), (readonly_input, password)):
                stream.write((value + "\n").encode())
                stream.seek(0)
            command(self.kit / "deploy.sh", "--root", self.root, "--fixture", "prepare", "--zone", ZONE,
                    "--published", utc().split(".")[0].replace("+00:00", "") + "Z",
                    "--snapshot", "editorial-twins.v1", "--tls-root", certificate_root, "--tls-ca", ca,
                    "--nginx-port", self.https, "--control-port", self.control,
                    "--owner-fd", owner_input.fileno(), "--readonly-fd", readonly_input.fileno(),
                    pass_fds=(owner_input.fileno(), readonly_input.fileno()))
        self.open_storage()
        self.stack.images(self.doc)
        self.stack.setup_volumes()
        self.dest.mkdir(parents=True)
        self.stack.stage(self.dest, self.kit, self.doc)
        self.stack.bind(self.dest, self.doc)
        self.stack.legacy_mounts(self.dest)
        self.stack.oneoff(self.dest, ["twins-import", "--config", "/configuration/lab.yaml", "--window", "synthetic-soak"])
        verified = json.loads(self.stack.oneoff(self.dest, ["preflight", "--config", "/configuration/lab.yaml"]))
        require((verified["identicalBodies"], verified["identicalArticles"]) == (81, 72), "paired bodies differ")

    def fingerprint(self):
        files = ("deployment.json", "lab.yaml", "compose.env", "nginx.conf", "kit/compose.yaml",
                 "published/content/twins-manifest.json", "kit/inputs/twin-plan.json")
        require(all((self.dest / path).resolve() == self.dest / path for path in files), "unsafe publication paths")
        filtered = {key: value for key, value in self.config.items() if key != "HASHCRAB_READONLY_PASSWORD_HASH"}
        live = Path(self.config["TLS_ROOT"])
        certificates = {role: digest(live / (role + "." + ZONE) / "fullchain.pem") for role in ROLES}
        certificates["ca"] = digest(Path(self.config["TLS_CA_FILE"]))
        return {"releaseFiles": identity_digest(self.dest, files),
                "configuration": hashlib.sha256(canonical(filtered)).hexdigest(),
                "certificates": certificates}

    def rotate_fixture_reader_password(self, password):
        self.config["HASHCRAB_READONLY_PASSWORD_HASH"] = command(
            self.kit / "hashcrab", "hash-password", input=password).strip()
        self.atomic(self.root / ".env", self.encode(self.config), 0o600)
        self.open_storage()
        self.stack.setup_volumes()

    @contextmanager
    def serve(self):
        gate_guard()
        self.tls_set(self.config)
        output = command("docker", "ps", "--format", '{{.Label "com.docker.compose.project"}}')
        require(not any(line.startswith("hcsoak") for line in output.splitlines()), "another soak is already active")
        images = self.stack.images(self.doc)
        config = nginx_configuration(self.work, self.dest, self.https)
        nginx = ("nginx", "-p", str(self.work) + "/", "-c", config)
        command(*nginx, "-t")
        self.stack.legacy_mounts(self.dest)
        compose = compose_config(self.work, self.dest, self.project, self.doc, self.control)
        proxy = None
        raw = self.stack.edge / "edge.ndjson"
        baseline = raw.stat().st_size

        def inspect_roles(previous=None):
            found = {}
            for role in ("app", "reader"):
                value = command(*compose, "ps", "-q", role).strip()
                require(bool(value), "fixture role is missing")
                info = json.loads(command("docker", "inspect", value))[0]
                require(info["Image"] == images[role] and info["State"]["Running"] and
                        not info["State"]["OOMKilled"] and info["RestartCount"] == 0,
                        "fixture role changed or exhausted memory")
                found[role] = value
            require(previous is None or previous == found, "fixture container was replaced")
            return found

        try:
            command(*compose, "up", "-d", "--pull", "never")
            proxy = subprocess.Popen([str(value) for value in (*nginx, "-g", "daemon off;")],
                                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            context = ssl.create_default_context(cafile=self.config["TLS_CA_FILE"])
            for _ in range(20):
                if request("api." + ZONE, self.https, context, "/healthz", headers=MONITOR)[0] == 200:
                    break
                require(proxy.poll() is None, "isolated nginx stopped")
                time.sleep(.5)
            else:
                raise ValueError("fixture API not ready")
            for role in ROLES:
                path = "/healthz" if role == "api" else "/.well-known/c4c.json" if role.startswith("agent-") else "/"
                require(request(role + "." + ZONE, self.https, context, path, headers=MONITOR)[0] == 200,
                        "fixture role not ready")
            require(raw.stat().st_size == baseline, "readiness modified the measurement stream")
            require(request("api." + ZONE, self.https, context, "/api/control/v1/overview")[0] == 401,
                    "fixture API allowed anonymous access")
            identities = inspect_roles()
            yield context, lambda: inspect_roles(identities)
        finally:
            try:
                if proxy is not None and proxy.poll() is None:
                    proxy.send_signal(signal.SIGQUIT)
                    try:
                        proxy.wait(timeout=8)
                    except subprocess.TimeoutExpired:
                        proxy.kill()
                        proxy.wait()
            finally:
                command(*compose, "down", "--timeout", "5")


def client(context, port, catalog, password):
    cookie_lock = threading.Lock()
    cookie = None
    renew_at = 0

    def send(role, number, probe):
        nonlocal cookie, renew_at
        gate_guard()
        host = "climate-a" if role in ("mcp", "v1-machine") else role
        route = "/" if probe else catalog[role][(number // len(MIX)) % len(catalog[role])]
        options = {"headers": MONITOR} if probe else {}
        if role == "api":
            with cookie_lock:
                if cookie is None or time.monotonic() >= renew_at:
                    cookie = account_login(context, port, password)
                    renew_at = time.monotonic() + 1800
                options["headers"] = {"Cookie": cookie}
        elif role == "mcp":
            version = "2026-07-28"
            options = {
                "method": "POST",
                "body": json.dumps({"jsonrpc": "2.0", "id": 1, "method": "ping",
                                    "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": version}}}),
                "headers": {"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
                            "MCP-Protocol-Version": version, "Mcp-Method": "ping"},
            }
        return request(host + "." + ZONE, port, context, route, **options)[:2]
    return send


def resource_guard(work, plan, *, check_memory):
    gate_guard()
    disk = shutil.disk_usage(work)
    if disk.free <= max(plan["minimumFreeGiB"] * 1024**3, disk.total * plan["minimumFreePercent"] / 100):
        return "disk_below_reserve"
    if check_memory:
        available = next(int(line.split()[1]) for line in Path("/proc/meminfo").read_text().splitlines()
                         if line.startswith("MemAvailable:"))
        if available < plan["minimumAvailableMemoryMiB"] * 1024:
            return "memory_below_reserve"
    return None


def execute(args, plan, ordinary):
    approved(args, plan)
    require(sys.platform == "linux" and os.geteuid() == 0, "live modes require a Linux fixture operator")
    work, kit = args.work, args.kit.resolve(strict=True)
    require(work.is_absolute() and work.resolve() == work and re.fullmatch(r"[/a-zA-Z0-9._-]+", str(work)),
            "absolute, nonsymlink fixture workspace required")
    require(not work.is_relative_to(kit) and not kit.is_relative_to(work), "fixture and release kit must be separate")
    gate_guard()
    stopping = threading.Event()
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, lambda *_: stopping.set())
    with run_lock():
        os.umask(0o022)
        if args.run:
            work.mkdir(mode=0o711)
            (work / "docker").mkdir(mode=0o700)
            project = "hcsoak" + secrets.token_hex(8)
            atomic_json(work / "run.json", {"project": project})
        else:
            require(work.stat().st_uid == 0, "fixture workspace is not owned by root")
            project = json.loads((work / "run.json").read_text())["project"]
        require(re.fullmatch(r"hcsoak[a-f0-9]{16}", project), "invalid isolated project identity")
        for key in tuple(os.environ):
            if key.startswith(("COMPOSE_", "DOCKER_")):
                del os.environ[key]
        os.environ.update(COMPOSE_PROJECT_NAME=project, DOCKER_HOST="unix:///var/run/docker.sock",
                          DOCKER_CONFIG=str(work / "docker"), PYTHONDONTWRITEBYTECODE="1")
        sys.dont_write_bytecode = True
        identity = {"project": project, "work": str(work), "plan": args.plan_sha256,
                    "tool": identity_digest(HERE, RUNTIME), "bundle": identity_digest(kit, KIT),
                    "manifest": args.manifest_sha256, "ports": [args.tls_port, args.control_port]}
        journal = Journal(work, plan, ordinary, identity, create=args.run)
        fixture = Fixture(args, work, project, kit)
        fixture.assert_closed()
        password = secrets.token_urlsafe(24)
        if args.run:
            require(resource_guard(work, plan, check_memory=True) is None, "insufficient fixture reserves")
            fixture.prepare(password)
            journal.append("fixture", fixture.fingerprint())
        else:
            fixture.open_storage()
            require(fixture.fingerprint() == journal.state.fixture, "fixture publication or configuration changed")
            if args.resume:
                journal.validate_resume(storage_anchor(work))
                fixture.rotate_fixture_reader_password(password)
            else:
                require(journal.state.phase in ("LOAD_COMPLETE", "CLOSED"), "no completed traffic to finalize")
        backend = Backend(fixture.stack, work, fixture.dest, kit, fixture.doc["images"]["app"], project, plan,
                          diagnostics_sink(work / "operations.jsonl"), gate_guard)
        if not args.finalize:
            require(command("timedatectl", "show", "--property=NTPSynchronized", "--value").strip() == "yes",
                    "host time is not synchronized")
            catalog = routes(fixture.dest)
            with fixture.serve() as (context, check_roles), \
                    ThreadPoolExecutor(max_workers=32) as traffic, ThreadPoolExecutor(max_workers=1) as observer:
                def sample():
                    check_roles()
                    return backend.sample()
                reason = run(journal, traffic, observer, client(context, args.tls_port, catalog, password),
                             backend.drain, lambda **kw: resource_guard(work, plan, **kw), sample, stopping.is_set)
            fixture.assert_closed()
            if journal.state.phase == "RUNNING":
                journal.pause(reason or "operator_stop", backend.anchor())
                return 130
        if journal.state.phase == "LOAD_COMPLETE":
            journal.append("closed", {"anchor": backend.anchor()})
            journal.publish_status()
        return 0 if finalize(journal, backend)["testPassed"] else 1


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--run", action="store_true")
    modes.add_argument("--resume", action="store_true")
    modes.add_argument("--finalize", action="store_true")
    parser.add_argument("--plan", type=Path, default=HERE / "plan.json")
    parser.add_argument("--plan-sha256")
    parser.add_argument("--manifest-sha256")
    parser.add_argument("--kit", type=Path)
    parser.add_argument("--work", type=Path)
    parser.add_argument("--tls-port", type=int)
    parser.add_argument("--control-port", type=int)
    args = parser.parse_args(argv)
    plan, ordinary = read_plan(args.plan)
    if not (args.run or args.resume or args.finalize):
        print(json.dumps(plan_summary(plan, ordinary), indent=2))
        return 0
    return execute(args, plan, ordinary)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OperationError, ValidationError) as error:
        sys.exit(str(error))
    except (ValueError, OSError, KeyError, subprocess.SubprocessError) as error:
        # Runtime command stderr and paths are intentionally outside this channel.
        sys.exit(type(error).__name__)
