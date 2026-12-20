// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestValidateGoLocalModuleNameMatchesGoModInit is the differential oracle:
// ValidateGoLocalModuleName must agree with the installed Go toolchain's
// `go mod init` for every single-segment name. It pins observable toolchain
// behavior rather than the stricter go.dev/ref/mod prose or remote CheckPath.
//
//nolint:cyclop // differential oracle loop over acceptance and rejection cases
func TestValidateGoLocalModuleNameMatchesGoModInit(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go binary not available for oracle test")
	}

	direct := []string{
		"my-cool-app", "my.project_2", "123abc", "ap3", ".hidden",
		"a..b", "foo..bar", "a+b", "a~b", "foo-", "a-b", "a_b", "A_B",
		"a.b~1", "a.~1", "..a", "foo~", "con+foo", "com0", "go.foo",
		"a++b", "Example.COM", "Go", "TOOLCHAIN", "k", "i",
		"foo.", "...", ".", "..", "-x", "-",
		"con", "CON", "nul", "con.foo", "com1", "lpt9",
		"foo~1", "foo~1.x", "a~1.b", "a~1.bc",
		"go", "toolchain", "café", "日本語",
		"a;b", "a*b", "a?b", "a[b]", "a{b}", "a|b", "a<b", "a>b",
		"a'b", "a%20b", "a#b", "a@b", "a(b)", "a,b", "a=b", "a$b", "a&b", "a!b",
	}

	names := append([]string{}, direct...)
	// Also compare names produced from path-like inputs, on which the Go
	// handler calls ValidateGoLocalModuleName after SanitizeModuleName.
	pathInputs := []string{
		"my cool app", "/home/user/code/Backend Service", "My.Project_2",
		"ap3", ".hidden", `a"b`, "a\nb", "a\tb", "café", "foo.", "con",
		"CON", "con.foo", "com1", "foo~1", "...", "go", "toolchain",
		"a;b", "a*b", "a?b", "a[b]", "a{b}", "a|b", "a<b", "a>b",
		"a'b", "a%20b", "a#b", "a@b", "a(b)", "a,b", "a=b", "a$b", "a&b", "a!b",
		`a\b`, "a:b", "a/b",
	}
	for _, in := range pathInputs {
		got, err := SanitizeModuleName(in)
		if err == nil {
			names = append(names, got)
		}
	}

	seen := make(map[string]bool)
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cmd := exec.CommandContext(t.Context(), "go", "mod", "init", name) //nolint:gosec // go binary and module name are test-controlled
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local")
			out, err := cmd.CombinedOutput()
			validateErr := ValidateGoLocalModuleName(name)
			if validateErr == nil && err != nil {
				t.Fatalf("ValidateGoLocalModuleName(%q) = nil, but `go mod init` failed: %v\n%s", name, err, out)
			}
			if validateErr != nil && err == nil {
				t.Fatalf("ValidateGoLocalModuleName(%q) = %v, but `go mod init` succeeded:\n%s", name, validateErr, out)
			}
			_, statErr := os.Stat(filepath.Join(dir, "go.mod"))
			if validateErr == nil && statErr != nil {
				t.Errorf("`go mod init %q` succeeded but wrote no go.mod: %v", name, statErr)
			}
			if validateErr != nil && statErr == nil {
				t.Errorf("`go mod init %q` failed but still wrote go.mod", name)
			}
		})
	}
}
