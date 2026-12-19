// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templates

import (
	"reflect"
	"scbake/internal/types"
	"testing"
)

// TestBuiltInTemplateMetadata verifies every built-in template publishes a
// description and language-specific templates declare exactly the project
// languages they support.
func TestBuiltInTemplateMetadata(t *testing.T) {
	wantLanguages := map[string][]string{
		"go_linter":     {"go"},
		"maven_linter":  {"spring"},
		"svelte_linter": {"svelte"},
	}
	wantBinaries := map[string][]string{
		"git":           {"git"},
		"svelte_linter": {"npm"},
	}
	wantSetKeys := map[string][]string{
		"ci_github":  {"runner_os", "go_version", "node_version", "java_version", "java_distribution"},
		"compliance": {"license", "copyright_holder"},
		"makefile":   {"build_tool", "test_command"},
	}
	wantRequiredFlags := map[string][]string{
		"compliance": {"--license", "--copyright-holder"},
	}

	for _, name := range ListTemplates() {
		meta, err := GetMetadata(name)
		if err != nil {
			t.Fatalf("GetMetadata(%q): %v", name, err)
		}
		if meta.Description == "" {
			t.Errorf("template %q has no description", name)
		}
		if got := meta.SupportedLanguages; !reflect.DeepEqual(got, wantLanguages[name]) {
			t.Errorf("template %q supported languages = %v, want %v", name, got, wantLanguages[name])
		}
		if got := meta.RequiredBinaries; !reflect.DeepEqual(got, wantBinaries[name]) {
			t.Errorf("template %q required binaries = %v, want %v", name, got, wantBinaries[name])
		}
		if got := meta.RequiredFlags; !reflect.DeepEqual(got, wantRequiredFlags[name]) {
			t.Errorf("template %q required flags = %v, want %v", name, got, wantRequiredFlags[name])
		}
		if got := meta.SetKeys; !reflect.DeepEqual(got, wantSetKeys[name]) {
			t.Errorf("template %q set keys = %v, want %v", name, got, wantSetKeys[name])
		}
	}
}

type noMetadataHandler struct{}

func (noMetadataHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return nil, nil
}

// registerTestHandler registers h under name for the duration of the test and
// restores any previous entry during cleanup so registry state never leaks.
func registerTestHandler(t *testing.T, name string, h Handler) {
	t.Helper()

	handlersLock.Lock()
	previous, hadPrevious := handlers[name]
	handlers[name] = h
	handlersLock.Unlock()

	t.Cleanup(func() {
		handlersLock.Lock()
		defer handlersLock.Unlock()
		if hadPrevious {
			handlers[name] = previous
			return
		}
		delete(handlers, name)
	})
}

// TestGetMetadataUnknownAndCustomHandlers verifies unknown names fail while a
// registered handler without MetadataProvider yields zero metadata so custom
// templates stay listable without the optional interface.
func TestGetMetadataUnknownAndCustomHandlers(t *testing.T) {
	if _, err := GetMetadata("metadata-does-not-exist"); err == nil {
		t.Fatal("GetMetadata(unknown) = nil error, want error")
	}

	const name = "metadata-test-no-provider"
	t.Run("registered handler", func(t *testing.T) {
		registerTestHandler(t, name, noMetadataHandler{})
		meta, err := GetMetadata(name)
		if err != nil {
			t.Fatalf("GetMetadata(%q): %v", name, err)
		}
		if !reflect.DeepEqual(meta, types.TemplateMetadata{}) {
			t.Errorf("metadata for handler without MetadataProvider = %+v, want zero", meta)
		}
	})

	if _, err := GetMetadata(name); err == nil {
		t.Error("test handler registration leaked after cleanup")
	}
}

type predicateOverrideHandler struct {
	meta types.TemplateMetadata
}

func (predicateOverrideHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return nil, nil
}

func (h predicateOverrideHandler) TemplateMetadata() types.TemplateMetadata {
	return h.meta
}

func (predicateOverrideHandler) SupportsLanguage(language string) bool {
	return language == "go"
}

// TestSupportsLanguagePredicateOverridesMetadata proves the handler-level
// CompatibilityProvider predicate takes precedence over SupportedLanguages in
// metadata when the two disagree.
func TestSupportsLanguagePredicateOverridesMetadata(t *testing.T) {
	const name = "compat-test-predicate-override"
	registerTestHandler(t, name, predicateOverrideHandler{meta: types.TemplateMetadata{
		SupportedLanguages: []string{"svelte"},
	}})

	if ok, err := SupportsLanguage(name, "go"); err != nil || !ok {
		t.Errorf("SupportsLanguage(predicate override, go) = %v, %v; want true, nil", ok, err)
	}
	if ok, err := SupportsLanguage(name, "svelte"); err != nil || ok {
		t.Errorf("SupportsLanguage(predicate override, svelte) = %v, %v; want false, nil", ok, err)
	}
}

