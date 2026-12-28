#!/usr/bin/env bash
# Copyright 2025 Emin Salih Açıkgöz
# SPDX-License-Identifier: Apache-2.0
#
# Rerun failed jobs once per attempt only when every job that endpoint would
# rerun (conclusion not success/skipped/neutral) is a never-assigned job carrying
# GitHub's exact unacquired-runner annotation. Real failures, manual cancellations,
# stale attempts, and superseded runs are left untouched.
# Usage: retry-unacquired-jobs.sh <owner/repo> <run-id> <run-attempt>
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "usage: $0 <owner/repo> <run-id> <run-attempt>" >&2
  exit 2
fi

repo="$1"
run_id="$2"
attempt="$3"
max_attempts="${MAX_ATTEMPTS:-3}"

if ! [[ "$attempt" =~ ^[0-9]+$ ]] || ! [[ "$max_attempts" =~ ^[0-9]+$ ]]; then
  echo "run attempt and MAX_ATTEMPTS must be non-negative integers" >&2
  exit 2
fi
if [ "$attempt" -ge "$max_attempts" ]; then
  echo "Run ${run_id} is at attempt ${attempt}/${max_attempts}; not retrying"
  exit 0
fi

run_json="$(gh api "repos/${repo}/actions/runs/${run_id}")"
live_attempt="$(jq -r '.run_attempt' <<< "$run_json")"
status="$(jq -r '.status' <<< "$run_json")"
if [ "$status" != "completed" ] || [ "$live_attempt" != "$attempt" ]; then
  echo "Run ${run_id} is status=${status} attempt=${live_attempt}; expected completed attempt ${attempt}; not retrying"
  exit 0
fi

# Skip runs that are no longer the newest CI run for their concurrency group
# (ci.yml groups by workflow + github.ref), so a retry cannot cancel a newer run.
workflow_id="$(jq -r '.workflow_id' <<< "$run_json")"
run_ref="$(jq -r 'if .event == "pull_request" and ((.pull_requests // []) | length) > 0 then "refs/pull/\(.pull_requests[0].number)/merge" else "refs/heads/\(.head_branch)" end' <<< "$run_json")"

latest_run_for_ref() {
  gh api "repos/${repo}/actions/workflows/${workflow_id}/runs?per_page=100" | jq --arg ref "$run_ref" '[.workflow_runs[]? | select((if .event == "pull_request" and ((.pull_requests // []) | length) > 0 then "refs/pull/\(.pull_requests[0].number)/merge" else "refs/heads/\(.head_branch)" end) == $ref) | .id] | max // 0'
}

latest_run_id="$(latest_run_for_ref)"
if [ "$latest_run_id" != "$run_id" ]; then
  echo "Run ${run_id} is superseded by newer run ${latest_run_id} for ${run_ref}; not retrying"
  exit 0
fi

# Slurp pages because gh api --paginate emits one JSON object per page.
# A non-success/non-skipped/non-neutral job is treated as potentially rerun by
# rerun-failed-jobs; skipped dependents re-run through their failed dependency.
jobs_json="$(gh api --paginate "repos/${repo}/actions/runs/${run_id}/jobs?per_page=100" | jq -s '[.[].jobs[]?]')"
rerunnable_count="$(jq '[.[] | select(((.conclusion // "") | IN("success", "skipped", "neutral")) | not)] | length' <<< "$jobs_json")"
candidate_urls="$(jq -r '.[] | select(((.conclusion // "") | IN("success", "skipped", "neutral")) | not) | select(((.runner_id // 0) == 0) and (((.steps // []) | length) == 0)) | .check_run_url' <<< "$jobs_json")"

confirmed=0
while IFS= read -r check_run_url; do
  [ -n "$check_run_url" ] || continue
  check_run_path="${check_run_url#https://api.github.com/}"
  annotations="$(gh api --paginate "${check_run_path}/annotations" --jq '.[].message')"
  if grep -Fq "The job was not acquired by Runner of type hosted even after multiple attempts" <<< "$annotations"; then
    confirmed=$((confirmed + 1))
  fi
done <<< "$candidate_urls"

if [ "$confirmed" -eq 0 ] || [ "$confirmed" -ne "$rerunnable_count" ]; then
  echo "Run ${run_id} has ${rerunnable_count} rerunnable job(s) but only ${confirmed} confirmed unacquired; not retrying"
  exit 0
fi

# Re-check immediately before mutating so a run that appeared during annotation
# lookups is not cancelled by our stale rerun.
latest_run_id="$(latest_run_for_ref)"
if [ "$latest_run_id" != "$run_id" ]; then
  echo "Run ${run_id} became superseded by newer run ${latest_run_id}; not retrying"
  exit 0
fi

echo "Rerunning failed jobs for run ${run_id}: ${confirmed} job(s) never acquired a hosted runner"
gh api -X POST "repos/${repo}/actions/runs/${run_id}/rerun-failed-jobs" >/dev/null
