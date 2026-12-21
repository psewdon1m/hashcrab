#!/usr/bin/env bash
set -euo pipefail

CONFIG=${HASHCRAB_CONFIG:-/etc/hashcrab/lab.yaml}
ROOT=${HASHCRAB_RELEASE_ROOT:-/srv/hashcrab/release}
TWINS_ROOT=${HASHCRAB_TWINS_ROOT:-/srv/hashcrab/twins}

if [[ -x "$TWINS_ROOT/bin/hashcrab" && -f "$TWINS_ROOT/config.yaml" ]]; then
  exec bash "$(dirname "${BASH_SOURCE[0]}")/preflight-twins.sh" "$TWINS_ROOT" "${HASHCRAB_TWINS_PORT:-443}"
fi

if [[ $(timedatectl show -p NTPSynchronized --value) != yes ]]; then
  echo "FAIL: system clock is not synchronized" >&2
  exit 1
fi
if [[ $(timedatectl show -p Timezone --value) != UTC ]]; then
  echo "FAIL: system timezone is not UTC" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1091
source /etc/hashcrab/secrets.env
set +a
hashcrab_cmd() {
  runuser -u hashcrab -- /usr/bin/env \
    HASHCRAB_ENCRYPTION_KEY="${HASHCRAB_ENCRYPTION_KEY}" \
    HASHCRAB_FINGERPRINT_KEY="${HASHCRAB_FINGERPRINT_KEY}" \
    HASHCRAB_PREVIOUS_FINGERPRINT_KEY="${HASHCRAB_PREVIOUS_FINGERPRINT_KEY:-}" \
    HASHCRAB_SESSION_KEY="${HASHCRAB_SESSION_KEY}" \
    HASHCRAB_INTERNAL_TOKEN="${HASHCRAB_INTERNAL_TOKEN}" \
    /opt/hashcrab/bin/hashcrab "$@"
}
hosts=$(hashcrab_cmd hosts --config "${CONFIG}")
read -r -a names <<< "${hosts}"
hashcrab_cmd preflight --config "${CONFIG}" --root "${ROOT}" >/dev/null
hashcrab_cmd migrate --config "${CONFIG}" >/dev/null

for unit in chrony.service nginx.service hashcrab-control.service \
  hashcrab-ingest.timer hashcrab-classify.timer hashcrab-aggregate.timer \
  hashcrab-registry.timer hashcrab-safety.timer hashcrab-monitor.timer \
  hashcrab-backup.timer hashcrab-retention.timer; do
  if ! systemctl is-active --quiet "${unit}"; then
    echo "FAIL: required systemd unit is not active: ${unit}" >&2
    exit 1
  fi
done

preflight_started=$(date -u +%Y-%m-%dT%H:%M:%SZ)

for host in "${names[@]:0:3}"; do
  base="https://${host}"
  curl --fail --silent --show-error --header "X-Hashcrab-Internal-Token: ${HASHCRAB_INTERNAL_TOKEN}" "${base}/" | grep -q '<link rel="canonical"'
  curl --fail --silent --show-error --header "X-Hashcrab-Internal-Token: ${HASHCRAB_INTERNAL_TOKEN}" "${base}/robots.txt" | grep -q "Sitemap: ${base}/sitemap-index.xml"
  curl --fail --silent --show-error --header "X-Hashcrab-Internal-Token: ${HASHCRAB_INTERNAL_TOKEN}" "${base}/sitemap-index.xml" >/dev/null
  curl --fail --silent --show-error --header "X-Hashcrab-Internal-Token: ${HASHCRAB_INTERNAL_TOKEN}" "${base}/feed.xml" >/dev/null
done
for host in "${names[@]:3:3}"; do
  curl --fail --silent --show-error --header "X-Hashcrab-Internal-Token: ${HASHCRAB_INTERNAL_TOKEN}" "https://${host}/.well-known/c4c.json" | grep -q '"mode": "OFF"'
done
curl --fail --silent --show-error "https://${names[6]}/healthz" | grep -q '"status":"UP"'

hashcrab_cmd ingest --config "${CONFIG}" --all-files >/dev/null
internal_count=$(runuser -u hashcrab -- /usr/bin/sqlite3 /var/lib/hashcrab/hashcrab.db "SELECT COUNT(*) FROM request_facts WHERE traffic_origin='internal' AND timestamp >= '${preflight_started}';")
if [[ ${internal_count} -lt 1 ]]; then
  echo "FAIL: authenticated preflight traffic was not marked internal" >&2
  exit 1
fi
hashcrab_cmd backup --config "${CONFIG}" >/dev/null
latest=$(find /var/lib/hashcrab/backups -maxdepth 1 -type f -name '*.zip' -printf '%T@ %p\n' | sort -nr | head -n 1 | cut -d' ' -f2-)
restore_target="/var/lib/hashcrab/restore-tests/hashcrab-$(date -u +%Y%m%dT%H%M%SZ).db"
hashcrab_cmd restore --path "${latest}" --target "${restore_target}" >/dev/null
echo "PASS: offline corpus, live discovery, internal marking, backup, and clean restore"
