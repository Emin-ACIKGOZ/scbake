// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"os"
	"scbake/internal/types"
	"scbake/internal/util"
	"scbake/pkg/lang"
	"scbake/pkg/templates"
)

// checkUpdateProvenance guards manifest-driven updates against a template or
// language-pack resolution that differs from the recorded source. A legacy
// entry with no recorded source is allowed and backfilled by the run; an
// explicit --reset-template-source accepts and re-records the new source.
func checkUpdateProvenance(
	rc RunContext,
	m *types.Manifest,
	rootPath string,
	relPath string,
	langName string,
	withTemplates []string,
) error {
	if langName != "" {
		recordedLang, err := recordedProjectSource(m, relPath)
		if err != nil {
			return err
		}
		if err := checkSingleProvenance(rc, "language", langName, recordedLang, func() (string, error) {
			return resolveLanguageProvenance(rc, langName, rootPath)
		}); err != nil {
			return err
		}
	}

	recorded, err := recordedTemplateSources(m, relPath)
	if err != nil {
		return err
	}
	for _, name := range withTemplates {
		recordedSource := recorded[name]
		if err := checkSingleProvenance(rc, "template", name, recordedSource, func() (string, error) {
			return resolveTemplateProvenanceForName(rc, name, rootPath)
		}); err != nil {
			return err
		}
	}
	return nil
}

func resolveLanguageProvenance(rc RunContext, langName, rootPath string) (string, error) {
	handler, err := lang.GetHandler(langName)
	if err != nil {
		return "", err
	}
	var taskList []types.Task
	if _, ok := handler.(lang.TemplateFSProvider); !ok {
		taskList, err = getLangTasks(handler, rc)
		if err != nil {
			return "", fmt.Errorf("failed to get tasks for language %q: %w", util.Sanitize(langName), err)
		}
	}
	return templateProvenance(handler, taskList, langName, rc, rootPath)
}

func resolveTemplateProvenanceForName(rc RunContext, name, rootPath string) (string, error) {
	handler, err := templates.GetHandler(name)
	if err != nil {
		return "", err
	}
	var taskList []types.Task
	if _, ok := handler.(templates.TemplateFSProvider); !ok {
		taskList, err = getTemplateTasks(handler, rc)
		if err != nil {
			return "", fmt.Errorf("failed to get tasks for template %q: %w", util.Sanitize(name), err)
		}
	}
	return templateProvenance(handler, taskList, name, rc, rootPath)
}

// checkSingleProvenance compares one recorded source with its current
// resolution. An empty recorded source is a legacy entry; a mismatch fails
// unless --reset-template-source explicitly accepts the change.
func checkSingleProvenance(
	rc RunContext,
	label, name, recorded string,
	resolve func() (string, error),
) error {
	if recorded == "" {
		return nil // Legacy manifest entry: no source to compare against.
	}
	resolved, err := resolve()
	if err != nil {
		return err
	}
	if resolved == recorded {
		return nil
	}
	if rc.ResetTemplateSource {
		fmt.Fprintf(os.Stderr, "⚠️  Resetting %s source for %s: %s -> %s\n",
			label, util.Sanitize(name), util.Sanitize(recorded), util.Sanitize(resolved))
		return nil
	}
	return fmt.Errorf(
		"refusing to update %s %q: recorded source %s differs from resolved source %s; "+
			"supply the recorded --template-dir or registry configuration, or pass "+
			"--reset-template-source to accept the change",
		label, util.Sanitize(name), util.Sanitize(recorded), util.Sanitize(resolved),
	)
}

// recordedTemplateSources returns the recorded source for each template entry
// selected by relPath. Duplicate entries with conflicting non-empty sources are
// rejected rather than silently choosing one.
func recordedTemplateSources(m *types.Manifest, relPath string) (map[string]string, error) {
	recorded := make(map[string]string)
	if m == nil {
		return recorded, nil
	}
	for _, t := range m.Templates {
		if t.Path != relPath || t.Name == legacyRootTemplate {
			continue
		}
		prev, seen := recorded[t.Name]
		if seen && prev != "" && t.Source != "" && prev != t.Source {
			return nil, fmt.Errorf(
				"manifest records conflicting sources for template %q: %s and %s",
				util.Sanitize(t.Name), util.Sanitize(prev), util.Sanitize(t.Source),
			)
		}
		if prev == "" {
			recorded[t.Name] = t.Source
		}
	}
	return recorded, nil
}

func recordedProjectSource(m *types.Manifest, relPath string) (string, error) {
	if m == nil {
		return "", nil
	}
	recorded := ""
	for _, p := range m.Projects {
		if p.Path != relPath {
			continue
		}
		if recorded != "" && p.Source != "" && recorded != p.Source {
			return "", fmt.Errorf(
				"manifest records conflicting sources for project %q: %s and %s",
				util.Sanitize(p.Name), util.Sanitize(recorded), util.Sanitize(p.Source),
			)
		}
		if recorded == "" {
			recorded = p.Source
		}
	}
	return recorded, nil
}
