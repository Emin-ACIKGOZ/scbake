package tasks

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

func TestAppendFileTask_Execute(t *testing.T) {
	tmpDir := t.TempDir()

	tests := []struct {
		name     string
		filePath string
		initial  string
		append   string
		want     string
	}{
		{
			"New File",
			"new.txt",
			"",
			"hello world",
			"hello world",
		},
		{
			"Existing File - Append",
			"existing.txt",
			"line 1",
			"line 2",
			"line 1\nline 2",
		},
		{
			"Existing File - Idempotent",
			"idempotent.txt",
			"already there",
			"already there",
			"already there",
		},
		{
			"Existing File - Ends with newline",
			"newline.txt",
			"line 1\n",
			"line 2",
			"line 1\nline 2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(tmpDir, tt.filePath)
			if tt.initial != "" {
				//nolint:gosec // Testing with specific permissions
				_ = os.WriteFile(path, []byte(tt.initial), 0644)
			}

			task := &AppendFileTask{
				FilePath: tt.filePath,
				Content:  tt.append,
				Desc:     "Append test",
				TaskPrio: 100,
			}

			tc := types.TaskContext{
				TargetPath: tmpDir,
				DryRun:     false,
			}

			if err := task.Execute(tc); err != nil {
				t.Fatalf("Execute() failed: %v", err)
			}

			//nolint:gosec // Testing with specific permissions
			got, _ := os.ReadFile(path)
			if string(got) != tt.want {
				t.Errorf("Content mismatch. Want %q, Got %q", tt.want, string(got))
			}
		})
	}
}

func TestAppendFileTask_DryRun(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "dryrun.txt")

	task := &AppendFileTask{
		FilePath: "dryrun.txt",
		Content:  "should not appear",
		Desc:     "Dry run test",
		TaskPrio: 100,
	}

	tc := types.TaskContext{
		TargetPath: tmpDir,
		DryRun:     true,
	}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() with dry-run failed: %v", err)
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("Dry-run should not create the file")
	}
}

func TestAppendFileTask_DryRunExistingFile(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "dryrun-existing.txt")
	//nolint:gosec // Test file
	_ = os.WriteFile(path, []byte("initial"), 0644)

	task := &AppendFileTask{
		FilePath: "dryrun-existing.txt",
		Content:  "should not appear",
		Desc:     "Dry run existing",
		TaskPrio: 100,
	}

	tc := types.TaskContext{
		TargetPath: tmpDir,
		DryRun:     true,
	}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() with dry-run failed: %v", err)
	}

	//nolint:gosec // Test file
	got, _ := os.ReadFile(path)
	if string(got) != "initial" {
		t.Errorf("Dry-run should not modify existing file. Got %q", string(got))
	}
}

func TestAppendFileTask_EmptyContent(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "empty.txt")

	task := &AppendFileTask{
		FilePath: "empty.txt",
		Content:  "",
		Desc:     "Empty content",
		TaskPrio: 100,
	}

	tc := types.TaskContext{
		TargetPath: tmpDir,
		DryRun:     false,
	}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() with empty content failed: %v", err)
	}

	//nolint:gosec // Test file
	got, _ := os.ReadFile(path)
	if string(got) != "" {
		t.Errorf("Expected empty file, got %q", string(got))
	}
}

func TestAppendFileTask_MultipleAppends(t *testing.T) {
	tmpDir := t.TempDir()

	task1 := &AppendFileTask{FilePath: "multi.txt", Content: "first", Desc: "first", TaskPrio: 100}
	task2 := &AppendFileTask{FilePath: "multi.txt", Content: "second", Desc: "second", TaskPrio: 101}

	tc := types.TaskContext{TargetPath: tmpDir, DryRun: false}

	if err := task1.Execute(tc); err != nil {
		t.Fatalf("First append failed: %v", err)
	}
	if err := task2.Execute(tc); err != nil {
		t.Fatalf("Second append failed: %v", err)
	}

	path := filepath.Join(tmpDir, "multi.txt")
	//nolint:gosec // Test file
	got, _ := os.ReadFile(path)
	if string(got) != "first\nsecond" {
		t.Errorf("Multiple appends produced wrong content %q", string(got))
	}
}

