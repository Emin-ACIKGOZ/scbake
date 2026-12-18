// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package templateregistry

import "os"

// dirWriteBits are the POSIX write permission bits, checked best-effort on
// platforms without access(2).
const dirWriteBits os.FileMode = 0o222

// checkDirWritable is a best-effort read-only check on platforms without POSIX
// access(2); the real write still reports the native permission error.
func checkDirWritable(dir string) error {
	info, err := os.Stat(dir) // #nosec G703 -- registry/cache paths are derived from validated config names
	if err != nil {
		return err
	}
	if info.Mode().Perm()&dirWriteBits == 0 {
		return &os.PathError{Op: "access", Path: dir, Err: os.ErrPermission}
	}
	return nil
}
