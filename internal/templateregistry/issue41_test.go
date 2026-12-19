// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/testutil"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func issue41Pin(t *testing.T, files map[string]string) string {
	t.Helper()
	return treePinForFiles(t, files)
}

func issue41Pull(t *testing.T, m *Manager, baseURL, pin string) {
	t.Helper()
	if err := m.AddWithPins("acme", baseURL, "", "", "", map[string]string{"go-api": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
}

// TestIssue41_PullRequiresTrustedPinAndPersistsFirstPin verifies that the first
// pull cannot accept a self-computed digest: it requires an explicit
// out-of-band digest (or preconfigured pin), verifies the extracted tree
// against it, persists the pin, and enforces it on later pulls.
//
//nolint:cyclop // assertion-heavy regression
func TestIssue41_PullRequiresTrustedPinAndPersistsFirstPin(t *testing.T) {
	files := map[string]string{"main.go.tpl": "trusted body"}
	pin := issue41Pin(t, files)
	var served atomic.Value
	served.Store("trusted body")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		content, _ := served.Load().(string)
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"main.go.tpl": content}))
	}))
	defer srv.Close()

	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	if err := m.Add("acme", srv.URL, "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	_, err := m.PullContext(context.Background(), "acme", "go-api")
	if err == nil {
		t.Fatal("pull without trusted pin succeeded")
	}
	for _, want := range []string{
		"no trusted sha256 pin",
		"--sha256",
		"scbake template pin go-api --registry acme --sha256 <digest>",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing-pin error missing %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "template registry add") {
		t.Errorf("missing-pin error suggests duplicate-rejecting registry add: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("pull without pin made %d requests, want 0", requests.Load())
	}
	if _, statErr := os.Stat(TemplateCachePath(m.CacheDir(), "acme", "go-api")); !os.IsNotExist(statErr) {
		t.Fatalf("pull without pin created cache: %v", statErr)
	}

	fetched, err := m.PullContextWithDigest(context.Background(), "acme", "go-api", pin)
	if err != nil {
		t.Fatalf("PullContextWithDigest: %v", err)
	}
	if !fetched || requests.Load() != 1 {
		t.Fatalf("first pinned pull fetched=%v requests=%d, want true/1", fetched, requests.Load())
	}
	if got := m.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("persisted pin = %q, want %q", got, pin)
	}

	// Later pulls use the stored pin and a valid cache without a network request.
	fetched, err = m.PullContext(context.Background(), "acme", "go-api")
	if err != nil || fetched || requests.Load() != 1 {
		t.Fatalf("cached pull fetched=%v requests=%d err=%v", fetched, requests.Load(), err)
	}

	// Supplying a different digest cannot silently rotate trust.
	other := issue41Pin(t, map[string]string{"main.go.tpl": "new body"})
	_, err = m.PullContextWithDigest(context.Background(), "acme", "go-api", other)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatched supplied pin error = %v, want mismatch rejection", err)
	}
	if got := m.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("pin changed after mismatch: %q", got)
	}
	if requests.Load() != 1 {
		t.Fatalf("mismatched pin made network request: %d", requests.Load())
	}

	// A cached tree is still served under the stored pin even if server changes.
	served.Store("attacker body")
	fetched, err = m.PullContext(context.Background(), "acme", "go-api")
	if err != nil || fetched || requests.Load() != 1 {
		t.Fatalf("cached pull after server change fetched=%v requests=%d err=%v", fetched, requests.Load(), err)
	}
}

