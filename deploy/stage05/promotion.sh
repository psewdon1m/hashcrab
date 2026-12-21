#!/usr/bin/env bash
set -euo pipefail
mode=$1
manifest=$2
previous=$3
tag=$(jq -er .version "$manifest")
repo=psewdon1m/hashcrab
main=ghcr.io/$repo
reader=ghcr.io/$repo-reader
tag_digest() {
    docker buildx imagetools inspect "$1" --format '{{json .Manifest}}' | jq -er '.digest'
}
optional_digest() {
    local result
    if result=$(docker buildx imagetools inspect "$1" --format '{{json .Manifest}}' 2>&1); then
        jq -er '.digest' <<<"$result"
    elif grep -Eiq '(manifest unknown|not found)' <<<"$result"; then
        return 0
    else
        printf '%s\n' 'Cannot establish the previous registry pointer' >&2
        return 1
    fi
}
pointer() {
    local name=$1 ref=$2
    local digest
    digest=$(jq -er --arg ref "$name" '.images[$ref]' "$manifest")
    docker buildx imagetools create --tag "$ref" "$digest"
    test "$(tag_digest "$ref")" = "${digest##*@}"
}
restore() {
    local failed=0 role repository prior
    for role in app reader; do
        repository=$main
        if [[ $role == reader ]]; then repository=$reader; fi
        prior=$(jq -r --arg role "$role" '.[$role]' "$previous")
        if [[ $prior == null ]]; then
            # The failed version is owned by this run. Delete it only if that
            # exact manifest became latest and the previous alias was absent.
            now=$(optional_digest "$repository:latest") || { failed=1; continue; }
            candidate=$(jq -er --arg role "$role" '.images[$role]' "$manifest")
            if [[ -n $now && $now == "${candidate##*@}" ]]; then
                local package="${repository##*/}" version_id
                version_id=$(gh api --paginate "/users/psewdon1m/packages/container/$package/versions?per_page=100" |
                    jq -ers --arg d "$now" --arg sha "sha-$(jq -er .revision "$manifest")" \
                    'add | map(select(.name == $d and (.metadata.container.tags | index($sha)))) | if length==1 then .[0].id else error("cannot identify owned unpublished version") end') ||
                    { failed=1; continue; }
                gh api --method DELETE "/users/psewdon1m/packages/container/$package/versions/$version_id" || failed=1
            fi
        else
            docker buildx imagetools create --tag "$repository:latest" "$repository@$prior" &&
                test "$(tag_digest "$repository:latest")" = "$prior" || failed=1
        fi
    done
    if gh release view "$tag" --repo "$repo" --json isDraft > /dev/null 2>&1; then
        gh release edit "$tag" --repo "$repo" --draft=true --latest=false || failed=1
    fi
    prior_release=$(jq -er .release "$previous") || return 1
    gh release edit "$prior_release" --repo "$repo" --latest=true || failed=1
    if [[ $failed != 0 ]]; then
        printf '%s\n' 'ROLLBACK_FAILED: previous stable pointers require operator intervention' >&2
        return 1
    fi
}
restore_on_failure() {
    local code=$?
    if (( code != 0 )); then restore; fi
    return "$code"
}
case "$mode" in
    capture)
        current_app=$(optional_digest "$main:latest")
        current_reader=$(optional_digest "$reader:latest")
        [[ -z $current_app && -z $current_reader || -n $current_app && -n $current_reader ]]
        stable=$(gh api "repos/$repo/releases/latest" --jq .tag_name)
        python3 - "$stable" "$tag" <<'PY'
import re, sys
def version(tag):
    if re.fullmatch(r'v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)', tag) is None:
        raise SystemExit("nonstable release version")
    return tuple(map(int, tag[1:].split(".")))
if version(sys.argv[2]) <= version(sys.argv[1]):
    raise SystemExit("older or already published stable version")
PY
        jq -n --arg app "$current_app" --arg reader "$current_reader" --arg release "$stable" \
            '{app:($app|select(length>0)//null),reader:($reader|select(length>0)//null),release:$release}' > "$previous"
        ;;
    promote)
        trap restore_on_failure EXIT
        digest_sha=$(jq -er .revision "$manifest")
        for role in app reader; do
            base=$main
            if [[ $role == reader ]]; then base=$reader; fi
            pointer "$role" "$base:$tag"
            pointer "$role" "$base:sha-$digest_sha"
        done
        pointer app "$main:latest"
        pointer reader "$reader:latest"
        gh release edit "$tag" --repo "$repo" --draft=false --latest=true
        trap - EXIT
        ;;
    restore) restore ;;
    *) exit 64 ;;
esac
