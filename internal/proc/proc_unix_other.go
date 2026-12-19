// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix && !linux && !darwin

package proc

// StartToken is unavailable on these Unix platforms, so StateOf falls back to
// a PID-only check and treats a live PID without a token as Unknown.
func StartToken(int) string {
	return ""
}
