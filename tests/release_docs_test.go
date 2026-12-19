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

// TestDocumentedReleaseVerificationFailsFast is a regression guard for issue
// #248 finding 4: the verification commands documented in RELEASING.md must
// run under `set -euo pipefail`, abort on a failed signature/checksum, and
// abort when any attestation verification iteration fails.
//
//nolint:cyclop // table-driven executable documentation test
func TestDocumentedReleaseVerificationFailsFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented shell verification block requires bash on POSIX")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "RELEASING.md")
	data, readErr := os.ReadFile(path) //nolint:gosec // fixed path under the module root
	if readErr != nil {
		t.Fatalf("read %s: %v", path, readErr)
	}
	block := extractMarkdownCodeBlock(t, string(data), "## Verifying a published release")
	requireContains(t, path+" verification block", block,
		"set -euo pipefail",
		"gh attestation verify",
		"|| exit 1",
	)

	stubs := map[string]string{
		"gh": `#!/bin/sh
printf 'gh %s\n' "$*" >> "$STUB_LOG"
case "$1 $2" in
  "release download")
    prev=""
    dir=""
    for arg in "$@"; do
      if [ "$prev" = "--dir" ]; then dir="$arg"; fi
      prev="$arg"
    done
    [ -n "$dir" ] || dir="."
    mkdir -p "$dir"
    for f in \
      scbake-linux-amd64 scbake-linux-arm64 \
      scbake-darwin-amd64 scbake-darwin-arm64 \
      scbake-windows-amd64.exe scbake-windows-arm64.exe \
      scbake_1.0.0_linux_amd64.sbom.json scbake_1.0.0_windows_amd64.sbom.json \
      SHA256SUMS SHA256SUMS.sigstore.json install.sh; do
      touch "$dir/$f"
    done
    ;;
  "attestation verify")
    if [ -n "${STUB_ATTEST_FAIL:-}" ] && [ "$3" = "$STUB_ATTEST_FAIL" ]; then
      echo "stub attestation failure for $3" >&2
      exit 1
    fi
    ;;
esac
`,
		"cosign": `#!/bin/sh
printf 'cosign %s\n' "$*" >> "$STUB_LOG"
if [ "${STUB_COSIGN_FAIL:-0}" = "1" ]; then
  echo "stub cosign failure" >&2
  exit 1
fi
`,
		"sha256sum": `#!/bin/sh
printf 'sha256sum %s\n' "$*" >> "$STUB_LOG"
`,
	}

	cases := []struct {
		name      string
		extraEnv  []string
		wantError bool
		wantLog   []string
		forbidLog []string
	}{
		{
			name:      "success verifies every asset",
			wantError: false,
			wantLog: []string{
				"cosign verify-blob",
				"sha256sum --check --ignore-missing SHA256SUMS",
				"gh attestation verify install.sh",
				"gh attestation verify scbake_1.0.0_windows_amd64.sbom.json",
			},
		},
		{
			name:      "cosign failure stops before checksums and attestations",
			extraEnv:  []string{"STUB_COSIGN_FAIL=1"},
			wantError: true,
			wantLog:   []string{"cosign verify-blob"},
			forbidLog: []string{"sha256sum", "attestation verify"},
		},
		{
			name:      "first attestation failure stops the loop",
			extraEnv:  []string{"STUB_ATTEST_FAIL=scbake-linux-amd64"},
			wantError: true,
			wantLog:   []string{"gh attestation verify scbake-linux-amd64"},
			forbidLog: []string{"gh attestation verify scbake-linux-arm64"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			binDir := filepath.Join(tmpDir, "bin")
			if mkErr := os.MkdirAll(binDir, 0o750); mkErr != nil {
				t.Fatalf("mkdir bin: %v", mkErr)
			}
			for name, content := range stubs {
				writeReleaseTestFile(t, filepath.Join(binDir, name), content, 0o755)
			}
			scriptPath := filepath.Join(tmpDir, "verify.sh")
			writeReleaseTestFile(t, scriptPath, block, 0o644)
			logFile := filepath.Join(tmpDir, "calls.log")

			cmd := exec.CommandContext(t.Context(), bash, scriptPath) //nolint:gosec // fixed test script path
			cmd.Dir = tmpDir
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"STUB_LOG="+logFile,
				"SOURCE_DIGEST=0123456789abcdef0123456789abcdef01234567",
			)
			cmd.Env = append(cmd.Env, tc.extraEnv...)
			out, runErr := cmd.CombinedOutput()
			if tc.wantError && runErr == nil {
				t.Fatalf("expected failure, got success:\n%s", out)
			}
			if !tc.wantError && runErr != nil {
				t.Fatalf("expected success, got %v:\n%s", runErr, out)
			}
			calls, logErr := os.ReadFile(logFile) //nolint:gosec // test artifact
			if logErr != nil {
				t.Fatalf("read stub log: %v", logErr)
			}
			logText := string(calls)
			requireContains(t, "verification log", logText, tc.wantLog...)
			for _, forbidden := range tc.forbidLog {
				if strings.Contains(logText, forbidden) {
					t.Errorf("verification did not fail fast: found %q in log:\n%s", forbidden, logText)
				}
			}
		})
	}
}

