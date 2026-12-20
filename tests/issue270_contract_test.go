// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/filesystem/transaction"
	"scbake/internal/util/fileutil"
)

type issue270Result struct {
	stdout string
	stderr string
	code   int
}

const (
	issue270FutureManifest = `scbake_version = "v99.0.0"
future_top_field = "keep-me"

[[projects]]
name = "demo"
path = "."
language = "go"

[[templates]]
name = "editorconfig"
path = "."
`
	issue270CorruptManifest = `scbake_version = "v0.3.0"
future_top_field = "keep-me"
[[projects]
`
)

// runIssue270 executes the compiled binary with separate stdout/stderr capture
// and isolated XDG/Home directories so registry commands never touch user state.
func runIssue270(t *testing.T, dir string, args ...string) issue270Result {
	t.Helper()
	iso := t.TempDir()
	//nolint:gosec // test-controlled binary and arguments
	cmd := exec.CommandContext(context.Background(), binaryPath, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HOME="+iso,
		"XDG_CONFIG_HOME="+filepath.Join(iso, "config"),
		"XDG_CACHE_HOME="+filepath.Join(iso, "cache"),
		"AppData="+filepath.Join(iso, "AppData"),
		"LocalAppData="+filepath.Join(iso, "LocalAppData"),
		"GIT_AUTHOR_NAME=Test Runner",
		"GIT_AUTHOR_EMAIL=runner@example.invalid",
		"GIT_COMMITTER_NAME=Test Runner",
		"GIT_COMMITTER_EMAIL=runner@example.invalid",
	)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running scbake %v failed without exit status: %v", args, err)
		}
		code = exitErr.ExitCode()
	}
	return issue270Result{stdout: outBuf.String(), stderr: errBuf.String(), code: code}
}

func writeIssue270Manifest(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, fileutil.ManifestFileName)
	if err := os.WriteFile(path, []byte(body), fileutil.PrivateFilePerms); err != nil {
		t.Fatalf("writing fixture manifest: %v", err)
	}
	return path
}

