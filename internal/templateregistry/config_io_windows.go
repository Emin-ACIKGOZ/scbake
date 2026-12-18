// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package templateregistry

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"scbake/internal/util/filelock"
	"syscall"
	"time"
)

const (
	windowsErrorFileNotFound     syscall.Errno = 2
	windowsErrorPathNotFound     syscall.Errno = 3
	windowsErrorAccessDenied     syscall.Errno = 5
	windowsErrorSharingViolation syscall.Errno = 32
	windowsErrorLockViolation    syscall.Errno = 33

	// MoveFileEx replacement failures reported when the destination is held or
	// in a transient delete/replace state.
	windowsErrorUnableToRemoveReplaced   syscall.Errno = 1175
	windowsErrorUnableToMoveReplacement  syscall.Errno = 1176
	windowsErrorUnableToMoveReplacement2 syscall.Errno = 1177
	windowsErrorBusy                     syscall.Errno = 170

	// configLockPermissionGrace leaves Windows delete-pending access-denied
	// retries active until the caller's lock timeout.
	configLockPermissionGrace = 0

	configRetryTimeout = 2 * time.Second
	configRetryInitial = 2 * time.Millisecond
	configRetryMax     = 20 * time.Millisecond

	opRename = "rename"
)

// renameConfigFile is a test seam for the underlying Windows replacement call.
var renameConfigFile = renameFileWithPOSIXSemantics

// allowPermissionInPlaceFallback is false on Windows: permission/sharing errors
// from atomic replacement must not trigger an O_TRUNC rewrite while concurrent
// readers can observe an empty or partial config.
func allowPermissionInPlaceFallback() bool { return false }

// readConfigFile opens the config with FILE_SHARE_DELETE so a concurrent atomic
// rename does not fail with a sharing violation, and retries transient sharing
// or access errors caused by other readers or a delete-pending replacement.
func readConfigFile(path string) ([]byte, error) {
	var data []byte
	err := retryTransientConfigError(func() error {
		var readErr error
		data, readErr = readConfigFileOnce(path)
		return readErr
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

func readConfigFileOnce(path string) ([]byte, error) {
	utf16Path, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		utf16Path,
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		if errors.Is(err, windowsErrorFileNotFound) || errors.Is(err, windowsErrorPathNotFound) {
			return nil, &os.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(handle), path)
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// replaceConfigFile renames tmp over target, retrying transient Windows
// replacement failures for a bounded window.
func replaceConfigFile(tmp, target string) error {
	return retryTransientConfigError(func() error {
		return renameConfigFile(tmp, target)
	})
}

// renameFileWithPOSIXSemantics atomically replaces target with tmp using
// os.Root.Rename, whose Windows implementation uses NtSetInformationFile with
// FileRenameInformationEx and POSIX rename semantics (with a legacy rename
// fallback for filesystems that do not support it). This permits replacing a
// destination that readers still hold open with FILE_SHARE_DELETE, without
// exposing an ENOENT or partial window. os.Root also normalizes extended-length
// paths through the standard library.
func renameFileWithPOSIXSemantics(tmpPath, targetPath string) error {
	tmpDir := filepath.Dir(tmpPath)
	if tmpDir != filepath.Dir(targetPath) {
		return &os.LinkError{
			Op:  opRename,
			Old: tmpPath,
			New: targetPath,
			Err: errors.New("replacement temp file is not in the target directory"),
		}
	}
	root, err := os.OpenRoot(tmpDir)
	if err != nil {
		return &os.LinkError{Op: opRename, Old: tmpPath, New: targetPath, Err: err}
	}
	defer func() { _ = root.Close() }()
	if err := root.Rename(filepath.Base(tmpPath), filepath.Base(targetPath)); err != nil {
		var linkErr *os.LinkError
		if errors.As(err, &linkErr) {
			return &os.LinkError{Op: opRename, Old: tmpPath, New: targetPath, Err: linkErr.Err}
		}
		return &os.LinkError{Op: opRename, Old: tmpPath, New: targetPath, Err: err}
	}
	return nil
}

// syncConfigDir is a no-op on Windows; the rename has already replaced the file
// entry and the temp file was flushed before closing.
func syncConfigDir(_ string) error {
	return nil
}

// preserveConfigOwnership is a no-op on Windows; ACL preservation across an
// atomic replacement is documented as a limitation.
func preserveConfigOwnership(_ *os.File, _ os.FileInfo) error {
	return nil
}

// preserveLockOwnership is a no-op on Windows; the lock file inherits ACLs from
// its directory and keeps the permissions applied by filelock.
func preserveLockOwnership(_ *filelock.Lock, _ os.FileInfo) {}

// isConfigLockPermissionError reports whether err is an access/permission
// denial on Windows.
func isConfigLockPermissionError(err error) bool {
	return errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, windowsErrorAccessDenied) ||
		errors.Is(err, windowsErrorSharingViolation) ||
		errors.Is(err, windowsErrorLockViolation)
}

// shouldRetryConfigLockError treats ErrBusy and permission/access errors as
// transient on Windows: a releasing process marks the lock path delete-pending
// while its handle is still open, so a concurrent CreateFile can briefly see
// ERROR_ACCESS_DENIED until the handle closes. Retry until the caller's timeout.
func shouldRetryConfigLockError(err error, _ string) bool {
	return errors.Is(err, filelock.ErrBusy) ||
		errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, windowsErrorAccessDenied) ||
		errors.Is(err, windowsErrorSharingViolation) ||
		errors.Is(err, windowsErrorLockViolation)
}

func retryTransientConfigError(fn func() error) error {
	return retryTransientConfigErrorFor(configRetryTimeout, fn)
}

func retryTransientConfigErrorFor(timeout time.Duration, fn func() error) error {
	deadline := time.Now().Add(timeout)
	delay := configRetryInitial
	for {
		err := fn()
		if err == nil || !isTransientConfigError(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
		delay *= 2
		if delay > configRetryMax {
			delay = configRetryMax
		}
	}
}

func isTransientConfigError(err error) bool {
	return errors.Is(err, windowsErrorSharingViolation) ||
		errors.Is(err, windowsErrorLockViolation) ||
		errors.Is(err, windowsErrorAccessDenied) ||
		errors.Is(err, windowsErrorUnableToRemoveReplaced) ||
		errors.Is(err, windowsErrorUnableToMoveReplacement) ||
		errors.Is(err, windowsErrorUnableToMoveReplacement2) ||
		errors.Is(err, windowsErrorBusy)
}
