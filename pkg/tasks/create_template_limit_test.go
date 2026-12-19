// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
)

// writeOversizedManagedFile writes a sparse regular file of MaxInputBytes+1
// bytes with a recognizable local prefix so tests can prove local bytes survive.
func writeOversizedManagedFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create oversized file: %v", err)
	}
	if _, err := f.WriteString("LOCAL-OVERSIZED-BYTES\n"); err != nil {
		_ = f.Close()
		t.Fatalf("write local prefix: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close oversized file: %v", err)
	}
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

//nolint:cyclop // assertion-heavy table regression test
func TestWriteManagedFile_OverCapExistingFileStrategyMatrix(t *testing.T) {
	const (
		initial  = "alpha\nshared\nomega\n"
		template = "alpha\nshared\nomega-template\n"
	)

	for _, tc := range []struct {
		name         string
		strategy     string
		wantErr      bool
		wantArtifact bool
		wantSkip     bool
		wantRewrite  bool
		wantWarning  string
	}{
		{
			name:         "merge writes artifact and preserves local",
			strategy:     types.ConflictMerge,
			wantArtifact: true,
			wantWarning:  "writing new template to artifact",
		},
		{
			name:         "artifact writes artifact and preserves local",
			strategy:     types.ConflictArtifact,
			wantArtifact: true,
			wantWarning:  "writing new template to artifact",
		},
		{
			name:     "fail returns actionable error",
			strategy: types.ConflictFail,
			wantErr:  true,
		},
		{
			name:        "keep-local skips",
			strategy:    types.ConflictKeepLocal,
			wantSkip:    true,
			wantWarning: "skipping update (--strategy=keep-local)",
		},
		{
			name:        "overwrite replaces local with render",
			strategy:    types.ConflictOverwrite,
			wantRewrite: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, tx, taskCtx := mergeTestContext(t)
			defer func() { _ = tx.Rollback() }()
			taskCtx.ConflictStrategy = tc.strategy

			if err := newMergeTask(initial).Execute(taskCtx); err != nil {
				t.Fatalf("initial execute: %v", err)
			}
			makefile := filepath.Join(root, "Makefile")
			writeOversizedManagedFile(t, makefile)
			beforeHash := fileSHA256(t, makefile)
			artifact := makefile + ".scbake-new"

			var err error
			stderr := captureStderr(t, func() {
				err = newMergeTask(template).Execute(taskCtx)
			})
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected actionable error for fail strategy")
				}
				if !strings.Contains(err.Error(), "exceeds maximum input size") ||
					!strings.Contains(err.Error(), "Makefile") ||
					!strings.Contains(err.Error(), strconv.FormatInt(fileutil.MaxInputBytes, 10)) {
					t.Errorf("error = %q, want path/limit/too-large detail", err.Error())
				}
			} else if err != nil {
				t.Fatalf("execute returned error: %v", err)
			}
			if tc.wantWarning != "" {
				if !strings.Contains(stderr, tc.wantWarning) {
					t.Errorf("stderr = %q, want %q", stderr, tc.wantWarning)
				}
				if !strings.Contains(stderr, strconv.FormatInt(fileutil.MaxInputBytes, 10)) ||
					!strings.Contains(stderr, strconv.FormatInt(fileutil.MaxInputBytes+1, 10)) {
					t.Errorf("stderr = %q, want documented limit and observed size", stderr)
				}
				if strings.Contains(stderr, "user modifications detected") {
					t.Errorf("stderr used misleading generic conflict warning: %q", stderr)
				}
			}

			artifactInfo, artifactErr := os.Stat(artifact)
			if tc.wantArtifact {
				if artifactErr != nil {
					t.Fatalf("artifact missing: %v", artifactErr)
				}
				got, err := os.ReadFile(artifact) //nolint:gosec // test temp path
				if err != nil {
					t.Fatalf("read artifact: %v", err)
				}
				if string(got) != template {
					t.Errorf("artifact = %q, want %q", got, template)
				}
			} else if artifactErr == nil {
				t.Errorf("unexpected artifact of size %d", artifactInfo.Size())
			}

			if tc.wantRewrite {
				got := readTestFile(t, makefile)
				if string(got) != template {
					t.Errorf("overwritten Makefile = %q, want %q", got, template)
				}
				return
			}
			if afterHash := fileSHA256(t, makefile); afterHash != beforeHash {
				t.Errorf("local oversized file changed: hash %s -> %s", beforeHash, afterHash)
			}
			if tc.wantSkip {
				info, err := os.Stat(makefile)
				if err != nil || info.Size() != fileutil.MaxInputBytes+1 {
					t.Errorf("skip changed local file size: info=%v err=%v", info, err)
				}
			}
		})
	}
}

