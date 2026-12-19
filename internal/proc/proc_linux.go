// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package proc

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// StartToken returns the process start time from /proc/<pid>/stat, or an empty
// string when the process is gone or its stat file cannot be read.
func StartToken(pid int) string {
	if pid <= 0 {
		return ""
	}
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	// The comm field is parenthesized and may contain spaces or parentheses,
	// so split after the final ')'.
	end := bytes.LastIndexByte(data, ')')
	if end < 0 || end+2 > len(data) {
		return ""
	}
	fields := strings.Fields(string(data[end+1:]))
	// Field 3 (state) is fields[0], so field 22 (starttime) is fields[19].
	const startTimeIndex = 19
	if len(fields) <= startTimeIndex {
		return ""
	}
	token := fields[startTimeIndex]
	if !ValidStartToken(token) {
		return ""
	}
	return token
}
