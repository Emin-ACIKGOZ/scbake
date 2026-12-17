// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package templateregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"scbake/internal/util/filelock"
	"syscall"
	"time"
)

// configLockPermissionGrace is how long a transient lock permission failure is
// retried before treating it as a persistent permission denial.
const configLockPermissionGrace = 500 * time.Millisecond

// configFileChown and configLockChown are injectable for ownership-failure
// tests; the production implementations call the file handle's Chown.
var (
	configFileChown = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }
	configLockChown = func(lock *filelock.Lock, uid, gid int) error { return lock.Chown(uid, gid) }
)

// allowPermissionInPlaceFallback reports whether permission failures may fall
// back to rewriting the existing inode. Sticky/shared POSIX directories can
// reject rename while allowing a write to the existing file.
func allowPermissionInPlaceFallback() bool { return true }

// readConfigFile reads the config file. Atomic replacement on POSIX means a
// reader opens either the old or the new complete inode.
func readConfigFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // path is the configured registry config path
}

// replaceConfigFile renames tmp over target, which is atomic on the same
// filesystem.
func replaceConfigFile(tmp, target string) error {
	return os.Rename(tmp, target)
}

// syncConfigDir fsyncs the directory entry after a rename so the replacement is
// durable. Filesystems that do not support directory fsync are tolerated.
func syncConfigDir(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // directory of the validated config target
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// preserveLockOwnership copies the existing config file's owner and group to
// the lock file so a group-shared config's members can open the lock even when
// the containing directory is not setgid. Failures are ignored: the lock mode
// already carries the group write bits, and the lock remains usable by its
// owner.
func preserveLockOwnership(lock *filelock.Lock, configInfo os.FileInfo) {
	if configInfo == nil {
		return
	}
	stat, ok := configInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	// Change only the group. An unprivileged non-owner cannot change the UID,
	// and a combined Chown(oldUID, oldGID) would fail atomically and leave the
	// group unchanged; Chown(-1, gid) succeeds when the caller belongs to the
	// config's shared group.
	_ = configLockChown(lock, -1, int(stat.Gid))
}

// preserveConfigOwnership copies the existing config file's owner and group to
// the replacement temp file before it is renamed into place.
func preserveConfigOwnership(f *os.File, old os.FileInfo) error {
	oldStat, ok := old.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	newInfo, err := f.Stat()
	if err != nil {
		return err
	}
	newStat, ok := newInfo.Sys().(*syscall.Stat_t)
	if !ok || (oldStat.Uid == newStat.Uid && oldStat.Gid == newStat.Gid) {
		return nil
	}
	if err := configFileChown(f, int(oldStat.Uid), int(oldStat.Gid)); err != nil {
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			return fmt.Errorf("%w: %w", errConfigOwnershipUnavailable, err)
		}
		return fmt.Errorf("preserving registry config ownership: %w", err)
	}
	return nil
}

// isConfigLockPermissionError reports whether err is a lock permission denial.
func isConfigLockPermissionError(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

// shouldRetryConfigLockError reports whether a lock attempt failure can be
// transient while another process is creating or releasing the lock. A lock
// path that already exists but is briefly inaccessible (for example a new lock
// file created under a restrictive umask before its mode is applied) is retried
// for the permission grace period; a missing lock path in an unwritable
// directory is a persistent permission error and fails fast.
func shouldRetryConfigLockError(err error, lockPath string) bool {
	if errors.Is(err, filelock.ErrBusy) {
		return true
	}
	if errors.Is(err, fs.ErrPermission) {
		_, statErr := os.Lstat(lockPath)
		return statErr == nil
	}
	return false
}