// TestIssue41_PullRejectsArchiveContentMismatchBeforeCaching covers a
// compromised/MITM registry serving content that does not match the trusted
// pin: nothing is cached, manifest is not recorded, and any existing trusted
// cache remains untouched.
//
//nolint:cyclop // assertion-heavy regression
func TestIssue41_PullRejectsArchiveContentMismatchBeforeCaching(t *testing.T) {
	trustedFiles := map[string]string{"main.go.tpl": "trusted body"}
	trustedPin := issue41Pin(t, trustedFiles)
	attackerPin := issue41Pin(t, map[string]string{"main.go.tpl": "attacker body"})
	var served atomic.Value
	served.Store("attacker body")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		content, _ := served.Load().(string)
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"main.go.tpl": content}))
	}))
	defer srv.Close()

	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go-api": trustedPin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}

	if err := m.Pull("acme", "go-api"); err == nil {
		t.Fatal("pull of content not matching trusted pin succeeded")
	} else if !strings.Contains(err.Error(), "does not match pinned sha256") {
		t.Fatalf("mismatch error = %v", err)
	}
	cacheDir := TemplateCachePath(m.CacheDir(), "acme", "go-api")
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("rejected content was cached: %v", err)
	}
	if _, err := os.Stat(TemplateManifestPath(m.CacheDir(), "acme", "go-api")); !os.IsNotExist(err) {
		t.Fatalf("rejected content recorded a manifest: %v", err)
	}

	// Establish a valid cache, then rotate to a new pin whose content is not
	// what the server actually serves. The old trusted cache stays intact.
	served.Store("trusted body")
	if err := m.Pin("acme", "go-api", trustedPin); err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("valid pinned pull: %v", err)
	}
	oldBytes, err := os.ReadFile(filepath.Join(cacheDir, "main.go.tpl")) //nolint:gosec // test temp directory
	if err != nil {
		t.Fatalf("reading trusted cache: %v", err)
	}
	if err := m.Pin("acme", "go-api", attackerPin); err != nil {
		t.Fatalf("rotate pin: %v", err)
	}
	served.Store("malicious body")
	if err := m.Pull("acme", "go-api"); err == nil {
		t.Fatal("pull with rotated pin accepted mismatched server body")
	}
	newBytes, err := os.ReadFile(filepath.Join(cacheDir, "main.go.tpl")) //nolint:gosec // test temp directory
	if err != nil {
		t.Fatalf("reading cache after failed rotate pull: %v", err)
	}
	if string(newBytes) != string(oldBytes) {
		t.Fatalf("failed repull replaced existing cache: got %q, want %q", newBytes, oldBytes)
	}

	// Rotated pin no longer accepts the old cached tree on resolution.
	policy := RegistryPolicy{Name: "acme", URL: srv.URL, Pins: map[string]string{"go-api": attackerPin}}
	if got, _ := ResolveCacheEntryWithPolicies(m.CacheDir(), "go-api", "main.go.tpl", []RegistryPolicy{policy}); got != "" {
		t.Fatalf("old cache resolved under rotated pin: %q", got)
	}

	served.Store("attacker body")
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("pull after server serves pinned content: %v", err)
	}
	policy = RegistryPolicy{Name: "acme", URL: srv.URL, Pins: map[string]string{"go-api": attackerPin}}
	if got, _ := ResolveCacheEntryWithPolicies(m.CacheDir(), "go-api", "main.go.tpl", []RegistryPolicy{policy}); got == "" {
		t.Fatal("newly pinned verified cache did not resolve")
	}
}

