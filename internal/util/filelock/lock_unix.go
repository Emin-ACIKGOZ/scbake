// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package filelock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"scbake/internal/util/fileutil"
	"syscall"
)

// openLockFile opens the lock path without following a symlinked leaf or
// writing through a hard-linked target, then takes a non-blocking exclusive
// flock, retrying on EINTR.
func openLockFile(baseDir, path string, perm os.FileMode) (*os.File, error) {
	existed := lockPathExists(path)
	f, err := fileutil.SafeOpenFile(baseDir, path, os.O_CREATE|os.O_RDWR, perm)
	if err != nil {
		return nil, err
	}
	// Apply the group/world permission bits before taking the lock so a
	// concurrent group member sees the shared mode as early as possible; the
	// caller also retries transient permission failures until its timeout.
	if err := applyLockPerm(f, perm, existed); err != nil {
		_ = f.Close()
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return f, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN):
			_ = f.Close()
			return nil, ErrBusy
		default:
			_ = f.Close()
			return nil, err
		}
	}
}

// closeLockFile unlocks and closes without touching the path.
func closeLockFile(f *os.File) error {
	unlockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if unlockErr != nil {
		unlockErr = fmt.Errorf("failed to unlock %s: %w", f.Name(), unlockErr)
	}
	return errors.Join(unlockErr, f.Close())
}

// releaseLockFile unlinks the path while still holding the lock, then unlocks
// and closes. A path that no longer names this lock is left alone.
func releaseLockFile(f *os.File, path string) error {
	var removeErr error
	if lockPathMatches(f, path) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErr = fmt.Errorf("failed to remove lock file %s: %w", path, err)
		}
	}
	return errors.Join(removeErr, closeLockFile(f))
}
