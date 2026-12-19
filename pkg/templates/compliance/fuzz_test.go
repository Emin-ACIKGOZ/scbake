// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package compliance

import (
	"scbake/internal/types"
	"strings"
	"testing"
)

// fuzzList splits the pipe-separated fields supplied to the fuzz target. Empty
// input still yields one empty value so every project gets a field.
func fuzzList(s string) []string {
	return strings.Split(s, "|")
}

// fuzzProjects builds 0..4 projects by cycling the lists supplied by the
// fuzzer. Using lists lets a single seed exercise mixed languages.
func fuzzProjects(count int, names, paths, languages string) []types.Project {
	count %= 5
	if count < 0 {
		count += 5
	}

	nameList := fuzzList(names)
	pathList := fuzzList(paths)
	langList := fuzzList(languages)

	projects := make([]types.Project, 0, count)
	for i := 0; i < count; i++ {
		projects = append(projects, types.Project{
			Name:     nameList[i%len(nameList)],
			Path:     pathList[i%len(pathList)],
			Language: langList[i%len(langList)],
		})
	}
	return projects
}

// expectedDependabotEcosystems derives the per-ecosystem entry counts that a
// manifest should produce.
func expectedDependabotEcosystems(projects []types.Project) map[string]int {
	expected := map[string]int{"gomod": 0, "npm": 0, "maven": 0}
	for _, p := range projects {
		switch p.Language {
		case "go":
			expected["gomod"]++
		case "svelte":
			expected["npm"]++
		case "spring":
			expected["maven"]++
		}
	}
	return expected
}

// FuzzDependabotUpdates verifies the issue #153 invariants for every project
// shape: rendering never fails, updates is never null/empty, exactly one
// github-actions entry targets "/", and language ecosystems appear exactly when
// their language is declared. Rendering goes through the existing
// production-path package helper (Handler.GetTasks +
// CreateTemplateTask.Execute).
func FuzzDependabotUpdates(f *testing.F) {
	f.Add(0, "", "", "")
	f.Add(1, "api", "services/api", "go")
	f.Add(1, "web", "web", "svelte")
	f.Add(1, "service", "service", "spring")
	f.Add(3, "api|web|service", "services/api|web|service", "go|svelte|spring")
	f.Add(1, "unnamed", "unnamed", "")
	f.Add(
		2,
		"api|web",
		"services/updates: null|web/updates: []",
		"go|svelte",
	)
	f.Add(
		4,
		"quoted\"name|dot.name|slash/name|nbs\u00a0name",
		"services/\"quoted\"|a.b/c|dir/with space|nbs\u00a0path",
		"go|svelte|spring|",
	)

	f.Fuzz(func(t *testing.T, count int, names, paths, languages string) {
		projects := fuzzProjects(count, names, paths, languages)
		m := &types.Manifest{Projects: projects}

		out := renderDependabot(t, m)

		entries := parseDependabotEntries(t, out)
		assertDependabotUpdateCounts(t, out, entries, expectedDependabotEcosystems(projects))
	})
}
