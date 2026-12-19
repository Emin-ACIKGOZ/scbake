// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package proc

// State describes whether a PID still names the recorded process incarnation.
type State int

const (
	// Dead means no process has the PID, or a verified start token shows the
	// PID now belongs to a different process incarnation.
	Dead State = iota
	// Live means the PID exists and its start token matches the recorded one.
	Live
	// Unknown means the PID exists but its incarnation could not be verified
	// because the owner token is missing, malformed, or unreadable.
	Unknown
)

const maxStartTokenLen = 32

// ValidStartToken reports whether token is a syntactically valid process start
// token. Tokens are non-empty ASCII decimal integers bounded in length so
// untrusted journal values cannot be mistaken for a verified incarnation.
func ValidStartToken(token string) bool {
	if token == "" || len(token) > maxStartTokenLen {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return false
		}
	}
	return true
}

// Alive reports whether pid exists and has not been proven to belong to a
// different process incarnation. Unknown is treated as alive so callers keep
// unverifiable residue rather than deleting a possibly live owner's state.
func Alive(pid int, ownerStart string) bool {
	return StateOf(pid, ownerStart) != Dead
}