func extractMarkdownCodeBlock(t *testing.T, markdown, heading string) string {
	t.Helper()

	section := strings.Index(markdown, heading)
	if section < 0 {
		t.Fatalf("markdown heading %q not found", heading)
	}
	rest := markdown[section:]
	fence := "```sh\n"
	bashIdx := strings.Index(rest, "```bash\n")
	shIdx := strings.Index(rest, fence)
	if bashIdx >= 0 && (shIdx < 0 || bashIdx < shIdx) {
		fence = "```bash\n"
	}
	start := strings.Index(rest, fence)
	if start < 0 {
		t.Fatalf("no shell code block after %q", heading)
	}
	body := rest[start+len(fence):]
	end := strings.Index(body, "\n```")
	if end < 0 {
		t.Fatalf("unterminated shell code block after %q", heading)
	}
	return body[:end]
}

// TestDocumentedInstallVerificationFailsFast covers the manual verification
// block in docs/INSTALLING.md: cosign runs under `set -euo pipefail` and a bad
// signature stops before checksum or further downloads are trusted.
//
//nolint:cyclop // table-driven executable documentation test
func TestDocumentedInstallVerificationFailsFast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented shell verification block requires bash on POSIX")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	root := moduleRoot(t)
	path := filepath.Join(root, "docs", "INSTALLING.md")
	data, readErr := os.ReadFile(path) //nolint:gosec // fixed path under the module root
	if readErr != nil {
		t.Fatalf("read %s: %v", path, readErr)
	}
	block := extractMarkdownCodeBlock(t, string(data), "To verify by hand")
	requireContains(t, path+" verification block", block, "set -euo pipefail")

	stubs := map[string]string{
		"curl": `#!/bin/sh
printf 'curl %s\n' "$*" >> "$STUB_LOG"
for arg in "$@"; do
  url="$arg"
done
touch "${url##*/}"
`,
		"cosign": `#!/bin/sh
printf 'cosign %s\n' "$*" >> "$STUB_LOG"
if [ "${STUB_COSIGN_FAIL:-0}" = "1" ]; then
  echo "stub cosign failure" >&2
  exit 1
fi
`,
		"sha256sum": `#!/bin/sh
printf 'sha256sum %s\n' "$*" >> "$STUB_LOG"
`,
	}
	cases := []struct {
		name      string
		extraEnv  []string
		wantError bool
		wantLog   []string
		forbidLog []string
	}{
		{
			name:    "success",
			wantLog: []string{"cosign verify-blob", "sha256sum --check --ignore-missing SHA256SUMS"},
		},
		{
			name:      "cosign failure stops verification",
			extraEnv:  []string{"STUB_COSIGN_FAIL=1"},
			wantError: true,
			wantLog:   []string{"cosign verify-blob"},
			forbidLog: []string{"sha256sum"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			binDir := filepath.Join(tmpDir, "bin")
			if mkErr := os.MkdirAll(binDir, 0o750); mkErr != nil {
				t.Fatalf("mkdir bin: %v", mkErr)
			}
			for name, content := range stubs {
				writeReleaseTestFile(t, filepath.Join(binDir, name), content, 0o755)
			}
			scriptPath := filepath.Join(tmpDir, "verify.sh")
			writeReleaseTestFile(t, scriptPath, block, 0o644)
			logFile := filepath.Join(tmpDir, "calls.log")
			cmd := exec.CommandContext(t.Context(), bash, scriptPath) //nolint:gosec // fixed test script path
			cmd.Dir = tmpDir
			cmd.Env = append(os.Environ(),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"STUB_LOG="+logFile,
			)
			cmd.Env = append(cmd.Env, tc.extraEnv...)
			out, runErr := cmd.CombinedOutput()
			if tc.wantError && runErr == nil {
				t.Fatalf("expected failure, got success:\n%s", out)
			}
			if !tc.wantError && runErr != nil {
				t.Fatalf("expected success, got %v:\n%s", runErr, out)
			}
			calls, logErr := os.ReadFile(logFile) //nolint:gosec // test artifact
			if logErr != nil {
				t.Fatalf("read stub log: %v", logErr)
			}
			requireContains(t, "install verification log", string(calls), tc.wantLog...)
			for _, forbidden := range tc.forbidLog {
				if strings.Contains(string(calls), forbidden) {
					t.Errorf("install verification did not fail fast: found %q in log:\n%s", forbidden, calls)
				}
			}
		})
	}
}
