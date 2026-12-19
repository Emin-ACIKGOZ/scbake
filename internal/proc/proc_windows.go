// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package proc

import (
	"errors"
	"math"
	"strconv"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000
	stillActiveExitCode            = 259
	maxProcessID                   = int64(math.MaxUint32)
	filetimeHighShift              = 32
)

// openProcess opens pid with query-limited access after checking it fits the
// Windows DWORD process identifier range.
func openProcess(pid int) (syscall.Handle, error) {
	if pid <= 0 || int64(pid) > maxProcessID {
		return 0, errors.New("process pid out of range")
	}
	return syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
}

// Alive reports whether pid currently exists and, when ownerStart is
// available, whether its process creation time token matches.
func Alive(pid int, ownerStart string) bool {
	handle, err := openProcess(pid)
	if err != nil {
		return false
	}
	defer func() { _ = syscall.CloseHandle(handle) }()

	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	if exitCode != stillActiveExitCode {
		return false
	}
	if ownerStart != "" {
		token, err := startTokenFromHandle(handle)
		if err != nil || token != ownerStart {
			return false
		}
	}
	return true
}

// StartToken returns the process creation time from GetProcessTimes, encoded
// as a decimal 64-bit FILETIME value. It returns an empty string when the
// process cannot be opened or its creation time cannot be read.
func StartToken(pid int) string {
	handle, err := openProcess(pid)
	if err != nil {
		return ""
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	token, err := startTokenFromHandle(handle)
	if err != nil {
		return ""
	}
	return token
}

// startTokenFromHandle reads creationTime for an open process handle.
func startTokenFromHandle(handle syscall.Handle) (string, error) {
	var creationTime, exitTime, kernelTime, userTime syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creationTime, &exitTime, &kernelTime, &userTime); err != nil {
		return "", err
	}
	value := uint64(creationTime.HighDateTime)<<filetimeHighShift | uint64(creationTime.LowDateTime)
	if value == 0 {
		return "", errors.New("process has no creation time")
	}
	token := strconv.FormatUint(value, 10)
	if !ValidStartToken(token) {
		return "", errors.New("process start token is invalid")
	}
	return token, nil
}
