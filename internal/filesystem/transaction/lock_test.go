// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package transaction

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"scbake/internal/util/fileutil"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	lockHelperReadyName = "lock-helper-ready"
	lockHelperWait      = 10 * time.Second

	testStateDirPerm os.FileMode = 0o700
)

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("expected %s to be absent, got err=%v", path, err)
	}
}

func acquireForTest(t *testing.T, root string) *RootLock {
	t.Helper()
	lock, err := AcquireRootLock(root)
	if err != nil {
		t.Fatalf("AcquireRootLock(%s) failed: %v", root, err)
	}
	return lock
}

// TestAcquireRootLock_BusyThenReacquire verifies the central lock invariant: a
// second holder is rejected with ErrBusy while the first is held, and the root
// is lockable again immediately after release.
func TestAcquireRootLock_BusyThenReacquire(t *testing.T) {
	root := t.TempDir()

	first := acquireForTest(t, root)
	defer func() { _ = first.Release() }()

	second, err := AcquireRootLock(root)
	if !errors.Is(err, ErrBusy) {
		if second != nil {
			_ = second.Release()
		}
		t.Fatalf("second AcquireRootLock() error = %v, want ErrBusy", err)
	}

	if err := first.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	reacquired := acquireForTest(t, root)
	if err := reacquired.Release(); err != nil {
		t.Fatalf("Release() after reacquire failed: %v", err)
	}
}

// TestAcquireRootLock_StaleFileHarmless ensures a leftover lock file from a
// crash is not treated as an active lock; kernel state is authoritative.
func TestAcquireRootLock_StaleFileHarmless(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, fileutil.InternalDir)
	if err := os.MkdirAll(stateDir, testStateDirPerm); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(stateDir, fileutil.LockFileName)
	if err := os.WriteFile(lockPath, nil, fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}

	lock := acquireForTest(t, root)
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
}

// TestAcquireRootLock_MissingRootPolicy verifies the createRoot parameter: only
// commands that bootstrap a project may create the root, while commands that
// operate on an existing project fail without leaving an empty directory.
func TestAcquireRootLock_MissingRootPolicy(t *testing.T) {
	parent := t.TempDir()

	t.Run("existing project does not create", func(t *testing.T) {
		root := filepath.Join(parent, "missing")
		lock, err := AcquireRootLock(root)
		if lock != nil {
			_ = lock.Release()
			t.Fatal("AcquireRootLock returned a lock for a missing root")
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("AcquireRootLock error = %v, want fs.ErrNotExist", err)
		}
		if !strings.Contains(err.Error(), "project root") {
			t.Errorf("AcquireRootLock error = %v, want a missing-root message", err)
		}
		assertNotExist(t, root)
	})

	t.Run("new may create", func(t *testing.T) {
		root := filepath.Join(parent, "created")
		lock, err := AcquireRootLock(root, true)
		if err != nil {
			t.Fatalf("AcquireRootLock(createRoot=true) failed: %v", err)
		}
		if _, err := os.Stat(root); err != nil {
			t.Errorf("AcquireRootLock(createRoot=true) did not create the root: %v", err)
		}
		if err := lock.Release(); err != nil {
			t.Fatalf("Release() failed: %v", err)
		}
		assertNotExist(t, filepath.Join(root, fileutil.InternalDir))
	})
}

// TestAcquireRootLock_PrunedStateDirDoesNotReportMissingRoot verifies that an
// ENOENT from the post-Mkdir containment check is retried while the project
// root exists. A dangling .scbake symlink deterministically produces the same
// ENOENT shape as a concurrent prune between Lstat and EvalSymlinks.
func TestAcquireRootLock_PrunedStateDirDoesNotReportMissingRoot(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}

	root := t.TempDir()
	stateDir := filepath.Join(root, fileutil.InternalDir)
	if err := os.Symlink(filepath.Join(root, "missing-target"), stateDir); err != nil {
		t.Fatal(err)
	}

	lock, err := AcquireRootLock(root)
	if lock != nil {
		_ = lock.Release()
		t.Fatal("AcquireRootLock returned a lock for an unresolvable state dir")
	}
	if err == nil {
		t.Fatal("AcquireRootLock succeeded for an unresolvable state dir")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("AcquireRootLock error = %v, want a retry/contention error, not fs.ErrNotExist", err)
	}
	if strings.Contains(err.Error(), "project root") {
		t.Fatalf("AcquireRootLock error = %v, want no missing-root claim", err)
	}
	if _, statErr := os.Stat(root); statErr != nil {
		t.Fatalf("project root disappeared: %v", statErr)
	}
}

