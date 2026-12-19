// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/templateregistry"
	"scbake/internal/types"
	"scbake/internal/ui"
	"scbake/internal/util/fileutil"
)

// TestIssue257RegistryPolicyRunsAfterApplyPreflight pins that apply resolves
// registry policy only after pending-transaction and selection/compatibility
// preflight, and before transaction creation or writes.
func TestIssue257RegistryPolicyRunsAfterApplyPreflight(t *testing.T) { //nolint:cyclop // ordering matrix with callback assertions
	const manifestBody = "[[projects]]\nname = \"api\"\npath = \".\"\nlanguage = \"go\"\n"
	cases := []struct {
		name      string
		with      []string
		dryRun    bool
		pending   bool
		wantErr   error
		wantText  string
		wantCalls int
	}{
		{
			name:      "pending real",
			with:      []string{"editorconfig"},
			pending:   true,
			wantErr:   transaction.ErrIncompleteTransaction,
			wantText:  "incomplete transaction",
			wantCalls: 0,
		},
		{
			name:      "pending dry-run",
			with:      []string{"editorconfig"},
			pending:   true,
			dryRun:    true,
			wantErr:   transaction.ErrIncompleteTransaction,
			wantText:  "incomplete transaction",
			wantCalls: 0,
		},
		{
			name:      "incompatible selection",
			with:      []string{"svelte_linter"},
			wantText:  "does not support",
			wantCalls: 0,
		},
		{
			name:      "unknown template",
			with:      []string{"issue257-missing-template"},
			wantText:  "unknown template",
			wantCalls: 0,
		},
		{
			name:      "policy failure after valid selection",
			with:      []string{"editorconfig"},
			wantText:  "registry policy failure",
			wantCalls: 1,
		},
		{
			name:      "dry-run policy failure after valid selection",
			with:      []string{"editorconfig"},
			dryRun:    true,
			wantText:  "registry policy failure",
			wantCalls: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, fileutil.ManifestFileName),
				[]byte(manifestBody), fileutil.PrivateFilePerms); err != nil {
				t.Fatal(err)
			}
			if tc.pending {
				writeDeadJournal(t, root)
			}

			calls := 0
			var gotWith []string
			rc := RunContext{
				WithFlag:         tc.with,
				TargetPath:       root,
				ManifestPathArg:  ".",
				DryRun:           tc.dryRun,
				ConflictStrategy: types.ConflictOverwrite,
				ResolveRegistryPolicy: func(_ string, withTemplates []string) (string, []string, []templateregistry.RegistryPolicy, error) {
					calls++
					gotWith = append([]string(nil), withTemplates...)
					return "", nil, nil, errors.New("registry policy failure")
				},
			}

			err := RunApply(rc, ui.NewPlainReporter(5, tc.dryRun))
			if err == nil {
				t.Fatal("RunApply = nil, want preflight or registry policy error")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("RunApply error = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Errorf("RunApply error = %q, want it to contain %q", err, tc.wantText)
			}
			if calls != tc.wantCalls {
				t.Errorf("ResolveRegistryPolicy calls = %d, want %d", calls, tc.wantCalls)
			}
			if calls > 0 && !reflect.DeepEqual(gotWith, tc.with) {
				t.Errorf("ResolveRegistryPolicy selection = %v, want %v", gotWith, tc.with)
			}
			if _, statErr := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(statErr) {
				t.Errorf("preflight failure wrote .editorconfig: %v", statErr)
			}
		})
	}
}
