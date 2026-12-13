// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// registryConfigBytes returns the raw registries.json under the isolated XDG
// config dir, or nil if it does not exist.
func registryConfigBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "scbake", "registries.json")) //nolint:gosec // test-controlled path
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading registries.json: %v", err)
	}
	return data
}

// TestTemplateRegistryAdd_DryRunWritesNothing is a regression test for #254: a
// global --dry-run must not persist a registry. It seeds a real registry, then
// checks the config bytes are identical after a dry-run add.
func TestTemplateRegistryAdd_DryRunWritesNothing(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	if err := executeCLI("template", "registry", "add", "seedreg", "https://example.com/seed"); err != nil {
		t.Fatalf("seed registry add failed: %v", err)
	}
	before := registryConfigBytes(t)

	resetFlags()
	stdout := captureStdout(t, func() {
		if err := executeCLI("template", "registry", "add", "dryreg", "https://example.com/x",
			"--version", "v1", "--subdirectory", "templates", "--dry-run"); err != nil {
			t.Fatalf("registry add --dry-run failed: %v", err)
		}
	})
	for _, want := range []string{"dryreg", "[version: v1]", "[subdir: templates]", "no changes written"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("dry-run preview missing %q; output:\n%s", want, stdout)
		}
	}

	after := registryConfigBytes(t)
	if string(before) != string(after) {
		t.Errorf("registry add --dry-run changed registries.json\nbefore:\n%s\nafter:\n%s", before, after)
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
