// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package filelock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// TestIsRetryableOpenError verifies the transient Darwin/APFS EINVAL classifier
// is scoped to open errors on macOS and does not retry other platforms, other
// operations, or the separately handled ENOENT.
func TestIsRetryableOpenError(t *testing.T) {
	tests := []struct {
		name string
		goos string
		err  error
		want bool
	}{
		{
			name: "darwin open EINVAL",
			goos: "darwin",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: true,
		},
		{
			name: "darwin wrapped open EINVAL",
			goos: "darwin",
			err:  fmt.Errorf("open lock: %w", &os.PathError{Op: "open", Err: syscall.EINVAL}),
			want: true,
		},
		{
			name: "linux open EINVAL is terminal",
			goos: "linux",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "windows open EINVAL is terminal",
			goos: "windows",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "darwin ENOENT keeps its own retry path",
			goos: "darwin",
			err:  &os.PathError{Op: "open", Err: syscall.ENOENT},
			want: false,
		},
		{
			name: "darwin non-open EINVAL is terminal",
			goos: "darwin",
			err:  &os.PathError{Op: "stat", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "darwin bare EINVAL is terminal",
			goos: "darwin",
			err:  syscall.EINVAL,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRetryableOpenError(tt.goos, tt.err); got != tt.want {
				t.Errorf("isRetryableOpenError(%q, %v) = %v, want %v", tt.goos, tt.err, got, tt.want)
			}
		})
	}
}

// TestTryAcquire_ExhaustsPathReplacements forces every opened handle to name a
// different path than the requested lock path and verifies exhaustion returns
// ErrPathChanged after the bounded number of attempts.
func TestTryAcquire_ExhaustsPathReplacements(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	other := path + ".other"
	attempts := 0
	open := func(baseDir, _ string, perm os.FileMode) (*os.File, error) {
		attempts++
		return openLockFile(baseDir, other, perm)
	}
	lock, err := tryAcquireWith(dir, path, 0o600, nil, open, "linux")
	if lock != nil {
		_ = lock.Release()
		t.Fatal("tryAcquireWith returned a lock after path replacement exhaustion")
	}
	if !errors.Is(err, ErrPathChanged) {
		t.Fatalf("tryAcquireWith error = %v, want ErrPathChanged", err)
	}
	if attempts != maxPathAttempts {
		t.Errorf("open attempts = %d, want %d", attempts, maxPathAttempts)
	}
}

// TestTryAcquireOnce_RetriesTransientDarwinEINVAL verifies a transient Darwin
// open EINVAL is retried and the next successful open is returned.
func TestTryAcquireOnce_RetriesTransientDarwinEINVAL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	attempts := 0
	open := func(baseDir, path string, perm os.FileMode) (*os.File, error) {
		attempts++
		if attempts < 3 {
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
		}
		return openLockFile(baseDir, path, perm)
	}

	lock, retry, err := tryAcquireOnce(dir, path, 0o600, nil, open, "darwin")
	if err != nil {
		t.Fatalf("tryAcquireOnce() failed after transient EINVAL: %v", err)
	}
	if retry || lock == nil {
		t.Fatalf("tryAcquireOnce() = (%v, %v), want a held lock", lock, retry)
	}
	defer func() { _ = lock.Release() }()
	if attempts != 3 {
		t.Errorf("open attempts = %d, want 3", attempts)
	}
}

// TestTryAcquireOnce_RecreatesDirAfterOpenEINVAL verifies prepare runs again
// before each retry after a transient open EINVAL.
func TestTryAcquireOnce_RecreatesDirAfterOpenEINVAL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "lock")
	prepare := func() error { return os.MkdirAll(dir, 0o700) }
	attempts := 0
	open := func(baseDir, path string, perm os.FileMode) (*os.File, error) {
		attempts++
		if attempts == 1 {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatalf("removing dir: %v", err)
			}
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
		}
		return openLockFile(baseDir, path, perm)
	}

	lock, retry, err := tryAcquireOnce(dir, path, 0o600, prepare, open, "darwin")
	if err != nil {
		t.Fatalf("tryAcquireOnce() failed after recreating dir: %v", err)
	}
	if retry || lock == nil {
		t.Fatalf("tryAcquireOnce() = (%v, %v), want a held lock", lock, retry)
	}
	defer func() { _ = lock.Release() }()
	if attempts != 2 {
		t.Errorf("open attempts = %d, want 2", attempts)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("state directory was not recreated before retry: %v", err)
	}
}

