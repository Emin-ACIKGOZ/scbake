// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// limitTestFile writes content inside a fresh temp directory and returns the
// directory and file name.
func limitTestFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return dir
}

//nolint:cyclop // assertion-heavy table regression test
func TestSafeReadFileLimitBoundaries(t *testing.T) {
	dir := limitTestFile(t, "data.txt", []byte("0123456789"))

	for _, tc := range []struct {
		name    string
		limit   int64
		wantErr bool
	}{
		{name: "below cap", limit: 11},
		{name: "exactly at cap", limit: 10},
		{name: "one byte over", limit: 9, wantErr: true},
		{name: "zero cap rejected", limit: 0, wantErr: true},
		{name: "negative cap rejected", limit: -1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SafeReadFileLimit(dir, "data.txt", tc.limit)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("SafeReadFileLimit(limit=%d) error = %v", tc.limit, err)
				}
				if string(got) != "0123456789" {
					t.Errorf("data = %q, want %q", got, "0123456789")
				}
				return
			}
			if err == nil {
				t.Fatalf("SafeReadFileLimit(limit=%d) accepted oversized input", tc.limit)
			}
			if got != nil {
				t.Errorf("rejected read returned %d bytes, want nil", len(got))
			}
			if tc.limit <= 0 {
				if errors.Is(err, ErrFileTooLarge) {
					t.Errorf("non-positive limit reported as too-large: %v", err)
				}
				return
			}
			var tooLarge *FileTooLargeError
			if !errors.As(err, &tooLarge) {
				t.Fatalf("error %T = %v, want *FileTooLargeError", err, err)
			}
			if !errors.Is(err, ErrFileTooLarge) {
				t.Errorf("errors.Is(%v, ErrFileTooLarge) = false", err)
			}
			if tooLarge.Path != "data.txt" || tooLarge.Limit != 9 || tooLarge.Observed != 10 {
				t.Errorf("FileTooLargeError = %+v, want path=data.txt limit=9 observed=10", tooLarge)
			}
			want := `input file "data.txt" exceeds maximum size of 9 bytes (observed at least 10 bytes)`
			if err.Error() != want {
				t.Errorf("error text = %q, want %q", err.Error(), want)
			}
		})
	}
}

// TestSafeReadFileLimitQuotesControlCharacters renders the typed error directly
// so control-character path quoting is verified on every platform, including
// Windows where such file names cannot be created. The actual filesystem
// control-name path is exercised in path_limit_unix_test.go.
func TestSafeReadFileLimitQuotesControlCharacters(t *testing.T) {
	err := &FileTooLargeError{
		Path:     "bad\x1b]0;x\x07.txt",
		Limit:    4,
		Observed: 5,
	}
	if !errors.Is(err, ErrFileTooLarge) {
		t.Error("FileTooLargeError does not unwrap to ErrFileTooLarge")
	}
	if strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("error leaked raw control bytes: %q", err.Error())
	}
	want := `input file "bad\x1b]0;x\a.txt" exceeds maximum size of 4 bytes (observed at least 5 bytes)`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestSafeReadFileLimitValidNameOverCapCrossPlatform(t *testing.T) {
	dir := limitTestFile(t, "valid-name.txt", []byte("12345"))
	_, err := SafeReadFileLimit(dir, "valid-name.txt", 4)
	if err == nil {
		t.Fatal("over-cap valid-name file was accepted")
	}
	var tooLarge *FileTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error = %v, want *FileTooLargeError", err)
	}
	want := `input file "valid-name.txt" exceeds maximum size of 4 bytes (observed at least 5 bytes)`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestSafeReadFileLimitMissingPreservesNotExist(t *testing.T) {
	dir := t.TempDir()
	for _, limit := range []int64{1, MaxInputBytes} {
		_, err := SafeReadFileLimit(dir, "missing.txt", limit)
		if err == nil {
			t.Fatalf("limit %d: missing file was accepted", limit)
		}
		if !errors.Is(err, fs.ErrNotExist) || !os.IsNotExist(err) {
			t.Errorf("limit %d: error = %v, want fs.ErrNotExist", limit, err)
		}
		var tooLarge *FileTooLargeError
		if errors.As(err, &tooLarge) {
			t.Errorf("limit %d: missing file reported as too large: %v", limit, err)
		}
	}
}

func TestSafeReadFileLimitSparseOversizedRejectedByStat(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "sparse.bin")
	f, err := os.Create(big) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create sparse file: %v", err)
	}
	if err := f.Truncate(MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate sparse file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close sparse file: %v", err)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, readErr := SafeReadFileLimit(dir, "sparse.bin", MaxInputBytes)
	runtime.ReadMemStats(&after)
	if readErr == nil {
		t.Fatal("sparse file at cap+1 was accepted")
	}
	var tooLarge *FileTooLargeError
	if !errors.As(readErr, &tooLarge) {
		t.Fatalf("error = %v, want *FileTooLargeError", readErr)
	}
	if tooLarge.Limit != MaxInputBytes || tooLarge.Observed != MaxInputBytes+1 {
		t.Errorf("FileTooLargeError = %+v, want limit=%d observed=%d", tooLarge, MaxInputBytes, MaxInputBytes+1)
	}
	const maxPathAndErrorAlloc = 64 << 10
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > maxPathAndErrorAlloc {
		t.Errorf("stat rejection allocated %d bytes, want only path/error overhead (no content allocation)", allocated)
	}
}

func TestReadAllLimitRejectsGrowthAndReadError(t *testing.T) {
	const limit = int64(8)

	data, err := readAllLimit(strings.NewReader("12345678"), "grow.txt", limit)
	if err != nil || string(data) != "12345678" {
		t.Fatalf("at-cap read = %q, %v; want accepted", data, err)
	}

	data, err = readAllLimit(strings.NewReader("123456789"), "grow.txt", limit)
	if data != nil {
		t.Errorf("growth rejection returned %d bytes, want nil", len(data))
	}
	var tooLarge *FileTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("growth error = %v, want *FileTooLargeError", err)
	}
	if tooLarge.Observed != limit+1 {
		t.Errorf("Observed = %d, want %d", tooLarge.Observed, limit+1)
	}

	_, readErr := readAllLimit(errorReader{}, "fault.txt", limit)
	if readErr == nil {
		t.Fatal("read error was swallowed as success")
	}
	if errors.Is(readErr, ErrFileTooLarge) {
		t.Errorf("read error misclassified as too-large: %v", readErr)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("injected read failure")
}

func TestSafeReadFileLimitRejectsNonRegularAndEscapingSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), DirPerms); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := SafeReadFileLimit(dir, "subdir", 1024); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("directory error = %v, want not-a-regular-file", err)
	}

	skipIfNoSymlinks(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if _, err := SafeReadFileLimit(dir, "link.txt", 1024); err == nil {
		t.Fatal("escaping symlink was accepted")
	}
}
