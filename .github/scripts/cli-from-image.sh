#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copies the framy CLI an image carries (/usr/share/framy/cli: a build per
# system and SHA256SUMS) into a folder, and checks every file against
# SHA256SUMS, for the GitHub Release (docs/releases.md). They are the files
# the image's site serves, byte for byte, which is what the installer and
# framy update compare with the Release.
#
#   .github/scripts/cli-from-image.sh <image> <dir>
set -euo pipefail

image="${1:?usage: cli-from-image.sh <image> <dir>}"
dir="${2:?usage: cli-from-image.sh <image> <dir>}"

mkdir -p "$dir"
docker pull --quiet "$image" >/dev/null
container="$(docker create "$image")"
trap 'docker rm "$container" >/dev/null' EXIT
docker cp "$container:/usr/share/framy/cli/." "$dir"
(cd "$dir" && sha256sum -c SHA256SUMS)
count="$(find "$dir" -maxdepth 1 -type f -name 'framy-*' | wc -l)"
if [ "$count" -ne 5 ] || [ "$(wc -l <"$dir/SHA256SUMS")" -ne 5 ]; then
  echo "the image carries $count builds of the CLI, not 5"
  exit 1
fi
ls -l "$dir"
