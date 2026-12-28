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
)

// stubSudoScript is a deterministic stand-in for sudo. It records every
// invocation, accepts `sudo -v`, and emulates privilege only where install.sh
// needs it: `mkdir -p`, `mv` and `test` under a parent the test made
// unreadable or read-only. When STUB_SUDO_UNLOCK names a directory, `mv` and
// `test` run with that directory temporarily made owner-traversable and
// writable, the way root reaches a 0700 root-owned prefix.
const stubSudoScript = `#!/usr/bin/env bash
if [ -n "${STUB_SUDO_LOG:-}" ]; then
    printf '%s\n' "$*" >> "$STUB_SUDO_LOG"
fi

if [ "$#" -eq 0 ]; then
    exit 1
fi

if [ "$1" = "-v" ]; then
    exit 0
fi

# run_unlocked runs the command as-is, or with STUB_SUDO_UNLOCK temporarily
# made traversable and writable, then restores its mode.
run_unlocked() {
    local orig status
    if [ -n "${STUB_SUDO_UNLOCK:-}" ] && [ -d "$STUB_SUDO_UNLOCK" ]; then
        orig=$(stat -c '%a' "$STUB_SUDO_UNLOCK" 2>/dev/null || stat -f '%Lp' "$STUB_SUDO_UNLOCK")
        chmod u+rwx "$STUB_SUDO_UNLOCK" || return 1
        "$@"
        status=$?
        chmod "$orig" "$STUB_SUDO_UNLOCK" || return 1
        return "$status"
    fi
    "$@"
}

if [ "$1" = "mkdir" ]; then
    shift
    dir=""
    for arg in "$@"; do
        case "$arg" in
            -*) ;;
            *) dir="$arg" ;;
        esac
    done
    if [ -z "$dir" ]; then
        exit 1
    fi
    parent=$(dirname "$dir")
    if [ -d "$parent" ]; then
        original=$(stat -c '%a' "$parent" 2>/dev/null || stat -f '%Lp' "$parent")
        chmod u+rwx "$parent" || exit 1
        mkdir -p "$dir"
        status=$?
        chmod "$original" "$parent" || exit 1
        exit "$status"
    fi
    mkdir -p "$dir"
    exit $?
fi

if [ "$1" = "mv" ] || [ "$1" = "test" ]; then
    run_unlocked "$@"
    exit $?
fi

exit 1
`

// runInstallerPinned runs install.sh for an explicit version (no GitHub API
// call) with the stubbed PATH and records sudo invocations. extraEnv entries
// ("KEY=value") are appended to the environment.
func runInstallerPinned(t *testing.T, stubDir, version, installDir, sudoLog string, extraEnv ...string) (string, error) {
	t.Helper()
	bash := requireBash(t)
	script := installScriptPath(t)

	cmd := exec.CommandContext(context.Background(), bash, script, version, installDir) //nolint:gosec // test invocation
	env := make([]string, 0, len(os.Environ())+3+len(extraEnv))
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "PATH=") ||
			strings.HasPrefix(e, "QUIET=") ||
			strings.HasPrefix(e, "STUB_MODE=") ||
			strings.HasPrefix(e, "STUB_CURL_LOG=") ||
			strings.HasPrefix(e, "STUB_SUDO_LOG=") ||
			strings.HasPrefix(e, "STUB_SUDO_UNLOCK=") {
			continue
		}
		env = append(env, e)
	}
	env = append(env,
		"PATH="+stubDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_MODE=success",
		"STUB_SUDO_LOG="+sudoLog,
	)
	env = append(env, extraEnv...)
	cmd.Env = env

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	return out.String(), err
}

// installStubSudo writes the stub sudo into the stub bin dir so install.sh's
// privilege escalation is observable instead of touching the host.
func installStubSudo(t *testing.T, stubDir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stubDir, "sudo"), []byte(stubSudoScript), 0o755); err != nil { //nolint:gosec // test stub
		t.Fatalf("write stub sudo: %v", err)
	}
}

