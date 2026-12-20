// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	hexDigits = "0123456789abcdef"

	// hexByteWidth and hexRuneWidth are the number of hex digits in the \xNN
	// and \uNNNN escapes; bitsPerHexDigit positions each digit.
	hexByteWidth    = 2
	hexRuneWidth    = 4
	bitsPerHexDigit = 4
	hexDigitMask    = 0xf

	byteEscape = `\x`
	runeEscape = `\u`
)

// Byte-range controls, escaped as \xNN.
const (
	controlLast = 0x1f
	del         = 0x7f
	c1First     = 0x80
	c1Last      = 0x9f
)

// Unicode line and bidi format controls, escaped as \uNNNN.
const (
	arabicLetterMark  = '\u061c'
	leftToRightMark   = '\u200e'
	rightToLeftMark   = '\u200f'
	lineSeparator     = '\u2028'
	bidiEmbeddingLast = '\u202e'
	bidiIsolateFirst  = '\u2066'
	bidiIsolateLast   = '\u2069'
)

// ResolveModuleNameTarget resolves a "." target against the invocation
// directory, because a real `new` run plans from inside the project it just
// created. Other spellings are returned unchanged.
func ResolveModuleNameTarget(path string) (string, error) {
	if path == "" || filepath.Clean(path) != "." {
		return path, nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving target path: %w", err)
	}
	return abs, nil
}

// SanitizeModuleName derives a normalized single-segment module-name candidate
// from a path. It takes the base name, lowercases it, and replaces spaces with
// hyphens. It returns an error if the resulting name is empty, is a reserved
// path segment (".", "..", or a separator such as "/"), or starts with a dash,
// which `go mod init` would parse as a flag.
//
// It does not validate the remaining local Go module-path grammar. The Go
// language handler validates default-derived names with
// ValidateGoLocalModuleName before planning; explicit module_path values remain
// verbatim and Go-authoritative (subject to the handler's leading-dash and
// whitespace checks). Other callers use this helper for non-Go project names.
// Lowercasing happens before Go validation, so Unicode inputs whose lowercase
// form becomes ASCII (such as Kelvin sign K to "k" or İ to "i") pass, while
// invalid UTF-8 becomes U+FFFD and is rejected.
func SanitizeModuleName(path string) (string, error) {
	// An empty path has no base name of its own, and a path that cleans to "."
	// names the current directory rather than a project, so neither can supply
	// a module name.
	if filepath.Clean(path) == "." {
		return "", fmt.Errorf("invalid module name %q: not a directory name", path)
	}

	// Get the base name (e.g., "my cool app")
	name := filepath.Base(path)
	if name == "." || name == "/" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		name = filepath.Base(abs)
	}

	// Sanitize the name
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "-")

	// Reject rather than normalize, so the name is not silently altered.
	// A reserved segment would make Go reject or reinterpret the module path.
	switch name {
	case "", ".", "..":
		return "", fmt.Errorf("invalid module name %q: reserved path segment", name)
	}
	if strings.ContainsRune(name, filepath.Separator) {
		return "", fmt.Errorf("invalid module name %q: contains a path separator", name)
	}
	if strings.HasPrefix(name, "-") {
		return "", fmt.Errorf("invalid module name %q: leading dash", name)
	}

	return name, nil
}

// badWindowsNames mirrors the reserved DOS device names rejected by Go's
// module.CheckImportPath for path elements.
var badWindowsNames = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}

// importPathRuneOK reports whether r is allowed in a single local Go module
// path element by module.CheckImportPath (an import path, not a remote module
// path): ASCII alphanumerics plus - . _ ~ and +.
func importPathRuneOK(r rune) bool {
	if r >= utf8.RuneSelf {
		return false
	}
	return strings.ContainsRune("-._~+", r) ||
		('0' <= r && r <= '9') ||
		('A' <= r && r <= 'Z') ||
		('a' <= r && r <= 'z')
}

// ValidateGoLocalModuleName validates a single-segment local Go module name.
// It mirrors the observable Go 1.27.5 `go mod init` check for such a name:
// module.CheckImportPath (not remote module.CheckPath or the stricter
// go.dev/ref/mod prose), module.CheckReservedModulePath ("go" and
// "toolchain" only), and vacuous single-segment SplitPathVersion. It is pure
// string validation with no filesystem/filesystem-path semantics.
//
// The accepted set intentionally includes local names such as ".hidden",
// "ap3", "a..b", "a+b", "a~b", "Example.COM", and "com0" that the installed
// toolchain accepts. It rejects empty or invalid UTF-8 input, leading dash,
// all-dot and trailing-dot elements, characters outside the import-path
// allowlist, Windows device names before the first dot (COM1-COM9/LPT1-LPT9,
// not COM0), a tilde followed by ASCII digits before the first dot, and the
// exact reserved names "go" and "toolchain" (case-sensitive: the sanitizer
// lowercases before calling, so directories "Go"/"TOOLCHAIN" are rejected
// there).
//
// The accepted grammar tracks the supported Go toolchain and must be
// re-verified when Go updates; differential oracle tests compare it against
// the installed `go mod init`.
func ValidateGoLocalModuleName(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("invalid module name %q: invalid UTF-8", name)
	}
	if name == "" {
		return fmt.Errorf("invalid module name %q: empty name", name)
	}
	if name[0] == '-' {
		return fmt.Errorf("invalid module name %q: leading dash", name)
	}
	if name == "go" || name == "toolchain" {
		return fmt.Errorf("invalid module name %q: reserved module path", name)
	}
	return validateGoLocalModuleElement(name)
}

