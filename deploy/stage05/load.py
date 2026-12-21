#!/usr/bin/env python3
"""Fifteen minute closed HTTPS load on the disposable Ubuntu fixture."""
import collections
from concurrent.futures import ThreadPoolExecutor
import http.client
import json
import math
from pathlib import Path
import shutil
import socket
import sqlite3
import ssl
import subprocess
import sys
import time

ROOT = Path("/srv/hashcrab-stage05-fixture")


def debounced_facts():
    path = ROOT / "private/observation.db"
    with sqlite3.connect(path.as_uri() + "?mode=ro", uri=True) as db:
        return db.execute("SELECT count(*) FROM request_facts").fetchone()[0]


def sample():
    table = Path("/proc/meminfo").read_text().splitlines()
    return {row.split(":")[0]: int(row.split()[1]) for row in table
            if row.startswith(("MemTotal:", "MemAvailable:", "SwapTotal:"))}


def commands(*args):
    return subprocess.check_output([str(a) for a in args], text=True)


def maintenance(*args):
    for _ in range(45):
        result = subprocess.run([ROOT / "deploy.sh", *args], capture_output=True, text=True, check=False)
        if result.returncode == 0:
            return result.stdout
        if result.stderr.strip() != "hashcrab-deploy: deployment or maintenance is already in progress":
            raise ValueError(result.stderr.strip())
        time.sleep(1)
    raise TimeoutError("scheduled maintenance did not release the fixture lock")


def running_containers():
    names = commands("docker", "ps", "-q", "--filter", "label=com.docker.compose.project=hashcrab").split()
    return {item["Id"]: item["State"] | {"restartCount": item["RestartCount"]}
            for name in names for item in json.loads(commands("docker", "inspect", name))}


def percentile(values, fraction):
    return round(sorted(values)[math.ceil(len(values) * fraction)-1], 2)


class LocalHTTPS(http.client.HTTPSConnection):
    def __init__(self, hostname, port, context):
        super().__init__(hostname, port=port, context=context, timeout=8)
        self._create_connection = lambda address, *args: socket.create_connection(("127.0.0.1", address[1]), *args)


