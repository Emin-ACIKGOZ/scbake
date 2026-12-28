// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const ghConclusionCanceled = "cancelled" //nolint:misspell // exact GitHub API conclusion enum spelling

type retryScriptCase struct {
	name          string
	jobsPages     [][]map[string]any
	annotations   map[string]string
	attempt       string
	runAttempt    int
	runStatus     string
	recentRuns    []map[string]any
	wantOutput    string
	wantPostCount int
	wantGhCalls   bool
	forbidInLog   []string
}

func retryJob(id int, name, checkRunID, conclusion string, runnerID any, stepCount int) map[string]any {
	steps := make([]string, stepCount)
	for i := range steps {
		steps[i] = fmt.Sprintf("step-%d", i)
	}
	return map[string]any{
		"id":            id,
		"name":          name,
		"check_run_url": "https://api.github.com/repos/owner/repo/check-runs/" + checkRunID,
		"runner_id":     runnerID,
		"steps":         steps,
		"conclusion":    conclusion,
	}
}

func retryPullRun(id int, prNumber int) map[string]any {
	return map[string]any{
		"id":            id,
		"event":         "pull_request",
		"head_branch":   fmt.Sprintf("branch-%d", prNumber),
		"pull_requests": []map[string]any{{"number": prNumber}},
	}
}

func defaultRecentRun() map[string]any {
	return retryPullRun(12345, 350)
}

