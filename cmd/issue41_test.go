// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"errors"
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

// TestIssue41CLI_PullPinWorkflow covers the secure bootstrap and enforcement
// workflow: first pull requires --sha256, mismatched content/pin is rejected
// before caching, matching pin is persisted and enforced, explicit pin rotation
// works, and template digest computes the same tree hash.
//
//nolint:cyclop // end-to-end CLI pin workflow assertion sequence
func TestIssue41CLI_PullPinWorkflow(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	home := t.TempDir()

	files := map[string]string{"makefile.tpl": "all:\n\t@echo pinned\n"}
	pin := templateTreeDigest(t, files)
	wrongPin := strings.Repeat("a", 64)
	if wrongPin == pin {
		t.Fatal("test digest unexpectedly equals fixture digest")
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(testutil.CreateTarGz(files))
	}))
	defer srv.Close()

	if err := executeCLI("template", "registry", "add", "local", srv.URL); err != nil {
		t.Fatalf("registry add: %v", err)
	}
	if err := executeCLI("template", "pull", "makefile", "--registry", "local"); err == nil ||
		!strings.Contains(err.Error(), "no trusted sha256 pin") ||
		!strings.Contains(err.Error(), "scbake template pin makefile --registry local --sha256 <digest>") ||
		strings.Contains(err.Error(), "template registry add") {
		t.Fatalf("unpinned pull error = %v, want actionable existing-registry pin guidance", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("unpinned pull made %d requests, want 0", requests.Load())
	}

	if err := executeCLI("template", "pull", "makefile", "--registry", "local", "--sha256", wrongPin); err == nil || !strings.Contains(err.Error(), "does not match pinned sha256") {
		t.Fatalf("wrong-pin pull error = %v, want mismatch rejection", err)
	}
	cacheDir := filepath.Join(registryCacheRoot(t), "local", "makefile")
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("rejected pull left cache behind: %v", err)
	}

	if err := executeCLI("template", "pull", "makefile", "--registry", "local", "--sha256", pin); err != nil {
		t.Fatalf("pinned pull: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests after first pinned pull = %d, want 2", requests.Load())
	}
	m, err := templateregistry.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if got := m.Get("local").Pins["makefile"]; got != pin {
		t.Fatalf("persisted pin = %q, want %q", got, pin)
	}

	if err := executeCLI("template", "pull", "makefile", "--registry", "local", "--sha256", wrongPin); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatch against stored pin error = %v, want rejection", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("rejected mismatched-pin pull made requests: %d", requests.Load())
	}

	// Explicit rotation updates the pin; the cached entry is then stale until
	// re-pulled against the new pin.
	rotated := templateTreeDigest(t, map[string]string{"makefile.tpl": "all:\n\t@echo rotated\n"})
	if err := executeCLI("template", "pin", "makefile", "--registry", "local", "--sha256", rotated); err != nil {
		t.Fatalf("template pin: %v", err)
	}
	m, _ = templateregistry.NewManager()
	if got := m.Get("local").Pins["makefile"]; got != rotated {
		t.Fatalf("rotated pin = %q, want %q", got, rotated)
	}

	// template digest computes the same trusted tree hash for a directory.
	tplDir := filepath.Join(home, "template-fixture")
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(tplDir, name)), 0o750); err != nil {
			t.Fatalf("MkdirAll fixture: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tplDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile fixture: %v", err)
		}
	}
	digestDir := tplDir
	out := captureStdout(t, func() {
		if err := executeCLI("template", "digest", digestDir); err != nil {
			t.Fatalf("template digest: %v", err)
		}
	})
	if strings.TrimSpace(out) != pin {
		t.Fatalf("template digest output = %q, want %q", strings.TrimSpace(out), pin)
	}
}

// TestIssue41CLI_AddWithPinBootstrap verifies registry add can preconfigure a
// trusted pin before any network pull.
func TestIssue41CLI_AddWithPinBootstrap(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	pin := strings.Repeat("b", 64)
	if err := executeCLI("template", "registry", "add", "local", "https://example.invalid", "--pin", "makefile="+pin); err != nil {
		t.Fatalf("registry add --pin: %v", err)
	}
	m, err := templateregistry.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if got := m.Get("local").Pins["makefile"]; got != pin {
		t.Fatalf("pin from add = %q, want %q", got, pin)
	}
	if err := executeCLI("template", "registry", "add", "bad", "https://example.invalid", "--pin", "makefile=nothex"); err == nil {
		t.Fatal("registry add accepted invalid --pin digest")
	}
}

type issue41FakePinManager struct {
	validateCalls int
	pinCalls      int
	validateErr   error
	pinErr        error
}

func (f *issue41FakePinManager) ValidatePin(_, _, _ string) error {
	f.validateCalls++
	return f.validateErr
}

func (f *issue41FakePinManager) Pin(_, _, _ string) error {
	f.pinCalls++
	return f.pinErr
}

