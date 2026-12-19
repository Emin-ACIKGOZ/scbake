// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package transaction

import "scbake/internal/proc"

// processState reports whether pid exists and, when ownerStart is a valid
// creation-time token, whether it names the same process incarnation. A live
// PID that cannot be verified is Unknown.
func processState(pid int, ownerStart string) proc.State {
	return proc.StateOf(pid, ownerStart)
}

// processStartToken returns the process creation time token used to detect PID
// reuse.
func processStartToken(pid int) string {
	return proc.StartToken(pid)
}
