#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' 'REQ-009: Renovate release version and tag'

repo_root=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
temp_dir=$(cd -- "${TMPDIR:-/tmp}" && pwd -P)
scratch=$(mktemp -d "$temp_dir/rokadoc-release-test.XXXXXXXX")
cleanup() {
  if [[ "$scratch" == "$temp_dir"/rokadoc-release-test.* && $(dirname -- "$scratch") == "$temp_dir" ]]; then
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
printf '2.7.9\n' > "$version"
for manifest in "${manifests[@]}"; do
  printf '{"name":"rokadoc","version":"2.7.9"}\n' > "$manifest"
done
printf '{"plugins":[{"name":"rokadoc","version":"2.7.9"},{"name":"other","version":"3.0.0"}]}\n' > "$marketplace"
git add .
git commit --quiet -m 'Fixture version 2.7.9'
git push --quiet origin HEAD:refs/heads/main

git commit --quiet --allow-empty -m 'Merge Renovate update'
merged=$(git rev-parse HEAD)
git push --quiet origin HEAD:refs/heads/main
release="$repo_root/.github/scripts/renovate-release.sh"
out1="$scratch/out1.txt"
[[ $(bash "$release" 17 "$merged" "$out1") == v2.8.0 ]]
[[ $(cat "$out1") == $'tag=v2.8.0\npushed=true' ]]
git fetch --quiet --tags origin
[[ $(git rev-parse origin/main) == "$(git rev-parse 'v2.8.0^{commit}')" ]]
[[ $(git show "v2.8.0:$version") == 2.8.0 ]]
for manifest in "${manifests[@]}"; do
  [[ $(git show "v2.8.0:$manifest" | jq -er .version) == 2.8.0 ]]
done
[[ $(git show "v2.8.0:$marketplace" | jq -r '[.plugins[].version] | join(",")') == '2.8.0,3.0.0' ]]

before=$(git rev-parse origin/main)
out2="$scratch/out2.txt"
[[ $(bash "$release" 17 "$merged" "$out2") == v2.8.0 ]]
[[ $(cat "$out2") == $'tag=v2.8.0\npushed=false' ]]
[[ $(git rev-parse origin/main) == "$before" ]]
[[ $(git tag --list) == v2.8.0 ]]

git commit --quiet --allow-empty -m 'Merge another Renovate update'
merged=$(git rev-parse HEAD)
git push --quiet origin HEAD:refs/heads/main
[[ $(bash "$release" 18 "$merged") == v2.9.0 ]]
git fetch --quiet --tags origin
[[ $(git show "v2.9.0:$version") == 2.9.0 ]]

printf '{"name":"rokadoc","version":"9.9.9"}\n' > "${manifests[0]}"
git add "${manifests[0]}"
git commit --quiet -m 'Fixture with inconsistent package metadata'
merged=$(git rev-parse HEAD)
git push --quiet origin HEAD:refs/heads/main
if bash "$release" 19 "$merged" > "$scratch/rejected.log" 2>&1; then
  echo 'Expected the release to reject mismatched versions.' >&2
  exit 1
fi
grep -q 'version mismatch' "$scratch/rejected.log"
[[ $(git rev-parse origin/main) == "$merged" ]]
[[ -z $(git tag --list v2.10.0) ]]
