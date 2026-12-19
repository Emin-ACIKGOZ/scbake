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
