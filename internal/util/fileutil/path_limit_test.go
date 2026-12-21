// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"errors"
	"io"
	"io/fs"
	"math"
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

func TestSafeReadFileLimitZeroByteFile(t *testing.T) {
	dir := limitTestFile(t, "empty.txt", nil)
	got, err := SafeReadFileLimit(dir, "empty.txt", 1)
	if err != nil {
		t.Fatalf("SafeReadFileLimit error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("data = %q, want empty", got)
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

	data, err := readAllLimit(strings.NewReader("12345678"), "grow.txt", limit, limit)
	if err != nil || string(data) != "12345678" {
		t.Fatalf("at-cap read = %q, %v; want accepted", data, err)
	}

	data, err = readAllLimit(strings.NewReader("123456789"), "grow.txt", limit, limit)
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

	_, readErr := readAllLimit(errorReader{}, "fault.txt", limit, 0)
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

// zeroReader yields remaining zero bytes without holding the fixture in memory.
type zeroReader struct{ remaining int64 }

func (r *zeroReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = 0
	}
	r.remaining -= n
	return int(n), nil
}

// scriptedReader returns one queued read result per call.
type scriptedReader struct {
	steps []readResult
}

type readResult struct {
	data []byte
	err  error
}

func (r *scriptedReader) Read(p []byte) (int, error) {
	if len(r.steps) > 0 {
		step := &r.steps[0]
		if len(step.data) == 0 {
			err := step.err
			r.steps = r.steps[1:]
			return 0, err
		}
		n := copy(p, step.data)
		step.data = step.data[n:]
		if len(step.data) > 0 {
			return n, nil
		}
		err := step.err
		r.steps = r.steps[1:]
		return n, err
	}
	return 0, io.EOF
}

func TestSafeReadFileLimitSparseAcceptedAllocationBounded(t *testing.T) {
	const maxAcceptedAlloc = uint64(MaxInputBytes + MaxInputBytes/4)
	for _, size := range []int64{MaxInputBytes - 1, MaxInputBytes} {
		dir := t.TempDir()
		path := filepath.Join(dir, "sparse.bin")
		f, err := os.Create(path) //nolint:gosec // test-controlled temp path
		if err != nil {
			t.Fatalf("create sparse file: %v", err)
		}
		if err := f.Truncate(size); err != nil {
			_ = f.Close()
			t.Fatalf("truncate sparse file: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close sparse file: %v", err)
		}

		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		data, err := SafeReadFileLimit(dir, "sparse.bin", MaxInputBytes)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("size %d rejected: %v", size, err)
		}
		if int64(len(data)) != size {
			t.Fatalf("size %d read %d bytes", size, len(data))
		}
		if data[0] != 0 || data[len(data)-1] != 0 {
			t.Errorf("size %d sparse content is not zero", size)
		}
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > maxAcceptedAlloc {
			t.Errorf("size %d allocated %d bytes, want <= %d", size, allocated, maxAcceptedAlloc)
		}
	}
}

func TestReadAllLimitGrowthProbeAllocationBounded(t *testing.T) {
	const limit = int64(4 << 20)
	r := &zeroReader{remaining: limit + 1}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	data, err := readAllLimit(r, "grow.bin", limit, limit)
	runtime.ReadMemStats(&after)
	if data != nil {
		t.Errorf("growth rejection returned %d bytes, want nil", len(data))
	}
	var tooLarge *FileTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("growth error = %v, want *FileTooLargeError", err)
	}
	if tooLarge.Limit != limit || tooLarge.Observed != limit+1 {
		t.Errorf("FileTooLargeError = %+v, want limit=%d observed=%d", tooLarge, limit, limit+1)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > uint64(limit+limit/4) {
		t.Errorf("growth probe allocated %d bytes, want content-bounded", allocated)
	}
}

//nolint:cyclop // table-driven edge-case regression test
func TestReadAllLimitReaderAndHintEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    int64
		hint     int64
		input    string
		wantData string
	}{
		{name: "zero byte file", limit: 8, hint: 0, input: ""},
		{name: "negative hint", limit: 8, hint: -1, input: "abc", wantData: "abc"},
		{name: "hint over limit", limit: 5, hint: 100, input: "abc", wantData: "abc"},
		{name: "hint over platform int", limit: 5, hint: math.MaxInt64, input: "abc", wantData: "abc"},
		{name: "limit near max int64", limit: math.MaxInt64, hint: 1, input: "abc", wantData: "abc"},
		{name: "growth past hint", limit: 16, hint: 4, input: "123456789", wantData: "123456789"},
		{name: "shrink below hint", limit: 16, hint: 9, input: "1234", wantData: "1234"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readAllLimit(strings.NewReader(tc.input), "input.txt", tc.limit, tc.hint)
			if err != nil {
				t.Fatalf("readAllLimit error = %v", err)
			}
			if string(got) != tc.wantData {
				t.Errorf("data = %q, want %q", got, tc.wantData)
			}
		})
	}

	t.Run("no progress returns error", func(t *testing.T) {
		r := &scriptedReader{steps: make([]readResult, 101)}
		got, err := readAllLimit(r, "stalled.txt", 8, 8)
		if got != nil {
			t.Errorf("data = %q, want nil", got)
		}
		if !errors.Is(err, io.ErrNoProgress) {
			t.Errorf("error = %v, want io.ErrNoProgress", err)
		}
	})

	t.Run("short reads and zero progress", func(t *testing.T) {
		r := &scriptedReader{steps: []readResult{
			{},
			{data: []byte("ab")},
			{},
			{data: []byte("cd")},
			{},
		}}
		got, err := readAllLimit(r, "short.txt", 8, 3)
		if err != nil {
			t.Fatalf("readAllLimit error = %v", err)
		}
		if string(got) != "abcd" {
			t.Errorf("data = %q, want %q", got, "abcd")
		}
	})

	t.Run("n greater than zero with EOF", func(t *testing.T) {
		r := &scriptedReader{steps: []readResult{{data: []byte("abc"), err: io.EOF}}}
		got, err := readAllLimit(r, "eof.txt", 8, 0)
		if err != nil || string(got) != "abc" {
			t.Fatalf("readAllLimit = %q, %v; want accepted", got, err)
		}
	})

	t.Run("read error after partial bytes", func(t *testing.T) {
		readErr := errors.New("partial read failure")
		r := &scriptedReader{steps: []readResult{{data: []byte("ab"), err: readErr}}}
		got, err := readAllLimit(r, "partial.txt", 8, 8)
		if got != nil {
			t.Errorf("data = %q, want nil", got)
		}
		if !errors.Is(err, readErr) || errors.Is(err, ErrFileTooLarge) {
			t.Errorf("error = %v, want original read error", err)
		}
	})

	t.Run("read error on overflow probe", func(t *testing.T) {
		readErr := errors.New("probe read failure")
		r := &scriptedReader{steps: []readResult{
			{data: []byte("1234")},
			{data: []byte("5"), err: readErr},
		}}
		got, err := readAllLimit(r, "probe-error.txt", 4, 4)
		if got != nil {
			t.Errorf("data = %q, want nil", got)
		}
		if !errors.Is(err, readErr) || errors.Is(err, ErrFileTooLarge) {
			t.Errorf("error = %v, want original read error", err)
		}
	})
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
