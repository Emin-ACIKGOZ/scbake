package templateregistry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRedactURL is a regression test for SCB-034: registry URLs may embed
// credentials and must be stripped before they are printed or logged.
func TestRedactURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"strips user and password", "https://user:pass@host/x", "https://host/x"},
		{"strips username only", "https://user@host:8443/x", "https://host:8443/x"},
		{"preserves plain url", "https://host/a/b", "https://host/a/b"},
		{"preserves query without credentials", "https://host/x?q=1", "https://host/x?q=1"},
		{
			"redacts credential query params",
			"https://user:pass@host/x?token=abc&foo=bar",
			"https://host/x?foo=bar&token=REDACTED",
		},
		{"unparseable url becomes placeholder", "http://[::1", "[invalid registry URL]"},
		{"opaque userinfo becomes placeholder", "user:pass@host/x", "[invalid registry URL]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactURL(tt.in)
			if got != tt.want {
				t.Errorf("RedactURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
			for _, secret := range []string{"pass", "abc"} {
				if strings.Contains(got, secret) {
					t.Errorf("RedactURL(%q) = %q still leaks %q", tt.in, got, secret)
				}
			}
		})
	}
}

// TestRedactURL_FragmentsAndVendorQueryKeys covers credential carriers that the
// exact-key allowlist missed: URL fragments (OAuth implicit-flow tokens) and
// vendor-specific query parameters such as AWS pre-signed URL signatures.
func TestRedactURL_FragmentsAndVendorQueryKeys(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		secrets []string
	}{
		{"fragment token", "https://host/x#access_token=FRAGSECRET", []string{"FRAGSECRET", "access_token"}},
		{"aws signature", "https://host/x?X-Amz-Signature=AWSSECRET", []string{"AWSSECRET"}},
		{"short sig", "https://host/x?sig=SIGSECRET", []string{"SIGSECRET"}},
		{"key param", "https://host/x?key=KEYSECRET", []string{"KEYSECRET"}},
		{"credential param", "https://host/x?credential=CREDSECRET", []string{"CREDSECRET"}},
		{"fragment and userinfo", "https://user:pass@host/x#token=FRAGSECRET", []string{"FRAGSECRET", "user:pass"}},
		{"oauth code", "https://host/x?code=CODESECRET", []string{"CODESECRET"}},
		{"session id", "https://host/x?session=SESSIONSECRET", []string{"SESSIONSECRET"}},
		{"jwt", "https://host/x?jwt=JWTSECRET", []string{"JWTSECRET"}},
		{"sas token", "https://host/x?SAS=SASSECRET", []string{"SASSECRET"}},
		{"malformed query with semicolon", "https://host/x?token=SEMISECRET;v=1", []string{"SEMISECRET"}},
		{"malformed escape", "https://host/x?code=CODESECRET&x=%zz", []string{"CODESECRET"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactURL(tt.in)
			for _, secret := range tt.secrets {
				if strings.Contains(got, secret) {
					t.Errorf("RedactURL(%q) = %q still leaks %q", tt.in, got, secret)
				}
			}
		})
	}
}

func TestAddAndList(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)

	if err := m.Add("acme", "https://templates.acme.com/v1", "", "", ""); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	registries := m.List()
	if len(registries) != 1 {
		t.Fatalf("expected 1 registry, got %d", len(registries))
	}
	if registries[0].Name != "acme" {
		t.Errorf("expected name 'acme', got %q", registries[0].Name)
	}
	if registries[0].URL != "https://templates.acme.com/v1" {
		t.Errorf("expected URL 'https://templates.acme.com/v1', got %q", registries[0].URL)
	}
	if registries[0].Token != "" {
		t.Errorf("expected empty token, got %q", registries[0].Token)
	}
}

