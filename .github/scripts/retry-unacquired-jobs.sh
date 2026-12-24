#!/usr/bin/env bash
# Copyright 2025 Emin Salih Açıkgöz
# SPDX-License-Identifier: Apache-2.0
#
# Rerun jobs that never acquired a hosted runner (for example macOS arm64
# capacity timeouts). Real test or lint failures are left untouched.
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

jobs="$(gh api --paginate \
  "repos/${repo}/actions/runs/${run_id}/jobs?per_page=100" \
  --jq '.jobs[] | select(.runner_id == 0 and ((.steps // []) | length) == 0 and .conclusion != "success" and .conclusion != "skipped") | [.id, .name, .check_run_url] | @tsv')"

retried=0
while IFS=$'\t' read -r job_id name check_run_url; do
  [ -n "${job_id:-}" ] || continue
  check_run_path="${check_run_url#https://api.github.com/}"
  annotations="$(gh api "${check_run_path}/annotations" --jq '.[].message')"
  if grep -Fq "The job was not acquired by Runner of type hosted even after multiple attempts" <<< "$annotations"; then
    echo "Rerunning ${name} (${job_id}): hosted runner was not acquired"
    gh api -X POST "repos/${repo}/actions/jobs/${job_id}/rerun" >/dev/null
    retried=$((retried + 1))
  fi
done <<< "$jobs"

echo "Retried ${retried} unacquired job(s) for run ${run_id}"
