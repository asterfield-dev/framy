#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
#
# Installs framy, the command line program of framy for AI agents, from the
# framy server that served this script (docs/agents.md, Install and updates):
#
#   curl -fsSL @FRAMY_SITE@/install.sh | sh
#
# For macOS (arm64, amd64) and Linux (amd64, arm64), with POSIX sh, curl or
# wget, and sha256sum, shasum or openssl. It never uses sudo:
#
# 1. downloads the server's build for this system and its SHA256SUMS, and
#    checks one against the other;
# 2. for a released version, checks the build against the SHA256SUMS of the
#    GitHub Release v<version> too, and refuses on a mismatch, when GitHub
#    refuses (a 4xx but 408 and 429), when the Release has no SHA256SUMS or
#    does not list the build; when GitHub does not answer in 20 s, or
#    answers 408, 429 or 5xx, it says so and goes on;
# 3. runs the new build, which must say it is that version, and only then
#    puts it in ~/.local/bin, or in FRAMY_INSTALL_DIR, replacing an older
#    framy in a single rename;
# 4. says how to add that folder to PATH when it is not there;
# 5. runs framy skill install, and names the next step, framy login.
#
# This script comes from the same server as the build, so step 2 cannot
# check the server: a server that serves other builds can serve a script
# without step 2 as well. It catches a build that differs from its Release
# while the script is intact, such as a stale file in a cache or an image
# rebuilt without a matching Release. To check the server, read this
# script before running it, or compare the build by hand with
# https://github.com/asterfield-dev/framy/releases/download/v<version>/SHA256SUMS
#
# FRAMY_RELEASES_URL replaces GitHub's address of the releases, for tests.
# The server writes its own address, its version, whether that version is
# a release's and whether it has builds into the four lines below.

set -u

site='@FRAMY_SITE@'
version='@FRAMY_VERSION@'
release='@FRAMY_RELEASE@'
builds='@FRAMY_BUILDS@'

releases="${FRAMY_RELEASES_URL:-https://github.com/asterfield-dev/framy/releases/download}"

say() { printf '%s\n' "$*"; }
warn() { printf 'framy install: %s\n' "$*" >&2; }
die() {
  warn "$*"
  exit 1
}

# fetch URL FILE: downloads URL into FILE; fails on an HTTP error.
fetch() {
  if [ "$http" = curl ]; then
    curl -fsSL --retry 2 -o "$2" "$1"
  else
    wget -q -O "$2" "$1"
  fi
}

# status URL FILE: downloads URL into FILE within 20 s, once, and prints
# the final HTTP status, or 000 when no whole answer came in that time.
# Both tools may have seen a status before they failed: GitHub's 302 to
# where it keeps the file, or a 200 whose body stopped. That is no answer.
status() {
  if [ "$http" = curl ]; then
    # Without -f, curl fails only when no whole answer came, whatever
    # %{http_code} it printed.
    code=$(curl -sSL --connect-timeout 10 --max-time 20 -o "$2" -w '%{http_code}' "$1" 2>/dev/null) || code=000
  else
    # wget fails on a 4xx or 5xx too (GNU wget with 8), and that status is
    # GitHub's answer. Any other failure (GNU wget's 4 is the network) is
    # no answer, whatever status it saw before.
    if wget -S -q -T 20 -t 1 -O "$2" "$1" 2>"$2.headers"; then ok=1; else ok=0; fi
    code=$(awk '$1 ~ /^HTTP\// { code = $2 } END { print code }' "$2.headers")
    case $ok:$code in
      1:* | 0:[45][0-9][0-9]) ;;
      *) code=000 ;;
    esac
  fi
  printf '%s\n' "${code:-000}"
}

# sha256 FILE: the file's SHA-256 in hex.
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  else
    openssl dgst -sha256 -r "$1" | cut -d' ' -f1
  fi
}

# listed NAME SUMS: the checksum SUMS gives NAME, in the format of sha256sum.
listed() {
  awk -v name="$1" '$2 == name || $2 == "*" name { print $1; exit }' "$2"
}

# sh_quote S: S quoted for a POSIX shell.
sh_quote() {
  printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}