func TestAddDuplicate(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)

	if err := m.Add("acme", "https://templates.acme.com/v1", "", "", ""); err != nil {
		t.Fatalf("first Add failed: %v", err)
	}
	if err := m.Add("acme", "https://other.com/v1", "", "", ""); err == nil {
		t.Fatal("expected error for duplicate registry name")
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)

	if err := m.Add("acme", "https://templates.acme.com/v1", "", "", ""); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if err := m.Add("internal", "https://templates.internal/v1", "", "", ""); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	if err := m.Remove("acme"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}

	registries := m.List()
	if len(registries) != 1 {
		t.Fatalf("expected 1 registry after removal, got %d", len(registries))
	}
	if registries[0].Name != "internal" {
		t.Errorf("expected remaining registry 'internal', got %q", registries[0].Name)
	}
}

func TestRemoveNotFound(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)

	if err := m.Remove("nonexistent"); err == nil {
		t.Fatal("expected error when removing non-existent registry")
	}
}

func TestListEmpty(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)

	registries := m.List()
	if len(registries) != 0 {
		t.Fatalf("expected empty list, got %d", len(registries))
	}
}

func TestPersistenceAcrossManagers(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	m1 := NewManagerWithPaths(configPath, cacheDir)
	if err := m1.Add("acme", "https://templates.acme.com/v1", "tok_abc", "1.0.0", "template"); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	m2 := NewManagerWithPaths(configPath, cacheDir)
	if err := m2.load(); err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	registries := m2.List()
	if len(registries) != 1 {
		t.Fatalf("expected 1 registry after reload, got %d", len(registries))
	}
	if registries[0].Name != "acme" {
		t.Errorf("expected 'acme', got %q", registries[0].Name)
	}
	if registries[0].Token != "tok_abc" {
		t.Errorf("expected token 'tok_abc', got %q", registries[0].Token)
	}
	if registries[0].Version != "1.0.0" {
		t.Errorf("expected version '1.0.0', got %q", registries[0].Version)
	}
	if registries[0].Subdirectory != "template" {
		t.Errorf("expected subdirectory 'template', got %q", registries[0].Subdirectory)
	}
}

func TestAddWithAllFields(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	if err := m.Add("acme", "https://templates.acme.com/v1", "tok_xyz", "2.0.0", "scbake-template"); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	r := m.Get("acme")
	if r == nil {
		t.Fatal("Get returned nil")
	}
	if r.URL != "https://templates.acme.com/v1" {
		t.Errorf("expected URL, got %q", r.URL)
	}
	if r.Token != "tok_xyz" {
		t.Errorf("expected token 'tok_xyz', got %q", r.Token)
	}
	if r.Version != "2.0.0" {
		t.Errorf("expected version '2.0.0', got %q", r.Version)
	}
	if r.Subdirectory != "scbake-template" {
		t.Errorf("expected subdirectory 'scbake-template', got %q", r.Subdirectory)
	}
}

func TestSetToken(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	if err := m.Add("acme", "https://templates.acme.com/v1", "", "", ""); err != nil {
		t.Fatalf("Add failed: %v", err)
	}

	if err := m.SetToken("acme", "new_token"); err != nil {
		t.Fatalf("SetToken failed: %v", err)
	}

	r := m.Get("acme")
	if r == nil {
		t.Fatal("Get returned nil after SetToken")
	}
	if r.Token != "new_token" {
		t.Errorf("expected 'new_token', got %q", r.Token)
	}

	// Verify persistence
	m2 := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	if err := m2.load(); err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	r2 := m2.Get("acme")
	if r2.Token != "new_token" {
		t.Errorf("persisted token expected 'new_token', got %q", r2.Token)
	}
}

func TestSetTokenNotFound(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	if err := m.SetToken("nonexistent", "token"); err == nil {
		t.Fatal("expected error for SetToken on non-existent registry")
	}
}

func TestGetNotFound(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	if r := m.Get("nonexistent"); r != nil {
		t.Fatalf("expected nil, got %+v", r)
	}
}

func TestCacheDir(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "mycache")
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), cacheDir)

	if m.CacheDir() != cacheDir {
		t.Errorf("expected cache dir %q, got %q", cacheDir, m.CacheDir())
	}

	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Error("cache dir should not be created by CacheDir() getter")
	}
}

