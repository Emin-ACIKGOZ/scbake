// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package transaction

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"scbake/internal/util/fileutil"
	"testing"
)

// createDeadTransaction creates an uncommitted transaction and marks its owner
// as dead so recovery treats it as interrupted.
func createDeadTransaction(t *testing.T, root string) string {
	t.Helper()
	tx, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	tempDir, err := tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	markJournalOwnerDead(t, tempDir, 1<<30)
	return tempDir
}

// writeManifestTemp creates a file matching the manifest save temp pattern in
// dir and returns its path.
func writeManifestTemp(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("partial manifest\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing manifest temp %s: %v", path, err)
	}
	return path
}

// TestRecoverRemovesOrphanManifestTempForDeadTransaction verifies recovery
// cleans a manifest temp left in the project root by a crashed save. It also
// pins that non-matching entries are left untouched.
func TestRecoverRemovesOrphanManifestTempForDeadTransaction(t *testing.T) {
	root := t.TempDir()
	createDeadTransaction(t, root)

	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".12345.tmp")
	oldFixedTemp := writeManifestTemp(t, root, fileutil.ManifestFileName+".tmp")
	unrelated := writeManifestTemp(t, root, "other.tmp")
	nonRegular := filepath.Join(root, fileutil.ManifestFileName+".dir.tmp")
	if err := os.Mkdir(nonRegular, fileutil.DirPerms); err != nil {
		t.Fatalf("creating non-regular temp-shaped dir: %v", err)
	}

	recovered, err := Recover(root, false)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered != 1 {
		t.Errorf("Recover recovered %d transactions, want 1", recovered)
	}
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Errorf("recovery left orphan manifest temp %s: %v", orphan, err)
	}
	for _, keep := range []string{oldFixedTemp, unrelated, nonRegular} {
		if _, err := os.Lstat(keep); err != nil {
			t.Errorf("recovery removed unrelated entry %s: %v", keep, err)
		}
	}
}

// TestRecoverRemovesManifestTempInsideDeadTransaction verifies a temp placed
// inside the transaction directory is removed with the transaction.
func TestRecoverRemovesManifestTempInsideDeadTransaction(t *testing.T) {
	root := t.TempDir()
	txDir := createDeadTransaction(t, root)
	writeManifestTemp(t, txDir, fileutil.ManifestFileName+".67890.tmp")

	recovered, err := Recover(root, false)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered != 1 {
		t.Errorf("Recover recovered %d transactions, want 1", recovered)
	}
	if _, err := os.Stat(txDir); !os.IsNotExist(err) {
		t.Errorf("recovery left transaction directory %s: %v", txDir, err)
	}
}

// TestRecoverLeavesManifestTempWithoutTransaction verifies recovery is
// read-only when there is no pending transaction, even if an orphan temp
// exists and .scbake/tmp is already present.
func TestRecoverLeavesManifestTempWithoutTransaction(t *testing.T) {
	t.Run("no state directory", func(t *testing.T) {
		root := t.TempDir()
		orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".111.tmp")

		recovered, err := Recover(root, false)
		if err != nil {
			t.Fatalf("Recover: %v", err)
		}
		if recovered != 0 {
			t.Errorf("Recover recovered %d transactions, want 0", recovered)
		}
		if _, err := os.Stat(orphan); err != nil {
			t.Errorf("read-only recovery removed temp %s: %v", orphan, err)
		}
		if _, err := os.Stat(filepath.Join(root, fileutil.InternalDir)); !os.IsNotExist(err) {
			t.Errorf("read-only recovery created state directory: %v", err)
		}
	})

	t.Run("existing state directory", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, fileutil.InternalDir, fileutil.TmpDir), fileutil.DirPerms); err != nil {
			t.Fatalf("creating state dir: %v", err)
		}
		orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".222.tmp")

		recovered, err := Recover(root, false)
		if err != nil {
			t.Fatalf("Recover: %v", err)
		}
		if recovered != 0 {
			t.Errorf("Recover recovered %d transactions, want 0", recovered)
		}
		if _, err := os.Stat(orphan); err != nil {
			t.Errorf("read-only recovery removed temp %s: %v", orphan, err)
		}
	})
}

