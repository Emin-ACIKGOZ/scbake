// Package templateregistry manages remote template registries and the
// resolution chain that checks registry caches before falling back to
// embedded templates.
package templateregistry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"scbake/internal/util"
	"scbake/internal/util/filelock"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// credentialQueryMarkers are case-insensitive substrings that, when present in
// a query parameter name, mark its value as credential-bearing. Substring
// matching (rather than an exact allowlist) also covers vendor-specific names
// such as "X-Amz-Signature", "sig", and "key".
var credentialQueryMarkers = []string{
	"token", "secret", "sig", "key", "auth", "pass", "cred",
	"code", "session", "jwt", "sas",
}

// isCredentialQueryKey reports whether a query parameter name looks like it
// carries a credential.
func isCredentialQueryKey(key string) bool {
	lower := strings.ToLower(key)
	for _, marker := range credentialQueryMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// RedactURL strips credentials from a registry URL so it is safe to print in
// output or embed in error messages. It removes userinfo (username/password),
// the fragment (which can carry OAuth implicit-flow tokens), and any
// credential-bearing query parameter value. Unparseable URLs are replaced with
// a safe placeholder rather than leaking the raw string.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[invalid registry URL]"
	}

	u.User = nil
	u.Fragment = ""
	u.RawFragment = ""

	if u.RawQuery != "" {
		query, parseErr := url.ParseQuery(u.RawQuery)
		if parseErr != nil {
			// Fail closed: a malformed query (for example ';' separators or an
			// invalid escape) makes ParseQuery drop or misparse parameters, so
			// withhold the whole query rather than risk echoing a credential.
			u.RawQuery = "REDACTED"
		} else {
			changed := false
			for key := range query {
				if isCredentialQueryKey(key) {
					query.Set(key, "REDACTED")
					changed = true
				}
			}
			if changed {
				u.RawQuery = query.Encode()
			}
		}
	}

	// A URL without a host but with an opaque component can still smuggle
	// credentials (e.g. "user:pass@host/x"); refuse to echo it.
	if u.Host == "" && u.Opaque != "" {
		return "[invalid registry URL]"
	}

	return u.String()
}

const (
	configDirName  = "scbake"
	configFileName = "registries.json"
	cacheDirName   = "scbake/templates"

	configDirPerm  os.FileMode = 0750
	configFilePerm os.FileMode = 0600
)

// ValidateName reports whether name is safe to use as a single path segment for
// a registry, a template, or a project directory. It rejects empty names, the
// special entries "." and "..", anything containing a path separator or volume
// syntax, and control characters. Rejecting these is required so that
// filepath.Join(cacheDir, registryName, templateName) can never escape the
// template cache.
func ValidateName(name string) error {
	if err := validateNameForm(name); err != nil {
		return err
	}
	if err := validateNamePathSafety(name); err != nil {
		return err
	}
	return validateNameRunes(name)
}

// ValidateVersion checks an optional registry version selector. The empty
// string selects an unversioned registry. Non-empty versions must be valid
// UTF-8 and contain no terminal control or format characters (the same classes
// escaped by util.Sanitize). Readable selectors such as slash, colon, plus, and
// spaces remain accepted because provenance percent-encodes them when needed.
func ValidateVersion(version string) error {
	if version == "" {
		return nil
	}
	if !utf8.ValidString(version) {
		return errors.New("version must be valid UTF-8")
	}
	if util.Sanitize(version) != version {
		return errors.New("version must not contain control or format characters")
	}
	return nil
}

// ValidatePin reports whether digest is a lowercase hexadecimal SHA-256
// template-tree digest. Pins are trusted values stored out of band (registry
// config or supplied explicitly at pull time) and enforced before a downloaded
// template is cached and on every resolution.
func ValidatePin(digest string) error {
	const pinHexLen = sha256.Size * 2
	if len(digest) != pinHexLen {
		return fmt.Errorf("sha256 digest must be %d lowercase hex characters", pinHexLen)
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return errors.New("sha256 digest must be lowercase hexadecimal")
		}
	}
	return nil
}

func validatePins(pins map[string]string) error {
	for templateName, digest := range pins {
		if err := ValidateName(templateName); err != nil {
			return fmt.Errorf("invalid pinned template name %q: %w", util.Sanitize(templateName), err)
		}
		if err := ValidatePin(digest); err != nil {
			return fmt.Errorf("invalid pin for template %q: %w", util.Sanitize(templateName), err)
		}
	}
	return nil
}

func clonePins(pins map[string]string) map[string]string {
	if pins == nil {
		return nil
	}
	out := make(map[string]string, len(pins))
	for k, v := range pins {
		out[k] = v
	}
	return out
}

// RegistryPolicy is the trusted, token-free registry policy used by template
// resolution: configured source identity, order, and per-template SHA-256 pins.
// A cached template is rendered only when its tree hash matches a configured
// pin and its manifest identifies the same template, version, and download URL.
type RegistryPolicy struct {
	Name    string
	URL     string
	Version string
	Pins    map[string]string
}

// NewRegistryPolicy copies the non-secret registry fields needed for
// resolution. Tokens never enter resolution policy.
func NewRegistryPolicy(r Registry) RegistryPolicy {
	return RegistryPolicy{
		Name:    r.Name,
		URL:     r.URL,
		Version: r.Version,
		Pins:    clonePins(r.Pins),
	}
}