// TestIssue41_CacheManifestNameMismatchIsPullPlanMissAndRepaired covers review
// finding 2: cacheIsValid must enforce manifest name binding so a cache whose
// manifest names another template is a pull/plan miss and is re-fetched.
//
//nolint:cyclop // assertion-heavy regression
func TestIssue41_CacheManifestNameMismatchIsPullPlanMissAndRepaired(t *testing.T) {
	files := map[string]string{"main.go.tpl": testTrusted}
	pin := issue41Pin(t, files)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	defer srv.Close()

	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	issue41Pull(t, m, srv.URL, pin)
	if requests.Load() != 1 {
		t.Fatalf("seed requests = %d, want 1", requests.Load())
	}

	manifestPath := TemplateManifestPath(m.CacheDir(), "acme", "go-api")
	raw, err := os.ReadFile(manifestPath) //nolint:gosec // test temp directory
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	var mf map[string]any
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	mf["name"] = "other"
	corrupted, _ := json.Marshal(mf)
	if err := os.WriteFile(manifestPath, corrupted, 0o600); err != nil {
		t.Fatalf("rewriting manifest name: %v", err)
	}

	plan, err := m.PlanPull("acme", "go-api")
	if err != nil {
		t.Fatalf("PlanPull: %v", err)
	}
	if plan.Cached {
		t.Fatal("name-mismatched cache reported as cached in PlanPull")
	}
	if _, err := m.PullContext(context.Background(), "acme", "go-api"); err != nil {
		t.Fatalf("PullContext: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("pull did not re-fetch name-mismatched cache: requests=%d, want 2", requests.Load())
	}
	restored, err := readCacheManifest(manifestPath)
	if err != nil {
		t.Fatalf("reading repaired manifest: %v", err)
	}
	if restored.Name != "go-api" {
		t.Fatalf("repaired manifest name = %q, want go-api", restored.Name)
	}
	plan, err = m.PlanPull("acme", "go-api")
	if err != nil || !plan.Cached {
		t.Fatalf("repaired cache should be a plan hit: plan=%+v err=%v", plan, err)
	}
}

// TestIssue41_ResolutionEnforcesPinVersionSourceAndForgedManifest covers review
// findings 1 and 4 at resolution: a self-consistent sibling manifest is not
// enough; the trusted pin, template name, configured version, and download
// source must all match before cached content is rendered.
func TestIssue41_ResolutionEnforcesPinVersionSourceAndForgedManifest(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	registryName := "acme"
	tplDir := filepath.Join(cacheDir, registryName, "go-api")
	writeTestFile(t, filepath.Join(tplDir, "main.go.tpl"), "trusted")
	baseURL := "https://acme.example/v1"
	writeValidManifestFor(t, tplDir, "go-api", "v1", baseURL)
	trustedPin, err := hashTree(tplDir)
	if err != nil {
		t.Fatalf("hashTree: %v", err)
	}
	basePolicy := RegistryPolicy{Name: registryName, URL: baseURL, Version: "v1", Pins: map[string]string{"go-api": trustedPin}}
	resolve := func(policy RegistryPolicy) string {
		got, _ := ResolveCacheEntryWithPolicies(cacheDir, "go-api", "main.go.tpl", []RegistryPolicy{policy})
		return got
	}
	if got := resolve(basePolicy); got != filepath.Join(tplDir, "main.go.tpl") {
		t.Fatalf("matching policy did not resolve: %q", got)
	}

	noPin := basePolicy
	noPin.Pins = map[string]string{}
	if got := resolve(noPin); got != "" {
		t.Errorf("unpinned policy resolved: %q", got)
	}
	wrongPin := basePolicy
	wrongPin.Pins = map[string]string{"go-api": issue41Pin(t, map[string]string{"main.go.tpl": "other"})}
	if got := resolve(wrongPin); got != "" {
		t.Errorf("wrong pin resolved: %q", got)
	}
	wrongVersion := basePolicy
	wrongVersion.Version = "v2"
	if got := resolve(wrongVersion); got != "" {
		t.Errorf("version change resolved stale cache: %q", got)
	}
	wrongURL := basePolicy
	wrongURL.URL = "https://acme.example/v2"
	if got := resolve(wrongURL); got != "" {
		t.Errorf("URL change resolved stale cache: %q", got)
	}

	// Simulate an attacker who controls the cache root and rewrites both the
	// tree and a self-consistent sibling manifest after changing content.
	writeTestFile(t, filepath.Join(tplDir, "main.go.tpl"), "attacker")
	attackerPin, err := hashTree(tplDir)
	if err != nil {
		t.Fatalf("hashTree attacker: %v", err)
	}
	source := cacheSourceKey(registryDownloadURL(baseURL, "v1", "go-api"))
	if err := writeCacheManifest(tplDir+manifestSuffix, "go-api", attackerPin, "v1", source); err != nil {
		t.Fatalf("writing forged manifest: %v", err)
	}
	if got := resolve(basePolicy); got != "" {
		t.Fatalf("forged cache tree+manifest resolved under trusted pin: %q", got)
	}
}

func TestIssue41_ConfigPinValidationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	if err := m.AddWithPins("acme", "https://acme.example/v1", "", "", "", map[string]string{"go-api": "not-a-digest"}); err == nil {
		t.Fatal("AddWithPins accepted invalid digest")
	}
	if err := m.Add("acme", "https://acme.example/v1", "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	bad := strings.Repeat("A", 64)
	if err := m.Pin("acme", "go-api", bad); err == nil {
		t.Fatal("Pin accepted uppercase digest")
	}
	pin := issue41Pin(t, map[string]string{"main.go.tpl": "x"})
	if err := m.Pin("acme", "go-api", pin); err != nil {
		t.Fatalf("Pin: %v", err)
	}
	reloaded := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	if err := reloaded.load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := reloaded.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("persisted pin = %q, want %q", got, pin)
	}
}

