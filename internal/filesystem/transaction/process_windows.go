// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package transaction

import "scbake/internal/proc"

// processAlive reports whether pid currently exists and, when ownerStart is
// available, whether its process creation time token matches.
func processAlive(pid int, ownerStart string) bool {
	return proc.Alive(pid, ownerStart)
}

// processStartToken returns the process creation time token used to detect PID
// reuse, or an empty string when the process cannot be opened or its creation
// time cannot be read.
func processStartToken(pid int) string {
	return proc.StartToken(pid)
}