// PoliciesFromRegistries converts configured registries to resolution policies
// in insertion (precedence) order.
func PoliciesFromRegistries(registries []Registry) []RegistryPolicy {
	policies := make([]RegistryPolicy, 0, len(registries))
	for _, r := range registries {
		policies = append(policies, NewRegistryPolicy(r))
	}
	return policies
}

// DefaultPoliciesForCache returns resolution policies from the process's
// configured registries when cacheDir is the configured default cache root.
// It lets direct ReadTemplate callers (including custom handlers that only
// receive registry names) resolve through configured pins without trusting
// cache-local metadata; a different cache root or unreadable config returns nil
// and disables the registry tier (fail closed).
func DefaultPoliciesForCache(cacheDir string, names []string) []RegistryPolicy {
	if cacheDir == "" || len(names) == 0 {
		return nil
	}
	m, err := NewManager()
	if err != nil {
		return nil
	}
	if filepath.Clean(m.CacheDir()) == "" || filepath.Clean(m.CacheDir()) != filepath.Clean(cacheDir) {
		return nil
	}
	return policiesForConfiguredNames(m.List(), names)
}

func policiesForConfiguredNames(registries []Registry, names []string) []RegistryPolicy {
	byName := make(map[string]Registry, len(registries))
	for _, r := range registries {
		if _, exists := byName[r.Name]; !exists {
			byName[r.Name] = r
		}
	}
	policies := make([]RegistryPolicy, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if _, dup := seen[name]; dup {
			continue
		}
		r, ok := byName[name]
		if !ok {
			continue
		}
		seen[name] = struct{}{}
		policies = append(policies, NewRegistryPolicy(r))
	}
	return policies
}

// validateNameForm rejects names whose shape makes them unsafe as a single path
// segment: empty, the special entries "." and "..", or anything containing a
// path separator or drive syntax.
func validateNameForm(name string) error {
	if name == "" {
		return errors.New("name must not be empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("name %q is a reserved path segment", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("name %q must not contain a path separator", name)
	}
	// A colon is not a separator on Unix, but it introduces Windows drive
	// syntax and alternate data streams, so reject it on every platform.
	if strings.ContainsRune(name, ':') {
		return fmt.Errorf("name %q must not contain ':'", name)
	}
	return nil
}

// validateNamePathSafety rejects names that resolve outside the intended single
// path segment: absolute or volume-qualified names, trailing dots or spaces
// (which Windows strips), and Windows-reserved device names.
func validateNamePathSafety(name string) error {
	if filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return fmt.Errorf("name %q must not be absolute", name)
	}
	// Windows silently strips trailing dots and spaces, so ".." spelled with a
	// trailing space would collapse to a traversal segment; reject them.
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return fmt.Errorf("name %q must not end with a dot or space", name)
	}
	if isReservedWindowsName(name) {
		return fmt.Errorf("name %q is a reserved device name", name)
	}
	return nil
}

// validateNameRunes rejects names containing control characters.
func validateNameRunes(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("name %q is not valid UTF-8", util.Sanitize(name))
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("name %q must not contain control characters", name)
		}
	}
	return nil
}

// windowsReservedNames are the classic DOS device names that Windows treats as
// special, so a path segment equal to one of them cannot name an ordinary file
// or directory. The COM1-COM9 and LPT1-LPT9 ranges are handled separately.
var windowsReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
}

// isReservedWindowsName reports whether segment (case-insensitively) names a
// Windows reserved device, so a cache path built from it cannot be created on
// Windows (or could resolve to a device rather than a file).
func isReservedWindowsName(segment string) bool {
	upper := strings.ToUpper(segment)
	if _, ok := windowsReservedNames[upper]; ok {
		return true
	}
	if len(upper) == 4 &&
		(strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) &&
		upper[3] >= '1' && upper[3] <= '9' {
		return true
	}
	return false
}

// validateSubdirectory rejects a registry subdirectory that is absolute or that
// contains a ".." segment. Such a value would make promoteSubdirectory return a
// directory outside the extraction temp dir, which the pull path would then
// rename into the cache. Each segment is normalized (Windows strips trailing
// dots and spaces) before the traversal check so ".. " cannot slip through.
func validateSubdirectory(subdirectory string) error {
	if subdirectory == "" {
		return nil
	}
	if isAbsoluteOrRooted(subdirectory) {
		return fmt.Errorf("subdirectory %q must be relative", subdirectory)
	}
	for _, r := range subdirectory {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("subdirectory %q must not contain control characters", subdirectory)
		}
	}
	for _, raw := range strings.FieldsFunc(subdirectory, func(r rune) bool {
		return r == '/' || r == '\\'
	}) {
		if err := validateSubdirectorySegment(subdirectory, raw); err != nil {
			return err
		}
	}
	return nil
}

// validateSubdirectorySegment rejects a single subdirectory segment that would
// traverse upward or name a Windows-reserved device.
// isAbsoluteOrRooted reports whether p is absolute or rooted (leading separator).
// It also catches a leading "/" on Windows, where filepath.IsAbs does not treat
// such a path as absolute.
func isAbsoluteOrRooted(p string) bool {
	return filepath.IsAbs(p) || filepath.VolumeName(p) != "" ||
		strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)
}

func validateSubdirectorySegment(subdirectory, raw string) error {
	// Windows strips trailing dots and spaces from a path component, so a
	// segment written as ".. " (or "..") can collapse to a traversal
	// segment. Reject both the raw and space/dot-stripped forms.
	if raw == ".." || strings.TrimRight(raw, " ") == ".." ||
		strings.TrimRight(raw, ".") == ".." {
		return fmt.Errorf("subdirectory %q must not contain %q", subdirectory, "..")
	}
	if isReservedWindowsName(raw) || isReservedWindowsName(strings.TrimRight(raw, " .")) {
		return fmt.Errorf("subdirectory %q contains a reserved device name", subdirectory)
	}
	return nil
}

