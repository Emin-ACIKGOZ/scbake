// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/testutil"
	"strings"
	"sync/atomic"
	"testing"
)

// TestTemplatePullDryRunMakesNoRequestOrCache is a regression test for #254: a
// dry-run pull must not contact the registry or create any cache entry, and it
// must report the template and redacted source URL it would fetch.
func TestTemplatePullDryRunMakesNoRequestOrCache(t *testing.T) { //nolint:cyclop // assertion-heavy regression test
	cases := []struct {
		name string
		args []string
	}{
		{
			name: "explicit registry",
			args: []string{"template", "pull", "go", "--registry", "acme", "--dry-run"},
		},
		{
			name: "registry scan",
			args: []string{"template", "pull", "go", "--dry-run"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)

			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				_, _ = w.Write(testutil.CreateTarGz(map[string]string{"main.go.tpl": "package main"}))
			}))
			defer srv.Close()

			m, err := templateregistry.NewManager()
			if err != nil {
				t.Fatalf("NewManager failed: %v", err)
			}
			files := map[string]string{"main.go.tpl": "package main"}
			pin := templateTreeDigest(t, files)
			if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go": pin}); err != nil {
				t.Fatalf("AddWithPins failed: %v", err)
			}
			// Resolve the config path through production's os.UserConfigDir
			// helper, not XDG alone, so the assertion runs on every OS.
			configPath := registryConfigPath(t)
			before, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading seeded config: %v", err)
			}
			if len(before) == 0 {
				t.Fatal("seeded registry config is empty")
			}

			cacheRoot := registryCacheRoot(t)
			if err := os.RemoveAll(cacheRoot); err != nil {
				t.Fatalf("clearing cache root: %v", err)
			}

			var runErr error
			out := captureStdout(t, func() {
				runErr = executeCLI(tc.args...)
			})
			if runErr != nil {
				t.Fatalf("pull dry run = %v, want nil", runErr)
			}
			if got := requests.Load(); got != 0 {
				t.Errorf("pull dry run made %d HTTP request(s), want 0", got)
			}
			if _, err := os.Stat(cacheRoot); !os.IsNotExist(err) {
				t.Errorf("pull dry run created cache root %s (stat err: %v)", cacheRoot, err)
			}
			cachePath := filepath.Join(cacheRoot, "acme", "go")
			if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
				t.Errorf("pull dry run created cache entry %s (stat err: %v)", cachePath, err)
			}
			if !strings.Contains(out, `Would pull template "go" from registry "acme"`) {
				t.Errorf("pull dry-run output = %q, want the planned fetch", out)
			}
			if !strings.Contains(out, srv.URL) {
				t.Errorf("pull dry-run output = %q, want source URL %q", out, srv.URL)
			}
			if strings.Contains(out, "Pulled template") {
				t.Errorf("pull dry-run output claims a pull happened: %q", out)
			}

			after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading config after dry run: %v", err)
			}
			if len(after) == 0 || string(after) != string(before) {
				t.Errorf("pull dry run changed registries.json:\nbefore=%s\nafter=%s", before, after)
			}
		})
	}
}

// TestTemplatePullDryRunReportsCachedEntry verifies that a valid cached entry is
// reported without a network request or cache rewrite.
func TestTemplatePullDryRunReportsCachedEntry(t *testing.T) { //nolint:cyclop // assertion-heavy regression test
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(testutil.CreateTarGz(map[string]string{"main.go.tpl": "package main"}))
	}))
	defer srv.Close()

	m, err := templateregistry.NewManager()
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	pin := templateTreeDigest(t, map[string]string{"main.go.tpl": "package main"})
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go": pin}); err != nil {
		t.Fatalf("AddWithPins failed: %v", err)
	}
	if err := executeCLI("template", "pull", "go", "--registry", "acme"); err != nil {
		t.Fatalf("seeding cache failed: %v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("seed pull made %d requests, want 1", got)
	}
	cached := filepath.Join(registryCacheRoot(t), "acme", "go", "main.go.tpl")
	before, err := os.ReadFile(cached) //nolint:gosec // test-controlled cache path
	if err != nil {
		t.Fatalf("reading cached file: %v", err)
	}
	if len(before) == 0 {
		t.Fatal("cached file is empty")
	}

	resetFlags()
	var runErr error
	out := captureStdout(t, func() {
		runErr = executeCLI("template", "pull", "go", "--registry", "acme", "--dry-run")
	})
	if runErr != nil {
		t.Fatalf("cached pull dry run = %v, want nil", runErr)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("cached pull dry run made %d total requests, want 1", got)
	}
	if !strings.Contains(out, `Would reuse cached template "go" from registry "acme"`) {
		t.Errorf("cached dry-run output = %q, want the cache reuse preview", out)
	}
	after, err := os.ReadFile(cached) //nolint:gosec // test-controlled cache path
	if err != nil {
		t.Fatalf("reading cached file after dry run: %v", err)
	}
	if string(after) != string(before) {
		t.Errorf("cached pull dry run rewrote cache content")
	}
}

