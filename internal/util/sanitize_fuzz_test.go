// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// fuzzSanitizeEscapable reports the exact byte/format control set documented by
// Sanitize: C0 controls, DEL, C1 controls (including U+009B), and the listed
// bidi/line format controls. It intentionally does not widen to all Unicode Cf.
func fuzzSanitizeEscapable(r rune) bool { //nolint:cyclop // exact documented escaped-rune set is intentionally explicit
	return r <= 0x1f || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
		r == 0x061c || (r >= 0x200e && r <= 0x200f) ||
		(r >= 0x2028 && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069)
}

// checkFuzzSanitizeOutput validates the output-only invariant: valid UTF-8
// containing no raw byte or format control, and idempotent under Sanitize.
func checkFuzzSanitizeOutput(out string) error {
	if !utf8.ValidString(out) {
		return fmt.Errorf("output is not valid UTF-8: %q", out)
	}
	for _, r := range out {
		if fuzzSanitizeEscapable(r) {
			return fmt.Errorf("output contains raw control %U: %q", r, out)
		}
	}
	if got := Sanitize(out); got != out {
		return fmt.Errorf("sanitize is not idempotent: %q -> %q", out, got)
	}
	return nil
}

// checkFuzzSanitizeInvalidBytes verifies that every invalid UTF-8 byte in the
// input is rendered as a lowercase \xNN escape in the output. Sanitize escapes
// each invalid byte individually while decoding the input.
func checkFuzzSanitizeInvalidBytes(input, out string) error {
	for i := 0; i < len(input); {
		r, size := utf8.DecodeRuneInString(input[i:])
		if r == utf8.RuneError && size == 1 {
			escape := fmt.Sprintf(`\x%02x`, input[i])
			if !strings.Contains(out, escape) {
				return fmt.Errorf("invalid byte 0x%02x not escaped as %s in %q", input[i], escape, out)
			}
			i++
			continue
		}
		i += size
	}
	return nil
}

// checkFuzzSanitizeOrdinary verifies that input containing no escapable rune
// (including zero-width joiner U+200D, which is not in the exact escaped set)
// is returned unchanged.
func checkFuzzSanitizeOrdinary(input, out string) error {
	if !utf8.ValidString(input) {
		return nil
	}
	for _, r := range input {
		if fuzzSanitizeEscapable(r) {
			return nil
		}
	}
	if out != input {
		return fmt.Errorf("ordinary text changed: %q -> %q", input, out)
	}
	return nil
}

// FuzzSanitize checks the Sanitize contract over arbitrary byte strings:
// valid UTF-8 output, no raw C0/DEL/C1 or documented bidi/line controls,
// invalid UTF-8 bytes escaped as \xNN, ordinary text preserved, and
// idempotence.
func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		"plain text",
		"a\x1b[31mred\x1b[0m",
		"line\nbreak\t",
		"del\x7f",
		"c1\u0085",
		"c1\u009b31m",
		"bidi\u202e",
		"zero\u200dwidth",
		"invalid\xff\xfe",
		strings.Repeat("x", 64),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := Sanitize(s)
		if err := checkFuzzSanitizeOutput(out); err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(s) {
			if err := checkFuzzSanitizeInvalidBytes(s, out); err != nil {
				t.Fatal(err)
			}
		}
		if err := checkFuzzSanitizeOrdinary(s, out); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSanitizeFuzzNegativeControl(t *testing.T) {
	if got := Sanitize("a\u009bb"); got != `a\x9bb` {
		t.Fatalf("Sanitize C1 not escaped as expected: %q", got)
	}
	if got := Sanitize("zero\u200dwidth"); got != "zero\u200dwidth" {
		t.Fatalf("Sanitize changed zero-width joiner: %q", got)
	}

	if checkFuzzSanitizeOutput("raw\x1b") == nil {
		t.Fatal("oracle accepted a raw C0 control in output")
	}
	if checkFuzzSanitizeOutput(string([]byte{0xff})) == nil {
		t.Fatal("oracle accepted invalid UTF-8 output")
	}
	if checkFuzzSanitizeOutput("bidi\u202e") == nil {
		t.Fatal("oracle accepted a raw bidi control in output")
	}
	if checkFuzzSanitizeOrdinary("plain", "changed") == nil {
		t.Fatal("oracle accepted changed ordinary text")
	}
	if checkFuzzSanitizeInvalidBytes(string([]byte{0xff}), "unmodified") == nil {
		t.Fatal("oracle accepted an unescaped invalid byte")
	}
}
