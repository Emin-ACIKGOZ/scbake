// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/internal/util"
)

// TestIssue257ParseErrorNamesConfigPath is a regression test for #257: a parse
// failure must name the sanitized config file at the start of the error.
func TestIssue257ParseErrorNamesConfigPath(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "registries.json")
	if err := os.WriteFile(configPath, []byte("{bad\n"), 0o600); err != nil {
		t.Fatalf("writing malformed registry config: %v", err)
	}
	m := NewManagerWithPaths(configPath, t.TempDir())
	err := m.load()
	if err == nil {
		t.Fatal("load() = nil, want a parse error")
	}
	wantPrefix := "parsing registry config " + util.Sanitize(configPath) + ":"
	if !strings.HasPrefix(err.Error(), wantPrefix) {
		t.Errorf("load() error = %q, want prefix %q", err, wantPrefix)
	}
	if got := strings.Count(err.Error(), configPath); got != 1 {
		t.Errorf("load() error = %q, want config path %q exactly once, got %d", err, configPath, got)
	}
}

// TestIssue257ReadErrorNamesConfigPathOnce covers the non-parse load failure:
// the underlying PathError already names the config path, so the wrapper must
// not duplicate it.
func TestIssue257ReadErrorNamesConfigPathOnce(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "registries.json")
	if err := os.Mkdir(configPath, 0o750); err != nil {
		t.Fatalf("creating directory at registry config path: %v", err)
	}
	m := NewManagerWithPaths(configPath, t.TempDir())
	err := m.load()
	if err == nil {
		t.Fatal("load() = nil, want a read error")
	}
	const wantPrefix = "reading registry config: "
	if !strings.HasPrefix(err.Error(), wantPrefix) {
		t.Errorf("load() error = %q, want prefix %q", err, wantPrefix)
	}
	if got := strings.Count(err.Error(), configPath); got != 1 {
		t.Errorf("load() error = %q, want config path %q exactly once, got %d", err, configPath, got)
	}
}

// TestIssue257LoadErrorSanitizesConfigPath checks both load-error branches
// escape control characters in the configured file path.
func TestIssue257LoadErrorSanitizesConfigPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot contain control characters")
	}
	base := filepath.Join(t.TempDir(), "config\x1b")
	if err := os.MkdirAll(base, 0o750); err != nil {
		t.Fatalf("creating control-character config directory: %v", err)
	}

	t.Run("parse", func(t *testing.T) {
		configPath := filepath.Join(base, "registries.json")
		if err := os.WriteFile(configPath, []byte("{bad\n"), 0o600); err != nil {
			t.Fatalf("writing malformed registry config: %v", err)
		}
		err := NewManagerWithPaths(configPath, t.TempDir()).load()
		if err == nil {
			t.Fatal("load() = nil, want a parse error")
		}
		wantPrefix := "parsing registry config " + util.Sanitize(configPath) + ":"
		if !strings.HasPrefix(err.Error(), wantPrefix) {
			t.Errorf("load() error = %q, want prefix %q", err, wantPrefix)
		}
		assertIssue257SanitizedPath(t, err.Error(), configPath)
	})

	t.Run("read", func(t *testing.T) {
		configPath := filepath.Join(base, "unreadable", "registries.json")
		if err := os.MkdirAll(configPath, 0o750); err != nil {
			t.Fatalf("creating directory at registry config path: %v", err)
		}
		err := NewManagerWithPaths(configPath, t.TempDir()).load()
		if err == nil {
			t.Fatal("load() = nil, want a read error")
		}
		if !strings.HasPrefix(err.Error(), "reading registry config: ") {
			t.Errorf("load() error = %q, want read-error prefix", err)
		}
		assertIssue257SanitizedPath(t, err.Error(), configPath)
	})
}

func assertIssue257SanitizedPath(t *testing.T, message, configPath string) {
	t.Helper()
	if strings.ContainsRune(message, '\x1b') {
		t.Errorf("error contains a raw ESC byte: %q", message)
	}
	if strings.Contains(message, configPath) {
		t.Errorf("error contains the raw control-character path %q: %q", configPath, message)
	}
	sanitized := util.Sanitize(configPath)
	if !strings.Contains(message, sanitized) {
		t.Errorf("error = %q, want sanitized path %q", message, sanitized)
	}
	if got := strings.Count(message, sanitized); got != 1 {
		t.Errorf("error = %q, want sanitized path %q exactly once, got %d", message, sanitized, got)
	}
}
