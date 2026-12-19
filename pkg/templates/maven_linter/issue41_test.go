// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package mavenlinter

import (
	"io"
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/types"
	"strings"
	"testing"
)

func issue41CaptureStderr(t *testing.T, fn func()) string {
	t.Helper()

	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stderr pipe: %v", err)
	}
	original := os.Stderr
	os.Stderr = writeEnd
	defer func() {
		os.Stderr = original
		_ = readEnd.Close()
	}()

	fn()
	if err := writeEnd.Close(); err != nil {
		os.Stderr = original
		t.Fatalf("close stderr pipe: %v", err)
	}
	os.Stderr = original
	out, err := io.ReadAll(readEnd)
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	return string(out)
}

// TestIssue41_MavenRegistrySnippetOverrideWarns covers the XML sink: applying a
// registry-overridden pom_snippet.xml.tpl that differs from the built-in
// snippet must warn once with the registry, template, and target names.
func TestIssue41_MavenRegistrySnippetOverrideWarns(t *testing.T) {
	const cached = "<plugin><artifactId>registry-checkstyle-plugin</artifactId></plugin>"
	cacheDir, policy := issue138CachedSnippet(t, cached)
	h := newTestExecutionHelper(t)

	taskList, err := (&Handler{}).GetTasksWithRegistryPolicies(h.projectDir, "", cacheDir, []templateregistry.RegistryPolicy{policy})
	if err != nil {
		t.Fatalf("GetTasksWithRegistries: %v", err)
	}
	tc := types.TaskContext{
		TargetPath: h.projectDir,
		Manifest:   &types.Manifest{SbakeVersion: "v1.0.0"},
	}

	var execErr error
	stderr := issue41CaptureStderr(t, func() {
		execErr = taskList[1].Execute(tc)
	})
	if execErr != nil {
		t.Fatalf("Execute: %v", execErr)
	}
	if strings.Count(stderr, "overrides build-file template") != 1 {
		t.Fatalf("warning count = %d, want 1:\n%s", strings.Count(stderr, "overrides build-file template"), stderr)
	}
	for _, want := range []string{"Warning:", "registry \"acme\"", "maven_linter", "pom_snippet.xml.tpl", "pom.xml", "review the generated file"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("warning missing %q:\n%s", want, stderr)
		}
	}
	pom, err := h.readPom()
	if err != nil {
		t.Fatalf("reading pom.xml: %v", err)
	}
	if !strings.Contains(pom, "registry-checkstyle-plugin") {
		t.Errorf("registry snippet was not inserted into pom.xml")
	}
}

// TestIssue41_MavenRegistrySnippetUnchangedIsQuiet ensures an override that
// matches the embedded snippet does not emit a warning.
func TestIssue41_MavenRegistrySnippetUnchangedIsQuiet(t *testing.T) {
	embedded, err := templates.ReadFile("pom_snippet.xml.tpl")
	if err != nil {
		t.Fatalf("reading embedded snippet: %v", err)
	}
	cacheDir, policy := issue138CachedSnippet(t, string(embedded))
	h := newTestExecutionHelper(t)

	taskList, err := (&Handler{}).GetTasksWithRegistryPolicies(h.projectDir, "", cacheDir, []templateregistry.RegistryPolicy{policy})
	if err != nil {
		t.Fatalf("GetTasksWithRegistries: %v", err)
	}
	tc := types.TaskContext{TargetPath: h.projectDir, Manifest: &types.Manifest{SbakeVersion: "v1.0.0"}}
	stderr := issue41CaptureStderr(t, func() {
		if err := taskList[1].Execute(tc); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	})
	if stderr != "" {
		t.Errorf("unexpected warning for unchanged snippet:\n%s", stderr)
	}
}

// TestIssue41_MavenTamperedCachedSnippetIsRejected proves the pinned cache
// manifest hash is verified before the snippet reaches the pom.xml splice: a
// cached snippet edited after pull falls back to the embedded default instead
// of being inserted.
//
//nolint:cyclop // assertion-heavy tamper regression
func TestIssue41_MavenTamperedCachedSnippetIsRejected(t *testing.T) {
	cacheDir, policy := issue138CachedSnippet(t, "<plugin>attacker-plugin</plugin>")
	cachedFile := filepath.Join(cacheDir, "acme", templateName, "pom_snippet.xml.tpl")
	if err := os.WriteFile(cachedFile, []byte("<plugin>tampered-plugin</plugin>"), 0o600); err != nil {
		t.Fatalf("tampering cached snippet: %v", err)
	}

	h := newTestExecutionHelper(t)
	taskList, err := (&Handler{}).GetTasksWithRegistryPolicies(h.projectDir, "", cacheDir, []templateregistry.RegistryPolicy{policy})
	if err != nil {
		t.Fatalf("GetTasksWithRegistryPolicies: %v", err)
	}
	snippet := issue138Snippet(t, taskList)
	embedded, err := templates.ReadFile("pom_snippet.xml.tpl")
	if err != nil {
		t.Fatalf("reading embedded snippet: %v", err)
	}
	if snippet != string(embedded) {
		t.Fatalf("tampered cached snippet reached the plan: %q", snippet)
	}
	if strings.Contains(snippet, "tampered-plugin") || strings.Contains(snippet, "attacker-plugin") {
		t.Fatalf("untrusted snippet content reached the plan: %q", snippet)
	}

	tc := types.TaskContext{TargetPath: h.projectDir, Manifest: &types.Manifest{SbakeVersion: "v1.0.0"}}
	stderr := issue41CaptureStderr(t, func() {
		if err := taskList[1].Execute(tc); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	})
	if stderr != "" {
		t.Errorf("unexpected warning after tampered cache fallback:\n%s", stderr)
	}
	pom, err := h.readPom()
	if err != nil {
		t.Fatalf("reading pom.xml: %v", err)
	}
	if !strings.Contains(pom, "maven-checkstyle-plugin") || strings.Contains(pom, "tampered-plugin") {
		t.Errorf("pom.xml did not receive the verified embedded snippet")
	}
}
