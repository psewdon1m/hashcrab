"""Check that a failed live TLS route raises and clears an alert without adding edge observations."""
import json
from pathlib import Path
import sqlite3
import sys
import time
from types import SimpleNamespace

from deploy import Install
from host import NGINX, atomic, command, parse
from stack import Stack

root = Path(sys.argv[1])
assert root == Path("/srv/hashcrab-stage05-fixture")
install = Install(SimpleNamespace(root=str(root), fixture=True))
stack = Stack(root, parse((root / ".env").read_text()), True)
dest = install.path(install.state()["version"])
original = NGINX.read_text()
prefix, sep, tail = original.partition("server_name climate-b.hashcrab-fixture.test;\n")
assert sep
base, location, remainder = tail.partition("    location = / {\n")
assert location


def reload(text):
    atomic(NGINX, text)
    command(["nginx", "-t"])
    command(["systemctl", "reload", "nginx"])
    time.sleep(1)


def alert_count():
    with sqlite3.connect((root / "private/observation.db").as_uri() + "?mode=ro", uri=True) as db:
        return db.execute("SELECT COUNT(*) FROM alerts WHERE code LIKE 'TWINS_STATIC_%' AND closed_at IS NULL").fetchone()[0]


with install.lock():
    edge = root / "edge/edge.ndjson"
    before = edge.stat().st_size
    reload(prefix + sep + base + location + "      return 200 'wrong climate body';\n" + remainder)
    try:
        try:
            install.monitor(stack, dest)
        except ValueError as error:
            assert "failed checks" in str(error)
        else:
            raise AssertionError("monitor accepted the wrong climate page")
        assert alert_count() > 0
    finally:
        reload(original)
    result = install.monitor(stack, dest)
    assert result["failed"] == 0 and alert_count() == 0
    assert before == edge.stat().st_size

print(json.dumps({"wrongBodyRaisedAlert": True, "restoredClearedAlert": True, "additionalRawBytes": 0,
                  "healthyChecks": result["healthy"]}))
