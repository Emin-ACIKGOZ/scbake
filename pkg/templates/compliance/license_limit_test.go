// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package compliance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
	"scbake/pkg/tasks"
)

func writeOversizedComplianceFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create oversized file: %v", err)
	}
	if _, err := f.WriteString("OVERSIZED-COMPLIANCE-BYTES\n"); err != nil {
		_ = f.Close()
		t.Fatalf("write oversized prefix: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close oversized file: %v", err)
	}
}

func complianceFileHash(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func seedComplianceLicense(t *testing.T) (string, *types.Manifest) {
	t.Helper()
	root := t.TempDir()
	manifest := &types.Manifest{
		Metadata: map[string]string{"license": "MIT", "copyright_holder": "Cap Holder"},
	}
	if err := (&LicenseTask{TaskPrio: 100}).Execute(types.TaskContext{
		Ctx:        context.Background(),
		TargetPath: root,
		Manifest:   manifest,
	}); err != nil {
		t.Fatalf("seeding LICENSE failed: %v", err)
	}
	return root, manifest
}

func TestLicenseTask_OverCapUpdateFailsClosedAcrossStrategies(t *testing.T) {
	strategies := []string{
		types.ConflictMerge,
		types.ConflictArtifact,
		types.ConflictFail,
		types.ConflictKeepLocal,
		types.ConflictOverwrite,
	}
	wantErr := fmt.Sprintf(`input file "LICENSE" exceeds maximum size of %d bytes (observed at least %d bytes)`,
		fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)

	for _, strategy := range strategies {
		t.Run(strategy, func(t *testing.T) {
			root, manifest := seedComplianceLicense(t)
			licensePath := filepath.Join(root, "LICENSE")
			writeOversizedComplianceFile(t, licensePath)
			beforeHash := complianceFileHash(t, licensePath)

			dryTC := types.TaskContext{
				Ctx:              context.Background(),
				TargetPath:       root,
				Manifest:         manifest,
				DryRun:           true,
				Update:           true,
				ConflictStrategy: strategy,
			}
			realTC := dryTC
			realTC.DryRun = false

			checks := map[string]error{
				"Validate": (&LicenseTask{}).Validate(dryTC),
				"Execute":  (&LicenseTask{}).Execute(realTC),
			}
			for name, err := range checks {
				if err == nil {
					t.Fatalf("%s accepted over-cap LICENSE under %s", name, strategy)
				}
				if !strings.Contains(err.Error(), wantErr) {
					t.Errorf("%s error = %q, want it to contain %q", name, err.Error(), wantErr)
				}
				if !errors.Is(err, fileutil.ErrFileTooLarge) {
					t.Errorf("%s error = %v, want ErrFileTooLarge", name, err)
				}
			}
			if afterHash := complianceFileHash(t, licensePath); afterHash != beforeHash {
				t.Errorf("local oversized LICENSE changed: %s -> %s", beforeHash, afterHash)
			}
			info, err := os.Stat(licensePath)
			if err != nil || info.Size() != fileutil.MaxInputBytes+1 {
				t.Errorf("local LICENSE size = %v (err %v), want %d", info, err, fileutil.MaxInputBytes+1)
			}
			if _, err := os.Stat(licensePath + ".scbake-new"); !os.IsNotExist(err) {
				t.Errorf("over-cap LICENSE update created an artifact (stat err: %v)", err)
			}
		})
	}
}

//nolint:cyclop // assertion-heavy strategy matrix regression test
func TestLicenseTask_OverCapBaseRepairFailsClosedAcrossStrategies(t *testing.T) {
	strategies := []string{
		types.ConflictMerge,
		types.ConflictArtifact,
		types.ConflictFail,
		types.ConflictKeepLocal,
		types.ConflictOverwrite,
	}
	baseRelPath := tasks.BaseShadowRelPath("LICENSE")
	wantErr := fmt.Sprintf("reading pristine base for %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
		"LICENSE", baseRelPath, fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)

	for _, strategy := range strategies {
		t.Run(strategy, func(t *testing.T) {
			root, manifest := seedComplianceLicense(t)
			licensePath := filepath.Join(root, "LICENSE")
			basePath := filepath.Join(root, baseRelPath)
			writeOversizedComplianceFile(t, basePath)
			beforeLicenseHash := complianceFileHash(t, licensePath)
			beforeBaseHash := complianceFileHash(t, basePath)

			dryTC := types.TaskContext{
				Ctx:              context.Background(),
				TargetPath:       root,
				Manifest:         manifest,
				DryRun:           true,
				Update:           true,
				ConflictStrategy: strategy,
				PlannedWrites:    make(map[string]types.PlannedWrite),
			}
			realTC := dryTC
			realTC.DryRun = false
			realTC.PlannedWrites = nil

			checks := map[string]error{
				"Validate": (&LicenseTask{}).Validate(dryTC),
				"Execute":  (&LicenseTask{}).Execute(realTC),
			}
			for name, err := range checks {
				if err == nil {
					t.Fatalf("%s accepted over-cap LICENSE base under %s", name, strategy)
				}
				if !strings.Contains(err.Error(), wantErr) {
					t.Errorf("%s error = %q, want it to contain %q", name, err.Error(), wantErr)
				}
				if !errors.Is(err, fileutil.ErrFileTooLarge) {
					t.Errorf("%s error = %v, want ErrFileTooLarge", name, err)
				}
			}
			if afterHash := complianceFileHash(t, licensePath); afterHash != beforeLicenseHash {
				t.Errorf("clean local LICENSE changed: %s -> %s", beforeLicenseHash, afterHash)
			}
			if afterHash := complianceFileHash(t, basePath); afterHash != beforeBaseHash {
				t.Errorf("over-cap committed base changed: %s -> %s", beforeBaseHash, afterHash)
			}
			info, err := os.Stat(basePath)
			if err != nil || info.Size() != fileutil.MaxInputBytes+1 {
				t.Errorf("committed base size = %v (err %v), want %d", info, err, fileutil.MaxInputBytes+1)
			}
			if _, err := os.Stat(licensePath + ".scbake-new"); !os.IsNotExist(err) {
				t.Errorf("over-cap base update created an artifact (stat err: %v)", err)
			}
		})
	}
}
