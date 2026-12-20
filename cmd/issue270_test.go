// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/util/fileutil"
)

const issue270FutureManifest = `scbake_version = "v99.0.0"
future_top_field = "keep-me"

[[projects]]
name = "demo"
path = "."
language = "go"

[[templates]]
name = "editorconfig"
path = "."
`

const issue270CorruptManifest = `scbake_version = "v0.3.0"
future_top_field = "keep-me"
[[projects]
`

func requireIssue270NoResidue(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, fileutil.InternalDir)); !os.IsNotExist(err) {
		t.Errorf("rejected run left %s residue (stat err: %v)", fileutil.InternalDir, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(root, fileutil.ManifestFileName+".*.tmp"))
	if err != nil {
		t.Fatalf("glob temp manifests: %v", err)
	}
	if len(leftovers) != 0 {
		t.Errorf("rejected run left temp manifests: %v", leftovers)
	}
}

func TestIssue270_DriftRepairRejectedLeavesNoResidue(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest string
		want     string
	}{
		{name: "future", manifest: issue270FutureManifest, want: "created by a newer scbake"},
		{name: "corrupt", manifest: issue270CorruptManifest, want: "failed to decode manifest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)

			root := t.TempDir()
			manifestPath := filepath.Join(root, fileutil.ManifestFileName)
			if err := os.WriteFile(manifestPath, []byte(tc.manifest), fileutil.PrivateFilePerms); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)

			err := executeCLI("drift", "--repair")
			if err == nil {
				t.Fatal("drift --repair accepted rejected manifest")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("drift --repair error = %q, want %q", err, tc.want)
			}
			got, readErr := os.ReadFile(manifestPath) //nolint:gosec // test fixture path
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != tc.manifest {
				t.Errorf("manifest bytes changed: got %q, want %q", got, tc.manifest)
			}
			if _, statErr := os.Stat(filepath.Join(root, ".editorconfig")); !os.IsNotExist(statErr) {
				t.Errorf("rejected drift --repair created .editorconfig (stat err: %v)", statErr)
			}
			requireIssue270NoResidue(t, root)
		})
	}
}

func TestIssue270_HeldLockRejectedManifestExits75(t *testing.T) {
	fixtures := []struct {
		name     string
		manifest string
	}{
		{name: "future", manifest: issue270FutureManifest},
		{name: "corrupt", manifest: issue270CorruptManifest},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			resetFlags()
			t.Cleanup(resetFlags)

			root := t.TempDir()
			manifestPath := filepath.Join(root, fileutil.ManifestFileName)
			if err := os.WriteFile(manifestPath, []byte(fixture.manifest), fileutil.PrivateFilePerms); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)
			lock, err := transaction.AcquireRootLock(root)
			if err != nil {
				t.Fatalf("AcquireRootLock: %v", err)
			}

			for _, args := range [][]string{
				{"apply", "--with", "editorconfig", "."},
				{"update", "."},
				{"drift", "--repair"},
				{"accept", "main.go"},
				{"unmanage", "main.go"},
			} {
				resetFlags()
				err := executeCLI(args...)
				if !errors.Is(err, transaction.ErrBusy) {
					t.Errorf("%v error = %v, want ErrBusy (lock-before-load)", args, err)
				}
				if code := commandExitCode(err, nil); code != fileutil.ExitBusy {
					t.Errorf("%v exit code = %d, want %d", args, code, fileutil.ExitBusy)
				}
			}
			got, readErr := os.ReadFile(manifestPath) //nolint:gosec // test fixture path
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != fixture.manifest {
				t.Errorf("busy run changed manifest: got %q, want %q", got, fixture.manifest)
			}
			if err := lock.Release(); err != nil {
				t.Fatalf("release lock: %v", err)
			}
			requireIssue270NoResidue(t, root)
		})
	}
}

func TestIssue270_CommandSequenceLeavesNoStateLeak(t *testing.T) {
	resetFlags()
	t.Cleanup(resetFlags)
	work := t.TempDir()
	t.Chdir(work)

	sequence := [][]string{
		{"apply", "--bogus"},
		{"apply", "--with", "bogus"},
		{"apply", "--set", "bad"},
		{"new", "demo", "--bogus"},
		{"new", "demo", "--set", "bad"},
		{"apply", "--conflict-strategy", "bogus"},
		{"apply", "--with", "bogus"},
		{"update", "--bogus"},
		{"update", "--with", "bogus"},
	}
	for _, args := range sequence {
		resetNewFlags()
		applySetFlag = nil
		if err := executeCLI(args...); err == nil {
			t.Errorf("%v unexpectedly succeeded", args)
		}
		if _, statErr := os.Stat(filepath.Join(work, "demo")); !os.IsNotExist(statErr) {
			t.Errorf("%v created demo directory (stat err: %v)", args, statErr)
		}
		requireIssue270NoResidue(t, work)
	}

	resetNewFlags()
	err := executeCLI("new", "demo", "--set", "bogus=1")
	if err == nil {
		t.Fatal("unknown --set key new succeeded")
	}
	if _, statErr := os.Stat(filepath.Join(work, "demo")); !os.IsNotExist(statErr) {
		t.Errorf("semantic --set error created demo (stat err: %v)", statErr)
	}
	newSetFlag = nil
}
