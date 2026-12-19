// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package drift

import (
	"os"
	"path/filepath"
	"testing"

	"scbake/internal/types"
)

// TestDetectLegacyProbePermissionErrorStillSkips preserves the narrow legacy
// behavior: non-cap read errors (here EACCES) continue to be skipped, while the
// cap error propagation added for #265 fails closed.
func TestDetectLegacyProbePermissionErrorStillSkips(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}
	root := t.TempDir()
	path := filepath.Join(root, "svc", "a.txt")
	mustWrite(t, path, []byte("legacy\n"))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	m := &types.Manifest{
		Projects:     []types.Project{{Path: "svc"}},
		ManagedFiles: map[string]string{"a.txt": hashOf([]byte("legacy\n"))},
	}
	findings, err := Detect(m, root)
	if err != nil {
		t.Fatalf("legacy permission probe returned error: %v", err)
	}
	sawMissing := false
	for _, f := range findings {
		if f.Path == "a.txt" && f.Kind == Missing {
			sawMissing = true
		}
	}
	if !sawMissing {
		t.Fatalf("legacy permission probe findings = %+v, want Missing skip", findings)
	}
}
