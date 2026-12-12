// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package templateregistry

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	lockFileExclusiveLock   = 0x00000002
	lockFileFailImmediately = 0x00000001

	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
	errorLockViolation    syscall.Errno = 33

	// replaceRetryWindow bounds how long replaceFile retries a rename that a
	// reader's open handle blocks.
	replaceRetryWindow = 2 * time.Second
	replaceRetryPoll   = 10 * time.Millisecond
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

// lockFileNonBlocking takes an exclusive LockFileEx lock on the first byte of f
// without waiting. It returns errLockBusy when another handle holds the lock.
func lockFileNonBlocking(f *os.File) error {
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
	if errors.Is(callErr, errorLockViolation) {
		return errLockBusy
	}
	if callErr == syscall.Errno(0) {
		callErr = errors.New("LockFileEx failed")
	}
	return fmt.Errorf("LockFileEx failed: %w", callErr)
}

// unlockFile releases the LockFileEx lock on f. The path is not touched.
func unlockFile(f *os.File) error {
	if err := procUnlockFileEx.Find(); err != nil {
		return fmt.Errorf("UnlockFileEx unavailable: %w", err)
	}
	var overlapped syscall.Overlapped
	result, _, callErr := procUnlockFileEx.Call(
		f.Fd(), 0, 1, 0,
		uintptr(unsafe.Pointer(&overlapped)), //nolint:gosec // UnlockFileEx requires an OVERLAPPED pointer.
	)
	if result != 0 {
		return nil
	}
	if callErr == syscall.Errno(0) {
		callErr = errors.New("UnlockFileEx failed")
	}
	return fmt.Errorf("UnlockFileEx failed: %w", callErr)
}

// replaceFile renames src over dst. A reader that opened dst without
// FILE_SHARE_DELETE makes the rename fail with a sharing violation, or with
// access denied, until that reader closes it. The rename is therefore retried
// for a short bounded window; an error that persists is returned. os.Root.Rename
// issues the same rename call and would not avoid this.
func replaceFile(src, dst string) error {
	deadline := time.Now().Add(replaceRetryWindow)
	for {
		err := os.Rename(src, dst)
		blocked := errors.Is(err, errorSharingViolation) || errors.Is(err, errorAccessDenied)
		if err == nil || !blocked || time.Now().After(deadline) {
			return err
		}
		time.Sleep(replaceRetryPoll)
	}
}

// hardLinkCount reports one link. Go's Windows file info does not expose the
// link count, so the hard-link guard is not applied on Windows.
func hardLinkCount(_ os.FileInfo) uint64 {
	return 1
}