// Registry represents a remote template source.
type Registry struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Token        string `json:"token,omitempty"`
	Version      string `json:"version,omitempty"`
	Subdirectory string `json:"subdirectory,omitempty"`
	// Pins maps a template name to the trusted lowercase SHA-256 tree digest
	// required before that template's downloaded content is cached and on every
	// registry-cache resolution. Pins are intentionally stored in config, not
	// beside the cache content.
	Pins map[string]string `json:"pins,omitempty"`
}

// Config manages the list of known registries.
type Config struct {
	Registries []Registry `json:"registries"`
}

// Manager handles registry config CRUD and cache paths.
type Manager struct {
	configPath string
	cacheDir   string
	mu         sync.Mutex
	config     Config
}

// NewManager creates or loads a registry manager from XDG paths.
func NewManager() (*Manager, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("cannot determine user config dir: %w", util.SanitizeError(err))
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return nil, fmt.Errorf("cannot determine user cache dir: %w", util.SanitizeError(err))
	}

	m := &Manager{
		configPath: filepath.Join(configDir, configDirName, configFileName),
		cacheDir:   filepath.Join(cacheDir, cacheDirName),
	}

	if err := m.load(); err != nil {
		return nil, err
	}
	return m, nil
}

// NewManagerWithPaths creates a manager with explicit paths (for testing).
func NewManagerWithPaths(configPath, cacheDir string) *Manager {
	return &Manager{
		configPath: configPath,
		cacheDir:   cacheDir,
	}
}

func (m *Manager) load() error {
	data, err := readConfigFile(m.configPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			m.config = Config{}
			return nil
		}
		return fmt.Errorf("reading registry config: %w", util.SanitizeError(err))
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parsing registry config %s: %w", util.Sanitize(m.configPath), util.SanitizeError(err))
	}
	for _, r := range cfg.Registries {
		if err := validatePins(r.Pins); err != nil {
			return fmt.Errorf("invalid registry config for %q: %w", util.Sanitize(r.Name), err)
		}
	}
	m.config = cfg
	return nil
}

func (m *Manager) save() error {
	rawParent, _, err := splitConfigParent(m.configPath)
	if err != nil {
		return err
	}
	if _, err := ensureConfigParent(rawParent, configDirPerm); err != nil {
		return fmt.Errorf("creating config dir: %w", util.SanitizeError(err))
	}
	data, err := json.MarshalIndent(&m.config, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling registry config: %w", util.SanitizeError(err))
	}
	saveErr := writeConfigFile(m.configPath, data, configFilePerm)
	if saveErr != nil {
		var warning *DurabilityWarning
		if !errors.As(saveErr, &warning) {
			return fmt.Errorf("writing registry config: %w", util.SanitizeError(saveErr))
		}
	}
	// Best effort: record the registry insertion order next to the cache for
	// older binaries that predate config-derived membership and still read it.
	// The current resolver ignores this file and follows the running process's
	// configured order. If writing fails, the config change still succeeds.
	_ = m.writeRegistryOrder()
	return saveErr
}

const (
	// configLockPollInitial and configLockPollMax bound the wait backoff
	// between lock attempts while another process holds the config lock.
	configLockPollInitial = 2 * time.Millisecond
	configLockPollMax     = 25 * time.Millisecond
	// configSharedPermMask keeps only owner/group read-write bits when deriving
	// lock file modes from an existing config's permissions.
	configSharedPermMask os.FileMode = 0o660
)

// configLockTimeout bounds how long a registry mutation waits for another
// process to finish its load-mutate-save critical section. It is a variable so
// tests can shorten the contention wait.
var configLockTimeout = 10 * time.Second

// registryLockState returns the existing config's metadata (nil when absent)
// and the lock file mode to use for that config.
func registryLockState(configPath string) (os.FileInfo, os.FileMode, error) {
	info, err := os.Stat(configPath) // #nosec G703 -- configPath is the trusted user registry config path
	if errors.Is(err, fs.ErrNotExist) {
		return nil, configFilePerm, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("inspecting registry config: %w", util.SanitizeError(err))
	}
	if !info.Mode().IsRegular() {
		return info, configFilePerm, nil
	}
	return info, (info.Mode().Perm() & configSharedPermMask) | configFilePerm, nil
}

// configLockLocation creates the config's parent directory if needed and
// returns its symlink-resolved path plus the sibling lock path, preserving
// kernel resolution order for unnormalized config paths.
func configLockLocation(configPath string) (dir, lockPath string, err error) {
	rawParent, base, err := splitConfigParent(configPath)
	if err != nil {
		return "", "", err
	}
	dir, err = ensureConfigParent(rawParent, configDirPerm)
	if err != nil {
		return "", "", fmt.Errorf("creating config dir: %w", util.SanitizeError(err))
	}
	return dir, filepath.Join(dir, base+".lock"), nil
}

