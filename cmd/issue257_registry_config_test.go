// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/filesystem/transaction"
	"scbake/internal/testutil"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

const (
	issue257BuiltinEditorconfig = "# EditorConfig is awesome: https://EditorConfig.org\nroot = true\n"
	issue257RegistryMarker      = "# REGISTRY OVERRIDE\n"
)

func writeIssue257CorruptConfig(t *testing.T) string {
	t.Helper()
	configPath := registryConfigPath(t)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o750); err != nil {
		t.Fatalf("creating registry config dir: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("{bad\n"), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing corrupt registry config: %v", err)
	}
	return configPath
}

func writeIssue257Manifest(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, fileutil.ManifestFileName), []byte(body), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing registry test manifest: %v", err)
	}
}

// writeIssue257DeadJournal installs an uncommitted journal owned by a PID that
// cannot be running, so the project is in the needs-recovery state.
func writeIssue257DeadJournal(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, fileutil.InternalDir, fileutil.TmpDir, "tx-999999")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir pending transaction: %v", err)
	}
	header := []byte(`{"version":2,"pid":1073741824}` + "\n")
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), header, 0o600); err != nil {
		t.Fatalf("write pending journal: %v", err)
	}
}

func requireIssue257Error(t *testing.T, err error, configPath string) {
	t.Helper()
	if err == nil {
		t.Fatal("command = nil, want corrupt registry config failure")
	}
	for _, want := range []string{configPath, "--ignore-registry-config", "registry template overrides disabled"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("command error = %q, want it to contain %q", err, want)
		}
	}
}

// TestIssue257CorruptConfigBlocksRegistryCapableRuns is the cmd-layer regression
// for #257: new, apply, update, and drift --repair must fail when their
// selection could resolve registry overrides.
func TestIssue257CorruptConfigBlocksRegistryCapableRuns(t *testing.T) {
	const editorManifest = "scbake_version = \"v1.0.0\"\n\n[[templates]]\nname = \"editorconfig\"\npath = \".\"\n"
	cases := []struct {
		name  string
		args  []string
		setup func(*testing.T, string)
		check func(*testing.T, string)
	}{
		{
			name: "new",
			args: []string{"new", "demo", "--with", "editorconfig"},
			check: func(t *testing.T, root string) {
				if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
					t.Errorf("failed new left a project directory: %v", err)
				}
			},
		},
		{
			name: "apply",
			args: []string{"apply", "--with", "editorconfig", "."},
			check: func(t *testing.T, root string) {
				if _, err := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(err) {
					t.Errorf("failed apply wrote .editorconfig: %v", err)
				}
			},
		},
		{
			name: "new dry-run",
			args: []string{"new", "demo", "--with", "editorconfig", "--dry-run"},
			check: func(t *testing.T, root string) {
				if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
					t.Errorf("failed new dry run created a project directory: %v", err)
				}
			},
		},
		{
			name: "update",
			args: []string{"update", "."},
			setup: func(t *testing.T, root string) {
				writeIssue257Manifest(t, root, editorManifest)
			},
			check: func(t *testing.T, root string) {
				if _, err := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(err) {
					t.Errorf("failed update wrote .editorconfig: %v", err)
				}
			},
		},
		{
			name: "drift repair",
			args: []string{"drift", "--repair", "."},
			setup: func(t *testing.T, root string) {
				writeIssue257Manifest(t, root, editorManifest)
			},
			check: func(t *testing.T, root string) {
				if _, err := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(err) {
					t.Errorf("failed drift repair wrote .editorconfig: %v", err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)
			configPath := writeIssue257CorruptConfig(t)
			root := t.TempDir()
			t.Chdir(root)
			if tc.setup != nil {
				tc.setup(t, root)
			}

			err := executeCLI(tc.args...)
			requireIssue257Error(t, err, configPath)
			tc.check(t, root)
		})
	}
}

