package tasks

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/util"
	"scbake/internal/util/fileutil"
	"strings"
)

// Template source tiers returned by ResolveTemplateSource.
const (
	// SourceOverride is a local file from --template-dir or SCBAKE_TEMPLATE_DIR.
	SourceOverride = "template-dir"
	// SourceRegistry is a pinned, manifest-verified file from a configured
	// registry's cache.
	SourceRegistry = "registry"
	// SourceEmbedded is a compiled-in template.
	SourceEmbedded = "built-in"
)

// TemplateSource identifies the tier that supplied (or would supply) a
// template file.
type TemplateSource struct {
	// Tier is one of SourceOverride, SourceRegistry, or SourceEmbedded.
	Tier string
	// Registry is the supplying registry name when Tier is SourceRegistry.
	Registry string
	// Version is the cached registry version when Tier is SourceRegistry.
	Version string
	// Identity is the verified cache identity when Tier is SourceRegistry.
	Identity string
}

// Label returns the user-facing name of the source tier, for example
// "built-in", "template-dir", or "registry: acme".
func (s TemplateSource) Label() string {
	if s.Tier == SourceRegistry && s.Registry != "" {
		return "registry: " + s.Registry
	}
	return s.Tier
}

// ReadTemplate reads a template file using a resolution chain:
//  1. overrideDir — local filesystem overrides (--template-dir or SCBAKE_TEMPLATE_DIR)
//  2. registryCacheDir — downloaded templates from configured remote registries
//  3. efs — embedded filesystem (built-in templates)
//
// templateName identifies which registry template the file belongs to so the
// registry cache lookup is constrained to that template. Pass the empty string
// only for embedded-only templates that never use the registry cache; an empty
// name skips the registry cache lookup entirely.
//
// registries is the configured registry allowlist in precedence order. For a
// registry override to resolve, trusted pins must come from the configured
// registry config matching registryCacheDir (see ReadTemplateWithPolicies for
// explicit policy passing). Nil or empty disables the registry tier (fail
// closed); there is no "scan every directory" fallback and unpinned cache
// entries are never rendered.
//
// If overrideDir or registryCacheDir is empty, those steps are skipped.
// Permission errors on override files are propagated; missing files fall through.
func ReadTemplate(efs embed.FS, tplPath string, overrideDir, registryCacheDir, templateName string, registries []string) ([]byte, error) {
	content, _, warning, err := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName,
		templateregistry.DefaultPoliciesForCache(registryCacheDir, registries), "")
	if err == nil {
		emitBuildFileWarning(warning)
	}
	return content, err
}

// ReadTemplateWithSource is ReadTemplate plus the resolved TemplateSource. It
// emits a build-file override warning centrally when a configured registry
// override differs from the embedded default.
func ReadTemplateWithSource(efs embed.FS, tplPath string, overrideDir, registryCacheDir, templateName string, registries []string) ([]byte, TemplateSource, error) {
	content, src, warning, err := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName,
		templateregistry.DefaultPoliciesForCache(registryCacheDir, registries), "")
	if err == nil {
		emitBuildFileWarning(warning)
	}
	return content, src, err
}

// ReadTemplateWithPolicies is the pinned-policy variant of ReadTemplate. It
// resolves registry content only against trusted RegistryPolicy pins and emits
// the sanitized build-file override warning for callers using the default
// output-path inference (the template path with a trailing ".tpl" removed).
// Handlers whose rendered output path differs from the template filename, such
// as snippet.tpl writing a Makefile, must use ReadTemplateWithPoliciesOutput
// with the actual output path so build-file warnings are not missed.
func ReadTemplateWithPolicies(efs embed.FS, tplPath, overrideDir, registryCacheDir, templateName string, policies []templateregistry.RegistryPolicy) ([]byte, TemplateSource, error) {
	content, src, warning, err := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName, policies, "")
	if err == nil {
		emitBuildFileWarning(warning)
	}
	return content, src, err
}

