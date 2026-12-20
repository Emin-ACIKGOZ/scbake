// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
)

func fuzzTOMLSafe(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}

func checkFuzzManifestRoundTrip(want, got *types.Manifest) error {
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("round-trip mismatch\nwant=%#v\ngot =%#v", want, got)
	}
	return nil
}

func clearFuzzManifestState(path string) {
	modTimesLock.Lock()
	delete(manifestStates, path)
	modTimesLock.Unlock()
}

// FuzzManifestSaveLoad checks Save/Load round-tripping for valid UTF-8,
// TOML-safe generated fields: Projects, Templates, Metadata, and ManagedFiles
// survive modulo documented relative-path normalization; a successful save
// leaves only scbake.toml; and each iteration uses a unique temp root and
// removes its own package-global manifestStates entry.
func FuzzManifestSaveLoad(f *testing.F) { //nolint:cyclop // target fixture and round-trip assertions are explicit
	type seedM struct{ ver, pname, ppath, lang, tname, tpath, mk, mv, fid, hash string }
	seeds := []seedM{
		{"v0.3.0", "api", "services/api", "go", "license", "LICENSE", "k", "v", "LICENSE", "abc"},
		{"v0.3.0", "a b", "p", "", "", "f", "", "v", "", ""},
		{"", "quoted \"name\"", "p\nline", "go", "t\tname", "p\\q", "k\n", "v\x1b", "f", "hash"},
		{"v0.3.0", "bad\xff", "p", "go", "t", "p", "k", "v", "", ""},
	}
	for _, s := range seeds {
		f.Add(s.ver, s.pname, s.ppath, s.lang, s.tname, s.tpath, s.mk, s.mv, s.fid, s.hash)
	}
	f.Fuzz(func(t *testing.T, ver, pname, ppath, lang, tname, tpath, mk, mv, fid, hash string) {
		if len(ver)+len(pname)+len(ppath)+len(lang)+len(tname)+len(tpath)+len(mk)+len(mv)+len(fid)+len(hash) > 4096 {
			t.Skip("bounded input size")
		}
		root := t.TempDir()
		manifestPath := filepath.Join(root, fileutil.ManifestFileName)
		defer clearFuzzManifestState(manifestPath)

		ver = fuzzTOMLSafe(ver)
		if ver == "" {
			ver = DefaultSbakeVersion
		}
		want := &types.Manifest{
			SbakeVersion: ver,
			Projects: []types.Project{{
				Name:      fuzzTOMLSafe(pname),
				Path:      "p:" + fuzzTOMLSafe(ppath),
				Language:  fuzzTOMLSafe(lang),
				Templates: []string{fuzzTOMLSafe(tname)},
			}},
			Templates: []types.Template{{
				Name: fuzzTOMLSafe(tname),
				Path: "t:" + fuzzTOMLSafe(tpath),
			}},
			Metadata: map[string]string{
				"k:" + fuzzTOMLSafe(mk): "v:" + fuzzTOMLSafe(mv),
			},
			ManagedFiles: map[string]string{
				"f:" + fuzzTOMLSafe(fid): fuzzTOMLSafe(hash),
			},
		}
		if err := Save(want, root); err != nil {
			t.Fatalf("Save in empty temp root failed: %v", err)
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != fileutil.ManifestFileName {
			t.Fatalf("successful Save left unexpected root entries: %v", entries)
		}
		got, gotRoot, err := Load(root)
		if err != nil {
			t.Fatalf("Load after successful Save failed: %v", err)
		}
		if gotRoot != root {
			t.Fatalf("Load root = %q, want %q", gotRoot, root)
		}
		if err := checkFuzzManifestRoundTrip(want, got); err != nil {
			t.Fatal(err)
		}
	})
}

func TestManifestSaveLoadNegativeControl(t *testing.T) {
	want := &types.Manifest{
		SbakeVersion: DefaultSbakeVersion,
		Projects:     []types.Project{{Name: "api", Path: "services/api", Language: "go", Templates: []string{"license"}}},
		Templates:    []types.Template{{Name: "license", Path: "LICENSE"}},
		Metadata:     map[string]string{"k": "v"},
		ManagedFiles: map[string]string{"LICENSE": "abc"},
	}
	got := want.DeepCopy()
	got.Projects[0].Name = "changed"
	if checkFuzzManifestRoundTrip(want, got) == nil {
		t.Fatal("oracle accepted a mismatched round-trip manifest")
	}

	// Failed Save (invalid UTF-8) publishes no manifest and leaves no temp.
	root := t.TempDir()
	bad := &types.Manifest{
		SbakeVersion: DefaultSbakeVersion,
		Metadata:     map[string]string{"k": string([]byte{0xff})},
	}
	if err := Save(bad, root); err == nil {
		t.Fatal("Save accepted invalid UTF-8")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed Save left files in root: %v", entries)
	}

	// A failed rename after temp creation cleans the temp manifest.
	renameRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(renameRoot, fileutil.ManifestFileName), fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}
	if err := Save(&types.Manifest{SbakeVersion: DefaultSbakeVersion}, renameRoot); err == nil {
		t.Fatal("Save succeeded despite destination being a directory")
	}
	entries, err = os.ReadDir(renameRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != fileutil.ManifestFileName {
		t.Fatalf("failed Save left unexpected entries after rename failure: %v", entries)
	}
}
