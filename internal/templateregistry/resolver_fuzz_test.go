// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

type resolverFixtureTB interface {
	Helper()
	TempDir() string
	Fatalf(format string, args ...any)
}

type resolverFuzzFixture struct {
	cacheDir     string
	url          string
	version      string
	templateName string
	tplRoot      string
	policies     []RegistryPolicy
}

func newResolverFuzzFixture(tb resolverFixtureTB) resolverFuzzFixture {
	tb.Helper()
	cacheDir := tb.TempDir()
	url := "https://acme.example/v1"
	version := "v1.2.3"
	templateName := "tpl"
	tplRoot := filepath.Join(cacheDir, "acme", templateName)
	for _, p := range []string{"templates/main.tpl", "tpl/wrapped.txt"} {
		full := filepath.Join(tplRoot, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), fileutil.DirPerms); err != nil {
			tb.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte("content:"+p), fileutil.PrivateFilePerms); err != nil {
			tb.Fatalf("write %s: %v", full, err)
		}
	}
	hash, err := hashTree(tplRoot)
	if err != nil {
		tb.Fatalf("hashTree: %v", err)
	}
	source := cacheSourceKey(registryDownloadURL(url, version, templateName))
	if err := writeCacheManifest(tplRoot+manifestSuffix, templateName, hash, version, source); err != nil {
		tb.Fatalf("writeCacheManifest: %v", err)
	}
	// The manifest is a sibling of tplRoot, so the pinned tree hash is stable.
	return resolverFuzzFixture{
		cacheDir:     cacheDir,
		url:          url,
		version:      version,
		templateName: templateName,
		tplRoot:      tplRoot,
		policies: []RegistryPolicy{{
			Name:    "acme",
			URL:     url,
			Version: version,
			Pins:    map[string]string{templateName: hash},
		}},
	}
}

func fuzzResolvePrefix(p string) (string, error) {
	p = filepath.Clean(p)
	existing := p
	var tail []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", os.ErrNotExist
		}
		tail = append(tail, filepath.Base(existing))
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	for i := len(tail) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, tail[i])
	}
	return resolved, nil
}

func fuzzStrictlyInside(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkFuzzResolvedCacheEntry validates the resolver postcondition for a
// non-empty result: existing regular non-directory file strictly within the
// template directory both lexically and after symlink resolution.
func checkFuzzResolvedCacheEntry(tplRoot, got string) error { //nolint:cyclop // path containment checks are intentionally explicit
	if got == "" {
		return errors.New("empty resolved path")
	}
	if !filepath.IsAbs(got) || filepath.Clean(got) != got {
		return fmt.Errorf("resolved %q: not absolute/clean", got)
	}
	info, err := os.Stat(got)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("resolved %q: not existing regular file (err=%v)", got, err)
	}
	rootAbs, err := filepath.Abs(tplRoot)
	if err != nil {
		return fmt.Errorf("resolve base %q: %w", tplRoot, err)
	}
	rootAbs = filepath.Clean(rootAbs)
	if !fuzzStrictlyInside(rootAbs, got) {
		return fmt.Errorf("resolved %q: lexical escape from %q", got, rootAbs)
	}
	resolvedRoot, err := fuzzResolvePrefix(rootAbs)
	if err != nil {
		return fmt.Errorf("resolve base %q: %w", rootAbs, err)
	}
	resolvedGot, err := fuzzResolvePrefix(got)
	if err != nil {
		return fmt.Errorf("resolve target %q: %w", got, err)
	}
	if !fuzzStrictlyInside(resolvedRoot, resolvedGot) {
		return fmt.Errorf("resolved %q resolves to %q outside %q", got, resolvedGot, resolvedRoot)
	}
	return nil
}

