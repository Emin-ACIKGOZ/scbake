// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const corruptGuidanceMarker = "; recovery: fix the TOML syntax, value types, or encoding, " +
	"restore scbake.toml from version control or an external backup, or move it " +
	"aside (this discards recorded state) and regenerate with 'scbake apply' " +
	"(or 'scbake new' for a new directory). scbake does not keep a durable " +
	"backup; if a run was interrupted, try 'scbake recover'."

func requireNoRawManifestControls(t *testing.T, text string) {
	t.Helper()
	for _, r := range []rune{'\n', '\r', '\x1b', '\x07', '\u202e'} {
		if strings.ContainsRune(text, r) {
			t.Errorf("error contains raw control %q: %q", r, text)
		}
	}
	if strings.IndexByte(text, 0xff) >= 0 {
		t.Errorf("error contains raw invalid UTF-8 byte 0xff: %q", text)
	}
}

func TestLoad_CorruptDecodeIncludesRecoveryGuidance(t *testing.T) { //nolint:cyclop // corrupt case and guidance matrix
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "syntax",
			body: "scbake_version = \"v0.3.0\"\n[[projects]\n",
			want: []string{"toml: line"},
		},
		{
			name: "type mismatch",
			body: "scbake_version = \"v0.3.0\"\nprojects = \"oops\"\n",
			want: []string{"incompatible types"},
		},
		{
			name: "invalid UTF-8",
			body: "scbake_version = \"v0.3.0\"\n\n[[projects]]\nname = \"api\"\npath = \"\xff\"\nlanguage = \"go\"\n",
			want: []string{"invalid UTF-8"},
		},
		{
			name: "duplicate key",
			body: "scbake_version = \"v0.3.0\"\nscbake_version = \"v0.3.0\"\n",
			want: []string{"scbake_version"},
		},
		{
			name: "parser detail sanitized",
			body: "scbake_version = \"v0.3.0\"\n[[projects]\x1b[31m]\n",
			want: []string{"toml:"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "scbake.toml")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatalf("write corrupt manifest: %v", err)
			}
			before := readManifestBytes(t, dir)

			m, root, err := Load(dir)
			if err == nil {
				t.Fatalf("Load() accepted corrupt manifest (manifest %#v)", m)
			}
			if m != nil || root != "" {
				t.Errorf("failed Load returned manifest/root: %#v, %q", m, root)
			}
			text := err.Error()
			if !strings.Contains(text, "failed to decode manifest: ") {
				t.Errorf("decode error missing prefix: %q", text)
			}
			if !strings.Contains(text, corruptGuidanceMarker) {
				t.Errorf("decode error missing fixed guidance: %q", text)
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("decode error %q missing parser detail %q", text, want)
				}
			}
			for _, want := range []string{"scbake recover", "durable backup", "discards recorded state"} {
				if !strings.Contains(text, want) {
					t.Errorf("decode guidance %q missing %q", text, want)
				}
			}
			requireNoRawManifestControls(t, text)
			if len(text) > 2048 {
				t.Errorf("decode error is unbounded (%d bytes)", len(text))
			}
			if got := readManifestBytes(t, dir); string(got) != string(before) {
				t.Errorf("decode failure mutated manifest bytes: got %q, want %q", got, before)
			}
		})
	}
}

func TestLoad_DecodeErrorUnwrapsParserError(t *testing.T) {
	dir := t.TempDir()
	writeManifestFile(t, dir, "scbake_version = \"v0.3.0\"\n[[projects]\n")
	_, _, err := Load(dir)
	if err == nil {
		t.Fatal("Load() accepted corrupt manifest")
	}
	var parseErr toml.ParseError
	if !errors.As(err, &parseErr) {
		t.Errorf("decode error %v does not unwrap to toml.ParseError", err)
	}
}

func TestLoad_ReadErrorsAreNotCorruptDecode(t *testing.T) { //nolint:cyclop // read-classification matrix
	t.Run("absent and empty remain accepted", func(t *testing.T) {
		dir := t.TempDir()
		m, _, err := Load(dir)
		if err != nil {
			t.Fatalf("Load() absent failed: %v", err)
		}
		if m.SbakeVersion != DefaultSbakeVersion {
			t.Errorf("absent Load version = %q, want %q", m.SbakeVersion, DefaultSbakeVersion)
		}
		writeManifestFile(t, dir, "")
		m, _, err = Load(dir)
		if err != nil {
			t.Fatalf("Load() empty failed: %v", err)
		}
		if m.SbakeVersion != DefaultSbakeVersion {
			t.Errorf("empty Load version = %q, want %q", m.SbakeVersion, DefaultSbakeVersion)
		}
	})

	t.Run("directory is non-regular not corrupt", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "scbake.toml"), 0o700); err != nil {
			t.Fatalf("mkdir fake manifest: %v", err)
		}
		_, _, err := Load(dir)
		if err == nil {
			t.Fatal("Load() accepted a directory as manifest")
		}
		text := err.Error()
		if !strings.Contains(text, "not a regular file") {
			t.Errorf("non-regular error %q missing accurate cause", text)
		}
		requireNoCorruptGuidance(t, text)
	})

	t.Run("escaping symlink is containment error not corrupt", func(t *testing.T) {
		base := t.TempDir()
		outside := t.TempDir()
		outsideManifest := filepath.Join(outside, "scbake.toml")
		if err := os.WriteFile(outsideManifest, []byte("scbake_version = \"v0.3.0\"\n"), 0o600); err != nil {
			t.Fatalf("write outside manifest: %v", err)
		}
		dir := filepath.Join(base, "project")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatalf("mkdir project: %v", err)
		}
		if err := os.Symlink(outsideManifest, filepath.Join(dir, "scbake.toml")); err != nil {
			t.Skipf("cannot create symlink on this platform: %v", err)
		}
		_, _, err := Load(dir)
		if err == nil {
			t.Fatal("Load() followed an escaping manifest symlink")
		}
		text := err.Error()
		if !strings.Contains(text, "path traversal rejected") {
			t.Errorf("containment error %q missing accurate cause", text)
		}
		requireNoCorruptGuidance(t, text)
	})
}

func requireNoCorruptGuidance(t *testing.T, text string) {
	t.Helper()
	for _, forbidden := range []string{
		"failed to decode manifest",
		"recovery:",
		"scbake recover",
		"durable backup",
		"restore scbake.toml",
	} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(forbidden)) {
			t.Errorf("read error %q mislabeled with corrupt guidance %q", text, forbidden)
		}
	}
}