func requireIssue270NoResidue(t *testing.T, root string) {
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

func TestIssue270CompiledRuntimeErrorsSuppressUsage(t *testing.T) { //nolint:cyclop // per-command runtime usage matrix
	corruptDir := t.TempDir()
	writeIssue270Manifest(t, corruptDir, issue270CorruptManifest)
	futureDir := t.TempDir()
	writeIssue270Manifest(t, futureDir, issue270FutureManifest)
	noTemplatesDir := t.TempDir()
	writeIssue270Manifest(t, noTemplatesDir, "")
	newWork := t.TempDir()

	tests := []struct {
		name            string
		dir             string
		args            []string
		want            []string
		wantStdout      string
		absentAfter     string
		ignoreLeftovers bool
	}{
		{
			name:       "apply corrupt",
			dir:        corruptDir,
			args:       []string{"apply", "--with", "editorconfig", "."},
			want:       []string{"failed to decode manifest", "recovery:", "scbake recover"},
			wantStdout: "Loading manifest",
		},
		{
			name:       "update corrupt",
			dir:        corruptDir,
			args:       []string{"update", "."},
			want:       []string{"failed to decode manifest", "recovery:", "scbake recover"},
			wantStdout: "Loading manifest",
		},
		{
			name:       "apply future",
			dir:        futureDir,
			args:       []string{"apply", "--with", "editorconfig", "."},
			want:       []string{"created by a newer scbake", "upgrade scbake"},
			wantStdout: "Loading manifest",
		},
		{
			name:       "update future",
			dir:        futureDir,
			args:       []string{"update", "."},
			want:       []string{"created by a newer scbake", "upgrade scbake"},
			wantStdout: "Loading manifest",
		},
		{
			name: "apply unknown template",
			dir:  t.TempDir(),
			args: []string{"apply", "--with", "bogus", "."},
			want: []string{"unknown template: bogus"},
		},
		{
			name:       "update no templates",
			dir:        noTemplatesDir,
			args:       []string{"update", "."},
			want:       []string{"records no templates"},
			wantStdout: "Loading manifest",
		},
		{
			name:        "new unknown template",
			dir:         newWork,
			args:        []string{"new", "demo", "--with", "bogus"},
			want:        []string{"bogus"},
			absentAfter: "demo",
		},
		{
			name:        "new missing selection",
			dir:         newWork,
			args:        []string{"new", "sub"},
			want:        []string{"no language or templates specified"},
			absentAfter: "sub",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := runIssue270(t, tc.dir, tc.args...)
			if res.code != 1 {
				t.Errorf("exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
			}
			if !strings.Contains(res.stderr, "Error:") {
				t.Errorf("stderr missing error prefix:\n%s", res.stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(res.stderr, want) {
					t.Errorf("stderr missing %q:\n%s", want, res.stderr)
				}
			}
			if strings.Contains(res.stderr, "Usage:") || strings.Contains(res.stdout, "Usage:") {
				t.Errorf("runtime error printed usage\nstdout:\n%s\nstderr:\n%s", res.stdout, res.stderr)
			}
			if tc.wantStdout != "" && !strings.Contains(res.stdout, tc.wantStdout) {
				t.Errorf("stdout missing progress %q:\n%s", tc.wantStdout, res.stdout)
			}
			if strings.Contains(res.stderr, "Loading manifest") {
				t.Errorf("progress leaked to stderr:\n%s", res.stderr)
			}
			if tc.absentAfter != "" {
				if _, err := os.Stat(filepath.Join(tc.dir, tc.absentAfter)); !os.IsNotExist(err) {
					t.Errorf("rejected new left %q (stat err: %v)", tc.absentAfter, err)
				}
			}
			if !tc.ignoreLeftovers {
				requireIssue270NoResidue(t, tc.dir)
			}
		})
	}
}

func TestIssue270CompiledUsageErrorsPrintUsage(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		want      string
		noCreated string
	}{
		{name: "apply unknown flag", args: []string{"apply", "--bogus"}, want: "unknown flag: --bogus"},
		{name: "update unknown flag", args: []string{"update", "--bogus"}, want: "unknown flag: --bogus"},
		{name: "new unknown flag", args: []string{"new", "demo", "--bogus"}, want: "unknown flag: --bogus", noCreated: "demo"},
		{name: "apply arg count", args: []string{"apply", "a", "b"}, want: "arg(s)"},
		{name: "update arg count", args: []string{"update", "a", "b"}, want: "arg(s)"},
		{name: "new missing arg", args: []string{"new"}, want: "arg(s)"},
		{name: "new extra arg", args: []string{"new", "a", "b"}, want: "arg(s)"},
		{name: "apply bad conflict strategy", args: []string{"apply", "--conflict-strategy", "bogus"}, want: "invalid conflict strategy"},
		{name: "update bad conflict strategy", args: []string{"update", "--conflict-strategy", "bogus"}, want: "invalid conflict strategy"},
		{name: "new bad conflict strategy", args: []string{"new", "demo", "--conflict-strategy", "bogus"}, want: "invalid conflict strategy", noCreated: "demo"},
		{name: "apply malformed set", args: []string{"apply", "--set", "bad"}, want: `invalid --set value "bad"`},
		{name: "new malformed set", args: []string{"new", "demo", "--set", "bad"}, want: `invalid --set value "bad"`, noCreated: "demo"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			res := runIssue270(t, dir, tc.args...)
			if res.code != 1 {
				t.Errorf("exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
			}
			if !strings.Contains(res.stderr, tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, res.stderr)
			}
			if strings.Count(res.stderr, "Usage:") != 1 {
				t.Errorf("stderr should contain usage exactly once:\n%s", res.stderr)
			}
			if strings.Contains(res.stdout, "Usage:") {
				t.Errorf("usage printed to stdout:\n%s", res.stdout)
			}
			if !strings.HasSuffix(res.stderr, "\n") {
				t.Errorf("usage output missing trailing newline: %q", res.stderr)
			}
			if tc.noCreated != "" {
				if _, err := os.Stat(filepath.Join(dir, tc.noCreated)); !os.IsNotExist(err) {
					t.Errorf("usage error created %q (stat err: %v)", tc.noCreated, err)
				}
			}
			requireIssue270NoResidue(t, dir)
		})
	}
}

