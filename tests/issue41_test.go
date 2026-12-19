// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/util/fileutil"
	"strings"
	"sync"
	"testing"

	"scbake/internal/testutil"
)

// TestIssue41_RegistryBuildFileOverrideWarnsCLI covers the real apply and
// dry-run paths: a pulled registry override that changes the Makefile warns on
// stderr while still generating the overridden file.
func TestIssue41_RegistryBuildFileOverrideWarnsCLI(t *testing.T) {
	work := issue138Setup(t)
	const marker = "REGISTRY_MAKEFILE_MARKER"
	files := map[string]string{
		"makefile.tpl": "all:\n\t@echo " + marker + "\n",
	}
	pin := templateTreeDigest(t, files)
	archive := testutil.CreateTarGz(files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "makefile.tar.gz") {
			_, _ = w.Write(archive)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	issue138MustRun(t, "template", "registry", "add", "team", srv.URL)
	issue138MustRun(t, "template", "pull", "makefile", "--registry", "team", "--sha256", pin)

	stdout, stderr, err := issue138RunCLISplit(t, "new", "issue41-project", "--with", "makefile")
	if err != nil {
		t.Fatalf("new failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if strings.Count(stderr, "overrides build-file template") != 1 {
		t.Fatalf("new warning count = %d, want 1:\n%s", strings.Count(stderr, "overrides build-file template"), stderr)
	}
	for _, want := range []string{"Warning:", `registry "team"`, "makefile", "makefile.tpl", "Makefile", "review the generated file"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("new stderr missing %q:\n%s", want, stderr)
		}
	}
	projectPath := filepath.Join(work, "issue41-project")
	content, err := fileutil.SafeReadFile(projectPath, "Makefile")
	if err != nil {
		t.Fatalf("reading generated Makefile: %v", err)
	}
	if !strings.Contains(string(content), marker) {
		t.Errorf("generated Makefile did not use the registry override")
	}

	_, dryStderr, err := issue138RunCLISplit(t, "apply", "--dry-run", "--with", "makefile", projectPath)
	if err != nil {
		t.Fatalf("apply --dry-run failed: %v\nstderr:\n%s", err, dryStderr)
	}
	if strings.Count(dryStderr, "overrides build-file template") != 1 {
		t.Fatalf("dry-run warning count = %d, want 1:\n%s", strings.Count(dryStderr, "overrides build-file template"), dryStderr)
	}
}

// TestIssue41_RegistryNonBuildOverrideDoesNotWarn ensures an ordinary
// non-build template override stays quiet.
func TestIssue41_RegistryNonBuildOverrideDoesNotWarn(t *testing.T) {
	work := issue138Setup(t)
	files := map[string]string{
		".editorconfig.tpl": "root = true\n# registry editorconfig\n",
	}
	pin := templateTreeDigest(t, files)
	archive := testutil.CreateTarGz(files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "editorconfig.tar.gz") {
			_, _ = w.Write(archive)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	issue138MustRun(t, "template", "registry", "add", "team", srv.URL)
	issue138MustRun(t, "template", "pull", "editorconfig", "--registry", "team", "--sha256", pin)
	stdout, stderr, err := issue138RunCLISplit(t, "new", "issue41-editor", "--with", "editorconfig")
	if err != nil {
		t.Fatalf("new failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if strings.Contains(stderr, "overrides build-file template") {
		t.Errorf("unexpected build-file warning:\n%s", stderr)
	}
	if _, err := fileutil.SafeReadFile(filepath.Join(work, "issue41-editor"), ".editorconfig"); err != nil {
		t.Fatalf("reading .editorconfig: %v", err)
	}
}

// TestIssue41_MismatchedRegistryContentRejectedBeforeApply covers the
// high-severity trust path end to end: a registry archive that does not match
// the out-of-band pinned tree digest is rejected before caching, never reaches
// a generated build file, and cached tampering falls back to the built-in.
//
//nolint:cyclop // assertion-heavy regression
func TestIssue41_MismatchedRegistryContentRejectedBeforeApply(t *testing.T) {
	work := issue138Setup(t)
	const trustedMarker = "TRUSTED_PINNED_MAKEFILE"
	const attackerMarker = "ATTACKER_MAKEFILE"
	trustedFiles := map[string]string{"makefile.tpl": "all:\n\t@echo " + trustedMarker + "\n"}
	attackerFiles := map[string]string{"makefile.tpl": "all:\n\t@echo " + attackerMarker + "\n"}
	trustedPin := templateTreeDigest(t, trustedFiles)

	var serve atomicBoolean
	archiveFor := func(files map[string]string) []byte { return testutil.CreateTarGz(files) }
	trustedArchive := archiveFor(trustedFiles)
	attackerArchive := archiveFor(attackerFiles)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "makefile.tar.gz") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if serve.get() {
			_, _ = w.Write(trustedArchive)
			return
		}
		_, _ = w.Write(attackerArchive)
	}))
	t.Cleanup(srv.Close)

	issue138MustRun(t, "template", "registry", "add", "team", srv.URL, "--pin", "makefile="+trustedPin)
	if _, stderr, err := issue138RunCLISplit(t, "template", "pull", "makefile", "--registry", "team"); err == nil {
		t.Fatal("pull of content not matching trusted pin succeeded")
	} else if !strings.Contains(stderr, "does not match pinned sha256") {
		t.Fatalf("mismatch stderr missing actionable error:\n%s", stderr)
	}
	cacheDir := issue138RegistryCacheDir(t, "team")
	if _, err := os.Stat(filepath.Join(cacheDir, "makefile")); !os.IsNotExist(err) {
		t.Fatalf("rejected content was cached: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "makefile.manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected content recorded a manifest: %v", err)
	}

	// Applying uses the built-in template and emits no build-file override warning.
	stdout, stderr, err := issue138RunCLISplit(t, "new", "issue41-rejected", "--with", "makefile")
	if err != nil {
		t.Fatalf("new after rejected pull: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if strings.Contains(stderr, "overrides build-file template") {
		t.Errorf("unexpected override warning after rejected pull:\n%s", stderr)
	}
	content, err := fileutil.SafeReadFile(filepath.Join(work, "issue41-rejected"), "Makefile")
	if err != nil {
		t.Fatalf("reading built-in Makefile: %v", err)
	}
	if strings.Contains(string(content), attackerMarker) {
		t.Fatalf("attacker content reached generated Makefile")
	}

	// Once the registry serves the pinned content, pull succeeds and apply warns.
	serve.set(true)
	issue138MustRun(t, "template", "pull", "makefile", "--registry", "team")
	stdout, stderr, err = issue138RunCLISplit(t, "new", "issue41-trusted", "--with", "makefile")
	if err != nil {
		t.Fatalf("new with trusted override: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stderr, "overrides build-file template") {
		t.Errorf("missing build-file override warning:\n%s", stderr)
	}
	content, err = fileutil.SafeReadFile(filepath.Join(work, "issue41-trusted"), "Makefile")
	if err != nil || !strings.Contains(string(content), trustedMarker) {
		t.Fatalf("trusted pinned override not applied: err=%v content=%q", err, content)
	}

	// Tampering with the cached tree (even with the sibling manifest unchanged)
	// makes resolution fall back to built-in instead of rendering attacker data.
	cachedFile := filepath.Join(cacheDir, "makefile", "makefile.tpl")
	if err := os.WriteFile(cachedFile, []byte("all:\n\t@echo "+attackerMarker+"\n"), 0o600); err != nil {
		t.Fatalf("tampering cache: %v", err)
	}
	stdout, stderr, err = issue138RunCLISplit(t, "new", "issue41-tampered", "--with", "makefile")
	if err != nil {
		t.Fatalf("new after tampered cache: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	content, err = fileutil.SafeReadFile(filepath.Join(work, "issue41-tampered"), "Makefile")
	if err != nil || strings.Contains(string(content), attackerMarker) {
		t.Fatalf("tampered cached template reached output: err=%v content=%q", err, content)
	}
}

// TestIssue41_RegistrySourceChangeInvalidatesCache verifies that changing a
// registry's configured URL makes an existing cached override inert until it is
// re-pulled and matches the pinned digest, addressing review finding 4.
//
//nolint:cyclop // assertion-heavy regression
func TestIssue41_RegistrySourceChangeInvalidatesCache(t *testing.T) {
	work := issue138Setup(t)
	const marker = "PINNED_EDITORCONFIG"
	files := map[string]string{".editorconfig.tpl": "root = true\n# " + marker + "\n"}
	pin := templateTreeDigest(t, files)
	archive := testutil.CreateTarGz(files)
	newServer := func() *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, ".tar.gz") {
				_, _ = w.Write(archive)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	first, second := newServer(), newServer()
	issue138MustRun(t, "template", "registry", "add", "team", first.URL, "--pin", "editorconfig="+pin)
	issue138MustRun(t, "template", "pull", "editorconfig", "--registry", "team")
	issue138MustRun(t, "new", "issue41-before", "--with", "editorconfig")
	content, err := fileutil.SafeReadFile(filepath.Join(work, "issue41-before"), ".editorconfig")
	if err != nil || !strings.Contains(string(content), marker) {
		t.Fatalf("initial pinned override not applied: err=%v content=%q", err, content)
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir: %v", err)
	}
	configPath := filepath.Join(configDir, "scbake", "registries.json")
	raw, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
	if err != nil {
		t.Fatalf("reading registry config: %v", err)
	}
	updated := strings.Replace(string(raw), first.URL, second.URL, 1)
	if updated == string(raw) {
		t.Fatalf("registry config did not contain first URL: %s", raw)
	}
	if err := os.WriteFile(configPath, []byte(updated), 0o600); err != nil { //nolint:gosec // test-controlled config path
		t.Fatalf("rewriting registry config: %v", err)
	}

	// Existing cached content is now stale for the new source URL and must not
	// be rendered; the built-in template is used until a verified re-pull.
	issue138MustRun(t, "new", "issue41-after-url", "--with", "editorconfig")
	content, err = fileutil.SafeReadFile(filepath.Join(work, "issue41-after-url"), ".editorconfig")
	if err != nil || strings.Contains(string(content), marker) {
		t.Fatalf("stale URL cache was still rendered: err=%v content=%q", err, content)
	}
	issue138MustRun(t, "template", "pull", "editorconfig", "--registry", "team")
	issue138MustRun(t, "new", "issue41-repulled", "--with", "editorconfig")
	content, err = fileutil.SafeReadFile(filepath.Join(work, "issue41-repulled"), ".editorconfig")
	if err != nil || !strings.Contains(string(content), marker) {
		t.Fatalf("re-pulled override not applied: err=%v content=%q", err, content)
	}
}

// atomicBoolean is a tiny test toggle safe for concurrent HTTP handlers.
type atomicBoolean struct {
	mu sync.Mutex
	v  bool
}

func (b *atomicBoolean) get() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.v
}

func (b *atomicBoolean) set(v bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.v = v
}
