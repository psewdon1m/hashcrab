"""Host Nginx, immutable containers and persistent storage bindings."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import socket
import ssl
import time

from host import NGINX, MARK, atomic, command, encode, output, ROLES, tls_set
from release_contract import manifest, require

APP = 61123
READER = 61124


def docker(args, **kwargs):
    return command(["docker", *args], **kwargs)


def available(port):
    with socket.socket() as sock:
        try:
            sock.bind(("127.0.0.1", int(port)))
        except OSError:
            return False
        return True


class Stack:
    def __init__(self, root, cfg, fixture):
        self.root = root
        self.cfg = cfg
        self.fixture = fixture
        self.private = root / "private"
        self.edge = root / "edge"
        self.socket_dir = root / "reader-socket"
        self.launcher = root / "deploy.sh"

    def docker_paths(self, dest, kind, content, private):
        data = private or self.private
        pub = dest / "published"
        if content:
            pub = pub / "content"
        return ["-v", f"{dest / 'lab.yaml'}:/configuration/lab.yaml:ro",
                "-v", f"{dest / 'kit/inputs'}:/inputs:ro",
                "-v", f"{data}:/private",
                "-v", f"{self.edge}:/edge:ro",
                "-v", f"{pub}:/published:{'ro' if content else 'rw'}",
                *([] if kind is None else ["--env", "HASHCRAB_SECRETS_FILE=/run/secrets/hashcrab",
                   "-v", f"{self.private / (kind + '.env')}:/run/secrets/hashcrab:ro"])]

    def oneoff(self, dest, args, *, kind=None, content=True, private=None, network="none"):
        doc = manifest(json.loads((dest / "deployment.json").read_text()))
        return docker(["run", "--rm", "--pull", "never", "--network", network, "--read-only", "--cap-drop", "ALL",
                       "--security-opt", "no-new-privileges", "--memory", "384m", "--pids-limit", "80",
                       "--tmpfs", "/tmp:size=16m", *self.docker_paths(dest, kind, content, private),
                       doc["images"]["app"], *args], timeout=300).stdout.decode()

    def compose(self, dest, args, **kwargs):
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
        for folder, mode, uid, gid in ((self.private, 0o700, APP, APP), (self.edge, 0o750, 0, APP),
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
        for purpose, fields in (("panel", PANEL), ("observer", (*SECRETS, "HASHCRAB_INTERNAL_TOKEN"))):
            atomic(self.private / f"{purpose}.env", encode({k: self.cfg[k] for k in fields}), 0o400, APP)

    def stage(self, temp, kit, doc):
        shutil.copytree(kit, temp / "kit", ignore=shutil.ignore_patterns("deployment.json", "__pycache__"))
        atomic(temp / "deployment.json", json.dumps(doc))
        atomic(temp / "kit/deployment.json", json.dumps(doc))
        cfg = self.cfg
        binary = kit / "hashcrab"
        yaml = output([binary, "twins-configure", "--config", kit / "inputs/lab.yaml", "--zone", cfg["ZONE"],
                       "--published", cfg["PUBLICATION_UTC"], "--snapshot", cfg["SNAPSHOT"], "--epoch", cfg["KEY_EPOCH"],
                       "--previous-epoch", cfg["PREVIOUS_KEY_EPOCH"], "--control-port", cfg["CONTROL_PORT"],
                       "--mcp=" + cfg["MCP_ENABLED"]])
        atomic(temp / "lab.yaml", yaml)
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

    def bind(self, directory, doc):
        cfg = self.cfg
        env = dict(APP_IMAGE=doc["images"]["app"], READER_IMAGE=doc["images"]["reader"], CONTROL_PORT=cfg["CONTROL_PORT"],
                   APP_CONFIG=directory / "lab.yaml", RELEASE_INPUTS=directory / "kit/inputs",
                   PUBLISHED=directory / "published/content", PRIVATE=self.private, EDGE_LOGS=self.edge,
                   PANEL_SECRETS=self.private / "panel.env", READER_SOCKET_DIR=self.socket_dir)
        atomic(directory / "compose.env", encode(env), 0o600)
        fragment = self.oneoff(directory, ["twins-nginx", "--config", "/configuration/lab.yaml",
                               "--document-root", directory / "published/content", "--certificate-dir", cfg["TLS_ROOT"],
                               "--reader-socket", self.socket_dir / "reader.sock", "--port", cfg["NGINX_PORT"],
                               "--raw-log", self.edge / "edge.ndjson", "--ops-log", self.edge / "twins-operations.ndjson",
                               "--http-include"])
        atomic(directory / "nginx.conf", fragment)
        self.compose(directory, ["config", "--quiet"])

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
            installed = self.root / "releases" / active["version"]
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
        if fragment is None:
            NGINX.unlink(missing_ok=True)
        else:
            atomic(NGINX, MARK + fragment.read_bytes())
        self.nginx_test()
        if command(["systemctl", "is-active", "--quiet", "nginx"], check=False).returncode == 0:
            command(["systemctl", "reload", "nginx"])
        elif fragment is not None:
            command(["systemctl", "enable", "--now", "nginx"])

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

    def probe(self, host, path, *, fail=True):
        port = self.cfg["NGINX_PORT"]
        head = ["curl", "--noproxy", "*", "--silent", "--max-time", "3", "--cacert", self.cfg["TLS_CA_FILE"],
                "--resolve", f"{host}:{port}:127.0.0.1"]
        return command([*head, "--fail" if fail else "--show-error", f"https://{host}:{port}{path}"], check=fail).stdout

    def ready(self):
        port = self.cfg["NGINX_PORT"]
        domain = self.cfg["ZONE"]
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            panel = self.probe("api." + domain, "/healthz", fail=False)
            reader = command(["curl", "--unix-socket", self.socket_dir / "reader.sock", "--max-time", "2",
                              "-s", "-o", "/dev/null", "-w", "%{http_code}", f"http://climate-a.{domain}/mcp"], check=False)
            try:
                if json.loads(panel).get("status") == "UP" and reader.returncode == 0 and reader.stdout == (
                        b"405" if self.cfg["MCP_ENABLED"] == "true" else b"404"):
                    return
            except (ValueError, AttributeError):
                pass
            time.sleep(1)
        raise ValueError(f"HTTPS panel or isolated reader did not become ready on port {port}")

    def wait_tls(self, expected):
        context = ssl.create_default_context(cafile=self.cfg["TLS_CA_FILE"])
        deadline = time.monotonic() + 30
        last = []
        while time.monotonic() < deadline:
            last = []
            for host, fingerprint in expected.items():
                try:
                    address = ("127.0.0.1", int(self.cfg["NGINX_PORT"]))
                    with socket.create_connection(address, timeout=2) as connection:
                        with context.wrap_socket(connection, server_hostname=host) as secure:
                            if hashlib.sha256(secure.getpeercert(binary_form=True)).hexdigest() != fingerprint:
                                last.append(host)
                except OSError:
                    last.append(host)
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
        launcher = f'#!/bin/sh\nexec "{directory / "kit/deploy.sh"}" --root "{self.root}" '
        if self.fixture:
            launcher += "--fixture "
        atomic(self.launcher, launcher + '"$@"\n', 0o755)
        for job, interval in (("intake", "60s"), ("daily", "1d")):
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
        command(["systemctl", "enable", "--now", "hashcrab-stage05-intake.timer", "hashcrab-stage05-daily.timer"])

    def doctor(self, active, doc=None):
        import platform
        import datetime
        os_release = platform.freedesktop_os_release()
        require(os.getuid() == 0 and platform.machine() == "x86_64" and os_release.get("ID") == "ubuntu"
                and os_release.get("VERSION_ID") == "24.04", "Ubuntu 24.04 amd64 with root access required")
        command(["systemctl", "show", "--property=SystemState"])
        tls = tls_set(self.cfg)
        engine = output(["docker", "version", "--format", "{{.Server.Version}}"]).strip()
        compose = output(["docker", "compose", "version", "--short"]).strip()
        require(int(engine.split(".")[0]) >= 28 and compose.lstrip("v").startswith("2."),
                "Docker Engine 28+ and Compose v2 required")
        free = shutil.disk_usage(self.root).free
        require(free >= 4 * 1024**3, "at least 4 GiB free required for package, backup and rollback")
        mem = {line.split(":", 1)[0]: int(line.split()[1]) for line in Path("/proc/meminfo").read_text().splitlines()
               if line.startswith(("MemTotal:", "SwapTotal:"))}
        require(mem["MemTotal"] >= 1700 * 1024, "at least 1700 MiB of host RAM required")
        nginx_running = self.check_ports(active)
        self.nginx_check_conflicts(active)
        if doc:
            for ref in doc["images"].values():
                docker(["manifest", "inspect", ref])
        return {"state": "READY", "tls": tls, "docker": engine, "compose": compose, "nginxActive": nginx_running,
                "freeBytes": free, "utc": datetime.datetime.now(datetime.timezone.utc).isoformat(), **mem}
