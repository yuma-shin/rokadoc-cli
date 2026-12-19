#!/usr/bin/env bash
set -euo pipefail

version_file=plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt
marketplace=.claude-plugin/marketplace.json
manifests=(plugins/rokadoc/plugin.json plugins/rokadoc/.claude-plugin/plugin.json plugins/rokadoc/.codex-plugin/plugin.json)
version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'

fail() {
  printf 'Renovate release: %s\n' "$1" >&2
  exit 1
}

bump_version() {
  local current next major minor manifest
  current=$(tr -d '\r\n' < "$version_file")
  [[ "$current" =~ $version_pattern ]] || fail 'invalid CLI version'
  major=${BASH_REMATCH[1]}
  minor=${BASH_REMATCH[2]}
  next="$major.$((minor + 1)).0"
  [[ "$next" =~ $version_pattern ]] || fail 'invalid next CLI version'

  for manifest in "${manifests[@]}"; do
    [[ $(jq -er '.version' "$manifest") == "$current" ]] || fail "version mismatch in $manifest"
  done
  [[ $(jq -er '.plugins[] | select(.name == "rokadoc").version' "$marketplace") == "$current" ]] ||
    fail "version mismatch in $marketplace"

  for manifest in "${manifests[@]}"; do
    jq --arg version "$next" '.version = $version' "$manifest" > "$manifest.tmp"
    mv "$manifest.tmp" "$manifest"
  done
  jq --arg version "$next" '(.plugins[] | select(.name == "rokadoc").version) = $version' "$marketplace" > "$marketplace.tmp"
  mv "$marketplace.tmp" "$marketplace"
  printf '%s\n' "$next" > "$version_file"
  printf '%s\n' "$next"
}

[[ ${1:-} =~ ^[1-9][0-9]*$ ]] || fail 'a valid Renovate PR number is required'
[[ ${2:-} =~ ^([0-9a-f]{40}|[0-9a-f]{64})$ ]] || fail 'a valid merged commit is required'
pr=$1
merged=$2
output_file=${3:-}
[[ -z $(git status --porcelain) ]] || fail 'a clean automation checkout is required'

emit_result() {
  local tag=$1 pushed=$2
  if [[ -n "$output_file" ]]; then
    printf 'tag=%s\npushed=%s\n' "$tag" "$pushed" >> "$output_file"
  fi
  printf '%s\n' "$tag"
}

for attempt in 1 2 3; do
  git fetch --quiet --tags origin main
  base=$(git rev-parse refs/remotes/origin/main)
  git merge-base --is-ancestor "$merged" "$base" || fail 'the PR merge is absent from main'
  existing=$(git log -1 --format=%H --grep="^Renovate-PR: #$pr$" "$base")
  if [[ -n "$existing" ]]; then
    version=$(git show "$existing:$version_file" | tr -d '\r\n')
    [[ "$version" =~ $version_pattern ]] || fail 'invalid version in the existing release commit'
    tag="v$version"
    [[ $(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") == "$existing" ]] ||
      fail "tag $tag does not match the existing release commit"
    emit_result "$tag" false
    exit 0
  fi

  git checkout --quiet --detach "$base"
  next=$(bump_version)
  tag="v$next"
  if git show-ref --verify --quiet "refs/tags/$tag"; then
    fail "tag $tag already exists"
  fi
  git add -- "$version_file" "$marketplace" "${manifests[@]}"
  git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
    commit --quiet -m "Release $tag after Renovate #$pr" -m "Renovate-PR: #$pr"
  if git push --atomic origin HEAD:refs/heads/main "HEAD:refs/tags/$tag" >&2; then
    emit_result "$tag" true
    exit 0
  fi
  printf 'Renovate release: could not push %s (attempt %s of 3).\n' "$tag" "$attempt" >&2
  sleep "$attempt"
done
fail 'could not push the release commit and tag'
