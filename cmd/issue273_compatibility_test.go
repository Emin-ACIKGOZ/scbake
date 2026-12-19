// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

// TestValidateTemplateCompatibilityNewSelection verifies `new` rejects an
// incompatible language/template pairing and turns --force into a warning.
func TestValidateTemplateCompatibilityNewSelection(t *testing.T) {
	resetNewFlags()
	t.Cleanup(resetNewFlags)

	newLangFlag = "go"
	newWithFlag = []string{"svelte_linter"}

	if err := validateTemplateCompatibility(); err == nil {
		t.Fatal("go project with svelte_linter = nil, want incompatibility error")
	} else {
		for _, want := range []string{"svelte_linter", "go", "svelte", "--force"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
		}
	}

	force = true
	var err error
	stderr := captureStderr(t, func() {
		err = validateTemplateCompatibility()
	})
	if err != nil {
		t.Fatalf("forced compatibility check = %v, want nil", err)
	}
	for _, want := range []string{"Warning", "svelte_linter", "--force"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("forced warning stderr = %q, want it to contain %q", stderr, want)
		}
	}

	newLangFlag = "svelte"
	force = false
	if err := validateTemplateCompatibility(); err != nil {
		t.Fatalf("compatible selection = %v, want nil", err)
	}
}
