// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

// Package provenance parses, validates, and formats the template source
// strings recorded in scbake.toml.
//
// A source is one of:
//
//	builtin@<version>
//	override:<sha256>
//	registry:<name>@<version>[#<cache-identity>]
//
// Multiple contributing sources for one template entry are joined with ";".
// The builtin version is the scbake build version that supplied the embedded
// template. The override hash is the SHA-256 of the override directory path
// relative to the manifest root when the two share a volume, so clone and host
// moves that preserve the layout keep the same identity. Registry provenance
// records the configured version and the verified cache identity (tree hash
// plus download source key); an unversioned registry uses an empty version
// segment with the cache identity, keeping it distinct from a literal version
// named "latest".
package provenance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/util"
	"sort"
	"strings"
	"unicode/utf8"
)

// Prefixes separating the three template source tiers.
const (
	BuiltinPrefix  = "builtin@"
	OverridePrefix = "override:"
	RegistryPrefix = "registry:"

	// sourceSeparator joins multiple contributing source descriptors.
	sourceSeparator = ";"
)

// Kind identifies the tier a template source came from.
type Kind string

// Supported template source tiers.
const (
	KindBuiltin  Kind = "builtin"
	KindOverride Kind = "override"
	KindRegistry Kind = "registry"
)

// ErrEmpty is returned when a template source string is empty.
var ErrEmpty = errors.New("template source is empty")

// Source is a parsed template provenance record.
type Source struct {
	Kind     Kind
	Version  string // builtin or registry version
	Registry string // registry name
	Hash     string // override directory hash
	Identity string // verified registry cache identity
}

// String renders the canonical manifest representation of s.
func (s Source) String() string {
	switch s.Kind {
	case KindBuiltin:
		return BuiltinPrefix + encodeComponent(s.Version)
	case KindOverride:
		return OverridePrefix + s.Hash
	case KindRegistry:
		result := RegistryPrefix + encodeComponent(s.Registry) + "@" + encodeComponent(s.Version)
		if s.Identity != "" {
			result += "#" + s.Identity
		}
		return result
	default:
		return ""
	}
}

// FormatAll renders multiple contributing sources as one canonical, sorted,
// deduplicated manifest value.
func FormatAll(sources []Source) string {
	seen := make(map[string]struct{}, len(sources))
	rendered := make([]string, 0, len(sources))
	for _, source := range sources {
		text := source.String()
		if text == "" {
			continue
		}
		if _, ok := seen[text]; ok {
			continue
		}
		seen[text] = struct{}{}
		rendered = append(rendered, text)
	}
	sort.Strings(rendered)
	return strings.Join(rendered, sourceSeparator)
}

// Builtin constructs a builtin provenance source for version.
func Builtin(version string) (Source, error) {
	if version == "" {
		return Source{}, errors.New("invalid builtin template version: version must not be empty")
	}
	if err := templateregistry.ValidateVersion(version); err != nil {
		return Source{}, fmt.Errorf("invalid builtin template version %q: %w", util.Sanitize(version), err)
	}
	return Source{Kind: KindBuiltin, Version: version}, nil
}

// Override constructs an override provenance source for hash.
func Override(hash string) (Source, error) {
	if err := validateHash(hash); err != nil {
		return Source{}, fmt.Errorf("invalid override template hash %q: %w", util.Sanitize(hash), err)
	}
	return Source{Kind: KindOverride, Hash: hash}, nil
}

// RegistryWithIdentity constructs a registry provenance source pinned to the
// configured version (empty for an unversioned registry) and verified cache
// identity. At least one of version or identity must be non-empty.
func RegistryWithIdentity(name, version, identity string) (Source, error) {
	if err := validateRegistryName(name); err != nil {
		return Source{}, fmt.Errorf("invalid registry template name %q: %w", util.Sanitize(name), err)
	}
	if err := templateregistry.ValidateVersion(version); err != nil {
		return Source{}, fmt.Errorf("invalid registry template version %q: %w", util.Sanitize(version), err)
	}
	if identity == "" && version == "" {
		return Source{}, errors.New("registry template source requires a version or cache identity")
	}
	if identity != "" {
		if err := validateHash(identity); err != nil {
			return Source{}, fmt.Errorf("invalid registry cache identity %q: %w", util.Sanitize(identity), err)
		}
	}
	return Source{Kind: KindRegistry, Registry: name, Version: version, Identity: identity}, nil
}

