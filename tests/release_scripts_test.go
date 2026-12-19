// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package integration

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const scriptTestSHA = "0123456789abcdef0123456789abcdef01234567"

func scriptTestBash(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("release scripts require bash on POSIX")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	return bash
}

func runReleaseScript(t *testing.T, bash, name string, args []string, env map[string]string) (string, string, error) {
	t.Helper()

	root := moduleRoot(t)
	script := filepath.Join(root, ".github", "scripts", name)
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("%s not found: %v", script, err)
	}
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	ghStub := `#!/bin/sh
printf 'gh %s\n' "$*" >> "$STUB_LOG"
case "$*" in
  *"--method DELETE"*) exit 0 ;;
  *"--method PATCH"*)
    if [ "${STUB_PATCH_FAIL:-0}" = "1" ]; then echo "patch failed" >&2; exit 1; fi
    printf '%s\n' "https://github.com/owner/repo/releases/123"
    exit 0
    ;;
  *"releases/latest"*)
    case "${STUB_LATEST_FAIL:-0}" in
      1) echo "latest failed" >&2; exit 1 ;;
      404) echo "gh: Not Found (HTTP 404)" >&2; exit 1 ;;
    esac
    printf '%s' "${STUB_LATEST_TAG:-}"
    exit 0
    ;;
  *"releases?per_page=100"*)
    if [ "${STUB_LIST_FAIL:-0}" = "1" ]; then echo "list failed" >&2; exit 1; fi
    printf '%s' "${STUB_RELEASES_LIST:-}"
    exit 0
    ;;
  *"/releases/"*)
    if [ "${STUB_GET_FAIL:-0}" = "1" ]; then echo "get failed" >&2; exit 1; fi
    printf '%s' "${STUB_RELEASE_STATE:-}"
    exit 0
    ;;
esac
exit 0
`
	gitStub := `#!/bin/sh
printf 'git %s\n' "$*" >> "$STUB_LOG"
case "$1" in
  ls-remote)
    if [ "${STUB_LSREMOTE_FAIL:-0}" = "1" ]; then exit 1; fi
    printf '%s' "${STUB_REMOTE_TAGS:-}"
    ;;
  push) exit 0 ;;
esac
`
	writeReleaseTestFile(t, filepath.Join(binDir, "gh"), ghStub, 0o755)
	writeReleaseTestFile(t, filepath.Join(binDir, "git"), gitStub, 0o755)
	logFile := filepath.Join(tmpDir, "calls.log")
	cmd := exec.CommandContext(t.Context(), bash, append([]string{script}, args...)...) //nolint:gosec // fixed test script and arguments
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+logFile,
	)
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	out, err := cmd.CombinedOutput()
	calls, readErr := os.ReadFile(logFile) //nolint:gosec // test artifact
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("read stub log: %v", readErr)
	}
	return string(out), string(calls), err
}

