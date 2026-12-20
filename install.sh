#!/bin/sh
set -eu

fail() {
  printf 'rokadoc-cli: %s\n' "$1" >&2
  exit 1
}

if ! command -v curl >/dev/null 2>&1; then
  fail 'curl is required to download rokadoc-cli.'
fi

case $(uname -s) in
  Darwin) system=darwin ;;
  Linux) system=linux ;;
  *) fail 'this installer supports macOS and Linux.' ;;
esac
case $(uname -m) in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) fail 'there is no package for this CPU architecture.' ;;
esac
package="rokadoc-cli-$system-$arch.tar.gz"

requested=${ROKADOC_VERSION:-}
if [ -z "$requested" ] || [ "$requested" = 'latest' ]; then
  release_base='https://github.com/yuma-shin/rokadoc-cli/releases/latest/download'
else
  version=${requested#v}
  if ! printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
    fail "invalid version '$requested'."
  fi
  release_base="https://github.com/yuma-shin/rokadoc-cli/releases/download/v$version"
fi

case ${XDG_DATA_HOME:-} in
  /*) install_dir="$XDG_DATA_HOME/rokadoc-cli/bin" ;;
  *) install_dir="${HOME:?HOME is required}/.local/bin" ;;
esac
binary="$install_dir/rokadoc-cli"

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
    fail 'could not download the release package. Check network connectivity and release availability.'
  fi
done

expected=$(awk -v package="$package" \
  '$2 == package {print tolower($1); count++} END {if (count != 1) exit 1}' "$stage/SHA256SUMS") ||
  fail 'the release has no unique checksum for this package.'
if command -v sha256sum >/dev/null 2>&1; then
  digest=$(sha256sum < "$stage/$package")
else
  digest=$(shasum -a 256 < "$stage/$package")
fi
if [ "${digest%% *}" != "$expected" ]; then
  fail 'package SHA-256 checksum mismatch.'
fi

# Write only the binary data to a destination selected by the installer.
tar -xOzf "$stage/$package" rokadoc-cli > "$stage/rokadoc-cli"
[ -s "$stage/rokadoc-cli" ] || fail 'the package has no CLI binary.'
chmod 755 "$stage/rokadoc-cli"
mv -f "$stage/rokadoc-cli" "$binary"

printf 'Installed rokadoc-cli to %s\n' "$binary"

case ":${PATH:-}:" in
  *":$install_dir:"*) ;;
  *)
    if [ "${ROKADOC_NO_MODIFY_PATH:-0}" != '1' ]; then
      case ${SHELL:-} in
        */zsh) profile="$HOME/.zshrc" ;;
        */bash)
          if [ "$system" = 'darwin' ]; then
            profile="$HOME/.bash_profile"
          else
            profile="$HOME/.bashrc"
          fi
          ;;
        *) profile="$HOME/.profile" ;;
      esac
      if [ "$install_dir" = "$HOME/.local/bin" ]; then
        path_entry='$HOME/.local/bin'
        export_line='export PATH="$HOME/.local/bin:$PATH"'
      else
        path_entry="$install_dir"
        quoted_dir=$(printf '%s' "$install_dir" | sed "s/'/'\\\\''/g")
        export_line="export PATH='$quoted_dir':\"\$PATH\""
      fi
      if [ ! -f "$profile" ] || { ! grep -Fxq -- "$export_line" "$profile" && ! grep -Fq -e "$install_dir" -e "$path_entry" -- "$profile"; }; then
        umask 022
        printf '\n# rokadoc-cli\n%s\n' "$export_line" >> "$profile"
        printf 'Added %s to PATH in %s\n' "$install_dir" "$profile"
      fi
      printf 'Restart your terminal or run: . "%s"\n' "$profile"
    fi
    ;;
esac

printf "Run 'rokadoc-cli auth login' to configure credentials.\n"
