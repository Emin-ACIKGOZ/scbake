// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"strings"
)

// AppendFileTask appends content to a file if it doesn't already exist.
type AppendFileTask struct {
	FilePath string
	Content  string
	Desc     string
	TaskPrio int
}

// resolveAppendTarget rejects unsafe paths and resolves the target inside the
// target directory. It performs no filesystem access beyond path resolution.
func (t *AppendFileTask) resolveAppendTarget(tc types.TaskContext) (string, error) {
	// Security: reject absolute or escaping paths before any filesystem access,
	// independent of dry-run or transaction state.
	if !filepath.IsLocal(t.FilePath) {
		return "", fmt.Errorf("invalid file path %q: must be a relative path inside the target directory", t.FilePath)
	}
	return resolveTaskPath(tc.TargetPath, t.FilePath, "file")
}

// readAppendTarget reads the append target. A missing file is not an error: the
// apply path creates it, so the preview treats it as appendable.
func (t *AppendFileTask) readAppendTarget(tc types.TaskContext) ([]byte, bool, error) {
	existing, err := fileutil.SafeReadFile(tc.TargetPath, t.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("failed to read file %s: %w", t.FilePath, err)
	}
	return existing, true, nil
}

// Validate checks the path and reads the append target without tracking or
// writing. A missing target and a target that already carries the block are
// both successful outcomes, matching Execute's create/no-op decisions.
func (t *AppendFileTask) Validate(tc types.TaskContext) error {
	if _, err := t.resolveAppendTarget(tc); err != nil {
		return err
	}
	if _, _, err := t.readAppendTarget(tc); err != nil {
		return err
	}
	return nil
}

// Execute performs the task of appending content to the file.
func (t *AppendFileTask) Execute(tc types.TaskContext) error {
	absPath, err := t.resolveAppendTarget(tc)
	if err != nil {
		return err
	}

	// Check if file exists before creating any journal/backup state. An
	// existing no-op target and a dry run mutate nothing.
	existingContent, exists, err := t.readAppendTarget(tc)
	if err != nil {
		return err
	}
	if !exists {
		return t.createMissingFile(tc, absPath)
	}

	// Idempotency check: Don't append if content is already present as its own
	// standalone, line-aligned block. A plain substring match is not enough:
	// content that merely occurs inside unrelated text must still be appended.
	if contentAlreadyPresent(string(existingContent), t.Content) || tc.DryRun {
		if tc.Tx != nil && !tc.DryRun {
			// Keep the baseline write-safety preflight for no-op targets without
			// creating the backup/journal state a real mutation needs.
			if err := fileutil.ValidateWriteTarget(tc.TargetPath, t.FilePath); err != nil {
				return fmt.Errorf("failed to track file %s: %w", t.FilePath, err)
			}
		}
		return nil
	}

	// A file created earlier in this transaction may already carry a hash from
	// its first write. The append changes the whole file, so record the
	// post-append bytes before writing. TrackWrite only updates paths this
	// transaction created, and only when the current bytes still match the
	// existing hash; an externally edited file keeps its old identity and is
	// retained on rollback. A pre-existing user file is restored from its
	// backup, which remains authoritative.
	fullContent := appendResultBytes(existingContent, t.Content)
	if err := trackAppendWrite(tc, absPath, t.FilePath, fullContent); err != nil {
		return err
	}

	return appendFileContent(tc.TargetPath, t.FilePath, existingContent, t.Content)
}

// appendResultBytes returns the exact bytes appendFileContent will produce: the
// existing content, a separating newline when it does not end with one, then
// newContent.
func appendResultBytes(existing []byte, newContent string) []byte {
	full := make([]byte, 0, len(existing)+len(newContent)+1)
	full = append(full, existing...)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		full = append(full, '\n')
	}
	return append(full, newContent...)
}

// createMissingFile writes a missing append target. TrackWrite records the raw
// hash of the bytes the transaction is about to write so rollback can verify
// them.
func (t *AppendFileTask) createMissingFile(tc types.TaskContext, absPath string) error {
	if tc.DryRun {
		return nil
	}
	if err := trackAppendWrite(tc, absPath, t.FilePath, []byte(t.Content)); err != nil {
		return err
	}
	return fileutil.SafeWriteFile(tc.TargetPath, t.FilePath, []byte(t.Content), fileutil.FilePerms)
}

// trackAppendWrite registers the intended bytes when a transaction is active.
func trackAppendWrite(tc types.TaskContext, absPath, relPath string, content []byte) error {
	if tc.Tx == nil {
		return nil
	}
	if err := tc.Tx.TrackWrite(absPath, content); err != nil {
		return fmt.Errorf("failed to track file %s: %w", relPath, err)
	}
	return nil
}

// contentAlreadyPresent reports whether content already exists inside existing as
// a standalone, line-aligned block. Each line is trimmed before comparison so
// that indentation-only differences are ignored, and the trimmed content lines
// must appear as a contiguous run of trimmed existing lines.
//
// Whitespace-only (or empty) content is treated as already present to preserve
// the historic no-op behavior.
func contentAlreadyPresent(existing, content string) bool {
	if strings.TrimSpace(content) == "" {
		return true
	}

	contentLines := trimmedLines(content)
	existingLines := trimmedLines(existing)
	if len(contentLines) > len(existingLines) {
		return false
	}

	for i := 0; i+len(contentLines) <= len(existingLines); i++ {
		matched := true
		for j, line := range contentLines {
			if existingLines[i+j] != line {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}

	return false
}

// trimmedLines splits s into lines and trims surrounding whitespace from each
// line. A trailing newline does not produce a trailing empty element, so a block
// written with or without a final newline is considered identical.
func trimmedLines(s string) []string {
	if s == "" {
		return nil
	}

	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	return lines
}

// appendFileContent opens a file in targetPath for appending, ensures proper trailing
// newline padding, writes newContent, and safely closes the file.
func appendFileContent(targetPath, relPath string, existing []byte, newContent string) (err error) {
	f, err := fileutil.SafeOpenFile(targetPath, relPath, os.O_APPEND|os.O_WRONLY, fileutil.FilePerms)
	if err != nil {
		return fmt.Errorf("failed to open file %s for appending: %w", relPath, err)
	}

	// Ensure f.Close() is checked
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()

	// Ensure there's a newline before appending if the file doesn't end with one
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		if _, err = f.WriteString("\n"); err != nil {
			return fmt.Errorf("failed to write newline to %s: %w", relPath, err)
		}
	}

	if _, err = f.WriteString(newContent); err != nil {
		return fmt.Errorf("failed to append to %s: %w", relPath, err)
	}

	return nil
}

// Description implements types.Task.
func (t *AppendFileTask) Description() string { return t.Desc }

// Priority implements types.Task.
func (t *AppendFileTask) Priority() int { return t.TaskPrio }