// TestIssue41_LegacyResolveCacheEntryUsesConfiguredPins verifies the name-only
// resolver fallback cannot bypass pin enforcement and works only with matching
// pins in the default registry config.
func TestIssue41_LegacyResolveCacheEntryUsesConfiguredPins(t *testing.T) {
	home := t.TempDir()
	for _, env := range []struct{ key, value string }{
		{"HOME", home},
		{"USERPROFILE", home},
		{"XDG_CONFIG_HOME", filepath.Join(home, "config")},
		{"XDG_CACHE_HOME", filepath.Join(home, "cache")},
		{"AppData", filepath.Join(home, "AppData")},
		{"LocalAppData", filepath.Join(home, "LocalAppData")},
	} {
		t.Setenv(env.key, env.value)
	}

	files := map[string]string{"main.go.tpl": testTrusted}
	pin := issue41Pin(t, files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	t.Cleanup(srv.Close)
	m, err := NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go-api": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	if err := m.Pull("acme", "go-api"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	got, registry := ResolveCacheEntry(m.CacheDir(), "go-api", "main.go.tpl", []string{"acme"})
	if got == "" || registry != "acme" {
		t.Fatalf("legacy resolver with configured pin = (%q, %q), want cached path/acme", got, registry)
	}
	if got, _ := ResolveCacheEntry(m.CacheDir(), "go-api", "main.go.tpl", nil); got != "" {
		t.Fatalf("legacy resolver accepted empty allowlist: %q", got)
	}
}

// TestIssue41_PinDurabilityWarningCommitted verifies Manager.Pin preserves the
// committed pin and reports a DurabilityWarning when the post-rename directory
// fsync fails.
func TestIssue41_PinDurabilityWarningCommitted(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)
	if err := m.Add("acme", "https://acme.example/v1", "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	originalSync := syncConfigDirAfterRename
	t.Cleanup(func() { syncConfigDirAfterRename = originalSync })
	syncConfigDirAfterRename = func(string) error { return errors.New("simulated directory sync failure") }

	pin := issue41Pin(t, map[string]string{"main.go.tpl": "trusted"})
	err := m.Pin("acme", "go-api", pin)
	var warning *DurabilityWarning
	if !errors.As(err, &warning) {
		t.Fatalf("Pin error = %v, want DurabilityWarning", err)
	}
	if got := m.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("in-memory pin after warning = %q, want %q", got, pin)
	}
	reloaded := NewManagerWithPaths(configPath, cacheDir)
	if err := reloaded.load(); err != nil {
		t.Fatalf("reload after warning: %v", err)
	}
	if got := reloaded.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("persisted pin after warning = %q, want %q", got, pin)
	}
}

// TestIssue41_ConcurrentFirstPinDoesNotOverwriteRotation blocks a first pinned
// pull during download, rotates the pin via another manager, then lets the pull
// finish: the stale first-pin install must fail as a conflict instead of
// overwriting the explicit rotation or promoting cache content.
func TestIssue41_ConcurrentFirstPinDoesNotOverwriteRotation(t *testing.T) {
	files := map[string]string{"main.go.tpl": "trusted body"}
	pin1 := issue41Pin(t, files)
	pin2 := issue41Pin(t, map[string]string{"main.go.tpl": "rotated body"})
	archive := testutil.CreateTarGz(files)
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-releaseCh
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m1 := NewManagerWithPaths(configPath, cacheDir)
	if err := m1.Add("acme", srv.URL, "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := m1.PullContextWithDigest(context.Background(), "acme", "go-api", pin1)
		errCh <- err
	}()
	<-started

	m2 := NewManagerWithPaths(configPath, cacheDir)
	if err := m2.Pin("acme", "go-api", pin2); err != nil {
		t.Fatalf("concurrent Pin: %v", err)
	}
	release()
	pullErr := <-errCh
	if pullErr == nil {
		t.Fatal("stale first-pin pull succeeded over concurrent rotation")
	}
	for _, want := range []string{"already pinned", pin2, "refusing to overwrite"} {
		if !strings.Contains(pullErr.Error(), want) {
			t.Errorf("conflict error missing %q: %v", want, pullErr)
		}
	}
	if got := m2.Get("acme").Pins["go-api"]; got != pin2 {
		t.Fatalf("concurrent rotation was overwritten: pin=%q, want %q", got, pin2)
	}
	if _, statErr := os.Stat(TemplateCachePath(cacheDir, "acme", "go-api")); !os.IsNotExist(statErr) {
		t.Fatalf("conflicted pull promoted cache content: %v", statErr)
	}
}

