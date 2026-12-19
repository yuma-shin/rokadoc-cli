#!/bin/sh
set -eu

fail() {
  printf 'rokadoc: %s\n' "$1" >&2
  exit 1
}

binary=$(command -v rokadoc-cli || true)
case "$binary" in
  /*) if [ -f "$binary" ] && [ -x "$binary" ]; then
        printf '%s\n' "$binary"
        exit 0
      fi ;;
esac

case ${XDG_DATA_HOME:-} in
  /*) install_dir="$XDG_DATA_HOME/rokadoc-cli/bin" ;;
  *) install_dir="${HOME:?HOME is required}/.local/bin" ;;
esac
binary="$install_dir/rokadoc-cli"
if [ -f "$binary" ] && [ -x "$binary" ]; then
  printf '%s\n' "$binary"
  exit 0
fi

if ! command -v curl >/dev/null 2>&1; then
  fail 'curl is required to download rokadoc-cli.'
fi

case $(uname -s) in
  Darwin) system=darwin ;;
  Linux) system=linux ;;
  *) fail 'This installer supports macOS and Linux.' ;;
esac
case $(uname -m) in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) fail 'There is no rokadoc-cli package for this CPU architecture.' ;;
esac
package="rokadoc-cli-$system-$arch.tar.gz"
script_dir=$(CDPATH='' cd -P -- "$(dirname -- "$0")" && pwd)
version=$(tr -d '\r\n' < "$script_dir/cli-version.txt")
if ! printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
  fail 'Invalid bundled CLI version.'
fi
release_base="https://github.com/yuma-shin/rokadoc-cli/releases/download/v$version"

umask 077
mkdir -p "$install_dir"
stage=$(mktemp -d "$install_dir/.rokadoc-cli.XXXXXXXX")
cleanup() {
  rm -f "$stage/$package" "$stage/SHA256SUMS" "$stage/rokadoc-cli"
  rmdir "$stage" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

for asset in "$package" SHA256SUMS; do
  if ! curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL \
    --output "$stage/$asset" -- "$release_base/$asset" >&2; then
    fail 'Could not download the release package. Check network connectivity and release availability.'
  fi
done
expected=$(awk -v package="$package" \
  '$2 == package {print tolower($1); count++} END {if (count != 1) exit 1}' "$stage/SHA256SUMS") ||
  fail 'The release has no unique checksum for this package.'
if command -v sha256sum >/dev/null 2>&1; then
  digest=$(sha256sum < "$stage/$package")
else
  digest=$(shasum -a 256 < "$stage/$package")
fi
if [ "${digest%% *}" != "$expected" ]; then
  fail 'Package SHA-256 checksum mismatch.'
fi

# Write only the binary data to a destination selected by the installer.
tar -xOzf "$stage/$package" rokadoc-cli > "$stage/rokadoc-cli"
[ -s "$stage/rokadoc-cli" ] || fail 'The package has no CLI binary.'
chmod 755 "$stage/rokadoc-cli"
if ! ln "$stage/rokadoc-cli" "$install_dir" 2>/dev/null; then
  [ -f "$binary" ] && [ -x "$binary" ] || fail 'Could not install the CLI into the user directory.'
fi
printf '%s\n' "$binary"
