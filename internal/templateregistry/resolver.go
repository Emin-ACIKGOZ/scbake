package templateregistry

import (
	"os"
	"path/filepath"
	"sort"
)

// ResolveCacheEntryWithPoliciesAndProvenance checks the registry cache for a
// template file belonging to the requested template against trusted configured
// registry policies in precedence order. It returns the verified path,
// supplying registry name, manifest version, and verified cache identity, or
// zero values when no configured policy supplies a verified file.
//
// Membership is config-derived: only policies supplied by the configured
// registries participate; an unconfigured cache directory is inert even when it
// has a valid manifest. Nil and empty policies disable the registry tier (fail
// closed); names that are not safe single path segments are ignored.
//
// Precedence follows the policy order (registry config insertion order). The
// cache's .registry-order.json file is deliberately ignored.
//
// A cached template is eligible only when its sibling manifest and freshly
// computed tree hash match all trusted policy facts: the configured per-template
// SHA-256 pin, template name, configured version, and download source URL. The
// pin lives outside the cache (registry config or explicit pull digest), so an
// attacker who rewrites both the cache tree and its sibling manifest cannot make
// unpinned content eligible. A version, URL, or pin change makes the old cache
// inert until a verified pull replaces it; resolution falls through to built-in
// or local overrides. Any missing/invalid pin or manifest fails closed.
//
// It only consults the verified per-template layouts
// <registry>/<templateName>/<cleanPath> and, for an archive with a single
// top-level wrapper directory named exactly like the template,
// <registry>/<templateName>/<templateName>/<cleanPath>. Both candidates must
// resolve strictly inside the verified template directory before return.
func ResolveCacheEntryWithPoliciesAndProvenance(cacheDir, templateName, tplPath string, policies []RegistryPolicy) (cachePath, registryName, version, identity string) {
	if cacheDir == "" || ValidateName(templateName) != nil {
		return "", "", "", ""
	}

	order, byName := orderedRegistryPolicies(policies)
	if len(order) == 0 {
		return "", "", "", ""
	}

	dirs, err := eligibleRegistryDirs(cacheDir, order)
	if err != nil {
		return "", "", "", ""
	}

	cleanPath := filepath.Clean(tplPath)
	for _, registryDir := range dirs {
		policy := byName[registryDir]
		if found, ver, id := resolveInRegistry(cacheDir, policy, templateName, cleanPath); found != "" {
			return found, registryDir, ver, id
		}
	}

	return "", "", "", ""
}

// ResolveCacheEntryWithPolicies is ResolveCacheEntryWithPoliciesAndProvenance
// without the manifest version and cache identity.
func ResolveCacheEntryWithPolicies(cacheDir, templateName, tplPath string, policies []RegistryPolicy) (cachePath, registryName string) {
	cachePath, registryName, _, _ = ResolveCacheEntryWithPoliciesAndProvenance(cacheDir, templateName, tplPath, policies)
	return cachePath, registryName
}

// ResolveCacheEntry checks the registry cache for a template file belonging to
// the requested template. Names alone carry no trusted pin, so it resolves
// policies from the process's configured registry config only when cacheDir
// matches the default cache root; otherwise it fails closed. Callers should
// prefer ResolveCacheEntryWithPolicies with explicit trusted policies.
func ResolveCacheEntry(cacheDir, templateName, tplPath string, registries []string) (cachePath, registryName string) {
	cachePath, registryName, _, _ = ResolveCacheEntryWithProvenance(cacheDir, templateName, tplPath, registries)
	return cachePath, registryName
}

// ResolveCacheEntryWithProvenance is ResolveCacheEntry with the manifest version
// and verified cache identity (tree hash plus download source key). It retains
// the name-only signature for provenance callers, resolving trusted pins from
// the configured default registry config and failing closed when absent.
func ResolveCacheEntryWithProvenance(cacheDir, templateName, tplPath string, registries []string) (cachePath, registryName, version, identity string) {
	policies := DefaultPoliciesForCache(cacheDir, registries)
	if len(policies) == 0 {
		return "", "", "", ""
	}
	return ResolveCacheEntryWithPoliciesAndProvenance(cacheDir, templateName, tplPath, policies)
}