// TestPublishReleaseScriptLatestPolicy is a regression guard for issue #248:
// automatic stable releases become latest, prereleases do not, and manual
// re-releases of older stable tags keep the existing latest pointer.
func TestPublishReleaseScriptLatestPolicy(t *testing.T) {
	bash := scriptTestBash(t)
	cases := []struct {
		name       string
		state      string
		latest     string
		version    string
		prerelease string
		manual     string
		env        map[string]string
		wantError  bool
		wantLog    []string
		forbidLog  []string
	}{
		{
			name:       "automatic stable becomes latest",
			state:      "true\tv0.16.33\tfalse\n",
			version:    "v0.16.33",
			prerelease: "false",
			manual:     "false",
			wantLog:    []string{"--method PATCH", "releases/123", "draft=false", "make_latest=true"},
			forbidLog:  []string{"releases/latest"},
		},
		{
			name:       "automatic prerelease is not latest",
			state:      "true\tv0.16.33-rc.1\ttrue\n",
			version:    "v0.16.33-rc.1",
			prerelease: "true",
			manual:     "false",
			wantLog:    []string{"make_latest=false"},
			forbidLog:  []string{"releases/latest"},
		},
		{
			name:       "manual older stable is not latest",
			state:      "true\tv0.16.31\tfalse\n",
			latest:     "v0.16.32",
			version:    "v0.16.31",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "manual current stable remains latest",
			state:      "true\tv0.16.32\tfalse\n",
			latest:     "v0.16.32",
			version:    "v0.16.32",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "manual newer stable becomes latest",
			state:      "true\tv0.17.0\tfalse\n",
			latest:     "v0.16.32",
			version:    "v0.17.0",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "manual first stable with no published release becomes latest",
			state:      "true\tv0.16.33\tfalse\n",
			version:    "v0.16.33",
			prerelease: "false",
			manual:     "true",
			env:        map[string]string{"STUB_LATEST_FAIL": "404"},
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "manual latest lookup non-404 fails closed",
			state:      "true\tv0.16.33\tfalse\n",
			version:    "v0.16.33",
			prerelease: "false",
			manual:     "true",
			env:        map[string]string{"STUB_LATEST_FAIL": "1"},
			wantError:  true,
			wantLog:    []string{"releases/latest"},
			forbidLog:  []string{"--method PATCH"},
		},
		{
			name:       "manual build metadata is ignored",
			state:      "true\tv1.0.0+build.2\tfalse\n",
			latest:     "v1.0.0+build.1",
			version:    "v1.0.0+build.2",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "manual older core with build metadata is not latest",
			state:      "true\tv0.16.31+meta\tfalse\n",
			latest:     "v0.16.32+meta",
			version:    "v0.16.31+meta",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "manual prerelease suffix is lower than release",
			state:      "true\tv1.0.0-rc.1\tfalse\n",
			latest:     "v1.0.0",
			version:    "v1.0.0-rc.1",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "manual release is higher than prerelease current",
			state:      "true\tv1.0.0\tfalse\n",
			latest:     "v1.0.0-rc.1",
			version:    "v1.0.0",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "prerelease numeric identifiers compare numerically",
			state:      "true\tv1.0.0-rc.10\tfalse\n",
			latest:     "v1.0.0-rc.2",
			version:    "v1.0.0-rc.10",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "prerelease numeric identifier is lower than alphanumeric",
			state:      "true\tv1.0.0-alpha.1\tfalse\n",
			latest:     "v1.0.0-alpha.beta",
			version:    "v1.0.0-alpha.1",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "prerelease alphanumeric identifier is higher than numeric",
			state:      "true\tv1.0.0-alpha.beta\tfalse\n",
			latest:     "v1.0.0-alpha.1",
			version:    "v1.0.0-alpha.beta",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "prerelease longer identifier list is higher",
			state:      "true\tv1.0.0-alpha.beta\tfalse\n",
			latest:     "v1.0.0-alpha",
			version:    "v1.0.0-alpha.beta",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "prerelease lexical identifiers compare lexically",
			state:      "true\tv1.0.0-beta\tfalse\n",
			latest:     "v1.0.0-alpha",
			version:    "v1.0.0-beta",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "minor and patch components compare numerically",
			state:      "true\tv1.10.1\tfalse\n",
			latest:     "v1.9.10",
			version:    "v1.10.1",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "valid build metadata leading zeros are accepted",
			state:      "true\tv1.0.0+build.01\tfalse\n",
			latest:     "v1.0.0+build.001",
			version:    "v1.0.0+build.01",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "oversized numeric core component compares by length",
			state:      "true\tv9223372036854775808.0.0\tfalse\n",
			latest:     "v1.0.0",
			version:    "v9223372036854775808.0.0",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "smaller numeric core is below oversized latest",
			state:      "true\tv1.0.0\tfalse\n",
			latest:     "v9223372036854775808.0.0",
			version:    "v1.0.0",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "oversized equal-length numeric core compares lexically",
			state:      "true\tv20000000000000000000.0.0\tfalse\n",
			latest:     "v19999999999999999999.0.0",
			version:    "v20000000000000000000.0.0",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "oversized numeric prerelease compares by length",
			state:      "true\tv1.0.0-18446744073709551616\tfalse\n",
			latest:     "v1.0.0-1",
			version:    "v1.0.0-18446744073709551616",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "smaller numeric prerelease is below oversized latest",
			state:      "true\tv1.0.0-1\tfalse\n",
			latest:     "v1.0.0-18446744073709551616",
			version:    "v1.0.0-1",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "oversized equal-length numeric prerelease compares lexically",
			state:      "true\tv1.0.0-20000000000000000000\tfalse\n",
			latest:     "v1.0.0-19999999999999999999",
			version:    "v1.0.0-20000000000000000000",
			prerelease: "false",
			manual:     "true",
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "mixed-case prerelease compares bytewise under non-C locale",
			state:      "true\tv1.0.0-a\tfalse\n",
			latest:     "v1.0.0-B",
			version:    "v1.0.0-a",
			prerelease: "false",
			manual:     "true",
			env:        map[string]string{"LC_ALL": "en_US.utf8", "LANG": "en_US.utf8"},
			wantLog:    []string{"releases/latest", "make_latest=true"},
		},
		{
			name:       "mixed-case prerelease reverse order under non-C locale",
			state:      "true\tv1.0.0-B\tfalse\n",
			latest:     "v1.0.0-a",
			version:    "v1.0.0-B",
			prerelease: "false",
			manual:     "true",
			env:        map[string]string{"LC_ALL": "en_US.utf8", "LANG": "en_US.utf8"},
			wantLog:    []string{"releases/latest", "make_latest=false"},
		},
		{
			name:       "malformed leading-zero core version is refused",
			state:      "true\tv01.0.0\tfalse\n",
			version:    "v01.0.0",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed leading-zero patch version is refused",
			state:      "true\tv1.0.00\tfalse\n",
			version:    "v1.0.00",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed leading-zero prerelease identifier is refused",
			state:      "true\tv1.0.0-01\tfalse\n",
			version:    "v1.0.0-01",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed empty prerelease identifier is refused",
			state:      "true\tv1.0.0-alpha..1\tfalse\n",
			version:    "v1.0.0-alpha..1",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed trailing-dot prerelease is refused",
			state:      "true\tv1.0.0-.\tfalse\n",
			version:    "v1.0.0-.",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed empty prerelease is refused",
			state:      "true\tv1.0.0-\tfalse\n",
			version:    "v1.0.0-",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed empty build identifier is refused",
			state:      "true\tv1.0.0+meta..x\tfalse\n",
			version:    "v1.0.0+meta..x",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed empty build suffix is refused",
			state:      "true\tv1.0.0+\tfalse\n",
			version:    "v1.0.0+",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"gh ", "--method PATCH"},
		},
		{
			name:       "malformed leading-zero latest tag fails closed",
			state:      "true\tv1.0.0\tfalse\n",
			latest:     "v01.0.0",
			version:    "v1.0.0",
			prerelease: "false",
			manual:     "true",
			wantError:  true,
			wantLog:    []string{"releases/latest"},
			forbidLog:  []string{"--method PATCH"},
		},
		{
			name:       "malformed leading-zero prerelease latest tag fails closed",
			state:      "true\tv1.0.0\tfalse\n",
			latest:     "v1.0.0-01",
			version:    "v1.0.0",
			prerelease: "false",
			manual:     "true",
			wantError:  true,
			wantLog:    []string{"releases/latest"},
			forbidLog:  []string{"--method PATCH"},
		},
		{
			name:       "malformed empty build latest tag fails closed",
			state:      "true\tv1.0.0\tfalse\n",
			latest:     "v1.0.0+meta..x",
			version:    "v1.0.0",
			prerelease: "false",
			manual:     "true",
			wantError:  true,
			wantLog:    []string{"releases/latest"},
			forbidLog:  []string{"--method PATCH"},
		},
		{
			name:       "manual prerelease is not latest",
			state:      "true\tv0.16.34-rc.1\ttrue\n",
			latest:     "v0.16.33",
			version:    "v0.16.34-rc.1",
			prerelease: "true",
			manual:     "true",
			wantLog:    []string{"make_latest=false"},
			forbidLog:  []string{"releases/latest"},
		},
		{
			name:       "non-draft release is refused",
			state:      "false\tv0.16.33\tfalse\n",
			version:    "v0.16.33",
			prerelease: "false",
			manual:     "false",
			wantError:  true,
			forbidLog:  []string{"--method PATCH"},
		},
		{
			name:       "patch failure fails the publish step",
			state:      "true\tv0.16.33\tfalse\n",
			version:    "v0.16.33",
			prerelease: "false",
			manual:     "false",
			env:        map[string]string{"STUB_PATCH_FAIL": "1"},
			wantError:  true,
			wantLog:    []string{"--method PATCH"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				"STUB_RELEASE_STATE": tc.state,
				"STUB_LATEST_TAG":    tc.latest,
			}
			for key, value := range tc.env {
				env[key] = value
			}
			out, calls, err := runReleaseScript(t, bash, "publish-release.sh",
				[]string{"owner/repo", "123", tc.version, tc.prerelease, tc.manual},
				env)
			if tc.wantError && err == nil {
				t.Fatalf("expected failure, got success:\n%s", out)
			}
			if !tc.wantError && err != nil {
				t.Fatalf("expected success, got %v:\n%s\n%s", err, out, calls)
			}
			requireContains(t, "publish script log", calls, tc.wantLog...)
			for _, forbidden := range tc.forbidLog {
				if strings.Contains(calls, forbidden) {
					t.Errorf("publish script log must not contain %q:\n%s", forbidden, calls)
				}
			}
		})
	}
}

