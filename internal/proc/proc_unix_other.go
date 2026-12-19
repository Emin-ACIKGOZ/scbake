// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux && !darwin

package proc

// StartToken is unavailable on these Unix platforms, so liveness falls back to
// a PID-only check.
func StartToken(int) string {
	return ""
}