// TestRecoverRefusesLiveTransactionAndKeepsTemp verifies a temp owned by a
// live transaction (or present while its owner is alive) is never removed.
func TestRecoverRefusesLiveTransactionAndKeepsTemp(t *testing.T) {
	root := t.TempDir()
	tx, err := New(root)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	txDir, err := tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	txTemp := writeManifestTemp(t, txDir, fileutil.ManifestFileName+".333.tmp")
	rootTemp := writeManifestTemp(t, root, fileutil.ManifestFileName+".444.tmp")

	recovered, err := Recover(root, false)
	if err == nil {
		t.Fatal("Recover succeeded despite a live transaction")
	}
	if recovered != 0 {
		t.Errorf("Recover recovered %d transactions while refusing a live one", recovered)
	}
	for _, keep := range []string{txTemp, rootTemp} {
		if _, statErr := os.Stat(keep); statErr != nil {
			t.Errorf("recovery removed live-save temp %s: %v", keep, statErr)
		}
	}
}

// TestRecoverContextCanceledKeepsOrphanManifestTemp verifies cancellation
// returns before the recovery sweep removes any temp file.
func TestRecoverContextCanceledKeepsOrphanManifestTemp(t *testing.T) {
	root := t.TempDir()
	txDir := createDeadTransaction(t, root)
	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".555.tmp")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	recovered, err := RecoverContext(ctx, root, false)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("RecoverContext error = %v, want context.Canceled", err)
	}
	if recovered != 0 {
		t.Errorf("canceled recovery reported %d recoveries", recovered)
	}
	if _, statErr := os.Stat(orphan); statErr != nil {
		t.Errorf("canceled recovery removed temp %s: %v", orphan, statErr)
	}
	if _, statErr := os.Stat(txDir); statErr != nil {
		t.Errorf("canceled recovery removed transaction directory %s: %v", txDir, statErr)
	}
}

// TestDiscardRemovesOrphanManifestTemp verifies `recover --discard` also
// cleans a dead transaction's orphan temp.
func TestDiscardRemovesOrphanManifestTemp(t *testing.T) {
	root := t.TempDir()
	createDeadTransaction(t, root)
	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".666.tmp")

	discarded, err := Recover(root, true)
	if err != nil {
		t.Fatalf("Recover discard: %v", err)
	}
	if discarded != 1 {
		t.Errorf("discard handled %d transactions, want 1", discarded)
	}
	if _, statErr := os.Stat(orphan); !os.IsNotExist(statErr) {
		t.Errorf("discard left orphan manifest temp %s: %v", orphan, statErr)
	}
}

// TestDiscardWithoutPendingJournalKeepsOrphanTemp verifies --discard does not
// infer a dead pending transaction from a journal-less transaction directory.
func TestDiscardWithoutPendingJournalKeepsOrphanTemp(t *testing.T) {
	root := t.TempDir()
	newTransactionDir(t, root, "journal-less")
	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".888.tmp")

	discarded, err := Recover(root, true)
	if err != nil {
		t.Fatalf("Recover discard: %v", err)
	}
	if discarded != 1 {
		t.Errorf("discard handled %d directories, want 1", discarded)
	}
	if _, statErr := os.Stat(orphan); statErr != nil {
		t.Errorf("discard without a pending journal removed temp %s: %v", orphan, statErr)
	}
}

// TestSweepOrphanManifestTempsHonorsCancellation verifies the sweep itself
// stops on cancellation before deleting a matching temp.
func TestSweepOrphanManifestTempsHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".777.tmp")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := sweepOrphanManifestTemps(ctx, root)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("sweepOrphanManifestTemps error = %v, want context.Canceled", err)
	}
	if _, statErr := os.Stat(orphan); statErr != nil {
		t.Errorf("canceled sweep removed temp %s: %v", orphan, statErr)
	}
}

