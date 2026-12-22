// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package transaction

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"scbake/internal/proc"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
	"strings"
	"time"
)

const (
	// journalFileName is the on-disk record of every path a transaction has
	// touched. It is written and fsynced before the corresponding mutation so a
	// process killed after the write can be recovered on the next run.
	journalFileName = "journal.jsonl"

	// commitMarkerFileName is the commit point for journal version 2 and later.
	// The marker appears only through an atomic rename of a fully written and
	// fsynced commitMarkerTempName file, so it is either wholly present or
	// absent.
	commitMarkerFileName = "committed"
	commitMarkerTempName = "committed.tmp"

	// journalVersion is the format written for new journals. Version 2 moves
	// the commit point from an appended journal record to an atomically renamed
	// marker file.
	journalVersion = 2

	// legacyJournalVersion is the older format whose commit was a "committed"
	// journal record. It is still parsed so existing journals remain
	// recoverable.
	legacyJournalVersion = 1

	journalOpCreate    = "create"
	journalOpBackup    = "backup"
	journalOpCommitted = "committed"
)

// journalRecord is one JSON line in a transaction journal. The first line
// carries the header fields (Version, PID, Started); later lines carry an Op.
type journalRecord struct {
	Version    int       `json:"version,omitempty"`
	PID        int       `json:"pid,omitempty"`
	OwnerStart string    `json:"owner_start,omitempty"`
	Started    time.Time `json:"started,omitempty"`

	Op     string `json:"op,omitempty"`
	Path   string `json:"path,omitempty"`
	Backup string `json:"backup,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`

	// Hash is the raw, byte-exact SHA-256 of the content a create record marks
	// as written by this transaction. It is optional so version 2 journals
	// remain valid: an absent hash means the content identity is unknown and
	// recovery must keep the path rather than delete it.
	Hash string `json:"hash,omitempty"`

	// RemoveRoot marks a transaction whose root directory was created by
	// `scbake new`. Recovering it removes the whole bootstrap directory, the
	// same way the command's handled-error cleanup does.
	RemoveRoot bool `json:"remove_root,omitempty"`
}

// transactionJournal is the parsed form of a journal file.
type transactionJournal struct {
	Version    int
	PID        int
	OwnerStart string
	Started    time.Time
	Entries    []journalRecord
	Committed  bool
	RemoveRoot bool
}

// PendingTransaction is a transaction directory with an uncommitted journal.
// Alive reports whether the recorded PID exists and has not been proved to
// belong to a different process incarnation. Verified reports whether a
// matching process start token proves that owner is still running; an Alive
// transaction that is not Verified has an unverifiable owner.
type PendingTransaction struct {
	Dir        string
	PID        int
	OwnerStart string
	Alive      bool
	Verified   bool
	// RemovesRoot reports that recovering the transaction deletes the whole
	// project root, as recovery of an interrupted `new` does.
	RemovesRoot bool
}

// LivenessError returns the refusal for a pending transaction whose owner may
// still be running, or nil when the owner is provably gone.
func (p PendingTransaction) LivenessError() error {
	if !p.Alive {
		return nil
	}
	if p.Verified {
		return fmt.Errorf("transaction in %s is still running (pid %d)", p.Dir, p.PID)
	}
	return fmt.Errorf(
		"transaction in %s is still running (pid %d); its owner start token is unavailable or invalid, so rerun 'scbake recover --force' to treat the PID as stale or 'scbake recover --discard' to discard it",
		p.Dir, p.PID,
	)
}

// ErrIncompleteTransaction identifies a transaction that was interrupted after
// it began mutating the filesystem and has not been rolled back or committed.
var ErrIncompleteTransaction = errors.New("incomplete transaction")

// IncompleteTransactionError describes a transaction left by a dead process.
type IncompleteTransactionError struct {
	Dir string
	PID int
}

func (e *IncompleteTransactionError) Error() string {
	return fmt.Sprintf(
		"incomplete transaction in %s (pid %d); run 'scbake recover' to roll it back or 'scbake recover --discard' to discard it",
		e.Dir, e.PID,
	)
}

// Unwrap allows callers to test for ErrIncompleteTransaction.
func (e *IncompleteTransactionError) Unwrap() error {
	return ErrIncompleteTransaction
}

