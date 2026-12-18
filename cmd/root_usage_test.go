// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRuntimeErrorDoesNotPrintUsage ensures a runtime failure (no manifest to
// update) is reported without the full usage text burying it.
func TestRuntimeErrorDoesNotPrintUsage(t *testing.T) {
	resetFlags()
	dir := t.TempDir()
	skipIfAncestorHasMarker(t, dir)
	t.Chdir(dir)

	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})

	if err := executeCLI("update"); err == nil {
		t.Fatal("expected update without a manifest to fail")
	}
	if strings.Contains(out.String()+errOut.String(), "Usage:") {
		t.Errorf("runtime error printed usage: stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

// TestBinaryUsageOnFlagAndArgErrors builds the CLI and checks the usage text
// that only the compiled binary prints (Execute, not rootCmd.Execute).
func TestBinaryUsageOnFlagAndArgErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary build in short mode")
	}
	// Windows only runs files with an executable extension, so name the binary
	// with .exe on every platform.
	bin := filepath.Join(t.TempDir(), "scbake.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".") //nolint:gosec // fixed arguments in a test
	build.Dir = ".."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	tests := []struct {
		name      string
		args      []string
		wantUsage bool
	}{
		{"update unknown flag shows usage", []string{"update", "--bogus"}, true},
		{"update runtime error omits usage", []string{"update"}, false},
		{"new missing argument shows usage", []string{"new"}, true},
		{"accept unknown flag respects SilenceUsage", []string{"accept", "--bogus"}, false},
		{"list missing argument keeps cobra usage", []string{"list"}, true},
		{"help unknown topic keeps cobra usage", []string{"help", "bogus"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			skipIfAncestorHasMarker(t, dir)
			cmd := exec.CommandContext(t.Context(), bin, tc.args...) //nolint:gosec // runs the binary built above
			cmd.Dir = dir
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			cmd.Stdout = &stderr
			_ = cmd.Run()
			got := strings.Contains(stderr.String(), "Usage:")
			if got != tc.wantUsage {
				t.Errorf("usage printed = %v, want %v; output=%q", got, tc.wantUsage, stderr.String())
			}
		})
	}
}
