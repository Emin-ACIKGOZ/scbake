// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

type findRootFixtureTB interface {
	Helper()
	TempDir() string
	Fatalf(format string, args ...any)
}

type findRootFuzzFixture struct {
	parent         string
	repoAbs        string
	repoSubtree    string
	repoStartAbs   string
	gitOnlyAbs     string
	gitOnlySubtree string
	markerlessAbs  string
	markerlessSub  string
	markerlessSafe bool
}

func newFindRootFuzzFixture(tb findRootFixtureTB) findRootFuzzFixture {
	tb.Helper()
	parent := tb.TempDir()
	repo := filepath.Join(parent, "repo")
	repoSubtree := filepath.Join(repo, "subtree")
	repoStart := filepath.Join(repo, "start-with-manifest")
	gitOnly := filepath.Join(parent, "git-only")
	gitOnlySubtree := filepath.Join(gitOnly, "subtree")
	markerless := filepath.Join(parent, "markerless")
	markerlessSub := filepath.Join(markerless, "subtree")
	for _, dir := range []string{repoSubtree, repoStart, gitOnlySubtree, markerlessSub} {
		if err := os.MkdirAll(dir, fileutil.DirPerms); err != nil {
			tb.Fatalf("create fixture dir %s: %v", dir, err)
		}
	}
	if err := os.Mkdir(filepath.Join(repo, fileutil.GitDir), fileutil.DirPerms); err != nil {
		tb.Fatalf("create repo .git: %v", err)
	}
	if err := os.Mkdir(filepath.Join(gitOnly, fileutil.GitDir), fileutil.DirPerms); err != nil {
		tb.Fatalf("create git-only .git: %v", err)
	}
	for _, dir := range []string{repo, repoStart, markerless} {
		if err := os.WriteFile(filepath.Join(dir, fileutil.ManifestFileName), []byte("[metadata]\nk=\"v\"\n"), fileutil.PrivateFilePerms); err != nil {
			tb.Fatalf("write manifest in %s: %v", dir, err)
		}
	}
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			tb.Fatalf("abs %s: %v", p, err)
		}
		return filepath.Clean(a)
	}
	fx := findRootFuzzFixture{
		parent:         parent,
		repoAbs:        abs(repo),
		repoSubtree:    abs(repoSubtree),
		repoStartAbs:   abs(repoStart),
		gitOnlyAbs:     abs(gitOnly),
		gitOnlySubtree: abs(gitOnlySubtree),
		markerlessAbs:  abs(markerless),
		markerlessSub:  abs(markerlessSub),
	}
	fx.markerlessSafe = !fuzzAncestorHasProjectMarker(markerless)
	return fx
}