# path_advice DIR: the one command that adds DIR to the person's PATH for
# good, word for word what framy doctor gives (internal/cli/pathenv.Hint):
# fish_add_path for fish, else an export line appended to the shell's
# profile, with a DIR inside HOME written as $HOME/...
path_advice() {
  shell_name=$(basename "${SHELL:-sh}")
  if [ "$shell_name" = fish ]; then
    say "  fish_add_path $(sh_quote "$1")"
    return
  fi
  case $shell_name in
    zsh) profile=.zshrc ;;
    bash) if [ "$os" = darwin ]; then profile=.bash_profile; else profile=.bashrc; fi ;;
    *) profile=.profile ;;
  esac
  expr=$1
  home=${HOME:-}
  while [ "${home%/}" != "$home" ]; do home=${home%/}; done
  if [ -n "${HOME:-}" ]; then
    case $1 in
      "$home"/*) expr="\$HOME/${1#"$home"/}" ;;
    esac
  fi
  expr=$(printf '%s' "$expr" | sed 's/["`]/\\&/g')
  say "  echo $(sh_quote "export PATH=\"$expr:\$PATH\"") >> ~/$profile"
}

main() {
  case $site in
    @*) die "this is the template of the installer; get it from a framy server: curl -fsSL <site>/install.sh | sh" ;;
  esac
  if [ "$builds" != yes ]; then
    die "$site carries no builds of the framy CLI, so there is nothing to install from it"
  fi

  case $(uname -s) in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    MINGW* | MSYS* | CYGWIN*) die "on Windows, install framy from PowerShell: [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072; irm $site/install.ps1 | iex" ;;
    *) die "framy has no build for $(uname -s); it runs on macOS, Linux and Windows" ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) die "framy has no build for $(uname -s) on $(uname -m); it has amd64 and arm64" ;;
  esac
  # A shell under Rosetta says x86_64 on an Apple silicon Mac; the arm64
  # build is the one that runs natively there.
  if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || :)" = 1 ]; then
    arch=arm64
  fi

  if command -v curl >/dev/null 2>&1; then
    http=curl
  elif command -v wget >/dev/null 2>&1; then
    http=wget
  else
    die "neither curl nor wget is here to download framy with"
  fi
  if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1 && ! command -v openssl >/dev/null 2>&1; then
    die "neither sha256sum, shasum nor openssl is here to check the download with"
  fi

  if [ -n "${FRAMY_INSTALL_DIR:-}" ]; then
    dir=$FRAMY_INSTALL_DIR
  else
    [ -n "${HOME:-}" ] || die "HOME is not set; set FRAMY_INSTALL_DIR to the folder for framy"
    dir="$HOME/.local/bin"
  fi

  tmp=$(mktemp -d 2>/dev/null || mktemp -d -t framy) || die "could not make a temporary folder"
  new=""
  trap 'rm -rf "$tmp"; [ -z "$new" ] || rm -f "$new"' EXIT
  trap 'exit 130' INT TERM

  name="framy-$os-$arch"
  base="$site/cli/$version"
  say "Downloading framy $version for $os/$arch from $site"
  fetch "$base/$name" "$tmp/$name" || die "could not download $base/$name"
  fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || die "could not download $base/SHA256SUMS"
  want=$(listed "$name" "$tmp/SHA256SUMS")
  [ -n "$want" ] || die "the server's SHA256SUMS lists no $name; nothing was installed"
  got=$(sha256 "$tmp/$name")
  [ "$got" = "$want" ] || die "the download of $name does not match the server's SHA256SUMS ($got, not $want); nothing was installed"

  if [ "$release" = true ]; then
    code=$(status "$releases/v$version/SHA256SUMS" "$tmp/github-sums")
    case $code in
      200)
        gh=$(listed "$name" "$tmp/github-sums")
        [ -n "$gh" ] || die "the GitHub Release v$version lists no $name, so the server's build cannot be checked against it; nothing was installed"
        [ "$gh" = "$got" ] || die "framy $version from $site differs from the GitHub Release v$version ($got, not $gh); nothing was installed"
        say "Checked against the GitHub Release v$version."
        ;;
      '' | 000 | 408 | 429 | 5[0-9][0-9])
        warn "GitHub could not be reached (status ${code:-000}), so framy $version was checked against the server's SHA256SUMS only."
        ;;
      404 | 410) die "the GitHub Release v$version has no SHA256SUMS, so the server's build cannot be checked against it; nothing was installed" ;;
      *) die "GitHub answers $code for the SHA256SUMS of the Release v$version, so the server's build cannot be checked against it; nothing was installed" ;;
    esac
  else
    say "framy $version is a development build: there is no GitHub Release to check it against."
  fi

  mkdir -p "$dir" || die "could not make $dir"
  new="$dir/.framy-install.$$"
  cp "$tmp/$name" "$new" || die "could not write in $dir"
  chmod 755 "$new" || die "could not make $new executable"
  # The new build must run here and say it is that version before it
  # replaces a framy that works.
  ran=$("$new" --json version 2>&1) || die "framy $version does not run here: $ran; nothing was installed"
  case $ran in
    *'"version":"'"$version"'"'*) ;;
    *) die "the downloaded framy does not say it is $version: $ran; nothing was installed" ;;
  esac
  # One rename replaces an older framy, even one that is running.
  mv -f "$new" "$dir/framy" || die "could not put framy in $dir"
  new=""
  fr="$dir/framy"
  say "Installed framy $version as $fr"

  case ":${PATH:-}:" in
    *":$dir:"*) ;;
    *)
      say ""
      say "$dir is not in your PATH. To add it, run"
      path_advice "$dir"
      say "and open a new terminal. Until then, run framy as $fr."
      ;;
  esac

  # framy skill install teaches the agents of this machine to use framy. An
  # older framy has no such command; that is no reason to fail the install.
  if out=$("$fr" --json skill install 2>&1); then
    say "Installed the framy skill for the agents on this machine (framy skill install)."
  else
    case $out in
      *'no command'*skill*) say "This framy has no skill command yet; framy update brings it once it has." ;;
      *)
        warn "framy skill install failed: $out"
        warn "framy itself is installed; run framy skill install again once that is fixed."
        ;;
    esac
  fi

  say ""
  say "Next: framy login (it prints a link to confirm in the browser)."
}

main "$@"
