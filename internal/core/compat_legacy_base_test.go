// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"os"
	"path/filepath"
	"testing"

	"scbake/internal/drift"
	"scbake/internal/manifest"
	"scbake/internal/util/fileutil"
)

// TestCompatFixtureLegacyBaseTreeNotRead pins fixture behavior at
// fd94173 (observed current behavior): Load and drift resolve the
// committed base at .scbake-base and ignore a legacy .scbake/base tree, so the
// missing committed base is reported as BaseMissing.
func TestCompatFixtureLegacyBaseTreeNotRead(t *testing.T) { //nolint:cyclop // assertion-heavy compatibility characterization test
	root := t.TempDir()
	fixture, err := os.ReadFile(filepath.Join("..", "..", "testdata", "compat", "legacy-base.toml")) // #nosec G304 -- fixed repository fixture path
	if err != nil {
		t.Fatalf("reading legacy-base.toml fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, fileutil.ManifestFileName), fixture, fileutil.PrivateFilePerms); err != nil { //nolint:gosec // root is t.TempDir()
		t.Fatalf("copying legacy-base.toml fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte("all:\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing working Makefile: %v", err)
	}
	legacyBase := filepath.Join(root, fileutil.InternalDir, fileutil.BaseDir, "Makefile")
	if err := os.MkdirAll(filepath.Dir(legacyBase), fileutil.DirPerms); err != nil {
		t.Fatalf("creating legacy base tree: %v", err)
	}
	if err := os.WriteFile(legacyBase, []byte("legacy base\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing legacy base file: %v", err)
	}

	m, rootPath, err := manifest.Load(root)
	if err != nil {
		t.Fatalf("Load() of legacy-base.toml fixture failed: %v", err)
	}
	if rootPath != root {
		t.Errorf("Load() root = %q, want %q", rootPath, root)
	}
	findings, err := drift.Detect(m, root)
	if err != nil {
		t.Fatalf("drift.Detect() failed: %v", err)
	}
	if len(findings) != 1 || findings[0].Kind != drift.BaseMissing ||
		findings[0].Path != "Makefile" || findings[0].BasePath != ".scbake-base/Makefile" {
		t.Fatalf("findings = %+v, want exactly one BaseMissing for Makefile at .scbake-base/Makefile", findings)
	}
}
