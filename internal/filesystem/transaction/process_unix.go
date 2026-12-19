// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package transaction

import "scbake/internal/proc"

// processAlive reports whether pid currently exists and, when ownerStart is
// available, whether it is the same process incarnation. Linux and Darwin
// provide start tokens; other Unix platforms fall back to PID-only liveness.
func processAlive(pid int, ownerStart string) bool {
	return proc.Alive(pid, ownerStart)
}

// processStartToken returns the process start token used to detect PID reuse,
// or an empty string when the platform has no token.
func processStartToken(pid int) string {
	return proc.StartToken(pid)
}
