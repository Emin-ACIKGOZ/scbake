// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLoad_PermissionDeniedIsNotCorruptDecode(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: file permissions are not enforced")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "scbake.toml")
	writeManifestFile(t, dir, "scbake_version = \"v0.3.0\"\n")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod manifest: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	_, _, err := Load(dir)
	if err == nil {
		t.Fatal("Load() read a permission-denied manifest")
	}
	text := err.Error()
	if !strings.Contains(strings.ToLower(text), "permission denied") {
		t.Errorf("permission error %q missing accurate cause", text)
	}
	requireNoCorruptGuidance(t, text)
}

func TestLoad_FIFOIsNotCorruptDecode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "scbake.toml")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo manifest: %v", err)
	}

	_, _, err := Load(dir)
	if err == nil {
		t.Fatal("Load() accepted a FIFO manifest")
	}
	text := err.Error()
	if !strings.Contains(text, "not a regular file") {
		t.Errorf("FIFO error %q missing accurate cause", text)
	}
	requireNoCorruptGuidance(t, text)
}