func TestTemplateCachePath(t *testing.T) {
	result := TemplateCachePath("/cache", "acme", "go-api")
	expected := filepath.Join("/cache", "acme", "go-api")
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

// TestValidateName covers the single-path-segment validator used for registry,
// template, and project names.
func TestValidateName(t *testing.T) {
	valid := []string{"acme", "go-api", "a", "A1._-", "my project"}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"a/b",
		`a\b`,
		"/abs",
		`C:\abs`,
		"../evil",
		"bad\x00name",
		"bad\nname",
		"colon:name",
		"CON",
		"nul",
		"COM1",
		"LPT9",
		"trailing.",
		"trailing ",
		".. ",
	}
	for _, name := range invalid {
		if err := ValidateName(name); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", name)
		}
	}
}

// TestAddRejectsTraversalRegistryName is a regression test for SCB-010: a
// traversal registry name must be rejected before it is stored, so it can never
// be joined into a cache path that escapes the cache root.
func TestAddRejectsTraversalRegistryName(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	for _, name := range []string{"../evil", "..", "a/b", "/abs"} {
		if err := m.Add(name, "https://example.com/v1", "", "", ""); err == nil {
			t.Errorf("Add(%q) = nil, want error for traversal registry name", name)
		}
	}
}

// TestAddRejectsTraversalSubdirectory is a regression test for SCB-011: a
// --subdirectory value that is absolute or contains ".." must be rejected.
func TestAddRejectsTraversalSubdirectory(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	for _, sub := range []string{"../..", "..", "nested/../../etc", "/abs", `..\..`, ".. ", "template/CON"} {
		if err := m.Add("acme", "https://example.com/v1", "", "", sub); err == nil {
			t.Errorf("Add with subdirectory %q = nil, want error", sub)
		}
	}

	// A legitimate relative (possibly multi-segment) subdirectory is accepted.
	if err := m.Add("acme", "https://example.com/v1", "", "", "template/nested"); err != nil {
		t.Errorf("Add with valid subdirectory failed: %v", err)
	}
}

// TestListPreservesInsertionOrder is a regression test for SCB-021: the
// registry list (and therefore the resolution precedence) must preserve the
// order registries were added rather than sorting by name.
func TestListPreservesInsertionOrder(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))

	if err := m.Add("zeta", "https://zeta.example/v1", "", "", ""); err != nil {
		t.Fatalf("Add zeta failed: %v", err)
	}
	if err := m.Add("alpha", "https://alpha.example/v1", "", "", ""); err != nil {
		t.Fatalf("Add alpha failed: %v", err)
	}

	list := m.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 registries, got %d", len(list))
	}
	if list[0].Name != "zeta" || list[1].Name != "alpha" {
		t.Fatalf("expected insertion order [zeta alpha], got [%s %s]", list[0].Name, list[1].Name)
	}
}

// TestTemplateCachePathRejectsTraversal is a regression test for SCB-010:
// TemplateCachePath must never build a path outside the cache root from a
// traversal registry or template name.
func TestTemplateCachePathRejectsTraversal(t *testing.T) {
	for _, tc := range []struct{ registry, template string }{
		{"../evil", "go-api"},
		{"acme", "../../evil"},
		{"..", ".."},
		{"a/b", "c"},
	} {
		if got := TemplateCachePath("/cache", tc.registry, tc.template); got != "" {
			t.Errorf("TemplateCachePath(/cache, %q, %q) = %q, want empty", tc.registry, tc.template, got)
		}
	}
}

// TestAddReloadsConfigBeforeSave is a regression test for issue #256: a manager
// whose in-memory config is stale (another process added a registry after it
// loaded) must not overwrite that registry when it saves.
func TestAddReloadsConfigBeforeSave(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	m1 := NewManagerWithPaths(configPath, cacheDir)
	m2 := NewManagerWithPaths(configPath, cacheDir)
	if err := m1.load(); err != nil {
		t.Fatalf("load m1: %v", err)
	}
	if err := m2.load(); err != nil {
		t.Fatalf("load m2: %v", err)
	}
	if err := m1.Add("first", "https://example.com/1", "", "", ""); err != nil {
		t.Fatalf("Add first: %v", err)
	}
	if err := m2.Add("second", "https://example.com/2", "", "", ""); err != nil {
		t.Fatalf("Add second: %v", err)
	}

	check := NewManagerWithPaths(configPath, cacheDir)
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := len(check.List()); got != 2 {
		t.Fatalf("expected 2 registries after adds from two managers, got %d", got)
	}
}