// TestReleaseCleanupScriptSafety is a regression guard for issue #248 finding
// 1: cleanup must only delete the draft release created by this run and only a
// tag this run pushed, still pointing at the built commit, with no published
// release remaining.
func TestReleaseCleanupScriptSafety(t *testing.T) {
	bash := scriptTestBash(t)
	const repo = "owner/repo"
	const version = "v0.16.33"

	cases := []struct {
		name       string
		releaseID  string
		tagPushed  string
		auto       string
		env        map[string]string
		wantError  bool
		wantLog    []string
		forbidLog  []string
		wantOutput string
	}{
		{
			name:      "no resources this run does nothing",
			releaseID: "",
			tagPushed: "",
			auto:      "true",
			env:       map[string]string{},
			forbidLog: []string{"gh ", "git "},
		},
		{
			name:      "draft from verification failure is deleted with tag",
			releaseID: "123",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASE_STATE": "true\t" + version + "\n",
				"STUB_RELEASES_LIST": version + "\ttrue\n",
				"STUB_REMOTE_TAGS":   scriptTestSHA + "\trefs/tags/" + version + "^{}\n",
			},
			wantLog: []string{"--method DELETE", "releases/123", "git push origin :refs/tags/" + version},
		},
		{
			name:      "tag pushed before a later failure is deleted when no release remains",
			releaseID: "",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASES_LIST": "",
				"STUB_REMOTE_TAGS":   scriptTestSHA + "\trefs/tags/" + version + "^{}\n",
			},
			wantLog: []string{"git push origin :refs/tags/" + version},
		},
		{
			name:      "failed tag push never deletes tag",
			releaseID: "123",
			tagPushed: "",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASE_STATE": "true\t" + version + "\n",
				"STUB_RELEASES_LIST": version + "\ttrue\n",
			},
			wantLog:   []string{"--method DELETE"},
			forbidLog: []string{"git push"},
		},
		{
			name:      "conflicting remote tag is left intact",
			releaseID: "123",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASE_STATE": "true\t" + version + "\n",
				"STUB_RELEASES_LIST": version + "\ttrue\n",
				"STUB_REMOTE_TAGS":   "ffffffffffffffffffffffffffffffffffffffff\trefs/tags/" + version + "^{}\n",
			},
			wantLog:    []string{"--method DELETE"},
			forbidLog:  []string{"git push"},
			wantOutput: "does not point to built commit",
		},
		{
			name:      "ambiguous publish failure leaves published release and tag",
			releaseID: "123",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASE_STATE": "false\t" + version + "\n",
				"STUB_RELEASES_LIST": version + "\tfalse\n",
				"STUB_REMOTE_TAGS":   scriptTestSHA + "\trefs/tags/" + version + "^{}\n",
			},
			forbidLog:  []string{"--method DELETE", "git push"},
			wantOutput: "Published release remains",
		},
		{
			name:      "manual release failure deletes draft but never tag",
			releaseID: "123",
			tagPushed: "true",
			auto:      "false",
			env: map[string]string{
				"STUB_RELEASE_STATE": "true\t" + version + "\n",
			},
			wantLog:   []string{"--method DELETE"},
			forbidLog: []string{"git push"},
		},
		{
			name:      "mismatched release id is not deleted",
			releaseID: "123",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_RELEASE_STATE": "true\tv9.9.9\n",
			},
			forbidLog:  []string{"--method DELETE", "git push"},
			wantOutput: "refusing to delete",
		},
		{
			name:      "unreadable release state is not deleted",
			releaseID: "123",
			tagPushed: "true",
			auto:      "true",
			env: map[string]string{
				"STUB_GET_FAIL": "1",
			},
			forbidLog:  []string{"--method DELETE", "git push"},
			wantOutput: "refusing to delete",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, calls, err := runReleaseScript(t, bash, "release-cleanup.sh",
				[]string{repo, version, tc.releaseID, tc.tagPushed, tc.auto, scriptTestSHA},
				tc.env)
			if tc.wantError && err == nil {
				t.Fatalf("expected failure, got success:\n%s", out)
			}
			if !tc.wantError && err != nil {
				t.Fatalf("expected success, got %v:\n%s\n%s", err, out, calls)
			}
			requireContains(t, "cleanup script log", calls, tc.wantLog...)
			for _, forbidden := range tc.forbidLog {
				if strings.Contains(calls, forbidden) {
					t.Errorf("cleanup script log must not contain %q:\n%s", forbidden, calls)
				}
			}
			if tc.wantOutput != "" && !strings.Contains(out, tc.wantOutput) {
				t.Errorf("cleanup output missing %q:\n%s", tc.wantOutput, out)
			}
		})
	}
}
