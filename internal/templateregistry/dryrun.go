// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templateregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
)

// ValidateAdd reports whether Add would accept the registry name and optional
// subdirectory, without changing the config or cache. It runs the same
// deterministic input, duplicate, and config-write preflight Add requires, so a
// dry run cannot report success for an operation the real run rejects.
func (m *Manager) ValidateAdd(name, subdirectory string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateAddFields(name, subdirectory); err != nil {
		return err
	}
	if err := m.ensureAddAvailable(name); err != nil {
		return err
	}
	return m.validateConfigSave()
}

// ValidateRemove reports whether Remove could remove name, without changing the
// config or cache. It validates the registry lookup, the cache eviction
// preconditions, and the config write preflight Remove performs before its
// durable save.
func (m *Manager) ValidateRemove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.findRegistryIndex(name); !ok {
		return fmt.Errorf("registry %q not found", name)
	}
	if err := m.validateRemoveCache(name); err != nil {
		return err
	}
	return m.validateConfigSave()
}

// validateConfigSave checks the deterministic filesystem conditions Save needs
// without creating the config directory or touching registries.json.
func (m *Manager) validateConfigSave() error {
	if m.configPath == "" {
		return errors.New("registry config path is not configured")
	}
	dir := filepath.Dir(m.configPath)
	dirExists, err := validateConfigDir(dir)
	if err != nil {
		return fmt.Errorf("creating config dir: %w", util.SanitizeError(err))
	}
	if err := m.validateConfigFile(dir, dirExists); err != nil {
		return fmt.Errorf("writing registry config: %w", util.SanitizeError(err))
	}
	return nil
}

// validateConfigDir checks that dir exists as a directory, or, when missing,
// that MkdirAll can create it from a writable existing ancestor. It reports
// whether dir already exists. It performs no creation.
func validateConfigDir(dir string) (bool, error) {
	info, err := os.Stat(dir)
	if err == nil {
		if !info.IsDir() {
			return false, fmt.Errorf("%s is not a directory", dir)
		}
		return true, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return false, checkDirCreatable(dir)
}

// checkDirCreatable walks from dir toward the filesystem root to find the
// nearest existing ancestor and ensures the missing tail can be created. Each
// component is checked with Lstat first so a dangling symlink, which os.Stat
// reports as fs.ErrNotExist exactly like a missing path, is rejected the way
// MkdirAll rejects it.
func checkDirCreatable(dir string) error {
	for current := dir; ; {
		exists, err := checkDirComponent(current)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return fmt.Errorf("no existing parent directory for %s", dir)
		}
		current = parent
	}
}

// checkDirComponent checks one path component while walking toward the root. It
// reports whether the component exists as a writable directory, returns false
// for a missing component, and rejects non-directories or dangling symlinks.
func checkDirComponent(current string) (bool, error) {
	info, err := os.Lstat(current)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(current)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return false, fmt.Errorf("%s is a dangling symbolic link: %w", current, fs.ErrExist)
			}
			return false, fmt.Errorf("%s is a symbolic link that does not resolve to a directory: %w", current, err)
		}
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a directory", current)
	}
	if err := checkDirWritable(current); err != nil {
		return false, err
	}
	return true, nil
}

// validateConfigFile checks whether the real config write would pass its path
// and permission preflight. An existing config file must be a regular writable
// file that is safe to write; a missing one needs a writable config directory.
func (m *Manager) validateConfigFile(dir string, dirExists bool) error {
	_, err := os.Lstat(m.configPath)
	switch {
	case err == nil:
		if err := fileutil.ValidateWriteTarget(dir, filepath.Base(m.configPath)); err != nil {
			return err
		}
		// Opening without O_TRUNC checks write permission without changing
		// the file's bytes or size.
		f, openErr := os.OpenFile(m.configPath, os.O_WRONLY, 0) //nolint:gosec // path validated by ValidateWriteTarget
		if openErr != nil {
			return openErr
		}
		return f.Close()
	case errors.Is(err, fs.ErrNotExist):
		if !dirExists {
			// validateConfigDir already checked the nearest existing ancestor.
			return nil
		}
		return checkDirWritable(dir)
	default:
		return err
	}
}

// validateRemoveCache checks the cache staging preflight Remove runs before
// saving the config. It rejects a cache root that exists but cannot accept the
// staging rename without moving or deleting anything.
func (m *Manager) validateRemoveCache(name string) error {
	if !evictableCacheEntry(m.cacheDir, name) {
		return nil
	}
	target := filepath.Join(m.cacheDir, name)
	if err := ensureLexicallyWithin(m.cacheDir, target); err != nil {
		return fmt.Errorf("evicting cached templates for registry %q: %w", name, util.SanitizeError(err))
	}
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("evicting cached templates for registry %q: %w", name, util.SanitizeError(err))
	}

	info, err := os.Stat(m.cacheDir)
	if err != nil {
		return fmt.Errorf("evicting cached templates for registry %q: %w", name, util.SanitizeError(err))
	}
	if !info.IsDir() {
		return fmt.Errorf("evicting cached templates for registry %q: %s is not a directory",
			name, util.Sanitize(m.cacheDir))
	}
	if err := checkDirWritable(m.cacheDir); err != nil {
		return fmt.Errorf("evicting cached templates for registry %q: %w", name, util.SanitizeError(err))
	}
	return nil
}
