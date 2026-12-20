#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' 'REQ-010: Homebrew formula update'

repo_root=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
temp_dir=$(cd -- "${TMPDIR:-/tmp}" && pwd -P)
scratch=$(mktemp -d "$temp_dir/rokadoc-homebrew-test.XXXXXXXX")
cleanup() {
  if [[ "$scratch" == "$temp_dir"/rokadoc-homebrew-test.* && $(dirname -- "$scratch") == "$temp_dir" ]]; then
    rm -rf -- "$scratch"
  fi
}
trap cleanup EXIT

script="$repo_root/.github/scripts/update-homebrew-formula.sh"

# Create an empty bare SHA-256 remote and an uninitialized local tap checkout (first release).
git init --quiet --bare --object-format=sha256 "$scratch/tap-remote.git"
mkdir -p "$scratch/tap"
git -C "$scratch/tap" init --quiet --object-format=sha256 -b main
git -C "$scratch/tap" remote add origin "$scratch/tap-remote.git"

sha_a=$(printf 'a%.0s' {1..64})
sha_b=$(printf 'b%.0s' {1..64})
sha_c=$(printf 'c%.0s' {1..64})
sha_d=$(printf 'd%.0s' {1..64})

cat > "$scratch/SHA256SUMS" <<EOF
$sha_a  rokadoc-cli-darwin-arm64.tar.gz
$sha_b  rokadoc-cli-darwin-amd64.tar.gz
$sha_c  rokadoc-cli-linux-arm64.tar.gz
$sha_d  rokadoc-cli-linux-amd64.tar.gz
EOF

bash "$script" v1.0.0 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli

formula=$(git --git-dir="$scratch/tap-remote.git" show main:Formula/rokadoc-cli.rb)
grep -Fq 'class RokadocCli < Formula' <<< "$formula"
grep -Fq 'version "1.0.0"' <<< "$formula"
grep -Fq 'license "MIT"' <<< "$formula"
grep -Fq "https://github.com/yuma-shin/rokadoc-cli/releases/download/v1.0.0/rokadoc-cli-darwin-arm64.tar.gz" <<< "$formula"
grep -Fq "sha256 \"$sha_a\"" <<< "$formula"
grep -Fq "sha256 \"$sha_b\"" <<< "$formula"
grep -Fq "sha256 \"$sha_c\"" <<< "$formula"
grep -Fq "sha256 \"$sha_d\"" <<< "$formula"
grep -Fq 'bin.install "rokadoc-cli"' <<< "$formula"

# Idempotent rerun for the same version must not add a duplicate commit.
before=$(git --git-dir="$scratch/tap-remote.git" rev-parse main)
bash "$script" v1.0.0 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli
after=$(git --git-dir="$scratch/tap-remote.git" rev-parse main)
[[ "$before" == "$after" ]]

# Subsequent release updates the existing Formula on main.
sha_e=$(printf 'e%.0s' {1..64})
cat > "$scratch/SHA256SUMS" <<EOF
$sha_e  rokadoc-cli-darwin-arm64.tar.gz
$sha_b  rokadoc-cli-darwin-amd64.tar.gz
$sha_c  rokadoc-cli-linux-arm64.tar.gz
$sha_d  rokadoc-cli-linux-amd64.tar.gz
EOF
bash "$script" v1.1.0 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli
formula2=$(git --git-dir="$scratch/tap-remote.git" show main:Formula/rokadoc-cli.rb)
grep -Fq 'version "1.1.0"' <<< "$formula2"
grep -Fq "sha256 \"$sha_e\"" <<< "$formula2"
[[ $(git --git-dir="$scratch/tap-remote.git" rev-list --count main) == 2 ]]

# Prerelease tags are rejected.
if bash "$script" v1.2.0-rc.1 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli > "$scratch/pre.log" 2>&1; then
  echo 'Expected prerelease tag to be rejected.' >&2
  exit 1
fi
grep -Fq 'stable release tag' "$scratch/pre.log"

# REQ-010: an older Publish rerun must not roll back the tap, even across digit widths.
bash "$script" v1.10.0 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli
before=$(git --git-dir="$scratch/tap-remote.git" rev-parse main)
bash "$script" v1.9.9 "$scratch/SHA256SUMS" "$scratch/tap" yuma-shin/rokadoc-cli
[[ $(git --git-dir="$scratch/tap-remote.git" rev-parse main) == "$before" ]] ||
  { echo 'A stale release downgraded the tap.' >&2; exit 1; }
