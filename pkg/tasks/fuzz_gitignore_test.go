// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build go1.18

package tasks

import (
	"os"
	"path/filepath"
	"scbake/internal/types"
	"strings"
	"testing"
)

type contentIdempotencySeed struct {
	name        string
	existing    string
	content     string
	wantPresent bool
}

// FuzzContentAlreadyPresentIdempotency exercises AppendFileTask.Execute at the
// observable file boundary. For every input it asserts that already-present
// content leaves the file byte-identical (no duplicate write) while absent
// content is appended exactly once using the documented newline separator, and
// that a second execution is a no-op.
//
//nolint:cyclop // Fuzz oracle checks seed expectations, first execution, and idempotent second execution.
func FuzzContentAlreadyPresentIdempotency(f *testing.F) {
	seeds := []contentIdempotencySeed{
		// Empty file and whitespace-only content are treated as present no-ops.
		{name: "empty file and content", existing: "", content: "", wantPresent: true},
		{name: "whitespace-only content", existing: ".scbake/\n", content: " \t\n", wantPresent: true},
		// Plain .gitignore content absent from the file.
		{name: "plain absent", existing: "vendor/\n*.log\n", content: ".scbake/\n", wantPresent: false},
		// Existing file without a trailing newline and a partial line.
		{name: "existing without trailing newline", existing: "vendor/", content: "*.log", wantPresent: false},
		// Content already present (single line, multiline).
		{name: "exact present line", existing: ".scbake/\n", content: ".scbake/\n", wantPresent: true},
		{name: "present multiline block", existing: "a\nb\nc\n", content: "b\nc", wantPresent: true},
		// Content absent despite sharing lines.
		{name: "similar but different block", existing: "a\nb\nc\n", content: "b\nd", wantPresent: false},
		// A substring is not a standalone line-aligned block and must append.
		{name: "substring is not a standalone block", existing: "some-extra-content", content: "content", wantPresent: false},
		// CRLF and comments.
		{name: "CRLF comment line", existing: "# .scbake/\r\nvendor/\r\n", content: ".scbake/\n", wantPresent: false},
		{name: "CRLF comment only", existing: "# .scbake/\r\n", content: ".scbake/\n", wantPresent: false},
		{name: "CRLF multiline present", existing: "line1\r\nline2\r\nline3", content: "line2", wantPresent: true},
		// Leading/trailing blank lines in content.
		{name: "leading/trailing blanks absent", existing: "x\n", content: "\nscbake/\n\n", wantPresent: false},
		{name: "internal blank line present", existing: "a\n\nb\n", content: "a\n\nb", wantPresent: true},
		// Indentation differences on line edges are ignored.
		{name: "indentation-insensitive block", existing: "  indented\n\tblock\n", content: "indented\nblock", wantPresent: true},
	}
	for _, seed := range seeds {
		if got := contentAlreadyPresent(seed.existing, seed.content); got != seed.wantPresent {
			f.Fatalf("seed %s: contentAlreadyPresent(%q, %q) = %v, want %v",
				seed.name, seed.existing, seed.content, got, seed.wantPresent)
		}
		f.Add(seed.existing, seed.content)
	}

	f.Fuzz(func(t *testing.T, existing, content string) {
		present := contentAlreadyPresent(existing, content)

		dir := t.TempDir()
		filePath := filepath.Join(dir, "f")
		if err := os.WriteFile(filePath, []byte(existing), 0o600); err != nil {
			t.Fatalf("seeding append target: %v", err)
		}

		task := &AppendFileTask{FilePath: "f", Content: content}
		tc := types.TaskContext{TargetPath: dir}
		if err := task.Execute(tc); err != nil {
			t.Fatalf("Execute() failed: %v", err)
		}

		//nolint:gosec // test fixture created inside t.TempDir()
		got, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("reading append target after Execute: %v", err)
		}

		want := []byte(existing)
		if !present {
			if len(want) > 0 && want[len(want)-1] != '\n' {
				want = append(want, '\n')
			}
			want = append(want, content...)
		}
		if string(got) != string(want) {
			t.Fatalf("Execute() wrote %q, want %q (existing=%q content=%q present=%v)",
				got, want, existing, content, present)
		}

		if err := task.Execute(tc); err != nil {
			t.Fatalf("second Execute() failed: %v", err)
		}
		//nolint:gosec // test fixture created inside t.TempDir()
		final, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("reading append target after second Execute: %v", err)
		}
		if string(final) != string(want) {
			t.Fatalf("second Execute() was not idempotent: wrote %q, want %q (existing=%q content=%q present=%v)",
				final, want, existing, content, present)
		}
	})
}

// FuzzGitignoreIgnoresInternalState checks that only the four supported
// standalone .gitignore spellings are recognized. Surrounding text, comments,
// path prefixes, and arbitrary bytes must not produce a false positive, while
// trailing spaces, tabs, and CR must not hide a real entry. Leading whitespace
// is part of the Git pattern and must not be trimmed.
func FuzzGitignoreIgnoresInternalState(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte("vendor/\n*.log\nnode_modules/\n"))
	f.Add([]byte(".scbake")) // no trailing newline
	f.Add([]byte(".scbake/"))
	f.Add([]byte("/.scbake/"))
	f.Add([]byte("# .scbake/"))
	f.Add([]byte("foo/.scbake/"))
	f.Add([]byte(".scbake/\r\n"))
	f.Add([]byte("vendor/\r\n.scbake\r\n*.log\r\n"))
	f.Add([]byte(".scbake/ \t\r\n")) // trailing whitespace only
	f.Add([]byte("  .scbake/\n"))    // leading whitespace is part of the pattern
	f.Add([]byte("\x00\xff.scbake/\x00\n"))
	f.Add([]byte(".scbake/\nfoo\n"))

	spellings := []string{".scbake", ".scbake/", "/.scbake", "/.scbake/"}

	f.Fuzz(func(t *testing.T, input []byte) {
		got := gitignoreIgnoresInternalState(input)

		// Independent specification: true iff at least one line with only
		// trailing spaces/tabs/CR removed is exactly one of the supported
		// spellings.
		want := false
		var kept []string
		for _, line := range strings.Split(string(input), "\n") {
			trimmed := strings.TrimRight(line, " \t\r")
			isSpelling := false
			for _, spelling := range spellings {
				if trimmed == spelling {
					isSpelling = true
					break
				}
			}
			if isSpelling {
				want = true
				continue
			}
			kept = append(kept, line)
		}
		if got != want {
			t.Fatalf("gitignoreIgnoresInternalState(%q) = %v, want %v", input, got, want)
		}

		// Nothing other than an exact spelling line may match: removing every
		// spelling line must leave a non-matching input.
		if got && gitignoreIgnoresInternalState([]byte(strings.Join(kept, "\n"))) {
			t.Fatalf("non-spelling lines matched: input=%q remaining=%q", input, strings.Join(kept, "\n"))
		}

		// CRLF normalization must not change the result.
		lf := strings.ReplaceAll(string(input), "\r\n", "\n")
		if lf != string(input) && gitignoreIgnoresInternalState([]byte(lf)) != got {
			t.Fatalf("CRLF normalization changed result: input=%q lf=%q", input, lf)
		}
	})
}
