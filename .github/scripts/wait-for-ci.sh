#!/usr/bin/env bash
# Copyright 2025 Emin Salih Açıkgöz
# SPDX-License-Identifier: Apache-2.0
#
# Wait for the CI workflow (ci.yml) to succeed for one exact commit.
# Usage: wait-for-ci.sh <owner/repo> <sha>
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <owner/repo> <sha>" >&2
  exit 2
fi

repo="$1"
sha="$2"
timeout="${CI_WAIT_TIMEOUT_SECONDS:-3600}"
poll="${CI_POLL_SECONDS:-15}"
deadline=$((SECONDS + timeout))

echo "Waiting for CI workflow (ci.yml) on ${sha} to succeed"
while :; do
  if ! runs="$(gh api --paginate \
    "repos/${repo}/actions/workflows/ci.yml/runs?head_sha=${sha}&per_page=100" \
    --jq '.workflow_runs[] | [.head_sha, .status, (.conclusion // ""), .event, (.head_branch // ""), .html_url] | join("|")')"; then
    echo "Failed to query GitHub Actions runs; retrying..."
    runs=""
  fi

  success=0
  pending=0
  failed=""
  # Non-whitespace delimiter preserves empty fields (for example a pending
  # run's empty conclusion). Pending runs are handled before conclusions so a
  # re-run can succeed even if an earlier completed run failed.
  while IFS='|' read -r run_sha status conclusion event branch url; do
    [ -n "${run_sha:-}" ] || continue
    [ "$run_sha" = "$sha" ] || continue
    case "$event" in
      push|workflow_dispatch) ;;
      *) continue ;;
    esac
    [ "$branch" = "master" ] || continue
    if [ "$status" != "completed" ]; then
      pending=1
      continue
    fi
    if [ "$conclusion" = "success" ]; then
      echo "CI succeeded for ${sha}: ${url}"
      success=1
      break
    fi
    failed="${failed}${url} (${conclusion})"$'\n'
  done <<< "$runs"

  if [ "$success" -eq 1 ]; then
    exit 0
  fi
  if [ "$pending" -eq 0 ] && [ -n "$failed" ]; then
    echo "::error::CI did not succeed for ${sha}:"
    printf '%s' "$failed"
    exit 1
  fi
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "::error::Timed out waiting for CI on ${sha}"
    exit 1
  fi
  sleep "$poll"
done
