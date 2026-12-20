#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' 'REQ-009: manual release version and tag'

repo_root=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
temp_dir=$(cd -- "${TMPDIR:-/tmp}" && pwd -P)
scratch=$(mktemp -d "$temp_dir/rokadoc-manual-release-test.XXXXXXXX")
cleanup() {
  if [[ "$scratch" == "$temp_dir"/rokadoc-manual-release-test.* && $(dirname -- "$scratch") == "$temp_dir" ]]; then
    rm -rf -- "$scratch"
  fi
}
trap cleanup EXIT

git init --quiet --bare --object-format=sha256 "$scratch/remote.git"
git init --quiet --initial-branch=main --object-format=sha256 "$scratch/repo"
cd "$scratch/repo"
git config user.name 'Release fixture'
git config user.email 'release@example.invalid'
git remote add origin "$scratch/remote.git"

version=plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt
marketplace=.claude-plugin/marketplace.json
manifests=(plugins/rokadoc/plugin.json plugins/rokadoc/.claude-plugin/plugin.json plugins/rokadoc/.codex-plugin/plugin.json)
mkdir -p -- "$(dirname -- "$version")" plugins/rokadoc/{.claude-plugin,.codex-plugin} .claude-plugin
printf '1.0.0\n' > "$version"
for manifest in "${manifests[@]}"; do
  printf '{"name":"rokadoc","version":"1.0.0"}\n' > "$manifest"
done
printf '{"plugins":[{"name":"rokadoc","version":"1.0.0"},{"name":"other","version":"3.0.0"}]}\n' > "$marketplace"
git add .
git commit --quiet -m 'Fixture version 1.0.0'
initial=$(git rev-parse HEAD)
git push --quiet origin HEAD:refs/heads/main

release="$repo_root/.github/scripts/manual-release.sh"

# Tagging the current version pushes the tag without adding an empty version commit.
out1="$scratch/out1.txt"
[[ $(bash "$release" 1.0.0 "$out1") == v1.0.0 ]]
[[ $(cat "$out1") == 'tag=v1.0.0' ]]
git fetch --quiet --tags origin
[[ $(git rev-parse origin/main) == "$initial" ]]
[[ $(git rev-parse 'v1.0.0^{commit}') == "$initial" ]]

# Rejecting an existing tag leaves main unchanged.
if bash "$release" v1.0.0 > "$scratch/dup.log" 2>&1; then
  echo 'Expected duplicate tag to fail.' >&2
  exit 1
fi
grep -q 'already exists' "$scratch/dup.log"

# Bump keywords update all manifests, marketplace, and cli-version.txt atomically.
[[ $(bash "$release" patch) == v1.0.1 ]]
git fetch --quiet --tags origin
[[ $(git show "v1.0.1:$version") == 1.0.1 ]]
for manifest in "${manifests[@]}"; do
  [[ $(git show "v1.0.1:$manifest" | jq -er .version) == 1.0.1 ]]
done
[[ $(git show "v1.0.1:$marketplace" | jq -r '[.plugins[].version] | join(",")') == '1.0.1,3.0.0' ]]

[[ $(bash "$release" minor) == v1.1.0 ]]
git fetch --quiet --tags origin
[[ $(git show "v1.1.0:$version") == 1.1.0 ]]

[[ $(bash "$release" major) == v2.0.0 ]]
git fetch --quiet --tags origin
[[ $(git show "v2.0.0:$version") == 2.0.0 ]]

# Explicit prerelease versions are supported.
[[ $(bash "$release" v2.1.0-rc.1) == v2.1.0-rc.1 ]]
git fetch --quiet --tags origin
[[ $(git show "v2.1.0-rc.1:$version") == 2.1.0-rc.1 ]]

# Invalid version input is rejected.
if bash "$release" not-a-version > "$scratch/invalid.log" 2>&1; then
  echo 'Expected invalid version to fail.' >&2
  exit 1
fi
grep -q 'invalid target version' "$scratch/invalid.log"
