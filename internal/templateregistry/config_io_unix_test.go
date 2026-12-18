// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package templateregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"scbake/internal/util/filelock"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestIssue256ConfigOwnershipPermissionFailureFallsBackInPlace verifies a
// non-owner group member whose temp file cannot be chowned to the config owner
// falls back to an in-place write that preserves the existing inode metadata
// instead of failing the mutation.
//
//nolint:cyclop // setup, injected failure, and inode/content assertions
func TestIssue256ConfigOwnershipPermissionFailureFallsBackInPlace(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o660); err != nil { //nolint:gosec // group-shared mode under test
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeStat, ok := beforeInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("test requires Unix stat metadata")
	}

	originalPreserve := preserveConfigOwnershipFn
	t.Cleanup(func() { preserveConfigOwnershipFn = originalPreserve })
	preserveConfigOwnershipFn = func(_ *os.File, _ os.FileInfo) error {
		return fmt.Errorf("%w: %w", errConfigOwnershipUnavailable, syscall.EPERM)
	}

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add with ownership mismatch failed: %v", err)
	}

	afterInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	afterStat, ok := afterInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("stat metadata type changed")
	}
	if afterStat.Ino != beforeStat.Ino {
		t.Fatalf("config inode changed (%d -> %d); fallback was not in-place", beforeStat.Ino, afterStat.Ino)
	}
	if got := afterInfo.Mode().Perm(); got != 0o660 {
		t.Fatalf("config mode = %o, want 660", got)
	}
	data, err := readConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("fallback write did not update config: %s", data)
	}
	if got := len(m.List()); got != 1 {
		t.Fatalf("in-memory config rolled back unexpectedly: %d registries", got)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256PreserveConfigOwnershipWrapsPermissionError verifies permission
// failures from chown are classified for the in-place fallback while other
// errors remain ordinary failures.
func TestIssue256PreserveConfigOwnershipWrapsPermissionError(t *testing.T) {
	tmp, err := os.CreateTemp(t.TempDir(), "config-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tmp.Close() })
	tmpInfo, err := tmp.Stat()
	if err != nil {
		t.Fatal(err)
	}
	tmpStat, ok := tmpInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("test requires Unix stat metadata")
	}

	originalChown := configFileChown
	t.Cleanup(func() { configFileChown = originalChown })
	configFileChown = func(_ *os.File, _, _ int) error {
		return &os.PathError{Op: "chown", Path: tmp.Name(), Err: syscall.EPERM}
	}

	old := fakeFileInfo{FileInfo: tmpInfo, stat: &syscall.Stat_t{Uid: tmpStat.Uid + 1, Gid: tmpStat.Gid}}
	err = preserveConfigOwnership(tmp, old)
	if !errors.Is(err, errConfigOwnershipUnavailable) {
		t.Fatalf("preserveConfigOwnership error = %v, want errConfigOwnershipUnavailable", err)
	}
}

// TestIssue256LockOwnershipChangesGroupOnly verifies lock acquisition copies
// the config's group with Chown(-1, gid) instead of attempting an unprivileged
// combined owner/group change that would fail atomically.
func TestIssue256LockOwnershipChangesGroupOnly(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	configInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := configInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("test requires Unix stat metadata")
	}

	originalChown := configLockChown
	t.Cleanup(func() { configLockChown = originalChown })
	var (
		calls  int
		gotUID int
		gotGID int
	)
	configLockChown = func(_ *filelock.Lock, uid, gid int) error {
		calls++
		gotUID = uid
		gotGID = gid
		return nil
	}

	m := NewManagerWithPaths(configPath, "")
	lock, err := m.lockConfig()
	if err != nil {
		t.Fatalf("lockConfig: %v", err)
	}
	if calls != 1 || gotUID != -1 || gotGID != int(stat.Gid) {
		t.Errorf("lock chown calls=%d uid=%d gid=%d, want 1 call with uid=-1 gid=%d", calls, gotUID, gotGID, stat.Gid)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
}

// TestIssue256LockConfigPersistentPermissionFailsBoundedWithCause verifies a
// permanently inaccessible lock file fails after the short permission grace
// period instead of waiting for the full lock timeout, while preserving the
// underlying permission cause in the returned error.
//
//nolint:cyclop // setup, bounded-failure timing, and cause assertions
func TestIssue256LockConfigPersistentPermissionFailsBoundedWithCause(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permission bits")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o660); err != nil { //nolint:gosec // group-shared mode under test
		t.Fatal(err)
	}
	lockPath := configPath + ".lock"
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockPath, 0o600) })

	m := NewManagerWithPaths(configPath, "")
	start := time.Now()
	lock, err := m.lockConfig()
	elapsed := time.Since(start)
	if lock != nil {
		_ = lock.Release()
		t.Fatal("lockConfig returned a lock for a persistent permission failure")
	}
	if err == nil {
		t.Fatal("lockConfig succeeded on a persistently inaccessible lock file")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("lockConfig error = %v, want permission cause", err)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("lockConfig error = %v, want underlying permission message", err)
	}
	if elapsed >= configLockTimeout/2 {
		t.Fatalf("persistent permission failure took %s; want bounded well below %s", elapsed, configLockTimeout)
	}
}