// TestIssue257ApplyPreflightPrecedesCorruptConfig verifies apply reports an
// interrupted transaction or selection/compatibility error before a corrupt
// registry config, without writing or warning about the config.
func TestIssue257ApplyPreflightPrecedesCorruptConfig(t *testing.T) { //nolint:cyclop // ordering matrix with per-case error assertions
	const projectManifest = "scbake_version = \"v1.0.0\"\n\n[[projects]]\nname = \"api\"\npath = \".\"\nlanguage = \"go\"\n"
	cases := []struct {
		name     string
		args     []string
		pending  bool
		wantErr  error
		wantText string
	}{
		{
			name:     "pending transaction real",
			args:     []string{"apply", "--with", "editorconfig", "."},
			pending:  true,
			wantErr:  transaction.ErrIncompleteTransaction,
			wantText: "incomplete transaction",
		},
		{
			name:     "pending transaction dry-run",
			args:     []string{"apply", "--with", "editorconfig", "--dry-run", "."},
			pending:  true,
			wantErr:  transaction.ErrIncompleteTransaction,
			wantText: "incomplete transaction",
		},
		{
			name:     "incompatible selection",
			args:     []string{"apply", "--with", "svelte_linter", "."},
			wantText: "does not support",
		},
		{
			name:     "unknown template",
			args:     []string{"apply", "--with", "issue257-missing-template", "."},
			wantText: "unknown template",
		},
		{
			name:     "unknown language",
			args:     []string{"apply", "--lang", "issue257-missing-lang", "--with", "editorconfig", "."},
			wantText: "unknown language",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)
			configPath := writeIssue257CorruptConfig(t)
			root := t.TempDir()
			t.Chdir(root)
			writeIssue257Manifest(t, root, projectManifest)
			if tc.pending {
				writeIssue257DeadJournal(t, root)
			}

			var err error
			_, stderr := runWithCapturedOutput(t, func() {
				err = executeCLI(tc.args...)
			})
			if err == nil {
				t.Fatal("apply = nil, want preflight error before corrupt registry config")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("apply error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("apply error = %q, want it to contain %q", err, tc.wantText)
			}
			for label, message := range map[string]string{"error": err.Error(), "stderr": stderr} {
				if strings.Contains(message, configPath) || strings.Contains(message, "registry configuration unavailable") {
					t.Errorf("%s leaked corrupt registry config instead of preflight error: %q", label, message)
				}
			}
			if _, statErr := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(statErr) {
				t.Errorf("preflight failure wrote .editorconfig: %v", statErr)
			}
		})
	}
}

// TestIssue257IgnoreRegistryConfigWarnsAndSucceeds covers the explicit opt-out:
// both new and apply exit successfully, warn that overrides are disabled, and
// render the embedded template.
func TestIssue257IgnoreRegistryConfigWarnsAndSucceeds(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		target string
	}{
		{name: "new", args: []string{"new", "demo", "--with", "editorconfig", "--ignore-registry-config"}, target: "demo/.editorconfig"},
		{name: "apply", args: []string{"apply", "--with", "editorconfig", "--ignore-registry-config", "."}, target: ".editorconfig"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)
			configPath := writeIssue257CorruptConfig(t)
			root := t.TempDir()
			t.Chdir(root)
			if tc.name == "apply" {
				writeIssue257Manifest(t, root, "")
			}

			var err error
			stdout, stderr := runWithCapturedOutput(t, func() {
				err = executeCLI(tc.args...)
			})
			if err != nil {
				t.Fatalf("opt-out = %v, want nil; stdout:\n%s\nstderr:\n%s", err, stdout, stderr)
			}
			for _, want := range []string{configPath, "--ignore-registry-config", "registry template overrides disabled"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("opt-out stderr = %q, want %q", stderr, want)
				}
			}
			content, readErr := os.ReadFile(filepath.Join(root, tc.target)) //nolint:gosec // test path
			if readErr != nil {
				t.Fatalf("reading generated template: %v", readErr)
			}
			if !strings.HasPrefix(string(content), issue257BuiltinEditorconfig) {
				t.Errorf("generated .editorconfig = %q, want embedded template prefix %q", content, issue257BuiltinEditorconfig)
			}
		})
	}
}

