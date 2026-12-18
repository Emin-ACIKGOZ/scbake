// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/proc"
	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
	"time"
)

const (
	manifestCrashHelperEnv   = "SCBAKE_MANIFEST_CRASH_HELPER"
	manifestCrashRootEnv     = "SCBAKE_MANIFEST_CRASH_ROOT"
	manifestCrashMarkerEnv   = "SCBAKE_MANIFEST_CRASH_MARKER"
	manifestCrashModeEnv     = "SCBAKE_MANIFEST_CRASH_MODE"
	manifestCrashRootMode    = "root-temp"
	manifestCrashTxTempMode  = "transaction-temp"
	manifestCrashWaitTimeout = 10 * time.Second
)

const originalCrashManifest = "# original manifest\n"

// TestManifestSaveCrashHelperProcess is the child half of the delayed-rename
// regression fixture. It starts a real manifest save, records the temp path
// when rename is reached, and then waits to be SIGKILLed by the parent.
func TestManifestSaveCrashHelperProcess(t *testing.T) {
	if os.Getenv(manifestCrashHelperEnv) != "1" {
		t.Skip("helper process only")
	}

	root := os.Getenv(manifestCrashRootEnv)
	marker := os.Getenv(manifestCrashMarkerEnv)
	mode := os.Getenv(manifestCrashModeEnv)
	installBlockingManifestRename(marker)

	tx, err := transaction.New(root)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	manifestPath := filepath.Join(root, fileutil.ManifestFileName)
	if err := tx.Track(manifestPath); err != nil {
		t.Fatalf("tx.Track: %v", err)
	}

	runCrashHelperSave(t, tx, root, mode)
}

// installBlockingManifestRename records the temp path when Save reaches rename
// and then waits to be killed by the parent test process.
func installBlockingManifestRename(marker string) {
	renameManifest = func(oldPath, _ string) error {
		if err := os.WriteFile(marker, []byte(oldPath), fileutil.PrivateFilePerms); err != nil { //nolint:gosec // test-controlled helper marker path
			return err
		}
		for {
			time.Sleep(time.Hour)
		}
	}
}

// runCrashHelperSave runs the requested Save variant in the helper process.
func runCrashHelperSave(t *testing.T, tx *transaction.Manager, root, mode string) {
	t.Helper()

	m := &types.Manifest{SbakeVersion: DefaultSbakeVersion}
	var err error
	switch mode {
	case manifestCrashRootMode:
		err = Save(m, root)
	case manifestCrashTxTempMode:
		var tempDir string
		tempDir, err = tx.TempDir()
		if err == nil {
			err = SaveWithTempDir(m, root, tempDir)
		}
	default:
		t.Fatalf("unknown helper mode %q", mode)
	}
	if err != nil {
		t.Fatalf("manifest save returned before kill: %v", err)
	}
	t.Fatal("manifest save unexpectedly completed")
}

// TestSIGKILLDuringManifestSaveRecoverRemovesTemp is the delayed-rename
// regression fixture for issue #259. It kills a process blocked between temp
// creation and rename, then verifies that recovery leaves no manifest temp
// behind while restoring the original manifest.
func TestSIGKILLDuringManifestSaveRecoverRemovesTemp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGKILL is not available on Windows")
	}

	tests := []struct {
		name string
		mode string
	}{
		{name: "save writes root temp", mode: manifestCrashRootMode},
		{name: "transaction owns temp", mode: manifestCrashTxTempMode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			originalPath := filepath.Join(root, fileutil.ManifestFileName)
			if err := os.WriteFile(originalPath, []byte(originalCrashManifest), fileutil.PrivateFilePerms); err != nil {
				t.Fatalf("writing original manifest: %v", err)
			}
			marker := filepath.Join(t.TempDir(), "rename.started")
			runDelayedManifestSaveUntilKilled(t, root, marker, tt.mode)

			before := findManifestTempFiles(t, root)
			if len(before) == 0 {
				t.Fatal("delayed rename fixture left no manifest temp to recover")
			}

			recovered, err := transaction.Recover(root, false)
			if err != nil {
				t.Fatalf("Recover: %v", err)
			}
			if recovered != 1 {
				t.Fatalf("Recover recovered %d transactions, want 1", recovered)
			}
			if after := findManifestTempFiles(t, root); len(after) != 0 {
				t.Errorf("recovery left manifest temp files behind: %v", after)
			}
			got, err := os.ReadFile(originalPath) //nolint:gosec // test-controlled path
			if err != nil {
				t.Fatalf("reading restored manifest: %v", err)
			}
			if string(got) != originalCrashManifest {
				t.Errorf("restored manifest = %q, want %q", got, originalCrashManifest)
			}
		})
	}
}

