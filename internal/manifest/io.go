// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"scbake/internal/proc"
	"scbake/internal/provenance"
	"scbake/internal/types"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// DefaultSbakeVersion is the manifest schema version applied when a manifest
// does not specify one (either absent or present but empty).
const DefaultSbakeVersion = "v0.3.0"

// manifestFingerprint records the manifest state observed at Load or after a
// successful Save. absent marks a manifest that did not exist at Load, so a
// file appearing at that path later is still treated as a concurrent write.
type manifestFingerprint struct {
	modTime time.Time
	absent  bool
}

var (
	// manifestStates tracks the manifest state observed at Load or after a
	// successful Save to detect concurrent modifications (optimistic locking).
	manifestStates = make(map[string]manifestFingerprint)
	modTimesLock   sync.Mutex
)

// DiscoveryOptions controls how a project root is discovered.
type DiscoveryOptions struct {
	// AllowAncestorSearch permits adopting an ancestor scbake.toml when no
	// .git marker bounds the tree. It never crosses a .git root and has no
	// effect on manifests found in the start directory itself.
	AllowAncestorSearch bool
}

// FindProjectRoot looks for scbake.toml or .git starting in startPath and walking up.
// A manifest in the start directory is always accepted. An ancestor manifest is
// accepted only when a .git marker bounds it; without one, discovery falls back to
// the start directory. Use FindProjectRootWithOptions to allow ancestor search in
// marker-less trees (non-Git monorepos).
func FindProjectRoot(startPath string) (string, error) {
	return FindProjectRootWithOptions(startPath, DiscoveryOptions{})
}

// FindProjectRootWithOptions is FindProjectRoot with an explicit boundary policy.
func FindProjectRootWithOptions(startPath string, opts DiscoveryOptions) (string, error) {
	startDir, err := normalizeStartDir(startPath)
	if err != nil {
		return "", err
	}

	if root, ok := walkToMarker(startDir, opts); ok {
		return root, nil
	}

	// Fallback: If no marker found, return the normalized start directory.
	// This supports running 'scbake new' in a fresh, empty directory.
	return startDir, nil
}

// normalizeStartDir resolves startPath to an absolute directory once. A file
// start (for example "main.go") resolves to its parent directory.
func normalizeStartDir(startPath string) (string, error) {
	startDir, err := filepath.Abs(startPath)
	if err != nil {
		return "", fmt.Errorf("failed to get absolute path: %w", err)
	}

	info, err := os.Stat(startDir)
	if err == nil && !info.IsDir() {
		startDir = filepath.Dir(startDir)
	}
	return startDir, nil
}

// walkToMarker walks from startDir towards the filesystem root. A manifest in
// the start directory belongs to this invocation and is always trusted; an
// ancestor manifest is only a candidate until a .git marker proves it is inside
// a repository. The bool reports whether a marker resolved the root; when it is
// false the caller falls back to startDir.
func walkToMarker(startDir string, opts DiscoveryOptions) (string, bool) {
	current := startDir
	var manifestRoot string
	for {
		if manifestRoot == "" && hasMarker(current, fileutil.ManifestFileName) {
			manifestRoot = current
		}

		// The nearest .git is a hard boundary: a candidate manifest below it
		// wins, otherwise the repository root itself is the project root.
		if hasMarker(current, fileutil.GitDir) {
			return gitBoundedRoot(current, manifestRoot), true
		}

		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}

	// A marker-less ancestor manifest is only adopted with an explicit opt-in.
	if opts.AllowAncestorSearch && manifestRoot != "" {
		return manifestRoot, true
	}
	return "", false
}