// lockConfig acquires the cross-process registry config lock and reloads the
// config from disk so the caller mutates the latest state. The returned lock
// must be released by the caller. The caller must hold m.mu.
func (m *Manager) lockConfig() (*filelock.Lock, error) {
	dir, lockPath, err := configLockLocation(m.configPath)
	if err != nil {
		return nil, err
	}
	configInfo, perm, err := registryLockState(m.configPath)
	if err != nil {
		return nil, err
	}
	prepare := func() error {
		if err := os.MkdirAll(dir, configDirPerm); err != nil { // #nosec G703 -- config dir derived from trusted user config root
			return fmt.Errorf("creating config dir: %w", util.SanitizeError(err))
		}
		return nil
	}
	deadline := time.Now().Add(configLockTimeout)
	delay := configLockPollInitial
	var permissionSince time.Time
	for {
		lock, acquireErr := filelock.TryAcquire(dir, lockPath, perm, prepare)
		if acquireErr == nil {
			preserveLockOwnership(lock, configInfo)
			if loadErr := m.load(); loadErr != nil {
				_ = lock.Release()
				return nil, loadErr
			}
			return lock, nil
		}
		if !shouldRetryConfigLockError(acquireErr, lockPath) {
			return nil, fmt.Errorf("acquiring registry config lock: %w", util.SanitizeError(acquireErr))
		}
		now := time.Now()
		if !now.Before(deadline) {
			return nil, fmt.Errorf("timed out waiting for registry config lock %s: %w",
				util.Sanitize(lockPath), util.SanitizeError(acquireErr))
		}
		if persistentLockPermission(acquireErr, &permissionSince, now) {
			return nil, fmt.Errorf("acquiring registry config lock %s: %w",
				util.Sanitize(lockPath), util.SanitizeError(acquireErr))
		}
		time.Sleep(delay)
		delay = nextLockPollDelay(delay)
	}
}

// persistentLockPermission tracks how long a permission failure has persisted
// and reports when the grace period has elapsed so a permanent denial fails
// with its underlying cause instead of waiting for the full lock timeout.
func persistentLockPermission(err error, since *time.Time, now time.Time) bool {
	if configLockPermissionGrace <= 0 || !isConfigLockPermissionError(err) {
		*since = time.Time{}
		return false
	}
	if since.IsZero() {
		*since = now
		return false
	}
	return now.Sub(*since) >= configLockPermissionGrace
}

// nextLockPollDelay doubles delay up to configLockPollMax.
func nextLockPollDelay(delay time.Duration) time.Duration {
	delay *= 2
	if delay > configLockPollMax {
		return configLockPollMax
	}
	return delay
}

// registryOrderFileName is the file, stored at the root of the template cache,
// that records the order in which registries were added. It is retained for
// mixed-version compatibility: older binaries use it for precedence, but the
// current resolver derives order from the configured registries slice instead.
const registryOrderFileName = ".registry-order.json"

// registryOrder is the on-disk representation of the registry precedence order.
type registryOrder struct {
	Registries []string `json:"registries"`
}

// writeRegistryOrder persists the current registry insertion order next to the
// cache. It is best effort; callers ignore the error so a cache-side write
// failure never blocks a config change. Only older binaries read it.
func (m *Manager) writeRegistryOrder() error {
	if m.cacheDir == "" {
		return nil
	}
	names := make([]string, 0, len(m.config.Registries))
	for _, r := range m.config.Registries {
		names = append(names, r.Name)
	}
	data, err := json.MarshalIndent(registryOrder{Registries: names}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.cacheDir, cacheDirPerm); err != nil { // #nosec G703 -- cache dir derived from trusted user cache root
		return err
	}
	return os.WriteFile(filepath.Join(m.cacheDir, registryOrderFileName), data, cacheFilePerm) // #nosec G703 -- order-file path derived from trusted cache root
}

// readRegistryOrder loads the recorded registry precedence order, or nil when it
// is absent or unreadable. The current resolver no longer consults it; it is
// kept for mixed-version compatibility and diagnostics.
func readRegistryOrder(cacheDir string) []string {
	//nolint:gosec // path is derived from the cache root, not user input
	data, err := os.ReadFile(filepath.Join(cacheDir, registryOrderFileName))
	if err != nil {
		return nil
	}
	var o registryOrder
	if err := json.Unmarshal(data, &o); err != nil {
		return nil
	}
	return o.Registries
}

// validateAddFields checks the arguments shared by Add and ValidateAdd.
func validateAddFields(name, subdirectory string) error {
	if err := ValidateName(name); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	return validateSubdirectory(subdirectory)
}

// ensureAddAvailable reports whether name is not already configured. The caller
// must hold m.mu.
func (m *Manager) ensureAddAvailable(name string) error {
	for _, r := range m.config.Registries {
		if r.Name == name {
			return fmt.Errorf("registry %q already exists", name)
		}
	}
	return nil
}

// findRegistryIndex returns the first configured index for name. The resolver
// gives the earliest match precedence, so mutations and lookups share it. The
// caller must hold m.mu.
func (m *Manager) findRegistryIndex(name string) (int, bool) {
	for i, r := range m.config.Registries {
		if r.Name == name {
			return i, true
		}
	}
	return 0, false
}

// Add registers a new registry with optional token, version, and subdirectory.
func (m *Manager) Add(name, url, token, version, subdirectory string) error {
	return m.AddWithPins(name, url, token, version, subdirectory, nil)
}

