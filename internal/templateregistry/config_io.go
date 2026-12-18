// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
	"strings"
)

// maxConfigSymlinkDepth mirrors the kernel's symlink loop bound while resolving
// a config path chain.
const maxConfigSymlinkDepth = 255

// errConfigOwnershipUnavailable marks a permission failure copying an existing
// config's owner/group to the temp file; callers fall back to an in-place write
// that preserves the existing inode's metadata.
var errConfigOwnershipUnavailable = errors.New("config ownership could not be preserved")

// preserveConfigOwnershipFn, replaceConfigFileFn, and syncConfigDirAfterRename
// are variables so tests can force post-open filesystem failures.
var (
	preserveConfigOwnershipFn = preserveConfigOwnership
	replaceConfigFileFn       = replaceConfigFile
	syncConfigDirAfterRename  = syncConfigDir
)

// absoluteConfigPath makes path absolute without lexically cleaning it, so a
// symlink followed by ".." keeps kernel resolution order until EvalSymlinks
// resolves the component chain.
func absoluteConfigPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/") {
			cwd, err := os.Getwd()
			if err != nil {
				return "", err
			}
			vol := filepath.VolumeName(cwd)
			if vol == "" {
				return "", fmt.Errorf("cannot determine current drive for rooted config path %s", util.Sanitize(path))
			}
			return vol + path, nil
		}
		if filepath.VolumeName(path) != "" {
			return filepath.Abs(path)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if path == "" {
		return cwd, nil
	}
	return joinRawPath(cwd, path), nil
}

// splitConfigParent returns the uncleaned absolute parent directory and base
// name of a config path without collapsing "symlink/.." lexically.
func splitConfigParent(path string) (parent, base string, err error) {
	abs, err := absoluteConfigPath(path)
	if err != nil {
		return "", "", err
	}
	dir, base := filepath.Split(abs)
	if base == "" {
		return "", "", fmt.Errorf("registry config path %s does not name a file", util.Sanitize(path))
	}
	parent = trimTrailingSeparators(dir)
	if parent == "" {
		parent = "."
	}
	return parent, base, nil
}

// configParentPlan records the resolved deepest existing ancestor and peeled
// missing tail components of an absolute, uncleaned parent path.
type configParentPlan struct {
	rawParent string
	resolved  string
	tail      []string
}

// planConfigParent resolves an uncleaned parent path's deepest existing
// ancestor with EvalSymlinks and rejects dangling symlinks consistently with
// MkdirAll. It performs no filesystem creation.
func planConfigParent(rawParent string) (configParentPlan, error) {
	raw, tail, err := existingConfigAncestor(rawParent)
	if err != nil {
		return configParentPlan{}, err
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		if info, statErr := os.Lstat(raw); statErr == nil && info.Mode()&os.ModeSymlink != 0 && // #nosec G703 -- config path resolved under trusted user config root
			errors.Is(err, fs.ErrNotExist) {
			return configParentPlan{}, fmt.Errorf("%s is a dangling symbolic link: %w",
				util.Sanitize(rawParent), fs.ErrExist)
		}
		return configParentPlan{}, err
	}
	if err := requireConfigDir(resolved, rawParent); err != nil {
		return configParentPlan{}, err
	}
	return configParentPlan{rawParent: rawParent, resolved: resolved, tail: tail}, nil
}

// ensureConfigParent creates missing components of an absolute, uncleaned
// parent path after resolving its deepest existing ancestor with EvalSymlinks.
// It avoids filepath.MkdirAll, whose lexical filepath.Dir recursion could create
// a stray directory at the cleaned path before the kernel-resolved path.
func ensureConfigParent(rawParent string, perm os.FileMode) (string, error) {
	plan, err := planConfigParent(rawParent)
	if err != nil {
		return "", err
	}
	return createConfigTail(plan.resolved, plan.tail, plan.rawParent, perm)
}

