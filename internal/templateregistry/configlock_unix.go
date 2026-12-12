// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package templateregistry

import (
	"errors"
	"os"
	"syscall"
)

// lockFileNonBlocking takes an exclusive flock on f without waiting. It returns
// errLockBusy when another open file description holds the lock.
func lockFileNonBlocking(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN):
			return errLockBusy
		default:
			return err
		}
	}
}

// unlockFile releases the flock held on f. The path is not touched.
func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// replaceFile renames src over dst.
func replaceFile(src, dst string) error {
	return os.Rename(src, dst)
}

// hardLinkCount returns the number of directory entries that name fi's inode.
func hardLinkCount(fi os.FileInfo) uint64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 1
	}
	return uint64(st.Nlink)
}