// makeReadOnlyParent creates and protects root/opt so unprivileged writes fail,
// and restores the mode afterwards so t.TempDir can clean up.
func makeReadOnlyParent(t *testing.T, root string) string {
	t.Helper()
	parent := filepath.Join(root, "opt")
	if err := os.Mkdir(parent, 0o750); err != nil {
		t.Fatalf("create protected parent: %v", err)
	}
	if err := os.Chmod(parent, 0o555); err != nil { //nolint:gosec // emulate a root-owned parent
		t.Fatalf("protect parent: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o755); err != nil { //nolint:gosec // allow TempDir cleanup
			t.Errorf("restore parent permissions: %v", err)
		}
	})
	return parent
}

// makeNonTraversableParent creates root/opt with mode 0000, so the test user can
// neither list nor enter it. This is the unprivileged view of a root-owned 0700
// prefix: any check made without sudo reports its contents as absent. The mode
// is restored afterwards so t.TempDir can clean up.
func makeNonTraversableParent(t *testing.T, root string) string {
	t.Helper()
	parent := filepath.Join(root, "opt")
	if err := os.Mkdir(parent, 0o750); err != nil {
		t.Fatalf("create protected parent: %v", err)
	}
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatalf("make parent non-traversable: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o755); err != nil { //nolint:gosec // allow TempDir cleanup
			t.Errorf("restore parent permissions: %v", err)
		}
	})
	return parent
}

// assertSudoLogged checks the stub sudo log records each expected invocation.
func assertSudoLogged(t *testing.T, sudoLog string, wants ...string) {
	t.Helper()
	logData, err := os.ReadFile(sudoLog) //nolint:gosec // test artifact
	if err != nil {
		t.Fatalf("read stub sudo log: %v", err)
	}
	for _, want := range wants {
		if !strings.Contains(string(logData), want) {
			t.Errorf("stub sudo log is missing a %q invocation; log:\n%s", want, logData)
		}
	}
}

// assertSudoNotInvoked fails when the stub sudo left a log, meaning install.sh
// offered or attempted a privileged operation.
func assertSudoNotInvoked(t *testing.T, sudoLog string) {
	t.Helper()
	if logData, err := os.ReadFile(sudoLog); err == nil { //nolint:gosec // test artifact
		t.Errorf("stub sudo was invoked unexpectedly; log:\n%s", logData)
	} else if !os.IsNotExist(err) {
		t.Fatalf("read stub sudo log: %v", err)
	}
}

// requireExitCode asserts err is a process exit with the wanted status.
func requireExitCode(t *testing.T, err error, out string, want int) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected exit code %d, got %v\noutput:\n%s", want, err, out)
	}
	if code := exitErr.ExitCode(); code != want {
		t.Fatalf("expected exit code %d, got %d\noutput:\n%s", want, code, out)
	}
}

// TestInstallScriptProtectedNewPath is the regression test for #216: a new
// install directory under a protected parent (e.g. /opt/scbake) must be created
// with sudo instead of dying at the unprivileged mkdir. The stub sudo proves
// both the directory creation and the move were escalated.
func TestInstallScriptProtectedNewPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: chmod 0555 does not block writes, so no sudo would be needed")
	}
	stubDir := setupStubBinaries(t)
	installStubSudo(t, stubDir)

	root := t.TempDir()
	parent := makeReadOnlyParent(t, root)
	installDir := filepath.Join(parent, "scbake-bin")
	sudoLog := filepath.Join(root, "sudo.log")

	out, err := runInstallerPinned(t, stubDir, "v9.9.9", installDir, sudoLog)
	if err != nil {
		t.Fatalf("expected a protected new path to install via sudo, got %v\noutput:\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(installDir, "scbake")); statErr != nil {
		t.Fatalf("installed binary missing: %v", statErr)
	}

	assertSudoLogged(t, sudoLog, "mkdir -p", "mv")
}