// existingConfigAncestor walks rawParent's raw components until an existing
// path is found, returning that ancestor and the peeled missing suffixes in
// last-to-first order.
func existingConfigAncestor(rawParent string) (string, []string, error) {
	raw := rawParent
	var tail []string
	for {
		info, err := os.Lstat(raw) // #nosec G703 -- peeled config parent component from trusted path
		if err == nil {
			if checkErr := checkExistingConfigAncestor(info, rawParent); checkErr != nil {
				return "", nil, checkErr
			}
			return raw, tail, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", nil, err
		}
		dir, base := filepath.Split(raw)
		parent := trimTrailingSeparators(dir)
		if parent == "" {
			parent = string(filepath.Separator)
		}
		if base == "" || parent == raw {
			return "", nil, err
		}
		tail = append(tail, base)
		raw = parent
	}
}

func checkExistingConfigAncestor(info os.FileInfo, rawParent string) error {
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return nil
	}
	return fmt.Errorf("config directory path %s is not a directory", util.Sanitize(rawParent))
}

// createConfigTail creates the missing components below the resolved existing
// ancestor, applying ".", "..", and normal segments without lexical cleaning of
// the original path.
func createConfigTail(resolved string, tail []string, rawParent string, perm os.FileMode) (string, error) {
	for i := len(tail) - 1; i >= 0; i-- {
		comp := tail[i]
		if comp == ".." {
			resolved = filepath.Dir(resolved)
			continue
		}
		if comp == "" || comp == "." {
			continue
		}
		next := filepath.Join(resolved, comp)
		if err := os.Mkdir(next, perm); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		if err := requireConfigDir(next, rawParent); err != nil {
			return "", err
		}
		resolved = next
	}
	return resolved, nil
}

// validateConfigParent performs ensureConfigParent's resolution and permission
// checks without creating any missing directories, returning the final planned
// parent path.
func validateConfigParent(rawParent string) (string, error) {
	plan, err := planConfigParent(rawParent)
	if err != nil {
		return "", err
	}
	return validateConfigTail(plan)
}

