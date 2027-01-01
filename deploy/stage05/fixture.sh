#!/usr/bin/env bash
# Run only on a clean, disposable Ubuntu runner with Docker and host Nginx.
set -euo pipefail
[[ $# == 2 || $# == 3 ]] || { printf '%s\n' 'usage: fixture.sh VERIFIED_KIT EVIDENCE_DIR [REFERENCE_KIT]' >&2; exit 64; }
kit=$(realpath -e -- "$1")
evidence=$(realpath -m -- "$2")
reference=${3:-$kit}
mkdir -p "$evidence"
chmod 0750 "$evidence"
root=/srv/hashcrab-stage05-fixture
test ! -e "$root"
scratch=$(mktemp -d /var/tmp/hashcrab-fixture.XXXXXXXX)
trap 'ip netns del hc-stage05 2>/dev/null || true; ip link del hc-stage05-host 2>/dev/null || true' EXIT
tls=$scratch/tls
mkdir -p "$tls/live" "$tls/archive"
openssl req -x509 -newkey rsa:2048 -nodes -days 4 -subj /CN=HashCrabFixtureRoot \
    -keyout "$tls/ca.key" -out "$tls/ca.pem" >/dev/null 2>&1
zone=hashcrab-fixture.test
port=8443
hosts=(web models climate-a climate-b agent-web agent-models api)
issue() {
    local host=$1 n=$2 pair=$tls/archive/$1
    mkdir -p "$pair" "$tls/live/$host"
    printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth\n' "$host" > "$scratch/extensions"
    openssl req -new -newkey rsa:2048 -nodes -subj "/CN=$host" -out "$scratch/request" \
        -keyout "$pair/privkey$n.pem" >/dev/null 2>&1
    openssl x509 -req -in "$scratch/request" -days 3 -CA "$tls/ca.pem" -CAkey "$tls/ca.key" -CAcreateserial \
        -extfile "$scratch/extensions" -out "$pair/fullchain$n.pem" >/dev/null 2>&1
    cat "$tls/ca.pem" >> "$pair/fullchain$n.pem"
    chmod 0600 "$pair/privkey$n.pem"
    ln -sfn "../../archive/$host/fullchain$n.pem" "$tls/live/$host/fullchain.pem"
    ln -sfn "../../archive/$host/privkey$n.pem" "$tls/live/$host/privkey.pem"
}
for role in "${hosts[@]}"; do issue "$role.$zone" 1; done
request() {
    local role=$1
    shift
    curl --noproxy '*' --cacert "$tls/ca.pem" --resolve "$role.$zone:$port:127.0.0.1" \
        --silent --show-error --max-time 10 "$@"
}
owner=$(openssl rand -base64 24)
visitor=$(openssl rand -base64 24)
runner=("$kit/deploy.sh" --root "$root" --fixture)
retry_maintenance_lock() {
    local status attempt errors="$scratch/deploy-error"
    for attempt in $(seq 1 45); do
        if "$@" 2>"$errors"; then
            cat "$errors" >&2
            return 0
        else
            status=$?
        fi
        if ! grep -Fxq 'hashcrab-deploy: deployment or maintenance is already in progress' "$errors"; then break; fi
        if (( attempt < 45 )); then sleep 1; fi
    done
    cat "$errors" >&2
    return "$status"
}
published=$(date -u -d '3 minutes ago' +%Y-%m-%dT%H:%M:%SZ)
if [[ $reference == "$kit" ]]; then
    published=$(date -u -d '35 minutes' +%Y-%m-%dT%H:%M:%SZ)
fi
"${runner[@]}" prepare --zone "$zone" --published "$published" --snapshot editorial-twins.v1 \
    --tls-root "$tls/live" --tls-ca "$tls/ca.pem" --nginx-port "$port" \
    --owner-fd 3 --readonly-fd 4 3<<<"$owner" 4<<<"$visitor" > "$evidence/prepare.json"
pre_hash=$(sha256sum "$root/.env" | cut -d' ' -f1)
"${runner[@]}" prepare >/dev/null
test "$pre_hash" = "$(sha256sum "$root/.env" | cut -d' ' -f1)"
test "$(stat -c %a "$root/.env")" = 600
"${runner[@]}" doctor > "$evidence/doctor.json"
"$reference/deploy.sh" --root "$root" --fixture install > "$evidence/install.json"
app_cli() {
    PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 - "$root" "$@" <<'PY'
import json, sys
from pathlib import Path
from host import parse
from stack import Stack
root = Path(sys.argv[1]); current = json.loads((root / "active.json").read_text())["version"]
stack = Stack(root, parse((root / ".env").read_text()), True)
print(stack.oneoff(root / "releases" / current, sys.argv[2:]), end="")
PY
}
if [[ $reference != "$kit" ]]; then
    initial=$(jq -er .version "$root/active.json")
    if [[ $initial == v0.0.8 ]]; then
        export -f request retry_maintenance_lock
        export tls scratch zone port
        bash "$(dirname -- "$0")/incident-fixture.sh" "$root" "$initial" "$published" "$kit" "$evidence"
        exit 0
    fi
    jq --arg now "$published" '{manifestHash, mode:"local", checkedAt:$now, hosts, tls:true,
        intake:true, isolation:true, barrier:true}' "$root/releases/$initial/published/content/twins-manifest.json" > "$root/private/admission.json"
    chown 61123:61123 "$root/private/admission.json"
    common=(--config /configuration/lab.yaml --window twins-28d)
    approval=$(app_cli twins-admit "${common[@]}" --fixture-at "$published" --evidence /private/admission.json | jq -er .sha256)
    app_cli twins-open "${common[@]}" --fixture-at "$published" --approval "$approval" > "$evidence/open.json"
    if retry_maintenance_lock "$root/deploy.sh" update --fixture-bundle "$kit" 2> "$scratch/observing-error"; then exit 1; fi
    grep -Fxq 'hashcrab-deploy: active observation blocks changes to the release' "$scratch/observing-error"
    for role in climate-a climate-b; do request "$role" --fail "https://$role.$zone:$port/" >/dev/null; done
    retry_maintenance_lock "$root/deploy.sh" _job intake > "$evidence/initial-intake.json"
    end=$(date -u -d "@$(( $(date -u -d "$published" +%s) + 28 * 86400 ))" +%Y-%m-%dT%H:%M:%SZ)
    freeze() { app_cli twins-freeze "${common[@]}" --fixture-at "$end" | jq -er .sha256; }
    frozen=$(freeze)
fi
if [[ $reference != "$kit" ]]; then
    PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 "$(dirname -- "$0")/recovery-fixture.py" "$root" "$kit" > "$evidence/readiness-rollback.json"
    retry_maintenance_lock "$root/deploy.sh" update --fixture-bundle "$kit" > "$evidence/update.json"
    test "$(freeze)" = "$frozen"
    retry_maintenance_lock "$root/deploy.sh" rollback > "$evidence/rollback.json"
    test "$(freeze)" = "$frozen"
    jq -e --slurpfile old "$evidence/install.json" '.state=="ROLLED_BACK" and .version==$old[0].version' "$evidence/rollback.json" >/dev/null
    retry_maintenance_lock "$root/deploy.sh" update --fixture-bundle "$kit" > "$evidence/update-repeat.json"
    test "$(freeze)" = "$frozen"
    jq -n --arg digest "$frozen" '{frozenHash:$digest,observingBlockedUpdate:true}' > "$evidence/window.json"
fi
retry_maintenance_lock "$root/deploy.sh" install > "$evidence/repeat.json"
jq -e '.state == "UNCHANGED"' "$evidence/repeat.json" >/dev/null
systemctl cat hashcrab-stage05-intake.timer | grep -Fx 'OnActiveSec=60s' > "$evidence/intake-schedule.txt"
active_before=$(sha256sum "$root/active.json")
if flock --exclusive "$root/.lock" "$root/deploy.sh" backup; then exit 1; fi
PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 - "$root" > "$evidence/port-conflicts.json" <<'PY'
import json
import socket
import sys
from pathlib import Path
from host import parse
from stack import Stack
root = Path(sys.argv[1])
cfg = parse((root / ".env").read_text())
active = json.loads((root / "active.json").read_text())
Stack(root, cfg, True).check_ports(active)
for name in ("CONTROL_PORT", "NGINX_PORT"):
    with socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen()
        conflicting = {**cfg, name: str(server.getsockname()[1])}
        try:
            Stack(root, conflicting, True).check_ports(active)
        except ValueError as error:
            assert "occupied" in str(error)
        else:
            raise ValueError("an unrelated listener was accepted")
print(json.dumps({"existingListenersAccepted": True, "foreignControlRejected": True, "foreignTLSRejected": True}))
PY
test "$active_before" = "$(sha256sum "$root/active.json")"
for role in "${hosts[@]}"; do
    case "$role" in
      agent-*) path=/.well-known/c4c.json ;;
      api) path=/healthz ;;
      *) path=/ ;;
    esac
    request "$role" --fail "https://$role.$zone:$port$path" >/dev/null
