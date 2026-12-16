#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Says whether a change reaches what the site's browser tests build on, so
# CI can skip unrelated changes: the packages of this module that the
# browser tests of internal/web import (what they embed and their test data
# sit in those folders), go.mod and go.sum, and CI itself. Anything else,
# such as a change of the CLI alone, cannot change what they test.
#
#   .github/scripts/web-scope.sh <base> <head>
#
# Prints web=true or web=false for $GITHUB_OUTPUT, and on stderr the file
# that decided it. CI calls it for a pull request only: a push to dev or
# main, the weekly run, a run by hand and a release's CI run the tests.
set -euo pipefail

base="$1"
head="$2"
module="$(go list -m)"
# "<module>/internal/web [<module>/internal/web.test]" and
# "<module>/internal/web.test" are internal/web.
dirs="$(go list -deps -test -tags=browser -f '{{.ImportPath}}' ./internal/web |
  sed -n "s#^${module}/\([^ ]*\).*#\1#p" | sed 's#\.test$##' | sort -u)"
if [ -z "${dirs}" ]; then
  echo "go list named no package of ${module}: running the tests" >&2
  echo "web=true"
  exit 0
fi

reaches() {
  case "$1" in
  go.mod | go.sum | .github/workflows/ci.yml | .github/scripts/web-scope.sh | .github/scripts/web-tests.sh) return 0 ;;
  esac
  while IFS= read -r dir; do
    case "$1" in "${dir}"/*) return 0 ;; esac
  done <<<"${dirs}"
  return 1
}

while IFS= read -r file; do
  if reaches "${file}"; then
    echo "${file} reaches the site's browser tests" >&2
    echo "web=true"
    exit 0
  fi
done < <(git diff --name-only "${base}" "${head}")
echo "nothing the site's browser tests build on changed" >&2
echo "web=false"
