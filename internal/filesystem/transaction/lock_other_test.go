// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin && !windows

package transaction

import (
	"errors"
	"scbake/internal/util/filelock"
	"testing"
)

// TestAcquireRootLockUnsupported verifies unsupported platforms fail closed
// instead of silently running mutating commands without serialization.
func TestAcquireRootLockUnsupported(t *testing.T) {
	root := t.TempDir()

	lock, err := AcquireRootLock(root)
	if lock != nil {
		_ = lock.Release()
		t.Fatal("AcquireRootLock returned a lock on an unsupported platform")
	}
	if !errors.Is(err, filelock.ErrUnsupported) {
		t.Fatalf("AcquireRootLock error = %v, want filelock.ErrUnsupported", err)
	}
}
