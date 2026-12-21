#!/usr/bin/env bash
set -euo pipefail

prefix=${1:-/srv/hashcrab/twins}
port=${2:-443}
cli=$prefix/bin/hashcrab
config=$prefix/config.yaml
"$cli" preflight --config "$config" --root "$prefix/current"
port_suffix=
if [[ "$port" != 443 ]]; then port_suffix=":$port"; fi

probe() {
  curl --noproxy '*' --proto '=https' --fail --silent --show-error --resolve "$1:$port:127.0.0.1" "https://$1$port_suffix$2"
}
probe_role() {
  local role=$1 host data
  while IFS= read -r host; do
    case "$role" in
      public)
        data=$(probe "$host" /)
        [[ $data == *'<body>'* ]]
        probe "$host" /robots.txt >/dev/null
        ;;
      agent)
        data=$(probe "$host" /.well-known/c4c.json)
        [[ $data == *'"mode": "OFF"'* ]]
        ;;
      control)
        data=$(probe "$host" /healthz)
        [[ $data == *'"status":"UP"'* ]]
        ;;
    esac
  done <<< "$("$cli" hosts --config "$config" --role "$role")"
}
for role in public agent control; do probe_role "$role"; done

