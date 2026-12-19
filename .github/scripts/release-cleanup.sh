#!/usr/bin/env bash
# Copyright 2025 Emin Salih Açıkgöz
# SPDX-License-Identifier: Apache-2.0
#
# Clean up only resources created by this workflow run after a failure.
# Usage: release-cleanup.sh <owner/repo> <version> <release-id> <tag-pushed> <auto-release> <built-sha>
set -euo pipefail

if [ "$#" -ne 6 ]; then
  echo "usage: $0 <owner/repo> <version> <release-id> <tag-pushed> <auto-release> <built-sha>" >&2
  exit 2
fi

repo="$1"
version="$2"
release_id="$3"
tag_pushed="$4"
auto_release="$5"
built_sha="$6"

release_state_uncertain=0

if [ -n "$release_id" ]; then
  if state="$(gh api "repos/${repo}/releases/${release_id}" \
    --jq '[(.draft|tostring), .tag_name] | @tsv' 2>/dev/null)"; then
    IFS=$'\t' read -r is_draft release_tag <<< "$state"
    if [ "$release_tag" != "$version" ]; then
      echo "::warning::Release ${release_id} belongs to ${release_tag}, not ${version}; refusing to delete it"
      release_state_uncertain=1
    elif [ "$is_draft" = "true" ]; then
      gh api --method DELETE "repos/${repo}/releases/${release_id}" >/dev/null
      echo "Deleted unpublished draft release ${release_id} for ${version}"
    else
      echo "Release ${release_id} for ${version} is already published; leaving it and its tag intact"
      release_state_uncertain=1
    fi
  else
    echo "::warning::Could not inspect release ${release_id}; refusing to delete it"
    release_state_uncertain=1
  fi
fi

if [ "$tag_pushed" != "true" ] || [ "$auto_release" != "true" ] || [ -z "$built_sha" ]; then
  exit 0
fi

# Never delete a tag if any published release for it exists.
if ! releases="$(gh api --paginate "repos/${repo}/releases?per_page=100" \
  --jq '.[] | [.tag_name, (.draft|tostring)] | @tsv')"; then
  echo "::warning::Could not list releases; refusing to delete tag ${version}"
  exit 0
fi
if printf '%s\n' "$releases" | awk -F '\t' -v v="$version" \
  '$1 == v && $2 == "false" { found=1 } END { exit !found }'; then
  echo "Published release remains for ${version}; leaving tag intact"
  exit 0
fi
if [ "$release_state_uncertain" -eq 1 ]; then
  echo "Release state for ${version} is uncertain or published; leaving tag intact"
  exit 0
fi

# Only delete an automatic tag that this run pushed and that still points to
# the built commit.
if ! remote_refs="$(git ls-remote --tags origin \
  "refs/tags/${version}" "refs/tags/${version}^{}")"; then
  echo "::warning::Could not inspect remote tag ${version}; leaving it intact"
  exit 0
fi
remote_commit=""
remote_object=""
while IFS=$'\t' read -r sha ref; do
  if [ "$ref" = "refs/tags/${version}^{}" ]; then
    remote_commit="$sha"
  elif [ "$ref" = "refs/tags/${version}" ]; then
    remote_object="$sha"
  fi
done <<< "$remote_refs"
if [ -z "$remote_commit" ]; then
  remote_commit="$remote_object"
fi
if [ "$remote_commit" != "$built_sha" ]; then
  echo "Remote tag ${version} does not point to built commit ${built_sha}; leaving it intact"
  exit 0
fi

git push origin ":refs/tags/${version}"
echo "Deleted release tag ${version}"