// AddWithPins registers a new registry with optional initial per-template
// digest pins. Pins are validated before the config is saved.
func (m *Manager) AddWithPins(name, url, token, version, subdirectory string, pins map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateAddFields(name, subdirectory); err != nil {
		return err
	}
	if err := ValidateVersion(version); err != nil {
		return fmt.Errorf("invalid registry version: %w", err)
	}
	if err := validatePins(pins); err != nil {
		return err
	}

	lock, err := m.lockConfig()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	// Reclaim attributed staging residue before appending. The removal of any
	// matching name has already been saved, so the sweep deletes rather than
	// restores it; running before the duplicate check keeps a rejected add from
	// mutating the cache.
	m.sweepEvictedCaches(time.Now())

	if err := m.ensureAddAvailable(name); err != nil {
		return err
	}

	previous := m.config
	registries := make([]Registry, len(previous.Registries), len(previous.Registries)+1)
	copy(registries, previous.Registries)
	registries = append(registries, Registry{
		Name:         name,
		URL:          url,
		Token:        token,
		Version:      version,
		Subdirectory: subdirectory,
		Pins:         clonePins(pins),
	})
	m.config = Config{Registries: registries}
	if err := m.save(); err != nil {
		if !isDurabilityWarning(err) {
			m.config = previous
		}
		return err
	}
	return nil
}

// Pin sets or rotates the trusted SHA-256 tree digest for templateName in the
// named registry's config. Existing cache content that does not match the new
// pin becomes inert on resolution until it is re-pulled and verified.
func (m *Manager) Pin(registryName, templateName, digest string) error {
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

	lock, err := m.lockConfig()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	idx, ok := m.findRegistryIndex(registryName)
	if !ok {
		return fmt.Errorf("registry %q not found", registryName)
	}
	previous := m.config
	registries := make([]Registry, len(previous.Registries))
	copy(registries, previous.Registries)
	pins := clonePins(registries[idx].Pins)
	if pins == nil {
		pins = make(map[string]string, 1)
	}
	pins[templateName] = digest
	registries[idx].Pins = pins
	m.config = Config{Registries: registries}
	if err := m.save(); err != nil {
		if !isDurabilityWarning(err) {
			m.config = previous
		}
		return err
	}
	return nil
}

// installPinIfCompatible atomically installs a first pin only when the named
// registry still matches the source identity observed by the pull and no
// conflicting pin has appeared. It runs under the config lock so concurrent
// rotations or first pulls cannot silently overwrite each other. A committed
// durability warning is returned as-is after the pin change is visible.
func (m *Manager) installPinIfCompatible(
	registryName, templateName, expectedURL, expectedVersion, expectedSubdirectory, digest string,
) error {
	if err := validatePinInstallArgs(registryName, templateName, digest); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	lock, err := m.lockConfig()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	idx, ok := m.findRegistryIndex(registryName)
	if !ok {
		return fmt.Errorf("registry %q not found", registryName)
	}
	return m.installPinLocked(idx, registryName, templateName, expectedURL, expectedVersion, expectedSubdirectory, digest)
}

func validatePinInstallArgs(registryName, templateName, digest string) error {
	if err := ValidateName(registryName); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	if err := ValidateName(templateName); err != nil {
		return fmt.Errorf("invalid template name: %w", err)
	}
	return ValidatePin(digest)
}

func (m *Manager) installPinLocked(
	idx int, registryName, templateName, expectedURL, expectedVersion, expectedSubdirectory, digest string,
) error {
	registry := m.config.Registries[idx]
	if registry.URL != expectedURL || registry.Version != expectedVersion || registry.Subdirectory != expectedSubdirectory {
		return fmt.Errorf(
			"registry %q changed while pulling template %q; refusing to install a pin for a different source (retry the pull)",
			util.Sanitize(registryName), util.Sanitize(templateName))
	}
	existing := registry.Pins[templateName]
	if existing == digest {
		return nil
	}
	if existing != "" {
		return fmt.Errorf(
			"template %q in registry %q is already pinned to sha256 %s; refusing to overwrite with sha256 %s "+
				"(rotate explicitly with 'scbake template pin %s --registry %s --sha256 <digest>')",
			util.Sanitize(templateName), util.Sanitize(registryName), existing, digest,
			util.Sanitize(templateName), util.Sanitize(registryName))
	}

	previous := m.config
	registries := make([]Registry, len(previous.Registries))
	copy(registries, previous.Registries)
	pins := clonePins(registry.Pins)
	if pins == nil {
		pins = make(map[string]string, 1)
	}
	pins[templateName] = digest
	registries[idx].Pins = pins
	m.config = Config{Registries: registries}
	if err := m.save(); err != nil {
		if !isDurabilityWarning(err) {
			m.config = previous
		}
		return err
	}
	return nil
}