// runDelayedManifestSaveUntilKilled starts the helper process, waits for it to
// reach the delayed rename with its temp file present, and SIGKILLs it.
func runDelayedManifestSaveUntilKilled(t *testing.T, root, marker, mode string) {
	t.Helper()

	//nolint:gosec // Re-executes the current test binary as a crash helper.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestManifestSaveCrashHelperProcess$", "--")
	cmd.Env = append(os.Environ(),
		manifestCrashHelperEnv+"=1",
		manifestCrashRootEnv+"="+root,
		manifestCrashMarkerEnv+"="+marker,
		manifestCrashModeEnv+"="+mode,
	)
	var output strings.Builder
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting manifest save helper: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	waitForManifestCrashMarker(t, marker, cmd, &output)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("killing manifest save helper: %v", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("SIGKILL unexpectedly reported success")
	}
}

// waitForManifestCrashMarker waits until the helper reaches rename, or fails
// early if the helper exits.
func waitForManifestCrashMarker(t *testing.T, marker string, cmd *exec.Cmd, output *strings.Builder) {
	t.Helper()

	deadline := time.Now().Add(manifestCrashWaitTimeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	t.Fatalf("timed out waiting for delayed rename marker; helper output: %s", output.String())
}

// findManifestTempFiles lists every scbake.toml.*.tmp file under root.
func findManifestTempFiles(t *testing.T, root string) []string {
	t.Helper()

	var found []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		matched, matchErr := filepath.Match(fileutil.ManifestFileName+".*.tmp", info.Name())
		if matchErr != nil {
			return matchErr
		}
		if matched {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking root for manifest temp files: %v", err)
	}
	return found
}

// TestSaveWithTempDir_PublishesManifestAndRemovesTemp verifies the happy path
// writes the manifest and leaves neither root nor transaction temp files.
func TestSaveWithTempDir_PublishesManifestAndRemovesTemp(t *testing.T) {
	root := t.TempDir()
	tx, err := transaction.New(root)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })

	tempDir, err := tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	m := &types.Manifest{SbakeVersion: DefaultSbakeVersion}
	if err := SaveWithTempDir(m, root, tempDir); err != nil {
		t.Fatalf("SaveWithTempDir: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, fileutil.ManifestFileName)); err != nil {
		t.Fatalf("manifest was not published: %v", err)
	}
	if leftovers := findManifestTempFiles(t, root); len(leftovers) != 0 {
		t.Errorf("SaveWithTempDir left temp files behind: %v", leftovers)
	}
}

// TestSaveWithTempDir_CreatesTempInTransactionDir proves the real Save path
// creates its temp file under the supplied transaction directory.
func TestSaveWithTempDir_CreatesTempInTransactionDir(t *testing.T) {
	root := t.TempDir()
	tx, err := transaction.New(root)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })

	tempDir, err := tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}
	var observedOld string
	previous := renameManifest
	renameManifest = func(oldPath, newPath string) error {
		observedOld = oldPath
		if _, statErr := os.Stat(oldPath); statErr != nil { //nolint:gosec // test hook inspects the Save temp path
			t.Errorf("temp missing at rename: %v", statErr)
		}
		return os.Rename(oldPath, newPath) //nolint:gosec // test hook forwards the validated Save rename
	}
	t.Cleanup(func() { renameManifest = previous })

	m := &types.Manifest{SbakeVersion: DefaultSbakeVersion}
	if err := SaveWithTempDir(m, root, tempDir); err != nil {
		t.Fatalf("SaveWithTempDir: %v", err)
	}
	if filepath.Dir(observedOld) != tempDir {
		t.Errorf("temp directory = %q, want %q", filepath.Dir(observedOld), tempDir)
	}
}

// TestSaveWithTempDir_RenameFailureCleansTemp verifies a failed rename removes
// the temp file and leaves the existing manifest untouched.
func TestSaveWithTempDir_RenameFailureCleansTemp(t *testing.T) {
	root := t.TempDir()
	originalPath := filepath.Join(root, fileutil.ManifestFileName)
	if err := os.WriteFile(originalPath, []byte(originalCrashManifest), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing original manifest: %v", err)
	}
	tx, err := transaction.New(root)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	tempDir, err := tx.TempDir()
	if err != nil {
		t.Fatalf("TempDir: %v", err)
	}

	previous := renameManifest
	renameManifest = func(_, _ string) error { return errors.New("injected rename failure") }
	t.Cleanup(func() { renameManifest = previous })

	m := &types.Manifest{SbakeVersion: DefaultSbakeVersion}
	err = SaveWithTempDir(m, root, tempDir)
	if err == nil || !strings.Contains(err.Error(), "failed to replace manifest file") {
		t.Fatalf("SaveWithTempDir error = %v, want a rename failure", err)
	}
	if leftovers := findManifestTempFiles(t, root); len(leftovers) != 0 {
		t.Errorf("failed SaveWithTempDir left temp files behind: %v", leftovers)
	}
	got, readErr := os.ReadFile(originalPath) //nolint:gosec // test-controlled path
	if readErr != nil || string(got) != originalCrashManifest {
		t.Errorf("failed SaveWithTempDir changed the manifest: %q (err %v)", got, readErr)
	}
}

