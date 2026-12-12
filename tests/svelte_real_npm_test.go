// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSvelteNewWithRealNpmOptIn is the opt-in smoke test for the real
// create-vite/npm path. Incidental Svelte scaffolding integration tests use the
// offline fake npm, so this is the only test that exercises the actual network
// and registry. It is skipped by default; run it with:
//
//	SCBAKE_REAL_NPM_TESTS=1 go test ./tests -run TestSvelteNewWithRealNpmOptIn -count=1
func TestSvelteNewWithRealNpmOptIn(t *testing.T) {
	if os.Getenv("SCBAKE_REAL_NPM_TESTS") != "1" {
		t.Skip("set SCBAKE_REAL_NPM_TESTS=1 to run the real npm/network smoke test")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skipf("npm is not available on PATH: %v", err)
	}

	work := t.TempDir()
	t.Chdir(work)
	const name = "real-svelte"
	output, err := runCLI("new", name, "--lang", "svelte")
	if err != nil {
		t.Fatalf("new --lang svelte with real npm failed: %v\n%s", err, output)
	}

	assertScaffoldedSvelteFiles(t, filepath.Join(work, name), name)
}
