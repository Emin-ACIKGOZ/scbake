// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package fileutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSafeReadFileLimitFIFORejected(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "managed.txt"), 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	_, err := runFileOp(t, "SafeReadFileLimit", func() ([]byte, error) {
		return SafeReadFileLimit(dir, "managed.txt", MaxInputBytes)
	})
	if err == nil {
		t.Fatal("SafeReadFileLimit accepted a FIFO")
	}
	if !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("error = %v, want it to mention %q", err, "not a regular file")
	}
}

// TestSafeReadFileLimitQuotesControlCharactersFile exercises the real
// filesystem path with control characters on platforms that allow such names.
func TestSafeReadFileLimitQuotesControlCharactersFile(t *testing.T) {
	dir := t.TempDir()
	name := "bad\x1b]0;x\x07.txt"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("12345"), 0o600); err != nil {
		t.Fatalf("write control-name fixture: %v", err)
	}

	_, err := SafeReadFileLimit(dir, name, 4)
	if err == nil {
		t.Fatal("over-cap control-name file was accepted")
	}
	var tooLarge *FileTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error = %v, want *FileTooLargeError", err)
	}
	if tooLarge.Path != name {
		t.Errorf("FileTooLargeError.Path = %q, want %q", tooLarge.Path, name)
	}
	if strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("error leaked raw control bytes: %q", err.Error())
	}
	for _, want := range []string{`"bad\x1b]0;x\a.txt"`, "maximum size of 4 bytes", "observed at least 5 bytes"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err.Error(), want)
		}
	}
}