// TestIssue41_FirstPinRejectsChangedRegistrySource verifies a first-pin install
// fails if the registry URL/version/subdirectory changed while the download was
// in flight.
func TestIssue41_FirstPinRejectsChangedRegistrySource(t *testing.T) {
	files := map[string]string{"main.go.tpl": "trusted body"}
	pin := issue41Pin(t, files)
	archive := testutil.CreateTarGz(files)
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-releaseCh
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m1 := NewManagerWithPaths(configPath, cacheDir)
	if err := m1.Add("acme", srv.URL, "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := m1.PullContextWithDigest(context.Background(), "acme", "go-api", pin)
		errCh <- err
	}()
	<-started

	m2 := NewManagerWithPaths(configPath, cacheDir)
	if err := m2.Remove("acme"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := m2.Add("acme", "https://other.example/v1", "", "", ""); err != nil {
		t.Fatalf("re-Add: %v", err)
	}
	release()
	pullErr := <-errCh
	if pullErr == nil || !strings.Contains(pullErr.Error(), "changed while pulling") {
		t.Fatalf("source-change pull error = %v, want source change rejection", pullErr)
	}
	if got := m2.Get("acme").Pins["go-api"]; got != "" {
		t.Fatalf("pin installed despite registry source change: %q", got)
	}
	if _, statErr := os.Stat(TemplateCachePath(cacheDir, "acme", "go-api")); !os.IsNotExist(statErr) {
		t.Fatalf("source-changed pull promoted cache content: %v", statErr)
	}
}

// TestIssue41_HashTemplateTreeRejectsUnusableInputs verifies template digest
// rejects regular files, empty directories, missing paths, and symlink inputs
// that could otherwise produce a plausible but unusable pin.
//
//nolint:cyclop // assertion matrix over file, empty dir, missing path, symlink, valid dir
func TestIssue41_HashTemplateTreeRejectsUnusableInputs(t *testing.T) {
	base := t.TempDir()
	filePath := filepath.Join(base, "Cargo.toml")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	emptyDir := filepath.Join(base, "empty")
	if err := os.MkdirAll(filepath.Join(emptyDir, "nested"), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if _, err := HashTemplateTree(filePath); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("regular file error = %v, want not a directory", err)
	}
	if _, err := HashTemplateTree(emptyDir); err == nil || !strings.Contains(err.Error(), "no regular files") {
		t.Errorf("empty dir error = %v, want no regular files", err)
	}
	if _, err := HashTemplateTree(filepath.Join(base, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing path error = %v, want fs.ErrNotExist", err)
	}

	linkPath := filepath.Join(base, "link")
	if err := os.Symlink(emptyDir, linkPath); err != nil {
		t.Skipf("symlinks unsupported on this platform: %v", err)
	}
	if _, err := HashTemplateTree(linkPath); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlink error = %v, want symlink rejection", err)
	}

	valid := filepath.Join(base, "valid")
	writeTestFile(t, filepath.Join(valid, "main.go.tpl"), "package main")
	if _, err := HashTemplateTree(valid); err != nil {
		t.Errorf("valid template directory rejected: %v", err)
	}
}

// TestIssue41_FirstPinDurabilityWarningStillReportsFetched verifies a fresh
// download that succeeds and promotes cache content even when persisting the
// first pin returns a committed DurabilityWarning: fetched must be true, the
// warning must be preserved, and the promoted cache must resolve.
//
//nolint:cyclop // assertion-heavy durability warning and cache promotion regression
func TestIssue41_FirstPinDurabilityWarningStillReportsFetched(t *testing.T) {
	files := map[string]string{"main.go.tpl": testTrusted}
	pin := issue41Pin(t, files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), cacheDir)
	if err := m.Add("acme", srv.URL, "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	originalSync := syncConfigDirAfterRename
	t.Cleanup(func() { syncConfigDirAfterRename = originalSync })
	syncConfigDirAfterRename = func(string) error { return errors.New("simulated directory sync failure") }

	fetched, err := m.PullContextWithDigest(context.Background(), "acme", "go-api", pin)
	if !fetched {
		t.Fatalf("fetched = false after successful cache promotion; err=%v", err)
	}
	var warning *DurabilityWarning
	if !errors.As(err, &warning) {
		t.Fatalf("pull error = %v, want committed DurabilityWarning", err)
	}
	if got := m.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("persisted pin = %q, want %q", got, pin)
	}
	cachedFile := filepath.Join(TemplateCachePath(cacheDir, "acme", "go-api"), "main.go.tpl")
	if content, readErr := os.ReadFile(cachedFile); readErr != nil || string(content) != testTrusted { //nolint:gosec // test temp directory
		t.Fatalf("promoted cache unreadable: err=%v content=%q", readErr, content)
	}
	if _, statErr := os.Stat(TemplateManifestPath(cacheDir, "acme", "go-api")); statErr != nil {
		t.Fatalf("promoted cache missing manifest: %v", statErr)
	}
	policy := NewRegistryPolicy(*m.Get("acme"))
	if got, _ := ResolveCacheEntryWithPolicies(cacheDir, "go-api", "main.go.tpl", []RegistryPolicy{policy}); got != cachedFile {
		t.Fatalf("promoted cache resolved to %q, want %q", got, cachedFile)
	}

	// The next pull is a clean cache hit; the pin is already stored.
	fetched, err = m.PullContext(context.Background(), "acme", "go-api")
	if err != nil || fetched {
		t.Fatalf("follow-up pull fetched=%v err=%v, want cached hit", fetched, err)
	}
}