// TestInstallScriptMkdirFailureNoSudo covers a mkdir failure that has nothing to
// do with privileges: the install path already exists as a regular file under a
// writable parent. install.sh must fail with a clear message instead of
// prompting for sudo, which could never fix the problem.
func TestInstallScriptMkdirFailureNoSudo(t *testing.T) {
	stubDir := setupStubBinaries(t)
	installStubSudo(t, stubDir)

	root := t.TempDir()
	parent := filepath.Join(root, "bindir")
	if err := os.Mkdir(parent, 0o750); err != nil {
		t.Fatalf("create writable parent: %v", err)
	}

	// A regular file where the installer wants its directory.
	installDir := filepath.Join(parent, "scbake-bin")
	if err := os.WriteFile(installDir, []byte("not a directory"), 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatalf("create blocking file: %v", err)
	}

	sudoLog := filepath.Join(root, "sudo.log")
	out, err := runInstallerPinned(t, stubDir, "v9.9.9", installDir, sudoLog)
	requireExitCode(t, err, out, 1)
	if !strings.Contains(out, "Failed to create install directory '"+installDir+"'") {
		t.Errorf("expected a clear mkdir failure message naming the path, got:\n%s", out)
	}
	// The captured mkdir diagnostic must survive, not be swallowed by 2>/dev/null.
	// GNU mkdir says "File exists" on some platforms and "Already exists" on
	// others; require the captured diagnostic, not one exact translation.
	if !strings.Contains(strings.ToLower(out), "exist") || !strings.Contains(out, "mkdir:") {
		t.Errorf("expected the underlying mkdir diagnostic, got:\n%s", out)
	}
	if strings.Contains(out, "requires elevated privileges") || strings.Contains(out, "Password prompt") {
		t.Errorf("installer offered sudo for a non-permission failure:\n%s", out)
	}
	assertSudoNotInvoked(t, sudoLog)
}

// TestInstallScriptNonTraversablePrefixInstallsWithSudo is the regression for a
// false failure: when the prefix cannot be entered without privileges, the
// binary is moved with sudo, and the post-install check must also run with
// sudo. An unprivileged `test -f` would report a successful install as failed.
func TestInstallScriptNonTraversablePrefixInstallsWithSudo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 does not block access, so no sudo would be needed")
	}
	stubDir := setupStubBinaries(t)
	installStubSudo(t, stubDir)

	root := t.TempDir()
	parent := makeNonTraversableParent(t, root)
	installDir := filepath.Join(parent, "scbake-bin")
	sudoLog := filepath.Join(root, "sudo.log")

	out, err := runInstallerPinned(t, stubDir, "v9.9.9", installDir, sudoLog, "STUB_SUDO_UNLOCK="+parent)
	if err != nil {
		t.Fatalf("expected a successful install under a non-traversable prefix, got %v\noutput:\n%s", err, out)
	}
	if strings.Contains(out, "Install verification failed") {
		t.Fatalf("post-install check ran unprivileged and reported a false failure:\n%s", out)
	}

	// The test user still cannot enter parent; open it only to inspect the result.
	if err := os.Chmod(parent, 0o700); err != nil { //nolint:gosec // inspect result
		t.Fatalf("open parent for inspection: %v", err)
	}
	info, statErr := os.Lstat(filepath.Join(installDir, "scbake"))
	if statErr != nil {
		t.Fatalf("installed binary missing: %v", statErr)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("installed binary is not a regular file: mode %v", info.Mode())
	}

	assertSudoLogged(t, sudoLog, "mkdir -p", "mv", "test -f")
}

// TestInstallScriptRefusesSymlinkUnderNonTraversablePrefix checks that a symlink
// at <prefix>/scbake is refused when the prefix can only be inspected with sudo.
// The unprivileged early check cannot see the link, so the refusal must come
// from the check made with sudo before the move. The link and its target must be
// left untouched.
func TestInstallScriptRefusesSymlinkUnderNonTraversablePrefix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode 0000 does not block access, so no sudo would be needed")
	}
	stubDir := setupStubBinaries(t)
	installStubSudo(t, stubDir)

	root := t.TempDir()
	parent, installDir, realTarget, link := createNonTraversableSymlinkFixture(t, root)
	sudoLog := filepath.Join(root, "sudo.log")
	out, err := runInstallerPinned(t, stubDir, "v9.9.9", installDir, sudoLog, "STUB_SUDO_UNLOCK="+parent)
	assertSymlinkInstallRefused(t, out, err)
	assertSymlinkAndTargetUnchanged(t, parent, link, realTarget, out)
	assertSudoLogged(t, sudoLog, "test -L")
}