// startJournal creates the journal and writes its header. The file is closed
// immediately; each append reopens it so Windows never sees a lingering handle.
func (m *Manager) startJournal() error {
	if m.journalPath != "" {
		return nil
	}
	if err := m.ensureTempDir(); err != nil {
		return err
	}

	journalPath := filepath.Join(m.tempDir, journalFileName)
	f, err := fileutil.SafeOpenFile(
		m.tempDir,
		journalFileName,
		os.O_CREATE|os.O_EXCL|os.O_WRONLY,
		fileutil.PrivateFilePerms,
	)
	if err != nil {
		return fmt.Errorf("failed to create transaction journal: %w", err)
	}

	header := journalRecord{
		Version:    journalVersion,
		PID:        os.Getpid(),
		OwnerStart: processStartToken(os.Getpid()),
		Started:    time.Now().UTC(),
		RemoveRoot: m.removeRootOnRecovery,
	}
	if err := writeJournalRecord(f, header); err != nil {
		_ = f.Close()
		_ = os.Remove(journalPath)
		return fmt.Errorf("failed to write transaction journal header: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(journalPath)
		return fmt.Errorf("failed to sync transaction journal: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(journalPath)
		return fmt.Errorf("failed to close transaction journal: %w", err)
	}

	m.journalPath = journalPath
	return nil
}

// journalFile is the subset of *os.File needed to write and sync a durable
// journal record or commit marker. It is an interface only so tests can inject
// write, sync, and close failures.
type journalFile interface {
	io.Writer
	Sync() error
	Close() error
}

// openJournalForAppend opens the journal for appending. It is a variable only
// so tests can wrap the file and simulate a Close error after Sync.
var openJournalForAppend = func(baseDir, targetPath string, flag int, perm os.FileMode) (journalFile, error) {
	return fileutil.SafeOpenFile(baseDir, targetPath, flag, perm)
}

// journalCloseErrorHookForTest lets tests make a journal Close fail after a
// successful Sync for a specific record operation. Production leaves it nil.
var journalCloseErrorHookForTest func(op string) error

// SetJournalCloseErrorHookForTest installs a hook that can fail a journal
// Close after Sync and returns a function that restores the previous hook. It
// exists only so end-to-end tests can inject a post-sync close failure; it is
// not intended for production callers.
func SetJournalCloseErrorHookForTest(hook func(op string) error) (restore func()) {
	previous := journalCloseErrorHookForTest
	journalCloseErrorHookForTest = hook
	return func() { journalCloseErrorHookForTest = previous }
}

// appendJournal writes and fsyncs one durable record. durable reports whether
// the record reached disk, independent of a later Close error. Callers must
// keep any state described by a durable record even when err is non-nil.
func (m *Manager) appendJournal(record journalRecord) (durable bool, err error) {
	return m.appendJournalRecord(record)
}

// appendJournalRecord writes and fsyncs one durable record before the caller
// mutates the path it describes. durable reports whether the record reached
// disk, independent of a later Close error. Callers that treat the record as a
// point of no return must honor durable even when err is non-nil.
func (m *Manager) appendJournalRecord(record journalRecord) (durable bool, err error) {
	if err := m.startJournal(); err != nil {
		return false, err
	}

	f, err := openJournalForAppend(
		m.tempDir,
		journalFileName,
		os.O_WRONLY|os.O_APPEND,
		fileutil.PrivateFilePerms,
	)
	if err != nil {
		return false, fmt.Errorf("failed to open transaction journal: %w", err)
	}
	if err := writeJournalRecord(f, record); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("failed to append transaction journal: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("failed to sync transaction journal: %w", err)
	}
	// Sync is the durability point. A Close error after it must not make the
	// caller treat the record as unwritten.
	if err := f.Close(); err != nil {
		return true, fmt.Errorf("failed to close transaction journal: %w", err)
	}
	if hook := journalCloseErrorHookForTest; hook != nil {
		if err := hook(record.Op); err != nil {
			return true, fmt.Errorf("failed to close transaction journal: %w", err)
		}
	}
	return true, nil
}

// openCommitMarker opens the temporary commit marker. It is a variable only so
// tests can inject a create failure at the start of the commit point.
var openCommitMarker = func(baseDir, targetPath string, flag int, perm os.FileMode) (journalFile, error) {
	return fileutil.SafeOpenFile(baseDir, targetPath, flag, perm)
}

// renameCommitMarker is the atomic rename that publishes the commit marker. It
// is a variable only so tests can inject a rename failure.
var renameCommitMarker = os.Rename

// writeCommitMarker makes the transaction's commit point durable without ever
// exposing a partially written marker. It writes the marker to a temp file,
// fsyncs it, closes it, and renames it into place. The rename is atomic: until
// it succeeds no marker is visible, so a failed write, fsync, close, or rename
// leaves the journal uncommitted and recovery preserves the backups.
//
// No directory fsync is added: losing the marker after a crash leaves an
// uncommitted journal with its backups intact, which recovery handles safely.
// The successful rename is the commit point.
func writeCommitMarker(dir string) error {
	tempPath := filepath.Join(dir, commitMarkerTempName)

	// A temp marker can only be left behind by a crash between create and
	// removal. Clear it so a retry is not blocked; O_EXCL still guards the new
	// create.
	_ = os.Remove(tempPath)

	f, err := openCommitMarker(dir, commitMarkerTempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileutil.PrivateFilePerms)
	if err != nil {
		return fmt.Errorf("failed to create commit marker: %w", err)
	}

	payload := []byte(fmt.Sprintf("{\"version\":%d}\n", journalVersion))
	n, err := f.Write(payload)
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to write commit marker: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to sync commit marker: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to close commit marker: %w", err)
	}
	if err := renameCommitMarker(tempPath, filepath.Join(dir, commitMarkerFileName)); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to rename commit marker: %w", err)
	}
	return nil
}