// TestIssue41_DeepNestedTemplateTreeDigestAndPull verifies HashTemplateTree and
// pull validation share deep recursive acceptance: a template file nested at
// depth >=3 computes a digest that a pinned pull accepts, caches, and resolves.
func TestIssue41_DeepNestedTemplateTreeDigestAndPull(t *testing.T) {
	files := map[string]string{
		"a/b/c/d.tpl": "deep content",
		"top.tpl":     "top content",
	}
	fixture := t.TempDir()
	for name, content := range files {
		writeTestFile(t, filepath.Join(fixture, filepath.FromSlash(name)), content)
	}
	pin, err := HashTemplateTree(fixture)
	if err != nil {
		t.Fatalf("HashTemplateTree deep nested fixture: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	defer srv.Close()
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), cacheDir)
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go-api": pin}); err != nil {
		t.Fatalf("AddWithPins: %v", err)
	}
	fetched, err := m.PullContext(context.Background(), "acme", "go-api")
	if err != nil || !fetched {
		t.Fatalf("deep nested pinned pull fetched=%v err=%v", fetched, err)
	}
	policy := NewRegistryPolicy(*m.Get("acme"))
	got, registry := ResolveCacheEntryWithPolicies(cacheDir, "go-api", "a/b/c/d.tpl", []RegistryPolicy{policy})
	want := filepath.Join(TemplateCachePath(cacheDir, "acme", "go-api"), "a", "b", "c", "d.tpl")
	if got != want || registry != "acme" {
		t.Fatalf("deep nested resolution = (%q, %q), want (%q, %q)", got, registry, want, "acme")
	}
}