// TestSaveWithTempDir_RejectsInvalidTempDir verifies the temp directory must
// exist inside the project root.
func TestSaveWithTempDir_RejectsInvalidTempDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	m := &types.Manifest{SbakeVersion: DefaultSbakeVersion}

	if err := SaveWithTempDir(m, root, outside); err == nil ||
		!strings.Contains(err.Error(), "invalid manifest temp directory") {
		t.Errorf("escaping temp dir error = %v, want a containment error", err)
	}
	fileNotDir := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(fileNotDir, []byte("x"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing file: %v", err)
	}
	if err := SaveWithTempDir(m, root, fileNotDir); err == nil ||
		!strings.Contains(err.Error(), "not a directory") {
		t.Errorf("file temp dir error = %v, want a not-a-directory error", err)
	}
	if leftovers := findManifestTempFiles(t, root); len(leftovers) != 0 {
		t.Errorf("rejected SaveWithTempDir left temp files behind: %v", leftovers)
	}
}

// createDeadRecoveryTransaction writes a pending uncommitted transaction owned
// by a dead PID so Recover has a recovery trigger.
func createDeadRecoveryTransaction(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, fileutil.InternalDir, fileutil.TmpDir, "tx-dead")
	if err := os.MkdirAll(dir, fileutil.DirPerms); err != nil {
		t.Fatalf("creating dead transaction dir: %v", err)
	}
	header := fmt.Sprintf("{\"version\":2,\"pid\":%d,\"started\":%q}\n",
		1<<30, time.Now().UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), []byte(header), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing dead transaction journal: %v", err)
	}
	return dir
}

// TestRecoverKeepsLiveManifestSaveTemp verifies recovery never removes the root
// temp of a live concurrent manifest.Save, and lets that save finish normally.
func TestRecoverKeepsLiveManifestSaveTemp(t *testing.T) {
	root := t.TempDir()
	createDeadRecoveryTransaction(t, root)

	renameReached, releaseRename, saveDone := installLiveSaveRenameHook(t)
	go func() { saveDone <- Save(&types.Manifest{SbakeVersion: DefaultSbakeVersion}, root) }()

	liveTemp := waitForLiveSaveRename(t, renameReached, saveDone)
	requireLiveTempOwner(t, liveTemp)
	recoverDeadTransactionForTest(t, root)
	requirePathExists(t, liveTemp, "Recover removed live save temp")
	finishLiveSave(t, releaseRename, saveDone)
	requirePathExists(t, filepath.Join(root, fileutil.ManifestFileName), "live Save did not publish the manifest")
	requirePathMissing(t, liveTemp, "live Save left temp after rename")
}

// installLiveSaveRenameHook blocks Save at rename, reports the temp path, and
// releases the rename when the returned channel is closed.
func installLiveSaveRenameHook(t *testing.T) (reached chan string, release chan struct{}, done chan error) {
	t.Helper()
	reached = make(chan string, 1)
	release = make(chan struct{})
	done = make(chan error, 1)
	previous := renameManifest
	renameManifest = func(oldPath, newPath string) error {
		reached <- oldPath
		<-release
		return os.Rename(oldPath, newPath) //nolint:gosec // test hook forwards the validated Save rename
	}
	t.Cleanup(func() { renameManifest = previous })
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	return reached, release, done
}

// waitForLiveSaveRename waits until the live Save reaches its blocked rename.
func waitForLiveSaveRename(t *testing.T, reached <-chan string, done <-chan error) string {
	t.Helper()
	select {
	case path := <-reached:
		return path
	case err := <-done:
		t.Fatalf("live Save exited before delayed rename: %v", err)
	case <-time.After(manifestCrashWaitTimeout):
		t.Fatal("timed out waiting for live Save to reach rename")
	}
	return ""
}

// requireLiveTempOwner asserts path carries the current process identity.
func requireLiveTempOwner(t *testing.T, path string) {
	t.Helper()
	pid, ownerStart, owned := fileutil.ManifestTempOwner(filepath.Base(path))
	if !owned || pid != os.Getpid() || ownerStart != proc.StartToken(os.Getpid()) {
		t.Fatalf("live temp %q owner = (%d, %q, %v), want current process identity",
			path, pid, ownerStart, owned)
	}
	requirePathExists(t, path, "live temp missing before recovery")
}

// recoverDeadTransactionForTest runs Recover and expects one transaction.
func recoverDeadTransactionForTest(t *testing.T, root string) {
	t.Helper()
	recovered, err := transaction.Recover(root, false)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("Recover recovered %d transactions, want 1", recovered)
	}
}

// finishLiveSave releases the blocked rename and waits for Save to finish.
func finishLiveSave(t *testing.T, release chan struct{}, done <-chan error) {
	t.Helper()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("live Save failed after recovery: %v", err)
		}
	case <-time.After(manifestCrashWaitTimeout):
		t.Fatal("timed out waiting for live Save to finish")
	}
}

// requirePathExists fails unless path is present.
func requirePathExists(t *testing.T, path, message string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s: %v", message, err)
	}
}

// requirePathMissing fails unless path is absent.
func requirePathMissing(t *testing.T, path, message string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s: %v", message, err)
	}
}