// TestConcurrentAddsKeepEveryRegistry checks the lock across independent
// managers: every add must survive, and the file must stay valid JSON.
func TestConcurrentAddsKeepEveryRegistry(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	const n = 32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m := NewManagerWithPaths(configPath, cacheDir)
			errs <- m.Add(fmt.Sprintf("r%d", i), fmt.Sprintf("https://example.com/%d", i), "", "", "")
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Add: %v", err)
		}
	}

	check := NewManagerWithPaths(configPath, cacheDir)
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := len(check.List()); got != n {
		t.Fatalf("expected %d registries after concurrent adds, got %d", n, got)
	}
}

// TestSavePreservesSymlinkAndMode checks that saving writes through a symlinked
// config and keeps the existing file mode.
func TestSavePreservesSymlinkAndMode(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.json")
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(realPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Chmod after creating the file: WriteFile applies the umask, so 0640 could
	// otherwise come out as 0600 under a restrictive umask.
	if err := os.Chmod(realPath, 0o640); err != nil { //nolint:gosec // 0640 is the non-default mode this test checks is preserved
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, configPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	fi, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config symlink was replaced by a regular file")
	}
	data, err := os.ReadFile(realPath) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("symlink target not updated: %s", data)
	}
	assertSavedFileMode(t, realPath)
}

func newReadOnlySymlinkedConfig(t *testing.T) (string, string, string, []byte) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	dir := t.TempDir()
	roDir := filepath.Join(dir, "ro")
	if err := os.Mkdir(roDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(roDir, "real.json")
	original := []byte(`{"registries":[]}`)
	if err := os.WriteFile(realPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "registries.json")
	if err := os.Symlink(realPath, configPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) }) //nolint:gosec // restore test directory permissions
	return dir, realPath, configPath, original
}

func assertReadOnlySymlinkedConfigUnchanged(t *testing.T, realPath, configPath string, original []byte) {
	t.Helper()
	data, err := os.ReadFile(realPath) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, original) {
		t.Fatalf("target bytes changed: %s", data)
	}
	fi, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config symlink was replaced")
	}
	if target, err := os.Readlink(configPath); err != nil || target != realPath {
		t.Fatalf("symlink target changed: %q (err %v), want %q", target, err, realPath)
	}
}

// TestSaveSymlinkedConfigInReadOnlyDirRefusesWithoutChange checks that a config
// whose target sits in a read-only directory is refused with a clear error
// before anything is written: the target bytes, the symlink, and the in-memory
// config are all left as they were.
func TestSaveSymlinkedConfigInReadOnlyDirRefusesWithoutChange(t *testing.T) {
	dir, realPath, configPath, original := newReadOnlySymlinkedConfig(t)
	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil {
		t.Fatal("Add into read-only dir succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "not writable") {
		t.Fatalf("error %q does not say the directory is not writable", err)
	}
	if got := len(m.config.Registries); got != 0 {
		t.Fatalf("in-memory config not restored after failed save: %d registries", got)
	}

	assertReadOnlySymlinkedConfigUnchanged(t, realPath, configPath, original)
}

// TestSaveDanglingSymlinkCreatesTarget checks that a config symlink whose target
// does not exist yet is saved through, creating the target, as os.WriteFile did.
func TestSaveDanglingSymlinkCreatesTarget(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.json")
	configPath := filepath.Join(dir, "registries.json")
	if err := os.Symlink(realPath, configPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add through dangling symlink: %v", err)
	}
	fi, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dangling config symlink was replaced by a regular file")
	}
	data, err := os.ReadFile(realPath) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("target not created: %v", err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("created target missing registry: %s", data)
	}
}

// TestAddIgnoresStaleLockFile checks that a lock file left behind by a crashed
// process, old and unheld, does not block a mutation.
func TestAddIgnoresStaleLockFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	lockPath := configPath + ".lock"
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}

	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	start := time.Now()
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add with stale lock file: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= configLockTimeout {
		t.Fatalf("Add waited %v on a stale lock file", elapsed)
	}
}