// TestIssue41_PlanPullDisclosesPendingCachedPinInstall verifies PlanPullWithDigest
// reports a pending first-pin install on a cached hit without writing config,
// stays quiet when the pin already matches or conflicts, and that the real
// cached pull then persists the pin without downloading.
//
//nolint:cyclop // assertion-heavy plan/real pin installation matrix
func TestIssue41_PlanPullDisclosesPendingCachedPinInstall(t *testing.T) {
	files := map[string]string{"main.go.tpl": testTrusted}
	pin := issue41Pin(t, files)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	defer srv.Close()

	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)
	issue41Pull(t, m, srv.URL, pin)
	if requests.Load() != 1 {
		t.Fatalf("seed requests = %d, want 1", requests.Load())
	}

	// Matching stored pin: cached hit, no config mutation planned.
	plan, err := m.PlanPullWithDigest("acme", "go-api", pin)
	if err != nil || !plan.Cached || plan.PinToInstall != "" {
		t.Fatalf("plan with stored matching pin = %+v, err=%v", plan, err)
	}

	// Simulate a cache populated before a pin was persisted in config.
	m.mu.Lock()
	m.config.Registries[0].Pins = nil
	saveErr := m.save()
	m.mu.Unlock()
	if saveErr != nil {
		t.Fatalf("saving config without pin: %v", saveErr)
	}
	plan, err = m.PlanPullWithDigest("acme", "go-api", pin)
	if err != nil || !plan.Cached || plan.PinToInstall != pin {
		t.Fatalf("cached plan with pending pin = %+v, err=%v, want Cached+PinToInstall", plan, err)
	}
	before, err := os.ReadFile(configPath) //nolint:gosec // test temp directory
	if err != nil {
		t.Fatalf("reading config after plan: %v", err)
	}
	if strings.Contains(string(before), pin) {
		t.Fatalf("PlanPullWithDigest wrote pending pin into config")
	}
	if requests.Load() != 1 {
		t.Fatalf("PlanPullWithDigest made network request: %d", requests.Load())
	}

	// A conflicting stored pin is an error, not a planned overwrite.
	otherPin := issue41Pin(t, map[string]string{"main.go.tpl": "other"})
	if err := m.Pin("acme", "go-api", otherPin); err != nil {
		t.Fatalf("Pin other: %v", err)
	}
	if _, err := m.PlanPullWithDigest("acme", "go-api", pin); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("conflicting pin plan error = %v, want mismatch rejection", err)
	}

	// Reset to the pre-pin cached state and verify the real cached pull
	// persists the pin without downloading.
	m.mu.Lock()
	m.config.Registries[0].Pins = nil
	saveErr = m.save()
	m.mu.Unlock()
	if saveErr != nil {
		t.Fatalf("resetting pin: %v", saveErr)
	}
	fetched, err := m.PullContextWithDigest(context.Background(), "acme", "go-api", pin)
	if err != nil || fetched {
		t.Fatalf("real cached pull fetched=%v err=%v, want cached hit", fetched, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("real cached pull made network request: %d", requests.Load())
	}
	reloaded := NewManagerWithPaths(configPath, cacheDir)
	if err := reloaded.load(); err != nil {
		t.Fatalf("reload after cached pull: %v", err)
	}
	if got := reloaded.Get("acme").Pins["go-api"]; got != pin {
		t.Fatalf("real cached pull pin = %q, want %q", got, pin)
	}
}

// TestIssue41_PlanPullMissAndSourceMismatchDoNotClaimCachedPin reports pending
// first-pin install for a miss while never claiming a ready cache hit, and
// canInstallFirstPin rejects expected-source mismatches.
func TestIssue41_PlanPullMissAndSourceMismatchDoNotClaimCachedPin(t *testing.T) {
	files := map[string]string{"main.go.tpl": testTrusted}
	pin := issue41Pin(t, files)
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), cacheDir)
	if err := m.Add("acme", "https://acme.example/v1", "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	plan, err := m.PlanPullWithDigest("acme", "go-api", pin)
	if err != nil {
		t.Fatalf("PlanPullWithDigest miss: %v", err)
	}
	if plan.Cached || plan.PinToInstall != pin {
		t.Fatalf("miss plan = %+v, want non-cached with PinToInstall", plan)
	}
	if got := m.Get("acme").Pins["go-api"]; got != "" {
		t.Fatalf("plan wrote pin %q", got)
	}
	pr := pullRequest{
		registryName: "acme", templateName: "go-api",
		registryURL: "https://other.example/v1", pin: pin, persistPin: true,
	}
	if m.canInstallFirstPin(pr) {
		t.Fatal("canInstallFirstPin accepted registry source mismatch")
	}
}
