package templateregistry

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
	"sort"
	"strings"
	"time"
)

const (
	httpTimeout     = 60 * time.Second
	maxArchiveBytes = 10 << 20

	cacheDirPerm  os.FileMode = 0750
	cacheFilePerm os.FileMode = 0640

	// stagingDirPrefix names the per-pull staging directories.
	stagingDirPrefix = ".scbake-stage-"
)

// Pull downloads a template from a registry and caches it locally, enforcing
// the registry's trusted SHA-256 pin for the template.
func (m *Manager) Pull(registryName, templateName string) error {
	_, err := m.PullContext(context.Background(), registryName, templateName)
	return err
}

// PullContext is Pull with a caller-supplied cancellation context. It reports
// fetched=true when a download happened and fetched=false when a valid cached
// copy was reused (in which case no request is made).
func (m *Manager) PullContext(ctx context.Context, registryName, templateName string) (bool, error) {
	return m.PullContextWithDigest(ctx, registryName, templateName, "")
}

// PullContextWithDigest is PullContext with an optional out-of-band SHA-256
// tree digest. The first successful pull of a template requires either a digest
// supplied here or a pin already recorded in the registry config; the digest is
// verified against the extracted tree before anything is cached or recorded.
// Supplying a digest that disagrees with an existing pin fails rather than
// silently rotating trust; use Manager.Pin or `scbake template pin` for an
// explicit rotation.
func (m *Manager) PullContextWithDigest(ctx context.Context, registryName, templateName, suppliedDigest string) (bool, error) {
	pr, err := m.pullRequest(ctx, registryName, templateName, suppliedDigest)
	if err != nil {
		return false, err
	}
	return m.pullFromURL(pr)
}

// PullPlan describes what a pull would do without contacting the registry or
// writing the cache. URL is the redacted archive URL a cache miss would fetch.
type PullPlan struct {
	RegistryName string
	TemplateName string
	URL          string
	Version      string
	Subdirectory string
	// Cached reports that a valid cached copy already satisfies the pull, so
	// the real command would perform no request and write no cache entry.
	Cached bool
	// PinToInstall is the newly supplied trusted digest that a successful real
	// pull would persist in registries.json. It is empty when no config pin
	// change is planned (for example the pin is already stored/equal, no
	// digest was supplied, or the pin/source conflicts with current config).
	PinToInstall string
}

// PlanPull computes what PullContext would do without making a network request
// or writing the cache. It shares the request construction, containment check,
// and cache validation with the real pull, so invalid names, registries,
// subdirectories, cache paths, and download URLs fail the same way.
func (m *Manager) PlanPull(registryName, templateName string) (PullPlan, error) {
	return m.PlanPullWithDigest(registryName, templateName, "")
}

// PlanPullWithDigest is PlanPull with the same optional out-of-band digest as
// PullContextWithDigest.
func (m *Manager) PlanPullWithDigest(registryName, templateName, suppliedDigest string) (PullPlan, error) {
	pr, err := m.pullRequest(context.Background(), registryName, templateName, suppliedDigest)
	if err != nil {
		return PullPlan{}, err
	}
	manifestPath := TemplateManifestPath(m.cacheDir, pr.registryName, pr.templateName)
	if err := m.validatePull(pr, manifestPath); err != nil {
		return PullPlan{}, err
	}
	plan := PullPlan{
		RegistryName: pr.registryName,
		TemplateName: pr.templateName,
		URL:          RedactURL(pr.downloadURL),
		Version:      pr.version,
		Subdirectory: pr.subdirectory,
	}
	if cacheIsValid(pr, manifestPath) {
		plan.Cached = true
		if m.canInstallFirstPin(pr) {
			plan.PinToInstall = pr.pin
		}
		return plan, nil
	}
	// A cache miss would construct the request before contacting the registry;
	// validate it here without sending anything so malformed URLs fail alike.
	if _, err := newDownloadRequest(pr.ctx, pr.downloadURL, pr.token); err != nil {
		return PullPlan{}, err
	}
	if m.canInstallFirstPin(pr) {
		plan.PinToInstall = pr.pin
	}
	return plan, nil
}

