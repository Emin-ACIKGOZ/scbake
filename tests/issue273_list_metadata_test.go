// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"strings"
	"testing"
)

// TestIssue273ListTemplatesShowsMetadata is the discovery regression for #273:
// `list templates` must expose descriptions, supported languages, and the
// declared binaries, required flags, and --set keys instead of names only.
func TestIssue273ListTemplatesShowsMetadata(t *testing.T) {
	output, err := runCLI("list", "templates")
	if err != nil {
		t.Fatalf("list templates failed: %v\n%s", err, output)
	}

	for _, want := range []string{
		"svelte_linter - Add ESLint configuration and dependencies for Svelte",
		"supported languages: svelte",
		"required binaries: npm",
		"go_linter - Create golangci-lint configuration (.golangci.yml)",
		"supported languages: go",
		"maven_linter - Configure Maven Checkstyle and inject the plugin into pom.xml",
		"supported languages: spring",
		"makefile - Create a Makefile with per-project build, test, and lint targets",
		"supported languages: all",
		"set keys: build_tool, test_command",
		"compliance - Add security and compliance files including a generated LICENSE",
		"required flags: --license, --copyright-holder",
		"set keys: license, copyright_holder",
		"ci_github - Create a GitHub Actions CI workflow based on manifest languages",
		"set keys: runner_os, go_version, node_version, java_version, java_distribution",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("list templates output missing %q:\n%s", want, output)
		}
	}
}
