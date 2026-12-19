// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package types

// Manifest is the root structure of the scbake.toml file.
// It's the "source of truth" for the project.
type Manifest struct {
	SbakeVersion string            `toml:"scbake_version"`
	Projects     []Project         `toml:"projects"`
	Templates    []Template        `toml:"templates"`
	Metadata     map[string]string `toml:"metadata,omitempty"`
	// ManagedFiles tracks files created by scbake and their SHA-256 hashes.
	// Hashes are EOL-insensitive for NUL-free content: every run of CR bytes
	// immediately before LF is folded to one LF before hashing, so CRLF and LF
	// hash identically and EOL-only changes are not drift. NUL-free binary
	// content containing CRLF is therefore treated as text; NUL-bearing
	// content is hashed byte-exact. Keys are paths relative to the manifest
	// root (e.g. "services/api/LICENSE"), so monorepo subprojects that generate
	// the same relative filename get distinct entries instead of colliding.
	ManagedFiles map[string]string `toml:"managed_files,omitempty"`
	// AcceptedFiles records a user-accepted working-tree baseline for a
	// managed path, keyed the same way as ManagedFiles. The managed_files hash
	// stays the pristine template render so update, merge, and the committed
	// base keep using it; only the drift comparison against the working tree
	// uses the accepted hash. Accepted keys are a subset of ManagedFiles.
	AcceptedFiles map[string]string `toml:"accepted_files,omitempty"`
	// UnmanagedFiles lists root-relative paths detached from scbake. Drift
	// ignores them (they are no longer in ManagedFiles) and update/repair must
	// not replay a managed writer for them. The list is kept sorted and
	// deduplicated; an explicit apply --force is the only path that re-manages
	// a key and removes it from this list.
	UnmanagedFiles []string `toml:"unmanaged_files,omitempty"`
}

// Project represents a distinct code unit, like a Go backend or a React frontend.
type Project struct {
	Name      string   `toml:"name"`
	Path      string   `toml:"path"`
	Language  string   `toml:"language"`
	Templates []string `toml:"templates"` // List of template names applied
	// Source pins the language pack's template resolution provenance using the
	// same format as Template.Source. Omitted for legacy entries or languages
	// with no overridable templates.
	Source string `toml:"source,omitempty"`
}

// Template represents a root-level tooling template applied to the repo.
type Template struct {
	Name string `toml:"name"`
	Path string `toml:"path"`
	// Source pins the template resolution provenance that supplied its files.
	// Each descriptor is "builtin@<version>", "override:<hash>", or
	// "registry:<name>@<version>[#<cache-identity>]"; multiple contributing
	// descriptors are recorded as sorted ";"-separated composites (see
	// internal/provenance). It is omitted for legacy manifests written before
	// provenance was recorded and for handlers with no overridable template
	// files.
	Source string `toml:"source,omitempty"`
}

// DeepCopy creates a complete copy of the manifest including all nested slices.
// This ensures modifications to the copy don't affect the original.
func (m *Manifest) DeepCopy() *Manifest {
	if m == nil {
		return nil
	}

	result := &Manifest{
		SbakeVersion:   m.SbakeVersion,
		Projects:       make([]Project, len(m.Projects)),
		Templates:      make([]Template, len(m.Templates)),
		Metadata:       make(map[string]string),
		ManagedFiles:   make(map[string]string),
		AcceptedFiles:  make(map[string]string),
		UnmanagedFiles: append([]string(nil), m.UnmanagedFiles...),
	}

	// Deep copy metadata
	for k, v := range m.Metadata {
		result.Metadata[k] = v
	}

	// Deep copy managed files
	for k, v := range m.ManagedFiles {
		result.ManagedFiles[k] = v
	}

	// Deep copy accepted baselines
	for k, v := range m.AcceptedFiles {
		result.AcceptedFiles[k] = v
	}

	// Deep copy projects
	for i, p := range m.Projects {
		result.Projects[i] = Project{
			Name:      p.Name,
			Path:      p.Path,
			Language:  p.Language,
			Templates: make([]string, len(p.Templates)),
			Source:    p.Source,
		}
		result.Projects[i].Templates = append([]string{}, p.Templates...)
	}

	// Deep copy templates
	for i, t := range m.Templates {
		result.Templates[i] = Template{
			Name:   t.Name,
			Path:   t.Path,
			Source: t.Source,
		}
	}

	return result
}
