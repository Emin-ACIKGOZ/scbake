// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"os"
	"scbake/internal/filesystem/transaction"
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

// preflightApplySelection reports an interrupted transaction before rejecting
// unknown selections or incompatible language-specific templates, before
// creating transaction state or planning tasks. `new` performs the same
// compatibility check before creating the project directory; `update` checks
// the pending transaction while resolving its recorded selection and only
// reconciles recorded templates so a previously forced template remains
// updatable.
func preflightApplySelection(rc RunContext, m *types.Manifest, rootPath, projectPath string) error {
	if !rc.Update {
		if err := transaction.CheckPending(rootPath); err != nil {
			return err
		}
	}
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
		predicate, err := templates.HasCompatibilityPredicate(name)
		if err != nil {
			return nil, err
		}
		supportedLanguages := meta.SupportedLanguages
		if predicate {
			// The handler predicate is authoritative and may disagree with its
			// discovery metadata, so metadata must not be rendered as the
			// reason for rejection.
			supportedLanguages = nil
		}
		conflicts = append(conflicts, templateConflict{
			name:      name,
			supported: supportedLanguages,
			languages: languages,
		})
	}
	return conflicts, nil
}

// String renders a conflict with the target language set and, when language
// metadata is authoritative, the metadata's supported languages.
func (c templateConflict) String() string {
	languages := strings.Join(c.languages, ", ")
	if len(c.supported) == 0 {
		return fmt.Sprintf("template %q does not support target project language(s) %s",
			c.name, languages)
	}
	return fmt.Sprintf("template %q does not support target project language(s) %s (supported languages: %s)",
		c.name, languages, strings.Join(c.supported, ", "))
}

// targetProjectLanguages returns the sorted, deduplicated languages relevant to
// projectPath: an explicitly selected --lang plus manifest projects at or below
// the target path. When no manifest project matches at or below the target, the
// deepest enclosing project (including a root project at ".") supplies the
// language for a nested target inside it. Invalid manifest entries are skipped
// so the normal manifest validation reports them.
func targetProjectLanguages(rc RunContext, m *types.Manifest, projectPath string) []string {
	languages := make([]string, 0)
	if rc.LangFlag != "" {
		languages = append(languages, rc.LangFlag)
	}
	if m != nil {
		matched := false
		for _, project := range m.Projects {
			if !projectInTarget(project, projectPath) {
				continue
			}
			languages = append(languages, project.Language)
			matched = true
		}
		if !matched {
			languages = append(languages, enclosingProjectLanguages(m.Projects, projectPath)...)
		}
	}
	return normalizeLanguages(languages)
}

// projectInTarget reports whether project belongs to targetPath. A root target
// covers every project in the manifest; a scoped target covers its own project
// and any nested projects.
func projectInTarget(project types.Project, targetPath string) bool {
	if !validManifestProject(project) {
		return false
	}
	if targetPath == "." {
		return true
	}
	return project.Path == targetPath || strings.HasPrefix(project.Path, targetPath+"/")
}

// enclosingProjectLanguages returns the languages of the deepest valid manifest
// project whose path is an ancestor of targetPath (including "."). Multiple
// projects at the same deepest path all contribute.
func enclosingProjectLanguages(projects []types.Project, targetPath string) []string {
	if targetPath == "." {
		return nil
	}
	deepest := -1
	var languages []string
	for _, project := range projects {
		if !validManifestProject(project) || !projectPathContains(project.Path, targetPath) {
			continue
		}
		depth := projectPathDepth(project.Path)
		switch {
		case depth > deepest:
			deepest = depth
			languages = []string{project.Language}
		case depth == deepest:
			languages = append(languages, project.Language)
		}
	}
	return languages
}

// projectPathContains reports whether parentPath is an ancestor of targetPath.
// The root project path "." is an ancestor of every target.
func projectPathContains(parentPath, targetPath string) bool {
	if parentPath == "." {
		return true
	}
	return strings.HasPrefix(targetPath, parentPath+"/")
}

// projectPathDepth returns the number of path segments, with "." at depth 0.
func projectPathDepth(projectPath string) int {
	if projectPath == "." {
		return 0
	}
	return strings.Count(projectPath, "/") + 1
}

// validManifestProject reports whether a manifest entry has safe path and
// language fields that compatibility checks can trust. Invalid entries are left
// for normal manifest validation to report.
func validManifestProject(project types.Project) bool {
	if project.Language == "" || validateProjectLanguage(project.Language) != nil {
		return false
	}
	return validateProjectPath(project.Path) == nil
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
