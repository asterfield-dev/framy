#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Starts an image as a stack does and checks that it serves the framy CLI it
# carries (docs/agents.md, Install and updates): /cli/latest.json names the
# image's own version, every build matches its checksum, and the one for
# this machine runs.
#
#   .github/scripts/cli-smoke.sh <image>
#
# Needs FRAMY_TEST_DATABASE_URL, a PostgreSQL on the host's network where it
# makes a database of its own, python3 for a stand-in of the Bot API (the
# service checks Telegram before it listens), curl and jq. Nothing here
# needs a secret. Run from the repository's root.
set -euo pipefail

image="${1:?usage: cli-smoke.sh <image>}"
: "${FRAMY_TEST_DATABASE_URL:?FRAMY_TEST_DATABASE_URL must name a test database}"

port=18080
site="http://localhost:${port}"
bot_api_port=18081
token="1:smoke"
name="framy-cli-smoke"
work="$(mktemp -d)"
db_url="$(printf '%s' "$FRAMY_TEST_DATABASE_URL" | sed 's#/framy_test?#/framy_cli_smoke?#')"
psql=(docker run --rm -i --network host postgres:17-alpine psql -v ON_ERROR_STOP=1 -q)

fake=""
finish() {
  status=$?
  if [ "$status" -ne 0 ] && docker inspect "$name" >/dev/null 2>&1; then
    echo "--- the service's log"
    docker logs "$name" 2>&1 | tail -n 60
  fi
  docker rm -f "$name" >/dev/null 2>&1 || true
  if [ -n "$fake" ]; then kill "$fake" 2>/dev/null || true; fi
  exit "$status"
}
trap finish EXIT

if [ "$db_url" = "$FRAMY_TEST_DATABASE_URL" ]; then
  echo "FRAMY_TEST_DATABASE_URL does not name the database framy_test"
  exit 1
fi

# A database of its own, with what core gives production (deploy/core-init.sql).
"${psql[@]}" "$FRAMY_TEST_DATABASE_URL" -c 'DROP DATABASE IF EXISTS framy_cli_smoke' -c 'CREATE DATABASE framy_cli_smoke'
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
  -e HTTP_ADDR="127.0.0.1:${port}" -e METRICS_ADDR=127.0.0.1:19090 \
  -e SITE_URL="$site" \
  -e CATALOG_SYNC_INTERVAL=off -e FX_SYNC=off \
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

# The version of the image's build, as the site writes it (without "v").
label="$(docker inspect -f '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image")"
version="${label#v}"
jq -e --arg v "$version" --arg base "$site/cli/$version/" '
  .version == $v and .sums_url == $base + "SHA256SUMS" and (.files | length) == 5 and
  all(.files[]; .url == $base + .name and (.sha256 | test("^[0-9a-f]{64}$")) and .bytes > 1000000)
' "$work/latest.json" >/dev/null || { echo "latest.json is not the image's CLI"; exit 1; }

# Every build matches the checksum latest.json gives and SHA256SUMS lists.
mkdir -p "$work/cli"
curl -fsS -o "$work/cli/SHA256SUMS" "$site/cli/$version/SHA256SUMS"
jq -r '.files[] | "\(.sha256)  \(.name)"' "$work/latest.json" | sort -k2 >"$work/latest.sums"
sort -k2 "$work/cli/SHA256SUMS" | diff -u "$work/latest.sums" -
for f in $(jq -r '.files[].name' "$work/latest.json"); do
  curl -fsS -o "$work/cli/$f" "$site/cli/$version/$f"
done
(cd "$work/cli" && sha256sum -c SHA256SUMS)

# Only the image's own version is there.
code="$(curl -s -o /dev/null -w '%{http_code}' "$site/cli/0.0.0/framy-linux-amd64")"
test "$code" = 404 || { echo "another version answered $code"; exit 1; }

case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "no build for $(uname -m)"; exit 1 ;;
esac
chmod +x "$work/cli/framy-linux-$arch"
"$work/cli/framy-linux-$arch" --json version | tee "$work/version.json"
jq -e --arg v "$version" '.ok and .data.version == $v and .data.os == "linux"' "$work/version.json" >/dev/null

echo "the image serves the framy CLI $version"