// hasMarker reports whether dir contains the named discovery marker.
func hasMarker(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// gitBoundedRoot prefers a manifest inside the repository; without one, the
// repository root is the project root (the init-phase fallback).
func gitBoundedRoot(gitRoot, manifestRoot string) string {
	if manifestRoot != "" {
		return manifestRoot
	}
	return gitRoot
}

// Exists reports whether rootPath contains a scbake.toml. LoadWithOptions
// cannot distinguish an absent file from a present empty manifest, so callers
// that need that distinction use this check at the discovered root.
func Exists(rootPath string) (bool, error) {
	manifestPath, err := fileutil.SafePath(rootPath, fileutil.ManifestFileName)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(manifestPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Load reads scbake.toml from the project root discovered from startPath.
// If not found, it returns a new, empty manifest.
// It returns the Manifest and the discovered Root Path.
func Load(startPath string) (*types.Manifest, string, error) {
	return LoadWithOptions(startPath, DiscoveryOptions{})
}

// LoadWithOptions is Load with an explicit root-discovery boundary policy.
func LoadWithOptions(startPath string, opts DiscoveryOptions) (*types.Manifest, string, error) {
	rootPath, err := FindProjectRootWithOptions(startPath, opts)
	if err != nil {
		return nil, "", err
	}

	// Try to read the file at the discovered root
	manifestPath, _ := fileutil.SafePath(rootPath, fileutil.ManifestFileName)
	data, absent, err := readManifestFile(rootPath, manifestPath)
	if err != nil {
		return nil, "", err
	}
	if absent {
		return newAbsentManifest(manifestPath), rootPath, nil
	}

	var m types.Manifest
	if _, err := toml.Decode(string(data), &m); err != nil {
		return nil, "", &manifestDecodeError{
			detail: sanitizeBounded(err.Error(), maxDecodeDetailBytes),
			err:    err,
		}
	}

	// An existing but empty (or version-less) manifest decodes to an empty
	// SbakeVersion. Apply the default so `scbake new` cannot persist an empty
	// version, matching the absent-file behavior.
	if m.SbakeVersion == "" {
		m.SbakeVersion = DefaultSbakeVersion
	}

	if err := validateSchemaVersion(m.SbakeVersion); err != nil {
		return nil, "", err
	}

	if err := validateManifestSources(&m); err != nil {
		return nil, "", fmt.Errorf("invalid manifest: %w", err)
	}

	normalizeRecordedPaths(&m, rootPath)

	// Record the modification time for conflict detection during Save()
	if info, statErr := os.Stat(manifestPath); statErr == nil {
		modTimesLock.Lock()
		manifestStates[manifestPath] = manifestFingerprint{modTime: info.ModTime()}
		modTimesLock.Unlock()
	}

	return &m, rootPath, nil
}

// readManifestFile reads scbake.toml with the documented input cap. The bool
// reports a missing manifest (the first-run case); cap violations are wrapped
// with the quoted path and sanitized detail, and other read errors pass through
// unchanged.
func readManifestFile(rootPath, manifestPath string) ([]byte, bool, error) {
	data, err := fileutil.SafeReadFileLimit(rootPath, fileutil.ManifestFileName, fileutil.MaxInputBytes)
	switch {
	case err == nil:
		return data, false, nil
	case errors.Is(err, fileutil.ErrFileTooLarge):
		return nil, false, fmt.Errorf("failed to read manifest %q: %w", manifestPath, util.SanitizeError(err))
	case os.IsNotExist(err):
		return nil, true, nil
	default:
		return nil, false, err
	}
}

// newAbsentManifest records the absent-manifest state so a manifest created by
// another process before Save is a conflict, and returns the empty default
// manifest.
func newAbsentManifest(manifestPath string) *types.Manifest {
	if manifestPath != "" {
		modTimesLock.Lock()
		manifestStates[manifestPath] = manifestFingerprint{absent: true}
		modTimesLock.Unlock()
	}
	return &types.Manifest{
		SbakeVersion: DefaultSbakeVersion,
		Projects:     []types.Project{},
		Templates:    []types.Template{},
	}
}

// normalizeRecordedPaths rebases absolute project and template paths that
// resolve inside rootPath into slash-separated root-relative paths. It is
// deliberately narrow: relative paths are never rewritten, because the working
// directory that authored them is unrecoverable and cleaning them can make an
// inert legacy entry match a different directory. The change is in memory only;
// a later explicit Save persists it. Read-only commands do not Save.
func normalizeRecordedPaths(m *types.Manifest, rootPath string) {
	if m == nil || rootPath == "" {
		return
	}
	canon := func(p string) string {
		if p == "" || !filepath.IsAbs(p) {
			return p
		}
		rel, err := filepath.Rel(rootPath, p)
		if err != nil {
			return p
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return p
		}
		return filepath.ToSlash(filepath.Clean(rel))
	}
	for i := range m.Projects {
		m.Projects[i].Path = canon(m.Projects[i].Path)
	}
	for i := range m.Templates {
		m.Templates[i].Path = canon(m.Templates[i].Path)
	}
}

// writeAndCloseManifestFile encodes manifest to file, syncs, records the
// written file's mtime, and closes.
func writeAndCloseManifestFile(f *os.File, m *types.Manifest) (time.Time, error) {
	encoder := toml.NewEncoder(f)
	if err := encoder.Encode(m); err != nil {
		return time.Time{}, fmt.Errorf("failed to encode manifest: %w", err)
	}

	// Force write to disk
	if err := f.Sync(); err != nil {
		return time.Time{}, fmt.Errorf("failed to sync manifest to disk: %w", err)
	}

	// Capture the mtime while the handle is open; rename preserves it.
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to stat temp manifest: %w", err)
	}

	// Close explicitly to release file handle before Rename (critical on Windows)
	if err := f.Close(); err != nil {
		return time.Time{}, fmt.Errorf("failed to close temp manifest: %w", err)
	}
	return info.ModTime(), nil
}

// checkManifestConflict detects if the manifest file has been modified by another process.
// Returns error if a conflict is detected.
func checkManifestConflict(manifestPath string) error {
	info, statErr := os.Stat(manifestPath) //nolint:gosec // manifestPath is containment-checked by fileutil.SafePath at the caller
	if statErr != nil {
		// File doesn't exist - no conflict can occur
		if os.IsNotExist(statErr) {
			return nil
		}
		// Some other stat error occurred
		return statErr
	}

	modTimesLock.Lock()
	state, exists := manifestStates[manifestPath]
	modTimesLock.Unlock()

	if !exists {
		return nil
	}
	// A manifest that was absent at Load but now exists, or a present manifest
	// whose mtime changed, was written by another process.
	if state.absent || !info.ModTime().Equal(state.modTime) {
		return errors.New("manifest conflict: file was modified by another process (concurrent scbake invocation detected)")
	}
	return nil
}

// renameManifest is the atomic rename that publishes a saved manifest. It is a
// variable only so tests can inject a delay or failure between temp creation
// and rename.
var renameManifest = os.Rename

// Save atomically writes the manifest to scbake.toml in the specified root path.
// It writes to a temporary file first, syncs, then renames to ensure data integrity.
// Implements optimistic locking: detects if file was modified by another process.
func Save(m *types.Manifest, rootPath string) error {
	return SaveWithTempDir(m, rootPath, "")
}

// SaveWithTempDir is Save, but creates the temporary manifest under tempDir
// instead of next to the manifest. Passing the active transaction's private
// directory makes the temporary file transaction-owned: a crash before the
// rename is rolled back or discarded along with the transaction directory
// instead of leaving an orphan in the project root. An empty tempDir preserves
// Save's behavior of creating the temp beside scbake.toml.
func SaveWithTempDir(m *types.Manifest, rootPath, tempDir string) error {
	if err := validateManifestUTF8(m); err != nil {
		return fmt.Errorf("refusing to save manifest: %w", err)
	}
	if err := validateManifestSources(m); err != nil {
		return fmt.Errorf("refusing to save manifest: %w", err)
	}
	return saveManifest(m, rootPath, tempDir)
}

// validateManifestSources rejects malformed non-empty provenance values. An
// empty source is accepted as a legacy entry written before provenance existed.
func validateManifestSources(m *types.Manifest) error {
	if m == nil {
		return nil
	}
	for i := range m.Projects {
		source := m.Projects[i].Source
		if err := provenance.Validate(source); err != nil {
			return fmt.Errorf("projects[%d].source %q is invalid: %w", i, util.Sanitize(source), err)
		}
	}
	for i := range m.Templates {
		source := m.Templates[i].Source
		if err := provenance.Validate(source); err != nil {
			return fmt.Errorf("templates[%d].source %q is invalid: %w", i, util.Sanitize(source), err)
		}
	}
	return nil
}

// resolveManifestTempParent returns the directory where the manifest temp file
// should be created, validating an explicit tempDir against the project root.
func resolveManifestTempParent(rootPath, finalPath, tempDir string) (string, error) {
	if tempDir == "" {
		return filepath.Dir(finalPath), nil
	}
	safeTempDir, err := fileutil.SafePath(rootPath, tempDir)
	if err != nil {
		return "", fmt.Errorf("invalid manifest temp directory: %w", util.SanitizeError(err))
	}
	info, err := os.Stat(safeTempDir) //nolint:gosec // safeTempDir is containment-checked by fileutil.SafePath
	if err != nil {
		return "", fmt.Errorf("failed to inspect manifest temp directory %s: %w",
			util.Sanitize(safeTempDir), util.SanitizeError(err))
	}
	if !info.IsDir() {
		return "", fmt.Errorf("invalid manifest temp directory %s: not a directory", util.Sanitize(safeTempDir))
	}
	return safeTempDir, nil
}

// cleanupFailedManifestTemp closes and removes a temp manifest after a failed
// save, reporting best-effort cleanup warnings without masking the save error.
func cleanupFailedManifestTemp(f *os.File, tempPath string) {
	var cleanupErrors []error

	// Best effort close to ensure handle release
	if closeErr := f.Close(); closeErr != nil {
		cleanupErrors = append(cleanupErrors, fmt.Errorf("failed to close temp file: %w", closeErr))
	}

	// Remove garbage temp file
	if removeErr := os.Remove(tempPath); removeErr != nil { //nolint:gosec // tempPath is created by os.CreateTemp under the validated temp parent
		cleanupErrors = append(cleanupErrors, fmt.Errorf("failed to remove temp file: %w", removeErr))
	}

	// Log cleanup errors but don't overwrite original error
	if len(cleanupErrors) > 0 {
		fmt.Fprintf(os.Stderr, "⚠️  Cleanup warnings during manifest save: %v\n", errors.Join(cleanupErrors...))
	}
}

// saveManifest performs the atomic write after the manifest has been validated.
func saveManifest(m *types.Manifest, rootPath, tempDir string) (err error) {
	finalPath, err := fileutil.SafePath(rootPath, fileutil.ManifestFileName)
	if err != nil {
		return fmt.Errorf("invalid manifest path: %w", err)
	}
	// Conflict detection: Check if file has been modified by another process
	if err := checkManifestConflict(finalPath); err != nil {
		return err
	}

	tempParent, err := resolveManifestTempParent(rootPath, finalPath, tempDir)
	if err != nil {
		return err
	}

	// Create the temp file under a random name reserved exclusively (O_EXCL) so
	// an existing file is never reused; os.CreateTemp uses 0600, matching
	// fileutil.PrivateFilePerms.
	f, err := os.CreateTemp(tempParent, fileutil.ManifestTempNamePattern(os.Getpid(), proc.StartToken(os.Getpid())))
	if err != nil {
		return fmt.Errorf("failed to create temp manifest: %w", err)
	}
	tempPath := f.Name()

	// Ensure cleanup of temp file if something goes wrong before rename.
	// We only act if there is an error, preventing double-close on success paths.
	defer func() {
		if err != nil {
			cleanupFailedManifestTemp(f, tempPath)
		}
	}()

	savedModTime, err := writeAndCloseManifestFile(f, m)
	if err != nil {
		return err
	}

	// Atomic rename
	// Note: Directory fsync is skipped here as it's generally excessive for CLI tools.
	if renameErr := renameManifest(tempPath, finalPath); renameErr != nil {
		return fmt.Errorf("failed to replace manifest file: %w", renameErr)
	}

	// Refresh the recorded state so a later in-process Save compares against
	// the file this Save just wrote instead of the pre-rename version.
	modTimesLock.Lock()
	manifestStates[finalPath] = manifestFingerprint{modTime: savedModTime}
	modTimesLock.Unlock()

	return nil
}
