// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !unix && !windows

package templateregistry

import (
	"errors"
	"io/fs"
	"os"
	"scbake/internal/util/filelock"
)

// allowPermissionInPlaceFallback is false outside Unix-like platforms.
func allowPermissionInPlaceFallback() bool { return false }

const configLockPermissionGrace = 0

func readConfigFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // path is the configured registry config path
}

func replaceConfigFile(tmp, target string) error {
	return os.Rename(tmp, target)
}

func syncConfigDir(_ string) error {
	return nil
}

func preserveConfigOwnership(_ *os.File, _ os.FileInfo) error {
	return nil
}

func preserveLockOwnership(_ *filelock.Lock, _ os.FileInfo) {}

func isConfigLockPermissionError(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

func shouldRetryConfigLockError(err error, _ string) bool {
	return errors.Is(err, filelock.ErrBusy)
}
