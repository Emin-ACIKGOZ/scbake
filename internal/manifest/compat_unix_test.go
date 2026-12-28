// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package manifest

import (
	"os"
	"path/filepath"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
)

// TestCompatSaveReplacesManifestMode pins current behavior at fd94173.
// Current limitation: Save creates a 0600 temp manifest and renames
// it over the existing path, replacing the prior 0644 mode with 0600.
func TestCompatSaveReplacesManifestMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, fileutil.ManifestFileName)
	if err := os.WriteFile(path, []byte("existing\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // pre-existing 0644 mode is needed to verify Save tightens it to 0600
		t.Fatal(err)
	}

	if err := Save(&types.Manifest{SbakeVersion: DefaultSbakeVersion}, root); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat saved manifest: %v", err)
	}
	if info.Mode().Perm() != fileutil.PrivateFilePerms {
		t.Errorf("manifest mode = %v, want %v", info.Mode().Perm(), fileutil.PrivateFilePerms)
	}
}

// TestCompatSaveReplacesInRootSymlink pins current behavior at fd94173.
// Current limitation: Save replaces an in-root symlink manifest
// with a regular file and leaves the symlink target bytes unchanged.
func TestCompatSaveReplacesInRootSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("target"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, fileutil.ManifestFileName)
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	if err := Save(&types.Manifest{SbakeVersion: DefaultSbakeVersion}, root); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat saved manifest: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("manifest path mode = %v, want regular file", info.Mode())
	}
	got, err := os.ReadFile(target) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("reading symlink target: %v", err)
	}
	if string(got) != "target" {
		t.Errorf("symlink target bytes = %q, want unchanged %q", got, "target")
	}
}