// seedIssue257RegistryOverride registers a valid team registry and pulls a
// cached editorconfig override so opt-out tests can prove the cache is skipped.
func seedIssue257RegistryOverride(t *testing.T) {
	t.Helper()
	files := map[string]string{
		".editorconfig.tpl": issue257RegistryMarker + "root = true\n",
	}
	archive := testutil.CreateTarGz(files)
	pin := templateTreeDigest(t, files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".tar.gz") {
			_, _ = w.Write(archive)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	if err := executeCLI("template", "registry", "add", "team", srv.URL); err != nil {
		t.Fatalf("registry add failed: %v", err)
	}
	if err := executeCLI("template", "pull", "editorconfig", "--registry", "team", "--sha256", pin); err != nil {
		t.Fatalf("template pull failed: %v", err)
	}
}

// TestIssue257IgnoreRegistryConfigDisablesValidOverride covers the successful
// config-load opt-out branch: even a valid configured registry with a cached
// override must be ignored, warn, exit 0, and resolve [built-in] templates.
func TestIssue257IgnoreRegistryConfigDisablesValidOverride(t *testing.T) { //nolint:cyclop // dry-run and real-run assertions
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	seedIssue257RegistryOverride(t)
	root := t.TempDir()
	t.Chdir(root)

	var dryErr error
	dryOut, dryStderr := runWithCapturedOutput(t, func() {
		dryErr = executeCLI("new", "demo-dry", "--with", "editorconfig", "--dry-run", "--ignore-registry-config")
	})
	if dryErr != nil {
		t.Fatalf("valid-config opt-out dry run = %v, want nil; stderr:\n%s", dryErr, dryStderr)
	}
	if !strings.Contains(dryStderr, "registry template overrides disabled") {
		t.Errorf("valid-config opt-out stderr does not say overrides are disabled: %q", dryStderr)
	}
	if strings.Contains(dryStderr, "registry configuration unavailable") {
		t.Errorf("valid-config opt-out reported the config unavailable: %q", dryStderr)
	}
	if !strings.Contains(dryOut, "[built-in]") {
		t.Errorf("valid-config opt-out dry run did not resolve [built-in]: %q", dryOut)
	}
	if strings.Contains(dryOut, "registry: team") {
		t.Errorf("valid-config opt-out dry run still resolved the registry cache: %q", dryOut)
	}
	resetFlags()

	var runErr error
	_, stderr := runWithCapturedOutput(t, func() {
		runErr = executeCLI("new", "demo", "--with", "editorconfig", "--ignore-registry-config")
	})
	if runErr != nil {
		t.Fatalf("valid-config opt-out new = %v, want nil; stderr:\n%s", runErr, stderr)
	}
	if !strings.Contains(stderr, "registry template overrides disabled") {
		t.Errorf("valid-config opt-out new stderr does not say overrides are disabled: %q", stderr)
	}
	content, readErr := os.ReadFile(filepath.Join(root, "demo", ".editorconfig")) //nolint:gosec // test path
	if readErr != nil {
		t.Fatalf("reading generated template: %v", readErr)
	}
	if strings.Contains(string(content), issue257RegistryMarker) {
		t.Errorf("valid-config opt-out rendered the registry override:\n%s", content)
	}
	if !strings.HasPrefix(string(content), issue257BuiltinEditorconfig) {
		t.Errorf("valid-config opt-out did not render the embedded template: %q", content)
	}
}

// TestIssue257NonRegistrySelectionOnlyWarns ensures a selection that cannot use
// registry overrides keeps the warning-only path instead of failing.
func TestIssue257NonRegistrySelectionOnlyWarns(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	configPath := writeIssue257CorruptConfig(t)
	root := t.TempDir()
	t.Chdir(root)
	writeIssue257Manifest(t, root, "")
	if err := os.Mkdir(filepath.Join(root, fileutil.GitDir), fileutil.DirPerms); err != nil {
		t.Fatalf("creating .git marker: %v", err)
	}

	var err error
	_, stderr := runWithCapturedOutput(t, func() {
		err = executeCLI("apply", "--with", "git", ".")
	})
	if err != nil {
		t.Fatalf("non-registry selection failed: %v; stderr:\n%s", err, stderr)
	}
	for _, want := range []string{configPath, "registry template overrides disabled"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("warning stderr = %q, want %q", stderr, want)
		}
	}
}

// TestIssue257AbsentAndEmptyRegistryConfigStillWork pins that a missing config
// or a valid config with no registries remains a silent no-op.
func TestIssue257AbsentAndEmptyRegistryConfigStillWork(t *testing.T) {
	cases := []struct {
		name  string
		write bool
	}{
		{name: "absent config"},
		{name: "empty registries", write: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)
			if tc.write {
				configPath := registryConfigPath(t)
				if err := os.MkdirAll(filepath.Dir(configPath), 0o750); err != nil {
					t.Fatalf("creating config dir: %v", err)
				}
				if err := os.WriteFile(configPath, []byte(`{"registries":[]}`), fileutil.PrivateFilePerms); err != nil {
					t.Fatalf("writing empty registry config: %v", err)
				}
			}
			root := t.TempDir()
			t.Chdir(root)

			var err error
			_, stderr := runWithCapturedOutput(t, func() {
				err = executeCLI("new", "demo", "--with", "editorconfig")
			})
			if err != nil {
				t.Fatalf("new = %v, want nil; stderr:\n%s", err, stderr)
			}
			if strings.Contains(stderr, "registry configuration unavailable") {
				t.Errorf("unexpected registry warning for %s:\n%s", tc.name, stderr)
			}
			if _, statErr := os.Stat(filepath.Join(root, "demo", ".editorconfig")); statErr != nil {
				t.Errorf("new did not render .editorconfig: %v", statErr)
			}
		})
	}
}

