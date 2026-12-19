#!/usr/bin/env bash
set -euo pipefail

version_file=plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt
marketplace=.claude-plugin/marketplace.json
manifests=(plugins/rokadoc/plugin.json plugins/rokadoc/.claude-plugin/plugin.json plugins/rokadoc/.codex-plugin/plugin.json)
version_pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'

fail() {
  printf 'Manual release: %s\n' "$1" >&2
  exit 1
}

resolve_target() {
  local current=$1 spec=$2 major minor patch
  [[ "$current" =~ $version_pattern ]] || fail 'invalid current CLI version'
  major=${BASH_REMATCH[1]}
  minor=${BASH_REMATCH[2]}
  patch=${BASH_REMATCH[3]}

  case "$spec" in
    patch)
      printf '%s.%s.%s\n' "$major" "$minor" "$((patch + 1))"
      ;;
    minor)
      printf '%s.%s.0\n' "$major" "$((minor + 1))"
      ;;
    major)
      printf '%s.0.0\n' "$((major + 1))"
      ;;
    *)
      spec=${spec#v}
      [[ "$spec" =~ $version_pattern ]] || fail "invalid target version: $2"
      printf '%s\n' "$spec"
      ;;
  esac
}

verify_versions() {
  local expected=$1 manifest
  for manifest in "${manifests[@]}"; do
    [[ $(jq -er '.version' "$manifest") == "$expected" ]] || fail "version mismatch in $manifest"
  done
  [[ $(jq -er '.plugins[] | select(.name == "rokadoc").version' "$marketplace") == "$expected" ]] ||
    fail "version mismatch in $marketplace"
}

update_versions() {
  local next=$1 manifest
  for manifest in "${manifests[@]}"; do
    jq --arg version "$next" '.version = $version' "$manifest" > "$manifest.tmp"
    mv "$manifest.tmp" "$manifest"
  done
  jq --arg version "$next" '(.plugins[] | select(.name == "rokadoc").version) = $version' "$marketplace" > "$marketplace.tmp"
  mv "$marketplace.tmp" "$marketplace"
  printf '%s\n' "$next" > "$version_file"
}

spec=${1:-}
output_file=${2:-}
[[ -n "$spec" ]] || fail 'a target version or bump keyword (patch, minor, major) is required'
[[ -z $(git status --porcelain) ]] || fail 'a clean automation checkout is required'

emit_result() {
  local tag=$1
  if [[ -n "$output_file" ]]; then
    printf 'tag=%s\n' "$tag" >> "$output_file"
  fi
  printf '%s\n' "$tag"
}

for attempt in 1 2 3; do
  git fetch --quiet --tags origin main
  base=$(git rev-parse refs/remotes/origin/main)
  git checkout --quiet --detach "$base"

  current=$(tr -d '\r\n' < "$version_file")
  [[ "$current" =~ $version_pattern ]] || fail 'invalid current CLI version'
  verify_versions "$current"

  next=$(resolve_target "$current" "$spec")
  tag="v$next"
  if git show-ref --verify --quiet "refs/tags/$tag"; then
    fail "tag $tag already exists"
  fi

  if [[ "$next" == "$current" ]]; then
    if git push origin "HEAD:refs/tags/$tag" >&2; then
      emit_result "$tag"
      exit 0
    fi
  else
    update_versions "$next"
    git add -- "$version_file" "$marketplace" "${manifests[@]}"
    git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
      commit --quiet -m "Release $tag"
    if git push --atomic origin HEAD:refs/heads/main "HEAD:refs/tags/$tag" >&2; then
      emit_result "$tag"
      exit 0
    fi
  fi
  printf 'Manual release: could not push %s (attempt %s of 3).\n' "$tag" "$attempt" >&2
  sleep "$attempt"
done
fail 'could not push the release commit and tag'