func TestRetryUnacquiredJobsShellFixtures(t *testing.T) {
	infraJob := retryJob(111, "Test (macos-26, Go 1.27.x)", "111", ghConclusionCanceled, 0, 0)
	otherJob := retryJob(222, "Test (macos-26-intel, Go 1.26.12)", "222", ghConclusionCanceled, 0, 0)
	skippedBuild := retryJob(333, "Build", "333", "skipped", nil, 0)
	executedFail := retryJob(444, "Test (ubuntu-latest, Go 1.27.x)", "444", "failure", 987654, 3)
	executedStepJob := retryJob(555, "Test (macos-26, Go 1.27.x)", "555", ghConclusionCanceled, 0, 1)

	infraAnnotations := map[string]string{
		"111": "The job was not acquired by Runner of type hosted even after multiple attempts\nDue to capacity constraints, jobs targeting macOS arm64 runners may experience longer queue times.\n",
		"222": "The job was not acquired by Runner of type hosted even after multiple attempts\n",
	}

	cases := []retryScriptCase{
		{
			name:        "reruns run once when only unacquired runner starved",
			jobsPages:   [][]map[string]any{{infraJob, skippedBuild}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			wantOutput:    "Rerunning failed jobs for run 12345: 1 job(s) never acquired a hosted runner",
			wantPostCount: 1,
			wantGhCalls:   true,
			forbidInLog:   []string{"/actions/jobs/111/rerun"},
		},
		{
			name:        "reruns once across two pages of unacquired jobs",
			jobsPages:   [][]map[string]any{{infraJob}, {otherJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			wantOutput:    "Rerunning failed jobs for run 12345: 2 job(s) never acquired a hosted runner",
			wantPostCount: 1,
			wantGhCalls:   true,
		},
		{
			name:      "ignores manual cancellation without unacquired annotation",
			jobsPages: [][]map[string]any{{infraJob}},
			annotations: map[string]string{
				"111": "The run was canceled by @octocat.\n",
			},
			attempt: "1", runAttempt: 1, runStatus: "completed",
			wantOutput:  "1 rerunnable job(s) but only 0 confirmed unacquired; not retrying",
			wantGhCalls: true,
		},
		{
			name:      "does not retry unannotated canceled job alongside starved job",
			jobsPages: [][]map[string]any{{infraJob, otherJob}},
			annotations: map[string]string{
				"111": infraAnnotations["111"],
				"222": "The run was canceled by @octocat.\n",
			},
			attempt: "1", runAttempt: 1, runStatus: "completed",
			wantOutput:  "2 rerunnable job(s) but only 1 confirmed unacquired; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "does not retry real test failure alongside starved job",
			jobsPages:   [][]map[string]any{{infraJob, executedFail}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			wantOutput:  "2 rerunnable job(s) but only 1 confirmed unacquired; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "does not retry stepped job with matching annotation alongside starved job",
			jobsPages:   [][]map[string]any{{infraJob, executedStepJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			wantOutput:  "2 rerunnable job(s) but only 1 confirmed unacquired; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "excludes candidate that ran steps even with matching annotation",
			jobsPages:   [][]map[string]any{{executedStepJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			wantOutput:  "1 rerunnable job(s) but only 0 confirmed unacquired; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "stops at attempt cap before calling gh",
			jobsPages:   [][]map[string]any{{infraJob}},
			annotations: infraAnnotations,
			attempt:     "3", runAttempt: 3, runStatus: "completed",
			wantOutput:  "attempt 3/3; not retrying",
			wantGhCalls: false,
		},
		{
			name:        "skips when run already advanced to a newer attempt",
			jobsPages:   [][]map[string]any{{infraJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 2, runStatus: "completed",
			wantOutput:  "status=completed attempt=2; expected completed attempt 1; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "skips superseded run for the same pull request",
			jobsPages:   [][]map[string]any{{infraJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			recentRuns:  []map[string]any{retryPullRun(99999, 350), defaultRecentRun()},
			wantOutput:  "superseded by newer run 99999 for refs/pull/350/merge; not retrying",
			wantGhCalls: true,
		},
		{
			name:        "ignores newer runs belonging to a different pull request",
			jobsPages:   [][]map[string]any{{infraJob}},
			annotations: infraAnnotations,
			attempt:     "1", runAttempt: 1, runStatus: "completed",
			recentRuns:    []map[string]any{retryPullRun(99999, 351), defaultRecentRun()},
			wantOutput:    "Rerunning failed jobs for run 12345",
			wantPostCount: 1,
			wantGhCalls:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.attempt == "" {
				t.Fatal("test case missing attempt")
			}
			output, logText := runRetryScriptFixture(t, tc)
			if !strings.Contains(output, tc.wantOutput) {
				t.Errorf("output missing %q:\n%s", tc.wantOutput, output)
			}
			if !tc.wantGhCalls {
				if logText != "" {
					t.Errorf("expected no gh calls, got:\n%s", logText)
				}
				return
			}
			gotPosts := strings.Count(logText, "/rerun-failed-jobs")
			if gotPosts != tc.wantPostCount {
				t.Errorf("rerun-failed-jobs POST count = %d, want %d\ngh log:\n%s", gotPosts, tc.wantPostCount, logText)
			}
			for _, forbidden := range tc.forbidInLog {
				if strings.Contains(logText, forbidden) {
					t.Errorf("gh log must not contain %q:\n%s", forbidden, logText)
				}
			}
		})
	}
}

//nolint:cyclop // fixture setup, stub CLI, and subprocess execution
func runRetryScriptFixture(t *testing.T, tc retryScriptCase) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("retry-unacquired-jobs.sh shell fixtures require POSIX shell utilities")
	}
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}

	root := moduleRoot(t)
	script := filepath.Join(root, ".github", "scripts", "retry-unacquired-jobs.sh")
	if _, statErr := os.Stat(script); statErr != nil {
		t.Fatalf("retry-unacquired-jobs.sh not found at %s: %v", script, statErr)
	}

	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	annotationsDir := filepath.Join(tmpDir, "annotations")
	if mkErr := os.MkdirAll(binDir, 0o750); mkErr != nil {
		t.Fatalf("mkdir bin: %v", mkErr)
	}
	if mkErr := os.MkdirAll(annotationsDir, 0o750); mkErr != nil {
		t.Fatalf("mkdir annotations: %v", mkErr)
	}
	for id, text := range tc.annotations {
		var entries []map[string]string
		for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			entries = append(entries, map[string]string{"message": line})
		}
		writeJSONFile(t, filepath.Join(annotationsDir, id+".json"), entries)
	}

	var jobsBody strings.Builder
	for _, page := range tc.jobsPages {
		encoded, err := json.Marshal(map[string]any{"jobs": page})
		if err != nil {
			t.Fatalf("marshal jobs page: %v", err)
		}
		jobsBody.Write(encoded)
	}
	jobsPath := filepath.Join(tmpDir, "jobs.json")
	writeReleaseTestFile(t, jobsPath, jobsBody.String(), 0o644)

	runBody := retryPullRun(12345, 350)
	runBody["status"] = tc.runStatus
	runBody["run_attempt"] = tc.runAttempt
	runBody["workflow_id"] = 209914059
	runPath := filepath.Join(tmpDir, "run.json")
	writeJSONFile(t, runPath, runBody)

	recentRuns := tc.recentRuns
	if recentRuns == nil {
		recentRuns = []map[string]any{defaultRecentRun()}
	}
	runsPath := filepath.Join(tmpDir, "runs.json")
	writeJSONFile(t, runsPath, map[string]any{"workflow_runs": recentRuns})

	ghStub := `#!/bin/sh
printf '%s\n' "$*" >> "$STUB_LOG"
case "$*" in
  *"/rerun-failed-jobs"*)
    ;;
  *"/actions/runs/"*"/jobs"*)
    cat "$STUB_JOBS"
    ;;
  *"/check-runs/"*"/annotations"*)
    id=$(printf '%s\n' "$*" | sed -n 's#.*/check-runs/\([0-9]*\)/annotations.*#\1#p')
    cat "$STUB_ANNOTATIONS/$id.json"
    ;;
  *"/actions/workflows/"*"/runs"*)
    cat "$STUB_RUNS"
    ;;
  *"/actions/runs/"*)
    cat "$STUB_RUN"
    ;;
  *)
    echo "unexpected gh call: $*" >&2
    exit 1
    ;;
esac
`
	writeReleaseTestFile(t, filepath.Join(binDir, "gh"), ghStub, 0o755)

	logFile := filepath.Join(tmpDir, "calls.log")
	cmd := exec.CommandContext(t.Context(), "bash", script, "owner/repo", "12345", tc.attempt) //nolint:gosec // fixed repository script and numeric test arguments
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+logFile,
		"STUB_JOBS="+jobsPath,
		"STUB_RUN="+runPath,
		"STUB_RUNS="+runsPath,
		"STUB_ANNOTATIONS="+annotationsDir,
		"MAX_ATTEMPTS=3",
	)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("script failed: %v\n%s", runErr, string(out))
	}

	logData, readErr := os.ReadFile(logFile) //nolint:gosec // test artifact in t.TempDir()
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatalf("read gh call log: %v", readErr)
	}
	return string(out), string(logData)
}

func writeJSONFile(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal JSON fixture %s: %v", path, err)
	}
	writeReleaseTestFile(t, path, string(data), 0o644)
}

func TestCIWorkflowSplitsMacOSRunners(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	lines := readWorkflowLines(t, path)
	testJob := yamlBlock(lines, "  test:")
	if len(testJob) == 0 {
		t.Fatalf("%s: test job is missing", path)
	}
	matrix := strings.Join(yamlBlock(testJob, "      matrix:"), "\n")
	for _, want := range []string{
		"os: [ubuntu-latest, windows-latest]",
		"- os: macos-26",
		`go-version: "1.27.x"`,
		"- os: macos-26-intel",
		`go-version: "1.26.12"`,
	} {
		if !strings.Contains(matrix, want) {
			t.Errorf("%s: test matrix missing %q:\n%s", path, want, matrix)
		}
	}
	if strings.Contains(matrix, "os: [ubuntu-latest, macos-26, windows-latest]") {
		t.Errorf("%s: test matrix must not request macos-26 for both Go versions:\n%s", path, matrix)
	}
	if got := strings.Count(matrix, "os: macos-26\n"); got != 1 {
		t.Errorf("%s: test matrix has %d macos-26 arm64 entries; want 1:\n%s", path, got, matrix)
	}
}

func TestRetryCIWorkflowPolicy(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "retry-ci.yml")
	lines := readWorkflowLines(t, path)
	if len(lines) < 2 || lines[0] != "# Copyright 2025 Emin Salih Açıkgöz" || lines[1] != "# SPDX-License-Identifier: Apache-2.0" {
		t.Errorf("%s: workflow must start with the repository copyright/SPDX header", path)
	}
	content := strings.Join(lines, "\n")
	for _, want := range []string{
		"workflow_run:",
		`workflows: ["CI"]`,
		"types: [completed]",
		"actions: write",
		"checks: read",
		"contents: read",
		"ref: ${{ github.event.repository.default_branch }}",
		"persist-credentials: false",
		".github/scripts/retry-unacquired-jobs.sh",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("%s: missing %q", path, want)
		}
	}
	for _, forbidden := range []string{
		"workflow_run.head_sha",
		"workflow_run.head_branch",
		"workflow_run.head_repository",
	} {
		if strings.Contains(content, forbidden) {
			t.Errorf("%s: must check out the trusted default branch, not %q", path, forbidden)
		}
	}
}
