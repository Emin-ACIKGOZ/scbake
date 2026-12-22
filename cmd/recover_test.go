// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/util/fileutil"
)

// restoreCommandContexts records the contexts stored on rootCmd and recoverCmd
// and restores them in cleanup. Cobra copies the root's context onto a
// subcommand the first time it runs, so a test that cancels the context leaves
// it behind for later tests. Command.Context returns the stored value without
// defaulting, so a nil context is restored as nil.
func restoreCommandContexts(t *testing.T) {
	t.Helper()
	prevRoot := rootCmd.Context()
	prevRecover := recoverCmd.Context()
	t.Cleanup(func() {
		rootCmd.SetContext(prevRoot)
		recoverCmd.SetContext(prevRecover)
	})
}

// TestRecoverCommandHonorsCanceledContext verifies that `recover` returns the
// context error instead of reporting that no transaction was found after a
// SIGINT/SIGTERM canceled the command.
func TestRecoverCommandHonorsCanceledContext(t *testing.T) {
	resetFlags()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	restoreCommandContexts(t)
	rootCmd.SetContext(ctx)

	var err error
	output := captureStdout(t, func() {
		err = executeCLI("recover", t.TempDir())
	})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("recover error = %v, want context.Canceled", err)
	}
	if strings.Contains(output, "No interrupted transaction found") {
		t.Errorf("recover reported no transaction after cancellation: %q", output)
	}
}

// recoverCrashRootEnv names the project root that a child test process must
// interrupt. The child leaves an uncommitted `new` transaction behind, reports
// readiness, and then blocks until the parent kills it with Process.Kill, which
// is what SIGKILL does to the on-disk state.
const recoverCrashRootEnv = "SCBAKE_RECOVER_TEST_CRASH_ROOT"

// TestRecoverNewDryRunListsPostCrashFiles verifies that `recover --dry-run` on
// an interrupted `new` lists the project files that recovery would delete,
// including files written after the crash, and that recovery without --force
// refuses to delete the project root.
func TestRecoverNewDryRunListsPostCrashFiles(t *testing.T) { //nolint:cyclop // one linear crash, dry-run, refuse, and force scenario
	resetFlags()
	t.Cleanup(resetFlags)
	restoreCommandContexts(t)
	// Earlier tests cancel the command context; cobra keeps it on the subcommand.
	rootCmd.SetContext(context.Background())
	recoverCmd.SetContext(context.Background())

	if root := os.Getenv(recoverCrashRootEnv); root != "" {
		tx, err := transaction.NewWithOptions(root, transaction.Options{RemoveRootOnRecovery: true})
		if err != nil {
			t.Fatal(err)
		}
		created := filepath.Join(root, "main.go")
		if err := tx.TrackWrite(created, []byte("partial")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(created, []byte("partial"), fileutil.FilePerms); err != nil { //nolint:gosec // root comes from the parent test's own temp dir
			t.Fatal(err)
		}
		fmt.Println("crash-ready")
		// The parent kills this process; it must never return normally.
		time.Sleep(time.Minute)
		t.Fatal("crash helper was not killed by the parent")
	}

	root := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(root, fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}
	// Project discovery walks up from the root to the first marker. TMPDIR can
	// sit inside a git checkout, so mark the root to keep discovery here.
	if err := os.Mkdir(filepath.Join(root, ".git"), fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRecoverNewDryRunListsPostCrashFiles$") //nolint:gosec // re-runs this test binary
	child.Env = append(os.Environ(), recoverCrashRootEnv+"="+root)
	var childStderr bytes.Buffer
	child.Stderr = &childStderr
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	ready := false
	var childStdout strings.Builder
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		childStdout.WriteString(scanner.Text() + "\n")
		if scanner.Text() == "crash-ready" {
			ready = true
			break
		}
	}
	if !ready {
		_ = child.Process.Kill()
		_ = child.Wait()
		t.Fatalf("crash helper did not reach the interrupted state\nstdout: %s\nstderr: %s", childStdout.String(), childStderr.String())
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatalf("kill crash helper: %v", err)
	}
	// The kill is the intended outcome, so the wait error is expected.
	_ = child.Wait()

	if err := os.WriteFile(filepath.Join(root, "POST_CRASH.txt"), []byte("note\n"), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}
	nestedInternalFile := filepath.Join(root, "nested", fileutil.InternalDir, "user-data.txt")
	if err := os.MkdirAll(filepath.Dir(nestedInternalFile), fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedInternalFile, []byte("user data"), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}

	var dryErr error
	dryOut := captureStdout(t, func() {
		dryErr = executeCLI("recover", "--dry-run", root)
	})
	if dryErr != nil {
		t.Fatalf("recover --dry-run error = %v", dryErr)
	}
	for _, want := range []string{"POST_CRASH.txt", filepath.ToSlash(filepath.Join("nested", fileutil.InternalDir, "user-data.txt"))} {
		if !strings.Contains(dryOut, want) {
			t.Errorf("recover --dry-run does not list %q: %q", want, dryOut)
		}
	}

	resetFlags()
	if err := executeCLI("recover", root); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("recover without --force error = %v, want refusal that names --force", err)
	}
	if _, err := os.Stat(filepath.Join(root, "POST_CRASH.txt")); err != nil {
		t.Fatalf("refused recover removed the post-crash file: %v", err)
	}

	// Symlink creation needs elevated privileges on Windows.
	if runtime.GOOS != "windows" {
		checkRecoverThroughSymlink(t, root)
	}

	resetFlags()
	if err := executeCLI("recover", "--force", root); err != nil {
		t.Fatalf("recover --force error = %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("recover --force left project root %s in place: %v", root, err)
	}
}

// checkRecoverThroughSymlink verifies that a symlinked spelling of an
// interrupted new's root previews the same files and names the real directory,
// because recovery canonicalizes the root and deletes the real one. It also
// verifies that the symlinked spelling still refuses without --force.
func checkRecoverThroughSymlink(t *testing.T, root string) {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatalf("create symlink to project root: %v", err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	resetFlags()
	var dryErr error
	linkOut := captureStdout(t, func() {
		dryErr = executeCLI("recover", "--dry-run", link)
	})
	if dryErr != nil {
		t.Fatalf("recover --dry-run through symlink error = %v", dryErr)
	}
	for _, want := range []string{"POST_CRASH.txt", "main.go", filepath.ToSlash(filepath.Join("nested", fileutil.InternalDir, "user-data.txt")), fmt.Sprintf("%q", realRoot)} {
		if !strings.Contains(linkOut, want) {
			t.Errorf("recover --dry-run through symlink missing %q: %q", want, linkOut)
		}
	}

	resetFlags()
	if err := executeCLI("recover", link); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("recover through symlink without --force error = %v, want refusal that names --force", err)
	}
	if _, err := os.Stat(filepath.Join(root, "POST_CRASH.txt")); err != nil {
		t.Fatalf("refused recover through symlink removed the post-crash file: %v", err)
	}
}

// TestPrintRootRemovalStopsAtPreviewBudget verifies that the preview lists at
// most maxPreviewFiles files and reports a lower bound when more exist.
func TestPrintRootRemovalStopsAtPreviewBudget(t *testing.T) {
	root := t.TempDir()
	for i := range maxPreviewFiles + 5 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%02d.txt", i)), []byte("x"), fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
	}

	var err error
	out := captureStdout(t, func() {
		err = printRootRemoval(context.Background(), root, transaction.PendingTransaction{Dir: "tx", PID: 1})
	})
	if err != nil {
		t.Fatalf("printRootRemoval error = %v", err)
	}
	if listed := strings.Count(out, "\n  \""); listed != maxPreviewFiles {
		t.Errorf("preview listed %d files, want %d: %q", listed, maxPreviewFiles, out)
	}
	if want := fmt.Sprintf("at least %d file(s)", maxPreviewFiles+1); !strings.Contains(out, want) {
		t.Errorf("preview does not report %q: %q", want, out)
	}
}