// TestAcquireRootLock_CreatesPrivateState verifies the state directory and lock
// file are created owner-only so a shared repository does not expose them.
func TestAcquireRootLock_CreatesPrivateState(t *testing.T) {
	root := t.TempDir()
	lock := acquireForTest(t, root)
	defer func() { _ = lock.Release() }()

	if runtime.GOOS == osWindows {
		return // Windows does not expose POSIX mode bits.
	}

	stateDir := filepath.Join(root, fileutil.InternalDir)
	stateInfo, err := os.Stat(stateDir)
	if err != nil {
		t.Fatalf("stat state dir: %v", err)
	}
	if got := stateInfo.Mode().Perm(); got != testStateDirPerm {
		t.Errorf("%s mode = %o, want %o", stateDir, got, testStateDirPerm)
	}

	lockInfo, err := os.Stat(filepath.Join(stateDir, fileutil.LockFileName))
	if err != nil {
		t.Fatalf("stat lock file: %v", err)
	}
	if got := lockInfo.Mode().Perm(); got != fileutil.PrivateFilePerms {
		t.Errorf("lock mode = %o, want %o", got, fileutil.PrivateFilePerms)
	}
}

// TestRootLock_ReleaseRemovesState verifies release removes the lock file and
// prunes an empty .scbake directory, preserving the existing cleanup contract.
func TestRootLock_ReleaseRemovesState(t *testing.T) {
	root := t.TempDir()
	lock := acquireForTest(t, root)

	lockPath := filepath.Join(root, fileutil.InternalDir, fileutil.LockFileName)
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("lock file missing while held: %v", err)
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	assertNotExist(t, lockPath)
	assertNotExist(t, filepath.Join(root, fileutil.InternalDir))
}

// TestAcquireRootLock_RecreatesPrunedStateDir is a regression guard for a
// concurrent release pruning .scbake after another process resolved the lock
// paths. Resolution must not require .scbake to exist; acquisition recreates it.
func TestAcquireRootLock_RecreatesPrunedStateDir(t *testing.T) {
	root := t.TempDir()

	paths, err := resolveRootLockPaths(root, false)
	if err != nil {
		t.Fatalf("resolveRootLockPaths() failed for a project without .scbake: %v", err)
	}
	if err := os.RemoveAll(paths.stateDir); err != nil {
		t.Fatalf("remove state dir: %v", err)
	}

	lock, retry, err := tryAcquireRootLock(paths)
	if err != nil {
		t.Fatalf("tryAcquireRootLock() failed after .scbake was pruned: %v", err)
	}
	if retry || lock == nil {
		t.Fatalf("tryAcquireRootLock() = (%v, %v), want a held lock", lock, retry)
	}
	defer func() { _ = lock.Release() }()

	if _, err := os.Stat(paths.lockPath); err != nil {
		t.Fatalf("lock file missing after recreating state dir: %v", err)
	}
}

