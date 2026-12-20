// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
	"scbake/pkg/tasks"
)

func setupComplianceCLIProject(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	t.Chdir(work)
	out, err := runCLI("new", "proj", "--with", "compliance", "--license", "MIT", "--copyright-holder", "Test Corp")
	if err != nil {
		t.Fatalf("preparing compliance project: %v\n%s", err, out)
	}
	project := filepath.Join(work, "proj")
	t.Chdir(project)
	return project
}

func requireNonZeroComplianceExit(t *testing.T, out string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("command succeeded, want non-zero:\n%s", out)
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() == 0 {
		t.Fatalf("exit = %v, want non-zero\n%s", err, out)
	}
}

func TestIssue265ComplianceLicenseOverCapUpdateFailsClosed(t *testing.T) {
	for _, strategy := range []string{"merge", "artifact", "fail", "keep-local", "overwrite"} {
		t.Run(strategy, func(t *testing.T) {
			project := setupComplianceCLIProject(t)
			license := filepath.Join(project, "LICENSE")
			writeOversizedCLIFile(t, license)
			beforeHash := cliFileSHA256(t, license)

			out, err := runCLI("update", "--conflict-strategy", strategy)
			requireNonZeroComplianceExit(t, out, err)
			want := fmt.Sprintf(`task failed (Generate LICENSE file): input file "LICENSE" exceeds maximum size of %d bytes (observed at least %d bytes)`,
				fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q:\n%s", want, out)
			}
			if strings.Contains(out, "writing new template to artifact") {
				t.Errorf("compliance LICENSE update wrongly claimed artifact fallback:\n%s", out)
			}
			if _, statErr := os.Stat(license + ".scbake-new"); !os.IsNotExist(statErr) {
				t.Errorf("over-cap LICENSE update created an artifact (stat err: %v)", statErr)
			}
			if afterHash := cliFileSHA256(t, license); afterHash != beforeHash {
				t.Errorf("local oversized LICENSE changed: %s -> %s", beforeHash, afterHash)
			}
			info, statErr := os.Stat(license)
			if statErr != nil || info.Size() != fileutil.MaxInputBytes+1 {
				t.Errorf("LICENSE size = %v (err %v), want %d", info, statErr, fileutil.MaxInputBytes+1)
			}
			requireNoSCBakeState(t, project)
		})
	}
}

func TestIssue265ComplianceLicenseOverCapBaseUpdateFailsClosed(t *testing.T) {
	baseRelPath := tasks.BaseShadowRelPath("LICENSE")
	want := fmt.Sprintf("task failed (Generate LICENSE file): reading pristine base for %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
		"LICENSE", baseRelPath, fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
	for _, strategy := range []string{"merge", "artifact", "fail", "keep-local", "overwrite"} {
		t.Run(strategy, func(t *testing.T) {
			project := setupComplianceCLIProject(t)
			license := filepath.Join(project, "LICENSE")
			base := filepath.Join(project, baseRelPath)
			writeOversizedCLIFile(t, base)
			beforeLicenseHash := cliFileSHA256(t, license)
			beforeBaseHash := cliFileSHA256(t, base)

			out, err := runCLI("update", "--conflict-strategy", strategy)
			requireNonZeroComplianceExit(t, out, err)
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q:\n%s", want, out)
			}
			if strings.Contains(out, "writing new template to artifact") {
				t.Errorf("compliance LICENSE base repair wrongly claimed artifact fallback:\n%s", out)
			}
			if _, statErr := os.Stat(license + ".scbake-new"); !os.IsNotExist(statErr) {
				t.Errorf("over-cap base update created an artifact (stat err: %v)", statErr)
			}
			if afterHash := cliFileSHA256(t, license); afterHash != beforeLicenseHash {
				t.Errorf("clean local LICENSE changed: %s -> %s", beforeLicenseHash, afterHash)
			}
			if afterHash := cliFileSHA256(t, base); afterHash != beforeBaseHash {
				t.Errorf("over-cap committed base changed: %s -> %s", beforeBaseHash, afterHash)
			}
			info, statErr := os.Stat(base)
			if statErr != nil || info.Size() != fileutil.MaxInputBytes+1 {
				t.Errorf("committed base size = %v (err %v), want %d", info, statErr, fileutil.MaxInputBytes+1)
			}
			requireNoSCBakeState(t, project)
		})
	}
}