// canInstallFirstPin is the side-effect-free planning counterpart to
// installPinIfCompatible: it reports whether a real pull would persist the
// newly supplied pin, matching the source-identity, existing-pin, and conflict
// checks without locking or writing config.
func (m *Manager) canInstallFirstPin(pr pullRequest) bool {
	if !pr.persistPin || ValidatePin(pr.pin) != nil {
		return false
	}
	registry := m.Get(pr.registryName)
	if registry == nil {
		return false
	}
	if registry.URL != pr.registryURL || registry.Version != pr.version || registry.Subdirectory != pr.subdirectory {
		return false
	}
	return registry.Pins[pr.templateName] == ""
}

func registryDownloadURL(baseURL, version, templateName string) string {
	templatePart := templateName
	if version != "" {
		templatePart = templateName + "/" + version
	}
	return fmt.Sprintf("%s/%s.tar.gz", strings.TrimRight(baseURL, "/"), templatePart)
}

// resolvePullPin returns the trusted digest that a pull must verify. An
// existing config pin is authoritative; a newly supplied digest may establish
// the first pin, but cannot silently replace an existing one.
func resolvePullPin(registryName, templateName, stored, supplied string) (pin string, persist bool, err error) {
	if supplied != "" {
		if err := ValidatePin(supplied); err != nil {
			return "", false, fmt.Errorf("invalid --sha256 digest: %w", err)
		}
	}
	if stored != "" {
		if err := ValidatePin(stored); err != nil {
			return "", false, fmt.Errorf("registry %q has an invalid pinned digest for template %q: %w",
				util.Sanitize(registryName), util.Sanitize(templateName), err)
		}
		if supplied != "" && supplied != stored {
			return "", false, fmt.Errorf(
				"template %q from registry %q is pinned to sha256 %s, but supplied sha256 %s does not match; "+
					"refusing to change the pin during pull (rotate it explicitly with "+
					"'scbake template pin %s --registry %s --sha256 <digest>')",
				templateName, registryName, stored, supplied, templateName, registryName)
		}
		return stored, false, nil
	}
	if supplied == "" {
		templateDisplay := util.Sanitize(templateName)
		registryDisplay := util.Sanitize(registryName)
		return "", false, fmt.Errorf(
			"template %q from registry %q has no trusted sha256 pin; supply it once out of band with "+
				"'scbake template pull %s --registry %s --sha256 <digest>' or pin it first with "+
				"'scbake template pin %s --registry %s --sha256 <digest>'",
			templateDisplay, registryDisplay, templateDisplay, registryDisplay, templateDisplay, registryDisplay)
	}
	return supplied, true, nil
}

// pullRequest resolves the registry, token, trusted pin, archive URL, and cache
// destination shared by PullContextWithDigest and PlanPullWithDigest.
func (m *Manager) pullRequest(ctx context.Context, registryName, templateName, suppliedDigest string) (pullRequest, error) {
	if err := ValidateName(registryName); err != nil {
		return pullRequest{}, fmt.Errorf("invalid registry name: %w", err)
	}
	if err := ValidateName(templateName); err != nil {
		return pullRequest{}, fmt.Errorf("invalid template name: %w", err)
	}

	registry := m.Get(registryName)
	if registry == nil {
		return pullRequest{}, fmt.Errorf("registry %q not found", registryName)
	}
	if err := validateSubdirectory(registry.Subdirectory); err != nil {
		return pullRequest{}, err
	}
	if err := ValidateVersion(registry.Version); err != nil {
		return pullRequest{}, fmt.Errorf("registry %q has an invalid version: %w", registryName, err)
	}

	storedPin := registry.Pins[templateName]
	pin, persistPin, err := resolvePullPin(registryName, templateName, storedPin, suppliedDigest)
	if err != nil {
		return pullRequest{}, err
	}

	token := registry.Token
	envKey := RegistryTokenEnvKey(registryName)
	if envToken := os.Getenv(envKey); envToken != "" {
		token = envToken
	}

	downloadURL := registryDownloadURL(registry.URL, registry.Version, templateName)
	destDir := TemplateCachePath(m.cacheDir, registryName, templateName)
	return pullRequest{
		ctx:          ctx,
		downloadURL:  downloadURL,
		token:        token,
		destDir:      destDir,
		registryName: registryName,
		templateName: templateName,
		subdirectory: registry.Subdirectory,
		version:      registry.Version,
		source:       cacheSourceKey(downloadURL),
		pin:          pin,
		persistPin:   persistPin,
		registryURL:  registry.URL,
	}, nil
}

