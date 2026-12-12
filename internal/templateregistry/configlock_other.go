// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package templateregistry

import (
	"errors"
	"os"
)

// errLockUnsupported keeps platforms without a file-lock primitive from silently
// saving the registry config without cross-process serialization.
var errLockUnsupported = errors.New("registry config locking is not supported on this platform")

func lockFileNonBlocking(_ *os.File) error {
	return errLockUnsupported
}

func unlockFile(_ *os.File) error {
	return errLockUnsupported
}

func replaceFile(src, dst string) error {
	return os.Rename(src, dst)
}

// hardLinkCount reports one link: this platform's file info does not expose a
// link count, so the hard-link guard does not apply here.
func hardLinkCount(_ os.FileInfo) uint64 {
	return 1
}
