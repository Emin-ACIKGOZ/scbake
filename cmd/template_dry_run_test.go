// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

// registryConfigPath resolves the registry config the same way production does,
// so byte-identity assertions run on Linux, macOS, and Windows.
func registryConfigPath(t *testing.T) string {
	t.Helper()
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("os.UserConfigDir failed: %v", err)
	}
	return filepath.Join(configDir, "scbake", "registries.json")
}

// seedRegistryConfig writes a non-empty valid config containing one registry.
func seedRegistryConfig(t *testing.T, configPath, name string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(configPath), 0o750); err != nil {
		t.Fatalf("creating config dir: %v", err)
	}
	body := []byte(fmt.Sprintf(
		`{"registries":[{"name":%q,"url":"https://example.invalid/%s"}]}`+"\n",
		name, name,
	))
	if err := os.WriteFile(configPath, body, fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing registry config: %v", err)
	}
	seeded, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
	if err != nil {
		t.Fatalf("reading seeded registry config: %v", err)
	}
	if len(seeded) == 0 {
		t.Fatal("seeded registry config is empty")
	}
	return seeded
}

// TestTemplateRegistryDryRunHasNoSideEffects is a regression test for #254:
// registry add/remove --dry-run must leave the config byte-identical, touch no
// cache entry, and not create a missing config directory.
func TestTemplateRegistryDryRunHasNoSideEffects(t *testing.T) { //nolint:cyclop // table setup with per-case side-effect assertions
	cases := []struct {
		name       string
		seedConfig bool
		seedCache  bool
		args       []string
		wantOutput string
	}{
		{
			name:       "add existing config",
			seedConfig: true,
			args:       []string{"template", "registry", "add", "beta", "https://example.com/x", "--dry-run"},
			wantOutput: `Would add registry "beta"`,
		},
		{
			name:       "remove existing config and cache",
			seedConfig: true,
			seedCache:  true,
			args:       []string{"template", "registry", "remove", "acme", "--dry-run"},
			wantOutput: `Would remove registry "acme"`,
		},
		{
			name:       "add missing config",
			args:       []string{"template", "registry", "add", "beta", "https://example.com/x", "--dry-run"},
			wantOutput: `Would add registry "beta"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)

			configPath := registryConfigPath(t)
			cacheRoot := registryCacheRoot(t)
			var before []byte
			var cacheFile string
			if tc.seedConfig {
				before = seedRegistryConfig(t, configPath, "acme")
			}
			if tc.seedCache {
				cacheFile = filepath.Join(cacheRoot, "acme", "go", "main.go.tpl")
				if err := os.MkdirAll(filepath.Dir(cacheFile), 0o750); err != nil {
					t.Fatalf("creating cache fixture: %v", err)
				}
				if err := os.WriteFile(cacheFile, []byte("cached"), fileutil.PrivateFilePerms); err != nil {
					t.Fatalf("writing cache fixture: %v", err)
				}
			}

			var runErr error
			out := captureStdout(t, func() {
				runErr = executeCLI(tc.args...)
			})
			if runErr != nil {
				t.Fatalf("registry dry run = %v, want nil", runErr)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Errorf("dry-run output = %q, want it to contain %q", out, tc.wantOutput)
			}
			if tc.seedConfig {
				after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
				if err != nil {
					t.Fatalf("reading config after dry run: %v", err)
				}
				if len(after) == 0 {
					t.Fatal("config became empty after dry run")
				}
				if string(after) != string(before) {
					t.Errorf("dry run changed registries.json:\nbefore=%s\nafter=%s", before, after)
				}
			} else {
				if _, err := os.Stat(configPath); !os.IsNotExist(err) {
					t.Errorf("dry run created config file %s (stat err: %v)", configPath, err)
				}
				if _, err := os.Stat(filepath.Dir(configPath)); !os.IsNotExist(err) {
					t.Errorf("dry run created config dir %s (stat err: %v)", filepath.Dir(configPath), err)
				}
			}
			if tc.seedCache {
				if _, err := os.Stat(cacheFile); err != nil {
					t.Errorf("remove dry run touched cache entry %s: %v", cacheFile, err)
				}
			}
		})
	}
}

// TestTemplateRegistryDryRunRejectsUnwritableState checks that a dry run fails
// wherever the real add/remove deterministically fails instead of returning a
// false success.
func TestTemplateRegistryDryRunRejectsUnwritableState(t *testing.T) { //nolint:cyclop // table covers config path, permission, and hard-link failures
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod read-only semantics are Unix-only and not enforced as root")
	}

	cases := []struct {
		name     string
		args     []string
		setup    func(t *testing.T, configPath string)
		wantText string
	}{
		{
			name: "add rejects read-only config",
			args: []string{"template", "registry", "add", "beta", "https://example.com/x"},
			setup: func(t *testing.T, configPath string) {
				seedRegistryConfig(t, configPath, "acme")
				if err := os.Chmod(configPath, 0o400); err != nil {
					t.Fatalf("chmod read-only config: %v", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(configPath, fileutil.PrivateFilePerms)
				})
			},
			wantText: "writing registry config",
		},
		{
			name: "remove rejects read-only config",
			args: []string{"template", "registry", "remove", "acme"},
			setup: func(t *testing.T, configPath string) {
				seedRegistryConfig(t, configPath, "acme")
				if err := os.Chmod(configPath, 0o400); err != nil {
					t.Fatalf("chmod read-only config: %v", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(configPath, fileutil.PrivateFilePerms)
				})
			},
			wantText: "writing registry config",
		},
		{
			name: "add rejects hard-linked config",
			args: []string{"template", "registry", "add", "beta", "https://example.com/x"},
			setup: func(t *testing.T, configPath string) {
				seedRegistryConfig(t, configPath, "acme")
				if err := os.Link(configPath, configPath+".other"); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			},
			wantText: "hard link",
		},
		{
			name: "remove rejects hard-linked config",
			args: []string{"template", "registry", "remove", "acme"},
			setup: func(t *testing.T, configPath string) {
				seedRegistryConfig(t, configPath, "acme")
				if err := os.Link(configPath, configPath+".other"); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			},
			wantText: "hard link",
		},
		{
			name: "add rejects unwritable config directory",
			args: []string{"template", "registry", "add", "beta", "https://example.com/x"},
			setup: func(t *testing.T, configPath string) {
				parent := filepath.Dir(filepath.Dir(configPath))
				if err := os.MkdirAll(parent, 0o750); err != nil {
					t.Fatalf("creating config root: %v", err)
				}
				if err := os.Chmod(parent, 0o500); err != nil { //nolint:gosec // test fixture: deliberately unwritable config root
					t.Fatalf("chmod config root read-only: %v", err)
				}
				t.Cleanup(func() {
					_ = os.Chmod(parent, 0o750) //nolint:gosec // restore permissions for cleanup
				})
			},
			wantText: "creating config dir",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)
			configPath := registryConfigPath(t)
			tc.setup(t, configPath)

			dryArgs := append(append([]string{}, tc.args...), "--dry-run")
			var dryErr error
			captureStdout(t, func() { dryErr = executeCLI(dryArgs...) })
			if dryErr == nil {
				t.Fatal("dry run succeeded where the real command rejects the config state")
			}
			if !strings.Contains(dryErr.Error(), tc.wantText) {
				t.Errorf("dry-run error = %q, want it to contain %q", dryErr, tc.wantText)
			}

			resetFlags()
			var realErr error
			captureStdout(t, func() { realErr = executeCLI(tc.args...) })
			if realErr == nil {
				t.Fatal("real command unexpectedly accepted the config state")
			}
		})
	}
}

// TestTemplateRegistryDryRunRejectsDanglingConfigSymlink is a regression for
// the dangling-symlink gap: os.Stat reports a dangling symlink like a missing
// path, but MkdirAll fails on it, so the dry-run config preflight must reject it
// exactly like the real command.
func TestTemplateRegistryDryRunRejectsDanglingConfigSymlink(t *testing.T) {
	cases := []struct {
		name   string
		linkAt func(configPath string) string
	}{
		{
			name: "config directory",
			linkAt: func(configPath string) string {
				return filepath.Dir(configPath)
			},
		},
		{
			name: "config root",
			linkAt: func(configPath string) string {
				return filepath.Dir(filepath.Dir(configPath))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)

			configPath := registryConfigPath(t)
			link := tc.linkAt(configPath)
			if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
				t.Fatalf("creating symlink parent: %v", err)
			}
			target := filepath.Join(t.TempDir(), "missing-target")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink creation unavailable: %v", err)
			}

			args := []string{"template", "registry", "add", "beta", "https://example.com/x"}
			dryArgs := append(append([]string{}, args...), "--dry-run")
			var dryErr error
			captureStdout(t, func() { dryErr = executeCLI(dryArgs...) })
			if dryErr == nil {
				t.Fatal("dry run accepted a dangling config-dir symlink")
			}

			resetFlags()
			var realErr error
			captureStdout(t, func() { realErr = executeCLI(args...) })
			if realErr == nil {
				t.Fatal("real command accepted a dangling config-dir symlink")
			}
			for label, err := range map[string]error{"dry run": dryErr, "real run": realErr} {
				if !errors.Is(err, fs.ErrExist) {
					t.Errorf("%s error = %v, want fs.ErrExist like MkdirAll", label, err)
				}
			}
			if _, err := os.Stat(configPath); !os.IsNotExist(err) {
				t.Errorf("config path exists after failed commands (stat err: %v)", err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Errorf("symlink target was created (stat err: %v)", err)
			}
		})
	}
}

// TestTemplateRegistrySymlinkConfigDryRunMatchesReal is a platform test for
// symlinked config leaves: real save and dry-run validation agree that the
// resolved target is updated in place while the config symlink is preserved.
func TestTemplateRegistrySymlinkConfigDryRunMatchesReal(t *testing.T) { //nolint:cyclop // operation table with parity assertions
	operations := []struct {
		name        string
		args        []string
		wantPresent string
		wantAbsent  string
	}{
		{
			name:        "add",
			args:        []string{"template", "registry", "add", "beta", "https://example.com/x"},
			wantPresent: `"beta"`,
		},
		{
			name:       "remove",
			args:       []string{"template", "registry", "remove", "acme"},
			wantAbsent: `"acme"`,
		},
	}

	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)
			isolateXDGDirs(t)

			configPath := registryConfigPath(t)
			configDir := filepath.Dir(configPath)
			realPath := filepath.Join(configDir, "real.json")
			before := seedRegistryConfig(t, realPath, "acme")
			if err := os.Symlink(realPath, configPath); err != nil {
				t.Skipf("symlink creation unavailable: %v", err)
			}

			dryArgs := append(append([]string{}, op.args...), "--dry-run")
			var dryErr error
			captureStdout(t, func() { dryErr = executeCLI(dryArgs...) })
			if dryErr != nil {
				t.Fatalf("dry run rejected a symlinked config file: %v", dryErr)
			}
			afterDry, err := os.ReadFile(realPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading symlink target after dry run: %v", err)
			}
			if string(afterDry) != string(before) {
				t.Errorf("dry run changed symlink target: before=%s after=%s", before, afterDry)
			}

			resetFlags()
			var realErr error
			captureStdout(t, func() { realErr = executeCLI(op.args...) })
			if realErr != nil {
				t.Fatalf("real command rejected a symlinked config file: %v", realErr)
			}
			after, err := os.ReadFile(realPath) //nolint:gosec // test-controlled config path
			if err != nil {
				t.Fatalf("reading symlink target: %v", err)
			}
			if string(after) == string(before) {
				t.Errorf("real command did not update symlink target: before=%s", before)
			}
			if op.wantPresent != "" && !strings.Contains(string(after), op.wantPresent) {
				t.Errorf("updated symlink target missing %s: %s", op.wantPresent, after)
			}
			if op.wantAbsent != "" && strings.Contains(string(after), op.wantAbsent) {
				t.Errorf("updated symlink target still contains %s: %s", op.wantAbsent, after)
			}
			info, err := os.Lstat(configPath)
			if err != nil {
				t.Fatalf("lstat config symlink: %v", err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				t.Error("config symlink was replaced")
			}
		})
	}
}

// TestTemplateRegistryDryRunRelativeConfigPathMatchesReal is a regression for
// the nearest-existing-ancestor walk: a relative config path whose nearest
// existing ancestor is "." must succeed in both dry-run and real execution.
func TestTemplateRegistryDryRunRelativeConfigPathMatchesReal(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)

	parent := t.TempDir()
	t.Chdir(parent)
	t.Setenv("HOME", "relhome")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("AppData", "relappdata")
	t.Setenv("LocalAppData", "rellocalappdata")

	configPath := registryConfigPath(t)
	if filepath.IsAbs(configPath) {
		t.Fatalf("config path %q is absolute, want a relative path for this regression", configPath)
	}
	args := []string{"template", "registry", "add", "beta", "https://example.com/x"}

	dryArgs := append(append([]string{}, args...), "--dry-run")
	var dryErr error
	captureStdout(t, func() { dryErr = executeCLI(dryArgs...) })
	if dryErr != nil {
		t.Fatalf("relative-path dry run = %v, want nil", dryErr)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Errorf("dry run created %s (stat err: %v)", configPath, err)
	}

	resetFlags()
	var realErr error
	captureStdout(t, func() { realErr = executeCLI(args...) })
	if realErr != nil {
		t.Fatalf("relative-path real run = %v, want nil", realErr)
	}
	seeded, err := os.ReadFile(configPath) //nolint:gosec // test-controlled relative config path
	if err != nil {
		t.Fatalf("reading config created by real run: %v", err)
	}
	if len(seeded) == 0 {
		t.Fatal("real run created an empty registry config")
	}
}

// TestTemplateRegistryInvalidLockStateParity verifies dry-run and real registry
// mutations both reject a writable config whose sibling lock cannot be created
// (read-only directory or symlinked lock leaf) without changing files.
//
//nolint:cyclop // two lock-state fixtures with dry/real parity assertions
func TestTemplateRegistryInvalidLockStateParity(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permissions and symlink semantics are required")
	}
	operations := []struct {
		name string
		args []string
	}{
		{name: "add", args: []string{"template", "registry", "add", "beta", "https://example.com/x"}},
		{name: "remove", args: []string{"template", "registry", "remove", "acme"}},
	}

	t.Run("read-only config directory", func(t *testing.T) {
		for _, op := range operations {
			t.Run(op.name, func(t *testing.T) {
				resetFlags()
				t.Cleanup(resetFlags)
				isolateXDGDirs(t)
				configPath := registryConfigPath(t)
				before := seedRegistryConfig(t, configPath, "acme")
				configDir := filepath.Dir(configPath)
				if err := os.Chmod(configDir, 0o555); err != nil { //nolint:gosec // deliberately remove write permission
					t.Fatalf("chmod config dir: %v", err)
				}
				t.Cleanup(func() { _ = os.Chmod(configDir, 0o750) }) //nolint:gosec // restore test fixture permissions

				for _, dry := range []bool{true, false} {
					resetFlags()
					args := append([]string{}, op.args...)
					if dry {
						args = append(args, "--dry-run")
					}
					var err error
					captureStdout(t, func() { err = executeCLI(args...) })
					if err == nil {
						t.Fatalf("dry=%v succeeded with an unwritable lock directory", dry)
					}
					if !strings.Contains(err.Error(), "lock") || !errors.Is(err, fs.ErrPermission) {
						t.Errorf("dry=%v error = %v, want lock permission rejection", dry, err)
					}
				}
				after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
				if err != nil {
					t.Fatal(err)
				}
				if string(after) != string(before) {
					t.Fatalf("config changed after rejected lock preflight: %s", after)
				}
				if _, statErr := os.Lstat(configPath + ".lock"); !os.IsNotExist(statErr) {
					t.Errorf("lock file was created: %v", statErr)
				}
			})
		}
	})

	t.Run("symlinked lock path", func(t *testing.T) {
		for _, op := range operations {
			t.Run(op.name, func(t *testing.T) {
				resetFlags()
				t.Cleanup(resetFlags)
				isolateXDGDirs(t)
				configPath := registryConfigPath(t)
				before := seedRegistryConfig(t, configPath, "acme")
				lockTarget := filepath.Join(filepath.Dir(configPath), "lock-target")
				targetData := []byte("lock target")
				if err := os.WriteFile(lockTarget, targetData, 0o600); err != nil {
					t.Fatal(err)
				}
				lockPath := configPath + ".lock"
				if err := os.Symlink(lockTarget, lockPath); err != nil {
					t.Skipf("symlink creation unavailable: %v", err)
				}

				for _, dry := range []bool{true, false} {
					resetFlags()
					args := append([]string{}, op.args...)
					if dry {
						args = append(args, "--dry-run")
					}
					var err error
					captureStdout(t, func() { err = executeCLI(args...) })
					if err == nil {
						t.Fatalf("dry=%v succeeded with a symlinked lock path", dry)
					}
					if !strings.Contains(err.Error(), "symbolic link") {
						t.Errorf("dry=%v error = %v, want symlink rejection", dry, err)
					}
				}
				after, err := os.ReadFile(configPath) //nolint:gosec // test-controlled config path
				if err != nil {
					t.Fatal(err)
				}
				if string(after) != string(before) {
					t.Fatalf("config changed after rejected symlink lock preflight: %s", after)
				}
				targetAfter, err := os.ReadFile(lockTarget) //nolint:gosec // test-controlled lock target
				if err != nil {
					t.Fatal(err)
				}
				if string(targetAfter) != string(targetData) {
					t.Fatalf("lock symlink target changed: %q", targetAfter)
				}
				info, err := os.Lstat(lockPath)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("lock symlink was replaced")
				}
			})
		}
	})
}
