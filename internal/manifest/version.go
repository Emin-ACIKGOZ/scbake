// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"fmt"
	"scbake/internal/util"
	"strings"
	"unicode/utf8"
)

// supportedSchemaVersions is the strict allowlist of manifest schema versions
// this binary understands. DefaultSbakeVersion must remain in this list so a
// manifest this binary writes can always be loaded again.
var supportedSchemaVersions = []string{
	"v0.0.1",
	"v0.1.0",
	"v0.2.0",
	DefaultSbakeVersion,
}

// Limits keep untrusted version strings and parser details from flooding or
// manipulating the terminal. The raw prefix is bounded before sanitizing, so
// control characters that expand to escape sequences stay bounded too.
const (
	maxSchemaVersionDisplayBytes = 48
	maxDecodeDetailBytes         = 512
)

const corruptDecodeGuidance = "fix the TOML syntax, value types, or encoding, " +
	"restore scbake.toml from version control or an external backup, or move it " +
	"aside (this discards recorded state) and regenerate with 'scbake apply' " +
	"(or 'scbake new' for a new directory). scbake does not keep a durable " +
	"backup; if a run was interrupted, try 'scbake recover'."

// schemaCore is a MAJOR.MINOR.PATCH triple kept as decimal strings so version
// comparison never depends on integer width or overflow.
type schemaCore struct {
	major string
	minor string
	patch string
}

type parsedSchemaVersion struct {
	core   schemaCore
	suffix string
}

var maxSupportedSchemaCore = mustParseSchemaCore(DefaultSbakeVersion)

func mustParseSchemaCore(version string) schemaCore {
	parsed, ok := parseSchemaVersion(version)
	if !ok || parsed.suffix != "" {
		panic("manifest: invalid DefaultSbakeVersion " + version)
	}
	return parsed.core
}

// validateSchemaVersion enforces the strict allowlist of manifest schema
// versions. Absent and empty values are defaulted before this is called.
func validateSchemaVersion(raw string) error {
	parsed, ok := parseSchemaVersion(raw)
	if !ok {
		return invalidSchemaVersionError(raw)
	}

	// A SemVer-like pre-release/build suffix on an older or equal core is not
	// an accepted schema spelling. A newer core stays classified as newer so
	// the user is told to upgrade rather than to repair a value.
	if parsed.suffix != "" && compareSchemaCore(parsed.core, maxSupportedSchemaCore) <= 0 {
		return invalidSchemaVersionError(raw)
	}

	if compareSchemaCore(parsed.core, maxSupportedSchemaCore) > 0 {
		return fmt.Errorf(
			"unsupported manifest schema version %q: created by a newer scbake; upgrade scbake (supported: %s)",
			displaySchemaVersion(raw), supportedSchemaList(),
		)
	}

	if parsed.suffix != "" {
		return invalidSchemaVersionError(raw)
	}

	if isSupportedSchemaVersion(raw) {
		return nil
	}

	return fmt.Errorf(
		"unsupported manifest schema version %q: not supported by this scbake (supported: %s)",
		displaySchemaVersion(raw), supportedSchemaList(),
	)
}

func supportedSchemaList() string {
	return strings.Join(supportedSchemaVersions, ", ")
}

func isSupportedSchemaVersion(raw string) bool {
	for _, supported := range supportedSchemaVersions {
		if raw == supported || raw == strings.TrimPrefix(supported, "v") {
			return true
		}
	}
	return false
}

func invalidSchemaVersionError(raw string) error {
	return fmt.Errorf(
		"invalid scbake_version %q: expected MAJOR.MINOR.PATCH with optional leading 'v'; fix scbake_version in scbake.toml",
		displaySchemaVersion(raw),
	)
}

// parseSchemaVersion parses an optional single lowercase leading 'v', a strict
// MAJOR.MINOR.PATCH core (no leading zeros), and an optional valid SemVer
// pre-release/build suffix. It allocates no numeric conversions.
func parseSchemaVersion(raw string) (parsedSchemaVersion, bool) {
	s := strings.TrimPrefix(raw, "v")

	corePart := s
	suffix := ""
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		corePart = s[:i]
		suffix = s[i:]
	}

	parts := strings.Split(corePart, ".")
	const schemaCoreParts = 3
	if len(parts) != schemaCoreParts {
		return parsedSchemaVersion{}, false
	}
	for _, part := range parts {
		if !validNumericIdentifier(part) {
			return parsedSchemaVersion{}, false
		}
	}
	if suffix != "" && !validSchemaSuffix(suffix) {
		return parsedSchemaVersion{}, false
	}
	return parsedSchemaVersion{
		core:   schemaCore{major: parts[0], minor: parts[1], patch: parts[2]},
		suffix: suffix,
	}, true
}

// validNumericIdentifier requires ASCII digits with no leading zero except for
// the single digit "0".
func validNumericIdentifier(s string) bool {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	return true
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isSemVerIdentifierChar(c byte) bool {
	return isASCIIDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-'
}

func validSchemaSuffix(s string) bool {
	if strings.HasPrefix(s, "-") {
		rest := s[1:]
		pre := rest
		build := ""
		hasBuild := false
		if i := strings.IndexByte(rest, '+'); i >= 0 {
			pre = rest[:i]
			build = rest[i+1:]
			hasBuild = true
		}
		if !validSemVerIdentifiers(pre, true) {
			return false
		}
		return !hasBuild || validSemVerIdentifiers(build, false)
	}
	if strings.HasPrefix(s, "+") {
		return validSemVerIdentifiers(s[1:], false)
	}
	return false
}

func validSemVerIdentifiers(s string, prerelease bool) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !validSemVerIdentifier(part, prerelease) {
			return false
		}
	}
	return true
}

func validSemVerIdentifier(s string, prerelease bool) bool {
	if s == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isASCIIDigit(c) {
			continue
		}
		allDigits = false
		if !isSemVerIdentifierChar(c) {
			return false
		}
	}
	return !prerelease || !allDigits || len(s) == 1 || s[0] != '0'
}

func compareSchemaCore(a, b schemaCore) int {
	if cmp := compareNumericString(a.major, b.major); cmp != 0 {
		return cmp
	}
	if cmp := compareNumericString(a.minor, b.minor); cmp != 0 {
		return cmp
	}
	return compareNumericString(a.patch, b.patch)
}

// compareNumericString compares decimal strings without leading zeros by length
// then lexicographically, avoiding integer overflow on huge components.
func compareNumericString(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// displaySchemaVersion sanitizes and bounds an untrusted version value for
// quoting in an error message.
func displaySchemaVersion(raw string) string {
	return sanitizeBounded(raw, maxSchemaVersionDisplayBytes)
}

// sanitizeBounded truncates raw on a UTF-8 boundary before escaping terminal
// controls so the escaped form is also bounded.
func sanitizeBounded(raw string, maxBytes int) string {
	prefix := raw
	truncated := false
	if len(prefix) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(prefix[cut]) {
			cut--
		}
		prefix = prefix[:cut]
		truncated = true
	}
	clean := util.Sanitize(prefix)
	if truncated {
		clean += "..."
	}
	return clean
}

// manifestDecodeError keeps the original decoder error available to
// errors.Is/errors.As while presenting sanitized, bounded parser detail plus
// fixed single-line recovery guidance.
type manifestDecodeError struct {
	detail string
	err    error
}

func (e *manifestDecodeError) Error() string {
	return "failed to decode manifest: " + e.detail + "; recovery: " + corruptDecodeGuidance
}

func (e *manifestDecodeError) Unwrap() error {
	return e.err
}