// TestInstallScriptFailsClosedWhenSudoCannotTest covers a sudo that permits
// mkdir and mv but refuses `test`. sudo exits 1 both for a false test and for a
// refused command, so an "absent" answer cannot be trusted. The installer must
// stop before the move rather than write the binary and fail afterwards.
func TestInstallScriptFailsClosedWhenSudoCannotTest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: chmod 0555 does not block writes, so no sudo would be needed")
	}
	stubDir := setupStubBinaries(t)
	denyTestSudo := strings.Replace(stubSudoScript, `if [ "$1" = "mv" ] || [ "$1" = "test" ]; then`, `if [ "$1" = "mv" ]; then`, 1)
	if denyTestSudo == stubSudoScript {
		t.Fatal("stub sudo no longer has the test branch this test relies on")
	}
	if err := os.WriteFile(filepath.Join(stubDir, "sudo"), []byte(denyTestSudo), 0o755); err != nil { //nolint:gosec // test stub
		t.Fatalf("write stub sudo: %v", err)
	}

	root := t.TempDir()
	parent := makeReadOnlyParent(t, root)
	installDir := filepath.Join(parent, "scbake-bin")
	sudoLog := filepath.Join(root, "sudo.log")

	out, err := runInstallerPinned(t, stubDir, "v9.9.9", installDir, sudoLog)
	if err == nil {
		t.Fatalf("expected installer to fail when sudo cannot run test\noutput:\n%s", out)
	}
	if !strings.Contains(out, "Cannot inspect") {
		t.Errorf("expected the sudo inspection failure, got:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(installDir, "scbake")); statErr == nil {
		t.Errorf("binary was installed although sudo could not verify the target\noutput:\n%s", out)
	}
	assertSudoLogged(t, sudoLog, "mkdir -p", "test -d")
}

func createNonTraversableSymlinkFixture(t *testing.T, root string) (parent, installDir, realTarget, link string) {
	t.Helper()
	parent = makeNonTraversableParent(t, root)
	installDir = filepath.Join(parent, "scbake-bin")
	realTarget = filepath.Join(root, "managed-scbake")
	if err := os.WriteFile(realTarget, []byte("original"), 0o600); err != nil {
		t.Fatalf("write link target: %v", err)
	}
	if err := os.Chmod(parent, 0o700); err != nil { //nolint:gosec // fixture setup
		t.Fatalf("open parent for fixture: %v", err)
	}
	if err := os.Mkdir(installDir, 0o750); err != nil {
		t.Fatalf("create install dir: %v", err)
	}
	link = filepath.Join(installDir, "scbake")
	if err := os.Symlink(realTarget, link); err != nil {
		t.Skipf("symlinks unsupported here: %v", err)
	}
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatalf("close parent again: %v", err)
	}
	return parent, installDir, realTarget, link
}

func assertSymlinkInstallRefused(t *testing.T, out string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected installer to refuse a symlink under a non-traversable prefix\noutput:\n%s", out)
	}
	if !strings.Contains(out, "Refusing to install") {
		t.Errorf("expected the refusal message, got:\n%s", out)
	}
}

func assertSymlinkAndTargetUnchanged(t *testing.T, parent, link, realTarget, out string) {
	t.Helper()
	if err := os.Chmod(parent, 0o700); err != nil { //nolint:gosec // inspect result
		t.Fatalf("open parent for inspection: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("symlink removed: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("symlink was replaced; mode: %v\noutput:\n%s", info.Mode(), out)
	}
	data, err := os.ReadFile(realTarget) //nolint:gosec // test artifact
	if err != nil {
		t.Fatalf("read link target: %v", err)
	}
	if string(data) != "original" {
		t.Errorf("link target was overwritten: %q\noutput:\n%s", data, out)
	}
}
