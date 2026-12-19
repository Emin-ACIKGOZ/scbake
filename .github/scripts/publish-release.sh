#!/usr/bin/env bash
# Copyright 2025 Emin Salih Açıkgöz
# SPDX-License-Identifier: Apache-2.0
#
# Publish a verified draft release by exact release ID, preserving the
# repository's latest-release pointer for manual re-releases of older tags.
# Usage: publish-release.sh <owner/repo> <release-id> <version> <is-prerelease> <manual-release>
set -euo pipefail
# SemVer lexical identifier ordering is ASCII bytewise; avoid locale collation.
export LC_ALL=C

if [ "$#" -ne 5 ]; then
  echo "usage: $0 <owner/repo> <release-id> <version> <is-prerelease> <manual-release>" >&2
  exit 2
fi

repo="$1"
release_id="$2"
version="$3"
is_prerelease="$4"
manual="$5"

is_valid_core() {
  local core="$1" part
  case "$core" in
    ""|.*|*.|*..*|*[!0-9.]*) return 1 ;;
  esac
  local -a parts
  IFS=. read -r -a parts <<< "$core"
  if [ "${#parts[@]}" -ne 3 ]; then
    return 1
  fi
  for part in "${parts[@]}"; do
    case "$part" in
      ""|*[!0-9]*) return 1 ;;
      0) ;;
      0*) return 1 ;;
    esac
  done
  return 0
}

is_valid_dotted_ids() {
  local value="$1" kind="$2" part
  case "$value" in
    ""|.*|*.|*..*) return 1 ;;
  esac
  local -a parts
  IFS=. read -r -a parts <<< "$value"
  for part in "${parts[@]}"; do
    case "$part" in
      ""|*[!0-9A-Za-z-]*) return 1 ;;
    esac
    if [ "$kind" = "prerelease" ]; then
      case "$part" in
        *[!0-9]*) ;;
        0) ;;
        0*) return 1 ;;
      esac
    fi
  done
  return 0
}

# Strict SemVer 2.0.0 validation for repository tags (leading "v" required).
is_valid_semver() {
  local value="$1" base core
  case "$value" in
    v*) ;;
    *) return 1 ;;
  esac
  value="${value#v}"
  case "$value" in
    *+*)
      base="${value%%+*}"
      is_valid_dotted_ids "${value#*+}" build || return 1
      ;;
    *) base="$value" ;;
  esac
  case "$base" in
    *-*)
      core="${base%%-*}"
      is_valid_dotted_ids "${base#*-}" prerelease || return 1
      ;;
    *) core="$base" ;;
  esac
  is_valid_core "$core"
}

case "$release_id" in
  ""|*[!0-9]*) echo "::error::Invalid release ID: ${release_id}" >&2; exit 1 ;;
esac
if ! is_valid_semver "$version"; then
  echo "::error::Invalid release version: ${version}" >&2
  exit 1
fi
case "$is_prerelease" in
  true|false) ;;
  *) echo "::error::Invalid prerelease state: ${is_prerelease}" >&2; exit 1 ;;
esac
case "$manual" in
  true|false) ;;
  *) echo "::error::Invalid manual release flag: ${manual}" >&2; exit 1 ;;
esac

# Compare canonical non-negative decimal strings without Bash integer
# arithmetic, so arbitrarily large SemVer identifiers are safe.
numeric_ge() {
  local target="$1" current="$2"
  if [ "${#target}" -ne "${#current}" ]; then
    if [ "${#target}" -gt "${#current}" ]; then return 0; else return 1; fi
  fi
  if [[ "$target" > "$current" || "$target" == "$current" ]]; then
    return 0
  fi
  return 1
}

