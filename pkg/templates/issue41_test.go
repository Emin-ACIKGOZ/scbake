// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templates_test

import (
	"embed"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/testutil"
	"scbake/internal/types"
	"scbake/pkg/tasks"
	"scbake/pkg/templates"
	"strings"
	"testing"
)

type issue41CustomTask struct{}

func (issue41CustomTask) Description() string              { return "custom task" }
func (issue41CustomTask) Priority() int                    { return 1000 }
func (issue41CustomTask) Validate(types.TaskContext) error { return nil }
func (issue41CustomTask) Execute(types.TaskContext) error  { return nil }

type issue41CustomHandler struct {
	tplFS embed.FS
	src   tasks.TemplateSource
}

func (h *issue41CustomHandler) GetTasks(_, _, _ string) ([]types.Task, error) {
	return nil, nil
}

func (h *issue41CustomHandler) GetTasksWithRegistryPolicies(
	_, templateDir, cacheDir string, policies []templateregistry.RegistryPolicy,
) ([]types.Task, error) {
	content, src, err := tasks.ReadTemplateWithPolicies(
		h.tplFS, "Cargo.toml.tpl", templateDir, cacheDir, "issue41_custom", policies)
	if err != nil {
		return nil, err
	}
	if string(content) != "[package]\nname = \"registry\"\n" {
		return nil, os.ErrInvalid
	}
	h.src = src
	return []types.Task{issue41CustomTask{}}, nil
}

