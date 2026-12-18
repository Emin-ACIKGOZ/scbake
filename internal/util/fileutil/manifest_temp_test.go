// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"os"
	"path/filepath"
	"testing"
)

// TestManifestTempNames verifies matching and owner parsing for current and
// legacy manifest temp names.
func TestManifestTempNames(t *testing.T) {
	tests := []struct {
		name      string
		isTemp    bool
		wantPID   int
		wantStart string
		wantOwner bool
	}{
		{"scbake.toml.123-456-789.tmp", true, 123, "456", true},
		{"scbake.toml.123--789.tmp", true, 123, "", true},
		{"scbake.toml.123-456.tmp", true, 0, "", false},
		{"scbake.toml.123.tmp", true, 0, "", false},
		{"scbake.toml.tmp", false, 0, "", false},
		{"scbake.toml..tmp", false, 0, "", false},
		{"scbake.toml.123-abc-789.tmp", true, 0, "", false},
		{"scbake.toml.123-456-.tmp", true, 0, "", false},
		{"other.toml.123-456-789.tmp", false, 0, "", false},
	}
	for _, tt := range tests {
		if got := IsManifestTempName(tt.name); got != tt.isTemp {
			t.Errorf("IsManifestTempName(%q) = %v, want %v", tt.name, got, tt.isTemp)
		}
		pid, start, ok := ManifestTempOwner(tt.name)
		if pid != tt.wantPID || start != tt.wantStart || ok != tt.wantOwner {
			t.Errorf("ManifestTempOwner(%q) = (%d, %q, %v), want (%d, %q, %v)",
				tt.name, pid, start, ok, tt.wantPID, tt.wantStart, tt.wantOwner)
		}
	}
}

// TestManifestTempNamePatternCreatesOwnedName verifies a file created with the
// owner pattern is recognized and carries the current PID.
func TestManifestTempNamePatternCreatesOwnedName(t *testing.T) {
	dir := t.TempDir()
	f, err := os.CreateTemp(dir, ManifestTempNamePattern(os.Getpid(), "4242"))
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	name := filepath.Base(f.Name())
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	pid, start, ok := ManifestTempOwner(name)
	if !ok || pid != os.Getpid() || start != "4242" {
		t.Errorf("ManifestTempOwner(%q) = (%d, %q, %v), want (%d, %q, true)",
			name, pid, start, ok, os.Getpid(), "4242")
	}
}
