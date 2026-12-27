#!/bin/bash
# Checks a release before you use it, from any machine:
#
#   deploy/verify.sh 1.0.0
#
# It needs cosign, gh, jq and Docker with buildx. All of it has to come from the release workflow
# of this repository, run for the tag of that version.
set -euo pipefail
[ $# = 1 ] || { sed -n '2,7p' "$0"; exit 1; }
repo=Siddhesh-source/seki tag=v$1
by=(--certificate-oidc-issuer https://token.actions.githubusercontent.com
  --certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag")
cd "$(mktemp -d)"
gh release download "$tag" -R "$repo"
cosign verify-blob checksums.txt --bundle checksums.sigstore.json "${by[@]}"
sha256sum -c checksums.txt
for what in image chart; do
  cosign verify "$(cat $what.txt)" "${by[@]}" > /dev/null
  gh attestation verify "oci://$(cat $what.txt)" -R "$repo" --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag"
done
gh attestation verify "seki_$1_linux_amd64.tar.gz" -R "$repo" --source-ref "refs/tags/$tag"
# The list of contents is in the image, so the signature covers it.
docker buildx imagetools inspect "$(cat image.txt)" --format '{{json .SBOM}}' | jq -e 'map_values(.SPDX)' | cmp - sbom.json
echo "$tag is what the workflow built: $(cat image.txt)"