// validateRegistryName keeps the filesystem path-segment contract from
// templateregistry.ValidateName and additionally rejects terminal control and
// format characters (the same classes escaped by util.Sanitize). Project-name
// validation keeps the path-only name contract; provenance names must also be
// safe to record and display as manifest source values.
func validateRegistryName(name string) error {
	if err := templateregistry.ValidateName(name); err != nil {
		return err
	}
	if util.Sanitize(name) != name {
		return errors.New("name must not contain control or format characters")
	}
	return nil
}

// OverrideHash returns the stable SHA-256 identity of an override directory
// using its canonical absolute path.
func OverrideHash(dir string) (string, error) {
	return OverrideHashForRoot("", dir)
}

// OverrideHashForRoot returns the SHA-256 identity of an override directory
// relative to root when they share a filesystem volume, falling back to the
// canonical absolute path for cross-volume overrides. Relative identities stay
// stable across clones and hosts that preserve the override layout; casing is
// preserved, so case-only path differences are distinct identities.
func OverrideHashForRoot(root, dir string) (string, error) {
	if dir == "" {
		return "", errors.New("override directory is empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving override directory: %w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(abs); resolveErr == nil {
		abs = resolved
	}
	abs = filepath.Clean(abs)
	identityPath := abs
	if root != "" {
		if rootAbs, rootErr := filepath.Abs(root); rootErr == nil {
			if rootResolved, resolveErr := filepath.EvalSymlinks(rootAbs); resolveErr == nil {
				rootAbs = rootResolved
			}
			if rel, relErr := filepath.Rel(filepath.Clean(rootAbs), abs); relErr == nil {
				identityPath = "rel:" + filepath.ToSlash(rel)
			}
		}
	}
	sum := sha256.Sum256([]byte(identityPath))
	return hex.EncodeToString(sum[:]), nil
}

// Parse decodes and validates a single non-empty template source descriptor.
func Parse(raw string) (Source, error) {
	if raw == "" {
		return Source{}, ErrEmpty
	}
	if strings.Contains(raw, sourceSeparator) {
		return Source{}, fmt.Errorf("expected a single template source, got %q", util.Sanitize(raw))
	}
	switch {
	case strings.HasPrefix(raw, BuiltinPrefix):
		return parseBuiltin(strings.TrimPrefix(raw, BuiltinPrefix))
	case strings.HasPrefix(raw, OverridePrefix):
		hash := strings.TrimPrefix(raw, OverridePrefix)
		return Override(hash)
	case strings.HasPrefix(raw, RegistryPrefix):
		return parseRegistry(strings.TrimPrefix(raw, RegistryPrefix))
	default:
		return Source{}, fmt.Errorf("unknown template source %q", util.Sanitize(raw))
	}
}

// ParseAll decodes and validates one or more contributing sources.
func ParseAll(raw string) ([]Source, error) {
	if raw == "" {
		return nil, ErrEmpty
	}
	parts := strings.Split(raw, sourceSeparator)
	sources := make([]Source, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("malformed composite template source %q", util.Sanitize(raw))
		}
		source, err := Parse(part)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, nil
}

func parseBuiltin(encoded string) (Source, error) {
	version, err := decodeComponent(encoded)
	if err != nil {
		return Source{}, fmt.Errorf("invalid builtin template version %q: %w", util.Sanitize(encoded), err)
	}
	return Builtin(version)
}

// parseRegistry decodes the "<name>@<version>[#<identity>]" part of a registry
// source.
func parseRegistry(rest string) (Source, error) {
	encodedName, encodedRest, ok := strings.Cut(rest, "@")
	if !ok || encodedName == "" {
		return Source{}, fmt.Errorf("malformed registry template source %q: expected <name>@<version>", util.Sanitize(rest))
	}
	encodedVersion, encodedIdentity, hasIdentity := strings.Cut(encodedRest, "#")
	if strings.Contains(encodedIdentity, "#") {
		return Source{}, fmt.Errorf("malformed registry template source %q: multiple '#' separators", util.Sanitize(rest))
	}
	name, err := decodeComponent(encodedName)
	if err != nil {
		return Source{}, fmt.Errorf("malformed registry template name %q: %w", util.Sanitize(encodedName), err)
	}
	version, err := decodeComponent(encodedVersion)
	if err != nil {
		return Source{}, fmt.Errorf("malformed registry template version %q: %w", util.Sanitize(encodedVersion), err)
	}
	if hasIdentity && encodedIdentity == "" {
		return Source{}, fmt.Errorf("malformed registry template source %q: empty cache identity", util.Sanitize(rest))
	}
	return RegistryWithIdentity(name, version, encodedIdentity)
}

// Validate reports whether raw is either a legacy empty source or a valid,
// canonical template source value. Composites must be sorted, deduplicated,
// and use the canonical percent-encoding produced by FormatAll.
func Validate(raw string) error {
	if raw == "" {
		return nil
	}
	sources, err := ParseAll(raw)
	if err != nil {
		return err
	}
	if canonical := FormatAll(sources); canonical != raw {
		return fmt.Errorf("non-canonical template source %q: expected %q",
			util.Sanitize(raw), util.Sanitize(canonical))
	}
	return nil
}

func validateHash(hash string) error {
	if len(hash) != hex.EncodedLen(sha256.Size) {
		return fmt.Errorf("must be %d lowercase hex characters", hex.EncodedLen(sha256.Size))
	}
	for i := 0; i < len(hash); i++ {
		if (hash[i] < '0' || hash[i] > '9') && (hash[i] < 'a' || hash[i] > 'f') {
			return errors.New("must be lowercase hexadecimal")
		}
	}
	return nil
}

func isSafeComponentByte(b byte) bool {
	if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
		return true
	}
	switch b {
	case '.', '_', '-', '~', '+', '/', ':':
		return true
	default:
		return false
	}
}