// TestIssue256LockConfigTimeoutWaitsAndReportsContention verifies ordinary
// contention waits for the bounded timeout and reports the last acquisition
// error rather than failing before the timeout or losing the cause.
func TestIssue256LockConfigTimeoutWaitsAndReportsContention(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	seed := NewManagerWithPaths(configPath, "")
	if err := seed.Add("seed", "https://example.com/seed", "", "", ""); err != nil {
		t.Fatalf("seed Add: %v", err)
	}

	holder := NewManagerWithPaths(configPath, "")
	held, err := holder.lockConfig()
	if err != nil {
		t.Fatalf("holder lockConfig: %v", err)
	}
	defer func() { _ = held.Release() }()

	originalTimeout := configLockTimeout
	t.Cleanup(func() { configLockTimeout = originalTimeout })
	const testTimeout = 150 * time.Millisecond
	configLockTimeout = testTimeout

	contender := NewManagerWithPaths(configPath, "")
	start := time.Now()
	lock, err := contender.lockConfig()
	elapsed := time.Since(start)
	if lock != nil {
		_ = lock.Release()
		t.Fatal("contender acquired the lock held by another manager")
	}
	if err == nil {
		t.Fatal("contender succeeded while lock was held")
	}
	if !errors.Is(err, filelock.ErrBusy) {
		t.Fatalf("timeout error = %v, want wrapped ErrBusy contention cause", err)
	}
	if !strings.Contains(err.Error(), "timed out waiting for registry config lock") {
		t.Fatalf("timeout error = %v, want timeout context", err)
	}
	if elapsed < testTimeout {
		t.Fatalf("contender returned after %s, before timeout %s", elapsed, testTimeout)
	}
	if elapsed >= 5*time.Second {
		t.Fatalf("contender timeout took %s, want bounded wait", elapsed)
	}
}

// TestIssue256RenamePermissionFailureFallsBackInPlace verifies a permission
// error from renaming the temp file over an existing config (as in a sticky
// shared directory) falls back to preserving the writable inode in place.
//
//nolint:cyclop // setup, injected rename failure, and inode/content assertions
func TestIssue256RenamePermissionFailureFallsBackInPlace(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o660); err != nil { //nolint:gosec // group-shared mode under test
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeStat, ok := beforeInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("test requires Unix stat metadata")
	}

	originalReplace := replaceConfigFileFn
	t.Cleanup(func() { replaceConfigFileFn = originalReplace })
	replaceConfigFileFn = func(_, target string) error {
		return &os.LinkError{Op: "rename", Old: "tmp", New: target, Err: syscall.EPERM}
	}

	m := NewManagerWithPaths(configPath, "")
	if err := m.Add("alpha", "https://example.com/a", "", "", ""); err != nil {
		t.Fatalf("Add with rename permission failure failed: %v", err)
	}
	afterInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	afterStat, ok := afterInfo.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("stat metadata type changed")
	}
	if afterStat.Ino != beforeStat.Ino {
		t.Fatalf("config inode changed (%d -> %d); rename fallback was not in-place", beforeStat.Ino, afterStat.Ino)
	}
	if got := afterInfo.Mode().Perm(); got != 0o660 {
		t.Fatalf("config mode = %o, want 660", got)
	}
	data, err := readConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alpha") {
		t.Fatalf("fallback write did not update config: %s", data)
	}
	assertNoConfigResidue(t, dir)
}

