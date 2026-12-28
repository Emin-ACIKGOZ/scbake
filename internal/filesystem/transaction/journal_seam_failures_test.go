// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package transaction

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

// TestTrackAbortsOnJournalAppendOpenFailure verifies behavior:
// when the append-open seam fails, Track aborts before recording a backup,
// removes the now-unreferenced backup file, and leaves the original untouched.
// Serial seam swap; t.Cleanup restores the package variable.
func TestTrackAbortsOnJournalAppendOpenFailure(t *testing.T) { //nolint:cyclop // assertion-heavy fault-injection test
	root := t.TempDir()
	existing := filepath.Join(root, "config.yml")
	const original = "original\n"
	if err := os.WriteFile(existing, []byte(original), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}

	tx, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	originalOpener := openJournalForAppend
	t.Cleanup(func() { openJournalForAppend = originalOpener })
	openJournalForAppend = func(_, _ string, _ int, _ os.FileMode) (journalFile, error) {
		return nil, errors.New("injected journal open failure")
	}

	err = tx.Track(existing)
	if err == nil || !strings.Contains(err.Error(), "failed to open transaction journal") {
		t.Fatalf("Track() error = %v, want failed to open transaction journal", err)
	}
	if len(tx.backups) != 0 {
		t.Errorf("failed Track retained backups: %+v", tx.backups)
	}
	got, readErr := os.ReadFile(existing) //nolint:gosec // test-controlled path
	if readErr != nil {
		t.Fatalf("reading original: %v", readErr)
	}
	if string(got) != original {
		t.Errorf("failed Track mutated original: got %q, want %q", got, original)
	}
	entries, err := os.ReadDir(tx.tempDir)
	if err != nil {
		t.Fatalf("reading transaction temp dir: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != journalFileName {
			t.Errorf("failed Track retained temp entry %q", entry.Name())
		}
	}
}

// createRecordCloseFailFile reports a Close error after the real journal file
// closed successfully, simulating a post-Sync closed error for a create record.
type createRecordCloseFailFile struct{ journalFile }

func (f *createRecordCloseFailFile) Close() error {
	if err := f.journalFile.Close(); err != nil {
		return err
	}
	return errors.New("injected create-record journal close failure")
}

// TestTrackWriteCloseErrorKeepsDurableCreateRecord verifies failure scenario
// A create record whose Close fails after Write/Sync is durable, so
// TrackWrite reports the close error while keeping the record and recovery
// removes the created path. Serial seam swap; t.Cleanup restores the variable.
func TestTrackWriteCloseErrorKeepsDurableCreateRecord(t *testing.T) { //nolint:cyclop // assertion-heavy fault-injection test
	root := t.TempDir()
	created := filepath.Join(root, "created.txt")
	content := []byte("created content\n")

	tx, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	originalOpener := openJournalForAppend
	t.Cleanup(func() { openJournalForAppend = originalOpener })
	openJournalForAppend = func(baseDir, targetPath string, flag int, perm os.FileMode) (journalFile, error) {
		f, err := originalOpener(baseDir, targetPath, flag, perm)
		if err != nil {
			return nil, err
		}
		return &createRecordCloseFailFile{journalFile: f}, nil
	}

	err = tx.TrackWrite(created, content)
	if err == nil || !strings.Contains(err.Error(), "failed to close transaction journal") {
		t.Fatalf("TrackWrite() error = %v, want failed to close transaction journal", err)
	}
	if _, ok := tx.createdSet[created]; !ok {
		t.Error("TrackWrite dropped the durable created path from memory")
	}
	if got, want := tx.createdHashes[created], hashBytes(content); got != want {
		t.Errorf("in-memory created hash = %q, want %q", got, want)
	}

	journal, err := readTransactionJournal(tx.tempDir)
	if err != nil {
		t.Fatalf("reading journal after close error: %v", err)
	}
	if len(journal.Entries) != 1 ||
		journal.Entries[0].Op != journalOpCreate ||
		journal.Entries[0].Path != "created.txt" ||
		journal.Entries[0].Hash != hashBytes(content) {
		t.Fatalf("journal entries = %+v, want one durable create record", journal.Entries)
	}

	if err := os.WriteFile(created, content, fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}
	markJournalOwnerDead(t, tx.tempDir, 1<<30)

	recovered, err := Recover(root, false)
	if err != nil {
		t.Fatalf("Recover failed after durable create close error: %v", err)
	}
	if recovered != 1 {
		t.Errorf("Recover handled %d transactions, want 1", recovered)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Errorf("recovery left created path %s: %v", created, err)
	}
}
