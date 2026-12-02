#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copies the framy CLI an image carries (/usr/share/framy/cli: a build per
# system and SHA256SUMS) into a folder for the GitHub Release
# (docs/releases.md), and checks it: every file against SHA256SUMS, the
# builds named in internal/agentapi/cli-targets.txt and no other, and each
# one for its system and version (cli-check-build.sh). They are the files
# the image's site serves, byte for byte, which is what the installer and
# framy update compare with the Release.
#
#   .github/scripts/cli-from-image.sh <image> <dir> <version>
#
# <version> is the tag without its "v". Run from the repository's root,
# with docker and go.
set -euo pipefail

usage="usage: cli-from-image.sh <image> <dir> <version>"
image="${1:?$usage}"
dir="${2:?$usage}"
version="${3:?$usage}"
targets=internal/agentapi/cli-targets.txt

mkdir -p "$dir"
docker pull --quiet "$image" >/dev/null
container="$(docker create "$image")"
trap 'docker rm "$container" >/dev/null' EXIT
docker cp "$container:/usr/share/framy/cli/." "$dir"
(cd "$dir" && sha256sum -c SHA256SUMS)

want="$(grep -v '^#' "$targets" | cut -d' ' -f3 | sort)"
files="$(for f in "$dir"/framy-*; do basename "$f"; done | sort)"
sums="$(awk '{ sub(/^\*/, "", $2); print $2 }' "$dir/SHA256SUMS" | sort)"
if [ "$files" != "$want" ] || [ "$sums" != "$want" ]; then
  printf 'the image carries\n%s\nand SHA256SUMS lists\n%s\nnot the builds of %s:\n%s\n' "$files" "$sums" "$targets" "$want"
  exit 1
fi
grep -v '^#' "$targets" | while read -r os arch name; do
  .github/scripts/cli-check-build.sh "$dir/$name" "$os" "$arch" "$version"
done
ls -l "$dir"