// commitMarkerExists reports whether dir contains a published commit marker. A
// regular file is required: the marker is created by rename, so a symlink or
// other special file at that path is not a commit point. A leftover temp marker
// is not a marker either.
func commitMarkerExists(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, commitMarkerFileName))
	if err != nil {
		return false
	}
	return info.Mode().IsRegular()
}

// removeCommittedTransaction removes a committed transaction directory. It
// deletes journal.jsonl before the marker (which os.RemoveAll removes along
// with the rest of the directory): a crash during cleanup must never leave the
// journal without its marker, or a committed transaction would look
// uncommitted and recovery could roll it back. Once the journal is gone the
// directory is no longer recoverable state, so removing the rest is safe. If
// the journal cannot be removed, the error is returned and nothing else is
// touched, leaving the committed state intact for a later retry.
func removeCommittedTransaction(dir string) error {
	if err := os.Remove(filepath.Join(dir, journalFileName)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.RemoveAll(dir)
}

// writeJournalRecord writes one JSON object followed by a newline.
func writeJournalRecord(f io.Writer, record journalRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = f.Write(data)
	return err
}

// sweepStaleTransactions removes transaction directories that cannot contain
// recoverable state: committed journals whose owner is gone, and directories
// without a journal that are older than staleTransactionThreshold. A
// directory with an uncommitted journal is never removed here.
func sweepStaleTransactions(rootPath string) {
	tmpDir, ok := resolvedTmpDir(rootPath)
	if !ok {
		return
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return
	}

	cutoff := time.Now().Add(-staleTransactionThreshold)
	for _, entry := range entries {
		sweepTransactionEntry(tmpDir, entry, cutoff)
	}
}

// sweepTransactionEntry reclaims one transaction directory when it is provably
// unrecoverable: committed with a dead owner, or journal-less and stale.
func sweepTransactionEntry(tmpDir string, entry os.DirEntry, cutoff time.Time) {
	// entry.IsDir() is false for symlink entries, so a tx-* symlink is
	// skipped rather than followed.
	if !entry.IsDir() || !strings.HasPrefix(entry.Name(), txDirPrefix) {
		return
	}

	dir := filepath.Join(tmpDir, entry.Name())
	journal, err := readTransactionJournal(dir)
	switch {
	case err == nil:
		if journal.Committed && processState(journal.PID, journal.OwnerStart) == proc.Dead {
			_ = removeCommittedTransaction(dir)
		}
		return
	case !os.IsNotExist(err):
		// A malformed journal must be reported, not swept.
		return
	}

	info, err := entry.Info()
	if err != nil || info.ModTime().After(cutoff) {
		return
	}
	_ = os.RemoveAll(dir)
}

// sweepOrphanManifestTemps removes dead manifest save temp files left in the
// project root by a crash during Save. It is called only while recovering dead
// transactions under the project lock, after liveness and cancellation checks,
// and before the transaction directories are consumed so a sweep failure or
// cancellation leaves a retryable pending transaction. Temps whose embedded
// owner identity (PID plus start token where available) is still alive belong
// to a live save and are never removed; a live transaction's save writes its
// temp inside the transaction directory, which this sweep never touches.
// Other Unix platforms without a start token (such as BSD) fall back to
// PID-only liveness, matching journal recovery, so a live PID without a token
// can retain an orphan until that process exits or recovery overrides the
// unverifiable owner.
func sweepOrphanManifestTemps(ctx context.Context, rootPath string) error {
	entries, err := readProjectRootEntries(ctx, rootPath)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := sweepManifestTempEntry(ctx, rootPath, entry); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// readProjectRootEntries lists the project root, treating a missing root as
// an empty directory.
func readProjectRootEntries(ctx context.Context, rootPath string) ([]os.DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(rootPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to inspect project root for orphan manifest temp files: %w", util.SanitizeError(err))
	}
	return entries, nil
}

// sweepManifestTempEntry removes one dead manifest temp entry if applicable.
func sweepManifestTempEntry(ctx context.Context, rootPath string, entry os.DirEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !isOrphanManifestTemp(entry.Name()) {
		return nil
	}
	return removeOrphanManifestTemp(rootPath, entry)
}

// isOrphanManifestTemp reports whether name is a manifest temp with no live
// owner identity.
func isOrphanManifestTemp(name string) bool {
	if !fileutil.IsManifestTempName(name) {
		return false
	}
	pid, ownerStart, owned := fileutil.ManifestTempOwner(name)
	return !owned || processState(pid, ownerStart) == proc.Dead
}

// removeOrphanManifestTemp removes one regular orphan manifest temp file.
func removeOrphanManifestTemp(rootPath string, entry os.DirEntry) error {
	info, err := entry.Info()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("failed to inspect orphan manifest temp file %s: %w",
			util.Sanitize(filepath.Join(rootPath, entry.Name())), util.SanitizeError(err))
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	path := filepath.Join(rootPath, entry.Name())
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove orphan manifest temp file %s: %w",
			util.Sanitize(path), util.SanitizeError(err))
	}
	return nil
}

