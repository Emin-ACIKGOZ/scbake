// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

func TestReadBaseShadowRejectsOverCapBase(t *testing.T) {
	root := t.TempDir()
	basePath := filepath.Join(root, BaseShadowRelPath("Makefile"))
	if err := os.MkdirAll(filepath.Dir(basePath), 0o750); err != nil {
		t.Fatalf("mkdir base dir: %v", err)
	}
	f, err := os.Create(basePath) //nolint:gosec // test temp path
	if err != nil {
		t.Fatalf("create base: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate base: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close base: %v", err)
	}

	_, err = ReadBaseShadow(root, "Makefile")
	if err == nil {
		t.Fatal("ReadBaseShadow accepted over-cap base")
	}
	if !errors.Is(err, fileutil.ErrFileTooLarge) {
		t.Errorf("error = %v, want ErrFileTooLarge", err)
	}
	want := fmt.Sprintf(`input file %q exceeds maximum size of %d bytes (observed at least %d bytes)`,
		BaseShadowRelPath("Makefile"), fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err.Error(), want)
	}
}
