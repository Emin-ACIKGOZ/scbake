// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestIssue256StaleManagersDoNotLoseAdd is the deterministic regression: two
// managers load the same config, then both add a registry. Before the fix the
// second save overwrote the first manager's addition with its stale snapshot.
func TestIssue256StaleManagersDoNotLoseAdd(t *testing.T) {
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
		t.Fatalf("expected 2 registries after adds from two stale managers, got %d", got)
	}
}

// TestIssue256ConcurrentAddsKeepEveryRegistry verifies 32 concurrent managers
// serialize their read-modify-write cycles and leave valid JSON.
func TestIssue256ConcurrentAddsKeepEveryRegistry(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")

	const n = 32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m := NewManagerWithPaths(configPath, "")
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

	data, err := readConfigFile(configPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("config is not valid JSON after concurrent adds: %v", err)
	}
	if got := len(cfg.Registries); got != n {
		t.Fatalf("expected %d registries after concurrent adds, got %d", n, got)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256ConcurrentReadersNeverSeePartialJSON runs readers while writers
// atomically replace the config and requires every snapshot to parse.
//
//nolint:cyclop // end-to-end scenario setup and assertions
func TestIssue256ConcurrentReadersNeverSeePartialJSON(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	seed := NewManagerWithPaths(configPath, "")
	if err := seed.Add("seed", "https://example.com/seed", "", "", ""); err != nil {
		t.Fatalf("seed Add: %v", err)
	}

	const (
		writers       = 4
		addsPerWriter = 8
		readers       = 4
	)
	var done atomic.Bool
	var wg sync.WaitGroup
	errs := make(chan error, writers+readers)

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for j := 0; j < addsPerWriter; j++ {
				m := NewManagerWithPaths(configPath, "")
				name := fmt.Sprintf("w%d-r%d", w, j)
				if err := m.Add(name, "https://example.com/"+name, "", "", ""); err != nil {
					errs <- fmt.Errorf("writer Add: %w", err)
					return
				}
			}
		}(w)
	}
	go func() {
		wg.Wait()
		done.Store(true)
	}()

	var readerWG sync.WaitGroup
	for r := 0; r < readers; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				data, err := readConfigFile(configPath)
				if err != nil {
					errs <- fmt.Errorf("reader read: %w", err)
					return
				}
				var cfg Config
				if err := json.Unmarshal(data, &cfg); err != nil {
					errs <- fmt.Errorf("reader saw invalid JSON %q: %w", data, err)
					return
				}
				if len(cfg.Registries) == 0 {
					errs <- errors.New("reader saw an empty config after the seed add")
					return
				}
				if done.Load() {
					return
				}
			}
		}()
	}

	readerWG.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256AddAndRemovePreservesAdd covers the concurrent add+remove lost
// update: a remove that loaded before the add must reload before saving so the
// new registry survives.
//
//nolint:cyclop // end-to-end scenario setup and assertions
func TestIssue256AddAndRemovePreservesAdd(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")

	setup := NewManagerWithPaths(configPath, cacheDir)
	if err := setup.Add("old", "https://example.com/old", "", "", ""); err != nil {
		t.Fatalf("Add old: %v", err)
	}
	if err := setup.Add("keep", "https://example.com/keep", "", "", ""); err != nil {
		t.Fatalf("Add keep: %v", err)
	}

	adder := NewManagerWithPaths(configPath, cacheDir)
	remover := NewManagerWithPaths(configPath, cacheDir)
	if err := adder.load(); err != nil {
		t.Fatalf("load adder: %v", err)
	}
	if err := remover.load(); err != nil {
		t.Fatalf("load remover: %v", err)
	}

	if err := adder.Add("new", "https://example.com/new", "", "", ""); err != nil {
		t.Fatalf("Add new: %v", err)
	}
	if err := remover.Remove("old"); err != nil {
		t.Fatalf("Remove old: %v", err)
	}

	check := NewManagerWithPaths(configPath, cacheDir)
	if err := check.load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := map[string]bool{}
	for _, r := range check.List() {
		got[r.Name] = true
	}
	if !got["new"] {
		t.Fatal("simultaneous remove lost the add")
	}
	if !got["keep"] {
		t.Fatal("remove lost the unrelated registry keep")
	}
	if got["old"] {
		t.Fatal("remove did not remove old")
	}
}