// TestRecoverInterruptedNewRemovesBootstrappedRoot verifies recovery of an
// interrupted `new` succeeds after the pre-recovery manifest sweep and removes
// the bootstrapped root.
func TestRecoverInterruptedNewRemovesBootstrappedRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "demo")
	if err := os.Mkdir(root, fileutil.DirPerms); err != nil {
		t.Fatalf("creating root: %v", err)
	}
	tx, err := NewWithOptions(root, Options{RemoveRootOnRecovery: true})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}
	markJournalOwnerDead(t, tx.tempDir, 1<<30)

	recovered, err := RecoverWithOptions(root, RecoverOptions{ForceRootRemoval: true})
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered != 1 {
		t.Errorf("Recover recovered %d transactions, want 1", recovered)
	}
	if _, statErr := os.Lstat(root); !os.IsNotExist(statErr) {
		t.Errorf("recovery left bootstrapped root %s: %v", root, statErr)
	}
}

// TestSweepOrphanManifestTempsKeepsLiveOwnedTemp verifies root-temp cleanup
// honors the owner PID and process start token encoded in a manifest temp name.
func TestSweepOrphanManifestTempsKeepsLiveOwnedTemp(t *testing.T) {
	root := t.TempDir()
	self := os.Getpid()
	live := writeManifestTemp(t, root,
		fmt.Sprintf("%s.%d-%s-123456.tmp", fileutil.ManifestFileName, self, processStartToken(self)))
	dead := writeManifestTemp(t, root,
		fmt.Sprintf("%s.%d-654321-654321.tmp", fileutil.ManifestFileName, 1<<30))
	legacy := writeManifestTemp(t, root, fileutil.ManifestFileName+".99999.tmp")
	legacyPIDOnly := writeManifestTemp(t, root,
		fmt.Sprintf("%s.%d-333333.tmp", fileutil.ManifestFileName, self))

	if err := sweepOrphanManifestTemps(context.Background(), root); err != nil {
		t.Fatalf("sweepOrphanManifestTemps: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Errorf("sweep removed live-owned temp %s: %v", live, err)
	}
	for _, removed := range []string{dead, legacy, legacyPIDOnly} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Errorf("sweep kept dead or unverifiable temp %s: %v", removed, err)
		}
	}
}

// TestRecoverRemovesRecycledPIDManifestTemp verifies a temp left by a dead
// process whose PID was reused by a live process is still cleaned up on
// platforms that expose a process start token (Linux, Darwin, and Windows).
// Other Unix platforms without a token (such as BSD) fall back to PID-only
// liveness and are skipped here.
func TestRecoverRemovesRecycledPIDManifestTemp(t *testing.T) {
	currentStart := processStartToken(os.Getpid())
	if currentStart == "" {
		t.Skip("recycled-PID cleanup requires a process start token (unavailable on these Unix platforms)")
	}
	mismatchedStart := "0"
	if currentStart == mismatchedStart {
		mismatchedStart = "1"
	}

	root := t.TempDir()
	createDeadTransaction(t, root)
	recycled := writeManifestTemp(t, root,
		fmt.Sprintf("%s.%d-%s-444444.tmp", fileutil.ManifestFileName, os.Getpid(), mismatchedStart))

	recovered, err := Recover(root, false)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered != 1 {
		t.Errorf("Recover recovered %d transactions, want 1", recovered)
	}
	if _, statErr := os.Stat(recycled); !os.IsNotExist(statErr) {
		t.Errorf("recovery kept recycled-PID temp %s: %v", recycled, statErr)
	}
}

// TestSweepOrphanManifestTempsMissingRoot covers the ErrNotExist branch used
// when the project root disappears during recovery.
func TestSweepOrphanManifestTempsMissingRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if err := sweepOrphanManifestTemps(context.Background(), missing); err != nil {
		t.Errorf("sweepOrphanManifestTemps(missing root) = %v, want nil", err)
	}
}

