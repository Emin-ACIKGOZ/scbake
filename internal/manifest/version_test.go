// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tomlBasicString renders s as a TOML basic string so version values carrying
// control or format characters reach the validator instead of failing TOML
// decoding first.
//
//nolint:cyclop // exhaustive escape table is clearer inline.
func tomlBasicString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func schemaVersionManifest(versionTOML string) string {
	return "scbake_version = " + versionTOML + "\n\n" +
		"[[projects]]\nname = \"api\"\npath = \".\"\nlanguage = \"go\"\n" +
		"future_top_field = \"keep-me\"\n"
}

func readManifestBytes(t *testing.T, dir string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "scbake.toml")) //nolint:gosec // test fixture path
	if err != nil {
		t.Fatalf("reading fixture manifest: %v", err)
	}
	return data
}

func requireVersionErrorClean(t *testing.T, errText string) {
	t.Helper()
	for _, forbidden := range []string{
		"failed to decode manifest",
		"recovery:",
		"scbake recover",
		"durable backup",
		"restore scbake.toml",
	} {
		if strings.Contains(errText, forbidden) {
			t.Errorf("version error %q unexpectedly contains corrupt-decode text %q", errText, forbidden)
		}
	}
	for _, r := range []rune{'\n', '\r', '\t', '\x1b', '\x07', '\u202e'} {
		if strings.ContainsRune(errText, r) {
			t.Errorf("version error contains raw control %q: %q", r, errText)
		}
	}
}

func TestLoad_AcceptsSupportedSchemaVersions(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "absent", body: "", want: DefaultSbakeVersion},
		{name: "empty", body: schemaVersionManifest(`""`), want: DefaultSbakeVersion},
	}
	for _, version := range []string{"v0.0.1", "v0.1.0", "v0.2.0", "v0.3.0"} {
		cases = append(cases,
			struct {
				name string
				body string
				want string
			}{name: version, body: schemaVersionManifest(tomlBasicString(version)), want: version},
			struct {
				name string
				body string
				want string
			}{name: strings.TrimPrefix(version, "v"), body: schemaVersionManifest(tomlBasicString(strings.TrimPrefix(version, "v"))), want: strings.TrimPrefix(version, "v")},
		)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeManifestFile(t, dir, tc.body)
			before := readManifestBytes(t, dir)

			m, root, err := Load(dir)
			if err != nil {
				t.Fatalf("Load() with schema version %q failed: %v", tc.name, err)
			}
			if root != dir {
				t.Errorf("Load() root = %q, want %q", root, dir)
			}
			if m.SbakeVersion != tc.want {
				t.Errorf("Load() SbakeVersion = %q, want %q (raw spelling must be preserved)", m.SbakeVersion, tc.want)
			}
			if got := readManifestBytes(t, dir); string(got) != string(before) {
				t.Errorf("Load() mutated manifest bytes: got %q, want %q", got, before)
			}
		})
	}
}

func TestLoad_DefaultSchemaVersionRemainsSupported(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, schemaVersionManifest(tomlBasicString(DefaultSbakeVersion)))
	m, _, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() rejected DefaultSbakeVersion %q: %v", DefaultSbakeVersion, err)
	}
	if m.SbakeVersion != DefaultSbakeVersion {
		t.Errorf("SbakeVersion = %q, want %q", m.SbakeVersion, DefaultSbakeVersion)
	}
}

func TestLoad_RejectsNewerSchemaVersions(t *testing.T) { //nolint:cyclop // classification and cleanup matrix
	huge := "v" + strings.Repeat("9", 100) + ".0.0"
	cases := []string{
		"v0.3.1",
		"v0.4.0",
		"v1.0.0",
		"v99.0.0",
		"0.3.1",
		huge,
		"v0.4.0-rc.1",
		"v1.0.0+build.5",
	}

	for _, version := range cases {
		name := version
		if version == huge {
			name = "huge digits"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			body := schemaVersionManifest(tomlBasicString(version))
			writeManifestFile(t, dir, body)
			before := readManifestBytes(t, dir)

			m, root, err := Load(dir)
			if err == nil {
				t.Fatalf("Load() with newer schema version %q succeeded (manifest %#v)", version, m)
			}
			if m != nil || root != "" {
				t.Errorf("failed Load returned manifest/root: %#v, %q", m, root)
			}
			errText := err.Error()
			for _, want := range []string{
				"unsupported manifest schema version",
				"created by a newer scbake",
				"upgrade scbake",
				"(supported: v0.0.1, v0.1.0, v0.2.0, v0.3.0)",
			} {
				if !strings.Contains(errText, want) {
					t.Errorf("error %q missing %q", errText, want)
				}
			}
			for _, forbidden := range []string{"not supported by this scbake", "invalid scbake_version"} {
				if strings.Contains(errText, forbidden) {
					t.Errorf("newer error %q misclassified with %q", errText, forbidden)
				}
			}
			requireVersionErrorClean(t, errText)
			if version == huge {
				if len(errText) > 1024 {
					t.Errorf("huge version error is unbounded (%d bytes): %q", len(errText), errText)
				}
				if !strings.Contains(errText, "...") {
					t.Errorf("huge version error did not show truncation: %q", errText)
				}
			}
			if got := readManifestBytes(t, dir); string(got) != string(before) {
				t.Errorf("rejected Load mutated manifest bytes: got %q, want %q", got, before)
			}
		})
	}
}