func TestIssue270CompiledHelpAndBaselineUsageUnchanged(t *testing.T) { //nolint:cyclop // help and baseline-command matrix
	for _, args := range [][]string{
		{"apply", "--help"},
		{"apply", "-h"},
		{"update", "--help"},
		{"new", "--help"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			dir := t.TempDir()
			res := runIssue270(t, dir, args...)
			if res.code != 0 {
				t.Errorf("%v exit code = %d, want 0\nstderr:\n%s", args, res.code, res.stderr)
			}
			if !strings.Contains(res.stdout, "Usage:") {
				t.Errorf("%v help did not print usage on stdout:\n%s", args, res.stdout)
			}
			if strings.Contains(res.stderr, "Usage:") {
				t.Errorf("%v help printed usage on stderr:\n%s", args, res.stderr)
			}
			requireIssue270NoResidue(t, dir)
		})
	}

	// Silenced commands keep their baseline behavior: even flags/args print no
	// usage, and runtime errors are silent about usage too.
	corruptDir := t.TempDir()
	writeIssue270Manifest(t, corruptDir, issue270CorruptManifest)
	futureDir := t.TempDir()
	writeIssue270Manifest(t, futureDir, issue270FutureManifest)
	silenced := []struct {
		name string
		dir  string
		args []string
		want string
	}{
		{name: "accept unknown flag", dir: t.TempDir(), args: []string{"accept", "--bogus", "main.go"}, want: "unknown flag"},
		{name: "accept arg count", dir: t.TempDir(), args: []string{"accept"}, want: "arg(s)"},
		{name: "drift unknown flag", dir: t.TempDir(), args: []string{"drift", "--bogus"}, want: "unknown flag"},
		{name: "unmanage unknown flag", dir: t.TempDir(), args: []string{"unmanage", "--bogus", "main.go"}, want: "unknown flag"},
		{name: "unmanage arg count", dir: t.TempDir(), args: []string{"unmanage"}, want: "arg(s)"},
		{name: "accept corrupt manifest", dir: corruptDir, args: []string{"accept", "main.go"}, want: "failed to decode manifest"},
		{name: "unmanage corrupt manifest", dir: corruptDir, args: []string{"unmanage", "main.go"}, want: "failed to decode manifest"},
		{name: "drift corrupt manifest", dir: corruptDir, args: []string{"drift"}, want: "failed to decode manifest"},
		{name: "drift future manifest", dir: futureDir, args: []string{"drift"}, want: "created by a newer scbake"},
		{name: "list corrupt manifest", dir: corruptDir, args: []string{"list", "projects"}, want: "failed to decode manifest"},
		{name: "list future manifest", dir: futureDir, args: []string{"list", "projects"}, want: "created by a newer scbake"},
		{name: "drift missing manifest", dir: t.TempDir(), args: []string{"drift"}, want: "no scbake.toml found"},
	}
	for _, tc := range silenced {
		t.Run(tc.name, func(t *testing.T) {
			res := runIssue270(t, tc.dir, tc.args...)
			if res.code != 1 {
				t.Errorf("exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
			}
			if !strings.Contains(res.stderr, tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, res.stderr)
			}
			if strings.Contains(res.stderr, "Usage:") || strings.Contains(res.stdout, "Usage:") {
				t.Errorf("silenced command printed usage\nstdout:\n%s\nstderr:\n%s", res.stdout, res.stderr)
			}
		})
	}

	// Out-of-scope runtime errors keep their baseline usage behavior.
	recoverDir := t.TempDir()
	txDir := filepath.Join(recoverDir, fileutil.InternalDir, fileutil.TmpDir, "tx-1")
	if err := os.MkdirAll(txDir, 0o700); err != nil {
		t.Fatalf("mkdir pending transaction: %v", err)
	}
	if err := os.WriteFile(filepath.Join(txDir, "journal.jsonl"), []byte("not-json\n"), 0o600); err != nil {
		t.Fatalf("write invalid journal: %v", err)
	}
	outOfScope := []struct {
		name string
		dir  string
		args []string
		want string
	}{
		{name: "recover runtime", dir: recoverDir, args: []string{"recover"}, want: "journal"},
		{name: "template pull runtime", dir: t.TempDir(), args: []string{"template", "pull", "editorconfig"}, want: "no registries configured"},
		{name: "help unknown topic", dir: t.TempDir(), args: []string{"help", "bogus"}, want: "unknown help topic"},
		{name: "template unknown group", dir: t.TempDir(), args: []string{"template", "bogus"}, want: "unknown command"},
	}
	for _, tc := range outOfScope {
		t.Run(tc.name, func(t *testing.T) {
			res := runIssue270(t, tc.dir, tc.args...)
			if res.code != 1 {
				t.Errorf("exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
			}
			if !strings.Contains(res.stderr, tc.want) {
				t.Errorf("stderr missing %q:\n%s", tc.want, res.stderr)
			}
			if !strings.Contains(res.stderr, "Usage:") {
				t.Errorf("baseline usage output disappeared:\n%s", res.stderr)
			}
		})
	}
}