func clearConfiguredPins(t *testing.T) {
	t.Helper()
	configPath := registryConfigPath(t)
	raw, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
	if err != nil {
		t.Fatalf("reading registry config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parsing registry config: %v", err)
	}
	regs, ok := doc["registries"].([]any)
	if !ok {
		t.Fatalf("registry config missing registries array: %s", raw)
	}
	for _, entry := range regs {
		if reg, ok := entry.(map[string]any); ok {
			delete(reg, "pins")
		}
	}
	updated, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshaling registry config: %v", err)
	}
	if err := os.WriteFile(configPath, updated, 0o600); err != nil {
		t.Fatalf("writing registry config: %v", err)
	}
}

// TestTemplatePullDryRunDisclosesPendingCachedPin verifies a cached dry run
// with a newly supplied --sha256 reports the would-pin config update without
// writing registries.json (explicit and scan paths), and the real cached pull
// records the pin while accurately reporting cached reuse.
//
//nolint:cyclop // assertion-heavy dry-run/real cached pin workflow
func TestTemplatePullDryRunDisclosesPendingCachedPin(t *testing.T) {
	files := map[string]string{"main.go.tpl": "package main"}
	pin := templateTreeDigest(t, files)
	cases := []struct {
		name string
		args []string
	}{
		{
			name: "explicit registry",
			args: []string{"template", "pull", "go", "--registry", "acme", "--sha256", pin, "--dry-run"},
		},
		{
			name: "registry scan",
			args: []string{"template", "pull", "go", "--sha256", pin, "--dry-run"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)

			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				_, _ = w.Write(testutil.CreateTarGz(files))
			}))
			defer srv.Close()
			m, err := templateregistry.NewManager()
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{"go": pin}); err != nil {
				t.Fatalf("AddWithPins: %v", err)
			}
			if err := m.Pull("acme", "go"); err != nil {
				t.Fatalf("seeding cache: %v", err)
			}
			if requests.Load() != 1 {
				t.Fatalf("seed requests = %d, want 1", requests.Load())
			}
			clearConfiguredPins(t)
			configPath := registryConfigPath(t)
			before, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading config before dry-run: %v", err)
			}

			var runErr error
			out := captureStdout(t, func() {
				runErr = executeCLI(tc.args...)
			})
			if runErr != nil {
				t.Fatalf("cached pin dry run: %v", runErr)
			}
			if requests.Load() != 1 {
				t.Fatalf("dry run made network request: %d", requests.Load())
			}
			if !strings.Contains(out, `Would reuse cached template "go" from registry "acme"`) {
				t.Errorf("dry-run output missing cache reuse: %q", out)
			}
			if !strings.Contains(out, `Would pin template "go" in registry "acme" to sha256 `+pin) {
				t.Errorf("dry-run output missing pending pin disclosure: %q", out)
			}
			after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading config after dry-run: %v", err)
			}
			if string(after) != string(before) {
				t.Fatalf("dry run changed registries.json:\nbefore=%s\nafter=%s", before, after)
			}

			// Real cached pull persists the pin without downloading.
			resetFlags()
			realOut := captureStdout(t, func() {
				if err := executeCLI("template", "pull", "go", "--registry", "acme", "--sha256", pin); err != nil {
					t.Fatalf("real cached pull: %v", err)
				}
			})
			if requests.Load() != 1 {
				t.Fatalf("real cached pull made network request: %d", requests.Load())
			}
			if !strings.Contains(realOut, `Template "go" from registry "acme" is up to date (cached)`) {
				t.Errorf("real cached pull output = %q, want cached confirmation", realOut)
			}
			reloaded, err := templateregistry.NewManager()
			if err != nil {
				t.Fatalf("NewManager after real pull: %v", err)
			}
			if got := reloaded.Get("acme").Pins["go"]; got != pin {
				t.Fatalf("real cached pull persisted pin = %q, want %q", got, pin)
			}

			// Once stored, dry-run no longer advertises a pin write.
			resetFlags()
			storedOut := captureStdout(t, func() {
				if err := executeCLI(tc.args...); err != nil {
					t.Fatalf("dry run with stored pin: %v", err)
				}
			})
			if strings.Contains(storedOut, "Would pin template") {
				t.Errorf("dry run with stored pin falsely advertises pin install: %q", storedOut)
			}
		})
	}
}
