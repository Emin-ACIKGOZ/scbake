// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"testing"
)

// templateTreeDigest computes the trusted tree digest for an expected
// extracted template layout from test-controlled files.
func templateTreeDigest(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		filePath := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(filePath), 0o750); err != nil {
			t.Fatalf("MkdirAll(%s): %v", name, err)
		}
		if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	digest, err := templateregistry.HashTemplateTree(dir)
	if err != nil {
		t.Fatalf("HashTemplateTree: %v", err)
	}
	return digest
}
