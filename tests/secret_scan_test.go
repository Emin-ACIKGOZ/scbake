// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretScanPinnedAndCoversHistory is a regression guard for issue #248:
// a pinned secret scan must run on the repository and its full history in CI
// and the release workflow, using the shared .gitleaks.toml configuration.
//
//nolint:cyclop // table-driven workflow assertions
func TestSecretScanPinnedAndCoversHistory(t *testing.T) {
	root := moduleRoot(t)

	ciPath := filepath.Join(root, ".github", "workflows", "ci.yml")
	ciLines := readWorkflowLines(t, ciPath)
	ciJob := yamlBlock(ciLines, "  secret-scan:")
	if len(ciJob) == 0 {
		t.Fatalf("%s: secret-scan job is missing", ciPath)
	}
	ciCheckout := strings.Join(yamlBlock(ciJob, "      - name: Checkout"), "\n")
	for _, want := range []string{"fetch-depth: 0"} {
		if !strings.Contains(ciCheckout, want) {
			t.Errorf("%s: secret-scan checkout must contain %q", ciPath, want)
		}
	}
	ciJobText := strings.Join(ciJob, "\n")
	for _, want := range []string{
		"go install github.com/zricethezav/gitleaks/v8@v8.30.1",
		"gitleaks dir",
		"gitleaks git",
		"--log-opts=--all",
	} {
		if !strings.Contains(ciJobText, want) {
			t.Errorf("%s: secret scan must contain %q", ciPath, want)
		}
	}

	releasePath := filepath.Join(root, ".github", "workflows", "release.yml")
	releaseData, err := os.ReadFile(releasePath) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read %s: %v", releasePath, err)
	}
	releaseText := string(releaseData)
	for _, want := range []string{
		"Install gitleaks",
		"Scan repository and history for secrets",
		"go install github.com/zricethezav/gitleaks/v8@v8.30.1",
		"gitleaks dir",
		"gitleaks git",
		"--log-opts=--all",
	} {
		if !strings.Contains(releaseText, want) {
			t.Errorf("%s: release secret scan must contain %q", releasePath, want)
		}
	}

	// Manual tag re-releases check out older trees whose go.mod selects an
	// older Go version, while setup-go exports GOTOOLCHAIN=local. The release
	// scan runs on that path too, so gitleaks must be allowed to fetch its
	// required toolchain (go >= 1.24.11).
	releaseLines := strings.Split(releaseText, "\n")
	installGitleaks := yamlBlock(releaseLines, "      - name: Install gitleaks")
	if len(installGitleaks) == 0 {
		t.Fatalf("%s: Install gitleaks step is missing", releasePath)
	}
	installBlock := strings.Join(installGitleaks, "\n")
	for _, want := range []string{"env:", "GOTOOLCHAIN: auto"} {
		if !strings.Contains(installBlock, want) {
			t.Errorf("%s: Install gitleaks must set %q for manual re-releases of older tags; got:\n%s", releasePath, want, installBlock)
		}
	}

	config, err := os.ReadFile(filepath.Join(root, ".gitleaks.toml")) //nolint:gosec // fixed path under the module root
	if err != nil {
		t.Fatalf("read .gitleaks.toml: %v", err)
	}
	if !strings.Contains(string(config), "useDefault = true") {
		t.Error(".gitleaks.toml must extend the upstream default ruleset")
	}
}
