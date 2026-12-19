// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package mavenlinter

import (
	"embed"
	"scbake/internal/templateregistry"
	"scbake/internal/types"
	"scbake/pkg/tasks"
)

//go:embed checkstyle.xml.tpl pom_snippet.xml.tpl
var templates embed.FS

// templateName is the registry template name this handler is registered under.
// It constrains registry cache lookups to this template's subdirectory.
const templateName = "maven_linter"

// Handler implements templates.Handler.
type Handler struct{}

// TemplateFS implements templates.TemplateFSProvider.
func (h *Handler) TemplateFS() embed.FS { return templates }

var metadata = types.TemplateMetadata{
	Description:        "Configure Maven Checkstyle and inject the plugin into pom.xml",
	SupportedLanguages: []string{"spring"},
}

// TemplateMetadata implements templates.MetadataProvider.
func (h *Handler) TemplateMetadata() types.TemplateMetadata { return metadata }

// Handler resolves registry-cached templates at plan time, so it implements the
// optional registry-aware interfaces used by core.
var (
	_ types.RegistryAwareHandler  = (*Handler)(nil)
	_ types.RegistryPolicyHandler = (*Handler)(nil)
)

// GetTasks returns the plan to create Checkstyle config and inject the plugin into pom.xml.
//
// It disables the registry tier and is retained for direct callers. Core calls
// GetTasksWithRegistryPolicies so a configured registry can override the
// injected snippet only when the trusted digest pin matches.
func (h *Handler) GetTasks(targetPath, templateDir, registryCacheDir string) ([]types.Task, error) {
	return h.GetTasksWithRegistries(targetPath, templateDir, registryCacheDir, nil)
}

// GetTasksWithRegistries is the legacy name-only interface. It resolves
// policies from the default registry config when registryCacheDir matches it;
// otherwise the registry tier is disabled (fail closed).
func (h *Handler) GetTasksWithRegistries(_ string, templateDir string, registryCacheDir string, registries []string) ([]types.Task, error) {
	return h.buildTasks(templateDir, registryCacheDir, templateregistry.DefaultPoliciesForCache(registryCacheDir, registries))
}

// GetTasksWithRegistryPolicies returns the plan, resolving the injected plugin
// snippet only against trusted per-template digest pins and configured source
// identity.
func (h *Handler) GetTasksWithRegistryPolicies(_ string, templateDir, registryCacheDir string, policies []templateregistry.RegistryPolicy) ([]types.Task, error) {
	return h.buildTasks(templateDir, registryCacheDir, policies)
}

func (h *Handler) buildTasks(templateDir, registryCacheDir string, policies []templateregistry.RegistryPolicy) ([]types.Task, error) {
	// Task 1: Create the Checkstyle config file using BuildTemplateTasks
	plan, err := tasks.BuildTemplateTasks(templates, types.PrioLinter, types.MaxLinter,
		tasks.TemplateFileSpec{
			TemplatePath: "checkstyle.xml.tpl",
			OutputPath:   "checkstyle.xml",
			Desc:         "Create Maven Checkstyle configuration",
		},
	)
	if err != nil {
		return nil, err
	}

	// Task 2: Inject the Checkstyle plugin into the existing pom.xml.
	// The handler is registered under "maven_linter", which is the registry
	// template name its cache lookup must be constrained to.
	pluginSnippet, src, warning, err := tasks.ReadTemplateWithPoliciesForTask(
		templates, "pom_snippet.xml.tpl", templateDir, registryCacheDir, templateName, "pom.xml", policies)
	if err != nil {
		return nil, err
	}
	if warning == "" {
		warning = tasks.RegistryBuildFileOverrideWarning(templateName, templates, "pom_snippet.xml.tpl", "pom.xml", src, pluginSnippet)
	}

	plan = append(plan, &tasks.InsertXMLTask{
		FilePath:         "pom.xml",
		ElementPath:      "/project/build/plugins",
		XMLContent:       string(pluginSnippet),
		BuildFileWarning: warning,
		Desc:             "Inject Maven Checkstyle plugin into pom.xml",
		TaskPrio:         int(types.PrioLinter + 1),
	})

	return plan, nil
}