// PullFromURL downloads a template archive from an arbitrary URL and caches it.
// Accepts an optional token for authentication and an optional trailing SHA-256
// tree digest. When omitted, a configured pin for (registryName, templateName)
// is used; otherwise the pull fails rather than trusting a self-computed hash.
func (m *Manager) PullFromURL(registryName, templateName, downloadURL, token string, expectedDigest ...string) error {
	return m.PullFromURLContext(context.Background(), registryName, templateName, downloadURL, token, expectedDigest...)
}

// PullFromURLContext is PullFromURL with a caller-supplied cancellation context.
func (m *Manager) PullFromURLContext(
	ctx context.Context,
	registryName, templateName, downloadURL, token string,
	expectedDigest ...string,
) error {
	if err := ValidateName(registryName); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	if err := ValidateName(templateName); err != nil {
		return fmt.Errorf("invalid template name: %w", err)
	}
	if len(expectedDigest) > 1 {
		return errors.New("at most one sha256 digest may be supplied")
	}
	supplied := ""
	if len(expectedDigest) == 1 {
		supplied = expectedDigest[0]
	}
	stored := ""
	if registry := m.Get(registryName); registry != nil {
		stored = registry.Pins[templateName]
	}
	pin, _, err := resolvePullPin(registryName, templateName, stored, supplied)
	if err != nil {
		return err
	}

	destDir := TemplateCachePath(m.cacheDir, registryName, templateName)
	pullCtx := pullRequest{
		ctx:          ctx,
		downloadURL:  downloadURL,
		token:        token,
		destDir:      destDir,
		registryName: registryName,
		templateName: templateName,
		source:       cacheSourceKey(downloadURL),
		pin:          pin,
	}
	_, err = m.pullFromURL(pullCtx)
	return err
}

type pullRequest struct {
	ctx          context.Context
	downloadURL  string
	token        string
	destDir      string
	registryName string
	templateName string
	subdirectory string
	version      string
	source       string
	pin          string
	persistPin   bool
	registryURL  string
}

func (m *Manager) persistFirstPin(pr pullRequest) error {
	return m.installPinIfCompatible(
		pr.registryName, pr.templateName, pr.registryURL, pr.version, pr.subdirectory, pr.pin)
}

// pullFromURL downloads and caches the template unless a valid cache entry
// already exists. It reports fetched=false for a cache hit, which makes no
// network request, and fetched=true after a download is extracted, verified
// against the trusted pin, and recorded.
func (m *Manager) pullFromURL(pr pullRequest) (bool, error) {
	if pr.ctx == nil {
		pr.ctx = context.Background()
	}
	manifestPath := TemplateManifestPath(m.cacheDir, pr.registryName, pr.templateName)
	if err := m.validatePull(pr, manifestPath); err != nil {
		return false, err
	}

	// A cache hit is only trusted when the directory exists, its contents hash
	// to the offline pin, and the manifest identifies the same template,
	// version, and download source. Anything else is a miss and is re-downloaded
	// (or rejected if the server content does not match the pin).
	if cacheIsValid(pr, manifestPath) {
		if pr.persistPin {
			if err := m.persistFirstPin(pr); err != nil {
				return false, fmt.Errorf("persisting pinned digest: %w", err)
			}
		}
		return false, nil
	}

	// Do not touch the existing cache or manifest yet: a transient download or
	// extraction failure, or a content/pin mismatch, must leave a previously
	// valid cache intact. A committed durability warning after successful
	// promotion still reports fetched=true because the cache was replaced.
	return m.downloadAndCache(pr, manifestPath)
}

// validatePull checks the request's cache configuration, names, and
// subdirectory, then re-checks that the destination and manifest paths are
// strictly inside the cache root. The containment check is enforced again
// immediately before any destructive filesystem operation (see swapIntoCache)
// so a bad name can never reach outside the cache.
func (m *Manager) validatePull(pr pullRequest, manifestPath string) error {
	if m.cacheDir == "" {
		return errors.New("template cache directory is not configured")
	}
	if err := ValidateName(pr.registryName); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	if err := ValidateName(pr.templateName); err != nil {
		return fmt.Errorf("invalid template name: %w", err)
	}
	if err := ValidatePin(pr.pin); err != nil {
		return fmt.Errorf("missing or invalid trusted sha256 pin for template %q: %w", util.Sanitize(pr.templateName), err)
	}
	if err := validateSubdirectory(pr.subdirectory); err != nil {
		return err
	}
	if err := ensureStrictlyWithin(m.cacheDir, pr.destDir); err != nil {
		return err
	}
	return ensureStrictlyWithin(m.cacheDir, manifestPath)
}

