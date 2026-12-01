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
#    GitHub Release v<version> too, and refuses on a mismatch or when the
#    Release has none; when GitHub cannot be reached, it says so and goes on;
# 3. puts framy in ~/.local/bin, or in FRAMY_INSTALL_DIR, replacing an older
#    one in a single rename;
# 4. says how to add that folder to PATH when it is not there;
# 5. runs framy skill install, and names the next step, framy login.
#
# FRAMY_RELEASES_URL replaces GitHub's address of the releases, for tests.
# The server writes its own address, its version and whether it has builds
# into the three lines below.

set -u

site='@FRAMY_SITE@'
version='@FRAMY_VERSION@'
builds='@FRAMY_BUILDS@'

releases="${FRAMY_RELEASES_URL:-https://github.com/asterfield-dev/framy/releases/download}"

say() { printf '%s\n' "$*"; }
warn() { printf 'framy install: %s\n' "$*" >&2; }
die() {
  warn "$*"
  exit 1
}

# released: the version is a release's (0.1.0-alpha.12), which has a GitHub
# Release, not a development build's.
released() {
  case $version in
    '' | *[!0-9A-Za-z.+-]*) return 1 ;;
    [0-9]*.[0-9]*.[0-9]*) return 0 ;;
  esac
  return 1
}

# fetch URL FILE: downloads URL into FILE; fails on an HTTP error.
fetch() {
  if [ "$http" = curl ]; then
    curl -fsSL --retry 2 -o "$2" "$1"
  else
    wget -q -O "$2" "$1"
  fi
}

# status URL FILE: downloads URL into FILE and prints the final HTTP status,
# or 000 when no answer came.
status() {
  if [ "$http" = curl ]; then
    curl -sSL --retry 2 -o "$2" -w '%{http_code}' "$1" 2>/dev/null || :
  else
    wget -S -q -O "$2" "$1" 2>"$2.headers" || :
    awk '$1 ~ /^HTTP\// { code = $2 } END { print code }' "$2.headers"
  fi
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
    MINGW* | MSYS* | CYGWIN*) die "on Windows, install framy from PowerShell: irm $site/install.ps1 | iex" ;;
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

  if released; then
    code=$(status "$releases/v$version/SHA256SUMS" "$tmp/github-sums")
    case $code in
      200)
        gh=$(listed "$name" "$tmp/github-sums")
        [ -n "$gh" ] || die "the GitHub Release v$version lists no $name, so the server's build cannot be checked against it; nothing was installed"
        [ "$gh" = "$got" ] || die "framy $version from $site differs from the GitHub Release v$version ($got, not $gh); nothing was installed"
        say "Checked against the GitHub Release v$version."
        ;;
      404 | 410) die "the GitHub Release v$version has no SHA256SUMS, so the server's build cannot be checked against it; nothing was installed" ;;
      *) warn "GitHub could not be reached (status ${code:-none}), so framy $version was checked against the server's SHA256SUMS only." ;;
    esac
  else
    say "framy $version is a development build: there is no GitHub Release to check it against."
  fi

  mkdir -p "$dir" || die "could not make $dir"
  new="$dir/.framy-install.$$"
  cp "$tmp/$name" "$new" || die "could not write in $dir"
  chmod 755 "$new" || die "could not make $new executable"
  # One rename replaces an older framy, even one that is running.
  mv -f "$new" "$dir/framy" || die "could not put framy in $dir"
  new=""
  fr="$dir/framy"
  "$fr" --json version >/dev/null 2>&1 || die "$fr was installed but does not run here"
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
