#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the repository root with CHROME_PATH set if Chrome is not on PATH.
set -euo pipefail

# Keep an explicit CHROME_PATH (including CI's pinned build) authoritative.
cached="${HOME:-}/Library/Caches/framy/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
if [[ -z ${CHROME_PATH:-} && -x "$cached" ]]; then
  export CHROME_PATH="$cached"
fi

case "${1:-all}" in
  smoke)
    tests='TestBrowser(Phone|Desktop|SmallPhone|PickerFlow|PickerOpensInEveryKind|SheetMotion|Voice|RunsPhone|WaitingSetting|LibraryMini|ReducedMotionWalk|QuoteGeneration)'
    ;;
  all)
    tests='.*Browser.*'
    ;;
  shard)
    shard=${2:?expected zero-based shard number}
    shards=${3:?expected number of shards}
    [[ $shard =~ ^[0-9]+$ && $shards =~ ^[1-9][0-9]*$ && $shard -lt $shards ]] || exit 2
    # Approximate seconds from a local run. The slow CPU walks run serially.
    # Place the longest walks first, then spread the parallel cases, including
    # new tests, across the workers with the least work assigned so far.
    tests=$(go test -tags=browser -list Browser ./internal/web/ |
      awk '/^Test.*Browser/ {
        cost = 1
        if ($1 == "TestBrowserLibrarySmooth") cost = 28
        if ($1 == "TestBrowserSmooth") cost = 21
        if ($1 == "TestBrowserVoiceSmooth") cost = 18
        if ($1 == "TestBrowserRunSmooth") cost = 16
        if ($1 == "TestBrowserHalftoneRests") cost = 15
        if ($1 == "TestBrowserMineSmooth") cost = 13
        if ($1 ~ /^TestBrowser(Runs|LinkLanguages|ActionRows|SignInButton)$/) cost = 3
        print cost, $1
      }' | LC_ALL=C sort -k1,1nr -k2,2 |
      awk -v n="$shards" -v i="$shard" '{
        best = 0
        for (k = 1; k < n; k++) if (work[k]+0 < work[best]+0) best = k
        work[best] += $1
        if (best == i) print $2
      }' | paste -sd '|' -)
    [[ -n "$tests" ]] || { echo "Empty browser shard" >&2; exit 1; }
    ;;
  *) echo "usage: $0 [smoke|all|shard INDEX COUNT]" >&2; exit 2 ;;
esac
exec go test -tags=browser -count=1 -parallel "${WEB_PARALLEL:-5}" -run "^(${tests})\$" -v -timeout 15m ./internal/web/
