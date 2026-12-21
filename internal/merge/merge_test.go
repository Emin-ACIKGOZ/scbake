// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package merge

import (
	"bytes"
	"testing"
)

func TestMerge_IdentityLaws(t *testing.T) {
	base := []byte("a\nb\nc\nd\n")
	ours := []byte("a\nB\nc\nd\n")
	theirs := []byte("a\nb\nc\nD\n")

	cases := []struct {
		name               string
		base, ours, theirs []byte
		want               []byte
	}{
		{"no local edit yields theirs", base, base, theirs, theirs},
		{"no template edit yields ours", base, ours, base, ours},
		{"both agree yields that", base, ours, ours, ours},
		{"all equal yields base", base, base, base, base},
		{"no trailing newline preserved", []byte("x"), []byte("x"), []byte("y"), []byte("y")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, status := Merge(tc.base, tc.ours, tc.theirs)
			if status != Clean {
				t.Fatalf("status = %v, want Clean", status)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("Merge() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMerge_DisjointEditsCombine(t *testing.T) {
	base := []byte("line1\nline2\nline3\nline4\nline5\n")
	ours := []byte("line1\nline2-local\nline3\nline4\nline5\n")
	theirs := []byte("line1\nline2\nline3\nline4-template\nline5\n")

	got, status := Merge(base, ours, theirs)
	if status != Clean {
		t.Fatalf("status = %v, want Clean; got:\n%s", status, got)
	}
	// I4: both sides' changes are conserved.
	if !bytes.Contains(got, []byte("line2-local")) {
		t.Error("local edit was dropped")
	}
	if !bytes.Contains(got, []byte("line4-template")) {
		t.Error("template edit was dropped")
	}
}

func TestMerge_OverlappingEditsConflict(t *testing.T) {
	base := []byte("a\nshared\nb\n")
	ours := []byte("a\nshared-local\nb\n")
	theirs := []byte("a\nshared-template\nb\n")

	got, status := Merge(base, ours, theirs)
	if status != Conflict {
		t.Fatalf("status = %v, want Conflict; got:\n%s", status, got)
	}
	for _, marker := range []string{"<<<<<<< " + OursLabel, "=======", ">>>>>>> " + TheirsLabel} {
		if !bytes.Contains(got, []byte(marker)) {
			t.Errorf("missing conflict marker %q in:\n%s", marker, got)
		}
	}
	if !bytes.Contains(got, []byte("shared-local")) || !bytes.Contains(got, []byte("shared-template")) {
		t.Error("conflict must retain both sides")
	}
}

func TestMerge_AdjacentChangesConflict(t *testing.T) {
	// Two touching (adjacent) regions are conservatively treated as one
	// cluster: the algorithm never guesses an ordering between them.
	base := []byte("a\nb\nc\nd\n")
	ours := []byte("a\nb-local\nc\nd\n")
	theirs := []byte("a\nb\nc-theirs\nd\n")

	if _, status := Merge(base, ours, theirs); status != Conflict {
		t.Errorf("adjacent regions must conflict, got %v", status)
	}
}

func TestMerge_BinaryIsNotText(t *testing.T) {
	base := []byte("a\n\x00b\n")
	ours := []byte("a\n\x00c\n")
	theirs := []byte("a\n\x00d\n")

	got, status := Merge(base, ours, theirs)
	if status != NotText {
		t.Fatalf("status = %v, want NotText", status)
	}
	if got != nil {
		t.Errorf("NotText must return nil, got %q", got)
	}
}

func TestMerge_LargeIsNotText(t *testing.T) {
	// base lines x changed lines exceeds MaxCells.
	base := bytes.Repeat([]byte("base\n"), 3000)
	ours := bytes.Repeat([]byte("ours\n"), 3000)
	theirs := bytes.Repeat([]byte("theirs\n"), 3000)
	if _, status := Merge(base, ours, theirs); status != NotText {
		t.Errorf("oversized input must be NotText")
	}
}

func TestMerge_ConflictMarkersRespectMissingNewline(t *testing.T) {
	// The final line of a side may lack a newline; the marker must still land
	// on its own line.
	base := []byte("a\nb")
	ours := []byte("a\nOURS")
	theirs := []byte("a\nTHEIRS")

	got, status := Merge(base, ours, theirs)
	if status != Conflict {
		t.Fatalf("status = %v, want Conflict", status)
	}
	want := "a\n<<<<<<< local\nOURS\n=======\nTHEIRS\n>>>>>>> template\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMerge_ExactConflictOutput(t *testing.T) {
	base := []byte("a\nb\nc\n")
	ours := []byte("a\nB\nc\n")
	theirs := []byte("a\nT\nc\n")

	got, status := Merge(base, ours, theirs)
	if status != Conflict {
		t.Fatalf("status = %v, want Conflict", status)
	}
	want := "a\n<<<<<<< local\nB\n=======\nT\n>>>>>>> template\nc\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMerge_InsertionsAtDifferentPositions(t *testing.T) {
	base := []byte("a\nb\n")
	ours := []byte("x\na\nb\n")
	theirs := []byte("a\nb\ny\n")

	got, status := Merge(base, ours, theirs)
	if status != Clean {
		t.Fatalf("status = %v, want Clean; got %q", status, got)
	}
	if want := "x\na\nb\ny\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMerge_SamePointInsertionsConflict(t *testing.T) {
	base := []byte("a\n")
	ours := []byte("x\na\n")
	theirs := []byte("y\na\n")

	if _, status := Merge(base, ours, theirs); status != Conflict {
		t.Errorf("same-point insertions must conflict, got %v", status)
	}
}

// TestMerge_MultiRegionConflictConservesBothSides exercises a cluster that
// spans several disjoint regions per side, including gaps and trailing base
// content inside applyRegions.
func TestMerge_MultiRegionConflictConservesBothSides(t *testing.T) {
	base := []byte("a\nb\nc\n")
	ours := []byte("A\nb\nC\n")
	theirs := []byte("a\nB\nc\n")

	got, status := Merge(base, ours, theirs)
	if status != Conflict {
		t.Fatalf("status = %v, want Conflict", status)
	}
	for _, side := range []string{"A\nb\nC\n", "a\nB\nc\n"} {
		if !bytes.Contains(got, []byte(side)) {
			t.Errorf("conflict lost a side %q in %q", side, got)
		}
	}
}

// mergeFuzzSeed is a structured three-way merge case that exercises the
// general (non-trivial) merge path and the observable contract it must obey.
type mergeFuzzSeed struct {
	name         string
	base         []byte
	ours, theirs []byte
	wantStatus   Status
	wantContains []string
	wantContext  []string
	checkMarkers bool
}

func assertMergeFuzzSeed(t testing.TB, seed mergeFuzzSeed) {
	t.Helper()

	got, status := Merge(seed.base, seed.ours, seed.theirs)
	if status != seed.wantStatus {
		t.Fatalf("seed %s: status = %v, want %v (output=%q)", seed.name, status, seed.wantStatus, got)
	}
	for _, want := range seed.wantContains {
		if !bytes.Contains(got, []byte(want)) {
			t.Fatalf("seed %s: output missing %q: %q", seed.name, want, got)
		}
	}
	for _, want := range seed.wantContext {
		if !bytes.Contains(got, []byte(want)) {
			t.Fatalf("seed %s: output lost unchanged context %q: %q", seed.name, want, got)
		}
	}
	if seed.checkMarkers {
		assertConflictMarkers(t, got)
	}
}

func assertConflictMarkers(t testing.TB, got []byte) {
	t.Helper()

	for _, marker := range []string{
		"<<<<<<< " + OursLabel,
		"=======",
		">>>>>>> " + TheirsLabel,
	} {
		if !bytes.Contains(got, []byte(marker)) {
			t.Fatalf("conflict output missing marker %q: %q", marker, got)
		}
	}
}

// assertDisjointEditInvariant checks the metamorphic disjoint-edit law over a
// fixed base: a local insertion at the start and a template insertion at the
// end must merge cleanly and retain both edits and untouched context. It also
// checks that same-point insertions conflict while retaining both sides.
func assertDisjointEditInvariant(t *testing.T) {
	t.Helper()

	base := []byte("context-one\ncontext-two\ncontext-three\n")
	ours := append([]byte("local-start\n"), base...)
	theirs := append(append([]byte{}, base...), []byte("template-end\n")...)

	got, status := Merge(base, ours, theirs)
	if status != Clean {
		t.Fatalf("disjoint prefix/suffix edits: status = %v, want Clean (output=%q)", status, got)
	}
	for _, want := range []string{"local-start\n", "context-two\n", "template-end\n"} {
		if !bytes.Contains(got, []byte(want)) {
			t.Fatalf("disjoint merge lost %q: %q", want, got)
		}
	}

	conflictOurs := []byte("context-one\nlocal-insert\ncontext-two\ncontext-three\n")
	conflictTheirs := []byte("context-one\ntemplate-insert\ncontext-two\ncontext-three\n")
	cgot, cstatus := Merge(base, conflictOurs, conflictTheirs)
	if cstatus != Conflict {
		t.Fatalf("same-point insertions: status = %v, want Conflict (output=%q)", cstatus, cgot)
	}
	assertConflictMarkers(t, cgot)
	for _, want := range []string{"local-insert", "template-insert"} {
		if !bytes.Contains(cgot, []byte(want)) {
			t.Fatalf("conflict merge lost side %q: %q", want, cgot)
		}
	}
}

// FuzzMergeIdentity asserts three-way merge identity laws, general three-way
// merge status/output invariants, and metamorphic disjoint-edit properties for
// arbitrary inputs. The identity laws are decided by byte-equality fast paths;
// the general call with all three fuzz arguments exercises changed regions, LCS
// matching, and conflict resolution.
//
//nolint:cyclop // Fuzz oracle intentionally checks several independent properties.
func FuzzMergeIdentity(f *testing.F) {
	f.Add([]byte("a\n"), []byte("b\n"), []byte("c\n"))
	f.Add([]byte(""), []byte("x"), []byte(""))
	f.Add([]byte("x"), []byte("x"), []byte("y"))
	f.Add([]byte{0, 1}, []byte{0}, []byte{1})
	f.Add([]byte("a\na\n"), []byte("b\na\n"), []byte("a\n"))
	f.Add([]byte("b\n"), []byte("b\nb\n"), []byte("b\na\n"))
	f.Add([]byte("a\r\nb\r\nc"), []byte("A\r\nb\r\nc"), []byte("a\r\nb\r\nC"))
	f.Add([]byte("a\n\xff\xfe\nb"), []byte("A\n\xff\xfe\nb"), []byte("a\n\xff\xfe\nB"))

	seeds := []mergeFuzzSeed{
		{
			name:         "disjoint edits over an LCS base",
			base:         []byte("line1\nline2\nline3\nline4\nline5\n"),
			ours:         []byte("line1\nline2-local\nline3\nline4\nline5\n"),
			theirs:       []byte("line1\nline2\nline3\nline4-template\nline5\n"),
			wantStatus:   Clean,
			wantContains: []string{"line2-local", "line4-template"},
			wantContext:  []string{"line1\n", "line3\n", "line5\n"},
		},
		{
			name:         "overlapping edits conflict",
			base:         []byte("a\nshared\nb\n"),
			ours:         []byte("a\nshared-local\nb\n"),
			theirs:       []byte("a\nshared-template\nb\n"),
			wantStatus:   Conflict,
			wantContains: []string{"shared-local", "shared-template"},
			checkMarkers: true,
		},
	}
	for _, seed := range seeds {
		assertMergeFuzzSeed(f, seed)
		f.Add(seed.base, seed.ours, seed.theirs)
	}

	f.Fuzz(func(t *testing.T, base, ours, theirs []byte) {
		// Identity laws. They hold regardless of binary classification because
		// they are decided by the byte-equality fast paths.
		if got, status := Merge(base, base, theirs); status != Clean || !bytes.Equal(got, theirs) {
			t.Fatalf("Merge(b,b,t) = (%q,%v), want (%q,Clean)", got, status, theirs)
		}
		if got, status := Merge(base, ours, base); status != Clean || !bytes.Equal(got, ours) {
			t.Fatalf("Merge(b,o,b) = (%q,%v), want (%q,Clean)", got, status, ours)
		}
		if got, status := Merge(base, ours, ours); status != Clean || !bytes.Equal(got, ours) {
			t.Fatalf("Merge(b,o,o) = (%q,%v), want (%q,Clean)", got, status, ours)
		}

		got, status := Merge(base, ours, theirs)
		rev, revStatus := Merge(base, theirs, ours)
		if revStatus != status {
			t.Fatalf("merge status is not symmetric: forward=%v reverse=%v (b=%q o=%q t=%q)", status, revStatus, base, ours, theirs)
		}
		switch status {
		case Clean:
			if !bytes.Equal(got, rev) {
				t.Fatalf("clean merge is not symmetric: %q vs %q (b=%q o=%q t=%q)", got, rev, base, ours, theirs)
			}
		case Conflict:
			assertConflictMarkers(t, got)
		case NotText:
			if got != nil || rev != nil {
				t.Fatalf("NotText must yield nil output, got %q / %q", got, rev)
			}
		default:
			t.Fatalf("invalid merge status %v (b=%q o=%q t=%q)", status, base, ours, theirs)
		}

		assertDisjointEditInvariant(t)
	})
}
