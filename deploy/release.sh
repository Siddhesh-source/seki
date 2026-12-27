#!/bin/bash
# Builds a release and pushes its image and chart to a registry:
#
#   deploy/release.sh REGISTRY VERSION      # ghcr.io/siddhesh-source 1.0.0
#
# It leaves everything for the release page in dist/. Only the release workflow
# runs it against the public registry, and signs what comes out.
set -euo pipefail
[ $# = 2 ] || { sed -n '2,7p' "$0"; exit 1; }
registry=$1 version=$2 image=$1/seki BUILD_OPTIONS=${BUILD_OPTIONS:-}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || { echo "not a version: $version"; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "commit first: a release belongs to a commit"; exit 1; }
rm -rf dist; mkdir dist
# Times come from the commit, so that everybody who builds it gets the same.
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct); export SOURCE_DATE_EPOCH

# The list of what is inside (SBOM) and how it was built (provenance) are part
# of what the digest covers.
docker buildx build -f deploy/docker/Dockerfile --platform linux/amd64,linux/arm64 --provenance=mode=max \
  --sbom=generator=docker/buildkit-syft-scanner:stable-1@sha256:a190379321cf51fba8c284a1834555b55e7bf58d577d574db23370461defc430 \
  --label "org.opencontainers.image.source=https://github.com/Siddhesh-source/seki" \
  --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" --label "org.opencontainers.image.version=$version" \
  --output "type=image,name=$image:$version,push=true,rewrite-timestamp=true" --metadata-file dist/build.json $BUILD_OPTIONS .
digest=$(jq -re '."containerimage.digest"' dist/build.json); rm dist/build.json
echo "$image@$digest" > dist/image.txt
docker buildx imagetools inspect "$image@$digest" --format '{{json .SBOM}}' | jq -e 'map_values(.SPDX)' > dist/sbom.json
[ "$(jq '[.[] | .packages | length > 5] | all and length == 2' dist/sbom.json)" = true ] || { echo "the list of contents is empty"; exit 1; }

# The programs without a container.
for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
  os=${platform%/*} arch=${platform#*/} folder=$(mktemp -d)
  GOWORK=off CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$folder/" ./cmd/seki ./cmd/sekictl ./cmd/seki-probe
  cp LICENSE "$folder/"
  tar --sort=name --owner=0 --group=0 --numeric-owner --mode=755 --mtime="@$SOURCE_DATE_EPOCH" -C "$folder" -c . | gzip -n > "dist/seki_${version}_${os}_$arch.tar.gz"
  rm -r "$folder"
done

# The chart names the image by its digest: a tag can be moved.
chart=$(mktemp -d); cp -r deploy/helm/seki "$chart/"
sed -i "s/^  digest: \"\".*/  digest: $digest/" "$chart/seki/values.yaml"
grep -q "digest: $digest" "$chart/seki/values.yaml"
helm package "$chart/seki" --version "$version" --app-version "$version" -d dist > /dev/null; rm -r "$chart"
helm push "dist/seki-$version.tgz" "oci://$registry/charts" ${PLAIN_HTTP:+--plain-http} 2>&1 | tee /dev/stderr | sed -n "s|^Digest: |$registry/charts/seki@|p" > dist/chart.txt
[ -s dist/chart.txt ]
(cd dist && sha256sum -- * > ../checksums.txt && mv ../checksums.txt .)
