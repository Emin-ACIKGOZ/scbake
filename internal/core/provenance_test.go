// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"scbake/internal/types"
	"scbake/internal/version"
	"scbake/pkg/lang"
	"strings"
	"testing"
)

func TestCheckUpdateProvenance(t *testing.T) {
	builtin := "builtin@" + version.Version
	legacy := &types.Manifest{
		Templates: []types.Template{{Name: "editorconfig", Path: "."}},
	}
	if err := checkUpdateProvenance(RunContext{}, legacy, "", ".", "", []string{"editorconfig"}); err != nil {
		t.Fatalf("legacy entry without source was rejected: %v", err)
	}

	matching := &types.Manifest{
		Templates: []types.Template{{Name: "editorconfig", Path: ".", Source: builtin}},
	}
	if err := checkUpdateProvenance(RunContext{}, matching, "", ".", "", []string{"editorconfig"}); err != nil {
		t.Fatalf("matching source was rejected: %v", err)
	}

	mismatched := &types.Manifest{
		Templates: []types.Template{{Name: "editorconfig", Path: ".", Source: "override:" + strings.Repeat("a", 64)}},
	}
	err := checkUpdateProvenance(RunContext{}, mismatched, "", ".", "", []string{"editorconfig"})
	if err == nil {
		t.Fatal("mismatched source was accepted")
	}
	for _, want := range []string{"editorconfig", "recorded source", "resolved source", "--reset-template-source"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
	if err := checkUpdateProvenance(
		RunContext{ResetTemplateSource: true}, mismatched, "", ".", "", []string{"editorconfig"}); err != nil {
		t.Fatalf("explicit reset rejected the source change: %v", err)
	}

	conflicting := &types.Manifest{
		Templates: []types.Template{
			{Name: "editorconfig", Path: ".", Source: builtin},
			{Name: "editorconfig", Path: ".", Source: "override:" + strings.Repeat("b", 64)},
		},
	}
	if err := checkUpdateProvenance(RunContext{}, conflicting, "", ".", "", []string{"editorconfig"}); err == nil {
		t.Fatal("conflicting duplicate sources were accepted")
	}
}

func TestCheckUpdateProvenanceLanguageLegacyAndConflict(t *testing.T) {
	legacy := &types.Manifest{
		Projects: []types.Project{{Name: "app", Path: ".", Language: "go"}},
	}
	if err := checkUpdateProvenance(RunContext{}, legacy, "", ".", "go", nil); err != nil {
		t.Fatalf("legacy language entry without source was rejected: %v", err)
	}
	builtin := "builtin@" + version.Version
	matching := &types.Manifest{
		Projects: []types.Project{{Name: "app", Path: ".", Language: "go", Source: builtin}},
	}
	if err := checkUpdateProvenance(RunContext{}, matching, "", ".", "go", nil); err != nil {
		t.Fatalf("matching language source was rejected: %v", err)
	}
	conflicting := &types.Manifest{
		Projects: []types.Project{
			{Name: "app", Path: ".", Language: "go", Source: builtin},
			{Name: "app", Path: ".", Language: "go", Source: "override:" + strings.Repeat("c", 64)},
		},
	}
	if err := checkUpdateProvenance(RunContext{}, conflicting, "", ".", "go", nil); err == nil {
		t.Fatal("conflicting duplicate language sources were accepted")
	}
}

func TestTemplateProvenanceOmitsNoTemplateLanguagePacks(t *testing.T) {
	for _, name := range []string{"svelte", "spring"} {
		t.Run(name, func(t *testing.T) {
			handler, err := lang.GetHandler(name)
			if err != nil {
				t.Fatalf("lang.GetHandler(%q): %v", name, err)
			}
			rc := RunContext{TargetPath: t.TempDir()}
			taskList, err := getLangTasks(handler, rc)
			if err != nil {
				t.Fatalf("getLangTasks(%q): %v", name, err)
			}
			source, err := templateProvenance(handler, taskList, name, rc, "")
			if err != nil {
				t.Fatalf("templateProvenance(%q): %v", name, err)
			}
			if source != "" {
				t.Errorf("source = %q, want empty for language pack with no overridable templates", source)
			}
		})
	}
}