// TestAddTimesOutWhileLockHeld checks that a live holder of the config lock is
// respected: a second mutation waits, then fails with a timeout, and leaves the
// config unchanged.
func TestAddTimesOutWhileLockHeld(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")

	prev := configLockTimeout
	configLockTimeout = 200 * time.Millisecond
	t.Cleanup(func() { configLockTimeout = prev })

	holder, err := acquireConfigLock(configPath)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	err = m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("Add while lock held: got %v, want timeout", err)
	}
	if err := holder.release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("config written while lock was held: %v", statErr)
	}

	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add after release: %v", err)
	}
}

// assertSavedFileMode checks that path still has the 0640 mode it was created with.
func assertSavedFileMode(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Windows exposes only a read-only bit, so Stat reports 0666 for a
		// writable file whatever mode it was created with; POSIX mode bits
		// cannot be checked there.
		return
	}
	ti, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if ti.Mode().Perm() != 0o640 {
		t.Fatalf("file mode changed: got %v, want 0640", ti.Mode().Perm())
	}
}

// makeDirReadOnly removes write permission from dir for the rest of the test,
// so a save into it fails at the temp-file step while existing files stay
// readable and writable by their owner.
func makeDirReadOnly(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	if err := os.Chmod(dir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restore test directory permissions
}

// TestAddRollsBackInMemoryConfigWhenSaveFails checks that a failed save leaves
// both the in-memory config and the file as they were before the Add.
func TestAddRollsBackInMemoryConfigWhenSaveFails(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add alpha: %v", err)
	}

	makeDirReadOnly(t, dir)
	if err := m.Add("beta", "https://example.com/b", "", "", ""); err == nil {
		t.Fatal("Add into read-only dir succeeded, want an error")
	}
	if got := m.List(); len(got) != 1 || got[0].Name != "alpha" {
		t.Fatalf("in-memory config not restored after failed save: %+v", got)
	}
	check := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := check.List(); len(got) != 1 || got[0].Name != "alpha" {
		t.Fatalf("file changed by failed save: %+v", got)
	}
}

// TestRemoveRestoresCacheWhenSaveFails checks that when the config save fails
// after the cache was staged aside, the cached templates are moved back and the
// registry stays configured.
func TestRemoveRestoresCacheWhenSaveFails(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	m := NewManagerWithPaths(configPath, cacheDir)
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add alpha: %v", err)
	}
	cached := filepath.Join(cacheDir, "alpha", "tmpl.txt")
	if err := os.MkdirAll(filepath.Dir(cached), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}

	makeDirReadOnly(t, dir)
	err := m.Remove("alpha")
	if err == nil {
		t.Fatal("Remove with read-only config dir succeeded, want an error")
	}
	if strings.Contains(err.Error(), "restoring cached templates") {
		t.Fatalf("cache restore failed too: %v", err)
	}
	if got := m.List(); len(got) != 1 || got[0].Name != "alpha" {
		t.Fatalf("in-memory config not restored: %+v", got)
	}
	data, err := os.ReadFile(cached) //nolint:gosec // test-controlled path
	if err != nil || string(data) != "cached" {
		t.Fatalf("cached template not restored in place: %q, %v", data, err)
	}
}

// TestAddAfterRemoveInAnotherManagerReloads checks that a manager whose config
// was loaded before another manager removed a registry reloads under the lock,
// so re-adding the same name succeeds instead of failing on a stale copy.
func TestAddAfterRemoveInAnotherManagerReloads(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	m1 := NewManagerWithPaths(configPath, cacheDir)
	if err := m1.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add alpha: %v", err)
	}
	stale := NewManagerWithPaths(configPath, cacheDir)
	if err := stale.load(); err != nil {
		t.Fatalf("load stale: %v", err)
	}
	if err := m1.Remove("alpha"); err != nil {
		t.Fatalf("Remove alpha: %v", err)
	}
	if err := stale.Add("alpha", "https://example.com/a2", "", "", ""); err != nil {
		t.Fatalf("Add alpha after another manager removed it: %v", err)
	}

	check := NewManagerWithPaths(configPath, cacheDir)
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := check.List()
	if len(got) != 1 || got[0].Name != "alpha" || got[0].URL != "https://example.com/a2" {
		t.Fatalf("expected only alpha with the re-added URL, got %+v", got)
	}
}

