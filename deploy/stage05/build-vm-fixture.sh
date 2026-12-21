#!/usr/bin/env bash
set -euo pipefail
[[ $# == 2 ]] || { printf '%s\n' 'usage: build-vm-fixture.sh NEW_WORK_DIR CI_RUN_ID' >&2; exit 64; }
work=$1
ci=$2
test ! -e "$work"
mkdir -p "$work"/{images,bundles,scripts}
rev=$(git rev-parse HEAD)
epoch=$(git show -s --format=%ct "$rev")
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -buildvcs=false -trimpath \
   -ldflags "-X main.version=v0.0.2 -X main.revision=$rev" -o "$work/hashcrab" ./cmd/hashcrab
for version in v0.0.2 v0.0.1; do
    for role in app reader; do
        image="hashcrab-vm-$role:$version"
        docker buildx build --platform linux/amd64 --target "$role" --build-arg "VERSION=$version" \
            --build-arg "REVISION=$rev" --tag "$image" --load .
        docker save -o "$work/images/$role-$version.tar" "$image"
    done
    # This installation envelope is used only with the isolated guest registry.
    # The guest replaces these declarations with its measured local digests.
    python3 deploy/stage05/package.py --version "$version" --revision "$rev" --ci-run "$ci" \
        --app "$(printf '%064d' 1)" --reader "$(printf '%064d' 2)" --epoch "$epoch" \
        --toolchain "$(go version)" --binary "$work/hashcrab" --out "$work/bundles/$version"
done
for spec in "kit:v0.0.2" "reference:v0.0.1"; do
    target="${spec%:*}"
    version="${spec#*:}"
    mkdir "$work/$target"
    tar -xzf "$work/bundles/$version/hashcrab-install.tar.gz" -C "$work/$target"
    cp "$work/bundles/$version/deployment.json" "$work/$target/"
done
cp deploy/stage05/{fixture,guest-registry}.sh deploy/stage05/load.py "$work/scripts/"
cp deploy/stage05/{recovery,isolation,monitor}-fixture.py "$work/scripts/"
