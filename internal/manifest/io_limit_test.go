// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
)

// writePaddedManifest writes a valid manifest of exactly size bytes inside dir.
//
//nolint:cyclop // assertion-heavy table regression test
func writePaddedManifest(t *testing.T, dir string, size int64) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, fileutil.ManifestFileName)) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create padded manifest: %v", err)
	}
	header := []byte("# scbake test manifest padding\n")
	if _, err := f.Write(header); err != nil {
		_ = f.Close()
		t.Fatalf("write manifest header: %v", err)
	}
	remaining := size - int64(len(header))
	if remaining > 0 {
		// Comments keep the TOML valid while occupying the exact byte budget.
		line := []byte(strings.Repeat("#", 1023) + "\n")
		chunk := bytes.Repeat(line, 64) // 65,536 bytes of comment lines
		for remaining > 0 {
			n := int64(len(chunk))
			if n > remaining {
				chunk = bytes.Repeat([]byte("#"), int(remaining))
				if err := writeAll(f, chunk); err != nil {
					_ = f.Close()
					t.Fatalf("write manifest padding: %v", err)
				}
				break
			}
			if err := writeAll(f, chunk); err != nil {
				_ = f.Close()
				t.Fatalf("write manifest padding: %v", err)
			}
			remaining -= n
		}
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close padded manifest: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, fileutil.ManifestFileName))
	if err != nil {
		t.Fatalf("stat padded manifest: %v", err)
	}
	if info.Size() != size {
		t.Fatalf("padded manifest size = %d, want %d", info.Size(), size)
	}
}

func writeAll(f *os.File, data []byte) error {
	for len(data) > 0 {
		n, err := f.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func TestLoadWithOptionsManifestSizeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int64
	}{
		{name: "cap minus one", size: fileutil.MaxInputBytes - 1},
		{name: "exactly at cap", size: fileutil.MaxInputBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePaddedManifest(t, dir, tc.size)
			m, root, err := Load(dir)
			if err != nil {
				t.Fatalf("Load at size %d failed: %v", tc.size, err)
			}
			if root != dir {
				t.Errorf("root = %q, want %q", root, dir)
			}
			if m.SbakeVersion != DefaultSbakeVersion {
				t.Errorf("SbakeVersion = %q, want %q", m.SbakeVersion, DefaultSbakeVersion)
			}
		})
	}
}

func TestLoadWithOptionsRejectsOverCapManifestBeforeDecode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileutil.ManifestFileName)
	f, err := os.Create(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create oversized manifest: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized manifest: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close oversized manifest: %v", err)
	}

	_, _, err = Load(dir)
	if err == nil {
		t.Fatal("Load accepted a manifest at cap+1")
	}
	if strings.Contains(err.Error(), "failed to decode manifest") {
		t.Fatalf("over-cap manifest reached TOML decode: %v", err)
	}
	want := fmt.Sprintf("failed to read manifest %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
		path, fileutil.ManifestFileName, fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestLoadWithOptionsOverCapControlPathSanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot contain ESC/BEL control characters")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "root\x1b]0;x\x07")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatalf("mkdir control path: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, fileutil.ManifestFileName)) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create manifest: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate manifest: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close manifest: %v", err)
	}

	// Use the error display path directly so the test also exercises the same
	// sanitization invariant on platforms where the directory cannot exist.
	_, _, err = Load(dir)
	if err == nil {
		t.Fatal("Load accepted over-cap manifest under control-character root")
	}
	if strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("error leaked raw control bytes: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Errorf("error = %q, want too-large detail", err.Error())
	}
}