// readTransactionJournal parses one journal file. It fails closed on malformed
// lines so recovery never guesses at a path.
func readTransactionJournal(dir string) (*transactionJournal, error) {
	f, err := fileutil.SafeOpenFile(dir, journalFileName, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	journal := &transactionJournal{}
	reader := bufio.NewReader(f)

	first := true
	for {
		rawLine, readErr := reader.ReadString('\n')
		done, err := journal.readLine(rawLine, readErr, dir, &first)
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
	}
	if first {
		return nil, fmt.Errorf("transaction journal %s is empty", dir)
	}

	// Version 2 moved the commit point out of the journal into an atomically
	// renamed marker. Ignore any legacy committed record in such a journal and
	// trust only the marker; version 1 keeps its record-based commit.
	if journal.Version >= journalVersion {
		journal.Committed = commitMarkerExists(dir)
	}

	return journal, nil
}

// readLine consumes one physical line. It reports done when the reader reached
// EOF. A torn final record is ignored only when it is unterminated and invalid
// JSON: the mutation it describes never started because the append failed.
func (j *transactionJournal) readLine(rawLine string, readErr error, dir string, first *bool) (bool, error) {
	terminated := strings.HasSuffix(rawLine, "\n")
	line := bytes.TrimSpace([]byte(rawLine))

	if len(line) > 0 {
		if *first {
			if err := j.readHeader(line, dir); err != nil {
				return false, err
			}
			*first = false
		} else if err := j.readEntry(line, dir); err != nil {
			if readErr == io.EOF && !terminated && !json.Valid(line) {
				return true, nil
			}
			return false, err
		}
	}

	if readErr == io.EOF {
		return true, nil
	}
	if readErr != nil {
		return false, fmt.Errorf("failed to read transaction journal %s: %w", dir, readErr)
	}
	return false, nil
}

// readHeader parses and validates the first journal line.
func (j *transactionJournal) readHeader(line []byte, dir string) error {
	var record journalRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return fmt.Errorf("invalid transaction journal %s: %w", dir, err)
	}
	if record.Version != journalVersion && record.Version != legacyJournalVersion {
		return fmt.Errorf("unsupported transaction journal version %d in %s", record.Version, dir)
	}
	if record.PID <= 0 {
		return fmt.Errorf("transaction journal %s has no owner pid", dir)
	}
	j.Version = record.Version
	j.PID = record.PID
	j.OwnerStart = sanitizeOwnerStart(record.OwnerStart)
	j.Started = record.Started
	j.RemoveRoot = record.RemoveRoot
	return nil
}

