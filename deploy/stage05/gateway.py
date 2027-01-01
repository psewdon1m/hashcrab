"""The launcher holds the installation lock throughout every gateway transition."""
from datetime import datetime, timezone
from hashlib import sha256
import json
import os
from pathlib import Path
import sqlite3
import ssl
import subprocess
import tempfile

from host import MARK, NGINX, atomic
from release_contract import manifest, require
from stack import APP
import public_probe


def boot_id():
    return Path("/proc/sys/kernel/random/boot_id").read_text().strip()


def boot_time():
    started = next(line.split()[1] for line in Path("/proc/stat").read_text().splitlines() if line.startswith("btime "))
    return datetime.fromtimestamp(int(started), timezone.utc)


def now():
    return datetime.now(timezone.utc)


def utc(value):
    stamp = datetime.fromisoformat(value)
    return stamp.replace(tzinfo=stamp.tzinfo or timezone.utc)


def receipt(stack):
    return stack.root / "public-approval.json"


def revoke(stack):
    receipt(stack).unlink(missing_ok=True)
    stack.close_gate()


def plan(stack, dest):
    content = json.loads((dest / "published/content/twins-manifest.json").read_text())
    return public_probe.plan(content, stack.cfg["NGINX_PORT"])


def binding(install, stack, dest, window, gate):
    doc = manifest(json.loads((dest / "deployment.json").read_text()))
    active = install.state()
    require(all(active[k] == doc[k] for k in ("version", "revision", "images")), "release_mismatch")
    require(window["state"] == "OBSERVING" and gate["window"] == window["id"]
            and gate["manifest"] == window["manifest_hash"] == plan(stack, dest)["manifest"]
            and gate["endsAt"] == window["ends_at"], "window_mismatch")
    require(window["admission_mode"] == ("local" if stack.fixture else "live")
            and len(window["admission_sha256"] or "") == 64
            and utc(window["starts_at"]) <= utc(window["opened_at"]) < utc(window["ends_at"])
            and 0 <= (utc(window["opened_at"]) - utc(window["admitted_at"])).total_seconds() <= 86400,
            "admission_mismatch")
    require(stack.cfg["MCP_ENABLED"] == "true" and NGINX.read_bytes() == MARK + (dest / "nginx.conf").read_bytes(),
            "edge_mismatch")
    return dict(gate=gate, version=active["version"], revision=active["revision"], edition=active.get("edition"),
                admission=window["admission_sha256"], registry=window["registry_hash"],
                opened=window["opened_at"], config=sha256(NGINX.read_bytes()).hexdigest())


def issue(install, stack, dest, window, approval):
    gate = json.loads(stack.gate.read_text())
    proof = binding(install, stack, dest, window, gate)
    require(proof["admission"] == approval, "approval_mismatch")
    atomic(receipt(stack), json.dumps(dict(proof=proof, boot=boot_id(), lastConfirmed=now().isoformat())), 0o600)


def record(stack, dest, id, sample):
    with tempfile.TemporaryDirectory(dir=stack.root, prefix=".probe-") as temp:
        source = Path(temp) / "probe.json"
        atomic(source, json.dumps(sample), 0o400, APP)
        result = json.loads(stack.oneoff(dest, ["twins-probe", "--window", id, "--config", "/configuration/lab.yaml",
                                              "--input", "/probe.json"], mounts=["-v", f"{source}:/probe.json:ro"]))
    return result["signal"]


def reconcile(install, stack, dest, window):
    require(window, "no_observing_window")
    require(receipt(stack).is_file() and not receipt(stack).is_symlink(), "no_approved_open")
    stat = receipt(stack).stat()
    require(stat.st_uid == 0 and stat.st_mode & 0o077 == 0, "unsafe_approval")
    saved = json.loads(receipt(stack).read_text())
    proof = saved["proof"]
    require(proof == binding(install, stack, dest, window, proof["gate"]), "approval_mismatch")
    require(stack.fixture or stack.time_synchronized(), "clock_unsynchronized")
    require(utc(window["opened_at"]) <= now() < utc(window["ends_at"]), "outside_window")
    require(not (stack.root / "public-disabled").exists(), "operator_disabled")
    if stack.gate.exists():
        require(not stack.gate.is_symlink() and json.loads(stack.gate.read_text()) == proof["gate"]
                and saved["boot"] == boot_id(), "gate_mismatch")
        return "open"
    require(saved["boot"] != boot_id(), "closed_on_current_boot")
    doc = manifest(json.loads((dest / "deployment.json").read_text()))
    stack.check_running(dest, stack.images(doc))
    stack.verify_isolation(dest)
    stack.ready()
    require(all(p["ok"] for p in stack.edge_checks(dest, external=True)), "closed_boundary_failed")
    started = now()
    require(started < utc(window["ends_at"]), "expired_during_recovery")
    stack.open_gate(proof["gate"])
    require(all(p["ok"] for p in stack.edge_checks(dest, external=True, public=True)), "public_boundary_failed")
    require(now() < utc(window["ends_at"]), "expired_during_recovery")
    end = now()
    start = max(boot_time(), utc(window["opened_at"]))
    record(stack, dest, window["id"], dict(side="recovery", start=min(start, started).isoformat(),
                                          at=started.isoformat(), end=end.isoformat(), reason="boot_gate_absent"))
    saved.update(boot=boot_id(), lastConfirmed=end.isoformat())
    atomic(receipt(stack), json.dumps(saved), 0o600)
    return "recovered"


