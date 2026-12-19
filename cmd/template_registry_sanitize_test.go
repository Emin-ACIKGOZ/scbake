// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

func TestRegistryListSanitizesStoredVersion(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	configPath := registryConfigPath(t)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o750); err != nil {
		t.Fatalf("creating config dir: %v", err)
	}
	body := `{"registries":[{"name":"bad\u009b\u202ename","url":"https://example.invalid","version":"v1\u009b31mred","subdirectory":"sub\u009b"}]}`
	if err := os.WriteFile(configPath, []byte(body), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = executeCLI("template", "registry", "list")
	})
	if runErr != nil {
		t.Fatalf("registry list failed: %v", runErr)
	}
	if strings.ContainsRune(out, '\u009b') || strings.ContainsRune(out, '\u202e') {
		t.Fatalf("registry list emitted raw control or format character: %q", out)
	}
	if !strings.Contains(out, `bad\x9b\u202ename`) {
		t.Errorf("registry list did not escape name: %q", out)
	}
	if !strings.Contains(out, `version=v1\x9b31mred`) {
		t.Errorf("registry list did not escape version: %q", out)
	}
	if !strings.Contains(out, `subdir=sub\x9b`) {
		t.Errorf("registry list did not escape subdirectory: %q", out)
	}
}

func TestRegistryAddRejectsUnsafeVersion(t *testing.T) {
	for _, extra := range [][]string{{}, {"--dry-run"}} {
		resetFlags()
		t.Cleanup(resetFlags)
		isolateXDGDirs(t)
		args := append([]string{"template", "registry", "add", "acme", "https://example.invalid", "--version", "v1\u009b31m"}, extra...)
		if err := executeCLI(args...); err == nil {
			t.Fatalf("registry add %v succeeded with unsafe version", extra)
		}
		if _, err := os.Stat(registryConfigPath(t)); !os.IsNotExist(err) {
			t.Errorf("rejected registry add wrote config (stat err: %v)", err)
		}
	}
}
