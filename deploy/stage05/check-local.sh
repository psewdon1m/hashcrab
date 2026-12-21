#!/usr/bin/env bash
set -euo pipefail
repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
cd "$repo"
export PYTHONDONTWRITEBYTECODE=1
python3 -m unittest discover -s deploy/stage05 -p 'test_*.py'
for s in deploy/stage05/*.sh; do bash -n "$s"; done
revision=$(git rev-parse HEAD)
version=v0.0.2
dir=$(mktemp -d)
if [[ $# == 1 ]]; then dir=$1; mkdir -p "$dir"; fi
for role in app reader; do
    image="hashcrab-acceptance-$role:sha-$revision"
    docker buildx build --platform linux/amd64 --target "$role" --build-arg "VERSION=$version" \
        --build-arg "REVISION=$revision" --load --tag "$image" .
    docker image inspect "$image" | jq -e --arg rev "$revision" --arg role "$role" \
       '.[0] | .Os=="linux" and .Architecture=="amd64" and .Config.Labels["org.opencontainers.image.revision"]==$rev
        and .Config.User==(if $role == "app" then "61123:61123" else "61124:61124" end)' > "$dir/$role-image.json"
    container=$(docker create --network none "$image")
    docker export "$container" | tar -tf - > "$dir/$role-files.txt"
    docker rm "$container" >/dev/null
    if grep -Ei '(^|/)(\.env|private|runtime|secrets|var/log|\.git)(/|$)' "$dir/$role-files.txt"; then
        printf '%s\n' 'private file entered runtime image' >&2
        exit 1
    fi
done
docker run --rm --network none "hashcrab-acceptance-app:sha-$revision" version --json |
    jq -e --arg rev "$revision" --arg version "$version" '.revision == $rev and .version == $version'
test -s docs/stage-05/ACCEPTANCE.md
test -s docs/stage-05/APPLICABILITY.md
test -s docs/stage-05/RUNBOOK.md
