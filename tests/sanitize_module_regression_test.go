// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// structuralCLIDirs returns directory names that scbake accepts as project
// directories but are invalid local Go module names. Filesystem-invalid names
// (trailing dot, Windows device name, all-dot) are exercised on POSIX only;
// "go" and "toolchain" are valid directories on every OS and still catch any
// shared project-name validation regression.
func structuralCLIDirs() []string {
	dirs := []string{"go", "toolchain"}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "foo.", "con", "...")
	}
	return dirs
}

func writeSanitizeModuleManifest(t *testing.T, dir string) []byte {
	t.Helper()
	const manifest = "scbake_version = \"v0.3.0\"\n"
	path := filepath.Join(dir, "scbake.toml")
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatalf("writing manifest in %s: %v", dir, err)
	}
	return []byte(manifest)
}

func TestNonGoCLIInStructuralDirsPreserved(t *testing.T) {
	for _, lang := range []string{"spring", "svelte"} {
		for _, name := range structuralCLIDirs() {
			t.Run(lang+"/"+name, func(t *testing.T) {
				root := t.TempDir()
				target := filepath.Join(root, name)
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatalf("creating structural dir %q: %v", name, err)
				}
				manifest := writeSanitizeModuleManifest(t, target)

				out, err := runScbake(t, target, t.TempDir(), "apply", "--lang", lang, "--dry-run", ".")
				if err != nil {
					t.Fatalf("apply --lang %s --dry-run in %q failed: %v\n%s", lang, name, err, out)
				}
				if !strings.Contains(out, "Dry run complete") {
					t.Errorf("apply --lang %s --dry-run in %q did not complete dry run:\n%s", lang, name, out)
				}
				after, readErr := os.ReadFile(filepath.Join(target, "scbake.toml")) //nolint:gosec // test fixture
				if readErr != nil {
					t.Fatalf("reading manifest: %v", readErr)
				}
				if string(after) != string(manifest) {
					t.Errorf("dry-run changed manifest in %q", name)
				}
			})
		}
	}
}

func TestNonGoNewInGoNamedTargetsPreserved(t *testing.T) {
	for _, lang := range []string{"spring", "svelte"} {
		for _, name := range []string{"go", "toolchain"} {
			t.Run(lang+"/"+name, func(t *testing.T) {
				root := t.TempDir()
				out, err := runScbake(t, root, t.TempDir(), "new", name, "--lang", lang, "--dry-run")
				if err != nil {
					t.Fatalf("new %s --lang %s --dry-run failed: %v\n%s", name, lang, err, out)
				}
				if !strings.Contains(out, name) || !strings.Contains(out, "Dry run complete") {
					t.Errorf("new %s --lang %s --dry-run output missing expected plan:\n%s", name, lang, out)
				}
				if _, statErr := os.Stat(filepath.Join(root, name)); !os.IsNotExist(statErr) {
					t.Errorf("dry-run created target directory %q (stat err: %v)", name, statErr)
				}
			})
		}
	}
}

func TestExplicitModulePathCLIInStructuralDirsPreserved(t *testing.T) {
	const modulePath = "github.com/acme/valid"
	for _, name := range structuralCLIDirs() {
		t.Run("dry/"+name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, name)
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatalf("creating structural dir %q: %v", name, err)
			}
			writeSanitizeModuleManifest(t, target)

			out, err := runScbake(t, target, t.TempDir(),
				"apply", "--lang", "go", "--set", "module_path="+modulePath, "--dry-run", ".")
			if err != nil {
				t.Fatalf("explicit module_path dry-run in %q failed: %v\n%s", name, err, out)
			}
			if !strings.Contains(out, "go mod init "+modulePath) {
				t.Errorf("explicit module_path dry-run in %q did not plan %q:\n%s", name, modulePath, out)
			}
		})

		t.Run("real/"+name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, name)
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatalf("creating structural dir %q: %v", name, err)
			}
			writeSanitizeModuleManifest(t, target)

			out, err := runScbake(t, target, t.TempDir(),
				"apply", "--lang", "go", "--set", "module_path="+modulePath, ".")
			if err != nil {
				t.Fatalf("explicit module_path apply in %q failed: %v\n%s", name, err, out)
			}
			goMod, readErr := os.ReadFile(filepath.Join(target, "go.mod")) //nolint:gosec // test fixture
			if readErr != nil {
				t.Fatalf("reading generated go.mod in %q: %v", name, readErr)
			}
			if !strings.Contains(string(goMod), "module "+modulePath) {
				t.Errorf("go.mod in %q does not declare explicit module %q:\n%s", name, modulePath, goMod)
			}
		})
	}
}

func TestDefaultGoApplyCLIRejectsStructuralInvalidNames(t *testing.T) {
	for _, name := range structuralCLIDirs() {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, name)
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatalf("creating structural dir %q: %v", name, err)
			}
			manifest := writeSanitizeModuleManifest(t, target)

			out, err := runScbake(t, target, t.TempDir(), "apply", "--lang", "go", "--dry-run", ".")
			if exitCode := dryRunExitCode(err); exitCode != 1 {
				t.Fatalf("default go apply in %q exit = %d, want 1\n%s", name, exitCode, out)
			}
			if !strings.Contains(out, "invalid module name") {
				t.Errorf("default go apply in %q did not report invalid module name:\n%s", name, out)
			}
			if strings.Contains(out, "go mod init ") {
				t.Errorf("default go apply in %q still planned an invalid go mod init:\n%s", name, out)
			}
			after, readErr := os.ReadFile(filepath.Join(target, "scbake.toml")) //nolint:gosec // test fixture
			if readErr != nil {
				t.Fatalf("reading manifest: %v", readErr)
			}
			if string(after) != string(manifest) {
				t.Errorf("failed plan changed manifest in %q", name)
			}
		})
	}
}

func TestDefaultGoNewCLIRejectsStructuralInvalidNames(t *testing.T) {
	for _, name := range []string{"go", "toolchain", "con.foo"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			out, err := runScbake(t, root, t.TempDir(), "new", name, "--lang", "go", "--dry-run")
			if exitCode := dryRunExitCode(err); exitCode != 1 {
				t.Fatalf("default go new %q exit = %d, want 1\n%s", name, exitCode, out)
			}
			if !strings.Contains(out, "invalid module name") {
				t.Errorf("default go new %q did not report invalid module name:\n%s", name, out)
			}
			if strings.Contains(out, "go mod init ") {
				t.Errorf("default go new %q still planned an invalid go mod init:\n%s", name, out)
			}
			if _, statErr := os.Stat(filepath.Join(root, name)); !os.IsNotExist(statErr) {
				t.Errorf("failed dry-run new %q left a target directory (stat err: %v)", name, statErr)
			}
		})
	}
}