// TestIsRetryableRootLockOpenError verifies the transient Darwin/APFS EINVAL
// classifier is scoped to open errors on macOS and does not retry other
// platforms, other operations, or the separately handled ENOENT.
func TestIsRetryableRootLockOpenError(t *testing.T) {
	tests := []struct {
		name string
		goos string
		err  error
		want bool
	}{
		{
			name: "darwin open EINVAL",
			goos: "darwin",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: true,
		},
		{
			name: "darwin wrapped open EINVAL",
			goos: "darwin",
			err:  fmt.Errorf("open lock: %w", &os.PathError{Op: "open", Err: syscall.EINVAL}),
			want: true,
		},
		{
			name: "linux open EINVAL is terminal",
			goos: "linux",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "windows open EINVAL is terminal",
			goos: "windows",
			err:  &os.PathError{Op: "open", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "darwin ENOENT keeps its own retry path",
			goos: "darwin",
			err:  &os.PathError{Op: "open", Err: syscall.ENOENT},
			want: false,
		},
		{
			name: "darwin non-open EINVAL is terminal",
			goos: "darwin",
			err:  &os.PathError{Op: "stat", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "darwin bare EINVAL is terminal",
			goos: "darwin",
			err:  syscall.EINVAL,
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRetryableRootLockOpenError(tt.goos, tt.err); got != tt.want {
				t.Errorf("isRetryableRootLockOpenError(%q, %v) = %v, want %v", tt.goos, tt.err, got, tt.want)
			}
		})
	}
}

func newRootLockRetryPaths(t *testing.T) rootLockPaths {
	t.Helper()
	paths, err := resolveRootLockPaths(t.TempDir(), false)
	if err != nil {
		t.Fatalf("resolveRootLockPaths() failed: %v", err)
	}
	return paths
}

// TestTryAcquireRootLock_RetriesTransientDarwinEINVAL verifies a transient
// Darwin open EINVAL is retried and the next successful open is returned.
func TestTryAcquireRootLock_RetriesTransientDarwinEINVAL(t *testing.T) {
	paths := newRootLockRetryPaths(t)
	attempts := 0
	open := func(root, path string) (*os.File, error) {
		attempts++
		if attempts < 3 {
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
		}
		return acquireLockFile(root, path)
	}

	lock, retry, err := tryAcquireRootLockWith(paths, open, "darwin")
	if err != nil {
		t.Fatalf("tryAcquireRootLockWith() failed after transient EINVAL: %v", err)
	}
	if retry || lock == nil {
		t.Fatalf("tryAcquireRootLockWith() = (%v, %v), want a held lock", lock, retry)
	}
	defer func() { _ = lock.Release() }()
	if attempts != 3 {
		t.Errorf("open attempts = %d, want 3", attempts)
	}
}

// TestTryAcquireRootLock_RecreatesStateDirAfterOpenEINVAL verifies every retry
// re-runs ensureRootLockDir before opening the lock again.
func TestTryAcquireRootLock_RecreatesStateDirAfterOpenEINVAL(t *testing.T) {
	paths := newRootLockRetryPaths(t)
	attempts := 0
	open := func(root, path string) (*os.File, error) {
		attempts++
		if attempts == 1 {
			if err := os.RemoveAll(paths.stateDir); err != nil {
				t.Fatalf("removing state dir: %v", err)
			}
			return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
		}
		return acquireLockFile(root, path)
	}

	lock, retry, err := tryAcquireRootLockWith(paths, open, "darwin")
	if err != nil {
		t.Fatalf("tryAcquireRootLockWith() failed after recreating state dir: %v", err)
	}
	if retry || lock == nil {
		t.Fatalf("tryAcquireRootLockWith() = (%v, %v), want a held lock", lock, retry)
	}
	defer func() { _ = lock.Release() }()
	if attempts != 2 {
		t.Errorf("open attempts = %d, want 2", attempts)
	}
	if _, err := os.Stat(paths.stateDir); err != nil {
		t.Errorf("state directory was not recreated before retry: %v", err)
	}
}

// TestTryAcquireRootLock_DarwinEINVALExhaustsAttempts verifies persistent
// Darwin EINVAL is retried exactly up to the bound and the last error returns.
func TestTryAcquireRootLock_DarwinEINVALExhaustsAttempts(t *testing.T) {
	paths := newRootLockRetryPaths(t)
	attempts := 0
	open := func(_, _ string) (*os.File, error) {
		attempts++
		return nil, &os.PathError{
			Op:   "open",
			Path: fmt.Sprintf("attempt-%d", attempts),
			Err:  syscall.EINVAL,
		}
	}

	lock, retry, err := tryAcquireRootLockWith(paths, open, "darwin")
	if lock != nil {
		_ = lock.Release()
		t.Fatal("tryAcquireRootLockWith() returned a lock after persistent EINVAL")
	}
	if retry {
		t.Fatal("tryAcquireRootLockWith() asked for a path retry after persistent EINVAL")
	}
	if !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("tryAcquireRootLockWith() error = %v, want EINVAL", err)
	}
	if attempts != maxRootLockOpenAttempts {
		t.Errorf("open attempts = %d, want %d", attempts, maxRootLockOpenAttempts)
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("tryAcquireRootLockWith() error = %v, want *os.PathError", err)
	}
	wantLast := fmt.Sprintf("attempt-%d", maxRootLockOpenAttempts)
	if pathErr.Path != wantLast {
		t.Errorf("returned error is from %q, want the last attempt %q", pathErr.Path, wantLast)
	}
}