// validateConfigTail walks the planned missing components in kernel order,
// applying ".." without lexical cleaning and checking each missing component's
// current parent is writable/searchable. Existing components must resolve to a
// directory, mirroring createConfigTail's Mkdir-plus-require check.
func validateConfigTail(plan configParentPlan) (string, error) {
	resolved := plan.resolved
	for i := len(plan.tail) - 1; i >= 0; i-- {
		comp := plan.tail[i]
		if comp == ".." {
			resolved = filepath.Dir(resolved)
			continue
		}
		if comp == "" || comp == "." {
			continue
		}
		next := filepath.Join(resolved, comp)
		if _, err := os.Lstat(next); err == nil {
			if err := requireConfigDir(next, plan.rawParent); err != nil {
				return "", err
			}
			resolved = next
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err := checkDirWritableIfExists(resolved); err != nil {
			return "", err
		}
		resolved = next
	}
	return resolved, nil
}

// checkDirWritableIfExists verifies permission to create a child under dir
// when dir currently exists; a planned ancestor created earlier in the tail is
// already owned and writable by the caller.
func checkDirWritableIfExists(dir string) error {
	if _, err := os.Stat(dir); err != nil { // #nosec G703 -- validated config parent path
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return checkDirWritable(dir)
}

func requireConfigDir(path, rawParent string) error {
	info, err := os.Stat(path) // #nosec G703 -- validated config parent path
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("config directory path %s is not a directory", util.Sanitize(rawParent))
	}
	return nil
}

// DurabilityWarning reports that the registry config change was committed
// (the replacement rename succeeded) but fsyncing the containing directory
// failed, so the change may not survive a crash. Callers must not roll back
// the committed change; CLI callers may report it as a warning.
type DurabilityWarning struct {
	// Path is the persisted config target whose directory sync failed.
	Path string
	// Err is the underlying directory-sync failure.
	Err error
}

// Error describes the committed but not fully synced config change.
func (w *DurabilityWarning) Error() string {
	return fmt.Sprintf(
		"registry config %s was updated, but syncing its directory failed: %v; the change may not survive a crash",
		util.Sanitize(w.Path), util.SanitizeError(w.Err),
	)
}

// Unwrap returns the underlying sync error.
func (w *DurabilityWarning) Unwrap() error { return w.Err }

// resolveConfigTarget follows a config path's symlink chain to the file that
// should actually be replaced, without replacing the symlink itself. Relative
// symlink targets are resolved against the real containing directory (the
// parent directory is resolved with EvalSymlinks first), so a lexical
// "linkdir/.." collapse cannot redirect the write to the wrong file. A
// dangling link is supported when its resolved target's parent directory
// already exists: resolution stops at the first missing final component.
func resolveConfigTarget(path string) (string, error) {
	abs, err := absoluteConfigPath(path)
	if err != nil {
		return "", err
	}
	current := abs
	for depth := 0; depth < maxConfigSymlinkDepth; depth++ {
		next, done, err := nextConfigTarget(current, path)
		if err != nil {
			return "", err
		}
		if done {
			return next, nil
		}
		current = next
	}
	return "", fmt.Errorf("too many levels of symbolic links resolving %s", util.Sanitize(path))
}

// nextConfigTarget resolves one symlink step in the config path chain. done is
// true when next is the final target path.
func nextConfigTarget(current, original string) (next string, done bool, err error) {
	dir, base := filepath.Split(current)
	if base == "" {
		return "", false, fmt.Errorf("registry config path %s does not name a file", util.Sanitize(original))
	}
	parent := trimTrailingSeparators(dir)
	if parent == "" {
		parent = "."
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", false, err
	}
	candidate := filepath.Join(resolvedParent, base)
	info, err := os.Lstat(candidate) // #nosec G703 -- symlink target component under trusted config root
	if errors.Is(err, fs.ErrNotExist) {
		return candidate, true, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return candidate, true, nil
	}
	link, err := os.Readlink(candidate)
	if err != nil {
		return "", false, err
	}
	if filepath.IsAbs(link) {
		return link, false, nil
	}
	return joinRawPath(resolvedParent, link), false, nil
}

// trimTrailingSeparators removes trailing path separators from dir while
// preserving a volume or filesystem root. filepath.Dir would clean the path and
// collapse ".." lexically before EvalSymlinks sees it, which is exactly the
// symlink-ordering mistake this resolver must avoid.
func trimTrailingSeparators(dir string) string {
	if dir == "" {
		return ""
	}
	vol := filepath.VolumeName(dir)
	rest := dir[len(vol):]
	cutset := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		cutset = `/\`
	}
	rest = strings.TrimRight(rest, cutset)
	if rest == "" {
		if vol != "" {
			return vol + string(filepath.Separator)
		}
		return string(filepath.Separator)
	}
	return vol + rest
}

// joinRawPath appends a relative symlink target to a resolved parent directory
// without cleaning it, so a subsequent ".." is resolved by EvalSymlinks in
// kernel order rather than collapsed lexically first.
func joinRawPath(parent, target string) string {
	if strings.HasSuffix(parent, string(filepath.Separator)) {
		return parent + target
	}
	return parent + string(filepath.Separator) + target
}

// writeConfigFile resolves the config path's symlink chain and atomically
// replaces the target file with data.
func writeConfigFile(path string, data []byte, defaultPerm os.FileMode) error {
	target, err := resolveConfigTarget(path)
	if err != nil {
		return err
	}
	return writeResolvedConfig(target, data, defaultPerm)
}

// writeResolvedConfig writes data to the resolved target via a same-directory
// temp file, fsync, and rename. Existing modes and (where supported) ownership
// are preserved. A hard-linked target is refused. On Unix-like systems, if the
// target directory is not writable, ownership cannot be copied, or rename over
// the existing target fails with a permission error while the existing file
// itself is writable, it falls back to an in-place rewrite, which preserves the
// existing inode metadata but cannot provide an atomic reader snapshot.
func writeResolvedConfig(target string, data []byte, defaultPerm os.FileMode) error {
	oldInfo, exists, perm, err := inspectConfigTarget(target, defaultPerm)
	if err != nil {
		return err
	}
	return writeConfigViaTemp(target, data, oldInfo, exists, perm)
}

// writeConfigViaTemp performs the atomic temp-file write and reports a
// durability warning when the post-rename directory fsync fails.
func writeConfigViaTemp(target string, data []byte, oldInfo os.FileInfo, exists bool, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return tempWriteFallback(target, data, canFallbackInPlace(exists, err, fs.ErrPermission), err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // #nosec G703 -- temp file created in validated target directory

	if err := populateTempConfig(tmp, data, oldInfo, exists, perm); err != nil {
		_ = tmp.Close()
		return tempWriteFallback(target, data, canFallbackInPlace(exists, err, errConfigOwnershipUnavailable), err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := replaceConfigFileFn(tmpName, target); err != nil {
		return tempWriteFallback(target, data, canFallbackInPlace(exists, err, fs.ErrPermission), err)
	}
	if err := syncConfigDirAfterRename(filepath.Dir(target)); err != nil {
		return &DurabilityWarning{Path: target, Err: err}
	}
	return nil
}

// canFallbackInPlace reports whether a permission-class failure may fall back
// to rewriting the existing inode on platforms that support it.
func canFallbackInPlace(exists bool, err, cause error) bool {
	return exists && allowPermissionInPlaceFallback() && errors.Is(err, cause)
}

// tempWriteFallback rewrites the existing inode when a temp-file write cannot
// preserve its metadata, and otherwise returns err.
func tempWriteFallback(target string, data []byte, fallback bool, err error) error {
	if fallback {
		return writeConfigInPlace(target, data)
	}
	return err
}

// inspectConfigTarget validates an existing config target and returns its
// metadata, existence, and the mode to preserve (or the default for a new
// file).
func inspectConfigTarget(target string, defaultPerm os.FileMode) (os.FileInfo, bool, os.FileMode, error) {
	info, err := os.Lstat(target) // #nosec G703 -- validated registry config target path
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, defaultPerm, nil
	}
	if err != nil {
		return nil, false, 0, err
	}
	return validateConfigTarget(target, info)
}

// validateConfigTarget enforces the regular-file, hard-link, and writability
// checks on an existing config target.
func validateConfigTarget(target string, info os.FileInfo) (os.FileInfo, bool, os.FileMode, error) {
	if !info.Mode().IsRegular() {
		return nil, false, 0, fmt.Errorf("registry config %s is not a regular file", util.Sanitize(target))
	}
	if nlink, ok := fileutil.HardlinkCount(info); ok && nlink > 1 {
		return nil, false, 0, fmt.Errorf(
			"refusing to write %s: file has %d hard links and may be shared outside the config directory",
			util.Sanitize(target), nlink,
		)
	}
	if err := checkConfigWritable(target); err != nil {
		return nil, false, 0, err
	}
	return info, true, info.Mode().Perm(), nil
}

// checkConfigWritable preserves the behavior that an existing read-only config
// cannot be modified, including checks performed by ACLs.
func checkConfigWritable(target string) error {
	f, err := fileutil.SafeOpenFile(filepath.Dir(target), target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// populateTempConfig writes and fsyncs the temporary config file, preserving
// ownership where supported and applying the exact mode regardless of umask.
func populateTempConfig(tmp *os.File, data []byte, oldInfo os.FileInfo, exists bool, perm os.FileMode) error {
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if exists {
		if err := preserveConfigOwnershipFn(tmp, oldInfo); err != nil {
			return err
		}
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	return tmp.Sync()
}

// writeConfigInPlace truncates and rewrites target. It is reachable when the
// resolved target file is writable but a temp file cannot replace it atomically:
// either the target directory is not writable (for example through a symlink in
// a writable directory) or copying ownership/group to the temp file failed with
// a permission error. Writing the existing inode preserves the original
// owner/group/ACL metadata. The caller holds the config lock, but concurrent
// readers are not guaranteed an atomic snapshot on this fallback path.
func writeConfigInPlace(target string, data []byte) error {
	f, err := fileutil.SafeOpenFile(filepath.Dir(target), target, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