// orderedRegistryPolicies deduplicates policies by name in precedence order.
// The first occurrence of a duplicated name wins. Invalid registry names are
// skipped, and an empty result disables the registry tier (fail closed).
func orderedRegistryPolicies(policies []RegistryPolicy) (map[string]int, map[string]RegistryPolicy) {
	order := make(map[string]int, len(policies))
	byName := make(map[string]RegistryPolicy, len(policies))
	for _, policy := range policies {
		if ValidateName(policy.Name) != nil {
			continue
		}
		if _, seen := order[policy.Name]; seen {
			continue
		}
		order[policy.Name] = len(order)
		byName[policy.Name] = policy
	}
	return order, byName
}

// eligibleRegistryDirs returns the cached registry directories that are
// configured, ordered by their rank in the configured policy list. Directories
// that are not configured (including .evict-* staging paths) are discarded
// before any content is read.
func eligibleRegistryDirs(cacheDir string, order map[string]int) ([]string, error) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil, err
	}

	dirs := make([]string, 0, len(order))
	for _, entry := range entries {
		if !entry.IsDir() || !registryEligible(entry.Name(), order) {
			continue
		}
		dirs = append(dirs, entry.Name())
	}
	sort.Slice(dirs, func(i, j int) bool {
		return order[dirs[i]] < order[dirs[j]]
	})
	return dirs, nil
}

// registryEligible reports whether a cached directory name may be consulted. A
// name is eligible only when it was a valid configured registry name, so an
// unconfigured or unsafe directory is never read.
func registryEligible(name string, order map[string]int) bool {
	if _, ok := order[name]; !ok {
		return false
	}
	return ValidateName(name) == nil
}

// resolveInRegistry returns the verified path, manifest version, and verified
// cache identity of cleanPath within one configured registry policy, or zero
// values when the policy lacks a valid pin, the directory does not verify
// against that pin and configured source identity, or the file is absent.
func resolveInRegistry(cacheDir string, policy RegistryPolicy, templateName, cleanPath string) (string, string, string) {
	if ValidateName(policy.Name) != nil {
		return "", "", ""
	}
	pin := policy.Pins[templateName]
	if ValidatePin(pin) != nil {
		return "", "", ""
	}

	tplDir := filepath.Join(cacheDir, policy.Name, templateName)
	source := cacheSourceKey(registryDownloadURL(policy.URL, policy.Version, templateName))
	manifestPath := tplDir + manifestSuffix
	mf := verifiedPinnedCacheManifest(tplDir, manifestPath, templateName, policy.Version, source, pin)
	if mf == nil {
		return "", "", ""
	}
	identity := cacheProvenanceIdentity(mf)

	// Try the flat layout first, then the same-name wrapper layout produced by
	// an archive whose single top-level directory matches the template name:
	// <registry>/<templateName>/<templateName>/<cleanPath>. Every candidate
	// must stay strictly inside the verified template directory, so neither a
	// ../ path nor a symlink can escape it.
	candidates := []string{
		filepath.Join(tplDir, cleanPath),
		filepath.Join(tplDir, templateName, cleanPath),
	}
	for _, candidate := range candidates {
		if ensureStrictlyWithin(tplDir, candidate) != nil {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, mf.Version, identity
		}
	}
	return "", "", ""
}

// LookupPath returns the full path to a template file in the cache for a
// specific registry. Returns empty string if not found, if registryName is not a
// safe single path segment, if the registry entry is not a real directory (both
// inward- and outward-pointing symlinks are rejected, matching
// ResolveCacheEntry), or if tplPath is absolute, escapes
// <cacheDir>/<registryName>, or names a directory.
func LookupPath(cacheDir, registryName, tplPath string) string {
	if cacheDir == "" || ValidateName(registryName) != nil {
		return ""
	}
	if filepath.IsAbs(tplPath) {
		return ""
	}
	registryDir := filepath.Join(cacheDir, registryName)
	// ResolveCacheEntry enumerates real directories only, so a symlinked
	// registry is never eligible. Apply the same rule here, even when the link
	// points inside the cache, and keep the containment check for parent links.
	info, err := os.Lstat(registryDir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	if ensureStrictlyWithin(cacheDir, registryDir) != nil {
		return ""
	}
	candidate := filepath.Join(registryDir, filepath.Clean(tplPath))
	if ensureStrictlyWithin(registryDir, candidate) != nil {
		return ""
	}
	info, err = os.Stat(candidate)
	if err != nil || info.IsDir() {
		return ""
	}
	return candidate
}
