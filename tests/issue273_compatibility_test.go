// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const loggingNpmShim = `#!/bin/sh
printf '%s\n' "$*" >> "$NPM_LOG"
exit 0
`

// installLoggingNpm writes an npm shim that records every invocation in
// $NPM_LOG and succeeds without touching the project.
func installLoggingNpm(t *testing.T, work string) string {
	t.Helper()
	binDir := filepath.Join(work, "logging-bin")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("creating logging npm dir: %v", err)
	}
	npmPath := filepath.Join(binDir, "npm")
	if err := os.WriteFile(npmPath, []byte(loggingNpmShim), 0o700); err != nil { //nolint:gosec // executable PATH shim
		t.Fatalf("writing logging npm: %v", err)
	}
	return binDir
}

// TestIssue273ApplySvelteLinterGoProjectFailsBeforeNpm is the regression for
// #273: applying svelte_linter to a Go-only project must fail during preflight
// without invoking npm or writing the linter config.
func TestIssue273ApplySvelteLinterGoProjectFailsBeforeNpm(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "npm.log")
	t.Setenv("NPM_LOG", npmLog)

	if out, err := runScbake(t, work, binDir, "new", "goapp", "--lang", "go"); err != nil {
		t.Fatalf("preparing go project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "goapp")

	out, err := runScbake(t, project, binDir, "apply", "--with", "svelte_linter")
	if err == nil {
		t.Fatalf("apply --with svelte_linter on a Go project succeeded:\n%s", out)
	}
	for _, want := range []string{"svelte_linter", "go", "svelte", "--force"} {
		if !strings.Contains(out, want) {
			t.Errorf("error output missing %q:\n%s", want, out)
		}
	}
	if _, statErr := os.Stat(npmLog); !os.IsNotExist(statErr) {
		data, _ := os.ReadFile(filepath.Clean(npmLog))
		t.Errorf("incompatible apply invoked npm: %q", string(data))
	}
	if _, statErr := os.Stat(filepath.Join(project, "eslint.config.js")); !os.IsNotExist(statErr) {
		t.Errorf("incompatible apply wrote eslint.config.js (stat err: %v)", statErr)
	}
	assertNoScaffoldResidue(t, project)
}

// TestIssue273NewIncompatibleTemplateFailsBeforeDirectory verifies `new`
// rejects an incompatible language/template pairing before creating the project
// directory.
func TestIssue273NewIncompatibleTemplateFailsBeforeDirectory(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "npm.log")
	t.Setenv("NPM_LOG", npmLog)

	out, err := runScbake(t, work, binDir, "new", "goapp", "--lang", "go", "--with", "svelte_linter")
	if err == nil {
		t.Fatalf("new --lang go --with svelte_linter succeeded:\n%s", out)
	}
	if !strings.Contains(out, "does not support") {
		t.Errorf("error output missing incompatibility message:\n%s", out)
	}
	if strings.Contains(out, "Creating directory") {
		t.Errorf("new created the project directory before compatibility check:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(work, "goapp")); !os.IsNotExist(statErr) {
		t.Errorf("incompatible new left project directory behind (stat err: %v)", statErr)
	}
	if _, statErr := os.Stat(npmLog); !os.IsNotExist(statErr) {
		data, _ := os.ReadFile(filepath.Clean(npmLog))
		t.Errorf("incompatible new invoked npm: %q", string(data))
	}
}

// TestIssue273UnknownCompatibilityAllowedForTemplateOnlyProject verifies a
// project with no known language is not blocked by language compatibility.
func TestIssue273UnknownCompatibilityAllowedForTemplateOnlyProject(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "npm.log")
	t.Setenv("NPM_LOG", npmLog)

	if out, err := runScbake(t, work, binDir, "new", "docs", "--with", "makefile"); err != nil {
		t.Fatalf("preparing template-only project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "docs")
	out, err := runScbake(t, project, binDir, "apply", "--with", "svelte_linter")
	if err != nil {
		t.Fatalf("apply svelte_linter to template-only project failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "does not support target project language") {
		t.Errorf("unknown compatibility emitted an incompatibility warning:\n%s", out)
	}
	if _, statErr := os.Stat(npmLog); statErr != nil {
		t.Errorf("template-only compatible apply did not invoke npm: %v", statErr)
	}
}

// TestIssue273NestedTargetInheritsEnclosingProjectLanguage is the nested-target
// regression for #273: a subdirectory below a recorded Go project must inherit
// that project's language instead of bypassing the compatibility gate.
func TestIssue273NestedTargetInheritsEnclosingProjectLanguage(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "nested-npm.log")
	t.Setenv("NPM_LOG", npmLog)

	if out, err := runScbake(t, work, binDir, "new", "goapp", "--lang", "go", "--with", "git"); err != nil {
		t.Fatalf("preparing go project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "goapp")
	if err := os.Mkdir(filepath.Join(project, "sub"), 0o750); err != nil {
		t.Fatalf("creating nested target: %v", err)
	}

	out, err := runScbake(t, project, binDir, "apply", "--with", "svelte_linter", "sub")
	if err == nil {
		t.Fatalf("apply --with svelte_linter to a nested Go target succeeded:\n%s", out)
	}
	for _, want := range []string{"svelte_linter", "go", "svelte", "--force"} {
		if !strings.Contains(out, want) {
			t.Errorf("error output missing %q:\n%s", want, out)
		}
	}
	if _, statErr := os.Stat(npmLog); !os.IsNotExist(statErr) {
		data, _ := os.ReadFile(filepath.Clean(npmLog))
		t.Errorf("incompatible nested apply invoked npm: %q", string(data))
	}
	if _, statErr := os.Stat(filepath.Join(project, "sub", "eslint.config.js")); !os.IsNotExist(statErr) {
		t.Errorf("incompatible nested apply wrote eslint.config.js (stat err: %v)", statErr)
	}
	assertNoScaffoldResidue(t, project)
}

// TestIssue273ApplySvelteLinterForceWarnsAndRuns verifies --force warns about
// the incompatibility and still executes the template.
func TestIssue273ApplySvelteLinterForceWarnsAndRuns(t *testing.T) { //nolint:cyclop // forced-apply and subsequent-update regression
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "npm.log")
	t.Setenv("NPM_LOG", npmLog)

	if out, err := runScbake(t, work, binDir, "new", "goapp", "--lang", "go"); err != nil {
		t.Fatalf("preparing go project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "goapp")

	out, err := runScbake(t, project, binDir, "apply", "--with", "svelte_linter", "--force")
	if err != nil {
		t.Fatalf("forced apply failed: %v\n%s", err, out)
	}
	for _, want := range []string{"Warning", "svelte_linter", "go", "svelte", "--force"} {
		if !strings.Contains(out, want) {
			t.Errorf("forced apply output missing %q:\n%s", want, out)
		}
	}
	data, readErr := os.ReadFile(filepath.Clean(npmLog))
	if readErr != nil {
		t.Fatalf("forced apply did not invoke npm: %v", readErr)
	}
	for _, want := range []string{"install --save-dev", "pkg set"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("npm log missing %q:\n%s", want, data)
		}
	}
	eslintConfig := filepath.Join(project, "eslint.config.js")
	if _, statErr := os.Stat(eslintConfig); statErr != nil {
		t.Errorf("forced apply did not write eslint.config.js: %v", statErr)
	}

	manifestData, readErr := os.ReadFile(filepath.Join(project, "scbake.toml")) //nolint:gosec // test-controlled temp path
	if readErr != nil {
		t.Fatalf("reading manifest after forced apply: %v", readErr)
	}
	if !strings.Contains(string(manifestData), `name = "svelte_linter"`) {
		t.Errorf("forced apply did not record svelte_linter in the manifest:\n%s", manifestData)
	}

	out, err = runScbake(t, project, binDir, "update")
	if err != nil {
		t.Fatalf("update after forced apply failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "does not support target project language") {
		t.Errorf("update re-ran the compatibility preflight:\n%s", out)
	}
	if _, statErr := os.Stat(eslintConfig); statErr != nil {
		t.Errorf("update after forced apply lost eslint.config.js: %v", statErr)
	}
	afterUpdateLog, readErr := os.ReadFile(filepath.Clean(npmLog))
	if readErr != nil {
		t.Fatalf("reading npm log after update: %v", readErr)
	}
	if string(afterUpdateLog) != string(data) {
		t.Errorf("update re-ran npm instead of reconciling managed files:\nbefore:\n%s\nafter:\n%s", data, afterUpdateLog)
	}
}

// TestIssue273ApplySvelteLinterCompatibleLanguage verifies a Svelte project
// still applies svelte_linter without a compatibility warning.
func TestIssue273ApplySvelteLinterCompatibleLanguage(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	binDir := installFakeNpm(t, work)
	if out, err := runScbake(t, work, binDir, "new", "web", "--lang", "svelte"); err != nil {
		t.Fatalf("preparing svelte project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "web")

	out, err := runScbake(t, project, binDir, "apply", "--with", "svelte_linter")
	if err != nil {
		t.Fatalf("apply --with svelte_linter on a Svelte project failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "does not support target project language") {
		t.Errorf("compatible apply emitted an incompatibility warning:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(project, "eslint.config.js")); statErr != nil {
		t.Errorf("compatible apply did not write eslint.config.js: %v", statErr)
	}
}

// TestIssue273MonorepoSubprojectCompatibility verifies the language gate is
// scoped to the target project in a mixed monorepo: a Go subproject rejects
// svelte_linter before npm runs, while a Svelte subproject accepts it.
func TestIssue273MonorepoSubprojectCompatibility(t *testing.T) {
	skipUnlessShellFixture(t)

	work := t.TempDir()
	fakeBin := installFakeNpm(t, work)
	if out, err := runScbake(t, work, fakeBin, "new", "repo", "--with", "git,makefile"); err != nil {
		t.Fatalf("preparing monorepo root: %v\n%s", err, out)
	}
	repo := filepath.Join(work, "repo")
	if out, err := runScbake(t, repo, fakeBin, "apply", "--lang", "go", "services/api"); err != nil {
		t.Fatalf("adding go subproject: %v\n%s", err, out)
	}
	if out, err := runScbake(t, repo, fakeBin, "apply", "--lang", "svelte", "apps/web"); err != nil {
		t.Fatalf("adding svelte subproject: %v\n%s", err, out)
	}

	logBin := installLoggingNpm(t, work)
	npmLog := filepath.Join(work, "monorepo-npm.log")
	t.Setenv("NPM_LOG", npmLog)

	out, err := runScbake(t, repo, logBin, "apply", "--with", "svelte_linter", "services/api")
	if err == nil {
		t.Fatalf("svelte_linter applied to the Go subproject:\n%s", out)
	}
	if _, statErr := os.Stat(npmLog); !os.IsNotExist(statErr) {
		data, _ := os.ReadFile(filepath.Clean(npmLog))
		t.Errorf("Go subproject compatibility failure invoked npm: %q", string(data))
	}

	if out, err := runScbake(t, repo, fakeBin, "apply", "--with", "svelte_linter", "apps/web"); err != nil {
		t.Fatalf("svelte_linter failed on Svelte subproject: %v\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "apps", "web", "eslint.config.js")); statErr != nil {
		t.Errorf("svelte_linter config missing from Svelte subproject: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "services", "api", "eslint.config.js")); !os.IsNotExist(statErr) {
		t.Errorf("Go subproject contains eslint.config.js (stat err: %v)", statErr)
	}
}
