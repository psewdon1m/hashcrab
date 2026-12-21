"""Check selected files with the same mount set and UID as each disposable role."""
import json
from pathlib import Path
import sys

from host import atomic, parse
from stack import APP, READER, Stack, docker

root = Path(sys.argv[1])
assert root == Path("/srv/hashcrab-stage05-fixture")
stack = Stack(root, parse((root / ".env").read_text()), True)
version = json.loads((root / "active.json").read_text())["version"]
dest = root / "releases" / version
busybox = "docker.io/library/busybox:1.37.0"
docker(["pull", busybox])
marker = dest / "kit/inputs/editorial/hashcrab-fixture-marker"
atomic(marker, "synthetic-only")
arrays = [root / "private/backups/hashcrab-fixture-marker", root / "private/archives/hashcrab-fixture-marker"]
for path in arrays:
    atomic(path, "synthetic-only")


def probe(uid, args, checks):
    docker(["run", "--rm", "--network", "none", "--user", f"{uid}:{uid}", "--cap-drop", "ALL", "--read-only",
            *args, busybox, "sh", "-ec", checks])


try:
    private_absent = "test ! -e /private/observer.env; test ! -e /private/panel.env; test ! -e /role-secrets/panel.env; test ! -e /role-secrets/observer.env"
    archive_absent = "test ! -e /private/backups/hashcrab-fixture-marker; test ! -e /private/archives/hashcrab-fixture-marker; "
    panel = stack.compose(dest, ["ps", "-q", "app"]).stdout.decode().strip()
    reader = stack.compose(dest, ["ps", "-q", "reader"]).stdout.decode().strip()
    assert panel and reader
    probe(APP, ["--volumes-from", panel], "test -r /run/secrets/hashcrab; test -r /private/observation.db; test ! -e /inputs/editorial/hashcrab-fixture-marker; " + archive_absent + private_absent)
    probe(APP, stack.docker_paths(dest, "ingest", "observer", True, None),
          "test -r /run/secrets/hashcrab; test -r /edge/edge.ndjson; test ! -e /inputs/editorial/hashcrab-fixture-marker; " + archive_absent + private_absent)
    probe(APP, stack.docker_paths(dest, "monitor", None, True, None), "test ! -e /run/secrets/hashcrab; " + private_absent)
    probe(READER, ["--volumes-from", reader], "test -r /inputs/twin-plan.json; test -r /published/twins-manifest.json; test ! -e /inputs/editorial/hashcrab-fixture-marker; test ! -e /edge; test ! -e /private; test ! -e /run/secrets/hashcrab")
finally:
    marker.unlink()
    for path in arrays:
        path.unlink()

print(json.dumps({"panelMountsChecked": True, "observerMountsChecked": True, "monitorHasNoSecrets": True,
                  "readerVerifiedPlanOnly": True, "readerEditorialAndPrivateDenied": True}))
