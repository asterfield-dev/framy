#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Starts an image as a stack does and checks that it serves the framy CLI it
# carries (docs/agents.md, Install and updates): /cli/latest.json names the
# version the image was built with and the builds of
# internal/agentapi/cli-targets.txt, every build matches its checksum and is
# for the system latest.json says (cli-check-build.sh), a released version's
# files are immutable, the build for this machine runs and says that
# version, and install.sh (and install.ps1, where pwsh is) installs it.
#
#   .github/scripts/cli-smoke.sh <image> <version> [<commit>]
#
# <version> is the one the image was built with, without its "v": CI
# builds framy:ci with VERSION=v0.0.0-ci.1, a release with its tag. With
# <commit>, the build must say that commit too.
#
# Needs FRAMY_TEST_DATABASE_URL, a PostgreSQL on the host's network where it
# makes a database of its own, python3 for a stand-in of the Bot API (the
# service checks Telegram before it listens), docker, go, curl and jq.
# Ports are free ones, and the database and the temporary files are removed
# on any exit. Linux only, as in CI: --network host and the Linux build run
# on the host (AGENTS.md, Verification).
# Nothing here needs a secret. Run from the repository's root.
set -euo pipefail

usage="usage: cli-smoke.sh <image> <version> [<commit>]"
image="${1:?$usage}"
version="${2:?$usage}"
commit="${3:-}"
if [ "$(uname -s)" != Linux ]; then
  echo "cli-smoke.sh runs on Linux only, as in CI (AGENTS.md, Verification)" >&2
  exit 2
fi
: "${FRAMY_TEST_DATABASE_URL:?FRAMY_TEST_DATABASE_URL must name a test database}"

free_port() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}
port="$(free_port)"
bot_api_port="$(free_port)"
metrics_port="$(free_port)"
site="http://localhost:${port}"
token="1:smoke"
name="framy-cli-smoke-$$"
db="framy_cli_smoke_$$"
work="$(mktemp -d)"
db_url="$(printf '%s' "$FRAMY_TEST_DATABASE_URL" | sed "s#/framy_test?#/${db}?#")"
psql=(docker run --rm -i --network host postgres:17-alpine psql -v ON_ERROR_STOP=1 -q)
targets=internal/agentapi/cli-targets.txt

fake=""
releases_server=""
finish() {
  status=$?
  if [ "$status" -ne 0 ] && docker inspect "$name" >/dev/null 2>&1; then
    echo "--- the service's log"
    docker logs "$name" 2>&1 | tail -n 60
  fi
  docker rm -f "$name" >/dev/null 2>&1 || true
  if [ -n "$fake" ]; then kill "$fake" 2>/dev/null || true; fi
  if [ -n "$releases_server" ]; then kill "$releases_server" 2>/dev/null || true; fi
  "${psql[@]}" "$FRAMY_TEST_DATABASE_URL" -c "DROP DATABASE IF EXISTS ${db} WITH (FORCE)" >/dev/null 2>&1 || true
  # The service writes in the Bot API's folder as its own user; root in a
  # container removes what the runner's user may not.
  if ! rm -rf "$work" 2>/dev/null; then
    docker run --rm --user 0 -v "$work:/work" --entrypoint /bin/rm "$image" -rf /work/bot-api >/dev/null 2>&1 || true
    rm -rf "$work"
  fi
  exit "$status"
}
trap finish EXIT

if [ "$db_url" = "$FRAMY_TEST_DATABASE_URL" ]; then
  echo "FRAMY_TEST_DATABASE_URL does not name the database framy_test"
  exit 1
fi

# A database of its own, with what core gives production (deploy/core-init.sql).
"${psql[@]}" "$FRAMY_TEST_DATABASE_URL" -c "CREATE DATABASE ${db}"
"${psql[@]}" "$db_url" -f - <deploy/core-init.sql

python3 .github/scripts/fake-bot-api.py "$bot_api_port" &
fake=$!

# A self-hosted Bot API needs the bot's media folder, which framy checks it
# can write to as uid 10001.
mkdir -p "$work/bot-api/$token"
chmod -R a+rwx "$work/bot-api"

docker run -d --name "$name" --network host \
  -e TELEGRAM_BOT_TOKEN="$token" \
  -e TELEGRAM_API_BASE="http://127.0.0.1:${bot_api_port}" \
  -e BOT_API_FILES_DIR=/bot-api -v "$work/bot-api:/bot-api" \
  -e DATABASE_URL="$db_url" \
  -e HTTP_ADDR="127.0.0.1:${port}" -e METRICS_ADDR="127.0.0.1:${metrics_port}" \
  -e SITE_URL="$site" \
  -e CATALOG_SYNC_INTERVAL=off -e FX_SYNC=off -e RANKY_PLACES_URL=off \
  "$image" >/dev/null

for _ in $(seq 90); do
  if curl -fsS -o "$work/latest.json" "$site/cli/latest.json" 2>/dev/null; then
    break
  fi
  if [ "$(docker inspect -f '{{.State.Running}}' "$name")" != true ]; then
    echo "the service stopped before it listened"
    exit 1
  fi
  sleep 1
done
test -s "$work/latest.json" || { echo "no /cli/latest.json in 90 s"; exit 1; }
jq . "$work/latest.json"

