// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestWaitForCIShellFixtures is a shell-level regression guard for issue #248
// finding 3: the gate must preserve empty pending-run conclusion fields,
// handle pending runs before completed failures, and fail on a completed
// failure or timeout.
//
//nolint:cyclop // table-driven shell fixture test
func TestWaitForCIShellFixtures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("wait-for-ci.sh shell fixtures require bash on POSIX")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	root := moduleRoot(t)
	script := filepath.Join(root, ".github", "scripts", "wait-for-ci.sh")
	if _, statErr := os.Stat(script); statErr != nil {
		t.Fatalf("wait-for-ci.sh not found at %s: %v", script, statErr)
	}

	const sha = "0123456789abcdef0123456789abcdef01234567"
	failed := sha + "|completed|failure|push|master|https://example/run/failed\n"
	pending := sha + "|in_progress||push|master|https://example/run/pending\n"
	succeeded := sha + "|completed|success|push|master|https://example/run/success\n"

	cases := []struct {
		name        string
		fixtures    []string
		timeout     string
		wantSuccess bool
		wantOutput  string
		wantCalls   string
	}{
		{
			name:        "pending-only times out",
			fixtures:    []string{pending},
			timeout:     "0",
			wantSuccess: false,
			wantOutput:  "Timed out waiting for CI",
			wantCalls:   "1",
		},
		{
			name:        "failed plus pending waits for success",
			fixtures:    []string{failed + pending, succeeded},
			timeout:     "5",
			wantSuccess: true,
			wantOutput:  "CI succeeded",
			wantCalls:   "2",
		},
		{
			name:        "failed-only fails immediately",
			fixtures:    []string{failed},
			timeout:     "5",
			wantSuccess: false,
			wantOutput:  "CI did not succeed",
			wantCalls:   "1",
		},
		{
			name:        "successful run passes",
			fixtures:    []string{succeeded},
			timeout:     "5",
			wantSuccess: true,
			wantOutput:  "CI succeeded",
			wantCalls:   "1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			binDir := filepath.Join(tmpDir, "bin")
			fixtureDir := filepath.Join(tmpDir, "fixtures")
			if mkErr := os.MkdirAll(binDir, 0o750); mkErr != nil {
				t.Fatalf("mkdir bin: %v", mkErr)
			}
			if mkErr := os.MkdirAll(fixtureDir, 0o750); mkErr != nil {
				t.Fatalf("mkdir fixtures: %v", mkErr)
			}
			for i, fixture := range tc.fixtures {
				writeReleaseTestFile(t, filepath.Join(fixtureDir, strconv.Itoa(i+1)), fixture, 0o644)
			}

			ghStub := `#!/bin/sh
printf '%s\n' "$*" >> "$STUB_LOG"
n=0
if [ -f "$STUB_COUNT" ]; then n=$(cat "$STUB_COUNT"); fi
n=$((n + 1))
printf '%s' "$n" > "$STUB_COUNT"
f="$STUB_FIXTURES/$n"
if [ ! -f "$f" ]; then f="$STUB_FIXTURES/last"; fi
cat "$f"
`
			writeReleaseTestFile(t, filepath.Join(binDir, "gh"), ghStub, 0o755)

			countFile := filepath.Join(tmpDir, "count")
			logFile := filepath.Join(tmpDir, "calls.log")
			cmd := exec.CommandContext(t.Context(), bash, script, "owner/repo", sha) //nolint:gosec // fixed test script and arguments
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"STUB_COUNT="+countFile,
				"STUB_LOG="+logFile,
				"STUB_FIXTURES="+fixtureDir,
				"CI_WAIT_TIMEOUT_SECONDS="+tc.timeout,
				"CI_POLL_SECONDS=0",
			)
			out, runErr := cmd.CombinedOutput()
			output := string(out)
			if tc.wantSuccess && runErr != nil {
				t.Fatalf("expected success, got %v:\n%s", runErr, output)
			}
			if !tc.wantSuccess && runErr == nil {
				t.Fatalf("expected failure, got success:\n%s", output)
			}
			if !strings.Contains(output, tc.wantOutput) {
				t.Errorf("output missing %q:\n%s", tc.wantOutput, output)
			}
			count, readErr := os.ReadFile(countFile) //nolint:gosec // test artifact
			if readErr != nil {
				t.Fatalf("read call count: %v", readErr)
			}
			if got := strings.TrimSpace(string(count)); got != tc.wantCalls {
				t.Errorf("gh calls = %q; want %s\noutput:\n%s", got, tc.wantCalls, output)
			}
		})
	}
}

func writeReleaseTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), mode); err != nil { //nolint:gosec // test temp path
		t.Fatalf("write %s: %v", path, err)
	}
}
