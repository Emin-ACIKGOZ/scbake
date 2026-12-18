// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin && !windows

package filelock

import "os"

// openLockFile fails closed on unsupported platforms instead of silently
// running mutating commands without cross-process serialization.
func openLockFile(_, _ string, _ os.FileMode) (*os.File, error) {
	return nil, ErrUnsupported
}

func closeLockFile(_ *os.File) error {
	return ErrUnsupported
}

func releaseLockFile(_ *os.File, _ string) error {
	return ErrUnsupported
}
