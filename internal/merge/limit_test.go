// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package merge

import (
	"bytes"
	"math"
	"math/rand"
	"testing"

	"scbake/internal/util/fileutil"
)

// TestMerge_OversizedRejectedWithoutLineAllocation is the issue #265
// fail-before/pass-after regression: on the pre-fix implementation the
// 3000-line fixture splits all three inputs (about 9,036 allocations per
// call); after the pre-check it must allocate no line slices.
func TestMerge_OversizedRejectedWithoutLineAllocation(t *testing.T) {
	base := bytes.Repeat([]byte("base\n"), 3000)
	ours := bytes.Repeat([]byte("ours\n"), 3000)
	theirs := bytes.Repeat([]byte("theirs\n"), 3000)

	allocs := testing.AllocsPerRun(5, func() {
		got, status := Merge(base, ours, theirs)
		if status != NotText {
			t.Fatalf("status = %v, want NotText", status)
		}
		if got != nil {
			t.Fatalf("NotText returned %d bytes, want nil", len(got))
		}
	})
	if allocs > 10 {
		t.Errorf("oversized Merge allocated %v times per call, want no per-line allocation", allocs)
	}
}

func TestCountLinesMatchesSplitLines(t *testing.T) {
	edges := [][]byte{
		nil, []byte(""), []byte("a"), []byte("a\n"), []byte("a\r"), []byte("a\r\n"),
		[]byte("\n\n\n"), []byte("\r\n\r\n"), []byte("a\x00b\n"), []byte("a\x00b"),
		[]byte("x\r\ny"), []byte("x\ry\n"),
	}
	for i, edge := range edges {
		if got, want := countLines(edge), len(splitLines(edge, countLines(edge))); got != want {
			t.Fatalf("edge %d countLines(%q) = %d, len(splitLines) = %d", i, edge, got, want)
		}
	}
	rng := rand.New(rand.NewSource(265)) //nolint:gosec // deterministic property fixture, not security-sensitive
	alphabet := []byte("ab\r\n\x00 ")
	for i := 0; i < 50000; i++ {
		n := rng.Intn(96)
		if i%100 == 0 {
			n = rng.Intn(1024)
		}
		b := make([]byte, n)
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		if got, want := countLines(b), len(splitLines(b, countLines(b))); got != want {
			t.Fatalf("random %d len=%d countLines=%d len(splitLines)=%d data=%q", i, len(b), got, want, b)
		}
	}
}

func TestMergeWithLimitsBoundaries(t *testing.T) {
	base := []byte("a\nb\n")    // 2 lines, 4 bytes
	ours := []byte("a\nB\n")    // 2 lines, 4 bytes
	theirs := []byte("a\nb\nT") // 3 lines, 5 bytes

	cases := []struct {
		name     string
		base     []byte
		ours     []byte
		theirs   []byte
		maxBytes int64
		maxLines int
		want     Status
	}{
		{
			name: "byte cap minus one rejects",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 4, maxLines: 10, want: NotText,
		},
		{
			name: "byte cap exact accepts",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 5, maxLines: 10, want: Conflict,
		},
		{
			name: "byte cap plus one accepts",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 6, maxLines: 10, want: Conflict,
		},
		{
			name: "line cap minus one rejects",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 100, maxLines: 2, want: NotText,
		},
		{
			name: "line cap exact accepts",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 100, maxLines: 3, want: Conflict,
		},
		{
			name: "line cap plus one accepts",
			base: base, ours: ours, theirs: theirs,
			maxBytes: 100, maxLines: 4, want: Conflict,
		},
		{
			name: "empty base over line cap rejects",
			base: nil, ours: []byte("a\nb\nc\n"), theirs: []byte("x\ny\n"),
			maxBytes: 100, maxLines: 2, want: NotText,
		},
		{
			name: "empty base within line cap accepts",
			base: nil, ours: []byte("a\nb\n"), theirs: []byte("x\n"),
			maxBytes: 100, maxLines: 2, want: Conflict,
		},
		{
			name: "three single-line inputs over byte cap reject",
			base: []byte("aaaaa"), ours: []byte("bbbbb"), theirs: []byte("ccccc"),
			maxBytes: 4, maxLines: 10, want: NotText,
		},
		{
			name: "single-line inputs at byte cap accept",
			base: []byte("aaaa"), ours: []byte("bbbb"), theirs: []byte("cccc"),
			maxBytes: 4, maxLines: 10, want: Conflict,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, status := mergeWithLimits(tc.base, tc.ours, tc.theirs, tc.maxBytes, tc.maxLines)
			if status != tc.want {
				t.Fatalf("status = %v, want %v (got %q)", status, tc.want, got)
			}
			if tc.want == NotText && got != nil {
				t.Errorf("NotText returned %d bytes, want nil", len(got))
			}
		})
	}
}

