// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/testutil"
	"scbake/internal/types"
	"strings"
	"testing"
)

func issue41Task() *CreateTemplateTask {
	return &CreateTemplateTask{
		TemplateFS:   testEmbedFS,
		TemplatePath: "testdata/simple.tpl",
		OutputPath:   "Makefile",
		Desc:         "Create Makefile",
		TemplateName: "makefile",
		TaskPrio:     1400,
	}
}

func issue41Context(target, cacheDir string, policies []templateregistry.RegistryPolicy, dryRun bool) types.TaskContext {
	return types.TaskContext{
		TargetPath:       target,
		Manifest:         &types.Manifest{SbakeVersion: "v1.0.0", Projects: []types.Project{{Name: "demo", Path: "."}}},
		DryRun:           dryRun,
		RegistryCacheDir: cacheDir,
		RegistryPolicies: policies,
	}
}

// TestIssue41_RegistryBuildFileOverrideWarns covers the apply and dry-run
// validation paths: a registry override of a build-file template that differs
// from the embedded default must emit one actionable warning naming the
// registry, template, and output file.
func TestIssue41_RegistryBuildFileOverrideWarns(t *testing.T) {
	cacheDir := t.TempDir()
	policy := pullIntoCache(t, cacheDir, "acme", "makefile", "testdata/simple.tpl", "all:\n\t@echo registry\n")

	for _, dryRun := range []bool{true, false} {
		name := "apply"
		if dryRun {
			name = "dry-run"
		}
		t.Run(name, func(t *testing.T) {
			target := t.TempDir()
			task := issue41Task()
			tc := issue41Context(target, cacheDir, []templateregistry.RegistryPolicy{policy}, dryRun)

			var runErr error
			stderr := captureStderr(t, func() {
				if dryRun {
					runErr = task.Validate(tc)
				} else {
					runErr = task.Execute(tc)
				}
			})
			if runErr != nil {
				t.Fatalf("task failed: %v", runErr)
			}
			if strings.Count(stderr, "overrides build-file template") != 1 {
				t.Fatalf("warning count = %d, want 1:\n%s", strings.Count(stderr, "overrides build-file template"), stderr)
			}
			for _, want := range []string{"Warning:", "registry \"acme\"", "makefile", "testdata/simple.tpl", "Makefile", "review the generated file"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("warning missing %q:\n%s", want, stderr)
				}
			}
		})
	}
}

// TestIssue41_RegistryBuildFileOverrideNoSpuriousWarnings pins the negative
// cases: same content as embedded, non-build-file outputs, local overrides, and
// built-in fallback must stay quiet.
func TestIssue41_RegistryBuildFileOverrideNoSpuriousWarnings(t *testing.T) {
	embedded, err := ReadTemplate(testEmbedFS, "testdata/simple.tpl", "", "", "", nil)
	if err != nil {
		t.Fatalf("reading embedded fixture: %v", err)
	}

	cases := []struct {
		name  string
		setup func(t *testing.T) (cacheDir, overrideDir string, policies []templateregistry.RegistryPolicy, task *CreateTemplateTask)
	}{
		{
			name: "registry matches embedded content",
			setup: func(t *testing.T) (string, string, []templateregistry.RegistryPolicy, *CreateTemplateTask) {
				cacheDir := t.TempDir()
				policy := pullIntoCache(t, cacheDir, "acme", "makefile", "testdata/simple.tpl", string(embedded))
				return cacheDir, "", []templateregistry.RegistryPolicy{policy}, issue41Task()
			},
		},
		{
			name: "registry changes non-build output",
			setup: func(t *testing.T) (string, string, []templateregistry.RegistryPolicy, *CreateTemplateTask) {
				cacheDir := t.TempDir()
				policy := pullIntoCache(t, cacheDir, "acme", "editorconfig", "testdata/simple.tpl", "different content")
				task := issue41Task()
				task.OutputPath = ".editorconfig"
				task.TemplateName = "editorconfig"
				return cacheDir, "", []templateregistry.RegistryPolicy{policy}, task
			},
		},
		{
			name: "local override wins over registry",
			setup: func(t *testing.T) (string, string, []templateregistry.RegistryPolicy, *CreateTemplateTask) {
				cacheDir := t.TempDir()
				policy := pullIntoCache(t, cacheDir, "acme", "makefile", "testdata/simple.tpl", "registry content")
				overrideDir := t.TempDir()
				overridePath := filepath.Join(overrideDir, "testdata", "simple.tpl")
				if err := os.MkdirAll(filepath.Dir(overridePath), 0o750); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
				if err := os.WriteFile(overridePath, []byte("local content"), 0o600); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
				return cacheDir, overrideDir, []templateregistry.RegistryPolicy{policy}, issue41Task()
			},
		},
		{
			name: "built-in source",
			setup: func(_ *testing.T) (string, string, []templateregistry.RegistryPolicy, *CreateTemplateTask) {
				return "", "", nil, issue41Task()
			},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			target := t.TempDir()
			cacheDir, overrideDir, policies, task := tt.setup(t)
			tc := issue41Context(target, cacheDir, policies, true)
			tc.TemplateDir = overrideDir
			stderr := captureStderr(t, func() {
				if err := task.Validate(tc); err != nil {
					t.Fatalf("Validate: %v", err)
				}
			})
			if stderr != "" {
				t.Errorf("unexpected warning output:\n%s", stderr)
			}
		})
	}
}

