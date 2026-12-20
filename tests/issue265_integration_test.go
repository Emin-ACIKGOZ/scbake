// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/internal/util/fileutil"
	"scbake/pkg/tasks"
)

func writeOversizedCLIFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path) //nolint:gosec // test-controlled temp path
	if err != nil {
		t.Fatalf("create oversized file: %v", err)
	}
	if _, err := f.WriteString("LOCAL-OVERSIZED-BYTES\n"); err != nil {
		_ = f.Close()
		t.Fatalf("write local prefix: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close oversized file: %v", err)
	}
}

func cliFileSHA256(t *testing.T, path string) string {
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

func requireNoSCBakeState(t *testing.T, project string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(project, fileutil.InternalDir)); !os.IsNotExist(err) {
		t.Errorf("command left .scbake state behind (stat err: %v)", err)
	}
}

//nolint:cyclop // assertion-heavy table regression test
func TestIssue265UpdateOverCapStrategyMatrix(t *testing.T) {
	const templateBody = "alpha\nshared\nomega-template\n"

	for _, tc := range []struct {
		name         string
		strategy     string
		wantErr      bool
		wantArtifact bool
		wantRewrite  bool
		wantOutput   []string
	}{
		{
			name:         "merge",
			strategy:     "merge",
			wantArtifact: true,
			wantOutput:   []string{"exceeds maximum input size", "writing new template to artifact"},
		},
		{
			name:         "artifact",
			strategy:     "artifact",
			wantArtifact: true,
			wantOutput:   []string{"exceeds maximum input size", "writing new template to artifact"},
		},
		{
			name:       "fail",
			strategy:   "fail",
			wantErr:    true,
			wantOutput: []string{"exceeds maximum input size", "Makefile"},
		},
		{
			name:       "keep-local",
			strategy:   "keep-local",
			wantOutput: []string{"exceeds maximum input size", "skipping update"},
		},
		{
			name:        "overwrite",
			strategy:    "overwrite",
			wantRewrite: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, override := setupUpdateProject(t, "alpha\nshared\nomega\n")
			makefile := filepath.Join(project, "Makefile")
			writeOversizedCLIFile(t, makefile)
			beforeHash := cliFileSHA256(t, makefile)
			mustWrite(t, filepath.Join(override, "makefile.tpl"), templateBody)

			out, err := runCLI("update", "--conflict-strategy", tc.strategy, "--template-dir", override)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("update --conflict-strategy %s succeeded, want failure:\n%s", tc.strategy, out)
				}
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() == 0 {
					t.Fatalf("update exit = %v, want non-zero\n%s", err, out)
				}
			} else if err != nil {
				t.Fatalf("update --conflict-strategy %s failed: %v\n%s", tc.strategy, err, out)
			}
			for _, want := range tc.wantOutput {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			for _, forbidden := range []string{"user modifications detected", "failed to read existing file"} {
				if tc.strategy != "fail" && strings.Contains(out, forbidden) {
					t.Errorf("output used misleading message %q:\n%s", forbidden, out)
				}
			}

			artifact := makefile + ".scbake-new"
			if tc.wantArtifact {
				got := mustRead(t, artifact)
				if got != templateBody {
					t.Errorf("artifact = %q, want %q", got, templateBody)
				}
			} else if _, statErr := os.Stat(artifact); !os.IsNotExist(statErr) {
				t.Errorf("unexpected artifact (stat err: %v)", statErr)
			}

			if tc.wantRewrite {
				if got := mustRead(t, makefile); got != templateBody {
					t.Errorf("overwritten Makefile = %q, want %q", got, templateBody)
				}
			} else {
				if afterHash := cliFileSHA256(t, makefile); afterHash != beforeHash {
					t.Errorf("local oversized file changed: %s -> %s", beforeHash, afterHash)
				}
				if _, statErr := os.Stat(makefile); statErr != nil {
					t.Errorf("local Makefile missing: %v", statErr)
				} else if info, err := os.Stat(makefile); err == nil && info.Size() != fileutil.MaxInputBytes+1 {
					t.Errorf("local Makefile size = %d, want %d", info.Size(), fileutil.MaxInputBytes+1)
				}
			}
			requireNoSCBakeState(t, project)
		})
	}
}

