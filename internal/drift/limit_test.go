// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package drift

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"scbake/pkg/tasks"
)

func tasksBaseShadowPath(key string) string { return tasks.BaseShadowRelPath(key) }

// hashZeroBytes returns the raw SHA-256 of size zero bytes without allocating
// the whole fixture in memory. NUL-bearing content hashes byte-exactly.
func hashZeroBytes(size int64) string {
	h := sha256.New()
	buf := make([]byte, 32*1024)
	for size > 0 {
		n := int64(len(buf))
		if n > size {
			n = size
		}
		_, _ = h.Write(buf[:n])
		size -= n
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeSparseFile creates a regular file of size zero bytes with holes.
func writeSparseFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatalf("truncate %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", path, err)
	}
}

func TestDetectAtCapAcceptedForWorkingAndBase(t *testing.T) {
	for _, size := range []int64{fileutil.MaxInputBytes - 1, fileutil.MaxInputBytes} {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			root := t.TempDir()
			zerosHash := hashZeroBytes(size)
			writeSparseFile(t, filepath.Join(root, "work.bin"), size)
			writeSparseFile(t, filepath.Join(root, tasksBaseShadowPath("work.bin")), size)
			m := &types.Manifest{ManagedFiles: map[string]string{"work.bin": zerosHash}}

			findings, err := Detect(m, root)
			if err != nil {
				t.Fatalf("Detect at cap size %d failed: %v", size, err)
			}
			if len(findings) != 0 {
				t.Fatalf("Detect at cap size %d findings = %+v, want clean", size, findings)
			}
		})
	}
}

//nolint:cyclop // assertion-heavy table regression test
func TestDetectRejectsOverCapWorkingBaseAndLegacy(t *testing.T) {
	const over = fileutil.MaxInputBytes + 1

	t.Run("working", func(t *testing.T) {
		root := t.TempDir()
		writeSparseFile(t, filepath.Join(root, "a.txt"), over)
		m := &types.Manifest{ManagedFiles: map[string]string{"a.txt": "deadbeef"}}

		findings, err := Detect(m, root)
		if err == nil {
			t.Fatal("over-cap working file reported success")
		}
		if findings != nil {
			t.Errorf("findings = %+v, want nil on fail-closed error", findings)
		}
		want := fmt.Sprintf("inspecting managed file %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
			"a.txt", "a.txt", fileutil.MaxInputBytes, over)
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("committed base", func(t *testing.T) {
		root := t.TempDir()
		content := []byte("clean\n")
		mustWrite(t, filepath.Join(root, "a.txt"), content)
		writeSparseFile(t, filepath.Join(root, tasksBaseShadowPath("a.txt")), over)
		m := &types.Manifest{ManagedFiles: map[string]string{"a.txt": hashOf(content)}}

		findings, err := Detect(m, root)
		if err == nil {
			t.Fatal("over-cap committed base reported success")
		}
		if findings != nil {
			t.Errorf("findings = %+v, want nil on fail-closed error", findings)
		}
		want := fmt.Sprintf("inspecting committed base for %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
			"a.txt", tasksBaseShadowPath("a.txt"), fileutil.MaxInputBytes, over)
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("legacy working probe", func(t *testing.T) {
		root := t.TempDir()
		writeSparseFile(t, filepath.Join(root, "svc", "a.txt"), over)
		m := &types.Manifest{
			Projects:     []types.Project{{Path: "svc"}},
			ManagedFiles: map[string]string{"a.txt": hashZeroBytes(over)},
		}

		findings, err := Detect(m, root)
		if err == nil {
			t.Fatal("over-cap legacy working file was swallowed as Missing/clean")
		}
		if findings != nil {
			t.Errorf("findings = %+v, want nil on fail-closed error", findings)
		}
		want := fmt.Sprintf("inspecting managed file %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
			"a.txt", filepath.Join("svc", "a.txt"), fileutil.MaxInputBytes, over)
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("legacy probe missing still skips to Missing", func(t *testing.T) {
		root := t.TempDir()
		m := &types.Manifest{
			Projects:     []types.Project{{Path: "svc"}},
			ManagedFiles: map[string]string{"a.txt": hashZeroBytes(1)},
		}
		findings, err := Detect(m, root)
		if err != nil {
			t.Fatalf("legacy missing probe returned error: %v", err)
		}
		sawMissing := false
		for _, f := range findings {
			if f.Path == "a.txt" && f.Kind == Missing {
				sawMissing = true
			}
		}
		if !sawMissing {
			t.Fatalf("legacy missing probe findings = %+v, want Missing", findings)
		}
	})

	t.Run("legacy probe within cap still resolves", func(t *testing.T) {
		root := t.TempDir()
		content := []byte("legacy ok\n")
		mustWrite(t, filepath.Join(root, "svc", "a.txt"), content)
		m := &types.Manifest{
			Projects:     []types.Project{{Path: "svc"}},
			ManagedFiles: map[string]string{"a.txt": hashOf(content)},
		}
		findings, err := Detect(m, root)
		if err != nil {
			t.Fatalf("legacy within-cap probe error: %v", err)
		}
		if len(findings) != 0 {
			t.Fatalf("legacy within-cap probe findings = %+v, want clean", findings)
		}
	})
}

func TestDetectOverCapControlKeySanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot contain control characters")
	}
	root := t.TempDir()
	name := "bad\x1b]0;x\x07.txt"
	writeSparseFile(t, filepath.Join(root, name), fileutil.MaxInputBytes+1)
	m := &types.Manifest{ManagedFiles: map[string]string{name: "deadbeef"}}

	_, err := Detect(m, root)
	if err == nil {
		t.Fatal("over-cap control-key file reported success")
	}
	if strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("error leaked raw control bytes: %q", err.Error())
	}
	for _, want := range []string{"exceeds maximum size", "67108864", "67108865"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err.Error(), want)
		}
	}
}
