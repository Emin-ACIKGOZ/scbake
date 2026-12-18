// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package filelock

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	lockFileAccess    = syscall.GENERIC_READ | syscall.GENERIC_WRITE
	lockFileShareMode = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

	lockFileExclusiveLock   = 0x00000002
	lockFileFailImmediately = 0x00000001

	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
	errorLockViolation    syscall.Errno = 33

	windowsOpenRetryTimeout = 2 * time.Second
	windowsOpenRetryInitial = 2 * time.Millisecond
	windowsOpenRetryMax     = 20 * time.Millisecond
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

// openLockFile opens the lock file with share-delete so it can be removed
// while held and so directory removal is not blocked, then locks one byte at
// offset zero without waiting.
func openLockFile(_, path string, _ os.FileMode) (*os.File, error) {
	utf16Path, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("failed to encode lock path %s: %w", path, err)
	}
	handle, err := createLockFileWithRetry(utf16Path)
	if err != nil {
		if isLockBusyError(err) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("failed to open lock file %s: %w", path, err)
	}
	f := os.NewFile(uintptr(handle), path)

	if err := lockFileEx(f); err != nil {
		_ = f.Close()
		if isLockBusyError(err) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("failed to lock %s: %w", path, err)
	}
	return f, nil
}

// createLockFileWithRetry opens the lock path, retrying transient
// ERROR_ACCESS_DENIED caused by a releasing process that marked the old lock
// path delete-pending while its handle is still open. A persistent ACL denial
// still fails after the bounded retry window.
func createLockFileWithRetry(utf16Path *uint16) (syscall.Handle, error) {
	deadline := time.Now().Add(windowsOpenRetryTimeout)
	delay := windowsOpenRetryInitial
	for {
		handle, err := syscall.CreateFile(
			utf16Path, lockFileAccess, lockFileShareMode, nil,
			syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0,
		)
		if err == nil || !errors.Is(err, errorAccessDenied) || time.Now().After(deadline) {
			return handle, err
		}
		time.Sleep(delay)
		delay *= 2
		if delay > windowsOpenRetryMax {
			delay = windowsOpenRetryMax
		}
	}
}

// lockFileEx takes a non-blocking exclusive lock on one byte at offset zero.
func lockFileEx(f *os.File) error {
	if err := procLockFileEx.Find(); err != nil {
		return fmt.Errorf("LockFileEx unavailable: %w", err)
	}
	var overlapped syscall.Overlapped
	result, _, callErr := procLockFileEx.Call(
		f.Fd(), uintptr(lockFileExclusiveLock|lockFileFailImmediately), 0, 1, 0,
		uintptr(unsafe.Pointer(&overlapped)), //nolint:gosec // LockFileEx requires an OVERLAPPED pointer.
	)
	if result != 0 {
		return nil
	}
	if callErr == syscall.Errno(0) {
		callErr = errors.New("LockFileEx failed")
	}
	return fmt.Errorf("LockFileEx failed: %w", callErr)
}

// closeLockFile unlocks and closes without touching the path.
func closeLockFile(f *os.File) error {
	if err := procUnlockFileEx.Find(); err != nil {
		return errors.Join(fmt.Errorf("UnlockFileEx unavailable: %w", err), f.Close())
	}
	var overlapped syscall.Overlapped
	result, _, callErr := procUnlockFileEx.Call(
		f.Fd(), 0, 1, 0,
		uintptr(unsafe.Pointer(&overlapped)), //nolint:gosec // UnlockFileEx requires an OVERLAPPED pointer.
	)
	if result != 0 {
		callErr = nil
	} else if callErr == syscall.Errno(0) {
		callErr = errors.New("UnlockFileEx failed")
	}
	return errors.Join(callErr, f.Close())
}

// releaseLockFile unlinks the path while the lock is still held, then unlocks
// and closes. Deleting while held marks the path delete-pending on Windows, so
// another opener retries briefly instead of acquiring a lock that a stale
// remove could then unlink; after close the path deletion completes. The
// identity check runs while the handle is still open, so a replaced path is not
// removed.
func releaseLockFile(f *os.File, path string) error {
	var removeErr error
	if lockPathMatches(f, path) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			removeErr = fmt.Errorf("failed to remove lock file %s: %w", path, err)
		}
	}
	return errors.Join(removeErr, closeLockFile(f))
}

// isLockBusyError maps genuine lock contention to ErrBusy. ERROR_ACCESS_DENIED
// is excluded on purpose: it also covers ACL and permission failures, which
// must remain ordinary errors. A delete-pending lock's access-denied is retried
// inside createLockFileWithRetry before returning.
func isLockBusyError(err error) bool {
	return errors.Is(err, errorSharingViolation) ||
		errors.Is(err, errorLockViolation)
}