# SemVer 2.0.0 precedence: numeric core and prerelease identifiers compare by
# length then lexically; prerelease is lower than release; build metadata is
# ignored.
version_ge() {
  local target="$1" current="$2"
  local t="${target#v}" c="${current#v}"
  t="${t%%+*}"
  c="${c%%+*}"
  local t_pre="" c_pre="" t_core="$t" c_core="$c"
  if [[ "$t" == *-* ]]; then
    t_pre="${t#*-}"
    t_core="${t%%-*}"
  fi
  if [[ "$c" == *-* ]]; then
    c_pre="${c#*-}"
    c_core="${c%%-*}"
  fi
  local t_major t_minor t_patch c_major c_minor c_patch
  IFS=. read -r t_major t_minor t_patch <<< "$t_core"
  IFS=. read -r c_major c_minor c_patch <<< "$c_core"
  if [ "$t_major" != "$c_major" ]; then
    if numeric_ge "$t_major" "$c_major"; then return 0; else return 1; fi
  fi
  if [ "$t_minor" != "$c_minor" ]; then
    if numeric_ge "$t_minor" "$c_minor"; then return 0; else return 1; fi
  fi
  if [ "$t_patch" != "$c_patch" ]; then
    if numeric_ge "$t_patch" "$c_patch"; then return 0; else return 1; fi
  fi
  if [ -z "$t_pre" ] && [ -z "$c_pre" ]; then return 0; fi
  if [ -z "$t_pre" ]; then return 0; fi
  if [ -z "$c_pre" ]; then return 1; fi
  local -a t_ids c_ids
  IFS=. read -r -a t_ids <<< "$t_pre"
  IFS=. read -r -a c_ids <<< "$c_pre"
  local count="${#t_ids[@]}"
  if [ "${#c_ids[@]}" -lt "$count" ]; then count="${#c_ids[@]}"; fi
  local i t_id c_id
  for (( i=0; i<count; i++ )); do
    t_id="${t_ids[i]}"
    c_id="${c_ids[i]}"
    if [ "$t_id" = "$c_id" ]; then continue; fi
    case "$t_id" in
      *[!0-9]*)
        case "$c_id" in
          *[!0-9]*)
            if [[ "$t_id" > "$c_id" ]]; then return 0; else return 1; fi
            ;;
          *) return 0 ;;
        esac
        ;;
      *)
        case "$c_id" in
          *[!0-9]*) return 1 ;;
          *)
            if numeric_ge "$t_id" "$c_id"; then return 0; else return 1; fi
            ;;
        esac
        ;;
    esac
  done
  if [ "${#t_ids[@]}" -gt "${#c_ids[@]}" ]; then return 0; fi
  if [ "${#t_ids[@]}" -lt "${#c_ids[@]}" ]; then return 1; fi
  return 0
}

# Re-read the exact draft by ID before publishing; never publish a different
# release or a tag that changed under us.
state="$(gh api "repos/${repo}/releases/${release_id}" \
  --jq '[(.draft|tostring), .tag_name, (.prerelease|tostring)] | @tsv')"
IFS=$'\t' read -r is_draft tag_name prerelease <<< "$state"
if [ "$is_draft" != "true" ]; then
  echo "::error::Release ${release_id} is not a draft; refusing to publish" >&2
  exit 1
fi
if [ "$tag_name" != "$version" ]; then
  echo "::error::Release ${release_id} is for tag ${tag_name}, not ${version}" >&2
  exit 1
fi
if [ "$prerelease" != "$is_prerelease" ]; then
  echo "::error::Release ${release_id} prerelease state (${prerelease}) does not match (${is_prerelease})" >&2
  exit 1
fi

latest=false
if [ "$prerelease" != "true" ]; then
  if [ "$manual" != "true" ]; then
    latest=true
  else
    if latest_out="$(gh api "repos/${repo}/releases/latest" --jq '.tag_name' 2>&1)"; then
      current_latest="$latest_out"
    elif [[ "$latest_out" == *"HTTP 404"* ]]; then
      # No published full release exists yet.
      current_latest=""
    else
      printf '%s\n' "$latest_out" >&2
      echo "::error::Could not determine current latest stable release; refusing to publish" >&2
      exit 1
    fi
    if [ -n "$current_latest" ] && ! is_valid_semver "$current_latest"; then
      echo "::error::Current latest release tag is not SemVer: ${current_latest}" >&2
      exit 1
    fi
    if [ -z "$current_latest" ] || version_ge "$version" "$current_latest"; then
      latest=true
    fi
  fi
fi

gh api --method PATCH "repos/${repo}/releases/${release_id}" \
  -F draft=false \
  -f make_latest="${latest}" \
  --jq '.html_url'