// validateGoLocalModuleElement validates the path-element grammar for a
// single-segment local Go module name: not all dots, no trailing dot, only
// import-path runes, no Windows device prefix, and no tilde-digit suffix.
func validateGoLocalModuleElement(name string) error {
	if strings.Count(name, ".") == len(name) {
		return fmt.Errorf("invalid module name %q: invalid path element", name)
	}
	if name[len(name)-1] == '.' {
		return fmt.Errorf("invalid module name %q: trailing dot in path element", name)
	}
	for _, r := range name {
		if !importPathRuneOK(r) {
			return fmt.Errorf("invalid module name %q: invalid character %q", name, r)
		}
	}
	short := name
	if i := strings.Index(short, "."); i >= 0 {
		short = short[:i]
	}
	if err := validateWindowsDeviceName(name, short); err != nil {
		return err
	}
	return validateTildeDigitSuffix(name, short)
}

// validateWindowsDeviceName rejects Windows reserved device prefixes before
// the first dot, matching Go's badWindowsNames list and case-insensitive
// comparison.
func validateWindowsDeviceName(name, short string) error {
	for _, bad := range badWindowsNames {
		if strings.EqualFold(bad, short) {
			return fmt.Errorf("invalid module name %q: %q disallowed as path element component on Windows", name, short)
		}
	}
	return nil
}

// validateTildeDigitSuffix rejects a prefix before the first dot ending in a
// tilde followed by one or more ASCII digits, matching Go's Windows
// short-name check.
func validateTildeDigitSuffix(name, short string) error {
	tilde := strings.LastIndexByte(short, '~')
	if tilde < 0 || tilde >= len(short)-1 {
		return nil
	}
	for _, r := range short[tilde+1:] {
		if r < '0' || r > '9' {
			return nil
		}
	}
	return fmt.Errorf("invalid module name %q: trailing tilde and digits in path element", name)
}

// Sanitize renders terminal control characters in s as literal backslash
// escapes so untrusted manifest values cannot move the cursor, recolor the
// terminal, emit OSC sequences, create forged lines, or inject lines into a CI
// log.
//
// C0 controls (0x00-0x1f, including ESC, BEL, CR, LF, and TAB), DEL (0x7f), and
// C1 controls (0x80-0x9f) become \xNN. Invalid UTF-8 bytes, including lone C1
// bytes and truncated multibyte sequences, become \xNN as well, so they can
// never reach a terminal raw. Unicode line and bidi format controls (U+061C,
// U+200E-U+200F, U+2028-U+202E, and U+2066-U+2069) become \uNNNN.
//
// Everything else, including ordinary Unicode and existing literal backslash
// sequences, is returned unchanged.
//
// This function always renders byte controls as \xNN. A composed message that
// also quotes an untrusted value with %q may show Go's own short escapes (for
// example \a for BEL) for those same bytes, so the representation is not
// uniform across the whole message; only this function's output is.
func Sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		invalid := r == utf8.RuneError && size == 1
		prefix, width, ok := escapeFor(r, invalid)
		if !ok {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		if invalid {
			// Escape the offending byte rather than the replacement rune.
			r = rune(s[i])
		}
		writeHexEscape(&b, prefix, r, width)
		changed = true
		i += size
	}
	if !changed {
		return s
	}
	return b.String()
}

// sanitizedError wraps an error with a terminal-safe rendering while keeping
// the original error available to errors.Is and errors.As.
type sanitizedError struct {
	err error
}

// Error returns the sanitized display text of the wrapped error.
func (e *sanitizedError) Error() string { return Sanitize(e.err.Error()) }

// Unwrap exposes the original error so error-chain inspection still works.
func (e *sanitizedError) Unwrap() error { return e.err }

// SanitizeError returns an error whose Error text is safe to display and whose
// Unwrap returns err. Use it with %w so wrapped failures stay inspectable with
// errors.Is and errors.As while their displayed text escapes terminal controls.
func SanitizeError(err error) error {
	if err == nil {
		return nil
	}
	return &sanitizedError{err: err}
}

// escapeFor reports how to escape r for terminal display: the escape prefix,
// the number of hex digits, and whether r needs escaping at all. invalid marks
// a byte that is not valid UTF-8.
func escapeFor(r rune, invalid bool) (prefix string, width int, ok bool) {
	switch {
	case invalid:
		return byteEscape, hexByteWidth, true
	case isByteControl(r):
		return byteEscape, hexByteWidth, true
	case isFormatControl(r):
		return runeEscape, hexRuneWidth, true
	default:
		return "", 0, false
	}
}

// isByteControl reports C0 controls, DEL, and C1 controls.
func isByteControl(r rune) bool {
	return r <= controlLast || r == del || (r >= c1First && r <= c1Last)
}

// isFormatControl reports Unicode line and bidi format controls.
func isFormatControl(r rune) bool {
	return r == arabicLetterMark ||
		(r >= leftToRightMark && r <= rightToLeftMark) ||
		(r >= lineSeparator && r <= bidiEmbeddingLast) ||
		(r >= bidiIsolateFirst && r <= bidiIsolateLast)
}

// writeHexEscape appends escape followed by width lowercase hex digits for r.
func writeHexEscape(b *strings.Builder, escape string, r rune, width int) {
	b.WriteString(escape)
	for shift := (width - 1) * bitsPerHexDigit; shift >= 0; shift -= bitsPerHexDigit {
		b.WriteByte(hexDigits[(r>>uint(shift))&hexDigitMask])
	}
}
