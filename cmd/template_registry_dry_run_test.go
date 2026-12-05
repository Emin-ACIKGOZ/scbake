// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

// TestTemplateRegistryAdd_DryRunWritesNothing is a regression test for #254: a
// global --dry-run must not persist a registry, so a later list must not show it.
func TestTemplateRegistryAdd_DryRunWritesNothing(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	if err := executeCLI("template", "registry", "add", "dryreg", "https://example.com/x", "--dry-run"); err != nil {
		t.Fatalf("registry add --dry-run failed: %v", err)
	}

	resetFlags()
	stdout := captureStdout(t, func() {
		if err := executeCLI("template", "registry", "list"); err != nil {
			t.Fatalf("registry list failed: %v", err)
		}
	})
	if strings.Contains(stdout, "dryreg") {
		t.Errorf("registry add --dry-run wrote the config; registry list output:\n%s", stdout)
	}
}

// TestTemplateRegistryAdd_DryRunRejectsWhatAddRejects checks that a dry run
// reports the same validation error the real add would return.
func TestTemplateRegistryAdd_DryRunRejectsWhatAddRejects(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	if err := executeCLI("template", "registry", "add", "dupreg", "https://example.com/x"); err != nil {
		t.Fatalf("registry add failed: %v", err)
	}

	resetFlags()
	if err := executeCLI("template", "registry", "add", "dupreg", "https://example.com/y", "--dry-run"); err == nil {
		t.Error("registry add --dry-run accepted a duplicate name; real add rejects it")
	}

	resetFlags()
	if err := executeCLI("template", "registry", "add", "newreg", "https://example.com/z", "--subdirectory", "/abs", "--dry-run"); err == nil {
		t.Error("registry add --dry-run accepted an absolute subdirectory; real add rejects it")
	}
}