// sanitizeOwnerStart keeps a syntactically valid start token and treats any
// malformed value as absent, so an untrusted or corrupt token cannot make a
// live PID look like a reused one.
func sanitizeOwnerStart(token string) string {
	if proc.ValidStartToken(token) {
		return token
	}
	return ""
}

// readEntry parses one mutation or status line.
func (j *transactionJournal) readEntry(line []byte, dir string) error {
	var record journalRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return fmt.Errorf("invalid transaction journal %s: %w", dir, err)
	}

	switch record.Op {
	case journalOpCreate, journalOpBackup:
		j.Entries = append(j.Entries, record)
	case journalOpCommitted:
		j.Committed = true
	default:
		return fmt.Errorf("unknown transaction journal operation %q in %s", record.Op, dir)
	}
	return nil
}

// listTransactionDirs returns every tx-* directory under the resolved
// .scbake/tmp. The names are only a starting point; callers must still validate
// the journal inside each directory.
func listTransactionDirs(ctx context.Context, rootPath string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tmpDir, ok := resolvedTmpDir(rootPath)
	if !ok {
		return nil, nil
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), txDirPrefix) {
			continue
		}
		dirs = append(dirs, filepath.Join(tmpDir, entry.Name()))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dirs, nil
}

// ListPending returns every uncommitted transaction journal under root. A
// malformed journal is an error rather than a silently ignored transaction.
func ListPending(rootPath string) ([]PendingTransaction, error) {
	return ListPendingContext(context.Background(), rootPath)
}

// ListPendingContext is ListPending with cancellation support. It checks the
// context before reading the directory, between transaction directories, and
// before returning.
func ListPendingContext(ctx context.Context, rootPath string) ([]PendingTransaction, error) {
	dirs, err := listTransactionDirs(ctx, rootPath)
	if err != nil {
		return nil, err
	}

	pending := make([]PendingTransaction, 0, len(dirs))
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		journal, err := readTransactionJournal(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if journal.Committed {
			continue
		}

		state := processState(journal.PID, journal.OwnerStart)
		pending = append(pending, PendingTransaction{
			Dir:         dir,
			PID:         journal.PID,
			OwnerStart:  journal.OwnerStart,
			Alive:       state != proc.Dead,
			Verified:    state == proc.Live,
			RemovesRoot: journal.RemoveRoot,
		})
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return pending, nil
}

// CheckPending returns an error when root has an unrecovered transaction. It is
// used by read-only commands such as drift and apply --dry-run, which must not
// report a tree with a dead journal as clean.
func CheckPending(rootPath string) error {
	pending, err := ListPending(rootPath)
	if err != nil {
		return fmt.Errorf("inspecting transaction state: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}
	p := pending[0]
	if err := p.LivenessError(); err != nil {
		return err
	}
	return &IncompleteTransactionError{Dir: p.Dir, PID: p.PID}
}

// RecoverOptions controls how recovery treats transactions whose owner is
// still running or cannot be verified.
type RecoverOptions struct {
	// Discard removes transaction directories without restoring backups.
	Discard bool
	// Force treats an unverifiable live PID as stale, allowing rollback. It
	// never overrides a transaction whose matching start token proves the
	// owner is still running.
	Force bool
	// ForceRootRemoval permits recovery of a transaction that deletes the whole
	// project root, as recovery of an interrupted `new` does. Without it such a
	// transaction is refused under the root lock before anything is deleted.
	ForceRootRemoval bool
}

// Recover rolls back every pending transaction under root. When discard is
// true it removes the transaction directories without restoring their backups.
// A verified-live owner is always refused. An unverified owner is refused for
// rollback by default; discard overrides it, and RecoverOptions documents the
// explicit rollback override. See RecoverWithOptions.
func Recover(rootPath string, discard bool) (int, error) {
	return RecoverWithOptions(rootPath, RecoverOptions{Discard: discard})
}

// RecoverWithOptions is Recover with explicit handling for unverifiable owners.
func RecoverWithOptions(rootPath string, opts RecoverOptions) (int, error) {
	return RecoverContextWithOptions(context.Background(), rootPath, opts)
}

// RecoverContext is Recover with cancellation support. It checks the context
// before, after, and between transaction directories, and the rollback itself
// checks between journal entries. On cancellation it returns recovered and the
// context error so the caller can map an interruption to the right exit status.
func RecoverContext(ctx context.Context, rootPath string, discard bool) (int, error) {
	return RecoverContextWithOptions(ctx, rootPath, RecoverOptions{Discard: discard})
}

// RecoverContextWithOptions is RecoverWithOptions with cancellation support.
func RecoverContextWithOptions(ctx context.Context, rootPath string, opts RecoverOptions) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	absRoot, err := CanonicalRoot(rootPath)
	if err != nil {
		return 0, fmt.Errorf("failed to resolve root path: %w", err)
	}

	// A clean project has no transaction state. Return before acquiring the
	// lock so `recover` does not create .scbake just to inspect it.
	if _, ok := resolvedTmpDir(absRoot); !ok {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, nil
	}

	lock, err := AcquireRootLock(absRoot, false)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = lock.Release()
	}()

	if opts.Discard {
		return discardTransactions(ctx, absRoot)
	}

	return recoverPendingTransactions(ctx, absRoot, opts, lock.Release)
}

// CanonicalRoot returns rootPath as an absolute, symlink-resolved path so
// recovery and its disclosure target the real project directory rather than an
// alias. Symlink chains and relative paths are resolved. A path that does not
// exist yet (or is a dangling alias) is returned in absolute cleaned form so
// callers can still report that no transaction exists there.
func CanonicalRoot(rootPath string) (string, error) {
	absRoot, err := filepath.Abs(rootPath)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return filepath.Clean(absRoot), nil
		}
		return "", err
	}
	return resolved, nil
}