// SetToken updates the token for an existing registry.
func (m *Manager) SetToken(name, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	lock, err := m.lockConfig()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	// A token rotation may be the first mutation after a crash, so reclaim
	// attributed residue before looking the registry up.
	m.sweepEvictedCaches(time.Now())

	for i := range m.config.Registries {
		if m.config.Registries[i].Name == name {
			previous := m.config
			registries := make([]Registry, len(previous.Registries))
			copy(registries, previous.Registries)
			registries[i].Token = token
			m.config = Config{Registries: registries}
			if err := m.save(); err != nil {
				if !isDurabilityWarning(err) {
					m.config = previous
				}
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("registry %q not found", name)
}

// Get returns a registry by name. Returns nil if not found.
func (m *Manager) Get(name string) *Registry {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, r := range m.config.Registries {
		if r.Name == name {
			return &Registry{
				Name:         r.Name,
				URL:          r.URL,
				Token:        r.Token,
				Version:      r.Version,
				Subdirectory: r.Subdirectory,
				Pins:         clonePins(r.Pins),
			}
		}
	}
	return nil
}

// Remove deletes a registry by name. Returns an error if not found.
//
// The cached directory is first renamed aside inside the cache root, then the
// config change is saved, and only then is the staging directory deleted. If
// saving fails, both the in-memory config and the cache directory are restored
// and the combined error is returned. A staging or restore failure therefore
// happens before the config change is durable and is reported as an error.
//
// Once the replacement rename has succeeded the removal is durable: a directory
// fsync failure is reported as a *DurabilityWarning and a later failure to delete
// the staged tree is reported as an *EvictionWarning; callers may treat warning
// errors as a successful removal because the change is committed. The next
// registry mutation retries staged cleanup.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	lock, err := m.lockConfig()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	// Reclaim attributed residue first. On a retry after a post-save cleanup
	// failure this deletes the old staged tree before the not-found check.
	m.sweepEvictedCaches(time.Now())

	idx, ok := m.findRegistryIndex(name)
	if !ok {
		return fmt.Errorf("registry %q not found", name)
	}

	staged, err := m.stageRegistryCache(name)
	if err != nil {
		return err
	}

	// Build a new slice instead of appending into the old backing array, so the
	// previous config (restored on a save failure) is not mutated in place.
	registries := make([]Registry, 0, len(m.config.Registries)-1)
	registries = append(registries, m.config.Registries[:idx]...)
	registries = append(registries, m.config.Registries[idx+1:]...)
	previous := m.config
	m.config = Config{Registries: registries}

	saveWarning := m.save()
	if saveWarning != nil && !isDurabilityWarning(saveWarning) {
		return m.rollbackFailedRemoval(saveWarning, previous, staged, name)
	}

	var evictionWarning error
	if err := m.discardRegistryCache(staged); err != nil {
		evictionWarning = &EvictionWarning{Registry: name, Path: staged.staging, Err: err}
	}
	return combineRemovalWarnings(saveWarning, evictionWarning)
}

// isDurabilityWarning reports whether err is a committed-save warning that must
// not trigger a rollback.
func isDurabilityWarning(err error) bool {
	var warning *DurabilityWarning
	return errors.As(err, &warning)
}

// rollbackFailedRemoval restores the previous in-memory config and staged cache
// after a save failure that occurred before the config was replaced.
func (m *Manager) rollbackFailedRemoval(err error, previous Config, staged stagedRegistryCache, name string) error {
	m.config = previous
	if restoreErr := m.restoreRegistryCache(staged); restoreErr != nil {
		return fmt.Errorf("%w; restoring cached templates for registry %q also failed: %v",
			err, name, restoreErr)
	}
	return err
}

// combineRemovalWarnings joins committed-save and post-save cleanup warnings.
func combineRemovalWarnings(saveWarning, evictionWarning error) error {
	if saveWarning != nil && evictionWarning != nil {
		return errors.Join(saveWarning, evictionWarning)
	}
	if saveWarning != nil {
		return saveWarning
	}
	return evictionWarning
}

// evictionStagePrefix names the temporary sibling directory that holds a cache
// entry between the rename-aside and the config save. It stays inside the cache
// root, so the rename never crosses a filesystem (or volume on Windows).
const evictionStagePrefix = ".evict-"

const (
	// evictionKeyBytes is the truncated SHA-256 length embedded in a staging
	// path. 48 bits makes an accidental collision negligible; an attacker who
	// can plant a staging root can already write the cache itself.
	evictionKeyBytes = 6
	// evictionKeyHexLen is the length of the hex-encoded key in a staging name.
	evictionKeyHexLen = 2 * evictionKeyBytes
	// evictionSweepGrace protects a staging root that another process has just
	// created but not yet renamed or saved over. A normal stage-to-save window
	// is milliseconds, so a minute only delays reclaiming abandoned residue.
	evictionSweepGrace = time.Minute
)

// evictionKey derives the short key embedded in a staging path. It binds a
// staged tree to the configured registry name and source: a re-add under a
// different name, URL, version, or subdirectory yields a different key, so the
// sweep deletes the old tree instead of restoring it.
//
// Each field is length-prefixed so no value can shift the boundary between
// fields, and the field order is a stability contract with roots already on
// disk. The token is deliberately excluded: it is an Authorization header, not
// part of the download URL, and the pull path also reuses a cache across a token
// rotation.
func evictionKey(reg Registry) string {
	encoded := fmt.Sprintf("%d:%s|%d:%s|%d:%s|%d:%s",
		len(reg.Name), reg.Name,
		len(reg.URL), reg.URL,
		len(reg.Version), reg.Version,
		len(reg.Subdirectory), reg.Subdirectory,
	)
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:evictionKeyBytes])
}

// stagedRegistryCache records a cache directory that was renamed aside while the
// config change is saved. staging is empty when there was nothing to evict.
type stagedRegistryCache struct {
	original string
	staging  string
}