// TestTryAcquireRootLock_NonDarwinEINVALNotRetried verifies EINVAL remains
// terminal on platforms where the APFS race does not apply.
func TestTryAcquireRootLock_NonDarwinEINVALNotRetried(t *testing.T) {
	paths := newRootLockRetryPaths(t)
	attempts := 0
	open := func(_, path string) (*os.File, error) {
		attempts++
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EINVAL}
	}

	lock, retry, err := tryAcquireRootLockWith(paths, open, "linux")
	if lock != nil {
		_ = lock.Release()
		t.Fatal("tryAcquireRootLockWith() returned a lock for non-Darwin EINVAL")
	}
	if retry {
		t.Fatal("tryAcquireRootLockWith() retried non-Darwin EINVAL")
	}
	if !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("tryAcquireRootLockWith() error = %v, want EINVAL", err)
	}
	if attempts != 1 {
		t.Errorf("open attempts = %d, want 1", attempts)
	}
}

// TestRootLock_ReleaseKeepsNonEmptyState verifies release never deletes state
// that does not belong to the lock (the journal shares .scbake).
func TestRootLock_ReleaseKeepsNonEmptyState(t *testing.T) {
	root := t.TempDir()
	lock := acquireForTest(t, root)

	stateDir := filepath.Join(root, fileutil.InternalDir)
	keep := filepath.Join(stateDir, "keep.txt")
	if err := os.WriteFile(keep, []byte("journal state"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	assertNotExist(t, filepath.Join(stateDir, fileutil.LockFileName))
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("Release removed unrelated state %s: %v", keep, err)
	}
	if _, err := os.Stat(stateDir); err != nil {
		t.Errorf("Release removed non-empty state dir %s: %v", stateDir, err)
	}
}

// TestAcquireRootLock_RejectsSymlinkEscape verifies a symlinked state directory
// or lock leaf cannot redirect the lock outside the project root.
//
//nolint:cyclop // Three distinct symlink escape scenarios in one test.
func TestAcquireRootLock_RejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}

	t.Run("state directory escape", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(root, fileutil.InternalDir)); err != nil {
			t.Fatal(err)
		}

		if lock, err := AcquireRootLock(root); err == nil {
			_ = lock.Release()
			t.Fatal("AcquireRootLock accepted a symlinked state directory")
		}
		assertNotExist(t, filepath.Join(outside, fileutil.LockFileName))
	})

	t.Run("lock leaf escape", func(t *testing.T) {
		root := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside-lock")
		if err := os.WriteFile(outside, []byte("outside"), fileutil.PrivateFilePerms); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(root, fileutil.InternalDir)
		if err := os.MkdirAll(stateDir, testStateDirPerm); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(stateDir, fileutil.LockFileName)); err != nil {
			t.Fatal(err)
		}

		if lock, err := AcquireRootLock(root); err == nil {
			_ = lock.Release()
			t.Fatal("AcquireRootLock accepted an escaping lock symlink")
		}
		content, err := os.ReadFile(outside) //nolint:gosec // test-controlled path
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != "outside" {
			t.Errorf("outside lock file content = %q, want it untouched", content)
		}
	})

	t.Run("lock leaf symlink inside root", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "inside-lock")
		if err := os.WriteFile(target, []byte("inside"), fileutil.PrivateFilePerms); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(root, fileutil.InternalDir)
		if err := os.MkdirAll(stateDir, testStateDirPerm); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(stateDir, fileutil.LockFileName)); err != nil {
			t.Fatal(err)
		}

		if lock, err := AcquireRootLock(root); err == nil {
			_ = lock.Release()
			t.Fatal("AcquireRootLock followed a symlinked lock leaf")
		}
	})
}