func TestAppendFileTask_TransactionRollback(t *testing.T) {
	rootDir := t.TempDir()
	tx, err := transaction.New(rootDir)
	if err != nil {
		t.Fatalf("Failed to create transaction: %v", err)
	}

	task := &AppendFileTask{
		FilePath: "tracked.txt",
		Content:  "tracked content",
		Desc:     "Transaction test",
		TaskPrio: 100,
	}

	tc := types.TaskContext{
		TargetPath: rootDir,
		Tx:         tx,
		DryRun:     false,
	}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}

	path := filepath.Join(rootDir, "tracked.txt")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatal("File should exist before rollback")
	}

	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("File should be removed after rollback")
	}
}

// TestAppendFileTask_SecondAppendUpdatesCreatedHash verifies that a second
// append to a file this transaction created replaces the stale first-write hash
// with the full post-append bytes, so rollback removes the file instead of
// leaving conservative residue.
func TestAppendFileTask_SecondAppendUpdatesCreatedHash(t *testing.T) {
	rootDir := t.TempDir()
	tx, err := transaction.New(rootDir)
	if err != nil {
		t.Fatalf("Failed to create transaction: %v", err)
	}

	tc := types.TaskContext{TargetPath: rootDir, Tx: tx}
	first := &AppendFileTask{FilePath: "multi.txt", Content: "first\n", Desc: "first", TaskPrio: 100}
	second := &AppendFileTask{FilePath: "multi.txt", Content: "second\n", Desc: "second", TaskPrio: 101}

	if err := first.Execute(tc); err != nil {
		t.Fatalf("First append failed: %v", err)
	}
	if err := second.Execute(tc); err != nil {
		t.Fatalf("Second append failed: %v", err)
	}

	path := filepath.Join(rootDir, "multi.txt")
	if got, err := fileutil.SafeReadFile(rootDir, "multi.txt"); err != nil {
		t.Fatalf("read before rollback: %v", err)
	} else if string(got) != "first\nsecond\n" {
		t.Fatalf("content before rollback = %q, want %q", got, "first\nsecond\n")
	}

	var rollbackErr error
	stderr := captureStderr(t, func() { rollbackErr = tx.Rollback() })
	if rollbackErr != nil {
		t.Fatalf("Rollback failed: %v", rollbackErr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("rollback kept the appended created file as residue: %v", err)
	}
	if strings.Contains(stderr, "Keeping created path") {
		t.Errorf("rollback warned about conservative residue: %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(rootDir, fileutil.InternalDir)); !os.IsNotExist(err) {
		t.Errorf("rollback left transaction state: %v", err)
	}
}

// TestAppendFileTask_ExternalRewriteBeforeAppendIsKept verifies that an append
// after a non-scbake writer replaced a transaction-created file must not
// re-authorize deletion of the external bytes. The append still happens, but
// rollback keeps the external-plus-appended content with a warning.
func TestAppendFileTask_ExternalRewriteBeforeAppendIsKept(t *testing.T) { //nolint:cyclop // setup plus external-rewrite, append, warning, and residue assertions
	rootDir := t.TempDir()
	tx, err := transaction.New(rootDir)
	if err != nil {
		t.Fatalf("Failed to create transaction: %v", err)
	}

	tc := types.TaskContext{TargetPath: rootDir, Tx: tx}
	create := &AppendFileTask{FilePath: "external.txt", Content: "transaction\n", Desc: "create", TaskPrio: 100}
	appendTask := &AppendFileTask{FilePath: "external.txt", Content: "appended\n", Desc: "append", TaskPrio: 101}

	if err := create.Execute(tc); err != nil {
		t.Fatalf("Create append failed: %v", err)
	}

	path := filepath.Join(rootDir, "external.txt")
	const external = "external content that must survive\n"
	if err := os.WriteFile(path, []byte(external), fileutil.FilePerms); err != nil {
		t.Fatal(err)
	}

	if err := appendTask.Execute(tc); err != nil {
		t.Fatalf("Append after external rewrite failed: %v", err)
	}

	const want = external + "appended\n"
	if got, err := fileutil.SafeReadFile(rootDir, "external.txt"); err != nil {
		t.Fatalf("read before rollback: %v", err)
	} else if string(got) != want {
		t.Fatalf("content before rollback = %q, want %q", got, want)
	}

	var rollbackErr error
	stderr := captureStderr(t, func() { rollbackErr = tx.Rollback() })
	if rollbackErr != nil {
		t.Fatalf("Rollback treated kept external content as an error: %v", rollbackErr)
	}
	if got, err := fileutil.SafeReadFile(rootDir, "external.txt"); err != nil {
		t.Fatalf("rollback removed the external rewrite: %v", err)
	} else if string(got) != want {
		t.Errorf("kept content = %q, want %q", got, want)
	}
	if !strings.Contains(stderr, "content changed since this transaction wrote it") {
		t.Errorf("rollback stderr = %q, want a content-change warning", stderr)
	}
	if _, err := os.Stat(filepath.Join(rootDir, fileutil.InternalDir)); !os.IsNotExist(err) {
		t.Errorf("rollback left transaction state: %v", err)
	}
}

func TestAppendFileTask_Metadata(t *testing.T) {
	task := &AppendFileTask{
		FilePath: "test.txt",
		Content:  "content",
		Desc:     "test desc",
		TaskPrio: 150,
	}

	if task.Description() != "test desc" {
		t.Errorf("Description() mismatch")
	}
	if task.Priority() != 150 {
		t.Errorf("Priority() mismatch")
	}
}

// TestAppendFileTask_SubstringIsNotIdempotent guards against the substring-based
// idempotency bug: content that only appears as a substring of unrelated text
// must still be appended, and a second run must be a no-op.
func TestAppendFileTask_SubstringIsNotIdempotent(t *testing.T) {
	tmpDir := t.TempDir()

	// The task content ("content") appears inside "some-extra-content" but never
	// as its own standalone block.
	initial := "some-extra-content"
	//nolint:gosec // Test file
	if err := os.WriteFile(filepath.Join(tmpDir, "substring.txt"), []byte(initial), 0644); err != nil {
		t.Fatalf("seeding file: %v", err)
	}

	task := &AppendFileTask{
		FilePath: "substring.txt",
		Content:  "content",
		Desc:     "substring regression",
		TaskPrio: 100,
	}
	tc := types.TaskContext{TargetPath: tmpDir, DryRun: false}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}

	want := "some-extra-content\ncontent"
	got, err := fileutil.SafeReadFile(tmpDir, "substring.txt")
	if err != nil {
		t.Fatalf("SafeReadFile() failed: %v", err)
	}
	if string(got) != want {
		t.Fatalf("content was silently skipped. Want %q, got %q", want, string(got))
	}

	// Second execution must not append a duplicate.
	if err := task.Execute(tc); err != nil {
		t.Fatalf("second Execute() failed: %v", err)
	}
	got2, err := fileutil.SafeReadFile(tmpDir, "substring.txt")
	if err != nil {
		t.Fatalf("SafeReadFile() after second run failed: %v", err)
	}
	if string(got2) != want {
		t.Errorf("second execution was not idempotent. Want %q, got %q", want, string(got2))
	}
}

// TestAppendFileTask_StandaloneBlockIdempotent verifies that a block already
// present as its own line is not appended again.
func TestAppendFileTask_StandaloneBlockIdempotent(t *testing.T) {
	tmpDir := t.TempDir()

	initial := "line 1\ncontent\nline 3"
	//nolint:gosec // Test file
	if err := os.WriteFile(filepath.Join(tmpDir, "block.txt"), []byte(initial), 0644); err != nil {
		t.Fatalf("seeding file: %v", err)
	}

	task := &AppendFileTask{
		FilePath: "block.txt",
		Content:  "content",
		Desc:     "standalone block",
		TaskPrio: 100,
	}
	tc := types.TaskContext{TargetPath: tmpDir, DryRun: false}

	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}

	got, err := fileutil.SafeReadFile(tmpDir, "block.txt")
	if err != nil {
		t.Fatalf("SafeReadFile() failed: %v", err)
	}
	if string(got) != initial {
		t.Errorf("standalone block was duplicated. Want %q, got %q", initial, string(got))
	}
}