// TestIssue256SymlinkRelativeTargetUsesRealParent checks that saving through a
// symlink resolves a relative "../" target against the real containing
// directory instead of lexically collapsing the parent path to a decoy file.
//
//nolint:cyclop // end-to-end scenario setup and assertions
func TestIssue256SymlinkRelativeTargetUsesRealParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	linkTargetDir := filepath.Join(realDir, "sub")
	if err := os.MkdirAll(linkTargetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realTarget := filepath.Join(realDir, "sibling.json")
	if err := os.WriteFile(realTarget, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(realTarget, 0o640); err != nil { //nolint:gosec // non-default mode checked by the test
		t.Fatal(err)
	}
	decoy := filepath.Join(root, "sibling.json")
	decoyData := []byte(`{"registries":[{"name":"decoy","url":"https://decoy.example"}]}`)
	if err := os.WriteFile(decoy, decoyData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../sibling.json", filepath.Join(linkTargetDir, "registries.json")); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(root, "alias")
	if err := os.Symlink(linkTargetDir, aliasDir); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(aliasDir, "registries.json")

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	info, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config symlink was replaced by a regular file")
	}
	data, err := os.ReadFile(realTarget) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("real symlink target not updated: %s", data)
	}
	decoyAfter, err := os.ReadFile(decoy) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if string(decoyAfter) != string(decoyData) {
		t.Fatalf("write followed lexical parent and overwrote decoy: %s", decoyAfter)
	}
	assertConfigMode(t, realTarget, 0o640)
}

// TestIssue256DanglingSymlinkSaveCreatesTarget verifies a dangling symlink is
// preserved and the save creates the resolved target.
func TestIssue256DanglingSymlinkSaveCreatesTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "links")
	if err := os.MkdirAll(linkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(realDir, "created.json")
	configPath := filepath.Join(linkDir, "registries.json")
	if err := os.Symlink("../real/created.json", configPath); err != nil {
		t.Fatal(err)
	}

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add through dangling symlink: %v", err)
	}
	info, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dangling symlink was replaced by a regular file")
	}
	data, err := os.ReadFile(target) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("resolved target was not created: %v", err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("target missing added registry: %s", data)
	}
}

// TestIssue256SaveSymlinkInReadOnlyDirKeepsLegacyFallback verifies a symlinked
// config whose target file is writable but whose target directory is read-only
// still saves through the in-place fallback, while preserving the symlink.
//
//nolint:cyclop // end-to-end scenario setup and assertions
func TestIssue256SaveSymlinkInReadOnlyDirKeepsLegacyFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	root := t.TempDir()
	roDir := filepath.Join(root, "ro")
	if err := os.Mkdir(roDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(roDir, "real.json")
	if err := os.WriteFile(realPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "registries.json")
	if err := os.Symlink(realPath, configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) }) //nolint:gosec // restore test directory permissions

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add into read-only target dir: %v", err)
	}
	data, err := os.ReadFile(realPath) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("fallback did not update target: %s", data)
	}
	info, err := os.Lstat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced by a regular file")
	}
}

