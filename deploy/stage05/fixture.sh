#!/usr/bin/env bash
# Run only on a clean, disposable Ubuntu runner with Docker and host Nginx.
set -euo pipefail
[[ $# == 2 ]] || { printf '%s\n' 'usage: fixture.sh VERIFIED_KIT EVIDENCE_DIR' >&2; exit 64; }
kit=$(realpath -e -- "$1")
evidence=$(realpath -m -- "$2")
mkdir -m 0750 -p "$evidence"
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
"${runner[@]}" prepare --zone "$zone" --published 2027-01-15T00:00:00Z --snapshot editorial-twins.v1 \
    --tls-root "$tls/live" --tls-ca "$tls/ca.pem" --nginx-port "$port" \
    --owner-fd 3 --readonly-fd 4 3<<<"$owner" 4<<<"$visitor" > "$evidence/prepare.json"
pre_hash=$(sha256sum "$root/.env" | cut -d' ' -f1)
"${runner[@]}" prepare >/dev/null
test "$pre_hash" = "$(sha256sum "$root/.env" | cut -d' ' -f1)"
test "$(stat -c %a "$root/.env")" = 600
"${runner[@]}" doctor > "$evidence/doctor.json"
"${runner[@]}" install > "$evidence/install.json"
"$root/deploy.sh" install > "$evidence/repeat.json"
jq -e '.state == "UNCHANGED"' "$evidence/repeat.json" >/dev/null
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
"$root/deploy.sh" tls-reload > "$evidence/tls-reload.json"
tls_hashes > "$evidence/tls-after.txt"
test "$(paste "$evidence/tls-before.txt" "$evidence/tls-after.txt" | awk '$1!=$2{print NR}')" = 3
ln -sfn "../../archive/climate-a.$zone/privkey1.pem" "$tls/live/climate-a.$zone/privkey.pem"
if "$root/deploy.sh" tls-reload; then exit 1; fi
tls_hashes | cmp - "$evidence/tls-after.txt"
ln -sfn "../../archive/climate-a.$zone/privkey2.pem" "$tls/live/climate-a.$zone/privkey.pem"
for pair in "owner:$owner" "readonly:$visitor"; do
    account=$(cut -d: -f1 <<<"$pair")
    printf %s "$(cut -d: -f2- <<<"$pair")" > "$scratch/password"
    code=$(request api -o /dev/null -c "$scratch/cookie" -w '%{http_code}' \
        --data-urlencode "username=$account" --data-urlencode "password@$scratch/password" "https://api.$zone:$port/login")
    test "$code" = 303
    request api --fail -b "$scratch/cookie" "https://api.$zone:$port/twins" >/dev/null
done
test "$(request climate-a -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/mcp")" = 405
test "$(request climate-b -o /dev/null -w '%{http_code}' "https://climate-b.$zone:$port/mcp")" = 404
ip netns add hc-stage05
ip link add hc-stage05-host type veth peer name hc-stage05-client
ip link set hc-stage05-client netns hc-stage05
ip addr add 192.0.2.1/30 dev hc-stage05-host
ip link set hc-stage05-host up
ip -n hc-stage05 addr add 192.0.2.2/30 dev hc-stage05-client
ip -n hc-stage05 link set hc-stage05-client up
ip -n hc-stage05 link set lo up
closed=$(ip netns exec hc-stage05 curl --noproxy '*' -s --max-time 5 --cacert "$tls/ca.pem" \
    --resolve "climate-a.$zone:$port:192.0.2.1" -o /dev/null -w '%{http_code}' "https://climate-a.$zone:$port/")
test "$closed" = 404
jq -se 'any(.[]; .sourceIp == "192.0.2.2" and .status == 404)' "$root/edge/edge.ndjson" >/dev/null
"$root/deploy.sh" _job intake > "$evidence/intake.json"
"$root/deploy.sh" status > "$evidence/status.json"
jq -e '.events > 0' "$evidence/status.json" >/dev/null
"$root/deploy.sh" backup > "$evidence/backup.json"
"$root/deploy.sh" restore --archive "$(jq -er .backup "$evidence/backup.json")" --name clean > "$evidence/restore.json"
systemctl restart docker
for i in $(seq 1 30); do
    if request api --fail "https://api.$zone:$port/healthz" | jq -e '.status=="UP"' >/dev/null; then break; fi
    test "$i" -lt 30
    sleep 2
done
printf '%s\n' '{"sevenTLS":true,"separateSource":true,"closedFromOutside":true,"rotatedOnlyV1":true,"corruptRenewalPreservedTLS":true,"twoAccounts":true,"repeatPreservedSecrets":true,"backupAndRestore":true,"daemonRestart":true}' > "$evidence/fixture.json"