// TestReaderNeverSeesPartialConfig checks that a reader polling the config file
// while writers add registries always sees a complete JSON document.
// readConfigUntilStop re-reads the config until stop is closed and returns the
// first read or parse failure. A missing file is retried, since the first save
// creates it.
func readConfigUntilStop(configPath string, stop <-chan struct{}) error {
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		data, err := os.ReadFile(configPath) //nolint:gosec // test-controlled path
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		var cfg Config
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("reader saw a partial config: %w: %q", err, data)
		}
	}
}

func TestReaderNeverSeesPartialConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	const writers, addsPerWriter = 4, 8
	stop := make(chan struct{})
	readErr := make(chan error, 1)
	go func() { readErr <- readConfigUntilStop(configPath, stop) }()

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			m := NewManagerWithPaths(configPath, cacheDir)
			for j := 0; j < addsPerWriter; j++ {
				if err := m.Add(fmt.Sprintf("r%d-%d", w, j), "https://example.com/x", "", "", ""); err != nil {
					t.Errorf("Add r%d-%d: %v", w, j, err)
				}
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	if err := <-readErr; err != nil {
		t.Fatal(err)
	}

	check := NewManagerWithPaths(configPath, cacheDir)
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := len(check.List()); got != writers*addsPerWriter {
		t.Fatalf("expected %d registries, got %d", writers*addsPerWriter, got)
	}
}

// TestSaveRefusesHardLinkedConfig checks that a config with another hard link
// is refused before anything is written. A rename would give this name a new
// inode and leave the other link holding the old config.
func TestSaveRefusesHardLinkedConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hard-link count is not checked on Windows")
	}
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.json")
	configPath := filepath.Join(dir, "registries.json")
	original := []byte(`{"registries":[]}`)
	if err := os.WriteFile(realPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(realPath, configPath); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil || !strings.Contains(err.Error(), "hard links") {
		t.Fatalf("Add into hard-linked config: got %v, want a hard-link refusal", err)
	}
	if got := len(m.config.Registries); got != 0 {
		t.Fatalf("in-memory config not restored: %d registries", got)
	}
	for _, p := range []string{realPath, configPath} {
		data, err := os.ReadFile(p) //nolint:gosec // test-controlled path
		if err != nil || !bytes.Equal(data, original) {
			t.Fatalf("%s changed: %q, %v", p, data, err)
		}
	}
}

// TestConfigLockFallsBackToReadOnlyLockFile checks that a user who can only
// read the lock sidecar still takes the lock, so a shared config stays
// serializable when the sidecar's mode does not grant write access.
func TestConfigLockFallsBackToReadOnlyLockFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permission bits")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	lockPath := configPath + ".lock"
	if err := os.WriteFile(lockPath, nil, 0o444); err != nil { //nolint:gosec // deliberately read-only lock sidecar
		t.Fatal(err)
	}

	m := NewManagerWithPaths(configPath, filepath.Join(dir, "cache"))
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add with read-only lock sidecar: %v", err)
	}
}

// TestRegistryErrorsEscapeControlCharacters checks that a lock-path error shows
// the directory with its control characters escaped, never raw.
func TestRegistryErrorsEscapeControlCharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("control characters in directory names are not portable to Windows")
	}
	dir := filepath.Join(t.TempDir(), "bad\x1b[31mdir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Skipf("cannot create directory with control characters: %v", err)
	}
	makeDirReadOnly(t, dir)

	m := NewManagerWithPaths(filepath.Join(dir, "registries.json"), filepath.Join(dir, "cache"))
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil {
		t.Fatal("Add into read-only dir succeeded, want an error")
	}
	if strings.ContainsRune(err.Error(), '\x1b') {
		t.Fatalf("error contains a raw ESC byte: %q", err.Error())
	}
	if !strings.Contains(err.Error(), `\x1b`) {
		t.Fatalf("error does not show the escaped path: %q", err.Error())
	}
}
