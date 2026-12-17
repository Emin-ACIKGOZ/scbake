// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package templateregistry

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestAbsoluteConfigPathWindowsRootedWithoutVolume verifies drive-rooted paths
// without an explicit volume resolve against the current drive root instead of
// being joined to the current working directory.
func TestAbsoluteConfigPathWindowsRootedWithoutVolume(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	vol := filepath.VolumeName(cwd)
	if vol == "" {
		t.Skip("current directory has no volume")
	}
	for _, path := range []string{`\foo\registries.json`, `/foo/registries.json`} {
		got, err := absoluteConfigPath(path)
		if err != nil {
			t.Fatalf("absoluteConfigPath(%q): %v", path, err)
		}
		want := vol + path
		if got != want {
			t.Errorf("absoluteConfigPath(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestIssue256WindowsPermissionRenameDoesNotRewriteInPlace verifies Windows
// permission/sharing rename failures never take the POSIX in-place fallback,
// which would let concurrent readers observe an empty/truncated config file.
func TestIssue256WindowsPermissionRenameDoesNotRewriteInPlace(t *testing.T) {
	if allowPermissionInPlaceFallback() {
		t.Fatal("Windows enabled the POSIX permission in-place fallback")
	}
	cases := []struct {
		name string
		err  error
	}{
		{
			name: "access denied",
			err:  &os.LinkError{Op: "rename", Old: "tmp", New: "target", Err: windowsErrorAccessDenied},
		},
		{
			name: "sharing violation",
			err:  &os.LinkError{Op: "rename", Old: "tmp", New: "target", Err: windowsErrorSharingViolation},
		},
		{
			name: "lock violation",
			err:  &os.LinkError{Op: "rename", Old: "tmp", New: "target", Err: windowsErrorLockViolation},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "registries.json")
			original := []byte(`{"registries":[]}`)
			if err := os.WriteFile(configPath, original, 0o600); err != nil {
				t.Fatal(err)
			}
			originalReplace := replaceConfigFileFn
			t.Cleanup(func() { replaceConfigFileFn = originalReplace })
			replaceConfigFileFn = func(_, _ string) error { return tc.err }

			m := NewManagerWithPaths(configPath, "")
			if err := m.Add("alpha", "https://example.com/a", "", "", ""); err == nil {
				t.Fatal("Add succeeded despite injected rename failure")
			}
			data, err := readConfigFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != string(original) {
				t.Fatalf("Windows rename failure rewrote config in place: %s", data)
			}
			assertNoConfigResidue(t, dir)
		})
	}
}

// TestIssue256WindowsReplaceRetriesTransientErrors verifies transient Windows
// replacement errors are retried until the replacement succeeds.
func TestIssue256WindowsReplaceRetriesTransientErrors(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmp, err := os.CreateTemp(dir, "new-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.Write([]byte("new")); err != nil {
		_ = tmp.Close()
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(tmp.Name()) })

	originalRename := renameConfigFile
	t.Cleanup(func() { renameConfigFile = originalRename })
	transient := []syscall.Errno{
		windowsErrorAccessDenied,
		windowsErrorSharingViolation,
		windowsErrorUnableToRemoveReplaced,
	}
	attempts := 0
	renameConfigFile = func(oldPath, newPath string) error {
		attempts++
		if attempts <= len(transient) {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: transient[attempts-1]}
		}
		return originalRename(oldPath, newPath)
	}
	if err := replaceConfigFile(tmp.Name(), target); err != nil {
		t.Fatalf("replaceConfigFile did not retry transient failures: %v", err)
	}
	if attempts != len(transient)+1 {
		t.Errorf("rename attempts = %d, want %d", attempts, len(transient)+1)
	}
	data, err := os.ReadFile(target) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("target content = %q, want new", data)
	}
}

// openSharedReadHandle opens path for reading with FILE_SHARE_DELETE so a
// POSIX-semantics replacement may occur while the handle is held.
func openSharedReadHandle(t *testing.T, path string) *os.File {
	t.Helper()
	targetUTF16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(
		targetUTF16,
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("opening %s while held: %v", path, err)
	}
	return os.NewFile(uintptr(handle), path)
}

// writeTempReplacement writes content to a temp file in dir and returns its path.
func writeTempReplacement(t *testing.T, dir, content string) string {
	t.Helper()
	tmp, err := os.CreateTemp(dir, "new-*")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write([]byte(content)); err != nil {
		_ = tmp.Close()
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(tmpPath) })
	return tmpPath
}

// TestIssue256WindowsPOSIXRenameReplacesWhileReaderOpen verifies the Windows
// replacement path atomically replaces the config while a reader still holds
// the old file open with FILE_SHARE_DELETE. The held handle observes the old
// complete content and new opens observe the new complete content.
func TestIssue256WindowsPOSIXRenameReplacesWhileReaderOpen(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmpPath := writeTempReplacement(t, dir, "new")
	reader := openSharedReadHandle(t, target)
	defer func() { _ = reader.Close() }()

	if err := replaceConfigFile(tmpPath, target); err != nil {
		t.Fatalf("POSIX-semantics replace failed with an open reader handle: %v", err)
	}
	oldData, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(oldData) != "old" {
		t.Errorf("held reader observed %q, want old complete content", oldData)
	}
	newData, err := readConfigFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(newData) != "new" {
		t.Errorf("new reader observed %q, want new complete content", newData)
	}
}

// TestIssue256WindowsPOSIXRenameLongPath verifies extended-length config paths
// still replace atomically through the standard library path normalization.
func TestIssue256WindowsPOSIXRenameLongPath(t *testing.T) {
	deep := t.TempDir()
	for len(deep) < 280 {
		deep = filepath.Join(deep, "long-path-segment")
	}
	if err := os.MkdirAll(deep, 0o750); err != nil {
		t.Fatalf("creating long directory: %v", err)
	}
	target := filepath.Join(deep, "registries.json")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmpPath := writeTempReplacement(t, deep, "new")
	reader := openSharedReadHandle(t, target)
	defer func() { _ = reader.Close() }()

	if err := replaceConfigFile(tmpPath, target); err != nil {
		t.Fatalf("long-path POSIX-semantics replace failed: %v", err)
	}
	oldData, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(oldData) != "old" {
		t.Errorf("held reader observed %q, want old", oldData)
	}
	newData, err := readConfigFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(newData) != "new" {
		t.Errorf("new reader observed %q, want new", newData)
	}
}
