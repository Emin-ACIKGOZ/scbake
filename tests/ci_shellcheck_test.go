// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	shellcheckFlagRe = regexp.MustCompile(`-shellcheck=("[^"]*"|\S*)`)
	sha256HexRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	installerArgRe   = regexp.MustCompile(`(?:^|\s)install\.sh(?:\s|$)`)
)

// TestCIShellCheckPinnedAndRunsInstaller is a regression guard for issue #244:
// the lint job must install a pinned, checksum-verified ShellCheck binary, use
// it for both actionlint and install.sh, and fail on any ShellCheck diagnostic.
func TestCIShellCheckPinnedAndRunsInstaller(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	lines := readWorkflowLines(t, path)
	lint := yamlBlock(lines, "  lint:")
	if len(lint) == 0 {
		t.Fatalf("%s: lint job is missing", path)
	}

	assertShellCheckInstall(t, path, lint)
	assertActionLintUsesShellCheck(t, path, lint)
	assertInstallerShellCheckStep(t, path, lint)
}

func assertShellCheckInstall(t *testing.T, path string, lint []string) {
	t.Helper()

	step := yamlBlock(lint, "      - name: Install ShellCheck")
	if len(step) == 0 {
		t.Fatalf("%s: lint job has no Install ShellCheck step", path)
	}
	version := yamlScalar(t, step, "SHELLCHECK_VERSION")
	if !pinnedVersionRe.MatchString(version) {
		t.Errorf("%s: SHELLCHECK_VERSION = %q; must pin an exact released version", path, version)
	}
	sha := yamlScalar(t, step, "SHELLCHECK_SHA256")
	if !sha256HexRe.MatchString(sha) {
		t.Errorf("%s: SHELLCHECK_SHA256 = %q; must be a full SHA-256 digest", path, sha)
	}
	run := yamlScalar(t, step, "run")
	for _, want := range []string{
		"https://github.com/koalaman/shellcheck/releases/download/${SHELLCHECK_VERSION}/",
		"shellcheck-${SHELLCHECK_VERSION}.linux.x86_64.tar.xz",
		"sha256sum -c -",
	} {
		if !strings.Contains(run, want) {
			t.Errorf("%s: Install ShellCheck step must contain %q; got:\n%s", path, want, run)
		}
	}
}

func assertActionLintUsesShellCheck(t *testing.T, path string, lint []string) {
	t.Helper()

	step := yamlBlock(lint, "      - name: Lint workflows")
	if len(step) == 0 {
		t.Fatalf("%s: lint job has no Lint workflows step", path)
	}
	run := yamlScalar(t, step, "run")
	if !strings.Contains(run, ".github/workflows/*.yml") {
		t.Errorf("%s: Lint workflows step must check all workflow files; got:\n%s", path, run)
	}
	m := shellcheckFlagRe.FindStringSubmatch(run)
	if m == nil {
		t.Fatalf("%s: actionlint must pass -shellcheck=<pinned binary>; got:\n%s", path, run)
	}
	if value := strings.Trim(m[1], `"`); value == "" || !strings.Contains(value, "${RUNNER_TEMP}/shellcheck/shellcheck") {
		t.Errorf("%s: actionlint -shellcheck=%s must reference the pinned ShellCheck binary installed above", path, m[1])
	}
}

func assertInstallerShellCheckStep(t *testing.T, path string, lint []string) {
	t.Helper()

	step := yamlBlock(lint, "      - name: Run ShellCheck")
	if len(step) == 0 {
		t.Fatalf("%s: lint job has no Run ShellCheck step", path)
	}
	if hasKey(step, "continue-on-error") {
		t.Errorf("%s: Run ShellCheck must not set continue-on-error", path)
	}
	run := normalizeSpace(yamlScalar(t, step, "run"))
	if !strings.Contains(run, `"${RUNNER_TEMP}/shellcheck/shellcheck"`) {
		t.Errorf("%s: Run ShellCheck must invoke the pinned ShellCheck binary; got %q", path, run)
	}
	if !installerArgRe.MatchString(run) {
		t.Errorf("%s: Run ShellCheck must lint install.sh; got %q", path, run)
	}
	for _, forbidden := range []string{"--exclude", "-e ", "--severity", "--enable", "|| true", "disable=all"} {
		if strings.Contains(run, forbidden) {
			t.Errorf("%s: Run ShellCheck must not suppress diagnostics (%q); got %q", path, forbidden, run)
		}
	}
}
