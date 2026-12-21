#!/usr/bin/env bash
set -euo pipefail

if [[ ${EUID} -ne 0 ]]; then
  echo "bootstrap.sh must run as root on a dedicated Debian/Ubuntu VPS" >&2
  exit 1
fi
: "${HASHCRAB_RELEASE_URL:?set the immutable release bundle URL}"
: "${HASHCRAB_RELEASE_SHA256:?set the release bundle SHA-256}"
: "${HASHCRAB_CONFIG_SOURCE:?set an absolute path to the reviewed production YAML}"
: "${HASHCRAB_ACME_EMAIL:?set the ACME account email}"

if [[ ${HASHCRAB_CONFIG_SOURCE} != /* || ! -f ${HASHCRAB_CONFIG_SOURCE} ]]; then
  echo "HASHCRAB_CONFIG_SOURCE must name an existing absolute-path production YAML" >&2
  exit 1
fi
if grep -Eq '\.example([^a-z0-9.-]|$)' "${HASHCRAB_CONFIG_SOURCE}"; then
  echo "replace every .example hostname in HASHCRAB_CONFIG_SOURCE before bootstrap" >&2
  exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl unzip openssl nginx certbot chrony sqlite3
timedatectl set-timezone UTC
systemctl enable --now chrony.service
if [[ $(timedatectl show -p NTPSynchronized --value) != yes ]]; then
  echo "system clock is not synchronized" >&2
  exit 1
fi

workdir=$(mktemp -d /tmp/hashcrab-bootstrap.XXXXXX)
cleanup() { rm -rf -- "${workdir}"; }
trap cleanup EXIT
curl --fail --location --proto '=https' --tlsv1.2 "${HASHCRAB_RELEASE_URL}" --output "${workdir}/release.zip"
printf '%s  %s\n' "${HASHCRAB_RELEASE_SHA256}" "${workdir}/release.zip" | sha256sum --check --strict
unzip -q "${workdir}/release.zip" -d "${workdir}/release"

bundle_root="${workdir}/release"
if [[ ! -x ${bundle_root}/hashcrab-linux-amd64 ]]; then
  bundle_root=$(find "${workdir}/release" -mindepth 1 -maxdepth 1 -type d -exec test -x '{}/hashcrab-linux-amd64' ';' -print -quit)
fi
if [[ -z ${bundle_root} || ! -x ${bundle_root}/hashcrab-linux-amd64 ]]; then
  echo "release archive does not contain hashcrab-linux-amd64" >&2
  exit 1
fi
hosts=$("${bundle_root}/hashcrab-linux-amd64" hosts --config "${HASHCRAB_CONFIG_SOURCE}")
if [[ -f /etc/hashcrab/lab.yaml ]]; then
  installed_hosts=$("${bundle_root}/hashcrab-linux-amd64" hosts --config /etc/hashcrab/lab.yaml)
  if [[ ${installed_hosts} != "${hosts}" ]]; then
    echo "installed hostnames differ from the reviewed configuration" >&2
    exit 1
  fi
fi
read -r -a names <<< "${hosts}"
cert_args=()
for host in "${names[@]}"; do
  if [[ ${host} == *.example ]]; then
    echo "replace example hostnames before requesting a certificate" >&2
    exit 1
  fi
  cert_args+=(--domain "${host}")
done
systemctl stop nginx.service || true
certbot certonly --standalone --non-interactive --agree-tos --email "${HASHCRAB_ACME_EMAIL}" --cert-name hashcrab-lab "${cert_args[@]}"

HASHCRAB_SOURCE_DIR="${bundle_root}" \
  HASHCRAB_BINARY="${bundle_root}/hashcrab-linux-amd64" \
  HASHCRAB_CONFIG_SOURCE="${HASHCRAB_CONFIG_SOURCE}" \
  "${bundle_root}/deploy/install.sh"