// TestIssue41_BuildFileOverrideWarningClassification covers template-path and
// output-path classification, including custom handlers whose template path is
// unfamiliar but whose output is a build file.
func TestIssue41_BuildFileOverrideWarningClassification(t *testing.T) {
	src := TemplateSource{Tier: SourceRegistry, Registry: "acme"}
	content := []byte("override")
	buildOutputs := []string{
		"Makefile",
		".github/workflows/main.yml",
		".github/dependabot.yml",
		".devcontainer/Dockerfile",
		".devcontainer/devcontainer.json",
		"eslint.config.js",
		".golangci.yml",
		"pom.xml",
		"package.json",
		"Cargo.toml",
		"go.mod",
		"meson.build",
		"BUILD.bazel",
		"WORKSPACE",
		"Makefile.in",
		"Dockerfile.dev",
		"MODULE.bazel",
		"custom/../.github/workflows/ci.yaml",
	}
	for _, output := range buildOutputs {
		if got := RegistryBuildFileOverrideWarning("custom", testEmbedFS, "custom.tpl", output, src, content); got == "" {
			t.Errorf("expected warning for build output %q", output)
		}
	}
	for _, tplPath := range []string{"makefile.tpl", "main.yml.tpl", "Dockerfile.tpl", "pom_snippet.xml.tpl", "templates/dependabot.yml.tpl", "MODULE.bazel.tpl"} {
		if got := RegistryBuildFileOverrideWarning("custom", testEmbedFS, tplPath, "ignored", src, content); got == "" {
			t.Errorf("expected warning for build template %q", tplPath)
		}
	}
	for _, output := range []string{"README.md", ".editorconfig", "docs/CONTRIBUTING.md", ""} {
		if got := RegistryBuildFileOverrideWarning("custom", testEmbedFS, "testdata/simple.tpl", output, src, content); got != "" {
			t.Errorf("unexpected warning for non-build output %q: %s", output, got)
		}
	}
	localSrc := TemplateSource{Tier: SourceOverride}
	if got := RegistryBuildFileOverrideWarning("custom", testEmbedFS, "testdata/simple.tpl", "Makefile", localSrc, content); got != "" {
		t.Errorf("unexpected warning for local override: %s", got)
	}
}

// TestIssue41_BuildFileOverrideWarningSanitizesOutput ensures registry and
// path metadata cannot inject terminal control sequences into the warning.
func TestIssue41_BuildFileOverrideWarningSanitizesOutput(t *testing.T) {
	src := TemplateSource{Tier: SourceRegistry, Registry: "evil\nregistry\x1b[31m"}
	warning := RegistryBuildFileOverrideWarning("makefile", testEmbedFS, "testdata/simple.tpl", "Makefile", src, []byte("different"))
	if !strings.HasSuffix(warning, "\n") || strings.Count(warning, "\n") != 1 {
		t.Fatalf("warning should contain one trailing newline, got %q", warning)
	}
	if strings.Contains(warning, "\x1b") {
		t.Fatalf("warning leaked a raw escape byte: %q", warning)
	}
	if !strings.Contains(warning, `\n`) || !strings.Contains(warning, `\x1b`) {
		t.Errorf("warning did not escape control characters: %q", warning)
	}
}