// downloadAndCache downloads and stages the archive, verifies the extracted
// tree against the trusted pin, records the pin on first bootstrap, and only
// then promotes the tree into the cache and writes its integrity manifest. It
// returns promoted=true only when the cache was replaced; a committed
// DurabilityWarning or EvictionWarning may accompany a successful promotion.
func (m *Manager) downloadAndCache(pr pullRequest, manifestPath string) (bool, error) {
	resp, err := doDownloadContext(pr.ctx, pr.downloadURL, pr.token, pr.templateName)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	tmpDir, sourceDir, err := stageArchiveFromBody(resp.Body, m.cacheDir, pr.destDir, pr.subdirectory)
	if err != nil {
		return false, err
	}
	defer func() {
		if tmpDir != "" {
			_ = removeAllContained(m.cacheDir, tmpDir)
		}
	}()

	hash, err := hashStagedTemplate(pr, sourceDir)
	if err != nil {
		return false, err
	}
	pinWarning, err := m.installFirstPinIfNeeded(pr)
	if err != nil {
		return false, err
	}
	if err := m.promoteVerifiedCache(pr, manifestPath, tmpDir, sourceDir, hash); err != nil {
		if pinWarning != nil {
			return false, errors.Join(err, pinWarning)
		}
		return false, err
	}
	return true, pinWarning
}

func hashStagedTemplate(pr pullRequest, sourceDir string) (string, error) {
	hash, err := hashTree(sourceDir)
	if err != nil {
		return "", fmt.Errorf("hashing extracted template: %w", err)
	}
	if hash != pr.pin {
		return "", fmt.Errorf(
			"template %q from registry %q: extracted tree sha256 %s does not match pinned sha256 %s; "+
				"refusing to cache or replace trusted content",
			pr.templateName, pr.registryName, hash, pr.pin)
	}
	return hash, nil
}

func (m *Manager) installFirstPinIfNeeded(pr pullRequest) (warning, fatal error) {
	if !pr.persistPin {
		return nil, nil
	}
	err := m.persistFirstPin(pr)
	if err == nil {
		return nil, nil
	}
	wrapped := fmt.Errorf("persisting pinned digest for template %q: %w", pr.templateName, err)
	if isDurabilityWarning(err) {
		return wrapped, nil
	}
	return nil, wrapped
}

func (m *Manager) promoteVerifiedCache(pr pullRequest, manifestPath, tmpDir, sourceDir, hash string) error {
	if err := swapIntoCache(m.cacheDir, pr.destDir, tmpDir, sourceDir); err != nil {
		return err
	}
	if err := writeCacheManifest(manifestPath, pr.templateName, hash, pr.version, pr.source); err != nil {
		_ = removeAllContained(m.cacheDir, pr.destDir)
		_ = removeContained(m.cacheDir, manifestPath)
		return err
	}
	return nil
}

// cacheManifest records the provenance of a cached template: the template name,
// a deterministic SHA-256 of the extracted tree, and the version and download
// URL it was fetched from. It lets the pull path and the resolver detect a
// corrupted, stale, or naively tampered cache directory.
//
// The manifest is cache-local provenance, not the trust root: it is recorded
// only after the extracted tree matches a trusted pin, and resolution validates
// its name, version, source, and hash against the pin stored in registries.json.
// An actor who rewrites the cache tree and this manifest still cannot match the
// external pin; the manifest detects the remaining mismatch and stale source.
type cacheManifest struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"`
}

// cacheSourceKey hashes the download URL. Hashing avoids persisting credentials
// embedded in a URL while still changing when the version or registry changes.
func cacheSourceKey(downloadURL string) string {
	sum := sha256.Sum256([]byte(downloadURL))
	return hex.EncodeToString(sum[:])
}

// cacheIsValid reports whether pr.destDir exists and its single-read manifest
// matches the trusted pin, template name, configured version, download source,
// and freshly computed tree hash.
func cacheIsValid(pr pullRequest, manifestPath string) bool {
	if _, err := os.Stat(pr.destDir); err != nil {
		return false
	}
	return verifiedPinnedCacheManifest(pr.destDir, manifestPath, pr.templateName, pr.version, pr.source, pr.pin) != nil
}

