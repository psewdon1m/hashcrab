#!/usr/bin/env bash
set -euo pipefail

if [[ ( $# != 6 && $# != 7 ) || ( $1 != --stage && $1 != --enable ) ]]; then
  printf '%s\n' 'usage: install-twins.sh --stage|--enable REVIEWED_YAML PREFIX CERTIFICATE TLS_KEY PORT [INDEX_KEY_FILE]' >&2
  exit 64
fi
mode=$1
config=$(realpath -e -- "$2")
prefix=$3
cert=$(realpath -e -- "$4")
key=$(realpath -e -- "$5")
port=$6
index_key_file=${7:-}
source_dir=${HASHCRAB_SOURCE_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}
binary=${HASHCRAB_BINARY:-"$source_dir/hashcrab-linux-amd64"}
if [[ ! -x $binary && -x $source_dir/hashcrab ]]; then binary=$source_dir/hashcrab; fi
if [[ "$prefix" != /* || "$(realpath -m -- "$prefix")" != "$prefix" || -e "$prefix" || -L "$prefix" ]]; then
  printf '%s\n' 'installation requires a new absolute prefix' >&2
  exit 65
fi
if [[ "$("$binary" hosts --config "$config" --profile)" != seo-geo-twins.v1 ]]; then
  printf '%s\n' 'invalid profile for twins installation' >&2
  exit 65
fi
if [[ "$mode" == --enable ]]; then
  if [[ $EUID != 0 || $prefix != /srv/hashcrab/twins || ! -s /etc/hashcrab/twins-secrets.env ]]; then
    printf '%s\n' 'service installation requires root, the dedicated stack prefix and operator credentials' >&2
    exit 65
  fi
  if systemctl is-active --quiet nginx.service || systemctl is-active --quiet hashcrab-control.service; then
    printf '%s\n' 'the dedicated twins listeners must be available' >&2
    exit 65
  fi
fi

editorial=$source_dir/content/editorial
plan=$source_dir/content/twins/twin-plan.json
if [[ ! -d $editorial ]]; then editorial=$source_dir/editorial; fi
if [[ ! -f $plan ]]; then plan=$source_dir/twin-plan.json; fi
mkdir -p -- "$prefix/bin" "$prefix/inputs/editorial" "$prefix/releases" "$prefix/logs" "$prefix/private"
install -m 0755 -- "$binary" "$prefix/bin/hashcrab"
install -m 0640 -- "$plan" "$prefix/inputs/twin-plan.json"
for file in directions.json records.json sources.json review-receipts.json similarity-decisions.json; do
  if [[ $file == similarity-decisions.json && ! -f $editorial/$file ]]; then continue; fi
  install -m 0640 -- "$editorial/$file" "$prefix/inputs/editorial/$file"
done
cli=$prefix/bin/hashcrab
"$cli" twins-layout --config "$config" --prefix "$prefix" > "$prefix/config.yaml"
chmod 0640 "$prefix/config.yaml"
"$cli" hosts --config "$prefix/config.yaml" --json > "$prefix/roles.json"
for role in public agent control; do
  "$cli" hosts --config "$prefix/config.yaml" --role "$role" > "$prefix/$role.hosts"
done
[[ $(wc -l < "$prefix/public.hosts") -eq 4 && $(wc -l < "$prefix/agent.hosts") -eq 2 && $(wc -l < "$prefix/control.hosts") -eq 1 ]]
candidate=$prefix/releases/initial
"$cli" generate --config "$prefix/config.yaml" --out "$candidate" >/dev/null
index_key_options=()
if [[ -n "$index_key_file" ]]; then
  install -m 0644 -- "$index_key_file" "$prefix/inputs/indexnow.txt"
  index_key_options=(--index-key-file "$prefix/inputs/indexnow.txt")
fi
"$cli" twins-nginx --config "$prefix/config.yaml" --root "$candidate" --document-root "$prefix/current" \
  --certificate "$cert" --private-key "$key" --port "$port" "${index_key_options[@]}" > "$prefix/nginx.conf"
bash "$source_dir/deploy/twins-switch.sh" "$cli" "$prefix/config.yaml" "$prefix/releases" "$candidate" "$prefix/current" >/dev/null
if [[ "$mode" == --enable ]]; then "$cli" registry-update --config "$prefix/config.yaml" --activate >/dev/null; fi
"$cli" twins-import --config "$prefix/config.yaml" --root "$prefix/current" --window twins-28d

if [[ "$mode" == --enable ]]; then
  getent group hashcrab-published >/dev/null || groupadd --system hashcrab-published
  for user in hashcrab-twins hashcrab-reader; do
    id "$user" >/dev/null 2>&1 || useradd --system --gid hashcrab-published --no-create-home --shell /usr/sbin/nologin "$user"
  done
  usermod -a -G hashcrab-published www-data
  chgrp -R hashcrab-published "$prefix/inputs" "$prefix/releases"
  chgrp hashcrab-published "$prefix/config.yaml"
  chown -R hashcrab-twins:hashcrab-published "$prefix/private"
  chmod 0700 "$prefix/private"
  chown www-data:hashcrab-published "$prefix/logs"
  chmod 0750 "$prefix/logs"
  for log in edge.ndjson twins-operations.ndjson; do
    touch "$prefix/logs/$log"
    chown www-data:hashcrab-published "$prefix/logs/$log"
    chmod 0640 "$prefix/logs/$log"
  done
  temp_nginx=$(mktemp "$prefix/.nginx.XXXXXXXX")
  { printf 'user www-data;\n'; cat "$prefix/nginx.conf"; } > "$temp_nginx"
  mv -f -- "$temp_nginx" "$prefix/nginx.conf"
  nginx -t -c "$prefix/nginx.conf"
  install -m 0644 "$source_dir"/deploy/twins-systemd/hashcrab-twins-* /etc/systemd/system/
  install -m 0644 "$source_dir/deploy/logrotate/hashcrab-twins" /etc/logrotate.d/hashcrab-twins
  systemctl daemon-reload
  systemctl enable --now hashcrab-twins-control.service hashcrab-twins-reader.service hashcrab-twins-edge.service \
    hashcrab-twins-intake.timer hashcrab-twins-monitor.timer hashcrab-twins-daily.timer
fi

