// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package proc

import (
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestValidStartToken(t *testing.T) {
	for _, token := range []string{"0", "1", "1234567890", strings.Repeat("9", 32)} {
		if !ValidStartToken(token) {
			t.Errorf("ValidStartToken(%q) = false, want true", token)
		}
	}
	for _, token := range []string{
		"",
		"-1",
		"+1",
		"12a",
		"12 34",
		strings.Repeat("9", 33),
	} {
		if ValidStartToken(token) {
			t.Errorf("ValidStartToken(%q) = true, want false", token)
		}
	}
}

func TestCurrentProcessStartToken(t *testing.T) {
	token := StartToken(os.Getpid())
	if token == "" {
		switch runtime.GOOS {
		case "linux", "darwin", "windows":
			t.Fatalf("StartToken(self) is empty on %s, want a process start token", runtime.GOOS)
		default:
			t.Skipf("platform %s has no process start token", runtime.GOOS)
		}
	}
	if !ValidStartToken(token) {
		t.Fatalf("StartToken(self) = %q, want a valid token", token)
	}
}

// TestStartTokenForUnusedHighPIDIsEmpty uses an improbable high in-range PID.
// If a process happens to own it, the test fails loudly rather than silently
// masking missing-process behavior; no portable API can prove a PID is unused
// without racing process creation.
func TestStartTokenForUnusedHighPIDIsEmpty(t *testing.T) {
	const unusedHighPID = 1 << 30
	if token := StartToken(unusedHighPID); token != "" {
		t.Errorf("StartToken(%d) = %q, want empty for unused high PID", unusedHighPID, token)
	}
}

func TestAliveHonorsCurrentProcessToken(t *testing.T) {
	self := os.Getpid()
	ownerStart := StartToken(self)
	if ownerStart == "" {
		if !Alive(self, "") {
			t.Error("Alive(self, no token) = false, want conservative true")
		}
		t.Skipf("platform %s has no process start token", runtime.GOOS)
	}

	if !Alive(self, ownerStart) {
		t.Error("Alive(self, matching token) = false, want true")
	}
	mismatched := "1"
	if ownerStart == mismatched {
		mismatched = "2"
	}
	if Alive(self, mismatched) {
		t.Error("Alive(self, mismatched token) = true, want false")
	}
	if !Alive(self, "") {
		t.Error("Alive(self, empty token) = false, want conservative true")
	}
}

// TestOutOfRangePIDsAreNotLive verifies platform PID narrowing rejects values
// outside the native identifier range instead of aliasing a live process.
func TestOutOfRangePIDsAreNotLive(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("platform-specific PID range check")
	}
	if strconv.IntSize < 64 {
		t.Skip("requires a 64-bit int to represent out-of-range PIDs")
	}
	ownerStart := StartToken(os.Getpid())
	if ownerStart == "" {
		t.Skip("current process has no start token")
	}
	cases := []struct {
		name string
		pid  int
	}{
		{"zero", 0},
		{"negative", -1},
		{"above uint32 max aliasing current process", int(int64(1)<<32 + int64(os.Getpid()))},
	}
	if runtime.GOOS == "darwin" {
		cases = append(cases, struct {
			name string
			pid  int
		}{"int32 max plus one", int(int64(math.MaxInt32) + 1)})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if token := StartToken(tc.pid); token != "" {
				t.Errorf("StartToken(%d) = %q, want empty", tc.pid, token)
			}
			if Alive(tc.pid, ownerStart) {
				t.Errorf("Alive(%d, current token) = true, want false", tc.pid)
			}
		})
	}
}
