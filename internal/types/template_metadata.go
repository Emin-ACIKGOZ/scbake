// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package types

// TemplateMetadata describes a tooling template for discovery. SupportedLanguages
// lists the project languages the template targets; an empty list means the
// template is language-agnostic or declares no language restriction.
type TemplateMetadata struct {
	Description        string
	SupportedLanguages []string
	RequiredBinaries   []string
	RequiredFlags      []string
	SetKeys            []string
}