func encodeComponent(value string) string {
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		b := value[i]
		if isSafeComponentByte(b) {
			builder.WriteByte(b)
			continue
		}
		fmt.Fprintf(&builder, "%%%02X", b)
	}
	return builder.String()
}

func decodeComponent(encoded string) (string, error) {
	var builder strings.Builder
	for i := 0; i < len(encoded); i++ {
		if encoded[i] != '%' {
			if !isSafeComponentByte(encoded[i]) {
				return "", fmt.Errorf("unescaped character %q", encoded[i])
			}
			builder.WriteByte(encoded[i])
			continue
		}
		if i+2 >= len(encoded) {
			return "", errors.New("truncated percent escape")
		}
		value, err := decodeHexByte(encoded[i+1 : i+3])
		if err != nil {
			return "", err
		}
		builder.WriteByte(value)
		i += 2
	}
	decoded := builder.String()
	if !utf8.ValidString(decoded) {
		return "", errors.New("value is not valid UTF-8")
	}
	return decoded, nil
}

func decodeHexByte(pair string) (byte, error) {
	high, ok := hexNibble(pair[0])
	if !ok {
		return 0, errors.New("invalid percent escape")
	}
	low, ok := hexNibble(pair[1])
	if !ok {
		return 0, errors.New("invalid percent escape")
	}
	return high<<4 | low, nil
}

func hexNibble(c byte) (byte, bool) {
	const hexLetterOffset = 10
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + hexLetterOffset, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + hexLetterOffset, true
	default:
		return 0, false
	}
}
