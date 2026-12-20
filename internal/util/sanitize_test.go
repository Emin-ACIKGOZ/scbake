// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSanitizeModuleName(t *testing.T) {
	// Regression for #263: on the unmodified baseline, "/" and ".." came back
	// as themselves and "." and "" resolved to the current directory name, all
	// with a nil error. Reserved segments must be rejected instead.
	tests := []struct {
		name     string
		input    string
		expected string
		wantErr  bool
	}{
		{
			name:     "Simple Lowercase",
			input:    "myproject",
			expected: "myproject",
			wantErr:  false,
		},
		{
			name:     "Spaces to Hyphens",
			input:    "My Cool Project",
			expected: "my-cool-project",
			wantErr:  false,
		},
		{
			name:     "Extract Base from Path",
			input:    "/home/user/code/Backend Service",
			expected: "backend-service",
			wantErr:  false,
		},
		{
			name:     "Spaces to Hyphens Single Word",
			input:    "my app",
			expected: "my-app",
		},
		{
			name:    "Filesystem Root",
			input:   "/",
			wantErr: true,
		},
		{
			name:    "Parent Segment",
			input:   "..",
			wantErr: true,
		},
		{
			name:    "Parent Segment After Base",
			input:   "some/..",
			wantErr: true,
		},
		{
			name:    "Current Directory",
			input:   ".",
			wantErr: true,
		},
		{
			name:    "Current Directory with Slash",
			input:   "./",
			wantErr: true,
		},
		{
			name:    "Empty",
			input:   "",
			wantErr: true,
		},
		{
			name:    "Leading Dash",
			input:   "-x",
			wantErr: true,
		},
		{
			name:    "Leading Dash Flag",
			input:   "-modfile=custom.mod",
			wantErr: true,
		},
		{
			name:    "Single Dash",
			input:   "-",
			wantErr: true,
		},
		{
			name:    "Leading Space Becomes Dash",
			input:   " my app",
			wantErr: true,
		},
		{
			name:     "Leading Digit",
			input:    "123abc",
			expected: "123abc",
		},
		{
			name:     "Internal Dash",
			input:    "back-end",
			expected: "back-end",
		},
		{
			name:     "Dots Underscores and Hyphens",
			input:    "My.Project_2",
			expected: "my.project_2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SanitizeModuleName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("SanitizeModuleName() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.expected {
				t.Errorf("SanitizeModuleName() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestSanitize(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain ASCII", "demo-service", "demo-service"},
		{"ordinary Unicode", "café 日本語 🚀", "café 日本語 🚀"},
		{"valid replacement char", "a\uFFFDb", "a\uFFFDb"},
		{"literal backslash sequence", `demo\x1b[2J`, `demo\x1b[2J`},
		{"ESC", "\x1b[2J\x1b[31mFAKE\x1b[0m", `\x1b[2J\x1b[31mFAKE\x1b[0m`},
		{"BEL", "notes\x07.txt", `notes\x07.txt`},
		{"CR LF TAB", "a\r\n\tb", `a\x0d\x0a\x09b`},
		{"NUL", "a\x00b", `a\x00b`},
		{"DEL", "a\x7fb", `a\x7fb`},
		{"valid C1 control", "a\u0085b", `a\x85b`},
		{"lone C1 byte", "a\x9bb", `a\x9bb`},
		{"invalid UTF-8 byte", "a\xffb", `a\xffb`},
		{"truncated multibyte sequence", "a\xe2\x82b", `a\xe2\x82b`},
		{"lone continuation byte", "a\x80b", `a\x80b`},
		{"Arabic letter mark", "a\u061cb", `a\u061cb`},
		{"left-to-right mark", "a\u200eb", `a\u200eb`},
		{"right-to-left mark", "a\u200fb", `a\u200fb`},
		{"line separator", "a\u2028b", `a\u2028b`},
		{"paragraph separator", "a\u2029b", `a\u2029b`},
		{"bidi embedding", "a\u202eb", `a\u202eb`},
		{"bidi isolate", "a\u2066b\u2069c", `a\u2066b\u2069c`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Sanitize(tt.in); got != tt.want {
				t.Errorf("Sanitize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestSanitizeErrorPreservesChain pins that the display text is escaped while
// the original error stays reachable for error-chain inspection.
func TestSanitizeErrorPreservesChain(t *testing.T) {
	sentinel := errors.New("sentinel")
	original := fmt.Errorf("read bad\x1b[31m\x07dir: %w", sentinel)

	sanitized := SanitizeError(original)
	if got, want := sanitized.Error(), Sanitize(original.Error()); got != want {
		t.Errorf("SanitizeError().Error() = %q, want %q", got, want)
	}
	if !errors.Is(sanitized, sentinel) {
		t.Errorf("SanitizeError dropped the wrapped sentinel")
	}
	if got := errors.Unwrap(sanitized); got != original {
		t.Errorf("Unwrap() = %v, want the original error", got)
	}

	wrapped := fmt.Errorf("inspecting managed file: %w", sanitized)
	if !errors.Is(wrapped, sentinel) {
		t.Errorf("errors.Is could not inspect through the sanitized wrapper")
	}
	if got, want := wrapped.Error(), "inspecting managed file: "+Sanitize(original.Error()); got != want {
		t.Errorf("wrapped display = %q, want %q", got, want)
	}

	if SanitizeError(nil) != nil {
		t.Errorf("SanitizeError(nil) = %v, want nil", SanitizeError(nil))
	}
}

func TestValidateGoLocalModuleNamePureSegment(t *testing.T) {
	// OS-independent literal validation: filepath.Base would treat backslash
	// and colon as path syntax on Windows, so the pure helper must reject
	// these segment characters on every platform.
	reject := []string{
		"", `a\b`, "a:b", "a/b", `a"b`, "a\nb", "a\tb", "a\rb",
		"a\x00b", "a\x1bb", "a\x7fb", "a\xffb",
		"café", "日本語", "foo.", "...", ".", "..", "-x", "-",
		"con", "CON", "nul", "con.foo", "com1", "lpt9",
		"foo~1", "foo~1.x", "a~1.b", "a~1.bc",
		"go", "toolchain",
		"a;b", "a*b", "a?b", "a[b]", "a{b}", "a|b", "a<b", "a>b",
		"a'b", "a%20b", "a#b", "a@b", "a(b)", "a,b", "a=b", "a`b", "a$b", "a&b", "a!b",
	}
	for _, in := range reject {
		err := ValidateGoLocalModuleName(in)
		if err == nil {
			t.Errorf("ValidateGoLocalModuleName(%q) = nil, want error on all OSes", in)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "invalid module name") {
			t.Errorf("ValidateGoLocalModuleName(%q) error = %q; want invalid module name", in, msg)
		}
		for i := 0; i < len(msg); i++ {
			c := msg[i]
			if (c < 0x20 && c != '\n') || c == 0x7f {
				t.Errorf("ValidateGoLocalModuleName(%q) error %q contains raw control byte 0x%02x", in, msg, c)
				break
			}
		}
	}

	accept := []string{
		"ap3", ".hidden", "a..b", "foo..bar", "a+b", "a~b", "foo-", "a-b", "a_b",
		"123abc", "my-cool-app", "my.project_2", "con+foo", "com0",
		"a.b~1", "a.~1", "..a", "foo~", "go.foo", "a++b",
		"A_B", "Example.COM", "Go", "TOOLCHAIN", "k", "i",
	}
	for _, in := range accept {
		if err := ValidateGoLocalModuleName(in); err != nil {
			t.Errorf("ValidateGoLocalModuleName(%q) = %v, want nil on all OSes", in, err)
		}
	}
}
