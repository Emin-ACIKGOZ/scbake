// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package transaction

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"scbake/internal/util/fileutil"
)

func fuzzReadJournalBytes(t *testing.T, data string) (*transactionJournal, string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, journalFileName), []byte(data), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	journal, err := readTransactionJournal(dir)
	return journal, dir, err
}

// checkParsedJournal validates the parsed-journal oracle. v2 commit state is
// tied to the regular marker file (robustly represented by hasMarker); v1
// record-based commit semantics are pinned by the negative-control tests.
func checkParsedJournal(j *transactionJournal, hasMarker bool) error {
	if j == nil {
		return errors.New("nil journal with nil error")
	}
	if j.Version != journalVersion && j.Version != legacyJournalVersion {
		return fmt.Errorf("accepted unsupported version %d", j.Version)
	}
	if j.PID <= 0 {
		return fmt.Errorf("accepted non-positive PID %d", j.PID)
	}
	for _, e := range j.Entries {
		if e.Op != journalOpCreate && e.Op != journalOpBackup {
			return fmt.Errorf("accepted unknown op %q", e.Op)
		}
	}
	if j.Version >= journalVersion && j.Committed != hasMarker {
		return fmt.Errorf("v2 Committed = %v with marker=%v", j.Committed, hasMarker)
	}
	return nil
}

