// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package preflight

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"scbake/internal/util/fileutil"
	"strings"
	"sync"
	"time"
)

const (
	gitCommand        = "git"
	gitProbeTimeout   = 10 * time.Second
	gitAuthorIdent    = "GIT_AUTHOR_IDENT"
	gitCommitterIdent = "GIT_COMMITTER_IDENT"
	// gitIdentityProbeCount is the number of identities `git commit` needs.
	gitIdentityProbeCount = 2
)

const (
	gitSkipExistingRepo   = "target already contains a .git entry"
	gitSkipInsideWorkTree = "target is already inside a Git work tree or under a .git marker"
)

// CheckBinaries ensures all required binaries are in the user's $PATH.
func CheckBinaries(binaries ...string) error {
	for _, bin := range binaries {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("'%s' command not found in $PATH. Please install it to continue", bin)
		}
	}
	return nil
}

// GitSkipReason reports why the git template must not run in targetPath, or ""
// when it may run. A target with a .git entry is skipped without invoking Git
// (SCB-037): its repository config is untrusted. A target inside a work tree, or
// below a `.git` marker that root discovery would honor, is skipped because
// initializing a repository there would create a nested repository and bound
// later root discovery to that subdirectory.
//
// An empty targetPath means the caller has no path to inspect; it is not
// treated as "." so direct handler callers keep their existing behavior.
func GitSkipReason(targetPath string) string {
	if targetPath == "" {
		return ""
	}
	if hasGitEntry(targetPath) {
		return gitSkipExistingRepo
	}
	reason, _ := probeGitSkipReason(targetPath)
	return reason
}

// GitSkipCache reuses one command's completed Git skip decision for a single
// target path. It is command-scoped, concurrency-safe, caches no identity,
// error, timeout, or probe directory, and its zero value is ready to use.
type GitSkipCache struct {
	mu     sync.Mutex
	key    string
	reason string
	valid  bool
}

// SkipReason returns the same value as GitSkipReason. Every call still runs the
// target .git Lstat and marker revalidation; reuse is disabled while a
// repository-location environment variable is set. A nil cache is uncached.
func (c *GitSkipCache) SkipReason(targetPath string) string {
	if c == nil {
		return GitSkipReason(targetPath)
	}
	if targetPath == "" {
		return ""
	}
	if hasGitEntry(targetPath) {
		return gitSkipExistingRepo
	}
	key, keyOK := gitSkipCacheKey(targetPath)
	guarded := repoLocationEnvSet()
	if keyOK && !guarded {
		if reason, ok := c.reuseSkipReason(targetPath, key); ok {
			return reason
		}
	}
	reason, cacheable := probeGitSkipReason(targetPath)
	if keyOK && !guarded && cacheable {
		c.mu.Lock()
		c.key, c.reason, c.valid = key, reason, true
		c.mu.Unlock()
	}
	return reason
}

// reuseSkipReason returns a cached decision only after a fresh marker walk. A
// vanished marker invalidates a positive skip to re-probe like the uncached
// path; an appearing marker becomes a skip.
func (c *GitSkipCache) reuseSkipReason(targetPath, key string) (string, bool) {
	c.mu.Lock()
	valid, cachedKey, reason := c.valid, c.key, c.reason
	c.mu.Unlock()
	if !valid || cachedKey != key {
		return "", false
	}
	probe := nearestExistingDir(targetPath)
	if probe == "" {
		return "", false
	}
	if hasGitMarkerAncestor(probe) {
		return gitSkipInsideWorkTree, true
	}
	if reason == gitSkipInsideWorkTree {
		return "", false
	}
	return "", true
}

// gitSkipCacheKey normalizes one target spelling to an absolute, cleaned path.
// Symlink spellings may miss and cost one extra probe, never a wrong reuse.
func gitSkipCacheKey(targetPath string) (string, bool) {
	abs, err := filepath.Abs(targetPath)
	if err != nil {
		return "", false
	}
	return filepath.Clean(abs), true
}

// repoLocationEnvSet reports repository-location variables that can change Git
// discovery or object lookup; while any is present, reuse is disabled.
func repoLocationEnvSet() bool {
	for _, name := range [...]string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_INDEX_FILE",
	} {
		if _, ok := os.LookupEnv(name); ok {
			return true
		}
	}
	return false
}

func hasGitEntry(targetPath string) bool {
	_, err := os.Lstat(filepath.Join(targetPath, fileutil.GitDir))
	return err == nil
}

func probeGitSkipReason(targetPath string) (string, bool) {
	probe := nearestExistingDir(targetPath)
	if probe == "" {
		return "", false
	}
	result := probeInsideWorkTree(probe)
	if result.inside {
		return gitSkipInsideWorkTree, result.cacheable
	}
	return "", result.cacheable
}