// verifiedPinnedCacheManifest reads and validates one sibling manifest in a
// single pass. The trusted pin must match both the manifest hash and the
// recomputed tree hash, and the manifest must identify the expected template,
// version, and download source. Missing, unreadable, mismatched, or malformed
// manifests return nil so callers fail closed.
func verifiedPinnedCacheManifest(dir, manifestPath, templateName, version, source, pin string) *cacheManifest {
	if ValidatePin(pin) != nil {
		return nil
	}
	mf, err := readCacheManifest(manifestPath)
	if err != nil || !manifestMatches(mf, templateName, version, source, pin) {
		return nil
	}
	if !treeMatchesPin(dir, pin, mf.Hash) {
		return nil
	}
	return mf
}

func manifestMatches(mf *cacheManifest, templateName, version, source, pin string) bool {
	return mf.Name == templateName && mf.Version == version && mf.Source == source && mf.Hash == pin
}

func treeMatchesPin(dir, pin, manifestHash string) bool {
	hash, err := hashTree(dir)
	if err != nil {
		return false
	}
	// A hash equal to the pin's tree digest is required, and an empty tree is
	// never considered valid even if its hash was recorded and pinned.
	return treeHasRegularFile(dir) && hash == pin && hash == manifestHash
}

// treeHasRegularFile reports whether dir contains at least one regular file at
// any depth. It uses the shared walkTemplateFiles rules and treats any walk
// error, including a non-regular entry, as "no valid file" so callers fail
// closed.
func treeHasRegularFile(dir string) bool {
	found := false
	err := walkTemplateFiles(dir, func(_, _ string) error {
		found = true
		return nil
	})
	return err == nil && found
}

// cacheProvenanceIdentity pins both the verified template tree and the cache
// source key recorded in the manifest, so a re-pull that changes content or the
// download source URL changes provenance even when the configured version is
// unversioned or unchanged.
func cacheProvenanceIdentity(mf *cacheManifest) string {
	hasher := sha256.New()
	hasher.Write([]byte(mf.Hash))
	hasher.Write([]byte{0})
	hasher.Write([]byte(mf.Source))
	return hex.EncodeToString(hasher.Sum(nil))
}

func readCacheManifest(path string) (*cacheManifest, error) {
	//nolint:gosec // path is derived from the cache root, not user input
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var mf cacheManifest
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("parsing cache manifest %s: %w", path, err)
	}
	return &mf, nil
}

func writeCacheManifest(path, name, hash, version, source string) error {
	data, err := json.MarshalIndent(cacheManifest{Name: name, Hash: hash, Version: version, Source: source}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling cache manifest: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), cacheDirPerm); err != nil {
		return fmt.Errorf("creating cache manifest dir: %w", err)
	}
	if err := os.WriteFile(path, data, cacheFilePerm); err != nil {
		return fmt.Errorf("writing cache manifest: %w", err)
	}
	return nil
}

// validateTemplateDirectory requires dir to be a real directory rather than a
// symlink, regular file, or missing path. Pull validation and digest
// computation share this root rule and the recursive regular-file walk below.
func validateTemplateDirectory(dir string) (string, error) {
	clean := filepath.Clean(dir)
	info, err := os.Lstat(clean)
	if err != nil {
		return "", fmt.Errorf("reading template directory %s: %w", util.Sanitize(clean), err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("template path %s is a symlink; provide the real template directory", util.Sanitize(clean))
	}
	if !info.IsDir() {
		return "", fmt.Errorf("template path %s is not a directory", util.Sanitize(clean))
	}
	return clean, nil
}

// walkTemplateFiles recursively visits every regular file under dir with
// slash-normalized relative and full paths. Any non-directory, non-regular entry
// (symlink, device, socket, fifo) fails closed, with the same rules used by
// digest computation, cache verification, and pull-time template validation.
func walkTemplateFiles(dir string, visit func(rel, fullPath string) error) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing to hash non-regular entry %s (mode %s)", path, d.Type())
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		return visit(filepath.ToSlash(rel), path)
	})
}