def execute():
    out = Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    zone, port, ca = (dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines()
                          if line.startswith(("ZONE=", "NGINX_PORT=", "TLS_CA_FILE=")))[name]
                      for name in ("ZONE", "NGINX_PORT", "TLS_CA_FILE"))
    sslctx = ssl.create_default_context(cafile=ca)
    mem = sample()
    disk = shutil.disk_usage(ROOT)
    if not 1650 * 1024 <= mem["MemTotal"] <= 2 * 1024 * 1024 or mem["SwapTotal"] != 0 or not disk.total <= 20 * 1024**3 or disk.free > 16 * 1024**3:
        raise ValueError("guest must meet full operating system resource budget")
    maintenance("_job", "intake")
    start_facts = debounced_facts()
    previous = json.loads((ROOT / "active.json").read_text()).get("previous")
    if not previous or not (ROOT / "releases" / previous / "deployment.json").is_file():
        raise ValueError("the previous immutable release must remain available during the load")
    initial_containers = running_containers()
    path = ROOT / "private/observation.db"
    journals = ROOT / "edge"
    old_log_bytes = sum(f.stat().st_size for f in journals.glob("*.ndjson*"))
    old_db = path.stat().st_size
    old_usage = [int(x) for x in Path("/proc/stat").read_text().splitlines()[0].split()[1:]]
    samples = []
    rates = []
    with ThreadPoolExecutor(max_workers=20) as pool:
        start = time.monotonic()
        pending = []
        ordinary = 0
        total = 0
        for second in range(900):
            while (remaining := start + second - time.monotonic()) > 0:
                time.sleep(min(remaining, 0.1))
            if any(peak <= second < peak+30 for peak in (120, 420, 720)):
                count = 20
            else:
                count = 3 + (ordinary % 3 == 0)
                ordinary += 1
            rates.append(count)
            for _ in range(count):
                pending.append(pool.submit(probe, total % 10, zone, int(port), sslctx))
                total += 1
            if second % 10 == 0:
                m = sample()
                samples.append(m["MemTotal"]-m["MemAvailable"])
        timings = [p.result() for p in pending]
    stopped = time.monotonic()
    rotations = maintenance("_job", "daily")
    deadline = stopped + 120
    expected = sum(role != "control" for role, _, _ in timings)
    while debounced_facts() - start_facts < expected and time.monotonic() < deadline:
        maintenance("_job", "intake")
        time.sleep(2)
    maintenance("backup")
    delta = debounced_facts() - start_facts
    groups = {role: [n for group, _, n in timings if role == group] for role in sorted({r for r, _, _ in timings})}
    states = running_containers()
    statuses = collections.Counter(status for _, status, _ in timings)
    free = shutil.disk_usage(ROOT).free
    ending = [int(x) for x in Path("/proc/stat").read_text().splitlines()[0].split()[1:]]
    cpu = [b-a for a, b in zip(old_usage, ending)]
    growth = sum(f.stat().st_size for f in journals.glob("*.ndjson*")) - old_log_bytes
    backup_dir = ROOT / "private/backups"
    new_db = path.stat().st_size
    valid = (total == 4500 and len(groups["v1"]) == len(groups["v0"]) and statuses == {200: total} and expected == delta
             and len(states) == 2 and states.keys() == initial_containers.keys()
             and all(s["Running"] and not s["OOMKilled"] and s["restartCount"] == initial_containers[key]["restartCount"]
                     for key, s in states.items())
             and free >= disk.total / 5 and time.monotonic()-stopped <= 120)
    evidence = dict(requests=total, seconds=900, status=dict(statuses), counts={k: len(v) for k, v in groups.items()},
                    latencyMS={k: [percentile(v, q) for q in (.5,.95,.99)] for k,v in groups.items()},
                    peakOSMemoryKiB=max(samples), cpuBusyFraction=round(1-(cpu[3]+cpu[4])/sum(cpu), 5),
                    startMemory=mem, startDiskFree=disk.free, diskFreeAfter=free, diskTotal=disk.total, publicFacts=delta,
                    expectedFacts=expected, drainSeconds=round(time.monotonic()-stopped, 2),
                    databaseGrowth=new_db-old_db, walBytes=(Path(str(path)+"-wal").stat().st_size
                         if Path(str(path)+"-wal").exists() else 0), rawGrowth=growth,
                    backupBytes=sum(f.stat().st_size for f in backup_dir.glob("*.zip")),
                    days28LinearBytes=(new_db-old_db+growth)*96*28, days90LinearBytes=(new_db-old_db+growth)*96*90,
                    rotationVerified=json.loads(rotations)["backup"], previousRelease=previous, success=valid)
    (out / "resource-load.json").write_text(json.dumps(evidence, indent=2)+"\n")
    return 0 if valid else 1


def probe(n, zone, port, context):
    if n < 4:
        host, role, route = "climate-a", "v1", "/"
    elif n < 8:
        host, role, route = "climate-b", "v0", "/"
    elif n == 8:
        host, role, route = "climate-a", "mcp", "/mcp"
    else:
        host, role, route = "api", "control", "/healthz"
    conn = LocalHTTPS(host + "." + zone, port, context)
    start = time.monotonic()
    status = 0
    try:
        if role == "mcp":
            version = "2026-07-28"
            payload = {"jsonrpc":"2.0", "id":1, "method":"ping",
                       "params":{"_meta":{"io.modelcontextprotocol/protocolVersion":version}}}
            conn.request("POST", route, body=json.dumps(payload), headers={"Content-Type":"application/json",
                         "Accept":"application/json, text/event-stream", "MCP-Protocol-Version": version, "Mcp-Method":"ping"})
        else:
            conn.request("GET", route)
        response = conn.getresponse()
        response.read()
        status = response.status
    except (OSError, http.client.HTTPException):
        pass
    finally:
        conn.close()
    return role, status, (time.monotonic()-start)*1000


if __name__ == "__main__":
    sys.exit(execute())
