// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

// copyCompatFixture copies a repository-root compatibility fixture into dir as
// scbake.toml. Fixtures live under root testdata/compat/.
func copyCompatFixture(t *testing.T, dir, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "compat", filepath.Clean(name)))
	if err != nil {
		t.Fatalf("reading compat fixture %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileutil.ManifestFileName), data, fileutil.PrivateFilePerms); err != nil { //nolint:gosec // dir is t.TempDir()
		t.Fatalf("writing manifest from compat fixture %s: %v", name, err)
	}
}

// TestCompatFixtureAllowlistVersions pins fixture behavior at fd94173
// Load accepts every exact discrete allowlist spelling, preserves
// the raw spelling, and defaults an empty version to v0.3.0.
func TestCompatFixtureAllowlistVersions(t *testing.T) {
	cases := []struct {
		fixture string
		want    string
	}{
		{"schema-v0.0.1.toml", "v0.0.1"},
		{"schema-0.0.1.toml", "0.0.1"},
		{"schema-v0.1.0.toml", "v0.1.0"},
		{"schema-0.1.0.toml", "0.1.0"},
		{"schema-v0.2.0.toml", "v0.2.0"},
		{"schema-0.2.0.toml", "0.2.0"},
		{"schema-v0.3.0.toml", "v0.3.0"},
		{"schema-0.3.0.toml", "0.3.0"},
		{"schema-default-empty.toml", DefaultSbakeVersion},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			dir := t.TempDir()
			copyCompatFixture(t, dir, tc.fixture)

			m, _, err := Load(dir)
			if err != nil {
				t.Fatalf("Load() with fixture %s failed: %v", tc.fixture, err)
			}
			if m.SbakeVersion != tc.want {
				t.Errorf("SbakeVersion = %q, want %q", m.SbakeVersion, tc.want)
			}
		})
	}
}

// TestCompatFixtureRejectedVersions pins fixture behavior at fd94173
// Load rejects newer, unlisted, and pre-release spellings with
// their version-error class and leaves the manifest bytes unchanged.
func TestCompatFixtureRejectedVersions(t *testing.T) {
	cases := []struct {
		fixture   string
		want      []string
		forbidden []string
	}{
		{
			fixture: "newer-v0.4.0.toml",
			want: []string{
				"unsupported manifest schema version",
				"created by a newer scbake",
				"upgrade scbake",
				"(supported: v0.0.1, v0.1.0, v0.2.0, v0.3.0)",
			},
			forbidden: []string{"not supported by this scbake", "invalid scbake_version"},
		},
		{
			fixture: "unlisted-v0.2.1.toml",
			want: []string{
				"unsupported manifest schema version",
				"not supported by this scbake",
				"(supported: v0.0.1, v0.1.0, v0.2.0, v0.3.0)",
			},
			forbidden: []string{"created by a newer scbake", "invalid scbake_version"},
		},
		{
			fixture: "prerelease-v0.3.0-alpha.1.toml",
			want: []string{
				"invalid scbake_version",
				"expected MAJOR.MINOR.PATCH with optional leading 'v'",
				"fix scbake_version in scbake.toml",
			},
			forbidden: []string{
				"unsupported manifest schema version",
				"created by a newer scbake",
				"not supported by this scbake",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			dir := t.TempDir()
			copyCompatFixture(t, dir, tc.fixture)
			before := readManifestFor(t, dir)

			m, _, err := Load(dir)
			if err == nil {
				t.Fatalf("Load() accepted fixture %s (manifest %#v)", tc.fixture, m)
			}
			errText := err.Error()
			for _, want := range tc.want {
				if !strings.Contains(errText, want) {
					t.Errorf("error %q missing %q", errText, want)
				}
			}
			for _, forbidden := range tc.forbidden {
				if strings.Contains(errText, forbidden) {
					t.Errorf("error %q unexpectedly contains %q", errText, forbidden)
				}
			}
			if after := readManifestFor(t, dir); after != before {
				t.Errorf("rejected Load mutated fixture bytes:\nwant %q\ngot  %q", before, after)
			}
		})
	}
}