// TestIssue41_CentralResolutionWarnsForCustomHandlers covers custom output
// names when a handler resolves a registry override directly instead of using
// CreateTemplateTask; the warning is emitted by template resolution itself.
func TestIssue41_CentralResolutionWarnsForCustomHandlers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tplPath  string
		wantPath string
	}{
		{name: "Cargo.toml", tplPath: "Cargo.toml.tpl", wantPath: "Cargo.toml"},
		{name: "Dockerfile.dev", tplPath: "Dockerfile.dev.tpl", wantPath: "Dockerfile.dev"},
		{name: "MODULE.bazel", tplPath: "MODULE.bazel.tpl", wantPath: "MODULE.bazel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			policy := pullIntoCache(t, cacheDir, "acme", "custom", tc.tplPath, "registry build override")
			var content []byte
			var err error
			stderr := captureStderr(t, func() {
				content, _, err = ReadTemplateWithPolicies(testEmbedFS, tc.tplPath, "", cacheDir, "custom", []templateregistry.RegistryPolicy{policy})
			})
			if err != nil {
				t.Fatalf("ReadTemplateWithPolicies: %v", err)
			}
			if string(content) != "registry build override" {
				t.Fatalf("content = %q", content)
			}
			if strings.Count(stderr, "overrides build-file template") != 1 {
				t.Fatalf("warning count = %d, want 1:\n%s", strings.Count(stderr, "overrides build-file template"), stderr)
			}
			if !strings.Contains(stderr, tc.wantPath) || !strings.Contains(stderr, "registry \"acme\"") {
				t.Errorf("warning missing custom output/registry:\n%s", stderr)
			}
		})
	}
}

// isolateIssue41UserDirs points every OS user config/cache lookup at a fresh
// temp directory (Linux XDG, macOS HOME, Windows AppData/LocalAppData).
func isolateIssue41UserDirs(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, env := range []struct{ key, value string }{
		{"HOME", home},
		{"USERPROFILE", home},
		{"XDG_CONFIG_HOME", filepath.Join(home, "config")},
		{"XDG_CACHE_HOME", filepath.Join(home, "cache")},
		{"AppData", filepath.Join(home, "AppData")},
		{"LocalAppData", filepath.Join(home, "LocalAppData")},
	} {
		t.Setenv(env.key, env.value)
	}
	return home
}

// TestIssue41_LegacyReadTemplateWithSourceUsesConfiguredPins proves the
// name-only ReadTemplate/ReadTemplateWithSource entry used by custom handlers
// still emits override warnings and verifies configured pins in the default
// user registry config.
func TestIssue41_LegacyReadTemplateWithSourceUsesConfiguredPins(t *testing.T) {
	isolateIssue41UserDirs(t)

	m, err := templateregistry.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	const content = "Cargo build override"
	pin := testTreeDigest(t, map[string]string{"Cargo.toml.tpl": content})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"Cargo.toml.tpl": content}))
	}))
	t.Cleanup(srv.Close)
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"custom": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	if err := m.Pull("acme", "custom"); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	var src TemplateSource
	var readErr error
	stderr := captureStderr(t, func() {
		_, src, readErr = ReadTemplateWithSource(testEmbedFS, "Cargo.toml.tpl", "", m.CacheDir(), "custom", []string{"acme"})
	})
	if readErr != nil {
		t.Fatalf("ReadTemplateWithSource: %v", readErr)
	}
	if src.Tier != SourceRegistry || src.Registry != "acme" {
		t.Fatalf("source = %+v, want registry acme", src)
	}
	if !strings.Contains(stderr, "Cargo.toml") || strings.Count(stderr, "overrides build-file template") != 1 {
		t.Errorf("legacy ReadTemplateWithSource warning missing/wrong:\n%s", stderr)
	}
}