func TestIssue270CompiledBusyLockBeatsManifestRejection(t *testing.T) { //nolint:cyclop // fixture and busy command matrix
	fixtures := []struct {
		name     string
		manifest string
	}{
		{name: "future", manifest: issue270FutureManifest},
		{name: "corrupt", manifest: issue270CorruptManifest},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			root := t.TempDir()
			manifestPath := writeIssue270Manifest(t, root, fixture.manifest)
			lock, err := transaction.AcquireRootLock(root)
			if err != nil {
				t.Fatalf("AcquireRootLock: %v", err)
			}
			for _, args := range [][]string{
				{"apply", "--with", "editorconfig", "."},
				{"update", "."},
				{"drift", "--repair"},
			} {
				res := runIssue270(t, root, args...)
				if res.code != fileutil.ExitBusy {
					t.Errorf("%v exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s",
						args, res.code, fileutil.ExitBusy, res.stdout, res.stderr)
				}
				if !strings.Contains(res.stderr, "another scbake process is operating") {
					t.Errorf("%v stderr missing busy explanation:\n%s", args, res.stderr)
				}
				if strings.Contains(res.stderr, "Usage:") || strings.Contains(res.stdout, "Usage:") {
					t.Errorf("%v busy runtime error printed usage:\n%s", args, res.stderr)
				}
			}
			got, readErr := os.ReadFile(manifestPath) //nolint:gosec // test fixture path
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != fixture.manifest {
				t.Errorf("busy run mutated manifest: got %q, want %q", got, fixture.manifest)
			}
			if err := lock.Release(); err != nil {
				t.Fatalf("release lock: %v", err)
			}
			requireIssue270NoResidue(t, root)
		})
	}
}

func TestIssue270CompiledNewInCorruptDirectoryIsIsolated(t *testing.T) {
	root := t.TempDir()
	manifestPath := writeIssue270Manifest(t, root, issue270CorruptManifest)
	res := runIssue270(t, root, "new", "demo", "--with", "editorconfig")
	if res.code != 0 {
		t.Fatalf("new in corrupt directory exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", fileutil.ManifestFileName)); err != nil {
		t.Errorf("new did not create project manifest: %v", err)
	}
	got, err := os.ReadFile(manifestPath) //nolint:gosec // test fixture path
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != issue270CorruptManifest {
		t.Errorf("new mutated the parent corrupt manifest: got %q", got)
	}
	requireIssue270NoResidue(t, root)
}

func TestIssue270CompiledSanitizesVersionAndDecodeDetails(t *testing.T) { //nolint:cyclop // sanitization fixture and command matrix
	versionDir := t.TempDir()
	// TOML escapes decode to raw ESC, BEL, and bidi override bytes in the value.
	writeIssue270Manifest(t, versionDir,
		"scbake_version = \"v0.3.0\\u001B[31m\\u0007\\u202E\"\n")
	longVersionDir := t.TempDir()
	writeIssue270Manifest(t, longVersionDir,
		"scbake_version = \"bogus"+strings.Repeat("x", 400)+"\"\n")
	corruptDir := t.TempDir()
	writeIssue270Manifest(t, corruptDir,
		"scbake_version = \"v0.3.0\"\n[[projects]\u001b[31m\u202e]\n")

	commands := [][]string{
		{"list", "projects"},
		{"apply", "--with", "editorconfig", "."},
		{"update", "."},
		{"accept", "main.go"},
		{"unmanage", "main.go"},
	}

	for _, fixture := range []struct {
		name    string
		dir     string
		want    string
		bounded bool
	}{
		{name: "version controls", dir: versionDir, want: "invalid scbake_version"},
		{name: "corrupt controls", dir: corruptDir, want: "failed to decode manifest"},
		{name: "long version", dir: longVersionDir, want: "invalid scbake_version", bounded: true},
	} {
		for _, args := range commands {
			t.Run(fixture.name+"/"+strings.Join(args, "_"), func(t *testing.T) {
				res := runIssue270(t, fixture.dir, args...)
				if res.code != 1 {
					t.Errorf("exit code = %d, want 1\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
				}
				if !strings.Contains(res.stderr, fixture.want) {
					t.Errorf("stderr missing %q:\n%s", fixture.want, res.stderr)
				}
				if strings.Contains(res.stderr, "Usage:") || strings.Contains(res.stdout, "Usage:") {
					t.Errorf("runtime error printed usage:\n%s", res.stderr)
				}
				for _, output := range []string{res.stdout, res.stderr} {
					for _, r := range []rune{'\x1b', '\x07', '\u202e'} {
						if strings.ContainsRune(output, r) {
							t.Errorf("output contains raw control %q:\n%q", r, output)
						}
					}
				}
				if fixture.bounded && (len(res.stderr) > 2048 || !strings.Contains(res.stderr, "...")) {
					t.Errorf("long version output not bounded/truncated (len=%d):\n%s", len(res.stderr), res.stderr)
				}
				if fixture.name == "corrupt controls" && !strings.Contains(res.stderr, "try 'scbake recover'") {
					t.Errorf("decode guidance missing recover hint:\n%s", res.stderr)
				}
			})
		}
	}
}