// ReadTemplateWithPoliciesOutput is ReadTemplateWithPolicies with an explicit
// output path for build-file classification. It emits the warning centrally.
func ReadTemplateWithPoliciesOutput(efs embed.FS, tplPath, overrideDir, registryCacheDir, templateName, outputPath string, policies []templateregistry.RegistryPolicy) ([]byte, TemplateSource, error) {
	content, src, warning, err := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName, policies, outputPath)
	if err == nil {
		emitBuildFileWarning(warning)
	}
	return content, src, err
}

// ReadTemplateWithPoliciesForTask returns the build-file override warning
// without emitting it so a task can defer the warning until it actually runs
// (for example an XML insertion that update/repair may filter out).
func ReadTemplateWithPoliciesForTask(efs embed.FS, tplPath, overrideDir, registryCacheDir, templateName, outputPath string, policies []templateregistry.RegistryPolicy) ([]byte, TemplateSource, string, error) {
	return readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName, policies, outputPath)
}

// ResolveTemplateSource reports the tier that ReadTemplate would use for the
// given arguments, without changing the resolution rules. It returns the zero
// TemplateSource when no tier can supply the file (for example, a missing
// embedded path). It is used for dry-run disclosure.
func ResolveTemplateSource(efs embed.FS, tplPath string, overrideDir, registryCacheDir, templateName string, registries []string) TemplateSource {
	return ResolveTemplateSourceWithPolicies(efs, tplPath, overrideDir, registryCacheDir, templateName,
		templateregistry.DefaultPoliciesForCache(registryCacheDir, registries))
}

// ResolveTemplateSourceWithPolicies is ResolveTemplateSource using explicit
// trusted registry policies. It does not emit override warnings.
func ResolveTemplateSourceWithPolicies(efs embed.FS, tplPath, overrideDir, registryCacheDir, templateName string, policies []templateregistry.RegistryPolicy) TemplateSource {
	_, source, _, err := readTemplate(efs, tplPath, overrideDir, registryCacheDir, templateName, policies, "")
	if err != nil {
		return TemplateSource{}
	}
	return source
}

func emitBuildFileWarning(warning string) {
	if warning != "" {
		fmt.Fprint(os.Stderr, warning)
	}
}

// readTemplate implements resolution and returns the source tier plus any
// sanitized build-file override warning. outputPath overrides classifier
// inference when the caller knows the rendered file path.
func readTemplate(efs embed.FS, tplPath, overrideDir, registryCacheDir, templateName string, policies []templateregistry.RegistryPolicy, outputPath string) ([]byte, TemplateSource, string, error) {
	if overrideDir != "" {
		cleanTplPath := filepath.Clean(tplPath)
		content, err := fileutil.SafeReadFile(overrideDir, cleanTplPath)
		if err == nil {
			return content, TemplateSource{Tier: SourceOverride}, "", nil
		}

		// errors.Is unwraps the %w chain emitted by SafePath/canonicalize, so a
		// dangling symlink (reported as os.ErrNotExist) still falls through.
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, TemplateSource{}, "", err
		}
	}

	if registryCacheDir != "" {
		cachePath, registryName, version, identity := templateregistry.ResolveCacheEntryWithPoliciesAndProvenance(
			registryCacheDir, templateName, tplPath, policies)
		if cachePath != "" {
			content, err := fileutil.SafeReadFile(registryCacheDir, cachePath)
			if err == nil {
				src := TemplateSource{
					Tier:     SourceRegistry,
					Registry: registryName,
					Version:  version,
					Identity: identity,
				}
				if outputPath == "" {
					outputPath = inferredOutputPath(tplPath)
				}
				warning := RegistryBuildFileOverrideWarning(templateName, efs, tplPath, outputPath, src, content)
				return content, src, warning, nil
			}
		}
	}

	content, err := fs.ReadFile(efs, tplPath)
	if err != nil {
		return nil, TemplateSource{}, "", err
	}
	return content, TemplateSource{Tier: SourceEmbedded}, "", nil
}

func inferredOutputPath(tplPath string) string {
	slash := filepath.ToSlash(tplPath)
	return strings.TrimSuffix(slash, ".tpl")
}