type metadataOnlyHandler struct {
	meta types.TemplateMetadata
}

func (metadataOnlyHandler) GetTasks(string, string, string) ([]types.Task, error) {
	return nil, nil
}

func (h metadataOnlyHandler) TemplateMetadata() types.TemplateMetadata {
	return h.meta
}

// TestSupportsLanguage verifies the compatibility predicate uses the handler
// predicate when present, derives compatibility from metadata otherwise, and
// treats handlers without either declaration as compatible.
func TestSupportsLanguage(t *testing.T) { //nolint:cyclop // table of predicate and metadata fallbacks
	cases := []struct {
		name     string
		language string
		want     bool
	}{
		{name: "svelte_linter", language: "svelte", want: true},
		{name: "svelte_linter", language: "go", want: false},
		{name: "svelte_linter", language: "", want: true},
		{name: "go_linter", language: "go", want: true},
		{name: "go_linter", language: "spring", want: false},
		{name: "maven_linter", language: "spring", want: true},
		{name: "maven_linter", language: "go", want: false},
		{name: "editorconfig", language: "go", want: true},
	}
	for _, tc := range cases {
		got, err := SupportsLanguage(tc.name, tc.language)
		if err != nil {
			t.Fatalf("SupportsLanguage(%q, %q): %v", tc.name, tc.language, err)
		}
		if got != tc.want {
			t.Errorf("SupportsLanguage(%q, %q) = %v, want %v", tc.name, tc.language, got, tc.want)
		}
	}

	if _, err := SupportsLanguage("language-does-not-exist", "go"); err == nil {
		t.Fatal("SupportsLanguage(unknown) = nil error, want error")
	}

	const noProviderName = "compat-test-no-provider"
	registerTestHandler(t, noProviderName, noMetadataHandler{})
	if ok, err := SupportsLanguage(noProviderName, "go"); err != nil || !ok {
		t.Errorf("SupportsLanguage(handler without providers, go) = %v, %v; want true, nil", ok, err)
	}

	const metadataOnlyName = "compat-test-metadata-only"
	registerTestHandler(t, metadataOnlyName, metadataOnlyHandler{meta: types.TemplateMetadata{
		SupportedLanguages: []string{"svelte"},
	}})
	if ok, err := SupportsLanguage(metadataOnlyName, "go"); err != nil || ok {
		t.Errorf("SupportsLanguage(metadata-only, go) = %v, %v; want false, nil", ok, err)
	}
	if ok, err := SupportsLanguage(metadataOnlyName, "svelte"); err != nil || !ok {
		t.Errorf("SupportsLanguage(metadata-only, svelte) = %v, %v; want true, nil", ok, err)
	}
}

func TestTemplateMetadataSupportsLanguage(t *testing.T) {
	universal := types.TemplateMetadata{}
	if !universal.SupportsLanguage("go") {
		t.Error("metadata without SupportedLanguages should allow any language")
	}

	svelte := types.TemplateMetadata{SupportedLanguages: []string{"svelte"}}
	if !svelte.SupportsLanguage("svelte") {
		t.Error("svelte metadata should support svelte")
	}
	if svelte.SupportsLanguage("go") {
		t.Error("svelte metadata should not support go")
	}
	if !svelte.SupportsLanguage("") {
		t.Error("empty language is unknown compatibility and should be allowed")
	}
}

// TestHasCompatibilityPredicate distinguishes built-in metadata-backed
// handlers from custom handlers that override compatibility with a predicate.
func TestHasCompatibilityPredicate(t *testing.T) {
	if has, err := HasCompatibilityPredicate("svelte_linter"); err != nil || has {
		t.Errorf("HasCompatibilityPredicate(svelte_linter) = %v, %v; want false, nil", has, err)
	}
	if _, err := HasCompatibilityPredicate("compat-missing-template"); err == nil {
		t.Fatal("HasCompatibilityPredicate(unknown) = nil error, want error")
	}

	const metadataName = "compat-test-has-predicate-metadata-only"
	registerTestHandler(t, metadataName, metadataOnlyHandler{})
	if has, err := HasCompatibilityPredicate(metadataName); err != nil || has {
		t.Errorf("HasCompatibilityPredicate(metadata-only) = %v, %v; want false, nil", has, err)
	}

	const overrideName = "compat-test-has-predicate-override"
	registerTestHandler(t, overrideName, predicateOverrideHandler{})
	if has, err := HasCompatibilityPredicate(overrideName); err != nil || !has {
		t.Errorf("HasCompatibilityPredicate(predicate override) = %v, %v; want true, nil", has, err)
	}
}
