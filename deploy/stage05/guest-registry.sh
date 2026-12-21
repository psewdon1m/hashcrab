#!/usr/bin/env bash
# Mock hostname and CA are installed only inside the disposable Ubuntu guest.
set -euo pipefail
test "$(hostname)" = hashcrab-stage05-ci
test -e /dev/vda
test -d /home/ubuntu/images
root=$(mktemp -d /var/tmp/hashcrab-local-registry.XXXXXXXX)
chmod 0700 "$root"
official=docker.io/library/registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373
docker pull "$official"
openssl req -new -x509 -nodes -days 3 -newkey rsa:2048 -subj /CN=ghcr.io -addext subjectAltName=DNS:ghcr.io \
    -keyout "$root/tls.key" -out "$root/tls.crt" >/dev/null 2>&1
mkdir -p /etc/docker/certs.d/ghcr.io
install -m 0644 "$root/tls.crt" /etc/docker/certs.d/ghcr.io/ca.crt
install -m 0644 "$root/tls.crt" /usr/local/share/ca-certificates/hc-fixture-registry.crt
update-ca-certificates
printf '\n127.0.0.1 ghcr.io\n' >> /etc/hosts
test "$(getent ahosts ghcr.io | awk '{print $1}' | sort -u)" = 127.0.0.1
# Reload both trust stores before the first request to the fixture registry.
systemctl stop docker.service docker.socket
systemctl restart containerd.service
systemctl start docker.service
docker run -d --name hashcrab-fixture-registry -p 127.0.0.1:443:5000 \
    -v "$root/tls.crt:/certs/cert:ro" -v "$root/tls.key:/certs/key:ro" \
    -e REGISTRY_HTTP_TLS_CERTIFICATE=/certs/cert -e REGISTRY_HTTP_TLS_KEY=/certs/key "$official"
for attempt in $(seq 1 30); do
    if registry_ip=$(curl --noproxy '*' -fsS --max-time 3 -o /dev/null -w '%{remote_ip}' https://ghcr.io/v2/) &&
        [[ $registry_ip == 127.0.0.1 ]]; then break; fi
    test "$attempt" -lt 30
    sleep 1
done
for spec in "kit:v0.0.2" "reference:v0.0.1"; do
    dir="/home/ubuntu/${spec%:*}"
    version="${spec#*:}"
    for role in app reader; do
        repository=ghcr.io/psewdon1m/hashcrab
        if [[ $role == reader ]]; then repository="$repository-reader"; fi
        docker load -i "/home/ubuntu/images/$role-$version.tar"
        docker tag "hashcrab-vm-$role:$version" "$repository:fixture-$version"
        docker push "$repository:fixture-$version" > "$root/$role.push"
        digest=$(sed -nE 's/.*digest: (sha256:[0-9a-f]{64}) .*/\1/p' "$root/$role.push" | tail -1)
        test "${#digest}" -eq 71
        jq --arg r "$role" --arg ref "$repository@$digest" '.images[$r]=$ref' "$dir/deployment.json" > "$dir/temp-manifest"
        mv "$dir/temp-manifest" "$dir/deployment.json"
    done
done