// fuzzAncestorHasProjectMarker reports whether any ancestor of dir (excluding
// dir itself) contains scbake.toml or .git. Marker-less fixtures are only
// meaningful when the host temp directory is not itself inside a project.
func fuzzAncestorHasProjectMarker(dir string) bool {
	for current := filepath.Dir(dir); ; {
		for _, name := range []string{fileutil.ManifestFileName, fileutil.GitDir} {
			if _, err := os.Stat(filepath.Join(current, name)); err == nil {
				return true
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

// fuzzMapPathUnder maps arbitrary fuzz input into a bounded path lexically under
// root. It never passes raw relative/empty input to FindProjectRoot, so a fuzz
// iteration can never resolve against the host working directory.
func fuzzMapPathUnder(root, rel string) string {
	if len(rel) > 256 {
		rel = rel[:256]
	}
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, rel)
	slashed := strings.ReplaceAll(cleaned, `\`, "/")
	trimmed := strings.TrimPrefix(filepath.Clean("/"+slashed), "/")
	if trimmed == "" || trimmed == "." {
		return root
	}
	mapped := filepath.Join(root, filepath.FromSlash(trimmed))
	check, err := filepath.Rel(root, mapped)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return root
	}
	return mapped
}

func checkFuzzProjectRoot(start, want, got string, err error) error {
	if err != nil {
		return fmt.Errorf("FindProjectRoot(%q) returned error: %w", start, err)
	}
	if !filepath.IsAbs(got) || filepath.Clean(got) != got {
		return fmt.Errorf("FindProjectRoot(%q) = %q: not absolute/clean", start, got)
	}
	if got != want {
		return fmt.Errorf("FindProjectRoot(%q) = %q, want %q", start, got, want)
	}
	return nil
}

// FuzzFindProjectRoot maps arbitrary input into bounded temp fixture paths and
// checks absolute/clean/deterministic results for the documented discovery
// policy: manifest-in-start preference, .git boundary fallback, and markerless
// ancestor rejection (plus explicit AllowAncestorSearch opt-in when the temp
// fixture is not itself inside a host project). It does not fuzz arbitrary host
// directories.
func FuzzFindProjectRoot(f *testing.F) {
	fx := newFindRootFuzzFixture(f)
	for _, s := range []string{"", ".", "x", "sub/deep", "a/b/c", "../outside", "/abs/path", `..\windows`, "a\x00b", "C:drive"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, rel string) {
		if len(rel) > 256 {
			t.Skip("bounded input size")
		}
		type discoveryCase struct {
			name  string
			start string
			want  string
		}
		cases := []discoveryCase{
			{"repo-git-and-manifest", fuzzMapPathUnder(fx.repoSubtree, rel), fx.repoAbs},
			{"git-boundary-without-manifest", fuzzMapPathUnder(fx.gitOnlySubtree, rel), fx.gitOnlyAbs},
			{"manifest-in-start-preference", fx.repoStartAbs, fx.repoStartAbs},
		}
		var markerlessStart string
		if fx.markerlessSafe {
			markerlessStart = fuzzMapPathUnder(fx.markerlessSub, rel)
			cases = append(cases, discoveryCase{"markerless-ancestor-rejected", markerlessStart, markerlessStart})
		}
		for _, tc := range cases {
			got, err := FindProjectRoot(tc.start)
			if err := checkFuzzProjectRoot(tc.start, tc.want, got, err); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			got2, err := FindProjectRoot(tc.start)
			if err := checkFuzzProjectRoot(tc.start, tc.want, got2, err); err != nil {
				t.Fatalf("%s (determinism): %v", tc.name, err)
			}
		}
		if fx.markerlessSafe {
			got, err := FindProjectRootWithOptions(markerlessStart, DiscoveryOptions{AllowAncestorSearch: true})
			if err := checkFuzzProjectRoot(markerlessStart, fx.markerlessAbs, got, err); err != nil {
				t.Fatalf("markerless AllowAncestorSearch: %v", err)
			}
		}
	})
}

func TestFindProjectRootFuzzNegativeControl(t *testing.T) {
	fx := newFindRootFuzzFixture(t)

	if checkFuzzProjectRoot("start", "want", "other", nil) == nil {
		t.Fatal("oracle accepted a wrong root")
	}
	if checkFuzzProjectRoot("start", "relative", "relative", nil) == nil {
		t.Fatal("oracle accepted a relative root")
	}
	if checkFuzzProjectRoot("start", "want", "want", errors.New("boom")) == nil {
		t.Fatal("oracle accepted an error result")
	}

	got, err := FindProjectRoot(fx.gitOnlySubtree)
	if err := checkFuzzProjectRoot(fx.gitOnlySubtree, fx.gitOnlyAbs, got, err); err != nil {
		t.Fatalf(".git boundary fallback: %v", err)
	}
	got, err = FindProjectRoot(fx.repoStartAbs)
	if err := checkFuzzProjectRoot(fx.repoStartAbs, fx.repoStartAbs, got, err); err != nil {
		t.Fatalf("manifest-in-start preference: %v", err)
	}
	if fx.markerlessSafe {
		got, err = FindProjectRoot(fx.markerlessSub)
		if err := checkFuzzProjectRoot(fx.markerlessSub, fx.markerlessSub, got, err); err != nil {
			t.Fatalf("markerless ancestor rejection: %v", err)
		}
		got, err = FindProjectRootWithOptions(fx.markerlessSub, DiscoveryOptions{AllowAncestorSearch: true})
		if err := checkFuzzProjectRoot(fx.markerlessSub, fx.markerlessAbs, got, err); err != nil {
			t.Fatalf("markerless opt-in ancestor search: %v", err)
		}
	}
}