// TestAcquireRootLock_RevalidatesReplacedPath covers the unlink/revalidation
// primitive used to close the remove-on-release race: a handle whose path was
// replaced is not considered valid and Release must not delete the replacement.
//
// The old name is freed with a rename rather than DeleteFile. Windows allows a
// rename while a share-delete handle is open, but DeleteFile would leave the
// path delete-pending and reject the replacement create with access-denied.
func TestAcquireRootLock_RevalidatesReplacedPath(t *testing.T) {
	root := t.TempDir()
	lock := acquireForTest(t, root)
	defer func() { _ = lock.Release() }()

	if !lockPathMatches(lock.file, lock.path) {
		t.Fatal("freshly acquired lock does not match its path")
	}

	oldPath := lock.path + ".old"
	if err := os.Rename(lock.path, oldPath); err != nil {
		t.Fatalf("freeing the old lock name: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(oldPath) })
	replacement := []byte("replacement-lock")
	if err := os.WriteFile(lock.path, replacement, fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("creating the replacement lock: %v", err)
	}
	if lockPathMatches(lock.file, lock.path) {
		t.Fatal("a replaced lock path still matched the old handle")
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	content, err := os.ReadFile(lock.path)
	if err != nil {
		t.Fatalf("Release removed the replacement lock file: %v", err)
	}
	if string(content) != string(replacement) {
		t.Errorf("replacement lock content = %q, want %q", content, replacement)
	}

	// The replacement is a real file with no holder, so a new acquire succeeds
	// and release cleans it up normally.
	next := acquireForTest(t, root)
	if err := next.Release(); err != nil {
		t.Fatalf("Release() of replacement failed: %v", err)
	}
	assertNotExist(t, lock.path)
}

// TestAcquireRootLock_SymlinkedRootContends verifies canonicalization: a
// symlinked spelling of the same root contends with the real path.
func TestAcquireRootLock_SymlinkedRootContends(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}

	realRoot := t.TempDir()
	link := filepath.Join(t.TempDir(), "project-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Fatal(err)
	}

	lock := acquireForTest(t, realRoot)
	defer func() { _ = lock.Release() }()

	alias, err := AcquireRootLock(link)
	if !errors.Is(err, ErrBusy) {
		if alias != nil {
			_ = alias.Release()
		}
		t.Fatalf("AcquireRootLock through symlink error = %v, want ErrBusy", err)
	}
}

// TestRootLockHelperProcess is the child half of the crash-release test. It is
// a no-op unless the parent starts the test binary in helper mode.
func TestRootLockHelperProcess(t *testing.T) {
	root, err := os.Getwd()
	if err != nil || os.Getenv("SCBAKE_LOCK_HELPER") != "1" {
		t.Skip("helper process only")
	}

	lock, err := AcquireRootLock(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper acquire failed: %v\n", err)
		os.Exit(2)
	}
	if err := os.WriteFile(filepath.Join(root, lockHelperReadyName), []byte("ready"), fileutil.PrivateFilePerms); err != nil {
		_ = lock.Release()
		fmt.Fprintf(os.Stderr, "helper ready marker failed: %v\n", err)
		os.Exit(2)
	}

	// Wait to be killed. Sleep keeps a timer registered so the runtime does not
	// report a deadlock while the parent holds the process open.
	for {
		time.Sleep(time.Hour)
	}
}

// TestAcquireRootLock_ReleasesAfterKill verifies the kernel releases an
// advisory lock when the holder is SIGKILLed, so the next run is not blocked by
// a stale lock file.
//
//nolint:cyclop // Process start, busy check, kill, and bounded reacquire.
func TestAcquireRootLock_ReleasesAfterKill(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("POSIX SIGKILL is not available on Windows")
	}

	root := t.TempDir()
	ready := filepath.Join(root, lockHelperReadyName)

	//nolint:gosec // Re-exec the current test binary as a lock helper.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRootLockHelperProcess$", "--")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "SCBAKE_LOCK_HELPER=1")
	var output strings.Builder
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting lock helper: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	waitForFile(t, ready, lockHelperWait)

	if other, err := AcquireRootLock(root); !errors.Is(err, ErrBusy) {
		if other != nil {
			_ = other.Release()
		}
		t.Fatalf("AcquireRootLock while helper holds it = %v, want ErrBusy", err)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("killing lock helper: %v", err)
	}
	_ = cmd.Wait()

	deadline := time.Now().Add(lockHelperWait)
	for {
		lock, err := AcquireRootLock(root)
		if err == nil {
			if releaseErr := lock.Release(); releaseErr != nil {
				t.Fatalf("Release after crash failed: %v", releaseErr)
			}
			return
		}
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("AcquireRootLock after kill = %v, want success or ErrBusy", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock was not released within %s after SIGKILL; output: %s", lockHelperWait, output.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRecoverCleanDoesNotCreateState verifies a clean recover returns without
// acquiring the lock or creating .scbake, for both normal and discard modes.
func TestRecoverCleanDoesNotCreateState(t *testing.T) {
	for _, discard := range []bool{false, true} {
		t.Run(fmt.Sprintf("discard=%t", discard), func(t *testing.T) {
			root := t.TempDir()
			recovered, err := RecoverContext(context.Background(), root, discard, false)
			if err != nil {
				t.Fatalf("clean recover failed: %v", err)
			}
			if recovered != 0 {
				t.Errorf("clean recover handled %d transactions, want 0", recovered)
			}
			assertNotExist(t, filepath.Join(root, fileutil.InternalDir))
		})
	}
}

// TestRecoverBusyDoesNotMutate verifies recover and recover --discard take the
// root lock when transaction state exists and fail busy before touching it.
//
//nolint:cyclop // Covers both recovery modes plus the post-release retry.
func TestRecoverBusyDoesNotMutate(t *testing.T) {
	root := t.TempDir()
	tx, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(root, "created.txt")
	if err := tx.TrackWrite(created, []byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("partial"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	markJournalOwnerDead(t, tx.tempDir, 1<<30)

	lock := acquireForTest(t, root)

	if _, err := RecoverContext(context.Background(), root, false, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("RecoverContext while locked error = %v, want ErrBusy", err)
	}
	if _, err := RecoverContext(context.Background(), root, true, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("RecoverContext(discard) while locked error = %v, want ErrBusy", err)
	}
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("busy recovery removed the created path: %v", err)
	}
	if _, err := os.Stat(tx.tempDir); err != nil {
		t.Fatalf("busy recovery removed the journal: %v", err)
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	recovered, err := RecoverContext(context.Background(), root, false, false)
	if err != nil {
		t.Fatalf("RecoverContext after release failed: %v", err)
	}
	if recovered != 1 {
		t.Errorf("RecoverContext handled %d transactions, want 1", recovered)
	}
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Errorf("recovery left created path %s (err=%v)", created, err)
	}
	assertNotExist(t, filepath.Join(root, fileutil.InternalDir))

	// The lock must be free after recovery.
	probe := acquireForTest(t, root)
	if err := probe.Release(); err != nil {
		t.Fatalf("Release() of post-recovery probe failed: %v", err)
	}
}

// TestRecoverInterruptedNewRemovesRootWhileLocked verifies root removal is
// serialized and leaves no lock or staging residue.
//
//nolint:cyclop // Busy refusal, release, recovery, and staging assertions.
func TestRecoverInterruptedNewRemovesRootWhileLocked(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "demo")
	if err := os.Mkdir(root, fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}

	tx, err := NewWithOptions(root, Options{RemoveRootOnRecovery: true})
	if err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(root, "partial.txt")
	if err := tx.TrackWrite(created, []byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("partial"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	markJournalOwnerDead(t, tx.tempDir, 1<<30)

	lock := acquireForTest(t, root)
	if _, err := RecoverContext(context.Background(), root, false, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("RecoverContext while locked error = %v, want ErrBusy", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("busy recovery removed the bootstrap root: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}

	recovered, err := RecoverContext(context.Background(), root, false, true)
	if err != nil {
		t.Fatalf("RecoverContext failed: %v", err)
	}
	if recovered != 1 {
		t.Errorf("RecoverContext handled %d transactions, want 1", recovered)
	}
	assertNotExist(t, root)

	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".scbake-remove-") {
			t.Errorf("recovery left staging directory %s", entry.Name())
		}
	}
}

// TestRemoveBootstrappedRootReleasesBeforeRename verifies the release callback
// runs before renameRootForRemoval: Windows cannot rename a directory while the
// lock handle is open. Staging is created empty first and deleted after the
// rename.
//
//nolint:cyclop // Sets up a root, asserts ordering through the rename seam, then checks cleanup.
func TestRemoveBootstrappedRootReleasesBeforeRename(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "demo")
	if err := os.Mkdir(root, fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "partial.txt"), []byte("partial"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}

	originalRename := renameRootForRemoval
	t.Cleanup(func() { renameRootForRemoval = originalRename })

	released := false
	renamed := false
	renameRootForRemoval = func(oldPath, newPath string) error {
		renamed = true
		if !released {
			t.Error("renameRootForRemoval ran before the lock was released")
		}
		if _, statErr := os.Stat(root); statErr != nil {
			t.Errorf("original root is missing at rename time: %v", statErr)
		}
		return originalRename(oldPath, newPath)
	}

	err := removeBootstrappedRoot(context.Background(), root, func() error {
		released = true
		if renamed {
			t.Error("release ran after renameRootForRemoval")
		}
		if _, statErr := os.Stat(root); statErr != nil {
			t.Errorf("original root is missing at release time: %v", statErr)
		}
		entries, readErr := os.ReadDir(parent)
		if readErr != nil {
			return readErr
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".scbake-remove-") {
				continue
			}
			staged, readErr := os.ReadDir(filepath.Join(parent, entry.Name()))
			if readErr != nil {
				return readErr
			}
			if len(staged) != 0 {
				t.Errorf("root was moved into staging before release: %v", staged)
			}
			return nil
		}
		return errors.New("staging directory was missing at release")
	})
	if err != nil {
		t.Fatalf("removeBootstrappedRoot failed: %v", err)
	}
	if !released {
		t.Fatal("removeBootstrappedRoot did not call release")
	}
	if !renamed {
		t.Fatal("removeBootstrappedRoot did not call renameRootForRemoval")
	}
	assertNotExist(t, root)

	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".scbake-remove-") {
			t.Errorf("removeBootstrappedRoot left staging directory %s", entry.Name())
		}
	}
}

// TestAcquireRootLock_ErrorsEscapeControlPaths forces a lock-directory failure
// on a project path containing a bidi control and requires the displayed error
// to escape it, including text from the wrapped *os.PathError.
func TestAcquireRootLock_ErrorsEscapeControlPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions are required")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "proj\u202eevil")
	if err := os.Mkdir(root, 0o750); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	if err := os.Chmod(root, 0o500); err != nil { //nolint:gosec // deliberately remove write permission
		t.Fatalf("chmod root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o750) }) //nolint:gosec // restore test directory permissions

	_, err := AcquireRootLock(root, false)
	if err == nil {
		t.Fatal("AcquireRootLock succeeded on a read-only project root")
	}
	if strings.ContainsRune(err.Error(), '\u202e') {
		t.Errorf("lock error leaked a raw bidi control: %q", err.Error())
	}
	if !strings.Contains(err.Error(), `\u202e`) {
		t.Errorf("lock error did not contain the escaped path: %q", err.Error())
	}
}

// TestRecoverInterruptedNewRefusesRootRemovalWithoutForce verifies that the
// package-level recovery path keeps the project root and its transaction when
// forceRootRemoval is false, and that the refusal names --force.
func TestRecoverInterruptedNewRefusesRootRemovalWithoutForce(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(root, fileutil.DirPerms); err != nil {
		t.Fatal(err)
	}

	tx, err := NewWithOptions(root, Options{RemoveRootOnRecovery: true})
	if err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(root, "partial.txt")
	if err := tx.TrackWrite(created, []byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("partial"), fileutil.PrivateFilePerms); err != nil {
		t.Fatal(err)
	}
	markJournalOwnerDead(t, tx.tempDir, 1<<30)

	recovered, err := Recover(root, false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("Recover without force error = %v, want refusal that names --force", err)
	}
	if recovered != 0 {
		t.Errorf("Recover without force handled %d transactions, want 0", recovered)
	}
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("refused recovery removed the partial file: %v", err)
	}
	if _, err := os.Stat(tx.tempDir); err != nil {
		t.Fatalf("refused recovery removed the transaction directory: %v", err)
	}
}