// stageRegistryCache renames <cacheDir>/<name> to a keyed sibling
// .evict-<key>-<random> path inside the cache root. It is a no-op when no cache
// is configured, nothing is cached, the name is invalid (an invalid name can
// never be resolved, so its residue is inert), or the target is missing.
//
// A symlink at <cacheDir>/<name> is renamed as a link; its target is never
// followed. The containment check is lexical (see ensureLexicallyWithin) so the
// link itself is moved rather than refused as if it pointed outside.
func (m *Manager) stageRegistryCache(name string) (stagedRegistryCache, error) {
	if !evictableCacheEntry(m.cacheDir, name) {
		return stagedRegistryCache{}, nil
	}

	target := filepath.Join(m.cacheDir, name)
	if err := ensureLexicallyWithin(m.cacheDir, target); err != nil {
		return stagedRegistryCache{}, fmt.Errorf("evicting cached templates for registry %q: %w", name, err)
	}
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- cache entry derived from validated cache root and name
		return stagedRegistryCache{}, nil
	} else if err != nil {
		return stagedRegistryCache{}, fmt.Errorf("evicting cached templates for registry %q: %w", name, err)
	}

	reg, ok := m.firstRegistry(name)
	if !ok {
		return stagedRegistryCache{}, fmt.Errorf("evicting cached templates for registry %q: registry is not configured", name)
	}

	staging, err := reserveEvictionPath(m.cacheDir, evictionKey(reg))
	if err != nil {
		return stagedRegistryCache{}, fmt.Errorf("evicting cached templates for registry %q: %w", name, err)
	}
	if err := os.Rename(target, staging); err != nil { // #nosec G703 -- validated cache entry staged inside cache root
		return stagedRegistryCache{}, fmt.Errorf("evicting cached templates for registry %q: %w", name, err)
	}
	return stagedRegistryCache{original: target, staging: staging}, nil
}

// firstRegistry returns the first configured registry with the given name. The
// resolver gives the earliest match precedence, so the sweep must attribute a
// staged tree to the same registry.
func (m *Manager) firstRegistry(name string) (Registry, bool) {
	for _, r := range m.config.Registries {
		if r.Name == name {
			return r, true
		}
	}
	return Registry{}, false
}

// evictableCacheEntry reports whether a cache entry could exist for name. An
// invalid name is not evictable because it can never be resolved.
func evictableCacheEntry(cacheDir, name string) bool {
	return cacheDir != "" && ValidateName(name) == nil
}

// reserveEvictionPath returns an unused path inside cacheDir for a staged cache
// entry. MkdirTemp picks the unique name atomically; the empty directory is then
// removed so the path can receive the rename. All staging stays on the same
// volume as <cacheDir>/<name>, so the rename is a same-parent move.
func reserveEvictionPath(cacheDir, key string) (string, error) {
	dir, err := os.MkdirTemp(cacheDir, evictionStagePrefix+key+"-")
	if err != nil {
		return "", fmt.Errorf("creating eviction staging path: %w", err)
	}
	if err := os.Remove(dir); err != nil { // #nosec G703 -- temp path created inside validated cache dir
		return "", fmt.Errorf("preparing eviction staging path: %w", err)
	}
	return dir, nil
}

// restoreRegistryCache moves a staged cache entry back after a failed save. It
// is a no-op when nothing was staged.
func (m *Manager) restoreRegistryCache(staged stagedRegistryCache) error {
	if staged.staging == "" {
		return nil
	}
	if err := ensureLexicallyWithin(m.cacheDir, staged.staging); err != nil {
		return err
	}
	if err := ensureLexicallyWithin(m.cacheDir, staged.original); err != nil {
		return err
	}
	return os.Rename(staged.staging, staged.original)
}

// discardRegistryCache deletes a staged cache entry after the config change is
// durable. It is a no-op when nothing was staged. A staged symlink is unlinked
// without following it; a staged directory tree is removed recursively. A
// failure here is reported as an *EvictionWarning by Remove: the removal has
// already been saved, and the next sweep retries the cleanup.
func (m *Manager) discardRegistryCache(staged stagedRegistryCache) error {
	if staged.staging == "" {
		return nil
	}
	if err := ensureLexicallyWithin(m.cacheDir, staged.staging); err != nil {
		return err
	}
	info, err := os.Lstat(staged.staging)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(staged.staging)
	}
	return os.RemoveAll(staged.staging)
}

// EvictionWarning reports that a registry removal was saved but its staged cache
// tree could not be deleted. The removal is durable, so callers should treat the
// command as successful; the next registry mutation sweeps the residue.
type EvictionWarning struct {
	// Registry is the name of the registry that was removed.
	Registry string
	// Path is the staging path that could not be deleted.
	Path string
	// Err is the underlying cleanup error.
	Err error
}

// Error describes the durable removal and the retried cleanup.
func (w *EvictionWarning) Error() string {
	return fmt.Sprintf(
		"registry %q was removed, but its cached templates could not be deleted from %s: %v; the next registry mutation will retry the cleanup",
		w.Registry, util.Sanitize(w.Path), util.SanitizeError(w.Err),
	)
}

// Unwrap returns the underlying cleanup error so errors.Is and errors.As can
// inspect it.
func (w *EvictionWarning) Unwrap() error {
	return w.Err
}

// parseEvictionRoot parses a keyed staging basename this version writes:
// ".evict-" followed by evictionKeyHexLen lowercase hex digits, "-", and one or
// more ASCII digits. Anything else (including the legacy random ".evict-<digits>"
// roots) is unattributable and is left alone.
func parseEvictionRoot(base string) (key string, ok bool) {
	rest, found := strings.CutPrefix(base, evictionStagePrefix)
	if !found || len(rest) < evictionKeyHexLen+2 {
		return "", false
	}
	key = rest[:evictionKeyHexLen]
	if rest[evictionKeyHexLen] != '-' {
		return "", false
	}
	if !isLowerHex(key) || !isASCIIDigits(rest[evictionKeyHexLen+1:]) {
		return "", false
	}
	return key, true
}

