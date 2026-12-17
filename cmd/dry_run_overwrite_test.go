// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"scbake/internal/util/fileutil"
	"strings"
	"testing"
)

// TestApplyDryRunPreviewsOverwriteForModifiedFile is a regression test for #254:
// overwriting a modified file must preview as Overwrite, not Create, under both
// overwrite conflict strategy and --force.
func TestApplyDryRunPreviewsOverwriteForModifiedFile(t *testing.T) { //nolint:cyclop // table setup and assertions
	resetFlags()
	t.Cleanup(resetFlags)

	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, fileutil.ManifestFileName), nil, fileutil.PrivateFilePerms,
	); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
	t.Chdir(root)
	if err := executeCLI("apply", "--with", "editorconfig", "."); err != nil {
		t.Fatalf("seeding managed file: %v", err)
	}

	target := filepath.Join(root, ".editorconfig")
	original, err := os.ReadFile(target) //nolint:gosec // test-controlled fixture path
	if err != nil {
		t.Fatalf("reading seeded .editorconfig: %v", err)
	}
	if len(original) == 0 {
		t.Fatal("seeded .editorconfig is empty")
	}
	modified := append(append([]byte{}, original...), []byte("\n# local edit\n")...)
	if err := os.WriteFile(target, modified, fileutil.FilePerms); err != nil { //nolint:gosec // test-controlled fixture path under t.TempDir()
		t.Fatalf("modifying .editorconfig: %v", err)
	}

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "overwrite strategy",
			args: []string{
				"apply", "--with", "editorconfig", "--conflict-strategy", "overwrite", "--dry-run", ".",
			},
		},
		{
			name: "force",
			args: []string{"apply", "--with", "editorconfig", "--force", "--dry-run", "."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)

			var runErr error
			out := captureStdout(t, func() {
				runErr = executeCLI(tc.args...)
			})
			if runErr != nil {
				t.Fatalf("dry run = %v, want nil", runErr)
			}
			if !strings.Contains(out, "[DRY RUN] Overwrite standardized .editorconfig") {
				t.Errorf("dry-run output = %q, want an Overwrite preview for .editorconfig", out)
			}
			if strings.Contains(out, "[DRY RUN] Create standardized .editorconfig") {
				t.Errorf("dry-run output still previews the modified file as Create: %q", out)
			}
			after, err := os.ReadFile(target) //nolint:gosec // test-controlled fixture path
			if err != nil {
				t.Fatalf("reading .editorconfig after dry run: %v", err)
			}
			if string(after) != string(modified) {
				t.Errorf("dry run modified .editorconfig")
			}
			if _, err := os.Stat(target + ".scbake-new"); !os.IsNotExist(err) {
				t.Errorf("dry run created an artifact (stat err: %v)", err)
			}
		})
	}
}
