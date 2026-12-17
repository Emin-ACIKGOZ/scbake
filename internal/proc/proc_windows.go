// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package proc

import "syscall"

const (
	processQueryLimitedInformation = 0x1000
	stillActiveExitCode            = 259
)

// Alive reports whether pid currently exists. Windows does not expose a
// start-time token here, so liveness falls back to the process handle and a
// recycled PID can be treated as live until it exits.
func Alive(pid int, _ string) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()

	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	return exitCode == stillActiveExitCode
}

// StartToken is unavailable on Windows; PID-only liveness is used.
func StartToken(int) string {
	return ""
}
