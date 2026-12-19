// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"embed"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/provenance"
	"scbake/internal/templateregistry"
	"scbake/internal/testutil"
	"scbake/internal/version"
	"strings"
	"testing"
)

//go:embed testdata/multi-*.tpl
var multiEmbedFS embed.FS

func TestResolveTemplateProvenanceNoTemplateFiles(t *testing.T) {
	var emptyFS embed.FS
	got, err := ResolveTemplateProvenance(emptyFS, "spring", "", "", nil, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance(empty): %v", err)
	}
	if got != "" {
		t.Fatalf("source = %q, want empty when no .tpl files exist", got)
	}
}

func TestResolveTemplateProvenanceBuiltin(t *testing.T) {
	previous := version.Version
	version.Version = "v9.9.9"
	t.Cleanup(func() { version.Version = previous })

	got, err := ResolveTemplateProvenance(testEmbedFS, "go-api", "", "", nil, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance: %v", err)
	}
	if want := "builtin@v9.9.9"; got != want {
		t.Fatalf("source = %q, want %q", got, want)
	}
}

func TestResolveTemplateProvenanceOverride(t *testing.T) {
	overrideDir := t.TempDir()
	overridePath := filepath.Join(overrideDir, "testdata", "simple.tpl")
	if err := os.MkdirAll(filepath.Dir(overridePath), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(overridePath, []byte("from override"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := ResolveTemplateProvenance(testEmbedFS, "go-api", overrideDir, "", []string{"acme"}, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance: %v", err)
	}
	hash, err := provenance.OverrideHash(overrideDir)
	if err != nil {
		t.Fatalf("OverrideHash: %v", err)
	}
	if want := "override:" + hash; got != want {
		t.Fatalf("source = %q, want %q", got, want)
	}

	// An override directory that supplies none of the template files falls back
	// to built-in provenance rather than claiming an override it did not use.
	emptyOverride := t.TempDir()
	fallback, err := ResolveTemplateProvenance(testEmbedFS, "go-api", emptyOverride, "", nil, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance(empty override): %v", err)
	}
	if want := "builtin@" + version.Version; fallback != want {
		t.Errorf("empty override source = %q, want %q", fallback, want)
	}
}

func TestResolveTemplateProvenanceRegistryVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{
			"testdata/simple.tpl": "from registry",
		}))
	}))
	t.Cleanup(srv.Close)

	cacheDir := t.TempDir()
	m := templateregistry.NewManagerWithPaths(filepath.Join(t.TempDir(), "registries.json"), cacheDir)
	if err := m.Add("acme", srv.URL, "", "1.2.0", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	got, err := ResolveTemplateProvenance(testEmbedFS, "go-api", "", cacheDir, []string{"acme"}, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance: %v", err)
	}
	if !strings.HasPrefix(got, "registry:acme@1.2.0#") {
		t.Fatalf("source = %q, want registry:acme@1.2.0#<identity>", got)
	}
	if _, err := provenance.Parse(got); err != nil {
		t.Fatalf("Parse(%q): %v", got, err)
	}

	// An unconfigured registry is not consulted, so provenance stays built-in.
	unconfigured, err := ResolveTemplateProvenance(testEmbedFS, "go-api", "", cacheDir, []string{"other"}, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance(unconfigured): %v", err)
	}
	if want := "builtin@" + version.Version; unconfigured != want {
		t.Errorf("unconfigured source = %q, want %q", unconfigured, want)
	}
}

func TestResolveTemplateProvenanceUnversionedRegistryIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{
			"testdata/simple.tpl": "from registry",
		}))
	}))
	t.Cleanup(srv.Close)

	cacheDir := t.TempDir()
	m := templateregistry.NewManagerWithPaths(filepath.Join(t.TempDir(), "registries.json"), cacheDir)
	if err := m.Add("acme", srv.URL, "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	got, err := ResolveTemplateProvenance(testEmbedFS, "go-api", "", cacheDir, []string{"acme"}, "")
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance: %v", err)
	}
	if !strings.HasPrefix(got, "registry:acme@#") {
		t.Fatalf("source = %q, want registry:acme@#<identity>", got)
	}
	if strings.Contains(got, "latest") {
		t.Fatalf("unversioned source = %q, must not use a latest sentinel", got)
	}
}

func TestResolveTemplateProvenanceMixedOverrideAndRegistry(t *testing.T) { //nolint:cyclop // multi-tier fixture assertions
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{
			"testdata/multi-two.tpl": "registry v1",
		}))
	}))
	t.Cleanup(srv.Close)

	cacheDir := t.TempDir()
	m := templateregistry.NewManagerWithPaths(filepath.Join(t.TempDir(), "registries.json"), cacheDir)
	if err := m.Add("acme", srv.URL, "", "v1", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Pull("acme", "multi"); err != nil {
		t.Fatalf("Pull: %v", err)
	}

	overrideDir := t.TempDir()
	overridePath := filepath.Join(overrideDir, "testdata", "multi-one.tpl")
	if err := os.MkdirAll(filepath.Dir(overridePath), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(overridePath, []byte("override one"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	root := t.TempDir()
	got, err := ResolveTemplateProvenance(multiEmbedFS, "multi", overrideDir, cacheDir, []string{"acme"}, root)
	if err != nil {
		t.Fatalf("ResolveTemplateProvenance: %v", err)
	}
	sources, err := provenance.ParseAll(got)
	if err != nil {
		t.Fatalf("ParseAll(%q): %v", got, err)
	}
	if len(sources) != 2 {
		t.Fatalf("sources = %+v, want override and registry", sources)
	}
	kinds := map[provenance.Kind]bool{}
	for _, source := range sources {
		kinds[source.Kind] = true
	}
	if !kinds[provenance.KindOverride] || !kinds[provenance.KindRegistry] {
		t.Errorf("sources = %+v, want both override and registry tiers", sources)
	}
}