done
tls_hashes() {
    for role in "${hosts[@]}"; do
        echo | openssl s_client -connect "127.0.0.1:$port" -servername "$role.$zone" -CAfile "$tls/ca.pem" \
            -verify_return_error -verify_hostname "$role.$zone" 2>/dev/null |
            openssl x509 -noout -fingerprint -sha256
    done
}
tls_hashes > "$evidence/tls-before.txt"
issue "climate-a.$zone" 2
retry_maintenance_lock "$root/deploy.sh" tls-reload > "$evidence/tls-reload.json"
tls_hashes > "$evidence/tls-after.txt"
test "$(paste -d '|' "$evidence/tls-before.txt" "$evidence/tls-after.txt" | awk -F '|' '$1!=$2{print NR}')" = 3
ln -sfn "../../archive/climate-a.$zone/privkey1.pem" "$tls/live/climate-a.$zone/privkey.pem"
if retry_maintenance_lock "$root/deploy.sh" tls-reload; then exit 1; fi
tls_hashes | cmp - "$evidence/tls-after.txt"
ln -sfn "../../archive/climate-a.$zone/privkey2.pem" "$tls/live/climate-a.$zone/privkey.pem"
for pair in "owner:$owner" "readonly:$visitor"; do
    account=$(cut -d: -f1 <<<"$pair")
    printf %s "$(cut -d: -f2- <<<"$pair")" > "$scratch/password"
    code=$(request api -o /dev/null -c "$scratch/cookie" -w '%{http_code}' \
        --data-urlencode "username=$account" --data-urlencode "password@$scratch/password" "https://api.$zone:$port/login")
    test "$code" = 303
    request api --fail -b "$scratch/cookie" "https://api.$zone:$port/api/control/v1/twins?window=twins-28d" | jq -e '.pairs|length==72' >/dev/null
    request api --fail -b "$scratch/cookie" "https://api.$zone:$port/api/control/v1/traffic" | jq -e '.Traffic.breakdown' >/dev/null
    request api --fail -b "$scratch/cookie" "https://api.$zone:$port/system" | grep -q 'On demand'
    request api --fail -b "$scratch/cookie" "https://api.$zone:$port/twins" >/dev/null
