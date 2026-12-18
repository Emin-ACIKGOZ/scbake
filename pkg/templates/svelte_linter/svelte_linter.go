// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package sveltelinter

import (
	"embed"
	"fmt"
	"scbake/internal/types"
	"scbake/pkg/tasks"
)

const (
	npmCmd          = "npm"
	packageJSONFile = "package.json"
	packageLockFile = "package-lock.json"
	nodeModulesDir  = "node_modules"
)

//go:embed eslint.config.js.tpl
var templates embed.FS

// Handler implements templates.Handler.
type Handler struct{}

// TemplateFS implements templates.TemplateFSProvider.
func (h *Handler) TemplateFS() embed.FS { return templates }

var metadata = types.TemplateMetadata{
	Description:        "Add ESLint configuration and dependencies for Svelte",
	SupportedLanguages: []string{"svelte"},
	RequiredBinaries:   []string{npmCmd},
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// SupportsLanguage implements templates.CompatibilityProvider.
func (h *Handler) SupportsLanguage(language string) bool { return metadata.SupportsLanguage(language) }

// GetTasks returns the plan to add ESLint configuration and dependencies for Svelte.
func (h *Handler) GetTasks(_ string, _, _ string) ([]types.Task, error) {
	seq, err := types.NewPrioritySequence(types.PrioLinter, types.MaxLinter)
	if err != nil {
		return nil, fmt.Errorf("failed to create priority sequence: %w", err)
	}

	p1, _ := seq.Next()
	p2, _ := seq.Next()
	p3, _ := seq.Next()

	var plan []types.Task
	plan = append(plan, &tasks.CreateTemplateTask{
		TemplateFS:   templates,
		TemplatePath: "eslint.config.js.tpl",
		OutputPath:   "eslint.config.js",
		Desc:         "Create Svelte ESLint 9 configuration",
		TaskPrio:     int(p1),
	})

	// Task 2: Install necessary ESLint dependencies.
	// node_modules is tool-managed: tracking the directory cleans up a newly
	// created tree, but pre-existing contents are not snapshotted because
	// backing up dependency trees is intentionally out of scope.
	plan = append(plan, &tasks.ExecCommandTask{
		Cmd: npmCmd,
		Args: []string{
			"install",
			"--save-dev",
			"eslint",
			"eslint-plugin-svelte",
			"globals",
			"@eslint/js",
			"prettier",
			"eslint-config-prettier",
		},
		Desc:             "Install Svelte ESLint dependencies",
		TaskPrio:         int(p2),
		PredictedCreated: []string{packageJSONFile, packageLockFile, nodeModulesDir},
		RunInTarget:      true,
	})

	// Task 3: Add robust 'lint' and 'lint:fix' scripts to package.json
	plan = append(plan, &tasks.ExecCommandTask{
		Cmd: npmCmd,
		Args: []string{
			"pkg",
			"set",
			"scripts.lint=npx eslint .",
			"scripts.lint:fix=npx eslint . --fix",
		},
		Desc:             "Add standard lint scripts to package.json",
		TaskPrio:         int(p3),
		PredictedCreated: []string{packageJSONFile},
		RunInTarget:      true,
	})

	return plan, nil
}