// buildFileTemplatePaths lists template paths whose rendered output can drive
// builds, CI, containers, or executable tooling configuration. A registry
// override of one of these files is disclosed when its content differs from the
// embedded template.
var buildFileTemplatePaths = map[string]struct{}{
	".golangci.yml.tpl":            {},
	"Dockerfile.tpl":               {},
	"checkstyle.xml.tpl":           {},
	"devcontainer.json.tpl":        {},
	"eslint.config.js.tpl":         {},
	"main.yml.tpl":                 {},
	"MODULE.bazel.tpl":             {},
	"makefile.tpl":                 {},
	"pom_snippet.xml.tpl":          {},
	"templates/dependabot.yml.tpl": {},
}

// isBuildFileTemplate reports whether tplPath or outputPath identifies a
// build-sensitive template. Output paths are classified too so custom handlers
// and wrappers are covered without each handler maintaining its own list.
func isBuildFileTemplate(tplPath, outputPath string) bool {
	if _, ok := buildFileTemplatePaths[normalizeSlashPath(tplPath)]; ok {
		return true
	}
	if outputPath == "" {
		outputPath = inferredOutputPath(tplPath)
	}
	return isBuildFileOutput(outputPath)
}

func normalizeSlashPath(p string) string {
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}

func isBuildFileOutput(outputPath string) bool {
	if outputPath == "" {
		return false
	}
	p := strings.ToLower(normalizeSlashPath(outputPath))
	if p == "." {
		return false
	}
	return isBuildFileOutputPath(p) || isBuildFileOutputBase(path.Base(p))
}

func isBuildFileOutputPath(p string) bool {
	switch p {
	case ".circleci/config.yaml", ".circleci/config.yml",
		".github/dependabot.yaml", ".github/dependabot.yml",
		".gitlab-ci.yml", ".travis.yml", "azure-pipelines.yml",
		"bitbucket-pipelines.yml", "jenkinsfile":
		return true
	}
	if strings.HasPrefix(p, ".github/workflows/") || strings.HasPrefix(p, ".github/actions/") ||
		strings.HasPrefix(p, ".buildkite/") {
		return strings.HasSuffix(p, ".yml") || strings.HasSuffix(p, ".yaml")
	}
	return false
}

func isBuildFileOutputBase(base string) bool {
	for _, prefix := range []string{"eslint.config.", "dockerfile.", "containerfile.", "makefile."} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	if strings.HasSuffix(base, ".mk") || strings.HasSuffix(base, ".dockerfile") {
		return true
	}
	switch base {
	case ".drone.yml",
		".golangci.yaml", ".golangci.yml",
		"build", "build.bazel", "build.gradle", "build.gradle.kts",
		"build.ninja", "build.sbt", "build.xml",
		"cargo.lock", "cargo.toml",
		"checkstyle.xml", "cmakelists.txt", "containerfile",
		"devcontainer.json", "dockerfile",
		"go.mod", "go.sum", "go.work",
		"gnumakefile", "justfile",
		"makefile", "makefile.am", "makefile.in",
		"meson.build", "meson_options.txt", "module.bazel",
		"package.json", "pom.xml", "pyproject.toml",
		"settings.gradle", "settings.gradle.kts",
		"setup.cfg", "setup.py",
		"workspace", "workspace.bazel":
		return true
	default:
		return false
	}
}

// RegistryBuildFileOverrideWarning returns a terminal-safe warning when src is
// a configured registry supplying a build-file template whose bytes differ from
// the embedded default. It returns "" for local/built-in sources, non-build
// templates, or overrides that reproduce the embedded content. The returned
// line ends with a newline.
func RegistryBuildFileOverrideWarning(
	templateName string,
	efs embed.FS,
	tplPath, outputPath string,
	src TemplateSource,
	content []byte,
) string {
	if src.Tier != SourceRegistry || !isBuildFileTemplate(tplPath, outputPath) {
		return ""
	}
	embedded, err := fs.ReadFile(efs, tplPath)
	if err == nil && bytes.Equal(embedded, content) {
		return ""
	}
	difference := "with content that differs from the built-in default"
	if err != nil {
		difference = "with no built-in default to compare against"
	}
	msg := fmt.Sprintf(
		"Warning: registry %q overrides build-file template %q (%s -> %s) %s; review the generated file before building or running CI",
		src.Registry, templateName, tplPath, outputPath, difference,
	)
	return "⚠️  " + util.Sanitize(msg) + "\n"
}
