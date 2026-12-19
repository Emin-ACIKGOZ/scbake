// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package tasks

import (
	"embed"
	"fmt"
	"io/fs"
	"scbake/internal/provenance"
	"scbake/internal/templateregistry"
	"scbake/internal/version"
	"sort"
	"strings"
)

// ResolveTemplateProvenance walks the embedded template files in efs and
// resolves each through the override, registry, and built-in chain. It returns
// the manifest source string pinning every contributing tier: a single
// builtin@<version>, override:<hash>, or registry:<name>@<version>#<identity>
// descriptor when all files resolve from one tier, or a ";"-separated composite
// when more than one tier contributes. The override hash is relative to
// rootPath when possible for portability. An embedded filesystem with no .tpl
// files returns the empty source because the handler has nothing overridable.
func ResolveTemplateProvenance(
	efs embed.FS,
	templateName, overrideDir, registryCacheDir string,
	registries []string,
	rootPath string,
) (string, error) {
	return ResolveTemplateProvenanceWithPolicies(
		efs, templateName, overrideDir, registryCacheDir,
		templateregistry.DefaultPoliciesForCache(registryCacheDir, registries), rootPath)
}

// ResolveTemplateProvenanceWithPolicies is ResolveTemplateProvenance using
// explicit trusted registry policies (including per-template digest pins and
// configured source identity). Registry provenance is resolved only against
// these trusted policies.
func ResolveTemplateProvenanceWithPolicies(
	efs embed.FS,
	templateName, overrideDir, registryCacheDir string,
	policies []templateregistry.RegistryPolicy,
	rootPath string,
) (string, error) {
	paths, err := embeddedTemplatePaths(efs)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}

	var sources sourceAccumulator
	for _, tplPath := range paths {
		_, src, _, readErr := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName, policies, "")
		if readErr != nil {
			return "", fmt.Errorf("resolving template %s: %w", tplPath, readErr)
		}
		if err := sources.add(templateName, src); err != nil {
			return "", err
		}
	}
	return sources.result(templateName, overrideDir, rootPath)
}

// sourceAccumulator collects every contributing source descriptor so mixed
// tiers (for example an override file plus a registry-supplied sibling file)
// are all pinned in the manifest entry.
type sourceAccumulator struct {
	sources      []provenance.Source
	usedOverride bool
}

func (a *sourceAccumulator) add(templateName string, src TemplateSource) error {
	switch src.Tier {
	case SourceOverride:
		a.usedOverride = true
	case SourceRegistry:
		source, err := provenance.RegistryWithIdentity(src.Registry, src.Version, src.Identity)
		if err != nil {
			return fmt.Errorf("resolving registry provenance for template %q: %w", templateName, err)
		}
		a.sources = append(a.sources, source)
	case SourceEmbedded:
		source, err := provenance.Builtin(version.Version)
		if err != nil {
			return fmt.Errorf("resolving built-in provenance for template %q: %w", templateName, err)
		}
		a.sources = append(a.sources, source)
	default:
		return fmt.Errorf("template %q has unknown source tier %q", templateName, src.Tier)
	}
	return nil
}

func (a *sourceAccumulator) result(templateName, overrideDir, rootPath string) (string, error) {
	if a.usedOverride {
		hash, err := provenance.OverrideHashForRoot(rootPath, overrideDir)
		if err != nil {
			return "", fmt.Errorf("resolving override provenance for template %q: %w", templateName, err)
		}
		override, err := provenance.Override(hash)
		if err != nil {
			return "", err
		}
		a.sources = append(a.sources, override)
	}
	return provenance.FormatAll(a.sources), nil
}

// embeddedTemplatePaths returns the sorted relative paths of .tpl files in efs.
func embeddedTemplatePaths(efs embed.FS) ([]string, error) {
	var paths []string
	err := fs.WalkDir(efs, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".tpl") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking embedded templates: %w", err)
	}
	sort.Strings(paths)
	return paths, nil
}
