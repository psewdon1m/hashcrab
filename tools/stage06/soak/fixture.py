"""Loopback HTTPS and the v0.0.7 fixture configuration checks."""

import http.client
from http.cookies import SimpleCookie
import json
import math
from pathlib import Path
import re
import socket
import subprocess
import time
from urllib.parse import urlencode

from plan import ROLES, SITES, ZONE, require


def command(*args, **kwargs):
    return subprocess.run([str(arg) for arg in args], capture_output=True,
                          text=True, check=True, timeout=90, **kwargs).stdout


class LocalHTTPS(http.client.HTTPSConnection):
    def __init__(self, host, port, context):
        require(host in {role + "." + ZONE for role in ROLES}, "unknown fixture host")
        super().__init__(host, port=port, context=context, timeout=3)
        self._create_connection = lambda address, *_: socket.create_connection(("127.0.0.1", address[1]), timeout=3)


def request(host, port, context, route, *, method="GET", body=None, headers=None):
    start = time.monotonic()
    connection = LocalHTTPS(host, port, context)
    try:
        connection.request(method, route, body=body, headers=headers or {})
        response = connection.getresponse()
        status = response.status
        cookie = response.getheader("Set-Cookie")
        while response.read(65536):
            pass
    except (OSError, http.client.HTTPException):
        # A completed transport failure never authorizes another request.
        status, cookie = 0, None
    finally:
        connection.close()
    return status, max(1, math.ceil((time.monotonic() - start) * 1000)), cookie


def certificates(work):
    root = work / "tls"
    root.mkdir(mode=0o700)
    ca = root / "ca.pem"
    ca_key = root / "ca.key"
    command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "4",
            "-subj", "/CN=HashCrab synthetic fixture", "-keyout", ca_key, "-out", ca)
    for role in ROLES:
        host = role + "." + ZONE
        live = root / "live" / host
        archive = root / "archive" / host
        live.mkdir(parents=True)
        archive.mkdir(parents=True)
        extensions = archive / "extensions.conf"
        extensions.write_text("subjectAltName=DNS:" + host + "\nextendedKeyUsage=serverAuth\n")
        csr = archive / "request.csr"
        key = archive / "privkey1.pem"
        cert = archive / "fullchain1.pem"
        command("openssl", "req", "-new", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=" + host,
                "-keyout", key, "-out", csr)
        command("openssl", "x509", "-req", "-in", csr, "-days", "3", "-CA", ca, "-CAkey",
                ca_key, "-CAcreateserial", "-extfile", extensions, "-out", cert)
        (live / "fullchain.pem").symlink_to(cert)
        (live / "privkey.pem").symlink_to(key)
    return root / "live", ca


def nginx_configuration(work, dest, tls_port):
    fragment = (dest / "nginx.conf").read_text()
    require(not re.search(r"(?m)^\s*include\s", fragment), "generated fragment contains an include")
    pattern = rf"(?m)^(\s*listen |[ \t]*server \{{ listen ){tls_port}( ssl\b)"
    fragment, replaced = re.subn(pattern, rf"\g<1>127.0.0.1:{tls_port}\2", fragment)
    listeners = re.findall(r"\blisten\s+([^;\n]+);", fragment)
    require(replaced == len(ROLES) == len(listeners) and
            all(value == f"127.0.0.1:{tls_port} ssl" for value in listeners),
            "cannot prove all synthetic TLS listeners bind only loopback")
    configuration = work / "nginx.conf"
    configuration.write_text(
        f"pid {work}/nginx.pid;\nerror_log {work}/nginx.log;\nuser www-data;\n"
        "worker_processes 1;\nevents {}\nhttp {\naccess_log off;\n" +
        "".join(f"{name}_temp_path {work}/{name};\n"
                for name in ("client_body", "proxy", "fastcgi", "uwsgi", "scgi")) +
        fragment + "\n}\n"
    )
    return configuration


def routes(dest):
    manifest = json.loads((dest / "published/content/twins-manifest.json").read_text())
    pages = manifest["pages"]
    result = {
        role: sorted(item["path"] for item in pages
                     if item["host"] == role + "." + ZONE and item["kind"] == "article")
        for role in SITES
    }
    require(all(len(value) == 72 for value in result.values()) and
            result["climate-a"] == result["climate-b"], "unexpected article inventory or mismatch between twins")
    article_ids = {item["pageId"] for item in pages
                   if item["host"] == "climate-a." + ZONE and item["kind"] == "article"}
    result["v1-machine"] = sorted(item["path"] for item in manifest["routes"]
                                  if item["host"] == "climate-a." + ZONE
                                  and item["representation"] == "markdown" and item.get("pageId") in article_ids)
    require(len(result["v1-machine"]) == 72, "unexpected V1 Markdown inventory")
    result["mcp"] = ["/mcp"]
    result["api"] = ["/api/control/v1/overview"]
    return result


def account_login(context, port, password):
    host = "api." + ZONE
    code, _, cookie = request(host, port, context, "/login", method="POST",
                              body=urlencode({"username": "readonly", "password": password}),
                              headers={"Content-Type": "application/x-www-form-urlencoded"})
    require(code == 303 and cookie, "synthetic ReadOnly login failed")
    jar = SimpleCookie(cookie)
    require(len(jar) == 1, "unexpected session cookie")
    name, value = next(iter(jar.items()))
    return f"{name}={value.coded_value}"


def compose_config(work, dest, project, document, control_port):
    override = work / "compose.override.yaml"
    override.write_text('services:\n  app:\n    restart: "no"\n  reader:\n    restart: "no"\n')
    compose = ("docker", "compose", "-p", project, "--env-file", dest / "compose.env",
               "-f", dest / "kit/compose.yaml", "-f", override)
    resolved = json.loads(command(*compose, "config", "--format", "json"))
    services = resolved["services"]
    require(set(services) == {"app", "reader"}, "unexpected synthetic Compose roles")
    app, reader = services["app"], services["reader"]
    require(len(app.get("ports", ())) == 1 and app["ports"][0]["host_ip"] == "127.0.0.1" and
            int(app["ports"][0]["published"]) == control_port, "app is not bound to its loopback port")
    require(not reader.get("ports") and reader.get("network_mode") == "none" and
            not reader.get("secrets"), "reader role can reach the network or secrets")
    for name, service in services.items():
        require(service["image"] == document["images"][name] and service["read_only"] and
                service.get("restart") == "no", "unexpected synthetic role image or restrictions")
        require(all(volume["type"] == "bind" and Path(volume["source"]).resolve().is_relative_to(work)
                    for volume in service.get("volumes", [])), "a synthetic service mounts a path outside the fixture")
    for value in resolved.get("secrets", {}).values():
        require(Path(value["file"]).resolve().is_relative_to(work), "unexpected external secret bind")
    return compose