func TestWriteManagedFile_OverCapBaseFallsBackToArtifact(t *testing.T) {
	const (
		initial  = "alpha\nshared\nomega\n"
		local    = "alpha-local\nshared\nomega\n"
		template = "alpha\nshared\nomega-template\n"
	)
	root, tx, taskCtx := mergeTestContext(t)
	defer func() { _ = tx.Rollback() }()
	taskCtx.ConflictStrategy = types.ConflictMerge
	if err := newMergeTask(initial).Execute(taskCtx); err != nil {
		t.Fatalf("initial execute: %v", err)
	}
	basePath := filepath.Join(root, fileutil.CommittedBaseDir, "Makefile")
	writeOversizedManagedFile(t, basePath)
	makefile := filepath.Join(root, "Makefile")
	if err := os.WriteFile(makefile, []byte(local), fileutil.FilePerms); err != nil {
		t.Fatalf("write local Makefile: %v", err)
	}

	var err error
	stderr := captureStderr(t, func() {
		err = newMergeTask(template).Execute(taskCtx)
	})
	if err != nil {
		t.Fatalf("over-cap base should fall back to artifact, got error: %v", err)
	}
	if strings.Contains(stderr, "No valid pristine base for Makefile (missing)") {
		t.Errorf("over-cap base was reported as missing: %q", stderr)
	}
	for _, want := range []string{
		"Pristine base for Makefile exceeds maximum input size",
		strconv.FormatInt(fileutil.MaxInputBytes, 10),
		"writing new template to artifact",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, missing %q", stderr, want)
		}
	}
	if got := readTestFile(t, makefile); string(got) != local {
		t.Errorf("local Makefile changed: %q", got)
	}
	artifact := readTestFile(t, makefile+".scbake-new")
	if string(artifact) != template {
		t.Errorf("artifact = %q, want %q", artifact, template)
	}
}

func TestManagedFileBaseRepairRejectsOverCapBase(t *testing.T) {
	root, tx, taskCtx := mergeTestContext(t)
	defer func() { _ = tx.Rollback() }()
	if err := newMergeTask("alpha\nshared\nomega\n").Execute(taskCtx); err != nil {
		t.Fatalf("initial execute: %v", err)
	}
	basePath := filepath.Join(root, fileutil.CommittedBaseDir, "Makefile")
	writeOversizedManagedFile(t, basePath)

	_, err := ManagedFileBaseNeedsRepair(taskCtx, "Makefile")
	if err == nil {
		t.Fatal("ManagedFileBaseNeedsRepair accepted over-cap committed base")
	}
	if !strings.Contains(err.Error(), "reading pristine base") ||
		!strings.Contains(err.Error(), "exceeds maximum size") {
		t.Errorf("error = %q, want actionable base cap error", err.Error())
	}
}

func TestManagedFileChecksRejectOverCapWorkingFile(t *testing.T) {
	root, tx, taskCtx := mergeTestContext(t)
	defer func() { _ = tx.Rollback() }()
	if err := newMergeTask("alpha\nshared\nomega\n").Execute(taskCtx); err != nil {
		t.Fatalf("initial execute: %v", err)
	}
	writeOversizedManagedFile(t, filepath.Join(root, "Makefile"))

	if _, err := ManagedFileUnchanged(taskCtx, "Makefile"); err == nil {
		t.Fatal("ManagedFileUnchanged accepted over-cap working file")
	} else if !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Errorf("ManagedFileUnchanged error = %q, want cap detail", err.Error())
	}
	if _, err := ManagedFileBaseNeedsRepair(taskCtx, "Makefile"); err == nil {
		t.Fatal("ManagedFileBaseNeedsRepair accepted over-cap working file")
	} else if !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Errorf("ManagedFileBaseNeedsRepair error = %q, want cap detail", err.Error())
	}
}
