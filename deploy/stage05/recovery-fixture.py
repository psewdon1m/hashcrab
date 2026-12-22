"""Drive the installed A/B switch with a failing climate-b response on a disposable Ubuntu."""
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import time
from types import SimpleNamespace

from deploy import Install
from host import atomic, dotenv
from release_contract import manifest
from stack import Stack

root, kit = map(Path, sys.argv[1:])
assert root == Path("/srv/hashcrab-stage05-fixture")
install = Install(SimpleNamespace(root=str(root), fixture=True))
cfg = dotenv(root / ".env", install.template, True)
old = install.state()
old_dir = install.path(old["version"])
candidate = manifest(json.loads((kit / "deployment.json").read_text()))
candidate_dir = install.path(candidate["version"])
assert old_dir != candidate_dir


def fault(directory, response):
    source = directory / "nginx.conf"
    left, sep, right = source.read_text().partition(f"server_name climate-b.{cfg['ZONE']};\n")
    assert sep
    base, location, remaining = right.partition("    location = / {\n")
    assert location
    bad = directory / "fixture-nginx-failure.conf"
    atomic(bad, left + sep + base + location + f"      return {response};\n" + remaining)
    return bad


class FailingCandidate(Stack):
    def switch_nginx(self, fragment):
        if fragment == candidate_dir / "nginx.conf":
            fragment = fault(candidate_dir, "503")
        super().switch_nginx(fragment)


def continuity():
    with sqlite3.connect((root / "private/observation.db").as_uri() + "?mode=ro", uri=True) as db:
        assert db.execute("PRAGMA integrity_check").fetchone() == ("ok",)
        return (db.execute("SELECT id,state,frozen_hash FROM twins_windows ORDER BY id").fetchall(),
                db.execute("SELECT * FROM twins_index_queue ORDER BY 1").fetchall())


def check_restored(stack, before):
    assert install.state() == old and continuity() == before
    failures = [p for p in stack.edge_checks(old_dir) if not p["ok"]]
    assert not failures, failures
    assert not stack.gate.exists()


def failed(fn, message):
    try:
        fn()
    except (ValueError, OSError, subprocess.TimeoutExpired) as error:
        if message in str(error):
            return
        raise
    raise AssertionError("fixture unexpectedly accepted the broken deployment")


def await_bad_response(stack, directory, status):
    until = time.monotonic() + 10
    while time.monotonic() < until:
        if any(p["status"] == status and not p["ok"] and p["host"].startswith("climate-b.") for p in stack.edge_checks(directory)):
            return
        time.sleep(0.25)
    raise AssertionError(f"the fixture did not serve the requested {status} fault")


with install.lock():
    stack = FailingCandidate(root, cfg, True)
    before = continuity()
    failed(lambda: install.activate(stack, kit, candidate), "ROLLED_BACK:")
    check_restored(stack, before)

    # Simulate loss of the deployment process after reload, before it commits B as active.
    install.journal("SWITCHING", old["version"], candidate["version"])
    stack.compose(candidate_dir, ["up", "-d", "--pull", "never", "--force-recreate"])
    stack.switch_nginx(candidate_dir / "nginx.conf")
    try:
        await_bad_response(stack, candidate_dir, 503)
    finally:
        failed(lambda: install.recover(stack), "ROLLED_BACK:")
    check_restored(stack, before)

    stack.switch_nginx(fault(old_dir, "200 'incorrect body'"))
    try:
        await_bad_response(stack, old_dir, 200)
        failed(lambda: install.activate(stack, old_dir / "kit", manifest(json.loads((old_dir / "deployment.json").read_text()))), "HTTPS routes did not become ready")
    finally:
        # The faulty copy reused A's generation. Give the restored fragment a
        # fresh marker so readiness checks cannot succeed on fading workers.
        stack.render_nginx(old_dir)
        stack.switch_nginx(old_dir / "nginx.conf")
        stack.ready()
    check_restored(stack, before)

print(json.dumps({"badCandidateRejected": True, "rollbackTo": old["version"], "interruptedCandidateRecovered": True,
                  "repeatRejectedIncorrect200": True, "databaseIntegrity": "ok", "windowAndQueuePreserved": True}))