done
test "$(request climate-a -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/mcp")" = 405
test "$(request climate-b -o /dev/null -w '%{http_code}' "https://climate-b.$zone:$port/mcp")" = 404
mcp_version=2026-07-28
jq -n --arg version "$mcp_version" '{jsonrpc:"2.0",id:1,method:"server/discover",
    params:{_meta:{"io.modelcontextprotocol/protocolVersion":$version}}}' > "$scratch/discover.json"
request climate-a --fail -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H "MCP-Protocol-Version: $mcp_version" -H 'Mcp-Method: server/discover' \
    --data-binary "@$scratch/discover.json" "https://climate-a.$zone:$port/mcp" > "$evidence/mcp-discovery.json"
jq -e --arg version "$mcp_version" '.id==1 and .result.resultType=="complete" and
    .result.supportedVersions==[$version] and .result.cacheScope=="public"' "$evidence/mcp-discovery.json" >/dev/null
test "$(request api -o /dev/null -w '%{http_code}' "https://api.$zone:$port/api/control/v1/twins")" = 401
live=$(jq -er .version "$root/active.json")
live="$root/releases/$live"
compose=(docker compose --env-file "$live/compose.env" -f "$live/kit/compose.yaml")
reader_id=$("${compose[@]}" ps -q reader)
docker inspect "$reader_id" | jq -e '.[0] | .HostConfig.NetworkMode=="none" and .HostConfig.ReadonlyRootfs and
  .Config.User=="61124:61124" and all(.Mounts[]; .Destination=="/configuration/reader.yaml" or .Destination=="/inputs/twin-plan.json" or .Destination=="/published" or .Destination=="/socket")' > "$evidence/reader-isolation.json"
PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 "$(dirname -- "$0")/isolation-fixture.py" "$root" > "$evidence/role-isolation.json"
for service in app reader; do
    "${compose[@]}" stop "$service" >/dev/null
    for role in climate-a climate-b; do request "$role" --fail "https://$role.$zone:$port/" >/dev/null; done
    "${compose[@]}" start "$service" >/dev/null
done
ip netns add hc-stage05
ip link add hc-stage05-host type veth peer name hc-s05-client
ip link set hc-s05-client netns hc-stage05
ip addr add 192.0.2.1/30 dev hc-stage05-host
ip link set hc-stage05-host up
ip -n hc-stage05 addr add 192.0.2.2/30 dev hc-s05-client
ip -n hc-stage05 link set hc-s05-client up
ip -n hc-stage05 link set lo up
closed=$(ip netns exec hc-stage05 curl --noproxy '*' -s --max-time 5 --cacert "$tls/ca.pem" \
    --resolve "climate-a.$zone:$port:192.0.2.1" -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/")
test "$closed" = 404
jq -se 'any(.[]; .sourceIp == "192.0.2.2" and .status == 404)' "$root/edge/edge.ndjson" >/dev/null
external() {
    local host=$1
    shift
    ip netns exec hc-stage05 curl --noproxy '*' -sS --max-time 5 --cacert "$tls/ca.pem" \
        --resolve "$host.$zone:$port:192.0.2.1" "$@"
}
assert_public_status() {
    for role in web models climate-a climate-b; do
        test "$(external "$role" -o /dev/null -w '%{http_code}' "https://$role.$zone:$port/")" = "$1"
    done
    for role in agent-web agent-models; do
        for path in /.well-known/c4c.json /capabilities.json; do
            test "$(external "$role" -o /dev/null -w '%{http_code}' "https://$role.$zone:$port$path")" = "$1"
        done
        for path in / /mcp /api/control/v1/twins; do
            test "$(external "$role" -o /dev/null -w '%{http_code}' "https://$role.$zone:$port$path")" = 404
        done
    done
    test "$(external api -o /dev/null -w '%{http_code}' "https://api.$zone:$port/healthz")" = 404
}
assert_public_status 404
if [[ $reference == "$kit" ]]; then
retry_maintenance_lock "$root/deploy.sh" indexnow-prepare > "$evidence/indexnow-prepared.json"
jq -e '.state=="PREPARED" and (.keySha256|length==64) and (.publicGate|not) and (.queue|length==0)' "$evidence/indexnow-prepared.json" >/dev/null
retry_maintenance_lock "$root/deploy.sh" indexnow-prepare | cmp - "$evidence/indexnow-prepared.json"
retry_maintenance_lock "$root/deploy.sh" install | jq -e '.state=="UNCHANGED"' >/dev/null
index_key_file="$root/indexnow/ownership.txt"
index_path="/$(cat "$index_key_file").txt"
index_code() { external "$1" -o /dev/null -w '%{http_code}' "https://$1.$zone:$port$index_path"; }
test "$(index_code climate-a)" = 404
test "$(request climate-a -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port$index_path")" = 404
retry_maintenance_lock "$root/deploy.sh" indexnow-test --window twins-28d > "$evidence/indexnow-loopback.json"
jq -e '.states.accepted==81 and .expectedV1URLs==81 and .attempted==81 and .receiverRequests==1' "$evidence/indexnow-loopback.json" >/dev/null
test "$(date -u -d "$published" +%s)" -gt "$(date -u +%s)"
retry_maintenance_lock "$root/deploy.sh" indexnow-test --window twins-28d > "$evidence/indexnow-repeat.json"
jq -e '.states.accepted==81 and .attempted==0 and .receiverRequests==0' "$evidence/indexnow-repeat.json" >/dev/null
if retry_maintenance_lock "$root/deploy.sh" indexnow-send --window twins-28d --approved-manifest "$(printf '%064d' 0)"; then exit 1; fi
if retry_maintenance_lock "$root/deploy.sh" indexnow-send --window twins-28d --approved-manifest "$(printf '%064d' 0)" --confirm-send; then exit 1; fi
python3 - "$root/private/observation.db" "$scratch/pre-gate.db" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as old, sqlite3.connect(sys.argv[2]) as fresh:
    old.backup(fresh)