// TestIssue256RenameFallbackFailures verifies non-permission rename errors are
// not swallowed and a failed in-place fallback is returned to the caller.
//
//nolint:cyclop // two failure-path subtests with cleanup and persistence assertions
func TestIssue256RenameFallbackFailures(t *testing.T) {
	t.Run("non-permission rename error", func(t *testing.T) {
		dir := t.TempDir()
		configPath := filepath.Join(dir, "registries.json")
		original := []byte(`{"registries":[]}`)
		if err := os.WriteFile(configPath, original, 0o600); err != nil {
			t.Fatal(err)
		}
		originalReplace := replaceConfigFileFn
		t.Cleanup(func() { replaceConfigFileFn = originalReplace })
		replaceConfigFileFn = func(_, target string) error {
			return &os.LinkError{Op: "rename", Old: "tmp", New: target, Err: syscall.EIO}
		}
		m := NewManagerWithPaths(configPath, "")
		if err := m.Add("alpha", "https://example.com/a", "", "", ""); err == nil {
			t.Fatal("Add succeeded despite non-permission rename failure")
		}
		data, err := readConfigFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(original) {
			t.Fatalf("non-permission rename failure modified config: %s", data)
		}
		assertNoConfigResidue(t, dir)
	})

	t.Run("failed in-place fallback", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores permission bits")
		}
		dir := t.TempDir()
		configPath := filepath.Join(dir, "registries.json")
		original := []byte(`{"registries":[]}`)
		if err := os.WriteFile(configPath, original, 0o600); err != nil {
			t.Fatal(err)
		}
		originalReplace := replaceConfigFileFn
		t.Cleanup(func() { replaceConfigFileFn = originalReplace })
		replaceConfigFileFn = func(_, target string) error {
			if err := os.Chmod(target, 0o400); err != nil {
				return err
			}
			return &os.LinkError{Op: "rename", Old: "tmp", New: target, Err: syscall.EPERM}
		}
		m := NewManagerWithPaths(configPath, "")
		err := m.Add("alpha", "https://example.com/a", "", "", "")
		if err == nil {
			t.Fatal("Add succeeded despite failed in-place fallback")
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("Add error = %v, want in-place permission failure", err)
		}
		if err := os.Chmod(configPath, 0o600); err != nil {
			t.Fatal(err)
		}
		data, readErr := readConfigFile(configPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if string(data) != string(original) {
			t.Fatalf("failed fallback modified config: %s", data)
		}
		assertNoConfigResidue(t, dir)
	})
}

// TestIssue256LockConfigRetriesTransientPermissionUnderContention simulates
// several group members contending while the lock path exists but is briefly
// inaccessible (for example a new lock file under a restrictive umask before
// its shared mode is applied). lockConfig must retry the permission errors and
// serialize all contenders instead of failing immediately.
//
//nolint:cyclop // contention setup, delayed chmod, and serialization assertions
func TestIssue256LockConfigRetriesTransientPermissionUnderContention(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permission bits")
	}
	dir := t.TempDir()
	configPath := filepath.Join(dir, "registries.json")
	if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configPath, 0o660); err != nil { //nolint:gosec // group-shared mode under test
		t.Fatal(err)
	}
	lockPath := configPath + ".lock"
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockPath, 0o000); err != nil {
		t.Fatal(err)
	}

	chmodErr := make(chan error, 1)
	go func() {
		time.Sleep(50 * time.Millisecond)
		chmodErr <- os.Chmod(lockPath, 0o660) //nolint:gosec // shared mode appears after the transient window
	}()

	const contenders = 4
	var wg sync.WaitGroup
	errs := make(chan error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := NewManagerWithPaths(configPath, "")
			lock, err := m.lockConfig()
			if err != nil {
				errs <- err
				return
			}
			time.Sleep(2 * time.Millisecond)
			if err := lock.Release(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	if err := <-chmodErr; err != nil {
		t.Fatalf("restoring lock mode: %v", err)
	}
	for err := range errs {
		if err != nil {
			t.Fatalf("lockConfig contender failed: %v", err)
		}
	}
	if _, err := os.Lstat(lockPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock file remained after all contenders released it: %v", err)
	}
}

type fakeFileInfo struct {
	os.FileInfo
	stat *syscall.Stat_t
}

func (f fakeFileInfo) Sys() any { return f.stat }
