// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package proc

import (
	"math"
	"strconv"

	"golang.org/x/sys/unix"
)

// StartToken returns the process start time from the Darwin kern.proc.pid
// sysctl, encoded as decimal microseconds since the Unix epoch. The lookup uses
// x/sys/unix's libSystem-backed wrapper and verified kinfo_proc layout instead
// of a raw system call. It returns an empty string when the process is gone or
// the sysctl cannot be read.
func StartToken(pid int) string {
	if pid <= 0 || pid > math.MaxInt32 {
		return ""
	}
	kinfo, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kinfo.Proc.P_pid) != pid {
		return ""
	}
	start := kinfo.Proc.P_starttime
	if start.Sec <= 0 || start.Usec < 0 || start.Usec >= 1_000_000 {
		return ""
	}
	token := strconv.FormatInt(start.Sec*1_000_000+int64(start.Usec), 10)
	if !ValidStartToken(token) {
		return ""
	}
	return token
}