// recoverPendingTransactions refuses live transactions, then recovers each dead
// one while checking the context between directories. release is called before
// the staged bootstrap root is deleted so Windows can remove the lock file.
func recoverPendingTransactions(ctx context.Context, rootPath string, opts RecoverOptions, release func() error) (int, error) {
	pending, err := pendingTransactionsForRecovery(ctx, rootPath, opts)
	if err != nil {
		return 0, err
	}

	// Sweep before consuming transaction directories so a sweep failure or
	// cancellation leaves the pending journal for a retry.
	if len(pending) > 0 {
		if err := sweepOrphanManifestTemps(ctx, rootPath); err != nil {
			return 0, err
		}
	}

	return recoverTransactionDirs(ctx, rootPath, pending, release)
}

// pendingTransactionsForRecovery lists pending transactions and refuses any
// live owner, and any root-removing transaction without ForceRootRemoval, before
// recovery mutates the project. It runs under the root lock. opts.Force permits
// an owner whose PID exists but whose start token cannot be verified; a verified
// live owner is always refused.
func pendingTransactionsForRecovery(ctx context.Context, rootPath string, opts RecoverOptions) ([]PendingTransaction, error) {
	pending, err := ListPendingContext(ctx, rootPath)
	if err != nil {
		return nil, err
	}
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := p.LivenessError(); err != nil && (p.Verified || !opts.Force) {
			return nil, err
		}
		if p.RemovesRoot && !opts.ForceRootRemoval {
			return nil, fmt.Errorf(
				"recovering the interrupted 'new' in %q deletes project directory %q and every file in it; review it with 'scbake recover --dry-run', then rerun with --force",
				p.Dir, rootPath,
			)
		}
	}
	return pending, nil
}

// recoverTransactionDirs recovers validated dead transactions one at a time.
func recoverTransactionDirs(
	ctx context.Context,
	rootPath string,
	pending []PendingTransaction,
	release func() error,
) (int, error) {
	recovered := 0
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return recovered, err
		}
		if err := recoverTransaction(ctx, rootPath, p.Dir, release); err != nil {
			return recovered, err
		}
		recovered++
	}
	if err := ctx.Err(); err != nil {
		return recovered, err
	}
	return recovered, nil
}

