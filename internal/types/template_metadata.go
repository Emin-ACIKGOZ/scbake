// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package types

// TemplateMetadata describes a tooling template for discovery and compatibility
// checks. SupportedLanguages lists the project languages the template targets;
// an empty list means the template is language-agnostic or its compatibility is
// unknown, and is treated as compatible with any project language.
type TemplateMetadata struct {
	Description        string
	SupportedLanguages []string
	RequiredBinaries   []string
	RequiredFlags      []string
	SetKeys            []string
}

// SupportsLanguage reports whether the template metadata declares language as
// supported. An empty SupportedLanguages list or an empty language is treated
// as compatible, so templates without compatibility metadata never block a run.
func (m TemplateMetadata) SupportsLanguage(language string) bool {
	if language == "" || len(m.SupportedLanguages) == 0 {
		return true
	}
	for _, supported := range m.SupportedLanguages {
		if supported == language {
			return true
		}
	}
	return false
}
