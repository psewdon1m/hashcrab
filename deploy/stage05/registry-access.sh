#!/usr/bin/env bash
# Run with the package-read-only workflow token, never a personal key.
set -euo pipefail
[[ $# == 2 ]] || exit 64
mkdir -p "$DOCKER_CONFIG"
chmod 0700 "$DOCKER_CONFIG"
mode=anonymous
while IFS= read -r image; do
    if ! docker pull --platform linux/amd64 "$image" >/dev/null; then
        test "$mode" = anonymous
        test -n "${GHCR_READ_TOKEN:-}" || { printf '%s\n' 'GHCR requires read access to both packages' >&2; exit 1; }
        printf '%s' "$GHCR_READ_TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
        mode=package-read
        docker pull --platform linux/amd64 "$image" >/dev/null
    fi
done < <(jq -er '.images[]' "$1")
jq -n --arg mode "$mode" '{access:$mode,packageWritePermission:false}' > "$2"