// TestAppendFileTask_Multiline covers multi-line content that is not present as
// a standalone block: either only its first line matches, or it matches as a
// substring that spans unrelated line boundaries.
func TestAppendFileTask_Multiline(t *testing.T) {
	tests := []struct {
		name    string
		initial string
		content string
		want    string
	}{
		{
			// Only the first line of the multi-line content already exists.
			name:    "prefix line only",
			initial: "alpha",
			content: "alpha\nbeta",
			want:    "alpha\nalpha\nbeta",
		},
		{
			// The content appears as a raw substring across unrelated lines,
			// but is not aligned to its own block.
			name:    "substring spanning line boundary",
			initial: "xalpha\nbeta y",
			content: "alpha\nbeta",
			want:    "xalpha\nbeta y\nalpha\nbeta",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			//nolint:gosec // Test file
			if err := os.WriteFile(filepath.Join(tmpDir, "multiline.txt"), []byte(tt.initial), 0644); err != nil {
				t.Fatalf("seeding file: %v", err)
			}

			task := &AppendFileTask{
				FilePath: "multiline.txt",
				Content:  tt.content,
				Desc:     "multiline",
				TaskPrio: 100,
			}
			tc := types.TaskContext{TargetPath: tmpDir, DryRun: false}

			if err := task.Execute(tc); err != nil {
				t.Fatalf("Execute() failed: %v", err)
			}

			got, err := fileutil.SafeReadFile(tmpDir, "multiline.txt")
			if err != nil {
				t.Fatalf("SafeReadFile() failed: %v", err)
			}
			if string(got) != tt.want {
				t.Fatalf("multi-line content was incorrectly skipped. Want %q, got %q", tt.want, string(got))
			}

			// Second execution must be a no-op.
			if err := task.Execute(tc); err != nil {
				t.Fatalf("second Execute() failed: %v", err)
			}
			got2, err := fileutil.SafeReadFile(tmpDir, "multiline.txt")
			if err != nil {
				t.Fatalf("SafeReadFile() after second run failed: %v", err)
			}
			if string(got2) != tt.want {
				t.Errorf("second execution was not idempotent. Want %q, got %q", tt.want, string(got2))
			}
		})
	}
}