// FuzzTransactionJournalBytes feeds raw bytes bounded to 64 KiB into the
// transaction journal parser. Successful parses must obey the journal contract
// (v1/v2 version, positive header PID, known ops, v2 committed only via regular
// marker); the negative controls pin rejection of invalid JSON, unsupported
// versions, header PID<=0, unknown ops, and terminated bad lines, while the
// documented torn-final-invalid-JSON exception, blank leading lines, and
// header-only PID validation match the current production contract.
func FuzzTransactionJournalBytes(f *testing.F) {
	seeds := []string{
		"",
		"not json\n",
		`{"version":2,"pid":1}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `{"op":"create","path":"a","mode":420}` + "\n",
		`{"version":1,"pid":1}` + "\n" + `{"op":"committed"}` + "\n",
		`{"version":99,"pid":1}` + "\n",
		`{"version":2,"pid":0}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `{"op":"bogus"}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `{"op":"create","path":"torn`,
		`{"version":2,"pid":1}` + "\n" + `notjson` + "\n",
		"\n\n" + `{"version":2,"pid":1}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `{"op":"create","path":"a","pid":0}` + "\n",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data string) {
		if len(data) > 64*1024 {
			t.Skip("bounded input size")
		}
		j, dir, err := fuzzReadJournalBytes(t, data)
		if err != nil {
			return
		}
		if err := checkParsedJournal(j, false); err != nil {
			t.Fatalf("parsed journal %q: %v", data, err)
		}
		if j.Version >= journalVersion {
			if err := os.WriteFile(filepath.Join(dir, commitMarkerFileName), []byte("{}\n"), fileutil.PrivateFilePerms); err != nil {
				t.Fatal(err)
			}
			j2, err := readTransactionJournal(dir)
			if err != nil {
				t.Fatalf("re-read with marker: %v", err)
			}
			if err := checkParsedJournal(j2, true); err != nil {
				t.Fatalf("journal with marker %q: %v", data, err)
			}
		}
	})
}

func TestTransactionJournalFuzzNegativeControl(t *testing.T) { //nolint:cyclop // table of journal contract negative controls is intentionally explicit
	invalid := []string{
		"",
		"not json\n",
		`{"version":99,"pid":1}` + "\n",
		`{"version":1,"pid":0}` + "\n",
		`{"version":2,"pid":-1}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `{"op":"bogus"}` + "\n",
		`{"version":2,"pid":1}` + "\n" + `notjson` + "\n",
	}
	for _, data := range invalid {
		if _, _, err := fuzzReadJournalBytes(t, data); err == nil {
			t.Errorf("invalid journal accepted: %q", data)
		}
	}

	// Torn final unterminated invalid JSON is the single documented exception.
	j, _, err := fuzzReadJournalBytes(t, `{"version":2,"pid":1}`+"\n"+`{"op":"create","path":"a"}`+"\n"+`{"op":"create","path":"torn`)
	if err != nil || j == nil || len(j.Entries) != 1 {
		t.Fatalf("torn trailing invalid entry not ignored correctly: j=%+v err=%v", j, err)
	}
	if err := checkParsedJournal(j, false); err != nil {
		t.Fatal(err)
	}

	// Blank leading lines are skipped by the current parser; the first
	// non-empty line is the header.
	j, _, err = fuzzReadJournalBytes(t, "\n\n"+`{"version":2,"pid":7}`+"\n")
	if err != nil || j == nil || j.Version != journalVersion || j.PID != 7 {
		t.Fatalf("blank leading lines not accepted per current contract: j=%+v err=%v", j, err)
	}

	// Only the header PID is validated; entry-level pid fields are carried but
	// not rejected by readEntry under the current contract.
	j, _, err = fuzzReadJournalBytes(t, `{"version":2,"pid":1}`+"\n"+`{"op":"create","path":"a","pid":0}`+"\n")
	if err != nil || j == nil || j.PID != 1 || len(j.Entries) != 1 || j.Entries[0].PID != 0 {
		t.Fatalf("entry PID contract mismatch: j=%+v err=%v", j, err)
	}

	// v1 record-based commit is honored; v2 ignores a legacy committed record
	// and trusts only a regular marker.
	j, _, err = fuzzReadJournalBytes(t, `{"version":1,"pid":1}`+"\n"+`{"op":"committed"}`+"\n")
	if err != nil || j == nil || !j.Committed {
		t.Fatalf("v1 committed record not honored: j=%+v err=%v", j, err)
	}
	j, dir, err := fuzzReadJournalBytes(t, `{"version":2,"pid":1}`+"\n"+`{"op":"committed"}`+"\n")
	if err != nil || j == nil || j.Committed {
		t.Fatalf("v2 without marker trusted legacy committed record: j=%+v err=%v", j, err)
	}
	if err := os.WriteFile(filepath.Join(dir, commitMarkerFileName), []byte("{}\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	j, err = readTransactionJournal(dir)
	if err != nil || j == nil || !j.Committed {
		t.Fatalf("v2 with regular marker not reported committed: j=%+v err=%v", j, err)
	}

	// Expected parsed fields for a valid journal.
	data := `{"version":2,"pid":123,"started":"2026-01-02T03:04:05Z","remove_root":true}` + "\n" +
		`{"op":"create","path":"a.txt","mode":420,"hash":"abc"}` + "\n" +
		`{"op":"backup","path":"b.txt","backup":"0_b.txt"}` + "\n"
	j, _, err = fuzzReadJournalBytes(t, data)
	if err != nil || j == nil {
		t.Fatalf("valid journal failed: %v", err)
	}
	if j.Version != 2 || j.PID != 123 || !j.RemoveRoot || !j.Started.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("header fields = %+v", j)
	}
	if len(j.Entries) != 2 || j.Entries[0].Op != journalOpCreate || j.Entries[0].Path != "a.txt" ||
		j.Entries[0].Mode != 420 || j.Entries[0].Hash != "abc" ||
		j.Entries[1].Op != journalOpBackup || j.Entries[1].Path != "b.txt" || j.Entries[1].Backup != "0_b.txt" {
		t.Fatalf("entry fields = %+v", j.Entries)
	}

	// Mutation guard: the oracle itself can fail.
	good := &transactionJournal{Version: journalVersion, PID: 1}
	if err := checkParsedJournal(good, false); err != nil {
		t.Fatalf("oracle rejected valid journal: %v", err)
	}
	badCases := []*transactionJournal{
		nil,
		{Version: 99, PID: 1},
		{Version: journalVersion, PID: 0},
		{Version: journalVersion, PID: 1, Entries: []journalRecord{{Op: "bogus"}}},
		{Version: journalVersion, PID: 1, Committed: true},
	}
	for i, bad := range badCases {
		if checkParsedJournal(bad, false) == nil {
			t.Errorf("oracle accepted bad journal case %d: %+v", i, bad)
		}
	}
}
