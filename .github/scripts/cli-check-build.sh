#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Checks one build of the framy CLI without running it: the system it is
# for, no cgo and -trimpath from what Go wrote into it (go version -m), and
# the version its -X main.version put in its data. Go records no ldflags of
# a -trimpath build, so the version is looked for as the bytes it is, and
# exactly: the linker puts the -X string between NULs, so v1.0.0 must stand
# alone between two, and v1.0.0-rc.1 or crypto/internal/entropy/v1.0.0 is
# not it. For
# the builds the runner cannot run (cli-smoke.sh, cli-from-image.sh). Needs
# go.
#
#   .github/scripts/cli-check-build.sh <file> <os> <arch> <version>
#
# <version> is without its "v", as /cli/latest.json gives it; the build
# was made with -X main.version=v<version>. A development build (dev) has
# no version to look for.
set -euo pipefail

file="${1:?usage: cli-check-build.sh <file> <os> <arch> <version>}"
os="${2:?}"
arch="${3:?}"
version="${4:?}"

info="$(go version -m "$file")" || { echo "$file: go cannot read its build information"; exit 1; }
setting() { awk -v k="$1" '$1 == "build" && index($2, k "=") == 1 { print substr($0, index($0, k "=") + length(k) + 1) }' <<<"$info"; }

fail=""
[ "$(setting GOOS)" = "$os" ] || fail="$fail GOOS=$(setting GOOS), not $os;"
[ "$(setting GOARCH)" = "$arch" ] || fail="$fail GOARCH=$(setting GOARCH), not $arch;"
[ "$(setting CGO_ENABLED)" = 0 ] || fail="$fail CGO_ENABLED=$(setting CGO_ENABLED);"
[ "$(setting -trimpath)" = true ] || fail="$fail not -trimpath;"
# Every NUL a line end: the version must be a line of its own. grep -c
# reads it all, so tr ends without a broken pipe that pipefail would see.
if [ "$version" != dev ]; then
  found="$(LC_ALL=C tr '\0' '\n' <"$file" | LC_ALL=C grep -acxF -- "v$version" || :)"
  [ "${found:-0}" -gt 0 ] || fail="$fail no v$version in it;"
fi
if [ -n "$fail" ]; then
  echo "$(basename "$file"):$fail"
  exit 1
fi
echo "$(basename "$file"): $os/$arch, $version"