PY
jq --arg now "$published" '{manifestHash,mode:"local",checkedAt:$now,hosts,tls:true,intake:true,isolation:true,barrier:true}' \
    "$live/published/content/twins-manifest.json" > "$scratch/admission.json"
jq -n --arg now "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{creationTime:$now,prefixes:[{ipv4Prefix:"198.51.100.0/24"}]}' > "$scratch/registry.json"
prepare_gate() {
    local label=$1
    retry_maintenance_lock "$root/deploy.sh" window-prepare --window twins-28d --fixture-at "$published" --fixture-registry "$scratch/registry.json" > "$evidence/$label-registry.json"
    jq -e '.registryRetrievedAt and (.registry_hash|length==64)' "$evidence/$label-registry.json" >/dev/null
    retry_maintenance_lock "$root/deploy.sh" admit --window twins-28d --fixture-at "$published" --evidence "$scratch/admission.json" | jq -er .sha256
}
gate_partial=$(prepare_gate gate-partial)
future=$(date -u -d '90 minutes' +%Y-%m-%dT%H:%M:%SZ)
if retry_maintenance_lock "$root/deploy.sh" window-reschedule --t0 "$future" 2> "$scratch/reschedule-admitted"; then exit 1; fi
grep -Fq 'this publication already has an admitted window' "$scratch/reschedule-admitted"
if retry_maintenance_lock "$root/deploy.sh" open --window twins-28d --fixture-at "$published" --approval "$(printf '%064d' 0)"; then exit 1; fi
assert_public_status 404
nginx_include=/etc/nginx/conf.d/hashcrab-stage05.conf
cp "$nginx_include" "$scratch/nginx-original"
sed -f - "$scratch/nginx-original" > "$nginx_include" <<'NGINX_FIXTURE'
/server_name climate-b\.hashcrab-fixture\.test;/a\
    set $fixture_gate "";\
    if ($origin = external) { set $fixture_gate /run/hashcrab-stage05/public; }\
    if (-f $fixture_gate) { return 503; }
NGINX_FIXTURE
nginx -t
systemctl reload nginx
sleep 1
if retry_maintenance_lock "$root/deploy.sh" open --window twins-28d --fixture-at "$published" --approval "$gate_partial" 2> "$scratch/partial-error"; then exit 1; fi
grep -Fq 'one or more external routes failed to open' "$scratch/partial-error"
assert_public_status 404
test ! -e /run/hashcrab-stage05/public
test "$(index_code climate-a)" = 404
systemctl stop hashcrab-stage05-{intake,daily,monitor,public}.{timer,service}
"${compose[@]}" stop app >/dev/null
python3 - "$root/private/observation.db" "$scratch/pre-gate.db" > "$evidence/gate-partial-result.json" <<'PY'
import json, sqlite3, sys
with sqlite3.connect(sys.argv[1]) as current, sqlite3.connect(sys.argv[2]) as initial:
    row = current.execute("SELECT state,reason FROM twins_windows JOIN twins_window_incidents ON id=window_id").fetchone()
    assert row == ("INVALID", "asymmetric-opening"), row
    # Restore the independent starting state only in this disposable test to exercise the success path.
    initial.backup(current)
print(json.dumps({"partialWindowState": row[0], "reason": row[1], "disposableStartingStateRestored": True}))
PY
"${compose[@]}" start app >/dev/null
systemctl start hashcrab-stage05-{intake,daily,monitor}.timer
cp "$scratch/nginx-original" "$nginx_include"
systemctl reload nginx
sleep 1
gate_approval=$(prepare_gate gate-success)
retry_maintenance_lock "$root/deploy.sh" open --window twins-28d --fixture-at "$published" --approval "$gate_approval" > "$evidence/gate-open.json"
assert_public_status 200
PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 - "$root" "$live" > "$evidence/public-contract.json" <<'PY'
import json,sys,ssl
from pathlib import Path
from stack import Stack
from host import parse
import gateway,public_probe
root,live=map(Path,sys.argv[1:])
stack=Stack(root,parse((root/".env").read_text()),True)
stack.verify_isolation(live)
doc=gateway.plan(stack,live)
report=public_probe.check(doc,stack.tls_request,ssl.create_default_context(cafile=stack.cfg["TLS_CA_FILE"]))
assert public_probe.outcome(doc,report)==("ok","")
print(json.dumps(dict(allowed=sum(r["status"]==200 for r in report["routes"]),
                      denied=sum(r["status"]==404 for r in report["routes"]),
                      digestChecks=sum(bool(r["sha256"]) for r in doc["routes"]))))