// TestIssue41CLI_TemplatePinDryRunLeavesConfigUntouched verifies template pin
// --dry-run validates and previews without writing registries.json or creating
// lock/config side effects.
func TestIssue41CLI_TemplatePinDryRunLeavesConfigUntouched(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)

	if err := executeCLI("template", "registry", "add", "local", "https://example.invalid"); err != nil {
		t.Fatalf("registry add: %v", err)
	}
	configPath := registryConfigPath(t)
	before, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
	if err != nil {
		t.Fatalf("reading config before dry-run: %v", err)
	}
	pin := strings.Repeat("c", 64)
	out := captureStdout(t, func() {
		if err := executeCLI("template", "pin", "makefile", "--registry", "local", "--sha256", pin, "--dry-run"); err != nil {
			t.Fatalf("template pin --dry-run: %v", err)
		}
	})
	if !strings.Contains(out, `Would pin template "makefile"`) || !strings.Contains(out, pin) {
		t.Fatalf("dry-run output = %q, want Would pin preview", out)
	}
	after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
	if err != nil {
		t.Fatalf("reading config after dry-run: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("template pin --dry-run modified registries.json:\nbefore=%s\nafter=%s", before, after)
	}
	m, err := templateregistry.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if got := m.Get("local").Pins["makefile"]; got != "" {
		t.Fatalf("dry-run persisted pin %q", got)
	}
}

// TestIssue41CLI_TemplatePinDurabilityWarningIsSuccess verifies a committed
// DurabilityWarning from Manager.Pin is reported on stderr while the command
// still succeeds and prints the success line.
func TestIssue41CLI_TemplatePinDurabilityWarningIsSuccess(t *testing.T) {
	fake := &issue41FakePinManager{
		pinErr: &templateregistry.DurabilityWarning{
			Path: "/tmp/registries.json",
			Err:  errors.New("sync boom"),
		},
	}
	pin := strings.Repeat("d", 64)
	var runErr error
	stderr := captureStderr(t, func() {
		runErr = runTemplatePin(fake, "local", "makefile", pin, false)
	})
	if runErr != nil {
		t.Fatalf("runTemplatePin returned %v for committed warning, want success", runErr)
	}
	if fake.pinCalls != 1 || fake.validateCalls != 0 {
		t.Fatalf("calls pin=%d validate=%d, want 1/0", fake.pinCalls, fake.validateCalls)
	}
	for _, want := range []string{"Warning:", "updated", "sync boom"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q: %q", want, stderr)
		}
	}
}

// TestIssue41CLI_TemplatePinDryRunUsesValidateOnly verifies the dry-run branch
// calls validation only and never Pin.
func TestIssue41CLI_TemplatePinDryRunUsesValidateOnly(t *testing.T) {
	fake := &issue41FakePinManager{}
	pin := strings.Repeat("e", 64)
	if err := runTemplatePin(fake, "local", "makefile", pin, true); err != nil {
		t.Fatalf("runTemplatePin dry-run: %v", err)
	}
	if fake.validateCalls != 1 || fake.pinCalls != 0 {
		t.Fatalf("calls validate=%d pin=%d, want 1/0", fake.validateCalls, fake.pinCalls)
	}
}

// TestIssue41CLI_TemplateDigestRejectsUnusableInputs verifies the CLI rejects
// regular files and empty directories instead of printing unusable digests.
func TestIssue41CLI_TemplateDigestRejectsUnusableInputs(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	base := t.TempDir()
	filePath := filepath.Join(base, "Cargo.toml")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	emptyDir := filepath.Join(base, "empty")
	if err := os.MkdirAll(emptyDir, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := executeCLI("template", "digest", filePath); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("regular-file digest error = %v, want not a directory", err)
	}
	if err := executeCLI("template", "digest", emptyDir); err == nil || !strings.Contains(err.Error(), "no regular files") {
		t.Errorf("empty-dir digest error = %v, want no regular files", err)
	}
}

type issue41FakePullManager struct {
	registries []templateregistry.Registry
	fetched    bool
	err        error
	calls      int
}

func (f *issue41FakePullManager) PullContextWithDigest(_ context.Context, _, _, _ string) (bool, error) {
	f.calls++
	return f.fetched, f.err
}

func (f *issue41FakePullManager) List() []templateregistry.Registry {
	return f.registries
}

// TestIssue41CLI_PullDurabilityWarningReportsPulled verifies a fresh pull with
// a committed DurabilityWarning still prints Pulled (not up to date/cached),
// reports the warning on stderr, and exits successfully for both explicit and
// all-registries paths.
func TestIssue41CLI_PullDurabilityWarningReportsPulled(t *testing.T) {
	pin := strings.Repeat("f", 64)
	cases := []struct {
		name         string
		registryName string
		registries   []templateregistry.Registry
	}{
		{name: "explicit registry", registryName: "local"},
		{
			name:         "registry scan",
			registryName: "",
			registries:   []templateregistry.Registry{{Name: "local", URL: "https://example.invalid"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &issue41FakePullManager{
				registries: tc.registries,
				fetched:    true,
				err: &templateregistry.DurabilityWarning{
					Path: "/tmp/registries.json",
					Err:  errors.New("sync boom"),
				},
			}
			var runErr error
			var stderr string
			stdout := captureStdout(t, func() {
				stderr = captureStderr(t, func() {
					runErr = runTemplatePull(context.Background(), fake, "makefile", pin, tc.registryName)
				})
			})
			if runErr != nil {
				t.Fatalf("runTemplatePull returned %v for committed warning, want success", runErr)
			}
			if fake.calls != 1 {
				t.Fatalf("pull calls = %d, want 1", fake.calls)
			}
			if !strings.Contains(stdout, `Pulled template "makefile" from registry "local"`) {
				t.Fatalf("stdout = %q, want Pulled confirmation", stdout)
			}
			if strings.Contains(stdout, "up to date") || strings.Contains(stdout, "cached") {
				t.Fatalf("stdout falsely reports cached pull: %q", stdout)
			}
			for _, want := range []string{"Warning:", "updated", "sync boom"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr missing %q: %q", want, stderr)
				}
			}
		})
	}
}
