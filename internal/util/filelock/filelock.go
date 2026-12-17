// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

// Package filelock provides a small, cross-process cooperative advisory file
// lock. Locks are kernel state, so a process exit releases them even when it
// crashes; a leftover lock file is harmless.
package filelock

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"runtime"
	"scbake/internal/util"
	"time"
)

const (
	// maxPathAttempts bounds the total number of acquisition attempts when a
	// concurrent release replaces or removes the lock path.
	maxPathAttempts = 3
	// maxOpenAttempts bounds the total number of open attempts for a transient
	// open failure while the path is stable.
	maxOpenAttempts = 5
	openBackoffStep = 2 * time.Millisecond
)

// ErrBusy reports that another process holds the requested lock.
var ErrBusy = errors.New("lock is held by another process")

// ErrUnsupported reports that the platform has no supported advisory file
// locking primitive, so callers fail closed instead of running unserialized.
var ErrUnsupported = errors.New("file locking is not supported on this platform")

// Lock is a held exclusive advisory lock on a file path.
type Lock struct {
	file *os.File
	path string
}

// TryAcquire attempts to acquire a non-blocking exclusive advisory lock on path.
// baseDir scopes the safe-open containment checks performed on platforms that
// support them, and path must remain inside baseDir. perm is applied to newly
// created lock files (and best-effort to existing ones) so lock access does not
// depend on the process umask. prepare, when non-nil, runs before every open
// attempt so callers can recreate a state directory that a concurrent release
// pruned.
//
// It retries a bounded number of times when the lock path is removed or
// replaced, and when Darwin/APFS reports a transient EINVAL while opening the
// lock during an unlink race. The returned error wraps ErrBusy when another
// process holds the lock, and ErrUnsupported on unsupported platforms.
func TryAcquire(baseDir, path string, perm os.FileMode, prepare func() error) (*Lock, error) {
	for attempt := 0; attempt < maxPathAttempts; attempt++ {
		lock, retry, err := tryAcquireOnce(baseDir, path, perm, prepare, openLockFile, runtime.GOOS)
		if err != nil {
			return nil, err
		}
		if !retry {
			return lock, nil
		}
	}
	return nil, fmt.Errorf("failed to acquire file lock %s: lock path kept changing", util.Sanitize(path))
}

// tryAcquireOnce makes one acquisition attempt. retry reports that the lock
// path vanished or was replaced between open and validation, so the caller
// should reopen it.
func tryAcquireOnce(
	baseDir, path string,
	perm os.FileMode,
	prepare func() error,
	open func(baseDir, path string, perm os.FileMode) (*os.File, error),
	goos string,
) (lock *Lock, retry bool, err error) {
	var f *os.File
	for openAttempt := 0; ; openAttempt++ {
		if prepare != nil {
			if err := prepare(); err != nil {
				return nil, false, err
			}
		}

		existed := lockPathExists(path)
		f, err = open(baseDir, path, perm)
		if err != nil {
			if errors.Is(err, ErrBusy) {
				return nil, false, err
			}
			// Another release may have removed the lock or its directory.
			if errors.Is(err, fs.ErrNotExist) {
				return nil, true, nil
			}
			if openAttempt+1 < maxOpenAttempts && isRetryableOpenError(goos, err) {
				time.Sleep(openBackoff(openAttempt))
				continue
			}
			return nil, false, util.SanitizeError(err)
		}
		if err := applyLockPerm(f, perm, existed); err != nil {
			_ = closeLockFile(f)
			return nil, false, util.SanitizeError(err)
		}
		break
	}

	if lockPathMatches(f, path) {
		return &Lock{file: f, path: path}, false, nil
	}

	// The path was unlinked or replaced between open and lock: drop the stale
	// handle and retry from open.
	_ = closeLockFile(f)
	return nil, true, nil
}

// lockPathExists reports whether path existed before an open attempt, used only
// to decide whether a permission-changing chmod failure may be ignored for an
// existing shared lock file. Any error is treated as not existing so the
// subsequent open reports the real failure.
func lockPathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// applyLockPerm applies the requested permissions explicitly so a restrictive
// umask cannot make a group-shared lock inaccessible. For an existing lock file
// owned by another group member, a permission failure is ignored because the
// lock is still usable and its creator controls the mode.
func applyLockPerm(f *os.File, perm os.FileMode, existed bool) error {
	if err := f.Chmod(perm); err != nil {
		if existed && errors.Is(err, fs.ErrPermission) {
			return nil
		}
		return fmt.Errorf("setting lock file permissions %s: %w", util.Sanitize(f.Name()), err)
	}
	return nil
}

// isRetryableOpenError reports whether an open error is the transient EINVAL
// that Darwin/APFS can surface during the release unlink/prune race. The
// classification is deliberately limited to the open operation on macOS:
// ENOENT has its own retry path, and other errors or platforms are terminal.
func isRetryableOpenError(goos string, err error) bool {
	if goos != "darwin" || !errors.Is(err, syscallEINVAL) {
		return false
	}
	var pathErr *os.PathError
	return errors.As(err, &pathErr) && pathErr.Op == "open"
}

// openBackoff returns a short jittered delay so concurrent processes contending
// for the same lock do not retry in lockstep.
func openBackoff(attempt int) time.Duration {
	base := time.Duration(attempt+1) * openBackoffStep
	return base + time.Duration(rand.Int64N(int64(base))) //nolint:gosec // non-security jitter for retry backoff
}

// Release removes the lock file while the lock is still held where the platform
// supports it (see the platform release helper), then unlocks and closes the
// handle. Release is idempotent.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f, path := l.file, l.path
	l.file = nil
	return util.SanitizeError(releaseLockFile(f, path))
}

// lockPathMatches reports whether the open handle and path still name the same
// file. Lstat is used so a symlink leaf is never accepted as the locked file.
func lockPathMatches(f *os.File, path string) bool {
	locked, err := f.Stat()
	if err != nil {
		return false
	}
	atPath, err := os.Lstat(path)
	return err == nil && os.SameFile(locked, atPath)
}
