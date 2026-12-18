// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// ManifestTempPattern matches temporary files created while saving scbake.toml.
const ManifestTempPattern = ManifestFileName + ".*.tmp"

// ManifestTempNamePattern returns the os.CreateTemp pattern for a manifest temp
// file owned by pid with its process start token. Ownership is encoded in the
// name so recovery can avoid deleting a live save's temp file and can recognize
// a reused PID.
func ManifestTempNamePattern(pid int, ownerStart string) string {
	return fmt.Sprintf("%s.%d-%s-*.tmp", ManifestFileName, pid, ownerStart)
}

// IsManifestTempName reports whether name is a manifest save temp file.
func IsManifestTempName(name string) bool {
	matched, err := filepath.Match(ManifestTempPattern, name)
	if err != nil || !matched {
		return false
	}
	middle := manifestTempMiddle(name)
	return middle != "" && !strings.ContainsAny(middle, `/\`)
}

// ManifestTempOwner returns the owner PID and process start token encoded in a
// manifest temp name. ownerStart is empty on platforms without a start token
// (Darwin, BSD, and Windows), where cleanup falls back to PID-only liveness and
// may retain an orphan until a recycled PID exits. ok is false for legacy or
// unverifiable names that carry no start-token owner information.
func ManifestTempOwner(name string) (pid int, ownerStart string, ok bool) {
	if !IsManifestTempName(name) {
		return 0, "", false
	}
	parts := strings.Split(manifestTempMiddle(name), "-")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return 0, "", false
	}
	if parts[1] != "" && !isDigits(parts[1]) {
		return 0, "", false
	}
	parsed, err := strconv.Atoi(parts[0])
	if err != nil || parsed <= 0 {
		return 0, "", false
	}
	return parsed, parts[1], true
}

// isDigits reports whether s is a non-empty ASCII digit string.
func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// manifestTempMiddle returns the portion between "scbake.toml." and ".tmp".
func manifestTempMiddle(name string) string {
	prefix := ManifestFileName + "."
	suffix := ".tmp"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return ""
	}
	return name[len(prefix) : len(name)-len(suffix)]
}
