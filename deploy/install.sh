#!/usr/bin/env bash
set -euo pipefail

if [[ ${EUID} -ne 0 ]]; then
  echo "install.sh must run as root" >&2
  exit 1
fi

SOURCE_DIR=${HASHCRAB_SOURCE_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
BINARY=${HASHCRAB_BINARY:-${SOURCE_DIR}/hashcrab-linux-amd64}
CONFIG_SOURCE=${HASHCRAB_CONFIG_SOURCE:-${SOURCE_DIR}/deploy/config/lab.production.yaml}

if [[ -x ${BINARY} && -f ${CONFIG_SOURCE} ]] && [[ $("${BINARY}" hosts --config "${CONFIG_SOURCE}" --profile) == seo-geo-twins.v1 ]]; then
  exec bash "${SOURCE_DIR}/deploy/install-twins.sh" --enable "${CONFIG_SOURCE}" /srv/hashcrab/twins \
    /etc/letsencrypt/live/hashcrab-lab/fullchain.pem /etc/letsencrypt/live/hashcrab-lab/privkey.pem 443
fi

for required in "${BINARY}" "${CONFIG_SOURCE}" "${SOURCE_DIR}/deploy/nginx/hashcrab.conf"; do
  if [[ ! -f ${required} ]]; then
    echo "required installation input is missing: ${required}" >&2
    exit 1
  fi
done
for required in directions.json sources.json records.json review-receipts.json; do
  if [[ ! -f ${SOURCE_DIR}/content/editorial/${required} ]]; then
    echo "required editorial input is missing: ${required}" >&2
    exit 1
  fi
done
hosts=$("${BINARY}" hosts --config "${CONFIG_SOURCE}")
if [[ ${hosts} == *.example && ${HASHCRAB_ALLOW_EXAMPLE_DOMAINS:-0} != 1 ]]; then
  echo "replace all .example hostnames in the production config before installation" >&2
  exit 1
fi
if [[ -f /etc/hashcrab/lab.yaml ]]; then
  installed_hosts=$("${BINARY}" hosts --config /etc/hashcrab/lab.yaml)
  if [[ ${installed_hosts} != "${hosts}" ]]; then
    echo "installed hostnames differ from the reviewed configuration" >&2
    exit 1
  fi
fi
if [[ ! -s /etc/letsencrypt/live/hashcrab-lab/fullchain.pem || ! -s /etc/letsencrypt/live/hashcrab-lab/privkey.pem ]]; then
  echo "TLS certificate hashcrab-lab is missing; run bootstrap or provision it first" >&2
  exit 1
fi

getent group hashcrab >/dev/null || groupadd --system hashcrab
id hashcrab >/dev/null 2>&1 || useradd --system --gid hashcrab --home-dir /var/lib/hashcrab --shell /usr/sbin/nologin hashcrab
usermod -a -G hashcrab www-data

install -d -o root -g hashcrab -m 0750 /opt/hashcrab/bin /etc/hashcrab
install -d -o hashcrab -g hashcrab -m 0750 /var/lib/hashcrab /var/lib/hashcrab/backups /var/lib/hashcrab/archives /srv/hashcrab
install -d -o hashcrab -g hashcrab -m 0750 /run/hashcrab /run/hashcrab/safety
install -d -o www-data -g hashcrab -m 0750 /var/log/nginx
install -m 0755 "${BINARY}" /opt/hashcrab/bin/hashcrab
install -d -o root -g hashcrab -m 0750 /etc/hashcrab/editorial
for source in directions.json sources.json records.json review-receipts.json similarity-decisions.json; do
  if [[ -f ${SOURCE_DIR}/content/editorial/${source} ]]; then
    install -m 0640 -o root -g hashcrab "${SOURCE_DIR}/content/editorial/${source}" /etc/hashcrab/editorial/
  fi
done

if [[ ! -f /etc/hashcrab/lab.yaml ]]; then
  stage_config=$(mktemp /etc/hashcrab/.lab.XXXXXXXX)
  trap 'rm -f -- "${stage_config}"' EXIT
  sed -E 's#^([[:space:]]+)directory:.*$#\1directory: /etc/hashcrab/editorial#' "${CONFIG_SOURCE}" > "${stage_config}"
  if ! /opt/hashcrab/bin/hashcrab content-check --config "${stage_config}" | grep '"publishable": true' >/dev/null; then
    echo "production installation requires an accepted editorial corpus" >&2
    exit 1
  fi
  install -m 0640 -o root -g hashcrab "${stage_config}" /etc/hashcrab/lab.yaml
fi
if ! /opt/hashcrab/bin/hashcrab content-check --config /etc/hashcrab/lab.yaml | grep '"publishable": true' >/dev/null; then
  echo "production configuration must select an accepted editorial corpus" >&2
  exit 1
fi

if [[ ! -f /etc/hashcrab/secrets.env ]]; then
  umask 077
  encryption_key=$(openssl rand -base64 32)
  fingerprint_key=$(openssl rand -base64 32)
  session_key=$(openssl rand -base64 32)
  internal_token=$(openssl rand -hex 32)
  owner_password=$(openssl rand -base64 24 | tr -d '\n')
  readonly_password=$(openssl rand -base64 24 | tr -d '\n')
  owner_hash=$(printf '%s\n' "${owner_password}" | /opt/hashcrab/bin/hashcrab hash-password)
  readonly_hash=$(printf '%s\n' "${readonly_password}" | /opt/hashcrab/bin/hashcrab hash-password)
  {
    printf "HASHCRAB_ENCRYPTION_KEY='%s'\n" "${encryption_key}"
    printf "HASHCRAB_FINGERPRINT_KEY='%s'\n" "${fingerprint_key}"
    printf "HASHCRAB_PREVIOUS_FINGERPRINT_KEY=''\n"
    printf "HASHCRAB_SESSION_KEY='%s'\n" "${session_key}"
    printf "HASHCRAB_OWNER_PASSWORD_HASH='%s'\n" "${owner_hash}"
    printf "HASHCRAB_READONLY_PASSWORD_HASH='%s'\n" "${readonly_hash}"
    printf "HASHCRAB_INTERNAL_TOKEN='%s'\n" "${internal_token}"
  } > /etc/hashcrab/secrets.env
  chmod 0600 /etc/hashcrab/secrets.env
  chown root:hashcrab /etc/hashcrab/secrets.env
  printf 'Hashcrab owner password (shown once): %s\n' "${owner_password}"
  printf 'Hashcrab readonly password (shown once): %s\n' "${readonly_password}"
fi

set -a
# shellcheck disable=SC1091
source /etc/hashcrab/secrets.env
set +a
if [[ ! ${HASHCRAB_INTERNAL_TOKEN:-} =~ ^[a-f0-9]{64}$ ]]; then
  echo "HASHCRAB_INTERNAL_TOKEN must be 64 lowercase hexadecimal characters" >&2
  exit 1
fi
{
  # shellcheck disable=SC2016 # Nginx variable names are intentional literals.
  printf 'map $http_x_hashcrab_internal_token $hashcrab_traffic_origin {\n'
  printf '  default "external";\n'
  printf '  "%s" "internal";\n' "${HASHCRAB_INTERNAL_TOKEN}"
  printf '}\n\n'
  # shellcheck disable=SC2016 # Nginx variable names are intentional literals.
  printf 'map $hashcrab_traffic_origin $hashcrab_origin_reason {\n'
  printf '  default "public_edge";\n'
  printf '  "internal" "authenticated_monitor";\n'
  printf '}\n'
} > /etc/hashcrab/internal-origin-map.conf
chmod 0640 /etc/hashcrab/internal-origin-map.conf
chown root:hashcrab /etc/hashcrab/internal-origin-map.conf

install -m 0644 "${SOURCE_DIR}/deploy/nginx/hashcrab-tls.conf" /etc/nginx/snippets/hashcrab-tls.conf
read -r -a names <<< "${hosts}"
public_hosts="${names[*]:0:3}"
agent_hosts="${names[*]:3:3}"
control_host="${names[6]}"
sed -e "s/__PUBLIC_HOSTS__/${public_hosts}/g" -e "s/__AGENT_HOSTS__/${agent_hosts}/g" -e "s/__CONTROL_HOST__/${control_host}/g" -e "s/__ALL_HOSTS__/${public_hosts} ${agent_hosts} ${control_host}/g" \
  "${SOURCE_DIR}/deploy/nginx/hashcrab.conf" > /etc/nginx/conf.d/hashcrab.conf
chmod 0644 /etc/nginx/conf.d/hashcrab.conf
install -m 0640 -o hashcrab -g hashcrab "${SOURCE_DIR}/deploy/nginx/safety.inc" /run/hashcrab/safety/current.conf
install -m 0644 "${SOURCE_DIR}/deploy/tmpfiles/hashcrab.conf" /usr/lib/tmpfiles.d/hashcrab.conf
systemd-tmpfiles --create /usr/lib/tmpfiles.d/hashcrab.conf
install -m 0644 "${SOURCE_DIR}/deploy/logrotate/hashcrab-edge" /etc/logrotate.d/hashcrab-edge
install -m 0644 "${SOURCE_DIR}"/deploy/systemd/hashcrab-* /etc/systemd/system/

if [[ ! -f /srv/hashcrab/release/corpus-manifest.json ]]; then
  runuser -u hashcrab -- /usr/bin/env \
    HASHCRAB_ENCRYPTION_KEY="${HASHCRAB_ENCRYPTION_KEY}" \
    HASHCRAB_FINGERPRINT_KEY="${HASHCRAB_FINGERPRINT_KEY}" \
    HASHCRAB_SESSION_KEY="${HASHCRAB_SESSION_KEY}" \
    /opt/hashcrab/bin/hashcrab prepare --config /etc/hashcrab/lab.yaml --root /srv/hashcrab/release --refresh-registry
else
  runuser -u hashcrab -- /opt/hashcrab/bin/hashcrab preflight --config /etc/hashcrab/lab.yaml --root /srv/hashcrab/release
  runuser -u hashcrab -- /opt/hashcrab/bin/hashcrab registry-update --config /etc/hashcrab/lab.yaml
  runuser -u hashcrab -- /opt/hashcrab/bin/hashcrab import --config /etc/hashcrab/lab.yaml --manifest /srv/hashcrab/release/corpus-manifest.json
fi

touch /var/log/nginx/hashcrab-edge.jsonl
chown www-data:hashcrab /var/log/nginx/hashcrab-edge.jsonl
chmod 0640 /var/log/nginx/hashcrab-edge.jsonl

nginx -t
systemctl daemon-reload
systemctl enable --now chrony.service nginx.service hashcrab-control.service
systemctl enable --now hashcrab-ingest.timer hashcrab-classify.timer hashcrab-aggregate.timer hashcrab-registry.timer hashcrab-safety.timer hashcrab-monitor.timer hashcrab-backup.timer hashcrab-retention.timer
systemctl restart nginx.service hashcrab-control.service
curl --fail --silent --show-error http://127.0.0.1:8080/healthz >/dev/null
echo "Hashcrab installation completed; run deploy/preflight.sh before Day 0."
