// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/types"
	"strings"
	"testing"
)

// TestIssue138_ReadTemplateConfiguredRegistryOverride pins that a configured
// registry still overrides the embedded template.
func TestIssue138_ReadTemplateConfiguredRegistryOverride(t *testing.T) {
	cacheDir := t.TempDir()
	policy := pullIntoCache(t, cacheDir, "acme", "go-api", "testdata/simple.tpl", "from configured registry")

	content, src, err := ReadTemplateWithPolicies(testEmbedFS, "testdata/simple.tpl", "", cacheDir, "go-api", []templateregistry.RegistryPolicy{policy})
	if err != nil {
		t.Fatalf("ReadTemplateWithPolicies: %v", err)
	}
	if string(content) != "from configured registry" || src.Tier != SourceRegistry {
		t.Errorf("content = %q, src = %+v, want the configured registry override", content, src)
	}
}

// TestIssue138_ReadTemplateUnconfiguredRegistryFallsBackToEmbedded pins the
// fail-closed allowlist for nil, empty, and non-matching registry names.
func TestIssue138_ReadTemplateUnconfiguredRegistryFallsBackToEmbedded(t *testing.T) {
	cacheDir := t.TempDir()
	policy := pullIntoCache(t, cacheDir, "acme", "go-api", "testdata/simple.tpl", "from unconfigured registry")

	embedded, err := ReadTemplate(testEmbedFS, "testdata/simple.tpl", "", "", "", nil)
	if err != nil {
		t.Fatalf("reading embedded baseline: %v", err)
	}

	other := templateregistry.RegistryPolicy{Name: "other", URL: "https://other.example/v1", Pins: map[string]string{"go-api": policy.Pins["go-api"]}}
	for name, policies := range map[string][]templateregistry.RegistryPolicy{
		"nil":        nil,
		"empty":      {},
		"other name": {other},
	} {
		t.Run(name, func(t *testing.T) {
			content, _, err := ReadTemplateWithPolicies(testEmbedFS, "testdata/simple.tpl", "", cacheDir, "go-api", policies)
			if err != nil {
				t.Fatalf("ReadTemplateWithPolicies: %v", err)
			}
			if string(content) != string(embedded) {
				t.Errorf("content = %q, want the embedded fallback %q", content, embedded)
			}
		})
	}
}

// TestIssue138_ResolveTemplateSourceTiers covers all three tiers and the
// no-source case, including the labels used in dry-run output.
func TestIssue138_ResolveTemplateSourceTiers(t *testing.T) {
	cacheDir := t.TempDir()
	policy := pullIntoCache(t, cacheDir, "acme", "go-api", "testdata/simple.tpl", "from registry")

	overrideDir := t.TempDir()
	overridePath := filepath.Join(overrideDir, "testdata/simple.tpl")
	if err := os.MkdirAll(filepath.Dir(overridePath), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(overridePath, []byte("from override"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	other := templateregistry.RegistryPolicy{Name: "other", URL: "https://other.example/v1", Pins: map[string]string{"go-api": policy.Pins["go-api"]}}

	cases := []struct {
		name      string
		tplPath   string
		override  string
		policies  []templateregistry.RegistryPolicy
		wantTier  string
		wantName  string
		wantLabel string
	}{
		{
			name: "override wins", tplPath: "testdata/simple.tpl", override: overrideDir,
			policies: []templateregistry.RegistryPolicy{policy}, wantTier: SourceOverride, wantLabel: "template-dir",
		},
		{
			name: "configured registry", tplPath: "testdata/simple.tpl",
			policies: []templateregistry.RegistryPolicy{policy}, wantTier: SourceRegistry, wantName: "acme", wantLabel: "registry: acme",
		},
		{
			name: "unconfigured registry falls back", tplPath: "testdata/simple.tpl",
			policies: []templateregistry.RegistryPolicy{other}, wantTier: SourceEmbedded, wantLabel: "built-in",
		},
		{
			name: "nil policy falls back", tplPath: "testdata/simple.tpl",
			wantTier: SourceEmbedded, wantLabel: "built-in",
		},
		{
			name: "missing embedded path has no source", tplPath: "missing.tpl",
			wantTier: "", wantLabel: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := ResolveTemplateSourceWithPolicies(testEmbedFS, tc.tplPath, tc.override, cacheDir, "go-api", tc.policies)
			if src.Tier != tc.wantTier {
				t.Errorf("Tier = %q, want %q", src.Tier, tc.wantTier)
			}
			if src.Registry != tc.wantName {
				t.Errorf("Registry = %q, want %q", src.Registry, tc.wantName)
			}
			if src.Label() != tc.wantLabel {
				t.Errorf("Label() = %q, want %q", src.Label(), tc.wantLabel)
			}
		})
	}
}

// TestIssue138_DescriptionWithSource verifies dry-run disclosure without
// changing the plain description.
func TestIssue138_DescriptionWithSource(t *testing.T) {
	cacheDir := t.TempDir()
	policy := pullIntoCache(t, cacheDir, "acme", "go-api", "testdata/simple.tpl", "from registry")

	task := &CreateTemplateTask{
		TemplateFS:   testEmbedFS,
		TemplatePath: "testdata/simple.tpl",
		OutputPath:   "out.txt",
		Desc:         "Create simple file",
		TemplateName: "go-api",
	}

	if got := task.Description(); got != "Create simple file" {
		t.Errorf("Description() = %q, want the unchanged description", got)
	}

	registryDesc := task.DescriptionWithSource(types.TaskContext{RegistryCacheDir: cacheDir, RegistryPolicies: []templateregistry.RegistryPolicy{policy}})
	if registryDesc != "Create simple file [registry: acme]" {
		t.Errorf("configured registry description = %q, want %q", registryDesc, "Create simple file [registry: acme]")
	}

	builtinDesc := task.DescriptionWithSource(types.TaskContext{RegistryCacheDir: cacheDir})
	if builtinDesc != "Create simple file [built-in]" {
		t.Errorf("unconfigured description = %q, want %q", builtinDesc, "Create simple file [built-in]")
	}
	if strings.Contains(task.Description(), "[") {
		t.Errorf("Description() gained a source suffix: %q", task.Description())
	}
}