// HashTemplateTree computes the deterministic SHA-256 digest over regular files
// under dir using the same framing and acceptance rules as registry cache
// verification and pull validation. Registry publishers can run it on a trusted
// template directory to obtain the value supplied out of band to
// `scbake template pull --sha256`. The input must be a real directory (not a
// symlink or regular file) containing at least one regular file at any depth.
func HashTemplateTree(dir string) (string, error) {
	clean, err := validateTemplateDirectory(dir)
	if err != nil {
		return "", err
	}
	hash, err := hashTree(clean)
	if err != nil {
		return "", err
	}
	if !treeHasRegularFile(clean) {
		return "", fmt.Errorf("template directory %s contains no regular files; a pin requires a non-empty template tree", util.Sanitize(clean))
	}
	return hash, nil
}

// hashTree computes a deterministic SHA-256 over the regular files under dir.
// Relative paths are slash-normalized and sorted, and each file contributes a
// length-framed record (the byte length and bytes of the relative path, then the
// byte length and bytes of the contents) so the encoding is unambiguous.
//
// Any entry that is neither a regular file nor a directory (a symlink, device,
// socket, or fifo) makes hashTree fail. This keeps verification fail-closed:
// SafeReadFile follows symlinks, so skipping one would let an attacker add a
// symlink after the manifest was written without changing the hash.
func hashTree(dir string) (string, error) {
	var rels []string
	walkErr := walkTemplateFiles(dir, func(rel, _ string) error {
		rels = append(rels, rel)
		return nil
	})
	if walkErr != nil {
		return "", walkErr
	}
	sort.Strings(rels)

	hasher := sha256.New()
	var lenBuf [8]byte
	for _, rel := range rels {
		//nolint:gosec // path is within dir
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(rel)))
		hasher.Write(lenBuf[:])
		hasher.Write([]byte(rel))
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(data)))
		hasher.Write(lenBuf[:])
		hasher.Write(data)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func doDownload(downloadURL, token, name string) (*http.Response, error) {
	return doDownloadContext(context.Background(), downloadURL, token, name)
}

// newDownloadRequest builds the authenticated request without sending it. It is
// shared by the real download and PlanPull so URL validation agrees.
func newDownloadRequest(ctx context.Context, downloadURL, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		redactURLError(err)
		return nil, fmt.Errorf("creating request for %s: %w", RedactURL(downloadURL), err)
	}

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

func doDownloadContext(ctx context.Context, downloadURL, token, name string) (*http.Response, error) {
	// The caller owns ctx and must keep it alive until resp.Body is read. The
	// client timeout below bounds the whole exchange in addition to whatever
	// cancellation the caller supplies.
	req, err := newDownloadRequest(ctx, downloadURL, token)
	if err != nil {
		return nil, err
	}

	// Bound the whole request (connect, redirects, and body read) with the
	// client timeout.
	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Do(req)
	if err != nil {
		redactURLError(err)
		return nil, fmt.Errorf("downloading from %q: %w", RedactURL(downloadURL), err)
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("downloading %q: %s", name, resp.Status)
	}

	return resp, nil
}

// redactURLError rewrites the URL carried by a *url.Error to its redacted form
// so credentials cannot leak through a wrapped request or parse error. url.Error
// renders its URL with %q, so replacing the raw string literally would miss
// escaped control characters; mutating the parsed URL is exact.
func redactURLError(err error) {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = RedactURL(urlErr.URL)
	}
}

func extractToCache(body io.Reader, cacheDir, destDir, subdirectory string) error {
	tmpDir, sourceDir, err := stageArchiveFromBody(body, cacheDir, destDir, subdirectory)
	if err != nil {
		return err
	}
	return swapIntoCache(cacheDir, destDir, tmpDir, sourceDir)
}

// stageArchiveFromBody stages and validates an extracted archive without
// touching the live cache directory. The caller owns cleanup of tmpDir and
// must call swapIntoCache only after any verification policy succeeds.
func stageArchiveFromBody(body io.Reader, cacheDir, destDir, subdirectory string) (tmpDir, sourceDir string, err error) {
	if err := validateSubdirectory(subdirectory); err != nil {
		return "", "", err
	}
	// Fail closed before any RemoveAll/Rename: destDir must be strictly inside
	// the cache root.
	if err := ensureStrictlyWithin(cacheDir, destDir); err != nil {
		return "", "", err
	}
	// Stage in an unpredictably named sibling so an existing path is never
	// reused.
	tmpDir, err = createStagingDir(cacheDir, destDir)
	if err != nil {
		return "", "", err
	}
	sourceDir, err = stageArchive(body, cacheDir, tmpDir, subdirectory)
	if err != nil {
		return "", "", err
	}
	return tmpDir, sourceDir, nil
}