// TestIssue256HardlinkedConfigIsRefused verifies the atomic writer refuses a
// config that shares an inode with another path and leaves that file untouched.
func TestIssue256HardlinkedConfigIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose a hard-link count in this build")
	}
	dir := t.TempDir()
	other := filepath.Join(dir, "outside.json")
	original := []byte(`{"registries":[]}`)
	if err := os.WriteFile(other, original, 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "registries.json")
	if err := os.Link(other, configPath); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	m := NewManagerWithPaths(configPath, "")
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil {
		t.Fatal("Add succeeded on a hard-linked config")
	}
	if !strings.Contains(err.Error(), "hard link") {
		t.Fatalf("Add error = %v, want a hard-link refusal", err)
	}
	data, readErr := os.ReadFile(other) //nolint:gosec // test-controlled path
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != string(original) {
		t.Fatalf("hard-linked outside file was modified: %s", data)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256LockFileUsesConfigMode verifies the lock file applies the config's
// owner/group permission bits explicitly rather than relying on umask, and is
// removed after release.
func TestIssue256LockFileUsesConfigMode(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o660); err != nil { //nolint:gosec // non-default mode checked by the test
		t.Fatal(err)
	}
	m := NewManagerWithPaths(configPath, "")
	lock, err := m.lockConfig()
	if err != nil {
		t.Fatalf("lockConfig: %v", err)
	}
	lockPath := configPath + ".lock"
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(lockPath)
		if statErr != nil {
			t.Fatalf("stat lock: %v", statErr)
		}
		if got := info.Mode().Perm(); got != 0o660 {
			t.Errorf("lock mode = %o, want 660", got)
		}
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock file remained after release: %v", err)
	}
}

// TestIssue256ReadOnlyConfigIsRefused verifies an existing read-only config
// still fails before a temp file is left behind.
func TestIssue256ReadOnlyConfigIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	original := []byte(`{"registries":[]}`)
	if err := os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o400); err != nil {
		t.Fatal(err)
	}
	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err == nil {
		t.Fatal("Add succeeded on a read-only config")
	}
	data, err := os.ReadFile(configPath) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatalf("read-only config was modified: %s", data)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256LockErrorsEscapeControlPaths verifies lock failure messages with
// user-controlled config paths escape terminal controls.
func TestIssue256LockErrorsEscapeControlPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	parent := t.TempDir()
	configDir := filepath.Join(parent, "scbake\u202eevil")
	if err := os.Mkdir(configDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0o700) }) //nolint:gosec // restore test directory permissions

	m := NewManagerWithPaths(filepath.Join(configDir, "registries.json"), "")
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil {
		t.Fatal("Add succeeded in a read-only config directory")
	}
	got := err.Error()
	if strings.ContainsRune(got, '\u202e') {
		t.Errorf("error leaked a raw bidi control: %q", got)
	}
	if !strings.Contains(got, `\u202e`) {
		t.Errorf("error did not escape the control path: %q", got)
	}
}

// TestIssue256ConfigPathSymlinkDotDotUsesKernelOrder verifies an unnormalized
// config path containing "symlink/.." resolves both the save target and lock
// path in kernel order instead of lexically collapsing the alias.
//
//nolint:cyclop // symlink setup, lock location, and save target assertions
func TestIssue256ConfigPathSymlinkDotDotUsesKernelOrder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	subDir := filepath.Join(realDir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	realConfig := filepath.Join(realDir, "registries.json")
	if err := os.WriteFile(realConfig, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(root, "registries.json")
	decoyData := []byte(`{"registries":[{"name":"decoy","url":"https://decoy.example"}]}`)
	if err := os.WriteFile(decoy, decoyData, 0o600); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	configPath := root + sep + "alias" + sep + ".." + sep + "registries.json"

	m := NewManagerWithPaths(configPath, "")
	lock, err := m.lockConfig()
	if err != nil {
		t.Fatalf("lockConfig: %v", err)
	}
	realLock := realConfig + ".lock"
	if _, statErr := os.Stat(realLock); statErr != nil {
		t.Errorf("lock file not created at kernel-order sibling %s: %v", realLock, statErr)
	}
	decoyLock := decoy + ".lock"
	if _, statErr := os.Stat(decoyLock); !os.IsNotExist(statErr) {
		t.Errorf("decoy lock file was created at %s: %v", decoyLock, statErr)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}

	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add through symlink/.. path: %v", err)
	}
	realData, err := readConfigFile(realConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(realData), "alpha") {
		t.Fatalf("real config was not updated: %s", realData)
	}
	decoyAfter, err := readConfigFile(decoy)
	if err != nil {
		t.Fatal(err)
	}
	if string(decoyAfter) != string(decoyData) {
		t.Fatalf("decoy config was overwritten: %s", decoyAfter)
	}
	assertNoConfigResidue(t, realDir)
	assertNoConfigResidue(t, root)
}