def run(install, stack, dest):
    window = None
    status = {"checkedAt": now().isoformat(), "boot": boot_id(), "required": "closed", "gate": "closed"}
    try:
        window = install.window(stack)
        if window:
            status.update(window=window["id"], required="open" if now() < utc(window["ends_at"]) else "closed")
        status["gate"] = reconcile(install, stack, dest, window)
    except (ValueError, OSError, KeyError, TypeError, sqlite3.Error, subprocess.SubprocessError) as exc:
        stack.close_gate()
        status["reason"] = str(exc) if isinstance(exc, ValueError) and str(exc).isidentifier() else type(exc).__name__
        if status["reason"] in {"no_observing_window", "operator_disabled", "gate_mismatch", "approval_mismatch",
                                "edge_mismatch", "window_mismatch", "admission_mismatch", "release_mismatch",
                                "unsafe_approval", "closed_on_current_boot", "outside_window", "expired_during_recovery"}:
            revoke(stack)
    if status["required"] == "open":
        try:
            doc = plan(stack, dest)
            context = ssl.create_default_context(cafile=stack.cfg["TLS_CA_FILE"]) if stack.fixture else None
            report = public_probe.check(doc, stack.tls_request if stack.fixture else None, context)
            state, reason = public_probe.outcome(doc, report)
            status["host"] = dict(state=state, reason=reason, at=report["at"], passed=sum(
                r["status"] == p["expected"] and not r["reason"] for p, r in zip(doc["routes"], report["routes"])),
                total=24, transport="fixture" if stack.fixture else "dns-tls")
        except (OSError, ValueError, KeyError, TypeError) as exc:
            state, reason = "unknown", type(exc).__name__
            status["host"] = dict(state=state, reason=reason, at=now().isoformat())
        if status["gate"] == "closed" and state == "ok":
            state, reason = "failed", "gate_closed"
            status["host"].update(state=state, reason=reason)
        atomic(stack.root / "public-status.json", json.dumps(status), 0o600)
        if stack.fixture and not utc(window["starts_at"]) <= now() < utc(window["ends_at"]):
            return status
        signal = record(stack, dest, window["id"], dict(side="host", at=status["host"]["at"], state=state, reason=reason))
        if signal:
            status["signal"] = signal
    else:
        atomic(stack.root / "public-status.json", json.dumps(status), 0o600)
    return status


def diagnostics(stack, db):
    path = stack.root / "public-status.json"
    result = json.loads(path.read_text()) if path.exists() else {}
    result.update(bootedAt=boot_time().isoformat(),
                  approved=receipt(stack).is_file(), marker=stack.gate.exists(), currentBoot=boot_id())
    result["required"] = "open" if db.execute("SELECT 1 FROM twins_windows WHERE state='OBSERVING' AND ends_at>?",
                                                (now().strftime("%Y-%m-%dT%H:%M:%S.%f"),)).fetchone() else "closed"
    result["gate"] = "open" if stack.gate.exists() else "closed"
    result["external"] = {"state": "unknown"}
    if db.execute("SELECT 1 FROM sqlite_master WHERE name='twins_probes'").fetchone():
        for side, at, state, reason, count in db.execute(
                "SELECT p.side,p.checked_at,p.state,p.reason,p.consecutive FROM twins_probes p JOIN twins_windows w "
                "ON p.window_id=w.id WHERE w.state='OBSERVING'"):
            age = int((now() - utc(at)).total_seconds())
            result[side] = dict(state=state if 0 <= age <= 150 else "stale", reason=reason, at=at, consecutive=count)
    return result
