#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 5 && $# -ne 6 ]]; then
    printf '%s\n' 'usage: twins-switch.sh HASHCRAB CONFIG RELEASE_ROOT RELEASE CURRENT [COMPARISON_SHA256]' >&2
    exit 64
fi

cli=$1
config=$2
releases=$(realpath -e -- "$3")
release=$(realpath -e -- "$4")
current=$5
approval=${6:-}
case "$release/" in
    "$releases/"*) ;;
    *) printf '%s\n' 'release is outside the configured release root' >&2; exit 65 ;;
esac
if [[ "$release" == "$releases" || "$current" != /* ]] || [[ -e "$current" && ! -L "$current" ]]; then
    printf '%s\n' 'invalid candidate or activation link' >&2
    exit 65
fi

parent=$(dirname -- "$current")
lock="$parent/.twins-switch.lock"
if ! mkdir -- "$lock"; then
    printf '%s\n' 'activation already in progress' >&2
    exit 75
fi
trap 'rm -f -- "$lock/next"; rmdir -- "$lock"' EXIT

if [[ -L "$current" ]]; then
    "$cli" twins-diff --config "$config" --current "$current" --candidate "$release" --require-reviewed --approval "$approval"
else
    "$cli" preflight --config "$config" --root "$release"
fi
ln -s -- "$release" "$lock/next"
mv -Tf -- "$lock/next" "$current"

