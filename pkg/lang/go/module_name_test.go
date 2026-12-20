// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package golang

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"scbake/pkg/tasks"
)

// TestModuleNameForRejectsReservedTargets is the command-adjacent guard for
// #263: a filesystem-root or parent target must fail at plan time instead of
// producing "/" or ".." as a module path.
func TestModuleNameForRejectsReservedTargets(t *testing.T) {
	for _, target := range []string{"/", "..", ".", ""} {
		if target == "." {
			continue // "." is a legitimate real-`new` target, covered below.
		}
		if name, err := moduleNameFor(target, nil); err == nil {
			t.Errorf("moduleNameFor(%q) = %q, want an error", target, name)
		}
	}
}

// TestModuleNameForDotUsesInvocationDirectory keeps the real-`new` path working:
// "." resolves to the directory the process is already inside.
func TestModuleNameForDotUsesInvocationDirectory(t *testing.T) {
	dir := t.TempDir()
	original, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	want := strings.ToLower(filepath.Base(dir))
	for _, target := range []string{".", "./", ".//", "./."} {
		name, err := moduleNameFor(target, nil)
		if err != nil {
			t.Fatalf("moduleNameFor(%q) failed: %v", target, err)
		}
		if name != want {
			t.Errorf("moduleNameFor(%q) = %q, want %q", target, name, want)
		}
	}
}