// InsideWorkTree reports whether dir (or its nearest existing ancestor) is
// inside a Git work tree or below a filesystem `.git` marker. A non-existing
// target is probed through its nearest existing ancestor so a dry-run `new`
// previews the same decision as the real run. Git plumbing (`rev-parse`) is
// read-only and does not run hooks, filters, or fsmonitor programs.
//
// A Git error is not evidence that the target is outside a repository. Git
// refuses to inspect repositories hidden by GIT_CEILING_DIRECTORIES, an empty
// or corrupt `.git`, or a repository owned by another user (dubious ownership),
// even though scbake's root discovery still treats that `.git` as a hard
// boundary. Falling back to the same marker walk keeps the skip decision aligned
// with discovery, so those cases cannot create a nested repository.
func InsideWorkTree(dir string) bool {
	probe := nearestExistingDir(dir)
	if probe == "" {
		return false
	}
	return probeInsideWorkTree(probe).inside
}

type gitProbeResult struct {
	inside    bool
	cacheable bool
}

// probeInsideWorkTree runs one read-only rev-parse probe with a fresh command,
// buffers, and 10s timeout, then applies the marker fallback. Only completed
// deterministic results are cacheable: exit 0 "true"/"false", or exit 128
// "not a git repository" (unlocalized). Timeouts, exec errors, empty/unexpected
// output, dubious ownership, and other failures stay uncached like baseline.
func probeInsideWorkTree(probe string) gitProbeResult {
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()

	//nolint:gosec // fixed read-only git plumbing command; probe is a validated directory
	cmd := exec.CommandContext(ctx, gitCommand, "-C", probe, "rev-parse", "--is-inside-work-tree")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	completed := ctx.Err() == nil
	if err == nil && out == "true" {
		return gitProbeResult{inside: true, cacheable: completed}
	}

	marker := hasGitMarkerAncestor(probe)
	if completed && err == nil && out == "false" {
		return gitProbeResult{inside: marker, cacheable: true}
	}
	if completed && isNotGitRepositoryError(err, stderr.String()) {
		return gitProbeResult{inside: marker, cacheable: true}
	}
	return gitProbeResult{inside: marker}
}

func isNotGitRepositoryError(err error, stderr string) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 128 &&
		strings.HasPrefix(strings.ToLower(firstNonEmptyLine(stderr)), "fatal: not a git repository")
}

// hasGitMarkerAncestor reports whether dir or one of its ancestors contains a
// `.git` entry. The os.Stat test and the walk to the filesystem root intentionally
// mirror manifest.walkToMarker, which bounds root discovery. It is reimplemented
// here (rather than imported) to keep preflight independent of discovery.
func hasGitMarkerAncestor(dir string) bool {
	current := dir
	for {
		if _, err := os.Stat(filepath.Join(current, fileutil.GitDir)); err == nil {
			return true
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

// CheckGitIdentity verifies that Git can resolve both the author and the
// committer identity for a repository created at dir. `git var` is the
// authoritative check: it honors environment variables, global/system config,
// and include files exactly like `git commit` will. Checking user.name and
// user.email separately is wrong: Git may auto-detect a name when only
// user.email is configured, and author and committer do not fall back to each
// other.
func CheckGitIdentity(dir string) error {
	if err := CheckBinaries(gitCommand); err != nil {
		return err
	}
	probe := nearestExistingDir(dir)
	if probe == "" {
		probe = "."
	}

	failures := make([]string, 0, gitIdentityProbeCount)
	for _, ident := range []string{gitAuthorIdent, gitCommitterIdent} {
		if detail := gitIdentityFailure(probe, ident); detail != "" {
			failures = append(failures, ident+": "+detail)
		}
	}
	if len(failures) == 0 {
		return nil
	}

	return fmt.Errorf("git cannot resolve the commit identity needed to create a repository (%s). "+
		"Set user.name and user.email, e.g. `git config --global user.name \"Your Name\"` and "+
		"`git config --global user.email \"you@example.com\"`, or export GIT_AUTHOR_NAME/GIT_AUTHOR_EMAIL "+
		"and GIT_COMMITTER_NAME/GIT_COMMITTER_EMAIL, then retry", strings.Join(failures, "; "))
}

// gitIdentityFailure runs one `git var` identity probe and returns a diagnostic
// when it fails or produces no identity. An empty return means success.
func gitIdentityFailure(probe, ident string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
	defer cancel()

	//nolint:gosec // fixed read-only git plumbing command; probe is a validated directory
	cmd := exec.CommandContext(ctx, gitCommand, "-C", probe, "var", ident)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Sprintf("timed out after %s", gitProbeTimeout)
	}
	if err != nil {
		if detail := firstNonEmptyLine(stderr.String()); detail != "" {
			return detail
		}
		return err.Error()
	}
	if strings.TrimSpace(stdout.String()) == "" {
		return "no identity output"
	}
	return ""
}

// firstNonEmptyLine returns the first non-blank, trimmed line of output.
func firstNonEmptyLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// nearestExistingDir resolves path to the nearest existing directory. It
// returns "" only when no ancestor can be resolved. A non-existing dry-run
// target therefore probes the closest real directory, which shares its Git
// configuration and ancestor repository chain.
func nearestExistingDir(path string) string {
	if path == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	for {
		info, statErr := os.Stat(abs)
		if statErr == nil {
			if info.IsDir() {
				return abs
			}
			return filepath.Dir(abs)
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return ""
		}
		abs = parent
	}
}