func TestAppendFileTask_PathTraversalRejected(t *testing.T) {
	tmpDir := t.TempDir()
	traversalPayloads := []string{
		"../secret.txt",
		"../../etc/passwd",
		"/etc/passwd",
		"sub/../../secret.txt",
	}

	for _, payload := range traversalPayloads {
		t.Run(payload, func(t *testing.T) {
			task := &AppendFileTask{
				FilePath: payload,
				Content:  "unauthorized content",
				Desc:     "Path traversal append safety test",
				TaskPrio: 100,
			}

			tc := types.TaskContext{
				TargetPath: tmpDir,
				DryRun:     true, // DryRun ensures zero filesystem modification
			}

			err := task.Execute(tc)
			if err == nil {
				t.Errorf("Path traversal contract violation: AppendFileTask unexpectedly accepted traversal payload %q", payload)
			}
		})
	}
}

// TestAppendFileTaskExistingNoOpHasNoTransactionResidue pins the no-op append
// reorder: content already present creates no journal, backup, temp directory,
// or write and keeps the target bytes and mtime unchanged.
func TestAppendFileTaskExistingNoOpHasNoTransactionResidue(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		content  string
	}{
		{name: "standalone block", existing: "line 1\nblock\n", content: "block"},
		{name: "multiline", existing: "line 1\nalpha\nbeta\n", content: "alpha\nbeta"},
		{name: "whitespace content", existing: "keep\n", content: "  "},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "noop.txt")
			if err := os.WriteFile(path, []byte(tt.existing), fileutil.FilePerms); err != nil {
				t.Fatal(err)
			}
			freezeAcceptedFile(t, path)

			tx, err := transaction.New(root)
			if err != nil {
				t.Fatalf("transaction.New: %v", err)
			}
			task := &AppendFileTask{FilePath: "noop.txt", Content: tt.content, Desc: "noop", TaskPrio: 100}
			tc := types.TaskContext{Ctx: t.Context(), TargetPath: root, Tx: tx}
			if err := task.Execute(tc); err != nil {
				t.Fatalf("Execute no-op append: %v", err)
			}

			assertAcceptedFileFrozen(t, path)
			got, err := os.ReadFile(path) //nolint:gosec // test temp path
			if err != nil {
				t.Fatalf("read target: %v", err)
			}
			if string(got) != tt.existing {
				t.Fatalf("target bytes = %q, want %q", got, tt.existing)
			}
			if _, err := os.Stat(filepath.Join(root, fileutil.InternalDir, fileutil.TmpDir)); !os.IsNotExist(err) {
				t.Fatalf("no-op append left transaction temp residue: %v", err)
			}
			if err := transaction.CheckPending(root); err != nil {
				t.Fatalf("no-op append left pending transaction: %v", err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatalf("commit no-op transaction: %v", err)
			}
		})
	}
}

