// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
)

// TestCompatSaveDoesNotValidateSchemaVersion pins current behavior at fd94173.
// Current behavior: Save validates UTF-8 and sources only
// and does not validate the schema version, so it accepts and writes v0.4.0
// even though Load rejects it. Existing Load rejection tests remain separate.
func TestCompatSaveDoesNotValidateSchemaVersion(t *testing.T) {
	root := t.TempDir()
	if err := Save(&types.Manifest{SbakeVersion: "v0.4.0"}, root); err != nil {
		t.Fatalf("Save() rejected unlisted schema version: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, fileutil.ManifestFileName)) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("reading saved manifest: %v", err)
	}
	if !strings.Contains(string(data), `scbake_version = "v0.4.0"`) {
		t.Errorf("saved manifest = %q, want literal v0.4.0 preserved", data)
	}
}

// TestCompatSaveMissingManifestNotConflict pins current behavior at fd94173.
// Current limitation: Save's in-process conflict check misses a
// manifest deleted after Load, so Save returns nil and recreates it.
func TestCompatSaveMissingManifestNotConflict(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, fileutil.ManifestFileName)
	writeManifestFile(t, root, "scbake_version = \"v0.3.0\"\n\n[metadata]\nlicense = \"INITIAL\"\n")

	m, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load() before deletion failed: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("removing manifest after Load: %v", err)
	}
	if err := Save(m, root); err != nil {
		t.Fatalf("Save() after manifest deletion returned error: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("Save() after deletion did not recreate manifest: %v", err)
	}
}

// TestCompatSaveSameMtimeChangeNotConflict pins current behavior at fd94173.
// Current limitation: a same-mtime external content replacement
// is undetected; Save returns nil and overwrites it with its own content.
func TestCompatSaveSameMtimeChangeNotConflict(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, fileutil.ManifestFileName)
	writeManifestFile(t, root, "scbake_version = \"v0.3.0\"\n\n[metadata]\nlicense = \"INITIAL\"\n")

	fixedTime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}
	m, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load() with fixed mtime failed: %v", err)
	}

	if err := os.WriteFile(path, []byte("scbake_version = \"v0.3.0\"\n\n[metadata]\nlicense = \"EXTERNAL\"\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("external replacement write: %v", err)
	}
	if err := os.Chtimes(path, fixedTime, fixedTime); err != nil {
		t.Fatalf("restoring same mtime: %v", err)
	}

	m.Metadata = map[string]string{"license": "OURS"}
	if err := Save(m, root); err != nil {
		t.Fatalf("Save() after same-mtime external change returned error: %v", err)
	}
	got, err := os.ReadFile(path) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("reading saved manifest: %v", err)
	}
	if !strings.Contains(string(got), `license = "OURS"`) {
		t.Errorf("saved manifest = %q, want own content", got)
	}
}