// TestPrintRootRemovalHonorsCanceledContext verifies that the preview walk
// stops when the command context is canceled.
func TestPrintRootRemovalHonorsCanceledContext(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := printRootRemoval(ctx, root, transaction.PendingTransaction{Dir: "tx", PID: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("printRootRemoval with canceled context error = %v, want context.Canceled", err)
	}
}

// TestPrintRootRemovalNextStepDependsOnForce verifies the closing instruction
// does not tell the user to pass --force again when it was already passed.
func TestPrintRootRemovalNextStepDependsOnForce(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}
	original := force
	t.Cleanup(func() { force = original })

	force = false
	out := captureStdout(t, func() {
		if err := printRootRemoval(context.Background(), root, transaction.PendingTransaction{Dir: "tx", PID: 1}); err != nil {
			t.Fatalf("printRootRemoval error = %v", err)
		}
	})
	if !strings.Contains(out, "Rerun the same command with --force to delete them.") {
		t.Errorf("preview without --force does not ask for --force: %q", out)
	}

	force = true
	out = captureStdout(t, func() {
		if err := printRootRemoval(context.Background(), root, transaction.PendingTransaction{Dir: "tx", PID: 1}); err != nil {
			t.Fatalf("printRootRemoval error = %v", err)
		}
	})
	if strings.Contains(out, "--force") {
		t.Errorf("preview with --force still asks for --force: %q", out)
	}
	if !strings.Contains(out, "without --dry-run") {
		t.Errorf("preview with --force does not say to run without --dry-run: %q", out)
	}
}

// TestPrintRootRemovalCountNotesDirectories verifies a root holding only empty
// directories does not report a bare "0 file(s)" count without saying that the
// count excludes directories.
func TestPrintRootRemovalCountNotesDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if err := printRootRemoval(context.Background(), root, transaction.PendingTransaction{Dir: "tx", PID: 1}); err != nil {
			t.Fatalf("printRootRemoval error = %v", err)
		}
	})
	if !strings.Contains(out, "0 file(s) would be deleted; the count excludes directories") {
		t.Errorf("preview does not state that the count excludes directories: %q", out)
	}
}
