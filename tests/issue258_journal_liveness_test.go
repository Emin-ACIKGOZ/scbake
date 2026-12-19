// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/proc"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

// interruptedJournalWithOwner creates an uncommitted transaction, writes a
// partial created file, and rewrites the journal owner identity to simulate a
// legacy journal (empty ownerStart) whose PID was recycled by a live process.
func interruptedJournalWithOwner(
	t *testing.T,
	project string,
	ownerPID int,
	ownerStart string,
) (txDir, created string) {
	t.Helper()

	tx, err := transaction.New(project)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	created = filepath.Join(project, "partial-issue258.txt")
	content := []byte("partial\n")
	if err := tx.TrackWrite(created, content); err != nil {
		t.Fatalf("TrackWrite: %v", err)
	}
	if err := os.WriteFile(created, content, fileutil.FilePerms); err != nil {
		t.Fatalf("writing partial file: %v", err)
	}
	txDir, err = tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	rewriteJournalOwnerForTest(t, filepath.Join(txDir, "journal.jsonl"), ownerPID, ownerStart)
	return txDir, created
}

// rewriteJournalOwnerForTest updates the header owner fields of a journal.
func rewriteJournalOwnerForTest(t *testing.T, journalPath string, ownerPID int, ownerStart string) {
	t.Helper()

	data, err := os.ReadFile(journalPath) //nolint:gosec // test-controlled fixture path
	if err != nil {
		t.Fatalf("reading journal: %v", err)
	}
	lines := strings.Split(string(data), "\n")
	var header map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("decoding journal header: %v", err)
	}
	header["pid"] = ownerPID
	if ownerStart == "" {
		delete(header, "owner_start")
	} else {
		header["owner_start"] = ownerStart
	}
	encoded, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("encoding journal header: %v", err)
	}
	lines[0] = string(encoded)
	if err := os.WriteFile(journalPath, []byte(strings.Join(lines, "\n")), fileutil.PrivateFilePerms); err != nil { //nolint:gosec // test-controlled fixture path
		t.Fatalf("rewriting journal: %v", err)
	}
}

// TestIssue258LegacyLivePIDJournalRequiresExplicitRecovery reproduces the
// legacy-journal wedge: a journal without owner_start whose PID now belongs to
// a live process blocks drift and recover, but an explicit --force overrides
// the unverifiable PID for rollback.
func TestIssue258LegacyLivePIDJournalRequiresExplicitRecovery(t *testing.T) {
	project, _ := setupUpdateProject(t, "alpha\n")
	txDir, created := interruptedJournalWithOwner(t, project, os.Getpid(), "")

	if out, err := runCLI("drift", project); err == nil {
		t.Fatalf("drift reported a legacy live-PID journal as clean:\n%s", out)
	}
	for _, args := range [][]string{
		{"apply", "--lang", "go", project},
		{"update", project},
		{"recover", "--dry-run", project},
	} {
		if out, err := runCLI(args...); err == nil {
			t.Fatalf("%v accepted a legacy live-PID journal without confirmation:\n%s", args, out)
		}
	}

	if out, err := runCLI("recover", project); err == nil {
		t.Fatalf("recover accepted a legacy live-PID journal without confirmation:\n%s", out)
	}
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("refused recover removed the created path: %v", err)
	}
	if _, err := os.Stat(txDir); err != nil {
		t.Fatalf("refused recover removed the transaction directory: %v", err)
	}

	if out, err := runCLI("recover", "--force", project); err != nil {
		t.Fatalf("recover --force failed on a legacy live-PID journal: %v\n%s", err, out)
	}
	if _, err := os.Stat(txDir); !os.IsNotExist(err) {
		t.Errorf("recover --force left the transaction directory: %v", err)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Errorf("recover --force left the created path: %v", err)
	}
}

// TestIssue258DiscardNotBlockedByLegacyLivePID verifies --discard is an
// explicit override for a journal whose start token is absent.
func TestIssue258DiscardNotBlockedByLegacyLivePID(t *testing.T) {
	project, _ := setupUpdateProject(t, "alpha\n")
	txDir, created := interruptedJournalWithOwner(t, project, os.Getpid(), "")

	for _, args := range [][]string{
		{"recover", "--discard", "--dry-run", project},
		{"recover", "--force", "--dry-run", project},
	} {
		if out, err := runCLI(args...); err != nil {
			t.Fatalf("%v refused legacy live-PID journal: %v\n%s", args, err, out)
		}
	}

	if out, err := runCLI("recover", "--discard", project); err != nil {
		t.Fatalf("recover --discard refused legacy live-PID journal: %v\n%s", err, out)
	}
	if _, err := os.Stat(txDir); !os.IsNotExist(err) {
		t.Errorf("discard left the transaction directory: %v", err)
	}
	if _, err := os.Stat(created); err != nil {
		t.Errorf("discard removed the created path: %v", err)
	}
}

// TestIssue258VerifiedLiveJournalStillRefused verifies an explicit override
// never discards or rolls back a transaction whose token proves the owner is
// still running.
func TestIssue258VerifiedLiveJournalStillRefused(t *testing.T) {
	ownerStart := proc.StartToken(os.Getpid())
	if ownerStart == "" {
		t.Skip("platform has no process start token")
	}

	project, _ := setupUpdateProject(t, "alpha\n")
	txDir, created := interruptedJournalWithOwner(t, project, os.Getpid(), ownerStart)

	for _, args := range [][]string{
		{"recover", project},
		{"recover", "--force", project},
		{"recover", "--discard", project},
		{"recover", "--dry-run", project},
		{"recover", "--dry-run", "--force", project},
		{"recover", "--dry-run", "--discard", project},
		{"apply", "--lang", "go", project},
	} {
		if out, err := runCLI(args...); err == nil {
			t.Errorf("%v accepted a verified live transaction:\n%s", args, out)
		}
	}
	if _, err := os.Stat(txDir); err != nil {
		t.Errorf("refused recovery removed the transaction directory: %v", err)
	}
	if _, err := os.Stat(created); err != nil {
		t.Errorf("refused recovery removed the created path: %v", err)
	}
}