func TestLoad_RejectsUnsupportedOlderSchemaVersions(t *testing.T) {
	for _, version := range []string{"v0.0.0", "v0.2.1", "0.2.1"} {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			writeManifestFile(t, dir, schemaVersionManifest(tomlBasicString(version)))
			before := readManifestBytes(t, dir)

			m, _, err := Load(dir)
			if err == nil {
				t.Fatalf("Load() with unsupported older schema version %q succeeded (manifest %#v)", version, m)
			}
			errText := err.Error()
			for _, want := range []string{
				"unsupported manifest schema version",
				"not supported by this scbake",
				"(supported: v0.0.1, v0.1.0, v0.2.0, v0.3.0)",
			} {
				if !strings.Contains(errText, want) {
					t.Errorf("error %q missing %q", errText, want)
				}
			}
			for _, forbidden := range []string{"created by a newer scbake", "invalid scbake_version"} {
				if strings.Contains(errText, forbidden) {
					t.Errorf("older error %q misclassified with %q", errText, forbidden)
				}
			}
			requireVersionErrorClean(t, errText)
			if got := readManifestBytes(t, dir); string(got) != string(before) {
				t.Errorf("rejected Load mutated manifest bytes: got %q, want %q", got, before)
			}
		})
	}
}

func TestLoad_RejectsMalformedSchemaVersions(t *testing.T) { //nolint:cyclop // table-driven classification coverage
	longBogus := "bogus" + strings.Repeat("x", 200)
	cases := []struct {
		name    string
		version string
	}{
		{name: "single digit", version: "0"},
		{name: "partial", version: "v0.3"},
		{name: "bogus", version: "bogus"},
		{name: "uppercase V", version: "V0.3.0"},
		{name: "leading zero", version: "v00.3.0"},
		{name: "double v", version: "vv0.3.0"},
		{name: "four components", version: "v0.3.0.0"},
		{name: "prerelease on allowed core", version: "v0.3.0-alpha.1"},
		{name: "build on allowed core", version: "v0.3.0+meta"},
		{name: "leading whitespace", version: " v0.3.0"},
		{name: "trailing whitespace", version: "v0.3.0 "},
		{name: "newline", version: "v0.3.0\n"},
		{name: "control", version: "v0.3.0\x1b[31m"},
		{name: "bidi", version: "v\u202e0.3.0"},
		{name: "long bogus", version: longBogus},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeManifestFile(t, dir, schemaVersionManifest(tomlBasicString(tc.version)))
			before := readManifestBytes(t, dir)

			m, _, err := Load(dir)
			if err == nil {
				t.Fatalf("Load() with malformed schema version %q succeeded (manifest %#v)", tc.version, m)
			}
			errText := err.Error()
			for _, want := range []string{
				"invalid scbake_version",
				"expected MAJOR.MINOR.PATCH with optional leading 'v'",
				"fix scbake_version in scbake.toml",
			} {
				if !strings.Contains(errText, want) {
					t.Errorf("error %q missing %q", errText, want)
				}
			}
			for _, forbidden := range []string{
				"unsupported manifest schema version",
				"created by a newer scbake",
				"not supported by this scbake",
			} {
				if strings.Contains(errText, forbidden) {
					t.Errorf("malformed error %q misclassified with %q", errText, forbidden)
				}
			}
			requireVersionErrorClean(t, errText)
			if tc.name == "long bogus" {
				if len(errText) > 1024 {
					t.Errorf("long malformed error is unbounded (%d bytes): %q", len(errText), errText)
				}
				if !strings.Contains(errText, "...") {
					t.Errorf("long malformed error did not show truncation: %q", errText)
				}
			}
			if got := readManifestBytes(t, dir); string(got) != string(before) {
				t.Errorf("rejected Load mutated manifest bytes: got %q, want %q", got, before)
			}
		})
	}
}