func TestModuleNameForDefaultValidatesGoLocalGrammar(t *testing.T) { //nolint:cyclop // table-driven acceptance and rejection assertions
	valid := []struct{ in, want string }{
		{"my cool app", "my-cool-app"},
		{"My.Project_2", "my.project_2"},
		{"123abc", "123abc"},
		{"ap3", "ap3"},
		{".hidden", ".hidden"},
		{"a..b", "a..b"},
		{"foo..bar", "foo..bar"},
		{"a+b", "a+b"},
		{"a~b", "a~b"},
		{"foo-", "foo-"},
		{"con+foo", "con+foo"},
		{"com0", "com0"},
		{"a.b~1", "a.b~1"},
		{"a.~1", "a.~1"},
		{"..a", "..a"},
		{"foo~", "foo~"},
		{"go.foo", "go.foo"},
		{"Example.COM", "example.com"},
		{"A_B", "a_b"},
		{"\u212a", "k"},
		{"\u0130", "i"},
	}
	for _, tc := range valid {
		got, err := moduleNameFor(tc.in, nil)
		if err != nil {
			t.Errorf("moduleNameFor(%q) error = %v, want %q", tc.in, err, tc.want)
			continue
		}
		if got != tc.want {
			t.Errorf("moduleNameFor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		`a"b`, "a\nb", "a\tb", "a\rb", "a\x1bb", "a\x7fb",
		"a;b", "a*b", "a?b", "a[b]", "a{b}", "a|b", "a<b", "a>b",
		"a'b", "a%20b", "a#b", "a@b", "a(b)", "a,b", "a=b", "a`b", "a$b", "a&b", "a!b",
		"café", "日本語", "a\xffb",
		"foo.", "con", "CON", "nul", "con.foo", "com1", "lpt9",
		"foo~1", "foo~1.x", "a~1.b", "...",
		"go", "Go", "toolchain", "TOOLCHAIN",
	}
	for _, in := range invalid {
		got, err := moduleNameFor(in, nil)
		if err == nil {
			t.Errorf("moduleNameFor(%q) = %q, nil; want an error", in, got)
			continue
		}
		if got != "" {
			t.Errorf("moduleNameFor(%q) = %q with error %v; want empty result", in, got, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "invalid module name") {
			t.Errorf("moduleNameFor(%q) error = %q; want invalid module name", in, msg)
		}
		for i := 0; i < len(msg); i++ {
			c := msg[i]
			if (c < 0x20 && c != '\n') || c == 0x7f {
				t.Errorf("moduleNameFor(%q) error %q contains raw control byte 0x%02x", in, msg, c)
				break
			}
		}
	}
}

// TestModuleNameForOSPathSemantics pins the baseline filepath.Base boundary:
// backslash and colon are path syntax on Windows, so they produce a valid base
// name there, while the pure segment validator rejects those literal strings
// on every platform.
func TestModuleNameForOSPathSemantics(t *testing.T) {
	for _, in := range []string{`a\b`, "a:b"} {
		got, err := moduleNameFor(in, nil)
		if runtime.GOOS == "windows" {
			if err != nil || got != "b" {
				t.Errorf("Windows moduleNameFor(%q) = %q, %v; want base %q accepted", in, got, err, "b")
			}
			continue
		}
		if err == nil {
			t.Errorf("%s moduleNameFor(%q) = %q, nil; want an error", runtime.GOOS, in, got)
		}
	}

	if got, err := moduleNameFor("dir/b", nil); err != nil || got != "b" {
		t.Errorf("moduleNameFor(%q) = %q, %v; want base %q accepted", "dir/b", got, err, "b")
	}
}

func TestHandlerDefaultRejectsInvalidGoModuleNamesBeforePlanning(t *testing.T) {
	base := t.TempDir()
	// Filesystem-valid directory names that are invalid local Go module names
	// on every supported OS (reserved names, punctuation, Unicode, tilde-device
	// forms). Baseline planned invalid `go mod init` commands for each.
	for _, name := range []string{
		"go", "toolchain", "café", "a;b", "foo~1", "foo~1.x", "a~1.b",
		"a!b", "a'b", "a,b", "a=b", "a$b", "a&b", "a@b", "a#b", "a%20b", "a(b)", "a[b]", "a{b}",
	} {
		target := filepath.Join(base, name)
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatalf("creating target for %q: %v", name, err)
		}
		plan, err := (&Handler{}).GetTasks(target, "", "", nil)
		if err == nil {
			t.Errorf("GetTasks(%q) planned %d tasks for invalid module name %q, want error", name, len(plan), name)
			continue
		}
		if plan != nil {
			t.Errorf("GetTasks(%q) returned plan %v alongside error %v", name, plan, err)
		}
		if !strings.Contains(err.Error(), "could not determine module name") || !strings.Contains(err.Error(), "invalid module name") {
			t.Errorf("GetTasks(%q) error = %q; want module-name failure", name, err)
		}
	}
}

func TestHandlerDefaultAcceptsValidGoModuleNames(t *testing.T) {
	base := t.TempDir()
	cases := []struct{ dir, want string }{
		{"my cool app", "my-cool-app"},
		{"My.Project_2", "my.project_2"},
		{"ap3", "ap3"},
		{".hidden", ".hidden"},
		{"a+b", "a+b"},
		{"a~b", "a~b"},
		{"foo-", "foo-"},
		{"con+foo", "con+foo"},
		{"com0", "com0"},
		{"a.b~1", "a.b~1"},
		{"foo..bar", "foo..bar"},
	}
	for _, tc := range cases {
		target := filepath.Join(base, tc.dir)
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatalf("creating target %q: %v", tc.dir, err)
		}
		plan, err := (&Handler{}).GetTasks(target, "", "", nil)
		if err != nil {
			t.Errorf("GetTasks(%q) failed: %v", tc.dir, err)
			continue
		}
		if len(plan) != 4 {
			t.Errorf("GetTasks(%q) planned %d tasks, want 4", tc.dir, len(plan))
			continue
		}
		initTask, ok := plan[2].(*tasks.ExecCommandTask)
		if !ok {
			t.Errorf("GetTasks(%q) task[2] = %T, want *ExecCommandTask", tc.dir, plan[2])
			continue
		}
		if len(initTask.Args) != 3 || initTask.Args[0] != "mod" || initTask.Args[1] != "init" || initTask.Args[2] != tc.want {
			t.Errorf("GetTasks(%q) init args = %q, want [mod init %s]", tc.dir, initTask.Args, tc.want)
		}
	}
}

func TestModuleNameForExplicitOverrideIsVerbatimGoDeferred(t *testing.T) {
	for _, explicit := range []string{
		"Example.COM/Acme/GM", "github.com/acme/gm/v2", "github.com/acme/gm.git",
		"ap3", ".hidden", "a+b", "a~b", "a:b", `a\b`, `a"b`, "foo.", "con", "go", "toolchain",
	} {
		got, err := moduleNameFor("dir", map[string]string{"module_path": explicit})
		if err != nil {
			t.Errorf("moduleNameFor explicit %q error = %v, want verbatim", explicit, err)
			continue
		}
		if got != explicit {
			t.Errorf("moduleNameFor explicit %q = %q, want verbatim", explicit, got)
		}
	}
	for _, explicit := range []string{"-x", " --", " a", "a ", "a b", "a\tb", "a\nb"} {
		if got, err := moduleNameFor("dir", map[string]string{"module_path": explicit}); err == nil {
			t.Errorf("moduleNameFor explicit %q = %q, nil; want plan-time rejection", explicit, got)
		}
	}
}