// TestIssue41CustomHandlerRegisteredWarns verifies a handler registered with
// templates.Register that reads a template directly (without CreateTemplateTask)
// receives trusted policies and gets the central build-file override warning
// for a non-built-in output such as Cargo.toml.
//
//nolint:cyclop // end-to-end custom handler registration/warning assertion
func TestIssue41CustomHandlerRegisteredWarns(t *testing.T) {
	const content = "[package]\nname = \"registry\"\n"
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture")
	if err := os.MkdirAll(fixture, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "Cargo.toml.tpl"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	pin, err := templateregistry.HashTemplateTree(fixture)
	if err != nil {
		t.Fatalf("HashTemplateTree: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"Cargo.toml.tpl": content}))
	}))
	t.Cleanup(srv.Close)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	m := templateregistry.NewManagerWithPaths(filepath.Join(t.TempDir(), "registries.json"), cacheDir)
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"issue41_custom": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	if err := m.Pull("acme", "issue41_custom"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	policy := templateregistry.NewRegistryPolicy(*m.Get("acme"))

	handler := &issue41CustomHandler{}
	templates.Register("issue41_custom", handler)
	registered, err := templates.GetHandler("issue41_custom")
	if err != nil {
		t.Fatalf("GetHandler: %v", err)
	}
	policyHandler, ok := registered.(types.RegistryPolicyHandler)
	if !ok {
		t.Fatalf("registered handler does not implement RegistryPolicyHandler: %T", registered)
	}

	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stderr
	os.Stderr = writeEnd
	defer func() {
		os.Stderr = original
		_ = readEnd.Close()
	}()
	taskList, callErr := policyHandler.GetTasksWithRegistryPolicies(".", "", cacheDir, []templateregistry.RegistryPolicy{policy})
	_ = writeEnd.Close()
	os.Stderr = original
	stderrBytes, readErr := io.ReadAll(readEnd)
	if readErr != nil {
		t.Fatalf("reading stderr: %v", readErr)
	}
	stderr := string(stderrBytes)
	if callErr != nil {
		t.Fatalf("GetTasksWithRegistryPolicies: %v", callErr)
	}
	if len(taskList) != 1 {
		t.Fatalf("task count = %d, want 1", len(taskList))
	}
	if handler.src.Tier != tasks.SourceRegistry || handler.src.Registry != "acme" {
		t.Fatalf("source = %+v, want registry acme", handler.src)
	}
	if strings.Count(stderr, "overrides build-file template") != 1 || !strings.Contains(stderr, "Cargo.toml") {
		t.Fatalf("central warning missing or wrong for custom handler:\n%s", stderr)
	}
}

type issue41SnippetHandler struct {
	tplFS embed.FS
	src   tasks.TemplateSource
}

func (*issue41SnippetHandler) GetTasks(_, _, _ string) ([]types.Task, error) { return nil, nil }

func (h *issue41SnippetHandler) GetTasksWithRegistryPolicies(
	_, templateDir, cacheDir string, policies []templateregistry.RegistryPolicy,
) ([]types.Task, error) {
	content, src, err := tasks.ReadTemplateWithPoliciesOutput(
		h.tplFS, "snippet.tpl", templateDir, cacheDir, "issue41_snippet", "Makefile", policies)
	if err != nil {
		return nil, err
	}
	if string(content) != "all:\n\t@echo custom\n" {
		return nil, os.ErrInvalid
	}
	h.src = src
	return []types.Task{issue41CustomTask{}}, nil
}

// TestIssue41CustomSnippetOutputPathWarns verifies a custom handler whose
// template filename (snippet.tpl) differs from its build output (Makefile)
// gets the warning when it supplies the actual output path via
// ReadTemplateWithPoliciesOutput.
//
//nolint:cyclop // custom handler wiring and warning assertion
func TestIssue41CustomSnippetOutputPathWarns(t *testing.T) {
	const content = "all:\n\t@echo custom\n"
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture")
	if err := os.MkdirAll(fixture, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "snippet.tpl"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	pin, err := templateregistry.HashTemplateTree(fixture)
	if err != nil {
		t.Fatalf("HashTemplateTree: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"snippet.tpl": content}))
	}))
	t.Cleanup(srv.Close)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	m := templateregistry.NewManagerWithPaths(filepath.Join(t.TempDir(), "registries.json"), cacheDir)
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"issue41_snippet": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	if err := m.Pull("acme", "issue41_snippet"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	policy := templateregistry.NewRegistryPolicy(*m.Get("acme"))

	handler := &issue41SnippetHandler{}
	templates.Register("issue41_snippet", handler)
	registered, err := templates.GetHandler("issue41_snippet")
	if err != nil {
		t.Fatalf("GetHandler: %v", err)
	}
	policyHandler, ok := registered.(types.RegistryPolicyHandler)
	if !ok {
		t.Fatalf("registered handler does not implement RegistryPolicyHandler: %T", registered)
	}
	var taskList []types.Task
	var callErr error
	stderr := issue41CaptureStderr(t, func() {
		taskList, callErr = policyHandler.GetTasksWithRegistryPolicies(".", "", cacheDir, []templateregistry.RegistryPolicy{policy})
	})
	if callErr != nil {
		t.Fatalf("GetTasksWithRegistryPolicies: %v", callErr)
	}
	if len(taskList) != 1 {
		t.Fatalf("task count = %d, want 1", len(taskList))
	}
	if handler.src.Tier != tasks.SourceRegistry || handler.src.Registry != "acme" {
		t.Fatalf("source = %+v, want registry acme", handler.src)
	}
	if strings.Count(stderr, "overrides build-file template") != 1 {
		t.Fatalf("warning count = %d, want 1:\n%s", strings.Count(stderr, "overrides build-file template"), stderr)
	}
	for _, want := range []string{"snippet.tpl", "Makefile", `registry "acme"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("warning missing %q:\n%s", want, stderr)
		}
	}
}

func issue41CaptureStderr(t *testing.T, fn func()) string {
	t.Helper()
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stderr
	os.Stderr = writeEnd
	defer func() {
		os.Stderr = original
		_ = readEnd.Close()
	}()
	fn()
	_ = writeEnd.Close()
	os.Stderr = original
	out, err := io.ReadAll(readEnd)
	if err != nil {
		t.Fatalf("reading stderr: %v", err)
	}
	return string(out)
}