# The version the image was built with, in its label and in latest.json.
label="$(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image")"
test "$label" = "v$version" || { echo "the image's label is $label, not v$version"; exit 1; }

# The builds of cli-targets.txt, in its order, and nothing else.
want="$(grep -v '^#' "$targets" | awk '{ print $1 " " $2 " " $3 }')"
got="$(jq -r '.files[] | "\(.os) \(.arch) \(.name)"' "$work/latest.json")"
test "$got" = "$want" || { printf 'latest.json lists\n%s\nnot %s:\n%s\n' "$got" "$targets" "$want"; exit 1; }
jq -e --arg v "$version" --arg base "$site/cli/$version/" '
  .version == $v and .sums_url == $base + "SHA256SUMS" and
  all(.files[]; .url == $base + .name and (.sha256 | test("^[0-9a-f]{64}$")) and .bytes > 1000000)
' "$work/latest.json" >/dev/null || { echo "latest.json is not the CLI $version"; exit 1; }

# Every build matches the checksum latest.json gives and SHA256SUMS lists,
# and is built for the system latest.json names, with this version.
mkdir -p "$work/cli"
curl -fsS -o "$work/cli/SHA256SUMS" "$site/cli/$version/SHA256SUMS"
jq -r '.files[] | "\(.sha256)  \(.name)"' "$work/latest.json" | sort -k2 >"$work/latest.sums"
sort -k2 "$work/cli/SHA256SUMS" | diff -u "$work/latest.sums" -
jq -r '.files[] | "\(.os) \(.arch) \(.name)"' "$work/latest.json" | while read -r os arch file; do
  curl -fsS -o "$work/cli/$file" "$site/cli/$version/$file"
  .github/scripts/cli-check-build.sh "$work/cli/$file" "$os" "$arch" "$version"
done
(cd "$work/cli" && sha256sum -c SHA256SUMS)

# A released version's files never change under their URL; a development
# build's are asked again.
cache="$(curl -fsSI "$site/cli/$version/SHA256SUMS" | tr -d '\r' | awk -F': ' 'tolower($1) == "cache-control" { print $2 }')"
want_cache="public, max-age=31536000, immutable"
if [ "$version" = dev ]; then
  want_cache="no-cache"
fi
test "$cache" = "$want_cache" || { echo "Cache-Control is \"$cache\", not \"$want_cache\""; exit 1; }

# Only the image's own version is there.
code="$(curl -s -o /dev/null -w '%{http_code}' "$site/cli/0.0.0/framy-linux-amd64")"
test "$code" = 404 || { echo "another version answered $code"; exit 1; }

# The build for this machine runs and says the version, and the commit.
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "no build for $(uname -m)"; exit 1 ;;
esac
chmod +x "$work/cli/framy-linux-$arch"
"$work/cli/framy-linux-$arch" --json version | tee "$work/version.json"
jq -e --arg v "$version" --arg c "$commit" '
  .ok and .data.version == $v and .data.os == "linux" and ($c == "" or .data.commit == $c)
' "$work/version.json" >/dev/null || { echo "framy-linux-$arch is not framy $version ${commit}"; exit 1; }

# The installers compare a released version with its GitHub Release, which
# a CI image has none of and a release's gets only after this: a stand-in
# serves the image's own SHA256SUMS as the Release's (FRAMY_RELEASES_URL).
releases_port="$(free_port)"
mkdir -p "$work/releases/v$version"
cp "$work/cli/SHA256SUMS" "$work/releases/v$version/SHA256SUMS"
python3 -m http.server --bind 127.0.0.1 --directory "$work/releases" "$releases_port" >/dev/null 2>&1 &
releases_server=$!
releases="http://127.0.0.1:${releases_port}"
for _ in $(seq 20); do
  curl -fsS -o /dev/null "$releases/v$version/SHA256SUMS" 2>/dev/null && break
  sleep 0.5
done

# install.sh as a person runs it, into a home of its own and with nothing
# of the runner's environment: it installs the image's build and it runs.
home="$work/home"
mkdir -p "$home"
curl -fsSL "$site/install.sh" | env -i PATH="$PATH" HOME="$home" SHELL=/bin/bash FRAMY_RELEASES_URL="$releases" sh | tee "$work/install.out"
grep -q '^Checked against the GitHub Release' "$work/install.out"
"$home/.local/bin/framy" --json version | jq -e --arg v "$version" '.ok and .data.version == $v' >/dev/null
grep -q '^Next: framy login' "$work/install.out"

# install.ps1 under PowerShell 7 where the runner has it. Off Windows it
# only downloads, checks and places framy.exe in FRAMY_INSTALL_DIR.
if command -v pwsh >/dev/null 2>&1; then
  # The line a person runs (agentapi.InstallPS1Command), TLS 1.2 first.
  FRAMY_INSTALL_DIR="$work/windows" FRAMY_RELEASES_URL="$releases" pwsh -NoProfile -NonInteractive -Command \
    "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm $site/install.ps1 | iex"
  want="$(jq -r '.files[] | select(.os == "windows") | .sha256' "$work/latest.json")"
  got="$(sha256sum "$work/windows/framy.exe" | cut -d' ' -f1)"
  test "$got" = "$want" || { echo "install.ps1 put another framy.exe in place"; exit 1; }
else
  echo "no pwsh here, so install.ps1 was not run"
fi

echo "the image serves the framy CLI $version and its installers"
