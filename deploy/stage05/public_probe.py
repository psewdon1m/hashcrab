"""Read-only public TLS checks. The standalone client uses the system DNS and trust store."""
import argparse
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from hashlib import sha256
import http.client
import json
from pathlib import Path
import ssl

AGENT = "HashCrab-Public-Probe/1.0"


def plan(manifest, port):
    files = {(r["host"], r["path"]): manifest["files"][r["file"]] for r in manifest["routes"]}
    probes = []
    for item in manifest["hosts"]:
        name, role = item["host"], item["role"]
        paths = {
            "public": [("/", 200)],
            "agent": [("/.well-known/c4c.json", 200), ("/capabilities.json", 200), ("/", 404), ("/catalog.json", 404)],
            "control": [(url, 404) for url in ("/", "/login", "/healthz", "/api/control/v1/overview")],
        }[role]
        if item.get("variant"):
            paths.append((manifest["pairs"][0]["path"], 200))
            expected = 200 if item["variant"] == "v1" else 404
            paths.extend((path, expected) for path in ("/sitemap.xml", "/llms.txt", "/mcp"))
        for path, status in paths:
            mcp = path == "/mcp"
            digest = files[name, path] if status == 200 and not mcp else None
            probes.append(dict(host=name, path=path, expected=status, sha256=digest, mcp=mcp))
    if len(probes) != 24 or sum(p["expected"] == 200 for p in probes) != 13:
        raise ValueError("invalid public contract")
    return dict(manifest=manifest["manifestHash"], port=int(port), routes=probes)


def request(host, path, context, *, port, mcp):
    connection = http.client.HTTPSConnection(host, port, timeout=5, context=context)
    headers = {"User-Agent": AGENT}
    body = None
    if mcp:
        version = "2026-07-28"
        headers.update({"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
                        "Mcp-Method": "server/discover", "MCP-Protocol-Version": version})
        body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "server/discover",
                           "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": version}}})
    try:
        connection.request("POST" if mcp else "GET", path, body, headers)
        response = connection.getresponse()
        return response.status, response.read((8 << 20) + 1)
    finally:
        connection.close()


def check(document, transport=None, context=None):
    context = context or ssl.create_default_context()
    def probe(route):
        host, path, expected = route["host"], route["path"], route["expected"]
        status, reason = None, ""
        try:
            if transport:
                status, body = transport(host, path, context, external=True, mcp=route["mcp"])
            else:
                status, body = request(host, path, context, port=document["port"], mcp=route["mcp"])
            if status != expected:
                reason = f"expected_{expected}_got_{status}"
            elif route["sha256"] and sha256(body).hexdigest() != route["sha256"]:
                reason = "body_mismatch"
            elif route["mcp"] and expected == 200:
                result = json.loads(body)
                if result.get("id") != 1 or result.get("result", {}).get("resultType") != "complete":
                    reason = "invalid_discovery"
        except (OSError, http.client.HTTPException, ValueError, AttributeError) as exc:
            reason = type(exc).__name__
        return dict(status=status, reason=reason)
    with ThreadPoolExecutor(max_workers=7) as workers:
        results = list(workers.map(probe, document["routes"]))
    return dict(plan=identity(document), at=datetime.now(timezone.utc).isoformat(), routes=results)


def identity(document):
    return sha256(json.dumps(document, sort_keys=True).encode()).hexdigest()


def outcome(document, report):
    if report["plan"] != identity(document) or len(report["routes"]) != len(document["routes"]):
        raise ValueError("probe does not match active plan")
    for route, result in zip(document["routes"], report["routes"]):
        if result["status"] != route["expected"] or result["reason"]:
            reason = result["reason"] or "status_mismatch"
            if not isinstance(reason, str) or not reason.replace("_", "").isalnum() or len(reason) > 48:
                raise ValueError("invalid probe diagnostic")
            return ("unknown" if result["status"] is None else "failed", route["host"].split(".")[0] + "_" + reason)
    return "ok", ""


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("plan", type=Path)
    doc = json.loads(parser.parse_args().plan.read_text())
    report = check(doc)
    print(json.dumps(report))
    raise SystemExit(outcome(doc, report)[0] != "ok")