//nolint:cyclop // assertion-heavy table regression test
func TestIssue265DriftRejectsOversizedInputs(t *testing.T) {
	t.Run("working file", func(t *testing.T) {
		project, _ := setupUpdateProject(t, "alpha\nshared\nomega\n")
		writeOversizedCLIFile(t, filepath.Join(project, "Makefile"))
		out, err := runCLI("drift")
		requireNonZeroExit(t, out, err)
		want := fmt.Sprintf(`inspecting managed file "Makefile": input file "Makefile" exceeds maximum size of %d bytes (observed at least %d bytes)`,
			fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
		if !strings.Contains(out, want) {
			t.Errorf("drift output missing %q:\n%s", want, out)
		}
		if strings.Contains(out, "No drift detected") {
			t.Errorf("drift reported clean output on cap failure:\n%s", out)
		}
	})

	t.Run("committed base", func(t *testing.T) {
		project, _ := setupUpdateProject(t, "alpha\nshared\nomega\n")
		writeOversizedCLIFile(t, filepath.Join(project, fileutil.CommittedBaseDir, "Makefile"))
		out, err := runCLI("drift")
		requireNonZeroExit(t, out, err)
		want := fmt.Sprintf("inspecting committed base for %q: input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
			"Makefile", tasks.BaseShadowRelPath("Makefile"), fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
		if !strings.Contains(out, want) {
			t.Errorf("drift output missing %q:\n%s", want, out)
		}
		if strings.Contains(out, "No drift detected") {
			t.Errorf("drift reported clean output on base cap failure:\n%s", out)
		}
	})

	t.Run("manifest", func(t *testing.T) {
		project, _ := setupUpdateProject(t, "alpha\nshared\nomega\n")
		manifestPath := filepath.Join(project, fileutil.ManifestFileName)
		f, err := os.Create(manifestPath) //nolint:gosec // test temp path
		if err != nil {
			t.Fatalf("create oversized manifest: %v", err)
		}
		if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
			_ = f.Close()
			t.Fatalf("truncate manifest: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close manifest: %v", err)
		}
		out, err := runCLI("drift")
		requireNonZeroExit(t, out, err)
		for _, want := range []string{
			"failed to read manifest",
			fmt.Sprintf(`input file "scbake.toml" exceeds maximum size of %d bytes`, fileutil.MaxInputBytes),
			fmt.Sprintf("observed at least %d bytes", fileutil.MaxInputBytes+1),
		} {
			if !strings.Contains(out, want) {
				t.Errorf("drift output missing %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "failed to decode manifest") {
			t.Errorf("over-cap manifest reached TOML decode:\n%s", out)
		}
	})

	t.Run("control-character key sanitized", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows file names cannot contain control characters")
		}
		key := "bad\x1b]0;x\x07.txt"
		root := t.TempDir()
		t.Chdir(root)
		writeOversizedCLIFile(t, filepath.Join(root, key))
		var quoted strings.Builder
		quoted.WriteByte('"')
		for _, r := range key {
			if r < 0x20 || r == 0x7f || r == '"' || r == '\\' {
				fmt.Fprintf(&quoted, `\u%04x`, r)
				continue
			}
			quoted.WriteRune(r)
		}
		quoted.WriteByte('"')
		mustWrite(t, filepath.Join(root, fileutil.ManifestFileName),
			"scbake_version = \"v0.3.0\"\n\n[managed_files]\n"+quoted.String()+" = \"deadbeef\"\n")
		out, err := runCLI("drift")
		requireNonZeroExit(t, out, err)
		if strings.ContainsAny(out, "\x1b\x07") {
			t.Errorf("drift output leaked raw control bytes: %q", out)
		}
		if !strings.Contains(out, "exceeds maximum size") {
			t.Errorf("drift output missing cap detail:\n%s", out)
		}
	})
}

func TestIssue265DriftRepairOverCapLocalExitsNonZero(t *testing.T) {
	const templateBody = "alpha\nshared\nomega-template\n"
	project, override := setupUpdateProject(t, "alpha\nshared\nomega\n")
	makefile := filepath.Join(project, "Makefile")
	writeOversizedCLIFile(t, makefile)
	beforeHash := cliFileSHA256(t, makefile)
	mustWrite(t, filepath.Join(override, "makefile.tpl"), templateBody)

	out, err := runCLI("drift", "--repair", "--conflict-strategy", "merge", "--template-dir", override)
	if err == nil {
		t.Fatalf("drift --repair over-cap local succeeded, want non-zero:\n%s", out)
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("drift --repair exit = %v, want 1\n%s", err, out)
	}
	for _, want := range []string{
		"exceeds maximum input size",
		"writing new template to artifact",
		"re-checking drift after repair",
		`inspecting managed file "Makefile"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("drift --repair output missing %q:\n%s", want, out)
		}
	}
	if afterHash := cliFileSHA256(t, makefile); afterHash != beforeHash {
		t.Errorf("drift --repair changed local oversized file: %s -> %s", beforeHash, afterHash)
	}
	if got := mustRead(t, makefile+".scbake-new"); got != templateBody {
		t.Errorf("artifact = %q, want %q", got, templateBody)
	}
	requireNoSCBakeState(t, project)
}