// TestAppendFileTaskMissingWritesSingleHashCreateRecord pins the single
// hash-bearing create record written before the missing file is created, and
// rollback removal of the created file.
func TestAppendFileTaskMissingWritesSingleHashCreateRecord(t *testing.T) { //nolint:cyclop // journal parsing and rollback assertions
	root := t.TempDir()
	tx, err := transaction.New(root)
	if err != nil {
		t.Fatalf("transaction.New: %v", err)
	}
	const content = "fresh\n"
	task := &AppendFileTask{FilePath: "fresh.txt", Content: content, Desc: "create", TaskPrio: 100}
	tc := types.TaskContext{Ctx: t.Context(), TargetPath: root, Tx: tx}
	if err := task.Execute(tc); err != nil {
		t.Fatalf("Execute missing append: %v", err)
	}

	if got, err := os.ReadFile(filepath.Join(root, "fresh.txt")); err != nil { //nolint:gosec // test temp path
		t.Fatalf("read created target: %v", err)
	} else if string(got) != content {
		t.Fatalf("created bytes = %q, want %q", got, content)
	}

	pending, err := transaction.ListPending(root)
	if err != nil {
		t.Fatalf("ListPending: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("ListPending returned %d transactions, want 1", len(pending))
	}
	journal, err := os.ReadFile(filepath.Join(pending[0].Dir, "journal.jsonl"))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	type journalEntry struct {
		Op   string `json:"op"`
		Path string `json:"path"`
		Hash string `json:"hash"`
	}
	var records []journalEntry
	for _, line := range strings.Split(strings.TrimSpace(string(journal)), "\n") {
		if line == "" {
			continue
		}
		var rec journalEntry
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("parse journal line %q: %v", line, err)
		}
		if rec.Op != "" {
			records = append(records, rec)
		}
	}
	if len(records) != 1 {
		t.Fatalf("journal entries = %+v, want exactly one create record", records)
	}
	if records[0].Op != "create" || records[0].Path != "fresh.txt" || records[0].Hash != rawSHA256([]byte(content)) {
		t.Fatalf("journal entry = %+v, want create fresh.txt with raw hash %s", records[0], rawSHA256([]byte(content)))
	}

	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "fresh.txt")); !os.IsNotExist(err) {
		t.Fatalf("rollback kept created file: %v", err)
	}
}

