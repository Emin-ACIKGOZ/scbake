// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"scbake/internal/types"
)

func TestLoadAllowsLegacyTemplateWithoutSource(t *testing.T) {
	root := t.TempDir()
	writeManifestFile(t, root, `scbake_version = "v0.3.0"

[[templates]]
  name = "editorconfig"
  path = "."
`)
	m, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load legacy manifest: %v", err)
	}
	if len(m.Templates) != 1 || m.Templates[0].Source != "" {
		t.Fatalf("legacy template = %+v, want empty source", m.Templates)
	}
}

func TestTemplateSourceRoundTrip(t *testing.T) {
	root := t.TempDir()
	const source = "registry:team@v1.2.3"
	const projectSource = "builtin@v1.0.0;override:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	m := &types.Manifest{
		SbakeVersion: DefaultSbakeVersion,
		Projects: []types.Project{{
			Name:     "app",
			Path:     ".",
			Language: "go",
			Source:   projectSource,
		}},
		Templates: []types.Template{{
			Name:   "makefile",
			Path:   ".",
			Source: source,
		}},
	}
	if err := Save(m, root); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, _, err := Load(root)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.Templates) != 1 || loaded.Templates[0].Source != source {
		t.Fatalf("loaded templates = %+v, want source %q", loaded.Templates, source)
	}
	if len(loaded.Projects) != 1 || loaded.Projects[0].Source != projectSource {
		t.Fatalf("loaded projects = %+v, want source %q", loaded.Projects, projectSource)
	}
}

func TestLoadRejectsMalformedTemplateSource(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "template",
			body: `scbake_version = "v0.3.0"

[[templates]]
  name = "editorconfig"
  path = "."
  source = "garbage"
`,
			want: "templates[0].source",
		},
		{
			name: "project",
			body: `scbake_version = "v0.3.0"

[[projects]]
  name = "app"
  path = "."
  language = "go"
  source = "garbage"
`,
			want: "projects[0].source",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeManifestFile(t, root, tc.body)
			_, _, err := Load(root)
			if err == nil {
				t.Fatal("Load accepted malformed source")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "garbage") {
				t.Errorf("error = %q, want it to name %s and the bad value", err, tc.want)
			}
		})
	}
}

func TestSaveRejectsMalformedTemplateSource(t *testing.T) {
	root := t.TempDir()
	m := &types.Manifest{
		SbakeVersion: DefaultSbakeVersion,
		Templates: []types.Template{{
			Name:   "editorconfig",
			Path:   ".",
			Source: "override:not-a-hash",
		}},
	}
	err := Save(m, root)
	if err == nil {
		t.Fatal("Save accepted malformed template source")
	}
	if !strings.Contains(err.Error(), "templates[0].source") {
		t.Errorf("error = %q, want it to name templates[0].source", err)
	}
	m.Templates = nil
	m.Projects = []types.Project{{Name: "app", Path: ".", Language: "go", Source: "garbage"}}
	if err := Save(m, root); err == nil || !strings.Contains(err.Error(), "projects[0].source") {
		t.Errorf("Save malformed project source error = %v, want projects[0].source", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "scbake.toml")); !os.IsNotExist(statErr) {
		t.Errorf("rejected Save wrote a manifest (stat err: %v)", statErr)
	}
}
