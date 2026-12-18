// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func loadRegistryManagerForDryRun(t *testing.T, configPath, cacheDir string) *Manager {
	t.Helper()
	m := NewManagerWithPaths(configPath, cacheDir)
	if err := m.load(); err != nil {
		t.Fatalf("loading registry config: %v", err)
	}
	return m
}

// TestIssue256DryRunLockPreflightParity verifies validation rejects the same
// sibling lock failures as a real mutation without creating a lock file or
// changing the config.
//
//nolint:cyclop // two lock-state fixtures with dry/real parity assertions
func TestIssue256DryRunLockPreflightParity(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permissions are required")
	}
	seed := []byte(`{"registries":[{"name":"acme","url":"https://example.invalid/acme"}]}`)

	t.Run("writable config in read-only directory", func(t *testing.T) {
		root := t.TempDir()
		configDir := filepath.Join(root, "scbake")
		if err := os.Mkdir(configDir, 0o750); err != nil {
			t.Fatal(err)
		}
		configPath := filepath.Join(configDir, "registries.json")
		if err := os.WriteFile(configPath, seed, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(configDir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(configDir, 0o750) }) //nolint:gosec // restore test fixture permissions

		m := loadRegistryManagerForDryRun(t, configPath, "")
		for name, op := range map[string]func() error{
			"validate add":    func() error { return m.ValidateAdd("beta", "") },
			"validate remove": func() error { return m.ValidateRemove("acme") },
			"real add":        func() error { return m.Add("beta", "https://example.invalid/beta", "", "", "") },
			"real remove":     func() error { return m.Remove("acme") },
		} {
			err := op()
			if err == nil {
				t.Errorf("%s succeeded despite unwritable lock directory", name)
				continue
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Errorf("%s error = %v, want permission denial", name, err)
			}
		}
		data, err := readConfigFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(seed) {
			t.Fatalf("config changed after rejected operations: %s", data)
		}
		if _, statErr := os.Lstat(configPath + ".lock"); !os.IsNotExist(statErr) {
			t.Errorf("dry run or failed mutation left a lock file: %v", statErr)
		}
	})

	t.Run("symlinked lock path", func(t *testing.T) {
		root := t.TempDir()
		configDir := filepath.Join(root, "scbake")
		if err := os.Mkdir(configDir, 0o750); err != nil {
			t.Fatal(err)
		}
		configPath := filepath.Join(configDir, "registries.json")
		if err := os.WriteFile(configPath, seed, 0o600); err != nil {
			t.Fatal(err)
		}
		lockTarget := filepath.Join(configDir, "lock-target")
		targetData := []byte("lock target")
		if err := os.WriteFile(lockTarget, targetData, 0o600); err != nil {
			t.Fatal(err)
		}
		lockPath := configPath + ".lock"
		if err := os.Symlink(lockTarget, lockPath); err != nil {
			t.Skipf("symlink creation unavailable: %v", err)
		}

		m := loadRegistryManagerForDryRun(t, configPath, "")
		for name, op := range map[string]func() error{
			"validate add":    func() error { return m.ValidateAdd("beta", "") },
			"validate remove": func() error { return m.ValidateRemove("acme") },
			"real add":        func() error { return m.Add("beta", "https://example.invalid/beta", "", "", "") },
			"real remove":     func() error { return m.Remove("acme") },
		} {
			err := op()
			if err == nil {
				t.Errorf("%s succeeded with a symlinked lock path", name)
				continue
			}
			if !strings.Contains(err.Error(), "symbolic link") {
				t.Errorf("%s error = %v, want symlink rejection", name, err)
			}
		}
		data, err := readConfigFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(seed) {
			t.Fatalf("config changed after rejected operations: %s", data)
		}
		targetAfter, err := os.ReadFile(lockTarget) //nolint:gosec // test-controlled lock target
		if err != nil {
			t.Fatal(err)
		}
		if string(targetAfter) != string(targetData) {
			t.Fatalf("lock symlink target changed: %q", targetAfter)
		}
		info, err := os.Lstat(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatal("lock symlink was replaced")
		}
	})
}

// TestIssue256DryRunParentKernelOrderUnwritableResolvedParent verifies dry-run
// validation follows symlink/.. in kernel order and rejects a missing parent
// whose resolved ancestor is unwritable.
//
//nolint:cyclop // fixture setup, dry/real failure checks, and stray-dir assertions
func TestIssue256DryRunParentKernelOrderUnwritableResolvedParent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permissions are required")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	subDir := filepath.Join(realDir, "sub")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := os.Chmod(realDir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(realDir, 0o750) }) //nolint:gosec // restore test fixture permissions
	sep := string(filepath.Separator)
	configPath := root + sep + "alias" + sep + ".." + sep + "newdir" + sep + "registries.json"

	m := NewManagerWithPaths(configPath, "")
	validateErr := m.ValidateAdd("alpha", "")
	if validateErr == nil {
		t.Fatal("ValidateAdd accepted a config parent in an unwritable resolved ancestor")
	}
	if !strings.Contains(validateErr.Error(), "creating config dir") {
		t.Errorf("ValidateAdd error = %v, want creating config dir context", validateErr)
	}
	realErr := m.Add("alpha", "https://example.invalid/alpha", "", "", "")
	if realErr == nil {
		t.Fatal("Add succeeded in an unwritable resolved ancestor")
	}
	if !strings.Contains(realErr.Error(), "creating config dir") {
		t.Errorf("Add error = %v, want creating config dir context", realErr)
	}
	if _, statErr := os.Lstat(filepath.Join(root, "newdir")); !os.IsNotExist(statErr) {
		t.Errorf("stray lexical newdir was created: %v", statErr)
	}
	if _, statErr := os.Lstat(filepath.Join(realDir, "newdir")); !os.IsNotExist(statErr) {
		t.Errorf("resolved newdir exists after failed creation: %v", statErr)
	}
}

// TestIssue256DryRunParentKernelOrderWritableResolvedParent verifies dry-run
// validation accepts a missing parent whose kernel-resolved ancestor is
// writable even when the lexical ancestor is read-only.
//
//nolint:cyclop // fixture setup, dry/real success checks, and path assertions
func TestIssue256DryRunParentKernelOrderWritableResolvedParent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permissions are required")
	}
	root := t.TempDir()
	readOnly := filepath.Join(root, "ro")
	writable := filepath.Join(root, "writable")
	subDir := filepath.Join(writable, "sub")
	if err := os.MkdirAll(subDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(readOnly, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(readOnly, "alias")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := os.Chmod(readOnly, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o750) }) //nolint:gosec // restore test fixture permissions
	sep := string(filepath.Separator)
	configPath := root + sep + "ro" + sep + "alias" + sep + ".." + sep + "newdir" + sep + "registries.json"

	m := NewManagerWithPaths(configPath, "")
	if err := m.ValidateAdd("alpha", ""); err != nil {
		t.Fatalf("ValidateAdd rejected a writable kernel-resolved parent: %v", err)
	}
	if err := m.Add("alpha", "https://example.invalid/alpha", "", "", ""); err != nil {
		t.Fatalf("Add failed for writable kernel-resolved parent: %v", err)
	}
	resolvedConfig := filepath.Join(writable, "newdir", "registries.json")
	data, err := readConfigFile(resolvedConfig)
	if err != nil {
		t.Fatalf("resolved config was not created: %v", err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("resolved config missing alpha: %s", data)
	}
	if _, statErr := os.Lstat(filepath.Join(readOnly, "newdir")); !os.IsNotExist(statErr) {
		t.Errorf("stray lexical directory was created under read-only alias parent: %v", statErr)
	}
}