func TestMergeIdentityFastPathWinsBeforeCaps(t *testing.T) {
	base := bytes.Repeat([]byte("same\n"), 10)
	theirs := bytes.Repeat([]byte("other\n"), 10)
	const maxBytes = 16
	const maxLines = 2

	// The equal-side identity fast path preserves Clean even over both caps.
	allocs := testing.AllocsPerRun(5, func() {
		got, status := mergeWithLimits(base, base, theirs, maxBytes, maxLines)
		if status != Clean {
			t.Fatalf("status = %v, want Clean", status)
		}
		if !bytes.Equal(got, theirs) {
			t.Fatalf("identity result does not match theirs")
		}
	})
	if allocs > 10 {
		t.Errorf("identity fast path allocated %v times, want no line allocation", allocs)
	}

	// Differing over-cap inputs still reach the caps and return NotText.
	if _, status := mergeWithLimits(base, theirs, base[:len(base)-1], maxBytes, maxLines); status != NotText {
		t.Errorf("over-cap differing inputs status = %v, want NotText", status)
	}
}

func TestExceedsCellBudgetDivisionSafe(t *testing.T) {
	if exceedsCellBudget(0, math.MaxInt) {
		t.Error("empty base must not multiply changed lines")
	}
	if !exceedsCellBudget(2, math.MaxInt) {
		t.Error("near-MaxInt changed lines must exceed the cell budget without overflow")
	}
	if exceedsCellBudget(1, MaxCells) {
		t.Error("exactly MaxCells must be accepted")
	}
	if !exceedsCellBudget(1, MaxCells+1) {
		t.Error("MaxCells+1 must be rejected")
	}
}

func TestMergeDefaultCapsUseDocumentedConstants(t *testing.T) {
	if fileutil.MaxInputBytes != 64<<20 {
		t.Errorf("fileutil.MaxInputBytes = %d, want %d", fileutil.MaxInputBytes, int64(64<<20))
	}
	if MaxMergeLines != 1_000_000 {
		t.Errorf("MaxMergeLines = %d, want %d", MaxMergeLines, 1_000_000)
	}
}

func TestMergeNormalOutputGolden(t *testing.T) {
	cases := []struct {
		name       string
		base       string
		ours       string
		theirs     string
		want       string
		wantStatus Status
	}{
		{
			name:       "disjoint edits combine",
			base:       "a\nb\nc\n",
			ours:       "A\nb\nc\n",
			theirs:     "a\nb\nC\n",
			want:       "A\nb\nC\n",
			wantStatus: Clean,
		},
		{
			name:       "overlapping edits conflict with exact markers",
			base:       "a\nb\nc\n",
			ours:       "a\nB\nc\n",
			theirs:     "a\nT\nc\n",
			want:       "a\n<<<<<<< local\nB\n=======\nT\n>>>>>>> template\nc\n",
			wantStatus: Conflict,
		},
		{
			name:       "conflict markers respect missing trailing newline",
			base:       "a\nb",
			ours:       "a\nOURS",
			theirs:     "a\nTHEIRS",
			want:       "a\n<<<<<<< local\nOURS\n=======\nTHEIRS\n>>>>>>> template\n",
			wantStatus: Conflict,
		},
		{
			name:       "insertions at different positions",
			base:       "a\nb\n",
			ours:       "x\na\nb\n",
			theirs:     "a\nb\ny\n",
			want:       "x\na\nb\ny\n",
			wantStatus: Clean,
		},
		{
			name:       "CRLF bytes preserved",
			base:       "a\r\nb\r\nc\r\n",
			ours:       "A\r\nb\r\nc\r\n",
			theirs:     "a\r\nb\r\nC\r\n",
			want:       "A\r\nb\r\nC\r\n",
			wantStatus: Clean,
		},
		{
			name:       "identity fast path without trailing newline",
			base:       "x\ny",
			ours:       "x\ny\nz",
			theirs:     "x\ny",
			want:       "x\ny\nz",
			wantStatus: Clean,
		},
		{
			name:       "duplicate-line tie preserves exact conflict",
			base:       "a\na\n",
			ours:       "b\na\n",
			theirs:     "a\n",
			want:       "<<<<<<< local\nb\na\n=======\na\n>>>>>>> template\n",
			wantStatus: Conflict,
		},
		{
			name:       "common suffix does not alter tie-breaking",
			base:       "b\n",
			ours:       "b\nb\n",
			theirs:     "b\na\n",
			want:       "b\n<<<<<<< local\nb\n=======\na\n>>>>>>> template\n",
			wantStatus: Conflict,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, status := Merge([]byte(tc.base), []byte(tc.ours), []byte(tc.theirs))
			if status != tc.wantStatus {
				t.Errorf("status = %v, want %v", status, tc.wantStatus)
			}
			if string(got) != tc.want {
				t.Errorf("output = %q, want %q", got, tc.want)
			}
		})
	}
}
