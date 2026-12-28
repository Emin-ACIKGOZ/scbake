// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

// TestUpdateNoOpAlwaysPersistsManifest pins the observed update contract at
// fd94173. Current limitation: even when every managed task is a
// no-op, update still persists the manifest via temp+rename. The manifest bytes
// remain unchanged, but its mtime is rewritten.
func TestUpdateNoOpAlwaysPersistsManifest(t *testing.T) {
	projectPath, overrideDir := setupUpdateProject(t, "alpha\nshared\nomega\n")
	manifestPath := filepath.Join(projectPath, "scbake.toml")
	freezeMtime(t, manifestPath)
	before := mustRead(t, manifestPath)

	out, err := runCLI("update", "--template-dir", overrideDir)
	if err != nil {
		t.Fatalf("update failed: %v\n%s", err, out)
	}
	if after := mustRead(t, manifestPath); after != before {
		t.Errorf("no-op update changed manifest bytes:\n%s\n---\n%s", before, after)
	}

	info, err := os.Stat(manifestPath)
	if err != nil {
		t.Fatalf("stat manifest: %v", err)
	}
	if info.ModTime().Equal(frozenTime) {
		t.Errorf("no-op update did not rewrite the manifest (mtime unchanged)")
	}
}
