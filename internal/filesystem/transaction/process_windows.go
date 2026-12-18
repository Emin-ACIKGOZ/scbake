// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package transaction

import "scbake/internal/proc"

// processAlive reports whether pid currently exists.
func processAlive(pid int, ownerStart string) bool {
	return proc.Alive(pid, ownerStart)
}

// processStartToken is unavailable on Windows; PID-only liveness is used.
func processStartToken(pid int) string {
	return proc.StartToken(pid)
}
