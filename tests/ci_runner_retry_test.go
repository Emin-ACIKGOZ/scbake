// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRetryUnacquiredJobsShellFixtures verifies the retry script only reruns
// jobs whose annotation says the hosted runner was never acquired, and stops at
// the attempt cap. Real cancellations and test failures must not be retried.
//
//nolint:cyclop // table-driven shell fixture test
func TestRetryUnacquiredJobsShellFixtures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("retry-unacquired-jobs.sh shell fixtures require bash on POSIX")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	root := moduleRoot(t)
	script := filepath.Join(root, ".github", "scripts", "retry-unacquired-jobs.sh")
	if _, statErr := os.Stat(script); statErr != nil {
		t.Fatalf("retry-unacquired-jobs.sh not found at %s: %v", script, statErr)
	}

	const (
		infraMessage = "The job was not acquired by Runner of type hosted even after multiple attempts"
		otherMessage = "The workflow was canceled by a newer commit"
		infraJob     = "111\tTest (macos-26, Go 1.27.x)\thttps://api.github.com/repos/owner/repo/check-runs/111\n"
		otherJob     = "222\tTest (macos-26-intel, Go 1.26.12)\thttps://api.github.com/repos/owner/repo/check-runs/222\n"
	)
	cases := []struct {
		name        string
		jobs        string
		annotations map[string]string
		attempt     string
		wantOutput  string
		wantLog     []string
		forbidLog   []string
		wantGhCalls bool
	}{
		{
			name: "reruns only unacquired job",
			jobs: infraJob + otherJob,
			annotations: map[string]string{
				"111": infraMessage + "\nDue to capacity constraints, jobs targeting macOS arm64 runners may experience longer queue times.\n",
				"222": otherMessage + "\n",
			},
			attempt:     "1",
			wantOutput:  "Retried 1 unacquired job(s) for run 12345",
			wantLog:     []string{"-X POST repos/owner/repo/actions/jobs/111/rerun"},
			forbidLog:   []string{"actions/jobs/222/rerun"},
			wantGhCalls: true,
		},
		{
			name: "ignores non-infrastructure cancellation",
			jobs: otherJob,
			annotations: map[string]string{
				"222": otherMessage + "\n",
			},
			attempt:     "1",
			wantOutput:  "Retried 0 unacquired job(s) for run 12345",
			forbidLog:   []string{"/rerun"},
			wantGhCalls: true,
		},
		{
			name:        "stops at attempt cap",
			jobs:        infraJob,
			annotations: map[string]string{"111": infraMessage + "\n"},
			attempt:     "3",
			wantOutput:  "attempt 3/3; not retrying",
			wantGhCalls: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
				writeReleaseTestFile(t, filepath.Join(annotationsDir, id), text, 0o644)
			}
			jobsFile := filepath.Join(tmpDir, "jobs")
			writeReleaseTestFile(t, jobsFile, tc.jobs, 0o644)

			ghStub := `#!/bin/sh
printf '%s\n' "$*" >> "$STUB_LOG"
case "$*" in
  *"/actions/runs/"*"/jobs"*)
    cat "$STUB_JOBS"
    ;;
  *"/check-runs/"*"/annotations"*)
    id=$(printf '%s\n' "$*" | sed -n 's#.*/check-runs/\([0-9]*\)/annotations.*#\1#p')
    cat "$STUB_ANNOTATIONS/$id"
    ;;
  *"/actions/jobs/"*"/rerun"*)
    ;;
  *)
    echo "unexpected gh call: $*" >&2
    exit 1
    ;;
esac
`
			writeReleaseTestFile(t, filepath.Join(binDir, "gh"), ghStub, 0o755)

			logFile := filepath.Join(tmpDir, "calls.log")
			cmd := exec.CommandContext(t.Context(), bash, script, "owner/repo", "12345", tc.attempt) //nolint:gosec // fixed test script and arguments
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"STUB_LOG="+logFile,
				"STUB_JOBS="+jobsFile,
				"STUB_ANNOTATIONS="+annotationsDir,
				"MAX_ATTEMPTS=3",
			)
			out, runErr := cmd.CombinedOutput()
			output := string(out)
			if runErr != nil {
				t.Fatalf("script failed: %v\n%s", runErr, output)
			}
			if !strings.Contains(output, tc.wantOutput) {
				t.Errorf("output missing %q:\n%s", tc.wantOutput, output)
			}

			logData, readErr := os.ReadFile(logFile) //nolint:gosec // test artifact
			if tc.wantGhCalls && readErr != nil {
				t.Fatalf("read gh call log: %v", readErr)
			}
			if !tc.wantGhCalls && !os.IsNotExist(readErr) {
				t.Errorf("expected no gh calls, but read log error was %v", readErr)
			}
			logText := string(logData)
			for _, want := range tc.wantLog {
				if !strings.Contains(logText, want) {
					t.Errorf("gh log missing %q:\n%s", want, logText)
				}
			}
			for _, forbidden := range tc.forbidLog {
				if strings.Contains(logText, forbidden) {
					t.Errorf("gh log must not contain %q:\n%s", forbidden, logText)
				}
			}
		})
	}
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
