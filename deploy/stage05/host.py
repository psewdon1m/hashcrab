"""Primitives for planning an isolated HashCrab host installation."""
import base64
from datetime import datetime
import hashlib
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile

from release_contract import require

ROLES = {"web": "public", "models": "public", "climate-a": "public", "climate-b": "public",
         "agent-web": "agent", "agent-models": "agent", "api": "control"}
SECRETS = ("HASHCRAB_ENCRYPTION_KEY", "HASHCRAB_FINGERPRINT_KEY", "HASHCRAB_PREVIOUS_FINGERPRINT_KEY")
PANEL = ("HASHCRAB_SESSION_KEY", "HASHCRAB_OWNER_PASSWORD_HASH", "HASHCRAB_READONLY_PASSWORD_HASH")
LABEL = r"[A-Za-z0-9][A-Za-z0-9._-]{0,95}"
NGINX = Path("/etc/nginx/conf.d/hashcrab-stage05.conf")
MARK = b"# Managed by HashCrab stage 5\n"


def command(args, *, data=None, check=True, timeout=150):
    result = subprocess.run([str(x) for x in args], input=data, capture_output=True, timeout=timeout)
    if check and result.returncode:
        raise ValueError(f"{Path(args[0]).name} {args[1] if len(args)>1 else ''} failed with code {result.returncode}")
    return result


def output(args, **kwargs):
    return command(args, **kwargs).stdout.decode()


def atomic(path, body, mode=0o644, uid=0):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        tmp = Path(stream.name)
        try:
            os.fchmod(stream.fileno(), mode)
            os.fchown(stream.fileno(), uid, uid)
            stream.write(body if isinstance(body, bytes) else body.encode())
            stream.flush()
            os.fsync(stream.fileno())
            stream.close()
            tmp.replace(path)
            fd = os.open(path.parent, os.O_DIRECTORY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        finally:
            tmp.unlink(missing_ok=True)


def safe_path(value):
    path = Path(value)
    require(re.fullmatch(r"/[A-Za-z0-9_./-]+", str(value)) and str(path) == str(value) and
            ".." not in path.parts, "invalid absolute host path")
    return path


def parse(text):
    values = {}
    for line in text.splitlines():
        if not line or line.startswith("#"):
            continue
        key, separator, value = line.partition("=")
        require(separator and re.fullmatch(r"[A-Z][A-Z0-9_]+", key) and key not in values and
                all(ord(ch) >= 32 for ch in value), "invalid dotenv syntax")
        values[key] = value
    return values


def encode(values):
    return "".join(f"{key}={value}\n" for key, value in values.items())


def tls_set(settings):
    root = safe_path(settings["TLS_ROOT"])
    archive = root.parent / "archive"
    result = {}
    for short in ROLES:
        host = short + "." + settings["ZONE"]
        cert, key = (root / host / filename for filename in ("fullchain.pem", "privkey.pem"))
        for file in (cert, key):
            require(file.is_symlink() and file.resolve(strict=True).is_relative_to(archive.resolve() / host),
                    f"invalid live/archive linkage for {host}")
            info = file.stat()
            require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and not info.st_mode & 0o022,
                    f"unsafe certificate file for {host}")
        require(not key.stat().st_mode & 0o007, f"overly broad private key permissions for {host}")
        command(["openssl", "verify", "-purpose", "sslserver", "-verify_hostname", host,
                 "-CAfile", settings["TLS_CA_FILE"], "-untrusted", cert, cert])
        command(["openssl", "x509", "-checkend", "86400", "-noout", "-in", cert])
        left = command(["openssl", "x509", "-pubkey", "-noout", "-in", cert]).stdout
        right = command(["openssl", "pkey", "-passin", "pass:", "-pubout", "-in", key]).stdout
        require(left == right, f"certificate and private key mismatch for {host}")
        der = command(["openssl", "x509", "-outform", "der", "-in", cert]).stdout
        result[host] = hashlib.sha256(der).hexdigest()
    require(len(set(result.values())) == len(ROLES), "expected one distinct certificate for each name")
    return result


def dotenv(path, template, fixture, validate=True):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and stat.S_IMODE(info.st_mode) == 0o600 and info.st_uid == 0,
            ".env must be root-owned, regular and mode 0600")
    cfg = parse(path.read_text())
    if not validate:
        return cfg
    require(set(cfg) == set(template), "missing or unknown .env fields")
    require(re.fullmatch(r"(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,61}", cfg["ZONE"])
            and cfg["ZONE"].endswith((".test", ".invalid", ".example")) == fixture, "zone is invalid for this mode")
    require(cfg["PUBLICATION_UTC"].endswith("Z") and (fixture or cfg["PUBLICATION_UTC"] != "2027-01-15T00:00:00Z"),
            "set a reviewed publication time in UTC")
    datetime.fromisoformat(cfg["PUBLICATION_UTC"])
    require(all(re.fullmatch(LABEL, cfg[k]) for k in ("SNAPSHOT", "KEY_EPOCH")), "invalid snapshot or epoch")
    for name in (*SECRETS, PANEL[0]):
        if name == SECRETS[2] and not cfg[name]:
            require(not cfg["PREVIOUS_KEY_EPOCH"], "previous key and epoch must be supplied together")
            continue
        require(len(base64.b64decode(cfg[name], validate=True)) == 32, f"invalid {name}")
    if cfg[SECRETS[2]]:
        require(re.fullmatch(LABEL, cfg["PREVIOUS_KEY_EPOCH"]) and cfg["PREVIOUS_KEY_EPOCH"] != cfg["KEY_EPOCH"],
                "previous epoch must differ from current epoch")
    for name in PANEL[1:]:
        require(re.fullmatch(r"\$2[aby]\$1[0-6]\$[./0-9A-Za-z]{53}", cfg[name]), "invalid account hash")
    require(cfg[PANEL[1]] != cfg[PANEL[2]], "account hashes must differ")
    require(re.fullmatch(r"[0-9a-f]{64}", cfg["HASHCRAB_INTERNAL_TOKEN"]), "invalid internal token")
    require(cfg["MCP_ENABLED"] in ("true", "false") and cfg["INDEXNOW_MODE"] == "off", "invalid delivery gates")
    ports = [cfg[k] for k in ("NGINX_PORT", "CONTROL_PORT")]
    require(all(p.isdecimal() and 1 <= int(p) <= 65535 for p in ports) and ports[0] != ports[1], "invalid or duplicate port")
    safe_path(cfg["TLS_ROOT"])
    safe_path(cfg["TLS_CA_FILE"])
    return cfg
