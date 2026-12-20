// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/internal/types"
	"scbake/internal/util/fileutil"
)

const limitTestXML = "<project>\n  <build>\n    <plugins>\n    </plugins>\n  </build>\n</project>\n"

func newLimitXMLTask(filePath string) *InsertXMLTask {
	return &InsertXMLTask{
		FilePath:    filePath,
		ElementPath: "/project/build/plugins",
		XMLContent:  `<plugin><artifactId>maven-checkstyle-plugin</artifactId></plugin>`,
		Desc:        "insert plugin",
		TaskPrio:    1201,
	}
}

func xmlTaskContext(dir string, dryRun bool) types.TaskContext {
	return types.TaskContext{
		Ctx:        context.Background(),
		TargetPath: dir,
		Manifest:   &types.Manifest{SbakeVersion: "v1.0.0"},
		DryRun:     dryRun,
	}
}

//nolint:cyclop // assertion-heavy table regression test
func TestInsertXMLTask_CapBoundaryValidateExecuteDryRun(t *testing.T) {
	size := int64(len(limitTestXML))
	for _, tc := range []struct {
		name  string
		limit int64
	}{
		{name: "cap minus one", limit: size - 1},
		{name: "exactly at cap", limit: size},
		{name: "above cap", limit: size + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pom := filepath.Join(dir, "pom.xml")
			if err := os.WriteFile(pom, []byte(limitTestXML), fileutil.FilePerms); err != nil {
				t.Fatalf("write pom: %v", err)
			}
			task := newLimitXMLTask("pom.xml")
			dryTC := xmlTaskContext(dir, true)
			realTC := xmlTaskContext(dir, false)

			if tc.limit < size {
				for name, err := range map[string]error{
					"Validate":        task.validateWithLimit(dryTC, tc.limit),
					"Execute dry-run": task.executeWithLimit(dryTC, tc.limit),
					"Execute real":    task.executeWithLimit(realTC, tc.limit),
				} {
					if err == nil {
						t.Fatalf("%s accepted input at %d bytes under limit %d", name, size, tc.limit)
					}
					want := fmt.Sprintf(`failed to read XML file "pom.xml": input file "pom.xml" exceeds maximum size of %d bytes (observed at least %d bytes)`,
						tc.limit, size)
					if err.Error() != want {
						t.Errorf("%s error = %q, want %q", name, err.Error(), want)
					}
				}
				if got := readTestFile(t, pom); string(got) != limitTestXML {
					t.Errorf("rejected file changed: %q", got)
				}
				return
			}

			// Establish the expected splice through the public default-cap path.
			expectedDir := t.TempDir()
			expectedPom := filepath.Join(expectedDir, "pom.xml")
			if err := os.WriteFile(expectedPom, []byte(limitTestXML), fileutil.FilePerms); err != nil {
				t.Fatalf("write expected pom: %v", err)
			}
			if err := newLimitXMLTask("pom.xml").Execute(xmlTaskContext(expectedDir, false)); err != nil {
				t.Fatalf("baseline Execute failed: %v", err)
			}
			wantBytes := readTestFile(t, expectedPom)

			if err := task.validateWithLimit(dryTC, tc.limit); err != nil {
				t.Fatalf("Validate at cap failed: %v", err)
			}
			if err := task.executeWithLimit(dryTC, tc.limit); err != nil {
				t.Fatalf("Execute dry-run at cap failed: %v", err)
			}
			afterDry := readTestFile(t, pom)
			if string(afterDry) != limitTestXML {
				t.Fatalf("dry-run modified file: %q", afterDry)
			}
			if err := task.executeWithLimit(realTC, tc.limit); err != nil {
				t.Fatalf("Execute at cap failed: %v", err)
			}
			got := readTestFile(t, pom)
			if string(got) != string(wantBytes) {
				t.Errorf("at-cap Execute output differs from baseline:\n%s\n---\n%s", got, wantBytes)
			}
		})
	}
}

//nolint:cyclop // assertion-heavy table regression test
func TestInsertXMLTask_DefaultCapRejectsOversizedBeforeParse(t *testing.T) {
	dir := t.TempDir()
	pom := filepath.Join(dir, "pom.xml")
	f, err := os.Create(pom) //nolint:gosec // test temp path
	if err != nil {
		t.Fatalf("create pom: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate pom: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close pom: %v", err)
	}
	task := newLimitXMLTask("pom.xml")
	want := fmt.Sprintf(`failed to read XML file "pom.xml": input file "pom.xml" exceeds maximum size of %d bytes (observed at least %d bytes)`,
		fileutil.MaxInputBytes, fileutil.MaxInputBytes+1)
	checks := map[string]func() error{
		"validate":        func() error { return task.Validate(xmlTaskContext(dir, true)) },
		"execute dry-run": func() error { return task.Execute(xmlTaskContext(dir, true)) },
		"execute":         func() error { return task.Execute(xmlTaskContext(dir, false)) },
	}
	for name, check := range checks {
		err := check()
		if err == nil {
			t.Fatalf("%s accepted over-cap XML", name)
		}
		if err.Error() != want {
			t.Errorf("%s error = %q, want %q", name, err.Error(), want)
		}
	}
	info, err := os.Stat(pom)
	if err != nil || info.Size() != fileutil.MaxInputBytes+1 {
		t.Errorf("over-cap pom was modified: info=%v err=%v", info, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "pom.xml" {
		t.Errorf("failed XML insertion left residue: %v", entries)
	}
}

func TestInsertXMLTask_CapErrorControlFilenameSanitized(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot contain control characters")
	}
	dir := t.TempDir()
	name := "pom\x1b]0;x\x07.xml"
	f, err := os.Create(filepath.Join(dir, name)) //nolint:gosec // test temp path
	if err != nil {
		t.Fatalf("create control-name pom: %v", err)
	}
	if err := f.Truncate(fileutil.MaxInputBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate control-name pom: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close control-name pom: %v", err)
	}
	task := newLimitXMLTask(name)
	err = task.Validate(xmlTaskContext(dir, true))
	if err == nil {
		t.Fatal("over-cap control-name XML was accepted")
	}
	if strings.ContainsAny(err.Error(), "\x1b\x07") {
		t.Errorf("error leaked raw control bytes: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Errorf("error = %q, want limit detail", err.Error())
	}
}