PY
external climate-a --fail "https://climate-a.$zone:$port$index_path" | cmp - "$index_key_file"
for role in web models climate-b agent-web agent-models api; do test "$(index_code "$role")" = 404; done
external climate-a --fail -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H "MCP-Protocol-Version: $mcp_version" -H 'Mcp-Method: server/discover' --data-binary "@$scratch/discover.json" \
    "https://climate-a.$zone:$port/mcp" | jq -e '.result.resultType=="complete"' >/dev/null
test "$(external climate-b -o /dev/null -w '%{http_code}' "https://climate-b.$zone:$port/mcp")" = 404
test "$(external api -o /dev/null -w '%{http_code}' "https://api.$zone:$port/api/control/v1/twins")" = 404
live_manifest=$(jq -er '.manifest' "$evidence/gate-open.json")
if retry_maintenance_lock "$root/deploy.sh" indexnow-send --window twins-28d --approved-manifest "$live_manifest" --confirm-send; then exit 1; fi
retry_maintenance_lock "$root/deploy.sh" indexnow-off | jq -e '.state=="OFF"' >/dev/null
test "$(index_code climate-a)" = 404
assert_public_status 200
retry_maintenance_lock "$root/deploy.sh" close --fixture-at "$published" > "$evidence/gate-closed.json"
systemctl start hashcrab-stage05-public.timer
assert_public_status 404
test "$(index_code climate-a)" = 404
retry_maintenance_lock "$root/deploy.sh" indexnow-status --window twins-28d > "$evidence/indexnow-status.json"
jq -e '.state=="OFF" and (.publicGate|not) and ([.queue[].mode]|unique)==["dry-run"]' "$evidence/indexnow-status.json" >/dev/null
jq -n '{publicHosts:4,agentHosts:2,agentRoutesEach:2,before:404,during:200,after:404,
  invalidApprovalRejected:true,partialOpeningReverted:true,v1MCP:true,v0MCP:false,controlClosed:true}' > "$evidence/gate-proof.json"
jq -n '{keyRetained:true,closedKey:404,openV1Key:200,otherHostsKey:404,gatedOnPartialFailure:true,initialT0InFuture:true,
  keyDisabledDuringOpen:404,publicSitesUnaffected:true,missingConsentRejected:true,liveFixtureRejected:true,externalSubmissions:0}' \
    > "$evidence/indexnow-proof.json"
fi
PYTHONPATH="$kit" PYTHONDONTWRITEBYTECODE=1 python3 "$(dirname -- "$0")/monitor-fixture.py" "$root" > "$evidence/monitor-proof.json"
retry_maintenance_lock "$root/deploy.sh" set-mcp --enabled false >/dev/null
test "$(request climate-a -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/mcp")" = 404
retry_maintenance_lock "$root/deploy.sh" indexnow-off | jq -e '.state=="OFF"' >/dev/null
retry_maintenance_lock "$root/deploy.sh" set-mcp --enabled true >/dev/null
test "$(request climate-a -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/mcp")" = 405
jq -n '{mcpDisabled:404,mcpRestored:405,indexNow:"off"}' > "$evidence/delivery-switches.json"
retry_maintenance_lock "$root/deploy.sh" _job intake > "$evidence/intake.json"
"$root/deploy.sh" status > "$evidence/status.json"
jq -e '.events > 0' "$evidence/status.json" >/dev/null
retry_maintenance_lock "$root/deploy.sh" backup > "$evidence/backup.json"
retry_maintenance_lock "$root/deploy.sh" restore --archive "$(jq -er .backup "$evidence/backup.json")" --name clean > "$evidence/restore.json"
restore_dir="$scratch/restore"
install -d -m 0700 -o 61123 -g 61123 "$restore_dir"
install -m 0600 -o 61123 -g 61123 "$root/private/restore-clean.db" "$restore_dir/observation.db"
facts() {
    python3 - "$restore_dir/observation.db" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    assert db.execute("PRAGMA integrity_check").fetchone() == ("ok",)
    print(db.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0])
