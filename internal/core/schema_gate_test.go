// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/ui"
	"scbake/internal/util/fileutil"
)

const schemaGateFutureManifest = `scbake_version = "v99.0.0"
future_top_field = "keep-me"

[[projects]]
name = "demo"
path = "."
language = "go"

[[templates]]
name = "editorconfig"
path = "."

[managed_files]
"main.go" = "deadbeef"
`

const schemaGateCorruptManifest = `scbake_version = "v0.3.0"
future_top_field = "keep-me"
[[projects]
`

func requireNoSchemaGateResidue(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, fileutil.InternalDir)); !os.IsNotExist(err) {
		t.Errorf("rejected run left %s residue (stat err: %v)", fileutil.InternalDir, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".scbake-base")); !os.IsNotExist(err) {
		t.Errorf("rejected run left .scbake-base residue (stat err: %v)", err)
	}
	leftovers, err := filepath.Glob(filepath.Join(root, fileutil.ManifestFileName+".*.tmp"))
	if err != nil {
		t.Fatalf("glob temp manifests: %v", err)
	}
	if len(leftovers) != 0 {
		t.Errorf("rejected run left temp manifests: %v", leftovers)
	}
}

func requireManifestUnchanged(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // test fixture path
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	if string(got) != want {
		t.Errorf("manifest bytes changed.\nwant %q\ngot  %q", want, got)
	}
}

func TestSchemaGate_RejectedMutationsLeaveNoResidue(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     string
		run      func(root string) error
	}{
		{
			name:     "apply future",
			manifest: schemaGateFutureManifest,
			want:     "created by a newer scbake",
			run: func(root string) error {
				return RunApply(lockTestRunContext(root, "editorconfig"), ui.NewPlainReporter(5, false))
			},
		},
		{
			name:     "apply corrupt",
			manifest: schemaGateCorruptManifest,
			want:     "failed to decode manifest",
			run: func(root string) error {
				return RunApply(lockTestRunContext(root, "editorconfig"), ui.NewPlainReporter(5, false))
			},
		},
		{
			name:     "update future",
			manifest: schemaGateFutureManifest,
			want:     "created by a newer scbake",
			run: func(root string) error {
				return RunUpdate(manageRunContext(root), ui.NewPlainReporter(5, false))
			},
		},
		{
			name:     "update corrupt",
			manifest: schemaGateCorruptManifest,
			want:     "failed to decode manifest",
			run: func(root string) error {
				return RunUpdate(manageRunContext(root), ui.NewPlainReporter(5, false))
			},
		},
		{
			name:     "accept corrupt dirty file",
			manifest: schemaGateCorruptManifest,
			want:     "failed to decode manifest",
			run: func(root string) error {
				return RunAccept(manageRunContext(root), []string{"main.go"})
			},
		},
		{
			name:     "accept future",
			manifest: schemaGateFutureManifest,
			want:     "created by a newer scbake",
			run: func(root string) error {
				return RunAccept(manageRunContext(root), []string{"main.go"})
			},
		},
		{
			name:     "unmanage corrupt",
			manifest: schemaGateCorruptManifest,
			want:     "failed to decode manifest",
			run: func(root string) error {
				return RunUnmanage(manageRunContext(root), []string{"main.go"})
			},
		},
		{
			name:     "unmanage future",
			manifest: schemaGateFutureManifest,
			want:     "created by a newer scbake",
			run: func(root string) error {
				return RunUnmanage(manageRunContext(root), []string{"main.go"})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			manifestPath := writeLockTestManifest(t, root, tc.manifest)
			if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("working bytes"), 0o600); err != nil {
				t.Fatalf("write working file: %v", err)
			}

			err := tc.run(root)
			if err == nil {
				t.Fatal("rejected mutation succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
			requireManifestUnchanged(t, manifestPath, tc.manifest)
			if got, readErr := os.ReadFile(filepath.Join(root, "main.go")); readErr != nil || string(got) != "working bytes" { //nolint:gosec // test fixture path
				t.Errorf("working file changed: %q, %v", got, readErr)
			}
			if _, statErr := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(statErr) {
				t.Errorf("rejected run created .editorconfig (stat err: %v)", statErr)
			}
			requireNoSchemaGateResidue(t, root)
		})
	}
}

func TestSchemaGate_RejectedManifestPreservesUnknownFields(t *testing.T) {
	root := t.TempDir()
	manifestPath := writeLockTestManifest(t, root, schemaGateFutureManifest)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("working bytes"), 0o600); err != nil {
		t.Fatalf("write working file: %v", err)
	}
	err := RunApply(lockTestRunContext(root, "editorconfig"), ui.NewPlainReporter(5, false))
	if err == nil {
		t.Fatal("future manifest apply succeeded")
	}
	requireManifestUnchanged(t, manifestPath, schemaGateFutureManifest)
	if !strings.Contains(schemaGateFutureManifest, "future_top_field") {
		t.Fatal("fixture precondition: unknown field missing")
	}
	requireNoSchemaGateResidue(t, root)
}

func TestSchemaGate_HeldLockKeepsErrBusy(t *testing.T) {
	fixtures := []struct {
		name     string
		manifest string
	}{
		{name: "future", manifest: schemaGateFutureManifest},
		{name: "corrupt", manifest: schemaGateCorruptManifest},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			root := t.TempDir()
			manifestPath := writeLockTestManifest(t, root, fixture.manifest)
			lock, err := transaction.AcquireRootLock(root)
			if err != nil {
				t.Fatalf("AcquireRootLock: %v", err)
			}

			commands := []struct {
				name string
				run  func() error
			}{
				{
					name: "apply",
					run: func() error {
						return RunApply(lockTestRunContext(root, "editorconfig"), ui.NewPlainReporter(5, false))
					},
				},
				{
					name: "update",
					run: func() error {
						return RunUpdate(manageRunContext(root), ui.NewPlainReporter(5, false))
					},
				},
				{
					name: "accept",
					run: func() error {
						return RunAccept(manageRunContext(root), []string{"main.go"})
					},
				},
				{
					name: "unmanage",
					run: func() error {
						return RunUnmanage(manageRunContext(root), []string{"main.go"})
					},
				},
			}

			for _, cmd := range commands {
				if err := cmd.run(); !errors.Is(err, transaction.ErrBusy) {
					t.Errorf("%s while root lock held = %v, want ErrBusy (lock-before-load)", cmd.name, err)
				}
			}
			requireManifestUnchanged(t, manifestPath, fixture.manifest)

			if err := lock.Release(); err != nil {
				t.Fatalf("release root lock: %v", err)
			}
			requireNoSchemaGateResidue(t, root)
		})
	}
}