// TestIssue256ConfigPathSymlinkDotDotCreatesResolvedParent verifies creating a
// missing parent directory through an unnormalized symlink/.. path creates the
// kernel-resolved directory and does not leave a stray lexical-order directory.
func TestIssue256ConfigPathSymlinkDotDotCreatesResolvedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	subDir := filepath.Join(realDir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subDir, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	configPath := root + sep + "alias" + sep + ".." + sep + "newdir" + sep + "registries.json"

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add through symlink/.. missing parent: %v", err)
	}
	resolvedConfig := filepath.Join(realDir, "newdir", "registries.json")
	data, err := readConfigFile(resolvedConfig)
	if err != nil {
		t.Fatalf("kernel-resolved config was not created: %v", err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("kernel-resolved config missing alpha: %s", data)
	}
	decoyDir := filepath.Join(root, "newdir")
	if _, statErr := os.Lstat(decoyDir); !os.IsNotExist(statErr) {
		t.Errorf("stray lexical-order directory was created at %s: %v", decoyDir, statErr)
	}
	assertNoConfigResidue(t, filepath.Dir(resolvedConfig))
}

// TestIssue256DirSyncFailureIsNonRollbackWarning verifies a directory-sync
// failure after the replacement rename is reported as a committed warning and
// does not roll back Add, SetToken, or Remove state, while still updating the
// best-effort legacy order file.
//
//nolint:cyclop // add/token/remove warning paths and persistence assertions
func TestIssue256DirSyncFailureIsNonRollbackWarning(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	cacheDir := filepath.Join(dir, "cache")
	seed := NewManagerWithPaths(configPath, cacheDir)
	if err := seed.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("seed Add: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cacheDir, "alpha"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "alpha", "marker"), []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}

	originalSync := syncConfigDirAfterRename
	t.Cleanup(func() { syncConfigDirAfterRename = originalSync })
	syncConfigDirAfterRename = func(string) error { return errors.New("simulated directory sync failure") }

	m := NewManagerWithPaths(configPath, cacheDir)
	err := m.Add("beta", "https://example.com/b", "", "", "")
	var warning *DurabilityWarning
	if !errors.As(err, &warning) {
		t.Fatalf("Add error = %v, want DurabilityWarning", err)
	}
	if len(m.List()) != 2 {
		t.Fatalf("Add rolled back in-memory config: got %d registries", len(m.List()))
	}
	reloaded := NewManagerWithPaths(configPath, cacheDir)
	if err := reloaded.load(); err != nil {
		t.Fatalf("reload after warning: %v", err)
	}
	if len(reloaded.List()) != 2 {
		t.Fatalf("Add was not persisted: got %d registries", len(reloaded.List()))
	}
	if order := readRegistryOrder(cacheDir); len(order) != 2 || order[0] != "alpha" || order[1] != "beta" {
		t.Fatalf("legacy order after warning Add = %v, want [alpha beta]", order)
	}

	err = m.SetToken("beta", "secret-token")
	if !errors.As(err, &warning) {
		t.Fatalf("SetToken error = %v, want DurabilityWarning", err)
	}
	if got := m.Get("beta"); got == nil || got.Token != "secret-token" {
		t.Fatalf("SetToken rolled back in-memory config: %+v", got)
	}
	if err := reloaded.load(); err != nil {
		t.Fatalf("reload after token warning: %v", err)
	}
	if got := reloaded.Get("beta"); got == nil || got.Token != "secret-token" {
		t.Fatalf("SetToken was not persisted: %+v", got)
	}

	err = m.Remove("alpha")
	if !errors.As(err, &warning) {
		t.Fatalf("Remove error = %v, want DurabilityWarning", err)
	}
	if len(m.List()) != 1 || m.List()[0].Name != "beta" {
		t.Fatalf("Remove rolled back in-memory config: %+v", m.List())
	}
	if _, statErr := os.Stat(filepath.Join(cacheDir, "alpha")); !os.IsNotExist(statErr) {
		t.Errorf("removed registry cache was restored after committed warning: %v", statErr)
	}
	if order := readRegistryOrder(cacheDir); len(order) != 1 || order[0] != "beta" {
		t.Fatalf("legacy order after warning Remove = %v, want [beta]", order)
	}
	disk, err := readConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disk), `"alpha"`) || !strings.Contains(string(disk), `"beta"`) {
		t.Fatalf("disk config after warning did not keep beta/remove alpha: %s", disk)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256DirSyncAndEvictionWarningsCombine verifies a committed durability
// warning plus a post-save cache cleanup failure returns both warning types
// while the in-memory and persisted removal state remains committed.
func TestIssue256DirSyncAndEvictionWarningsCombine(t *testing.T) {
	edge138RequireWritableChmod(t)
	configPath, cacheDir, m, _ := edge138ReadOnlyLiveCacheFixture(t)

	originalSync := syncConfigDirAfterRename
	t.Cleanup(func() { syncConfigDirAfterRename = originalSync })
	syncConfigDirAfterRename = func(string) error { return errors.New("simulated directory sync failure") }

	err := m.Remove("team")
	var durability *DurabilityWarning
	var eviction *EvictionWarning
	if !errors.As(err, &durability) {
		t.Fatalf("Remove error = %v, want DurabilityWarning", err)
	}
	if !errors.As(err, &eviction) {
		t.Fatalf("Remove error = %v, want EvictionWarning", err)
	}
	if got := m.List(); len(got) != 1 || got[0].Name != "other" {
		t.Fatalf("in-memory config after combined warnings = %v, want [other]", got)
	}
	reloaded := NewManagerWithPaths(configPath, cacheDir)
	if loadErr := reloaded.load(); loadErr != nil {
		t.Fatalf("reload after combined warnings: %v", loadErr)
	}
	if got := reloaded.List(); len(got) != 1 || got[0].Name != "other" {
		t.Fatalf("persisted config after combined warnings = %v, want [other]", got)
	}
	if order := readRegistryOrder(cacheDir); len(order) != 1 || order[0] != "other" {
		t.Fatalf("legacy order after combined warnings = %v, want [other]", order)
	}
}

// TestIssue256DanglingSymlinkMissingTargetDirFails pins the documented boundary:
// a dangling symlink whose resolved target directory does not exist fails
// without replacing the symlink or writing a config.
func TestIssue256DanglingSymlinkMissingTargetDirFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	linkDir := filepath.Join(root, "links")
	if err := os.MkdirAll(linkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(linkDir, "registries.json")
	if err := os.Symlink("../missing/sub/registries.json", configPath); err != nil {
		t.Fatal(err)
	}

	m := NewManagerWithPaths(configPath, "")
	err := m.Add("alpha", "https://example.com/a", "", "", "")
	if err == nil {
		t.Fatal("Add succeeded through a dangling symlink with a missing target directory")
	}
	info, lstatErr := os.Lstat(configPath)
	if lstatErr != nil {
		t.Fatal(lstatErr)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config symlink was replaced by a regular file")
	}
	if _, statErr := os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(statErr) {
		t.Errorf("missing target directory was unexpectedly created: %v", statErr)
	}
	assertNoConfigResidue(t, linkDir)
}

// assertNoConfigResidue fails if the config lock or a temp file was left behind.
func assertNoConfigResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading config dir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "registries.json.lock" || strings.HasPrefix(name, ".registries.json.tmp-") {
			t.Errorf("leftover config residue %q in %s", name, dir)
		}
	}
}

func assertConfigMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return // Windows exposes only the read-only bit.
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode of %s = %o, want %o", path, got, want)
	}
}