// isFuzzHexIdentity reports whether ident is exactly 64 hexadecimal
// characters ([0-9a-fA-F]). Production cacheProvenanceIdentity emits a
// lowercase SHA-256 hex digest; the oracle accepts both hex cases.
func isFuzzHexIdentity(ident string) bool {
	if len(ident) != 64 {
		return false
	}
	for i := 0; i < len(ident); i++ {
		c := ident[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// checkFuzzResolvedIdentity validates the metadata returned alongside a
// non-empty resolved cache path: configured registry/version and a 64-character
// hex identity.
func checkFuzzResolvedIdentity(registryName, version, identity, wantRegistry, wantVersion string) error {
	if registryName != wantRegistry {
		return fmt.Errorf("registry %q, want %q", registryName, wantRegistry)
	}
	if version != wantVersion {
		return fmt.Errorf("version %q, want %q", version, wantVersion)
	}
	if !isFuzzHexIdentity(identity) {
		return fmt.Errorf("identity %q is not exactly 64 hex characters", identity)
	}
	return nil
}

// FuzzResolveCacheEntry exercises the explicit-policy resolver against a temp
// cache fixture with a pinned/configured policy. Any non-empty result must be a
// verified existing regular file strictly inside the requested template
// directory (lexically and symlink-resolved) with the configured registry,
// version, and exactly 64 hex-character identity ([0-9a-fA-F]). The fuzz loop
// never reads host config or the default cache.
func FuzzResolveCacheEntry(f *testing.F) {
	fx := newResolverFuzzFixture(f)
	for _, s := range []string{
		"templates/main.tpl", "tpl/wrapped.txt", "../../../../etc/passwd",
		"../acme/other", "templates/../../outside", "", ".", "templates",
		"/etc/passwd",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, tplPath string) {
		if len(tplPath) > 1024 {
			t.Skip("bounded input size")
		}
		got, reg, ver, ident := ResolveCacheEntryWithPoliciesAndProvenance(fx.cacheDir, fx.templateName, tplPath, fx.policies)
		if got == "" {
			return
		}
		if err := checkFuzzResolvedIdentity(reg, ver, ident, "acme", fx.version); err != nil {
			t.Fatalf("ResolveCacheEntryWithPoliciesAndProvenance(%q) = (%q,%q,%q,%q): %v",
				tplPath, got, reg, ver, ident, err)
		}
		if err := checkFuzzResolvedCacheEntry(fx.tplRoot, got); err != nil {
			t.Fatalf("ResolveCacheEntryWithPoliciesAndProvenance(%q): %v", tplPath, err)
		}
	})
}

func TestResolveCacheEntryFuzzNegativeControl(t *testing.T) { //nolint:cyclop // negative controls cover all fail-closed resolver cases
	fx := newResolverFuzzFixture(t)
	mainPath := filepath.Join(fx.tplRoot, "templates", "main.tpl")
	wrappedPath := filepath.Join(fx.tplRoot, "tpl", "wrapped.txt")
	for _, tc := range []struct{ tplPath, want string }{
		{"templates/main.tpl", mainPath},
		{"tpl/wrapped.txt", wrappedPath},
	} {
		got, reg := ResolveCacheEntryWithPolicies(fx.cacheDir, fx.templateName, tc.tplPath, fx.policies)
		if got != tc.want || reg != "acme" {
			t.Fatalf("valid fixture %q = (%q,%q), want (%q,acme)", tc.tplPath, got, reg, tc.want)
		}
		if err := checkFuzzResolvedCacheEntry(fx.tplRoot, got); err != nil {
			t.Fatalf("oracle rejected valid path: %v", err)
		}
	}

	// Mutation guard: the oracle rejects malformed identities, including a
	// length-64 value containing non-hex characters.
	validIdent := strings.Repeat("a", 64)
	if err := checkFuzzResolvedIdentity("acme", fx.version, validIdent, "acme", fx.version); err != nil {
		t.Fatalf("oracle rejected valid identity: %v", err)
	}
	if err := checkFuzzResolvedIdentity("acme", fx.version, strings.Repeat("A", 64), "acme", fx.version); err != nil {
		t.Fatalf("oracle rejected valid uppercase hex identity: %v", err)
	}
	for _, badIdent := range []string{
		strings.Repeat("g", 64),
		strings.Repeat("z", 64),
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		"",
	} {
		if err := checkFuzzResolvedIdentity("acme", fx.version, badIdent, "acme", fx.version); err == nil {
			t.Errorf("oracle accepted malformed cache identity %q", badIdent)
		}
	}

	// Mutation guard: the oracle rejects outside, directory, and relative paths.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{outside, fx.tplRoot, "relative.txt", ""} {
		if err := checkFuzzResolvedCacheEntry(fx.tplRoot, bad); err == nil {
			t.Fatalf("oracle accepted invalid resolved path %q", bad)
		}
	}

	// Unconfigured registry, missing/invalid pin, and nil policies fail closed.
	unconfigured := []RegistryPolicy{{Name: "other", URL: fx.url, Version: fx.version, Pins: map[string]string{"tpl": fx.policies[0].Pins["tpl"]}}}
	emptyPin := []RegistryPolicy{{Name: "acme", URL: fx.url, Version: fx.version, Pins: map[string]string{"tpl": ""}}}
	invalidPin := []RegistryPolicy{{Name: "acme", URL: fx.url, Version: fx.version, Pins: map[string]string{"tpl": "not-a-digest"}}}
	for name, policies := range map[string][]RegistryPolicy{
		"nil-policies": nil,
		"unconfigured": unconfigured,
		"empty-pin":    emptyPin,
		"invalid-pin":  invalidPin,
	} {
		if got, reg := ResolveCacheEntryWithPolicies(fx.cacheDir, fx.templateName, "templates/main.tpl", policies); got != "" || reg != "" {
			t.Errorf("%s resolved (%q,%q), want empty", name, got, reg)
		}
	}

	// Tampered tree and missing manifest fail closed.
	tampered := newResolverFuzzFixture(t)
	if err := os.WriteFile(filepath.Join(tampered.tplRoot, "templates", "main.tpl"), []byte("tampered"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	if got, reg := ResolveCacheEntryWithPolicies(tampered.cacheDir, tampered.templateName, "templates/main.tpl", tampered.policies); got != "" || reg != "" {
		t.Errorf("tampered cache resolved (%q,%q), want empty", got, reg)
	}
	missing := newResolverFuzzFixture(t)
	if err := os.Remove(missing.tplRoot + manifestSuffix); err != nil {
		t.Fatal(err)
	}
	if got, reg := ResolveCacheEntryWithPolicies(missing.cacheDir, missing.templateName, "templates/main.tpl", missing.policies); got != "" || reg != "" {
		t.Errorf("unmanifested cache resolved (%q,%q), want empty", got, reg)
	}

	// Symlink escape: replacing a cached file with an escaping symlink must
	// fail closed. Symlink creation can be unavailable on unprivileged Windows.
	linkFx := newResolverFuzzFixture(t)
	linkTarget := filepath.Join(linkFx.tplRoot, "templates", "main.tpl")
	if err := os.Remove(linkTarget); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, linkTarget); err != nil {
		t.Logf("skipping symlink-escape fixture: %v", err)
	} else if got, reg := ResolveCacheEntryWithPolicies(linkFx.cacheDir, linkFx.templateName, "templates/main.tpl", linkFx.policies); got != "" || reg != "" {
		t.Errorf("symlink-escaping cache resolved (%q,%q), want empty", got, reg)
	}
}

func TestResolveCacheEntryPublicFailsClosedNonDefaultCache(t *testing.T) {
	tmp := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(key, tmp)
	}
	fx := newResolverFuzzFixture(t)
	if got, reg := ResolveCacheEntry(fx.cacheDir, fx.templateName, "templates/main.tpl", []string{"acme"}); got != "" || reg != "" {
		t.Fatalf("ResolveCacheEntry on non-default cache = (%q,%q), want empty", got, reg)
	}
}