// createStagingDir creates an unpredictably named staging directory as a sibling
// of destDir. The old fixed "<destDir>.tmp" name was predictable, so another
// process could occupy it first; os.MkdirTemp creates a fresh directory under a
// random name. Its 0700 mode is kept (the cache is per-user, and chmod would
// widen the window for a swapped symlink), and containment is re-checked before
// anything is staged.
func createStagingDir(cacheDir, destDir string) (string, error) {
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, cacheDirPerm); err != nil {
		return "", fmt.Errorf("creating staging parent: %w", err)
	}
	// Re-check after creating the parent: a symlinked <cache>/<registry> must
	// not let the staging directory escape the cache root.
	if err := ensureStrictlyWithin(cacheDir, destDir); err != nil {
		return "", err
	}
	tmpDir, err := os.MkdirTemp(parent, stagingDirPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("creating staging dir: %w", err)
	}
	return tmpDir, nil
}

// stageArchive extracts the archive into the staging directory and validates the
// staged tree, returning the directory to promote. The existing cache is not
// touched, so a malformed archive cannot destroy a previously valid cache.
func stageArchive(body io.Reader, cacheDir, tmpDir, subdirectory string) (string, error) {
	limited := io.LimitReader(body, maxArchiveBytes)
	if err := extractTarGz(limited, tmpDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return "", fmt.Errorf("extracting archive: %w", err)
	}

	sourceDir := promoteSubdirectory(tmpDir, subdirectory)

	// The promoted source must stay within the temp dir; a value that escaped
	// (for example via "..") would otherwise be renamed into the cache.
	if err := ensureWithin(tmpDir, sourceDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return "", err
	}

	// Validate the staged tree before touching the existing cache so an empty
	// or malformed archive cannot destroy a previously valid cache.
	if err := validateTemplateCache(sourceDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return "", err
	}
	return sourceDir, nil
}

// swapIntoCache replaces the existing cache with the staged source directory.
// It runs only after extraction and validation have fully succeeded, so a
// failure before this point leaves any previous cache (and its manifest)
// untouched.
//
// The body read in stageArchive can block for as long as the download takes, so
// the containment checks performed at the top of extractToCache can be stale by
// the time the cache is swapped. In particular, a concurrent attacker can
// replace <cache>/<registry> with a symlink pointing outside the cache after
// those checks pass; the destructive operations below would then follow it.
// Re-check containment immediately before each one so a path that now escapes
// is refused (fail closed) rather than acted on. This narrows the race to the
// instant between the check and the syscall.
func swapIntoCache(cacheDir, destDir, tmpDir, sourceDir string) error {
	if err := os.MkdirAll(filepath.Dir(destDir), cacheDirPerm); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return fmt.Errorf("creating parent dir: %w", err)
	}

	if err := removeAllContained(cacheDir, destDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return fmt.Errorf("removing stale cache: %w", err)
	}
	if err := ensureWithin(tmpDir, sourceDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return err
	}
	if err := ensureStrictlyWithin(cacheDir, destDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return err
	}
	if err := os.Rename(sourceDir, destDir); err != nil {
		_ = removeAllContained(cacheDir, tmpDir)
		return fmt.Errorf("moving to cache: %w", err)
	}

	if sourceDir != tmpDir {
		_ = removeAllContained(cacheDir, tmpDir)
	}

	return nil
}

// removeAllContained re-checks that target is strictly inside base, then removes
// it. The containment check is performed immediately before the removal so a
// directory that a concurrent actor swapped for an escaping symlink after an
// earlier check is refused (fail closed) instead of being followed and deleted
// outside base. The remaining window is the instant between the check and the
// syscall.
func removeAllContained(base, target string) error {
	if err := ensureStrictlyWithin(base, target); err != nil {
		return err
	}
	return os.RemoveAll(target) // #nosec G703 -- cache entry derived from validated cache root and name
}

// removeContained is removeAllContained for a single file.
func removeContained(base, target string) error {
	if err := ensureStrictlyWithin(base, target); err != nil {
		return err
	}
	return os.Remove(target) // #nosec G703 -- cache entry derived from validated cache root and name
}

