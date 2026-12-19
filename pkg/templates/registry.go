// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package templates

import (
	"embed"
	"fmt"
	"sort"
	"sync"

	"scbake/internal/types"
	"scbake/internal/util"
	cighub "scbake/pkg/templates/ci_github"
	"scbake/pkg/templates/community"
	"scbake/pkg/templates/compliance"
	"scbake/pkg/templates/devcontainer"
	"scbake/pkg/templates/editorconfig"
	"scbake/pkg/templates/git"
	golinter "scbake/pkg/templates/go_linter"
	"scbake/pkg/templates/makefile"
	mavenlinter "scbake/pkg/templates/maven_linter"
	sveltelinter "scbake/pkg/templates/svelte_linter"
)

// Handler is the interface all tooling template handlers must implement.
//
// Handlers that resolve registry-cached templates while building the plan
// should additionally implement types.RegistryPolicyHandler so core can pass
// trusted per-template SHA-256 pins and configured registry source identity.
// Handlers that only create tasks.CreateTemplateTask need not: those resolve at
// execution time, when the trusted policies are already on the task context.
// The legacy types.RegistryAwareHandler/name-only interface remains for
// compatibility but resolves only matching configured default pins and fails
// closed without pins.
type Handler interface {
	// GetTasks takes a targetPath to be context-aware, and directories for overrides/cache
	GetTasks(targetPath string, templateDir string, registryCacheDir string) ([]types.Task, error)
}

// SchemaProvider is an optional interface a Handler can implement to declare
// the input variables it expects. scbake validates the manifest metadata
// against the schema before executing any tasks.
type SchemaProvider interface {
	Handler
	// SchemaFS returns the embedded filesystem that contains the schema.
	SchemaFS() embed.FS
	// SchemaPath returns the path of schema.json within SchemaFS.
	SchemaPath() string
}

// TemplateFSProvider is an optional interface implemented by handlers that
// ship embedded template files. Core walks the embedded template files through
// the same resolution chain as execution to record manifest provenance.
type TemplateFSProvider interface {
	Handler
	// TemplateFS returns the embedded filesystem containing the handler's
	// overridable template files.
	TemplateFS() embed.FS
}

// MetadataProvider is an optional interface a Handler can implement to expose
// discovery metadata such as its description, supported languages, required
// binaries and flags, and --set keys. Handlers that do not implement it are
// listed without metadata. A metadata-only handler derives compatibility from
// SupportedLanguages; a handler implementing CompatibilityProvider uses that
// predicate instead, including when its metadata is empty.
type MetadataProvider interface {
	Handler
	// TemplateMetadata returns the template's discovery metadata.
	TemplateMetadata() types.TemplateMetadata
}

// CompatibilityProvider is an optional predicate a Handler can implement to
// declare which project languages it supports. When implemented, the predicate
// takes precedence over MetadataProvider SupportedLanguages, including when
// that metadata is empty or disagrees. Handlers implementing neither interface
// default to compatible with every language, so custom and third-party
// templates are not blocked by an unknown compatibility declaration.
type CompatibilityProvider interface {
	Handler
	// SupportsLanguage reports whether the template can be applied to a
	// project whose language is language. An empty language means unknown.
	SupportsLanguage(language string) bool
}

// Compile-time guards: every built-in template must publish discovery metadata.
var (
	_ MetadataProvider = (*makefile.Handler)(nil)
	_ MetadataProvider = (*cighub.Handler)(nil)
	_ MetadataProvider = (*editorconfig.Handler)(nil)
	_ MetadataProvider = (*golinter.Handler)(nil)
	_ MetadataProvider = (*mavenlinter.Handler)(nil)
	_ MetadataProvider = (*sveltelinter.Handler)(nil)
	_ MetadataProvider = (*community.Handler)(nil)
	_ MetadataProvider = (*compliance.Handler)(nil)
	_ MetadataProvider = (*devcontainer.Handler)(nil)
	_ MetadataProvider = (*git.Handler)(nil)
)

