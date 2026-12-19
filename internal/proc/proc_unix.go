// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package proc

import (
	"errors"
	"syscall"
)

// Alive reports whether pid currently exists and, when ownerStart is
// available, whether it is the same process incarnation. Linux and Darwin
// provide start tokens; other Unix platforms return an empty token and fall
// back to the PID-only check.
func Alive(pid int, ownerStart string) bool {
	if pid <= 0 {
		return false
	}
	if ownerStart != "" {
		current := StartToken(pid)
		if current == "" || current != ownerStart {
			return false
		}
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