PY
}
before_restore=$(facts)
image=$(jq -er .images.app "$live/deployment.json")
base_volumes=(-v "$live/lab.yaml:/configuration/lab.yaml:ro" -v "$restore_dir:/private" -v "$root/edge:/edge:ro"
    -v "$live/kit/inputs/twin-plan.json:/inputs/twin-plan.json:ro" -v "$live/published/content:/published:ro")
sandbox=(--read-only --cap-drop ALL --security-opt no-new-privileges --tmpfs /tmp:size=8m)
observe_restored() {
    docker run --rm --network none "${sandbox[@]}" "${base_volumes[@]}" \
        --env HASHCRAB_SECRETS_FILE=/run/secrets/hashcrab -v "$root/role-secrets/observer.env:/run/secrets/hashcrab:ro" \
        "$image" ingest --config /configuration/lab.yaml --all-files > /dev/null
}
article=$(jq -er '.pairs[0].path' "$live/published/content/twins-manifest.json")
request climate-a --fail "https://climate-a.$zone:$port$article" >/dev/null
observe_restored
test "$(facts)" -eq "$((before_restore+1))"
observe_restored
test "$(facts)" -eq "$((before_restore+1))"
restored_panel=$(docker run --rm -d "${sandbox[@]}" -p 127.0.0.1::8080 "${base_volumes[@]}" \
    --env HASHCRAB_SECRETS_FILE=/run/secrets/hashcrab -v "$root/role-secrets/panel.env:/run/secrets/hashcrab:ro" \
    "$image" serve --config /configuration/lab.yaml --listen 0.0.0.0:8080)
trap 'docker stop "$restored_panel" >/dev/null 2>&1 || true; ip netns del hc-stage05 2>/dev/null || true; ip link del hc-stage05-host 2>/dev/null || true' EXIT
restored_port=$(docker port "$restored_panel" 8080/tcp | cut -d: -f2)
for i in $(seq 1 30); do
    if curl -fsS --max-time 3 "http://localhost:$restored_port/healthz" | jq -e '.status=="UP"' >/dev/null; then break; fi
    test "$i" -lt 30
    sleep 2
done
printf %s "$owner" > "$scratch/restore-password"
test "$(curl -s -o /dev/null -c "$scratch/restore-cookies" -w '%{http_code}' --data-urlencode username=owner \
    --data-urlencode "password@$scratch/restore-password" "http://localhost:$restored_port/login")" = 303
curl -fsS -b "$scratch/restore-cookies" "http://localhost:$restored_port/api/control/v1/twins?window=twins-28d" |
    jq -e '.schema != null' >/dev/null
docker stop "$restored_panel" >/dev/null
printf '%s\n' 'damaged fixture' > "$root/private/backups/hashcrab-corrupt-fixture.zip"
chown 61123:61123 "$root/private/backups/hashcrab-corrupt-fixture.zip"
if retry_maintenance_lock "$root/deploy.sh" restore --archive hashcrab-corrupt-fixture.zip --name rejected; then exit 1; fi
rm -f "$root/private/backups/hashcrab-corrupt-fixture.zip"
printf '%s\n' '{"restoredPanel":true,"integrity":"ok","continuedIngestion":1,"replayedAdditionalEvents":0,"corruptCopyRejected":true}' > "$evidence/restore-continuity.json"
if [[ $reference == "$kit" ]]; then
    retry_maintenance_lock "$root/deploy.sh" indexnow-prepare > "$scratch/before-restart-indexnow.json"
fi
systemctl restart docker
for i in $(seq 1 30); do
    if request api --fail "https://api.$zone:$port/healthz" | jq -e '.status=="UP"' >/dev/null; then break; fi
    test "$i" -lt 30
    sleep 2