// isLowerHex reports whether s is non-empty lowercase hexadecimal.
func isLowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// isASCIIDigits reports whether s is non-empty and all ASCII digits.
func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// sweepEvictedCaches reclaims attributed staging residue left by an interrupted
// or failed removal. It runs at the start of every config mutation, under m.mu,
// so the configured set it reads matches the set the mutation is about to
// change.
//
// A staged root is restored only when its key still maps to a configured,
// validly named registry and that registry's live path is absent. Every other
// parseable root is deleted. The sweep is best effort: any error (an unreadable
// cache, a race with another process, a permission failure) leaves the entry for
// a later sweep and never aborts the mutation. Legacy random roots, configured
// registries whose names begin with the staging prefix, and roots younger than
// the grace period are never touched.
func (m *Manager) sweepEvictedCaches(now time.Time) {
	if m.cacheDir == "" {
		return
	}
	entries, err := os.ReadDir(m.cacheDir)
	if err != nil {
		// A missing or unreadable cache has nothing to reclaim.
		return
	}

	// Skip any entry whose name is a configured registry: a live registry may
	// legitimately be named ".evict-..." and must never be swept.
	configuredNames := make(map[string]struct{}, len(m.config.Registries))
	// Attribute each key to the first configured registry with a valid name,
	// matching the resolver's precedence. Invalid or duplicate hand-edited
	// entries cannot produce a restore.
	byKey := make(map[string]Registry, len(m.config.Registries))
	for _, reg := range m.config.Registries {
		configuredNames[reg.Name] = struct{}{}
		if ValidateName(reg.Name) != nil {
			continue
		}
		key := evictionKey(reg)
		if _, exists := byKey[key]; !exists {
			byKey[key] = reg
		}
	}

	for _, entry := range entries {
		m.sweepEvictionRoot(now, entry, configuredNames, byKey)
	}
}

// sweepEvictionRoot applies the restore-or-discard decision to one cache entry.
// DirEntry.Info reports the entry itself (never a symlink target), so the grace
// check cannot be redirected outside the cache.
func (m *Manager) sweepEvictionRoot(now time.Time, entry os.DirEntry, configuredNames map[string]struct{}, byKey map[string]Registry) {
	base := entry.Name()
	if !strings.HasPrefix(base, evictionStagePrefix) {
		return
	}
	if _, configured := configuredNames[base]; configured {
		return
	}
	key, ok := parseEvictionRoot(base)
	if !ok {
		return
	}
	info, err := entry.Info()
	if err != nil || now.Sub(info.ModTime()) < evictionSweepGrace {
		return
	}
	root := filepath.Join(m.cacheDir, base)
	if err := ensureLexicallyWithin(m.cacheDir, root); err != nil {
		return
	}
	reg, ok := byKey[key]
	if !ok {
		// The registry is gone, renamed, or re-added from a different source:
		// the staged tree can never be served safely, so discard it.
		_ = os.RemoveAll(root) // #nosec G703 -- aged staging root validated inside cache dir
		return
	}
	m.restoreOrDiscardEvictionRoot(root, filepath.Join(m.cacheDir, reg.Name))
}

// restoreOrDiscardEvictionRoot restores root to live when the live path is
// absent, and discards root when live exists (live wins; it is never
// overwritten). It uses Lstat only and never follows a symlink.
func (m *Manager) restoreOrDiscardEvictionRoot(root, live string) {
	if _, err := os.Lstat(live); err == nil { // #nosec G703 -- live cache path derived from validated registry name
		_ = os.RemoveAll(root) // #nosec G703 -- aged staging root validated inside cache dir
		return
	} else if !errors.Is(err, fs.ErrNotExist) {
		// Cannot decide safely; keep the tree for a later sweep.
		return
	}
	if err := ensureLexicallyWithin(m.cacheDir, live); err != nil {
		return
	}
	_ = os.Rename(root, live) // #nosec G703 -- restore target validated inside cache dir
}

// List returns a copy of all registries in the order they were added. That
// insertion order is the resolution precedence: when more than one cached
// registry provides the same template, the earliest-added one wins.
func (m *Manager) List() []Registry {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Registry, len(m.config.Registries))
	for i, r := range m.config.Registries {
		out[i] = r
		out[i].Pins = clonePins(r.Pins)
	}
	return out
}

// CacheDir returns the root cache directory for pulled templates.
func (m *Manager) CacheDir() string {
	return m.cacheDir
}

// TemplateCachePath returns the directory where a specific template from
// a registry would be cached: <cacheDir>/<registry>/<template>/
//
// It returns the empty string when either name is not a safe single path
// segment, so a traversal name can never produce a path outside cacheDir.
func TemplateCachePath(cacheDir, registryName, templateName string) string {
	if ValidateName(registryName) != nil || ValidateName(templateName) != nil {
		return ""
	}
	return filepath.Join(cacheDir, registryName, templateName)
}

// manifestSuffix is appended to a template cache directory to form the path of
// the integrity manifest that accompanies it.
const manifestSuffix = ".manifest.json"

// TemplateManifestPath returns the path of the integrity manifest recorded for
// a cached template. The manifest is a sibling of the template directory
// (never inside it) so its own bytes are excluded from the tree hash:
// <cacheDir>/<registry>/<template>.manifest.json
//
// It returns the empty string when either name is not a safe single path
// segment (see TemplateCachePath).
func TemplateManifestPath(cacheDir, registryName, templateName string) string {
	base := TemplateCachePath(cacheDir, registryName, templateName)
	if base == "" {
		return ""
	}
	return base + manifestSuffix
}
