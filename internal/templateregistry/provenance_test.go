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

func TestResolveCacheEntryWithProvenanceIdentity(t *testing.T) { //nolint:cyclop // multi-step cache identity assertions
	cacheDir := t.TempDir()
	tplDir := filepath.Join(cacheDir, "acme", "editorconfig")
	if err := os.MkdirAll(tplDir, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	tplPath := filepath.Join(tplDir, ".editorconfig.tpl")
	if err := os.WriteFile(tplPath, []byte("root = true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	hash, err := hashTree(tplDir)
	if err != nil {
		t.Fatalf("hashTree: %v", err)
	}
	baseURL := "https://acme.example/v1"
	baseURL2 := "https://acme.example/v2"
	templateName := "editorconfig"
	sourceFor := func(url, version string) string {
		return cacheSourceKey(registryDownloadURL(url, version, templateName))
	}
	policyFor := func(url, version, pin string) RegistryPolicy {
		return RegistryPolicy{Name: "acme", URL: url, Version: version, Pins: map[string]string{templateName: pin}}
	}
	writeManifest := func(treeHash, version, source string) {
		t.Helper()
		if err := writeCacheManifest(tplDir+manifestSuffix, templateName, treeHash, version, source); err != nil {
			t.Fatalf("writeCacheManifest: %v", err)
		}
	}
	writeManifest(hash, "v1.2.3", sourceFor(baseURL, "v1.2.3"))

	got, registry, version, identity := ResolveCacheEntryWithPoliciesAndProvenance(
		cacheDir, templateName, ".editorconfig.tpl", []RegistryPolicy{policyFor(baseURL, "v1.2.3", hash)})
	if got != tplPath || registry != "acme" || version != "v1.2.3" || len(identity) != 64 {
		t.Fatalf("ResolveCacheEntryWithPoliciesAndProvenance = (%q, %q, %q, %q), want path, acme, v1.2.3, 64-char identity",
			got, registry, version, identity)
	}
	gotPath, gotRegistry := ResolveCacheEntryWithPolicies(
		cacheDir, templateName, ".editorconfig.tpl", []RegistryPolicy{policyFor(baseURL, "v1.2.3", hash)})
	if gotPath != tplPath || gotRegistry != "acme" {
		t.Errorf("ResolveCacheEntryWithPolicies = (%q, %q), want (%q, %q)", gotPath, gotRegistry, tplPath, "acme")
	}

	// The same verified tree with a different download source key changes the
	// pinned identity.
	writeManifest(hash, "v1.2.3", sourceFor(baseURL2, "v1.2.3"))
	_, _, _, identityB := ResolveCacheEntryWithPoliciesAndProvenance(
		cacheDir, templateName, ".editorconfig.tpl", []RegistryPolicy{policyFor(baseURL2, "v1.2.3", hash)})
	if identityB == identity || len(identityB) != 64 {
		t.Fatalf("source-key change identity = %q, want a new 64-char identity", identityB)
	}

	// Different verified tree content changes the identity too.
	if err := os.WriteFile(tplPath, []byte("root = true\n# changed\n"), 0o600); err != nil {
		t.Fatalf("WriteFile changed: %v", err)
	}
	changedHash, err := hashTree(tplDir)
	if err != nil {
		t.Fatalf("hashTree changed: %v", err)
	}
	writeManifest(changedHash, "v1.2.3", sourceFor(baseURL2, "v1.2.3"))
	_, _, versionC, identityC := ResolveCacheEntryWithPoliciesAndProvenance(
		cacheDir, templateName, ".editorconfig.tpl", []RegistryPolicy{policyFor(baseURL2, "v1.2.3", changedHash)})
	if identityC == identityB || versionC != "v1.2.3" {
		t.Fatalf("tree change = (%q, %q), want new identity and version v1.2.3", versionC, identityC)
	}

	// An unversioned cache entry keeps an empty version plus the identity.
	writeManifest(changedHash, "", sourceFor(baseURL2, ""))
	_, _, versionU, identityU := ResolveCacheEntryWithPoliciesAndProvenance(
		cacheDir, templateName, ".editorconfig.tpl", []RegistryPolicy{policyFor(baseURL2, "", changedHash)})
	if versionU != "" || identityU == "" {
		t.Fatalf("unversioned = (%q, %q), want empty version with a manifest identity", versionU, identityU)
	}
}