done
printf '%s\n' '{"sevenTLS":true,"separateSource":true,"closedFromOutside":true,"rotatedOnlyV1":true,"corruptRenewalPreservedTLS":true,"twoAccounts":true,"repeatPreservedSecrets":true,"backupAndRestore":true,"daemonRestart":true}' > "$evidence/fixture.json"
if [[ $reference == "$kit" ]]; then
    retry_maintenance_lock "$root/deploy.sh" indexnow-status --window twins-28d > "$evidence/indexnow-after-restart.json"
    cmp - "$evidence/indexnow-after-restart.json" < "$scratch/before-restart-indexnow.json"
    test "$(index_code climate-a)" = 404
    retry_maintenance_lock "$root/deploy.sh" doctor > "$evidence/installed-doctor.json"
    jq -e '.state=="READY" and (.tls|length)==7 and .liveTLS==.tls and .utc' "$evidence/installed-doctor.json" >/dev/null
    retry_maintenance_lock "$root/deploy.sh" metrics --window twins-28d > "$scratch/rehearsal-metrics.json"
    old_manifest=$(jq -er .manifestHash "$live/published/content/twins-manifest.json")
    retry_maintenance_lock "$root/deploy.sh" window-reschedule --t0 "$future" > "$evidence/reschedule.json"
    jq -e --arg future "$future" --arg old "$old_manifest" '.state=="RESCHEDULED" and .publicationUTC==$future and
        .previousManifestHash==$old and .manifestHash!=$old' "$evidence/reschedule.json" >/dev/null
    retry_maintenance_lock "$root/deploy.sh" window-reschedule --t0 "$future" | jq -e '.state=="UNCHANGED"' >/dev/null
    assert_public_status 404
    retry_maintenance_lock "$root/deploy.sh" metrics --window twins-28d > "$scratch/historical-metrics.json"
    jq -e --arg old "$old_manifest" '.manifestHash==$old' "$scratch/historical-metrics.json" >/dev/null
    actual=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    retry_maintenance_lock "$root/deploy.sh" window-prepare --window final-28d --offline > "$evidence/final-offline.json"
    jq -e '.state=="LOCAL_PLANNED" and .admission_mode==null' "$evidence/final-offline.json" >/dev/null
    jq -n --arg now "$actual" '{creationTime:$now,prefixes:[{ipv4Prefix:"198.51.100.0/24"}]}' > "$scratch/final-registry.json"
    retry_maintenance_lock "$root/deploy.sh" window-prepare --window final-28d --fixture-at "$actual" \
        --fixture-registry "$scratch/final-registry.json" > "$evidence/final-window.json"
    jq -e --arg hash "$(jq -er .manifestHash "$evidence/reschedule.json")" --arg start "${future%Z}.000000000" \
        '.manifest_hash==$hash and .starts_at==$start and .admission_mode==null and .state=="LOCAL_PLANNED" and .registryRetrievedAt' \
        "$evidence/final-window.json" >/dev/null
    if retry_maintenance_lock "$root/deploy.sh" admit --window twins-28d --fixture-at "$published" --evidence "$scratch/admission.json"; then exit 1; fi
    jq -n '{preservedRehearsal:true,refusedObsoleteAdmission:true,refusedRescheduleAfterAdmission:true,
      beforeOpen:true,verifiedBothEditions:true,finalRegistryPinned:true}' > "$evidence/reschedule-proof.json"
else
    period=$(date -u -d "$published" +%F)
    late=$(date -u -d "@$(( $(date -u -d "$published" +%s) + 35 * 86400 ))" +%Y-%m-%dT%H:%M:%SZ)
    metric_hash=$(retry_maintenance_lock "$root/deploy.sh" metrics --window twins-28d | jq -er '.hash')
    jq -n --arg when "$late" --arg day "$period" --arg url "https://climate-a.$zone$article" \
        '{schema:"twins-external.v1",source:"google-search",state:"partial",receivedAt:$when,
           periodFrom:$day,periodUntil:$day,timezone:"UTC",scope:"url",rows:[{url:$url,impressions:3,clicks:1}]}' > "$scratch/late.json"
    retry_maintenance_lock "$root/deploy.sh" external-import --window twins-28d --input "$scratch/late.json" > "$evidence/external-import.json"
    retry_maintenance_lock "$root/deploy.sh" external-import --window twins-28d --input "$scratch/late.json" | cmp - "$evidence/external-import.json"
    retry_maintenance_lock "$root/deploy.sh" external-status --window twins-28d > "$evidence/external-status.json"
    jq -e --arg late "$late" '."google-search".receivedAt==$late and ."google-search".rows[0].impressions==3' \
        "$evidence/external-status.json" >/dev/null
    retry_maintenance_lock "$root/deploy.sh" metrics --window twins-28d | jq -e --arg hash "$metric_hash" '.hash==$hash' >/dev/null
    test "$(freeze)" = "$frozen"
    jq -n --arg frozen "$frozen" --arg hash "$metric_hash" \
        '{lateAvailable:true,frozenHash:$frozen,metricHash:$hash,duplicateImportIdempotent:true}' > "$evidence/external-proof.json"
fi
