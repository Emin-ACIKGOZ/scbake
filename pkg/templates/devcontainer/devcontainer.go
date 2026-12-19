// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package devcontainer

import (
	"embed"
	"scbake/internal/types"
	"scbake/pkg/tasks"
)

//go:embed devcontainer.json.tpl Dockerfile.tpl
var templates embed.FS

// Handler implements templates.Handler.
type Handler struct{}

// TemplateFS implements templates.TemplateFSProvider.
func (h *Handler) TemplateFS() embed.FS { return templates }

var metadata = types.TemplateMetadata{
	Description: "Create a VS Code Dev Container configuration",
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// GetTasks returns the plan to create the Dev Container configuration.
func (h *Handler) GetTasks(_ string, _ string, _ string) ([]types.Task, error) {
	return tasks.BuildTemplateTasks(templates, types.PrioDevEnv, 0,
		tasks.TemplateFileSpec{
			TemplatePath: "Dockerfile.tpl",
			OutputPath:   ".devcontainer/Dockerfile",
			Desc:         "Create .devcontainer/Dockerfile",
		},
		tasks.TemplateFileSpec{
			TemplatePath: "devcontainer.json.tpl",
			OutputPath:   ".devcontainer/devcontainer.json",
			Desc:         "Create .devcontainer/devcontainer.json",
		},
	)
}
