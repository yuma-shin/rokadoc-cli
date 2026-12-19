#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob

package_dir=$1
packages=("$package_dir"/rokadoc-cli-*.zip "$package_dir"/rokadoc-cli-*.tar.gz "$package_dir/SHA256SUMS")

view_release() {
  gh release view "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --json databaseId,isDraft,isImmutable
}

if [[ "$GITHUB_EVENT_NAME" != release ]]; then
  if ! release=$(view_release 2>/dev/null); then
    release_flags=()
    if [[ "$RELEASE_TAG" == *-* ]]; then
      release_flags+=(--prerelease)
    fi
    if gh release create --repo "$GITHUB_REPOSITORY" --verify-tag --generate-notes \
      "${release_flags[@]}" -- "$RELEASE_TAG" "${packages[@]}"; then
      exit 0
    fi
    # A release published concurrently, or a draft from an interrupted upload,
    # can still receive any packages that have not arrived.
    release=$(view_release)
  fi
else
  release=$(view_release)
fi

release_id=$(jq -er '.databaseId' <<< "$release")
if [[ -n "$PUBLISHED_RELEASE_ID" && "$release_id" != "$PUBLISHED_RELEASE_ID" ]]; then
  echo 'The tag no longer points to the release that triggered this run.' >&2
  exit 1
fi

assets=$(gh api --paginate --slurp "repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100")
missing=()
for package in "${packages[@]}"; do
  name=${package##*/}
  current=$(jq -r --arg name "$name" '.[][] | select(.name == $name) | .digest // "unknown"' <<< "$assets")
  if [[ -z "$current" ]]; then
    missing+=("$package")
    continue
  fi
  actual=$(sha256sum "$package")
  if [[ "$current" != "sha256:${actual%% *}" ]]; then
    printf 'Release asset %s already exists with a different or missing digest.\n' "$name" >&2
    exit 1
  fi
done

if ((${#missing[@]} > 0)); then
  if [[ $(jq -r '.isImmutable' <<< "$release") == true ]]; then
    echo 'This release is immutable. Use the tag workflow to attach packages before publishing.' >&2
    exit 1
  fi
  gh release upload --repo "$GITHUB_REPOSITORY" -- "$RELEASE_TAG" "${missing[@]}"
fi

if [[ "$GITHUB_EVENT_NAME" != release && $(jq -r '.isDraft' <<< "$release") == true ]]; then
  gh release edit --repo "$GITHUB_REPOSITORY" --draft=false -- "$RELEASE_TAG"
fi