var (
	handlersLock sync.RWMutex
	handlers     = map[string]Handler{
		"makefile":      &makefile.Handler{},
		"ci_github":     &cighub.Handler{},
		"editorconfig":  &editorconfig.Handler{},
		"go_linter":     &golinter.Handler{},
		"maven_linter":  &mavenlinter.Handler{},
		"svelte_linter": &sveltelinter.Handler{},
		"community":     &community.Handler{},
		"compliance":    &compliance.Handler{},
		"devcontainer":  &devcontainer.Handler{},
		"git":           &git.Handler{},
	}
)

// Register allows external packages (like tests) to inject custom handlers.
// This is essential for testing failure scenarios.
func Register(name string, h Handler) {
	handlersLock.Lock()
	defer handlersLock.Unlock()
	handlers[name] = h
}

// GetHandler returns the correct template handler for the given string.
func GetHandler(tmplName string) (Handler, error) {
	handlersLock.RLock()
	defer handlersLock.RUnlock()
	handler, ok := handlers[tmplName]
	if !ok {
		return nil, fmt.Errorf("unknown template: %s", util.Sanitize(tmplName))
	}
	return handler, nil
}

// GetSchema looks up the handler by name and, if it implements SchemaProvider,
// reads and parses its embedded schema.json. Returns nil, nil when the handler
// does not provide a schema (validation is skipped).
func GetSchema(tmplName string) (*embed.FS, string, error) {
	handlersLock.RLock()
	defer handlersLock.RUnlock()

	h, ok := handlers[tmplName]
	if !ok {
		return nil, "", fmt.Errorf("unknown template: %s", util.Sanitize(tmplName))
	}

	sp, ok := h.(SchemaProvider)
	if !ok {
		return nil, "", nil
	}

	fs := sp.SchemaFS()
	path := sp.SchemaPath()
	return &fs, path, nil
}

// GetMetadata returns the descriptive metadata for tmplName. A handler that
// does not implement MetadataProvider yields zero metadata so custom templates
// remain visible without requiring the optional interface.
func GetMetadata(tmplName string) (types.TemplateMetadata, error) {
	handlersLock.RLock()
	defer handlersLock.RUnlock()

	h, ok := handlers[tmplName]
	if !ok {
		return types.TemplateMetadata{}, fmt.Errorf("unknown template: %s", util.Sanitize(tmplName))
	}
	if mp, ok := h.(MetadataProvider); ok {
		return mp.TemplateMetadata(), nil
	}
	return types.TemplateMetadata{}, nil
}

// SupportsLanguage reports whether tmplName can run in a project whose language
// is language. A handler implementing CompatibilityProvider uses that predicate
// first. Otherwise a MetadataProvider derives compatibility from its
// SupportedLanguages; handlers implementing neither interface, metadata-only
// handlers without SupportedLanguages, and an empty language are treated as
// compatible (unknown compatibility is allowed).
func SupportsLanguage(tmplName, language string) (bool, error) {
	handlersLock.RLock()
	defer handlersLock.RUnlock()

	h, ok := handlers[tmplName]
	if !ok {
		return false, fmt.Errorf("unknown template: %s", util.Sanitize(tmplName))
	}
	if cp, ok := h.(CompatibilityProvider); ok {
		return cp.SupportsLanguage(language), nil
	}
	if mp, ok := h.(MetadataProvider); ok {
		return mp.TemplateMetadata().SupportsLanguage(language), nil
	}
	return true, nil
}

// HasCompatibilityPredicate reports whether tmplName implements the optional
// CompatibilityProvider predicate. When true, that predicate is authoritative
// for compatibility and may disagree with TemplateMetadata; when false,
// compatibility is derived from metadata SupportedLanguages.
func HasCompatibilityPredicate(tmplName string) (bool, error) {
	handlersLock.RLock()
	defer handlersLock.RUnlock()

	h, ok := handlers[tmplName]
	if !ok {
		return false, fmt.Errorf("unknown template: %s", util.Sanitize(tmplName))
	}
	_, ok = h.(CompatibilityProvider)
	return ok, nil
}

// ListTemplates returns the sorted names of all supported templates.
func ListTemplates() []string {
	handlersLock.RLock()
	defer handlersLock.RUnlock()
	keys := make([]string, 0, len(handlers))
	for k := range handlers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
