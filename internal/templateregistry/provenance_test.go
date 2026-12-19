// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateVersionContract(t *testing.T) {
	for _, version := range []string{"", "v1", "1.2.0", "rel/1:beta", "with spaces", "v1+meta"} {
		if err := ValidateVersion(version); err != nil {
			t.Errorf("ValidateVersion(%q) = %v, want nil", version, err)
		}
	}
	invalid := []string{
		"bad\nline",
		"bad\rline",
		"bad\x01control",
		"bad\x7fdel",
		"bad\u009b31m",
		"bad\u202e",
		"bad\u2066",
		"bad\u061c",
		"bad\u200e",
		"bad\u2028",
		string([]byte{0xff}),
	}
	for _, version := range invalid {
		if err := ValidateVersion(version); err == nil {
			t.Errorf("ValidateVersion(%q) = nil, want error", version)
		}
	}
}

func TestAddAcceptsExtendedVersionsAndNames(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "registries.json")
	m := NewManagerWithPaths(configPath, t.TempDir())
	for _, tc := range []struct{ name, version string }{
		{name: "team @ corp", version: "rel/1:beta"},
		{name: "acme", version: "v1+meta"},
	} {
		if err := m.Add(tc.name, "https://example.invalid/v1", "", tc.version, ""); err != nil {
			t.Fatalf("Add(%q, %q) = %v, want nil", tc.name, tc.version, err)
		}
	}
	for _, version := range []string{"bad\nversion", "bad\u009b31m", "bad\u202e"} {
		if err := m.Add("unsafe", "https://example.invalid/v1", "", version, ""); err == nil {
			t.Errorf("Add accepted unsafe version %q", version)
		}
	}
	if err := m.Add("bad\xffname", "https://example.invalid/v1", "", "v1", ""); err == nil {
		t.Error("Add accepted an invalid UTF-8 registry name")
	}
}

func TestPullAndPlanPullRejectStoredUnsafeVersion(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	body := `{"registries":[{"name":"acme","url":"https://example.invalid","version":"bad\u009b31m"}]}`
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}
	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := m.load(); err != nil {
		t.Fatalf("loading config: %v", err)
	}
	if err := m.Pull("acme", "editorconfig"); err == nil || !strings.Contains(err.Error(), "invalid version") {
		t.Errorf("Pull error = %v, want invalid version error", err)
	}
	if _, err := m.PlanPull("acme", "editorconfig"); err == nil || !strings.Contains(err.Error(), "invalid version") {
		t.Errorf("PlanPull error = %v, want invalid version error", err)
	}
}
