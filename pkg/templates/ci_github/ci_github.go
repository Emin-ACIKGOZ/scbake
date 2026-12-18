// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cighub

import (
	"embed"
	"scbake/internal/types"
	"scbake/pkg/tasks"
)

//go:embed main.yml.tpl schema.json
var templates embed.FS

// Handler implements templates.Handler.
type Handler struct{}

// TemplateFS implements templates.TemplateFSProvider.
func (h *Handler) TemplateFS() embed.FS { return templates }

var metadata = types.TemplateMetadata{
	Description: "Create a GitHub Actions CI workflow based on manifest languages",
	SetKeys:     []string{"runner_os", "go_version", "node_version", "java_version", "java_distribution"},
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// SchemaFS implements templates.SchemaProvider.
func (h *Handler) SchemaFS() embed.FS { return templates }

// SchemaPath implements templates.SchemaProvider.
func (h *Handler) SchemaPath() string { return "schema.json" }

// GetTasks returns the plan to create the GitHub Actions workflow file.
func (h *Handler) GetTasks(_ string, _ string, _ string) ([]types.Task, error) {
	return tasks.BuildTemplateTasks(templates, types.PrioCI, types.MaxCI,
		tasks.TemplateFileSpec{
			TemplatePath: "main.yml.tpl",
			OutputPath:   ".github/workflows/main.yml",
			Desc:         "Create GitHub Actions CI workflow",
		},
	)
}
