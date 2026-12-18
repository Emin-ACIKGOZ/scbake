// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"os"
	"scbake/internal/types"
	"scbake/pkg/templates"
	"sort"
	"strings"
)

// templateConflict describes a selected tooling template that does not support
// any known language of the target project.
type templateConflict struct {
	name      string
	supported []string
	languages []string
}

// CheckTemplateCompatibility validates selected tooling templates against the
// target project's known languages. Templates with no language restriction,
// custom handlers without compatibility metadata, and targets with no known
// project language are allowed. A template is incompatible only when none of
// the target's languages are supported. With force set, each incompatibility is
// warned on stderr and allowed to continue; otherwise an error names every
// conflict and suggests --force.
func CheckTemplateCompatibility(with []string, languages []string, force bool) error {
	languages = normalizeLanguages(languages)
	if len(languages) == 0 {
		return nil
	}
	conflicts, err := findTemplateConflicts(with, languages)
	if err != nil {
		return err
	}
	if len(conflicts) == 0 {
		return nil
	}

	messages := make([]string, 0, len(conflicts))
	for _, conflict := range conflicts {
		messages = append(messages, conflict.String())
	}
	if force {
		for _, message := range messages {
			fmt.Fprintf(os.Stderr, "⚠️  Warning: %s; continuing because --force is set\n", message)
		}
		return nil
	}
	if len(messages) == 1 {
		return fmt.Errorf("%s; use --force to apply anyway", messages[0])
	}
	return fmt.Errorf("incompatible template selection:\n  %s\nuse --force to apply anyway",
		strings.Join(messages, "\n  "))
}

// preflightApplySelection rejects unknown selections and incompatible
// language-specific templates before creating transaction state or planning
// tasks. `new` performs the same compatibility check before creating the
// project directory; `update` only reconciles recorded templates and remains
// viable after a forced apply.
func preflightApplySelection(rc RunContext, m *types.Manifest, projectPath string) error {
	if rc.Update || rc.NewProject {
		return nil
	}
	if err := validateApplySelection(rc); err != nil {
		return err
	}
	return CheckTemplateCompatibility(rc.WithFlag, targetProjectLanguages(rc, m, projectPath), rc.Force)
}

// findTemplateConflicts checks each selected template against the target
// languages. Unknown template names are returned as an error so selection
// errors are not masked by compatibility findings.
func findTemplateConflicts(with []string, languages []string) ([]templateConflict, error) {
	seen := make(map[string]struct{}, len(with))
	conflicts := make([]templateConflict, 0)
	for _, name := range with {
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}

		supported := false
		for _, language := range languages {
			ok, err := templates.SupportsLanguage(name, language)
			if err != nil {
				return nil, err
			}
			if ok {
				supported = true
				break
			}
		}
		if supported {
			continue
		}

		meta, err := templates.GetMetadata(name)
		if err != nil {
			return nil, err
		}
		conflicts = append(conflicts, templateConflict{
			name:      name,
			supported: meta.SupportedLanguages,
			languages: languages,
		})
	}
	return conflicts, nil
}

// String renders a conflict with the supported and target language sets.
func (c templateConflict) String() string {
	supported := "unknown"
	if len(c.supported) > 0 {
		supported = strings.Join(c.supported, ", ")
	}
	return fmt.Sprintf("template %q does not support target project language(s) %s (supported languages: %s)",
		c.name, strings.Join(c.languages, ", "), supported)
}

// targetProjectLanguages returns the sorted, deduplicated languages relevant to
// projectPath: an explicitly selected --lang plus manifest projects at or below
// the target path. Invalid manifest entries are skipped so the normal manifest
// validation reports them.
func targetProjectLanguages(rc RunContext, m *types.Manifest, projectPath string) []string {
	languages := make([]string, 0)
	if rc.LangFlag != "" {
		languages = append(languages, rc.LangFlag)
	}
	if m != nil {
		for _, project := range m.Projects {
			if !projectInTarget(project, projectPath) {
				continue
			}
			languages = append(languages, project.Language)
		}
	}
	return normalizeLanguages(languages)
}

// projectInTarget reports whether project belongs to targetPath. A root target
// covers every project in the manifest; a scoped target covers its own project
// and any nested projects.
func projectInTarget(project types.Project, targetPath string) bool {
	if project.Language == "" || validateProjectLanguage(project.Language) != nil {
		return false
	}
	if validateProjectPath(project.Path) != nil {
		return false
	}
	if targetPath == "." {
		return true
	}
	return project.Path == targetPath || strings.HasPrefix(project.Path, targetPath+"/")
}

// normalizeLanguages removes empty entries and sorts/deduplicates the result so
// diagnostics and compatibility decisions are deterministic.
func normalizeLanguages(languages []string) []string {
	seen := make(map[string]struct{}, len(languages))
	normalized := make([]string, 0, len(languages))
	for _, language := range languages {
		if language == "" {
			continue
		}
		if _, ok := seen[language]; ok {
			continue
		}
		seen[language] = struct{}{}
		normalized = append(normalized, language)
	}
	sort.Strings(normalized)
	return normalized
}