// TestTryAcquireOnce_DarwinEINVALExhaustsAttempts verifies persistent Darwin
// EINVAL is retried exactly up to the bound and the last error returns.
func TestTryAcquireOnce_DarwinEINVALExhaustsAttempts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	attempts := 0
	open := func(_, _ string, _ os.FileMode) (*os.File, error) {
		attempts++
		return nil, &os.PathError{
			Op:   "open",
			Path: fmt.Sprintf("attempt-%d", attempts),
			Err:  syscall.EINVAL,
		}
	}

	lock, retry, err := tryAcquireOnce(dir, path, 0o600, nil, open, "darwin")
	if lock != nil {
		_ = lock.Release()
		t.Fatal("tryAcquireOnce() returned a lock after persistent EINVAL")
	}
	if retry {
		t.Fatal("tryAcquireOnce() asked for a path retry after persistent EINVAL")
	}
	if !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("tryAcquireOnce() error = %v, want EINVAL", err)
	}
	if attempts != maxOpenAttempts {
		t.Errorf("open attempts = %d, want %d", attempts, maxOpenAttempts)
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("tryAcquireOnce() error = %v, want *os.PathError", err)
	}
	wantLast := fmt.Sprintf("attempt-%d", maxOpenAttempts)
	if pathErr.Path != wantLast {
		t.Errorf("returned error is from %q, want the last attempt %q", pathErr.Path, wantLast)
	}
}

// TestTryAcquireOnce_NonDarwinEINVALNotRetried verifies EINVAL remains terminal
// on platforms where the APFS race does not apply.
func TestTryAcquireOnce_NonDarwinEINVALNotRetried(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	attempts := 0
	open := func(_, path string, _ os.FileMode) (*os.File, error) {
		attempts++
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
	}

	lock, retry, err := tryAcquireOnce(dir, path, 0o600, nil, open, "linux")
	if lock != nil {
		_ = lock.Release()
		t.Fatal("tryAcquireOnce() returned a lock for non-Darwin EINVAL")
	}
	if retry {
		t.Fatal("tryAcquireOnce() retried non-Darwin EINVAL")
	}
	if !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("tryAcquireOnce() error = %v, want EINVAL", err)
	}
	if attempts != 1 {
		t.Errorf("open attempts = %d, want %d", attempts, 1)
	}
}

// TestLock_ReleaseDoesNotRemoveReplacement verifies Release checks that the
// path still names the locked inode before unlinking it.
func TestLock_ReleaseDoesNotRemoveReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	lock, err := TryAcquire(dir, path, 0o600, nil)
	if err != nil {
		t.Fatalf("TryAcquire() failed: %v", err)
	}
	defer func() { _ = lock.Release() }()

	oldPath := path + ".old"
	if err := os.Rename(path, oldPath); err != nil {
		t.Fatalf("rename old lock: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(oldPath) })
	replacement := []byte("replacement-lock")
	if err := os.WriteFile(path, replacement, 0o600); err != nil {
		t.Fatalf("create replacement: %v", err)
	}
	if lockPathMatches(lock.file, lock.path) {
		t.Fatal("a replaced lock path still matched the old handle")
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	content, err := os.ReadFile(path) //nolint:gosec // test-controlled lock path
	if err != nil {
		t.Fatalf("Release removed the replacement lock file: %v", err)
	}
	if string(content) != string(replacement) {
		t.Errorf("replacement content = %q, want %q", content, replacement)
	}
}

// TestTryAcquire_AppliesGroupPermissions verifies the lock mode is applied
// explicitly (independent of the process umask) and is removed on release.
func TestTryAcquire_AppliesGroupPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not exposed on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	lock, err := TryAcquire(dir, path, 0o660, nil)
	if err != nil {
		t.Fatalf("TryAcquire() failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat lock: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o660 {
		t.Errorf("lock mode = %o, want 660", got)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lock file remained after release: %v", err)
	}
}

// TestTryAcquire_Busy verifies a second non-blocking acquisition reports
// ErrBusy until the first lock is released.
func TestTryAcquire_Busy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	first, err := TryAcquire(dir, path, 0o600, nil)
	if err != nil {
		t.Fatalf("first TryAcquire() failed: %v", err)
	}
	defer func() { _ = first.Release() }()

	if second, err := TryAcquire(dir, path, 0o600, nil); !errors.Is(err, ErrBusy) {
		if second != nil {
			_ = second.Release()
		}
		t.Fatalf("second TryAcquire() error = %v, want ErrBusy", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	next, err := TryAcquire(dir, path, 0o600, nil)
	if err != nil {
		t.Fatalf("TryAcquire() after release failed: %v", err)
	}
	_ = next.Release()
}

// TestTryAcquire_ErrorsEscapeControlPaths verifies displayed errors are
// terminal-safe when the lock directory cannot be created.
func TestTryAcquire_ErrorsEscapeControlPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	dir := filepath.Join(t.TempDir(), "lock\u202eevil")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // restore test directory permissions
	prepare := func() error {
		return os.MkdirAll(dir, 0o700)
	}
	_, err := TryAcquire(dir, filepath.Join(dir, "lock"), 0o600, prepare)
	if err == nil {
		t.Fatal("TryAcquire succeeded on read-only directory")
	}
	got := err.Error()
	if strings.ContainsRune(got, '\u202e') {
		t.Errorf("lock error leaked a raw bidi control: %q", got)
	}
	if !strings.Contains(got, `\u202e`) {
		t.Errorf("lock error did not escape the control path: %q", got)
	}
}
