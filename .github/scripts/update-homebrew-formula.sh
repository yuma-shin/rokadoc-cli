#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Homebrew formula: %s\n' "$1" >&2
  exit 1
}

tag=${1:-}
checksums_file=${2:-}
tap_dir=${3:-}
repo=${4:-yuma-shin/rokadoc-cli}

[[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
  fail "expected a stable release tag (vMAJOR.MINOR.PATCH), got: $tag"
version=${tag#v}
[[ -f "$checksums_file" ]] || fail "checksums file not found: $checksums_file"
[[ -d "$tap_dir/.git" ]] || fail "tap git checkout not found: $tap_dir"

lookup_sha() {
  local asset=$1 sha
  sha=$(awk -v asset="$asset" \
    '$2 == asset {print tolower($1); count++} END {if (count != 1) exit 1}' "$checksums_file") ||
    fail "missing or duplicate checksum for $asset"
  [[ "$sha" =~ ^[0-9a-f]{64}$ ]] || fail "invalid SHA-256 for $asset"
  printf '%s\n' "$sha"
}

darwin_arm64=$(lookup_sha 'rokadoc-cli-darwin-arm64.tar.gz')
darwin_amd64=$(lookup_sha 'rokadoc-cli-darwin-amd64.tar.gz')
linux_arm64=$(lookup_sha 'rokadoc-cli-linux-arm64.tar.gz')
linux_amd64=$(lookup_sha 'rokadoc-cli-linux-amd64.tar.gz')

mkdir -p -- "$tap_dir/Formula"
formula="$tap_dir/Formula/rokadoc-cli.rb"
if [[ -f "$formula" ]]; then
  current=$(awk -F'"' '/^[[:space:]]*version[[:space:]]+"/ {print $2}' "$formula")
  [[ "$current" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail 'cannot determine the current Formula version'
  # The release workflow runs on Ubuntu. Version sort compares each numeric component.
  newest=$(printf '%s\n' "$current" "$version" | LC_ALL=C sort -V | tail -n 1)
  if [[ "$newest" != "$version" ]]; then
    printf 'Skipping %s because the tap already contains %s.\n' "$tag" "$current"
    exit 0
  fi
fi
cat > "$formula" <<EOF
class RokadocCli < Formula
  desc "CLI for operating rokadoc documents, search, RAG, and Agent Flow"
  homepage "https://github.com/$repo"
  version "$version"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/$repo/releases/download/$tag/rokadoc-cli-darwin-arm64.tar.gz"
      sha256 "$darwin_arm64"
    end
    on_intel do
      url "https://github.com/$repo/releases/download/$tag/rokadoc-cli-darwin-amd64.tar.gz"
      sha256 "$darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/$repo/releases/download/$tag/rokadoc-cli-linux-arm64.tar.gz"
      sha256 "$linux_arm64"
    end
    on_intel do
      url "https://github.com/$repo/releases/download/$tag/rokadoc-cli-linux-amd64.tar.gz"
      sha256 "$linux_amd64"
    end
  end

  def install
    bin.install "rokadoc-cli"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/rokadoc-cli --version")
  end
end
EOF

git -C "$tap_dir" add -- Formula/rokadoc-cli.rb
if git -C "$tap_dir" rev-parse --verify --quiet HEAD >/dev/null &&
   git -C "$tap_dir" diff --cached --quiet; then
  printf 'Formula/rokadoc-cli.rb is already up to date for %s.\n' "$tag"
  exit 0
fi

git -C "$tap_dir" \
  -c user.name='github-actions[bot]' \
  -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
  commit --quiet -m "Update rokadoc-cli to $tag"
git -C "$tap_dir" push origin HEAD:refs/heads/main