// TestCompatFixturePartialManifestDefaults pins fixture behavior at
// fd94173: a version-only manifest loads with empty collections.
func TestCompatFixturePartialManifestDefaults(t *testing.T) {
	dir := t.TempDir()
	copyCompatFixture(t, dir, "partial-minimal.toml")

	m, _, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() of partial-minimal.toml failed: %v", err)
	}
	if m.SbakeVersion != "v0.3.0" {
		t.Errorf("SbakeVersion = %q, want v0.3.0", m.SbakeVersion)
	}
	if len(m.Projects) != 0 || len(m.Templates) != 0 || len(m.Metadata) != 0 ||
		len(m.ManagedFiles) != 0 || len(m.AcceptedFiles) != 0 || len(m.UnmanagedFiles) != 0 {
		t.Errorf("partial-minimal.toml did not load with empty collections: %+v", m)
	}
}

// TestCompatFixtureUnknownFieldsDroppedOnSave pins fixture
// behavior at fd94173 (characterization): unknown top-level and
// project fields are ignored on Load and dropped on Save while known project
// fields are preserved.
func TestCompatFixtureUnknownFieldsDroppedOnSave(t *testing.T) {
	dir := t.TempDir()
	copyCompatFixture(t, dir, "unknown-fields.toml")

	m, root, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() of unknown-fields.toml failed: %v", err)
	}
	if err := Save(m, root); err != nil {
		t.Fatalf("Save() after unknown-fields Load failed: %v", err)
	}
	saved := readManifestFor(t, dir)
	for _, field := range []string{"future_top_field", "future_project_field"} {
		if strings.Contains(saved, field) {
			t.Errorf("Save() retained unknown field %q:\n%s", field, saved)
		}
	}

	reloaded, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load() after saving unknown-fields fixture failed: %v", err)
	}
	if len(reloaded.Projects) != 1 {
		t.Fatalf("reloaded projects = %+v, want one known project", reloaded.Projects)
	}
	p := reloaded.Projects[0]
	if p.Name != "api" || p.Path != "." || p.Language != "go" {
		t.Errorf("known project fields = %+v, want name=api path=. language=go", p)
	}
}

// TestCompatFixtureAdditiveFieldsRoundTrip pins fixture behavior
// at fd94173: accepted_files, unmanaged_files, and managed_files
// survive Save/Load round-trip.
func TestCompatFixtureAdditiveFieldsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	copyCompatFixture(t, dir, "additive-accepted-unmanaged.toml")

	m, root, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() of additive-accepted-unmanaged.toml failed: %v", err)
	}
	if err := Save(m, root); err != nil {
		t.Fatalf("Save() after additive fixture Load failed: %v", err)
	}

	reloaded, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load() after additive fixture Save failed: %v", err)
	}
	if len(reloaded.AcceptedFiles) != 1 || reloaded.AcceptedFiles["main.go"] != "accepted" {
		t.Errorf("accepted_files = %v, want main.go=accepted", reloaded.AcceptedFiles)
	}
	if len(reloaded.UnmanagedFiles) != 1 || reloaded.UnmanagedFiles[0] != "old.txt" {
		t.Errorf("unmanaged_files = %v, want [old.txt]", reloaded.UnmanagedFiles)
	}
	if len(reloaded.ManagedFiles) != 1 || reloaded.ManagedFiles["main.go"] != "pristine" {
		t.Errorf("managed_files = %v, want main.go=pristine", reloaded.ManagedFiles)
	}
}

// TestCompatFixtureLegacyRelativePathsPreserved pins fixture behavior
// at fd94173: relative legacy project/template paths are not rewritten on
// Load, and an unmatched stored managed_files key is preserved verbatim.
func TestCompatFixtureLegacyRelativePathsPreserved(t *testing.T) {
	dir := t.TempDir()
	copyCompatFixture(t, dir, "legacy-paths.toml")

	m, _, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() of legacy-paths.toml failed: %v", err)
	}
	if len(m.Projects) != 1 || m.Projects[0].Path != "./nested" {
		t.Errorf("projects = %+v, want one path ./nested preserved", m.Projects)
	}
	if len(m.Templates) != 1 || m.Templates[0].Path != "./nested" {
		t.Errorf("templates = %+v, want one path ./nested preserved", m.Templates)
	}
	// Neither a legacy project-relative key nor the scoped nested/.editorconfig
	// key for ./nested: assert Load preserves bytes without rebasing keys.
	const storedKey = "svc/nested/.editorconfig"
	if len(m.ManagedFiles) != 1 || m.ManagedFiles[storedKey] != "0000000000000000000000000000000000000000000000000000000000000000" {
		t.Errorf("managed_files = %v, want key %q preserved verbatim", m.ManagedFiles, storedKey)
	}
}
