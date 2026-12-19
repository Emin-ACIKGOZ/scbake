// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package mavenlinter

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"scbake/internal/templateregistry"
	"scbake/internal/testutil"
	"scbake/internal/types"
	"scbake/pkg/tasks"
	"testing"
)

func snippetDigest(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pom_snippet.xml.tpl"), []byte(content), 0o600); err != nil {
		t.Fatalf("writing snippet fixture: %v", err)
	}
	digest, err := templateregistry.HashTemplateTree(dir)
	if err != nil {
		t.Fatalf("hashing snippet fixture: %v", err)
	}
	return digest
}

// issue138CachedSnippet seeds a pinned, manifest-verified cache entry for the
// injected plugin snippet and returns the cache root plus its trusted policy.
func issue138CachedSnippet(t *testing.T, content string) (string, templateregistry.RegistryPolicy) {
	t.Helper()

	archive := testutil.CreateTarGz(map[string]string{
		"pom_snippet.xml.tpl": content,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	m := templateregistry.NewManagerWithPaths(filepath.Join(dir, "registries.json"), cacheDir)
	pin := snippetDigest(t, content)
	if err := m.AddWithPins("acme", srv.URL, "", "", "", map[string]string{templateName: pin}); err != nil {
		t.Fatalf("adding pinned registry: %v", err)
	}
	if err := m.Pull("acme", templateName); err != nil {
		t.Fatalf("seeding registry cache: %v", err)
	}
	return cacheDir, templateregistry.NewRegistryPolicy(*m.Get("acme"))
}

// issue138Snippet returns the XML content of the InsertXMLTask in the plan.
func issue138Snippet(t *testing.T, taskList []types.Task) string {
	t.Helper()

	insertTask, ok := taskList[1].(*tasks.InsertXMLTask)
	if !ok {
		t.Fatalf("task 2 should be InsertXMLTask, got %T", taskList[1])
	}
	return insertTask.XMLContent
}

// TestIssue138_MavenConfiguredRegistryOverridesSnippet pins that a configured
// registry's cached snippet reaches the plan through GetTasksWithRegistries.
func TestIssue138_MavenConfiguredRegistryOverridesSnippet(t *testing.T) {
	const cached = "<plugin>issue138-configured-registry</plugin>"
	cacheDir, policy := issue138CachedSnippet(t, cached)

	taskList, err := (&Handler{}).GetTasksWithRegistryPolicies(".", "", cacheDir, []templateregistry.RegistryPolicy{policy})
	if err != nil {
		t.Fatalf("GetTasksWithRegistryPolicies: %v", err)
	}
	if got := issue138Snippet(t, taskList); got != cached {
		t.Errorf("snippet = %q, want the configured registry override %q", got, cached)
	}
}

// TestIssue138_MavenUnconfiguredRegistryFailsClosed pins that nil, empty, and
// non-matching allowlists ignore the cached snippet in both entry points.
func TestIssue138_MavenUnconfiguredRegistryFailsClosed(t *testing.T) {
	const cached = "<plugin>issue138-must-not-appear</plugin>"
	cacheDir, policy := issue138CachedSnippet(t, cached)
	other := templateregistry.RegistryPolicy{Name: "other", URL: "https://other.example/v1", Pins: map[string]string{templateName: policy.Pins[templateName]}}

	baseline, err := (&Handler{}).GetTasks(".", "", "")
	if err != nil {
		t.Fatalf("embedded baseline: %v", err)
	}
	embedded := issue138Snippet(t, baseline)

	cases := []struct {
		name  string
		tasks func() ([]types.Task, error)
	}{
		{
			name: "nil policies",
			tasks: func() ([]types.Task, error) {
				return (&Handler{}).GetTasksWithRegistryPolicies(".", "", cacheDir, nil)
			},
		},
		{
			name: "empty policies",
			tasks: func() ([]types.Task, error) {
				return (&Handler{}).GetTasksWithRegistryPolicies(".", "", cacheDir, []templateregistry.RegistryPolicy{})
			},
		},
		{
			name: "unconfigured name",
			tasks: func() ([]types.Task, error) {
				return (&Handler{}).GetTasksWithRegistryPolicies(".", "", cacheDir, []templateregistry.RegistryPolicy{other})
			},
		},
		{
			name: "plain GetTasks delegates fail-closed",
			tasks: func() ([]types.Task, error) {
				return (&Handler{}).GetTasks(".", "", cacheDir)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			taskList, err := tc.tasks()
			if err != nil {
				t.Fatalf("GetTasks: %v", err)
			}
			got := issue138Snippet(t, taskList)
			if got != embedded {
				t.Errorf("snippet came from an unconfigured registry cache: %q", got)
			}
		})
	}
}
