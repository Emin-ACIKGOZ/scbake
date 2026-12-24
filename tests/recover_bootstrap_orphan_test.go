// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRecoverIgnoresPreLockBootstrapOrphan pins current behavior at fd94173:
// a pre-lock `new` crash can leave
// a directory with an empty scbake.toml and no journal; recover reports no
// interrupted transaction and leaves the orphan directory and manifest intact
// (recover is blind to this residue). The exact pre-lock crash window remains unseamed.
func TestRecoverIgnoresPreLockBootstrapOrphan(t *testing.T) {
	work := t.TempDir()
	project := filepath.Join(work, "demo")
	if err := os.Mkdir(project, 0o750); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(project, "scbake.toml")
	if err := os.WriteFile(manifestPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runInDir(t, work, "recover", "demo")
	if err != nil {
		t.Fatalf("recover failed for pre-lock bootstrap orphan: %v\n%s", err, out)
	}
	if !strings.Contains(out, "No interrupted transaction found.") {
		t.Errorf("recover output = %q, want No interrupted transaction found.", out)
	}
	if info, err := os.Stat(project); err != nil || !info.IsDir() {
		t.Errorf("recover removed the bootstrap orphan directory: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Errorf("recover removed the bootstrap orphan manifest: %v", err)
	}
}