// TestAppendFileTaskNoOpSafetyDeltas pins the approved fail-closed error and
// residue deltas for existing no-op targets, plus read-only success, without
// creating a backup, journal, temp directory, or target mutation.
func TestAppendFileTaskNoOpSafetyDeltas(t *testing.T) { //nolint:cyclop // platform safety matrix
	runNoOp := func(t *testing.T, root, rel, content string) error {
		t.Helper()
		tx, err := transaction.New(root)
		if err != nil {
			t.Fatalf("transaction.New: %v", err)
		}
		task := &AppendFileTask{FilePath: rel, Content: content, Desc: "safety no-op", TaskPrio: 100}
		tc := types.TaskContext{Ctx: t.Context(), TargetPath: root, Tx: tx}
		execErr := task.Execute(tc)
		if _, err := os.Stat(filepath.Join(root, fileutil.InternalDir, fileutil.TmpDir)); !os.IsNotExist(err) {
			t.Fatalf("rejected or no-op append left transaction temp residue: %v", err)
		}
		if err := transaction.CheckPending(root); err != nil {
			t.Fatalf("rejected or no-op append left pending transaction: %v", err)
		}
		if execErr == nil {
			if err := tx.Commit(); err != nil {
				t.Fatalf("commit no-op transaction: %v", err)
			}
		}
		return execErr
	}

	t.Run("hardlink no-op fails closed", func(t *testing.T) {
		if runtime.GOOS == osWindows {
			t.Skip("hard-link counting not supported uniformly on Windows")
		}
		root := t.TempDir()
		outside := t.TempDir()
		const content = "block\n"
		victim := filepath.Join(outside, "victim.txt")
		if err := os.WriteFile(victim, []byte(content), fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(victim, filepath.Join(root, "hard.txt")); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		err := runNoOp(t, root, "hard.txt", "block")
		if err == nil {
			t.Fatal("hard-linked no-op target succeeded, want refusal")
		}
		if !strings.Contains(err.Error(), "failed to track file hard.txt") ||
			!strings.Contains(err.Error(), "file has 2 hard links") {
			t.Fatalf("hardlink error = %q, want ValidateWriteTarget hardlink refusal", err)
		}
		if got, readErr := os.ReadFile(victim); readErr != nil { //nolint:gosec // test temp path
			t.Fatalf("read hardlink victim: %v", readErr)
		} else if string(got) != content {
			t.Fatalf("hardlink victim changed: %q", got)
		}
	})

	t.Run("symlink no-op fails at read", func(t *testing.T) {
		requireSymlinks(t)
		root := t.TempDir()
		const content = "block\n"
		target := filepath.Join(root, "real.txt")
		if err := os.WriteFile(target, []byte(content), fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, "sym.txt")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		err := runNoOp(t, root, "sym.txt", "block")
		if err == nil {
			t.Fatal("symlinked no-op target succeeded, want refusal")
		}
		if !strings.Contains(err.Error(), "failed to read file sym.txt") ||
			!strings.Contains(err.Error(), "too many levels of symbolic links") {
			t.Fatalf("symlink error = %q, want read no-follow refusal", err)
		}
		if got, readErr := os.ReadFile(target); readErr != nil { //nolint:gosec // test temp path
			t.Fatalf("read symlink target: %v", readErr)
		} else if string(got) != content {
			t.Fatalf("symlink target changed: %q", got)
		}
	})

	t.Run("fifo no-op fails at read", func(t *testing.T) {
		if runtime.GOOS == osWindows {
			t.Skip("FIFO creation requires Unix")
		}
		mkfifo, err := exec.LookPath("mkfifo")
		if err != nil {
			t.Skipf("mkfifo unavailable: %v", err)
		}
		root := t.TempDir()
		if err := exec.CommandContext(t.Context(), mkfifo, filepath.Join(root, "fifo.txt")).Run(); err != nil { //nolint:gosec // mkfifo resolved from PATH for the Unix FIFO fixture
			t.Skipf("cannot create FIFO: %v", err)
		}
		err = runNoOp(t, root, "fifo.txt", "block")
		if err == nil {
			t.Fatal("FIFO no-op target succeeded, want refusal")
		}
		if !strings.Contains(err.Error(), "failed to read file fifo.txt") ||
			!strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("FIFO error = %q, want read non-regular refusal", err)
		}
	})

	t.Run("unreadable no-op fails at read", func(t *testing.T) {
		if runtime.GOOS == osWindows {
			t.Skip("Unix permission semantics required")
		}
		root := t.TempDir()
		path := filepath.Join(root, "unreadable.txt")
		const content = "block\n"
		if err := os.WriteFile(path, []byte(content), fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, fileutil.FilePerms) })
		if _, err := os.ReadFile(path); err == nil { //nolint:gosec // test temp path
			t.Skip("permissions are not enforced for this user")
		}
		err := runNoOp(t, root, "unreadable.txt", "block")
		if err == nil {
			t.Fatal("unreadable no-op target succeeded, want refusal")
		}
		if !strings.Contains(err.Error(), "failed to read file unreadable.txt") ||
			!strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("unreadable error = %q, want read permission refusal", err)
		}
		if err := os.Chmod(path, fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
		if got, readErr := os.ReadFile(path); readErr != nil { //nolint:gosec // test temp path
			t.Fatalf("read target: %v", readErr)
		} else if string(got) != content {
			t.Fatalf("unreadable target changed: %q", got)
		}
	})

	t.Run("read-only regular no-op succeeds", func(t *testing.T) {
		if runtime.GOOS == osWindows {
			t.Skip("Unix permission semantics required")
		}
		root := t.TempDir()
		path := filepath.Join(root, "readonly.txt")
		const content = "block\n"
		if err := os.WriteFile(path, []byte(content), fileutil.FilePerms); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o444); err != nil { //nolint:gosec // read-only target fixture under test
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, fileutil.FilePerms) })
		if err := runNoOp(t, root, "readonly.txt", "block"); err != nil {
			t.Fatalf("read-only no-op failed: %v", err)
		}
		if got, err := os.ReadFile(path); err != nil { //nolint:gosec // test temp path
			t.Fatalf("read target: %v", err)
		} else if string(got) != content {
			t.Fatalf("read-only target changed: %q", got)
		}
	})
}