func promoteSubdirectory(tmpDir, subdirectory string) string {
	if subdirectory == "" {
		return tmpDir
	}
	subDir := filepath.Join(tmpDir, subdirectory)
	// Never promote a directory that escaped the temp dir; fall back to the
	// whole archive instead.
	if ensureWithin(tmpDir, subDir) != nil {
		return tmpDir
	}
	if info, err := os.Stat(subDir); err == nil && info.IsDir() {
		return subDir
	}
	return tmpDir
}

// ensureStrictlyWithin returns an error unless target is strictly inside base
// after resolving symlinks. It is used before destructive operations so that a
// bad name, or a symlinked directory inside the cache, can never reach outside
// the template cache.
func ensureStrictlyWithin(base, target string) error {
	return ensureContained(base, target, false)
}

// ensureWithin returns an error unless target is base itself or strictly inside
// base after resolving symlinks. It is used to confirm a promoted subdirectory
// did not escape its temp dir (the whole-archive case returns base unchanged).
func ensureWithin(base, target string) error {
	return ensureContained(base, target, true)
}

// ensureLexicallyWithin returns an error unless target is lexically strictly
// inside base. Unlike ensureStrictlyWithin it does not resolve any path
// component, so a symlink at target is treated as the path itself: callers that
// rename or unlink a cache entry need to move the link, not refuse it because
// it points outside the cache. Both paths are made absolute and cleaned first.
func ensureLexicallyWithin(base, target string) error {
	absBase, err := filepath.Abs(base)
	if err != nil {
		return fmt.Errorf("resolving base path %q: %w", base, err)
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("resolving path %q: %w", target, err)
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return fmt.Errorf("resolving %q relative to %q: %w", target, base, err)
	}
	if filepath.IsAbs(rel) || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("refusing to use path %q outside %q", target, base)
	}
	return nil
}

// ensureContained resolves symlinks in base and target and reports whether the
// resolved target stays inside the resolved base. allowEqual permits the two to
// resolve to the same path (the whole-archive promotion case); otherwise the
// target must be strictly inside base. Every failure mode is treated as an
// error (fail closed) so a path that cannot be resolved is never trusted.
func ensureContained(base, target string, allowEqual bool) error {
	resolvedBase, err := resolveExistingPrefix(base)
	if err != nil {
		return fmt.Errorf("resolving base path %q: %w", base, err)
	}
	resolvedTarget, err := resolveExistingPrefix(target)
	if err != nil {
		return fmt.Errorf("resolving path %q: %w", target, err)
	}
	rel, err := filepath.Rel(resolvedBase, resolvedTarget)
	if err != nil {
		return fmt.Errorf("resolving %q relative to %q: %w", target, base, err)
	}
	if filepath.IsAbs(rel) || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		(!allowEqual && rel == ".") {
		return fmt.Errorf("refusing to use path %q outside %q", target, base)
	}
	return nil
}

// resolveExistingPrefix returns target with every symlink in its longest
// existing prefix resolved. The non-existent tail (which cannot contain a
// symlink yet) is appended lexically to the resolved prefix. It fails closed:
// if no prefix can be resolved, or a component is not a directory, it returns
// an error instead of a path that might escape containment.
func resolveExistingPrefix(target string) (string, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	remainder := ""
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if remainder == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, remainder), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			// Walked up to the filesystem root without resolving anything.
			return "", err
		}
		remainder = filepath.Join(filepath.Base(cur), remainder)
		cur = parent
	}
}

// validateTemplateCache checks that a template directory is a real directory
// containing at least one regular file at any depth and no non-regular entries.
// It shares the same walk acceptance rules as HashTemplateTree and cache
// verification, so a digest computed for a nested template layout is accepted
// by pull.
func validateTemplateCache(dir string) error {
	clean, err := validateTemplateDirectory(dir)
	if err != nil {
		return fmt.Errorf("reading template cache: %w", err)
	}
	found := false
	if err := walkTemplateFiles(clean, func(_, _ string) error {
		found = true
		return nil
	}); err != nil {
		return fmt.Errorf("reading template cache: %w", err)
	}
	if !found {
		return errors.New("template archive is empty or has no files")
	}
	return nil
}

func extractTarGz(r io.Reader, destDir string) error {
	return fileutil.ExtractTarGz(r, destDir, maxArchiveBytes)
}