// discardTransactions removes every transaction directory without parsing its
// journal. An explicit --discard must work for empty or malformed journals,
// otherwise the transaction cannot be cleared. It is also the explicit
// override for a readable journal whose PID is live but has no verifiable
// start token. A verified live owner is still refused.
func discardTransactions(ctx context.Context, rootPath string) (int, error) {
	dirs, err := listTransactionDirs(ctx, rootPath)
	if err != nil {
		return 0, err
	}
	if err := refuseLiveTransactions(ctx, dirs); err != nil {
		return 0, err
	}
	if hasStaleUncommittedTransaction(dirs) {
		// Sweep before consuming the directories so a failure or cancellation
		// leaves the pending transaction available for retry.
		if err := sweepOrphanManifestTemps(ctx, rootPath); err != nil {
			return 0, err
		}
	}

	for i, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return i, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return i, fmt.Errorf("failed to discard transaction %s: %w", dir, err)
		}
	}

	if err := ctx.Err(); err != nil {
		return len(dirs), err
	}
	return len(dirs), nil
}

// hasStaleUncommittedTransaction reports whether dirs contains a readable
// uncommitted journal whose owner is gone or was explicitly overridden as
// unverifiable. It gates the manifest temp sweep so malformed or committed-only
// residue does not authorize deleting root temps.
func hasStaleUncommittedTransaction(dirs []string) bool {
	for _, dir := range dirs {
		journal, err := readTransactionJournal(dir)
		if err != nil || journal.Committed {
			continue
		}
		if processState(journal.PID, journal.OwnerStart) != proc.Live {
			return true
		}
	}
	return false
}

// refuseLiveTransactions fails when any readable journal has a verified live
// owner. Unverifiable owners are allowed through because --discard is the
// explicit override for them.
func refuseLiveTransactions(ctx context.Context, dirs []string) error {
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if journal, err := readTransactionJournal(dir); err == nil &&
			!journal.Committed && processState(journal.PID, journal.OwnerStart) == proc.Live {
			return fmt.Errorf("transaction in %s is still running (pid %d)", dir, journal.PID)
		}
	}
	return nil
}