// TestRecoverSweepFailureKeepsPendingTransactionForRetry verifies a failed
// root-temp sweep leaves the pending transaction intact so recovery can be
// retried once the filesystem error is fixed.
func TestRecoverSweepFailureKeepsPendingTransactionForRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}

	for _, discard := range []bool{false, true} {
		name := "recover"
		if discard {
			name = "discard"
		}
		t.Run(name, func(t *testing.T) {
			testRecoverSweepFailureRetry(t, discard)
		})
	}
}

// chmodTestDir changes a test directory's permissions with cleanup restored to
// 0750 when the test finishes.
func chmodTestDir(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatalf("chmod %s to %o: %v", dir, mode, err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // restore test directory permissions
}

// testRecoverSweepFailureRetry exercises one recover/discard failure and retry.
func testRecoverSweepFailureRetry(t *testing.T, discard bool) {
	root := t.TempDir()
	txDir := createDeadTransaction(t, root)
	orphan := writeManifestTemp(t, root,
		fmt.Sprintf("%s.%d-777777.tmp", fileutil.ManifestFileName, 1<<30))

	chmodTestDir(t, root, 0o500)

	recovered, err := Recover(root, discard)
	if err == nil {
		t.Fatalf("Recover(discard=%v) succeeded on a read-only project root", discard)
	}
	if recovered != 0 {
		t.Errorf("failed sweep reported %d recovered/discarded, want 0", recovered)
	}
	if _, statErr := os.Stat(txDir); statErr != nil {
		t.Errorf("failed sweep consumed transaction directory %s: %v", txDir, statErr)
	}
	if _, statErr := os.Stat(orphan); statErr != nil {
		t.Errorf("failed sweep removed orphan temp %s: %v", orphan, statErr)
	}

	chmodTestDir(t, root, 0o750)
	recovered, err = Recover(root, discard)
	if err != nil {
		t.Fatalf("retry Recover(discard=%v): %v", discard, err)
	}
	if recovered != 1 {
		t.Errorf("retry recovered/discarded %d transactions, want 1", recovered)
	}
	if _, statErr := os.Lstat(orphan); !os.IsNotExist(statErr) {
		t.Errorf("retry left orphan temp %s: %v", orphan, statErr)
	}
}

// TestRecoverSweepCancellationKeepsPendingTransactionForRetry verifies
// cancellation during the root-temp sweep leaves the pending transaction
// available for a retry.
func TestRecoverSweepCancellationKeepsPendingTransactionForRetry(t *testing.T) {
	root := t.TempDir()
	txDir := createDeadTransaction(t, root)
	orphan := writeManifestTemp(t, root, fileutil.ManifestFileName+".555.tmp")

	ctx := &cancelWhenGoneContext{Context: context.Background(), path: orphan}
	recovered, err := RecoverContext(ctx, root, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RecoverContext error = %v, want context.Canceled", err)
	}
	if recovered != 0 {
		t.Errorf("canceled recovery reported %d recoveries, want 0", recovered)
	}
	if _, statErr := os.Stat(txDir); statErr != nil {
		t.Errorf("canceled sweep consumed transaction directory %s: %v", txDir, statErr)
	}
	if _, statErr := os.Stat(orphan); !os.IsNotExist(statErr) {
		t.Errorf("sweep did not process orphan temp before cancellation: %v", statErr)
	}

	recovered, err = Recover(root, false)
	if err != nil {
		t.Fatalf("retry Recover: %v", err)
	}
	if recovered != 1 {
		t.Errorf("retry recovered %d transactions, want 1", recovered)
	}
	if _, statErr := os.Stat(txDir); !os.IsNotExist(statErr) {
		t.Errorf("retry left transaction directory %s: %v", txDir, statErr)
	}
}
