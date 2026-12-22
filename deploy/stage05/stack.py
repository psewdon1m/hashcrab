"""Host Nginx, immutable containers and persistent storage bindings."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import ssl
import time

from host import NGINX, MARK, atomic, command, encode, output, parse, ROLES, tls_set
from release_contract import manifest, require, semver

APP = 61123
READER = 61124
JOBS = {"intake": "60s", "daily": "1d", "monitor": "120s"}


def docker(args, **kwargs):
    return command(["docker", *args], **kwargs)


def available(port):
    with socket.socket() as sock:
        try:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("127.0.0.1", int(port)))
        except OSError:
            return False
        return True


def release_path(root, version, edition=None):
    semver(version)
    normal = root / "releases" / version
    if edition is None:
        return normal
    require(re.fullmatch(r"publication-[0-9]{8}T[0-9]{6}Z", edition), "invalid publication edition")
    return normal / "editions" / edition


class Stack:
    def __init__(self, root, cfg, fixture):
        self.root = root
        self.cfg = cfg
        self.fixture = fixture
        self.private = root / "private"
        self.secrets = root / "role-secrets"
        self.empty = root / "empty-mount"
        self.edge = root / "edge"
        self.socket_dir = root / "reader-socket"
        self.launcher = root / "deploy.sh"
        self.gate = Path("/run/hashcrab-stage05/public")
        self.index_directory = root / "indexnow"
        self.index_public = self.index_directory / "ownership.txt"
        self.serving_directory = None

    def docker_paths(self, dest, operation, kind, content, private):
        data = private or self.private
        pub = dest / "published"
        if content:
            pub = pub / "content"
        inputs = dest / 'kit/inputs'
        storage = []
        if operation not in ("generate", "preflight", "twins-nginx"):
            storage.extend(["-v", f"{data}:/private"])
            backups = (self.private / "backups") if operation in ("backup", "restore", "monitor") else self.empty
            archives = (self.private / "archives") if operation == "retention" else self.empty
            storage.extend(["-v", f"{backups}:/private/backups:{'rw' if operation == 'backup' else 'ro'}",
                            "-v", f"{archives}:/private/archives:{'rw' if operation == 'retention' else 'ro'}"])
        return ["-v", f"{dest / 'lab.yaml'}:/configuration/lab.yaml:ro",
                "-v", f"{inputs / 'twin-plan.json'}:/inputs/twin-plan.json:ro",
                *(["-v", f"{inputs / 'editorial'}:/inputs/editorial:ro"] if operation == "generate" else []),
                *storage,
                *(["-v", f"{self.edge}:/edge:ro"] if operation in ("ingest", "monitor", "retention") else []),
                "-v", f"{pub}:/published:{'ro' if content else 'rw'}",
                *([] if kind is None else ["--env", "HASHCRAB_SECRETS_FILE=/run/secrets/hashcrab",
                   "-v", f"{self.secrets / (kind + '.env')}:/run/secrets/hashcrab:ro"])]

    def oneoff(self, dest, args, *, kind=None, content=True, private=None, network="none", mounts=(), check=True):
        doc = manifest(json.loads((dest / "deployment.json").read_text()))
        return docker(["run", "--rm", "--pull", "never", "--network", network, "--read-only", "--cap-drop", "ALL",
                       "--security-opt", "no-new-privileges", "--memory", "384m", "--pids-limit", "80",
                       "--tmpfs", "/tmp:size=16m", *self.docker_paths(dest, args[0], kind, content, private),
                       *mounts, doc["images"]["app"], *args], timeout=300, check=check).stdout.decode()

    def compose(self, dest, args, **kwargs):
        if args[0] == "up":
            self.legacy_mounts(dest)
        return docker(["compose", "--env-file", dest / "compose.env", "-f", dest / "kit/compose.yaml", *args], **kwargs)

    def images(self, doc, pull=False):
        result = {}
        for role, ref in doc["images"].items():
            if pull:
                docker(["pull", "--platform", "linux/amd64", ref], timeout=360)
            value = json.loads(docker(["image", "inspect", ref]).stdout)[0]
            cfg = value["Config"]
            labels = cfg["Labels"]
            uid = APP if role == "app" else READER
            require(ref in value["RepoDigests"] and value["Os"] == "linux" and value["Architecture"] == "amd64"
                    and cfg["User"] == f"{uid}:{uid}" and
                    all(labels.get("org.opencontainers.image." + key) == doc[key]
                        for key in ("source", "revision", "version")), f"{role} image identity mismatch")
            result[role] = value["Id"]
        return result

    def setup_volumes(self):
        for folder, mode, uid, gid in ((self.private, 0o700, APP, APP), (self.secrets, 0o700, 0, 0),
                                       (self.empty, 0o555, 0, 0), (self.edge, 0o750, 0, APP),
                                       (self.socket_dir, 0o755, READER, READER),
                                       (self.private / "backups", 0o700, APP, APP),
                                       (self.private / "archives", 0o700, APP, APP)):
            folder.mkdir(exist_ok=True)
            require(folder.resolve() == folder, "runtime paths must not be symbolic links")
            os.chown(folder, uid, gid)
            folder.chmod(mode)
        for filename in ("edge.ndjson", "twins-operations.ndjson"):
            path = self.edge / filename
            if not path.exists():
                atomic(path, b"", 0o640)
                os.chown(path, 0, APP)
            require(path.is_file() and not path.is_symlink(), "invalid edge journal path")
        from host import PANEL, SECRETS
        require(not any(self.empty.iterdir()), "the role storage boundary must remain empty")
        for purpose, fields in (("panel", PANEL), ("observer", SECRETS)):
            atomic(self.secrets / f"{purpose}.env", encode({k: self.cfg[k] for k in fields}), 0o400, APP)
            (self.private / f"{purpose}.env").unlink(missing_ok=True)

    def stage(self, temp, kit, doc):
        shutil.copytree(kit, temp / "kit", ignore=shutil.ignore_patterns("deployment.json", "__pycache__"))
        atomic(temp / "deployment.json", json.dumps(doc))
        atomic(temp / "kit/deployment.json", json.dumps(doc))
        cfg = self.cfg
        self.write_config(temp)
        binary = kit / "hashcrab"
        roles = json.loads(output([binary, "hosts", "--config", temp / "lab.yaml", "--json"]))
        require({r["host"]: r["role"] for r in roles} == {name + "." + cfg["ZONE"]: role for name, role in ROLES.items()},
                "configured host roles differ from the deployment profile")
        (temp / "published").mkdir()
        os.chown(temp / "published", APP, APP)
        self.oneoff(temp, ["generate", "--config", "/configuration/lab.yaml", "--out", "/published/content"], content=False)
        self.oneoff(temp, ["preflight", "--config", "/configuration/lab.yaml"])
        public = temp / "published/content"
        public.chmod(0o755)
        for item in public.rglob("*"):
            require(not item.is_symlink(), "published inventory contains a link")
            item.chmod(0o755 if item.is_dir() else 0o644)

    def write_config(self, directory):
        cfg = self.cfg
        kit = directory / "kit"
        binary = kit / "hashcrab"
        yaml = output([binary, "twins-configure", "--config", kit / "inputs/lab.yaml", "--zone", cfg["ZONE"],
                       "--published", cfg["PUBLICATION_UTC"], "--snapshot", cfg["SNAPSHOT"], "--epoch", cfg["KEY_EPOCH"],
                       "--previous-epoch", cfg["PREVIOUS_KEY_EPOCH"], "--control-port", cfg["CONTROL_PORT"],
                       "--mcp=" + cfg["MCP_ENABLED"]])
        atomic(directory / "lab.yaml", yaml)

    def bind(self, directory, doc):
        cfg = self.cfg
        env = dict(APP_IMAGE=doc["images"]["app"], READER_IMAGE=doc["images"]["reader"], CONTROL_PORT=cfg["CONTROL_PORT"],
                   APP_CONFIG=directory / "lab.yaml", RELEASE_INPUTS=directory / "kit/inputs",
                   READER_PLAN=directory / "kit/inputs/twin-plan.json",
                   PUBLISHED=directory / "published/content", PRIVATE=self.private, EDGE_LOGS=self.edge,
                   EMPTY_MOUNT=self.empty, PANEL_SECRETS=self.secrets / "panel.env", READER_SOCKET_DIR=self.socket_dir)
        atomic(directory / "compose.env", encode(env), 0o600)
        self.render_nginx(directory)
        self.compose(directory, ["config", "--quiet"])

    def index_key(self):
        durable = self.index_directory / "key"
        if not durable.exists():
            return None
        require(self.index_directory.resolve() == self.index_directory and durable.is_file() and not durable.is_symlink()
                and durable.stat().st_uid == 0 and durable.stat().st_mode & 0o777 == 0o600,
                "unsafe IndexNow key storage")
        key = durable.read_text().strip()
        require(re.fullmatch(r"[a-f0-9]{48}", key), "invalid installed IndexNow key")
        return key

    def render_nginx(self, directory):
        cfg = self.cfg
        generation = secrets.token_hex(16)
        index_args, mounts = [], []
        if self.index_public.exists():
            key = self.index_key()
            require(key and not self.index_public.is_symlink() and self.index_public.read_text() == key,
                    "invalid IndexNow ownership file")
            index_args = ["--index-key-file", "/configuration/indexnow-key", "--index-key-mount", self.index_public]
            mounts = ["-v", f"{self.index_public}:/configuration/indexnow-key:ro"]
        fragment = self.oneoff(directory, ["twins-nginx", "--config", "/configuration/lab.yaml",
                               "--document-root", directory / "published/content", "--certificate-dir", cfg["TLS_ROOT"],
                               "--reader-socket", self.socket_dir / "reader.sock", "--port", cfg["NGINX_PORT"],
                               "--raw-log", self.edge / "edge.ndjson", "--ops-log", self.edge / "twins-operations.ndjson",
                               "--public-gate", self.gate, "--edge-generation", generation, "--http-include", *index_args], mounts=mounts)
        atomic(directory / "nginx.conf", fragment)
        atomic(directory / "edge-generation", generation)

    def nginx_test(self):
        result = command(["nginx", "-t"], check=False)
        require(result.returncode == 0 and b"conflicting server name" not in result.stderr,
                "Nginx refused the effective configuration")

    def nginx_check_conflicts(self, active):
        text = output(["nginx", "-T"])
        if not active:
            require(not NGINX.exists(), "another installation already owns the HashCrab Nginx include")
        owned_hosts = {role + "." + self.cfg["ZONE"] for role in ROLES}
        source = ""
        for line in text.splitlines():
            if line.startswith("# configuration file "):
                source = line.removeprefix("# configuration file ").removesuffix(":")
            tokens = line.strip().rstrip(";").split()
            if source != str(NGINX) and tokens[:1] == ["server_name"]:
                require(owned_hosts.isdisjoint(tokens[1:]), "a requested name is configured by another Nginx owner")

    def check_ports(self, active):
        control = self.cfg["CONTROL_PORT"]
        current = ""
        if active:
            installed = release_path(self.root, active["version"], active.get("edition"))
            current = self.compose(installed, ["port", "app", "8080"], check=False).stdout.decode().strip()
        require(current == "127.0.0.1:" + control or available(control), "control port is already occupied")
        nginx_running = command(["systemctl", "is-active", "--quiet", "nginx"], check=False).returncode == 0
        tls_port = self.cfg["NGINX_PORT"]
        listeners = output(["ss", "-H", "-ltnp", "sport", "=", ":" + tls_port]).splitlines()
        if listeners:
            require(nginx_running, "TLS port is already occupied by another service")
            master = output(["systemctl", "show", "-p", "MainPID", "--value", "nginx"]).strip()
            require(master.isdecimal() and master != "0" and all(
                re.search(rf'\("nginx",pid={master}(?:,|\))', listener) for listener in listeners),
                "TLS port is already occupied outside the host Nginx")
        return nginx_running

    def switch_nginx(self, fragment):
        require(not NGINX.is_symlink() and (not NGINX.exists() or NGINX.read_bytes().startswith(MARK)),
                "refusing to overwrite an unowned Nginx include")
        self.close_gate()
        if fragment is None:
            NGINX.unlink(missing_ok=True)
        else:
            atomic(NGINX, MARK + fragment.read_bytes())
        self.nginx_test()
        if command(["systemctl", "is-active", "--quiet", "nginx"], check=False).returncode == 0:
            command(["systemctl", "reload", "nginx"])
        elif fragment is not None:
            command(["systemctl", "enable", "--now", "nginx"])
        self.serving_directory = fragment.parent if fragment is not None else None

    def close_gate(self):
        require(self.gate.parent.resolve() == self.gate.parent, "unsafe host gate directory")
        self.gate.unlink(missing_ok=True)

    def open_gate(self, receipt):
        self.gate.parent.mkdir(mode=0o755, exist_ok=True)
        require(self.gate.parent.resolve() == self.gate.parent and self.gate.parent.stat().st_uid == 0
                and self.gate.parent.stat().st_mode & 0o022 == 0, "unsafe host gate directory")
        atomic(self.gate, json.dumps(receipt), 0o644)

    def legacy_mounts(self, directory):
        envfile = directory / "compose.env"
        env = parse(envfile.read_text())
        if "READER_PLAN" in env:
            return
        inputs = directory / "reader-inputs"
        inputs.mkdir(exist_ok=True)
        require(inputs.resolve() == inputs, "unsafe compatibility inputs directory")
        atomic(inputs / "twin-plan.json", (directory / "kit/inputs/twin-plan.json").read_bytes())
        env.update(RELEASE_INPUTS=inputs, PANEL_SECRETS=self.secrets / "panel.env")
        atomic(envfile, encode(env), 0o600)

    def rotate(self):
        from datetime import datetime, timezone
        stamp = datetime.now(timezone.utc).strftime("%Y%m%d%H%M%S%f")
        paths = [self.edge / n for n in ("edge.ndjson", "twins-operations.ndjson")]
        for path in paths:
            require(path.is_file() and not path.is_symlink(), "unsafe active log path")
            path.rename(path.with_name(path.name + "." + stamp))
            atomic(path, b"", 0o640)
            os.chown(path, 0, APP)
        command(["nginx", "-s", "reopen"])
    def prune(self):
        import re
        import sqlite3
        cutoff = time.time() - 7 * 86400
        source = self.private / "observation.db"
        with sqlite3.connect(source.as_uri() + "?mode=ro", uri=True) as db:
            for path in self.edge.iterdir():
                if not re.fullmatch(r"(edge|twins-operations)\.ndjson\.[0-9]{20}", path.name):
                    continue
                require(path.is_file() and not path.is_symlink(), "unsafe rotated journal")
                info = path.stat()
                if info.st_mtime >= cutoff:
                    continue
                if path.name.startswith("edge.") and info.st_size:
                    saved = db.execute("SELECT last_committed_offset FROM ingestion_files WHERE path=? ORDER BY id DESC LIMIT 1",
                                       ("/edge/" + path.name,)).fetchone()
                    require(saved == (info.st_size,), "old journal has uncommitted bytes, preserving it")
                path.unlink()

    def tls_request(self, host, path, context, *, external=False, mcp=False):
        port = int(self.cfg["NGINX_PORT"])
        connection = http.client.HTTPSConnection(host, port, timeout=3, context=context)
        source = "127.0.0.2" if external else "127.0.0.1"
        connection._create_connection = lambda address, timeout, _: socket.create_connection(("127.0.0.1", address[1]), timeout, (source, 0))
        try:
            headers = {"User-Agent": "HashCrabMonitor/1.0"}
            body = None
            if mcp:
                version = "2026-07-28"
                headers.update({"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
                                "Mcp-Method": "server/discover", "MCP-Protocol-Version": version})
                body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "server/discover",
                                   "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": version}}})
            connection.request("POST" if mcp else "GET", path, body, headers)
            response = connection.getresponse()
            return response.status, response.read(8 << 20)
        finally:
            connection.close()

    def edge_checks(self, directory, *, external=False, public=False):
        release = json.loads((directory / "published/content/twins-manifest.json").read_text())
        context = ssl.create_default_context(cafile=self.cfg["TLS_CA_FILE"])
        expected = {(r["host"], r["path"]): release["files"][r["file"]] for r in release["routes"]}
        probes = []
        key = self.index_key()
        for host in release["hosts"]:
            name, role = host["host"], host["role"]
            visible = not external or public and role in ("public", "agent")
            uri = {"control": "/healthz", "agent": "/.well-known/c4c.json"}.get(role, "/")
            status = 200 if visible else 404
            probes.append((name, uri, status, expected[name, uri] if visible and role != "control" else None, False))
            if role == "control" and visible:
                probes.append((name, "/api/control/v1/twins", 401, None, False))
            if role == "agent":
                uri = "/capabilities.json"
                probes.append((name, uri, status, expected[name, uri] if visible else None, False))
                for uri in ("/", "/mcp", "/api/control/v1/twins", "/catalog.json"):
                    probes.append((name, uri, 404, None, False))
            if key and (role != "control" or external or self.index_public.is_file()):
                served = host.get("variant") == "v1" and self.index_public.is_file() and self.gate.exists() and visible
                probes.append((name, "/" + key + ".txt", 200 if served else 404,
                               hashlib.sha256(key.encode()).hexdigest() if served else None, False))
            if host.get("variant"):
                article = release["pairs"][0]["path"]
                probes.append((name, article, status, expected[name, article] if visible else None, False))
                v1 = host["variant"] == "v1"
                mcp = visible and v1 and self.cfg["MCP_ENABLED"] == "true"
                probes.append((name, "/mcp", 200 if mcp else 404, None, mcp))
                for uri in ("/llms.txt", "/sitemap.xml"):
                    probes.append((name, uri, 200 if visible and v1 else 404, expected[name, uri] if visible and v1 else None, False))
                if not v1:
                    probes.append((name, "/api/public/v1/search", 404, None, False))

        def check(probe):
            name, uri, expected_status, digest, mcp = probe
            actual = None
            ok = False
            try:
                actual, body = self.tls_request(name, uri, context, external=external, mcp=mcp)
                ok = actual == expected_status and (digest is None or hashlib.sha256(body).hexdigest() == digest)
                if ok and mcp:
                    result = json.loads(body)
                    ok = result.get("id") == 1 and result.get("result", {}).get("resultType") == "complete"
                if ok and uri == "/healthz" and expected_status == 200:
                    ok = json.loads(body).get("status") == "UP"
            except (OSError, http.client.HTTPException, ValueError, AttributeError):
                ok = False
            return {"host": name, "path": "/indexnow-key" if key and uri == "/" + key + ".txt" else uri,
                    "expected": expected_status, "status": actual, "ok": ok}

        with ThreadPoolExecutor(max_workers=8) as executor:
            return list(executor.map(check, probes))

    def ready(self):
        directory = self.serving_directory
        if directory is None:
            state = json.loads((self.root / "active.json").read_text())
            directory = release_path(self.root, state["version"], state.get("edition"))
        deadline = time.monotonic() + (15 if self.fixture else 90)
        marker = directory / "edge-generation"
        context = ssl.create_default_context(cafile=self.cfg["TLS_CA_FILE"])
        if marker.exists():
            names = [name + "." + self.cfg["ZONE"] for name in ROLES]
            target = (200, marker.read_bytes())

            def seen(host):
                try:
                    return self.tls_request(host, "/__hashcrab_ready", context) == target
                except (OSError, http.client.HTTPException):
                    return False

            with ThreadPoolExecutor(max_workers=len(names)) as executor:
                while not all(executor.map(seen, names)):
                    require(time.monotonic() < deadline, "Nginx did not activate the expected HTTPS generation")
                    time.sleep(0.25)
        failures = ["startup deadline"]
        while time.monotonic() < deadline:
            failures = [f"{p['host']}{p['path']}" for p in self.edge_checks(directory) if not p["ok"]]
            if not failures:
                return
            time.sleep(1)
        raise ValueError("HTTPS routes did not become ready: " + ", ".join(failures))

    def live_tls(self, hosts):
        context = ssl.create_default_context(cafile=self.cfg["TLS_CA_FILE"])
        port = int(self.cfg["NGINX_PORT"])

        def check(host):
            try:
                with socket.create_connection(("127.0.0.1", port), timeout=2) as connection:
                    with context.wrap_socket(connection, server_hostname=host) as secure:
                        return host, hashlib.sha256(secure.getpeercert(binary_form=True)).hexdigest()
            except OSError:
                return host, None

        with ThreadPoolExecutor(max_workers=len(ROLES)) as executor:
            return dict(executor.map(check, hosts))

    def wait_tls(self, expected):
        deadline = time.monotonic() + 30
        last = []
        while time.monotonic() < deadline:
            actual = self.live_tls(expected)
            last = [host for host, fingerprint in expected.items() if actual[host] != fingerprint]
            if not last:
                return
            time.sleep(0.5)
        raise ValueError("Nginx has not applied the verified certificate for " + ", ".join(last))

    def check_running(self, directory, ids):
        for role, target in ids.items():
            container = self.compose(directory, ["ps", "-q", role]).stdout.decode().strip()
            actual = output(["docker", "inspect", "-f", "{{.Image}}", container]).strip()
            require(actual == target, f"running {role} does not match the verified image")

    def install_jobs(self, directory):
        self.check_legacy_jobs()
        kit = directory / "kit" if "READER_PLAN" in parse((directory / "compose.env").read_text()) else Path(__file__).resolve().parent
        launcher = f'#!/bin/sh\nexec "{kit / "deploy.sh"}" --root "{self.root}" '
        if self.fixture:
            launcher += "--fixture "
        atomic(self.launcher, launcher + '"$@"\n', 0o755)
        for job, interval in JOBS.items():
            unit = Path("/etc/systemd/system") / f"hashcrab-stage05-{job}.service"
            timer = unit.with_suffix(".timer")
            marker = "# Managed by HashCrab stage 5\n"
            for p in (unit, timer):
                require(not p.is_symlink() and (not p.exists() or p.read_text().startswith(marker)),
                        "a periodic job already has another owner")
            atomic(unit, marker + f"[Unit]\nAfter=docker.service network-online.target\n[Service]\nType=oneshot\nExecStart={self.launcher} _job {job}\n")
            # Start the first interval when the timer is enabled, even on a host with long uptime.
            atomic(timer, marker + f"[Timer]\nOnActiveSec={interval}\nOnUnitActiveSec={interval}\n[Install]\nWantedBy=timers.target\n")
        command(["systemctl", "daemon-reload"])
        command(["systemctl", "enable", "--now", *(f"hashcrab-stage05-{job}.timer" for job in JOBS)])

    def timers(self):
        statuses = {}
        for job in JOBS:
            unit = f"hashcrab-stage05-{job}"
            properties = ["LoadState", "ActiveState", "UnitFileState", "LastTriggerUSec", "NextElapseUSecMonotonic"]
            timer = command(["systemctl", "show", unit + ".timer", *("--property=" + p for p in properties)], check=False)
            service = command(["systemctl", "show", unit + ".service", "--property=Result"], check=False)
            values = {}
            for line in (timer.stdout + service.stdout).decode().splitlines():
                key, separator, value = line.partition("=")
                if separator:
                    values[key] = value
            statuses[job] = values
        return statuses

    def resources(self):
        disk = shutil.disk_usage(self.root)
        memory = {fields[0][:-1]: int(fields[1]) for line in Path("/proc/meminfo").read_text().splitlines()
                  if (fields := line.split()) and fields[0] in ("MemTotal:", "MemAvailable:", "SwapTotal:")}
        backups = sum(p.stat().st_size for p in (self.private / "backups").glob("hashcrab-*.zip") if not p.is_symlink())
        journal = sum(p.stat().st_size for p in self.edge.glob("*.ndjson*") if not p.is_symlink())
        return {"diskFreeBytes": disk.free, "diskTotalBytes": disk.total, "diskWarn": disk.free < max(disk.total / 5, 4 * 1024**3),
                "memoryKiB": memory, "memoryWarn": memory["MemAvailable"] < 256 * 1024,
                "backupBytes": backups, "journalBytes": journal, "rawRotationDays": 7, "backupLimit": 7}

    def time_synchronized(self):
        return command(["timedatectl", "show", "--property=NTPSynchronized", "--value"], check=False).stdout.strip() == b"yes"

    def check_legacy_jobs(self):
        for job in JOBS:
            legacy = f"hashcrab-twins-{job}.timer"
            state = command(["systemctl", "show", "--property=ActiveState", "--property=UnitFileState", legacy], check=False)
            require(not {b"ActiveState=active", b"ActiveState=activating", b"UnitFileState=enabled", b"UnitFileState=enabled-runtime"}
                    .intersection(state.stdout.splitlines()), f"another profile owns the {job} schedule")

    def doctor(self, active, doc=None):
        import platform
        import datetime
        os_release = platform.freedesktop_os_release()
        require(os.getuid() == 0 and platform.machine() == "x86_64" and os_release.get("ID") == "ubuntu"
                and os_release.get("VERSION_ID") == "24.04", "Ubuntu 24.04 amd64 with root access required")
        command(["systemctl", "show", "--property=SystemState"])
        self.check_legacy_jobs()
        tls = tls_set(self.cfg)
        engine = output(["docker", "version", "--format", "{{.Server.Version}}"]).strip()
        compose = output(["docker", "compose", "version", "--short"]).strip()
        require(int(engine.split(".")[0]) >= 28 and compose.lstrip("v").startswith("2."),
                "Docker Engine 28+ and Compose v2 required")
        resources = self.resources()
        free = resources["diskFreeBytes"]
        require(free >= 4 * 1024**3, "at least 4 GiB free required for package, backup and rollback")
        mem = resources["memoryKiB"]
        require(mem["MemTotal"] >= 1700 * 1024, "at least 1700 MiB of host RAM required")
        nginx_running = self.check_ports(active)
        self.nginx_check_conflicts(active)
        if doc:
            for ref in doc["images"].values():
                docker(["manifest", "inspect", ref])
        renewal = {name: command(["systemctl", "is-enabled", name], check=False).stdout.decode().strip()
                   for name in ("certbot.timer", "snap.certbot.renew.timer")}
        return {"state": "READY", "tls": tls, "docker": engine, "compose": compose, "nginxActive": nginx_running,
                "freeBytes": free, "utc": datetime.datetime.now(datetime.timezone.utc).isoformat(), **mem,
                "clockSynchronized": self.time_synchronized(), "renewalTimers": renewal,
                "registryImages": doc["images"] if doc else {}, "liveTLS": self.live_tls(tls) if active else {},
                "renewalHook": f"{self.launcher} tls-reload", "resources": resources}
