// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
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
