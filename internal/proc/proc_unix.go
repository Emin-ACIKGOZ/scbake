// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package proc

import (
	"errors"
	"syscall"
)

// StateOf reports whether pid exists and, when ownerStart is a valid start
// token, whether it names the same process incarnation. A live PID whose token
// is missing or unreadable is Unknown, never Dead.
func StateOf(pid int, ownerStart string) State {
	if pid <= 0 {
		return Dead
	}
	err := syscall.Kill(pid, 0)
	if err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return Dead
		}
		if !errors.Is(err, syscall.EPERM) {
			return Unknown
		}
	}
	if !ValidStartToken(ownerStart) {
		return Unknown
	}
	current := StartToken(pid)
	if current == "" {
		return Unknown
	}
	if current == ownerStart {
		return Live
	}
	return Dead
}
