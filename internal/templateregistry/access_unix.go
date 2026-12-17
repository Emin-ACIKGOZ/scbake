// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package templateregistry

import (
	"os"
	"syscall"
)

const (
	accessExecute = 1
	accessWrite   = 2
)

// checkDirWritable reports whether the current process can create entries in
// dir without creating a probe file.
func checkDirWritable(dir string) error {
	if err := syscall.Access(dir, accessWrite|accessExecute); err != nil {
		return &os.PathError{Op: "access", Path: dir, Err: err}
	}
	return nil
}
