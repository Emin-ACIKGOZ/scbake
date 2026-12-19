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
	return m.ValidateAddWithPins(name, subdirectory, nil)
}

// ValidateAddWithPins is ValidateAdd with optional initial per-template digest
// pins, validating the same deterministic conditions as AddWithPins.
func (m *Manager) ValidateAddWithPins(name, subdirectory string, pins map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateAddFields(name, subdirectory); err != nil {
		return err
	}
	if err := validatePins(pins); err != nil {
		return err
	}
	if err := m.ensureAddAvailable(name); err != nil {
		return err
	}
	return m.validateConfigSave()
}

// ValidatePin reports whether Pin would succeed for registryName,
// templateName, and digest without changing config or creating lock files. It
// validates the same name/digest inputs, registry lookup, and config write
// preflight as Pin, so template pin --dry-run stays side-effect free.
func (m *Manager) ValidatePin(registryName, templateName, digest string) error {
	if err := ValidateName(registryName); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	if err := ValidateName(templateName); err != nil {
		return fmt.Errorf("invalid template name: %w", err)
	}
	if err := ValidatePin(digest); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.findRegistryIndex(registryName); !ok {
		return fmt.Errorf("registry %q not found", registryName)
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
// without creating the config directory, lock file, or registries.json. Like a
// real save, it resolves the configured parent in kernel order, validates the
// sibling lock path, and follows a symlinked config to its resolved target
// before validating the target file.
func (m *Manager) validateConfigSave() error {
	if m.configPath == "" {
		return errors.New("registry config path is not configured")
	}
	rawParent, base, err := splitConfigParent(m.configPath)
	if err != nil {
		return fmt.Errorf("writing registry config: %w", util.SanitizeError(err))
	}
	lockDir, err := validateConfigParent(rawParent)
	if err != nil {
		return fmt.Errorf("creating config dir: %w", util.SanitizeError(err))
	}
	info, statErr := os.Stat(lockDir)
	if errors.Is(statErr, fs.ErrNotExist) {
		// Missing parent components were validated as creatable; the lock and
		// config files would be new entries in newly created owner directories.
		return nil
	}
	if statErr != nil {
		return fmt.Errorf("creating config dir: %w", util.SanitizeError(statErr))
	}
	if !info.IsDir() {
		return fmt.Errorf("creating config dir: %s is not a directory", util.Sanitize(lockDir))
	}
	if err := validateConfigLock(lockDir, base); err != nil {
		return fmt.Errorf("acquiring registry config lock: %w", util.SanitizeError(err))
	}
	target, err := resolveConfigTarget(filepath.Join(lockDir, base))
	if err != nil {
		return fmt.Errorf("writing registry config: %w", util.SanitizeError(err))
	}
	if err := m.validateConfigFileAt(target); err != nil {
		return fmt.Errorf("writing registry config: %w", util.SanitizeError(err))
	}
	return nil
}

// validateConfigLock performs filelock.TryAcquire's side-effect-free path
// preflight for the sibling lock file: an existing lock path must be a regular,
// writable, non-symlink, single-link file; a missing lock path requires a
// writable/searchable parent directory for O_CREATE. It never creates the lock
// file.
func validateConfigLock(dir, base string) error {
	lockPath := filepath.Join(dir, base+".lock")
	if err := fileutil.ValidateWriteTarget(dir, lockPath); err != nil {
		return err
	}
	_, err := os.Lstat(lockPath) // #nosec G703 -- side-effect-free check of validated lock path
	switch {
	case err == nil:
		f, openErr := os.OpenFile(lockPath, os.O_RDWR, 0) //nolint:gosec // validated sibling lock path
		if openErr != nil {
			return openErr
		}
		return f.Close()
	case errors.Is(err, fs.ErrNotExist):
		return checkDirWritable(dir)
	default:
		return err
	}
}

// validateConfigFileAt checks whether the real config write would pass its path
// and permission preflight for the resolved config target. An existing target
// must be a regular writable file that is safe to write; a missing one needs a
// writable target directory.
func (m *Manager) validateConfigFileAt(target string) error {
	_, err := os.Lstat(target)
	switch {
	case err == nil:
		dir := filepath.Dir(target)
		if err := fileutil.ValidateWriteTarget(dir, filepath.Base(target)); err != nil {
			return err
		}
		// Opening without O_TRUNC checks write permission without changing
		// the file's bytes or size.
		f, openErr := os.OpenFile(target, os.O_WRONLY, 0) //nolint:gosec // target is the resolved registry config path
		if openErr != nil {
			return openErr
		}
		return f.Close()
	case errors.Is(err, fs.ErrNotExist):
		return checkDirWritable(filepath.Dir(target))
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
