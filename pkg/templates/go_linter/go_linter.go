// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package golinter

import (
	"embed"
	"scbake/internal/types"
	"scbake/pkg/tasks"
)

//go:embed .golangci.yml.tpl
var templates embed.FS

// Handler implements templates.Handler.
type Handler struct{}

// TemplateFS implements templates.TemplateFSProvider.
func (h *Handler) TemplateFS() embed.FS { return templates }

var metadata = types.TemplateMetadata{
	Description:        "Create golangci-lint configuration (.golangci.yml)",
	SupportedLanguages: []string{"go"},
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// SupportsLanguage implements templates.CompatibilityProvider.
func (h *Handler) SupportsLanguage(language string) bool { return metadata.SupportsLanguage(language) }

// GetTasks returns the plan to create the Go linter configuration file.
func (h *Handler) GetTasks(_ string, _ string, _ string) ([]types.Task, error) {
	return tasks.BuildTemplateTasks(templates, types.PrioLinter, types.MaxLinter,
		tasks.TemplateFileSpec{
			TemplatePath: ".golangci.yml.tpl",
			OutputPath:   ".golangci.yml",
			Desc:         "Create Go linter configuration (.golangci.yml)",
		},
	)
}