// TestIssue257UpdateWithoutSelectionIgnoresCorruptConfig ensures manifest-driven
// update does not mask "records no templates" with a registry config error when
// no template could be registry-backed.
func TestIssue257UpdateWithoutSelectionIgnoresCorruptConfig(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	configPath := writeIssue257CorruptConfig(t)
	root := t.TempDir()
	t.Chdir(root)
	writeIssue257Manifest(t, root, "scbake_version = \"v1.0.0\"\n")

	err := executeCLI("update", ".")
	if err == nil {
		t.Fatal("update without templates succeeded, want selection error")
	}
	if !strings.Contains(err.Error(), "records no templates") {
		t.Errorf("update error = %q, want records-no-templates error", err)
	}
	if strings.Contains(err.Error(), configPath) {
		t.Errorf("update error masked selection failure with registry config: %q", err)
	}
}

// TestIssue257TrustCommandsRegistryConfigSemantics verifies the trusted-pin CLI
// split under #257: digest never reads registries.json, while pin requires the
// config and reports its parse error even with --ignore-registry-config.
func TestIssue257TrustCommandsRegistryConfigSemantics(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	configPath := writeIssue257CorruptConfig(t)
	root := t.TempDir()
	t.Chdir(root)
	files := map[string]string{"makefile.tpl": "all:\n\t@echo pinned\n"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), fileutil.PrivateFilePerms); err != nil {
			t.Fatalf("writing digest fixture: %v", err)
		}
	}
	wantDigest := templateTreeDigest(t, files)
	out := captureStdout(t, func() {
		if err := executeCLI("template", "digest", root); err != nil {
			t.Fatalf("template digest with corrupt registry config: %v", err)
		}
	})
	if strings.TrimSpace(out) != wantDigest {
		t.Errorf("template digest output = %q, want %q", strings.TrimSpace(out), wantDigest)
	}

	pinArgs := []string{"template", "pin", "makefile", "--registry", "team", "--sha256", wantDigest}
	for _, args := range [][]string{
		pinArgs,
		append(append([]string{}, pinArgs...), "--ignore-registry-config"),
	} {
		err := executeCLI(args...)
		if err == nil {
			t.Fatalf("%v succeeded with corrupt registry config, want parse error", args)
		}
		for _, want := range []string{"parsing registry config", configPath} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%v error = %q, want %q", args, err, want)
			}
		}
	}
}

// TestIssue257RegistryListReportsParseError keeps the registry command's direct
// parse error contract and checks the config path is named.
func TestIssue257RegistryListReportsParseError(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	isolateXDGDirs(t)
	configPath := writeIssue257CorruptConfig(t)

	err := executeCLI("template", "registry", "list")
	if err == nil {
		t.Fatal("registry list = nil, want parse error")
	}
	for _, want := range []string{"parsing registry config", configPath} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("registry list error = %q, want %q", err, want)
		}
	}
}

// TestIssue257SelectionCapability pins which built-in selections can resolve
// registry-backed template files.
func TestIssue257SelectionCapability(t *testing.T) {
	cases := []struct {
		name string
		lang string
		with []string
		want bool
	}{
		{name: "empty", want: false},
		{name: "git only", with: []string{"git"}, want: false},
		{name: "svelte", lang: "svelte", want: false},
		{name: "spring", lang: "spring", want: false},
		{name: "go", lang: "go", want: true},
		{name: "editorconfig", with: []string{"editorconfig"}, want: true},
		{name: "git plus makefile", with: []string{"git", "makefile"}, want: true},
		{name: "unknown left for validation", with: []string{"bogus"}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectionCouldUseRegistry(tc.lang, tc.with); got != tc.want {
				t.Errorf("selectionCouldUseRegistry(%q, %v) = %v, want %v", tc.lang, tc.with, got, tc.want)
			}
		})
	}
}