// recoverTransaction reconstructs the journaled transaction, rolls it back by
// deleting created paths deepest-first and restoring backups, then removes the
// transaction directory.
func recoverTransaction(ctx context.Context, rootPath, dir string, release func() error) error {
	journal, err := readRecoveryJournal(ctx, dir)
	if err != nil {
		return err
	}
	if journal.Committed {
		return cleanCommittedTransaction(ctx, dir)
	}

	manager, err := managerFromJournal(rootPath, dir, journal)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if journal.RemoveRoot {
		// Restore tracked state without deleting the journal yet. Root removal
		// below is the only step that consumes the retry record.
		if err := manager.rollbackChanges(ctx); err != nil {
			return fmt.Errorf("failed to recover transaction %s: %w", dir, err)
		}
		return removeBootstrappedRoot(context.WithoutCancel(ctx), rootPath, release)
	}
	if err := manager.RollbackContext(ctx); err != nil {
		return fmt.Errorf("failed to recover transaction %s: %w", dir, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	return nil
}

// readRecoveryJournal reads one journal and checks cancellation on both sides
// of the potentially large parse.
func readRecoveryJournal(ctx context.Context, dir string) (*transactionJournal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	journal, err := readTransactionJournal(dir)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return journal, nil
}

// cleanCommittedTransaction removes a transaction whose commit marker is
// already durable.
func cleanCommittedTransaction(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := removeCommittedTransaction(dir); err != nil {
		return fmt.Errorf("failed to clean committed transaction %s: %w", dir, err)
	}
	return ctx.Err()
}

// renameRootForRemoval is the rename used to stage a bootstrap root for
// deletion. Tests replace it to inject a deterministic removal failure.
var renameRootForRemoval = os.Rename

// removeBootstrappedRoot removes the project directory for an interrupted
// `new`. It creates a sibling staging directory, releases the root lock, renames
// the root into staging, then deletes the staged tree. Windows cannot rename a
// directory containing an open lock file, so the lock must be released before
// the rename. The release-before-rename race is accepted: the journal remains
// until the rename succeeds, so a contender either retries or sees the
// incomplete transaction. If release or the rename fails, the original root and
// its journal are left untouched and recovery can be retried.
func removeBootstrappedRoot(ctx context.Context, rootPath string, release func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(rootPath)
	staging, err := os.MkdirTemp(parent, ".scbake-remove-*")
	if err != nil {
		return fmt.Errorf("failed to stage bootstrapped project root %s for removal: %w", rootPath, err)
	}
	if release != nil {
		if err := release(); err != nil {
			_ = os.Remove(staging)
			return fmt.Errorf("failed to release bootstrapped project root lock %s: %w", rootPath, err)
		}
	}

	destination := filepath.Join(staging, filepath.Base(rootPath))
	if err := renameRootForRemoval(rootPath, destination); err != nil {
		_ = os.Remove(staging)
		return fmt.Errorf("failed to remove bootstrapped project root %s: %w", rootPath, err)
	}
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("removed bootstrapped project root %s but failed to clean staging directory %s: %w", rootPath, staging, err)
	}
	return nil
}

// managerFromJournal reconstructs rollback state without trusting any path
// written by the journal: every path is revalidated against the root and the
// backup must be a regular file inside the transaction directory.
func managerFromJournal(rootPath, dir string, journal *transactionJournal) (*Manager, error) {
	manager := &Manager{
		rootPath:      rootPath,
		tempDir:       dir,
		backups:       make(map[string]backupEntry),
		created:       make([]string, 0, len(journal.Entries)),
		createdSet:    make(map[string]struct{}),
		createdHashes: make(map[string]string),
	}

	for _, record := range journal.Entries {
		path, err := journalEntryPath(rootPath, dir, record)
		if err != nil {
			return nil, err
		}
		if err := manager.applyJournalRecord(record, path, dir); err != nil {
			return nil, err
		}
	}

	return manager, nil
}

// journalEntryPath revalidates a journal record's path against the root. No
// path written by the journal is trusted.
func journalEntryPath(rootPath, dir string, record journalRecord) (string, error) {
	path, err := fileutil.SafePath(rootPath, filepath.FromSlash(record.Path))
	if err != nil {
		return "", fmt.Errorf("invalid path in transaction journal %s: %w", dir, err)
	}
	if err := requireStrictDescendant(rootPath, path); err != nil {
		return "", fmt.Errorf("invalid path in transaction journal %s: %w", dir, err)
	}
	return path, nil
}

// applyJournalRecord folds one validated record into the reconstructed state.
func (m *Manager) applyJournalRecord(record journalRecord, path, dir string) error {
	switch record.Op {
	case journalOpCreate:
		m.recordCreated(path, record.Hash)

	case journalOpBackup:
		backupPath, err := backupPathFromJournal(dir, record.Backup)
		if err != nil {
			return err
		}
		m.backups[path] = backupEntry{
			tempPath: backupPath,
			mode:     os.FileMode(record.Mode),
		}

	default:
		return fmt.Errorf("unexpected journal operation %q", record.Op)
	}
	return nil
}

// recordCreated records a created path and its content hash. A later create
// record for an already-created path carries an updated hash (for example a
// TrackWrite after Track). Only a non-empty hash updates the recorded identity:
// an empty record must never erase a known hash.
func (m *Manager) recordCreated(path, hash string) {
	if _, ok := m.createdSet[path]; !ok {
		m.created = append(m.created, path)
		m.createdSet[path] = struct{}{}
	}
	if hash != "" {
		m.createdHashes[path] = hash
	}
}

// requireStrictDescendant rejects a journal path that resolves to the root
// itself. Recovery must never RemoveAll the whole project.
func requireStrictDescendant(rootPath, path string) error {
	rel, err := filepath.Rel(rootPath, path)
	if err != nil {
		return err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q must be strictly inside the project root", path)
	}
	return nil
}

// backupPathFromJournal validates that the recorded backup is a single regular
// file inside dir.
func backupPathFromJournal(dir, backup string) (string, error) {
	if backup == "" || backup == "." || backup == ".." || filepath.Base(backup) != backup {
		return "", fmt.Errorf("invalid backup name %q in transaction journal %s", backup, dir)
	}
	backupPath, err := fileutil.SafePath(dir, backup)
	if err != nil {
		return "", fmt.Errorf("invalid backup path in transaction journal %s: %w", dir, err)
	}
	info, err := os.Lstat(backupPath)
	if err != nil {
		return "", fmt.Errorf("missing backup %s in transaction journal %s: %w", backup, dir, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("backup %s in transaction journal %s is not a regular file", backup, dir)
	}
	return backupPath, nil
}
